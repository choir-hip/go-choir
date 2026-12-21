package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const (
	HostImageGenerationPath = "/provider/v1/host/images/generations"
	ImageCorpusCaller       = "corpusd-image-corpus"
	// Image responses carry one base64 image and small JSON metadata.
	MaxImageGenerationResponseBytes = 4*((MaxImageInputBytes+2)/3) + 64*1024
)

type ImageGenRequest struct {
	Prompt  string `json:"prompt"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Model   string `json:"model,omitempty"`
	Quality string `json:"quality,omitempty"`
	Seed    *int64 `json:"seed,omitempty"`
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

// ParseImageModelSpec parses a "provider/model" image model spec. Known Choir
// provider prefixes (chatgpt, openrouter, synthetic, river, opencode-go,
// opencode-zen) select that provider; any other value defaults to openrouter
// so bare OpenRouter model IDs like "google/gemini-2.5-flash-image" keep
// working unchanged.
func ParseImageModelSpec(raw string) (providerName, modelID string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	if prefix, rest, ok := strings.Cut(trimmed, "/"); ok {
		switch strings.ToLower(strings.TrimSpace(prefix)) {
		case "chatgpt", "openrouter", "synthetic", "river", "opencode-go", "opencode-zen":
			return strings.ToLower(strings.TrimSpace(prefix)), strings.TrimSpace(rest)
		}
	}
	return "openrouter", trimmed
}

// ImageGenPoolEntry is one ordered member of an ImageGenPool.
type ImageGenPoolEntry struct {
	Provider ImageGenProvider
	Model    string
}

// ImageGenPool tries configured image providers in order, failing over to the
// next member when a provider returns an error or invalid image bytes.
type ImageGenPool struct {
	entries []ImageGenPoolEntry
}

func NewImageGenPool(entries ...ImageGenPoolEntry) (*ImageGenPool, error) {
	valid := make([]ImageGenPoolEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Provider == nil || strings.TrimSpace(entry.Model) == "" {
			continue
		}
		valid = append(valid, ImageGenPoolEntry{
			Provider: entry.Provider,
			Model:    strings.TrimSpace(entry.Model),
		})
	}
	if len(valid) == 0 {
		return nil, errors.New("image generation pool requires at least one configured provider")
	}
	return &ImageGenPool{entries: valid}, nil
}

func (p *ImageGenPool) Entries() []ImageGenPoolEntry {
	if p == nil {
		return nil
	}
	out := make([]ImageGenPoolEntry, len(p.entries))
	copy(out, p.entries)
	return out
}

func (p *ImageGenPool) Name() string {
	if p == nil || len(p.entries) == 0 {
		return ""
	}
	if len(p.entries) == 1 {
		return p.entries[0].Provider.Name()
	}
	return "pool"
}

func (p *ImageGenPool) IsReal() bool {
	if p == nil {
		return false
	}
	for _, e := range p.entries {
		if e.Provider.IsReal() {
			return true
		}
	}
	return false
}

func (p *ImageGenPool) Generate(ctx context.Context, in ImageGenRequest) (*ImageGenResult, error) {
	if p == nil || len(p.entries) == 0 {
		return nil, errors.New("image generation pool is empty")
	}
	var lastErr error
	requested := strings.TrimSpace(in.Model)
	tried := 0
	for _, entry := range p.entries {
		if requested != "" && requested != entry.Model && requested != entry.Provider.Name()+"/"+entry.Model {
			continue
		}
		tried++
		req := in
		req.Model = entry.Model
		res, err := entry.Provider.Generate(ctx, req)
		if err == nil && res != nil && len(res.Data) > 0 && len(res.Data) <= MaxImageInputBytes && SniffImageType(res.Data) != "" {
			if res.Provider == "" {
				res.Provider = entry.Provider.Name()
			}
			if res.Model == "" {
				res.Model = entry.Model
			}
			return res, nil
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("%s/%s returned invalid image data", entry.Provider.Name(), entry.Model)
		}
	}
	if tried == 0 {
		return nil, fmt.Errorf("requested image model %q is not in the configured pool", requested)
	}
	return nil, lastErr
}

// NewImageGenPoolFromEnv builds an ordered ImageGenPool from a comma-separated
// list of provider/model specs (for example "chatgpt/gpt-6-luna" or
// "chatgpt/gpt-6-luna,openrouter/google/gemini-2.5-flash-image"). Unconfigured
// members are logged as warnings by the caller via the returned warnings slice;
// an error is returned only when zero members could be constructed.
func NewImageGenPoolFromEnv(spec, quality, reasoningEffort string) (*ImageGenPool, []string, error) {
	parts := strings.Split(spec, ",")
	var entries []ImageGenPoolEntry
	var warnings []string
	for _, raw := range parts {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		provName, modelID := ParseImageModelSpec(raw)
		if modelID == "" {
			warnings = append(warnings, fmt.Sprintf("ignoring empty image model in %q", raw))
			continue
		}
		var (
			p   ImageGenProvider
			err error
		)
		switch provName {
		case "chatgpt":
			p, err = NewChatGPTImageProviderFromEnv(modelID, quality, reasoningEffort)
		case "openrouter":
			p, err = NewOpenRouterImageProviderFromEnv(modelID)
		case "synthetic":
			baseURL := strings.TrimSpace(os.Getenv("SYNTHETIC_BASE_URL"))
			if baseURL == "" {
				baseURL = syntheticDefaultBaseURL
			}
			p, err = NewOpenAICompatImageProvider(OpenAICompatImageConfig{
				ProviderName: "synthetic",
				APIKey:       strings.TrimSpace(os.Getenv("SYNTHETIC_API_KEY")),
				BaseURL:      baseURL,
				ModelID:      modelID,
				Quality:      quality,
			})
		case "river":
			baseURL := strings.TrimSpace(os.Getenv("RIVER_BASE_URL"))
			if baseURL == "" {
				baseURL = riverDefaultBaseURL
			}
			p, err = NewOpenAICompatImageProvider(OpenAICompatImageConfig{
				ProviderName: "river",
				APIKey:       strings.TrimSpace(os.Getenv("RIVER_API_KEY")),
				BaseURL:      baseURL,
				ModelID:      modelID,
				Quality:      quality,
			})
		case "opencode-go", "opencode-zen":
			baseURL := "https://opencode.ai/zen/go/v1"
			if provName == "opencode-zen" {
				baseURL = "https://opencode.ai/zen/v1"
			}
			key := firstConfiguredOpenCodeKey()
			p, err = NewOpenAICompatImageProvider(OpenAICompatImageConfig{
				ProviderName: provName,
				APIKey:       key,
				BaseURL:      baseURL,
				ModelID:      modelID,
				Quality:      quality,
			})
		default:
			err = fmt.Errorf("unsupported image provider %q", provName)
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s/%s: %v", provName, modelID, err))
			continue
		}
		entries = append(entries, ImageGenPoolEntry{Provider: p, Model: modelID})
	}
	pool, err := NewImageGenPool(entries...)
	return pool, warnings, err
}

func firstConfiguredOpenCodeKey() string {
	if allow := strings.TrimSpace(os.Getenv("GATEWAY_OPENCODE_KEYS")); allow != "" {
		for _, name := range strings.Split(allow, ",") {
			if v := strings.TrimSpace(os.Getenv(strings.TrimSpace(name))); v != "" {
				return v
			}
		}
	}
	return strings.TrimSpace(os.Getenv("OPENCODE_API_KEY"))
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
	return decodeOpenAIImageResponse(resp.Body, p.Name(), effectiveModel(in.Model, p.client.modelID))
}

// OpenAICompatImageConfig configures an OpenAI-compatible /images/generations
// image provider (synthetic, river, opencode-go, opencode-zen).
type OpenAICompatImageConfig struct {
	ProviderName string
	APIKey       string
	BaseURL      string
	ModelID      string
	Quality      string
}

type OpenAICompatImageProvider struct {
	providerName string
	apiKey       string
	baseURL      string
	modelID      string
	quality      string
	httpClient   *http.Client
}

func NewOpenAICompatImageProvider(cfg OpenAICompatImageConfig) (*OpenAICompatImageProvider, error) {
	name := strings.TrimSpace(cfg.ProviderName)
	key := strings.TrimSpace(cfg.APIKey)
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	model := strings.TrimSpace(cfg.ModelID)
	if name == "" || key == "" || baseURL == "" || model == "" {
		return nil, fmt.Errorf("%s image provider requires api key, base url and model", name)
	}
	return &OpenAICompatImageProvider{
		providerName: name,
		apiKey:       key,
		baseURL:      baseURL,
		modelID:      model,
		quality:      normalizeImageQuality(cfg.Quality),
		httpClient: &http.Client{
			Timeout:       defaultProviderHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (p *OpenAICompatImageProvider) Name() string { return p.providerName }
func (p *OpenAICompatImageProvider) IsReal() bool { return true }

func (p *OpenAICompatImageProvider) Generate(ctx context.Context, in ImageGenRequest) (*ImageGenResult, error) {
	model := effectiveModel(in.Model, p.modelID)
	quality := normalizeImageQuality(in.Quality)
	if strings.TrimSpace(in.Quality) == "" {
		quality = p.quality
	}
	body, err := json.Marshal(struct {
		Model          string `json:"model"`
		Prompt         string `json:"prompt"`
		Size           string `json:"size"`
		Quality        string `json:"quality,omitempty"`
		ResponseFormat string `json:"response_format"`
		N              int    `json:"n"`
	}{
		Model:          model,
		Prompt:         in.Prompt,
		Size:           strconv.Itoa(in.Width) + "x" + strconv.Itoa(in.Height),
		Quality:        quality,
		ResponseFormat: "b64_json",
		N:              1,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/images/generations", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s image generation returned HTTP %d", p.providerName, resp.StatusCode)
	}
	return decodeOpenAIImageResponse(resp.Body, p.providerName, model)
}

func decodeOpenAIImageResponse(body io.Reader, providerName, fallbackModel string) (*ImageGenResult, error) {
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
	raw, err := io.ReadAll(io.LimitReader(body, MaxImageGenerationResponseBytes+1))
	if err != nil || len(raw) > MaxImageGenerationResponseBytes || json.Unmarshal(raw, &out) != nil {
		return nil, fmt.Errorf("%s returned an invalid image response", providerName)
	}
	result := &ImageGenResult{
		Model:     effectiveModel(out.Model, fallbackModel),
		Provider:  providerName,
		RequestID: out.ID,
		Usage:     Usage{InputTokens: max(0, out.Usage.Input), OutputTokens: max(0, out.Usage.Output)},
		CostUSD:   out.Usage.Cost,
	}
	if len(out.Data) != 1 || len(out.Data[0].Image) == 0 || len(out.Data[0].Image) > MaxImageInputBytes {
		return result, fmt.Errorf("%s did not return one bounded image", providerName)
	}
	result.Data = out.Data[0].Image
	result.MediaType = SniffImageType(result.Data)
	if result.MediaType == "" {
		return result, fmt.Errorf("%s returned unsupported image bytes", providerName)
	}
	return result, nil
}

func normalizeImageQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "low", "medium", "high", "auto":
		return strings.ToLower(strings.TrimSpace(q))
	default:
		return "medium"
	}
}
