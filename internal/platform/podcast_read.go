package platform

// The public clips read (docs/design/podcast-clips-2026-11-15.md 4.1). It reads
// by key: a story's clip index, each clip, its episode, the featured set. It
// never pages through "the newest N rows", so no stranger's writes can push a
// clip out of it. Only a featured feed's clips are shown.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	podcastClipsMaxRoutes    = 60
	podcastClipsDefaultLimit = 180
	podcastClipsMaxLimit     = 300
	podcastReadCacheTTL      = 30 * time.Second
	podcastReadCacheEntries  = 256
	podcastReadLoadTimeout   = 30 * time.Second
	// PodcastClipsDefaultWindow is how far back the unfiltered read looks.
	PodcastClipsDefaultWindow = 72 * time.Hour
)

// podcastReadCache holds recent answers of the public reads for a short time
// and coalesces concurrent misses per key (singleflight). Explicit ?route=
// requests bound work at 60 routes of at most podcastClipsPerStory (6) clips
// each (or 100 popular feeds); the unfiltered 72-hour read scans lightweight
// publication metadata rows up to podcastRecentFrontScanMax and coalesces
// concurrent refreshes here. A reset() bumps gen so an in-flight read started
// before a write or delisting never writes a stale answer back. It holds at
// most podcastReadCacheEntries answers and evicts the oldest one when full.
type podcastReadCache struct {
	mu       sync.Mutex
	gen      uint64
	entries  map[string]podcastCachedAnswer
	inflight map[string]*podcastCacheCall
}

type podcastCacheCall struct {
	done  chan struct{}
	value any
	err   error
}

type podcastCachedAnswer struct {
	at    time.Time
	value any
}

func (c *podcastReadCache) reset() {
	c.mu.Lock()
	c.gen++
	c.entries = nil
	c.inflight = nil
	c.mu.Unlock()
}

func (c *podcastReadCache) do(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Since(e.at) <= podcastReadCacheTTL {
		val := e.value
		c.mu.Unlock()
		return val, nil
	}
	call, ok := c.inflight[key]
	if !ok {
		if c.inflight == nil {
			c.inflight = map[string]*podcastCacheCall{}
		}
		call = &podcastCacheCall{done: make(chan struct{})}
		c.inflight[key] = call
		startGen := c.gen
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), podcastReadLoadTimeout)
		go func() {
			defer cancel()
			var (
				val any
				err error
			)
			defer func() {
				if r := recover(); r != nil {
					val = nil
					err = fmt.Errorf("podcast read cache: loader panicked: %v", r)
				}
				c.mu.Lock()
				call.value, call.err = val, err
				if err == nil && c.gen == startGen {
					c.putLocked(key, val)
				}
				if c.inflight[key] == call {
					delete(c.inflight, key)
				}
				close(call.done)
				c.mu.Unlock()
			}()
			val, err = fn(loadCtx)
		}()
	}
	c.mu.Unlock()

	select {
	case <-call.done:
		return call.value, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *podcastReadCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) > podcastReadCacheTTL {
		return nil, false
	}
	return e.value, true
}

func (c *podcastReadCache) put(key string, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, value)
}

func (c *podcastReadCache) putLocked(key string, value any) {
	if c.entries == nil {
		c.entries = map[string]podcastCachedAnswer{}
	}
	if _, present := c.entries[key]; !present && len(c.entries) >= podcastReadCacheEntries {
		oldest, first := "", true
		var oldestAt time.Time
		for k, e := range c.entries {
			if first || e.at.Before(oldestAt) {
				oldest, oldestAt, first = k, e.at, false
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = podcastCachedAnswer{at: time.Now(), value: value}
}

// loadClipsForRoutes reads clips for all routes in want with batched object
// lookups (one index batch, one chunked clip batch, one chunked episode batch).
// Per route it keeps exact order: clips of a stable file before the others,
// then the best supported; at most podcastClipsPerStory (six). Only a featured
// feed's clips are shown.
func (s *Service) loadClipsForRoutes(ctx context.Context, og *ObjectGraphStore, want []string, featured map[string]bool) ([]PodcastClip, error) {
	if len(want) == 0 {
		return nil, nil
	}
	indexKeys := make([]string, len(want))
	for i, route := range want {
		indexKeys[i] = "clips:" + route
	}
	idxDocs, err := s.getPodcastIndexDocs(ctx, og, indexKeys)
	if err != nil {
		return nil, err
	}
	clipCanonicals := make([]string, 0)
	seenClip := make(map[string]bool)
	clipKeyByID := make(map[string]string)
	for _, route := range want {
		idx := idxDocs["clips:"+route]
		for _, id := range idx.Clips {
			canonical, cerr := podcastCanonical(ogKindPodcastClip, id)
			if cerr != nil {
				continue
			}
			clipKeyByID[id] = canonical
			if !seenClip[canonical] {
				seenClip[canonical] = true
				clipCanonicals = append(clipCanonicals, canonical)
			}
		}
	}
	if len(clipCanonicals) == 0 {
		return nil, nil
	}
	clipObjs, err := og.GetObjects(ctx, clipCanonicals)
	if err != nil {
		return nil, err
	}
	clipByCanonical := make(map[string]podcastClipRow, len(clipObjs))
	epCanonicals := make([]string, 0)
	seenEp := make(map[string]bool)
	epKeyByID := make(map[string]string)
	for canonical, obj := range clipObjs {
		if obj.Tombstone {
			continue
		}
		var row podcastClipRow
		if json.Unmarshal(obj.Body, &row) != nil {
			continue
		}
		clipByCanonical[canonical] = row
		if row.EpisodeID != "" {
			if _, ok := epKeyByID[row.EpisodeID]; !ok {
				epCanonical, eerr := podcastCanonical(ogKindPodcastEpisode, row.EpisodeID)
				if eerr != nil {
					continue
				}
				epKeyByID[row.EpisodeID] = epCanonical
				if !seenEp[epCanonical] {
					seenEp[epCanonical] = true
					epCanonicals = append(epCanonicals, epCanonical)
				}
			}
		}
	}
	epObjs, err := og.GetObjects(ctx, epCanonicals)
	if err != nil {
		return nil, err
	}
	epByID := make(map[string]*PodcastEpisode, len(epObjs))
	for epID, epCanonical := range epKeyByID {
		obj, ok := epObjs[epCanonical]
		if !ok || obj.Tombstone {
			continue
		}
		var ep PodcastEpisode
		if uerr := json.Unmarshal(obj.Body, &ep); uerr != nil {
			log.Printf("corpusd: podcast clips: skipping corrupt episode %s: %v", epID, uerr)
			continue
		}
		epByID[epID] = &ep
	}
	type joined struct {
		clip   PodcastClip
		stable bool
	}
	var out []PodcastClip
	for _, route := range want {
		idx := idxDocs["clips:"+route]
		var rows []joined
		for i := len(idx.Clips) - 1; i >= 0; i-- {
			canonical, ok := clipKeyByID[idx.Clips[i]]
			if !ok {
				continue
			}
			row, ok := clipByCanonical[canonical]
			if !ok {
				continue
			}
			ep := epByID[row.EpisodeID]
			if ep == nil {
				continue
			}
			// Only a featured feed's clips are public.
			if n, nerr := NormalizeFeedURL(ep.FeedURL); nerr != nil || !featured[n] {
				continue
			}
			rows = append(rows, joined{stable: ep.StableFile != nil && *ep.StableFile, clip: PodcastClip{
				ClipID: row.ClipID, Story: PodcastClipStory{Route: row.StoryRoute, Version: row.StoryVersion, Title: row.StoryTitle},
				Show: ep.Show, EpisodeTitle: ep.Title, EpisodeGUID: ep.GUID, FeedURL: ep.FeedURL, Published: ep.Published,
				AudioURL: ep.EnclosureURL, DurationSeconds: ep.DurationSeconds, Start: row.Start, End: row.End, Quote: row.Quote, Support: row.Support, Fingerprint: row.Fingerprint,
			}})
		}
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].stable != rows[j].stable {
				return rows[i].stable
			}
			return rows[i].clip.Support > rows[j].clip.Support
		})
		for i, r := range rows {
			if i == podcastClipsPerStory {
				break
			}
			out = append(out, r.clip)
		}
	}
	return out, nil
}

// ListPodcastClips is the public read. With routes it answers for those
// stories; without, for the stories of the front updated within the window.
// feeds, when given, put those feeds' clips first.
func (s *Service) ListPodcastClips(ctx context.Context, routes, feeds []string, limit int) (*PodcastClipsResponse, error) {
	if len(routes) > podcastClipsMaxRoutes || len(feeds) > podcastClipsMaxRoutes {
		return nil, podcastInvalid("at most %d routes and %d feeds", podcastClipsMaxRoutes, podcastClipsMaxRoutes)
	}
	if limit <= 0 {
		limit = podcastClipsDefaultLimit
	}
	if limit > podcastClipsMaxLimit {
		limit = podcastClipsMaxLimit
	}
	preferred := map[string]bool{}
	for _, f := range feeds {
		if n, err := NormalizeFeedURL(f); err == nil {
			preferred[n] = true
		}
	}
	var want []string
	seen := map[string]bool{}
	for _, r := range routes {
		if strings.ContainsAny(r, "\x00\r\n") || !utf8.ValidString(r) {
			continue
		}
		if n := normalizePublicationRoutePath(r); !seen[n] {
			seen[n] = true
			want = append(want, n)
		}
	}
	if len(routes) > 0 && len(want) == 0 {
		return &PodcastClipsResponse{GeneratedAt: time.Now().UTC(), Clips: []PodcastClip{}}, nil
	}
	cacheKey := "*"
	if len(want) > 0 {
		cacheKey = strings.Join(want, "\n")
	}
	val, err := s.podcastCache.do(ctx, cacheKey, func(loadCtx context.Context) (any, error) {
		og, err := s.podcastStore()
		if err != nil {
			return nil, err
		}
		featured, err := s.featuredFeedSet(loadCtx, og)
		if err != nil {
			return nil, err
		}
		routesToLoad := want
		if len(routesToLoad) == 0 {
			routesToLoad, err = s.recentPodcastStoryRoutes(loadCtx, PodcastClipsDefaultWindow)
			if err != nil {
				return nil, err
			}
		} else {
			routesToLoad, err = s.filterPublicRoutes(loadCtx, og, routesToLoad)
			if err != nil {
				return nil, err
			}
		}
		return s.loadClipsForRoutes(loadCtx, og, routesToLoad, featured)
	})
	if err != nil {
		return nil, err
	}
	clips, _ := val.([]PodcastClip)
	resp := &PodcastClipsResponse{GeneratedAt: time.Now().UTC(), Clips: []PodcastClip{}}
	if len(preferred) > 0 {
		// The reader's own shows first, the order kept inside both groups.
		var mine, rest []PodcastClip
		for _, c := range clips {
			if n, err := NormalizeFeedURL(c.FeedURL); err == nil && preferred[n] {
				mine = append(mine, c)
			} else {
				rest = append(rest, c)
			}
		}
		clips = append(append([]PodcastClip{}, mine...), rest...)
	}
	if len(clips) > limit {
		clips = clips[:limit]
	}
	if len(clips) > 0 {
		og, err := s.podcastStore()
		if err != nil {
			return nil, err
		}
		clips, err = s.filterPublicDeliveredClips(ctx, og, clips)
		if err != nil {
			return nil, err
		}
	}
	resp.Clips = append(resp.Clips, clips...)
	return resp, nil
}

// filterPublicDeliveredClips revalidates the bounded delivered clip slice over
// its distinct stored story routes, so a warm cache hit, coalesced stale load
// or old clip index cannot serve a revoked story's clip. A visibility lookup
// error fails the read closed.
func (s *Service) filterPublicDeliveredClips(ctx context.Context, og *ObjectGraphStore, clips []PodcastClip) ([]PodcastClip, error) {
	if len(clips) == 0 {
		return clips, nil
	}
	routes := make([]string, 0, len(clips))
	seen := make(map[string]bool, len(clips))
	for _, c := range clips {
		route := c.Story.Route
		if route == "" || seen[route] {
			continue
		}
		seen[route] = true
		routes = append(routes, route)
	}
	if len(routes) == 0 {
		return nil, nil
	}
	publicRoutes, err := s.filterPublicRoutes(ctx, og, routes)
	if err != nil {
		return nil, err
	}
	public := podcastSet(publicRoutes)
	if len(public) == 0 {
		return nil, nil
	}
	out := make([]PodcastClip, 0, len(clips))
	for _, c := range clips {
		if public[c.Story.Route] {
			out = append(out, c)
		}
	}
	return out, nil
}
