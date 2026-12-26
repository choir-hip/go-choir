package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"testing"
)

// sqliteTableDigest is a SHA-256 over a table's rows in rowid order, a stand-in
// for the Dolt table hash these tests used to compare. It streams quote()d
// values so NULL, empty TEXT, empty BLOB, and TEXT/BLOB byte collisions stay distinct.
func sqliteTableDigest(t *testing.T, s *Store, table string) string {
	t.Helper()
	head, err := s.db.Query("SELECT * FROM " + table + " LIMIT 0")
	if err != nil {
		t.Fatalf("digest columns of %s: %v", table, err)
	}
	cols, err := head.Columns()
	head.Close()
	if err != nil {
		t.Fatal(err)
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = `quote("` + strings.ReplaceAll(c, `"`, `""`) + `")`
	}
	rows, err := s.db.Query("SELECT " + strings.Join(quoted, ", ") + " FROM " + table + " ORDER BY rowid")
	if err != nil {
		t.Fatalf("digest of %s: %v", table, err)
	}
	defer rows.Close()
	h := sha256.New()
	vals := make([]sql.RawBytes, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	nilMarker := []byte("<nil>")
	sepCol := []byte{'\x1f'}
	sepRow := []byte{'\x1e'}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if v == nil {
				_, _ = h.Write(nilMarker)
			} else {
				_, _ = h.Write(v)
			}
			_, _ = h.Write(sepCol)
		}
		_, _ = h.Write(sepRow)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// The embedded-engine mutex and its per-call-path counters are gone with the
// move to SQLite (one writer plus a read pool; no process-wide engine lock).
// Tests that asserted "this read path is not scanned" through those counters
// keep their functional assertions; the counters read empty.

type engineMutexOpStats struct{ Calls uint64 }

func (s *Store) EngineMutexStats() map[string]engineMutexOpStats { return nil }

type engineMutexLive struct{ HolderOp string }

func (s *Store) EngineMutexLive() *engineMutexLive { return nil }
