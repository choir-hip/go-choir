package worldmachine

import (
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"testing"
)

// Failure list: two different sets under one hash get one ID; an equal set
// added again gets a new ID; a set past 64 members loses members; a sparse and
// a dense set are confused; a set changes when the caller's buffer or a later
// set is written; sparse sets cost memory in proportion to the largest ID.
func TestOutletSetPoolKeepsCollidingSetsApart(t *testing.T) {
	t.Parallel()
	var p outletSetPool
	sets := [][]uint32{nil, {0}, {1}, {0, 1}, {64}, {0, 64}, {63, 64, 200}, {1 << 20}, {0, 1, 2, 3, 4, 5, 6, 7}}
	ids := make([]int32, len(sets))
	var buf []uint32
	for i, s := range sets {
		buf = append(buf[:0], s...)
		ids[i] = p.internHashed(buf, 7)
		clear(buf)
	}
	for i, s := range sets {
		if got := p.internHashed(slices.Clone(s), 7); got != ids[i] {
			t.Fatalf("set %d re-added as %d, was %d", i, got, ids[i])
		}
		if got := p.appendMembers(nil, ids[i]); !slices.Equal(got, s) {
			t.Fatalf("set %d reads back as %v, want %v", i, got, s)
		}
		for j := range i {
			if ids[i] == ids[j] {
				t.Fatalf("sets %d and %d share id %d", j, i, ids[i])
			}
		}
	}
}

func TestOutletSetPoolMatchesReferenceAcrossRepresentations(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(1))
	var p outletSetPool
	byKey := map[string]int32{}
	var want [][]uint32
	var ids []int32
	for i := range 4000 {
		max := 1 + rng.Intn(2000)
		n := rng.Intn(1 + rng.Intn(90))
		members := map[uint32]bool{}
		for range n {
			members[uint32(rng.Intn(max))] = true
		}
		var s []uint32
		for m := range members {
			s = append(s, m)
		}
		slices.Sort(s)
		id := p.intern(s)
		key := fmt.Sprint(s)
		if prev, ok := byKey[key]; ok && prev != id {
			t.Fatalf("round %d: equal set got id %d, was %d", i, id, prev)
		} else if !ok && int(id) != len(byKey) {
			t.Fatalf("round %d: new set got id %d, want %d", i, id, len(byKey))
		}
		byKey[key] = id
		want, ids = append(want, s), append(ids, id)
	}
	union := make([]uint64, 2000/64+1)
	ref := map[uint32]bool{}
	for i := range want {
		if got := p.appendMembers(nil, ids[i]); !slices.Equal(got, want[i]) {
			t.Fatalf("set %d reads back as %v, want %v", i, got, want[i])
		}
		p.unionInto(union, ids[i])
		for _, m := range want[i] {
			ref[m] = true
		}
		if countBits(union) != len(ref) {
			t.Fatalf("union after set %d has %d members, want %d", i, countBits(union), len(ref))
		}
	}
}

func TestOutletSetPoolSparseSingletonsStayLinear(t *testing.T) {
	const n = 16384
	var before, after runtime.MemStats
	var p outletSetPool
	member := make([]uint32, 1)
	runtime.ReadMemStats(&before)
	for i := range n {
		member[0] = uint32(i)
		p.intern(member)
	}
	runtime.ReadMemStats(&after)
	// Dense-through-maxID words would take n*n/16 = 16 MiB before growth.
	if got := after.TotalAlloc - before.TotalAlloc; got > 256*n {
		t.Fatalf("interning %d singletons allocated %d bytes", n, got)
	}
}

// Dense outlet words cost the whole detection about 131 MB on this shape; the
// per-item ID lists before them took about 27 MB.
func TestDetectEmergentBeatsDistinctSingletonOutletsMemory(t *testing.T) {
	snap := waveP3SingletonOutletSnapshot(16384)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	DetectEmergentBeats(snap, 3, 2)
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 45<<20 {
		t.Fatalf("detection allocated %d bytes", got)
	}
}
