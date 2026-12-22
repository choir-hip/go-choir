package actor

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/te1"
)

// Invariant 1 (actor mailbox): every read the dispatcher and /health poll is a
// seek on a skewed backlog, many processed rows and few pending. The SQL is
// recorded from the real methods, so a rewrite of a query is checked too.
//
// Failure list: a predicate that walks actor_updates (the December 2026
// redrive-family OR/LIKE); a plan that holds only on an empty table; a wrong
// answer bought by the seek.
func TestTE1_ActorPollReadsSeekOnSkewedBacklog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "actor.db")
	rec := te1.Record(t, dbx.SQLiteDSN(path, dbx.SQLiteOptions{}, false))
	rec.DB.SetMaxOpenConns(1)
	log, err := NewSQLiteLog(rec.DB)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := rec.DB.ExecContext(ctx, `
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 4000)
INSERT INTO actor_updates (update_id, to_agent_id, created_at, processed_at)
SELECT 'hist-' || i, 'busy', ?, ? FROM n`, now, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"u1", "u1#redrive-1"} {
		if _, err := log.Append(ctx, Update{UpdateID: id, ToAgentID: "busy", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	rec.Reset()

	size, pending, err := log.RedriveFamilyStatus(ctx, "busy", "u1")
	if err != nil || size != 2 || !pending {
		t.Fatalf("family = (%d, %v, %v), want (2, true)", size, pending, err)
	}
	if _, _, err := log.UpdateStatus(ctx, "busy", "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := log.Unprocessed(ctx, "busy"); err != nil {
		t.Fatal(err)
	}
	if _, err := log.PendingAgents(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := log.NextDue(ctx, now); err != nil {
		t.Fatal(err)
	}

	stmts := rec.Selects()
	if len(stmts) < 5 {
		t.Fatalf("recorded %d reads, want the five poll reads: %q", len(stmts), stmts)
	}
	var violations []string
	for _, q := range stmts {
		for _, line := range te1.Scans(t, rec.DB, []string{"actor_updates"}, q) {
			violations = append(violations, line+" <= "+q)
		}
	}
	te1.Verdict(t, "actor-redrive-scan", violations)
}

// Fault injection: the pre-fix redrive read is what the gate must refuse.
func TestTE1_ActorGateRefusesTheDecemberRedriveScan(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "actor.db")
	rec := te1.Record(t, dbx.SQLiteDSN(path, dbx.SQLiteOptions{}, false))
	if _, err := NewSQLiteLog(rec.DB); err != nil {
		t.Fatal(err)
	}
	const broken = `SELECT processed_at IS NULL FROM actor_updates WHERE to_agent_id = ? AND (update_id = ? OR update_id LIKE ?)`
	if len(te1.Scans(t, rec.DB, []string{"actor_updates"}, broken)) == 0 {
		t.Fatal("the December 2026 redrive scan passed the gate")
	}
}
