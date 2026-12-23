package ops

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiangfwa/arch-shelf/app/internal/backup"
)

// brokenBodyBackend returns a body that fails half way (a remote error).
type brokenBodyBackend struct{ backup.Backend }

type failingReader struct{ n int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, errors.New("connection reset")
	}
	r.n = 0
	copy(p, "partial")
	return 7, nil
}

func (b brokenBodyBackend) GetObject(ctx context.Context, key string) (io.ReadCloser, *backup.Object, error) {
	return io.NopCloser(&failingReader{n: 1}), &backup.Object{Key: key}, nil
}

func seedOSS(t *testing.T, back backup.Backend, key, body string) {
	t.Helper()
	if err := back.PutObject(context.Background(), key, strings.NewReader(body), int64(len(body)), sha256s(body)); err != nil {
		t.Fatal(err)
	}
}

func TestIsRemoteOSSErr_OnlyWrapper(t *testing.T) {
	if isRemoteOSSErr(errors.New("no space left on device")) {
		t.Fatal("a plain error must count as local")
	}
	if !isRemoteOSSErr(&remoteOSSError{cause: errors.New("timeout")}) {
		t.Fatal("the wrapper must count as remote")
	}
}

// A body read that fails is remote: with an existing page, restore warns and
// succeeds; with no page at all, restore fails.
func TestRestore_RemoteBodyError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		havePage bool
		wantErr  bool
	}{{"pages present", true, false}, {"pages empty", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
			if tc.havePage {
				os.WriteFile(filepath.Join(dir, "pages", "alice", "keep.html"), []byte("k"), 0o640)
			}
			fsBack, err := backup.NewFSBackend(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			seedOSS(t, fsBack, "pages/alice/missing.html", "body")
			err = RunRestore(newCfg(dir), brokenBodyBackend{fsBack})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, tc.wantErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "pages", "alice", "missing.html")); statErr == nil {
				t.Fatal("a half-read page must not be published")
			}
		})
	}
}

// A local write failure is never treated as remote, even when pages exist.
func TestRestore_LocalWriteError_Fails(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	alice := filepath.Join(dir, "pages", "alice")
	os.MkdirAll(alice, 0o750)
	os.WriteFile(filepath.Join(alice, "keep.html"), []byte("k"), 0o640)
	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seedOSS(t, fsBack, "pages/alice/missing.html", "body")
	os.Chmod(alice, 0o550) // temp file cannot be created
	defer os.Chmod(alice, 0o750)
	if err := RunRestore(newCfg(dir), fsBack); err == nil {
		t.Fatal("a NAS write failure must fail restore")
	}
}
