package agentcore

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/store"

	_ "modernc.org/sqlite"
)

// Failure list for SQLite template cloning in agentcore fixtures:
//   - The template's WAL must be checkpointed by Close; copying only state.db
//     must not miss schema pages or leave a stale WAL beside a clone.
//   - First open must not leave identity/time-like rows shared by clones;
//     verify the closed template has only store_meta.schema_version.
//   - An existing dbPath (crash/restart/reopen tests) must keep the real
//     store.Open path; clone only a missing state file.
//   - Each test still gets a private file; the template stays immutable.

var agentcoreSQLiteTemplate struct {
	once      sync.Once
	dir       string
	statePath string
	err       error
}

func agentcoreTestSQLiteTemplate() (string, error) {
	agentcoreSQLiteTemplate.once.Do(func() {
		dir, err := os.MkdirTemp("", "choir-agentcore-template-*")
		if err != nil {
			agentcoreSQLiteTemplate.err = err
			return
		}
		agentcoreSQLiteTemplate.dir = dir
		dbPath := filepath.Join(dir, "runtime.db")
		statePath := store.StateDBPath(dbPath)
		agentcoreSQLiteTemplate.statePath = statePath

		s, err := store.Open(dbPath)
		if err != nil {
			agentcoreSQLiteTemplate.err = fmt.Errorf("open template store: %w", err)
			return
		}
		if err := s.Close(); err != nil {
			agentcoreSQLiteTemplate.err = fmt.Errorf("close template store: %w", err)
			return
		}
		if fi, err := os.Stat(statePath); err != nil {
			agentcoreSQLiteTemplate.err = fmt.Errorf("stat template state: %w", err)
			return
		} else if fi.Size() == 0 {
			agentcoreSQLiteTemplate.err = fmt.Errorf("template state is empty")
			return
		}
		if fi, err := os.Stat(statePath + "-wal"); err == nil && fi.Size() != 0 {
			agentcoreSQLiteTemplate.err = fmt.Errorf("template WAL is not checkpointed (%d bytes)", fi.Size())
			return
		}
		if err := verifyCleanAgentcoreSQLiteTemplate(statePath); err != nil {
			agentcoreSQLiteTemplate.err = err
			return
		}
	})
	return agentcoreSQLiteTemplate.statePath, agentcoreSQLiteTemplate.err
}

func cleanupAgentcoreSQLiteTestTemplate() {
	if agentcoreSQLiteTemplate.dir != "" {
		_ = os.RemoveAll(agentcoreSQLiteTemplate.dir)
		agentcoreSQLiteTemplate.dir = ""
	}
}

func verifyCleanAgentcoreSQLiteTemplate(statePath string) error {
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
			if key != "schema_version" || value == "" {
				return fmt.Errorf("template store_meta = %q=%q, want schema_version", key, value)
			}
			if _, err := strconv.Atoi(value); err != nil {
				return fmt.Errorf("template schema_version %q: %w", value, err)
			}
			continue
		}
		if n != 0 {
			return fmt.Errorf("template table %s has %d rows from first open; clones would share them", table, n)
		}
	}
	return nil
}

func cloneAgentcoreSQLiteTestTemplate(destStatePath string) error {
	templatePath, err := agentcoreTestSQLiteTemplate()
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

// openTestStore opens a store for a test. A missing state file is a private
// copy of the process's migrated SQLite template; an existing file (a
// crash/restart/reopen test calling openTestStore again on the same path) is
// opened by the real store.Open path.
// The SQLite state file is <dir>/state.db (store.StateDBPath), so each test
// passes a path in its own directory (t.TempDir).
func openTestStore(dbPath string) (*store.Store, error) {
	statePath := store.StateDBPath(dbPath)
	if _, err := os.Stat(statePath); err == nil {
		return store.Open(dbPath)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := cloneAgentcoreSQLiteTestTemplate(statePath); err != nil {
		return nil, err
	}
	return store.Open(dbPath)
}

// TestAgentcoreOpenTestStoreClonesPrivateFiles proves two fresh fixtures get
// isolated files, and reopening an existing path keeps its data through the
// real Open path instead of overwriting it with the template.
func TestAgentcoreOpenTestStoreClonesPrivateFiles(t *testing.T) {
	pathA := filepath.Join(t.TempDir(), "a.db")
	pathB := filepath.Join(t.TempDir(), "b.db")
	s1, err := openTestStore(pathA)
	if err != nil {
		t.Fatalf("open A: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("close A: %v", err)
	}
	db, err := sql.Open("sqlite", "file:"+store.StateDBPath(pathA)+"?mode=rw")
	if err != nil {
		t.Fatalf("raw open A: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO store_meta (key, value) VALUES ('agentcore-marker', 'a')`); err != nil {
		_ = db.Close()
		t.Fatalf("insert marker: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw A: %v", err)
	}

	// Reopening the existing path must keep the marker (real Open path, no clone).
	s2, err := openTestStore(pathA)
	if err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	if err := s2.Close(); err != nil {
		t.Fatalf("close A again: %v", err)
	}
	db, err = sql.Open("sqlite", "file:"+store.StateDBPath(pathA)+"?mode=ro")
	if err != nil {
		t.Fatalf("raw reopen A: %v", err)
	}
	var value string
	if err := db.QueryRow(`SELECT value FROM store_meta WHERE key = 'agentcore-marker'`).Scan(&value); err != nil || value != "a" {
		_ = db.Close()
		t.Fatalf("reopened A lost marker: value=%q err=%v", value, err)
	}
	_ = db.Close()

	s3, err := openTestStore(pathB)
	if err != nil {
		t.Fatalf("open B: %v", err)
	}
	if err := s3.Close(); err != nil {
		t.Fatalf("close B: %v", err)
	}
	db, err = sql.Open("sqlite", "file:"+store.StateDBPath(pathB)+"?mode=ro")
	if err != nil {
		t.Fatalf("raw open B: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM store_meta WHERE key = 'agentcore-marker'`).Scan(&n); err != nil || n != 0 {
		_ = db.Close()
		t.Fatalf("fresh clone B saw A's marker: n=%d err=%v", n, err)
	}
	_ = db.Close()
}
