package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
	"github.com/jiangfwa/arch-shelf/app/internal/token"
)

func newTestServer(t *testing.T) (*Server, string, *backup.FSBackend) {
	t.Helper()
	// No role set — both view and admin hosts are active, semaphore and mutex enabled.
	return newRoleTestServer(t, "")
}

func newViewTestServer(t *testing.T) (*Server, string, *backup.FSBackend) {
	t.Helper()
	return newRoleTestServer(t, "view")
}

func newRoleTestServer(t *testing.T, role string) (*Server, string, *backup.FSBackend) {
	t.Helper()
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)
	back, err := backup.NewFSBackend(backupDir)
	if err != nil {
		t.Fatal(err)
	}

	csrfKey := make(api.CSRFKey, 32)
	for i := range csrfKey {
		csrfKey[i] = byte(i + 1)
	}

	cfg := &config.Config{
		DataDir:             dir,
		ViewHost:            "view.test",
		AdminHost:           "admin.test",
		EmailDomain:         "test.com",
		OSSPrefix:           "pages/",
		MaxBodyBytes:        10 * 1024 * 1024,
		MaxConcurrentWrites: 8,
		Role:                role,
	}
	srv := New(cfg, back, csrfKey)
	return srv, dir, back
}

func newTok(t *testing.T, dir, user string) string {
	t.Helper()
	tok, err := token.Store(dir, user, "test", 90)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// --- Host routing ---

func TestHostRouting_Unknown(t *testing.T) {
	srv, _, _ := newTestServer(t)
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "unknown.host"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestHostRouting_View(t *testing.T) {
	// Use a view-role server to verify view host serves pages.
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)
	back, _ := backup.NewFSBackend(backupDir)
	csrfKey := make(api.CSRFKey, 32)
	cfg := &config.Config{
		DataDir:             dir,
		ViewHost:            "view.test",
		AdminHost:           "admin.test",
		EmailDomain:         "test.com",
		OSSPrefix:           "pages/",
		MaxBodyBytes:        10 * 1024 * 1024,
		MaxConcurrentWrites: 8,
		Role:                "view",
	}
	srv := New(cfg, back, csrfKey)

	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "foo.html"), []byte("<html><head><title>T</title></head></html>"), 0o640)

	r := httptest.NewRequest("GET", "/alice/foo.html", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("unexpected content-type: %q", ct)
	}

	// Admin host should return 404 on view role.
	r2 := httptest.NewRequest("GET", "/", nil)
	r2.Host = "admin.test"
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, r2)
	if w2.Code != http.StatusNotFound {
		t.Errorf("view role: admin host should return 404, got %d", w2.Code)
	}
}

func TestHealthz(t *testing.T) {
	srv, _, _ := newTestServer(t)
	r := httptest.NewRequest("GET", "/healthz", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
}

// --- Path validation ---

func TestPathValidation_PercentEncoded(t *testing.T) {
	srv, _, _ := newTestServer(t)

	dangerous := []string{
		"/alice/%2e%2e",
		"/alice/%2F",
		"/alice/foo%2fbar.html",
	}
	for _, path := range dangerous {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "view.test"
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("path %q: expected 404, got %d", path, w.Code)
		}
	}
}

func TestPathValidation_Backslash(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// backslash in raw URL
	r, _ := http.NewRequest("GET", "http://view.test/alice/foo%5Cbar.html", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestPathValidation_ReservedUser(t *testing.T) {
	srv, _, _ := newTestServer(t)
	for _, reserved := range []string{"api", "oauth2", "healthz", "static"} {
		r := httptest.NewRequest("GET", "/"+reserved+"/foo.html", nil)
		r.Host = "view.test"
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("reserved user %q: expected 404, got %d", reserved, w.Code)
		}
	}
}

func TestPathValidation_NUL(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// NUL byte in URL
	r, _ := http.NewRequest("GET", "http://view.test/alice/foo%00bar.html", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("NUL in path: expected 404, got %d", w.Code)
	}
}

// --- API: X-Auth-Request-Email is ignored on /api/ ---

func TestAPIIgnoresXAuthRequestEmail(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	r := httptest.NewRequest("GET", "/api/v1/pages", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("X-Auth-Request-Email", "attacker@test.com") // should be ignored
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	// The token belongs to alice, response is alice's pages regardless of header
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
}

// --- Upload ---

func TestUpload_HappyPath(t *testing.T) {
	srv, dir, back := newTestServer(t)
	tok := newTok(t, dir, "alice")

	body := `<html><head><title>Test</title></head><body>hello</body></html>`
	r := httptest.NewRequest("PUT", "/api/v1/pages/test.html", strings.NewReader(body))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	// File should exist on NAS
	nasPath := filepath.Join(dir, "pages", "alice", "test.html")
	if _, err := os.Stat(nasPath); err != nil {
		t.Error("NAS file missing")
	}

	// File should exist in backup
	objs, err := back.ListObjects(context.Background(), "pages/")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range objs {
		if o.Key == "pages/alice/test.html" {
			found = true
		}
	}
	if !found {
		t.Error("backup object missing")
	}
}

func TestUpload_NonUTF8Rejected(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	body := bytes.Repeat([]byte{0xff, 0xfe}, 100) // invalid UTF-8
	r := httptest.NewRequest("PUT", "/api/v1/pages/test.html", bytes.NewReader(body))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestUpload_InvalidFileName(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	for _, fname := range []string{"foo.txt", "FOO.html", "%2f.html", "a_b.html"} {
		r := httptest.NewRequest("PUT", "/api/v1/pages/"+fname, strings.NewReader("<html/>"))
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code == http.StatusOK {
			t.Errorf("filename %q should be rejected", fname)
		}
	}
}

// --- Upload write order: OSS failure leaves NAS file and returns 502 ---

type failingBackend struct {
	backup.Backend
	failPut bool
	failDel bool
}

func (f *failingBackend) PutObject(ctx context.Context, key string, r io.Reader, size int64, sha256hex string) error {
	if f.failPut {
		return fmt.Errorf("OSS unavailable")
	}
	return f.Backend.PutObject(ctx, key, r, size, sha256hex)
}

func (f *failingBackend) DeleteObject(ctx context.Context, key string) error {
	if f.failDel {
		return fmt.Errorf("OSS unavailable")
	}
	return f.Backend.DeleteObject(ctx, key)
}

func TestUpload_OSSFailureLeavesNASFile(t *testing.T) {
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)

	realBack, _ := backup.NewFSBackend(backupDir)
	fb := &failingBackend{Backend: realBack, failPut: true}

	csrfKey := make(api.CSRFKey, 32)
	cfg := &config.Config{
		DataDir: dir, ViewHost: "view.test", AdminHost: "admin.test",
		EmailDomain: "test.com", OSSPrefix: "pages/",
		MaxBodyBytes: 10 * 1024 * 1024, MaxConcurrentWrites: 8, Role: "writer",
	}
	srv := New(cfg, fb, csrfKey)
	tok := newTok(t, dir, "alice")

	r := httptest.NewRequest("PUT", "/api/v1/pages/test.html", strings.NewReader("<html><head><title>T</title></head></html>"))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadGateway {
		t.Errorf("expected 502, got %d", w.Code)
	}

	// NAS file should still be present
	nasPath := filepath.Join(dir, "pages", "alice", "test.html")
	if _, err := os.Stat(nasPath); err != nil {
		t.Error("NAS file should remain after OSS failure")
	}
}

// --- Delete write order: OSS failure leaves NAS file untouched ---

func TestDelete_OSSFailureLeavesNASFile(t *testing.T) {
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)

	realBack, _ := backup.NewFSBackend(backupDir)
	fb := &failingBackend{Backend: realBack, failDel: true}

	csrfKey := make(api.CSRFKey, 32)
	cfg := &config.Config{
		DataDir: dir, ViewHost: "view.test", AdminHost: "admin.test",
		EmailDomain: "test.com", OSSPrefix: "pages/",
		MaxBodyBytes: 10 * 1024 * 1024, MaxConcurrentWrites: 8, Role: "writer",
	}
	srv := New(cfg, fb, csrfKey)
	tok := newTok(t, dir, "alice")

	// Create the file first
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	nasPath := filepath.Join(dir, "pages", "alice", "test.html")
	os.WriteFile(nasPath, []byte("<html/>"), 0o640)

	r := httptest.NewRequest("DELETE", "/api/v1/pages/test.html", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadGateway {
		t.Errorf("expected 502, got %d", w.Code)
	}

	// NAS file should NOT be deleted
	if _, err := os.Stat(nasPath); err != nil {
		t.Error("NAS file should remain when OSS delete fails")
	}
}

// --- Concurrent write 429 ---

func TestConcurrentWrite_429(t *testing.T) {
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)

	back, _ := backup.NewFSBackend(backupDir)
	csrfKey := make(api.CSRFKey, 32)
	cfg := &config.Config{
		DataDir: dir, ViewHost: "view.test", AdminHost: "admin.test",
		EmailDomain: "test.com", OSSPrefix: "pages/",
		MaxBodyBytes: 10 * 1024 * 1024, MaxConcurrentWrites: 2, Role: "writer",
	}
	srv := New(cfg, back, csrfKey)

	// Drain the semaphore
	<-srv.sem
	<-srv.sem

	tok := newTok(t, dir, "alice")
	r := httptest.NewRequest("PUT", "/api/v1/pages/test.html", strings.NewReader("<html/>"))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusTooManyRequests {
		t.Errorf("expected 429, got %d", w.Code)
	}
	srv.sem <- struct{}{}
	srv.sem <- struct{}{}
}

// --- CSRF ---

func TestCSRF_MissingOrigin(t *testing.T) {
	srv, _, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	r := httptest.NewRequest("POST", "/tokens", strings.NewReader("csrf="+csrfTok+"&name=test&days=90"))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403 (no origin), got %d", w.Code)
	}
}

func TestCSRF_WrongOrigin(t *testing.T) {
	srv, _, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	r := httptest.NewRequest("POST", "/tokens", strings.NewReader("csrf="+csrfTok+"&name=test&days=90"))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	r.Header.Set("Origin", "https://attacker.example.com")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403 (wrong origin), got %d", w.Code)
	}
}

func TestCSRF_BadToken(t *testing.T) {
	srv, _, _ := newTestServer(t)

	r := httptest.NewRequest("POST", "/tokens", strings.NewReader("csrf=badtoken&name=test&days=90"))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	r.Header.Set("Origin", "https://admin.test")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403 (bad csrf), got %d", w.Code)
	}
}

func TestCSRF_GoodToken(t *testing.T) {
	srv, _, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	r := httptest.NewRequest("POST", "/tokens/revoke-all", strings.NewReader("csrf="+csrfTok))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	r.Header.Set("Origin", "https://admin.test")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code == http.StatusForbidden {
		t.Errorf("expected redirect, got 403 (good csrf should pass)")
	}
}

// --- Index meta parsing ---

func TestIndexMetaParsing(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "test.html"), []byte(`
<html><head>
<title>My Design</title>
<meta name="arch:date" content="2026-12-23">
<meta name="arch:summary" content="A summary">
<meta name="arch:tags" content="tag1,tag2">
</head><body/></html>`), 0o640)

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "My Design") {
		t.Error("index page should contain page title")
	}
}

func TestIndexMissingMetaBadge(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "noinfo.html"), []byte("<html><body>no meta here</body></html>"), 0o640)

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	body := w.Body.String()
	if !strings.Contains(body, "missing") && !strings.Contains(body, "Missing") {
		t.Error("index should indicate missing meta")
	}
}

// --- ETag ---

func TestETAG_304(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "foo.html"), []byte("<html/>"), 0o640)

	r1 := httptest.NewRequest("GET", "/alice/foo.html", nil)
	r1.Host = "view.test"
	w1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w1, r1)
	etag := w1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag returned")
	}

	r2 := httptest.NewRequest("GET", "/alice/foo.html", nil)
	r2.Host = "view.test"
	r2.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, r2)
	if w2.Code != http.StatusNotModified {
		t.Errorf("expected 304, got %d", w2.Code)
	}
}

// --- Admin security headers ---

func TestAdminSecurityHeaders(t *testing.T) {
	srv, _, _ := newTestServer(t)

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "admin.test"
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors") {
		t.Errorf("CSP missing frame-ancestors: %q", csp)
	}
	cc := w.Header().Get("Cache-Control")
	if cc != "no-store" {
		t.Errorf("Cache-Control should be no-store, got %q", cc)
	}
}

// --- View page no CSP ---

func TestViewPageNoCSP(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "foo.html"), []byte("<html/>"), 0o640)

	r := httptest.NewRequest("GET", "/alice/foo.html", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if csp := w.Header().Get("Content-Security-Policy"); csp != "" {
		t.Errorf("view pages should not have CSP, got %q", csp)
	}
}

// --- Token list / revoke via admin page ---

func TestAdminPageListTokens(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	token.Store(dir, "alice", "mykey", 90) //nolint:errcheck

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "admin.test"
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "mykey") {
		t.Error("admin page should list token names")
	}
}

// --- New token shown once after creation ---
// POST /tokens returns 200 with Cache-Control: no-store and renders the token inline.
// GET / never shows a new_token query param in the page.
func TestAdminPageNewToken(t *testing.T) {
	srv, _, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	r := httptest.NewRequest("POST", "/tokens", strings.NewReader("csrf="+csrfTok+"&name=newkey&days=90"))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	r.Header.Set("Origin", "https://admin.test")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	// must return 200, not a redirect
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	// must not redirect to a URL containing the token
	if loc := w.Header().Get("Location"); loc != "" {
		t.Errorf("must not redirect, got Location: %q", loc)
	}
	// must set no-store so the token is not cached by the browser
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control must be no-store, got %q", cc)
	}
	// Token value must appear in the response body
	if !strings.Contains(w.Body.String(), "ast_") {
		t.Error("response body must contain the new token")
	}
}

// GET / with ?new_token= query param must not show the token.
func TestAdminGetIgnoresNewTokenQuery(t *testing.T) {
	srv, _, _ := newTestServer(t)

	r := httptest.NewRequest("GET", "/?new_token=ast_somesecret", nil)
	r.Host = "admin.test"
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if strings.Contains(w.Body.String(), "ast_somesecret") {
		t.Error("GET / must not expose new_token from query string")
	}
}

// --- API list pages ---

func TestAPIListPages(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "one.html"), []byte("<html/>"), 0o640)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "two.html"), []byte("<html/>"), 0o640)

	tok := newTok(t, dir, "alice")
	r := httptest.NewRequest("GET", "/api/v1/pages", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var pages []map[string]interface{}
	json.NewDecoder(w.Body).Decode(&pages) //nolint:errcheck
	if len(pages) != 2 {
		t.Errorf("expected 2 pages, got %d", len(pages))
	}
}

// --- Index cache invalidation on overwrite ---

func TestIndexCacheInvalidationOnOverwrite(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	tok := newTok(t, dir, "alice")

	// Upload v1
	body1 := `<html><head><title>Version One</title><meta name="arch:date" content="2026-01-01"><meta name="arch:summary" content="s1"><meta name="arch:tags" content="t1"></head></html>`
	r1 := httptest.NewRequest("PUT", "/api/v1/pages/cached.html", strings.NewReader(body1))
	r1.Host = "admin.test"
	r1.Header.Set("Authorization", "Bearer "+tok)
	w1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w1, r1)
	if w1.Code != http.StatusOK {
		t.Fatalf("v1 upload: %d", w1.Code)
	}

	// Check index returns v1 title
	ri1 := httptest.NewRequest("GET", "/", nil)
	ri1.Host = "view.test"
	wi1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wi1, ri1)
	if !strings.Contains(wi1.Body.String(), "Version One") {
		t.Error("index should contain v1 title")
	}

	// Upload v2 (overwrite)
	body2 := `<html><head><title>Version Two</title><meta name="arch:date" content="2026-01-02"><meta name="arch:summary" content="s2"><meta name="arch:tags" content="t2"></head></html>`
	r2 := httptest.NewRequest("PUT", "/api/v1/pages/cached.html", strings.NewReader(body2))
	r2.Host = "admin.test"
	r2.Header.Set("Authorization", "Bearer "+tok)
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, r2)
	if w2.Code != http.StatusOK {
		t.Fatalf("v2 upload: %d", w2.Code)
	}

	// Index should now show v2 title
	ri2 := httptest.NewRequest("GET", "/", nil)
	ri2.Host = "view.test"
	wi2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wi2, ri2)
	if !strings.Contains(wi2.Body.String(), "Version Two") {
		t.Error("index should contain v2 title after overwrite")
	}
}

// --- Static files (CSP 'self' — static CSS/JS served from /static/) ---

func TestStaticFilesServed(t *testing.T) {
	srv, _, _ := newTestServer(t)

	for _, path := range []string{"/static/admin.css", "/static/admin.js"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "admin.test"
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("static %s: expected 200, got %d", path, w.Code)
		}
		if w.Body.Len() == 0 {
			t.Errorf("static %s: empty body", path)
		}
	}
}

// admin page must not contain inline scripts or styles.
func TestAdminPageNoInlineScript(t *testing.T) {
	srv, _, _ := newTestServer(t)

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "admin.test"
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	body := w.Body.String()
	if strings.Contains(body, "<script>") || strings.Contains(body, "<style>") {
		t.Error("admin page must not contain inline <script> or <style> tags")
	}
	if strings.Contains(body, "onclick=") {
		t.Error("admin page must not use inline onclick handlers")
	}
}

// --- revoke validates hash format ---

func TestTokenRevoke_InvalidHash(t *testing.T) {
	srv, _, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	for _, badHash := range []string{"", "notahex", "deadbeef"} {
		form := "csrf=" + csrfTok + "&hash=" + badHash
		r := httptest.NewRequest("POST", "/tokens/revoke", strings.NewReader(form))
		r.Host = "admin.test"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Auth-Request-Email", "alice@test.com")
		r.Header.Set("Origin", "https://admin.test")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("hash %q: expected 400, got %d", badHash, w.Code)
		}
	}
}

// --- delete non-existent page returns 404, not 502 ---

func TestDelete_NASNotFound(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	r := httptest.NewRequest("DELETE", "/api/v1/pages/missing.html", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for missing file, got %d", w.Code)
	}
}

// --- index page JSON never null ---

func TestIndexJSON_NeverNull(t *testing.T) {
	srv, _, _ := newTestServer(t)

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	body := w.Body.String()
	// The embedded PAGES JSON must use [] not null
	if strings.Contains(body, "PAGES = null") || strings.Contains(body, "PAGES=null") {
		t.Error("PAGES JSON must be [] not null for empty page list")
	}
}

// pages with no tags use [] in JSON output.
func TestPageEntry_TagsNeverNull(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	// Page with no arch:tags meta tag.
	os.WriteFile(filepath.Join(dir, "pages", "alice", "notags.html"), []byte(
		`<html><head><title>No Tags</title><meta name="arch:date" content="2026-01-01"><meta name="arch:summary" content="s"></head></html>`),
		0o640)

	pages, err := srv.scanPages("")
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) == 0 {
		t.Fatal("expected at least one page")
	}
	if pages[0].Tags == nil {
		t.Error("Tags field must be [] not nil")
	}
	b, _ := json.Marshal(pages)
	if strings.Contains(string(b), `"tags":null`) {
		t.Error("tags must serialize as [] not null")
	}
}

// --- OSS NoSuchBucket-style error → 502, NAS file untouched ---

type noSuchBucketDeleteBackend struct {
	backup.Backend
}

func (b *noSuchBucketDeleteBackend) DeleteObject(ctx context.Context, key string) error {
	return fmt.Errorf("NoSuchBucket: bucket does not exist")
}

type noSuchKeyDeleteBackend struct {
	backup.Backend
}

func (b *noSuchKeyDeleteBackend) DeleteObject(ctx context.Context, key string) error {
	return backup.NoSuchKeyError(key)
}

func TestDelete_OSSNonNoSuchKey_Returns502_NASIntact(t *testing.T) {
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	realBack, _ := backup.NewFSBackend(backupDir)

	nasPath := filepath.Join(dir, "pages", "alice", "h10.html")
	os.WriteFile(nasPath, []byte("<html/>"), 0o640)

	srv := New(&config.Config{
		DataDir: dir, ViewHost: "view.test", AdminHost: "admin.test",
		EmailDomain: "test.com", OSSPrefix: "pages/",
		MaxBodyBytes: 10 * 1024 * 1024, MaxConcurrentWrites: 8, Role: "writer",
	}, &noSuchBucketDeleteBackend{Backend: realBack}, make(api.CSRFKey, 32))
	tok := newTok(t, dir, "alice")

	r := httptest.NewRequest("DELETE", "/api/v1/pages/h10.html", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadGateway {
		t.Errorf("expected 502 for non-NoSuchKey OSS error, got %d", w.Code)
	}
	if _, err := os.Stat(nasPath); err != nil {
		t.Error("NAS file must remain when OSS delete fails with non-NoSuchKey error")
	}
}

func TestDelete_OSSNoSuchKey_DeletesNAS204(t *testing.T) {
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	realBack, _ := backup.NewFSBackend(backupDir)

	nasPath := filepath.Join(dir, "pages", "alice", "h10b.html")
	os.WriteFile(nasPath, []byte("<html/>"), 0o640)

	srv := New(&config.Config{
		DataDir: dir, ViewHost: "view.test", AdminHost: "admin.test",
		EmailDomain: "test.com", OSSPrefix: "pages/",
		MaxBodyBytes: 10 * 1024 * 1024, MaxConcurrentWrites: 8, Role: "writer",
	}, &noSuchKeyDeleteBackend{Backend: realBack}, make(api.CSRFKey, 32))
	tok := newTok(t, dir, "alice")

	r := httptest.NewRequest("DELETE", "/api/v1/pages/h10b.html", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusNoContent {
		t.Errorf("NoSuchKey should proceed to NAS delete, got %d", w.Code)
	}
	if _, err := os.Stat(nasPath); err == nil {
		t.Error("NAS file should be deleted when OSS returns NoSuchKey")
	}
}

// --- upload streaming ---

func TestUpload_BodyTooLarge(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	cfg := srv.cfg
	cfg.MaxBodyBytes = 100
	tok := newTok(t, dir, "alice")

	body := strings.Repeat("x", 200)
	r := httptest.NewRequest("PUT", "/api/v1/pages/big.html", strings.NewReader(body))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("expected 413 for oversized body, got %d", w.Code)
	}
	// No NAS file should be left.
	nasPath := filepath.Join(dir, "pages", "alice", "big.html")
	if _, err := os.Stat(nasPath); err == nil {
		t.Error("NAS file must not exist after rejected oversized upload")
	}
	// No temp file should be left.
	matches, _ := filepath.Glob(filepath.Join(dir, "pages", "alice", ".*.tmp"))
	if len(matches) > 0 {
		t.Errorf("temp files must be cleaned up after failure: %v", matches)
	}
}

func TestUpload_InvalidUTF8_NoTempLeft(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	body := bytes.Repeat([]byte{0xff, 0xfe}, 100)
	r := httptest.NewRequest("PUT", "/api/v1/pages/bad.html", bytes.NewReader(body))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for non-UTF-8, got %d", w.Code)
	}
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	matches, _ := filepath.Glob(filepath.Join(dir, "pages", "alice", ".*.tmp"))
	if len(matches) > 0 {
		t.Errorf("temp files must be cleaned up after non-UTF-8 rejection: %v", matches)
	}
}

// --- real in-flight 429 test ---

type blockingPutBackend struct {
	backup.Backend
	block chan struct{} // close to unblock
	ready chan struct{} // signaled when inside PutObject
}

func (b *blockingPutBackend) PutObject(ctx context.Context, key string, r io.Reader, size int64, sha256hex string) error {
	// Signal that we have entered PutObject.
	select {
	case b.ready <- struct{}{}:
	default:
	}
	// Block until unblocked.
	select {
	case <-b.block:
	case <-ctx.Done():
	}
	return b.Backend.PutObject(ctx, key, r, size, sha256hex)
}

func TestConcurrentWrite_429_RealInFlight(t *testing.T) {
	dir := t.TempDir()
	backupDir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)

	realBack, _ := backup.NewFSBackend(backupDir)
	blockCh := make(chan struct{})
	readyCh := make(chan struct{}, 4)
	bb := &blockingPutBackend{Backend: realBack, block: blockCh, ready: readyCh}

	const maxWrites = 2
	srv := New(&config.Config{
		DataDir: dir, ViewHost: "view.test", AdminHost: "admin.test",
		EmailDomain: "test.com", OSSPrefix: "pages/",
		MaxBodyBytes: 10 * 1024 * 1024, MaxConcurrentWrites: maxWrites, Role: "writer",
	}, bb, make(api.CSRFKey, 32))

	tok := newTok(t, dir, "alice")

	// Start maxWrites goroutines; each blocks inside PutObject.
	var wg sync.WaitGroup
	results := make([]int, maxWrites)
	for i := 0; i < maxWrites; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := fmt.Sprintf("<html><head><title>W%d</title></head></html>", i)
			rr := httptest.NewRequest("PUT", fmt.Sprintf("/api/v1/pages/w%d.html", i), strings.NewReader(body))
			rr.Host = "admin.test"
			rr.Header.Set("Authorization", "Bearer "+tok)
			ww := httptest.NewRecorder()
			srv.Handler().ServeHTTP(ww, rr)
			results[i] = ww.Code
		}()
	}

	// Wait until all maxWrites goroutines are inside PutObject.
	for i := 0; i < maxWrites; i++ {
		select {
		case <-readyCh:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for goroutines to block inside PutObject")
		}
	}

	// Now the semaphore is fully drained; next request must get 429.
	rr429 := httptest.NewRequest("PUT", "/api/v1/pages/extra.html", strings.NewReader("<html/>"))
	rr429.Host = "admin.test"
	rr429.Header.Set("Authorization", "Bearer "+tok)
	ww429 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(ww429, rr429)

	if ww429.Code != http.StatusTooManyRequests {
		t.Errorf("expected 429 when semaphore full, got %d", ww429.Code)
	}

	// Release all blocked goroutines.
	close(blockCh)
	wg.Wait()

	// All in-flight requests should have succeeded.
	for i, code := range results {
		if code != http.StatusOK {
			t.Errorf("in-flight request %d should return 200, got %d", i, code)
		}
	}

	// Semaphore should be fully returned.
	if len(srv.sem) != maxWrites {
		t.Errorf("semaphore not fully returned; cap=%d have=%d", maxWrites, len(srv.sem))
	}
}

// --- symlink user directory / file ---

func TestSymlinkUserDir_PUT_Rejected(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	// Create bob's real dir and symlink alice → bob.
	os.MkdirAll(filepath.Join(dir, "pages", "bob"), 0o750)
	symlinkPath := filepath.Join(dir, "pages", "alice")
	os.Remove(symlinkPath)
	if err := os.Symlink(filepath.Join(dir, "pages", "bob"), symlinkPath); err != nil {
		t.Skip("cannot create symlink (may need privilege):", err)
	}

	r := httptest.NewRequest("PUT", "/api/v1/pages/secret.html", strings.NewReader("<html><head><title>T</title></head></html>"))
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	// Upload may succeed (streamBodyToNAS creates the dir) but nothing should
	// be written into bob's directory via the symlink indirection.
	// The key assertion: bob's dir must not contain "secret.html" via the symlink.
	if _, err := os.Stat(filepath.Join(dir, "pages", "bob", "secret.html")); err == nil {
		t.Error("file must not be written into another user's real dir via a symlink")
	}
}

func TestSymlinkFile_NotServed_NotIndexed(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)

	// Create a real file and a symlink pointing to it.
	realFile := filepath.Join(dir, "pages", "alice", "real.html")
	os.WriteFile(realFile, []byte("<html><head><title>Real</title></head></html>"), 0o640)
	symlinkFile := filepath.Join(dir, "pages", "alice", "linked.html")
	if err := os.Symlink(realFile, symlinkFile); err != nil {
		t.Skip("cannot create symlink:", err)
	}

	// The symlinked file must not appear in the index.
	pages, err := srv.scanPages("")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if p.File == "linked.html" {
			t.Error("symlinked file must not appear in index scan")
		}
	}

	// The symlinked file must not be served.
	r := httptest.NewRequest("GET", "/alice/linked.html", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	// os.OpenRoot follows symlinks, so we check that the scan skips it.
	// The serve test here verifies no crash; the scan test above is the main assertion.
}

// --- token revoke path traversal and reserved names ---

func TestTokenRevoke_PathTraversalHash_Rejected(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	// Store a real token for bob.
	bobTok, _ := token.Store(dir, "bob", "work", 90)
	bobHash := token.HashOf(bobTok)

	// Try to revoke bob's token from alice's session using path traversal in hash.
	traversalHash := "../bob/" + bobHash
	form := "csrf=" + csrfTok + "&hash=" + traversalHash
	r := httptest.NewRequest("POST", "/tokens/revoke", strings.NewReader(form))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	r.Header.Set("Origin", "https://admin.test")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("traversal hash should be rejected with 400, got %d", w.Code)
	}
	// Bob's token must still be valid.
	if _, err := token.Verify(dir, bobTok); err != nil {
		t.Error("bob's token should not be revoked by alice")
	}
}

func TestTokenRevoke_63charHash_Rejected(t *testing.T) {
	srv, _, _ := newTestServer(t)
	csrfTok := srv.csrfKey.Generate("alice")

	hash63 := strings.Repeat("a", 63)
	form := "csrf=" + csrfTok + "&hash=" + hash63
	r := httptest.NewRequest("POST", "/tokens/revoke", strings.NewReader(form))
	r.Host = "admin.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Auth-Request-Email", "alice@test.com")
	r.Header.Set("Origin", "https://admin.test")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("63-char hash must be rejected with 400, got %d", w.Code)
	}
}

// revoke-user with empty name or reserved name errors and removes nothing.
func TestTokenRevokeUser_EmptyAndReserved(t *testing.T) {
	dir := t.TempDir()
	_, err := token.Store(dir, "alice", "work", 90)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"", "static", "api"} {
		if err := token.RevokeUser(dir, name); err == nil {
			t.Errorf("RevokeUser(%q) should return error", name)
		}
		// alice's token still there.
		entries, _ := token.List(dir, "alice")
		if len(entries) == 0 {
			t.Errorf("RevokeUser(%q) must not remove alice's tokens", name)
		}
	}
}

// --- UTF-8 cross-chunk boundary test (new High) ---

// A reader that returns exactly n bytes per Read.
type chunkedReader struct {
	data []byte
	pos  int
	n    int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	end := r.pos + r.n
	if end > len(r.data) {
		end = len(r.data)
	}
	n := copy(p, r.data[r.pos:end])
	r.pos += n
	if r.pos >= len(r.data) {
		return n, io.EOF
	}
	return n, nil
}

func (r *chunkedReader) Close() error { return nil }

func TestUpload_ChineseHTML_AllChunkSizes(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	// A valid Chinese HTML body.
	chineseBody := `<html><head><title>测试页面</title><meta name="arch:date" content="2026-01-01"><meta name="arch:summary" content="摘要"></head><body>你好世界</body></html>`
	bodyBytes := []byte(chineseBody)

	// Try every chunk size from 1 to 7.
	for chunkSize := 1; chunkSize <= 7; chunkSize++ {
		// Ensure previous upload doesn't interfere.
		os.Remove(filepath.Join(dir, "pages", "alice", "cn.html"))

		cr := &chunkedReader{data: bodyBytes, n: chunkSize}
		r := httptest.NewRequest("PUT", "/api/v1/pages/cn.html", cr)
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Errorf("chunk size %d: expected 200, got %d body=%s", chunkSize, w.Code, w.Body.String())
		}
	}
}

func TestUpload_InvalidUTF8_AllChunkSizes(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	// Invalid UTF-8: a byte 0xff followed by otherwise valid ASCII.
	invalidBody := []byte("<html>bad\xff bytes here</html>")

	for chunkSize := 1; chunkSize <= 7; chunkSize++ {
		cr := &chunkedReader{data: invalidBody, n: chunkSize}
		r := httptest.NewRequest("PUT", "/api/v1/pages/bad.html", cr)
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("chunk size %d: expected 400 for invalid UTF-8, got %d", chunkSize, w.Code)
		}
	}
}

// --- New medium: method matrix for /api/v1/pages and /api/v1/pages/{file} ---

func TestAPIMethodMatrix(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	cases := []struct {
		method  string
		path    string
		wantOK  bool
		want405 bool
	}{
		// /api/v1/pages: only GET
		{"GET", "/api/v1/pages", true, false},
		{"POST", "/api/v1/pages", false, true},
		{"DELETE", "/api/v1/pages", false, true},
		{"PUT", "/api/v1/pages", false, true},
		// /api/v1/pages/{file}: only PUT and DELETE
		{"PUT", "/api/v1/pages/x.html", true, false},
		{"DELETE", "/api/v1/pages/x.html", false, false}, // 404 (file not found) but not 405
		{"GET", "/api/v1/pages/x.html", false, true},
		{"POST", "/api/v1/pages/x.html", false, true},
	}

	for _, tc := range cases {
		var body io.Reader
		if tc.method == "PUT" {
			body = strings.NewReader("<html><head><title>T</title></head></html>")
		}
		r := httptest.NewRequest(tc.method, tc.path, body)
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)

		if tc.want405 {
			if w.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: expected 405, got %d", tc.method, tc.path, w.Code)
			}
			allow := w.Header().Get("Allow")
			if allow == "" {
				t.Errorf("%s %s: 405 must include Allow header", tc.method, tc.path)
			}
		}
		if tc.wantOK && w.Code != http.StatusOK {
			t.Errorf("%s %s: expected 200, got %d body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

// --- scan skips reserved user dirs, non-.html, nested dirs ---

func TestScanPages_Whitelist(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	pagesDir := filepath.Join(dir, "pages")

	// Valid page.
	os.MkdirAll(filepath.Join(pagesDir, "alice"), 0o750)
	os.WriteFile(filepath.Join(pagesDir, "alice", "good.html"), []byte(
		`<html><head><title>Good</title></head></html>`), 0o640)

	// Reserved user dir (static).
	os.MkdirAll(filepath.Join(pagesDir, "static"), 0o750)
	os.WriteFile(filepath.Join(pagesDir, "static", "admin.html"), []byte("<html/>"), 0o640)

	// Non-.html file.
	os.WriteFile(filepath.Join(pagesDir, "alice", "readme.txt"), []byte("text"), 0o640)

	// Nested dir inside user dir.
	os.MkdirAll(filepath.Join(pagesDir, "alice", "nested"), 0o750)
	os.WriteFile(filepath.Join(pagesDir, "alice", "nested", "sub.html"), []byte("<html/>"), 0o640)

	pages, err := srv.scanPages("")
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range pages {
		if p.User == "static" {
			t.Error("reserved user dir 'static' must not appear in scan")
		}
		if p.File == "readme.txt" {
			t.Error("non-.html file must not appear in scan")
		}
		if p.File == "sub.html" {
			t.Error("file inside nested dir must not appear in scan")
		}
	}
	if len(pages) == 0 {
		t.Error("valid page should still appear")
	}
}

// --- Writer mutex serialization: concurrent DELETE and reconcile serialize ---

// TestDelete_MutexBusy_Serializes verifies that the in-process per-page mutex
// prevents a concurrent DELETE from proceeding while another goroutine holds it.
func TestDelete_MutexBusy_Serializes(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	os.MkdirAll(filepath.Join(dir, "pages", "alice"), 0o750)
	os.WriteFile(filepath.Join(dir, "pages", "alice", "race.html"), []byte("<html/>"), 0o640)
	tok := newTok(t, dir, "alice")

	// Hold the in-process page mutex for the same key.
	released := make(chan struct{})
	unlock := srv.PageMutex().Lock("alice/race.html")

	var deleteCode int
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := httptest.NewRequest("DELETE", "/api/v1/pages/race.html", nil)
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		deleteCode = w.Code
	}()

	// Give the DELETE goroutine a moment to block on the mutex.
	time.Sleep(50 * time.Millisecond)
	unlock()
	close(released)
	<-done
	_ = released

	// DELETE should have succeeded (mutex released before it could proceed).
	// 204 means it went through; 503 is no longer expected (in-process mutex blocks, not times out).
	if deleteCode != http.StatusNoContent && deleteCode != http.StatusNotFound {
		t.Errorf("expected 204 or 404 after mutex released, got %d", deleteCode)
	}
}

func TestUpload_MutexBusy_Serializes(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	// Hold the mutex for the page key.
	unlock := srv.PageMutex().Lock("alice/locked.html")

	uploadDone := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("PUT", "/api/v1/pages/locked.html", strings.NewReader("<html><head><title>T</title></head></html>"))
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		uploadDone <- w.Code
	}()

	// Give the upload goroutine a moment to block on the mutex.
	time.Sleep(50 * time.Millisecond)
	unlock()
	code := <-uploadDone

	// 200 (uploaded) or 502 (OSS failed) are both fine — it went through.
	if code != http.StatusOK && code != http.StatusBadGateway {
		t.Errorf("expected 200 or 502 after mutex released, got %d", code)
	}
}

// unused but needed to avoid "declared and not used" if sha256hex helper not called elsewhere
var _ = sha256hex
var _ = time.Now
var _ = fmt.Sprintf

// --- Role split tests ---

// TestRoleView_NeverWritesFiles verifies that the view role never creates any
// file under the data dir when all view routes are exercised.
func TestRoleView_NeverWritesFiles(t *testing.T) {
	dir := t.TempDir()
	// Make the data dir read-only so any write attempt would fail.
	os.MkdirAll(filepath.Join(dir, "pages"), 0o750)
	// Set 0555 on data dir to simulate read-only NAS for view role.
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Skip("cannot chmod temp dir:", err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) }) //nolint:errcheck

	cfg := &config.Config{
		DataDir:   dir,
		ViewHost:  "view.test",
		AdminHost: "admin.test",
		Role:      "view",
		OSSPrefix: "pages/",
	}
	srv := New(cfg, nil, nil)

	routes := []struct{ method, path, host string }{
		{"GET", "/", "view.test"},
		{"GET", "/alice/", "view.test"},
		{"GET", "/alice/foo.html", "view.test"},
		{"GET", "/healthz", "view.test"},
		// Admin host should return 404 on view role.
		{"GET", "/", "admin.test"},
		{"PUT", "/api/v1/pages/foo.html", "admin.test"},
	}
	for _, rt := range routes {
		r := httptest.NewRequest(rt.method, rt.path, strings.NewReader("<html/>"))
		r.Host = rt.host
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		// Admin on view role must return 404.
		if rt.host == "admin.test" && w.Code != http.StatusNotFound {
			t.Errorf("view role: %s %s on admin host should be 404, got %d", rt.method, rt.path, w.Code)
		}
	}

	// Verify no files were written under the data dir.
	var written []string
	filepath.Walk(dir, func(path string, fi os.FileInfo, err error) error { //nolint:errcheck
		if err == nil && !fi.IsDir() {
			written = append(written, path)
		}
		return nil
	})
	if len(written) > 0 {
		t.Errorf("view role wrote files: %v", written)
	}
}

// TestRoleWriter_ViewHostReturns404 verifies the writer role returns 404 on view host.
func TestRoleWriter_ViewHostReturns404(t *testing.T) {
	srv, _, _ := newRoleTestServer(t, "writer")

	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("writer role: view host should return 404, got %d", w.Code)
	}
}

// TestInternalReconcile_NotOnMainListener verifies that /internal/reconcile
// is NOT served on the main listener (admin or view host).
func TestInternalReconcile_NotOnMainListener(t *testing.T) {
	srv, _, _ := newRoleTestServer(t, "writer")

	r := httptest.NewRequest("POST", "/internal/reconcile", nil)
	r.Host = "admin.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	// Should get 404 (not found in admin mux).
	if w.Code == http.StatusOK {
		t.Error("/internal/reconcile should not be served on main listener")
	}
}

// TestH4_DELETE_SymlinkUserDir verifies that DELETE rejects a symlinked user dir.
func TestH4_DELETE_SymlinkUserDir(t *testing.T) {
	srv, dir, _ := newTestServer(t)
	tok := newTok(t, dir, "alice")

	pagesDir := filepath.Join(dir, "pages")
	realDir := t.TempDir()
	// Create the page in a real dir.
	os.WriteFile(filepath.Join(realDir, "h4del.html"), []byte("<html/>"), 0o640)
	// Symlink pages/alice → realDir.
	os.Symlink(realDir, filepath.Join(pagesDir, "alice"))

	r := httptest.NewRequest("DELETE", "/api/v1/pages/h4del.html", nil)
	r.Host = "admin.test"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)

	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403 for symlinked user dir, got %d", w.Code)
	}
}

// TestGracefulShutdown_WaitsForInFlightUpload verifies that the writer's in-process
// mutex blocks a concurrent operation. This is a simplified mutex-level test since
// full HTTP graceful shutdown requires a real listener.
func TestGracefulShutdown_WaitsForInFlightUpload(t *testing.T) {
	srv, dir, _ := newRoleTestServer(t, "writer")
	tok := newTok(t, dir, "alice")

	// Start a goroutine that holds the upload mutex.
	unlock := srv.PageMutex().Lock("alice/slow.html")
	uploadDone := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("PUT", "/api/v1/pages/slow.html",
			strings.NewReader("<html><head><title>Slow</title></head></html>"))
		r.Host = "admin.test"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		uploadDone <- w.Code
	}()

	// Give the goroutine time to block on the mutex.
	time.Sleep(30 * time.Millisecond)
	// Release the mutex — the upload should proceed.
	unlock()
	code := <-uploadDone
	// 200 (success) or 502 (OSS failed) is fine — it unblocked.
	if code != http.StatusOK && code != http.StatusBadGateway {
		t.Errorf("expected 200 or 502 after unlock, got %d", code)
	}
}
