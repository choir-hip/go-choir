package objectgraph

// Failures: stale frames overwrite new bytes, SQL JSON kinds lose readability,
// or legacy TEXT changes witness type during a pass.
import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestBodyCompactionGuardAndExclusions(t *testing.T) {
	ctx := t.Context()
	db, _ := openSplitStore(t)
	raw := `{"value":"` + string(bytes.Repeat([]byte("a"), 1024)) + `"}`
	put := func(id string, kind ObjectKind) int64 {
		return writeObj(t, db, splitObj(id, kind, "o", raw, "{}", time.Unix(1, 0)))
	}
	excluded := []ObjectKind{commitmentRecordKind, "choir.event", "choir.run", "choir.run_acceptance", "choir.worker_update", "choir.lease", "choir.decision_record", "choir.package_install", legacyPackageInstallKind}
	for _, k := range excluded {
		put(string(k), k)
	}
	check := func() {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM og_bodies WHERE body=?", []byte(raw)).Scan(&n); err != nil || n != 9 {
			t.Fatalf("plain SQL JSON rows %d: %v", n, err)
		}
	}
	check()
	id := put("stale", "choir.texture_revision")
	textID := put("text", "choir.texture_revision")
	for key, value := range map[int64]any{id: []byte(raw), textID: raw} {
		if _, err := db.Exec("UPDATE og_bodies SET body=? WHERE obj_id=?", value, key); err != nil {
			t.Fatal(err)
		}
	}
	kinds, err := BodyCompactionKinds(ctx, db)
	if err != nil || len(kinds) != 1 || kinds[0] != "choir.texture_revision" {
		t.Fatalf("eligible kinds = %v, err = %v; want [choir.texture_revision]", kinds, err)
	}
	for _, k := range excluded {
		ep, err := scanBodyPage(ctx, db, k, "")
		if err != nil || len(ep.rows) != 0 {
			t.Fatalf("excluded kind %s returned %d candidates: %v", k, len(ep.rows), err)
		}
	}
	page, err := scanBodyPage(ctx, db, "choir.texture_revision", "")
	if err != nil || len(page.rows) != 1 {
		t.Fatalf("candidates %d: %v", len(page.rows), err)
	}
	page.rows[0].frame, _, err = EncodeBodyForKind(page.rows[0].kind, page.rows[0].raw)
	if err != nil {
		t.Fatal(err)
	}
	newer := []byte(`{"new":true}`)
	if _, err := db.Exec("UPDATE og_bodies SET body=? WHERE obj_id=?", newer, id); err != nil {
		t.Fatal(err)
	}
	stats, err := applyBodyBatch(ctx, db, page.rows)
	if err != nil || stats.Rows != 0 {
		t.Fatalf("stale update %+v: %v", stats, err)
	}
	var got []byte
	if err := db.QueryRow("SELECT body FROM og_bodies WHERE obj_id=?", id).Scan(&got); err != nil || !bytes.Equal(got, newer) {
		t.Fatalf("new value lost: %v", err)
	}
	check()
}

func TestBodyPreparedUpsert(t *testing.T) {
	db, s := openSplitStore(t)
	ctx := WithReader(t.Context(), WriterTexture)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	header, err := tx.PrepareContext(ctx, ObjectHeaderUpsertSQL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := tx.PrepareContext(ctx, ObjectBodyUpsertSQL)
	if err != nil {
		t.Fatal(err)
	}
	obj := splitObj("prepared", "choir.texture_revision", "o", "{}", "{}", time.Unix(1, 0))
	if _, err := WriteObjectStmts(ctx, header, body, obj); err != nil {
		t.Fatal(err)
	}
	obj.Body = bytes.Repeat([]byte(" "), 1024)
	obj.Body = append(obj.Body, '{', '}')
	obj.ContentHash = ContentHash(obj.ObjectKind, obj.Body, obj.Metadata)
	id, err := WriteObjectStmts(ctx, header, body, obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := db.QueryRow("SELECT body FROM og_bodies WHERE obj_id=?", id).Scan(&raw); err != nil || !IsZstdBody(raw) {
		t.Fatalf("prepared write: %v", err)
	}
	got, err := s.GetObject(ctx, obj.CanonicalID)
	if err != nil || !bytes.Equal(got.Body, obj.Body) || got.ContentHash != obj.ContentHash {
		t.Fatalf("prepared read: %v", err)
	}
}

func TestBodyCompactionIndexSeeks(t *testing.T) {
	db, _ := openSplitStore(t)
	check := func(query, bounds string, args ...any) {
		t.Helper()
		rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "\n"
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		t.Log(plan)
		if !strings.Contains(plan, "SEARCH") || !strings.Contains(plan, "idx_og_objects_kind_id "+bounds) || strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("expected indexed seek: %s", plan)
		}
	}
	check(nextBodyKindSQL, "(object_kind>?)", "choir.event")
	check(scanBodyPageSQL, "(object_kind=? AND canonical_id>?)", maxDecodedBody, "choir.texture_revision", "cursor")
}
