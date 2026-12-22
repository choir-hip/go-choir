package te1

import (
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

// Fault injection for the scan check: it must flag a full walk and accept a
// keyed seek, or every plan invariant built on it is vacuous.
func TestTE1_ScanCheckCatchesAFullWalk(t *testing.T) {
	t.Parallel()
	db, err := dbx.OpenSQLite(filepath.Join(t.TempDir(), "s.db"), dbx.SQLiteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Write.Exec(`CREATE TABLE u (id TEXT PRIMARY KEY, who TEXT, body TEXT)`); err != nil {
		t.Fatal(err)
	}
	// The OR/LIKE form of the December 2026 redrive-family read.
	bad := Scans(t, db.Write, []string{"u"}, `SELECT body FROM u WHERE who = ? AND (id = ? OR id LIKE ?)`)
	if len(bad) == 0 {
		t.Fatal("a full table walk was not flagged")
	}
	if good := Scans(t, db.Write, []string{"u"}, `SELECT body FROM u WHERE id = ?`); len(good) != 0 {
		t.Fatalf("a primary-key seek was flagged: %v", good)
	}
}

// The recorder sees the statement production code runs.
func TestTE1_RecorderSeesStatements(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "r.db")
	r := Record(t, dbx.SQLiteDSN(path, dbx.SQLiteOptions{}, false))
	if _, err := r.DB.Exec(`CREATE TABLE t (a)`); err != nil {
		t.Fatal(err)
	}
	r.Reset()
	rows, err := r.DB.Query(`SELECT a FROM t WHERE a = ?`, 1)
	if err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	if got := r.Selects(); len(got) != 1 || got[0] != `SELECT a FROM t WHERE a = ?` {
		t.Fatalf("recorded = %q", got)
	}
}
