package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func newTestNewsroomStore(t *testing.T) *Store {
	t.Helper()
	og := objectgraph.NewMemoryStore()
	return NewStore(og, Scope{OwnerID: "owner-newsroom", ComputerID: "comp-paper"})
}

func TestNewsroomSlugValidationAndIdempotentBootstrap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// Invalid slugs must be refused.
	for _, bad := range []string{"", "   ", "/", "/energy", "energy/", "energy//grid", "../escape", "front", "offbeats", "a/b/c/d/e", strings.Repeat("a", 100)} {
		if _, err := NormalizeBeatSlug(bad); err == nil {
			t.Fatalf("NormalizeBeatSlug(%q) succeeded, want error", bad)
		}
	}

	// Valid top-level and nested sub-beat slugs normalize cleanly.
	if got, err := NormalizeBeatSlug("  Energy / Grid_Storage "); err != nil || got != "energy/grid-storage" {
		t.Fatalf("NormalizeBeatSlug = (%q, %v), want (energy/grid-storage, nil)", got, err)
	}

	beats := []NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:grid_outage"}, TopicTags: []string{"energy"}},
		{Slug: "grid-storage", ParentBeatSlug: "energy", Label: "Grid Storage", TopicEntities: []string{"entity:battery_storage"}},
	}
	res1, err := BootstrapNewsroomTree(ctx, wm, beats, t0)
	if err != nil {
		t.Fatalf("first BootstrapNewsroomTree: %v", err)
	}
	if len(res1.Created) != 4 || len(res1.Existing) != 0 {
		t.Fatalf("first bootstrap created=%v existing=%v, want 4 created and 0 existing", res1.Created, res1.Existing)
	}

	// Second bootstrap is strictly idempotent.
	res2, err := BootstrapNewsroomTree(ctx, wm, beats, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("second BootstrapNewsroomTree: %v", err)
	}
	if len(res2.Created) != 0 || len(res2.Existing) != 4 {
		t.Fatalf("second bootstrap created=%v existing=%v, want 0 created and 4 existing", res2.Created, res2.Existing)
	}

	// Attach story under nested sub-beat and another story under offbeats.
	storyGrid, err := RegisterNewsroomStory(ctx, wm, "doc-grid-1", "energy/grid-storage", "Battery Storage Surge", t0.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("RegisterNewsroomStory sub-beat: %v", err)
	}
	if storyGrid.ID != "desk:texture:doc-grid-1" || storyGrid.ParentEntityID != "desk:newsroom:beat:energy/grid-storage" {
		t.Fatalf("unexpected story entity: %+v", storyGrid)
	}
	storyOff, err := RegisterNewsroomStory(ctx, wm, "doc-off-1", "", "Unclassified Story", t0.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("RegisterNewsroomStory offbeats: %v", err)
	}
	if storyOff.ParentEntityID != NewsroomOffbeatsEntityID {
		t.Fatalf("offbeat story parent = %q, want %q", storyOff.ParentEntityID, NewsroomOffbeatsEntityID)
	}
	// Re-registering an existing story is idempotent.
	storyAgain, err := RegisterNewsroomStory(ctx, wm, "doc-grid-1", "energy/grid-storage", "Battery Storage Surge", t0.Add(4*time.Minute))
	if err != nil || storyAgain.ID != storyGrid.ID {
		t.Fatalf("re-register story = (%+v, %v), want idempotent %s", storyAgain, err, storyGrid.ID)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	tree := NewsroomTreeSnapshot(snap)
	if !tree.Bootstrapped || tree.Front == nil || tree.Offbeats == nil {
		t.Fatalf("tree not bootstrapped: %+v", tree)
	}
	if tree.TotalBeats != 2 || tree.TotalStories != 2 || len(tree.Beats) != 1 || len(tree.Beats[0].SubBeats) != 1 {
		t.Fatalf("unexpected tree shape: total_beats=%d total_stories=%d beats=%+v", tree.TotalBeats, tree.TotalStories, tree.Beats)
	}
	if len(tree.Beats[0].SubBeats[0].Stories) != 1 || tree.Beats[0].SubBeats[0].Stories[0].EntityID != "desk:texture:doc-grid-1" {
		t.Fatalf("nested story missing from sub-beat: %+v", tree.Beats[0].SubBeats[0].Stories)
	}
	if len(tree.Offbeats.Stories) != 1 || tree.Offbeats.Stories[0].EntityID != "desk:texture:doc-off-1" {
		t.Fatalf("offbeats story missing: %+v", tree.Offbeats.Stories)
	}
}

func TestNewsroomParentGroundForecastSurpriseCastAndLessonInheritance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	_, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:grid_outage", "entity:ercot"}, TopicTags: []string{"energy"}},
	}, t0)
	if err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-ercot-1", "energy", "ERCOT Grid Watch", t0); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}
	// Seed a story nowcast joining entity:ercot so routing resolves all the way to the story sub-RLM.
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "wm:story:nowcast:doc-ercot-1",
			AuthorEntityID: NewsroomStoryEntityID("doc-ercot-1"),
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0,
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.7, Summary: "ERCOT reserve margin steady"}},
	}); err != nil {
		t.Fatalf("story nowcast Call: %v", err)
	}

	// Write world-model lessons at front AND energy beat to verify R28 lineage inheritance.
	frontLesson := Event{
		Envelope: EventEnvelope{
			ID:             "wm:lesson:front-1",
			AuthorEntityID: NewsroomFrontEntityID,
			Stroke:         StrokeLesson,
			Tense:          TenseForecast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(time.Minute),
			Horizon:        t0.Add(24 * time.Hour),
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &EventPayload{
			Lesson: &LessonSpec{
				Text:        "Winter cold snaps trigger ERCOT alerts faster than summer heatwaves",
				ScopeDeskID: NewsroomFrontEntityID,
			},
			Claim: &ClaimSpec{Probability: 0.8, Horizon: t0.Add(24 * time.Hour)},
		},
	}
	if err := wm.Learn(ctx, frontLesson, nil); err != nil {
		t.Fatalf("front Learn: %v", err)
	}
	beatLesson := Event{
		Envelope: EventEnvelope{
			ID:             "wm:lesson:energy-1",
			AuthorEntityID: NewsroomBeatEntityID("energy"),
			Stroke:         StrokeLesson,
			Tense:          TenseForecast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(2 * time.Minute),
			Horizon:        t0.Add(24 * time.Hour),
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &EventPayload{
			Lesson: &LessonSpec{
				Text:        "Check ERCOT real-time reserve dashboard before calling an outage",
				ScopeDeskID: NewsroomBeatEntityID("energy"),
			},
			Claim: &ClaimSpec{Probability: 0.75, Horizon: t0.Add(24 * time.Hour)},
		},
	}
	if err := wm.Learn(ctx, beatLesson, nil); err != nil {
		t.Fatalf("beat Learn: %v", err)
	}

	// Front sets low-probability ground forecasts on owned topic (entity:ercot)
	// AND on an unowned topic (entity:deep_sea_mining) -> should route to offbeats.
	fcOwned, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:ercot",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:ercot"},
		Probability:    0.15,
		Horizon:        t0.Add(12 * time.Hour),
		CreatedAt:      t0.Add(5 * time.Minute),
		Summary:        "Low chance of ERCOT emergency alert today",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast owned: %v", err)
	}
	fcUnowned, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:mining",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:deep_sea_mining"},
		Probability:    0.10,
		Horizon:        t0.Add(12 * time.Hour),
		CreatedAt:      t0.Add(5 * time.Minute),
		Summary:        "No deep sea mining ruling expected today",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast unowned: %v", err)
	}
	// Front also sets a HIGH-probability forecast (0.90) on entity:solar_output;
	// a confirming or expected CollisionAdds must NOT cast a surprise!
	fcExpected, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:solar",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:solar_output"},
		Probability:    0.90,
		Horizon:        t0.Add(12 * time.Hour),
		CreatedAt:      t0.Add(5 * time.Minute),
		Summary:        "High solar output expected",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast expected: %v", err)
	}

	// Pre-call capture (Law L4 violation): MUST NOT trigger surprise cast!
	if _, err := IngestCapture(ctx, wm, CaptureIngestInput{
		CaptureID:       "cap-precall",
		URL:             "https://www.reuters.com/energy/ercot-old",
		Title:           "ERCOT emergency alert pre-call",
		Summary:         "Old report before forecast",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0.Add(4 * time.Minute),
		Mentions:        []string{"entity:ercot"},
	}); err != nil {
		t.Fatalf("IngestCapture pre-call: %v", err)
	}

	// Owner-private capture: MUST NEVER trigger surprise cast!
	if _, err := IngestCapture(ctx, wm, CaptureIngestInput{
		CaptureID:        "cap-private",
		Title:            "Private ERCOT note",
		Summary:          "Confidential memo",
		ArrivedAt:        t0.Add(10 * time.Minute),
		Mentions:         []string{"entity:ercot"},
		OwnerPrivate:     true,
		ProvenanceLabels: []string{OwnerPrivateCaptureLabel},
	}); err != nil {
		t.Fatalf("IngestCapture private: %v", err)
	}

	// Post-call surprising capture contradicting front's ERCOT forecast.
	resOwned, err := IngestCapture(ctx, wm, CaptureIngestInput{
		CaptureID:       "cap-ercot-surprise",
		URL:             "https://www.reuters.com/energy/ercot-alert-now",
		Title:           "ERCOT issues sudden emergency reserve alert",
		Summary:         "Grid operator contradicts calm outlook with emergency conservation call.",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0.Add(15 * time.Minute),
		Mentions:        []string{"entity:ercot"},
		ClassifyCollision: func(_ Source, _ NeighborhoodItem) (CollisionRelation, float64, string) {
			return CollisionContradicts, 0.15, "contradicts calm outlook"
		},
	})
	if err != nil {
		t.Fatalf("IngestCapture owned surprise: %v", err)
	}

	// Post-call unexpected CollisionAdds on unowned topic -> routes to offbeats.
	resUnowned, err := IngestCapture(ctx, wm, CaptureIngestInput{
		CaptureID:       "cap-mining-surprise",
		URL:             "https://apnews.com/world/deep-sea-mining-ruling",
		Title:           "Surprise tribunal ruling approves deep sea mining trials",
		Summary:         "Unexpected tribunal approval shifts international seabed rules.",
		OriginPublisher: "apnews.com",
		ArrivedAt:       t0.Add(16 * time.Minute),
		Mentions:        []string{"entity:deep_sea_mining"},
		ClassifyCollision: func(_ Source, _ NeighborhoodItem) (CollisionRelation, float64, string) {
			return CollisionAdds, 0.20, "unexpected ruling"
		},
	})
	if err != nil {
		t.Fatalf("IngestCapture unowned surprise: %v", err)
	}

	// Post-call expected CollisionAdds against p=0.90 -> low residual, MUST NOT cast!
	resExpected, err := IngestCapture(ctx, wm, CaptureIngestInput{
		CaptureID:       "cap-solar-expected",
		URL:             "https://www.bbc.co.uk/news/solar-steady",
		Title:           "Solar output hits expected afternoon high",
		Summary:         "Grid solar generation matched projections.",
		OriginPublisher: "bbc.co.uk",
		ArrivedAt:       t0.Add(17 * time.Minute),
		Mentions:        []string{"entity:solar_output"},
		ClassifyCollision: func(_ Source, _ NeighborhoodItem) (CollisionRelation, float64, string) {
			return CollisionAdds, 0.20, "expected addition"
		},
	})
	if err != nil {
		t.Fatalf("IngestCapture expected: %v", err)
	}

	decisions, err := CastSurprisesForSources(ctx, wm, nil, []string{
		CaptureSourceID("cap-precall"),
		CaptureSourceID("cap-private"),
		resOwned.Source.ID,
		resUnowned.Source.ID,
		resExpected.Source.ID,
	}, SurpriseCastOptions{}, t0.Add(20*time.Minute))
	if err != nil {
		t.Fatalf("CastSurprisesForSources: %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("got %d surprise cast decisions, want 2: %+v", len(decisions), decisions)
	}

	byForecast := map[string]NewsroomCastDecision{}
	for _, d := range decisions {
		byForecast[d.ParentForecastID] = d
	}

	dOwned, ok := byForecast[fcOwned.Envelope.ID]
	if !ok {
		t.Fatalf("missing surprise cast for owned forecast %s", fcOwned.Envelope.ID)
	}
	if dOwned.TargetChildDeskID != NewsroomBeatEntityID("energy") || dOwned.TargetStoryDeskID != NewsroomStoryEntityID("doc-ercot-1") {
		t.Fatalf("owned surprise routed to child=%q story=%q, want beat:energy and doc-ercot-1", dOwned.TargetChildDeskID, dOwned.TargetStoryDeskID)
	}
	if len(dOwned.ParentLessonIDs) != 1 || dOwned.ParentLessonIDs[0] != "wm:lesson:front-1" {
		t.Fatalf("owned surprise missing front parent lesson: %+v", dOwned.ParentLessonIDs)
	}

	dUnowned, ok := byForecast[fcUnowned.Envelope.ID]
	if !ok {
		t.Fatalf("missing surprise cast for unowned forecast %s", fcUnowned.Envelope.ID)
	}
	if dUnowned.TargetChildDeskID != NewsroomOffbeatsEntityID || !dUnowned.NeedsNewStory {
		t.Fatalf("unowned surprise routed to child=%q needs_new=%t, want offbeats and needs_new=true", dUnowned.TargetChildDeskID, dUnowned.NeedsNewStory)
	}

	if _, bad := byForecast[fcExpected.Envelope.ID]; bad {
		t.Fatalf("expected p=0.90 forecast should NOT have triggered a surprise cast")
	}

	// Re-running CastSurprisesForSources is strictly idempotent (0 new casts).
	again, err := CastSurprisesForSources(ctx, wm, nil, []string{resOwned.Source.ID, resUnowned.Source.ID}, SurpriseCastOptions{}, t0.Add(21*time.Minute))
	if err != nil {
		t.Fatalf("second CastSurprisesForSources: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("expected 0 new casts on replay, got %d", len(again))
	}

	// Story desk automatically inherits BOTH front AND beat lessons via ParentEntityID lineage (R28).
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	storyLessons := WorldModelLessons(snap, NewsroomStoryEntityID("doc-ercot-1"))
	if len(storyLessons) != 2 {
		t.Fatalf("story inherited %d lessons, want 2 (front + beat): %+v", len(storyLessons), storyLessons)
	}
	seenLessons := map[string]bool{}
	for _, l := range storyLessons {
		seenLessons[l.Event.Envelope.ID] = true
		if !l.Inherited {
			t.Fatalf("lesson %s should be marked Inherited=true on story desk", l.Event.Envelope.ID)
		}
	}
	if !seenLessons["wm:lesson:front-1"] || !seenLessons["wm:lesson:energy-1"] {
		t.Fatalf("story missing expected lessons: %+v", seenLessons)
	}
}

func TestNewsroomEmergentBeatDetectionLawL9AndPrivacy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)

	if _, err := BootstrapNewsroomTree(ctx, wm, nil, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// 1. Choir-owned captures & aggregator captures MUST NOT trigger emergent beats (Law L9).
	for i, rawURL := range []string{
		"https://choir.news/stories/quantum-1",
		"https://autopaper.choir.news/stories/quantum-2",
		"https://news.google.com/articles/quantum-3",
	} {
		if _, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID: fmt.Sprintf("cap-choir-%d", i),
			URL:       rawURL,
			Title:     "Choir self-citation quantum note",
			Summary:   "Internal Choir or aggregator summary",
			ArrivedAt: t0.Add(time.Duration(i+1) * time.Minute),
			Mentions:  []string{"entity:choir_echo"},
		}); err != nil {
			t.Fatalf("IngestCapture choir %d: %v", i, err)
		}
	}

	// 2. Single external outlet with 3 captures MUST NOT trigger emergent beat (Law L9 requires >= 2 outlets).
	for i := 0; i < 3; i++ {
		if _, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID:       fmt.Sprintf("cap-single-outlet-%d", i),
			URL:             fmt.Sprintf("https://www.reuters.com/tech/single-%d", i),
			Title:           "Single outlet topic update",
			Summary:         "Repeated coverage from one publisher only",
			OriginPublisher: "reuters.com",
			ArrivedAt:       t0.Add(time.Duration(10+i) * time.Minute),
			Mentions:        []string{"entity:single_outlet_topic"},
		}); err != nil {
			t.Fatalf("IngestCapture single outlet %d: %v", i, err)
		}
	}

	// 3. Owner-private captures from 3 distinct outlets MUST NOT trigger or leak into emergent beats!
	for i, pub := range []string{"reuters.com", "apnews.com", "bbc.co.uk"} {
		if _, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID:        fmt.Sprintf("cap-priv-cluster-%d", i),
			URL:              fmt.Sprintf("https://%s/private-secret-%d", pub, i),
			Title:            "Confidential merger dossier",
			Summary:          "Owner-private merger note",
			OriginPublisher:  pub,
			ArrivedAt:        t0.Add(time.Duration(20+i) * time.Minute),
			Mentions:         []string{"entity:secret_merger_project"},
			OwnerPrivate:     true,
			ProvenanceLabels: []string{OwnerPrivateCaptureLabel},
		}); err != nil {
			t.Fatalf("IngestCapture private %d: %v", i, err)
		}
	}

	// 4. Genuine offbeat cluster: 3 external captures across 2+ independent outlets (Law L9).
	for i, item := range []struct {
		pub string
		url string
	}{
		{"reuters.com", "https://www.reuters.com/science/fusion-reactor-milestone-1"},
		{"apnews.com", "https://apnews.com/science/fusion-reactor-milestone-2"},
		{"bbc.co.uk", "https://www.bbc.co.uk/news/fusion-reactor-milestone-3"},
	} {
		if _, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID:       fmt.Sprintf("cap-fusion-%d", i),
			URL:             item.url,
			Title:           "Compact fusion reactor sustains plasma",
			Summary:         "Independent reporting on fusion reactor test milestone",
			OriginPublisher: item.pub,
			ArrivedAt:       t0.Add(time.Duration(30+i) * time.Minute),
			Mentions:        []string{"entity:fusion_reactor", "entity:tokamak"},
		}); err != nil {
			t.Fatalf("IngestCapture fusion %d: %v", i, err)
		}
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	proposals := DetectEmergentBeats(snap, 3, 2)
	if len(proposals) != 1 {
		t.Fatalf("DetectEmergentBeats returned %d proposals, want exactly 1 (fusion-reactor): %+v", len(proposals), proposals)
	}
	p := proposals[0]
	if p.ProposedSlug != "fusion-reactor" || p.ProposedEntityID != "desk:newsroom:beat:fusion-reactor" {
		t.Fatalf("unexpected proposal slug/id: %+v", p)
	}
	if p.ParentDeskID != NewsroomFrontEntityID || p.OutletCount != 3 || p.EventCount != 3 {
		t.Fatalf("unexpected proposal stats: %+v", p)
	}
	for _, prop := range proposals {
		if strings.Contains(prop.ProposedSlug, "secret") || strings.Contains(prop.ProposedSlug, "choir") || strings.Contains(prop.ProposedSlug, "single") {
			t.Fatalf("forbidden cluster leaked into proposals: %+v", prop)
		}
	}

	// Promote emergent beat idempotently.
	beatEnt, promoEv, err := PromoteEmergentBeat(ctx, wm, p, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("PromoteEmergentBeat: %v", err)
	}
	if beatEnt.ID != "desk:newsroom:beat:fusion-reactor" || beatEnt.ParentEntityID != NewsroomFrontEntityID || beatEnt.Metadata[NewsroomEmergentKey] != "true" {
		t.Fatalf("unexpected promoted beat entity: %+v", beatEnt)
	}
	if promoEv.Envelope.ID == "" {
		t.Fatal("expected promotion audit event")
	}

	// Re-promoting the same proposal is idempotent.
	beatAgain, _, err := PromoteEmergentBeat(ctx, wm, p, t0.Add(time.Hour+time.Minute))
	if err != nil || beatAgain.ID != beatEnt.ID {
		t.Fatalf("re-promote failed: (%+v, %v)", beatAgain, err)
	}

	// Once promoted, DetectEmergentBeats must NOT re-propose the same cluster.
	snapAfter, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after promote: %v", err)
	}
	if rem := DetectEmergentBeats(snapAfter, 3, 2); len(rem) != 0 {
		t.Fatalf("expected 0 remaining emergent proposals after promotion, got %+v", rem)
	}

	// Direct PromoteEmergentBeat with < 2 independent outlets must be refused (Law L9).
	if _, _, err := PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:    "bad-single",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:bad_single"},
		DistinctOutlets: []string{"reuters.com", "choir.news"},
	}, t0.Add(2*time.Hour)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected Law L9 refusal for single external outlet + choir.news, got %v", err)
	}
}

func TestNewsroomEmergentSubBeatAndChoirCitationChainLawL9(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 11, 30, 0, 0, time.UTC)

	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:power_grid"}},
	}, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// 1. Choir story citation chain: 1 external source (reuters.com) cited by 3 internal
	//    Choir stories via CiteTranscludes. UnderlyingOutlets must collapse to 1 outlet -> NO proposal!
	extSrc := Source{
		ID:              "src-single-ext",
		ArrivedAt:       t0.Add(time.Minute),
		BodyRef:         "capture:single-ext",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"entity:cited_chain_topic"},
	}
	if err := wm.Arrive(ctx, extSrc); err != nil {
		t.Fatalf("Arrive extSrc: %v", err)
	}
	baseEv := Event{
		Envelope: EventEnvelope{
			ID:             "ev-base-ext",
			AuthorEntityID: CaptureDeskEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingSources,
			CreatedAt:      t0.Add(time.Minute),
			JoinedEntities: []string{"entity:cited_chain_topic"},
		},
	}
	if err := wm.OpenOutcomeEvent(ctx, baseEv); err != nil {
		t.Fatalf("OpenOutcomeEvent base: %v", err)
	}
	if err := wm.Attach(ctx, extSrc.ID, baseEv.Envelope.ID, CaptureDeskEntityID, t0.Add(time.Minute)); err != nil {
		t.Fatalf("Attach base: %v", err)
	}
	for i := 0; i < 3; i++ {
		choirSrc := Source{
			ID:           fmt.Sprintf("src-choir-story-%d", i),
			ArrivedAt:    t0.Add(time.Duration(2+i) * time.Minute),
			BodyRef:      fmt.Sprintf("choir:story:%d", i),
			SourceDeskID: NewsroomOffbeatsEntityID,
			Mentions:     []string{"entity:cited_chain_topic"},
		}
		if err := wm.Arrive(ctx, choirSrc); err != nil {
			t.Fatalf("Arrive choirSrc %d: %v", i, err)
		}
		evID := fmt.Sprintf("ev-choir-story-%d", i)
		if err := wm.OpenOutcomeEvent(ctx, Event{
			Envelope: EventEnvelope{
				ID:             evID,
				AuthorEntityID: NewsroomOffbeatsEntityID,
				Stroke:         StrokeOutcome,
				Tense:          TenseNowcast,
				BackingKind:    BackingSources,
				CreatedAt:      t0.Add(time.Duration(2+i) * time.Minute),
				JoinedEntities: []string{"entity:cited_chain_topic"},
			},
		}); err != nil {
			t.Fatalf("OpenOutcomeEvent choir %d: %v", i, err)
		}
		if err := wm.Attach(ctx, choirSrc.ID, evID, NewsroomOffbeatsEntityID, t0.Add(time.Duration(2+i)*time.Minute)); err != nil {
			t.Fatalf("Attach choir %d: %v", i, err)
		}
		if err := wm.Cite(ctx, Citation{
			FromEventID:    evID,
			ToEventID:      baseEv.Envelope.ID,
			Kind:           CiteTranscludes,
			CreatedAt:      t0.Add(time.Duration(2+i) * time.Minute),
			AuthorEntityID: NewsroomOffbeatsEntityID,
		}); err != nil {
			t.Fatalf("Cite choir %d: %v", i, err)
		}
	}

	// 2. Recurring offbeat surprises cast from energy beat across 2+ independent outlets ->
	//    proposes sub-beat energy/geothermal-wells linked under desk:newsroom:beat:energy!
	fcEnergy, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:energy:geothermal",
		ParentDeskID:   NewsroomBeatEntityID("energy"),
		JoinedEntities: []string{"entity:geothermal_wells"},
		Probability:    0.10,
		Horizon:        t0.Add(12 * time.Hour),
		CreatedAt:      t0.Add(time.Minute),
		Summary:        "Geothermal expansion unlikely this quarter",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast energy: %v", err)
	}
	// Note: entity:geothermal_wells was added to energy's forecast; test explicit
	// beat-to-offbeats surprise cast on an out-of-scope entity (entity:tidal_turbines)
	// across 3 captures from 2 independent outlets.
	for i, pub := range []string{"reuters.com", "apnews.com", "bbc.co.uk"} {
		srcID := fmt.Sprintf("src-tidal-%d", i)
		if err := wm.Arrive(ctx, Source{
			ID:              srcID,
			ArrivedAt:       t0.Add(time.Duration(10+i) * time.Minute),
			BodyRef:         "capture:" + srcID,
			OriginPublisher: pub,
			Mentions:        []string{"entity:tidal_turbines"},
		}); err != nil {
			t.Fatalf("Arrive tidal %d: %v", i, err)
		}
		if _, err := CastSurpriseDown(ctx, wm, NewsroomCastDecision{
			CastEventID:       NewsroomSurpriseCastEventID(NewsroomBeatEntityID("energy"), NewsroomOffbeatsEntityID, srcID, fcEnergy.Envelope.ID),
			ParentDeskID:      NewsroomBeatEntityID("energy"),
			TargetChildDeskID: NewsroomOffbeatsEntityID,
			ParentForecastID:  fcEnergy.Envelope.ID,
			SourceID:          srcID,
			Relation:          CollisionAdds,
			ParentProbability: 0.10,
			Surprise:          0.82,
			MatchedEntities:   []string{"entity:tidal_turbines"},
			RoutingPath:       []string{NewsroomBeatEntityID("energy"), NewsroomOffbeatsEntityID},
		}, t0.Add(time.Duration(10+i)*time.Minute)); err != nil {
			t.Fatalf("CastSurpriseDown tidal %d: %v", i, err)
		}
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	props := DetectEmergentBeats(snap, 3, 2)
	if len(props) != 1 {
		t.Fatalf("expected exactly 1 emergent sub-beat proposal (energy/tidal-turbines), got %+v", props)
	}
	if props[0].ProposedSlug != "energy/tidal-turbines" || props[0].ParentDeskID != NewsroomBeatEntityID("energy") {
		t.Fatalf("unexpected sub-beat proposal: %+v", props[0])
	}
	subEnt, _, err := PromoteEmergentBeat(ctx, wm, props[0], t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("PromoteEmergentBeat sub-beat: %v", err)
	}
	if subEnt.ID != "desk:newsroom:beat:energy/tidal-turbines" || subEnt.ParentEntityID != NewsroomBeatEntityID("energy") {
		t.Fatalf("unexpected promoted sub-beat entity: %+v", subEnt)
	}
}

func TestNewsroomFrontTeachingInvariantRefusesReaderAttention(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{
		{Slug: "climate", TopicEntities: []string{"entity:sea_ice"}},
		{Slug: "electric-vehicles", TopicEntities: []string{"entity:ev_sales"}},
		{Slug: "interviews", TopicEntities: []string{"entity:interview_q"}},
		{Slug: "overview", TopicEntities: []string{"entity:overview_q"}},
		{Slug: "reviews", TopicEntities: []string{"entity:review_q"}},
		{Slug: "clickthrough", TopicEntities: []string{"entity:bad_ctr"}},
		{Slug: "views24h", TopicEntities: []string{"entity:bad_views"}},
	}, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-ice-1", "climate", "Sea Ice Story", t0); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}

	fc, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:sea_ice",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:sea_ice"},
		Probability:    0.70,
		Horizon:        t0.Add(6 * time.Hour),
		CreatedAt:      t0.Add(time.Minute),
		Summary:        "Arctic sea ice update expected",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast: %v", err)
	}

	// 1. Reader-attention, click, view, dwell, and engagement scorers targeting front MUST be refused!
	badCases := []FrontTeachingScoreInput{
		{ForecastEventID: fc.Envelope.ID, ScorerEntityID: "reader_attention:telemetry", Direction: ScoreWorld, Value: 0.9, CreatedAt: t0.Add(2 * time.Minute)},
		{ForecastEventID: fc.Envelope.ID, ScorerEntityID: "reader:user-42", Direction: ScoreHostRule, Value: 0.8, CreatedAt: t0.Add(2 * time.Minute)},
		{ForecastEventID: fc.Envelope.ID, ScorerEntityID: "system:clicks_tracker", Direction: ScoreHostRule, Value: 0.8, CreatedAt: t0.Add(2 * time.Minute)},
		{ForecastEventID: fc.Envelope.ID, ScorerEntityID: "system:world", Direction: ScoreWorld, Value: 0.8, Notes: "scored by pageview engagement", CreatedAt: t0.Add(2 * time.Minute)},
		{ForecastEventID: fc.Envelope.ID, ScorerEntityID: "system:world", Direction: ScoreWorld, Value: 0.8, TopicTags: []string{"reader_attention"}, CreatedAt: t0.Add(2 * time.Minute)},
	}
	for i, tc := range badCases {
		if _, err := RecordFrontTeachingScore(ctx, wm, tc); !errors.Is(err, ErrFrontReaderAttentionRefused) {
			t.Fatalf("case %d (%s): err = %v, want ErrFrontReaderAttentionRefused", i, tc.ScorerEntityID, err)
		}
	}

	// Direct Store.RecordScore with reader_attention targeting front is ALSO structurally refused!
	if err := wm.RecordScore(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "wm:score:direct-reader-attention",
			AuthorEntityID: "reader_attention:front_clicks",
			Stroke:         StrokeTrust,
			Tense:          TenseNowcast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(3 * time.Minute),
		},
		Payload: &EventPayload{Score: &ScoreSpec{
			ForecastEventID: fc.Envelope.ID,
			Direction:       ScoreWorld,
			ScorerEntityID:  "reader_attention:front_clicks",
			SubjectEntityID: NewsroomFrontEntityID,
			Value:           0.95,
		}},
	}); !errors.Is(err, ErrFrontReaderAttentionRefused) {
		t.Fatalf("direct Store.RecordScore reader attention = %v, want ErrFrontReaderAttentionRefused", err)
	}

	// 2. Self-score and direct story bypassing its beat MUST be refused.
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  NewsroomFrontEntityID,
		Direction:       ScoreSelf,
		Value:           0.95,
		CreatedAt:       t0.Add(3 * time.Minute),
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("self-score teaching front = %v, want ErrInvalidInput", err)
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  NewsroomStoryEntityID("doc-ice-1"),
		Direction:       ScoreDelegateVsParent,
		Value:           0.85,
		CreatedAt:       t0.Add(3 * time.Minute),
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("direct story teaching front = %v, want ErrInvalidInput", err)
	}

	// 3. Valid teachers SUCCEED: child beat (ScoreDelegateVsParent) + world outcome (ScoreWorld) + host rule (ScoreHostRule).
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  NewsroomBeatEntityID("climate"),
		Direction:       ScoreDelegateVsParent,
		Value:           0.88,
		Notes:           "climate beat verified front forecast",
		CreatedAt:       t0.Add(4 * time.Minute),
	}); err != nil {
		t.Fatalf("beat teaching score failed: %v", err)
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  "system:world",
		Direction:       ScoreWorld,
		Value:           0.92,
		Notes:           "world outcome verified",
		CreatedAt:       t0.Add(5 * time.Minute),
	}); err != nil {
		t.Fatalf("world teaching score failed: %v", err)
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  "system:host_rule",
		Direction:       ScoreHostRule,
		Value:           0.91,
		Notes:           "host rule check passed",
		CreatedAt:       t0.Add(6 * time.Minute),
	}); err != nil {
		t.Fatalf("host_rule teaching score failed: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	// Inject a synthetic reader-attention score directly into the in-memory snapshot
	// to prove read-time FrontTrustEstimate ALSO filters it out.
	snap.Events["wm:score:synthetic-click"] = Event{
		Envelope: EventEnvelope{
			ID:             "wm:score:synthetic-click",
			AuthorEntityID: "reader_attention:clicks",
			Stroke:         StrokeTrust,
			Tense:          TenseNowcast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(7 * time.Minute),
		},
		Payload: &EventPayload{Score: &ScoreSpec{
			ForecastEventID: fc.Envelope.ID,
			Direction:       ScoreWorld,
			ScorerEntityID:  "reader_attention:clicks",
			SubjectEntityID: NewsroomFrontEntityID,
			Value:           0.01,
			Weight:          100.0,
		}},
	}
	tree := NewsroomTreeSnapshot(snap)
	if tree.Front == nil {
		t.Fatal("tree.Front is nil")
	}
	if tree.Front.Trust.Samples != 3 || tree.Front.Trust.NTooSmall {
		t.Fatalf("front trust samples = %d (NTooSmall=%t), want 3 valid samples (ignoring synthetic click)", tree.Front.Trust.Samples, tree.Front.Trust.NTooSmall)
	}
	if tree.Front.Trust.MeanAccuracy < 0.85 {
		t.Fatalf("front trust mean accuracy = %.3f, synthetic click score leaked in!", tree.Front.Trust.MeanAccuracy)
	}
}

func TestNewsroomTreeSnapshotLinearScaleUnderRace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)

	beats := make([]NewsroomBeatSpec, 0, 10)
	for b := 0; b < 10; b++ {
		beats = append(beats, NewsroomBeatSpec{
			Slug:          fmt.Sprintf("beat-%02d", b),
			TopicEntities: []string{fmt.Sprintf("entity:topic_%02d", b)},
		})
	}
	if _, err := BootstrapNewsroomTree(ctx, wm, beats, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// Seed 240 captures across beats + offbeats in a single batch!
	inputs := make([]CaptureIngestInput, 0, 240)
	outlets := []string{"reuters.com", "apnews.com", "bbc.co.uk", "ft.com"}
	for i := 0; i < 240; i++ {
		ent := fmt.Sprintf("entity:topic_%02d", i%10)
		if i%6 == 0 {
			ent = fmt.Sprintf("entity:emergent_cluster_%02d", (i/6)%4)
		}
		pub := outlets[(i+i/24)%len(outlets)]
		inputs = append(inputs, CaptureIngestInput{
			CaptureID:       fmt.Sprintf("scale-cap-%03d", i),
			URL:             fmt.Sprintf("https://%s/story/%d", pub, i),
			Title:           fmt.Sprintf("Scale capture %d", i),
			Summary:         fmt.Sprintf("Summary for scale capture %d", i),
			OriginPublisher: pub,
			ArrivedAt:       t0.Add(time.Duration(i+1) * time.Second),
			Mentions:        []string{ent},
		})
	}
	if _, err := IngestCapturesBatch(ctx, wm, inputs); err != nil {
		t.Fatalf("IngestCapturesBatch: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	started := time.Now()
	tree := NewsroomTreeSnapshot(snap)
	elapsed := time.Since(started)

	if !tree.Bootstrapped || tree.TotalBeats != 10 {
		t.Fatalf("unexpected tree summary: bootstrapped=%t beats=%d", tree.Bootstrapped, tree.TotalBeats)
	}
	if len(tree.PendingOffbeatClusters) != 4 {
		t.Fatalf("expected 4 pending emergent offbeat clusters, got %d", len(tree.PendingOffbeatClusters))
	}
	if elapsed > 2*time.Second {
		t.Fatalf("NewsroomTreeSnapshot took %s on 240 captures (> 2s suggests non-linear scan)", elapsed)
	}
}

func TestNewsroomFrontTeachingStrictAllowlistAndBypassProbes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)

	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{
		{Slug: "climate", TopicEntities: []string{"entity:sea_ice"}},
		{Slug: "electric-vehicles", TopicEntities: []string{"entity:ev_sales"}},
		{Slug: "interviews", TopicEntities: []string{"entity:interview_q"}},
		{Slug: "overview", TopicEntities: []string{"entity:overview_q"}},
		{Slug: "reviews", TopicEntities: []string{"entity:review_q"}},
		{Slug: "clickthrough", TopicEntities: []string{"entity:bad_ctr"}},
		{Slug: "views24h", TopicEntities: []string{"entity:bad_views"}},
	}, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-1", "climate", "Climate Story", t0); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}
	fc, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:allowlist",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:sea_ice"},
		Probability:    0.65,
		Horizon:        t0.Add(6 * time.Hour),
		CreatedAt:      t0.Add(time.Minute),
		Summary:        "Arctic ice check",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast: %v", err)
	}

	bypassProbes := []string{
		"analytics:clickthrough",
		"audience:listens",
		"readerattention",
		"Reader Attention",
		"desk:autoradio:plays",
		"metrics:viewership",
		"telemetry:views24h",
		"clickstream:front",
		"viewer:42",
		"dwelltime:front",
		"desk:texture:doc-1",
		"desk:newsroom:beat:clickthrough",
		"desk:newsroom:beat:views24h",
	}
	directions := []ScoreDirection{
		ScoreWorld,
		ScoreHostRule,
		ScoreDelegateVsParent,
		ScoreCrossDesk,
		ScoreSupervisory,
	}

	// Every bypass probe under every external direction MUST be refused by BOTH
	// RecordFrontTeachingScore AND direct Store.RecordScore!
	for _, scorer := range bypassProbes {
		for _, dir := range directions {
			if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
				ScoreEventID:    fmt.Sprintf("wm:score:front-probe:%s:%s", scorer, dir),
				ForecastEventID: fc.Envelope.ID,
				ScorerEntityID:  scorer,
				Direction:       dir,
				Value:           0.95,
				CreatedAt:       t0.Add(2 * time.Minute),
			}); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("RecordFrontTeachingScore(%q, %s) = %v, want ErrInvalidInput refusal", scorer, dir, err)
			}
			if err := wm.RecordScore(ctx, Event{
				Envelope: EventEnvelope{
					ID:             fmt.Sprintf("wm:score:direct-probe:%s:%s", scorer, dir),
					AuthorEntityID: scorer,
					Stroke:         StrokeTrust,
					Tense:          TenseNowcast,
					BackingKind:    BackingEvents,
					CreatedAt:      t0.Add(2 * time.Minute),
				},
				Payload: &EventPayload{Score: &ScoreSpec{
					ForecastEventID: fc.Envelope.ID,
					Direction:       dir,
					ScorerEntityID:  scorer,
					SubjectEntityID: NewsroomFrontEntityID,
					Value:           0.95,
				}},
			}); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Store.RecordScore(%q, %s) = %v, want ErrInvalidInput refusal", scorer, dir, err)
			}
		}
	}

	// Wrong direction for otherwise valid scorers MUST also be refused.
	wrongDirCases := []struct {
		scorer string
		dir    ScoreDirection
	}{
		{WorldScorerEntityID, ScoreHostRule},
		{HostRuleScorerEntityID, ScoreWorld},
		{NewsroomBeatEntityID("climate"), ScoreWorld},
		{NewsroomBeatEntityID("climate"), ScoreHostRule},
		{NewsroomBeatEntityID("climate"), ScoreCrossDesk},
		{NewsroomBeatEntityID("climate"), ScoreSupervisory},
		{"desk:newsroom:beat:unregistered", ScoreDelegateVsParent},
	}
	for _, tc := range wrongDirCases {
		if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
			ForecastEventID: fc.Envelope.ID,
			ScorerEntityID:  tc.scorer,
			Direction:       tc.dir,
			Value:           0.8,
			CreatedAt:       t0.Add(3 * time.Minute),
		}); err == nil {
			t.Fatalf("RecordFrontTeachingScore(%q, %s) succeeded, want refusal", tc.scorer, tc.dir)
		}
	}

	// Defense-in-depth: reader-attention notes/tags on allowlisted IDs refused;
	// ordinary "reviewed" free-text note does not false-positive on "view".
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  WorldScorerEntityID,
		Direction:       ScoreWorld,
		Value:           0.8,
		Notes:           "Reader Attention lift",
		CreatedAt:       t0.Add(3 * time.Minute),
	}); !errors.Is(err, ErrFrontReaderAttentionRefused) {
		t.Fatalf("Reader Attention notes on system:world = %v, want ErrFrontReaderAttentionRefused", err)
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  WorldScorerEntityID,
		Direction:       ScoreWorld,
		Value:           0.8,
		TopicTags:       []string{"readerattention"},
		CreatedAt:       t0.Add(3 * time.Minute),
	}); !errors.Is(err, ErrFrontReaderAttentionRefused) {
		t.Fatalf("readerattention tag on system:world = %v, want ErrFrontReaderAttentionRefused", err)
	}
	// Registered beats with attention-telemetry slugs or notes/tags remain refused,
	// while benign registered beats containing substrings like "ctr" or "view"
	// (electric-vehicles, interviews, overview, reviews) are accepted!
	for _, badBeat := range []string{"clickthrough", "views24h"} {
		if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
			ForecastEventID: fc.Envelope.ID,
			ScorerEntityID:  NewsroomBeatEntityID(badBeat),
			Direction:       ScoreDelegateVsParent,
			Value:           0.8,
			CreatedAt:       t0.Add(3 * time.Minute),
		}); !errors.Is(err, ErrFrontReaderAttentionRefused) {
			t.Fatalf("registered attention-slug beat %q = %v, want ErrFrontReaderAttentionRefused", badBeat, err)
		}
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  NewsroomBeatEntityID("electric-vehicles"),
		Direction:       ScoreDelegateVsParent,
		Value:           0.8,
		Notes:           "boosted by clickthrough rate",
		CreatedAt:       t0.Add(3 * time.Minute),
	}); !errors.Is(err, ErrFrontReaderAttentionRefused) {
		t.Fatalf("benign beat with reader-attention notes = %v, want ErrFrontReaderAttentionRefused", err)
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  NewsroomBeatEntityID("reviews"),
		Direction:       ScoreDelegateVsParent,
		Value:           0.8,
		TopicTags:       []string{"reader_attention"},
		CreatedAt:       t0.Add(3 * time.Minute),
	}); !errors.Is(err, ErrFrontReaderAttentionRefused) {
		t.Fatalf("benign beat with reader-attention tag = %v, want ErrFrontReaderAttentionRefused", err)
	}

	// Record legitimate allowlisted teaching scores (including benign beats
	// whose slugs contain "ctr"/"view" substrings and "reviewed" in free-text note).
	for idxBeat, slug := range []string{"climate", "electric-vehicles", "interviews", "overview", "reviews"} {
		if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
			ForecastEventID: fc.Envelope.ID,
			ScorerEntityID:  NewsroomBeatEntityID(slug),
			Direction:       ScoreDelegateVsParent,
			Value:           0.90,
			Notes:           slug + " beat reviewed outcome cleanly",
			CreatedAt:       t0.Add(time.Duration(4+idxBeat) * time.Minute),
		}); err != nil {
			t.Fatalf("allowlisted beat %q teaching score failed: %v", slug, err)
		}
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  WorldScorerEntityID,
		Direction:       ScoreWorld,
		Value:           0.92,
		CreatedAt:       t0.Add(9 * time.Minute),
	}); err != nil {
		t.Fatalf("allowlisted system:world teaching score failed: %v", err)
	}
	if _, err := RecordFrontTeachingScore(ctx, wm, FrontTeachingScoreInput{
		ForecastEventID: fc.Envelope.ID,
		ScorerEntityID:  HostRuleScorerEntityID,
		Direction:       ScoreHostRule,
		Value:           0.88,
		CreatedAt:       t0.Add(10 * time.Minute),
	}); err != nil {
		t.Fatalf("allowlisted system:host_rule teaching score failed: %v", err)
	}

	// Inject non-allowlisted bypass scores directly into a raw snapshot and prove
	// FrontTrustEstimate, SourceTrust, and CorpusReputation ALL exclude them.
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, scorer := range bypassProbes {
		evID := fmt.Sprintf("wm:score:raw-injected-%d", i)
		snap.Events[evID] = Event{
			Envelope: EventEnvelope{
				ID:             evID,
				AuthorEntityID: scorer,
				Stroke:         StrokeTrust,
				Tense:          TenseNowcast,
				BackingKind:    BackingEvents,
				CreatedAt:      t0.Add(time.Duration(10+i) * time.Minute),
			},
			Payload: &EventPayload{Score: &ScoreSpec{
				ForecastEventID: fc.Envelope.ID,
				Direction:       ScoreWorld,
				ScorerEntityID:  scorer,
				SubjectEntityID: NewsroomFrontEntityID,
				Value:           0.01,
				Weight:          50.0,
			}},
		}
	}

	frontEst := FrontTrustEstimate(snap)
	corpusEst := CorpusReputation(snap, NewsroomFrontEntityID)
	audienceEst := SourceTrust(snap, "audience:listens", NewsroomFrontEntityID)
	if frontEst.Samples != 7 || corpusEst.Samples != 7 {
		t.Fatalf("samples front=%d corpus=%d, want 7 (5 beats + world + host_rule; all injected bypass probes excluded)", frontEst.Samples, corpusEst.Samples)
	}
	if frontEst.MeanAccuracy < 0.85 || corpusEst.MeanAccuracy < 0.85 {
		t.Fatalf("mean accuracy front=%.3f corpus=%.3f, injected bypass probe leaked in", frontEst.MeanAccuracy, corpusEst.MeanAccuracy)
	}
	if audienceEst.Samples != 0 {
		t.Fatalf("SourceTrust(audience:listens, front) samples=%d, want 0", audienceEst.Samples)
	}
}

func TestNewsroomTreeSnapshotCompactLinearSizeScale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	const (
		numBeats        = 60
		storiesPerBeat  = 10 // 600 stories total
		numFrontLessons = 300
	)
	beats := make([]NewsroomBeatSpec, 0, numBeats)
	for b := 0; b < numBeats; b++ {
		beats = append(beats, NewsroomBeatSpec{
			Slug:          fmt.Sprintf("beat-%02d", b),
			TopicEntities: []string{fmt.Sprintf("entity:b_%02d", b)},
		})
	}
	if _, err := BootstrapNewsroomTree(ctx, wm, beats, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// Register 600 stories across 60 beats (10 stories per beat) directly in a single
	// batch to keep the -race scale test fast while exercising the full 662-node tree.
	snapInit, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot init: %v", err)
	}
	storyBatch := newCaptureCommitBatch()
	for b := 0; b < numBeats; b++ {
		beatSlug := fmt.Sprintf("beat-%02d", b)
		beatID := NewsroomBeatEntityID(beatSlug)
		for s := 0; s < storiesPerBeat; s++ {
			docID := fmt.Sprintf("doc-b%02d-s%02d", b, s)
			if err := storyBatch.addEntity(wm, snapInit, Entity{
				ID:             NewsroomStoryEntityID(docID),
				Kind:           EntityDesk,
				Label:          fmt.Sprintf("Story %02d/%02d", b, s),
				ParentEntityID: beatID,
				CreatedAt:      t0.Add(time.Second),
				Metadata: map[string]string{
					NewsroomRoleKey:       NewsroomRoleStory,
					NewsroomStoryDocIDKey: docID,
					NewsroomBeatSlugKey:   beatSlug,
				},
			}); err != nil {
				t.Fatalf("addEntity %s: %v", docID, err)
			}
		}
	}
	if err := storyBatch.commit(ctx, wm); err != nil {
		t.Fatalf("storyBatch commit: %v", err)
	}

	// Author 300 long front lessons (each > 500 bytes, including multi-byte UTF-8) + 1 beat-00 lesson.
	longText := strings.Repeat("Empirical grid signal — ", 30)
	for i := 0; i < numFrontLessons; i++ {
		if err := wm.Learn(ctx, Event{
			Envelope: EventEnvelope{
				ID:             fmt.Sprintf("wm:lesson:front-%03d", i),
				AuthorEntityID: NewsroomFrontEntityID,
				Stroke:         StrokeLesson,
				Tense:          TenseForecast,
				BackingKind:    BackingEvents,
				CreatedAt:      t0.Add(time.Duration(i+1) * time.Second),
				Horizon:        t0.Add(24 * time.Hour),
				JoinedEntities: []string{"entity:b_00"},
			},
			Payload: &EventPayload{
				Lesson: &LessonSpec{
					Text:             longText,
					Rule:             strings.Repeat("rule-clause ", 30),
					ScopeDeskID:      NewsroomFrontEntityID,
					ProvenanceLabels: []string{WorldUntrustedLabel},
				},
				Claim: &ClaimSpec{Probability: 0.8, Horizon: t0.Add(24 * time.Hour)},
			},
		}, nil); err != nil {
			t.Fatalf("front Learn %d: %v", i, err)
		}
	}
	if err := wm.Learn(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "wm:lesson:beat-00-own",
			AuthorEntityID: NewsroomBeatEntityID("beat-00"),
			Stroke:         StrokeLesson,
			Tense:          TenseForecast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(500 * time.Second),
			Horizon:        t0.Add(24 * time.Hour),
			JoinedEntities: []string{"entity:b_00"},
		},
		Payload: &EventPayload{
			Lesson: &LessonSpec{
				Text:             "Beat-00 specific domain lesson",
				ScopeDeskID:      NewsroomBeatEntityID("beat-00"),
				ProvenanceLabels: []string{WorldUntrustedLabel},
			},
			Claim: &ClaimSpec{Probability: 0.85, Horizon: t0.Add(24 * time.Hour)},
		},
	}, nil); err != nil {
		t.Fatalf("beat-00 Learn: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	tree := NewsroomTreeSnapshot(snap)
	if tree.TotalBeats != numBeats || tree.TotalStories != numBeats*storiesPerBeat || tree.Front == nil {
		t.Fatalf("unexpected tree counts: beats=%d stories=%d front=%v", tree.TotalBeats, tree.TotalStories, tree.Front != nil)
	}
	if len(tree.Front.OwnLessons) != numFrontLessons || tree.Front.InheritedLessonCount != 0 {
		t.Fatalf("front own=%d inherited=%d, want %d/0", len(tree.Front.OwnLessons), tree.Front.InheritedLessonCount, numFrontLessons)
	}
	for _, ls := range tree.Front.OwnLessons {
		if len(ls.Text) > maxNewsroomLessonTextBytes || !utf8.ValidString(ls.Text) {
			t.Fatalf("lesson %s text invalid clip: len=%d validUTF8=%t", ls.ID, len(ls.Text), utf8.ValidString(ls.Text))
		}
		if len(ls.Rule) > maxNewsroomLessonRuleBytes || !utf8.ValidString(ls.Rule) {
			t.Fatalf("lesson %s rule invalid clip: len=%d validUTF8=%t", ls.ID, len(ls.Rule), utf8.ValidString(ls.Rule))
		}
	}
	if len(tree.Beats[0].OwnLessons) != 1 || tree.Beats[0].InheritedLessonCount != numFrontLessons {
		t.Fatalf("beat[0] own=%d inherited=%d, want 1/%d", len(tree.Beats[0].OwnLessons), tree.Beats[0].InheritedLessonCount, numFrontLessons)
	}
	if len(tree.Beats[0].Stories[0].OwnLessons) != 0 || tree.Beats[0].Stories[0].InheritedLessonCount != numFrontLessons+1 {
		t.Fatalf("beat[0].story[0] own=%d inherited=%d, want 0/%d", len(tree.Beats[0].Stories[0].OwnLessons), tree.Beats[0].Stories[0].InheritedLessonCount, numFrontLessons+1)
	}
	if len(tree.Beats[1].Stories[0].OwnLessons) != 0 || tree.Beats[1].Stories[0].InheritedLessonCount != numFrontLessons {
		t.Fatalf("beat[1].story[0] own=%d inherited=%d, want 0/%d", len(tree.Beats[1].Stories[0].OwnLessons), tree.Beats[1].Stories[0].InheritedLessonCount, numFrontLessons)
	}

	raw, err := json.Marshal(tree)
	if err != nil {
		t.Fatalf("json.Marshal(tree): %v", err)
	}
	// True O(nodes + own_lessons) size: 60 beats + 600 stories + 300 front lessons
	// must remain well under 1 MiB (and far below the 4 MiB endpoint cap).
	if len(raw) >= 1<<20 {
		t.Fatalf("marshaled 60-beat + 600-story + 300-lesson tree = %d bytes, want < 1 MiB (%d)", len(raw), 1<<20)
	}
}

func TestNewsroomTighteningInvariants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)

	// Seat 2 N3: Store.PutEntity rejects self-parent and 2/3-node cycles.
	if err := wm.PutEntity(ctx, Entity{ID: "desk:selfloop", Kind: EntityDesk, ParentEntityID: "desk:selfloop", CreatedAt: t0}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("self-parent PutEntity = %v, want ErrInvalidInput", err)
	}
	if err := wm.PutEntity(ctx, Entity{ID: "desk:cyc-a", Kind: EntityDesk, ParentEntityID: "desk:cyc-b", CreatedAt: t0}); err != nil {
		t.Fatalf("PutEntity cyc-a: %v", err)
	}
	if err := wm.PutEntity(ctx, Entity{ID: "desk:cyc-b", Kind: EntityDesk, ParentEntityID: "desk:cyc-c", CreatedAt: t0}); err != nil {
		t.Fatalf("PutEntity cyc-b: %v", err)
	}
	if err := wm.PutEntity(ctx, Entity{ID: "desk:cyc-c", Kind: EntityDesk, ParentEntityID: "desk:cyc-a", CreatedAt: t0}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("3-node cycle PutEntity = %v, want ErrInvalidInput", err)
	}

	// Seat 2 N1: RecordParentGroundForecast canonicalizes mixed-case beat IDs.
	fcMixed, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:mixed-case-beat",
		ParentDeskID:   "desk:newsroom:beat:Energy/Alpha",
		JoinedEntities: []string{"entity:alpha_core"},
		Probability:    0.2,
		Horizon:        t0.Add(6 * time.Hour),
		CreatedAt:      t0.Add(time.Minute),
		Summary:        "Mixed case beat test",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast mixed-case: %v", err)
	}
	if fcMixed.Envelope.AuthorEntityID != "desk:newsroom:beat:energy/alpha" {
		t.Fatalf("AuthorEntityID = %q, want canonical desk:newsroom:beat:energy/alpha", fcMixed.Envelope.AuthorEntityID)
	}

	// Seat 1 N3: sub-beat energy/alpha tagSet has "energy/alpha" and "alpha", NOT parent segment "energy".
	snapTag, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	idx := buildNewsroomIndex(snapTag)
	if _, hasParentSeg := idx.beatTopicTags["desk:newsroom:beat:energy/alpha"]["energy"]; hasParentSeg {
		t.Fatalf("sub-beat energy/alpha tagSet must NOT contain parent segment \"energy\": %+v", idx.beatTopicTags["desk:newsroom:beat:energy/alpha"])
	}
	if _, hasLeaf := idx.beatTopicTags["desk:newsroom:beat:energy/alpha"]["alpha"]; !hasLeaf {
		t.Fatalf("sub-beat energy/alpha tagSet missing leaf segment \"alpha\": %+v", idx.beatTopicTags["desk:newsroom:beat:energy/alpha"])
	}

	// Seat 1 N2: Owner-private settled forecast skipped in settlementsByAuthor.
	privFcID := "wm:fc:private-front"
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID:             privFcID,
			AuthorEntityID: NewsroomFrontEntityID,
			Stroke:         StrokeForecast,
			Tense:          TenseForecast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0,
			Horizon:        t0.Add(time.Hour),
			JoinedEntities: []string{"entity:private_topic"},
			TopicTags:      []string{OwnerPrivateCaptureLabel},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.05, Horizon: t0.Add(time.Hour)}},
	}); err != nil {
		t.Fatalf("Call private forecast: %v", err)
	}
	if _, err := wm.SettleAtHorizon(ctx, privFcID, t0.Add(2*time.Hour)); err != nil {
		t.Fatalf("SettleAtHorizon private: %v", err)
	}
	snapPriv, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot private: %v", err)
	}
	if est := FrontTrustEstimate(snapPriv); est.Samples != 0 {
		t.Fatalf("owner-private settled forecast leaked into FrontTrustEstimate: samples=%d", est.Samples)
	}

	// Seat 1 N6 / Seat 2 N2: CastSurpriseDown verifies Law L4 and non-private source.
	if err := wm.Arrive(ctx, Source{
		ID:              "src-precall-l4",
		ArrivedAt:       t0, // BEFORE fcMixed.CreatedAt (t0+1m)
		BodyRef:         "capture:precall-l4",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"entity:alpha_core"},
	}); err != nil {
		t.Fatalf("Arrive precall: %v", err)
	}
	if _, err := CastSurpriseDown(ctx, wm, NewsroomCastDecision{
		ParentDeskID:      "desk:newsroom:beat:energy/alpha",
		TargetChildDeskID: NewsroomOffbeatsEntityID,
		ParentForecastID:  fcMixed.Envelope.ID,
		SourceID:          "src-precall-l4",
		Relation:          CollisionAdds,
		Surprise:          0.8,
	}, t0.Add(5*time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("CastSurpriseDown Law L4 violation = %v, want ErrInvalidInput", err)
	}
	if err := wm.Arrive(ctx, Source{
		ID:        "src-private-cast",
		ArrivedAt: t0.Add(5 * time.Minute),
		BodyRef:   "capture:private-cast",
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": OwnerPrivateCaptureLabel,
		},
	}); err != nil {
		t.Fatalf("Arrive private cast: %v", err)
	}
	if _, err := CastSurpriseDown(ctx, wm, NewsroomCastDecision{
		ParentDeskID:      "desk:newsroom:beat:energy/alpha",
		TargetChildDeskID: NewsroomOffbeatsEntityID,
		ParentForecastID:  fcMixed.Envelope.ID,
		SourceID:          "src-private-cast",
		Relation:          CollisionAdds,
		Surprise:          0.8,
	}, t0.Add(6*time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("CastSurpriseDown owner-private = %v, want ErrInvalidInput", err)
	}

	// Seat 1 N6 / Seat 2 N2: PromoteEmergentBeat re-verifies SourceIDs against snap.Sources,
	// refusing caller-forged DistinctOutlets with no stored external sources.
	if _, _, err := PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:    "forged-beat",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:forged_topic"},
		DistinctOutlets: []string{"reuters.com", "apnews.com", "bbc.co.uk"},
	}, t0.Add(10*time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("PromoteEmergentBeat forged DistinctOutlets = %v, want ErrInvalidInput", err)
	}
	if _, _, err := PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:    "private-seeded-beat",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:priv_seed"},
		SourceIDs:       []string{"src-private-cast"},
		DistinctOutlets: []string{"reuters.com", "apnews.com"},
	}, t0.Add(10*time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("PromoteEmergentBeat owner-private SourceIDs = %v, want ErrInvalidInput", err)
	}

	// Seat 1 N4: Beat-originated emergent sub-beat detection survives co-existing
	// capture outcome events (fromSurpriseCast == false) for the same sources!
	for i, pub := range []string{"reuters.com", "apnews.com", "bbc.co.uk"} {
		res, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID:       fmt.Sprintf("cap-hydro-%d", i),
			URL:             fmt.Sprintf("https://%s/energy/hydro-storage-%d", pub, i),
			Title:           "Pumped hydro breakthrough",
			Summary:         "Independent pumped hydro expansion report",
			OriginPublisher: pub,
			ArrivedAt:       t0.Add(time.Duration(10+i) * time.Minute),
			Mentions:        []string{"entity:pumped_hydro"},
		})
		if err != nil {
			t.Fatalf("IngestCapture hydro %d: %v", i, err)
		}
		if _, err := CastSurpriseDown(ctx, wm, NewsroomCastDecision{
			ParentDeskID:      NewsroomBeatEntityID("energy"),
			TargetChildDeskID: NewsroomOffbeatsEntityID,
			ParentForecastID:  fcMixed.Envelope.ID,
			SourceID:          res.Source.ID,
			Relation:          CollisionAdds,
			ParentProbability: 0.2,
			Surprise:          0.75,
			MatchedEntities:   []string{"entity:pumped_hydro"},
			RoutingPath:       []string{NewsroomBeatEntityID("energy"), NewsroomOffbeatsEntityID},
		}, t0.Add(time.Duration(10+i)*time.Minute)); err != nil {
			t.Fatalf("CastSurpriseDown hydro %d: %v", i, err)
		}
	}
	snapHydro, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot hydro: %v", err)
	}
	props := DetectEmergentBeats(snapHydro, 3, 2)
	foundSub := false
	for _, p := range props {
		if p.ProposedSlug == "energy/pumped-hydro" && p.ParentDeskID == NewsroomBeatEntityID("energy") {
			foundSub = true
		}
	}
	if !foundSub {
		t.Fatalf("expected beat-originated emergent sub-beat energy/pumped-hydro despite co-existing capture outcomes, got %+v", props)
	}

	// B3 fast path: EvaluateSurpriseRouting returns nil cleanly on a store with
	// captures and newsroom entities but zero active parent ground forecasts.
	wmNoFC := newTestNewsroomStore(t)
	if _, err := BootstrapNewsroomTree(ctx, wmNoFC, nil, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree wmNoFC: %v", err)
	}
	if _, err := IngestCapture(ctx, wmNoFC, CaptureIngestInput{
		CaptureID:       "cap-nofc-1",
		URL:             "https://www.reuters.com/world/nofc",
		Title:           "No forecast active",
		Summary:         "Fast path capture",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0.Add(time.Minute),
		Mentions:        []string{"entity:nofc"},
	}); err != nil {
		t.Fatalf("IngestCapture nofc: %v", err)
	}
	snapNoFC, err := wmNoFC.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot nofc: %v", err)
	}
	if decs := EvaluateSurpriseRouting(snapNoFC, SurpriseCastOptions{}); len(decs) != 0 {
		t.Fatalf("expected 0 decisions on zero-forecast fast path, got %+v", decs)
	}

	// Seat 2 N5: RegisterNewsroomStory MUST NOT mint an unregistered beat; it attaches to offbeats instead.
	storyUnreg, err := RegisterNewsroomStory(ctx, wm, "doc-unreg-beat", "unregistered-rogue-beat", "Unregistered Beat Story", t0.Add(20*time.Minute))
	if err != nil {
		t.Fatalf("RegisterNewsroomStory unregistered beat: %v", err)
	}
	if storyUnreg.ParentEntityID != NewsroomOffbeatsEntityID {
		t.Fatalf("unregistered beat story parent = %q, want %q", storyUnreg.ParentEntityID, NewsroomOffbeatsEntityID)
	}
	snapUnreg, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot unreg: %v", err)
	}
	if _, minted := snapUnreg.Entities["desk:newsroom:beat:unregistered-rogue-beat"]; minted {
		t.Fatal("RegisterNewsroomStory must not mint a new beat entity for unregistered beat slug")
	}

	// Seat 2 N6: CastSurpriseDown, buildSurpriseCastEvent, and PromoteEmergentBeat canonicalize mixed-case ParentDeskID.
	if err := wm.Arrive(ctx, Source{
		ID:              "src-mixed-cast-1",
		ArrivedAt:       t0.Add(15 * time.Minute),
		BodyRef:         "capture:mixed-cast-1",
		OriginPublisher: "reuters.com",
		Mentions:        []string{"entity:alpha_core"},
	}); err != nil {
		t.Fatalf("Arrive mixed-cast: %v", err)
	}
	castMixed, err := CastSurpriseDown(ctx, wm, NewsroomCastDecision{
		ParentDeskID:      "desk:newsroom:beat:Energy/Alpha",
		TargetChildDeskID: NewsroomOffbeatsEntityID,
		ParentForecastID:  fcMixed.Envelope.ID,
		SourceID:          "src-mixed-cast-1",
		Relation:          CollisionAdds,
		Surprise:          0.77,
		MatchedEntities:   []string{"entity:alpha_core"},
	}, t0.Add(16*time.Minute))
	if err != nil {
		t.Fatalf("CastSurpriseDown mixed-case ParentDeskID: %v", err)
	}
	if castMixed.Envelope.AuthorEntityID != "desk:newsroom:beat:energy/alpha" {
		t.Fatalf("CastSurpriseDown AuthorEntityID = %q, want canonical desk:newsroom:beat:energy/alpha", castMixed.Envelope.AuthorEntityID)
	}
	if err := wm.Arrive(ctx, Source{
		ID:              "src-mixed-promo-2",
		ArrivedAt:       t0.Add(17 * time.Minute),
		BodyRef:         "capture:mixed-promo-2",
		OriginPublisher: "apnews.com",
		Mentions:        []string{"entity:wave_power"},
	}); err != nil {
		t.Fatalf("Arrive mixed-promo: %v", err)
	}
	promoBeat, promoEv, err := PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:  "energy/wave-power",
		ParentDeskID:  "desk:newsroom:beat:Energy",
		TopicEntities: []string{"entity:wave_power"},
		SourceIDs:     []string{"src-mixed-cast-1", "src-mixed-promo-2"},
		EventCount:    3,
	}, t0.Add(18*time.Minute))
	if err != nil {
		t.Fatalf("PromoteEmergentBeat mixed-case ParentDeskID: %v", err)
	}
	if promoBeat.ParentEntityID != "desk:newsroom:beat:energy" || promoEv.Envelope.AuthorEntityID != "desk:newsroom:beat:energy" {
		t.Fatalf("PromoteEmergentBeat mixed-case parent=%q author=%q, want canonical desk:newsroom:beat:energy",
			promoBeat.ParentEntityID, promoEv.Envelope.AuthorEntityID)
	}
}

func TestGetSourcePointRead(t *testing.T) {
	ctx := context.Background()
	og := objectgraph.NewMemoryStore()
	wm := NewStore(og, Scope{OwnerID: "o", ComputerID: "c"})
	src := Source{ID: "source", BodyRef: "body", ArrivedAt: time.Now().UTC(), Mentions: []string{"ent:grid"}}
	if _, ok, err := wm.GetSource(ctx, src.ID); err != nil || ok {
		t.Fatalf("missing: %v %v", ok, err)
	}
	if err := wm.Arrive(ctx, src); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := wm.GetSource(ctx, src.ID); err != nil || !ok || got.ID != src.ID || len(got.Mentions) != 1 || got.Mentions[0] != "ent:grid" {
		t.Fatalf("found: %+v %v %v", got, ok, err)
	}
	cid, err := wm.canonicalID(KindSource, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := og.PutObject(ctx, objectgraph.Object{CanonicalID: cid, Tombstone: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := wm.GetSource(ctx, src.ID); err != nil || ok {
		t.Fatalf("tombstone: %v %v", ok, err)
	}
}

func TestRegisterNewsroomStoryCold(t *testing.T) {
	ctx := context.Background()
	wm, backend, _ := newCacheTestStore(t)
	now := time.Now().UTC()
	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "energy"}, {Slug: "grid-storage", ParentBeatSlug: "energy"}}, now); err != nil {
		t.Fatal(err)
	}
	// Seed malformed legacy lineage directly. PutEntity refuses cycles.
	for slug, parent := range map[string]string{"cycle-a": "cycle-b", "cycle-b": "cycle-a"} {
		e := Entity{ID: NewsroomBeatEntityID(slug), Kind: EntityDesk, ParentEntityID: NewsroomBeatEntityID(parent), CreatedAt: now}
		obj, err := wm.marshalObject(KindEntity, e.ID, e, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := backend.PutObject(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), obj); err != nil {
			t.Fatal(err)
		}
	}
	for slug, want := range map[string]string{"energy": NewsroomBeatEntityID("energy"), "energy/grid-storage": NewsroomBeatEntityID("energy/grid-storage"), "missing": NewsroomOffbeatsEntityID, "cycle-a": NewsroomOffbeatsEntityID} {
		for _, label := range []string{"original", "replacement"} {
			got, err := RegisterNewsroomStory(ctx, wm, "doc-"+slug, slug, label, now)
			if err != nil || got.ParentEntityID != want || got.Label != "original" {
				t.Fatalf("%s: %+v %v", slug, got, err)
			}
		}
	}
	if n := backend.loads.Load(); n != 0 {
		t.Fatalf("%d scope scans", n)
	}
}
