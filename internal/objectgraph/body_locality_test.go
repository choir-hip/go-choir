package objectgraph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
)

func bodyFixture(t testing.TB, n int) (func(context.Context, []HeaderRow) ([]Object, error), []HeaderRow) {
	t.Helper()
	pools := dbxtest.SQLite(t)
	db := pools.Write
	if _, err := db.Exec("CREATE TABLE og_bodies(obj_id INTEGER PRIMARY KEY, body BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("WITH RECURSIVE x(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM x WHERE i<?) INSERT INTO og_bodies SELECT i, CASE WHEN i!=2 THEN CAST(i||zeroblob(1500) AS BLOB) END FROM x", n); err != nil {
		t.Fatal(err)
	}
	tx, err := pools.Read.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	headers := make([]HeaderRow, n)
	for i := range headers {
		id := int64((i*997)%n + 1)
		headers[i] = HeaderRow{ObjID: id, Object: Object{CanonicalID: fmt.Sprint(id)}}
	}
	return func(ctx context.Context, h []HeaderRow) ([]Object, error) { return attachBodies(ctx, tx, h) }, headers
}

func TestBodyLocality(t *testing.T) {
	read, h := bodyFixture(t, 1024)
	got, err := read(context.Background(), h)
	if err != nil || len(got) != len(h) {
		t.Fatalf("rows=%d err=%v", len(got), err)
	}
	for i, o := range got {
		id := (i*997)%len(h) + 1
		if o.CanonicalID != fmt.Sprint(id) || h[i].CanonicalID != o.CanonicalID || (id == 2 && o.Body != nil) || (id != 2 && (len(o.Body) < 1500 || string(o.Body[:len(o.Body)-1500]) != o.CanonicalID)) {
			t.Fatalf("bad position %d for %d", i, id)
		}
	}
	dup := append([]HeaderRow(nil), h...)
	for i := range dup {
		if dup[i].ObjID == snapshotBodyBatch+1 {
			dup[i].ObjID = snapshotBodyBatch
		}
	}
	if _, err := read(context.Background(), dup); !errors.Is(err, ErrMissingBody) {
		t.Fatalf("duplicate across batch boundary: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := read(ctx, h); !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "objectgraph sql: fetch bodies: ") {
		t.Fatal(err)
	}
	// Missing rows at the end of the last batch.
	h[10].ObjID = 9000
	h[11].ObjID = 10000
	if _, err := read(context.Background(), h); !errors.Is(err, ErrMissingBody) {
		t.Fatal(err)
	}
}

func BenchmarkBodyLocality(b *testing.B) {
	read, h := bodyFixture(b, 32768)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := read(context.Background(), h); err != nil {
			b.Fatal(err)
		}
	}
}

func TestBodyLocalityRejectsMissingMiddleAndDuplicate(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec("CREATE TABLE og_bodies(obj_id INTEGER PRIMARY KEY, body BLOB); INSERT INTO og_bodies(obj_id) VALUES (1),(3)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	h := []HeaderRow{{ObjID: 3}, {ObjID: 2, Object: Object{CanonicalID: "lost"}}, {ObjID: 1}}
	if got, err := attachBodies(context.Background(), tx, h); got != nil || !errors.Is(err, ErrMissingBody) || !strings.Contains(err.Error(), "lost") {
		t.Fatalf("missing middle key: %v", err)
	}
	if _, err := attachBodies(context.Background(), tx, []HeaderRow{{ObjID: 1}, {ObjID: 1}}); !errors.Is(err, ErrMissingBody) {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestBodyLocalityNoTemporarySort(t *testing.T) {
	db, _ := openSplitStore(t)
	for _, n := range []int{1, 3, snapshotBodyBatch - 1, snapshotBodyBatch} {
		ids := make([]any, n)
		for i := range ids {
			ids[i] = i + 1
		}
		plan := dbxplan.BodyByRowid(t, db, "og_bodies", bodiesByIDSQL(n), ids...)
		if strings.Contains(strings.ToUpper(plan), "TEMP B-TREE") {
			t.Fatalf("%d keys require temporary sort: %s", n, plan)
		}
	}
}

func TestBodyLocalityPinnedRowReuse(t *testing.T) {
	write, read := openTestDBs(t)
	const n = snapshotBodyBatch + 1
	if _, err := write.Exec("CREATE TABLE og_bodies(obj_id INTEGER PRIMARY KEY, body BLOB);"); err != nil {
		t.Fatal(err)
	}
	if _, err := write.Exec("WITH RECURSIVE x(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM x WHERE i<?) INSERT INTO og_bodies SELECT i, CAST('old' AS BLOB) FROM x", n); err != nil {
		t.Fatal(err)
	}
	tx, err := read.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRow("SELECT count(*) FROM og_bodies").Scan(&count); err != nil || count != n {
		t.Fatalf("pin %d %v", count, err)
	}
	writer, err := write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err := writer.Exec("DELETE FROM og_bodies WHERE obj_id=?", n); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec("INSERT INTO og_bodies VALUES (?,CAST('new' AS BLOB))", n); err != nil {
		t.Fatal(err)
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	h := make([]HeaderRow, n)
	for i := range h {
		h[i].ObjID = int64(n - i)
	}
	got, err := attachBodies(context.Background(), tx, h)
	if err != nil || len(got) != n || string(got[0].Body) != "old" {
		t.Fatalf("last batch escaped pinned transaction: %v", err)
	}
	var current string
	if err := write.QueryRow("SELECT body FROM og_bodies WHERE obj_id=?", n).Scan(&current); err != nil || current != "new" {
		t.Fatalf("replacement not committed: %v", err)
	}
}
