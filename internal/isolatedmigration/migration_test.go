package isolatedmigration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// Failure list, written before implementation:
//   - change or open the sealed source for writing;
//   - lose the pristine original or accept a corrupt backup during rollback;
//   - report a migration applied when the source changed or the callback failed;
//   - rollback leaving sidecars or a fingerprint different from the original;
//   - delete migration evidence or overwrite an existing workspace.

func makeSealedStore(t *testing.T) (string, string) {
	t.Helper()
	_ = objectgraph.SetModeForTest(objectgraph.WriterGateObserve)
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	st, err := store.OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	now := "2026-12-27T12:00:00Z"
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES ('computer-1',3,?,?,?,NULL,?,?,7,129,?)`, strings.Repeat("a", 64), strings.Repeat("a", 64), strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("b", 64), now); err != nil {
		db.Close()
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		if _, err := db.Exec(`INSERT INTO run_memory_entries(entry_id, loop_id, owner_id, agent_id, seq, kind, role, message_json, created_at) VALUES (?,?,?,?,?,?,?,?,?)`,
			"e"+string(rune('0'+i)), "run-1", "owner-1", "agent-1", i, "message", "user", `{"content":"isolated"}`, now); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(path + s)
	}
	sha, err := fileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, sha
}

func migrateCopyRunMemory(t *testing.T) MigrationFunc {
	return func(ctx context.Context, workingPath string) error {
		db, err := sql.Open("sqlite", workingPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `CREATE TABLE migrated_run_memory (entry_id TEXT PRIMARY KEY, run_id TEXT NOT NULL, kind TEXT NOT NULL, created_at TEXT NOT NULL)`); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO migrated_run_memory(entry_id, run_id, kind, created_at) SELECT entry_id, loop_id, kind, created_at FROM run_memory_entries`); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `PRAGMA journal_mode=DELETE`)
		return err
	}
}

func TestIsolatedMigrationLeavesSourceUntouchedAndRollbackRestoresExactOriginal(t *testing.T) {
	ctx := context.Background()
	src, srcSHA := makeSealedStore(t)
	ws, err := Prepare(src, filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	if ws.SourceSHA256 != srcSHA {
		t.Fatal("workspace hash mismatch")
	}
	origFP, err := Fingerprint(ctx, ws.OriginalPath)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Apply(ctx, ws, "copy-run-memory", migrateCopyRunMemory(t))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if r.Status != "applied" || r.AfterFingerprint == r.BeforeFingerprint || r.AfterTables != r.BeforeTables+1 {
		t.Fatalf("receipt = %+v", r)
	}
	// Source and pristine original bytes are unchanged.
	if got, _ := fileSHA256(src); got != srcSHA {
		t.Fatal("source changed by migration")
	}
	if got, _ := fileSHA256(ws.OriginalPath); got != srcSHA {
		t.Fatal("original backup changed")
	}
	// Migrated working copy has the copied rows and preserved original tables.
	db, err := sql.Open("sqlite", "file:"+ws.WorkingPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	var migrated int
	if err := db.QueryRow(`SELECT COUNT(*) FROM migrated_run_memory`).Scan(&migrated); err != nil || migrated != 4 {
		db.Close()
		t.Fatalf("migrated rows = %d err=%v", migrated, err)
	}
	var originalRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM run_memory_entries`).Scan(&originalRows); err != nil || originalRows != 4 {
		db.Close()
		t.Fatalf("original rows = %d err=%v", originalRows, err)
	}
	db.Close()
	// Rollback restores exact original bytes and logical fingerprint.
	rr, err := Rollback(ctx, ws)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rr.Status != "rolled_back" || rr.RolledBackSHA256 != srcSHA || rr.RolledBackFingerprint != origFP.SHA256 {
		t.Fatalf("rollback receipt = %+v", rr)
	}
	if got, _ := fileSHA256(ws.WorkingPath); got != srcSHA {
		t.Fatalf("rolled back working hash %s != source %s", got, srcSHA)
	}
	fp, err := Fingerprint(ctx, ws.WorkingPath)
	if err != nil || fp.SHA256 != origFP.SHA256 {
		t.Fatalf("rolled back fingerprint = %+v err=%v", fp, err)
	}
	if got, _ := fileSHA256(src); got != srcSHA {
		t.Fatal("source changed after rollback")
	}
	// Existing workspace is refused, never overwritten.
	if _, err := Prepare(src, ws.Dir); !errors.Is(err, ErrWorkspace) {
		t.Fatalf("existing workspace = %v", err)
	}
}

func TestFailedMigrationAndCorruptRollbackAreSafe(t *testing.T) {
	ctx := context.Background()
	src, srcSHA := makeSealedStore(t)
	ws, err := Prepare(src, filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	// Migration mutates working then fails; receipt is failed, source untouched.
	_, err = Apply(ctx, ws, "failing", func(ctx context.Context, workingPath string) error {
		db, err := sql.Open("sqlite", workingPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE partial_migration (x TEXT)`); err != nil {
			return err
		}
		return errors.New("stop halfway")
	})
	if err == nil {
		t.Fatal("failing migration returned nil")
	}
	r, rerr := ReadReceipt(ws.ReceiptPath)
	if rerr != nil || r.Status != "failed" || !strings.Contains(r.Error, "stop halfway") {
		t.Fatalf("failed receipt = %+v err=%v", r, rerr)
	}
	if got, _ := fileSHA256(src); got != srcSHA {
		t.Fatal("source changed on failure")
	}
	// Rollback still restores exact original.
	if rr, err := Rollback(ctx, ws); err != nil || rr.Status != "rolled_back" {
		t.Fatalf("rollback after failure = %+v err=%v", rr, err)
	}
	if got, _ := fileSHA256(ws.WorkingPath); got != srcSHA {
		t.Fatal("rollback after failure did not restore original")
	}
	// Corrupt pristine original refuses rollback and leaves working untouched.
	ws2, err := Prepare(src, filepath.Join(t.TempDir(), "ws2"))
	if err != nil {
		t.Fatal(err)
	}
	r, err = Apply(ctx, ws2, "copy", migrateCopyRunMemory(t))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := fileSHA256(ws2.WorkingPath)
	if err := os.Chmod(ws2.OriginalPath, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ws2.OriginalPath, []byte("corrupt backup"), 0o440); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(ctx, ws2); !errors.Is(err, ErrRollback) {
		t.Fatalf("corrupt backup rollback = %v", err)
	}
	if got, _ := fileSHA256(ws2.WorkingPath); got != before {
		t.Fatal("refused rollback changed working copy")
	}
	_ = r
	// Sealed inputs refuse symlinks and WAL sidecars.
	link := filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(link, filepath.Join(t.TempDir(), "ws3")); !errors.Is(err, ErrSealedInput) {
		t.Fatalf("symlink source = %v", err)
	}
	sidecarSrc := filepath.Join(t.TempDir(), "side.db")
	if err := copyAtomic(src, sidecarSrc, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecarSrc+"-wal", []byte("wal"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(sidecarSrc, filepath.Join(t.TempDir(), "ws4")); !errors.Is(err, ErrSealedInput) {
		t.Fatalf("sidecar source = %v", err)
	}
}

func TestFingerprintEscapesPathsAndRollbackKeepsSidecarsOnFailure(t *testing.T) {
	ctx := context.Background()
	src, _ := makeSealedStore(t)
	odd := filepath.Join(t.TempDir(), "a?#%.db")
	if err := copyAtomic(src, odd, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Fingerprint(ctx, odd); err != nil {
		t.Errorf("escaped path: %v", err)
	}
	ws, err := Prepare(src, filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Apply(ctx, ws, "copy-run-memory", migrateCopyRunMemory(t)); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(ws.WorkingPath+"-wal", []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(ws.WorkingPath+".rollback.tmp", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = Rollback(ctx, ws); err == nil {
		t.Fatal("expected blocked rollback")
	}
	if b, err := os.ReadFile(ws.WorkingPath + "-wal"); err != nil || string(b) != "fixture" {
		t.Error("sidecar displaced")
	}
}
