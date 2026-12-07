// Package dbxtest gives tests a fresh SQLite or PostgreSQL database.
//
// Postgres starts one throwaway cluster per test binary (initdb and postgres
// from PATH, a unix socket in a temp dir, no TCP) and creates one database
// per test. The server runs under a watchdog that stops it and removes its
// directory when the test process is gone, however it went (see cluster.go),
// so a kill, a timeout or a panic cannot leave a server behind. Call Main
// from TestMain to stop the cluster promptly at a normal exit:
//
//	func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }
//
// Set CHOIR_TEST_PG_DSN to use an existing server instead (CI service
// container); each test still gets its own database.
package dbxtest

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

// SQLite opens a fresh SQLite database in t.TempDir.
func SQLite(t testing.TB) *dbx.SQLiteDB {
	t.Helper()
	db, err := dbx.OpenSQLite(filepath.Join(t.TempDir(), "test.db"), dbx.SQLiteOptions{})
	if err != nil {
		t.Fatalf("dbxtest: open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var (
	clusterOnce sync.Once
	clusterDSN  string // admin DSN to the "postgres" database
	clusterErr  error
	clusterStop func()
)

// watchdogPoll is how often the watchdog looks at the owner process.
const watchdogPoll = "1"

// Main runs the tests and stops the cluster Postgres started, if any.
func Main(m interface{ Run() int }) int {
	code := m.Run()
	if clusterStop != nil {
		clusterStop()
	}
	return code
}

// PostgresDSN creates a fresh database and returns its DSN. The database is
// dropped when the test ends.
func PostgresDSN(t testing.TB) string {
	t.Helper()
	admin := adminDSN(t)
	name := "t_" + randomHex(8)
	adminDB, err := dbx.OpenPostgres(admin, dbx.PGOptions{MaxOpenConns: 2})
	if err != nil {
		t.Fatalf("dbxtest: open admin: %v", err)
	}
	defer adminDB.Close()
	if _, err := adminDB.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatalf("dbxtest: create database: %v", err)
	}
	t.Cleanup(func() {
		db, err := dbx.OpenPostgres(admin, dbx.PGOptions{MaxOpenConns: 1})
		if err != nil {
			return
		}
		defer db.Close()
		_, _ = db.Exec(`DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`)
	})
	return withDatabase(admin, name)
}

// Postgres opens a fresh database through dbx.OpenPostgres.
func Postgres(t testing.TB) *sql.DB {
	t.Helper()
	db, err := dbx.OpenPostgres(PostgresDSN(t), dbx.PGOptions{})
	if err != nil {
		t.Fatalf("dbxtest: open postgres: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func adminDSN(t testing.TB) string {
	t.Helper()
	if dsn := strings.TrimSpace(os.Getenv("CHOIR_TEST_PG_DSN")); dsn != "" {
		return dsn
	}
	clusterOnce.Do(func() {
		SweepStale(os.TempDir())
		c, err := startClusterFor(os.Getpid(), watchdogPoll)
		if err != nil {
			clusterErr = err
			return
		}
		clusterDSN = c.DSN
		clusterStop = c.Stop
	})
	if clusterErr != nil {
		// A database test that cannot run is a failure, never a skip: a skip
		// reads as a pass.
		t.Fatalf("dbxtest: no PostgreSQL available: %v; install postgresql or set CHOIR_TEST_PG_DSN", clusterErr)
	}
	return clusterDSN
}

func withDatabase(dsn, name string) string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err == nil {
			u.Path = "/" + name
			return u.String()
		}
	}
	fields := strings.Fields(dsn)
	kept := fields[:0]
	for _, f := range fields {
		if !strings.HasPrefix(f, "dbname=") {
			kept = append(kept, f)
		}
	}
	return strings.Join(append(kept, "dbname="+name), " ")
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
