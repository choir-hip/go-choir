package platform

// Feeds reported by accounts (docs/design/podcast-feeds-intake-2026-12-17.md,
// Part 2 of docs/design/podcast-clips-2026-11-15.md).
//
// Two different things stay separate:
//   - the operator's featured feeds (the seed list and operator marks) are the
//     only feeds with public reads, clips and popularity;
//   - an account's own subscriptions are a private snapshot: they name feeds
//     the worker may poll and transcribe for that account, nothing public.
//
// Storage (all keyed documents in the existing registered kinds, so no new
// objectgraph kind is needed):
//   - one account snapshot document of kind choir.podcast_index under key
//     "account:"+userID (a full snapshot replaces it; empty deletes it);
//   - one reverse index of kind choir.podcast_index under key "account_feeds":
//     normalized feed URL -> distinct active follower count. Entries at zero
//     are deleted, and a non-featured feed row with zero followers is
//     collected;
//   - one bounded now-playing priority document of kind choir.podcast_index
//     under key "now_playing": (feed, guid, at) hints with a TTL and a global
//     cap, never creating a feed row.
//
// Caps: 50 feeds per account snapshot; 5,000 distinct non-featured account
// feeds platform-wide. The operator's featured cap (1,000) is independent:
// operator seed/feature writes never consult the account cap, and featured
// feeds an account follows do not count against it.
//
// Fairness: episodes of featured and active subscribed feeds are interleaved
// round-robin per feed, with featured feeds guaranteed at least half the batch
// and bounded now-playing hints placed first. One account's feeds cannot starve
// the operator's feeds or another account's feeds.
//
// Privacy: the operator feeds roster names only feed URL, title and class
// ("featured" or "subscribed"), never an account or subscriber count. Public
// popular stays featured-only with subscribers 0. A non-featured feed's
// transcript is readable only by an account whose own snapshot contains that
// normalized feed URL (404 to everyone else, including anonymous callers).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	podcastMaxFeedsPerReport    = 50
	podcastAccountFeedsIndexKey = "account_feeds"
	podcastNowPlayingIndexKey   = "now_playing"
	podcastAccountDocKeyPrefix  = "account:"
	podcastMaxUserIDBytes       = 256
	// podcastMaxNowPlayingHints bounds the priority hints platform-wide; each
	// hint also expires after podcastWantedTTL.
	podcastMaxNowPlayingHints = 500
	podcastWantedTTL          = 6 * time.Hour
)

// podcastMaxAccountFeeds is the global ceiling on distinct non-featured feeds
// accounts subscribe to. It is a variable so a test can lower it; production
// uses 5000. The operator's featured cap (podcastMaxFeatured, 1000) is never
// counted against it.
var podcastMaxAccountFeeds = 5000

// ErrPodcastSignInRequired marks a report with no signed-in account behind it.
var ErrPodcastSignInRequired = errors.New("signing in is required to report subscriptions")

// ErrPodcastAccountFeedLimit marks a report that would add a distinct
// non-featured feed past the platform's account-feed ceiling.
var ErrPodcastAccountFeedLimit = errors.New("the platform holds its limit of account feeds")

// PodcastFeedReport is one reported subscription.
type PodcastFeedReport struct {
	FeedURL string `json:"feed_url"`
	Title   string `json:"title"`
}

// PodcastNowPlaying is the episode a phone is playing.
type PodcastNowPlaying struct {
	FeedURL     string `json:"feed_url"`
	EpisodeGUID string `json:"episode_guid"`
	AudioURL    string `json:"audio_url"`
}

// PodcastFeedsRequest is the phone's report (matches mobile/AutoradioLab
// podcast-model.ts reportBody): a full snapshot of at most 50 feeds and an
// optional now-playing hint.
type PodcastFeedsRequest struct {
	Feeds      []PodcastFeedReport `json:"feeds"`
	NowPlaying *PodcastNowPlaying  `json:"now_playing,omitempty"`
}

// PodcastFeedsResponse is the answer to a report.
type PodcastFeedsResponse struct {
	OK      bool `json:"ok"`
	Feeds   int  `json:"feeds"`
	Skipped int  `json:"skipped"`
}

// podcastAccountFeedEntry is one feed entry in an account's snapshot document.
type podcastAccountFeedEntry struct {
	FeedURL string `json:"feed_url"`
	Norm    string `json:"norm"`
	Title   string `json:"title,omitempty"`
}

// podcastAccountFeedsDoc is one account's full subscription snapshot. It is
// stored by key under choir.podcast_index so the account's identity never
// appears in a scan of feed rows; it is never exposed by any route.
type podcastAccountFeedsDoc struct {
	Feeds []podcastAccountFeedEntry `json:"feeds,omitempty"`
}

// podcastNowPlayingHint is one bounded priority hint: a feed's normalized URL,
// the episode guid, when it was reported, and the internal account that
// reported it (never exposed on any public or operator route, and used only
// for the per-account cap and fair round-robin).
type podcastNowPlayingHint struct {
	Feed   string `json:"feed"`
	GUID   string `json:"guid"`
	At     string `json:"at"`
	UserID string `json:"user_id,omitempty"`
}

// PodcastOperatorFeed is one entry of the worker's feed roster: the operator's
// featured feeds plus the feeds accounts actively subscribe to, deduplicated
// by normalized URL (featured wins). It carries no account identity.
type PodcastOperatorFeed struct {
	FeedURL string `json:"feed_url"`
	Title   string `json:"title"`
	Class   string `json:"class"`
}

func podcastAccountDocKey(userID string) string {
	return podcastAccountDocKeyPrefix + userID
}

// podcastBoundTitle makes a title one clean line of at most podcastMaxTitleBytes
// bytes, on a UTF-8 rune boundary. The phone already cuts titles to 200 bytes,
// but the server never trusts the client's bound.
func podcastBoundTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= podcastMaxTitleBytes {
		return s
	}
	cut := podcastMaxTitleBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

func parsePodcastHintTime(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func pruneNowPlayingHints(in []podcastNowPlayingHint, now time.Time) []podcastNowPlayingHint {
	cutoff := now.Add(-podcastWantedTTL)
	latest := now.Add(5 * time.Minute) // reject far-future stamps; clock skew is small
	var out []podcastNowPlayingHint
	seen := map[string]bool{}
	for _, h := range in {
		if h.Feed == "" || h.GUID == "" {
			continue
		}
		t, err := parsePodcastHintTime(h.At)
		if err != nil || t.Before(cutoff) || t.After(latest) {
			continue
		}
		key := h.Feed + "\x00" + h.GUID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, h)
	}
	return out
}

func addNowPlayingHint(in []podcastNowPlayingHint, userID, feed, guid string, now time.Time) ([]podcastNowPlayingHint, bool) {
	pruned := pruneNowPlayingHints(in, now)
	changed := len(pruned) != len(in)
	stamp := now.UTC().Format(time.RFC3339)
	// At most one active hint per feed: a newer report for the same feed
	// replaces the old episode's hint, and the hint belongs to the latest
	// reporting account.
	out := make([]podcastNowPlayingHint, 0, len(pruned)+1)
	found := false
	for _, h := range pruned {
		if h.Feed == feed {
			if h.GUID == guid {
				found = true
				// Refreshing at most every ten minutes keeps a repeated report
				// from rewriting the index for no change.
				if old, err := parsePodcastHintTime(h.At); err != nil || now.Sub(old) > 10*time.Minute {
					h.At = stamp
					changed = true
				}
				if h.UserID != userID {
					h.UserID = userID
					changed = true
				}
				out = append(out, h)
			} else {
				changed = true // replaced by the same feed's newer hint
			}
			continue
		}
		out = append(out, h)
	}
	if !found {
		out = append(out, podcastNowPlayingHint{Feed: feed, GUID: guid, At: stamp, UserID: userID})
		changed = true
	}
	// At most two active hints per account: evict this account's oldest.
	for {
		count, oldestIdx := 0, -1
		var oldestAt time.Time
		for i, h := range out {
			if h.UserID != userID {
				continue
			}
			count++
			t, _ := parsePodcastHintTime(h.At)
			if oldestIdx == -1 || t.Before(oldestAt) {
				oldestIdx, oldestAt = i, t
			}
		}
		if count <= 2 {
			break
		}
		out = append(out[:oldestIdx], out[oldestIdx+1:]...)
		changed = true
	}
	if len(out) > podcastMaxNowPlayingHints {
		sort.SliceStable(out, func(i, j int) bool {
			ti, _ := parsePodcastHintTime(out[i].At)
			tj, _ := parsePodcastHintTime(out[j].At)
			return ti.Before(tj) // oldest first; drop the front
		})
		out = out[len(out)-podcastMaxNowPlayingHints:]
		changed = true
	}
	return out, changed
}

// podcastFollowerHash is the stable key for one account's membership in a
// feed's follower set: 16 hex chars of sha256("podcast-follower:"+userID). Raw
// account ids are never stored in follower sets or exposed on any route.
func podcastFollowerHash(userID string) string {
	sum := sha256.Sum256([]byte("podcast-follower:" + userID))
	return hex.EncodeToString(sum[:])[:16]
}

func podcastFollowerSet(hashes []string) map[string]bool {
	out := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		if h != "" {
			out[h] = true
		}
	}
	return out
}

func podcastFollowerHashes(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for h := range set {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

func sameStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// purgePodcastAccountFeeds removes an account's podcast subscriptions on
// account purge: the account's hash is removed from each subscribed feed's
// follower set (idempotent: removing an already-absent hash is a no-op), the
// exact follower count is written to account_feeds, feeds no one still follows
// (and the operator has not featured) lose their feed row and per-feed episode
// index, now-playing hints owned by the account are removed, and the account
// snapshot document (which can hold raw/tokenized feed URLs) is deleted.
// Idempotent when the account has no podcast document.
func (s *Service) purgePodcastAccountFeeds(ctx context.Context, og *ObjectGraphStore, userID string) error {
	s.podcastFeedMu.Lock()
	defer s.podcastFeedMu.Unlock()
	now := time.Now().UTC()
	doc, err := s.getPodcastAccountFeeds(ctx, og, userID)
	if err != nil {
		return err
	}
	// Remove now-playing hints owned by the account (also when there is no
	// subscription document: a stray hint is still the account's data).
	npDoc, err := s.getPodcastIndex(ctx, og, podcastNowPlayingIndexKey)
	if err != nil {
		return err
	}
	pruned := pruneNowPlayingHints(npDoc.NowPlaying, now)
	keptHints := make([]podcastNowPlayingHint, 0, len(pruned))
	hintsChanged := len(pruned) != len(npDoc.NowPlaying)
	for _, h := range pruned {
		if h.UserID == userID {
			hintsChanged = true
			continue
		}
		keptHints = append(keptHints, h)
	}
	if hintsChanged {
		if err := s.putPodcastIndex(ctx, og, podcastNowPlayingIndexKey, podcastIndexDoc{NowPlaying: keptHints}, now); err != nil {
			return err
		}
	}
	if len(doc.Feeds) > 0 {
		meta, err := s.getPodcastIndex(ctx, og, "meta")
		if err != nil {
			return err
		}
		featured := podcastSet(meta.Featured)
		indexDoc, err := s.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
		if err != nil {
			return err
		}
		oldCounts := clonePodcastCounts(indexDoc.AccountFeeds)
		h := podcastFollowerHash(userID)
		var norms []string
		seen := map[string]bool{}
		for _, f := range doc.Feeds {
			if f.Norm == "" || seen[f.Norm] {
				continue
			}
			seen[f.Norm] = true
			norms = append(norms, f.Norm)
		}
		sort.Strings(norms)
		keys := make([]string, 0, len(norms))
		for _, norm := range norms {
			keys = append(keys, podcastFeedFollowersKey(norm))
		}
		followerDocs, err := s.getPodcastIndexDocs(ctx, og, keys)
		if err != nil {
			return err
		}
		type followerUpdate struct {
			hashes  []string
			count   int
			changed bool
		}
		updates := make(map[string]followerUpdate, len(norms))
		newCounts := clonePodcastCounts(oldCounts)
		for _, norm := range norms {
			oldHashes := append([]string(nil), followerDocs[podcastFeedFollowersKey(norm)].FollowerHashes...)
			sort.Strings(oldHashes)
			set := podcastFollowerSet(oldHashes)
			delete(set, h)
			hashes := podcastFollowerHashes(set)
			updates[norm] = followerUpdate{hashes: hashes, count: len(hashes), changed: !sameStringSlices(oldHashes, hashes)}
			if len(hashes) > 0 {
				newCounts[norm] = len(hashes)
			} else {
				delete(newCounts, norm)
			}
		}
		// Follower sets first, then exact counts, then feed-row collection, so
		// a crash retry sees the hash already absent and never double-decrements.
		for _, norm := range norms {
			up := updates[norm]
			if !up.changed {
				continue
			}
			key := podcastFeedFollowersKey(norm)
			if len(up.hashes) == 0 {
				if err := s.deletePodcastIndex(ctx, og, key); err != nil {
					return err
				}
			} else if err := s.putPodcastIndex(ctx, og, key, podcastIndexDoc{FollowerHashes: up.hashes}, now); err != nil {
				return err
			}
		}
		if !samePodcastCounts(oldCounts, newCounts) {
			indexDoc.AccountFeeds = newCounts
			if len(newCounts) == 0 {
				indexDoc.AccountFeeds = nil
			}
			if err := s.putPodcastIndex(ctx, og, podcastAccountFeedsIndexKey, indexDoc, now); err != nil {
				return err
			}
		}
		for _, norm := range norms {
			if newCounts[norm] > 0 || featured[norm] {
				continue
			}
			if err := s.deletePodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(norm)); err != nil {
				return err
			}
			row, err := s.getPodcastFeed(ctx, og, norm)
			if err != nil {
				return err
			}
			if row != nil {
				if err := s.deletePodcastFeedRow(ctx, og, norm); err != nil {
					return err
				}
			}
		}
	}
	if err := s.deletePodcastAccountFeeds(ctx, og, userID); err != nil {
		return err
	}
	s.podcastCache.reset()
	return nil
}

func (s *Service) getPodcastAccountFeeds(ctx context.Context, og *ObjectGraphStore, userID string) (podcastAccountFeedsDoc, error) {
	canonical, err := podcastCanonical(ogKindPodcastIndex, podcastAccountDocKey(userID))
	if err != nil {
		return podcastAccountFeedsDoc{}, err
	}
	obj, err := og.GetObject(ctx, canonical)
	if err != nil {
		if isNotFound(err) {
			return podcastAccountFeedsDoc{}, nil
		}
		return podcastAccountFeedsDoc{}, err
	}
	if obj.Tombstone {
		return podcastAccountFeedsDoc{}, nil
	}
	var d podcastAccountFeedsDoc
	if err := json.Unmarshal(obj.Body, &d); err != nil {
		return podcastAccountFeedsDoc{}, err
	}
	return d, nil
}

func (s *Service) putPodcastAccountFeeds(ctx context.Context, og *ObjectGraphStore, userID string, d podcastAccountFeedsDoc, now time.Time) error {
	key := podcastAccountDocKey(userID)
	obj, err := podcastObject(ogKindPodcastIndex, key, d, map[string]any{"key": key}, now)
	if err != nil {
		return err
	}
	return og.PutObject(corpusdWriter(ctx), obj)
}

func (s *Service) deletePodcastAccountFeeds(ctx context.Context, og *ObjectGraphStore, userID string) error {
	canonical, err := podcastCanonical(ogKindPodcastIndex, podcastAccountDocKey(userID))
	if err != nil {
		return err
	}
	return og.DeleteObject(ctx, canonical)
}

func (s *Service) deletePodcastFeedRow(ctx context.Context, og *ObjectGraphStore, norm string) error {
	canonical, err := podcastCanonical(ogKindPodcastFeed, podcastFeedID(norm))
	if err != nil {
		return err
	}
	return og.DeleteObject(ctx, canonical)
}

// podcastFeaturedAndSubscribed returns the operator's featured feed set and the
// active non-featured account-subscribed set, both read by key from their
// index documents. A feed in both is in featured (featured wins).
func (s *Service) podcastFeaturedAndSubscribed(ctx context.Context, og *ObjectGraphStore) (featured, subscribed map[string]bool, err error) {
	featured, err = s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, nil, err
	}
	idx, err := s.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
	if err != nil {
		return nil, nil, err
	}
	subscribed = make(map[string]bool, len(idx.AccountFeeds))
	for norm, count := range idx.AccountFeeds {
		if count > 0 && !featured[norm] {
			subscribed[norm] = true
		}
	}
	return featured, subscribed, nil
}

func clonePodcastCounts(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		if v > 0 {
			out[k] = v
		}
	}
	return out
}

func samePodcastCounts(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// ReportPodcastFeeds replaces one signed-in account's subscription snapshot
// and records an optional bounded now-playing priority hint.
//
// The snapshot is checked whole before anything is written: invalid feed URLs
// and duplicate normalized spellings are skipped, over 50 feeds is refused,
// and the global account-feed cap is checked against the exact post-diff
// counts so a refusal leaves zero new rows and unchanged counts. It never
// touches podcastIndexDoc.Featured: only the operator's SetPodcastFeedsListed
// promotes a feed to featured/public.
func (s *Service) ReportPodcastFeeds(ctx context.Context, userID string, req PodcastFeedsRequest) (*PodcastFeedsResponse, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" || len(userID) > podcastMaxUserIDBytes {
		return nil, ErrPodcastSignInRequired
	}
	if len(req.Feeds) > podcastMaxFeedsPerReport {
		return nil, podcastInvalid("at most %d feeds", podcastMaxFeedsPerReport)
	}
	type acceptedFeed struct {
		url, norm, title string
	}
	var accepted []acceptedFeed
	seen := map[string]bool{}
	skipped := 0
	for _, f := range req.Feeds {
		raw := strings.TrimSpace(f.FeedURL)
		norm, err := NormalizeFeedURL(raw)
		if err != nil {
			skipped++
			continue
		}
		if seen[norm] {
			skipped++
			continue
		}
		seen[norm] = true
		accepted = append(accepted, acceptedFeed{url: raw, norm: norm, title: podcastBoundTitle(f.Title)})
	}

	// now_playing is an optional best-effort hint: a malformed hint (empty
	// guid, invalid/private feed or audio URL, odd port, IP literal,
	// credentials, .local, or a feed the account does not follow and the
	// operator has not featured) is ignored rather than failing the valid
	// subscription snapshot. The server stores no audio URL and never fetches
	// it; only the feed/guid pair can become a bounded priority hint.
	type checkedNowPlaying struct{ norm, guid string }
	var nowPlaying *checkedNowPlaying
	if req.NowPlaying != nil {
		np := req.NowPlaying
		if norm, nerr := NormalizeFeedURL(strings.TrimSpace(np.FeedURL)); nerr == nil {
			if guid, gerr := boundField("episode_guid", np.EpisodeGUID, podcastMaxURLBytes); gerr == nil && guid != "" {
				if aerr := checkPodcastURL("audio_url", strings.TrimSpace(np.AudioURL)); aerr == nil {
					nowPlaying = &checkedNowPlaying{norm: norm, guid: guid}
				}
			}
		}
	}

	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	s.podcastFeedMu.Lock()
	defer s.podcastFeedMu.Unlock()
	now := time.Now().UTC()

	oldDoc, err := s.getPodcastAccountFeeds(ctx, og, userID)
	if err != nil {
		return nil, err
	}
	oldByNorm := make(map[string]podcastAccountFeedEntry, len(oldDoc.Feeds))
	for _, f := range oldDoc.Feeds {
		if f.Norm != "" {
			oldByNorm[f.Norm] = f
		}
	}
	added := map[string]bool{}
	removed := map[string]bool{}
	newNormSet := make(map[string]bool, len(accepted))
	for _, f := range accepted {
		newNormSet[f.norm] = true
		if _, ok := oldByNorm[f.norm]; !ok {
			added[f.norm] = true
		}
	}
	for norm := range oldByNorm {
		if !newNormSet[norm] {
			removed[norm] = true
		}
	}
	accountChanged := len(added) > 0 || len(removed) > 0
	if !accountChanged {
		for _, f := range accepted {
			old := oldByNorm[f.norm]
			if old.FeedURL != f.url || old.Title != f.title {
				accountChanged = true
				break
			}
		}
	}

	meta, err := s.getPodcastIndex(ctx, og, "meta")
	if err != nil {
		return nil, err
	}
	featured := podcastSet(meta.Featured)
	indexDoc, err := s.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
	if err != nil {
		return nil, err
	}
	oldCounts := clonePodcastCounts(indexDoc.AccountFeeds)
	// Follower sets are the source of truth for exact counts: hashes are
	// idempotent under crash retries (adding an already-present hash is a
	// no-op; removing an already-absent hash is a no-op).
	changedList := make([]string, 0, len(added)+len(removed))
	for norm := range added {
		changedList = append(changedList, norm)
	}
	for norm := range removed {
		if !added[norm] {
			changedList = append(changedList, norm)
		}
	}
	sort.Strings(changedList)
	followerKeys := make([]string, 0, len(changedList))
	for _, norm := range changedList {
		followerKeys = append(followerKeys, podcastFeedFollowersKey(norm))
	}
	followerDocs, err := s.getPodcastIndexDocs(ctx, og, followerKeys)
	if err != nil {
		return nil, err
	}
	type followerUpdate struct {
		hashes  []string
		count   int
		changed bool
	}
	updates := make(map[string]followerUpdate, len(changedList))
	newCounts := clonePodcastCounts(oldCounts)
	h := podcastFollowerHash(userID)
	for _, norm := range changedList {
		oldHashes := append([]string(nil), followerDocs[podcastFeedFollowersKey(norm)].FollowerHashes...)
		sort.Strings(oldHashes)
		set := podcastFollowerSet(oldHashes)
		if added[norm] {
			set[h] = true
		}
		if removed[norm] {
			delete(set, h)
		}
		hashes := podcastFollowerHashes(set)
		updates[norm] = followerUpdate{hashes: hashes, count: len(hashes), changed: !sameStringSlices(oldHashes, hashes)}
		if len(hashes) > 0 {
			newCounts[norm] = len(hashes)
		} else {
			delete(newCounts, norm)
		}
	}
	// Check the global account-feed cap BEFORE any write. Only distinct
	// non-featured feeds count; the operator's featured cap is untouched.
	nonFeatured := 0
	for norm, count := range newCounts {
		if count > 0 && !featured[norm] {
			nonFeatured++
		}
	}
	if nonFeatured > podcastMaxAccountFeeds {
		return nil, ErrPodcastAccountFeedLimit
	}

	// Read and compute the optional now-playing priority change before writing
	// so an ineligible hint costs nothing (and never creates a feed row).
	var npHints []podcastNowPlayingHint
	npChanged := false
	if nowPlaying != nil && (newNormSet[nowPlaying.norm] || featured[nowPlaying.norm]) {
		npDoc, err := s.getPodcastIndex(ctx, og, podcastNowPlayingIndexKey)
		if err != nil {
			return nil, err
		}
		npHints, npChanged = addNowPlayingHint(npDoc.NowPlaying, userID, nowPlaying.norm, nowPlaying.guid, now)
	}

	wrote := false

	// Feed rows: create/update non-featured account feeds; never rewrite a
	// featured row's title from an account report.
	for _, f := range accepted {
		row, err := s.getPodcastFeed(ctx, og, f.norm)
		if err != nil {
			return nil, err
		}
		if row == nil {
			row = &podcastFeedRow{FeedURL: f.url, Norm: f.norm, Title: f.title, FirstSeen: now.Format(time.RFC3339)}
			if err := s.putPodcastFeed(ctx, og, *row, now); err != nil {
				return nil, err
			}
			wrote = true
		} else if !featured[f.norm] && row.Title == "" && f.title != "" {
			row.Title = f.title
			if err := s.putPodcastFeed(ctx, og, *row, now); err != nil {
				return nil, err
			}
			wrote = true
		}
	}
	// Follower sets are written BEFORE the reverse-index counts, and both
	// before the account snapshot: a crash retry sees each hash already
	// present or already absent, so counts are never double-counted or
	// double-decremented and another account's feed is never collected.
	for _, norm := range changedList {
		up := updates[norm]
		if !up.changed {
			continue
		}
		key := podcastFeedFollowersKey(norm)
		if len(up.hashes) == 0 {
			if err := s.deletePodcastIndex(ctx, og, key); err != nil {
				return nil, err
			}
		} else if err := s.putPodcastIndex(ctx, og, key, podcastIndexDoc{FollowerHashes: up.hashes}, now); err != nil {
			return nil, err
		}
		wrote = true
	}
	// The reverse index is written BEFORE the account snapshot: if the process
	// dies between the two writes, a crash retry recomputes the exact count
	// from the idempotent follower set rather than double-decrementing.
	if !samePodcastCounts(oldCounts, newCounts) {
		indexDoc.AccountFeeds = newCounts
		if len(newCounts) == 0 {
			indexDoc.AccountFeeds = nil
		}
		if err := s.putPodcastIndex(ctx, og, podcastAccountFeedsIndexKey, indexDoc, now); err != nil {
			return nil, err
		}
		wrote = true
	}
	// Collect feed rows (and their per-feed episode indexes) whose last follower
	// left and which the operator has not featured.
	for norm := range removed {
		if featured[norm] {
			continue
		}
		if newCounts[norm] > 0 {
			continue
		}
		row, err := s.getPodcastFeed(ctx, og, norm)
		if err != nil {
			return nil, err
		}
		if row != nil {
			if err := s.deletePodcastFeedRow(ctx, og, norm); err != nil {
				return nil, err
			}
			wrote = true
		}
		if err := s.deletePodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(norm)); err != nil {
			return nil, err
		}
	}
	// The account's snapshot document is replaced whole; an empty snapshot
	// removes the document (no dead row to collect).
	if accountChanged {
		if len(accepted) == 0 {
			if len(oldDoc.Feeds) > 0 {
				if err := s.deletePodcastAccountFeeds(ctx, og, userID); err != nil {
					return nil, err
				}
				wrote = true
			}
		} else {
			doc := podcastAccountFeedsDoc{Feeds: make([]podcastAccountFeedEntry, 0, len(accepted))}
			for _, f := range accepted {
				doc.Feeds = append(doc.Feeds, podcastAccountFeedEntry{FeedURL: f.url, Norm: f.norm, Title: f.title})
			}
			if err := s.putPodcastAccountFeeds(ctx, og, userID, doc, now); err != nil {
				return nil, err
			}
			wrote = true
		}
	}
	if npChanged {
		npDoc := podcastIndexDoc{NowPlaying: npHints}
		if err := s.putPodcastIndex(ctx, og, podcastNowPlayingIndexKey, npDoc, now); err != nil {
			return nil, err
		}
		wrote = true
	}
	if wrote {
		s.podcastCache.reset()
	}
	return &PodcastFeedsResponse{OK: true, Feeds: len(accepted), Skipped: skipped}, nil
}

// podcastOperatorFeedsMaxPageBytes bounds the encoded JSON size of one roster
// page (including Go's escaping of '&', '<' and '>' in URLs) well below the
// proxy's 4 MiB response cap.
const podcastOperatorFeedsMaxPageBytes = 1536 << 10

const (
	podcastOperatorFeedsDefaultLimit = 200
	podcastOperatorFeedsMaxLimit     = 500
)

// ListPodcastOperatorFeeds is the worker's full feed roster: operator-featured
// feeds first (class "featured"), then active account-subscribed feeds (class
// "subscribed"), deduplicated by normalized URL with featured winning. It
// never names an account, a subscriber identity or a count. It pages through
// the single account_feeds index document and meta featured set; no per-feed
// sequential reads.
func (s *Service) ListPodcastOperatorFeeds(ctx context.Context) ([]PodcastOperatorFeed, error) {
	out := []PodcastOperatorFeed{}
	offset := 0
	for {
		page, next, hasMore, err := s.ListPodcastOperatorFeedsPage(ctx, podcastOperatorFeedsMaxLimit, offset)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if !hasMore || len(page) == 0 || next <= offset {
			break
		}
		offset = next
	}
	return out, nil
}

// ListPodcastOperatorFeedsPage returns one page of the roster, reading the
// single meta and account_feeds index documents and then batch-reading only
// the page's feed rows (one query, not one read per feed). It returns the page,
// the next offset and whether more entries remain.
func (s *Service) ListPodcastOperatorFeedsPage(ctx context.Context, limit, offset int) ([]PodcastOperatorFeed, int, bool, error) {
	if limit <= 0 {
		limit = podcastOperatorFeedsDefaultLimit
	}
	if limit > podcastOperatorFeedsMaxLimit {
		limit = podcastOperatorFeedsMaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	og, err := s.podcastStore()
	if err != nil {
		return nil, offset, false, err
	}
	meta, err := s.getPodcastIndex(ctx, og, "meta")
	if err != nil {
		return nil, offset, false, err
	}
	indexDoc, err := s.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
	if err != nil {
		return nil, offset, false, err
	}
	type rosterEntry struct{ norm, class string }
	entries := make([]rosterEntry, 0, len(meta.Featured)+len(indexDoc.AccountFeeds))
	seen := make(map[string]bool, len(meta.Featured))
	featured := append([]string(nil), meta.Featured...)
	sort.Strings(featured)
	for _, norm := range featured {
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		entries = append(entries, rosterEntry{norm: norm, class: "featured"})
	}
	var subscribed []string
	for norm, count := range indexDoc.AccountFeeds {
		if count > 0 && !seen[norm] {
			subscribed = append(subscribed, norm)
		}
	}
	sort.Strings(subscribed)
	for _, norm := range subscribed {
		entries = append(entries, rosterEntry{norm: norm, class: "subscribed"})
	}
	total := len(entries)
	if offset >= total {
		return []PodcastOperatorFeed{}, offset, false, nil
	}
	end := min(offset+limit, total)
	pageEntries := entries[offset:end]
	// Batch read the page's feed rows by key (chunked in GetObjects).
	canonicals := make([]string, 0, len(pageEntries))
	for _, e := range pageEntries {
		canonical, err := podcastCanonical(ogKindPodcastFeed, podcastFeedID(e.norm))
		if err != nil {
			return nil, offset, false, err
		}
		canonicals = append(canonicals, canonical)
	}
	rows := map[string]podcastFeedRow{}
	if len(canonicals) > 0 {
		objs, err := og.GetObjects(ctx, canonicals)
		if err != nil {
			return nil, offset, false, err
		}
		for _, obj := range objs {
			if obj.Tombstone {
				continue
			}
			var row podcastFeedRow
			if json.Unmarshal(obj.Body, &row) == nil {
				rows[row.Norm] = row
			}
		}
	}
	out := make([]PodcastOperatorFeed, 0, len(pageEntries))
	usedBytes := 0
	for _, e := range pageEntries {
		url, title := e.norm, e.norm
		if row, ok := rows[e.norm]; ok {
			if row.FeedURL != "" {
				url = row.FeedURL
			}
			switch {
			case row.Show != "":
				title = row.Show
			case row.Title != "":
				title = row.Title
			}
		}
		item := PodcastOperatorFeed{FeedURL: url, Title: title, Class: e.class}
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, offset, false, err
		}
		// Always admit at least one entry so pagination makes progress.
		if len(out) > 0 && usedBytes+len(raw)+1 > podcastOperatorFeedsMaxPageBytes {
			break
		}
		out = append(out, item)
		usedBytes += len(raw) + 1
	}
	nextOffset := offset + len(out)
	return out, nextOffset, nextOffset < total, nil
}
