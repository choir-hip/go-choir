package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func seedRouterStoreEvent(t *testing.T, rt *Runtime, owner, computer, eventID, headline string, members ...store.EventMembership) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Add(-10 * time.Minute)
	if _, _, err := rt.store.PutWorldEvent(ctx, store.WorldEvent{
		OwnerID: owner, ComputerID: computer, EventID: eventID, Headline: headline,
		OpenedBy: members[0].CaptureID, OpenedOutlet: members[0].Outlet, FirstSeen: now,
	}); err != nil {
		t.Fatalf("seed event %s: %v", eventID, err)
	}
	for i := range members {
		m := members[i]
		m.OwnerID, m.ComputerID, m.EventID = owner, computer, eventID
		if m.ResolvedAt.IsZero() {
			m.ResolvedAt = now
		}
		if m.CapturedAt.IsZero() {
			m.CapturedAt = now
		}
		if m.P <= 0 {
			m.P = 1
		}
		if i == 0 {
			m.Opened = true
		}
		if _, _, err := rt.store.PutEventMembership(ctx, m); err != nil {
			t.Fatalf("seed membership %s/%s: %v", eventID, m.CaptureID, err)
		}
	}
}

// P0 (rev3): rt.Start must not route or search pre-existing unsettled events,
// and must not block boot on capture routing or web search.
func TestCaptureRouterBootDoesNotRouteOrSearchUnsettledEvents(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-router-boot", rt.TextureComputerID()
	ctx := context.Background()
	t.Setenv("CHOIR_OWNER_ID", owner)
	rt.selfdevRouteOwnerID = owner // make the owner reachable to the old boot reconcile
	sink := newRouterCaptureSink()
	client := &routerSearchClient{results: []search.Result{{Title: "Boot search must not run", URL: "https://www.reuters.com/boot"}}}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink, Search: client, HTTP: routerPageHTTP("Boot", "Boot search body.")}
	corroboratedID := eventID(computer, "boot-c1")
	seedRouterStoreEvent(t, rt, owner, computer, corroboratedID, "Boot corroborated event",
		store.EventMembership{CaptureID: "boot-c1", URL: "https://www.bbc.co.uk/news/boot1", Title: "Boot corroborated event", Outlet: "bbc.com"},
		store.EventMembership{CaptureID: "boot-c2", URL: "https://www.dw.com/en/boot2", Title: "Boot second report", Outlet: "dw.com"},
	)
	singleID := eventID(computer, "boot-s1")
	seedRouterStoreEvent(t, rt, owner, computer, singleID, "Boot single origin event",
		store.EventMembership{CaptureID: "boot-s1", URL: "https://www.bbc.co.uk/news/boot3", Title: "Boot single origin event", Outlet: "bbc.com"},
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.Start(ctx)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("rt.Start blocked (capture routing must not run inside boot)")
	}

	if got := client.callCount(); got != 0 {
		t.Fatalf("boot dispatched %d web searches; want 0", got)
	}
	if docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); err != nil || len(docs) != 0 {
		t.Fatalf("boot opened stories = %+v, %v; want 0", docs, err)
	}
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.SubjectRef == "event:"+corroboratedID || rec.SubjectRef == "event:"+singleID {
			t.Fatalf("boot recorded capture-router learning record %+v; want none", rec)
		}
	}
}

// P0 (rev3): a live flush routes only events touched by its captures plus the
// in-memory retry queue, never pre-cutover historical events.
func TestCaptureRouterLiveFlushDoesNotRetroactivelyRoutePreCutoverEvents(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	oldID := eventID(computer, "old-c1")
	seedRouterStoreEvent(t, rt, owner, computer, oldID, "Pre-cutover corroborated event",
		store.EventMembership{CaptureID: "old-c1", URL: "https://www.bbc.co.uk/news/old1", Title: "Pre-cutover corroborated event", Outlet: "bbc.com"},
		store.EventMembership{CaptureID: "old-c2", URL: "https://www.dw.com/en/old2", Title: "Old second report", Outlet: "dw.com"},
	)
	newInput := capItem("new-research", "A new research page", "https://read.example/new", "")
	newInput.Research = true
	newInput.SourceID = sourcegraph.ReadSourceID
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{newInput}); err != nil {
		t.Fatal(err)
	}
	if docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); err != nil || len(docs) != 0 {
		t.Fatalf("pre-cutover corroborated event opened stories = %+v, %v; want 0", docs, err)
	}
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.SubjectRef == "event:"+oldID {
			t.Fatalf("pre-cutover event routed: %+v", rec)
		}
	}
}

// P0 (rev3): posteriors update incrementally inside one flush: after the first
// search fails, the second single-source event parks instead of searching.
func TestCaptureRouterPosteriorsUpdateIncrementallyWithinFlush(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := &routerSearchClient{}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink, Search: client}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("f1", "First failed search event", "https://www.bbc.co.uk/news/f1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	waitRouterSearchOutcomeRecorded(t, rt, owner, computer)
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("search calls for the first event = %d; want 1", got)
	}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("f2", "Second event after failed search", "https://www.dw.com/en/f2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("search calls after the first failed search = %d; want 1 (second event must see updated posteriors)", got)
	}
	var searchOutcomes, parkedForUplift int
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source {
			searchOutcomes++
		}
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRoutePark && rec.Outcome != nil &&
			rec.Outcome.Summary == "parked: expected_uplift_not_positive" {
			parkedForUplift++
		}
	}
	if searchOutcomes != 1 || parkedForUplift != 1 {
		t.Fatalf("search outcomes=%d parked_for_uplift=%d; want 1 and 1", searchOutcomes, parkedForUplift)
	}
}

type flakyReadRouterSink struct {
	*routerCaptureSink
	mu       sync.Mutex
	failures map[string]int
}

func (s *flakyReadRouterSink) ReadCapture(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error) {
	s.mu.Lock()
	if s.failures[id] > 0 {
		s.failures[id]--
		s.mu.Unlock()
		return nil, context.DeadlineExceeded
	}
	s.mu.Unlock()
	return s.routerCaptureSink.ReadCapture(ctx, id, from, maxChars)
}

// P0 (rev3): a transient ReadCapture failure leaves the event generation
// unsettled (no terminal park) and the next live flush retries and opens it.
func TestCaptureRouterReadCaptureTransientFailureRetriesAndOpens(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := &flakyReadRouterSink{routerCaptureSink: newRouterCaptureSink(), failures: map[string]int{"o1": 1}}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("o1", "First report of the quake", "https://www.bbc.co.uk/news/1", ""),
		capItem("o2", "Second report of the quake", "https://www.dw.com/en/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 0 {
		t.Fatalf("transient read failure opened %d stories; want 0", len(docs))
	}
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRoutePark {
			t.Fatalf("transient read failure wrote a terminal park outcome: %+v", rec)
		}
	}
	// Next live flush (even with no new captures) retries the in-memory queue.
	if _, err := rt.resolveEvents(ctx, owner, computer, nil); err != nil {
		t.Fatal(err)
	}
	if docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); err != nil || len(docs) != 1 {
		t.Fatalf("retry after transient read failure produced stories=%+v err=%v; want 1", docs, err)
	}
}

// P0 (rev3): a transient learning-fold read failure leaves the event unsettled
// and a later live flush retries; the 1-source search still runs.
func TestCaptureRouterLearningFoldTransientFailureRetriesAndSearches(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	sink := newRouterCaptureSink()
	client := &routerSearchClient{results: []search.Result{{Title: "Quake aftermath", URL: "https://www.reuters.com/world/quake"}}}
	rt.researchDeps = &researchtools.Dependencies{
		Captures: sink, Search: client,
		HTTP: routerPageHTTP("Quake aftermath", "Full Reuters reporting from the coast."),
	}
	failOnce := true
	rt.routerLearningListFail = func(kind string) error {
		if kind == "learning" && failOnce {
			failOnce = false
			return errors.New("learning fold unavailable")
		}
		return nil
	}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("c1", "Quake hits the coast", "https://www.bbc.co.uk/news/1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if got := client.callCount(); got != 0 {
		t.Fatalf("fold failure dispatched %d searches; want 0 (fail closed)", got)
	}
	if recs, _ := rt.LearningRecords(ctx, owner, computer); len(recs) != 0 {
		t.Fatalf("fold failure wrote learning records %+v; want none (no terminal park)", recs)
	}
	// Next live flush retries the queued event, loads the fold and searches.
	if _, err := rt.resolveEvents(ctx, owner, computer, nil); err != nil {
		t.Fatal(err)
	}
	waitPaperCondition(t, "retry after fold failure to dispatch its search", func() bool { return client.callCount() == 1 })
	waitRouterSearchOutcomeRecorded(t, rt, owner, computer)
	waitPaperPipelineIdle(t, rt)
	if got := client.callCount(); got != 1 {
		t.Fatalf("retry after fold failure search calls = %d; want 1", got)
	}
	// The search result capture is a separate research event and may
	// legitimately park; the original event generation must not gain a
	// terminal park outcome.
	origEvent := eventOf(t, rt, owner, computer, "c1")
	sawSearchOutcome := false
	for _, rec := range routerLearningRecords(t, rt, owner, computer) {
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRoutePark && rec.SubjectRef == "event:"+origEvent {
			t.Fatalf("fold retry wrote terminal park outcome for the retried event: %+v", rec)
		}
		if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteSearch1Source {
			sawSearchOutcome = true
		}
	}
	if !sawSearchOutcome {
		t.Fatal("retry after fold failure recorded no search outcome")
	}
}

// P0 guest-security (rev3): a malformed private label must fail closed in the
// router: it never opens, feeds or searches, and never becomes verified public.
func TestCaptureRouterMalformedPrivateLabelNeverOpensFeedsOrSearches(t *testing.T) {
	ctx := context.Background()
	t.Run("corroborated open refused", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Second report": {target: "Malformed private opener"},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		sink := newRouterCaptureSink()
		sink.labels["m1"] = []string{types.LabelOwnerPrivatePrefix} // malformed owner_private:
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("m1", "Malformed private opener", "https://www.bbc.co.uk/news/1", ""),
			capItem("m2", "Second report", "https://www.dw.com/en/2", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 0 {
			t.Fatalf("malformed private label opened %d stories", len(docs))
		}
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && (rec.Action == captureRouteOpen || rec.Action == captureRouteFeed) {
				t.Fatalf("malformed private label reached action %s: %+v", rec.Action, rec)
			}
		}
	})
	t.Run("one-source search refused", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		sink := newRouterCaptureSink()
		sink.labels["m3"] = []string{"owner_private:capture "}
		client := &routerSearchClient{results: []search.Result{{Title: "Must not run", URL: "https://www.reuters.com/no"}}}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink, Search: client}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("m3", "PRIVATE MALFORMED HEADLINE", "https://www.bbc.co.uk/news/3", ""),
		}); err != nil {
			t.Fatal(err)
		}
		if got := client.callCount(); got != 0 {
			t.Fatalf("malformed private label dispatched %d searches; want 0", got)
		}
	})
	t.Run("private opening headline never becomes search query", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		sink := newRouterCaptureSink()
		sink.labels["private-open"] = []string{types.OwnerPrivateLabel("capture")}
		client := &routerSearchClient{results: []search.Result{{Title: "Must not run", URL: "https://www.reuters.com/no"}}}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink, Search: client}
		view := eventShadowView{
			EventID: "ev-private-open", Headline: "SECRET PRIVATE HEADLINE", OpenedBy: "private-open",
			Origins: map[string]bool{"dw.com": true}, CountedMembers: 1,
			Members: []store.EventMembership{{CaptureID: "public-member", URL: "https://www.dw.com/en/2", Outlet: "dw.com"}},
		}
		decision := captureRouteDecision{EventID: view.EventID, Action: captureRouteSearch1Source,
			SearchLineageID: "search:private-open", Origins: view.Origins, Members: view.Members}
		out := rt.performCorroborationSearch(ctx, owner, computer, view, decision, map[string]routerCaptureMeta{})
		if out.Verdict != "error" || client.callCount() != 0 {
			t.Fatalf("private opening headline outcome=%+v calls=%d; want fail-closed with no search", out, client.callCount())
		}
	})
}

// P0 (rev3): neighbor recovery preserves search lineage/discovery provenance
// and fails closed on unknown provenance, so it never increments spontaneous p0.
func TestEventLayerNeighborRecoveryPreservesSearchProvenanceAndNeverClearsP0(t *testing.T) {
	readCapture := func(s *metaNeighbourSink) func(context.Context, string, int, int) (json.RawMessage, error) {
		return func(_ context.Context, id string, _, _ int) (json.RawMessage, error) {
			payload := map[string]any{"capture_id": id, "body": s.reads[id], "labels": []string{}}
			if meta, ok := s.meta[id]; ok {
				payload["title"] = meta.Title
				payload["url"] = meta.URL
				payload["search_lineage_id"] = meta.SearchLineageID
				payload["search_discovered"] = meta.SearchDiscovered
				payload["search_provenance_known"] = meta.SearchProvenanceKnown
			}
			return json.Marshal(payload)
		}
	}
	run := func(t *testing.T, metadataKnown bool, searchDiscovered bool, lineage string) {
		t.Helper()
		ctx := context.Background()
		oldFetched := time.Now().UTC().Add(-2 * time.Hour)
		peer := webCaptureMeta("oldpeer", "Harbour reopens after the storm", "https://www.bbc.co.uk/news/old", "rss:bbc", oldFetched)
		peer.SearchProvenanceKnown = metadataKnown
		peer.SearchDiscovered = searchDiscovered
		peer.SearchLineageID = lineage
		metaSink := &metaNeighbourSink{
			neighbourSink: &neighbourSink{near: map[string][]string{"in1": {"oldpeer"}}},
			meta:          map[string]objectgraph.WebCaptureMetadata{"oldpeer": peer},
			reads:         map[string]string{"oldpeer": "The harbour reopened to shipping traffic after the storm."},
		}
		// Override ReadCapture with labelled answers through a tiny wrapper
		// type so the router's visibility gate can verify both captures.
		wrap := &labelledReadSink{metaNeighbourSink: metaSink, read: readCapture(metaSink)}
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Port reopens after storm damage": {target: "Harbour reopens after the storm", p: 0.95},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		rt.researchDeps = &researchtools.Dependencies{Captures: wrap}
		evID := eventID(computer, "oldpeer")
		if err := rt.appendLearningRecord(ctx, owner, computer, LearningRecord{
			Version: types.LearningVersion, DecisionID: "seed-neighbor-park", Stroke: types.LearningStrokeOutcome,
			Desk: "capture_desk", SubjectRef: "event:" + evID, Action: captureRoutePark, OriginRank: 1,
			Outcome: &LearningOutcome{Verdict: captureRoutePark, Success: true, NaturalOrigins: 1},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", ""),
		}); err != nil {
			t.Fatal(err)
		}
		m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer")
		if err != nil || !found {
			t.Fatalf("recovered peer membership=%+v found=%v err=%v", m, found, err)
		}
		if m.SearchDiscovered == false {
			t.Fatalf("recovered peer lost non-spontaneous flag: %+v", m)
		}
		if searchDiscovered && m.SearchLineageID != lineage {
			t.Fatalf("recovered peer lineage=%q want %q", m.SearchLineageID, lineage)
		}
		snap, err := rt.routerLearningSnapshot(ctx, owner, computer)
		if err != nil {
			t.Fatal(err)
		}
		if snap.counts.P0OK != 0 {
			t.Fatalf("recovered peer incremented spontaneous p0: counts=%+v", snap.counts)
		}
		openFound := false
		for _, rec := range routerLearningRecords(t, rt, owner, computer) {
			if rec.Stroke == types.LearningStrokeOutcome && rec.Action == captureRouteOpen {
				openFound = true
				if rec.Outcome == nil || rec.Outcome.NaturalOrigins != 1 || rec.Outcome.SearchDiscoveredOrigins < 1 {
					t.Fatalf("open outcome counted recovered peer as natural: %+v", rec.Outcome)
				}
			}
		}
		if !openFound {
			t.Fatal("no open outcome recorded for corroborated event")
		}
	}
	t.Run("search-derived peer retains lineage", func(t *testing.T) {
		run(t, true, true, "search:neighbor-1")
	})
	t.Run("unknown provenance fails closed", func(t *testing.T) {
		run(t, false, false, "")
	})
}

type labelledReadSink struct {
	*metaNeighbourSink
	read func(context.Context, string, int, int) (json.RawMessage, error)
}

func (s *labelledReadSink) ReadCapture(ctx context.Context, id string, from, maxChars int) (json.RawMessage, error) {
	return s.read(ctx, id, from, maxChars)
}

// P0 guest-security (rev4): served answers for malformed owner-private labels
// still deny engineering through captureServedTo.
func TestCaptureServedToDeniesEngineeringOnServedMalformedPrivateLabels(t *testing.T) {
	engineering, ok := objectgraph.DeskWriter(agentprofile.Engineering)
	if !ok {
		t.Fatal("engineering desk has no objectgraph writer")
	}
	for name, labels := range map[string][]string{
		"bad atom beside private": {"owner_private:capture", "bad atom"},
		"trailing space label":    {"owner_private:capture "},
	} {
		t.Run(name, func(t *testing.T) {
			served, err := json.Marshal(map[string]any{"labels": labels})
			if err != nil {
				t.Fatal(err)
			}
			got := captureRecordLabels(json.RawMessage(served))
			if !got.OwnerPrivate() {
				t.Fatalf("served labels %v parsed as %v; want owner_private", labels, got)
			}
			if captureServedTo(engineering, true, got) {
				t.Fatalf("engineering served malformed owner-private labels %v", got)
			}
		})
	}
}

// P0 (rev4): a private opener whose membership failed to write must never leak
// its headline into an open or feed EvidencePacket; the packet uses the first
// verified public member title instead.
func TestCaptureRouterPrivateOpenerHeadlineNeverEntersOpenOrFeedEvidencePacket(t *testing.T) {
	ctx := context.Background()
	const secret = "SECRET PRIVATE OPENER HEADLINE"
	newView := func(eventID string) eventShadowView {
		return eventShadowView{
			EventID: eventID, Headline: secret, OpenedBy: "secret-opener",
			Origins:        map[string]bool{"bbc.com": true, "dw.com": true},
			Publishers:     map[string]bool{"bbc.com": true, "dw.com": true},
			CountedMembers: 2,
			Members: []store.EventMembership{
				{CaptureID: "pub1", URL: "https://www.bbc.co.uk/news/pub1", Title: "Public report one", Outlet: "bbc.com"},
				{CaptureID: "pub2", URL: "https://www.dw.com/en/pub2", Title: "Public report two", Outlet: "dw.com"},
			},
		}
	}
	newSink := func() *routerCaptureSink {
		sink := newRouterCaptureSink()
		sink.labels["secret-opener"] = []string{types.OwnerPrivateLabel("capture")}
		sink.items["secret-opener"] = sourcegraph.CaptureItem{Item: sources.Item{Title: "PRIVATE OPENER HEADLINE", URL: "https://www.bbc.co.uk/news/secret"}}
		sink.items["pub1"] = sourcegraph.CaptureItem{Item: sources.Item{Title: "Public report one", URL: "https://www.bbc.co.uk/news/pub1"}}
		sink.items["pub2"] = sourcegraph.CaptureItem{Item: sources.Item{Title: "Public report two", URL: "https://www.dw.com/en/pub2"}}
		return sink
	}
	t.Run("open", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		rt.researchDeps = &researchtools.Dependencies{Captures: newSink()}
		rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{newView("ev-private-opener-open")})
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("open stories=%+v err=%v; want 1", docs, err)
		}
		opening := routerOpeningCast(t, rt, owner, computer, docs[0].DocID)
		if opening == nil || opening.Cast.EvidencePacket == nil {
			t.Fatal("no opening Cast with EvidencePacket")
		}
		if got := opening.Cast.EvidencePacket.Headline; got == secret || got != "Public report one" {
			t.Fatalf("open EvidencePacket headline=%q; want first verified public member title", got)
		}
	})
	t.Run("feed", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		rt.researchDeps = &researchtools.Dependencies{Captures: newSink()}
		doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Harbor fire", "Whether the harbor fire is contained", "", []string{"pub1"}, time.Now().UTC().Add(-time.Minute))
		seedStoryFeedDisposition(t, rt, owner, computer, "pub1", doc)
		rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{newView("ev-private-opener-feed")})
		recs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		var feed *types.CommitmentRecord
		for i := range recs {
			if recs[i].IsCast() && recs[i].Cast != nil && recs[i].Cast.EvidencePacket != nil &&
				len(recs[i].Cast.Captures) == 1 && recs[i].Cast.Captures[0] == "pub2" {
				feed = &recs[i]
			}
		}
		if feed == nil {
			t.Fatalf("no feed Cast with EvidencePacket in story inbox: %+v", recs)
		}
		if got := feed.Cast.EvidencePacket.Headline; got == secret || got != "Public report one" {
			t.Fatalf("feed EvidencePacket headline=%q; want first verified public member title", got)
		}
	})
}

// P1 (rev4): neighbor recovery keeps the base capture's search_lineage_id even
// when the bounded read answer reports search_discovered=true with no lineage.
func TestEventLayerNeighborRecoveryPreservesBaseLineageWhenReadOmitsIt(t *testing.T) {
	ctx := context.Background()
	oldFetched := time.Now().UTC().Add(-2 * time.Hour)
	peer := webCaptureMeta("oldpeer", "Harbour reopens after the storm", "https://www.bbc.co.uk/news/old", "rss:bbc", oldFetched)
	peer.SearchProvenanceKnown = true
	peer.SearchDiscovered = true
	peer.SearchLineageID = "search:neighbor-base"
	metaSink := &metaNeighbourSink{
		neighbourSink: &neighbourSink{near: map[string][]string{"in1": {"oldpeer"}}},
		meta:          map[string]objectgraph.WebCaptureMetadata{"oldpeer": peer},
		reads:         map[string]string{"oldpeer": "The harbour reopened to shipping traffic after the storm."},
	}
	// The bounded read reports search_discovered=true but carries no lineage.
	read := func(_ context.Context, id string, _, _ int) (json.RawMessage, error) {
		return json.Marshal(map[string]any{
			"capture_id": id, "body": metaSink.reads[id], "labels": []string{},
			"title": peer.Title, "url": peer.URL,
			"search_discovered": true, "search_provenance_known": true,
		})
	}
	wrap := &labelledReadSink{metaNeighbourSink: metaSink, read: read}
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Port reopens after storm damage": {target: "Harbour reopens after the storm", p: 0.95},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	rt.researchDeps = &researchtools.Dependencies{Captures: wrap}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer")
	if err != nil || !found {
		t.Fatalf("recovered peer membership=%+v found=%v err=%v", m, found, err)
	}
	if m.SearchLineageID != "search:neighbor-base" {
		t.Fatalf("recovered peer lineage=%q; want base search:neighbor-base preserved", m.SearchLineageID)
	}
	if !m.SearchDiscovered {
		t.Fatalf("recovered peer lost search_discovered: %+v", m)
	}
}

// P1 (rev3): exact castID pairing with multiple Casts in one round, and a
// URL-shaped capture title with no URI invents no publisher/origin.
func TestResearchGapExactCastPairingAndURLTitleNoOrigin(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Dock strike", "Whether the dock strike ends", "", []string{"c1"}, time.Now().UTC().Add(-time.Minute))
	at := time.Now().UTC()
	researchCastAt(t, rt.store, owner, computer, doc, "texture-cell:cast:r1", at)
	researchCastAt(t, rt.store, owner, computer, doc, "texture-cell:cast:r2", at.Add(time.Second))
	recs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.ResearchInbox(doc), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]types.CommitmentRecord{}
	for _, rec := range recs {
		if rec.IsCast() {
			byID[rec.RecordID] = rec
		}
	}
	r1, r2 := byID["texture-cell:cast:r1"], byID["texture-cell:cast:r2"]
	if r1.RecordID == "" || r2.RecordID == "" || r1.ConversationID != r2.ConversationID || r1.Round != r2.Round {
		t.Fatalf("test setup round ambiguity missing: r1=%+v r2=%+v", r1, r2)
	}
	if got := rt.researchCastIDForReport(ctx, owner, computer, doc, "texture-cell:cast:r1", r1.ConversationID, r1.Round); got != "texture-cell:cast:r1" {
		t.Fatalf("exact cast r1 paired as %q", got)
	}
	if got := rt.researchCastIDForReport(ctx, owner, computer, doc, "texture-cell:cast:r2", r2.ConversationID, r2.Round); got != "texture-cell:cast:r2" {
		t.Fatalf("exact cast r2 paired as %q", got)
	}
	if got := rt.researchCastIDForReport(ctx, owner, computer, doc, "", r1.ConversationID, r1.Round); got != "" {
		t.Fatalf("missing castID paired as %q; want fail closed", got)
	}
	if got := rt.researchCastIDForReport(ctx, owner, computer, doc, "texture-cell:cast:missing", r1.ConversationID, r1.Round); got != "" {
		t.Fatalf("unknown castID paired as %q; want fail closed", got)
	}
	if got := rt.researchCastIDForReport(ctx, owner, computer, doc, "texture-cell:cast:r1", r2.ConversationID, r2.Round+1); got != "" {
		t.Fatalf("mismatched round paired as %q; want fail closed", got)
	}
	if got := rt.researchTriggerCastID(ctx, owner, computer, deskmanifest.ResearchInbox(doc)); got != "texture-cell:cast:r2" {
		t.Fatalf("researchTriggerCastID = %q; want newest unread cast texture-cell:cast:r2", got)
	}

	// URL-shaped capture title with empty URL must never invent a publisher.
	sink := newRouterCaptureSink()
	sink.items["cap-url-title"] = sourcegraph.CaptureItem{Item: sources.Item{Title: "https://reuters.com/fake"}}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	packet := `{"summary":"found","claims":[],"sources":[{"source_id":"s1","target":{"kind":"capture","capture_id":"cap-url-title"}}]}`
	rt.recordResearchOutcome(ctx, owner, computer, doc, "run-url-title", "texture-cell:cast:r1", packet, true, "research-report-url-title")
	learning, err := rt.LearningRecords(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	var outcome *LearningRecord
	for i := range learning {
		if learning[i].DecisionID == "research-outcome:"+doc+":research-report-url-title" {
			outcome = &learning[i]
		}
	}
	if outcome == nil || outcome.Outcome == nil || outcome.Outcome.NewOrigins != 0 {
		t.Fatalf("URL-shaped title outcome=%+v; want NewOrigins 0", outcome)
	}
}
