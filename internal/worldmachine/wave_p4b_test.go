package worldmachine

// Failure list for Wave P4b (lazy immutable derived caches on cached *Snapshot,
// zero-rebuild sourcesByEntity / evaluateSurpriseRouting, pre-sized
// localRegion / sourceGeometry, and batched RecordStoryProminenceForecasts),
// written before the tests:
//
//  P1. Derived cache parity: a cached Snapshot returns different results from
//      an uncached clone for latestValidatedScores, SourceTrust,
//      CaptureCompressionTrust, buildNewsroomIndex, EvaluateSurpriseRouting,
//      HasActiveParentGroundForecast, or LoadCaptureLocalRegion.
//  P2. Cache invalidation: writing a new score, forecast, lesson, collision,
//      source, backing, settlement, or supersession leaves a stale derived
//      cache on subsequent AcquireSharedSnapshot reads.
//  P3. Held-snapshot immutability: a reader holding an older cached Snapshot
//      sees mutations from a newer write through its derived caches, or
//      Snapshot.clone() shares a derived pointer with the cache.
//  P4. Layered staging index: IngestCapturesBatch (with newly staged backings
//      or a replaced source) disagrees with full-snapshot witness lookup or
//      mutates the cached base sourceIndex.
//  P5. Concurrency & races: overlapping shared readers and writers trigger a
//      data race under -race.
//  P6. Batched prominence: multi-horizon RecordStoryProminenceForecasts issues
//      more than one conditional commit, breaks supersession or partial
//      ErrAlreadyExists semantics, or fails to fall back on ErrConflict.
//  P7. Shallow-copy isolation: a shallow *Snapshot copy (such as
//      beatValueWindowSnapshot, AcquirePromotionSnapshot, or `copied := *cached`)
//      reads or poisons the base snapshot's lazy derived cache on either a cold
//      or warm cache.

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func attachWaveP4bSource(ctx context.Context, wm *Store, src Source, evID string) error {
	if err := wm.Arrive(ctx, src); err != nil {
		return err
	}
	if err := wm.OpenOutcomeEvent(ctx, Event{
		Envelope: EventEnvelope{
			ID:               evID,
			AuthorEntityID:   CaptureDeskEntityID,
			Stroke:           StrokeOutcome,
			Tense:            TenseNowcast,
			BackingKind:      BackingSources,
			InterventionMode: InterventionBaseline,
			CreatedAt:        src.ArrivedAt,
		},
	}); err != nil {
		return err
	}
	return wm.Attach(ctx, src.ID, evID, CaptureDeskEntityID, src.ArrivedAt)
}

func seedWaveP4bStore(t *testing.T) (*Store, time.Time) {
	t.Helper()
	ctx := context.Background()
	og := objectgraph.NewMemoryStore()
	wm := NewStoreReadWrite(og, og, Scope{OwnerID: "owner-p4b", ComputerID: "comp-p4b"}, NewSnapshotCache())
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	for i := 0; i < 6; i++ {
		entID := fmt.Sprintf("ent:p4b-%d", i)
		if err := wm.PutEntity(ctx, Entity{ID: entID, Kind: EntityKind("concept"), Label: entID, CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := wm.PutEntity(ctx, Entity{ID: "desk:scorer", Kind: EntityKind("desk"), Label: "scorer", CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if err := wm.PutEntity(ctx, Entity{ID: "desk:target", Kind: EntityKind("desk"), Label: "target", CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "grid", Label: "Grid", TopicEntities: []string{"ent:p4b-0", "ent:p4b-1"}}}, t0); err != nil {
		t.Fatal(err)
	}
	// Seed a parent ground forecast on front.
	if _, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"ent:p4b-0", "ent:p4b-1"},
		Probability:    0.2,
		CreatedAt:      t0,
		Horizon:        t0.Add(24 * time.Hour),
		Summary:        "grid forecast",
	}); err != nil {
		t.Fatal(err)
	}
	// Seed a target forecast + external score.
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "fc:target-1",
			AuthorEntityID: "desk:target",
			Stroke:         StrokeForecast,
			Tense:          TenseForecast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0,
			Horizon:        t0.Add(12 * time.Hour),
			JoinedEntities: []string{"ent:p4b-0"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.6, Horizon: t0.Add(12 * time.Hour)}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wm.RecordScore(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "sc:ext-1",
			AuthorEntityID: "desk:scorer",
			Stroke:         StrokeTrust,
			Tense:          TensePast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(time.Minute),
		},
		Payload: &EventPayload{Score: &ScoreSpec{
			ForecastEventID: "fc:target-1",
			ScorerEntityID:  "desk:scorer",
			SubjectEntityID: "desk:target",
			Direction:       ScoreTextureVsCapture,
			Value:           0.8,
			Weight:          1.0,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	// Seed a source and backing event for sourceIndex / sourceGeometry parity.
	if err := attachWaveP4bSource(ctx, wm, Source{
		ID:        "src:init-1",
		ArrivedAt: t0.Add(5 * time.Minute),
		BodyRef:   "body:init-1",
		Mentions:  []string{"ent:p4b-0", "ent:p4b-2"},
		Vector:    []float64{1, 0, 0},
	}, "ev:obs-init-1"); err != nil {
		t.Fatal(err)
	}
	if err := attachWaveP4bSource(ctx, wm, Source{
		ID:        "src:init-2",
		ArrivedAt: t0.Add(6 * time.Minute),
		BodyRef:   "body:init-2",
		Mentions:  []string{"ent:p4b-0", "ent:p4b-3"},
		Vector:    []float64{0, 1, 0},
	}, "ev:obs-init-2"); err != nil {
		t.Fatal(err)
	}
	return wm, t0
}

func assertWaveP4bParity(t *testing.T, cached *Snapshot, label string) {
	t.Helper()
	fresh := cached.clone()
	if fresh.derived != nil {
		t.Fatalf("%s: clone() leaked derived cache pointer", label)
	}
	if cached.derived == nil {
		t.Fatalf("%s: expected cached Snapshot to carry non-nil derived", label)
	}
	if got, want := latestValidatedScores(cached), latestValidatedScores(fresh); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: latestValidatedScores mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
	if got, want := SourceTrust(cached, "desk:scorer", "desk:target"), SourceTrust(fresh, "desk:scorer", "desk:target"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: SourceTrust mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
	if got, want := CaptureCompressionTrust(cached, "desk:scorer"), CaptureCompressionTrust(fresh, "desk:scorer"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: CaptureCompressionTrust mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
	if got, want := hasActiveParentGroundForecast(cached), hasActiveParentGroundForecast(fresh); got != want {
		t.Fatalf("%s: hasActiveParentGroundForecast = %v, want %v", label, got, want)
	}
	opts := SurpriseCastOptions{Threshold: 0.1}
	if got, want := evaluateSurpriseRouting(cached, opts), evaluateSurpriseRouting(fresh, opts); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: evaluateSurpriseRouting mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
	scoped := SurpriseCastOptions{Threshold: 0.1, OnlySourceIDs: []string{"src:init-1"}}
	if got, want := evaluateSurpriseRouting(cached, scoped), evaluateSurpriseRouting(fresh, scoped); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: scoped evaluateSurpriseRouting mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
	q := NeighborhoodQuery{Entities: []string{"ent:p4b-0"}, Limit: 10}
	if got, want := LoadCaptureLocalRegion(cached, q, false), LoadCaptureLocalRegion(fresh, q, false); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: LoadCaptureLocalRegion mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
}

func TestWaveP4bDerivedCacheParityInvalidationAndImmutability(t *testing.T) { // P1, P2, P3
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	// 0. Cold HasActiveParentGroundForecast uses the early-exit path under cache mu
	//    without populating derived.ground.ready.
	wm.cache.Invalidate(wm.scope)
	heldOld, relOld, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relOld()
	if heldOld.derived.ground.ready.Load() {
		t.Fatal("expected cold derived.ground.ready to be false before check")
	}
	activeCold, err := wm.HasActiveParentGroundForecast(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !activeCold {
		t.Fatal("expected active parent ground forecast on cold check")
	}
	if heldOld.derived.ground.ready.Load() {
		t.Fatal("HasActiveParentGroundForecast built ground index under global SnapshotCache.mu")
	}
	assertWaveP4bParity(t, heldOld, "initial")
	oldScoresLen := len(latestValidatedScores(heldOld))
	oldSourcesPtr := heldOld.derived.sources
	oldGroundPtr := heldOld.derived.ground
	oldScoresPtr := heldOld.derived.scores

	// 1. Score update invalidates scores only, reusing sources and ground.
	if err := wm.RecordScore(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "sc:ext-2",
			AuthorEntityID: "desk:scorer",
			Stroke:         StrokeTrust,
			Tense:          TensePast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(2 * time.Minute),
		},
		Payload: &EventPayload{Score: &ScoreSpec{
			ForecastEventID: "fc:target-1",
			ScorerEntityID:  "desk:scorer",
			SubjectEntityID: "desk:target",
			Direction:       ScoreTextureVsCapture,
			Value:           0.2,
			Weight:          1.0,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	s1, rel1, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel1()
	assertWaveP4bParity(t, s1, "after-score-overwrite")
	if s1.derived.scores == oldScoresPtr {
		t.Fatal("score update did not refresh derived.scores")
	}
	if s1.derived.sources != oldSourcesPtr || s1.derived.ground != oldGroundPtr {
		t.Fatal("score update needlessly invalidated derived.sources or derived.ground")
	}
	if len(latestValidatedScores(heldOld)) != oldScoresLen || heldOld.derived.scores != oldScoresPtr {
		t.Fatal("held snapshot derived.scores mutated")
	}
	// Newer score replaces earlier score for same (scorer, forecast, direction).
	if got := SourceTrust(s1, "desk:scorer", "desk:target").MeanAccuracy; got >= 0.5 {
		t.Fatalf("expected updated score 0.2 to lower trust, got %.3f", got)
	}

	// 2. Source + backing invalidates sources only, reusing scores and ground.
	scoresAfter1 := s1.derived.scores
	groundAfter1 := s1.derived.ground
	if err := attachWaveP4bSource(ctx, wm, Source{
		ID:        "src:post-1",
		ArrivedAt: t0.Add(10 * time.Minute),
		BodyRef:   "body:post-1",
		Mentions:  []string{"ent:p4b-0"},
	}, "ev:obs-post-1"); err != nil {
		t.Fatal(err)
	}
	s2, rel2, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel2()
	assertWaveP4bParity(t, s2, "after-source")
	if s2.derived.sources == oldSourcesPtr {
		t.Fatal("source update did not refresh derived.sources")
	}
	if s2.derived.scores != scoresAfter1 || s2.derived.ground != groundAfter1 {
		t.Fatal("source update needlessly invalidated derived.scores or derived.ground")
	}

	// 3. Collision event updates collisions layer only, reusing ground, scores and sources.
	var parentID string
	for id, ev := range s2.Events {
		if isActiveParentGroundForecast(s2, id, ev) {
			parentID = id
			break
		}
	}
	if parentID == "" {
		t.Fatal("expected active parent ground forecast")
	}
	sourcesAfter2 := s2.derived.sources
	collisionsBefore := s2.derived.collisions
	if err := wm.RecordCollision(ctx, Event{
		Envelope: EventEnvelope{
			ID:               "ev:col-p4b-1",
			AuthorEntityID:   CaptureDeskEntityID,
			Stroke:           StrokeOutcome,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        t0.Add(11 * time.Minute),
			JoinedEntities:   []string{"ent:p4b-0"},
		},
		Payload: &EventPayload{Collision: &CollisionSpec{
			CaptureSourceID: "src:post-1",
			TargetEventID:   parentID,
			Relation:        CollisionAdds,
			Uncertainty:     0.2,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	sCol, relCol, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relCol()
	assertWaveP4bParity(t, sCol, "after-collision")
	if sCol.derived.ground != groundAfter1 {
		t.Fatal("collision needlessly invalidated derived.ground")
	}
	if sCol.derived.collisions == collisionsBefore {
		t.Fatal("collision did not refresh derived.collisions")
	}
	if sCol.derived.scores != scoresAfter1 || sCol.derived.sources != sourcesAfter2 {
		t.Fatal("collision needlessly invalidated derived.scores or derived.sources")
	}
	heldCols := 0
	heldOld.derived.collisions.forEach(heldOld, heldOld.derived.getGround(heldOld), nil, func(groundCollision) { heldCols++ })
	if heldCols != 0 {
		t.Fatal("heldOld snapshot saw later collision")
	}

	// 4. Parent forecast supersession refreshes ground, reusing sources and scores
	// (no score targets the new forecast; scores never read supersessions).
	groundAfterCol := sCol.derived.ground
	supEv, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "fc:parent-sup-p4b",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"ent:p4b-0", "ent:p4b-1"},
		Probability:    0.55,
		CreatedAt:      t0.Add(12 * time.Minute),
		Horizon:        t0.Add(36 * time.Hour),
		Summary:        "grid forecast superseded",
		SupersedesID:   parentID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sSup, relSup, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relSup()
	assertWaveP4bParity(t, sSup, "after-parent-supersession")
	if sSup.derived.ground == groundAfterCol {
		t.Fatal("parent supersession did not refresh derived.ground")
	}
	if sSup.derived.scores != scoresAfter1 {
		t.Fatal("parent supersession needlessly invalidated derived.scores")
	}
	if sSup.derived.sources != sourcesAfter2 {
		t.Fatal("parent supersession needlessly invalidated derived.sources")
	}
	if _, stillActive := sSup.derived.getGround(sSup).active[parentID]; stillActive {
		t.Fatalf("superseded parent forecast %s stayed active in derived.ground", parentID)
	}
	if _, activeNew := sSup.derived.getGround(sSup).active[supEv.Envelope.ID]; !activeNew {
		t.Fatalf("superseding parent forecast %s missing from derived.ground", supEv.Envelope.ID)
	}
	if _, oldActive := heldOld.derived.getGround(heldOld).active[parentID]; !oldActive {
		t.Fatal("heldOld snapshot lost original active parent forecast after supersession")
	}

	// 5. Settling the superseding parent ground forecast invalidates ground only, reusing scores and sources.
	scoresAfterSup := sSup.derived.scores
	groundAfterSup := sSup.derived.ground
	if _, err := wm.SettleAtHorizon(ctx, supEv.Envelope.ID, t0.Add(37*time.Hour)); err != nil {
		t.Fatal(err)
	}
	s3, rel3, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel3()
	assertWaveP4bParity(t, s3, "after-settlement")
	if s3.derived.ground == groundAfterSup {
		t.Fatal("settlement did not refresh derived.ground")
	}
	if s3.derived.scores != scoresAfterSup || s3.derived.sources != sourcesAfter2 {
		t.Fatal("settlement needlessly invalidated derived.scores or derived.sources")
	}
	if hasActiveParentGroundForecast(s3) {
		t.Fatal("expected no active parent ground forecast after settlement")
	}
	if !hasActiveParentGroundForecast(heldOld) {
		t.Fatal("heldOld snapshot saw later settlement")
	}
}

func TestWaveP4bLayeredStagingSourceIndexAndReplacement(t *testing.T) { // P4
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	base, rel, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	cachedSources := base.derived.getSources(base)
	baseLen := len(p5cFlatSources(cachedSources, "ent:p4b-0"))

	st := newStagingSnapshot(base)
	idx := newRegionIndex(st, nil)
	fc := base.Events["fc:target-1"]
	// Trigger layered init before staging new backing.
	if _, ok := idx.sourcesByEntity().firstWitness(fc, "ent:p4b-0"); !ok {
		t.Fatal("expected base witness")
	}
	newSrc := Source{ID: "src:staged-early", ArrivedAt: t0.Add(10 * time.Second), BodyRef: "b", Mentions: []string{"ent:p4b-0"}}
	idx.putSource(newSrc)
	idx.putBacking(Backing{SourceID: newSrc.ID, EventID: "ev:obs-init-1", AttachedAt: newSrc.ArrivedAt})

	// Earlier staged witness must win in layeredSourceIndex without mutating baseSources.
	got, ok := idx.sourcesByEntity().firstWitness(fc, "ent:p4b-0")
	if !ok || got.id != newSrc.ID {
		t.Fatalf("layered witness = (%+v, %v), want %s", got, ok, newSrc.ID)
	}
	if len(p5cFlatSources(cachedSources, "ent:p4b-0")) != baseLen {
		t.Fatalf("base derived sourceIndex mutated: %d -> %d", baseLen, len(p5cFlatSources(cachedSources, "ent:p4b-0")))
	}
	// Replacing an existing source must fall back cleanly instead of keeping old items.
	replaced := Source{ID: "src:init-1", ArrivedAt: t0.Add(50 * time.Minute), BodyRef: "b2", Mentions: []string{"ent:p4b-5"}}
	idx.putSource(replaced)
	if _, ok := idx.sourcesByEntity().firstWitness(fc, "ent:p4b-5"); !ok {
		t.Fatal("replaced source mention missing after fallback rebuild")
	}
}

func TestWaveP4bConcurrentReadersAndWritersRaceFree(t *testing.T) { // P5
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snap, rel, err := wm.AcquireSharedSnapshot(ctx)
				if err != nil {
					t.Errorf("AcquireSharedSnapshot: %v", err)
					return
				}
				_ = latestValidatedScores(snap)
				_ = SourceTrust(snap, "desk:scorer", "desk:target")
				_ = CaptureCompressionTrust(snap, "desk:scorer")
				_ = evaluateSurpriseRouting(snap, SurpriseCastOptions{Threshold: 0.1})
				_ = LoadCaptureLocalRegion(snap, NeighborhoodQuery{Entities: []string{"ent:p4b-0"}, Limit: 5}, false)
				rel()
			}
		}()
	}
	for i := 0; i < 20; i++ {
		if err := attachWaveP4bSource(ctx, wm, Source{
			ID:        fmt.Sprintf("src:race-%d", i),
			ArrivedAt: t0.Add(time.Duration(i+1) * time.Minute),
			BodyRef:   "race",
			Mentions:  []string{"ent:p4b-0"},
		}, fmt.Sprintf("ev:race-%d", i)); err != nil {
			close(stop)
			wg.Wait()
			t.Fatal(err)
		}
		if err := wm.RecordScore(ctx, Event{
			Envelope: EventEnvelope{
				ID:             fmt.Sprintf("sc:race-%d", i),
				AuthorEntityID: "desk:scorer",
				Stroke:         StrokeTrust,
				Tense:          TensePast,
				BackingKind:    BackingEvents,
				CreatedAt:      t0.Add(time.Duration(i+2) * time.Minute),
			},
			Payload: &EventPayload{Score: &ScoreSpec{
				ForecastEventID: "fc:target-1",
				ScorerEntityID:  "desk:scorer",
				SubjectEntityID: "desk:target",
				Direction:       ScoreTextureVsCapture,
				Value:           float64(i%2) * 0.5,
				Weight:          1.0,
			}},
		}); err != nil {
			close(stop)
			wg.Wait()
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}

func TestWaveP4bBatchedProminenceSingleCommitAndFallback(t *testing.T) { // P6
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	var commits atomic.Int64
	prev := SetCommitObserverForTests(func(Scope, int, int, int) {
		commits.Add(1)
	})
	defer SetCommitObserverForTests(prev)

	// 1. Multi-horizon write uses exactly ONE conditional commit.
	in := StoryProminenceInput{
		StoryDocID:      "doc-batch",
		RevisionKey:     "rev-1",
		AuthorEntityID:  NewsroomStoryEntityID("doc-batch"),
		TopicalEntities: []string{"ent:p4b-0"},
		CreatedAt:       t0,
		Items: []ProminenceForecastItem{
			{HorizonHours: 1, Probability: 0.4},
			{HorizonHours: 6, Probability: 0.6},
			{HorizonHours: 24, Probability: 0.8},
		},
	}
	evs, err := RecordStoryProminenceForecasts(ctx, wm, in)
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts rev-1: %v", err)
	}
	if len(evs) != 3 || commits.Load() != 1 {
		t.Fatalf("rev-1: len=%d commits=%d, want 3 and 1", len(evs), commits.Load())
	}

	// 2. Superseding revision also commits in ONE conditional batch.
	commits.Store(0)
	in2 := in
	in2.RevisionKey = "rev-2"
	in2.SupersedePrevious = true
	in2.CreatedAt = t0.Add(time.Minute)
	evs2, err := RecordStoryProminenceForecasts(ctx, wm, in2)
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts rev-2: %v", err)
	}
	if len(evs2) != 3 || commits.Load() != 1 {
		t.Fatalf("rev-2: len=%d commits=%d, want 3 and 1", len(evs2), commits.Load())
	}
	for i := range evs2 {
		if evs2[i].Envelope.SupersedesEventID != evs[i].Envelope.ID {
			t.Fatalf("horizon %d did not supersede %s (got %s)", i, evs[i].Envelope.ID, evs2[i].Envelope.SupersedesEventID)
		}
	}

	// 3. Partial ErrAlreadyExists falls back cleanly: differing item 0 skipped, new item 3 written.
	in3 := in
	in3.Items = []ProminenceForecastItem{
		{HorizonHours: 1, Probability: 0.99}, // conflicts with rev-1 horizon 1
		{HorizonHours: 48, Probability: 0.7}, // fresh
	}
	if _, err := RecordStoryProminenceForecasts(ctx, wm, in3); err != nil {
		t.Fatalf("partial ErrAlreadyExists fallback failed: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id48 := ProminenceForecastEventID("doc-batch", "rev-1", 48)
	if _, ok := snap.Events[id48]; !ok {
		t.Fatalf("fresh horizon 48 %s was not persisted during fallback", id48)
	}
	id1 := ProminenceForecastEventID("doc-batch", "rev-1", 1)
	if got := snap.Events[id1].Payload.Claim.Probability; got != 0.4 {
		t.Fatalf("existing horizon 1 probability changed to %.2f, want 0.4", got)
	}

	// 4. Forced ErrConflict on the batch commit falls back to per-horizon Call commits.
	baseOG := objectgraph.NewMemoryStore()
	conflictOG := &conflictOnceStore{MemoryStore: baseOG}
	wmConflict := NewStoreReadWrite(conflictOG, conflictOG, Scope{OwnerID: "owner-p4b-c", ComputerID: "comp-p4b-c"}, NewSnapshotCache())
	commits.Store(0)
	inConflict := StoryProminenceInput{
		StoryDocID:      "doc-conflict",
		RevisionKey:     "rev-c1",
		AuthorEntityID:  NewsroomStoryEntityID("doc-conflict"),
		TopicalEntities: []string{"ent:p4b-0"},
		CreatedAt:       t0,
		Items: []ProminenceForecastItem{
			{HorizonHours: 1, Probability: 0.3},
			{HorizonHours: 6, Probability: 0.5},
			{HorizonHours: 24, Probability: 0.7},
		},
	}
	evsConflict, err := RecordStoryProminenceForecasts(ctx, wmConflict, inConflict)
	if err != nil {
		t.Fatalf("forced ErrConflict batch fallback failed: %v", err)
	}
	if len(evsConflict) != 3 || commits.Load() != 4 {
		t.Fatalf("conflict fallback: len=%d commits=%d, want 3 and 4", len(evsConflict), commits.Load())
	}
	snapConflict, err := wmConflict.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evsConflict {
		if _, ok := snapConflict.Events[ev.Envelope.ID]; !ok {
			t.Fatalf("conflict fallback event %s missing from snapshot", ev.Envelope.ID)
		}
	}
}

type conflictOnceStore struct {
	*objectgraph.MemoryStore
	failed atomic.Bool
}

func (s *conflictOnceStore) PutBatch(ctx context.Context, batch objectgraph.Batch) error {
	for _, obj := range batch.Objects {
		if err := s.MemoryStore.PutObject(ctx, obj); err != nil {
			return err
		}
	}
	for _, edge := range batch.Edges {
		if err := s.MemoryStore.PutEdge(ctx, edge); err != nil {
			return err
		}
	}
	return nil
}

func (s *conflictOnceStore) PutBatchConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	if s.failed.CompareAndSwap(false, true) {
		return objectgraph.ErrConflict
	}
	return s.PutBatch(ctx, batch)
}

func TestWaveP4bShallowCopyAndBeatValueWindowIsolation(t *testing.T) { // P7
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	// Register a story under beat "grid" with an out-of-window prominence forecast
	// and a validated external score on that prominence forecast.
	if _, err := RegisterNewsroomStory(ctx, wm, "doc-win", "grid", "Window story", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	promEvs, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
		StoryDocID:      "doc-win",
		RevisionKey:     "rev-pre",
		AuthorEntityID:  NewsroomStoryEntityID("doc-win"),
		TopicalEntities: []string{"ent:p4b-0"},
		CreatedAt:       t0.Add(2 * time.Minute),
		Items:           []ProminenceForecastItem{{HorizonHours: 24, Probability: 0.9, Tense: TenseNowcast, Summary: "pre-window"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	oowForecastID := promEvs[0].Envelope.ID
	if err := wm.RecordScore(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "sc:oow-prom",
			AuthorEntityID: "desk:scorer",
			Stroke:         StrokeTrust,
			Tense:          TensePast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(3 * time.Minute),
		},
		Payload: &EventPayload{Score: &ScoreSpec{
			ForecastEventID: oowForecastID,
			ScorerEntityID:  "desk:scorer",
			SubjectEntityID: NewsroomStoryEntityID("doc-win"),
			Direction:       ScoreTextureVsCapture,
			Value:           0.75,
			Weight:          1.0,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	// Beat value forecast starts strictly after the prominence forecast.
	fcAt := t0.Add(24 * time.Hour)
	opts := BeatValueOptions{MinArrivals: 1, MinProminence: 0.25, Horizon: 14 * 24 * time.Hour, Probability: 0.6}
	beatFc, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{
		BeatID:       NewsroomBeatEntityID("grid"),
		WindowBucket: "p4b-iso",
		At:           fcAt,
		Options:      opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := fcAt.Add(opts.Horizon + time.Hour)
	hasScore := func(evs []Event, id string) bool {
		for _, ev := range evs {
			if ev.Envelope.ID == id {
				return true
			}
		}
		return false
	}

	// 1. Cold-cache BeatValueCheck must neither mis-evaluate nor poison base derived.scores.
	cachedCold, relCold, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relCold()
	gotCold, err := BeatValueCheck(cachedCold, beatFc.Envelope.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	wantCold, err := BeatValueCheck(cachedCold.clone(), beatFc.Envelope.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotCold, wantCold) {
		t.Fatalf("cold BeatValueCheck mismatch:\ngot:  %+v\nwant: %+v", gotCold, wantCold)
	}
	gotScores := latestValidatedScores(cachedCold)
	wantScores := latestValidatedScores(cachedCold.clone())
	if !hasScore(gotScores, "sc:oow-prom") || !reflect.DeepEqual(gotScores, wantScores) {
		t.Fatalf("cold BeatValueCheck poisoned base latestValidatedScores: has oow=%v\ngot:  %+v\nwant: %+v",
			hasScore(gotScores, "sc:oow-prom"), gotScores, wantScores)
	}

	// 2. Warm-cache beatValueWindowSnapshot must not leak out-of-window scores.
	wm.cache.Invalidate(wm.scope)
	cachedWarm, relWarm, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relWarm()
	if !hasScore(latestValidatedScores(cachedWarm), "sc:oow-prom") {
		t.Fatal("expected warm cached snapshot to include sc:oow-prom")
	}
	wsnap, _ := beatValueWindowSnapshot(cachedWarm, beatFc, now)
	if wsnap.derived != nil || wsnap.derivedFor() != nil {
		t.Fatalf("beatValueWindowSnapshot leaked derived cache pointer")
	}
	wGotScores := latestValidatedScores(wsnap)
	wWantScores := latestValidatedScores(wsnap.clone())
	if hasScore(wGotScores, "sc:oow-prom") || !reflect.DeepEqual(wGotScores, wWantScores) {
		t.Fatalf("warm beatValueWindowSnapshot leaked out-of-window score: has oow=%v", hasScore(wGotScores, "sc:oow-prom"))
	}
	gotWarm, err := BeatValueCheck(cachedWarm, beatFc.Envelope.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	wantWarm, err := BeatValueCheck(cachedWarm.clone(), beatFc.Envelope.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotWarm, wantWarm) {
		t.Fatalf("warm BeatValueCheck mismatch:\ngot:  %+v\nwant: %+v", gotWarm, wantWarm)
	}

	// 3. Arbitrary shallow copy (leaving copied.derived non-nil) + AcquirePromotionSnapshot.
	wm.cache.Invalidate(wm.scope)
	coldForCopy, relCopy, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relCopy()
	copiedCold := *coldForCopy
	if copiedCold.derived == nil {
		t.Fatal("expected test precondition coldForCopy.derived != nil")
	}
	if copiedCold.derivedFor() != nil {
		t.Fatal("shallow copy passed derivedFor() owner check")
	}
	copiedCold.Events = map[string]Event{}
	if got := latestValidatedScores(&copiedCold); len(got) != 0 {
		t.Fatalf("empty cold shallow copy read base scores: %d", len(got))
	}
	if !hasScore(latestValidatedScores(coldForCopy), "sc:oow-prom") {
		t.Fatal("empty cold shallow copy poisoned base cache")
	}
	copiedWarm := *coldForCopy
	copiedWarm.Events = map[string]Event{}
	if got := latestValidatedScores(&copiedWarm); len(got) != 0 {
		t.Fatalf("empty warm shallow copy leaked base scores: %d", len(got))
	}

	promoView, relPromo, err := wm.AcquirePromotionSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relPromo()
	if promoView.derived != nil || promoView.derivedFor() != nil {
		t.Fatal("AcquirePromotionSnapshot leaked derived cache pointer")
	}
}

func BenchmarkWaveP4bDerivedViews(b *testing.B) {
	ctx := context.Background()
	og := objectgraph.NewMemoryStore()
	wm := NewStoreReadWrite(og, og, Scope{OwnerID: "bench", ComputerID: "p4b"}, NewSnapshotCache())
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		_ = wm.PutEntity(ctx, Entity{ID: fmt.Sprintf("ent:b-%d", i), Kind: EntityKind("concept"), CreatedAt: t0})
	}
	_, _ = BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "grid", Label: "Grid", TopicEntities: []string{"ent:b-0"}}}, t0)
	_, _ = RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ParentDeskID: NewsroomFrontEntityID, JoinedEntities: []string{"ent:b-0"}, Probability: 0.3,
		CreatedAt: t0, Horizon: t0.Add(24 * time.Hour), Summary: "bench",
	})
	for i := 0; i < 200; i++ {
		_ = attachWaveP4bSource(ctx, wm, Source{
			ID: fmt.Sprintf("src:b-%d", i), ArrivedAt: t0.Add(time.Duration(i+1) * time.Second),
			BodyRef: "x", Mentions: []string{fmt.Sprintf("ent:b-%d", i%40)},
		}, fmt.Sprintf("ev:b-%d", i))
	}
	for i := 0; i < 200; i++ {
		fcID := fmt.Sprintf("fc:b-%d", i)
		_ = wm.Call(ctx, Event{
			Envelope: EventEnvelope{
				ID: fcID, AuthorEntityID: "desk:target", Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: t0, Horizon: t0.Add(12 * time.Hour),
				JoinedEntities: []string{fmt.Sprintf("ent:b-%d", i%40)},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.5, Horizon: t0.Add(12 * time.Hour)}},
		})
		_ = wm.RecordScore(ctx, Event{
			Envelope: EventEnvelope{
				ID: fmt.Sprintf("sc:b-%d", i), AuthorEntityID: "desk:scorer", Stroke: StrokeTrust,
				Tense: TensePast, BackingKind: BackingEvents, CreatedAt: t0.Add(time.Duration(i+1) * time.Second),
			},
			Payload: &EventPayload{Score: &ScoreSpec{
				ForecastEventID: fcID, ScorerEntityID: "desk:scorer", SubjectEntityID: "desk:target",
				Direction: ScoreTextureVsCapture, Value: 0.7, Weight: 1,
			}},
		})
	}
	cached, rel, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		b.Fatal(err)
	}
	defer rel()
	uncached := cached.clone()
	q := NeighborhoodQuery{Entities: []string{"ent:b-0"}, Limit: 10}
	opts := SurpriseCastOptions{Threshold: 0.1}

	b.Run("Uncached", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = SourceTrust(uncached, "desk:scorer", "desk:target")
			_ = CaptureCompressionTrust(uncached, "desk:scorer")
			_ = evaluateSurpriseRouting(uncached, opts)
			_ = LoadCaptureLocalRegion(uncached, q, false)
		}
	})
	b.Run("Cached", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = SourceTrust(cached, "desk:scorer", "desk:target")
			_ = CaptureCompressionTrust(cached, "desk:scorer")
			_ = evaluateSurpriseRouting(cached, opts)
			_ = LoadCaptureLocalRegion(cached, q, false)
		}
	})
}
