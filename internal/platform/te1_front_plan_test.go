package platform

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/te1"
)

// Invariant 1, Postgres half: on a corpus where captures outnumber
// publications by orders of magnitude, the opinion section and the front-page
// windows are served by the planner's own choice (no forced settings), with no
// sequential scan of og_objects and, for the opinion section, no walk of the
// updated_at index over every kind.
//
// Failure list: ?section=opinion walks idx_og_objects_updated backward through
// captures until the proxy's deadline (502 on staging, 2026-12-21); an empty
// section or a cursor changes the plan back; a front window reads the table.

// te1Plan is EXPLAIN with the planner's defaults, after ANALYZE.
func te1Plan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "EXPLAIN "+query, args...)
	if err != nil {
		t.Fatalf("explain %q: %v", query, err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// te1OpinionPlanViolations names the traps a front query plan can fall into.
func te1OpinionPlanViolations(plan string) []string {
	var bad []string
	for _, trap := range []string{"Seq Scan on og_objects", "idx_og_objects_updated"} {
		if strings.Contains(plan, trap) {
			bad = append(bad, trap+":\n"+plan)
		}
	}
	return bad
}

func TestTE1_FrontQueriesKeepTheirPlanOnACaptureHeavyCorpus(t *testing.T) {
	t.Parallel()
	_, store := newOpinionService(t)
	ctx := context.Background()
	db := store.corpus()
	base := time.Now().UTC().Truncate(time.Second)
	for _, seed := range []string{
		`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.web_capture:o:' || lpad(g::text, 6, '0'), 'choir.web_capture', 'o', 'c', '', 'h' || g, NULL, '', 0, '{}',
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, FALSE, '' FROM generate_series(1, 12000) g`,
		`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.publication:o:' || lpad(g::text, 4, '0'), 'choir.publication', 'o', '', '', 'h' || g, NULL, '', 0,
			json_build_object('publish_mode', CASE WHEN g % 100 = 0 THEN 'opinion' ELSE 'auto' END)::text,
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, FALSE, '' FROM generate_series(1, 300) g`,
	} {
		if _, err := db.ExecContext(ctx, seed, base, base); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	if _, err := db.ExecContext(ctx, `ANALYZE og_objects`); err != nil {
		t.Fatal(err)
	}

	var violations []string
	cursor := &frontCursor{UpdatedAt: base.Unix(), CanonicalID: "obj:choir.publication:o:0000"}
	for name, after := range map[string]*frontCursor{"first page": nil, "after a cursor": cursor} {
		query, args := frontOpinionPublicationSQL(after, 25)
		for _, v := range te1OpinionPlanViolations(te1Plan(t, db, query, args...)) {
			violations = append(violations, "opinion "+name+": "+v)
		}
	}
	// Every window the front-page read asks for, to the last (unbounded) one.
	windows := 0
	if _, err := readNewestWindows(ctx, base, 25, func(w newestWindow, want int) (int, error) {
		windows++
		query, args := frontPublicationWindowSQL(nil, w, want)
		if plan := te1Plan(t, db, query, args...); strings.Contains(plan, "Seq Scan on og_objects") {
			violations = append(violations, "front window reads the table:\n"+plan)
		}
		return 0, nil
	}); err != nil {
		t.Fatal(err)
	}
	if windows == 0 {
		t.Fatal("no front window was planned")
	}
	te1.Verdict(t, "front-opinion-planner-trap", violations)
}

// Fault injection: without the MATERIALIZED fence the planner falls into the
// trap on this corpus, so the gate above can fail.
func TestTE1_FrontPlanGateCatchesTheUnfencedOpinionQuery(t *testing.T) {
	t.Parallel()
	_, store := newOpinionService(t)
	ctx := context.Background()
	db := store.corpus()
	base := time.Now().UTC().Truncate(time.Second)
	if _, err := db.ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:' || CASE WHEN g <= 300 THEN 'choir.publication' ELSE 'choir.web_capture' END || ':o:' || g,
			CASE WHEN g <= 300 THEN 'choir.publication' ELSE 'choir.web_capture' END, 'o', '', '', 'h' || g, NULL, '', 0, '{"publish_mode":"auto"}',
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, FALSE, '' FROM generate_series(1, 12300) g`, base, base); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `ANALYZE og_objects`); err != nil {
		t.Fatal(err)
	}
	query, args := frontOpinionPublicationSQL(nil, 25)
	unfenced := strings.Replace(query, " MATERIALIZED", " NOT MATERIALIZED", 1)
	if unfenced == query {
		t.Fatal("the opinion query has no MATERIALIZED fence to remove")
	}
	if len(te1OpinionPlanViolations(te1Plan(t, db, unfenced, args...))) == 0 {
		t.Fatal("the unfenced opinion query passed the gate")
	}
}
