package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// K7 W1 fix-forward: a batch is bounded by bytes as well as by count. The host
// refuses a pinned event over its cap (64 MiB tape record, internal/tapestore);
// the tests give the recording tape a small cap of their own so no test
// allocates hundreds of MiB.
const rmTestPinCap = 64 << 10

func capPins(h *tapeHarness) {
	h.tape.pinErr = func(payload []byte) error {
		if len(payload) > rmTestPinCap {
			return fmt.Errorf("test host: pinned payload of %d bytes exceeds the %d byte cap", len(payload), rmTestPinCap)
		}
		return nil
	}
}

// fat is n entries of one run whose messages are each size bytes.
func fat(run string, n, size int) []types.RunMemoryEntry {
	es := rmTurn(run, n, "fat")
	for i := range es {
		es[i].Message = json.RawMessage(fmt.Sprintf(`{"role":"user","content":%q}`, strings.Repeat(string(rune('a'+i%26)), size)))
	}
	return es
}

func runMemoryEventCount(h *tapeHarness) int { return len(h.tape.records) }

// Six entries of 20 KiB: each fits the cap, together they do not.
func TestABatchOverTheEventCapIsSplitByBytes(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	capPins(h)
	lowerRunMemoryEventBytes(t, rmTestPinCap/2)
	es := fat("run-bytes", 6, 20<<10)
	got, err := h.store.AppendRunMemoryEntries(ctx, es)
	if err != nil {
		t.Fatalf("a batch of entries that each fit was refused as a whole: %v", err)
	}
	rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-bytes")
	if err != nil || len(rows) != 6 {
		t.Fatalf("rows = %d, %v; want 6", len(rows), err)
	}
	for i, r := range rows {
		if r.Seq != int64(i+1) || r.EntryID != es[i].EntryID || r.EntryID != got[i].EntryID {
			t.Fatalf("row %d = %s seq %d; want %s seq %d", i, r.EntryID, r.Seq, es[i].EntryID, i+1)
		}
		if i > 0 && r.ParentEntryID != rows[i-1].EntryID {
			t.Fatalf("row %d parent %s, want %s", i, r.ParentEntryID, rows[i-1].EntryID)
		}
	}
	if n := runMemoryEventCount(h); n < 2 {
		t.Fatalf("tape events = %d, want the batch spread over several", n)
	}
}

// An entry that alone is over the cap behaves as the single-entry op always
// did: it is its own op, in its own event, and the host refuses it. Entries
// before it in the list are durable (the old form wrote one event per entry);
// nothing after it is written.
func TestAnEntryOverTheCapAloneIsALoneSingleEntryOp(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	capPins(h)
	lowerRunMemoryEventBytes(t, rmTestPinCap/2)
	es := fat("run-huge", 3, 1<<10)
	es[1] = fat("run-huge", 3, rmTestPinCap+1)[1]
	_, err := h.store.AppendRunMemoryEntries(ctx, es)
	if err == nil {
		t.Fatal("an entry over the host cap was accepted")
	}
	rows, _ := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-huge")
	if len(rows) != 1 || rows[0].EntryID != es[0].EntryID {
		t.Fatalf("rows after the refusal = %d; want only the entry before the huge one", len(rows))
	}
	single, many, _ := runMemoryTapeOps(h.store)
	if single != 1 || many != 0 {
		t.Fatalf("ops: %d single, %d batched; want the first entry as a lone single-entry op", single, many)
	}
}

// A refused batch pins no tape event and leaves no row.
func TestAFailedBatchPinsNoTapeEvent(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	before := runMemoryEventCount(h)
	h.tape.pinErr = func([]byte) error { return fmt.Errorf("test host: refused") }
	if _, err := h.store.AppendRunMemoryEntries(ctx, rmTurn("run-fail", 4, "f")); err == nil {
		t.Fatal("a refused pin was reported as success")
	}
	if got := runMemoryEventCount(h); got != before {
		t.Fatalf("tape events %d -> %d after a refused batch", before, got)
	}
	if rows, _ := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-fail"); len(rows) != 0 {
		t.Fatalf("%d rows after a refused batch", len(rows))
	}
}

// The byte split replays to the live store.
func TestAByteSplitBatchReplaysToTheLiveStore(t *testing.T) {
	ctx := context.Background()
	lowerRunMemoryEventBytes(t, 48<<10)
	h := newReplayHarness(t, "computer-rm-bytes-replay")
	if _, err := h.live.AppendRunMemoryEntries(ctx, fat("run-r", 7, 20<<10)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.live.AppendRunMemoryEntries(ctx, rmTurn("run-r2", 3, "s")); err != nil {
		t.Fatal(err)
	}
	rebuilt := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, rebuilt); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if live, got := fingerprints(t, h.live), fingerprints(t, rebuilt); len(live) != 10 || !reflect.DeepEqual(live, got) {
		t.Fatalf("rebuilt %d rows, live %d, or they differ", len(got), len(live))
	}
}

// Two runs' batched turns that queue behind a held commit share one tape
// event, each still one batched op, and both are readable once acknowledged.
func TestTwoBatchedRunMemoryTurnsShareOneGroupEvent(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	h.warm()
	gate := h.holdNextCAS()
	leadDone := make(chan error, 1)
	go func() {
		leadDone <- h.store.AppendEvent(ctx, h.event("lead", "run-lead", "owner-1", types.EventRunCompleted, telemetryBase))
	}()
	<-gate.entered
	runs := distinctRunMemoryRuns(h.store, 2)
	done := make(chan error, 2)
	for i, run := range runs {
		i, run := i, run
		go func() {
			_, err := h.store.AppendRunMemoryEntries(ctx, rmTurn(run, 3, "g"))
			done <- err
		}()
		waitFor(t, fmt.Sprintf("turn %d pending", i), 5*time.Second, func() bool { return h.pendingMembers() >= i+1 })
	}
	close(gate.release)
	if err := <-leadDone; err != nil {
		t.Fatal(err)
	}
	for range runs {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	shared := 0
	for _, rec := range h.tape.snapshot() {
		batched := 0
		for _, op := range h.tape.batchOps(t, rec) {
			if string(op.Kind) == wireManyEntries {
				batched++
			}
		}
		if batched == 2 {
			shared++
		}
	}
	if shared != 1 {
		t.Fatalf("%d events hold both batched ops, want 1", shared)
	}
	for _, run := range runs {
		if rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", run); err != nil || len(rows) != 3 {
			t.Fatalf("run %s rows = %d, %v; want 3", run, len(rows), err)
		}
	}
}
