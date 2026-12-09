package store

// ST5: the derived side tables. Ways it can fail, written before the code:
//
//  1. Today's records (no typed forecast fields, no typed notice bodies) fill
//     any table but og_commitment_links.
//  2. The link table and the scan it replaces disagree on a shape today's
//     records have (parent only, related only, both, repeated ids, a
//     disagreement, a legacy resolve, a report that merely links).
//  3. The link table misses a resolve the scan would see, or (above the scan's
//     window) the scan misses one the table sees and the report gets a second
//     mechanical resolve.
//  4. A forecast writes the wrong rows: one row per node, a cell-supplied
//     CommittedAt as the commit time, a horizon end that is not committed +
//     horizon, a collision superseding another, a renewal that closes the old
//     forecast instead of leaving it open to settle.
//  5. A self score closes a forecast (K3); a host settle or an external score
//     does not; a delegation's consuming score does not (N13).
//  6. The trust, raw_share and difference slices share a key, or a trust sum
//     counts a score twice on a re-applied record.
//  7. Reparent, retire and graphed records fold wrongly, or an older record
//     applied again overwrites a newer row.
//  8. The rebuild from og_objects differs from the live tables, or replays in
//     inbox seq order instead of commit order (V7).
//  9. A trusted mark outlives a head the table did not follow, or a table with
//     no mark is read.
// 10. A dropped record leaves rows, or the tables stay readable after it.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func stForecast(id, author, kind, horizon string, dist map[string]float64, nodes ...string) types.CommitmentRecord {
	rec := inboxRecord(id, author, "ledger:"+author)
	rec.Kind = types.CommitmentKindPrecommit
	refs := make([]types.NodeRef, 0, len(nodes))
	for _, n := range nodes {
		k, v, _ := strings.Cut(n, ":")
		refs = append(refs, types.NodeRef{Kind: k, ID: v})
	}
	rec.Precommit = &types.CommitmentPrecommit{Question: "q " + id, Distribution: dist, Resolver: "host:settle",
		ForecastKind: kind, Horizon: horizon, Nodes: refs}
	return rec
}

func stResolve(id, scorer, to, target, outcome string, scores ...types.CommitmentScore) types.CommitmentRecord {
	rec := inboxRecord(id, scorer, to)
	rec.Kind = types.CommitmentKindResolve
	rec.Resolve = &types.CommitmentResolve{Verdict: "settled", Outcome: outcome}
	rec.ParentID, rec.RelatedIDs = target, []string{target}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	rec.Observation = types.CommitmentObservation{Excerpt: "x", SourceRef: "raw:c", ObservedAt: at}
	rec.Provenance.ResolvedAt = at
	rec.Scores = scores
	return rec
}

func stNotice(id, from, to, body string) types.CommitmentRecord {
	rec := inboxNote(id, from, to)
	rec.Directive.Body = body
	return rec
}

// sideDump is every fold table, rows rendered and sorted, keyed by table.
func sideDump(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, table := range []string{"og_node_index", "og_desk_tree", "og_trust_sums", "og_commitment_links", "og_capture_graphed"} {
		rows, err := db.Query(`SELECT * FROM ` + table)
		if err != nil {
			t.Fatalf("dump %s: %v", table, err)
		}
		cols, _ := rows.Columns()
		var lines []string
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			parts := make([]string, len(cols))
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				parts[i] = fmt.Sprintf("%s=%v", cols[i], v)
			}
			lines = append(lines, strings.Join(parts, " "))
		}
		rows.Close()
		sortStrings(lines)
		out[table] = lines
	}
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func sideCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func mustRebuild(t *testing.T, s *Store) SideTablesRebuild {
	t.Helper()
	res, err := s.RebuildSideTables(context.Background())
	if err != nil {
		t.Fatalf("rebuild side tables: %v", err)
	}
	if !s.SideTablesReady() {
		t.Fatal("side tables not ready after a rebuild")
	}
	return res
}

// Failure 1: today's records fill nothing but the link table.
func TestSideTablesTodaysRecordsAreDormant(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ask := inboxAsk("d:ask", "texture:doc1", "research:doc1")
	mustCommitInbox(t, s, "d-1", nil, ask, inboxNote("d:note", "research:doc1", "texture:doc1"),
		inboxCast("d:cast", "management:owner", "texture:doc1", types.CommitmentCast{}))
	reply := inboxReport("d:reply", "research:doc1", "texture:doc1", false, types.CommitmentReport{})
	reply.RelatedIDs = []string{ask.RecordID}
	mustCommitInbox(t, s, "d-2", nil, reply)
	// A notice whose body is plain text, and one that is JSON without a kind.
	mustCommitInbox(t, s, "d-3", nil,
		stNotice("d:n1", "research:doc1", "texture:doc1", "trust me"),
		stNotice("d:n2", "research:doc1", "texture:doc1", `{"text":"hello"}`))
	res := stResolve("d:res", "texture:doc1", "research:doc1", ask.RecordID, "")
	res.Resolve.Outcome = ""
	mustCommitInbox(t, s, "d-4", nil, res)
	if _, err := s.AppendCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "d:legacy", Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: "a", CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)}}); err != nil {
		t.Fatal(err)
	}
	dump := sideDump(t, s.db)
	for _, table := range []string{"og_node_index", "og_desk_tree", "og_trust_sums", "og_capture_graphed"} {
		if len(dump[table]) != 0 {
			t.Fatalf("today's records filled %s: %v", table, dump[table])
		}
	}
	if len(dump["og_commitment_links"]) != 1 { // the one resolve, one target (parent and related are the same id)
		t.Fatalf("links = %v, want the one resolve's one link", dump["og_commitment_links"])
	}
}

// Failures 2 and 3: the table and the scan agree on today's shapes.
func TestSideTablesLinksAgreeWithTheScanOnTodaysShapes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	mk := func(id string) types.CommitmentRecord { return inboxAsk(id, "texture:doc1", "research:doc1") }
	asks := []string{"s:askA", "s:askB", "s:askC", "s:askD", "s:askE", "s:askF", "s:askG", "s:askH"}
	var batch []types.CommitmentRecord
	for _, id := range asks {
		batch = append(batch, mk(id))
	}
	mustCommitInbox(t, s, "sh-asks", nil, batch...)
	at := time.Now().UTC().Format(time.RFC3339Nano)
	// A: parent only.
	a := stResolve("s:resA", "texture:doc1", "research:doc1", "s:askA", "")
	a.Resolve.Outcome, a.RelatedIDs = "", nil
	// B: related only (a mechanical-resolve shape).
	b := stResolve("s:resB", "texture:doc1", "research:doc1", "s:askB", "")
	b.Resolve.Outcome, b.ParentID = "", ""
	// C: parent and a second related id, repeated.
	c := stResolve("s:resC", "texture:doc1", "research:doc1", "s:askC", "")
	c.Resolve.Outcome, c.RelatedIDs = "", []string{"s:askD", "s:askC", "s:askD"}
	// E: a disagreement is no resolve.
	e := inboxRecord("s:disE", "texture:doc1", "research:doc1")
	e.Kind = types.CommitmentKindDisagreement
	e.Disagreement = &types.CommitmentDisagreement{CommitmentID: "s:askE", ScorerVerdict: "x", ResolverVerdict: "y"}
	e.ParentID, e.RelatedIDs = "s:askE", []string{"s:askE"}
	// F: a legacy resolve (Kind resolve, ResolvedAt, no typed Resolve).
	f := inboxRecord("s:resF", "texture:doc1", "research:doc1")
	f.Kind = types.CommitmentKindResolve
	f.Provenance.ResolvedAt = at
	f.ParentID = "s:askF"
	// G: a resolve kind with no ResolvedAt and no typed body is no resolve.
	g := inboxRecord("s:resG", "texture:doc1", "research:doc1")
	g.Kind = types.CommitmentKindResolve
	g.ParentID = "s:askG"
	// H: a report that merely links.
	h := inboxReport("s:repH", "research:doc1", "texture:doc1", false, types.CommitmentReport{})
	h.RelatedIDs = []string{"s:askH"}
	mustCommitInbox(t, s, "sh-res", nil, a, b, c, e, f, g, h)
	mustRebuild(t, s)

	all, err := s.ListCommitmentRecords(ctx, inboxTestOwner, inboxTestComputer, "", 10000)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"s:askA": true, "s:askB": true, "s:askC": true, "s:askD": true, "s:askF": true}
	for _, id := range append(asks, "s:resA", "no-such-record") {
		scan := false
		for _, rec := range all {
			if commitmentRecordResolvesTarget(rec, id) {
				scan = true
			}
		}
		got, indexed, err := s.commitmentResolved(ctx, inboxTestOwner, inboxTestComputer, id)
		if err != nil || !indexed {
			t.Fatalf("%s: resolved %v indexed %v err %v", id, got, indexed, err)
		}
		if got != scan || scan != want[id] {
			t.Fatalf("%s: link table %v, scan %v, expected %v", id, got, scan, want[id])
		}
	}
}

// Failure 3, the cap: the scan sees the newest window only; the table is
// uncapped. Identical below the cap, one case above it where the table finds
// a link the scan missed.
func TestSideTablesLinksFindAResolveBeyondTheScanWindow(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	mustCommitInbox(t, s, "cap-ask", nil, inboxAsk("c:ask", "texture:doc1", "research:doc1"))
	res := stResolve("c:res", "texture:doc1", "research:doc1", "c:ask", "")
	res.Resolve.Outcome = ""
	mustCommitInbox(t, s, "cap-res", nil, res)
	time.Sleep(1100 * time.Millisecond) // the list is newest first at second precision
	var later []types.CommitmentRecord
	for i := 0; i < 6; i++ {
		later = append(later, inboxNote(fmt.Sprintf("c:n%d", i), "research:doc1", "texture:doc1"))
	}
	mustCommitInbox(t, s, "cap-later", nil, later...)
	mustRebuild(t, s)
	window, err := s.ListCommitmentRecords(ctx, inboxTestOwner, inboxTestComputer, "", 3) // a window of 3 in place of 10,000
	if err != nil {
		t.Fatal(err)
	}
	scanSees := false
	for _, rec := range window {
		if commitmentRecordResolvesTarget(rec, "c:ask") {
			scanSees = true
		}
	}
	if scanSees {
		t.Fatal("positive control: the small window should have missed the older resolve")
	}
	got, indexed, err := s.commitmentResolved(ctx, inboxTestOwner, inboxTestComputer, "c:ask")
	if err != nil || !got || !indexed {
		t.Fatalf("the link table did not find the resolve: %v %v %v", got, indexed, err)
	}
}

// Failure 3 on the real caller: a ready table answers mechanicalResolveForReport
// as the scan did, and an unready one falls back to the scan.
func TestMechanicalResolveUsesTheLinkTableAndFallsBackToTheScan(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ask := inboxAsk("m:ask", "texture:doc1", "research:doc1")
	mustCommitInbox(t, s, "m-ask", nil, ask)
	reply := inboxReport("m:reply", "research:doc1", "texture:doc1", false, types.CommitmentReport{})
	reply.RelatedIDs = []string{ask.RecordID}
	mustCommitInbox(t, s, "m-reply", nil, reply)
	stored, _ := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, reply.RecordID)
	for _, ready := range []bool{false, true} {
		if ready {
			mustRebuild(t, s)
		}
		mech, err := s.mechanicalResolveForReport(ctx, inboxTestOwner, inboxTestComputer, *stored, time.Now())
		if err != nil || mech == nil || mech.RecordID != reply.RecordID+":resolve:answered" {
			t.Fatalf("ready=%v: mech %+v %v", ready, mech, err)
		}
	}
	// Once the ask has a resolve, neither path mints a second.
	mustCommitInbox(t, s, "m-res", nil, stResolve("m:res", "texture:doc1", "research:doc1", ask.RecordID, ""))
	for _, ready := range []bool{true, false} {
		if !ready {
			s.side.withdraw(ctx, nil, "test")
		}
		mech, err := s.mechanicalResolveForReport(ctx, inboxTestOwner, inboxTestComputer, *stored, time.Now())
		if err != nil || mech != nil {
			t.Fatalf("ready=%v: a resolved ask got a second mechanical resolve: %+v %v", ready, mech, err)
		}
	}
}

func nodeRows(t *testing.T, db *sql.DB, where string, args ...any) []map[string]any {
	t.Helper()
	rows, err := db.Query(`SELECT canonical_id, node_key, author_desk, forecast_kind, horizon_end, open, superseded_by, matched, committed FROM og_node_index WHERE `+where+` ORDER BY canonical_id, node_key`, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var canon, key, author, kind, sup string
		var hz, open, matched, committed int64
		if err := rows.Scan(&canon, &key, &author, &kind, &hz, &open, &sup, &matched, &committed); err != nil {
			t.Fatal(err)
		}
		out = append(out, map[string]any{"canon": canon, "key": key, "author": author, "kind": kind, "hz": hz, "open": open, "sup": sup, "matched": matched, "committed": committed})
	}
	return out
}

// Failure 4.
func TestSideTablesForecastRows(t *testing.T) {
	s := openTestStore(t)
	mustRebuild(t, s)
	long := types.CommitmentRecord{}
	_ = long
	f1 := stForecast("f:1", "beat:b1", "prominence", "7d", map[string]float64{"up": 0.6, "flat": 0.4}, "story:s1", "entity:e1")
	f1.Provenance.CommittedAt = "2001-01-01T00:00:00Z" // a cell-supplied time must not be the commit time
	before := time.Now()
	mustCommitInbox(t, s, "fr-1", nil, f1)
	after := time.Now()
	rows := nodeRows(t, s.db, `1=1`)
	if len(rows) != 2 || rows[0]["key"] != "entity:e1" || rows[1]["key"] != "story:s1" {
		t.Fatalf("rows = %v, want one per node", rows)
	}
	for _, r := range rows {
		committed := time.Unix(0, r["committed"].(int64))
		if committed.Before(before.Add(-time.Second)) || committed.After(after.Add(time.Second)) {
			t.Fatalf("committed = %v, not the store's clock in [%v, %v]", committed, before, after)
		}
		if got := time.Duration(r["hz"].(int64) - r["committed"].(int64)); got != 7*24*time.Hour {
			t.Fatalf("horizon_end - committed = %v, want 7d", got)
		}
		if r["open"].(int64) != 1 || r["sup"] != "" || r["author"] != "beat:b1" || r["kind"] != "prominence" || r["matched"].(int64) != 0 {
			t.Fatalf("row = %v", r)
		}
	}
	// A renewal (same author, node set, kind, horizon) supersedes the head and
	// leaves open alone; another horizon, another node set or another author do not.
	f2 := stForecast("f:2", "beat:b1", "prominence", "7d", map[string]float64{"up": 0.7, "flat": 0.3}, "entity:e1", "story:s1")
	f3 := stForecast("f:3", "beat:b1", "prominence", "1d", map[string]float64{"up": 0.7, "flat": 0.3}, "story:s1", "entity:e1")
	f4 := stForecast("f:4", "beat:b1", "prominence", "7d", map[string]float64{"up": 0.7, "flat": 0.3}, "story:s1")
	f5 := stForecast("f:5", "beat:b2", "prominence", "7d", map[string]float64{"up": 0.7, "flat": 0.3}, "story:s1", "entity:e1")
	mustCommitInbox(t, s, "fr-2", nil, f2, f3, f4, f5)
	c1 := stForecast("f:c1", "capture:o", "collision", "7d", map[string]float64{"yes": 0.5, "no": 0.5}, "story:s1")
	c2 := stForecast("f:c2", "capture:o", "collision", "7d", map[string]float64{"yes": 0.5, "no": 0.5}, "story:s1")
	mustCommitInbox(t, s, "fr-3", nil, c1, c2)
	canon := func(id string) string {
		c, _ := lifecycleCanonicalID(ogKindCommitmentRecord, inboxTestOwner, inboxTestComputer, id)
		return c
	}
	for _, r := range nodeRows(t, s.db, `canonical_id = ?`, canon("f:1")) {
		if r["sup"] != canon("f:2") || r["open"].(int64) != 1 {
			t.Fatalf("f:1 row %v: want superseded by f:2 and still open", r)
		}
	}
	for _, id := range []string{"f:2", "f:3", "f:4", "f:5", "f:c1", "f:c2"} {
		for _, r := range nodeRows(t, s.db, `canonical_id = ?`, canon(id)) {
			if r["sup"] != "" {
				t.Fatalf("%s row %v superseded", id, r)
			}
		}
	}
	if dump := sideDump(t, s.db); len(dump["og_commitment_links"]) != 0 || len(dump["og_trust_sums"]) != 0 {
		t.Fatalf("a forecast alone filled links or trust: %v", dump)
	}
}

func score(self bool, probs map[string]float64) types.CommitmentScore {
	return types.CommitmentScore{ScorerModelID: "m", ScorerAgentID: "scorer:x", Self: self, Probabilities: probs, ScoredAt: time.Now().UTC().Format(time.RFC3339Nano)}
}

// Failure 5, and the superseded forecast still settling.
func TestSideTablesSettleAndGovernance(t *testing.T) {
	s := openTestStore(t)
	mustRebuild(t, s)
	canon := func(id string) string {
		c, _ := lifecycleCanonicalID(ogKindCommitmentRecord, inboxTestOwner, inboxTestComputer, id)
		return c
	}
	open := func(id string) int64 { return nodeRows(t, s.db, `canonical_id = ?`, canon(id))[0]["open"].(int64) }
	dist := map[string]float64{"yes": 0.8, "no": 0.2}
	mustCommitInbox(t, s, "g-1", nil,
		stForecast("g:old", "beat:b1", "child", "7d", dist, "story:s1"),
		stForecast("g:new", "beat:b1", "child", "7d", dist, "story:s1"),
		stForecast("g:self", "beat:b1", "read", "", dist, "story:s2"),
		stForecast("g:ext", "beat:b1", "read", "", dist, "story:s3"),
		stForecast("g:deleg", "texture:d1", "delegation_forecast", "7d", dist, "story:s4"),
		stForecast("g:deleg2", "texture:d1", "delegation_forecast", "7d", dist, "story:s5"),
		stForecast("g:ghost", "beat:b1", "read", "", dist, "story:s6"))
	// A host settle (no score) of the superseded forecast closes it; the head stays open.
	mustCommitInbox(t, s, "g-2", nil, stResolve("g:r1", "host:settle", "beat:b1", "g:old", "yes"))
	if open("g:old") != 0 || open("g:new") != 1 {
		t.Fatalf("host settle: old open=%d new open=%d, want 0 and 1", open("g:old"), open("g:new"))
	}
	// A self score alone never governs (K3); an external one does.
	mustCommitInbox(t, s, "g-3", nil, stResolve("g:r2", "beat:b1", "ledger:beat:b1", "g:self", "yes", score(true, dist)))
	if open("g:self") != 1 {
		t.Fatal("a self score closed a forecast")
	}
	mustCommitInbox(t, s, "g-4", nil, stResolve("g:r3", "capture:o", "beat:b1", "g:ext", "yes", score(false, map[string]float64{"yes": 0.5, "no": 0.5})))
	if open("g:ext") != 0 {
		t.Fatal("an external score did not close its forecast")
	}
	// A delegation's consuming score, written by the delegator, governs even
	// though it is a self score (N13); another desk's self score does not.
	mustCommitInbox(t, s, "g-5", nil, stResolve("g:r4", "texture:d1", "ledger:texture:d1", "g:deleg", "yes", score(true, dist)),
		stResolve("g:r5", "research:d1", "ledger:research:d1", "g:deleg2", "yes", score(true, dist)))
	if open("g:deleg") != 0 || open("g:deleg2") != 1 {
		t.Fatalf("delegation governance: deleg open=%d deleg2 open=%d, want 0 and 1", open("g:deleg"), open("g:deleg2"))
	}
	// A resolve of a target that is not a forecast, or not there, changes nothing.
	mustCommitInbox(t, s, "g-6", nil, stResolve("g:r6", "host:settle", "beat:b1", "no-such-forecast", "yes"))
	if open("g:ghost") != 1 {
		t.Fatal("an unrelated resolve closed a forecast")
	}
}

// Failure 6: slices keyed apart; sums counted once.
func TestSideTablesTrustRawShareAndDifference(t *testing.T) {
	s := openTestStore(t)
	mustRebuild(t, s)
	ctx := context.Background()
	f := stForecast("t:f", "beat:b1", "child", "7d", map[string]float64{"yes": 0.8, "no": 0.2}, "story:s1")
	f.Precommit.SourceID = "src1"
	mustCommitInbox(t, s, "t-1", nil, f)
	res := stResolve("t:r", "capture:o", "beat:b1", "t:f", "yes", score(false, map[string]float64{"yes": 0.5, "no": 0.5}))
	mustCommitInbox(t, s, "t-2", nil, res)
	var sum float64
	var n int64
	if err := s.db.QueryRow(`SELECT sum, n FROM og_trust_sums WHERE slice = 'trust' AND k1 = 'capture:o' AND k2 = 'beat:b1' AND k3 = 'child' AND k4 = 'src1'`).Scan(&sum, &n); err != nil || n != 1 || math.Abs(sum-0.8) > 1e-9 {
		t.Fatalf("trust row: sum %v n %v err %v", sum, n, err)
	}
	if err := s.db.QueryRow(`SELECT sum, n FROM og_trust_sums WHERE slice = 'difference' AND k1 = 'beat:b1' AND k2 = 'child'`).Scan(&sum, &n); err != nil || n != 1 || math.Abs(sum-(math.Log(0.8)-math.Log(0.5))) > 1e-9 {
		t.Fatalf("difference row: sum %v n %v err %v", sum, n, err)
	}
	// Re-applying the record (a replay of the same projection) counts nothing twice.
	obj, err := s.ogStore.GetObject(ctx, mustCanon(t, "t:r"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ogStore.PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT n FROM og_trust_sums WHERE slice = 'trust' AND k1 = 'capture:o'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("trust n after a rewrite = %v %v, want 1", n, err)
	}
	// raw_share is its own key, and survives the rebuild.
	tx, _ := s.db.Begin()
	if err := AddRawShare(ctx, tx, inboxTestOwner, inboxTestComputer, "beat:b1", 4, 1); err != nil {
		t.Fatal(err)
	}
	if err := AddRawShare(ctx, tx, inboxTestOwner, inboxTestComputer, "beat:b1", 6, 2); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var used, raw int64
	q := `SELECT used_total, raw_total FROM og_trust_sums WHERE slice = 'raw_share' AND k1 = 'beat:b1' AND k2 = '' AND k3 = '' AND k4 = ''`
	if err := s.db.QueryRow(q).Scan(&used, &raw); err != nil || used != 10 || raw != 3 {
		t.Fatalf("raw_share = %d, %d, %v", used, raw, err)
	}
	mustRebuild(t, s)
	if err := s.db.QueryRow(q).Scan(&used, &raw); err != nil || used != 10 || raw != 3 {
		t.Fatalf("raw_share after a rebuild = %d, %d, %v", used, raw, err)
	}
	// The Trust read: the newest trust notice of a key, one primary-key read.
	body := func(acc float64, n int) string {
		return fmt.Sprintf(`{"kind":"trust","truster":"capture:o","trustee":"beat:b1","claim_kind":"child","source_key":"src1","accuracy":%v,"accuracy_n":%d}`, acc, n)
	}
	mustCommitInbox(t, s, "t-3", nil, stNotice("t:n1", "management:owner", "ledger:capture:o", body(0.5, 4)))
	mustCommitInbox(t, s, "t-4", nil, stNotice("t:n2", "management:owner", "ledger:capture:o", body(0.9, 9)))
	row, found, err := s.NewestTrust(ctx, inboxTestOwner, inboxTestComputer, "capture:o", "beat:b1", "child", "src1")
	if err != nil || !found || row.NewestRecord != "t:n2" || row.NewestAccuracy == nil || *row.NewestAccuracy != 0.9 || row.NewestAccuracyN != 9 {
		t.Fatalf("newest trust = %+v %v %v", row, found, err)
	}
	if _, found, _ := s.NewestTrust(ctx, inboxTestOwner, inboxTestComputer, "capture:o", "beat:b1", "child", "other"); found {
		t.Fatal("a trust read found a row of another source key")
	}
}

func mustCanon(t *testing.T, id string) string {
	t.Helper()
	c, err := lifecycleCanonicalID(ogKindCommitmentRecord, inboxTestOwner, inboxTestComputer, id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Failure 7.
func TestSideTablesDeskTreeAndGraphed(t *testing.T) {
	s := openTestStore(t)
	mustRebuild(t, s)
	mustCommitInbox(t, s, "d-1", nil,
		stNotice("dt:r1", "offbeat:p1", "texture:doc1", `{"kind":"reparent","from":"offbeat:p1","to":"beat:b1"}`),
		stNotice("dt:g1", "host:graph-apply", "capture:o", `{"kind":"graphed","captures":["cap1","cap2"],"change":{"event_id":"e1"}}`))
	mustCommitInbox(t, s, "d-2", nil,
		stNotice("dt:r2", "beat:b1", "texture:doc1", `{"kind":"reparent","from":"beat:b1","to":"beat:b2"}`),
		stNotice("dt:g2", "host:graph-apply", "capture:o", `{"kind":"graphed","captures":["cap2","cap3"],"change":{}}`),
		stNotice("dt:x1", "management:owner", "beat:b9", `{"kind":"retire","why":"quiet"}`))
	var parent, kind string
	var open int
	if err := s.db.QueryRow(`SELECT parent, kind, open FROM og_desk_tree WHERE address = 'texture:doc1'`).Scan(&parent, &kind, &open); err != nil || parent != "beat:b2" || kind != "story" || open != 1 {
		t.Fatalf("story row = %q %q %d %v", parent, kind, open, err)
	}
	if err := s.db.QueryRow(`SELECT parent, kind, open FROM og_desk_tree WHERE address = 'beat:b9'`).Scan(&parent, &kind, &open); err != nil || kind != "beat" || open != 0 {
		t.Fatalf("retired row = %q %q %d %v", parent, kind, open, err)
	}
	var rec string
	if err := s.db.QueryRow(`SELECT graphed_record_id FROM og_capture_graphed WHERE capture_id = 'cap2'`).Scan(&rec); err != nil || rec != "dt:g1" {
		t.Fatalf("cap2 graphed by %q %v, want the first graphed record", rec, err)
	}
	if n := sideCount(t, s.db, `SELECT COUNT(*) FROM og_capture_graphed`); n != 3 {
		t.Fatalf("graphed rows = %d, want 3", n)
	}
	// An older record applied again does not overwrite the newer row.
	ctx := context.Background()
	old, err := s.ogStore.GetObject(ctx, mustCanon(t, "dt:r1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ogStore.PutObject(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT parent FROM og_desk_tree WHERE address = 'texture:doc1'`).Scan(&parent); err != nil || parent != "beat:b2" {
		t.Fatalf("an older reparent applied again moved the story to %q (%v)", parent, err)
	}
}

// Failure 8, V7: commit order, not inbox seq order.
func TestSideTablesRebuildEqualsLiveInCommitOrder(t *testing.T) {
	s := openTestStore(t)
	mustRebuild(t, s)
	dist := map[string]float64{"yes": 0.6, "no": 0.4}
	// f:early is the first forecast committed but the highest seq of its
	// inbox; f:late is committed later with seq 1 of another inbox.
	var pad []types.CommitmentRecord
	for i := 0; i < 4; i++ {
		pad = append(pad, inboxNote(fmt.Sprintf("o:pad%d", i), "research:doc1", "ledger:beat:b1"))
	}
	mustCommitInbox(t, s, "o-pad", nil, pad...)
	early := stForecast("o:early", "beat:b1", "child", "7d", dist, "story:s1")
	early.Inbox = "ledger:beat:b1"
	late := stForecast("o:late", "beat:b1", "child", "7d", dist, "story:s1")
	late.Inbox = "ledger:beat:b1-copy"
	mustCommitInbox(t, s, "o-early", nil, early)
	mustCommitInbox(t, s, "o-late", nil, late)
	mustCommitInbox(t, s, "o-res", nil, stResolve("o:res", "host:settle", "beat:b1", "o:early", "yes"),
		stNotice("o:rp", "offbeat:p1", "texture:doc1", `{"kind":"reparent","from":"offbeat:p1","to":"beat:b1"}`))
	var seqEarly, seqLate int64
	s.db.QueryRow(`SELECT json_extract(b.body, '$.inbox_seq') FROM og_objects h JOIN og_bodies b USING (obj_id) WHERE h.canonical_id = ?`, mustCanon(t, "o:early")).Scan(&seqEarly)
	s.db.QueryRow(`SELECT json_extract(b.body, '$.inbox_seq') FROM og_objects h JOIN og_bodies b USING (obj_id) WHERE h.canonical_id = ?`, mustCanon(t, "o:late")).Scan(&seqLate)
	if seqEarly <= seqLate {
		t.Fatalf("setup: early seq %d is not above late seq %d", seqEarly, seqLate)
	}
	live := sideDump(t, s.db)
	for _, r := range nodeRows(t, s.db, `canonical_id = ?`, mustCanon(t, "o:early")) {
		if r["sup"] != mustCanon(t, "o:late") || r["open"].(int64) != 0 {
			t.Fatalf("live row %v: want superseded by o:late and settled", r)
		}
	}
	res := mustRebuild(t, s)
	if res.Records == 0 {
		t.Fatal("rebuild folded nothing")
	}
	rebuilt := sideDump(t, s.db)
	if !reflect.DeepEqual(live, rebuilt) {
		t.Fatalf("rebuild differs from live:\nlive    %v\nrebuilt %v", live, rebuilt)
	}
}

// Failure 8 on the projector: the live projection, the boot replay and the
// rebuild write the same tables, and the mark follows the head (failure 9).
func TestSideTablesProjectorReplayAndRebuildAgree(t *testing.T) {
	h := newMarksHarness(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	recOp := func(rec types.CommitmentRecord, at time.Time) computerevent.ProjectionOp {
		obj, err := lifecycleObject(ogKindCommitmentRecord, "owner-1", h.computerID, rec.RecordID, rec,
			map[string]any{"record_id": rec.RecordID}, at, at)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(obj)
		return computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: raw}
	}
	dist := map[string]float64{"yes": 0.7, "no": 0.3}
	f1 := stForecast("p:f1", "beat:b1", "prominence", "30d", dist, "story:s1", "entity:e1")
	f2 := stForecast("p:f2", "beat:b1", "prominence", "30d", dist, "entity:e1", "story:s1")
	ask := inboxAsk("p:ask", "texture:doc1", "research:doc1")
	res := stResolve("p:res", "host:settle", "beat:b1", "p:f1", "yes")
	rp := stNotice("p:rp", "offbeat:p1", "texture:doc1", `{"kind":"reparent","from":"offbeat:p1","to":"beat:b1"}`)
	rp.Inbox = "texture:doc1"
	ans := stResolve("p:ans", "texture:doc1", "research:doc1", "p:ask", "")
	ans.Resolve.Outcome = ""
	for i, rec := range []types.CommitmentRecord{f1, f2, ask, res, rp, ans} {
		if err := h.finalize(recOp(rec, at.Add(time.Duration(i)*time.Second))); err != nil {
			t.Fatalf("finalize %s: %v", rec.RecordID, err)
		}
	}
	live := sideDump(t, h.s.db)
	if len(live["og_node_index"]) != 4 || len(live["og_commitment_links"]) != 2 || len(live["og_desk_tree"]) != 1 {
		t.Fatalf("live tables = %v", live)
	}
	// Maintained live, then never rebuilt: not trusted until the rebuild.
	if h.s.SideTablesReady() {
		t.Fatal("tables are ready on a store that never rebuilt or trusted a mark")
	}
	mustRebuild(t, h.s)
	if got := sideDump(t, h.s.db); !reflect.DeepEqual(live, got) {
		t.Fatalf("rebuild differs from the live projector:\nlive    %v\nrebuilt %v", live, got)
	}
	// The next head-moving transaction stamps the mark; a reopen then trusts it.
	if err := h.finalize(h.op("choir.run", "run-x", map[string]any{"agent_id": "a"}, `{}`, at)); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	if !h.s.SideTablesReady() {
		t.Fatal("a mark stamped at the store's head was not trusted at open")
	}
	if got := sideDump(t, h.s.db); !reflect.DeepEqual(live, got) {
		t.Fatal("tables changed across a reopen")
	}
	// A writer that moves the head without stamping (an older binary) leaves a
	// mark for a head that is gone: the next open does not trust it.
	statePath := h.s.statePath
	h.closeStore()
	raw, err := sql.Open("sqlite", dbx.SQLiteDSN(statePath, dbx.SQLiteOptions{}, false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE computer_event_projection_heads SET sequence = sequence + 1`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	s2, err := Open(h.path)
	if err != nil {
		t.Fatal(err)
	}
	h.s = s2
	if s2.SideTablesReady() {
		t.Fatal("a mark for a head the store moved past was trusted")
	}
	if _, found, _ := s2.NewestTrust(ctx, "owner-1", h.computerID, "a", "b", "c", ""); found {
		t.Fatal("an unready table answered a trust read")
	}
	// The boot replay of the same projections into a fresh store makes the same rows.
	fresh := newMarksHarness(t)
	for i, rec := range []types.CommitmentRecord{f1, f2, ask, res, rp, ans} {
		fresh.replay(recOp(rec, at.Add(time.Duration(i)*time.Second)))
	}
	if got := sideDump(t, fresh.s.db); !reflect.DeepEqual(live, got) {
		t.Fatalf("boot replay differs from live:\nlive   %v\nreplay %v", live, got)
	}
}

// Failure 10.
func TestSideTablesDropWithdrawsAndRebuildRestores(t *testing.T) {
	s := openTestStore(t)
	mustRebuild(t, s)
	ctx := context.Background()
	dist := map[string]float64{"yes": 0.7, "no": 0.3}
	mustCommitInbox(t, s, "x-1", nil, stForecast("x:f", "beat:b1", "child", "7d", dist, "story:s1"), inboxAsk("x:ask", "texture:doc1", "research:doc1"))
	mustCommitInbox(t, s, "x-2", nil, stResolve("x:res", "host:settle", "beat:b1", "x:f", "yes"))
	if err := s.ogStore.DeleteObject(ctx, mustCanon(t, "x:f")); err != nil {
		t.Fatal(err)
	}
	if s.SideTablesReady() {
		t.Fatal("the tables stayed readable after a record with side rows was dropped")
	}
	if n := sideCount(t, s.db, `SELECT COUNT(*) FROM og_node_index WHERE canonical_id = ?`, mustCanon(t, "x:f")); n != 0 {
		t.Fatalf("a dropped record left %d node rows", n)
	}
	mustRebuild(t, s)
	if n := sideCount(t, s.db, `SELECT COUNT(*) FROM og_commitment_links`); n != 1 {
		t.Fatalf("links after the rebuild = %d, want the resolve's one", n)
	}
	// Positive control for the withdrawal: a record with no side rows drops quietly.
	if err := s.ogStore.DeleteObject(ctx, mustCanon(t, "x:ask")); err != nil {
		t.Fatal(err)
	}
	if !s.SideTablesReady() {
		t.Fatal("dropping a record with no side rows withdrew the tables")
	}
	_ = objectgraph.SideTableNames
}
