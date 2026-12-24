package platform

// Failure list for the review of the corpusd Postgres-scan change, written
// before the fixes:
//
//   F1  The primary-key backfill page is a prepared statement whose generic
//       plan walks the whole kind index and sorts it (43.5 s and a 391 MB
//       spill per 1,000-row page on Node B). The page must seek og_objects_pkey
//       in id order under both force_generic_plan and force_custom_plan; the
//       old text fails that plan on a table with enough rows and statistics.
//   F2  ensureLookupKeys clears every live flag on entry, so a retry after a
//       later migration step fails switches live lookups off and redoes
//       completed fields. A retry must keep live flags and do only unfinished
//       work.
//   F3  The backfill page takes FOR SHARE on every row, dirtying every heap
//       page (up to 2.4 GB of WAL). Pages must be read without locks; only
//       rows whose key is missing or wrong are locked and re-read, in
//       primary-key order, in short transactions. A writer racing between
//       the page read and the repair lock must still leave the key of its new
//       metadata, and a matching row must not block a concurrent writer.
//   F4  DeleteObject deletes the object and its lookup key in two separate
//       commits; a key lock held in between leaves a live object without its
//       key. Both deletes must commit in one transaction.
//   F5  JSON values whose Go key form differs from PostgreSQL's text form
//       (1e2, a formatted object, a string holding NUL) get a key that does
//       not match a lookup before/during/after backfill, or an unreadable
//       value. The Go and SQL forms must agree, and NUL must be refused in
//       both.
//   F6  A storyMark error in runVectorPass returns before the capture sweep,
//       so captures that are no longer public keep their vectors. The capture
//       sweep must still run.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// explainCorpus plans query with args on the graph database as a custom or
// generic prepared statement.
func explainCorpus(t *testing.T, store *Store, query string, generic bool, args ...any) string {
	t.Helper()
	ctx := context.Background()
	conn, err := store.corpus().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	defer func() {
		_, _ = conn.ExecContext(ctx, `DEALLOCATE q`)
		_, _ = conn.ExecContext(ctx, `RESET plan_cache_mode`)
	}()
	mode := "force_custom_plan"
	if generic {
		mode = "force_generic_plan"
	}
	if _, err := conn.ExecContext(ctx, `SET plan_cache_mode = `+mode); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `PREPARE q AS `+dbx.Rebind(query)); err != nil {
		t.Fatalf("prepare %q: %v", query, err)
	}
	literals := make([]string, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case string:
			literals[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
		default:
			literals[i] = fmt.Sprint(v)
		}
	}
	rows, err := conn.QueryContext(ctx, `EXPLAIN EXECUTE q(`+strings.Join(literals, ", ")+`)`)
	if err != nil {
		t.Fatalf("explain %q: %v", query, err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plan.String()
}

func TestLookupKeyBackfillPageUsesPrimaryKeyUnderGenericAndCustomPlan(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	db := store.corpus()
	ctx := context.Background()

	// Enough rows and many kinds that ANALYZE makes the old text's
	// `object_kind = $4` pick idx_og_objects_kind_owner and sort the kind,
	// as Node B's generic prepared plan did.
	if _, err := db.ExecContext(ctx, `INSERT INTO og_objects
		(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.noise_' || (i%1000)::text || ':test:' || lpad(i::text, 9, '0'),
		       'choir.noise_' || (i%1000)::text, 'owner-a', '', '', 'h', NULL, '', 0, '{}', now(), now(), false, ''
		FROM generate_series(0, 54999) i`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO og_objects
		(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.publication:test:' || lpad((i*11)::text, 9, '0'),
		       'choir.publication', 'owner-a', '', '', 'h', NULL, '', 0, '{}', now(), now(), false, ''
		FROM generate_series(0, 4999) i`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `ANALYZE og_objects`); err != nil {
		t.Fatal(err)
	}

	oldArgs := []any{"obj:choir.publication:", "obj:choir.publication;", "obj:choir.publication:", "choir.publication", 1000}
	newArgs := []any{"choir.publication", "obj:choir.publication:", "obj:choir.publication;", "obj:choir.publication:", 1000}
	oldSQL := `SELECT canonical_id, metadata FROM og_objects
		WHERE canonical_id >= ? AND canonical_id < ? AND canonical_id > ? AND object_kind = ?
		ORDER BY canonical_id LIMIT ? FOR SHARE`
	badPlan := func(plan string) bool {
		return strings.Contains(plan, "Seq Scan") ||
			strings.Contains(plan, "Sort") ||
			strings.Contains(plan, "idx_og_objects_kind_owner") ||
			!strings.Contains(plan, "og_objects_pkey")
	}

	for _, generic := range []bool{true, false} {
		plan := explainCorpus(t, store, lookupKeyBackfillPageSQL, generic, newArgs...)
		if badPlan(plan) {
			t.Fatalf("backfill page plan (generic=%v) is not a primary-key walk:\n%s", generic, plan)
		}
	}
	oldGeneric := explainCorpus(t, store, oldSQL, true, oldArgs...)
	if !badPlan(oldGeneric) {
		t.Fatalf("fixture does not make the old backfill text choose the wrong generic plan; old plan:\n%s", oldGeneric)
	}
}

func TestEnsureLookupKeysRetryKeepsLiveFlagsAndSkipsCompletedFields(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 6; i++ {
		putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("retry-%d", i), now.Add(time.Duration(i)*time.Minute), map[string]any{
			"publication_id": fmt.Sprintf("pub-retry-%d", i),
			"source_doc_id":  fmt.Sprintf("doc-retry-%d", i),
			"merged_into":    fmt.Sprintf("pub-surv-%d", i%2),
		})
	}
	if _, err := store.corpus().ExecContext(ctx, `DELETE FROM og_lookup_field_keys`); err != nil {
		t.Fatal(err)
	}
	store.retrievalState.lookupKeyLive.Store(false)
	store.clearExtraLookupKeysLive()

	oldBatch, oldHook := lookupKeyBackfillBatch, lookupKeyBackfillAfterBatch
	t.Cleanup(func() { lookupKeyBackfillBatch, lookupKeyBackfillAfterBatch = oldBatch, oldHook })
	lookupKeyBackfillBatch = 2
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	lookupKeyBackfillAfterBatch = func(kind, field string) {
		if kind == "choir.publication" && field == "merged_into" {
			cancel()
		}
	}
	if err := store.ensureLookupKeys(runCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("first ensureLookupKeys err = %v, want context.Canceled", err)
	}
	if !store.retrievalState.lookupKeyLive.Load() {
		t.Fatal("primary live flag was cleared by a later failed step")
	}
	if !store.lookupKeyLiveFor("choir.publication", "source_doc_id") {
		t.Fatal("completed source_doc_id field lost its live flag after a later failure")
	}
	if store.lookupKeyLiveFor("choir.publication", "merged_into") {
		t.Fatal("unfinished merged_into was marked live")
	}

	seen := map[string]bool{}
	lookupKeyBackfillAfterBatch = func(kind, field string) {
		seen[field] = true
		if !store.retrievalState.lookupKeyLive.Load() {
			t.Errorf("primary live flag was cleared during retry at (%s, %s)", kind, field)
		}
		if !store.lookupKeyLiveFor("choir.publication", "source_doc_id") {
			t.Errorf("source_doc_id live flag was cleared during retry at (%s, %s)", kind, field)
		}
	}
	if err := store.ensureLookupKeys(ctx); err != nil {
		t.Fatalf("retry ensureLookupKeys: %v", err)
	}
	if seen["publication_id"] || seen["source_doc_id"] {
		t.Fatalf("retry redid completed backfill steps: %v", seen)
	}
	if !seen["merged_into"] {
		t.Fatalf("retry did not finish merged_into: %v", seen)
	}
	if !store.allLookupKeysLive() {
		t.Fatal("all lookup keys are not live after the retry")
	}
}

func TestLookupBackfillDoesNotLockRowsWhoseKeysMatch(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	var target objectgraph.Object
	for i := 0; i < 4; i++ {
		o := putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("nolock-%d", i), now.Add(time.Duration(i)*time.Minute), map[string]any{
			"publication_id": fmt.Sprintf("pub-nolock-%d", i),
			"source_doc_id":  fmt.Sprintf("doc-nolock-%d", i),
		})
		if i == 2 {
			target = o
		}
	}
	// Force the extra fields to run again; their key rows already match.
	store.clearExtraLookupKeysLive()

	conn, err := store.corpus().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE og_objects SET metadata = metadata WHERE canonical_id = ?`, target.CanonicalID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- store.ensureLookupKeys(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ensureLookupKeys: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backfill blocked on a row whose key already matched; it still locks good rows")
	}
	if !store.allLookupKeysLive() {
		t.Fatal("keys are not live after the matching-row backfill")
	}
}

func TestLookupBackfillReReadsUnderLockWhenWriterRaces(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	p1 := putTestObject(t, og, "choir.publication", "paper-owner", "", "race-1", now, map[string]any{
		"publication_id": "pub-race-1",
		"source_doc_id":  "doc-old",
	})
	if _, err := store.corpus().ExecContext(ctx, `DELETE FROM og_lookup_field_keys`); err != nil {
		t.Fatal(err)
	}
	store.clearExtraLookupKeysLive()

	oldHook := lookupKeyBackfillBeforeRepair
	t.Cleanup(func() { lookupKeyBackfillBeforeRepair = oldHook })
	reached := make(chan struct{})
	release := make(chan struct{})
	var once, releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	lookupKeyBackfillBeforeRepair = func(kind, field string) {
		if kind == "choir.publication" && field == "source_doc_id" {
			once.Do(func() {
				close(reached)
				<-release
			})
		}
	}
	done := make(chan error, 1)
	go func() { done <- store.ensureLookupKeys(ctx) }()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("backfill did not reach its scan-before-repair point")
	}

	// The writer commits new metadata and its key while the backfill's page no
	// longer holds a lock. The repair scan already called this row a candidate
	// (missing under its old metadata); it must re-read under its lock rather
	// than write the old key over the writer's row.
	raw, _ := json.Marshal(map[string]any{"publication_id": "pub-race-1", "source_doc_id": "doc-new"})
	p1.Metadata = raw
	p1.UpdatedAt = now.Add(time.Minute)
	if err := og.PutObject(ctx, p1); err != nil {
		t.Fatalf("racing writer did not commit: %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ensureLookupKeys: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backfill did not finish after the race")
	}

	rows, err := store.corpus().QueryContext(ctx, `SELECT lookup_key FROM og_lookup_field_keys WHERE canonical_id = ? AND object_kind = 'choir.publication' AND lookup_field = 'source_doc_id'`, p1.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	rows.Close()
	if strings.Join(keys, ",") != "doc-new" {
		t.Fatalf("field key rows after the raced backfill = %v, want [doc-new]", keys)
	}
	if list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "doc-new", 10); err != nil || len(list) != 1 || list[0].CanonicalID != p1.CanonicalID {
		t.Fatalf("lookup doc-new after the race = %v %v, want %s", ids(list), err, p1.CanonicalID)
	}
	if list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "doc-old", 10); err != nil || len(list) != 0 {
		t.Fatalf("lookup doc-old after the race = %v %v, want none", ids(list), err)
	}
}

func TestDeleteObjectCommitsObjectAndLookupKeyTogether(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	obj := putTestObject(t, og, "choir.publication", "paper-owner", "", "del-atomic", now, map[string]any{
		"publication_id": "pub-del-atomic",
		"source_doc_id":  "doc-del-atomic",
	})

	lockConn, err := store.corpus().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockConn.Close()
	tx, err := lockConn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var held string
	if err := tx.QueryRowContext(ctx, `SELECT lookup_key FROM og_lookup_keys WHERE canonical_id = ? LIMIT 1 FOR UPDATE`, obj.CanonicalID).Scan(&held); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- og.DeleteObject(ctx, obj.CanonicalID) }()

	obsConn, err := store.corpus().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer obsConn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		if err := obsConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("DeleteObject never reached its lookup key delete")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var objCount, keyCount int
	if err := obsConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE canonical_id = ?`, obj.CanonicalID).Scan(&objCount); err != nil {
		t.Fatal(err)
	}
	if err := obsConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_lookup_keys WHERE canonical_id = ?`, obj.CanonicalID).Scan(&keyCount); err != nil {
		t.Fatal(err)
	}
	if objCount != 1 || keyCount != 1 {
		t.Fatalf("mid-delete object/key counts = %d/%d, want 1/1; the object and key deletes committed separately", objCount, keyCount)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("DeleteObject: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DeleteObject did not finish after the key lock released")
	}
	if err := obsConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE canonical_id = ?`, obj.CanonicalID).Scan(&objCount); err != nil {
		t.Fatal(err)
	}
	if err := obsConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_lookup_keys WHERE canonical_id = ?`, obj.CanonicalID).Scan(&keyCount); err != nil {
		t.Fatal(err)
	}
	if objCount != 0 || keyCount != 0 {
		t.Fatalf("after DeleteObject object/key counts = %d/%d, want 0/0", objCount, keyCount)
	}
}

func TestLookupKeyJSONFormsAgreeWithPostgresText(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	rawObj := func(suffix, metadata string) objectgraph.Object {
		id, err := objectgraph.BuildCanonicalID("choir.publication", "paper-owner", suffix)
		if err != nil {
			t.Fatal(err)
		}
		return objectgraph.Object{
			CanonicalID: id, ObjectKind: "choir.publication", OwnerID: "paper-owner",
			ContentHash: "h-" + suffix, Metadata: []byte(metadata), CreatedAt: now, UpdatedAt: now,
		}
	}
	exp := rawObj("json-exp", `{"publication_id":"pub-json-exp","source_doc_id":1e2}`)
	obj := rawObj("json-obj", `{"publication_id":"pub-json-obj","source_doc_id":{"a":1}}`)
	space := rawObj("json-space", `{"publication_id":"pub-json-space","source_doc_id":{ "a" : 1 }}`)
	for _, o := range []objectgraph.Object{exp, obj, space} {
		if err := og.PutObject(ctx, o); err != nil {
			t.Fatalf("PutObject %s: %v", o.CanonicalID, err)
		}
	}
	nul := rawObj("json-nul", `{"publication_id":"pub-json-nul","source_doc_id":"a\u0000b"}`)
	if err := og.PutObject(ctx, nul); err == nil {
		t.Fatal("write of a NUL lookup value was accepted; PostgreSQL text cannot hold it")
	}
	if _, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "a\x00b", 10); err == nil {
		t.Fatal("lookup value holding NUL was not refused")
	}

	// Simulate before the extra-field backfill: lookups use the SQL JSON
	// comparison, then after ensureLookupKeys they seek the field keys.
	if _, err := store.corpus().ExecContext(ctx, `DELETE FROM og_lookup_field_keys`); err != nil {
		t.Fatal(err)
	}
	store.clearExtraLookupKeysLive()

	check := func(field, value, wantShape string, want objectgraph.Object) {
		t.Helper()
		_, _, shape, none, err := og.metadataPredicate(ctx, "choir.publication", "$."+field, value)
		if err != nil || none || shape != wantShape {
			t.Fatalf("%s=%q: shape=%q none=%v err=%v, want %q", field, value, shape, none, err, wantShape)
		}
		list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$."+field, value, 10)
		if err != nil || len(list) != 1 || list[0].CanonicalID != want.CanonicalID {
			t.Fatalf("%s=%q: got %v %v, want %s", field, value, ids(list), err, want.CanonicalID)
		}
	}
	check("source_doc_id", "1e2", "json_scan", exp)
	check("source_doc_id", `{"a":1}`, "json_scan", obj)
	check("source_doc_id", `{ "a" : 1 }`, "json_scan", space)
	if list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "100", 10); err != nil || len(list) != 0 {
		t.Fatalf("jsonb-normalized 100 matched before backfill: %v %v", ids(list), err)
	}

	if err := store.ensureLookupKeys(ctx); err != nil {
		t.Fatalf("ensureLookupKeys: %v", err)
	}
	if !store.allLookupKeysLive() {
		t.Fatal("keys are not live after backfill")
	}
	check("source_doc_id", "1e2", "lookup_key", exp)
	check("source_doc_id", `{"a":1}`, "lookup_key", obj)
	check("source_doc_id", `{ "a" : 1 }`, "lookup_key", space)
	if list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "100", 10); err != nil || len(list) != 0 {
		t.Fatalf("jsonb-normalized 100 matched after backfill: %v %v", ids(list), err)
	}
	for _, o := range []objectgraph.Object{exp, obj, space} {
		keys, err := objectLookupKeys("choir.publication", o.Metadata)
		if err != nil {
			t.Fatalf("objectLookupKeys %s: %v", o.CanonicalID, err)
		}
		var sqlText string
		if err := store.corpus().QueryRowContext(ctx, `SELECT (?::json #>> ?::text[])`, string(o.Metadata), jsonPathArg("$.source_doc_id")).Scan(&sqlText); err != nil {
			t.Fatal(err)
		}
		if keys["source_doc_id"] != sqlText {
			t.Fatalf("Go key %q != Postgres json text %q for %s", keys["source_doc_id"], sqlText, o.CanonicalID)
		}
	}
}

func TestStoryMarkErrorStillRunsCaptureSweep(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO vec_captures (capture_id, owner_id, computer_id, text_sha, day, model, embedding, refused, embedded_on)
		VALUES ('missing-capture', 'o1', 'c1', 'sha', CURRENT_DATE, 'm', NULL, '', CURRENT_DATE)`); err != nil {
		t.Fatal(err)
	}
	oldHook := vectorStoryMark
	t.Cleanup(func() { vectorStoryMark = oldHook })
	vectorStoryMark = func(*Service, context.Context) (storyMarkT, error) {
		return storyMarkT{}, errors.New("story mark failed")
	}
	_, err := f.svc.RunVectorPass(ctx)
	if err == nil || !strings.Contains(err.Error(), "story mark failed") {
		t.Fatalf("RunVectorPass error = %v, want the story mark error", err)
	}
	if got := f.count(t, "vec_captures"); got != 0 {
		t.Fatalf("capture sweep was skipped on a story mark error: vec_captures has %d rows, want 0", got)
	}
}
