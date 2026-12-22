package worldmachine

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"
)

// Failure list (written from live paper VM pprof T2 at 2026-12-22T01:14:25Z):
//  1. detectEmergentBeatsIndexed retained one entityBucket (eventSet, sourceSet,
//     outletSet, coEntityCnt, parentBeats) per entity simultaneously, reaching
//     6,566 MB (94.19% of live Go heap) and triggering 7.7 GiB kernel OOM kills
//     five minutes after boot when startWMHorizonSweep fired.
//  2. addItem re-copied idx.underlyingOutlets through normalizeIDs on every
//     source-backed outcome event (655 MB live on the paper).
//  3. Streaming two-pass evaluation must return the exact qualifying emergent
//     beats, co-occurring topic entities, sources and outlets while keeping
//     heap allocation bounded on dense offbeat graphs.
func TestDetectEmergentBeatsBoundedHeapOnDenseOffbeatGraph(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{
			NewsroomFrontEntityID:    {ID: NewsroomFrontEntityID, Kind: EntityOther, Label: "Front"},
			NewsroomOffbeatsEntityID: {ID: NewsroomOffbeatsEntityID, Kind: EntityOther, Label: "Offbeats", ParentEntityID: NewsroomFrontEntityID},
		},
		Sources:  make(map[string]Source),
		Events:   make(map[string]Event),
		Backings: make(map[string]Backing),
	}

	// Build 800 dense offbeat outcome events with 30 entities each (spanning
	// ~1,200 distinct unowned entities) so pairwise co-entity buckets would
	// allocate >30 MiB under simultaneous per-entity maps, plus one clean qualifying
	// emergent beat cluster ("entity:solid_state_grid" co-occurring with
	// "entity:battery_storage" across 4 distinct sources and 3 distinct outlets).
	const totalNoiseEvents = 800
	const noiseEntitiesPerEvent = 30
	for i := 0; i < totalNoiseEvents; i++ {
		srcID := fmt.Sprintf("src-noise-%04d", i)
		evID := fmt.Sprintf("ev-noise-%04d", i)
		// Single outlet for noise events so they never qualify as an emergent
		// beat (minDistinctOutlets=2), mirroring the paper's long tail of
		// non-qualifying offbeat entities.
		ents := make([]string, 0, noiseEntitiesPerEvent)
		for j := 0; j < noiseEntitiesPerEvent; j++ {
			ents = append(ents, fmt.Sprintf("entity:tail_%04d", (i*7+j)%1200))
		}
		snap.Sources[srcID] = Source{
			ID:              srcID,
			ArrivedAt:       t0.Add(time.Duration(i) * time.Minute),
			OriginPublisher: "single-outlet.example",
			Mentions:        ents,
		}
		snap.Events[evID] = Event{
			Envelope: EventEnvelope{
				ID:             evID,
				Stroke:         StrokeOutcome,
				AuthorEntityID: CaptureDeskEntityID,
				BackingKind:    BackingSources,
				JoinedEntities: ents,
				CreatedAt:      t0.Add(time.Duration(i) * time.Minute),
			},
		}
		snap.Backings[srcID] = Backing{EventID: evID, SourceID: srcID}
	}

	qualOutlets := []string{"reuters.com", "apnews.com", "ft.com", "reuters.com"}
	for i := 0; i < 4; i++ {
		srcID := fmt.Sprintf("src-qual-%d", i)
		evID := fmt.Sprintf("ev-qual-%d", i)
		ents := []string{"entity:solid_state_grid", "entity:battery_storage"}
		if i == 0 {
			ents = append(ents, "entity:one_off_mention")
		}
		snap.Sources[srcID] = Source{
			ID:              srcID,
			ArrivedAt:       t0.Add(time.Duration(1000+i) * time.Minute),
			OriginPublisher: qualOutlets[i],
			Mentions:        ents,
		}
		snap.Events[evID] = Event{
			Envelope: EventEnvelope{
				ID:             evID,
				Stroke:         StrokeOutcome,
				AuthorEntityID: CaptureDeskEntityID,
				BackingKind:    BackingSources,
				JoinedEntities: ents,
				CreatedAt:      t0.Add(time.Duration(1000+i) * time.Minute),
			},
		}
		snap.Backings[srcID] = Backing{EventID: evID, SourceID: srcID}
	}

	idx := buildNewsroomIndex(snap)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	props := detectEmergentBeatsIndexed(idx, 3, 2)
	runtime.ReadMemStats(&after)

	if len(props) != 1 {
		t.Fatalf("proposals = %d, want 1: %+v", len(props), props)
	}
	p := props[0]
	if p.EventCount != 4 || p.OutletCount != 3 {
		t.Fatalf("proposal counts = (%d events, %d outlets), want (4, 3): %+v", p.EventCount, p.OutletCount, p)
	}
	if len(p.TopicEntities) != 2 || p.TopicEntities[0] != "entity:battery_storage" || p.TopicEntities[1] != "entity:solid_state_grid" {
		t.Fatalf("TopicEntities = %v, want [entity:battery_storage entity:solid_state_grid]", p.TopicEntities)
	}
	if len(p.DistinctOutlets) != 3 || p.DistinctOutlets[0] != "apnews.com" || p.DistinctOutlets[1] != "ft.com" || p.DistinctOutlets[2] != "reuters.com" {
		t.Fatalf("DistinctOutlets = %v, want [apnews.com ft.com reuters.com]", p.DistinctOutlets)
	}
	if len(p.EventIDs) != 4 || len(p.SourceIDs) != 4 {
		t.Fatalf("EventIDs=%v SourceIDs=%v, want 4 each", p.EventIDs, p.SourceIDs)
	}

	// Verify total bytes allocated by detectEmergentBeatsIndexed stay modest
	// (no O(entities^2) simultaneous co-entity/source/outlet map retention;
	// the old simultaneous-buckets code allocates >30 MiB on this fixture).
	allocBytes := after.TotalAlloc - before.TotalAlloc
	const maxExpectedAlloc = 12 << 20 // 12 MiB ceiling (passes under -race; old code fails at >30 MiB)
	if allocBytes > maxExpectedAlloc {
		t.Fatalf("detectEmergentBeatsIndexed allocated %d bytes (> %d ceiling)", allocBytes, maxExpectedAlloc)
	}
}

// Failure list (written from the live paper VM vm-1669020a at 03:16Z on
// 2026-12-22, f11221a59; 1,211 MB live under detectEmergentBeatsIndexed and
// /health 503 store_stalled):
//  4. Each promoted beat called Snapshot three times (promotion verify,
//     BootstrapNewsroomTree, read-back of one entity) and every beat commit
//     invalidates the cache: full-scope reads grew with N (20 for 10 beats).
//  5. RegisterNewsroomBeat read the whole scope to read back one entity.
//  6. Promoting from a caller's snapshot must still write every missing
//     entity (ancestors once) and the audit event, and be idempotent.
//  7. Anchors sharing one event set each materialized EventIDs, SourceIDs,
//     DistinctOutlets and TopicEntities before all but one was dropped.
func TestPromoteEmergentBeatsWithSnapshotDoesNotRescan(t *testing.T) {
	ctx := context.Background()
	wm, counted, _ := newCacheTestStore(t)
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	const beats = 10
	proposals := make([]EmergentBeatProposal, 0, beats)
	for i := 0; i < beats; i++ {
		var srcIDs []string
		for j, pub := range []string{"reuters.com", "apnews.com"} {
			id := fmt.Sprintf("src-promote-%d-%d", i, j)
			if err := wm.Arrive(ctx, Source{ID: id, BodyRef: "body:" + id, ArrivedAt: t0, OriginPublisher: pub}); err != nil {
				t.Fatalf("Arrive: %v", err)
			}
			srcIDs = append(srcIDs, id)
		}
		slug := fmt.Sprintf("topic-%02d", i)
		if i == beats-1 {
			slug = "topic-00/child" // under a beat promoted earlier in this loop
		}
		proposals = append(proposals, EmergentBeatProposal{
			ClusterKey:    slug,
			ProposedSlug:  slug,
			Label:         slug,
			TopicEntities: []string{fmt.Sprintf("entity:topic_%02d", i)},
			SourceIDs:     srcIDs,
			EventCount:    3,
		})
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := counted.loads.Load()
	var events []string
	for _, p := range proposals {
		ent, ev, err := PromoteEmergentBeatWithSnapshot(ctx, wm, snap, p, t0)
		if err != nil {
			t.Fatalf("promote %s: %v", p.ProposedSlug, err)
		}
		if ent.ID != NewsroomBeatPrefix+p.ProposedSlug {
			t.Fatalf("entity id = %q", ent.ID)
		}
		events = append(events, ev.Envelope.ID)
	}
	// Re-promoting from the same snapshot is a no-op, not an error.
	if _, _, err := PromoteEmergentBeatWithSnapshot(ctx, wm, snap, proposals[0], t0); err != nil {
		t.Fatalf("repeat promote: %v", err)
	}
	if got := counted.loads.Load() - before; got != 0 {
		t.Fatalf("promotion issued %d full-scope snapshot reads, want 0", got)
	}

	after, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{NewsroomFrontEntityID, NewsroomOffbeatsEntityID} {
		if _, ok := after.Entities[id]; !ok {
			t.Fatalf("missing stored %s", id)
		}
	}
	for i, p := range proposals {
		if _, ok := after.Entities[NewsroomBeatPrefix+p.ProposedSlug]; !ok {
			t.Fatalf("missing stored beat %s", p.ProposedSlug)
		}
		if _, ok := after.Events[events[i]]; !ok {
			t.Fatalf("missing audit event %s", events[i])
		}
	}
}

func TestRegisterNewsroomBeatDoesNotReadScope(t *testing.T) {
	ctx := context.Background()
	wm, counted, _ := newCacheTestStore(t)
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ent, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "energy/grid"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	// A repeat returns the stored entity, not a freshly built one.
	again, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "energy/grid", Label: "other"}, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.Label != ent.Label || !again.CreatedAt.Equal(ent.CreatedAt) {
		t.Fatalf("repeat returned %+v, want stored %+v", again, ent)
	}
	if got := counted.loads.Load(); got != 0 {
		t.Fatalf("RegisterNewsroomBeat issued %d full-scope snapshot reads, want 0", got)
	}
	for _, id := range []string{NewsroomFrontEntityID, NewsroomOffbeatsEntityID, NewsroomBeatPrefix + "energy", ent.ID} {
		if _, ok, err := wm.GetEntity(ctx, id); err != nil || !ok {
			t.Fatalf("GetEntity(%s) = %v, %v", id, ok, err)
		}
	}
	if _, ok, err := wm.GetEntity(ctx, NewsroomBeatPrefix+"absent"); err != nil || ok {
		t.Fatalf("GetEntity(absent) = %v, %v", ok, err)
	}
}

func TestDetectEmergentBeatsDoesNotMaterializeDuplicateClusters(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{NewsroomFrontEntityID: {ID: NewsroomFrontEntityID, Kind: EntityOther}},
		Sources:  make(map[string]Source),
		Events:   make(map[string]Event),
		Backings: make(map[string]Backing),
	}
	// 600 entities that all share the same 100 events: 600 candidate clusters,
	// one surviving proposal.
	const events, entities = 100, 600
	ents := make([]string, entities)
	for j := range ents {
		ents[j] = fmt.Sprintf("entity:dup_%04d", j)
	}
	for i := 0; i < events; i++ {
		srcID := fmt.Sprintf("src-dup-%04d", i)
		evID := fmt.Sprintf("ev-dup-%04d", i)
		snap.Sources[srcID] = Source{ID: srcID, ArrivedAt: t0, OriginPublisher: []string{"reuters.com", "apnews.com"}[i%2]}
		snap.Events[evID] = Event{Envelope: EventEnvelope{
			ID: evID, Stroke: StrokeOutcome, AuthorEntityID: CaptureDeskEntityID,
			BackingKind: BackingSources, JoinedEntities: ents, CreatedAt: t0,
		}}
		snap.Backings[srcID] = Backing{EventID: evID, SourceID: srcID}
	}

	idx := buildNewsroomIndex(snap)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	props := detectEmergentBeatsIndexed(idx, 3, 2)
	runtime.ReadMemStats(&after)

	if len(props) != 1 {
		t.Fatalf("proposals = %d, want 1", len(props))
	}
	p := props[0]
	if p.ProposedSlug != "dup-0000" || p.EventCount != events || p.OutletCount != 2 ||
		len(p.EventIDs) != events || len(p.SourceIDs) != events || len(p.DistinctOutlets) != 2 ||
		len(p.TopicEntities) != entities {
		t.Fatalf("proposal = slug %q events %d/%d sources %d outlets %d/%d topics %d",
			p.ProposedSlug, p.EventCount, len(p.EventIDs), len(p.SourceIDs), p.OutletCount, len(p.DistinctOutlets), len(p.TopicEntities))
	}
	allocBytes := after.TotalAlloc - before.TotalAlloc
	t.Logf("allocated %d bytes", allocBytes)
	const maxExpectedAlloc = 24 << 20
	if allocBytes > maxExpectedAlloc {
		t.Fatalf("detectEmergentBeatsIndexed allocated %d bytes (> %d ceiling)", allocBytes, maxExpectedAlloc)
	}
}
