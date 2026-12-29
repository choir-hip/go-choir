package server

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// A shutdown hook runs after the HTTP server stops accepting and before
// Shutdown returns, with a deadline; a hook that never returns cannot hold the
// shutdown past it. Failure modes: the hook is skipped on SIGTERM (the open
// telemetry window is lost on a graceful stop); a stuck hook hangs shutdown.
func TestShutdownRunsHooksWithADeadline(t *testing.T) {
	s := NewServer("test-hook-service", "0")
	s.shutdownTimeout = 300 * time.Millisecond
	ran := make(chan time.Duration, 1)
	s.AddShutdownHook(func(ctx context.Context) {
		deadline, ok := ctx.Deadline()
		if !ok {
			ran <- -1
			return
		}
		ran <- time.Until(deadline)
	})
	s.AddShutdownHook(func(ctx context.Context) { <-ctx.Done() }) // a stuck hook
	started := time.Now()
	s.Shutdown()
	if time.Since(started) > 5*time.Second {
		t.Fatalf("Shutdown took %s with a stuck hook", time.Since(started))
	}
	select {
	case remaining := <-ran:
		if remaining <= 0 {
			t.Fatalf("hook ran without a deadline or after it (remaining %s)", remaining)
		}
	default:
		t.Fatal("shutdown hook did not run")
	}
}

func TestShutdownRequiresDrain(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		s := NewServer("test-drain", "0")
		s.shutdownTimeout = 100 * time.Millisecond
		var clean, ordinary atomic.Int32
		s.AddDrainedShutdownHook(func(context.Context) { clean.Add(1) })
		s.AddShutdownHook(func(context.Context) { ordinary.Add(1) })
		started, release := make(chan struct{}), make(chan struct{})
		s.HandleFunc("/block", func(http.ResponseWriter, *http.Request) { close(started); <-release })
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go s.httpServer.Serve(ln)
		done := make(chan error, 1)
		go func() {
			resp, err := http.Get("http://" + ln.Addr().String() + "/block")
			if err == nil {
				resp.Body.Close()
			}
			done <- err
		}()
		select {
		case <-started:
		case err := <-done:
			t.Fatal("handler missing", err)
		case <-time.After(time.Second):
			t.Fatal("handler timeout")
		}
		want := int32(0)
		if !blocked {
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			want = 1
		}
		s.Shutdown()
		if blocked {
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if clean.Load() != want || ordinary.Load() != 1 {
			t.Fatalf("blocked=%t drained=%d ordinary=%d", blocked, clean.Load(), ordinary.Load())
		}
	}
}
