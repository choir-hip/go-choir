package worldmachine

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

type countingSnapshotStore struct {
	*objectgraph.SQLStore
	loads   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (s *countingSnapshotStore) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []objectgraph.ObjectKind, keep func(kind objectgraph.ObjectKind, metadata json.RawMessage) bool) ([]objectgraph.Object, error) {
	s.loads.Add(1)
	if s.entered != nil {
		s.entered <- struct{}{}
	}
	if s.release != nil {
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return nil, context.DeadlineExceeded
		}
	}
	return s.SQLStore.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, keep)
}

func newCacheTestStore(t *testing.T) (*Store, *countingSnapshotStore, *SnapshotCache) {
	t.Helper()
	db := dbxtest.SQLite(t).Write
	sqlStore := objectgraph.NewSQLStore(db)
	if err := sqlStore.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	counted := &countingSnapshotStore{SQLStore: sqlStore}
	cache := NewSnapshotCache()
	scope := Scope{OwnerID: "owner-cache", ComputerID: "comp-cache"}
	return NewStoreReadWrite(counted, counted, scope, cache), counted, cache
}

// Failure list (written before the fix):
//  1. Repeated Snapshot calls reload and decode the whole world-machine scope.
//  2. Concurrent Snapshot calls for one scope each issue their own scan.
//  3. A mutation (CommitConditional, success or conflict) leaves a stale
//     cached snapshot serving.
//  4. A caller mutating the maps of its returned snapshot corrupts the cache
//     for another caller.
func TestSnapshotCacheHitSingleflightImmutabilityAndInvalidation(t *testing.T) {
	ctx := context.Background()
	wm, counted, _ := newCacheTestStore(t)
	now := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	ent := Entity{ID: "ent-cache-1", Kind: EntityOther, Label: "cache", CreatedAt: now}
	if err := wm.PutEntity(ctx, ent); err != nil {
		t.Fatalf("PutEntity: %v", err)
	}
	// PutEntity invalidated; first Snapshot loads.
	snap1, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counted.loads.Load() != 1 {
		t.Fatalf("first Snapshot loads = %d, want 1", counted.loads.Load())
	}
	if _, ok := snap1.Entities[ent.ID]; !ok {
		t.Fatal("first Snapshot missing entity")
	}
	snap2, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counted.loads.Load() != 1 {
		t.Fatalf("second Snapshot loads = %d, want the cached 1", counted.loads.Load())
	}
	if _, ok := snap2.Entities[ent.ID]; !ok {
		t.Fatal("cached Snapshot missing entity")
	}

	// Caller-side map mutation must not corrupt the cached snapshot.
	delete(snap1.Entities, ent.ID)
	snap1.Entities["injected"] = Entity{ID: "injected"}
	snap1.Events["injected"] = Event{}
	snap3, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap3.Entities[ent.ID]; !ok {
		t.Fatal("cache was corrupted: caller's delete removed ent-cache-1")
	}
	if _, ok := snap3.Entities["injected"]; ok {
		t.Fatal("cache was corrupted: caller's insert leaked into the cache")
	}
	if _, ok := snap3.Events["injected"]; ok {
		t.Fatal("cache was corrupted: caller's event insert leaked into the cache")
	}

	// Singleflight: concurrent snapshots of one scope share one load.
	wmFlight, countedFlight, _ := newCacheTestStore(t)
	if err := wmFlight.PutEntity(ctx, ent); err != nil {
		t.Fatal(err)
	}
	// Warm the entity write's invalidation: next Snapshot loads through the
	// blocking wrapper.
	countedFlight.entered = make(chan struct{}, 8)
	countedFlight.release = make(chan struct{})
	const callers = 6
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	wg.Add(1)
	start := func() {
		defer wg.Done()
		s, err := wmFlight.Snapshot(ctx)
		if err != nil {
			errs <- err
			return
		}
		if _, ok := s.Entities[ent.ID]; !ok {
			errs <- context.DeadlineExceeded
		}
	}
	go start()
	select {
	case <-countedFlight.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first flight snapshot never reached the store")
	}
	for i := 1; i < callers; i++ {
		wg.Add(1)
		go start()
	}
	time.Sleep(40 * time.Millisecond)
	if got := countedFlight.loads.Load(); got != 1 {
		t.Fatalf("concurrent Snapshot loads = %d, want 1", got)
	}
	close(countedFlight.release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := countedFlight.loads.Load(); got != 1 {
		t.Fatalf("after flight loads = %d, want 1", got)
	}

	// Invalidation on CommitConditional success.
	if err := wm.PutEntity(ctx, Entity{ID: "ent-cache-2", Kind: EntityOther, Label: "two", CreatedAt: now}); err != nil {
		t.Fatalf("second PutEntity: %v", err)
	}
	snapAfterWrite, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counted.loads.Load() != 2 {
		t.Fatalf("loads after commit = %d, want 2 (invalidated)", counted.loads.Load())
	}
	if _, ok := snapAfterWrite.Entities["ent-cache-2"]; !ok {
		t.Fatal("snapshot after commit missing new entity")
	}

	// Invalidation on a conflicted CommitConditional too: even an error must
	// not leave a stale cached snapshot.
	cid, err := wm.canonicalID(KindEntity, "ent-cache-2")
	if err != nil {
		t.Fatal(err)
	}
	conflictObj, err := wm.marshalObject(KindEntity, "ent-cache-2", Entity{ID: "ent-cache-2", Kind: EntityOther, Label: "conflict", CreatedAt: now}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := wm.commitConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: cid, Exists: false}}, objectgraph.Batch{Objects: []objectgraph.Object{conflictObj}}); err == nil {
		t.Fatal("conflicting CommitConditional succeeded")
	}
	if _, err := wm.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if counted.loads.Load() != 3 {
		t.Fatalf("loads after conflicted commit = %d, want 3 (invalidated on error too)", counted.loads.Load())
	}

	// Invalidation after a projection batch that writes any choir.wm_* object
	// and Reset on Reopen are covered in internal/store.
}

func TestSnapshotCacheWaiterRecoversWhenLeaderCancels(t *testing.T) {
	cache := NewSnapshotCache()
	scope := Scope{OwnerID: "owner-sf", ComputerID: "comp-sf"}
	var loads atomic.Int32
	firstEntered := make(chan struct{})

	load := func(ctx context.Context) (*Snapshot, error) {
		n := loads.Add(1)
		if n == 1 {
			close(firstEntered)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		snap := &Snapshot{
			Entities: map[string]Entity{
				"ent-recovered": {ID: "ent-recovered", Kind: EntityOther, Label: "ok"},
			},
		}
		return snap, nil
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		_, err := cache.GetOrLoad(leaderCtx, scope, load)
		leaderErr <- err
	}()
	select {
	case <-firstEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("leader never started load")
	}

	// Start a waiter with a live context, let it join the in-flight entry,
	// then cancel the leader.
	waiterDone := make(chan struct {
		snap *Snapshot
		err  error
	}, 1)
	go func() {
		s, err := cache.GetOrLoad(context.Background(), scope, load)
		waiterDone <- struct {
			snap *Snapshot
			err  error
		}{snap: s, err: err}
	}()
	time.Sleep(25 * time.Millisecond)
	cancelLeader()

	if err := <-leaderErr; err != context.Canceled {
		t.Fatalf("leader err = %v, want context.Canceled", err)
	}
	select {
	case res := <-waiterDone:
		if res.err != nil {
			t.Fatalf("waiter failed after leader cancel: %v", res.err)
		}
		if res.snap == nil || res.snap.Entities["ent-recovered"].ID != "ent-recovered" {
			t.Fatalf("waiter got unexpected snapshot: %+v", res.snap)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not finish after leader cancel")
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("loads = %d, want 2 (cancelled leader + recovered waiter)", got)
	}
}
