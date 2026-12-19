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

// XConfig is the host-side X API bearer token.
type XConfig struct {
	BearerToken string
	APIBase     string
}

type XPublisher struct {
	cfg    XConfig
	client *http.Client
	now    func() time.Time
}

func NewXPublisher(cfg XConfig) *XPublisher {
	if strings.TrimSpace(cfg.APIBase) == "" {
		cfg.APIBase = "https://api.x.com"
	}
	return &XPublisher{cfg: cfg, client: distribution.BoundedHTTPClient(15 * time.Second), now: time.Now}
}

func XFromEnv() *XPublisher {
	return NewXPublisher(XConfig{BearerToken: strings.TrimSpace(os.Getenv("DISTRIBUTION_X_BEARER_TOKEN"))})
}

func (p *XPublisher) Platform() string { return distribution.PlatformX }

func (p *XPublisher) Configured() bool { return strings.TrimSpace(p.cfg.BearerToken) != "" }

func (p *XPublisher) Publish(ctx context.Context, req distribution.PublishRequest) (distribution.PublishResult, error) {
	var out distribution.PublishResult
	if !p.Configured() {
		return out, &distribution.NotConfiguredError{Platform: p.Platform()}
	}
	text := distribution.ComposePostText(req.Cut, 280)
	if text == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "empty post text"}
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	base := strings.TrimRight(strings.TrimSpace(p.cfg.APIBase), "/")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/2/tweets", bytes.NewReader(body))
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "request build failed"}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.BearerToken)
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "service unreachable"}
	}
	raw, err := distribution.ReadBoundedResponse(p.Platform(), resp)
	if err != nil {
		return out, err
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.Data.ID == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "post response invalid"}
	}
	out.PublishedRef = distribution.PublishedRef{
		PlatformPostID: created.Data.ID,
		URL:            "https://x.com/i/web/status/" + created.Data.ID,
		PublishedAt:    distribution.NowStamp(p.now().UTC()),
	}
	return out, nil
}
