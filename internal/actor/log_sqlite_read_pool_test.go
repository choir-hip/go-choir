package actor

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

// openLogReadPoolFixture opens a writer (one connection) and a read-only WAL
// read pool over the same actor log file, wired as the adapter wires them.
func openLogReadPoolFixture(t *testing.T) (writeDB, readDB *sql.DB, log *SQLiteLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "actor.db")
	writeDB, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(60000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open write db: %v", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = writeDB.Close() })
	log, err = NewSQLiteLog(writeDB)
	if err != nil {
		t.Fatalf("new sqlite log: %v", err)
	}
	readDB, err = sql.Open("sqlite", dbx.SQLiteDSN(path, dbx.SQLiteOptions{BusyTimeout: time.Minute}, true))
	if err != nil {
		t.Fatalf("open read db: %v", err)
	}
	readDB.SetMaxOpenConns(4)
	readDB.SetMaxIdleConns(4)
	if err := readDB.Ping(); err != nil {
		_ = readDB.Close()
		t.Fatalf("ping read db: %v", err)
	}
	t.Cleanup(func() { _ = readDB.Close() })
	log.SetReadDB(readDB)
	return writeDB, readDB, log
}

// holdWriteConnection pins the single write connection with BEGIN IMMEDIATE so
// every other write-pool access blocks for the lifetime of the returned func.
func holdWriteConnection(t *testing.T, ctx context.Context, db *sql.DB) func() {
	t.Helper()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("take write connection: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		t.Fatalf("begin immediate: %v", err)
	}
	return func() {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		_ = conn.Close()
	}
}

// Failure list:
//   - PendingAgents (the dispatcher's poll) checks out the one-connection write
//     pool and blocks behind Commit or any write transaction;
//   - NextDue, Unprocessed, Epoch, LoadSnapshot and the other read-only polls do
//     the same;
//   - the read pool is not actually wired (reads fall back to writeDB).
func TestSQLiteLogReadPollsUseReadPoolWhileWriteConnectionHeld(t *testing.T) {
	ctx := context.Background()
	writeDB, _, log := openLogReadPoolFixture(t)
	now := time.Now().UTC().Truncate(time.Second)

	due := Update{UpdateID: "u-due", ToAgentID: "agent-a", Kind: "work", Content: "go", CreatedAt: now}
	if ok, err := log.Append(ctx, due); err != nil || !ok {
		t.Fatalf("append due update = (%v, %v)", ok, err)
	}
	futureAt := now.Add(2 * time.Hour)
	scheduled := Update{UpdateID: "u-future", ToAgentID: "agent-b", Kind: "work", Content: "later", CreatedAt: now, NotBefore: futureAt}
	if ok, err := log.Append(ctx, scheduled); err != nil || !ok {
		t.Fatalf("append scheduled update = (%v, %v)", ok, err)
	}
	if err := log.SaveSnapshot(ctx, "agent-a", []byte("snapshot-memory")); err != nil {
		t.Fatalf("save snapshot: %v", err)
	}

	release := holdWriteConnection(t, ctx, writeDB)
	defer release()

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()

	agents, err := log.PendingAgents(readCtx, now)
	if err != nil {
		t.Fatalf("PendingAgents blocked or failed while write connection held: %v", err)
	}
	if !reflect.DeepEqual(agents, []string{"agent-a"}) {
		t.Fatalf("PendingAgents = %v, want [agent-a]", agents)
	}
	nextDue, ok, err := log.NextDue(readCtx, now)
	if err != nil {
		t.Fatalf("NextDue blocked or failed while write connection held: %v", err)
	}
	if !ok || !nextDue.Equal(futureAt) {
		t.Fatalf("NextDue = (%v, %v), want (%v, true)", nextDue, ok, futureAt)
	}
	backlog, err := log.Unprocessed(readCtx, "agent-a")
	if err != nil || len(backlog) != 1 || backlog[0].UpdateID != "u-due" {
		t.Fatalf("Unprocessed = %+v, %v; want u-due", backlog, err)
	}
	if epoch, err := log.Epoch(readCtx, "agent-a"); err != nil || epoch != 0 {
		t.Fatalf("Epoch = %d, %v; want 0", epoch, err)
	}
	if memory, err := log.LoadSnapshot(readCtx, "agent-a"); err != nil || string(memory) != "snapshot-memory" {
		t.Fatalf("LoadSnapshot = %q, %v; want snapshot-memory", memory, err)
	}
	if exists, processed, err := log.UpdateStatus(readCtx, "agent-a", "u-due"); err != nil || !exists || processed {
		t.Fatalf("UpdateStatus = (%v, %v, %v); want (true, false, nil)", exists, processed, err)
	}
	if size, pending, err := log.RedriveFamilyStatus(readCtx, "agent-a", "u-due"); err != nil || size != 1 || !pending {
		t.Fatalf("RedriveFamilyStatus = (%d, %v, %v); want (1, true, nil)", size, pending, err)
	}
	identities, err := log.MailboxIdentities(readCtx)
	if err != nil || !reflect.DeepEqual(identities, []string{"agent-a", "agent-b"}) {
		t.Fatalf("MailboxIdentities = %v, %v; want [agent-a agent-b]", identities, err)
	}
	summary, err := log.UnprocessedSummary(readCtx, now, 10)
	if err != nil || summary.Due != 1 || summary.Deferred != 1 {
		t.Fatalf("UnprocessedSummary = %+v, %v; want due=1 deferred=1", summary, err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("read-only actor log polls waited %s behind the held write connection", elapsed)
	}
}

// Failure list:
//   - a fresh WAL read connection sees a stale snapshot after Append or Commit;
//   - the dispatcher's PendingAgents / NextDue do not observe committed writes;
//   - Epoch, LoadSnapshot or UpdateStatus lag behind the fenced Commit.
func TestSQLiteLogReadPoolSeesCommittedWritesImmediately(t *testing.T) {
	_, _, log := openLogReadPoolFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	u1 := Update{UpdateID: "u1", ToAgentID: "agent-a", Kind: "work", Content: "first", CreatedAt: now}
	if ok, err := log.Append(ctx, u1); err != nil || !ok {
		t.Fatalf("append u1 = (%v, %v)", ok, err)
	}
	agents, err := log.PendingAgents(ctx, now)
	if err != nil || !reflect.DeepEqual(agents, []string{"agent-a"}) {
		t.Fatalf("PendingAgents after Append = %v, %v; want [agent-a]", agents, err)
	}
	if exists, processed, err := log.UpdateStatus(ctx, "agent-a", "u1"); err != nil || !exists || processed {
		t.Fatalf("UpdateStatus after Append = (%v, %v, %v); want (true, false, nil)", exists, processed, err)
	}

	futureAt := now.Add(time.Hour)
	if ok, err := log.Append(ctx, Update{UpdateID: "u2", ToAgentID: "agent-b", Kind: "work", Content: "later", CreatedAt: now, NotBefore: futureAt}); err != nil || !ok {
		t.Fatalf("append u2 = (%v, %v)", ok, err)
	}
	if next, ok, err := log.NextDue(ctx, now); err != nil || !ok || !next.Equal(futureAt) {
		t.Fatalf("NextDue after scheduled Append = (%v, %v, %v); want (%v, true, nil)", next, ok, err, futureAt)
	}

	emitted := Update{UpdateID: "u3", ToAgentID: "agent-c", Kind: "work", Content: "emitted", CreatedAt: now}
	newEpoch, err := log.Commit(ctx, "agent-a", 0, []Update{emitted}, []string{"u1"}, []byte("folded-memory"))
	if err != nil || newEpoch != 1 {
		t.Fatalf("Commit = (%d, %v); want (1, nil)", newEpoch, err)
	}
	if epoch, err := log.Epoch(ctx, "agent-a"); err != nil || epoch != 1 {
		t.Fatalf("Epoch after Commit = (%d, %v); want (1, nil)", epoch, err)
	}
	if memory, err := log.LoadSnapshot(ctx, "agent-a"); err != nil || string(memory) != "folded-memory" {
		t.Fatalf("LoadSnapshot after Commit = (%q, %v); want folded-memory", memory, err)
	}
	if exists, processed, err := log.UpdateStatus(ctx, "agent-a", "u1"); err != nil || !exists || !processed {
		t.Fatalf("UpdateStatus after Commit = (%v, %v, %v); want (true, true, nil)", exists, processed, err)
	}
	agents, err = log.PendingAgents(ctx, now)
	if err != nil || !reflect.DeepEqual(agents, []string{"agent-c"}) {
		t.Fatalf("PendingAgents after Commit = %v, %v; want [agent-c]", agents, err)
	}
	backlog, err := log.Unprocessed(ctx, "agent-c")
	if err != nil || len(backlog) != 1 || backlog[0].UpdateID != "u3" {
		t.Fatalf("Unprocessed(agent-c) after Commit = %+v, %v; want u3", backlog, err)
	}
}

// Failure list: a log without a configured read pool returns an error or an
// empty result from its read-only methods instead of falling back to db.
func TestSQLiteLogNilReadDBFallsBackToWriteDB(t *testing.T) {
	log := testLog(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	if log.reader() != log.db {
		t.Fatal("reader() without SetReadDB is not the write handle")
	}
	log.SetReadDB(nil)
	if log.reader() != log.db {
		t.Fatal("reader() after SetReadDB(nil) is not the write handle")
	}

	u := Update{UpdateID: "u-fallback", ToAgentID: "agent-fallback", Kind: "work", Content: "hello", CreatedAt: now}
	if ok, err := log.Append(ctx, u); err != nil || !ok {
		t.Fatalf("append = (%v, %v)", ok, err)
	}
	if err := log.SaveSnapshot(ctx, "agent-fallback", []byte("fallback-memory")); err != nil {
		t.Fatalf("save snapshot: %v", err)
	}
	agents, err := log.PendingAgents(ctx, now)
	if err != nil || !reflect.DeepEqual(agents, []string{"agent-fallback"}) {
		t.Fatalf("PendingAgents = %v, %v; want [agent-fallback]", agents, err)
	}
	if _, ok, err := log.NextDue(ctx, now); err != nil || ok {
		t.Fatalf("NextDue = (%v, %v); want (false, nil)", ok, err)
	}
	if epoch, err := log.Epoch(ctx, "agent-fallback"); err != nil || epoch != 0 {
		t.Fatalf("Epoch = (%d, %v); want (0, nil)", epoch, err)
	}
	if memory, err := log.LoadSnapshot(ctx, "agent-fallback"); err != nil || string(memory) != "fallback-memory" {
		t.Fatalf("LoadSnapshot = (%q, %v); want fallback-memory", memory, err)
	}
	if summary, err := log.UnprocessedSummary(ctx, now, 10); err != nil || summary.Due != 1 {
		t.Fatalf("UnprocessedSummary = %+v, %v; want due=1", summary, err)
	}
}
