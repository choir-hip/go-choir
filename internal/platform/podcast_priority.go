package platform

import (
	"context"
	"encoding/json"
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
	podcastPriorityMaxClips   = 300
	podcastPriorityMaxRel     = 6.0
	podcastPriorityMaxYield   = 3.0
)

type podcastPrioritySnapshot struct {
	frontTerms map[string]float64
	feedClips  map[string]int
}

type podcastPriorityCache struct {
	mu   sync.Mutex
	at   time.Time
	snap podcastPrioritySnapshot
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
			epCounts := map[string]int{}
			epCanonicals := make([]string, 0, len(clipObjs))
			epCanonicalByID := map[string]string{}
			for _, obj := range clipObjs {
				if obj.Tombstone {
					continue
				}
				var row podcastClipRow
				if json.Unmarshal(obj.Body, &row) != nil || row.EpisodeID == "" {
					continue
				}
				epCounts[row.EpisodeID]++
				if _, seen := epCanonicalByID[row.EpisodeID]; !seen {
					if canonical, cerr := podcastCanonical(ogKindPodcastEpisode, row.EpisodeID); cerr == nil {
						epCanonicalByID[row.EpisodeID] = canonical
						epCanonicals = append(epCanonicals, canonical)
					}
				}
			}
			if len(epCanonicals) > 0 {
				epObjs, eerr := og.GetObjects(ctx, epCanonicals)
				if eerr != nil {
					log.Printf("corpusd podcast priority: episode objects read failed: %v", eerr)
					return podcastPrioritySnapshot{}, false
				}
				for epID, count := range epCounts {
					obj, ok := epObjs[epCanonicalByID[epID]]
					if !ok || obj.Tombstone {
						continue
					}
					var ep PodcastEpisode
					if json.Unmarshal(obj.Body, &ep) != nil {
						continue
					}
					if norm, nerr := NormalizeFeedURL(ep.FeedURL); nerr == nil {
						feedClips[norm] += count
					}
				}
			}
		}
	}
	return podcastPrioritySnapshot{
		frontTerms: frontTerms,
		feedClips:  feedClips,
	}, true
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

	yield := 0.0
	if c := snap.feedClips[feedNorm]; c > 0 {
		yield = math.Min(podcastPriorityMaxYield, math.Log1p(float64(c)))
	}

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
