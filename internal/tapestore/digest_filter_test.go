package tapestore

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync/atomic"
	"testing"
)

// Failure modes of skipping an index by its filter:
//
//	N1  a digest an index holds is called absent
//	N2  a miss still opens every index (the defect)
//	N3  a hit is served from an index that was damaged after it was loaded
//	N4  the filter says maybe so often that it saves little
//	N5  a segment sealed after the reader first looked is not found, or its
//	    open-scan state stays

func filterDigest(i int) [32]byte { return sha256.Sum256(fmt.Appendf(nil, "digest %d", i)) }

func TestDigestFilterHoldsEveryDigestAndRefusesMostOthers(t *testing.T) { // N1, N4
	for _, n := range []int{0, 1, 2, 51, 52, 1000, 25000} {
		f := newDigestFilter(n)
		for i := 0; i < n; i++ {
			d := filterDigest(i)
			f.add(&d)
		}
		for i := 0; i < n; i++ {
			if d := filterDigest(i); !f.mayHold(&d) {
				t.Fatalf("n=%d: digest %d was added and is called absent", n, i)
			}
		}
		maybe := 0
		for i := 0; i < 20000; i++ {
			if d := filterDigest(1_000_000 + i); f.mayHold(&d) {
				maybe++
			}
		}
		if maybe > 20000*2/100 && n > 100 || n == 0 && maybe != 0 {
			t.Fatalf("n=%d: %d of 20000 absent digests got a maybe, want at most 2%%", n, maybe)
		}
		if bytes := len(f) * 8; bytes > n*2+64 {
			t.Fatalf("n=%d: the filter takes %d bytes", n, bytes)
		}
	}
}

func countIndexOpens(t testing.TB) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	openIndexFile = func(name string) (*os.File, error) { n.Add(1); return os.Open(name) }
	t.Cleanup(func() { openIndexFile = os.Open })
	return &n
}

func TestLookupOpensOnlyIndexesThatMayHoldTheDigest(t *testing.T) { // N1, N2
	root := t.TempDir()
	const segs, per = 40, 300
	for s := 0; s < segs; s++ {
		recs := make([]rec, per)
		for i := range recs {
			recs[i] = rec{NS(1 + i%3), body("record %d/%d", s, i)}
		}
		build(t, root, cid, uint64(s+1), true, recs...)
	}
	r := NewReader(root)
	opens := countIndexOpens(t)
	const misses = 200
	for i := 0; i < misses; i++ {
		if _, found, err := r.ReadSegment(cid, NSPayload, sum(body("absent %d", i))); found || err != nil {
			t.Fatalf("absent %d = %v, %v", i, found, err)
		}
	}
	if got := opens.Load(); got > misses*segs*3/100 {
		t.Fatalf("%d misses over %d segments opened %d indexes", misses, segs, got)
	}
	for s := 0; s < segs; s++ {
		for i := 0; i < per; i += 7 {
			mustRead(t, r, cid, NS(1+i%3), body("record %d/%d", s, i))
		}
	}
}

func TestHeldDigestStillReadsItsIndex(t *testing.T) { // N3
	root := t.TempDir()
	held := body("held")
	build(t, root, cid, 1, true, rec{NSEvent, held})
	r := NewReader(root)
	mustRead(t, r, cid, NSEvent, held)
	patchFile(t, idxPath(root, cid, 1), func(b []byte) []byte { return b[:idxFixedSize] })
	if _, _, err := r.ReadSegment(cid, NSEvent, sum(held)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("a held digest over a cut index = %v, want ErrCorrupt", err)
	}
}

func TestSegmentSealedAfterTheFirstLookupIsFound(t *testing.T) { // N5
	root := t.TempDir()
	build(t, root, cid, 1, true, rec{NSEvent, body("one")})
	w, err := CreateSegment(root, cid, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(NSEvent, body("two")); err != nil {
		t.Fatal(err)
	}
	r := NewReader(root)
	mustRead(t, r, cid, NSEvent, body("two"))
	if len(r.open) != 1 {
		t.Fatalf("open scan states = %d, want 1", len(r.open))
	}
	if _, err := w.Append(NSEvent, body("three")); err != nil {
		t.Fatal(err)
	}
	if err := w.Seal(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one", "two", "three"} {
		mustRead(t, r, cid, NSEvent, body("%s", name))
	}
	if len(r.open) != 0 || len(r.sealed) != 2 {
		t.Fatalf("open = %d, sealed = %d, want 0 and 2", len(r.open), len(r.sealed))
	}
}

// BenchmarkLookupAbsent is a pin of a new payload: no segment holds it.
func BenchmarkLookupAbsent(b *testing.B) {
	root := b.TempDir()
	const segs, per = 300, 5000
	for s := 0; s < segs; s++ {
		dir := segDir(root, cid)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			b.Fatal(err)
		}
		entries := make([]idxEntry, per)
		for i := range entries {
			entries[i] = idxEntry{ns: NSPayload, digest: filterDigest(s*per + i), off: segHeaderSize, length: 1}
		}
		sort.Slice(entries, func(i, j int) bool { return bytes.Compare(entries[i].digest[:], entries[j].digest[:]) < 0 })
		seg := encodeSegHeader(uint64(s+1), cid)
		if os.WriteFile(segPath(root, cid, uint64(s+1)), seg, 0o640) != nil ||
			os.WriteFile(idxPath(root, cid, uint64(s+1)), encodeIndex(uint64(s+1), cid, uint64(len(seg)), entries), 0o640) != nil {
			b.Fatal("write")
		}
	}
	r := NewReader(root)
	if _, _, err := r.ReadSegment(cid, NSPayload, sum(body("warm"))); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, found, err := r.ReadSegment(cid, NSPayload, sum(body("absent %d", i))); found || err != nil {
			b.Fatal(found, err)
		}
	}
}
