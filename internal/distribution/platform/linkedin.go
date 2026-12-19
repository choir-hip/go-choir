package distplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
)

// LinkedInConfig is the host-side LinkedIn token and posting author URN
// (urn:li:person:... or urn:li:organization:...).
type LinkedInConfig struct {
	Token     string
	AuthorURN string
	APIBase   string
}

type LinkedInPublisher struct {
	cfg    LinkedInConfig
	client *http.Client
	now    func() time.Time
}

func NewLinkedInPublisher(cfg LinkedInConfig) *LinkedInPublisher {
	if strings.TrimSpace(cfg.APIBase) == "" {
		cfg.APIBase = "https://api.linkedin.com"
	}
	return &LinkedInPublisher{cfg: cfg, client: distribution.BoundedHTTPClient(15 * time.Second), now: time.Now}
}

func LinkedInFromEnv() *LinkedInPublisher {
	return NewLinkedInPublisher(LinkedInConfig{
		Token:     strings.TrimSpace(os.Getenv("DISTRIBUTION_LINKEDIN_TOKEN")),
		AuthorURN: strings.TrimSpace(os.Getenv("DISTRIBUTION_LINKEDIN_AUTHOR_URN")),
	})
}

func (p *LinkedInPublisher) Platform() string { return distribution.PlatformLinkedIn }

func (p *LinkedInPublisher) Configured() bool {
	return strings.TrimSpace(p.cfg.Token) != "" && strings.TrimSpace(p.cfg.AuthorURN) != ""
}

func (p *LinkedInPublisher) Publish(ctx context.Context, req distribution.PublishRequest) (distribution.PublishResult, error) {
	var out distribution.PublishResult
	if !p.Configured() {
		return out, &distribution.NotConfiguredError{Platform: p.Platform()}
	}
	text := distribution.ComposePostText(req.Cut, 3000)
	if text == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "empty post text"}
	}
	body, _ := json.Marshal(map[string]any{
		"author":     strings.TrimSpace(p.cfg.AuthorURN),
		"commentary": text,
		"visibility": "PUBLIC",
		"distribution": map[string]string{
			"feedDistribution": "MAIN_FEED",
		},
		"lifecycleState":            "PUBLISHED",
		"isReshareDisabledByAuthor": false,
	})
	base := strings.TrimRight(strings.TrimSpace(p.cfg.APIBase), "/")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/rest/posts", bytes.NewReader(body))
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "request build failed"}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.Token)
	httpReq.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	httpReq.Header.Set("LinkedIn-Version", "202401")
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "service unreachable"}
	}
	if _, err := distribution.ReadBoundedResponse(p.Platform(), resp); err != nil {
		return out, err
	}
	id := strings.TrimSpace(resp.Header.Get("x-restli-id"))
	if id == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Status: resp.StatusCode, Reason: "post id missing"}
	}
	out.PublishedRef = distribution.PublishedRef{
		PlatformPostID: id,
		URL:            "https://www.linkedin.com/feed/update/" + id,
		PublishedAt:    distribution.NowStamp(p.now().UTC()),
	}
	return out, nil
}
