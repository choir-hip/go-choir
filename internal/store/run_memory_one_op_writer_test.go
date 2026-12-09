package store

import (
	"context"
	"fmt"
	"testing"

	"reflect"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// K7 W1, the writer: entries the store is given together reach the tape as
// one op (batched 32 to an op), a lone entry as the single-entry op.

// Fails before the change: three entries were three ops (measured below).
func TestATurnOfRunMemoryIsOneTapeOp(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	if _, err := h.store.AppendRunMemoryEntries(ctx, rmTurn("run-t", rmTurnEntryCount, "turn")); err != nil {
		t.Fatal(err)
	}
	single, many, total := runMemoryTapeOps(h.store)
	t.Logf("tape ops for a %d-entry turn: %d (single-entry kind %d, batched kind %d)", rmTurnEntryCount, total, single, many)
	if total != 1 || many != 1 || single != 0 {
		t.Fatalf("a %d-entry turn took %d run-memory ops (%d single, %d batched), want exactly 1 batched", rmTurnEntryCount, total, single, many)
	}
	// The counters still count entries by kind: what reads them is unchanged.
	if got := h.store.TelemetryStats().RunMemoryOpsByKind["message"]; got != rmTurnEntryCount {
		t.Fatalf("run_memory_ops_by_kind[message] = %d, want %d (one per entry)", got, rmTurnEntryCount)
	}
}

// A lone entry keeps the form every binary reads.
func TestALoneRunMemoryEntryKeepsTheSingleEntryOp(t *testing.T) {
	h := newTapeHarness(t)
	if _, err := h.store.AppendRunMemoryEntry(context.Background(), rmTurn("run-one", 1, "x")[0]); err != nil {
		t.Fatal(err)
	}
	single, many, _ := runMemoryTapeOps(h.store)
	if single != 1 || many != 0 {
		t.Fatalf("lone entry: %d single, %d batched ops; want 1 single", single, many)
	}
}

// The rows a reader sees are the rows it saw: ids, order, seq, parent chain.
func TestBatchedRunMemoryEntriesNumberLikeSingleOnes(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	first, err := h.store.AppendRunMemoryEntry(ctx, rmTurn("run-n", 1, "open")[0])
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.store.AppendRunMemoryEntries(ctx, rmTurn("run-n", 3, "turn"))
	if err != nil {
		t.Fatal(err)
	}
	last, err := h.store.AppendRunMemoryEntry(ctx, rmTurn("run-n", 1, "after")[0])
	if err != nil {
		t.Fatal(err)
	}
	rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-n")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("%d rows, want 5", len(rows))
	}
	prev := first
	for i, e := range append(append([]types.RunMemoryEntry{}, got...), last) {
		row := rows[i+1]
		if row.EntryID != e.EntryID || row.Seq != prev.Seq+1 || row.ParentEntryID != prev.EntryID || row.Seq != e.Seq {
			t.Fatalf("row %d = %s seq %d parent %s; want %s seq %d parent %s", i+1, row.EntryID, row.Seq, row.ParentEntryID, e.EntryID, prev.Seq+1, prev.EntryID)
		}
		prev = row
	}
	// An append is acknowledged only once durable: the rows are readable on return.
	if _, many, _ := runMemoryTapeOps(h.store); many != 1 {
		t.Fatalf("batched ops = %d, want 1", many)
	}
}

// One op holds at most runMemoryOpMaxEntries entries; a longer list is several
// ops in order, and no row is lost.
func TestARunMemoryListLongerThanOneOpSplitsInOrder(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	n := 2*computerevent.RunMemoryEntriesMax + 5
	if _, err := h.store.AppendRunMemoryEntries(ctx, rmTurn("run-big", n, "big")); err != nil {
		t.Fatal(err)
	}
	_, many, _ := runMemoryTapeOps(h.store)
	if many != 3 {
		t.Fatalf("%d entries took %d batched ops, want 3", n, many)
	}
	rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-big")
	if err != nil || len(rows) != n {
		t.Fatalf("rows = %d, %v; want %d", len(rows), err, n)
	}
	for i, r := range rows {
		if r.Seq != int64(i+1) || r.EntryID != fmt.Sprintf("run-big-big-%d", i) {
			t.Fatalf("row %d = %s seq %d out of order", i, r.EntryID, r.Seq)
		}
	}
}

// The boundary of the split: 33 entries are one 32-entry op and one lone
// single-entry op, in order, with nothing lost.
func TestThirtyThreeEntriesAreABatchOf32AndALoneEntry(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	n := computerevent.RunMemoryEntriesMax + 1
	if _, err := h.store.AppendRunMemoryEntries(ctx, rmTurn("run-33", n, "b")); err != nil {
		t.Fatal(err)
	}
	single, many, total := runMemoryTapeOps(h.store)
	if single != 1 || many != 1 || total != 2 {
		t.Fatalf("%d entries took %d single and %d batched ops (%d in all), want 1, 1, 2", n, single, many, total)
	}
	rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-33")
	if err != nil || len(rows) != n {
		t.Fatalf("rows = %d, %v; want %d", len(rows), err, n)
	}
	for i, r := range rows {
		if r.Seq != int64(i+1) || r.EntryID != fmt.Sprintf("run-33-b-%d", i) {
			t.Fatalf("row %d = %s seq %d", i, r.EntryID, r.Seq)
		}
	}
}

// What the real writer puts on the tape replays to the live rows, and so does
// the retirement of a run it wrote in the batched form: the rebuilt store holds
// the other run and none of the retired one.
func TestTheRealWritersBatchAndItsRetirementReplayToTheLiveStore(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newReplayHarness(t, "computer-rm-writer-replay")
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	es := rmTurn("run-gone", 5, "g")
	for i := range es {
		es[i].CreatedAt = old.Add(time.Duration(i) * time.Second)
	}
	if _, err := h.live.AppendRunMemoryEntries(ctx, es); err != nil {
		t.Fatal(err)
	}
	if _, err := h.live.AppendRunMemoryEntries(ctx, rmTurn("run-kept", 4, "k")); err != nil {
		t.Fatal(err)
	}
	if _, many, _ := runMemoryTapeOps(h.live); many != 2 {
		t.Fatalf("batched ops = %d, want 2 (the writer's own)", many)
	}
	replayed := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replayed); err != nil {
		t.Fatalf("replay before retirement: %v", err)
	}
	if live, got := fingerprints(t, h.live), fingerprints(t, replayed); len(live) != 9 || !reflect.DeepEqual(live, got) {
		t.Fatalf("the writer's batch replays to %d rows against %d live", len(got), len(live))
	}
	fin := old
	if err := h.live.CreateRun(ctx, types.RunRecord{RunID: "run-gone", OwnerID: "owner-1", AgentID: "agent-1", ComputerID: "computer-1", State: types.RunCompleted, CreatedAt: old, UpdatedAt: old, FinishedAt: &fin}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.live.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	if rows, _ := h.live.ListRunMemoryEntries(ctx, "owner-1", "run-gone"); len(rows) != 0 {
		t.Fatalf("%d rows of the retired run remain live", len(rows))
	}
	rebuilt := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, rebuilt); err != nil {
		t.Fatalf("replay after retirement: %v", err)
	}
	if live, got := fingerprints(t, h.live), fingerprints(t, rebuilt); len(live) != 4 || !reflect.DeepEqual(live, got) {
		t.Fatalf("rebuilt store has %d rows, live %d; want the same 4 (the kept run)", len(got), len(live))
	}
}
