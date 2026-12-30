package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for dropping redundant idx_og_objects_kind_owner_computer on
// existing stores via the background retirement worker, written before the
// implementation:
//  1. store.Open drops the index synchronously during boot (risking a long
//     blocking boot on a multi-GB index).
//  2. DropRedundantObjectIndexes fails to remove idx_og_objects_kind_owner_computer
//     or drops any required index (owner_computer_kind, kind_owner_updated,
//     kind_id, updated).
//  3. DropRedundantObjectIndexes is not idempotent or touches the write handle
//     unnecessarily once already dropped.
//  4. Reopening the store via store.Open recreates the dropped index.
//  5. Dropping the index + bounded reclaimFreePages on an auto_vacuum=2 store
//     does not actually reduce physical file_bytes / page_count or breaks
//     PRAGMA integrity_check.
//  6. Dropping the index alters logical rows read by ObjectsWitnessQuery or
//     breaks StartTelemetryRetirement background wake execution.
//  7. Rollback (re-creating idx_og_objects_kind_owner_computer via CREATE INDEX
//     IF NOT EXISTS as an older binary's EnsureSchema does) fails or disagrees
//     with post-drop query results.

func ogIndexExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'og_objects' AND name = ?`, name).Scan(&cnt); err != nil {
		t.Fatalf("check index %s: %v", name, err)
	}
	return cnt > 0
}

func openIncrementalStoreWithLegacyRedundantIndex(t *testing.T, nRows int) (*Store, string) {
	t.Helper()
	t.Cleanup(objectgraph.SetModeForTest(objectgraph.WriterGateObserve))
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")

	// Pre-initialize auto_vacuum=2 (INCREMENTAL) before production schema DDL,
	// matching a compacted/header-body-split production guest store.
	initDB, err := sql.Open("sqlite", statePath)
	if err != nil {
		t.Fatal(err)
	}
	initDB.SetMaxOpenConns(1)
	for _, q := range []string{
		`PRAGMA page_size=4096`,
		`PRAGMA auto_vacuum=INCREMENTAL`,
		`CREATE TABLE _init(id INTEGER PRIMARY KEY)`,
		`DROP TABLE _init`,
		`PRAGMA journal_mode=DELETE`,
	} {
		if _, err := initDB.Exec(q); err != nil {
			initDB.Close()
			t.Fatalf("preinit %q: %v", q, err)
		}
	}
	if err := initDB.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(statePath)
	if err != nil {
		t.Fatalf("Open fresh incremental store: %v", err)
	}
	ctx := context.Background()
	base := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	var batch objectgraph.Batch
	for i := 0; i < nRows; i++ {
		owner := fmt.Sprintf("owner-long-identifier-tenant-%02d", i%3)
		comp := fmt.Sprintf("computer-long-identifier-node-%02d", i%2)
		kind := objectgraph.ObjectKind("choir.source_entity")
		if i%5 == 0 {
			kind = "choir.run"
		}
		id := fmt.Sprintf("obj:%s:%s:%s:item-%06d", kind, owner, comp, i)
		at := base.Add(time.Duration(i) * time.Second)
		batch.Objects = append(batch.Objects, objectgraph.Object{
			CanonicalID: id,
			ObjectKind:  kind,
			OwnerID:     owner,
			ComputerID:  comp,
			VersionID:   "ver-1",
			ContentHash: fmt.Sprintf("sha256:%064d", i),
			Body:        []byte(fmt.Sprintf(`{"i":%d,"owner":"%s"}`, i, owner)),
			Metadata:    []byte(fmt.Sprintf(`{"i":%d}`, i)),
			CreatedAt:   at,
			UpdatedAt:   at,
		})
	}
	if err := s.ogStore.PutBatch(ctx, batch); err != nil {
		_ = s.Close()
		t.Fatalf("seed %d rows: %v", nRows, err)
	}
	// Simulate a pre-upgrade store that still carries the legacy redundant index.
	if _, err := s.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)`); err != nil {
		_ = s.Close()
		t.Fatalf("create legacy redundant index: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		_ = s.Close()
		t.Fatalf("checkpoint seeded store: %v", err)
	}
	return s, statePath
}

func TestRedundantObjectIndexUpgradeReclaimReopenWitnessAndRollback(t *testing.T) {
	ctx := context.Background()
	s, statePath := openIncrementalStoreWithLegacyRedundantIndex(t, 4000)
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()

	// F1: Closing and reopening via store.Open must NOT drop the index
	// synchronously during boot (no blocking boot DDL).
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(statePath)
	if err != nil {
		t.Fatalf("reopen before drop: %v", err)
	}
	if !ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
		t.Fatalf("F1 violated: store.Open dropped idx_og_objects_kind_owner_computer synchronously during boot")
	}

	// Capture baseline physical size, dbstat index pages, witness digest, and
	// scope-page query results BEFORE dropping the index.
	var indexBytesBefore int64
	if err := s.reader().QueryRow(`SELECT COALESCE(SUM(pgsize), 0) FROM dbstat WHERE name = 'idx_og_objects_kind_owner_computer'`).Scan(&indexBytesBefore); err != nil {
		t.Fatalf("dbstat redundant index before: %v", err)
	}
	if indexBytesBefore <= 0 {
		t.Fatalf("expected non-zero dbstat size for legacy redundant index, got %d", indexBytesBefore)
	}
	var pagesBefore int64
	if err := s.reader().QueryRow(`PRAGMA page_count`).Scan(&pagesBefore); err != nil {
		t.Fatal(err)
	}
	fiBefore, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	before := textureReplayWitness(t, s)
	var tapeCountBefore int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM choir_events`).Scan(&tapeCountBefore); err != nil {
		t.Fatalf("count choir_events before: %v", err)
	}
	beforeScopePage, err := s.ogReadStore.ListObjectsByKindOwnerComputerPage(ctx, "choir.run", "owner-long-identifier-tenant-00", "computer-long-identifier-node-00", "", 100)
	if err != nil || len(beforeScopePage) == 0 {
		t.Fatalf("scope page before drop: len=%d err=%v", len(beforeScopePage), err)
	}

	// F2 & F5: Drop via upgrade helper and reclaim via bounded reclaimFreePages.
	dropped, err := s.DropRedundantObjectIndexes(ctx)
	if err != nil {
		t.Fatalf("DropRedundantObjectIndexes: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != "idx_og_objects_kind_owner_computer" {
		t.Fatalf("F2: dropped = %v, want [idx_og_objects_kind_owner_computer]", dropped)
	}
	if ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
		t.Fatalf("F2: idx_og_objects_kind_owner_computer still exists after drop")
	}
	for _, keep := range []string{
		"idx_og_objects_updated",
		"idx_og_objects_kind_id",
		"idx_og_objects_owner_computer_kind",
		"idx_og_objects_kind_owner_updated",
	} {
		if !ogIndexExists(t, s.reader(), keep) {
			t.Fatalf("F2: required index %s missing after drop", keep)
		}
	}

	// F3: Second call is an idempotent no-op.
	droppedAgain, err := s.DropRedundantObjectIndexes(ctx)
	if err != nil || len(droppedAgain) != 0 {
		t.Fatalf("F3: second DropRedundantObjectIndexes = %v, %v; want empty, nil", droppedAgain, err)
	}

	// Reclaim freed pages through the existing bounded incremental_vacuum helper.
	freedPages, err := s.reclaimFreePages(ctx)
	if err != nil {
		t.Fatalf("reclaimFreePages: %v", err)
	}
	if freedPages <= 0 {
		t.Fatalf("F5: expected reclaimFreePages > 0 after dropping %d B index, got %d", indexBytesBefore, freedPages)
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatalf("checkpoint after reclaim: %v", err)
	}
	var pagesAfter, freelistAfter int64
	if err := s.reader().QueryRow(`PRAGMA page_count`).Scan(&pagesAfter); err != nil {
		t.Fatal(err)
	}
	if err := s.reader().QueryRow(`PRAGMA freelist_count`).Scan(&freelistAfter); err != nil {
		t.Fatal(err)
	}
	fiAfter, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	netSavedBytes := fiBefore.Size() - fiAfter.Size()
	if pagesAfter >= pagesBefore || netSavedBytes <= 0 || freelistAfter != 0 {
		t.Fatalf("F5: physical file did not shrink cleanly: pages %d->%d, bytes %d->%d (saved=%d), freelist=%d, indexBefore=%d",
			pagesBefore, pagesAfter, fiBefore.Size(), fiAfter.Size(), netSavedBytes, freelistAfter, indexBytesBefore)
	}
	var integrity string
	if err := s.reader().QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("F5: integrity_check = %q err=%v", integrity, err)
	}

	// F4: Reopening via store.Open MUST NOT recreate the dropped index.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(statePath)
	if err != nil {
		t.Fatalf("reopen after drop: %v", err)
	}
	if ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
		t.Fatalf("F4 violated: store.Open recreated idx_og_objects_kind_owner_computer")
	}

	// F6: Logical witness digest, canonical tape count, and scope-page query results match identically.
	if after := textureReplayWitness(t, s); !reflect.DeepEqual(before, after) {
		t.Fatalf("full witness drift: schema %s -> %s, root %s -> %s", before.SchemaHash, after.SchemaHash, before.ContentRoot, after.ContentRoot)
	}
	var tapeCountAfter int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM choir_events`).Scan(&tapeCountAfter); err != nil {
		t.Fatalf("count choir_events after: %v", err)
	}
	if tapeCountAfter != tapeCountBefore {
		t.Fatalf("F6: choir_events count changed across index drop: %d -> %d", tapeCountBefore, tapeCountAfter)
	}
	afterScopePage, err := s.ogReadStore.ListObjectsByKindOwnerComputerPage(ctx, "choir.run", "owner-long-identifier-tenant-00", "computer-long-identifier-node-00", "", 100)
	if err != nil || len(afterScopePage) != len(beforeScopePage) {
		t.Fatalf("F6: scope page count changed: before=%d after=%d err=%v", len(beforeScopePage), len(afterScopePage), err)
	}
	for i := range beforeScopePage {
		if afterScopePage[i].CanonicalID != beforeScopePage[i].CanonicalID {
			t.Fatalf("F6: scope page order mismatch at %d: %s != %s", i, afterScopePage[i].CanonicalID, beforeScopePage[i].CanonicalID)
		}
	}

	// F7: Rollback simulation — older binary's EnsureSchema recreates the index
	// cleanly with zero errors and identical query results.
	if _, err := s.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)`); err != nil {
		t.Fatalf("F7: rollback index recreate failed: %v", err)
	}
	if !ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
		t.Fatalf("F7: rollback did not recreate idx_og_objects_kind_owner_computer")
	}
	rollbackScopePage, err := s.ogReadStore.ListObjectsByKindOwnerComputerPage(ctx, "choir.run", "owner-long-identifier-tenant-00", "computer-long-identifier-node-00", "", 100)
	if err != nil || len(rollbackScopePage) != len(beforeScopePage) {
		t.Fatalf("F7: rollback scope page mismatch: got %d want %d err=%v", len(rollbackScopePage), len(beforeScopePage), err)
	}
	t.Logf("redundant index drop proof: index_dbstat_before=%d B, pages %d->%d (freed=%d), file_bytes %d->%d (net_saved=%d B)",
		indexBytesBefore, pagesBefore, pagesAfter, freedPages, fiBefore.Size(), fiAfter.Size(), netSavedBytes)
}

func TestRedundantObjectIndexMaintenanceWake(t *testing.T) {
	s, statePath := openIncrementalStoreWithLegacyRedundantIndex(t, 2000)
	defer func() { _ = s.Close() }()

	fiBefore, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
		t.Fatal("legacy redundant index missing before wake")
	}

	origFirstDelay := telemetryRetireFirstDelay
	origInterval := telemetryRetireInterval
	origPause := incrementalVacuumPause
	origDone := retirementWakeDone
	telemetryRetireFirstDelay = 5 * time.Millisecond
	telemetryRetireInterval = time.Hour
	incrementalVacuumPause = 0
	doneCh := make(chan struct{}, 1)
	retirementWakeDone = func() {
		select {
		case doneCh <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() {
		telemetryRetireFirstDelay = origFirstDelay
		telemetryRetireInterval = origInterval
		incrementalVacuumPause = origPause
		retirementWakeDone = origDone
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.StartTelemetryRetirement(ctx, func() bool { return true }, func() bool { return false })

	select {
	case <-doneCh:
	case <-time.After(30 * time.Second):
		t.Fatal("StartTelemetryRetirement wake timed out")
	}
	cancel()

	if ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
		t.Fatal("StartTelemetryRetirement wake did not drop idx_og_objects_kind_owner_computer")
	}
	if _, err := s.db.ExecContext(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	fiAfter, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if fiAfter.Size() >= fiBefore.Size() {
		t.Fatalf("expected physical file shrink after wake drop+reclaim: before=%d after=%d", fiBefore.Size(), fiAfter.Size())
	}
	t.Logf("wake drop+reclaim proof: file_bytes %d -> %d (saved=%d B)", fiBefore.Size(), fiAfter.Size(), fiBefore.Size()-fiAfter.Size())
}

func TestRedundantObjectIndexEdgeCases(t *testing.T) {
	t.Run("canceled context does not drop", func(t *testing.T) {
		s, _ := openIncrementalStoreWithLegacyRedundantIndex(t, 200)
		defer func() { _ = s.Close() }()

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		dropped, err := s.DropRedundantObjectIndexes(cctx)
		if err == nil || len(dropped) != 0 {
			t.Fatalf("canceled DropRedundantObjectIndexes = %v, %v; want empty, error", dropped, err)
		}
		if !ogIndexExists(t, s.reader(), "idx_og_objects_kind_owner_computer") {
			t.Fatal("canceled call dropped idx_og_objects_kind_owner_computer")
		}
	})

	t.Run("concurrent WAL reader stays isolated during drop", func(t *testing.T) {
		ctx := context.Background()
		s, _ := openIncrementalStoreWithLegacyRedundantIndex(t, 500)
		defer func() { _ = s.Close() }()

		// Hold an active WAL read transaction open across the DROP INDEX.
		rtx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatalf("begin concurrent read tx: %v", err)
		}
		defer func() { _ = rtx.Rollback() }()
		var countBefore int
		if err := rtx.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.run' AND owner_id = 'owner-long-identifier-tenant-00' AND computer_id = 'computer-long-identifier-node-00'`).Scan(&countBefore); err != nil {
			t.Fatalf("read before drop in snapshot tx: %v", err)
		}
		if countBefore == 0 {
			t.Fatal("expected matching rows in concurrent read snapshot")
		}

		dropped, err := s.DropRedundantObjectIndexes(ctx)
		if err != nil || len(dropped) != 1 {
			t.Fatalf("DropRedundantObjectIndexes with active WAL reader = %v, %v", dropped, err)
		}

		// The open read transaction continues reading its snapshot cleanly.
		var countDuring int
		if err := rtx.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.run' AND owner_id = 'owner-long-identifier-tenant-00' AND computer_id = 'computer-long-identifier-node-00'`).Scan(&countDuring); err != nil {
			t.Fatalf("read after drop in same snapshot tx: %v", err)
		}
		if countDuring != countBefore {
			t.Fatalf("concurrent reader count mismatch: before=%d during=%d", countBefore, countDuring)
		}
		if err := rtx.Commit(); err != nil {
			t.Fatalf("commit concurrent read tx: %v", err)
		}

		// Subsequent queries after reader release succeed on the remaining index.
		page, err := s.ogReadStore.ListObjectsByKindOwnerComputerPage(ctx, "choir.run", "owner-long-identifier-tenant-00", "computer-long-identifier-node-00", "", 50)
		if err != nil || len(page) == 0 {
			t.Fatalf("post-drop read failed: len=%d err=%v", len(page), err)
		}
	})

}

// A same-named but different index must remain visible to the witness
// and must never be removed by maintenance.
func TestRedundantObjectIndexRefuseDrift(t *testing.T) {
	s := openTestStore(t)
	before := textureReplayWitness(t, s)
	if _, err := s.db.Exec("CREATE UNIQUE INDEX idx_og_objects_kind_owner_computer ON og_objects(canonical_id)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DropRedundantObjectIndexes(t.Context()); err == nil {
		t.Fatal("accepted unexpected index")
	}
	if textureReplayWitness(t, s).SchemaHash == before.SchemaHash {
		t.Fatal("schema drift hidden")
	}
}

func TestRedundantObjectIndexTexturePlans(t *testing.T) {
	s := openTestStore(t)
	for _, analyzed := range []bool{false, true} {
		if analyzed {
			if _, err := s.db.Exec(`WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<1200)
 INSERT INTO og_objects(canonical_id,object_kind,owner_id,computer_id,content_hash,metadata,created_at,updated_at)
 SELECT 'id-'||i,CASE WHEN i%40=0 THEN 'choir.source_ref' ELSE 'choir.event' END,'o','c','h','{}','a','b' FROM seq; ANALYZE`); err != nil {
				t.Fatal(err)
			}
		}
		check := func(q string, a []any) {
			t.Helper()
			p := dbxplan.Plan(t, s.db, q, a...)
			if strings.Contains(p, "SCAN h ") || strings.Contains(p, "SCAN og_objects") || strings.Contains(p, "TEMP B-TREE") || !strings.Contains(p, "SEARCH h ") {
				t.Errorf("analyzed=%v %s\n%s", analyzed, q, p)
			}
		}
		docs := map[string]bool{"d": true}
		check(textureSourceSetRetireRefByIDSQL, []any{"i"})
		check(textureSourceSetRetireHeaderTargetSQL, []any{"i"})
		check("SELECT "+textureRetireObjectCols+" FROM og_objects h JOIN og_bodies b ON b.obj_id=h.obj_id WHERE h.canonical_id=? AND h.object_kind='choir.texture_revision'", []any{"i"})
		check(textureSourceSetRetireCandidateSQL("d", "i", true, false, 25))
		check(textureSourceSetRetireCandidateSQL("d", "", true, true, 25))
		check(textureSourceSetRetireRefsByDocSQL("d", []string{"r"}))
		check(textureSourceSetRetireRefsByRevSQL("r", docs))
		check(textureSourceSetRetireBadKeyProbeSQL())
		check(textureSourceSetRetireRevBadKeyProbeSQL())
		check(textureSourceSetRetireRefsUnindexedProbeSQL())
		check(textureSourceSetRetireRevUnindexedProbeSQL())
		check(textureSourceSetRetireLegacyNullDocProbeSQL())
		check(textureSourceSetRetireLegacyRefsSQL(docs, []string{"r"}))
		check(textureSourceSetRetireEntitiesByIDSQL(2), []any{"a", "b"})
		checkOtherObjectPlans(t, s.db, analyzed)
	}
}

func TestRedundantObjectIndexRequiresSurvivor(t *testing.T) {
	s, _ := openIncrementalStoreWithLegacyRedundantIndex(t, 4)
	defer s.Close()
	if _, err := s.db.Exec("DROP INDEX idx_og_objects_owner_computer_kind"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DropRedundantObjectIndexes(t.Context()); err == nil || !ogIndexExists(t, s.reader(), objectgraph.RetiredScopeIndex) {
		t.Fatal("lost historical scope index without replacement")
	}
}

// Migration and diagnostics intentionally visit the whole table. DISTINCT
// also materializes a set of event IDs. Check for additional scans/sorts
// relative to the same database with the historical index installed.
func checkOtherObjectPlans(t *testing.T, db *sql.DB, analyzed bool) {
	t.Helper()
	const joined = " FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id=h.obj_id"
	cases := []struct {
		q string
		a []any
	}{
		{citedEventIDsSQL, nil},
		{retireCitedFingerprintSQL, nil},
		{"SELECT MIN(updated_at) FROM og_objects INDEXED BY " + objectgraph.ChoirEventUpdatedIndex + " WHERE object_kind='choir.event' AND updated_at<?", []any{"b"}},
		{"SELECT MIN(updated_at) FROM og_objects INDEXED BY " + objectgraph.ChoirEventRetireIndex + " WHERE object_kind='choir.event' AND event_kind IN (?) AND updated_at>=? AND updated_at<?", []any{"event", "a", "b"}},
		{"SELECT h.*,b.body" + joined, nil},
		{"SELECT h.*,b.body" + joined + " ORDER BY h.canonical_id", nil},
		{"SELECT h.*,b.body" + joined + " WHERE h.owner_id=? AND h.computer_id=? ORDER BY h.canonical_id", []any{"o", "c"}},
		{"SELECT h.metadata,b.body" + joined + " WHERE h.canonical_id=?", []any{"a"}},
		{"SELECT live.metadata,old.metadata,ob.body FROM og_objects live, og_objects old LEFT JOIN og_bodies ob ON ob.obj_id=old.obj_id WHERE live.canonical_id=? AND old.canonical_id=?", []any{"a", "b"}},
		{"SELECT * FROM og_edges WHERE EXISTS (SELECT 1 FROM og_objects o WHERE o.owner_id=? AND o.computer_id=? AND (o.canonical_id=og_edges.from_id OR o.canonical_id=og_edges.to_id))", []any{"o", "c"}},
		{"DELETE FROM og_key_index WHERE canonical_id IN (SELECT canonical_id FROM og_objects WHERE object_kind=?)", []any{"choir.run"}},
		{"DELETE FROM og_edges WHERE from_id IN (SELECT canonical_id FROM og_objects WHERE object_kind=?) OR to_id IN (SELECT canonical_id FROM og_objects WHERE object_kind=?)", []any{"choir.run", "choir.run"}},
		{"DELETE FROM og_objects WHERE canonical_id IN (?,?)", []any{"a", "b"}},
		{"DELETE FROM og_objects WHERE canonical_id=?", []any{"a"}},
		{"DELETE FROM og_objects WHERE object_kind=?", []any{"choir.run"}},
	}
	after := make([]string, len(cases))
	for i, c := range cases {
		after[i] = dbxplan.Plan(t, db, c.q, c.a...)
	}
	if _, err := db.Exec(objectgraph.RetiredScopeIndexSQL); err != nil {
		t.Fatal(err)
	}
	if analyzed {
		if _, err := db.Exec("ANALYZE"); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range cases {
		before := dbxplan.Plan(t, db, c.q, c.a...)
		for _, bad := range []string{"SCAN ", "TEMP B-TREE"} {
			if strings.Count(after[i], bad) > strings.Count(before, bad) {
				t.Errorf("analyzed=%v %s regressed:\n%s -> %s", analyzed, c.q, before, after[i])
			}
		}
	}
	if _, err := db.Exec("DROP INDEX " + objectgraph.RetiredScopeIndex); err != nil {
		t.Fatal(err)
	}
}
