package worldmachine

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// Invariant 5, load half: concurrent sweeps share one scope read and its decode.
// Not parallel: it reads process-wide allocation counters.
func TestTE1_ConcurrentSweepsShareOneScopeRead(t *testing.T) {
	ctx := context.Background()
	wm, counted, cache := newCacheTestStore(t)
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("src-load-%04d", i)
		if err := wm.Arrive(ctx, Source{ID: id, BodyRef: "body:" + id, ArrivedAt: time.Now().UTC(), OriginPublisher: "one.example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	load := func() {
		if _, err := wm.Snapshot(ctx); err != nil {
			t.Error(err)
		}
	}
	cache.Invalidate(wm.scope)
	before := counted.loads.Load()
	single := te1Allocated(load)

	cache.Invalidate(wm.scope)
	const sweeps = 8
	shared := te1Allocated(func() {
		var wg sync.WaitGroup
		for range sweeps {
			wg.Go(load)
		}
		wg.Wait()
	})
	if got := counted.loads.Load() - before; got != 2 {
		t.Fatalf("scope reads = %d, want one per invalidation (2)", got)
	}
	// Each sweep gets its own shallow copy of the maps, not its own decode.
	if shared > 3*single {
		t.Fatalf("%d concurrent sweeps allocated %d bytes, one load %d: they did not share the decode", sweeps, shared, single)
	}
}
