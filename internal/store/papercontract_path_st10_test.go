//go:build papercontract

package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// PATH ST10: the capture task (SPINE.v2 8.1, 8.2, 13.5 D5, 13.6 F1, F5, F14,
// F15, F16, F20, 13.4 N1, 13.2 K25). The failure list, in trace order. Each
// test asserts TODAY's behaviour at the point the station changes it; when ST10
// is built the assertion fails and the builder rewrites it to the new rule.
// The agentcore steps (01 arrival address, 06 intake.labels, 04d source class,
// 04e task reducer) are in internal/agentcore/papercontract_path_st10_test.go.
//
//	01: capture arrival addressed to the capture desk — today: a system
//	    Captures record to capture:<owner> is admitted as a plain record that
//	    WAKES (no StartedTasks), while the host writes arrivals to management:
//	    (agentcore/capture_arrival.go:66,72) — station change: host writes
//	    capture:<owner>; arrival with StartedTasks keeps the no-wake
//	    (store/management_tasks.go:136-140).
//	02: mint the task row with parent capture:<owner> — today: refused,
//	    "parent inbox ... is not management:<owner>" at types/management_task.go:134-135
//	    (reached from planManagementTasks, store/management_tasks.go:~266) —
//	    station change: Validate accepts capture:<owner> as ParentInbox.
//	03: LeasedCaptures — today: the lease is written only by openTask, which
//	    requires cast sender == management and row.ParentInbox == management
//	    (store/management_tasks.go:375-377) — station change: both are
//	    capture:<owner>; the index lease and FirstLeased stay.
//	04: the task's records — today: (a) a collision precommit to
//	    ledger:capture:<owner> is refused by checkTaskScope's recipient rule
//	    (store/management_tasks.go:348-349); (b) a task record sent as
//	    capture:<owner> is refused by its sender rule (:345-346); (c) a graphed
//	    notice to source:<src> sent as management is admitted (positive
//	    control); (d) agentcore: the source: class refuses a capture: sender
//	    (agentcore/address_resolver.go:157-163); (e) agentcore: the task
//	    reducer refuses every intent but Cast/Feed/Decline/Done
//	    (agentcore/inbox_records.go:~598) — station change (F14, F15):
//	    sender capture:<owner>; recipients add ledger:capture:<owner> and
//	    source:<src>; the source: class accepts capture:; the reducer admits
//	    precommit and notice.
//	05: close — today: the closing Report goes to the task's ParentInbox
//	    (management:) and a Report to capture:<owner> is refused
//	    (store/management_tasks.go:~296); only interrupted_by_restart spends
//	    the crash budget (:529-532; F20) — station change: the report goes to
//	    capture:<owner>; the F20 rule stays.
//	06: mint by computerHasSourceSchedule — agentcore test.
//	07: never-leased backlog — today: a capture never leased has NO
//	    CaptureDisposition row (the row is made by openTask,
//	    store/management_tasks.go:~420), so it is not listable from the index;
//	    only the arrival record in the inbox names it — station change (F16):
//	    list the backlog from the capture store by arrival time.
//	08: the capture desk's wake — today: RecordWakesReader
//	    (store/management_tasks.go:78-83) wakes every agent record to
//	    capture:<owner>, a score included, and has no Surprise test —
//	    station change (N1): a resolve wakes only on Surprise; an agent record
//	    still wakes.

const (
	st10Capture = "capture:" + inboxTestOwner
	st10Ledger  = "ledger:capture:" + inboxTestOwner
	st10Source  = "source:rss:st10"
)

func st10Arrival(id, inbox string, captures ...string) types.CommitmentRecord {
	var items []types.CaptureArrival
	for _, c := range captures {
		items = append(items, types.CaptureArrival{CaptureID: c, Title: "title " + c, URL: "https://x.example/" + c})
	}
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		RecordID:    id,
		Provenance:  types.CommitmentProvenance{AgentID: types.CaptureArrivalSystemAgentID},
		EmitterKind: types.CommitmentEmitterSystem, Inbox: inbox, SenderInbox: types.CaptureArrivalSenderInbox("rss:st10"), Addressee: inbox,
		Captures: &types.CommitmentCaptures{SourceID: "rss:st10", Items: items},
	}
}

func st10Refused(t *testing.T, err error, want string) {
	t.Helper()
	if !errors.Is(err, ErrInboxRefused) {
		t.Fatalf("want ErrInboxRefused containing %q, got %v", want, err)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("refusal %q lacks %q", err.Error(), want)
	}
	t.Logf("REFUSAL: %v", err)
}

// runningTask mints an intake task under management, leases the captures and
// starts it (the real planManagementTasks openTask path and the claim/bind
// store calls).
func st10RunningTask(t *testing.T, s *Store, taskID string, captures ...string) types.ManagementTask {
	t.Helper()
	arrival := taskArrival(t, s, "rss:st10", captures...)
	cast, row := delegation(taskID, arrival, captures...)
	if err := delegate(t, s, cast, row); err != nil {
		t.Fatalf("delegate %s: %v", taskID, err)
	}
	return startedTask(t, s, taskID)
}

// 01. A capture arrival to capture:<owner>: admitted, and it wakes.
func TestPaperPathST10_01_ArrivalAddress(t *testing.T) {
	s := openTestStore(t)
	// Today's host spelling (agentcore/capture_arrival.go:66,72): management.
	toMgmt := mustCommitInbox(t, s, "st10-01-mgmt", nil, st10Arrival("arr-01-m", taskParent, "cap-01a"))
	// The design's spelling: capture:<owner>. Admitted today as a plain record
	// of an unregistered-for-capture inbox (the store has no capture: rule).
	toCapture := mustCommitInbox(t, s, "st10-01-capture", nil, st10Arrival("arr-01-c", st10Capture, "cap-01b"))
	if toCapture.Records[0].Inbox != st10Capture {
		t.Fatalf("receipt = %+v", toCapture.Records[0])
	}
	// FINDING: SPINE 8.1 says "the arrival is a system record and does not wake".
	// Today a captures arrival with items and no StartedTasks WAKES its inbox
	// (store/management_tasks.go:136-140); only an arrival that started a task
	// does not. The host's mint always sets StartedTasks, so the host path is
	// no-wake, but a bare arrival to capture:<owner> wakes the capture desk.
	if toCapture.Records[0].WakeID == "" || toMgmt.Records[0].WakeID == "" {
		t.Fatalf("a bare arrival no longer wakes: capture=%q management=%q", toCapture.Records[0].WakeID, toMgmt.Records[0].WakeID)
	}
	// The arrival that started a task is the no-wake one (kept by ST10).
	started := st10Arrival("arr-01-s", st10Capture, "cap-01c")
	started.Captures.StartedTasks = []string{"ct-x"}
	if got := mustCommitInbox(t, s, "st10-01-started", nil, started); got.Records[0].WakeID != "" {
		t.Fatalf("an arrival with StartedTasks woke: %+v", got.Records[0])
	}
}

// 02. The task row with parent capture:<owner> is refused by Validate, reached
// through the real planManagementTasks.
func TestPaperPathST10_02_MintTaskWithCaptureParent(t *testing.T) {
	s := openTestStore(t)
	arrival := st10Arrival("arr-02", st10Capture, "cap-02")
	mustCommitInbox(t, s, "st10-02-arrival", nil, arrival)
	inbox := types.ManagementTaskInbox("ct-02")
	cast := inboxCast("cell-capture:open:ct-02", st10Capture, inbox, types.CommitmentCast{Captures: []string{"cap-02"}})
	cast.RelatedIDs = []string{arrival.RecordID}
	now := time.Now().UTC()
	row := types.ManagementTask{
		TaskID: "ct-02", OwnerID: inboxTestOwner, ComputerID: inboxTestComputer, Kind: types.ManagementTaskIntake,
		Objective: "dispose", ParentInbox: st10Capture, TaskInbox: inbox,
		ConversationID: types.InboxConversationID(st10Capture, inbox), OpeningRecordID: cast.RecordID,
		DelegatedRecordIDs: []string{arrival.RecordID}, LeasedCaptures: []string{"cap-02"}, DeadlineSeconds: 600,
		State: types.ManagementTaskQueued, CreatedAt: now, UpdatedAt: now,
	}
	err := delegate(t, s, cast, row)
	// types/management_task.go:134-135, reached from planManagementTasks.
	st10Refused(t, err, "parent inbox \""+st10Capture+"\" is not management:"+inboxTestOwner)
	if _, gerr := s.GetManagementTask(context.Background(), inboxTestOwner, inboxTestComputer, "ct-02"); !errors.Is(gerr, ErrNotFound) {
		t.Fatalf("a refused mint left a row: %v", gerr)
	}
	// Positive control: the same row under management mints.
	cast2, row2 := delegation("ct-02m", arrival, "cap-02")
	if err := delegate(t, s, cast2, row2); err != nil {
		t.Fatalf("control mint: %v", err)
	}
}

// 03. LeasedCaptures: the lease is written by openTask under management only;
// a capture-sender opening Cast against a management-parented row is refused
// at the second gate too.
func TestPaperPathST10_03_LeasedCaptures(t *testing.T) {
	s := openTestStore(t)
	arrival := taskArrival(t, s, "rss:st10", "cap-03a", "cap-03b")
	cast, row := delegation("ct-03", arrival, "cap-03a", "cap-03b")
	// Sender capture:<owner> with a management-parented row: openTask's own
	// sender rule (store/management_tasks.go:376-377).
	bad := cast
	bad.SenderInbox, bad.Provenance.AgentID = st10Capture, st10Capture
	st10Refused(t, delegate(t, s, bad, row), "a task opens with a Cast from "+taskParent)
	for _, c := range []string{"cap-03a", "cap-03b"} {
		if _, found, _ := s.CaptureDispositionOf(context.Background(), inboxTestOwner, inboxTestComputer, c); found {
			t.Fatalf("a refused open leased %s", c)
		}
	}
	if err := delegate(t, s, cast, row); err != nil {
		t.Fatalf("control open: %v", err)
	}
	for _, c := range []string{"cap-03a", "cap-03b"} {
		ix, found, err := s.CaptureDispositionOf(context.Background(), inboxTestOwner, inboxTestComputer, c)
		if err != nil || !found || ix.LeaseTask != "ct-03" || ix.FirstLeased == nil {
			t.Fatalf("lease of %s = %+v found=%v err=%v", c, ix, found, err)
		}
	}
	// A second task cannot take a leased capture: the lease machinery ST10
	// keeps unchanged.
	cast2, row2 := delegation("ct-03b", arrival, "cap-03a")
	st10Refused(t, delegate(t, s, cast2, row2), "is leased to task ct-03")
}

// 04. The task's records, through checkTaskScope.
func TestPaperPathST10_04_TaskRecords(t *testing.T) {
	s := openTestStore(t)
	row := st10RunningTask(t, s, "ct-04", "cap-04")
	scope := func(rec types.CommitmentRecord) types.CommitmentRecord {
		rec.Provenance.AgentID = row.TaskInbox
		rec.Provenance.ActingTask, rec.Provenance.ActingRunID = row.TaskID, row.RunID
		return rec
	}
	collision := func(id, from string) types.CommitmentRecord {
		rec := inboxRecord(id, from, st10Ledger)
		rec.Kind = types.CommitmentKindPrecommit
		rec.Precommit = &types.CommitmentPrecommit{Question: "collision:cap-04",
			Distribution: map[string]float64{"adds": 0.5, "repeats": 0.5}, Resolver: "consumer"}
		return scope(rec)
	}
	graphed := func(id, from string) types.CommitmentRecord {
		rec := inboxNote(id, from, st10Source)
		rec.Directive.Body = `{"kind":"graphed","captures":["cap-04"]}`
		return scope(rec)
	}
	// (a) the collision as management: refused by the recipient rule
	// (store/management_tasks.go:348-349), because ledger: is neither a story nor a source.
	_, err := commitInbox(t, s, "st10-04a", nil, collision("coll-04a", taskParent))
	st10Refused(t, err, "sends only to a story or a source, not "+st10Ledger)
	// (b) the collision as capture:<owner>: refused first by the sender rule
	// (store/management_tasks.go:345-346).
	_, err = commitInbox(t, s, "st10-04b", nil, collision("coll-04b", st10Capture))
	st10Refused(t, err, "task ct-04 sends as "+taskParent)
	_, err = commitInbox(t, s, "st10-04b2", nil, graphed("gr-04b", st10Capture))
	st10Refused(t, err, "task ct-04 sends as "+taskParent)
	// (c) positive control: a graphed-shaped notice to source:<src> as management
	// is admitted today (the recipient rule lets a source through). F15 adds
	// ledger:capture:<owner> beside it and flips the sender to capture:<owner>.
	if _, err := commitInbox(t, s, "st10-04c", nil, graphed("gr-04c", taskParent)); err != nil {
		t.Fatalf("a task notice to a source as management is refused today: %v", err)
	}
	// FINDING (F15): the records of the task never reach the task reducer in
	// the store: the store refuses them here, by checkTaskScope, before any
	// disposition work. Both the store rule and agentcore's reducer rule
	// (04e) must change, and the store one is the first gate.
}

// 05. Close: the report's address, and the crash budget (F20).
func TestPaperPathST10_05_Close(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// A closure by the deadline spends no crash budget.
	a := st10RunningTask(t, s, "ct-05a", "cap-05a")
	closed := mustCommitInbox(t, s, "task-closure:05a", nil, taskClosing(a, types.TaskClosureDeadline, "late"))
	if closed.Records[0].Inbox != taskParent {
		t.Fatalf("closing report inbox = %q; today it is the task's ParentInbox %s", closed.Records[0].Inbox, taskParent)
	}
	ix, _, _ := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-05a")
	if ix.CrashCount != 0 || ix.Fate != "" {
		t.Fatalf("a deadline closure spent the crash budget: %+v", ix)
	}
	// run_failed (another host closure) does not spend it either.
	b := st10RunningTask(t, s, "ct-05b", "cap-05b")
	mustCommitInbox(t, s, "task-closure:05b", nil, taskClosing(b, "run_failed", "boom"))
	ix, _, _ = s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-05b")
	if ix.CrashCount != 0 {
		t.Fatalf("run_failed spent the crash budget: %+v", ix)
	}
	// interrupted_by_restart spends it; two of them close the capture.
	c := st10RunningTask(t, s, "ct-05c", "cap-05c")
	mustCommitInbox(t, s, "task-closure:05c", nil, taskClosing(c, types.ClosureReasonInterruptedByRestart, ""))
	ix, _, _ = s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-05c")
	if ix.CrashCount != 1 || ix.Fate != "" {
		t.Fatalf("one restart closure = %+v; want CrashCount 1, no fate", ix)
	}
	arrival := taskArrival(t, s, "rss:st10", "cap-05c2")
	_ = arrival
	cast, row := delegation("ct-05d", types.CommitmentRecord{RecordID: types.CaptureArrivalRecordID("rss:st10", []string{"cap-05c"})}, "cap-05c")
	if err := delegate(t, s, cast, row); err != nil {
		t.Fatalf("re-lease after one crash: %v", err)
	}
	d := startedTask(t, s, "ct-05d")
	mustCommitInbox(t, s, "task-closure:05d", nil, taskClosing(d, types.ClosureReasonInterruptedByRestart, ""))
	ix, _, _ = s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-05c")
	if ix.CrashCount != 2 || ix.Fate != types.CaptureFateClosedAfterCrashes {
		t.Fatalf("two restart closures = %+v; want closed_after_two_crashes", ix)
	}
	// The closing report to capture:<owner> is refused: the task's inbox may send
	// only its final Report to management (store/management_tasks.go:~296).
	e := st10RunningTask(t, s, "ct-05e", "cap-05e")
	toCapture := taskClosing(e, types.TaskClosureDone, "")
	toCapture.Inbox, toCapture.Addressee = st10Capture, st10Capture
	_, err := commitInbox(t, s, "task-closure:05e", nil, toCapture)
	st10Refused(t, err, "a task inbox sends only the host's final Report to "+taskParent)
}

// 07. The never-leased backlog is invisible to the disposition index.
func TestPaperPathST10_07_NeverLeasedBacklogNotInTheIndex(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	arrival := taskArrival(t, s, "rss:st10", "cap-07a", "cap-07b", "cap-07c")
	cast, row := delegation("ct-07", arrival, "cap-07a")
	if err := delegate(t, s, cast, row); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-07a"); !found {
		t.Fatal("the leased capture has no index row")
	}
	for _, c := range []string{"cap-07b", "cap-07c"} {
		if _, found, err := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, c); err != nil || found {
			t.Fatalf("never-leased %s has an index row today (found=%v err=%v); F16's premise changed", c, found, err)
		}
	}
	// The index row exists only from the first lease, so "oldest FirstLeased,
	// else arrival seq" (SPINE 8.1) cannot be answered from the index for the
	// never-leased: only the arrival record names them.
	recs, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, taskParent, 0, 0)
	if err != nil || len(recs) != 1 || recs[0].Captures == nil || len(recs[0].Captures.Items) != 3 {
		t.Fatalf("arrival = %+v, %v", recs, err)
	}
	// No Store method lists captures of a computer for leasing; the one call that
	// reads a capture's state is the single-id CaptureDispositionOf above.
}

// 08. The capture desk's wake: any agent record wakes it, a score included.
func TestPaperPathST10_08_CaptureDeskWake(t *testing.T) {
	s := openTestStore(t)
	// An agent record (a lesson-like notice from the desk's task) wakes.
	note := inboxNote("n-08", "texture:doc-x", st10Capture)
	if got := mustCommitInbox(t, s, "st10-08-note", nil, note); got.Records[0].WakeID == "" {
		t.Fatalf("an agent notice to capture:<owner> did not wake: %+v", got.Records[0])
	}
	// A score. Today there is no Surprise field (ST2 adds it), so the planner
	// cannot test it, and RecordWakesReader (management_tasks.go:78-83) wakes
	// every non-source, non-system record: a non-surprising score wakes.
	score := inboxRecord("sc-08", "texture:doc-x", st10Capture)
	score = types.C1CarryScore(score, types.C1ScoreBody{ForecastID: "coll-08", Outcome: "a", P: 0.9, Basis: "later:x", Surprise: false})
	if got := mustCommitInbox(t, s, "st10-08-score", nil, score); got.Records[0].WakeID == "" {
		t.Fatalf("a Surprise:false score did not wake today: %+v", got.Records[0])
	}
	// The predicate itself, for the system arrival without a started task.
	if !RecordWakesReader(st10Arrival("arr-08", st10Capture, "cap-08")) {
		t.Fatal("a bare system arrival no longer wakes")
	}
}
