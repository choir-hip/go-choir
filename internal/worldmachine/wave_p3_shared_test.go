package worldmachine

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (written before the refcounted shared snapshot):
//  1. A write after every holder released still copies maps.
//  2. A write while a snapshot is held changes it, or a map two versions share
//     is changed while the older version is still held.
//  3. release called twice, or an old version's release, lowers the newer
//     version's holder count and lets a write mutate a held snapshot.
//  4. A legacy SharedSnapshot holder, which never releases, sees a change.
//  5. Concurrent readers and writers race.
//  6. A batch writer copies whole maps of a scope nobody else is reading.

func waveP3Cache(t *testing.T) (*SnapshotCache, Scope, *Store, func(context.Context) (*Snapshot, error)) {
	t.Helper()
	scope := Scope{OwnerID: "o", ComputerID: "c"}
	load := func(context.Context) (*Snapshot, error) { return perfSnapshot(60, 12, 5), nil }
	return NewSnapshotCache(), scope, NewStore(nil, scope), load
}

func waveP3Apply(t *testing.T, c *SnapshotCache, scope Scope, wm *Store, kind, tag string) {
	t.Helper()
	c.ApplyObjects(scope, []objectgraph.Object{kindObjects(t, wm, tag)[kind]})
}

func TestWaveP3ReleasedSnapshotIsUpdatedInPlace(t *testing.T) {
	ctx := context.Background()
	c, scope, wm, load := waveP3Cache(t)
	snap, release, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	was := snapshotMapPointers(snap)
	release()
	release()
	for i, kind := range []string{"entity", "source", "event", "backing", "citation", "supersession", "settlement"} {
		waveP3Apply(t, c, scope, wm, kind, fmt.Sprint(i))
	}
	next, rel, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	if next != snap {
		t.Fatal("a write after release replaced the snapshot struct")
	}
	for name, p := range snapshotMapPointers(next) {
		if p != was[name] {
			t.Fatalf("a write after release copied map %s", name)
		}
	}
	if len(next.Events) != len(snap.Events) {
		t.Fatal("write missing")
	}
}

func TestWaveP3HeldVersionsStayUnchangedAcrossLaterVersions(t *testing.T) {
	ctx := context.Background()
	c, scope, wm, load := waveP3Cache(t)
	held1, release1, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	fp1 := snapshotFingerprint(t, held1)
	waveP3Apply(t, c, scope, wm, "event", "v2")
	held2, release2, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	fp2 := snapshotFingerprint(t, held2)
	if held1 == held2 || fp1 == fp2 {
		t.Fatal("write not visible to a new reader")
	}
	// held2 shares the entity map with held1. Releasing the newer version twice
	// must not unprotect what held1 holds.
	release2()
	release2()
	waveP3Apply(t, c, scope, wm, "entity", "v3")
	if snapshotFingerprint(t, held1) != fp1 {
		t.Fatal("write after releasing the newer version changed the older one")
	}
	// Releasing the older version must not unprotect a still-held newer one.
	held3, release3, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	fp3 := snapshotFingerprint(t, held3)
	release1()
	release1()
	for i, kind := range []string{"entity", "source", "event", "backing", "citation", "supersession", "settlement"} {
		waveP3Apply(t, c, scope, wm, kind, fmt.Sprint("v4", i))
	}
	if snapshotFingerprint(t, held3) != fp3 {
		t.Fatal("releasing the older version let a write change the newer held one")
	}
	release3()
}

func TestWaveP3LegacySharedStaysImmutable(t *testing.T) {
	ctx := context.Background()
	c, scope, wm, load := waveP3Cache(t)
	held, err := c.GetShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	fp := snapshotFingerprint(t, held)
	_, release, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	release()
	for i, kind := range []string{"entity", "source", "event", "backing", "citation", "supersession", "settlement"} {
		waveP3Apply(t, c, scope, wm, kind, fmt.Sprint(i))
	}
	if snapshotFingerprint(t, held) != fp {
		t.Fatal("legacy shared snapshot changed")
	}
}

func TestWaveP3AcquireReleaseRaceWithWriters(t *testing.T) {
	ctx := context.Background()
	c, scope, wm, load := waveP3Cache(t)
	var objs []objectgraph.Object
	for i := range 60 {
		for _, o := range kindObjects(t, wm, fmt.Sprint(i)) {
			objs = append(objs, o)
		}
	}
	var wg sync.WaitGroup
	for r := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 40 {
				snap, release, err := c.AcquireShared(ctx, scope, load)
				if err != nil {
					t.Error(err)
					return
				}
				first := snapshotFingerprint(t, snap)
				if (r+i)%3 == 0 {
					StoryRelatedAndPredictions(snap, "story-a", nil, 5, 5)
				}
				if snapshotFingerprint(t, snap) != first {
					t.Error("a held snapshot changed")
				}
				release()
				release()
			}
		}()
	}
	for w := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < len(objs); i += 3 {
				c.ApplyObjects(scope, []objectgraph.Object{objs[i]})
			}
		}()
	}
	wg.Wait()
}

func TestWaveP3AcquireWithoutCacheAndAfterInvalidate(t *testing.T) {
	ctx := context.Background()
	_, scope, _, load := waveP3Cache(t)
	var nilCache *SnapshotCache
	snap, release, err := nilCache.AcquireShared(ctx, scope, load)
	if err != nil || snap == nil {
		t.Fatal(snap, err)
	}
	release()
	c := NewSnapshotCache()
	_, rel, err := c.AcquireShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	c.Invalidate(scope)
	rel()
	if s, rel2, err := c.AcquireShared(ctx, scope, load); err != nil || s == nil {
		t.Fatal(s, err)
	} else {
		rel2()
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, rel3, err := c.AcquireShared(cancelled, scope, load); err == nil || rel3 == nil {
		t.Fatal("want an error with a callable release")
	} else {
		rel3()
	}
}

// With no other reader, a batch ingest and a batch score write through the
// cached snapshot's own maps.
func TestWaveP3BatchWritersCopyNoMaps(t *testing.T) {
	ctx := context.Background()
	wm := waveP3CachedStore(t, waveP3RoutingSnapshot(400))
	peek := func() map[string]uintptr {
		s, release, err := wm.AcquireSharedSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		return snapshotMapPointers(s)
	}
	was := peek()
	for _, n := range []int{1, 8} {
		if _, err := IngestCapturesBatch(ctx, wm, waveP3Inputs(n, n*10)); err != nil {
			t.Fatal(err)
		}
	}
	score := 0.5
	if _, err := RecordTextureCaptureScoresBatch(ctx, wm, []TextureCaptureScoreInput{
		{ScorerDeskID: "desk:texture:a", CaptureID: "new00000010", RawVerified: true, Score: &score},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordTextureCaptureScore(ctx, wm, TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture:b", CaptureID: "new00000010", RawVerified: true, Score: &score,
	}); err != nil {
		t.Fatal(err)
	}
	for name, p := range peek() {
		if p != was[name] {
			t.Errorf("writers copied map %s", name)
		}
	}
}

// A reader holding a snapshot across a batch write sees none of it.
func TestWaveP3ReaderAcrossBatchWriteIsUnchanged(t *testing.T) {
	ctx := context.Background()
	wm := waveP3CachedStore(t, waveP3RoutingSnapshot(400))
	held, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	fp := snapshotFingerprint(t, held)
	if _, err := IngestCapturesBatch(ctx, wm, waveP3Inputs(8, 0)); err != nil {
		t.Fatal(err)
	}
	if snapshotFingerprint(t, held) != fp {
		t.Fatal("held snapshot changed")
	}
	now, rel2, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel2()
	if len(now.Sources) != len(held.Sources)+8 {
		t.Fatalf("sources %d, held %d", len(now.Sources), len(held.Sources))
	}
}

// The promotion view has a private Entities map over the held scope.
func TestWaveP3PromotionViewDoesNotChangeTheCache(t *testing.T) {
	ctx := context.Background()
	wm := waveP3CachedStore(t, waveP3RoutingSnapshot(50))
	view, release, err := wm.AcquirePromotionSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	shared, rel2, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel2()
	view.Entities["desk:new"] = Entity{ID: "desk:new"}
	if _, ok := shared.Entities["desk:new"]; ok {
		t.Fatal("promotion view writes into the shared entities")
	}
}
