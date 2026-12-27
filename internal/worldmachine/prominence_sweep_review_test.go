package worldmachine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (written before the review fixes):
//  1. A private prominence forecast transition is counted in ProminenceSettled
//     even though the aggregate snapshot excludes owner-private events.
//  2. A sealed prominence event enters any transition count despite snapshot
//     exclusions, or excluding it changes settlement behavior.
//  3. Private/sealed exclusions change settlements or persisted settlement
//     outputs/order compared with the uninstrumented loop.
//  4. The aggregate/log still calls the story denominator published_stories
//     instead of observed_texture_stories.
//  5. New met transitions have no separate witness breakdown, or classify
//     mixed/incomplete evidence, absent search metadata, or false+unknown as
//     own-search-only/non-search.
//  6. Non-search provenance is called independent publisher provenance.
//  7. Historical met snapshot witness classes are re-observed instead of
//     staying unknown without proven exclusivity.
//  8. Added transition witness measurement re-observes settled forecasts or
//     rescans sources outside the existing settlement-time matching traversal.

func reviewWMStore(t *testing.T) *Store {
	t.Helper()
	og := objectgraph.NewMemoryStore()
	return NewStoreReadWrite(og, og, Scope{OwnerID: "owner-review-sweep", ComputerID: "comp-review-sweep"}, NewSnapshotCache())
}

func reviewAttachSource(t *testing.T, wm *Store, id, entity string, at time.Time, metadata map[string]string) {
	t.Helper()
	ctx := context.Background()
	src := Source{
		ID: id, ArrivedAt: at, BodyRef: "cap:" + id,
		OriginPublisher: "reuters.com", Mentions: []string{entity}, Metadata: metadata,
	}
	if err := wm.Arrive(ctx, src); err != nil {
		t.Fatalf("Arrive(%s): %v", id, err)
	}
	outID := "ev:out:" + id
	out := Event{Envelope: EventEnvelope{
		ID: outID, AuthorEntityID: CaptureDeskEntityID,
		Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources,
		InterventionMode: InterventionBaseline, CreatedAt: at,
	}}
	if err := wm.OpenOutcomeEvent(ctx, out); err != nil {
		t.Fatalf("OpenOutcomeEvent(%s): %v", outID, err)
	}
	if err := wm.Attach(ctx, id, outID, CaptureDeskEntityID, at); err != nil {
		t.Fatalf("Attach(%s): %v", id, err)
	}
}

func reviewPromForecast(t *testing.T, wm *Store, doc, entity string, createdAt time.Time, private bool) Event {
	t.Helper()
	in := StoryProminenceInput{
		StoryDocID: doc, RevisionKey: "rev-1", AuthorEntityID: NewsroomStoryEntityID(doc),
		TopicalEntities: []string{entity}, CreatedAt: createdAt, GraceBuffer: 5 * time.Minute,
		ValueProvenance: ProminenceValueDeclared,
		Items:           []ProminenceForecastItem{{HorizonHours: 1, Probability: 0.7, Tense: TenseForecast}},
	}
	if private {
		in.ProvenanceLabels = []string{"owner_private:secret"}
	}
	evs, err := RecordStoryProminenceForecasts(context.Background(), wm, in)
	if err != nil || len(evs) != 1 {
		t.Fatalf("RecordStoryProminenceForecasts(%s): evs=%d err=%v", doc, len(evs), err)
	}
	return evs[0]
}

func TestProminenceSweepPrivateAndSealedTransitionsExcluded(t *testing.T) {
	ctx := context.Background()
	wm := reviewWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := t0.Add(2 * time.Hour)

	reviewPromForecast(t, wm, "doc-review-pub", "ent:review-pub", t0, false)
	reviewAttachSource(t, wm, "src:review-pub", "ent:review-pub", t0.Add(10*time.Minute), nil)
	priv := reviewPromForecast(t, wm, "doc-review-priv", "ent:review-priv", t0, true)
	if !IsProminenceEvent(priv) || !IsOwnerPrivateEvent(priv) || isMeasuredProminenceForecast(priv) {
		t.Fatalf("private prominence forecast measurement predicate = %v (prominence=%v private=%v)", isMeasuredProminenceForecast(priv), IsProminenceEvent(priv), IsOwnerPrivateEvent(priv))
	}
	reviewAttachSource(t, wm, "src:review-priv", "ent:review-priv", t0.Add(10*time.Minute), nil)
	sealedEv := Event{Envelope: EventEnvelope{
		ID: "fc:review-sealed-prom", AuthorEntityID: NewsroomFrontEntityID,
		Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
		InterventionMode: InterventionBaseline, CreatedAt: t0,
		Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute,
		JoinedEntities: []string{"ent:review-sealed"}, TopicTags: []string{ProminenceTopicTag},
		Sealed: true, PayloadDigest: "sha256:deadbeef",
	}}
	if err := wm.Call(ctx, sealedEv); err != nil {
		t.Fatalf("Call sealed prominence: %v", err)
	}
	// Current invariants refuse a cleartext Payload on a sealed event, and
	// IsProminenceEvent requires Payload.Claim.TargetKind=prominence; so a
	// persisted sealed event cannot truly be a prominence event. The synthetic
	// in-memory case still proves the measurement predicate excludes sealed if
	// a forged snapshot ever carried one.
	if IsProminenceEvent(sealedEv) {
		t.Fatal("persisted sealed event without payload must not be a prominence event")
	}
	sealedWithPayload := sealedEv
	sealedWithPayload.Envelope.ID = "fc:review-sealed-prom-payload"
	sealedWithPayload.Payload = &EventPayload{Claim: &ClaimSpec{
		Probability: 0.5, Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute, TargetKind: ProminenceTargetKind,
	}}
	if err := wm.Call(ctx, sealedWithPayload); err == nil || !strings.Contains(err.Error(), "sealed event must not store cleartext payload") {
		t.Fatalf("sealed prominence payload Call error = %v, want cleartext-payload invariant refusal", err)
	}
	syntheticSealedProm := Event{
		Envelope: EventEnvelope{
			ID: "fc:review-synthetic-sealed-prom", Stroke: StrokeForecast, Sealed: true,
			JoinedEntities: []string{"ent:review-sealed"}, TopicTags: []string{ProminenceTopicTag},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.5, TargetKind: ProminenceTargetKind}},
	}
	if !IsProminenceEvent(syntheticSealedProm) || isMeasuredProminenceForecast(syntheticSealedProm) {
		t.Fatalf("synthetic sealed prominence predicate = measured %v, want false despite IsProminenceEvent true", isMeasuredProminenceForecast(syntheticSealedProm))
	}

	res, err := SettleDueForecasts(ctx, wm, now)
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	if res.ProminenceSettled != 1 {
		t.Fatalf("measured prominence transitions = %d, want 1 (public only)", res.ProminenceSettled)
	}
	if res.MetTransitions.Met != 1 {
		t.Fatalf("met transitions = %+v, want only the public met forecast", res.MetTransitions)
	}
	if len(res.Settled) != 2 {
		t.Fatalf("settled count = %d, want 2 (public and private still settle)", len(res.Settled))
	}
	if res.Aggregate.Forecasts != 1 || res.Aggregate.Settled != 0 {
		t.Fatalf("snapshot denominators = %d forecasts %d settled, want 1/0 (pre-settle, exclusions)", res.Aggregate.Forecasts, res.Aggregate.Settled)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Settlements) != 2 {
		t.Fatalf("persisted settlements = %d, want 2 (private settlement unchanged)", len(snap.Settlements))
	}
	if _, ok := snap.Settlements[ProminenceForecastEventID("doc-review-priv", "rev-1", 1)]; !ok {
		t.Fatal("private prominence forecast was not settled as before")
	}

	line := res.Aggregate.LogLine(res.ProminenceSettled, res.MetTransitions)
	for _, want := range []string{
		"observed_texture_stories=0",
		"met_transitions=1", "met_transition_witness_unknown=1",
		"transitions_settled_this_call=1",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line missing %q: %s", want, line)
		}
	}
	if strings.Contains(line, "published_stories") {
		t.Fatalf("log line still uses misleading published_stories: %s", line)
	}
	res2, err := SettleDueForecasts(ctx, wm, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("second SettleDueForecasts: %v", err)
	}
	if res2.ProminenceSettled != 0 || res2.MetTransitions.Met != 0 {
		t.Fatalf("second transitions = %d/%+v, want 0", res2.ProminenceSettled, res2.MetTransitions)
	}
	if res2.Aggregate.Forecasts != 1 || res2.Aggregate.Settled != 1 {
		t.Fatalf("second snapshot denominators = %d/%d, want 1/1", res2.Aggregate.Forecasts, res2.Aggregate.Settled)
	}
	h := res2.Aggregate.Horizons[0]
	if h.Met.Total != 1 || h.MetWitness.Unknown != 1 || h.MetWitness.OwnSearchOnly != 0 || h.MetWitness.NonSearch != 0 {
		t.Fatalf("second historical met = %+v witness=%+v, want one met and all witness unknown", h.Met, h.MetWitness)
	}
}

func TestProminenceSweepNewMetTransitionWitnessBreakdown(t *testing.T) {
	ctx := context.Background()
	wm := reviewWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := t0.Add(2 * time.Hour)

	type reviewSource struct {
		id       string
		metadata map[string]string
	}
	// Current producers emit only an explicit search_discovered=true mark or
	// omit the mark; none emits explicit false. The explicit-false cases below
	// exercise the classification branch, but in production zero non_search is
	// not evidence that no non-search witnesses exist: unmarked/natural
	// sources stay unknown.
	cases := []struct {
		doc     string
		entity  string
		sources []reviewSource
	}{
		{"doc-tr-search", "ent:tr-search", []reviewSource{{"src:tr-search", map[string]string{"search_discovered": "true"}}}},
		{"doc-tr-nonsearch", "ent:tr-nonsearch", []reviewSource{{"src:tr-nonsearch", map[string]string{"search_discovered": "false"}}}},
		{"doc-tr-mixed", "ent:tr-mixed", []reviewSource{
			{"src:tr-mixed-search", map[string]string{"search_discovered": "true"}},
			{"src:tr-mixed-nat", map[string]string{"search_discovered": "false"}},
		}},
		{"doc-tr-incomplete", "ent:tr-incomplete", []reviewSource{{"src:tr-incomplete", nil}}},
		{"doc-tr-search-unknown", "ent:tr-search-unknown", []reviewSource{{"src:tr-search-unknown", map[string]string{"search_discovered": "true", "search_provenance_unknown": "true"}}}},
		{"doc-tr-false-unknown", "ent:tr-false-unknown", []reviewSource{{"src:tr-false-unknown", map[string]string{"search_discovered": "false", "search_provenance_unknown": "true"}}}},
	}
	for _, c := range cases {
		reviewPromForecast(t, wm, c.doc, c.entity, t0, false)
		for _, src := range c.sources {
			reviewAttachSource(t, wm, src.id, c.entity, t0.Add(10*time.Minute), src.metadata)
		}
	}

	res, err := SettleDueForecasts(ctx, wm, now)
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	if len(res.Settled) != len(cases) || res.ProminenceSettled != len(cases) {
		t.Fatalf("settled=%d prominence=%d, want %d each", len(res.Settled), res.ProminenceSettled, len(cases))
	}
	for _, st := range res.Settled {
		if st.Verdict != VerdictMet {
			t.Fatalf("settlement %s verdict=%s, want met", st.ForecastEventID, st.Verdict)
		}
	}
	want := ProminenceMetTransitionWitness{Met: 6, OwnSearchOnly: 1, NonSearch: 1, Unknown: 4}
	if res.MetTransitions != want {
		t.Fatalf("met transition witness = %+v, want %+v", res.MetTransitions, want)
	}
	line := res.Aggregate.LogLine(res.ProminenceSettled, res.MetTransitions)
	for _, s := range []string{
		"met_transitions=6", "met_transition_witness_own_search_only=1",
		"met_transition_witness_non_search=1", "met_transition_witness_unknown=4",
	} {
		if !strings.Contains(line, s) {
			t.Fatalf("log line missing %q: %s", s, line)
		}
	}
	// Historical settled outcomes are not re-observed; their exclusivity
	// remains unknown even when the newly settled breakdown was known.
	res2, err := SettleDueForecasts(ctx, wm, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("second SettleDueForecasts: %v", err)
	}
	if res2.MetTransitions != (ProminenceMetTransitionWitness{}) {
		t.Fatalf("second met transitions = %+v, want zero", res2.MetTransitions)
	}
	h := res2.Aggregate.Horizons[0]
	if h.Met.Total != 6 || h.MetWitness.Unknown != 6 || h.MetWitness.OwnSearchOnly != 0 || h.MetWitness.NonSearch != 0 {
		t.Fatalf("historical met witness = %+v, want all unknown", h.MetWitness)
	}
	// Make sure no source/manifest leaked into log fields.
	if strings.Contains(line, "doc-tr-") || strings.Contains(line, "src:tr-") {
		t.Fatalf("log line leaked an id: %s", line)
	}
}
