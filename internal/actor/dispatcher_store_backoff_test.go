package actor

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// docs/problems/actor-dispatcher-spins-on-a-failed-store-write-2026-12-24.md.
// A store error in an activation returned at once, and the activation's
// Notify dispatched the same mailbox again, at about 1.2 cores on d@e.
//
// Ways the fix can fail:
//  1. one of the six store calls (epoch, snapshot, backlog, record attempt,
//     defer, commit) still retries at once;
//  2. a commit that failed after the handler ran runs the handler again at
//     once (repeated model calls);
//  3. the hold delays another mailbox;
//  4. the hold delays Stop;
//  5. the hold loses the wake, acknowledges it, or counts toward giving up;
//  6. the hold grows past the bound;
//  7. the count is not reset by a success;
//  8. the count map keeps an agent that owes nothing;
//  9. a cancelled context or an epoch conflict is held as a store failure;
// 10. a store hold shortens a longer handler-failure hold;
// 11. the log says more than once per hold, or says content.
// 6 to 10 are in dispatcher_store_backoff_state_test.go.

var errInjectedStore = errors.New("disk I/O error (778)")

// failingLog fails the named store call while its switch is set, and counts
// every call of it.
type failingLog struct {
	*SQLiteLog
	op     string
	agent  string // "" fails every agent
	broken atomic.Bool
	calls  atomic.Int64
}

func newFailingLog(t *testing.T, op, agent string) *failingLog {
	l := &failingLog{SQLiteLog: openKernelLog(t), op: op, agent: agent}
	l.broken.Store(true)
	return l
}

func (f *failingLog) fail(op, agentID string) error {
	if op != f.op || (f.agent != "" && agentID != f.agent) {
		return nil
	}
	f.calls.Add(1)
	if f.broken.Load() {
		return errInjectedStore
	}
	return nil
}

func (f *failingLog) Epoch(ctx context.Context, agentID string) (int64, error) {
	if err := f.fail("epoch", agentID); err != nil {
		return 0, err
	}
	return f.SQLiteLog.Epoch(ctx, agentID)
}

func (f *failingLog) LoadSnapshot(ctx context.Context, agentID string) ([]byte, error) {
	if err := f.fail("snapshot", agentID); err != nil {
		return nil, err
	}
	return f.SQLiteLog.LoadSnapshot(ctx, agentID)
}

func (f *failingLog) Unprocessed(ctx context.Context, agentID string) ([]Update, error) {
	if err := f.fail("backlog", agentID); err != nil {
		return nil, err
	}
	return f.SQLiteLog.Unprocessed(ctx, agentID)
}

func (f *failingLog) RecordAttempt(ctx context.Context, agentID, updateID string) (int, error) {
	if err := f.fail("attempt", agentID); err != nil {
		return 0, err
	}
	return f.SQLiteLog.RecordAttempt(ctx, agentID, updateID)
}

func (f *failingLog) DeferUpdate(ctx context.Context, agentID, updateID string, notBeforeFor func(int) time.Time) (int, error) {
	if err := f.fail("defer", agentID); err != nil {
		return 0, err
	}
	return f.SQLiteLog.DeferUpdate(ctx, agentID, updateID, notBeforeFor)
}

func (f *failingLog) Commit(ctx context.Context, agentID string, expectEpoch int64, emitted []Update, incorporated []string, memory []byte) (int64, error) {
	if err := f.fail("commit", agentID); err != nil {
		return 0, err
	}
	return f.SQLiteLog.Commit(ctx, agentID, expectEpoch, emitted, incorporated, memory)
}

func storeTestDispatcher(l KernelLog, h Handler, maxAttempts int) *Dispatcher {
	return NewDispatcher(l, h, DispatcherOptions{PollInterval: 15 * time.Millisecond, MaxAttempts: maxAttempts, ErrorSink: "error-sink"})
}

func appendAndNotify(t *testing.T, l *SQLiteLog, d *Dispatcher, id, agentID string) {
	t.Helper()
	if _, err := l.Append(context.Background(), mkUpdate(id, agentID)); err != nil {
		t.Fatal(err)
	}
	d.Notify()
}

func waitCalls(t *testing.T, l *failingLog, n int64, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for l.calls.Load() < n {
		if time.Now().After(deadline) {
			t.Fatalf("%s calls = %d after %s, want %d", l.op, l.calls.Load(), within, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 1 and 2: each failing store call is retried after a growing wait. The waits
// are 125-250, 250-500, 500-1000 ms, so 1 s holds at most 4 calls. The wake
// stays unprocessed (5).
func TestDispatcherWaitsAfterEachStoreFailure(t *testing.T) {
	for _, op := range []string{"epoch", "snapshot", "backlog", "attempt", "defer", "commit"} {
		t.Run(op, func(t *testing.T) {
			l := newFailingLog(t, op, "")
			var handled atomic.Int64
			h := HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
				handled.Add(1)
				if op == "defer" {
					return memory, ErrDeferUnprocessed
				}
				return memory, nil
			})
			d := storeTestDispatcher(l, h, 8)
			go d.Run(context.Background())
			defer d.Stop()
			appendAndNotify(t, l.SQLiteLog, d, "w1", "agent-a")
			waitCalls(t, l, 1, 5*time.Second)
			time.Sleep(time.Second)
			if n := l.calls.Load(); n < 2 || n > 5 {
				t.Fatalf("%s calls in 1 s = %d, want 2 to 5", op, n)
			}
			if n := handled.Load(); n > 5 {
				t.Fatalf("handler ran %d times in 1 s", n)
			}
			if _, processed, err := l.UpdateStatus(context.Background(), "agent-a", "w1"); err != nil || processed {
				t.Fatalf("processed = %v, err = %v; the wake must stay owed", processed, err)
			}
		})
	}
}

// 5: store failures before the handler spend no delivery attempt, so a wake
// that outlives more of them than MaxAttempts is handled once the store
// works, and nothing is dead-lettered.
func TestDispatcherStoreFailuresDoNotSpendDeliveryAttempts(t *testing.T) {
	for _, op := range []string{"epoch", "snapshot", "backlog", "attempt"} {
		t.Run(op, func(t *testing.T) {
			l := newFailingLog(t, op, "")
			var handled atomic.Int64
			h := HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
				handled.Add(1)
				return memory, nil
			})
			d := storeTestDispatcher(l, h, 2)
			go d.Run(context.Background())
			defer d.Stop()
			appendAndNotify(t, l.SQLiteLog, d, "w1", "agent-a")
			waitCalls(t, l, 3, 5*time.Second)
			l.broken.Store(false)
			waitProcessed(t, l.SQLiteLog, "agent-a", "w1", 11*time.Second)
			if n := handled.Load(); n != 1 {
				t.Fatalf("handler ran %d times, want 1", n)
			}
			if exists, _, _ := l.UpdateStatus(context.Background(), "error-sink", "w1:delivery_failed"); exists {
				t.Fatal("store failures dead-lettered the wake")
			}
		})
	}
}

// 3 and 4: one mailbox held by store failures delays neither another mailbox
// nor Stop.
func TestDispatcherStoreHoldDelaysNeitherOthersNorStop(t *testing.T) {
	l := newFailingLog(t, "attempt", "agent-a")
	h := HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
		return memory, nil
	})
	d := storeTestDispatcher(l, h, 8)
	go d.Run(context.Background())
	stopped := false
	defer func() {
		if !stopped {
			d.Stop()
		}
	}()
	appendAndNotify(t, l.SQLiteLog, d, "a1", "agent-a")
	waitCalls(t, l, 4, 5*time.Second) // the next hold is at least 1 s
	start := time.Now()
	appendAndNotify(t, l.SQLiteLog, d, "b1", "agent-b")
	waitProcessed(t, l.SQLiteLog, "agent-b", "b1", 5*time.Second)
	if wait := time.Since(start); wait > 500*time.Millisecond {
		t.Fatalf("agent-b waited %s behind agent-a's store hold", wait)
	}
	if n := l.calls.Load(); n > 5 {
		t.Fatalf("agent-a was tried %d times; it was not held", n)
	}
	start = time.Now()
	d.Stop()
	stopped = true
	if wait := time.Since(start); wait > 500*time.Millisecond {
		t.Fatalf("Stop took %s with a mailbox held", wait)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// 11: one line for each hold, and no update content or memory in it.
func TestDispatcherStoreHoldLogsOnceAHoldWithoutContent(t *testing.T) {
	out := &lockedBuffer{}
	prior := log.Writer()
	log.SetOutput(out)
	defer log.SetOutput(prior)

	l := newFailingLog(t, "commit", "")
	h := HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
		return []byte("PRIVATE-MEMORY"), nil
	})
	d := storeTestDispatcher(l, h, 8)
	go d.Run(context.Background())
	u := mkUpdate("w1", "agent-a")
	u.Content = "PRIVATE-CONTENT"
	if _, err := l.Append(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	d.Notify()
	waitCalls(t, l, 3, 5*time.Second)
	d.Stop()
	text := out.String()
	if lines, calls := strings.Count(text, "agent-a"), int(l.calls.Load()); lines != calls || calls > 4 {
		t.Fatalf("log lines naming agent-a = %d for %d failed commits\n%.2000s", lines, calls, text)
	}
	if strings.Contains(text, "PRIVATE") {
		t.Fatalf("the log carries content:\n%.2000s", text)
	}
}
