package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

type imageGateway struct {
	url    string
	client *http.Client
}

func newImageGateway(base string) *imageGateway {
	if strings.TrimSpace(base) == "" {
		return nil
	}
	return &imageGateway{
		url: strings.TrimRight(strings.TrimSpace(base), "/") + provider.HostImageGenerationPath,
		client: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

func (g *imageGateway) generate(ctx context.Context, prompt string) (provider.ImageGenResult, error) {
	var result provider.ImageGenResult
	if g == nil {
		return result, errImageGatewayUnavailable
	}
	body, err := json.Marshal(provider.ImageGenRequest{Prompt: prompt, Width: 1024, Height: 1024})
	if err != nil {
		return result, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(body))
	if err != nil {
		return result, errImageGatewayUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Choir-Host-Caller", provider.ImageCorpusCaller)
	hostauth.MarkInternal(req)
	resp, err := g.client.Do(req)
	if err != nil {
		return result, errImageGatewayUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, errImageGatewayUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, provider.MaxImageGenerationResponseBytes+1))
	if err != nil || len(data) > provider.MaxImageGenerationResponseBytes || json.Unmarshal(data, &result) != nil {
		return result, errImageGatewayUnavailable
	}
	mime := provider.SniffImageType(result.Data)
	if len(result.Data) > provider.MaxImageInputBytes || mime == "" || mime != result.MediaType {
		return provider.ImageGenResult{}, errImageGatewayUnavailable
	}
	return result, nil
}
