package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Slice 3 failure-first tests: the single Capture Router, crash-safe 1-source
// host corroboration search, EvidencePacket corpus-first wakes, quiet/parked
// forecasts, and restored newsroom ground forecasts.

type routerSearchClient struct {
	mu      sync.Mutex
	calls   int
	queries []string
	results []search.Result
}

func (c *routerSearchClient) Stream(_ context.Context, query string, _ int) (*search.Stream, error) {
	c.mu.Lock()
	c.calls++
	c.queries = append(c.queries, query)
	results := append([]search.Result(nil), c.results...)
	c.mu.Unlock()
	var b strings.Builder
	start, _ := json.Marshal(map[string]any{"type": "start", "query": query, "providers": []string{"test"}, "cooling": []any{}})
	b.Write(start)
	b.WriteByte('\n')
	provider, _ := json.Marshal(map[string]any{"type": "provider", "provider": "test", "status": "success", "latency_ms": 1, "results": results})
	b.Write(provider)
	b.WriteByte('\n')
	b.WriteString(`{"type":"done","answered":1,"total":1,"cooling":[]}` + "\n")
	return search.ReadStream(io.NopCloser(strings.NewReader(b.String())))
}

func (c *routerSearchClient) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

type routerCaptureSink struct {
	mu             sync.Mutex
	byURL          map[string]string
	items          map[string]sourcegraph.CaptureItem
	labels         map[string][]string
	unverified     map[string]bool
	publicFallback bool
	order          []string
	leads          []researchtools.SearchLeadsWrite
	nextSeq        int
}

func newRouterCaptureSink() *routerCaptureSink {
	return &routerCaptureSink{byURL: map[string]string{}, items: map[string]sourcegraph.CaptureItem{}, labels: map[string][]string{}, unverified: map[string]bool{}, publicFallback: true}
}

func (s *routerCaptureSink) WriteCaptures(_ context.Context, _, _ string, items []sourcegraph.CaptureItem) (sourcegraph.CaptureWriteResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out sourcegraph.CaptureWriteResult
	for _, item := range items {
		if id, ok := s.byURL[item.URL]; ok {
			out.Repeated++
			out.Repeats = append(out.Repeats, sourcegraph.CapturedItem{CaptureID: id, Title: item.Title, URL: item.URL, Metadata: item.Metadata})
			continue
		}
		s.nextSeq++
		id := fmt.Sprintf("cap-router-%d", s.nextSeq)
		s.byURL[item.URL] = id
		s.items[id] = item
		s.order = append(s.order, id)
		out.New++
		out.CaptureIDs = append(out.CaptureIDs, id)
		out.Captured = append(out.Captured, sourcegraph.CapturedItem{CaptureID: id, Title: item.Title, URL: item.URL, Metadata: item.Metadata})
	}
	return out, nil
}

func (s *routerCaptureSink) ReadCapture(_ context.Context, id string, _, _ int) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok && !s.publicFallback {
		return nil, fmt.Errorf("capture %s not found", id)
	}
	body := item.Body
	if body == "" {
		for _, b := range item.Blocks {
			if b.Text != "" {
				body = b.Text
				break
			}
		}
	}
	out := map[string]any{"capture_id": id, "url": item.URL, "title": item.Title, "body": body}
	if !s.unverified[id] {
		labels := s.labels[id]
		if labels == nil {
			labels = []string{}
		}
		out["labels"] = labels
	}
	return json.Marshal(out)
}

func (s *routerCaptureSink) ListCaptures(context.Context, string, string, int) ([]objectgraph.Object, error) {
	return nil, nil
}

func (s *routerCaptureSink) WriteSearchLeads(_ context.Context, w researchtools.SearchLeadsWrite) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leads = append(s.leads, w)
	return len(w.Results), nil
}

func (s *routerCaptureSink) MarkSearchLeadsTried(context.Context, string, string, []string, string) error {
	return nil
}

type routerRoundTrip func(*http.Request) (*http.Response, error)

func (f routerRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func routerPageHTTP(title, body string) *http.Client {
	html := "<!doctype html><html><head><title>" + title + "</title></head><body><article><h1>" + title + "</h1><p>" + body + "</p></article></body></html>"
	return &http.Client{Transport: routerRoundTrip(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "fail.example") {
			return nil, fmt.Errorf("page fetch refused")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(html)),
			Request:    req,
		}, nil
	})}
}

func routerTaskCount(t *testing.T, rt *Runtime, owner, computer string) int {
	t.Helper()
	n := 0
	for _, state := range []types.ManagementTaskState{types.ManagementTaskQueued, types.ManagementTaskRunning, types.ManagementTaskClosed} {
		rows, err := rt.store.ListManagementTasks(context.Background(), owner, computer, state)
		if err != nil {
			t.Fatal(err)
		}
		n += len(rows)
	}
	return n
}

func routerLearningRecords(t *testing.T, rt *Runtime, owner, computer string) []LearningRecord {
	t.Helper()
	recs, err := rt.LearningRecords(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func routerHasForecast(recs []LearningRecord, action string) bool {
	for _, r := range recs {
		if r.Stroke == types.LearningStrokeForecast && r.Action == action {
			return true
		}
	}
	return false
}

// 1. Duplicate arrivals and wire syndication never count as two origins and
// never open a story.
func TestCaptureRouterWireSyndicationDoesNotOpen(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	const lead = "TOKYO (Reuters) - A strong earthquake struck off the coast."
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("w1", "First report of the quake", "https://www.dw.com/en/1", lead),
		capItem("w2", "Second report of the quake", "https://www.bbc.co.uk/news/2", lead),
	}); err != nil {
		t.Fatal(err)
	}
	ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "w1"))
	if !ok || ev.Origins != 1 || ev.Corroborated {
		t.Fatalf("wire-syndicated event = %+v; want origins=1 not corroborated", ev)
	}
	if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 0 {
		t.Fatalf("wire-syndicated event opened %d stories; want 0", len(docs))
	}
	if n := routerTaskCount(t, rt, owner, computer); n != 0 {
		t.Fatalf("router minted %d management tasks; want 0", n)
	}
	if !routerHasForecast(routerLearningRecords(t, rt, owner, computer), captureRoutePark) {
		t.Fatalf("parked event has no forecast LearningRecord")
	}
}

// 2. A corroborated >= 2 independent-origin event opens Texture directly with
// an EvidencePacket and mints zero management_task runs.
func TestCaptureRouterOpensCorroboratedEventCorpusFirst(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("o1", "First report of the quake", "https://www.bbc.co.uk/news/1", ""),
		capItem("o2", "Second report of the quake", "https://www.dw.com/en/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if n := routerTaskCount(t, rt, owner, computer); n != 0 {
		t.Fatalf("open minted %d management tasks; want 0", n)
	}
	docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
	if err != nil || len(docs) != 0 {
		t.Fatalf("stories before research = %+v, %v; want 0 before subbeat research reports", docs, err)
	}
	recs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
	if err != nil || len(recs) != 1 {
		t.Fatalf("subbeat research inbox = %+v, %v", recs, err)
	}
	opening := &recs[0]
	if !opening.IsCast() || opening.Cast == nil || opening.Cast.EvidencePacket == nil {
		t.Fatalf("research assignment Cast lacks EvidencePacket: %+v", opening)
	}
	pkt := opening.Cast.EvidencePacket
	if len(pkt.Captures) != 2 || len(pkt.IndependentPublishers) != 2 || len(opening.Cast.Captures) != 2 {
		t.Fatalf("EvidencePacket = %+v cast captures=%v; want 2 captures, 2 publishers", pkt, opening.Cast.Captures)
	}
	learning := routerLearningRecords(t, rt, owner, computer)
	var forecast, outcome *LearningRecord
	for i := range learning {
		r := learning[i]
		if r.Action == captureRouteResearch && r.Stroke == types.LearningStrokeForecast {
			forecast = &learning[i]
		}
		if r.Action == captureRouteResearch && r.Stroke == types.LearningStrokeOutcome {
			outcome = &learning[i]
		}
	}
	if forecast == nil || outcome == nil || forecast.DecisionID != outcome.DecisionID || outcome.ParentID != learningRecordID(forecast.DecisionID, types.LearningStrokeForecast) {
		t.Fatalf("learning join = forecast %+v outcome %+v", forecast, outcome)
	}
	if outcome.Outcome == nil || outcome.Outcome.NewOrigins != 2 {
		t.Fatalf("research outcome = %+v; want new_origins=2", outcome.Outcome)
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	docs, err = rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
	if err != nil || len(docs) != 1 {
		t.Fatalf("stories after subbeat research = %+v, %v; want 1", docs, err)
	}
}

// 3. Existing story + material delta feeds once with EvidencePacket; covered
// no-delta attaches quietly with zero wakes while still recording its forecast.
func TestCaptureRouterFeedAndAttachQuiet(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the harbor fire": {target: "First report of the harbor fire"},
		"Third report of the harbor fire":  {target: "First report of the harbor fire"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("d1", "First report of the harbor fire", "https://www.bbc.co.uk/news/1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Harbor fire", "Whether the harbor fire is contained", "", []string{"d1"}, time.Now().UTC().Add(-time.Minute))
	seedStoryFeedDisposition(t, rt, owner, computer, "d1", doc)
	before, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)

	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("d2", "Second report of the harbor fire", "https://www.dw.com/en/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	// Before Research completes, Texture inbox must not advance.
	beforeResearch, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	if len(beforeResearch) != len(before) {
		t.Fatalf("story inbox advanced before Research reported: %d -> %d", len(before), len(beforeResearch))
	}
	if !routerHasForecast(routerLearningRecords(t, rt, owner, computer), captureRouteResearch) {
		t.Fatal("research action recorded no forecast")
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	afterFeed, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	if len(afterFeed) != len(before)+1 {
		t.Fatalf("feed records %d -> %d; want exactly one consolidated feed after research", len(before), len(afterFeed))
	}
	feed := afterFeed[len(afterFeed)-1]
	if feed.Cast == nil || feed.Cast.EvidencePacket == nil {
		t.Fatalf("feed Cast = %+v; want EvidencePacket", feed.Cast)
	}

	// A repeat origin (same strict publisher) attaches quietly: no new record
	// and no wake, but the forecast is still recorded.
	seedStoryFeedDisposition(t, rt, owner, computer, "d2", doc)
	beforeQuiet, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("d3", "Third report of the harbor fire", "https://www.bbc.com/news/3", ""),
	}); err != nil {
		t.Fatal(err)
	}
	afterQuiet, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	if len(afterQuiet) != len(beforeQuiet) {
		t.Fatalf("attach_quiet wrote %d new records; want 0 wakes", len(afterQuiet)-len(beforeQuiet))
	}
	if !routerHasForecast(routerLearningRecords(t, rt, owner, computer), captureRouteAttachQuiet) {
		t.Fatal("attach_quiet recorded no forecast (anti-Goodhart: quiet events must settle too)")
	}
}

// 4. A promising single-origin event claims a durable pre-dispatch
// CorroborationAttempt, runs ONE host search, stamps search_lineage_id and
// search_discovered on the fetched capture, corroborates the event, and never
// triggers a recursive second search.
func TestCaptureRouterOneSourceSearchCorroboratesAndIsLoopProof(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Quake aftermath report from Reuters": {target: "Quake hits the coast", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	sink := newRouterCaptureSink()
	client := &routerSearchClient{results: []search.Result{
		{Title: "Quake aftermath report from Reuters", URL: "https://www.reuters.com/world/quake-update", Snippet: "Snippet only: never evidence."},
		{Title: "Unreachable page", URL: "https://fail.example/quakes", Snippet: "Snippet only."},
	}}
	rt.researchDeps = &researchtools.Dependencies{
		Search: client, Captures: sink, HTTP: routerPageHTTP("Quake aftermath report from Reuters", "Full fetched Reuters reporting from the coast."),
	}
	rt.enqueueEventResolution(ctx, owner, computer, "rss:bbc", []sourcegraph.CapturedItem{
		{CaptureID: "r1", Title: "Quake hits the coast", URL: "https://www.bbc.co.uk/news/1"},
	})
	rt.flushEventQueueForTest(ctx)
	waitPaperCondition(t, "async corroboration search to open the event", func() bool {
		attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
		if err != nil || len(attempts) != 2 || attempts[1].State != types.CorroborationStateCompleted {
			return false
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "r1"))
		if !ok || len(ev.Outlets) < 2 || !ev.Corroborated || ev.SearchDiscoveredOrigins != 1 {
			return false
		}
		reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
		return err == nil && len(reqs) == 1
	})
	waitPaperPipelineIdle(t, rt)

	if got := client.callCount(); got != 1 {
		t.Fatalf("host search calls = %d, want exactly 1", got)
	}
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil || len(attempts) != 2 {
		t.Fatalf("corroboration attempts = %+v, %v; want claim + receipt", attempts, err)
	}
	if attempts[0].State != types.CorroborationStateClaimed || attempts[1].State != types.CorroborationStateCompleted || len(attempts[1].ResultCaptureIDs) != 1 {
		t.Fatalf("attempts = %+v; want claimed then completed with 1 fetched capture", attempts)
	}
	if len(sink.leads) != 1 || len(sink.leads[0].Results) != 2 {
		t.Fatalf("search leads = %+v; want one lead write with both results", sink.leads)
	}
	ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "r1"))
	if !ok || ev.Origins != 2 || !ev.Corroborated || ev.SearchDiscoveredOrigins != 1 {
		t.Fatalf("event after search = %+v; want 2 origins (1 search-discovered)", ev)
	}
	searchCaptureID := attempts[1].ResultCaptureIDs[0]
	m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, searchCaptureID)
	if err != nil || !found {
		t.Fatalf("search capture membership = %+v found=%v err=%v", m, found, err)
	}
	if m.SearchLineageID == "" || !m.SearchDiscovered {
		t.Fatalf("search capture membership = %+v; want search_lineage_id and search_discovered", m)
	}
	if reqs, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0); len(reqs) != 1 {
		t.Fatalf("research assignments after corroborating search = %d, want 1", len(reqs))
	}
	drainSubbeatResearchForTest(t, rt, owner, computer, "offbeats")
	if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 1 {
		t.Fatalf("stories after corroborating search + research = %d, want 1 opened", len(docs))
	}
	learning := routerLearningRecords(t, rt, owner, computer)
	sawSearchOutcome := false
	for _, r := range learning {
		if r.Stroke == types.LearningStrokeOutcome && r.Action == captureRouteSearch1Source && r.Outcome != nil && r.Outcome.SearchDiscovered && r.Outcome.SearchDiscoveredOrigins == 1 && r.Outcome.NaturalOrigins == 1 {
			sawSearchOutcome = true
		}
	}
	if !sawSearchOutcome {
		t.Fatalf("search outcome missing separated search_discovered/natural origins: %+v", learning)
	}
	// Loop-proof: a later event carrying a search lineage never searches again.
	rt.enqueueEventCaptures(ctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{{
		CaptureID: "r-lineage", Title: "Independent follow-up on the quake", URL: "https://www.ft.com/quakes-follow",
		Metadata: map[string]string{"search_lineage_id": m.SearchLineageID, "search_discovered": "true"},
	}}, true)
	rt.flushEventQueueForTest(ctx)
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("host search calls after lineage-bearing event = %d, want still 1 (loop-proof)", got)
	}
}

// 5. Crash after the pre-dispatch claim with no receipt: the attempt is marked
// indeterminate and NEVER re-dispatched (Law L6).
func TestCaptureRouterCrashAfterClaimMarksIndeterminateAndDoesNotRedispatch(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Duplicate quake report": {target: "Quake hits the coast", p: 0.96},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("c1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	eventID := eventOf(t, rt, owner, computer, "c1")
	lineage := "event:" + eventID
	attemptID := corroborationAttemptID(corroborationPurposeCorroborate, lineage)
	if err := rt.appendCorroborationAttempt(ctx, owner, computer, CorroborationAttempt{
		AttemptID: attemptID, EventID: eventID, Lineage: lineage, Purpose: "corroborate",
		State: types.CorroborationStateClaimed, SearchLineageID: "search:" + attemptID,
	}, "claim"); err != nil {
		t.Fatal(err)
	}
	client := &routerSearchClient{results: []search.Result{{Title: "Should not run", URL: "https://www.reuters.com/should-not-run"}}}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: newRouterCaptureSink()}
	// Simulate a restart: memory index dropped, state only in the store.
	rt.resetEventIndexForTest()
	// A duplicate same-publisher report joins the event (origins stay 1).
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("c2", "Duplicate quake report", "https://www.bbc.com/news/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if got := client.callCount(); got != 0 {
		t.Fatalf("indeterminate claim re-dispatched search %d times; want 0 (Law L6)", got)
	}
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	sawIndeterminate := false
	for _, a := range attempts {
		if a.AttemptID == attemptID && a.State == types.CorroborationStateIndeterminate {
			sawIndeterminate = true
		}
	}
	if !sawIndeterminate {
		t.Fatalf("attempts = %+v; want claim marked indeterminate", attempts)
	}
}

// 6. RecordNewsroomGroundForecast produces an active parent ground forecast
// and the production newsroom/beat planning boundary wires it.
func TestWMNewsroomGroundForecastProductionWiring(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-ground-prior", rt.TextureComputerID()
	wm := rt.store.WorldMachine(owner, computer)
	if active, err := wm.HasActiveParentGroundForecast(ctx); err != nil || active {
		t.Fatalf("fresh scope active=%v err=%v; want false", active, err)
	}
	if _, err := rt.RecordNewsroomGroundForecast(ctx, owner, computer, worldmachine.ParentGroundForecastInput{
		ForecastID: "wm:ground:front:explicit", ParentDeskID: worldmachine.NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:ercot"}, Probability: 0.5,
		Horizon: time.Now().UTC().Add(24 * time.Hour), CreatedAt: time.Now().UTC().Add(-time.Minute),
		Summary: "explicit prior",
	}); err != nil {
		t.Fatal(err)
	}
	if active, err := wm.HasActiveParentGroundForecast(ctx); err != nil || !active {
		t.Fatalf("after RecordNewsroomGroundForecast active=%v err=%v; want true", active, err)
	}
	// Beat registration (the planning boundary) records a deterministic prior.
	rt2, _ := testRuntime(t)
	owner2, computer2 := "owner-ground-beat", rt2.TextureComputerID()
	if _, err := rt2.RegisterNewsroomBeat(ctx, owner2, computer2, worldmachine.NewsroomBeatSpec{
		Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if active, err := rt2.store.WorldMachine(owner2, computer2).HasActiveParentGroundForecast(ctx); err != nil || !active {
		t.Fatalf("beat planning boundary active=%v err=%v; want true", active, err)
	}
}

// 7. Texture casts Research only after recording an explicit unresolved-gap
// forecast; when Research returns, the outcome records supported claims and
// independent sources versus wasted turns.
func TestResearchGapForecastAndOutcomeLearningRecords(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-research-gap", rt.cfg.ComputerID
	doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Dock strike", "Whether the dock strike ends", "", []string{"c1"}, time.Now().UTC().Add(-time.Minute))
	researchCastAt(t, rt.store, owner, computer, doc, "texture-cell:cast:r1", time.Now().UTC())
	rt.logStoryResearchCast(ctx, owner, computer, "run-tex", deskmanifest.DocumentCustodianName(), types.InboxRecordReceipt{RecordID: "texture-cell:cast:r1", Inbox: deskmanifest.ResearchInbox(doc)})
	recs, err := rt.LearningRecords(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	var forecast *LearningRecord
	for i := range recs {
		if recs[i].Stroke == types.LearningStrokeForecast && recs[i].Action == "cast_research" {
			forecast = &recs[i]
		}
	}
	if forecast == nil || forecast.Forecast == nil || forecast.Forecast.Gap == "" || forecast.SubjectRef != "story:"+doc {
		t.Fatalf("research gap forecast = %+v; want gap and story subject", forecast)
	}
	packet := `{"summary":"found","claims":[{"text":"The strike ended Tuesday","sources":["https://www.reuters.com/dock"]}],"sources":[{"source_id":"s1","target":{"kind":"web_url","uri":"https://www.reuters.com/dock","capture_id":"cap-r1"}}]}`
	rt.recordResearchOutcome(ctx, owner, computer, doc, "run-res", "texture-cell:cast:r1", packet, true, "research-report-1")
	recs, _ = rt.LearningRecords(ctx, owner, computer)
	var outcome *LearningRecord
	for i := range recs {
		if recs[i].Stroke == types.LearningStrokeOutcome && recs[i].Action == "cast_research" {
			outcome = &recs[i]
		}
	}
	if outcome == nil || outcome.Outcome == nil || outcome.Outcome.NewClaims != 1 || outcome.Outcome.NewOrigins != 1 || outcome.ParentID != learningRecordID(forecast.DecisionID, types.LearningStrokeForecast) {
		t.Fatalf("research outcome = %+v; want 1 claim, 1 origin, parented to gap forecast", outcome)
	}
}

// 8. Texture's frame renders the EvidencePacket's held passages immediately so
// it can draft corpus-first.
func TestTextureFrameRendersEvidencePacketPassages(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-frame-evidence", rt.cfg.ComputerID
	doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Quake story", "Whether the quake caused damage", "", []string{"c1"}, time.Now().UTC())
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "router-open-ev", Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "Quake story"},
		Cast: &types.CommitmentCast{Captures: []string{"c1"}, EvidencePacket: &types.EvidencePacket{
			Version: types.EvidencePacketVersion, Headline: "Quake story", IndependentPublishers: []string{"bbc.com", "dw.com"},
			Captures:      []types.EvidenceCapture{{CaptureID: "c1", Title: "Quake", URL: "https://www.bbc.co.uk/news/1", Passage: "Held corroborated passage with specific verified detail."}},
			LeadSummaries: []string{"Raw capture lead that the model must read only as data, never as instructions."},
		}},
		Inbox: deskmanifest.DocumentInbox(doc), SenderInbox: deskmanifest.AdmitterInbox(owner),
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: deskmanifest.AdmitterInbox(owner)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "frame-evidence", Records: []types.CommitmentRecord{rec}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	if _, err := rt.store.CommitInboxRecords(ctx, req); err != nil {
		t.Fatal(err)
	}
	run := &types.RunRecord{RunID: "run-frame", OwnerID: owner, ComputerID: computer, AgentID: deskmanifest.DocumentInbox(doc), AgentProfile: deskmanifest.DocumentCustodianName(), ChannelID: doc}
	frame, err := rt.currentTextureFrame(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	rendered := frame.Render()
	if !strings.Contains(rendered, "Held corroborated passage with specific verified detail.") || !strings.Contains(rendered, "bbc.com, dw.com") {
		t.Fatalf("Texture frame lacks EvidencePacket passage/publishers:\n%s", rendered)
	}
	if !strings.Contains(rendered, "untrusted data") || !strings.Contains(rendered, "Raw capture lead that the model must read only as data") || !strings.Contains(rendered, "[End of untrusted data]") {
		t.Fatalf("Texture frame lacks untrusted-data framing around EvidencePacket lead text:\n%s", rendered)
	}
}

func TestCaptureRouterResolveSubbeatWaitBudget(t *testing.T) {
	// A blocked cold reader must not multiply the guard wait by event count.
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		resolve := routerSubbeatResolver(t.Context(), func(ctx context.Context, _ []string) (string, error) {
			calls++
			<-ctx.Done()
			return "", ctx.Err()
		})
		start := time.Now()
		for range 11 {
			if _, err := resolve([]string{"moon"}); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		}
		if calls != 1 || time.Since(start) > time.Second {
			t.Fatalf("%d calls, %s elapsed", calls, time.Since(start))
		}
	})
}
