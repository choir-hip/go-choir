package autoputer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
)

// Failure list, written before the implementation:
//   - a crash between the boot restore renames leaves state or partitions
//     missing/mixed with no durable way to restore the original or finish;
//   - a WAL/SHM rename failure is ignored and the old WAL is orphaned;
//   - the live partitions directory is deleted before the replacement, losing
//     the original on error/interruption;
//   - the backup state is deleted before Reopen, so a Reopen failure leaves no
//     original copy;
//   - a restored production-schema store plus its telemetry partitions must
//     reopen and match the snapshot state and partition rows.

const testPartitionDDL = `CREATE TABLE choir_events (
	ev_id INTEGER PRIMARY KEY,
	tape_seq INTEGER NOT NULL,
	op_index INTEGER NOT NULL,
	canonical_id TEXT NOT NULL,
	object_kind TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	computer_id TEXT NOT NULL DEFAULT '',
	version_id TEXT NOT NULL DEFAULT '',
	content_hash TEXT NOT NULL,
	metadata TEXT NOT NULL,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	tombstone INTEGER NOT NULL DEFAULT 0,
	superseded_by TEXT NOT NULL DEFAULT '',
	run_id TEXT NOT NULL DEFAULT '',
	seq INTEGER NOT NULL DEFAULT 0,
	stream_seq INTEGER NOT NULL DEFAULT 0,
	trajectory_id TEXT NOT NULL DEFAULT '',
	event_kind TEXT NOT NULL DEFAULT '',
	event_phase TEXT NOT NULL DEFAULT '',
	UNIQUE (tape_seq, op_index)
)`

func testPhonePartitionDB(t *testing.T, dir, name string, rows int) (string, *sql.DB) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(testPartitionDDL); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	for i := 0; i < rows; i++ {
		if _, err := db.Exec(`INSERT INTO choir_events (tape_seq, op_index, canonical_id, object_kind, owner_id, content_hash, metadata, created_at, updated_at) VALUES (?, 0, ?, 'x', 'o', 'h', '{}', datetime('now'), datetime('now'))`, i, name+" row"); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	ro.SetMaxOpenConns(1)
	if err := ro.Ping(); err != nil {
		_ = ro.Close()
		t.Fatal(err)
	}
	return path, ro
}

func testHashFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func testHashTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[rel] = testHashFile(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func testPartitionRows(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT CAST(tape_seq AS TEXT) || ':' || canonical_id FROM choir_events ORDER BY tape_seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type bootRestoreSwapFixture struct {
	storeURL   string
	finish     func()
	source     *choirstore.Store
	template   []byte
	oldPart    []byte
	floorBytes []byte
}

func newBootRestoreSwapFixture(t *testing.T) *bootRestoreSwapFixture {
	t.Helper()
	ctx := context.Background()
	const computerID = "computer-restore"
	keyPath := writePrivacyKey(t, computerID)
	t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
	if err != nil {
		t.Fatal(err)
	}
	source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept snapshot row')`)
	sourceParts := filepath.Join(source.TexturePath(), choirstore.TelemetryPartitionDirName)
	_, partDB := testPhonePartitionDB(t, sourceParts, "tool_result-20261001.db", 3)
	platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
	server := httptest.NewServer(platform)
	if _, err := snapshot.TakeSnapshot(ctx, snapshot.Config{
		ComputerID: computerID, DB: source.ReadDB(),
		Head: func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
			return source.HeadTx(ctx, tx, computerID)
		},
		Partitions: &snapshot.PartitionSource{
			List: func(context.Context, *sql.Tx) ([]snapshot.PartitionFile, error) {
				return []snapshot.PartitionFile{{Path: choirstore.TelemetryPartitionDirName + "/tool_result-20261001.db", DB: partDB}}, nil
			},
		},
		Cipher:     cipher,
		Chunks:     snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
		Appender:   &snapshotTape{platform: platform},
		StoreFloor: 5,
	}); err != nil {
		_ = partDB.Close()
		server.Close()
		t.Fatal(err)
	}
	_ = partDB.Close()

	// Template original state file and original partition bytes for each subtest.
	templateDir := t.TempDir()
	templatePath := filepath.Join(templateDir, "runtime.db")
	tpl, err := choirstore.OpenFresh(templatePath)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	if err := tpl.Close(); err != nil {
		server.Close()
		t.Fatal(err)
	}
	template, err := os.ReadFile(choirstore.StateDBPath(templatePath))
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	partPath := filepath.Join(t.TempDir(), "old-part.db")
	db, err := sql.Open("sqlite", partPath)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		_ = db.Close()
		server.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(testPartitionDDL); err != nil {
		_ = db.Close()
		server.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO choir_events (tape_seq, op_index, canonical_id, object_kind, owner_id, content_hash, metadata, created_at, updated_at) VALUES (0, 0, 'original', 'x', 'o', 'h', '{}', datetime('now'), datetime('now'))`); err != nil {
		_ = db.Close()
		server.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		server.Close()
		t.Fatal(err)
	}
	oldPart, err := os.ReadFile(partPath)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	return &bootRestoreSwapFixture{
		storeURL: server.URL, finish: server.Close, source: source,
		template: template, oldPart: oldPart,
		floorBytes: []byte(`{"schema":"choir-store-floor-v1","version":4,"reason":"original"}`),
	}
}

func (f *bootRestoreSwapFixture) newLive(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "runtime.db")
	statePath := choirstore.StateDBPath(storePath)
	if err := os.WriteFile(statePath, f.template, 0o644); err != nil {
		t.Fatal(err)
	}
	// Old WAL/SHM files beside the original state are moved as a group and
	// restored on rollback; their rename failures are never ignored.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(statePath+suffix, []byte{}, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	workspace := choirstore.TextureWorkspacePath(storePath)
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "store-floor.json"), f.floorBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	partDir := choirstore.TelemetryPartitionDir(storePath)
	if err := os.MkdirAll(partDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partDir, "tool_result-20200101.db"), f.oldPart, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, storePath, partDir
}

func witnessRootOf(t *testing.T, ctx context.Context, db *sql.DB) string {
	t.Helper()
	extractor := computerversion.SQLiteStateExtractor{DB: db, Database: "texture"}
	digests, err := extractor.Digests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, err := selfdevprotocol.WitnessFromDigests(digests)
	if err != nil {
		t.Fatal(err)
	}
	return w.ContentRoot
}

func TestBootRestoreSwapCrashMatrixPreservesOriginalOrCompleteNewStateAndPartitions(t *testing.T) {
	ctx := context.Background()
	fx := newBootRestoreSwapFixture(t)
	defer fx.finish()
	const computerID = "computer-restore"
	steps := []string{"prepared", "renamed-old-state", "renamed-old-wal", "renamed-old-shm", "renamed-old-partitions", "wrote-floor", "installed-state", "installed-partitions", "committed"}
	for _, step := range steps {
		t.Run(step, func(t *testing.T) {
			_, storePath, partDir := fx.newLive(t)
			statePath := choirstore.StateDBPath(storePath)
			workspace := choirstore.TextureWorkspacePath(storePath)
			stateOriginal := testHashFile(t, statePath)
			partsOriginal := testHashTree(t, partDir)
			floorOriginal, err := os.ReadFile(filepath.Join(workspace, "store-floor.json"))
			if err != nil {
				t.Fatal(err)
			}
			crash := errors.New("crash at " + step)
			_, materialized, err := materializeProjectionBaseIfNeeded(ctx, storePath, computerID, fx.storeURL, testCapability, nil,
				withRestoreSwapHook(func(s string) error {
					if s == step {
						return crash
					}
					return nil
				}))
			if err == nil || !strings.Contains(err.Error(), crash.Error()) || materialized {
				t.Fatalf("crash at %s: materialized=%v err=%v", step, materialized, err)
			}
			// Before recovery, a swap interrupted before installing the new state
			// leaves the live state original or absent; after installing it the
			// new state may be live while the journal still holds the original.
			if step == "prepared" || step == "renamed-old-state" || step == "renamed-old-wal" ||
				step == "renamed-old-shm" || step == "renamed-old-partitions" || step == "wrote-floor" {
				if _, statErr := os.Lstat(statePath); statErr == nil {
					if got := testHashFile(t, statePath); got != stateOriginal {
						t.Fatalf("live state after crash at %s is neither absent nor original", step)
					}
				} else if !errors.Is(statErr, os.ErrNotExist) {
					t.Fatal(statErr)
				}
			}
			handled, err := choirstore.RecoverRestoreSwap(storePath)
			if err != nil || !handled {
				t.Fatalf("recover after %s: handled=%v err=%v", step, handled, err)
			}
			if step == "committed" {
				// A committed swap is complete new state plus partitions; recovery
				// only cleans the backups/journal.
				reopened, err := choirstore.Open(storePath)
				if err != nil {
					t.Fatalf("open committed restore: %v", err)
				}
				head, err := reopened.Head(ctx, computerID)
				if err != nil || head == nil || head.Sequence != 7 || head.CanonicalEventHead != strings.Repeat("b", 64) {
					_ = reopened.Close()
					t.Fatalf("committed restored head = %+v err=%v", head, err)
				}
				var note string
				if err := reopened.DB().QueryRow(`SELECT body FROM notes WHERE id = 1`).Scan(&note); err != nil || note != "kept snapshot row" {
					_ = reopened.Close()
					t.Fatalf("committed restored note = %q err=%v", note, err)
				}
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
				if got := testPartitionRows(t, filepath.Join(choirstore.TelemetryPartitionDir(storePath), "tool_result-20261001.db")); strings.Join(got, "|") != "0:tool_result-20261001.db row|1:tool_result-20261001.db row|2:tool_result-20261001.db row" {
					t.Fatalf("committed restored partition rows = %v", got)
				}
				if _, err := os.Stat(statePath + ".restore-swap.json"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("committed journal survived: %v", err)
				}
				if _, err := os.Stat(statePath + ".restore-old"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("committed state backup survived: %v", err)
				}
				if _, err := os.Stat(partDir + ".restore-old"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("committed partition backup survived: %v", err)
				}
				return
			}
			// Every uncommitted crash recovers the exact original state,
			// partitions and floor: all-or-original, never mixed.
			if got := testHashFile(t, statePath); got != stateOriginal {
				t.Fatalf("recovered state differs at %s", step)
			}
			gotParts := testHashTree(t, partDir)
			if len(gotParts) != len(partsOriginal) {
				t.Fatalf("recovered partitions differ at %s: got %v want %v", step, gotParts, partsOriginal)
			}
			for k, v := range partsOriginal {
				if gotParts[k] != v {
					t.Fatalf("recovered partition %s differs at %s", k, step)
				}
			}
			if got, err := os.ReadFile(filepath.Join(workspace, "store-floor.json")); err != nil || !bytes.Equal(got, floorOriginal) {
				t.Fatalf("recovered floor differs at %s: %q err=%v", step, got, err)
			}
			if _, err := os.Stat(statePath + ".restore-swap.json"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recovered journal survived at %s: %v", step, err)
			}

			// Retry the restore after recovery: complete new state + partitions.
			plan, materialized, err := materializeProjectionBaseIfNeeded(ctx, storePath, computerID, fx.storeURL, testCapability, nil)
			if err != nil || !materialized || plan.Action != recoveryplan.RecoveryInstall || plan.WatermarkSequence != 7 || plan.TailEvents != 5 {
				t.Fatalf("retry after %s = plan %+v materialized=%v err=%v", step, plan, materialized, err)
			}
			reopened, err := choirstore.Open(storePath)
			if err != nil {
				t.Fatalf("open restored store after %s: %v", step, err)
			}
			head, err := reopened.Head(ctx, computerID)
			if err != nil || head == nil || head.Sequence != 7 || head.CanonicalEventHead != strings.Repeat("b", 64) {
				_ = reopened.Close()
				t.Fatalf("restored head after %s = %+v err=%v", step, head, err)
			}
			var note string
			if err := reopened.DB().QueryRow(`SELECT body FROM notes WHERE id = 1`).Scan(&note); err != nil || note != "kept snapshot row" {
				_ = reopened.Close()
				t.Fatalf("restored note after %s = %q err=%v", step, note, err)
			}
			if got := testPartitionRows(t, filepath.Join(choirstore.TelemetryPartitionDir(storePath), "tool_result-20261001.db")); strings.Join(got, "|") != "0:tool_result-20261001.db row|1:tool_result-20261001.db row|2:tool_result-20261001.db row" {
				_ = reopened.Close()
				t.Fatalf("restored partition rows after %s = %v", step, got)
			}
			if got := witnessRootOf(t, ctx, reopened.ReadDB()); got != witnessRootOf(t, ctx, fx.source.ReadDB()) {
				_ = reopened.Close()
				t.Fatalf("restored witness differs from source after %s", step)
			}
			if err := reopened.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRestoreRecoveryRefusesOpenHandle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.db")
	db, err := choirstore.OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	journal := choirstore.StateDBPath(path) + ".restore-swap.json"
	if err := os.WriteFile(journal, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = materializeProjectionBaseIfNeeded(context.Background(), path, "computer", "https://example.invalid", func(context.Context) (string, error) { t.Fatal("queried host"); return "", nil }, db)
	if err == nil || !strings.Contains(err.Error(), "closed store") {
		t.Fatalf("attempted recovery under open handle: %v", err)
	}
}
