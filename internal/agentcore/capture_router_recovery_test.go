package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Recovery sweep test helpers.

type recoveryReadFunc func(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error)

// recoveryScriptedSink wraps routerCaptureSink with an optional scripted
// ReadCapture and an optional ready list, so a test can shape capture-store
// answers exactly as the production recovery sweep sees them.
type recoveryScriptedSink struct {
	*routerCaptureSink
	read  recoveryReadFunc
	ready *researchtools.CaptureReadyList
}

func (s *recoveryScriptedSink) ReadCapture(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error) {
	if s.read != nil {
		return s.read(ctx, id, from, maxChars)
	}
	return s.routerCaptureSink.ReadCapture(ctx, id, from, maxChars)
}

func (s *recoveryScriptedSink) CaptureReadyList(_ context.Context, _, _, _ string, _ int) (researchtools.CaptureReadyAnswer, error) {
	if s.ready == nil {
		return researchtools.CaptureReadyAnswer{}, nil
	}
	return researchtools.CaptureReadyAnswer{Ready: s.ready}, nil
}

func recoverySeedCapture(sink *routerCaptureSink, id, title, url, body string) {
	sink.items[id] = sourcegraph.CaptureItem{Item: sources.Item{ID: id, Title: title, URL: url, Body: body}}
}

func recoveryWithDiscovery(base *routerCaptureSink, extra map[string]map[string]any) recoveryReadFunc {
	return func(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error) {
		raw, err := base.ReadCapture(ctx, id, from, maxChars)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		for k, v := range extra[id] {
			out[k] = v
		}
		return json.Marshal(out)
	}
}

func recoveryAppendArrival(t *testing.T, rt *Runtime, owner, computer, source string, items ...types.CaptureArrival) {
	t.Helper()
	if err := rt.appendCaptureArrival(context.Background(), owner, computer, source, items); err != nil {
		t.Fatalf("append capture arrival %s: %v", source, err)
	}
}

func recoveryCursorHead(t *testing.T, rt *Runtime, owner, computer string) (cursor, head int64) {
	t.Helper()
	ctx := withKernelReader(context.Background())
	inbox := captureRouterInbox(owner)
	cursor, err := rt.store.ReaderCursor(ctx, owner, computer, learningSystemSender, inbox)
	if err != nil {
		t.Fatal(err)
	}
	head, err = rt.store.InboxHead(ctx, owner, computer, inbox)
	if err != nil {
		t.Fatal(err)
	}
	return cursor, head
}

func recoverySettled(t *testing.T, rt *Runtime, owner, computer, captureID string) bool {
	t.Helper()
	settled, err := rt.captureRouteCaptureSettled(context.Background(), owner, computer, captureID)
	if err != nil {
		t.Fatalf("settled %s: %v", captureID, err)
	}
	return settled
}

func recoveryParkRecord(t *testing.T, rt *Runtime, owner, computer, captureID string) *LearningRecord {
	t.Helper()
	recs, err := rt.LearningRecords(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	for i := range recs {
		rec := recs[i]
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRoutePark && rec.SubjectRef == "capture:"+captureID {
			return &rec
		}
	}
	return nil
}

func recoveryJudgeText(t *testing.T, judge *eventJudge) string {
	t.Helper()
	judge.mu.Lock()
	defer judge.mu.Unlock()
	var b strings.Builder
	for _, call := range judge.calls {
		raw, _ := json.Marshal(call)
		b.Write(raw)
		b.WriteByte('\n')
	}
	for _, asked := range judge.asked {
		raw, _ := json.Marshal(asked)
		b.Write(raw)
		b.WriteByte('\n')
	}
	return b.String()
}

// 1. Poison-pill starvation: a permanently unreadable/malformed pending record
// at the cursor never freezes the sweep or starves later captures; the good
// record behind it recovers, the poison record is durably parked fail-closed,
// and the cursor advances over the settled prefix. A transient read failure is
// retried a bounded number of ticks and then parked fail-closed too.
func TestCaptureRouterRecoveryPoisonPillDoesNotStarveLaterCaptures(t *testing.T) {
	ctx := context.Background()

	t.Run("malformed/unverified poison before a good capture", func(t *testing.T) {
		owner := "owner-recovery-poison-malformed"
		t.Setenv("CHOIR_OWNER_ID", owner)
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, _ := testRuntime(t)
		rt.SetCandidateJudge(judge)
		computer := rt.cfg.ComputerID
		sink := newRouterCaptureSink()
		sink.unverified["poison-1"] = true
		recoverySeedCapture(sink, "poison-1", "POISON UNVERIFIED STORED TITLE", "https://www.bbc.co.uk/news/poison-1", "poison body")
		recoverySeedCapture(sink, "good-1", "Harbor reopens after storm", "https://www.dw.com/en/good-1", "Good body with real reporting.")
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}

		recoveryAppendArrival(t, rt, owner, computer, "rss:poison",
			types.CaptureArrival{CaptureID: "poison-1", Title: "POISON ARRIVAL TITLE", URL: "https://www.bbc.co.uk/news/poison-1"})
		recoveryAppendArrival(t, rt, owner, computer, "rss:good",
			types.CaptureArrival{CaptureID: "good-1", Title: "Harbor reopens after storm", URL: "https://www.dw.com/en/good-1"})

		if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
			t.Fatalf("sweep: %v", err)
		}
		// The good capture behind the poison record recovered.
		m, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, "good-1")
		if err != nil || !found || strings.TrimSpace(m.EventID) == "" {
			t.Fatalf("good capture behind poison did not get an event membership: m=%+v found=%v err=%v", m, found, err)
		}
		if !recoverySettled(t, rt, owner, computer, "good-1") {
			t.Fatal("good capture behind poison did not settle to a terminal disposition")
		}
		// The poison capture parked fail-closed durably, never reaching Jev.
		park := recoveryParkRecord(t, rt, owner, computer, "poison-1")
		if park == nil || park.Outcome == nil || !park.Outcome.Success || !strings.Contains(park.Outcome.Summary, "fail-closed") {
			t.Fatalf("poison capture park record = %+v; want durable fail-closed park", park)
		}
		if !recoverySettled(t, rt, owner, computer, "poison-1") {
			t.Fatal("poison capture is not settled after durable fail-closed park")
		}
		if text := recoveryJudgeText(t, judge); strings.Contains(text, "POISON") {
			t.Fatalf("poison title reached the Jev judge input: %s", text)
		}
		// Cursor advanced over the whole settled prefix (both records).
		cursor, head := recoveryCursorHead(t, rt, owner, computer)
		if head == 0 || cursor != head {
			t.Fatalf("cursor=%d head=%d; want cursor advanced over the settled prefix to head", cursor, head)
		}
	})

	t.Run("persistent read failure retries boundedly then parks", func(t *testing.T) {
		owner := "owner-recovery-poison-read-error"
		t.Setenv("CHOIR_OWNER_ID", owner)
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, _ := testRuntime(t)
		rt.SetCandidateJudge(judge)
		computer := rt.cfg.ComputerID
		base := newRouterCaptureSink()
		recoverySeedCapture(base, "good-2", "Harbor bridge reopens", "https://www.dw.com/en/good-2", "Good body.")
		recoverySeedCapture(base, "poison-2", "Poison body", "https://www.bbc.co.uk/news/poison-2", "Poison body.")
		sink := &recoveryScriptedSink{routerCaptureSink: base, read: func(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error) {
			if id == "poison-2" {
				return nil, fmt.Errorf("capture store read failed: %s", id)
			}
			return base.ReadCapture(ctx, id, from, maxChars)
		}}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}

		recoveryAppendArrival(t, rt, owner, computer, "rss:poison2",
			types.CaptureArrival{CaptureID: "poison-2", Title: "POISON READ ERROR TITLE", URL: "https://www.bbc.co.uk/news/poison-2"})
		recoveryAppendArrival(t, rt, owner, computer, "rss:good2",
			types.CaptureArrival{CaptureID: "good-2", Title: "Harbor bridge reopens", URL: "https://www.dw.com/en/good-2"})

		// First tick: good capture behind the failing record recovers even
		// though the poison record is not yet parked.
		if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
			t.Fatalf("first sweep: %v", err)
		}
		if !recoverySettled(t, rt, owner, computer, "good-2") {
			t.Fatal("good capture behind a failing poison record did not recover on the next sweep")
		}
		cursor, head := recoveryCursorHead(t, rt, owner, computer)
		if cursor != 0 || head == 0 {
			t.Fatalf("after first tick cursor=%d head=%d; want cursor still at poison record", cursor, head)
		}
		// Bounded retries: a few more ticks eventually park the poison record
		// and advance the cursor over both.
		deadlineTicks := 6
		for i := 0; i < deadlineTicks && recoveryParkRecord(t, rt, owner, computer, "poison-2") == nil; i++ {
			if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
				t.Fatalf("retry sweep %d: %v", i, err)
			}
		}
		park := recoveryParkRecord(t, rt, owner, computer, "poison-2")
		if park == nil || park.Outcome == nil || !park.Outcome.Success {
			t.Fatalf("persistent read failure poison was not parked durably after bounded retries: %+v", park)
		}
		if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
			t.Fatalf("final sweep: %v", err)
		}
		cursor, head = recoveryCursorHead(t, rt, owner, computer)
		if cursor != head {
			t.Fatalf("after poison parked cursor=%d head=%d; want cursor advanced over settled prefix", cursor, head)
		}
	})
}

// 2. Live routing vs recovery sweep race: a sweep tick during a slow live
// 1-source search must skip the in-flight live routing entirely, never mark
// its claim indeterminate, never write a false park outcome, and let the real
// live search outcome commit cleanly.
func TestCaptureRouterRecoveryDoesNotRaceLiveSearch(t *testing.T) {
	ctx := context.Background()
	owner := "owner-recovery-race"
	t.Setenv("CHOIR_OWNER_ID", owner)
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, _ := testRuntime(t)
	rt.SetCandidateJudge(judge)
	computer := rt.cfg.ComputerID
	sink := newRouterCaptureSink()
	recoverySeedCapture(sink, "live-1", "Quake hits the coast", "https://www.bbc.co.uk/news/live-1", "Staff report from the coast.")
	client := &recoveryBlockingSearchClient{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink, Search: client}

	// The arrival commits a durable pending-route record before the live flush.
	recoveryAppendArrival(t, rt, owner, computer, "rss:live",
		types.CaptureArrival{CaptureID: "live-1", Title: "Quake hits the coast", URL: "https://www.bbc.co.uk/news/live-1"})

	rt.enqueueEventCaptures(ctx, owner, computer, "rss:live", []sourcegraph.CapturedItem{{
		CaptureID: "live-1", Title: "Quake hits the coast", URL: "https://www.bbc.co.uk/news/live-1",
	}}, false)
	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		rt.flushEventQueueForTest(ctx)
	}()
	select {
	case <-client.started:
	case <-time.After(5 * time.Second):
		t.Fatal("live 1-source search did not start")
	}

	// A recovery tick fires while the live search holds the router guard.
	swept, err := rt.sweepCaptureRouterPending(ctx)
	if err != nil {
		t.Fatalf("sweep during live search: %v", err)
	}
	if swept != 0 {
		t.Fatalf("sweep during live search processed %d; want 0 (skip in-flight owner)", swept)
	}
	if attempts, err := rt.CorroborationAttempts(ctx, owner, computer); err != nil {
		t.Fatal(err)
	} else {
		for _, a := range attempts {
			if a.State == types.CorroborationStateIndeterminate {
				t.Fatalf("in-flight live search claim was marked indeterminate: %+v", a)
			}
		}
	}

	close(client.release)
	select {
	case <-flushDone:
	case <-time.After(5 * time.Second):
		t.Fatal("live flush did not finish after releasing the search")
	}
	waitPaperCondition(t, "live search to record its receipt and outcome", func() bool {
		attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
		if err != nil || len(attempts) != 2 || attempts[0].State != types.CorroborationStateClaimed || attempts[1].State != types.CorroborationStateCompleted {
			return false
		}
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source && rec.Outcome != nil {
				return true
			}
		}
		return false
	})
	if got := client.callCount(); got != 1 {
		t.Fatalf("live host search calls = %d; want 1", got)
	}
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 || attempts[0].State != types.CorroborationStateClaimed || attempts[1].State != types.CorroborationStateCompleted {
		t.Fatalf("attempts = %+v; want claimed then completed (no indeterminate)", attempts)
	}
	var searchOutcome *LearningRecord
	var parkedUnderSearchDecision bool
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source {
			r := rec
			searchOutcome = &r
		}
	}
	if searchOutcome == nil || searchOutcome.Outcome == nil {
		t.Fatalf("real live search outcome was not committed: %+v", routerLearningRecords(t, rt, owner, computer))
	}
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.DecisionID != searchOutcome.DecisionID {
			continue
		}
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRoutePark {
			parkedUnderSearchDecision = true
		}
	}
	if parkedUnderSearchDecision {
		t.Fatalf("false park outcome written under the search forecast decision %s", searchOutcome.DecisionID)
	}

	// A later sweep sees the settled capture and advances the cursor cleanly
	// without manufacturing indeterminate or park records.
	if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
		t.Fatalf("post-live sweep: %v", err)
	}
	attempts, _ = rt.CorroborationAttempts(ctx, owner, computer)
	for _, a := range attempts {
		if a.State == types.CorroborationStateIndeterminate {
			t.Fatalf("post-live sweep marked attempt indeterminate: %+v", a)
		}
	}
	if cursor, head := recoveryCursorHead(t, rt, owner, computer); cursor != head || head == 0 {
		t.Fatalf("post-live sweep cursor=%d head=%d; want cursor advanced to head", cursor, head)
	}
}

type recoveryBlockingSearchClient struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	calls   int
}

func (c *recoveryBlockingSearchClient) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *recoveryBlockingSearchClient) Stream(ctx context.Context, query string, _ int) (*search.Stream, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	c.once.Do(func() { close(c.started) })
	select {
	case <-c.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	body := `{"type":"start","query":"` + strings.ReplaceAll(query, `"`, `\"`) + `","providers":["test"],"cooling":[]}` + "\n" +
		`{"type":"done","answered":0,"total":0,"cooling":[]}` + "\n"
	return search.ReadStream(io.NopCloser(strings.NewReader(body)))
}

// 3. Recovery preserves both wire-story provenance (lead dateline) and
// search-discovery provenance (lineage/discovered), and never lets a stripped
// arrival/ready stub win dedup over richer capture metadata.
func TestCaptureRouterRecoveryPreservesWireAndSearchProvenance(t *testing.T) {
	ctx := context.Background()

	t.Run("wire dateline survives recovery and stays one origin", func(t *testing.T) {
		owner := "owner-recovery-wire"
		t.Setenv("CHOIR_OWNER_ID", owner)
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Wire report two": {target: "Wire report one", p: 0.95},
		}}
		rt, _ := testRuntime(t)
		rt.SetCandidateJudge(judge)
		computer := rt.cfg.ComputerID
		const lead = "TOKYO (Reuters) - A strong earthquake struck off the coast."
		sink := newRouterCaptureSink()
		recoverySeedCapture(sink, "wire-1", "Wire report one", "https://www.dw.com/en/wire-1", lead)
		recoverySeedCapture(sink, "wire-2", "Wire report two", "https://www.bbc.co.uk/news/wire-2", lead)
		rt.researchDeps = &researchtools.Dependencies{Captures: &recoveryScriptedSink{
			routerCaptureSink: sink,
			read: recoveryWithDiscovery(sink, map[string]map[string]any{
				"wire-1": {"search_provenance_known": true},
				"wire-2": {"search_provenance_known": true},
			}),
		}}

		recoveryAppendArrival(t, rt, owner, computer, "rss:wire",
			types.CaptureArrival{CaptureID: "wire-1", Title: "Wire report one", URL: "https://www.dw.com/en/wire-1"},
			types.CaptureArrival{CaptureID: "wire-2", Title: "Wire report two", URL: "https://www.bbc.co.uk/news/wire-2"})
		if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
			t.Fatalf("sweep: %v", err)
		}
		for _, id := range []string{"wire-1", "wire-2"} {
			m, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, id)
			if err != nil || !found {
				t.Fatalf("wire membership %s = %+v found=%v err=%v", id, m, found, err)
			}
			if m.Origin != "wire:reuters" {
				t.Fatalf("recovered wire membership %s origin=%q; want wire:reuters (lead preserved)", id, m.Origin)
			}
		}
		evID := eventOf(t, rt, owner, computer, "wire-1")
		ev, ok := rt.eventSummary(ctx, owner, computer, evID)
		if !ok || ev.Origins != 1 || ev.Corroborated {
			t.Fatalf("wire-syndicated recovered event = %+v; want origins=1 not corroborated", ev)
		}
		if docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); err != nil || len(docs) != 0 {
			t.Fatalf("wire recovery opened stories=%+v err=%v; want 0", docs, err)
		}
		t.Run("generic summary does not mask body wire dateline", func(t *testing.T) {
			owner := "owner-recovery-wire-summary"
			t.Setenv("CHOIR_OWNER_ID", owner)
			judge := &eventJudge{answers: map[string]eventAnswer{
				"Wire report two": {target: "Wire report one", p: 0.95},
			}}
			rt, _ := testRuntime(t)
			rt.SetCandidateJudge(judge)
			computer := rt.cfg.ComputerID
			const lead = "TOKYO (Reuters) - A strong earthquake struck off the coast."
			sink := newRouterCaptureSink()
			recoverySeedCapture(sink, "wiresum-1", "Wire report one", "https://www.dw.com/en/wiresum-1", lead)
			recoverySeedCapture(sink, "wiresum-2", "Wire report two", "https://www.bbc.co.uk/news/wiresum-2", lead)
			rt.researchDeps = &researchtools.Dependencies{Captures: &recoveryScriptedSink{
				routerCaptureSink: sink,
				read: recoveryWithDiscovery(sink, map[string]map[string]any{
					"wiresum-1": {"search_provenance_known": true, "summary": "Markets rose today."},
					"wiresum-2": {"search_provenance_known": true, "summary": "Markets rose today."},
				}),
			}}

			recoveryAppendArrival(t, rt, owner, computer, "rss:wiresum",
				types.CaptureArrival{CaptureID: "wiresum-1", Title: "Wire report one", URL: "https://www.dw.com/en/wiresum-1"},
				types.CaptureArrival{CaptureID: "wiresum-2", Title: "Wire report two", URL: "https://www.bbc.co.uk/news/wiresum-2"})
			if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
				t.Fatalf("sweep: %v", err)
			}
			for _, id := range []string{"wiresum-1", "wiresum-2"} {
				m, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, id)
				if err != nil || !found {
					t.Fatalf("wire membership %s = %+v found=%v err=%v", id, m, found, err)
				}
				if m.Origin != "wire:reuters" {
					t.Fatalf("recovered wire membership %s origin=%q; want wire:reuters despite generic summary", id, m.Origin)
				}
			}
			evID := eventOf(t, rt, owner, computer, "wiresum-1")
			ev, ok := rt.eventSummary(ctx, owner, computer, evID)
			if !ok || ev.Origins != 1 || ev.Corroborated {
				t.Fatalf("generic-summary wire event = %+v; want origins=1 not corroborated", ev)
			}
		})
	})

	t.Run("search discovery provenance survives recovery", func(t *testing.T) {
		owner := "owner-recovery-search"
		t.Setenv("CHOIR_OWNER_ID", owner)
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Search corroboration report": {target: "Natural anchor report", p: 0.95},
		}}
		rt, _ := testRuntime(t)
		rt.SetCandidateJudge(judge)
		computer := rt.cfg.ComputerID
		sink := newRouterCaptureSink()
		recoverySeedCapture(sink, "nat-1", "Natural anchor report", "https://www.bbc.co.uk/news/nat-1", "Original reporting from staff.")
		recoverySeedCapture(sink, "search-1", "Search corroboration report", "https://www.reuters.com/world/search-1", "Reuters reporting from the coast.")
		scripted := &recoveryScriptedSink{
			routerCaptureSink: sink,
			read: recoveryWithDiscovery(sink, map[string]map[string]any{
				"nat-1": {
					"search_provenance_known": true,
				},
				"search-1": {
					"search_lineage_id":       "search:recovery-1",
					"search_discovered":       true,
					"search_provenance_known": true,
				},
			}),
		}
		rt.researchDeps = &researchtools.Dependencies{Captures: scripted}

		recoveryAppendArrival(t, rt, owner, computer, "rss:searchprov",
			types.CaptureArrival{CaptureID: "nat-1", Title: "Natural anchor report", URL: "https://www.bbc.co.uk/news/nat-1"},
			types.CaptureArrival{CaptureID: "search-1", Title: "Search corroboration report", URL: "https://www.reuters.com/world/search-1"})
		if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
			t.Fatalf("sweep: %v", err)
		}
		sm, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, "search-1")
		if err != nil || !found {
			t.Fatalf("search capture membership=%+v found=%v err=%v", sm, found, err)
		}
		if sm.SearchLineageID != "search:recovery-1" || !sm.SearchDiscovered {
			t.Fatalf("recovered search capture lost provenance: %+v", sm)
		}
		nm, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, "nat-1")
		if err != nil || !found {
			t.Fatalf("natural capture membership=%+v found=%v err=%v", nm, found, err)
		}
		if nm.SearchDiscovered || nm.SearchLineageID != "" {
			t.Fatalf("recovered natural capture gained search provenance: %+v", nm)
		}
		evID := eventOf(t, rt, owner, computer, "nat-1")
		ev, ok := rt.eventSummary(ctx, owner, computer, evID)
		if !ok || ev.Origins != 2 || !ev.Corroborated || ev.SearchDiscoveredOrigins != 1 {
			t.Fatalf("recovered corroborated event = %+v; want 2 origins, corroborated, 1 search-discovered", ev)
		}
		var openOutcome *LearningOutcome
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteResearch && rec.Outcome != nil {
				out := *rec.Outcome
				openOutcome = &out
			}
		}
		if openOutcome == nil || openOutcome.NaturalOrigins != 1 || openOutcome.SearchDiscoveredOrigins != 1 {
			t.Fatalf("open outcome = %+v; want natural=1 search_discovered=1 (not 2 natural)", openOutcome)
		}
	})

	t.Run("richer ready-list metadata wins dedup over a stripped stub", func(t *testing.T) {
		owner := "owner-recovery-ready-merge"
		t.Setenv("CHOIR_OWNER_ID", owner)
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Second report of the quake": {target: "First report of the quake", p: 0.95},
		}}
		rt, _ := testRuntime(t)
		rt.SetCandidateJudge(judge)
		computer := rt.cfg.ComputerID
		sink := newRouterCaptureSink()
		recoverySeedCapture(sink, "shared-ready", "Second report of the quake", "https://www.reuters.com/ready", "Search found lead.")
		recoverySeedCapture(sink, "nat-x", "First report of the quake", "https://www.bbc.co.uk/news/ready", "Staff report.")
		now := time.Now().UTC()
		ready := &routerReadySink{
			routerCaptureSink: sink,
			captures: []researchtools.CaptureReady{{
				CaptureID: "shared-ready", Title: "Second report of the quake", Lead: "Search found lead.",
				Outlet: "reuters.com", FetchedAt: now.Add(-10 * time.Minute).Format(time.RFC3339),
				URL: "https://www.reuters.com/ready", SourceID: "web:read", Labels: labelsPtr([]string{}),
				SearchLineageID: "search:ready-line", SearchDiscovered: true, SearchProvenanceKnown: true,
			}},
		}
		rt.researchDeps = &researchtools.Dependencies{Captures: ready}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("shared-ready", "Second report of the quake", "https://www.reuters.com/ready", ""),
			capItem("nat-x", "First report of the quake", "https://www.bbc.co.uk/news/ready", ""),
		}); err != nil {
			t.Fatal(err)
		}
		m, found, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), owner, computer, "shared-ready")
		if err != nil || !found {
			t.Fatalf("shared-ready membership=%+v found=%v err=%v", m, found, err)
		}
		if m.SearchLineageID != "search:ready-line" || !m.SearchDiscovered {
			t.Fatalf("stripped stub won dedup over richer ready metadata: %+v", m)
		}
		var outcome *LearningOutcome
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteResearch && rec.Outcome != nil {
				out := *rec.Outcome
				outcome = &out
			}
		}
		if outcome == nil || outcome.NaturalOrigins != 1 || outcome.SearchDiscoveredOrigins != 1 {
			t.Fatalf("open outcome after ready merge = %+v; want natural=1 search_discovered=1", outcome)
		}
	})
}

// 4. Capture visibility fails closed BEFORE event judgment: owner-private and
// unverified-label pending arrivals park fail-closed and their titles never
// enter the Jev judge input.
func TestCaptureRouterRecoveryPrivateOrUnverifiedTitleNeverReachesJudge(t *testing.T) {
	ctx := context.Background()
	owner := "owner-recovery-visibility"
	t.Setenv("CHOIR_OWNER_ID", owner)
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, _ := testRuntime(t)
	rt.SetCandidateJudge(judge)
	computer := rt.cfg.ComputerID
	sink := newRouterCaptureSink()
	sink.labels["priv-1"] = []string{types.OwnerPrivateLabel("capture")}
	recoverySeedCapture(sink, "priv-1", "SECRET PRIVATE TITLE 771", "https://www.bbc.co.uk/news/priv-1", "private body")
	recoverySeedCapture(sink, "unver-1", "UNVERIFIED STORED TITLE 882", "https://www.dw.com/en/unver-1", "unverified body")
	sink.unverified["unver-1"] = true
	recoverySeedCapture(sink, "good-3", "Public harbor report", "https://www.euronews.com/3", "Public body.")
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}

	recoveryAppendArrival(t, rt, owner, computer, "rss:priv",
		types.CaptureArrival{CaptureID: "priv-1", Title: "SECRET ARRIVAL TITLE 771", URL: "https://www.bbc.co.uk/news/priv-1"})
	recoveryAppendArrival(t, rt, owner, computer, "rss:unver",
		types.CaptureArrival{CaptureID: "unver-1", Title: "UNVERIFIED ARRIVAL TITLE 882", URL: "https://www.dw.com/en/unver-1"})
	recoveryAppendArrival(t, rt, owner, computer, "rss:good3",
		types.CaptureArrival{CaptureID: "good-3", Title: "Public harbor report", URL: "https://www.euronews.com/3"})

	if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	// Both fail-closed captures parked durably without reaching the judge.
	for _, id := range []string{"priv-1", "unver-1"} {
		if park := recoveryParkRecord(t, rt, owner, computer, id); park == nil || park.Outcome == nil || !park.Outcome.Success {
			t.Fatalf("%s was not parked fail-closed: %+v", id, park)
		}
		if !recoverySettled(t, rt, owner, computer, id) {
			t.Fatalf("%s is not settled after fail-closed park", id)
		}
	}
	// The one good capture still resolves and is the ONLY capture in the judge
	// input; the private/unverified titles never appear in state or questions.
	if judge.callCount() != 1 {
		t.Fatalf("judge calls = %d; want 1 for the one verified public capture", judge.callCount())
	}
	text := recoveryJudgeText(t, judge)
	for _, forbidden := range []string{"SECRET", "771", "UNVERIFIED", "882"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("private/unverified capture title (%s) entered the judge input: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "Public harbor report") {
		t.Fatalf("verified public capture title missing from judge input: %s", text)
	}
	if !recoverySettled(t, rt, owner, computer, "good-3") {
		t.Fatal("good capture did not settle")
	}
	if cursor, head := recoveryCursorHead(t, rt, owner, computer); cursor != head || head == 0 {
		t.Fatalf("cursor=%d head=%d; want all records settled and cursor advanced", cursor, head)
	}
}

// 5a. Multiple pending captures resolve in ONE Jev call per sweep tick, the
// inbox page is bounded (not a full-inbox scan), and an unbounded ready list
// is never pulled into the recovery sweep outside the per-tick budget.
func TestCaptureRouterRecoverySingleJevCallAndStopCancels(t *testing.T) {
	t.Run("one batched Jev call and bounded scan", testRecoverySingleJevCallAndBoundedScan)
	t.Run("Stop cancels in-flight pass promptly", testRecoveryStopCancelsInFlightPass)
}

func testRecoverySingleJevCallAndBoundedScan(t *testing.T) {
	ctx := context.Background()
	owner := "owner-recovery-batch"
	t.Setenv("CHOIR_OWNER_ID", owner)
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, _ := testRuntime(t)
	rt.SetCandidateJudge(judge)
	computer := rt.cfg.ComputerID
	sink := newRouterCaptureSink()
	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("batch-%d", i)
		recoverySeedCapture(sink, id, fmt.Sprintf("Batch harbor report %d", i), fmt.Sprintf("https://www.bbc.co.uk/news/batch-%d", i), "Body.")
	}
	now := time.Now().UTC()
	scripted := &recoveryScriptedSink{
		routerCaptureSink: sink,
		ready: &researchtools.CaptureReadyList{Captures: []researchtools.CaptureReady{
			{CaptureID: "ready-extra", Title: "Ready extra capture outside sweep budget", Lead: "ready lead",
				Outlet: "reuters.com", FetchedAt: now.Add(-time.Minute).Format(time.RFC3339),
				URL: "https://www.reuters.com/ready-extra", SourceID: "web:read", Labels: labelsPtr([]string{})},
		}},
	}
	rt.researchDeps = &researchtools.Dependencies{Captures: scripted}
	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("batch-%d", i)
		recoveryAppendArrival(t, rt, owner, computer, fmt.Sprintf("rss:batch-%d", i),
			types.CaptureArrival{CaptureID: id, Title: fmt.Sprintf("Batch harbor report %d", i), URL: fmt.Sprintf("https://www.bbc.co.uk/news/batch-%d", i)})
	}

	if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
		t.Fatalf("first sweep: %v", err)
	}
	if got := judge.callCount(); got != 1 {
		t.Fatalf("first sweep Jev calls = %d; want exactly 1 batched call for the tick", got)
	}
	judge.mu.Lock()
	firstQuestions := judge.asked[0]
	firstState := judge.calls[0]
	judge.mu.Unlock()
	if len(firstQuestions) != 8 {
		t.Fatalf("first sweep questions = %d; want the bounded per-tick cap of 8 captures in one call", len(firstQuestions))
	}
	stateRaw, _ := json.Marshal(firstState)
	if strings.Contains(string(stateRaw), "Ready extra capture outside sweep budget") || strings.Contains(string(stateRaw), "ready-extra") {
		t.Fatalf("recovery sweep pulled unbounded ready-list capture into judge input: %s", stateRaw)
	}
	cursor, head := recoveryCursorHead(t, rt, owner, computer)
	if head != 10 || cursor != 8 {
		t.Fatalf("after first tick cursor=%d head=%d; want cursor=8 head=10 (bounded scan)", cursor, head)
	}
	for i := 1; i <= 8; i++ {
		id := fmt.Sprintf("batch-%d", i)
		if !recoverySettled(t, rt, owner, computer, id) {
			t.Fatalf("batch-%d not settled on first tick", i)
		}
	}
	for i := 9; i <= 10; i++ {
		id := fmt.Sprintf("batch-%d", i)
		if recoverySettled(t, rt, owner, computer, id) {
			t.Fatalf("batch-%d settled beyond bounded scan window", i)
		}
	}
	if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if got := judge.callCount(); got != 2 {
		t.Fatalf("after second sweep Jev calls = %d; want 2 total (one per tick)", got)
	}
	if cursor, head := recoveryCursorHead(t, rt, owner, computer); cursor != head || head != 10 {
		t.Fatalf("after second sweep cursor=%d head=%d; want both 10", cursor, head)
	}
}

// 5b. Stop() cancels an in-flight recovery pass promptly instead of waiting
// for its Jev/search deadlines.
func testRecoveryStopCancelsInFlightPass(t *testing.T) {
	ctx := context.Background()
	owner := "owner-recovery-stop"
	t.Setenv("CHOIR_OWNER_ID", owner)
	judge := &recoveryBlockingJudge{entered: make(chan struct{}), canceled: make(chan struct{})}
	rt, _ := testRuntime(t)
	rt.SetCandidateJudge(judge)
	computer := rt.cfg.ComputerID
	sink := newRouterCaptureSink()
	recoverySeedCapture(sink, "stop-1", "Stop in-flight harbor report", "https://www.bbc.co.uk/news/stop-1", "Body.")
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	recoveryAppendArrival(t, rt, owner, computer, "rss:stop",
		types.CaptureArrival{CaptureID: "stop-1", Title: "Stop in-flight harbor report", URL: "https://www.bbc.co.uk/news/stop-1"})

	rt.captureRouterSweep.interval = 10 * time.Millisecond
	rt.Start(ctx)
	select {
	case <-judge.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery pass never reached the judge")
	}
	start := time.Now()
	rt.Stop()
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("Stop took %v to cancel an in-flight recovery pass; want prompt cancellation", elapsed)
	}
	select {
	case <-judge.canceled:
	case <-time.After(time.Second):
		t.Fatal("in-flight recovery pass judge did not observe context cancellation on Stop")
	}
}

type recoveryBlockingJudge struct {
	entered    chan struct{}
	canceled   chan struct{}
	enterOnce  sync.Once
	cancelOnce sync.Once
}

type recoveryOutageJudge struct {
	mu    sync.Mutex
	fail  bool
	inner *eventJudge
}

func (j *recoveryOutageJudge) setFail(fail bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.fail = fail
}

func (j *recoveryOutageJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	return j.JudgeScoped(ctx, "", state, questions)
}

func (j *recoveryOutageJudge) JudgeScoped(ctx context.Context, scope string, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	j.mu.Lock()
	fail := j.fail
	j.mu.Unlock()
	if fail {
		return nil, recoveryTransientGatewayError{}
	}
	return j.inner.JudgeScoped(ctx, scope, state, questions)
}

type recoveryTransientGatewayError struct{}

func (recoveryTransientGatewayError) Error() string   { return "gateway client: status 502" }
func (recoveryTransientGatewayError) StatusCode() int { return 502 }

// 5c. A transient whole-batch Jev outage must not burn a healthy capture's
// poison-pill retry budget: it stays pending and settles once Jev returns.
func TestCaptureRouterRecoveryTransientResolveOutageDoesNotParkHealthyCaptures(t *testing.T) {
	ctx := context.Background()
	fastRetries(t)
	owner := "owner-recovery-outage"
	t.Setenv("CHOIR_OWNER_ID", owner)
	judge := &recoveryOutageJudge{fail: true, inner: &eventJudge{answers: map[string]eventAnswer{}}}
	rt, _ := testRuntime(t)
	rt.SetCandidateJudge(judge)
	computer := rt.cfg.ComputerID
	sink := newRouterCaptureSink()
	recoverySeedCapture(sink, "healthy-1", "Healthy harbor report", "https://www.bbc.co.uk/news/healthy-1", "Staff report.")
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	recoveryAppendArrival(t, rt, owner, computer, "rss:healthy",
		types.CaptureArrival{CaptureID: "healthy-1", Title: "Healthy harbor report", URL: "https://www.bbc.co.uk/news/healthy-1"})

	for tick := 1; tick <= captureRouterPoisonRetryLimit+2; tick++ {
		if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
			t.Fatalf("tick %d: %v", tick, err)
		}
		if park := recoveryParkRecord(t, rt, owner, computer, "healthy-1"); park != nil {
			t.Fatalf("healthy capture parked during transient outage after tick %d: %+v", tick, park)
		}
		if recoverySettled(t, rt, owner, computer, "healthy-1") {
			t.Fatalf("healthy capture settled during outage after tick %d", tick)
		}
		if cursor, head := recoveryCursorHead(t, rt, owner, computer); cursor != 0 || head == 0 {
			t.Fatalf("tick %d cursor=%d head=%d; want capture still pending", tick, cursor, head)
		}
	}
	judge.setFail(false)
	if _, err := rt.sweepCaptureRouterPending(ctx); err != nil {
		t.Fatalf("recovery tick after outage: %v", err)
	}
	if !recoverySettled(t, rt, owner, computer, "healthy-1") {
		t.Fatal("healthy capture did not settle after transient outage cleared")
	}
	if cursor, head := recoveryCursorHead(t, rt, owner, computer); cursor != head || head == 0 {
		t.Fatalf("cursor=%d head=%d; want advanced after recovery", cursor, head)
	}
}

func (j *recoveryBlockingJudge) Judge(ctx context.Context, _ json.RawMessage, _ map[string]json.RawMessage) (json.RawMessage, error) {
	j.enterOnce.Do(func() { close(j.entered) })
	<-ctx.Done()
	j.cancelOnce.Do(func() { close(j.canceled) })
	return nil, ctx.Err()
}

// 6. A recovery tick has a deadline: a hung judge/capture read must time out,
// release the owner's router guard, and leave live resolveEvents able to lock
// and flush normally.
func TestCaptureRouterRecoveryTickTimeoutReleasesGuardForLiveFlush(t *testing.T) {
	ctx := context.Background()
	shortened(t, &captureRouterRecoveryTickTimeout, 150*time.Millisecond)
	owner := "owner-recovery-timeout"
	t.Setenv("CHOIR_OWNER_ID", owner)
	blocking := &recoveryBlockingJudge{entered: make(chan struct{}), canceled: make(chan struct{})}
	rt, _ := testRuntime(t)
	rt.SetCandidateJudge(blocking)
	computer := rt.cfg.ComputerID
	sink := newRouterCaptureSink()
	recoverySeedCapture(sink, "timeout-1", "Timeout harbor report", "https://www.bbc.co.uk/news/timeout-1", "Staff report.")
	recoverySeedCapture(sink, "live-after-timeout", "Harbor reopens after storm", "https://www.dw.com/en/live-after-timeout", "Good body.")
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	recoveryAppendArrival(t, rt, owner, computer, "rss:timeout",
		types.CaptureArrival{CaptureID: "timeout-1", Title: "Timeout harbor report", URL: "https://www.bbc.co.uk/news/timeout-1"})

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	sweepErr := make(chan error, 1)
	go func() {
		_, err := rt.sweepCaptureRouterPending(runCtx)
		sweepErr <- err
	}()
	select {
	case <-blocking.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery tick never reached the judge")
	}

	select {
	case err := <-sweepErr:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timed-out recovery tick error = %v; want context.DeadlineExceeded", err)
		}
	case <-time.After(2 * time.Second):
		cancelRun()
		t.Fatal("recovery tick did not honor captureRouterRecoveryTickTimeout; guard could stay held")
	}
	guardFree(t, rt, owner, computer)

	// The live flush can take the guard and complete after the timed-out tick.
	rt.SetCandidateJudge(&eventJudge{answers: map[string]eventAnswer{}})
	liveCtx, cancelLive := context.WithTimeout(ctx, 3*time.Second)
	defer cancelLive()
	liveDone := make(chan error, 1)
	go func() {
		_, err := rt.resolveEvents(liveCtx, owner, computer, []eventInput{
			capItem("live-after-timeout", "Harbor reopens after storm", "https://www.dw.com/en/live-after-timeout", "Good body."),
		})
		liveDone <- err
	}()
	select {
	case err := <-liveDone:
		if err != nil {
			t.Fatalf("live resolveEvents after timed-out recovery tick: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("live resolveEvents could not acquire the router guard after recovery timed out")
	}
	guardFree(t, rt, owner, computer)
}
