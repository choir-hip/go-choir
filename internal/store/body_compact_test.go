package store

// Failures: interrupted work restarts at zero, compaction changes the witness,
// a frame leaks on read, or freed overflow pages stay in the database.
import (
	"bytes"
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestBodyCompactionResume(t *testing.T) {
	s := newIncrementalTapeHarness(t).store
	ctx := objectgraph.WithReader(t.Context(), objectgraph.WriterTexture)
	raw := []byte(`{"data":"` + string(bytes.Repeat([]byte("a"), 20<<10)) + `"}`)
	hash := objectgraph.ContentHash("choir.texture_revision", raw, []byte("{}"))
	key := func(i int) string { return fmt.Sprintf("compact:%04d", i) }
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range 256 {
		obj := objectgraph.Object{CanonicalID: key(i), ObjectKind: "choir.texture_revision", Body: raw, Metadata: []byte("{}"), ContentHash: hash, CreatedAt: time.Unix(1, 0), UpdatedAt: time.Unix(1, 0)}
		if _, err := objectgraph.WriteObjectTx(ctx, tx, obj); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	want := textureReplayWitness(t, s)
	if _, err := s.db.Exec("UPDATE og_bodies SET body=? WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE canonical_id LIKE 'compact:%')", raw); err != nil {
		t.Fatal(err)
	}
	size := func() int64 {
		checkpointVacuumTestTruncate(t, s)
		info, err := os.Stat(s.statePath)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	before := size()
	if !reflect.DeepEqual(want, textureReplayWitness(t, s)) {
		t.Fatal("plain witness differs")
	}
	var first bodyCompactor
	if err := first.step(ctx, s); err != nil || first.cursor == "" || first.done || first.stats.Rows == 0 {
		t.Fatalf("first page %+v: %v", first, err)
	}
	resumed, err := s.loadBodyCompactor()
	if err != nil || resumed.cursor != first.cursor {
		t.Fatalf("resume %+v: %v", resumed, err)
	}
	for !resumed.done {
		if err := resumed.step(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	after := size()
	t.Logf("state.db %d -> %d bytes, rows %d + %d", before, after, first.stats.Rows, resumed.stats.Rows)
	if after*2 > before || first.stats.Rows+resumed.stats.Rows != 256 {
		t.Fatal("incomplete shrink")
	}
	if !reflect.DeepEqual(want, textureReplayWitness(t, s)) {
		t.Fatal("compacted witness differs")
	}
	for i := range 256 {
		obj, err := s.ogStore.GetObject(ctx, key(i))
		if err != nil || !bytes.Equal(obj.Body, raw) || obj.ContentHash != hash {
			t.Fatalf("row %d: %v", i, err)
		}
	}
}

// A worker blocked on the read pool must not outlive cancellation or Close.
func TestBodyCompactionShutdown(t *testing.T) {
	for _, closeStore := range []bool{false, true} {
		s := newIncrementalTapeHarness(t).store
		s.readDB.SetMaxOpenConns(1)
		conn, err := s.readDB.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		s.startBodyCompaction(ctx)
		done := s.bodyDone
		if closeStore {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		} else {
			cancel()
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("worker still running")
		}
		cancel()
		conn.Close()
	}
}
