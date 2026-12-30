package agentcore

import (
	"context"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for posts that lead to a story, written before the tests ran:
//
//	L1  a post is parked without a search, or its search stops at one outlet;
//	L2  the post itself counts as an outlet (Law L9);
//	L3  research reads alone open a story;
//	L4  results from one outlet are read although a story needs two;
//	L5  a lead's search uses up the search of an outlet's later report;
//	L6  leads that miss close the search of outlets' reports, or the reverse;
//	L7  an untitled post's event has a blank headline, so no page joins it;
//	L8  a pass of new searches starts while a flush holds found pages.

const leadPost = "https://bsky.app/profile/someone.example/post/1"

func leadView(origins ...string) eventShadowView {
	v := eventShadowView{EventID: "ev-lead", Headline: "Quake strikes the harbour town",
		Origins: map[string]bool{}, Publishers: map[string]bool{},
		Members: []store.EventMembership{{CaptureID: "post", URL: leadPost}}}
	for _, o := range origins {
		v.Origins[o], v.Publishers[o] = true, true
		v.Members = append(v.Members, store.EventMembership{CaptureID: "r-" + o, URL: "https://" + o + "/x", Outlet: o, Research: true})
	}
	return v
}

// L1, L2, L7: end to end, a post's event is searched, two outlets are read,
// both join it and it opens.
func TestAPostLeadsToAStoryOnlyThroughTwoOutlets(t *testing.T) {
	for _, tc := range []struct {
		name    string
		results []search.Result
		reads   int
		open    bool
	}{
		{"two outlets", []search.Result{
			{Title: "Second source", URL: "https://www.reuters.com/quake"},
			{Title: "Second source", URL: "https://www.reuters.com/quake-again"},
			{Title: "Second source", URL: "https://www.lemonde.fr/seisme"},
			{Title: "Second source", URL: "https://www.dw.com/beben"},
		}, 2, true},
		{"one outlet", []search.Result{
			{Title: "Second source", URL: "https://www.reuters.com/quake"},
			{Title: "Second source", URL: "https://www.reuters.com/quake-again"},
		}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const post = "Quake strikes the harbour town"
			judge := &eventJudge{answers: map[string]eventAnswer{"Second source": {target: post, p: 0.96}}}
			rt, owner, computer := eventRuntime(t, judge)
			t.Cleanup(rt.stopEventLayer)
			sink := newRouterCaptureSink()
			sink.items["post"] = untitledItem(leadPost, post)
			client := &routerSearchClient{results: tc.results}
			rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink, HTTP: routerPageHTTP("Second source", "Full page text.")}
			if _, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{capItem("post", "", leadPost, post)}); err != nil {
				t.Fatal(err)
			}
			waitPaperCondition(t, "the search's receipt", func() bool { return convoyCompletedReceipts(t, rt, owner, computer) == 1 })
			if tc.open {
				waitPaperCondition(t, "the event to route to research", func() bool {
					return routerHasForecast(routerLearningRecords(t, rt, owner, computer), captureRouteResearch)
				})
			} else {
				rt.flushEventQueueForTest(context.Background())
				if routerHasForecast(routerLearningRecords(t, rt, owner, computer), captureRouteResearch) ||
					routerHasForecast(routerLearningRecords(t, rt, owner, computer), captureRouteOpen) {
					t.Fatal("a story opened or routed to research on one outlet")
				}
			}
			sink.mu.Lock()
			read := len(sink.order)
			sink.mu.Unlock()
			if client.callCount() != 1 || read != tc.reads {
				t.Fatalf("searches = %d, pages read = %d; want 1 and %d", client.callCount(), read, tc.reads)
			}
		})
	}
}

func TestLeadRouting(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	pays := routerPosteriorCounts{P0Trials: 40, SearchN: 20, SearchOK: 18, LeadSearchN: 20, LeadSearchOK: 10, Material: 10}
	missed := pays
	missed.LeadSearchN, missed.LeadSearchOK = 400, 0
	reportsMiss := pays
	reportsMiss.SearchN, reportsMiss.SearchOK = 400, 0
	report := leadView()
	report.Origins["bbc.com"], report.Publishers["bbc.com"] = true, true
	report.Members = append(report.Members, store.EventMembership{CaptureID: "bbc", URL: "https://www.bbc.co.uk/news/1", Outlet: "bbc.com"})
	researchOnly := leadView("reuters.com", "lemonde.fr")
	researchOnly.Members = researchOnly.Members[1:]
	researchOnly.SearchLineages = []string{"search:other"}
	found := leadView("reuters.com", "lemonde.fr")
	found.SearchLineages = []string{"search:own"}
	lead := CorroborationAttempt{AttemptID: "a", EventID: "ev-lead", Lineage: "event:ev-lead", Purpose: corroborationPurposeLead, State: types.CorroborationStateCompleted}
	for _, tc := range []struct {
		name     string
		view     eventShadowView
		counts   routerPosteriorCounts
		attempts []CorroborationAttempt
		want     string
	}{
		{"L1 a post is searched", leadView(), pays, nil, captureRouteSearch1Source},
		{"L1 once", leadView(), pays, []CorroborationAttempt{lead}, captureRoutePark},
		{"L2 a post and one outlet do not open", leadView("reuters.com"), pays, nil, captureRoutePark},
		{"L2 L3 two outlets its search found open", found, pays, nil, captureRouteResearch},
		{"L3 outlets no search of it found do not", leadView("reuters.com", "lemonde.fr"), pays, nil, captureRoutePark},
		{"L3 research alone does not", researchOnly, pays, nil, captureRoutePark},
		{"L5 a later report is still searched", report, pays, []CorroborationAttempt{lead}, captureRouteSearch1Source},
		{"L6 missing leads stop", leadView(), missed, nil, captureRoutePark},
		{"L6 and leave reports alone", report, missed, nil, captureRouteSearch1Source},
		{"L6 missing reports leave leads alone", leadView(), reportsMiss, nil, captureRouteSearch1Source},
	} {
		d, err := rt.evaluateCaptureRoute(ctx, owner, computer, tc.view, tc.counts, tc.attempts, true)
		if err != nil {
			t.Fatal(err)
		}
		if d.Action != tc.want {
			t.Errorf("%s: %s/%s; want %s", tc.name, d.Action, d.Reason, tc.want)
		}
	}
	if corroborationAttemptID(corroborationPurposeLead, "event:x") == corroborationAttemptID(corroborationPurposeCorroborate, "event:x") {
		t.Error("L5: a lead's claim is the report's claim")
	}
	fold := &routerLearningFold{pending: map[string]bool{}}
	fold.applyOutcome(LearningRecord{Action: captureRouteSearch1Source, Outcome: &LearningOutcome{SearchDiscovered: true}})
	if c := fold.counts; c.LeadSearchN != 1 || c.SearchN != 0 || c.Dup != 0 {
		t.Errorf("L6: a lead's miss counted as %+v", c)
	}
}

// L8.
func TestAFlushInFlightTakesTheRoutingRound(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	if rt.leaveRoutingToFlush(owner, computer) {
		t.Fatal("no flush is in flight")
	}
	q := &eventQueue{inFlight: true}
	rt.events.mu.Lock()
	rt.events.queues = map[string]*eventQueue{eventKey(owner, computer): q}
	rt.events.mu.Unlock()
	if !rt.leaveRoutingToFlush(owner, computer) || !q.routeDue {
		t.Fatal("the flush in flight was not asked to route")
	}
	q.inFlight = false
}

// L8: a pass that fails before it routes leaves the round to a later one.
func TestAFailedPassKeepsItsRoutingRound(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	t.Cleanup(rt.stopEventLayer)
	q := &eventQueue{inFlight: true, routeDue: true}
	rt.events.mu.Lock()
	rt.events.queues = map[string]*eventQueue{eventKey(owner, computer): q}
	rt.events.mu.Unlock()
	broken, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := rt.resolveEvents(broken, owner, computer, nil); err == nil {
		t.Fatal("the pass did not fail: the test proves nothing")
	}
	rt.drainEventQueue(broken, owner, computer, q)
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	if q.inFlight || (q.continueTimer == nil && !q.routeDue) {
		t.Fatalf("the routing round was lost: %+v", q)
	}
}

// L9: by the time a page is found, newer events fill the recent slot and the
// page has no vector, so its own event is not offered and it opens a rival.
func TestAFoundPageIsOfferedTheEventThatAskedForIt(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{"Second source": {target: "Single report 1", p: 0.96}}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	if _, err := rt.resolveEventsWithOptions(ctx, owner, computer, singles(eventShortlistRecent+5), eventResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	asked := eventOf(t, rt, owner, computer, "s1")
	page := func(id, askedBy string) string {
		in := capItem(id, "Second source", "https://www.dw.com/en/"+id, "")
		in.Research, in.AskedBy = true, askedBy
		// The ready list can name the same page, richer and without the ask.
		ready := in
		ready.AskedBy, ready.Item.Summary, ready.SearchProvenanceKnown = "", "The page's own lead.", true
		if _, err := rt.resolveEventsWithOptions(ctx, owner, computer, []eventInput{in, ready}, eventResolveOptions{}); err != nil {
			t.Fatal(err)
		}
		return eventOf(t, rt, owner, computer, id)
	}
	if got := page("unasked", ""); got == asked {
		t.Fatal("the event was offered without being asked for: the test proves nothing")
	}
	if got := page("found", asked); got != asked {
		t.Fatalf("found page joined %s; want the event that asked, %s", got, asked)
	}
}
