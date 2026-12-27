package agentcore

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// Failure list for paper-asked-capture-queued-before-askedby-2026-12-26.md,
// written before the tests and before any runtime change:
//
//	A1  ordinary research choir.Read no longer queues its new capture for the
//	    event layer, or loses its world-machine ingest;
//	A2  a corroboration search's found page is queued by the early OnCaptured
//	    callback with AskedBy empty, so a first event flush between the read and
//	    the worker completion resolves it unasked; with the asked event outside
//	    the recent slot it mints a rival event and the later AskedBy copy is
//	    dropped as a duplicate;
//	A3  found pages do not join the event that asked even after completion;
//	A4  world-machine ingest, which shares the early OnCaptured callback, is
//	    lost when asked event-layer routing is deferred;
//	A5  a stale/settled asked-event generation is bypassed by the early queued
//	    page, which gets a membership even though the completion refuses it.
//
// The tests use deterministic barriers in the HTTP transport and the event
// queue (no sleeps), a fake Jev judge and fake search/HTTP/capture stores (no
// real provider calls), and exercise the production OnCaptured hook installed
// by InstallDefaultAgentTools.

type askedOrderWMRecorder struct {
	mu      sync.Mutex
	ingests map[string]int
}

func (r *askedOrderWMRecorder) record(_ context.Context, job wmCaptureJob) error {
	if job.kind != wmCaptureJobIngest {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ingests == nil {
		r.ingests = map[string]int{}
	}
	for _, item := range job.captured {
		r.ingests[item.CaptureID]++
	}
	return nil
}

func (r *askedOrderWMRecorder) count(captureID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ingests[captureID]
}

func askedOrderWire(t *testing.T, rt *Runtime, sink *routerCaptureSink, client *routerSearchClient, httpClient *http.Client) *askedOrderWMRecorder {
	t.Helper()
	if err := rt.InstallDefaultAgentTools(); err != nil {
		t.Fatalf("InstallDefaultAgentTools: %v", err)
	}
	if rt.researchDeps == nil || rt.researchDeps.OnCaptured == nil {
		t.Fatal("production research dependencies lost OnCaptured")
	}
	rt.researchDeps.Captures = sink
	rt.researchDeps.Search = client
	rt.researchDeps.HTTP = httpClient
	rec := &askedOrderWMRecorder{ingests: map[string]int{}}
	rt.wmCaptureWork.runJob = rec.record
	return rec
}

func askedOrderFlushWM(t *testing.T, rt *Runtime) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
}

func askedOrderWaitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// askedOrderHoldQueue takes the queued event inputs and holds the queue's
// in-flight bit so a later completion's automatic flush cannot race the test;
// the test drains the returned inputs synchronously as the first flush.
func askedOrderHoldQueue(t *testing.T, rt *Runtime, owner, computer string) []eventInput {
	t.Helper()
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	if rt.events.queues == nil {
		rt.events.queues = map[string]*eventQueue{}
	}
	key := eventKey(owner, computer)
	q := rt.events.queues[key]
	if q == nil {
		q = &eventQueue{}
		rt.events.queues[key] = q
	}
	if q.inFlight {
		t.Fatal("an event flush is unexpectedly in flight")
	}
	items := append([]eventInput(nil), q.items...)
	q.items = nil
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.inFlight = true
	return items
}

func askedOrderReleaseQueue(t *testing.T, rt *Runtime, owner, computer string) []eventInput {
	t.Helper()
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	q := rt.events.queues[eventKey(owner, computer)]
	if q == nil {
		return nil
	}
	items := append([]eventInput(nil), q.items...)
	q.items = nil
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.inFlight = false
	q.routeDue = false
	return items
}

func askedOrderSinkCaptureID(t *testing.T, sink *routerCaptureSink, target string) string {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	id := sink.byURL[target]
	if id == "" {
		t.Fatalf("capture store has no capture for %s", target)
	}
	return id
}

func askedOrderPage(req *http.Request, title, body string) *http.Response {
	html := "<!doctype html><html><head><title>" + title + "</title></head><body><article><h1>" + title + "</h1><p>" + body + "</p></article></body></html>"
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(html)),
		Request:    req,
	}
}

// askedOrderBarrierHTTP answers every page as "Second source" and blocks the
// named host's fetch until release, so the test can interleave the first event
// flush deterministically after the first search page was read.
func askedOrderBarrierHTTP(blockedHost string, started chan struct{}, release <-chan struct{}) *http.Client {
	var once sync.Once
	return &http.Client{Transport: routerRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == blockedHost {
			once.Do(func() { close(started) })
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return askedOrderPage(req, "Second source", "Full page text."), nil
	})}
}

func askedOrderLeadEvent(t *testing.T, rt *Runtime, owner, computer string) string {
	t.Helper()
	ctx := context.Background()
	post := eventInput{
		Item: sourcegraph.CapturedItem{
			CaptureID: "asked-post",
			Title:     "Quake strikes the harbour town",
			URL:       "https://bsky.app/profile/someone.example/post/1",
		},
		SourceID: "social:bsky:test",
		At:       time.Now().UTC().Add(-time.Hour),
	}
	if _, err := rt.resolveEventsWithOptions(ctx, owner, computer, []eventInput{post}, eventResolveOptions{}); err != nil {
		t.Fatalf("seed lead event: %v", err)
	}
	return eventOf(t, rt, owner, computer, "asked-post")
}

func askedOrderStartRouting(t *testing.T, rt *Runtime, owner, computer, eventID string) {
	t.Helper()
	view, ok, err := rt.captureRouterEventView(context.Background(), owner, computer, eventID)
	if err != nil || !ok {
		t.Fatalf("captureRouterEventView(%s) = ok %v err %v", eventID, ok, err)
	}
	rt.routeTouchedEvents(context.Background(), owner, computer, []eventShadowView{view})
}

// A1, A4: ordinary research Read still queues its page with Research true and
// no AskedBy, and still sends it to world-machine ingest.
func TestOrdinaryResearchReadStillQueuesAndIngestsCapture(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	sink := newRouterCaptureSink()
	client := &routerSearchClient{}
	rec := askedOrderWire(t, rt, sink, client, routerPageHTTP("Ordinary report", "The council met and voted on the flood wall."))

	execCtx := toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{
		RunID: "research-run", OwnerID: owner, ComputerID: computer,
	})
	raw, err := rt.researchDeps.HostEgress(execCtx, "read", json.RawMessage(`{"url":"https://www.reuters.com/world/ordinary-report"}`))
	if err != nil {
		t.Fatalf("ordinary research read: %v", err)
	}
	var out struct {
		CaptureID string `json:"capture_id"`
		New       bool   `json:"new"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode read result: %v", err)
	}
	if out.CaptureID == "" || !out.New {
		t.Fatalf("ordinary read = %+v; want a new capture", out)
	}

	items := askedOrderHoldQueue(t, rt, owner, computer)
	if len(items) != 1 {
		t.Fatalf("ordinary research read queued %d event inputs; want 1", len(items))
	}
	in := items[0]
	if in.Item.CaptureID != out.CaptureID || !in.Research || in.AskedBy != "" {
		t.Fatalf("ordinary research input = capture %q research=%v askedBy=%q; want %q, true, empty",
			in.Item.CaptureID, in.Research, in.AskedBy, out.CaptureID)
	}
	if _, err := rt.resolveEvents(ctx, owner, computer, items); err != nil {
		t.Fatalf("resolve ordinary research capture: %v", err)
	}
	if leftover := askedOrderReleaseQueue(t, rt, owner, computer); len(leftover) != 0 {
		t.Fatalf("ordinary research flush left %d queued inputs", len(leftover))
	}
	if got := eventOf(t, rt, owner, computer, out.CaptureID); got == "" {
		t.Fatal("ordinary research capture has no event membership")
	}
	askedOrderFlushWM(t, rt)
	if rec.count(out.CaptureID) == 0 {
		t.Fatal("ordinary research read did not reach world-machine ingest")
	}
}

// A2, A3, A4: with the asked event outside the recent slot and a first event
// flush between the search's first page callback and the worker completion,
// both found pages must still join the event that asked; the early callback's
// world-machine ingest must be preserved.
func TestCorroborationFoundPageSurvivesFirstFlushAndJoinsAskedEvent(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second source": {target: "Quake strikes the harbour town", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	sink := newRouterCaptureSink()
	client := &routerSearchClient{results: []search.Result{
		{Title: "Second source", URL: "https://www.reuters.com/world/quake-order"},
		{Title: "Second source", URL: "https://www.lemonde.fr/seisme-order"},
	}}
	secondStarted := make(chan struct{})
	secondRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseSecond := func() { releaseOnce.Do(func() { close(secondRelease) }) }
	defer releaseSecond()
	rec := askedOrderWire(t, rt, sink, client, askedOrderBarrierHTTP("www.lemonde.fr", secondStarted, secondRelease))

	askedEvent := askedOrderLeadEvent(t, rt, owner, computer)
	if _, err := rt.resolveEventsWithOptions(ctx, owner, computer, singles(eventShortlistRecent+5), eventResolveOptions{}); err != nil {
		t.Fatalf("seed newer events: %v", err)
	}
	askedOrderStartRouting(t, rt, owner, computer, askedEvent)
	askedOrderWaitSignal(t, secondStarted, "the second corroboration page fetch")

	// The first search page reached OnCaptured before the second fetch. Its
	// world-machine ingest must already be queued (the production hook shares
	// the callback), while the event queue is flushed here as the racing first
	// flush before the worker completion.
	if stats := rt.WMCaptureQueueStats(); stats.IngestEnqueued < 1 {
		t.Fatalf("early search callback did not enqueue world-machine ingest: %+v", stats)
	}
	early := askedOrderHoldQueue(t, rt, owner, computer)
	if len(early) > 0 {
		if _, err := rt.resolveEvents(ctx, owner, computer, early); err != nil {
			t.Fatalf("first flush during search: %v", err)
		}
	}
	releaseSecond()

	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rt.FlushCorroborationSearches(waitCtx); err != nil {
		t.Fatalf("waiting for corroboration completion: %v", err)
	}
	final := askedOrderReleaseQueue(t, rt, owner, computer)
	if len(final) > 0 {
		if _, err := rt.resolveEvents(ctx, owner, computer, final); err != nil {
			t.Fatalf("resolve completion inputs: %v", err)
		}
	}

	firstURL := "https://www.reuters.com/world/quake-order"
	secondURL := "https://www.lemonde.fr/seisme-order"
	firstID := askedOrderSinkCaptureID(t, sink, firstURL)
	secondID := askedOrderSinkCaptureID(t, sink, secondURL)
	for _, id := range []string{firstID, secondID} {
		m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, id)
		if err != nil || !found {
			t.Errorf("found page %s has no membership (found=%v err=%v); want the event that asked %s", id, found, err, askedEvent)
			continue
		}
		if m.EventID != askedEvent {
			t.Errorf("found page %s joined event %s; want the event that asked %s", id, m.EventID, askedEvent)
		}
	}
	ev, ok := rt.eventSummary(ctx, owner, computer, askedEvent)
	if !ok || ev.Origins < 2 || !ev.Corroborated {
		t.Errorf("asked event after search = %+v (ok=%v); want >=2 origins and corroborated", ev, ok)
	}
	askedOrderFlushWM(t, rt)
	for _, id := range []string{firstID, secondID} {
		if rec.count(id) == 0 {
			t.Errorf("found page %s did not reach world-machine ingest", id)
		}
	}
}

// A5, A4: when the asked event generation becomes terminal before the search
// completion, the early callback must not let the found pages bypass the
// stale/settled gate; no found page gets a membership, while world-machine
// ingest still occurs.
func TestCorroborationFoundPageCannotBypassSettledGeneration(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"First outlet reports quake":  {target: "Quake strikes the harbour town", p: 0.96},
		"Second outlet reports quake": {target: "Quake strikes the harbour town", p: 0.96},
		"Second source":               {target: "Quake strikes the harbour town", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	sink := newRouterCaptureSink()
	client := &routerSearchClient{results: []search.Result{
		{Title: "Second source", URL: "https://www.reuters.com/world/quake-stale-one"},
		{Title: "Second source", URL: "https://www.lemonde.fr/seisme-stale-two"},
	}}
	secondStarted := make(chan struct{})
	secondRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseSecond := func() { releaseOnce.Do(func() { close(secondRelease) }) }
	defer releaseSecond()
	rec := askedOrderWire(t, rt, sink, client, askedOrderBarrierHTTP("www.lemonde.fr", secondStarted, secondRelease))

	askedEvent := askedOrderLeadEvent(t, rt, owner, computer)
	askedOrderStartRouting(t, rt, owner, computer, askedEvent)
	askedOrderWaitSignal(t, secondStarted, "the second corroboration page fetch")
	if stats := rt.WMCaptureQueueStats(); stats.IngestEnqueued < 1 {
		t.Fatalf("early search callback did not enqueue world-machine ingest: %+v", stats)
	}

	// Two independent scheduled reports settle the asked event generation while
	// the search completion is still blocked at the second page fetch.
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("stale-report-1", "First outlet reports quake", "https://www.bbc.co.uk/news/stale-1", ""),
		capItem("stale-report-2", "Second outlet reports quake", "https://www.dw.com/en/stale-2", ""),
	}); err != nil {
		t.Fatalf("settle asked event: %v", err)
	}
	settledView, ok, err := rt.captureRouterEventView(ctx, owner, computer, askedEvent)
	if err != nil || !ok {
		t.Fatalf("captureRouterEventView after settlement = ok %v err %v", ok, err)
	}
	if !rt.routerEventDispositionTerminal(ctx, owner, computer, settledView) {
		t.Fatal("the asked event generation did not become terminal before the first flush; test proves nothing")
	}

	early := askedOrderHoldQueue(t, rt, owner, computer)
	if len(early) > 0 {
		if _, err := rt.resolveEvents(ctx, owner, computer, early); err != nil {
			t.Fatalf("first flush during settled search: %v", err)
		}
	}
	releaseSecond()

	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rt.FlushCorroborationSearches(waitCtx); err != nil {
		t.Fatalf("waiting for corroboration completion: %v", err)
	}
	final := askedOrderReleaseQueue(t, rt, owner, computer)
	if len(final) > 0 {
		if _, err := rt.resolveEvents(ctx, owner, computer, final); err != nil {
			t.Fatalf("resolve completion inputs: %v", err)
		}
	}

	firstURL := "https://www.reuters.com/world/quake-stale-one"
	secondURL := "https://www.lemonde.fr/seisme-stale-two"
	firstID := askedOrderSinkCaptureID(t, sink, firstURL)
	secondID := askedOrderSinkCaptureID(t, sink, secondURL)
	for _, id := range []string{firstID, secondID} {
		m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, id)
		if err != nil {
			t.Errorf("membership read for %s: %v", id, err)
			continue
		}
		if found {
			t.Errorf("stale/settled search page %s got membership %+v; want none", id, m)
		}
	}
	askedOrderFlushWM(t, rt)
	for _, id := range []string{firstID, secondID} {
		if rec.count(id) == 0 {
			t.Errorf("stale/settled search page %s did not reach world-machine ingest", id)
		}
	}
}
