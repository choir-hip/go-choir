package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	podcastPriorityCacheTTL   = 2 * time.Minute
	podcastPriorityWindow     = 48 * time.Hour
	podcastPriorityMaxStories = 100
	// Every clip the front stories can hold, so the yield evidence is not
	// truncated.
	podcastPriorityMaxClips = podcastPriorityMaxStories * podcastClipsPerStory
	podcastPriorityMaxRel   = 6.0
	podcastPriorityMaxYield = 3.0

	// p_clip_yield = (yielding + alpha) / (trials + alpha + beta), over the
	// newest transcribed episodes of each featured feed, weighted by age. The
	// prior (mean 0.25) is a first guess, to be checked against the pooled
	// rate the telemetry logs.
	podcastYieldAlpha    = 1.0
	podcastYieldBeta     = 3.0
	podcastYieldHalfLife = 24 * time.Hour
	// A transcript this new has probably not been through the matcher yet, so
	// having no clip says nothing about it.
	podcastYieldMatchGrace = 30 * time.Minute
	// Bounds one read of transcript metadata (about two days of transcripts).
	podcastYieldTranscriptScan = 1000
	podcastPriorityLogEvery    = 10 * time.Minute
)

func podcastYieldPrior() float64 {
	return podcastYieldAlpha / (podcastYieldAlpha + podcastYieldBeta)
}

// podcastYieldTrial is one transcribed episode of a feed and whether the
// matcher took a clip from it.
type podcastYieldTrial struct {
	feed    string
	at      time.Time
	clipped bool
}

// podcastFeedYield is one feed's posterior and the weighted evidence behind it.
type podcastFeedYield struct {
	p, yields, trials float64
}

// podcastClipYield is each feed's Beta-smoothed, age-weighted share of
// transcribed episodes that gave a clip. With no clipped episode anywhere there
// is no evidence about any feed, and the table is empty (every feed scores at
// the prior).
func podcastClipYield(trials []podcastYieldTrial, now time.Time) map[string]podcastFeedYield {
	anyClipped := false
	for _, tr := range trials {
		anyClipped = anyClipped || tr.clipped
	}
	if !anyClipped {
		return nil
	}
	out := map[string]podcastFeedYield{}
	for _, tr := range trials {
		age := now.Sub(tr.at)
		if age < 0 {
			age = 0
		}
		if !tr.clipped && age < podcastYieldMatchGrace {
			continue
		}
		w := math.Exp2(-float64(age) / float64(podcastYieldHalfLife))
		y := out[tr.feed]
		y.trials += w
		if tr.clipped {
			y.yields += w
		}
		out[tr.feed] = y
	}
	for feed, y := range out {
		y.p = (y.yields + podcastYieldAlpha) / (y.trials + podcastYieldAlpha + podcastYieldBeta)
		out[feed] = y
	}
	return out
}

type podcastPrioritySnapshot struct {
	frontTerms map[string]float64
	feedClips  map[string]int
	feedYield  map[string]podcastFeedYield
}

type podcastPriorityCache struct {
	mu   sync.Mutex
	at   time.Time
	snap podcastPrioritySnapshot
	// loggedAt paces the telemetry line; reset() keeps it.
	loggedAt time.Time
}

// logDue reports whether a telemetry line is due, and takes the turn.
func (c *podcastPriorityCache) logDue(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedAt.IsZero() && now.Sub(c.loggedAt) < podcastPriorityLogEvery && !now.Before(c.loggedAt) {
		return false
	}
	c.loggedAt = now
	return true
}

func (c *podcastPriorityCache) reset() {
	c.mu.Lock()
	c.at = time.Time{}
	c.snap = podcastPrioritySnapshot{}
	c.mu.Unlock()
}

func (c *podcastPriorityCache) get(now time.Time) (podcastPrioritySnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || now.Sub(c.at) > podcastPriorityCacheTTL || now.Before(c.at) {
		return podcastPrioritySnapshot{}, false
	}
	return c.snap, true
}

func (c *podcastPriorityCache) put(now time.Time, snap podcastPrioritySnapshot) {
	c.mu.Lock()
	c.at = now
	c.snap = snap
	c.mu.Unlock()
}

var podcastPriorityStopwords = map[string]struct{}{
	"about": {}, "after": {}, "again": {}, "against": {}, "also": {}, "amid": {},
	"another": {}, "back": {}, "because": {}, "been": {}, "before": {}, "being": {},
	"between": {}, "both": {}, "could": {}, "during": {}, "each": {}, "even": {},
	"every": {}, "first": {}, "from": {}, "have": {}, "here": {}, "into": {},
	"just": {}, "like": {}, "make": {}, "many": {}, "more": {}, "most": {},
	"much": {}, "near": {}, "news": {}, "next": {}, "only": {}, "other": {},
	"over": {}, "podcast": {}, "report": {}, "reports": {}, "said": {}, "same": {},
	"says": {}, "show": {}, "since": {}, "some": {}, "still": {}, "such": {},
	"than": {}, "that": {}, "their": {}, "them": {}, "then": {}, "there": {},
	"these": {}, "they": {}, "this": {}, "those": {}, "through": {}, "time": {},
	"today": {}, "under": {}, "very": {}, "week": {}, "were": {}, "what": {},
	"when": {}, "where": {}, "which": {}, "while": {}, "will": {}, "with": {},
	"would": {}, "year": {}, "years": {}, "your": {},
}

func podcastPriorityTokens(s string) map[string]struct{} {
	out := map[string]struct{}{}
	if s == "" {
		return out
	}
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		tok := b.String()
		b.Reset()
		if len([]rune(tok)) < 4 {
			return
		}
		if _, stop := podcastPriorityStopwords[tok]; stop {
			return
		}
		out[tok] = struct{}{}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

func (s *Service) podcastPrioritySnapshot(ctx context.Context, og *ObjectGraphStore) podcastPrioritySnapshot {
	now := s.podcastNow()
	if snap, ok := s.podcastPriority.get(now); ok {
		return snap
	}
	snap, cacheable := s.loadPodcastPrioritySnapshot(ctx, og, now)
	if cacheable {
		s.podcastPriority.put(now, snap)
	}
	return snap
}

func (s *Service) loadPodcastPrioritySnapshot(ctx context.Context, og *ObjectGraphStore, now time.Time) (podcastPrioritySnapshot, bool) {
	if ctx.Err() != nil {
		return podcastPrioritySnapshot{}, false
	}
	started := time.Now()
	page, err := s.ListFrontStories(ctx, podcastPriorityMaxStories, "")
	if err != nil {
		log.Printf("corpusd podcast priority: front stories unavailable: %v", err)
		return podcastPrioritySnapshot{}, false
	}
	cutoff := now.Add(-podcastPriorityWindow)
	df := map[string]int{}
	clipKeys := make([]string, 0, len(page.Stories))
	for _, st := range page.Stories {
		if st.Kind == "opinion" || st.UpdatedAt.Before(cutoff) || st.Route.Bare == "" {
			continue
		}
		terms := podcastPriorityTokens(st.Title + " " + st.Dek)
		for tok := range terms {
			df[tok]++
		}
		clipKeys = append(clipKeys, "clips:"+st.Route.Bare)
	}
	frontTerms := make(map[string]float64, len(df))
	for tok, count := range df {
		frontTerms[tok] = 1.0 + 1.0/math.Log2(1.0+float64(count))
	}

	feedClips := map[string]int{}
	epCounts := map[string]int{} // episode id -> clips on current front stories
	if len(clipKeys) > 0 {
		idxDocs, err := s.getPodcastIndexDocs(ctx, og, clipKeys)
		if err != nil {
			log.Printf("corpusd podcast priority: clip index read failed: %v", err)
			return podcastPrioritySnapshot{}, false
		}
		seenClip := map[string]bool{}
		clipCanonicals := make([]string, 0, min(len(clipKeys)*2, podcastPriorityMaxClips))
		for _, key := range clipKeys {
			doc := idxDocs[key]
			for i := len(doc.Clips) - 1; i >= 0 && len(clipCanonicals) < podcastPriorityMaxClips; i-- {
				id := doc.Clips[i]
				if id == "" || seenClip[id] {
					continue
				}
				canonical, cerr := podcastCanonical(ogKindPodcastClip, id)
				if cerr != nil {
					continue
				}
				seenClip[id] = true
				clipCanonicals = append(clipCanonicals, canonical)
			}
			if len(clipCanonicals) >= podcastPriorityMaxClips {
				break
			}
		}
		if len(clipCanonicals) > 0 {
			clipObjs, cerr := og.GetObjects(ctx, clipCanonicals)
			if cerr != nil {
				log.Printf("corpusd podcast priority: clip objects read failed: %v", cerr)
				return podcastPrioritySnapshot{}, false
			}
			for _, obj := range clipObjs {
				if obj.Tombstone {
					continue
				}
				var row podcastClipRow
				if json.Unmarshal(obj.Body, &row) != nil || row.EpisodeID == "" {
					continue
				}
				epCounts[row.EpisodeID]++
			}
		}
	}

	transcribedAt, err := s.recentPodcastTranscriptTimes(ctx, podcastYieldTranscriptScan)
	if err != nil {
		log.Printf("corpusd podcast priority: transcript read failed: %v", err)
		return podcastPrioritySnapshot{}, false
	}
	// One batched episode read for both the clipped and the transcribed.
	ids := make(map[string]string, len(transcribedAt)+len(epCounts)) // episode id -> canonical
	var canonicals []string
	add := func(id string) {
		if _, seen := ids[id]; seen {
			return
		}
		canonical, cerr := podcastCanonical(ogKindPodcastEpisode, id)
		if cerr != nil {
			return
		}
		ids[id] = canonical
		canonicals = append(canonicals, canonical)
	}
	for id := range transcribedAt {
		add(id)
	}
	for id := range epCounts {
		add(id)
	}
	var trials []podcastYieldTrial
	if len(canonicals) > 0 {
		featured, ferr := s.featuredFeedSet(ctx, og)
		if ferr != nil {
			log.Printf("corpusd podcast priority: featured set read failed: %v", ferr)
			return podcastPrioritySnapshot{}, false
		}
		epObjs, eerr := og.GetObjects(ctx, canonicals)
		if eerr != nil {
			log.Printf("corpusd podcast priority: episode objects read failed: %v", eerr)
			return podcastPrioritySnapshot{}, false
		}
		for id, canonical := range ids {
			obj, ok := epObjs[canonical]
			if !ok || obj.Tombstone {
				continue
			}
			var ep PodcastEpisode
			if json.Unmarshal(obj.Body, &ep) != nil {
				continue
			}
			norm, nerr := NormalizeFeedURL(ep.FeedURL)
			if nerr != nil {
				continue
			}
			if count := epCounts[id]; count > 0 {
				feedClips[norm] += count
			}
			// Only featured feeds are matched, and only their URLs are public
			// enough to log.
			if !featured[norm] {
				continue
			}
			at, ok := transcribedAt[id]
			if !ok {
				// Clipped but older than the scanned transcripts.
				at = now.Add(-podcastPriorityWindow)
			}
			trials = append(trials, podcastYieldTrial{feed: norm, at: at, clipped: epCounts[id] > 0})
		}
	}
	snap := podcastPrioritySnapshot{
		frontTerms: frontTerms,
		feedClips:  feedClips,
		feedYield:  podcastClipYield(trials, now),
	}
	if s.podcastPriority.logDue(now) {
		logPodcastPriority(snap, len(trials), time.Since(started))
	}
	return snap, true
}

// recentPodcastTranscriptTimesSQL uses the literal podcastOwner so both custom
// and generic cached plans match the partial index predicate of
// idx_og_objects_podcast_transcript_updated_live (updated_at DESC) WHERE
// object_kind = 'choir.podcast_transcript' AND owner_id = 'platform' AND NOT
// tombstone, without sorting or walking idx_og_objects_updated.
const recentPodcastTranscriptTimesSQL = `SELECT metadata, updated_at FROM og_objects
	WHERE object_kind = 'choir.podcast_transcript' AND owner_id = '` + podcastOwner + `' AND tombstone = FALSE
	ORDER BY updated_at DESC LIMIT ?`

// recentPodcastTranscriptTimes reads the newest stored transcripts' episode ids
// and times, without their text.
func (s *Service) recentPodcastTranscriptTimes(ctx context.Context, limit int) (map[string]time.Time, error) {
	rows, err := s.store.corpus().QueryContext(ctx, recentPodcastTranscriptTimesSQL, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var metadata string
		var at time.Time
		if err := rows.Scan(&metadata, &at); err != nil {
			return nil, err
		}
		var meta struct {
			EpisodeID string `json:"episode_id"`
		}
		if json.Unmarshal([]byte(metadata), &meta) != nil || meta.EpisodeID == "" {
			continue
		}
		out[meta.EpisodeID] = at.UTC()
	}
	return out, rows.Err()
}

// logPodcastPriority records what the ranking believes, so the predictions can
// be scored against what the matcher later does.
func logPodcastPriority(snap podcastPrioritySnapshot, trials int, took time.Duration) {
	feeds := make([]string, 0, len(snap.feedYield))
	var yields, weighted float64
	for feed, y := range snap.feedYield {
		feeds = append(feeds, feed)
		yields += y.yields
		weighted += y.trials
	}
	sort.Slice(feeds, func(i, j int) bool {
		a, b := snap.feedYield[feeds[i]], snap.feedYield[feeds[j]]
		if a.p != b.p {
			return a.p > b.p
		}
		return feeds[i] < feeds[j]
	})
	describe := func(list []string) string {
		parts := make([]string, 0, len(list))
		for _, feed := range list {
			y := snap.feedYield[feed]
			parts = append(parts, fmt.Sprintf("%s=%.2f(%.1f/%.1f)", feed, y.p, y.yields, y.trials))
		}
		return strings.Join(parts, " ")
	}
	pooled := 0.0
	if weighted > 0 {
		pooled = yields / weighted
	}
	n := min(len(feeds), 3)
	log.Printf("corpusd podcast priority: build_ms=%d front_terms=%d trials=%d feeds=%d pooled_yield=%.3f prior=%.3f p_clip_yield top=[%s] bottom=[%s]",
		took.Milliseconds(), len(snap.frontTerms), trials, len(feeds), pooled, podcastYieldPrior(),
		describe(feeds[:n]), describe(feeds[len(feeds)-n:]))
}

func scorePendingPodcastEpisode(ep PodcastEpisode, feedNorm string, now time.Time, snap podcastPrioritySnapshot) float64 {
	ageHours := now.Sub(ep.Published).Hours()
	if ageHours < 0 {
		ageHours = 0
	}
	freshness := 4.0 * math.Exp(-ageHours/12.0)

	relevance := 0.0
	if len(snap.frontTerms) > 0 {
		titleToks := podcastPriorityTokens(ep.Title)
		for tok := range titleToks {
			if w, ok := snap.frontTerms[tok]; ok {
				relevance += 1.5 * w
			}
		}
		if relevance < podcastPriorityMaxRel && ep.Notes != "" {
			noteToks := podcastPriorityTokens(ep.Notes)
			for tok := range noteToks {
				if _, inTitle := titleToks[tok]; inTitle {
					continue
				}
				if w, ok := snap.frontTerms[tok]; ok {
					relevance += 0.5 * w
				}
			}
		}
		if relevance > podcastPriorityMaxRel {
			relevance = podcastPriorityMaxRel
		}
	}

	p := podcastYieldPrior()
	if y, ok := snap.feedYield[feedNorm]; ok {
		p = y.p
	}
	yield := podcastPriorityMaxYield * p

	shortBonus := 0.0
	if ep.DurationSeconds > 0 && ep.DurationSeconds <= 20*60 {
		shortBonus = 0.75
	}
	return freshness + relevance + yield + shortBonus
}

func rankFeaturedNormsByValue(norms []string, states map[string]*podcastFeedState, now time.Time, snap podcastPrioritySnapshot) []string {
	type scoredFeed struct {
		norm     string
		idx      int
		hasQueue bool
		score    float64
	}
	items := make([]scoredFeed, len(norms))
	for i, norm := range norms {
		sf := scoredFeed{norm: norm, idx: i}
		if st := states[norm]; st != nil && len(st.queue) > 0 {
			sf.hasQueue = true
			sf.score = scorePendingPodcastEpisode(st.queue[0], norm, now, snap)
		}
		items[i] = sf
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].hasQueue != items[j].hasQueue {
			return items[i].hasQueue
		}
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].idx < items[j].idx
	})
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].norm
	}
	return out
}
