package worldmachine

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func addP4cCollision(ctx context.Context, wm *Store, id, sourceID, targetID string, rel CollisionRelation, unc float64, private bool, at time.Time) error {
	var tags []string
	if private {
		tags = []string{OwnerPrivateCaptureLabel}
	}
	return wm.RecordCollision(ctx, Event{
		Envelope: EventEnvelope{
			ID:               id,
			AuthorEntityID:   CaptureDeskEntityID,
			Stroke:           StrokeOutcome,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   []string{"ent:p4b-0"},
			TopicTags:        tags,
		},
		Payload: &EventPayload{Collision: &CollisionSpec{
			CaptureSourceID: sourceID,
			TargetEventID:   targetID,
			Relation:        rel,
			Uncertainty:     unc,
		}},
	})
}

func assertP4cSurpriseParity(t *testing.T, cached *Snapshot, srcFilter []string, label string) {
	t.Helper()
	fresh := cached.clone()
	optsAll := SurpriseCastOptions{Threshold: 0.1}
	if got, want := EvaluateSurpriseRouting(cached, optsAll), EvaluateSurpriseRouting(fresh, optsAll); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: unfiltered EvaluateSurpriseRouting mismatch\ngot:  %+v\nwant: %+v", label, got, want)
	}
	if len(srcFilter) > 0 {
		optsScoped := SurpriseCastOptions{Threshold: 0.1, OnlySourceIDs: srcFilter}
		if got, want := EvaluateSurpriseRouting(cached, optsScoped), EvaluateSurpriseRouting(fresh, optsScoped); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: scoped EvaluateSurpriseRouting mismatch\ngot:  %+v\nwant: %+v", label, got, want)
		}
	}
}

func TestWaveP4cCollisionLayerParityReplacementsAndCompaction(t *testing.T) { // C1
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	// Add post-call sources for testing collisions.
	for i := 0; i < 4; i++ {
		if err := attachWaveP4bSource(ctx, wm, Source{
			ID:        fmt.Sprintf("src:c1-%d", i),
			ArrivedAt: t0.Add(time.Duration(10+i) * time.Minute),
			BodyRef:   fmt.Sprintf("body:c1-%d", i),
			Mentions:  []string{"ent:p4b-0"},
		}, fmt.Sprintf("ev:obs-c1-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	// Create a settled parent ground forecast so col:dead-1 targets a real settled forecast.
	settledParent, err := RecordParentGroundForecast(ctx, wm, ParentGroundForecastInput{
		ForecastID:     "fc:settled-p4c",
		ParentDeskID:   NewsroomFrontEntityID,
		JoinedEntities: []string{"ent:p4b-0"},
		Probability:    0.4,
		CreatedAt:      t0,
		Horizon:        t0.Add(5 * time.Minute),
		Summary:        "settled parent forecast",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wm.SettleAtHorizon(ctx, settledParent.Envelope.ID, t0.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	s0, rel0, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel0()
	var activeParentID string
	for id, ev := range s0.Events {
		if isActiveParentGroundForecast(s0, id, ev) {
			activeParentID = id
			break
		}
	}
	if activeParentID == "" {
		t.Fatal("expected active parent ground forecast")
	}
	// Warm both ground and collisions on s0.
	assertP4cSurpriseParity(t, s0, []string{"src:c1-0"}, "initial")
	groundBefore := s0.derived.ground
	collisionsBeforeDead := s0.derived.collisions

	// Dead collision targeting a settled forecast keeps BOTH ground AND collisions intact (zero layer bytes!).
	if err := addP4cCollision(ctx, wm, "col:dead-1", "src:c1-0", settledParent.Envelope.ID, CollisionContradicts, 0.9, false, t0.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	sDead, relDead, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relDead()
	if sDead.derived.ground != groundBefore || sDead.derived.collisions != collisionsBeforeDead {
		t.Fatal("dead collision targeting settled forecast allocated a new ground or collision layer")
	}
	// Owner-private collision targeting active forecast must be ignored.
	if err := addP4cCollision(ctx, wm, "col:priv-1", "src:c1-0", activeParentID, CollisionContradicts, 0.9, true, t0.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Live collision targeting active forecast.
	if err := addP4cCollision(ctx, wm, "col:live-1", "src:c1-0", activeParentID, CollisionAdds, 0.4, false, t0.Add(16*time.Minute)); err != nil {
		t.Fatal(err)
	}
	s1, rel1, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel1()
	assertP4cSurpriseParity(t, s1, []string{"src:c1-0"}, "after-live-dead-priv")
	if s1.derived.ground != groundBefore {
		t.Fatal("collision events needlessly invalidated derived.ground")
	}

	// Replace col:live-1 with stronger relation/uncertainty via ApplyObjects.
	applyCol := func(id, srcID, targetID string, rel CollisionRelation, unc float64, priv bool, at time.Time) {
		t.Helper()
		var tags []string
		if priv {
			tags = []string{OwnerPrivateCaptureLabel}
		}
		b, err := json.Marshal(Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   CaptureDeskEntityID,
				Stroke:           StrokeOutcome,
				Tense:            TenseNowcast,
				BackingKind:      BackingEvents,
				InterventionMode: InterventionBaseline,
				CreatedAt:        at,
				JoinedEntities:   []string{"ent:p4b-0"},
				TopicTags:        tags,
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: srcID,
				TargetEventID:   targetID,
				Relation:        rel,
				Uncertainty:     unc,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{{
			CanonicalID: "wm:event:" + id,
			ObjectKind:  KindEvent,
			OwnerID:     wm.scope.OwnerID,
			ComputerID:  wm.scope.ComputerID,
			Body:        b,
		}})
	}
	applyCol("col:live-1", "src:c1-0", activeParentID, CollisionContradicts, 0.9, false, t0.Add(17*time.Minute))
	s2, rel2, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel2()
	assertP4cSurpriseParity(t, s2, []string{"src:c1-0"}, "after-replace-stronger")

	// Replace col:live-1 with owner-private collision (removes it from active set).
	applyCol("col:live-1", "src:c1-0", activeParentID, CollisionContradicts, 0.9, true, t0.Add(18*time.Minute))
	s3, rel3, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel3()
	assertP4cSurpriseParity(t, s3, []string{"src:c1-0"}, "after-replace-private")

	// Exceed maxCollisionLayerDepth (64) with live collision writes to verify compaction.
	for i := 0; i < maxCollisionLayerDepth+10; i++ {
		srcID := fmt.Sprintf("src:c1-%d", i%4)
		colID := fmt.Sprintf("col:compact-%03d", i)
		rel := CollisionAdds
		if i%3 == 0 {
			rel = CollisionContradicts
		}
		if err := addP4cCollision(ctx, wm, colID, srcID, activeParentID, rel, 0.5, false, t0.Add(time.Duration(20+i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	sComp, relComp, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relComp()
	assertP4cSurpriseParity(t, sComp, []string{"src:c1-1"}, "after-compaction")
	if sComp.derived.collisions.depth > maxCollisionLayerDepth {
		t.Fatalf("collision layer depth %d exceeded max %d", sComp.derived.collisions.depth, maxCollisionLayerDepth)
	}

	// Replace a live collision with a non-collision event via ApplyObjects.
	nonColBody, err := json.Marshal(Event{
		Envelope: EventEnvelope{
			ID:             "col:compact-000",
			AuthorEntityID: CaptureDeskEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingEvents,
			CreatedAt:      t0.Add(120 * time.Minute),
			JoinedEntities: []string{"ent:p4b-0"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{{
		CanonicalID: "wm:event:col-compact-000",
		ObjectKind:  KindEvent,
		OwnerID:     wm.scope.OwnerID,
		ComputerID:  wm.scope.ComputerID,
		Body:        nonColBody,
	}})
	sNonCol, relNonCol, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relNonCol()
	assertP4cSurpriseParity(t, sNonCol, []string{"src:c1-0"}, "after-replace-non-collision")
}

func TestWaveP4cTargetedInvalidationForSettlementsAndSupersessions(t *testing.T) { // C2
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	// Record a non-ground forecast event.
	nonGroundID := "fc:story-non-ground-p4c"
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID:             nonGroundID,
			AuthorEntityID: NewsroomFrontEntityID,
			Stroke:         StrokeForecast,
			Tense:          TenseForecast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0,
			JoinedEntities: []string{"ent:p4b-0"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{
			TargetKind:  "story_prominence",
			Probability: 0.6,
			Horizon:     t0.Add(1 * time.Hour),
			Summary:     "non-ground forecast",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	s0, rel0, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel0()
	_ = s0.derived.getGround(s0)
	_ = s0.derived.collisions.getBase(s0, s0.derived.getGround(s0))
	gPtr := s0.derived.ground
	cPtr := s0.derived.collisions

	// Settling a non-ground forecast must NOT invalidate ground or collisions.
	if _, err := wm.SettleAtHorizon(ctx, nonGroundID, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	s1, rel1, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel1()
	if s1.derived.ground != gPtr || s1.derived.collisions != cPtr {
		t.Fatal("non-ground settlement needlessly invalidated ground or collisions")
	}

	// Settling an unknown event ID via direct ApplyObjects conservatively invalidates ground.
	body, err := json.Marshal(HorizonSettlement{
		ForecastEventID: "fc:missing-p4c",
		SettledAt:       t0.Add(3 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{{
		CanonicalID: "wm:settlement:missing-p4c",
		ObjectKind:  KindSettlement,
		OwnerID:     wm.scope.OwnerID,
		ComputerID:  wm.scope.ComputerID,
		Body:        body,
	}})
	s2, rel2, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel2()
	if s2.derived.ground == gPtr {
		t.Fatal("settlement of unknown target event did not conservatively invalidate ground")
	}
}

func TestWaveP4cHeldSnapshotImmutabilityAndShallowCopy(t *testing.T) { // C3
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)

	if err := attachWaveP4bSource(ctx, wm, Source{
		ID:        "src:c3-1",
		ArrivedAt: t0.Add(10 * time.Minute),
		BodyRef:   "body:c3-1",
		Mentions:  []string{"ent:p4b-0"},
	}, "ev:obs-c3-1"); err != nil {
		t.Fatal(err)
	}

	held, rel, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	var parentID string
	for id, ev := range held.Events {
		if isActiveParentGroundForecast(held, id, ev) {
			parentID = id
			break
		}
	}
	beforeDecisions := EvaluateSurpriseRouting(held, SurpriseCastOptions{Threshold: 0.1})

	// Shallow copy bypasses derivedFor() and computes independently.
	cp := *held
	if cp.derivedFor() != nil {
		t.Fatal("shallow copy passed derivedFor()")
	}
	if got := EvaluateSurpriseRouting(&cp, SurpriseCastOptions{Threshold: 0.1}); !reflect.DeepEqual(got, beforeDecisions) {
		t.Fatalf("shallow copy mismatch: got %+v want %+v", got, beforeDecisions)
	}

	// Apply a new live collision and then settle parentID.
	if err := addP4cCollision(ctx, wm, "col:c3-1", "src:c3-1", parentID, CollisionContradicts, 0.95, false, t0.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := wm.SettleAtHorizon(ctx, parentID, t0.Add(37*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if after := EvaluateSurpriseRouting(held, SurpriseCastOptions{Threshold: 0.1}); !reflect.DeepEqual(after, beforeDecisions) {
		t.Fatalf("held snapshot changed after subsequent collision/settlement\nbefore: %+v\nafter:  %+v", beforeDecisions, after)
	}
}

func TestWaveP4cConcurrentReadersAndWriters(t *testing.T) { // C4
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)
	if err := attachWaveP4bSource(ctx, wm, Source{
		ID:        "src:c4-1",
		ArrivedAt: t0.Add(10 * time.Minute),
		BodyRef:   "body:c4-1",
		Mentions:  []string{"ent:p4b-0"},
	}, "ev:obs-c4-1"); err != nil {
		t.Fatal(err)
	}
	s0, rel0, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var parentID string
	for id, ev := range s0.Events {
		if isActiveParentGroundForecast(s0, id, ev) {
			parentID = id
			break
		}
	}
	rel0()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					snap, rel, err := wm.AcquireSharedSnapshot(ctx)
					if err != nil {
						continue
					}
					_ = hasActiveParentGroundForecast(snap)
					opts := SurpriseCastOptions{Threshold: 0.1}
					if id%2 == 0 {
						opts.OnlySourceIDs = []string{"src:c4-1"}
					}
					_ = EvaluateSurpriseRouting(snap, opts)
					rel()
				}
			}
		}(r)
	}
	for i := 0; i < 20; i++ {
		if err := addP4cCollision(ctx, wm, fmt.Sprintf("col:c4-%02d", i), "src:c4-1", parentID, CollisionContradicts, 0.7, false, t0.Add(time.Duration(11+i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}

func BenchmarkWaveP4cEvaluateSurpriseRoutingWithDeadCollisions(b *testing.B) { // C5
	t0 := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities:      map[string]Entity{"ent:0": {ID: "ent:0"}},
		Sources:       map[string]Source{},
		Events:        map[string]Event{},
		Backings:      map[string]Backing{},
		backingHashes: map[string]string{},
		Citations:     map[string]Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]HorizonSettlement{},
	}
	for i := 0; i < 200; i++ {
		id := fmt.Sprintf("fc:active-%03d", i)
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:             id,
				AuthorEntityID: NewsroomFrontEntityID,
				Stroke:         StrokeForecast,
				Tense:          TenseForecast,
				CreatedAt:      t0,
				JoinedEntities: []string{"ent:0"},
				TopicTags:      []string{NewsroomGroundTag},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{TargetKind: NewsroomGroundTargetKind, Probability: 0.5, Horizon: t0.Add(24 * time.Hour)}},
		}
	}
	for i := 0; i < 2000; i++ {
		id := fmt.Sprintf("fc:settled-%04d", i)
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:             id,
				AuthorEntityID: NewsroomFrontEntityID,
				Stroke:         StrokeForecast,
				Tense:          TenseForecast,
				CreatedAt:      t0,
				JoinedEntities: []string{"ent:0"},
				TopicTags:      []string{NewsroomGroundTag},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{TargetKind: NewsroomGroundTargetKind, Probability: 0.5, Horizon: t0.Add(-time.Hour)}},
		}
		snap.Settlements[id] = HorizonSettlement{ForecastEventID: id}
	}
	snap.Sources["src:live"] = Source{ID: "src:live", ArrivedAt: t0.Add(time.Hour), Mentions: []string{"ent:0"}}
	for i := 0; i < 30000; i++ {
		target := fmt.Sprintf("fc:settled-%04d", i%2000)
		if i%100 == 0 {
			target = fmt.Sprintf("fc:active-%03d", i%200)
		}
		id := fmt.Sprintf("col:%05d", i)
		snap.Events[id] = Event{
			Envelope: EventEnvelope{ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, CreatedAt: t0.Add(time.Minute)},
			Payload:  &EventPayload{Collision: &CollisionSpec{CaptureSourceID: "src:live", TargetEventID: target, Relation: CollisionAdds, Uncertainty: 0.3}},
		}
	}
	opts := SurpriseCastOptions{Threshold: 0.1, OnlySourceIDs: []string{"src:live"}}

	b.Run("uncached", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = EvaluateSurpriseRouting(snap, opts)
		}
	})
	b.Run("layered_cached", func(b *testing.B) {
		scope := Scope{OwnerID: "bench", ComputerID: "bench"}
		cache := NewSnapshotCache()
		ctx := context.Background()
		_, rel, err := cache.AcquireShared(ctx, scope, func(context.Context) (*Snapshot, error) {
			return snap.clone(), nil
		})
		if err != nil {
			b.Fatal(err)
		}
		rel()
		// Warm once.
		warm, relW, err := cache.AcquireShared(ctx, scope, func(context.Context) (*Snapshot, error) {
			return nil, fmt.Errorf("unexpected reload")
		})
		if err != nil {
			b.Fatal(err)
		}
		_ = EvaluateSurpriseRouting(warm, opts)
		relW()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			target := "fc:settled-0000"
			relKind := CollisionAdds
			unc := 0.2
			if i%20 == 0 {
				target = "fc:active-000"
				relKind = CollisionContradicts
				unc = 0.8
			}
			id := fmt.Sprintf("col:new-%d", i)
			body, err := json.Marshal(Event{
				Envelope: EventEnvelope{ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, CreatedAt: t0.Add(time.Minute)},
				Payload:  &EventPayload{Collision: &CollisionSpec{CaptureSourceID: "src:live", TargetEventID: target, Relation: relKind, Uncertainty: unc}},
			})
			if err != nil {
				b.Fatal(err)
			}
			obj := []objectgraph.Object{{
				CanonicalID: "wm:event:" + id,
				ObjectKind:  KindEvent,
				OwnerID:     scope.OwnerID,
				ComputerID:  scope.ComputerID,
				Body:        body,
			}}
			b.StartTimer()
			cache.ApplyObjects(scope, obj)
			cur, relC, err := cache.AcquireShared(ctx, scope, func(context.Context) (*Snapshot, error) {
				return nil, fmt.Errorf("unexpected reload")
			})
			if err != nil {
				b.Fatal(err)
			}
			_ = EvaluateSurpriseRouting(cur, opts)
			relC()
		}
	})
}

func TestWaveP4cSameBatchCollisionOverwriteAndPrivateRemoval(t *testing.T) { // Findings 1 & 4
	ctx := context.Background()
	wm, t0 := seedWaveP4bStore(t)
	if err := attachWaveP4bSource(ctx, wm, Source{
		ID:        "src:sb-1",
		ArrivedAt: t0.Add(10 * time.Minute),
		BodyRef:   "body:sb-1",
		Mentions:  []string{"ent:p4b-0"},
	}, "ev:obs-sb-1"); err != nil {
		t.Fatal(err)
	}
	s0, rel0, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var parentID string
	for id, ev := range s0.Events {
		if isActiveParentGroundForecast(s0, id, ev) {
			parentID = id
			break
		}
	}
	_ = EvaluateSurpriseRouting(s0, SurpriseCastOptions{Threshold: 0.1, OnlySourceIDs: []string{"src:sb-1"}})
	colBefore := s0.derived.collisions
	depthBefore := colBefore.depth
	rel0()

	mkObj := func(ev Event) objectgraph.Object {
		t.Helper()
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		return objectgraph.Object{
			CanonicalID: "wm:event:" + ev.Envelope.ID,
			ObjectKind:  KindEvent,
			OwnerID:     wm.scope.OwnerID,
			ComputerID:  wm.scope.ComputerID,
			Body:        b,
		}
	}
	mkCol := func(id string, rel CollisionRelation, unc float64, priv bool, at time.Time) Event {
		var tags []string
		if priv {
			tags = []string{OwnerPrivateCaptureLabel}
		}
		return Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   CaptureDeskEntityID,
				Stroke:           StrokeOutcome,
				Tense:            TenseNowcast,
				BackingKind:      BackingEvents,
				InterventionMode: InterventionBaseline,
				CreatedAt:        at,
				JoinedEntities:   []string{"ent:p4b-0"},
				TopicTags:        tags,
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: "src:sb-1",
				TargetEventID:   parentID,
				Relation:        rel,
				Uncertainty:     unc,
			}},
		}
	}

	// Finding 4: brand-new owner-private collision leaves collisionLayer pointer & depth untouched.
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{mkObj(mkCol("col:priv-only", CollisionContradicts, 0.9, true, t0.Add(11*time.Minute)))})
	sPriv, relPriv, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sPriv.derived.collisions != colBefore || sPriv.derived.collisions.depth != depthBefore {
		t.Fatalf("brand-new owner-private collision allocated a new layer (depth %d -> %d)", depthBefore, sPriv.derived.collisions.depth)
	}
	assertP4cSurpriseParity(t, sPriv, []string{"src:sb-1"}, "after-priv-only")
	relPriv()

	// Finding 1a: [col:dup-1 contradicts, col:dup-1 owner-private] leaves no ghost collision.
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{
		mkObj(mkCol("col:dup-1", CollisionContradicts, 0.9, false, t0.Add(12*time.Minute))),
		mkObj(mkCol("col:dup-1", CollisionContradicts, 0.9, true, t0.Add(13*time.Minute))),
	})
	s1a, rel1a, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertP4cSurpriseParity(t, s1a, []string{"src:sb-1"}, "same-batch-priv-override")
	rel1a()

	// Finding 1b: [col:dup-2 adds, col:dup-2 contradicts] keeps contradicts.
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{
		mkObj(mkCol("col:dup-2", CollisionAdds, 0.3, false, t0.Add(14*time.Minute))),
		mkObj(mkCol("col:dup-2", CollisionContradicts, 0.95, false, t0.Add(15*time.Minute))),
	})
	s1b, rel1b, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertP4cSurpriseParity(t, s1b, []string{"src:sb-1"}, "same-batch-contradicts-override")
	rel1b()

	// Finding 1c: [col:dup-3 contradicts, col:dup-3 non-collision] drops col:dup-3.
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{
		mkObj(mkCol("col:dup-3", CollisionContradicts, 0.9, false, t0.Add(16*time.Minute))),
		mkObj(Event{
			Envelope: EventEnvelope{
				ID:             "col:dup-3",
				AuthorEntityID: CaptureDeskEntityID,
				Stroke:         StrokeOutcome,
				Tense:          TenseNowcast,
				BackingKind:    BackingEvents,
				CreatedAt:      t0.Add(17 * time.Minute),
				JoinedEntities: []string{"ent:p4b-0"},
			},
		}),
	})
	s1c, rel1c, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertP4cSurpriseParity(t, s1c, []string{"src:sb-1"}, "same-batch-non-collision-override")
	rel1c()
}
