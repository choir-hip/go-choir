package tapestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Failure list for tapestore cold tiering & read-through cache:
//   F1: Missing .seg with valid .tiered.json is accepted; missing or invalid .tiered.json returns ErrCorrupt.
//   F2: Tiered Read returns ErrColdStoreUnavailable without ColdFetcher; fetches once on miss (ColdHits) and hits cache on repeat (ColdCacheHits).
//   F3: Concurrent reads of the same tiered segment deduplicate via singleflight (ColdFetcher called once).
//   F4: Bounded cache LRU eviction removes oldest-mtime segments when total exceeds maxCacheBytes; cache hits refresh LRU order.
//   F5: SHA-256 mismatch on fetched segment fails closed, removes bad cached file, and increments ColdFetchErrors.
//   F6: OpenView, OpenIndexedView, SegmentView.Read, and Scan work transparently over tiered segments (including live tiering under an open view).
//   F7: Appender starts a fresh segment cleanly after earlier sealed segments are tiered locally.
//   F8: TierSealedSegments skips unsealed & young segments, supports DryRun, refuses eviction on Put/Head mismatch, preserves .idx, and removes .seg only after verified upload+HEAD+sidecar.

type memColdStore struct {
	prefix       string
	mu           sync.Mutex
	objects      map[string][]byte
	fetchCalls   atomic.Int32
	putCalls     atomic.Int32
	headCalls    atomic.Int32
	failPut      bool
	headBadSize  bool
	headBadSHA   bool
	headNotFound bool
	corruptFetch bool
	fetchDelay   time.Duration
}

func newMemColdStore(prefix string) *memColdStore {
	return &memColdStore{
		prefix:  prefix,
		objects: map[string][]byte{},
	}
}

func (m *memColdStore) Prefix() string { return m.prefix }

func (m *memColdStore) PutFile(_ context.Context, key, localPath, sha256Hex string, size int64) error {
	m.putCalls.Add(1)
	if m.failPut {
		return errors.New("injected put failure")
	}
	raw, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if int64(len(raw)) != size || hex.EncodeToString(sum[:]) != sha256Hex {
		return errors.New("local mismatch in mock put")
	}
	m.mu.Lock()
	m.objects[key] = raw
	m.mu.Unlock()
	return nil
}

func (m *memColdStore) HeadObject(_ context.Context, key string) (ColdObjectMeta, error) {
	m.headCalls.Add(1)
	if m.headNotFound {
		return ColdObjectMeta{Exists: false}, nil
	}
	m.mu.Lock()
	raw, ok := m.objects[key]
	m.mu.Unlock()
	if !ok {
		return ColdObjectMeta{Exists: false}, nil
	}
	sum := sha256.Sum256(raw)
	sz := int64(len(raw))
	shaHex := hex.EncodeToString(sum[:])
	if m.headBadSize {
		sz++
	}
	if m.headBadSHA {
		shaHex = stringsRepeatHex('0', 64)
	}
	return ColdObjectMeta{
		Exists: true,
		Size:   sz,
		SHA256: shaHex,
		ETag:   shaHex[:32],
	}, nil
}

func (m *memColdStore) Fetch(_ context.Context, key, dstPath, expectedSHA256 string) (int64, error) {
	m.fetchCalls.Add(1)
	if m.fetchDelay > 0 {
		time.Sleep(m.fetchDelay)
	}
	m.mu.Lock()
	raw, ok := m.objects[key]
	m.mu.Unlock()
	if !ok {
		return 0, fmt.Errorf("mock s3 not found: %s", key)
	}
	data := append([]byte(nil), raw...)
	if m.corruptFetch && len(data) > 0 {
		data[0] ^= 0xff
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return 0, err
	}
	if err := os.WriteFile(dstPath, data, 0o640); err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

func stringsRepeatHex(ch byte, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = ch
	}
	return string(b)
}

func makeSealedSegment(t *testing.T, root, computerID string, sealBytes int64, items []Item) []string {
	t.Helper()
	app := newAppender(root, sealBytes, 1000)
	if err := app.Append(computerID, items...); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := app.Seal(computerID); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	digests := make([]string, len(items))
	for i, it := range items {
		sum := sha256.Sum256(it.Body)
		digests[i] = hex.EncodeToString(sum[:])
	}
	return digests
}

func ageFile(t *testing.T, path string, age time.Duration) {
	t.Helper()
	ts := time.Now().Add(-age)
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatalf("Chtimes %s: %v", path, err)
	}
}

func TestCorruptMissingAndInvalidSidecarStillRejected(t *testing.T) {
	root := t.TempDir()
	cid := "computer-sidecar"
	body := []byte("event-payload-for-sidecar-test")
	digests := makeSealedSegment(t, root, cid, 1<<20, []Item{{NS: NSEvent, Body: body}})

	segFile := segPath(root, cid, 1)
	if err := os.Remove(segFile); err != nil {
		t.Fatal(err)
	}

	r := NewReader(root)
	// No sidecar -> ErrCorrupt.
	if _, _, err := r.Read(cid, NSEvent, digests[0]); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("expected ErrCorrupt when .seg and .tiered.json are both absent, got %v", err)
	}

	// Invalid sidecars -> ErrCorrupt.
	sidecar := TieredSidecarPath(segFile)
	badCases := []string{
		`not-json`,
		`{"version":2,"s3_key":"k","sha256":"` + stringsRepeatHex('a', 64) + `","size":100}`,
		`{"version":1,"s3_key":"","sha256":"` + stringsRepeatHex('a', 64) + `","size":100}`,
		`{"version":1,"s3_key":"k","sha256":"bad","size":100}`,
		`{"version":1,"s3_key":"k","sha256":"` + stringsRepeatHex('a', 64) + `","size":0}`,
		`{"version":1,"s3_key":"k","sha256":"` + stringsRepeatHex('a', 64) + `","size":9999999}`,
	}
	for i, bad := range badCases {
		if err := os.WriteFile(sidecar, []byte(bad), 0o640); err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.Read(cid, NSEvent, digests[0]); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("case %d (%s): expected ErrCorrupt, got %v", i, bad, err)
		}
	}
}

func TestTierSealedSegmentsSafetyAndReadThrough(t *testing.T) {
	root := t.TempDir()
	cid := "computer-tier-1"
	ctx := context.Background()

	// Segment 1: sealed & old (15 days) -> eligible.
	item1 := []byte("sealed-old-segment-record-one")
	d1 := makeSealedSegment(t, root, cid, 1<<20, []Item{{NS: NSEvent, Body: item1}})
	ageFile(t, segPath(root, cid, 1), 15*24*time.Hour)

	// Segment 2: sealed & young (2 days) -> skipped_young.
	app := newAppender(root, 1<<20, 1000)
	item2 := []byte("sealed-young-segment-record-two")
	if err := app.Append(cid, Item{NS: NSPayload, Body: item2}); err != nil {
		t.Fatal(err)
	}
	if err := app.Seal(cid); err != nil {
		t.Fatal(err)
	}
	sum2 := sha256.Sum256(item2)
	d2 := hex.EncodeToString(sum2[:])
	ageFile(t, segPath(root, cid, 2), 2*24*time.Hour)

	// Segment 3: open/unsealed & old (20 days) -> skipped_unsealed.
	item3 := []byte("open-unsealed-segment-record-three")
	if err := app.Append(cid, Item{NS: NSReceipt, Body: item3}); err != nil {
		t.Fatal(err)
	}
	ageFile(t, segPath(root, cid, 3), 20*24*time.Hour)

	store := newMemColdStore("choir-cold")

	// DryRun reports only seg-1 without mutating anything.
	dryRep, err := TierSealedSegments(ctx, root, store, TierOptions{DryRun: true})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if dryRep.WouldTier != 1 || dryRep.SkippedYoung != 1 || dryRep.SkippedUnsealed != 1 || dryRep.Tiered != 0 {
		t.Fatalf("unexpected DryRun report: %+v", dryRep)
	}
	if store.putCalls.Load() != 0 {
		t.Fatalf("DryRun called PutFile %d times", store.putCalls.Load())
	}
	if _, err := os.Stat(segPath(root, cid, 1)); err != nil {
		t.Fatalf("DryRun removed seg-1: %v", err)
	}

	// Refuse eviction when PutFile fails.
	store.failPut = true
	if rep, err := TierSealedSegments(ctx, root, store, TierOptions{}); err == nil || rep.Tiered != 0 || rep.Errors != 1 {
		t.Fatalf("expected Put failure error and 0 tiered, got rep=%+v err=%v", rep, err)
	}
	store.failPut = false
	if _, err := os.Stat(segPath(root, cid, 1)); err != nil {
		t.Fatal("seg-1 removed despite Put failure")
	}

	// Refuse eviction when HEAD reports mismatch or 404.
	store.headBadSHA = true
	if rep, err := TierSealedSegments(ctx, root, store, TierOptions{}); err == nil || rep.Tiered != 0 || rep.Errors != 1 {
		t.Fatalf("expected HEAD sha mismatch error and 0 tiered, got rep=%+v err=%v", rep, err)
	}
	if _, err := os.Stat(TieredSidecarPath(segPath(root, cid, 1))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("sidecar written despite HEAD mismatch")
	}
	store.headBadSHA = false

	store.headBadSize = true
	if rep, err := TierSealedSegments(ctx, root, store, TierOptions{}); err == nil || rep.Tiered != 0 {
		t.Fatalf("expected HEAD size mismatch error, got rep=%+v err=%v", rep, err)
	}
	store.headBadSize = false

	store.headNotFound = true
	if rep, err := TierSealedSegments(ctx, root, store, TierOptions{}); err == nil || rep.Tiered != 0 {
		t.Fatalf("expected HEAD 404 error, got rep=%+v err=%v", rep, err)
	}
	store.headNotFound = false

	// Now succeed!
	rep, err := TierSealedSegments(ctx, root, store, TierOptions{})
	if err != nil {
		t.Fatalf("TierSealedSegments: %v", err)
	}
	if rep.Tiered != 1 || rep.SkippedYoung != 1 || rep.SkippedUnsealed != 1 || rep.Errors != 0 {
		t.Fatalf("unexpected tier report: %+v", rep)
	}
	// seg-1 removed, idx-1 preserved, sidecar present; seg-2 and seg-3 intact.
	if _, err := os.Stat(segPath(root, cid, 1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected seg-1 removed, err=%v", err)
	}
	if _, err := os.Stat(idxPath(root, cid, 1)); err != nil {
		t.Fatalf("expected idx-1 preserved, err=%v", err)
	}
	if _, err := os.Stat(TieredSidecarPath(segPath(root, cid, 1))); err != nil {
		t.Fatalf("expected sidecar present, err=%v", err)
	}
	if _, err := os.Stat(segPath(root, cid, 2)); err != nil {
		t.Fatalf("expected young seg-2 untouched: %v", err)
	}
	if _, err := os.Stat(segPath(root, cid, 3)); err != nil {
		t.Fatalf("expected open seg-3 untouched: %v", err)
	}

	// Reader without ColdFetcher fails clearly with ErrColdStoreUnavailable.
	rNoCold := NewReader(root)
	if _, _, err := rNoCold.Read(cid, NSEvent, d1[0]); !errors.Is(err, ErrColdStoreUnavailable) {
		t.Fatalf("expected ErrColdStoreUnavailable, got %v", err)
	}
	if got := rNoCold.Stats().ColdFetchErrors; got != 1 {
		t.Fatalf("expected ColdFetchErrors=1, got %d", got)
	}
	// Reading seg-2 (local) still works without ColdFetcher!
	if got, src, err := rNoCold.Read(cid, NSPayload, d2); err != nil || src != SourceSegment || !bytes.Equal(got, item2) {
		t.Fatalf("local seg-2 read failed: src=%v err=%v", src, err)
	}

	// Reader with ColdFetcher fetches on miss, then hits local bounded cache.
	r := NewReader(root)
	cacheDir := filepath.Join(root, "cold-cache", SegDirName)
	r.SetColdFetcher(store, cacheDir, 1<<30)

	got1, src, err := r.Read(cid, NSEvent, d1[0])
	if err != nil || src != SourceSegment || !bytes.Equal(got1, item1) {
		t.Fatalf("cold read 1 failed: src=%v err=%v", src, err)
	}
	if st := r.Stats(); st.ColdHits != 1 || st.ColdCacheHits != 0 || st.ColdFetchErrors != 0 {
		t.Fatalf("unexpected stats after cold miss: %+v", st)
	}
	if store.fetchCalls.Load() != 1 {
		t.Fatalf("expected 1 fetch call, got %d", store.fetchCalls.Load())
	}

	// Second read hits cache.
	got1b, src, err := r.Read(cid, NSEvent, d1[0])
	if err != nil || src != SourceSegment || !bytes.Equal(got1b, item1) {
		t.Fatalf("cold read 2 failed: src=%v err=%v", src, err)
	}
	if st := r.Stats(); st.ColdHits != 1 || st.ColdCacheHits != 1 {
		t.Fatalf("unexpected stats after cache hit: %+v", st)
	}
	if store.fetchCalls.Load() != 1 {
		t.Fatalf("expected still 1 fetch call after cache hit, got %d", store.fetchCalls.Load())
	}

	// View, IndexedView, SegmentView.Read, and Scan all work over tiered segments!
	v, err := r.OpenView(cid)
	if err != nil {
		t.Fatalf("OpenView: %v", err)
	}
	if got, src, err := v.ReadObject(NSEvent, d1[0]); err != nil || src != SourceSegment || !bytes.Equal(got, item1) {
		t.Fatalf("SegmentView.ReadObject on tiered seg failed: src=%v err=%v", src, err)
	}
	locs, err := v.SegmentLocs(0)
	if err != nil || len(locs) != 1 {
		t.Fatalf("SegmentLocs failed: len=%d err=%v", len(locs), err)
	}
	if got, err := v.Read(locs[0]); err != nil || !bytes.Equal(got, item1) {
		t.Fatalf("SegmentView.Read(loc) on tiered seg failed: err=%v", err)
	}
	iv, err := r.OpenIndexedView(cid, NSEvent)
	if err != nil {
		t.Fatalf("OpenIndexedView: %v", err)
	}
	if got, _, err := iv.ReadObject(NSEvent, d1[0]); err != nil || !bytes.Equal(got, item1) {
		t.Fatalf("OpenIndexedView.ReadObject failed: err=%v", err)
	}
	var scanned int
	if err := r.Scan(cid, func(rec Record) error {
		scanned++
		return nil
	}); err != nil || scanned != 3 {
		t.Fatalf("Scan over tiered + young + open segments failed: scanned=%d err=%v", scanned, err)
	}
}

func TestSingleflightDeduplicationAndMismatchFailClosed(t *testing.T) {
	root := t.TempDir()
	cid := "computer-sf"
	body := bytes.Repeat([]byte("concurrent-tiered-payload-"), 128)
	digests := makeSealedSegment(t, root, cid, 1<<20, []Item{{NS: NSEvent, Body: body}})
	ageFile(t, segPath(root, cid, 1), 15*24*time.Hour)

	store := newMemColdStore("choir-cold")
	if _, err := TierSealedSegments(context.Background(), root, store, TierOptions{}); err != nil {
		t.Fatal(err)
	}

	// Corrupt fetch fails closed, removes cache file, increments ColdFetchErrors.
	store.corruptFetch = true
	rBad := NewReader(root)
	cacheBad := filepath.Join(t.TempDir(), "cache")
	rBad.SetColdFetcher(store, cacheBad, 1<<30)
	if _, _, err := rBad.Read(cid, NSEvent, digests[0]); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on corrupt cold fetch, got %v", err)
	}
	if st := rBad.Stats(); st.ColdFetchErrors != 1 || st.ColdHits != 0 {
		t.Fatalf("unexpected stats on corrupt cold fetch: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(cacheBad, cid, SegmentFileName(1))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("corrupt cached segment was not removed")
	}
	store.corruptFetch = false
	store.fetchCalls.Store(0)

	// Concurrent reads deduplicate via singleflight.
	store.fetchDelay = 30 * time.Millisecond
	r := NewReader(root)
	r.SetColdFetcher(store, filepath.Join(t.TempDir(), "cache-sf"), 1<<30)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, src, err := r.Read(cid, NSEvent, digests[0])
			if err != nil {
				errs <- err
				return
			}
			if src != SourceSegment || !bytes.Equal(got, body) {
				errs <- fmt.Errorf("unexpected result src=%v len=%d", src, len(got))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent read error: %v", err)
	}
	if got := store.fetchCalls.Load(); got != 1 {
		t.Fatalf("expected singleflight to deduplicate to 1 Fetch call, got %d", got)
	}
}

func TestColdCacheLRUEviction(t *testing.T) {
	root := t.TempDir()
	cid := "computer-lru"
	app := newAppender(root, 1<<20, 1000)

	var digests []string
	var segSizes []int64
	for i := 1; i <= 3; i++ {
		body := bytes.Repeat([]byte{byte('a' + i)}, 4096)
		if err := app.Append(cid, Item{NS: NSPayload, Body: body}); err != nil {
			t.Fatal(err)
		}
		if err := app.Seal(cid); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		digests = append(digests, hex.EncodeToString(sum[:]))
		info, err := os.Stat(segPath(root, cid, uint64(i)))
		if err != nil {
			t.Fatal(err)
		}
		segSizes = append(segSizes, info.Size())
		ageFile(t, segPath(root, cid, uint64(i)), 20*24*time.Hour)
	}

	store := newMemColdStore("choir-cold")
	if _, err := TierSealedSegments(context.Background(), root, store, TierOptions{}); err != nil {
		t.Fatal(err)
	}

	// Set maxCacheBytes so at most 2 segments fit (2.5 * segSize).
	maxBytes := segSizes[0]*2 + segSizes[0]/2
	cacheDir := filepath.Join(t.TempDir(), "lru-cache")
	r := NewReader(root)
	r.SetColdFetcher(store, cacheDir, maxBytes)

	// Read seg-1 then seg-2 -> both cached (total <= maxBytes).
	if _, _, err := r.Read(cid, NSPayload, digests[0]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	if _, _, err := r.Read(cid, NSPayload, digests[1]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	// Touch seg-1 via cache hit so seg-2 becomes the oldest (LRU).
	if _, _, err := r.Read(cid, NSPayload, digests[0]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)

	// Read seg-3 -> exceeds maxBytes -> seg-2 must be evicted while seg-1 and seg-3 stay!
	if _, _, err := r.Read(cid, NSPayload, digests[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, cid, SegmentFileName(1))); err != nil {
		t.Fatalf("expected seg-1 retained as MRU, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, cid, SegmentFileName(2))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected seg-2 evicted as LRU, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, cid, SegmentFileName(3))); err != nil {
		t.Fatalf("expected seg-3 retained, got err=%v", err)
	}
	if st := r.Stats(); st.ColdHits != 3 || st.ColdCacheHits != 1 {
		t.Fatalf("unexpected LRU stats: %+v", st)
	}

	// Reading seg-2 again re-fetches it from S3.
	if _, _, err := r.Read(cid, NSPayload, digests[1]); err != nil {
		t.Fatal(err)
	}
	if st := r.Stats(); st.ColdHits != 4 {
		t.Fatalf("expected ColdHits=4 after re-fetch, got %+v", st)
	}
}

func TestAppenderAndLiveTieringUnderOpenView(t *testing.T) {
	root := t.TempDir()
	cid := "computer-live"
	item1 := []byte("first-sealed-segment-before-tier")
	d1 := makeSealedSegment(t, root, cid, 1<<20, []Item{{NS: NSEvent, Body: item1}})
	ageFile(t, segPath(root, cid, 1), 15*24*time.Hour)

	store := newMemColdStore("choir-cold")
	r := NewReader(root)
	r.SetColdFetcher(store, filepath.Join(t.TempDir(), "cache"), 1<<30)

	// Open view BEFORE seg-1 is tiered!
	v, err := r.OpenView(cid)
	if err != nil {
		t.Fatal(err)
	}

	// Tier seg-1 while view is open and while Appender later writes seg-2.
	if _, err := TierSealedSegments(context.Background(), root, store, TierOptions{}); err != nil {
		t.Fatal(err)
	}

	// Existing open view transparently resolves evicted seg-1 via tiered sidecar + cold cache!
	if got, src, err := v.ReadObject(NSEvent, d1[0]); err != nil || src != SourceSegment || !bytes.Equal(got, item1) {
		t.Fatalf("open view read after live tiering failed: src=%v err=%v", src, err)
	}

	// Appender starts seg-2 cleanly even though seg-1 is tiered and absent locally!
	app := NewAppender(root)
	item2 := []byte("new-append-after-seg1-tiered")
	if err := app.Append(cid, Item{NS: NSEvent, Body: item2}); err != nil {
		t.Fatalf("Appender failed after seg-1 tiered: %v", err)
	}
	sum2 := sha256.Sum256(item2)
	d2 := hex.EncodeToString(sum2[:])
	if got, src, err := r.Read(cid, NSEvent, d2); err != nil || src != SourceSegment || !bytes.Equal(got, item2) {
		t.Fatalf("read new record failed: src=%v err=%v", src, err)
	}
}

func TestRehydrateTieredSegmentsRoundTrip(t *testing.T) {
	root := t.TempDir()
	cid := "computer-rehydrate"
	body := []byte("rehydrate-roundtrip-event-body")
	digests := makeSealedSegment(t, root, cid, 1<<20, []Item{{NS: NSEvent, Body: body}})
	sp := segPath(root, cid, 1)
	origBytes, err := os.ReadFile(sp)
	if err != nil {
		t.Fatal(err)
	}
	ageFile(t, sp, 15*24*time.Hour)

	store := newMemColdStore("choir-cold")
	rep, err := TierSealedSegments(context.Background(), root, store, TierOptions{})
	if err != nil || rep.Tiered != 1 {
		t.Fatalf("TierSealedSegments failed: rep=%+v err=%v", rep, err)
	}
	if _, err := os.Stat(sp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected .seg deleted after tier, err=%v", err)
	}

	// Plain reader without ColdFetcher fails closed while tiered.
	plain := NewReader(root)
	if _, _, err := plain.Read(cid, NSEvent, digests[0]); !errors.Is(err, ErrColdStoreUnavailable) {
		t.Fatalf("expected ErrColdStoreUnavailable before rehydrate, got %v", err)
	}

	// Dry-run rehydrate reports 1 without modifying disk.
	dry, err := RehydrateTieredSegments(context.Background(), root, nil, RehydrateOptions{DryRun: true})
	if err != nil || dry.WouldRehydrate != 1 || dry.Rehydrated != 0 {
		t.Fatalf("dry-run rehydrate failed: rep=%+v err=%v", dry, err)
	}
	if _, err := os.Stat(sp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run created .seg: err=%v", err)
	}

	// Active rehydrate restores exact bytes and removes .tiered.json.
	rrep, err := RehydrateTieredSegments(context.Background(), root, store, RehydrateOptions{})
	if err != nil || rrep.Rehydrated != 1 || rrep.Errors != 0 {
		t.Fatalf("RehydrateTieredSegments failed: rep=%+v err=%v", rrep, err)
	}
	gotBytes, err := os.ReadFile(sp)
	if err != nil || !bytes.Equal(gotBytes, origBytes) {
		t.Fatalf("rehydrated bytes mismatch: err=%v len=%d/%d", err, len(gotBytes), len(origBytes))
	}
	if _, err := os.Stat(TieredSidecarPath(sp)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected sidecar removed after rehydrate, err=%v", err)
	}

	// Plain reader (no ColdFetcher) now reads cleanly again.
	plainAfter := NewReader(root)
	got, src, err := plainAfter.Read(cid, NSEvent, digests[0])
	if err != nil || src != SourceSegment || !bytes.Equal(got, body) {
		t.Fatalf("plain reader after rehydrate failed: src=%v err=%v", src, err)
	}
}
