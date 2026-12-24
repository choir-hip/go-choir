package platform

// Failure list for the story vector sweep, written before the code:
//
//   S1  The story sweep's DELETE checks `pub` and `pe` with EXISTS subqueries
//       the planner turns into hashed SubPlans over all of og_objects and
//       og_edges: `Seq Scan on og_objects pub` (5.3M rows) and `Seq Scan on
//       og_edges pe` (4.1M rows) on Node B. Adding the publication kind and
//       fencing the policy subquery makes every probe an index read, with the
//       same rows deleted.
//   S2  The story sweep runs on every vector pass, even when no story changed
//       and its previous sweep matched nothing. It runs at most hourly or when
//       the publication/version mark changed; the capture sweep stays on each
//       pass.
//   S3  The sweep's answers are unchanged: on one fixture every withdrawn,
//       tombstoned, routeless, missing, and policy-refused version is deleted
//       and every eligible version is kept, exactly as the old predicate.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const oldVecStoryEligibleSQL = `(EXISTS (SELECT 1 FROM og_objects ver WHERE ver.canonical_id = v.version_id AND NOT ver.tombstone)
	AND EXISTS (SELECT 1 FROM og_objects pub WHERE pub.canonical_id = v.story_id AND NOT pub.tombstone
		AND pub.metadata::jsonb->>'state' = 'published' AND btrim(COALESCE(pub.metadata::jsonb->>'route_path', '')) <> '')
	AND NOT EXISTS (SELECT 1 FROM og_edges pe JOIN og_objects po ON po.canonical_id = pe.to_id
		WHERE pe.from_id = v.version_id AND pe.kind = 'has_policy' AND NOT pe.tombstone
		AND CASE WHEN NOT pg_input_is_valid(po.metadata, 'jsonb') THEN true
			WHEN NOT pg_input_is_valid(COALESCE(po.metadata::jsonb->>'access_policy_json', ''), 'jsonb') THEN true
			WHEN COALESCE(po.metadata::jsonb->>'access_policy_json', '') = '' THEN true
			ELSE NOT (lower(btrim(COALESCE((po.metadata::jsonb->>'access_policy_json')::jsonb->>'visibility', ''))) = 'public'
				AND lower(btrim(COALESCE((po.metadata::jsonb->>'access_policy_json')::jsonb->>'route', ''))) IN ('', 'public')) END))`

func TestStoryVectorSweepDeleteUsesIndexesForPublicationsAndPolicies(t *testing.T) {
	f := newVecFixture(t)
	if err := f.store.ensureVectorTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	// On empty tables every plan costs nothing and the planner's choice is
	// arbitrary; these rows make a full read cost more than a probe, as on
	// Node B.
	for _, q := range []string{
		`INSERT INTO og_objects (canonical_id, object_kind, owner_id, content_hash, metadata, created_at, updated_at)
			SELECT 'obj:' || k || ':o:' || lpad(g::text, 8, '0'), k, 'o', 'h', '{}', now(), now()
			FROM (SELECT g, CASE WHEN g % 100 = 0 THEN 'choir.publication' WHEN g % 100 = 1 THEN 'choir.publication_version' ELSE 'choir.filler' END AS k
				FROM generate_series(1, 20000) g) r`,
		`INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at)
			SELECT 'plan-edge-' || g, 'plan-from-' || g, 'plan-to-' || g, CASE WHEN g % 100 = 0 THEN 'has_policy' ELSE 'cites' END, '{}', now()
			FROM generate_series(1, 20000) g`,
		`INSERT INTO vec_story_passages (story_id, version_id, ordinal, text_sha, day, model, embedding, refused, embedded_on)
			SELECT 'plan-story-' || g, 'plan-version-' || g, 0, 'sha', now()::date, 'm', NULL, 'plan', now()::date
			FROM generate_series(1, 20000) g`,
	} {
		if _, err := f.store.corpus().ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	plan := explainPlan(t, f.store.corpus(), storyVectorSweepDeleteSQL())
	// The version check (alias ver) probes by primary key. Postgres 18 may
	// still read it whole on a table this small, so it is not asserted here.
	for _, bad := range []string{"Seq Scan on og_objects pub", "Seq Scan on og_objects po", "Seq Scan on og_edges"} {
		if strings.Contains(plan, bad) {
			t.Fatalf("the story sweep still reads a full table (%s):\n%s", bad, plan)
		}
	}
	for _, want := range []string{"idx_og_objects_kind_owner"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("the story sweep does not use %s:\n%s", want, plan)
		}
	}
	if !strings.Contains(plan, "idx_og_edges_from") && !strings.Contains(plan, "idx_og_edges_to_kind") {
		t.Fatalf("the story sweep does not use a policy edge index:\n%s", plan)
	}
}

func TestStoryVectorSweepDeletesExactlyTheRowsTheOldPredicateWould(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	db := f.store.corpus()
	now := time.Now().UTC().Truncate(time.Second)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	obj := func(id, kind string, meta map[string]any, tomb bool) {
		t.Helper()
		raw, _ := json.Marshal(meta)
		mustExec(`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
			VALUES (?, ?, 'owner-a', 'computer-a', '', 'h', '{}', '', 2, ?, ?, ?, ?, '')`, id, kind, string(raw), now, now, tomb)
	}
	edge := func(id, from, to, kind string, tomb bool) {
		t.Helper()
		mustExec(`INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at, tombstone) VALUES (?, ?, ?, ?, '{}', ?, ?)`, id, from, to, kind, now, tomb)
	}
	vector := func(story, ver string) {
		t.Helper()
		mustExec(`INSERT INTO vec_story_passages (story_id, version_id, ordinal, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, 0, 'sha', ?::date, 'm', NULL, '', ?::date)`, story, ver, now, now)
	}
	type c struct {
		name, pubMeta, ver           string
		pubTomb, verTomb, missingVer bool
		policyMeta                   string
		policyTomb                   bool
		wantKeep                     bool
	}
	cases := []c{
		{name: "good", pubMeta: `{"state":"published","route_path":"/pub/good"}`, wantKeep: true},
		{name: "withdrawn", pubMeta: `{"state":"withdrawn","route_path":"/pub/w"}`},
		{name: "noroute", pubMeta: `{"state":"published","route_path":""}`},
		{name: "tombpub", pubMeta: `{"state":"published","route_path":"/pub/t"}`, pubTomb: true},
		{name: "tombver", pubMeta: `{"state":"published","route_path":"/pub/tv"}`, verTomb: true},
		{name: "missingver", pubMeta: `{"state":"published","route_path":"/pub/m"}`, missingVer: true},
		{name: "policygood", pubMeta: `{"state":"published","route_path":"/pub/pg"}`, policyMeta: `{"access_policy_json":"{\"visibility\":\"public\",\"route\":\"public\"}"}`, wantKeep: true},
		{name: "policypriv", pubMeta: `{"state":"published","route_path":"/pub/pp"}`, policyMeta: `{"access_policy_json":"{\"visibility\":\"private\"}"}`},
		{name: "policymalformed", pubMeta: `{"state":"published","route_path":"/pub/pm"}`, policyMeta: `{"access_policy_json":"[1,"}`},
		{name: "policyemptyaccess", pubMeta: `{"state":"published","route_path":"/pub/pe"}`, policyMeta: `{}`},
		{name: "policybadjsonfield", pubMeta: `{"state":"published","route_path":"/pub/pb"}`, policyMeta: `{"access_policy_json":"{not json"}`},
		{name: "policytomb", pubMeta: `{"state":"published","route_path":"/pub/pt"}`, policyMeta: `{"access_policy_json":"{\"visibility\":\"private\"}"}`, policyTomb: true, wantKeep: true},
	}
	for i, c := range cases {
		pubID := "obj:choir.publication:test:" + c.name
		verID := "obj:choir.publication_version:test:" + c.name
		raw := map[string]any{}
		_ = json.Unmarshal([]byte(c.pubMeta), &raw)
		obj(pubID, "choir.publication", raw, c.pubTomb)
		if !c.missingVer {
			obj(verID, "choir.publication_version", map[string]any{"publication_version_id": c.name}, c.verTomb)
		}
		if c.policyMeta != "" {
			polID := "obj:choir.access_policy:test:" + c.name
			mustExec(`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
				VALUES (?, 'choir.access_policy', 'owner-a', 'computer-a', '', 'h', '{}', '', 2, ?, ?, ?, ?, '')`, polID, c.policyMeta, now, now, c.policyTomb)
			edge("edge-pol-"+c.name, verID, polID, "has_policy", false)
		}
		vector(pubID, verID)
		_ = i
	}
	removedBy := func(pred string) []string {
		t.Helper()
		rows, err := db.QueryContext(ctx, `SELECT story_id || '|' || version_id FROM vec_story_passages v WHERE NOT `+pred+` ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out = append(out, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := removedBy(oldVecStoryEligibleSQL)
	got := removedBy(vecStoryEligibleSQL)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("new predicate deletes %v, old deletes %v", got, want)
	}
	removed, err := f.store.sweepVectors(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if removed != len(want) {
		t.Fatalf("sweep removed %d rows, want %d (%v)", removed, len(want), want)
	}
	var left []string
	rows, err := db.QueryContext(ctx, `SELECT story_id FROM vec_story_passages ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, strings.TrimPrefix(id, "obj:choir.publication:test:"))
	}
	if strings.Join(left, ",") != "good,policygood" {
		t.Fatalf("kept rows %v", left)
	}
}

func TestVectorStorySweepSkipsUnchangedStoriesWithinTheHour(t *testing.T) {
	f := newVecFixture(t)
	f.story(t, "doc-a", 1, "Harbor reopens", storyText("harbor"), time.Time{})
	f.pass(t)
	if f.count(t, "vec_story_passages") != 4 {
		t.Fatalf("fixture embedded %d passages, want 4", f.count(t, "vec_story_passages"))
	}
	if f.svc.storySweepAt.IsZero() {
		t.Fatal("the first pass did not record when the story sweep ran")
	}
	// Withdraw without moving the publication/version mark; the search
	// predicate already hides it, and the hourly sweep removes the stale row.
	ident, _ := publicationIdentityFor("paper-owner", "doc-a")
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', '"withdrawn"')::text WHERE canonical_id = ?`, ident.CanonicalID); err != nil {
		t.Fatal(err)
	}
	res := f.pass(t)
	if res.Removed != 0 || f.count(t, "vec_story_passages") != 4 {
		t.Fatalf("story sweep ran inside the hour with an unchanged mark: %+v rows=%d", res, f.count(t, "vec_story_passages"))
	}
	f.svc.storySweepAt = time.Now().Add(-2 * time.Hour)
	res = f.pass(t)
	if res.Removed != 4 || f.count(t, "vec_story_passages") != 0 {
		t.Fatalf("hourly story sweep did not remove the withdrawn rows: %+v rows=%d", res, f.count(t, "vec_story_passages"))
	}
}

func TestVectorStorySweepRunsWhenTheStoryMarkChanges(t *testing.T) {
	f := newVecFixture(t)
	f.story(t, "doc-a", 1, "Harbor reopens", storyText("harbor"), time.Time{})
	f.story(t, "doc-b", 1, "Bridge closes", storyText("bridge"), time.Time{})
	f.pass(t)
	identA, _ := publicationIdentityFor("paper-owner", "doc-a")
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', '"withdrawn"')::text WHERE canonical_id = ?`, identA.CanonicalID); err != nil {
		t.Fatal(err)
	}
	// A new story changes the publication/version mark before the hour.
	f.story(t, "doc-c", 1, "Canal dredged", storyText("canal"), time.Time{})
	res := f.pass(t)
	if res.Removed != 4 || f.count(t, "vec_story_passages") != 8 {
		t.Fatalf("changed story mark did not sweep the withdrawn rows: %+v rows=%d", res, f.count(t, "vec_story_passages"))
	}
}
