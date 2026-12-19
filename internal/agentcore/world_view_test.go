package agentcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/appdesk"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func registerFirstPartyWMDesks(t *testing.T) {
	t.Helper()
	for slug, uid := range map[string]uint32{"lane-ci": 62971, "methods": 62972, "oss-reporter": 62973} {
		if _, ok := deskmanifest.Lookup("app:" + slug); ok {
			continue
		}
		fp, ok := appdesk.FirstPartyDesk(slug)
		if !ok {
			t.Fatalf("missing first-party desk %q", slug)
		}
		d, err := deskmanifest.NewAppDesk(deskmanifest.AppDeskSpec{
			Name:           "app:" + slug,
			Verbs:          fp.Manifest.Verbs,
			Taint:          deskmanifest.TaintUntrustedInput,
			UID:            uid,
			WorkerMaxBytes: fp.Manifest.WorkerMaxBytes,
			FirstParty:     true,
		})
		if err != nil {
			t.Fatalf("NewAppDesk(%s): %v", slug, err)
		}
		if err := deskmanifest.RegisterApp(d); err != nil {
			t.Fatalf("RegisterApp(%s): %v", slug, err)
		}
		name := "app:" + slug
		t.Cleanup(func() { _ = deskmanifest.RetireApp(name) })
	}
}

// K9 WM3b failure modes for WorldView and app:lane-ci SourceAPI confinement:
//  1. A desk without first-party world.view (management, research, texture,
//     app:lane-ci, third-party app, unknown) reads WorldView;
//  2. WorldView accepts unknown query fields or leaks raw source body refs;
//  3. WorldView omits calibration, self-vs-external differences, source trust,
//     active lessons, or collision counts;
//  4. WorldView fails to propagate lesson IFC ProvenanceLabels into egressReadLabels;
//  5. WorldView response exceeds worldViewMaxResponseBytes;
//  6. app:lane-ci calls SourceAPI with a non-github_actions provider.
func TestWorldViewBoundedAuthorityAndIFC(t *testing.T) {
	registerFirstPartyWMDesks(t)
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-wv"
	comp := rt.TextureComputerID()
	wm := rt.store.WorldMachine(owner, comp)
	baseT := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// Seed entities, forecast, self + external scores, collision, and IFC-labelled lesson.
	for _, ent := range []worldmachine.Entity{
		{ID: laneci.DeskChoirSoftwareID, Kind: worldmachine.EntityDesk, CreatedAt: baseT},
		{ID: "desk:capture", Kind: worldmachine.EntityDesk, CreatedAt: baseT},
		{ID: "system:host_rule", Kind: worldmachine.EntityDesk, CreatedAt: baseT},
		{ID: "entity:gate:check-store-handles", Kind: worldmachine.EntitySoftwareHandle, CreatedAt: baseT},
		{ID: laneci.CIFailID(501), Kind: worldmachine.EntitySoftwareHandle, CreatedAt: baseT},
	} {
		if err := wm.PutEntity(ctx, ent); err != nil {
			t.Fatalf("PutEntity(%s): %v", ent.ID, err)
		}
	}

	fc := laneci.NewRunFailureForecast("fc:501", laneci.DeskChoirSoftwareID, 501, "lane/wv-test", 0.85, baseT, baseT.Add(time.Hour), time.Minute, "forecast summary")
	if err := wm.Call(ctx, fc); err != nil {
		t.Fatal(err)
	}
	// Record self score + external score so SelfVsExternalDifference is non-empty.
	if err := wm.RecordScore(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "sc:self:501", AuthorEntityID: laneci.DeskChoirSoftwareID,
			Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TensePast,
			BackingKind: worldmachine.BackingEvents, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: baseT.Add(10 * time.Minute), JoinedEntities: []string{laneci.DeskChoirSoftwareID},
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: "fc:501", Direction: worldmachine.ScoreSelf,
			ScorerEntityID: laneci.DeskChoirSoftwareID, SubjectEntityID: laneci.DeskChoirSoftwareID, Value: 0.90,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wm.RecordScore(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "sc:ext:501", AuthorEntityID: "system:host_rule",
			Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TensePast,
			BackingKind: worldmachine.BackingEvents, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: baseT.Add(15 * time.Minute), JoinedEntities: []string{laneci.DeskChoirSoftwareID},
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: "fc:501", Direction: worldmachine.ScoreHostRule,
			ScorerEntityID: "system:host_rule", SubjectEntityID: laneci.DeskChoirSoftwareID, Value: 0.60,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// Seed a source with a secret-like sentinel BodyRef + collision citing fc:501.
	const rawSecretSentinel = "SECRET_RAW_CAPTURE_BODY_REF_DO_NOT_LEAK"
	if err := wm.Arrive(ctx, worldmachine.Source{
		ID: "src:cap1", ArrivedAt: baseT.Add(5 * time.Minute),
		BodyRef: rawSecretSentinel, OriginPublisher: "example.org",
		Mentions: []string{laneci.CIFailID(501)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wm.RecordCollision(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "col:1", AuthorEntityID: "desk:capture",
			Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TensePast,
			BackingKind: worldmachine.BackingEvents, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: baseT.Add(6 * time.Minute), JoinedEntities: []string{laneci.CIFailID(501)},
		},
		Payload: &worldmachine.EventPayload{Collision: &worldmachine.CollisionSpec{
			CaptureSourceID: "src:cap1", TargetEventID: "fc:501",
			Relation: worldmachine.CollisionContradicts, Uncertainty: 0.25,
			Summary: "RAW_COLLISION_TEXT_DO_NOT_LEAK",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// Seed an active world-model lesson carrying IFC ProvenanceLabels.
	if err := wm.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "lesson:1", AuthorEntityID: laneci.DeskChoirSoftwareID,
			Stroke: worldmachine.StrokeLesson, Tense: worldmachine.TenseForecast,
			BackingKind: worldmachine.BackingEvents, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: baseT.Add(20 * time.Minute), Horizon: baseT.Add(48 * time.Hour),
			JoinedEntities: []string{"entity:gate:check-store-handles"},
			TopicTags:      []string{"lane-ci"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:             "check-store-handles fails when direct SQL handles appear outside store/",
				ScopeDeskID:      laneci.DeskChoirSoftwareID,
				TargetEntities:   []string{"entity:gate:check-store-handles"},
				Rule:             "recurring_ci_handle_failure",
				ProvenanceLabels: []string{types.OwnerPrivateLabel("texture"), types.LabelWorldUntrusted},
			},
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.75, Horizon: baseT.Add(48 * time.Hour), TargetKind: "lesson_check",
			},
		},
	}, []string{"fc:501"}); err != nil {
		t.Fatal(err)
	}

	// (1) Unauthorized desks are strictly refused.
	for _, badRole := range []string{agentprofile.Management, agentprofile.Research, agentprofile.Texture, "app:lane-ci", "app:unknown", ""} {
		if _, err := deskCall(t, rt, badRole, owner, yaegikernel.ActionWorldView, yaegikernel.WorldViewPayload{}); err == nil {
			t.Errorf("(1) WorldView admitted unauthorized desk %q", badRole)
		}
	}

	// (2) Unknown JSON field rejected strictly.
	if _, err := rt.deskEgressRead(ctx, "app:methods", deskExec(owner, comp), yaegikernel.ActionWorldView, json.RawMessage(`{"raw_body":true}`)); err == nil {
		t.Fatal("(2) WorldView accepted unknown field raw_body")
	}

	// (3) Authorized app:methods receives bounded structured summary with zero raw body leakage.
	raw, err := rt.deskEgressRead(ctx, "app:methods", deskExec(owner, comp), yaegikernel.ActionWorldView, json.RawMessage(`{"include_trust":true,"max_lessons":10,"max_diffs":10}`))
	if err != nil {
		t.Fatalf("(3) app:methods WorldView failed: %v", err)
	}
	if strings.Contains(string(raw), rawSecretSentinel) || strings.Contains(string(raw), "RAW_COLLISION_TEXT_DO_NOT_LEAK") {
		t.Fatalf("(2) WorldView leaked raw capture/collision body: %s", string(raw))
	}
	if len(raw) > worldViewMaxResponseBytes {
		t.Fatalf("(5) WorldView exceeded response byte cap: %d > %d", len(raw), worldViewMaxResponseBytes)
	}

	var resp worldViewResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal WorldView response: %v", err)
	}
	if resp.Counts.Forecasts != 1 || resp.Counts.Lessons != 1 || resp.Counts.Collisions != 1 {
		t.Fatalf("(3) unexpected snapshot counts: %+v", resp.Counts)
	}
	if resp.Collisions.Total != 1 || resp.Collisions.ByRelation[string(worldmachine.CollisionContradicts)] != 1 {
		t.Fatalf("(3) unexpected collisions summary: %+v", resp.Collisions)
	}
	if len(resp.ScoreDifferences) != 1 || resp.ScoreDifferences[0].ForecastEventID != "fc:501" {
		t.Fatalf("(3) expected 1 score difference for fc:501, got %+v", resp.ScoreDifferences)
	}
	if resp.ScoreDifferences[0].SignedDifference < 0.29 || resp.ScoreDifferences[0].SignedDifference > 0.31 {
		t.Fatalf("(3) expected self-ext diff ~0.30, got %.3f", resp.ScoreDifferences[0].SignedDifference)
	}
	if len(resp.SourceTrust) == 0 {
		t.Fatalf("(3) expected non-empty source_trust")
	}
	if len(resp.Lessons) != 1 || resp.Lessons[0].EventID != "lesson:1" {
		t.Fatalf("(3) expected 1 lesson summary, got %+v", resp.Lessons)
	}

	// (4) IFC provenance label propagation via egressReadLabels.
	labels, reads := egressReadLabels(yaegikernel.ActionWorldView, nil, raw)
	if !reads {
		t.Fatal("(4) egressReadLabels reported ActionWorldView does not read")
	}
	if !labels.Has(types.OwnerPrivateLabel("texture")) || !labels.Has(types.LabelWorldUntrusted) {
		t.Fatalf("(4) expected IFC provenance labels from lesson, got %v", labels.Strings())
	}

	// (6) app:lane-ci SourceAPI confined strictly to github_actions.
	if err := gateAppDeskSourceAPI("app:lane-ci", json.RawMessage(`{"provider":"github_actions","endpoint":"lane_runs"}`)); err != nil {
		t.Fatalf("(6) expected github_actions allowed for app:lane-ci, got %v", err)
	}
	for _, forbidden := range []string{"fred", "newsapi_ai", "youtube", ""} {
		if err := gateAppDeskSourceAPI("app:lane-ci", json.RawMessage(`{"provider":"`+forbidden+`","endpoint":"x"}`)); err == nil {
			t.Errorf("(6) app:lane-ci SourceAPI admitted forbidden provider %q", forbidden)
		}
	}
}

func deskExec(owner, comp string) toolregistry.ExecutionContext {
	return toolregistry.ExecutionContext{
		OwnerID:    owner,
		ComputerID: comp,
		RunID:      "run-wv-test",
	}
}

// Seat 2 N1 regression: WorldView taints the calling run with world_untrusted
// whenever laneci lessons (or any lesson, even with empty ProvenanceLabels) are
// returned.
func TestWorldViewTaintsCallerRunWithLaneciLessonsAndUnlabelledFloor(t *testing.T) {
	registerFirstPartyWMDesks(t)
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-wv-n1"
	comp := rt.TextureComputerID()
	wm := rt.store.WorldMachine(owner, comp)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// Produce real host-written recurring laneci lessons via SettleCompletedRuns.
	if err := laneci.EnsureEntities(ctx, wm, []string{laneci.DeskChoirSoftwareID, laneci.HostRuleScorerID, laneci.CIFailID(801), laneci.CIFailID(802)}, t0); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{801, 802} {
		fc := laneci.NewRunFailureForecast(laneci.ForecastEventID(id), laneci.DeskChoirSoftwareID, id, "lane/taint", 0.6, t0, t0.Add(20*time.Minute), time.Minute, "fc")
		if err := wm.Call(ctx, fc); err != nil {
			t.Fatal(err)
		}
		run := laneci.WorkflowRun{
			ID: id, HeadBranch: "lane/taint", HeadSHA: "abc",
			Status: "completed", Conclusion: "failure",
			CreatedAt: t0.Format(time.RFC3339), UpdatedAt: t0.Add(5 * time.Minute).Format(time.RFC3339),
		}
		jobs := []laneci.Job{{
			ID: id + 1000, RunID: id, Name: "Landing Gates", Conclusion: "failure",
			Steps:   []laneci.Step{{Name: "Run gates", Conclusion: "failure"}},
			LogTail: "FAIL: check-store-handles\n",
		}}
		if _, err := laneci.RecordCompletedRun(ctx, wm, run, jobs, laneci.DeskChoirSoftwareID, t0.Add(5*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := laneci.SettleCompletedRuns(ctx, wm, laneci.DeskChoirSoftwareID, t0.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("SettleCompletedRuns: %v", err)
	}
	if rep.LessonsWritten == 0 {
		t.Fatalf("expected laneci recurring lessons to be written")
	}

	exec := toolregistry.ExecutionContext{
		OwnerID:    owner,
		ComputerID: comp,
		RunID:      "run-methods-taint-n1",
	}
	raw, err := rt.deskEgress(ctx, "app:methods", exec, yaegikernel.ActionWorldView, json.RawMessage(`{"max_lessons":10}`))
	if err != nil {
		t.Fatalf("deskEgress(WorldView): %v", err)
	}
	var resp worldViewResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Lessons) == 0 {
		t.Fatalf("expected laneci lessons in WorldView response")
	}
	if !rt.runLabelSet(exec.RunID).Has(types.LabelWorldUntrusted) {
		t.Fatalf("expected caller run %q to be tainted with world_untrusted, got %v", exec.RunID, rt.runLabelSet(exec.RunID).Strings())
	}

	// Even if a JSON response carries lessons with empty labels array,
	// worldViewReadLabels must floor with world_untrusted.
	floored := worldViewReadLabels(json.RawMessage(`{"lessons":[{"event_id":"l1","text":"unlabelled"}]}`))
	if !floored.Has(types.LabelWorldUntrusted) {
		t.Fatalf("worldViewReadLabels did not floor unlabelled lesson response with world_untrusted: %v", floored.Strings())
	}
}

// Seat 1 N3 regression: WorldView collects lessons from all desks before
// capping resp.Desks to maxEntities so lessons on desks past maxEntities are
// never silently dropped.
func TestWorldViewCollectsLessonsBeyondMaxEntities(t *testing.T) {
	registerFirstPartyWMDesks(t)
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-wv-n3"
	comp := rt.TextureComputerID()
	wm := rt.store.WorldMachine(owner, comp)
	t0 := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)

	for _, id := range []string{"desk:alpha", "desk:beta", "desk:zeta"} {
		if err := wm.PutEntity(ctx, worldmachine.Entity{ID: id, Kind: worldmachine.EntityDesk, CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:zeta", AuthorEntityID: "desk:zeta",
			Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
			BackingKind: worldmachine.BackingClaim, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: t0, Horizon: t0.Add(time.Hour), JoinedEntities: []string{"desk:zeta"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: t0.Add(time.Hour)}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wm.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "lesson:zeta:1", AuthorEntityID: "desk:zeta",
			Stroke: worldmachine.StrokeLesson, Tense: worldmachine.TenseForecast,
			BackingKind: worldmachine.BackingEvents, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: t0.Add(time.Minute), Horizon: t0.Add(24 * time.Hour),
			JoinedEntities: []string{"desk:zeta"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:        "lesson on desk past max_entities cap",
				ScopeDeskID: "desk:zeta",
			},
			Claim: &worldmachine.ClaimSpec{Probability: 0.7, Horizon: t0.Add(24 * time.Hour)},
		},
	}, []string{"fc:zeta"}); err != nil {
		t.Fatal(err)
	}

	raw, err := rt.deskEgressRead(ctx, "app:methods", deskExec(owner, comp), yaegikernel.ActionWorldView, json.RawMessage(`{"max_entities":1,"max_lessons":10}`))
	if err != nil {
		t.Fatalf("WorldView: %v", err)
	}
	var resp worldViewResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Desks) != 1 || resp.Desks[0].DeskEntityID != "desk:alpha" || !resp.Truncated {
		t.Fatalf("expected 1 desk (desk:alpha) with truncated=true, got desks=%+v truncated=%v", resp.Desks, resp.Truncated)
	}
	if len(resp.Lessons) != 1 || resp.Lessons[0].EventID != "lesson:zeta:1" {
		t.Fatalf("lesson on desk:zeta past max_entities was dropped: got %+v", resp.Lessons)
	}
}

// Seat 2 N3 regression: gateAppDeskSourceAPI fails closed for unknown desks and
// any desk lacking the source.api grant, while allowing research (system desk
// with source.api) and confining app:lane-ci strictly to github_actions.
func TestGateAppDeskSourceAPIFailsClosed(t *testing.T) {
	registerFirstPartyWMDesks(t)

	for _, denied := range []string{"", "unknown", "app:unknown", agentprofile.Management, agentprofile.Texture, agentprofile.Engineering, "app:methods"} {
		if err := gateAppDeskSourceAPI(denied, json.RawMessage(`{"provider":"github_actions","endpoint":"lane_runs"}`)); err == nil {
			t.Errorf("gateAppDeskSourceAPI admitted unauthorized desk %q", denied)
		}
	}
	// System desk holding source.api (research) stays allowed across providers.
	for _, prov := range []string{"github_actions", "fred"} {
		if err := gateAppDeskSourceAPI(agentprofile.Research, json.RawMessage(`{"provider":"`+prov+`","endpoint":"x"}`)); err != nil {
			t.Errorf("gateAppDeskSourceAPI refused research for %q: %v", prov, err)
		}
	}
	// First-party app:lane-ci allowed ONLY for github_actions.
	if err := gateAppDeskSourceAPI("app:lane-ci", json.RawMessage(`{"provider":"github_actions","endpoint":"lane_runs"}`)); err != nil {
		t.Errorf("gateAppDeskSourceAPI refused app:lane-ci github_actions: %v", err)
	}
	if err := gateAppDeskSourceAPI("app:lane-ci", json.RawMessage(`{"provider":"fred","endpoint":"series"}`)); err == nil {
		t.Errorf("gateAppDeskSourceAPI admitted app:lane-ci non-github_actions provider")
	}
}
