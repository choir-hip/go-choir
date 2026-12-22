package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// What Jev is shown of a story comes from its opening Cast alone. Ways this
// can fail:
//   - an opening Cast labelled owner-private is offered or matched;
//   - a later revision's title or text reaches the call: labelled private,
//     with no label record, or a private headline carried under a clean head;
//   - a story with a long or unrecorded history (owner edits, stories older
//     than the label records, Eisenkot at 202 revisions) is withheld, so a
//     second story opens;
//   - a candidate reads revisions or the world-machine scope (memory and
//     latency grow with history; the Paper VM stalls).

// commitStoryRevision advances a story's head to a new revision with the given
// text, and sets the document title when one is given.
func commitStoryRevision(t *testing.T, rt *Runtime, owner, computer, doc, revID, headline, body, title string) {
	t.Helper()
	ctx := context.Background()
	document, err := rt.store.GetLifecycleDocument(ctx, owner, computer, doc)
	if err != nil {
		t.Fatal(err)
	}
	trajectory, err := rt.store.GetLifecycleTrajectory(ctx, owner, computer, document.TrajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	revision := wm6StoryRevision(revID, doc, headline)
	revision.BodyDoc = json.RawMessage(strings.Replace(string(revision.BodyDoc), "Lead paragraph reporting verified developments. ", body, 1))
	revision.Content = ""
	revision.AuthorKind, revision.AuthorLabel = types.AuthorUser, owner
	req := types.CommitLifecycleArtifactHeadRequest{OwnerID: owner, ComputerID: computer, CommandID: "commit-" + revID,
		TrajectoryID: document.TrajectoryID, ExpectedLifecycleVersion: trajectory.LifecycleVersion,
		ExpectedHeadRevisionID: document.CurrentRevisionID, Revision: revision}
	if req.CommandDigest, err = store.ComputeCommitLifecycleArtifactHeadDigest(req); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.CommitLifecycleArtifactHead(ctx, req); err != nil {
		t.Fatal(err)
	}
	if title != "" {
		if _, err := rt.store.UpdateLifecycleDocumentTitleAuthority(ctx, owner, computer, doc, title); err != nil {
			t.Fatal(err)
		}
	}
}

// labelStoryRevision records a revision's labels the way a Texture turn does.
func labelStoryRevision(t *testing.T, rt *Runtime, owner, computer, doc, revID string, extra ...string) {
	t.Helper()
	labels := types.NewLabelSet(append(append(wmPromTestPublishAutoLabels(), types.LabelWorldUntrusted), extra...)...)
	wmPromTestBundleWrite(t, rt, owner, computer, doc, "run-"+revID, revID, labels, wmPromTestWrite("revision "+revID, 0.7))
}

// poisonWorldMachine adds an undecodable source to the scope, so any full-scope
// load fails and only point reads still work (as in the boot bootstrap test).
func poisonWorldMachine(t *testing.T, rt *Runtime, owner, computer string) {
	t.Helper()
	ctx := wmKernelContext(context.Background())
	id, err := objectgraph.BuildCanonicalID(worldmachine.KindSource, owner, objectgraph.StableSuffixFromKey(computer+":poison"))
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("not json")
	if err := objectgraph.NewSQLStore(rt.store.DB()).PutObject(ctx, objectgraph.Object{
		CanonicalID: id, ObjectKind: worldmachine.KindSource, OwnerID: owner, ComputerID: computer,
		ContentHash: objectgraph.ContentHash(worldmachine.KindSource, body, nil),
		Body:        body, Metadata: json.RawMessage("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	rt.store.ResetWorldMachineSnapshotCacheForTests()
	if _, err := rt.store.WorldMachine(owner, computer).Snapshot(ctx); err == nil {
		t.Fatal("precondition: a full-scope load must fail on the undecodable source")
	}
}

// openRoutedStory opens a story the way the Capture Router does: its own
// objective and main point, and the headline in the EvidencePacket.
func openRoutedStory(t *testing.T, rt *Runtime, owner, computer, id, headline string, labels []string) string {
	t.Helper()
	return openStoryCast(t, rt, owner, computer, id, captureRouterOpenObjective, types.CommitmentCast{
		Publish: types.CastPublishAuto, Captures: []string{id + "-cap"}, MainPoint: captureRouterMainPoint,
		EvidencePacket: &types.EvidencePacket{Version: types.EvidencePacketVersion, Headline: headline,
			Captures:      []types.EvidenceCapture{{CaptureID: id + "-cap", Title: headline}},
			LeadSummaries: []string{headline + ": OPENINGLEAD"}},
	}, labels)
}

// breakRevisions makes every stored revision of the scope undecodable, so a
// read of any one of them fails.
func breakRevisions(t *testing.T, rt *Runtime, doc, owner, computer string) {
	t.Helper()
	res, err := rt.store.DB().Exec(`UPDATE og_bodies SET body = 'not json' WHERE obj_id IN
		(SELECT obj_id FROM og_objects WHERE object_kind = 'choir.texture_revision')`)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		t.Fatalf("precondition: broke %d revisions, %v", n, err)
	}
	if _, err := rt.store.ListRevisionsByScope(context.Background(), doc, owner, computer, 10); err == nil {
		t.Fatal("precondition: a revision read must fail")
	}
}

func TestStoryClusterCandidateTextComesOnlyFromTheOpeningCast(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t, map[string]eventAnswer{}, map[string]string{})
	ctx := context.Background()
	open := func(id, headline string) string {
		return openRoutedStory(t, rt, owner, computer, id, headline, []string{types.OwnerPrivateLabel("capture")})
	}
	mail := types.OwnerPrivateLabel("mail")

	fromMail := openRoutedStory(t, rt, owner, computer, "l0", "MAILOPENING", []string{mail})

	// The current revision carries owner_private:mail.
	private := open("l1", "Harbor tariff story")
	commitStoryRevision(t, rt, owner, computer, private, "rev-private", "PRIVATEHEADLINE from the owner's mail", "PRIVATELEDE from the owner's mail. ", "PRIVATEHEADLINE from the owner's mail")
	labelStoryRevision(t, rt, owner, computer, private, "rev-private", mail)

	// The current revision has no label record (an owner edit).
	unverified := open("l2", "Rail strike story")
	commitStoryRevision(t, rt, owner, computer, unverified, "rev-unverified", "UNVERIFIEDHEADLINE", "UNVERIFIEDLEDE. ", "UNVERIFIEDHEADLINE")

	// A clean current revision keeps the headline a private revision set.
	held := open("l3", "Grid outage story")
	commitStoryRevision(t, rt, owner, computer, held, "rev-held-private", "HELDHEADLINE from the owner's mail", "Held private body. ", "HELDHEADLINE from the owner's mail")
	labelStoryRevision(t, rt, owner, computer, held, "rev-held-private", mail)
	commitStoryRevision(t, rt, owner, computer, held, "rev-held-clean", "Clean heading", "HELDCLEANLEDE. ", "")
	labelStoryRevision(t, rt, owner, computer, held, "rev-held-clean")

	// A long history with no label record at all.
	long := open("l4", "Coalition talks story")
	for i := range 201 {
		commitStoryRevision(t, rt, owner, computer, long, fmt.Sprintf("rev-long-%d", i), "LONGHEADLINE", "LONGLEDE. ", "")
	}

	// From here on the world-machine scope cannot load and no revision can be
	// read: candidates and the router's re-check need neither.
	poisonWorldMachine(t, rt, owner, computer)
	breakRevisions(t, rt, long, owner, computer)

	offered := map[string]storyCandidate{}
	for _, c := range rt.eventStoryCandidates(ctx, owner, computer) {
		offered[c.DocID] = c
	}
	if c, ok := offered[fromMail]; ok {
		t.Errorf("a story opened from mail was offered: %+v", c)
	}
	if ok, err := rt.storyMatchable(ctx, owner, computer, fromMail); err != nil || ok {
		t.Errorf("storyMatchable(opened from mail) = %v, %v; want false", ok, err)
	}
	for doc, headline := range map[string]string{private: "Harbor tariff story", unverified: "Rail strike story", held: "Grid outage story", long: "Coalition talks story"} {
		c := offered[doc]
		if c.Headline != headline || c.Lede != headline+": OPENINGLEAD" || c.MainPoint != "" {
			t.Errorf("candidate of %q = %+v; want the opening Cast's words", headline, c)
		}
		if ok, err := rt.storyMatchable(ctx, owner, computer, doc); err != nil || !ok {
			t.Errorf("%s: storyMatchable = %v, %v; want true", headline, ok, err)
		}
	}

	// End to end: nothing but opening Casts reaches the Jev state.
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("v1", "Bridge closes after inspection", "https://www.bbc.co.uk/news/v1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	judge.eventJudge.mu.Lock()
	raw, _ := json.Marshal(judge.eventJudge.calls[len(judge.eventJudge.calls)-1])
	judge.eventJudge.mu.Unlock()
	for _, leak := range []string{"MAILOPENING", "PRIVATEHEADLINE", "PRIVATELEDE", "UNVERIFIEDHEADLINE", "UNVERIFIEDLEDE", "HELDHEADLINE", "HELDCLEANLEDE", "Clean heading", "LONGHEADLINE", "LONGLEDE"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%s leaked into the Jev state", leak)
		}
	}
	for _, want := range []string{"Harbor tariff story", "Coalition talks story"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%q was not in the Jev state: %s", want, raw)
		}
	}
}
