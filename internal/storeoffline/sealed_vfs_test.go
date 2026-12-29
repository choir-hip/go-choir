package storeoffline

import (
	"bytes"
	"context"
	"path/filepath"

	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	mathrand "math/rand/v2"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
)

// Failure list for the on-demand source: symlink, writable member, sidecar,
// changed record or same-byte inode replacement, stale floor, partial report,
// rehashed contradictions, or a fictitious regular-file stamp.
// Failure list: stale or swapped record, bad manifest, missing or corrupt
// chunk (including an unread page), wrong page digest/geometry/head, changes
// hidden by cache, fallback to the original file, or divergent dbstat/rollups.
func TestSealedVFS(t *testing.T) {
	t.Run("small", func(t *testing.T) { proveSealedVFS(t, 3) })
	t.Run("wal-4MiB", func(t *testing.T) { proveSealedVFS(t, snapshot.ChunkSize/4096) })
}

func proveSealedVFS(t *testing.T, pagesPerChunk int) {
	ctx := context.Background()
	f := buildFixture(t, false)
	if err := os.Chmod(f.path, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", f.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE store_meta(key TEXT PRIMARY KEY,value TEXT); INSERT INTO store_meta VALUES('schema_version','2')"); err != nil {
		t.Fatal(err)
	}
	if pagesPerChunk != 3 {
		_, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE padding(b BLOB); INSERT INTO padding VALUES(randomblob(9000000))")
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.path, 0400); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	want, err := Run(ctx, Options{Path: f.path, SnapshotID: "synthetic", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	// Compare both decoded wire reports. Tree.keyed is an internal traversal
	// flag, absent from both JSON representations.
	baseline, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	want, err = DecodeAndValidateReport(baseline)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	rand.Read(key)
	defer clear(key)
	cipher, err := computerevent.NewPrivateArtifactCipher(f.computer, key)
	if err != nil {
		t.Fatal(err)
	}
	r := snapshot.Record{
		Version: snapshot.VersionPageDigest, ComputerID: f.computer,
		StoreHeadSequence: f.headSeq, StoreHead: f.head,
		PageSize: 4096, PagesPerChunk: pagesPerChunk,
		PlaintextSize: want.Physical.FileBytes, CreatedAt: now.Format(time.RFC3339Nano),
	}
	r.PageCount = r.PlaintextSize / int64(r.PageSize)
	pages := snapshot.NewPageDigest(r.PageSize, r.PageCount)
	entry := filecas.FileEntry{Path: snapshot.StateFileName, Mode: 0600, Size: r.PlaintextSize}
	dir := t.TempDir()
	in, err := os.Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, r.PageSize*r.PagesPerChunk)
	for {
		n, err := io.ReadFull(in, buf)
		if err == io.EOF {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			t.Fatal(err)
		}
		pages.Write(buf[:n])
		b, id, err := filecas.SealChunk(key, f.computer, buf[:n])
		if err != nil {
			t.Fatal(err)
		}
		putCiphertext(t, dir, id, b)
		entry.Chunks = append(entry.Chunks, id)
	}
	clear(buf)
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	if len(entry.Chunks) < 3 {
		t.Fatal("fixture too small")
	}
	m, err := filecas.BuildManifest(f.computer, []filecas.FileEntry{entry}, now)
	if err != nil {
		t.Fatal(err)
	}
	r.Manifest = *m
	r.PageDigest = pages.Sum()
	seal := func(r snapshot.Record) []byte {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b, _, err := cipher.Encrypt(ctx, f.computer, "synthetic-event", snapshot.RecordMediaType, "private", raw)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	envelope := seal(r)
	run := func(t *testing.T, b []byte, pin [32]byte, change func(), reject bool) {
		t.Helper()
		putCiphertext(t, dir, "record", b)
		setFixtureMode(t, dir, 0500)
		defer setFixtureMode(t, dir, 0700)
		started := time.Now()
		got, err := measureSynthetic(ctx, cipher, f.computer, dir, pin, now, change)
		if reject {
			if err == nil || got != nil {
				t.Fatal("accepted invalid input")
			}
			t.Log(err)
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("report elapsed=%s ciphertext=%d bytes amplification=%.2fx throughput=%.2f MiB/s", time.Since(started), got.read, float64(got.read)/float64(r.PlaintextSize), float64(r.PlaintextSize)/(1<<20)/time.Since(started).Seconds())
		if bytes.Contains(got.raw, []byte(`"file":`)) {
			t.Fatal("invented regular file")
		}
		report, err := decodeChunkReport(got.raw, pin, r, want.Snapshot.ContentSHA256)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeChunkReport(got.raw[:len(got.raw)-1], pin, r, want.Snapshot.ContentSHA256); err == nil {
			t.Fatal("accepted partial JSON")
		}
		if _, err := decodeChunkReport(got.raw, [32]byte{}, r, want.Snapshot.ContentSHA256); err == nil {
			t.Fatal("accepted wrong pin")
		}
		for _, mutate := range []func(*Report){
			func(rep *Report) { rep.Physical.Trees[0].Bytes++ },
			func(rep *Report) { rep.Logical.Denominator.NonShadowPayloadBytes++ },
			func(rep *Report) { rep.Bounds.Complete = false },
			func(rep *Report) { rep.Snapshot.ContentSHA256 = f.head },
			func(rep *Report) { rep.Snapshot.File.Bytes = 1 },
		} {
			bad, err := decodeChunkReport(got.raw, pin, r, want.Snapshot.ContentSHA256)
			if err != nil {
				t.Fatal(err)
			}
			mutate(bad)
			bad.ReportSHA256, err = CanonicalReportSHA256(bad)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(bad)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeChunkReport(raw, pin, r, want.Snapshot.ContentSHA256); err == nil {
				t.Fatal("accepted rehashed contradiction")
			}
		}
		for _, p := range []*Physical{&report.Physical, &want.Physical} {
			for i := range p.Trees {
				p.Trees[i].ElapsedMs = 0
			}
		}
		if report.Snapshot.ContentSHA256 != want.Snapshot.ContentSHA256 || !reflect.DeepEqual(report.Physical, want.Physical) || !reflect.DeepEqual(report.Logical, want.Logical) {
			t.Fatal("content, physical or logical reading differs")
		}
		t.Logf("%d bytes, %d chunks, %d trees, %d authenticated chunk opens", r.PlaintextSize, len(entry.Chunks), len(report.Physical.Trees), got.opens)
	}
	pin := sha256.Sum256(envelope)
	if pagesPerChunk != 3 {
		run(t, envelope, pin, nil, false)
		return
	}
	for name, mutate := range map[string]func(*snapshot.Record){
		"partitions": func(r *snapshot.Record) { r.Partitions = []snapshot.PartitionEntry{{}} },
		"floor":      func(r *snapshot.Record) { r.StoreFloor = ^uint64(0) },
		"manifest":   func(r *snapshot.Record) { r.Manifest.Root = "bad" },
		"digest":     func(r *snapshot.Record) { r.PageDigest = f.head },
		"geometry":   func(r *snapshot.Record) { r.PageCount++ },
		"head":       func(r *snapshot.Record) { r.StoreHeadSequence++ },
		"legacy":     func(r *snapshot.Record) { r.Version = snapshot.Version },
	} {
		t.Run(name, func(t *testing.T) {
			bad := r
			mutate(&bad)
			b := seal(bad)
			run(t, b, sha256.Sum256(b), nil, true)
		})
	}
	t.Run("swap", func(t *testing.T) { run(t, seal(r), pin, nil, true) })
	t.Run("authentication", func(t *testing.T) {
		b := append([]byte(nil), envelope...)
		b[len(b)/2] ^= 1
		run(t, b, sha256.Sum256(b), nil, true)
	})
	t.Run("cancel-after-scan", func(t *testing.T) {
		putCiphertext(t, dir, "record", envelope)
		setFixtureMode(t, dir, 0500)
		defer setFixtureMode(t, dir, 0700)
		interrupted, cancel := context.WithCancel(ctx)
		defer cancel()
		got, err := measureSynthetic(interrupted, cipher, f.computer, dir, pin, now, cancel)
		if got != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation produced output or wrong error: %v", err)
		}
	})
	last := entry.Chunks[len(entry.Chunks)-1]
	path := filepath.Join(dir, last)
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing", "corrupt", "changed", "symlink", "writable", "sidecar", "late-sidecar", "record-replaced", "chunk-replaced", "in-place"} {
		t.Run(name, func(t *testing.T) {
			defer putCiphertext(t, dir, last, saved)
			remove := func() {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			sidecar := func() {
				putCiphertext(t, dir, "state.db-wal", []byte("bad"))
				t.Cleanup(func() { os.Remove(filepath.Join(dir, "state.db-wal")) })
			}
			var change func()
			switch name {
			case "missing":
				remove()
			case "corrupt":
				b := bytes.Clone(saved)
				b[0] ^= 1
				putCiphertext(t, dir, last, b)
			case "symlink":
				remove()
				if err := os.Symlink(entry.Chunks[0], path); err != nil {
					t.Fatal(err)
				}
			case "writable":
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "sidecar":
				sidecar()
			case "late-sidecar":
				change = sidecar
			case "record-replaced":
				change = func() { putCiphertext(t, dir, "record", envelope) }
			case "in-place":
				change = func() {
					st, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					setFixtureMode(t, path, 0600)
					bad := bytes.Clone(saved)
					bad[0] ^= 1
					if err := os.WriteFile(path, bad, 0600); err != nil {
						t.Fatal(err)
					}
					setFixtureMode(t, path, 0400)
					if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
						t.Fatal(err)
					}
				}
			case "chunk-replaced":
				change = func() { putCiphertext(t, dir, last, saved) }
			case "changed":
				change = remove
			}
			if change == nil {
				run(t, envelope, pin, nil, true)
				return
			}
			changed := false
			run(t, envelope, pin, func() {
				setFixtureMode(t, dir, 0700)
				change()
				setFixtureMode(t, dir, 0500)
				changed = true
			}, true)
			if !changed {
				t.Fatal("failed before change")
			}
		})
	}
	run(t, envelope, pin, nil, false)
}

// Exercise the final boundary of a 100 GiB address space without allocating
// the preceding chunks. This tests addressing only, never manifest acceptance.
func TestChunkViewLargeOffset(t *testing.T) {
	const cut = snapshot.ChunkSize
	const boundary = (100 << 30) - cut
	key := make([]byte, 32)
	rand.Read(key)
	defer clear(key)
	ids := make([]string, boundary/cut+1)
	dir := t.TempDir()
	v := chunkView{ctx: context.Background(), key: key, cut: cut,
		record: snapshot.Record{ComputerID: "synthetic", PlaintextSize: boundary + 4096,
			Manifest: filecas.Manifest{Files: []filecas.FileEntry{{Chunks: ids}}}}}
	defer v.discard()
	for i, n := range []int{cut, 4096} {
		b := make([]byte, n)
		b[0], b[n-1] = byte(i+1), byte(i+3)
		sealed, id, err := filecas.SealChunk(key, v.record.ComputerID, b)
		if err != nil {
			t.Fatal(err)
		}
		ids[len(ids)-2+i] = id
		putCiphertext(t, dir, id, sealed)
	}
	v.source = fixtureSource(t, dir, ids[len(ids)-2:])
	var pair [2]byte
	if n, err := v.ReadAt(pair[:], boundary-1); err != nil || n != 2 || pair != [2]byte{3, 2} {
		t.Fatalf("boundary: %v %d %v", pair, n, err)
	}
	if n, err := v.ReadAt(pair[:], boundary+4095); err != io.EOF || n != 1 || pair[0] != 4 {
		t.Fatalf("EOF: %v %d %v", pair, n, err)
	}
	if _, err := v.Open(snapshot.StateFileName + "-wal"); err == nil {
		t.Fatal("sidecar visible")
	}
}

func putCiphertext(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0400); err != nil {
		t.Fatal(err)
	}
}
func setFixtureMode(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

func fixtureSource(t *testing.T, dir string, ids []string) *pinnedSource {
	t.Helper()
	setFixtureMode(t, dir, 0500)
	t.Cleanup(func() { setFixtureMode(t, dir, 0700) })
	src, err := pinDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.root.Close() })
	if err := src.bind(ids); err != nil {
		t.Fatal(err)
	}
	return src
}

// A sequential pass must fetch once per chunk. Deterministic nonlocal
// 4 KiB reads must return the exact bytes even across repeated evictions.
func TestSourceAccess(t *testing.T) {
	const count = 16
	const cut = snapshot.ChunkSize
	dir := t.TempDir()
	ids := make([]string, count)
	key := make([]byte, 32)
	rand.Read(key)
	defer clear(key)
	v := chunkView{ctx: context.Background(), key: key, cut: cut, record: snapshot.Record{ComputerID: "synthetic", PlaintextSize: count * cut, Manifest: filecas.Manifest{Files: []filecas.FileEntry{{Chunks: ids}}}}}
	defer v.discard()
	plain := make([]byte, cut)
	var samples [256][4096]byte
	var offsets [len(samples)]int
	rng := mathrand.New(mathrand.NewPCG(23, 0))
	for j := range offsets {
		offsets[j] = rng.IntN(count * 1024)
	}
	for i := range ids {
		rand.Read(plain)
		for j := range samples {
			off := offsets[j]
			if off/1024 == i {
				copy(samples[j][:], plain[(off%1024)*4096:])
			}
		}
		sealed, id, err := filecas.SealChunk(key, v.record.ComputerID, plain)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
		putCiphertext(t, dir, id, sealed)
	}
	clear(plain)
	v.source = fixtureSource(t, dir, ids)
	for _, kind := range []string{"sequential", "random"} {
		v.discard()
		start := time.Now()
		before := v.source.read
		opens := v.opens
		var useful int64
		if kind == "sequential" {
			n, err := io.Copy(io.Discard, io.NewSectionReader(&v, 0, count*cut))
			if err != nil || n != count*cut || v.opens-opens != count {
				t.Fatalf("sequential %d %v opens %d", n, err, v.opens-opens)
			}
			useful = n
		} else {
			for j, want := range samples {
				var got [4096]byte
				n, err := v.ReadAt(got[:], int64(offsets[j])*4096)
				if err != nil || got != want {
					t.Fatalf("random %d %v", j, err)
				}
				useful += int64(n)
			}
		}
		elapsed := time.Since(start)
		read := v.source.read - before
		t.Logf("%s useful=%d ciphertext=%d opens=%d elapsed=%v amplification=%.2fx useful=%.2f MiB/s", kind, useful, read, v.opens-opens, elapsed, float64(read)/float64(useful), float64(useful)/(1<<20)/elapsed.Seconds())
	}
}
