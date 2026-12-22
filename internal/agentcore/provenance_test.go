package agentcore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Slice 3 shared Law L9 provenance resolver: admission and publication must
// agree on whether a story has >= 2 independent origins. Ways this can fail:
//   - P1 choir.news / aggregator / shortener / proxy counts as an outlet on
//     one gate but not the other;
//   - P2 two outlets carrying one wire dateline count as two origins at
//     publication (admission dedupes them);
//   - P3 a Choir-owned transclusion counts itself as an external outlet.

func TestProvenanceResolverStrictL9Shared(t *testing.T) {
	for _, tc := range []struct {
		name, url, fallback string
		choir               bool
		publisher, origin   string
	}{
		{"bbc", "https://www.bbc.co.uk/news/1", "", false, "bbc.com", "bbc.com"},
		{"dw", "https://www.dw.com/en/2", "", false, "dw.com", "dw.com"},
		{"choir", "https://choir.news/pub/texture/story/v1", "", true, "", ""},
		{"aggregator", "https://news.ycombinator.com/item?id=1", "", false, "", ""},
		{"shortener", "https://bit.ly/abc", "", false, "", ""},
		{"platform", "https://x.com/someone/status/1", "", false, "", ""},
		{"proxy", "https://r.jina.ai/https://choir.news/pub/texture/story", "", true, "", ""},
	} {
		got := resolveCaptureProvenance(tc.url, tc.fallback, "")
		if got.ChoirOwned != tc.choir || got.Publisher != tc.publisher || got.Origin != tc.origin {
			t.Errorf("%s: provenance = %+v, want choir=%v publisher=%q origin=%q", tc.name, got, tc.choir, tc.publisher, tc.origin)
		}
	}
	wire := resolveCaptureProvenance("https://www.thestar.com/1", "", "TOKYO (Reuters) - A strong earthquake struck off the coast.")
	if wire.Publisher != "thestar.com" || wire.WireOrigin != "wire:reuters" || wire.Origin != "wire:reuters" || wire.countedOrigin() != "wire:reuters" {
		t.Fatalf("wire provenance = %+v", wire)
	}
}

// P1/P2: admission (event origins) and publication (citedOutletsInScope) agree
// on Choir-host exclusion and wire-origin dedupe.
func TestProvenanceAdmissionAndPublishAgreeOnL9Origins(t *testing.T) {
	ctx := context.Background()
	// Admission: bbc + choir.news and two outlets carrying one wire are one
	// origin each and never open a story.
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	rt.researchDeps = nil
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("p1", "First report of the quake", "https://www.bbc.co.uk/news/1", ""),
		capItem("p2", "Second report of the quake", "https://choir.news/pub/texture/story", ""),
	}); err != nil {
		t.Fatal(err)
	}
	ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "p1"))
	if !ok || ev.Origins != 1 || ev.Corroborated {
		t.Fatalf("choir transclusion admission = %+v; want one origin", ev)
	}
	docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
	if len(docs) != 0 {
		t.Fatalf("choir transclusion opened %d stories, want 0", len(docs))
	}

	// Publication: same wire dateline on two outlets dedupes to one origin.
	pubRT, _ := testRuntime(t)
	pubRT.SetTextureCaptures(wm6FakeCaptures{byKey: map[string]texturewrite.Capture{
		"cap-star":  {Doc: "cap-star", URL: "https://www.thestar.com/1", Blocks: wm6ProseBlocks("TOKYO (Reuters) - A strong earthquake struck off the coast.")},
		"cap-cna":   {Doc: "cap-cna", URL: "https://www.channelnewsasia.com/2", Blocks: wm6ProseBlocks("TOKYO (Reuters) - A strong earthquake struck off the coast.")},
		"cap-choir": {Doc: "cap-choir", URL: "https://choir.news/pub/texture/story/v1", Blocks: wm6ProseBlocks("A story transcluded from Choir.")},
		"cap-bbc":   {Doc: "cap-bbc", URL: "https://www.bbc.co.uk/news/1", Blocks: wm6ProseBlocks("Original reporting from the BBC.")},
	}})
	revWire := wm6StoryRevision("rev-wire", "doc-wire", "Quake", "cap-star", "cap-cna")
	pubs, origins, _, err := pubRT.citedProvenanceInScope(ctx, owner, computer, "doc-wire", revWire)
	if err != nil || len(pubs) != 2 || len(origins) != 1 || origins[0] != "wire:reuters" {
		t.Fatalf("publication wire dedupe publishers=%v origins=%v err=%v; want 2 publishers, 1 wire origin (same as admission)", pubs, origins, err)
	}
	vWire := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-wire", RevisionID: revWire.RevisionID, Revision: 1}
	if held := pubRT.publishPreconditionHold(ctx, owner, vWire, revWire); held == "" {
		t.Fatalf("publication wire dedupe was publishable; want held (one origin)")
	}
	revChoir := wm6StoryRevision("rev-choir", "doc-choir", "Quake", "cap-bbc", "cap-choir")
	outlets, _, err := pubRT.citedOutletsInScope(ctx, owner, computer, "doc-choir", revChoir)
	if err != nil || len(outlets) != 1 || outlets[0] != "bbc.com" {
		t.Fatalf("publication choir exclusion outlets = %v err=%v; want [bbc.com]", outlets, err)
	}
	// Title wire detection: the same wire service in a capture title dedupes
	// origins just as a lead dateline does.
	pubRT.SetTextureCaptures(wm6FakeCaptures{byKey: map[string]texturewrite.Capture{
		"cap-title-bbc": {Doc: "cap-title-bbc", URL: "https://www.bbc.co.uk/news/1", Title: "Quake (Reuters)", Blocks: wm6ProseBlocks("Original local reporting from the coast.")},
		"cap-title-dw":  {Doc: "cap-title-dw", URL: "https://www.dw.com/en/2", Title: "TOKYO (Reuters) - Quake strikes off coast", Blocks: wm6ProseBlocks("Wire copy carried by the second outlet.")},
	}})
	revTitle := wm6StoryRevision("rev-title-wire", "doc-title-wire", "Quake", "cap-title-bbc", "cap-title-dw")
	_, titleOrigins, _, err := pubRT.citedProvenanceInScope(ctx, owner, computer, "doc-title-wire", revTitle)
	if err != nil || len(titleOrigins) != 1 || titleOrigins[0] != "wire:reuters" {
		t.Fatalf("title wire detection origins=%v err=%v; want [wire:reuters]", titleOrigins, err)
	}
}

// P4: one publisher carrying two wire services is one publisher and must not
// open or publish, while a cited Choir story keeps underlying wire identity.
func TestProvenanceRequiresTwoPublishersAndTwoOriginsAndCarriesUnderlyingWire(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("w1", "First report of the quake", "https://www.bbc.co.uk/news/1", "TOKYO (Reuters) - A strong earthquake struck off the coast."),
		capItem("w2", "Second report of the quake", "https://www.bbc.com/news/2", "TOKYO (AFP) - A strong earthquake struck off the coast."),
	}); err != nil {
		t.Fatal(err)
	}
	ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, "w1"))
	if !ok || ev.Corroborated {
		t.Fatalf("one publisher with two wire services corroborated: %+v; want not corroborated", ev)
	}
	if docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0); len(docs) != 0 {
		t.Fatalf("one publisher with two wire services opened %d stories; want 0", len(docs))
	}
	pubRT, _ := testRuntime(t)
	pubRT.SetTextureCaptures(wm6FakeCaptures{byKey: map[string]texturewrite.Capture{
		"cap-bbc1": {Doc: "cap-bbc1", URL: "https://www.bbc.co.uk/news/1", Blocks: wm6ProseBlocks("TOKYO (Reuters) - A strong earthquake struck off the coast.")},
		"cap-bbc2": {Doc: "cap-bbc2", URL: "https://www.bbc.com/news/2", Blocks: wm6ProseBlocks("TOKYO (AFP) - A strong earthquake struck off the coast.")},
	}})
	rev := wm6StoryRevision("rev-bbc-wire", "doc-bbc-wire", "Quake", "cap-bbc1", "cap-bbc2")
	outlets, _, err := pubRT.citedOutletsInScope(ctx, owner, computer, "doc-bbc-wire", rev)
	if err != nil || len(outlets) != 1 {
		t.Fatalf("publication same-publisher-two-wires outlets = %v err=%v; want 1 publisher", outlets, err)
	}

	snap := &worldmachine.Snapshot{
		Events: map[string]worldmachine.Event{
			"ev:choir-cited": {Envelope: worldmachine.EventEnvelope{ID: "ev:choir-cited", AuthorEntityID: "desk:texture"}},
		},
		Backings: map[string]worldmachine.Backing{
			"src:star": {SourceID: "src:star", EventID: "ev:choir-cited"},
			"src:cna":  {SourceID: "src:cna", EventID: "ev:choir-cited"},
		},
		Sources: map[string]worldmachine.Source{
			"src:star": {ID: "src:star", OriginPublisher: "thestar.com", Metadata: map[string]string{"wire_origin": "wire:reuters"}},
			"src:cna":  {ID: "src:cna", OriginPublisher: "channelnewsasia.com", Metadata: map[string]string{"wire_origin": "wire:reuters"}},
		},
	}
	under := choirUnderlyingOutlets(snap, "ev:choir-cited")
	if len(under) != 2 || under[0].Origin != "wire:reuters" || under[1].Origin != "wire:reuters" {
		t.Fatalf("underlying Choir outlets = %+v; want two publishers carrying wire identity wire:reuters", under)
	}
}

// P4b: Publisher A [Reuters, AFP] + Publisher B [Reuters] counts 2 publishers
// and 2 origins independently of order, in both admission and publication.
func TestProvenanceL9PublisherAndOriginCountingIsOrderIndependent(t *testing.T) {
	ctx := context.Background()
	type captureSpec struct {
		id, title, url, lead string
	}
	base := []captureSpec{
		{"a-reuters", "First report of the quake", "https://www.bbc.co.uk/news/1", "TOKYO (Reuters) - A strong earthquake struck off the coast."},
		{"a-afp", "Second report of the quake", "https://www.bbc.com/news/2", "TOKYO (AFP) - A strong earthquake struck off the coast."},
		{"b-reuters", "Third report of the quake", "https://www.dw.com/en/3", "TOKYO (Reuters) - A strong earthquake struck off the coast."},
	}
	orders := [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {2, 1, 0}}
	for _, order := range orders {
		t.Run(fmt.Sprintf("order-%v", order), func(t *testing.T) {
			answers := map[string]eventAnswer{}
			for _, i := range order[1:] {
				answers[base[i].title] = eventAnswer{target: base[order[0]].title}
			}
			judge := &eventJudge{answers: answers}
			rt, owner, computer := eventRuntime(t, judge)
			if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
				capItem(base[order[0]].id, base[order[0]].title, base[order[0]].url, base[order[0]].lead),
				capItem(base[order[1]].id, base[order[1]].title, base[order[1]].url, base[order[1]].lead),
				capItem(base[order[2]].id, base[order[2]].title, base[order[2]].url, base[order[2]].lead),
			}); err != nil {
				t.Fatal(err)
			}
			ev, ok := rt.eventSummary(ctx, owner, computer, eventOf(t, rt, owner, computer, base[order[0]].id))
			if !ok || ev.Origins != 2 || len(ev.Outlets) != 2 || !ev.Corroborated {
				t.Fatalf("admission event=%+v; want 2 publishers, 2 origins, corroborated", ev)
			}
			pubRT, _ := testRuntime(t)
			pubRT.SetTextureCaptures(wm6FakeCaptures{byKey: map[string]texturewrite.Capture{
				"cap-a-reuters": {Doc: "cap-a-reuters", URL: base[0].url, Title: base[0].title, Blocks: wm6ProseBlocks(base[0].lead)},
				"cap-a-afp":     {Doc: "cap-a-afp", URL: base[1].url, Title: base[1].title, Blocks: wm6ProseBlocks(base[1].lead)},
				"cap-b-reuters": {Doc: "cap-b-reuters", URL: base[2].url, Title: base[2].title, Blocks: wm6ProseBlocks(base[2].lead)},
			}})
			cited := []string{"cap-" + base[order[0]].id, "cap-" + base[order[1]].id, "cap-" + base[order[2]].id}
			rev := wm6StoryRevision("rev-order", "doc-order", "Quake corroboration", cited...)
			pubs, origins, _, err := pubRT.citedProvenanceInScope(ctx, owner, computer, "doc-order", rev)
			if err != nil || len(pubs) != 2 || len(origins) != 2 {
				t.Fatalf("publication publishers=%v origins=%v err=%v; want 2 publishers and 2 origins", pubs, origins, err)
			}
			v := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-order", RevisionID: rev.RevisionID, Revision: 1}
			if held := pubRT.publishPreconditionHold(ctx, owner, v, rev); held != "" {
				t.Fatalf("publication held with 2 publishers and 2 origins: %s", held)
			}
		})
	}
}
