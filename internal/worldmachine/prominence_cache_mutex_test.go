package worldmachine

// Revision prominence derived-rebuild cache-wide mutex barrier failure list
// (written before the fix):
//
//  1. Ready prominence reads at the cache boundary shared by both
//     storyProminence callers (Store.AcquireSharedSnapshot ->
//     SnapshotCache.AcquireShared -> StoryProminenceScore) block in
//     SnapshotCache.get on the cache-wide SnapshotCache.mu while a derived
//     rebuild holds that mutex, even though this scope already has a ready
//     snapshot with a score. The ready read must return that exact score
//     promptly without starting another full-scope load.
//  2. Ready control with the cache-wide mutex free must return score 0.8
//     promptly with no new load.
//  3. Cold omission is not accepted: a cold scope must wait for its shared
//     load and return the score, never return an absent/nil score early.
//
// The barrier uses the real SnapshotCache.mu in this package and performs real
// lazy derived-cache rebuilds under it before holding the barrier. It cannot
// drive the two textureowner revision GET handlers while holding that
// unexported mutex without a production seam or unsafe tricks, so the test
// pins the shared cache boundary both callers converge on. Every wait is
// bounded and cleans up the barrier and goroutines with diagnostics.

import (
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

const derivedRebuildCacheMutexTimeout = 5 * time.Second

type prominenceCacheBoundaryResult struct {
	summary StoryProminenceSummary
	err     error
}

func seedProminenceCacheMutexStore(t *testing.T) (*Store, *countingSnapshotStore, *SnapshotCache, string, time.Time, *Snapshot) {
	t.Helper()
	ctx := context.Background()
	wm, counted, cache := newCacheTestStore(t)
	at := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	docID := "doc-prominence-cache-mutex"
	if _, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
		StoryDocID:      docID,
		RevisionKey:     "rev-prominence-cache-mutex",
		AuthorEntityID:  "entity:probe-author",
		TopicalEntities: []string{"entity:probe-topic"},
		Items:           []ProminenceForecastItem{{HorizonHours: 24, Probability: 0.8}},
		CreatedAt:       at,
		ValueProvenance: ProminenceValueDeclared,
	}); err != nil {
		t.Fatalf("RecordStoryProminenceForecasts: %v", err)
	}
	ready, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatalf("warm AcquireSharedSnapshot: %v", err)
	}
	release()
	if ready == nil || ready.derivedFor() == nil {
		t.Fatal("warm snapshot has no cached derived cache")
	}
	now := at.Add(time.Hour)
	got := StoryProminenceScore(ready, docID, now)
	if !got.HasProminence || math.Abs(got.Score-0.8) > 1e-9 {
		t.Fatalf("precondition prominence = %+v, want 0.8", got)
	}
	if loads := counted.loads.Load(); loads != 1 {
		t.Fatalf("precondition snapshot loads = %d, want 1", loads)
	}
	return wm, counted, cache, docID, now, ready
}

func readProminenceAtStoreCacheBoundary(ctx context.Context, wm *Store, docID string, now time.Time) prominenceCacheBoundaryResult {
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return prominenceCacheBoundaryResult{err: err}
	}
	defer release()
	return prominenceCacheBoundaryResult{summary: StoryProminenceScore(snap, docID, now)}
}

func assertProminenceCacheBoundaryScore(t *testing.T, res prominenceCacheBoundaryResult, want float64) {
	t.Helper()
	if res.err != nil {
		t.Fatalf("prominence cache boundary error: %v", res.err)
	}
	if !res.summary.HasProminence {
		t.Fatalf("prominence cache boundary returned no prominence, want %v", want)
	}
	if math.Abs(res.summary.Score-want) > 1e-9 {
		t.Fatalf("prominence cache boundary score = %v, want %v", res.summary.Score, want)
	}
}

type derivedRebuildCacheMutexBarrier struct {
	entered   chan struct{}
	releaseCh chan struct{}
	done      chan struct{}
	once      sync.Once
}

func startDerivedRebuildCacheMutexBarrier(t *testing.T, cache *SnapshotCache, snap *Snapshot) *derivedRebuildCacheMutexBarrier {
	t.Helper()
	derived := snap.derivedFor()
	if derived == nil {
		t.Fatal("barrier requires a snapshot with a cached derived object")
	}
	b := &derivedRebuildCacheMutexBarrier{
		entered:   make(chan struct{}),
		releaseCh: make(chan struct{}),
		done:      make(chan struct{}),
	}
	go func() {
		defer close(b.done)
		cache.mu.Lock()
		defer cache.mu.Unlock()
		// Rebuild the lazy derived sub-caches while holding the real
		// cache-wide mutex, modeling the lock-held state that ApplyObjects
		// and view callback work produce.
		_ = derived.getScores(snap)
		_ = derived.getSources(snap)
		_ = derived.getGround(snap)
		_ = derived.getBeatLifecycle(snap)
		close(b.entered)
		select {
		case <-b.releaseCh:
		}
	}()
	t.Cleanup(func() {
		if err := b.release(); err != nil {
			t.Errorf("derived-rebuild cache mutex barrier cleanup: %v", err)
		}
	})
	select {
	case <-b.entered:
	case <-b.done:
		t.Fatal("derived-rebuild cache mutex barrier exited before entering its callback")
	case <-time.After(derivedRebuildCacheMutexTimeout):
		if err := b.release(); err != nil {
			t.Errorf("derived-rebuild cache mutex barrier cleanup after entry timeout: %v", err)
		}
		t.Fatalf("derived-rebuild cache mutex barrier never entered within %s", derivedRebuildCacheMutexTimeout)
	}
	return b
}

func (b *derivedRebuildCacheMutexBarrier) release() error {
	b.once.Do(func() { close(b.releaseCh) })
	timer := time.NewTimer(derivedRebuildCacheMutexTimeout)
	defer timer.Stop()
	select {
	case <-b.done:
		return nil
	case <-timer.C:
		return fmt.Errorf("derived-rebuild cache mutex barrier did not finish within %s after release", derivedRebuildCacheMutexTimeout)
	}
}

func callProminenceStoreBoundaryWithin(t *testing.T, limit time.Duration, wm *Store, docID string, now time.Time) prominenceCacheBoundaryResult {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resultCh := make(chan prominenceCacheBoundaryResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resultCh <- readProminenceAtStoreCacheBoundary(ctx, wm, docID, now)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("prominence cache-boundary control goroutine did not finish within 10s after cancel")
		}
	})
	select {
	case res := <-resultCh:
		cancel()
		return res
	case <-time.After(limit):
		cancel()
		t.Fatalf("ready prominence cache-boundary control did not return within %s", limit)
		return prominenceCacheBoundaryResult{}
	}
}

func TestProminenceReadyReadDoesNotWaitOnDerivedRebuildCacheMutex(t *testing.T) {
	t.Run("blocked-cache-wide-mutex", func(t *testing.T) {
		wm, counted, cache, docID, now, ready := seedProminenceCacheMutexStore(t)
		loadsBefore := counted.loads.Load()
		barrier := startDerivedRebuildCacheMutexBarrier(t, cache, ready)
		resultCh := make(chan prominenceCacheBoundaryResult, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			resultCh <- readProminenceAtStoreCacheBoundary(context.Background(), wm, docID, now)
		}()
		t.Cleanup(func() {
			if err := barrier.release(); err != nil {
				t.Errorf("ready prominence cache-boundary cleanup: %v", err)
			}
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Errorf("ready prominence cache-boundary goroutine did not finish within 10s after barrier release")
			}
		})
		select {
		case res := <-resultCh:
			assertProminenceCacheBoundaryScore(t, res, 0.8)
			if loads := counted.loads.Load(); loads != loadsBefore {
				t.Fatalf("ready prominence cache read loaded the scope: loads %d -> %d", loadsBefore, loads)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ready prominence cache-boundary read blocked on cache-wide mutex held during derived rebuild")
		}
	})

	t.Run("ready-control", func(t *testing.T) {
		wm, counted, _, docID, now, _ := seedProminenceCacheMutexStore(t)
		loadsBefore := counted.loads.Load()
		res := callProminenceStoreBoundaryWithin(t, 2*time.Second, wm, docID, now)
		assertProminenceCacheBoundaryScore(t, res, 0.8)
		if loads := counted.loads.Load(); loads != loadsBefore {
			t.Fatalf("ready prominence cache-boundary control loaded the scope: loads %d -> %d", loadsBefore, loads)
		}
	})
}

func TestProminenceColdReadWaitsForLoadNotOmission(t *testing.T) {
	_, _, _, docID, now, baseline := seedProminenceCacheMutexStore(t)
	cache := NewSnapshotCache()
	scope := Scope{OwnerID: "owner-cold-prominence", ComputerID: "comp-cold-prominence"}
	loadEntered := make(chan struct{})
	loadRelease := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseLoad := func() { releaseOnce.Do(func() { close(loadRelease) }) }
	t.Cleanup(releaseLoad)
	load := func(context.Context) (*Snapshot, error) {
		enterOnce.Do(func() { close(loadEntered) })
		select {
		case <-loadRelease:
			return baseline.clone(), nil
		case <-time.After(10 * time.Second):
			return nil, fmt.Errorf("cold prominence test load was not released")
		}
	}
	resultCh := make(chan prominenceCacheBoundaryResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		snap, release, err := cache.AcquireShared(context.Background(), scope, load)
		if err != nil {
			resultCh <- prominenceCacheBoundaryResult{err: err}
			return
		}
		defer release()
		resultCh <- prominenceCacheBoundaryResult{summary: StoryProminenceScore(snap, docID, now)}
	}()
	t.Cleanup(func() {
		releaseLoad()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("cold prominence cache-boundary goroutine did not finish within 10s after load release")
		}
	})
	select {
	case <-loadEntered:
	case res := <-resultCh:
		t.Fatalf("cold prominence read returned before its load ran (err=%v has=%v score=%v); cold omission is not accepted", res.err, res.summary.HasProminence, res.summary.Score)
	case <-time.After(2 * time.Second):
		t.Fatal("cold prominence read never entered its shared load")
	}
	releaseLoad()
	select {
	case res := <-resultCh:
		assertProminenceCacheBoundaryScore(t, res, 0.8)
	case <-time.After(2 * time.Second):
		t.Fatal("cold prominence read did not return within 2s after its load was released")
	}
}
