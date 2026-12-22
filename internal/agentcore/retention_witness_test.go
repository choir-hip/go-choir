package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// K7 R1: a store that has run the daily retirement passes (telemetry retire
// ops, run-memory retire ops with the 7-day carry-slot cap) is rebuilt from
// its tape the way the product rebuilds one (the replay probe), and the real
// witness (LiveStoreWitness, the extractor the checkpoint, the replay probe and
// the snapshot all use) of the rebuilt store equals the live one's, with
// the replay-completeness verdict equivalent. Not covered here, and why: the
// row bound and an acceptance recorded between a pass's snapshot and its op
// need the store's unexported knobs; internal/store tests pin them with row
// equality against a replayed store (TestRetireTelemetryBoundsRowsPerOp,
// TestRetireKeepsALineCitedByAnAcceptanceRecordedMidPass).
func TestRetentionPassesLeaveARebuildFromTheTapeWitnessEqual(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-retention-witness"
	rt, _ := selfdevReplayRuntime(t, computerID)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	st := rt.store

	events := []struct {
		id   string
		kind types.EventKind
		ago  time.Duration
	}{
		{"cell-old", types.EventDeskCell, 20 * day},
		{"cell-new", types.EventDeskCell, 2 * day},
		{"res-cited", types.EventToolResult, 30 * day},
		{"res-plain", types.EventToolResult, 30*day - time.Minute},
		{"delta-ancient", types.EventRunDelta, 100 * day},
		{"served-ancient", types.EventModelServed, 200 * day},
	}
	for _, e := range events {
		rec := &types.EventRecord{EventID: e.id, RunID: "run-1", OwnerID: "owner-1", TrajectoryID: "traj-1",
			Kind: e.kind, Timestamp: now.Add(-e.ago), Payload: json.RawMessage(fmt.Sprintf(`{"id":%q}`, e.id))}
		if err := st.AppendEvent(ctx, rec); err != nil {
			t.Fatalf("append %s: %v", e.id, err)
		}
	}
	if _, err := st.UpsertRunAcceptance(ctx, types.RunAcceptanceRecord{
		OwnerID: "owner-1", TargetMissionID: "mission-1", TrajectoryID: "traj-1",
		EvidenceRefs: []types.RunAcceptanceEvidenceRef{{RefID: "event:res-cited", Kind: "tool.result", EventID: "res-cited"}},
	}); err != nil {
		t.Fatal(err)
	}

	seedRunAs := func(runID, agentID string, state types.RunState, finishedAgo, entryAgo time.Duration) {
		fin := now.Add(-finishedAgo)
		rec := types.RunRecord{RunID: runID, AgentID: agentID, OwnerID: "owner-1", ComputerID: computerID,
			State: state, CreatedAt: fin.Add(-time.Hour), UpdatedAt: fin, FinishedAt: &fin}
		if err := st.CreateRunOG(ctx, rec); err != nil {
			t.Fatalf("create run %s: %v", runID, err)
		}
		for i, kind := range []types.RunMemoryEntryKind{"message", "message", "rlm_inbox_cursor"} {
			if _, err := st.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{RunID: runID, OwnerID: "owner-1", AgentID: agentID,
				Kind: kind, Role: "user", Message: json.RawMessage(`{"text":"hello"}`),
				CreatedAt: now.Add(-entryAgo + time.Duration(i)*time.Second)}); err != nil {
				t.Fatalf("append %s: %v", runID, err)
			}
		}
	}
	seedRun := func(runID, agentID string, finishedAgo, entryAgo time.Duration) {
		seedRunAs(runID, agentID, types.RunCompleted, finishedAgo, entryAgo)
	}
	dormant := deskmanifest.DocumentInbox("document-dormant")
	live := deskmanifest.DocumentInbox("document-live")
	seedRun("dm-1", dormant, 100*day, 100*day)
	seedRun("dm-2", dormant, 95*day, 95*day)
	seedRun("lv-1", live, 6*day, 60*day) // finished inside the 7-day cap, entries old
	seedRun("lv-2", live, 5*day, 5*day)
	seedRun("wk-1", "worker-1", 40*day, 40*day)
	// A completed run past the cap above an older passivated run: the cap must
	// not hand the carry to the older one.
	mixed := deskmanifest.DocumentInbox("document-mixed")
	seedRunAs("old-ps", mixed, types.RunPassivated, 90*day, 90*day)
	seedRunAs("new-c", mixed, types.RunCompleted, 35*day, 35*day)
	carry := func() string {
		id, _, err := st.LatestActorRunMemoryEntries(ctx, "owner-1", computerID, mixed, "")
		if err != nil {
			return ""
		}
		return id
	}
	if before := carry(); before != "new-c" {
		t.Fatalf("carry before the passes = %q", before)
	}

	control, err := rt.ReplayCompleteness(ctx, computerID)
	if err != nil {
		t.Fatal(err)
	}
	if !control.Result.Equivalent() {
		t.Fatalf("control: the seeded store is not replay-equivalent before any retirement: %#v", control.Result.Differences)
	}

	if ops, err := st.RetireTelemetry(ctx, now); err != nil || ops == 0 {
		t.Fatalf("RetireTelemetry = %d, %v", ops, err)
	}
	if ops, err := st.RetireRunMemory(ctx, now); err != nil || ops == 0 {
		t.Fatalf("RetireRunMemory = %d, %v", ops, err)
	}

	// The passes did what they should: the cell and the uncited result are
	// gone; the cited result, the deferred and learning kinds stay; the dormant
	// slots and the worker run lost their messages; the live slots kept theirs.
	left := map[string]bool{}
	rows, err := st.DB().QueryContext(ctx, `SELECT json_extract(metadata, '$.event_id') FROM og_objects WHERE object_kind = 'choir.event'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left[id] = true
	}
	_ = rows.Close()
	for id, want := range map[string]bool{"cell-old": false, "cell-new": true, "res-cited": true, "res-plain": false, "delta-ancient": true, "served-ancient": true} {
		if left[id] != want {
			t.Errorf("event %s present=%v, want %v", id, left[id], want)
		}
	}
	if after := carry(); after != "new-c" {
		t.Errorf("carry after the passes = %q, want new-c (never the older passivated run)", after)
	}
	for runID, want := range map[string]int{"new-c": 3, "old-ps": 3, "dm-1": 1, "dm-2": 1, "wk-1": 1, "lv-1": 3, "lv-2": 3} {
		var n int
		if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM run_memory_entries WHERE loop_id = ?`, runID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("run %s holds %d entries, want %d", runID, n, want)
		}
	}

	probe, err := rt.openReplayProbe(ctx, computerID)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.close()
	if !probe.report.Result.Equivalent() {
		var keys []string
		for _, d := range probe.report.Result.Differences {
			keys = append(keys, d.Key)
		}
		t.Fatalf("the rebuilt store is not equivalent after the passes: %v", keys)
	}
	liveW, err := LiveStoreWitness(ctx, st.DB())
	if err != nil {
		t.Fatal(err)
	}
	rebuiltW, err := LiveStoreWitness(ctx, probe.replayStore.DB())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(liveW, rebuiltW) {
		for table, a := range liveW.Tables {
			if b := rebuiltW.Tables[table]; a != b {
				t.Errorf("witness of table %s differs: live %s, rebuilt %s", table, a, b)
			}
		}
		t.Fatalf("witness differs: live root %s, rebuilt root %s", liveW.ContentRoot, rebuiltW.ContentRoot)
	}
	// Negative control: a live-only change (a retirement that skipped the
	// tape) is seen by the same witness.
	if _, err := st.DB().ExecContext(ctx, `DELETE FROM run_memory_entries WHERE loop_id = 'lv-2'`); err != nil {
		t.Fatal(err)
	}
	drifted, err := LiveStoreWitness(ctx, st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(drifted, rebuiltW) {
		t.Fatal("the witness did not see a live-only delete: the equality above proves nothing")
	}
	// ... and so is a live-only delete of an object row.
	if _, err := st.DB().ExecContext(ctx, `DELETE FROM og_objects WHERE obj_id = (SELECT MIN(obj_id) FROM og_objects WHERE object_kind = 'choir.event')`); err != nil {
		t.Fatal(err)
	}
	drifted2, err := LiveStoreWitness(ctx, st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(drifted2, drifted) {
		t.Fatal("the witness did not see a live-only delete of an og_objects row")
	}
}
