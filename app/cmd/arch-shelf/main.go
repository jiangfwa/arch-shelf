package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // scheduler needs Asia/Shanghai even if the image has no zoneinfo

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
	"github.com/jiangfwa/arch-shelf/app/internal/ops"
	"github.com/jiangfwa/arch-shelf/app/internal/server"
	"github.com/jiangfwa/arch-shelf/app/internal/token"
)

var version = "dev"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "version":
		fmt.Println(version)
	case "serve":
		if err := cmdServe(); err != nil {
			slog.Error("serve failed", "err", err)
			os.Exit(1)
		}
	case "restore":
		if err := cmdRestore(); err != nil {
			slog.Error("restore failed", "err", err)
			os.Exit(1)
		}
	case "reconcile":
		if err := cmdReconcile(); err != nil {
			slog.Error("reconcile failed", "err", err)
			os.Exit(1)
		}
	case "verify":
		ok, err := cmdVerify()
		if err != nil {
			slog.Error("verify failed", "err", err)
			os.Exit(1)
		}
		if !ok {
			os.Exit(2)
		}
	case "revoke-user":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: arch-shelf revoke-user <user>")
			os.Exit(1)
		}
		if err := cmdRevokeUser(os.Args[2]); err != nil {
			slog.Error("revoke-user failed", "err", err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: arch-shelf <serve --role=view|writer|restore|reconcile|verify|revoke-user <user>|version>")
}

// parseServeFlags parses --role and SHELF_ROLE from args.
func parseRole(args []string, cfg *config.Config) (string, error) {
	for _, a := range args {
		if strings.HasPrefix(a, "--role=") {
			return strings.TrimPrefix(a, "--role="), nil
		}
	}
	if cfg.Role != "" {
		return cfg.Role, nil
	}
	return "", fmt.Errorf("--role=view or --role=writer is required for serve")
}

func cmdServe() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.EmailDomain == "" {
		return fmt.Errorf("SHELF_EMAIL_DOMAIN is required for serve")
	}

	role, err := parseRole(os.Args[2:], cfg)
	if err != nil {
		return err
	}
	if role != "view" && role != "writer" {
		return fmt.Errorf("--role must be view or writer, got %q", role)
	}
	cfg.Role = role

	var back backup.Backend
	var csrfKey api.CSRFKey

	if role == "writer" {
		back, err = newBackend(cfg)
		if err != nil {
			return err
		}
		csrfKey, err = api.LoadCSRFKey(cfg.CSRFKeyFile)
		if err != nil {
			return fmt.Errorf("load csrf key: %w", err)
		}
	}

	srv := server.New(cfg, back, csrfKey)

	// Graceful shutdown context.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Metrics server (all roles).
	go func() {
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.Handler())
		ms := &http.Server{
			Addr:        cfg.MetricsListen,
			Handler:     mux,
			ReadTimeout: 10 * time.Second,
		}
		slog.Info("metrics listening", "addr", cfg.MetricsListen)
		if err := ms.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("metrics server", "err", err)
		}
	}()

	// jobs tracks reconcile runs started by the scheduler or the internal
	// route. On shutdown we stop taking new runs, then wait for these.
	jobs := &jobTracker{}
	var internalSrv *http.Server
	schedDone := make(chan struct{})

	if role == "writer" {
		// Internal reconcile listener: loopback only, bound before we serve so
		// a bad address or a busy port stops the writer instead of running
		// half-configured.
		internalSrv, err = startInternalListener(ctx, cfg, back, srv.PageMutex(), jobs)
		if err != nil {
			return err
		}
		if cfg.ReconcileSchedule == "never" {
			// Used by the restore drill: no scheduled reconcile at all.
			slog.Info("scheduler disabled", "schedule", cfg.ReconcileSchedule)
			close(schedDone)
		} else {
			if _, err := parseSchedule(cfg.ReconcileSchedule); err != nil {
				return err
			}
			go func() {
				defer close(schedDone)
				runScheduler(ctx, cfg, back, srv.PageMutex(), jobs)
			}()
		}
	} else {
		close(schedDone)
	}

	hs := &http.Server{
		Addr:         cfg.Listen,
		Handler:      srv.Handler(),
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 120 * time.Second,
	}
	slog.Info("serving", "addr", cfg.Listen, "role", role, "view_host", cfg.ViewHost, "admin_host", cfg.AdminHost)

	// Serve in a goroutine so we can respond to shutdown signal.
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- hs.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	case <-ctx.Done():
		slog.Info("shutting down", "role", role)
		// shutdownTimeout (130s) stays below terminationGracePeriodSeconds in the
		// StatefulSet (150s) and above the slowest write we accept: a 60s body
		// read plus a 60s OSS PUT. A running reconcile stops at the next page
		// because ctx is already cancelled.
		shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		// 1. Stop taking new reconcile runs. The scheduler has seen ctx.Done();
		//    the internal route refuses from now on.
		jobs.close()
		// 2. Drain HTTP and wait for reconcile work under one deadline.
		if err := drain(shutCtx, []*http.Server{hs, internalSrv}, schedDone, jobs); err != nil {
			slog.Error("shutdown incomplete", "role", role, "err", err)
			return err
		}
		slog.Info("shutdown complete", "role", role)
		return nil
	}
}

// drain shuts the HTTP servers down right away, in parallel, and at the same
// time waits for the scheduler goroutine and any started reconcile runs. All
// of it shares ctx's deadline. It returns every failure, so a timeout is never
// reported as a clean stop.
func drain(ctx context.Context, servers []*http.Server, schedDone <-chan struct{}, jobs *jobTracker) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	add := func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	}
	for _, h := range servers {
		if h == nil {
			continue
		}
		wg.Add(1)
		go func(h *http.Server) {
			defer wg.Done()
			if err := h.Shutdown(ctx); err != nil {
				add(fmt.Errorf("shutdown http %s: %w", h.Addr, err))
			}
		}(h)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-schedDone:
		case <-ctx.Done():
			add(fmt.Errorf("scheduler still running: %w", ctx.Err()))
			return
		}
		if err := jobs.wait(ctx); err != nil {
			add(fmt.Errorf("reconcile still running: %w", err))
		}
	}()
	wg.Wait()
	return errors.Join(errs...)
}

// shutdownTimeout is how long the writer waits for in-flight work on SIGTERM.
const shutdownTimeout = 130 * time.Second

// jobTracker counts reconcile runs in progress and refuses new ones once
// shutdown has begun.
type jobTracker struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// start registers a run. It returns false after close().
func (j *jobTracker) start() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return false
	}
	j.wg.Add(1)
	return true
}

func (j *jobTracker) done() { j.wg.Done() }

func (j *jobTracker) close() {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
}

// wait blocks until all started runs finish or ctx ends.
func (j *jobTracker) wait(ctx context.Context) error {
	ch := make(chan struct{})
	go func() { j.wg.Wait(); close(ch) }()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// loopbackAddr rejects any listen address that is not on a loopback IP.
func loopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("SHELF_INTERNAL_LISTEN %q: %w", addr, err)
	}
	ip := net.ParseIP(host)
	if host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return nil
	}
	return fmt.Errorf("SHELF_INTERNAL_LISTEN %q must be a loopback address such as 127.0.0.1:8081", addr)
}

// startInternalListener binds the loopback server for /internal/reconcile and
// starts serving it. It is writer-only and not reachable outside the pod.
func startInternalListener(runCtx context.Context, cfg *config.Config, back backup.Backend, pm ops.PageMutexer, jobs *jobTracker) (*http.Server, error) {
	if err := loopbackAddr(cfg.InternalListen); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", cfg.InternalListen)
	if err != nil {
		return nil, fmt.Errorf("internal listener: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/reconcile", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !jobs.start() {
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "writer is shutting down"}) //nolint:errcheck
			return
		}
		defer jobs.done()
		start := time.Now()
		err := ops.RunReconcileCtx(runCtx, cfg, back, pm)
		result := map[string]any{"ok": err == nil, "duration": time.Since(start).String()}
		if err != nil {
			result["error"] = err.Error()
		}
		json.NewEncoder(w).Encode(result) //nolint:errcheck
	})
	srv := &http.Server{
		Addr:              ln.Addr().String(),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		slog.Info("internal listener", "addr", ln.Addr().String())
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("internal listener", "err", err)
		}
	}()
	return srv, nil
}

// runScheduler runs reconcile once a day at the configured local time, one
// run at a time, until ctx ends.
func runScheduler(ctx context.Context, cfg *config.Config, back backup.Backend, pm ops.PageMutexer, jobs *jobTracker) {
	for {
		next := nextScheduledTime(cfg.ReconcileSchedule)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !jobs.start() {
			return
		}
		slog.Info("scheduler: starting reconcile")
		if err := ops.RunReconcileCtx(ctx, cfg, back, pm); err != nil {
			slog.Error("scheduler: reconcile failed", "err", err)
		} else {
			slog.Info("scheduler: reconcile succeeded")
		}
		jobs.done()
	}
}

// parseSchedule parses "HH:MM" (24-hour clock).
func parseSchedule(schedule string) ([2]int, error) {
	parts := strings.SplitN(schedule, ":", 2)
	if len(parts) != 2 {
		return [2]int{}, fmt.Errorf("SHELF_RECONCILE_SCHEDULE %q: want HH:MM or never", schedule)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return [2]int{}, fmt.Errorf("SHELF_RECONCILE_SCHEDULE %q: want HH:MM or never", schedule)
	}
	return [2]int{h, m}, nil
}

// nextScheduledTime returns the next wall-clock time for HH:MM in Asia/Shanghai.
func nextScheduledTime(schedule string) time.Time {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		slog.Error("scheduler: load Asia/Shanghai, using UTC", "err", err)
		loc = time.UTC
	}
	hm, err := parseSchedule(schedule)
	if err != nil {
		hm = [2]int{3, 0}
	}
	hour, minv := hm[0], hm[1]
	now := time.Now().In(loc)
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minv, 0, 0, loc)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

// cmdVerify prints a JSON report comparing NAS pages with OSS current objects.
// Exit 0: identical. Exit 2: differences. Exit 1: could not check.
func cmdVerify() (bool, error) {
	cfg, err := config.Load()
	if err != nil {
		return false, err
	}
	// verify is read-only. In fs mode the backend would create a missing
	// backup dir and report an empty, "clean" result; refuse instead.
	if cfg.Backend == "fs" {
		if fi, statErr := os.Stat(cfg.FSBackupDir); statErr != nil || !fi.IsDir() {
			return false, fmt.Errorf("SHELF_FS_BACKUP_DIR %q is not an existing directory", cfg.FSBackupDir)
		}
	}
	back, err := newBackend(cfg)
	if err != nil {
		return false, err
	}
	rep, err := ops.RunVerify(context.Background(), cfg, back)
	if err != nil {
		return false, err
	}
	out, _ := json.MarshalIndent(map[string]any{"ok": rep.OK(), "report": rep}, "", "  ")
	fmt.Println(string(out))
	return rep.OK(), nil
}

func cmdRestore() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	back, err := newBackend(cfg)
	if err != nil {
		return err
	}
	return ops.RunRestore(cfg, back)
}

// cmdReconcile is a thin client: it POSTs to the writer's /internal/reconcile
// endpoint and exits non-zero if the summary reports failure.
func cmdReconcile() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	url := "http://" + cfg.InternalListen + "/internal/reconcile"
	resp, err := http.Post(url, "application/json", nil) //nolint:noctx
	if err != nil {
		return fmt.Errorf("post to writer: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	var result struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	if !result.OK {
		return fmt.Errorf("reconcile failed: %s", result.Error)
	}
	slog.Info("reconcile succeeded")
	return nil
}

func cmdRevokeUser(user string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := token.RevokeUser(cfg.DataDir, user); err != nil {
		return err
	}
	slog.Info("revoked user tokens", "user", user)
	return nil
}

func newBackend(cfg *config.Config) (backup.Backend, error) {
	switch cfg.Backend {
	case "fs":
		dir := cfg.FSBackupDir
		if dir == "" {
			return nil, fmt.Errorf("SHELF_FS_BACKUP_DIR is required when SHELF_BACKEND=fs")
		}
		return backup.NewFSBackend(dir)
	case "oss":
		if cfg.OSSBucket == "" {
			return nil, fmt.Errorf("SHELF_OSS_BUCKET is required when SHELF_BACKEND=oss")
		}
		return backup.NewOSSBackend(cfg.OSSEndpoint, cfg.OSSRegion, cfg.OSSBucket)
	default:
		return nil, fmt.Errorf("unknown SHELF_BACKEND: %q (want oss or fs)", cfg.Backend)
	}
}
