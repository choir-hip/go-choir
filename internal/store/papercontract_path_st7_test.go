//go:build papercontract

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Paper path ST7+ST17: planner admission in planInboxRecords (SPINE.v2 8.4a,
// 8.5, K11, N5, N6, F2, F3, F4, F7, F8, N13, D4, D13).
//
// Failure list. Each test drives the real path (store.CommitInboxRecords ->
// planInboxCommandBody -> planInboxRecords, or ApplyTextureTurn ->
// planInboxRecords) and asserts TODAY's behaviour. When the station is built
// the assertion of today's behaviour fails and the builder rewrites it to the
// new behaviour. Tests marked GUARD must stay green after the build.
//
//	01: collision precommit capture:<o> -> ledger:capture:<o>, bad Distribution keys / sum
//	    — today: admitted; the shape check reads no precommit body (inbox.go:228-293
//	    validateInboxRecordShape; validProbability inbox.go:213 is used only for
//	    hypotheses, inbox.go:395, :424) — station change: pure check of keys
//	    {adds,repeats,conflicts} and sum 1+-1e-6 in validateInboxRecordShape.
//	02: a foreign sender into ledger:X (F4)
//	    — today: admitted (no ledger: rule; shape only checks distinct desk:subject,
//	    inbox.go:229-231; no ledger class in store) — station change: pure rule in
//	    validateInboxRecordShape: inbox ledger:X needs SenderInbox == X or a system emitter.
//	03: a graphed notice in the same command as the collision
//	    — today: a collision with no graphed in its command is admitted, and a
//	    graphed notice is an opaque notice body that reaches no index (inbox.go:229-293;
//	    management_tasks.go:320 only disposes records sent by management:)
//	    — station change: planner refuses a collision whose capture is not graphed in
//	    the command; graphed is validated by body kind (F2).
//	04: a tree-parent feed from beat:/offbeat:/front: (F2)
//	    — today: REFUSED at inbox.go:200-208 ("must be management's Feed or Decline");
//	    a beat feed without Disposition is admitted but carries no capture and no route
//	    (management_tasks.go:320, :441 never see it) — station change: widen the shape
//	    check by prefix, and check in the planner that the sender is the story's tree parent.
//	05: a story's closing command through the Texture turn commit (texture_turn.go:698),
//	    N scores, cursor advance (F3)
//	    — today: ApplyTextureTurn reaches planInboxRecords but never planManagementTasks
//	    or any share/ledger check; all N scores admitted with 0 raw reads — station change:
//	    every paper admission check moves into planInboxRecords.
//	06: a texture: command short of the raw-read share (K11, N5, N6)
//	    — today: admitted (no check exists) — station change: refuse with
//	    "record %s: %d raw reads required, %d staged; read raw: ...".
//	07: a beat's feed citing collisions is not share-checked (F7)  [GUARD]
//	    — today: a beat's feed with a cursor advance over its deliveries is admitted
//	    — station change: none for the beat; the share check applies to texture: only.
//	08: a delegation answer consumed without its score (ST17, N13)
//	    — today: admitted — station change: refuse "record %s: consuming the answer to
//	    delegation %s needs its score" for an agent command that carries agent records.
//	09: the host's mark-read with no records (F8, N6)  [GUARD]
//	    — today: admitted (inbox.go:652-680 cursor-only advance) — station change: none;
//	    the check must stay exempt by construction.
//	10: a raw score whose basis capture is not the collision's capture (D13, K11)
//	    — today: admitted; no RunReads carrier exists on any request — station change:
//	    ST9 adds the RunReads carrier; the planner refuses a basis capture that is not
//	    in RunReads or is not the collision's capture.

const st7Owner = inboxTestOwner

var (
	st7Capture = "capture:" + st7Owner
	st7Ledger  = "ledger:" + st7Capture
)

// st7CollisionQuestion is the C6 carriage: ForecastKind, CaptureID and Nodes
// have no field on CommitmentPrecommit (types/commitment.go:115), so they ride
// as JSON in Question.
func st7CollisionQuestion(captureID string) string {
	b, _ := json.Marshal(map[string]any{"forecast_kind": "collision", "capture_id": captureID, "nodes": []string{"topic:x"}})
	return string(b)
}

func st7Collision(id, captureID string, dist map[string]float64) types.CommitmentRecord {
	rec := inboxRecord(id, st7Capture, st7Ledger)
	rec.Kind = types.CommitmentKindPrecommit
	rec.Precommit = &types.CommitmentPrecommit{Question: st7CollisionQuestion(captureID), Distribution: dist, Resolver: "consumer"}
	return rec
}

var st7Good = map[string]float64{"adds": 0.5, "repeats": 0.3, "conflicts": 0.2}

var st7Lesson = map[string]any{"kind": "lesson", "text": "t", "about_kind": "read", "effect": map[string]float64{"better": 0.5, "same": 0.3, "worse": 0.2}}

func st7Notice(id, from, to string, body any) types.CommitmentRecord {
	rec := inboxRecord(id, from, to)
	rec.Kind = types.CommitmentKindDirective
	raw, _ := json.Marshal(body)
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: string(raw)}
	return rec
}

func st7Delivery(id, to string, collisions map[string]string, order []string) types.CommitmentRecord {
	var items []map[string]string
	for _, c := range order {
		items = append(items, map[string]string{"collision_id": c, "capture_id": collisions[c]})
	}
	rec := st7Notice(id, "host:delivery", to, map[string]any{"kind": "delivery", "reason": "match", "wake": true, "items": items})
	rec.EmitterKind = types.CommitmentEmitterSystem
	return rec
}

func st7Score(id, from, to, collisionID, basis string) types.CommitmentRecord {
	rec := inboxRecord(id, from, to)
	rec.Kind = types.CommitmentKindResolve
	rec.ParentID = collisionID
	rec.Resolve = &types.CommitmentResolve{Verdict: "adds", EvidenceRefs: []string{basis}}
	return rec
}

func st7Feed(id, from, to string, withDisposition bool, body any) types.CommitmentRecord {
	rec := inboxRecord(id, from, to)
	rec.Kind = types.CommitmentKindDirective
	raw, _ := json.Marshal(body)
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveFeed, Body: string(raw)}
	if withDisposition {
		rec.Disposition = &types.CommitmentDisposition{Kind: types.DispositionFeed, Captures: []string{"cap-1"}}
	}
	return rec
}

// st7CommitAs commits one inbox command under an explicit owner and computer
// (the Texture fixture has its own).
func st7CommitAs(s *Store, owner, computer, cmd string, cursor *types.InboxCursorAdvance, recs ...types.CommitmentRecord) (types.InboxCommitReceipt, error) {
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: cmd, Records: recs, Cursor: cursor}
	digest, err := ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return types.InboxCommitReceipt{}, err
	}
	req.CommandDigest = digest
	return s.CommitInboxRecords(context.Background(), req)
}

func st7MustAs(t *testing.T, s *Store, owner, computer, cmd string, cursor *types.InboxCursorAdvance, recs ...types.CommitmentRecord) types.InboxCommitReceipt {
	t.Helper()
	r, err := st7CommitAs(s, owner, computer, cmd, cursor, recs...)
	if err != nil {
		t.Fatalf("commit %s: %v", cmd, err)
	}
	return r
}

// st7Setup commits n collisions (capture cap-i) and one delivery naming all
// of them to desk, as the owner "owner" under the plain test store.
func st7Setup(t *testing.T, s *Store, owner, computer, capture, desk string, n int) (ids []string, captures map[string]string) {
	t.Helper()
	captures = map[string]string{}
	var recs []types.CommitmentRecord
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("col-%d", i)
		rec := st7Collision(id, fmt.Sprintf("cap-%d", i), st7Good)
		rec.SenderInbox, rec.Inbox, rec.Provenance.AgentID = capture, "ledger:"+capture, capture
		recs = append(recs, rec)
		ids = append(ids, id)
		captures[id] = fmt.Sprintf("cap-%d", i)
	}
	st7MustAs(t, s, owner, computer, "st7-setup-col", nil, recs...)
	st7MustAs(t, s, owner, computer, "st7-setup-del", nil, st7Delivery("delivery:t1:"+desk, desk, captures, ids))
	return ids, captures
}

// 01: collision Distribution keys and sum.
// today: validateInboxRecordShape (inbox.go:228) never reads rec.Precommit; the
// only call to validProbability (inbox.go:213) is on hypotheses (inbox.go:395,
// :424). Driven through CommitInboxRecords -> planInboxRecords.
func TestPaperPathST7_01_collision_distribution(t *testing.T) {
	s := openTestStore(t)
	bad := map[string]map[string]float64{
		"sum-low":     {"adds": 0.2},
		"sum-high":    {"adds": 0.9, "repeats": 0.9, "conflicts": 0.9},
		"wrong-keys":  {"x": 0.5, "y": 0.5},
		"negative":    {"adds": 1.5, "repeats": -0.5, "conflicts": 0},
		"missing-key": {"adds": 0.5, "repeats": 0.5},
		"extra-key":   {"adds": 0.4, "repeats": 0.3, "conflicts": 0.2, "other": 0.1},
		"empty":       {},
		"outside-tol": {"adds": 0.5, "repeats": 0.3, "conflicts": 0.2000011},
	}
	for name, dist := range bad {
		rec := st7Collision("st7-01-"+name, "cap-"+name, dist)
		// TODAY: every one is admitted (STATION: each refuses with ErrInboxRefused).
		receipt, err := commitInbox(t, s, "st7-01-"+name, nil, rec)
		if err != nil {
			t.Fatalf("%s: today's planner refused (the station may have landed): %v", name, err)
		}
		if len(receipt.Records) != 1 || receipt.Records[0].Inbox != st7Ledger {
			t.Fatalf("%s: receipt %+v", name, receipt)
		}
	}
	// Positive controls that must stay admitted after the station: the good
	// distribution, and one inside the 1e-6 tolerance.
	mustCommitInbox(t, s, "st7-01-good", nil, st7Collision("st7-01-good", "cap-good", st7Good))
	mustCommitInbox(t, s, "st7-01-tol", nil, st7Collision("st7-01-tol", "cap-tol", map[string]float64{"adds": 0.5, "repeats": 0.3, "conflicts": 0.2000005}))
	// How a pure shape check would identify a collision: there is no ForecastKind
	// field on the precommit or the record (FINDING in PATH-ST7.md), so it can
	// key only on the inbox prefix or parse Question.
	if _, ok := reflect.TypeOf(types.CommitmentPrecommit{}).FieldByName("ForecastKind"); ok {
		t.Fatal("ForecastKind exists on CommitmentPrecommit: rewrite this test to key the check on it")
	}
	if _, ok := reflect.TypeOf(types.CommitmentRecord{}).FieldByName("ForecastKind"); ok {
		t.Fatal("ForecastKind exists on CommitmentRecord: rewrite this test to key the check on it")
	}
}

// 02: F4, a foreign sender into ledger:X.
func TestPaperPathST7_02_foreign_sender_into_ledger(t *testing.T) {
	s := openTestStore(t)
	// TODAY admitted: texture:other writes into the capture desk's ledger.
	foreign := st7Collision("st7-02-foreign", "cap-1", st7Good)
	foreign.SenderInbox, foreign.Provenance.AgentID = "texture:other", "texture:other"
	if _, err := commitInbox(t, s, "st7-02-foreign", nil, foreign); err != nil {
		t.Fatalf("foreign sender into ledger: refused today? %v", err)
	}
	// A foreign non-collision record is admitted the same way.
	note := st7Notice("st7-02-note", "beat:world", st7Ledger, st7Lesson)
	if _, err := commitInbox(t, s, "st7-02-note", nil, note); err != nil {
		t.Fatalf("foreign notice into ledger: refused today? %v", err)
	}
	// A foreign sender into another desk's own ledger.
	other := st7Notice("st7-02-other", "texture:b", "ledger:texture:a", map[string]any{"kind": "trust", "truster": "texture:b", "trustee": "capture:o", "claim_kind": "collision"})
	if _, err := commitInbox(t, s, "st7-02-other", nil, other); err != nil {
		t.Fatalf("texture:b into ledger:texture:a refused today? %v", err)
	}
	// Controls that must stay admitted: the owner of the ledger, and a system
	// emitter (host:settle).
	own := st7Notice("st7-02-own", "texture:a", "ledger:texture:a", st7Lesson)
	mustCommitInbox(t, s, "st7-02-own", nil, own)
	host := st7Notice("st7-02-host", "host:settle", "ledger:texture:a", map[string]any{"kind": "delivery", "reason": "tree", "wake": false, "items": []any{map[string]any{"doc": "d1"}}})
	host.EmitterKind = types.CommitmentEmitterSystem
	mustCommitInbox(t, s, "st7-02-host", nil, host)
	// The ledger class is registered in agentcore/address_resolver.go, not in the
	// store: the store sees only strings, so F4's pure check is the right place
	// (a resolver class cannot gate a commit the store plans).
	for _, dir := range []string{"ledger:"} {
		if validInboxID(dir) {
			t.Fatalf("%q alone must not be a valid inbox id", dir)
		}
	}
}

// 03: a graphed notice in the same command as the collision.
func TestPaperPathST7_03_graphed_in_same_command(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// TODAY: a collision whose capture is graphed nowhere is admitted.
	if _, err := commitInbox(t, s, "st7-03-nograph", nil, st7Collision("st7-03-c0", "cap-ungraphed", st7Good)); err != nil {
		t.Fatalf("collision without graphed refused today? %v", err)
	}
	// A graphed notice (body kind graphed, F2: no Disposition) to source:<src>.
	graphed := st7Notice("st7-03-g1", st7Capture, "source:rss-a", map[string]any{
		"kind": "graphed", "captures": []string{"cap-1"}, "change": map[string]any{"event_id": "e1", "entity_keys": []string{"entity:acme"}}})
	col := st7Collision("st7-03-c1", "cap-1", st7Good)
	receipt, err := commitInbox(t, s, "st7-03-both", nil, graphed, col)
	if err != nil {
		t.Fatalf("graphed + collision in one command refused today? %v", err)
	}
	if len(receipt.Records) != 2 {
		t.Fatalf("receipt %+v", receipt)
	}
	// TODAY the graphed body is opaque: no capture disposition is recorded for
	// cap-1 (dispose runs only for management: senders, management_tasks.go:320).
	if d, found, err := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-1"); err != nil || found {
		t.Fatalf("graphed reached the disposition index: %+v found=%v err=%v", d, found, err)
	}
	// ST1 flip: a graphed body with no capture is refused by its shape. It may
	// still come from any sender and name a capture that is not the
	// collision's (those are ST7's checks).
	bad := st7Notice("st7-03-g2", "texture:other", "source:rss-a", map[string]any{"kind": "graphed", "captures": []string{}})
	if _, err := commitInbox(t, s, "st7-03-bad", nil, bad); !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "at least one capture") {
		t.Fatalf("malformed graphed body: %v", err)
	}
	foreign := st7Notice("st7-03-g2b", "texture:other", "source:rss-a", map[string]any{"kind": "graphed", "captures": []string{"cap-77"}})
	if _, err := commitInbox(t, s, "st7-03-foreign", nil, foreign); err != nil {
		t.Fatalf("well-formed graphed from a foreign sender refused today? %v", err)
	}
	// A graphed notice is not a Disposition: attaching one is refused today by
	// the shape check (inbox.go:200-208), the F2 reason the body carries none.
	withDisp := st7Notice("st7-03-g3", st7Capture, "source:rss-a", map[string]any{"kind": "graphed", "captures": []string{"cap-9"}})
	withDisp.Disposition = &types.CommitmentDisposition{Kind: "graphed", Captures: []string{"cap-9"}}
	_, err = commitInbox(t, s, "st7-03-disp", nil, withDisp)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "must be management's Feed or Decline") {
		t.Fatalf("graphed with Disposition: %v", err)
	}
}

// 04: F2, a tree-parent feed from beat:/offbeat:/front:.
func TestPaperPathST7_04_tree_parent_feed(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const want = "inbox: disposition st7-04-%s must be management's Feed or Decline: feeding captures to texture:<doc> or declining them to source:<id>: inbox record refused"
	for i, from := range []string{"beat:world", "offbeat:front:" + st7Owner, "front:" + st7Owner, "beat:world.tech-ai"} {
		id := fmt.Sprintf("st7-04-%d", i)
		rec := st7Feed(id, from, "texture:s1", true, map[string]any{"collision_ids": []string{"col-1"}})
		_, err := commitInbox(t, s, id, nil, rec)
		// TODAY refused at inbox.go:200-208 (IsAdmitterInbox, grants.go:584).
		if !errors.Is(err, ErrInboxRefused) || err.Error() != fmt.Sprintf(want, fmt.Sprint(i)) {
			t.Fatalf("%s feed with Disposition: %v", from, err)
		}
	}
	// Control that must stay admitted: management's own feed.
	mgmt := deskmanifest.AdmitterInbox(inboxTestOwner)
	mustCommitInbox(t, s, "st7-04-mgmt", nil, st7Feed("st7-04-mgmt", mgmt, "texture:s1", true, "x"))
	if d, found, err := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "cap-1"); err != nil || !found || d.Inbox != "texture:s1" {
		t.Fatalf("management feed disposition = %+v found=%v err=%v", d, found, err)
	}
	// TODAY a beat's feed WITHOUT a Disposition is admitted (a directive feed
	// needs only a body, inbox.go:262-268), but it names no capture and no route:
	// CollisionIDs has no field and CaptureDisposition gets nothing.
	if _, err := commitInbox(t, s, "st7-04-nodisp", nil, st7Feed("st7-04-nodisp", "beat:world", "texture:s2", false, map[string]any{"collision_ids": []string{"col-9"}})); err != nil {
		t.Fatalf("beat feed without Disposition refused today? %v", err)
	}
	if _, found, _ := s.CaptureDispositionOf(ctx, inboxTestOwner, inboxTestComputer, "col-9"); found {
		t.Fatal("a route was recorded from a beat feed")
	}
	if _, ok := reflect.TypeOf(types.CommitmentDisposition{}).FieldByName("CollisionIDs"); ok {
		t.Fatal("CommitmentDisposition.CollisionIDs exists: rewrite this test")
	}
	// The sender need not be a story's parent for ANY sender with a body, even a
	// non-tree desk, so long as no Disposition is attached.
	if _, err := commitInbox(t, s, "st7-04-stranger", nil, st7Feed("st7-04-stranger", "texture:stranger", "texture:s2", false, "x")); err != nil {
		t.Fatalf("stranger feed without Disposition refused today? %v", err)
	}
}

// 05: F3, a story's closing command through the Texture turn commit path.
func TestPaperPathST7_05_texture_turn_closing_command(t *testing.T) {
	s, start, caller, _ := setupLifecycleTextureTargetFixture(t)
	ctx := context.Background()
	owner, computer := start.OwnerID, start.ComputerID
	story := start.Agent.AgentID
	capture := "capture:" + owner
	ids, _ := st7Setup(t, s, owner, computer, capture, story, 5)

	req := textureTurnBaseRequest(t, s, start, caller, types.TextureTurnWait)
	req.CommandID = "st7-05-close"
	for i, id := range ids {
		req.InboxRecords = append(req.InboxRecords, st7Score(fmt.Sprintf("cell-1:score:%d", i), story, capture, id, "later:x"))
	}
	req.InboxCursor = &types.InboxCursorAdvance{ReaderAgentID: story, Inbox: story, ExpectedSeq: 0, Seq: 1}
	setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
	result, err := s.ApplyTextureTurn(ctx, req)
	// TODAY: admitted, 5 scores, 0 raw reads. texture_turn.go:698 calls
	// planInboxRecords; nothing there counts raw reads, checks ledger senders or
	// ties a score to its collision's capture.
	if err != nil {
		t.Fatalf("closing command through the turn commit refused today? %v", err)
	}
	if got := result.TextureTurn.InboxRecords; len(got) != 5 || result.TextureTurn.InboxCursor == nil || result.TextureTurn.InboxCursor.Seq != 1 {
		t.Fatalf("turn receipt = %+v cursor %+v", got, result.TextureTurn.InboxCursor)
	}
	if head, _ := s.InboxHead(ctx, owner, computer, capture); head != 5 {
		t.Fatalf("capture head = %d, want 5", head)
	}
	// F3, the structural fact: planInboxRecords is the one function both commit
	// paths reach; planManagementTasks (task rows, dispositions, the feed sender
	// check at management_tasks.go:320 and :441) is reached only through
	// planInboxCommandBody, never from texture_turn.go.
	turnSrc, err := os.ReadFile("texture_turn.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(turnSrc), "s.planInboxRecords(") || strings.Contains(string(turnSrc), "planManagementTasks(") ||
		strings.Contains(string(turnSrc), "planInboxCommand(") || strings.Contains(string(turnSrc), "planInboxCommandBody(") {
		t.Fatal("texture_turn.go no longer reaches the inbox only through planInboxRecords")
	}
	inboxSrc, err := os.ReadFile("inbox.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(inboxSrc), "s.planManagementTasks(") != 1 {
		t.Fatal("planManagementTasks is called from other than planInboxCommandBody")
	}
	// A feed whose sender the management-only planner would police is not
	// policed on the turn path at all: it reaches planInboxRecords alone, where
	// the shape check (not the task planner) is the only guard.
	req2 := textureTurnBaseRequest(t, s, start, caller, types.TextureTurnWait)
	req2.CommandID = "st7-05-feed"
	req2.InboxRecords = []types.CommitmentRecord{st7Feed("cell-2:feed:1", story, "texture:other", true, "x")}
	setTextureTurnDigest(t, &req2, TextureSourceGraphWriteSet{})
	if _, err := s.ApplyTextureTurn(ctx, req2); !errors.Is(err, ErrInboxRefused) {
		t.Fatalf("a texture sender's feed disposition through the turn path = %v, want the shape refusal", err)
	}
}

// 06: a texture: command short of the raw-read share.
func TestPaperPathST7_06_short_of_raw_share(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const story = "texture:doc-a"
	ids, _ := st7Setup(t, s, inboxTestOwner, inboxTestComputer, st7Capture, story, 5)
	cur := &types.InboxCursorAdvance{ReaderAgentID: story, Inbox: story, ExpectedSeq: 0, Seq: 1}
	var recs []types.CommitmentRecord
	for i, id := range ids {
		recs = append(recs, st7Score(fmt.Sprintf("st7-06-s%d", i), story, st7Capture, id, "later:x"))
	}
	// TODAY admitted: 5 collisions used, 0 raw staged. With no Trust record the
	// share is 1 (read everything raw) and the station refuses with K11's text:
	//   record <id>: 5 raw reads required, 0 staged; read raw: col-1, ...
	receipt, err := commitInbox(t, s, "st7-06-short", cur, recs...)
	if err != nil {
		t.Fatalf("short-of-share command refused today? %v", err)
	}
	if len(receipt.Records) != 5 {
		t.Fatalf("receipt %+v", receipt)
	}
	if c, _ := s.ReaderCursor(ctx, inboxTestOwner, inboxTestComputer, story, story); c != 1 {
		t.Fatalf("cursor = %d", c)
	}
	// The data the planner needs is in the store inside the transaction: the
	// desk's own inbox (cursor, head] and the collisions it names.
	got, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, story, 0, 1)
	if err != nil || len(got) != 1 || got[0].Directive == nil {
		t.Fatalf("delivery readable: %+v %v", got, err)
	}
	col, err := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, "col-1")
	if err != nil || col == nil || !strings.Contains(col.Precommit.Question, "cap-1") {
		t.Fatalf("collision readable: %+v %v", col, err)
	}
}

// 07: F7, a beat's feed citing collisions is not share-checked.  [GUARD]
func TestPaperPathST7_07_beat_feed_not_share_checked(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const beat = "beat:world"
	st7Setup(t, s, inboxTestOwner, inboxTestComputer, st7Capture, beat, 5)
	cur := &types.InboxCursorAdvance{ReaderAgentID: beat, Inbox: beat, ExpectedSeq: 0, Seq: 1}
	// Without a Disposition (today's only way past inbox.go:200-208) the feed
	// cites all 5 collisions in its body and reads none of them raw.
	feed := st7Feed("st7-07-feed", beat, "texture:s1", false, map[string]any{"collision_ids": []string{"col-1", "col-2", "col-3", "col-4", "col-5"}})
	if _, err := commitInbox(t, s, "st7-07", cur, feed); err != nil {
		t.Fatalf("beat feed with a cursor advance refused today? %v", err)
	}
	if c, _ := s.ReaderCursor(ctx, inboxTestOwner, inboxTestComputer, beat, beat); c != 1 {
		t.Fatalf("beat cursor = %d", c)
	}
	// GUARD: after ST7 this exact command (sender beat:, citing 5, 0 raw) must
	// still be admitted; the builder keeps this assertion and ADDS the route
	// assertion (CaptureDisposition.Routes) and the tree-parent check. Today
	// there is nothing to exempt: no share check exists for any sender.
}

// 08: ST17 / N13, a delegation answer consumed without its score.
func TestPaperPathST7_08_delegation_answer_consumed_unscored(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const story, research = "texture:doc-a", "research:doc-a"
	// The delegation: a Cast with its forecast (the Cast's hypothesis), then the
	// delegate's final Report to the delegator's inbox.
	cast := inboxCast("st7-08-cast", story, research, types.CommitmentCast{Hypotheses: []types.CastHypothesis{hyp("chips shipped", 0.6)}})
	mustCommitInbox(t, s, "st7-08-cast", nil, cast)
	report := inboxReport("st7-08-report", research, story, true, types.CommitmentReport{Claims: []types.ReportClaim{{Text: "it shipped"}}, StopReason: "completed"})
	mustCommitInbox(t, s, "st7-08-report", &types.InboxCursorAdvance{ReaderAgentID: research, Inbox: research, ExpectedSeq: 0, Seq: 1}, report)
	// The planner can find the open delegation without any new index: the
	// answer is a final Report in (cursor, head] of the delegator's own inbox,
	// and the conversation names its caster.
	recs, err := s.ListInboxRecords(ctx, inboxTestOwner, inboxTestComputer, story, 0, 1)
	if err != nil || len(recs) != 1 || !recs[0].Final || recs[0].SenderInbox != research {
		t.Fatalf("answer in the delegator's inbox: %+v %v", recs, err)
	}
	// The delegator's agent command: an agent-emitted record plus a cursor
	// advance past the Report, staging NO score of the delegation.
	note := st7Notice("st7-08-note", story, deskmanifest.AdmitterInbox(inboxTestOwner), map[string]any{"kind": "fyi"})
	cur := &types.InboxCursorAdvance{ReaderAgentID: story, Inbox: story, ExpectedSeq: 0, Seq: 1}
	// TODAY admitted. STATION ST17 refuses with
	//   record st7-08-note: consuming the answer to delegation st7-08-cast needs its score
	// (the id the refusal names is the builder's choice of record).
	receipt, err := commitInbox(t, s, "st7-08-consume", cur, note)
	if err != nil {
		t.Fatalf("consuming the answer without a score refused today? %v", err)
	}
	if len(receipt.Records) != 1 {
		t.Fatalf("receipt %+v", receipt)
	}
	if c, _ := s.ReaderCursor(ctx, inboxTestOwner, inboxTestComputer, story, story); c != 1 {
		t.Fatalf("cursor = %d", c)
	}
	// What the station must also be able to see: no record links the delegation
	// forecast to its Cast except the Cast's own hypotheses, and a score of it
	// (basis answer:<report id>) has no field for that basis but EvidenceRefs.
	if _, ok := reflect.TypeOf(types.CommitmentRecord{}).FieldByName("ForecastKind"); ok {
		t.Fatal("ForecastKind now exists: rewrite this test")
	}
}

// 09: F8, the host's mark-read with no records.  [GUARD]
func TestPaperPathST7_09_host_mark_read(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const story, research = "texture:doc-a", "research:doc-a"
	st7Setup(t, s, inboxTestOwner, inboxTestComputer, st7Capture, story, 3)
	mustCommitInbox(t, s, "st7-09-cast", nil, inboxCast("st7-09-cast", story, research, types.CommitmentCast{Hypotheses: []types.CastHypothesis{hyp("h", 0.5)}}))
	mustCommitInbox(t, s, "st7-09-report", &types.InboxCursorAdvance{ReaderAgentID: research, Inbox: research, ExpectedSeq: 0, Seq: 1}, inboxReport("st7-09-report", research, story, true, types.CommitmentReport{Claims: []types.ReportClaim{{Text: "x"}}, StopReason: "completed"}))
	head, err := s.InboxHead(ctx, inboxTestOwner, inboxTestComputer, story)
	if err != nil || head != 2 {
		t.Fatalf("head = %d, %v", head, err)
	}
	// The request shape markTurnRecordsRead sends (agentcore/inbox_records.go:1226):
	// a cursor alone, command id turn-records-read:<run>:<shown>, no records,
	// over an unscored delegation answer AND 3 uncited deliveries.
	cur := &types.InboxCursorAdvance{ReaderAgentID: story, Inbox: story, ExpectedSeq: 0, Seq: 2}
	receipt, err := commitInbox(t, s, "turn-records-read:run-1:2", cur)
	if err != nil {
		t.Fatalf("mark-read refused today? %v", err)
	}
	if len(receipt.Records) != 0 || receipt.Cursor == nil || receipt.Cursor.Seq != 2 {
		t.Fatalf("receipt %+v", receipt)
	}
	if c, _ := s.ReaderCursor(ctx, inboxTestOwner, inboxTestComputer, story, story); c != 2 {
		t.Fatalf("cursor = %d", c)
	}
	// GUARD: this command carries no records, so neither ST17 (agent-emitted
	// records only) nor the share check (citation only) can apply. It must stay
	// admitted after the build; a builder who keys the check on the cursor alone
	// wedges every desk whose turn ended without scoring.
}

// 10: D13 / K11, a raw score whose basis capture is not the collision's capture.
func TestPaperPathST7_10_raw_basis_capture_mismatch(t *testing.T) {
	s := openTestStore(t)
	const story = "texture:doc-a"
	st7Setup(t, s, inboxTestOwner, inboxTestComputer, st7Capture, story, 1)
	cur := &types.InboxCursorAdvance{ReaderAgentID: story, Inbox: story, ExpectedSeq: 0, Seq: 1}
	// col-1 is about cap-1; the score's raw basis names cap-2 (a capture the run
	// may never have read, and not the collision's).
	mismatch := st7Score("st7-10-mismatch", story, st7Capture, "col-1", "raw:cap-2")
	// TODAY admitted. STATION refuses: the basis capture is not the collision's
	// capture, and (with the RunReads carrier) not in RunReads.
	if _, err := commitInbox(t, s, "st7-10", cur, mismatch); err != nil {
		t.Fatalf("raw basis mismatch refused today? %v", err)
	}
	// A raw basis naming a capture that exists nowhere is admitted too.
	if _, err := commitInbox(t, s, "st7-10-ghost", nil, st7Score("st7-10-ghost", story, st7Capture, "col-1", "raw:cap-ghost")); err != nil {
		t.Fatalf("ghost raw basis refused today? %v", err)
	}
	// The carrier for RunReads (K11, ST9) is absent from both commit requests.
	for _, typ := range []reflect.Type{reflect.TypeOf(types.CommitInboxRecordsRequest{}), reflect.TypeOf(types.ApplyTextureTurnRequest{})} {
		if _, ok := typ.FieldByName("RunReads"); ok {
			t.Fatalf("%s.RunReads exists: rewrite this test to stage a run that did not read cap-2", typ.Name())
		}
	}
	// The collision's capture is recoverable by the planner from the committed
	// collision record (Question JSON today), so the comparison is possible
	// inside the transaction without RunReads.
	col, err := s.GetCommitmentRecord(context.Background(), inboxTestOwner, inboxTestComputer, "col-1")
	if err != nil || col == nil {
		t.Fatalf("collision: %v %v", col, err)
	}
	var q struct {
		CaptureID string `json:"capture_id"`
	}
	if json.Unmarshal([]byte(col.Precommit.Question), &q) != nil || q.CaptureID != "cap-1" {
		t.Fatalf("collision capture = %q", q.CaptureID)
	}
}
