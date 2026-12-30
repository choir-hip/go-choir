package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for Paper Pass #2 Waves P3 and P2, written before the fix:
//
//	G1  a flush holds routerGuard across the Jev call, so a finished
//	    corroboration search waits for the model (81.8 s on average, live);
//	G2  releasing the guard lets two flushes of one owner resolve the same
//	    captures at once, or lets recovery reconcile a claim mid-flush;
//	G3  a completion applied while Jev is out loses a membership, deadlocks or
//	    leaves the event unrouted;
//	G4  a never-published two-outlet event queues behind updates to published
//	    stories;
//	G5  between two Jev chunks a completion drains a retry view older than what
//	    the first chunk committed, and routes the obsolete generation;
//	G6  the first-publish order disagrees with routing: a stale matched story
//	    reads as published, a research-only event as publishable, an unreadable
//	    disposition as absent.

// gatedJudge holds every Jev call until released.
type gatedJudge struct {
	*eventJudge
	mu      sync.Mutex
	gate    chan struct{}
	entered chan struct{}
}

func (j *gatedJudge) hold() (entered <-chan struct{}, release func()) {
	gate, in := make(chan struct{}), make(chan struct{}, 8)
	j.mu.Lock()
	j.gate, j.entered = gate, in
	j.mu.Unlock()
	var once sync.Once
	return in, func() {
		once.Do(func() {
			j.mu.Lock()
			j.gate = nil
			j.mu.Unlock()
			close(gate)
		})
	}
}

func (j *gatedJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	return j.JudgeScoped(ctx, "", state, questions)
}

func (j *gatedJudge) JudgeScoped(ctx context.Context, scope string, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	j.mu.Lock()
	gate, entered := j.gate, j.entered
	j.mu.Unlock()
	// The gate holds the flush's call; a search's own question about its
	// results (state.results) is another call and passes.
	if gate != nil && !strings.Contains(string(state), `"results":`) {
		entered <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return j.eventJudge.JudgeScoped(ctx, scope, state, questions)
}

func awaitSignal(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func resolveInBackground(rt *Runtime, owner, computer string, inputs []eventInput) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(context.Background(), owner, computer, inputs)
		done <- err
	}()
	return done
}

func awaitResolve(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resolveEvents did not return")
	}
}

// G1, G2 (recovery), G3.
func TestCorroborationCompletionCommitsWhileJevIsInFlight(t *testing.T) {
	ctx := context.Background()
	judge := &gatedJudge{eventJudge: &eventJudge{answers: map[string]eventAnswer{
		"Another outlet on the same report": {target: "Single report 1", p: 0.96},
		"Second source":                     {target: "Single report 1", p: 0.96},
	}}}
	rt, owner, computer, client := convoyRuntime(t, judge.eventJudge)
	rt.SetCandidateJudge(judge)
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "the search", func() bool { return client.callCount() == 1 })
	eventID := eventOf(t, rt, owner, computer, "s1")

	// A pending arrival recovery would resolve, were it not excluded.
	sink := rt.researchDeps.Captures.(*routerCaptureSink)
	recoverySeedCapture(sink, "rec-1", "Recovered harbor report", "https://www.dw.com/en/rec-1", "Staff report.")
	recoveryAppendArrival(t, rt, owner, computer, "rss:offlock",
		types.CaptureArrival{CaptureID: "rec-1", Title: "Recovered harbor report", URL: "https://www.dw.com/en/rec-1"})

	entered, release := judge.hold()
	defer release()
	flush := resolveInBackground(rt, owner, computer, []eventInput{
		capItem("j1", "Another outlet on the same report", "https://www.dw.com/en/j1", ""),
	})
	awaitSignal(t, "the Jev call", entered)

	waitBefore := rt.PaperFunnelTelemetryStats().CorroborationGuardWaitMs
	client.releaseSearch()
	waitPaperCondition(t, "the completion committed during the Jev call", func() bool {
		return convoyCompletedReceipts(t, rt, owner, computer) == 1 &&
			rt.PaperFunnelTelemetryStats().CorroborationPending == 0
	})
	if got := rt.PaperFunnelTelemetryStats().CorroborationGuardWaitMs - waitBefore; got > 1000 {
		t.Fatalf("guard wait = %dms; the completion waited for the flush", got)
	}
	select {
	case err := <-flush:
		t.Fatalf("the flush returned before the Jev call was released: %v", err)
	default:
	}
	callsBefore := judge.callCount()
	if progressed, err := rt.sweepCaptureRouterPendingOwner(ctx, owner, computer); err != nil || progressed != 0 {
		t.Fatalf("recovery during a live Jev call progressed=%d err=%v; want skipped", progressed, err)
	}
	if judge.callCount() != callsBefore {
		t.Fatalf("recovery asked Jev during a live flush")
	}

	release()
	awaitResolve(t, flush)
	waitPaperPipelineIdle(t, rt)
	ev, ok := rt.eventSummary(ctx, owner, computer, eventID)
	if !ok || !ev.Corroborated || ev.Members != 3 {
		t.Fatalf("event = %+v, %v; want 3 members, corroborated", ev, ok)
	}
	for _, id := range ev.CaptureIDs {
		if got := eventOf(t, rt, owner, computer, id); got != eventID {
			t.Fatalf("capture %s on event %s; want %s", id, got, eventID)
		}
	}
	reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("research requests = %d, %v; want one", len(reqs), err)
	}
	guardFree(t, rt, owner, computer)
}

// G1: the neighbours request holds no guard either.
func TestEventFlushHoldsNoRouterGuardDuringVectorLookup(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	sink := &blockingNeighbourSink{routerCaptureSink: newRouterCaptureSink(), entered: make(chan struct{}, 1), release: make(chan struct{})}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	flush := resolveInBackground(rt, owner, computer, singles(1))
	awaitSignal(t, "the neighbours request", sink.entered)
	guardFree(t, rt, owner, computer)
	close(sink.release)
	awaitResolve(t, flush)
}

type blockingNeighbourSink struct {
	*routerCaptureSink
	entered, release chan struct{}
}

func (s *blockingNeighbourSink) CaptureNeighbours(ctx context.Context, _ researchtools.CaptureNeighboursQuery) (researchtools.CaptureNeighboursAnswer, error) {
	s.entered <- struct{}{}
	select {
	case <-s.release:
	case <-ctx.Done():
		return researchtools.CaptureNeighboursAnswer{}, ctx.Err()
	}
	return researchtools.CaptureNeighboursAnswer{}, nil
}

// G2.
func TestEventFlushConcurrentResolutionsSerialize(t *testing.T) {
	judge := &gatedJudge{eventJudge: &eventJudge{answers: map[string]eventAnswer{}}}
	rt, owner, computer := eventRuntime(t, judge.eventJudge)
	rt.SetCandidateJudge(judge)
	t.Cleanup(rt.stopEventLayer)
	inputs := []eventInput{
		capItem("d1", "Harbor strike begins", "https://www.bbc.co.uk/news/d1", ""),
		capItem("d2", "Volcano erupts overnight", "https://www.dw.com/en/d2", ""),
	}
	entered, release := judge.hold()
	defer release()
	first := resolveInBackground(rt, owner, computer, inputs)
	awaitSignal(t, "the first Jev call", entered)
	second := resolveInBackground(rt, owner, computer, inputs)
	select {
	case <-entered:
		t.Fatal("a second resolution asked Jev while the first was in flight")
	case err := <-second:
		t.Fatalf("the second resolution did not wait: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	release()
	awaitResolve(t, first)
	awaitResolve(t, second)
	if got := judge.callCount(); got != 1 {
		t.Fatalf("Jev calls = %d; want 1", got)
	}
	for _, id := range []string{"d1", "d2"} {
		ev, ok := rt.eventSummary(context.Background(), owner, computer, eventOf(t, rt, owner, computer, id))
		if !ok || ev.Members != 1 {
			t.Fatalf("event of %s = %+v, %v; want one member", id, ev, ok)
		}
	}
}

// G4.
func TestCaptureRouterNeverPublishedOpensBeforeFeeds(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the flood": {target: "First report of the flood", p: 0.96},
		"Third report of the flood":  {target: "First report of the flood", p: 0.96},
		"Second report of the fire":  {target: "First report of the fire", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	// Event ids decide the pass order without the priority: choose openers so
	// the already-published story's event sorts first.
	floodID, fireID := "flood-0", "fire-0"
	ids := []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}
	sort.Slice(ids, func(i, j int) bool {
		return eventID(computer, "flood-"+ids[i]) < eventID(computer, "flood-"+ids[j])
	})
	floodID = "flood-" + ids[0]
	for _, n := range ids {
		if eventID(computer, "fire-"+n) > eventID(computer, floodID) {
			fireID = "fire-" + n
			break
		}
	}
	if eventID(computer, fireID) <= eventID(computer, floodID) {
		t.Skip("no opener pair sorts feed-first")
	}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem(floodID, "First report of the flood", "https://www.bbc.co.uk/news/f1", ""),
		capItem("flood-b", "Second report of the flood", "https://www.dw.com/en/f2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	waitPaperPipelineIdle(t, rt)
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")

	logs := captureLog(t)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("flood-c", "Third report of the flood", "https://www.reuters.com/world/f3", ""),
		capItem(fireID, "First report of the fire", "https://www.bbc.co.uk/news/r1", ""),
		capItem("fire-b", "Second report of the fire", "https://www.dw.com/en/r2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	waitPaperPipelineIdle(t, rt)
	out := logs.String()
	open := strings.Index(out, "capture router: event="+eventID(computer, fireID)+" action=investigate")
	feed := strings.Index(out, "capture router: event="+eventID(computer, floodID)+" action=investigate")
	if open < 0 || feed < 0 {
		t.Fatalf("open at %d, feed at %d; want both dispatched:\n%s", open, feed, out)
	}
	if open > feed {
		t.Fatalf("the never-published event was dispatched after the update:\n%s", out)
	}
}

// splitJudge refuses any request of two captures for size, so the flush halves
// it, and holds the one that carries held until release.
type splitJudge struct {
	*eventJudge
	held    string
	entered chan struct{}
	gate    chan struct{}
}

func (j *splitJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	return j.JudgeScoped(ctx, "", state, questions)
}

func (j *splitJudge) JudgeScoped(ctx context.Context, scope string, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	var asked struct {
		Captures map[string]struct {
			Title string `json:"title"`
		} `json:"captures"`
	}
	if err := json.Unmarshal(state, &asked); err != nil {
		return nil, err
	}
	first, holds := false, false
	for _, c := range asked.Captures {
		first = first || c.Title == "Second harbor report"
		holds = holds || c.Title == j.held
	}
	if first && holds {
		return nil, errors.New("max_tokens_exceeded")
	}
	if holds {
		j.entered <- struct{}{}
		select {
		case <-j.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return j.eventJudge.JudgeScoped(ctx, scope, state, questions)
}

// G5.
func TestCorroborationCompletionBetweenChunksNeverRoutesAnObsoleteGeneration(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second harbor report": {target: "First harbor report", p: 0.96},
	}}
	rt, owner, computer, client := convoyRuntime(t, judge)
	// The other event's search is the completion that drains the retries. It
	// finds no page: with one, a flush would be in flight and would route them.
	rt.researchDeps.HTTP = &http.Client{Transport: routerRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("page fetch refused")
	})}
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "the search", func() bool { return client.callCount() == 1 })

	// One outlet, resolved and not routed, then queued as a failed action is.
	if _, err := rt.resolveEventsWithOptions(ctx, owner, computer, []eventInput{
		capItem("h1", "First harbor report", "https://www.bbc.co.uk/news/h1", ""),
	}, eventResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	eventID := eventOf(t, rt, owner, computer, "h1")
	old, found, err := rt.captureRouterEventView(ctx, owner, computer, eventID)
	if err != nil || !found {
		t.Fatalf("view found=%v err=%v", found, err)
	}
	rt.queueCaptureRouteRetry(owner, computer, old)

	split := &splitJudge{eventJudge: judge, held: "Unrelated volcano report",
		entered: make(chan struct{}, 1), gate: make(chan struct{})}
	rt.SetCandidateJudge(split)
	var once sync.Once
	release := func() { once.Do(func() { close(split.gate) }) }
	defer release()
	flush := resolveInBackground(rt, owner, computer, []eventInput{
		capItem("h2", "Second harbor report", "https://www.dw.com/en/h2", ""),
		capItem("v1", "Unrelated volcano report", "https://www.dw.com/en/v1", ""),
	})
	awaitSignal(t, "the second chunk's Jev call", split.entered)
	current, _, err := rt.captureRouterEventView(ctx, owner, computer, eventID)
	if err != nil {
		t.Fatal(err)
	}
	oldID := routerDecisionID(old, captureRouteDecision{})
	currentID := routerDecisionID(current, captureRouteDecision{})
	if oldID == currentID {
		t.Fatal("the first chunk did not move the event's generation")
	}

	client.releaseSearch()
	forecast := func(decisionID string) bool {
		rec, err := rt.store.GetCommitmentRecord(ctx, owner, computer, learningRecordID(decisionID, types.LearningStrokeForecast))
		return err == nil && rec != nil
	}
	waitPaperCondition(t, "the drain routed the event", func() bool { return forecast(oldID) || forecast(currentID) })
	if forecast(oldID) {
		t.Fatal("the completion's retry drain routed the obsolete generation")
	}
	select {
	case err := <-flush:
		t.Fatalf("the flush returned before the Jev call was released: %v", err)
	default:
	}

	release()
	awaitResolve(t, flush)
	waitPaperPipelineIdle(t, rt)
	if forecast(oldID) || !forecast(currentID) {
		t.Fatalf("forecasts old=%v current=%v; want only the current generation", forecast(oldID), forecast(currentID))
	}
	reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("research requests = %d, %v; want one", len(reqs), err)
	}
}

func orderView(id string, research bool, captures ...string) eventShadowView {
	view := eventShadowView{EventID: id, Origins: map[string]bool{}, Publishers: map[string]bool{}}
	for _, c := range captures {
		origin := c + ".example"
		view.Origins[origin], view.Publishers[origin] = true, true
		view.Members = append(view.Members, store.EventMembership{CaptureID: c, EventID: id,
			Outlet: origin, Origin: origin, Research: research})
	}
	return view
}

// G6.
func TestCaptureRouterFirstPublishOrderFollowsRouting(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	t.Cleanup(rt.stopEventLayer)
	none := func(views ...eventShadowView) map[string]routerDispositionLookup {
		out := map[string]routerDispositionLookup{}
		for _, v := range views {
			for _, m := range v.Members {
				out[m.CaptureID] = routerDispositionLookup{}
			}
		}
		return out
	}
	order := func(dispos map[string]routerDispositionLookup, views ...eventShadowView) []string {
		rt.orderFirstPublishes(ctx, owner, computer, views, dispos)
		var ids []string
		for _, v := range views {
			ids = append(ids, v.EventID)
		}
		return ids
	}
	check := func(name string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: order = %v; want %v", name, got, want)
		}
	}

	update := orderView("update", false, "u1", "u2", "u3")
	stale := orderView("stale", false, "s1", "s2")
	stale.MatchedStoryDoc = "doc-gone"
	dispos := none(update, stale)
	dispos["u1"] = routerDispositionLookup{found: true, disp: types.CaptureDisposition{
		Kind: types.DispositionFeed, Inbox: deskmanifest.DocumentInbox("doc-held")}}
	check("stale matched story", order(dispos, update, stale), "stale", "update")

	research := orderView("research", true, "r1", "r2", "r3")
	scheduled := orderView("scheduled", false, "n1", "n2")
	check("research only", order(none(research, scheduled), research, scheduled), "scheduled", "research")

	unreadable := orderView("unreadable", false, "x1", "x2", "x3")
	readable := orderView("readable", false, "y1", "y2")
	dispos = none(unreadable, readable)
	dispos["x2"] = routerDispositionLookup{err: errors.New("disposition read failed")}
	check("unreadable disposition", order(dispos, unreadable, readable), "readable", "unreadable")
}
