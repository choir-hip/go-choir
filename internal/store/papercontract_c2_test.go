//go:build papercontract

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	_ "modernc.org/sqlite"
)

// Paper contract C2 (ForecastCore). Each test pushes a proposed T4 record
// through the path that exists today and asserts what happens today.

func c2Forecast(id, author string, kind types.PaperC2ForecastKind, dist map[string]float64) types.CommitmentRecord {
	rec := inboxRecord(id, author, "ledger:"+author)
	rec.Kind = types.CommitmentKindPrecommit
	rec.Precommit = &types.CommitmentPrecommit{Question: "forecast " + string(kind), Distribution: dist,
		Resolver: types.PaperC2ResolverFor(kind, "texture:delegate")}
	rec.SubjectRefs = types.PaperC2ForecastRefs(kind, author, "7d", "story:doc1")
	return rec
}

func c2Resolve(id, scorer, to, target, verdict string, class types.DiscrepancyClass, at time.Time) types.CommitmentRecord {
	rec := inboxRecord(id, scorer, to)
	rec.Kind = types.CommitmentKindResolve
	rec.Resolve = &types.CommitmentResolve{Verdict: verdict}
	rec.Discrepancy = class
	rec.ParentID, rec.RelatedIDs = target, []string{target}
	rec.Observation = types.CommitmentObservation{Excerpt: verdict, SourceRef: "raw:cap1", ObservedAt: at.Format(time.RFC3339Nano)}
	rec.Provenance.ResolvedAt = at.Format(time.RFC3339Nano)
	return rec
}

func c2WakeTargets(t *testing.T, s *Store) map[string]int {
	t.Helper()
	wakes, err := s.ListUnprojectedActorWakes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, w := range wakes {
		out[w.TargetAgentID]++
	}
	return out
}

// Row: a precommit of each of the eight ForecastKinds to ledger:<sender>.
func TestPaperContractC2ForecastKindsToLedger(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const author = "texture:doc1"
	dist := map[string]float64{"yes": 0.7, "no": 0.3}
	seq := int64(0)
	for _, kind := range types.PaperC2AllKinds {
		rec := c2Forecast("cell1:forecast:"+string(kind), author, kind, dist)
		rec.Precommit.ForecastKind = string(kind)
		if kind == types.PaperC2Collision {
			rec.SenderInbox, rec.Inbox = "capture:own1", "ledger:capture:own1"
		}
		receipt := mustCommitInbox(t, s, "cmd-"+string(kind), nil, rec)
		got := receipt.Records[0]
		if !strings.HasPrefix(got.Inbox, "ledger:") {
			t.Fatalf("%s: inbox %q", kind, got.Inbox)
		}
		if kind != types.PaperC2Collision {
			seq++
			if got.InboxSeq != seq {
				t.Fatalf("%s: seq %d, want %d", kind, got.InboxSeq, seq)
			}
		}
		// TODAY an agent precommit to ledger: mints a wake (SPINE 3 rule 1 is absent).
		if got.WakeID == "" || !RecordWakesReader(rec) {
			t.Fatalf("%s: expected today's wake on a ledger: precommit", kind)
		}
	}
	if n := c2WakeTargets(t, s)["ledger:"+author]; n != 7 {
		t.Fatalf("wake rows targeting the ledger inbox = %d, want 7", n)
	}
	// After ST4 the claim reads leave out the forecast kinds the filter lists
	// (collision, prominence, child, lesson_effect, read, retire). The kinds
	// "commitment" and "delegation" are not on that list, so they stay claims.
	claims, err := s.ListCommitmentClaimRecords(ctx, inboxTestOwner, inboxTestComputer, 256)
	if err != nil || len(claims) != 2 {
		t.Fatalf("claims = %d, err %v; want the 2 unlisted kinds", len(claims), err)
	}
	for _, rc := range types.ResolveCommitments(claims, time.Now()) {
		if rc.Discrepancy != types.DiscrepancyUnresolved {
			t.Fatalf("forecast %s not an open claim: %s", rc.Act.RecordID, rc.Discrepancy)
		}
	}
	// After ST4 OutstandingDispatches skips precommits sent to a ledger: inbox.
	out, err := s.OutstandingDispatches(ctx, inboxTestOwner, inboxTestComputer, author)
	if err != nil || len(out) != 0 {
		t.Fatalf("outstanding dispatches = %d, err %v; want 0", len(out), err)
	}
}

// Row: the proposed fields have no field today; they vanish in a typed round trip,
// and survive only in SubjectRefs. The store admits a precommit with no Resolver
// (the Resolver requirement is the reducer's, see the agentcore test).
func TestPaperContractC2ProposedFieldsAndCarrier(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	p := 0.3
	wire, _ := json.Marshal(types.PaperC2Precommit{
		CommitmentPrecommit: types.CommitmentPrecommit{Question: "q", Distribution: map[string]float64{"yes": 1}, Resolver: "host:settle"},
		ForecastKind:        types.PaperC2Prominence, Horizon: "7d", Uncertainty: &p,
		Nodes:      []types.PaperC2NodeRef{{Kind: "story", ID: "doc1"}},
		AuthorDesk: "texture:doc1", Basis: "raw:cap1", MeasureKind: types.PaperC2Read, SourceID: "src1",
		Binds: []types.PaperC2Binding{{ForecastID: "f1", Conflict: 0.4}},
	})
	proposed := []string{"forecast_kind", "nodes", "horizon", "binds", "uncertainty", "author_desk", "basis", "measure_kind", "source_id"}
	var wireKeys map[string]json.RawMessage
	if err := json.Unmarshal(wire, &wireKeys); err != nil {
		t.Fatal(err)
	}
	for _, k := range proposed { // positive control: the proposed body does carry each field
		if _, ok := wireKeys[k]; !ok {
			t.Fatalf("proposed body lost %s before the typed round trip: %s", k, wire)
		}
	}
	var today types.CommitmentPrecommit
	if err := json.Unmarshal(wire, &today); err != nil {
		t.Fatal(err)
	}
	back, _ := json.Marshal(today)
	var backKeys map[string]json.RawMessage
	if err := json.Unmarshal(back, &backKeys); err != nil {
		t.Fatal(err)
	}
	// ST2 flip: the typed fields now exist, so the round trip keeps them.
	// Uncertainty and author_desk stay untyped (SPINE 13.1 ST2 does not list
	// them; the host stamps them in a later station), so they still vanish.
	untyped := map[string]bool{"uncertainty": true, "author_desk": true}
	for _, k := range proposed {
		_, ok := backKeys[k]
		if untyped[k] && ok {
			t.Fatalf("today's CommitmentPrecommit kept untyped proposed field %s: %s", k, back)
		}
		if !untyped[k] && !ok {
			t.Fatalf("typed round trip dropped ST2 field %s: %s", k, back)
		}
	}
	if today.Basis != "raw:cap1" || today.MeasureKind != "read" || today.SourceID != "src1" || today.Horizon != "7d" ||
		len(today.Nodes) != 1 || today.Nodes[0].Kind != "story" || today.Nodes[0].ID != "doc1" ||
		len(today.Binds) != 1 || today.Binds[0].ForecastID != "f1" || today.Binds[0].Conflict != 0.4 {
		t.Fatalf("typed fields decoded wrong: %+v", today)
	}
	if _, ok := backKeys["question"]; !ok {
		t.Fatalf("round trip dropped today's own fields: %s", back)
	}
	rec := c2Forecast("cell1:forecast:p1", "texture:doc1", types.PaperC2Prominence, map[string]float64{"1": 1})
	rec.Precommit.Resolver = ""
	mustCommitInbox(t, s, "cmd-p1", nil, rec)
	got, err := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, rec.RecordID)
	if err != nil || got == nil || got.SubjectRefs["forecast_kind"] != "prominence" || got.SubjectRefs["horizon"] != "7d" ||
		got.SubjectRefs["author_desk"] != "texture:doc1" || got.SubjectRefs["node"] != "story:doc1" {
		t.Fatalf("subject_refs carrier did not round trip: %+v %v", got, err)
	}
	// SubjectRefs still carries its four keys; the typed fields are the
	// durable home now (ST2).
	if len(got.SubjectRefs) != 4 {
		t.Fatalf("subject_refs = %v, want exactly the four carried keys", got.SubjectRefs)
	}
}

// Row: a superseding precommit. Today it is just another precommit; nothing links it.
func TestPaperContractC2SupersedingPrecommit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := map[string]float64{"1": 1}
	a := c2Forecast("cell1:forecast:a", "texture:doc1", types.PaperC2Prominence, d)
	b := c2Forecast("cell2:forecast:a", "texture:doc1", types.PaperC2Prominence, d) // same author, node, kind, horizon
	mustCommitInbox(t, s, "cmd-a", nil, a)
	mustCommitInbox(t, s, "cmd-b", nil, b) // ADMIT: same-key forecast is not refused (matches close 3)
	claims, err := s.ListCommitmentClaimRecords(ctx, inboxTestOwner, inboxTestComputer, 50)
	if err != nil || len(claims) != 2 {
		t.Fatalf("claims = %d, err %v; want both forecasts open", len(claims), err)
	}
	resolved := types.ResolveCommitments(claims, time.Now())
	if len(resolved) != 2 {
		t.Fatalf("resolved claims = %d, want 2", len(resolved))
	}
	for _, rc := range resolved {
		if rc.Discrepancy != types.DiscrepancyUnresolved || len(rc.Resolutions) != 0 {
			t.Fatalf("%s unexpectedly resolved", rc.Act.RecordID)
		}
	}
	// No existing field marks a as superseded; only the proposed og_node_index would.
	ga, _ := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, a.RecordID)
	if ga.ParentID != "" || len(ga.ChildIDs) != 0 {
		t.Fatalf("a carries a supersede link: %+v", ga)
	}
	// A record id never goes into a second command (SPINE 6).
	_, err = commitInbox(t, s, "cmd-a2", nil, a)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "record cell1:forecast:a is already committed") {
		t.Fatalf("re-sent id: %v", err)
	}
	_, err = commitInbox(t, s, "cmd-dup", nil, c2Forecast("x:1", "texture:doc1", types.PaperC2Read, d), c2Forecast("x:1", "texture:doc1", types.PaperC2Read, d))
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "record x:1 appears twice") {
		t.Fatalf("dup in command: %v", err)
	}
}

// Rows: external score, self score, self-score refusal, collision score.
func TestPaperContractC2Scores(t *testing.T) {
	s := openTestStore(t)
	d := map[string]float64{"yes": 0.9, "no": 0.1}
	f := c2Forecast("cell1:forecast:f", "texture:doc1", types.PaperC2Prominence, d)
	mustCommitInbox(t, s, "cmd-f", nil, f)
	t0 := time.Now().UTC().Add(-time.Hour)

	// external score into the author's own inbox: ADMIT, and wakes today.
	ext := c2Resolve("cell2:score:e", "texture:doc2", "texture:doc1", f.RecordID, "no", types.DiscrepancyContradicted, t0)
	if r := mustCommitInbox(t, s, "cmd-e", nil, ext); r.Records[0].WakeID == "" {
		t.Fatal("external resolve wakes the author today (SPINE 3 rule 2 would wake only on Surprise)")
	}
	// self score to ledger:<author>: ADMIT; wakes today (rule 1 absent).
	self := c2Resolve("cell1:score:s", "texture:doc1", "ledger:texture:doc1", f.RecordID, "no", types.DiscrepancyQualified, t0.Add(2*time.Minute))
	self.Scores = []types.CommitmentScore{{ScorerAgentID: "texture:doc1", Self: true, Probabilities: d, ScoredAt: t0.Format(time.RFC3339Nano)}}
	if r := mustCommitInbox(t, s, "cmd-s", nil, self); r.Records[0].WakeID == "" {
		t.Fatal("self score to ledger: wakes today")
	}
	// DESIGN-FIX 1's carrier: read the stored self score back.
	stored, err := s.GetCommitmentRecord(context.Background(), inboxTestOwner, inboxTestComputer, self.RecordID)
	if err != nil || stored == nil || len(stored.Scores) != 1 || !stored.Scores[0].Self || stored.Scores[0].ScorerAgentID != "texture:doc1" ||
		!reflect.DeepEqual(stored.Scores[0].Probabilities, d) || stored.Scores[0].ScoredAt != t0.Format(time.RFC3339Nano) ||
		stored.Resolve == nil || stored.Resolve.Verdict != "no" || stored.ParentID != f.RecordID {
		t.Fatalf("self score read back wrong: %+v %v", stored, err)
	}
	// self score with Inbox == SenderInbox: refused.
	bad := c2Resolve("cell1:score:bad", "texture:doc1", "texture:doc1", f.RecordID, "no", types.DiscrepancyQualified, t0)
	_, err = commitInbox(t, s, "cmd-bad", nil, bad)
	want := `inbox: record cell1:score:bad needs distinct desk:subject inbox and sender_inbox ("texture:doc1", "texture:doc1"): inbox record refused`
	if err == nil || err.Error() != want {
		t.Fatalf("self score refusal = %v", err)
	}
	// collision score to capture:<owner>: store admits (class registry is the resolver's).
	col := c2Forecast("cap1:forecast:c", "capture:own1", types.PaperC2Collision, d)
	col.Inbox = "ledger:capture:own1"
	mustCommitInbox(t, s, "cmd-col", nil, col)
	cs := c2Resolve("cell3:score:c", "texture:doc1", "capture:own1", col.RecordID, "yes", types.DiscrepancyConfirmed, t0)
	if r := mustCommitInbox(t, s, "cmd-cs", nil, cs); r.Records[0].WakeID == "" {
		t.Fatal("collision score to capture: wakes today (SPINE 3 rule 1 absent)")
	}
}

// Rows: host settle settle:<id> with a probability, without one, and its retry.
func TestPaperContractC2HostSettle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := map[string]float64{"0": 0.05, "1": 0.15, "2-4": 0.6, "5-9": 0.1, "10+": 0.1}
	f := c2Forecast("cell1:forecast:f", "texture:doc1", types.PaperC2Prominence, d)
	g := c2Forecast("cell1:forecast:g", "capture:own1", types.PaperC2Collision, map[string]float64{"consumed": 1})
	mustCommitInbox(t, s, "cmd-fg", nil, f)
	g.Inbox = "ledger:capture:own1"
	mustCommitInbox(t, s, "cmd-g", nil, g)

	now := time.Now().UTC()
	host := func(id, target, inbox, verdict string) types.CommitmentRecord {
		r := c2Resolve(id, "host:settle", inbox, target, verdict, types.DiscrepancyContradicted, now)
		r.EmitterKind = types.CommitmentEmitterSystem
		r.Provenance.Origin = types.OriginSystem
		return r
	}
	// With a probability: p(outcome) has no field; it rides in the existing CommitmentScore.
	p, hasP, surprise := types.PaperC2SettleSurprise(d, "0")
	if !hasP || p != 0.05 || !surprise {
		t.Fatalf("surprise calc p=%v has=%v surprise=%v", p, hasP, surprise)
	}
	with := host("settle:"+f.RecordID, f.RecordID, "texture:doc1", "0")
	with.Scores = []types.CommitmentScore{{ScorerAgentID: "host:settle", Probabilities: map[string]float64{"0": p}, ScoredAt: now.Format(time.RFC3339Nano)}}
	r := mustCommitInbox(t, s, "settle-tick:1", nil, with)
	gotWith, err := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, with.RecordID)
	if err != nil || gotWith == nil || len(gotWith.Scores) != 1 || gotWith.Scores[0].Probabilities["0"] != 0.05 ||
		gotWith.Scores[0].ScorerAgentID != "host:settle" || gotWith.Resolve == nil || gotWith.Resolve.Verdict != "0" {
		t.Fatalf("settle with p read back wrong: %+v %v", gotWith, err)
	}
	if r.Records[0].WakeID != "" {
		t.Fatal("system resolve woke; today it cannot (so a surprise settle wakes no one)")
	}
	if RecordWakesReader(with) {
		t.Fatal("RecordWakesReader(system resolve) is true")
	}
	// Without a probability: expired, no bin.
	if _, hasP, sur := types.PaperC2SettleSurprise(map[string]float64{"consumed": 1}, "expired"); hasP || sur {
		t.Fatal("expired must have no p and no surprise")
	}
	without := host("settle:"+g.RecordID, g.RecordID, "capture:own1", "expired")
	mustCommitInbox(t, s, "settle-tick:2", nil, without)
	got, _ := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, without.RecordID)
	if got.Resolve.Verdict != "expired" || len(got.Scores) != 0 {
		t.Fatalf("stored settle = %+v", got)
	}
	// Retry: the same id in a later command is refused, never caught (SPINE 6).
	_, err = commitInbox(t, s, "settle-tick:3", nil, with)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "record settle:cell1:forecast:f is already committed") {
		t.Fatalf("settle retry: %v", err)
	}
	// Governing: host settle, external and self scores all join through resolve links.
	// ResolveCommitments lets the latest ResolvedAt govern, so a later self score
	// (Scores[0].Self) would govern over the host settle; T4 says self never governs.
	self := c2Resolve("cell1:score:s", "texture:doc1", "ledger:texture:doc1", f.RecordID, "1", types.DiscrepancyConfirmed, now.Add(time.Hour))
	self.Scores = []types.CommitmentScore{{ScorerAgentID: "texture:doc1", Self: true, Probabilities: d, ScoredAt: now.Format(time.RFC3339Nano)}}
	mustCommitInbox(t, s, "cmd-self", nil, self)
	var recs []types.CommitmentRecord
	for _, id := range []string{f.RecordID, with.RecordID, self.RecordID} {
		rec, _ := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, id)
		recs = append(recs, *rec)
	}
	res := types.ResolveCommitments(recs, now.Add(2*time.Hour))
	if len(res) != 1 || res[0].Discrepancy != types.DiscrepancyConfirmed || !res[0].Disagreement {
		t.Fatalf("ResolveCommitments governing = %+v", res)
	}
	if !recs[2].Scores[0].Self {
		t.Fatalf("the governing resolve is not the self score: %+v", recs[2])
	}
	// Control: without the self score the host settle governs (Contradicted).
	if only := types.ResolveCommitments(recs[:2], now.Add(2*time.Hour)); len(only) != 1 || only[0].Discrepancy != types.DiscrepancyContradicted {
		t.Fatalf("host settle alone = %+v", only)
	}
}

// Row: a delegation resolve built from a Reply.
func TestPaperContractC2DelegationFromReply(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ask := inboxAsk("cell1:ask:d1", "texture:doc1", "research:doc1")
	mustCommitInbox(t, s, "cmd-ask", nil, ask)
	reply := inboxRecord("cell2:reply:r1", "research:doc1", "texture:doc1")
	reply.Kind = types.CommitmentKindReport
	reply.RelatedIDs = []string{ask.RecordID}
	reply.Prediction = types.CommitmentPrediction{Hypothesis: "yes, done"}
	mustCommitInbox(t, s, "cmd-reply", nil, reply)

	// The inbox path mints no mechanical resolve.
	all, err := s.ListCommitmentRecords(ctx, inboxTestOwner, inboxTestComputer, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 { // positive control: the ask and the reply are listed
		t.Fatalf("committed records = %d, want ask and reply", len(all))
	}
	for _, r := range all {
		if r.RecordKind() == types.CommitmentKindResolve {
			t.Fatalf("a resolve exists after CommitInboxRecords: %s", r.RecordID)
		}
	}
	// CommitmentReport has no verdict.
	rt := reflect.TypeOf(types.CommitmentReport{})
	for i := 0; i < rt.NumField(); i++ {
		if strings.EqualFold(rt.Field(i).Name, "verdict") || strings.EqualFold(rt.Field(i).Name, "outcome") {
			t.Fatalf("CommitmentReport has %s", rt.Field(i).Name)
		}
	}
	// CHANGED-FACT: the Settled elements do carry an Outcome (per hypothesis,
	// commitment.go:536-538), though it settles a cast hypothesis and is not a
	// delegation yes/no.
	elem := reflect.TypeOf(types.CommitmentReport{}.Settled).Elem()
	if f, ok := elem.FieldByName("Outcome"); !ok || f.Type.Kind() != reflect.String {
		t.Fatalf("Settled element %v has no Outcome string", elem)
	}
	stored, _ := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, reply.RecordID)
	if stored.Report != nil {
		t.Fatal("a Reply carries a Report body")
	}
	// What the existing mechanical resolve builds: Verdict "answered", no inbox.
	mech, err := s.mechanicalResolveForReport(ctx, inboxTestOwner, inboxTestComputer, *stored, time.Now())
	if err != nil || mech == nil || mech.Resolve.Verdict != "answered" || mech.Inbox != "" || mech.RecordID != reply.RecordID+":resolve:answered" {
		t.Fatalf("mechanical resolve = %+v %v", mech, err)
	}
	// A host delegation resolve derived from existing fields only.
	outcome, ok := types.PaperC2DelegationOutcome(*stored)
	if !ok || outcome != "yes" {
		t.Fatalf("outcome %q %v", outcome, ok)
	}
	for stop, want := range map[string]string{"completed": "yes", types.TaskClosureDone: "yes", types.TaskClosureDeadline: "no", types.TaskClosureCancelled: "no", types.ClosureReasonInterruptedByRestart: "no"} {
		fin := inboxReport("f:"+stop, "research:doc1", "texture:doc1", true, types.CommitmentReport{StopReason: stop})
		if got, ok := types.PaperC2DelegationOutcome(fin); !ok || got != want {
			t.Fatalf("stop %s -> %q %v", stop, got, ok)
		}
	}
	res := c2Resolve("settle:"+ask.RecordID, "host:settle", "texture:doc1", ask.RecordID, outcome, types.DiscrepancyConfirmed, time.Now().UTC())
	res.EmitterKind = types.CommitmentEmitterSystem
	res.RelatedIDs = []string{ask.RecordID, reply.RecordID}
	mustCommitInbox(t, s, "settle-tick:d", nil, res)
	// The ask is no longer outstanding for the Reply (an own-inbox report links it).
	out, _ := s.OutstandingDispatches(ctx, inboxTestOwner, inboxTestComputer, "texture:doc1")
	if len(out) != 0 {
		t.Fatalf("outstanding after reply: %d", len(out))
	}
	// No reply by the horizon: expired, no probability.
	ask2 := inboxAsk("cell3:ask:d2", "texture:doc1", "research:doc1")
	mustCommitInbox(t, s, "cmd-ask2", nil, ask2)
	// The outcome is derived, not typed in: no answer, and the horizon reached.
	horizon := time.Now().UTC().Add(7 * 24 * time.Hour)
	if _, ok := types.PaperC2DelegationSettle(nil, horizon, time.Now()); ok {
		t.Fatal("settled before the horizon with no answer")
	}
	outcome2, ok := types.PaperC2DelegationSettle(nil, horizon, horizon)
	if !ok || outcome2 != "expired" {
		t.Fatalf("no answer at the horizon = %q %v", outcome2, ok)
	}
	if o, ok := types.PaperC2DelegationSettle([]types.CommitmentRecord{*stored}, horizon, horizon); !ok || o != "yes" {
		t.Fatalf("an answer must beat expiry: %q %v", o, ok)
	}
	exp := c2Resolve("settle:"+ask2.RecordID, "host:settle", "texture:doc1", ask2.RecordID, outcome2, types.DiscrepancyUnresolved, time.Now().UTC())
	exp.EmitterKind = types.CommitmentEmitterSystem
	mustCommitInbox(t, s, "settle-tick:e", nil, exp)
	gotExp, err := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, exp.RecordID)
	if err != nil || gotExp == nil || gotExp.Resolve.Verdict != "expired" || len(gotExp.Scores) != 0 {
		t.Fatalf("expired settle read back wrong: %+v %v", gotExp, err)
	}
}

// Row: RecordWakesReader today versus SPINE 3, as a table.
func TestPaperContractC2WakeTable(t *testing.T) {
	d := map[string]float64{"a": 1}
	fc := c2Forecast("w:f", "texture:doc1", types.PaperC2Prominence, d)
	ext := c2Resolve("w:e", "texture:doc2", "texture:doc1", "w:f", "x", types.DiscrepancyConfirmed, time.Now())
	self := c2Resolve("w:s", "texture:doc1", "ledger:texture:doc1", "w:f", "x", types.DiscrepancyConfirmed, time.Now())
	hostSettle := c2Resolve("settle:w:f", "host:settle", "texture:doc1", "w:f", "x", types.DiscrepancyConfirmed, time.Now())
	hostSettle.EmitterKind = types.CommitmentEmitterSystem
	hostForecast := c2Forecast("w:h", "host:settle", types.PaperC2Retire, d)
	hostForecast.EmitterKind = types.CommitmentEmitterSystem
	rows := []struct {
		name        string
		rec         types.CommitmentRecord
		today, want bool
	}{
		{"agent forecast to ledger", fc, true, false},
		{"external score (not a surprise)", ext, true, false},
		{"self score to ledger", self, true, false},
		{"host settle (not a surprise)", hostSettle, false, false},
		{"host-written forecast (system)", hostForecast, false, false},
	}
	for _, r := range rows {
		if got := RecordWakesReader(r.rec); got != r.today {
			t.Errorf("%s: today %v, expected %v", r.name, got, r.today)
		}
		if r.today != r.want {
			t.Logf("DIFFERS %s: today %v, SPINE %v", r.name, r.today, r.want)
		}
	}
	// A surprise settle must wake: today a system resolve cannot.
}

// Row: the claim predicate, old rows with no forecast_kind (COALESCE).
func TestPaperContractC2ClaimPredicate(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	claim, _ := objectgraph.BodyDerivedSQL("?1", "?2", "?3")
	extract := `json_extract(CAST(?2 AS TEXT), '$.precommit.forecast_kind')`
	notIn := ` NOT IN ('collision','prominence','child','lesson_effect','read','retire')`
	eval := func(expr, body string) sql.NullInt64 {
		var v sql.NullInt64
		if err := db.QueryRow("SELECT "+expr, "choir.commitment_record", body, "{}").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	old := `{"record_id":"o","precommit":{"question":"q","distribution":{"a":1},"resolver":"x"}}`
	coll := `{"record_id":"c","precommit":{"question":"q","distribution":{"a":1},"resolver":"consumer","forecast_kind":"collision"}}`
	cmt := `{"record_id":"m","precommit":{"question":"q","distribution":{"a":1},"resolver":"x","forecast_kind":"commitment"}}`
	dir := `{"record_id":"d","directive":{"subtype":"cast"}}`
	if eval(claim, coll).Int64 != 1 || eval(claim, old).Int64 != 1 {
		t.Fatal("today's og_rec_claim is not 1 for a forecast or an old precommit")
	}
	if eval(claim, dir).Int64 != 0 {
		t.Fatal("directive is a claim")
	}
	naive := `CASE WHEN ` + claim + ` = 1 AND ` + extract + notIn + ` THEN 1 ELSE 0 END`
	fixed := `CASE WHEN ` + claim + ` = 1 AND COALESCE(` + extract + `, '')` + notIn + ` THEN 1 ELSE 0 END`
	if eval(naive, old).Int64 != 0 {
		t.Fatal("naive NOT IN keeps old rows (expected NULL -> excluded)")
	}
	if eval(fixed, old).Int64 != 1 || eval(fixed, cmt).Int64 != 1 || eval(fixed, coll).Int64 != 0 {
		t.Fatal("COALESCE predicate wrong")
	}
}
