package researchtools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// PublishedStoryBlock is one deterministic, quotable block of an active public
// published story read directly from the corpus.
type PublishedStoryBlock struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`
	Text string `json:"text"`
}

// PublishedStoryResult is corpusd's answer from
// GET /internal/platform/published/story.
type PublishedStoryResult struct {
	SourceKind           string                `json:"source_kind"`
	PublicationID        string                `json:"publication_id"`
	PublicationVersionID string                `json:"publication_version_id"`
	SourceDocID          string                `json:"source_doc_id,omitempty"`
	MergedInto           string                `json:"merged_into,omitempty"`
	ManifestHash         string                `json:"manifest_hash"`
	Revision             int                   `json:"revision"`
	RoutePath            string                `json:"route_path"`
	PermalinkPath        string                `json:"permalink_path"`
	URL                  string                `json:"url"`
	Title                string                `json:"title"`
	PublishedAt          string                `json:"published_at,omitempty"`
	BlockCount           int                   `json:"block_count"`
	FromBlock            int                   `json:"from_block"`
	NextBlock            int                   `json:"next_block,omitempty"`
	Blocks               []PublishedStoryBlock `json:"blocks"`
}

// PublishedStoryReader reads active public published stories directly from the
// corpus without creating web_capture rows or fetching over external HTTP.
type PublishedStoryReader interface {
	ReadPublishedStory(ctx context.Context, ref texturewrite.PublishedStoryRef, fromBlock, maxChars int) (*PublishedStoryResult, json.RawMessage, error)
}

// ReadPublishedStory fetches paginated quotable blocks of an own published
// story from corpusd's GET /internal/platform/published/story route.
func (c *CorpusdCaptureSink) ReadPublishedStory(ctx context.Context, ref texturewrite.PublishedStoryRef, fromBlock, maxChars int) (*PublishedStoryResult, json.RawMessage, error) {
	if c == nil || c.BaseURL == "" {
		return nil, nil, fmt.Errorf("published story reader: corpusd URL is not configured")
	}
	query := url.Values{}
	if ref.VersionID != "" {
		query.Set("version_id", ref.VersionID)
	} else if ref.Route != "" {
		query.Set("route", ref.Route)
	} else if ref.PublicationID != "" {
		query.Set("publication_id", ref.PublicationID)
	} else {
		return nil, nil, fmt.Errorf("published story reader: empty reference")
	}
	if ref.Revision > 0 {
		query.Set("revision", strconv.Itoa(ref.Revision))
	}
	if fromBlock > 0 {
		query.Set("from_block", strconv.Itoa(fromBlock))
	}
	if maxChars > 0 {
		query.Set("max_chars", strconv.Itoa(maxChars))
	}
	target := c.BaseURL + "/internal/platform/published/story?" + query.Encode()
	raw, err := c.get(ctx, target, 16<<20)
	if err != nil {
		return nil, nil, fmt.Errorf("published story reader: %w", err)
	}
	var res PublishedStoryResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, nil, fmt.Errorf("published story reader: decode: %w", err)
	}
	return &res, json.RawMessage(raw), nil
}
