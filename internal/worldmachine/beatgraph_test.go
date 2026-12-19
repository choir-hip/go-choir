package worldmachine

import (
	"context"
	"testing"
	"time"
)

// Failure list for K15 sparse hierarchical beat graph (slice 3a), written
// before the tests and implementation:
//
//   F1. A sparse seeded spine ai -> ai/multi-agent-systems ->
//       ai/multi-agent-systems/choir must route a story carrying only a leaf
//       topic entity (entity:choir_agents) or tag ("choir") to the deepest
//       leaf beat even though ai itself lists only general topics. Before
//       subtreeTopics + ResolveBeat, matchChildBeat inspected direct children's
//       own topics only, so the leaf was unreachable.
//   F2. A generic ai story (entity:ai_general) must attach to ai without
//       creating any sibling beat such as ai/robotics; routing is pure and
//       never mints beats.
//   F3. An unmatched story must resolve to desk:newsroom:offbeats with an
//       empty slug path.
//   F4. Surprise routing (evaluateSurpriseRoutingIndexed / EvaluateSurpriseRouting)
//       must reuse ResolveBeat so deep seeded beats are reached.
//   F5. BeatLifecycle must derive seed when a beat subtree has no stories,
//       forecasts or promotion events, active otherwise, and let a written
//       lifecycle event win with latest by (CreatedAt, ID).
//   F6. A dormant deepest match must fall back to the nearest non-dormant beat
//       ancestor; if every matched beat is dormant, routing returns offbeats.
//       Tree views must expose Lifecycle, BeatOrigin and FoldedStoryCount.

func seedSparseBeatSpine(t *testing.T, wm *Store, at time.Time) {
	t.Helper()
	ctx := context.Background()
	specs := []NewsroomBeatSpec{
		{
			Slug:          "ai",
			Label:         "AI",
			TopicEntities: []string{"entity:ai_general"},
			TopicTags:     []string{"ai-general"},
			BeatOrigin:    BeatOriginOwnerSeed,
			SeedRef:       "owner-act-seed-1",
		},
		{
			Slug:          "ai/multi-agent-systems",
			Label:         "Multi-Agent Systems",
			TopicEntities: []string{"entity:mas_general"},
			BeatOrigin:    BeatOriginOwnerSeed,
			SeedRef:       "owner-act-seed-1",
		},
		{
			Slug:          "ai/multi-agent-systems/choir",
			Label:         "Choir",
			TopicEntities: []string{"entity:choir_agents"},
			TopicTags:     []string{"choir"},
			BeatOrigin:    BeatOriginOwnerSeed,
			SeedRef:       "owner-act-seed-1",
		},
	}
	for _, spec := range specs {
		if _, err := RegisterNewsroomBeat(ctx, wm, spec, at); err != nil {
			t.Fatalf("RegisterNewsroomBeat %s: %v", spec.Slug, err)
		}
	}
}

func findBeatNode(nodes []NewsroomNodeView, entityID string) *NewsroomNodeView {
	for i := range nodes {
		if nodes[i].EntityID == entityID {
			return &nodes[i]
		}
		if found := findBeatNode(nodes[i].SubBeats, entityID); found != nil {
			return found
		}
	}
	return nil
}

func callTestBeatLifecycleEvent(t *testing.T, wm *Store, beatID, parentID, eventID string, state BeatLifecycleState, at time.Time) {
	t.Helper()
	ctx := context.Background()
	ev := Event{
		Envelope: EventEnvelope{
			ID:             eventID,
			AuthorEntityID: parentID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingClaim,
			CreatedAt:      at.UTC(),
			JoinedEntities: normalizeIDs([]string{parentID, beatID}),
			TopicTags:      normalizeIDs([]string{NewsroomBeatLifecycleTag, "beat:" + NewsroomBeatSlug(beatID), "lifecycle:" + string(state)}),
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability: 1.0,
				TargetKind:  NewsroomBeatLifecycleTargetKind,
				Summary:     "test lifecycle " + string(state),
			},
		},
	}
	if err := wm.Call(ctx, ev); err != nil {
		t.Fatalf("Call beat lifecycle event %s: %v", eventID, err)
	}
}

func TestBeatGraphResolveDeepestLiveAncestorAndSparseSpine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	// Metadata stamped at creation only.
	for _, slug := range []string{"ai", "ai/multi-agent-systems", "ai/multi-agent-systems/choir"} {
		ent, ok := snap.Entities[NewsroomBeatEntityID(slug)]
		if !ok {
			t.Fatalf("missing seeded beat %s", slug)
		}
		if ent.Metadata[NewsroomBeatOriginKey] != string(BeatOriginOwnerSeed) {
			t.Fatalf("beat %s beat_origin = %q, want owner_seed", slug, ent.Metadata[NewsroomBeatOriginKey])
		}
		if ent.Metadata[NewsroomSeedRefKey] != "owner-act-seed-1" {
			t.Fatalf("beat %s seed_ref = %q, want owner-act-seed-1", slug, ent.Metadata[NewsroomSeedRefKey])
		}
	}

	idx := buildNewsroomIndex(snap)
	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")

	// F1: leaf entity routes directly to the deep seeded beat even though ai
	// lists only general topics.
	beatID, slugPath := ResolveBeat(idx, []string{"entity:choir_agents"}, nil)
	if beatID != leaf || slugPath != "ai/multi-agent-systems/choir" {
		t.Fatalf("ResolveBeat(leaf entity) = (%q, %q), want (%q, %q)", beatID, slugPath, leaf, "ai/multi-agent-systems/choir")
	}
	// Tag-only match reaches the leaf via subtree tags too.
	beatID, slugPath = ResolveBeat(idx, nil, []string{"choir"})
	if beatID != leaf || slugPath != "ai/multi-agent-systems/choir" {
		t.Fatalf("ResolveBeat(choir tag) = (%q, %q), want (%q, %q)", beatID, slugPath, leaf, "ai/multi-agent-systems/choir")
	}

	// F2: generic ai story resolves to ai without creating any sibling beat.
	beforeEntities := len(snap.Entities)
	beatID, slugPath = ResolveBeat(idx, []string{"entity:ai_general"}, nil)
	if beatID != NewsroomBeatEntityID("ai") || slugPath != "ai" {
		t.Fatalf("ResolveBeat(generic ai) = (%q, %q), want (desk:newsroom:beat:ai, ai)", beatID, slugPath)
	}
	if len(snap.Entities) != beforeEntities {
		t.Fatalf("ResolveBeat mutated snapshot entities: before=%d after=%d", beforeEntities, len(snap.Entities))
	}
	if _, exists := snap.Entities[NewsroomBeatEntityID("ai/robotics")]; exists {
		t.Fatal("ResolveBeat created an ai/robotics sibling beat")
	}

	// F3: unmatched story routes to offbeats with empty slug path.
	beatID, slugPath = ResolveBeat(idx, []string{"entity:unknown_xyz"}, []string{"unrelated"})
	if beatID != NewsroomOffbeatsEntityID || slugPath != "" {
		t.Fatalf("ResolveBeat(unmatched) = (%q, %q), want (%q, \"\")", beatID, slugPath, NewsroomOffbeatsEntityID)
	}

	// Tree view exposes lifecycle (derived seed before any story/forecast),
	// beat origin, and zero folded stories.
	tree := NewsroomTreeSnapshot(snap)
	leafNode := findBeatNode(tree.Beats, leaf)
	if leafNode == nil {
		t.Fatalf("leaf beat %s missing from tree beats: %+v", leaf, tree.Beats)
	}
	if leafNode.Lifecycle != BeatLifecycleSeed {
		t.Fatalf("leaf lifecycle = %q, want seed", leafNode.Lifecycle)
	}
	if leafNode.BeatOrigin != BeatOriginOwnerSeed {
		t.Fatalf("leaf beat_origin = %q, want owner_seed", leafNode.BeatOrigin)
	}
	if leafNode.FoldedStoryCount != 0 {
		t.Fatalf("leaf folded_story_count = %d, want 0", leafNode.FoldedStoryCount)
	}
}

func TestBeatGraphSurpriseRoutingReachesDeepSeededBeat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)

	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	fc, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:choir-deep",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:choir_agents"},
		Probability:    0.15,
		Horizon:        t0.Add(12 * time.Hour),
		CreatedAt:      t0.Add(time.Minute),
		Summary:        "Low chance of a Choir orchestration protocol release today",
	})
	if err != nil {
		t.Fatalf("RecordParentGroundForecast: %v", err)
	}
	res, err := IngestCapture(ctx, wm, CaptureIngestInput{
		CaptureID:       "cap-choir-surprise",
		URL:             "https://www.reuters.com/technology/choir-protocol-now",
		Title:           "Choir multi-agent protocol ships",
		Summary:         "Surprising release contradicts calm forecast.",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0.Add(5 * time.Minute),
		Mentions:        []string{"entity:choir_agents"},
		ClassifyCollision: func(_ Source, _ NeighborhoodItem) (CollisionRelation, float64, string) {
			return CollisionContradicts, 0.15, "contradicts low-probability forecast"
		},
	})
	if err != nil {
		t.Fatalf("IngestCapture: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	decisions := EvaluateSurpriseRouting(snap, SurpriseCastOptions{OnlySourceIDs: []string{res.Source.ID}})
	if len(decisions) != 1 {
		t.Fatalf("got %d surprise decisions, want 1: %+v", len(decisions), decisions)
	}
	d := decisions[0]
	if d.ParentForecastID != fc.Envelope.ID {
		t.Fatalf("decision parent forecast = %q, want %q", d.ParentForecastID, fc.Envelope.ID)
	}
	if d.TargetBeatDeskID != leaf {
		t.Fatalf("TargetBeatDeskID = %q, want deep seeded leaf %q (path=%v)", d.TargetBeatDeskID, leaf, d.RoutingPath)
	}
	if d.TargetChildDeskID != NewsroomBeatEntityID("ai") {
		t.Fatalf("TargetChildDeskID = %q, want top-level child ai", d.TargetChildDeskID)
	}
	wantPath := []string{
		NewsroomFrontEntityID,
		NewsroomBeatEntityID("ai"),
		NewsroomBeatEntityID("ai/multi-agent-systems"),
		leaf,
	}
	if len(d.RoutingPath) != len(wantPath) {
		t.Fatalf("RoutingPath = %v, want %v", d.RoutingPath, wantPath)
	}
	for i := range wantPath {
		if d.RoutingPath[i] != wantPath[i] {
			t.Fatalf("RoutingPath[%d] = %q, want %q (full=%v)", i, d.RoutingPath[i], wantPath[i], d.RoutingPath)
		}
	}
}

func TestBeatGraphLifecycleDerivedStatesAndLatestEvent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)

	// Derived seed: no stories, forecasts or promotion events.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "untouched", BeatOrigin: BeatOriginOwnerSeed}, t0); err != nil {
		t.Fatalf("Register untuoched: %v", err)
	}
	// Derived active via story.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "has-story", BeatOrigin: BeatOriginOwnerSeed}, t0); err != nil {
		t.Fatalf("Register has-story: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-life-1", "has-story", "Life Story", t0.Add(time.Minute)); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}
	// Derived active via forecast authored by the beat.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "has-forecast", BeatOrigin: BeatOriginOwnerSeed}, t0); err != nil {
		t.Fatalf("Register has-forecast: %v", err)
	}
	if _, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "wm:ground:has-forecast:1",
		ParentDeskID:   NewsroomBeatEntityID("has-forecast"),
		JoinedEntities: []string{"entity:life_topic"},
		Probability:    0.6,
		Horizon:        t0.Add(12 * time.Hour),
		CreatedAt:      t0.Add(time.Minute),
		Summary:        "forecast",
	}); err != nil {
		t.Fatalf("RecordParentGroundForecast: %v", err)
	}
	// Derived active via promotion event.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "has-promo", BeatOrigin: BeatOriginOwnerSeed}, t0); err != nil {
		t.Fatalf("Register has-promo: %v", err)
	}
	promo := Event{
		Envelope: EventEnvelope{
			ID:             "wm:test:promo:has-promo",
			AuthorEntityID: NewsroomFrontEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0.Add(time.Minute),
			JoinedEntities: normalizeIDs([]string{NewsroomFrontEntityID, NewsroomBeatEntityID("has-promo")}),
			TopicTags:      normalizeIDs([]string{NewsroomBeatPromotionTag, "beat:has-promo"}),
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: NewsroomBeatPromotionTargetKind, Summary: "promoted"}},
	}
	if err := wm.Call(ctx, promo); err != nil {
		t.Fatalf("Call promotion: %v", err)
	}
	// Explicit lifecycle events: latest by (CreatedAt, ID).
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "explicit", BeatOrigin: BeatOriginOwnerSeed}, t0); err != nil {
		t.Fatalf("Register explicit: %v", err)
	}
	explicitID := NewsroomBeatEntityID("explicit")
	callTestBeatLifecycleEvent(t, wm, explicitID, NewsroomFrontEntityID, "wm:test:life:explicit:active-early", BeatLifecycleActive, t0.Add(2*time.Minute))
	callTestBeatLifecycleEvent(t, wm, explicitID, NewsroomFrontEntityID, "wm:test:life:explicit:dormant-late", BeatLifecycleDormant, t0.Add(3*time.Minute))
	// Same CreatedAt tie: lexicographically greater ID (active-z) wins over dormant-a.
	callTestBeatLifecycleEvent(t, wm, explicitID, NewsroomFrontEntityID, "wm:test:life:explicit:a-dormant", BeatLifecycleDormant, t0.Add(4*time.Minute))
	callTestBeatLifecycleEvent(t, wm, explicitID, NewsroomFrontEntityID, "wm:test:life:explicit:z-active", BeatLifecycleActive, t0.Add(4*time.Minute))

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	cases := []struct {
		slug string
		want BeatLifecycleState
	}{
		{"untouched", BeatLifecycleSeed},
		{"has-story", BeatLifecycleActive},
		{"has-forecast", BeatLifecycleActive},
		{"has-promo", BeatLifecycleActive},
		{"explicit", BeatLifecycleActive},
	}
	for _, tc := range cases {
		got := BeatLifecycle(snap, NewsroomBeatEntityID(tc.slug))
		if got != tc.want {
			t.Fatalf("BeatLifecycle(%s) = %q, want %q", tc.slug, got, tc.want)
		}
	}
}

func TestBeatGraphDormantFallsBackToNearestLiveAncestorAndFoldsStories(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)

	ai := NewsroomBeatEntityID("ai")
	mas := NewsroomBeatEntityID("ai/multi-agent-systems")
	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-choir-fold-1", "ai/multi-agent-systems/choir", "Choir Folded Story", t0.Add(time.Minute)); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}

	// Mark leaf dormant: deepest match falls back to nearest non-dormant
	// ancestor (multi-agent-systems).
	callTestBeatLifecycleEvent(t, wm, leaf, mas, "wm:test:life:fold:leaf-dormant", BeatLifecycleDormant, t0.Add(2*time.Minute))
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if got := BeatLifecycle(snap, leaf); got != BeatLifecycleDormant {
		t.Fatalf("leaf lifecycle = %q, want dormant", got)
	}
	idx := buildNewsroomIndex(snap)
	gotID, gotSlug := ResolveBeat(idx, []string{"entity:choir_agents"}, nil)
	if gotID != mas || gotSlug != "ai/multi-agent-systems" {
		t.Fatalf("ResolveBeat(dormant leaf) = (%q, %q), want nearest live ancestor (%q, ai/multi-agent-systems)", gotID, gotSlug, mas)
	}
	// FoldedStoryCount: leaf counts its own dormant story; ancestor subtree
	// count includes it.
	tree := NewsroomTreeSnapshot(snap)
	leafNode := findBeatNode(tree.Beats, leaf)
	if leafNode == nil || leafNode.FoldedStoryCount != 1 {
		t.Fatalf("leaf folded_story_count = %+v, want 1", leafNode)
	}
	masNode := findBeatNode(tree.Beats, mas)
	if masNode == nil || masNode.FoldedStoryCount != 1 {
		t.Fatalf("multi-agent-systems folded_story_count = %+v, want 1", masNode)
	}

	// Mark multi-agent-systems dormant too: falls back to ai.
	callTestBeatLifecycleEvent(t, wm, mas, ai, "wm:test:life:fold:mas-dormant", BeatLifecycleDormant, t0.Add(3*time.Minute))
	snap, err = wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 2: %v", err)
	}
	gotID, gotSlug = ResolveBeat(buildNewsroomIndex(snap), []string{"entity:choir_agents"}, nil)
	if gotID != ai || gotSlug != "ai" {
		t.Fatalf("ResolveBeat(two dormant) = (%q, %q), want (%q, ai)", gotID, gotSlug, ai)
	}

	// Mark ai dormant too: no non-dormant matched beat, route to offbeats.
	callTestBeatLifecycleEvent(t, wm, ai, NewsroomFrontEntityID, "wm:test:life:fold:ai-dormant", BeatLifecycleDormant, t0.Add(4*time.Minute))
	snap, err = wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 3: %v", err)
	}
	gotID, gotSlug = ResolveBeat(buildNewsroomIndex(snap), []string{"entity:choir_agents"}, nil)
	if gotID != NewsroomOffbeatsEntityID || gotSlug != "" {
		t.Fatalf("ResolveBeat(all dormant) = (%q, %q), want offbeats", gotID, gotSlug)
	}
	if tree := NewsroomTreeSnapshot(snap); tree.Front == nil || tree.Front.FoldedStoryCount != 1 {
		t.Fatalf("front folded_story_count = %+v, want 1", tree.Front)
	}
}
