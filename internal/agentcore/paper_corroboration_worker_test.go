package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for Converged 1a Slice #2 (decoupled corroboration worker and
// hourly funnel telemetry), written before the fix:
//
//	F1  a slow/blocked host corroboration search holds routerGuard, so a
//	    corroborated 2-origin event waits behind the search instead of opening
//	    Texture in milliseconds;
//	F2  the same (eventID, generation) can dispatch a duplicate search while
//	    one is in flight;
//	F3  a stale search result that completes after its event generation changed
//	    or settled can corrupt the event or open/feed a duplicate story;
//	F4  after an async search finds a new independent origin, nothing
//	    re-triggers event resolution/routing so the event stays 1-origin and
//	    never opens Texture;
//	F5  the corroboration worker skips the verified-public IFC visibility gate
//	    and can dispatch an external search for a capture that became
//	    owner-private after the pre-dispatch claim;
//	F6  shutting the runtime down while searches are in flight leaks the
//	    workers or blocks Stop until the search deadline;
//	F7  there is no single periodically logged paper funnel line carrying
//	    captures -> events -> 2-outlet ready -> corroboration -> Texture starts
//	    -> distinct published versions.

func waitPaperCondition(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitCorroborationIdle(t *testing.T, rt *Runtime) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rt.FlushCorroborationSearches(ctx); err != nil {
		t.Fatalf("waiting for corroboration searches: %v", err)
	}
}

func waitPaperEventQueuesIdle(t *testing.T, rt *Runtime) {
	t.Helper()
	waitPaperCondition(t, "event layer queues to drain", func() bool {
		rt.events.mu.Lock()
		defer rt.events.mu.Unlock()
		for _, q := range rt.events.queues {
			if q.inFlight || len(q.items) > 0 || len(q.retry) > 0 {
				return false
			}
		}
		return true
	})
}

// waitPaperPipelineIdle joins the worker pool and any event-layer flush its
// completion triggered, so tests that mutate package-level timing vars can
// cleanup without racing an in-flight pass.
func waitPaperPipelineIdle(t *testing.T, rt *Runtime) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for i := 0; i < 40; i++ {
		if err := rt.FlushCorroborationSearches(ctx); err != nil {
			t.Fatalf("waiting for corroboration searches: %v", err)
		}
		rt.events.mu.Lock()
		busy := false
		for _, q := range rt.events.queues {
			if q.inFlight || len(q.items) > 0 || len(q.retry) > 0 {
				busy = true
				break
			}
		}
		rt.events.mu.Unlock()
		if !busy {
			// Give a just-completed worker's route pass a chance to settle;
			// a second idle check catches any newly enqueued search.
			time.Sleep(10 * time.Millisecond)
			if err := rt.FlushCorroborationSearches(ctx); err == nil {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitPaperEventQueuesIdle(t, rt)
}

func waitRouterSearchOutcomeRecorded(t *testing.T, rt *Runtime, owner, computer string) *LearningRecord {
	t.Helper()
	var found *LearningRecord
	waitPaperCondition(t, "search outcome learning record", func() bool {
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source {
				r := rec
				found = &r
				return true
			}
		}
		return false
	})
	return found
}

// gatedSearchClient blocks the first search until release (or context cancel)
// and then delegates to inner. It counts every Stream call.
type gatedSearchClient struct {
	inner    *routerSearchClient
	started  chan struct{}
	release  chan struct{}
	once     sync.Once
	mu       sync.Mutex
	calls    int
	queries  []string
	canceled chan struct{}
	onCancel sync.Once
}

func newGatedSearchClient(results []search.Result) *gatedSearchClient {
	return &gatedSearchClient{
		inner:    &routerSearchClient{results: results},
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		canceled: make(chan struct{}),
	}
}

func (c *gatedSearchClient) releaseSearch() {
	c.once.Do(func() { close(c.release) })
}

func (c *gatedSearchClient) Stream(ctx context.Context, query string, max int) (*search.Stream, error) {
	c.mu.Lock()
	c.calls++
	c.queries = append(c.queries, query)
	c.mu.Unlock()
	select {
	case <-c.started:
	default:
		close(c.started)
	}
	select {
	case <-c.release:
	case <-ctx.Done():
		c.onCancel.Do(func() { close(c.canceled) })
		return nil, ctx.Err()
	}
	return c.inner.Stream(ctx, query, max)
}

func (c *gatedSearchClient) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *gatedSearchClient) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.queries...)
}

func paperSearchIntsAttempts(t *testing.T, rt *Runtime, owner, computer string) []CorroborationAttempt {
	t.Helper()
	attempts, err := rt.CorroborationAttempts(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	return attempts
}

func paperSearchEventOrigins(t *testing.T, rt *Runtime, owner, computer, eventID string) int {
	t.Helper()
	ev, ok := rt.eventSummary(context.Background(), owner, computer, eventID)
	if !ok {
		return 0
	}
	return len(ev.Outlets)
}

// F1: a blocked corroboration search must not stop resolveEvents from routing
// a 2-origin corroborated event and opening Texture immediately.
func TestCaptureRouterCorroborationSearchDoesNotBlockRouting(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := newGatedSearchClient(nil)
	t.Cleanup(client.releaseSearch)
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink, HTTP: routerPageHTTP("Quake", "Body.")}

	searchDone := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("s1", "Quake hits the coast", "https://www.bbc.co.uk/news/s1", ""),
		})
		searchDone <- err
	}()
	select {
	case <-client.started:
	case <-time.After(5 * time.Second):
		t.Fatal("search never started")
	}
	select {
	case err := <-searchDone:
		if err != nil {
			t.Fatalf("single-source resolve: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("resolveEvents did not return after dispatching the async search")
	}

	routeDone := make(chan error, 1)
	started := time.Now()
	go func() {
		_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("o1", "First report of the quake", "https://www.bbc.co.uk/news/o1", ""),
			capItem("o2", "Second report of the quake", "https://www.dw.com/en/o2", ""),
		})
		routeDone <- err
	}()
	select {
	case err := <-routeDone:
		if err != nil {
			t.Fatalf("route corroborated event: %v", err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("resolveEvents blocked behind a corroboration search for %v", time.Since(started))
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("routing a 2-origin event took %v behind a blocked search; want milliseconds", elapsed)
	}
	reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("research requests while search still blocked = %+v, %v; want 1 assigned immediately", reqs, err)
	}
	atOpen := time.Now()
	client.releaseSearch()
	waitPaperCondition(t, "the released search to finish with its receipt", func() bool {
		attempts := paperSearchIntsAttempts(t, rt, owner, computer)
		return len(attempts) >= 2 && attempts[len(attempts)-1].State == types.CorroborationStateCompleted
	})
	if time.Since(atOpen) > 3*time.Second {
		t.Fatalf("released search did not finish cleanly: %v", time.Since(atOpen))
	}
}

// F2 + F3: the same (eventID, generation) never starts a second concurrent
// search, and a stale search result that completes after its generation
// settled is ignored without corrupting the event or opening a second story.
func TestCaptureRouterCorroborationDedupAndStaleGeneration(t *testing.T) {
	ctx := context.Background()
	t.Run("duplicate same generation is not dispatched twice", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		client := newGatedSearchClient(nil)
		t.Cleanup(client.releaseSearch)
		rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink, HTTP: routerPageHTTP("Quake", "Body.")}

		done := make(chan error, 1)
		go func() {
			_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("d1", "Quake hits the coast", "https://www.bbc.co.uk/news/d1", ""),
			})
			done <- err
		}()
		select {
		case <-client.started:
		case <-time.After(5 * time.Second):
			t.Fatal("first search never started")
		}
		if err := <-done; err != nil {
			t.Fatalf("initial resolve: %v", err)
		}
		eventID := eventOf(t, rt, owner, computer, "d1")
		view, ok, err := rt.captureRouterEventView(ctx, owner, computer, eventID)
		if err != nil || !ok {
			t.Fatalf("event view: %+v ok=%v err=%v", view, ok, err)
		}
		// Re-route the same generation several times while the search is in
		// flight: no second dispatch, no terminal park, and the guard is free.
		beforeRouted := rt.PaperFunnelTelemetryStats().EventsRouted
		for i := 0; i < 3; i++ {
			routed := make(chan struct{})
			go func() {
				defer close(routed)
				rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{view})
			}()
			select {
			case <-routed:
			case <-time.After(500 * time.Millisecond):
				t.Fatal("routeTouchedEvents blocked behind an in-flight search")
			}
		}
		if got := rt.PaperFunnelTelemetryStats().EventsRouted; got != beforeRouted {
			t.Fatalf("events_routed changed from %d to %d on repeated in-flight wait no-ops", beforeRouted, got)
		}
		if got := client.callCount(); got != 1 {
			t.Fatalf("concurrent search calls for same event generation = %d; want 1", got)
		}
		client.releaseSearch()
		waitPaperCondition(t, "search receipt", func() bool {
			attempts := paperSearchIntsAttempts(t, rt, owner, computer)
			return len(attempts) >= 2 && attempts[len(attempts)-1].State == types.CorroborationStateCompleted
		})
	})

	t.Run("stale result after generation settled is ignored", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Second report of the quake": {target: "Quake hits the coast", p: 0.96},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		client := newGatedSearchClient([]search.Result{{Title: "Stale corroboration report", URL: "https://www.reuters.com/world/stale"}})
		t.Cleanup(client.releaseSearch)
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink,
			HTTP: routerPageHTTP("Stale corroboration report", "Late report from Reuters."),
		}
		done := make(chan error, 1)
		go func() {
			_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("g1", "Quake hits the coast", "https://www.bbc.co.uk/news/g1", ""),
			})
			done <- err
		}()
		select {
		case <-client.started:
		case <-time.After(5 * time.Second):
			t.Fatal("search never started")
		}
		// A new independent origin joins while the search is in flight: the
		// event now opens Texture without waiting for the search.
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("g2", "Second report of the quake", "https://www.dw.com/en/g2", ""),
		}); err != nil {
			t.Fatalf("second origin resolve: %v", err)
		}
		reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
		if err != nil || len(reqs) != 1 {
			t.Fatalf("research requests after second origin = %+v, %v; want 1", reqs, err)
		}
		eventID := eventOf(t, rt, owner, computer, "g1")
		if got := paperSearchEventOrigins(t, rt, owner, computer, eventID); got != 2 {
			t.Fatalf("origins after second origin = %d; want 2", got)
		}
		if err := <-done; err != nil {
			t.Fatalf("initial resolve: %v", err)
		}
		client.releaseSearch()
		waitPaperCondition(t, "stale search receipt", func() bool {
			attempts := paperSearchIntsAttempts(t, rt, owner, computer)
			return len(attempts) >= 2 && attempts[len(attempts)-1].State == types.CorroborationStateCompleted
		})
		// Give any wrongly triggered re-route/flush time to appear.
		time.Sleep(100 * time.Millisecond)
		reqsAfter, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
		if err != nil || len(reqsAfter) != 1 {
			t.Fatalf("research assignments after stale result = %+v, %v; want still 1", reqsAfter, err)
		}
		if got := paperSearchEventOrigins(t, rt, owner, computer, eventID); got != 2 {
			t.Fatalf("origins after stale result = %d; want 2 (no corrupted third member)", got)
		}
		if got := client.callCount(); got != 1 {
			t.Fatalf("stale result dispatched %d searches; want 1", got)
		}
	})

	t.Run("generation change still single-origin reconciles new origin", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Same outlet update":   {target: "Quake hits the coast", p: 0.96},
			"Reuters quake update": {target: "Quake hits the coast", p: 0.96},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		client := newGatedSearchClient([]search.Result{{Title: "Reuters quake update", URL: "https://www.reuters.com/world/quake"}})
		t.Cleanup(client.releaseSearch)
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink,
			HTTP: routerPageHTTP("Reuters quake update", "Full Reuters report from the coast."),
		}
		done := make(chan error, 1)
		go func() {
			_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/r1", ""),
			})
			done <- err
		}()
		select {
		case <-client.started:
		case <-time.After(5 * time.Second):
			t.Fatal("search never started")
		}
		// Same publisher joins: origins stay 1, a new generation exists while
		// the search for the old generation is in flight.
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r2", "Same outlet update", "https://www.bbc.com/news/r2", ""),
		}); err != nil {
			t.Fatalf("same-outlet join resolve: %v", err)
		}
		if err := <-done; err != nil {
			t.Fatalf("initial resolve: %v", err)
		}
		client.releaseSearch()
		waitPaperCondition(t, "reconciled corroboration to assign research", func() bool {
			reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
			return err == nil && len(reqs) == 1
		})
		eventID := eventOf(t, rt, owner, computer, "r1")
		if got := paperSearchEventOrigins(t, rt, owner, computer, eventID); got != 2 {
			t.Fatalf("origins after reconciled search = %d; want 2", got)
		}
		if got := client.callCount(); got != 1 {
			t.Fatalf("search calls = %d; want 1", got)
		}
	})
}

// F4: when an async corroboration search finds a new independent origin, the
// event is re-routed through event resolution and reaches Texture (open)
// without any manual flush.
func TestCaptureRouterCorroborationUnblocksTextureAsynchronously(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Quake aftermath report from Reuters": {target: "Quake hits the coast", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := newGatedSearchClient([]search.Result{{
		Title: "Quake aftermath report from Reuters",
		URL:   "https://www.reuters.com/world/quake-update",
	}})
	t.Cleanup(client.releaseSearch)
	rt.researchDeps = &researchtools.Dependencies{
		Search: client, Captures: sink,
		HTTP: routerPageHTTP("Quake aftermath report from Reuters", "Full fetched Reuters reporting from the coast."),
	}
	done := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("u1", "Quake hits the coast", "https://www.bbc.co.uk/news/u1", ""),
		})
		done <- err
	}()
	select {
	case <-client.started:
	case <-time.After(5 * time.Second):
		t.Fatal("search never started")
	}
	// resolveEvents returned and the search is in flight; release it and wait
	// for the automatic event re-resolution + routing to open Texture.
	client.releaseSearch()
	if err := <-done; err != nil {
		t.Fatalf("initial resolve: %v", err)
	}
	waitPaperCondition(t, "corroboration to assign research", func() bool {
		reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
		return err == nil && len(reqs) == 1
	})
	eventID := eventOf(t, rt, owner, computer, "u1")
	ev, ok := rt.eventSummary(ctx, owner, computer, eventID)
	if !ok || len(ev.Outlets) != 2 || !ev.Corroborated || ev.SearchDiscoveredOrigins != 1 {
		t.Fatalf("event after async search = %+v; want 2 origins, corroborated, 1 search-discovered", ev)
	}
	waitPaperCondition(t, "search outcome record", func() bool {
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source &&
				rec.Outcome != nil && rec.Outcome.NewOrigins == 1 &&
				rec.Outcome.SearchDiscoveredOrigins == 1 && rec.Outcome.NaturalOrigins == 1 {
				return true
			}
		}
		return false
	})
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil || len(attempts) != 2 || attempts[0].State != types.CorroborationStateClaimed ||
		attempts[1].State != types.CorroborationStateCompleted || len(attempts[1].ResultCaptureIDs) != 1 {
		t.Fatalf("attempts = %+v, %v; want claim + completed receipt with 1 capture", attempts, err)
	}
}

type flipPrivateSink struct {
	*routerCaptureSink
	mu    sync.Mutex
	reads int
}

func (s *flipPrivateSink) ReadCapture(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error) {
	s.mu.Lock()
	s.reads++
	n := s.reads
	s.mu.Unlock()
	raw, err := s.routerCaptureSink.ReadCapture(ctx, id, from, maxChars)
	if err != nil || n < 2 {
		return raw, nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return raw, nil
	}
	out["labels"] = []string{types.OwnerPrivateLabel("capture")}
	return json.Marshal(out)
}

// F5: the owner-private visibility gate fails closed both before dispatch and
// in the async worker revalidation immediately before the external search.
func TestCaptureRouterCorroborationVisibilityGate(t *testing.T) {
	ctx := context.Background()
	t.Run("owner-private single source never searches", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		sink := newRouterCaptureSink()
		sink.labels["priv-1"] = []string{types.OwnerPrivateLabel("capture")}
		client := newGatedSearchClient(nil)
		t.Cleanup(client.releaseSearch)
		rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("priv-1", "PRIVATE DIARY TITLE", "https://www.bbc.co.uk/news/priv-1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		if got := client.callCount(); got != 0 {
			t.Fatalf("owner-private event dispatched %d searches; want 0", got)
		}
		if got := len(paperSearchIntsAttempts(t, rt, owner, computer)); got != 0 {
			t.Fatalf("owner-private event created %d corroboration attempts; want 0", got)
		}
	})

	t.Run("worker revalidation refuses capture that became owner-private", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		base := newRouterCaptureSink()
		base.items["flip-1"] = sourcegraph.CaptureItem{Item: sources.Item{
			ID: "flip-1", Title: "Public report one", URL: "https://www.bbc.co.uk/news/flip-1", Body: "Public reporting body.",
		}}
		sink := &flipPrivateSink{routerCaptureSink: base}
		client := newGatedSearchClient([]search.Result{{Title: "Must not run", URL: "https://www.reuters.com/world/no"}})
		t.Cleanup(client.releaseSearch)
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink,
			HTTP: routerPageHTTP("Must not run", "Should not fetch."),
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("flip-1", "Public report one", "https://www.bbc.co.uk/news/flip-1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		waitPaperCondition(t, "visibility-refused search receipt", func() bool {
			attempts := paperSearchIntsAttempts(t, rt, owner, computer)
			return len(attempts) >= 2 && attempts[len(attempts)-1].State == types.CorroborationStateCompleted
		})
		if got := client.callCount(); got != 0 {
			t.Fatalf("worker dispatched %d host searches for a capture that became owner-private; want 0", got)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 0 {
			t.Fatalf("private capture opened stories = %+v, %v; want 0", docs, err)
		}
	})
}

// F6: Stop cancels in-flight corroboration searches promptly and joins the
// workers without blocking on the search deadline or leaking goroutines.
func TestCaptureRouterCorroborationShutdownCancelsCleanly(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := newGatedSearchClient(nil)
	t.Cleanup(client.releaseSearch)
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
	resolveDone := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("sh1", "Quake hits the coast", "https://www.bbc.co.uk/news/sh1", ""),
		})
		resolveDone <- err
	}()
	select {
	case <-client.started:
	case <-time.After(5 * time.Second):
		t.Fatal("search never started")
	}
	if err := <-resolveDone; err != nil {
		t.Fatalf("resolveEvents after dispatch: %v", err)
	}
	stopped := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(stopped)
		rt.Stop()
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		client.releaseSearch()
		t.Fatalf("Runtime.Stop blocked %v on an in-flight corroboration search", time.Since(start))
	}
	select {
	case <-client.canceled:
	case <-time.After(time.Second):
		t.Fatal("in-flight corroboration search did not observe context cancellation on Stop")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Stop took %v; want prompt cancellation", elapsed)
	}
}

// B2: cancelling the scheduling pass context after the search was dispatched
// must not cancel the async worker's search; worker I/O is tied only to the
// worker pool/runtime lifetime. The search still completes with err == "" and
// commits its corroborated capture.
func TestCaptureRouterCorroborationIgnoresSchedulingPassCancel(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Corroborated report": {target: "Quake hits the coast", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := newGatedSearchClient([]search.Result{{
		Title: "Corroborated report",
		URL:   "https://www.reuters.com/world/scheduling-cancel",
	}})
	t.Cleanup(client.releaseSearch)
	rt.researchDeps = &researchtools.Dependencies{
		Search: client, Captures: sink,
		HTTP: routerPageHTTP("Corroborated report", "Full report from the coast."),
	}
	ctx, cancel := context.WithCancel(context.Background())
	resolveDone := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("b2", "Quake hits the coast", "https://www.bbc.co.uk/news/b2", ""),
		})
		resolveDone <- err
	}()
	select {
	case <-client.started:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("search never started")
	}
	if err := <-resolveDone; err != nil {
		cancel()
		t.Fatalf("resolveEvents: %v", err)
	}
	eventID := eventOf(t, rt, owner, computer, "b2")
	// The scheduling pass returned; cancel its context while the search is
	// still blocked, then release the search.
	cancel()
	client.releaseSearch()
	waitPaperCondition(t, "search to complete after scheduling pass cancel", func() bool {
		attempts, err := rt.CorroborationAttempts(context.Background(), owner, computer)
		if err != nil || len(attempts) != 2 || attempts[0].State != types.CorroborationStateClaimed ||
			attempts[1].State != types.CorroborationStateCompleted || attempts[1].Error != "" {
			return false
		}
		ev, ok := rt.eventSummary(context.Background(), owner, computer, eventID)
		return ok && len(ev.Outlets) == 2 && ev.Corroborated && ev.SearchDiscoveredOrigins == 1
	})
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("search calls = %d; want 1", got)
	}
	reqs, err := rt.store.ListInboxRecords(context.Background(), owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("research requests after corroborated capture = %+v, %v; want 1", reqs, err)
	}
}

type delayedSearchClient struct {
	mu    sync.Mutex
	delay time.Duration
	calls int
}

func (c *delayedSearchClient) Stream(ctx context.Context, query string, max int) (*search.Stream, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	timer := time.NewTimer(c.delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	slug := "1"
	if fields := strings.Fields(query); len(fields) > 0 {
		slug = fields[len(fields)-1]
	}
	inner := &routerSearchClient{results: []search.Result{{
		Title: "Delayed corroboration " + slug,
		URL:   "https://www.reuters.com/world/delayed-" + slug,
	}}}
	return inner.Stream(ctx, query, max)
}

func (c *delayedSearchClient) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func delayedCorroborationHTTP() *http.Client {
	return &http.Client{Transport: routerRoundTrip(func(req *http.Request) (*http.Response, error) {
		slug := strings.TrimPrefix(req.URL.Path, "/world/delayed-")
		title := "Delayed corroboration " + slug
		html := "<!doctype html><html><head><title>" + title + "</title></head><body><article><h1>" + title + "</h1><p>Full report for " + title + ".</p></article></body></html>"
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(html)),
			Request:    req,
		}, nil
	})}
}

// B1: the search deadline starts when a worker actually begins executing the
// search, and no job is claimed unless a worker slot is immediately available.
// Twelve single-source events at 150ms each on 4 workers finish inside a 400ms
// per-search deadline with zero timed-out receipts.
func TestCaptureRouterCorroborationWorkersDrainBacklogWithoutDeadlineLoss(t *testing.T) {
	ctx := context.Background()
	answers := map[string]eventAnswer{}
	for i := 1; i <= 12; i++ {
		answers[fmt.Sprintf("Delayed corroboration %d", i)] = eventAnswer{
			target: fmt.Sprintf("Single report %d", i), p: 0.96,
		}
	}
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: answers})
	sink := newRouterCaptureSink()
	client := &delayedSearchClient{delay: 150 * time.Millisecond}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink, HTTP: delayedCorroborationHTTP()}
	shortened(t, &corroborationActionDeadline, 400*time.Millisecond)
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(12)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
		completed := 0
		if err == nil {
			for _, a := range attempts {
				if a.State == types.CorroborationStateCompleted {
					completed++
				}
			}
			if client.callCount() == 12 && completed >= 12 && retryCount(rt, owner, computer) == 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for all 12 corroboration searches: calls=%d completed=%d retries=%d err=%v",
				client.callCount(), completed, retryCount(rt, owner, computer), err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitPaperPipelineIdle(t, rt)
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 24 {
		t.Fatalf("attempts = %d; want 24 (12 claims + 12 receipts)", len(attempts))
	}
	timedOut := 0
	for _, a := range attempts {
		if a.State != types.CorroborationStateCompleted {
			continue
		}
		if a.Error != "" {
			timedOut++
			t.Fatalf("receipt %s error = %q; want empty (no deadline/error)", a.AttemptID, a.Error)
		}
	}
	if timedOut != 0 {
		t.Fatalf("timed-out receipts = %d; want 0", timedOut)
	}
}

// B3: waiting for routerGuard beyond the completion write budget must not drop
// found captures. The write context is created only after acquiring the guard,
// and follow-up routing runs under a fresh runtime-scoped context.
func TestCaptureRouterCorroborationLongGuardWaitCommitsWithFreshWriteContext(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Late corroboration report": {target: "Quake hits the coast", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := newGatedSearchClient([]search.Result{{
		Title: "Late corroboration report",
		URL:   "https://www.reuters.com/world/late-guard",
	}})
	t.Cleanup(client.releaseSearch)
	fetched := make(chan struct{})
	var fetchOnce sync.Once
	pageHTTP := routerPageHTTP("Late corroboration report", "Full late report from Reuters.")
	httpClient := &http.Client{Transport: routerRoundTrip(func(r *http.Request) (*http.Response, error) {
		fetchOnce.Do(func() { close(fetched) })
		return pageHTTP.Transport.RoundTrip(r)
	})}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink, HTTP: httpClient}
	shortened(t, &corroborationCompletionWriteTimeout, 150*time.Millisecond)
	resolveDone := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("b3", "Quake hits the coast", "https://www.bbc.co.uk/news/b3", ""),
		})
		resolveDone <- err
	}()
	select {
	case <-client.started:
	case <-time.After(5 * time.Second):
		t.Fatal("search never started")
	}
	if err := <-resolveDone; err != nil {
		t.Fatalf("resolveEvents: %v", err)
	}
	eventID := eventOf(t, rt, owner, computer, "b3")

	guard := rt.routerGuardFor(owner, computer)
	guard.Lock()
	heldAt := time.Now()
	client.releaseSearch()
	select {
	case <-fetched:
	case <-time.After(5 * time.Second):
		guard.Unlock()
		t.Fatal("search page never fetched")
	}
	// Keep the guard held well past the completion write budget so the old
	// pre-lock write context would have expired before committing captures.
	if remaining := 350*time.Millisecond - time.Since(heldAt); remaining > 0 {
		time.Sleep(remaining)
	}
	guard.Unlock()
	waitPaperCondition(t, "corroborated capture committed and Texture opened after guard release", func() bool {
		attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
		if err != nil || len(attempts) != 2 || attempts[0].State != types.CorroborationStateClaimed ||
			attempts[1].State != types.CorroborationStateCompleted || attempts[1].Error != "" {
			return false
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, eventID)
		if !ok || len(ev.Outlets) != 2 || !ev.Corroborated || ev.SearchDiscoveredOrigins != 1 {
			return false
		}
		reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
		return err == nil && len(reqs) == 1
	})
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("search calls = %d; want 1", got)
	}
}

// F7: funnel counters move at each paper stage and one clean summary line
// formats/logs the whole funnel without touching the store.
func TestPaperFunnelCountersAndLine(t *testing.T) {
	ctx := context.Background()
	logs := captureLog(t)
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	if got := rt.PaperFunnelTelemetryStats(); got != (PaperFunnelStats{}) {
		t.Fatalf("fresh funnel stats = %+v; want zero", got)
	}
	rt.logPaperFunnel()
	if strings.Contains(logs.String(), "paper funnel:") {
		t.Fatalf("idle runtime logged a funnel line: %s", logs.String())
	}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("f1", "First report of the quake", "https://www.bbc.co.uk/news/f1", ""),
		capItem("f2", "Second report of the quake", "https://www.dw.com/en/f2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	// K27 Research-first: Texture does not start until subbeat Research reports.
	if got := rt.PaperFunnelTelemetryStats(); got.TwoOutletReady != 1 || got.TextureStarted != 0 {
		t.Fatalf("before research: two_outlet_ready=%d texture_started=%d; want 1 and 0", got.TwoOutletReady, got.TextureStarted)
	}
	if n := drainSubbeatResearchForTest(t, rt, owner, computer); n != 1 {
		t.Fatalf("drainSubbeatResearchForTest = %d, want 1", n)
	}
	stats := rt.PaperFunnelTelemetryStats()
	if stats.Captures != 2 {
		t.Fatalf("captures = %d; want 2", stats.Captures)
	}
	if stats.EventsRouted < 1 {
		t.Fatalf("events_routed = %d; want >= 1", stats.EventsRouted)
	}
	if stats.TwoOutletReady != 1 || stats.TextureStarted != 1 {
		t.Fatalf("two_outlet_ready=%d texture_started=%d; want 1 and 1", stats.TwoOutletReady, stats.TextureStarted)
	}
	if stats.CorroborationStarted != 0 || stats.CorroborationFound != 0 || stats.DistinctPublished != 0 {
		t.Fatalf("unexpected corroboration/publication counts: %+v", stats)
	}
	publisher := &paperPublishSpy{}
	rt.publishStoryVersion(ctx, publisher, StoryVersion{
		OwnerID: owner, ComputerID: computer, DocID: "doc-funnel", RevisionID: "rev-funnel", Revision: 1,
	})
	if publisher.Count() != 1 || rt.PaperFunnelTelemetryStats().DistinctPublished != 1 {
		t.Fatalf("distinct_published=%d publisher=%d; want 1", rt.PaperFunnelTelemetryStats().DistinctPublished, publisher.Count())
	}
	stats = rt.PaperFunnelTelemetryStats()
	line := formatPaperFunnelLine(stats)
	want := fmt.Sprintf("paper funnel: captures=2 events_routed=%d corroboration_started=0 corroboration_found=0 two_outlet_ready=1 texture_started=1 distinct_published=1 first_published=1 corroboration_deferred=0 corroboration_deferred_distinct=0 corroboration_completion_queued=0 corroboration_pending=0 corroboration_net_ms=0 corroboration_guard_wait_ms=0 corroboration_requeued_on_read_err=0", stats.EventsRouted)
	if line != want {
		t.Fatalf("funnel line = %q; want %q", line, want)
	}
	rt.logPaperFunnel()
	if !strings.Contains(logs.String(), line) {
		t.Fatalf("logPaperFunnel did not emit %q:\n%s", line, logs.String())
	}
	// Unchanged counters do not log another line.
	logged := strings.Count(logs.String(), "paper funnel:")
	rt.logPaperFunnel()
	if got := strings.Count(logs.String(), "paper funnel:"); got != logged {
		t.Fatalf("logPaperFunnel emitted an unchanged snapshot: lines %d -> %d", logged, got)
	}
	// A new version of the same story is not a distinct publication.
	rt.publishStoryVersion(ctx, publisher, StoryVersion{
		OwnerID: owner, ComputerID: computer, DocID: "doc-funnel", RevisionID: "rev-funnel-2", Revision: 2,
	})
	if got := rt.PaperFunnelTelemetryStats().DistinctPublished; got != 1 {
		t.Fatalf("distinct_published after same docID update = %d; want 1", got)
	}
	if publisher.Count() != 2 {
		t.Fatalf("publisher count after same docID update = %d; want 2", publisher.Count())
	}
	rt.logPaperFunnel()
	if got := strings.Count(logs.String(), "paper funnel:"); got != logged {
		t.Fatalf("same-doc version update logged an unchanged funnel line: lines %d -> %d", logged, got)
	}
	rt.publishStoryVersion(ctx, publisher, StoryVersion{
		OwnerID: owner, ComputerID: computer, DocID: "doc-funnel-other", RevisionID: "rev-funnel-other", Revision: 1,
	})
	if got := rt.PaperFunnelTelemetryStats().DistinctPublished; got != 2 {
		t.Fatalf("distinct_published after a second docID = %d; want 2", got)
	}
	rt.logPaperFunnel()
	if got := strings.Count(logs.String(), "paper funnel:"); got != logged+1 {
		t.Fatalf("changed funnel did not log exactly one new line: lines %d -> %d", logged, got)
	}
	if !strings.Contains(logs.String(), "distinct_published=2") {
		t.Fatalf("changed funnel line lacks distinct_published=2:\n%s", logs.String())
	}
}

type paperPublishSpy struct {
	mu        sync.Mutex
	published int
}

// PublishVersion answers revision 1 and 2 as a story's first publication.
func (p *paperPublishSpy) PublishVersion(_ context.Context, v StoryVersion) (bool, error) {
	p.mu.Lock()
	p.published++
	p.mu.Unlock()
	return v.Revision <= 2, nil
}

func (p *paperPublishSpy) PublishVerdicts(context.Context, types.StoryVerdictsRequest) error {
	return nil
}

func (p *paperPublishSpy) Count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.published
}

// F7: the periodic logger emits one summary line per interval only when a
// counter has moved, and stops cleanly with the runtime.
func TestPaperFunnelPeriodicLogger(t *testing.T) {
	old := paperFunnelLogInterval
	paperFunnelLogInterval = 20 * time.Millisecond
	t.Cleanup(func() { paperFunnelLogInterval = old })
	logs := captureLog(t)
	rt, _ := testRuntime(t)
	ctx := context.Background()
	rt.startPaperFunnelLogger(ctx)
	rt.paperFunnel.captures.Add(1)
	waitPaperCondition(t, "periodic paper funnel line", func() bool {
		return strings.Contains(logs.String(), "paper funnel: captures=1 ")
	})
	lines := strings.Count(logs.String(), "paper funnel:")
	time.Sleep(80 * time.Millisecond)
	if got := strings.Count(logs.String(), "paper funnel:"); got != lines {
		t.Fatalf("periodic logger repeated an unchanged snapshot: %d lines -> %d", lines, got)
	}
	rt.stopPaperFunnelLogger()
	rt.Stop()
}
