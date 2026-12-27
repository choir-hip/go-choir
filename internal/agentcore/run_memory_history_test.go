package agentcore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before implementation for the compaction-summary
// reader:
//   - compactRunEventLedger reads only the hot store even when the verified
//     archive covers the run through the exact projection head;
//   - incomplete coverage fails instead of falling back to the complete hot
//     store, or unavailable/corrupt archive data silently falls back;
//   - the summary produced through the archive differs from the hot-store
//     summary.
func TestRunMemoryCompactionSummaryUsesVerifiedArchiveWhenCovered(t *testing.T) {
	rt, _ := testAPISetup(t)
	ctx := context.Background()
	run, err := rt.createRunWithMetadata(ctx, "archive compaction summary", "user-alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []types.EventKind{types.EventRunStarted, types.EventRunProgress, types.EventRunCompactionStarted, types.EventRunCompactionCompleted}
	for i, kind := range kinds {
		payload, _ := json.Marshal(map[string]any{"index": i})
		ev := &types.EventRecord{
			EventID:   fmt.Sprintf("%s-compaction-ev-%d", run.RunID, i),
			Timestamp: time.Date(2026, 12, 27, 15, 0, i, 0, time.UTC),
			RunID:     run.RunID, OwnerID: run.OwnerID, AgentID: run.AgentID, TrajectoryID: run.TrajectoryID,
			Kind: kind, Payload: payload,
		}
		if err := rt.store.AppendEvent(ctx, ev); err != nil {
			t.Fatalf("append event %d: %v", i, err)
		}
	}
	allEvents, err := rt.Store().ListEvents(ctx, run.RunID, 500)
	if err != nil || len(allEvents) < len(kinds) {
		t.Fatalf("hot events = %d err=%v, want at least %d", len(allEvents), err, len(kinds))
	}
	rawDB, err := sql.Open("sqlite", store.StateDBPath(rt.cfg.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("b", 64)
	if _, err := rawDB.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)
		ON CONFLICT(computer_id) DO UPDATE SET sequence=excluded.sequence, canonical_event_head=excluded.canonical_event_head`,
		rt.cfg.ComputerID, 9, head, head, head, head, head, 7, 129, "2026-12-27T15:00:00Z"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunHistory{page: historyread.RunHistoryPage{Events: allEvents}}
	rt.SetRunHistoryReader(fake)
	got, err := rt.ListRunEvents(ctx, run.OwnerID, run.RunID, 0, 500)
	if err != nil || !reflect.DeepEqual(got, allEvents) || fake.calls != 1 {
		t.Fatalf("archive event ledger read = %d events err=%v calls=%d", len(got), err, fake.calls)
	}
	// The compaction summary built through the archive must be byte-identical
	// to the summary built from the same hot event list.
	sourceText, _, _ := serializeRunEventLedgerForCheckpoint(run, allEvents)
	wantSummary := summarizeRunEventLedgerCheckpoint("continuation_selection", sourceText)
	emitCalls := 0
	manager := newRunMemoryManager(rt.store, run, rt.cfg, func(types.EventKind, string, json.RawMessage) {
		emitCalls++
	}).withHistoryReader(rt)
	callsBefore := fake.calls
	compacted, err := manager.compactRunEventLedger(ctx, nil, "continuation_selection")
	if err != nil || !compacted {
		t.Fatalf("compactRunEventLedger = %v, %v", compacted, err)
	}
	if fake.calls <= callsBefore {
		t.Fatal("compaction summary did not read the event ledger through the installed archive reader")
	}
	if emitCalls != 2 {
		t.Fatalf("compaction emitted %d events, want started+completed", emitCalls)
	}
	entries, err := rt.store.ListRunMemoryEntries(ctx, run.OwnerID, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var summary string
	for _, entry := range entries {
		if entry.Kind == types.RunMemoryEntryCompaction {
			summary = entry.Summary
		}
	}
	if summary != wantSummary {
		t.Fatalf("archive compaction summary differs:\narchive=%q\nwant   =%q", summary, wantSummary)
	}
	// Incomplete coverage falls back to the complete hot store.
	fake.err = fmt.Errorf("%w: catalog behind", historycatalog.ErrIncomplete)
	callsBefore = fake.calls
	got, err = rt.ListRunEvents(ctx, run.OwnerID, run.RunID, 0, 500)
	if err != nil || !reflect.DeepEqual(got, allEvents) || fake.calls <= callsBefore {
		t.Fatalf("incomplete fallback ledger = %d events err=%v calls=%d", len(got), err, fake.calls)
	}
	// Corrupt/unavailable archive data is a visible refusal, never a fallback.
	fake.err = fmt.Errorf("%w: damaged", historycatalog.ErrCorrupt)
	if _, err := rt.ListRunEvents(ctx, run.OwnerID, run.RunID, 0, 500); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("corrupt archive ledger error = %v, want ErrCorrupt refusal", err)
	}
}
