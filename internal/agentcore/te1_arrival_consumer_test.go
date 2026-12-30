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
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/te1"
	"github.com/yusefmosiah/go-choir/internal/types"
	"time"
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

// te1PendingCaptureRoute reports whether the Capture Router has a durable
// pending-route record for capture that its periodic background sweep will
// drain (capture_router_recovery.go). A record the cursor already passed is
// settled, so it counts only ahead of the cursor.
func te1PendingCaptureRoute(t *testing.T, rt *Runtime, owner, computer, capture string) bool {
	t.Helper()
	ctx := context.Background()
	inbox := captureRouterInbox(owner)
	cursor, err := rt.store.ReaderCursor(withKernelReader(ctx), owner, computer, learningSystemSender, inbox)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := rt.store.ListInboxRecords(withKernelReader(ctx), owner, computer, inbox, cursor, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if rec.CaptureRoute == nil {
			continue
		}
		for _, item := range rec.CaptureRoute.Items {
			if strings.TrimSpace(item.CaptureID) == capture {
				return true
			}
		}
	}
	return false
}

// te1TerminalCaptureRouterOutcome reports whether the Capture Router recorded
// a terminal outcome (open/feed/attach_quiet/park/search_1source) for the
// event generation holding capture.
func te1TerminalCaptureRouterOutcome(t *testing.T, rt *Runtime, owner, computer, capture string) bool {
	t.Helper()
	ctx := context.Background()
	m, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, capture)
	if err != nil {
		t.Fatal(err)
	}
	if !found || strings.TrimSpace(m.EventID) == "" {
		return false
	}
	recs, err := rt.LearningRecords(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	for i := range recs {
		rec := &recs[i]
		if rec.Stroke != types.LearningStrokeOutcome || rec.SubjectRef != "event:"+m.EventID {
			continue
		}
		if routerOutcomeTerminal(rec) {
			return true
		}
	}
	return false
}

// te1ConsumerViolations names each capture that no one will ever pick up. After a
// crash boot (rt set) a task may be closed instead, but only with the fate
// "interrupted_by_restart", a closing record, and its capture free to lease
// again. Under the Slice 3 Capture Router cutover a capture also has a live
// consumer when its routed arrival carries a durable pending-route record the
// background router sweep drains, or when the Capture Router already recorded
// a terminal outcome for its event generation.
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
		if te1PendingCaptureRoute(t, rt, owner, computer, capture) || te1TerminalCaptureRouterOutcome(t, rt, owner, computer, capture) {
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
	pending, err := s.ListInboxRecords(ctx, owner, computer, captureRouterInbox(owner), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range pending {
		lines = append(lines, "pending "+r.RecordID)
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
	if open != 0 {
		violations = append(violations, fmt.Sprintf("%d tasks after crash boot and redelivery, want 0 under the Capture Router cutover", open))
	}
	te1.Verdict(t, "arrival-consumer", violations)
}

// Crash-after-arrival-before-flush regression: a capture accepted by the
// product path commits a durable pending-route record with its arrival; if the
// Paper VM crashes before the live event-layer flush or routing writes a
// terminal disposition, the fresh runtime's asynchronous periodic background
// sweep drains it after Start returns (never synchronously in Start, never a
// crashed LLM turn) to a terminal open disposition and a story, with zero
// legacy management_task rows.
func TestTE1_ArrivalCrashAfterAcceptBeforeFlushReachesTerminalDisposition(t *testing.T) {
	const owner = "owner-te1-crash-route"
	t.Setenv("CHOIR_OWNER_ID", owner)
	rt, s := testRuntime(t)
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the harbor quake": {target: "First report of the harbor quake"},
	}}
	sink := newRouterCaptureSink()
	rt.SetCandidateJudge(judge)
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	computer := rt.cfg.ComputerID
	items := []types.CaptureArrival{
		{CaptureID: "cap-te1-crash-1", Title: "First report of the harbor quake", URL: "https://www.bbc.co.uk/news/crash-1"},
		{CaptureID: "cap-te1-crash-2", Title: "Second report of the harbor quake", URL: "https://www.dw.com/en/crash-2"},
	}
	if err := rt.appendCaptureArrival(ctx, owner, computer, "rss:te1-crash", items); err != nil {
		t.Fatal(err)
	}
	// Accepted, not flushed: the durable pending-route record is the live
	// consumer and no terminal disposition exists yet.
	if docs, err := s.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); err != nil || len(docs) != 0 {
		t.Fatalf("before crash stories = %+v, %v; want 0", docs, err)
	}
	for _, item := range items {
		if !te1PendingCaptureRoute(t, rt, owner, computer, item.CaptureID) {
			t.Fatalf("capture %s has no durable pending-route consumer after acceptance", item.CaptureID)
		}
		d, found, err := s.CaptureDispositionOf(ctx, owner, computer, item.CaptureID)
		if err != nil {
			t.Fatal(err)
		}
		if found && d.Kind != "" {
			t.Fatalf("capture %s was routed before the flush: %+v", item.CaptureID, d)
		}
	}

	// Crash: the process runtime stops; a fresh runtime boots on the same store
	// with no planned-restart marker and a short test sweep interval.
	rt.Stop()
	rt2 := testPeerRuntime(t, rt, s)
	rt2.SetCandidateJudge(judge)
	rt2.researchDeps = &researchtools.Dependencies{Captures: sink}
	rt2.captureRouterSweep.interval = 20 * time.Millisecond
	rt2.Start(ctx)

	deadline := time.Now().Add(10 * time.Second)
	for {
		sawOutcome := false
		for _, rec := range routerLearningRecords(t, rt2, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteResearch && routerOutcomeTerminal(&rec) {
				sawOutcome = true
				break
			}
		}
		if sawOutcome {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("crash-restarted background sweep did not route accepted captures to subbeat research (outcome=%v)", sawOutcome)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Complete subbeat Research investigation and verify terminal open disposition.
	if n := drainSubbeatResearchForTest(t, rt2, owner, computer); n != 1 {
		t.Fatalf("drainSubbeatResearchForTest = %d, want 1", n)
	}
	for _, item := range items {
		d, found, err := s.CaptureDispositionOf(ctx, owner, computer, item.CaptureID)
		if err != nil {
			t.Fatal(err)
		}
		if !found || d.Kind != types.DispositionOpen {
			t.Fatalf("capture %s disposition after research = found=%v %+v; want DispositionOpen", item.CaptureID, found, d)
		}
	}
	docs, err := s.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
	if err != nil || len(docs) != 1 {
		t.Fatalf("after crash recovery stories = %+v, %v; want 1", docs, err)
	}
	var tasks int
	for _, state := range []types.ManagementTaskState{types.ManagementTaskQueued, types.ManagementTaskRunning, types.ManagementTaskClosed} {
		rows, err := s.ListManagementTasks(ctx, owner, computer, state)
		if err != nil {
			t.Fatal(err)
		}
		tasks += len(rows)
	}
	if tasks != 0 {
		t.Fatalf("crash recovery minted %d legacy management tasks; want 0", tasks)
	}
	te1.Verdict(t, "arrival-crash-before-flush", te1ConsumerViolations(t, rt2, true, owner,
		[]string{types.CaptureArrivalRecordID("rss:te1-crash", []string{items[0].CaptureID, items[1].CaptureID})},
		[]string{items[0].CaptureID, items[1].CaptureID}))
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
			// The product commit also carries the durable pending-route
			// record; this fault injection strips every extra record to
			// reproduce the consumerless cutover shape (cb4a68cc4), so the
			// stripped request's digest is recomputed for its own records.
			plain.CommandDigest = ""
			routed, err := stampCaptureDeskRouted(plain)
			if err != nil {
				return err
			}
			if routed.CommandDigest == "" {
				digest, derr := store.ComputeCommitInboxRecordsDigest(routed)
				if derr != nil {
					return derr
				}
				routed.CommandDigest = digest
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
