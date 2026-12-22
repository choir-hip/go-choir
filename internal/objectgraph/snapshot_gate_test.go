package objectgraph

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Failure list (written before the fix):
//  1. Two concurrent ReadObjectSnapshotFiltered calls both materialize a
//     whole scope at once, multiplying memory (4 scans -> 7.7 GiB OOM).
//  2. A caller waiting for the one snapshot slot ignores ctx cancellation.
func TestReadObjectSnapshotFilteredSerializesThroughOneSlot(t *testing.T) {
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(readDB)
	reader.ShareDerivedKeys(writer)
	ctx := context.Background()
	obj := keyedObj{id: "obj-gate-1", kind: commitmentRecordKind, owner: "o1", computer: "c1",
		meta: map[string]any{"inbox": "management:o1"}, body: `{"addressee":"a"}`, at: time.Now().UTC()}.object(t)
	if err := writer.PutObject(WithWriter(ctx, WriterKernel), obj); err != nil {
		t.Fatal(err)
	}
	kinds := []ObjectKind{commitmentRecordKind}

	var active, maxActive atomic.Int32
	entered := make(chan struct{})
	var once sync.Once
	release := make(chan struct{})
	keep := func(ObjectKind, json.RawMessage) bool {
		n := active.Add(1)
		for {
			old := maxActive.Load()
			if n <= old || maxActive.CompareAndSwap(old, n) {
				break
			}
		}
		once.Do(func() { close(entered) })
		<-release
		active.Add(-1)
		return true
	}
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	call := func(runKeep func(ObjectKind, json.RawMessage) bool) {
		defer wg.Done()
		if _, err := reader.ReadObjectSnapshotFiltered(ctx, "o1", "c1", kinds, runKeep); err != nil {
			errs <- err
		}
	}
	wg.Add(1)
	go call(keep)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first snapshot never entered keep")
	}
	wg.Add(1)
	go call(keep)
	time.Sleep(50 * time.Millisecond)
	if got := active.Load(); got != 1 {
		t.Fatalf("active snapshots = %d while first holds slot; want 1 (second must wait)", got)
	}
	close(release)
	wg.Wait()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent snapshots = %d; want 1", got)
	}

	// Cancellation while waiting for the slot returns ctx's error promptly
	// and never runs the second keep.
	entered = make(chan struct{})
	release = make(chan struct{})
	once = sync.Once{}
	wg.Add(1)
	go call(keep)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first snapshot never entered keep")
	}
	waitCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	var secondKeep atomic.Bool
	start := time.Now()
	_, err := reader.ReadObjectSnapshotFiltered(waitCtx, "o1", "c1", kinds, func(ObjectKind, json.RawMessage) bool {
		secondKeep.Store(true)
		return true
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting snapshot err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancelled wait took %s", elapsed)
	}
	if secondKeep.Load() {
		t.Fatal("cancelled snapshot ran keep")
	}
	close(release)
	wg.Wait()
}
