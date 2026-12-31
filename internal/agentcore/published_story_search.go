package agentcore

// K27 P0 Lane B: tri-modal published-story retrieval (BM25 keywords +
// object-graph clustering + pgvector story similarity) and full-content
// published-story reading.
//
// The owner ruling (2026-12-31): "The research subbeat is supposed to research
// all the relevant and related stories by BM25 keywords, by the object graph
// clustering, and by the vector database. All that is supposed to be what the
// research desk [does]. It should all be in the REPL, as a list in a digest,
// and also they can retrieve the full content for everything."
//
// Primary-source contracts (all already served by corpusd):
//
//	GET  /internal/platform/published/search?q=&limit=  (BM25 archive search
//	     over published pieces; researchtools.PublishedSearcher)
//	POST /internal/platform/captures/near               (pgvector story
//	     similarity; the same corpus_repl route choir.CorpusNear uses)
//	GET  /internal/platform/publications/related?route=&limit=  (graph walk:
//	     related_story, entities, shared captures, vectors)
//	POST /internal/platform/captures/edges              (graph edges: capture
//	     -> citing stories; story -> related_story neighbours; guest-reachable)
//	GET  /internal/platform/published/story?publication_id=|route=|version_id=
//	     (active public published story blocks; researchtools.PublishedStoryReader)
//
// Every channel fails open: a timeout, refusal or missing route is named in
// Notes and Partial, and the channels that answered still rank. Every local
// story-map addition is verified through the story's opening Cast (fail closed
// to this owner/computer, live, publish-auto, admitter-opened, no private
// label beyond publish-auto's own); corpusd serves only public stories.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	storySignalBM25   = "bm25"
	storySignalVector = "vector"
	storySignalGraph  = "graph"

	relatedStoriesDefaultLimit   = 12
	relatedStoriesMaxLimit       = 30
	relatedStoriesPerChannel     = 12
	relatedStoriesGraphSeedMax   = 4
	relatedStoriesGraphRouteMax  = 2
	relatedStoriesEnrichMax      = 3
	relatedStoriesCaptureSeedMax = 8
	relatedStoriesEventSeedMax   = 4

	localStoryIndexHorizon = 168 * time.Hour
	localStoryIndexPage    = 400
	localStoryIndexLimit   = 300

	publishedStoryDefaultMaxChars = 20000
	publishedStoryMaxChars        = 200000
)

// RelatedStoryHit is one published story matched by the tri-modal retriever.
// Signals is the sorted subset of {bm25, vector, graph} that matched it; it is
// the exact evidence a caller reads to know why a story is listed.
type RelatedStoryHit struct {
	PublicationID string   `json:"publication_id,omitempty"`
	DocID         string   `json:"doc_id,omitempty"`
	Route         string   `json:"route,omitempty"`
	Title         string   `json:"title"`
	Dek           string   `json:"dek,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
	Signals       []string `json:"signals"`
	Score         float64  `json:"score"`
}

// RelatedStoriesResult is the deduplicated, ranked answer. Partial is true when
// at least one channel failed or timed out; Notes says which and why.
type RelatedStoriesResult struct {
	Stories []RelatedStoryHit `json:"stories"`
	Partial bool              `json:"partial,omitempty"`
	Notes   []string          `json:"notes,omitempty"`
}

// relatedStoryQuery is one retrieval request. Query feeds the BM25 and vector
// channels; CaptureIDs / EventIDs feed the local event/object graph; SeedRoutes
// and SeedPublications seed corpusd's graph walk. Empty Query makes no keyword
// or vector call.
type relatedStoryQuery struct {
	Query            string
	CaptureIDs       []string
	EventIDs         []string
	SeedRoutes       []string
	SeedPublications []string
	Limit            int
}

// PublishedStoryFull is the full content of one published story read from
// corpusd's public /internal/platform/published/story route. Body is the
// joined blocks (up to maxChars); Truncated and NextBlock say when more blocks
// remain; Sources lists cited URLs found in the blocks.
type PublishedStoryFull struct {
	SourceKind           string                `json:"source_kind,omitempty"`
	PublicationID        string                `json:"publication_id"`
	PublicationVersionID string                `json:"publication_version_id,omitempty"`
	DocID                string                `json:"doc_id,omitempty"`
	Route                string                `json:"route_path,omitempty"`
	Permalink            string                `json:"permalink_path,omitempty"`
	URL                  string                `json:"url,omitempty"`
	Title                string                `json:"title"`
	PublishedAt          string                `json:"published_at,omitempty"`
	Revision             int                   `json:"revision,omitempty"`
	BlockCount           int                   `json:"block_count"`
	Blocks               []PublishedStoryBlock `json:"blocks,omitempty"`
	Body                 string                `json:"text,omitempty"`
	Chars                int                   `json:"chars"`
	Truncated            bool                  `json:"truncated,omitempty"`
	NextBlock            int                   `json:"next_block,omitempty"`
	Sources              []string              `json:"sources,omitempty"`
}

// PublishedStoryBlock is one quotable block of a published story.
type PublishedStoryBlock struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`
	Text string `json:"text"`
}

// ---- injectable corpusd backend ----

// publishedStoryPieceHit is one hit from corpusd's published pieces search.
type publishedStoryPieceHit struct {
	PublicationID string
	RoutePath     string
	Title         string
	Snippet       string
	Kind          string
}

// publishedStoryVectorHit is one story hit from corpusd's pgvector near search.
type publishedStoryVectorHit struct {
	PublicationID string
	VersionID     string
	Revision      int
	Title         string
	Day           string
	Score         float64
}

// publishedStoryRelatedLink is one graph-neighbour story (related_story edge,
// entity/capture/vector graph walk, or a capture's citing stories).
type publishedStoryRelatedLink struct {
	PublicationID string
	Route         string
	Title         string
	Dek           string
	UpdatedAt     string
	Reason        string
}

// publishedStorySearchBackend is the corpusd surface the tri-modal retriever
// and reader use. The production implementation delegates to the configured
// CorpusdCaptureSink and PublishedStoryReader; tests inject a deterministic
// fake.
type publishedStorySearchBackend interface {
	SearchPublishedKeywords(ctx context.Context, query string, limit int) ([]publishedStoryPieceHit, error)
	SearchStoryVectors(ctx context.Context, ownerID, computerID, query string, k int) ([]publishedStoryVectorHit, error)
	RelatedStoriesGraph(ctx context.Context, ownerID, computerID string, seedRoutes, seedPublications, captureIDs []string, limit int) ([]publishedStoryRelatedLink, error)
	ReadPublishedStory(ctx context.Context, ref texturewrite.PublishedStoryRef, fromBlock, maxChars int) (*researchtools.PublishedStoryResult, error)
}

var injectedPublishedStoryBackends sync.Map // *Runtime -> publishedStorySearchBackend

// setPublishedStorySearchBackend injects a backend for one Runtime (tests).
// nil restores the production corpusd adapter.
func setPublishedStorySearchBackend(rt *Runtime, b publishedStorySearchBackend) {
	if rt == nil {
		return
	}
	if b == nil {
		injectedPublishedStoryBackends.Delete(rt)
		return
	}
	injectedPublishedStoryBackends.Store(rt, b)
}

func (rt *Runtime) publishedStoryBackend() publishedStorySearchBackend {
	if rt == nil {
		return nil
	}
	if v, ok := injectedPublishedStoryBackends.Load(rt); ok {
		if b, _ := v.(publishedStorySearchBackend); b != nil {
			return b
		}
	}
	var sink *researchtools.CorpusdCaptureSink
	if rt.researchDeps != nil {
		sink, _ = rt.researchDeps.Captures.(*researchtools.CorpusdCaptureSink)
	}
	reader := rt.publishedStoryReader()
	if sink == nil && reader == nil {
		return nil
	}
	return &corpusdPublishedStoryBackend{sink: sink, reader: reader}
}

// corpusdPublishedStoryBackend adapts the runtime's corpusd capture sink and
// published story reader to the tri-modal backend.
type corpusdPublishedStoryBackend struct {
	sink   *researchtools.CorpusdCaptureSink
	reader researchtools.PublishedStoryReader
}

func (b *corpusdPublishedStoryBackend) SearchPublishedKeywords(ctx context.Context, query string, limit int) ([]publishedStoryPieceHit, error) {
	if b == nil || b.sink == nil {
		return nil, fmt.Errorf("published keyword search: corpusd store is not configured")
	}
	ans, err := b.sink.SearchPublished(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]publishedStoryPieceHit, 0, len(ans.Pieces))
	for _, p := range ans.Pieces {
		if k := strings.ToLower(strings.TrimSpace(p.Kind)); k != "" && k != "story" {
			continue
		}
		out = append(out, publishedStoryPieceHit{PublicationID: p.PublicationID, RoutePath: p.RoutePath, Title: p.Title, Snippet: p.Snippet, Kind: p.Kind})
	}
	return out, nil
}

func (b *corpusdPublishedStoryBackend) SearchStoryVectors(ctx context.Context, ownerID, computerID, query string, k int) ([]publishedStoryVectorHit, error) {
	if b == nil || b.sink == nil {
		return nil, fmt.Errorf("published vector search: corpusd store is not configured")
	}
	raw, err := b.sink.CorpusCall(ctx, "near", map[string]any{
		"owner_id": ownerID, "computer_id": computerID, "text": query, "k": k,
	})
	if err != nil {
		return nil, err
	}
	var ans struct {
		Stories []struct {
			PublicationID string  `json:"publication_id"`
			VersionID     string  `json:"version_id"`
			Revision      int     `json:"revision"`
			Title         string  `json:"title"`
			Day           string  `json:"day"`
			Score         float64 `json:"score"`
		} `json:"stories"`
		Unavailable string `json:"unavailable"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, fmt.Errorf("published vector search: decode: %w", err)
	}
	if strings.TrimSpace(ans.Unavailable) != "" {
		return nil, fmt.Errorf("published vector search unavailable: %s", strings.TrimSpace(ans.Unavailable))
	}
	out := make([]publishedStoryVectorHit, 0, len(ans.Stories))
	for _, s := range ans.Stories {
		out = append(out, publishedStoryVectorHit{PublicationID: s.PublicationID, VersionID: s.VersionID, Revision: s.Revision, Title: s.Title, Day: s.Day, Score: s.Score})
	}
	return out, nil
}

func (b *corpusdPublishedStoryBackend) RelatedStoriesGraph(ctx context.Context, ownerID, computerID string, seedRoutes, seedPublications, captureIDs []string, limit int) ([]publishedStoryRelatedLink, error) {
	if b == nil || b.sink == nil {
		return nil, fmt.Errorf("published graph search: corpusd store is not configured")
	}
	var out []publishedStoryRelatedLink
	var firstErr error
	answered := 0
	// Route seeds: corpusd's object-graph related-stories walk.
	for _, route := range seedRoutes {
		if strings.TrimSpace(route) == "" {
			continue
		}
		links, err := b.relatedByRoute(ctx, route, limit)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		answered++
		out = append(out, links...)
	}
	// Publication seeds: graph edges around the story (related_story, entities).
	for _, pub := range seedPublications {
		if strings.TrimSpace(pub) == "" {
			continue
		}
		links, err := b.edgesRef(ctx, ownerID, computerID, pub)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		answered++
		out = append(out, links...)
	}
	// Capture seeds: the published stories citing this capture.
	for _, capID := range captureIDs {
		if strings.TrimSpace(capID) == "" {
			continue
		}
		links, err := b.edgesRef(ctx, ownerID, computerID, capID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		answered++
		out = append(out, links...)
	}
	if answered == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func (b *corpusdPublishedStoryBackend) relatedByRoute(ctx context.Context, route string, limit int) ([]publishedStoryRelatedLink, error) {
	if limit <= 0 {
		limit = relatedStoriesDefaultLimit
	}
	q := url.Values{"route": {route}, "limit": {strconv.Itoa(limit)}}
	target := strings.TrimRight(b.sink.BaseURL, "/") + "/internal/platform/publications/related?" + q.Encode()
	raw, err := b.getJSON(ctx, target, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("related stories: %w", err)
	}
	var ans struct {
		Links []struct {
			PublicationID string `json:"publication_id"`
			Title         string `json:"title"`
			Dek           string `json:"dek"`
			UpdatedAt     string `json:"updated_at"`
			Reason        string `json:"reason"`
			Route         struct {
				Bare string `json:"bare"`
			} `json:"route"`
		} `json:"links"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, fmt.Errorf("related stories: decode: %w", err)
	}
	out := make([]publishedStoryRelatedLink, 0, len(ans.Links))
	for _, l := range ans.Links {
		out = append(out, publishedStoryRelatedLink{
			PublicationID: l.PublicationID, Route: l.Route.Bare, Title: l.Title, Dek: l.Dek,
			UpdatedAt: l.UpdatedAt, Reason: l.Reason,
		})
	}
	return out, nil
}

func (b *corpusdPublishedStoryBackend) edgesRef(ctx context.Context, ownerID, computerID, ref string) ([]publishedStoryRelatedLink, error) {
	raw, err := b.sink.CorpusCall(ctx, "edges", map[string]any{"owner_id": ownerID, "computer_id": computerID, "ref": ref})
	if err != nil {
		return nil, err
	}
	var ans struct {
		Missing string `json:"missing"`
		Story   *struct {
			PublicationID string `json:"publication_id"`
			Title         string `json:"title"`
		} `json:"story"`
		Related []struct {
			PublicationID string `json:"publication_id"`
			Title         string `json:"title"`
			Relation      string `json:"relation"`
		} `json:"related"`
		Stories []struct {
			PublicationID string `json:"publication_id"`
			VersionID     string `json:"version_id"`
			Revision      int    `json:"revision"`
			Title         string `json:"title"`
			Latest        bool   `json:"latest"`
		} `json:"stories"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, fmt.Errorf("story edges: decode: %w", err)
	}
	if strings.TrimSpace(ans.Missing) != "" {
		return nil, nil
	}
	var out []publishedStoryRelatedLink
	for _, l := range ans.Related {
		out = append(out, publishedStoryRelatedLink{
			PublicationID: l.PublicationID, Title: l.Title, Reason: "related_story:" + l.Relation,
		})
	}
	for _, s := range ans.Stories {
		out = append(out, publishedStoryRelatedLink{
			PublicationID: s.PublicationID, Title: s.Title, Reason: "capture",
		})
	}
	return out, nil
}

func (b *corpusdPublishedStoryBackend) getJSON(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	client := b.sink.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("corpusd returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func (b *corpusdPublishedStoryBackend) ReadPublishedStory(ctx context.Context, ref texturewrite.PublishedStoryRef, fromBlock, maxChars int) (*researchtools.PublishedStoryResult, error) {
	if b == nil {
		return nil, fmt.Errorf("published story reader unavailable")
	}
	reader := b.reader
	if reader == nil && b.sink != nil {
		if r, ok := interface{}(b.sink).(researchtools.PublishedStoryReader); ok {
			reader = r
		}
	}
	if reader == nil {
		return nil, fmt.Errorf("published story reader unavailable")
	}
	res, _, err := reader.ReadPublishedStory(ctx, ref, fromBlock, maxChars)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("published story reader returned no story")
	}
	return res, nil
}

// ---- local story index (scoped, bounded, offerable-verified on use) ----

type localStoryEntry struct {
	story store.StoryDocument
	pubID string
}

// localPublishedStories scans the computer's live stories in the widened
// 168h tri-modal horizon, newest first. It is a bounded read (page 400, at
// most 300 stories) used to map a corpusd publication id to the local doc id
// and to cluster event-linked stories.
func (rt *Runtime) localPublishedStories(ctx context.Context, ownerID, computerID string) []localStoryEntry {
	if rt == nil || rt.store == nil {
		return nil
	}
	var out []localStoryEntry
	_ = rt.store.VisitRecentStoryDocuments(withKernelReader(ctx), ownerID, computerID,
		time.Now().UTC().Add(-localStoryIndexHorizon), localStoryIndexPage, localStoryIndexLimit,
		func(story store.StoryDocument) bool {
			if strings.TrimSpace(story.Document.DocID) == "" {
				return true
			}
			out = append(out, localStoryEntry{story: story, pubID: types.StoryPublicationID(ownerID, story.Document.DocID)})
			return ctx.Err() == nil && len(out) < localStoryIndexLimit
		})
	return out
}

// ---- tri-modal retrieval ----

// retrieveRelatedStories merges and deduplicates published-story candidates
// from BM25 keywords, pgvector story similarity, and object-graph clustering
// (corpusd relations/edges plus local event-membership clustering), tagging
// each hit with the exact channels that matched it. It is bounded and
// fail-open: a channel error is recorded in Notes/Partial and never returned as
// an error.
func (rt *Runtime) retrieveRelatedStories(ctx context.Context, ownerID, computerID string, q relatedStoryQuery) RelatedStoriesResult {
	res := RelatedStoriesResult{Stories: []RelatedStoryHit{}}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if rt == nil || ownerID == "" || computerID == "" {
		res.Partial = true
		res.Notes = append(res.Notes, "missing owner or computer")
		return res
	}
	limit := q.Limit
	if limit <= 0 {
		limit = relatedStoriesDefaultLimit
	}
	if limit > relatedStoriesMaxLimit {
		limit = relatedStoriesMaxLimit
	}
	query := strings.TrimSpace(q.Query)
	if len([]rune(query)) > 4096 {
		query = clipRunes(query, 4096)
	}
	captures := uniqueTrimmed(q.CaptureIDs, relatedStoriesCaptureSeedMax)
	events := uniqueTrimmed(q.EventIDs, relatedStoriesEventSeedMax)
	seedRoutes := uniqueTrimmed(q.SeedRoutes, relatedStoriesGraphRouteMax)
	seedPubs := uniqueTrimmed(q.SeedPublications, relatedStoriesGraphSeedMax)
	backend := rt.publishedStoryBackend()
	note := func(channel string, err error) {
		if err == nil {
			return
		}
		res.Partial = true
		res.Notes = append(res.Notes, channel+": "+err.Error())
	}

	// One local index serves both event-graph clustering and pub-id -> doc-id
	// mapping.
	local := rt.localPublishedStories(ctx, ownerID, computerID)
	localByPub := make(map[string]localStoryEntry, len(local))
	localByDoc := make(map[string]localStoryEntry, len(local))
	for _, e := range local {
		localByPub[e.pubID] = e
		localByDoc[e.story.Document.DocID] = e
	}

	type acc struct {
		hit         RelatedStoryHit
		publication *researchtools.PublishedStoryResult
		signals     map[string]bool
		signalScore map[string]float64
		order       int
	}
	entries := map[string]*acc{}
	var order []string
	add := func(signal, pubID, docID, route, title, dek, updated string, score float64) {
		pubID, docID = strings.TrimSpace(pubID), strings.TrimSpace(docID)
		route = normalizeStoryRoute(route)
		title, dek, updated = strings.TrimSpace(title), strings.TrimSpace(dek), strings.TrimSpace(updated)
		if docID == "" && pubID != "" {
			if e, ok := localByPub[pubID]; ok {
				docID = e.story.Document.DocID
			}
		}
		if pubID == "" && docID != "" && localByDoc[docID].pubID != "" {
			pubID = localByDoc[docID].pubID
		}
		if e, ok := localByDoc[docID]; ok && docID != "" {
			if title == "" {
				title = strings.TrimSpace(e.story.Document.Title)
			}
			if updated == "" && !e.story.Document.UpdatedAt.IsZero() {
				updated = e.story.Document.UpdatedAt.UTC().Format(time.RFC3339)
			}
			if route == "" {
				route = normalizeStoryRoute(rt.cachedStoryRoute(ownerID, docID))
			}
		}
		key := pubID
		if key == "" {
			key = route
		}
		if key == "" {
			key = strings.ToLower(title)
		}
		if key == "" {
			return
		}
		a := entries[key]
		if a == nil {
			a = &acc{hit: RelatedStoryHit{PublicationID: pubID, DocID: docID}, signals: map[string]bool{}, signalScore: map[string]float64{}, order: len(order)}
			entries[key] = a
			order = append(order, key)
		}
		if score < 0 || score != score { // negative or NaN never lowers a hit
			score = 0
		}
		a.signals[signal] = true
		if prev, ok := a.signalScore[signal]; !ok || score > prev {
			a.signalScore[signal] = score
		}
		if a.hit.PublicationID == "" {
			a.hit.PublicationID = pubID
		}
		if a.hit.DocID == "" {
			a.hit.DocID = docID
		}
		if a.hit.Route == "" {
			a.hit.Route = route
		}
		if a.hit.Title == "" {
			a.hit.Title = title
		}
		if a.hit.Dek == "" {
			a.hit.Dek = dek
		}
		if a.hit.UpdatedAt == "" {
			a.hit.UpdatedAt = updated
		}
	}

	// BM25 keywords: corpusd's published-pieces archive search.
	if query != "" && backend != nil {
		pieces, err := backend.SearchPublishedKeywords(ctx, query, relatedStoriesPerChannel)
		if err != nil {
			note("bm25", err)
		} else {
			for i, p := range pieces {
				score := 1.0 / float64(i+1)
				add(storySignalBM25, p.PublicationID, "", p.RoutePath, p.Title, p.Snippet, "", score)
			}
		}
	}

	// pgvector: pure story-similarity channel via corpusd's captures/near.
	if query != "" && backend != nil {
		vec, err := backend.SearchStoryVectors(ctx, ownerID, computerID, query, relatedStoriesPerChannel)
		if err != nil {
			note("vector", err)
		} else {
			for _, h := range vec {
				add(storySignalVector, h.PublicationID, "", "", h.Title, "", h.Day, h.Score)
			}
		}
	}

	// Local object-graph clustering: event-linked stories on the waiting
	// captures (their matched held story) and on explicit assignment events
	// (stories opened for the same event).
	for _, cid := range captures {
		m, found, err := rt.store.EventMembershipOf(withKernelReader(ctx), ownerID, computerID, cid)
		if err != nil || !found {
			continue
		}
		if docID := strings.TrimSpace(m.MatchedStoryDoc); docID != "" {
			add(storySignalGraph, "", docID, "", "", "", "", 0.75)
		}
	}
	if len(events) > 0 && len(local) > 0 {
		openings := map[string]*types.CommitmentRecord{}
		for _, eventID := range events {
			matched := 0
			for _, e := range local {
				if matched >= relatedStoriesPerChannel {
					break
				}
				docID := e.story.Document.DocID
				opening, cached := openings[docID]
				if !cached {
					openID := strings.TrimSpace(e.story.Trajectory.SubjectRefs[types.StoryRefOpeningRecord])
					if openID == "" {
						openings[docID] = nil
					} else if rec, err := rt.store.GetCommitmentRecord(withKernelReader(ctx), ownerID, computerID, openID); err == nil {
						opening = rec
						openings[docID] = rec
					} else {
						openings[docID] = nil
					}
				}
				if opening == nil || strings.TrimSpace(opening.SubjectRefs["event_id"]) != eventID {
					continue
				}
				if !storyOpeningOfferable(e.story, opening, ownerID) {
					continue // fail closed: private/non-offerable local story
				}
				title, dek := "", ""
				if c, ok := storyCandidateOf(e.story.Document, *opening); ok {
					title, dek = c.Headline, c.Lede
				}
				updated := ""
				if !e.story.Document.UpdatedAt.IsZero() {
					updated = e.story.Document.UpdatedAt.UTC().Format(time.RFC3339)
				}
				add(storySignalGraph, e.pubID, docID, "", title, dek, updated, 1.0/float64(matched+1))
				matched++
			}
		}
	}

	// Corpusd object-graph channel: route walk + story edges + capture edges,
	// seeded from explicit refs and the top keyword/vector matches.
	if backend != nil {
		graphRoutes := append([]string(nil), seedRoutes...)
		for _, key := range order {
			if len(graphRoutes) >= relatedStoriesGraphRouteMax {
				break
			}
			if r := entries[key].hit.Route; r != "" && !storyListContains(graphRoutes, r) {
				graphRoutes = append(graphRoutes, r)
			}
		}
		graphPubs := append([]string(nil), seedPubs...)
		for _, key := range order {
			if len(graphPubs) >= relatedStoriesGraphSeedMax {
				break
			}
			if p := entries[key].hit.PublicationID; p != "" && !storyListContains(graphPubs, p) {
				graphPubs = append(graphPubs, p)
			}
		}
		graphCaptures := captures
		if len(graphCaptures) > relatedStoriesGraphSeedMax {
			graphCaptures = graphCaptures[:relatedStoriesGraphSeedMax]
		}
		if len(graphRoutes) > 0 || len(graphPubs) > 0 || len(graphCaptures) > 0 {
			links, err := backend.RelatedStoriesGraph(ctx, ownerID, computerID, graphRoutes, graphPubs, graphCaptures, relatedStoriesPerChannel)
			if err != nil {
				note("graph", err)
			} else {
				for i, l := range links {
					add(storySignalGraph, l.PublicationID, "", l.Route, l.Title, l.Dek, l.UpdatedAt, 1.0/float64(i+1))
				}
			}
		}
	}
	if backend == nil {
		if query != "" || len(seedRoutes) > 0 || len(seedPubs) > 0 || len(captures) > 0 {
			res.Partial = true
			res.Notes = append(res.Notes, "corpusd published-story backend unavailable")
		}
	}

	// Finalize: signals in canonical order, score = sum of each channel's best.
	ranked := make([]*acc, 0, len(entries))
	for _, key := range order {
		a := entries[key]
		total := 0.0
		for _, sig := range []string{storySignalBM25, storySignalVector, storySignalGraph} {
			if a.signals[sig] {
				a.hit.Signals = append(a.hit.Signals, sig)
				total += a.signalScore[sig]
			}
		}
		a.hit.Score = total
		ranked = append(ranked, a)
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i].hit, ranked[j].hit
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		if a.PublicationID != b.PublicationID {
			return a.PublicationID < b.PublicationID
		}
		return ranked[i].order < ranked[j].order
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	// Enrich the top few hits that have no route yet (vector-only hits), so
	// the digest can list a readable route; bounded and fail-open.
	if backend != nil {
		enriched := 0
		for _, a := range ranked {
			if enriched >= relatedStoriesEnrichMax {
				break
			}
			if a.hit.PublicationID == "" || a.hit.Route != "" {
				continue
			}
			res2, err := backend.ReadPublishedStory(ctx, texturewrite.PublishedStoryRef{PublicationID: a.hit.PublicationID}, 0, 1)
			if err != nil || res2 == nil {
				continue
			}
			if r := normalizeStoryRoute(firstNonEmpty(res2.RoutePath, res2.PermalinkPath)); r != "" {
				a.hit.Route = r
			}
			if a.hit.Title == "" {
				a.hit.Title = strings.TrimSpace(res2.Title)
			}
			a.publication = res2
			enriched++
		}
	}

	res.Stories = make([]RelatedStoryHit, 0, len(ranked))
	for _, a := range ranked {
		// Only ranked hits need lifecycle reads. A public hit stays readable
		// even when its local update target cannot be verified.
		if a.publication != nil {
			a.hit.DocID, _ = rt.livePublishedStoryDoc(ctx, ownerID, computerID, backend, a.publication)
		} else if a.hit.DocID != "" && rt.verifyLiveStoryTarget(ctx, ownerID, computerID, a.hit.DocID) != nil {
			a.hit.DocID = ""
		}
		res.Stories = append(res.Stories, a.hit)
	}
	return res
}

func normalizeStoryRoute(route string) string {
	route = strings.TrimSpace(route)
	if route == "" {
		return ""
	}
	if strings.HasPrefix(route, "pub:") {
		route = strings.TrimPrefix(route, "pub:")
	}
	if strings.HasPrefix(route, "/pub/texture/") {
		if bare := bareStoryRouteFromPermalink(route); bare != "" {
			return bare
		}
	}
	return route
}

func uniqueTrimmed(in []string, max int) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func storyListContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ---- full published-story reader ----

var publishedStoryURLRE = regexp.MustCompile(`https?://[^\s\)\]\}"'<>]+`)

// readPublishedStoryFull reads the full public content of one published story
// by publication_id, route (/pub/texture/...), version id or local doc_id. It
// is public-only: corpusd's /internal/platform/published/story serves only
// active public publications and refuses private/restricted/tombstoned ones.
func (rt *Runtime) readPublishedStoryFull(ctx context.Context, ownerID, computerID, ref string, maxChars int) (PublishedStoryFull, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return PublishedStoryFull{}, fmt.Errorf("choir.ReadStory: ref is required: a publication_id, doc_id or /pub/texture/... route")
	}
	if maxChars <= 0 {
		maxChars = publishedStoryDefaultMaxChars
	}
	if maxChars > publishedStoryMaxChars {
		maxChars = publishedStoryMaxChars
	}
	docID := ""
	parsed, ok := texturewrite.ParsePublishedStoryRef(ref)
	if !ok && rt != nil && rt.store != nil {
		// A local story doc id resolves to its deterministic publication id.
		if doc, found, err := rt.store.LiveStoryDocument(withKernelReader(ctx), ownerID, computerID, ref); err == nil && found && strings.TrimSpace(doc.Document.DocID) != "" {
			docID = doc.Document.DocID
			parsed = texturewrite.PublishedStoryRef{PublicationID: types.StoryPublicationID(ownerID, docID)}
			ok = true
		}
	}
	if !ok {
		return PublishedStoryFull{}, fmt.Errorf("choir.ReadStory: %q is not a published story reference (use a pub-... publication id, a /pub/texture/... route, or a live story doc_id)", clipRunes(ref, 80))
	}
	backend := rt.publishedStoryBackend()
	if backend == nil {
		return PublishedStoryFull{}, fmt.Errorf("choir.ReadStory: corpusd published story reader is not configured")
	}
	res, err := backend.ReadPublishedStory(ctx, parsed, 0, maxChars)
	if err != nil {
		if errors.Is(err, researchtools.ErrCaptureNotFound) || strings.Contains(strings.ToLower(err.Error()), "not readable") || strings.Contains(strings.ToLower(err.Error()), "not found") {
			return PublishedStoryFull{}, fmt.Errorf("choir.ReadStory: no active public published story for that reference")
		}
		return PublishedStoryFull{}, fmt.Errorf("choir.ReadStory: %w", err)
	}
	if res == nil {
		return PublishedStoryFull{}, fmt.Errorf("choir.ReadStory: no active public published story for that reference")
	}
	out := PublishedStoryFull{
		SourceKind: res.SourceKind, PublicationID: res.PublicationID, PublicationVersionID: res.PublicationVersionID,
		Route:     normalizeStoryRoute(firstNonEmpty(res.RoutePath, res.PermalinkPath)),
		Permalink: res.PermalinkPath, URL: res.URL, Title: res.Title, PublishedAt: res.PublishedAt,
		Revision: res.Revision, BlockCount: res.BlockCount, NextBlock: res.NextBlock,
	}
	if out.Route == "" {
		out.Route = normalizeStoryRoute(res.RoutePath)
	}
	parts := make([]string, 0, len(res.Blocks))
	urlSeen := map[string]bool{}
	for _, b := range res.Blocks {
		out.Blocks = append(out.Blocks, PublishedStoryBlock{ID: b.ID, Kind: b.Kind, Text: b.Text})
		if t := strings.TrimSpace(b.Text); t != "" {
			parts = append(parts, t)
		}
		for _, m := range publishedStoryURLRE.FindAllString(b.Text, -1) {
			u := strings.TrimRight(m, ".,;:!?")
			if u != "" && !urlSeen[u] {
				urlSeen[u] = true
				out.Sources = append(out.Sources, u)
			}
		}
	}
	out.Body = strings.Join(parts, "\n\n")
	out.Chars = utf8.RuneCountInString(out.Body)
	out.Truncated = res.NextBlock > 0 || res.BlockCount > len(res.Blocks)
	if out.BlockCount == 0 {
		out.BlockCount = len(out.Blocks)
	}
	if out.PublicationID == "" && parsed.PublicationID != "" {
		out.PublicationID = parsed.PublicationID
	}
	if rt.store != nil && ownerID != "" && computerID != "" {
		out.DocID, _ = rt.livePublishedStoryDoc(ctx, ownerID, computerID, backend, res)
	}
	return out, nil
}

// localStoryForPublication maps a publication id to a local live story doc id
// within the bounded 168h index (best effort; empty when not local).
func (rt *Runtime) localStoryForPublication(ctx context.Context, ownerID, computerID, publicationID string) (string, bool) {
	if rt == nil || rt.store == nil || strings.TrimSpace(publicationID) == "" {
		return "", false
	}
	found := ""
	_ = rt.store.VisitRecentStoryDocuments(withKernelReader(ctx), ownerID, computerID,
		time.Now().UTC().Add(-localStoryIndexHorizon), localStoryIndexPage, localStoryIndexLimit,
		func(story store.StoryDocument) bool {
			if types.StoryPublicationID(ownerID, story.Document.DocID) == publicationID {
				found = story.Document.DocID
				return false
			}
			return true
		})
	if found == "" {
		return "", false
	}
	return found, true
}
