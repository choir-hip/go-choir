package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

type countingSnapshotStore struct {
	*objectgraph.SQLStore
	loads   atomic.Int32
	entered chan struct{}
	release chan struct{}
	// readDone/publish block after the scan has read its rows, so a write
	// landing in between is absent from them.
	readDone chan struct{}
	publish  chan struct{}
	// failCommit, when set, is returned by the next conditional writes.
	failCommit error
}

func (s *countingSnapshotStore) PutBatchConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	if s.failCommit != nil {
		return s.failCommit
	}
	return s.SQLStore.PutBatchConditional(ctx, conditions, batch)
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
	out, err := s.SQLStore.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, keep)
	if s.publish != nil {
		s.readDone <- struct{}{}
		<-s.publish
	}
	return out, err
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

	// Write-through on CommitConditional success: no reload.
	if err := wm.PutEntity(ctx, Entity{ID: "ent-cache-2", Kind: EntityOther, Label: "two", CreatedAt: now}); err != nil {
		t.Fatalf("second PutEntity: %v", err)
	}
	snapAfterWrite, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counted.loads.Load() != 1 {
		t.Fatalf("loads after commit = %d, want 1 (written through)", counted.loads.Load())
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
	if counted.loads.Load() != 2 {
		t.Fatalf("loads after conflicted commit = %d, want 2 (invalidated on error)", counted.loads.Load())
	}

	// Write-through from a projection batch and Reset on Reopen are covered in
	// internal/store.
}

// Failure list (written before the fix, 2026-12-22 Paper VM traces):
//
//	F1. A caller's deadline cancels the shared load, so the next caller starts
//	    over and a load longer than any one deadline never completes.
//	F2. A commit landing mid-load discards the loaded snapshot.
//	F3. Every commit drops the cache, or a written-through snapshot differs
//	    from a fresh load.
//	F4. Write-through races with readers cloning the cached snapshot.
//	F5. A tombstone or Reset lets a stale snapshot serve or publish.
func TestSnapshotCacheF1LoadOutlivesCancelledFirstCaller(t *testing.T) {
	cache := NewSnapshotCache()
	scope := Scope{OwnerID: "owner-f1", ComputerID: "comp-f1"}
	var loads atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	type key struct{}
	load := func(ctx context.Context) (*Snapshot, error) {
		if loads.Add(1) == 1 {
			close(entered)
		}
		if ctx.Value(key{}) != "kept" {
			return nil, errors.New("load ctx lost the caller's values")
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &Snapshot{Entities: map[string]Entity{"e": {ID: "e"}}}, nil
	}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "kept"))
	first := make(chan error, 1)
	go func() {
		_, err := cache.GetOrLoad(ctx, scope, load)
		first <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first caller err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first caller did not return on its own cancel")
	}
	close(release)
	snap, err := cache.GetOrLoad(context.WithValue(context.Background(), key{}, "kept"), scope, load)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Entities["e"].ID != "e" || loads.Load() != 1 {
		t.Fatalf("second caller: entities=%v loads=%d, want the first load", snap.Entities, loads.Load())
	}
}

// writeEveryKind drives one write of every snapshot relation: entity, source,
// outcome event, backing, split, merge, forecast, supersession, citation and
// settlement.
func writeEveryKind(t *testing.T, wm *Store, now time.Time) {
	t.Helper()
	ctx := context.Background()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	outcome := func(id string) Event {
		return Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: "desk:a", Stroke: StrokeOutcome, Tense: TensePast, BackingKind: BackingSources, CreatedAt: now}}
	}
	forecast := func(id, supersedes string, at time.Time) Event {
		return Event{
			Envelope: EventEnvelope{ID: id, AuthorEntityID: "desk:a", Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim, CreatedAt: at, Horizon: now.Add(time.Hour), JoinedEntities: []string{"ent-w"}, SupersedesEventID: supersedes},
			Payload:  &EventPayload{Claim: &ClaimSpec{Probability: 0.4, Horizon: now.Add(time.Hour)}},
		}
	}
	must("PutEntity", wm.PutEntity(ctx, Entity{ID: "ent-w", Kind: EntityOther, Label: "w", CreatedAt: now}))
	for _, id := range []string{"s1", "s2", "s3"} {
		must("Arrive "+id, wm.Arrive(ctx, Source{ID: id, BodyRef: "ref:" + id, ArrivedAt: now, Mentions: []string{"ent-w"}}))
	}
	must("open ev1", wm.OpenOutcomeEvent(ctx, outcome("ev1")))
	must("open ev2", wm.OpenOutcomeEvent(ctx, outcome("ev2")))
	for _, id := range []string{"s1", "s2"} {
		must("Attach "+id, wm.Attach(ctx, id, "ev1", "desk:a", now))
	}
	must("Attach s3", wm.Attach(ctx, "s3", "ev2", "desk:a", now))
	must("Split", wm.Split(ctx, "ev1", outcome("ev3"), []string{"s2"}, "desk:a", now.Add(time.Minute)))
	must("Merge", wm.Merge(ctx, "ev3", "ev2", "desk:a", now.Add(2*time.Minute)))
	must("Call fc1", wm.Call(ctx, forecast("fc1", "", now)))
	must("Call fc2", wm.Call(ctx, forecast("fc2", "fc1", now.Add(time.Second))))
	must("Cite", wm.Cite(ctx, Citation{FromEventID: "ev2", ToEventID: "ev1", Kind: CiteSupports, CreatedAt: now, AuthorEntityID: "desk:a"}))
	_, err := wm.SettleAtHorizon(ctx, "fc2", now.Add(3*time.Hour))
	must("SettleAtHorizon", err)
}

func assertMatchesFreshLoad(t *testing.T, wm *Store, counted *countingSnapshotStore) {
	t.Helper()
	ctx := context.Background()
	got, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewStore(counted.SQLStore, wm.scope).Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Backings) != 3 || len(want.Settlements) != 1 || len(want.Supersessions) != 1 || len(want.Citations) == 0 {
		t.Fatalf("fixture does not cover the relations: %+v", want)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("written-through snapshot differs from a fresh load:\n got %+v\nwant %+v", got, want)
	}
}

func TestSnapshotCacheF3WriteThroughMatchesFreshLoad(t *testing.T) {
	wm, counted, _ := newCacheTestStore(t)
	if _, err := wm.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeEveryKind(t, wm, time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC))
	assertMatchesFreshLoad(t, wm, counted)
	if got := counted.loads.Load(); got != 1 {
		t.Fatalf("loads = %d, want 1: a commit dropped the cache", got)
	}
}

func TestSnapshotCacheF2CommitMidLoadIsReplayed(t *testing.T) {
	wm, counted, _ := newCacheTestStore(t)
	counted.readDone = make(chan struct{}, 1)
	counted.publish = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := wm.Snapshot(context.Background())
		done <- err
	}()
	<-counted.readDone // the scan has read an empty scope and not yet published

	// A second handle on the same cache writes; its own snapshot reads (Split,
	// Merge, SettleAtHorizon) would join the blocked load, so only the writes
	// that need none run here.
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	writer := NewStoreReadWrite(counted.SQLStore, counted.SQLStore, wm.scope, wm.cache)
	if err := writer.PutEntity(ctx, Entity{ID: "ent-mid", Kind: EntityOther, Label: "mid", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Arrive(ctx, Source{ID: "s-mid", BodyRef: "ref", ArrivedAt: now}); err != nil {
		t.Fatal(err)
	}
	close(counted.publish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Entities["ent-mid"]; !ok {
		t.Fatal("entity committed mid-load is missing")
	}
	if _, ok := snap.Sources["s-mid"]; !ok {
		t.Fatal("source committed mid-load is missing")
	}
	if got := counted.loads.Load(); got != 1 {
		t.Fatalf("loads = %d, want 1: the mid-load commit discarded the load", got)
	}
}

func TestSnapshotCacheF4ConcurrentReadAndApplyIsRaceFree(t *testing.T) {
	ctx := context.Background()
	wm, _, _ := newCacheTestStore(t)
	if _, err := wm.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 100 {
			if err := wm.PutEntity(ctx, Entity{ID: fmt.Sprintf("ent-%d", i), CreatedAt: now}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			snap, err := wm.Snapshot(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			for range snap.Entities {
			}
			if _, err := wm.HasActiveParentGroundForecast(ctx); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Entities) != 100 {
		t.Fatalf("entities = %d, want 100", len(snap.Entities))
	}
}

func TestSnapshotCacheF5TombstoneAndResetNeverServeStale(t *testing.T) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-f5", ComputerID: "comp-f5"}
	cache := NewSnapshotCache()
	var loads atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{})
	load := func(context.Context) (*Snapshot, error) {
		n := loads.Add(1)
		if n == 1 {
			// The old database: ignores cancellation and still returns rows.
			close(entered)
			<-release
		}
		return &Snapshot{Entities: map[string]Entity{"e": {ID: "e", Label: fmt.Sprint(n)}}}, nil
	}
	first := make(chan *Snapshot, 1)
	go func() {
		snap, err := cache.GetOrLoad(ctx, scope, load)
		if err != nil {
			t.Error(err)
		}
		first <- snap
	}()
	<-entered
	cache.Reset()
	close(release)
	if snap := <-first; snap == nil || snap.Entities["e"].Label != "2" {
		t.Fatalf("a waiter was served the pre-Reset load: %+v", snap)
	}
	snap, err := cache.GetOrLoad(ctx, scope, load)
	if err != nil || snap.Entities["e"].Label != "2" || loads.Load() != 2 {
		t.Fatalf("after Reset: %+v loads=%d err=%v", snap, loads.Load(), err)
	}

	for name, obj := range map[string]objectgraph.Object{
		"tombstone":   {ObjectKind: KindEntity, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID, Body: []byte(`{"id":"e"}`), Tombstone: true},
		"undecodable": {ObjectKind: KindEntity, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID, Body: []byte(`{`)},
	} {
		if _, err := cache.GetOrLoad(ctx, scope, load); err != nil {
			t.Fatal(err)
		}
		before := loads.Load()
		cache.ApplyObjects(scope, []objectgraph.Object{obj})
		if _, err := cache.GetOrLoad(ctx, scope, load); err != nil {
			t.Fatal(err)
		}
		if loads.Load() != before+1 {
			t.Fatalf("%s: loads = %d, want %d (invalidated)", name, loads.Load(), before+1)
		}
	}
}

// doneSignalCtx reports when a caller starts waiting on it, so a test knows a
// second caller has joined an in-flight load.
type doneSignalCtx struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *doneSignalCtx) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

// F6: a waiter on a load that is invalidated mid-flight must not be served the
// load's pre-write rows.
func TestSnapshotCacheF6InvalidateMidLoadNeverServesWaiterStale(t *testing.T) {
	for name, invalidate := range map[string]func(*SnapshotCache, Scope){
		"invalidate": func(c *SnapshotCache, scope Scope) { c.Invalidate(scope) },
		"tombstone": func(c *SnapshotCache, scope Scope) {
			c.ApplyObjects(scope, []objectgraph.Object{{ObjectKind: KindEntity, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID, Body: []byte(`{"id":"gone"}`), Tombstone: true}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			wm, counted, cache := newCacheTestStore(t)
			counted.readDone = make(chan struct{}, 8)
			counted.publish = make(chan struct{})
			type result struct {
				snap *Snapshot
				err  error
			}
			call := func(ctx context.Context) chan result {
				out := make(chan result, 1)
				go func() {
					snap, err := wm.Snapshot(ctx)
					out <- result{snap, err}
				}()
				return out
			}
			first := call(ctx)
			<-counted.readDone // the scan has read an empty scope and not yet published

			now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
			writer := NewStoreReadWrite(counted.SQLStore, counted.SQLStore, wm.scope, cache)
			if err := writer.PutEntity(ctx, Entity{ID: "ent-mid", Kind: EntityOther, Label: "mid", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			joined := &doneSignalCtx{Context: ctx, waiting: make(chan struct{})}
			waiter := call(joined)
			<-joined.waiting
			invalidate(cache, wm.scope)
			close(counted.publish)

			for who, ch := range map[string]chan result{"first caller": first, "waiter": waiter} {
				got := <-ch
				if got.err != nil {
					t.Fatalf("%s: %v", who, got.err)
				}
				if _, ok := got.snap.Entities["ent-mid"]; !ok {
					t.Errorf("%s was served the pre-write snapshot: %v", who, got.snap.Entities)
				}
			}
		})
	}
}

// F7: a warm cached answer is still refused on an ended context.
func TestHasActiveParentGroundForecastRefusesEndedContext(t *testing.T) {
	wm, _, _ := newCacheTestStore(t)
	if _, err := wm.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := wm.HasActiveParentGroundForecast(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// Failure list (written before the fix): BootstrapNewsroomTree loads the whole
// world-machine scope to register entities it can point-read.
func TestBootstrapNewsroomTreeSkipsScopeLoad(t *testing.T) {
	ctx := context.Background()
	wm, counted, _ := newCacheTestStore(t)
	now := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)
	first, err := BootstrapNewsroomTree(ctx, wm, nil, now)
	if err != nil {
		t.Fatalf("first BootstrapNewsroomTree: %v", err)
	}
	second, err := BootstrapNewsroomTree(ctx, wm, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("second BootstrapNewsroomTree: %v", err)
	}
	if len(first.Created) != 2 || len(second.Created) != 0 || len(second.Existing) != 2 {
		t.Fatalf("first=%+v second=%+v, want 2 created then 2 existing", first, second)
	}
	if got := counted.loads.Load(); got != 0 {
		t.Fatalf("scope loads = %d, want 0", got)
	}
}

// Failure list (from the Paper, 2026-12-24: 98 "begin condition tx: context
// deadline exceeded" lines in three hours, each followed by a full reload):
//  1. A commit whose context has already ended drops the cached snapshot, so
//     every other caller waits for a full reload although nothing was written.
//  2. A commit that fails before its write starts does the same.
//  3. A commit that may have written still serves the old snapshot.
func TestSnapshotCacheF7OnlyAWriteThatMayHaveLandedDropsIt(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		fail  error
		ended bool
		loads int32
	}{
		{name: "ended context", ended: true, loads: 1},
		{name: "write not started", fail: fmt.Errorf("begin: %w: %w", objectgraph.ErrWriteNotStarted, context.DeadlineExceeded), loads: 1},
		{name: "unknown outcome", fail: context.DeadlineExceeded, loads: 2},
		{name: "conflict", fail: objectgraph.ErrConflict, loads: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wm, counted, _ := newCacheTestStore(t)
			if _, err := wm.Snapshot(ctx); err != nil {
				t.Fatal(err)
			}
			writeCtx := ctx
			if tc.ended {
				ended, cancel := context.WithCancel(ctx)
				cancel()
				writeCtx = ended
			}
			counted.failCommit = tc.fail
			if err := wm.commitConditional(writeCtx, nil, objectgraph.Batch{}); err == nil {
				t.Fatal("the commit succeeded")
			}
			counted.failCommit = nil
			if _, err := wm.Snapshot(ctx); err != nil {
				t.Fatal(err)
			}
			if got := counted.loads.Load(); got != tc.loads {
				t.Fatalf("scope loads = %d, want %d", got, tc.loads)
			}
			// The kept snapshot still takes the next write.
			if err := wm.PutEntity(ctx, Entity{ID: "ent-f7", Kind: EntityOther, Label: "f7", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			snap, err := wm.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := snap.Entities["ent-f7"]; !ok {
				t.Fatal("the next write is missing from the snapshot")
			}
		})
	}
}

// Failure list for SharedSnapshot:
//  1. A later write changes a snapshot a reader already holds.
//  2. A read after the write is served the old snapshot.
//  3. Readers with no write between them each pay for a copy.
//  4. A clone caller's mutation reaches the shared snapshot.
func TestSharedSnapshotIsImmutableAndReplacedByWrites(t *testing.T) {
	ctx := context.Background()
	wm, counted, _ := newCacheTestStore(t)
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	put := func(id string) {
		t.Helper()
		if err := wm.PutEntity(ctx, Entity{ID: id, Kind: EntityOther, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	shared := func() *Snapshot {
		t.Helper()
		snap, err := wm.SharedSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	put("entity:one")
	held := shared()
	if again := shared(); again != held {
		t.Fatal("two reads with no write between them copied the snapshot")
	}
	clone, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	delete(clone.Entities, "entity:one")

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snap, err := wm.SharedSnapshot(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				n := len(snap.Entities)
				for range snap.Entities {
					n--
				}
				if n != 0 {
					t.Errorf("a held snapshot changed size by %d while read", n)
					return
				}
			}
		}()
	}
	for i := range 40 {
		put(fmt.Sprintf("entity:more%02d", i))
	}
	close(stop)
	wg.Wait()

	if len(held.Entities) != 1 || held.Entities["entity:one"].ID == "" {
		t.Fatalf("held snapshot changed: %d entities", len(held.Entities))
	}
	if now := shared(); len(now.Entities) != 41 {
		t.Fatalf("read after writes sees %d entities, want 41", len(now.Entities))
	}
	if n := counted.loads.Load(); n != 1 {
		t.Fatalf("loads = %d, want 1: writes must apply without a reload", n)
	}
}

// Failures: a peek starts or joins a load, waits on a writer, leaks holds,
// or exposes an invalidated scope.
func TestTryAcquireSharedSnapshot(t *testing.T) {
	s, db, cache := newCacheTestStore(t)
	miss := func() {
		t.Helper()
		if snap, release, ok := s.TryAcquireSharedSnapshot(); ok || snap != nil || release != nil {
			t.Fatal("expected an empty miss")
		}
	}
	miss()
	if db.loads.Load() != 0 || len(cache.entries) != 0 {
		t.Fatal("cold peek started a load")
	}
	db.entered = make(chan struct{}, 1)
	db.release = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.Snapshot(t.Context())
		done <- err
	}()
	<-db.entered
	miss()
	close(db.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		miss()
	}()
	snap, release, ok := s.TryAcquireSharedSnapshot()
	e := cache.entries[s.scope]
	if !ok || release == nil || snap == nil || snap != e.snap || e.structRef.holders != 1 {
		t.Fatal("missing warm snapshot hold")
	}
	release()
	release()
	if e.structRef.holders != 0 || db.loads.Load() != 1 {
		t.Fatal("leaked hold or reloaded")
	}
	for _, ref := range e.mapRefs {
		if ref.holders != 0 {
			t.Fatal("leaked map hold")
		}
	}
	cache.Invalidate(s.scope)
	miss()
}

func TestSpeakerDependabilityNilSnapshot(t *testing.T) {
	if _, ok := PublicAttribution(nil, "missing", time.Now()); ok || len(PublicSpeakerClaims(nil, "", time.Now())) != 0 {
		t.Fatal("nil snapshot yielded public claims")
	}
}

func TestAcquireSharedOutlivesCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := NewSnapshotCache()
		scope := Scope{OwnerID: "o", ComputerID: "c"}
		want := &Snapshot{}
		var calls atomic.Int32
		load := func(ctx context.Context) (*Snapshot, error) {
			calls.Add(1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(2 * time.Minute):
				return want, nil
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		start := time.Now()
		_, release, err := cache.AcquireShared(ctx, scope, load)
		release()
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 15*time.Second {
			t.Fatalf("caller waited %v: %v", time.Since(start), err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		got, release, err := cache.AcquireShared(t.Context(), scope, load)
		defer release()
		if err != nil || got != want || calls.Load() != 1 {
			t.Fatalf("warm acquisition: same=%v calls=%d err=%v", got == want, calls.Load(), err)
		}
	})
}

func BenchmarkAcquireSharedWarm(b *testing.B) {
	cache := NewSnapshotCache()
	scope := Scope{OwnerID: "o", ComputerID: "c"}
	_, release, err := cache.AcquireShared(b.Context(), scope, func(context.Context) (*Snapshot, error) { return &Snapshot{}, nil })
	if err != nil {
		b.Fatal(err)
	}
	release()
	for b.Loop() {
		got, release, err := cache.AcquireShared(b.Context(), scope, nil)
		if err != nil || got == nil {
			b.Fatal("cache miss")
		}
		release()
	}
}
