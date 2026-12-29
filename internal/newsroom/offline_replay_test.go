package newsroom

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func mustScenario(t *testing.T) Scenario {
	t.Helper()
	sc, err := LoadScenarioFile(filepath.Join("testdata", "sports_geography.json"))
	if err != nil {
		t.Fatalf("LoadScenarioFile: %v", err)
	}
	return sc
}

func mustReceipt(t *testing.T) Receipt {
	t.Helper()
	r, err := RunOffline(context.Background(), mustScenario(t), RunOptions{
		ProjectionPath: filepath.Join(t.TempDir(), "editorial.db"),
	})
	if err != nil {
		t.Fatalf("RunOffline: %v", err)
	}
	return r
}

func findPublication(t *testing.T, r Receipt, beatSlug, titleContains string) PublicationRecord {
	t.Helper()
	for _, p := range r.Publications {
		if p.BeatSlug == beatSlug && strings.Contains(strings.ToLower(p.Title), strings.ToLower(titleContains)) {
			return p
		}
	}
	var found []string
	for _, p := range r.Publications {
		found = append(found, p.BeatSlug+"|"+p.Title)
	}
	t.Fatalf("publication beat=%s title~%q not found; have %v", beatSlug, titleContains, found)
	return PublicationRecord{}
}

func findPrediction(t *testing.T, r Receipt, kind, incidentID string) PredictionRecord {
	t.Helper()
	for _, p := range r.Predictions {
		if p.Kind == kind && (incidentID == "" || p.IncidentID == incidentID) {
			return p
		}
	}
	t.Fatalf("prediction kind=%s incident=%s not found in %d predictions", kind, incidentID, len(r.Predictions))
	return PredictionRecord{}
}

func findResearch(t *testing.T, r Receipt, key string) ResearchRun {
	t.Helper()
	for _, run := range r.ResearchRuns {
		if run.QuestionKey == key {
			return run
		}
	}
	t.Fatalf("research run %q not found in %d runs", key, len(r.ResearchRuns))
	return ResearchRun{}
}

func findIncident(t *testing.T, r Receipt, beatSlug, titleContains string) IncidentTrajectory {
	t.Helper()
	for _, tr := range r.Trajectories {
		if tr.BeatSlug != beatSlug {
			continue
		}
		for _, inc := range tr.Incidents {
			if strings.Contains(strings.ToLower(inc.Title), strings.ToLower(titleContains)) {
				return inc
			}
		}
	}
	t.Fatalf("incident beat=%s title~%q not found", beatSlug, titleContains)
	return IncidentTrajectory{}
}

func wakesInBatch(r Receipt, batchID string) []WakeRecord {
	var out []WakeRecord
	for _, w := range r.Wakes {
		if w.BatchID == batchID {
			out = append(out, w)
		}
	}
	return out
}

func TestSportsGeographyAndSeparateEventControls(t *testing.T) {
	r := mustReceipt(t)
	if len(r.Trajectories) != 2 {
		t.Fatalf("trajectories = %d, want 2 beats", len(r.Trajectories))
	}
	sportsDesk := worldmachine.NewsroomBeatEntityID("sports")
	geoDesk := worldmachine.NewsroomBeatEntityID("geography")
	foundSports, foundGeo := false, false
	for _, tr := range r.Trajectories {
		switch tr.DeskID {
		case sportsDesk:
			foundSports = true
			if tr.BeatSlug != "sports" || len(tr.Incidents) != 2 {
				t.Fatalf("sports trajectory = slug %q incidents %d, want 2", tr.BeatSlug, len(tr.Incidents))
			}
		case geoDesk:
			foundGeo = true
			if tr.BeatSlug != "geography" || len(tr.Incidents) != 2 {
				t.Fatalf("geography trajectory = slug %q incidents %d, want 2", tr.BeatSlug, len(tr.Incidents))
			}
		}
	}
	if !foundSports || !foundGeo {
		t.Fatalf("missing beat trajectories: sports=%v geography=%v", foundSports, foundGeo)
	}

	final := findIncident(t, r, "sports", "Lakers beat Celtics")
	guide := findIncident(t, r, "sports", "How to watch")
	arena := findIncident(t, r, "geography", "Storm warning closes")
	sf := findIncident(t, r, "geography", "Storm warning issued")
	ids := map[string]bool{final.IncidentID: true, guide.IncidentID: true, arena.IncidentID: true, sf.IncidentID: true}
	if len(ids) != 4 {
		t.Fatalf("separate event controls collapsed: %#v", ids)
	}

	// Shared venue/city and shared generic storm/weather entities must not merge
	// distinct events; the shared entity is present in both incident sets.
	if !containsString(final.Entities, "entity:venue:crypto-arena") || !containsString(arena.Entities, "entity:venue:crypto-arena") {
		t.Fatalf("expected shared venue entity in both incidents: final=%v arena=%v", final.Entities, arena.Entities)
	}
	if !containsString(arena.Entities, "entity:storm") || !containsString(sf.Entities, "entity:storm") {
		t.Fatalf("expected shared storm entity in both geography incidents: arena=%v sf=%v", arena.Entities, sf.Entities)
	}
	if !containsString(guide.Entities, "entity:team:lakers") || !containsString(final.Entities, "entity:team:lakers") {
		t.Fatalf("expected shared team entity in both sports incidents: guide=%v final=%v", guide.Entities, final.Entities)
	}

	// Routing, not title wording, chose the beat.
	byDelivery := map[string]DeliveryOutcome{}
	for _, d := range r.DeliveryOutcomes {
		byDelivery[d.DeliveryID] = d
	}
	if got := byDelivery["d-sports-1"]; got.BeatID != sportsDesk || !got.Material {
		t.Fatalf("d-sports-1 outcome = %+v, want material sports beat", got)
	}
	if got := byDelivery["d-geo-1"]; got.BeatID != geoDesk || !got.Material {
		t.Fatalf("d-geo-1 outcome = %+v, want material geography beat", got)
	}
	if got := byDelivery["d-geo-sf-1"]; got.BeatID != geoDesk || !got.Material {
		t.Fatalf("d-geo-sf-1 outcome = %+v, want material geography beat", got)
	}
	if got := byDelivery["d-watch-1"]; got.BeatID != sportsDesk || !got.Material {
		t.Fatalf("d-watch-1 outcome = %+v, want material sports beat", got)
	}

	// Four distinct publication accounts, two per beat.
	if len(r.Publications) != 4 {
		t.Fatalf("publications = %d, want 4", len(r.Publications))
	}
	finalPub := findPublication(t, r, "sports", "Lakers beat Celtics")
	guidePub := findPublication(t, r, "sports", "How to watch")
	arenaPub := findPublication(t, r, "geography", "Storm warning closes")
	sfPub := findPublication(t, r, "geography", "Storm warning issued")
	pubs := map[string]bool{finalPub.PublicationID: true, guidePub.PublicationID: true, arenaPub.PublicationID: true, sfPub.PublicationID: true}
	if len(pubs) != 4 {
		t.Fatalf("publication identities collapsed: %#v", pubs)
	}
	if finalPub.RoutePath == guidePub.RoutePath || arenaPub.RoutePath == sfPub.RoutePath {
		t.Fatalf("separate accounts share a route: final=%q guide=%q arena=%q sf=%q",
			finalPub.RoutePath, guidePub.RoutePath, arenaPub.RoutePath, sfPub.RoutePath)
	}
	if finalPub.SiblingOf != guidePub.PublicationID || !strings.Contains(finalPub.Reason, "distinct angle") {
		t.Fatalf("final sibling relation = %+v, want sibling of watch guide with distinct-angle reason", finalPub)
	}
	if sfPub.SiblingOf != arenaPub.PublicationID || !strings.Contains(sfPub.Reason, "separate event") {
		t.Fatalf("SF storm sibling relation = %+v, want sibling of arena closure with separate-event reason", sfPub)
	}
}

func TestPredictionSubscriptionsBatchedWakesAndCoalescedResearch(t *testing.T) {
	r := mustReceipt(t)
	final := findIncident(t, r, "sports", "Lakers beat Celtics")
	arena := findIncident(t, r, "geography", "Storm warning closes")

	sportsPred := findPrediction(t, r, "corroboration", final.IncidentID)
	if sportsPred.Status != "settled_met" || sportsPred.Verdict != "met" {
		t.Fatalf("sports corroboration prediction = %+v, want settled met", sportsPred)
	}
	if len(sportsPred.Matches) == 0 || !hasMatchCapture(sportsPred.Matches, "cap-sports-2") {
		t.Fatalf("sports corroboration match missing cap-sports-2: %+v", sportsPred.Matches)
	}
	geoPred := findPrediction(t, r, "corroboration", arena.IncidentID)
	if geoPred.Status != "settled_lapsed" || geoPred.Verdict != "lapsed" {
		t.Fatalf("geography corroboration prediction = %+v, want settled lapsed negative outcome", geoPred)
	}
	if !geoPred.SettledAt.Equal(time.Date(2026, 12, 27, 12, 26, 0, 0, time.UTC)) {
		t.Fatalf("geography prediction settled at %v, want 12:26 UTC", geoPred.SettledAt)
	}

	// One batch with three deliveries wakes each affected beat once.
	wakes := wakesInBatch(r, "b02-three-deliveries")
	if len(wakes) != 2 {
		t.Fatalf("b02 wakes = %d (%+v), want 2 (sports batched two captures, geography one)", len(wakes), wakes)
	}
	sportsWake, geoWake := false, false
	for _, w := range wakes {
		switch w.DeskID {
		case worldmachine.NewsroomBeatEntityID("sports"):
			sportsWake = true
			if len(w.Evidence) != 2 {
				t.Fatalf("sports batched wake evidence = %v, want two captures", w.Evidence)
			}
		case worldmachine.NewsroomBeatEntityID("geography"):
			geoWake = true
		}
	}
	if !sportsWake || !geoWake {
		t.Fatalf("b02 wakes missing a beat: %+v", wakes)
	}
	for _, batch := range []string{"b04-duplicate-sports", "b05-clock-tick", "b12-duplicate-correction-and-repost", "b16-noop"} {
		if got := wakesInBatch(r, batch); len(got) != 0 {
			t.Fatalf("batch %s produced %d wakes, want 0: %+v", batch, len(got), got)
		}
	}

	// Equivalent question from both desks coalesces into one run and one
	// attributed result; later asking the same question reuses the answer.
	run := findResearch(t, r, "arena-closure-cause")
	if run.Status != "completed" || len(run.RequestedBy) != 2 {
		t.Fatalf("coalesced research = status %q requested_by %v", run.Status, run.RequestedBy)
	}
	if !containsString(run.RequestedBy, worldmachine.NewsroomBeatEntityID("sports")) ||
		!containsString(run.RequestedBy, worldmachine.NewsroomBeatEntityID("geography")) {
		t.Fatalf("research requested_by = %v, want sports and geography", run.RequestedBy)
	}
	if len(run.Attributions) != 3 {
		t.Fatalf("research attributions = %d (%+v), want 3 requests across 2 desks", len(run.Attributions), run.Attributions)
	}
	if len(run.Casts) != 3 || len(run.Reports) != 3 {
		t.Fatalf("research commitment records casts=%d reports=%d, want 3 each including reuse", len(run.Casts), len(run.Reports))
	}
	for _, c := range run.Casts {
		if c.Kind != "precommit" && c.Precommit == nil {
			t.Fatalf("research cast record is not a precommitment record: %+v", c)
		}
	}
	if len(run.Reuses) < 1 {
		t.Fatalf("expected at least one recorded research reuse, got %+v", run.Reuses)
	}
	if len(run.Requests) < 2 {
		t.Fatalf("research requests = %d, want coalesced original plus later reuse request", len(run.Requests))
	}
	for _, req := range run.Requests {
		if strings.TrimSpace(req.Justification) == "" || strings.TrimSpace(req.Reason) == "" {
			t.Fatalf("research request missing cost/worth justification: %+v", req)
		}
	}
	ext := findResearch(t, r, "closure-extension")
	if ext.Status != "completed" || len(ext.Requests) != 1 {
		t.Fatalf("new investigation run = %+v, want one new justified run", ext)
	}
	if len(r.ResearchRuns) != 2 {
		t.Fatalf("research runs = %d, want 2 unique runs", len(r.ResearchRuns))
	}

	// Calibration is derived from settled forecast outcomes per desk.
	for _, tr := range r.Trajectories {
		if tr.Calibration.SettledCount == 0 {
			t.Fatalf("desk %s has no settled calibration: %+v", tr.DeskID, tr.Calibration)
		}
	}
	geo := trajectoryFor(t, r, worldmachine.NewsroomBeatEntityID("geography"))
	if geo.Calibration.MetCount >= geo.Calibration.SettledCount {
		t.Fatalf("geography calibration = %+v, want a lapsed negative outcome", geo.Calibration)
	}
}

func TestRevisionSiblingCitationLineageAndCorrection(t *testing.T) {
	r := mustReceipt(t)
	finalPub := findPublication(t, r, "sports", "Lakers beat Celtics")
	guidePub := findPublication(t, r, "sports", "How to watch")
	arenaPub := findPublication(t, r, "geography", "Storm warning closes")
	sfPub := findPublication(t, r, "geography", "Storm warning issued")

	if len(finalPub.Revisions) != 2 || len(arenaPub.Revisions) != 2 {
		t.Fatalf("final revisions=%d arena revisions=%d, want 3 each including reuse", len(finalPub.Revisions), len(arenaPub.Revisions))
	}
	if len(guidePub.Revisions) != 1 || len(sfPub.Revisions) != 1 {
		t.Fatalf("sibling revisions guide=%d sf=%d, want 1 each", len(guidePub.Revisions), len(sfPub.Revisions))
	}
	v1, v2 := finalPub.Revisions[0], finalPub.Revisions[1]
	if v2.SupersedesRevisionID != v1.RevisionID {
		t.Fatalf("final v2 supersedes %q, want %q", v2.SupersedesRevisionID, v1.RevisionID)
	}
	if v2.RevisionNumber != 2 || !strings.Contains(v2.Title, "112-110") {
		t.Fatalf("final v2 = %+v, want correction revision 2 with 112-110", v2)
	}
	if !containsString(v2.Citations, "cap-sports-3") || !containsString(v2.Citations, "cap-sports-2") || containsString(v2.Citations, "cap-sports-1") {
		t.Fatalf("final v2 citations = %v, want correction+other outlet and not the corrected capture", v2.Citations)
	}
	if !containsString(v2.CitationAdditions, "cap-sports-3") {
		t.Fatalf("final v2 citation additions = %v, want cap-sports-3", v2.CitationAdditions)
	}
	removed := false
	for _, rem := range v2.CitationRemovals {
		if rem.CaptureID == "cap-sports-1" && strings.TrimSpace(rem.Reason) != "" {
			removed = true
		}
	}
	if !removed {
		t.Fatalf("final v2 citation removals = %+v, want cap-sports-1 with a reason", v2.CitationRemovals)
	}
	if len(v1.Citations) != 2 || !containsString(v1.Citations, "cap-sports-1") || !containsString(v1.Citations, "cap-sports-2") {
		t.Fatalf("final v1 citations = %v, want two independent outlets", v1.Citations)
	}
	if len(v2.WorldMachineCitationEventIDs) == 0 || !v2.WorldMachineCiteSupports || v2.WorldMachineCiteRemovalsRecorded {
		t.Fatalf("final v2 world-machine citation lineage = %+v", v2)
	}
	if len(v1.PredictionCitationIDs) == 0 {
		t.Fatalf("final v1 missing prediction citation lineage: %+v", v1)
	}
	if len(v1.TranscludedRevisionIDs) == 0 {
		t.Fatalf("final v1 missing transclusion lineage to sibling story: %+v", v1)
	}
	if !containsString(v1.TranscludedRevisionIDs, guidePub.Revisions[0].RevisionID) {
		t.Fatalf("final v1 transclusions = %v, want sibling watch guide revision %s", v1.TranscludedRevisionIDs, guidePub.Revisions[0].RevisionID)
	}

	arenaV1, arenaV2 := arenaPub.Revisions[0], arenaPub.Revisions[1]
	if arenaV2.SupersedesRevisionID != arenaV1.RevisionID {
		t.Fatalf("arena v2 supersedes %q, want %q", arenaV2.SupersedesRevisionID, arenaV1.RevisionID)
	}
	if !containsString(arenaV2.Citations, "cap-geo-3") || len(arenaV2.CitationAdditions) == 0 {
		t.Fatalf("arena delayed revision citations = %v additions=%v, want cap-geo-3 added", arenaV2.Citations, arenaV2.CitationAdditions)
	}
	if arenaPub.SiblingOf != "" {
		t.Fatalf("arena publication should not be sibling of another: %+v", arenaPub)
	}

	// Revision lineage is present in the published witness history too.
	last := r.Editions[len(r.Editions)-1]
	var arenaWitness, finalWitness *editorial.WitnessStory
	for i := range last.Witness.Stories {
		ws := &last.Witness.Stories[i]
		if ws.PublicationID == arenaPub.PublicationID {
			arenaWitness = ws
		}
		if ws.PublicationID == finalPub.PublicationID {
			finalWitness = ws
		}
	}
	if arenaWitness == nil || finalWitness == nil {
		t.Fatalf("last edition missing arena/final stories: %+v", last.Witness.Stories)
	}
	if arenaWitness.LatestRevision != 2 || arenaWitness.VersionCount != 2 {
		t.Fatalf("arena witness = rev %d versions %d, want rev 2 versions 2", arenaWitness.LatestRevision, arenaWitness.VersionCount)
	}
	if !containsRef(arenaWitness.Historical, "revision:"+arenaV1.RevisionID+":superseded_by:"+arenaV2.RevisionID) {
		t.Fatalf("arena witness historical refs = %+v, want revision supersession lineage", arenaWitness.Historical)
	}
	if finalWitness.LatestRevision != 2 || finalWitness.SourceCount == nil || *finalWitness.SourceCount != 2 {
		t.Fatalf("final witness revision/source count = rev %d count %v, want rev 2 and 2 cited sources", finalWitness.LatestRevision, finalWitness.SourceCount)
	}
	if len(finalWitness.Forecasts) == 0 {
		t.Fatalf("final witness has no prominence forecasts: %+v", finalWitness)
	}
}

func TestDelayedDuplicateEvidenceAndNoOp(t *testing.T) {
	r := mustReceipt(t)
	arenaPub := findPublication(t, r, "geography", "Storm warning closes")
	v2 := arenaPub.Revisions[1]
	if !v2.PublishedAt.Equal(time.Date(2026, 12, 27, 13, 10, 0, 0, time.UTC)) {
		t.Fatalf("delayed revision published at %v, want 13:10 UTC", v2.PublishedAt)
	}
	geoPred := findPrediction(t, r, "corroboration", findIncident(t, r, "geography", "Storm warning closes").IncidentID)
	if geoPred.Status != "settled_lapsed" || geoPred.SettledAt == nil {
		t.Fatalf("delayed evidence changed a settled prediction: %+v", geoPred)
	}
	if geoPred.SettledAt.After(time.Date(2026, 12, 27, 12, 35, 0, 0, time.UTC)) {
		t.Fatalf("geography prediction settled at %v, want settled before later evidence", geoPred.SettledAt)
	}
	// A prediction must not match evidence delivered after its horizon.
	for _, m := range geoPred.Matches {
		if m.CaptureID == "cap-geo-2" || m.CaptureID == "cap-geo-3" {
			t.Fatalf("late evidence matched lapsed prediction: %+v", m)
		}
	}

	byDelivery := map[string]DeliveryOutcome{}
	for _, d := range r.DeliveryOutcomes {
		byDelivery[d.DeliveryID] = d
	}
	delayed := byDelivery["d-geo-3"]
	if !delayed.Material || delayed.DelaySeconds <= 0 || delayed.CaptureID != "cap-geo-3" {
		t.Fatalf("delayed delivery outcome = %+v, want material with positive delay", delayed)
	}
	for _, id := range []string{"d-sports-2-dup", "d-sports-3-dup", "d-geo-3-dup"} {
		got := byDelivery[id]
		if got.Material || got.Status != "duplicate_capture" {
			t.Fatalf("duplicate %s outcome = %+v, want duplicate_capture non-material", id, got)
		}
	}
	if got := byDelivery["d-watch-2-repost"]; got.Material || got.Status != "duplicate_source" {
		t.Fatalf("repost outcome = %+v, want duplicate_source non-material", got)
	}

	// No-op batch b16 leaves wakes, revisions, research, editions and the
	// projection head unchanged (checked at the batch boundary, not only in
	// the final receipt).
	eng, err := Open(context.Background(), mustScenario(t), RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "noop.db")})
	if err != nil {
		t.Fatalf("Open no-op engine: %v", err)
	}
	defer eng.Close()
	for i := range eng.sc.Batches {
		b := eng.sc.Batches[i]
		headBefore := eng.projCursor.HeadSequence
		wakesBefore := len(eng.wakes)
		noopsBefore := len(eng.noops)
		revisionsBefore := countEngineRevisions(eng)
		if err := eng.ProcessBatch(context.Background(), i); err != nil {
			t.Fatalf("ProcessBatch %s: %v", b.ID, err)
		}
		if b.ID != "b16-noop" {
			continue
		}
		if eng.projCursor.HeadSequence != headBefore {
			t.Fatalf("b16 advanced projection head %d -> %d", headBefore, eng.projCursor.HeadSequence)
		}
		if len(eng.wakes) != wakesBefore {
			t.Fatalf("b16 woke a desk: %+v", eng.wakes[wakesBefore:])
		}
		if countEngineRevisions(eng) != revisionsBefore {
			t.Fatalf("b16 changed revisions")
		}
		if len(eng.researchOrder) != 2 || len(eng.editions) != 4 {
			t.Fatalf("b16 changed research or editions: runs=%d editions=%d", len(eng.researchOrder), len(eng.editions))
		}
		newNoops := eng.noops[noopsBefore:]
		if len(newNoops) == 0 {
			t.Fatalf("b16 recorded no no-op reason")
		}
	}
	// Direct check from the deterministic receipt: no wakes in b16 and no
	// extra edition or duplicate outcomes.
	if len(wakesInBatch(r, "b16-noop")) != 0 {
		t.Fatalf("b16 wakes = %+v, want none", wakesInBatch(r, "b16-noop"))
	}
	if len(r.Editions) != 4 {
		t.Fatalf("editions = %d, want 4 (no-op batch must not create an edition)", len(r.Editions))
	}
	if r.Head.ProjectionHead == 0 {
		t.Fatalf("projection head = %d, want positive", r.Head.ProjectionHead)
	}
	noopKinds := map[string]int{}
	for _, o := range r.NoOps {
		noopKinds[o.Kind]++
	}
	for _, want := range []string{"duplicate_capture", "duplicate_source", "clock_tick", "unchanged_nomination"} {
		if noopKinds[want] == 0 {
			t.Fatalf("missing no-op kind %q in %+v", want, noopKinds)
		}
	}
}

func TestReplayUsesProductionWorldMachineAndEditorialPrimitives(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	eng, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "primitives.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer eng.Close()
	for i := range sc.Batches {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	snap, err := eng.wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("wm snapshot: %v", err)
	}
	cites := map[string]int{}
	for _, c := range snap.Citations {
		cites[c.Kind]++
	}
	for _, kind := range []string{worldmachine.CiteSupports, worldmachine.CitePrediction, worldmachine.CiteContext} {
		if cites[kind] == 0 {
			t.Fatalf("world-machine snapshot missing %s citations: %+v", kind, cites)
		}
	}
	lessons, forecasts, settlements := 0, 0, 0
	for _, ev := range snap.Events {
		if ev.Envelope.Stroke == worldmachine.StrokeLesson {
			lessons++
		}
		if ev.Envelope.Stroke == worldmachine.StrokeForecast {
			forecasts++
		}
	}
	for range snap.Settlements {
		settlements++
	}
	if lessons < 4 || forecasts < 4 || settlements < 4 {
		t.Fatalf("world-machine snapshot counts lessons=%d forecasts=%d settlements=%d", lessons, forecasts, settlements)
	}
	events := eng.ProjectionEvents()
	if len(events) == 0 {
		t.Fatalf("no production projection events emitted")
	}
	for _, ev := range events {
		if ev.Batch.Version != 1 && ev.Batch.Version != 2 && ev.Batch.Version != 3 {
			t.Fatalf("unexpected projection batch version %d", ev.Batch.Version)
		}
		if len(ev.Batch.Ops) == 0 {
			t.Fatalf("empty projection batch %s", ev.EventID)
		}
	}
}

func countEngineRevisions(eng *Engine) int {
	n := 0
	for _, pub := range eng.publications {
		n += len(pub.Revisions)
	}
	return n
}

func TestFrontEditorNominationsChallengesAndReproducibleEditions(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	projPath := filepath.Join(t.TempDir(), "editorial.db")
	eng, err := Open(ctx, sc, RunOptions{ProjectionPath: projPath})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i := range sc.Batches {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("ProcessBatch %d (%s): %v", i, sc.Batches[i].ID, err)
		}
	}
	r := eng.BuildReceipt()
	if r.Front.DeskID != worldmachine.NewsroomFrontEntityID {
		t.Fatalf("front desk id = %q, want %q", r.Front.DeskID, worldmachine.NewsroomFrontEntityID)
	}
	for _, tr := range r.Trajectories {
		if tr.DeskID == r.Front.DeskID {
			t.Fatalf("front editor trajectory is not distinct from beat trajectory %q", tr.DeskID)
		}
	}
	fromSports, fromGeo := false, false
	for _, n := range r.Front.Nominations {
		switch n.FromDeskID {
		case worldmachine.NewsroomBeatEntityID("sports"):
			fromSports = true
		case worldmachine.NewsroomBeatEntityID("geography"):
			fromGeo = true
		}
		if n.IncidentID == "" || n.NominationID == "" {
			t.Fatalf("nomination missing incident/nomination identity: %+v", n)
		}
	}
	if !fromSports || !fromGeo {
		t.Fatalf("cross-beat nominations missing: sports=%v geography=%v", fromSports, fromGeo)
	}
	if r.Front.NoOpNominations == 0 {
		t.Fatalf("expected duplicate/unchanged nomination to be recorded as a no-op")
	}
	if len(r.Front.Reconciliations) == 0 || len(r.Front.Challenges) == 0 || len(r.Front.Commissions) == 0 {
		t.Fatalf("front trajectory missing reconciliation/challenge/commission: %+v", r.Front)
	}
	challengeToGeo := false
	for _, c := range r.Front.Challenges {
		if c.ToDeskID == worldmachine.NewsroomBeatEntityID("geography") && strings.TrimSpace(c.Reason) != "" {
			challengeToGeo = true
		}
	}
	if !challengeToGeo {
		t.Fatalf("front challenges = %+v, want a geography challenge", r.Front.Challenges)
	}
	overlapReconciled := false
	for _, rec := range r.Front.Reconciliations {
		if rec.Action == "overlap_separate" && strings.TrimSpace(rec.Reason) != "" {
			overlapReconciled = true
		}
	}
	if !overlapReconciled {
		t.Fatalf("front did not reconcile overlapping nominations once with a reason: %+v", r.Front.Reconciliations)
	}

	if len(r.Editions) != 4 {
		t.Fatalf("editions = %d, want 4", len(r.Editions))
	}
	finalPub := findPublication(t, r, "sports", "Lakers beat Celtics")
	arenaPub := findPublication(t, r, "geography", "Storm warning closes")

	e1, e2, e3, e4 := r.Editions[0], r.Editions[1], r.Editions[2], r.Editions[3]
	if e1.LeadPublicationID != finalPub.PublicationID {
		t.Fatalf("edition 1 lead = %q, want final %q", e1.LeadPublicationID, finalPub.PublicationID)
	}
	if e2.LeadPublicationID != arenaPub.PublicationID {
		t.Fatalf("edition 2 lead = %q, want arena closure %q", e2.LeadPublicationID, arenaPub.PublicationID)
	}
	if e3.LeadPublicationID != finalPub.PublicationID {
		t.Fatalf("edition 3 lead = %q, want corrected final %q", e3.LeadPublicationID, finalPub.PublicationID)
	}
	if e4.LeadPublicationID != arenaPub.PublicationID {
		t.Fatalf("edition 4 lead = %q, want delayed arena revision %q", e4.LeadPublicationID, arenaPub.PublicationID)
	}
	if len(e1.Witness.Stories) != 2 {
		t.Fatalf("edition 1 stories = %d, want 2", len(e1.Witness.Stories))
	}
	if len(e2.Witness.Stories) != 4 || len(e3.Witness.Stories) != 4 || len(e4.Witness.Stories) != 4 {
		t.Fatalf("edition story counts = %d/%d/%d, want 4/4/4", len(e2.Witness.Stories), len(e3.Witness.Stories), len(e4.Witness.Stories))
	}
	// Edition 1 omission of the open single-source Geography incident is explicit.
	omittedGeo := false
	for _, om := range e1.Omissions {
		if om.IncidentID == findIncident(t, r, "geography", "Storm warning closes").IncidentID && strings.TrimSpace(om.Reason) != "" {
			omittedGeo = true
		}
	}
	if !omittedGeo {
		t.Fatalf("edition 1 omissions = %+v, want open geography incident with reason", e1.Omissions)
	}
	if len(e1.Predictions) == 0 {
		t.Fatalf("edition 1 recorded no front predictions")
	}
	for _, e := range r.Editions {
		if e.Witness.Digest == "" || e.Witness.Head == 0 || e.ScoreOverlaySHA256 == "" {
			t.Fatalf("edition %s missing reproducible witness identity: %+v", e.ID, e)
		}
		if e.Witness.ScoreFileStatus != "applied" {
			t.Fatalf("edition %s score overlay status = %q, want applied", e.ID, e.Witness.ScoreFileStatus)
		}
		for i, s := range e.Witness.Stories {
			if s.Rank != i+1 {
				t.Fatalf("edition %s story rank = %d at index %d", e.ID, s.Rank, i)
			}
		}
		if len(e.Witness.Stories) > 0 && !e.Witness.Stories[0].Lead {
			t.Fatalf("edition %s rank-1 story is not lead: %+v", e.ID, e.Witness.Stories[0])
		}
		if len(e.SectionEmphasis) == 0 {
			t.Fatalf("edition %s missing section emphasis", e.ID)
		}
	}
	// Front predictions about choices and omissions were host-rule scored.
	hostScored := 0
	for _, p := range r.Predictions {
		if p.Kind == "front_lead_choice" || p.Kind == "front_omission_choice" {
			if p.Status != "scored_host_rule" || p.HostScore == nil || p.HostRule == "" || p.OutcomeRef == "" {
				t.Fatalf("front prediction not host-rule scored: %+v", p)
			}
			hostScored++
		}
	}
	if hostScored < len(r.Editions)*2 {
		t.Fatalf("host-scored front predictions = %d, want at least %d (lead+omission per edition)", hostScored, len(r.Editions)*2)
	}
	if len(r.Front.Lessons)+countDeskLessons(r, worldmachine.NewsroomFrontEntityID) == 0 {
		t.Fatalf("front trajectory recorded no lessons")
	}

	// Earlier editions stay byte-identical after later batches: re-witness at
	// the recorded head/clock from the same incremental projection.
	for i := range r.Editions {
		w, err := eng.WitnessEdition(ctx, i)
		if err != nil {
			t.Fatalf("WitnessEdition %d after run: %v", i, err)
		}
		if w.Digest != r.Editions[i].Witness.Digest {
			t.Fatalf("edition %d witness changed after later events: %s vs %s", i, w.Digest, r.Editions[i].Witness.Digest)
		}
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// A fresh full rebuild of the editorial projection from the same event log
	// at the same head/clock produces the same editions.
	rebuildPath := filepath.Join(t.TempDir(), "rebuild.db")
	rebuilt, err := editorial.RebuildWithEpoch(ctx, rebuildPath, sc.Epoch, eng.ProjectionEvents())
	if err != nil {
		t.Fatalf("editorial.RebuildWithEpoch: %v", err)
	}
	defer rebuilt.Close()
	lastIdx := len(r.Editions) - 1
	wLast, err := eng.WitnessOn(ctx, rebuilt, lastIdx)
	if err != nil {
		t.Fatalf("WitnessOn rebuilt final edition: %v", err)
	}
	if wLast.Digest != r.Editions[lastIdx].Witness.Digest {
		t.Fatalf("full rebuild witness differs at final head/clock: %s vs %s", wLast.Digest, r.Editions[lastIdx].Witness.Digest)
	}
}

func TestRestartFullReplayAndInterruptedWork(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	tmp := t.TempDir()
	full1, err := RunOffline(ctx, sc, RunOptions{ProjectionPath: filepath.Join(tmp, "full1.db")})
	if err != nil {
		t.Fatalf("RunOffline full1: %v", err)
	}
	full2, err := RunOffline(ctx, sc, RunOptions{ProjectionPath: filepath.Join(tmp, "full2.db")})
	if err != nil {
		t.Fatalf("RunOffline full2: %v", err)
	}
	if full1.Digest == "" || full1.Digest != full2.Digest {
		t.Fatalf("fresh full replays differ: %q vs %q", full1.Digest, full2.Digest)
	}
	b1, _ := json.Marshal(full1)
	b2, _ := json.Marshal(full2)
	if string(b1) != string(b2) {
		t.Fatalf("full replay receipts are not byte-identical")
	}

	// Stop after edition 2 (batch index 9), archive, resume.
	prefix := 10
	eng1, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(tmp, "part1.db")})
	if err != nil {
		t.Fatalf("Open part1: %v", err)
	}
	for i := 0; i < prefix; i++ {
		if err := eng1.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("part1 ProcessBatch %d: %v", i, err)
		}
	}
	archive := eng1.Archive()
	if archive.ProcessedBatches != prefix {
		t.Fatalf("archive processed batches = %d, want %d", archive.ProcessedBatches, prefix)
	}
	if err := eng1.Close(); err != nil {
		t.Fatalf("close part1: %v", err)
	}
	eng2, err := Resume(ctx, archive, RunOptions{ProjectionPath: filepath.Join(tmp, "part2.db")})
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	for i := prefix; i < len(sc.Batches); i++ {
		if err := eng2.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("resumed ProcessBatch %d: %v", i, err)
		}
	}
	resumed := eng2.BuildReceipt()
	if resumed.Restart != nil && len(resumed.Restart.ClosedObligations) != 0 {
		t.Fatalf("clean boundary resume unexpectedly closed obligations: %+v", resumed.Restart)
	}
	if resumed.Digest != full1.Digest {
		t.Fatalf("resume receipt digest %q != full replay %q", resumed.Digest, full1.Digest)
	}
	if err := eng2.Close(); err != nil {
		t.Fatalf("close part2: %v", err)
	}

	// Interrupted open research obligation at a restart boundary is closed and
	// never resumed; completed external effects and subscriptions survive.
	scInt := mustScenario(t)
	// Add a question with no fixture answer to the b08 batch (index 7).
	for i := range scInt.Batches {
		if scInt.Batches[i].ID == "b08-geo-corroboration" {
			scInt.Batches[i].Deliveries[0].Questions = append(scInt.Batches[i].Deliveries[0].Questions, "pending-question")
		}
	}
	// Add a duplicate redelivery of an already-completed capture after resume;
	// it must not repeat a publication revision, wake or research run.
	scInt.Batches = append(scInt.Batches, Batch{
		ID: "b99-duplicate-after-restart",
		At: time.Date(2026, 12, 27, 13, 35, 0, 0, time.UTC),
		Deliveries: []Delivery{{
			DeliveryID:  "d-sports-3-dup-after-restart",
			CaptureID:   "cap-sports-3",
			Publisher:   "la-times",
			URL:         "https://example.invalid/la-times/correction-lakers-celtics-score",
			Title:       "Correction: Lakers beat Celtics 112-110 in NBA final",
			Body:        "Correction: an earlier report said 112-108. The final score was 112-110.",
			Entities:    []string{"entity:basketball", "entity:nba", "entity:team:lakers", "entity:team:celtics", "entity:venue:crypto-arena"},
			Kind:        "correction",
			DeliveredAt: time.Date(2026, 12, 27, 13, 35, 0, 0, time.UTC),
		}},
	})
	prefixInt := 8 // through b08 (index 7)
	eng3, err := Open(ctx, scInt, RunOptions{ProjectionPath: filepath.Join(tmp, "int1.db")})
	if err != nil {
		t.Fatalf("Open int1: %v", err)
	}
	for i := 0; i < prefixInt; i++ {
		if err := eng3.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("int1 ProcessBatch %d: %v", i, err)
		}
	}
	arcInt := eng3.Archive()
	if len(arcInt.OpenObligations) == 0 {
		t.Fatalf("expected an open research obligation before interrupted restart")
	}
	if err := eng3.Close(); err != nil {
		t.Fatalf("close int1: %v", err)
	}
	for name, damaged := range map[string]Archive{
		"edited": arcInt, "omitted": arcInt,
	} {
		if name == "edited" {
			damaged.Digest = "wrong"
		} else {
			damaged.OpenObligations = nil
			damaged.Digest = ""
			damaged.Digest = shaHex(mustJSON(damaged))
		}
		if bad, err := Resume(ctx, damaged, RunOptions{ProjectionPath: filepath.Join(tmp, name+".db")}); err == nil {
			bad.Close()
			t.Errorf("accepted %s archive", name)
		}
	}
	if stale, err := Open(ctx, scInt, RunOptions{ProjectionPath: filepath.Join(tmp, "int1.db")}); err == nil {
		stale.Close()
		t.Error("accepted stale projection")
	}
	eng4, err := Resume(ctx, arcInt, RunOptions{ProjectionPath: filepath.Join(tmp, "int2.db")})
	if err != nil {
		t.Fatalf("Resume interrupted: %v", err)
	}
	if eng4.restart == nil || len(eng4.restart.ClosedObligations) == 0 {
		t.Fatalf("interrupted restart did not close open obligation: %+v", eng4.restart)
	}
	for _, ob := range eng4.restart.ClosedObligations {
		if ob.Reason != "interrupted by a restart" || ob.Resumed {
			t.Fatalf("closed obligation = %+v, want interrupted by a restart and not resumed", ob)
		}
	}
	for i := prefixInt; i < len(eng4.scenario().Batches); i++ {
		if err := eng4.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("interrupted resume ProcessBatch %d: %v", i, err)
		}
	}
	intReceipt := eng4.BuildReceipt()
	if intReceipt.Restart == nil || len(intReceipt.Restart.ClosedObligations) == 0 {
		t.Fatalf("final receipt missing restart closure record: %+v", intReceipt.Restart)
	}
	// The pending question run is closed, not completed.
	foundPending := false
	for _, run := range intReceipt.ResearchRuns {
		if run.QuestionKey == "pending-question" {
			foundPending = true
			if run.Status != "interrupted_by_restart" {
				t.Fatalf("pending research status = %q, want interrupted_by_restart", run.Status)
			}
		}
	}
	if !foundPending {
		t.Fatalf("pending question obligation vanished at restart")
	}
	// Completed research and publications before restart were not repeated.
	if len(intReceipt.Publications) != len(full1.Publications) {
		t.Fatalf("publications after interrupted resume = %d, want %d (no repeated effect)", len(intReceipt.Publications), len(full1.Publications))
	}
	for _, p := range intReceipt.Publications {
		if len(p.Revisions) > 2 {
			t.Fatalf("publication %s has %d revisions after restart duplicate, want <=2", p.PublicationID, len(p.Revisions))
		}
	}
	arenaRuns := 0
	for _, run := range intReceipt.ResearchRuns {
		if run.QuestionKey == "arena-closure-cause" {
			arenaRuns++
			if run.Status != "completed" {
				t.Fatalf("completed research was not preserved: %+v", run)
			}
		}
	}
	if arenaRuns != 1 {
		t.Fatalf("arena-closure-cause runs = %d, want 1 (no repeated research)", arenaRuns)
	}
	// Subscriptions (forecast events) survive restart and remain derivable.
	snap, err := eng4.wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot after resume: %v", err)
	}
	forecasts := 0
	for _, ev := range snap.Events {
		if ev.Envelope.Stroke == worldmachine.StrokeForecast {
			forecasts++
		}
	}
	if forecasts == 0 {
		t.Fatalf("no world-machine forecast subscriptions survived restart")
	}
	if err := eng4.Close(); err != nil {
		t.Fatalf("close int2: %v", err)
	}
}

func TestConflictingDuplicateCaptureIsRefusedWithoutChange(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	// Make the duplicate delivery at b04 conflict with cap-sports-2 content.
	for i := range sc.Batches {
		if sc.Batches[i].ID == "b04-duplicate-sports" {
			sc.Batches[i].Deliveries[0].Title = "Celtics fall to Lakers 99-90 in NBA final"
		}
	}
	r, err := RunOffline(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "editorial.db")})
	if err != nil {
		t.Fatalf("RunOffline conflict scenario: %v", err)
	}
	if len(r.Conflicts) != 1 || r.Conflicts[0].CaptureID != "cap-sports-2" {
		t.Fatalf("conflicts = %+v, want one refused cap-sports-2 conflict", r.Conflicts)
	}
	found := false
	for _, o := range r.DeliveryOutcomes {
		if o.DeliveryID == "d-sports-2-dup" {
			found = true
			if o.Status != "conflict" || o.Material {
				t.Fatalf("conflicting delivery outcome = %+v, want non-material conflict", o)
			}
		}
	}
	if !found {
		t.Fatalf("conflicting delivery outcome missing")
	}
	final := findPublication(t, r, "sports", "Lakers beat Celtics")
	if len(final.Revisions) != 2 || !strings.Contains(final.Revisions[0].Title, "112-108") {
		t.Fatalf("conflicting duplicate changed publication state: %+v", final.Revisions)
	}
	if got := wakesInBatch(r, "b04-duplicate-sports"); len(got) != 0 {
		t.Fatalf("conflicting duplicate produced wakes: %+v", got)
	}
}

func TestPerOutcomeCostsAndUnknownsHonest(t *testing.T) {
	r := mustReceipt(t)
	if len(r.Costs.Unknowns) == 0 {
		t.Fatalf("global cost ledger has no unknown markers")
	}
	tot := r.Costs.Totals
	if tot.ProviderCalls != 0 {
		t.Fatalf("offline total provider calls = %d, want 0 (no provider calls allowed)", tot.ProviderCalls)
	}
	if tot.ModelTokens != nil || tot.ProviderSpendUSD != nil {
		t.Fatalf("offline total claimed unknown inference cost: tokens=%v spend=%v", tot.ModelTokens, tot.ProviderSpendUSD)
	}
	if len(tot.Unknowns) == 0 {
		t.Fatalf("totals missing unknown markers")
	}
	if tot.ResearchRuns != len(r.ResearchRuns) {
		t.Fatalf("total research runs = %d, want %d unique runs (coalesced shared work counted once)", tot.ResearchRuns, len(r.ResearchRuns))
	}
	if tot.ResearchRuns != 2 {
		t.Fatalf("total research runs = %d, want 2 (one coalesced, one new investigation)", tot.ResearchRuns)
	}
	if tot.PublicationsOpened != len(r.Publications) || tot.PublicationsOpened != 4 {
		t.Fatalf("total publications opened = %d, want 4", tot.PublicationsOpened)
	}
	revisions := 0
	for _, p := range r.Publications {
		revisions += len(p.Revisions)
	}
	if tot.Revisions != revisions {
		t.Fatalf("total revisions = %d, want %d", tot.Revisions, revisions)
	}
	if tot.Editions != len(r.Editions) || tot.Editions != 4 {
		t.Fatalf("total editions = %d, want 4", tot.Editions)
	}
	if len(r.Costs.PerOutcome) == 0 {
		t.Fatalf("no per-outcome costs")
	}
	incidentEntries, editionEntries := 0, 0
	for _, c := range r.Costs.PerOutcome {
		if c.ModelTokens != nil || c.ProviderSpendUSD != nil {
			t.Fatalf("outcome %s claimed unknown inference cost: %+v", c.OutcomeID, c)
		}
		if len(c.Unknowns) == 0 {
			t.Fatalf("outcome %s missing unknown markers: %+v", c.OutcomeID, c)
		}
		if c.ProviderCalls != 0 {
			t.Fatalf("outcome %s provider calls = %d, want 0", c.OutcomeID, c.ProviderCalls)
		}
		if c.Unit == "incident" {
			incidentEntries++
		}
		if c.Unit == "edition" {
			editionEntries++
		}
	}
	if incidentEntries != 4 {
		t.Fatalf("per-incident costs = %d, want 4", incidentEntries)
	}
	if editionEntries != 4 {
		t.Fatalf("per-edition costs = %d, want 4", editionEntries)
	}
	// Shared coalesced research run is counted once in totals and listed as a
	// shared reference on the non-owning incident, not as a second run.
	coalesced := findResearch(t, r, "arena-closure-cause")
	if len(coalesced.Attributions) != 3 {
		t.Fatalf("coalesced run attributions = %d, want 3 including reuse", len(coalesced.Attributions))
	}
	sharedRefs := 0
	for _, c := range r.Costs.PerOutcome {
		sharedRefs += len(c.SharedResearchIDs)
	}
	if sharedRefs == 0 {
		t.Fatalf("no per-outcome entry records shared research by reference: %+v", r.Costs.PerOutcome)
	}
	// Unknowns are explained in words, not silently zero.
	joined := strings.Join(tot.Unknowns, "|")
	for _, want := range []string{"model_tokens", "provider_spend"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("cost unknowns %v missing %q", tot.Unknowns, want)
		}
	}
}

func trajectoryFor(t *testing.T, r Receipt, deskID string) DeskTrajectory {
	t.Helper()
	for _, tr := range r.Trajectories {
		if tr.DeskID == deskID {
			return tr
		}
	}
	t.Fatalf("trajectory %s not found", deskID)
	return DeskTrajectory{}
}

func countDeskLessons(r Receipt, deskID string) int {
	n := 0
	for _, l := range r.Lessons {
		if l.DeskID == deskID {
			n++
		}
	}
	return n
}

func containsRef(refs []editorial.HistoricalRef, want string) bool {
	for _, ref := range refs {
		if ref.Ref == want {
			return true
		}
	}
	return false
}

func hasMatchCapture(matches []PredictionMatch, captureID string) bool {
	for _, m := range matches {
		if m.CaptureID == captureID {
			return true
		}
	}
	return false
}

func TestRejectAmbiguousFixtureHistory(t *testing.T) {
	for _, name := range []string{"before batch", "before next arrival", "equal batch", "no projection"} {
		t.Run(name, func(t *testing.T) {
			sc := mustScenario(t)
			switch name {
			case "before batch":
				sc.Batches[5].Edition.Clock = sc.Batches[5].At.Add(-time.Second)
			case "before next arrival":
				sc.Batches[5].Edition.Clock = sc.Batches[6].At.Add(time.Second)
			case "equal batch":
				sc.Batches[6].At = sc.Batches[5].At
			case "no projection":
				sc.Batches[0].Deliveries = nil
				sc.Batches[0].Edition = sc.Batches[5].Edition
			}
			if _, err := normalizeScenario(sc); err == nil {
				t.Error("accepted ambiguous fixture")
			}
		})
	}
}
func TestNoPendingReuseOfFinishedResearch(t *testing.T) {
	for _, status := range []string{"completed", "interrupted_by_restart"} {
		e, err := Open(context.Background(), mustScenario(t), RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "scratch.db")})
		if err != nil {
			t.Fatal(err)
		}
		run := &ResearchRun{QuestionKey: "q", Status: status}
		e.research["q"] = run
		bs := &batchState{questions: []pendingQuestion{{questionKeys: []string{"q"}}}}
		if err := e.processResearchRequests(context.Background(), bs); err == nil || len(run.Requests) != 0 {
			t.Errorf("appended to %s", status)
		}
		e.Close()
	}
}

func TestOfflineActorAndFormat(t *testing.T) {
	raw := string(mustJSON(mustReceipt(t)))
	if strings.Contains(raw, "desk:research") || !strings.Contains(raw, "fixture:newsroom:investigator") {
		t.Error("receipt must attribute inquiries only to the fixture actor")
	}
	sc := mustScenario(t)
	sc.Research = []ResearchFixture{}
	if !strings.Contains(string(mustJSON(sc)), `"inquiries":[]`) {
		t.Error("empty fixture list vanished")
	}
	sc.Schema = "choir.newsroom-offline-scenario.v1"
	if _, err := normalizeScenario(sc); err == nil {
		t.Error("v1 scenario accepted as v2")
	}
	if ArchiveSchema == "choir.newsroom-offline-replay-archive.v1" {
		t.Error("v1 archive identity reused")
	}
}

func TestEmptyInquiryInputs(t *testing.T) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(mustJSON(mustScenario(t)), &fields); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "case.json")
	var want string
	for _, form := range []string{"[]", "null", ""} {
		if form == "" {
			delete(fields, "inquiries")
		} else {
			fields["inquiries"] = json.RawMessage(form)
		}
		if err := os.WriteFile(file, mustJSON(fields), 0600); err != nil {
			t.Fatal(err)
		}
		sc, err := LoadScenarioFile(file)
		if err != nil {
			t.Fatal(err)
		}
		got := string(mustJSON(sc))
		if want == "" {
			want = got
		}
		if got != want || sc.Research == nil {
			t.Errorf("input %q did not normalize to []", form)
		}
	}
	if _, err := Resume(context.Background(), Archive{Schema: "choir.newsroom-offline-replay-archive.v1"}, RunOptions{}); err == nil || !strings.Contains(err.Error(), "archive schema") {
		t.Fatalf("v1 archive was not refused by schema: %v", err)
	}
}
