package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcefetch"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for Paper Pass #2 Wave P1 (the corroboration worker convoy),
// written before the fix:
//
//	P1  a finished search keeps its worker slot while it waits for routerGuard,
//	    so a long event flush stops all corroboration;
//	P2  with every slot busy the router still writes a durable forecast per
//	    search candidate and repeats it for the whole search slice, or stops
//	    routing the other actions of the pass;
//	P3  a visibility refusal, forecast failure or claim failure after the slot
//	    was reserved leaks the slot;
//	P4  a failed event-view read at completion records the search as terminal
//	    and drops the fetched captures; or retries for ever;
//	P5  search and event membership derive a capture's origin from different
//	    text, so a wire copy counts as an origin on one side only;
//	P6  shutdown leaves completions unapplied or goroutines behind;
//	P7  the funnel cannot separate guard wait from network time, distinct from
//	    repeated deferrals, or first publication from updates.

// convoySearchClient holds every search until released, then answers each with
// its own new independent page.
type convoySearchClient struct {
	release chan struct{}
	once    sync.Once
	calls   atomic.Int32
}

func (c *convoySearchClient) releaseSearch() { c.once.Do(func() { close(c.release) }) }

func (c *convoySearchClient) callCount() int { return int(c.calls.Load()) }

func (c *convoySearchClient) Stream(ctx context.Context, query string, max int) (*search.Stream, error) {
	n := c.calls.Add(1)
	select {
	case <-c.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	inner := &routerSearchClient{results: []search.Result{{Title: "Second source", URL: fmt.Sprintf("https://www.reuters.com/world/second-%d", n)}}}
	return inner.Stream(ctx, query, max)
}

// convoyRuntime is an event runtime whose single-source events search through
// a gate and find one new independent page.
func convoyRuntime(t *testing.T, judge *eventJudge) (*Runtime, string, string, *convoySearchClient) {
	t.Helper()
	rt, owner, computer := eventRuntime(t, judge)
	t.Cleanup(rt.stopEventLayer)
	client := &convoySearchClient{release: make(chan struct{})}
	t.Cleanup(client.releaseSearch)
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: newRouterCaptureSink(), HTTP: routerPageHTTP("Second source", "Full page text.")}
	return rt, owner, computer, client
}

func convoyFreeSlots(rt *Runtime, owner, computer string) int {
	var held []*corroborationReservation
	for {
		res, ok := rt.reserveCorroborationSlot(owner, computer)
		if !ok {
			break
		}
		held = append(held, res)
	}
	for _, res := range held {
		res.release()
	}
	return len(held)
}

func convoyForecasts(t *testing.T, rt *Runtime, owner, computer, action string) int {
	t.Helper()
	n := 0
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.Stroke == types.LearningStrokeForecast && rec.Action == action {
			n++
		}
	}
	return n
}

func convoyCompletedReceipts(t *testing.T, rt *Runtime, owner, computer string) int {
	t.Helper()
	n := 0
	for _, a := range paperSearchIntsAttempts(t, rt, owner, computer) {
		if a.State == types.CorroborationStateCompleted {
			n++
		}
	}
	return n
}

// P1.
func TestCorroborationSlotIsFreedWhileCompletionsWaitForTheGuard(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer, client := convoyRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	if _, err := rt.resolveEvents(ctx, owner, computer, singles(corroborationSearchWorkers)); err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "all workers searching", func() bool { return client.callCount() == corroborationSearchWorkers })

	guard := rt.routerGuardFor(owner, computer)
	guard.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			guard.Unlock()
		}
	}
	defer unlock()
	client.releaseSearch()
	waitPaperCondition(t, "every worker slot free while the guard is held", func() bool {
		return convoyFreeSlots(rt, owner, computer) == corroborationSearchWorkers &&
			rt.PaperFunnelTelemetryStats().CorroborationPending == int64(corroborationSearchWorkers)
	})
	if got := convoyCompletedReceipts(t, rt, owner, computer); got != 0 {
		t.Fatalf("receipts written without the guard = %d; want 0", got)
	}
	if got := rt.PaperFunnelTelemetryStats().CorroborationPending; got != int64(corroborationSearchWorkers) {
		t.Fatalf("pending completions = %d; want %d", got, corroborationSearchWorkers)
	}
	// Hold the guard long enough for the guard wait to be measurable.
	time.Sleep(30 * time.Millisecond)

	// The pass that holds the guard applies the waiting completions first and
	// starts one more search on a free slot.
	if _, err := rt.resolveEventsWithOptions(ctx, owner, computer, singles(corroborationSearchWorkers+1)[corroborationSearchWorkers:], eventResolveOptions{Route: true}); err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "the extra search", func() bool { return client.callCount() == corroborationSearchWorkers+1 })
	if got := convoyCompletedReceipts(t, rt, owner, computer); got < corroborationSearchWorkers {
		t.Fatalf("receipts after a pass = %d; want >= %d", got, corroborationSearchWorkers)
	}
	stats := rt.PaperFunnelTelemetryStats()
	if stats.CorroborationCompletionQueued < int64(corroborationSearchWorkers) || stats.CorroborationGuardWaitMs < 30 {
		t.Fatalf("stats = %+v; want queued completions and guard wait", stats)
	}
	unlock()
	waitPaperPipelineIdle(t, rt)
	if got := rt.PaperFunnelTelemetryStats().CorroborationPending; got != 0 {
		t.Fatalf("pending completions after drain = %d; want 0", got)
	}
}

// P2.
func TestCorroborationSaturationWritesNoForecastAndKeepsRouting(t *testing.T) {
	ctx := context.Background()
	logs := captureLog(t)
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake", p: 0.96},
	}}
	rt, owner, computer, client := convoyRuntime(t, judge)
	var held []*corroborationReservation
	for i := 0; i < corroborationSearchWorkers; i++ {
		res, ok := rt.reserveCorroborationSlot(owner, computer)
		if !ok {
			t.Fatalf("reservation %d refused", i)
		}
		held = append(held, res)
	}
	defer func() {
		for _, res := range held {
			res.release()
		}
	}()

	inputs := append(singles(3),
		capItem("o1", "First report of the quake", "https://www.bbc.co.uk/news/o1", ""),
		capItem("o2", "Second report of the quake", "https://www.dw.com/en/o2", ""),
	)
	report, err := rt.resolveEvents(ctx, owner, computer, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if got := convoyForecasts(t, rt, owner, computer, captureRouteSearch1Source); got != 0 {
		t.Fatalf("search forecasts written with no free slot = %d; want 0", got)
	}
	if got := len(paperSearchIntsAttempts(t, rt, owner, computer)); got != 0 {
		t.Fatalf("claims = %d; want 0", got)
	}
	if got := convoyForecasts(t, rt, owner, computer, captureRouteResearch); got != 1 {
		t.Fatalf("research forecasts in the saturated pass = %d; want 1", got)
	}
	if client.callCount() != 0 || report.Deferred != 3 || retryCount(rt, owner, computer) != 3 {
		t.Fatalf("calls=%d deferred=%d retries=%d; want 0, 3, 3", client.callCount(), report.Deferred, retryCount(rt, owner, computer))
	}
	rt.routerRetryMu.Lock()
	for id, view := range rt.routerRetry[eventKey(owner, computer)] {
		if view.SearchTries != 0 {
			t.Errorf("deferred event %s SearchTries = %d; saturation is not a try", id, view.SearchTries)
		}
	}
	rt.routerRetryMu.Unlock()
	if got := strings.Count(logs.String(), "search workers busy"); got != 1 {
		t.Fatalf("saturation log lines = %d; want 1 per pass:\n%s", got, logs.String())
	}
	stats := rt.PaperFunnelTelemetryStats()
	if stats.CorroborationDeferred != 3 || stats.CorroborationDeferredDistinct != 3 {
		t.Fatalf("deferred=%d distinct=%d; want 3 and 3", stats.CorroborationDeferred, stats.CorroborationDeferredDistinct)
	}
	rt.routeTouchedEvents(ctx, owner, computer, nil)
	stats = rt.PaperFunnelTelemetryStats()
	if stats.CorroborationDeferred != 6 || stats.CorroborationDeferredDistinct != 3 {
		t.Fatalf("after a second saturated pass deferred=%d distinct=%d; want 6 and 3", stats.CorroborationDeferred, stats.CorroborationDeferredDistinct)
	}
}

// P3.
func TestCorroborationReservationNeverLeaks(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		break_ func(t *testing.T, rt *Runtime)
	}{
		{"forecast write fails", func(t *testing.T, rt *Runtime) {
			rt.routerLearningWriteFail = func(string) error { return errors.New("injected write failure") }
		}},
		{"claim write fails", func(t *testing.T, rt *Runtime) {
			rt.routerLearningWriteFail = func(id string) error {
				if strings.Contains(id, "corroboration") || strings.Contains(id, "claim") {
					return errors.New("injected claim failure")
				}
				return nil
			}
		}},
		{"visibility refused", func(t *testing.T, rt *Runtime) {
			rt.researchDeps.Captures = nil
		}},
		{"claim deadline already spent", func(t *testing.T, rt *Runtime) {
			shortened(t, &corroborationActionDeadline, time.Nanosecond)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, owner, computer, client := convoyRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
			tc.break_(t, rt)
			for i := 0; i < 2; i++ {
				if _, err := rt.resolveEvents(ctx, owner, computer, singles(corroborationSearchWorkers+2)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "claim write fails" && convoyForecasts(t, rt, owner, computer, captureRouteSearch1Source) == 0 {
				t.Fatal("the claim was never reached: no search forecast was written")
			}
			if client.callCount() != 0 {
				t.Fatalf("searches = %d; want 0", client.callCount())
			}
			if got := convoyFreeSlots(rt, owner, computer); got != corroborationSearchWorkers {
				t.Fatalf("free slots = %d; want %d", got, corroborationSearchWorkers)
			}
			waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if err := rt.FlushCorroborationSearches(waitCtx); err != nil {
				t.Fatalf("active jobs leaked: %v", err)
			}
		})
	}
}

// P4.
func TestCorroborationViewReadFailureKeepsFetchedCaptures(t *testing.T) {
	ctx := context.Background()
	judge := func() *eventJudge {
		return &eventJudge{answers: map[string]eventAnswer{
			"Second source": {target: "Single report 1", p: 0.96},
		}}
	}
	t.Run("transient", func(t *testing.T) {
		shortened(t, &corroborationCompletionRetryDelay, 10*time.Millisecond)
		rt, owner, computer, client := convoyRuntime(t, judge())
		var reads atomic.Int32
		rt.routerCompletionViewFail = func(string) error {
			if reads.Add(1) <= 2 {
				return errors.New("injected read failure")
			}
			return nil
		}
		client.releaseSearch()
		if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
			t.Fatal(err)
		}
		waitPaperCondition(t, "the corroborated research assignment", func() bool {
			reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
			return err == nil && len(reqs) == 1
		})
		waitPaperPipelineIdle(t, rt)
		if reads.Load() != 3 || client.callCount() != 1 {
			t.Fatalf("view reads=%d searches=%d; want 3 and 1", reads.Load(), client.callCount())
		}
		if got := len(paperSearchIntsAttempts(t, rt, owner, computer)); got != 2 {
			t.Fatalf("attempt records = %d; want one claim and one receipt", got)
		}
		if got := rt.PaperFunnelTelemetryStats().CorroborationRequeuedOnReadErr; got != 2 {
			t.Fatalf("requeued_on_read_err = %d; want 2", got)
		}
	})
	t.Run("permanent", func(t *testing.T) {
		shortened(t, &corroborationCompletionRetryDelay, 10*time.Millisecond)
		logs := captureLog(t)
		rt, owner, computer, client := convoyRuntime(t, judge())
		var reads atomic.Int32
		rt.routerCompletionViewFail = func(string) error {
			reads.Add(1)
			return errors.New("injected read failure")
		}
		client.releaseSearch()
		if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
			t.Fatal(err)
		}
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := rt.FlushCorroborationSearches(waitCtx); err != nil {
			t.Fatalf("completion never settled: %v", err)
		}
		if reads.Load() != int32(corroborationCompletionAttempts) {
			t.Fatalf("view reads = %d; want %d", reads.Load(), corroborationCompletionAttempts)
		}
		if got := rt.PaperFunnelTelemetryStats().CorroborationRequeuedOnReadErr; got != int64(corroborationCompletionAttempts-1) {
			t.Fatalf("requeued_on_read_err = %d", got)
		}
		if !strings.Contains(logs.String(), "fetched captures not ingested") {
			t.Fatalf("the give-up was not logged:\n%s", logs.String())
		}
		waitPaperCondition(t, "the outcome", func() bool {
			return waitRouterSearchOutcomeCount(t, rt, owner, computer) == 1
		})
	})
}

func waitRouterSearchOutcomeCount(t *testing.T, rt *Runtime, owner, computer string) int {
	t.Helper()
	n := 0
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source {
			n++
		}
	}
	return n
}

// corpusdCaptureSink answers ReadCapture as corpusd does for a block capture:
// the stored title and blocks with their kinds, and no flat body, under
// canonical capture ids.
type corpusdCaptureSink struct{ *routerCaptureSink }

func (s corpusdCaptureSink) WriteCaptures(_ context.Context, owner, _ string, items []sourcegraph.CaptureItem) (sourcegraph.CaptureWriteResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out sourcegraph.CaptureWriteResult
	for _, item := range items {
		id, err := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, owner, objectgraph.StableSuffixFromKey(item.URL))
		if err != nil {
			return out, err
		}
		s.items[id] = item
		out.New++
		out.CaptureIDs = append(out.CaptureIDs, id)
		out.Captured = append(out.Captured, sourcegraph.CapturedItem{CaptureID: id, Title: item.Title, URL: item.URL, Metadata: item.Metadata})
	}
	return out, nil
}

func (s corpusdCaptureSink) ReadCapture(_ context.Context, id string, fromBlock, maxChars int) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok {
		return nil, researchtools.ErrCaptureNotFound
	}
	if fromBlock < 0 {
		fromBlock = 0
	}
	var blocks []sourcefetch.Block
	truncated := false
	nextBlock := 0
	chars := 0
	for i := fromBlock; i < len(item.Blocks); i++ {
		n := len([]rune(item.Blocks[i].Text))
		if maxChars > 0 && len(blocks) > 0 && chars+n > maxChars {
			truncated = true
			nextBlock = i
			break
		}
		chars += n
		blocks = append(blocks, item.Blocks[i])
	}
	return json.Marshal(map[string]any{
		"capture_id": id, "url": item.URL, "title": item.Title,
		"doc_hash": sourcefetch.DocHash(item.Blocks), "blocks": blocks,
		"truncated": truncated, "next_block": nextBlock, "labels": []string{},
	})
}

// P5: one corroboration search's page resolves to the same origin at the
// search, the event membership, the EvidencePacket and the publish gate. Only
// the stored capture's text decides: a search snippet naming a wire does not
// make a page's own reporting a wire copy.
func TestOriginParityFromSearchThroughPublishGate(t *testing.T) {
	const apLead = "AP - The quake hit the coast on Monday, officials in the region said, and rescue teams were sent to the towns."
	const ownLead = "The quake hit the coast on Monday, officials in the region told our reporters, and rescue teams were sent to the towns."
	longHeading := "Breaking News " + strings.Repeat("coverage update ", 450)
	for _, tc := range []struct {
		name, snippet, heading, body, wantOrigin string
	}{
		{"wire dateline after the headline", "A plain snippet.", "Second source", apLead, "wire:associated-press"},
		{"wire dateline after oversized heading exceeding preview budgets", "A plain snippet.", longHeading, apLead, "wire:associated-press"},
		{"wire only in the search snippet", "COAST (AFP) The quake hit.", "Second source", ownLead, "reuters.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			judge := &eventJudge{answers: map[string]eventAnswer{"Second source": {target: "First report", p: 0.96}}}
			rt, owner, computer := eventRuntime(t, judge)
			t.Cleanup(rt.stopEventLayer)
			sink := corpusdCaptureSink{newRouterCaptureSink()}
			pageHTTP := routerPageHTTP(tc.heading, tc.body)
			if tc.heading != "Second source" {
				htmlBody := "<!doctype html><html><head><title>Second source</title></head><body><article><h1>" + tc.heading + "</h1><p>" + tc.body + "</p></article></body></html>"
				pageHTTP = &http.Client{Transport: routerRoundTrip(func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
						Body:       io.NopCloser(strings.NewReader(htmlBody)),
						Request:    req,
					}, nil
				})}
			}
			rt.researchDeps = &researchtools.Dependencies{
				Search:   &routerSearchClient{results: []search.Result{{Title: "Second source", URL: "https://www.reuters.com/world/parity", Snippet: tc.snippet}}},
				Captures: sink, HTTP: pageHTTP,
			}
			rt.SetTextureCaptures(researchtools.NewTextureCaptures(sink, computer))
			// The first carrier: another publisher with the AP copy.
			written, err := sink.WriteCaptures(ctx, owner, computer, []sourcegraph.CaptureItem{{
				Item:   sources.Item{Title: "First report", URL: "https://www.bbc.co.uk/news/first"},
				Blocks: []sourcefetch.Block{{ID: "b1", Kind: sourcefetch.KindParagraph, Text: apLead}},
			}})
			if err != nil || len(written.CaptureIDs) != 1 {
				t.Fatalf("seed capture: %+v, %v", written, err)
			}
			firstID := written.CaptureIDs[0]

			// Search, for an event one other outlet reported: with none, it
			// would need two outlets and read no lone page.
			reported := map[string]bool{"example-daily.com": true}
			_, origins, _, captured, err := rt.dispatchCorroborationSearch(ctx, owner, computer, "search:parity", "quake", corroborationSubject{Headline: "quake"}, reported, reported)
			if err != nil || len(captured) != 1 {
				t.Fatalf("captured = %+v, %v", captured, err)
			}
			if len(origins) != 1 || !origins[tc.wantOrigin] {
				t.Fatalf("search origins = %v; want %q", origins, tc.wantOrigin)
			}

			// Event membership.
			second := captured[0]
			if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem(firstID, "First report", "https://www.bbc.co.uk/news/first", apLead),
				{Item: second, SourceID: sourcegraph.ReadSourceID, At: time.Now().UTC(), Research: true},
			}); err != nil {
				t.Fatal(err)
			}
			member, ok, err := rt.store.EventMembershipOf(ctx, owner, computer, second.CaptureID)
			if err != nil || !ok {
				t.Fatalf("membership: %v, %v", ok, err)
			}
			if _, got := eventMembershipCountedOrigin(member); got != tc.wantOrigin {
				t.Fatalf("membership origin = %q; want %q", got, tc.wantOrigin)
			}

			// EvidencePacket.
			firstMember, ok, err := rt.store.EventMembershipOf(ctx, owner, computer, firstID)
			if err != nil || !ok || firstMember.EventID != member.EventID {
				t.Fatalf("first membership = %+v, %v, %v; want event %s", firstMember, ok, err, member.EventID)
			}
			packet, _ := rt.buildEvidencePacket(ctx, owner, computer, eventShadowView{
				EventID: member.EventID, Members: []store.EventMembership{firstMember, member},
			}, "decision", map[string]routerCaptureMeta{})
			evidence := map[string]string{}
			for _, c := range packet.Captures {
				evidence[c.CaptureID] = c.Origin
			}
			if evidence[firstID] != "wire:associated-press" || evidence[second.CaptureID] != tc.wantOrigin {
				t.Fatalf("evidence origins = %v; want %q for the second", evidence, tc.wantOrigin)
			}

			// Publish gate.
			publishers, gateOrigins, _, err := rt.citedProvenanceInScope(ctx, owner, computer, "doc-parity",
				wm6StoryRevision("rev-parity", "doc-parity", "Quake", firstID, second.CaptureID))
			if err != nil {
				t.Fatal(err)
			}
			wantOrigins := map[string]bool{"wire:associated-press": true, tc.wantOrigin: true}
			if len(publishers) != 2 || len(gateOrigins) != len(wantOrigins) {
				t.Fatalf("gate publishers=%v origins=%v; want 2 publishers and %v", publishers, gateOrigins, wantOrigins)
			}
			for _, o := range gateOrigins {
				if !wantOrigins[o] {
					t.Fatalf("gate origins = %v; want %v", gateOrigins, wantOrigins)
				}
			}
		})
	}
}

// The membership's wire origin stands when the stored text no longer names it.
func TestOriginOfAWireMembershipIsNeverReplacedByItsPublisher(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	sink := corpusdCaptureSink{newRouterCaptureSink()}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	written, err := sink.WriteCaptures(ctx, owner, computer, []sourcegraph.CaptureItem{{
		Item:   sources.Item{Title: "Report", URL: "https://www.bbc.co.uk/news/x"},
		Blocks: []sourcefetch.Block{{ID: "b1", Kind: sourcefetch.KindParagraph, Text: "Plain text."}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := rt.buildEvidencePacket(ctx, owner, computer, eventShadowView{EventID: "e", Members: []store.EventMembership{{
		CaptureID: written.CaptureIDs[0], URL: "https://www.bbc.co.uk/news/x", Outlet: "bbc.co.uk", Origin: "wire:afp",
	}}}, "decision", map[string]routerCaptureMeta{})
	if len(packet.Captures) != 1 || packet.Captures[0].Origin != "wire:afp" {
		t.Fatalf("evidence = %+v; want origin wire:afp", packet.Captures)
	}
}

type failingContinuationCaptureSink struct {
	corpusdCaptureSink
	failFromBlock int
}

func (s failingContinuationCaptureSink) ReadCapture(ctx context.Context, id string, fromBlock, maxChars int) (json.RawMessage, error) {
	if s.failFromBlock > 0 && fromBlock >= s.failFromBlock {
		return nil, errors.New("injected continuation read error")
	}
	return s.corpusdCaptureSink.ReadCapture(ctx, id, fromBlock, maxChars)
}

func TestOriginCaptureLeadPaginatesPast16PagesAndFailsClosedOnError(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	sink := corpusdCaptureSink{newRouterCaptureSink()}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	const apLead = "AP - After twenty headings, the dateline is still discovered."
	blocks := make([]sourcefetch.Block, 0, 21)
	bigHeading := strings.Repeat("Heading text ", 180) // >2000 runes so each heading fills one 2000-char page
	for i := 0; i < 20; i++ {
		blocks = append(blocks, sourcefetch.Block{ID: fmt.Sprintf("h%d", i), Kind: sourcefetch.KindHeading, Text: bigHeading})
	}
	blocks = append(blocks, sourcefetch.Block{ID: "p1", Kind: sourcefetch.KindParagraph, Text: apLead})
	written, err := sink.WriteCaptures(ctx, owner, computer, []sourcegraph.CaptureItem{{
		Item:   sources.Item{Title: "Deep Headings", URL: "https://www.reuters.com/world/deep-headings"},
		Blocks: blocks,
	}})
	if err != nil || len(written.CaptureIDs) != 1 {
		t.Fatalf("seed capture: %+v, %v", written, err)
	}
	id := written.CaptureIDs[0]

	meta := rt.readRouterCaptureMeta(ctx, id, nil)
	if !meta.Verified || !meta.Public {
		t.Fatalf("meta = %+v; want verified public", meta)
	}
	if prov := captureProvenanceForRecord(meta.URL, "", meta.Title, meta.Lead); prov.Origin != "wire:associated-press" {
		t.Fatalf("origin after 20 heading pages = %q (lead=%q); want wire:associated-press", prov.Origin, meta.Lead)
	}

	rt.researchDeps.Captures = failingContinuationCaptureSink{corpusdCaptureSink: sink, failFromBlock: 2}
	failedMeta := rt.readRouterCaptureMeta(ctx, id, nil)
	if failedMeta.Verified || failedMeta.Lead != "" {
		t.Fatalf("failed continuation meta = %+v; want unverified empty lead (fail closed)", failedMeta)
	}
}

// P6.
func TestCorroborationStopDrainsCompletionsWithoutLeaks(t *testing.T) {
	ctx := context.Background()
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard held=%v", held), func(t *testing.T) {
			rt, owner, computer, client := convoyRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
			if _, err := rt.resolveEvents(ctx, owner, computer, singles(corroborationSearchWorkers)); err != nil {
				t.Fatal(err)
			}
			waitPaperCondition(t, "searching", func() bool { return client.callCount() == corroborationSearchWorkers })
			guard := rt.routerGuardFor(owner, computer)
			if held {
				guard.Lock()
				client.releaseSearch()
				waitPaperCondition(t, "queued completions", func() bool {
					return rt.PaperFunnelTelemetryStats().CorroborationPending == int64(corroborationSearchWorkers)
				})
			}
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				rt.Stop()
			}()
			if held {
				select {
				case <-stopped:
					t.Fatal("Stop returned with completions still waiting for the guard")
				case <-time.After(100 * time.Millisecond):
				}
				guard.Unlock()
			}
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Fatal("Stop did not return")
			}
			if got := convoyCompletedReceipts(t, rt, owner, computer); got != corroborationSearchWorkers {
				t.Fatalf("receipts after Stop = %d; want %d", got, corroborationSearchWorkers)
			}
			waitPaperCondition(t, "no corroboration goroutine left", func() bool {
				var b strings.Builder
				_ = pprof.Lookup("goroutine").WriteTo(&b, 2)
				return !strings.Contains(b.String(), "runCorroborationSearch") && !strings.Contains(b.String(), "drainCorroborationCompletions")
			})
		})
	}
}

// P7.
func TestCorroborationPaperFunnelFirstPublished(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	publisher := &paperPublishSpy{}
	for _, v := range []struct {
		doc string
		rev int
	}{{"new", 2}, {"new", 2}, {"new", 3}, {"old", 3}} {
		rt.publishStoryVersion(context.Background(), publisher, StoryVersion{
			OwnerID: owner, ComputerID: computer, DocID: v.doc, RevisionID: fmt.Sprintf("%s-%d", v.doc, v.rev), Revision: v.rev,
		})
	}
	stats := rt.PaperFunnelTelemetryStats()
	if stats.DistinctPublished != 2 || stats.FirstPublished != 1 {
		t.Fatalf("distinct=%d first=%d; want 2 and 1", stats.DistinctPublished, stats.FirstPublished)
	}
	if line := formatPaperFunnelLine(stats); !strings.Contains(line, "first_published=1") {
		t.Fatalf("line = %q", line)
	}
}

// The completion bound is exact: searching plus queued never passes it,
// however many workers finish together, and every path gives the unit back.
func TestCorroborationCompletionBoundIsReservedAtDispatch(t *testing.T) {
	ctx := context.Background()
	key := func(owner, computer string) string { return corroborationPoolKey(owner, computer) }
	counts := func(rt *Runtime, k string) (reserved, pending int) {
		p := &rt.routerSearchPool
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.reserved[k], len(p.pending[k])
	}

	t.Run("workers finishing together", func(t *testing.T) {
		const bound = 6
		boundCorroborationCompletions(t, bound)
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		t.Cleanup(rt.stopEventLayer)
		k := key(owner, computer)
		var granted atomic.Int32
		var wg sync.WaitGroup
		var mu sync.Mutex
		var queued []*corroborationReservation
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := 0; n < 200; n++ {
					res, ok := rt.reserveCorroborationSlot(" "+owner+" ", computer)
					if !ok {
						continue
					}
					granted.Add(1)
					// What a worker does when its search ends.
					rt.freeCorroborationSlot()
					rt.queueCorroborationCompletion(&corroborationCompletion{job: &corroborationSearchJob{ownerID: owner, computerID: computer}})
					mu.Lock()
					queued = append(queued, res)
					mu.Unlock()
					if reserved, pending := counts(rt, k); reserved > bound || pending > reserved {
						t.Errorf("reserved=%d pending=%d; bound %d", reserved, pending, bound)
					}
				}
			}()
		}
		wg.Wait()
		if reserved, pending := counts(rt, k); granted.Load() != bound || reserved != bound || pending != bound {
			t.Fatalf("granted=%d reserved=%d pending=%d; want %d each", granted.Load(), reserved, pending, bound)
		}
		// Unused release gives the unit and the job back.
		for _, res := range queued {
			res.done = true
		}
		rt.takeCorroborationCompletions(owner, computer, true)
		for range queued {
			rt.finishCorroborationJob(k)
		}
		if reserved, _ := counts(rt, k); reserved != 0 {
			t.Fatalf("reserved after finish = %d", reserved)
		}
		res, ok := rt.reserveCorroborationSlot(owner, computer)
		if !ok {
			t.Fatal("no reservation after the queue drained")
		}
		res.release()
		res.release()
		if reserved, _ := counts(rt, k); reserved != 0 {
			t.Fatalf("reserved after release = %d", reserved)
		}
	})

	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("apply stop=%v", stop), func(t *testing.T) {
			boundCorroborationCompletions(t, 2)
			rt, owner, computer, client := convoyRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
			k := key(owner, computer)
			guard := rt.routerGuardFor(owner, computer)
			if _, err := rt.resolveEvents(ctx, owner, computer, singles(4)); err != nil {
				t.Fatal(err)
			}
			waitPaperCondition(t, "two searches", func() bool { return client.callCount() == 2 })
			guard.Lock()
			client.releaseSearch()
			waitPaperCondition(t, "two queued", func() bool { _, pending := counts(rt, k); return pending == 2 })
			if _, ok := rt.reserveCorroborationSlot(owner, computer); ok {
				t.Fatal("reserved past the bound with every worker slot free")
			}
			done := make(chan struct{})
			if stop {
				go func() { defer close(done); rt.Stop() }()
			} else {
				close(done)
			}
			guard.Unlock()
			<-done
			waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := rt.FlushCorroborationSearches(waitCtx); err != nil {
				t.Fatal(err)
			}
			waitPaperCondition(t, "every unit returned", func() bool { r, p := counts(rt, k); return r == 0 && p == 0 })
		})
	}

	t.Run("a view-read retry keeps its unit", func(t *testing.T) {
		boundCorroborationCompletions(t, 1)
		shortened(t, &corroborationCompletionRetryDelay, 200*time.Millisecond)
		rt, owner, computer, client := convoyRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		k := key(owner, computer)
		var reads atomic.Int32
		rt.routerCompletionViewFail = func(string) error {
			if reads.Add(1) == 1 {
				return errors.New("injected read failure")
			}
			return nil
		}
		client.releaseSearch()
		if _, err := rt.resolveEvents(ctx, owner, computer, singles(1)); err != nil {
			t.Fatal(err)
		}
		waitPaperCondition(t, "the requeue", func() bool { return rt.PaperFunnelTelemetryStats().CorroborationRequeuedOnReadErr == 1 })
		if reserved, _ := counts(rt, k); reserved != 1 {
			t.Fatalf("reserved while retrying = %d; want 1", reserved)
		}
		if _, ok := rt.reserveCorroborationSlot(owner, computer); ok {
			t.Fatal("reserved past the bound during a retry")
		}
		waitPaperPipelineIdle(t, rt)
		if reserved, _ := counts(rt, k); reserved != 0 {
			t.Fatalf("reserved after the retry = %d", reserved)
		}
	})
}

func boundCorroborationCompletions(t *testing.T, to int) {
	t.Helper()
	old := corroborationCompletionMax
	corroborationCompletionMax = to
	t.Cleanup(func() { corroborationCompletionMax = old })
}
