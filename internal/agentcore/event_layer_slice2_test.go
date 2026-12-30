package agentcore

// Slice 2 failure-first tests (event layer recall, Law L9 outlet counting,
// arrival provenance, shadow router logging). Ways each could fail:
//   - F1 choir.news, Choir hosts, aggregators, shorteners and proxies count
//     as independent origins, both when a new membership is written and when
//     already-stored memberships are recounted from the store;
//   - F2 two outlets carrying one wire origin count as two origins;
//   - F3 an unmapped nearest-capture neighbour is not offered in the same
//     single Jev call, or joining it at p >= 0.92 does not mint one shared
//     event with both memberships, or a p < 0.92 match still joins;
//   - F4 a transient dial failure drops its capture or retries forever
//     outside the live process;
//   - F5 arrival_record_id / research / source_doc_id do not persist on
//     memberships, or the shadow router logs the wrong decision.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcefetch"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type metaNeighbourSink struct {
	*neighbourSink
	meta map[string]objectgraph.WebCaptureMetadata
	// reads holds each peer's bounded ReadCapture lead body; a missing id
	// answers an error so the unread-peer fail-closed path can be tested.
	reads map[string]string
	// searches counts SearchCaptures requests.
	searches int
}

func (s *metaNeighbourSink) SearchCaptures(_ context.Context, q researchtools.CaptureSearchQuery) (researchtools.CaptureSearchAnswer, error) {
	s.mu.Lock()
	s.searches++
	s.mu.Unlock()
	var ans researchtools.CaptureSearchAnswer
	for _, id := range q.IDs {
		meta, ok := s.meta[id]
		if !ok {
			continue
		}
		raw, err := json.Marshal(meta)
		if err != nil {
			return researchtools.CaptureSearchAnswer{}, err
		}
		ans.Objects = append(ans.Objects, objectgraph.Object{
			CanonicalID: id, ObjectKind: objectgraph.WebCaptureObjectKind, Metadata: raw,
		})
	}
	return ans, nil
}

func (s *metaNeighbourSink) ReadCapture(_ context.Context, id string, _, _ int) (json.RawMessage, error) {
	body, ok := s.reads[id]
	if !ok || strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("capture %s has no readable lead", id)
	}
	raw, err := json.Marshal(map[string]any{"capture_id": id, "body": body, "labels": []string{}})
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func webCaptureMeta(id, title, url, sourceID string, fetched time.Time) objectgraph.WebCaptureMetadata {
	return objectgraph.WebCaptureMetadata{
		SchemaVersion:       objectgraph.WebCaptureSchemaVersion,
		URL:                 url,
		CanonicalURL:        url,
		Title:               title,
		FetchedAt:           fetched.UTC().Format(time.RFC3339Nano),
		ContentBlobID:       "sha256:" + strings.Repeat("a", 64),
		ExtractedTextBlobID: "sha256:" + strings.Repeat("b", 64),
		SourceID:            sourceID,
	}
}

// F1: strict Law L9 publisher counting rejects choir.news, Choir-owned hosts,
// aggregators, shorteners and proxies/platforms, for new memberships and for
// already-stored memberships recounted from the store.
func TestEventLayerStrictPublisherKeyRejectsChoirAggregatorShortenerHosts(t *testing.T) {
	t.Run("new memberships", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Second report of the fab fire": {target: "First report of the fab fire"},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		ctx := context.Background()
		r, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("f1", "First report of the fab fire", "https://www.bbc.co.uk/news/1", ""),
			capItem("f2", "Second report of the fab fire", "https://choir.news/pub/story/1", ""),
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.Minted != 1 || r.Joined != 1 || len(r.Corroborated) != 0 {
			t.Fatalf("report = %+v; choir.news must not corroborate bbc", r)
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "f1"))
		if !ok || ev.Origins != 1 || len(ev.Outlets) != 1 || ev.Outlets[0] != "bbc.com" || ev.Corroborated {
			t.Fatalf("event = %+v; want one strict origin bbc.com", ev)
		}
		if m, _, _ := rt.store.EventMembershipOf(ctx, owner, computer, "f2"); m.Outlet != "" {
			t.Fatalf("choir.news membership outlet = %q, want empty", m.Outlet)
		}

		// Aggregator and shortener hosts never count either.
		for _, tc := range []struct{ name, second string }{
			{"aggregator", "https://news.ycombinator.com/item?id=9"},
			{"shortener", "https://bit.ly/abc"},
			{"platform", "https://x.com/someone/status/1"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				j := &eventJudge{answers: map[string]eventAnswer{
					"Second angle on the bridge closure": {target: "Bridge closure disrupts commute"},
				}}
				rt2, owner2, computer2 := eventRuntime(t, j)
				rep, err := rt2.resolveEvents(ctx, owner2, computer2, []eventInput{
					capItem("h1", "Bridge closure disrupts commute", "https://www.dw.com/a", ""),
					capItem("h2", "Second angle on the bridge closure", tc.second, ""),
				})
				if err != nil || len(rep.Corroborated) != 0 {
					t.Fatalf("%s report = %+v err=%v; must not corroborate", tc.name, rep, err)
				}
				ev2, _ := rt2.eventSummary(ctx, owner2, computer2, eventOf(t, rt2, owner2, computer2, "h1"))
				if ev2.Origins != 1 {
					t.Fatalf("%s origins = %d, want 1", tc.name, ev2.Origins)
				}
			})
		}
	})

	t.Run("stored memberships recount", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{}}
		rt, owner, computer := eventRuntime(t, judge)
		ctx := context.Background()
		evID := "ev-stored-strict"
		if _, _, err := rt.store.PutWorldEvent(ctx, store.WorldEvent{
			OwnerID: owner, ComputerID: computer, EventID: evID, Headline: "Stored event",
			OpenedBy: "m1", OpenedOutlet: "choir.news", FirstSeen: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		members := []store.EventMembership{
			{CaptureID: "m1", EventID: evID, Outlet: "choir.news", URL: "https://choir.news/pub/1", Title: "a", CapturedAt: time.Now().UTC()},
			{CaptureID: "m2", EventID: evID, Outlet: "ycombinator.com", URL: "https://news.ycombinator.com/item?id=1", Title: "b", CapturedAt: time.Now().UTC()},
			{CaptureID: "m3", EventID: evID, Outlet: "bit.ly", URL: "https://bit.ly/x", Title: "c", CapturedAt: time.Now().UTC()},
			{CaptureID: "m4", EventID: evID, Outlet: "t.me/channel", URL: "https://t.me/channel/1", Title: "d", CapturedAt: time.Now().UTC()},
		}
		for _, m := range members {
			m.OwnerID, m.ComputerID = owner, computer
			if _, _, err := rt.store.PutEventMembership(ctx, m); err != nil {
				t.Fatal(err)
			}
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, evID)
		if !ok || ev.Origins != 0 || len(ev.Outlets) != 0 || ev.Corroborated {
			t.Fatalf("stored invalid hosts counted: %+v", ev)
		}
		// One real publisher still gives only one origin, not corroboration.
		m5 := store.EventMembership{OwnerID: owner, ComputerID: computer, CaptureID: "m5", EventID: evID,
			Outlet: "t.me/channel", URL: "https://www.reuters.com/world/1", Title: "e", CapturedAt: time.Now().UTC()}
		if _, _, err := rt.store.PutEventMembership(ctx, m5); err != nil {
			t.Fatal(err)
		}
		rt.resetEventIndexForTest()
		ev, ok = rt.eventSummary(ctx, owner, computer, evID)
		if !ok || ev.Origins != 1 || len(ev.Outlets) != 1 || ev.Outlets[0] != "reuters.com" || ev.Corroborated {
			t.Fatalf("stored recount = %+v; want one strict origin reuters.com", ev)
		}
	})
}

// F2: two outlets carrying one wire origin still count once.
func TestEventLayerStrictOutletsStillDedupeOneWireOrigin(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Quake strikes off coast, tsunami warning issued": {target: "Strong quake hits off coast"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	r, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("w1", "Strong quake hits off coast", "https://www.thestar.com/1", "TOKYO (Reuters) - A strong earthquake struck off the coast."),
		capItem("w2", "Quake strikes off coast, tsunami warning issued", "https://www.channelnewsasia.com/2", "TOKYO (Reuters) - A strong earthquake struck off the coast."),
	})
	if err != nil || len(r.Corroborated) != 0 {
		t.Fatalf("report = %+v err=%v; one wire origin must not corroborate", r, err)
	}
	ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "w1"))
	if !ok || ev.Origins != 1 || len(ev.Outlets) != 2 || ev.Corroborated {
		t.Fatalf("event = %+v; want two outlets, one wire origin", ev)
	}
}

// F3: an unmapped nearest-capture neighbour is offered in the same single Jev
// call, and joining it at p >= 0.92 mints one shared event with both
// memberships; p < 0.92 does not join.
func TestEventLayerUnmappedNeighbourOfferedAndJoinedAtJoinBar(t *testing.T) {
	ctx := context.Background()
	oldFetched := time.Now().UTC().Add(-2 * time.Hour)
	peer := webCaptureMeta("oldpeer", "Harbour reopens after the storm", "https://www.bbc.co.uk/news/old", "rss:bbc", oldFetched)
	newSink := func() *metaNeighbourSink {
		return &metaNeighbourSink{
			neighbourSink: &neighbourSink{near: map[string][]string{"in1": {"oldpeer"}}},
			meta:          map[string]objectgraph.WebCaptureMetadata{"oldpeer": peer},
			reads:         map[string]string{"oldpeer": "The harbour reopened to shipping traffic after the storm."},
		}
	}
	t.Run("join at 0.92", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Port reopens after storm damage": {target: "Harbour reopens after the storm", p: 0.95},
		}}
		sink := newSink()
		rt, owner, computer := eventRuntime(t, judge)
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		r, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", ""),
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.Calls != 1 || judge.callCount() != 1 {
			t.Fatalf("Jev calls = %d (report %d), want one call with the peer capture offered", judge.callCount(), r.Calls)
		}
		if sink.searches != 1 {
			t.Fatalf("metadata searches = %d, want 1 bounded request", sink.searches)
		}
		// The peer capture is in the single call's state and offered to k1.
		var state struct {
			Captures map[string]struct {
				Title string `json:"title"`
			} `json:"captures"`
		}
		raw, _ := json.Marshal(judge.calls[0])
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		peerAlias := ""
		for alias, c := range state.Captures {
			if c.Title == "Harbour reopens after the storm" {
				peerAlias = alias
			}
		}
		if peerAlias == "" {
			t.Fatalf("state.captures lacks the unmapped neighbour: %v", state.Captures)
		}
		foundChoice := false
		for _, ch := range questionChoices(t, judge, 0, "k1") {
			if ch == peerAlias {
				foundChoice = true
			}
		}
		if !foundChoice {
			t.Fatalf("k1 choices lack peer alias %s: %v", peerAlias, questionChoices(t, judge, 0, "k1"))
		}
		if r.Minted != 1 || r.Joined != 1 || len(r.Corroborated) != 1 {
			t.Fatalf("report = %+v; want one shared minted event corroborated", r)
		}
		inM, inFound, err := rt.store.EventMembershipOf(ctx, owner, computer, "in1")
		if err != nil || !inFound {
			t.Fatalf("in1 membership: %+v found=%v err=%v", inM, inFound, err)
		}
		peerM, peerFound, err := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer")
		if err != nil || !peerFound {
			t.Fatalf("oldpeer membership: %+v found=%v err=%v", peerM, peerFound, err)
		}
		if inM.EventID != peerM.EventID {
			t.Fatalf("memberships in different events: in1=%s oldpeer=%s", inM.EventID, peerM.EventID)
		}
		if inM.Tentative || peerM.Tentative {
			t.Fatalf("joined memberships must be counted: in1=%+v oldpeer=%+v", inM, peerM)
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, inM.EventID)
		if !ok || ev.Members != 2 || ev.Origins != 2 || !ev.Corroborated || len(ev.Outlets) != 2 {
			t.Fatalf("shared event = %+v; want two strict origins and two members", ev)
		}
	})

	t.Run("p below 0.92 does not join", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Port reopens after storm damage": {target: "Harbour reopens after the storm", p: 0.90},
		}}
		sink := newSink()
		rt, owner, computer := eventRuntime(t, judge)
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		r, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", ""),
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.Calls != 1 {
			t.Fatalf("calls = %d, want one", r.Calls)
		}
		if _, found, _ := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer"); found {
			t.Fatal("oldpeer received a membership at p 0.90")
		}
		inM, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "in1")
		if err != nil || !found {
			t.Fatalf("in1 membership missing: %v", err)
		}
		ev, _ := rt.eventSummary(ctx, owner, computer, inM.EventID)
		if ev.Members != 1 || ev.Origins != 1 || ev.Corroborated {
			t.Fatalf("event = %+v; a sub-0.92 peer match must not join", ev)
		}
	})
}

// B1: an unmapped peer's wire origin is read from its bounded ReadCapture lead
// before wireOrigin, so a wire story on two outlets counts as one origin and a
// peer whose lead cannot be read is never offered or joined (fail closed).
func TestEventLayerUnmappedPeerWireLeadIsDedupedAndUnreadPeerFailsClosed(t *testing.T) {
	ctx := context.Background()
	oldFetched := time.Now().UTC().Add(-2 * time.Hour)
	const wireLead = "HAMBURG (Reuters) - A container ship reached the port after the storm."
	peer := webCaptureMeta("oldpeer", "Harbour reopens after the storm", "https://www.bbc.co.uk/news/old", "rss:bbc", oldFetched)
	newSink := func(reads map[string]string) *metaNeighbourSink {
		return &metaNeighbourSink{
			neighbourSink: &neighbourSink{near: map[string][]string{"in1": {"oldpeer"}}},
			meta:          map[string]objectgraph.WebCaptureMetadata{"oldpeer": peer},
			reads:         reads,
		}
	}
	t.Run("peer wire lead deduped", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Port reopens after storm damage": {target: "Harbour reopens after the storm", p: 0.95},
		}}
		sink := newSink(map[string]string{"oldpeer": wireLead})
		rt, owner, computer := eventRuntime(t, judge)
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		r, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", wireLead),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Corroborated) != 0 {
			t.Fatalf("report = %+v; one wire origin must not corroborate", r)
		}
		inM, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "in1")
		if err != nil || !found {
			t.Fatalf("in1 membership: %+v found=%v err=%v", inM, found, err)
		}
		peerM, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer")
		if err != nil || !found {
			t.Fatalf("oldpeer membership: %+v found=%v err=%v", peerM, found, err)
		}
		if inM.EventID != peerM.EventID {
			t.Fatalf("memberships in different events: in1=%s oldpeer=%s", inM.EventID, peerM.EventID)
		}
		if inM.Origin != "wire:reuters" || peerM.Origin != "wire:reuters" {
			t.Fatalf("origins = %q / %q, want wire:reuters stored on both", inM.Origin, peerM.Origin)
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, inM.EventID)
		if !ok || ev.Members != 2 || ev.Origins != 1 || ev.Corroborated || len(ev.Outlets) != 2 {
			t.Fatalf("event = %+v; want two outlets, one wire origin, not corroborated", ev)
		}
		var state struct {
			Captures map[string]struct {
				Title   string `json:"title"`
				Summary string `json:"summary"`
			} `json:"captures"`
		}
		raw, _ := json.Marshal(judge.calls[0])
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		sawLead := false
		for _, c := range state.Captures {
			if c.Title == "Harbour reopens after the storm" && strings.Contains(c.Summary, "(Reuters)") {
				sawLead = true
			}
		}
		if !sawLead {
			t.Fatalf("peer lead missing from Jev call: %v", state.Captures)
		}
	})

	t.Run("unread peer fails closed", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Port reopens after storm damage": {target: "Harbour reopens after the storm", p: 0.95},
		}}
		sink := newSink(nil) // ReadCapture fails for oldpeer
		rt, owner, computer := eventRuntime(t, judge)
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		r, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", wireLead),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Corroborated) != 0 || r.Joined != 0 || r.Minted != 1 {
			t.Fatalf("report = %+v; unread peer must not join or corroborate", r)
		}
		if _, found, _ := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer"); found {
			t.Fatal("unread peer received a membership")
		}
		inM, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "in1")
		if err != nil || !found {
			t.Fatalf("in1 membership missing: %v", err)
		}
		if inM.Origin != "wire:reuters" {
			t.Fatalf("in1 origin = %q, want wire:reuters", inM.Origin)
		}
		ev, ok := rt.eventSummary(ctx, owner, computer, inM.EventID)
		if !ok || ev.Members != 1 || ev.Origins != 1 || ev.Corroborated {
			t.Fatalf("event = %+v; unread peer must not count as an origin", ev)
		}
		var state struct {
			Captures map[string]struct {
				Title string `json:"title"`
			} `json:"captures"`
		}
		raw, _ := json.Marshal(judge.calls[0])
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		for _, c := range state.Captures {
			if c.Title == "Harbour reopens after the storm" {
				t.Fatal("unread peer was offered to Jev")
			}
		}
	})
}

// Rev5 (Seat B): a parked owner-private or unverified-label capture returned
// as a vector neighbour is excluded before candidates or judge state.
func TestEventLayerVectorNeighbourPrivateOrUnverifiedNeverReachesJudge(t *testing.T) {
	ctx := context.Background()
	oldFetched := time.Now().UTC().Add(-2 * time.Hour)
	const (
		secretTitle = "SECRET PRIVATE PEER TITLE 31337"
		secretLead  = "PRIVATE PEER LEAD (Reuters) hidden 31337."
	)
	cases := map[string]struct {
		labels    []string
		setLabels bool
	}{
		"owner private":    {labels: []string{types.OwnerPrivateLabel("capture")}, setLabels: true},
		"labels missing":   {setLabels: false},
		"labels malformed": {labels: []string{"bad atom"}, setLabels: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			peer := webCaptureMeta("oldpeer", secretTitle, "https://www.bbc.co.uk/news/old", "rss:bbc", oldFetched)
			metaSink := &metaNeighbourSink{
				neighbourSink: &neighbourSink{near: map[string][]string{"in1": {"oldpeer"}}},
				meta:          map[string]objectgraph.WebCaptureMetadata{"oldpeer": peer},
				reads:         map[string]string{"oldpeer": secretLead},
			}
			read := func(_ context.Context, id string, _, _ int) (json.RawMessage, error) {
				payload := map[string]any{"capture_id": id, "body": metaSink.reads[id], "title": secretTitle, "url": peer.URL}
				if tc.setLabels {
					payload["labels"] = tc.labels
				}
				return json.Marshal(payload)
			}
			wrap := &labelledReadSink{metaNeighbourSink: metaSink, read: read}
			judge := &eventJudge{answers: map[string]eventAnswer{}}
			rt, owner, computer := eventRuntime(t, judge)
			rt.researchDeps = &researchtools.Dependencies{Captures: wrap}
			if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("in1", "Port reopens after storm damage", "https://www.dw.com/2", "Port reopens lead."),
			}); err != nil {
				t.Fatal(err)
			}
			if _, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "oldpeer"); err != nil || found {
				t.Fatalf("neighbour membership found=%v err=%v; want excluded", found, err)
			}
			text := recoveryJudgeText(t, judge)
			for _, forbidden := range []string{"SECRET", "31337", "PRIVATE PEER LEAD"} {
				if strings.Contains(text, forbidden) {
					t.Fatalf("private/unverified neighbour (%s) reached judge input: %s", forbidden, text)
				}
			}
			if !strings.Contains(text, "Port reopens after storm damage") {
				t.Fatalf("verified waiting capture missing from judge input: %s", text)
			}
		})
	}
}

type transientFailJudge struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (j *transientFailJudge) Judge(context.Context, json.RawMessage, map[string]json.RawMessage) (json.RawMessage, error) {
	j.mu.Lock()
	j.calls++
	j.mu.Unlock()
	return nil, j.err
}

func (j *transientFailJudge) JudgeScoped(context.Context, string, json.RawMessage, map[string]json.RawMessage) (json.RawMessage, error) {
	j.mu.Lock()
	j.calls++
	j.mu.Unlock()
	return nil, j.err
}

func (j *transientFailJudge) callCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.calls
}

// F4: a transient dial failure re-queues the capture inside the live process
// up to eventMaxRetries times and stops (never an infinite loop, never a crash
// resume).
func TestEventLayerTransientDialFailureRetriesBoundedInProcess(t *testing.T) {
	rt, _ := testRuntime(t)
	judge := &transientFailJudge{err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}
	rt.SetCandidateJudge(judge)
	prevBackoff, prevFlush := eventRetryBackoff, eventFlushInterval
	eventRetryBackoff, eventFlushInterval = 5*time.Millisecond, time.Hour
	t.Cleanup(func() { eventRetryBackoff, eventFlushInterval = prevBackoff, prevFlush })
	ctx := context.Background()
	owner, computer := "owner-retry", rt.cfg.ComputerID
	rt.enqueueEventResolution(ctx, owner, computer, "src", []sourcegraph.CapturedItem{
		{CaptureID: "r1", Title: "Transient dial failure story", URL: "https://a.example.com/1"},
	})
	rt.flushEventQueue(owner, computer)

	key := eventKey(owner, computer)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rt.events.mu.Lock()
		q := rt.events.queues[key]
		pending := q != nil && (q.inFlight || len(q.items) > 0 || len(q.retry) > 0 || q.retryTimer != nil)
		rt.events.mu.Unlock()
		if judge.callCount() >= 1+eventMaxRetries && !pending {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	got := judge.callCount()
	if got != 1+eventMaxRetries {
		t.Fatalf("Jev call attempts = %d, want %d (initial + %d bounded retries)", got, 1+eventMaxRetries, eventMaxRetries)
	}
	if _, found, _ := rt.store.EventMembershipOf(ctx, owner, computer, "r1"); found {
		t.Fatal("a permanently dial-failing capture was resolved")
	}
	time.Sleep(40 * time.Millisecond)
	if again := judge.callCount(); again != got {
		t.Fatalf("retries continued past the bound: %d -> %d", got, again)
	}
}

func seedStoryFeedDisposition(t *testing.T, rt *Runtime, owner, computer, captureID, docID string) {
	t.Helper()
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "seed-feed-" + captureID, Records: []types.CommitmentRecord{{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "seed-feed-rec-" + captureID,
		Kind:        types.CommitmentKindDirective,
		Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveFeed, Body: "feed " + captureID},
		Disposition: &types.CommitmentDisposition{Kind: types.DispositionFeed, Captures: []string{captureID}, Reason: "test feed"},
		Inbox:       "texture:" + docID, SenderInbox: "management:" + owner, Addressee: "texture:" + docID,
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: "management:" + owner},
	}}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		t.Fatalf("digest disposition: %v", err)
	}
	req.CommandDigest = digest
	if _, err := rt.store.CommitInboxRecords(context.Background(), req); err != nil {
		t.Fatalf("seed disposition %s -> %s: %v", captureID, docID, err)
	}
}

// F5a: arrival_record_id, research and source_doc_id persist on memberships.
func TestEventLayerMembershipProvenancePersists(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	const arrivalID = "capture-arrival:rss:example:abc"
	rt.enqueueEventCapturesAfterArrival(ctx, owner, computer, "rss:example", []sourcegraph.CapturedItem{
		{CaptureID: "cap-sched", Title: "Scheduled report", URL: "https://www.bbc.co.uk/news/1"},
	}, arrivalID, map[string]bool{"cap-sched": true})
	rctx := toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{
		OwnerID: owner, ComputerID: computer, AgentID: "research:story-7",
	})
	rt.enqueueEventCaptures(rctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{
		{CaptureID: "cap-res", Title: "Research page", URL: "https://www.dw.com/en/2"},
	}, true)
	out := journal(t, func() { rt.flushEventQueueForTest(ctx) })
	m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "cap-sched")
	if err != nil || !found || m.ArrivalRecordID != arrivalID || m.Research || m.SourceDocID != "" {
		t.Fatalf("scheduled membership = %+v found=%v err=%v; want arrival_record_id %q", m, found, err, arrivalID)
	}
	rm, found, err := rt.store.EventMembershipOf(ctx, owner, computer, "cap-res")
	if err != nil || !found || !rm.Research || rm.SourceDocID != "story-7" || rm.ArrivalRecordID != "" {
		t.Fatalf("research membership = %+v found=%v err=%v; want Research=true SourceDocID=story-7", rm, found, err)
	}
	if !strings.Contains(out, "action=would_park") {
		t.Fatalf("single-origin scheduled and research-only events should park in shadow router:\n%s", out)
	}
}

// F5c: a scheduled poll enqueues its captures for the event layer only after
// its arrival record commits, and the membership carries that arrival record id.
func TestEventScheduledPollEnqueuesAfterArrivalWithArrivalRecordID(t *testing.T) {
	ctx := context.Background()
	prev := sourcefetch.SetAllowPrivateNetworkForTests(true)
	t.Cleanup(func() { sourcefetch.SetAllowPrivateNetworkForTests(prev) })
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>Sched</title>`+
			`<item><title>Dam inspection ordered</title><link>https://sched.example/1</link><description>Body</description><guid>s-1</guid></item>`+
			`</channel></rss>`)
	}))
	t.Cleanup(feed.Close)
	rt, s := testRuntime(t)
	rt.SetCandidateJudge(&eventJudge{answers: map[string]eventAnswer{}})
	owner, computer, sourceID := "owner-sched-arr", rt.cfg.ComputerID, "rss:sched"
	sink := &arrivalSink{seen: map[string]string{}}
	reg := &sources.Registry{UserAgent: "test", Sources: []sources.Source{{ID: sourceID, Type: sources.SourceTypeRSS, Name: "Sched", URL: feed.URL}}}
	rt.researchDeps = &researchtools.Dependencies{Sources: reg, Captures: sink}
	var wakes []armedWake
	rt.SetScheduleActor(func(_ context.Context, _, _, toAgentID, kind, content, _, _ string, notBefore time.Time) error {
		wakes = append(wakes, armedWake{mailbox: toAgentID, kind: kind, content: content, notBefore: notBefore})
		return nil
	})
	if _, err := rt.StartSourceSchedule(ctx, owner, computer, sourceID, 10*time.Minute, 5); err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleSourcePollDue(ctx, owner, computer, wakes[0].content); err != nil {
		t.Fatal(err)
	}
	rt.flushEventQueueForTest(ctx)
	captureID := sink.seen["https://sched.example/1"]
	if captureID == "" {
		t.Fatal("capture was not written")
	}
	m, found, err := rt.store.EventMembershipOf(ctx, owner, computer, captureID)
	if err != nil || !found {
		t.Fatalf("membership = %+v found=%v err=%v", m, found, err)
	}
	want := types.CaptureArrivalRecordID(sourceID, []string{captureID})
	if m.ArrivalRecordID != want || m.Research {
		t.Fatalf("membership = %+v; want arrival_record_id %q scheduled", m, want)
	}
	if rec, err := s.GetCommitmentRecord(ctx, owner, computer, want); err != nil || rec == nil {
		t.Fatalf("arrival record %q missing: %v", want, err)
	}
}

// F5b: the shadow router logs would_open, would_feed, would_attach_quiet and
// would_park read-only after each flush.
func TestEventLayerShadowRouterLogsDecisions(t *testing.T) {
	ctx := context.Background()
	t.Run("would_open", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Second report of the quake": {target: "First report of the quake"},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		var r eventResolveReport
		out := journal(t, func() {
			var err error
			r, err = rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("o1", "First report of the quake", "https://www.bbc.co.uk/news/1", ""),
				capItem("o2", "Second report of the quake", "https://www.dw.com/en/2", ""),
			})
			if err != nil {
				t.Fatal(err)
			}
		})
		evID := eventOf(t, rt, owner, computer, "o1")
		want := "event layer shadow route: event=" + evID + " action=would_research story= new_origins=0 total_origins=2"
		if !strings.Contains(out, want) {
			t.Fatalf("shadow log lacks %q:\n%s", want, out)
		}
		if len(r.Corroborated) != 1 {
			t.Fatalf("report = %+v", r)
		}
	})

	t.Run("would_feed and would_attach_quiet", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Second report of the harbor fire": {target: "First report of the harbor fire"},
			"Third report of the harbor fire":  {target: "First report of the harbor fire"},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("d1", "First report of the harbor fire", "https://www.bbc.co.uk/news/1", ""),
		}); err != nil {
			t.Fatal(err)
		}
		seedStoryFeedDisposition(t, rt, owner, computer, "d1", "story-9")
		evID := eventOf(t, rt, owner, computer, "d1")
		out := journal(t, func() {
			if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("d2", "Second report of the harbor fire", "https://www.dw.com/en/2", ""),
			}); err != nil {
				t.Fatal(err)
			}
		})
		wantFeed := "event layer shadow route: event=" + evID + " action=would_research story=story-9 new_origins=1 total_origins=2"
		if !strings.Contains(out, wantFeed) {
			t.Fatalf("shadow log lacks %q:\n%s", wantFeed, out)
		}
		seedStoryFeedDisposition(t, rt, owner, computer, "d2", "story-9")
		// A repeat origin (same strict publisher key) attaches quietly.
		outQuiet := journal(t, func() {
			if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem("d3", "Third report of the harbor fire", "https://www.bbc.com/news/3", ""),
			}); err != nil {
				t.Fatal(err)
			}
		})
		wantQuiet := "event layer shadow route: event=" + evID + " action=would_attach_quiet story=story-9 total_origins=2"
		if !strings.Contains(outQuiet, wantQuiet) {
			t.Fatalf("shadow log lacks %q:\n%s", wantQuiet, outQuiet)
		}

		// A story's own research read with a new origin must not echo back as
		// a feed (attach quiet, not would_feed).
		rctx := toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{
			OwnerID: owner, ComputerID: computer, AgentID: "research:story-9",
		})
		outEcho := journal(t, func() {
			rt.enqueueEventCaptures(rctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{
				{CaptureID: "d4", Title: "Research read of the harbor fire", URL: "https://www.reuters.com/world/4"},
			}, true)
			// Join d4 to the event with the same single Jev answer.
			judge.answers["Research read of the harbor fire"] = eventAnswer{target: "First report of the harbor fire", p: 0.96}
			rt.flushEventQueueForTest(ctx)
		})
		if strings.Contains(outEcho, "action=would_feed") && strings.Contains(outEcho, "event="+evID) {
			t.Fatalf("own-story research echoed as a feed:\n%s", outEcho)
		}
		if !strings.Contains(outEcho, "event layer shadow route: event="+evID+" action=would_attach_quiet story=story-9 total_origins=3") {
			t.Fatalf("own-story research shadow log lacks would_attach_quiet:\n%s", outEcho)
		}
	})

	t.Run("would_park research-only with two origins", func(t *testing.T) {
		judge := &eventJudge{answers: map[string]eventAnswer{
			"Research read two of the pipeline leak": {target: "Research read one of the pipeline leak"},
		}}
		rt, owner, computer := eventRuntime(t, judge)
		rctx := toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{
			OwnerID: owner, ComputerID: computer, AgentID: "research:story-3",
		})
		out := journal(t, func() {
			rt.enqueueEventCaptures(rctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{
				{CaptureID: "q1", Title: "Research read one of the pipeline leak", URL: "https://www.bbc.co.uk/news/1"},
				{CaptureID: "q2", Title: "Research read two of the pipeline leak", URL: "https://www.dw.com/en/2"},
			}, true)
			rt.flushEventQueueForTest(ctx)
		})
		evID := eventOf(t, rt, owner, computer, "q1")
		want := "event layer shadow route: event=" + evID + " action=would_park total_origins=2 members=2"
		if !strings.Contains(out, want) {
			t.Fatalf("research-only event should park: want %q:\n%s", want, out)
		}
	})
}
