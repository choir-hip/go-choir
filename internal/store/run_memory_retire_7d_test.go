package store

// The carry age at 7 days (docs/problems/
// paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md). Ways it can
// fail, written before the change:
//
//   - S1: a completed document-agent run finished 8 to 29 days ago is still
//     held as a carry source;
//   - S2: a run finished inside 7 days, a passivated run of any age, or an
//     inbox cursor row loses rows;
//   - S3: replay of the tape removes other rows than the live pass did;
//   - S4: the pass writes something other than the named-run retire op.

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestRunMemoryCarryOlderThanSevenDaysIsRetired(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	if runMemoryCarryMaxAge != 7*day {
		t.Errorf("runMemoryCarryMaxAge = %s, want 7 days", runMemoryCarryMaxAge)
	}
	for id, age := range map[string]time.Duration{"a-8": 8 * day, "a-29": 29 * day, "b-12": 12 * day, "b-20": 20 * day, "c-1": day, "c-6": 6 * day} {
		memSeedLifecycle(t, h, "owner-1", id, docAgent(id[:1]), types.RunCompleted, age, age, now)
	}
	memSeedLifecycle(t, h, "owner-1", "p-8", docAgent("p"), types.RunPassivated, 8*day, 8*day, now)
	memSeedLifecycle(t, h, "owner-1", "q-200", docAgent("q"), types.RunPassivated, 200*day, 200*day, now)
	before := memRunsWithRows(t, h.store)

	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	after := memRunsWithRows(t, h.store)
	want := map[string]int{}
	for id, n := range before {
		want[id] = n
	}
	for _, id := range []string{"a-8", "a-29", "b-12", "b-20"} {
		want[id] = 1 // the inbox cursor alone
	}
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("rows after the pass %v, want %v", after, want)
	}

	var batches [][]computerevent.ProjectionOp
	var named []string
	for _, rec := range h.tape.snapshot() {
		if rec.Kind != computerevent.EventProjectionBatchRecorded {
			continue
		}
		ops := h.tape.batchOps(t, rec)
		batches = append(batches, ops)
		for _, op := range ops {
			if op.Kind != computerevent.ProjectionOpRunMemoryRetire {
				continue
			}
			p, err := computerevent.DecodeRunMemoryRetire(op.Body)
			if err != nil {
				t.Fatal(err)
			}
			named = append(named, p.RunIDs...)
		}
	}
	if len(named) != 4 {
		t.Fatalf("the retire ops name %v, want the four aged runs", named)
	}
	replay, _ := vocabUpcastOpenStore(t, "memretire-7d-replay")
	tape := vocabUpcastTapeFromBatches(t, batches)
	vocabUpcastReplayTape(t, replay, tape, 0, len(tape))
	if got := memRunsWithRows(t, replay); !reflect.DeepEqual(got, after) {
		t.Fatalf("replay rows %v, live %v", got, after)
	}
}

// The wake runs the actor log's content pruner, and a telemetry or pruner
// error does not keep it from the rest of the wake.
func TestRetirementWakeRunsTheActorContentPruner(t *testing.T) {
	h := newTapeHarness(t)
	delay, done := telemetryRetireFirstDelay, retirementWakeDone
	t.Cleanup(func() { telemetryRetireFirstDelay, retirementWakeDone = delay, done })
	telemetryRetireFirstDelay = 10 * time.Millisecond
	finished := make(chan struct{}, 1)
	retirementWakeDone = func() {
		select {
		case finished <- struct{}{}:
		default:
		}
	}
	called := make(chan struct{}, 8)
	h.store.SetActorContentPruner(func(context.Context) (int64, error) {
		called <- struct{}{}
		return 0, errors.New("actor log busy")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.store.StartTelemetryRetirement(ctx, nil, nil)
	select {
	case <-finished:
	case <-time.After(30 * time.Second):
		t.Fatal("the wake did not finish")
	}
	if len(called) != 1 {
		t.Fatalf("the pruner ran %d times in one wake", len(called))
	}
}
