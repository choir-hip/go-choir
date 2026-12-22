package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (K23 rev2): through the real projection tape,
//  1. two writers that expect the same content hash both pass the read-pool
//     check and the second silently overwrites the first;
//  2. a DeleteObject that read the object before an update tombstones it with
//     the older content;
//  3. a refused write leaves an event on the tape.

// gateOGWrites holds every guarded write between its read-pool check and the
// append until n of them have arrived, so all passed the check on one state.
func gateOGWrites(h *tapeHarness, n int) {
	inner := h.store.projectionTape.interceptOG
	var mu sync.Mutex
	arrived := 0
	open := make(chan struct{})
	h.store.ogStore.SetMutationInterceptor(func(ctx context.Context, objects []objectgraph.Object, edges []objectgraph.Edge) error {
		mu.Lock()
		arrived++
		if arrived == n {
			close(open)
		}
		mu.Unlock()
		select {
		case <-open:
		case <-ctx.Done():
			return ctx.Err()
		}
		return inner(ctx, objects, edges)
	})
}

func conditionalTestObject(body string) objectgraph.Object {
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	return objectgraph.Object{
		CanonicalID: "obj:k23-conditional", ObjectKind: "choir.commitment_record", OwnerID: "owner-k23",
		ComputerID: "computer-telemetry", ContentHash: "hash-" + body, Body: []byte(`{"v":"` + body + `"}`),
		Metadata: []byte(`{}`), CreatedAt: at, UpdatedAt: at,
	}
}

func conditionalBothHarnesses(t *testing.T, fn func(t *testing.T, h *tapeHarness)) {
	t.Run("plain", func(t *testing.T) { fn(t, newTapeHarness(t)) })
	t.Run("sealed", func(t *testing.T) {
		h := newTapeHarness(t)
		h.useSealing()
		fn(t, h)
	})
}

func seedConditionalObject(t *testing.T, ctx context.Context, h *tapeHarness) objectgraph.Object {
	t.Helper()
	seed := conditionalTestObject("seed")
	if err := h.store.ogStore.PutObject(ctx, seed); err != nil {
		t.Fatal(err)
	}
	return seed
}

func TestProjectionConditionalWritersNeverOverwriteEachOther(t *testing.T) {
	conditionalBothHarnesses(t, func(t *testing.T, h *tapeHarness) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		seed := seedConditionalObject(t, ctx, h)
		events := len(h.tape.snapshot())
		gateOGWrites(h, 2)

		bodies := []string{"first", "second"}
		errs := make([]error, len(bodies))
		var wg sync.WaitGroup
		for i, body := range bodies {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = h.store.ogStore.PutBatchConditional(ctx,
					[]objectgraph.ObjectCondition{{CanonicalID: seed.CanonicalID, Exists: true, ExpectedContentHash: seed.ContentHash}},
					objectgraph.Batch{Objects: []objectgraph.Object{conditionalTestObject(body)}})
			}()
		}
		wg.Wait()

		won := -1
		for i, err := range errs {
			switch {
			case err == nil && won < 0:
				won = i
			case errors.Is(err, objectgraph.ErrConflict) && errors.Is(err, computerevent.ErrBatchRefused):
			default:
				t.Fatalf("writer errors = %v, want one nil and one ErrConflict", errs)
			}
		}
		if won < 0 {
			t.Fatalf("writer errors = %v, want one winner", errs)
		}
		stored, err := h.store.ogStore.GetObject(ctx, seed.CanonicalID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.ContentHash != "hash-"+bodies[won] {
			t.Fatalf("stored %q, want the winner %q", stored.ContentHash, bodies[won])
		}
		if got := len(h.tape.snapshot()) - events; got != 1 {
			t.Fatalf("tape events = %d, want 1 (a refused write appends nothing)", got)
		}
	})
}

// Both writers pass the pre-flight check on the seed, then commit in the
// given order: the first wins and the second is refused.
func TestDeleteObjectRacingAnUpdateNeverOverwritesIt(t *testing.T) {
	for _, first := range []string{"update", "delete"} {
		t.Run(first+" first", func(t *testing.T) {
			conditionalBothHarnesses(t, func(t *testing.T, h *tapeHarness) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				seed := seedConditionalObject(t, ctx, h)

				inner := h.store.projectionTape.interceptOG
				arrived := make(chan struct{}, 2)
				release := map[bool]chan struct{}{false: make(chan struct{}), true: make(chan struct{})}
				h.store.ogStore.SetMutationInterceptor(func(ctx context.Context, objects []objectgraph.Object, edges []objectgraph.Edge) error {
					isDelete := objects[0].Tombstone
					arrived <- struct{}{}
					<-release[isDelete]
					return inner(ctx, objects, edges)
				})
				results := map[string]chan error{"update": make(chan error, 1), "delete": make(chan error, 1)}
				go func() {
					results["update"] <- h.store.ogStore.PutBatchConditional(ctx,
						[]objectgraph.ObjectCondition{{CanonicalID: seed.CanonicalID, Exists: true, ExpectedContentHash: seed.ContentHash}},
						objectgraph.Batch{Objects: []objectgraph.Object{conditionalTestObject("updated")}})
				}()
				go func() { results["delete"] <- h.store.ogStore.DeleteObject(ctx, seed.CanonicalID) }()
				<-arrived
				<-arrived

				second := "delete"
				if first == "delete" {
					second = "update"
				}
				close(release[first == "delete"])
				if err := <-results[first]; err != nil {
					t.Fatalf("%s (first): %v", first, err)
				}
				close(release[second == "delete"])
				if err := <-results[second]; !errors.Is(err, objectgraph.ErrConflict) {
					t.Fatalf("%s (second): got %v, want ErrConflict", second, err)
				}
				stored, err := h.store.ogStore.GetObject(ctx, seed.CanonicalID)
				if err != nil {
					t.Fatal(err)
				}
				wantTombstone, wantHash := false, "hash-updated"
				if first == "delete" {
					wantTombstone, wantHash = true, seed.ContentHash
				}
				if stored.Tombstone != wantTombstone || stored.ContentHash != wantHash {
					t.Fatalf("stored tombstone=%v hash=%q", stored.Tombstone, stored.ContentHash)
				}
			})
		})
	}
}

// A caller reads a live object, a delete commits, and only then does the
// caller's conditional write start: the tombstone keeps the hash and version,
// and the write must not revive it.
func TestStaleConditionalUpdateAfterDeleteIsRefused(t *testing.T) {
	conditionalBothHarnesses(t, func(t *testing.T, h *tapeHarness) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		seedConditionalObject(t, ctx, h)
		read, err := h.store.ogStore.GetObject(ctx, conditionalTestObject("seed").CanonicalID)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.store.ogStore.DeleteObject(ctx, read.CanonicalID); err != nil {
			t.Fatal(err)
		}
		events := len(h.tape.snapshot())

		err = h.store.ogStore.PutBatchConditional(ctx,
			[]objectgraph.ObjectCondition{{CanonicalID: read.CanonicalID, Exists: true,
				ExpectedVersionID: read.VersionID, ExpectedContentHash: read.ContentHash}},
			objectgraph.Batch{Objects: []objectgraph.Object{conditionalTestObject("updated")}})
		if !errors.Is(err, objectgraph.ErrConflict) {
			t.Fatalf("stale update: got %v, want ErrConflict", err)
		}
		stored, err := h.store.ogStore.GetObject(ctx, read.CanonicalID)
		if err != nil {
			t.Fatal(err)
		}
		if !stored.Tombstone || stored.ContentHash != read.ContentHash {
			t.Fatalf("stored tombstone=%v hash=%q, want the tombstone", stored.Tombstone, stored.ContentHash)
		}
		if got := len(h.tape.snapshot()) - events; got != 0 {
			t.Fatalf("tape events = %d, want 0", got)
		}
		if err := h.store.ogStore.DeleteObject(ctx, read.CanonicalID); err != nil {
			t.Fatalf("repeated delete: %v", err)
		}
	})
}
