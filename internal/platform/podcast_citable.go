package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

const (
	// PublishedPodcastPath serves bounded reads of featured-feed podcast clips
	// and timestamp-bounded transcript spans to internal callers and bound guests.
	PublishedPodcastPath = "/internal/platform/published/podcast"

	podcastCitableDefaultMaxChars = 8000
	podcastCitableCapMaxChars     = 16384
)

var errPodcastNotReadable = errors.New("podcast source not readable")

// PublishedPodcastBlock is one deterministic, quotable block of a featured
// podcast clip or bounded transcript span.
type PublishedPodcastBlock struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	StartSec *float64 `json:"start_sec,omitempty"`
	EndSec   *float64 `json:"end_sec,omitempty"`
	Text     string   `json:"text"`
}

// PublishedPodcastQuery selects either one podcast clip (clip_id) or one
// timestamp-bounded transcript span (episode_id + start + end).
type PublishedPodcastQuery struct {
	ClipID    string
	EpisodeID string
	Start     *float64
	End       *float64
	MaxChars  int
}

// PublishedPodcastResponse is the corpus-native read served at
// GET /internal/platform/published/podcast. It never dumps a full transcript
// and never serves non-featured (private subscribed) feeds.
type PublishedPodcastResponse struct {
	SourceKind      string                  `json:"source_kind"`
	CanonicalID     string                  `json:"canonical_id"`
	VersionHash     string                  `json:"version_hash"`
	ClipID          string                  `json:"clip_id,omitempty"`
	EpisodeID       string                  `json:"episode_id"`
	Show            string                  `json:"show"`
	EpisodeTitle    string                  `json:"episode_title"`
	PublishedAt     string                  `json:"published_at,omitempty"`
	FeedURL         string                  `json:"feed_url"`
	AudioURL        string                  `json:"audio_url"`
	DurationSeconds float64                 `json:"duration_seconds,omitempty"`
	StartSec        float64                 `json:"start_sec"`
	EndSec          float64                 `json:"end_sec"`
	Quote           string                  `json:"quote,omitempty"`
	Fingerprint     *podcastfp.ClipRecord   `json:"fingerprint,omitempty"`
	URL             string                  `json:"url"`
	Truncated       bool                    `json:"truncated,omitempty"`
	Blocks          []PublishedPodcastBlock `json:"blocks"`
}

type canonicalPodcastClip struct {
	canonicalID           string
	contentHash           string
	transcriptCanonicalID string
	row                   podcastClipRow
	ep                    PodcastEpisode
	tr                    *PodcastTranscript
}

type canonicalPodcastTranscript struct {
	canonicalID string
	contentHash string
	tr          PodcastTranscript
	ep          PodcastEpisode
}

func isPodcastClipCanonicalID(id string) bool {
	kind, _, _, err := objectgraph.ParseCanonicalID(id)
	return err == nil && kind == ogKindPodcastClip
}

func isPodcastTranscriptCanonicalID(id string) bool {
	kind, _, _, err := objectgraph.ParseCanonicalID(id)
	return err == nil && kind == ogKindPodcastTranscript
}

func isPodcastPseudoURI(raw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "podcast:")
}

func floatPtr(v float64) *float64 { return &v }

func formatPodcastRefTitle(show, episodeTitle string) string {
	show = strings.TrimSpace(show)
	episodeTitle = strings.TrimSpace(episodeTitle)
	if show != "" && episodeTitle != "" {
		if strings.HasPrefix(strings.ToLower(episodeTitle), strings.ToLower(show)) {
			return episodeTitle
		}
		return show + " — " + episodeTitle
	}
	return firstNonEmpty(episodeTitle, show)
}

func parsePodcastSegmentCID(cid string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(cid), "seg:")
	if !ok || rest == "" {
		return 0, false
	}
	if len(rest) > 1 && rest[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func (s *Service) readCanonicalPodcastClip(ctx context.Context, og *ObjectGraphStore, idOrCanonical string) (*canonicalPodcastClip, error) {
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	id := strings.TrimSpace(idOrCanonical)
	if id == "" {
		return nil, errPodcastNotReadable
	}
	canonical := id
	if !isPodcastClipCanonicalID(id) {
		var err error
		canonical, err = podcastCanonical(ogKindPodcastClip, id)
		if err != nil {
			return nil, errPodcastNotReadable
		}
	}
	obj, err := og.GetObject(ctx, canonical)
	if err != nil {
		if isNotFound(err) {
			return nil, errPodcastNotReadable
		}
		return nil, err
	}
	if obj.ObjectKind != ogKindPodcastClip || obj.Tombstone || obj.OwnerID != podcastOwner {
		return nil, errPodcastNotReadable
	}
	var row podcastClipRow
	if err := json.Unmarshal(obj.Body, &row); err != nil {
		return nil, errPodcastNotReadable
	}
	ep, err := s.getPodcastEpisode(ctx, og, row.EpisodeID)
	if err != nil {
		return nil, err
	}
	if ep == nil {
		return nil, errPodcastNotReadable
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, err
	}
	norm, nerr := NormalizeFeedURL(ep.FeedURL)
	if nerr != nil || !featured[norm] {
		return nil, errPodcastNotReadable
	}
	transcriptCanonical, err := podcastCanonical(ogKindPodcastTranscript, ep.EpisodeID)
	if err != nil {
		return nil, err
	}
	tr, _, err := s.readActivePodcastTranscript(ctx, og, row.EpisodeID)
	if err != nil {
		return nil, err
	}
	return &canonicalPodcastClip{
		canonicalID:           obj.CanonicalID,
		contentHash:           obj.ContentHash,
		transcriptCanonicalID: transcriptCanonical,
		row:                   row,
		ep:                    *ep,
		tr:                    tr,
	}, nil
}

// readActivePodcastTranscript returns an episode's transcript only when the
// stored object exists, is active (not tombstoned), has kind
// choir.podcast_transcript, and belongs to podcastOwner. Storage errors are
// propagated instead of swallowed.
func (s *Service) readActivePodcastTranscript(ctx context.Context, og *ObjectGraphStore, episodeID string) (*PodcastTranscript, string, error) {
	canonical, err := podcastCanonical(ogKindPodcastTranscript, episodeID)
	if err != nil {
		return nil, "", nil
	}
	obj, err := og.GetObject(ctx, canonical)
	if err != nil {
		if isNotFound(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	if obj.ObjectKind != ogKindPodcastTranscript || obj.Tombstone || obj.OwnerID != podcastOwner {
		return nil, "", nil
	}
	var tr PodcastTranscript
	if err := json.Unmarshal(obj.Body, &tr); err != nil {
		return nil, "", err
	}
	return &tr, obj.CanonicalID, nil
}

func (s *Service) readCanonicalPodcastTranscript(ctx context.Context, og *ObjectGraphStore, idOrEpisodeID string) (*canonicalPodcastTranscript, error) {
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	id := strings.TrimSpace(idOrEpisodeID)
	if id == "" {
		return nil, errPodcastNotReadable
	}
	canonical := id
	if !isPodcastTranscriptCanonicalID(id) {
		var err error
		canonical, err = podcastCanonical(ogKindPodcastTranscript, id)
		if err != nil {
			return nil, errPodcastNotReadable
		}
	}
	obj, err := og.GetObject(ctx, canonical)
	if err != nil {
		if isNotFound(err) {
			return nil, errPodcastNotReadable
		}
		return nil, err
	}
	if obj.ObjectKind != ogKindPodcastTranscript || obj.Tombstone || obj.OwnerID != podcastOwner {
		return nil, errPodcastNotReadable
	}
	var tr PodcastTranscript
	if err := json.Unmarshal(obj.Body, &tr); err != nil {
		return nil, errPodcastNotReadable
	}
	ep, err := s.getPodcastEpisode(ctx, og, tr.EpisodeID)
	if err != nil {
		return nil, err
	}
	if ep == nil {
		return nil, errPodcastNotReadable
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, err
	}
	norm, nerr := NormalizeFeedURL(ep.FeedURL)
	if nerr != nil || !featured[norm] {
		return nil, errPodcastNotReadable
	}
	return &canonicalPodcastTranscript{
		canonicalID: obj.CanonicalID,
		contentHash: obj.ContentHash,
		tr:          tr,
		ep:          *ep,
	}, nil
}

// podcastOverlapBlocks extracts transcript segments overlapping [start, end],
// preserving each segment's true slice index in tr.Segments as "seg:<idx>".
func podcastOverlapBlocks(tr *PodcastTranscript, start, end float64, maxChars int) ([]PublishedPodcastBlock, bool) {
	if tr == nil || len(tr.Segments) == 0 {
		return nil, false
	}
	blocks := make([]PublishedPodcastBlock, 0)
	chars := 0
	truncated := false
	for i, seg := range tr.Segments {
		if seg.End <= start || seg.Start >= end {
			continue
		}
		if maxChars <= 0 || chars+len(seg.Text) > maxChars {
			truncated = true
			break
		}
		blocks = append(blocks, PublishedPodcastBlock{
			ID:       fmt.Sprintf("seg:%d", i),
			Kind:     "transcript_segment",
			StartSec: floatPtr(seg.Start),
			EndSec:   floatPtr(seg.End),
			Text:     seg.Text,
		})
		chars += len(seg.Text)
	}
	return blocks, truncated
}

// ReadPublishedPodcast returns one featured podcast clip or one bounded
// timestamp range of a featured episode's transcript without creating any
// web_capture row.
func (s *Service) ReadPublishedPodcast(ctx context.Context, q PublishedPodcastQuery) (*PublishedPodcastResponse, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	clipID := strings.TrimSpace(q.ClipID)
	episodeID := strings.TrimSpace(q.EpisodeID)
	if clipID != "" && (episodeID != "" || q.Start != nil || q.End != nil) {
		return nil, podcastInvalid("clip_id cannot be combined with episode_id, start, or end")
	}
	if clipID == "" && episodeID == "" {
		return nil, podcastInvalid("clip_id or episode_id is required")
	}
	maxChars := q.MaxChars
	if maxChars <= 0 {
		maxChars = podcastCitableDefaultMaxChars
	}
	if maxChars > podcastCitableCapMaxChars {
		maxChars = podcastCitableCapMaxChars
	}

	if clipID != "" {
		clip, err := s.readCanonicalPodcastClip(ctx, og, clipID)
		if err != nil {
			return nil, err
		}
		// A clip was cut for a story and is public only while that story is.
		public, err := s.filterPublicRoutes(ctx, og, []string{clip.row.StoryRoute})
		if err != nil {
			return nil, err
		}
		if len(public) == 0 {
			return nil, errPodcastNotReadable
		}
		blocks := []PublishedPodcastBlock{{
			ID:       "clip:0",
			Kind:     "podcast_clip",
			StartSec: floatPtr(clip.row.Start),
			EndSec:   floatPtr(clip.row.End),
			Text:     clip.row.Quote,
		}}
		remaining := maxChars - len(clip.row.Quote)
		segBlocks, truncated := podcastOverlapBlocks(clip.tr, clip.row.Start, clip.row.End, remaining)
		if len(segBlocks) > 0 {
			blocks = append(blocks, segBlocks...)
		}
		publishedAt := ""
		if !clip.ep.Published.IsZero() {
			publishedAt = clip.ep.Published.UTC().Format(time.RFC3339)
		}
		return &PublishedPodcastResponse{
			SourceKind:      "podcast_clip",
			CanonicalID:     clip.canonicalID,
			VersionHash:     clip.contentHash,
			ClipID:          clip.row.ClipID,
			EpisodeID:       clip.ep.EpisodeID,
			Show:            clip.ep.Show,
			EpisodeTitle:    clip.ep.Title,
			PublishedAt:     publishedAt,
			FeedURL:         clip.ep.FeedURL,
			AudioURL:        clip.ep.EnclosureURL,
			DurationSeconds: clip.ep.DurationSeconds,
			StartSec:        clip.row.Start,
			EndSec:          clip.row.End,
			Quote:           clip.row.Quote,
			Fingerprint:     clip.row.Fingerprint,
			URL:             "podcast:clip:" + clip.row.ClipID,
			Truncated:       truncated,
			Blocks:          blocks,
		}, nil
	}

	if q.Start == nil || q.End == nil {
		return nil, podcastInvalid("start and end are required with episode_id")
	}
	if err := finiteSeconds("start", *q.Start); err != nil {
		return nil, err
	}
	if err := finiteSeconds("end", *q.End); err != nil {
		return nil, err
	}
	d, ok := exactDurationInBounds(*q.Start, *q.End)
	if !ok {
		return nil, podcastInvalid("%.1f seconds is outside %.0f to %.0f", d, podcastClipMinSeconds, podcastClipMaxSeconds)
	}
	tr, err := s.readCanonicalPodcastTranscript(ctx, og, episodeID)
	if err != nil {
		return nil, err
	}
	limit := math.Max(tr.ep.DurationSeconds, tr.tr.FileSeconds)
	if limit == 0 {
		limit = tr.tr.AudioSeconds
	}
	if limit > 0 && *q.End > limit+5 {
		return nil, podcastInvalid("end %.1f exceeds episode duration %.1f", *q.End, limit)
	}
	blocks, truncated := podcastOverlapBlocks(&tr.tr, *q.Start, *q.End, maxChars)
	if blocks == nil {
		blocks = []PublishedPodcastBlock{}
	}
	publishedAt := ""
	if !tr.ep.Published.IsZero() {
		publishedAt = tr.ep.Published.UTC().Format(time.RFC3339)
	}
	return &PublishedPodcastResponse{
		SourceKind:      "podcast_transcript",
		CanonicalID:     tr.canonicalID,
		VersionHash:     tr.contentHash,
		EpisodeID:       tr.ep.EpisodeID,
		Show:            tr.ep.Show,
		EpisodeTitle:    tr.ep.Title,
		PublishedAt:     publishedAt,
		FeedURL:         tr.ep.FeedURL,
		AudioURL:        tr.ep.EnclosureURL,
		DurationSeconds: tr.ep.DurationSeconds,
		StartSec:        *q.Start,
		EndSec:          *q.End,
		URL:             fmt.Sprintf("podcast:ep:%s#t=%d-%d", tr.ep.EpisodeID, int(math.Round(*q.Start*1000)), int(math.Round(*q.End*1000))),
		Truncated:       truncated,
		Blocks:          blocks,
	}, nil
}

// exactDurationInBounds checks podcastClipMinSeconds <= end-start <=
// podcastClipMaxSeconds using exact decimal rationals so IEEE-754 drift (e.g.
// 8.008 - 3.008 = 4.999999999999999) never refuses an exact boundary span.
func exactDurationInBounds(start, end float64) (float64, bool) {
	sr, ok1 := new(big.Rat).SetString(strconv.FormatFloat(start, 'f', -1, 64))
	er, ok2 := new(big.Rat).SetString(strconv.FormatFloat(end, 'f', -1, 64))
	if !ok1 || !ok2 {
		return end - start, false
	}
	diff := new(big.Rat).Sub(er, sr)
	minR := big.NewRat(int64(podcastClipMinSeconds), 1)
	maxR := big.NewRat(int64(podcastClipMaxSeconds), 1)
	f, _ := diff.Float64()
	return f, diff.Cmp(minR) >= 0 && diff.Cmp(maxR) <= 0
}

// HandleInternalPublishedPodcast serves GET /internal/platform/published/podcast.
// Admits a host-internal caller or any bound guest (same rule as
// published/story); serves only featured-feed clips and bounded spans.
func (h *Handler) HandleInternalPublishedPodcast(w http.ResponseWriter, r *http.Request) {
	if !h.admitPublishedRead(w, r) {
		return
	}
	q := r.URL.Query()
	parseFloat := func(key string) (*float64, bool) {
		raw := strings.TrimSpace(q.Get(key))
		if raw == "" {
			return nil, true
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: key + " must be a number"})
			return nil, false
		}
		return &v, true
	}
	start, ok := parseFloat("start")
	if !ok {
		return
	}
	end, ok := parseFloat("end")
	if !ok {
		return
	}
	maxChars := 0
	if raw := strings.TrimSpace(q.Get("max_chars")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "max_chars must be a non-negative integer"})
			return
		}
		maxChars = n
	}
	out, err := h.service.ReadPublishedPodcast(r.Context(), PublishedPodcastQuery{
		ClipID:    strings.TrimSpace(q.Get("clip_id")),
		EpisodeID: strings.TrimSpace(q.Get("episode_id")),
		Start:     start,
		End:       end,
		MaxChars:  maxChars,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrPodcastInvalid):
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		case errors.Is(err, errPodcastNotReadable):
			writeJSON(w, http.StatusNotFound, apiError{Error: err.Error()})
		default:
			log.Printf("corpusd: read published podcast: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read published podcast"})
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}
