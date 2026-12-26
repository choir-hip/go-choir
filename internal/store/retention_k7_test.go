package store

// K7 R1, retention as tape operations (docs/design/
// retention-as-tape-operations-2026-12-08.md). Ways it can fail, written
// before the code; each test names the one it catches:
//
//   - F1: a retire group names a kind the decision table
//     (types.RetentionOf) does not class as retired, or a retired kind has no
//     group (the two lists drift), or a group's slice is longer than an hour
//     (one op deletes an unbounded span in one transaction on the one writer);
//   - F2: a kind K7 audited and deferred (loop.delta, loop.retry,
//     loop.compaction.*) loses a line, or an earlier group stops retiring;
//   - F3: any kind that is not RetentionRetired loses a line to a run of the
//     job, at any age (a learning record retired);
//   - F4: an object other than a choir.event can be named by a retire op (a
//     commitment record, a settlement, a lesson, a score, a capture, a
//     source reference), or the count of commitment records changes;
//   - F5: replay of the tape (which holds the new ops) leaves rows the live
//     apply removed, or the whole-store digest of the rebuilt store differs,
//     or an op recorded at one position removes a different set when replayed
//     with another clock or another cap;
//   - F7: a retire op names a kind that is not decided retired and is accepted
//     (on validation, so on the live apply and on replay), or an op the two
//     existing groups emitted since the op existed stops validating;
//   - F8: an acceptance recorded after the telemetry run read its cited-id
//     snapshot makes the live apply delete a line that replay keeps;
//   - F9: one op deletes an hour of a retry storm in one transaction;
//   - F6: the carry-source age cap keeps a slot past the cap, or drops one
//     inside it, or lets the carry reader fall through to an older run than
//     the one the cap retired (a stale conversation), or breaks the carry of a
//     document agent that is within the cap.

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// F1: the groups and the decision table are one list.
func TestRetireGroupsAreExactlyTheKindsDecidedRetired(t *testing.T) {
	inGroups := map[types.EventKind]bool{}
	for _, g := range telemetryRetireGroups {
		for _, k := range g.kinds {
			inGroups[k] = true
			if got := types.RetentionOf(k).Class; got != types.RetentionRetired {
				t.Errorf("group %q retires %s, which the decision table classes %q (%s)", g.name, k, got, types.RetentionOf(k).Reason)
			}
		}
	}
	for _, k := range types.EventKindsRetainedAs(types.RetentionRetired) {
		if !inGroups[k] {
			t.Errorf("%s is decided retired and no group retires it", k)
		}
	}
	var table, validator []string
	for _, k := range types.EventKindsRetainedAs(types.RetentionRetired) {
		table = append(table, string(k))
	}
	validator = append(validator, computerevent.ObjectRetirableEventKinds...)
	sort.Strings(table)
	sort.Strings(validator)
	if !reflect.DeepEqual(table, validator) {
		t.Errorf("the validator admits %v, the decision table retires %v", validator, table)
	}
	if telemetryRetireSlice > time.Hour {
		t.Errorf("the slice one op deletes is %s; an op holds the one writer for its whole delete", telemetryRetireSlice)
	}
	if telemetryRetireSlice > computerevent.ObjectRetireMaxSlice {
		t.Errorf("the emitter's slice %s is longer than the op validator admits", telemetryRetireSlice)
	}
	for _, g := range telemetryRetireGroups {
		if g.window() < 0 {
			t.Errorf("group %q has a negative window", g.name)
		}
		if g.name == "tool results" && g.keepCited != computerevent.ObjectRetireKeepRunAcceptance {
			t.Errorf("group %q does not keep the lines a run acceptance cites", g.name)
		}
	}
}

func retireScriptRunTrace(now time.Time) []retireEvent {
	day := 24 * time.Hour
	return []retireEvent{
		// Retired by the groups that existed before K7: past 14 days.
		{id: "cell-old", kind: types.EventDeskCell, at: now.Add(-20 * day)},
		{id: "cell-old-t", kind: types.EventDeskCell, at: now.Add(-21 * day), stamped: true},
		{id: "cell-new", kind: types.EventDeskCell, at: now.Add(-2 * day)},
		// Audited in K7 R1 and deferred: kept at any age.
		{id: "delta-ancient", kind: types.EventRunDelta, at: now.Add(-100 * day)},
		{id: "retry-ancient", kind: types.EventRunRetry, at: now.Add(-100 * day)},
		{id: "cstart-ancient", kind: types.EventRunCompactionStarted, at: now.Add(-100 * day)},
		{id: "cdone-ancient", kind: types.EventRunCompactionCompleted, at: now.Add(-100 * day), stamped: true},
		{id: "served-ancient", kind: types.EventModelServed, at: now.Add(-200 * day)},
		{id: "search-ancient", kind: types.EventSearchServed, at: now.Add(-200 * day), stamped: true},
		{id: "done-ancient", kind: types.EventRunCompleted, at: now.Add(-200 * day)},
		{id: "trust-ancient", kind: types.EventTrustBreaker, at: now.Add(-200 * day)},
	}
}

// F2: the job retires what the earlier groups retire and nothing K7 audited
// and deferred: loop.delta, loop.retry and the compaction lines stay at any age.
func TestRetireTelemetryKeepsTheDeferredKinds(t *testing.T) {
	ctx := context.Background()
	clearRetireWatermarks()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	retireSeed(t, h, retireScriptRunTrace(now))
	if ops, err := h.store.RetireTelemetry(ctx, now); err != nil || ops == 0 {
		t.Fatalf("RetireTelemetry = %d, %v", ops, err)
	}
	want := []string{"cell-new", "delta-ancient", "retry-ancient", "cstart-ancient", "cdone-ancient",
		"served-ancient", "search-ancient", "done-ancient", "trust-ancient"}
	sort.Strings(want)
	if got := retireIDs(t, h.store); !reflect.DeepEqual(got, want) {
		t.Fatalf("remaining\n got %v\nwant %v", got, want)
	}
	before := len(h.tape.snapshot())
	if ops, err := h.store.RetireTelemetry(ctx, now); err != nil || ops != 0 || len(h.tape.snapshot()) != before {
		t.Fatalf("a second run appended %d ops (%v)", ops, err)
	}
}

// F3: for every kind the table does not class retired, an ancient line
// survives a run of the whole job. A kind moved into a group without the
// table, or a group widened, fails here for that kind.
func TestRetireTelemetryNeverRetiresAKindDecidedExempt(t *testing.T) {
	ctx := context.Background()
	clearRetireWatermarks()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var script []retireEvent
	var exempt []string
	for _, k := range eventKindsFromTable(t) {
		if types.RetentionOf(k).Class == types.RetentionRetired {
			continue
		}
		id := "ancient-" + string(k)
		exempt = append(exempt, id)
		script = append(script, retireEvent{id: id, kind: k, at: now.Add(-365 * 24 * time.Hour)})
	}
	if len(exempt) < 30 {
		t.Fatalf("only %d exempt kinds enumerated", len(exempt))
	}
	retireSeed(t, h, script)
	if _, err := h.store.RetireTelemetry(ctx, now); err != nil {
		t.Fatal(err)
	}
	sort.Strings(exempt)
	if got := retireIDs(t, h.store); !reflect.DeepEqual(got, exempt) {
		t.Fatalf("a kind decided exempt lost a line\n got %d: %v\nwant %d", len(got), got, len(exempt))
	}
}

func eventKindsFromTable(t *testing.T) []types.EventKind {
	t.Helper()
	var all []types.EventKind
	for _, c := range []types.EventRetention{types.RetentionRetired, types.RetentionLearning, types.RetentionProduct, types.RetentionDeferred} {
		all = append(all, types.EventKindsRetainedAs(c)...)
	}
	return all
}

// F4: no object kind but choir.event can be named by a retire op. The kinds
// are enumerated from the source (every "choir.<name>" literal under
// internal/), so a kind added tomorrow is covered without anyone remembering
// it; widening ObjectRetireProjection.Validate to name one fails here until
// this list is changed together with a reader audit.
func TestRetireOpNamesOnlyChoirEvent(t *testing.T) {
	retirable := map[string]bool{computerevent.ObjectRetireKindEvent: true}
	kinds := sourceObjectKindLiterals(t)
	for _, learning := range []string{
		"choir.commitment_record", "choir.support_verdict", "choir.citation_check", "choir.oped_verdict",
		"choir.capture_label", "choir.capture_label_override", "choir.capture_disposition",
		"choir.source_ref", "choir.source_entity", "choir.world_event", "choir.event_membership",
		"choir.run_acceptance", "choir.verifier_attestation", "choir.agent_evidence", "choir.review_record",
		"choir.consent_record", "choir.publication", "choir.publication_version", "choir.web_capture",
		"choir.texture_revision", "choir.texture_document", "choir.lifecycle_command", "choir.run",
	} {
		kinds[learning] = true
	}
	if len(kinds) < 60 {
		t.Fatalf("enumerated only %d object kind literals; the scan is not reading the source", len(kinds))
	}
	for kind := range kinds {
		p := retireP([]string{"tool.result"}, retireBase, retireBase.Add(time.Hour), "")
		p.ObjectKind = kind
		err := p.Validate()
		if retirable[kind] && err != nil {
			t.Errorf("%s is the retirable kind and was refused: %v", kind, err)
		}
		if !retirable[kind] && err == nil {
			t.Errorf("a retire op may name %s: decide it, with a reader audit, in this test", kind)
		}
	}
}

var objectKindLiteral = regexp.MustCompile(`^choir\.[a-z][a-z0-9_]*$`)

// sourceObjectKindLiterals is every string literal of the form choir.<name>
// in the non-test sources under internal/.
func sourceObjectKindLiterals(t *testing.T) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	root := filepath.Join("..")
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, perr := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if perr != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, uerr := strconv.Unquote(lit.Value); uerr == nil && objectKindLiteral.MatchString(v) {
					found[v] = true
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// putObjectOp is a projection op writing one object.
func putObjectOp(t *testing.T, kind, id string, at time.Time) computerevent.ProjectionOp {
	t.Helper()
	obj := objectgraph.Object{
		CanonicalID: id, ObjectKind: objectgraph.ObjectKind(kind), OwnerID: "owner-1",
		ContentHash: "h-" + id, Body: []byte(`{"v":1}`), Metadata: []byte(`{"kind":"loop.delta"}`),
		CreatedAt: at, UpdatedAt: at,
	}
	body, err := marshalJSON(obj)
	if err != nil {
		t.Fatal(err)
	}
	return computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: id, Body: body}
}

// F4, F5: learning objects on the tape beside old trace lines; the job and
// the run-memory pass run; replay into a fresh store gives the same rows and
// the same whole-store digest, and the commitment records are all there.
func TestRetentionRebuildFromTapeEqualsLiveAndKeepsLearningRecords(t *testing.T) {
	ctx := context.Background()
	clearRetireWatermarks()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	retireSeed(t, h, retireScriptRunTrace(now))
	var learning []computerevent.ProjectionOp
	for i, kind := range []string{"choir.commitment_record", "choir.commitment_record", "choir.commitment_record",
		"choir.support_verdict", "choir.citation_check", "choir.capture_label", "choir.source_ref", "choir.run_acceptance"} {
		learning = append(learning, putObjectOp(t, kind, "obj:learning-"+strconv.Itoa(i), now.Add(-300*day)))
	}
	if err := h.store.AppendProjectionOps(ctx, learning); err != nil {
		t.Fatal(err)
	}
	// A dormant document agent: two completed runs 100 and 95 days old (past
	// the cap), and a live one 5 days old (inside it).
	memSeedLifecycle(t, h, "owner-1", "dorm-1", docAgent("dorm"), types.RunCompleted, 100*day, 100*day, now)
	memSeedLifecycle(t, h, "owner-1", "dorm-2", docAgent("dorm"), types.RunCompleted, 95*day, 95*day, now)
	memSeedLifecycle(t, h, "owner-1", "live-1", docAgent("live"), types.RunCompleted, 5*day, 5*day, now)
	memSeedLifecycle(t, h, "owner-1", "live-2", docAgent("live"), types.RunCompleted, 4*day, 4*day, now)

	commitments := tableCount(t, h.store, "og_objects", "object_kind = 'choir.commitment_record'")
	if commitments != 3 {
		t.Fatalf("fixture holds %d commitment records", commitments)
	}
	if _, err := h.store.RetireTelemetry(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := tableCount(t, h.store, "og_objects", "object_kind = 'choir.commitment_record'"); got != commitments {
		t.Fatalf("commitment records: %d before, %d after", commitments, got)
	}
	if got := tableCount(t, h.store, "og_objects", "object_kind IN ('choir.support_verdict','choir.citation_check','choir.capture_label','choir.source_ref','choir.run_acceptance')"); got != 5 {
		t.Fatalf("other learning objects: %d of 5 left", got)
	}
	liveRuns := memRunsWithRows(t, h.store)
	if liveRuns["dorm-1"] != 1 || liveRuns["dorm-2"] != 1 || liveRuns["live-1"] != 3 || liveRuns["live-2"] != 3 {
		t.Fatalf("run memory after the pass: %v (dormant slots past the cap keep only their cursor; live slots keep all)", liveRuns)
	}

	var batches [][]computerevent.ProjectionOp
	for _, rec := range h.tape.snapshot() {
		if rec.Kind == computerevent.EventProjectionBatchRecorded {
			batches = append(batches, h.tape.batchOps(t, rec))
		}
	}
	tape := vocabUpcastTapeFromBatches(t, batches)

	// Replay under another cap and a window that would keep everything: the
	// ops carry their slices and run ids, so nothing is judged again.
	capWas, winWas := runMemoryCarryMaxAge, runMemoryRetireWindow
	runMemoryCarryMaxAge, runMemoryRetireWindow = 10000*day, 10000*day
	t.Cleanup(func() { runMemoryCarryMaxAge, runMemoryRetireWindow = capWas, winWas })
	replay, _ := vocabUpcastOpenStore(t, "retention-replay")
	vocabUpcastReplayTape(t, replay, tape, 0, len(tape))

	if a, b := retireIDs(t, h.store), retireIDs(t, replay); !reflect.DeepEqual(a, b) {
		t.Fatalf("events differ:\nlive   %v\nreplay %v", a, b)
	}
	if a, b := memRunsWithRows(t, h.store), memRunsWithRows(t, replay); !reflect.DeepEqual(a, b) {
		t.Fatalf("run memory differs:\nlive   %v\nreplay %v", a, b)
	}
	if got := tableCount(t, replay, "og_objects", "object_kind = 'choir.commitment_record'"); got != commitments {
		t.Fatalf("the rebuilt store holds %d commitment records, want %d", got, commitments)
	}
}

// F6: the cap. A slot finished past the cap is retired; a slot inside it
// stays; the carry reader never falls through to a run older than the one
// the cap retired.
func TestRunMemoryCarryCapRetiresDormantSlotsOnly(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cap := runMemoryCarryMaxAge
	if cap < runMemoryRetireWindow || cap > 90*day {
		t.Fatalf("the cap is %s: it must not undercut the retire window and must stay a bounded age", cap)
	}
	// dormant: both slots past the cap.
	memSeedLifecycle(t, h, "owner-1", "dm-1", docAgent("dm"), types.RunCompleted, cap+20*day, cap+20*day, now)
	memSeedLifecycle(t, h, "owner-1", "dm-2", docAgent("dm"), types.RunCompleted, cap+10*day, cap+10*day, now)
	// half: the newest slot inside the cap, the second past it.
	memSeedLifecycle(t, h, "owner-1", "hf-1", docAgent("hf"), types.RunCompleted, cap+5*day, cap+5*day, now)
	memSeedLifecycle(t, h, "owner-1", "hf-2", docAgent("hf"), types.RunCompleted, cap-5*day, cap-5*day, now)
	// a slot a little inside the cap stays (the boundary itself is pinned in
	// TestRunMemoryCarryCapIsKeyedOnTheRunsFinish).
	memSeedLifecycle(t, h, "owner-1", "ed-1", docAgent("ed"), types.RunCompleted, cap-time.Hour, cap-time.Hour, now)
	// a passivated run is not a completed slot and is kept as before.
	memSeedLifecycle(t, h, "owner-1", "ps-1", docAgent("ps"), types.RunPassivated, cap+30*day, cap+30*day, now)

	got, c, err := h.store.selectRunMemory(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"dm-1", "dm-2", "hf-1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selected %v, want %v (census %+v)", got, want, c.Dispositions)
	}
	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	// The carry of the half-dormant agent is its newest slot, intact.
	runID, entries, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", docAgent("hf"), "")
	if err != nil || runID != "hf-2" || len(entries) != 3 {
		t.Fatalf("carry of the agent inside the cap = %q (%d entries), %v; want hf-2 with 3", runID, len(entries), err)
	}
	// The dormant agent wakes: no source, not an older stale run.
	if runID, _, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", docAgent("dm"), ""); err == nil {
		t.Fatalf("a dormant agent carried run %q after the cap retired its slots", runID)
	}
	// A carry for the agent whose newest slot is inside the cap still skips
	// nothing: with the newest excluded (it is the run now starting) the reader
	// finds no older conversation either.
	if runID, _, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", docAgent("hf"), "hf-2"); err == nil {
		t.Fatalf("the reader fell through to the retired run %q", runID)
	}
	// The cap does not bind a passivated source: it is kept and still carries.
	if runID, _, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", docAgent("ps"), ""); err != nil || runID != "ps-1" {
		t.Fatalf("the passivated source carries %q, %v; want ps-1", runID, err)
	}
	if got := memRunsWithRows(t, h.store); got["ps-1"] != 3 || got["ed-1"] != 3 {
		t.Fatalf("a passivated or in-cap run lost rows: %v", got)
	}
}

// F7: a retire op may name only a kind decided retired. The kinds the two
// groups of every earlier version emitted still validate (the list below is
// read from git history of telemetry_retire.go: tool.invoked,
// texture.agent_revision.progress, loop.progress, desk.cell, desk.egress,
// tool.result), so every op already on a tape replays.
func TestRetireOpNamesOnlyKindsDecidedRetired(t *testing.T) {
	for _, k := range []string{"tool.invoked", "texture.agent_revision.progress", "loop.progress", "desk.cell", "desk.egress", "tool.result"} {
		p := retireP([]string{k}, retireBase, retireBase.Add(time.Hour), "")
		if err := p.Validate(); err != nil {
			t.Errorf("a kind the job has emitted is refused: %s: %v", k, err)
		}
	}
	for _, k := range eventKindsFromTable(t) {
		p := retireP([]string{string(k)}, retireBase, retireBase.Add(time.Hour), "")
		retired := types.RetentionOf(k).Class == types.RetentionRetired
		if err := p.Validate(); retired != (err == nil) {
			t.Errorf("%s: decided %s, Validate = %v", k, types.RetentionOf(k).Class, err)
		}
	}
	// A refused op never reaches the tape and deletes nothing.
	ctx := context.Background()
	h := newTapeHarness(t)
	retireSeed(t, h, []retireEvent{{id: "served", kind: types.EventModelServed, at: retireBase}})
	bad := retireP([]string{"model.served"}, retireBase.Add(-time.Hour), retireBase.Add(time.Hour), "")
	body, _ := marshalJSON(bad)
	if err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObjectRetire, Body: body}}); err == nil {
		t.Fatal("a retire op naming model.served was appended")
	}
	if ids := retireIDs(t, h.store); !hasID(ids, "served") {
		t.Fatalf("the line is gone: %v", ids)
	}
}

// F8: an acceptance recorded after the telemetry run read its cited-id
// snapshot, and before the op applies, is honoured by the live apply as it is
// by replay at the op's position: the cited line stays in both stores.
func TestRetireKeepsALineCitedByAnAcceptanceRecordedMidPass(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	retireSeed(t, h, []retireEvent{
		{id: "res-early", kind: types.EventToolResult, at: now.Add(-30 * 24 * time.Hour)},
		{id: "res-late", kind: types.EventToolResult, at: now.Add(-20 * 24 * time.Hour)},
		{id: "res-plain", kind: types.EventToolResult, at: now.Add(-20*24*time.Hour + time.Minute)},
	})
	// The pass reads its snapshot (nothing is cited yet)...
	fp, err := retireCitedFingerprint(ctx, h.store.retireReader())
	if err != nil {
		t.Fatal(err)
	}
	cited, err := citedEventIDsJSON(ctx, h.store.retireReader())
	if err != nil {
		t.Fatal(err)
	}
	h.store.retireCitedFP.Store(&fp)
	h.store.retireCited.Store(cited)
	defer func() { h.store.retireCited.Store(nil); h.store.retireCitedFP.Store(nil) }()
	// ...an acceptance is recorded, citing a line of a later slice...
	if _, err := h.store.UpsertRunAcceptance(ctx, types.RunAcceptanceRecord{
		OwnerID: "owner-1", TargetMissionID: "mission-1", TrajectoryID: "traj-1",
		EvidenceRefs: []types.RunAcceptanceEvidenceRef{{RefID: "event:res-late", Kind: "tool.result", EventID: "res-late"}},
	}); err != nil {
		t.Fatal(err)
	}
	// ...and the op for that slice applies.
	p := retireP([]string{"tool.result"}, now.Add(-20*24*time.Hour-time.Hour), now.Add(-20*24*time.Hour+time.Hour), "")
	p.KeepCited = computerevent.ObjectRetireKeepRunAcceptance
	if err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{retireOp(t, p)}); err != nil {
		t.Fatal(err)
	}
	ids := retireIDs(t, h.store)
	if !hasID(ids, "res-late") || hasID(ids, "res-plain") {
		t.Fatalf("live kept %v: want res-late kept (cited mid-pass), res-plain gone", ids)
	}
	var batches [][]computerevent.ProjectionOp
	for _, rec := range h.tape.snapshot() {
		if rec.Kind == computerevent.EventProjectionBatchRecorded {
			batches = append(batches, h.tape.batchOps(t, rec))
		}
	}
	replay, _ := vocabUpcastOpenStore(t, "retire-midpass-replay")
	tape := vocabUpcastTapeFromBatches(t, batches)
	vocabUpcastReplayTape(t, replay, tape, 0, len(tape))
	if got := retireIDs(t, replay); !reflect.DeepEqual(got, ids) {
		t.Fatalf("replay kept %v, live kept %v", got, ids)
	}
}

// F9: one hour of a retry storm is many ops, none deleting more than the row
// bound, and replay agrees.
func TestRetireTelemetryBoundsRowsPerOp(t *testing.T) {
	ctx := context.Background()
	clearRetireWatermarks()
	withRetireKnobs(t)
	was := telemetryRetireMaxRows
	telemetryRetireMaxRows = 10
	t.Cleanup(func() { telemetryRetireMaxRows = was })
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	hour := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	var script []retireEvent
	var times []time.Time
	for i := 0; i < 47; i++ {
		at := hour.Add(time.Duration(i) * 30 * time.Second)
		times = append(times, at)
		script = append(script, retireEvent{id: fmt.Sprintf("cell-%02d", i), kind: types.EventDeskCell, at: at, stamped: i%5 == 0})
	}
	retireSeed(t, h, script)
	if _, err := h.store.RetireTelemetry(ctx, now); err != nil {
		t.Fatal(err)
	}
	if left := retireIDs(t, h.store); len(left) != 0 {
		t.Fatalf("%d storm lines left", len(left))
	}
	ops := 0
	var batches [][]computerevent.ProjectionOp
	for _, rec := range h.tape.snapshot() {
		if rec.Kind != computerevent.EventProjectionBatchRecorded {
			continue
		}
		bops := h.tape.batchOps(t, rec)
		batches = append(batches, bops)
		for _, op := range bops {
			if op.Kind != computerevent.ProjectionOpObjectRetire {
				continue
			}
			p, err := computerevent.DecodeObjectRetire(op.Body)
			if err != nil {
				t.Fatal(err)
			}
			from, before, _ := p.Slice()
			n := 0
			for _, at := range times {
				if !at.Before(from) && at.Before(before) {
					n++
				}
			}
			// The bound is per table (og_objects and choir_events each cut at
			// their tenth row), so an op holds at most twice it.
			if n > 20 {
				t.Errorf("an op [%s,%s) deleted %d rows, bound 10 a table", p.UpdatedFrom, p.UpdatedBefore, n)
			}
			ops++
		}
	}
	if ops < 3 {
		t.Fatalf("47 rows with a bound of 10 took %d ops (one transaction would be 1)", ops)
	}
	replay, _ := vocabUpcastOpenStore(t, "retire-rows-replay")
	tape := vocabUpcastTapeFromBatches(t, batches)
	vocabUpcastReplayTape(t, replay, tape, 0, len(tape))
	if got := retireIDs(t, replay); len(got) != 0 {
		t.Fatalf("replay left %v", got)
	}
}

// E: the cap is keyed on the run's finish, not on its entries, in both
// directions. At 7 days the cap equals the retire window, which keeps a run
// finished exactly that long ago; a second past it the run is retired and a
// second inside it stays.
func TestRunMemoryCarryCapIsKeyedOnTheRunsFinish(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cap := runMemoryCarryMaxAge
	// finished 5 days ago (inside the cap), entries 60 days old: kept. An
	// implementation keyed on entry age retires it.
	memSeedLifecycle(t, h, "owner-1", "fa-1", docAgent("fa"), types.RunCompleted, cap-2*day, 60*day, now)
	// finished past the cap, entries 20 days old (outside the window):
	// retired. An implementation keyed on entry age keeps it.
	memSeedLifecycle(t, h, "owner-1", "fb-1", docAgent("fb"), types.RunCompleted, cap+30*day, 20*day, now)
	memSeedLifecycle(t, h, "owner-1", "fb-2", docAgent("fb"), types.RunCompleted, cap+25*day, 19*day, now)
	// the boundary, with entries as old as the finish.
	memSeedLifecycle(t, h, "owner-1", "ed-at", docAgent("edat"), types.RunCompleted, cap, cap+time.Hour, now)
	memSeedLifecycle(t, h, "owner-1", "ed-past", docAgent("edpast"), types.RunCompleted, cap+time.Second, cap+time.Hour, now)
	memSeedLifecycle(t, h, "owner-1", "ed-in", docAgent("edin"), types.RunCompleted, cap-time.Second, cap-time.Second, now)
	got, c, err := h.store.selectRunMemory(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ed-past", "fb-1", "fb-2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selected %v, want %v (census %+v)", got, want, c.Dispositions)
	}
}

// clearRetireWatermarks forgets the per-store watermarks of earlier tests: the
// key is the store's address, which a later test's store may reuse.
func clearRetireWatermarks() {
	retireCleared.Range(func(k, _ any) bool { retireCleared.Delete(k); return true })
}

// carryCapPastTheFixtures lifts the carry-slot age cap above the ages the
// older tests seed (slots 32 to 50 days old). Those tests pin the slot rules
// themselves (which runs take a slot, in what order, under which records);
// the cap's own behaviour is pinned by TestRunMemoryCarryCap*.
func carryCapPastTheFixtures(t *testing.T) {
	t.Helper()
	was := runMemoryCarryMaxAge
	runMemoryCarryMaxAge = 3650 * 24 * time.Hour
	t.Cleanup(func() { runMemoryCarryMaxAge = was })
}

// F6b: after any pass the carry reader finds the same source as before it, or
// none, never an older run. Every ordering of completed and passivated runs of
// one document agent, one to four runs, with the newest k inside the cap and
// the rest past it; the reader asked with nothing excluded and with the newest
// run excluded (the run now starting). The seat's case is "PC" with k=0: a
// passivated run finished 90 days ago under a completed one finished 35 days ago.
func TestCarryAfterThePassIsTheSameSourceOrNone(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cap := runMemoryCarryMaxAge
	type kase struct {
		name  string
		agent string
		runs  []string // newest first
	}
	var cases []kase
	var runObjs []objectgraph.Object
	var runIDs []string
	var entryProjs []computerevent.RunMemoryEntryProjection
	n := 0
	for size := 1; size <= 4; size++ {
		for mask := 0; mask < 1<<size; mask++ {
			for fresh := 0; fresh <= size; fresh++ {
				n++
				agent := docAgent(fmt.Sprintf("p%d", n))
				c := kase{name: fmt.Sprintf("n=%d mask=%b fresh=%d", size, mask, fresh), agent: agent}
				for i := 0; i < size; i++ {
					id := fmt.Sprintf("p%d-%d", n, i)
					state := types.RunCompleted
					if mask&(1<<i) != 0 {
						state = types.RunPassivated
					}
					var ago time.Duration
					if i < fresh {
						ago = 10*day + time.Duration(i)*day
					} else {
						ago = cap + 5*day + time.Duration(i)*10*day
					}
					fin := now.Add(-ago)
					rec := types.RunRecord{RunID: id, AgentID: agent, OwnerID: "owner-1", ComputerID: "computer-1", TrajectoryID: "trajectory-1", State: state, CreatedAt: fin.Add(-time.Hour), UpdatedAt: fin}
					if state.Terminal() {
						rec.FinishedAt = &fin
					}
					obj, err := lifecycleObject(ogKindRun, "owner-1", "computer-1", id, rec, lifecycleMetadataAgent(id, agent), rec.CreatedAt, rec.UpdatedAt)
					if err != nil {
						t.Fatal(err)
					}
					runObjs = append(runObjs, obj)
					runIDs = append(runIDs, id)
					parentID := ""
					for j, kind := range []types.RunMemoryEntryKind{"message", "message", "rlm_inbox_cursor"} {
						eid := newRunMemoryEntryID()
						entryProjs = append(entryProjs, computerevent.RunMemoryEntryProjection{
							EntryID: eid, RunID: id, OwnerID: "owner-1", AgentID: agent,
							ParentEntryID: parentID, Seq: int64(j + 1), Kind: string(kind), Role: "user",
							MessageJSON: `{"text":"hello"}`, DetailsJSON: `{}`,
							CreatedAt: now.Add(-ago + time.Duration(j)*time.Second).UTC().Format(time.RFC3339Nano),
						})
						parentID = eid
					}
					c.runs = append(c.runs, id)
				}
				cases = append(cases, c)
			}
		}
	}
	if err := h.store.ogStore.PutBatch(ctx, objectgraph.Batch{Objects: runObjs}); err != nil {
		t.Fatalf("batch seed lifecycle runs: %v", err)
	}
	for _, id := range runIDs {
		if _, err := h.store.GetRunByOwnerOG(ctx, "owner-1", id); err == nil {
			t.Fatalf("fixture %s is readable by the owner-scoped id; it must be lifecycle-only", id)
		}
	}
	events, err := runMemoryEvents(entryProjs)
	if err != nil {
		t.Fatalf("build run memory seed events: %v", err)
	}
	for _, ev := range events {
		if err := h.store.AppendProjectionOps(ctx, ev.ops); err != nil {
			t.Fatalf("batch seed run memory entries: %v", err)
		}
	}
	source := func(c kase, exclude string) string {
		id, _, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", c.agent, exclude)
		if err != nil {
			return ""
		}
		return id
	}
	// Sample a representative 10-case subset on the unvalidated JSON-scan path
	// (production uses it until background validation finishes), then check parity
	// against the validated og_key_index path below.
	unvalBefore := map[string][2]string{}
	for _, c := range cases {
		if len(c.runs) == 1 || (len(c.runs) == 2 && (strings.Contains(c.name, "mask=1 ") || strings.Contains(c.name, "mask=10 "))) {
			unvalBefore[c.name] = [2]string{source(c, ""), source(c, c.runs[0])}
		}
	}
	if len(unvalBefore) != 10 {
		t.Fatalf("expected 10 unvalidated parity cases, got %d", len(unvalBefore))
	}
	// Validate the derived-key index once (as production does after boot) so
	// the full 128-case sweep uses og_key_index instead of full-table JSON scans.
	if err := h.store.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 500}); err != nil {
		t.Fatalf("validate derived keys: %v", err)
	}
	before := map[string][2]string{}
	for _, c := range cases {
		before[c.name] = [2]string{source(c, ""), source(c, c.runs[0])}
		if want, ok := unvalBefore[c.name]; ok && before[c.name] != want {
			t.Errorf("%s: validated index returned %v, unvalidated JSON scan returned %v", c.name, before[c.name], want)
		}
	}
	for {
		ops, err := h.store.RetireRunMemory(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if ops == 0 {
			break
		}
	}
	for _, c := range cases {
		after := [2]string{source(c, ""), source(c, c.runs[0])}
		for i := range after {
			if after[i] != "" && after[i] != before[c.name][i] {
				t.Errorf("%s (exclude=%v): the carry source was %q and is now %q", c.name, i == 1, before[c.name][i], after[i])
			}
		}
	}
}

// The seat's reproduction, named: old-ps passivated 90 days ago, new-c
// completed 35 days ago.
func TestCappedSlotIsKeptWhileAnOlderPassivatedRunStays(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	memSeedLifecycle(t, h, "owner-1", "old-ps", docAgent("sc"), types.RunPassivated, 90*day, 90*day, now)
	memSeedLifecycle(t, h, "owner-1", "new-c", docAgent("sc"), types.RunCompleted, 35*day, 35*day, now)
	if id, _, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", docAgent("sc"), ""); err != nil || id != "new-c" {
		t.Fatalf("before the pass: %q, %v", id, err)
	}
	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	if id, _, err := h.store.LatestActorRunMemoryEntries(ctx, "owner-1", "computer-1", docAgent("sc"), ""); err != nil || id != "new-c" {
		t.Fatalf("after the pass the carry is %q, %v; want new-c", id, err)
	}
}

// The row cut cannot split rows that share one updated_at: with more of them
// than the bound they go in one op. That is the true bound; event lines carry
// nanosecond stamps, so it is a degenerate case, stated and pinned here.
func TestRetireRowBoundDoesNotSplitOneTimestamp(t *testing.T) {
	ctx := context.Background()
	clearRetireWatermarks()
	withRetireKnobs(t)
	was := telemetryRetireMaxRows
	telemetryRetireMaxRows = 5
	t.Cleanup(func() { telemetryRetireMaxRows = was })
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	at := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	var script []retireEvent
	for i := 0; i < 12; i++ {
		script = append(script, retireEvent{id: fmt.Sprintf("same-%02d", i), kind: types.EventDeskCell, at: at})
	}
	retireSeed(t, h, script)
	ops, err := h.store.RetireTelemetry(ctx, now)
	if err != nil || ops != 1 {
		t.Fatalf("RetireTelemetry = %d ops, %v; the 12 rows of one timestamp go in one op", ops, err)
	}
	if left := retireIDs(t, h.store); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}
