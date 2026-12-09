//go:build papercontract

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Path station ST8: the match step in planInboxRecords (F3), SPINE v2 8.3,
// 10.1, 10.2, K18, N7, F9, F10, K21, F20, D1. Failure list, each assertion
// states TODAY's behaviour:
//
// 01: a capture task's closing command with collisions and a graphed capture
//     -- today: closeTask (management_tasks.go:486) fills the outcome and closes the row;
//        planInboxRecords (inbox.go:454) mints no delivery, so the command holds the closure
//        alone -- station change: the same command also appends one delivery per recipient.
// 02: recipient of a matched open forecast is its author desk (F9)
//     -- today: no og_node_index table and no forecast-to-node match; the author desk's inbox
//        gets no delivery (inbox.go:454, management_tasks.go:486) -- station change: match
//        reads og_node_index and delivers to the author desk itself.
// 03: remit fallback to the deepest matching beat, dot-prefix topic key (K18)
//     -- today: no og_desk_tree table, no topic_keys, no beat inbox gets a record
//        (inbox.go:454) -- station change: planner walks og_desk_tree by dot-prefix.
// 04: no recipients in an empty tree (F10)
//     -- today: no offbeat:front:<owner> record is minted (inbox.go:454) -- station change:
//        the fallback is offbeat:front:<owner>.
// 05: a delivery notice with Wake true
//     -- today: a system notice from host:delivery to a desk mints no wake, whatever its body
//        says (RecordWakesReader, management_tasks.go:78; inbox.go wake mint) -- station change:
//        a delivery body kind with Wake true wakes (D1, ST3).
// 06: closure with interrupted_by_restart or expired_in_queue mints deliveries with Wake=false (K21, F20)
//     -- today: closeTask (management_tasks.go:531-547) closes with no delivery; only
//        interrupted_by_restart spends the crash budget -- station change: deliveries minted,
//        Wake=false; the budget rule stays.
// 07: a retired row matches nothing
//     -- today: a retire notice is a plain notice (inbox.go validateInboxRecordShape); it sets
//        no og_desk_tree.open=0 because no table exists -- station change: planner sets open=0
//        and the match skips it.
// 08: child_change at ratio 2 or more
//     -- today: committing a prominence forecast whose 1d count rose 5x mints only the
//        forecast; no childchange:<doc>:<id> record (inbox.go:454) -- station change: planner
//        adds delivery{Reason: child_change, Wake: true} to the parent row in that command.

const st8Source = "source:rss:st8"

// ST5 flip: the derived tables exist now; what the premise holds is that
// today's records leave them empty.
func st8TableRows(t *testing.T, s *Store, name string) int {
	t.Helper()
	if !st8TableExists(t, s, name) {
		t.Fatalf("%s does not exist; ST5 creates it", name)
	}
	var n int
	if err := s.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM `+name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func st8TableExists(t *testing.T, s *Store, name string) bool {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func st8Inbox(t *testing.T, s *Store, inbox string) []types.CommitmentRecord {
	t.Helper()
	recs, err := s.ListInboxRecords(context.Background(), inboxTestOwner, inboxTestComputer, inbox, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func st8DeliveryIn(t *testing.T, s *Store, inboxes ...string) []string {
	t.Helper()
	var out []string
	for _, in := range inboxes {
		for _, r := range st8Inbox(t, s, in) {
			if r.SenderInbox == "host:delivery" || strings.HasPrefix(r.RecordID, "delivery:") || strings.HasPrefix(r.RecordID, "childchange:") {
				out = append(out, in+" <- "+r.RecordID)
			}
		}
	}
	return out
}

var st8Desks = []string{"texture:doc-st8", "beat:world", "beat:world.markets", "offbeat:beat:world", "offbeat:front:" + inboxTestOwner, "front:" + inboxTestOwner}

func st8Collision(id, node string) types.CommitmentRecord {
	rec := c2Forecast(id, "capture:own", types.PaperC2Collision, map[string]float64{"a": 0.6, "b": 0.4})
	rec.SubjectRefs["node"] = node
	return rec
}

// st8Task delegates one capture, starts the task, commits one collision from
// capture:own and the task's disposition of the capture (Kind "graphed" to the
// source), as far as today's admission lets it. It returns the running row.
func st8Task(t *testing.T, s *Store, taskID, capture, node string) types.ManagementTask {
	t.Helper()
	arrival := taskArrival(t, s, "rss:"+taskID, capture)
	cast, row := delegation(taskID, arrival, capture)
	if err := delegate(t, s, cast, row); err != nil {
		t.Fatal(err)
	}
	row = startedTask(t, s, taskID)
	mustCommitInbox(t, s, taskID+"-collision", nil, st8Collision(taskID+"-col", node))
	// FINDING: "graphed" is not an admitted disposition today. checkTaskScope
	// admits Feed to texture:<doc> or Decline to source:<id> only
	// (inbox.go disposition shape check), so the real path is driven with a Feed
	// as the stand-in for the graphed notice.
	g := taskFeed(taskID+"-graphed", taskID, "run-"+taskID, "doc-st8", capture)
	g.Inbox = st8Source
	g.Disposition.Kind = "graphed"
	if _, err := commitInbox(t, s, taskID+"-graphed", nil, g); err == nil || !strings.Contains(err.Error(), "must be management's Feed or Decline") {
		t.Fatalf("graphed to source: want the Feed-or-Decline refusal today, got %v", err)
	}
	mustCommitInbox(t, s, taskID+"-feed", nil, taskFeed(taskID+"-feed", taskID, "run-"+taskID, "doc-st8", capture))
	return row
}

// 01
func TestPaperPathST8_01_ClosureWithCollisionsMintsNoDelivery(t *testing.T) {
	s := openTestStore(t)
	row := st8Task(t, s, "task-st8-1", "cap-st8-1", "entity:acme")
	receipt := mustCommitInbox(t, s, "close-st8-1", nil, taskClosing(row, types.TaskClosureDone, ""))
	// REAL path: CommitInboxRecords -> planInboxRecords -> planManagementTasks -> closeTask.
	if len(receipt.Records) != 1 {
		t.Fatalf("closing command holds %d records, want only the closure today: %+v", len(receipt.Records), receipt.Records)
	}
	if got := st8DeliveryIn(t, s, append(st8Desks, taskParent, "ledger:capture:own")...); len(got) != 0 {
		t.Fatalf("today no delivery is minted, got %v", got)
	}
	closed, _ := s.GetManagementTask(context.Background(), inboxTestOwner, inboxTestComputer, "task-st8-1")
	if closed.State != types.ManagementTaskClosed {
		t.Fatalf("row = %+v", closed)
	}
}

// 02
func TestPaperPathST8_02_MatchedOpenForecastAuthorGetsNothing(t *testing.T) {
	s := openTestStore(t)
	// The story texture:doc-st8 authors an open prominence forecast on the same node.
	fc := c2Forecast("st8-2-fc", "texture:doc-st8", types.PaperC2Prominence, map[string]float64{"x": 1})
	fc.SubjectRefs["node"] = "entity:acme"
	mustCommitInbox(t, s, "st8-2-fc", nil, fc)
	row := st8Task(t, s, "task-st8-2", "cap-st8-2", "entity:acme")
	mustCommitInbox(t, s, "close-st8-2", nil, taskClosing(row, types.TaskClosureDone, ""))
	if n := st8TableRows(t, s, "og_node_index"); n != 0 {
		t.Fatalf("og_node_index holds %d rows from today's forecast (it has no typed fields)", n)
	}
	if got := st8DeliveryIn(t, s, "texture:doc-st8", "ledger:texture:doc-st8"); len(got) != 0 {
		t.Fatalf("author desk got a delivery today: %v", got)
	}
}

// 03
func TestPaperPathST8_03_RemitFallbackHasNoTreeToWalk(t *testing.T) {
	s := openTestStore(t)
	row := st8Task(t, s, "task-st8-3", "cap-st8-3", "topic:world.markets.fx")
	mustCommitInbox(t, s, "close-st8-3", nil, taskClosing(row, types.TaskClosureDone, ""))
	if n := st8TableRows(t, s, "og_desk_tree"); n != 0 {
		t.Fatalf("og_desk_tree holds %d rows; nothing writes an opening today", n)
	}
	if got := st8DeliveryIn(t, s, st8Desks...); len(got) != 0 {
		t.Fatalf("a beat or offbeat got a delivery today: %v", got)
	}
}

// 04
func TestPaperPathST8_04_EmptyTreeHasNoFrontOffbeatFallback(t *testing.T) {
	s := openTestStore(t)
	row := st8Task(t, s, "task-st8-4", "cap-st8-4", "entity:nobody")
	mustCommitInbox(t, s, "close-st8-4", nil, taskClosing(row, types.TaskClosureDone, ""))
	if recs := st8Inbox(t, s, "offbeat:front:"+inboxTestOwner); len(recs) != 0 {
		t.Fatalf("offbeat:front inbox holds %d records today, want 0", len(recs))
	}
}

// 05
func TestPaperPathST8_05_DeliveryNoticeWakeTrueDoesNotWake(t *testing.T) {
	s := openTestStore(t)
	body, _ := json.Marshal(map[string]any{"kind": "delivery", "reason": "match", "wake": true,
		"items": []map[string]string{{"collision_id": "col-x", "capture_id": "cap-x"}}})
	for _, to := range []string{"texture:doc-st8", "beat:world"} {
		rec := inboxRecord("delivery:t:"+to, "host:delivery", to)
		rec.EmitterKind = types.CommitmentEmitterSystem
		rec.Kind = types.CommitmentKindDirective
		rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: string(body)}
		if RecordWakesReader(rec) {
			t.Fatalf("%s: RecordWakesReader true today", to)
		}
		receipt, err := commitInbox(t, s, "st8-5-"+to, nil, rec)
		if err != nil {
			t.Logf("%s: refused today: %v", to, err)
			continue
		}
		if receipt.Records[0].WakeID != "" {
			t.Fatalf("%s: wake minted today: %+v", to, receipt.Records[0])
		}
	}
}

// 06
func TestPaperPathST8_06_RestartAndExpiredClosuresMintNoDeliveries(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// interrupted_by_restart, on a running task with a collision committed.
	arrival6 := taskArrival(t, s, "rss:st8-6a", "cap-st8-6a")
	cast6, row := delegation("task-st8-6a", arrival6, "cap-st8-6a")
	if err := delegate(t, s, cast6, row); err != nil {
		t.Fatal(err)
	}
	row = startedTask(t, s, "task-st8-6a")
	mustCommitInbox(t, s, "st8-6a-collision", nil, st8Collision("st8-6a-col", "entity:acme"))
	closure := types.NewRoundClosureRecord(taskParent, row.TaskInbox, 1, types.ClosureReasonInterruptedByRestart, time.Now().UTC().Format(time.RFC3339Nano))
	closure.ComputerID = inboxTestComputer
	receipt := mustCommitInbox(t, s, "boot-closure-st8-6a", nil, closure)
	if len(receipt.Records) != 1 || receipt.Records[0].WakeID != "" {
		t.Fatalf("restart closure = %+v", receipt.Records)
	}
	// expired_in_queue, on a queued task.
	arrival := taskArrival(t, s, "rss:st8-6b", "cap-st8-6b")
	cast, qrow := delegation("task-st8-6b", arrival, "cap-st8-6b")
	if err := delegate(t, s, cast, qrow); err != nil {
		t.Fatal(err)
	}
	receipt = mustCommitInbox(t, s, "expire-st8-6b", nil, taskClosing(qrow, types.TaskClosureExpired, ""))
	if len(receipt.Records) != 1 {
		t.Fatalf("expired closure holds %d records today", len(receipt.Records))
	}
	if got := st8DeliveryIn(t, s, append(st8Desks, taskParent)...); len(got) != 0 {
		t.Fatalf("deliveries today: %v", got)
	}
	// F20: only the restart spends the crash budget.
	a, _, _ := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-st8-6a")
	b, _, _ := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-st8-6b")
	if b.CrashCount != 0 || b.Fate != types.CaptureFateExpiredInQueue {
		t.Fatalf("expired capture = %+v", b)
	}
	if a.CrashCount != 1 || a.Fate != "" {
		t.Fatalf("restart-closed capture = %+v, want CrashCount 1 and no fate", a)
	}
}

// 07
func TestPaperPathST8_07_RetireNoticeRetiresNothing(t *testing.T) {
	s := openTestStore(t)
	// ST1 flip: a retire notice carries body kind retire and states why. The
	// old body (a "reason" key) is no longer a retire shape and is refused.
	old, _ := json.Marshal(map[string]string{"kind": "retire", "reason": "done"})
	oldRec := inboxRecord("st8-7-old", "beat:world", "beat:world.markets")
	oldRec.Kind = types.CommitmentKindDirective
	oldRec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: string(old)}
	if _, err := commitInbox(t, s, "st8-7-old", nil, oldRec); !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("retire body with a reason key: %v", err)
	}
	body, _ := json.Marshal(map[string]string{"kind": "retire", "why": "done"})
	rec := inboxRecord("st8-7-retire", "beat:world", "beat:world.markets")
	rec.Kind = types.CommitmentKindDirective
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: string(body)}
	if _, err := commitInbox(t, s, "st8-7", nil, rec); err != nil {
		t.Fatalf("a well-formed retire notice refused: %v", err)
	}
	// ST5 flip: the typed retire notice folds into og_desk_tree (the row of
	// the desk it is addressed to, open = 0); the match that would skip it,
	// and the delivery, are ST8's.
	var open int
	if err := s.db.QueryRow(`SELECT open FROM og_desk_tree WHERE address = 'beat:world.markets'`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("retired desk row: open = %d, %v; want a row with open = 0", open, err)
	}
	if n := st8TableRows(t, s, "og_desk_tree"); n != 1 {
		t.Fatalf("og_desk_tree holds %d rows, want the one retire", n)
	}
	// A closure still mints nothing for the retired desk.
	row := st8Task(t, s, "task-st8-7", "cap-st8-7", "topic:world.markets")
	mustCommitInbox(t, s, "close-st8-7", nil, taskClosing(row, types.TaskClosureDone, ""))
	if got := st8DeliveryIn(t, s, st8Desks...); len(got) != 0 {
		t.Fatalf("deliveries today: %v", got)
	}
}

// 08
func TestPaperPathST8_08_ChildChangeRatioTwoMintsNothing(t *testing.T) {
	s := openTestStore(t)
	for i, count := range []float64{1, 5} {
		fc := c2Forecast("st8-8-fc-"+string(rune('a'+i)), "texture:doc-st8", types.PaperC2Prominence, map[string]float64{"x": 1})
		fc.SubjectRefs["horizon"] = "1d"
		fc.SubjectRefs["expected"] = string(rune('0' + int(count)))
		receipt := mustCommitInbox(t, s, "st8-8-"+string(rune('a'+i)), nil, fc)
		if len(receipt.Records) != 1 {
			t.Fatalf("commit %d holds %d records, want only the forecast today", i, len(receipt.Records))
		}
	}
	if got := st8DeliveryIn(t, s, st8Desks...); len(got) != 0 {
		t.Fatalf("child_change delivery today: %v", got)
	}
	for _, id := range []string{"childchange:doc-st8:st8-8-fc-a", "childchange:doc-st8:st8-8-fc-b"} {
		if rec, _ := s.GetCommitmentRecord(context.Background(), inboxTestOwner, inboxTestComputer, id); rec != nil {
			t.Fatalf("%s exists today", id)
		}
	}
}
