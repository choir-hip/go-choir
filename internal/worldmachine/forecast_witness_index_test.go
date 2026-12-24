package worldmachine

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// Failure list (written before the fix, from the Paper's CPU profile of
// 2026-12-24, where 50% of 3.3 cores was one map built per candidate source):
//  1. The indexed check allocates for every candidate source it looks at. It
//     shows only for a forecast joining more than 8 entities, as the front
//     desk's does: Go keeps a smaller map on the stack.
//  2. An ordered index picks another witness than the full scan: a tie on
//     arrival, a source on several joined entities, or a time bound.
//  3. Reading every beat's lifecycle builds the newsroom index once per beat.

// forecastIndexSnapshot has nSrc attached sources over few entities, so each
// entity's candidate list is long, with many equal arrival times.
func forecastIndexSnapshot(rng *rand.Rand, nSrc, nFc int) *Snapshot {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{}, Sources: map[string]Source{}, Events: map[string]Event{},
		Backings: map[string]Backing{}, Citations: map[string]Citation{},
		Supersessions: map[string]string{}, Settlements: map[string]HorizonSettlement{},
	}
	ents := func(n int) []string {
		out := make([]string, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, fmt.Sprintf("entity:e%d", rng.Intn(8)))
		}
		return out
	}
	for i := 0; i < nSrc; i++ {
		id := fmt.Sprintf("src-%04d", rng.Intn(1<<30))
		snap.Sources[id] = Source{ID: id, ArrivedAt: base.Add(time.Duration(rng.Intn(40)) * time.Hour), Mentions: ents(rng.Intn(4))}
		snap.Backings[id] = Backing{SourceID: id, EventID: fmt.Sprintf("ev-%d", rng.Intn(20))}
	}
	for i := 0; i < nFc; i++ {
		id := fmt.Sprintf("fc-%03d", i)
		ev := Event{Envelope: EventEnvelope{ID: id, Stroke: StrokeForecast, CreatedAt: base.Add(time.Duration(rng.Intn(40)) * time.Hour), JoinedEntities: ents(rng.Intn(4))}}
		if rng.Intn(2) == 0 {
			ev.Envelope.Horizon = ev.Envelope.CreatedAt.Add(time.Duration(rng.Intn(20)) * time.Hour)
		}
		if rng.Intn(3) == 0 {
			ev.Envelope.Span.Start = ev.Envelope.CreatedAt.Add(time.Duration(rng.Intn(8)-4) * time.Hour)
		}
		if rng.Intn(3) == 0 {
			ev.Envelope.Span.End = ev.Envelope.CreatedAt.Add(time.Duration(rng.Intn(20)) * time.Hour)
		}
		snap.Events[id] = ev
	}
	return snap
}

func TestIndexedForecastCheckMatchesFullScan(t *testing.T) {
	met, unmet := 0, 0
	for seed := int64(0); seed < 40; seed++ {
		snap := forecastIndexSnapshot(rand.New(rand.NewSource(seed)), 120, 60)
		idx := buildSourcesByEntity(snap)
		for id, fc := range snap.Events {
			want, err := CheckForecast(snap, id)
			if err != nil {
				t.Fatal(err)
			}
			got := checkForecastIndexed(snap, fc, idx)
			if got != want {
				t.Fatalf("seed %d %s: indexed %+v, full scan %+v", seed, id, got, want)
			}
			if want.LiveMet {
				met++
			} else {
				unmet++
			}
		}
	}
	if met < 100 || unmet < 100 {
		t.Fatalf("the generator no longer covers both outcomes: met=%d unmet=%d", met, unmet)
	}
}

func TestIndexedForecastCheckDoesNotAllocatePerCandidate(t *testing.T) {
	snap := forecastIndexSnapshot(rand.New(rand.NewSource(1)), 5000, 1)
	joined := make([]string, 200) // the front desk joins every beat's topics
	for i := range joined {
		joined[i] = fmt.Sprintf("entity:e%d", i)
	}
	// Every source arrived too early for this one.
	fc := Event{Envelope: EventEnvelope{ID: "fc-late", Stroke: StrokeForecast,
		CreatedAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), JoinedEntities: joined}}
	early := fc
	early.Envelope.CreatedAt = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	idx := buildSourcesByEntity(snap)
	checkForecastIndexed(snap, fc, idx) // the first read orders the lists
	if n := testing.AllocsPerRun(20, func() {
		checkForecastIndexed(snap, fc, idx)
		checkForecastIndexed(snap, early, idx)
	}); n > 4 {
		t.Fatalf("checking two forecasts over 5000 sources allocated %.0f times", n)
	}
}

func TestBeatLifecyclesMatchesPerBeatRead(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	snap := &Snapshot{Entities: map[string]Entity{}, Events: map[string]Event{}}
	for i := 0; i < 12; i++ {
		id := NewsroomBeatEntityID(fmt.Sprintf("beat-%d", i))
		snap.Entities[id] = Entity{ID: id, Kind: EntityDesk, ParentEntityID: NewsroomFrontEntityID, CreatedAt: at}
		if i%2 == 0 {
			fid := fmt.Sprintf("fc-%d", i)
			snap.Events[fid] = Event{Envelope: EventEnvelope{ID: fid, Stroke: StrokeForecast, AuthorEntityID: id, CreatedAt: at}}
		}
	}
	// PutEntity only trims, so a stored ID need not be canonical. One has no
	// canonical entity and one has, and both carry a forecast of their own.
	prefix := strings.TrimSuffix(NewsroomBeatEntityID("beat-1"), "beat-1")
	alone, twin := prefix+"Energy/Alpha", prefix+"BEAT-1"
	for i, id := range []string{alone, twin} {
		snap.Entities[id] = Entity{ID: id, Kind: EntityDesk, ParentEntityID: NewsroomFrontEntityID, CreatedAt: at}
		fid := fmt.Sprintf("fc-raw-%d", i)
		snap.Events[fid] = Event{Envelope: EventEnvelope{ID: fid, Stroke: StrokeForecast, AuthorEntityID: id, CreatedAt: at}}
	}
	all := BeatLifecycles(snap)
	if len(all) != 14 {
		t.Fatalf("BeatLifecycles returned %d beats, want 14", len(all))
	}
	if all[alone] != "" || all[twin] == "" {
		t.Fatalf("raw IDs: alone %q, with a canonical twin %q", all[alone], all[twin])
	}
	seen := map[BeatLifecycleState]int{}
	for id, got := range all {
		if want := BeatLifecycle(snap, id); got != want {
			t.Fatalf("%s: %q, want %q", id, got, want)
		}
		seen[got]++
	}
	if seen[BeatLifecycleActive] == 0 || seen[BeatLifecycleSeed] == 0 {
		t.Fatalf("fixture covers one state only: %v", seen)
	}
	if got := BeatLifecycles(nil); len(got) != 0 {
		t.Fatalf("nil snapshot returned %v", got)
	}
}
