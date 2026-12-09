//go:build papercontract

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Cluster C3 (tree): what the existing store and planner do with the records
// SPINE 1, 8.4, 9 and 11 propose. Every assertion states TODAY's behaviour; a
// refusal asserted here is the seam, not a defect of the test.

func c3Refusal(t *testing.T, s *Store, cmd string, records ...types.CommitmentRecord) string {
	t.Helper()
	_, err := commitInbox(t, s, cmd, nil, records...)
	if !errors.Is(err, ErrInboxRefused) {
		t.Fatalf("%s: want ErrInboxRefused, got %v", cmd, err)
	}
	t.Logf("REFUSAL %s: %v", cmd, err)
	return err.Error()
}

func c3JSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A cast to texture:new from a beat, an offbeat or the front, carrying
// OpenSpec in Directive.Body (the only free-text field a cast has).
func TestPaperContractC3CastToStoryNewFromTreeDesk(t *testing.T) {
	s := openTestStore(t)
	spec := types.OpenSpec{CollisionIDs: []string{"coll-1"}, ChildForecast: "child:new"}
	for i, sender := range []string{"beat:world", "offbeat:beat:world", "front:" + storyOwner} {
		rec := openingCast("c3-open-" + string(rune('a'+i)))
		rec.SenderInbox = sender
		rec.Directive.Body = c3JSON(t, spec)
		msg := c3Refusal(t, s, "c3-open-cmd-"+string(rune('a'+i)), rec)
		want := "only a Cast from management:" + storyOwner + " opens a story at texture:new"
		if !strings.Contains(msg, want) {
			t.Fatalf("refusal %q lacks %q", msg, want)
		}
	}
	// The same record from management is admitted, and OpenSpec survives in
	// Directive.Body, but nothing reads it: no parent ref, no tree row.
	rec := openingCast("c3-open-mgmt")
	rec.Directive.Body = c3JSON(t, spec)
	receipt := mustCommitInbox(t, s, "c3-open-mgmt-cmd", nil, rec)
	row := receipt.Records[0]
	if !row.OpenedStory {
		t.Fatalf("management open = %+v", row)
	}
	stored, err := s.ListInboxRecords(context.Background(), storyOwner, storyComputer, row.Inbox, 0, 0)
	if err != nil || len(stored) != 1 || stored[0].Directive.Body != rec.Directive.Body {
		t.Fatalf("stored = %+v, %v; want Directive.Body carried verbatim", stored, err)
	}
	doc, err := s.GetLifecycleDocument(context.Background(), storyOwner, storyComputer, strings.TrimPrefix(row.Inbox, "texture:"))
	if err != nil {
		t.Fatal(err)
	}
	traj, err := s.GetLifecycleTrajectory(context.Background(), storyOwner, storyComputer, doc.TrajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := traj.SubjectRefs["parent"]; has {
		t.Fatalf("subject refs %+v already carry a parent", traj.SubjectRefs)
	}
	// Inert as to the tree: the command wrote exactly one commitment record
	// (the cast), none for a collision, a child forecast or a route.
	all, err := s.ListCommitmentRecords(context.Background(), storyOwner, storyComputer, "", 100)
	if err != nil || len(all) != 1 || all[0].RecordID != rec.RecordID {
		t.Fatalf("records after the open = %d (%v), want only the cast", len(all), err)
	}
	// CHANGED-FACT: Body is not read by nothing. Directive.Body has generic
	// readers (agentcore/desk_cast_judge.go:395-397 uses it as the objective
	// when Objective is empty). The cast here sets Objective, so the OpenSpec
	// JSON is not the objective the judge would score.
	if stored[0].Directive.Objective == "" || stored[0].Directive.Objective == stored[0].Directive.Body {
		t.Fatalf("objective %q must be set apart from the OpenSpec body", stored[0].Directive.Objective)
	}
}

// A cast to beat:new is not intercepted: the planner matches only
// texture:new, so it is stored as a plain record in an inbox named beat:new.
func TestPaperContractC3CastToBeatNewIsAPlainRecord(t *testing.T) {
	s := openTestStore(t)
	open := types.OpenSpec{Slug: "tech-ai", Name: "Tech and AI", TopicKeys: []string{"topic:ai"}, SeedStories: []string{"texture:s1", "texture:s2", "texture:s3"}}
	rec := inboxCast("c3-beat-open", "beat:world", "beat:new", types.CommitmentCast{})
	rec.Directive.Body = c3JSON(t, open)
	receipt := mustCommitInbox(t, s, "c3-beat-open-cmd", nil, rec)
	row := receipt.Records[0]
	if row.Inbox != "beat:new" || row.OpenedStory || row.WakeID == "" {
		t.Fatalf("beat:new row = %+v; want a plain stored record in the literal inbox beat:new, which wakes", row)
	}
}

// reparent, retire, route and the rest of SPINE 1's new subtypes.
func TestPaperContractC3NewSubtypesAreRefused(t *testing.T) {
	s := openTestStore(t)
	cases := []struct {
		subtype, from, to, body string
	}{
		{"reparent", "beat:world", "texture:s1", c3JSON(t, types.ReparentBody{From: "offbeat:beat:world", To: "beat:world.tech-ai"})},
		{"retire", "beat:world", "texture:s1", `{"why":"quiet"}`},
		{"route", "beat:world", "texture:s1", c3JSON(t, types.RouteBody{CollisionIDs: []string{"c1"}, Disposition: &types.CommitmentDisposition{Kind: "routed", Captures: []string{"cap-1"}}})},
	}
	for _, c := range cases {
		rec := inboxRecord("c3-"+c.subtype, c.from, c.to)
		rec.Kind = types.CommitmentKindDirective
		rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveSubtype(c.subtype), Body: c.body, TargetRef: c.to}
		if types.IsValidDirectiveSubtype(rec.Directive.Subtype) {
			t.Fatalf("%s is already a valid subtype", c.subtype)
		}
		msg := c3Refusal(t, s, "c3-sub-"+c.subtype, rec)
		if want := "inbox: directive record c3-" + c.subtype + " requires a valid subtype: inbox record refused"; msg != want {
			t.Fatalf("%s refusal = %q, want %q", c.subtype, msg, want)
		}
	}
}

// A route spelled as the existing Feed: from the story's parent beat it is
// refused at the shape check; from management it is admitted, and the capture
// index holds one value, so a second route replaces the first.
func TestPaperContractC3RouteAsFeedAndSingleValuedIndex(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	feed := func(id, from, to, capture string) types.CommitmentRecord {
		rec := inboxRecord(id, from, to)
		rec.Kind = types.CommitmentKindDirective
		rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveFeed, Body: "routed collision"}
		rec.Disposition = &types.CommitmentDisposition{Kind: types.DispositionFeed, Captures: []string{capture}}
		return rec
	}
	msg := c3Refusal(t, s, "c3-feed-beat", feed("c3-feed-b", "beat:world", "texture:s1", "cap-1"))
	if !strings.Contains(msg, "must be management's Feed or Decline") {
		t.Fatalf("beat feed refusal = %q", msg)
	}
	mustCommitInbox(t, s, "c3-feed-m1", nil, feed("c3-feed-m1", storyManagement(), "texture:s1", "cap-1"))
	mustCommitInbox(t, s, "c3-feed-m2", nil, feed("c3-feed-m2", storyManagement(), "texture:s2", "cap-1"))
	d, found, err := s.CaptureDispositionOf(ctx, storyOwner, storyComputer, "cap-1")
	if err != nil || !found {
		t.Fatalf("disposition = %+v, %v, %v", d, found, err)
	}
	if d.Inbox != "texture:s2" || len(d.Overrides) != 1 || d.Overrides[0].Kind != types.DispositionFeed {
		t.Fatalf("disposition = %+v; want one value (texture:s2) with the first feed kept as an override", d)
	}
	t.Logf("single-valued: %+v", d)
}

// CaptureDisposition.Routes: an object with the proposed field read and
// rewritten by today's struct (the rollback path) loses it silently.
func TestPaperContractC3RoutesDroppedByTodaysStruct(t *testing.T) {
	proposed := types.CaptureDispositionWithRoutes{
		CaptureDisposition: types.CaptureDisposition{CaptureID: "cap-1", Kind: types.DispositionFeed, Inbox: "texture:s1"},
		Routes:             []types.CaptureRoute{{Story: "texture:s1", CollisionID: "c1", RecordID: "r1", Sender: "beat:world"}, {Story: "texture:s2", CollisionID: "c2", RecordID: "r2", Sender: "beat:other"}},
	}
	var old types.CaptureDisposition
	if err := json.Unmarshal([]byte(c3JSON(t, proposed)), &old); err != nil {
		t.Fatalf("today's struct refuses the extra field: %v", err)
	}
	if strings.Contains(c3JSON(t, old), "routes") {
		t.Fatal("today's struct kept routes")
	}
	// The store's rewrite: a feed through the planner loads the capture's
	// index object with today's struct and writes it back. Seed the object with
	// the proposed Routes on disk, then let a second feed rewrite it.
	s := openTestStore(t)
	ctx := context.Background()
	feed := func(id, to string) types.CommitmentRecord {
		rec := inboxRecord(id, storyManagement(), to)
		rec.Kind = types.CommitmentKindDirective
		rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveFeed, Body: "routed"}
		rec.Disposition = &types.CommitmentDisposition{Kind: types.DispositionFeed, Captures: []string{"cap-1"}}
		return rec
	}
	mustCommitInbox(t, s, "c3-routes-m1", nil, feed("c3-routes-m1", "texture:s1"))
	prior, err := s.lifecycleGetObject(ctx, ogKindCaptureDisposition, storyOwner, storyComputer, "cap-1")
	if err != nil {
		t.Fatal(err)
	}
	var disp types.CaptureDisposition
	if err := json.Unmarshal(prior.Body, &disp); err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(prior.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	seeded, err := lifecycleObject(ogKindCaptureDisposition, storyOwner, storyComputer, "cap-1",
		types.CaptureDispositionWithRoutes{CaptureDisposition: disp, Routes: proposed.Routes}, meta, prior.CreatedAt, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: prior.CanonicalID, Exists: true, ExpectedContentHash: prior.ContentHash}}, objectgraph.Batch{Objects: []objectgraph.Object{seeded}}); err != nil {
		t.Fatalf("seed routes: %v", err)
	}
	if got, _ := s.lifecycleGetObject(ctx, ogKindCaptureDisposition, storyOwner, storyComputer, "cap-1"); !strings.Contains(string(got.Body), `"routes":`) {
		t.Fatalf("positive control: seeded body lacks routes: %s", got.Body)
	}
	mustCommitInbox(t, s, "c3-routes-m2", nil, feed("c3-routes-m2", "texture:s2"))
	after, err := s.lifecycleGetObject(ctx, ogKindCaptureDisposition, storyOwner, storyComputer, "cap-1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after.Body), `"routes":`) || !strings.Contains(string(after.Body), "texture:s2") {
		t.Fatalf("store rewrite kept routes or did not rewrite: %s", after.Body)
	}
}

// A retire carries its forecast (SPINE 11 R6). The forecast alone is
// admitted and, to a ledger: inbox, WAKES today. The retire directive is
// refused, and refuses the forecast with it.
func TestPaperContractC3RetireWithForecast(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	forecast := func(id string) types.CommitmentRecord {
		rec := inboxRecord(id, "beat:world", "ledger:beat:world")
		rec.Kind = types.CommitmentKindPrecommit
		rec.Precommit = &types.CommitmentPrecommit{Question: "will texture:s1 resurface within 7d", Distribution: map[string]float64{"quiet": 0.8, "resurfaces": 0.2}, Resolver: "host:settle"}
		return rec
	}
	retire := inboxRecord("c3-retire", "beat:world", "texture:s1")
	retire.Kind = types.CommitmentKindDirective
	retire.Directive = &types.CommitmentDirective{Subtype: "retire", Body: `{"why":"quiet"}`, TargetRef: "texture:s1"}
	msg := c3Refusal(t, s, "c3-retire-cmd", retire, forecast("c3-retire-fc"))
	if want := "inbox: directive record c3-retire requires a valid subtype: inbox record refused"; msg != want {
		t.Fatalf("combined retire+forecast refusal = %q, want %q", msg, want)
	}
	if head, _ := s.InboxHead(ctx, storyOwner, storyComputer, "ledger:beat:world"); head != 0 {
		t.Fatalf("refused command left %d records in the ledger", head)
	}
	receipt := mustCommitInbox(t, s, "c3-retire-fc-alone", nil, forecast("c3-retire-fc"))
	if receipt.Records[0].WakeID == "" {
		t.Fatal("forecast to ledger: did not wake; SPINE 3.1 DIFFERS note would be moot")
	}
	t.Logf("a precommit to ledger:beat:world wakes today: wake id %q", receipt.Records[0].WakeID)
}

// Route admission "the collision was delivered to this desk": there is no
// delivery body, and a system notice from host:delivery cannot wake (the
// system list is closed). The check itself is implementable from the inbox
// reader the planner already has.
func TestPaperContractC3DeliveredToThisDesk(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := types.Delivery{Reason: "match", Wake: true, Items: []types.DeliveryItem{{CollisionID: "coll-1", CaptureID: "cap-1"}}}
	rec := inboxRecord("delivery:ct-1:beat:world", "host:delivery", "beat:world")
	rec.EmitterKind = types.CommitmentEmitterSystem
	rec.Kind = types.CommitmentKindDirective
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: c3JSON(t, d)}
	receipt := mustCommitInbox(t, s, "delivery:ct-1", nil, rec)
	if receipt.Records[0].WakeID != "" {
		t.Fatalf("a system notice woke: %+v", receipt.Records[0])
	}
	delivered := func(desk, collision string) bool {
		recs, err := s.ListInboxRecords(ctx, storyOwner, storyComputer, desk, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			var got types.Delivery
			if r.Directive == nil || json.Unmarshal([]byte(r.Directive.Body), &got) != nil {
				continue
			}
			for _, it := range got.Items {
				if it.CollisionID == collision {
					return true
				}
			}
		}
		return false
	}
	if !delivered("beat:world", "coll-1") || delivered("beat:world", "coll-2") || delivered("beat:other", "coll-1") {
		t.Fatal("the delivered-to-this-desk scan is wrong")
	}
}

// A route to a story wakes it and is unread work today (SPINE 5 says DIFFERS;
// it does not). Stand-in record: a notice from the parent beat.
func TestPaperContractC3StoryWakesOnAnyNonQuietRecord(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	receipt := mustCommitInbox(t, s, "c3-open-for-wake", nil, openingCast("c3-open-wake"))
	story := receipt.Records[0].Inbox
	mustCommitInbox(t, s, "c3-read-open", &types.InboxCursorAdvance{ReaderAgentID: story, Inbox: story, Seq: 1})
	if unread, err := s.TextureWorkUnread(ctx, storyOwner, storyComputer, story); err != nil || unread {
		t.Fatalf("unread before = %v, %v", unread, err)
	}
	note := mustCommitInbox(t, s, "c3-note", nil, inboxNote("c3-note", "beat:world", story))
	if note.Records[0].WakeID == "" {
		t.Fatal("an agent record to a story did not wake it")
	}
	if unread, err := s.TextureWorkUnread(ctx, storyOwner, storyComputer, story); err != nil || !unread {
		t.Fatalf("unread after = %v, %v; want true", unread, err)
	}
}

// Archive: a lifecycle transition, not an inbox command. A live story cannot
// be archived. A settled one can; the archive writes no inbox record, so the
// planner never sees it, and a record to the archived story is admitted.
func TestPaperContractC3ArchiveIsNotAnInboxCommand(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	receipt := mustCommitInbox(t, s, "c3-arch-open", nil, openingCast("c3-arch"))
	story := receipt.Records[0].Inbox
	docID := strings.TrimPrefix(story, "texture:")
	doc, err := s.GetLifecycleDocument(ctx, storyOwner, storyComputer, docID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchiveTextureDocumentAuthority(ctx, docID, storyOwner, storyComputer); !errors.Is(err, ErrLifecycleInvalidTransition) {
		t.Fatalf("archive of a live story = %v; want ErrLifecycleInvalidTransition", err)
	}
	traj, err := s.GetLifecycleTrajectory(ctx, storyOwner, storyComputer, doc.TrajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	cancel := types.CancelLifecycleRequest{OwnerID: storyOwner, ComputerID: storyComputer, CommandID: "c3-arch-cancel", TrajectoryID: doc.TrajectoryID,
		ExpectedLifecycleVersion: traj.LifecycleVersion, ExpectedHeadRevisionID: doc.CurrentRevisionID, Reason: "settled for the test"}
	cancel.CommandDigest, _ = ComputeCancelLifecycleDigest(cancel)
	if _, err := s.CancelLifecycleTrajectory(ctx, cancel); err != nil {
		t.Fatalf("settle: %v", err)
	}
	before, _ := s.InboxHead(ctx, storyOwner, storyComputer, story)
	recordsBefore, err := s.ListCommitmentRecords(ctx, storyOwner, storyComputer, "", 1000)
	if err != nil || len(recordsBefore) != 1 {
		t.Fatalf("records before the archive = %d, %v; want the opening cast only", len(recordsBefore), err)
	}
	if _, err := s.ArchiveTextureDocumentAuthority(ctx, docID, storyOwner, storyComputer); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if after, _ := s.InboxHead(ctx, storyOwner, storyComputer, story); after != before {
		t.Fatalf("archive changed the story inbox head %d -> %d", before, after)
	}
	// All inboxes, not just the story's: no commitment record was written.
	recordsAfter, err := s.ListCommitmentRecords(ctx, storyOwner, storyComputer, "", 1000)
	if err != nil || len(recordsAfter) != len(recordsBefore) {
		t.Fatalf("archive wrote commitment records: %d -> %d, %v", len(recordsBefore), len(recordsAfter), err)
	}
	obj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, storyOwner, storyComputer, docID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	_ = json.Unmarshal(obj.Metadata, &meta)
	if meta["archived_at"] == nil {
		t.Fatalf("document metadata %s has no archived_at", obj.Metadata)
	}
	t.Logf("archive leaves archived_at in document metadata: a derived family over %s could carry it", ogKindTexDoc)
	// A route-shaped record to the archived story is admitted: nothing in
	// admission reads Document.ArchivedAt.
	if _, err := commitInbox(t, s, "c3-arch-note", nil, inboxNote("c3-arch-note", "beat:world", story)); err != nil {
		t.Fatalf("record to an archived story: %v", err)
	}
	_ = objectgraph.ObjectKind("")
}

// Ids: the story's ids derive from (owner, computer, command, record), so the
// planner can derive the ids of records it appends from the doc id.
func TestPaperContractC3OpeningIDs(t *testing.T) {
	d1, t1, s1 := storyOpeningIDs("o", "c", "cmd", "rec-1")
	d1b, t1b, s1b := storyOpeningIDs("o", "c", "cmd", "rec-1")
	d2, _, _ := storyOpeningIDs("o", "c", "cmd", "rec-2")
	if d1 != d1b || t1 != t1b || s1 != s1b || d1 == d2 {
		t.Fatal("opening ids are not a pure function of (owner, computer, command, record)")
	}
	// The ids are pure, so a route id form derived from them is too; no planner
	// append of route:<doc>:<collision> or child:<doc> exists (OPEN in the result).
	if r1, r2 := "route:"+d1+":coll-1", "route:"+d1b+":coll-1"; r1 != r2 || r1 == "route:"+d2+":coll-1" {
		t.Fatal("derived route ids are not pure in the doc id")
	}
}

// ST1 flip: the new records ride notices with a body kind (D1), not new
// subtypes. A well-formed reparent, retire or delivery notice is admitted; the
// same body with a broken shape is refused; a body with no kind is a plain
// notice, as before.
func TestPaperContractC3NewKindsRideNotices(t *testing.T) {
	s := openTestStore(t)
	for id, body := range map[string]string{
		"c3-k-reparent": c3JSON(t, map[string]any{"kind": "reparent", "from": "offbeat:beat:world", "to": "beat:world.tech-ai"}),
		"c3-k-retire":   c3JSON(t, map[string]any{"kind": "retire", "why": "quiet"}),
		"c3-k-delivery": c3JSON(t, map[string]any{"kind": "delivery", "reason": "match", "wake": true, "items": []any{map[string]any{"collision_id": "c1", "capture_id": "cap-1"}}}),
		"c3-k-plain":    c3JSON(t, types.Delivery{Reason: "match", Wake: true, Items: []types.DeliveryItem{{CollisionID: "c1", CaptureID: "cap-1"}}}),
	} {
		rec := inboxRecord(id, "beat:world", "texture:s1")
		rec.Kind = types.CommitmentKindDirective
		rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: body}
		mustCommitInbox(t, s, id, nil, rec)
	}
	bad := inboxRecord("c3-k-bad", "beat:world", "texture:s1")
	bad.Kind = types.CommitmentKindDirective
	bad.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: c3JSON(t, map[string]any{"kind": "reparent", "from": "beat:a", "to": "beat:a"})}
	if msg := c3Refusal(t, s, "c3-k-bad", bad); !strings.Contains(msg, "distinct") {
		t.Fatalf("bad reparent refusal = %q", msg)
	}
}
