package tapestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The listing names tiered segments by their sidecar's file name and leaves
// the contents to openSealed. Failure modes:
//
//	L1  a listing costs a read and a parse per tiered segment (the defect)
//	L2  a damaged sidecar turns into an absence instead of ErrCorrupt
//	L3  the listing ran across a tiering and holds neither name, the path does
//	L4  something that only looks like a sidecar hides a missing segment
//	L5  the cheaper canonical-name check accepts a second spelling
//	L6  a damaged sidecar of one segment blocks an intact newer one
//	L7  a reader that cached the segment serves bytes it could not verify, or
//	    calls an object the segment holds absent, once the sidecar is damaged
//	L8  Scan passes over a damaged sidecar, or an append fails or harms it

// tierLocally replaces a sealed segment with a valid sidecar.
func tierLocally(t testing.TB, root string, segno uint64) {
	t.Helper()
	p := segPath(root, cid, segno)
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTieredSidecar(TieredSidecarPath(p), TieredMeta{
		Version: TieredSidecarVersion, S3Key: fmt.Sprintf("k/%d", segno),
		SHA256: hexDigest(digestBytes(raw)), Size: int64(len(raw)),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

func TestListingDoesNotParseSidecars(t *testing.T) { // L1
	root := t.TempDir()
	const n = 60
	for i := uint64(1); i <= n; i++ {
		build(t, root, cid, i, true, rec{NSEvent, body("event %d", i)})
		tierLocally(t, root, i)
	}
	r := NewReader(root)
	allocs := testing.AllocsPerRun(20, func() {
		if _, segs, err := r.list(cid); err != nil || len(segs) != n || !segs[0].hasTiered {
			t.Fatalf("list = %d segments, %v", len(segs), err)
		}
	})
	if per := allocs / n; per > 12 {
		t.Fatalf("a listing allocates %.1f times per tiered segment; it is parsing sidecars again", per)
	}
}

func TestDamagedSidecarIsCorruptToAFreshReader(t *testing.T) { // L2, L6
	root := t.TempDir()
	old, recent := body("old"), body("recent")
	build(t, root, cid, 1, true, rec{NSEvent, old})
	build(t, root, cid, 2, true, rec{NSEvent, recent})
	good := func() []byte {
		tierLocally(t, root, 1)
		raw, err := os.ReadFile(TieredSidecarPath(segPath(root, cid, 1)))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}()
	var m TieredMeta
	if err := json.Unmarshal(good, &m); err != nil {
		t.Fatal(err)
	}
	m.Size++
	wrongSize, _ := json.Marshal(m)
	for name, bad := range map[string][]byte{"not json": []byte("x"), "empty": nil, "wrong size": wrongSize} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(TieredSidecarPath(segPath(root, cid, 1)), bad, 0o640); err != nil {
				t.Fatal(err)
			}
			for what, d := range map[string]string{"held by it": sum(old), "held by none": sum(body("nowhere"))} {
				if _, found, err := NewReader(root).ReadSegment(cid, NSEvent, d); found || !errors.Is(err, ErrCorrupt) {
					t.Fatalf("digest %s: found=%v err=%v, want ErrCorrupt", what, found, err)
				}
			}
			if _, err := NewReader(root).OpenView(cid); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("OpenView = %v, want ErrCorrupt", err)
			}
			mustRead(t, NewReader(root), cid, NSEvent, recent)
		})
	}
}

func TestDamagedSidecarOfACachedSegment(t *testing.T) { // L7
	for _, whenTiered := range []string{"before the reader opened it", "after"} {
		t.Run(whenTiered, func(t *testing.T) {
			root := t.TempDir()
			held := body("held")
			build(t, root, cid, 1, true, rec{NSEvent, held})
			r := NewReader(root)
			if whenTiered != "after" {
				tierLocally(t, root, 1)
			}
			missing := sum(body("nowhere"))
			if _, found, err := r.ReadSegment(cid, NSEvent, missing); found || err != nil {
				t.Fatalf("warming: found=%v err=%v", found, err)
			}
			if whenTiered == "after" {
				tierLocally(t, root, 1)
			}
			if err := os.WriteFile(TieredSidecarPath(segPath(root, cid, 1)), []byte("x"), 0o640); err != nil {
				t.Fatal(err)
			}
			// The validated index still proves this absence.
			if _, found, err := r.ReadSegment(cid, NSEvent, missing); found || err != nil {
				t.Fatalf("a digest the index does not hold: found=%v err=%v", found, err)
			}
			_, found, err := r.ReadSegment(cid, NSEvent, sum(held))
			want := ErrColdStoreUnavailable // validated earlier; no store is attached here
			if whenTiered == "after" {
				want = ErrCorrupt
			}
			if found || !errors.Is(err, want) {
				t.Fatalf("a digest it holds: found=%v err=%v, want %v", found, err, want)
			}
		})
	}
}

func TestScanAndAppendBesideADamagedSidecar(t *testing.T) { // L8
	root := t.TempDir()
	recent, added := body("recent"), body("added")
	build(t, root, cid, 1, true, rec{NSEvent, body("old")})
	build(t, root, cid, 2, true, rec{NSEvent, recent})
	tierLocally(t, root, 1)
	sidecar := TieredSidecarPath(segPath(root, cid, 1))
	if err := os.WriteFile(sidecar, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := NewReader(root).Scan(cid, func(Record) error { return nil }); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Scan = %v, want ErrCorrupt", err)
	}
	if err := NewAppender(root).Append(cid, Item{NS: NSEvent, Body: added}); err != nil {
		t.Fatal(err)
	}
	mustRead(t, NewReader(root), cid, NSEvent, added)
	mustRead(t, NewReader(root), cid, NSEvent, recent)
	if raw, err := os.ReadFile(sidecar); err != nil || string(raw) != "x" {
		t.Fatalf("the append changed the damaged sidecar: %q, %v", raw, err)
	}
}

func TestListingThatMissedTheSidecar(t *testing.T) { // L3
	root := t.TempDir()
	recent := body("recent")
	build(t, root, cid, 1, true, rec{NSEvent, body("old")})
	build(t, root, cid, 2, true, rec{NSEvent, recent})
	tierLocally(t, root, 1)
	saved := readSegDir
	defer func() { readSegDir = saved }()
	readSegDir = func(dir string) ([]os.DirEntry, error) {
		entries, err := saved(dir)
		var kept []os.DirEntry
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), TieredSidecarSuffix) {
				kept = append(kept, e)
			}
		}
		return kept, err
	}
	r := NewReader(root)
	mustRead(t, r, cid, NSEvent, recent)
	if _, segs, err := r.list(cid); err != nil || len(segs) != 2 || !segs[0].hasTiered {
		t.Fatalf("list = %+v, %v; want segment 1 found tiered through its path", segs, err)
	}
}

func TestLookalikeSidecarsDoNotHideAMissingSegment(t *testing.T) { // L4
	for _, name := range []string{
		SegmentFileName(1) + TieredSidecarSuffix + ".tmp-123",
		IndexFileName(1) + TieredSidecarSuffix,
		"seg-000000001.seg" + TieredSidecarSuffix,
		SegmentFileName(2) + TieredSidecarSuffix,
	} {
		root := t.TempDir()
		build(t, root, cid, 1, true, rec{NSEvent, body("x")})
		p := segPath(root, cid, 1)
		tierLocally(t, root, 1)
		if err := os.Rename(TieredSidecarPath(p), filepath.Join(filepath.Dir(p), name)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := NewReader(root).ReadSegment(cid, NSEvent, sum(body("x"))); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("%s: %v, want ErrCorrupt", name, err)
		}
	}
	root := t.TempDir()
	build(t, root, cid, 1, true, rec{NSEvent, body("x")})
	p := segPath(root, cid, 1)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(TieredSidecarPath(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewReader(root).ReadSegment(cid, NSEvent, sum(body("x"))); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("a directory named like a sidecar: %v, want ErrCorrupt", err)
	}
}

func TestParseSegNameAcceptsOnlyTheCanonicalSpelling(t *testing.T) { // L5
	for name, want := range map[string]bool{
		"seg-00000001.seg": true, "seg-00000001.idx": true, "seg-99999999.idx": true,
		"seg-100000000.seg": true, "seg-00000000.seg": true,
		"seg-000000001.seg": false, "seg-012345678.idx": false, "seg-0000001.seg": false,
		"seg-11529215046068469769.seg": true, "seg-11529215046068469770.seg": false,
		"seg-100000000000000000000.seg": false, "seg-011529215046068469.seg": false,
		"seg-00000001.SEG": false, "seg-00000001.seg.tiered.json": false,
		"seg-+0000001.seg": false, "seg-.seg": false, "seg-00000001": false,
	} {
		n, _, ok := parseSegName(name)
		if ok != want {
			t.Errorf("parseSegName(%q) ok = %v, want %v", name, ok, want)
		}
		if ok && name != SegmentFileName(n) && name != IndexFileName(n) {
			t.Errorf("parseSegName(%q) = %d, whose names differ", name, n)
		}
	}
}

func BenchmarkListTiered(b *testing.B) {
	root := b.TempDir()
	dir := filepath.Join(root, SegDirName, cid)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		b.Fatal(err)
	}
	// The Paper's directory on 2026-12-24: 3,016 indexes, 2,847 sidecars.
	meta, _ := json.Marshal(TieredMeta{Version: 1, S3Key: "tape-seg/computer/seg.seg", SHA256: strings.Repeat("a", 64), Size: 1 << 20, TieredAt: "2026-12-01T00:00:00Z"})
	for i := uint64(1); i <= 3016; i++ {
		name, raw := TieredSidecarName(i), meta
		if i > 2847 {
			name, raw = SegmentFileName(i), nil
		}
		if os.WriteFile(filepath.Join(dir, IndexFileName(i)), nil, 0o640) != nil || os.WriteFile(filepath.Join(dir, name), raw, 0o640) != nil {
			b.Fatal("write")
		}
	}
	r := NewReader(root)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := r.list(cid); err != nil {
			b.Fatal(err)
		}
	}
}
