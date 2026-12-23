package backup

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	openapi "github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	osscreds "github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"
)

const testBucket = "test-bucket"

// newTestOSSBackend creates an OSSBackend pointing at a local httptest server.
// The SDK auto-detects 127.0.0.1 and uses path-style URLs: /<bucket>/?...
func newTestOSSBackend(serverURL string) *OSSBackend {
	cfg := openapi.LoadDefaultConfig().
		WithCredentialsProvider(osscreds.NewAnonymousCredentialsProvider()).
		WithRegion("cn-hangzhou").
		WithEndpoint(serverURL)
	client := openapi.NewClient(cfg)
	return &OSSBackend{client: client, bucket: testBucket}
}

// PutObject sends x-oss-meta-sha256 request header.
func TestOSSBackend_PutObject_SHA256Header(t *testing.T) {
	wantSHA := "abc123def456"
	var gotHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			gotHeader = r.Header.Get("x-oss-meta-sha256")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	back := newTestOSSBackend(srv.URL)
	content := "hello world"
	err := back.PutObject(context.Background(), "pages/alice/test.html",
		strings.NewReader(content), int64(len(content)), wantSHA)
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if gotHeader != wantSHA {
		t.Errorf("x-oss-meta-sha256: got %q, want %q", gotHeader, wantSHA)
	}
}

// ListObjects pages through two pages of results.
func TestOSSBackend_ListObjects_Paging(t *testing.T) {
	// Page 1: two objects, truncated; page 2: one object, done.
	page1 := `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <Name>test-bucket</Name>
  <Prefix>pages/</Prefix>
  <Marker></Marker>
  <MaxKeys>2</MaxKeys>
  <EncodingType>url</EncodingType>
  <IsTruncated>true</IsTruncated>
  <NextMarker>pages/alice/b.html</NextMarker>
  <Contents><Key>pages/alice/a.html</Key><Size>100</Size></Contents>
  <Contents><Key>pages/alice/b.html</Key><Size>200</Size></Contents>
</ListBucketResult>`

	page2 := `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <Name>test-bucket</Name>
  <Prefix>pages/</Prefix>
  <Marker>pages/alice/b.html</Marker>
  <MaxKeys>1000</MaxKeys>
  <EncodingType>url</EncodingType>
  <IsTruncated>false</IsTruncated>
  <Contents><Key>pages/bob/c.html</Key><Size>300</Size></Contents>
</ListBucketResult>`

	var callCount int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&callCount, 1)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			fmt.Fprint(w, page1)
		} else {
			fmt.Fprint(w, page2)
		}
	}))
	defer srv.Close()

	back := newTestOSSBackend(srv.URL)
	objs, err := back.ListObjects(context.Background(), "pages/")
	if err != nil {
		t.Fatalf("ListObjects: %v", err)
	}
	if atomic.LoadInt32(&callCount) != 2 {
		t.Errorf("expected 2 HTTP calls, got %d", callCount)
	}
	wantKeys := []string{"pages/alice/a.html", "pages/alice/b.html", "pages/bob/c.html"}
	if len(objs) != len(wantKeys) {
		t.Fatalf("got %d objects, want %d", len(objs), len(wantKeys))
	}
	for i, want := range wantKeys {
		if objs[i].Key != want {
			t.Errorf("obj[%d].Key = %q, want %q", i, objs[i].Key, want)
		}
	}
}

// ListObjectVersions pages through two pages and only returns IsLatest entries.
func TestOSSBackend_ListObjectVersions_PagingAndLatestOnly(t *testing.T) {
	// Page 1: two versions for the same key (old version + latest), truncated.
	// Page 2: a delete marker (IsLatest) for another key, done.
	// means the OSSBackend must discard the non-latest version during paging.
	page1 := `<?xml version="1.0" encoding="UTF-8"?>
<ListVersionsResult>
  <Name>test-bucket</Name>
  <Prefix>pages/</Prefix>
  <KeyMarker></KeyMarker>
  <VersionIdMarker></VersionIdMarker>
  <MaxKeys>2</MaxKeys>
  <EncodingType>url</EncodingType>
  <IsTruncated>true</IsTruncated>
  <NextKeyMarker>pages/alice/a.html</NextKeyMarker>
  <NextVersionIdMarker>ver2</NextVersionIdMarker>
  <Version>
    <Key>pages/alice/a.html</Key>
    <VersionId>ver1</VersionId>
    <IsLatest>false</IsLatest>
  </Version>
  <Version>
    <Key>pages/alice/a.html</Key>
    <VersionId>ver2</VersionId>
    <IsLatest>true</IsLatest>
  </Version>
</ListVersionsResult>`

	page2 := `<?xml version="1.0" encoding="UTF-8"?>
<ListVersionsResult>
  <Name>test-bucket</Name>
  <Prefix>pages/</Prefix>
  <KeyMarker>pages/alice/a.html</KeyMarker>
  <VersionIdMarker>ver2</VersionIdMarker>
  <MaxKeys>1000</MaxKeys>
  <EncodingType>url</EncodingType>
  <IsTruncated>false</IsTruncated>
  <DeleteMarker>
    <Key>pages/bob/b.html</Key>
    <VersionId>dm1</VersionId>
    <IsLatest>true</IsLatest>
  </DeleteMarker>
</ListVersionsResult>`

	var callCount int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&callCount, 1)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			fmt.Fprint(w, page1)
		} else {
			fmt.Fprint(w, page2)
		}
	}))
	defer srv.Close()

	back := newTestOSSBackend(srv.URL)
	vers, err := back.ListObjectVersions(context.Background(), "pages/")
	if err != nil {
		t.Fatalf("ListObjectVersions: %v", err)
	}
	if atomic.LoadInt32(&callCount) != 2 {
		t.Errorf("expected 2 HTTP calls, got %d", callCount)
	}
	// only the IsLatest entries should be returned (ver1 discarded).
	if len(vers) != 2 {
		t.Fatalf("got %d entries, want 2 (non-latest should be discarded)", len(vers))
	}
	if vers[0].Key != "pages/alice/a.html" || vers[0].VersionID != "ver2" || !vers[0].IsLatest {
		t.Errorf("vers[0] = %+v, want {Key:pages/alice/a.html VersionID:ver2 IsLatest:true}", vers[0])
	}
	if vers[1].Key != "pages/bob/b.html" || vers[1].VersionID != "dm1" || !vers[1].IsDeleteMark {
		t.Errorf("vers[1] = %+v, want {Key:pages/bob/b.html VersionID:dm1 IsDeleteMark:true}", vers[1])
	}
}

// GetObject returns the x-oss-meta-sha256 value via the Object.SHA256 field.
func TestOSSBackend_GetObject_SHA256Metadata(t *testing.T) {
	wantSHA := "deadbeef1234"
	wantBody := "page content"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("x-oss-meta-sha256", wantSHA)
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, wantBody) //nolint:errcheck
	}))
	defer srv.Close()

	back := newTestOSSBackend(srv.URL)
	rc, obj, err := back.GetObject(context.Background(), "pages/alice/page.html")
	if err != nil {
		t.Fatalf("GetObject: %v", err)
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	if string(body) != wantBody {
		t.Errorf("body = %q, want %q", string(body), wantBody)
	}
	if obj == nil {
		t.Fatal("obj is nil")
	}
	if obj.SHA256 != wantSHA {
		t.Errorf("obj.SHA256 = %q, want %q", obj.SHA256, wantSHA)
	}
}
