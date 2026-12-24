package actor

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The dispatcher's state after store failures (ways 6 to 10 of the list in
// dispatcher_store_backoff_test.go). Activations are run by hand, so no hold
// is waited out.

func echoHandler() Handler {
	return HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
		return memory, nil
	})
}

func holdLeft(d *Dispatcher, agentID string) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	until, ok := d.heldUntil[agentID]
	if !ok {
		return 0
	}
	return time.Until(until)
}

func storeFailureCount(d *Dispatcher, agentID string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.storeFailures[agentID]
}

func appendOne(t *testing.T, l *SQLiteLog, id, agentID string) {
	t.Helper()
	if _, err := l.Append(context.Background(), mkUpdate(id, agentID)); err != nil {
		t.Fatal(err)
	}
}

// 6 and 7: the hold never passes the 10 s cap, and a success starts the count
// again.
func TestDispatcherStoreHoldIsBoundedAndResetBySuccess(t *testing.T) {
	l := newFailingLog(t, "commit", "")
	d := storeTestDispatcher(l, echoHandler(), 0)
	d.jitter = func() float64 { return 1 }
	ctx := context.Background()
	appendOne(t, l.SQLiteLog, "w1", "agent-a")
	for range 100 {
		d.activate(ctx, "agent-a")
	}
	if left := holdLeft(d, "agent-a"); left > 10*time.Second || left < 9*time.Second {
		t.Fatalf("hold after 100 failures = %s, want the 10 s cap", left)
	}
	l.broken.Store(false)
	d.activate(ctx, "agent-a")
	if n := storeFailureCount(d, "agent-a"); n != 0 {
		t.Fatalf("count after a success = %d, want 0", n)
	}
	l.broken.Store(true)
	d.heldUntil = map[string]time.Time{}
	appendOne(t, l.SQLiteLog, "w2", "agent-a")
	d.activate(ctx, "agent-a")
	if left := holdLeft(d, "agent-a"); left > 250*time.Millisecond {
		t.Fatalf("first hold after a success = %s, want 250 ms", left)
	}
}

// 8: the count of a mailbox that owes nothing is dropped at the next pass.
func TestDispatcherStoreFailureCountsAreDroppedWhenNothingIsOwed(t *testing.T) {
	l := newFailingLog(t, "attempt", "")
	d := storeTestDispatcher(l, echoHandler(), 8)
	ctx := context.Background()
	for i := range 20 {
		agentID, id := fmt.Sprintf("run-%d", i), fmt.Sprintf("w%d", i)
		appendOne(t, l.SQLiteLog, id, agentID)
		d.activate(ctx, agentID)
		if err := l.MarkProcessed(ctx, agentID, id); err != nil {
			t.Fatal(err)
		}
	}
	d.dispatchPending(ctx)
	d.wg.Wait()
	d.mu.Lock()
	n := len(d.storeFailures)
	d.mu.Unlock()
	if n != 0 {
		t.Fatalf("counts kept for %d mailboxes that owe nothing", n)
	}
}

// 9: a cancelled context and an epoch conflict hold nothing.
func TestDispatcherStoreHoldSkipsCancelAndEpochConflict(t *testing.T) {
	l := openKernelLog(t)
	d := storeTestDispatcher(l, echoHandler(), 8)
	appendOne(t, l, "w1", "agent-a")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	d.activate(cancelled, "agent-a")
	if left := holdLeft(d, "agent-a"); left != 0 || storeFailureCount(d, "agent-a") != 0 {
		t.Fatalf("a cancelled activation held the mailbox for %s", left)
	}

	ctx := context.Background()
	d.handler = HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
		// Another commit moves the epoch under this activation.
		epoch, err := l.Epoch(ctx, agentID)
		if err != nil {
			return memory, err
		}
		_, err = l.Commit(ctx, agentID, epoch, nil, nil, memory)
		return memory, err
	})
	d.activate(ctx, "agent-a")
	if _, processed, err := l.UpdateStatus(ctx, "agent-a", "w1"); err != nil || processed {
		t.Fatalf("processed = %v, err = %v; want a conflicted commit", processed, err)
	}
	if left := holdLeft(d, "agent-a"); left != 0 || storeFailureCount(d, "agent-a") != 0 {
		t.Fatalf("an epoch conflict held the mailbox for %s", left)
	}
}

// 10: a failed handler's longer wait stands when the commit of the updates
// before it fails too.
func TestDispatcherStoreHoldDoesNotShortenTheHandlerHold(t *testing.T) {
	l := newFailingLog(t, "commit", "")
	h := HandlerFunc(func(ctx context.Context, agentID string, u Update, memory []byte) ([]byte, error) {
		if u.UpdateID == "w2" {
			return memory, fmt.Errorf("handler failed")
		}
		return memory, nil
	})
	d := storeTestDispatcher(l, h, 0)
	d.jitter = func() float64 { return 1 }
	ctx := context.Background()
	appendOne(t, l.SQLiteLog, "w1", "agent-a")
	time.Sleep(2 * time.Millisecond)
	appendOne(t, l.SQLiteLog, "w2", "agent-a")
	for range 6 {
		if _, err := l.SQLiteLog.RecordAttempt(ctx, "agent-a", "w2"); err != nil {
			t.Fatal(err)
		}
	}
	d.activate(ctx, "agent-a")
	if left := holdLeft(d, "agent-a"); left < 9*time.Second {
		t.Fatalf("hold = %s, want the handler's 10 s", left)
	}
}
