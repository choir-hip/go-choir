package autoputer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before implementation for the remaining direct hot
// readers and damaged-catalog startup:
//   - run-memory entries and agent cursors still read only the hot store when
//     verified archive coverage exists through the exact head;
//   - a multi-entry run_memory_entries op loses its entries or ordering;
//   - run-memory retirement is ignored by the archive so retired entries
//     remain readable;
//   - the compaction-summary run-event ledger read still goes directly to the
//     hot store;
//   - a damaged guest catalog at startup is treated as absent and silently
//     reverts every historical read to the hot store instead of returning a
//     visible refusal while canonical writes remain available.

func TestRuntimeHistoryArchiveRunMemoryCursorsAndCompactionParity(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-e2e-run-memory", "user-run-memory"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	fx.createRun(ownerID, fx.run2ID, "traj-run-memory-2")
	const run3ID = "run-e2e-memory-3"
	fx.createRun(ownerID, run3ID, "traj-run-memory-3")
	base := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	appendMemory := func(entry types.RunMemoryEntry) types.RunMemoryEntry {
		t.Helper()
		if entry.CreatedAt.IsZero() {
			entry.CreatedAt = base
		}
		got, err := fx.store.AppendRunMemoryEntry(ctx, entry)
		if err != nil {
			t.Fatalf("append run memory entry %s: %v", entry.EntryID, err)
		}
		return got
	}
	appendMemory(types.RunMemoryEntry{
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1",
		Kind: types.RunMemoryEntryMessage, Role: "user",
		Message: json.RawMessage(`{"role":"user","content":"first"}`), CreatedAt: base.Add(time.Second),
		Details: map[string]any{"tag": "first"},
	})
	appendMemory(types.RunMemoryEntry{
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1",
		Kind: types.RunMemoryEntryCompaction, Summary: "Run memory checkpoint\ncompacted", TokensBefore: 123,
		Reason: "threshold", Details: map[string]any{"source": "test"}, CreatedAt: base.Add(2 * time.Second),
	})
	appendMemory(types.RunMemoryEntry{
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1",
		Kind: "rlm_inbox_cursor", Summary: "cursor 4",
		Details: map[string]any{"channel_id": "chan-1", "desk_agent_id": "agent-1", "cursor": float64(4)},
		CreatedAt: base.Add(3 * time.Second),
	})
	// Batched multi-entry op (two entries in one run_memory_entries_recorded
	// projection op) and a second cursor across runs.
	_, err := fx.store.AppendRunMemoryEntries(ctx, []types.RunMemoryEntry{
		{RunID: fx.run2ID, OwnerID: ownerID, AgentID: "agent-1", Kind: types.RunMemoryEntryMessage, Role: "user",
			Message: json.RawMessage(`{"role":"user","content":"batch-one"}`), CreatedAt: base.Add(4 * time.Second)},
		{RunID: fx.run2ID, OwnerID: ownerID, AgentID: "agent-1", Kind: types.RunMemoryEntryMessage, Role: "assistant",
			Message: json.RawMessage(`{"role":"assistant","content":"batch-two"}`), CreatedAt: base.Add(5 * time.Second)},
	})
	if err != nil {
		t.Fatalf("append batched run memory: %v", err)
	}
	appendMemory(types.RunMemoryEntry{
		RunID: fx.run2ID, OwnerID: ownerID, AgentID: "agent-1",
		Kind: "rlm_inbox_cursor", Summary: "cursor 9",
		Details: map[string]any{"channel_id": "chan-1", "desk_agent_id": "agent-1", "cursor": float64(9)},
		CreatedAt: base.Add(6 * time.Second),
	})
	appendMemory(types.RunMemoryEntry{
		RunID: run3ID, OwnerID: ownerID, AgentID: "agent-2",
		Kind: types.RunMemoryEntryMessage, Role: "user",
		Message: json.RawMessage(`{"role":"user","content":"other agent"}`), CreatedAt: base.Add(7 * time.Second),
	})
	// Run events for the compaction-summary event-ledger read.
	fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress, types.EventRunCompactionStarted, types.EventRunCompactionCompleted)
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head: %+v err=%v", head, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatalf("backfill at head: %v", err)
	}
	auth := historycatalog.Authz{ComputerID: computerID, OwnerID: ownerID, Capability: historycatalog.CapabilityRead}
	for _, runID := range []string{fx.runID, fx.run2ID, run3ID} {
		want, err := fx.store.ListRunMemoryEntries(ctx, ownerID, runID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fx.archive.Reader.ReadRunMemoryEntries(ctx, auth, ownerID, runID, head.Sequence, head.CanonicalEventHead)
		if err != nil {
			t.Fatalf("archive run memory %s: %v", runID, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("run memory %s archive=%s want=%s", runID, mustJSON(t, got), mustJSON(t, want))
		}
	}
	checkAgent := func(agentID string, kinds []string) {
		t.Helper()
		want, err := fx.store.ListRunMemoryEntriesForAgent(ctx, ownerID, agentID, kinds)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fx.archive.Reader.ReadRunMemoryEntriesForAgent(ctx, auth, ownerID, agentID, kinds, head.Sequence, head.CanonicalEventHead)
		if err != nil {
			t.Fatalf("archive agent memory %s kinds=%v: %v", agentID, kinds, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("agent memory %s kinds=%v archive=%s want=%s", agentID, kinds, mustJSON(t, got), mustJSON(t, want))
		}
	}
	checkAgent("agent-1", nil)
	checkAgent("agent-1", []string{"rlm_inbox_cursor"})
	checkAgent("agent-2", nil)
	// Wrong owner/computer is forbidden before host lookup.
	wrongOwner := historycatalog.Authz{ComputerID: computerID, OwnerID: "user-other", Capability: historycatalog.CapabilityRead}
	if _, err := fx.archive.Reader.ReadRunMemoryEntries(ctx, wrongOwner, ownerID, fx.runID, head.Sequence, head.CanonicalEventHead); !errors.Is(err, historycatalog.ErrForbidden) {
		t.Fatalf("wrong owner run memory = %v", err)
	}
	// Runtime-construction reader wiring with incomplete fallback and exact
	// archive coverage.
	rt, _ := fx.runtimeHandler()
	wantRun1, err := fx.store.ListRunMemoryEntries(ctx, ownerID, fx.runID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rt.ListRunMemoryEntries(ctx, ownerID, fx.runID); err != nil || !reflect.DeepEqual(got, wantRun1) {
		t.Fatalf("runtime run memory archive parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantRun1))
	}
	wantCursors, err := fx.store.ListRunMemoryEntriesForAgent(ctx, ownerID, "agent-1", []string{"rlm_inbox_cursor"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rt.ListRunMemoryEntriesForAgent(ctx, ownerID, "agent-1", []string{"rlm_inbox_cursor"}); err != nil || !reflect.DeepEqual(got, wantCursors) {
		t.Fatalf("runtime agent cursor archive parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantCursors))
	}
	// Compaction-summary event ledger read parity.
	wantEvents, err := fx.store.ListEvents(ctx, fx.runID, 500)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rt.ListRunEvents(ctx, ownerID, fx.runID, 0, 500); err != nil || !reflect.DeepEqual(got, wantEvents) {
		t.Fatalf("runtime compaction ledger archive parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantEvents))
	}
	// A new write leaves coverage incomplete; runtime falls back to the
	// complete hot store until the catalog catches up, then serves archive.
	_ = appendMemory(types.RunMemoryEntry{
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1", Kind: types.RunMemoryEntryMessage, Role: "user",
		Message: json.RawMessage(`{"role":"user","content":"after-head"}`), CreatedAt: base.Add(8 * time.Second),
	})
	wantHot, err := fx.store.ListRunMemoryEntries(ctx, ownerID, fx.runID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rt.ListRunMemoryEntries(ctx, ownerID, fx.runID); err != nil || !reflect.DeepEqual(got, wantHot) {
		t.Fatalf("incomplete coverage fallback err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantHot))
	}
	head2, err := fx.store.Head(ctx, computerID)
	if err != nil || head2 == nil {
		t.Fatalf("head2: %+v err=%v", head2, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head2.Sequence, head2.CanonicalEventHead); err != nil {
		t.Fatalf("backfill head2: %v", err)
	}
	callBefore := fx.client.CallCounts()["history"]
	if got, err := rt.ListRunMemoryEntries(ctx, ownerID, fx.runID); err != nil || !reflect.DeepEqual(got, wantHot) {
		t.Fatalf("caught-up run memory err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantHot))
	}
	if fx.client.CallCounts()["history"] <= callBefore {
		t.Fatal("caught-up run memory read did not use the authorized opaque host transport")
	}
	// Retirement removes non-kept entries from the hot store and the verified
	// archive returns the same remaining set (cursor kept).
	retireBody, _ := json.Marshal(map[string]any{
		"run_ids": []string{fx.runID}, "keep_kinds": []string{"rlm_inbox_cursor"}, "reason": "test-retire",
	})
	if err := fx.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpRunMemoryRetire, Body: retireBody,
	}}); err != nil {
		t.Fatalf("append run memory retire op: %v", err)
	}
	head3, err := fx.store.Head(ctx, computerID)
	if err != nil || head3 == nil {
		t.Fatalf("head3: %+v err=%v", head3, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head3.Sequence, head3.CanonicalEventHead); err != nil {
		t.Fatalf("backfill after retire: %v", err)
	}
	wantRetired, err := fx.store.ListRunMemoryEntries(ctx, ownerID, fx.runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range wantRetired {
		if entry.Kind != "rlm_inbox_cursor" {
			t.Fatalf("retire kept unexpected kind %s: %+v", entry.Kind, entry)
		}
	}
	gotRetired, err := fx.archive.Reader.ReadRunMemoryEntries(ctx, auth, ownerID, fx.runID, head3.Sequence, head3.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(gotRetired, wantRetired) {
		t.Fatalf("retired run memory parity err=%v got=%s want=%s", err, mustJSON(t, gotRetired), mustJSON(t, wantRetired))
	}
	wantCursorsAfter, err := fx.store.ListRunMemoryEntriesForAgent(ctx, ownerID, "agent-1", []string{"rlm_inbox_cursor"})
	if err != nil {
		t.Fatal(err)
	}
	gotCursorsAfter, err := fx.archive.Reader.ReadRunMemoryEntriesForAgent(ctx, auth, ownerID, "agent-1", []string{"rlm_inbox_cursor"}, head3.Sequence, head3.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(gotCursorsAfter, wantCursorsAfter) {
		t.Fatalf("retired cursor parity err=%v got=%s want=%s", err, mustJSON(t, gotCursorsAfter), mustJSON(t, wantCursorsAfter))
	}
	// Catalog mutation is visible corruption, not a silent hot fallback.
	raw, err := sql.Open("sqlite", HistoryCatalogPath(fx.storePath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM history_catalog_run_memory WHERE entry_id = (SELECT entry_id FROM history_catalog_run_memory LIMIT 1)`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.archive.Reader.ReadRunMemoryEntries(ctx, auth, ownerID, fx.runID, head3.Sequence, head3.CanonicalEventHead); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("mutated run-memory catalog = %v, want ErrCorrupt", err)
	}
}

func TestDamagedHistoryCatalogAtStartupRefusesVisiblyWithoutBlockingCanonicalWrites(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-e2e-damaged-catalog", "user-damaged-catalog"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress)
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head: %+v err=%v", head, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatal(err)
	}
	// Simulate startup over a damaged catalog: close, then mutate a tape step
	// outside RecordBatch so opening validates and refuses it.
	if err := fx.archive.Close(); err != nil {
		t.Fatal(err)
	}
	catalogPath := HistoryCatalogPath(fx.storePath)
	raw, err := sql.Open("sqlite", catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE history_catalog_tape_steps SET event_digest=? WHERE computer_id=? AND tape_seq=1`,
		"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff", computerID); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	archive, opt, startupErr := historyArchiveStartupOption(catalogPath, computerID, fx.store, fx.client, fx.cipher, fx.keys)
	if startupErr == nil || archive != nil || opt == nil {
		t.Fatalf("damaged catalog startup = archive=%v optNil=%v err=%v, want visible refusal option", archive, opt == nil, startupErr)
	}
	cfg := provideriface.Config{
		ComputerID: fx.computerID, StorePath: fx.storePath,
		PromptRoot: filepath.Join(fx.dir, "prompts"), ProviderTimeout: time.Second,
	}
	rt := agentcore.New(cfg, fx.store, events.NewEventBus(), provider.NewStubProvider(0), opt)
	_, handler := rt, agentcore.NewAPIHandler(rt)
	// The historical route must return a visible 500 refusal, never fall back
	// silently to the hot store's 200.
	code, _, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != 500 {
		t.Fatalf("damaged catalog route status=%d body=%s, want visible 500 refusal", code, body)
	}
	if _, err := rt.ListRunMemoryEntries(ctx, ownerID, fx.runID); err == nil {
		t.Fatal("damaged catalog runtime run-memory read silently fell back to hot authority")
	}
	if _, err := rt.ListRunEvents(ctx, ownerID, fx.runID, 0, 100); err == nil {
		t.Fatal("damaged catalog runtime event-ledger read silently fell back to hot authority")
	}
	// Canonical guest writes remain available; only historical archive reads
	// refuse while the catalog is damaged.
	if err := fx.store.AppendEvent(ctx, &types.EventRecord{
		EventID: "damaged-catalog-write", RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1",
		TrajectoryID: fx.trajectory, Kind: types.EventRunProgress, Timestamp: time.Now().UTC(),
		Payload: json.RawMessage(`{"ok":true}`),
	}); err != nil {
		t.Fatalf("canonical write after damaged catalog: %v", err)
	}
	if _, err := os.Stat(catalogPath); err != nil {
		t.Fatalf("catalog path vanished: %v", err)
	}
	_ = filepath.Base(catalogPath)
}
