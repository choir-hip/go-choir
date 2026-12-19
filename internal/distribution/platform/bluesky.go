package distplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
)

// BlueskyConfig is the host-side Bluesky credential pair. The password is an
// app password; it is never logged.
type BlueskyConfig struct {
	Handle      string
	AppPassword string
	PDSURL      string
}

// BlueskyPublisher posts a cut to Bluesky through the AT Protocol PDS XRPC.
type BlueskyPublisher struct {
	cfg    BlueskyConfig
	client *http.Client
	now    func() time.Time
}

func NewBlueskyPublisher(cfg BlueskyConfig) *BlueskyPublisher {
	if strings.TrimSpace(cfg.PDSURL) == "" {
		cfg.PDSURL = "https://bsky.social"
	}
	return &BlueskyPublisher{cfg: cfg, client: distribution.BoundedHTTPClient(15 * time.Second), now: time.Now}
}

func BlueskyFromEnv() *BlueskyPublisher {
	return NewBlueskyPublisher(BlueskyConfig{
		Handle:      strings.TrimSpace(os.Getenv("DISTRIBUTION_BLUESKY_HANDLE")),
		AppPassword: strings.TrimSpace(os.Getenv("DISTRIBUTION_BLUESKY_APP_PASSWORD")),
	})
}

func (p *BlueskyPublisher) Platform() string { return distribution.PlatformBluesky }

func (p *BlueskyPublisher) Configured() bool {
	return strings.TrimSpace(p.cfg.Handle) != "" && strings.TrimSpace(p.cfg.AppPassword) != ""
}

func (p *BlueskyPublisher) Publish(ctx context.Context, req distribution.PublishRequest) (distribution.PublishResult, error) {
	var out distribution.PublishResult
	if !p.Configured() {
		return out, &distribution.NotConfiguredError{Platform: p.Platform()}
	}
	base := strings.TrimRight(strings.TrimSpace(p.cfg.PDSURL), "/")
	loginBody, _ := json.Marshal(map[string]string{
		"identifier": strings.TrimSpace(p.cfg.Handle), "password": strings.TrimSpace(p.cfg.AppPassword),
	})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/xrpc/com.atproto.server.createSession", bytes.NewReader(loginBody))
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "request build failed"}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "service unreachable"}
	}
	raw, err := distribution.ReadBoundedResponse(p.Platform(), resp)
	if err != nil {
		return out, err
	}
	var session struct {
		AccessJWT string `json:"accessJwt"`
		Did       string `json:"did"`
	}
	if err := json.Unmarshal(raw, &session); err != nil || session.AccessJWT == "" || session.Did == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "login response invalid"}
	}
	text := distribution.ComposePostText(req.Cut, 300)
	if text == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "empty post text"}
	}
	now := p.now().UTC()
	record := map[string]any{
		"$type":     "app.bsky.feed.post",
		"text":      text,
		"createdAt": now.Format(time.RFC3339Nano),
	}
	postBody, _ := json.Marshal(map[string]any{
		"repo": session.Did, "collection": "app.bsky.feed.post", "record": record,
	})
	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/xrpc/com.atproto.repo.createRecord", bytes.NewReader(postBody))
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "request build failed"}
	}
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Authorization", "Bearer "+session.AccessJWT)
	postResp, err := p.client.Do(postReq)
	if err != nil {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "service unreachable"}
	}
	postRaw, err := distribution.ReadBoundedResponse(p.Platform(), postResp)
	if err != nil {
		return out, err
	}
	var created struct {
		URI string `json:"uri"`
		CID string `json:"cid"`
	}
	if err := json.Unmarshal(postRaw, &created); err != nil || created.URI == "" {
		return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "post response invalid"}
	}
	url := ""
	rkey := created.URI[strings.LastIndex(created.URI, "/")+1:]
	if rkey != "" {
		url = fmt.Sprintf("https://bsky.app/profile/%s/post/%s", session.Did, rkey)
	}
	out.PublishedRef = distribution.PublishedRef{
		PlatformPostID: created.URI, URL: url, PublishedAt: distribution.NowStamp(now),
	}
	return out, nil
}
