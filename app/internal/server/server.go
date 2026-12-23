// Package server wires up the HTTP handlers for both the view and admin hosts.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
	"github.com/jiangfwa/arch-shelf/app/internal/meta"
	"github.com/jiangfwa/arch-shelf/app/internal/nas"
	"github.com/jiangfwa/arch-shelf/app/internal/pathutil"
	"github.com/jiangfwa/arch-shelf/app/internal/token"
)

// Server holds shared state for all handlers.
type Server struct {
	cfg     *config.Config
	back    backup.Backend
	csrfKey api.CSRFKey
	sem     chan struct{} // write semaphore (writer role only)
	pm      *pageMutex    // per-page mutex (writer role only)
}

// New creates a Server.
// back and csrfKey are ignored for the view role.
// Role "" activates both hosts (for testing).
func New(cfg *config.Config, back backup.Backend, csrfKey api.CSRFKey) *Server {
	s := &Server{cfg: cfg, back: back, csrfKey: csrfKey}
	if cfg.Role == "writer" || cfg.Role == "" {
		s.sem = make(chan struct{}, cfg.MaxConcurrentWrites)
		for i := 0; i < cfg.MaxConcurrentWrites; i++ {
			s.sem <- struct{}{}
		}
		s.pm = newPageMutex()
	}
	return s
}

// PageMutex exposes the per-page mutex for use by in-process reconcile/restore.
func (s *Server) PageMutex() *pageMutex { return s.pm }

// Handler returns an http.Handler that routes by Host header.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(stripPort(r.Host))

		// Always allow /healthz on any host.
		if r.URL.Path == "/healthz" {
			s.handleHealthz(w, r)
			return
		}

		switch host {
		case strings.ToLower(s.cfg.ViewHost):
			if s.cfg.Role == "writer" {
				http.NotFound(w, r)
				return
			}
			s.viewMux().ServeHTTP(w, r)
		case strings.ToLower(s.cfg.AdminHost):
			if s.cfg.Role == "view" {
				http.NotFound(w, r)
				return
			}
			s.adminMux().ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func stripPort(host string) string {
	if i := strings.LastIndex(host, ":"); i >= 0 {
		return host[:i]
	}
	return host
}

// --- View host ---

func (s *Server) viewMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleViewIndex)
	mux.HandleFunc("/{user}/", s.handleViewUserIndex)
	mux.HandleFunc("/{user}/{file}", s.handleViewPage)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reject before routing if raw URL contains dangerous sequences.
		rawURL := r.URL.RawPath
		if rawURL == "" {
			rawURL = r.URL.Path
		}
		if api.HasDangerousSegment(rawURL) {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	pagesDir := filepath.Join(s.cfg.DataDir, "pages")
	if _, err := os.ReadDir(pagesDir); err != nil {
		http.Error(w, "unhealthy", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("ok")) //nolint:errcheck
}

func (s *Server) handleViewIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	pages, err := s.scanPages("")
	if err != nil {
		slog.Error("scan pages", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderIndex(w, r, pages, "")
}

func (s *Server) handleViewUserIndex(w http.ResponseWriter, r *http.Request) {
	user := r.PathValue("user")
	if api.HasDangerousSegment(user) || api.ValidateUser(user) != nil {
		http.NotFound(w, r)
		return
	}
	pages, err := s.scanPages(user)
	if err != nil {
		slog.Error("scan pages", "user", user, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderIndex(w, r, pages, user)
}

func (s *Server) handleViewPage(w http.ResponseWriter, r *http.Request) {
	user := r.PathValue("user")
	file := r.PathValue("file")

	// Reject dangerous path segments before anything else.
	if api.HasDangerousSegment(r.URL.RawPath) || api.HasDangerousSegment(user) || api.HasDangerousSegment(file) {
		http.NotFound(w, r)
		return
	}
	if api.ValidateUser(user) != nil || api.ValidateFile(file) != nil {
		http.NotFound(w, r)
		return
	}

	// use ResolvePagePath to reject symlinked user dirs and non-regular files.
	pagesDir := filepath.Join(s.cfg.DataDir, "pages")
	nasPath, err := pathutil.ResolvePagePath(pagesDir, user, file)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// Open via os.Root for extra safety (no path traversal out of pagesDir).
	root, err := os.OpenRoot(pagesDir)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer root.Close()

	relPath := user + "/" + file
	fi, err := root.Stat(relPath)
	if err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	_ = nasPath // resolved above; stat done via root

	// ETag from size + mtime.
	etag := fmt.Sprintf(`"%x-%x"`, fi.ModTime().UnixNano(), fi.Size())
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if match := r.Header.Get("If-None-Match"); match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	f, err := openWithESTALERetry(root, relPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.WriteHeader(http.StatusOK)
	io.Copy(w, f) //nolint:errcheck
}

// openWithESTALERetry opens a file, retrying once on ESTALE.
func openWithESTALERetry(root *os.Root, path string) (*os.File, error) {
	f, err := root.Open(path)
	if err != nil && isESTALE(err) {
		f, err = root.Open(path)
	}
	return f, err
}

// --- Admin host ---

func (s *Server) adminMux() http.Handler {
	mux := http.NewServeMux()
	// serve static CSS/JS from embedded filesystem for CSP compliance.
	mux.Handle("/static/", staticHandler())
	mux.HandleFunc("/", s.handleAdminRoot)
	mux.HandleFunc("/tokens", s.handleTokensRoute)
	mux.HandleFunc("/tokens/revoke", s.handleTokensRevokeRoute)
	mux.HandleFunc("/tokens/revoke-all", s.handleTokensRevokeAllRoute)
	mux.HandleFunc("/api/v1/pages/{file}", s.handleAPIPageRoute)
	mux.HandleFunc("/api/v1/pages", s.handleAPIListRoute)
	return mux
}

func adminHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) handleAdminRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleAdminIndex(w, r)
}

func (s *Server) handleTokensRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleTokenCreate(w, r)
}

func (s *Server) handleTokensRevokeRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleTokenRevoke(w, r)
}

func (s *Server) handleTokensRevokeAllRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleTokenRevokeAll(w, r)
}

// handleAPIPageRoute dispatches PUT and DELETE; all other methods → 405.
func (s *Server) handleAPIPageRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPut:
		s.handleAPIUpload(w, r)
	case http.MethodDelete:
		s.handleAPIDelete(w, r)
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleAPIListRoute restricts /api/v1/pages to GET only.
func (s *Server) handleAPIListRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleAPIList(w, r)
}

func (s *Server) userFromRequest(r *http.Request) (string, error) {
	email := r.Header.Get("X-Auth-Request-Email")
	if email == "" {
		return "", fmt.Errorf("missing X-Auth-Request-Email")
	}
	return api.UserFromEmail(email, s.cfg.EmailDomain)
}

func (s *Server) handleAdminIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	adminHeaders(w)
	user, err := s.userFromRequest(r)
	if err != nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	tokens, err := token.List(s.cfg.DataDir, user)
	if err != nil {
		slog.Error("list tokens", "user", user, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	csrfToken := s.csrfKey.Generate(user)
	// GET ignores any new_token query parameter.
	renderAdminPage(w, adminPageData{
		User:     user,
		Tokens:   tokens,
		CSRF:     csrfToken,
		NewToken: "", // always empty on GET
		AdminURL: "https://" + s.cfg.AdminHost,
		SiteName: s.cfg.SiteName(),
	})
}

func (s *Server) checkCSRF(w http.ResponseWriter, r *http.Request, user string) bool {
	origin := r.Header.Get("Origin")
	expectedOrigin := "https://" + s.cfg.AdminHost
	if origin != expectedOrigin {
		http.Error(w, "forbidden: bad origin", http.StatusForbidden)
		return false
	}
	tok := r.FormValue("csrf")
	if !s.csrfKey.Verify(user, tok) {
		http.Error(w, "forbidden: bad csrf token", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) handleTokenCreate(w http.ResponseWriter, r *http.Request) {
	adminHeaders(w)
	user, err := s.userFromRequest(r)
	if err != nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	if !s.checkCSRF(w, r, user) {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = "default"
	}
	daysStr := r.FormValue("days")
	days := 90
	switch daysStr {
	case "30":
		days = 30
	case "365":
		days = 365
	}
	tok, err := token.Store(s.cfg.DataDir, user, name, days)
	if err != nil {
		slog.Error("store token", "user", user, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// render the token inline in a 200 response (no-store).
	tokens, listErr := token.List(s.cfg.DataDir, user)
	if listErr != nil {
		slog.Error("list tokens after create", "user", user, "err", listErr)
	}
	csrfToken := s.csrfKey.Generate(user)
	renderAdminPage(w, adminPageData{
		User:     user,
		Tokens:   tokens,
		CSRF:     csrfToken,
		NewToken: tok,
		AdminURL: "https://" + s.cfg.AdminHost,
		SiteName: s.cfg.SiteName(),
	})
}

func (s *Server) handleTokenRevoke(w http.ResponseWriter, r *http.Request) {
	adminHeaders(w)
	user, err := s.userFromRequest(r)
	if err != nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	if !s.checkCSRF(w, r, user) {
		return
	}
	// validate hash format before passing to token package.
	hash := r.FormValue("hash")
	if err := token.ValidateHash(hash); err != nil {
		http.Error(w, "invalid token hash", http.StatusBadRequest)
		return
	}
	// report failure to user when delete fails (not ErrNotExist).
	if err := token.Revoke(s.cfg.DataDir, user, hash); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Error("revoke token", "user", user, "hash", hash, "err", err)
		http.Error(w, "failed to revoke token", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleTokenRevokeAll(w http.ResponseWriter, r *http.Request) {
	adminHeaders(w)
	user, err := s.userFromRequest(r)
	if err != nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	if !s.checkCSRF(w, r, user) {
		return
	}
	// RevokeAll aggregates errors; report failure.
	if err := token.RevokeAll(s.cfg.DataDir, user); err != nil {
		slog.Error("revoke all tokens", "user", user, "err", err)
		http.Error(w, "failed to revoke some tokens", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- API handlers ---

func (s *Server) tokenFromRequest(r *http.Request) (string, error) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return "", fmt.Errorf("missing bearer token")
	}
	return strings.TrimPrefix(auth, "Bearer "), nil
}

func (s *Server) handleAPIUpload(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if api.HasDangerousSegment(file) || api.ValidateFile(file) != nil {
		jsonError(w, "invalid file name", http.StatusBadRequest)
		return
	}

	tok, err := s.tokenFromRequest(r)
	if err != nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, err := token.Verify(s.cfg.DataDir, tok)
	if err != nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// Acquire write semaphore.
	select {
	case <-s.sem:
		defer func() { s.sem <- struct{}{} }()
	default:
		jsonError(w, "too many concurrent writes", http.StatusTooManyRequests)
		return
	}

	// Acquire per-page mutex (in-process, single writer).
	unlock := s.pm.Lock(user + "/" + file)
	defer unlock()

	// inside the mutex, reject symlinked user dirs and non-regular files
	// (403); an I/O failure while checking is 500.
	pagesDir := filepath.Join(s.cfg.DataDir, "pages")
	nasPath, err := pathutil.ResolvePagePath(pagesDir, user, file)
	if err != nil {
		if errors.Is(err, pathutil.ErrNotSafe) {
			slog.Warn("upload: unsafe path", "user", user, "file", file, "err", err)
			jsonError(w, "forbidden", http.StatusForbidden)
			return
		}
		slog.Error("upload: path check", "user", user, "file", file, "err", err)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	userDir := filepath.Join(pagesDir, user)

	// stream body to unique temp file, check UTF-8 and size incrementally.
	// Keep the temp fd open to PUT to OSS from the same handle.
	tmpF, sum, written, err := streamBodyToTemp(w, r.Body, s.cfg.MaxBodyBytes, userDir)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			jsonError(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		if errors.Is(err, errNotUTF8) {
			jsonError(w, "body must be valid UTF-8", http.StatusBadRequest)
			return
		}
		slog.Error("nas write", "user", user, "file", file, "err", err)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	sha256hex := hex.EncodeToString(sum)

	// Rename temp → nasPath; tmpF is still open (O_RDWR).
	tmpPath := tmpF.Name()
	if err := os.Rename(tmpPath, nasPath); err != nil {
		tmpF.Close()
		os.Remove(tmpPath)
		slog.Error("nas rename", "user", user, "file", file, "err", err)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	// fsync parent dir; propagate error.
	if err := nas.SyncDir(userDir); err != nil {
		slog.Error("syncdir after upload", "dir", userDir, "err", err)
		tmpF.Close()
		api.BackupFailuresTotal.Inc()
		jsonError(w, "saved but backup failed, please retry", http.StatusBadGateway)
		return
	}
	meta.InvalidateCache(nasPath)

	// use byte count from streaming for the OSS PUT size; never Stat.
	if _, err := tmpF.Seek(0, io.SeekStart); err != nil {
		tmpF.Close()
		slog.Error("seek after upload", "err", err)
		api.BackupFailuresTotal.Inc()
		jsonError(w, "saved but backup failed, please retry", http.StatusBadGateway)
		return
	}

	ossKey := s.cfg.OSSPrefix + user + "/" + file
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	putErr := s.back.PutObject(ctx, ossKey, tmpF, written, sha256hex)
	tmpF.Close()
	if putErr != nil {
		slog.Error("oss put", "key", ossKey, "err", putErr)
		api.BackupFailuresTotal.Inc()
		jsonError(w, "saved but backup failed, please retry", http.StatusBadGateway)
		return
	}

	pageURL := "https://" + s.cfg.ViewHost + "/" + user + "/" + file
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"url": pageURL, "sha256": sha256hex}) //nolint:errcheck
}

var (
	errBodyTooLarge = errors.New("body too large")
	errNotUTF8      = errors.New("not valid UTF-8")
)

// streamBodyToTemp streams body to a unique temp file in dir.
// Returns the open O_RDWR file (caller must close/rename it), SHA-256, and
// the byte count written (used directly for OSS PUT size, no Stat).
// no ReadAll; sha256 and UTF-8 checked incrementally with cross-chunk boundary handling.
// New blocker fix: uses os.CreateTemp for a unique name; never pre-deletes.
func streamBodyToTemp(w http.ResponseWriter, body io.ReadCloser, maxBytes int64, dir string) (*os.File, []byte, int64, error) {
	limitedBody := http.MaxBytesReader(w, body, maxBytes)

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, nil, 0, err
	}

	f, err := os.CreateTemp(dir, ".upload.*.tmp")
	if err != nil {
		return nil, nil, 0, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(f.Name())
		}
	}()

	h := sha256.New()
	buf := make([]byte, 32*1024)
	var written int64
	// carry holds up to 3 bytes of an incomplete UTF-8 sequence from the
	// previous chunk. We re-validate together with the next chunk.
	var carry [3]byte
	carryLen := 0

	for {
		n, readErr := limitedBody.Read(buf)
		if n > 0 {
			chunk := buf[:n]

			// Prepend any carried bytes and check UTF-8 across the boundary.
			var combined []byte
			if carryLen > 0 {
				combined = make([]byte, carryLen+len(chunk))
				copy(combined, carry[:carryLen])
				copy(combined[carryLen:], chunk)
			} else {
				combined = chunk
			}

			// Find how many trailing bytes form an incomplete sequence.
			newCarry := trailingIncomplete(combined)
			toValidate := combined[:len(combined)-newCarry]

			if len(toValidate) > 0 && !utf8.Valid(toValidate) {
				return nil, nil, 0, errNotUTF8
			}
			carryLen = newCarry
			if newCarry > 0 {
				copy(carry[:], combined[len(combined)-newCarry:])
			}

			written += int64(n)
			if written > maxBytes {
				return nil, nil, 0, errBodyTooLarge
			}
			h.Write(chunk)
			if _, err := f.Write(chunk); err != nil {
				return nil, nil, 0, err
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			if strings.Contains(readErr.Error(), "request body too large") {
				return nil, nil, 0, errBodyTooLarge
			}
			return nil, nil, 0, readErr
		}
	}

	// At EOF: leftover carry bytes must form a valid (complete) sequence.
	if carryLen > 0 && !utf8.Valid(carry[:carryLen]) {
		return nil, nil, 0, errNotUTF8
	}

	if err := f.Sync(); err != nil {
		return nil, nil, 0, err
	}
	ok = true
	return f, h.Sum(nil), written, nil
}

// trailingIncomplete returns the number of trailing bytes in b that form the
// start of an incomplete UTF-8 multi-byte sequence (0–3).
func trailingIncomplete(b []byte) int {
	n := len(b)
	for i := 1; i <= 3 && i <= n; i++ {
		c := b[n-i]
		if c < 0x80 {
			return 0 // ASCII, no incomplete sequence
		}
		// Check if this byte starts a multi-byte sequence.
		seqLen := 0
		if c&0xE0 == 0xC0 {
			seqLen = 2
		} else if c&0xF0 == 0xE0 {
			seqLen = 3
		} else if c&0xF8 == 0xF0 {
			seqLen = 4
		} else if c&0xC0 == 0x80 {
			continue // continuation byte, keep looking
		} else {
			return 0 // unexpected; let the validator catch it
		}
		// seqLen - i bytes have been written so far.
		if i < seqLen {
			return i // i bytes of an seqLen-byte sequence
		}
		return 0
	}
	return 0
}

func (s *Server) handleAPIDelete(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if api.HasDangerousSegment(file) || api.ValidateFile(file) != nil {
		jsonError(w, "invalid file name", http.StatusBadRequest)
		return
	}

	tok, err := s.tokenFromRequest(r)
	if err != nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, err := token.Verify(s.cfg.DataDir, tok)
	if err != nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// Acquire write semaphore.
	select {
	case <-s.sem:
		defer func() { s.sem <- struct{}{} }()
	default:
		jsonError(w, "too many concurrent writes", http.StatusTooManyRequests)
		return
	}

	// Acquire per-page mutex (in-process, single writer). Every check below
	// runs inside it, so two DELETEs of the same page cannot both see the file.
	unlock := s.pm.Lock(user + "/" + file)
	defer unlock()

	// reject symlinked user dirs and non-regular files (403); an I/O
	// failure while checking is 500.
	pagesDir := filepath.Join(s.cfg.DataDir, "pages")
	nasPath, err := pathutil.ResolvePagePath(pagesDir, user, file)
	if err != nil {
		if errors.Is(err, pathutil.ErrNotSafe) {
			slog.Warn("delete: unsafe path", "user", user, "file", file, "err", err)
			jsonError(w, "forbidden", http.StatusForbidden)
			return
		}
		slog.Error("delete: path check", "user", user, "file", file, "err", err)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if _, lstatErr := os.Lstat(nasPath); lstatErr != nil {
		if os.IsNotExist(lstatErr) {
			jsonError(w, "not found", http.StatusNotFound)
		} else {
			slog.Error("delete: lstat", "path", nasPath, "err", lstatErr)
			jsonError(w, "internal error", http.StatusInternalServerError)
		}
		return
	}

	// delete OSS first; only specifically NoSuchKey is "fine".
	ossKey := s.cfg.OSSPrefix + user + "/" + file
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.back.DeleteObject(ctx, ossKey); err != nil {
		if !backup.IsStrictlyNotFound(err) {
			slog.Error("oss delete", "key", ossKey, "err", err)
			api.BackupFailuresTotal.Inc()
			jsonError(w, "backup delete failed, please retry", http.StatusBadGateway)
			return
		}
	}

	// NAS delete: ENOENT → 404, other errors → 500.
	if err := os.Remove(nasPath); err != nil {
		slog.Error("nas delete", "path", nasPath, "err", err)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	meta.InvalidateCache(nasPath)

	w.WriteHeader(http.StatusNoContent)
}

type pageListEntry struct {
	File    string `json:"file"`
	URL     string `json:"url"`
	Updated string `json:"updated"`
}

func (s *Server) handleAPIList(w http.ResponseWriter, r *http.Request) {
	tok, err := s.tokenFromRequest(r)
	if err != nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, err := token.Verify(s.cfg.DataDir, tok)
	if err != nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	dir := filepath.Join(s.cfg.DataDir, "pages", user)
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}

	// always return [] not null.
	result := make([]pageListEntry, 0)
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if api.ValidateFile(e.Name()) != nil {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		result = append(result, pageListEntry{
			File:    e.Name(),
			URL:     "https://" + s.cfg.ViewHost + "/" + user + "/" + e.Name(),
			Updated: fi.ModTime().UTC().Format(time.RFC3339),
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result) //nolint:errcheck
}

// --- Index page rendering ---

type pageEntry struct {
	User    string   `json:"user"`
	File    string   `json:"file"`
	Title   string   `json:"title"`
	Date    string   `json:"date"`
	Updated string   `json:"updated"`
	Tags    []string `json:"tags"`
	Summary string   `json:"summary"`
	Missing bool     `json:"missing"`
}

func (s *Server) scanPages(filterUser string) ([]pageEntry, error) {
	pagesDir := filepath.Join(s.cfg.DataDir, "pages")
	// always return [] not nil.
	result := make([]pageEntry, 0)
	var total int

	scanUser := func(user string) {
		userDir := filepath.Join(pagesDir, user)
		files, err := os.ReadDir(userDir)
		if err != nil {
			return // skip inaccessible dirs
		}
		for _, f := range files {
			if f.IsDir() || strings.HasPrefix(f.Name(), ".") {
				continue
			}
			// whitelist: only valid file names.
			if api.ValidateFile(f.Name()) != nil {
				continue
			}
			// skip symlinks and non-regular files (Lstat).
			fPath := filepath.Join(userDir, f.Name())
			lfi, lerr := os.Lstat(fPath)
			if lerr != nil || !lfi.Mode().IsRegular() {
				continue
			}
			fi, err := f.Info()
			if err != nil {
				continue
			}
			total++
			m, err := meta.Parse(fPath)
			if err != nil {
				m = &meta.PageMeta{Missing: true}
			}
			// use empty slice not nil for tags.
			tags := m.Tags
			if tags == nil {
				tags = []string{}
			}
			result = append(result, pageEntry{
				User:    user,
				File:    f.Name(),
				Title:   m.Title,
				Date:    m.Date,
				Updated: fi.ModTime().UTC().Format(time.RFC3339),
				Tags:    tags,
				Summary: m.Summary,
				Missing: m.Missing,
			})
		}
	}

	if filterUser != "" {
		scanUser(filterUser)
	} else {
		users, err := os.ReadDir(pagesDir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, u := range users {
			if !u.IsDir() {
				continue
			}
			// whitelist: only valid user dirs.
			if api.ValidateUser(u.Name()) != nil {
				continue
			}
			scanUser(u.Name())
		}
	}

	api.PagesGauge.Set(float64(total))

	// sort by date desc, then updated desc.
	sort.Slice(result, func(i, j int) bool {
		di, dj := result[i].Date, result[j].Date
		if di != dj {
			return di > dj
		}
		return result[i].Updated > result[j].Updated
	})
	return result, nil
}

func (s *Server) renderIndex(w http.ResponseWriter, r *http.Request, pages []pageEntry, filterUser string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pagesJSON, _ := json.Marshal(pages)
	adminURL := "https://" + s.cfg.AdminHost

	data := indexTemplateData{
		PagesJSON:  template.JS(pagesJSON),
		AdminURL:   adminURL,
		FilterUser: filterUser,
		SiteName:   s.cfg.SiteName(),
	}
	if err := indexTmpl.Execute(w, data); err != nil {
		slog.Error("render index", "err", err)
	}
}

type indexTemplateData struct {
	PagesJSON  template.JS
	AdminURL   string
	FilterUser string
	SiteName   string
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg}) //nolint:errcheck
}

// isESTALE returns true if err is a stale NFS file handle error.
func isESTALE(err error) bool {
	return strings.Contains(err.Error(), "stale")
}
