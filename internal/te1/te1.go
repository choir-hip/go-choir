// Package te1 holds the reusable helpers of the K22 TE1 production-invariant
// harnesses (docs/definitions/choir-test-efficacy-and-speed-2026-12-22.md): a
// SQL recorder, an EXPLAIN QUERY PLAN scan check, a write-connection holder and
// the invariant verdict. It is imported only by tests.
package te1

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
)

// Recorder is a SQLite handle that remembers every statement it prepared, so a
// plan check reads the SQL production code really issues, not a copy of it.
type Recorder struct {
	DB *sql.DB

	mu   sync.Mutex
	seen []string
}

var recorderSeq atomic.Int64

// Record opens dsn through a recording wrapper of the "sqlite" driver.
func Record(t testing.TB, dsn string) *Recorder {
	t.Helper()
	probe, err := sql.Open("sqlite", "")
	if err != nil {
		t.Fatal(err)
	}
	inner := probe.Driver()
	_ = probe.Close()
	r := &Recorder{}
	name := fmt.Sprintf("sqlite-te1-%d", recorderSeq.Add(1))
	sql.Register(name, &recordDriver{inner: inner, r: r})
	db, err := sql.Open(name, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r.DB = db
	return r
}

// Reset forgets the statements seen so far.
func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = nil
}

// Selects returns the distinct SELECT/WITH statements seen since Reset.
func (r *Recorder) Selects() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	done := map[string]bool{}
	for _, s := range r.seen {
		q := strings.TrimSpace(s)
		up := strings.ToUpper(q)
		if (strings.HasPrefix(up, "SELECT") || strings.HasPrefix(up, "WITH")) && !done[q] {
			done[q] = true
			out = append(out, q)
		}
	}
	return out
}

type recordDriver struct {
	inner driver.Driver
	r     *Recorder
}

func (d *recordDriver) Open(dsn string) (driver.Conn, error) {
	c, err := d.inner.Open(dsn)
	if err != nil {
		return nil, err
	}
	return &recordConn{Conn: c, r: d.r}, nil
}

type recordConn struct {
	driver.Conn
	r *Recorder
}

// Prepare records the statement. The wrapper exposes no Queryer, so every
// statement database/sql runs arrives here.
func (c *recordConn) Prepare(query string) (driver.Stmt, error) {
	c.r.mu.Lock()
	c.r.seen = append(c.r.seen, query)
	c.r.mu.Unlock()
	return c.Conn.Prepare(query)
}

var scanLine = regexp.MustCompile(`^SCAN (\S+)`)

// Scans returns the plan lines of query that walk one of the hot tables (named
// by table or alias) without a covering index. A walk of a partial index is
// allowed: it is bounded by the index predicate (the pending rows), not by the
// table's history. args only need the right count:
// a plan never depends on their values on an unanalyzed store.
func Scans(t testing.TB, db dbxplan.Querier, hot []string, query string, args ...any) []string {
	t.Helper()
	if len(args) == 0 {
		args = make([]any, strings.Count(query, "?"))
		for i := range args {
			args[i] = "x"
		}
	}
	partial := partialIndexes(t, db)
	var bad []string
	for _, line := range strings.Split(dbxplan.Plan(t, db, query, args...), "\n") {
		m := scanLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || strings.Contains(line, "USING COVERING INDEX") || usesAny(line, partial) {
			continue
		}
		for _, name := range hot {
			if m[1] == name {
				bad = append(bad, strings.TrimSpace(line))
			}
		}
	}
	return bad
}

func partialIndexes(t testing.TB, db dbxplan.Querier) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'index' AND sql LIKE '% WHERE %'`)
	if err != nil {
		t.Fatalf("te1: list partial indexes: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func usesAny(line string, indexes []string) bool {
	for _, name := range indexes {
		if strings.Contains(line+" ", "USING INDEX "+name+" ") {
			return true
		}
	}
	return false
}

// HoldWriter opens a write transaction on db (the single-connection write pool)
// and keeps it open until release (also run at test end). Any statement that
// needs the write pool queues behind it.
func HoldWriter(t testing.TB, db *sql.DB) (release func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("te1: take the write connection: %v", err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		t.Fatalf("te1: open the held write transaction: %v", err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
			_ = conn.Close()
		})
	}
	t.Cleanup(release)
	return release
}

// Verdict ends an invariant with its violations. An empty list passes.
func Verdict(t *testing.T, defect string, violations []string) {
	t.Helper()
	for _, v := range violations {
		t.Errorf("%s: %s", defect, v)
	}
}
