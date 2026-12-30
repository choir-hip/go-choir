package agentcore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/jevbudget"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The router reads a persisted match again before acting on it, so a forged,
// stale or out-of-scope story id is never fed or attached to (S5).
func TestStoryClusterRouterReverifiesAMatchedStory(t *testing.T) {
	rt, _, owner, computer := clusterRuntime(t, map[string]eventAnswer{}, map[string]string{})
	ctx := context.Background()
	other := openScopedStory(t, rt, "owner-other", computer, "r1", "Another owner's story", types.CastPublishAuto, nil)
	elsewhere := openScopedStory(t, rt, owner, "computer-other", "r2", "Another computer's story", types.CastPublishAuto, nil)
	private := openScopedStory(t, rt, owner, computer, "r3", "A story from mail", types.CastPublishAuto, []string{types.OwnerPrivateLabel("mail")})
	manual := openScopedStory(t, rt, owner, computer, "r4", "A story that does not publish", "", nil)
	public := openScopedStory(t, rt, owner, computer, "r5", "A story that publishes", types.CastPublishAuto, nil)
	if _, err := rt.resolveEventsForRecoveryLocked(ctx, owner, computer, []eventInput{
		capItem("v1", "Bridge closes after inspection", "https://www.bbc.co.uk/news/v1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	view, ok, err := rt.captureRouterEventView(ctx, owner, computer, eventOf(t, rt, owner, computer, "v1"))
	if err != nil || !ok {
		t.Fatalf("view = %v, %v", ok, err)
	}
	for _, doc := range []string{other, elsewhere, private, manual, "00000000-0000-0000-0000-000000000000"} {
		view.MatchedStoryDoc = doc
		d, err := rt.evaluateCaptureRoute(ctx, owner, computer, view, routerPosteriorCounts{}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if d.StoryDoc != "" || d.Action == captureRouteFeed || d.Action == captureRouteAttachQuiet {
			t.Fatalf("match %s: decision %s story %q; want it refused", doc, d.Action, d.StoryDoc)
		}
	}
	view.MatchedStoryDoc = public
	d, err := rt.evaluateCaptureRoute(ctx, owner, computer, view, routerPosteriorCounts{}, nil, false)
	if err != nil || d.Action != captureRouteResearch || d.StoryDoc != public {
		t.Fatalf("public match = %s %q, %v; want research for %s", d.Action, d.StoryDoc, err, public)
	}
}

// An outlet the story's head cites (research found it; no router record names
// it) is not a new origin.
func TestStoryClusterCitedOutletsAreNotNewOrigins(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t, map[string]eventAnswer{},
		map[string]string{hokkaidoTwo: hokkaidoOne})
	ctx := context.Background()
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	rt.SetTextureCaptures(wm6FakeCaptures{byKey: map[string]texturewrite.Capture{
		"cap-nhk": {Doc: "cap-nhk", URL: "https://www3.nhk.or.jp/nhkworld/en/news/c1", Blocks: wm6ProseBlocks("NHK's own reporting on the quake and the advisory that followed it, in detail.")},
	}})
	document, err := rt.store.GetLifecycleDocument(ctx, owner, computer, doc)
	if err != nil {
		t.Fatal(err)
	}
	trajectory, err := rt.store.GetLifecycleTrajectory(ctx, owner, computer, document.TrajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	revision := wm6StoryRevision("rev-cited", doc, hokkaidoOne, "cap-nhk")
	revision.AuthorKind, revision.AuthorLabel = types.AuthorUser, owner
	req := types.CommitLifecycleArtifactHeadRequest{OwnerID: owner, ComputerID: computer, CommandID: "cite-nhk",
		TrajectoryID: document.TrajectoryID, ExpectedLifecycleVersion: trajectory.LifecycleVersion,
		ExpectedHeadRevisionID: document.CurrentRevisionID, Revision: revision}
	if req.CommandDigest, err = store.ComputeCommitLifecycleArtifactHeadDigest(req); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.CommitLifecycleArtifactHead(ctx, req); err != nil {
		t.Fatal(err)
	}
	before := storyInbox(t, rt, owner, computer, doc)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("c2", hokkaidoTwo, "https://www3.nhk.or.jp/nhkworld/en/news/c2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if after := storyInbox(t, rt, owner, computer, doc); len(after) != len(before) {
		t.Fatalf("story inbox %d -> %d; a cited outlet fed again", len(before), len(after))
	}
	quiet := storyOutcomes(t, rt, owner, computer, captureRouteAttachQuiet)
	if len(quiet) != 1 || quiet[0].Outcome == nil || quiet[0].Outcome.StoryDoc != doc {
		t.Fatalf("attach_quiet outcomes = %+v; want one on %s", quiet, doc)
	}
}

// Offering stories never silently trims them to zero: when the vendor request
// budget refuses even one story question with the full chunk, the overflow is
// split by captures (the vendor limit is the reason) and every resulting call
// still offers active stories in the same request.
func TestStoryClusterStoriesRideWithEveryCall(t *testing.T) {
	idx := &eventIndex{events: map[string]*eventView{}, byCapture: map[string]string{}}
	now := time.Now().UTC()
	long := strings.Repeat("harbor inspection report ", 40)
	var stories []storyCandidate
	for i := 0; i < eventStoryCandidates; i++ {
		stories = append(stories, storyCandidate{DocID: fmt.Sprintf("doc-%d", i), Headline: long, MainPoint: long, Lede: long, Updated: now})
	}
	// The largest chunk that fits without stories.
	var chunk []eventInput
	for i := 0; ; i++ {
		next := append(chunk, capItem(fmt.Sprintf("b%d", i), fmt.Sprintf("Harbor report %d", i), "https://www.bbc.co.uk/news/b", long))
		state, questions, _ := eventBuildChunk(idx, nil, next, now)
		if !jevbudget.Fits(state, questions) {
			break
		}
		chunk = next
	}
	var check func(part []eventInput)
	check = func(part []eventInput) {
		t.Helper()
		state, questions, alias, _, split := eventPrepareChunk(idx, nil, part, now, stories)
		if split {
			if len(part) <= 1 {
				t.Fatal("a lone capture could not carry a story question")
			}
			half := len(part) / 2
			check(part[:half])
			check(part[half:])
			return
		}
		if !jevbudget.Fits(state, questions) {
			t.Fatalf("limit=%q; offering stories must not exceed the vendor budget", jevbudget.Limit(state, questions))
		}
		if len(alias.stories) == 0 || questions["k1_story"] == nil {
			t.Fatalf("stories_offered=%d for a %d-capture call; active-story matching was starved", len(alias.stories), len(part))
		}
	}
	check(chunk)
	// With room, every story is offered, newest first, one question a capture.
	state, questions, alias, _, _ := eventPrepareChunk(idx, nil, chunk[:1], now, stories)
	if len(alias.stories) != len(stories) || alias.stories["s1"] != "doc-0" || questions["k1_story"] == nil || !jevbudget.Fits(state, questions) {
		t.Fatalf("offered %d stories, questions %d", len(alias.stories), len(questions))
	}
}
