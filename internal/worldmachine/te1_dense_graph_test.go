package worldmachine

import (
	"fmt"
	"runtime"
	"testing"
	"time"
)

// Invariant 5: the sweep's memory grows with the graph, not with its square,
// and concurrent sweeps share one scope read. These tests do not run in
// parallel: they read process-wide allocation counters.
//
// This file stands alone (no other test helper): the counterexample script
// overlays it on the pre-fix revision.
//
// Failure list: the detector keeps one bucket of maps per entity at once (the
// December 2026 7.7 GiB OOM); it re-copies cached outlet lists per event; each
// concurrent sweep loads and decodes the whole scope.

// te1DenseGraph is n offbeat events, 24 entities each, over n entities, with
// one outlet throughout (nothing qualifies) so the whole cost is detection.
func te1DenseGraph(n int) *Snapshot {
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{NewsroomFrontEntityID: {ID: NewsroomFrontEntityID, Kind: EntityOther}},
		Sources:  make(map[string]Source, n), Events: make(map[string]Event, n), Backings: make(map[string]Backing, n),
	}
	for i := 0; i < n; i++ {
		srcID, evID := fmt.Sprintf("src-%05d", i), fmt.Sprintf("ev-%05d", i)
		ents := make([]string, 24)
		for j := range ents {
			ents[j] = fmt.Sprintf("entity:dense_%05d", (i*11+j)%n)
		}
		snap.Sources[srcID] = Source{ID: srcID, ArrivedAt: t0, OriginPublisher: "one.example.com", Mentions: ents}
		snap.Events[evID] = Event{Envelope: EventEnvelope{ID: evID, Stroke: StrokeOutcome, AuthorEntityID: CaptureDeskEntityID,
			BackingKind: BackingSources, JoinedEntities: ents, CreatedAt: t0}}
		snap.Backings[srcID] = Backing{EventID: evID, SourceID: srcID}
	}
	return snap
}

func te1Allocated(fn func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// te1MaxDoubling is the most a linear cost may grow when the input doubles;
// a quadratic one grows four times.
const te1MaxDoubling = 2.7

func te1Doubling(n int, run func(n int) func()) (ratio float64, small, large uint64) {
	a, b := run(n), run(2*n)
	small, large = te1Allocated(a), te1Allocated(b)
	return float64(large) / float64(small), small, large
}

func TestTE1_EmergentBeatDetectionScalesLinearly(t *testing.T) {
	const n = 600
	ratio, small, large := te1Doubling(n, func(n int) func() {
		idx := buildNewsroomIndex(te1DenseGraph(n))
		return func() {
			if got := detectEmergentBeatsIndexed(idx, 3, 2); len(got) != 0 {
				t.Errorf("proposals = %d, want none from one outlet", len(got))
			}
		}
	})
	t.Logf("allocated %d bytes at %d events, %d at %d (x%.2f)", small, n, large, 2*n, ratio)
	if ratio > te1MaxDoubling {
		t.Fatalf("allocation grew x%.2f when the graph doubled, want <= x%.1f", ratio, te1MaxDoubling)
	}
	// 4 KiB per event-entity edge is far above a streaming pass; simultaneous
	// per-entity buckets blow through it.
	if perEdge := large / uint64(2*n*24); perEdge > 512 {
		t.Fatalf("%d bytes per event-entity edge, want <= 512", perEdge)
	}
}

// Fault injection: the shape that OOMed (every entity keeps a map of every
// co-occurring entity) must fail the doubling bound.
func TestTE1_DoublingBoundCatchesQuadraticBuckets(t *testing.T) {
	var sink []map[int]struct{}
	ratio, _, _ := te1Doubling(300, func(n int) func() {
		return func() {
			sink = make([]map[int]struct{}, n)
			for i := range sink {
				sink[i] = make(map[int]struct{})
				for j := 0; j < n; j++ {
					sink[i][j] = struct{}{}
				}
			}
		}
	})
	runtime.KeepAlive(sink)
	if ratio <= te1MaxDoubling {
		t.Fatalf("quadratic buckets grew only x%.2f: the bound cannot catch them", ratio)
	}
}
