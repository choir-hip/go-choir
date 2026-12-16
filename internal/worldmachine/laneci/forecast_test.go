package laneci

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestScoreBaselineChronologicalLaplaceAndExclusions(t *testing.T) {
	ctx := context.Background()
	st := worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{
		OwnerID:    "owner-1",
		ComputerID: "comp-1",
	})
	baseT := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	type row struct {
		runID   int64
		branch  string
		prob    float64
		concl   string
		jobs    []Job
		offsetM int
	}
	rows := []row{
		{runID: 1, branch: "lane/alpha", prob: 0.8, concl: "failure", offsetM: 0, jobs: []Job{{ID: 101, Name: "Landing Gates", Conclusion: "failure", Steps: []Step{{Name: "Run gates", Conclusion: "failure"}}, LogTail: "FAIL: check-store-handles\n"}}},
		{runID: 2, branch: "lane/beta", prob: 0.2, concl: "success", offsetM: 10},
		{runID: 3, branch: "lane/gamma", prob: 0.7, concl: "failure", offsetM: 20, jobs: []Job{{ID: 103, Name: "Landing Gates", Conclusion: "failure", Steps: []Step{{Name: "Run gates", Conclusion: "failure"}}, LogTail: "FAIL: check-store-handles\n"}}},
		{runID: 4, branch: "lane/delta", prob: 0.3, concl: "success", offsetM: 30},
		// Voided (cancelled) run must be excluded.
		{runID: 5, branch: "lane/voided", prob: 0.9, concl: "cancelled", offsetM: 40},
		// Mechanical missing-trailer-only refusal must be excluded.
		{runID: 6, branch: "lane/mech", prob: 0.9, concl: "failure", offsetM: 50, jobs: []Job{{
			ID: 106, Name: "Landing Gates", Conclusion: "failure",
			Steps: []Step{{Name: "Guest security epoch", Conclusion: "failure"}},
			LogTail: "guest-security-epoch: FAIL abcdef123456 \"test commit\" touches internal/agentcore/x.go\nmissing trailer: Security-Effect-Reviewed-By:\n",
		}}},
		// Second run on lane/alpha must be excluded when firstPerLane=true.
		{runID: 7, branch: "lane/alpha", prob: 0.5, concl: "success", offsetM: 60},
	}

	for _, r := range rows {
		created := baseT.Add(time.Duration(r.offsetM) * time.Minute)
		completed := created.Add(5 * time.Minute)
		horizon := created.Add(15 * time.Minute)
		run := WorkflowRun{
			ID:         r.runID,
			HeadBranch: r.branch,
			HeadSHA:    "deadbeef",
			Status:     "queued",
			CreatedAt:  created.Format(time.RFC3339),
		}
		if _, err := RecordQueuedRun(ctx, st, run, nil, created); err != nil {
			t.Fatalf("RecordQueuedRun(%d): %v", r.runID, err)
		}
		if err := EnsureEntities(ctx, st, []string{DeskChoirSoftwareID, CIFailID(r.runID)}, created); err != nil {
			t.Fatal(err)
		}
		fc := NewRunFailureForecast(ForecastEventID(r.runID), DeskChoirSoftwareID, r.runID, r.branch, r.prob, created, horizon, time.Minute, "test")
		if err := st.Call(ctx, fc); err != nil {
			t.Fatalf("Call(%d): %v", r.runID, err)
		}
		run.Status = "completed"
		run.Conclusion = r.concl
		run.UpdatedAt = completed.Format(time.RFC3339)
		if _, err := RecordCompletedRun(ctx, st, run, r.jobs, DeskChoirSoftwareID, completed); err != nil {
			t.Fatalf("RecordCompletedRun(%d): %v", r.runID, err)
		}
	}

	// Before horizon + grace of run 1 (baseT + 16m), SettleCompletedRuns settles nothing (Law L3).
	early, err := SettleCompletedRuns(ctx, st, DeskChoirSoftwareID, baseT.Add(16*time.Minute))
	if err != nil {
		t.Fatalf("early SettleCompletedRuns: %v", err)
	}
	if len(early.Settled) != 0 {
		t.Fatalf("Law L3 violated: settled %d forecasts before grace elapsed", len(early.Settled))
	}

	// After all horizons + grace have elapsed, settle all 7 forecasts, record scores & recurring lesson.
	settleTime := baseT.Add(2 * time.Hour)
	rep, err := SettleCompletedRuns(ctx, st, DeskChoirSoftwareID, settleTime)
	if err != nil {
		t.Fatalf("SettleCompletedRuns: %v", err)
	}
	if len(rep.Settled) != 7 {
		t.Fatalf("settled = %d, want 7", len(rep.Settled))
	}
	// Scores recorded for substantive non-void non-mechanical runs: 1, 2, 3, 4, 7 = 5.
	if rep.ScoresRecorded != 5 {
		t.Fatalf("scores recorded = %d, want 5", rep.ScoresRecorded)
	}
	// gate:check-store-handles and job:landing-gates both failed twice (runs 1 and 3) -> lessons written!
	if rep.LessonsWritten < 2 {
		t.Fatalf("lessons written = %d, want >= 2 (gate:check-store-handles + job:landing-gates)", rep.LessonsWritten)
	}

	// Idempotent second call writes nothing new.
	rep2, err := SettleCompletedRuns(ctx, st, DeskChoirSoftwareID, settleTime.Add(time.Minute))
	if err != nil {
		t.Fatalf("second SettleCompletedRuns: %v", err)
	}
	if len(rep2.Settled) != 0 || rep2.ScoresRecorded != 0 || rep2.LessonsWritten != 0 {
		t.Fatalf("second SettleCompletedRuns was not idempotent: %+v", rep2)
	}

	snap, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stats := ScoreBaseline(snap, DeskChoirSoftwareID, true)
	if stats.N != 4 {
		t.Fatalf("N = %d, want 4 (counts=%+v)", stats.N, stats.Counts)
	}
	if stats.Counts.ExcludedVoid != 1 || stats.Counts.ExcludedMechanicalMissingTrailer != 1 || stats.Counts.ExcludedLaterLaneRun != 1 {
		t.Fatalf("unexpected exclusion counts: %+v", stats.Counts)
	}
	wantBeat := (0.04 + 0.04 + 0.09 + 0.09) / 4.0
	wantBase := (0.25 + (2.0/3.0)*(2.0/3.0) + 0.25 + 0.36) / 4.0
	if math.Abs(stats.BeatBrier-wantBeat) > 1e-12 {
		t.Fatalf("BeatBrier = %.12f, want %.12f", stats.BeatBrier, wantBeat)
	}
	if math.Abs(stats.LaplaceBaseBrier-wantBase) > 1e-12 {
		t.Fatalf("LaplaceBaseBrier = %.12f, want %.12f", stats.LaplaceBaseBrier, wantBase)
	}

	// Host-written recurring lessons must carry world_untrusted provenance (Seat 2 N1).
	lessons := worldmachine.WorldModelLessons(snap, DeskChoirSoftwareID)
	if len(lessons) < 2 {
		t.Fatalf("expected >= 2 active lessons, got %d", len(lessons))
	}
	for _, al := range lessons {
		hasUntrusted := false
		for _, lbl := range al.Event.Payload.Lesson.ProvenanceLabels {
			if lbl == "world_untrusted" {
				hasUntrusted = true
				break
			}
		}
		if !hasUntrusted {
			t.Fatalf("lesson %s missing world_untrusted provenance label: %v", al.Event.Envelope.ID, al.Event.Payload.Lesson.ProvenanceLabels)
		}
	}

	// PredictRunFailureProb elevates probability on handles with recurring failures & active lessons.
	pHigh, _ := PredictRunFailureProb(snap, DeskChoirSoftwareID, WorkflowRun{ID: 99, HeadBranch: "lane/new"}, []string{"gate:check-store-handles"})
	pBase, _ := PredictRunFailureProb(snap, DeskChoirSoftwareID, WorkflowRun{ID: 100, HeadBranch: "lane/unseen"}, nil)
	if pHigh <= pBase {
		t.Fatalf("expected elevated failure prob for recurring failing gate (%.3f) > unseen baseline (%.3f)", pHigh, pBase)
	}
	if pHigh < 0.05 || pHigh > 0.95 || pBase < 0.05 || pBase > 0.95 {
		t.Fatalf("probabilities out of [0.05, 0.95]: pHigh=%.3f pBase=%.3f", pHigh, pBase)
	}
}

// Seat 1 N2 regression: desk:lane-ci authored lessons inform
// PredictRunFailureProb(DeskChoirSoftwareID), and lessons whose own forecast
// has settled as lapsed (Settled && !EffectiveMet) are skipped.
func TestPredictRunFailureProbDeskLaneCILinkageAndLapsedLessonSkip(t *testing.T) {
	ctx := context.Background()
	st := worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{
		OwnerID:    "owner-n2",
		ComputerID: "comp-n2",
	})
	baseT := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	if err := EnsureEntities(ctx, st, []string{DeskChoirSoftwareID, DeskLaneCIID, "gate:check-desk-names", "ci_fail:901"}, baseT); err != nil {
		t.Fatal(err)
	}
	// Seed a backing event to cite.
	if err := st.Call(ctx, NewRunFailureForecast("fc:901", DeskChoirSoftwareID, 901, "lane/cite", 0.5, baseT, baseT.Add(time.Hour), time.Minute, "seed")); err != nil {
		t.Fatal(err)
	}

	// Author a lesson as desk:lane-ci (as app:lane-ci REPL bundling emits) targeting gate:check-desk-names.
	lessonHorizon := baseT.Add(30 * time.Minute)
	lessonEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "lesson:desk-lane-ci:1",
			AuthorEntityID:   DeskLaneCIID,
			Stroke:           worldmachine.StrokeLesson,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingEvents,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        baseT.Add(time.Minute),
			Horizon:          lessonHorizon,
			GraceBuffer:      time.Minute,
			JoinedEntities:   []string{"gate:check-desk-names"},
			TopicTags:        []string{"lane-ci"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:             "check-desk-names frequently fails on desk manifest edits",
				ScopeDeskID:      DeskLaneCIID,
				TargetEntities:   []string{"gate:check-desk-names"},
				ProvenanceLabels: []string{"world_untrusted"},
			},
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.90,
				Horizon:     lessonHorizon,
				GraceBuffer: time.Minute,
				TargetKind:  "lesson",
			},
		},
	}
	if err := st.Learn(ctx, lessonEv, []string{"fc:901"}); err != nil {
		t.Fatalf("Learn: %v", err)
	}

	snapActive, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pUnseen, _ := PredictRunFailureProb(snapActive, DeskChoirSoftwareID, WorkflowRun{ID: 902, HeadBranch: "lane/other"}, nil)
	pWithLesson, _ := PredictRunFailureProb(snapActive, DeskChoirSoftwareID, WorkflowRun{ID: 903, HeadBranch: "lane/other"}, []string{"gate:check-desk-names"})
	if pWithLesson <= pUnseen {
		t.Fatalf("expected desk:lane-ci lesson to elevate PredictRunFailureProb: withLesson=%.3f <= unseen=%.3f", pWithLesson, pUnseen)
	}

	// Settle the lesson's own forecast past horizon + grace with no corroborating witness -> VerdictLapsed!
	settled, err := st.SettleAtHorizon(ctx, lessonEv.Envelope.ID, lessonHorizon.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("SettleAtHorizon(lesson): %v", err)
	}
	if settled.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("expected VerdictLapsed, got %s", settled.Verdict)
	}

	snapLapsed, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pAfterLapse, _ := PredictRunFailureProb(snapLapsed, DeskChoirSoftwareID, WorkflowRun{ID: 904, HeadBranch: "lane/other"}, []string{"gate:check-desk-names"})
	if math.Abs(pAfterLapse-pUnseen) > 1e-12 {
		t.Fatalf("lapsed lesson was not skipped: pAfterLapse=%.6f, want baseline %.6f", pAfterLapse, pUnseen)
	}
}

func TestLaneCICorpusAggregateSeriesAndLearnCarryWeight(t *testing.T) {
	ctx := context.Background()
	st := worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{
		OwnerID:    "owner-wm7-ci",
		ComputerID: "comp-wm7-ci",
	})
	baseT := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	if _, err := worldmachine.EnsureCorpusEntity(ctx, st, baseT); err != nil {
		t.Fatalf("EnsureCorpusEntity: %v", err)
	}

	// Build 8 real horizon-settled lane-CI superseding chains where initial
	// forecast starts at neutral 0.50 and revises informatively before
	// completion (0.85 for failures, 0.15 for passes).
	for i := 0; i < 8; i++ {
		runID := int64(2000 + i)
		branch := "lane/wm7-run-" + string(rune('a'+i))
		created := baseT.Add(time.Duration(i*3) * time.Hour)
		revised := created.Add(30 * time.Minute)
		completed := created.Add(45 * time.Minute)
		horizon := created.Add(60 * time.Minute)
		grace := time.Minute

		isFail := i%2 == 0
		concl := "success"
		pRev := 0.15
		var jobs []Job
		if isFail {
			concl = "failure"
			pRev = 0.85
			jobs = []Job{{
				ID:         runID * 10,
				Name:       "Landing Gates",
				Conclusion: "failure",
				Steps:      []Step{{Name: "Run gates", Conclusion: "failure"}},
				LogTail:    "FAIL: check-store-handles\n",
			}}
		}

		run := WorkflowRun{
			ID:         runID,
			HeadBranch: branch,
			HeadSHA:    "cafebabe",
			Status:     "queued",
			CreatedAt:  created.Format(time.RFC3339),
		}
		if _, err := RecordQueuedRun(ctx, st, run, nil, created); err != nil {
			t.Fatalf("RecordQueuedRun(%d): %v", runID, err)
		}
		if err := EnsureEntities(ctx, st, []string{DeskChoirSoftwareID, CIFailID(runID)}, created); err != nil {
			t.Fatal(err)
		}
		id1 := ForecastEventID(runID)
		fc1 := NewRunFailureForecast(id1, DeskChoirSoftwareID, runID, branch, 0.50, created, horizon, grace, "initial")
		if err := st.Call(ctx, fc1); err != nil {
			t.Fatalf("Call initial(%d): %v", runID, err)
		}
		id2 := id1 + ":rev1"
		fc2 := NewRunFailureForecast(id2, DeskChoirSoftwareID, runID, branch, pRev, revised, horizon, grace, "revised")
		fc2.Envelope.SupersedesEventID = id1
		if err := st.Call(ctx, fc2); err != nil {
			t.Fatalf("Call revised(%d): %v", runID, err)
		}

		run.Status = "completed"
		run.Conclusion = concl
		run.UpdatedAt = completed.Format(time.RFC3339)
		if _, err := RecordCompletedRun(ctx, st, run, jobs, DeskChoirSoftwareID, completed); err != nil {
			t.Fatalf("RecordCompletedRun(%d): %v", runID, err)
		}
		// Settle each run chronologically after its horizon + grace (matching live wm_ci_due sweeps).
		if _, err := SettleCompletedRuns(ctx, st, DeskChoirSoftwareID, horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("SettleCompletedRuns(%d): %v", runID, err)
		}
	}

	settleTime := baseT.Add(48 * time.Hour)

	snap, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// CorpusAggregateSeries evaluates all 8 settled lane-CI forecast chains cleanly.
	series := worldmachine.CorpusAggregateSeries(snap, settleTime)
	if series.SettledGroups != 8 || series.TotalGroups != 8 {
		t.Fatalf("CorpusAggregateSeries counts = settled:%d total:%d, want 8/8", series.SettledGroups, series.TotalGroups)
	}
	if series.SkillOverBase <= 0 {
		t.Fatalf("expected positive lane-CI CorpusBrier skill over base rate, got %.6f (corpus=%.6f base=%.6f)",
			series.SkillOverBase, series.CorpusBrier, series.BaseRateBrier)
	}
	if series.TotalStake <= 0 {
		t.Fatalf("expected positive TotalStake across lane-CI chains, got %.6f", series.TotalStake)
	}
	// Verify later lane-CI runs carry higher implicit stake at issue time after earlier runs settle accurately.
	if len(series.Groups) == 8 && len(series.Groups[0].Contributors) == 1 && len(series.Groups[7].Contributors) == 1 {
		firstStake := series.Groups[0].Contributors[0].StakeAtIssue
		lastStake := series.Groups[7].Contributors[0].StakeAtIssue
		if !(lastStake > firstStake) {
			t.Fatalf("expected later run StakeAtIssue (%.4f) > first run StakeAtIssue (%.4f) after accurate track record",
				lastStake, firstStake)
		}
	}

	// LearnCarryWeight fits cleanly over real horizon-settled lane-CI superseding chains.
	carry := worldmachine.LearnCarryWeight(snap, settleTime)
	if !carry.Learned || carry.SampleCount != 8 || carry.GroupCount != 8 {
		t.Fatalf("unexpected LearnCarryWeight over lane-CI chains: %+v", carry)
	}
	if carry.CarryWeight >= 0.5 || carry.HeldOutLoss > carry.DefaultLoss {
		t.Fatalf("expected informative lane-CI revisions to learn exercise-leaning weight < 0.5, got %+v", carry)
	}
}
