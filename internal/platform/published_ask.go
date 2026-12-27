package platform

// A listener's ask, answered from the paper: the one read the Autoradio desk's
// turn makes of the paper's published stories (the defect, 2026-11-22: the
// radio was given 40 front-page titles and said it had no stories on Taiwan
// while the paper held 14 to 18; owner: "bad context engineering; it should do
// keyword and vector search over the corpus and rank by new/important/
// citations"). One request carries both halves: BM25 over the published
// stories (publication_pieces_index.go) and the nearest story passages by
// vector (vector_search.go, the query embedded by the platform's own query
// embedder). The rows carry what the caller ranks on (update time, importance,
// distinct sources) and the rank each half gave, and no more: the ranking
// formula is the caller's (internal/agentcore/api_autoradio_paper.go).
//
// Published stories only, as published/search: the route reads what any reader
// can already open and names no owner. Bounds on a stranger: the query's bytes,
// the result count and a deadline.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	// askQueryMaxBytes bounds the words one call may carry. A spoken ask is
	// a sentence; the caller cuts its words to this.
	askQueryMaxBytes = 300
	// askDefaultLimit and askMaxLimit are how many stories each half is asked
	// for and how many the answer returns.
	askDefaultLimit = 15
	askMaxLimit     = 20
	// askMaxPassages is the most story passages one ask's vector query reads.
	// Measured on staging 2026-11-23 on the production shape (72,565 story
	// passages, an exact read): LIMIT 40, 45, 50, 60 and 80 took 67 to 97 ms;
	// LIMIT 100, 120 and 135 took 2.3 to 4.3 s, because Postgres changes plan
	// between 80 and 100. The first version asked for 135 and ran out its whole
	// budget on both proof turns, so the answer was the keyword half alone. 80 is
	// the last size measured fast: do not raise it without measuring again.
	askMaxPassages = 80
	// askOverfetch is how many candidates each half is asked for per story it
	// may return: an opinion piece, an owner-mode essay or a withdrawn story
	// can match too, and is dropped when its row is read, so a half asks for
	// more than the limit and keeps the first limit stories among them.
	askOverfetch = 3
	// askRecencyHalfLife and askRecencyFloor bound the recency multiplier of
	// the combined score: relevance is RRF over the two halves, multiplied by
	// a 3-day half-life decay floored at 0.05 so a weeks-old story still
	// appears when no fresher match exists but does not crowd out recent news.
	askRecencyHalfLife = 72 * time.Hour
	askRecencyFloor    = 0.05
	askRRFK            = 60.0
	askExtraLimit      = 5
	askExtraOverfetch  = 15
)

// askDeadline bounds the whole read, the vector half and the row reads
// included. It is shorter than the Autoradio desk's own wait for the answer
// (1.5 s, internal/agentcore/api_autoradio_paper.go), so a slow index is
// answered as capped, and a slow vector half as partial, before the desk gives
// up and tells the model the search did not run. A variable so a test can
// shrink it.
var askDeadline = 1000 * time.Millisecond

// askRowBudget is the fresh time the row reads get after the index walk and
// the vector half have used (or run out of) askDeadline, so keyword rows that
// are already indexed are still read when the walk took the whole deadline.
// askDeadline plus askRowBudget fits inside the desk's 1.5 s wait.
var askRowBudget = 500 * time.Millisecond

// askRowConcurrency bounds how many candidate rows one ask reads at once.
// Candidate IDs are deduplicated across the keyword and vector halves before
// any row is read; up to this many reads overlap under askRowBudget so a deep
// candidate list (limit*askOverfetch per half, up to 120 candidates before
// deduplication) finishes well inside the budget instead of running out under
// sequential latency (staging 2026-12-21: 40 row reads failed at ms=638 and 7
// failed at ms=708 with sequential reads).
const askRowConcurrency = 8

// ErrAskQuery is a query that cannot be answered: empty, or over the bound.
var ErrAskQuery = errors.New("the query must be 1 to 300 bytes")

// AskedStory is one published story with the ranks the halves gave it. A rank
// is 1 for the best and 0 when that half did not find the story.
type AskedStory struct {
	FrontStory
	KeywordRank int     `json:"keyword_rank,omitempty"`
	VectorRank  int     `json:"vector_rank,omitempty"`
	VectorScore float64 `json:"vector_score,omitempty"`
}

// AskedTake is one live, non-drill take matched by vector for a listener's ask.
// PublisherKey is never serialized.
type AskedTake struct {
	TakeID          string  `json:"take_id"`
	Publisher       string  `json:"publisher"`
	RespondsToRoute string  `json:"responds_to_route,omitempty"`
	RespondsToTitle string  `json:"responds_to_title,omitempty"`
	Transcript      string  `json:"transcript"`
	PublishedAt     string  `json:"published_at,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	VectorScore     float64 `json:"vector_score,omitempty"`
}

// AskedPodcastClip is one featured-feed podcast clip matched by vector.
type AskedPodcastClip struct {
	ClipID       string  `json:"clip_id"`
	EpisodeID    string  `json:"episode_id"`
	StoryRoute   string  `json:"story_route,omitempty"`
	Show         string  `json:"show"`
	EpisodeTitle string  `json:"episode_title"`
	PublishedAt  string  `json:"published_at,omitempty"`
	AudioURL     string  `json:"audio_url,omitempty"`
	StartSec     float64 `json:"start_sec"`
	EndSec       float64 `json:"end_sec"`
	Quote        string  `json:"quote"`
	Handle       string  `json:"handle"`
	VectorScore  float64 `json:"vector_score,omitempty"`
}

// AskedPodcastPassage is one featured-feed bounded transcript passage matched
// by vector. Snippet is capped to podcastQuoteMaxRunes (never a full transcript).
type AskedPodcastPassage struct {
	EpisodeID    string  `json:"episode_id"`
	Show         string  `json:"show"`
	EpisodeTitle string  `json:"episode_title"`
	PublishedAt  string  `json:"published_at,omitempty"`
	StartSec     float64 `json:"start_sec"`
	EndSec       float64 `json:"end_sec"`
	FirstSeg     int     `json:"first_seg"`
	LastSeg      int     `json:"last_seg"`
	Snippet      string  `json:"snippet"`
	Handle       string  `json:"handle"`
	VectorScore  float64 `json:"vector_score,omitempty"`
}

// PublishedAsk is the answer. Vector is "answered", or the reason the vector
// half did not run (the keyword rows are still answered). Capped says the
// keyword index is still being built. Partial says rows may be missing because
// some could not be read (a count, never a definite nothing).
type PublishedAsk struct {
	Query           string                `json:"query"`
	Stories         []AskedStory          `json:"stories"`
	Takes           []AskedTake           `json:"takes,omitempty"`
	PodcastClips    []AskedPodcastClip    `json:"podcast_clips,omitempty"`
	PodcastPassages []AskedPodcastPassage `json:"podcast_passages,omitempty"`
	Vector          string                `json:"vector"`
	Capped          bool                  `json:"capped,omitempty"`
	Partial         string                `json:"partial,omitempty"`
}

// askVectorHit is one story the vector half found, best first.
type askVectorHit struct {
	PublicationID string
	Score         float64
}

// askVectorPassageLimit is how many passages to read for n stories: up to twice
// the stories (a story has several passages), never past askMaxPassages. The
// query is by passage, so this is not n stories: the yield in distinct stories
// is logged with every ask (askVectors) and a shortfall is marked "short".
func askVectorPassageLimit(n int) int { return min(n*2, askMaxPassages) }

// askVectors runs the story vector half using a precomputed query vector (or
// embeds the query via searchVectorsBounded when qVec is nil).
func (s *Service) askVectorsWithQueryVector(ctx context.Context, query string, qVec []float32, n int) ([]askVectorHit, string) {
	if s.store == nil {
		return nil, "no store"
	}
	passages := askVectorPassageLimit(n)
	started := time.Now()
	req := VectorSearchRequest{StoryLimit: passages}
	if qVec != nil {
		req.Vector = qVec
	} else {
		req.Query = query
	}
	vr, why := s.store.searchVectorsBounded(ctx, req)
	ms := time.Since(started).Milliseconds()
	if why != "" {
		log.Printf("corpusd: published ask vector: ms=%d asked=%d passages=0 stories=0 failed=%q", ms, passages, why)
		return nil, why
	}
	note := ""
	if vr.Partial != "" {
		// the list is what the index gave and may lack nearer rows: say so
		note = "partial: " + vr.Partial
	}
	var out []askVectorHit
	seen := map[string]bool{}
	for _, h := range vr.Stories {
		if seen[h.PublicationID] {
			continue
		}
		seen[h.PublicationID] = true
		out = append(out, askVectorHit{PublicationID: h.PublicationID, Score: h.Score})
		if len(out) == n {
			break
		}
	}
	// One line per ask: the vector query's time and yield, so the planner cliff
	// moving (askMaxPassages) is seen. A shortfall is when the passages gave
	// fewer distinct stories than the limit asked for.
	wanted := (n + askOverfetch - 1) / askOverfetch
	short := ""
	if len(out) < wanted {
		short = " short"
	}
	log.Printf("corpusd: published ask vector: ms=%d asked=%d passages=%d stories=%d wanted=%d%s", ms, passages, len(vr.Stories), len(out), wanted, short)
	return out, note
}

// askVectors runs the vector half: the nearest story passages for the query,
// one hit per publication, best first. why is empty when it answered.
func (s *Service) askVectors(ctx context.Context, query string, n int) ([]askVectorHit, string) {
	if s.askVectorHook != nil {
		return s.askVectorHook(ctx, query, n)
	}
	return s.askVectorsWithQueryVector(ctx, query, nil, n)
}

func podcastEpisodeHandle(episodeID string, startSec, endSec float64) string {
	return fmt.Sprintf("podcast:ep:%s#t=%d-%d", episodeID, int(math.Round(startSec*1000)), int(math.Round(endSec*1000)))
}

func podcastPassageSnippet(tr *PodcastTranscript, firstSeg, lastSeg, maxRunes int) string {
	if tr == nil || len(tr.Segments) == 0 || maxRunes <= 0 {
		return ""
	}
	if firstSeg < 0 {
		firstSeg = 0
	}
	if lastSeg >= len(tr.Segments) {
		lastSeg = len(tr.Segments) - 1
	}
	if firstSeg > lastSeg {
		return ""
	}
	var parts []string
	for i := firstSeg; i <= lastSeg; i++ {
		text := strings.TrimSpace(tr.Segments[i].Text)
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.TrimSpace(cutRunes(strings.Join(parts, " "), maxRunes))
}

func (s *Service) hydrateAskedTakes(ctx context.Context, og *ObjectGraphStore, hits []VectorTakeHit, hiddenTakes, blockedPublishers map[string]bool, limit int) []AskedTake {
	if len(hits) == 0 || limit <= 0 || ctx.Err() != nil {
		return nil
	}
	ids := make([]string, 0, len(hits))
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		if h.TakeID == "" || seen[h.TakeID] || hiddenTakes[h.TakeID] || blockedPublishers[h.PublisherKey] {
			continue
		}
		seen[h.TakeID] = true
		ids = append(ids, h.TakeID)
	}
	if len(ids) == 0 {
		return nil
	}
	objs, err := og.GetObjects(ctx, ids)
	if err != nil {
		return nil
	}
	var out []AskedTake
	seenOut := make(map[string]bool, limit)
	for _, h := range hits {
		if len(out) >= limit {
			break
		}
		if h.TakeID == "" || seenOut[h.TakeID] || hiddenTakes[h.TakeID] || blockedPublishers[h.PublisherKey] {
			continue
		}
		obj, ok := objs[h.TakeID]
		if !ok || obj.Tombstone || obj.ObjectKind != ogKindTake {
			continue
		}
		var r takeRow
		if json.Unmarshal(obj.Body, &r) != nil {
			continue
		}
		if r.State != TakeStateLive || r.Drill || hiddenTakes[r.TakeID] || blockedPublishers[r.PublisherKey] {
			continue
		}
		seenOut[h.TakeID] = true
		item := AskedTake{
			TakeID:          r.TakeID,
			Publisher:       r.Publisher,
			Transcript:      strings.TrimSpace(cutRunes(strings.TrimSpace(r.Transcript), podcastQuoteMaxRunes)),
			PublishedAt:     r.PublishedAt,
			DurationSeconds: r.DurationSeconds,
			VectorScore:     h.Score,
		}
		if r.RespondsTo != nil {
			item.RespondsToRoute = r.RespondsTo.Route
			item.RespondsToTitle = r.RespondsTo.Title
		}
		out = append(out, item)
	}
	return out
}

func (s *Service) hydrateFeaturedPodcastClips(ctx context.Context, og *ObjectGraphStore, featured map[string]bool, hits []VectorPodcastClipHit, limit int) []AskedPodcastClip {
	if len(hits) == 0 || len(featured) == 0 || limit <= 0 || ctx.Err() != nil {
		return nil
	}
	clipIDs := make([]string, 0, len(hits))
	seenClipID := make(map[string]bool, len(hits))
	for _, h := range hits {
		if h.ClipID != "" && !seenClipID[h.ClipID] {
			seenClipID[h.ClipID] = true
			clipIDs = append(clipIDs, h.ClipID)
		}
	}
	if len(clipIDs) == 0 {
		return nil
	}
	clipObjs, err := og.GetObjects(ctx, clipIDs)
	if err != nil {
		return nil
	}
	type clipCandidate struct {
		hit         VectorPodcastClipHit
		row         podcastClipRow
		epCanonical string
		trCanonical string
	}
	cands := make([]clipCandidate, 0, len(hits))
	depIDs := make([]string, 0, len(hits)*2)
	seenDep := make(map[string]bool, len(hits)*2)
	seenOut := make(map[string]bool, len(hits))
	for _, h := range hits {
		if h.ClipID == "" || seenOut[h.ClipID] {
			continue
		}
		clipObj, ok := clipObjs[h.ClipID]
		if !ok || clipObj.Tombstone || clipObj.ObjectKind != ogKindPodcastClip || clipObj.OwnerID != podcastOwner {
			continue
		}
		var row podcastClipRow
		if json.Unmarshal(clipObj.Body, &row) != nil || row.ClipID == "" || row.EpisodeID == "" {
			continue
		}
		epCanonical, err := podcastCanonical(ogKindPodcastEpisode, row.EpisodeID)
		if err != nil {
			continue
		}
		if h.EpisodeID != "" && h.EpisodeID != epCanonical {
			continue
		}
		trCanonical, err := transcriptCanonicalFromEpisode(epCanonical)
		if err != nil {
			continue
		}
		seenOut[h.ClipID] = true
		cands = append(cands, clipCandidate{hit: h, row: row, epCanonical: epCanonical, trCanonical: trCanonical})
		if !seenDep[epCanonical] {
			seenDep[epCanonical] = true
			depIDs = append(depIDs, epCanonical)
		}
		if !seenDep[trCanonical] {
			seenDep[trCanonical] = true
			depIDs = append(depIDs, trCanonical)
		}
	}
	if len(cands) == 0 {
		return nil
	}
	// A clip was cut for a story and is public only while that story is.
	// Decide once over the distinct stored routes before any clip-derived field
	// is returned; a failed visibility read drops clips (fail closed) without
	// failing stories, links, takes or featured episode passages.
	routes := make([]string, 0, len(cands))
	seenRoute := make(map[string]bool, len(cands))
	for _, c := range cands {
		if c.row.StoryRoute == "" || seenRoute[c.row.StoryRoute] {
			continue
		}
		seenRoute[c.row.StoryRoute] = true
		routes = append(routes, c.row.StoryRoute)
	}
	publicRoutes, err := s.filterPublicRoutes(ctx, og, routes)
	if err != nil {
		return nil
	}
	public := podcastSet(publicRoutes)
	if len(public) == 0 {
		return nil
	}
	depObjs, err := og.GetObjects(ctx, depIDs)
	if err != nil {
		return nil
	}
	var out []AskedPodcastClip
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		if !public[c.row.StoryRoute] {
			continue
		}
		epObj, ok := depObjs[c.epCanonical]
		if !ok || epObj.Tombstone || epObj.ObjectKind != ogKindPodcastEpisode || epObj.OwnerID != podcastOwner {
			continue
		}
		trObj, ok := depObjs[c.trCanonical]
		if !ok || trObj.Tombstone || trObj.ObjectKind != ogKindPodcastTranscript || trObj.OwnerID != podcastOwner {
			continue
		}
		var ep PodcastEpisode
		if json.Unmarshal(epObj.Body, &ep) != nil || ep.EpisodeID == "" {
			continue
		}
		norm, nerr := NormalizeFeedURL(ep.FeedURL)
		if nerr != nil || !featured[norm] {
			continue
		}
		publishedAt := ""
		if !ep.Published.IsZero() {
			publishedAt = ep.Published.UTC().Format(time.RFC3339)
		}
		out = append(out, AskedPodcastClip{
			ClipID:       c.row.ClipID,
			EpisodeID:    ep.EpisodeID,
			StoryRoute:   c.row.StoryRoute,
			Show:         ep.Show,
			EpisodeTitle: ep.Title,
			PublishedAt:  publishedAt,
			AudioURL:     ep.EnclosureURL,
			StartSec:     c.row.Start,
			EndSec:       c.row.End,
			Quote:        strings.TrimSpace(cutRunes(strings.TrimSpace(c.row.Quote), podcastQuoteMaxRunes)),
			Handle:       "podcast:clip:" + c.row.ClipID,
			VectorScore:  c.hit.Score,
		})
	}
	return out
}

func (s *Service) hydrateFeaturedPodcastPassages(ctx context.Context, og *ObjectGraphStore, featured map[string]bool, hits []VectorPodcastPassageHit, limit int) []AskedPodcastPassage {
	if len(hits) == 0 || len(featured) == 0 || limit <= 0 || ctx.Err() != nil {
		return nil
	}
	ids := make([]string, 0, len(hits)*2)
	seenID := make(map[string]bool, len(hits)*2)
	for _, h := range hits {
		if h.EpisodeID == "" {
			continue
		}
		if !seenID[h.EpisodeID] {
			seenID[h.EpisodeID] = true
			ids = append(ids, h.EpisodeID)
		}
		if trCanon, err := transcriptCanonicalFromEpisode(h.EpisodeID); err == nil && !seenID[trCanon] {
			seenID[trCanon] = true
			ids = append(ids, trCanon)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	objs, err := og.GetObjects(ctx, ids)
	if err != nil {
		return nil
	}
	var out []AskedPodcastPassage
	seenEp := make(map[string]bool, limit)
	for _, h := range hits {
		if len(out) >= limit {
			break
		}
		if h.EpisodeID == "" || seenEp[h.EpisodeID] {
			continue
		}
		epObj, ok := objs[h.EpisodeID]
		if !ok || epObj.Tombstone || epObj.ObjectKind != ogKindPodcastEpisode || epObj.OwnerID != podcastOwner {
			continue
		}
		var ep PodcastEpisode
		if json.Unmarshal(epObj.Body, &ep) != nil || ep.EpisodeID == "" {
			continue
		}
		norm, nerr := NormalizeFeedURL(ep.FeedURL)
		if nerr != nil || !featured[norm] {
			continue
		}
		trCanon, err := transcriptCanonicalFromEpisode(h.EpisodeID)
		if err != nil {
			continue
		}
		trObj, ok := objs[trCanon]
		if !ok || trObj.Tombstone || trObj.ObjectKind != ogKindPodcastTranscript || trObj.OwnerID != podcastOwner {
			continue
		}
		var tr PodcastTranscript
		if json.Unmarshal(trObj.Body, &tr) != nil {
			continue
		}
		if h.FirstSeg < 0 || h.LastSeg < h.FirstSeg || h.LastSeg >= len(tr.Segments) {
			continue
		}
		var snippet string
		if h.TextSHA != "" {
			matched := ""
			for _, p := range cutPodcastPassages(tr.Segments[h.FirstSeg : h.LastSeg+1]) {
				if embedder.TextSHA(p.Text) == h.TextSHA {
					matched = p.Text
					break
				}
			}
			if matched == "" {
				continue
			}
			snippet = strings.TrimSpace(cutRunes(strings.TrimSpace(matched), podcastQuoteMaxRunes))
		} else {
			snippet = podcastPassageSnippet(&tr, h.FirstSeg, h.LastSeg, podcastQuoteMaxRunes)
		}
		if snippet == "" {
			continue
		}
		seenEp[h.EpisodeID] = true
		publishedAt := ""
		if !ep.Published.IsZero() {
			publishedAt = ep.Published.UTC().Format(time.RFC3339)
		}
		out = append(out, AskedPodcastPassage{
			EpisodeID:    ep.EpisodeID,
			Show:         ep.Show,
			EpisodeTitle: ep.Title,
			PublishedAt:  publishedAt,
			StartSec:     h.StartSec,
			EndSec:       h.EndSec,
			FirstSeg:     h.FirstSeg,
			LastSeg:      h.LastSeg,
			Snippet:      snippet,
			Handle:       podcastEpisodeHandle(ep.EpisodeID, h.StartSec, h.EndSec),
			VectorScore:  h.Score,
		})
	}
	return out
}

// askScore combines reciprocal rank fusion over the keyword and vector halves
// with an exponential recency multiplier on the story's update time.
func askScore(keywordRank, vectorRank int, updatedAt, now time.Time) float64 {
	relevance := 0.0
	if keywordRank > 0 {
		relevance += 1 / (askRRFK + float64(keywordRank))
	}
	if vectorRank > 0 {
		relevance += 1 / (askRRFK + float64(vectorRank))
	}
	if relevance == 0 {
		return 0
	}
	age := askRecencyHalfLife
	if !updatedAt.IsZero() {
		if !updatedAt.After(now) {
			age = now.Sub(updatedAt)
		} else {
			age = 0
		}
	}
	recency := math.Pow(0.5, float64(age)/float64(askRecencyHalfLife))
	if recency < askRecencyFloor {
		recency = askRecencyFloor
	}
	return relevance * recency
}

// AskPublished answers one ask. limit is how many stories each half is asked
// for (default 15, at most 20) and how many the answer returns.
func (s *Service) AskPublished(ctx context.Context, query string, limit int) (*PublishedAsk, error) {
	return s.AskPublishedFor(ctx, query, limit, "")
}

// AskPublishedFor answers one ask scoped for callerKey (filtering blocked
// publishers and reported takes when callerKey is non-empty). An invalid
// callerKey is refused like ListTakesFor / TakeBlockedPublishers.
func (s *Service) AskPublishedFor(ctx context.Context, query string, limit int, callerKey string) (*PublishedAsk, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	query = strings.TrimSpace(query)
	if query == "" || len(query) > askQueryMaxBytes {
		return nil, ErrAskQuery
	}
	if limit <= 0 {
		limit = askDefaultLimit
	}
	if limit > askMaxLimit {
		limit = askMaxLimit
	}
	callerKey = strings.TrimSpace(callerKey)
	hiddenTakes := map[string]bool{}
	blockedPublishers := map[string]bool{}
	var blockedList []string
	if callerKey != "" {
		if len(callerKey) != 64 || !validFileCASDigest(callerKey) {
			return nil, takeInvalid("the listener is not named")
		}
		var err error
		hiddenTakes, blockedPublishers, err = s.takeActionHiddenSets(ctx, og, callerKey)
		if err != nil {
			return nil, err
		}
		for k := range blockedPublishers {
			blockedList = append(blockedList, k)
		}
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, askDeadline)
	defer cancel()

	// The vector half starts first and runs beside the keyword half: it is the
	// slower one (one query embedding, then parallel story/take/podcast reads),
	// and it must not wait for the index walk.
	type vectorAnswer struct {
		hits []askVectorHit
		why  string
	}
	type extraAnswer struct {
		takes    []VectorTakeHit
		clips    []VectorPodcastClipHit
		passages []VectorPodcastPassageHit
	}
	vecDone := make(chan vectorAnswer, 1)
	extraDone := make(chan extraAnswer, 1)
	if s.askVectorHook != nil {
		extraDone <- extraAnswer{}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("corpusd: published ask vector half panicked: %v\n%s", r, debug.Stack())
					vecDone <- vectorAnswer{why: "the vector half did not answer: it failed"}
				}
			}()
			h, w := s.askVectorHook(ctx, query, limit*askOverfetch)
			vecDone <- vectorAnswer{h, w}
		}()
	} else {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("corpusd: published ask vector half panicked: %v\n%s", r, debug.Stack())
					select {
					case vecDone <- vectorAnswer{why: "the vector half did not answer: it failed"}:
					default:
					}
					select {
					case extraDone <- extraAnswer{}:
					default:
					}
				}
			}()
			if why := s.store.vec.unsupportedReason(); why != "" {
				vecDone <- vectorAnswer{why: why}
				extraDone <- extraAnswer{}
				return
			}
			if !s.store.VectorsReady() {
				present, err := s.store.vectorTablesPresent(ctx)
				if err != nil || !present {
					why := "the vector tables do not exist yet"
					if err != nil {
						why += ": " + err.Error()
					}
					vecDone <- vectorAnswer{why: why}
					extraDone <- extraAnswer{}
					return
				}
				s.store.vec.ready.Store(true)
			}
			emb := s.store.searchEmbedder()
			if emb == nil {
				vecDone <- vectorAnswer{why: "no embedder is configured"}
				extraDone <- extraAnswer{}
				return
			}
			doneEmbed := s.store.retrievalTimer(retrievalVectorEmbed)
			vs, err := emb.Embed(ctx, []string{embedder.QueryInput(query)})
			doneEmbed("query", 1, err)
			if err != nil || len(vs) == 0 {
				why := "the embedder did not answer"
				if err != nil {
					why += ": " + err.Error()
				}
				vecDone <- vectorAnswer{why: why}
				extraDone <- extraAnswer{}
				return
			}
			qVec := vs[0]

			go func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("corpusd: published ask stories vector panicked: %v\n%s", r, debug.Stack())
						vecDone <- vectorAnswer{why: "the vector half did not answer: it failed"}
					}
				}()
				h, w := s.askVectorsWithQueryVector(ctx, query, qVec, limit*askOverfetch)
				vecDone <- vectorAnswer{h, w}
			}()

			takeCh := make(chan []VectorTakeHit, 1)
			clipCh := make(chan []VectorPodcastClipHit, 1)
			passCh := make(chan []VectorPodcastPassageHit, 1)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("corpusd: published ask takes vector panicked: %v\n%s", r, debug.Stack())
						takeCh <- nil
					}
				}()
				res, err := s.store.SearchVectorTakes(ctx, qVec, askExtraOverfetch, time.Time{}, time.Time{}, blockedList)
				if err != nil || res.Unavailable != "" {
					takeCh <- nil
					return
				}
				takeCh <- res.Hits
			}()
			go func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("corpusd: published ask podcast clips vector panicked: %v\n%s", r, debug.Stack())
						clipCh <- nil
					}
				}()
				res, err := s.store.SearchVectorPodcastClips(ctx, qVec, askExtraOverfetch, time.Time{}, time.Time{})
				if err != nil || res.Unavailable != "" {
					clipCh <- nil
					return
				}
				clipCh <- res.Hits
			}()
			go func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("corpusd: published ask podcast passages vector panicked: %v\n%s", r, debug.Stack())
						passCh <- nil
					}
				}()
				res, err := s.store.SearchVectorPodcastPassages(ctx, qVec, askExtraOverfetch, time.Time{}, time.Time{})
				if err != nil || res.Unavailable != "" {
					passCh <- nil
					return
				}
				passCh <- res.Hits
			}()

			var ea extraAnswer
			for remaining := 3; remaining > 0; remaining-- {
				select {
				case h := <-takeCh:
					ea.takes = h
					takeCh = nil
				case h := <-clipCh:
					ea.clips = h
					clipCh = nil
				case h := <-passCh:
					ea.passages = h
					passCh = nil
				case <-ctx.Done():
					// Drain any sibling channels that already finished before exiting.
					if takeCh != nil {
						select {
						case ea.takes = <-takeCh:
						default:
						}
					}
					if clipCh != nil {
						select {
						case ea.clips = <-clipCh:
						default:
						}
					}
					if passCh != nil {
						select {
						case ea.passages = <-passCh:
						default:
						}
					}
					remaining = 1
				}
			}
			extraDone <- ea
		}()
	}

	// An index that cannot catch up inside the deadline is answered from what
	// is indexed and says so (Capped); only a real store error fails the ask.
	if s.askRefreshHook != nil {
		s.askRefreshHook()
	}
	complete, err := s.refreshPieceIndex(ctx, publishedPieceSliceBudget, false)
	if err != nil {
		if !errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			cancel() // the goroutine ends on its own: vecDone is buffered
			return nil, fmt.Errorf("platform ask: %w", err)
		}
		complete = false
	}
	out := &PublishedAsk{Query: query, Stories: []AskedStory{}, Capped: !complete}

	var kwOrder []string
	if terms := distinctQueryTerms(query); len(terms) > 0 {
		cands, _ := s.pieces.rank(terms, limit*askOverfetch)
		for _, c := range cands {
			kwOrder = append(kwOrder, c.id)
		}
	}
	vector := map[string]askVectorHit{}
	var vecOrder []string
	// The join waits no longer than the ask's own deadline, whether or not the
	// vector half honours its context; a value already there is preferred.
	var va vectorAnswer
	select {
	case va = <-vecDone:
	case <-ctx.Done():
		select {
		case va = <-vecDone:
		default:
			va = vectorAnswer{why: "the vector half did not answer before the deadline"}
		}
	}
	hits, why := va.hits, va.why
	out.Vector = "answered"
	if why != "" {
		out.Vector = why
	}
	for _, h := range hits {
		if _, dup := vector[h.PublicationID]; dup {
			continue
		}
		vector[h.PublicationID] = h
		vecOrder = append(vecOrder, h.PublicationID)
	}

	// Each half's list is cut to the stories among its candidates (a candidate
	// that is not a published Autopaper story is dropped when its row is read),
	// and a story's rank is its place among stories. Candidate IDs are
	// deduplicated across both halves before any row is read, so an overlapping
	// story is read once and scored from both ranks. Rows are read under their
	// own short budget, counted from here: the walk and the vector half may
	// have used all of askDeadline, and the keyword rows already indexed are
	// still worth reading. Reads run in a bounded worker pool so a candidate
	// list does not run the budget out under sequential latency.
	rctx, rcancel := context.WithTimeout(parent, askRowBudget)
	defer rcancel()
	maxCandidates := limit * askOverfetch
	kwCandidates := kwOrder[:min(len(kwOrder), maxCandidates)]
	vecCandidates := vecOrder[:min(len(vecOrder), maxCandidates)]
	var candidates []string
	seenCandidate := make(map[string]bool, len(kwCandidates)+len(vecCandidates))
	for _, list := range [][]string{kwCandidates, vecCandidates} {
		for _, id := range list {
			if seenCandidate[id] {
				continue
			}
			seenCandidate[id] = true
			candidates = append(candidates, id)
		}
	}
	type rowOutcome struct {
		story     *FrontStory
		failed    bool
		attempted bool
	}
	outcomes := make([]rowOutcome, len(candidates))
	readRow := func(id string) rowOutcome {
		if rctx.Err() != nil {
			return rowOutcome{failed: true, attempted: true}
		}
		if s.askRowFault != nil {
			if err := s.askRowFault(id); err != nil {
				return rowOutcome{failed: true, attempted: true}
			}
		}
		obj, err := og.GetObject(rctx, id)
		if err != nil {
			if !errors.Is(err, objectgraph.ErrNotFound) {
				return rowOutcome{failed: true, attempted: true}
			}
			return rowOutcome{attempted: true}
		}
		if obj.Tombstone {
			return rowOutcome{attempted: true}
		}
		story, ok, err := s.frontStory(rctx, og, frontPublicationRow{CanonicalID: id, Metadata: obj.Metadata, UpdatedAt: obj.UpdatedAt})
		if err != nil {
			return rowOutcome{failed: true, attempted: true}
		}
		if !ok {
			return rowOutcome{attempted: true}
		}
		return rowOutcome{story: &story, attempted: true}
	}
	if workers := min(askRowConcurrency, len(candidates)); workers > 0 {
		jobs := make(chan int, len(candidates))
		for i := range candidates {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for {
					select {
					case <-rctx.Done():
						return
					case i, ok := <-jobs:
						if !ok {
							return
						}
						outcomes[i] = readRow(candidates[i])
					}
				}
			}()
		}
		wg.Wait()
	}
	rows := make(map[string]*FrontStory, len(candidates))
	failed := 0
	for i, id := range candidates {
		o := outcomes[i]
		if !o.attempted || o.failed {
			failed++
			continue
		}
		if o.story != nil {
			rows[id] = o.story
		}
	}
	storiesOf := func(order []string) []string {
		var kept []string
		for _, id := range order[:min(len(order), maxCandidates)] {
			if rows[id] != nil {
				kept = append(kept, id)
			}
		}
		return kept
	}
	kwStories, vecStories := storiesOf(kwOrder), storiesOf(vecOrder)
	keyword, vecRank := map[string]int{}, map[string]int{}
	for i, id := range kwStories {
		keyword[id] = i + 1
	}
	for i, id := range vecStories {
		vecRank[id] = i + 1
	}
	// The union of every candidate story, scored by relevance x recency and
	// returned best first, at most limit stories.
	seen := map[string]bool{}
	var order []string
	for i := 0; i < len(kwStories) || i < len(vecStories); i++ {
		for _, list := range [][]string{kwStories, vecStories} {
			if i < len(list) && !seen[list[i]] {
				seen[list[i]] = true
				order = append(order, list[i])
			}
		}
	}
	now := time.Now()
	if s.askNow != nil {
		now = s.askNow()
	}
	now = now.UTC()
	scores := make(map[string]float64, len(order))
	for _, id := range order {
		r := rows[id]
		scores[id] = askScore(keyword[id], vecRank[id], r.UpdatedAt, now)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return scores[order[i]] > scores[order[j]]
	})
	if len(order) > limit {
		order = order[:limit]
	}
	stories := make([]FrontStory, len(order))
	for i, id := range order {
		stories[i] = *rows[id]
	}
	s.attachFrontImportance(stories)
	for i, id := range order {
		out.Stories = append(out.Stories, AskedStory{FrontStory: stories[i], KeywordRank: keyword[id], VectorRank: vecRank[id], VectorScore: vector[id].Score})
	}
	if failed > 0 {
		out.Partial = fmt.Sprintf("%d %s failed", failed, map[bool]string{true: "row read", false: "row reads"}[failed == 1])
		log.Printf("corpusd: published ask: %s (q=%d bytes, %d stories answered)", out.Partial, len(query), len(out.Stories))
	}
	var ea extraAnswer
	select {
	case ea = <-extraDone:
	default:
		if ctx.Err() == nil && rctx.Err() == nil {
			wait := time.NewTimer(50 * time.Millisecond)
			select {
			case ea = <-extraDone:
			case <-wait.C:
			case <-ctx.Done():
				select {
				case ea = <-extraDone:
				default:
				}
			case <-rctx.Done():
				select {
				case ea = <-extraDone:
				default:
				}
			}
			if !wait.Stop() {
				select {
				case <-wait.C:
				default:
				}
			}
		}
	}
	if rctx.Err() == nil && len(ea.takes) > 0 {
		out.Takes = s.hydrateAskedTakes(rctx, og, ea.takes, hiddenTakes, blockedPublishers, askExtraLimit)
	}
	if rctx.Err() == nil && (len(ea.clips) > 0 || len(ea.passages) > 0) {
		if featured, ferr := s.featuredFeedSet(rctx, og); ferr == nil && len(featured) > 0 {
			if len(ea.clips) > 0 {
				out.PodcastClips = s.hydrateFeaturedPodcastClips(rctx, og, featured, ea.clips, askExtraLimit)
			}
			if len(ea.passages) > 0 {
				out.PodcastPassages = s.hydrateFeaturedPodcastPassages(rctx, og, featured, ea.passages, askExtraLimit)
			}
		}
	}
	return out, nil
}
