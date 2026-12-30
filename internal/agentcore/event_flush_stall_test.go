package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list for docs/problems/
// paper-capture-router-flush-stall-and-unbounded-load-2026-12-22.md, written
// before the fixes:
//
//	F0  captures arriving closer together than the flush interval postpone the
//	    flush for ever (no event layer line at all).
//	F1  a slow index load holds the router guard and the flush with no log.
//	F2  a hung ready list holds the flush.
//	F3  hung unmapped-peer reads hold the flush.
//	F4  a hung learning-fold cold load holds the router.
//	F5  a corroborated event waits behind every single-source search.
//	F6  a search backlog holds the flush; a deferred event is dropped.
//	F7  a timed-out search leaves a claim without a receipt, or searches again.
//	F8  a deadline that expires before the claim still claims.
//	F9  deferred events wait for a new capture that may not come.
//	F10 recovery parks a capture fail-closed because it was only deferred.
//	F11 the flush line says nothing about where the time went.

func TestEventFlushStallSteadyArrivalsDoNotPostponeTheFlush(t *testing.T) {
	old := eventFlushInterval
	eventFlushInterval = 150 * time.Millisecond
	t.Cleanup(func() { eventFlushInterval = old })
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)

	// Arrivals every 30ms for 900ms: never a 150ms gap.
	ids := 0
	for end := time.Now().Add(900 * time.Millisecond); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		ids++
		id := "steady-" + string(rune('a'+ids%26)) + string(rune('a'+ids/26))
		rt.enqueueEventInputs(owner, computer, []eventInput{{Item: sourcegraph.CapturedItem{
			CaptureID: id, Title: "Steady " + id, URL: "https://www.bbc.co.uk/news/" + id,
		}, SourceID: "src", At: time.Now().UTC()}})
	}
	if judge.callCount() == 0 {
		t.Fatalf("no flush ran during %d steady arrivals; the flush timer was postponed by each one", ids)
	}
}

func shortened(t *testing.T, v *time.Duration, to time.Duration) {
	t.Helper()
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

func guardFree(t *testing.T, rt *Runtime, owner, computer string) {
	t.Helper()
	g := rt.routerGuardFor(owner, computer)
	if !g.TryLock() {
		t.Fatal("router guard is still held")
	}
	g.Unlock()
}

func retryCount(rt *Runtime, owner, computer string) int {
	rt.routerRetryMu.Lock()
	defer rt.routerRetryMu.Unlock()
	return len(rt.routerRetry[eventKey(owner, computer)])
}

// stallSearchClient answers every query with one new independent page, so each
// search succeeds and the search posterior stays worth paying for.
type stallSearchClient struct {
	mu      sync.Mutex
	queries []string
	onFirst func()
}

func (c *stallSearchClient) Stream(ctx context.Context, query string, max int) (*search.Stream, error) {
	c.mu.Lock()
	c.queries = append(c.queries, query)
	n := len(c.queries)
	first := c.onFirst
	c.mu.Unlock()
	if n == 1 && first != nil {
		first()
	}
	inner := &routerSearchClient{results: []search.Result{{Title: "Second source", URL: fmt.Sprintf("https://www.reuters.com/world/%d", n)}}}
	return inner.Stream(ctx, query, max)
}

func (c *stallSearchClient) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.queries...)
}

// stallRuntime is an event runtime whose single-source events search.
func stallRuntime(t *testing.T, judge *eventJudge) (*Runtime, string, string, *stallSearchClient, *routerCaptureSink) {
	t.Helper()
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	sink := newRouterCaptureSink()
	client := &stallSearchClient{}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink, HTTP: routerPageHTTP("Second source", "Full page text.")}
	return rt, owner, computer, client, sink
}

func singles(n int) []eventInput {
	var out []eventInput
	for i := 1; i <= n; i++ {
		out = append(out, capItem(fmt.Sprintf("s%d", i), fmt.Sprintf("Single report %d", i), fmt.Sprintf("https://www.bbc.co.uk/news/%d", i), ""))
		out[i-1].At = time.Now().UTC().Add(time.Duration(i-n) * time.Minute)
	}
	return out
}

// F1.
func TestEventFlushStallIndexLoadIsBoundedLoggedAndRetried(t *testing.T) {
	logs := captureLog(t)
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	shortened(t, &eventRetryBackoff, 200*time.Millisecond)

	shortened(t, &eventIndexLoadTimeout, time.Nanosecond)
	_, err := rt.resolveEvents(context.Background(), owner, computer, []eventInput{capItem("i1", "Load", "https://www.bbc.co.uk/news/1", "")})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("resolve with a slow load = %v; want deadline exceeded", err)
	}
	guardFree(t, rt, owner, computer)
	for _, want := range []string{"event layer: index_load begin", "event layer: index_load end error="} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("log lacks %q:\n%s", want, logs.String())
		}
	}

	// Through the queue: the captures wait for the retry and then resolve.
	rt.enqueueEventInputs(owner, computer, []eventInput{capItem("i2", "Queued", "https://www.bbc.co.uk/news/2", "")})
	rt.flushEventQueue(owner, computer)
	waitFor(t, "the failed flush", func() bool {
		rt.events.mu.Lock()
		defer rt.events.mu.Unlock()
		q := rt.events.queues[eventKey(owner, computer)]
		return !q.inFlight && len(q.retry) == 1
	})
	eventIndexLoadTimeout = time.Minute
	waitFor(t, "the retried flush", func() bool { return strings.Contains(logs.String(), "op=event_flush") })
	for _, want := range []string{"event layer: index_load end events=0 memberships=0 dur=", "event layer: flush begin queued=1"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("log lacks %q:\n%s", want, logs.String())
		}
	}
}

type hungReadyList struct{ *routerCaptureSink }

func (s hungReadyList) CaptureReadyList(ctx context.Context, _, _, _ string, _ int) (researchtools.CaptureReadyAnswer, error) {
	select {
	case <-ctx.Done():
		return researchtools.CaptureReadyAnswer{}, ctx.Err()
	case <-time.After(5 * time.Second):
		return researchtools.CaptureReadyAnswer{}, nil
	}
}

// F2.
func TestEventFlushStallReadyListIsBounded(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	rt.researchDeps = &researchtools.Dependencies{Captures: hungReadyList{newRouterCaptureSink()}}
	shortened(t, &eventReadyListTimeout, 100*time.Millisecond)
	started := time.Now()
	if got := rt.readyCaptureInputs(context.Background(), owner, computer); len(got) != 0 {
		t.Fatalf("ready = %v", got)
	}
	if d := time.Since(started); d > 2*time.Second {
		t.Fatalf("hung ready list held the flush %v", d)
	}
}

// hungPeers answers neighbours and then never answers a peer's read.
type hungPeers struct{ *neighbourSink }

func (s hungPeers) ReadCapture(ctx context.Context, _ string, _, _ int) (json.RawMessage, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Second):
		return nil, errors.New("slow")
	}
}

// F3.
func TestEventFlushStallUnmappedPeerReadsAreBounded(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	rt.researchDeps = &researchtools.Dependencies{Captures: hungPeers{&neighbourSink{}}}
	shortened(t, &eventUnmappedPeersTimeout, 100*time.Millisecond)
	waiting := []eventInput{capItem("p1", "One", "https://a.example.com/1", "")}
	vec := &eventVectors{near: map[string][]string{"p1": {"g1", "g2", "g3"}}}
	started := time.Now()
	rt.eventFetchUnmappedPeers(context.Background(), owner, computer, rt.eventIndexFor(owner, computer), waiting, vec)
	if d := time.Since(started); d > 2*time.Second {
		t.Fatalf("hung peer reads held the flush %v", d)
	}
}

// F4.
func TestEventFlushStallLearningColdLoadIsBoundedAndNotCached(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	shortened(t, &routerLearningLoadTimeout, 100*time.Millisecond)
	rt.routerLearningListHook = func(string) { time.Sleep(200 * time.Millisecond) }
	if _, err := rt.routerLearningSnapshot(context.Background(), owner, computer); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow cold load = %v; want deadline exceeded", err)
	}
	if loads, _, _ := rt.routerLearningCacheStatsForTest(); loads != 0 {
		t.Fatalf("a failed load was cached")
	}
	rt.routerLearningListHook = nil
	if _, err := rt.routerLearningSnapshot(context.Background(), owner, computer); err != nil {
		t.Fatalf("load after the slow one: %v", err)
	}
}

func TestRouterLearningColdLoadBoundsTailWindowAndPages(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	ctx := context.Background()
	// Seed 12 learning records and 8 corroboration attempts, then shrink the
	// cold-load window via listLearningInboxWindow directly to verify bounded
	// tail selection and chunked pagination preserve the newest records in order.
	for i := 1; i <= 12; i++ {
		rec := LearningRecord{
			DecisionID: fmt.Sprintf("dec-%02d", i),
			Stroke:     types.LearningStrokeOutcome,
			Action:     captureRouteAttachQuiet,
			SubjectRef: fmt.Sprintf("ev-%02d", i),
			Outcome:    &LearningOutcome{Success: true},
		}
		if err := rt.appendLearningRecord(ctx, owner, computer, rec); err != nil {
			t.Fatalf("append learning %d: %v", i, err)
		}
	}
	for i := 1; i <= 8; i++ {
		att := CorroborationAttempt{
			AttemptID: fmt.Sprintf("att-%02d", i),
			Lineage:   fmt.Sprintf("lin-%02d", i),
			State:     "receipt",
		}
		if err := rt.appendCorroborationAttempt(ctx, owner, computer, att, "receipt"); err != nil {
			t.Fatalf("append attempt %d: %v", i, err)
		}
	}
	// Window of 5 over 12 records paged 2 seqs at a time must return strictly seqs 8..12 in order.
	oldPage := routerLearningColdPageSize
	routerLearningColdPageSize = 2
	t.Cleanup(func() { routerLearningColdPageSize = oldPage })
	win, err := rt.listLearningInboxWindow(ctx, owner, computer, "learning", learningInbox(owner), 5)
	if err != nil {
		t.Fatalf("listLearningInboxWindow: %v", err)
	}
	if len(win) != 5 {
		t.Fatalf("window len = %d, want 5", len(win))
	}
	if win[0].InboxSeq != 8 || win[4].InboxSeq != 12 {
		t.Fatalf("window seqs = %d..%d, want 8..12", win[0].InboxSeq, win[4].InboxSeq)
	}
	// Reset cache and verify cold load through routerLearningSnapshot succeeds
	// cleanly with full counts when total records <= window.
	rt.resetRouterLearningCacheForTest()
	snap, err := rt.routerLearningSnapshot(ctx, owner, computer)
	if err != nil {
		t.Fatalf("routerLearningSnapshot: %v", err)
	}
	if snap.counts.Quiet != 12 || len(snap.records) != 12 || len(snap.attempts) != 8 {
		t.Fatalf("cold snapshot = quiet:%d recs:%d attempts:%d, want 12/12/8", snap.counts.Quiet, len(snap.records), len(snap.attempts))
	}
}

// F5 and F11.
func TestEventFlushStallCorroboratedEventsRouteBeforeSearches(t *testing.T) {
	logs := captureLog(t)
	judge := &eventJudge{answers: map[string]eventAnswer{"Second report of the quake": {target: "First report of the quake"}}}
	rt, owner, computer, client, _ := stallRuntime(t, judge)
	var researchAssignmentsAtFirstSearch int
	client.onFirst = func() {
		recs, _ := rt.store.ListInboxRecords(context.Background(), owner, computer, deskmanifest.ResearchSubbeatInbox(worldmachine.NewsroomRoleOffbeats), 0, 0)
		researchAssignmentsAtFirstSearch = len(recs)
	}
	inputs := append(singles(6),
		capItem("o1", "First report of the quake", "https://www.bbc.co.uk/news/q", ""),
		capItem("o2", "Second report of the quake", "https://www.dw.com/en/q", ""))
	report, err := rt.resolveEvents(context.Background(), owner, computer, inputs)
	if err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "first corroboration search to start", func() bool { return len(client.asked()) > 0 })
	if len(client.asked()) == 0 {
		t.Fatal("no search ran")
	}
	if researchAssignmentsAtFirstSearch != 1 {
		t.Fatalf("subbeat research assignments when the first search started = %d; the corroborated event waited behind a search", researchAssignmentsAtFirstSearch)
	}
	line := eventFlushLine(report)
	for _, want := range []string{" load_ms=", " vec_ms=", " jev_ms=", " route_ms="} {
		if !strings.Contains(line, want) {
			t.Fatalf("flush line lacks %q: %s", want, line)
		}
	}
	if !strings.Contains(logs.String(), "capture router: pass events=7 investigate=1 open=0 feed=0 search=") {
		t.Fatalf("no pass summary:\n%s", logs.String())
	}
	waitPaperPipelineIdle(t, rt)
}

// F6, and the oldest deferred search goes before a newer arrival.
func TestEventFlushStallSearchBacklogYieldsAndIsNotDropped(t *testing.T) {
	logs := captureLog(t)
	rt, owner, computer, _, _ := stallRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	client := newGatedSearchClient(nil)
	t.Cleanup(client.releaseSearch)
	rt.researchDeps.Search = client
	shortened(t, &captureRouterSearchSlice, time.Nanosecond)
	ctx := context.Background()
	report, err := rt.resolveEvents(ctx, owner, computer, singles(3))
	if err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "the oldest deferred search to start", func() bool { return len(client.asked()) >= 1 })
	if got := client.asked(); len(got) != 1 || got[0] != "Single report 1" {
		t.Fatalf("searches = %v; want the oldest only", got)
	}
	if report.Deferred != 2 || retryCount(rt, owner, computer) != 2 {
		t.Fatalf("deferred = %d, queued = %d; want 2", report.Deferred, retryCount(rt, owner, computer))
	}
	if !strings.Contains(logs.String(), "capture router: pass events=3 investigate=0 open=0 feed=0 search=1 park=0 deferred=2 dur=") {
		t.Fatalf("no pass summary:\n%s", logs.String())
	}
	guardFree(t, rt, owner, computer)
	late := capItem("late", "Single report late", "https://www.bbc.co.uk/news/late", "")
	late.At = time.Now().UTC().Add(time.Minute)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{late}); err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "the second deferred search to start", func() bool {
		got := client.asked()
		return len(got) >= 2 && got[1] == "Single report 2"
	})
	want := []string{"Single report 1", "Single report 2", "Single report 3", "Single report late"}
	for i := 0; i < 6 && len(client.asked()) < len(want); i++ {
		before := len(client.asked())
		rt.routeTouchedEvents(ctx, owner, computer, nil)
		waitPaperCondition(t, "the next deferred search to start", func() bool { return len(client.asked()) > before || len(client.asked()) >= len(want) })
	}
	if got := client.asked(); !slices.Equal(got, want) {
		t.Fatalf("searches = %v; want %v", got, want)
	}
	client.releaseSearch()
	waitPaperPipelineIdle(t, rt)
	if n := retryCount(rt, owner, computer); n != 0 {
		t.Fatalf("%d events still queued", n)
	}
}

// A candidate whose captures cannot be read spends its turn in the slice and
// then goes behind the untried ones.
func TestEventFlushStallUnreadableCandidateDoesNotBlockSearches(t *testing.T) {
	rt, owner, computer, client, sink := stallRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	shortened(t, &captureRouterSearchSlice, time.Nanosecond)
	sink.unverified["s1"] = true
	ctx := context.Background()
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(3)); err != nil {
		t.Fatal(err)
	}
	if got := client.asked(); len(got) != 0 {
		t.Fatalf("searches = %v; the unreadable candidate took the pass", got)
	}
	for _, want := range [][]string{{"Single report 2"}, {"Single report 2", "Single report 3"}} {
		before := len(client.asked())
		rt.routeTouchedEvents(ctx, owner, computer, nil)
		waitPaperCondition(t, "the readable candidate to search", func() bool {
			return len(client.asked()) > before || len(client.asked()) >= len(want)
		})
		if got := client.asked(); !slices.Equal(got, want) {
			t.Fatalf("searches = %v; want %v", got, want)
		}
	}
	waitPaperPipelineIdle(t, rt)
}

// F9. The searches find nothing, so no search capture arrives to drive the
// next pass.
func TestEventFlushStallDeferredSearchesRunWithoutNewCaptures(t *testing.T) {
	logs := captureLog(t)
	rt, owner, computer, _, _ := stallRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	client := newGatedSearchClient(nil)
	t.Cleanup(client.releaseSearch)
	rt.researchDeps.Search = client
	shortened(t, &captureRouterSearchSlice, time.Nanosecond)
	shortened(t, &eventRouteContinueDelay, 20*time.Millisecond)
	rt.enqueueEventInputs(owner, computer, singles(3))
	rt.flushEventQueue(owner, computer)
	waitPaperCondition(t, "deferred searches to run without new captures", func() bool {
		return client.callCount() == 3
	})
	if !strings.Contains(logs.String(), "event layer: flush begin queued=0") {
		t.Fatalf("deferred searches did not run on a routing-only continuation pass:\n%s", logs.String())
	}
	client.releaseSearch()
	waitPaperPipelineIdle(t, rt)
}

// F7.
func TestEventFlushStallTimedOutSearchIsTerminalWithItsReceipt(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	shortened(t, &corroborationActionDeadline, 150*time.Millisecond)
	client := &routerSearchClient{results: []search.Result{{Title: "Slow page", URL: "https://www.reuters.com/world/slow"}}}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: newRouterCaptureSink(), HTTP: &http.Client{
		Transport: routerRoundTrip(func(r *http.Request) (*http.Response, error) {
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(5 * time.Second):
				return nil, errors.New("slow")
			}
		}),
	}}
	started := time.Now()
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(started); d > 2*time.Second {
		t.Fatalf("search held the flush %v", d)
	}
	waitPaperCondition(t, "timed-out search to record its receipt and terminal outcome", func() bool {
		attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
		if err != nil || len(attempts) != 2 || attempts[1].State != types.CorroborationStateCompleted || !strings.Contains(attempts[1].Error, "deadline") {
			return false
		}
		view, ok, err := rt.captureRouterEventView(ctx, owner, computer, eventOf(t, rt, owner, computer, "s1"))
		return err == nil && ok && rt.routerEventDispositionTerminal(ctx, owner, computer, view)
	})
	waitPaperPipelineIdle(t, rt)
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil || len(attempts) != 2 || attempts[1].State != types.CorroborationStateCompleted || !strings.Contains(attempts[1].Error, "deadline") {
		t.Fatalf("attempts = %+v, %v; want claim + receipt naming the deadline", attempts, err)
	}
	if n := retryCount(rt, owner, computer); n != 0 {
		t.Fatalf("a timed-out search was queued again")
	}
	view, ok, err := rt.captureRouterEventView(ctx, owner, computer, eventOf(t, rt, owner, computer, "s1"))
	if err != nil || !ok {
		t.Fatalf("view: %v %v", ok, err)
	}
	if !rt.routerEventDispositionTerminal(ctx, owner, computer, view) {
		t.Fatal("timed-out search left no terminal disposition")
	}
	rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{view})
	waitPaperPipelineIdle(t, rt)
	if client.callCount() != 1 {
		t.Fatalf("search calls = %d; want 1", client.callCount())
	}
}

// F8.
func TestEventFlushStallDeadlineBeforeClaimClaimsNothing(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer, client, _ := stallRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	old := corroborationActionDeadline
	shortened(t, &corroborationActionDeadline, time.Nanosecond)
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
		t.Fatal(err)
	}
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil || len(attempts) != 0 || len(client.asked()) != 0 {
		t.Fatalf("attempts = %+v searches = %v err = %v; want none", attempts, client.asked(), err)
	}
	if retryCount(rt, owner, computer) != 1 {
		t.Fatal("the event was not queued for a later pass")
	}
	corroborationActionDeadline = old
	rt.routeTouchedEvents(ctx, owner, computer, nil)
	waitPaperCondition(t, "search after restoring the deadline", func() bool { return len(client.asked()) == 1 })
	waitPaperPipelineIdle(t, rt)
	if len(client.asked()) != 1 {
		t.Fatalf("searches = %v; want 1", client.asked())
	}
}

// F10.
func TestEventFlushStallRecoveryDoesNotParkDeferredCaptures(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer, client, sink := stallRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	shortened(t, &captureRouterSearchSlice, time.Nanosecond)
	n := captureRouterPoisonRetryLimit + 3
	var items []types.CaptureArrival
	for i := 1; i <= n; i++ {
		id, title, url := fmt.Sprintf("rec%d", i), fmt.Sprintf("Recovered report %d", i), fmt.Sprintf("https://www.bbc.co.uk/news/r%d", i)
		recoverySeedCapture(sink, id, title, url, "Body text.")
		items = append(items, types.CaptureArrival{CaptureID: id, Title: title, URL: url})
	}
	recoveryAppendArrival(t, rt, owner, computer, "src", items...)
	for tick := 0; tick < 60 && len(client.asked()) < n; tick++ {
		if _, err := rt.sweepCaptureRouterPendingOwner(ctx, owner, computer); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitPaperCondition(t, "all deferred recovery searches to dispatch", func() bool { return len(client.asked()) == n })
	waitPaperPipelineIdle(t, rt)
	for tick := 0; tick < 30; tick++ {
		if _, err := rt.sweepCaptureRouterPendingOwner(ctx, owner, computer); err != nil {
			t.Fatal(err)
		}
		if cursor, head := recoveryCursorHead(t, rt, owner, computer); cursor == head && head > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, it := range items {
		parked, err := rt.captureRouteCaptureParked(ctx, owner, computer, it.CaptureID)
		if err != nil || parked {
			t.Fatalf("capture %s parked=%v err=%v; a deferred search is not a poison record", it.CaptureID, parked, err)
		}
	}
	waitPaperCondition(t, "recovery cursor to advance after deferred searches settle", func() bool {
		cursor, head := recoveryCursorHead(t, rt, owner, computer)
		return cursor == head && head > 0
	})
	if got := len(client.asked()); got != n {
		t.Fatalf("searches = %v; want %d", client.asked(), n)
	}
}
