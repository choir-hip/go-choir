package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Failure list for SQLite template cloning (written before the code):
//   - The template's WAL must be checkpointed into state.db by a clean Close;
//     copying only state.db must not miss schema pages or carry a stale WAL.
//   - First open must not leave identity- or time-like rows (store id, lease
//     seed/epoch, random keys, event rows) that clones would wrongly share.
//     The builder checks the closed template and refuses any table row other
//     than store_meta.schema_version; the sidecar receipt/floor is not copied
//     so each clone's Open writes its own.
//   - A clone must never overwrite an existing test database: reopening a
//     path to simulate crash/restart keeps the real store.Open path.
//   - Cold-open, migration-history, crash and restart tests keep the real
//     store.Open path; only fresh fixture creation goes through the template.
//   - openTestStore still gives each test a private file and deletes any
//     previous test directory before opening.

var sqliteTestTemplate struct {
	once      sync.Once
	dir       string
	statePath string
	err       error
}

// testSQLiteTemplate builds the process's migrated SQLite database once.
// It is closed cleanly so Close checkpoints the WAL into state.db.
func testSQLiteTemplate() (string, error) {
	sqliteTestTemplate.once.Do(func() {
		dir, err := os.MkdirTemp("", "choir-store-template-*")
		if err != nil {
			sqliteTestTemplate.err = err
			return
		}
		sqliteTestTemplate.dir = dir
		dbPath := filepath.Join(dir, "runtime.db")
		statePath := StateDBPath(dbPath)
		sqliteTestTemplate.statePath = statePath

		s, err := Open(dbPath)
		if err != nil {
			sqliteTestTemplate.err = fmt.Errorf("open template store: %w", err)
			return
		}
		if err := s.Close(); err != nil {
			sqliteTestTemplate.err = fmt.Errorf("close template store: %w", err)
			return
		}
		if fi, err := os.Stat(statePath); err != nil {
			sqliteTestTemplate.err = fmt.Errorf("stat template state: %w", err)
			return
		} else if fi.Size() == 0 {
			sqliteTestTemplate.err = fmt.Errorf("template state is empty")
			return
		}
		// Close runs PRAGMA wal_checkpoint(TRUNCATE); a non-empty WAL would
		// mean the copied file alone is not the whole state.
		if fi, err := os.Stat(statePath + "-wal"); err == nil && fi.Size() != 0 {
			sqliteTestTemplate.err = fmt.Errorf("template WAL is not checkpointed (%d bytes)", fi.Size())
			return
		}
		if err := verifyCleanSQLiteTemplate(statePath); err != nil {
			sqliteTestTemplate.err = err
			return
		}
	})
	return sqliteTestTemplate.statePath, sqliteTestTemplate.err
}

// cleanupSQLiteTestTemplate removes this process's template directory.
func cleanupSQLiteTestTemplate() {
	if sqliteTestTemplate.dir != "" {
		_ = os.RemoveAll(sqliteTestTemplate.dir)
		sqliteTestTemplate.dir = ""
	}
}

// verifyCleanSQLiteTemplate refuses a template that carries rows written by
// first open beyond the schema version row. A row here (a lease seed, a store
// id, an event, a timestamp) would be shared by every clone.
func verifyCleanSQLiteTemplate(statePath string) error {
	db, err := sql.Open("sqlite", "file:"+statePath+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open template for verification: %w", err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return fmt.Errorf("list template tables: %w", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan template table: %w", err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close template table list: %w", err)
	}
	for _, table := range tables {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + strings.ReplaceAll(table, `"`, `""`) + `"`).Scan(&n); err != nil {
			return fmt.Errorf("count template table %s: %w", table, err)
		}
		if table == "store_meta" {
			if n != 1 {
				return fmt.Errorf("template store_meta has %d rows, want only schema_version", n)
			}
			var key, value string
			if err := db.QueryRow(`SELECT key, value FROM store_meta`).Scan(&key, &value); err != nil {
				return fmt.Errorf("read template store_meta: %w", err)
			}
			if key != "schema_version" || value != strconv.Itoa(storeSchemaVersion) {
				return fmt.Errorf("template store_meta = %q=%q, want schema_version=%d", key, value, storeSchemaVersion)
			}
			continue
		}
		if n != 0 {
			return fmt.Errorf("template table %s has %d rows from first open; clones would share them", table, n)
		}
	}
	return nil
}

// cloneSQLiteTestTemplate copies the checkpointed template state file to
// destStatePath. Each test gets its own private file; the template is never
// opened again by tests and stays immutable.
func cloneSQLiteTestTemplate(destStatePath string) error {
	templatePath, err := testSQLiteTemplate()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(templatePath)
	if err != nil {
		return fmt.Errorf("read template state: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(destStatePath), 0o755); err != nil {
		return fmt.Errorf("create clone directory: %w", err)
	}
	if err := os.WriteFile(destStatePath, data, 0o644); err != nil {
		return fmt.Errorf("write cloned state: %w", err)
	}
	return nil
}

// TestSQLiteTemplateClonesAreIsolated proves two clones get private files:
// a write in one is invisible to the other, and the template file is
// untouched by either clone.
func TestSQLiteTemplateClonesAreIsolated(t *testing.T) {
	t.Parallel()
	before, err := os.ReadFile(filepath.Join(mustTemplateDir(t), "state.db"))
	if err != nil {
		t.Fatalf("read template before clones: %v", err)
	}
	pathA := filepath.Join(t.TempDir(), "a", "runtime.db")
	pathB := filepath.Join(t.TempDir(), "b", "runtime.db")
	if err := cloneSQLiteTestTemplate(StateDBPath(pathA)); err != nil {
		t.Fatal(err)
	}
	if err := cloneSQLiteTestTemplate(StateDBPath(pathB)); err != nil {
		t.Fatal(err)
	}
	a, err := Open(pathA)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(pathB)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.StatePath() == b.StatePath() {
		t.Fatalf("two clones share state path %s", a.StatePath())
	}
	if _, err := a.db.Exec(`INSERT INTO store_meta (key, value) VALUES ('clone-marker', 'a')`); err != nil {
		t.Fatalf("write clone A: %v", err)
	}
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM store_meta WHERE key = 'clone-marker'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("clone B saw clone A's row: count=%d err=%v", n, err)
	}
	after, err := os.ReadFile(filepath.Join(mustTemplateDir(t), "state.db"))
	if err != nil {
		t.Fatalf("read template after clones: %v", err)
	}
	if string(after) != string(before) {
		t.Fatal("cloning and writing a clone changed the template state file")
	}
}

func mustTemplateDir(t *testing.T) string {
	t.Helper()
	if _, err := testSQLiteTemplate(); err != nil {
		t.Fatalf("template: %v", err)
	}
	return sqliteTestTemplate.dir
}

// TestSQLiteTemplateSchemaEqualsColdOpen proves a clone has the exact schema
// and meta rows a real cold Open creates, and that cold Open still runs the
// migrations.
func TestSQLiteTemplateSchemaEqualsColdOpen(t *testing.T) {
	t.Parallel()
	// Cold open on the real path (not cloned) still creates the migrated schema.
	coldPath := filepath.Join(t.TempDir(), "runtime.db")
	cold, err := Open(coldPath)
	if err != nil {
		t.Fatalf("cold open: %v", err)
	}
	defer cold.Close()

	clonePath := filepath.Join(t.TempDir(), "runtime.db")
	if err := cloneSQLiteTestTemplate(StateDBPath(clonePath)); err != nil {
		t.Fatal(err)
	}
	clone, err := Open(clonePath)
	if err != nil {
		t.Fatalf("clone open: %v", err)
	}
	defer clone.Close()

	coldSchema, err := sqliteMasterRows(t, cold.db)
	if err != nil {
		t.Fatal(err)
	}
	cloneSchema, err := sqliteMasterRows(t, clone.db)
	if err != nil {
		t.Fatal(err)
	}
	if len(coldSchema) == 0 || strings.Join(coldSchema, "\n") != strings.Join(cloneSchema, "\n") {
		t.Fatalf("clone schema differs from cold open\ncold:\n%s\nclone:\n%s", strings.Join(coldSchema, "\n"), strings.Join(cloneSchema, "\n"))
	}
	for _, table := range []string{"store_meta", "choir_events", "og_objects", "og_bodies"} {
		var n int
		if err := cold.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("cold open table %s count=%d err=%v, want a real migrated table", table, n, err)
		}
	}
	var version string
	if err := cold.db.QueryRow(`SELECT value FROM store_meta WHERE key = 'schema_version'`).Scan(&version); err != nil || version != strconv.Itoa(storeSchemaVersion) {
		t.Fatalf("cold open schema_version = %q err=%v, want %d", version, err, storeSchemaVersion)
	}
	var pendingIndex int
	if err := cold.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_texture_mutations_pending'`).Scan(&pendingIndex); err != nil || pendingIndex != 1 {
		t.Fatalf("cold open pending mutation index = %d err=%v, want 1", pendingIndex, err)
	}
}

func sqliteMasterRows(t *testing.T, db *sql.DB) ([]string, error) {
	t.Helper()
	rows, err := db.Query(`SELECT type, name, COALESCE(tbl_name, ''), COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		return nil, fmt.Errorf("query sqlite_master: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var typ, name, tbl, sqlText string
		if err := rows.Scan(&typ, &name, &tbl, &sqlText); err != nil {
			return nil, fmt.Errorf("scan sqlite_master: %w", err)
		}
		out = append(out, typ+"|"+name+"|"+tbl+"|"+sqlText)
	}
	return out, rows.Err()
}
