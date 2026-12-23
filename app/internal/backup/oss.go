package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	openapi "github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	osscreds "github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"
	alicreds "github.com/aliyun/credentials-go/credentials"
)

// credsBridge adapts credentials-go (aliyun/credentials-go) to the OSS SDK's
// credentials.CredentialsProvider interface so that RRSA / ECS role / env-var
// credential chains work transparently.
type credsBridge struct {
	inner alicreds.Credential
}

func (b *credsBridge) GetCredentials(ctx context.Context) (osscreds.Credentials, error) {
	model, err := b.inner.GetCredential()
	if err != nil {
		return osscreds.Credentials{}, err
	}
	creds := osscreds.Credentials{}
	if model.AccessKeyId != nil {
		creds.AccessKeyID = *model.AccessKeyId
	}
	if model.AccessKeySecret != nil {
		creds.AccessKeySecret = *model.AccessKeySecret
	}
	if model.SecurityToken != nil {
		creds.SecurityToken = *model.SecurityToken
	}
	return creds, nil
}

// OSSBackend implements Backend using the Alibaba Cloud OSS Go SDK v2.
type OSSBackend struct {
	client *openapi.Client
	bucket string
}

// NewOSSBackend creates a new OSS-backed backend. It uses the credentials-go
// default chain (RRSA env vars, ECS role, etc.).
func NewOSSBackend(endpoint, region, bucket string) (*OSSBackend, error) {
	inner, err := alicreds.NewCredential(nil) // nil → default chain
	if err != nil {
		return nil, fmt.Errorf("credentials provider: %w", err)
	}
	bridge := &credsBridge{inner: inner}

	cfg := openapi.LoadDefaultConfig().
		WithRegion(region).
		WithEndpoint(endpoint).
		WithCredentialsProvider(bridge)

	client := openapi.NewClient(cfg)
	return &OSSBackend{client: client, bucket: bucket}, nil
}

func (b *OSSBackend) PutObject(ctx context.Context, key string, r io.Reader, size int64, sha256hex string) error {
	req := &openapi.PutObjectRequest{
		Bucket: openapi.Ptr(b.bucket),
		Key:    openapi.Ptr(key),
		Body:   r,
		// use "sha256" as the SDK key; the SDK adds "x-oss-meta-" prefix automatically.
		Metadata: map[string]string{
			"sha256": sha256hex,
		},
	}
	if size >= 0 {
		req.ContentLength = openapi.Ptr(size)
	}
	_, err := b.client.PutObject(ctx, req)
	return err
}

func (b *OSSBackend) GetObject(ctx context.Context, key string) (io.ReadCloser, *Object, error) {
	req := &openapi.GetObjectRequest{
		Bucket: openapi.Ptr(b.bucket),
		Key:    openapi.Ptr(key),
	}
	result, err := b.client.GetObject(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	obj := &Object{
		Key: key,
	}
	if result.LastModified != nil {
		obj.LastModified = *result.LastModified
	}
	if result.Metadata != nil {
		obj.SHA256 = result.Metadata["sha256"]
	}
	return result.Body, obj, nil
}

func (b *OSSBackend) DeleteObject(ctx context.Context, key string) error {
	req := &openapi.DeleteObjectRequest{
		Bucket: openapi.Ptr(b.bucket),
		Key:    openapi.Ptr(key),
		// No VersionId: adds delete marker only
	}
	_, err := b.client.DeleteObject(ctx, req)
	return err
}

func (b *OSSBackend) ListObjects(ctx context.Context, prefix string) ([]Object, error) {
	var result []Object
	var marker string
	for {
		req := &openapi.ListObjectsRequest{
			Bucket: openapi.Ptr(b.bucket),
			Prefix: openapi.Ptr(prefix),
			Marker: openapi.Ptr(marker),
		}
		resp, err := b.client.ListObjects(ctx, req)
		if err != nil {
			return nil, err
		}
		for _, o := range resp.Contents {
			key := ""
			if o.Key != nil {
				key = *o.Key
			}
			obj := Object{Key: key, Size: o.Size}
			if o.LastModified != nil {
				obj.LastModified = *o.LastModified
			}
			result = append(result, obj)
		}
		if !resp.IsTruncated {
			break
		}
		if resp.NextMarker != nil {
			marker = *resp.NextMarker
		}
	}
	return result, nil
}

// ListObjectVersions lists versioned objects, keeping only the latest entry per
// key during paging (discard old versions to bound memory usage).
func (b *OSSBackend) ListObjectVersions(ctx context.Context, prefix string) ([]VersionEntry, error) {
	var result []VersionEntry
	var keyMarker, versionIDMarker string
	for {
		req := &openapi.ListObjectVersionsRequest{
			Bucket:          openapi.Ptr(b.bucket),
			Prefix:          openapi.Ptr(prefix),
			KeyMarker:       openapi.Ptr(keyMarker),
			VersionIdMarker: openapi.Ptr(versionIDMarker),
		}
		resp, err := b.client.ListObjectVersions(ctx, req)
		if err != nil {
			return nil, err
		}
		for _, v := range resp.ObjectVersions {
			if !v.IsLatest {
				continue // discard non-latest versions during paging
			}
			key := ""
			if v.Key != nil {
				key = *v.Key
			}
			ver := ""
			if v.VersionId != nil {
				ver = *v.VersionId
			}
			e := VersionEntry{
				Key:       key,
				VersionID: ver,
				IsLatest:  true,
			}
			if v.LastModified != nil {
				e.LastModified = *v.LastModified
			}
			result = append(result, e)
		}
		for _, dm := range resp.ObjectDeleteMarkers {
			if !dm.IsLatest {
				continue // discard non-latest delete markers during paging
			}
			key := ""
			if dm.Key != nil {
				key = *dm.Key
			}
			ver := ""
			if dm.VersionId != nil {
				ver = *dm.VersionId
			}
			e := VersionEntry{
				Key:          key,
				VersionID:    ver,
				IsLatest:     true,
				IsDeleteMark: true,
			}
			if dm.LastModified != nil {
				e.LastModified = *dm.LastModified
			}
			result = append(result, e)
		}
		if !resp.IsTruncated {
			break
		}
		if resp.NextKeyMarker != nil {
			keyMarker = *resp.NextKeyMarker
		}
		if resp.NextVersionIdMarker != nil {
			versionIDMarker = *resp.NextVersionIdMarker
		}
	}
	return result, nil
}

// IsNotFound returns true if the OSS error represents a 404.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	var se *openapi.ServiceError
	if errors.As(err, &se) {
		return se.StatusCode == http.StatusNotFound
	}
	return strings.Contains(err.Error(), "NoSuchKey")
}

// IsStrictlyNotFound returns true only when the OSS error is specifically
// NoSuchKey. Bucket-not-found, auth errors, and network errors all return
// false so that callers can distinguish "key doesn't exist" from real failures.
func IsStrictlyNotFound(err error) bool {
	if err == nil {
		return false
	}
	var se *openapi.ServiceError
	if errors.As(err, &se) {
		return se.Code == "NoSuchKey"
	}
	return false
}

// NoSuchKeyError returns an error that IsStrictlyNotFound considers a NoSuchKey.
// Use in tests to simulate an OSS NoSuchKey response without a live OSS bucket.
func NoSuchKeyError(key string) error {
	return &openapi.ServiceError{Code: "NoSuchKey", StatusCode: 404, Message: key}
}
