package distplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
)

// MastodonConfig is one Mastodon instance and its access token.
type MastodonConfig struct {
	Instance string
	Token    string
}

type MastodonPublisher struct {
	cfg    MastodonConfig
	client *http.Client
	now    func() time.Time
}

func NewMastodonPublisher(cfg MastodonConfig) *MastodonPublisher {
	cfg.Instance = strings.TrimRight(strings.TrimSpace(cfg.Instance), "/")
	return &MastodonPublisher{cfg: cfg, client: distribution.BoundedHTTPClient(15 * time.Second), now: time.Now}
}

func MastodonFromEnv() *MastodonPublisher {
	return NewMastodonPublisher(MastodonConfig{
		Instance: strings.TrimSpace(os.Getenv("DISTRIBUTION_MASTODON_INSTANCE")),
		Token:    strings.TrimSpace(os.Getenv("DISTRIBUTION_MASTODON_TOKEN")),
	})
}

func (p *MastodonPublisher) Platform() string { return distribution.PlatformMastodon }

func (p *MastodonPublisher) Configured() bool {
	if strings.TrimSpace(p.cfg.Instance) == "" || strings.TrimSpace(p.cfg.Token) == "" {
		return false
	}
	u, err := url.Parse(p.cfg.Instance)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1")
}

func (p *MastodonPublisher) Publish(ctx context.Context, req distribution.PublishRequest) (distribution.PublishResult, error) {
	var out distribution.PublishResult
	if !p.Configured() {
		return out, &distribution.NotConfiguredError{Platform: p.Platform()}
	}
	text := distribution.ComposePostText(req.Cut, 500)
	if text == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "empty post text"}
	}
	body, _ := json.Marshal(map[string]any{"status": text, "visibility": "public"})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.Instance+"/api/v1/statuses", bytes.NewReader(body))
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "request build failed"}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.Token)
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "service unreachable"}
	}
	raw, err := distribution.ReadBoundedResponse(p.Platform(), resp)
	if err != nil {
		return out, err
	}
	var created struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "post response invalid"}
	}
	if created.URL != "" && !strings.HasPrefix(created.URL, "https://") && !strings.HasPrefix(created.URL, "http://127.0.0.1") && !strings.HasPrefix(created.URL, "http://localhost") {
		created.URL = ""
	}
	out.PublishedRef = distribution.PublishedRef{
		PlatformPostID: created.ID, URL: created.URL, PublishedAt: distribution.NowStamp(p.now().UTC()),
	}
	return out, nil
}
