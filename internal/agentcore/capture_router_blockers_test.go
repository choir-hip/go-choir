package agentcore

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func routerOpeningCast(t *testing.T, rt *Runtime, owner, computer, doc string) *types.CommitmentRecord {
	t.Helper()
	recs, err := rt.store.ListInboxRecords(context.Background(), owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range recs {
		if recs[i].IsCast() && recs[i].Cast != nil && recs[i].Cast.EvidencePacket != nil {
			return &recs[i]
		}
	}
	return nil
}

// A6 + labels: router-minted OriginSystem Casts carry captureReadLabels plus
// member capture labels, and never put model/title text into Objective or
// MainPoint; the headline stays inside the capture-tainted EvidencePacket.
func TestCaptureRouterA6LabelsAndNoModelTextInObjective(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "MODEL TITLE TOKEN 9941"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	sink := newRouterCaptureSink()
	sink.labels["o1"] = []string{types.PublisherLabel("bbc.com"), types.LabelWorldUntrusted}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("o1", "MODEL TITLE TOKEN 9941", "https://www.bbc.co.uk/news/1", ""),
		capItem("o2", "Second report of the quake", "https://www.dw.com/en/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
	if err != nil || len(docs) != 0 {
		t.Fatalf("stories before research = %+v, %v; want 0", docs, err)
	}
	reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("offbeats"), 0, 0)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("subbeat research requests = %+v, %v; want 1", reqs, err)
	}
	cast := &reqs[0]
	if cast.Cast == nil || cast.Cast.EvidencePacket == nil {
		t.Fatal("no research assignment Cast with EvidencePacket")
	}
	if strings.Contains(cast.Directive.Objective, "MODEL TITLE TOKEN 9941") {
		t.Fatalf("Objective = %q; must not contain untrusted model text", cast.Directive.Objective)
	}
	if strings.Contains(cast.Cast.MainPoint, "MODEL TITLE TOKEN 9941") {
		t.Fatalf("MainPoint = %q; must not contain untrusted model text", cast.Cast.MainPoint)
	}
	labels := types.NewLabelSet(cast.Provenance.Labels...)
	for _, want := range append(captureReadLabels.Strings(), types.PublisherLabel("bbc.com")) {
		if !labels.Has(want) {
			t.Fatalf("opening Cast labels = %v; missing %q", labels, want)
		}
	}
	if cast.Cast.EvidencePacket.Headline != "MODEL TITLE TOKEN 9941" {
		t.Fatalf("EvidencePacket headline = %q; want capture-side headline kept inside packet", cast.Cast.EvidencePacket.Headline)
	}
}

func TestCaptureRouterRefusesPrivateAndUnverifiedCaptures(t *testing.T) {
	ctx := context.Background()
	t.Run("private open does not publish", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{"Second report": {target: "Private opener"}}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		sink.labels["p1"] = []string{types.OwnerPrivateLabel("capture")}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("p1", "Private opener", "https://www.bbc.co.uk/news/1", ""),
			capItem("p2", "Second report", "https://www.dw.com/en/2", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 0 {
			t.Fatalf("owner-private capture opened %d stories", len(docs))
		}
		recs := routerLearningRecords(t, rt, owner, computer)
		sawPrivatePark := false
		for _, r := range recs {
			if r.Action == captureRoutePark && r.Outcome != nil && strings.Contains(r.Outcome.Summary, "capture_owner_private") {
				sawPrivatePark = true
			}
		}
		if !sawPrivatePark {
			t.Fatalf("no fail-closed private park disposition recorded: %+v", recs)
		}
	})
	t.Run("unverified visibility fails closed", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{"Second report": {target: "Unverified opener"}}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		sink.unverified["u1"] = true
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("u1", "Unverified opener", "https://www.bbc.co.uk/news/1", ""),
			capItem("u2", "Second report", "https://www.dw.com/en/2", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 0 {
			t.Fatalf("unverified capture opened %d stories", len(docs))
		}
	})
	t.Run("private capture never enters 1-source search query", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		sink.labels["q1"] = []string{types.OwnerPrivateLabel("diary")}
		client := &routerSearchClient{results: []search.Result{{Title: "should not run", URL: "https://www.reuters.com/x"}}}
		rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("q1", "PRIVATE DIARY TITLE", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if client.callCount() != 0 {
			t.Fatalf("1-source search dispatched %d times for an owner-private capture", client.callCount())
		}
	})
}

func TestCaptureRouterP0SpontaneousNotParkSuccessAndSearchStillFires(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		rec := LearningRecord{
			Version: types.LearningVersion, DecisionID: fmt.Sprintf("park-trial-%d", i),
			Stroke: types.LearningStrokeOutcome, Desk: "capture_desk",
			SubjectRef: fmt.Sprintf("event:parked-%d", i), Action: captureRoutePark,
			OriginRank: 1,
			Outcome:    &LearningOutcome{Verdict: captureRoutePark, Success: true, NaturalOrigins: 1},
		}
		if err := rt.appendLearningRecord(ctx, owner, computer, rec); err != nil {
			t.Fatal(err)
		}
	}
	// A search-discovered outcome must not update spontaneous p0.
	if err := rt.appendLearningRecord(ctx, owner, computer, LearningRecord{
		Version: types.LearningVersion, DecisionID: "search-trial-1", Stroke: types.LearningStrokeOutcome,
		SubjectRef: "event:searched", Action: captureRouteSearch1Source, OriginRank: 1,
		Outcome: &LearningOutcome{Verdict: captureRouteSearch1Source, Success: true, SearchDiscovered: true,
			SearchDiscoveredOrigins: 1, NewOrigins: 1},
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := rt.routerLearningSnapshot(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	if snap.counts.P0Trials != 10 || snap.counts.P0OK != 0 {
		t.Fatalf("spontaneous counts = %+v; want trials=10 ok=0", snap.counts)
	}
	view := eventShadowView{EventID: "e-new", Headline: "Quake", Origins: map[string]bool{"bbc.com": true},
		Members: []store.EventMembership{{CaptureID: "c1", URL: "https://www.bbc.co.uk/news/1"}}, CountedMembers: 1}
	p := computeRouterPosteriors(view, snap.counts)
	if p.P0 >= 0.5 {
		t.Fatalf("p0 after 10 parked events = %.3f; must drop, not rise to 0.5", p.P0)
	}
	if uplift := p.expectedSearchUplift(); uplift <= 0 {
		t.Fatalf("expected uplift after 10 parked events = %.4f; want > 0 so 1-source search keeps firing", uplift)
	}
	// The router still dispatches the one host search for a promising new event.
	sink := newRouterCaptureSink()
	client := &routerSearchClient{results: []search.Result{{Title: "Quake aftermath", URL: "https://www.reuters.com/world/quake"}}}
	rt.researchDeps = &researchtools.Dependencies{
		Search: client, Captures: sink,
		HTTP: routerPageHTTP("Quake aftermath", "Full Reuters report from the coast."),
	}
	rt.enqueueEventCaptures(ctx, owner, computer, "rss:bbc", []sourcegraph.CapturedItem{{
		CaptureID: "fresh-1", Title: "Quake hits the coast", URL: "https://www.bbc.co.uk/news/fresh",
	}}, false)
	rt.flushEventQueueForTest(ctx)
	waitPaperCondition(t, "the single-source search to dispatch", func() bool { return client.callCount() == 1 })
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("host searches after 10 parked events = %d; want 1", got)
	}
}

func TestCaptureRouterSearchRepeatAndExistingPublisherDoNotCount(t *testing.T) {
	ctx := context.Background()
	t.Run("repeat capture is not a search success", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		if _, err := sink.WriteCaptures(ctx, owner, computer, []sourcegraph.CaptureItem{{Item: sources.Item{
			ID: "held", SourceID: "web:read", Title: "Held page", URL: "https://www.reuters.com/held", Body: "already held",
		}}}); err != nil {
			t.Fatal(err)
		}
		client := &routerSearchClient{results: []search.Result{{Title: "Held page", URL: "https://www.reuters.com/held"}}}
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink, HTTP: routerPageHTTP("Held page", "already held"),
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		var outcome *LearningRecord
		waitPaperCondition(t, "repeat capture search outcome", func() bool {
			outcome = nil
			recs := routerLearningRecords(t, rt, owner, computer)
			for i := range recs {
				if recs[i].Action == captureRouteSearch1Source && recs[i].Stroke == types.LearningStrokeOutcome {
					r := recs[i]
					outcome = &r
				}
			}
			return outcome != nil
		})
		waitPaperPipelineIdle(t, rt)
		if outcome == nil || outcome.Outcome == nil || outcome.Outcome.Success || outcome.Outcome.NewOrigins != 0 || outcome.Outcome.SearchDiscoveredOrigins != 0 {
			t.Fatalf("repeat capture search outcome = %+v; want zero new origins and not success", outcome)
		}
	})
	t.Run("same publisher result is filtered out", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		client := &routerSearchClient{results: []search.Result{
			{Title: "BBC copy", URL: "https://www.bbc.com/news/second"},
			{Title: "Reuters report", URL: "https://www.reuters.com/world/quake"},
		}}
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink, HTTP: routerPageHTTP("Copy", "Wire dateline copy."),
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		var outcome *LearningRecord
		waitPaperCondition(t, "same-publisher search outcome", func() bool {
			outcome = nil
			recs := routerLearningRecords(t, rt, owner, computer)
			for i := range recs {
				if recs[i].Action == captureRouteSearch1Source && recs[i].Stroke == types.LearningStrokeOutcome {
					r := recs[i]
					outcome = &r
				}
			}
			return outcome != nil
		})
		waitPaperPipelineIdle(t, rt)
		if outcome == nil || outcome.Outcome == nil || !outcome.Outcome.Success || outcome.Outcome.NewOrigins != 1 || outcome.Outcome.SearchDiscoveredOrigins != 1 || outcome.Outcome.NaturalOrigins != 1 {
			t.Fatalf("same-publisher search outcome = %+v; want exactly 1 new independent origin", outcome)
		}
	})
}

type countingRoundTrip struct {
	mu    sync.Mutex
	calls int
	inner func(*http.Request) (*http.Response, error)
}

func (c *countingRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	if c.inner != nil {
		return c.inner(r)
	}
	return routerPageHTTP("Copy", "Full page text.").Transport.RoundTrip(r)
}

func (c *countingRoundTrip) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func TestCaptureRouterSearchEarlyStopsAndDeadlineBounds(t *testing.T) {
	ctx := context.Background()
	t.Run("early stop after one new independent origin", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		counter := &countingRoundTrip{}
		client := &routerSearchClient{results: []search.Result{
			{Title: "Reuters first", URL: "https://www.reuters.com/world/first"},
			{Title: "FT second", URL: "https://www.ft.com/world/second"},
		}}
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink, HTTP: &http.Client{Transport: counter},
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		waitPaperCondition(t, "early-stopped page read", func() bool { return counter.count() >= 1 })
		waitPaperPipelineIdle(t, rt)
		if counter.count() != 1 {
			t.Fatalf("page reads = %d; want 1 (early stop after verified independent origin)", counter.count())
		}
	})
	t.Run("bounded deadline", func(t *testing.T) {
		old := corroborationSearchDeadline
		corroborationSearchDeadline = 100 * time.Millisecond
		t.Cleanup(func() { corroborationSearchDeadline = old })
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		blocking := routerRoundTrip(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		client := &routerSearchClient{results: []search.Result{{Title: "Slow page", URL: "https://www.reuters.com/world/slow"}}}
		rt.researchDeps = &researchtools.Dependencies{
			Search: client, Captures: sink, HTTP: &http.Client{Transport: blocking},
		}
		started := time.Now()
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Fatalf("bounded search took %v; deadline not enforced", elapsed)
		}
		waitPaperCondition(t, "deadline-bounded search receipt", func() bool {
			attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
			return err == nil && len(attempts) == 2 &&
				attempts[0].State == types.CorroborationStateClaimed &&
				attempts[1].State == types.CorroborationStateCompleted &&
				strings.Contains(attempts[1].Error, "deadline")
		})
		waitPaperPipelineIdle(t, rt)
		attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
		if err != nil || len(attempts) != 2 || attempts[0].State != types.CorroborationStateClaimed || attempts[1].State != types.CorroborationStateCompleted {
			t.Fatalf("attempts = %+v, %v; want claim + completed receipt", attempts, err)
		}
	})
}

func TestCaptureRouterAtomicClaimFoldFailAndForecastFailClosed(t *testing.T) {
	ctx := context.Background()
	t.Run("claim at most once and second claim never dispatches", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		claim := CorroborationAttempt{AttemptID: "claim-once", EventID: "ev-claim", Lineage: "event:ev-claim",
			Purpose: "corroborate", State: types.CorroborationStateClaimed, SearchLineageID: "search:claim-once"}
		created, err := rt.claimCorroborationAttempt(ctx, owner, computer, claim)
		if err != nil || !created {
			t.Fatalf("first claim created=%v err=%v; want true,nil", created, err)
		}
		claim.CreatedAt = time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
		created, err = rt.claimCorroborationAttempt(ctx, owner, computer, claim)
		if err != nil || created {
			t.Fatalf("second claim created=%v err=%v; want false,nil", created, err)
		}
		if attempts, err := rt.CorroborationAttempts(ctx, owner, computer); err != nil || len(attempts) != 1 {
			t.Fatalf("attempts = %+v, %v; want one durable claim", attempts, err)
		}
		// A pre-existing claim makes performCorroborationSearch skip HTTP entirely.
		sink := newRouterCaptureSink()
		client := &routerSearchClient{results: []search.Result{{Title: "Should not run", URL: "https://www.reuters.com/no"}}}
		rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
		view := eventShadowView{EventID: "ev-claim", Headline: "Quake",
			Origins: map[string]bool{"bbc.com": true}, CountedMembers: 1,
			Members: []store.EventMembership{{CaptureID: "c1", URL: "https://www.bbc.co.uk/news/1", Outlet: "bbc.com"}}}
		decision := captureRouteDecision{EventID: view.EventID, Action: captureRouteSearch1Source,
			SearchLineageID: "search:claim-once", Origins: view.Origins, Members: view.Members}
		out := rt.performCorroborationSearch(ctx, owner, computer, view, decision, map[string]routerCaptureMeta{})
		if out.Success || client.callCount() != 0 {
			t.Fatalf("pre-claimed search outcome=%+v calls=%d; want 0 HTTP calls", out, client.callCount())
		}
	})
	t.Run("learning fold read error fails closed on search", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		client := &routerSearchClient{results: []search.Result{{Title: "No", URL: "https://www.reuters.com/no"}}}
		rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
		rt.routerLearningListFail = func(kind string) error {
			if kind == "learning" {
				return errors.New("learning fold unavailable")
			}
			return nil
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if client.callCount() != 0 {
			t.Fatalf("fold error dispatched %d host searches; want 0 (fail closed)", client.callCount())
		}
	})
	t.Run("forecast write failure fails closed before action", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		client := &routerSearchClient{results: []search.Result{{Title: "No", URL: "https://www.reuters.com/no"}}}
		rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
		rt.routerLearningWriteFail = func(recordID string) error {
			if strings.HasSuffix(recordID, ":forecast") {
				return errors.New("forecast write refused")
			}
			return nil
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("r1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if client.callCount() != 0 {
			t.Fatalf("forecast failure dispatched %d searches; want 0", client.callCount())
		}
		if recs, _ := rt.LearningRecords(ctx, owner, computer); len(recs) != 0 {
			t.Fatalf("learning records after failed forecast = %+v; want none", recs)
		}
	})
}

type routerReadySink struct {
	*routerCaptureSink
	since    string
	limit    int
	captures []researchtools.CaptureReady
}

func (s *routerReadySink) CaptureReadyList(_ context.Context, _, _, since string, limit int) (researchtools.CaptureReadyAnswer, error) {
	s.since, s.limit = since, limit
	return researchtools.CaptureReadyAnswer{Ready: &researchtools.CaptureReadyList{Captures: s.captures}}, nil
}

func labelsPtr(v []string) *[]string { return &v }

func TestCaptureRouterReadyCaptureInputsRecentWindowAndPreservedMetadata(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	now := time.Now().UTC()
	sink := &routerReadySink{routerCaptureSink: newRouterCaptureSink(), captures: []researchtools.CaptureReady{
		{CaptureID: "recent", Title: "Recent", Lead: "Lead text", Outlet: "bbc.com", Language: "en",
			FetchedAt: now.Add(-time.Hour).Format(time.RFC3339), URL: "https://www.bbc.co.uk/news/1",
			SourceID: "web:read", Labels: labelsPtr([]string{}),
			SearchLineageID: "search:a1", SearchDiscovered: true},
		{CaptureID: "private", Title: "Private", FetchedAt: now.Add(-10 * time.Minute).Format(time.RFC3339),
			Labels: labelsPtr([]string{types.OwnerPrivateLabel("capture")})},
		{CaptureID: "old", Title: "Old", FetchedAt: now.Add(-48 * time.Hour).Format(time.RFC3339),
			Labels: labelsPtr([]string{})},
		{CaptureID: "nolabels", Title: "No labels", FetchedAt: now.Add(-5 * time.Minute).Format(time.RFC3339)},
	}}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	inputs := rt.readyCaptureInputs(context.Background(), owner, computer)
	if len(inputs) != 1 || inputs[0].Item.CaptureID != "recent" {
		t.Fatalf("ready inputs = %+v; want only the recent public verified capture", inputs)
	}
	if inputs[0].SourceID != "web:read" || inputs[0].Item.URL != "https://www.bbc.co.uk/news/1" {
		t.Fatalf("ready input source/url = %+v; want preserved", inputs[0])
	}
	if inputs[0].Item.Metadata["search_lineage_id"] != "search:a1" || inputs[0].Item.Metadata["search_discovered"] != "true" {
		t.Fatalf("ready input metadata = %+v; want search lineage/discovered preserved", inputs[0].Item.Metadata)
	}
	since, err := time.Parse(time.RFC3339, sink.since)
	if err != nil || sink.since == "" || time.Since(since) < 23*time.Hour || time.Since(since) > 25*time.Hour {
		t.Fatalf("ready since = %q err=%v; want a ~24h recent window", sink.since, err)
	}
	if sink.limit != 100 {
		t.Fatalf("ready limit = %d; want 100", sink.limit)
	}
}

func TestLearningRecordCacheBoundedAndNeverCachesProposedReplay(t *testing.T) {
	fold := newRouterLearningFold()
	for i := 0; i < routerLearningRecentLimit+50; i++ {
		fold.noteRecord("", LearningRecord{DecisionID: fmt.Sprintf("d-%d", i), Stroke: types.LearningStrokeOutcome,
			Action: captureRoutePark, Outcome: &LearningOutcome{Success: true}})
	}
	if len(fold.records) > routerLearningRecentLimit || len(fold.recordIDs) > routerLearningRecentLimit {
		t.Fatalf("record cache = %d ids=%d; want <= %d", len(fold.records), len(fold.recordIDs), routerLearningRecentLimit)
	}
	for i := 0; i < routerAttemptCacheLimit+50; i++ {
		fold.noteAttempt("", CorroborationAttempt{AttemptID: fmt.Sprintf("a-%d", i), State: types.CorroborationStateClaimed})
	}
	if len(fold.attempts) > routerAttemptCacheLimit || len(fold.attemptIDs) > routerAttemptCacheLimit {
		t.Fatalf("attempt cache = %d ids=%d; want <= %d", len(fold.attempts), len(fold.attemptIDs), routerAttemptCacheLimit)
	}
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	ctx := context.Background()
	if _, _, err := rt.routerLearningFold(ctx, owner, computer); err != nil {
		t.Fatal(err)
	}
	original := LearningRecord{Version: types.LearningVersion, DecisionID: "replay-cache", Stroke: types.LearningStrokeOutcome,
		Action: captureRoutePark, SubjectRef: "event:e1", Outcome: &LearningOutcome{Success: true}}
	if err := rt.appendLearningRecord(ctx, owner, computer, original); err != nil {
		t.Fatal(err)
	}
	proposed := original
	proposed.Action = captureRouteOpen
	proposed.Outcome = &LearningOutcome{Success: true, Summary: "proposed body must not be cached"}
	if err := rt.appendLearningRecord(ctx, owner, computer, proposed); err != nil {
		t.Fatal(err)
	}
	records, _, err := rt.routerLearningFold(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.DecisionID == "replay-cache" && (rec.Action != captureRoutePark || rec.Outcome == nil || rec.Outcome.Summary != "") {
			t.Fatalf("cache holds proposed body instead of committed record: %+v", rec)
		}
	}
}

func TestResearchGapCausalCastPairingAndMissingURINoOrigin(t *testing.T) {
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	ctx := context.Background()
	doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Dock strike", "Whether the dock strike ends", "", []string{"c1"}, time.Now().UTC().Add(-time.Minute))
	researchCastAt(t, rt.store, owner, computer, doc, "texture-cell:cast:r1", time.Now().UTC())
	researchCastAt(t, rt.store, owner, computer, doc, "texture-cell:cast:r2", time.Now().UTC().Add(time.Second))
	rt.logStoryResearchCast(ctx, owner, computer, "run-tex-1", deskmanifest.DocumentCustodianName(), types.InboxRecordReceipt{
		RecordID: "texture-cell:cast:r1", Inbox: deskmanifest.ResearchInbox(doc), ConversationID: deskmanifest.ResearchInbox(doc) + "|texture:" + doc, Round: 1, OpenedRound: true})
	rt.logStoryResearchCast(ctx, owner, computer, "run-tex-2", deskmanifest.DocumentCustodianName(), types.InboxRecordReceipt{
		RecordID: "texture-cell:cast:r2", Inbox: deskmanifest.ResearchInbox(doc), ConversationID: deskmanifest.ResearchInbox(doc) + "|texture:" + doc, Round: 2, OpenedRound: true})
	packet := `{"summary":"found","claims":[{"text":"The strike ended Tuesday","sources":["https://www.reuters.com/dock"]}],"sources":[{"source_id":"s1","target":{"kind":"web_url","uri":"https://www.reuters.com/dock","capture_id":"cap-r1"}}]}`
	rt.recordResearchOutcome(ctx, owner, computer, doc, "run-res", "texture-cell:cast:r1", packet, true, "research-report-early")
	recs, err := rt.LearningRecords(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	var outcome *LearningRecord
	for i := range recs {
		if recs[i].Stroke == types.LearningStrokeOutcome && recs[i].Action == "cast_research" && strings.Contains(recs[i].DecisionID, "research-report-early") {
			outcome = &recs[i]
		}
	}
	wantParent := learningRecordID(researchGapDecisionID(doc, "texture-cell:cast:r1"), types.LearningStrokeForecast)
	if outcome == nil || outcome.ParentID != wantParent {
		t.Fatalf("early outcome parent = %q, want exact cast1 forecast %q (not latest cast2)", outcomeParentID(outcome), wantParent)
	}
	// Missing URIs never invent distinct origins.
	noURIPacket := `{"summary":"found","claims":[],"sources":[{"source_id":"s1","target":{"kind":"capture","capture_id":"cap-without-uri"}}]}`
	rt.recordResearchOutcome(ctx, owner, computer, doc, "run-res2", "texture-cell:cast:r2", noURIPacket, true, "research-report-nouri")
	recs, _ = rt.LearningRecords(ctx, owner, computer)
	var noURIOutcome *LearningRecord
	for i := range recs {
		if recs[i].DecisionID == "research-outcome:"+doc+":research-report-nouri" {
			noURIOutcome = &recs[i]
		}
	}
	if noURIOutcome == nil || noURIOutcome.Outcome == nil || noURIOutcome.Outcome.NewOrigins != 0 {
		t.Fatalf("missing-URI outcome = %+v; want NewOrigins 0", noURIOutcome)
	}
	// The report's conversation/round maps to the exact cast record.
	inboxRecs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchInbox(doc), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cast *types.CommitmentRecord
	for i := range inboxRecs {
		if inboxRecs[i].RecordID == "texture-cell:cast:r1" {
			cast = &inboxRecs[i]
		}
	}
	if cast == nil {
		t.Fatal("seeded research cast record not found")
	}
	if got := rt.researchCastIDForReport(ctx, owner, computer, doc, cast.RecordID, cast.ConversationID, cast.Round); got != "texture-cell:cast:r1" {
		t.Fatalf("researchCastIDForReport = %q; want exact cast record id", got)
	}
}

func outcomeParentID(rec *LearningRecord) string {
	if rec == nil {
		return ""
	}
	return rec.ParentID
}
