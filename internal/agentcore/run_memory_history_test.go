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

type fakeCarryHistory struct {
	fakeRunHistory
	carryCalls  int
	carrySource string
	carryEntry  []types.RunMemoryEntry
	carryErr    error
	lastOwner   string
	lastComp    string
	lastAgent   string
	lastExclude string
}

func (f *fakeCarryHistory) ReadLatestActorRunMemoryEntries(ctx context.Context, auth historycatalog.Authz, ownerID, computerID, agentID, excludeRunID string, throughHead uint64, headDigest string) (string, []types.RunMemoryEntry, error) {
	f.carryCalls++
	f.lastOwner, f.lastComp, f.lastAgent, f.lastExclude = ownerID, computerID, agentID, excludeRunID
	if f.carryErr != nil {
		return "", nil, f.carryErr
	}
	return f.carrySource, f.carryEntry, nil
}

// Failure list, written before implementation for passivated carry:
//   - carryActorConversation still calls the hot store instead of the runtime
//     verified archive reader;
//   - incomplete archive coverage fails instead of falling back to the
//     complete hot store;
//   - corrupt archive data silently falls back to hot authority;
//   - the carried conversation differs through the archive.
func TestCarryUsesVerifiedArchiveWithIncompleteFallbackAndCorruptRefusal(t *testing.T) {
	rt, _ := testAPISetup(t)
	ctx := context.Background()
	rawDB, err := sql.Open("sqlite", store.StateDBPath(rt.cfg.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	h := strings.Repeat("c", 64)
	if _, err := rawDB.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)
		ON CONFLICT(computer_id) DO UPDATE SET sequence=excluded.sequence, canonical_event_head=excluded.canonical_event_head`,
		rt.cfg.ComputerID, 3, h, h, h, h, h, 7, 129, "2026-12-27T15:00:00Z"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	const agentID = "texture:doc-carry-archive"
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	src := types.RunRecord{RunID: "carry-source-run", AgentID: agentID, OwnerID: "user-alice", ComputerID: rt.cfg.ComputerID,
		State: types.RunPassivated, Prompt: "source", CreatedAt: now, UpdatedAt: now}
	if err := rt.store.CreateRun(ctx, src); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: src.RunID, OwnerID: src.OwnerID, AgentID: agentID, Kind: types.RunMemoryEntryMessage, Role: "user",
		Message: json.RawMessage(`{"role":"user","content":[{"type":"text","text":"carried through archive"}]}`), CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	wantEntries, err := rt.store.ListRunMemoryEntries(ctx, src.OwnerID, src.RunID)
	if err != nil || len(wantEntries) != 1 {
		t.Fatalf("seed entries = %d err=%v", len(wantEntries), err)
	}
	newDst := func(id string) *types.RunRecord {
		rec := &types.RunRecord{RunID: id, AgentID: agentID, OwnerID: src.OwnerID, ComputerID: rt.cfg.ComputerID,
			State: types.RunRunning, Prompt: "dst", CreatedAt: now.Add(time.Minute), UpdatedAt: now.Add(time.Minute)}
		if err := rt.store.CreateRun(ctx, *rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	fake := &fakeCarryHistory{carrySource: src.RunID, carryEntry: wantEntries}
	rt.SetRunHistoryReader(fake)
	// Covered archive path: the manager reads the source and entries through
	// the runtime interface, not directly from the hot store.
	dst := newDst("carry-dst-archive")
	m := newRunMemoryManager(rt.store, dst, rt.cfg, nil).withHistoryReader(rt)
	if err := m.carryActorConversation(ctx, dst.OwnerID, dst.ComputerID, dst.AgentID, dst.RunID); err != nil {
		t.Fatalf("archive carry: %v", err)
	}
	if fake.carryCalls != 1 || fake.lastOwner != src.OwnerID || fake.lastComp != rt.cfg.ComputerID || fake.lastAgent != agentID || fake.lastExclude != dst.RunID {
		t.Fatalf("archive carry calls=%d args=%q/%q/%q/%q", fake.carryCalls, fake.lastOwner, fake.lastComp, fake.lastAgent, fake.lastExclude)
	}
	got, err := rt.store.ListRunMemoryEntries(ctx, dst.OwnerID, dst.RunID)
	if err != nil || len(got) == 0 {
		t.Fatalf("carried dst rows = %d err=%v", len(got), err)
	}
	// Incomplete coverage falls back to the complete hot store.
	fake.carryErr = fmt.Errorf("%w: catalog behind", historycatalog.ErrIncomplete)
	dst2 := newDst("carry-dst-fallback")
	m2 := newRunMemoryManager(rt.store, dst2, rt.cfg, nil).withHistoryReader(rt)
	if err := m2.carryActorConversation(ctx, dst2.OwnerID, dst2.ComputerID, dst2.AgentID, dst2.RunID); err != nil {
		t.Fatalf("incomplete fallback carry: %v", err)
	}
	if fake.carryCalls != 2 {
		t.Fatalf("incomplete carry calls = %d, want 2", fake.carryCalls)
	}
	if got, err := rt.store.ListRunMemoryEntries(ctx, dst2.OwnerID, dst2.RunID); err != nil || len(got) == 0 {
		t.Fatalf("fallback dst rows = %d err=%v", len(got), err)
	}
	// Corrupt archive data is a visible refusal, not a hot fallback.
	fake.carryErr = errors.Join(historycatalog.ErrCorrupt, historycatalog.ErrIncomplete)
	dst3 := newDst("carry-dst-corrupt")
	m3 := newRunMemoryManager(rt.store, dst3, rt.cfg, nil).withHistoryReader(rt)
	if err := m3.carryActorConversation(ctx, dst3.OwnerID, dst3.ComputerID, dst3.AgentID, dst3.RunID); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("corrupt carry error = %v, want ErrCorrupt", err)
	}
	if got, err := rt.store.ListRunMemoryEntries(ctx, dst3.OwnerID, dst3.RunID); err != nil || len(got) != 0 {
		t.Fatalf("corrupt carry wrote rows = %d err=%v", len(got), err)
	}
}

type fakeCursorHistory struct {
	fakeRunHistory
	entries []types.RunMemoryEntry
	err     error
	calls   int
}

func (f *fakeCursorHistory) ReadRunMemoryEntries(ctx context.Context, auth historycatalog.Authz, ownerID, runID string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.entries, nil
}

func (f *fakeCursorHistory) ReadRunMemoryEntriesForAgent(ctx context.Context, auth historycatalog.Authz, ownerID, agentID string, kinds []string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.entries, nil
}

func TestInboxCursorRuntimeStoreUsesVerifiedArchiveWithFallback(t *testing.T) {
	rt, _ := testAPISetup(t)
	ctx := context.Background()
	rawDB, err := sql.Open("sqlite", store.StateDBPath(rt.cfg.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	h := strings.Repeat("d", 64)
	if _, err := rawDB.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)
		ON CONFLICT(computer_id) DO UPDATE SET sequence=excluded.sequence, canonical_event_head=excluded.canonical_event_head`,
		rt.cfg.ComputerID, 2, h, h, h, h, h, 7, 129, "2026-12-27T15:00:00Z"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	const ownerID, agentID = "user-alice", "texture:doc-cursor"
	rec := &types.RunRecord{RunID: "cursor-run", AgentID: agentID, OwnerID: ownerID, ComputerID: rt.cfg.ComputerID, State: types.RunRunning, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	if err := rt.store.CreateRun(ctx, *rec); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: rec.RunID, OwnerID: ownerID, AgentID: agentID, Kind: "rlm_inbox_cursor",
		Details: map[string]any{"channel_id": "chan-a", "desk_agent_id": agentID, "cursor": float64(12)}, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	hot, err := rt.store.ListRunMemoryEntriesForAgent(ctx, ownerID, agentID, []string{"rlm_inbox_cursor"})
	if err != nil || len(hot) != 1 {
		t.Fatalf("seed cursor = %d err=%v", len(hot), err)
	}
	fake := &fakeCursorHistory{entries: hot}
	rt.SetRunHistoryReader(fake)
	cursor, err := LoadInboxCursorForDesk(ctx, rt.cursorStore(), ownerID, agentID, "chan-a")
	if err != nil || cursor != 12 || fake.calls != 1 {
		t.Fatalf("archive cursor store = %d calls=%d err=%v, want 12/1", cursor, fake.calls, err)
	}
	// Incomplete coverage falls back to the complete hot store/cache.
	fake.err = fmt.Errorf("%w: catalog behind", historycatalog.ErrIncomplete)
	cursor, err = LoadInboxCursorForDesk(ctx, rt.cursorStore(), ownerID, agentID, "chan-a")
	if err != nil || cursor != 12 || fake.calls != 2 {
		t.Fatalf("incomplete cursor fallback = %d calls=%d err=%v, want 12/2", cursor, fake.calls, err)
	}
	// Corrupt archive data is a visible refusal, not a hot fallback.
	fake.err = errors.Join(historycatalog.ErrCorrupt, historycatalog.ErrIncomplete)
	if _, err := LoadInboxCursorForDesk(ctx, rt.cursorStore(), ownerID, agentID, "chan-a"); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("corrupt cursor archive = %v, want ErrCorrupt", err)
	}
	if _, err := rt.MaxInboxCursorForAgent(ctx, ownerID, agentID, "chan-a"); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("corrupt runtime cursor = %v, want ErrCorrupt", err)
	}
}
