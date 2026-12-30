package objectgraph

// Failure list for minimal unfiltered (len(kinds) > 0 && keep == nil) single-pass
// rowid-batch snapshot candidate (written before the code; problem record
// docs/problems/wm-six-kind-snapshot-unfiltered-temp-sorter-2026-12-30.md, claim
// 20261230T0403Z-k23-unfiltered-rowid-join-snapshot):
//   - SU1 (Plan elimination — base SQL control vs 256-placeholder populated plans):
//     Base snapshotHeadersSQL(6) is verified as control to plan USE TEMP B-TREE
//     FOR ORDER BY; candidate Step 1 (snapshotKindObjIDsSQL) and Step 2
//     (snapshotObjectsByIDSQL(snapshotFetchBatch), actual 256 placeholders) must
//     plan COVERING INDEX idx_og_objects_kind_owner_computer and INTEGER PRIMARY
//     KEY (rowid=?) LEFT-JOIN with zero USE TEMP B-TREE on BOTH empty and
//     populated+ANALYZE databases.
//   - SU2 (Multi-batch >512 scrambled rows parity & order): Across >512
//     scrambled-hash rows spanning 3+ snapshotFetchBatch (256) batches and all
//     6 WM kinds (plus noise kinds, other owners, other computers), output
//     diverges in order or any Object field (including SQL NULL body, empty
//     X'' blob body, non-empty body, tombstones, metadata, timestamps).
//   - SU3 (Kind duplicates, unsorted kinds, empty results): Duplicate/unsorted
//     kinds return duplicate rows or error; empty scopes fail or allocate.
//   - SU4 (Concurrent writes after ID selection — single ReadOnly tx isolation):
//     INSERT, UPDATE, and DELETE committed on writeDB AFTER covering-index ID
//     selection and BEFORE the rowid-batch fetch leak into the in-flight snapshot
//     or cause ErrMissingBody/count mismatch.
//   - SU5 (Joined-path failure timing semantics & redaction):
//     (a) Missing og_bodies row in batch 2 returns ErrMissingBody with
//     phase=body_fetch, err_kind=missing_body, full IDsSelected=600, exact
//     partial joined HeadersScanned/HeadersKept/HeadersTombstone/BodiesFetched/
//     BodyBytes/BodyBatches, CanonSort=0, and zero sensitive/SQL leaks;
//     (b) Pre-query cancellation attributes phase=header_query (not header_iter);
//     (c) Cancellation after ID selection attributes phase=body_fetch with full
//     IDsSelected=600 and BodiesFetched=0;
//     (d) Cancellation before and after canonical sort attributes
//     phase=canon_sort with full IDsSelected/BodiesFetched and separate
//     CanonSort duration; ST1-ST7 and keep!=nil / len(kinds)==0 stay intact.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
)

var testUnfilteredWMKinds = []ObjectKind{
	"choir.wm_entity",
	"choir.wm_source",
	"choir.wm_event",
	"choir.wm_backing",
	"choir.wm_citation",
	"choir.wm_settlement",
}

func referenceUnfilteredSnapshotOracle(t *testing.T, ctx context.Context, db *sql.DB, ownerID, computerID string, kinds []ObjectKind) []Object {
	t.Helper()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("oracle begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	args := []any{ownerID, computerID}
	for _, k := range kinds {
		args = append(args, string(k))
	}
	rows, err := tx.QueryContext(ctx, snapshotHeadersSQL(len(kinds)), args...)
	if err != nil {
		t.Fatalf("oracle query: %v", err)
	}
	var kept []HeaderRow
	for rows.Next() {
		h, err := scanHeader(rows)
		if err != nil {
			rows.Close()
			t.Fatalf("oracle scan: %v", err)
		}
		kept = append(kept, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("oracle rows err: %v", err)
	}
	rows.Close()
	if len(kept) == 0 {
		return nil
	}
	objs, err := attachBodies(ctx, tx, kept)
	if err != nil {
		t.Fatalf("oracle attachBodies: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("oracle commit: %v", err)
	}
	return objs
}

func assertUnfilteredObjectParity(t *testing.T, label string, got, want []Object) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: len = %d, want %d", label, len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.CanonicalID != w.CanonicalID ||
			g.ObjectKind != w.ObjectKind ||
			g.OwnerID != w.OwnerID ||
			g.ComputerID != w.ComputerID ||
			g.VersionID != w.VersionID ||
			g.ContentHash != w.ContentHash ||
			g.Tombstone != w.Tombstone ||
			g.SupersededBy != w.SupersededBy ||
			!g.CreatedAt.Equal(w.CreatedAt) ||
			!g.UpdatedAt.Equal(w.UpdatedAt) ||
			!bytes.Equal(g.Metadata, w.Metadata) ||
			(g.Body == nil) != (w.Body == nil) ||
			!bytes.Equal(g.Body, w.Body) {
			t.Fatalf("%s: mismatch at %d:\n got=%+v (bodyNil=%t)\nwant=%+v (bodyNil=%t)",
				label, i, g, g.Body == nil, w, w.Body == nil)
		}
		if i > 0 && got[i-1].CanonicalID >= g.CanonicalID {
			t.Fatalf("%s: out of canonical order at %d: %q >= %q", label, i, got[i-1].CanonicalID, g.CanonicalID)
		}
	}
}

func seedMultiBatchScrambledFixture(t *testing.T, ctx context.Context, writeDB *sql.DB, writer *SQLStore, owner, comp string, wmRows int) {
	t.Helper()
	baseTime := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	batch := make([]Object, 0, wmRows+30)
	for i := 0; i < wmRows; i++ {
		kind := testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)]
		id, err := BuildCanonicalID(kind, owner, StableSuffixFromKey(fmt.Sprintf("mb:%s:%05d", kind, i)))
		if err != nil {
			t.Fatalf("BuildCanonicalID: %v", err)
		}
		var body []byte
		switch i % 5 {
		case 0:
			body = nil // SQL NULL set below
		case 1:
			body = []byte{} // empty non-nil blob
		default:
			body = []byte(fmt.Sprintf(`{"kind":%q,"i":%d}`, kind, i))
		}
		batch = append(batch, Object{
			CanonicalID: id,
			ObjectKind:  kind,
			OwnerID:     owner,
			ComputerID:  comp,
			VersionID:   fmt.Sprintf("v-%05d", i),
			ContentHash: SHA256(body),
			Body:        body,
			Metadata:    json.RawMessage(fmt.Sprintf(`{"i":%d,"tomb":%t}`, i, i%11 == 0)),
			CreatedAt:   baseTime.Add(time.Duration(i) * time.Second),
			UpdatedAt:   baseTime.Add(time.Duration(i) * time.Second),
			Tombstone:   i%11 == 0,
		})
	}
	// Interleaved noise: unrequested kind, other owner, other computer.
	for i := 0; i < 10; i++ {
		idN, _ := BuildCanonicalID("choir.event", owner, StableSuffixFromKey(fmt.Sprintf("noise:%d", i)))
		idO, _ := BuildCanonicalID(testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)], "other-owner", StableSuffixFromKey(fmt.Sprintf("oo:%d", i)))
		idC, _ := BuildCanonicalID(testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)], owner, StableSuffixFromKey(fmt.Sprintf("oc:%d", i)))
		for _, o := range []Object{
			{CanonicalID: idN, ObjectKind: "choir.event", OwnerID: owner, ComputerID: comp, ContentHash: SHA256([]byte("n")), Body: []byte("n"), Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime},
			{CanonicalID: idO, ObjectKind: testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)], OwnerID: "other-owner", ComputerID: comp, ContentHash: SHA256([]byte("o")), Body: []byte("o"), Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime},
			{CanonicalID: idC, ObjectKind: testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)], OwnerID: owner, ComputerID: "other-comp", ContentHash: SHA256([]byte("c")), Body: []byte("c"), Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime},
		} {
			batch = append(batch, o)
		}
	}
	if err := writer.PutBatch(WithWriter(ctx, WriterKernel), Batch{Objects: batch}); err != nil {
		t.Fatalf("PutBatch multi-batch fixture: %v", err)
	}
	// Explicitly write SQL NULL body on every 5th row (i%5==0) and empty BLOB
	// X'' on i%5==1 so the fixture exercises SQL NULL vs empty []byte{} vs
	// non-empty body vs missing og_bodies row (ErrMissingBody).
	if _, err := writeDB.ExecContext(ctx, `
		UPDATE og_bodies SET body = NULL
		WHERE obj_id IN (
			SELECT obj_id FROM og_objects WHERE owner_id = ? AND computer_id = ? AND (version_id LIKE 'v-%0' OR version_id LIKE 'v-%5')
		)`, owner, comp); err != nil {
		t.Fatalf("set SQL NULL bodies: %v", err)
	}
	if _, err := writeDB.ExecContext(ctx, `
		UPDATE og_bodies SET body = X''
		WHERE obj_id IN (
			SELECT obj_id FROM og_objects WHERE owner_id = ? AND computer_id = ? AND (version_id LIKE 'v-%1' OR version_id LIKE 'v-%6')
		)`, owner, comp); err != nil {
		t.Fatalf("set empty blob bodies: %v", err)
	}
}

func TestReadObjectSnapshotUnfilteredPlanNoTempSorter(t *testing.T) {
	checkPlans := func(t *testing.T, db *sql.DB, owner, comp string, ids256 []any) {
		t.Helper()
		// Honest in-tree base SQL control: verify original 6-kind snapshotHeadersSQL(6)
		// plans USE TEMP B-TREE FOR ORDER BY on this exact schema.
		baseArgs := []any{owner, comp, "choir.wm_entity", "choir.wm_source", "choir.wm_event", "choir.wm_backing", "choir.wm_citation", "choir.wm_settlement"}
		basePlan := dbxplan.HeaderOnly(t, db, "", snapshotHeadersSQL(6), baseArgs...)
		if !strings.Contains(basePlan, "USE TEMP B-TREE") {
			t.Fatalf("SU1 control: expected base snapshotHeadersSQL(6) to show USE TEMP B-TREE, got:\n%s", basePlan)
		}
		t.Log("base_control:", basePlan)

		// Candidate Step 1: covering-index obj_id scan (no og_bodies, no temp B-tree).
		planIDs := dbxplan.HeaderOnly(t, db, "idx_og_objects_kind_owner_computer", snapshotKindObjIDsSQL, "choir.wm_entity", owner, comp)
		if strings.Contains(planIDs, "USE TEMP B-TREE") || !strings.Contains(planIDs, "USING COVERING INDEX idx_og_objects_kind_owner_computer") {
			t.Fatalf("SU1: covering obj_id plan mismatch:\n%s", planIDs)
		}
		t.Log("step1:", planIDs)

		// Candidate Step 2: actual snapshotFetchBatch (256) placeholder LEFT JOIN.
		planJoin := dbxplan.Plan(t, db, snapshotObjectsByIDSQL(snapshotFetchBatch), ids256...)
		if strings.Contains(planJoin, "USE TEMP B-TREE") {
			t.Fatalf("SU1: 256-ID rowid-join batch uses temp B-tree:\n%s", planJoin)
		}
		if !strings.Contains(planJoin, "SEARCH h USING INTEGER PRIMARY KEY (rowid=?)") || !strings.Contains(planJoin, "SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN") {
			t.Fatalf("SU1: 256-ID rowid-join plan mismatch:\n%s", planJoin)
		}
		t.Log("step2_256:", planJoin)
	}

	t.Run("EmptySchema", func(t *testing.T) {
		db, _ := openSplitStore(t)
		ids256 := make([]any, snapshotFetchBatch)
		for i := range ids256 {
			ids256[i] = int64(i + 1)
		}
		checkPlans(t, db, "owner-1", "comp-1", ids256)
	})

	t.Run("PopulatedAnalyzed", func(t *testing.T) {
		writeDB, readDB := openTestDBs(t)
		ctx := context.Background()
		writer := NewSQLStore(writeDB)
		if err := writer.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		// Seed 600 WM rows + 1,500 non-WM noise rows (2,100+ total) so a
		// 256-ID batch is ~12% of the table after ANALYZE rather than ~40%
		// (on a 600-row table SQLite intentionally prefers full SCAN h for 256
		// rowids; on >=2,000 rows it selects INTEGER PRIMARY KEY seeks).
		seedMultiBatchScrambledFixture(t, ctx, writeDB, writer, "owner-pop", "comp-pop", 600)
		baseTime := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
		extraNoise := make([]Object, 0, 1500)
		for i := 0; i < 1500; i++ {
			id, err := BuildCanonicalID("choir.event", "owner-pop", StableSuffixFromKey(fmt.Sprintf("pop-noise:%05d", i)))
			if err != nil {
				t.Fatalf("BuildCanonicalID noise: %v", err)
			}
			extraNoise = append(extraNoise, Object{
				CanonicalID: id,
				ObjectKind:  "choir.event",
				OwnerID:     "owner-pop",
				ComputerID:  "comp-pop",
				ContentHash: SHA256([]byte("n")),
				Body:        []byte("n"),
				Metadata:    json.RawMessage(`{}`),
				CreatedAt:   baseTime,
				UpdatedAt:   baseTime,
			})
		}
		if err := writer.PutBatch(WithWriter(ctx, WriterKernel), Batch{Objects: extraNoise}); err != nil {
			t.Fatalf("PutBatch extra noise: %v", err)
		}
		ids256 := make([]any, 0, snapshotFetchBatch)
		rows, err := readDB.QueryContext(ctx, `SELECT obj_id FROM og_objects WHERE owner_id = 'owner-pop' AND computer_id = 'comp-pop' ORDER BY obj_id LIMIT ?`, snapshotFetchBatch)
		if err != nil {
			t.Fatalf("select 256 obj_ids: %v", err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				t.Fatalf("scan obj_id: %v", err)
			}
			ids256 = append(ids256, id)
		}
		rows.Close()
		if len(ids256) != snapshotFetchBatch {
			t.Fatalf("got %d obj_ids, want %d", len(ids256), snapshotFetchBatch)
		}
		// Guests normally have populated tables without planner statistics.
		checkPlans(t, readDB, "owner-pop", "comp-pop", ids256)
		if _, err := writeDB.ExecContext(ctx, `ANALYZE`); err != nil {
			t.Fatalf("ANALYZE: %v", err)
		}
		checkPlans(t, readDB, "owner-pop", "comp-pop", ids256)
	})
}

func TestReadObjectSnapshotUnfilteredMultiBatchParityAndErrors(t *testing.T) {
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	ctx := context.Background()
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	const (
		owner  = "owner-su"
		comp   = "comp-su"
		wmRows = 600 // > 512 (3 batches of 256)
	)
	seedMultiBatchScrambledFixture(t, ctx, writeDB, writer, owner, comp, wmRows)

	reader := NewSQLStore(readDB)
	reader.ShareDerivedKeys(writer)

	t.Run("SU2_SU3_MultiBatchScrambledParityAndDupKinds", func(t *testing.T) {
		want := referenceUnfilteredSnapshotOracle(t, ctx, readDB, owner, comp, testUnfilteredWMKinds)
		if len(want) != wmRows {
			t.Fatalf("oracle len = %d, want %d", len(want), wmRows)
		}
		got, err := reader.ReadObjectSnapshotFiltered(ctx, owner, comp, testUnfilteredWMKinds, nil)
		if err != nil {
			t.Fatalf("unfiltered 6-kind: %v", err)
		}
		assertUnfilteredObjectParity(t, "unfiltered 600 scrambled", got, want)

		// Verify SQL NULL, empty blob X'', non-empty body, and tombstones all
		// exist in the DB and match oracle parity identically.
		var sqlNullCount, sqlEmptyBlobCount int
		if err := readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_bodies b JOIN og_objects h ON h.obj_id = b.obj_id WHERE h.owner_id = ? AND h.computer_id = ? AND b.body IS NULL`, owner, comp).Scan(&sqlNullCount); err != nil {
			t.Fatalf("count SQL NULL bodies: %v", err)
		}
		if err := readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_bodies b JOIN og_objects h ON h.obj_id = b.obj_id WHERE h.owner_id = ? AND h.computer_id = ? AND b.body IS NOT NULL AND length(b.body) = 0`, owner, comp).Scan(&sqlEmptyBlobCount); err != nil {
			t.Fatalf("count empty blob bodies: %v", err)
		}
		var nonEmptyCount, tombCount int
		for _, o := range got {
			if len(o.Body) > 0 {
				nonEmptyCount++
			}
			if o.Tombstone {
				tombCount++
			}
		}
		if sqlNullCount == 0 || sqlEmptyBlobCount == 0 || nonEmptyCount == 0 || tombCount == 0 {
			t.Fatalf("fixture coverage incomplete: sqlNull=%d sqlEmptyBlob=%d nonEmpty=%d tomb=%d", sqlNullCount, sqlEmptyBlobCount, nonEmptyCount, tombCount)
		}

		// Duplicate & unsorted kinds must match deduplicated oracle.
		dupKinds := []ObjectKind{"choir.wm_settlement", "choir.wm_entity", "choir.wm_entity", "choir.wm_event", "choir.wm_settlement"}
		wantDup := referenceUnfilteredSnapshotOracle(t, ctx, readDB, owner, comp, dupKinds)
		gotDup, err := reader.ReadObjectSnapshotFiltered(ctx, owner, comp, dupKinds, nil)
		if err != nil {
			t.Fatalf("dup kinds: %v", err)
		}
		assertUnfilteredObjectParity(t, "dup/unsorted kinds", gotDup, wantDup)

		// Empty result set.
		empty, err := reader.ReadObjectSnapshotFiltered(ctx, "no-owner", comp, testUnfilteredWMKinds, nil)
		if err != nil || len(empty) != 0 {
			t.Fatalf("empty scope = (%d, %v), want (0, nil)", len(empty), err)
		}
	})

	t.Run("SU4_ConcurrentWritesAfterIDSelectionKeepSingleTxIsolation", func(t *testing.T) {
		baseline := referenceUnfilteredSnapshotOracle(t, ctx, readDB, owner, comp, testUnfilteredWMKinds)
		if len(baseline) != wmRows {
			t.Fatalf("baseline len = %d, want %d", len(baseline), wmRows)
		}
		hookFired := false
		reader.snapshotAfterIDsHook = func() {
			hookFired = true
			now := time.Now().UTC()
			// 1. INSERT a new WM row after ID selection.
			newID, err := BuildCanonicalID("choir.wm_settlement", owner, StableSuffixFromKey("su4-concurrent-insert"))
			if err != nil {
				t.Errorf("BuildCanonicalID: %v", err)
				return
			}
			if err := writer.PutObject(WithWriter(ctx, WriterKernel), Object{
				CanonicalID: newID,
				ObjectKind:  "choir.wm_settlement",
				OwnerID:     owner,
				ComputerID:  comp,
				VersionID:   "v-concurrent-new",
				ContentHash: SHA256([]byte(`{"new":true}`)),
				Body:        []byte(`{"new":true}`),
				Metadata:    json.RawMessage(`{"new":true}`),
				CreatedAt:   now,
				UpdatedAt:   now,
			}); err != nil {
				t.Errorf("concurrent INSERT: %v", err)
			}
			// 2. UPDATE header + body of an existing selected row (in batch 2).
			midID := baseline[300].CanonicalID
			if _, err := writeDB.ExecContext(ctx, `UPDATE og_objects SET version_id = 'mutated-after-ids' WHERE canonical_id = ?`, midID); err != nil {
				t.Errorf("concurrent UPDATE header: %v", err)
			}
			if _, err := writeDB.ExecContext(ctx, `UPDATE og_bodies SET body = X'deadbeef' WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, midID); err != nil {
				t.Errorf("concurrent UPDATE body: %v", err)
			}
			// 3. DELETE an existing selected row (in batch 3; trigger also deletes its og_bodies row!).
			delID := baseline[550].CanonicalID
			if _, err := writeDB.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, delID); err != nil {
				t.Errorf("concurrent DELETE: %v", err)
			}
		}
		defer func() { reader.snapshotAfterIDsHook = nil }()

		got, err := reader.ReadObjectSnapshotFiltered(ctx, owner, comp, testUnfilteredWMKinds, nil)
		if err != nil {
			t.Fatalf("isolated read failed under concurrent writes after ID selection: %v", err)
		}
		if !hookFired {
			t.Fatal("SU4: snapshotAfterIDsHook did not fire")
		}
		// Snapshot MUST match the pre-mutation baseline exactly (no new row,
		// no mutated header/body, no missing deleted row).
		assertUnfilteredObjectParity(t, "SU4 single-tx isolation after ID selection", got, baseline)
	})

	t.Run("SU5a_ErrMissingBodyInBatch2ExactCountersAndTiming", func(t *testing.T) {
		mu, events := captureSnapshotFailures(reader)
		// Compute exact expected counters for the first 300 rows (ordered by
		// obj_id) plus row 301 (index 300) whose og_bodies row we delete.
		rows, err := readDB.QueryContext(ctx, `
			SELECT h.obj_id, h.canonical_id, h.tombstone, COALESCE(LENGTH(b.body), 0)
			FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
			WHERE h.owner_id = ? AND h.computer_id = ?
			  AND h.object_kind IN ('choir.wm_entity','choir.wm_source','choir.wm_event','choir.wm_backing','choir.wm_citation','choir.wm_settlement')
			ORDER BY h.obj_id`, owner, comp)
		if err != nil {
			t.Fatalf("query ordered rows: %v", err)
		}
		var (
			totalScope   int
			targetObjID  int64
			targetCanon  string
			wantTombs301 int
			wantBytes300 int64
		)
		for rows.Next() {
			var (
				id   int64
				cid  string
				tomb bool
				blen int64
			)
			if err := rows.Scan(&id, &cid, &tomb, &blen); err != nil {
				rows.Close()
				t.Fatalf("scan ordered row: %v", err)
			}
			if totalScope <= 300 && tomb {
				wantTombs301++
			}
			if totalScope < 300 {
				wantBytes300 += blen
			}
			if totalScope == 300 {
				targetObjID = id
				targetCanon = cid
			}
			totalScope++
		}
		rows.Close()
		if totalScope != wmRows {
			t.Fatalf("ordered scope count = %d, want %d", totalScope, wmRows)
		}
		if _, err := writeDB.ExecContext(ctx, `DELETE FROM og_bodies WHERE obj_id = ?`, targetObjID); err != nil {
			t.Fatalf("delete batch-2 body: %v", err)
		}
		_, err = reader.ReadObjectSnapshotFiltered(ctx, owner, comp, testUnfilteredWMKinds, nil)
		if !errors.Is(err, ErrMissingBody) {
			t.Fatalf("expected ErrMissingBody, got %v", err)
		}
		mu.Lock()
		evCopy := append([]SnapshotFilteredFailureTiming(nil), (*events)...)
		mu.Unlock()
		if len(evCopy) != 1 {
			t.Fatalf("expected 1 failure event, got %d", len(evCopy))
		}
		ev := evCopy[0]
		if ev.Phase != "body_fetch" || ev.ErrKind != "missing_body" {
			t.Fatalf("wrong phase/err_kind: %+v", ev)
		}
		if ev.IDsSelected != totalScope || ev.BodyBatches != 2 || ev.HeadersScanned != 301 || ev.HeadersKept != 301 || ev.HeadersTombstone != wantTombs301 || ev.BodiesFetched != 300 || ev.BodyBytes != wantBytes300 || ev.CanonSort != 0 {
			t.Fatalf("exact partial joined counters mismatch:\n got=%+v\nwant IDsSelected=%d BodyBatches=2 HeadersScanned=301 HeadersKept=301 HeadersTombstone=%d BodiesFetched=300 BodyBytes=%d CanonSort=0",
				ev, totalScope, wantTombs301, wantBytes300)
		}
		line := ev.LogLine()
		if !strings.Contains(line, fmt.Sprintf("ids_selected=%d", totalScope)) || !strings.Contains(line, "canon_sort=0s") {
			t.Fatalf("LogLine missing ids_selected or canon_sort: %s", line)
		}
		assertNoSensitiveOrSQL(t, line, owner, comp, targetCanon)
	})
}

func TestReadObjectSnapshotUnfilteredCancellationPhases(t *testing.T) {
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	ctx := context.Background()
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	const (
		owner  = "owner-cancel"
		comp   = "comp-cancel"
		wmRows = 600
	)
	seedMultiBatchScrambledFixture(t, ctx, writeDB, writer, owner, comp, wmRows)
	reader := NewSQLStore(readDB)
	reader.ShareDerivedKeys(writer)

	// SU5b: Cancellation right before Step 1 query (via SetBeforeSnapshot? No,
	// snapshot_gap catches cancel before BeginTx; here cancel right after
	// BeginTx is not exposed, so test canceling via a pre-canceled ctx after
	// slot? Wait: acquireSnapshotSlot checks ctx.Err() first! To test pre-query
	// cancel inside readSnapshotObjectsUnfiltered, call readSnapshotObjectsUnfiltered
	// directly with a canceled ctx inside a live ReadOnly tx — exact unit check!)
	t.Run("SU5b_PreQueryCancellationAttributesHeaderQuery", func(t *testing.T) {
		tx, err := readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		var tm SnapshotFilteredFailureTiming
		_, phase, err := reader.readSnapshotObjectsUnfiltered(cctx, tx, owner, comp, testUnfilteredWMKinds, &tm)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if phase != "header_query" || tm.IDsSelected != 0 || tm.HeadersScanned != 0 {
			t.Fatalf("pre-query cancel phase=%q tm=%+v, want phase=header_query IDsSelected=0 HeadersScanned=0", phase, tm)
		}
	})

	// SU5c: Cancellation after ID selection attributes phase=body_fetch with
	// full IDsSelected=600 and BodiesFetched=0.
	t.Run("SU5c_CancelAfterIDSelectionAttributesBodyFetchWithFullIDs", func(t *testing.T) {
		mu, events := captureSnapshotFailures(reader)
		cctx, cancel := context.WithCancel(ctx)
		reader.snapshotAfterIDsHook = func() { cancel() }
		defer func() { reader.snapshotAfterIDsHook = nil }()
		_, err := reader.ReadObjectSnapshotFiltered(cctx, owner, comp, testUnfilteredWMKinds, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		mu.Lock()
		evCopy := append([]SnapshotFilteredFailureTiming(nil), (*events)...)
		mu.Unlock()
		if len(evCopy) != 1 {
			t.Fatalf("expected 1 failure event, got %d", len(evCopy))
		}
		ev := evCopy[0]
		if ev.Phase != "body_fetch" || ev.ErrKind != "canceled" || ev.IDsSelected != wmRows || ev.BodiesFetched != 0 || ev.HeadersScanned != 0 || ev.CanonSort != 0 {
			t.Fatalf("cancel after IDs mismatch: %+v", ev)
		}
	})

	// SU5d: Cancellation BEFORE canonical sort attributes phase=canon_sort with
	// full IDsSelected/BodiesFetched and CanonSort=0.
	t.Run("SU5d_CancelBeforeCanonSort", func(t *testing.T) {
		mu, events := captureSnapshotFailures(reader)
		cctx, cancel := context.WithCancel(ctx)
		reader.snapshotBeforeSortHook = func() { cancel() }
		defer func() { reader.snapshotBeforeSortHook = nil }()
		_, err := reader.ReadObjectSnapshotFiltered(cctx, owner, comp, testUnfilteredWMKinds, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		mu.Lock()
		evCopy := append([]SnapshotFilteredFailureTiming(nil), (*events)...)
		mu.Unlock()
		if len(evCopy) != 1 {
			t.Fatalf("expected 1 failure event, got %d", len(evCopy))
		}
		ev := evCopy[0]
		if ev.Phase != "canon_sort" || ev.ErrKind != "canceled" || ev.IDsSelected != wmRows || ev.HeadersScanned != wmRows || ev.BodiesFetched != wmRows || ev.BodyBatches != 3 || ev.CanonSort != 0 {
			t.Fatalf("cancel before sort mismatch: %+v", ev)
		}
	})

	// SU5e: Cancellation AFTER canonical sort attributes phase=canon_sort with
	// full IDsSelected/BodiesFetched and measured CanonSort duration.
	t.Run("SU5e_CancelAfterCanonSort", func(t *testing.T) {
		mu, events := captureSnapshotFailures(reader)
		cctx, cancel := context.WithCancel(ctx)
		reader.snapshotAfterSortHook = func() { cancel() }
		defer func() { reader.snapshotAfterSortHook = nil }()
		_, err := reader.ReadObjectSnapshotFiltered(cctx, owner, comp, testUnfilteredWMKinds, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		mu.Lock()
		evCopy := append([]SnapshotFilteredFailureTiming(nil), (*events)...)
		mu.Unlock()
		if len(evCopy) != 1 {
			t.Fatalf("expected 1 failure event, got %d", len(evCopy))
		}
		ev := evCopy[0]
		if ev.Phase != "canon_sort" || ev.ErrKind != "canceled" || ev.IDsSelected != wmRows || ev.HeadersScanned != wmRows || ev.BodiesFetched != wmRows || ev.BodyBatches != 3 || ev.CanonSort <= 0 {
			t.Fatalf("cancel after sort mismatch: %+v", ev)
		}
		line := ev.LogLine()
		if !strings.Contains(line, "phase=canon_sort") || !strings.Contains(line, fmt.Sprintf("ids_selected=%d", wmRows)) || !strings.Contains(line, "canon_sort=") {
			t.Fatalf("LogLine missing canon_sort phase/fields: %s", line)
		}
		assertNoSensitiveOrSQL(t, line, owner, comp)
	})
}
