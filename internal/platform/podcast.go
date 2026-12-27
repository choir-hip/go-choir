package platform

// Podcast clips in the Autopaper object graph (docs/design/podcast-clips-2026-11-15.md).
//
// Three kinds, all written by corpusd's podcast service and nobody else
// (residual R1: a desk should be the custodian): choir.podcast_episode (a
// feed item's metadata), choir.podcast_transcript (one per episode: timed
// segments, never words) and choir.podcast_clip (a time range of an episode
// that sources a paper story). Audio is never stored: a clip names the
// publisher's own enclosure URL, which the phone streams.
//
// The write routes are operator-only (the proxy gate) and the public read
// route serves clips alone: a short quote, never the transcript.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

const (
	ogKindPodcastEpisode    = objectgraph.ObjectKind("choir.podcast_episode")
	ogKindPodcastTranscript = objectgraph.ObjectKind("choir.podcast_transcript")
	ogKindPodcastClip       = objectgraph.ObjectKind("choir.podcast_clip")

	// podcastOwner owns the rows: they are public-corpus data of the
	// platform, not of a user.
	podcastOwner = "platform"

	podcastMaxEpisodesPerRequest   = 200
	podcastMaxNotesBytes           = 2000
	podcastMaxURLBytes             = 2048
	podcastMaxFieldBytes           = 300
	podcastMaxSegments             = 40000
	podcastMaxSegmentBytes         = 2000
	podcastMaxClipsPerRequest      = 200
	podcastMaxClipPrunesPerRequest = 200
	podcastClipMinSeconds          = 5.0
	podcastClipMaxSeconds          = 900.0
	podcastQuoteMaxRunes           = 280
	// podcastClipsPerStory is how many clips one story shows.
	podcastClipsPerStory = 6
	podcastEpisodeScan   = 10000
	podcastMaxFuture     = 24 * time.Hour
	podcastSkipLogMax    = 5
)

// Variables so tests can shrink batch and scan bounds cleanly.
var (
	// podcastFrontBatchSize is how many publication metadata rows each
	// frontPublicationBatch query reads.
	podcastFrontBatchSize = 500
	// podcastRecentFrontScanMax caps publication metadata rows scanned while
	// locating stories inside the requested window (>7 days at ~650/day).
	podcastRecentFrontScanMax = 5000
)

// PodcastEpisodeIn is one feed item as the operator's worker reports it.
type PodcastEpisodeIn struct {
	FeedURL         string  `json:"feed_url"`
	GUID            string  `json:"guid"`
	Show            string  `json:"show"`
	Title           string  `json:"title"`
	Published       string  `json:"published"`
	DurationSeconds float64 `json:"duration_seconds"`
	EnclosureURL    string  `json:"enclosure_url"`
	Notes           string  `json:"notes,omitempty"`
}

// PodcastEpisode is a stored episode.
type PodcastEpisode struct {
	EpisodeID       string    `json:"episode_id"`
	FeedURL         string    `json:"feed_url"`
	GUID            string    `json:"guid"`
	Show            string    `json:"show"`
	Title           string    `json:"title"`
	Published       time.Time `json:"published"`
	DurationSeconds float64   `json:"duration_seconds"`
	EnclosureURL    string    `json:"enclosure_url"`
	Notes           string    `json:"notes,omitempty"`
	HasTranscript   bool      `json:"has_transcript"`
	// StableFile is whether the worker saw the publisher serve one file
	// across the transcription; nil when it did not check. Clips of a stable
	// file are shown first (an ad-stitched file may not line up).
	StableFile *bool `json:"stable_file,omitempty"`
}

// PodcastSegment is one sentence or pause bounded stretch of a transcript.
type PodcastSegment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// PodcastTranscript is a stored transcript.
type PodcastTranscript struct {
	EpisodeID    string  `json:"episode_id"`
	Engine       string  `json:"engine"`
	AudioSeconds float64 `json:"audio_seconds"`
	// FileSeconds is the length of the whole file as it was downloaded, when
	// the worker measured it. A publisher that stitches ads in serves another
	// file on the next download, so this, not the feed's duration, is the
	// length a clip's time is valid for.
	FileSeconds float64 `json:"file_seconds,omitempty"`
	StableFile  *bool   `json:"stable_file,omitempty"`
	// Replace overwrites an existing transcript even when it covers at least as
	// much audio; without it a transcript is replaced only by one that covers
	// more audio than it does.
	Replace bool `json:"replace,omitempty"`
	// Partial is set by the service, never believed from the request: the
	// transcript covers less of the file than the file holds (a worker that
	// transcribes only the first minutes). A partial transcript is stored and
	// its episode counts as transcribed; clips from it lie inside the part
	// that was covered, and a longer transcript replaces it.
	Partial  bool             `json:"partial,omitempty"`
	Segments []PodcastSegment `json:"segments"`
}

// PodcastClipPruneIn is one permanently dead clip an operator's liveness pass
// asks to retire. StatusCode must be 404 or 410: a transient refusal (403, 429,
// 5xx, timeout) can never prune a live clip.
type PodcastClipPruneIn struct {
	ClipID     string `json:"clip_id"`
	StatusCode int    `json:"status_code"`
}

// PodcastClipIn is one clip an operator, or the match job, proposes.
type PodcastClipIn struct {
	StoryRoute string  `json:"story_route"`
	EpisodeID  string  `json:"episode_id"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
	Quote      string  `json:"quote"`
	Support    float64 `json:"support"`
	// Fingerprint lets a listener's player find the clip again in a file the
	// publisher served differently (docs/reference/PODCAST-CLIP-FINGERPRINT.md).
	// Optional: a clip without one is valid and is not relocatable.
	Fingerprint *podcastfp.ClipRecord `json:"fingerprint,omitempty"`
}

// podcastClipRow is a stored clip.
type podcastClipRow struct {
	ClipID       string                `json:"clip_id"`
	StoryRoute   string                `json:"story_route"`
	StoryVersion int                   `json:"story_version"`
	StoryTitle   string                `json:"story_title"`
	EpisodeID    string                `json:"episode_id"`
	Start        float64               `json:"start"`
	End          float64               `json:"end"`
	Quote        string                `json:"quote"`
	Support      float64               `json:"support"`
	MatchedAt    string                `json:"matched_at"`
	Fingerprint  *podcastfp.ClipRecord `json:"fingerprint,omitempty"`
}

// PodcastClipStory is the story a clip is for.
type PodcastClipStory struct {
	Route   string `json:"route"`
	Version int    `json:"version"`
	Title   string `json:"title"`
}

// PodcastClip is the public shape of a clip (design 4.1).
type PodcastClip struct {
	ClipID          string           `json:"clip_id"`
	Story           PodcastClipStory `json:"story"`
	Show            string           `json:"show"`
	EpisodeTitle    string           `json:"episode_title"`
	EpisodeGUID     string           `json:"episode_guid"`
	FeedURL         string           `json:"feed_url"`
	Published       time.Time        `json:"published"`
	AudioURL        string           `json:"audio_url"`
	DurationSeconds float64          `json:"duration_seconds"`
	Start           float64          `json:"start"`
	End             float64          `json:"end"`
	Quote           string           `json:"quote"`
	Support         float64          `json:"support"`
	// Fingerprint is the clip's relocation fingerprint, when the worker
	// made one (additive: older clips have none).
	Fingerprint *podcastfp.ClipRecord `json:"fingerprint,omitempty"`
}

// PodcastClipsResponse is the public route's answer.
type PodcastClipsResponse struct {
	GeneratedAt time.Time     `json:"generated_at"`
	Clips       []PodcastClip `json:"clips"`
}

// ErrPodcastInvalid marks a request the podcast service refuses as malformed.
var ErrPodcastInvalid = errors.New("invalid podcast request")

func podcastInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrPodcastInvalid, fmt.Sprintf(format, args...))
}

func podcastHashID(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return prefix + hex.EncodeToString(sum[:])[:24]
}

// PodcastEpisodeID is an episode's id from its feed and guid.
func PodcastEpisodeID(feedURL, guid string) string {
	if norm, err := NormalizeFeedURL(feedURL); err == nil {
		feedURL = norm // two spellings of one feed are one feed
	}
	return podcastHashID("ep-", feedURL+"\x00"+guid)
}

func podcastClipID(route, episodeID string, start float64) string {
	return podcastHashID("clip-", fmt.Sprintf("%s\x00%s\x00%d", route, episodeID, int(math.Round(start))))
}

func podcastCanonical(kind objectgraph.ObjectKind, id string) (string, error) {
	return objectgraph.BuildCanonicalID(kind, podcastOwner, objectgraph.StableSuffixFromKey(id))
}

func isNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || errors.Is(err, objectgraph.ErrNotFound)
}

func podcastObject(kind objectgraph.ObjectKind, id string, body any, metadata map[string]any, now time.Time) (objectgraph.Object, error) {
	canonical, err := podcastCanonical(kind, id)
	if err != nil {
		return objectgraph.Object{}, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return objectgraph.Object{}, err
	}
	meta, err := objectgraph.NormalizeMetadata(metadata)
	if err != nil {
		return objectgraph.Object{}, err
	}
	return objectgraph.Object{
		CanonicalID: canonical, ObjectKind: kind, OwnerID: podcastOwner,
		ContentHash: objectgraph.ContentHash(kind, raw, meta), Body: raw, Metadata: meta,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

// checkPodcastURL admits an http or https URL with no credentials, on a named
// public-looking host: no IP literal, no localhost, no .local, .internal or
// .localhost name, no single-label name, and no port but 80 and 443. The
// service stores URLs and never fetches them, but the operator's worker does
// (review 1 of 2026-11-16, B1); the worker's dialer is the real guard and this
// is the first one.
func checkPodcastURL(name, raw string) error {
	if raw == "" || len(raw) > podcastMaxURLBytes {
		return podcastInvalid("%s is empty or over %d bytes", name, podcastMaxURLBytes)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return podcastInvalid("%s is not an http or https URL without credentials", name)
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return podcastInvalid("%s: only ports 80 and 443 are admitted", name)
	}
	if net.ParseIP(host) != nil {
		return podcastInvalid("%s: a host named by an address is not admitted", name)
	}
	if !strings.Contains(host, ".") || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".localdomain") || strings.HasSuffix(host, ".home.arpa") {
		return podcastInvalid("%s: that host name is not admitted", name)
	}
	return nil
}

func boundField(name, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if !utf8.ValidString(v) || strings.ContainsAny(v, "\x00\r\n") {
		return "", podcastInvalid("%s is not one clean line", name)
	}
	if len(v) > max {
		return "", podcastInvalid("%s is over %d bytes", name, max)
	}
	return v, nil
}

func finiteSeconds(name string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 24*3600 {
		return podcastInvalid("%s is not a time within a day", name)
	}
	return nil
}

func (s *Service) podcastStore() (*ObjectGraphStore, error) {
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	return og, nil
}

func (s *Service) getPodcastEpisode(ctx context.Context, og *ObjectGraphStore, id string) (*PodcastEpisode, error) {
	canonical, err := podcastCanonical(ogKindPodcastEpisode, id)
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
	var ep PodcastEpisode
	if err := json.Unmarshal(obj.Body, &ep); err != nil {
		return nil, fmt.Errorf("podcast episode %s: %w", id, err)
	}
	return &ep, nil
}

func (s *Service) putPodcastEpisode(ctx context.Context, og *ObjectGraphStore, ep PodcastEpisode, now time.Time) error {
	feedNorm, err := NormalizeFeedURL(ep.FeedURL)
	if err != nil {
		feedNorm = ep.FeedURL
	}
	obj, err := podcastObject(ogKindPodcastEpisode, ep.EpisodeID, ep, map[string]any{
		"published": ep.Published.UTC().Format(time.RFC3339), "has_transcript": ep.HasTranscript, "feed_norm": feedNorm,
	}, now)
	if err != nil {
		return err
	}
	return og.PutObject(corpusdWriter(ctx), obj)
}

// RecordPodcastEpisodes upserts feed items. It returns how many it took and
// how many were new. A request is checked whole before anything is written.
func (s *Service) RecordPodcastEpisodes(ctx context.Context, in []PodcastEpisodeIn) (recorded, fresh, skipped int, err error) {
	if len(in) == 0 || len(in) > podcastMaxEpisodesPerRequest {
		return 0, 0, 0, podcastInvalid("a request carries 1 to %d episodes", podcastMaxEpisodesPerRequest)
	}
	og, err := s.podcastStore()
	if err != nil {
		return 0, 0, 0, err
	}
	featured, subscribed, err := s.podcastFeaturedAndSubscribed(ctx, og)
	if err != nil {
		return 0, 0, 0, err
	}
	// One bad item must not cost the rest of the request: an invalid item, or
	// one of a feed that is neither featured nor actively subscribed, is skipped
	// and logged (the first few only), and the rest are recorded. Only a
	// malformed envelope is refused.
	var checked []PodcastEpisode
	for i, e := range in {
		ep, err := checkPodcastEpisode(e)
		if err == nil {
			if n, nerr := NormalizeFeedURL(ep.FeedURL); nerr != nil || (!featured[n] && !subscribed[n]) {
				err = podcastInvalid("the feed is not a featured or subscribed feed")
			}
		}
		if err != nil {
			skipped++
			if skipped <= podcastSkipLogMax {
				log.Printf("corpusd: podcast episodes: item %d skipped: %v", i, err)
			}
			continue
		}
		checked = append(checked, ep)
	}
	if skipped > podcastSkipLogMax {
		log.Printf("corpusd: podcast episodes: %d items skipped in all", skipped)
	}
	now := time.Now().UTC()
	for _, ep := range checked {
		prev, err := s.getPodcastEpisode(ctx, og, ep.EpisodeID)
		if err != nil {
			return recorded, fresh, skipped, err
		}
		if prev == nil {
			fresh++
		} else {
			// A re-poll never forgets that a transcript exists.
			ep.HasTranscript = prev.HasTranscript
			ep.StableFile = prev.StableFile
			if prev.HasTranscript || ep.DurationSeconds == 0 {
				// The length measured on the transcribed file stands over
				// whatever the feed says now.
				ep.DurationSeconds = prev.DurationSeconds
			}
		}
		// A repeat poll of an unchanged item writes nothing.
		if prev == nil || !sameEpisode(*prev, ep) {
			if err := s.putPodcastEpisode(ctx, og, ep, now); err != nil {
				return recorded, fresh, skipped, err
			}
		}
		recorded++
	}
	if err := s.notePodcastEpisodes(ctx, og, checked, now); err != nil {
		return recorded, fresh, skipped, err
	}
	s.podcastCache.reset()
	return recorded, fresh, skipped, nil
}

// sameEpisode reports whether two rows hold the same facts.
func sameEpisode(a, b PodcastEpisode) bool {
	return a.EpisodeID == b.EpisodeID && a.FeedURL == b.FeedURL && a.GUID == b.GUID && a.Show == b.Show && a.Title == b.Title &&
		a.Published.Equal(b.Published) && a.DurationSeconds == b.DurationSeconds && a.EnclosureURL == b.EnclosureURL && a.Notes == b.Notes &&
		a.HasTranscript == b.HasTranscript && ((a.StableFile == nil) == (b.StableFile == nil)) && (a.StableFile == nil || *a.StableFile == *b.StableFile)
}

func checkPodcastEpisode(e PodcastEpisodeIn) (PodcastEpisode, error) {
	var ep PodcastEpisode
	var err error
	if err = checkPodcastURL("feed_url", strings.TrimSpace(e.FeedURL)); err != nil {
		return ep, err
	}
	if err = checkPodcastURL("enclosure_url", strings.TrimSpace(e.EnclosureURL)); err != nil {
		return ep, err
	}
	ep.FeedURL, ep.EnclosureURL = strings.TrimSpace(e.FeedURL), strings.TrimSpace(e.EnclosureURL)
	if ep.GUID, err = boundField("guid", e.GUID, podcastMaxURLBytes); err != nil {
		return ep, err
	}
	if ep.GUID == "" {
		return ep, podcastInvalid("guid is required")
	}
	if ep.Show, err = boundField("show", e.Show, podcastMaxFieldBytes); err != nil {
		return ep, err
	}
	if ep.Title, err = boundField("title", e.Title, podcastMaxFieldBytes); err != nil {
		return ep, err
	}
	if ep.Show == "" || ep.Title == "" {
		return ep, podcastInvalid("show and title are required")
	}
	if ep.Published, err = time.Parse(time.RFC3339, strings.TrimSpace(e.Published)); err != nil {
		return ep, podcastInvalid("published is not RFC 3339")
	}
	ep.Published = ep.Published.UTC()
	if ep.Published.After(time.Now().Add(podcastMaxFuture)) {
		return ep, podcastInvalid("published is more than %s in the future", podcastMaxFuture)
	}
	if err = finiteSeconds("duration_seconds", e.DurationSeconds); err != nil {
		return ep, err
	}
	ep.DurationSeconds = e.DurationSeconds
	notes := strings.TrimSpace(e.Notes)
	if len(notes) > podcastMaxNotesBytes {
		cut := podcastMaxNotesBytes
		for cut > 0 && !utf8.RuneStart(notes[cut]) {
			cut--
		}
		notes = notes[:cut]
	}
	if !utf8.ValidString(notes) {
		return ep, podcastInvalid("notes are not valid UTF-8")
	}
	ep.Notes = notes
	ep.EpisodeID = PodcastEpisodeID(ep.FeedURL, ep.GUID)
	return ep, nil
}

// podcastEpisodeFetchBudget bounds how many indexed episode IDs one listing
// reads by key when many feeds have empty queues for needTranscript. Initial
// per-feed candidates are fetched in one batched read; further candidates are
// fetched lazily per feed until this budget is reached (logged, not silent).
const (
	podcastEpisodeInitialPerFeed = 3
	podcastEpisodeFetchBudget    = 60000
	// podcastEpisodeClaimTTL bounds how long an in-memory worker lease holds an
	// episode out of other workers' need=transcript listings. If a worker dies
	// mid-episode, its lease expires automatically and another worker picks it up.
	podcastEpisodeClaimTTL = 20 * time.Minute
	podcastMaxClaimPerCall = 50
)

var (
	podcastWorkerIDRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	podcastEpisodeIDRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	podcastClipIDRe    = regexp.MustCompile(`^clip-[0-9a-f]{12,64}$`)
)

type podcastEpisodeClaim struct {
	WorkerID  string
	ExpiresAt time.Time
}

func (s *Service) podcastNow() time.Time {
	if s.podcastClaimClock != nil {
		return s.podcastClaimClock().UTC()
	}
	return time.Now().UTC()
}

// renewPodcastClaims extends active leases owned by workerID (or re-establishes
// leases for unclaimed episodes, e.g. after a corpusd restart) without ever
// stealing an active lease held by another worker.
func (s *Service) renewPodcastClaims(workerID string, episodeIDs []string) {
	if workerID == "" || len(episodeIDs) == 0 {
		return
	}
	s.podcastClaimMu.Lock()
	defer s.podcastClaimMu.Unlock()
	now := s.podcastNow()
	if s.podcastClaims == nil {
		s.podcastClaims = map[string]podcastEpisodeClaim{}
	} else {
		for id, c := range s.podcastClaims {
			if !c.ExpiresAt.After(now) {
				delete(s.podcastClaims, id)
			}
		}
	}
	exp := now.Add(podcastEpisodeClaimTTL)
	for _, id := range episodeIDs {
		if existing, busy := s.podcastClaims[id]; busy && existing.WorkerID != workerID {
			continue
		}
		s.podcastClaims[id] = podcastEpisodeClaim{WorkerID: workerID, ExpiresAt: exp}
	}
}

// snapshotPodcastClaims returns the set of episode IDs currently leased by any
// worker, pruning expired entries under podcastClaimMu.
func (s *Service) snapshotPodcastClaims(now time.Time) map[string]bool {
	s.podcastClaimMu.Lock()
	defer s.podcastClaimMu.Unlock()
	if len(s.podcastClaims) == 0 {
		return nil
	}
	live := make(map[string]bool, len(s.podcastClaims))
	for id, c := range s.podcastClaims {
		if !c.ExpiresAt.After(now) {
			delete(s.podcastClaims, id)
			continue
		}
		live[id] = true
	}
	return live
}

// claimPodcastEpisodes atomically leases up to claimCount unclaimed episodes
// from candidates for workerID under podcastClaimMu, returning only the leased
// episodes. Concurrent workers racing on overlapping snapshots never receive
// the same episode.
func (s *Service) claimPodcastEpisodes(workerID string, claimCount int, candidates []PodcastEpisode) []PodcastEpisode {
	if workerID == "" || claimCount <= 0 || len(candidates) == 0 {
		return nil
	}
	s.podcastClaimMu.Lock()
	defer s.podcastClaimMu.Unlock()
	now := s.podcastNow()
	if s.podcastClaims == nil {
		s.podcastClaims = map[string]podcastEpisodeClaim{}
	} else {
		for id, c := range s.podcastClaims {
			if !c.ExpiresAt.After(now) {
				delete(s.podcastClaims, id)
			}
		}
	}
	exp := now.Add(podcastEpisodeClaimTTL)
	claimed := make([]PodcastEpisode, 0, min(claimCount, len(candidates)))
	for _, ep := range candidates {
		if len(claimed) >= claimCount {
			break
		}
		if _, busy := s.podcastClaims[ep.EpisodeID]; busy {
			continue
		}
		s.podcastClaims[ep.EpisodeID] = podcastEpisodeClaim{WorkerID: workerID, ExpiresAt: exp}
		claimed = append(claimed, ep)
	}
	return claimed
}

// releasePodcastClaim removes any active transcription lease for episodeID.
func (s *Service) releasePodcastClaim(episodeID string) {
	if episodeID == "" {
		return
	}
	s.podcastClaimMu.Lock()
	delete(s.podcastClaims, episodeID)
	s.podcastClaimMu.Unlock()
}

type podcastFeedState struct {
	raw    []string
	rawPos int
	queue  []PodcastEpisode
	cursor int
}

func podcastNewestFirst(q []PodcastEpisode) {
	sort.SliceStable(q, func(i, j int) bool {
		if !q[i].Published.Equal(q[j].Published) {
			return q[i].Published.After(q[j].Published)
		}
		return q[i].EpisodeID < q[j].EpisodeID
	})
}

// fallbackPodcastEpisodes finds legacy episodes of featured feeds that have no
// feed_eps index document yet. The bounded newest scan catches rows written
// before the per-feed index existed; when the scan is full (possibly crowded
// by non-featured rows), per-feed metadata reads for the featured feeds find
// their newer rows without the non-featured rows crowding them out.
func (s *Service) fallbackPodcastEpisodes(ctx context.Context, og *ObjectGraphStore, missing []string) (map[string][]PodcastEpisode, error) {
	missingSet := make(map[string]bool, len(missing))
	for _, norm := range missing {
		missingSet[norm] = true
	}
	out := map[string][]PodcastEpisode{}
	add := func(ep PodcastEpisode) {
		norm, err := NormalizeFeedURL(ep.FeedURL)
		if err != nil || !missingSet[norm] {
			return
		}
		for _, have := range out[norm] {
			if have.EpisodeID == ep.EpisodeID {
				return
			}
		}
		out[norm] = append(out[norm], ep)
		podcastNewestFirst(out[norm])
		if len(out[norm]) > podcastMaxEpisodesPerFeed {
			out[norm] = out[norm][:podcastMaxEpisodesPerFeed]
		}
	}
	objs, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: ogKindPodcastEpisode, OwnerID: podcastOwner, Limit: podcastEpisodeScan})
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		if o.Tombstone {
			continue
		}
		var ep PodcastEpisode
		if json.Unmarshal(o.Body, &ep) != nil {
			continue
		}
		add(ep)
	}
	if len(objs) >= podcastEpisodeScan {
		// The bounded legacy scan may have been crowded by other rows: query
		// each missing featured feed's own metadata key so they cannot be lost.
		for _, norm := range missing {
			more, err := og.ListObjectsByMetadata(ctx, string(ogKindPodcastEpisode), "$.feed_norm", norm, podcastMaxEpisodesPerFeed)
			if err != nil {
				return nil, err
			}
			for _, o := range more {
				if o.Tombstone {
					continue
				}
				var ep PodcastEpisode
				if json.Unmarshal(o.Body, &ep) == nil {
					add(ep)
				}
			}
		}
	}
	return out, nil
}

// ListPodcastEpisodes lists episodes of featured and active account-subscribed
// feeds, newest first within each feed. With needTranscript only those with no
// transcript. since zero means no bound. When featuredOnly is true (the
// worker's public clip matcher passes scope=featured) only operator-featured
// feeds are considered.
//
// Candidates come from each active feed's own keyed index document
// "feed_eps:<norm>" (its newest podcastMaxEpisodesPerFeed episode IDs), read in
// one batched lookup and fetched by key: a noisy account recording thousands
// of episodes or churning feeds cannot push another feed's episodes out of a
// global newest-rows scan. A bounded fallback scan handles featured feeds
// written before the per-feed index existed.
//
// The batch is scheduled fairly: a bounded set of now-playing hints comes
// first (sorted by hint time newest first, round-robin across accounts, capped
// at max(1, limit/4) slots), then featured feeds get a guaranteed share of at
// least ceil(limit/2), and the remaining slots round-robin across all active
// feeds one episode at a time.
func (s *Service) ListPodcastEpisodes(ctx context.Context, needTranscript bool, since time.Time, limit int, featuredOnly ...bool) ([]PodcastEpisode, error) {
	onlyFeatured := len(featuredOnly) > 0 && featuredOnly[0]
	return s.ListPodcastEpisodesForWorker(ctx, needTranscript, since, limit, onlyFeatured, "", 0)
}

// ListPodcastEpisodesForWorker extends ListPodcastEpisodes with optional
// short-TTL worker leases for multi-worker transcription (e.g. node-a + node-b).
// When workerID is non-empty (only valid with needTranscript=true), episodes
// currently leased by any worker are excluded from the candidate scan; if
// claimCount > 0, up to claimCount unclaimed candidates are atomically leased
// to workerID and returned. Leases expire automatically after
// podcastEpisodeClaimTTL if a worker crashes and are released immediately by
// PutPodcastTranscript.
func (s *Service) ListPodcastEpisodesForWorker(ctx context.Context, needTranscript bool, since time.Time, limit int, onlyFeatured bool, workerID string, claimCount int, renewIDs ...string) ([]PodcastEpisode, error) {
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	workerID = strings.TrimSpace(workerID)
	if claimCount < 0 {
		return nil, podcastInvalid("claim must be non-negative")
	}
	if claimCount > podcastMaxClaimPerCall {
		claimCount = podcastMaxClaimPerCall
	}
	if len(renewIDs) > podcastMaxClaimPerCall {
		return nil, podcastInvalid("renew accepts at most %d episode ids", podcastMaxClaimPerCall)
	}
	cleanRenew := make([]string, 0, len(renewIDs))
	for _, raw := range renewIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if !podcastEpisodeIDRe.MatchString(id) {
			return nil, podcastInvalid("invalid renew episode id")
		}
		cleanRenew = append(cleanRenew, id)
	}
	if workerID != "" {
		if !podcastWorkerIDRe.MatchString(workerID) {
			return nil, podcastInvalid("worker must be 1 to 64 letters, digits, dots, hyphens or underscores")
		}
		if !needTranscript {
			return nil, podcastInvalid("worker claim requires need=transcript")
		}
	} else if claimCount > 0 || len(cleanRenew) > 0 {
		return nil, podcastInvalid("claim and renew require a worker id")
	}
	if workerID != "" && len(cleanRenew) > 0 {
		s.renewPodcastClaims(workerID, cleanRenew)
		// Renewal-only heartbeat (limit=0, claim=0): skip the DB listing scan.
		if claimCount == 0 && limit == 0 {
			return []PodcastEpisode{}, nil
		}
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var liveClaims map[string]bool
	if workerID != "" && needTranscript {
		liveClaims = s.snapshotPodcastClaims(s.podcastNow())
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, err
	}
	subscribed := map[string]bool{}
	if !onlyFeatured {
		indexDoc, err := s.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
		if err != nil {
			return nil, err
		}
		for norm, count := range indexDoc.AccountFeeds {
			if count > 0 && !featured[norm] {
				subscribed[norm] = true
			}
		}
	}
	eligible := map[string]bool{}
	var eligibleNorms []string
	for norm := range featured {
		eligible[norm] = true
		eligibleNorms = append(eligibleNorms, norm)
	}
	for norm := range subscribed {
		if !eligible[norm] {
			eligible[norm] = true
			eligibleNorms = append(eligibleNorms, norm)
		}
	}
	sort.Strings(eligibleNorms)

	// Read the per-feed episode index documents in one batched key lookup.
	keys := make([]string, 0, len(eligibleNorms))
	for _, norm := range eligibleNorms {
		keys = append(keys, podcastFeedEpisodeIndexKey(norm))
	}
	idxDocs, err := s.getPodcastIndexDocs(ctx, og, keys)
	if err != nil {
		return nil, err
	}
	rawIDs := make(map[string][]string, len(eligibleNorms))
	hasIndexDoc := make(map[string]bool, len(eligibleNorms))
	var missingFeatured []string
	for _, norm := range eligibleNorms {
		key := podcastFeedEpisodeIndexKey(norm)
		doc, exists := idxDocs[key]
		if exists {
			hasIndexDoc[norm] = true
		}
		ids := append([]string(nil), doc.EpisodeIDs...)
		if len(ids) > podcastMaxEpisodesPerFeed {
			ids = ids[:podcastMaxEpisodesPerFeed]
		}
		rawIDs[norm] = ids
		if len(ids) == 0 && featured[norm] && !hasIndexDoc[norm] {
			missingFeatured = append(missingFeatured, norm)
		}
	}
	if len(missingFeatured) > 0 {
		found, err := s.fallbackPodcastEpisodes(ctx, og, missingFeatured)
		if err != nil {
			return nil, err
		}
		s.podcastFeedMu.Lock()
		now := time.Now().UTC()
		for _, norm := range missingFeatured {
			key := podcastFeedEpisodeIndexKey(norm)
			cur, err := s.getPodcastIndex(ctx, og, key)
			if err != nil {
				s.podcastFeedMu.Unlock()
				return nil, err
			}
			if len(cur.EpisodeIDs) > 0 {
				rawIDs[norm] = append([]string(nil), cur.EpisodeIDs[:min(len(cur.EpisodeIDs), podcastMaxEpisodesPerFeed)]...)
				continue
			}
			if cur.FeedIndexed {
				rawIDs[norm] = nil
				continue
			}
			list := found[norm]
			podcastNewestFirst(list)
			if len(list) > podcastMaxEpisodesPerFeed {
				list = list[:podcastMaxEpisodesPerFeed]
			}
			ids := make([]string, 0, len(list))
			for i := range list {
				ids = append(ids, list[i].EpisodeID)
			}
			rawIDs[norm] = ids
			if err := s.putPodcastIndex(ctx, og, key, podcastIndexDoc{EpisodeIDs: ids, FeedIndexed: true}, now); err != nil {
				s.podcastFeedMu.Unlock()
				return nil, err
			}
		}
		s.podcastFeedMu.Unlock()
	}

	// Initial batched candidate fetch: up to 3 newest IDs per active feed.
	states := make(map[string]*podcastFeedState, len(eligibleNorms))
	canonicalFor := map[string]string{}
	canonicalList := make([]string, 0, len(eligibleNorms)*podcastEpisodeInitialPerFeed)
	for _, norm := range eligibleNorms {
		st := &podcastFeedState{raw: rawIDs[norm]}
		states[norm] = st
		n := min(len(st.raw), podcastEpisodeInitialPerFeed)
		for _, id := range st.raw[:n] {
			canonical, err := podcastCanonical(ogKindPodcastEpisode, id)
			if err != nil {
				return nil, err
			}
			if _, seen := canonicalFor[id]; !seen {
				canonicalFor[id] = canonical
				canonicalList = append(canonicalList, canonical)
			}
		}
		st.rawPos = n
	}
	initialObjs, err := og.GetObjects(ctx, canonicalList)
	if err != nil {
		return nil, err
	}
	acceptEpisode := func(ep PodcastEpisode) (string, bool) {
		norm, nerr := NormalizeFeedURL(ep.FeedURL)
		if nerr != nil || !eligible[norm] {
			return "", false
		}
		if needTranscript && ep.HasTranscript {
			return "", false
		}
		if liveClaims[ep.EpisodeID] {
			return "", false
		}
		if !since.IsZero() && ep.Published.Before(since) {
			return "", false
		}
		if ep.EpisodeID == "" {
			return "", false
		}
		return norm, true
	}
	decodeEpisodeObj := func(o objectgraph.Object) (PodcastEpisode, bool) {
		if o.Tombstone {
			return PodcastEpisode{}, false
		}
		var ep PodcastEpisode
		if json.Unmarshal(o.Body, &ep) != nil {
			return PodcastEpisode{}, false
		}
		return ep, true
	}
	for _, norm := range eligibleNorms {
		st := states[norm]
		seen := map[string]bool{}
		for _, id := range st.raw[:st.rawPos] {
			obj, ok := initialObjs[canonicalFor[id]]
			if !ok {
				continue
			}
			ep, ok := decodeEpisodeObj(obj)
			if !ok || seen[ep.EpisodeID] {
				continue
			}
			epNorm, ok := acceptEpisode(ep)
			if !ok || epNorm != norm {
				continue
			}
			seen[ep.EpisodeID] = true
			st.queue = append(st.queue, ep)
		}
		podcastNewestFirst(st.queue)
	}

	fetchBudget := podcastEpisodeFetchBudget
	budgetLogged := false
	var loadMore func(norm string) (bool, error)
	loadMore = func(norm string) (bool, error) {
		st := states[norm]
		if st == nil || st.rawPos >= len(st.raw) || fetchBudget <= 0 {
			if fetchBudget <= 0 && !budgetLogged {
				budgetLogged = true
				log.Printf("corpusd: podcast episodes: the listing hit its per-feed fetch budget of %d; older candidates are not seen", podcastEpisodeFetchBudget)
			}
			return false, nil
		}
		end := len(st.raw)
		if end-st.rawPos > fetchBudget {
			end = st.rawPos + fetchBudget
		}
		ids := st.raw[st.rawPos:end]
		st.rawPos = end
		fetchBudget -= len(ids)
		canonicals := make([]string, 0, len(ids))
		for _, id := range ids {
			canonical, err := podcastCanonical(ogKindPodcastEpisode, id)
			if err != nil {
				return false, err
			}
			canonicalFor[id] = canonical
			canonicals = append(canonicals, canonical)
		}
		objs, err := og.GetObjects(ctx, canonicals)
		if err != nil {
			return false, err
		}
		have := map[string]bool{}
		for _, ep := range st.queue {
			have[ep.EpisodeID] = true
		}
		added := false
		for _, id := range ids {
			obj, ok := objs[canonicalFor[id]]
			if !ok {
				continue
			}
			ep, ok := decodeEpisodeObj(obj)
			if !ok || have[ep.EpisodeID] {
				continue
			}
			epNorm, ok := acceptEpisode(ep)
			if !ok || epNorm != norm {
				continue
			}
			have[ep.EpisodeID] = true
			st.queue = append(st.queue, ep)
			added = true
		}
		if added {
			podcastNewestFirst(st.queue)
		}
		return added, nil
	}

	// Phase 1: bounded now-playing priority. Hints are sorted by hint At newest
	// first, then round-robin across accounts (at most 2 active hints per
	// account and 1 per feed), capped at max(1, limit/4) slots.
	npDoc, err := s.getPodcastIndex(ctx, og, podcastNowPlayingIndexKey)
	if err != nil {
		return nil, err
	}
	pruned := pruneNowPlayingHints(npDoc.NowPlaying, time.Now().UTC())
	type hintWithTime struct {
		h  podcastNowPlayingHint
		at time.Time
	}
	hints := make([]hintWithTime, 0, len(pruned))
	for _, h := range pruned {
		if !eligible[h.Feed] {
			continue
		}
		at, err := parsePodcastHintTime(h.At)
		if err != nil {
			continue
		}
		hints = append(hints, hintWithTime{h: h, at: at})
	}
	sort.SliceStable(hints, func(i, j int) bool {
		if !hints[i].at.Equal(hints[j].at) {
			return hints[i].at.After(hints[j].at)
		}
		if hints[i].h.Feed != hints[j].h.Feed {
			return hints[i].h.Feed < hints[j].h.Feed
		}
		return hints[i].h.GUID < hints[j].h.GUID
	})
	// Fetch hinted episodes by their deterministic keys.
	hintCanonicals := make([]string, 0, len(hints))
	hintCanonicalByKey := map[string]string{}
	for _, ht := range hints {
		id := PodcastEpisodeID(ht.h.Feed, ht.h.GUID)
		canonical, err := podcastCanonical(ogKindPodcastEpisode, id)
		if err != nil {
			return nil, err
		}
		hintCanonicalByKey[ht.h.Feed+"\x00"+ht.h.GUID] = canonical
		hintCanonicals = append(hintCanonicals, canonical)
	}
	hintObjs, err := og.GetObjects(ctx, hintCanonicals)
	if err != nil {
		return nil, err
	}
	type hintCandidate struct {
		h  podcastNowPlayingHint
		at time.Time
		ep PodcastEpisode
	}
	perUser := map[string]int{}
	feedSeen := map[string]bool{}
	groups := map[string][]hintCandidate{}
	var groupOrder []string
	for _, ht := range hints {
		canonical := hintCanonicalByKey[ht.h.Feed+"\x00"+ht.h.GUID]
		obj, ok := hintObjs[canonical]
		if !ok {
			continue
		}
		ep, ok := decodeEpisodeObj(obj)
		if !ok {
			continue
		}
		epNorm, ok := acceptEpisode(ep)
		if !ok || epNorm != ht.h.Feed || ep.GUID != ht.h.GUID {
			continue
		}
		groupKey := ht.h.UserID
		if groupKey == "" {
			groupKey = "legacy:" + ht.h.Feed
		}
		if perUser[groupKey] >= 2 || feedSeen[ht.h.Feed] {
			continue
		}
		perUser[groupKey]++
		feedSeen[ht.h.Feed] = true
		if _, ok := groups[groupKey]; !ok {
			groupOrder = append(groupOrder, groupKey)
		}
		groups[groupKey] = append(groups[groupKey], hintCandidate{h: ht.h, at: ht.at, ep: ep})
	}
	out := make([]PodcastEpisode, 0, limit)
	selected := map[string]bool{}
	featuredTaken := 0
	addOut := func(ep PodcastEpisode, feedNorm string) {
		selected[ep.EpisodeID] = true
		out = append(out, ep)
		if featured[feedNorm] {
			featuredTaken++
		}
	}
	nowCap := limit / 4
	if nowCap < 1 {
		nowCap = 1
	}
	positions := make([]int, len(groupOrder))
	for len(out) < nowCap && len(out) < limit {
		progressed := false
		for gi, key := range groupOrder {
			if len(out) >= nowCap || len(out) >= limit {
				break
			}
			list := groups[key]
			if positions[gi] >= len(list) {
				continue
			}
			c := list[positions[gi]]
			positions[gi]++
			progressed = true
			if selected[c.ep.EpisodeID] {
				continue
			}
			if n, nerr := NormalizeFeedURL(c.ep.FeedURL); nerr == nil {
				addOut(c.ep, n)
			}
		}
		if !progressed {
			break
		}
	}

	// Phase 2 and 3: two interleaved round-robin streams share the per-feed
	// queues. Even positions take from the featured stream while it still owes
	// the batch its guaranteed share of at least ceil(limit/2); the other
	// positions take from the all-feeds stream (subscribed feeds first, then
	// featured, cycling one episode per feed per turn, loading more of a feed's
	// indexed candidates on demand).
	var featuredNorms, subscribedNorms, allNorms []string
	for _, norm := range eligibleNorms {
		if featured[norm] {
			featuredNorms = append(featuredNorms, norm)
		} else {
			subscribedNorms = append(subscribedNorms, norm)
		}
	}
	sort.Strings(featuredNorms)
	sort.Strings(subscribedNorms)
	featPickBase := s.podcastFeatPick.Load()
	sortedFeaturedNorms := featuredNorms
	rotateNorms := func(norms []string, cursor uint64) []string {
		if len(norms) <= 1 {
			return norms
		}
		off := int(cursor % uint64(len(norms)))
		if off == 0 {
			return norms
		}
		out := make([]string, 0, len(norms))
		out = append(out, norms[off:]...)
		out = append(out, norms[:off]...)
		return out
	}
	featuredNorms = rotateNorms(featuredNorms, s.podcastFeatCursor.Load())
	subscribedNorms = rotateNorms(subscribedNorms, s.podcastSubCursor.Load())
	allNorms = append(append([]string(nil), subscribedNorms...), featuredNorms...)
	var rankedFeaturedNorms []string
	if needTranscript {
		pendingFeaturedFeeds := 0
		for _, norm := range featuredNorms {
			if st := states[norm]; st != nil && len(st.queue) > 0 {
				pendingFeaturedFeeds++
				if pendingFeaturedFeeds >= 2 {
					break
				}
			}
		}
		if pendingFeaturedFeeds >= 2 {
			// Rotate tie-break order by featPickBase independently of the fair cursor
			// so equally scored hot feeds take turns winning ranked slots.
			tieOrder := rotateNorms(sortedFeaturedNorms, featPickBase)
			rankedFeaturedNorms = rankFeaturedNormsByValue(tieOrder, states, s.podcastNow(), s.podcastPrioritySnapshot(ctx, og))
		}
	}
	nextFrom := func(norms []string, cycle *int) (PodcastEpisode, string, bool, error) {
		if len(norms) == 0 {
			return PodcastEpisode{}, "", false, nil
		}
		for step := 0; step < len(norms); step++ {
			idx := (*cycle + step) % len(norms)
			norm := norms[idx]
			st := states[norm]
			for {
				for st.cursor < len(st.queue) && selected[st.queue[st.cursor].EpisodeID] {
					st.cursor++
				}
				if st.cursor < len(st.queue) {
					ep := st.queue[st.cursor]
					st.cursor++
					*cycle = (idx + 1) % len(norms)
					return ep, norm, true, nil
				}
				if st.rawPos >= len(st.raw) {
					break
				}
				before := st.rawPos
				added, err := loadMore(norm)
				if err != nil {
					return PodcastEpisode{}, "", false, err
				}
				if !added && st.rawPos == before {
					break
				}
			}
		}
		return PodcastEpisode{}, "", false, nil
	}
	featuredGoal := (limit + 1) / 2
	featCycle, featRankedCycle, allCycle := 0, 0, 0
	featSlots, featFairSlots, allSlots := 0, 0, 0
	featPickKind := make(map[string]bool) // episodeID -> true if selected from the fair stream
	for len(out) < limit {
		needFeatured := featuredGoal - featuredTaken
		rem := limit - len(out)
		takeFeatured := false
		if needFeatured > 0 {
			if len(out)%2 == 0 {
				takeFeatured = true
			} else {
				evenLeft := rem / 2
				if needFeatured > evenLeft {
					takeFeatured = true
				}
			}
		}
		var ep PodcastEpisode
		var norm string
		var ok bool
		fromFeatured := takeFeatured
		fromFair := false
		if takeFeatured {
			var err error
			if len(rankedFeaturedNorms) > 0 && (featPickBase+uint64(featSlots))%4 != 3 {
				ep, norm, ok, err = nextFrom(rankedFeaturedNorms, &featRankedCycle)
				if err != nil {
					return nil, err
				}
				if !ok {
					ep, norm, ok, err = nextFrom(featuredNorms, &featCycle)
					fromFair = ok
				}
			} else {
				ep, norm, ok, err = nextFrom(featuredNorms, &featCycle)
				if err != nil {
					return nil, err
				}
				fromFair = ok
				if !ok && len(rankedFeaturedNorms) > 0 {
					ep, norm, ok, err = nextFrom(rankedFeaturedNorms, &featRankedCycle)
					fromFair = false
				}
			}
			if err != nil {
				return nil, err
			}
		}
		if !ok {
			fromFeatured = false
			fromFair = false
			var err error
			ep, norm, ok, err = nextFrom(allNorms, &allCycle)
			if err != nil {
				return nil, err
			}
		}
		if !ok {
			break
		}
		if selected[ep.EpisodeID] {
			continue
		}
		addOut(ep, norm)
		if fromFeatured {
			featSlots++
			if fromFair {
				featFairSlots++
				featPickKind[ep.EpisodeID] = true
			}
		} else {
			allSlots++
		}
	}
	if workerID != "" && claimCount > 0 {
		claimed := s.claimPodcastEpisodes(workerID, claimCount, out)
		var claimedFeat, claimedFair, claimedSub uint64
		for _, ep := range claimed {
			if n, nerr := NormalizeFeedURL(ep.FeedURL); nerr == nil && featured[n] {
				claimedFeat++
				if featPickKind[ep.EpisodeID] {
					claimedFair++
				}
			} else {
				claimedSub++
			}
		}
		if claimedFeat > 0 {
			s.podcastFeatPick.Add(claimedFeat)
		}
		if claimedFair > 0 {
			s.podcastFeatCursor.Add(claimedFair)
		}
		if claimedSub > 0 {
			s.podcastSubCursor.Add(claimedSub)
		}
		return claimed, nil
	}
	if featSlots > 0 {
		s.podcastFeatPick.Add(uint64(featSlots))
	}
	if featFairSlots > 0 {
		s.podcastFeatCursor.Add(uint64(featFairSlots))
	}
	if allSlots > 0 {
		s.podcastSubCursor.Add(uint64(allSlots))
	}
	return out, nil
}

// PutPodcastTranscript stores an episode's transcript and marks the episode.
func (s *Service) PutPodcastTranscript(ctx context.Context, t PodcastTranscript) (n int, kept bool, err error) {
	if t.EpisodeID == "" || len(t.Segments) == 0 || len(t.Segments) > podcastMaxSegments {
		return 0, false, podcastInvalid("a transcript needs an episode_id and 1 to %d segments", podcastMaxSegments)
	}
	engine, err := boundField("engine", t.Engine, 100)
	if err != nil {
		return 0, false, err
	}
	t.Engine = engine
	if err := finiteSeconds("audio_seconds", t.AudioSeconds); err != nil {
		return 0, false, err
	}
	if err := finiteSeconds("file_seconds", t.FileSeconds); err != nil {
		return 0, false, err
	}
	prevEnd, lastEnd := 0.0, 0.0
	for i := range t.Segments {
		seg := &t.Segments[i]
		if err := finiteSeconds("segment start", seg.Start); err != nil {
			return 0, false, err
		}
		if err := finiteSeconds("segment end", seg.End); err != nil {
			return 0, false, err
		}
		seg.Text = strings.TrimSpace(seg.Text)
		if seg.End <= seg.Start || seg.Start < prevEnd-0.5 || seg.Text == "" || len(seg.Text) > podcastMaxSegmentBytes || !utf8.ValidString(seg.Text) {
			return 0, false, podcastInvalid("segment %d is empty, over %d bytes, ends before it starts, or is out of order", i, podcastMaxSegmentBytes)
		}
		prevEnd, lastEnd = seg.End, seg.End
	}
	og, err := s.podcastStore()
	if err != nil {
		return 0, false, err
	}
	ep, err := s.getPodcastEpisode(ctx, og, t.EpisodeID)
	if err != nil {
		return 0, false, err
	}
	if ep == nil {
		return 0, false, podcastInvalid("episode %q is not known", t.EpisodeID)
	}
	// No segment may end after the file does (the feed's duration, or the one
	// measured on the download, whichever is longer, and a few seconds).
	if limit := math.Max(ep.DurationSeconds, t.FileSeconds); limit > 0 && lastEnd > limit+5 {
		return 0, false, podcastInvalid("a segment ends at %.0f s, after the episode's %.0f s", lastEnd, limit)
	}
	t.Partial = t.FileSeconds > 0 && t.AudioSeconds > 0 && t.AudioSeconds+5 < t.FileSeconds
	// A transcript is never replaced by one that covers no more audio.
	existing, err := s.GetPodcastTranscript(ctx, og, t.EpisodeID)
	if err != nil {
		return 0, false, err
	}
	isReplace := existing != nil
	if existing != nil && !t.Replace && existing.AudioSeconds >= t.AudioSeconds {
		// The transcript is stored; if its episode write failed after it, the
		// episode is still unmarked and the worker would transcribe it again
		// for ever. Mark it now.
		if !ep.HasTranscript {
			ep.HasTranscript = true
			if err := s.putPodcastEpisode(ctx, og, *ep, time.Now().UTC()); err != nil {
				return 0, false, err
			}
			s.podcastCache.reset()
		}
		s.releasePodcastClaim(t.EpisodeID)
		if canonical, cerr := podcastCanonical(ogKindPodcastEpisode, t.EpisodeID); cerr == nil {
			s.store.NotePodcastTranscriptsWritten(canonical)
		}
		return len(existing.Segments), true, nil
	}
	now := time.Now().UTC()
	obj, err := podcastObject(ogKindPodcastTranscript, t.EpisodeID, t, map[string]any{
		"episode_id": t.EpisodeID, "engine": t.Engine, "segments": len(t.Segments), "partial": t.Partial,
	}, now)
	if err != nil {
		return 0, false, err
	}
	if err := og.PutObject(corpusdWriter(ctx), obj); err != nil {
		return 0, false, err
	}
	// A replaced transcript's old vectors must go: the passages are replaced
	// whole on the next embed, and the new text must not keep old vectors.
	episodeCanonical, canonicalErr := podcastCanonical(ogKindPodcastEpisode, t.EpisodeID)
	if canonicalErr == nil {
		if derr := s.store.deletePodcastPassagesForEpisode(ctx, episodeCanonical); derr != nil {
			log.Printf("corpusd podcast: clear old vectors for %s: %v", t.EpisodeID, derr)
		}
	}
	ep.HasTranscript = true
	if t.StableFile != nil {
		ep.StableFile = t.StableFile
	}
	switch {
	case t.FileSeconds > 0:
		ep.DurationSeconds = t.FileSeconds // what was downloaded beats what the feed said
	case ep.DurationSeconds == 0 && !t.Partial:
		ep.DurationSeconds = t.AudioSeconds
	}
	if err := s.putPodcastEpisode(ctx, og, *ep, now); err != nil {
		return 0, false, err
	}
	s.podcastCache.reset()
	s.releasePodcastClaim(t.EpisodeID)
	if canonicalErr == nil {
		s.store.NotePodcastTranscriptsWritten(episodeCanonical)
	}
	lagSeconds := 0.0
	if !ep.Published.IsZero() {
		if lag := now.Sub(ep.Published).Seconds(); lag > 0 {
			lagSeconds = lag
		}
	}
	log.Printf("corpusd podcast transcript stored: episode=%s show=%q published=%s lag_s=%.0f audio_s=%.0f segments=%d engine=%q partial=%v replace=%v",
		t.EpisodeID, ep.Show, ep.Published.UTC().Format(time.RFC3339), lagSeconds, t.AudioSeconds, len(t.Segments), t.Engine, t.Partial, isReplace)
	return len(t.Segments), false, nil
}

// GetPodcastTranscript reads an episode's transcript; nil when it has none.
func (s *Service) GetPodcastTranscript(ctx context.Context, og *ObjectGraphStore, episodeID string) (*PodcastTranscript, error) {
	canonical, err := podcastCanonical(ogKindPodcastTranscript, episodeID)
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
	var t PodcastTranscript
	if err := json.Unmarshal(obj.Body, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// podcastStory is a story a clip can be for: a recent front story.
type podcastStory struct {
	Route     string
	Title     string
	Dek       string
	Revision  int
	Updated   time.Time
	VersionID string
}

// liveObjectIDs returns the subset of ids that exist in og_objects with
// tombstone = FALSE, without reading body columns or hydrating CAS blobs.
func (s *Service) liveObjectIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	for start := 0; start < len(ids); start += ogGetObjectsChunk {
		chunk := ids[start:min(start+ogGetObjectsChunk, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.store.corpus().QueryContext(ctx,
			`SELECT canonical_id FROM og_objects WHERE tombstone = FALSE AND canonical_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`,
			args...)
		if err != nil {
			return nil, fmt.Errorf("corpusd podcast front: check live objects: %w", err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("corpusd podcast front: scan live object id: %w", err)
			}
			out[id] = true
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("corpusd podcast front: check live objects rows: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// firstEdgeTargetsOf returns the first non-tombstoned edge target of kind for
// each source id in fromIDs, ordered by (created_at, edge_id) to match
// og.ListEdgesByKind taking edges[0].ToID.
func (s *Service) firstEdgeTargetsOf(ctx context.Context, fromIDs []string, kind string) (map[string]string, error) {
	out := make(map[string]string, len(fromIDs))
	for start := 0; start < len(fromIDs); start += ogGetObjectsChunk {
		chunk := fromIDs[start:min(start+ogGetObjectsChunk, len(fromIDs))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, kind)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.store.corpus().QueryContext(ctx,
			`SELECT from_id, to_id FROM og_edges
			 WHERE kind = ? AND tombstone = FALSE AND from_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)
			 ORDER BY from_id, created_at, edge_id`,
			args...)
		if err != nil {
			return nil, fmt.Errorf("corpusd podcast front: list %s edges: %w", kind, err)
		}
		for rows.Next() {
			var fromID, toID string
			if err := rows.Scan(&fromID, &toID); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("corpusd podcast front: scan %s edge: %w", kind, err)
			}
			if _, seen := out[fromID]; !seen {
				out[fromID] = toID
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("corpusd podcast front: %s edge rows: %w", kind, err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// latestVersionsPublic applies the front list's access rule (frontRow) to each
// publication's latest version in batched queries: no per-story version/edge
// calls and no unused publication_version body fetch. A publication with no
// version, a missing/tombstoned latest version, a missing/tombstoned manifest,
// or a non-public access policy evaluates to false.
func (s *Service) latestVersionsPublic(ctx context.Context, og *ObjectGraphStore, pubIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(pubIDs))
	uniquePubs := make([]string, 0, len(pubIDs))
	seenPub := make(map[string]bool, len(pubIDs))
	for _, id := range pubIDs {
		if id == "" || seenPub[id] {
			continue
		}
		seenPub[id] = true
		uniquePubs = append(uniquePubs, id)
	}
	if len(uniquePubs) == 0 {
		return out, nil
	}

	latestByPub := make(map[string]string, len(uniquePubs))
	versionIDs := make([]string, 0, len(uniquePubs))
	seenVer := make(map[string]bool, len(uniquePubs))
	for start := 0; start < len(uniquePubs); start += ogGetObjectsChunk {
		chunk := uniquePubs[start:min(start+ogGetObjectsChunk, len(uniquePubs))]
		byPub, err := s.store.publishedVersionsOf(ctx, chunk)
		if err != nil {
			return nil, fmt.Errorf("corpusd podcast front: batch list versions: %w", err)
		}
		for _, pubID := range chunk {
			versions := byPub[pubID]
			if len(versions) == 0 {
				continue
			}
			verID := versions[len(versions)-1].CanonicalID
			if verID == "" {
				continue
			}
			latestByPub[pubID] = verID
			if !seenVer[verID] {
				seenVer[verID] = true
				versionIDs = append(versionIDs, verID)
			}
		}
	}
	if len(versionIDs) == 0 {
		return out, nil
	}

	liveVersions, err := s.liveObjectIDs(ctx, versionIDs)
	if err != nil {
		return nil, err
	}
	liveList := make([]string, 0, len(liveVersions))
	for _, verID := range versionIDs {
		if liveVersions[verID] {
			liveList = append(liveList, verID)
		}
	}
	if len(liveList) == 0 {
		return out, nil
	}

	manifestByVersion, err := s.firstEdgeTargetsOf(ctx, liveList, "has_manifest")
	if err != nil {
		return nil, err
	}
	manifestIDs := make([]string, 0, len(manifestByVersion))
	seenMan := make(map[string]bool, len(manifestByVersion))
	for _, verID := range liveList {
		manID := manifestByVersion[verID]
		if manID == "" || seenMan[manID] {
			continue
		}
		seenMan[manID] = true
		manifestIDs = append(manifestIDs, manID)
	}
	if len(manifestIDs) == 0 {
		return out, nil
	}

	manifestObjs, err := og.GetObjects(ctx, manifestIDs)
	if err != nil {
		return nil, fmt.Errorf("corpusd podcast front: batch get manifests: %w", err)
	}
	manifestPublic := make(map[string]bool, len(manifestObjs))
	for id, obj := range manifestObjs {
		if obj.Tombstone {
			continue
		}
		var m struct {
			AccessPolicy json.RawMessage `json:"access_policy"`
		}
		if err := json.Unmarshal(obj.Body, &m); err != nil {
			continue
		}
		manifestPublic[id] = publicationAccessPolicyAllowsPublicRoute(m.AccessPolicy)
	}
	for pubID, verID := range latestByPub {
		if !liveVersions[verID] {
			continue
		}
		manID, ok := manifestByVersion[verID]
		if !ok {
			continue
		}
		if manifestPublic[manID] {
			out[pubID] = true
		}
	}
	return out, nil
}

// filterPublicRoutes keeps only routes whose active choir.public_route points
// to a live published/merged publication whose latest version passes
// publicationAccessPolicyAllowsPublicRoute. Route objects are resolved in
// metadata-value chunks (one key seek and one object batch per chunk with
// lookup keys live, one JSON scan per chunk otherwise), and the input order
// (including duplicates) is preserved. A route with more than one matching
// route object is ambiguous and fails closed, since GetObjectByMetadata's
// LIMIT 1 had no explicit order.
func (s *Service) filterPublicRoutes(ctx context.Context, og *ObjectGraphStore, routes []string) ([]string, error) {
	if len(routes) == 0 {
		return nil, nil
	}
	valid := make([]string, 0, len(routes))
	uniqueRoutes := make([]string, 0, len(routes))
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		if route == "" || strings.IndexByte(route, 0) >= 0 || !utf8.ValidString(route) {
			continue
		}
		valid = append(valid, route)
		if !seen[route] {
			seen[route] = true
			uniqueRoutes = append(uniqueRoutes, route)
		}
	}
	if len(valid) == 0 {
		return nil, nil
	}
	routeObjs, err := og.objectsByMetadataValues(ctx, "choir.public_route", "$.route_path", uniqueRoutes)
	if err != nil {
		return nil, fmt.Errorf("corpusd podcast clips: find routes: %w", err)
	}
	type routeEntry struct {
		route string
		pubID string
	}
	entries := make([]routeEntry, 0, len(valid))
	pubIDs := make([]string, 0, len(valid))
	for _, route := range valid {
		matches := routeObjs[route]
		if len(matches) != 1 {
			continue
		}
		routeObj := matches[0]
		if routeObj.Tombstone {
			continue
		}
		target := routeTarget(routeObj.Metadata)
		if target == "" {
			continue
		}
		entries = append(entries, routeEntry{route: route, pubID: target})
		pubIDs = append(pubIDs, target)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	pubObjs, err := og.GetObjects(ctx, pubIDs)
	if err != nil {
		return nil, fmt.Errorf("corpusd podcast clips: batch get publications: %w", err)
	}
	eligiblePubs := make([]string, 0, len(pubObjs))
	for _, pubID := range pubIDs {
		obj, ok := pubObjs[pubID]
		if !ok || obj.Tombstone {
			continue
		}
		var meta struct {
			State string `json:"state"`
		}
		if json.Unmarshal(obj.Metadata, &meta) != nil || (meta.State != "published" && meta.State != "merged") {
			continue
		}
		eligiblePubs = append(eligiblePubs, pubID)
	}
	if len(eligiblePubs) == 0 {
		return nil, nil
	}
	publicByPub, err := s.latestVersionsPublic(ctx, og, eligiblePubs)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if publicByPub[e.pubID] {
			out = append(out, e.route)
		}
	}
	return out, nil
}

// recentPodcastStoryRoutes scans choir.publication metadata rows inside window,
// stopping once og_objects.updated_at falls before the cutoff or
// podcastRecentFrontScanMax rows are scanned. Access checks are batched per
// frontPublicationBatch via latestVersionsPublic (no per-story version/edge
// calls, no unused version body fetch, no hero or entity queries).
func (s *Service) recentPodcastStoryRoutes(ctx context.Context, window time.Duration) ([]string, error) {
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-window)
	batchSize := podcastFrontBatchSize
	if batchSize < 1 {
		batchSize = 1
	}
	scanMax := podcastRecentFrontScanMax
	if scanMax < 1 {
		scanMax = 1
	}
	type candidatePub struct {
		canonicalID string
		route       string
	}
	var out []string
	seen := make(map[string]bool, frontMaxLimit)
	var after *frontCursor
	scanned := 0
	reachedCutoff := false
	for scanned < scanMax {
		n := batchSize
		if left := scanMax - scanned; n > left {
			n = left
		}
		batch, err := s.frontPublicationBatch(ctx, after, n)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			reachedCutoff = true
			break
		}
		candidates := make([]candidatePub, 0, len(batch))
		pubIDs := make([]string, 0, len(batch))
		for _, pub := range batch {
			scanned++
			after = frontCursorAt(pub)
			if pub.UpdatedAt.Before(cutoff) {
				reachedCutoff = true
				break
			}
			var meta frontPublicationMeta
			if err := json.Unmarshal(pub.Metadata, &meta); err != nil {
				continue
			}
			if meta.State != "published" || strings.TrimSpace(meta.RoutePath) == "" || !s.isAutopaperStory(meta) {
				continue
			}
			effectiveAt := pub.UpdatedAt
			if meta.FrontUpdatedAt != "" {
				if parsed, perr := time.Parse(time.RFC3339Nano, meta.FrontUpdatedAt); perr == nil {
					effectiveAt = parsed.UTC()
				}
			}
			if effectiveAt.Before(cutoff) {
				continue
			}
			route := normalizePublicationRoutePath(meta.RoutePath)
			if route == "" || seen[route] {
				continue
			}
			candidates = append(candidates, candidatePub{canonicalID: pub.CanonicalID, route: route})
			pubIDs = append(pubIDs, pub.CanonicalID)
		}
		if len(candidates) > 0 {
			publicByPub, err := s.latestVersionsPublic(ctx, og, pubIDs)
			if err != nil {
				return nil, err
			}
			for _, c := range candidates {
				if seen[c.route] || !publicByPub[c.canonicalID] {
					continue
				}
				seen[c.route] = true
				out = append(out, c.route)
			}
		}
		if reachedCutoff || len(batch) < n {
			reachedCutoff = true
			break
		}
	}
	if !reachedCutoff && scanned >= scanMax {
		log.Printf("corpusd: podcast front route scan hit safety cap of %d rows before %s cutoff (%d routes kept)", scanMax, window, len(out))
	}
	return out, nil
}

// recentPodcastStories lists the front stories updated within the window.
func (s *Service) recentPodcastStories(ctx context.Context, window time.Duration) ([]podcastStory, error) {
	return s.recentPodcastStoriesFor(ctx, window, nil)
}

// recentPodcastStoriesFor walks lightweight choir.publication metadata rows via
// frontPublicationBatch up to podcastRecentFrontScanMax rows. When needRoutes
// is non-empty, s.frontStory is called only for rows whose route matches
// needRoutes, and scanning stops as soon as every requested route is found.
func (s *Service) recentPodcastStoriesFor(ctx context.Context, window time.Duration, needRoutes map[string]bool) ([]podcastStory, error) {
	if needRoutes != nil && len(needRoutes) == 0 {
		return nil, nil
	}
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-window)
	batchSize := podcastFrontBatchSize
	if batchSize < 1 {
		batchSize = 1
	}
	scanMax := podcastRecentFrontScanMax
	if scanMax < 1 {
		scanMax = 1
	}
	var out []podcastStory
	seen := make(map[string]bool, frontMaxLimit)
	foundNeed := 0
	var after *frontCursor
	scanned := 0
	done := false
	for scanned < scanMax && !done {
		n := batchSize
		if left := scanMax - scanned; n > left {
			n = left
		}
		batch, err := s.frontPublicationBatch(ctx, after, n)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			done = true
			break
		}
		for _, pub := range batch {
			scanned++
			after = frontCursorAt(pub)
			if pub.UpdatedAt.Before(cutoff) {
				done = true
				break
			}
			var meta frontPublicationMeta
			if err := json.Unmarshal(pub.Metadata, &meta); err != nil {
				continue
			}
			if meta.State != "published" || strings.TrimSpace(meta.RoutePath) == "" || !s.isAutopaperStory(meta) {
				continue
			}
			route := normalizePublicationRoutePath(meta.RoutePath)
			if route == "" || seen[route] {
				continue
			}
			if len(needRoutes) > 0 && !needRoutes[route] {
				continue
			}
			st, ok, err := s.frontStory(ctx, og, pub)
			if err != nil {
				return nil, err
			}
			if !ok || st.Kind == "opinion" || st.UpdatedAt.Before(cutoff) || st.Route.Bare == "" {
				continue
			}
			if seen[st.Route.Bare] {
				continue
			}
			seen[st.Route.Bare] = true
			out = append(out, podcastStory{Route: st.Route.Bare, Title: st.Title, Dek: st.Dek, Revision: st.LatestRevision, Updated: st.UpdatedAt, VersionID: st.latestVersionID})
			if needRoutes[st.Route.Bare] {
				foundNeed++
				if foundNeed == len(needRoutes) {
					done = true
					break
				}
			}
		}
		if !done && len(batch) < n {
			done = true
		}
	}
	if !done && scanned >= scanMax {
		if needRoutes == nil {
			log.Printf("corpusd: podcast front story walk hit safety cap of %d rows before %s cutoff (%d stories kept)", scanMax, window, len(out))
		} else {
			log.Printf("corpusd: podcast front story scan hit safety cap of %d rows before %s cutoff (found %d/%d requested routes)", scanMax, window, foundNeed, len(needRoutes))
		}
	}
	return out, nil
}

// PutPodcastClips stores clips for recent front stories. A request is checked
// whole: every story must be on the front, every episode known, every range
// inside the episode and 5 to 900 seconds (15 minutes: a full podcast
// segment). It returns how many it stored.
func (s *Service) PutPodcastClips(ctx context.Context, in []PodcastClipIn) (int, error) {
	if len(in) == 0 || len(in) > podcastMaxClipsPerRequest {
		return 0, podcastInvalid("a request carries 1 to %d clips", podcastMaxClipsPerRequest)
	}
	needRoutes := make(map[string]bool, len(in))
	for _, c := range in {
		if r := strings.TrimSpace(c.StoryRoute); r != "" {
			needRoutes[r] = true
		}
	}
	stories, err := s.recentPodcastStoriesFor(ctx, 30*24*time.Hour, needRoutes)
	if err != nil {
		return 0, err
	}
	byRoute := map[string]podcastStory{}
	for _, st := range stories {
		byRoute[st.Route] = st
	}
	og, err := s.podcastStore()
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	rows := make([]podcastClipRow, 0, len(in))
	episodes := map[string]*PodcastEpisode{}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return 0, err
	}
	transcripts := map[string]*PodcastTranscript{}
	for i, c := range in {
		st, ok := byRoute[strings.TrimSpace(c.StoryRoute)]
		if !ok {
			return 0, podcastInvalid("clip %d: story %q is not on the front list", i, truncatePodcast(c.StoryRoute, 80))
		}
		ep, seen := episodes[c.EpisodeID]
		if !seen {
			if ep, err = s.getPodcastEpisode(ctx, og, c.EpisodeID); err != nil {
				return 0, err
			}
			episodes[c.EpisodeID] = ep
		}
		if ep == nil {
			return 0, podcastInvalid("clip %d: episode %q is not known", i, truncatePodcast(c.EpisodeID, 80))
		}
		if n, nerr := NormalizeFeedURL(ep.FeedURL); nerr != nil || !featured[n] {
			return 0, podcastInvalid("clip %d: the episode's feed is not a featured feed", i)
		}
		if err := finiteSeconds("start", c.Start); err != nil {
			return 0, err
		}
		if err := finiteSeconds("end", c.End); err != nil {
			return 0, err
		}
		if d, ok := exactDurationInBounds(c.Start, c.End); !ok {
			return 0, podcastInvalid("clip %d: %.1f seconds is outside %.0f to %.0f", i, d, podcastClipMinSeconds, podcastClipMaxSeconds)
		}
		if ep.DurationSeconds > 0 && c.End > ep.DurationSeconds+5 {
			return 0, podcastInvalid("clip %d: ends after the episode does", i)
		}
		if math.IsNaN(c.Support) || c.Support < 0 || c.Support > 1 {
			return 0, podcastInvalid("clip %d: support is outside [0, 1]", i)
		}
		quote := strings.Join(strings.Fields(c.Quote), " ")
		if quote == "" || !utf8.ValidString(quote) {
			return 0, podcastInvalid("clip %d: the quote is empty", i)
		}
		quote = CutQuote(quote, podcastQuoteMaxRunes)
		// The words must be in the transcript, inside the clip's times: the
		// operator route cannot publish words nobody said.
		tr, haveTr := transcripts[c.EpisodeID]
		if !haveTr {
			if tr, err = s.GetPodcastTranscript(ctx, og, c.EpisodeID); err != nil {
				return 0, err
			}
			transcripts[c.EpisodeID] = tr
		}
		if tr == nil || !quoteInTranscript(tr, c.Start, c.End, quote) {
			return 0, podcastInvalid("clip %d: the quote is not in the episode's transcript within the clip's times", i)
		}
		if fp := c.Fingerprint; fp != nil {
			if err := fp.Validate(); err != nil {
				return 0, podcastInvalid("clip %d: %v", i, err)
			}
			// The fingerprint's file may differ from the one the clip's
			// seconds are in (a repaired clip), but the clip is as long in both.
			if math.Abs((fp.End-fp.Start)-(c.End-c.Start)) > 1 {
				return 0, podcastInvalid("clip %d: the fingerprint's clip is not as long as the clip", i)
			}
		}
		rows = append(rows, podcastClipRow{
			ClipID: podcastClipID(st.Route, c.EpisodeID, c.Start), StoryRoute: st.Route, StoryVersion: st.Revision, StoryTitle: st.Title,
			EpisodeID: c.EpisodeID, Start: c.Start, End: c.End, Quote: quote, Support: c.Support, MatchedAt: now.Format(time.RFC3339),
			Fingerprint: c.Fingerprint,
		})
	}
	// Two clips of one story, episode and second are one clip: the last wins.
	byID := map[string]int{}
	var distinct []podcastClipRow
	for _, row := range rows {
		if at, ok := byID[row.ClipID]; ok {
			distinct[at] = row
			continue
		}
		byID[row.ClipID] = len(distinct)
		distinct = append(distinct, row)
	}
	// The story's index first, untruncated, then the clips, then the index cut to
	// its 12 newest: a failure between the first two leaves an id with no clip,
	// which the read skips and a repeat of the write completes, and never drops
	// an id whose clip is still readable; the other order would leave a clip no
	// read can find.
	clipsOfRoute := map[string][]podcastClipRow{}
	for _, row := range distinct {
		clipsOfRoute[row.StoryRoute] = append(clipsOfRoute[row.StoryRoute], row)
	}
	s.podcastFeedMu.Lock()
	defer s.podcastFeedMu.Unlock()
	// Track existing clip IDs superseded by an overlapping re-match of the
	// same (story, episode), removed from idx.Clips AFTER the new rows are
	// written so a failure mid-write never drops a readable clip.
	// Never downgrade or supersede an existing fingerprinted clip with an
	// unfingerprinted incoming row (neither on same-ID length change nor on
	// overlapping different-ID writes).
	supersededOfRoute := map[string]map[string]bool{}
	skipWrite := map[string]bool{}
	preserveFP := map[string]*podcastfp.ClipRecord{}
	for route, incoming := range clipsOfRoute {
		key := "clips:" + route
		idx, err := s.getPodcastIndex(ctx, og, key)
		if err != nil {
			return 0, err
		}
		have := podcastSet(idx.Clips)
		changed := false
		// Inspect existing clips for this route to protect fingerprints and
		// identify overlapping same-episode clips superseded by a re-match.
		var existingRows []podcastClipRow
		existingByID := map[string]podcastClipRow{}
		if len(idx.Clips) > 0 {
			for _, oldID := range idx.Clips {
				canonical, cerr := podcastCanonical(ogKindPodcastClip, oldID)
				if cerr != nil {
					continue
				}
				obj, gerr := og.GetObject(ctx, canonical)
				if gerr != nil || obj.Tombstone {
					continue
				}
				var oldRow podcastClipRow
				if json.Unmarshal(obj.Body, &oldRow) == nil {
					existingRows = append(existingRows, oldRow)
					existingByID[oldRow.ClipID] = oldRow
				}
			}
		}
		for _, nr := range incoming {
			// Also check direct same-ID row even if not currently in idx.Clips.
			prevSame, hasPrevSame := existingByID[nr.ClipID]
			if !hasPrevSame && nr.Fingerprint == nil {
				if canonical, cerr := podcastCanonical(ogKindPodcastClip, nr.ClipID); cerr == nil {
					if prevObj, gerr := og.GetObject(ctx, canonical); gerr == nil && !prevObj.Tombstone {
						var prev podcastClipRow
						if json.Unmarshal(prevObj.Body, &prev) == nil {
							prevSame, hasPrevSame = prev, true
						}
					}
				}
			}
			if nr.Fingerprint == nil {
				if hasPrevSame && prevSame.Fingerprint != nil {
					if math.Abs((prevSame.Fingerprint.End-prevSame.Fingerprint.Start)-(nr.End-nr.Start)) <= 1 {
						preserveFP[nr.ClipID] = prevSame.Fingerprint
					} else {
						// Incoming unfingerprinted clip changed range on a fingerprinted
						// clip ID: keep the existing fingerprinted clip intact.
						skipWrite[nr.ClipID] = true
						continue
					}
				}
				blockedByFP := false
				for _, old := range existingRows {
					if old.ClipID != nr.ClipID && old.EpisodeID == nr.EpisodeID &&
						old.Start < nr.End && nr.Start < old.End && old.Fingerprint != nil {
						blockedByFP = true
						break
					}
				}
				if blockedByFP {
					// Never let an unfingerprinted clip supersede or sit beside an
					// overlapping fingerprinted clip for the same story+episode.
					skipWrite[nr.ClipID] = true
					continue
				}
			}
			if !have[nr.ClipID] {
				idx.Clips = append(idx.Clips, nr.ClipID)
				have[nr.ClipID] = true
				changed = true
			}
			for _, old := range existingRows {
				if old.ClipID != nr.ClipID && old.EpisodeID == nr.EpisodeID &&
					old.Start < nr.End && nr.Start < old.End {
					if nr.Fingerprint == nil && old.Fingerprint != nil {
						continue
					}
					if supersededOfRoute[route] == nil {
						supersededOfRoute[route] = map[string]bool{}
					}
					supersededOfRoute[route][old.ClipID] = true
				}
			}
		}
		if changed {
			if err := s.putPodcastIndex(ctx, og, key, idx, now); err != nil {
				return 0, err
			}
		}
	}
	written := 0
	var writtenClipCanonicals []string
	for _, row := range distinct {
		if skipWrite[row.ClipID] {
			continue
		}
		if s.podcastClipRowHook != nil {
			if err := s.podcastClipRowHook(row.ClipID); err != nil {
				return 0, err
			}
		}
		if row.Fingerprint == nil {
			if fp := preserveFP[row.ClipID]; fp != nil {
				row.Fingerprint = fp
			}
		}
		obj, err := podcastObject(ogKindPodcastClip, row.ClipID, row, map[string]any{
			"story_route": row.StoryRoute, "episode_id": row.EpisodeID, "matched_at": row.MatchedAt,
		}, now)
		if err != nil {
			return 0, err
		}
		if err := og.PutObject(corpusdWriter(ctx), obj); err != nil {
			return 0, err
		}
		writtenClipCanonicals = append(writtenClipCanonicals, obj.CanonicalID)
		written++
	}
	for route := range clipsOfRoute {
		key := "clips:" + route
		idx, err := s.getPodcastIndex(ctx, og, key)
		if err != nil {
			return 0, err
		}
		changed := false
		if drop := supersededOfRoute[route]; len(drop) > 0 {
			kept := make([]string, 0, len(idx.Clips))
			for _, id := range idx.Clips {
				if !drop[id] {
					kept = append(kept, id)
				} else {
					changed = true
				}
			}
			idx.Clips = kept
		}
		if len(idx.Clips) > podcastClipsPerStoryIndex {
			idx.Clips = idx.Clips[len(idx.Clips)-podcastClipsPerStoryIndex:]
			changed = true
		}
		if changed {
			if err := s.putPodcastIndex(ctx, og, key, idx, now); err != nil {
				return 0, err
			}
		}
	}
	s.podcastCache.reset()
	s.podcastPriority.reset()
	if len(writtenClipCanonicals) > 0 {
		s.store.NotePodcastClipsWritten(writtenClipCanonicals...)
	}
	return written, nil
}

// PrunePodcastClips permanently retires clips whose publisher enclosure
// answered 404 or 410. The request is validated whole before any write: every
// clip_id must match the clip id format and every status_code must be strictly
// 404 or 410, so a transient 403, 429, 5xx or timeout can never prune a live
// clip. Under podcastFeedMu each clip object is tombstoned, its id is removed
// from the story's clips:<route> index when present, and the public read cache
// is reset. A clip already missing or tombstoned is a safe no-op, so a repeat
// pass is idempotent. It returns the number of clips newly tombstoned.
func (s *Service) PrunePodcastClips(ctx context.Context, in []PodcastClipPruneIn) (int, error) {
	if len(in) == 0 || len(in) > podcastMaxClipPrunesPerRequest {
		return 0, podcastInvalid("a request carries 1 to %d clip prunes", podcastMaxClipPrunesPerRequest)
	}
	clean := make([]PodcastClipPruneIn, len(in))
	for i, p := range in {
		id := strings.TrimSpace(p.ClipID)
		if !podcastClipIDRe.MatchString(id) {
			return 0, podcastInvalid("clip %d: clip_id is not a valid clip id", i)
		}
		if p.StatusCode != http.StatusNotFound && p.StatusCode != http.StatusGone {
			return 0, podcastInvalid("clip %d: status_code must be 404 or 410", i)
		}
		clean[i] = PodcastClipPruneIn{ClipID: id, StatusCode: p.StatusCode}
	}
	og, err := s.podcastStore()
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	s.podcastFeedMu.Lock()
	defer s.podcastFeedMu.Unlock()
	mutated := false
	defer func() {
		if mutated {
			s.podcastCache.reset()
		}
	}()
	pruned := 0
	for _, p := range clean {
		canonical, err := podcastCanonical(ogKindPodcastClip, p.ClipID)
		if err != nil {
			return pruned, err
		}
		obj, err := og.GetObject(ctx, canonical)
		if err != nil {
			if isNotFound(err) {
				continue
			}
			return pruned, err
		}
		var row podcastClipRow
		decodeErr := json.Unmarshal(obj.Body, &row)
		if !obj.Tombstone {
			if decodeErr != nil {
				return pruned, fmt.Errorf("podcast clip %s: %w", p.ClipID, decodeErr)
			}
			obj.Tombstone = true
			obj.UpdatedAt = now
			if err := og.PutObject(corpusdWriter(ctx), obj); err != nil {
				return pruned, err
			}
			mutated = true
			pruned++
		}
		if decodeErr != nil || row.StoryRoute == "" {
			continue
		}
		key := "clips:" + row.StoryRoute
		idx, err := s.getPodcastIndex(ctx, og, key)
		if err != nil {
			return pruned, err
		}
		kept := make([]string, 0, len(idx.Clips))
		changed := false
		for _, id := range idx.Clips {
			if id == p.ClipID {
				changed = true
				continue
			}
			kept = append(kept, id)
		}
		if changed {
			idx.Clips = kept
			if err := s.putPodcastIndex(ctx, og, key, idx, now); err != nil {
				return pruned, err
			}
			mutated = true
		}
	}
	return pruned, nil
}

func truncatePodcast(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// CutQuote cuts a quote to at most max runes on a word boundary, never adding
// words: what is shown is a prefix of what was said.
func CutQuote(q string, max int) string {
	q = strings.Join(strings.Fields(q), " ")
	r := []rune(q)
	if len(r) <= max {
		return q
	}
	cut := max
	for cut > 0 && r[cut] != ' ' {
		cut--
	}
	if cut == 0 {
		cut = max
	}
	return strings.TrimSpace(string(r[:cut]))
}

// quoteInTranscript reports whether quote occurs, as words, in the segments of
// the transcript that overlap [start, end].
func quoteInTranscript(t *PodcastTranscript, start, end float64, quote string) bool {
	var parts []string
	for _, seg := range t.Segments {
		if seg.End > start-0.5 && seg.Start < end+0.5 {
			parts = append(parts, seg.Text)
		}
	}
	joined := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	return strings.Contains(joined, strings.Join(strings.Fields(quote), " "))
}
