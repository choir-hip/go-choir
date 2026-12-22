package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/te1"
)

// Invariant 1 (guest store): the reads /health and the desks poll stay seeks on
// a skewed store: thousands of completed mutations beside a few pending ones,
// and an object table dominated by captures the query does not want.
//
// Failure list: the pending count walks a computer's mutation history (the
// December 2026 /health stall); a metadata list walks og_objects; the pending
// count is right only because the fixture is empty.
func TestTE1_HealthCountAndObjectListsSeekOnSkewedStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 5000)
INSERT INTO texture_agent_mutations (doc_id, loop_id, owner_id, computer_id, state, created_at, completed_at)
SELECT 'doc-' || i, 'run-' || i, 'owner', 'computer', 'completed', ?, ? FROM n`, now, now); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{"p1", "p2", "p3"} {
		if err := s.CreateAgentMutation(ctx, AgentMutation{DocID: run, RunID: run, OwnerID: "owner", ComputerID: "computer", State: "pending", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 8000)
INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, content_hash, metadata, created_at, updated_at)
SELECT 'obj:choir.web_capture:owner:' || i, 'choir.web_capture', 'owner', 'computer', 'h' || i, '{}', ?, ? FROM n`, now, now); err != nil {
		t.Fatal(err)
	}

	count, err := s.CountPendingAgentMutations(ctx, "owner", "computer")
	if err != nil || count != 3 {
		t.Fatalf("pending = (%d, %v), want 3", count, err)
	}
	var violations []string
	plan := dbxplan.Plan(t, s.ReadDB(), countPendingAgentMutationsSQL, "owner", "computer")
	if !strings.Contains(plan, "idx_texture_mutations_pending") && !strings.Contains(plan, "state=?") {
		violations = append(violations, "the pending count does not seek on state: "+plan)
	}

	// The object lists are recorded from the object store's own methods.
	rec := te1.Record(t, dbx.SQLiteDSN(StateDBPath(s.path), dbx.SQLiteOptions{}, true))
	og := objectgraph.NewSQLStore(rec.DB)
	rec.Reset()
	if _, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: "choir.run", OwnerID: "owner", ComputerID: "computer", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := og.ListObjectsByMetadata(ctx, "choir.run", "$.trajectory_id", "t1", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := og.ListObjectsByKindOwnerComputerPage(ctx, "choir.run", "owner", "computer", "", 10); err != nil {
		t.Fatal(err)
	}
	if len(rec.Selects()) < 3 {
		t.Fatalf("recorded %q, want the three list reads", rec.Selects())
	}
	for _, q := range rec.Selects() {
		for _, line := range te1.Scans(t, s.ReadDB(), []string{"og_objects", "h"}, q) {
			violations = append(violations, line+" <= "+q)
		}
	}
	te1.Verdict(t, "health-pending-count-scan", violations)
}
