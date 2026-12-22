package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/te1"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Invariant 3: every accepted capture reaches a live consumer (a disposition,
// a task holding it with a woken inbox, or a record that wakes management);
// duplicate delivery and command replay add nothing; a crash boot closes open
// runs, creates no work, and leaves the same witness.
//
// Failure list: an arrival is committed with no consumer (cb4a68cc4: stamped
// routed_to capture_desk, no task, no wake; the paper stopped publishing);
// duplicate delivery mints a second task or wake; a replay is not a replay; a
// crash boot drops the consumer or creates work; the check passes because it
// looked at nothing.

var te1Arrivals = []struct {
	source string
	items  []types.CaptureArrival
}{
	{"rss:te1-a", []types.CaptureArrival{{CaptureID: "cap-te1-1", Title: "Harbor reopens", URL: "https://a.example/1"}}},
	{"rss:te1-b", []types.CaptureArrival{
		{CaptureID: "cap-te1-2", Title: "Port strike", URL: "https://b.example/2", Language: "en", Script: "Latn"},
		{CaptureID: "cap-te1-3", Title: "", URL: "https://b.example/3"},
	}},
	{"rss:te1-c", []types.CaptureArrival{{CaptureID: "cap-te1-4", Title: "Grid fault", URL: "https://c.example/4"}}},
}

// te1ConsumerViolations names each capture that no one will ever pick up. After a
// crash boot (rt set) a task may be closed instead, but only with the fate
// "interrupted_by_restart", a closing record, and its capture free to lease
// again.
func te1ConsumerViolations(t *testing.T, rt *Runtime, afterCrash bool, owner string, recordIDs []string, captures []string) []string {
	t.Helper()
	ctx := context.Background()
	s, computer := rt.store, rt.cfg.ComputerID
	wakes, err := s.ListUnprojectedActorWakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	woken := func(agent, needle string) bool {
		for _, w := range wakes {
			if w.TargetAgentID == agent && strings.Contains(w.Content, needle) {
				return true
			}
		}
		return false
	}
	recordsByCapture := map[string]*types.CommitmentRecord{}
	for _, id := range recordIDs {
		rec, err := s.GetCommitmentRecord(ctx, owner, computer, id)
		if err != nil || rec == nil || rec.Captures == nil {
			t.Fatalf("arrival record %s: %+v, %v", id, rec, err)
		}
		for _, it := range rec.Captures.Items {
			recordsByCapture[it.CaptureID] = rec
		}
	}
	var bad []string
	for _, capture := range captures {
		d, found, err := s.CaptureDispositionOf(ctx, owner, computer, capture)
		if err != nil {
			t.Fatal(err)
		}
		if found && d.Kind != "" {
			continue
		}
		if found && d.LeaseTask != "" {
			task, err := s.GetManagementTask(ctx, owner, computer, d.LeaseTask)
			switch {
			case err != nil:
				bad = append(bad, fmt.Sprintf("%s: its task %s: %v", capture, d.LeaseTask, err))
			case !afterCrash && task.State == types.ManagementTaskQueued && woken(task.TaskInbox, task.TaskInbox):
			case afterCrash && task.State == types.ManagementTaskClosed && task.ClosureReason == types.ClosureReasonInterruptedByRestart && task.ClosingRecordID != "":
				free, err := rt.captureDelegable(ctx, owner, computer, capture)
				if err != nil || !free {
					bad = append(bad, fmt.Sprintf("%s: not delegable after its task was closed by the restart (%v)", capture, err))
				}
			default:
				bad = append(bad, fmt.Sprintf("%s: task %s is %s %q: no one will work it", capture, task.TaskID, task.State, task.ClosureReason))
			}
			continue
		}
		rec := recordsByCapture[capture]
		if rec != nil && store.RecordWakesReader(*rec) && woken(rec.Inbox, rec.RecordID) {
			continue
		}
		bad = append(bad, capture+": accepted with no disposition, no task and no wake for management")
	}
	return bad
}

// te1ArrivalWitness is the canonical state a duplicate or replay must not change.
func te1ArrivalWitness(t *testing.T, s *store.Store, owner, computer string, captures []string) string {
	t.Helper()
	ctx := context.Background()
	var tasks []types.ManagementTask
	for _, state := range []types.ManagementTaskState{types.ManagementTaskQueued, types.ManagementTaskRunning, types.ManagementTaskClosed} {
		got, err := s.ListManagementTasks(ctx, owner, computer, state)
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, got...)
	}
	var lines []string
	for _, task := range tasks {
		lines = append(lines, fmt.Sprintf("task %s %s %v", task.TaskID, task.State, task.LeasedCaptures))
	}
	records, err := s.ListInboxRecords(ctx, owner, computer, persistentManagementAgentID(owner), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		lines = append(lines, "record "+r.RecordID)
	}
	for _, c := range captures {
		d, found, err := s.CaptureDispositionOf(ctx, owner, computer, c)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(d)
		lines = append(lines, fmt.Sprintf("capture %s %v %s", c, found, raw))
	}
	wakes, err := s.ListUnprojectedActorWakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range wakes {
		lines = append(lines, "wake "+w.TargetAgentID+" "+w.Content)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

type te1ArrivalRun struct {
	rt        *Runtime
	s         *store.Store
	owner     string
	records   []string
	captures  []string
	committed []types.CommitInboxRecordsRequest
}

// deliverTE1Arrivals commits the arrival table through the product path, with the writer
// gates enforcing, and remembers each command.
func deliverTE1Arrivals(t *testing.T, owner string, commit func(*Runtime, *store.Store) func(context.Context, types.CommitInboxRecordsRequest) error) *te1ArrivalRun {
	t.Helper()
	rt, s := testRuntime(t)
	ctx := context.Background()
	run := &te1ArrivalRun{rt: rt, s: s, owner: owner}
	if err := s.PutComputerSetting(ctx, store.ComputerSetting{OwnerID: owner, ComputerID: rt.cfg.ComputerID, Key: store.SettingIntakeLabels, Value: true}); err != nil {
		t.Fatal(err)
	}
	inner := commit(rt, s)
	rt.commitCaptureArrival = func(ctx context.Context, req types.CommitInboxRecordsRequest) error {
		run.committed = append(run.committed, req)
		return inner(ctx, req)
	}
	restoreGate := objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)
	defer restoreGate()
	for _, a := range te1Arrivals {
		if err := rt.appendCaptureArrival(ctx, owner, rt.cfg.ComputerID, a.source, a.items); err != nil {
			t.Fatalf("arrival %s: %v", a.source, err)
		}
		ids := make([]string, len(a.items))
		for i, it := range a.items {
			ids[i] = it.CaptureID
		}
		run.captures = append(run.captures, ids...)
		run.records = append(run.records, types.CaptureArrivalRecordID(a.source, ids))
	}
	return run
}

func te1ProductCommit(_ *Runtime, s *store.Store) func(context.Context, types.CommitInboxRecordsRequest) error {
	return func(ctx context.Context, req types.CommitInboxRecordsRequest) error {
		_, err := s.CommitInboxRecords(ctx, req)
		return err
	}
}

func TestTE1_ArrivalReachesAConsumerThroughDuplicateCrashAndReplay(t *testing.T) {
	const owner = "owner-te1-arrival"
	t.Setenv("CHOIR_OWNER_ID", owner)
	run := deliverTE1Arrivals(t, owner, te1ProductCommit)
	ctx := context.Background()
	rt, s, computer := run.rt, run.s, run.rt.cfg.ComputerID

	violations := te1ConsumerViolations(t, rt, false, owner, run.records, run.captures)
	before := te1ArrivalWitness(t, s, owner, computer, run.captures)

	// Duplicate delivery of every arrival.
	for _, a := range te1Arrivals {
		if err := rt.appendCaptureArrival(ctx, owner, computer, a.source, a.items); err != nil && !errors.Is(err, store.ErrLifecycleCommandConflict) {
			t.Fatalf("duplicate %s: %v", a.source, err)
		}
	}
	if got := te1ArrivalWitness(t, s, owner, computer, run.captures); got != before {
		violations = append(violations, "duplicate delivery changed the store:\n"+got+"\nfrom:\n"+before)
	}
	// Replay of each identical command returns its receipt and writes nothing.
	for _, req := range run.committed[:len(te1Arrivals)] {
		receipt, err := s.CommitInboxRecords(withKindCustodian(ctx, "choir.management_task"), req)
		if err != nil || !receipt.Replay {
			violations = append(violations, fmt.Sprintf("replay of %s = %+v, %v", req.CommandID, receipt, err))
		}
	}
	if got := te1ArrivalWitness(t, s, owner, computer, run.captures); got != before {
		violations = append(violations, "replay changed the store:\n"+got)
	}

	// A crash boot (no restart marker) closes the open runs and resumes nothing.
	preBoot := seedPreBootRuns(t, rt, owner)
	rt.Start(ctx)
	for _, want := range preBoot {
		got, err := s.GetRun(ctx, want.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != types.RunCancelled || got.Error != runFateInterruptedByRestart {
			violations = append(violations, fmt.Sprintf("crash boot left run %s %s %q", got.RunID, got.State, got.Error))
		}
	}
	violations = append(violations, te1ConsumerViolations(t, rt, true, owner, run.records, run.captures)...)
	for _, a := range te1Arrivals {
		if err := rt.appendCaptureArrival(ctx, owner, computer, a.source, a.items); err != nil && !errors.Is(err, store.ErrLifecycleCommandConflict) {
			t.Fatalf("redelivery after boot %s: %v", a.source, err)
		}
	}
	var open int
	for _, state := range []types.ManagementTaskState{types.ManagementTaskQueued, types.ManagementTaskRunning, types.ManagementTaskClosed} {
		rows, err := s.ListManagementTasks(ctx, owner, computer, state)
		if err != nil {
			t.Fatal(err)
		}
		open += len(rows)
	}
	if open != len(te1Arrivals) {
		violations = append(violations, fmt.Sprintf("%d tasks after crash boot and redelivery, want %d", open, len(te1Arrivals)))
	}
	te1.Verdict(t, "arrival-consumer", violations)
}

// Fault injection: the cb4a68cc4 shape. The arrival is stamped routed to the
// Capture Desk and no task is minted; the invariant must name every capture.
func TestTE1_ArrivalGateRefusesTheConsumerlessCutover(t *testing.T) {
	const owner = "owner-te1-cutover"
	run := deliverTE1Arrivals(t, owner, func(_ *Runtime, s *store.Store) func(context.Context, types.CommitInboxRecordsRequest) error {
		return func(ctx context.Context, req types.CommitInboxRecordsRequest) error {
			plain := req
			arrival := plain.Records[0]
			captures := *arrival.Captures
			captures.StartedTasks = nil
			arrival.Captures = &captures
			plain.Records, plain.Tasks = []types.CommitmentRecord{arrival}, nil
			routed, err := stampCaptureDeskRouted(plain)
			if err != nil {
				return err
			}
			_, err = s.CommitInboxRecords(ctx, routed)
			return err
		}
	})
	bad := te1ConsumerViolations(t, run.rt, false, owner, run.records, run.captures)
	if len(bad) != len(run.captures) {
		t.Fatalf("the consumerless cutover was flagged on %d of %d captures: %v", len(bad), len(run.captures), bad)
	}
}
