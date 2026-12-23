package agentcore

// Total intake closure (2026-12-23). The live Paper held 1,535 queued intake
// tasks (1,037 of them delegated) in all 8 management slots. Failure list,
// written before the code:
//
//   F1  choir.Delegate still opens an intake task;
//   F2  a kind that was never intake is refused as "retired";
//   F3  the starter claims a queued retired intake task (host-minted or
//       delegated), or retired tasks ahead of an eligible one take its slot;
//   F4  a retired task that reaches the starter directly is claimed or errors;
//   F5  the sweep skips delegated intake tasks (ParentRunID != "");
//   F6  the sweep commits one task per transaction instead of batches;
//   F7  one task that cannot close blocks the rest of its batch;
//   F8  a running task is closed by the sweep;
//   F9  superseded closing Reports fill management's next read, or hide the
//       real record behind them past the read window;
//   F10 a second pass closes or requeues again;
//   F11 a recent undisposed capture is dropped, or a settled, old or
//       already-closed one is sent to the Capture Desk.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// retiredProductionFixture is a delegation fixture running the product's
// retirement rule (the shared fixture keeps intake open for the lifecycle
// tests of tasks already on the tape).
func retiredProductionFixture(t *testing.T, owner string) *delegationFixture {
	t.Helper()
	f := newDelegationFixture(t, owner)
	f.rt.managementTaskRetired = nil
	return f
}

func intakeCaptures(prefix string, n int) []types.CaptureArrival {
	out := make([]types.CaptureArrival, n)
	for i := range out {
		id := fmt.Sprintf("%s-%03d", prefix, i)
		out[i] = types.CaptureArrival{CaptureID: id, Title: id, URL: "https://intake.example/" + id}
	}
	return out
}

func TestPlanDelegationRefusesRetiredIntakeOnly(t *testing.T) {
	f := retiredProductionFixture(t, "owner-retired-delegate")
	r := &rlmCallReduction{mb: f.rt, scope: ReductionScope{OwnerID: f.owner, ComputerID: f.computer, CellID: "cell-1"}}
	plan := func(kind string) error {
		body, err := json.Marshal(yaegikernel.DelegateSpec{Kind: kind, Groups: [][]string{{"rec-1"}}})
		if err != nil {
			t.Fatal(err)
		}
		casts, tasks, err := r.planDelegation(context.Background(), yaegikernel.StagedIntent{LocalID: "d1", Kind: yaegikernel.IntentDelegate, Body: string(body)})
		if len(casts) != 0 || len(tasks) != 0 {
			t.Fatalf("delegate %s planned %d casts, %d tasks", kind, len(casts), len(tasks))
		}
		return err
	}
	if err := plan(yaegikernel.TaskKindIntake); err == nil || !strings.Contains(err.Error(), "retired") || !strings.Contains(err.Error(), "Capture Desk") {
		t.Fatalf("delegate intake: err = %v; want the retired refusal naming the Capture Desk", err)
	}
	for _, kind := range []string{"story", "research", "remediate", "brief"} {
		if err := plan(kind); err == nil || strings.Contains(err.Error(), "retired") {
			t.Fatalf("delegate %s: err = %v; want the unchanged not-open refusal", kind, err)
		}
		if isRetiredIntakeTask(types.ManagementTask{Kind: types.ManagementTaskKind(kind)}) {
			t.Fatalf("kind %s is treated as retired", kind)
		}
	}
}

func TestStartQueuedSkipsRetiredIntakeBeforeSlots(t *testing.T) {
	f := retiredProductionFixture(t, "owner-retired-start")
	ctx := context.Background()
	for i, c := range intakeCaptures("host", 60) {
		f.arrive(fmt.Sprintf("rss:h%02d", i), c)
	}
	for i, c := range intakeCaptures("dg", 40) {
		f.legacyDelegatedTask(fmt.Sprintf("rss:d%02d", i), "run-management-1", c)
	}
	f.arrive("rss:last", types.CaptureArrival{CaptureID: "cap-eligible", Title: "eligible", URL: "https://intake.example/eligible"})
	queued := f.tasks(types.ManagementTaskQueued)
	if len(queued) != 101 {
		t.Fatalf("setup: %d queued, want 101", len(queued))
	}

	// Under the product's rule nothing starts and nothing is claimed.
	rec, err := f.rt.startQueuedManagementTasks(ctx, f.owner, f.computer)
	if err != nil || rec != nil {
		t.Fatalf("starter over a retired queue = %v, %v; want no run", rec, err)
	}
	// A retired task handed to the starter directly is refused without a claim.
	rec, err = f.rt.startManagementTask(ctx, queued[0], 1)
	if err != nil || rec != nil {
		t.Fatalf("direct start of a retired task = %v, %v; want a clean refusal", rec, err)
	}
	if n := len(f.tasks(types.ManagementTaskQueued)); n != 101 {
		t.Fatalf("queued after refusals = %d, want 101 untouched", n)
	}

	// The one slot goes to the eligible task behind 100 retired ones. Intake
	// is the only task kind today, so the eligible one is named by the rule.
	eligible := queued[len(queued)-1].TaskID
	f.rt.managementTaskRetired = func(task types.ManagementTask) bool {
		return task.TaskID != eligible && isRetiredIntakeTask(task)
	}
	rec, err = f.rt.startQueuedManagementTasks(ctx, f.owner, f.computer)
	if err != nil || rec == nil {
		t.Fatalf("starter = %v, %v; want the eligible task's run", rec, err)
	}
	if got := f.task(eligible); got.RunID != rec.RunID {
		t.Fatalf("eligible task = %+v; want it bound to run %s", got, rec.RunID)
	}
	if n := len(f.tasks(types.ManagementTaskQueued)); n != 100 {
		t.Fatalf("queued = %d, want the 100 retired ones", n)
	}
	waitForStoredRunTerminalState(t, f.s, rec.RunID, 60*time.Second)
}

func TestSupersedeClosesAllRetiredIntakeInBatches(t *testing.T) {
	f := retiredProductionFixture(t, "owner-supersede-batches")
	ctx := context.Background()
	for i, c := range intakeCaptures("host", 65) {
		f.arrive(fmt.Sprintf("rss:h%02d", i), c)
	}
	var delegated []types.ManagementTask
	for i, c := range intakeCaptures("dg", 10) {
		delegated = append(delegated, f.legacyDelegatedTask(fmt.Sprintf("rss:d%02d", i), "run-management-1", c))
	}
	queued := f.tasks(types.ManagementTaskQueued)
	running, err := f.s.ClaimManagementTask(withKindCustodian(ctx, "choir.management_task"), f.owner, f.computer, queued[0].TaskID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// One task in the second batch cannot close, alone or in a batch.
	poisoned := queued[60].TaskID
	var sizes []int
	f.rt.commitTaskClosures = func(ctx context.Context, req types.CommitInboxRecordsRequest) error {
		sizes = append(sizes, len(req.Records))
		for _, r := range req.Records {
			if r.TaskOutcome != nil && r.TaskOutcome.TaskID == poisoned {
				return errors.New("poisoned closure")
			}
		}
		_, err := f.s.CommitInboxRecords(ctx, req)
		return err
	}
	wakesBefore := f.outboxWakes(f.management(), "")

	res, err := f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 74 queued: one batch of 50, one of 24 that fails and falls back to 24
	// singles, of which 23 close.
	if res.Queued != 74 || res.Closed != 73 || res.Skipped != 1 || res.Remaining != 0 {
		t.Fatalf("pass = %+v; want queued=74 closed=73 skipped=1 remaining=0", res)
	}
	if len(sizes) != 26 || sizes[0] != 50 || sizes[1] != 24 || sizes[2] != 1 {
		t.Fatalf("commit sizes = %v; want 50, 24, then 24 singles", sizes)
	}
	for _, task := range delegated {
		if task.TaskID == poisoned {
			continue
		}
		if got := f.task(task.TaskID); got.State != types.ManagementTaskClosed || got.ClosureReason != types.TaskClosureSuperseded {
			t.Fatalf("delegated task = %+v; want superseded", got)
		}
	}
	if got := f.task(running.TaskID); got.State != types.ManagementTaskRunning {
		t.Fatalf("running task = %+v; want it left running", got)
	}
	if got := f.task(poisoned); got.State != types.ManagementTaskQueued {
		t.Fatalf("poisoned task = %+v; want it left queued", got)
	}
	if after := f.outboxWakes(f.management(), ""); after != wakesBefore {
		t.Fatalf("management wakes %d -> %d across the sweep", wakesBefore, after)
	}

	f.rt.commitTaskClosures = nil
	res, err = f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	if err != nil || res.Closed != 1 {
		t.Fatalf("resumed pass = %+v, %v; want the one left", res, err)
	}
	res, err = f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	if err != nil || res.Closed != 0 || res.Queued != 0 || res.RequeuedCaptures != 0 {
		t.Fatalf("third pass = %+v, %v; want nothing", res, err)
	}
}

func TestSupersedeReportsStayOutOfManagementReads(t *testing.T) {
	f := retiredProductionFixture(t, "owner-supersede-quiet")
	ctx := context.Background()
	// More closing Reports than one read window spans.
	n := cellRecordsWindowSeqs + 40
	for i := 0; i < n/10+1; i++ {
		f.arrive(fmt.Sprintf("rss:q%02d", i), intakeCaptures(fmt.Sprintf("q%02d", i), 10*yaegikernel.MaxTaskCaptures)...)
	}
	queued := f.tasks(types.ManagementTaskQueued)
	if len(queued) < n {
		t.Fatalf("setup: %d queued, want at least %d", len(queued), n)
	}
	// Management has read its arrivals.
	head, err := f.s.InboxHead(ctx, f.owner, f.computer, f.management())
	if err != nil {
		t.Fatal(err)
	}
	advance := types.CommitInboxRecordsRequest{OwnerID: f.owner, ComputerID: f.computer, CommandID: "read-arrivals",
		Cursor: &types.InboxCursorAdvance{ReaderAgentID: f.management(), Inbox: f.management(), Seq: head}}
	advance.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(advance)
	if _, err := f.s.CommitInboxRecords(ctx, advance); err != nil {
		t.Fatal(err)
	}
	if res, err := f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0); err != nil || res.Closed != len(queued) {
		t.Fatalf("pass = %+v, %v", res, err)
	}
	if err := f.rt.appendCaptureArrival(ctx, f.owner, f.computer, "rss:after", intakeCaptures("after", 1)); err != nil {
		t.Fatal(err)
	}
	head, err = f.s.InboxHead(ctx, f.owner, f.computer, f.management())
	if err != nil {
		t.Fatal(err)
	}
	records, err := f.rt.loadCellRecords(ctx, f.owner, f.computer, f.management(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(records.view) != 1 || records.view[0].Captures == nil {
		t.Fatalf("management's next read holds %d records; want only the new arrival", len(records.view))
	}
	if records.through != head || records.remaining != 0 {
		t.Fatalf("read through %d of %d (remaining %d); want the whole backlog marked read", records.through, head, records.remaining)
	}
}

func TestSupersedeRequeuesRecentUndisposedCaptures(t *testing.T) {
	prev := eventFlushInterval
	eventFlushInterval = time.Hour
	t.Cleanup(func() { eventFlushInterval = prev })
	f := retiredProductionFixture(t, "owner-supersede-requeue")
	ctx := context.Background()
	f.rt.researchDeps = &researchtools.Dependencies{Captures: newRouterCaptureSink()}

	f.arrive("rss:fresh", intakeCaptures("fresh", 2)...)
	f.legacyDelegatedTask("rss:freshdg", "run-management-1", intakeCaptures("freshdg", 1)...)
	f.arrive("rss:parked", intakeCaptures("parked", 1)...)
	if err := f.rt.parkRecoveryCapture(ctx, f.owner, f.computer, "parked-000", "test"); err != nil {
		t.Fatal(err)
	}
	f.arriveAt(time.Now().UTC().Add(-48*time.Hour), "rss:old", intakeCaptures("old", 1)...)

	res, err := f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Closed != 4 || res.RequeuedCaptures != 3 || res.RequeueFailed != 0 {
		t.Fatalf("pass = %+v; want 4 closed, 3 requeued", res)
	}
	queuedIDs := func() map[string]int {
		f.rt.events.mu.Lock()
		defer f.rt.events.mu.Unlock()
		out := map[string]int{}
		if q := f.rt.events.queues[eventKey(f.owner, f.computer)]; q != nil {
			for _, in := range q.items {
				out[in.Item.CaptureID]++
			}
		}
		return out
	}
	got := queuedIDs()
	want := map[string]int{"fresh-000": 1, "fresh-001": 1, "freshdg-000": 1}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("queued captures = %v; want %v", got, want)
	}
	res, err = f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	if err != nil || res.RequeuedCaptures != 0 || fmt.Sprint(queuedIDs()) != fmt.Sprint(want) {
		t.Fatalf("second pass = %+v, %v, queue %v; want nothing requeued", res, err, queuedIDs())
	}
}

func TestSupersedeBatchReplayIsDeterministicAndIdempotent(t *testing.T) {
	f := retiredProductionFixture(t, "owner-supersede-replay-det")
	ctx := withKindCustodian(context.Background(), "choir.management_task")
	f.arrive("rss:det1", intakeCaptures("det1", 1)...)
	f.arrive("rss:det2", intakeCaptures("det2", 1)...)
	f.legacyDelegatedTask("rss:det3", "run-management-1", intakeCaptures("det3", 1)...)

	tasks, err := f.s.ListManagementTasks(ctx, f.owner, f.computer, types.ManagementTaskQueued)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 3 {
		t.Fatalf("queued = %d; want 3", len(tasks))
	}

	build := func() []types.CommitmentRecord {
		recs := make([]types.CommitmentRecord, len(tasks))
		for i, task := range tasks {
			recs[i] = f.rt.taskClosingReport(ctx, task, types.TaskClosureSuperseded, supersededClosureNote, "", "")
		}
		return recs
	}
	first := build()
	if err := f.rt.commitSupersede(ctx, tasks[0], first); err != nil {
		t.Fatalf("first batch commit: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	second := build()
	for i := range first {
		if first[i].Observation.ObservedAt == "" {
			t.Fatalf("closing report %d has empty ObservedAt", i)
		}
		if first[i].Observation.ObservedAt != second[i].Observation.ObservedAt {
			t.Fatalf("ObservedAt drifted on reconstruction: %q vs %q", first[i].Observation.ObservedAt, second[i].Observation.ObservedAt)
		}
	}
	if err := f.rt.commitSupersede(ctx, tasks[0], second); err != nil {
		t.Fatalf("reconstructed batch replay failed (expected idempotent success, not ErrLifecycleCommandConflict): %v", err)
	}
}

func TestSupersedeRequeueCountsUnreadableAndMalformedRecords(t *testing.T) {
	f := retiredProductionFixture(t, "owner-supersede-requeue-fail")
	ctx := context.Background()
	f.rt.researchDeps = &researchtools.Dependencies{Captures: newRouterCaptureSink()}

	req, err := captureArrivalRequest(f.owner, f.computer, "rss:badtime", intakeCaptures("badtime", 1))
	if err != nil {
		t.Fatal(err)
	}
	req.Records[0].Provenance.CommittedAt = "not-a-timestamp"
	req.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CommitInboxRecords(ctx, req); err != nil {
		t.Fatal(err)
	}
	badRecID := req.Records[0].RecordID

	out := &SupersedeSweepResult{}
	f.rt.requeueSupersededCaptures(ctx, []types.ManagementTask{
		{
			TaskID: "task-missing-rec", OwnerID: f.owner, ComputerID: f.computer,
			DelegatedRecordIDs: []string{"rec-does-not-exist"},
			LeasedCaptures:     []string{"cap-missing"},
		},
		{
			TaskID: "task-bad-time", OwnerID: f.owner, ComputerID: f.computer,
			DelegatedRecordIDs: []string{badRecID},
			LeasedCaptures:     []string{"badtime-000"},
		},
	}, map[string]bool{}, out)
	if out.RequeueFailed != 2 || out.RequeuedCaptures != 0 {
		t.Fatalf("requeue result = %+v; want RequeueFailed=2 RequeuedCaptures=0", out)
	}
}
