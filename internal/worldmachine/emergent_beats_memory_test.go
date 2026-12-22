package worldmachine

import (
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
