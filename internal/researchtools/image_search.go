package researchtools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// Rights-permitted editorial image discovery and Texture's story image
// selection. Both call corpusd's internal routes from the computer's guest
// connection (rt.cfg.CorpusdURL): no model call, no AI image.

const (
	imageSearchPath      = "/internal/platform/images/search"
	imageViewPath        = "/internal/platform/images/view"
	publicationImagePath = "/internal/platform/publications/image"
	imageSearchMaxBytes  = 512 << 10
	imageViewMaxBytes    = 12 << 20
)

type ImageSearchRequest struct {
	OwnerID    string   `json:"owner_id"`
	ComputerID string   `json:"computer_id"`
	Query      string   `json:"query"`
	Entities   []string `json:"entities,omitempty"`
	Limit      int      `json:"limit,omitempty"`
}

type ImageViewRequest struct {
	OwnerID      string   `json:"owner_id"`
	ComputerID   string   `json:"computer_id"`
	CandidateIDs []string `json:"candidate_ids"`
}

type ImageViewItem struct {
	CandidateID   string `json:"candidate_id"`
	CorpusImageID string `json:"corpus_image_id"`
	Title         string `json:"title"`
	Description   string `json:"description,omitempty"`
	Caption       string `json:"caption,omitempty"`
	Alt           string `json:"alt,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	Rights        string `json:"rights"`
	License       string `json:"license,omitempty"`
	LicenseURL    string `json:"license_url,omitempty"`
	Attribution   string `json:"attribution"`
	Creator       string `json:"creator,omitempty"`
	SourceURL     string `json:"source_url,omitempty"`
	MIMEType      string `json:"mime_type"`
	DataBase64    string `json:"data_base64"`
}

type ImageViewError struct {
	CandidateID string `json:"candidate_id"`
	Error       string `json:"error"`
}

type ImageViewResult struct {
	Items  []ImageViewItem  `json:"items"`
	Errors []ImageViewError `json:"errors,omitempty"`
}

type editorialImageSearcher interface {
	SearchEditorialImages(ctx context.Context, req ImageSearchRequest) (json.RawMessage, error)
}

// SearchEditorialImages asks corpusd to search the eligible non-AI image
// corpus and Wikimedia Commons.
func (c *CorpusdCaptureSink) SearchEditorialImages(ctx context.Context, req ImageSearchRequest) (json.RawMessage, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("image search: corpusd URL is not configured")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out, err := c.postEditorialImage(ctx, c.BaseURL+imageSearchPath, raw, imageSearchMaxBytes)
	if err != nil {
		return nil, fmt.Errorf("image search: %w", err)
	}
	return json.RawMessage(out), nil
}

// ViewEditorialImages asks corpusd for web-variant bytes and verified metadata
// of 1..6 rights-permitted non-AI photographs so Research and Texture desks can
// inspect them visually in the next model turn.
func (c *CorpusdCaptureSink) ViewEditorialImages(ctx context.Context, req ImageViewRequest) (json.RawMessage, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("image view: corpusd URL is not configured")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out, err := c.postEditorialImage(ctx, c.BaseURL+imageViewPath, raw, imageViewMaxBytes)
	if err != nil {
		return nil, fmt.Errorf("image view: %w", err)
	}
	return json.RawMessage(out), nil
}

// StoryImage selects or refuses a hero image for the story version the body
// names (owner_id, computer_id, doc_id, action, candidate_id/alt_text/caption/
// label or reason).
func (c *CorpusdCaptureSink) StoryImage(ctx context.Context, req map[string]any) (json.RawMessage, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("story image: corpusd URL is not configured")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out, err := c.postEditorialImage(ctx, c.BaseURL+publicationImagePath, raw, imageSearchMaxBytes)
	if err != nil {
		return nil, fmt.Errorf("story image: %w", err)
	}
	return json.RawMessage(out), nil
}

func (c *CorpusdCaptureSink) postEditorialImage(ctx context.Context, target string, raw []byte, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("corpusd returned %d: %s", resp.StatusCode, strings.TrimSpace(string(out)))
	}
	if len(out) > int(limit) {
		return nil, fmt.Errorf("the answer is over %d bytes", limit)
	}
	return out, nil
}

func newImageSearchTool(deps Dependencies) toolregistry.Tool {
	type args struct {
		Query    string   `json:"query"`
		Entities []string `json:"entities,omitempty"`
		Limit    int      `json:"limit,omitempty"`
	}
	return toolregistry.Tool{Name: "image_search",
		Description: "Search the vetted, non-AI image corpus and Wikimedia Commons for real, rights-permitted photographs (CC0 / public domain, CC BY, CC BY-SA only, with creator and license) for a story topic, scene, event location, institution, subject or key person. Returns candidates (candidate_id, title, description/caption, width/height, license, attribution, creator, source_url, source, in_corpus, score), corpus_hits, commons_hits, rejected_rights and notes. A candidate is a lead to choose from, never a URL or credit to invent; pass a candidate_id to Texture.",
		Parameters: toolregistry.JSONSchemaObject(map[string]any{
			"query":    map[string]any{"type": "string", "description": "Topical search terms: subject, scene, event location, institution or person"},
			"entities": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional entity or subject names to include in the search"},
			"limit":    map[string]any{"type": "integer", "description": "Max candidates (default 6, at most 12)"},
		}, []string{"query"}, false),
		Func: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var in args
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", fmt.Errorf("decode image_search args: %w", err)
			}
			query := strings.TrimSpace(in.Query)
			if query == "" {
				return "", fmt.Errorf("image_search: query is required")
			}
			owner, computer, err := corpusScope(ctx, "image_search")
			if err != nil {
				return "", err
			}
			graceful := func(note string) (string, error) {
				log.Printf("image_search: unavailable owner=%s computer=%s query=%q err=%q",
					owner, computer, clipResearchLog(query, 160), note)
				return toolregistry.ResultJSON(map[string]any{
					"query": query, "candidates": []any{}, "corpus_hits": 0, "commons_hits": 0,
					"rejected_rights": 0, "note": note,
				})
			}
			searcher, ok := deps.Captures.(editorialImageSearcher)
			if !ok || deps.Captures == nil {
				return graceful("image search unavailable: the shared corpus store is not configured")
			}
			out, err := searcher.SearchEditorialImages(ctx, ImageSearchRequest{
				OwnerID: owner, ComputerID: computer, Query: query, Entities: in.Entities, Limit: in.Limit,
			})
			if err != nil {
				return graceful("image search unavailable: " + err.Error())
			}
			if !json.Valid(out) {
				return graceful("image search unavailable: corpusd answered invalid JSON")
			}
			return string(out), nil
		}}
}

func clipResearchLog(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
