package worldmachine_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func newTestWMStore(t *testing.T) *worldmachine.Store {
	t.Helper()
	og := objectgraph.NewMemoryStore()
	return worldmachine.NewStore(og, worldmachine.Scope{OwnerID: "owner-wm6", ComputerID: "comp-wm6"})
}

func attachTestSource(t *testing.T, wm *worldmachine.Store, src worldmachine.Source, evID string) {
	t.Helper()
	ctx := context.Background()
	if err := wm.Arrive(ctx, src); err != nil {
		t.Fatalf("Arrive(%s): %v", src.ID, err)
	}
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               evID,
			AuthorEntityID:   worldmachine.CaptureDeskEntityID,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingSources,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        src.ArrivedAt,
		},
	}
	if err := wm.OpenOutcomeEvent(ctx, ev); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) {
		t.Fatalf("OpenOutcomeEvent(%s): %v", evID, err)
	}
	if err := wm.Attach(ctx, src.ID, evID, worldmachine.CaptureDeskEntityID, src.ArrivedAt); err != nil {
		t.Fatalf("Attach(%s->%s): %v", src.ID, evID, err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func TestProminenceCheckStrictL4CountRangeAndSettlement(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// Record a multi-horizon prominence forecast with count range [2, 4] over 1h.
	// Includes a doc: entity in input that MUST be stripped so only topical entities join.
	evs, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID:      "doc-tsmc",
		RevisionKey:     "rev-1",
		AuthorEntityID:  worldmachine.NewsroomStoryEntityID("doc-tsmc"),
		TopicalEntities: []string{"doc:doc-tsmc", "desk:texture:doc-tsmc", "ent:tsmc", "ent:taiwan"},
		CreatedAt:       t0,
		GraceBuffer:     10 * time.Minute,
		Items: []worldmachine.ProminenceForecastItem{
			{
				HorizonHours: 1,
				Probability:  0.8,
				RangeMin:     floatPtr(2),
				RangeMax:     floatPtr(4),
				Tense:        worldmachine.TenseForecast,
				Summary:      "expect 2-4 follow-ups in 1h",
			},
			{
				HorizonHours: 24,
				Probability:  0.9,
				Tense:        worldmachine.TenseNowcast,
				Summary:      "high 24h prominence",
			},
			{
				HorizonHours: 168,
				Probability:  0.6,
				Tense:        worldmachine.TensePast,
				Summary:      "past week baseline",
			},
		},
	})
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts: %v", err)
	}
	if len(evs) != 3 {
		t.Fatalf("got %d events, want 3", len(evs))
	}
	fc1h := evs[0]
	for _, je := range fc1h.Envelope.JoinedEntities {
		if je == "doc:doc-tsmc" || je == "desk:texture:doc-tsmc" {
			t.Fatalf("non-topical entity %q leaked into prominence JoinedEntities", je)
		}
	}

	// Pre-call source (L4 violation: ArrivedAt == t0) must NOT count.
	attachTestSource(t, wm, worldmachine.Source{
		ID:              "src:pre",
		ArrivedAt:       t0,
		BodyRef:         "cap:pre",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"ent:tsmc"},
	}, "ev:out:pre")

	// Owner-private post-call source must NOT count.
	attachTestSource(t, wm, worldmachine.Source{
		ID:              "src:private",
		ArrivedAt:       t0.Add(10 * time.Minute),
		BodyRef:         "cap:private",
		OriginPublisher: "apnews.com",
		Mentions:        []string{"ent:tsmc"},
		Metadata:        map[string]string{"owner_private": "true"},
	}, "ev:out:priv")

	// Internal Choir desk source must NOT self-inflate prominence.
	attachTestSource(t, wm, worldmachine.Source{
		ID:           "src:internal",
		ArrivedAt:    t0.Add(15 * time.Minute),
		BodyRef:      "cap:internal",
		SourceDeskID: "desk:autopaper",
		Mentions:     []string{"ent:tsmc"},
	}, "ev:out:internal")

	// One genuine post-call external source (count=1, below RangeMin=2 -> LiveMet=false).
	attachTestSource(t, wm, worldmachine.Source{
		ID:              "src:post1",
		ArrivedAt:       t0.Add(20 * time.Minute),
		BodyRef:         "cap:post1",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"ent:tsmc"},
	}, "ev:out:post1")

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	chk, err := worldmachine.ProminenceCheck(snap, fc1h.Envelope.ID, t0.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("ProminenceCheck(1 source): %v", err)
	}
	if chk.ObservedCount != 1 || chk.LiveMet || chk.CountError != 1 {
		t.Fatalf("1 source check = %+v, want observed=1 live_met=false count_error=1", chk)
	}

	// Second genuine post-call external source (count=2, inside [2,4] -> LiveMet=true).
	attachTestSource(t, wm, worldmachine.Source{
		ID:              "src:post2",
		ArrivedAt:       t0.Add(40 * time.Minute),
		BodyRef:         "cap:post2",
		OriginPublisher: "apnews.com",
		Mentions:        []string{"ent:taiwan"},
	}, "ev:out:post2")

	snap, _ = wm.Snapshot(ctx)
	chk, err = worldmachine.ProminenceCheck(snap, fc1h.Envelope.ID, t0.Add(50*time.Minute))
	if err != nil {
		t.Fatalf("ProminenceCheck(2 sources): %v", err)
	}
	if chk.ObservedCount != 2 || !chk.LiveMet || chk.CountError != 0 {
		t.Fatalf("2 sources check = %+v, want observed=2 live_met=true count_error=0", chk)
	}
	if math.Abs(chk.BrierError-0.04) > 1e-9 {
		t.Fatalf("BrierError = %v, want 0.04 ((0.8-1)^2)", chk.BrierError)
	}

	// SettleAtHorizon must refuse before horizon + grace (1h + 10m).
	if _, err := wm.SettleAtHorizon(ctx, fc1h.Envelope.ID, t0.Add(70*time.Minute)); !errors.Is(err, worldmachine.ErrBeforeGrace) {
		t.Fatalf("SettleAtHorizon before grace = %v, want ErrBeforeGrace", err)
	}
	// Settle after grace -> VerdictMet locked forever.
	st, err := wm.SettleAtHorizon(ctx, fc1h.Envelope.ID, t0.Add(71*time.Minute))
	if err != nil {
		t.Fatalf("SettleAtHorizon after grace: %v", err)
	}
	if st.Verdict != worldmachine.VerdictMet {
		t.Fatalf("settled verdict = %s, want met", st.Verdict)
	}

	// Verify StoryProminenceScore computes a normalized score in (0, 1].
	snap, _ = wm.Snapshot(ctx)
	sum := worldmachine.StoryProminenceScore(snap, "doc-tsmc", t0.Add(72*time.Minute))
	if !sum.HasProminence || sum.Score <= 0 || sum.Score > 1 {
		t.Fatalf("StoryProminenceScore = %+v, want HasProminence=true score in (0,1]", sum)
	}
	if len(sum.Horizons) != 3 {
		t.Fatalf("StoryProminenceScore horizons = %d, want 3", len(sum.Horizons))
	}
}

func TestProminenceRejectsOnlyNonTopicalEntities(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	_, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID:      "doc-only-doc",
		RevisionKey:     "rev-1",
		AuthorEntityID:  worldmachine.NewsroomStoryEntityID("doc-only-doc"),
		TopicalEntities: []string{"doc:doc-only-doc", "desk:texture:doc-only-doc"},
		CreatedAt:       time.Now().UTC(),
		Items: []worldmachine.ProminenceForecastItem{
			{HorizonHours: 1, Probability: 0.5},
		},
	})
	if !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput when no topical entities remain, got %v", err)
	}
}

func TestSettleDueForecastsPreservesLaneCIAndUsesProminenceCheck(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// 1. Prominence forecast requiring >= 3 sources over 1h; only 1 arrives -> must settle LAPSED via ProminenceCheck!
	promEvs, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID:      "doc-sweep",
		RevisionKey:     "rev-1",
		AuthorEntityID:  worldmachine.NewsroomStoryEntityID("doc-sweep"),
		TopicalEntities: []string{"ent:grid"},
		CreatedAt:       t0,
		GraceBuffer:     5 * time.Minute,
		Items: []worldmachine.ProminenceForecastItem{
			{HorizonHours: 1, Probability: 0.7, RangeMin: floatPtr(3)},
		},
	})
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts: %v", err)
	}
	attachTestSource(t, wm, worldmachine.Source{
		ID:              "src:grid1",
		ArrivedAt:       t0.Add(15 * time.Minute),
		BodyRef:         "cap:grid1",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"ent:grid"},
	}, "ev:out:grid1")

	// 2. General forecast (non-prominence) on ent:grid -> 1 source arrives -> settles MET via CheckForecast.
	genFC := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "fc:general:1",
			AuthorEntityID:   worldmachine.NewsroomFrontEntityID,
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			Horizon:          t0.Add(time.Hour),
			GraceBuffer:      5 * time.Minute,
			JoinedEntities:   []string{"ent:grid"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.6,
				Horizon:     t0.Add(time.Hour),
				GraceBuffer: 5 * time.Minute,
				TargetKind:  "general",
			},
		},
	}
	if err := wm.Call(ctx, genFC); err != nil {
		t.Fatalf("Call general: %v", err)
	}

	// 3. Lane-CI specialized forecast -> must be SKIPPED by generic SettleDueForecasts.
	laneFC := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "fc:laneci:1",
			AuthorEntityID:   "desk:choir-software",
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			Horizon:          t0.Add(time.Hour),
			GraceBuffer:      5 * time.Minute,
			JoinedEntities:   []string{"gate:check-entries"},
			TopicTags:        []string{"lane-ci"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.5,
				Horizon:     t0.Add(time.Hour),
				GraceBuffer: 5 * time.Minute,
				TargetKind:  "lane_ci_failure",
			},
		},
	}
	if err := wm.Call(ctx, laneFC); err != nil {
		t.Fatalf("Call laneFC: %v", err)
	}

	// 4. Sealed forecast -> must be SKIPPED by generic SettleDueForecasts.
	sealedFC := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "fc:sealed:1",
			AuthorEntityID:   worldmachine.NewsroomFrontEntityID,
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			Horizon:          t0.Add(time.Hour),
			GraceBuffer:      5 * time.Minute,
			JoinedEntities:   []string{"ent:grid"},
			Sealed:           true,
			PayloadDigest:    "sha256:deadbeef",
		},
	}
	if err := wm.Call(ctx, sealedFC); err != nil {
		t.Fatalf("Call sealedFC: %v", err)
	}

	res, err := worldmachine.SettleDueForecasts(ctx, wm, t0.Add(66*time.Minute))
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	if len(res.Settled) != 2 {
		t.Fatalf("settled %d forecasts (%+v), want 2", len(res.Settled), res)
	}

	snap, _ := wm.Snapshot(ctx)
	if st, ok := snap.Settlements[promEvs[0].Envelope.ID]; !ok || st.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("prominence settlement = %+v (ok=%v), want lapsed (1 < RangeMin 3)", st, ok)
	}
	if st, ok := snap.Settlements[genFC.Envelope.ID]; !ok || st.Verdict != worldmachine.VerdictMet {
		t.Fatalf("general settlement = %+v (ok=%v), want met", st, ok)
	}
	if _, ok := snap.Settlements[laneFC.Envelope.ID]; ok {
		t.Fatalf("lane-CI specialized forecast was settled by generic sweep")
	}
	if _, ok := snap.Settlements[sealedFC.Envelope.ID]; ok {
		t.Fatalf("sealed forecast was settled by generic sweep")
	}
}

func TestCitedByLazyStackingAndStoryRelatedPredictions(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)

	// Old story A on ent:grid, ent:ercot.
	storyA := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-a1",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-a"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			JoinedEntities:   []string{"doc:doc-a", worldmachine.NewsroomStoryEntityID("doc-a"), "ent:grid", "ent:ercot"},
			TopicTags:        []string{"document:write", "doc:doc-a"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "Texas grid reserve drop"},
		},
	}
	if err := wm.Call(ctx, storyA); err != nil {
		t.Fatalf("Call storyA: %v", err)
	}

	// Overlapping story B on ent:grid that later transcludes story A.
	storyB := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-b1",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-b"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(time.Hour),
			JoinedEntities:   []string{"doc:doc-b", worldmachine.NewsroomStoryEntityID("doc-b"), "ent:grid"},
			TopicTags:        []string{"document:write", "doc:doc-b"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "Wholesale power spike follows ERCOT alert"},
		},
	}
	if err := wm.Call(ctx, storyB); err != nil {
		t.Fatalf("Call storyB: %v", err)
	}

	// Owner-private story C that cites A — MUST be excluded from CitedBy and RelatedStories!
	storyPrivate := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-priv",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-priv"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(2 * time.Hour),
			JoinedEntities:   []string{"doc:doc-priv", "ent:grid"},
			TopicTags:        []string{"document:write", "owner_private:doc"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "private note"},
		},
	}
	if err := wm.Call(ctx, storyPrivate); err != nil {
		t.Fatalf("Call storyPrivate: %v", err)
	}

	// Beat forecast bearing on ent:grid (retrievable prediction).
	beatFC := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "fc:beat:energy:1",
			AuthorEntityID:   worldmachine.NewsroomBeatEntityID("energy"),
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(30 * time.Minute),
			Horizon:          t0.Add(24 * time.Hour),
			JoinedEntities:   []string{"ent:grid", "ent:ercot"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.75,
				Horizon:     t0.Add(24 * time.Hour),
				TargetKind:  worldmachine.ProminenceTargetKind,
				Summary:     "ERCOT emergency appeal likely within 24h",
			},
		},
	}
	if err := wm.Call(ctx, beatFC); err != nil {
		t.Fatalf("Call beatFC: %v", err)
	}

	// Late citation from story B to story A stacks lazily (Cite never wakes A).
	if err := wm.Cite(ctx, worldmachine.Citation{
		FromEventID:    storyB.Envelope.ID,
		ToEventID:      storyA.Envelope.ID,
		Kind:           worldmachine.CiteTranscludes,
		CreatedAt:      t0.Add(time.Hour),
		AuthorEntityID: storyB.Envelope.AuthorEntityID,
	}); err != nil {
		t.Fatalf("Cite B->A: %v", err)
	}
	if err := wm.Cite(ctx, worldmachine.Citation{
		FromEventID:    storyPrivate.Envelope.ID,
		ToEventID:      storyA.Envelope.ID,
		Kind:           worldmachine.CiteTranscludes,
		CreatedAt:      t0.Add(2 * time.Hour),
		AuthorEntityID: storyPrivate.Envelope.AuthorEntityID,
	}); err != nil {
		t.Fatalf("Cite priv->A: %v", err)
	}

	// Capture outcome cited with CiteSupports by story A.
	attachTestSource(t, wm, worldmachine.Source{
		ID:              "capture:cap-1",
		ArrivedAt:       t0.Add(-10 * time.Minute),
		BodyRef:         "cap:1",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"ent:grid"},
	}, worldmachine.CaptureOutcomeEventID("cap-1"))
	if err := wm.Cite(ctx, worldmachine.Citation{
		FromEventID:    storyA.Envelope.ID,
		ToEventID:      worldmachine.CaptureOutcomeEventID("cap-1"),
		Kind:           worldmachine.CiteSupports,
		CreatedAt:      t0,
		AuthorEntityID: storyA.Envelope.AuthorEntityID,
	}); err != nil {
		t.Fatalf("Cite A->cap1: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	// CitedBy on story A returns ONLY story B (owner-private story C excluded).
	cites := worldmachine.CitedBy(snap, storyA.Envelope.ID, []string{worldmachine.CiteTranscludes})
	if len(cites) != 1 || cites[0].FromEventID != storyB.Envelope.ID {
		t.Fatalf("CitedBy(A) = %+v, want only story B", cites)
	}

	// UnderlyingOutlets on story B traverses CiteTranscludes -> A -> CiteSupports -> cap-1 -> reuters.com!
	uo := worldmachine.UnderlyingOutlets(snap, storyB.Envelope.ID)
	if len(uo.Outlets) != 1 || uo.Outlets[0] != "reuters.com" {
		t.Fatalf("UnderlyingOutlets(B) = %+v, want [reuters.com]", uo)
	}

	// StoryRelatedAndPredictions on story A returns story B (cited_by) and beatFC (prediction), excluding storyPrivate.
	rel, preds := worldmachine.StoryRelatedAndPredictions(snap, "doc-a", nil, 10, 10)
	if len(rel) != 1 || rel[0].DocID != "doc-b" || rel[0].Relation != "cited_by" {
		t.Fatalf("RelatedStories(doc-a) = %+v, want [doc-b cited_by]", rel)
	}
	if len(preds) != 1 || preds[0].EventID != beatFC.Envelope.ID {
		t.Fatalf("Predictions(doc-a) = %+v, want [fc:beat:energy:1]", preds)
	}

	// SelfCitationStats excludes private citation: 1 transclude (B->A), 1 capture cite (A->cap-1), ratio 0.5.
	stats := worldmachine.ComputeSelfCitationStats(snap)
	if stats.TranscludeCount != 1 || stats.CaptureCiteCount != 1 || math.Abs(stats.SelfCitationRatio-0.5) > 1e-9 {
		t.Fatalf("SelfCitationStats = %+v, want transclude=1 capture=1 ratio=0.5", stats)
	}
}

// Seat 2 regression: owner-private sources and owner-private events MUST be
// excluded from UnderlyingOutlets so private material never counts toward Law L9
// corroboration or leaks into publication hold messages.
func TestUnderlyingOutletsExcludesOwnerPrivateSourcesAndEvents(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 16, 14, 30, 0, 0, time.UTC)

	attachTestSource(t, wm, worldmachine.Source{
		ID:              "capture:cap-pub",
		ArrivedAt:       t0,
		BodyRef:         "cap:pub",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"ent:grid"},
	}, worldmachine.CaptureOutcomeEventID("cap-pub"))

	attachTestSource(t, wm, worldmachine.Source{
		ID:              "capture:cap-priv",
		ArrivedAt:       t0.Add(time.Minute),
		BodyRef:         "cap:priv",
		OriginPublisher: "secret-outlet.example",
		Mentions:        []string{"ent:grid"},
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": worldmachine.OwnerPrivateCaptureLabel,
		},
	}, worldmachine.CaptureOutcomeEventID("cap-priv"))

	storyEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-mix",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-mix"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(2 * time.Minute),
			JoinedEntities:   []string{"doc:doc-mix", "ent:grid"},
			TopicTags:        []string{"document:write", "doc:doc-mix"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision"}},
	}
	if err := wm.Call(ctx, storyEv); err != nil {
		t.Fatalf("Call storyEv: %v", err)
	}
	for _, target := range []string{worldmachine.CaptureOutcomeEventID("cap-pub"), worldmachine.CaptureOutcomeEventID("cap-priv")} {
		if err := wm.Cite(ctx, worldmachine.Citation{
			FromEventID:    storyEv.Envelope.ID,
			ToEventID:      target,
			Kind:           worldmachine.CiteSupports,
			CreatedAt:      t0.Add(3 * time.Minute),
			AuthorEntityID: storyEv.Envelope.AuthorEntityID,
		}); err != nil {
			t.Fatalf("Cite %s: %v", target, err)
		}
	}

	// Owner-private story event (via Envelope.ProvenanceLabels) citing cap-pub.
	privStoryEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-priv-env",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-priv-env"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(2 * time.Minute),
			JoinedEntities:   []string{"doc:doc-priv-env", "ent:grid"},
			TopicTags:        []string{"document:write", "doc:doc-priv-env"},
			ProvenanceLabels: []string{"owner_private:mail"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision"}},
	}
	if err := wm.Call(ctx, privStoryEv); err != nil {
		t.Fatalf("Call privStoryEv: %v", err)
	}
	if err := wm.Cite(ctx, worldmachine.Citation{
		FromEventID:    privStoryEv.Envelope.ID,
		ToEventID:      worldmachine.CaptureOutcomeEventID("cap-pub"),
		Kind:           worldmachine.CiteSupports,
		CreatedAt:      t0.Add(3 * time.Minute),
		AuthorEntityID: privStoryEv.Envelope.AuthorEntityID,
	}); err != nil {
		t.Fatalf("Cite priv->pub: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	uo := worldmachine.UnderlyingOutlets(snap, storyEv.Envelope.ID)
	if len(uo.Outlets) != 1 || uo.Outlets[0] != "reuters.com" {
		t.Fatalf("UnderlyingOutlets(storyEv) = %+v, want only [reuters.com] (owner-private source excluded)", uo)
	}
	uoPriv := worldmachine.UnderlyingOutlets(snap, privStoryEv.Envelope.ID)
	if len(uoPriv.Outlets) != 0 {
		t.Fatalf("UnderlyingOutlets(privStoryEv) = %+v, want empty for owner-private event", uoPriv)
	}
}

// Seat 2 B2 regression: ProvenanceLabels on Texture revision and prominence
// events propagate through StoryRelatedAndPredictions (zero taint laundering),
// while owner_private:* events are excluded from StoryRelatedAndPredictions,
// CitedBy, StoryProminenceScore, and TopStoryProminence.
func TestProminenceAndRelatedPropagateIFCProvenanceAndExcludeOwnerPrivate(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	t0 := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	// Target story A.
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-ifc-a",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-ifc-a"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			JoinedEntities:   []string{"doc:doc-ifc-a", "ent:chip"},
			TopicTags:        []string{"document:write", "doc:doc-ifc-a"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Story A"}},
	}); err != nil {
		t.Fatalf("Call A: %v", err)
	}

	// Overlapping non-private tainted story B with custom taint label.
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-ifc-b",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-ifc-b"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(time.Minute),
			JoinedEntities:   []string{"doc:doc-ifc-b", "ent:chip"},
			TopicTags:        []string{"document:write", "doc:doc-ifc-b"},
			ProvenanceLabels: []string{"publisher:partner_feed"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Partner-tainted story B"}},
	}); err != nil {
		t.Fatalf("Call B: %v", err)
	}
	if _, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID:       "doc-ifc-b",
		RevisionKey:      "rev-ifc-b",
		AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-ifc-b"),
		TopicalEntities:  []string{"ent:chip"},
		ProvenanceLabels: []string{"publisher:partner_feed"},
		CreatedAt:        t0.Add(time.Minute),
		Items:            []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: 0.8, Summary: "Partner prominence"}},
	}); err != nil {
		t.Fatalf("RecordStoryProminenceForecasts B: %v", err)
	}

	// Owner-private story C + prominence forecast via ProvenanceLabels.
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "wm:texture_rev:rev-ifc-priv",
			AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-ifc-priv"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(2 * time.Minute),
			JoinedEntities:   []string{"doc:doc-ifc-priv", "ent:chip"},
			TopicTags:        []string{"document:write", "doc:doc-ifc-priv"},
			ProvenanceLabels: []string{"owner_private:email"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "PRIVATE EMAIL SECRET"}},
	}); err != nil {
		t.Fatalf("Call priv: %v", err)
	}
	privPromEvs, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID:       "doc-ifc-priv",
		RevisionKey:      "rev-ifc-priv",
		AuthorEntityID:   worldmachine.NewsroomStoryEntityID("doc-ifc-priv"),
		TopicalEntities:  []string{"ent:chip"},
		ProvenanceLabels: []string{"owner_private:email"},
		CreatedAt:        t0.Add(2 * time.Minute),
		Items:            []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: 0.99, Summary: "PRIVATE PROMINENCE SECRET"}},
	})
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts priv: %v", err)
	}
	if !worldmachine.IsOwnerPrivateEvent(privPromEvs[0]) {
		t.Fatalf("private prominence event not detected by IsOwnerPrivateEvent: %+v", privPromEvs[0].Envelope)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	// Owner-private story must have zero prominence score and not appear in TopStoryProminence.
	if psum := worldmachine.StoryProminenceScore(snap, "doc-ifc-priv", t0.Add(time.Hour)); psum.HasProminence {
		t.Fatalf("owner-private story must be excluded from StoryProminenceScore: %+v", psum)
	}
	for _, top := range worldmachine.TopStoryProminence(snap, t0.Add(time.Hour), 10) {
		if top.StoryDocID == "doc-ifc-priv" {
			t.Fatalf("owner-private story leaked into TopStoryProminence: %+v", top)
		}
	}

	// Related stories & predictions on doc-ifc-a exclude doc-ifc-priv AND propagate publisher:partner_feed.
	rel, preds := worldmachine.StoryRelatedAndPredictions(snap, "doc-ifc-a", nil, 10, 10)
	if len(rel) != 1 || rel[0].DocID != "doc-ifc-b" {
		t.Fatalf("related = %+v, want only doc-ifc-b", rel)
	}
	hasLabel := func(labels []string, want string) bool {
		for _, l := range labels {
			if l == want {
				return true
			}
		}
		return false
	}
	if !hasLabel(rel[0].ProvenanceLabels, "publisher:partner_feed") || !hasLabel(rel[0].ProvenanceLabels, worldmachine.WorldUntrustedLabel) {
		t.Fatalf("related ProvenanceLabels = %v, want publisher:partner_feed + world_untrusted", rel[0].ProvenanceLabels)
	}
	if len(preds) != 1 || preds[0].EventID != worldmachine.ProminenceForecastEventID("doc-ifc-b", "rev-ifc-b", 24) {
		t.Fatalf("predictions = %+v, want only doc-ifc-b prominence", preds)
	}
	if !hasLabel(preds[0].ProvenanceLabels, "publisher:partner_feed") || !hasLabel(preds[0].ProvenanceLabels, worldmachine.WorldUntrustedLabel) {
		t.Fatalf("prediction ProvenanceLabels = %v, want publisher:partner_feed + world_untrusted", preds[0].ProvenanceLabels)
	}
}

func TestContextCitationHasNoCorroborationOrCredit(t *testing.T) {
	ctx := context.Background()
	wm := newTestWMStore(t)
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	for _, id := range []string{"background", "current"} {
		ev := worldmachine.Event{Envelope: worldmachine.EventEnvelope{
			ID: "wm:texture_rev:" + id, AuthorEntityID: worldmachine.NewsroomStoryEntityID(id),
			Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim, InterventionMode: worldmachine.InterventionBaseline, CreatedAt: at, JoinedEntities: []string{"ent:grid"}},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: id}}}
		if err := wm.Call(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	c := worldmachine.Citation{FromEventID: "wm:texture_rev:current", ToEventID: "wm:texture_rev:background", AuthorEntityID: worldmachine.NewsroomStoryEntityID("current"), Kind: worldmachine.CiteContext, CreatedAt: at}
	if err := wm.Cite(ctx, c); err != nil {
		t.Fatal(err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(worldmachine.CitedBy(snap, c.ToEventID, []string{worldmachine.CiteContext})) != 1 {
		t.Fatal("context pin missing")
	}
	if len(worldmachine.CitedBy(snap, c.ToEventID, []string{worldmachine.CiteTranscludes, worldmachine.CiteDefault, worldmachine.CitePrediction})) != 0 || worldmachine.ComputeSelfCitationStats(snap).TotalContentCites != 0 {
		t.Fatal("context earned citation credit")
	}
	for _, id := range worldmachine.UnderlyingOutlets(snap, c.FromEventID).VisitedEvents {
		if id == c.ToEventID {
			t.Fatal("context propagated backing")
		}
	}
	c.Kind = worldmachine.CiteTranscludes
	if err := wm.Cite(ctx, c); !errors.Is(err, worldmachine.ErrAlreadyExists) {
		t.Fatalf("retyped immutable pair: %v", err)
	}
}
