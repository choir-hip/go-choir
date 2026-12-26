package platform

// The operator's feeds (docs/design/podcast-clips-2026-11-15.md section 3.2)
// and the index documents shared with account feeds
// (docs/design/podcast-feeds-intake-2026-12-17.md). A feed row exists because
// the operator featured it (the seed list or an operator mark) or because an
// account actively subscribes to it; only operator-featured feeds are public.
// Feeds reported by accounts live in podcast_account_feeds.go.
//
// Everything public is read by key: the featured set is one small index
// document, a story's clips another, and each feed's row remembers its newest
// episodes. No public behaviour depends on a page of "the newest N rows".

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	ogKindPodcastFeed  = objectgraph.ObjectKind("choir.podcast_feed")
	ogKindPodcastIndex = objectgraph.ObjectKind("choir.podcast_index")

	podcastMaxTitleBytes = 200
	podcastPopularLimit  = 100
	// podcastMaxFeatured bounds the featured set: the operator's own list.
	podcastMaxFeatured = 3000
	// podcastMaxEpisodesPerFeed bounds the per-feed episode index document:
	// only the newest 50 episode IDs per feed are candidates for listing. A
	// noisy account recording thousands of episodes cannot push other feeds'
	// episodes out of the queue.
	podcastMaxEpisodesPerFeed = 50
)

// podcastFeedRow is a stored, featured feed.
type podcastFeedRow struct {
	FeedURL string `json:"feed_url"`
	Norm    string `json:"norm"`
	// Title is what the operator called it; Show is what the worker parsed
	// from the feed, and is what is shown publicly.
	Title     string `json:"title"`
	Show      string `json:"show,omitempty"`
	FirstSeen string `json:"first_seen"`
	// LatestTitle and LatestPublished are the feed's newest parsed episode.
	LatestTitle     string    `json:"latest_title,omitempty"`
	LatestPublished time.Time `json:"latest_published,omitempty"`
}

// podcastIndexDoc is one small index document of kind choir.podcast_index; the
// key says which field it uses. Per-account subscription snapshots are stored
// under separate "account:" keys with the podcastAccountFeedsDoc body.
type podcastIndexDoc struct {
	Featured     []string                `json:"featured,omitempty"`      // "meta": normalised URLs of the featured feeds
	AccountFeeds map[string]int          `json:"account_feeds,omitempty"` // "account_feeds": norm -> active account follower count
	NowPlaying   []podcastNowPlayingHint `json:"now_playing,omitempty"`   // "now_playing": bounded priority hints with a TTL
	Clips        []string                `json:"clips,omitempty"`         // "clips:<route>": clip ids of the story, oldest first
	EpisodeIDs   []string                `json:"episode_ids,omitempty"`   // "feed_eps:<norm>": newest episode ids of one feed, cap 50
	// FeedIndexed marks a per-feed episode index document "feed_eps:<norm>"
	// as built even when it holds zero IDs, so an empty featured feed is not
	// re-scanned by the legacy fallback on every listing.
	FeedIndexed bool `json:"feed_indexed,omitempty"`
	// FollowerHashes is the sorted, deduplicated set of hashed account
	// followers for "feed_followers:<norm>" (never raw user IDs, never
	// exposed on any route). Its length is the feed's exact follower count.
	FollowerHashes []string `json:"follower_hashes,omitempty"`
}

func podcastFeedEpisodeIndexKey(norm string) string { return "feed_eps:" + norm }
func podcastFeedFollowersKey(norm string) string    { return "feed_followers:" + norm }

const podcastClipsPerStoryIndex = 12

func (s *Service) getPodcastIndex(ctx context.Context, og *ObjectGraphStore, key string) (podcastIndexDoc, error) {
	canonical, err := podcastCanonical(ogKindPodcastIndex, key)
	if err != nil {
		return podcastIndexDoc{}, err
	}
	obj, err := og.GetObject(ctx, canonical)
	if err != nil {
		if isNotFound(err) {
			return podcastIndexDoc{}, nil
		}
		return podcastIndexDoc{}, err
	}
	if obj.Tombstone {
		return podcastIndexDoc{}, nil
	}
	var d podcastIndexDoc
	if err := json.Unmarshal(obj.Body, &d); err != nil {
		return podcastIndexDoc{}, err
	}
	return d, nil
}

func (s *Service) putPodcastIndex(ctx context.Context, og *ObjectGraphStore, key string, d podcastIndexDoc, now time.Time) error {
	obj, err := podcastObject(ogKindPodcastIndex, key, d, map[string]any{"key": key}, now)
	if err != nil {
		return err
	}
	return og.PutObject(corpusdWriter(ctx), obj)
}

// deletePodcastIndex removes one keyed index document (idempotent: deleting a
// missing key is not an error).
func (s *Service) deletePodcastIndex(ctx context.Context, og *ObjectGraphStore, key string) error {
	canonical, err := podcastCanonical(ogKindPodcastIndex, key)
	if err != nil {
		return err
	}
	return og.DeleteObject(ctx, canonical)
}

// getPodcastIndexDocs reads several keyed index documents in batched key
// queries, keyed by key. A missing or tombstoned document is absent from the
// result.
func (s *Service) getPodcastIndexDocs(ctx context.Context, og *ObjectGraphStore, keys []string) (map[string]podcastIndexDoc, error) {
	out := make(map[string]podcastIndexDoc, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	canonicalToKey := make(map[string]string, len(keys))
	canonicals := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		canonical, err := podcastCanonical(ogKindPodcastIndex, key)
		if err != nil {
			return nil, err
		}
		if _, dup := canonicalToKey[canonical]; dup {
			continue
		}
		canonicalToKey[canonical] = key
		canonicals = append(canonicals, canonical)
	}
	objs, err := og.GetObjects(ctx, canonicals)
	if err != nil {
		return nil, err
	}
	for canonical, obj := range objs {
		if obj.Tombstone {
			continue
		}
		key, ok := canonicalToKey[canonical]
		if !ok {
			continue
		}
		var d podcastIndexDoc
		if err := json.Unmarshal(obj.Body, &d); err != nil {
			return nil, err
		}
		out[key] = d
	}
	return out, nil
}

// NormalizeFeedURL makes two spellings of one feed one key: lower-case scheme
// and host, a trailing dot on the host, a default port, the fragment and a
// trailing slash dropped.
func NormalizeFeedURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if err := checkPodcastURL("feed_url", raw); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", podcastInvalid("feed_url is not a URL")
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	u.Scheme, u.Fragment = strings.ToLower(u.Scheme), ""
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	u.Host = host
	if port != "" {
		u.Host = host + ":" + port
	}
	if u.Path == "/" || len(u.Path) > 1 {
		u.Path = strings.TrimRight(u.Path, "/") // https://host and https://host/ are one feed
	}
	return u.String(), nil
}

func podcastFeedID(norm string) string { return podcastHashID("feed-", norm) }

func (s *Service) getPodcastFeed(ctx context.Context, og *ObjectGraphStore, norm string) (*podcastFeedRow, error) {
	canonical, err := podcastCanonical(ogKindPodcastFeed, podcastFeedID(norm))
	if err != nil {
		return nil, err
	}
	obj, err := og.GetObject(ctx, canonical)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if obj.Tombstone {
		return nil, nil
	}
	var row podcastFeedRow
	if err := json.Unmarshal(obj.Body, &row); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Service) putPodcastFeed(ctx context.Context, og *ObjectGraphStore, row podcastFeedRow, now time.Time) error {
	obj, err := podcastObject(ogKindPodcastFeed, podcastFeedID(row.Norm), row, map[string]any{"norm": row.Norm}, now)
	if err != nil {
		return err
	}
	return og.PutObject(corpusdWriter(ctx), obj)
}

func podcastSet(list []string) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, x := range list {
		out[x] = true
	}
	return out
}

var podcastEmptyIndexLogged sync.Once

// featuredFeedSet is the normalised URLs of the featured feeds, read by key. An
// empty index while feed rows exist is a lost document, not an empty list: it
// fails closed (nothing is public) and says so, once per process.
func (s *Service) featuredFeedSet(ctx context.Context, og *ObjectGraphStore) (map[string]bool, error) {
	meta, err := s.getPodcastIndex(ctx, og, "meta")
	if err != nil {
		return nil, err
	}
	if len(meta.Featured) == 0 {
		if rows, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: ogKindPodcastFeed, OwnerID: podcastOwner, Limit: 1}); err == nil && len(rows) > 0 {
			podcastEmptyIndexLogged.Do(func() {
				log.Printf("corpusd: podcast feeds: feed rows exist but the featured index is empty or missing; nothing is public until the operator lists the feeds again")
			})
		}
	}
	return podcastSet(meta.Featured), nil
}

// PodcastFeedListing is one feed the operator features.
type PodcastFeedListing struct {
	FeedURL string `json:"feed_url"`
	Title   string `json:"title"`
}

// SetPodcastFeedsListed features (or unfeatures) feeds as the operator's own:
// the seed list, or a feed the operator vouches for. An unchanged feed writes
// nothing. It is the only way a feed becomes featured (account reports also
// create non-featured feed rows, see podcast_account_feeds.go).
func (s *Service) SetPodcastFeedsListed(ctx context.Context, feeds []PodcastFeedListing, listed bool) (int, error) {
	if len(feeds) == 0 || len(feeds) > podcastMaxEpisodesPerRequest {
		return 0, podcastInvalid("a request lists 1 to %d feeds", podcastMaxEpisodesPerRequest)
	}
	type checked struct{ url, norm, title string }
	var list []checked
	for i, f := range feeds {
		norm, err := NormalizeFeedURL(f.FeedURL)
		if err != nil {
			return 0, fmt.Errorf("feed %d: %w", i, err)
		}
		title, err := boundField("title", f.Title, podcastMaxTitleBytes)
		if err != nil {
			return 0, fmt.Errorf("feed %d: %w", i, err)
		}
		list = append(list, checked{url: strings.TrimSpace(f.FeedURL), norm: norm, title: title})
	}
	og, err := s.podcastStore()
	if err != nil {
		return 0, err
	}
	s.podcastFeedMu.Lock()
	defer s.podcastFeedMu.Unlock()
	now := time.Now().UTC()
	meta, err := s.getPodcastIndex(ctx, og, "meta")
	if err != nil {
		return 0, err
	}
	featured := podcastSet(meta.Featured)
	metaDirty := false
	for _, f := range list {
		row, err := s.getPodcastFeed(ctx, og, f.norm)
		if err != nil {
			return 0, err
		}
		if row == nil && listed {
			row = &podcastFeedRow{FeedURL: f.url, Norm: f.norm, Title: f.title, FirstSeen: now.Format(time.RFC3339)}
			if err := s.putPodcastFeed(ctx, og, *row, now); err != nil {
				return 0, err
			}
		} else if row != nil && f.title != "" && row.Title != f.title {
			row.Title = f.title
			if err := s.putPodcastFeed(ctx, og, *row, now); err != nil {
				return 0, err
			}
		}
		if listed != featured[f.norm] {
			metaDirty = true
			if listed {
				featured[f.norm] = true
			} else {
				delete(featured, f.norm)
			}
		}
	}
	if len(featured) > podcastMaxFeatured {
		return 0, podcastInvalid("at most %d featured feeds", podcastMaxFeatured)
	}
	if metaDirty {
		meta.Featured = meta.Featured[:0]
		for n := range featured {
			meta.Featured = append(meta.Featured, n)
		}
		sort.Strings(meta.Featured)
		if err := s.putPodcastIndex(ctx, og, "meta", meta, now); err != nil {
			return 0, err
		}
		s.podcastCache.reset()
	}
	return len(list), nil
}

// notePodcastEpisodes tells the feed rows what the worker parsed: the show's
// name and the newest episode (the popular list shows them), and maintains the
// per-feed episode index document "feed_eps:<norm>" holding the feed's newest
// podcastMaxEpisodesPerFeed episode IDs. It runs under podcastFeedMu so two
// concurrent recordings cannot lose an index update.
func (s *Service) notePodcastEpisodes(ctx context.Context, og *ObjectGraphStore, eps []PodcastEpisode, now time.Time) error {
	byFeed := map[string][]PodcastEpisode{}
	allByID := make(map[string]PodcastEpisode, len(eps))
	for _, e := range eps {
		if n, err := NormalizeFeedURL(e.FeedURL); err == nil {
			byFeed[n] = append(byFeed[n], e)
		}
		allByID[e.EpisodeID] = e
	}
	s.podcastFeedMu.Lock()
	defer s.podcastFeedMu.Unlock()
	// Read the existing per-feed episode index docs and the older episodes they
	// name (so a merge keeps them ordered by publish time) in batched reads.
	normList := make([]string, 0, len(byFeed))
	keys := make([]string, 0, len(byFeed))
	for norm := range byFeed {
		normList = append(normList, norm)
		keys = append(keys, podcastFeedEpisodeIndexKey(norm))
	}
	idxDocs, err := s.getPodcastIndexDocs(ctx, og, keys)
	if err != nil {
		return err
	}
	oldIDs := map[string][]string{}
	needIDs := map[string]bool{}
	for _, norm := range normList {
		doc := idxDocs[podcastFeedEpisodeIndexKey(norm)]
		if len(doc.EpisodeIDs) > 0 {
			oldIDs[norm] = doc.EpisodeIDs
			for _, id := range doc.EpisodeIDs {
				if _, cur := allByID[id]; !cur {
					needIDs[id] = true
				}
			}
		}
	}
	oldEps := map[string]PodcastEpisode{}
	if len(needIDs) > 0 {
		canonicals := make([]string, 0, len(needIDs))
		for id := range needIDs {
			if canonical, err := podcastCanonical(ogKindPodcastEpisode, id); err == nil {
				canonicals = append(canonicals, canonical)
			}
		}
		objs, err := og.GetObjects(ctx, canonicals)
		if err != nil {
			return err
		}
		for _, obj := range objs {
			if obj.Tombstone {
				continue
			}
			var ep PodcastEpisode
			if json.Unmarshal(obj.Body, &ep) == nil {
				oldEps[ep.EpisodeID] = ep
			}
		}
	}
	for _, norm := range normList {
		list := byFeed[norm]
		row, err := s.getPodcastFeed(ctx, og, norm)
		if err != nil {
			return err
		}
		if row != nil {
			before := *row
			for _, e := range list {
				row.Show = e.Show
				if e.Published.After(row.LatestPublished) {
					row.LatestPublished, row.LatestTitle = e.Published, e.Title
				}
			}
			if row.Show != before.Show || row.LatestTitle != before.LatestTitle || !row.LatestPublished.Equal(before.LatestPublished) {
				if err := s.putPodcastFeed(ctx, og, *row, now); err != nil {
					return err
				}
			}
		}
		// Maintain the per-feed newest-N episode ID index.
		merged := map[string]PodcastEpisode{}
		for _, e := range list {
			merged[e.EpisodeID] = e
		}
		for _, id := range oldIDs[norm] {
			if _, ok := merged[id]; ok {
				continue
			}
			if ep, ok := oldEps[id]; ok {
				merged[id] = ep
			} else if ep, ok := allByID[id]; ok {
				merged[id] = ep
			}
		}
		next := make([]PodcastEpisode, 0, len(merged))
		for _, ep := range merged {
			next = append(next, ep)
		}
		sort.SliceStable(next, func(i, j int) bool {
			if !next[i].Published.Equal(next[j].Published) {
				return next[i].Published.After(next[j].Published)
			}
			return next[i].EpisodeID < next[j].EpisodeID
		})
		if len(next) > podcastMaxEpisodesPerFeed {
			next = next[:podcastMaxEpisodesPerFeed]
		}
		ids := make([]string, 0, len(next))
		for i := range next {
			ids = append(ids, next[i].EpisodeID)
		}
		prev := idxDocs[podcastFeedEpisodeIndexKey(norm)].EpisodeIDs
		if len(prev) == len(ids) {
			same := true
			for i := range ids {
				if prev[i] != ids[i] {
					same = false
					break
				}
			}
			if same {
				continue
			}
		}
		if err := s.putPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(norm), podcastIndexDoc{EpisodeIDs: ids, FeedIndexed: true}, now); err != nil {
			return err
		}
	}
	return nil
}

// PodcastPopularFeed is one entry of the popular list. The shape is the
// phone's decoder's; subscribers stays 0: popular is featured-only and never
// exposes who follows what (docs/design/podcast-feeds-intake-2026-12-17.md).
type PodcastPopularFeed struct {
	ShowID             string    `json:"show_id"`
	FeedURL            string    `json:"feed_url"`
	Title              string    `json:"title"`
	Subscribers        int       `json:"subscribers"`
	LatestEpisodeTitle string    `json:"latest_episode_title,omitempty"`
	LatestPublished    time.Time `json:"latest_published,omitempty"`
}

// ListPodcastPopular lists the featured feeds the worker has fetched, the one
// with the newest episode first. The title is the show's name as the worker
// parsed it. Read by key: the featured set, then each feed's row.
func (s *Service) ListPodcastPopular(ctx context.Context, limit int) ([]PodcastPopularFeed, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > podcastPopularLimit {
		limit = podcastPopularLimit
	}
	// A public read that costs a key read per featured feed: the 30 s cache,
	// keyed by the limit, answers repeats.
	cacheKey := fmt.Sprintf("popular:%d", limit)
	if v, hit := s.podcastCache.get(cacheKey); hit {
		if cached, ok := v.([]PodcastPopularFeed); ok {
			return append([]PodcastPopularFeed(nil), cached...), nil
		}
	}
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	meta, err := s.getPodcastIndex(ctx, og, "meta")
	if err != nil {
		return nil, err
	}
	canonicalByNorm := make(map[string]string, len(meta.Featured))
	canonicals := make([]string, 0, len(meta.Featured))
	seen := make(map[string]bool, len(meta.Featured))
	for _, norm := range meta.Featured {
		canonical, err := podcastCanonical(ogKindPodcastFeed, podcastFeedID(norm))
		if err != nil {
			return nil, err
		}
		canonicalByNorm[norm] = canonical
		if !seen[canonical] {
			seen[canonical] = true
			canonicals = append(canonicals, canonical)
		}
	}
	objs, err := og.GetObjects(ctx, canonicals)
	if err != nil {
		return nil, err
	}
	var out []PodcastPopularFeed
	for _, norm := range meta.Featured {
		obj, ok := objs[canonicalByNorm[norm]]
		if !ok || obj.Tombstone {
			continue
		}
		var row podcastFeedRow
		if err := json.Unmarshal(obj.Body, &row); err != nil {
			return nil, err
		}
		if row.LatestTitle == "" {
			continue // not fetched and parsed yet
		}
		item := PodcastPopularFeed{ShowID: podcastFeedID(norm), FeedURL: row.FeedURL, Title: row.Show, LatestEpisodeTitle: row.LatestTitle, LatestPublished: row.LatestPublished}
		if item.Title == "" {
			item.Title = row.Title
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LatestPublished.After(out[j].LatestPublished) })
	if len(out) > limit {
		out = out[:limit]
	}
	s.podcastCache.put(cacheKey, append([]PodcastPopularFeed(nil), out...))
	return out, nil
}

// PodcastTranscriptResponse is the reader's transcript (design 4.7).
type PodcastTranscriptResponse struct {
	Episode  PodcastTranscriptEpisode `json:"episode"`
	Source   string                   `json:"source"`
	Verified bool                     `json:"verified"`
	Blocks   []PodcastSegment         `json:"blocks"`
}

// PodcastTranscriptEpisode names the episode a transcript is of.
type PodcastTranscriptEpisode struct {
	Show            string    `json:"show"`
	Title           string    `json:"title"`
	Published       time.Time `json:"published"`
	FeedURL         string    `json:"feed_url"`
	GUID            string    `json:"guid"`
	AudioURL        string    `json:"audio_url"`
	DurationSeconds float64   `json:"duration_seconds"`
}

// GetPodcastTranscriptFor reads an episode's transcript by feed and guid for
// an optional trusted account id (the handler passes X-Authenticated-User; the
// variadic form keeps featured-only callers compiling). A featured feed's
// transcript is readable by any caller; a non-featured feed's only by an
// account whose own subscription snapshot contains that normalized feed URL
// (the private/tokenized feed rule). Nil for no transcript, no access or
// nothing found (404 either way, so a feed's existence is not revealed).
func (s *Service) GetPodcastTranscriptFor(ctx context.Context, feedURL, guid string, userID ...string) (*PodcastTranscriptResponse, error) {
	feedURL, guid = strings.TrimSpace(feedURL), strings.TrimSpace(guid)
	if err := checkPodcastURL("feed", feedURL); err != nil || guid == "" || len(guid) > podcastMaxURLBytes {
		return nil, podcastInvalid("feed and guid are required")
	}
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	ep, err := s.getPodcastEpisode(ctx, og, PodcastEpisodeID(feedURL, guid))
	if err != nil || ep == nil {
		return nil, err
	}
	norm, err := NormalizeFeedURL(ep.FeedURL)
	if err != nil {
		return nil, nil
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, err
	}
	if !featured[norm] {
		uid := ""
		if len(userID) > 0 {
			uid = strings.TrimSpace(userID[0])
		}
		if uid == "" || len(uid) > podcastMaxUserIDBytes {
			return nil, nil
		}
		doc, err := s.getPodcastAccountFeeds(ctx, og, uid)
		if err != nil {
			return nil, err
		}
		allowed := false
		for _, f := range doc.Feeds {
			if f.Norm == norm {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, nil
		}
	}
	tr, err := s.GetPodcastTranscript(ctx, og, ep.EpisodeID)
	if err != nil || tr == nil {
		return nil, err
	}
	return &PodcastTranscriptResponse{
		Episode: PodcastTranscriptEpisode{Show: ep.Show, Title: ep.Title, Published: ep.Published, FeedURL: ep.FeedURL, GUID: ep.GUID, AudioURL: ep.EnclosureURL, DurationSeconds: ep.DurationSeconds},
		Source:  tr.Engine, Verified: true, Blocks: tr.Segments,
	}, nil
}
