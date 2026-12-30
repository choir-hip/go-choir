package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func ogObjectsWitnessDigest(t *testing.T, db *sql.DB) (int, string) {
	t.Helper()
	rows, err := db.Query(objectgraph.ObjectsWitnessQuery)
	if err != nil {
		t.Fatalf("witness query: %v", err)
	}
	defer rows.Close()
	h := sha256.New()
	n := 0
	for rows.Next() {
		var canonicalID, kind, ownerID, computerID, versionID, contentHash, metadata, supersededBy string
		var body []byte
		var createdAt, updatedAt string
		var tombstone int
		if err := rows.Scan(&canonicalID, &kind, &ownerID, &computerID, &versionID, &contentHash, &body, &metadata, &createdAt, &updatedAt, &tombstone, &supersededBy); err != nil {
			t.Fatalf("scan witness row: %v", err)
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%d\x00%s\n",
			canonicalID, kind, ownerID, computerID, versionID, contentHash, len(body), metadata, createdAt, updatedAt, tombstone, supersededBy)
		h.Write(body)
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("witness rows err: %v", err)
	}
	return n, hex.EncodeToString(h.Sum(nil))
}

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

func TestDropRedundantObjectIndexesUpgradeReclaimReopenWitnessAndRollback(t *testing.T) {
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
	witnessRowsBefore, witnessDigestBefore := ogObjectsWitnessDigest(t, s.reader())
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
	witnessRowsAfter, witnessDigestAfter := ogObjectsWitnessDigest(t, s.reader())
	if witnessRowsAfter != witnessRowsBefore || witnessDigestAfter != witnessDigestBefore {
		t.Fatalf("F6: witness changed across drop+reclaim+reopen: (%d,%s) -> (%d,%s)",
			witnessRowsBefore, witnessDigestBefore, witnessRowsAfter, witnessDigestAfter)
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
	t.Logf("redundant index drop proof: index_dbstat_before=%d B, pages %d->%d (freed=%d), file_bytes %d->%d (net_saved=%d B), witness_rows=%d",
		indexBytesBefore, pagesBefore, pagesAfter, freedPages, fiBefore.Size(), fiAfter.Size(), netSavedBytes, witnessRowsAfter)
}

func TestStartTelemetryRetirementDropsRedundantIndexAndReclaimsPages(t *testing.T) {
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

func TestDropRedundantObjectIndexesEdgeCases(t *testing.T) {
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

	t.Run("non-incremental auto_vacuum=0 store drops cleanly and reclaim is safe no-op", func(t *testing.T) {
		ctx := context.Background()
		t.Cleanup(objectgraph.SetModeForTest(objectgraph.WriterGateObserve))
		statePath := filepath.Join(t.TempDir(), "state.db")
		s, err := Open(statePath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()

		base := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
		var batch objectgraph.Batch
		for i := 0; i < 400; i++ {
			batch.Objects = append(batch.Objects, objectgraph.Object{
				CanonicalID: fmt.Sprintf("obj:choir.run:o1:c1:%04d", i),
				ObjectKind:  "choir.run",
				OwnerID:     "o1",
				ComputerID:  "c1",
				VersionID:   "v1",
				ContentHash: fmt.Sprintf("sha256:%064d", i),
				Body:        []byte(`{"ok":true}`),
				Metadata:    []byte(`{}`),
				CreatedAt:   base.Add(time.Duration(i) * time.Second),
				UpdatedAt:   base.Add(time.Duration(i) * time.Second),
			})
		}
		if err := s.ogStore.PutBatch(ctx, batch); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx,
			`CREATE INDEX IF NOT EXISTS idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)`); err != nil {
			t.Fatal(err)
		}
		var avMode int
		if err := s.reader().QueryRow(`PRAGMA auto_vacuum`).Scan(&avMode); err != nil || avMode != 0 {
			t.Fatalf("expected auto_vacuum=0, got %d err=%v", avMode, err)
		}
		dropped, err := s.DropRedundantObjectIndexes(ctx)
		if err != nil || len(dropped) != 1 {
			t.Fatalf("DropRedundantObjectIndexes on auto_vacuum=0 = %v, %v", dropped, err)
		}
		var freelist int64
		if err := s.reader().QueryRow(`PRAGMA freelist_count`).Scan(&freelist); err != nil || freelist <= 0 {
			t.Fatalf("expected freelist > 0 after drop on auto_vacuum=0, got %d err=%v", freelist, err)
		}
		freed, err := s.reclaimFreePages(ctx)
		if err != nil || freed != 0 {
			t.Fatalf("reclaimFreePages on auto_vacuum=0 = %d, %v; want 0, nil", freed, err)
		}
		var integrity string
		if err := s.reader().QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
			t.Fatalf("integrity_check = %q err=%v", integrity, err)
		}
	})
}
