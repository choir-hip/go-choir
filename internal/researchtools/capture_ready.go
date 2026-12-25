package researchtools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// CaptureReady mirrors platform.ReadyCapture for the Capture Router's Store B
// ready-capture read. The ready list is additive: an older corpusd ignores
// ready and returns no ready object, which the caller reads as unavailable.
type CaptureReady struct {
	CaptureID string `json:"capture_id"`
	Title     string `json:"title"`
	Lead      string `json:"lead,omitempty"`
	Outlet    string `json:"outlet,omitempty"`
	Language  string `json:"language,omitempty"`
	FetchedAt string `json:"fetched_at,omitempty"`
	Vector    string `json:"vector"`
	// URL, SourceID, Labels and the search tags are part of the ready answer
	// so the Capture Router preserves source identity and loop-proofing.
	// Labels is a pointer so a missing or null labels field (an old corpusd or
	// an unreadable capture) fails closed; a present [] is a verified public
	// capture.
	URL                   string    `json:"url,omitempty"`
	SourceID              string    `json:"source_id,omitempty"`
	Labels                *[]string `json:"labels"`
	SearchLineageID       string    `json:"search_lineage_id,omitempty"`
	SearchDiscovered      bool      `json:"search_discovered,omitempty"`
	SearchProvenanceKnown bool      `json:"search_provenance_known"`
}

// CaptureReadyList is the ready object of a neighbours answer.
type CaptureReadyList struct {
	Captures []CaptureReady `json:"captures"`
	Waiting  int            `json:"waiting"`
	Scanned  int            `json:"scanned"`
	More     bool           `json:"more"`
}

// CaptureReadyAnswer is the answer of the ready-list request.
type CaptureReadyAnswer struct {
	Ready *CaptureReadyList `json:"ready,omitempty"`
}

// CaptureReadyLister is a capture sink that answers the Store B ready-capture
// list (platform.CaptureReadyList). A sink that does not leaves the Capture
// Router to the event flush's own inputs.
type CaptureReadyLister interface {
	CaptureReadyList(ctx context.Context, ownerID, computerID, since string, limit int) (CaptureReadyAnswer, error)
}

// CaptureReadyList asks corpusd's neighbours route with ready:true for this
// computer's captures that are ready to be judged.
func (c *CorpusdCaptureSink) CaptureReadyList(ctx context.Context, ownerID, computerID, since string, limit int) (CaptureReadyAnswer, error) {
	var out CaptureReadyAnswer
	if c == nil || c.BaseURL == "" {
		return out, fmt.Errorf("capture ready list: corpusd URL is not configured")
	}
	payload, err := json.Marshal(map[string]any{
		"owner_id": ownerID, "computer_id": computerID,
		"ready": true, "ready_since": since, "ready_limit": limit,
		// The caller reads the captures alone (CaptureReadyAnswer).
		"ready_bare": true,
	})
	if err != nil {
		return out, fmt.Errorf("capture ready list: %w", err)
	}
	body, err := c.do(ctx, http.MethodPost, c.BaseURL+"/internal/platform/captures/neighbours", payload, 32<<20)
	if err != nil {
		return out, fmt.Errorf("capture ready list: %w", err)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, fmt.Errorf("capture ready list: decode: %w", err)
	}
	return out, nil
}
