package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/selfdev"
)

// The pending-mutation count /health makes must use the partial index of
// pending rows, never walk a computer's history of completed mutations.
func TestCountPendingAgentMutationsUsesThePendingIndex(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+countPendingAgentMutationsSQL, "owner", "computer")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "; ")
	if !strings.Contains(joined, "INDEX idx_texture_mutations_pending ") || strings.Contains(joined, "SCAN") {
		t.Fatalf("plan = %q, want a search of idx_texture_mutations_pending", joined)
	}
}

// An existing store gains the pending index at the next Open.
func TestOpenAddsThePendingMutationIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP INDEX idx_texture_mutations_pending`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_texture_mutations_pending'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("pending index after reopen = %d, %v", n, err)
	}
}

// /health's store reads must answer while a write transaction holds the single
// write connection: none of them may queue on it, so none can be cancelled on
// it (which closes the connection and its page cache).
func TestHeadAndHealthReadsAnswerWhileTheWriteConnectionIsHeld(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateAgentMutation(ctx, AgentMutation{DocID: "d", RunID: "r", OwnerID: "owner", ComputerID: "computer", State: "pending", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	operations, err := selfdev.NewStore(s, s)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO store_meta (key, value) VALUES ('held', '1')`); err != nil {
		t.Fatal(err)
	}

	read := func(name string, fn func(context.Context) error) {
		t.Helper()
		bounded, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if err := fn(bounded); err != nil {
			t.Errorf("%s behind a held write connection: %v", name, err)
		}
	}
	read("CountPendingAgentMutations", func(c context.Context) error {
		count, err := s.CountPendingAgentMutations(c, "owner", "computer")
		if err == nil && count != 1 {
			t.Errorf("pending = %d, want 1", count)
		}
		return err
	})
	read("Head", func(c context.Context) error {
		_, err := s.Head(c, "computer")
		return err
	})
	read("selfdev ListByStates", func(c context.Context) error {
		_, err := operations.ListByStates(c, "computer", selfdev.StateExecuting, selfdev.StateAccepted)
		return err
	})
}
