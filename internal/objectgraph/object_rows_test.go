package objectgraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

// P6a review P2: the channel index's initial and refresh reads combined an
// object/body from one snapshot with a rowid or header from another. The
// scoped row reads below return the object, its row id and its metadata field
// value from one row of one query. Ways they can fail, written before the
// code:
//
//	R1 the object and its row id come from different reads, or a missing row
//	   id reads as 0;
//	R2 equal updated_at rows at the window edge have no deterministic tie
//	   order (must be obj_id DESC);
//	R3 the metadata field value (or its NULL/missing state) disagrees with the
//	   object it is returned with;
//	R4 the read gate is not applied to a scoped read;
//	R5 duplicate or missing ids produce duplicate rows or a zero row id;
//	R6 a kind-scoped read returns a row of another kind with the same id.

func putScopedObject(t *testing.T, store *SQLStore, ctx context.Context, id string, kind ObjectKind, metadata map[string]any, body string, at time.Time) {
	t.Helper()
	meta, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	obj := Object{CanonicalID: id, ObjectKind: kind, OwnerID: "owner", ComputerID: "computer", VersionID: "v",
		ContentHash: "h-" + id, Body: []byte(body), Metadata: meta, CreatedAt: at, UpdatedAt: at}
	if err := store.PutObject(ctx, obj); err != nil {
		t.Fatalf("put %s: %v", id, err)
	}
}

func TestListObjectsByMetadataNewestWithRowIDOrdersTiesAndCarriesRowID(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(readDB)
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	const n = 6
	for i := 0; i < n; i++ {
		putTestObject(t, writer, fmt.Sprintf("ev-%02d", i), "choir.event",
			map[string]any{"channel_id": "system1:c1", "tag": "a"}, fmt.Sprintf(`{"note":"n%d"}`, i), at)
	}
	putTestObject(t, writer, "ev-other", "choir.event", map[string]any{"channel_id": "other", "tag": "a"}, `{"note":"other"}`, at.Add(time.Hour))
	putTestObject(t, writer, "ev-newer", "choir.event", map[string]any{"channel_id": "system1:c1", "tag": "a"}, `{"note":"newer"}`, at.Add(time.Minute))

	rows, err := reader.ListObjectsByMetadataNewestWithRowID(ctx, "choir.event", "$.channel_id", "system1:c1", n)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != n {
		t.Fatalf("rows = %d, want %d", len(rows), n)
	}
	// ev-newer is newest; ev-05..ev-02 are the highest row ids of the equal
	// updated_at group.
	wantIDs := []string{"ev-newer", "ev-05", "ev-04", "ev-03", "ev-02", "ev-01"}
	for i, row := range rows {
		if row.CanonicalID != wantIDs[i] {
			t.Fatalf("rows[%d] = %s, want %s", i, row.CanonicalID, wantIDs[i])
		}
		if row.ObjID <= 0 {
			t.Fatalf("%s: obj id %d", row.CanonicalID, row.ObjID)
		}
		if i > 0 && rows[i-1].ObjID <= row.ObjID {
			t.Fatalf("row ids not descending: %d then %d", rows[i-1].ObjID, row.ObjID)
		}
		var wantObjID int64
		if err := writeDB.QueryRow(`SELECT obj_id FROM og_objects WHERE canonical_id = ?`, row.CanonicalID).Scan(&wantObjID); err != nil {
			t.Fatal(err)
		}
		if row.ObjID != wantObjID {
			t.Fatalf("%s: row id %d, want %d from the same row", row.CanonicalID, row.ObjID, wantObjID)
		}
		if row.Body == nil {
			t.Fatalf("%s: body missing", row.CanonicalID)
		}
	}

	top, err := reader.ListObjectsByMetadataNewestWithRowID(ctx, "choir.event", "$.channel_id", "system1:c1", 2)
	if err != nil || len(top) != 2 || top[0].CanonicalID != "ev-newer" || top[1].CanonicalID != "ev-05" {
		t.Fatalf("limit 2 = %+v, %v", top, err)
	}
	// The JSON-path fallback uses the same explicit recency order.
	fallback, err := reader.ListObjectsByMetadataNewestWithRowID(ctx, "choir.event", "$.tag", "a", 3)
	if err != nil || len(fallback) != 3 || fallback[0].CanonicalID != "ev-other" || fallback[1].CanonicalID != "ev-newer" || fallback[2].CanonicalID != "ev-05" {
		t.Fatalf("fallback = %+v, %v", fallback, err)
	}
}

func TestGetObjectsByIDsWithMetadataFieldReadsRowIDAndValueTogether(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(readDB)
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		putTestObject(t, writer, fmt.Sprintf("ev-%02d", i), "choir.event",
			map[string]any{"channel_id": fmt.Sprintf("c%d", i%2), "tag": "x"}, fmt.Sprintf(`{"note":"n%d"}`, i), at)
	}
	putTestObject(t, writer, "ev-null", "choir.event", map[string]any{"tag": "x"}, `{"note":"null"}`, at)
	// Another kind with the same metadata value must not be returned for
	// choir.event.
	putScopedObject(t, writer, WithWriter(ctx, WriterTexture), "doc-01", "choir.texture_document",
		map[string]any{"channel_id": "c1", "tag": "x"}, `{"note":"not an event"}`, at)

	rows, err := reader.GetObjectsByIDsWithMetadataField(ctx, "choir.event", "$.channel_id",
		[]string{"ev-03", "missing", "ev-01", "ev-null", "doc-01", "ev-01"})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"ev-01", "ev-03", "ev-null"}
	if len(rows) != len(wantIDs) {
		t.Fatalf("rows = %d, want %d: %+v", len(rows), len(wantIDs), rows)
	}
	for i, row := range rows {
		if row.CanonicalID != wantIDs[i] {
			t.Fatalf("rows[%d] = %s, want %s", i, row.CanonicalID, wantIDs[i])
		}
		if row.ObjID <= 0 {
			t.Fatalf("%s: obj id %d", row.CanonicalID, row.ObjID)
		}
		var wantObjID int64
		if err := writeDB.QueryRow(`SELECT obj_id FROM og_objects WHERE canonical_id = ? AND object_kind = ?`, row.CanonicalID, "choir.event").Scan(&wantObjID); err != nil {
			t.Fatal(err)
		}
		if row.ObjID != wantObjID {
			t.Fatalf("%s: row id %d, want %d", row.CanonicalID, row.ObjID, wantObjID)
		}
	}
	if rows[0].Field != "c1" || !rows[0].HasField || rows[1].Field != "c1" || !rows[1].HasField {
		t.Fatalf("channel values = %+v", rows[:2])
	}
	if rows[2].HasField || rows[2].Field != "" {
		t.Fatalf("missing field = %+v, want no value", rows[2])
	}
	// JSON-path fallback carries the field in the same row.
	tagged, err := reader.GetObjectsByIDsWithMetadataField(ctx, "choir.event", "$.tag", []string{"ev-00", "ev-02"})
	if err != nil || len(tagged) != 2 || tagged[0].Field != "x" || !tagged[0].HasField || tagged[1].Field != "x" || !tagged[1].HasField {
		t.Fatalf("fallback = %+v, %v", tagged, err)
	}
}

func TestScopedObjectRowReadsApplyReaderGate(t *testing.T) {
	readerMode(t, WriterGateObserve)
	writerMode(t, WriterGateObserve)
	pkg := "p6ascopedrows"
	k := pkgKind(pkg, "note")
	if err := RegisterPackageKind(pkg, k); err != nil {
		t.Fatal(err)
	}
	st := NewSQLStore(openTestDB(t))
	ctx := context.Background()
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	obj := storedObject(t, k.Kind, "note-1")
	if err := st.PutObject(WithWriter(ctx, Writer("desk:"+pkg)), obj); err != nil {
		t.Fatalf("seed package object: %v", err)
	}
	ownerCtx := WithReader(ctx, WriterOwner)
	if rows, err := st.ListObjectsByMetadataNewestWithRowID(ownerCtx, string(k.Kind), "$.key", "note-1", 10); err != nil || len(rows) != 1 || rows[0].CanonicalID != obj.CanonicalID {
		t.Fatalf("owner metadata read = %+v, %v", rows, err)
	}
	if rows, err := st.GetObjectsByIDsWithMetadataField(ownerCtx, string(k.Kind), "$.key", []string{obj.CanonicalID}); err != nil || len(rows) != 1 || rows[0].Field != "note-1" || !rows[0].HasField {
		t.Fatalf("owner id read = %+v, %v", rows, err)
	}
	reads := map[string]func(context.Context) error{
		"metadata newest with row id": func(c context.Context) error {
			_, err := st.ListObjectsByMetadataNewestWithRowID(c, string(k.Kind), "$.key", "note-1", 10)
			return err
		},
		"ids with metadata field": func(c context.Context) error {
			_, err := st.GetObjectsByIDsWithMetadataField(c, string(k.Kind), "$.key", []string{obj.CanonicalID})
			return err
		},
	}
	for name, read := range reads {
		for who, c := range map[string]context.Context{
			"another desk": WithReader(ctx, WriterManagement),
			"the kernel":   WithReader(ctx, WriterKernel),
			"undeclared":   ctx,
		} {
			if err := read(c); !errors.Is(err, ErrWrongReader) && !errors.Is(err, ErrUndeclaredReader) {
				t.Errorf("%s by %s: err = %v, want a refusal", name, who, err)
			}
		}
	}
}
