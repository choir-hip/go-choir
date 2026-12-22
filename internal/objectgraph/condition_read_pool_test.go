package objectgraph

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Failure list (K23, 2026-12-22): the read-only checks that run before the
// mutation interceptor (a) queue behind a held single writer and time out,
// (b) miss a committed write, so a stale condition passes.
func TestPreInterceptReadsDoNotQueueBehindTheWriter(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	store := NewSQLStore(writeDB)
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	store.SetReadDB(readDB)

	obj := keyedObj{id: "rec-held", kind: commitmentRecordKind, meta: map[string]any{}, body: `{}`,
		at: time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC), computer: "c1"}.object(t)
	if err := store.PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}
	var appended int
	store.SetMutationInterceptor(func(context.Context, []Object, []Edge) error {
		appended++
		return nil
	})

	held, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()

	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	// The committed row is visible: a must-not-exist condition conflicts.
	err = store.PutBatchConditional(short, []ObjectCondition{{CanonicalID: obj.CanonicalID}}, Batch{Objects: []Object{obj}})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale condition under a held writer: got %v, want ErrConflict", err)
	}
	if err := store.PutBatchConditional(short, []ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash}}, Batch{Objects: []Object{obj}}); err != nil {
		t.Fatalf("condition check under a held writer: %v", err)
	}
	if err := store.DeleteObject(short, obj.CanonicalID); err != nil {
		t.Fatalf("tombstone read under a held writer: %v", err)
	}
	if appended != 2 {
		t.Fatalf("interceptor calls = %d, want 2", appended)
	}
}
