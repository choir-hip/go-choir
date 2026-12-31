package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestWorldStreamWAL(t *testing.T) {
	db := dbxtest.SQLite(t)
	ctx := context.Background()
	w := objectgraph.NewSQLStore(db.Write)
	if err := w.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	k := objectgraph.ObjectKind("choir.wm_event")
	if err := w.PutObject(ctx, objectgraph.Object{CanonicalID: "a", OwnerID: "o", ComputerID: "c", ObjectKind: k, ContentHash: "h", Body: []byte("{}"), Metadata: []byte("{}"), CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r := objectgraph.NewSQLStore(db.Read)
	r.SetStreamGuard(worldStreamGuard(db.Path, 1<<20))
	b := objectgraph.NewScopedBackend(r)
	err := b.VisitScopeBodies(ctx, "o", "c", []objectgraph.ObjectKind{k}, func(objectgraph.Object) error {
		_, err := db.Write.Exec("UPDATE og_bodies SET body=zeroblob(2097152)")
		return err
	})
	if !errors.Is(err, objectgraph.ErrStreamWAL) {
		t.Fatal(err)
	}
	var busy, log, done int
	if err := db.Write.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil || busy != 0 {
		t.Fatal(err, busy)
	}

	if _, err := db.Write.Exec("UPDATE og_bodies SET body=?", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	seen := 0
	if err := b.VisitScopeBodies(ctx, "o", "c", []objectgraph.ObjectKind{k}, func(o objectgraph.Object) error { seen++; return nil }); err != nil || seen != 1 {
		t.Fatal(err, seen)
	}
}
