package store

import (
	"context"
	"fmt"
	"testing"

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
