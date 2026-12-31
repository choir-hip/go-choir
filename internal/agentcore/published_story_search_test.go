package agentcore

// K27 P0 Lane B — tri-modal published-story retrieval (BM25 + object graph +
// pgvector) and full published-story reading.
//
// Failure list, written before the code:
//
//	R1 a hit from two channels appears twice, or its signals are wrong
//	   (published/search is the keyword/BM25 channel; captures/near is the
//	   pgvector story channel; publications/related and captures/edges are the
//	   object-graph channel);
//	R2 a corpusd timeout or error fails the caller instead of degrading to the
//	   channels that answered (fail open, marked partial);
//	R3 an empty query or empty seed set still calls corpusd;
//	R4 ReadStory serves a non-public or malformed ref, or fails to mark
//	   truncation and cited URLs;
//	R5 the new REPL verbs are served to a desk that does not hold corpus.read,
//	   or reading a published story fails to taint the run world_untrusted.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// fakePublishedStoryBackend is the injectable corpusd surface for retrieval
// tests: one table per channel, each channel independently fail-able.
type fakePublishedStoryBackend struct {
	mu sync.Mutex

	keywordHits []publishedStoryPieceHit
	keywordErr  error

	vectorHits []publishedStoryVectorHit
	vectorErr  error

	graphLinks []publishedStoryRelatedLink
	graphErr   error

	readResult *researchtools.PublishedStoryResult
	readErr    error

	keywordQueries  []string
	vectorQueries   []string
	graphCalls      int
	graphRoutes     []string
	graphPubs       []string
	graphCaptureIDs []string
	readRefs        []texturewrite.PublishedStoryRef
	readMaxChars    []int
}

func (f *fakePublishedStoryBackend) SearchPublishedKeywords(_ context.Context, query string, _ int) ([]publishedStoryPieceHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keywordQueries = append(f.keywordQueries, query)
	if f.keywordErr != nil {
		return nil, f.keywordErr
	}
	return append([]publishedStoryPieceHit(nil), f.keywordHits...), nil
}

func (f *fakePublishedStoryBackend) SearchStoryVectors(_ context.Context, _, _, query string, _ int) ([]publishedStoryVectorHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vectorQueries = append(f.vectorQueries, query)
	if f.vectorErr != nil {
		return nil, f.vectorErr
	}
	return append([]publishedStoryVectorHit(nil), f.vectorHits...), nil
}

func (f *fakePublishedStoryBackend) RelatedStoriesGraph(_ context.Context, _, _ string, seedRoutes, seedPublications, captureIDs []string, _ int) ([]publishedStoryRelatedLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.graphCalls++
	f.graphRoutes = append(f.graphRoutes, seedRoutes...)
	f.graphPubs = append(f.graphPubs, seedPublications...)
	f.graphCaptureIDs = append(f.graphCaptureIDs, captureIDs...)
	if f.graphErr != nil {
		return nil, f.graphErr
	}
	return append([]publishedStoryRelatedLink(nil), f.graphLinks...), nil
}

func (f *fakePublishedStoryBackend) ReadPublishedStory(_ context.Context, ref texturewrite.PublishedStoryRef, _ int, maxChars int) (*researchtools.PublishedStoryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readRefs = append(f.readRefs, ref)
	f.readMaxChars = append(f.readMaxChars, maxChars)
	if f.readErr != nil {
		return nil, f.readErr
	}
	if f.readResult == nil {
		return nil, errors.New("no published story")
	}
	copy := *f.readResult
	return &copy, nil
}

func installFakePublishedStoryBackend(t *testing.T, rt *Runtime, b *fakePublishedStoryBackend) {
	t.Helper()
	setPublishedStorySearchBackend(rt, b)
	t.Cleanup(func() { setPublishedStorySearchBackend(rt, nil) })
}

func hitSignalsString(h RelatedStoryHit) string { return strings.Join(h.Signals, ",") }

// R1: a hit from two channels appears once with both signals; ties in a
// channel's own order keep their channel score, so multi-signal hits sort
// first.
func TestRetrieveRelatedStoriesMergesTriModalSignalsAndDedupes(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-trimodal", rt.cfg.ComputerID
	const (
		pubA = "pub-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		pubB = "pub-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		pubC = "pub-cccccccccccccccccccccccccccccccc"
		pubD = "pub-dddddddddddddddddddddddddddddddd"
	)
	backend := &fakePublishedStoryBackend{
		keywordHits: []publishedStoryPieceHit{
			{PublicationID: pubA, RoutePath: "/pub/texture/alpha", Title: "Alpha breach", Snippet: "alpha snippet", Kind: "story"},
			{PublicationID: pubB, RoutePath: "/pub/texture/beta", Title: "Beta breach", Snippet: "beta snippet", Kind: "story"},
		},
		vectorHits: []publishedStoryVectorHit{
			{PublicationID: pubB, VersionID: "v-b", Revision: 1, Title: "Beta breach", Score: 0.91},
			{PublicationID: pubC, VersionID: "v-c", Revision: 1, Title: "Gamma breach", Score: 0.82},
		},
		graphLinks: []publishedStoryRelatedLink{
			{PublicationID: pubC, Route: "/pub/texture/gamma", Title: "Gamma breach", Dek: "gamma dek", Reason: "entity"},
			{PublicationID: pubD, Route: "/pub/texture/delta", Title: "Delta breach", Dek: "delta dek", Reason: "related_story:same_incident"},
		},
	}
	installFakePublishedStoryBackend(t, rt, backend)

	res := rt.retrieveRelatedStories(context.Background(), owner, computer, relatedStoryQuery{
		Query: "gemini christmas breach", Limit: 10,
	})
	if res.Partial {
		t.Fatalf("an answered retrieval was marked partial: %+v", res)
	}
	if len(res.Stories) != 4 {
		t.Fatalf("stories = %d, want 4 deduplicated hits: %+v", len(res.Stories), res.Stories)
	}
	byID := map[string]RelatedStoryHit{}
	for _, h := range res.Stories {
		if _, dup := byID[h.PublicationID]; dup {
			t.Fatalf("duplicate hit for %s: %+v", h.PublicationID, res.Stories)
		}
		byID[h.PublicationID] = h
	}
	if got := hitSignalsString(byID[pubB]); got != "bm25,vector" {
		t.Errorf("pubB signals = %q, want bm25,vector", got)
	}
	if got := hitSignalsString(byID[pubC]); got != "vector,graph" {
		t.Errorf("pubC signals = %q, want vector,graph", got)
	}
	if got := hitSignalsString(byID[pubA]); got != "bm25" {
		t.Errorf("pubA signals = %q, want bm25", got)
	}
	if got := hitSignalsString(byID[pubD]); got != "graph" {
		t.Errorf("pubD signals = %q, want graph", got)
	}
	if byID[pubC].Route != "/pub/texture/gamma" || byID[pubD].Dek != "delta dek" {
		t.Errorf("graph metadata lost: %+v %+v", byID[pubC], byID[pubD])
	}
	// The two-signal hits rank above the single-channel hits.
	if res.Stories[0].PublicationID == pubA || res.Stories[0].PublicationID == pubD {
		t.Errorf("single-channel hit ranked first: %+v", res.Stories)
	}
	// Files are passed to the graph channel so event/capture clustering runs.
	if len(backend.graphRoutes) == 0 || len(backend.graphPubs) == 0 {
		t.Errorf("graph channel was not seeded: routes=%v pubs=%v", backend.graphRoutes, backend.graphPubs)
	}
}

// R2: a timed-out or failing channel is named and skipped; the other channels
// still answer and the result is partial, never an error.
func TestRetrieveRelatedStoriesFailsOpenOnChannelErrors(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-trimodal-failopen", rt.cfg.ComputerID
	const pubG = "pub-gggggggggggggggggggggggggggggggg"
	backend := &fakePublishedStoryBackend{
		keywordErr: context.DeadlineExceeded,
		vectorErr:  errors.New("embedder down"),
		graphLinks: []publishedStoryRelatedLink{
			{PublicationID: pubG, Route: "/pub/texture/graph", Title: "Graph survivor", Reason: "capture"},
		},
	}
	installFakePublishedStoryBackend(t, rt, backend)
	res := rt.retrieveRelatedStories(context.Background(), owner, computer, relatedStoryQuery{
		Query: "harbor", SeedRoutes: []string{"/pub/texture/seed"}, Limit: 5,
	})
	if !res.Partial {
		t.Fatalf("result not marked partial: %+v", res)
	}
	if len(res.Stories) != 1 || res.Stories[0].PublicationID != pubG || hitSignalsString(res.Stories[0]) != "graph" {
		t.Fatalf("graph survivor = %+v", res.Stories)
	}
	notes := strings.Join(res.Notes, " | ")
	if !strings.Contains(notes, "bm25") || !strings.Contains(notes, "vector") {
		t.Fatalf("notes do not name the missing channels: %q", notes)
	}

	// Every channel failing still returns an empty, partial result, not a panic.
	backend.keywordErr = errors.New("404")
	backend.vectorErr = errors.New("timeout")
	backend.graphErr = errors.New("forbidden")
	res = rt.retrieveRelatedStories(context.Background(), owner, computer, relatedStoryQuery{
		Query: "harbor", SeedRoutes: []string{"/pub/texture/seed"}, Limit: 5,
	})
	if !res.Partial || len(res.Stories) != 0 {
		t.Fatalf("all-fail result = %+v", res)
	}
}

// R3: no query and no seed refs makes no corpusd call.
func TestRetrieveRelatedStoriesEmptyQueryMakesNoCalls(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-trimodal-empty", rt.cfg.ComputerID
	backend := &fakePublishedStoryBackend{}
	installFakePublishedStoryBackend(t, rt, backend)
	res := rt.retrieveRelatedStories(context.Background(), owner, computer, relatedStoryQuery{Limit: 5})
	if len(res.Stories) != 0 {
		t.Fatalf("stories = %+v", res.Stories)
	}
	if len(backend.keywordQueries) != 0 || len(backend.vectorQueries) != 0 || backend.graphCalls != 0 {
		t.Fatalf("empty query called corpusd: kw=%v vec=%v graph=%d", backend.keywordQueries, backend.vectorQueries, backend.graphCalls)
	}
}

// R4: ReadStory returns the full blocks/text, cites URLs found in the blocks,
// flags truncation, and resolves pub-id, route and local doc-id refs under the
// caller's maxChars (default 20000, capped at 200000).
func TestReadPublishedStoryFullContentAndRefs(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-read-story", rt.cfg.ComputerID
	const pubID = "pub-0123456789abcdef0123456789abcdef"
	backend := &fakePublishedStoryBackend{
		readResult: &researchtools.PublishedStoryResult{
			SourceKind:           "publication_version",
			PublicationID:        pubID,
			PublicationVersionID: "obj:choir.publication_version:" + owner + ":v2",
			Revision:             2,
			RoutePath:            "/pub/texture/harbor-fire",
			PermalinkPath:        "/pub/texture/harbor-fire/v2",
			Title:                "Harbor fire",
			PublishedAt:          "2026-12-31T10:00:00Z",
			BlockCount:           3,
			Blocks: []researchtools.PublishedStoryBlock{
				{ID: "p1", Kind: "paragraph", Text: "Firefighters contained the blaze. Source https://www.bbc.co.uk/news/1 and [report](https://example.org/a."},
				{ID: "p2", Kind: "paragraph", Text: "The port reopened at dawn. https://www.bbc.co.uk/news/1"},
			},
			NextBlock: 2,
		},
	}
	installFakePublishedStoryBackend(t, rt, backend)

	story, err := rt.readPublishedStoryFull(context.Background(), owner, computer, pubID, 40)
	if err != nil {
		t.Fatal(err)
	}
	if story.PublicationID != pubID || story.Title != "Harbor fire" || story.Route != "/pub/texture/harbor-fire" || story.Revision != 2 {
		t.Fatalf("story metadata = %+v", story)
	}
	if len(story.Blocks) != 2 || story.Chars == 0 || !story.Truncated || story.NextBlock != 2 || story.BlockCount != 3 {
		t.Fatalf("story content/truncation = %+v", story)
	}
	if !strings.Contains(story.Body, "Firefighters contained the blaze.") || !strings.Contains(story.Body, "port reopened at dawn") {
		t.Fatalf("story text missing: %q", story.Body)
	}
	if len(story.Sources) != 2 || story.Sources[0] != "https://www.bbc.co.uk/news/1" || story.Sources[1] != "https://example.org/a" {
		t.Fatalf("cited sources = %v", story.Sources)
	}
	if len(backend.readMaxChars) != 1 || backend.readMaxChars[0] != 40 {
		t.Fatalf("maxChars passed to corpusd = %v, want [40]", backend.readMaxChars)
	}
	if backend.readRefs[0].PublicationID != pubID {
		t.Fatalf("ref = %+v", backend.readRefs[0])
	}

	// Route ref parses to {Route: bare}; default and capped maxChars are enforced.
	if _, err := rt.readPublishedStoryFull(context.Background(), owner, computer, "/pub/texture/harbor-fire/v2", 0); err != nil {
		t.Fatal(err)
	}
	if backend.readRefs[len(backend.readRefs)-1].Route != "/pub/texture/harbor-fire" || backend.readRefs[len(backend.readRefs)-1].Revision != 2 {
		t.Fatalf("route ref = %+v", backend.readRefs[len(backend.readRefs)-1])
	}
	if backend.readMaxChars[len(backend.readMaxChars)-1] != publishedStoryDefaultMaxChars {
		t.Fatalf("default maxChars = %d", backend.readMaxChars[len(backend.readMaxChars)-1])
	}
	if _, err := rt.readPublishedStoryFull(context.Background(), owner, computer, "/pub/texture/harbor-fire", 999999); err != nil {
		t.Fatal(err)
	}
	if backend.readMaxChars[len(backend.readMaxChars)-1] != publishedStoryMaxChars {
		t.Fatalf("capped maxChars = %d, want %d", backend.readMaxChars[len(backend.readMaxChars)-1], publishedStoryMaxChars)
	}

	// Local doc-id ref resolves to the story's deterministic publication id.
	docID := openStoryStamped(t, rt, owner, computer, "doc-ref-story", "Harbor fire", "", nil, time.Now().UTC().Add(-time.Hour))
	backend.readResult.PublicationID = types.StoryPublicationID(owner, docID)
	docStory, err := rt.readPublishedStoryFull(context.Background(), owner, computer, docID, 500)
	if err != nil {
		t.Fatal(err)
	}
	if docStory.DocID != docID || docStory.PublicationID != types.StoryPublicationID(owner, docID) {
		t.Fatalf("doc-id ref story = %+v", docStory)
	}

	// A malformed ref is refused without calling corpusd.
	before := len(backend.readRefs)
	if _, err := rt.readPublishedStoryFull(context.Background(), owner, computer, "not a story ref", 100); err == nil {
		t.Fatal("malformed ref was served")
	}
	if len(backend.readRefs) != before {
		t.Fatalf("malformed ref called corpusd")
	}
}

// R5: the two new REPL egress verbs work for the research desk, return typed
// JSON, and are refused to any desk without corpus.read.
func TestRelatedStoriesAndReadStoryEgressAuthorizationAndPayloads(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-repl-story", rt.cfg.ComputerID
	const pubID = "pub-0123456789abcdef0123456789abcdef"
	backend := &fakePublishedStoryBackend{
		keywordHits: []publishedStoryPieceHit{{PublicationID: pubID, RoutePath: "/pub/texture/harbor", Title: "Harbor fire", Snippet: "lead"}},
		vectorHits:  []publishedStoryVectorHit{{PublicationID: pubID, Title: "Harbor fire", Score: 0.8}},
		graphLinks:  []publishedStoryRelatedLink{{PublicationID: pubID, Route: "/pub/texture/harbor", Title: "Harbor fire", Reason: "entity"}},
		readResult: &researchtools.PublishedStoryResult{
			PublicationID: pubID, RoutePath: "/pub/texture/harbor", Title: "Harbor fire", Revision: 1, BlockCount: 1,
			Blocks: []researchtools.PublishedStoryBlock{{ID: "p1", Kind: "paragraph", Text: "Full story text https://www.bbc.co.uk/news/9"}},
		},
	}
	installFakePublishedStoryBackend(t, rt, backend)
	exec := toolregistry.ExecutionContext{RunID: "run-repl-story", AgentID: "research:" + owner, OwnerID: owner, ComputerID: computer, Profile: agentprofile.Research, Role: agentprofile.Research}

	payload, _ := json.Marshal(yaegikernel.RelatedStoriesPayload{Query: "harbor fire", SeedRefs: []string{"obj:choir.web_capture:owner:cap-1"}, Limit: 5})
	raw, err := rt.deskEgress(context.Background(), agentprofile.Research, exec, yaegikernel.ActionRelatedStories, payload)
	if err != nil {
		t.Fatalf("RelatedStories egress: %v", err)
	}
	var got yaegikernel.RelatedStoriesResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Stories) != 1 || got.Stories[0].PublicationID != pubID || strings.Join(got.Stories[0].Signals, ",") != "bm25,vector,graph" {
		t.Fatalf("RelatedStories result = %+v", got)
	}
	if len(backend.graphCaptureIDs) == 0 || backend.graphCaptureIDs[0] != "obj:choir.web_capture:owner:cap-1" {
		t.Fatalf("seed capture did not reach graph channel: %v", backend.graphCaptureIDs)
	}

	readPayload, _ := json.Marshal(yaegikernel.ReadStoryPayload{Ref: pubID, MaxChars: 1000})
	raw, err = rt.deskEgress(context.Background(), agentprofile.Research, exec, yaegikernel.ActionReadStory, readPayload)
	if err != nil {
		t.Fatalf("ReadStory egress: %v", err)
	}
	var story yaegikernel.PublishedStory
	if err := json.Unmarshal(raw, &story); err != nil {
		t.Fatal(err)
	}
	if story.PublicationID != pubID || story.Title != "Harbor fire" || story.Revision != 1 || len(story.Blocks) != 1 || !strings.Contains(story.Body, "Full story text") || len(story.Sources) != 1 {
		t.Fatalf("ReadStory result = %+v", story)
	}

	// Reading taints the run as world_untrusted (public world data, never owner-private).
	rt.noteEgressRead(context.Background(), exec, yaegikernel.ActionReadStory, readPayload, raw)
	if labels := rt.runLabelSet(exec.RunID); !labels.Has(types.LabelWorldUntrusted) || labels.OwnerPrivate() {
		t.Fatalf("run labels after ReadStory = %v", labels)
	}
	rt.noteEgressRead(context.Background(), exec, yaegikernel.ActionRelatedStories, payload, raw)
	if labels := rt.runLabelSet(exec.RunID); !labels.Has(types.LabelWorldUntrusted) || labels.OwnerPrivate() {
		t.Fatalf("run labels after RelatedStories = %v", labels)
	}

	// A desk without corpus.read (research web child and a non-research desk)
	// is refused before any backend call.
	beforeKW := len(backend.keywordQueries)
	for _, role := range []string{"research_web", "texture", "capture", "engineering", ""} {
		if _, err := rt.deskEgress(context.Background(), role, exec, yaegikernel.ActionRelatedStories, payload); err == nil {
			t.Fatalf("RelatedStories served to desk %q", role)
		}
		if _, err := rt.deskEgress(context.Background(), role, exec, yaegikernel.ActionReadStory, readPayload); err == nil {
			t.Fatalf("ReadStory served to desk %q", role)
		}
	}
	if len(backend.keywordQueries) != beforeKW {
		t.Fatalf("unauthorized desk reached the backend")
	}
	// An empty query/seed call is refused with a useful error.
	empty, _ := json.Marshal(yaegikernel.RelatedStoriesPayload{})
	if _, err := rt.deskEgress(context.Background(), agentprofile.Research, exec, yaegikernel.ActionRelatedStories, empty); err == nil {
		t.Fatal("empty RelatedStories was served")
	}
}
