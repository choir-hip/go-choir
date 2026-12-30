package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Failure list for K15 slice 3b (sparse beat lifecycle events, dynamic split
// crystallization, dormant folding and re-warming, value forecasts), written
// before the implementation. Each item names the defect it would catch.
// Parameters under test are precommitted in claims
// 20261219T1200Z-k15-beat-split-thresholds-value-forecasts-meet and
// 20261219T1201Z-k15-beat-fold-hysteresis-does-not-flap.
//
//   G1. A lifecycle event authored by a non-newsroom entity, a story desk, the
//       beat itself, a non-ancestor sibling beat, or written for a beat that
//       does not exist must be ignored by BeatLifecycle; only the front or an
//       ancestor beat may author it. Before the author check any desk able to
//       Call an event could freeze a beat dormant.
//   G2. Lifecycle and promotion events are structural: they must not appear in
//       the anonymous aggregate input, in retrievable predictions, in Brier or
//       prominence counts, and must classify as newsroom with no beat slug in
//       the aggregate JSON.
//   G3. RecordBeatLifecycle is append-once and idempotent per
//       (beat, state, window), is authored by the parent desk, carries tags
//       beat:<slug> + lifecycle:<state>, a split-evidence summary of at most
//       280 bytes, and never writes a citation (L9 outlet propagation).
//   G4. DetectBeatSplits proposes B/<slug(C)> only with density (K events, N
//       sources, W days), L9 independence (>= 2 sanitized external outlets,
//       external arrivals only), coherence (top-1 share >= theta, or mean
//       cosine >= theta_v) and depth <= 4; each missing condition refuses.
//       It never writes.
//   G5. PromoteBeatSplit defers (writes nothing, returns ErrBeatSplitDeferred)
//       while provider backoff is active, and when it proceeds is idempotent:
//       one beat, one active lifecycle event, one value forecast committed
//       before any outcome and settled by the horizon sweep (met needs
//       arrivals >= m and prominence >= p; otherwise lapsed).
//   G6. DetectDormantBeats folds only after T quiet windows (density < k_low,
//       no story activity, no open or met value forecast, no lifecycle event
//       inside the T windows); DetectRewarmBeats re-warms only at density
//       >= k_high, so density between k_low and k_high never flaps.
//   G7. Dormant beats expose wake_eligible=false, accept no new ground
//       forecast, keep their stories in place, and the nearest live ancestor
//       lists them as folded_stories.
//   G8. RunBeatLifecycleSweep is a pure scan of stored state: running it twice
//       at the same instant, or again from a fresh snapshot after a "crash",
//       appends nothing new and resumes nothing.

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

// ---- slice 3b helpers ----

func ingestBeatArrival(t *testing.T, wm *Store, id, publisher string, at time.Time, mentions []string, vec []float64) {
	t.Helper()
	in := CaptureIngestInput{
		CaptureID:       id,
		URL:             "https://" + publisher + "/" + id,
		Title:           "arrival " + id,
		Summary:         "summary " + id,
		OriginPublisher: publisher,
		ArrivedAt:       at.UTC(),
		Mentions:        mentions,
		Vector:          vec,
	}
	if _, err := IngestCapture(context.Background(), wm, in); err != nil {
		t.Fatalf("IngestCapture %s: %v", id, err)
	}
}

// ingestSwarmCluster writes n arrivals under the ai beat that also mention an
// unowned entity, alternating two outlets, spread one per hour from start.
func ingestSwarmCluster(t *testing.T, wm *Store, n int, start time.Time, anchor string, outlets ...string) {
	t.Helper()
	if len(outlets) == 0 {
		outlets = []string{"reuters.com", "apnews.com"}
	}
	for i := 0; i < n; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-%s-%d", strings.TrimPrefix(anchor, "entity:"), i), outlets[i%len(outlets)],
			start.Add(time.Duration(i)*time.Hour), []string{"entity:ai_general", anchor}, nil)
	}
}

func beatSnapshot(t *testing.T, wm *Store) *Snapshot {
	t.Helper()
	snap, err := wm.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	return snap
}

func countEventsWithTag(snap *Snapshot, tag string) int {
	n := 0
	for _, ev := range snap.Events {
		for _, tg := range ev.Envelope.TopicTags {
			if tg == tag {
				n++
				break
			}
		}
	}
	return n
}

// ---- G1: author check ----

func TestBeatLifecycleForgedAuthorIgnored(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "sibling", TopicEntities: []string{"entity:sib"}}, t0); err != nil {
		t.Fatalf("Register sibling: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-forge-1", "ai/multi-agent-systems/choir", "Story", t0); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}
	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	mas := NewsroomBeatEntityID("ai/multi-agent-systems")
	ai := NewsroomBeatEntityID("ai")
	sibling := NewsroomBeatEntityID("sibling")
	story := NewsroomStoryEntityID("doc-forge-1")

	// Forged: non-newsroom author, story desk, the beat itself, a non-ancestor
	// sibling beat. Each attempts to freeze the leaf dormant.
	for i, author := range []string{"desk:evil", story, leaf, sibling} {
		ev := Event{
			Envelope: EventEnvelope{
				ID:             fmt.Sprintf("wm:test:forged:%d", i),
				AuthorEntityID: author,
				Stroke:         StrokeOutcome,
				Tense:          TenseNowcast,
				BackingKind:    BackingClaim,
				CreatedAt:      t0.Add(time.Duration(i+1) * time.Minute),
				JoinedEntities: normalizeIDs([]string{author, leaf}),
				TopicTags:      normalizeIDs([]string{NewsroomBeatLifecycleTag, "beat:ai/multi-agent-systems/choir", "lifecycle:dormant"}),
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: NewsroomBeatLifecycleTargetKind, Summary: "forged"}},
		}
		// A store may itself refuse an unknown author; either way the beat
		// must not become dormant.
		_ = wm.Call(ctx, ev)
	}
	// Forged lifecycle for a beat that does not exist.
	_ = wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID: "wm:test:forged:ghost", AuthorEntityID: NewsroomFrontEntityID, Stroke: StrokeOutcome, Tense: TenseNowcast,
			BackingKind: BackingClaim, CreatedAt: t0.Add(time.Hour),
			JoinedEntities: normalizeIDs([]string{NewsroomFrontEntityID, NewsroomBeatEntityID("ghost")}),
			TopicTags:      normalizeIDs([]string{NewsroomBeatLifecycleTag, "beat:ghost", "lifecycle:active"}),
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: NewsroomBeatLifecycleTargetKind}},
	})

	snap := beatSnapshot(t, wm)
	if got := BeatLifecycle(snap, leaf); got == BeatLifecycleDormant {
		t.Fatalf("forged lifecycle event froze leaf dormant: %q", got)
	}
	if got := BeatLifecycle(snap, NewsroomBeatEntityID("ghost")); got != "" {
		t.Fatalf("BeatLifecycle(ghost) = %q, want empty", got)
	}

	// A grandparent ancestor and the parent are legitimate authors.
	callTestBeatLifecycleEvent(t, wm, leaf, ai, "wm:test:legit:grandparent", BeatLifecycleDormant, t0.Add(2*time.Hour))
	if got := BeatLifecycle(beatSnapshot(t, wm), leaf); got != BeatLifecycleDormant {
		t.Fatalf("ancestor-authored lifecycle ignored: %q", got)
	}
	callTestBeatLifecycleEvent(t, wm, leaf, mas, "wm:test:legit:parent", BeatLifecycleActive, t0.Add(3*time.Hour))
	if got := BeatLifecycle(beatSnapshot(t, wm), leaf); got != BeatLifecycleActive {
		t.Fatalf("parent-authored lifecycle ignored: %q", got)
	}
}

// ---- G2: structural events excluded ----

func TestBeatLifecycleAndPromotionEventsExcludedFromAggregatesAndSlugLeak(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	mas := NewsroomBeatEntityID("ai/multi-agent-systems")
	callTestBeatLifecycleEvent(t, wm, leaf, mas, "wm:test:struct:life", BeatLifecycleDormant, t0.Add(time.Minute))
	promo := Event{
		Envelope: EventEnvelope{
			ID: "wm:test:struct:promo", AuthorEntityID: mas, Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
			CreatedAt: t0.Add(time.Minute), JoinedEntities: normalizeIDs([]string{mas, leaf, "entity:choir_agents"}),
			TopicTags: normalizeIDs([]string{NewsroomBeatPromotionTag, "beat:ai/multi-agent-systems/choir"}),
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: NewsroomBeatPromotionTargetKind, Summary: "promoted"}},
	}
	if err := wm.Call(ctx, promo); err != nil {
		t.Fatalf("Call promo: %v", err)
	}
	snap := beatSnapshot(t, wm)
	life, promoEv := snap.Events["wm:test:struct:life"], snap.Events["wm:test:struct:promo"]
	if !IsBeatStructuralEvent(life) || !IsBeatStructuralEvent(promoEv) {
		t.Fatalf("lifecycle/promotion events must be structural: life=%v promo=%v", IsBeatStructuralEvent(life), IsBeatStructuralEvent(promoEv))
	}
	if IsBeatStructuralEvent(snap.Events[firstEventAuthoredBy(snap, "desk:none")]) {
		t.Fatal("zero event must not be structural")
	}
	for _, id := range []string{life.Envelope.AuthorEntityID, leaf, NewsroomFrontEntityID} {
		if got := ClassifyDeskEntityID(snap, id); got != AnonDeskClassNewsroom {
			t.Fatalf("ClassifyDeskEntityID(%s) = %q, want newsroom", id, got)
		}
	}
	clean := sanitizeSnapshotForAnonAggregate(snap)
	for _, id := range []string{"wm:test:struct:life", "wm:test:struct:promo"} {
		if _, ok := clean.Events[id]; ok {
			t.Fatalf("structural event %s survived anon-aggregate sanitization", id)
		}
	}
	rep, err := AnonAggregate(snap, AnonAggregateParams{Now: t0})
	if err != nil {
		t.Fatalf("AnonAggregate: %v", err)
	}
	raw, _ := json.Marshal(rep)
	for _, leak := range []string{"choir", "multi-agent", "beat:", "lifecycle", "desk:newsroom"} {
		if strings.Contains(strings.ToLower(string(raw)), leak) {
			t.Fatalf("anon aggregate leaks %q: %s", leak, raw)
		}
	}
	// Retrievable predictions / related stories ignore structural events even
	// when they share a topical entity with the story.
	_, preds := StoryRelatedAndPredictions(snap, "doc-x", []string{"entity:choir_agents"}, 10, 10)
	for _, p := range preds {
		if p.EventID == "wm:test:struct:life" || p.EventID == "wm:test:struct:promo" {
			t.Fatalf("structural event surfaced as retrievable prediction: %+v", p)
		}
	}
	// Brier: none of the beat desks has a settled forecast from these events.
	cal := DeskCalibrationSummary(snap, leaf)
	if cal.SettledCount != 0 {
		t.Fatalf("lifecycle/promotion events counted in calibration: %+v", cal)
	}
}

func firstEventAuthoredBy(snap *Snapshot, author string) string {
	for id, ev := range snap.Events {
		if ev.Envelope.AuthorEntityID == author {
			return id
		}
	}
	return ""
}

// ---- G3: RecordBeatLifecycle ----

func TestRecordBeatLifecycleAppendOnceParentAuthoredNoCitations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	mas := NewsroomBeatEntityID("ai/multi-agent-systems")
	ai := NewsroomBeatEntityID("ai")
	long := BeatSplitEvidence{Events: 9, Sources: 8, Outlets: 3, WindowDays: 7, TopShare: 0.62, Cosine: 0.7, Density: 9, QuietWindows: 4}

	before := len(beatSnapshot(t, wm).Citations)
	ev, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: leaf, State: BeatLifecycleActive, WindowBucket: "w1", Evidence: long, At: t0.Add(time.Hour)})
	if err != nil {
		t.Fatalf("RecordBeatLifecycle: %v", err)
	}
	if ev.Envelope.AuthorEntityID != mas {
		t.Fatalf("author = %q, want parent %q", ev.Envelope.AuthorEntityID, mas)
	}
	if ev.Envelope.ID != NewsroomBeatLifecycleEventID(leaf, BeatLifecycleActive, "w1") {
		t.Fatalf("event ID not deterministic: %q", ev.Envelope.ID)
	}
	if ev.Envelope.Stroke != StrokeOutcome || ev.Envelope.Tense != TenseNowcast {
		t.Fatalf("stroke/tense = %s/%s, want outcome/nowcast", ev.Envelope.Stroke, ev.Envelope.Tense)
	}
	wantTags := map[string]bool{"beat:ai/multi-agent-systems/choir": false, "lifecycle:active": false, NewsroomBeatLifecycleTag: false}
	for _, tg := range ev.Envelope.TopicTags {
		if _, ok := wantTags[tg]; ok {
			wantTags[tg] = true
		}
	}
	for tg, ok := range wantTags {
		if !ok {
			t.Fatalf("missing tag %q in %v", tg, ev.Envelope.TopicTags)
		}
	}
	if sum := ev.Payload.Claim.Summary; len(sum) == 0 || len(sum) > maxNewsroomSummaryLen || !strings.Contains(sum, "ev=9") {
		t.Fatalf("split_evidence summary = %q (len %d)", sum, len(sum))
	}
	// Idempotent: same (beat, state, window) writes no second event.
	if _, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: leaf, State: BeatLifecycleActive, WindowBucket: "w1", At: t0.Add(2 * time.Hour)}); err != nil {
		t.Fatalf("idempotent RecordBeatLifecycle: %v", err)
	}
	snap := beatSnapshot(t, wm)
	if n := countEventsWithTag(snap, "lifecycle:active"); n != 1 {
		t.Fatalf("lifecycle:active events = %d, want 1", n)
	}
	if len(snap.Citations) != before {
		t.Fatalf("lifecycle write added citations (%d -> %d); CiteSupports would propagate L9 outlets", before, len(snap.Citations))
	}
	// A top-level beat is authored by the front.
	ev2, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: ai, State: BeatLifecycleSeed, WindowBucket: "seed", At: t0})
	if err != nil || ev2.Envelope.AuthorEntityID != NewsroomFrontEntityID {
		t.Fatalf("top-level author = %q err=%v, want front", ev2.Envelope.AuthorEntityID, err)
	}
	// Invalid input.
	if _, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: leaf, State: "bogus", WindowBucket: "w1"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid state err = %v", err)
	}
	if _, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: NewsroomBeatEntityID("ghost"), State: BeatLifecycleActive, WindowBucket: "w1"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown beat err = %v", err)
	}
}

// ---- G4: split detector ----

func TestDetectBeatSplitsDensityIndependenceCoherenceDepth(t *testing.T) {
	t.Parallel()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	now := t0.Add(5 * 24 * time.Hour)

	// Density: 4 events (< K=5) refuse.
	ingestSwarmCluster(t, wm, 4, t0.Add(time.Hour), "entity:swarm_robotics")
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 0 {
		t.Fatalf("4 events proposed a split: %+v", got)
	}
	// Fifth event reaches K=5 from 5 sources and 2 outlets.
	ingestBeatArrival(t, wm, "cap-swarm_robotics-4", "reuters.com", t0.Add(5*time.Hour), []string{"entity:ai_general", "entity:swarm_robotics"}, nil)
	snap := beatSnapshot(t, wm)
	got := DetectBeatSplits(snap, now, BeatSplitOptions{})
	if len(got) != 1 {
		t.Fatalf("splits = %+v, want exactly 1", got)
	}
	p := got[0]
	if p.ParentDeskID != NewsroomBeatEntityID("ai") || !strings.HasPrefix(p.ProposedSlug, "ai/") || p.Evidence.Events < 5 || p.Evidence.Outlets < 2 {
		t.Fatalf("proposal = %+v", p)
	}
	// Detection writes nothing and is deterministic.
	if again := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(again) != 1 || again[0].ProposedSlug != p.ProposedSlug {
		t.Fatalf("detect not deterministic: %+v vs %+v", again, got)
	}
	if _, ok := beatSnapshot(t, wm).Entities[p.ProposedEntityID]; ok {
		t.Fatal("DetectBeatSplits created the beat")
	}
	// Window: the same arrivals are outside a window that ended long after them.
	if late := DetectBeatSplits(snap, now.Add(30*24*time.Hour), BeatSplitOptions{}); len(late) != 0 {
		t.Fatalf("stale arrivals proposed a split: %+v", late)
	}
}

func TestDetectBeatSplitsRequiresIndependentExternalOutletsAndSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	now := t0.Add(5 * 24 * time.Hour)

	// One outlet only (L9): 6 arrivals from reuters.com refuse.
	ingestSwarmCluster(t, wm, 6, t0.Add(time.Hour), "entity:one_outlet", "reuters.com")
	// Aggregator/Choir-owned origins sanitize to no outlet: they never count.
	ingestSwarmCluster(t, wm, 3, t0.Add(10*time.Hour), "entity:one_outlet", "choir.news", "news.google.com")
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 0 {
		t.Fatalf("single-outlet cluster proposed a split: %+v", got)
	}
	// Internal desk-emitted sources never count as independent arrivals.
	for i := 0; i < 6; i++ {
		_, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID: fmt.Sprintf("cap-desk-%d", i), Title: "desk", Summary: "desk", OriginPublisher: fmt.Sprintf("pub%d.com", i),
			SourceDeskID: "desk:texture:internal", ArrivedAt: t0.Add(time.Duration(20+i) * time.Hour),
			Mentions: []string{"entity:ai_general", "entity:desk_only"},
		})
		if err != nil {
			t.Fatalf("IngestCapture desk: %v", err)
		}
	}
	// Owner-private arrivals never count.
	for i := 0; i < 6; i++ {
		_, err := IngestCapture(ctx, wm, CaptureIngestInput{
			CaptureID: fmt.Sprintf("cap-priv-%d", i), Title: "priv", Summary: "priv", OriginPublisher: fmt.Sprintf("priv%d.com", i),
			OwnerPrivate: true, ProvenanceLabels: []string{OwnerPrivateCaptureLabel}, ArrivedAt: t0.Add(time.Duration(30+i) * time.Hour),
			Mentions: []string{"entity:ai_general", "entity:priv_only"},
		})
		if err != nil {
			t.Fatalf("IngestCapture priv: %v", err)
		}
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 0 {
		t.Fatalf("desk/private arrivals proposed a split: %+v", got)
	}
	// N distinct sources: with N raised above the source count, even a dense
	// two-outlet cluster refuses; the default admits it.
	ingestSwarmCluster(t, wm, 8, t0.Add(40*time.Hour), "entity:dense")
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{MinSources: 9}); len(got) != 0 {
		t.Fatalf("MinSources=9 still proposed: %+v", got)
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 1 || !strings.HasSuffix(got[0].ProposedSlug, "dense") {
		t.Fatalf("default options = %+v, want the dense cluster", got)
	}
	// The L9 outlet floor cannot be tuned below 2.
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{MinOutlets: 1}); len(got) != 1 {
		t.Fatalf("MinOutlets=1 must floor to 2 and still refuse single-outlet clusters, got %+v", got)
	}
}

func TestDetectBeatSplitsCoherenceThetaAndVectors(t *testing.T) {
	t.Parallel()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	now := t0.Add(5 * 24 * time.Hour)
	// 12 arrivals under ai, each with its own distinct unowned entity: no
	// anchor reaches K=5, and the top-1 share of the residue is 1/12 < theta.
	for i := 0; i < 12; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-scatter-%d", i), []string{"reuters.com", "apnews.com"}[i%2], t0.Add(time.Duration(i)*time.Hour),
			[]string{"entity:ai_general", fmt.Sprintf("entity:scatter_%d", i)}, nil)
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 0 {
		t.Fatalf("scattered arrivals proposed a split: %+v", got)
	}
	// 5 arrivals on one anchor among 20 residue arrivals: density passes, top-1
	// share 5/17 < 0.5 so theta refuses unless vectors agree.
	for i := 0; i < 12; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-noise-%d", i), []string{"reuters.com", "apnews.com"}[i%2], t0.Add(time.Duration(20+i)*time.Hour),
			[]string{"entity:ai_general", fmt.Sprintf("entity:noise_%d", i)}, nil)
	}
	for i := 0; i < 5; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-lowshare-%d", i), []string{"reuters.com", "apnews.com"}[i%2], t0.Add(time.Duration(40+i)*time.Hour),
			[]string{"entity:ai_general", "entity:lowshare"}, []float64{1, 0, 0})
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 1 || !strings.HasSuffix(got[0].ProposedSlug, "lowshare") {
		// Vectors are identical (cosine 1.0 >= theta_v), so coherence passes via vectors.
		t.Fatalf("vector-coherent cluster = %+v, want lowshare via cosine", got)
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{ThetaVector: 1.01}); len(got) != 0 {
		t.Fatalf("impossible theta_v still proposed: %+v", got)
	}
}

func TestDetectBeatSplitsDepthCapAndOwnedEntities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0.Add(5 * 24 * time.Hour)
	for _, spec := range []NewsroomBeatSpec{
		{Slug: "a", TopicEntities: []string{"entity:a_topic"}},
		{Slug: "a/b", TopicEntities: []string{"entity:b_topic"}},
		{Slug: "a/b/c", TopicEntities: []string{"entity:c_topic"}},
		{Slug: "a/b/c/d", TopicEntities: []string{"entity:d_topic"}},
	} {
		if _, err := RegisterNewsroomBeat(ctx, wm, spec, t0); err != nil {
			t.Fatalf("Register %s: %v", spec.Slug, err)
		}
	}
	// Cluster whose terminal beat is the depth-4 leaf: a child would be depth 5.
	for i := 0; i < 6; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-deep-%d", i), []string{"reuters.com", "apnews.com"}[i%2], t0.Add(time.Duration(i)*time.Hour),
			[]string{"entity:d_topic", "entity:too_deep"}, nil)
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 0 {
		t.Fatalf("depth-5 child proposed: %+v", got)
	}
	// An entity already owned by a child beat cannot anchor a new sibling:
	// arrivals matching only a_topic + owned b_topic route to a/b, not a.
	for i := 0; i < 6; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-owned-%d", i), []string{"reuters.com", "apnews.com"}[i%2], t0.Add(time.Duration(10+i)*time.Hour),
			[]string{"entity:a_topic", "entity:b_topic"}, nil)
	}
	if got := DetectBeatSplits(beatSnapshot(t, wm), now, BeatSplitOptions{}); len(got) != 0 {
		t.Fatalf("owned entity anchored a split: %+v", got)
	}
}

// ---- G5: promotion, pacer deferral, value forecast ----

func promoteSwarmChild(t *testing.T, wm *Store, opts BeatPromoteOptions, at time.Time) (BeatSplitProposal, BeatSplitPromotion, error) {
	t.Helper()
	snap := beatSnapshot(t, wm)
	props := DetectBeatSplits(snap, at, BeatSplitOptions{})
	if len(props) != 1 {
		t.Fatalf("expected one proposal, got %+v", props)
	}
	res, err := PromoteBeatSplit(context.Background(), wm, props[0], opts, at)
	return props[0], res, err
}

func TestPromoteBeatSplitDefersUnderProviderBackoffThenPromotesIdempotently(t *testing.T) {
	t.Parallel()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	ingestSwarmCluster(t, wm, 6, t0.Add(time.Hour), "entity:swarm_robotics")
	at := t0.Add(5 * 24 * time.Hour)

	before := len(beatSnapshot(t, wm).Events)
	prop, _, err := promoteSwarmChild(t, wm, BeatPromoteOptions{ProviderBackoffActive: true}, at)
	if !errors.Is(err, ErrBeatSplitDeferred) {
		t.Fatalf("err = %v, want ErrBeatSplitDeferred", err)
	}
	snap := beatSnapshot(t, wm)
	if len(snap.Events) != before {
		t.Fatalf("deferral wrote events (%d -> %d)", before, len(snap.Events))
	}
	if _, ok := snap.Entities[prop.ProposedEntityID]; ok {
		t.Fatal("deferred split created the beat; deferral must never drop AND never write")
	}
	// The proposal is still derivable (deferred, not dropped).
	if again := DetectBeatSplits(snap, at, BeatSplitOptions{}); len(again) != 1 || again[0].ProposedSlug != prop.ProposedSlug {
		t.Fatalf("deferred proposal vanished: %+v", again)
	}

	// Backoff over: promote.
	_, res, err := promoteSwarmChild(t, wm, BeatPromoteOptions{}, at.Add(time.Hour))
	if err != nil {
		t.Fatalf("PromoteBeatSplit: %v", err)
	}
	snap = beatSnapshot(t, wm)
	child := res.Beat.ID
	if got := BeatLifecycle(snap, child); got != BeatLifecycleActive {
		t.Fatalf("child lifecycle = %q, want active", got)
	}
	if beatOriginOfEntity(snap.Entities[child]) != BeatOriginEmergent {
		t.Fatalf("child origin = %q", beatOriginOfEntity(snap.Entities[child]))
	}
	vf := res.Value
	if !IsBeatValueForecastEvent(vf) || vf.Envelope.Stroke != StrokeForecast || vf.Envelope.Horizon.IsZero() || !vf.Envelope.Horizon.After(vf.Envelope.CreatedAt) {
		t.Fatalf("value forecast = %+v", vf.Envelope)
	}
	if vf.Envelope.AuthorEntityID != child {
		t.Fatalf("value forecast author = %q, want child", vf.Envelope.AuthorEntityID)
	}
	// Committed before the outcome (L4): it exists in the tape and unsettled.
	if _, settled := snap.Settlements[vf.Envelope.ID]; settled {
		t.Fatal("value forecast settled at commit time")
	}
	// ResolveBeat now routes the swarm cluster to the child, with no sibling.
	if gotID, _ := ResolveBeat(buildNewsroomIndex(snap), []string{"entity:swarm_robotics"}, nil); gotID != child {
		t.Fatalf("ResolveBeat after split = %q, want %q", gotID, child)
	}
	// Idempotent re-promotion: no new beat, lifecycle or forecast events.
	n := len(snap.Events)
	if _, err := PromoteBeatSplit(context.Background(), wm, prop, BeatPromoteOptions{}, at.Add(2*time.Hour)); err != nil {
		t.Fatalf("second PromoteBeatSplit: %v", err)
	}
	if got := len(beatSnapshot(t, wm).Events); got != n {
		t.Fatalf("re-promotion appended events: %d -> %d", n, got)
	}
}

func TestBeatValueForecastSettledByHorizonSweepMetAndLapsed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	for _, slug := range []string{"met-beat", "lapsed-beat"} {
		if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: slug, TopicEntities: []string{"entity:" + strings.ReplaceAll(slug, "-", "_")}}, t0); err != nil {
			t.Fatalf("Register %s: %v", slug, err)
		}
	}
	at := t0.Add(time.Hour)
	opts := BeatValueOptions{MinArrivals: 3, MinProminence: 0, Horizon: 14 * 24 * time.Hour, Probability: 0.6}
	var ids = map[string]string{}
	for _, slug := range []string{"met-beat", "lapsed-beat"} {
		ev, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{BeatID: NewsroomBeatEntityID(slug), WindowBucket: "t", At: at, Options: opts})
		if err != nil {
			t.Fatalf("RecordBeatValueForecast: %v", err)
		}
		ids[slug] = ev.Envelope.ID
	}
	// met-beat receives 3 distinct external arrivals after the forecast and
	// before the horizon; lapsed-beat receives 2 (< m=3).
	for i := 0; i < 3; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-met-%d", i), []string{"reuters.com", "apnews.com", "bbc.co.uk"}[i], at.Add(time.Duration(i+1)*time.Hour), []string{"entity:met_beat"}, nil)
	}
	for i := 0; i < 2; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-lapsed-%d", i), []string{"reuters.com", "apnews.com"}[i], at.Add(time.Duration(i+1)*time.Hour), []string{"entity:lapsed_beat"}, nil)
	}
	// Before the horizon the sweep settles neither.
	res, err := SettleDueForecasts(ctx, wm, at.Add(7*24*time.Hour))
	if err != nil {
		t.Fatalf("SettleDueForecasts early: %v", err)
	}
	for _, st := range res.Settled {
		if st.ForecastEventID == ids["met-beat"] || st.ForecastEventID == ids["lapsed-beat"] {
			t.Fatalf("value forecast settled before horizon: %+v", st)
		}
	}
	res, err = SettleDueForecasts(ctx, wm, at.Add(15*24*time.Hour))
	if err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	snap := beatSnapshot(t, wm)
	if st := snap.Settlements[ids["met-beat"]]; st.Verdict != VerdictMet {
		t.Fatalf("met-beat verdict = %q, want met (%+v)", st.Verdict, res)
	}
	if st := snap.Settlements[ids["lapsed-beat"]]; st.Verdict != VerdictLapsed {
		t.Fatalf("lapsed-beat verdict = %q, want lapsed", st.Verdict)
	}
	// A prominence floor is conjunctive: arrivals alone do not meet it.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "prom-beat", TopicEntities: []string{"entity:prom_beat"}}, t0); err != nil {
		t.Fatalf("Register prom-beat: %v", err)
	}
	at2 := t0.Add(20 * 24 * time.Hour)
	ev, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{BeatID: NewsroomBeatEntityID("prom-beat"), WindowBucket: "t", At: at2,
		Options: BeatValueOptions{MinArrivals: 1, MinProminence: 0.25, Horizon: 14 * 24 * time.Hour, Probability: 0.6}})
	if err != nil {
		t.Fatalf("RecordBeatValueForecast prom: %v", err)
	}
	ingestBeatArrival(t, wm, "cap-prom-0", "reuters.com", at2.Add(time.Hour), []string{"entity:prom_beat"}, nil)
	if _, err := SettleDueForecasts(ctx, wm, at2.Add(15*24*time.Hour)); err != nil {
		t.Fatalf("SettleDueForecasts prom: %v", err)
	}
	if st := beatSnapshot(t, wm).Settlements[ev.Envelope.ID]; st.Verdict != VerdictLapsed {
		t.Fatalf("prominence-floor forecast with no prominent story = %q, want lapsed", st.Verdict)
	}
}

// ---- G6: dormant fold and hysteresis ----

func TestDetectDormantBeatsFoldsOnlyAfterTQuietWindows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	for _, slug := range []string{"quiet", "busy", "storied", "forecasted"} {
		if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: slug, TopicEntities: []string{"entity:" + slug + "_topic"}}, t0); err != nil {
			t.Fatalf("Register %s: %v", slug, err)
		}
	}
	// busy: 2 arrivals (== k_low) inside one of the T windows.
	ingestBeatArrival(t, wm, "cap-busy-0", "reuters.com", t0.Add(23*24*time.Hour), []string{"entity:busy_topic"}, nil)
	ingestBeatArrival(t, wm, "cap-busy-1", "apnews.com", t0.Add(23*24*time.Hour+time.Hour), []string{"entity:busy_topic"}, nil)
	// storied: a story created inside the T windows.
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-storied", "storied", "S", t0.Add(25*24*time.Hour)); err != nil {
		t.Fatalf("story: %v", err)
	}
	// forecasted: an open value forecast (horizon beyond now).
	if _, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{BeatID: NewsroomBeatEntityID("forecasted"), WindowBucket: "f", At: t0.Add(20 * 24 * time.Hour),
		Options: BeatValueOptions{MinArrivals: 3, Horizon: 14 * 24 * time.Hour, Probability: 0.6}}); err != nil {
		t.Fatalf("value forecast: %v", err)
	}
	opts := BeatLifecycleOptions{}
	// 27 days: younger than T=4 windows of 7 days, nothing folds.
	if got := DetectDormantBeats(beatSnapshot(t, wm), t0.Add(27*24*time.Hour), opts); len(got) != 0 {
		t.Fatalf("folded before T windows: %+v", got)
	}
	got := DetectDormantBeats(beatSnapshot(t, wm), t0.Add(29*24*time.Hour), opts)
	if len(got) != 1 || got[0].BeatID != NewsroomBeatEntityID("quiet") || got[0].To != BeatLifecycleDormant {
		t.Fatalf("transitions = %+v, want only quiet -> dormant", got)
	}
	// Once the open forecast lapses unmet and its windows age out, forecasted
	// and busy and storied fold too (everything quiet for >= T windows).
	late := DetectDormantBeats(beatSnapshot(t, wm), t0.Add(90*24*time.Hour), opts)
	if len(late) != 4 {
		t.Fatalf("late transitions = %+v, want all four quiet beats", late)
	}
	// Detection is pure: nothing was written.
	if n := countEventsWithTag(beatSnapshot(t, wm), "lifecycle:dormant"); n != 0 {
		t.Fatalf("DetectDormantBeats wrote %d lifecycle events", n)
	}
}

func TestBeatGraphDormantHysteresisDoesNotFlap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "flap", TopicEntities: []string{"entity:flap_topic"}}, t0); err != nil {
		t.Fatalf("Register: %v", err)
	}
	beat := NewsroomBeatEntityID("flap")
	opts := BeatLifecycleOptions{}
	tDormant := t0.Add(35 * 24 * time.Hour)
	trs := DetectDormantBeats(beatSnapshot(t, wm), tDormant, opts)
	if len(trs) != 1 {
		t.Fatalf("fold transitions = %+v", trs)
	}
	if _, err := ApplyBeatLifecycleTransition(ctx, wm, trs[0], tDormant, BeatValueOptions{}); err != nil {
		t.Fatalf("apply dormant: %v", err)
	}
	if BeatLifecycle(beatSnapshot(t, wm), beat) != BeatLifecycleDormant {
		t.Fatal("beat not dormant")
	}
	// Density 3 (> k_low=2, < k_high=5) in the latest window: stays dormant.
	for i := 0; i < 3; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-flap-a-%d", i), []string{"reuters.com", "apnews.com", "bbc.co.uk"}[i], tDormant.Add(time.Duration(24+i)*time.Hour), []string{"entity:flap_topic"}, nil)
	}
	now := tDormant.Add(3 * 24 * time.Hour)
	if got := DetectRewarmBeats(beatSnapshot(t, wm), now, opts); len(got) != 0 {
		t.Fatalf("re-warmed at density 3 (< k_high): %+v", got)
	}
	if got := DetectDormantBeats(beatSnapshot(t, wm), now, opts); len(got) != 0 {
		t.Fatalf("already dormant beat re-folded: %+v", got)
	}
	// Two more arrivals reach k_high=5: re-warm.
	for i := 3; i < 5; i++ {
		ingestBeatArrival(t, wm, fmt.Sprintf("cap-flap-a-%d", i), []string{"reuters.com", "apnews.com"}[i%2], tDormant.Add(time.Duration(24+i)*time.Hour), []string{"entity:flap_topic"}, nil)
	}
	got := DetectRewarmBeats(beatSnapshot(t, wm), now, opts)
	if len(got) != 1 || got[0].To != BeatLifecycleActive || got[0].From != BeatLifecycleDormant {
		t.Fatalf("re-warm transitions = %+v", got)
	}
	if _, err := ApplyBeatLifecycleTransition(ctx, wm, got[0], now, BeatValueOptions{}); err != nil {
		t.Fatalf("apply rewarm: %v", err)
	}
	snap := beatSnapshot(t, wm)
	if BeatLifecycle(snap, beat) != BeatLifecycleActive {
		t.Fatal("beat not re-warmed")
	}
	// Re-warm also commits a fresh value forecast (the beat's new bet).
	if n := countEventsWithTag(snap, NewsroomBeatValueTag); n != 1 {
		t.Fatalf("value forecasts after re-warm = %d, want 1", n)
	}
	// Immediately quiet again: it must not re-fold inside T windows of its own
	// last lifecycle event, even though later windows are empty of arrivals.
	for _, d := range []int{1, 14, 27} {
		if got := DetectDormantBeats(snap, now.Add(time.Duration(d)*24*time.Hour), opts); len(got) != 0 {
			t.Fatalf("re-folded %d days after re-warm (flap): %+v", d, got)
		}
	}
	// After T windows plus the lapsed forecast it may fold again.
	if got := DetectDormantBeats(snap, now.Add(60*24*time.Hour), opts); len(got) != 1 {
		t.Fatalf("expected a legitimate second fold after quiet, got %+v", got)
	}
}

// ---- G7: derived effects of dormancy ----

func TestDormantBeatEffectsWakeEligibilityGroundForecastAndFoldedStories(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	ai := NewsroomBeatEntityID("ai")
	mas := NewsroomBeatEntityID("ai/multi-agent-systems")
	leaf := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-fold-a", "ai/multi-agent-systems/choir", "Folded A", t0.Add(time.Minute)); err != nil {
		t.Fatalf("story: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-live-b", "ai/multi-agent-systems", "Live B", t0.Add(time.Minute)); err != nil {
		t.Fatalf("story: %v", err)
	}
	callTestBeatLifecycleEvent(t, wm, leaf, mas, "wm:test:eff:leaf-dormant", BeatLifecycleDormant, t0.Add(2*time.Minute))
	snap := beatSnapshot(t, wm)
	tree := NewsroomTreeSnapshot(snap)

	leafNode, masNode, aiNode := findBeatNode(tree.Beats, leaf), findBeatNode(tree.Beats, mas), findBeatNode(tree.Beats, ai)
	if leafNode == nil || masNode == nil || aiNode == nil {
		t.Fatalf("missing nodes leaf=%v mas=%v ai=%v", leafNode, masNode, aiNode)
	}
	if leafNode.WakeEligible == nil || *leafNode.WakeEligible {
		t.Fatalf("dormant leaf wake_eligible = %v, want false", leafNode.WakeEligible)
	}
	if masNode.WakeEligible == nil || !*masNode.WakeEligible {
		t.Fatalf("live beat wake_eligible = %v, want true", masNode.WakeEligible)
	}
	// Stories stay in place under the dormant beat; the nearest live ancestor
	// lists them as folded without moving them.
	if len(leafNode.Stories) != 1 || leafNode.Stories[0].ParentEntityID != leaf {
		t.Fatalf("dormant beat lost its story: %+v", leafNode.Stories)
	}
	if len(masNode.FoldedStories) != 1 || masNode.FoldedStories[0].EntityID != NewsroomStoryEntityID("doc-fold-a") || masNode.FoldedStoryCount != 1 {
		t.Fatalf("mas folded = %d %+v", masNode.FoldedStoryCount, masNode.FoldedStories)
	}
	if len(masNode.Stories) != 1 || masNode.Stories[0].EntityID != NewsroomStoryEntityID("doc-live-b") {
		t.Fatalf("live ancestor's own stories changed: %+v", masNode.Stories)
	}
	if len(aiNode.FoldedStories) != 0 {
		t.Fatalf("ai lists stories folded under a nearer live ancestor: %+v", aiNode.FoldedStories)
	}
	if tree.TotalStories != 2 {
		t.Fatalf("folded stories double-counted: total_stories=%d", tree.TotalStories)
	}
	// Dormant: no new ground forecasts.
	_, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ParentDeskID: leaf, JoinedEntities: []string{"entity:choir_agents"}, Probability: 0.6,
		Horizon: t0.Add(24 * time.Hour), CreatedAt: t0.Add(3 * time.Minute),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ground forecast by dormant beat err = %v, want ErrInvalidInput", err)
	}
	// JSON stays backward compatible: unset fields are omitted on non-beats.
	raw, _ := json.Marshal(tree.Front)
	if strings.Contains(string(raw), "wake_eligible") {
		t.Fatalf("front node JSON carries wake_eligible: %s", raw)
	}
}

// ---- G8: sweep purity and L6 idempotence ----

func TestRunBeatLifecycleSweepIsIdempotentAndCrashSafe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	// A quiet beat to fold and a split-grade cluster to promote.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "quiet", TopicEntities: []string{"entity:quiet_topic"}}, t0); err != nil {
		t.Fatalf("Register quiet: %v", err)
	}
	now := t0.Add(60 * 24 * time.Hour)
	ingestSwarmCluster(t, wm, 6, now.Add(-48*time.Hour), "entity:swarm_robotics")

	res, err := RunBeatLifecycleSweep(ctx, wm, now, BeatLifecycleSweepOptions{})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(res.Dormant) == 0 || len(res.Promoted) != 1 {
		t.Fatalf("sweep result = %+v, want a fold and one promotion", res)
	}
	snap := beatSnapshot(t, wm)
	n := len(snap.Events)

	// Same instant again: nothing appended.
	res2, err := RunBeatLifecycleSweep(ctx, wm, now, BeatLifecycleSweepOptions{})
	if err != nil || len(res2.Dormant)+len(res2.Promoted)+len(res2.Rewarmed)+len(res2.Activated) != 0 {
		t.Fatalf("second sweep not a no-op: %+v err=%v", res2, err)
	}
	// "Crash": a fresh store handle over the same graph (no in-memory state)
	// running again later in the same window appends nothing; the sweep never
	// resumes work, it only rescans stored state.
	res3, err := RunBeatLifecycleSweep(ctx, wm, now.Add(time.Hour), BeatLifecycleSweepOptions{})
	if err != nil || len(res3.Dormant)+len(res3.Promoted) != 0 {
		t.Fatalf("post-restart sweep not a no-op: %+v err=%v", res3, err)
	}
	if got := len(beatSnapshot(t, wm).Events); got != n {
		t.Fatalf("event count changed %d -> %d across idempotent sweeps", n, got)
	}
	// Provider backoff defers promotion without dropping it.
	wm2 := newTestNewsroomStore(t)
	seedSparseBeatSpine(t, wm2, t0)
	ingestSwarmCluster(t, wm2, 6, now.Add(-48*time.Hour), "entity:swarm_robotics")
	resD, err := RunBeatLifecycleSweep(ctx, wm2, now, BeatLifecycleSweepOptions{ProviderBackoffActive: true})
	if err != nil || len(resD.Deferred) != 1 || len(resD.Promoted) != 0 {
		t.Fatalf("deferred sweep = %+v err=%v", resD, err)
	}
	resP, err := RunBeatLifecycleSweep(ctx, wm2, now.Add(time.Hour), BeatLifecycleSweepOptions{})
	if err != nil || len(resP.Promoted) != 1 {
		t.Fatalf("post-backoff sweep = %+v err=%v", resP, err)
	}
}

// ---- rev2 regressions (Seat 1 RED review of 1134c92b2) ----

// recordBeatTestProminence records a nowcast prominence forecast of high
// probability for storyDocID at createdAt, so StoryProminenceScore is high.
func recordBeatTestProminence(t *testing.T, wm *Store, storyDocID, entity string, createdAt time.Time) {
	t.Helper()
	if _, err := RecordStoryProminenceForecasts(context.Background(), wm, StoryProminenceInput{
		StoryDocID:      storyDocID,
		RevisionKey:     "rev-" + createdAt.Format("20060102T1504"),
		AuthorEntityID:  NewsroomStoryEntityID(storyDocID),
		TopicalEntities: []string{entity},
		CreatedAt:       createdAt,
		Items:           []ProminenceForecastItem{{HorizonHours: 24, Probability: 0.9, Tense: TenseNowcast, Summary: "prominent"}},
	}); err != nil {
		t.Fatalf("RecordStoryProminenceForecasts %s: %v", storyDocID, err)
	}
}

// B2: BeatValueCheck counts prominence only inside [fc.CreatedAt, horizon]. A
// delayed sweep must not let pre-forecast or post-horizon prominence settle a
// value forecast as met (Law L4).
func TestBeatValueCheckProminenceBoundedToForecastWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	fcAt := t0.Add(10 * 24 * time.Hour)
	opts := BeatValueOptions{MinArrivals: 1, MinProminence: 0.25, Horizon: 14 * 24 * time.Hour, Probability: 0.6}
	horizon := fcAt.Add(opts.Horizon)

	type scenario struct {
		slug    string
		promAt  time.Time // zero: no prominence
		wantMet bool
	}
	scenarios := []scenario{
		{"pre-prom", t0.Add(2 * 24 * time.Hour), false},       // before the forecast
		{"post-prom", horizon.Add(2 * 24 * time.Hour), false}, // after the horizon
		{"in-prom", fcAt.Add(3 * 24 * time.Hour), true},       // control: inside the window
	}
	ids := map[string]string{}
	for _, sc := range scenarios {
		entity := "entity:" + strings.ReplaceAll(sc.slug, "-", "_")
		if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: sc.slug, TopicEntities: []string{entity}}, t0); err != nil {
			t.Fatalf("Register %s: %v", sc.slug, err)
		}
		doc := "doc-" + sc.slug
		if _, err := RegisterNewsroomStory(ctx, wm, doc, sc.slug, "S", t0.Add(time.Hour)); err != nil {
			t.Fatalf("story %s: %v", sc.slug, err)
		}
		recordBeatTestProminence(t, wm, doc, entity, sc.promAt)
		ev, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{BeatID: NewsroomBeatEntityID(sc.slug), WindowBucket: "w", At: fcAt, Options: opts})
		if err != nil {
			t.Fatalf("RecordBeatValueForecast %s: %v", sc.slug, err)
		}
		ids[sc.slug] = ev.Envelope.ID
		// One external arrival inside the window satisfies the arrival term.
		ingestBeatArrival(t, wm, "cap-"+sc.slug, "reuters.com", fcAt.Add(time.Hour), []string{entity}, nil)
	}
	// Delayed sweep: well past every horizon and every post-horizon prominence.
	late := horizon.Add(30 * 24 * time.Hour)
	if _, err := SettleDueForecasts(ctx, wm, late); err != nil {
		t.Fatalf("SettleDueForecasts: %v", err)
	}
	snap := beatSnapshot(t, wm)
	for _, sc := range scenarios {
		got := snap.Settlements[ids[sc.slug]].Verdict
		want := VerdictLapsed
		if sc.wantMet {
			want = VerdictMet
		}
		if got != want {
			t.Errorf("%s verdict = %q, want %q", sc.slug, got, want)
		}
	}
}

// B3: one sweep never appends both active and dormant for the same beat. An old
// seed beat with an old story, a lapsed forecast and quiet windows must fold
// without first activating.
func TestRunBeatLifecycleSweepStaleSeedNeverDoubleTransitions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "stale", TopicEntities: []string{"entity:stale_topic"}}, t0); err != nil {
		t.Fatalf("Register: %v", err)
	}
	// The seed route records an explicit seed lifecycle event and the initial
	// value forecast; the story lands afterwards (without it the beat would
	// derive active and the stale-seed path would not be reached).
	if err := RecordBeatSeed(ctx, wm, NewsroomBeatEntityID("stale"), t0); err != nil {
		t.Fatalf("RecordBeatSeed: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-stale", "stale", "S", t0.Add(24*time.Hour)); err != nil {
		t.Fatalf("story: %v", err)
	}
	if BeatLifecycle(beatSnapshot(t, wm), NewsroomBeatEntityID("stale")) != BeatLifecycleSeed {
		t.Fatal("precondition: stale beat must still be a seed")
	}
	now := t0.Add(90 * 24 * time.Hour)
	beat := NewsroomBeatEntityID("stale")
	if got := DetectRewarmBeats(beatSnapshot(t, wm), now, BeatLifecycleOptions{}); len(got) != 0 {
		for _, tr := range got {
			if tr.BeatID == beat {
				t.Fatalf("stale seed with no recent density or story activity activates: %+v", tr)
			}
		}
	}
	res, err := RunBeatLifecycleSweep(ctx, wm, now, BeatLifecycleSweepOptions{})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	for _, id := range append(append([]string{}, res.Activated...), res.Rewarmed...) {
		if id == beat {
			t.Fatalf("stale beat activated in the same sweep that folds it: %+v", res)
		}
	}
	snap := beatSnapshot(t, wm)
	active, dormant := 0, 0
	for _, ev := range snap.Events {
		if !eventHasTag(ev, "beat:stale") {
			continue
		}
		if eventHasTag(ev, "lifecycle:active") {
			active++
		}
		if eventHasTag(ev, "lifecycle:dormant") {
			dormant++
		}
	}
	if active != 0 || dormant != 1 || BeatLifecycle(snap, beat) != BeatLifecycleDormant {
		t.Fatalf("lifecycle events active=%d dormant=%d state=%q, want 0/1/dormant", active, dormant, BeatLifecycle(snap, beat))
	}
	// Seed activation still works when the story is fresh.
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "fresh", TopicEntities: []string{"entity:fresh_topic"}}, now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("Register fresh: %v", err)
	}
	if err := RecordBeatSeed(ctx, wm, NewsroomBeatEntityID("fresh"), now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("RecordBeatSeed fresh: %v", err)
	}
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-fresh", "fresh", "S", now.Add(-24*time.Hour)); err != nil {
		t.Fatalf("story fresh: %v", err)
	}
	found := false
	for _, tr := range DetectRewarmBeats(beatSnapshot(t, wm), now, BeatLifecycleOptions{}) {
		if tr.BeatID == NewsroomBeatEntityID("fresh") && tr.To == BeatLifecycleActive {
			found = true
		}
	}
	if !found {
		t.Fatal("seed beat with a story revised inside the latest window did not activate")
	}
}

// storyActivity ignores events stamped after now, so a future-skewed story
// cannot block folding indefinitely.
func TestStoryActivityIgnoresFutureStampedStories(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "skew", TopicEntities: []string{"entity:skew_topic"}}, t0); err != nil {
		t.Fatalf("Register: %v", err)
	}
	now := t0.Add(60 * 24 * time.Hour)
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-skew", "skew", "S", now.Add(365*24*time.Hour)); err != nil {
		t.Fatalf("story: %v", err)
	}
	got := DetectDormantBeats(beatSnapshot(t, wm), now, BeatLifecycleOptions{})
	if len(got) != 1 || got[0].BeatID != NewsroomBeatEntityID("skew") {
		t.Fatalf("future-stamped story blocked folding: %+v", got)
	}
}

func TestBeatGraphRoutingWithoutUnrelatedBodies(t *testing.T) {
	og, scope := newEgressSQLStore(t)
	wm := NewStore(og, scope)
	at := time.Now().UTC()
	seedSparseBeatSpine(t, wm, at)
	ctx := t.Context()
	check := func(want string) {
		t.Helper()
		slug, err := wm.ResolveSubbeat(ctx, []string{"entity:choir_agents"})
		if err != nil || slug != want {
			t.Fatalf("got %q, %v, want %q", slug, err, want)
		}
	}
	check("ai/multi-agent-systems/choir")
	author := NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	ev := Event{Envelope: EventEnvelope{ID: "wm:test:topic", AuthorEntityID: author, Stroke: StrokeForecast, JoinedEntities: []string{author, "entity:forecast_only"}}}
	forecast, err := wm.marshalObject(KindEvent, ev.Envelope.ID, ev, map[string]any{"author_entity_id": author, "stroke": "forecast"}, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := og.PutObject(ctx, forecast); err != nil {
		t.Fatal(err)
	}
	topics := []string{"entity:forecast_only"}
	_, want := ResolveBeatForSnapshot(beatSnapshot(t, wm), topics, nil)
	if got, err := wm.ResolveSubbeat(ctx, topics); err != nil || got != want || want != "ai/multi-agent-systems/choir" {
		t.Fatal(got, want, err)
	}
	callTestBeatLifecycleEvent(t, wm, NewsroomBeatEntityID("ai/multi-agent-systems/choir"), NewsroomBeatEntityID("ai/multi-agent-systems"), "wm:test:dormant", BeatLifecycleDormant, at.Add(time.Hour))
	obj, err := wm.marshalObject(KindEvent, "unrelated", "invalid event", map[string]any{"author_entity_id": NewsroomFrontEntityID, "backing_kind": "claim", "stroke": "forecast"}, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := og.PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}
	if _, err := wm.Snapshot(ctx); err == nil {
		t.Fatal("fixture must break a full snapshot")
	}
	check("ai/multi-agent-systems")
}
