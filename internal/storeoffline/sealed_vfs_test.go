package storeoffline

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
)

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
	if pagesPerChunk != 3 {
		// Force reads beyond the SQLite page cache and a short final cut.
		if err := os.Chmod(f.path, 0600); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", f.path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE padding(b BLOB); INSERT INTO padding VALUES(zeroblob(9000000))")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(f.path, 0400); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	want, err := Run(ctx, Options{Path: f.path, SnapshotID: "synthetic", Now: func() time.Time { return now }})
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
	chunks := map[string][]byte{}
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
		chunks[id] = b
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
		got, err := measureSynthetic(ctx, cipher, f.computer, b, pin, chunks, now, change)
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
		for _, p := range []*Physical{&got.physical, &want.Physical} {
			for i := range p.Trees {
				p.Trees[i].ElapsedMs = 0
			}
		}
		if got.hash != want.Snapshot.ContentSHA256 || !reflect.DeepEqual(got.physical, want.Physical) || !reflect.DeepEqual(got.logical, want.Logical) {
			t.Fatal("content, physical or logical reading differs")
		}
		t.Logf("%d bytes, %d chunks, %d trees, %d authenticated chunk opens", r.PlaintextSize, len(entry.Chunks), len(got.physical.Trees), got.opens)
	}
	pin := sha256.Sum256(envelope)
	if pagesPerChunk != 3 {
		run(t, envelope, pin, nil, false)
		return
	}
	for name, mutate := range map[string]func(*snapshot.Record){
		"manifest": func(r *snapshot.Record) { r.Manifest.Root = "bad" },
		"digest":   func(r *snapshot.Record) { r.PageDigest = f.head },
		"geometry": func(r *snapshot.Record) { r.PageCount++ },
		"head":     func(r *snapshot.Record) { r.StoreHeadSequence++ },
		"legacy":   func(r *snapshot.Record) { r.Version = snapshot.Version },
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
	last := entry.Chunks[len(entry.Chunks)-1]
	for _, name := range []string{"missing", "corrupt", "changed"} {
		t.Run(name, func(t *testing.T) {
			saved := chunks[last]
			defer func() { chunks[last] = saved }()
			change := func() { delete(chunks, last) }
			switch name {
			case "missing":
				change()
			case "corrupt":
				chunks[last] = append([]byte(nil), saved...)
				chunks[last][0] ^= 1
			case "changed":
				changed := false
				run(t, envelope, pin, func() { change(); changed = true }, true)
				if !changed {
					t.Fatal("failed before source change")
				}
				return
			}
			run(t, envelope, pin, nil, true)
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
	v := chunkView{ctx: context.Background(), key: key, cut: cut, chunks: map[string][]byte{},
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
		v.chunks[id] = sealed
	}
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
