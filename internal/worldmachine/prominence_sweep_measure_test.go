package worldmachine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list (written before the counter and provenance tags):
//  1. A 0.5 probability is counted as a default even when provenance is declared, missing or unknown.
//  2. A default/missing/unknown event is inferred from its numeric value instead of its emitted tag.
//  3. Superseded unsettled, pending, met and lapsed overlap or omit a forecast; per-horizon sums do not equal forecasts.
//  4. A settlement made during this sweep is counted twice (as pending in the snapshot and as a transition).
//  5. A non-prominence settlement is reported as a prominence transition.
//  6. Mixed or incomplete witness provenance is called independent or own-search-only instead of unknown.
//  7. Observed texture stories, forecast stories and covered stories use one denominator instead of three.
//  8. New-story coverage is shown as zero before any tagged forecast is observed.
//  9. An owner-private forecast or story enters the aggregate or the log line contains an ID, text or entity.

func sweepMeasureStoryRevision(t *testing.T, wm *worldmachine.Store, revID, docID string, createdAt time.Time, extraTags ...string) {
	t.Helper()
	tags := []string{"document:write", "doc:" + docID}
	tags = append(tags, extraTags...)
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:" + revID,
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID(docID),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        createdAt,
			JoinedEntities:   []string{"doc:" + docID, "ent:" + docID},
			TopicTags:        tags,
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision"}},
	}
	if err := wm.Call(context.Background(), ev); err != nil {
		t.Fatalf("Call story revision %s: %v", revID, err)
	}
}

func sweepMeasureForecast(t *testing.T, wm *worldmachine.Store, docID, revKey, entity string, createdAt time.Time, horizonHours int, probability float64, provenance string, supersede bool, extraTags ...string) worldmachine.Event {
	t.Helper()
	evs, err := worldmachine.RecordStoryProminenceForecasts(context.Background(), wm, worldmachine.StoryProminenceInput{
		StoryDocID:        docID,
		RevisionKey:       revKey,
		AuthorEntityID:    worldmachine.NewsroomStoryEntityID(docID),
		TopicalEntities:   []string{entity},
		TopicTags:         extraTags,
		CreatedAt:         createdAt,
		GraceBuffer:       5 * time.Minute,
		ValueProvenance:   provenance,
		SupersedePrevious: supersede,
		Items: []worldmachine.ProminenceForecastItem{{
			HorizonHours: horizonHours,
			Probability:  probability,
			Tense:        worldmachine.TenseForecast,
		}},
	})
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts(%s/%s): %v", docID, revKey, err)
	}
	if len(evs) != 1 {
		t.Fatalf("RecordStoryProminenceForecasts(%s/%s) returned %d events, want 1", docID, revKey, len(evs))
	}
	return evs[0]
}

func sweepMeasureHorizon(t *testing.T, agg worldmachine.ProminenceSweepAggregate, hours int) worldmachine.ProminenceHorizonAggregate {
	t.Helper()
	for _, h := range agg.Horizons {
		if h.HorizonHours == hours {
			return h
		}
	}
	t.Fatalf("horizon %dh absent from aggregate %+v", hours, agg.Horizons)
	return worldmachine.ProminenceHorizonAggregate{}
}

func sweepMeasureAssertPartition(t *testing.T, agg worldmachine.ProminenceSweepAggregate) {
	t.Helper()
	if agg.Scope != worldmachine.ProminenceSweepScopePreSettle {
		t.Fatalf("aggregate scope = %q, want %q", agg.Scope, worldmachine.ProminenceSweepScopePreSettle)
	}
	forecasts := 0
	settled := 0
	for _, h := range agg.Horizons {
		status := h.Pending.Total + h.Met.Total + h.Lapsed.Total + h.Superseded.Total
		if status != h.Total {
			t.Fatalf("horizon %dh status sum = %d, want total %d", h.HorizonHours, status, h.Total)
		}
		for _, c := range []worldmachine.ProminenceStatusCounts{h.Pending, h.Met, h.Lapsed, h.Superseded} {
			prov := c.Declared + c.Default + c.Missing + c.Unknown
			if c.Total != prov {
				t.Fatalf("horizon %dh status provenance %+v sums to %d, want %d", h.HorizonHours, c, prov, c.Total)
			}
		}
		forecasts += h.Total
		settled += h.Met.Total + h.Lapsed.Total
	}
	if forecasts != agg.Forecasts || settled != agg.Settled {
		t.Fatalf("aggregate forecasts/settled = %d/%d, want %d/%d", agg.Forecasts, agg.Settled, forecasts, settled)
	}
}

func TestProminenceSweepAggregateProvenanceFromTagsOnly(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	// The same 0.5 value must land in four different provenance buckets only
	// by its emitted tag; none may be inferred from the probability.
	sweepMeasureForecast(t, wm, "doc-prov-declared", "rev-1", "ent:prov", t0, 24, 0.5, worldmachine.ProminenceValueDeclared, false)
	sweepMeasureForecast(t, wm, "doc-prov-default", "rev-1", "ent:prov", t0, 24, 0.5, worldmachine.ProminenceValueDefault, false)
	sweepMeasureForecast(t, wm, "doc-prov-missing", "rev-1", "ent:prov", t0, 24, 0.5, "", false)
	sweepMeasureForecast(t, wm, "doc-prov-unknown", "rev-1", "ent:prov", t0, 24, 0.5, worldmachine.ProminenceValueDefault, false, worldmachine.ProminenceValueProvenanceTagPrefix+worldmachine.ProminenceValueDeclared)

	res, err := worldmachine.SettleDueForecasts(ctx, wm, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	sweepMeasureAssertPartition(t, res.Aggregate)
	h := sweepMeasureHorizon(t, res.Aggregate, 24)
	if h.Pending.Total != 4 || h.Met.Total != 0 || h.Lapsed.Total != 0 || h.Superseded.Total != 0 {
		t.Fatalf("24h statuses = %+v, want pending=4", h)
	}
	if h.Pending.Declared != 1 || h.Pending.Default != 1 || h.Pending.Missing != 1 || h.Pending.Unknown != 1 {
		t.Fatalf("24h provenance = %+v, want declared=1 default=1 missing=1 unknown=1", h.Pending)
	}

	cases := []struct {
		name string
		tags []string
		want string
	}{
		{"missing", nil, worldmachine.ProminenceValueMissing},
		{"declared", []string{worldmachine.ProminenceValueProvenanceTagPrefix + worldmachine.ProminenceValueDeclared}, worldmachine.ProminenceValueDeclared},
		{"default", []string{worldmachine.ProminenceValueProvenanceTagPrefix + worldmachine.ProminenceValueDefault}, worldmachine.ProminenceValueDefault},
		{"conflict", []string{worldmachine.ProminenceValueProvenanceTagPrefix + worldmachine.ProminenceValueDefault, worldmachine.ProminenceValueProvenanceTagPrefix + worldmachine.ProminenceValueDeclared}, worldmachine.ProminenceValueUnknown},
		{"unrecognised", []string{worldmachine.ProminenceValueProvenanceTagPrefix + "other"}, worldmachine.ProminenceValueUnknown},
	}
	for _, c := range cases {
		ev := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{TopicTags: c.tags},
			Payload:  &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, TargetKind: worldmachine.ProminenceTargetKind}},
		}
		if got := worldmachine.ProminenceValueProvenance(ev); got != c.want {
			t.Fatalf("%s provenance = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestProminenceSweepStatusPartitionsAndTransitionsAreSeparate(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	settleAt := t0.Add(2 * time.Hour)

	met := sweepMeasureForecast(t, wm, "doc-sweep-met", "rev-1", "ent:sweep-met", t0, 1, 0.7, worldmachine.ProminenceValueDeclared, false)
	lapsed := sweepMeasureForecast(t, wm, "doc-sweep-lapsed", "rev-1", "ent:sweep-lapsed", t0, 1, 0.5, worldmachine.ProminenceValueDefault, false)
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:sweep-met", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:sweep-met",
		OriginPublisher: "reuters.com", Mentions: []string{"ent:sweep-met"},
		Metadata: map[string]string{"search_discovered": "false"},
	}, "ev:out:sweep-met")
	if _, err := wm.SettleAtHorizon(ctx, met.Envelope.ID, settleAt); err != nil {
		t.Fatalf("SettleAtHorizon met: %v", err)
	}
	if _, err := wm.SettleAtHorizon(ctx, lapsed.Envelope.ID, settleAt); err != nil {
		t.Fatalf("SettleAtHorizon lapsed: %v", err)
	}

	// Due at settleAt but not yet settled: pre-settle pending, transitioned lapsed by this sweep.
	due := sweepMeasureForecast(t, wm, "doc-sweep-due", "rev-1", "ent:sweep-due", t0.Add(30*time.Minute), 1, 0.5, "", false)
	// Not due at settleAt or one minute later.
	sweepMeasureForecast(t, wm, "doc-sweep-pending", "rev-1", "ent:sweep-pending", t0.Add(90*time.Minute), 1, 0.5, worldmachine.ProminenceValueDeclared, false, worldmachine.ProminenceValueProvenanceTagPrefix+"other")
	// 24h superseded and its replacement pending.
	sweepMeasureForecast(t, wm, "doc-sweep-sup", "rev-1", "ent:sweep-sup", t0, 24, 0.5, worldmachine.ProminenceValueDefault, false)
	sweepMeasureForecast(t, wm, "doc-sweep-sup", "rev-2", "ent:sweep-sup", t0.Add(10*time.Minute), 24, 0.5, worldmachine.ProminenceValueDefault, true)
	// A non-prominence due forecast must settle too but not count in ProminenceSettled.
	general := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:sweep-general-due", AuthorEntityID: worldmachine.NewsroomFrontEntityID,
			Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
			BackingKind: worldmachine.BackingClaim, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: t0, Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute,
			JoinedEntities: []string{"ent:sweep-general"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: t0.Add(30 * time.Minute), GraceBuffer: 5 * time.Minute, TargetKind: "general"}},
	}
	if err := wm.Call(ctx, general); err != nil {
		t.Fatalf("Call general: %v", err)
	}

	res, err := worldmachine.SettleDueForecasts(ctx, wm, settleAt)
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	sweepMeasureAssertPartition(t, res.Aggregate)
	if res.ProminenceSettled != 1 || len(res.Settled) != 2 {
		t.Fatalf("transitions prominence=%d all=%d, want 1 and 2", res.ProminenceSettled, len(res.Settled))
	}
	h1 := sweepMeasureHorizon(t, res.Aggregate, 1)
	if h1.Pending.Total != 2 || h1.Met.Total != 1 || h1.Lapsed.Total != 1 || h1.Superseded.Total != 0 {
		t.Fatalf("1h statuses = %+v, want pending=2 met=1 lapsed=1 superseded=0", h1)
	}
	if h1.Pending.Missing != 1 || h1.Pending.Unknown != 1 || h1.Met.Declared != 1 || h1.Lapsed.Default != 1 {
		t.Fatalf("1h provenance = pending %+v met %+v lapsed %+v", h1.Pending, h1.Met, h1.Lapsed)
	}
	h24 := sweepMeasureHorizon(t, res.Aggregate, 24)
	if h24.Pending.Total != 1 || h24.Superseded.Total != 1 || h24.Pending.Default != 1 || h24.Superseded.Default != 1 {
		t.Fatalf("24h = %+v, want pending=1 superseded=1 both default", h24)
	}
	if got := worldmachine.ProminenceValueProvenance(due); got != worldmachine.ProminenceValueMissing {
		t.Fatalf("due provenance = %q, want missing", got)
	}

	// After the pass the transitioned forecast is in the settled bucket; no double count.
	res2, err := worldmachine.SettleDueForecasts(ctx, wm, settleAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("SettleDueForecasts second: %v", err)
	}
	sweepMeasureAssertPartition(t, res2.Aggregate)
	if res2.ProminenceSettled != 0 || len(res2.Settled) != 0 {
		t.Fatalf("second transitions = %d/%d, want 0/0", res2.ProminenceSettled, len(res2.Settled))
	}
	h1b := sweepMeasureHorizon(t, res2.Aggregate, 1)
	if h1b.Pending.Total != 1 || h1b.Met.Total != 1 || h1b.Lapsed.Total != 2 {
		t.Fatalf("1h after transitions = %+v, want pending=1 met=1 lapsed=2", h1b)
	}
	if res2.Aggregate.Settled != 3 {
		t.Fatalf("settled denominator = %d, want 3", res2.Aggregate.Settled)
	}
}

func TestProminenceSweepWitnessClassificationConservativelyHandlesMixedAndIncomplete(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	settleAt := t0.Add(2 * time.Hour)

	cases := []struct {
		doc     string
		entity  string
		sources []worldmachine.Source
	}{
		{
			doc: "doc-wit-search", entity: "ent:wit-search",
			sources: []worldmachine.Source{{
				ID: "src:wit-search", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:wit-search",
				OriginPublisher: "reuters.com", Mentions: []string{"ent:wit-search"},
				Metadata: map[string]string{"search_discovered": "true"},
			}},
		},
		{
			doc: "doc-wit-independent", entity: "ent:wit-independent",
			sources: []worldmachine.Source{{
				ID: "src:wit-independent", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:wit-independent",
				OriginPublisher: "reuters.com", Mentions: []string{"ent:wit-independent"},
				Metadata: map[string]string{"search_discovered": "false"},
			}},
		},
		{
			doc: "doc-wit-feed", entity: "ent:wit-feed",
			sources: []worldmachine.Source{{
				ID: "src:wit-feed", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:wit-feed",
				OriginPublisher: "apnews.com", Mentions: []string{"ent:wit-feed"},
				Metadata: map[string]string{"source_feed_id": "rss:reuters"},
			}},
		},
		{
			doc: "doc-wit-mixed", entity: "ent:wit-mixed",
			sources: []worldmachine.Source{
				{
					ID: "src:wit-mixed-search", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:wit-mixed-search",
					OriginPublisher: "reuters.com", Mentions: []string{"ent:wit-mixed"},
					Metadata: map[string]string{"search_discovered": "true"},
				},
				{
					ID: "src:wit-mixed-independent", ArrivedAt: t0.Add(20 * time.Minute), BodyRef: "cap:wit-mixed-independent",
					OriginPublisher: "apnews.com", Mentions: []string{"ent:wit-mixed"},
					Metadata: map[string]string{"search_discovered": "false"},
				},
			},
		},
		{
			doc: "doc-wit-legacy-read", entity: "ent:wit-legacy-read",
			sources: []worldmachine.Source{{
				ID: "src:wit-legacy-read", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:wit-legacy-read",
				OriginPublisher: "apnews.com", Mentions: []string{"ent:wit-legacy-read"},
				Metadata: map[string]string{"source_feed_id": "web:read"},
			}},
		},
		{
			doc: "doc-wit-unknown-flag", entity: "ent:wit-unknown-flag",
			sources: []worldmachine.Source{{
				ID: "src:wit-unknown-flag", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap:wit-unknown-flag",
				OriginPublisher: "apnews.com", Mentions: []string{"ent:wit-unknown-flag"},
				Metadata: map[string]string{"search_discovered": "true", "search_provenance_unknown": "true"},
			}},
		},
	}

	for _, c := range cases {
		fc := sweepMeasureForecast(t, wm, c.doc, "rev-1", c.entity, t0, 1, 0.7, worldmachine.ProminenceValueDeclared, false)
		for _, src := range c.sources {
			attachTestSource(t, wm, src, "ev:out:"+src.ID)
		}
		st, err := wm.SettleAtHorizon(ctx, fc.Envelope.ID, settleAt)
		if err != nil {
			t.Fatalf("SettleAtHorizon %s: %v", c.doc, err)
		}
		if st.Verdict != worldmachine.VerdictMet {
			t.Fatalf("%s verdict = %s, want met", c.doc, st.Verdict)
		}
	}

	res, err := worldmachine.SettleDueForecasts(ctx, wm, settleAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	sweepMeasureAssertPartition(t, res.Aggregate)
	h1 := sweepMeasureHorizon(t, res.Aggregate, 1)
	if h1.Met.Total != 6 || h1.Met.Declared != 6 {
		t.Fatalf("met/declared = %d/%d, want 6/6", h1.Met.Total, h1.Met.Declared)
	}
	// From only the stored settlement witness and no extra source traversal,
	// own-search-only and independent cannot be established for any met
	// forecast; every met outcome stays conservatively unknown even when its
	// source metadata is explicit search or explicitly non-search.
	if h1.MetWitness.OwnSearchOnly != 0 || h1.MetWitness.NonSearch != 0 || h1.MetWitness.Unknown != 6 {
		t.Fatalf("met witness = %+v, want own_search_only=0 non_search=0 unknown=6", h1.MetWitness)
	}
}

func TestProminenceSweepStoryDenominatorsAndNewCoverageOnlyWhenObservable(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	// Observed texture story documents (non-private, non-sealed Texture revision events).
	sweepMeasureStoryRevision(t, wm, "rev-old-missing", "doc-old-missing", t0)
	sweepMeasureStoryRevision(t, wm, "rev-old-declared", "doc-old-declared", t0)
	sweepMeasureStoryRevision(t, wm, "rev-between", "doc-between", t0.Add(7*time.Minute))
	sweepMeasureStoryRevision(t, wm, "rev-new-covered", "doc-new-covered", t0.Add(20*time.Minute))
	sweepMeasureStoryRevision(t, wm, "rev-new-uncovered", "doc-new-uncovered", t0.Add(30*time.Minute))
	sweepMeasureStoryRevision(t, wm, "rev-private", "doc-private", t0.Add(25*time.Minute), "owner_private:secret")

	// Forecasts: an untagged missing one must not set the new-story floor; the
	// earliest tagged forecast is the declared one at t0+10m. The private
	// forecast is excluded entirely.
	sweepMeasureForecast(t, wm, "doc-old-missing", "rev-1", "ent:coverage", t0.Add(5*time.Minute), 24, 0.5, "", false)
	sweepMeasureForecast(t, wm, "doc-old-declared", "rev-1", "ent:coverage", t0.Add(10*time.Minute), 24, 0.5, worldmachine.ProminenceValueDeclared, false)
	sweepMeasureForecast(t, wm, "doc-forecast-no-rev", "rev-1", "ent:coverage", t0.Add(15*time.Minute), 24, 0.5, worldmachine.ProminenceValueDeclared, false)
	sweepMeasureForecast(t, wm, "doc-new-covered", "rev-1", "ent:coverage", t0.Add(20*time.Minute), 24, 0.5, worldmachine.ProminenceValueDefault, false)
	privEvs, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID: "doc-private", RevisionKey: "rev-1", AuthorEntityID: worldmachine.NewsroomStoryEntityID("doc-private"),
		TopicalEntities: []string{"ent:coverage"}, ProvenanceLabels: []string{"owner_private:secret"},
		CreatedAt: t0.Add(2 * time.Minute), GraceBuffer: 5 * time.Minute, ValueProvenance: worldmachine.ProminenceValueDeclared,
		Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: 0.5, Tense: worldmachine.TenseForecast}},
	})
	if err != nil || len(privEvs) != 1 {
		t.Fatalf("private prominence: evs=%d err=%v", len(privEvs), err)
	}

	res, err := worldmachine.SettleDueForecasts(ctx, wm, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	agg := res.Aggregate
	sweepMeasureAssertPartition(t, agg)
	if agg.ObservedTextureStories != 5 {
		t.Fatalf("observed texture stories = %d, want 5", agg.ObservedTextureStories)
	}
	if agg.Forecasts != 4 || agg.Settled != 0 {
		t.Fatalf("forecasts/settled = %d/%d, want 4/0", agg.Forecasts, agg.Settled)
	}
	if agg.StoryDocsWithForecast != 4 || agg.CoveredStories != 3 {
		t.Fatalf("story forecast/covered = %d/%d, want 4/3", agg.StoryDocsWithForecast, agg.CoveredStories)
	}
	if !agg.NewStoryCoverageObservable || agg.NewStoryDocsObserved != 2 || agg.NewStoryDocsWithForecast != 1 {
		t.Fatalf("new-story coverage = observable=%v observed=%d forecast=%d, want true/2/1", agg.NewStoryCoverageObservable, agg.NewStoryDocsObserved, agg.NewStoryDocsWithForecast)
	}
	line := agg.LogLine(0, worldmachine.ProminenceMetTransitionWitness{})
	if strings.Contains(line, "\n") {
		t.Fatalf("log line contains newline: %q", line)
	}
	for _, want := range []string{
		"scope=" + worldmachine.ProminenceSweepScopePreSettle,
		"observed_texture_stories=5", "forecasts=4", "settled=0",
		"story_docs_with_forecast=4", "covered_stories=3",
		"new_story_coverage_observable=true", "new_stories_observed=2", "new_stories_with_forecast=1",
		"transitions_settled_this_call=0", "h24",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line missing %q: %s", want, line)
		}
	}
	for _, cannot := range []string{"doc-", "ent:", "owner_private", "secret", "rev-", "wm:"} {
		if strings.Contains(line, cannot) {
			t.Fatalf("log line leaked %q: %s", cannot, line)
		}
	}
}

func TestProminenceSweepNewStoryCoverageIsUnknownBeforeAnyTaggedForecast(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	sweepMeasureStoryRevision(t, wm, "rev-legacy", "doc-legacy", t0)
	sweepMeasureForecast(t, wm, "doc-legacy", "rev-1", "ent:legacy", t0.Add(5*time.Minute), 24, 0.5, "", false)

	res, err := worldmachine.SettleDueForecasts(ctx, wm, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	agg := res.Aggregate
	sweepMeasureAssertPartition(t, agg)
	if agg.ObservedTextureStories != 1 || agg.Forecasts != 1 {
		t.Fatalf("denominators = %d/%d, want 1/1", agg.ObservedTextureStories, agg.Forecasts)
	}
	if agg.NewStoryCoverageObservable {
		t.Fatalf("new-story coverage observable without any tagged forecast: %+v", agg)
	}
	line := agg.LogLine(0, worldmachine.ProminenceMetTransitionWitness{})
	for _, want := range []string{
		"new_story_coverage_observable=false",
		"new_stories_observed=unknown",
		"new_stories_with_forecast=unknown",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line missing %q: %s", want, line)
		}
	}
}
