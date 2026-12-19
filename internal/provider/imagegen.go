package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

const (
	HostImageGenerationPath = "/provider/v1/host/images/generations"
	ImageCorpusCaller       = "corpusd-image-corpus"
	// Image responses carry one base64 image and small JSON metadata.
	MaxImageGenerationResponseBytes = 4*((MaxImageInputBytes+2)/3) + 64*1024
)

type ImageGenRequest struct {
	Prompt string `json:"prompt"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Model  string `json:"model,omitempty"`
	Seed   *int64 `json:"seed,omitempty"`
}

type ImageGenResult struct {
	Data      []byte   `json:"data_base64"`
	MediaType string   `json:"media_type"`
	Model     string   `json:"model"`
	Provider  string   `json:"provider"`
	RequestID string   `json:"id,omitempty"`
	Usage     Usage    `json:"-"`
	CostUSD   *float64 `json:"-"`
}

type ImageGenProvider interface {
	Name() string
	IsReal() bool
	Generate(context.Context, ImageGenRequest) (*ImageGenResult, error)
}

// OpenRouterImageProvider uses the credential and transport configuration
// shared with OpenRouter chat. Generation uses the dedicated Images API.
type OpenRouterImageProvider struct{ client *OpenRouterProvider }

func NewOpenRouterImageProviderFromEnv(model string) (*OpenRouterImageProvider, error) {
	client, err := NewOpenRouterProviderFromEnv(model)
	if err != nil {
		return nil, err
	}
	client.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &OpenRouterImageProvider{client: client}, nil
}

func (p *OpenRouterImageProvider) Name() string { return p.client.Name() }
func (p *OpenRouterImageProvider) IsReal() bool { return p.client.IsReal() }

func (p *OpenRouterImageProvider) Generate(ctx context.Context, in ImageGenRequest) (*ImageGenResult, error) {
	body, err := json.Marshal(struct {
		Model          string `json:"model"`
		Prompt         string `json:"prompt"`
		Size           string `json:"size"`
		Seed           *int64 `json:"seed,omitempty"`
		ResponseFormat string `json:"response_format"`
		N              int    `json:"n"`
	}{
		Model:          effectiveModel(in.Model, p.client.modelID),
		Prompt:         in.Prompt,
		Size:           strconv.Itoa(in.Width) + "x" + strconv.Itoa(in.Height),
		Seed:           in.Seed,
		ResponseFormat: "b64_json",
		N:              1,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.client.baseURL+"/images", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.client.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OpenRouter image generation returned HTTP %d", resp.StatusCode)
	}
	var out struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Data  []struct {
			Image []byte `json:"b64_json"`
		} `json:"data"`
		Usage struct {
			Cost   *float64 `json:"cost"`
			Input  int      `json:"prompt_tokens"`
			Output int      `json:"completion_tokens"`
		} `json:"usage"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageGenerationResponseBytes+1))
	if err != nil || len(raw) > MaxImageGenerationResponseBytes || json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("OpenRouter returned an invalid image response")
	}
	result := &ImageGenResult{
		Model: effectiveModel(out.Model, effectiveModel(in.Model, p.client.modelID)), Provider: p.Name(), RequestID: out.ID,
		Usage: Usage{InputTokens: max(0, out.Usage.Input), OutputTokens: max(0, out.Usage.Output)}, CostUSD: out.Usage.Cost,
	}
	if len(out.Data) != 1 || len(out.Data[0].Image) > MaxImageInputBytes {
		return result, errors.New("OpenRouter did not return one bounded image")
	}
	result.Data = out.Data[0].Image
	result.MediaType = SniffImageType(result.Data)
	if result.MediaType == "" {
		return result, errors.New("OpenRouter returned unsupported image bytes")
	}
	return result, nil
}
