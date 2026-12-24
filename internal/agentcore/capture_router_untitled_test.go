package agentcore

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for searches of untitled posts, written before the fix. On the
// Paper 14 events of untitled Mastodon and Bluesky posts were retried on every
// flush, about 28 times each, and never searched:
//
//	U1  a verified public post with text and no title gets no search query;
//	U2  the query carries the post's link (stored with spaces inside it), its
//	    hashtags, or its whole text;
//	U3  a capture that is owner-private or unverified gives a query;
//	U4  a member's lead is used although another member has a title;
//	U5  an event with neither title nor text is retried for ever instead of
//	    being settled for its membership.

func untitledView(ids ...string) eventShadowView {
	view := eventShadowView{EventID: "ev-untitled", OpenedBy: ids[0]}
	for _, id := range ids {
		view.Members = append(view.Members, store.EventMembership{CaptureID: id})
	}
	return view
}

func untitledItem(url, body string) sourcegraph.CaptureItem {
	var item sourcegraph.CaptureItem
	item.URL, item.Body = url, body
	return item
}

func TestCorroborationSearchQueryFromUntitledPosts(t *testing.T) {
	rt, _, _ := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	long := strings.Repeat("ceasefire monitors report ", 20)
	cases := []struct{ name, body, want string }{
		{"text then a link broken by spaces",
			"Christmas Eve traffic warning as millions hit the roads https://www. standard.co.uk/news/uk/inrix-n etwork-rail.html",
			"Christmas Eve traffic warning as millions hit the roads"},
		{"hashtags and emoji",
			"They forgot to add \"Western-made installations\". 🤡 #Ukraine #OSINT",
			"They forgot to add \"Western-made installations\". 🤡"},
		{"link first", "https://example.org/a Harbour reopens after the storm", "Harbour reopens after the storm"},
		{"broken link first", "https://www. bbc.co.uk/news/uk-n etwork-1.html Harbour reopens.", "Harbour reopens."},
		{"only a link and tags", "https://example.org/a #news 🤡", ""},
		{"no spaces between words", strings.Repeat("韓流", 200), strings.Repeat("韓流", corroborationQueryRunes/2)},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := newRouterCaptureSink()
			sink.items["u1"] = untitledItem("https://social.example/1", tc.body)
			rt.researchDeps = &researchtools.Dependencies{Captures: sink}
			if got := rt.corroborationSearchQuery(context.Background(), untitledView("u1"), map[string]routerCaptureMeta{}); got != tc.want {
				t.Fatalf("query = %q; want %q", got, tc.want)
			}
		})
	}
	t.Run("long text is cut between words", func(t *testing.T) {
		sink := newRouterCaptureSink()
		sink.items["u1"] = untitledItem("", long)
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		got := rt.corroborationSearchQuery(context.Background(), untitledView("u1"), map[string]routerCaptureMeta{})
		if n := len([]rune(got)); n == 0 || n > corroborationQueryRunes || !strings.HasPrefix(long, got+" ") {
			t.Fatalf("query = %q (%d runes); want whole words within %d", got, n, corroborationQueryRunes)
		}
	})
	t.Run("a title is used before any lead", func(t *testing.T) {
		sink := newRouterCaptureSink()
		sink.items["u1"] = untitledItem("", "An untitled post about the quake")
		titled := untitledItem("", "")
		titled.Title = "Quake hits the coast"
		sink.items["t2"] = titled
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		if got := rt.corroborationSearchQuery(context.Background(), untitledView("u1", "t2"), map[string]routerCaptureMeta{}); got != "Quake hits the coast" {
			t.Fatalf("query = %q; want the titled member", got)
		}
	})
	t.Run("private and unverified text never leaves", func(t *testing.T) {
		sink := newRouterCaptureSink()
		sink.items["p1"] = untitledItem("", "SECRET private text")
		sink.labels["p1"] = []string{types.LabelOwnerPrivatePrefix + "capture"}
		sink.items["x2"] = untitledItem("", "SECRET unverified text")
		sink.unverified["x2"] = true
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		view := untitledView("p1", "x2")
		if got := rt.corroborationSearchQuery(context.Background(), view, map[string]routerCaptureMeta{}); got != "" {
			t.Fatalf("query = %q; want none", got)
		}
	})
}

// seedSearchesThatPay writes a history in which parked events stay at one
// origin and searches find another, as on the Paper. Without it an untitled
// event's lower prior parks it before a search is considered.
func seedSearchesThatPay(t *testing.T, rt *Runtime, owner, computer string) {
	t.Helper()
	for i := 0; i < 10; i++ {
		for _, rec := range []LearningRecord{
			{DecisionID: fmt.Sprintf("park-%d", i), SubjectRef: fmt.Sprintf("event:parked-%d", i), Action: captureRoutePark,
				Outcome: &LearningOutcome{Verdict: captureRoutePark, Success: true, NaturalOrigins: 1}},
			{DecisionID: fmt.Sprintf("search-%d", i), SubjectRef: fmt.Sprintf("event:searched-%d", i), Action: captureRouteSearch1Source,
				Outcome: &LearningOutcome{Verdict: captureRouteSearch1Source, Success: true, SearchDiscovered: true, SearchDiscoveredOrigins: 1, NewOrigins: 1}},
		} {
			rec.Version, rec.Stroke, rec.OriginRank = types.LearningVersion, types.LearningStrokeOutcome, 1
			if err := rt.appendLearningRecord(context.Background(), owner, computer, rec); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCaptureRouterSearchesAnUntitledPost(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	seedSearchesThatPay(t, rt, owner, computer)
	sink := newRouterCaptureSink()
	body := "Harbour reopens after the storm https://www. bbc.co.uk/news/1"
	sink.items["u1"] = untitledItem("https://www.bbc.co.uk/news/1", body)
	client := &routerSearchClient{results: []search.Result{}}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{capItem("u1", "", "https://www.bbc.co.uk/news/1", body)}); err != nil {
		t.Fatal(err)
	}
	waitPaperPipelineIdle(t, rt)
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.queries) != 1 || client.queries[0] != "Harbour reopens after the storm" {
		t.Fatalf("queries = %q; want one from the post's text", client.queries)
	}
}

func TestCaptureRouterSettlesAnEventWithNothingToSearchFor(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	seedSearchesThatPay(t, rt, owner, computer)
	sink := newRouterCaptureSink()
	sink.items["u1"] = untitledItem("https://www.bbc.co.uk/news/1", "https://www. bbc.co.uk/news/1 #news")
	client := &routerSearchClient{results: []search.Result{}}
	rt.researchDeps = &researchtools.Dependencies{Search: client, Captures: sink}
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{capItem("u1", "", "https://www.bbc.co.uk/news/1", "#news")}); err != nil {
		t.Fatal(err)
	}
	waitPaperPipelineIdle(t, rt)
	if client.callCount() != 0 {
		t.Fatalf("searches = %d; want 0", client.callCount())
	}
	if rt.hasCaptureRouteRetries(owner, computer) {
		t.Fatal("the event is queued again although a retry cannot find a query")
	}
	parked := false
	for _, r := range routerLearningRecords(t, rt, owner, computer) {
		if r.Stroke == types.LearningStrokeOutcome && r.Action == captureRoutePark && r.Outcome != nil && strings.Contains(r.Outcome.Summary, routerParkNoSearchText) {
			parked = true
		}
	}
	if !parked {
		t.Fatal("no parked outcome settles this membership")
	}
}
