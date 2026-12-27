package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (written before removing the source-index instrumentation):
//  1. SettleDueForecasts changes settlement outputs, transitions, persistence or
//     commit order compared with the uninstrumented due-settlement loop.
//  2. Instrumentation writes any extra object or changes witness selection/order.
//  3. A sweep with met settlements builds the full prominence source index
//     (newProminenceSourceIndex) or walks Sources/Backings instead of
//     piggybacking the existing event traversal with keyed lookups only.
//  4. Added instrumentation work scales with source cardinality on synthetic
//     high-cardinality snapshots rather than being bounded by events/forecasts.
//  5. Met witness provenance is called own-search-only or non-search from a
//     single stored settlement witness or from absent search metadata.
//  6. An untagged 0.5 forecast is treated as default.

type sweepReferenceResult struct {
	Evaluated int
	Settled   []HorizonSettlement
	Skipped   int
	Errors    []string
}

// settleDueForecastsReference is the pre-instrumentation due-settlement loop,
// used only by tests to prove the instrumented path has identical settlements,
// transitions, persistence and order.
func settleDueForecastsReference(t *testing.T, ctx context.Context, wm *Store, now time.Time) sweepReferenceResult {
	t.Helper()
	var res sweepReferenceResult
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatalf("AcquireSharedSnapshot: %v", err)
	}
	defer release()
	evIDs := make([]string, 0, len(snap.Events))
	for id := range snap.Events {
		evIDs = append(evIDs, id)
	}
	sort.Strings(evIDs)
	var due []string
	for _, id := range evIDs {
		ev := snap.Events[id]
		if ev.Envelope.Stroke != StrokeForecast && ev.Envelope.Stroke != StrokeLesson {
			continue
		}
		if IsCaptureCompressionEvent(ev) || ev.Envelope.Sealed || isLaneCISpecializedForecast(ev) {
			res.Skipped++
			continue
		}
		if _, settled := snap.Settlements[id]; settled {
			continue
		}
		if supersederOf(snap, id) != "" {
			res.Skipped++
			continue
		}
		horizon := ev.EffectiveHorizon()
		if horizon.IsZero() {
			res.Skipped++
			continue
		}
		if !now.After(horizon.Add(ev.EffectiveGrace())) {
			continue
		}
		due = append(due, id)
	}
	release()
	for _, id := range due {
		res.Evaluated++
		st, err := wm.SettleAtHorizon(ctx, id, now)
		if err != nil {
			if errors.Is(err, ErrBeforeGrace) {
				res.Skipped++
				continue
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		res.Settled = append(res.Settled, st)
	}
	return res
}

func seedEquivalenceStore(t *testing.T, instrumented bool) *Store {
	t.Helper()
	ctx := context.Background()
	og := objectgraph.NewMemoryStore()
	wm := NewStoreReadWrite(og, og, Scope{OwnerID: "owner-eq-sweep", ComputerID: "comp-eq-sweep"}, NewSnapshotCache())
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	prov := func(v string) string {
		if instrumented {
			return v
		}
		return ""
	}
	forecast := func(doc, rev, entity string, horizon int, p float64, valueProv string, supersede bool) {
		t.Helper()
		if _, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
			StoryDocID: doc, RevisionKey: rev, AuthorEntityID: NewsroomStoryEntityID(doc),
			TopicalEntities: []string{entity}, CreatedAt: t0, GraceBuffer: 5 * time.Minute,
			ValueProvenance: prov(valueProv), SupersedePrevious: supersede,
			Items: []ProminenceForecastItem{{HorizonHours: horizon, Probability: p, Tense: TenseForecast}},
		}); err != nil {
			t.Fatalf("RecordStoryProminenceForecasts(%s/%s): %v", doc, rev, err)
		}
	}
	forecast("doc-eq-met", "rev-1", "ent:eq-met", 1, 0.7, ProminenceValueDeclared, false)
	forecast("doc-eq-lapsed", "rev-1", "ent:eq-lapsed", 1, 0.5, ProminenceValueDefault, false)
	forecast("doc-eq-pending", "rev-1", "ent:eq-pending", 24, 0.5, ProminenceValueDefault, false)
	forecast("doc-eq-sup", "rev-1", "ent:eq-sup", 24, 0.5, ProminenceValueDefault, false)
	forecast("doc-eq-sup", "rev-2", "ent:eq-sup", 24, 0.5, ProminenceValueDeclared, true)
	if _, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
		StoryDocID: "doc-eq-private", RevisionKey: "rev-1", AuthorEntityID: NewsroomStoryEntityID("doc-eq-private"),
		TopicalEntities: []string{"ent:eq-private"}, ProvenanceLabels: []string{"owner_private:secret"},
		CreatedAt: t0, GraceBuffer: 5 * time.Minute, ValueProvenance: prov(ProminenceValueDeclared),
		Items: []ProminenceForecastItem{{HorizonHours: 1, Probability: 0.5, Tense: TenseForecast}},
	}); err != nil {
		t.Fatalf("RecordStoryProminenceForecasts(private): %v", err)
	}

	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID: "fc:eq-general-due", AuthorEntityID: NewsroomFrontEntityID,
			Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
			InterventionMode: InterventionBaseline, CreatedAt: t0,
			Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute,
			JoinedEntities: []string{"ent:eq-general"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{
			Probability: 0.5, Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute, TargetKind: "general",
		}},
	}); err != nil {
		t.Fatalf("Call general: %v", err)
	}
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID: "fc:eq-sealed", AuthorEntityID: NewsroomFrontEntityID,
			Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
			InterventionMode: InterventionBaseline, CreatedAt: t0,
			Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute,
			JoinedEntities: []string{"ent:eq-sealed"}, Sealed: true, PayloadDigest: "sha256:deadbeef",
		},
	}); err != nil {
		t.Fatalf("Call sealed: %v", err)
	}
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID: "fc:eq-sealed-prom", AuthorEntityID: NewsroomFrontEntityID,
			Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
			InterventionMode: InterventionBaseline, CreatedAt: t0,
			Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute,
			JoinedEntities: []string{"ent:eq-sealed-prom"}, TopicTags: []string{ProminenceTopicTag},
			Sealed: true, PayloadDigest: "sha256:deadbeef",
		},
	}); err != nil {
		t.Fatalf("Call sealed-prom: %v", err)
	}
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID: "fc:eq-laneci", AuthorEntityID: "desk:choir-software",
			Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
			InterventionMode: InterventionBaseline, CreatedAt: t0,
			Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute,
			JoinedEntities: []string{"gate:check-entries"}, TopicTags: []string{laneCITopicTag},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{
			Probability: 0.5, Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute, TargetKind: laneCITargetKind,
		}},
	}); err != nil {
		t.Fatalf("Call lane-ci: %v", err)
	}

	src := Source{
		ID: "src:eq-met", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:eq-met",
		OriginPublisher: "reuters.com", Mentions: []string{"ent:eq-met"},
	}
	if instrumented {
		src.Metadata = map[string]string{"search_discovered": "true"}
	}
	if err := wm.Arrive(ctx, src); err != nil {
		t.Fatalf("Arrive: %v", err)
	}
	out := Event{Envelope: EventEnvelope{
		ID: "ev:out:eq-met", AuthorEntityID: CaptureDeskEntityID,
		Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources,
		InterventionMode: InterventionBaseline, CreatedAt: src.ArrivedAt,
	}}
	if err := wm.OpenOutcomeEvent(ctx, out); err != nil {
		t.Fatalf("OpenOutcomeEvent: %v", err)
	}
	if err := wm.Attach(ctx, src.ID, out.Envelope.ID, CaptureDeskEntityID, src.ArrivedAt); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	return wm
}

type sweepCommitRecord struct {
	Conditions int
	Objects    int
	Edges      int
}

func TestProminenceSweepInstrumentationMatchesUninstrumentedSettlements(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	refStore := seedEquivalenceStore(t, false)
	instrStore := seedEquivalenceStore(t, true)

	var calls []sweepCommitRecord
	prev := SetCommitObserverForTests(func(_ Scope, conditions, objects, edges int) {
		calls = append(calls, sweepCommitRecord{Conditions: conditions, Objects: objects, Edges: edges})
	})
	defer SetCommitObserverForTests(prev)

	calls = nil
	ref := settleDueForecastsReference(t, ctx, refStore, now)
	refCommits := append([]sweepCommitRecord(nil), calls...)

	calls = nil
	res, err := SettleDueForecasts(ctx, instrStore, now)
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	instrCommits := append([]sweepCommitRecord(nil), calls...)

	if res.Evaluated != ref.Evaluated || res.Skipped != ref.Skipped || !reflect.DeepEqual(res.Errors, ref.Errors) {
		t.Fatalf("settlement scalars differ: instrumented evaluated=%d skipped=%d errors=%v; reference evaluated=%d skipped=%d errors=%v",
			res.Evaluated, res.Skipped, res.Errors, ref.Evaluated, ref.Skipped, ref.Errors)
	}
	if !reflect.DeepEqual(res.Settled, ref.Settled) {
		t.Fatalf("settlement transitions differ:\n instrumented=%+v\n reference=%+v", res.Settled, ref.Settled)
	}
	if res.ProminenceSettled != 2 {
		t.Fatalf("prominence transitions = %d, want 2 (public met + lapsed; private excluded)", res.ProminenceSettled)
	}
	if res.MetTransitions.Met != 1 || res.MetTransitions.OwnSearchOnly != 1 || res.MetTransitions.NonSearch != 0 || res.MetTransitions.Unknown != 0 {
		t.Fatalf("met transitions = %+v, want one search-marked met transition only", res.MetTransitions)
	}
	if !reflect.DeepEqual(instrCommits, refCommits) {
		t.Fatalf("commit sequence differs:\n instrumented=%+v\n reference=%+v", instrCommits, refCommits)
	}
	if len(instrCommits) != len(res.Settled) {
		t.Fatalf("commit count = %d, want one per settlement (%d); instrumentation must not commit", len(instrCommits), len(res.Settled))
	}

	refSnap, err := refStore.Snapshot(ctx)
	if err != nil {
		t.Fatalf("reference Snapshot: %v", err)
	}
	instrSnap, err := instrStore.Snapshot(ctx)
	if err != nil {
		t.Fatalf("instrumented Snapshot: %v", err)
	}
	if !reflect.DeepEqual(refSnap.Settlements, instrSnap.Settlements) {
		t.Fatalf("persisted settlements differ:\n instrumented=%+v\n reference=%+v", instrSnap.Settlements, refSnap.Settlements)
	}
	// The fixture has no pre-settled prominence forecasts: the five measured
	// public forecasts are all pending in the pre-settle snapshot (private is
	// excluded), and the two public met+lapsed settlements happen during this
	// call as transitions, not as pre-settle Aggregate.Settled.
	if res.Aggregate.Forecasts != 5 || res.Aggregate.Settled != 0 {
		t.Fatalf("pre-settle aggregate denominators = forecasts %d settled %d, want 5/0 (transitions are separate)", res.Aggregate.Forecasts, res.Aggregate.Settled)
	}
}

func syntheticHighCardinalitySnapshot(stories, sourceCount int) *Snapshot {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities:      map[string]Entity{},
		Sources:       map[string]Source{},
		Events:        map[string]Event{},
		Backings:      map[string]Backing{},
		Citations:     map[string]Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]HorizonSettlement{},
		backingHashes: map[string]string{},
	}
	horizons := []int{1, 24, 168, 720}
	for i := 0; i < stories; i++ {
		doc := fmt.Sprintf("doc-hc-%04d", i)
		for r := 0; r < 2; r++ {
			id := fmt.Sprintf("wm:texture_rev:hc-%04d-%d", i, r)
			snap.Events[id] = Event{
				Envelope: EventEnvelope{
					ID: id, AuthorEntityID: NewsroomStoryEntityID(doc),
					Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
					InterventionMode: InterventionBaseline, CreatedAt: t0.Add(time.Duration(r) * time.Minute),
					JoinedEntities: []string{"doc:" + doc},
					TopicTags:      []string{"document:write", "doc:" + doc, fmt.Sprintf("version:v%d", r+1)},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: "texture_revision"}},
			}
		}
		for hi, h := range horizons {
			created := t0.Add(time.Duration(i%50) * time.Minute)
			horizon := created.Add(time.Duration(h) * time.Hour)
			evID := ProminenceForecastEventID(doc, fmt.Sprintf("rev-hc-%04d", i), h)
			tags := []string{
				ProminenceTopicTag, "doc:" + doc,
				fmt.Sprintf("%s%dh", prominenceHorizonTagPrefix, h), "tense:forecast",
			}
			switch (i + hi) % 4 {
			case 0:
				tags = append(tags, ProminenceValueProvenanceTagPrefix+ProminenceValueDeclared)
			case 1:
				tags = append(tags, ProminenceValueProvenanceTagPrefix+ProminenceValueDefault)
			case 2:
				// missing provenance: no tag
			case 3:
				tags = append(tags, ProminenceValueProvenanceTagPrefix+ProminenceValueDefault, ProminenceValueProvenanceTagPrefix+ProminenceValueDeclared)
			}
			ev := Event{
				Envelope: EventEnvelope{
					ID: evID, AuthorEntityID: NewsroomStoryEntityID(doc),
					Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
					InterventionMode: InterventionBaseline, CreatedAt: created, Horizon: horizon,
					GraceBuffer: 5 * time.Minute, JoinedEntities: []string{fmt.Sprintf("ent:hc-%04d", i)},
					TopicTags: tags,
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.5, Horizon: horizon, GraceBuffer: 5 * time.Minute, TargetKind: ProminenceTargetKind,
				}},
			}
			snap.Events[evID] = ev
			switch (i + hi) % 5 {
			case 0, 1:
				snap.Settlements[evID] = HorizonSettlement{
					ForecastEventID: evID, Horizon: horizon, GraceBuffer: 5 * time.Minute,
					SettledAt: horizon.Add(time.Hour), Verdict: VerdictMet, WitnessSourceID: "src:hc-00000",
				}
			case 2:
				snap.Settlements[evID] = HorizonSettlement{
					ForecastEventID: evID, Horizon: horizon, GraceBuffer: 5 * time.Minute,
					SettledAt: horizon.Add(time.Hour), Verdict: VerdictLapsed,
				}
			case 3:
				// pending
			case 4:
				supID := ProminenceForecastEventID(doc, fmt.Sprintf("rev-hc-sup-%04d", i), h)
				sup := ev
				sup.Envelope.ID = supID
				sup.Envelope.CreatedAt = created.Add(time.Minute)
				sup.Envelope.Horizon = sup.Envelope.CreatedAt.Add(time.Duration(h) * time.Hour)
				sup.Envelope.Span = TimeSpan{Start: sup.Envelope.CreatedAt, End: sup.Envelope.Horizon}
				sup.Envelope.SupersedesEventID = evID
				sup.Envelope.TopicTags = append([]string(nil), tags...)
				sup.Payload = &EventPayload{Claim: &ClaimSpec{
					Probability: 0.5, Horizon: sup.Envelope.Horizon, GraceBuffer: 5 * time.Minute, TargetKind: ProminenceTargetKind,
				}}
				snap.Events[supID] = sup
				snap.Supersessions[evID] = supID
			}
		}
	}
	for i := 0; i < 1200; i++ {
		id := fmt.Sprintf("noise:event:%05d", i)
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, Tense: TenseNowcast,
				BackingKind: BackingSources, InterventionMode: InterventionBaseline, CreatedAt: t0,
				JoinedEntities: []string{"ent:noise"},
			},
		}
	}
	for s := 0; s < sourceCount; s++ {
		srcID := fmt.Sprintf("src:hc-%05d", s)
		ent := fmt.Sprintf("ent:hc-%04d", s%stories)
		snap.Sources[srcID] = Source{
			ID: srcID, ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:" + srcID,
			OriginPublisher: "outlet.example", Mentions: []string{ent},
			Metadata: map[string]string{"search_discovered": "true"},
		}
		snap.Backings[srcID] = Backing{SourceID: srcID, EventID: fmt.Sprintf("ev:out:hc-%05d", s), AttachedAt: t0.Add(10 * time.Minute)}
	}
	return snap
}

type measuredSweepWork struct {
	Events    int
	Forecasts int
}

func measurementWorkForSnapshot(t *testing.T, snap *Snapshot) (ProminenceSweepAggregate, measuredSweepWork) {
	t.Helper()
	evIDs := make([]string, 0, len(snap.Events))
	for id := range snap.Events {
		evIDs = append(evIDs, id)
	}
	sort.Strings(evIDs)
	builder := newProminenceSweepBuilder(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))
	for _, id := range evIDs {
		builder.observeEvent(snap, snap.Events[id])
	}
	agg := builder.finish()
	return agg, measuredSweepWork{Events: builder.eventsObserved, Forecasts: builder.forecasts}
}

func TestProminenceSweepWorkBoundedOnSyntheticHighCardinalitySnapshots(t *testing.T) {
	const stories = 250
	small := syntheticHighCardinalitySnapshot(stories, 16)
	large := syntheticHighCardinalitySnapshot(stories, 4000)
	if len(large.Sources) != 4000 || len(large.Backings) != 4000 {
		t.Fatalf("large synthetic snapshot = %d sources/%d backings, want 4000 each", len(large.Sources), len(large.Backings))
	}

	sourceLess := *large
	sourceLess.Sources = nil
	sourceLess.Backings = nil
	aggSmall, workSmall := measurementWorkForSnapshot(t, small)
	aggLarge, workLarge := measurementWorkForSnapshot(t, large)
	aggNil, workNil := measurementWorkForSnapshot(t, &sourceLess)
	expectedEvents := len(large.Events)
	expectedForecasts := 0
	expectedMet := 0
	for id, ev := range large.Events {
		if ev.Envelope.Stroke != StrokeForecast || !IsProminenceEvent(ev) || IsOwnerPrivateEvent(ev) || ev.Envelope.Sealed {
			continue
		}
		expectedForecasts++
		if st, ok := large.Settlements[id]; ok && st.Verdict == VerdictMet {
			expectedMet++
		}
	}
	if workLarge.Events != expectedEvents {
		t.Fatalf("events observed = %d, want %d (one pass borrowed from existing loop)", workLarge.Events, expectedEvents)
	}
	if workLarge.Forecasts != expectedForecasts {
		t.Fatalf("forecasts counted = %d, want %d", workLarge.Forecasts, expectedForecasts)
	}
	if workLarge.Events+workLarge.Forecasts > expectedEvents+expectedForecasts {
		t.Fatalf("added work exceeds deterministic bound: %+v", workLarge)
	}
	if workSmall != workLarge || workNil != workLarge {
		t.Fatalf("work depends on source cardinality: 16 sources=%+v 4000 sources=%+v nil sources=%+v", workSmall, workLarge, workNil)
	}
	if !reflect.DeepEqual(aggSmall, aggLarge) || !reflect.DeepEqual(aggNil, aggLarge) {
		t.Fatalf("aggregate depends on unrelated source cardinality:\n 16=%+v\n 4000=%+v\n nil=%+v", aggSmall, aggLarge, aggNil)
	}
	total := 0
	settled := 0
	met := 0
	for _, h := range aggLarge.Horizons {
		if h.Total != h.Pending.Total+h.Met.Total+h.Lapsed.Total+h.Superseded.Total {
			t.Fatalf("horizon %dh status partition mismatch: %+v", h.HorizonHours, h)
		}
		total += h.Total
		settled += h.Met.Total + h.Lapsed.Total
		met += h.Met.Total
		if h.Met.Total != h.MetWitness.Unknown {
			t.Fatalf("horizon %dh met=%d witness unknown=%d, want all met witness unknown without extra source scan", h.HorizonHours, h.Met.Total, h.MetWitness.Unknown)
		}
		if h.MetWitness.OwnSearchOnly != 0 || h.MetWitness.NonSearch != 0 {
			t.Fatalf("horizon %dh unsupported historical witness class: %+v", h.HorizonHours, h.MetWitness)
		}
	}
	if total != expectedForecasts || aggLarge.Forecasts != expectedForecasts || met != expectedMet {
		t.Fatalf("aggregate total/forecasts/met = %d/%d/%d, want %d/%d/%d", total, aggLarge.Forecasts, met, expectedForecasts, expectedForecasts, expectedMet)
	}
	if settled != aggLarge.Settled {
		t.Fatalf("settled = %d, want %d", aggLarge.Settled, settled)
	}
	if aggLarge.ObservedTextureStories != stories {
		t.Fatalf("observed texture stories = %d, want %d", aggLarge.ObservedTextureStories, stories)
	}
}
