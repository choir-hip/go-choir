package objectgraph

// Failure list for minimal unfiltered (len(kinds) > 0 && keep == nil) single-pass
// rowid-batch snapshot candidate (written before the code; problem record
// docs/problems/wm-six-kind-snapshot-unfiltered-temp-sorter-2026-12-30.md, claim
// 20261230T0403Z-k23-unfiltered-rowid-join-snapshot):
//   - SU1 (Plan elimination — RED before code, GREEN after): 6-kind unfiltered
//     ReadObjectSnapshotFiltered Phase 1 uses USE TEMP B-TREE FOR ORDER BY, or
//     covering-index / rowid-join queries fail to plan COVERING INDEX
//     idx_og_objects_kind_owner_computer and INTEGER PRIMARY KEY (rowid=?).
//   - SU2 (Multi-batch >512 scrambled rows parity & order): Across >512
//     scrambled-hash rows spanning 3+ snapshotFetchBatch (256) batches and all
//     6 WM kinds (plus noise kinds, other owners, other computers), output
//     diverges in order or any Object field (including SQL NULL body, empty
//     []byte{} body, non-empty body, tombstones, metadata, timestamps).
//   - SU3 (Kind duplicates, unsorted kinds, empty results): Duplicate/unsorted
//     kinds return duplicate rows or error; empty scopes fail or allocate.
//   - SU4 (Concurrent writes after ID selection — single ReadOnly tx isolation):
//     INSERT, UPDATE, and DELETE committed on writeDB AFTER covering-index ID
//     selection and BEFORE the rowid-batch fetch leak into the in-flight snapshot
//     or cause ErrMissingBody/count mismatch.
//   - SU5 (ErrMissingBody & timing phase preservation on unfiltered path):
//     Missing og_bodies row (vs SQL NULL body) after batch 1 completes fails to
//     return ErrMissingBody with phase=body_fetch, err_kind=missing_body, and
//     accurate partial batch/body counts without leaking canonical_id; ST1-ST7
//     and filtered (keep != nil) / all-kinds (len(kinds) == 0) paths regress.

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
	db, _ := openSplitStore(t)
	// SU1: Unfiltered kind-scoped path must plan COVERING INDEX on Step 1
	// (no og_bodies, no temp B-tree) and INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN
	// on Step 2 (no temp B-tree).
	planIDs := dbxplan.HeaderOnly(t, db, "idx_og_objects_kind_owner_computer", snapshotKindObjIDsSQL, "choir.wm_entity", "owner-1", "comp-1")
	if strings.Contains(planIDs, "USE TEMP B-TREE") || !strings.Contains(planIDs, "USING COVERING INDEX idx_og_objects_kind_owner_computer") {
		t.Fatalf("SU1: covering obj_id plan mismatch:\n%s", planIDs)
	}
	t.Log("step1:", planIDs)

	planJoin := dbxplan.Plan(t, db, snapshotObjectsByIDSQL(4), int64(1), int64(2), int64(3), int64(4))
	if strings.Contains(planJoin, "USE TEMP B-TREE") {
		t.Fatalf("SU1: rowid-join batch uses temp B-tree:\n%s", planJoin)
	}
	if !strings.Contains(planJoin, "SEARCH h USING INTEGER PRIMARY KEY (rowid=?)") || !strings.Contains(planJoin, "SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN") {
		t.Fatalf("SU1: rowid-join plan mismatch:\n%s", planJoin)
	}
	t.Log("step2:", planJoin)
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

	t.Run("SU5_ErrMissingBodyInBatch2PreservesTimingAndRedaction", func(t *testing.T) {
		mu, events := captureSnapshotFailures(reader)
		// Delete one og_bodies row in batch 2 (by obj_id order) so batch 1 (256
		// rows) completes before ErrMissingBody fires.
		var targetObjID int64
		var targetCanon string
		if err := writeDB.QueryRowContext(ctx, `
			SELECT obj_id, canonical_id FROM og_objects
			WHERE owner_id = ? AND computer_id = ? AND object_kind IN ('choir.wm_entity','choir.wm_source','choir.wm_event','choir.wm_backing','choir.wm_citation','choir.wm_settlement')
			ORDER BY obj_id LIMIT 1 OFFSET 300`, owner, comp).Scan(&targetObjID, &targetCanon); err != nil {
			t.Fatalf("pick batch-2 target: %v", err)
		}
		if _, err := writeDB.ExecContext(ctx, `DELETE FROM og_bodies WHERE obj_id = ?`, targetObjID); err != nil {
			t.Fatalf("delete batch-2 body: %v", err)
		}
		_, err := reader.ReadObjectSnapshotFiltered(ctx, owner, comp, testUnfilteredWMKinds, nil)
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
		if ev.Phase != "body_fetch" || ev.ErrKind != "missing_body" || ev.BodyBatches < 2 || ev.BodiesFetched < snapshotFetchBatch {
			t.Fatalf("wrong ErrMissingBody attribution: %+v", ev)
		}
		assertNoSensitiveOrSQL(t, ev.LogLine(), owner, comp, targetCanon)
	})
}
