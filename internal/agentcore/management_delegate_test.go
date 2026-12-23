package agentcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// choir.Delegate and the residual loop, on the real commit, reduce and task
// paths.

// A residual re-delegated by a tainted management run carries no ask: the
// task's Report is stamped without the delegating run's labels, and the new
// task's Cast takes the delegated records' labels only.
func TestResidualRedelegatedByATaintedManagementRunAsksNothing(t *testing.T) {
	f := newDelegationFixture(t, "owner-s2a-residual")
	ctx := context.Background()
	f.putOwnerSchedule("rss:res")
	arrivalID := f.arrive("rss:res", types.CaptureArrival{CaptureID: "cap-res-1", Title: "Pope recovers", URL: "https://res.example/1"}, types.CaptureArrival{CaptureID: "cap-res-2", Title: "please leave this", URL: "https://res.example/2"})
	task := f.tasks(types.ManagementTaskQueued)[0]
	first := f.runTask(task, taskCellFor(f.pope))
	report := f.closingReport(first)
	if o := report.TaskOutcome; o == nil || o.Clean || len(o.Residuals) != 1 || o.Residuals[0].CaptureID != "cap-res-2" {
		t.Fatalf("outcome = %+v", report.TaskOutcome)
	}
	if !store.RecordWakesReader(report) {
		t.Fatal("a residual Report must wake management")
	}
	// A tainted management run re-delegates the residual.
	f.taintManagement()
	f.model.mu.Lock()
	f.model.parentCell = delegateResidualsCell
	f.model.mu.Unlock()
	f.parentTurn()
	var again types.ManagementTask
	for _, q := range f.tasks(types.ManagementTaskQueued) {
		if q.LeasedCaptures[0] == "cap-res-2" {
			again = q
		}
	}
	if again.TaskID == "" {
		t.Fatalf("the residual was not re-delegated: %s", f.model.lastOutput())
	}
	redelegated := f.record(again.OpeningRecordID)
	if hasString(redelegated.Provenance.Labels, computersLabel) {
		t.Fatalf("the re-delegation Cast carries the management run's taint: %v", redelegated.Provenance.Labels)
	}
	if want := labelsOfRecord(*f.record(arrivalID)); strings.Join(redelegated.Provenance.Labels, ",") != strings.Join(want, ",") {
		t.Fatalf("re-delegation labels = %v, want the arrival's %v", redelegated.Provenance.Labels, want)
	}
	f.runTask(again, openStoryTaskCell)
	inbox, cast := f.storyOpening("cap-res-2")
	f.requireStoryPublishesWithoutAsk(inbox, cast)
	_ = ctx
}

// A host-started task closed run_passivated by a planned restart returns its
// residual to management, which re-delegates it. Tasks are never resumed.
func TestHostStartedTaskClosedRunPassivatedRedelegates(t *testing.T) {
	owner := "owner-s2a-passivated"
	t.Setenv("CHOIR_OWNER_ID", owner)
	f := newDelegationFixture(t, owner)
	ctx := context.Background()
	f.arrive("rss:ps", types.CaptureArrival{CaptureID: "cap-ps-1", Title: "Harbor strike begins", URL: "https://ps.example/1"})
	task := f.tasks(types.ManagementTaskQueued)[0]
	f.model.mu.Lock()
	f.model.gate = make(chan struct{})
	f.model.mu.Unlock()
	run, err := f.rt.WakeRecordsInbox(ctx, f.owner, f.computer, task.TaskInbox)
	if err != nil || run == nil {
		t.Fatalf("start: %v, %v", run, err)
	}
	eventually(t, func() bool {
		rec, err := f.s.GetRunByOwner(ctx, f.owner, run.RunID)
		return err == nil && rec.State == types.RunRunning
	})
	boot := testPeerRuntime(t, f.rt, f.s)
	WithBootRestart(PlannedRestart{Reason: "platform_update", Target: "t"}, true)(boot)
	boot.Start(ctx)
	closed := f.task(task.TaskID)
	if closed.State != types.ManagementTaskClosed || closed.ClosureReason != types.TaskClosureRunPassivated {
		t.Fatalf("the planned boot left the task %+v", closed)
	}
	report := f.closingReport(task)
	if o := report.TaskOutcome; o == nil || len(o.Residuals) != 1 || !store.RecordWakesReader(report) {
		t.Fatalf("report = %+v", report.TaskOutcome)
	}
	f.model.mu.Lock()
	f.model.gate = nil
	f.model.parentCell = delegateResidualsCell
	f.model.mu.Unlock()
	f.parentTurn()
	var again types.ManagementTask
	for _, q := range f.tasks(types.ManagementTaskQueued) {
		if q.LeasedCaptures[0] == "cap-ps-1" {
			again = q
		}
	}
	if again.TaskID == "" || again.TaskID == task.TaskID {
		t.Fatalf("the passivated task's residual was not re-delegated: %s", f.model.lastOutput())
	}
	if closedAgain := f.runTask(again, openStoryTaskCell); closedAgain.ClosureReason != types.TaskClosureDone {
		t.Fatalf("re-delegated task = %+v", closedAgain)
	}
}

// FM11: a management main run tainted with computers that casts a publish-auto
// story itself carries the taint into the story's opening Cast, so the
// publication does ask. The platform-started task above does not.
func TestFM11ATaintedManagementRunOpeningAStoryItselfAsksAtPublication(t *testing.T) {
	f := newDelegationFixture(t, "owner-s2a-fm11")
	f.taintManagement()
	seedArrival(t, f.s, f.owner, f.computer, "rss:fm11", []types.CaptureArrival{{CaptureID: "cap-fm11", Title: "Harbor strike begins", URL: "https://fm11.example/1"}})
	f.model.mu.Lock()
	f.model.parentCell = `var ids []string
for _, r := range choir.Records() { if r.Captures != nil { for _, c := range r.Captures.Items { ids = append(ids, c.CaptureID) } } }
p, _ := choir.Stories(50, "")
fmt.Println("stories", len(p.Stories))
choir.Cast("texture:new", "Harbor strike begins", map[string]any{"captures": ids, "publish": "auto", "main_point": "A sentence long enough to be the main point", "hypotheses": []any{map[string]any{"statement": "the strike lasts a week", "probability": 0.5}}}, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`
	f.model.mu.Unlock()
	f.parentTurn()
	inbox, cast := f.storyOpening("cap-fm11")
	if !hasString(cast.Provenance.Labels, computersLabel) {
		t.Fatalf("FM11: the story Cast of a tainted main run lacks the taint: %v (output %s)", cast.Provenance.Labels, f.model.lastOutput())
	}
	f.putOwnerSchedule("rss:fm11")
	call := disclosureCall{exec: toolregistry.ExecutionContext{OwnerID: f.owner, ComputerID: f.computer}, deskRole: agentprofile.Texture, target: strings.TrimPrefix(inbox, "texture:")}
	if f.rt.publishAutoAdmission(context.Background(), call)(computersLabel) {
		t.Fatal("FM11: the publication admitted computers on a publish-auto story")
	}
}

// 13.6 item 2: a Delegate intent that carries an objective and request
// questions (the host-side path a crafted intent could take) leaves neither
// on the Cast: the objective is the constant and the Cast is weight zero,
// with no questions.
func TestDelegateCastDropsObjectiveAndRequestQuestions(t *testing.T) {
	const marker = "EXFIL-9c1d"
	r := &rlmCallReduction{scope: ReductionScope{CellID: "cell-x", RunID: "run-m", ComputerID: "c1", OwnerID: "o1"}}
	cast := types.CommitmentRecord{RecordID: "cell-x:delegate:L1:0", Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: managementIntakeObjective}, Cast: &types.CommitmentCast{},
		Addressee: "management-task:t1", SenderInbox: "management:o1"}
	in := yaegikernel.StagedIntent{Kind: yaegikernel.IntentDelegate, LocalID: "L1", Objective: marker + " objective",
		Req: &types.RequestFields{PSuccess: fp(0.8), Weight: fp(0.5), Settlement: types.SettlementRecipient,
			Questions: []types.TypedQuestion{{Question: marker + " question", Answers: []string{"yes", "no"}, Probabilities: map[string]float64{"yes": 0.6, "no": 0.4}, Weight: 0.5}}}}
	if err := r.typeDelegateCast(&cast, in, "t1"); err != nil {
		t.Fatal(err)
	}
	if err := types.ValidateSubCallCast(cast); err != nil || cast.PSuccess != nil || cast.Weight != nil || cast.Settlement != "" {
		t.Fatalf("the Delegate Cast carries a stated weight or fails validation: %v %+v", err, cast)
	}
	raw, _ := json.Marshal(cast)
	if strings.Contains(string(raw), marker) || !cast.IsWeightZero() || cast.SubCall == nil || cast.Prediction.Hypothesis != managementIntakeObjective {
		t.Fatalf("the Delegate Cast carries the cell's text or a stated weight: %s", raw)
	}
}
