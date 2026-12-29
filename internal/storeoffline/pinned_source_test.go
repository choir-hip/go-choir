package storeoffline

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"io"
	mathrand "math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
)

// Failure list for bounded LRU chunk cache and shrink summary:
//   - F10: cache capacity out of bounds (< 0 or > MaxSealedCacheChunks) accepted;
//   - F11: LRU eviction drops wrong entry, returns wrong chunk bytes, or fails
//     to zero evicted plaintext buffers;
//   - F12: multi-chunk LRU cache does not strictly reduce ciphertext reads vs
//     1-chunk cache on cross-chunk random reads, or verify() trusts cache;
//   - F14: DecodeAndValidateReport accepts sealed-chunk schema or vice versa;
//   - F15: SummarizeShrink conflates physical bytes, reusable freelist pages,
//     intra-page unused bytes, auto_vacuum=0 vs 2, or logical payload.

func TestBoundedChunkCacheReducesAmplificationAndZeroesEvictedBuffers(t *testing.T) {
	const count = 16
	const cut = 64 * 1024 // small cut keeps the unit test fast while exercising 16 distinct chunks
	dir := t.TempDir()
	ids := make([]string, count)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	defer clear(key)

	plain := make([]byte, cut)
	var samples [256][4096]byte
	var offsets [len(samples)]int
	rng := mathrand.New(mathrand.NewPCG(23, 0))
	for j := range offsets {
		offsets[j] = rng.IntN(count * (cut / 4096))
	}
	for i := range ids {
		_, _ = rand.Read(plain)
		for j := range samples {
			off := offsets[j]
			if off/(cut/4096) == i {
				copy(samples[j][:], plain[(off%(cut/4096))*4096:])
			}
		}
		sealed, id, err := filecas.SealChunk(key, "synthetic", plain)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
		putCiphertext(t, dir, id, sealed)
	}
	clear(plain)

	runWorkload := func(cacheCap int) (opens int, ciphertext int64, hits, misses int64, peak int) {
		src := fixtureSource(t, dir, ids)
		v := newChunkView(context.Background(), snapshot.Record{
			ComputerID:    "synthetic",
			PlaintextSize: count * cut,
			Manifest:      filecas.Manifest{Files: []filecas.FileEntry{{Chunks: ids}}},
		}, src, key, cut, cacheCap)
		defer v.discard()
		for j, want := range samples {
			var got [4096]byte
			n, err := v.ReadAt(got[:], int64(offsets[j])*4096)
			if err != nil || n != len(want) || got != want {
				t.Fatalf("cacheCap=%d sample %d: n=%d err=%v", cacheCap, j, n, err)
			}
		}
		return v.opens, src.read, v.hits, v.misses, v.peakCached
	}

	opens1, read1, hits1, misses1, peak1 := runWorkload(1)
	opens8, read8, hits8, misses8, peak8 := runWorkload(8)
	opens16, read16, hits16, misses16, peak16 := runWorkload(16)

	if peak1 != 1 || peak8 > 8 || peak16 > 16 {
		t.Fatalf("unexpected cache peaks: 1=%d 8=%d 16=%d", peak1, peak8, peak16)
	}
	if opens8 >= opens1 || read8 >= read1 {
		t.Fatalf("8-chunk cache did not cut opens/reads vs 1-chunk: opens %d vs %d, read %d vs %d", opens8, opens1, read8, read1)
	}
	if opens16 != count || read16 >= read8 || hits16 <= hits8 || misses16 != count {
		t.Fatalf("16-chunk cache expected %d opens/misses, got opens=%d misses=%d hits=%d read=%d (8-chunk read=%d hits=%d)",
			count, opens16, misses16, hits16, read16, read8, hits8)
	}
	t.Logf("1-chunk: opens=%d hits=%d misses=%d read=%d | 8-chunk: opens=%d hits=%d misses=%d read=%d | 16-chunk: opens=%d hits=%d misses=%d read=%d",
		opens1, hits1, misses1, read1, opens8, hits8, misses8, read8, opens16, hits16, misses16, read16)

	// Verify evicted plaintext buffers are zeroed on eviction and discard.
	src := fixtureSource(t, dir, ids)
	v := newChunkView(context.Background(), snapshot.Record{
		ComputerID:    "synthetic",
		PlaintextSize: count * cut,
		Manifest:      filecas.Manifest{Files: []filecas.FileEntry{{Chunks: ids}}},
	}, src, key, cut, 2)
	b0, err := v.load(0)
	if err != nil {
		t.Fatal(err)
	}
	// Hold a reference to chunk 0's backing slice before evicting it.
	if bytes.Equal(b0, make([]byte, len(b0))) {
		t.Fatal("test premise: chunk 0 unexpectedly all zeroes")
	}
	b1, err := v.load(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.load(2); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b0, make([]byte, len(b0))) {
		t.Fatal("evicted chunk 0 plaintext buffer was not zeroed")
	}
	v.discard()
	if !bytes.Equal(b1, make([]byte, len(b1))) {
		t.Fatal("discarded chunk 1 plaintext buffer was not zeroed")
	}
}

func TestRunSealedChunksRefusesOutOfBoundsCacheAndBadKey(t *testing.T) {
	ctx := context.Background()
	pin := strings.Repeat("a", 64)
	dir := t.TempDir()
	key := make([]byte, 32)
	for _, tc := range []struct {
		name string
		opts SealedChunkOptions
	}{
		{name: "cache-too-large", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", RecordEventID: "ev", ExpectedRecordSHA256: pin, Key: key, CacheChunks: MaxSealedCacheChunks + 1}},
		{name: "cache-negative", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", RecordEventID: "ev", ExpectedRecordSHA256: pin, Key: key, CacheChunks: -1}},
		{name: "sqlite-cache-too-large", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", RecordEventID: "ev", ExpectedRecordSHA256: pin, Key: key, SQLiteCacheKiB: MaxSealedSQLiteCacheKiB + 1}},
		{name: "sqlite-cache-too-small", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", RecordEventID: "ev", ExpectedRecordSHA256: pin, Key: key, SQLiteCacheKiB: 100}},
		{name: "short-key", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", RecordEventID: "ev", ExpectedRecordSHA256: pin, Key: []byte("short")}},
		{name: "bad-pin", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", RecordEventID: "ev", ExpectedRecordSHA256: "not-a-sha", Key: key}},
		{name: "missing-event", opts: SealedChunkOptions{SealedDir: dir, ComputerID: "c", ExpectedRecordSHA256: pin, Key: key}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := RunSealedChunks(ctx, tc.opts)
			if err == nil || res != nil {
				t.Fatalf("case %s accepted: res=%v err=%v", tc.name, res, err)
			}
		})
	}
}

func TestSummarizeShrinkDistinguishesAutoVacuumFreelistAndIntraPageUnused(t *testing.T) {
	ctx := context.Background()
	makeFixture := func(t *testing.T, incremental bool) *Report {
		t.Helper()
		f := buildFixture(t, false)
		if err := os.Chmod(f.path, 0600); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", f.path)
		if err != nil {
			t.Fatal(err)
		}
		if incremental {
			if _, err := db.Exec(`PRAGMA auto_vacuum = INCREMENTAL; VACUUM`); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := db.Exec(`PRAGMA auto_vacuum = NONE; VACUUM`); err != nil {
				t.Fatal(err)
			}
		}
		// Seed enough rows to allocate many pages, then delete half to leave
		// both freelist pages and partially filled B-tree pages (unused_bytes).
		if _, err := db.Exec(`CREATE TABLE shrink_probe (id INTEGER PRIMARY KEY, body BLOB)`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i < 400)
			INSERT INTO shrink_probe(id, body) SELECT i, randomblob(1800) FROM c`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`DELETE FROM shrink_probe WHERE id <= 300`); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(f.path, 0400); err != nil {
			t.Fatal(err)
		}
		rep, err := Run(ctx, Options{Path: f.path, SnapshotID: "shrink-test", Now: func() time.Time { return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC) }})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	noneRep := makeFixture(t, false)
	noneSum, err := SummarizeShrink(noneRep)
	if err != nil {
		t.Fatal(err)
	}
	if noneSum.AutoVacuum != 0 || noneSum.AutoVacuumMode != "none" || noneSum.IncrementalVacuumCapable {
		t.Fatalf("expected auto_vacuum=none, got %+v", noneSum)
	}
	if noneSum.ReusableFreelistBytes == 0 {
		t.Fatalf("test premise: expected reusable freelist pages after delete, got 0")
	}
	if noneSum.ImmediatelyTruncatableBytes != 0 {
		t.Fatalf("auto_vacuum=none must report 0 immediately_truncatable_bytes, got %d", noneSum.ImmediatelyTruncatableBytes)
	}
	if noneSum.IntraPageUnusedBytes == 0 {
		t.Fatalf("expected nonzero intra_page_unused_bytes, got 0")
	}
	if noneSum.VacuumIntoRequiredFreeBytes < noneSum.LivePhysicalBytes {
		t.Fatalf("vacuum_into_required_free_bytes %d < live %d", noneSum.VacuumIntoRequiredFreeBytes, noneSum.LivePhysicalBytes)
	}
	if len(noneSum.ShrinkBlockers) == 0 || !strings.Contains(strings.Join(noneSum.ShrinkBlockers, "\n"), "auto_vacuum=none") {
		t.Fatalf("expected auto_vacuum=none blocker, got %v", noneSum.ShrinkBlockers)
	}

	incRep := makeFixture(t, true)
	incSum, err := SummarizeShrink(incRep)
	if err != nil {
		t.Fatal(err)
	}
	if incSum.AutoVacuum != 2 || incSum.AutoVacuumMode != "incremental" || !incSum.IncrementalVacuumCapable {
		t.Fatalf("expected auto_vacuum=incremental, got %+v", incSum)
	}
	if incSum.ReusableFreelistBytes == 0 {
		t.Fatalf("test premise: expected reusable freelist pages after delete on incremental store, got 0")
	}
	if incSum.ImmediatelyTruncatableBytes != incSum.ReusableFreelistBytes {
		t.Fatalf("auto_vacuum=incremental immediately_truncatable_bytes = %d, want freelist %d", incSum.ImmediatelyTruncatableBytes, incSum.ReusableFreelistBytes)
	}
	if incSum.PhysicalFileBytes != incSum.LivePhysicalBytes+incSum.ReusableFreelistBytes {
		t.Fatalf("physical %d != live %d + freelist %d", incSum.PhysicalFileBytes, incSum.LivePhysicalBytes, incSum.ReusableFreelistBytes)
	}
	if incSum.LogicalNonShadowPayloadBytes == incSum.PhysicalFileBytes {
		t.Fatalf("logical payload %d unexpectedly equals physical file bytes %d", incSum.LogicalNonShadowPayloadBytes, incSum.PhysicalFileBytes)
	}
	if len(incSum.TopPhysicalTables) == 0 {
		t.Fatal("expected ranked top_physical_tables")
	}
}

// Verify that chunkView.verify never relies on cached plaintext entries.
func TestChunkViewVerifyReadsDirectFromSource(t *testing.T) {
	const cut = 4096
	dir := t.TempDir()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	defer clear(key)
	plain := make([]byte, cut)
	_, _ = rand.Read(plain)
	sealed, id, err := filecas.SealChunk(key, "c", plain)
	if err != nil {
		t.Fatal(err)
	}
	putCiphertext(t, dir, id, sealed)
	pages := snapshot.NewPageDigest(4096, 1)
	_, _ = pages.Write(plain)
	src := fixtureSource(t, dir, []string{id})
	v := newChunkView(context.Background(), snapshot.Record{
		ComputerID:    "c",
		PageSize:      4096,
		PageCount:     1,
		PagesPerChunk: 1,
		PlaintextSize: cut,
		PageDigest:    pages.Sum(),
		Manifest:      filecas.Manifest{Files: []filecas.FileEntry{{Path: snapshot.StateFileName, Size: cut, Chunks: []string{id}}}},
	}, src, key, cut, 4)
	defer v.discard()
	// Prime the cache via ReadAt.
	var buf [4096]byte
	if _, err := v.ReadAt(buf[:], 0); err != nil {
		t.Fatal(err)
	}
	opensBefore := v.opens
	if _, err := v.verify(); err != nil {
		t.Fatal(err)
	}
	if v.opens != opensBefore+1 {
		t.Fatalf("verify() must bypass cache and re-authenticate from source: opens %d -> %d", opensBefore, v.opens)
	}
	// Ensure ReadAt after verify re-reads cleanly from source.
	if _, err := v.ReadAt(buf[:], 0); err != nil && err != io.EOF {
		t.Fatal(err)
	}
}
