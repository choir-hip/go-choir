package newsroom

// Failure list: cold loading loses a v1 upsert, ignores a v2 suffix,
// accepts an unknown desk schema, or applies history to the wrong base.
import (
	"context"
	"encoding/json"
	"github.com/yusefmosiah/go-choir/internal/types"
	"testing"
	"time"
)

func TestMixedCheckpointColdChain(t *testing.T) {
	dir := t.TempDir()
	guest, err := openGuestStore(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx := durableCtx(context.Background())
	const owner, computer, desk = "test-owner", "test-computer", "d"
	at := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	tx := guest.BeginGuestTx(owner, computer)
	put := func(id string, v uint64, data any, engine bool) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		snap := &types.DeskTrajectorySnapshot{Schema: DurableTrajectorySchema, DeskID: desk, Role: "desk", BeatSlug: "test", StateVersion: v, LastBatchID: "b", State: raw}
		lr := types.LearningRecord{Version: types.LearningVersion, DecisionID: id, Stroke: types.LearningStrokeOutcome, Desk: desk, SubjectRef: desk, Action: "newsroom_trajectory_snapshot", PolicyRev: durablePolicyRev, DeskTrajectory: snap, CreatedAt: at.Format(time.RFC3339Nano)}
		if engine {
			snap.Schema = DurableStateSchema
			snap.Role = "engine"
			snap.DeskID = "newsroom:coordinator"
			lr.Desk = snap.DeskID
			lr.SubjectRef = "newsroom:engine"
			lr.Action = "newsroom_engine_checkpoint"
		}
		rec := learningCommitmentRecord(owner, computer, id, lr, at)
		if _, err := tx.AppendCommitmentRecord(ctx, owner, computer, rec, at); err != nil {
			t.Fatal(err)
		}
	}
	base := durableEngineSnapshot{Schema: DurableStateSchema, Version: 1, PersistVersion: 1}
	d0 := durableDeskSnapshot{ID: desk}
	put(engineRecordID(1), 1, base, true)
	put(snapshotRecordID(desk, 1), 1, d0, false)
	run := ResearchRun{ID: "r", QuestionKey: "q", Status: "completed", Sufficient: true}
	inc := durableIncidentSnapshot{ID: "i", Captures: []string{"a"}}
	for v := uint64(2); v <= 3; v++ {
		if v == 3 {
			run.Requests = []ResearchRequest{{ID: "req", QuestionKey: "q", DeskID: desk}}
			run.Reuses = []ResearchReuse{{RequestID: "req", ResultID: "result", DeskID: desk}}
			inc.Captures = []string{"a", "b"}
		}
		r := run
		next := durableEngineSnapshot{Schema: DurableStateSchema, Version: 1, PersistVersion: v, Research: map[string]*ResearchRun{"q": &r}, ResearchOrder: []string{"q"}}
		ds := durableDeskSnapshot{ID: desk, IncidentOrder: []string{"i"}, Incidents: []durableIncidentSnapshot{inc}}
		e := diffEngineSnapshot(&base, &next, v, Batch{ID: "b"}, "digest", nil)
		d := diffDeskSnapshot(&d0, &ds)
		if v == 2 {
			e.Schema = legacyEngineDeltaSchema
			d.Schema = legacyDeskDeltaSchema
		} else if len(e.ResearchAppend) != 1 || len(d.IncidentChanges) != 1 {
			t.Fatal("missing incremental fixture")
		}
		put(engineRecordID(v), v, e, true)
		put(snapshotRecordID(desk, v), v, d, false)
		if v == 3 {
			// Reuse the old suffix with a plausible version but a stale parent.
			e.BaseVersion, e.Version = 3, 4
			put(engineRecordID(4), 4, e, true)
		}
		base = next
		d0 = ds
	}
	put(snapshotRecordID(desk, 4), 4, map[string]string{"schema": "future"}, false)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	guest.Close()
	guest, err = openGuestStore(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	e, _, err := loadEngineCheckpointChain(ctx, guest, owner, computer, engineRecordID(3))
	if err != nil {
		t.Fatal(err)
	}
	if e.PersistVersion != 3 || e.Research["q"] == nil || len(e.Research["q"].Reuses) != 1 || e.Research["q"].Reuses[0].RequestID != "req" {
		t.Fatal("lost research history")
	}
	if _, _, err := loadEngineCheckpointChain(ctx, guest, owner, computer, engineRecordID(4)); err == nil {
		t.Fatal("accepted stale suffix")
	}
	d, err := loadDeskSnapshotChain(ctx, guest, owner, computer, snapshotRecordID(desk, 3), desk)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Incidents) != 1 || len(d.Incidents[0].Captures) != 2 || d.Incidents[0].Captures[0] != "a" || d.Incidents[0].Captures[1] != "b" {
		t.Fatal("lost incident history")
	}
	if _, err := loadDeskSnapshotChain(ctx, guest, owner, computer, snapshotRecordID(desk, 4), desk); err == nil {
		t.Fatal("accepted unknown schema")
	}
}
