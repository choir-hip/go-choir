package researchtools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// podcastCitableCapMaxChars matches corpusd's max_chars ceiling so bounded
// podcast spans never silently truncate at the 8,000-char default.
const podcastCitableCapMaxChars = 16384

// PublishedPodcastBlock is one deterministic, quotable block of a featured
// podcast clip or bounded transcript span read directly from corpusd.
type PublishedPodcastBlock struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	StartSec *float64 `json:"start_sec,omitempty"`
	EndSec   *float64 `json:"end_sec,omitempty"`
	Text     string   `json:"text"`
}

// PublishedPodcastResult is corpusd's answer from
// GET /internal/platform/published/podcast.
type PublishedPodcastResult struct {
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
	URL             string                  `json:"url"`
	Truncated       bool                    `json:"truncated,omitempty"`
	Blocks          []PublishedPodcastBlock `json:"blocks"`
}

// PublishedPodcastReader reads featured-feed podcast clips and bounded
// transcript spans directly from corpusd without creating web_capture rows.
type PublishedPodcastReader interface {
	ReadPublishedPodcast(ctx context.Context, ref texturewrite.PublishedPodcastRef, maxChars int) (*PublishedPodcastResult, json.RawMessage, error)
}

// ReadPublishedPodcast fetches a featured podcast clip or bounded transcript
// span from corpusd's GET /internal/platform/published/podcast route.
func (c *CorpusdCaptureSink) ReadPublishedPodcast(ctx context.Context, ref texturewrite.PublishedPodcastRef, maxChars int) (*PublishedPodcastResult, json.RawMessage, error) {
	if c == nil || c.BaseURL == "" {
		return nil, nil, fmt.Errorf("published podcast reader: corpusd URL is not configured")
	}
	query := url.Values{}
	switch {
	case ref.IsClip():
		id := strings.TrimSpace(ref.ClipID)
		if id == "" {
			id = strings.TrimSpace(ref.CanonicalID)
		}
		if id == "" {
			return nil, nil, fmt.Errorf("published podcast reader: empty clip reference")
		}
		query.Set("clip_id", id)
	case ref.IsTranscriptSpan():
		query.Set("episode_id", ref.EpisodeID)
		query.Set("start", strconv.FormatFloat(ref.StartSec, 'f', -1, 64))
		query.Set("end", strconv.FormatFloat(ref.EndSec, 'f', -1, 64))
	default:
		return nil, nil, fmt.Errorf("published podcast reader: unbounded or invalid podcast reference")
	}
	if maxChars > 0 {
		query.Set("max_chars", strconv.Itoa(maxChars))
	}
	target := c.BaseURL + "/internal/platform/published/podcast?" + query.Encode()
	raw, err := c.get(ctx, target, 16<<20)
	if err != nil {
		return nil, nil, fmt.Errorf("published podcast reader: %w", err)
	}
	var res PublishedPodcastResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, nil, fmt.Errorf("published podcast reader: decode: %w", err)
	}
	return &res, json.RawMessage(raw), nil
}

func formatPodcastCaptureTitle(show, episodeTitle string) string {
	show = strings.TrimSpace(show)
	episodeTitle = strings.TrimSpace(episodeTitle)
	if show != "" && episodeTitle != "" {
		if strings.HasPrefix(strings.ToLower(episodeTitle), strings.ToLower(show)) {
			return episodeTitle
		}
		return show + " — " + episodeTitle
	}
	return firstNonEmptyString(episodeTitle, show)
}
