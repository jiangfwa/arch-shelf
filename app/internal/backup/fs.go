package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// FSBackend is a filesystem-based fake for local dev and tests. It models
// versioned objects and delete markers using metadata JSON files.
type FSBackend struct {
	mu  sync.Mutex
	dir string
}

// NewFSBackend creates a new FSBackend rooted at dir.
func NewFSBackend(dir string) (*FSBackend, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &FSBackend{dir: dir}, nil
}

type fsVersion struct {
	Key          string    `json:"key"`
	VersionID    string    `json:"version_id"`
	IsLatest     bool      `json:"is_latest"`
	IsDeleteMark bool      `json:"is_delete_mark"`
	LastModified time.Time `json:"last_modified"`
	SHA256       string    `json:"sha256,omitempty"`
	DataFile     string    `json:"data_file,omitempty"` // relative path under dir
}

func (b *FSBackend) versionDir(key string) string {
	safe := strings.ReplaceAll(key, "/", "__")
	return filepath.Join(b.dir, ".versions", safe)
}

func (b *FSBackend) loadVersions(key string) ([]fsVersion, error) {
	dir := b.versionDir(key)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var vers []fsVersion
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var v fsVersion
		if err := json.Unmarshal(data, &v); err != nil {
			continue
		}
		vers = append(vers, v)
	}
	sort.Slice(vers, func(i, j int) bool {
		return vers[i].LastModified.Before(vers[j].LastModified)
	})
	return vers, nil
}

func (b *FSBackend) saveVersion(v fsVersion) error {
	dir := b.versionDir(v.Key)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, v.VersionID+".json")
	return os.WriteFile(path, data, 0o640)
}

func (b *FSBackend) markAllNotLatest(key string) error {
	vers, err := b.loadVersions(key)
	if err != nil {
		return err
	}
	for _, v := range vers {
		if v.IsLatest {
			v.IsLatest = false
			if err := b.saveVersion(v); err != nil {
				return err
			}
		}
	}
	return nil
}

func newVersionID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func (b *FSBackend) PutObject(ctx context.Context, key string, r io.Reader, size int64, sha256hex string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.markAllNotLatest(key); err != nil {
		return err
	}

	dataFile := fmt.Sprintf("data_%s_%s", strings.ReplaceAll(key, "/", "__"), newVersionID())
	dataPath := filepath.Join(b.dir, dataFile)
	if err := os.WriteFile(dataPath, data, 0o640); err != nil {
		return err
	}

	v := fsVersion{
		Key:          key,
		VersionID:    newVersionID(),
		IsLatest:     true,
		IsDeleteMark: false,
		LastModified: time.Now().UTC(),
		SHA256:       sha256hex,
		DataFile:     dataFile,
	}
	return b.saveVersion(v)
}

func (b *FSBackend) GetObject(ctx context.Context, key string) (io.ReadCloser, *Object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	vers, err := b.loadVersions(key)
	if err != nil {
		return nil, nil, err
	}
	for i := len(vers) - 1; i >= 0; i-- {
		v := vers[i]
		if !v.IsLatest {
			continue
		}
		if v.IsDeleteMark {
			return nil, nil, fmt.Errorf("NoSuchKey: %s", key)
		}
		dataPath := filepath.Join(b.dir, v.DataFile)
		data, err := os.ReadFile(dataPath)
		if err != nil {
			return nil, nil, err
		}
		obj := &Object{
			Key:          key,
			Size:         int64(len(data)),
			LastModified: v.LastModified,
			SHA256:       v.SHA256,
		}
		return io.NopCloser(bytes.NewReader(data)), obj, nil
	}
	return nil, nil, fmt.Errorf("NoSuchKey: %s", key)
}

func (b *FSBackend) DeleteObject(ctx context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.markAllNotLatest(key); err != nil {
		return err
	}
	v := fsVersion{
		Key:          key,
		VersionID:    newVersionID(),
		IsLatest:     true,
		IsDeleteMark: true,
		LastModified: time.Now().UTC(),
	}
	return b.saveVersion(v)
}

func (b *FSBackend) ListObjects(ctx context.Context, prefix string) ([]Object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	keys, err := b.allKeys()
	if err != nil {
		return nil, err
	}
	var result []Object
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		vers, err := b.loadVersions(key)
		if err != nil {
			continue
		}
		for i := len(vers) - 1; i >= 0; i-- {
			v := vers[i]
			if !v.IsLatest {
				continue
			}
			if v.IsDeleteMark {
				break
			}
			dataPath := filepath.Join(b.dir, v.DataFile)
			fi, _ := os.Stat(dataPath)
			var size int64
			if fi != nil {
				size = fi.Size()
			}
			result = append(result, Object{
				Key:          key,
				Size:         size,
				LastModified: v.LastModified,
				SHA256:       v.SHA256,
			})
			break
		}
	}
	return result, nil
}

func (b *FSBackend) ListObjectVersions(ctx context.Context, prefix string) ([]VersionEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	keys, err := b.allKeys()
	if err != nil {
		return nil, err
	}
	var result []VersionEntry
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		vers, err := b.loadVersions(key)
		if err != nil {
			continue
		}
		for _, v := range vers {
			result = append(result, VersionEntry{
				Key:          v.Key,
				VersionID:    v.VersionID,
				IsLatest:     v.IsLatest,
				IsDeleteMark: v.IsDeleteMark,
				LastModified: v.LastModified,
				// SHA256 intentionally omitted: real OSS ListObjectVersions
				// does not return object metadata. Tests must HEAD separately.
			})
		}
	}
	return result, nil
}

// allKeys returns deduplicated keys that have version entries.
func (b *FSBackend) allKeys() ([]string, error) {
	versDir := filepath.Join(b.dir, ".versions")
	entries, err := os.ReadDir(versDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var keys []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// decode key from safe name
		key := strings.ReplaceAll(e.Name(), "__", "/")
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys, nil
}
