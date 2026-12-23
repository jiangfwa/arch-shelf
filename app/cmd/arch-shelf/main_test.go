package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
)

func TestLoopbackAddr(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8081", "localhost:8081", "[::1]:8081"} {
		if err := loopbackAddr(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{":8081", "0.0.0.0:8081", "10.0.0.5:8081", "8081"} {
		if err := loopbackAddr(bad); err == nil {
			t.Errorf("%s: want error", bad)
		}
	}
}

func TestJobTracker_RefusesAfterClose(t *testing.T) {
	j := &jobTracker{}
	if !j.start() {
		t.Fatal("start before close")
	}
	j.close()
	if j.start() {
		t.Fatal("start after close must fail")
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		done <- j.wait(ctx)
	}()
	time.Sleep(50 * time.Millisecond)
	j.done()
	if err := <-done; err != nil {
		t.Fatalf("wait: %v", err)
	}
}

// After shutdown begins, the internal route answers 503 and runs nothing.
func TestInternalListener_RefusesAfterClose(t *testing.T) {
	dataDir := t.TempDir()
	back, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dataDir, OSSPrefix: "pages/", InternalListen: "127.0.0.1:0"}
	jobs := &jobTracker{}
	srv, err := startInternalListener(context.Background(), cfg, back, nil, jobs)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	jobs.close()

	resp, err := http.Post("http://"+srv.Addr+"/internal/reconcile", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		OK bool `json:"ok"`
	}
	json.NewDecoder(resp.Body).Decode(&body) //nolint:errcheck
	if resp.StatusCode != http.StatusServiceUnavailable || body.OK {
		t.Fatalf("want 503 ok=false, got %d ok=%v", resp.StatusCode, body.OK)
	}
}

func TestStartInternalListener_RejectsNonLoopback(t *testing.T) {
	cfg := &config.Config{InternalListen: ":8081"}
	if _, err := startInternalListener(context.Background(), cfg, nil, nil, &jobTracker{}); err == nil {
		t.Fatal("want error for non-loopback address")
	}
}

// A scheduler that never finishes must not delay the HTTP drain: the server
// stops taking requests at once, and drain reports the stuck scheduler.
func TestDrain_HTTPStopsWhileSchedulerStuck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Addr: ln.Addr().String(), Handler: http.NotFoundHandler()}
	go hs.Serve(ln) //nolint:errcheck

	stuck := make(chan struct{}) // never closed
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	errCh := make(chan error, 1)
	go func() { errCh <- drain(ctx, []*http.Server{hs}, stuck, &jobTracker{}) }()

	// The listener must close well before the deadline.
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		c, dErr := net.DialTimeout("tcp", hs.Addr, 20*time.Millisecond)
		if dErr != nil {
			break
		}
		c.Close()
		if time.Now().After(deadline) {
			t.Fatal("HTTP server still accepting while the scheduler is stuck")
		}
		time.Sleep(10 * time.Millisecond)
	}
	err = <-errCh
	if err == nil || !strings.Contains(err.Error(), "scheduler still running") {
		t.Fatalf("want scheduler error, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("drain did not respect its deadline")
	}
}

// With nothing stuck, drain returns nil.
func TestDrain_Clean(t *testing.T) {
	done := make(chan struct{})
	close(done)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := drain(ctx, nil, done, &jobTracker{}); err != nil {
		t.Fatal(err)
	}
}

func TestParseSchedule(t *testing.T) {
	for _, ok := range []string{"03:00", "0:0", "23:59"} {
		if _, err := parseSchedule(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "3", "24:00", "03:60", "never", "ab:cd"} {
		if _, err := parseSchedule(bad); err == nil {
			t.Errorf("%s: want error", bad)
		}
	}
}
