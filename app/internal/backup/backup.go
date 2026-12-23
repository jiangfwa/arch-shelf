// Package backup defines the Backend interface and version-aware types used by
// restore and reconcile.
package backup

import (
	"context"
	"io"
	"time"
)

// Object is a current (non-deleted) object in backup storage.
type Object struct {
	Key          string
	Size         int64
	LastModified time.Time
	SHA256       string // from x-oss-meta-sha256, may be empty
}

// VersionEntry represents one entry in the version history of a key.
type VersionEntry struct {
	Key          string
	VersionID    string
	IsLatest     bool
	IsDeleteMark bool
	LastModified time.Time
	SHA256       string // empty for delete markers
}

// Backend is the interface implemented by both the OSS backend and the fs fake.
type Backend interface {
	// PutObject uploads data with its SHA-256 hex as metadata.
	PutObject(ctx context.Context, key string, r io.Reader, size int64, sha256hex string) error

	// GetObject returns a reader for the object. Caller must close it.
	// The returned Object contains sha256 from metadata.
	GetObject(ctx context.Context, key string) (io.ReadCloser, *Object, error)

	// DeleteObject adds a delete marker (versioned bucket).
	DeleteObject(ctx context.Context, key string) error

	// ListObjects returns current (non-deleted) objects with the given prefix.
	ListObjects(ctx context.Context, prefix string) ([]Object, error)

	// ListObjectVersions returns all version entries (including delete markers)
	// for objects with the given prefix. Only IsLatest entries matter for
	// reconcile; callers must discard non-latest entries while paging.
	// NOTE: VersionEntry.SHA256 is intentionally empty here (matching real OSS
	// behaviour where ListObjectVersions does not return object metadata).
	// Use GetObject to retrieve SHA256 for a specific key.
	ListObjectVersions(ctx context.Context, prefix string) ([]VersionEntry, error)
}
