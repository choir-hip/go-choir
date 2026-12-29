package historyread

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/store"
)

func TestWritesCannotBypassCatchUpBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		w := &CatchUpWorker{wake: make(chan struct{}, 1), logf: func(string, ...any) {}, head: func(context.Context) (*computerevent.Head, error) {
			calls.Add(1)
			return nil, errors.New("offline")
		}}
		if err := w.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		synctest.Wait()
		for i := 0; i < 3; i++ {
			w.NotifyProjectionHistory(store.ProjectionHistoryRecord{})
			time.Sleep((catchUpInitialBackoff << i) - time.Nanosecond)
			synctest.Wait()
			if calls := int(calls.Load()); calls != i+1 {
				t.Fatalf("attempt %d before retry deadline, want %d calls", calls, i+1)
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if calls := int(calls.Load()); calls != i+2 {
				t.Fatalf("missed retry: %d", calls)
			}
		}
	})
}

func TestCatchUpWorkerStartWhileCloseInFlightWaitsAndRestarts(t *testing.T) {
	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	secondEntered := make(chan struct{})
	var calls atomic.Int32
	var active atomic.Int32
	var maxActive atomic.Int32

	w := &CatchUpWorker{
		wake: make(chan struct{}, 1),
		logf: func(string, ...any) {},
		head: func(ctx context.Context) (*computerevent.Head, error) {
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer active.Add(-1)

			n := calls.Add(1)
			if n == 1 {
				close(firstEntered)
				select {
				case <-firstRelease:
				case <-time.After(5 * time.Second):
					return nil, errors.New("timed out waiting to release first worker")
				}
				return nil, ctx.Err()
			}
			if n == 2 {
				close(secondEntered)
			}
			return &computerevent.Head{Sequence: 0}, nil
		},
	}

	if err := w.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("first worker did not enter head callback")
	}

	// Start Close in the background: it cancels the first worker and waits
	// for it to exit without holding w.mu across <-done.
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- w.Close()
	}()
	// Wait until Close has marked the worker stopping.
	deadline := time.Now().Add(5 * time.Second)
	for {
		w.mu.Lock()
		stopping := w.stopping
		w.mu.Unlock()
		if stopping {
			break
		}
		if time.Now().After(deadline) {
			close(firstRelease)
			t.Fatal("Close did not mark worker stopping")
		}
		time.Sleep(time.Millisecond)
	}

	// A concurrent Start with a cancellable context respects cancellation while
	// Close is still draining the old goroutine.
	cancelCtx, cancelStart := context.WithCancel(context.Background())
	cancelStart()
	if err := w.Start(cancelCtx); !errors.Is(err, context.Canceled) {
		close(firstRelease)
		t.Fatalf("Start with cancelled context during Close = %v, want context.Canceled", err)
	}

	// A concurrent live Start must wait for the old goroutine to exit, never
	// launch a second concurrent goroutine, and then cleanly start the restart.
	startDone := make(chan error, 1)
	go func() {
		startDone <- w.Start(context.Background())
	}()
	select {
	case err := <-startDone:
		close(firstRelease)
		t.Fatalf("Start returned early while Close was still draining: %v", err)
	case <-time.After(40 * time.Millisecond):
	}

	close(firstRelease)

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after first worker released")
	}
	select {
	case err := <-startDone:
		if err != nil {
			t.Fatalf("Start after Close failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Close finished")
	}
	select {
	case <-secondEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("restarted worker did not run")
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent catch-up workers = %d, want 1", got)
	}
}

func TestCatchUpWorkerConcurrentCloseAndIdempotentStart(t *testing.T) {
	w := &CatchUpWorker{
		wake: make(chan struct{}, 1),
		logf: func(string, ...any) {},
		head: func(context.Context) (*computerevent.Head, error) {
			return &computerevent.Head{Sequence: 0}, nil
		},
	}
	// Close before Start is a safe no-op.
	if err := w.Close(); err != nil {
		t.Fatalf("Close before Start: %v", err)
	}
	if err := w.Start(context.Background()); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if err := w.Start(context.Background()); err != nil {
		t.Fatalf("idempotent Start: %v", err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.Close(); err != nil {
				t.Errorf("concurrent Close: %v", err)
			}
		}()
	}
	wg.Wait()
}
