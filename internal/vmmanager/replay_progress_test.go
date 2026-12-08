package vmmanager

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A guest rebuilding its disk from a snapshot answers 503 "replaying" with a
// constant sequence (0) and a `progress` that advances (the restore gate,
// internal/autoputer/store_split_gate.go). waitForGuestReady compares
// ReplaySequence OR ReplayProgress (manager.go, the `firstReplay ||
// lastProbe.ReplaySequence != lastReplaySeq || lastProbe.ReplayProgress !=
// lastReplayProgress` test) and, on a change, resets the stall clock and keeps
// waiting past BootReadyTimeout; only a guest whose progress stops for
// ReplayStallTimeout is failed.

func TestAReplayingGuestWhoseProgressAdvancesOutlastsTheBootReadyTimeout(t *testing.T) {
	var hits atomic.Int64
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if time.Since(start) > 1500*time.Millisecond { // five times the boot window
			fmt.Fprintln(w, `{"status":"ready"}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, `{"status":"replaying","sequence":0,"committed_sequence":0,"progress":%d}`, hits.Add(1))
	}))
	defer srv.Close()
	cfg := DefaultManagerConfig()
	cfg.HealthCheckTimeout = 100 * time.Millisecond
	cfg.BootReadyTimeout = 300 * time.Millisecond
	cfg.ReplayStallTimeout = 600 * time.Millisecond
	if err := NewManager(cfg).waitForGuestReady(srv.URL, nil, nil); err != nil {
		t.Fatalf("a guest whose progress advances was failed: %v", err)
	}
	if time.Since(start) < 1500*time.Millisecond {
		t.Fatal("test premise: the wait ended before the boot window was passed five times")
	}
}

func TestAReplayingGuestWhoseProgressStopsIsFailedAfterTheStallTimeout(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n > 5 { // advances five times, then stops
			n = 5
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, `{"status":"replaying","sequence":0,"committed_sequence":0,"progress":%d}`, n)
	}))
	defer srv.Close()
	cfg := DefaultManagerConfig()
	cfg.HealthCheckTimeout = 100 * time.Millisecond
	cfg.BootReadyTimeout = 200 * time.Millisecond
	cfg.ReplayStallTimeout = 500 * time.Millisecond
	started := time.Now()
	err := NewManager(cfg).waitForGuestReady(srv.URL, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Fatalf("a guest whose progress stopped: %v, want a stall", err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the stall was noticed after %s", took)
	}
}
