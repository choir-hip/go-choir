package agentcore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/trust"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// testRoundPredictions is a valid predictions block for tests that Cast
// engineering.
const testRoundPredictions = `{"verify_pass": 0.8, "judge_accepts": 0.7, "owner_approves": 0.6, "freeze_minutes": {"estimate": 20, "low": 10, "high": 40, "p": 0.75}, "approval_minutes": {"estimate": 90, "low": 40, "high": 240, "p": 0.6}}`

// withTestRoundPredictions adds the test predictions block to a JSON spec
// that states none.
func withTestRoundPredictions(t *testing.T, spec string) string {
	t.Helper()
	fields := map[string]json.RawMessage{}
	if strings.TrimSpace(spec) != "" {
		if err := json.Unmarshal([]byte(spec), &fields); err != nil {
			return spec
		}
	}
	if _, ok := fields[types.RoundPredictionsField]; !ok {
		fields[types.RoundPredictionsField] = json.RawMessage(testRoundPredictions)
	}
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// P1: a Cast that states no predictions, or states them in a shape the
// runtime would drop, is refused with the shape to state them in.
func TestEngineeringCastWithoutPredictionsIsRefusedWithTheShape(t *testing.T) {
	f := newRebaseCastFixture(t)
	for name, spec := range map[string]string{
		"none":    f.spec(nil),
		"missing": withTestRoundPredictions(t, strings.TrimSuffix(f.spec(nil), "}")+`,"predictions":{"verify_pass":0.8,"freeze_minutes":{"estimate":20,"low":10,"high":40,"p":0.7}}}`),
		"typo":    strings.TrimSuffix(f.spec(nil), "}") + `,"predictions":{"verify_pass":0.8,"judge_accept":0.7,"judge_accepts":0.7,"owner_approves":0.6,"approval_minutes":{"estimate":90,"low":40,"high":240,"p":0.6},"freeze_minutes":{"estimate":20,"low":10,"high":40,"p":0.7}}}`,
		"dogma":   strings.TrimSuffix(f.spec(nil), "}") + `,"predictions":{"verify_pass":1,"judge_accepts":0.7,"owner_approves":0.6,"approval_minutes":{"estimate":90,"low":40,"high":240,"p":0.6},"freeze_minutes":{"estimate":20,"low":10,"high":40,"p":0.7}}}`,
		"inverse": strings.TrimSuffix(f.spec(nil), "}") + `,"predictions":{"verify_pass":0.8,"judge_accepts":0.7,"owner_approves":0.6,"approval_minutes":{"estimate":90,"low":40,"high":240,"p":0.6},"freeze_minutes":{"estimate":60,"low":10,"high":40,"p":0.7}}}`,
	} {
		_, err := f.planRaw(t, spec, f.rebaseObjective())
		if err == nil || !strings.Contains(err.Error(), "states its predictions before the capsule starts") || !strings.Contains(err.Error(), types.RoundPredictionsHow) {
			t.Fatalf("%s: want the predictions refusal with its shape, got %v", name, err)
		}
	}
	if _, err := f.plan(t, f.spec(nil), f.rebaseObjective()); err != nil {
		t.Fatalf("a Cast with its predictions plans: %v", err)
	}
}

// P2, P4, R15, R17: the open derives the round's records from the Cast,
// anchored at the Cast's committed_at; the judgment settles judge_accepts and
// the Freeze settles freeze_minutes with the timestamps on the record.
func TestRoundPredictionsAreStatedAtTheOpenAndSettledByTheRuntime(t *testing.T) {
	f := newRebaseCastFixture(t)
	ctx := context.Background()
	plan, err := f.plan(t, f.spec(nil), f.rebaseObjective())
	if err != nil {
		t.Fatal(err)
	}
	records := types.CommitInboxRecordsRequest{OwnerID: f.owner, ComputerID: f.computer, CommandID: "cell-records:" + plan.AssignmentID, Records: []types.CommitmentRecord{plan.Cast}}
	records.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(records)
	if _, err := f.rt.openDelegatedCastAssignment(ctx, plan, records); err != nil {
		t.Fatalf("open: %v", err)
	}
	cast, err := f.s.GetCommitmentRecord(ctx, f.owner, f.computer, plan.Cast.RecordID)
	if err != nil || cast == nil {
		t.Fatalf("cast record: %v", err)
	}
	stated, err := f.s.ListRulePrecommitRecords(ctx, f.owner, f.computer, plan.AssignmentID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[types.PrecommitRuleKind]types.CommitmentRecord{}
	for _, rec := range stated {
		kinds[rec.Precommit.Rule.Kind] = rec
		// C2: management's arm is the Cast's, never the engineer's thread.
		if want := f.rt.calibrationArmOfCast(ctx, f.computer, cast.RecordID); rec.SubjectRefs[calibrationArmRef] != want || want == "" || rec.SubjectRefs[calibrationArmUnitRef] != calibrationArmUnitCast {
			t.Fatalf("record %s arm %q unit %q, want %q by cast", rec.RecordID, rec.SubjectRefs[calibrationArmRef], rec.SubjectRefs[calibrationArmUnitRef], want)
		}
		if rec.Precommit.Rule.Since != cast.Provenance.CommittedAt || rec.Provenance.AgentID != f.management || rec.SubjectRefs["cast"] != cast.RecordID {
			t.Fatalf("record %s: since %s (cast %s), author %s, refs %v", rec.RecordID, rec.Precommit.Rule.Since, cast.Provenance.CommittedAt, rec.Provenance.AgentID, rec.SubjectRefs)
		}
	}
	for _, kind := range types.RoundPredictionsMandatory {
		if _, ok := kinds[kind]; !ok {
			t.Fatalf("no %s record among %d", kind, len(stated))
		}
	}
	// A second derivation (the settlement pass's) writes nothing new.
	if err := f.rt.stateRoundPredictions(ctx, mustAssignment(t, f, plan.AssignmentID)); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.s.ListRulePrecommitRecords(ctx, f.owner, f.computer, plan.AssignmentID); len(again) != len(stated) {
		t.Fatalf("re-derivation changed the records: %d then %d", len(stated), len(again))
	}

	since, _ := parseCommitmentStamp(cast.Provenance.CommittedAt)
	frozenAt := since.Add(25 * time.Minute)
	freeze := types.EngineeringFreezeObservation{FrozenAt: frozenAt, BundleDigest: "sha256:" + strings.Repeat("a", 64), OperationID: "op-1"}
	f.rt.settleRulePrecommits(ctx, f.owner, f.computer, plan.AssignmentID, "freeze", frozenAt, func(rule types.PrecommitRule) (types.RuleSettlement, bool) {
		return types.SettleRuleOnFreeze(rule, freeze)
	})
	verdict := types.EngineeringVerifyObservation{Decision: "pass", BundleDigest: freeze.BundleDigest, VerifierRefs: []string{"ref-1"}, OperationID: "op-1", OperationState: "awaiting_approval"}
	f.rt.settleRulePrecommits(ctx, f.owner, f.computer, plan.AssignmentID, "verify", frozenAt.Add(time.Minute), func(rule types.PrecommitRule) (types.RuleSettlement, bool) {
		return types.SettleRuleOnVerify(rule, verdict)
	})
	for kind, want := range map[types.PrecommitRuleKind]string{types.PrecommitRuleFreezeMinutes: "yes", types.PrecommitRuleJudgeAccepts: "yes", types.PrecommitRuleVerifyPass: "yes"} {
		resolve, err := f.s.GetCommitmentRecord(ctx, f.owner, f.computer, types.RuleResolveRecordID(kinds[kind].RecordID))
		if err != nil || resolve == nil || resolve.Resolve == nil || resolve.Resolve.Verdict != want {
			t.Fatalf("%s: resolve %+v, %v", kind, resolve, err)
		}
		if kind == types.PrecommitRuleFreezeMinutes {
			refs := resolve.SubjectRefs
			if refs[types.RuleRefActualS] != "1500" || refs[types.RuleRefCastAt] != since.UTC().Format(time.RFC3339Nano) || refs[types.RuleRefFreezeAt] != frozenAt.UTC().Format(time.RFC3339Nano) {
				t.Fatalf("freeze_minutes resolve refs %v", refs)
			}
		}
	}
	// The owner's approval settles owner_approves and approval_minutes,
	// naming the actor (S1).
	op := selfdev.Operation{OperationID: "op-1", ComputerID: f.computer, IdempotencyKey: store.EngineeringFreezeIdempotencyKey(plan.AssignmentID), DecisionActor: f.owner}
	f.rt.settleOwnerActPrecommits(ctx, f.owner, op, types.OwnerActApprove)
	for _, kind := range []types.PrecommitRuleKind{types.PrecommitRuleOwnerApproves, types.PrecommitRuleApprovalMinutes} {
		resolve, err := f.s.GetCommitmentRecord(ctx, f.owner, f.computer, types.RuleResolveRecordID(kinds[kind].RecordID))
		if err != nil || resolve == nil || resolve.Resolve == nil || resolve.SubjectRefs[types.RuleRefDelegated] != "false" || resolve.SubjectRefs[types.RuleRefDecisionActor] != f.owner {
			t.Fatalf("%s: resolve %+v, %v", kind, resolve, err)
		}
		if kind == types.PrecommitRuleOwnerApproves && resolve.Resolve.Verdict != "yes" {
			t.Fatalf("owner_approves: %s", resolve.Resolve.Verdict)
		}
	}
	// The calibration digest counts them on engineering's record.
	all, err := f.s.ListCommitmentRecords(ctx, f.owner, f.computer, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	obs, _ := collectCalibration(f.rt.calibrationSalt(ctx, f.computer), all, nil, nil)
	got := map[string]bool{}
	for _, o := range obs {
		if o.Desk == "engineering" && o.Thread == "engineering:"+plan.AssignmentID {
			got[o.ClaimType] = o.Y == 1
		}
	}
	// Approved at once, outside the 40-240 minute interval: settled "no".
	want := map[string]bool{"verify_pass": true, "judge_accepts": true, "owner_approves": true, "freeze_minutes": true, "approval_minutes": false}
	for _, kind := range types.RoundPredictionsMandatory {
		if y, ok := got[string(kind)]; !ok || y != want[string(kind)] {
			t.Fatalf("engineering observations %v: %s settled %v (present %v)", got, kind, y, ok)
		}
	}
}

// P3: the engineer's view of its Cast does not carry the predictions.
func TestEngineerViewDropsTheRoundPredictions(t *testing.T) {
	v := yaegikernel.InboxRecord{Body: withTestRoundPredictions(t, `{"parent":"cell:x"}`), Request: &yaegikernel.InboxRequest{RecordID: "cell:x", From: "texture:d", Objective: "o", Body: "b"}}
	requestIntoBody(&v)
	if strings.Contains(v.Body, "predictions") || strings.Contains(v.Body, "judge_accepts") || !strings.Contains(v.Body, `"parent":"cell:x"`) {
		t.Fatalf("engineer view: %s", v.Body)
	}
}

// P5: a Cast from before predictions derives no records.
func TestCastWithoutPredictionsBlockDerivesNothing(t *testing.T) {
	cast := types.CommitmentRecord{RecordID: "c", Directive: &types.CommitmentDirective{Body: `{"parent":"p"}`}}
	recs, err := roundPredictionRecords(cast, types.EngineeringAssignment{AssignmentID: "a"})
	if err != nil || len(recs) != 0 {
		t.Fatalf("old cast: %d records, %v", len(recs), err)
	}
}

func mustAssignment(t *testing.T, f *rebaseCastFixture, id string) types.EngineeringAssignment {
	t.Helper()
	a, err := f.s.GetEngineeringAssignment(context.Background(), f.owner, f.computer, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// live8 trace: every precommit refusal carries the shape to send.
func TestPrecommitRefusalsNameTheShape(t *testing.T) {
	for _, raw := range []string{`{"question":"q","resolver":"r"}`, `{"question":"q","distribution":"high","resolver":"r"}`, `{"p":0.5,"resolver":"r"}`, `{"question":"q","p":0.5}`} {
		_, err := typedCommitmentPrecommit(raw)
		if err == nil || !strings.Contains(err.Error(), types.PrecommitShapeExample) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	in := yaegikernel.StagedIntent{LocalID: "p1", Kind: yaegikernel.IntentPrecommit, Precommit: `{"question":"q","p":0.5,"resolver":"rule","rule":{"kind":"judge_accept"}}`}
	err := validateEngineeringPrecommit("engineering", in, []yaegikernel.StagedIntent{in})
	if err == nil || !strings.Contains(err.Error(), types.RulePrecommitClockExample) {
		t.Fatalf("rule refusal: %v", err)
	}
	ok := yaegikernel.StagedIntent{LocalID: "p2", Kind: yaegikernel.IntentPrecommit, Precommit: types.FillShapePlaceholders(types.RulePrecommitClockExample)}
	if err := validateEngineeringPrecommit("engineering", ok, []yaegikernel.StagedIntent{ok}); err != nil {
		t.Fatalf("the clock example is refused: %v", err)
	}
}

// R20 (live8: "Freeze within 40 minutes" staged 21 s before its Freeze):
// every rule precommit records stated_at; a clock claim after the run's
// first build is kept, marked late, and never scored; an outcome claim is
// not late before the Freeze; the late share is counted per stating desk.
func TestLateClockPrecommitIsKeptMarkedAndNeverScored(t *testing.T) {
	rt, s, _ := c1eRuntime(t)
	ctx := context.Background()
	seed, err := store.SeedEngineeringAssignmentAuthority(s, "owner-late", rt.TextureComputerID(), 1)
	if err != nil {
		t.Fatal(err)
	}
	assignment, run := c1eOpenBound(t, s, seed, 0)
	r := &rlmCallReduction{active: true, mb: rt, st: rt.store, ledger: rt.store, rec: &run, scope: ReductionScope{
		FromAgentID: run.AgentID, DeskAgentID: run.AgentID, FromRole: agentprofile.Engineering, ChannelID: run.AgentID,
		RunID: run.RunID, OwnerID: seed.OwnerID, ComputerID: seed.ComputerID, CellID: "cell-late-1",
	}}
	early := rulePrecommitIntent(t, "early", 0.7, map[string]any{"kind": "freeze_minutes", "estimate_minutes": 20, "low_minutes": 10, "high_minutes": 40})
	if _, err := r.commitEngineeringPrecommit(ctx, early); err != nil {
		t.Fatal(err)
	}
	rt.jobTable = &fakeJobTable{view: yaegikernel.JobView{ID: "job-1", Argv: []string{"go", "build", "./..."}}}
	r.scope.CellID = "cell-late-2"
	late := rulePrecommitIntent(t, "late", 0.9, map[string]any{"kind": "freeze_within", "within_minutes": 40})
	outcome := rulePrecommitIntent(t, "outcome", 0.8, map[string]any{"kind": "tests_pass"})
	for _, in := range []yaegikernel.StagedIntent{late, outcome} {
		if _, err := r.commitEngineeringPrecommit(ctx, in); err != nil {
			t.Fatalf("%s: %v", in.LocalID, err)
		}
	}
	listed, err := s.ListRulePrecommitRecords(ctx, seed.OwnerID, seed.ComputerID, assignment.AssignmentID)
	if err != nil || len(listed) != 3 {
		t.Fatalf("listed %d, %v", len(listed), err)
	}
	lateKinds := map[types.PrecommitRuleKind]bool{}
	for _, rec := range listed {
		if rec.SubjectRefs[types.RuleRefStatedAt] == "" || rec.SubjectRefs[types.RuleRefStatedBy] != "precommit" {
			t.Fatalf("%s: no stated_at: %v", rec.RecordID, rec.SubjectRefs)
		}
		lateKinds[rec.Precommit.Rule.Kind] = types.LateRulePrecommit(rec)
	}
	if lateKinds[types.PrecommitRuleFreezeMinutes] || !lateKinds[types.PrecommitRuleFreezeWithin] || lateKinds[types.PrecommitRuleTestsPass] {
		t.Fatalf("late marks %v: want only the clock claim after the build", lateKinds)
	}
	all, _ := s.ListCommitmentRecords(ctx, seed.OwnerID, seed.ComputerID, "", 500)
	if sd := types.RulePrecommitSayDo(all, "engineering:"); sd.Late != 1 || sd.Overall.Committed != 2 {
		t.Fatalf("say-do %+v: the late claim must be counted apart, not scored", sd)
	}
	share := calibrationLateShares(all)["engineering"]
	if share.Stated != 3 || share.Late != 1 {
		t.Fatalf("late share %+v", share)
	}
	_, pending := collectCalibration(rt.calibrationSalt(ctx, seed.ComputerID), all, nil, nil)
	for _, p := range pending {
		if p.ClaimType == string(types.PrecommitRuleFreezeWithin) {
			t.Fatal("the late claim is pending in the digest")
		}
	}
}

// C1-C3: the claims read lists the round's rule precommits stated against
// what happened, and refuses another computer's id.
func TestCalibrationClaimsListStatedAgainstActual(t *testing.T) {
	f := newRebaseCastFixture(t)
	ctx := context.Background()
	plan, err := f.plan(t, f.spec(nil), f.rebaseObjective())
	if err != nil {
		t.Fatal(err)
	}
	records := types.CommitInboxRecordsRequest{OwnerID: f.owner, ComputerID: f.computer, CommandID: "cell-records:" + plan.AssignmentID, Records: []types.CommitmentRecord{plan.Cast}}
	records.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(records)
	if _, err := f.rt.openDelegatedCastAssignment(ctx, plan, records); err != nil {
		t.Fatal(err)
	}
	cast, _ := f.s.GetCommitmentRecord(ctx, f.owner, f.computer, plan.Cast.RecordID)
	since, _ := parseCommitmentStamp(cast.Provenance.CommittedAt)
	frozenAt := since.Add(35 * time.Minute)
	f.rt.settleRulePrecommits(ctx, f.owner, f.computer, plan.AssignmentID, "freeze", frozenAt, func(rule types.PrecommitRule) (types.RuleSettlement, bool) {
		return types.SettleRuleOnFreeze(rule, types.EngineeringFreezeObservation{FrozenAt: frozenAt, OperationID: "op-9"})
	})
	for _, assignment := range []string{plan.AssignmentID, ""} {
		claims, err := f.rt.calibrationClaims(ctx, f.owner, f.computer, assignment)
		if err != nil || len(claims) != len(types.RoundPredictionsMandatory) {
			t.Fatalf("assignment %q: %d claims, %v", assignment, len(claims), err)
		}
		for _, c := range claims {
			if c.Desk != "management" || c.StatedBy != "cast" || c.Late || c.Cast != cast.RecordID || c.Assignment != plan.AssignmentID || c.StatedAt != cast.Provenance.CommittedAt {
				t.Fatalf("claim %+v", c)
			}
			if c.Kind == string(types.PrecommitRuleFreezeMinutes) {
				if c.Answer != "yes" || c.ActualS == nil || *c.ActualS != 2100 || c.Estimate != 20 || c.Low != 10 || c.High != 40 || c.P != 0.75 || c.Operation != "op-9" || c.SettledAt == "" {
					t.Fatalf("freeze_minutes claim %+v", c)
				}
			} else if c.Answer != "" {
				t.Fatalf("%s settled before its event: %+v", c.Kind, c)
			}
		}
	}
	// The round receipt reads the same claims: the Cast's, stated against
	// what happened.
	preds := f.rt.roundPredictions(ctx, f.owner, f.computer, plan.AssignmentID, plan.Cast.RecordID)
	if len(preds) != len(types.RoundPredictionsMandatory) {
		t.Fatalf("round predictions %+v", preds)
	}
	refs := map[string]string{"total_s": "3000"}
	types.RoundPredictionRefs(refs, preds)
	if line := types.RoundLineFromRefs(refs); !strings.Contains(line, "Freeze predicted 20 min (10-40), took 35") {
		t.Fatalf("receipt line %q", line)
	}
	h := &APIHandler{rt: f.rt}
	req := httptest.NewRequest(http.MethodGet, "/api/calibration/claims?computer_id=computer-elsewhere", nil)
	req.Header.Set("X-Authenticated-User", f.owner)
	rec := httptest.NewRecorder()
	h.HandleCalibrationClaims(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("another computer's id: %d %s", rec.Code, rec.Body)
	}
}

// G10 slice 2: the self-settlement guard's writer. Management states
// verify_pass and judge_accepts, and management's own Verify settles them
// (types.SettleRuleOnVerify): an outcome the sender emits itself. The host
// stamps SubjectRefs["outcome_emitter"] on exactly those two records, from
// the Cast's own provenance, so the trust view's guard (trust.selfFulfilling)
// has something to read.
func guardTestCast(spec string) types.CommitmentRecord {
	return types.CommitmentRecord{
		RecordID:   "cast-g10",
		Directive:  &types.CommitmentDirective{Body: spec},
		Provenance: types.CommitmentProvenance{AgentID: "management:run-1", CommittedAt: "2026-12-01T10:00:00Z"},
	}
}

func guardTestRecords(t *testing.T, spec string) map[types.PrecommitRuleKind]types.CommitmentRecord {
	t.Helper()
	recs, err := roundPredictionRecords(guardTestCast(spec), types.EngineeringAssignment{AssignmentID: "a-g10"})
	if err != nil {
		t.Fatal(err)
	}
	out := map[types.PrecommitRuleKind]types.CommitmentRecord{}
	for _, r := range recs {
		out[r.Precommit.Rule.Kind] = r
	}
	return out
}

// Fails before the change: no record carries the stamp. Fails if the stamp
// is too wide: the host-settled record (freeze_minutes) is
// an outcome the clock decides and must stay in the view.
func TestRoundPredictionStampsTheEmitterOnlyOnItsOwnOutcomes(t *testing.T) {
	recs := guardTestRecords(t, `{"predictions":`+testRoundPredictions+`}`)
	stamped := map[types.PrecommitRuleKind]bool{
		types.PrecommitRuleVerifyPass: true, types.PrecommitRuleJudgeAccepts: true,
		types.PrecommitRuleOwnerApproves: true, types.PrecommitRuleApprovalMinutes: true,
	}
	if len(recs) != 5 {
		t.Fatalf("the round states %d kinds, want 5", len(recs))
	}
	for kind, rec := range recs { // every kind the predictions emit
		got, has := rec.SubjectRefs[types.OutcomeEmitterRef]
		if stamped[kind] {
			if got != "management" {
				t.Fatalf("%s: outcome_emitter %q, want management (refs %v)", kind, got, rec.SubjectRefs)
			}
			continue
		}
		if has {
			t.Fatalf("%s: stamped %q on an outcome the clock decides", kind, got)
		}
	}
	for kind := range stamped {
		if _, ok := recs[kind]; !ok {
			t.Fatalf("no %s record", kind)
		}
	}
}

// The stamp is host code from the Cast's provenance: a predictions block
// that tries to carry its own refs is refused by the strict decode, and a
// Cast from a system agent (no desk) gets no stamp rather than a guessed one.
func TestRoundPredictionEmitterIsNotTheActorsToSet(t *testing.T) {
	spec := `{"predictions":` + strings.TrimSuffix(testRoundPredictions, "}") + `, "subject_refs": {"outcome_emitter": "texture"}}}`
	if _, err := roundPredictionRecords(guardTestCast(spec), types.EngineeringAssignment{AssignmentID: "a-g10"}); err == nil {
		t.Fatal("a predictions block carrying its own subject_refs was accepted")
	}
	cast := guardTestCast(`{"predictions":` + testRoundPredictions + `}`)
	cast.Provenance.AgentID = "system:host"
	recs, err := roundPredictionRecords(cast, types.EngineeringAssignment{AssignmentID: "a-g10"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if _, has := r.SubjectRefs[types.OutcomeEmitterRef]; has {
			t.Fatalf("%s: a system Cast produced a stamp %v", r.Precommit.Rule.Kind, r.SubjectRefs)
		}
	}
}

// The test the station asks for: derive the round's records exactly as the
// runtime does, settle them as the runtime does (a system:rule resolve), and
// run the trust view. The verify_pass, judge_accepts, owner_approves and approval_minutes Items must not reach
// it (excluded self_fulfilling); a freeze_minutes Item, decided by the clock,
// still does.
func TestVerifyPassItemNeverReachesTheTrustView(t *testing.T) {
	recs := guardTestRecords(t, `{"predictions":`+testRoundPredictions+`}`)
	resolve := func(rec types.CommitmentRecord) types.CommitmentRecord {
		return types.CommitmentRecord{
			RecordID: types.RuleResolveRecordID(rec.RecordID), Kind: types.CommitmentKindResolve, ParentID: rec.RecordID,
			Provenance: types.CommitmentProvenance{AgentID: "system:rule", CommittedAt: "2026-12-01T11:00:00Z"},
			Resolve:    &types.CommitmentResolve{Verdict: types.PrecommitAnswerYes},
		}
	}
	var in trust.Inputs
	for _, kind := range []types.PrecommitRuleKind{types.PrecommitRuleVerifyPass, types.PrecommitRuleJudgeAccepts, types.PrecommitRuleOwnerApproves, types.PrecommitRuleApprovalMinutes, types.PrecommitRuleFreezeMinutes} {
		in.Records = append(in.Records, recs[kind], resolve(recs[kind]))
	}
	p := trust.DefaultParams()
	p.Now = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	view := trust.Derive(in, p)
	self := map[string]bool{}
	for _, e := range view.Excluded {
		if e.Reason == trust.ExcludedSelfFulfilling {
			self[e.RecordID] = true
		}
	}
	for _, kind := range []types.PrecommitRuleKind{types.PrecommitRuleVerifyPass, types.PrecommitRuleJudgeAccepts, types.PrecommitRuleOwnerApproves, types.PrecommitRuleApprovalMinutes} {
		if !self[recs[kind].RecordID] {
			t.Fatalf("%s was not excluded as self_fulfilling: excluded %+v rows %+v", kind, view.Excluded, view.Rows)
		}
	}
	if self[recs[types.PrecommitRuleFreezeMinutes].RecordID] {
		t.Fatal("freeze_minutes, decided by the clock, was excluded as self_fulfilling")
	}
	counted := 0
	for _, r := range view.Rows {
		counted += r.Evidence[trust.E1]
	}
	if counted != 1 {
		t.Fatalf("E1 evidence %v, want exactly the freeze_minutes Item: rows %+v", counted, view.Rows)
	}
}

// G1: the writer and the guard name the desk with one function
// (trust.RecordDesk, the guard's own derivation applied to the record the
// writer built). A self-decided record with no derivable desk is stamped
// with nothing and the view counts nothing from it (it skips a record with no
// desk), so it is never a counted self-decided record.
func TestRoundPredictionEmitterIsTheGuardsOwnDeskOfTheRecord(t *testing.T) {
	recs := guardTestRecords(t, `{"predictions":`+testRoundPredictions+`}`)
	for kind, rec := range recs {
		// A literal on the other side: the guard's desk of this Cast's
		// agent ("management:run-1") is management, written out here.
		if got := trust.RecordDesk(rec); got != "management" {
			t.Fatalf("%s: the guard's desk of the record is %q, want management", kind, got)
		}
		want := ""
		if types.RuleDecidedByStatersOwnAct(kind) {
			want = "management"
		}
		if got := rec.SubjectRefs[types.OutcomeEmitterRef]; got != want {
			t.Fatalf("%s: stamp %q, want %q", kind, got, want)
		}
	}
}

// A restated record copies p0's SubjectRefs and replaces provenance
// (restatementRecord). This pins only the case that exists today: a
// restatement run as management of a management-stated record keeps the stamp
// and it equals the guard's desk of the restated record. It does not pin
// which desk restates (restatementRecord does not re-derive the emitter); if
// another desk restates a management Cast, the stamp would still name
// management, the desk that decides, and this test would then fail on the
// equality so the question is decided on purpose.
func TestRestatedRoundRecordKeepsTheEmitterEqualToItsDesk(t *testing.T) {
	recs := guardTestRecords(t, `{"predictions":`+testRoundPredictions+`}`)
	scope := ReductionScope{FromAgentID: "management:run-2", CellID: "cell-9", ModelID: "p/m"}
	for kind, p0 := range recs {
		if !types.RuleDecidedByStatersOwnAct(kind) {
			continue
		}
		r := restatementRecord(p0, *p0.Precommit, scope, "restate")
		if got, want := r.SubjectRefs[types.OutcomeEmitterRef], trust.RecordDesk(r); got != "management" || got != want {
			t.Fatalf("%s: restated emitter %q, guard desk of the restated record %q, want management", kind, got, want)
		}
	}
}

func TestSelfDecidedRoundRecordWithNoDeskCountsForNothing(t *testing.T) {
	for _, agent := range []string{"system:host", "", "  "} {
		cast := guardTestCast(`{"predictions":` + testRoundPredictions + `}`)
		cast.Provenance.AgentID = agent
		cast.Provenance.Desk = "management" // the Cast's desk is not the derived record's: the guard reads the record
		recs, err := roundPredictionRecords(cast, types.EngineeringAssignment{AssignmentID: "a-g10"})
		if err != nil {
			t.Fatal(err)
		}
		var in trust.Inputs
		for _, r := range recs {
			if trust.RecordDesk(r) != "" {
				t.Fatalf("agent %q: record %s has a desk %q", agent, r.RecordID, trust.RecordDesk(r))
			}
			in.Records = append(in.Records, r, types.CommitmentRecord{
				RecordID: types.RuleResolveRecordID(r.RecordID), Kind: types.CommitmentKindResolve, ParentID: r.RecordID,
				Provenance: types.CommitmentProvenance{AgentID: "system:rule", CommittedAt: "2026-12-01T11:00:00Z"},
				Resolve:    &types.CommitmentResolve{Verdict: types.PrecommitAnswerYes},
			})
		}
		p := trust.DefaultParams()
		p.Now = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
		if v := trust.Derive(in, p); len(v.Rows) != 0 {
			t.Fatalf("agent %q: a record with no desk moved a posterior: %+v", agent, v.Rows)
		}
	}
}

// G2: the Cast's provenance reaches roundPredictionRecords host-set. The Cast
// record is built by commitmentRecordForIntent (inboxRecordForIntent calls it,
// engineering_assignment_runtime.go, the Cast plan): AgentID is
// scope.FromAgentID (rlm_reduce.go, the record literal) and Desk is stamped by
// stampRequestRecord from scope.DeskAgentID. A StagedIntent has no provenance
// field, and ParseRequestFields refuses agent_id, desk and provenance keys in
// a cell's request fields (types/request_record.go cellForbiddenRequestKeys).
func TestCastProvenanceIsTheHostsNotTheCallers(t *testing.T) {
	scope := ReductionScope{FromAgentID: "texture:doc-1", DeskAgentID: "texture:doc-1", RunID: "run-7", CellID: "cell-7", ModelID: "p/m", OwnerID: "o"}
	body := `{"agent_id":"management:forged","desk":"management","provenance":{"agent_id":"management:forged"},"predictions":` + testRoundPredictions + `}`
	in := yaegikernel.StagedIntent{Kind: yaegikernel.IntentCast, LocalID: "t1", ToDesk: "engineering", Objective: "x", Statement: body, Req: testRequest()}
	rec := commitmentRecordForIntent(scope, in)
	if rec.Provenance.AgentID != "texture:doc-1" || strings.Contains(rec.Provenance.Desk, "management") {
		t.Fatalf("a caller's agent id or desk reached provenance: %+v", rec.Provenance)
	}
	rec.Directive = &types.CommitmentDirective{Body: body}
	recs, err := roundPredictionRecords(rec, types.EngineeringAssignment{AssignmentID: "a"})
	if err != nil {
		// the strict decode refuses unknown keys outside predictions only if present there
		t.Fatal(err)
	}
	stamped := 0
	for _, r := range recs {
		got, has := r.SubjectRefs[types.OutcomeEmitterRef]
		if has != types.RuleDecidedByStatersOwnAct(r.Precommit.Rule.Kind) || (has && got != "texture") {
			t.Fatalf("%s: emitter %q (stamped %v) did not come from the Cast's host-set agent", r.Precommit.Rule.Kind, got, has)
		}
		if has {
			stamped++
		}
	}
	if stamped == 0 {
		t.Fatal("no record was stamped: the forgery check proved nothing")
	}
	// The named-key refusal itself (cellForbiddenRequestKeys), not the
	// unknown-field refusal that would also stop these keys: emptying the
	// list changes the message.
	for _, key := range []string{"agent_id", "desk", "provenance"} {
		_, err := types.ParseRequestFields(`{"p_success":0.5,"weight":0.5,"settlement":"recipient","` + key + `":"management"}`)
		if err == nil || !strings.Contains(err.Error(), "stamped by the reducer") {
			t.Fatalf("a cell's request fields carrying %q: want the stamped-by-the-reducer refusal, got %v", key, err)
		}
	}
}
