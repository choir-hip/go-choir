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

// Paper contract C1 (PlannerReach). Each test pushes a proposed record
// through the existing path and asserts what happens today.

const (
	c1Story   = "texture:doc-a"
	c1Story2  = "texture:doc-b"
	c1Capture = "capture:own"
	c1Ledger  = "ledger:capture:own"
)

func c1Collision(id, captureID string, p float64) types.CommitmentRecord {
	rec := inboxRecord(id, c1Capture, c1Ledger)
	rec.Kind = types.CommitmentKindPrecommit
	// ForecastKind, CaptureID, Nodes, Binds have no field: Question carries the capture id.
	rec.Precommit = &types.CommitmentPrecommit{Question: "collision:" + captureID,
		Distribution: map[string]float64{"a": p, "b": 1 - p}, Resolver: "consumer"}
	return rec
}

func c1DeliveryNotice(id string, d types.C1Delivery) types.CommitmentRecord {
	rec := inboxRecord(id, "host:delivery", c1Story)
	rec.EmitterKind = types.CommitmentEmitterSystem
	rec.Kind = types.CommitmentKindDirective
	body, _ := json.Marshal(d)
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: string(body)}
	return rec
}

func c1Score(id, from, collisionID, basis string) types.CommitmentRecord {
	rec := inboxRecord(id, from, c1Capture)
	return types.C1CarryScore(rec, types.C1ScoreBody{ForecastID: collisionID, Outcome: "a", P: 0.4, Basis: basis, Surprise: true})
}

// c1Setup commits n collisions and one delivery naming them to c1Story.
func c1Setup(t *testing.T, s *Store, n int) (items []types.C1DeliveryItem) {
	t.Helper()
	var recs []types.CommitmentRecord
	for i := 1; i <= n; i++ {
		recs = append(recs, c1Collision(fmt.Sprintf("col-%d", i), fmt.Sprintf("cap-%d", i), 0.5+float64(i)*0.05))
		items = append(items, types.C1DeliveryItem{CollisionID: fmt.Sprintf("col-%d", i), CaptureID: fmt.Sprintf("cap-%d", i)})
	}
	receipt := mustCommitInbox(t, s, "c1-setup", nil, recs...)
	for _, r := range receipt.Records {
		// FACT: an agent precommit to ledger:<x> wakes today (SPINE 3.1 DIFFERS).
		if r.WakeID == "" {
			t.Fatalf("ledger precommit %s minted no wake today; SPINE 3.1 premise changed", r.RecordID)
		}
	}
	mustCommitInbox(t, s, "c1-delivery", nil, c1DeliveryNotice("delivery:t1:"+c1Story, types.C1Delivery{Reason: "match", Wake: true, Items: items}))
	return items
}

// c1PlannerUsed is what the planner can compute in the transaction: the
// desk's own inbox over (ExpectedSeq, Seq], the committed collision records.
func c1PlannerUsed(t *testing.T, s *Store, cur types.InboxCursorAdvance, exemptGoverned bool) []types.C1Used {
	t.Helper()
	ctx := context.Background()
	recs, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, cur.Inbox, cur.ExpectedSeq, cur.Seq)
	if err != nil {
		t.Fatal(err)
	}
	governed := map[string]bool{}
	if exemptGoverned {
		scores, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, c1Capture, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, sc := range scores {
			if sc.Kind == types.CommitmentKindResolve && sc.SenderInbox != c1Capture && sc.EmitterKind != types.CommitmentEmitterSystem {
				governed[sc.ParentID] = true
			}
		}
	}
	var used []types.C1Used
	for _, rec := range recs {
		if rec.Directive == nil || !rec.Directive.Subtype.IsNotice() {
			continue
		}
		var d types.C1Delivery
		if json.Unmarshal([]byte(rec.Directive.Body), &d) != nil {
			continue
		}
		for _, it := range d.Items {
			col, err := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, it.CollisionID)
			if err != nil || col == nil {
				t.Fatalf("collision %s unreadable by the planner: %v", it.CollisionID, err)
			}
			maxP := 0.0
			for _, p := range col.Precommit.Distribution {
				if p > maxP {
					maxP = p
				}
			}
			used = append(used, types.C1Used{CollisionID: it.CollisionID, Uncertainty: 1 - maxP, Seq: rec.InboxSeq,
				CaptureID: strings.TrimPrefix(col.Precommit.Question, "collision:"), Exempt: governed[it.CollisionID]})
		}
	}
	return used
}

func c1RawScored(recs []types.CommitmentRecord) map[string]bool {
	out := map[string]bool{}
	for _, r := range recs {
		if r.Kind == types.CommitmentKindResolve {
			if b, err := types.C1ParseBasis(types.C1BasisOf(r)); err == nil && b.Kind == types.C1BasisRaw {
				out[r.ParentID] = true
			}
		}
	}
	return out
}

// c1RawCaptures maps a collision id to the capture its staged raw: basis names.
func c1RawCaptures(recs []types.CommitmentRecord) map[string]string {
	out := map[string]string{}
	for _, r := range recs {
		if r.Kind == types.CommitmentKindResolve {
			if b, err := types.C1ParseBasis(types.C1BasisOf(r)); err == nil && b.Kind == types.C1BasisRaw {
				out[r.ParentID] = b.CaptureID
			}
		}
	}
	return out
}

// The planner's reads run inside the planner's own critical section: with
// trajectoryMu held (as CommitInboxRecords holds it around planInboxRecords)
// the delivery list and the collision reads complete and give the same used
// set, and planInboxRecords itself plans over the same state. No hook inside
// planInboxRecords exists to run the check there; this proves the reads it
// would make do not need anything the lock excludes.
func TestPaperContractC1PlannerReadsUnderTrajectoryMu(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 3)
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	outside := c1PlannerUsed(t, s, cur, true)
	watchdog := time.AfterFunc(30*time.Second, func() { panic("planner reads deadlock under trajectoryMu") })
	defer watchdog.Stop()
	s.trajectoryMu.Lock()
	inside := c1PlannerUsed(t, s, cur, true)
	recs := []types.CommitmentRecord{c1Score("sc-1", c1Story, "col-1", "raw:cap-1#b2")}
	objects, _, receipt, err := s.planInboxRecords(context.Background(), inboxTestOwner, inboxTestComputer, recs, &cur, time.Now().UTC())
	after := c1PlannerUsed(t, s, cur, true)
	s.trajectoryMu.Unlock()
	if err != nil {
		t.Fatalf("planInboxRecords with the reads in the same critical section: %v", err)
	}
	if len(objects) == 0 || len(receipt.Records) != 1 {
		t.Fatalf("plan produced %d objects, %d receipt records", len(objects), len(receipt.Records))
	}
	if !reflect.DeepEqual(outside, inside) || !reflect.DeepEqual(inside, after) || len(inside) != 3 {
		t.Fatalf("used differs across the planner's section: %+v / %+v / %+v", outside, inside, after)
	}
}

func TestPaperContractC1DirectiveSubtypesRefused(t *testing.T) {
	s := openTestStore(t)
	for _, sub := range []string{"delivery", "route", "rollup", "trust"} {
		rec := inboxRecord("c1-"+sub, "host:delivery", c1Story)
		rec.Kind = types.CommitmentKindDirective
		rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveSubtype(sub), Body: "x"}
		_, err := commitInbox(t, s, "c1-cmd-"+sub, nil, rec)
		wantText := "inbox: directive record c1-" + sub + " requires a valid subtype: inbox record refused"
		if !errors.Is(err, ErrInboxRefused) || err.Error() != wantText {
			t.Fatalf("%s: want %q, got %v", sub, wantText, err)
		}
		t.Logf("REFUSE %s: %v", sub, err)
	}
	// After ST4 and ST2 the forecast fields have a home on the precommit, and
	// the resolve carries Outcome and TargetForecastKind. It still has no
	// probability, basis or Surprise field: p(outcome) rides Scores, the basis
	// rides EvidenceRefs, and Surprise is computed.
	for _, f := range []string{"ForecastKind", "CaptureID", "Nodes", "Binds", "Horizon", "Basis", "MeasureKind", "SourceID"} {
		if _, ok := reflect.TypeOf(types.CommitmentPrecommit{}).FieldByName(f); !ok {
			t.Fatalf("CommitmentPrecommit.%s is missing", f)
		}
	}
	for _, f := range []string{"Outcome", "TargetForecastKind"} {
		if _, ok := reflect.TypeOf(types.CommitmentResolve{}).FieldByName(f); !ok {
			t.Fatalf("CommitmentResolve.%s is missing", f)
		}
	}
	for _, f := range []string{"P", "Probability", "Basis", "Surprise"} {
		if _, ok := reflect.TypeOf(types.CommitmentResolve{}).FieldByName(f); ok {
			t.Fatalf("CommitmentResolve.%s exists now", f)
		}
	}
	// The request has the StoryLibraryHead precedent for a reducer stamp, and no read stamp.
	rt := reflect.TypeOf(types.CommitInboxRecordsRequest{})
	if _, ok := rt.FieldByName("StoryLibraryHead"); !ok {
		t.Fatal("StoryLibraryHead precedent missing")
	}
	for _, f := range []string{"RunReads", "CaptureReads"} {
		if _, ok := rt.FieldByName(f); ok {
			t.Fatalf("request already has %s", f)
		}
	}
}

func TestPaperContractC1BasisParse(t *testing.T) {
	for in, ok := range map[string]bool{"raw:cap-1#b3": true, "raw:cap-1": true, "raw:": false, "raw:#b3": false,
		"later:r1,r2": true, "later:r1,": false, "host:settle": true, "host:": false, "self:x": false, "": false} {
		_, err := types.C1ParseBasis(in)
		if (err == nil) != ok {
			t.Errorf("basis %q: ok=%v err=%v", in, ok, err)
		}
	}
}

// The closing command with N collision scores, raw: and later:, and a cursor
// advance over the delivery. It admits today, with or without the share.
func TestPaperContractC1ClosingCommandNScores(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 5)
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	recs := []types.CommitmentRecord{c1Score("sc-1", c1Story, "col-1", "raw:cap-1#b2")}
	for i := 2; i <= 5; i++ {
		recs = append(recs, c1Score(fmt.Sprintf("sc-%d", i), c1Story, fmt.Sprintf("col-%d", i), "later:later-evidence"))
	}
	used := c1PlannerUsed(t, s, cur, true)
	if len(used) != 5 {
		t.Fatalf("planner sees %d used, want 5", len(used))
	}
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "cmd", Used: used, RawScored: c1RawScored(recs), Accuracy: 0.8, Floor: 0.05}); err != nil {
		t.Fatalf("proposed check refused a command with 1 raw of 5 at accuracy 0.8: %v", err)
	}
	receipt, err := commitInbox(t, s, "c1-close", &cur, recs...)
	if err != nil {
		t.Fatalf("ADMIT expected: %v", err)
	}
	woke := 0
	for _, r := range receipt.Records {
		if r.WakeID != "" {
			woke++
		}
	}
	// SPINE 3.2 wants no wake unless Surprise; today every score wakes.
	if len(receipt.Records) != 5 || woke != 5 {
		t.Fatalf("ADMIT closing command: %d of %d score records mint a wake, want 5 of 5", woke, len(receipt.Records))
	}
	// Read the committed scores back: what the carrier stored.
	stored, err := s.ListInboxRecords(context.Background(), inboxTestOwner, inboxTestComputer, c1Capture, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]types.CommitmentRecord{}
	for _, r := range stored {
		byID[r.RecordID] = r
	}
	for i := 1; i <= 5; i++ {
		got, ok := byID[fmt.Sprintf("sc-%d", i)]
		wantBasis := "later:later-evidence"
		if i == 1 {
			wantBasis = "raw:cap-1#b2"
		}
		if !ok || got.Kind != types.CommitmentKindResolve || got.ParentID != fmt.Sprintf("col-%d", i) || got.Resolve == nil ||
			got.Resolve.Verdict != "a" || !reflect.DeepEqual(got.Resolve.EvidenceRefs, []string{wantBasis}) || got.SenderInbox != c1Story {
			t.Fatalf("sc-%d read back wrong: %+v", i, got)
		}
	}
	if cur, err := s.ReaderCursor(context.Background(), inboxTestOwner, inboxTestComputer, c1Story, c1Story); err != nil || cur != 1 {
		t.Fatalf("cursor after the closing command = %d, %v; want 1", cur, err)
	}
}

// A command short of the share: the proposed check refuses with close 1's
// text, and today the store admits the same command.
func TestPaperContractC1ShortOfRawFloor(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 5)
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	var recs []types.CommitmentRecord
	for i := 1; i <= 5; i++ {
		recs = append(recs, c1Score(fmt.Sprintf("sc-%d", i), c1Story, fmt.Sprintf("col-%d", i), "later:x"))
	}
	used := c1PlannerUsed(t, s, cur, true)
	err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "cmd-short", Used: used, RawScored: c1RawScored(recs), Accuracy: 0.8, Floor: 0.05})
	want := "record cmd-short: 1 raw reads required, 0 staged; read raw: col-1, col-2, col-3, col-4, col-5"
	if err == nil || err.Error() != want {
		t.Fatalf("proposed refusal = %v, want %q", err, want)
	}
	// Ranked by Uncertainty desc: col-1 has the most uncertain distribution
	// (p=.55). The planner's order already is that order, so reverse the input
	// to exercise the sort: an unsorted check would name col-5 first.
	rev := append([]types.C1Used(nil), used...)
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	if rev[0].CollisionID != "col-5" {
		t.Fatalf("reversal did not reorder: %+v", rev)
	}
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "cmd-short", Used: rev, RawScored: c1RawScored(recs), Accuracy: 0.8, Floor: 0.05}); err == nil || err.Error() != want {
		t.Fatalf("reversed input: %v, want %q", err, want)
	}
	// Equal uncertainty ranks by earlier delivery sequence.
	ties := []types.C1Used{{CollisionID: "late", Uncertainty: 0.3, Seq: 9}, {CollisionID: "early", Uncertainty: 0.3, Seq: 2}, {CollisionID: "hot", Uncertainty: 0.4, Seq: 5}}
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "t", Used: ties, Accuracy: 0.8, Floor: 0.05}); err == nil ||
		err.Error() != "record t: 1 raw reads required, 0 staged; read raw: hot, early, late" {
		t.Fatalf("tie order: %v", err)
	}
	// Positive control: one raw read of the five meets the 0.2 share.
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "ok", Used: used, RawScored: map[string]bool{"col-3": true}, Accuracy: 0.8, Floor: 0.05}); err != nil {
		t.Fatalf("1 raw of 5 at accuracy 0.8 refused: %v", err)
	}
	if inboxRefused("%v", err) == nil || !errors.Is(inboxRefused("%v", err), ErrInboxRefused) {
		t.Fatal("refusal must wrap ErrInboxRefused")
	}
	if _, err := commitInbox(t, s, "c1-short", &cur, recs...); err != nil {
		t.Fatalf("ADMIT today expected (no check exists): %v", err)
	}
	// Accuracy 0 at floor 0.05 would need all 5.
	if got := types.C1Required(5, types.C1Share(0, 0.05)); got != 5 {
		t.Fatalf("required at accuracy 0 = %d", got)
	}
	if got := types.C1Required(7680, types.C1Share(0.99, 0.05)); got != 384 {
		t.Fatalf("required at floor = %d", got)
	}
}

// A cursor-only command (a Wait that scores nothing, and the host's
// turn-records-read mark, inbox_records.go:1226) admits today and is the
// path a planner check on any cursor advance would also refuse.
func TestPaperContractC1CursorOnlyAdvance(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 3)
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	used := c1PlannerUsed(t, s, cur, true)
	if len(used) != 3 {
		t.Fatalf("used = %d", len(used))
	}
	err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "turn-records-read:run:1", Used: used, Accuracy: 0.5, Floor: 0.05})
	if err == nil {
		t.Fatal("a cursor-only advance over deliveries would be refused by an unscoped check")
	}
	// The same request shape the host's markTurnRecordsRead sends: a cursor
	// alone, command id turn-records-read:<run>:<shown>.
	if _, err := commitInbox(t, s, "turn-records-read:run:1:1", &cur); err != nil {
		t.Fatalf("ADMIT today: %v", err)
	}
	if got, err := s.ReaderCursor(context.Background(), inboxTestOwner, inboxTestComputer, c1Story, c1Story); err != nil || got != 1 {
		t.Fatalf("cursor after the advance = %d, %v; want 1", got, err)
	}
	// Moving it again from the stale value refuses with the store's text.
	_, err = commitInbox(t, s, "turn-records-read:run:2:1", &cur)
	wantStale := "inbox: cursor " + c1Story + " on " + c1Story + " is 1, not 0: " + ErrConcurrentStateChange.Error()
	if !errors.Is(err, ErrConcurrentStateChange) || err.Error() != wantStale {
		t.Fatalf("stale advance: %v, want %q", err, wantStale)
	}
	// And a backward move from the current value refuses as an inbox record.
	back := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 1, Seq: 0}
	_, err = commitInbox(t, s, "turn-records-read:run:3:0", &back)
	wantBack := "inbox: cursor " + c1Story + " on " + c1Story + " may move from 1 only forward through head 1, not to 0: inbox record refused"
	if !errors.Is(err, ErrInboxRefused) || err.Error() != wantBack {
		t.Fatalf("backward advance: %v, want %q", err, wantBack)
	}
}

// A score of an already-governed collision admits today; the planner can
// compute governed from the capture inbox it already can list.
func TestPaperContractC1GovernedCollision(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 2)
	mustCommitInbox(t, s, "c1-first", nil, c1Score("sc-b1", c1Story2, "col-1", "raw:cap-1#b1"))
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	used := c1PlannerUsed(t, s, cur, true)
	if !used[0].Exempt || used[1].Exempt {
		t.Fatalf("planner exemption wrong: %+v", used)
	}
	if _, err := commitInbox(t, s, "c1-second", &cur, c1Score("sc-a1", c1Story, "col-1", "raw:cap-1#b9"), c1Score("sc-a2", c1Story, "col-2", "later:z")); err != nil {
		t.Fatalf("ADMIT today (no governed check): %v", err)
	}
	// Strict close 1 counts col-1 as Used (not exempt).
	strict := c1PlannerUsed(t, s, cur, false)
	if len(strict) != 2 || strict[0].Exempt {
		t.Fatal("strict used wrong")
	}
}

// The governed predicate is the test's, not a production check (none exists
// in the planner). Negative control: a system closure of a collision does not
// govern it, a plain agent score does.
func TestPaperContractC1GovernedControl(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 2)
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	if u := c1PlannerUsed(t, s, cur, true); u[0].Exempt || u[1].Exempt {
		t.Fatalf("nothing scored yet, yet exempt: %+v", u)
	}
	sys := c1Score("sc-sys", "host:delivery", "col-2", "host:settle")
	sys.EmitterKind = types.CommitmentEmitterSystem
	mustCommitInbox(t, s, "c1-sys", nil, sys, c1Score("sc-agent", c1Story2, "col-1", "later:x"))
	if u := c1PlannerUsed(t, s, cur, true); !u[0].Exempt || u[1].Exempt {
		t.Fatalf("system closure governed col-2 or agent score did not govern col-1: %+v", u)
	}
}

// A raw: score of a capture with no body, and one whose capture does not
// match the target collision: both admit today. The planner can see the
// second (collision record), not the first (capture bodies are in platform).
func TestPaperContractC1RawBasisUnverifiable(t *testing.T) {
	s := openTestStore(t)
	c1Setup(t, s, 1)
	cur := types.InboxCursorAdvance{ReaderAgentID: c1Story, Inbox: c1Story, ExpectedSeq: 0, Seq: 1}
	forged := []types.CommitmentRecord{c1Score("sc-ghost", c1Story, "col-1", "raw:cap-ghost#b1")}
	receipt, err := commitInbox(t, s, "c1-ghost", &cur, forged...)
	if err != nil {
		t.Fatalf("ADMIT today (forged raw basis, capture does not exist): %v", err)
	}
	if len(receipt.Records) != 1 {
		t.Fatalf("receipt: %+v", receipt)
	}
	col, _ := s.GetCommitmentRecord(context.Background(), inboxTestOwner, inboxTestComputer, "col-1")
	if col == nil || col.Precommit.Question != "collision:cap-1" {
		t.Fatalf("planner cannot read the collision: %+v", col)
	}
	// The planner's layer: C1CheckRawShare compares the basis capture with the
	// collision's capture, so the forged raw read does not count.
	used := []types.C1Used{{CollisionID: "col-1", Uncertainty: 0.45, Seq: 1, CaptureID: "cap-1"}}
	want := "record cmd: 1 raw reads required, 0 staged; read raw: col-1"
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "cmd", Used: used, RawScored: c1RawScored(forged), RawCaptures: c1RawCaptures(forged), Accuracy: 0.8, Floor: 0.05}); err == nil || err.Error() != want {
		t.Fatalf("forged capture counted or wrong refusal: %v", err)
	}
	// Positive control: the same score naming the collision's own capture counts.
	honest := []types.CommitmentRecord{c1Score("sc-ok", c1Story, "col-1", "raw:cap-1#b1")}
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "cmd", Used: used, RawScored: c1RawScored(honest), RawCaptures: c1RawCaptures(honest), Accuracy: 0.8, Floor: 0.05}); err != nil {
		t.Fatalf("own-capture raw read refused: %v", err)
	}
	// The planner CANNOT detect span or read: a right capture with a nonexistent
	// span counts (span and read ledger live outside the store).
	spanGhost := []types.CommitmentRecord{c1Score("sc-span", c1Story, "col-1", "raw:cap-1#b999")}
	if err := types.C1CheckRawShare(types.C1ShareInput{RecordID: "cmd", Used: used, RawScored: c1RawScored(spanGhost), RawCaptures: c1RawCaptures(spanGhost), Accuracy: 0.8, Floor: 0.05}); err != nil {
		t.Fatalf("span check unexpectedly exists: %v", err)
	}
}
