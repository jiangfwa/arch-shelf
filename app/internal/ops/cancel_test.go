package ops

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jiangfwa/arch-shelf/app/internal/backup"
)

// alice's folder is a symlink to bob's. OSS has a delete marker for
// pages/alice/p.html newer than bob's file. Reconcile must not delete bob's
// page and must not back bob's file up as alice's.
func TestReconcile_SymlinkedUserDir_LeavesTargetAlone(t *testing.T) {
	dir := t.TempDir()
	pages := filepath.Join(dir, "pages")
	os.MkdirAll(filepath.Join(pages, "bob"), 0o750)
	bobPage := filepath.Join(pages, "bob", "p.html")
	os.WriteFile(bobPage, []byte("bob"), 0o640)
	if err := os.Symlink(filepath.Join(pages, "bob"), filepath.Join(pages, "alice")); err != nil {
		t.Fatal(err)
	}

	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	body := []byte("old alice")
	if err := fsBack.PutObject(ctx, "pages/alice/p.html", bytes.NewReader(body), int64(len(body)), sha256s("old alice")); err != nil {
		t.Fatal(err)
	}
	if err := fsBack.DeleteObject(ctx, "pages/alice/p.html"); err != nil {
		t.Fatal(err)
	}
	kb := &keyRecordingBackend{Backend: fsBack}

	_ = RunReconcileWithMutex(newCfg(dir), kb, nil)

	if _, err := os.Stat(bobPage); err != nil {
		t.Fatalf("bob's page was removed through the symlink: %v", err)
	}
	// bob's own page is backed up under bob's key (that is normal). Nothing may
	// be written or deleted under alice's key through the link.
	for _, k := range kb.keys() {
		if strings.HasPrefix(k, "pages/alice/") {
			t.Fatalf("reconcile touched %s through the symlink", k)
		}
	}
}

type keyRecordingBackend struct {
	backup.Backend
	mu   sync.Mutex
	seen []string
}

func (b *keyRecordingBackend) PutObject(ctx context.Context, key string, r io.Reader, size int64, sha string) error {
	b.mu.Lock()
	b.seen = append(b.seen, key)
	b.mu.Unlock()
	return b.Backend.PutObject(ctx, key, r, size, sha)
}

func (b *keyRecordingBackend) DeleteObject(ctx context.Context, key string) error {
	b.mu.Lock()
	b.seen = append(b.seen, key)
	b.mu.Unlock()
	return b.Backend.DeleteObject(ctx, key)
}

func (b *keyRecordingBackend) keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.seen...)
}

// A cancelled context stops reconcile and reports failure.
func TestReconcile_CancelledContext_Fails(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "p.html"), []byte("x"), 0o640)
	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunReconcileCtx(ctx, newCfg(dir), fsBack, nil); err == nil {
		t.Fatal("want an error after cancel")
	}
}

// A cancelled run skips the cleanup pass: an expired token stays.
func TestReconcile_Cancelled_SkipsCleanup(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	tokDir := filepath.Join(dir, "system", "tokens", "alice")
	os.MkdirAll(tokDir, 0o750)
	expired := filepath.Join(tokDir, strings.Repeat("a", 64)+".json")
	os.WriteFile(expired, []byte(`{"name":"old","created_at":"2020-01-01T00:00:00Z","expires_at":"2020-02-01T00:00:00Z"}`), 0o640)
	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seedOSS(t, fsBack, "pages/alice/p.html", "x")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunReconcileCtx(ctx, newCfg(dir), fsBack, nil); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(expired); err != nil {
		t.Fatal("cleanup ran after cancel")
	}
}

// cancelOnPutBackend cancels the run while the last page's PUT is in flight.
type cancelOnPutBackend struct {
	backup.Backend
	cancel context.CancelFunc
}

func (b *cancelOnPutBackend) PutObject(ctx context.Context, key string, r io.Reader, size int64, sha string) error {
	b.cancel()
	// The page context must survive the run's cancel.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return b.Backend.PutObject(ctx, key, r, size, sha)
}

func expiredToken(t *testing.T, dir string) string {
	t.Helper()
	tokDir := filepath.Join(dir, "system", "tokens", "alice")
	os.MkdirAll(tokDir, 0o750)
	p := filepath.Join(tokDir, strings.Repeat("b", 64)+".json")
	os.WriteFile(p, []byte(`{"name":"old","created_at":"2020-01-01T00:00:00Z","expires_at":"2020-02-01T00:00:00Z"}`), 0o640)
	return p
}

// A signal during the only page's PUT: the PUT finishes, the run fails and
// cleanup is skipped.
func TestReconcile_CancelDuringLastPut(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "only.html"), []byte("only"), 0o640)
	expired := expiredToken(t, dir)
	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cb := &cancelOnPutBackend{Backend: fsBack, cancel: cancel}

	if err := RunReconcileCtx(ctx, newCfg(dir), cb, nil); err == nil {
		t.Fatal("want an error: the run was cancelled")
	}
	objs, err := fsBack.ListObjects(context.Background(), "pages/")
	if err != nil || len(objs) != 1 {
		t.Fatalf("the PUT in progress must finish: objs=%v err=%v", objs, err)
	}
	if _, err := os.Stat(expired); err != nil {
		t.Fatal("cleanup ran after cancel")
	}
}

// No pages at all and an already cancelled context: no cleanup, an error.
func TestReconcile_CancelledWithNoPages(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)
	expired := expiredToken(t, dir)
	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunReconcileCtx(ctx, newCfg(dir), fsBack, nil); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(expired); err != nil {
		t.Fatal("cleanup ran after cancel")
	}
}
