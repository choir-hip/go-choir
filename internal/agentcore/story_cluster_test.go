package agentcore

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Story clustering, written before the code. Live failure: the paper opened two
// stories for one Hokkaido earthquake, because a second event with no capture
// in common with the first story never met it (the router looked only at its
// own members' dispositions). Ways the fix can fail:
//   - S1 a second wire reprint of a held story opens a second story, or wakes
//     Texture, or bumps the version (it must attach quietly);
//   - S2 a new independent origin opens a second story instead of feeding the
//     held one;
//   - S3 the matching costs a second Jev call;
//   - S4 a distinct incident is swallowed by a held story;
//   - S5 a story of another owner or computer, an owner-private or
//     non-publish-auto story is offered to Jev;
//   - S6 a hallucinated, unoffered or low-confidence story answer matches;
//   - S7 two events of one flush matching one story open or feed it twice;
//   - S8 a match on a capture that joins an already-known event, or one not yet
//     routed when the process died, is lost.

// storyJudge answers the held-story question by capture title and leaves every
// other question to eventJudge, so a flush is still counted as one call.
type storyJudge struct {
	*eventJudge
	mu sync.Mutex
	// held maps a capture title to a substring of the held story's headline
	// it reports.
	held map[string]string
	// forced returns a raw choice for a capture's story question, as a buggy
	// or manipulated Jev would.
	forced map[string]string
	p      float64
	// asked counts the story questions seen.
	storyQuestions int
}

func (j *storyJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	return j.JudgeScoped(ctx, "", state, questions)
}

func (j *storyJudge) JudgeScoped(ctx context.Context, scope string, stateRaw json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	base := map[string]json.RawMessage{}
	var storyKeys []string
	for k, q := range questions {
		if strings.HasSuffix(k, "_story") {
			storyKeys = append(storyKeys, k)
			continue
		}
		base[k] = q
	}
	raw, err := j.eventJudge.JudgeScoped(ctx, scope, stateRaw, base)
	if err != nil || len(storyKeys) == 0 {
		return raw, err
	}
	var state struct {
		Captures map[string]struct {
			Title string `json:"title"`
		} `json:"captures"`
		Stories map[string]struct {
			Headline string `json:"headline"`
		} `json:"stories"`
	}
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	answers, _ := out["answers"].(map[string]any)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.storyQuestions += len(storyKeys)
	p := j.p
	if p == 0 {
		p = 0.97
	}
	for _, key := range storyKeys {
		title := state.Captures[strings.TrimSuffix(key, "_story")].Title
		choice := "none"
		if want := j.held[title]; want != "" {
			for alias, s := range state.Stories {
				if strings.Contains(s.Headline, want) {
					choice = alias
				}
			}
		}
		if f := j.forced[title]; f != "" {
			choice = f
		}
		answers[key] = map[string]any{"choice": choice, "probabilities": map[string]float64{choice: p}}
	}
	return json.Marshal(out)
}

const (
	hokkaidoOne   = "Magnitude 7.1 earthquake east of Hokkaido"
	hokkaidoTwo   = "Magnitude 7.2 earthquake strikes off Hokkaido"
	hokkaidoThree = "Magnitude 7.2 quake off Hokkaido: agency warns another major quake is more likely"
	apLead        = "TOKYO (AP) — A powerful earthquake struck east of Hokkaido on Tuesday."
)

// clusterRuntime is eventRuntime with the story-answering judge.
func clusterRuntime(t *testing.T, events map[string]eventAnswer, held map[string]string) (*Runtime, *storyJudge, string, string) {
	t.Helper()
	inner := &eventJudge{answers: events}
	rt, owner, computer := eventRuntime(t, inner)
	judge := &storyJudge{eventJudge: inner, held: held, forced: map[string]string{}}
	rt.SetCandidateJudge(judge)
	return rt, judge, owner, computer
}

// openHokkaidoStory opens story 1 by the live path: an AP capture and the
// Japan Times' own report of one event.
func openHokkaidoStory(t *testing.T, rt *Runtime, judge *storyJudge, owner, computer string) string {
	t.Helper()
	judge.eventJudge.answers["Japan issues advisory after Hokkaido quake"] = eventAnswer{target: hokkaidoOne}
	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("h1", hokkaidoOne, "https://apnews.com/article/h1", apLead),
		capItem("h2", "Japan issues advisory after Hokkaido quake", "https://www.japantimes.co.jp/news/h2", "The weather agency issued an advisory."),
	}); err != nil {
		t.Fatal(err)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	docs := storyDocs(t, rt, owner, computer)
	if len(docs) != 1 {
		t.Fatalf("setup: stories = %d; want 1", len(docs))
	}
	return docs[0].DocID
}

func storyDocs(t *testing.T, rt *Runtime, owner, computer string) []types.Document {
	t.Helper()
	docs, err := rt.store.ListStoryDocuments(context.Background(), owner, computer, time.Time{}, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func storyInbox(t *testing.T, rt *Runtime, owner, computer, doc string) []types.CommitmentRecord {
	t.Helper()
	recs, err := rt.store.ListInboxRecords(context.Background(), owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func storyOutcomes(t *testing.T, rt *Runtime, owner, computer, action string) []LearningRecord {
	t.Helper()
	var out []LearningRecord
	for _, r := range routerLearningRecords(t, rt, owner, computer) {
		if r.Stroke == types.LearningStrokeOutcome && r.Action == action {
			out = append(out, r)
		}
	}
	return out
}

// Subcase A: two more outlets reprint the same AP wire about the same quake
// with no capture in common. S1, S3.
func TestHokkaidoWireReprintsAttachQuietlyToTheHeldStory(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{"Magnitude 7.2 earthquake strikes off Hokkaido, ABC": {target: hokkaidoTwo}},
		map[string]string{hokkaidoTwo: hokkaidoOne, "Magnitude 7.2 earthquake strikes off Hokkaido, ABC": hokkaidoOne})
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	before := storyInbox(t, rt, owner, computer, doc)
	calls := judge.callCount()

	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("h3", hokkaidoTwo, "https://www.ny1.com/nyc/news/h3", apLead),
		capItem("h4", "Magnitude 7.2 earthquake strikes off Hokkaido, ABC", "https://abcnews.go.com/International/h4", apLead),
	}); err != nil {
		t.Fatal(err)
	}
	if got := judge.callCount() - calls; got != 1 {
		t.Fatalf("Jev calls = %d; want exactly 1 (stories ride in the event call)", got)
	}
	if n := len(storyDocs(t, rt, owner, computer)); n != 1 {
		t.Fatalf("stories = %d; want 1", n)
	}
	if after := storyInbox(t, rt, owner, computer, doc); len(after) != len(before) {
		t.Fatalf("story inbox %d -> %d; want no Texture wake", len(before), len(after))
	}
	quiet := storyOutcomes(t, rt, owner, computer, captureRouteAttachQuiet)
	if len(quiet) != 1 || quiet[0].Outcome == nil || quiet[0].Outcome.StoryDoc != doc {
		t.Fatalf("attach_quiet outcomes = %+v; want one on story %s", quiet, doc)
	}
}

// The live shape: the second event has two independent origins that story 1
// already holds (an AP reprint and the Japan Times again). It used to open a
// duplicate. S1.
func TestHokkaidoSecondEventWithKnownOriginsNeverOpensADuplicate(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{"Japan Times updates Hokkaido quake": {target: hokkaidoTwo}},
		map[string]string{hokkaidoTwo: hokkaidoOne, "Japan Times updates Hokkaido quake": hokkaidoOne})
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	before := storyInbox(t, rt, owner, computer, doc)

	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("h3", hokkaidoTwo, "https://www.ny1.com/nyc/news/h3", apLead),
		capItem("h4", "Japan Times updates Hokkaido quake", "https://www.japantimes.co.jp/news/h4", "The weather agency updated the figure."),
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(storyDocs(t, rt, owner, computer)); n != 1 {
		t.Fatalf("stories = %d; want 1", n)
	}
	if after := storyInbox(t, rt, owner, computer, doc); len(after) != len(before) {
		t.Fatalf("story inbox %d -> %d; want no Texture wake", len(before), len(after))
	}
}

// Subcase B: the second event brings outlets the story does not hold. S2, S3.
func TestHokkaidoNewOriginsFeedTheHeldStory(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{hokkaidoThree: {target: hokkaidoTwo}},
		map[string]string{hokkaidoTwo: hokkaidoOne, hokkaidoThree: hokkaidoOne})
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	before := storyInbox(t, rt, owner, computer, doc)
	calls := judge.callCount()

	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("h5", hokkaidoTwo, "https://www3.nhk.or.jp/nhkworld/en/news/h5", "The quake struck at 9 a.m."),
		capItem("h6", hokkaidoThree, "https://www.reuters.com/world/asia-pacific/h6", "TOKYO (Reuters) - Japan's weather agency warned of another quake."),
	}); err != nil {
		t.Fatal(err)
	}
	if got := judge.callCount() - calls; got != 1 {
		t.Fatalf("Jev calls = %d; want exactly 1", got)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if n := len(storyDocs(t, rt, owner, computer)); n != 1 {
		t.Fatalf("stories = %d; want 1 (never a second story)", n)
	}
	after := storyInbox(t, rt, owner, computer, doc)
	if len(after) != len(before)+1 {
		t.Fatalf("story inbox %d -> %d; want exactly one feed wake", len(before), len(after))
	}
	feed := after[len(after)-1]
	if feed.Cast == nil || feed.Cast.EvidencePacket == nil {
		t.Fatalf("feed cast = %+v; want EvidencePacket", feed.Cast)
	}
	fed := storyOutcomes(t, rt, owner, computer, captureRouteResearch)
	if len(fed) < 1 || fed[len(fed)-1].Outcome == nil || fed[len(fed)-1].Outcome.StoryDoc != doc || fed[len(fed)-1].Outcome.NewOrigins != 2 {
		t.Fatalf("research feed outcomes = %+v; want one on story %s with 2 new origins", fed, doc)
	}
}

// S4: an unrelated story still opens on its own.
func TestStoryClusterDistinctIncidentOpensItsOwnStory(t *testing.T) {
	const india, india2 = "Protests halt hydropower project in India", "Hydropower work stops in India after protests"
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{india2: {target: india}}, map[string]string{})
	openHokkaidoStory(t, rt, judge, owner, computer)

	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("i1", india, "https://www.thehindu.com/news/i1", ""),
		capItem("i2", india2, "https://indianexpress.com/article/i2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if n := len(storyDocs(t, rt, owner, computer)); n != 2 {
		t.Fatalf("stories = %d; want 2", n)
	}
}

// S7: two events of one flush that Jev did not unite both report the held
// story: one feed for the new outlet, then quiet; never a second story.
func TestStoryClusterTwoEventsOfOneFlushShareOneStory(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t, map[string]eventAnswer{},
		map[string]string{hokkaidoTwo: hokkaidoOne, hokkaidoThree: hokkaidoOne})
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	before := storyInbox(t, rt, owner, computer, doc)

	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("n1", hokkaidoTwo, "https://www3.nhk.or.jp/nhkworld/en/news/n1", ""),
		capItem("n2", hokkaidoThree, "https://www3.nhk.or.jp/nhkworld/en/news/n2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if n := len(storyDocs(t, rt, owner, computer)); n != 1 {
		t.Fatalf("stories = %d; want 1", n)
	}
	if after := storyInbox(t, rt, owner, computer, doc); len(after) != len(before)+1 {
		t.Fatalf("story inbox %d -> %d; want exactly one feed for one new outlet", len(before), len(after))
	}
}

// S8: a capture joining a known, parked event carries the match, and it
// survives an index rebuild (a crash before routing).
func TestStoryClusterMatchSurvivesIndexRebuildAndJoins(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{hokkaidoThree: {target: hokkaidoTwo}},
		map[string]string{hokkaidoThree: hokkaidoOne})
	ctx := context.Background()
	// A lone NHK capture before any story exists parks on its own event.
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("p1", hokkaidoTwo, "https://www3.nhk.or.jp/nhkworld/en/news/p1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	before := storyInbox(t, rt, owner, computer, doc)
	// Recovery resolves without routing, then the process dies.
	if _, err := rt.resolveEventsForRecoveryLocked(ctx, owner, computer, []eventInput{
		capItem("p2", hokkaidoThree, "https://www.reuters.com/world/asia-pacific/p2", "TOKYO (Reuters) - Another quake."),
	}); err != nil {
		t.Fatal(err)
	}
	eventID := eventOf(t, rt, owner, computer, "p2")
	rt.resetEventIndexForTest()
	view, ok, err := rt.captureRouterEventView(ctx, owner, computer, eventID)
	if err != nil || !ok {
		t.Fatalf("view = %v, %v", ok, err)
	}
	rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{view})
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if n := len(storyDocs(t, rt, owner, computer)); n != 1 {
		t.Fatalf("stories = %d; want 1", n)
	}
	if after := storyInbox(t, rt, owner, computer, doc); len(after) != len(before)+1 {
		t.Fatalf("story inbox %d -> %d; want the match to feed after a rebuild", len(before), len(after))
	}
}

// openScopedStory commits an opening Cast with the given publish mode and
// labels, under owner and computer.
func openScopedStory(t *testing.T, rt *Runtime, owner, computer, id, headline, publish string, labels []string) string {
	t.Helper()
	return openStoryCast(t, rt, owner, computer, id, headline,
		types.CommitmentCast{Publish: publish, Captures: []string{id + "-cap"}, MainPoint: "Whether " + headline + " holds"}, labels)
}

// openStoryCast commits one opening Cast and returns the story's document.
func openStoryCast(t *testing.T, rt *Runtime, owner, computer, id, objective string, cast types.CommitmentCast, labels []string) string {
	t.Helper()
	management := "management:" + owner
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: id,
		Kind: types.CommitmentKindDirective, Discrepancy: types.DiscrepancyUnresolved,
		EmitterKind: types.CommitmentEmitterAgent,
		Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: objective},
		Cast:        &cast,
		Inbox:       types.StoryOpenInbox(), SenderInbox: management,
		Provenance: types.CommitmentProvenance{AgentID: management, Labels: labels, CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "cell-records:" + id, Records: []types.CommitmentRecord{rec}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	receipt, err := rt.store.CommitInboxRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("commit %s: %v", id, err)
	}
	if len(receipt.Records) != 1 || !receipt.Records[0].OpenedStory {
		t.Fatalf("story %s not opened: %+v", id, receipt.Records)
	}
	return docOfStoryRef(receipt.Records[0].Inbox)
}

// S5, S6: only this owner's and computer's publish-auto public stories are
// offered; a raw doc id (another owner's, a private one) or an unoffered
// handle matches nothing.
func TestStoryClusterOffersOnlyThisScopesPublicStoriesAndRejectsOtherAnswers(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{
			"Ferry sinking kills dozens": {target: "Ferry sinks off the coast"},
			"Dam collapse floods town":   {target: "Dam collapses upstream"},
			"Mine blast traps workers":   {target: "Blast at a coal mine"},
		}, map[string]string{})
	other := openScopedStory(t, rt, "owner-other", computer, "o1", "Another owner's ferry story", types.CastPublishAuto, nil)
	openScopedStory(t, rt, owner, "computer-other", "o2", "Another computer's ferry story", types.CastPublishAuto, nil)
	private := openScopedStory(t, rt, owner, computer, "o3", "Ferry story from the owner's mail", types.CastPublishAuto, []string{types.OwnerPrivateLabel("mail")})
	openScopedStory(t, rt, owner, computer, "o4", "Ferry story that does not publish", "", nil)
	openScopedStory(t, rt, owner, computer, "o5", "Ferry story that publishes", types.CastPublishAuto, []string{types.OwnerPrivateLabel("capture")})
	before := len(storyDocs(t, rt, owner, computer))
	judge.forced["Ferry sinks off the coast"] = other
	judge.forced["Dam collapses upstream"] = private
	judge.forced["Blast at a coal mine"] = "s99"

	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("f1", "Ferry sinks off the coast", "https://www.bbc.co.uk/news/f1", ""),
		capItem("f2", "Ferry sinking kills dozens", "https://www.dw.com/en/f2", ""),
		capItem("g1", "Dam collapses upstream", "https://www.bbc.co.uk/news/g1", ""),
		capItem("g2", "Dam collapse floods town", "https://www.dw.com/en/g2", ""),
		capItem("m1", "Blast at a coal mine", "https://www.bbc.co.uk/news/m1", ""),
		capItem("m2", "Mine blast traps workers", "https://www.dw.com/en/m2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	judge.mu.Lock()
	raw, _ := json.Marshal(judge.calls[len(judge.calls)-1])
	judge.mu.Unlock()
	for _, leak := range []string{"Another owner", "Another computer", "owner's mail", "does not publish"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("story %q leaked into the Jev state: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), "Ferry story that publishes") {
		t.Fatalf("the public story was not offered: %s", raw)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if after := len(storyDocs(t, rt, owner, computer)); after != before+3 {
		t.Fatalf("stories %d -> %d; want 3 opened (no unoffered answer matches)", before, after)
	}
}

// S6: a story answer under the join bar does not match.
func TestStoryClusterLowConfidenceDoesNotMatch(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{hokkaidoThree: {target: hokkaidoTwo}},
		map[string]string{hokkaidoTwo: hokkaidoOne, hokkaidoThree: hokkaidoOne})
	openHokkaidoStory(t, rt, judge, owner, computer)
	judge.p = 0.6
	if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{
		capItem("q1", hokkaidoTwo, "https://www3.nhk.or.jp/nhkworld/en/news/q1", ""),
		capItem("q2", hokkaidoThree, "https://www.reuters.com/world/asia-pacific/q2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if n := len(storyDocs(t, rt, owner, computer)); n != 2 {
		t.Fatalf("stories = %d; want 2 (a 0.6 story answer is not a match)", n)
	}
}

// A tentative event join does not lose a sure story answer (S8).
func TestStoryClusterTentativeJoinKeepsTheStoryMatch(t *testing.T) {
	rt, judge, owner, computer := clusterRuntime(t,
		map[string]eventAnswer{hokkaidoThree: {target: hokkaidoTwo, p: 0.7}},
		map[string]string{hokkaidoThree: hokkaidoOne})
	ctx := context.Background()
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("p1", hokkaidoTwo, "https://www3.nhk.or.jp/nhkworld/en/news/p1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	doc := openHokkaidoStory(t, rt, judge, owner, computer)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("p2", hokkaidoThree, "https://www.reuters.com/world/asia-pacific/p2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	m, ok, err := rt.store.EventMembershipOf(ctx, owner, computer, "p2")
	if err != nil || !ok {
		t.Fatalf("membership = %v, %v", ok, err)
	}
	if !m.Tentative || m.MatchedStoryDoc != doc {
		t.Fatalf("membership tentative=%v matched=%q; want a tentative member matching %s", m.Tentative, m.MatchedStoryDoc, doc)
	}
}
