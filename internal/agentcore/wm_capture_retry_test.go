package agentcore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list (K23, 2026-12-22):
//  1. a capture batch is dropped on one transient timeout;
//  2. it is dropped when the job deadline expired but the error text hides it
//     (the projection dry run formats its cause with %v);
//  3. a persistent timeout retries forever;
//  4. a permanent error is retried;
//  5. Flush returns before the retry has finished;
//  6. Stop hangs during a backoff or a blocked attempt.

func enqueueTestCaptureJob(t *testing.T, rt *Runtime) {
	t.Helper()
	if !rt.enqueueWMCaptureJob(wmCaptureJob{
		kind: wmCaptureJobIngest, ownerID: "owner-k23", computerID: "comp-k23", sourceID: "rss:reuters",
		captured: []sourcegraph.CapturedItem{{
			CaptureID: "cap-k23-1", URL: "https://reuters.com/k23/1", Outlet: "Reuters",
			Title: "Northern Rail Corridor briefing", Summary: "Northern Rail Corridor updated freight schedules.",
		}},
	}) {
		t.Fatal("enqueue refused")
	}
}

func TestWMCaptureRetriesTransientTimeoutThenSucceeds(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var attempts atomic.Int32
	w := &rt.wmCaptureWork
	w.jobTimeout = 2 * time.Second
	w.retryBackoff = 10 * time.Millisecond
	w.runJob = func(jobCtx context.Context, job wmCaptureJob) error {
		if attempts.Add(1) == 1 {
			<-jobCtx.Done()
			return fmt.Errorf("projection dry-run refused batch: %v", jobCtx.Err())
		}
		return rt.runWMCaptureJob(jobCtx, job)
	}
	enqueueTestCaptureJob(t, rt)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	snap, err := rt.store.WorldMachine("owner-k23", "comp-k23").Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Sources[worldmachine.CaptureSourceID("cap-k23-1")]; !ok {
		t.Fatal("capture missing after retry")
	}
}

func TestWMCaptureRetryIsBoundedAndSkipsPermanentErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want int32
	}{
		"transient":               {fmt.Errorf("pin event: %w", context.DeadlineExceeded), wmCaptureMaxAttempts},
		"invalid":                 {fmt.Errorf("%w: bad capture", worldmachine.ErrInvalidInput), 1},
		"conflict":                {worldmachine.ErrConflict, 1},
		"plain":                   {errors.New("boom"), 1},
		"og conflict at deadline": {fmt.Errorf("append: %w: %w", objectgraph.ErrConflict, context.DeadlineExceeded), 1},
		"invalid at deadline":     {fmt.Errorf("%w: %w", worldmachine.ErrInvalidInput, context.DeadlineExceeded), 1},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var attempts atomic.Int32
			rt.wmCaptureWork.retryBackoff = time.Millisecond
			rt.wmCaptureWork.runJob = func(context.Context, wmCaptureJob) error {
				attempts.Add(1)
				return tc.err
			}
			enqueueTestCaptureJob(t, rt)
			if err := rt.FlushWMCaptureQueue(ctx); err != nil {
				t.Fatal(err)
			}
			if got := attempts.Load(); got != tc.want {
				t.Fatalf("attempts = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestWMCaptureStopInterruptsBackoffAndBlockedAttempt(t *testing.T) {
	for name, block := range map[string]bool{"backoff": false, "attempt": true} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			started := make(chan struct{}, 8)
			var attempts atomic.Int32
			rt.wmCaptureWork.retryBackoff = time.Hour
			rt.wmCaptureWork.runJob = func(jobCtx context.Context, _ wmCaptureJob) error {
				attempts.Add(1)
				started <- struct{}{}
				if block {
					<-jobCtx.Done()
					return jobCtx.Err()
				}
				return context.DeadlineExceeded
			}
			enqueueTestCaptureJob(t, rt)
			<-started
			stopped := make(chan struct{})
			go func() { rt.Stop(); close(stopped) }()
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("Stop hung")
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("attempts after stop = %d, want 1", got)
			}
		})
	}
}

// A retried attempt stamps the time the captures were handed over, not the
// time of the retry.
func TestWMCaptureRetryKeepsArrivedAt(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var seen []time.Time
	rt.wmCaptureWork.retryBackoff = 20 * time.Millisecond
	rt.wmCaptureWork.runJob = func(_ context.Context, job wmCaptureJob) error {
		seen = append(seen, job.arrivedAt)
		if len(seen) == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	before := time.Now().UTC()
	enqueueTestCaptureJob(t, rt)
	after := time.Now().UTC()
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || !seen[0].Equal(seen[1]) || seen[0].Before(before) || seen[0].After(after) {
		t.Fatalf("arrivedAt per attempt = %v, want the enqueue time twice", seen)
	}
}

// hangingFinalizeProjection holds a batch's finalize until its context ends,
// as a stuck disk would after the host accepted the event.
type hangingFinalizeProjection struct {
	*store.Store
	entered chan struct{}
}

func (p hangingFinalizeProjection) FinalizeBatch(ctx context.Context, computerID, eventDigest string, receipt computerevent.Receipt, batch *computerevent.ProjectionBatch) error {
	if batch == nil {
		return p.Store.FinalizeBatch(ctx, computerID, eventDigest, receipt, batch)
	}
	p.entered <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

// Stop must not wait on the capture worker before it interrupts the appender's
// detached finalize, which ignores the job's cancellation for up to 5 minutes.
func TestStopInterruptsCaptureWorkerHeldInDetachedFinalize(t *testing.T) {
	const computerID = "computer-k23-stop"
	rt := chainBootstrapRuntime(t, computerID)
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "test"}, PrivateKey: privateKey}
	projection := hangingFinalizeProjection{Store: rt.store, entered: make(chan struct{}, 1)}
	appender, err := computerevent.NewComputerEventAppender(computerID, telemetryTestPinner{rollbackTestPinner{key}}, projection, rollbackTestCAS{key: key, projection: rt.store}, rollbackTestReceiptVerifier{})
	if err != nil {
		t.Fatal(err)
	}
	rt.eventAppender = appender
	if err := rt.store.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	if _, err := MintProvisionedGenesis(context.Background(), rt.store, appender, computerID, "owner-k23"); err != nil {
		t.Fatal(err)
	}
	enqueueTestCaptureJob(t, rt)
	select {
	case <-projection.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("capture job never reached finalize")
	}
	stopped := make(chan struct{})
	go func() { rt.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		appender.InterruptDetachedWork()
		t.Fatal("Stop hung behind the capture worker's detached finalize")
	}
}
