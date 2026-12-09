//go:build papercontract

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Paper contract C6 (MatchCapture). Each test pushes a proposed record of
// SPINE 1, 8 or 10 through the store as it stands and asserts what happens
// today. A test that passes by asserting today's refusal documents a seam.
// Nothing here changes the store.

const c6Owner = inboxTestOwner

// C6-1: a collision (SPINE 8.2b) is a precommit to ledger:capture:<owner>.
func TestPaperContractC6CollisionRecord(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	body := types.C6CollisionBody{ForecastKind: "collision", CaptureID: "cap-1", SourceID: "rss:a",
		Nodes: []string{"topic:cyber.ransomware", "entity:acme"}, Binds: []types.C6Bind{{ForecastID: "fc-1", Mass: 0.6}}}
	dist := map[string]float64{"adds": 0.5, "repeats": 0.3, "conflicts": 0.2}
	rec := types.C6CollisionRecord("c6-col-1", c6Owner, body, dist)

	// REFUSE: the task's own record names its task (Provenance.ActingTask, SPINE
	// 2), and checkTaskScope then demands sender management:<owner>.
	_, err := commitInbox(t, s, "c6-col-0", nil, rec)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "sends as management:") {
		t.Fatalf("collision with acting_task: got %v", err)
	}
	t.Logf("collision with acting_task refusal: %v", err)
	rec.Provenance.ActingTask = ""

	// ADMIT without the task scope: the store checks no precommit body.
	receipt := mustCommitInbox(t, s, "c6-col-1", nil, rec)
	// DIFFERS from SPINE 3.1: an agent record to ledger:capture:<owner> wakes
	// today, because RecordWakesReader has no ledger: rule.
	if receipt.Records[0].WakeID == "" {
		t.Fatalf("a collision to ledger: does not wake today; SPINE 3.1 expects none, got no wake (the seam moved?)")
	}
	got, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, "ledger:capture:"+c6Owner, 0, 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("ledger records = %+v, %v", got, err)
	}
	// The proposed fields (forecast kind, capture id, nodes, binds) exist in no
	// field of CommitmentPrecommit; they ride as JSON in Question.
	var back types.C6CollisionBody
	if err := json.Unmarshal([]byte(got[0].Precommit.Question), &back); err != nil || !reflect.DeepEqual(back, body) {
		t.Fatalf("collision body did not survive in Question: %+v, %v", back, err)
	}
	if !reflect.DeepEqual(got[0].Precommit.Distribution, dist) {
		t.Fatalf("distribution = %v", got[0].Precommit.Distribution)
	}
	// ST2 flip: top-level forecast_kind and capture_id are typed fields now and
	// survive a round trip.
	var pc types.CommitmentPrecommit
	if err := json.Unmarshal([]byte(`{"question":"q","distribution":{"a":1},"resolver":"consumer","forecast_kind":"collision","capture_id":"cap-1"}`), &pc); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(pc); !strings.Contains(string(raw), `"forecast_kind":"collision"`) || !strings.Contains(string(raw), `"capture_id":"cap-1"`) {
		t.Fatalf("typed fields lost in a round trip: %s", raw)
	}

	// ADMIT today, though the design wants a refusal (SPINE 8.2 admission and
	// the T1 close, item 1):
	//  - a distribution that does not sum to 1, or has other keys;
	//  - a sender that is not capture:<owner> writing to its ledger;
	//  - a collision whose capture has no graphed record in the command.
	for id, d := range map[string]map[string]float64{"c6-col-sum": {"adds": 0.2}, "c6-col-keys": {"x": 7, "y": -3}} {
		r := types.C6CollisionRecord(id, c6Owner, body, d)
		r.Provenance.ActingTask = ""
		mustCommitInbox(t, s, id, nil, r)
	}
	foreign := types.C6CollisionRecord("c6-col-foreign", c6Owner, body, dist)
	foreign.SenderInbox, foreign.Provenance.AgentID, foreign.Provenance.ActingTask = "texture:other", "texture:other", ""
	mustCommitInbox(t, s, "c6-col-foreign", nil, foreign)
}

// C6-2: the graphed directive (SPINE 8.2a).
func TestPaperContractC6GraphedRecord(t *testing.T) {
	s := openTestStore(t)
	g := types.C6Graphed{Captures: []string{"cap-1"}, Change: types.C6CaptureChange{EntityKeys: []string{"entity:acme"}}}

	// REFUSE: the subtype graphed is not valid today.
	rec := types.C6GraphedRecord("c6-g-0", c6Owner, "rss:a", "", g)
	rec.Directive.Subtype = "graphed"
	_, err := commitInbox(t, s, "c6-g-0", nil, rec)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "requires a valid subtype") {
		t.Fatalf("graphed subtype: want 'requires a valid subtype', got %v", err)
	}
	t.Logf("graphed subtype refusal: %v", err)

	// REFUSE: a Disposition of Kind graphed on any subtype.
	disp := types.C6GraphedRecord("c6-g-1", c6Owner, "rss:a", "", g)
	disp.Directive.Subtype = types.CommitmentDirectiveFeed
	disp.Disposition = &types.CommitmentDisposition{Kind: "graphed", Captures: []string{"cap-1"}}
	_, err = commitInbox(t, s, "c6-g-1", nil, disp)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "must be management's Feed or Decline") {
		t.Fatalf("graphed disposition: got %v", err)
	}
	t.Logf("graphed disposition refusal: %v", err)

	// REFUSE: a record from a task scope sent as capture:<owner>.
	scoped := types.C6GraphedRecord("c6-g-2", c6Owner, "rss:a", "ct-1", g)
	_, err = commitInbox(t, s, "c6-g-2", nil, scoped)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "sends as management:") {
		t.Fatalf("task scope as capture:<owner>: got %v", err)
	}
	t.Logf("task scope refusal: %v", err)

	// ADMIT, no wake: the carried form (a notice, body JSON) to source:<src>.
	receipt := mustCommitInbox(t, s, "c6-g-3", nil, types.C6GraphedRecord("c6-g-3", c6Owner, "rss:a", "", g))
	if receipt.Records[0].WakeID != "" {
		t.Fatalf("a record to source: woke: %+v", receipt.Records[0])
	}
}

// closure fixture: a running task with its one capture disposed.
func c6RunningTask(t *testing.T, s *Store, taskID, capture string) types.ManagementTask {
	t.Helper()
	arrival := taskArrival(t, s, "rss:"+taskID, capture)
	cast, row := delegation(taskID, arrival, capture)
	if err := delegate(t, s, cast, row); err != nil {
		t.Fatalf("delegate: %v", err)
	}
	bound := startedTask(t, s, taskID)
	mustCommitInbox(t, s, taskID+"-feed", nil, taskFeed(taskID+"-feed", taskID, "run-"+taskID, "doc-"+taskID, capture))
	return bound
}

// C6-3: the task close and the match in ONE command (SPINE 8.3).
func TestPaperContractC6ClosureWithDeliveries(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	row := c6RunningTask(t, s, "c6-a", "cap-a")
	stored, _ := s.GetManagementTask(ctx, inboxTestOwner, inboxTestComputer, "c6-a")
	closing := taskClosing(stored, types.TaskClosureDone, "")
	d1 := types.C6DeliveryRecord("c6-a", "beat:world", types.C6Delivery{Reason: "match", Wake: true,
		Items: []types.C6DeliveryItem{{CollisionID: "c6-col-1", CaptureID: "cap-a", ConflictMass: 0.6}}})
	d2 := types.C6DeliveryRecord("c6-a", "offbeat:front:"+c6Owner, types.C6Delivery{Reason: "match", Wake: true})

	// ADMIT: the closing Report and the host's delivery records share one
	// command id, task-closure:<closing id>, and one transaction.
	req := types.CommitInboxRecordsRequest{CommandID: "task-closure:" + closing.RecordID, Records: []types.CommitmentRecord{closing, d1, d2}}
	receipt, err := commitTaskRequest(t, s, req)
	if err != nil {
		t.Fatalf("closure with deliveries: %v", err)
	}
	if row.TaskID != "c6-a" || len(receipt.Records) != 3 {
		t.Fatalf("receipt = %+v", receipt)
	}
	closed, err := s.GetManagementTask(ctx, inboxTestOwner, inboxTestComputer, "c6-a")
	if err != nil || closed.State != types.ManagementTaskClosed {
		t.Fatalf("task row after the closure = %+v, %v; want closed", closed, err)
	}
	for _, desk := range []string{"beat:world", "offbeat:front:" + c6Owner} {
		recs, _ := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, desk, 0, 0)
		if len(recs) != 1 || recs[0].RecordID != "delivery:c6-a:"+desk {
			t.Fatalf("%s inbox = %+v", desk, recs)
		}
	}
	// CANNOT-EXPRESS Wake=true: the delivery is a system notice and no rule in
	// RecordWakesReader lists it, so Wake in the body changes nothing.
	for _, r := range receipt.Records[1:] {
		if r.WakeID != "" {
			t.Fatalf("a system delivery notice woke: %+v", r)
		}
	}
	if RecordWakesReader(d1) {
		t.Fatalf("RecordWakesReader(delivery with Wake true) = true; the design needs a rule keyed on the body")
	}

	// The planner computes nothing: the caller supplied both deliveries. The
	// store would equally take a delivery to a desk the match never chose.
	// Positive: a closure whose delivery names a desk the match never chose
	// (nothing in this tree lists beat:unchosen) is admitted.
	c6RunningTask(t, s, "c6-c", "cap-c")
	stored3, _ := s.GetManagementTask(ctx, inboxTestOwner, inboxTestComputer, "c6-c")
	closingC := taskClosing(stored3, types.TaskClosureDone, "")
	stray := types.C6DeliveryRecord("c6-c", "beat:unchosen", types.C6Delivery{Reason: "match"})
	if _, err := commitTaskRequest(t, s, types.CommitInboxRecordsRequest{CommandID: "task-closure:" + closingC.RecordID, Records: []types.CommitmentRecord{closingC, stray}}); err != nil {
		t.Fatalf("a delivery to a desk the match did not choose: %v", err)
	}
	if recs, _ := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, "beat:unchosen", 0, 0); len(recs) != 1 {
		t.Fatalf("beat:unchosen inbox = %+v", recs)
	}
	// Atomic: a bad delivery refuses the closure with it, and the row stays running.
	row2 := c6RunningTask(t, s, "c6-b", "cap-b")
	stored2, _ := s.GetManagementTask(ctx, inboxTestOwner, inboxTestComputer, "c6-b")
	closingB := taskClosing(stored2, types.TaskClosureDone, "")
	bad := types.C6DeliveryRecord("c6-b", "beat:world", types.C6Delivery{Reason: "match"})
	bad.Directive.Body = ""
	_, err = commitTaskRequest(t, s, types.CommitInboxRecordsRequest{CommandID: "task-closure:" + closingB.RecordID, Records: []types.CommitmentRecord{closingB, bad}})
	if !errors.Is(err, ErrInboxRefused) {
		t.Fatalf("closure with a bad delivery: want ErrInboxRefused, got %v", err)
	}
	t.Logf("bad delivery refusal: %v", err)
	after, _ := s.GetManagementTask(ctx, inboxTestOwner, inboxTestComputer, row2.TaskID)
	if after.State != types.ManagementTaskRunning {
		t.Fatalf("the refused closure left the row %s, want running", after.State)
	}

	// A record id never goes into a second command (SPINE 6).
	_, err = commitInbox(t, s, "c6-retry", nil, types.C6DeliveryRecord("c6-a", "beat:world", types.C6Delivery{Reason: "match"}))
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "is already committed") {
		t.Fatalf("repeat delivery id: got %v", err)
	}

	// REFUSE: the subtype delivery, and rollup, are not valid subtypes today.
	for _, sub := range []types.CommitmentDirectiveSubtype{"delivery", "rollup", "route", "reparent", "trust", "lesson", "order", "retire"} {
		rec := types.C6DeliveryRecord("c6-sub-"+string(sub), "beat:world", types.C6Delivery{Reason: "match"})
		rec.Directive.Subtype = sub
		if _, err := commitInbox(t, s, "c6-sub-"+string(sub), nil, rec); !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "requires a valid subtype") {
			t.Fatalf("subtype %s: got %v", sub, err)
		}
	}
}

// C6-4: a closure by a crash boot (SPINE 10.2 gives it no rule).
func TestPaperContractC6BootClosureDelivery(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	c6RunningTask(t, s, "c6-boot", "cap-boot")
	stored, _ := s.GetManagementTask(ctx, inboxTestOwner, inboxTestComputer, "c6-boot")
	closing := taskClosing(stored, types.ClosureReasonInterruptedByRestart, "")
	d := types.C6DeliveryRecord("c6-boot", "beat:world", types.C6Delivery{Reason: "match", Wake: true})
	receipt, err := commitTaskRequest(t, s, types.CommitInboxRecordsRequest{CommandID: "task-closure:" + closing.RecordID, Records: []types.CommitmentRecord{closing, d}})
	if err != nil {
		t.Fatalf("boot closure with a delivery: %v", err)
	}
	// The delivery is listed in the desk's inbox with Wake still true in its
	// body, and mints no wake (a system notice never wakes), whatever the body says.
	if len(receipt.Records) != 2 || receipt.Records[1].WakeID != "" || receipt.Records[1].Inbox != "beat:world" {
		t.Fatalf("receipt = %+v", receipt.Records)
	}
	listed, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, "beat:world", 0, 0)
	if err != nil || len(listed) != 1 || listed[0].RecordID != d.RecordID {
		t.Fatalf("delivery not listed: %+v %v", listed, err)
	}
	var body types.C6Delivery
	if err := json.Unmarshal([]byte(listed[0].Directive.Body), &body); err != nil || !body.Wake {
		t.Fatalf("stored delivery body = %+v, %v; the crash close does not rewrite Wake today", body, err)
	}
	if got := wakesTo(t, s, "beat:world"); len(got) != 0 {
		t.Fatalf("wakes to beat:world after a boot closure = %+v", got)
	}
	// ADMIT: a boot closure carries deliveries. The closing Report does not
	// wake (management_tasks.go:142-146); the planner sees the stop reason in
	// closeTask (management_tasks.go:496), so it can force Wake=false there.
	if RecordWakesReader(receipt2rec(t, s, closing.RecordID)) {
		t.Fatalf("the boot closing Report wakes")
	}
	if got := types.C6Wake(nil, true, 0, 0.5, 3, true); got {
		t.Fatalf("the pure rule woke an offbeat on a restart close")
	}
	if got := types.C6Wake(nil, true, 0, 0.5, 3, false); !got {
		t.Fatalf("an offbeat did not wake on a live close")
	}
}

func receipt2rec(t *testing.T, s *Store, id string) types.CommitmentRecord {
	t.Helper()
	recs, err := s.ListInboxRecords(context.Background(), inboxTestOwner, inboxTestComputer, taskParent, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.RecordID == id {
			return r
		}
	}
	t.Fatalf("record %s not in %s", id, taskParent)
	return types.CommitmentRecord{}
}

// C6-5: the capture arrival and the capture task (SPINE 8.1, 3.1).
func TestPaperContractC6CaptureArrivalAndTask(t *testing.T) {
	s := openTestStore(t)
	arrival := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		RecordID:    types.CaptureArrivalRecordID("rss:c6", []string{"cap-x"}),
		Provenance:  types.CommitmentProvenance{AgentID: types.CaptureArrivalSystemAgentID},
		EmitterKind: types.CommitmentEmitterSystem, Inbox: "capture:" + c6Owner, SenderInbox: types.CaptureArrivalSenderInbox("rss:c6"),
		Captures: &types.CommitmentCaptures{SourceID: "rss:c6", Items: []types.CaptureArrival{{CaptureID: "cap-x", Title: "t", URL: "https://x.example/x"}}},
	}
	// ADMIT, but it WAKES: SPINE 3.1 says an arrival at capture:<owner> never wakes.
	receipt := mustCommitInbox(t, s, "c6-arrival", nil, arrival)
	if receipt.Records[0].WakeID == "" {
		t.Fatalf("arrival at capture: did not wake; RecordWakesReader has no capture: rule today")
	}
	if !RecordWakesReader(arrival) {
		t.Fatalf("RecordWakesReader(arrival at capture:) = false")
	}

	// The real host arrival is management's (capture_arrival.go:66,72): it
	// wakes today unless it names started tasks, and then it does not.
	hostArr := arrival
	hostArr.RecordID, hostArr.Inbox, hostArr.Addressee = "c6-host-arrival", "management:"+c6Owner, "management:"+c6Owner
	hostArr.SenderInbox = types.CaptureArrivalSenderInbox("rss:c6b")
	hostArr.Captures = &types.CommitmentCaptures{SourceID: "rss:c6b", Items: []types.CaptureArrival{{CaptureID: "cap-y", Title: "t", URL: "https://x.example/y"}}}
	if r := mustCommitInbox(t, s, "c6-host-arrival", nil, hostArr); r.Records[0].WakeID == "" {
		t.Fatalf("a host arrival with no started tasks did not wake management")
	}
	started := hostArr
	started.RecordID = "c6-host-arrival-2"
	started.Captures = &types.CommitmentCaptures{SourceID: "rss:c6b", Items: []types.CaptureArrival{{CaptureID: "cap-z", Title: "t", URL: "https://x.example/z"}}, StartedTasks: []string{"ct-z"}}
	if r := mustCommitInbox(t, s, "c6-host-arrival-2", nil, started); r.Records[0].WakeID != "" {
		t.Fatalf("an arrival naming started tasks woke management: %+v", r.Records[0])
	}
	// REFUSE: a capture task row from capture:<owner> to capture-task:<id>.
	row := types.ManagementTask{TaskID: "ct-1", OwnerID: inboxTestOwner, ComputerID: inboxTestComputer, Kind: types.ManagementTaskIntake,
		Objective: "graph", ParentInbox: "capture:" + c6Owner, TaskInbox: "capture-task:ct-1",
		ConversationID: types.InboxConversationID("capture:"+c6Owner, "capture-task:ct-1"), OpeningRecordID: "c6-open",
		DelegatedRecordIDs: []string{arrival.RecordID}, LeasedCaptures: []string{"cap-x"}, DeadlineSeconds: 600,
		State: types.ManagementTaskQueued, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	err := row.Validate()
	if err == nil || !strings.Contains(err.Error(), "is not management:") {
		t.Fatalf("capture task row validation: got %v", err)
	}
	t.Logf("capture task row refusal: %v", err)
	cast := inboxCast("c6-open", "capture:"+c6Owner, "capture-task:ct-1", types.CommitmentCast{Captures: []string{"cap-x"}})
	_, err = commitTaskRequest(t, s, types.CommitInboxRecordsRequest{CommandID: "c6-open", Records: []types.CommitmentRecord{cast}, Tasks: []types.ManagementTask{row}})
	if !errors.Is(err, ErrInboxRefused) {
		t.Fatalf("capture task open: want ErrInboxRefused, got %v", err)
	}
	t.Logf("capture task open refusal: %v", err)
}

// C6-6: a rollup (SPINE 10.4) and its host-derived Expected1D.
func TestPaperContractC6Rollup(t *testing.T) {
	s := openTestStore(t)
	forged := types.C6Rollup{Stories: []types.C6RollupStory{{Doc: "d1", Expected1D: 9999}, {Doc: "d2", Expected1D: 1}, {Doc: "ghost", Expected1D: 50}}}
	rec := types.C6RollupRecord("c6-roll", "beat:world", "front:"+c6Owner, forged)
	// ADMIT and WAKES (an agent record): the store cannot read the figures.
	receipt := mustCommitInbox(t, s, "c6-roll", nil, rec)
	if receipt.Records[0].WakeID == "" {
		t.Fatalf("a rollup to the front did not wake")
	}
	got, _ := s.ListInboxRecords(context.Background(), inboxTestOwner, inboxTestComputer, "front:"+c6Owner, 0, 0)
	var body types.C6Rollup
	if err := json.Unmarshal([]byte(got[0].Directive.Body), &body); err != nil || body.Stories[0].Expected1D != 9999 {
		t.Fatalf("the forged figure was not stored as sent: %+v %v", body, err)
	}
	// The pure host stamp: derived figures win, a story with no open 1d
	// forecast is dropped, the list is the top ten by figure.
	stamped := types.C6StampRollup(forged, map[string]float64{"d1": 4, "d2": 12})
	if len(stamped.Stories) != 2 || stamped.Stories[0].Doc != "d2" || stamped.Stories[0].Expected1D != 12 {
		t.Fatalf("stamped = %+v", stamped)
	}
	// Top ten: twelve stories with derived figures keep the ten largest.
	var many types.C6Rollup
	derived := map[string]float64{}
	for i := 1; i <= 12; i++ {
		doc := fmt.Sprintf("s%02d", i)
		many.Stories = append(many.Stories, types.C6RollupStory{Doc: doc, Expected1D: 9999})
		derived[doc] = float64(i)
	}
	top := types.C6StampRollup(many, derived)
	if len(top.Stories) != 10 || top.Stories[0].Doc != "s12" || top.Stories[9].Doc != "s03" || top.Stories[0].Expected1D != 12 {
		t.Fatalf("top ten = %+v", top.Stories)
	}
	for _, st := range top.Stories {
		if st.Doc == "s01" || st.Doc == "s02" {
			t.Fatalf("a bottom story survived: %+v", top.Stories)
		}
	}
	// Precedent for the planner filling a body from the index: closeTask
	// rewrites TaskOutcome.Dispositions and the Report claims from the
	// capture index (management_tasks.go:486-566), discarding what the host
	// minted in them.
}

// C6-7: the post-commit graph apply and a crash before it (SPINE 8.2).
func TestPaperContractC6PostCommitApplyCursor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	src := "source:rss:a"
	for _, id := range []string{"c6-ga", "c6-gb"} {
		mustCommitInbox(t, s, id, nil, types.C6GraphedRecord(id, c6Owner, "rss:a", "", types.C6Graphed{Captures: []string{id}}))
	}
	// CommitInboxRecords has no post-commit hook and no apply marker; what the
	// tape does hold is each source inbox's records, re-readable from any
	// cursor. A host reader id gives the apply a durable position through the
	// existing cursor object (inbox.go:972), CAS-advanced after the apply.
	reader := "host:graph-apply"
	head := mustInboxHead(t, s, src)
	if head != 2 || mustHostCursor(t, s, reader, src) != 0 {
		t.Fatalf("head %d, host:graph-apply cursor %d", head, mustHostCursor(t, s, reader, src))
	}
	// A crash between commit and apply leaves the cursor at 0: a rerun reads both again.
	again, _ := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, src, mustHostCursor(t, s, reader, src), 0)
	if len(again) != 2 || again[0].RecordID != "c6-ga" || again[1].RecordID != "c6-gb" {
		t.Fatalf("unapplied records = %+v", again)
	}
	adv := &types.InboxCursorAdvance{ReaderAgentID: reader, Inbox: src, ExpectedSeq: 0, Seq: 2}
	mustCommitInbox(t, s, "c6-apply-1", adv)
	// A second applier with the stale cursor loses the CAS.
	_, err := commitInbox(t, s, "c6-apply-2", adv)
	if !errors.Is(err, ErrConcurrentStateChange) {
		t.Fatalf("second applier: want ErrConcurrentStateChange, got %v", err)
	}
	t.Logf("stale applier: %v", err)
	if mustHostCursor(t, s, reader, src) != 2 {
		t.Fatalf("cursor not advanced")
	}
	// Once advanced, a rerun reads nothing, and the inbox's own cursor (not
	// the applier's) is untouched.
	if rest, _ := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, src, mustHostCursor(t, s, reader, src), 0); len(rest) != 0 {
		t.Fatalf("records after the cursor = %d", len(rest))
	}
	if mustReaderCursor(t, s, src) != 0 {
		t.Fatalf("the source inbox's own cursor moved")
	}
}

func mustHostCursor(t *testing.T, s *Store, reader, inbox string) int64 {
	t.Helper()
	n, err := s.ReaderCursor(context.Background(), inboxTestOwner, inboxTestComputer, reader, inbox)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// C6-8: who a beat, offbeat or front wake reaches (residual 6).
func TestPaperContractC6DeskWakeIdentity(t *testing.T) {
	s := openTestStore(t)
	for _, to := range []string{"beat:world", "offbeat:front:" + c6Owner, "front:" + c6Owner} {
		rec := inboxNote("c6-w-"+to, "capture:"+c6Owner, to)
		mustCommitInbox(t, s, "c6-w-"+to, nil, rec)
		w := wakesTo(t, s, to)
		// ADMIT and wake: the store mints a wake whose target is the inbox string
		// itself, so the run's AgentID is the inbox address (inbox.go: actorWakeOutbox).
		if len(w) != 1 {
			t.Fatalf("wakes to %s = %+v", to, w)
		}
		if w[0].TargetAgentID != to || w[0].Kind != InboxRecordWakeKind || w[0].OwnerID != inboxTestOwner {
			t.Fatalf("wake to %s = %+v", to, w[0])
		}
		// The wake's AgentID is the record's SenderInbox; the target is the inbox.
		if w[0].AgentID != "capture:"+c6Owner {
			t.Fatalf("wake AgentID = %q, want the SenderInbox", w[0].AgentID)
		}
	}
	// What consumes the wake is outside the store: actorruntime handleInboxRecord
	// switches on document, research, admitter, app and task inboxes only
	// (handler.go:588-593); any other inbox returns nil, nil and starts nothing.
}

// C6-9: the pure recipient, wake and child_change rules.
func TestPaperContractC6RecipientRules(t *testing.T) {
	tree := types.C6Tree{
		"front:o":           {Address: "front:o", Kind: "front", Open: true},
		"offbeat:front:o":   {Address: "offbeat:front:o", Parent: "front:o", Kind: "offbeat", Open: true},
		"beat:cyber":        {Address: "beat:cyber", Parent: "front:o", Kind: "beat", Open: true, TopicKeys: []string{"topic:cyber"}},
		"beat:cyber.ransom": {Address: "beat:cyber.ransom", Parent: "beat:cyber", Kind: "beat", Open: true, TopicKeys: []string{"topic:cyber.ransom"}},
		"beat:world":        {Address: "beat:world", Parent: "front:o", Kind: "beat", Open: true, TopicKeys: []string{"topic:world"}},
		"texture:s1":        {Address: "texture:s1", Parent: "beat:cyber.ransom", Kind: "story", Open: true},
	}
	// All deepest matched desks: the story's author maps to its parent row, an
	// ancestor beat matched by topic key is dropped, a sibling stays.
	matched := tree.C6Matched([]string{"texture:s1"}, []string{"topic:cyber", "topic:world"})
	deep := tree.C6DeepestOnly(matched)
	if !reflect.DeepEqual(matched, []string{"beat:cyber", "beat:cyber.ransom", "beat:world"}) || !reflect.DeepEqual(deep, []string{"beat:cyber.ransom", "beat:world"}) {
		t.Fatalf("matched %v deep %v", matched, deep)
	}
	// A retired parent row matches nothing (SPINE 11 R2).
	r := tree["beat:world"]
	r.Open = false
	tree["beat:world"] = r
	if got := tree.C6Matched(nil, []string{"topic:world"}); len(got) != 0 {
		t.Fatalf("retired beat matched: %v", got)
	}

	// "Partially match" (SPINE 10.1) has three readings and they disagree on the
	// same input: the SPINE does not decide who gets an unmatched capture.
	nodes := []string{"topic:cyber.ransom.lockbit", "entity:acme"}
	unrelated := []string{"topic:finance.rates"}
	dot := tree.C6NoMatchRecipient("o", nodes, types.C6PartialDotPrefix)
	dotUnrelated := tree.C6NoMatchRecipient("o", unrelated, types.C6PartialDotPrefix)
	kind := tree.C6NoMatchRecipient("o", unrelated, types.C6PartialSameKind)
	never := tree.C6NoMatchRecipient("o", nodes, types.C6PartialNever)
	t.Logf("no-match recipient: dot-prefix=%s dot-prefix(unrelated)=%s same-kind(unrelated)=%s never=%s", dot, dotUnrelated, kind, never)
	if dot != "offbeat:beat:cyber.ransom" || dotUnrelated != "offbeat:front:o" || kind != "offbeat:beat:cyber.ransom" || never != "offbeat:front:o" {
		t.Fatalf("readings: %s %s %s %s", dot, dotUnrelated, kind, never)
	}

	// Depth ties: two beats at one depth with a partial match; the smaller
	// address wins (the SPINE does not state it).
	tie := types.C6Tree{
		"front:o":  {Address: "front:o", Kind: "front", Open: true},
		"beat:zzz": {Address: "beat:zzz", Parent: "front:o", Kind: "beat", Open: true, TopicKeys: []string{"topic:x"}},
		"beat:aaa": {Address: "beat:aaa", Parent: "front:o", Kind: "beat", Open: true, TopicKeys: []string{"topic:x"}},
	}
	if got := tie.C6NoMatchRecipient("o", []string{"topic:x.y"}, types.C6PartialDotPrefix); got != "offbeat:beat:aaa" {
		t.Fatalf("depth tie = %s, want the smaller address", got)
	}
	// Entity and event keys never partially match under the dot rule, even with
	// the same prefix; the same-kind reading matches them.
	ent := types.C6Tree{"beat:e": {Address: "beat:e", Parent: "front:o", Kind: "beat", Open: true, TopicKeys: []string{"entity:acme", "event:e1"}}}
	for _, node := range []string{"entity:acme.inc", "event:e1.part"} {
		if got := ent.C6NoMatchRecipient("o", []string{node}, types.C6PartialDotPrefix); got != "offbeat:front:o" {
			t.Fatalf("%s partially matched under the dot rule: %s", node, got)
		}
	}
	if got := ent.C6NoMatchRecipient("o", []string{"entity:other"}, types.C6PartialSameKind); got != "offbeat:beat:e" {
		t.Fatalf("same-kind reading = %s", got)
	}
	// A beat or offbeat author maps to itself; a story author to its parent row.
	for _, a := range []string{"beat:cyber", "offbeat:front:o"} {
		if got := tree.C6ParentRow(a); got != a {
			t.Fatalf("author %s maps to %s", a, got)
		}
	}
	if got := tree.C6ParentRow("texture:s1"); got != "beat:cyber.ransom" {
		t.Fatalf("story author maps to %s", got)
	}
	if got := tree.C6Matched([]string{"beat:cyber"}, nil); !reflect.DeepEqual(got, []string{"beat:cyber"}) {
		t.Fatalf("a beat author matched %v", got)
	}

	// SPINE 10.2 wake.
	hi := []types.C6DeliveryItem{{ConflictMass: 0.5}}
	lo := []types.C6DeliveryItem{{ConflictMass: 0.49}}
	if !types.C6Wake(hi, false, 0, 0.5, 3, false) || types.C6Wake(lo, false, 0, 0.5, 3, false) {
		t.Fatalf("conflict threshold")
	}
	if !types.C6Wake(lo, false, 2, 0.5, 3, false) { // density counts the bundle itself
		t.Fatalf("density")
	}
	// SPINE 10.3 child_change, with the cases the SPINE does not state.
	one, zero := 1.0, 0.0
	if !types.C6ChildChange(nil, 3, 2) || !types.C6ChildChange(&one, 2, 2) || !types.C6ChildChange(&one, 0.5, 2) ||
		types.C6ChildChange(&one, 1.9, 2) || !types.C6ChildChange(&zero, 1, 2) || types.C6ChildChange(&zero, 0, 2) {
		t.Fatalf("child_change cases")
	}
}

// ST1 flip: a graphed record is a notice with body kind graphed (D1). A body
// naming no capture is refused by its shape.
func TestPaperContractC6GraphedKindNotice(t *testing.T) {
	s := openTestStore(t)
	ok := types.C6GraphedRecord("c6-gk-1", c6Owner, "rss-a", "ct-1", types.C6Graphed{Captures: []string{"cap-1"}})
	ok.Provenance.ActingTask = ""
	ok.Directive.Body = `{"kind":"graphed","captures":["cap-1"],"change":{"entity_keys":["entity:acme"]}}`
	mustCommitInbox(t, s, "c6-gk-1", nil, ok)
	empty := types.C6GraphedRecord("c6-gk-2", c6Owner, "rss-a", "ct-2", types.C6Graphed{})
	empty.Provenance.ActingTask = ""
	empty.Directive.Body = `{"kind":"graphed","captures":[]}`
	if _, err := commitInbox(t, s, "c6-gk-2", nil, empty); !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "at least one capture") {
		t.Fatalf("graphed with no capture: %v", err)
	}
}
