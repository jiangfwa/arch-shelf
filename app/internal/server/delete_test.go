package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jiangfwa/arch-shelf/app/internal/backup"
)

// countingDeleteBackend counts DeleteObject calls and can block the first one.
type countingDeleteBackend struct {
	backup.Backend
	mu      sync.Mutex
	deletes int
	entered chan struct{}
	release chan struct{}
}

func (b *countingDeleteBackend) DeleteObject(ctx context.Context, key string) error {
	b.mu.Lock()
	b.deletes++
	first := b.deletes == 1
	b.mu.Unlock()
	if first {
		close(b.entered)
		<-b.release
	}
	return b.Backend.DeleteObject(ctx, key)
}

// Two DELETEs of the same page at the same time: exactly one 204, one 404,
// and only one OSS delete marker.
func TestDelete_ConcurrentSamePage_One204One404(t *testing.T) {
	srv, dir, fsBack := newTestServer(t)
	cb := &countingDeleteBackend{Backend: fsBack, entered: make(chan struct{}), release: make(chan struct{})}
	srv.back = cb
	tok := newTok(t, dir, "alice")

	up := httptest.NewRequest("PUT", "/api/v1/pages/p.html", strings.NewReader("<title>p</title>"))
	up.Host = "admin.test"
	up.Header.Set("Authorization", "Bearer "+tok)
	uw := httptest.NewRecorder()
	srv.Handler().ServeHTTP(uw, up)
	if uw.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", uw.Code, uw.Body.String())
	}

	del := func() int {
		r := httptest.NewRequest("DELETE", "/api/v1/pages/p.html", nil)
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w.Code
	}

	codes := make(chan int, 2)
	go func() { codes <- del() }()
	<-cb.entered // first DELETE holds the page mutex inside DeleteObject
	go func() { codes <- del() }()
	close(cb.release)

	got := map[int]int{}
	for i := 0; i < 2; i++ {
		got[<-codes]++
	}
	if got[http.StatusNoContent] != 1 || got[http.StatusNotFound] != 1 {
		t.Fatalf("want one 204 and one 404, got %v", got)
	}
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.deletes != 1 {
		t.Fatalf("want 1 OSS delete, got %d", cb.deletes)
	}
}

// A symlinked user directory makes DELETE return 403 and leaves the target alone.
func TestDelete_SymlinkedUserDir_403(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")
	pages := filepath.Join(dir, "pages")
	os.MkdirAll(filepath.Join(pages, "bob"), 0o750)
	os.WriteFile(filepath.Join(pages, "bob", "p.html"), []byte("bob"), 0o640)
	if err := os.Symlink(filepath.Join(pages, "bob"), filepath.Join(pages, "alice")); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("DELETE", "/api/v1/pages/p.html", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(pages, "bob", "p.html")); err != nil {
		t.Fatalf("bob's page must stay: %v", err)
	}
}
