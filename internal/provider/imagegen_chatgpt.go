package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

const defaultChatGPTImageInstructions = "Generate the requested editorial illustration using the image_generation tool. Do not include text in the image."

// ChatGPTImageConfig configures editorial image generation through the ChatGPT
// Codex Responses endpoint (using the hosted image_generation tool) and reuses
// the shared Codex OAuth token file.
type ChatGPTImageConfig struct {
	ModelID         string
	BaseURL         string
	AuthPath        string
	Quality         string
	ReasoningEffort string
}

type ChatGPTImageProvider struct {
	auth            *ChatGPTAuth
	modelID         string
	baseURL         string
	quality         string
	reasoningEffort string
	httpClient      *http.Client
}

func NewChatGPTImageProvider(cfg ChatGPTImageConfig) (*ChatGPTImageProvider, error) {
	modelID := strings.TrimSpace(cfg.ModelID)
	if modelID == "" {
		return nil, errors.New("chatgpt image provider requires model_id")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultChatGPTResponsesURL
	}
	auth := SharedChatGPTAuth(cfg.AuthPath)
	if _, err := auth.Read(); err != nil {
		return nil, fmt.Errorf("chatgpt image provider requires codex auth: %w", err)
	}
	return &ChatGPTImageProvider{
		auth:            auth,
		modelID:         modelID,
		baseURL:         baseURL,
		quality:         normalizeImageQuality(cfg.Quality),
		reasoningEffort: normalizeImageReasoningEffort(cfg.ReasoningEffort),
		httpClient: &http.Client{
			Timeout:       defaultProviderHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func NewChatGPTImageProviderFromEnv(modelID, quality, reasoningEffort string) (*ChatGPTImageProvider, error) {
	authPath := strings.TrimSpace(os.Getenv("CHATGPT_AUTH_PATH"))
	if authPath == "" {
		return nil, errors.New("CHATGPT_AUTH_PATH is not set")
	}
	return NewChatGPTImageProvider(ChatGPTImageConfig{
		ModelID:         modelID,
		BaseURL:         os.Getenv("CHATGPT_BASE_URL"),
		AuthPath:        authPath,
		Quality:         quality,
		ReasoningEffort: reasoningEffort,
	})
}

func (p *ChatGPTImageProvider) Name() string { return "chatgpt" }
func (p *ChatGPTImageProvider) IsReal() bool { return true }

func (p *ChatGPTImageProvider) Generate(ctx context.Context, in ImageGenRequest) (*ImageGenResult, error) {
	modelID := effectiveModel(in.Model, p.modelID)
	quality := p.quality
	if strings.TrimSpace(in.Quality) != "" {
		quality = normalizeImageQuality(in.Quality)
	}
	payload := map[string]any{
		"model":        modelID,
		"instructions": defaultChatGPTImageInstructions,
		"input": []map[string]any{{
			"role": "user",
			"content": []map[string]any{{
				"type": "input_text",
				"text": in.Prompt,
			}},
		}},
		"tools": []map[string]any{{
			"type":    "image_generation",
			"quality": quality,
			"size":    chatGPTImageSize(in.Width, in.Height),
		}},
		"tool_choice": map[string]any{"type": "image_generation"},
		"reasoning":   map[string]any{"effort": p.reasoningEffort},
		"store":       false,
		"stream":      true,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("chatgpt image: marshal request: %w", err)
	}

	resp, err := p.doRequest(ctx, body, modelID)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32*1024))
		_ = resp.Body.Close()
		if _, err := p.auth.ForceRefresh(ctx); err != nil {
			return nil, fmt.Errorf("chatgpt image: auth refresh after 401: %w", err)
		}
		resp, err = p.doRequest(ctx, body, modelID)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, chatGPTStatusError(resp, "image")
	}
	return parseChatGPTImageStream(resp.Body, modelID)
}

func (p *ChatGPTImageProvider) doRequest(ctx context.Context, body []byte, modelID string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("chatgpt image: build request: %w", err)
	}
	authHeader, err := p.auth.Header(ctx)
	if err != nil {
		return nil, fmt.Errorf("chatgpt image: auth: %w", err)
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("chatgpt image: http call: %w", err)
	}
	logRateLimitHeaders("chatgpt", modelID, resp.StatusCode, resp.Header)
	return resp, nil
}

// parseChatGPTImageStream reads SSE events with bufio.Reader (not
// bufio.Scanner) because a 1024x1024 base64 PNG in response.output_item.done
// routinely spans 3-6 MiB on one line. Total bytes read are bounded by
// MaxImageGenerationResponseBytes.
func parseChatGPTImageStream(r io.Reader, fallbackModel string) (*ImageGenResult, error) {
	limited := &io.LimitedReader{R: r, N: MaxImageGenerationResponseBytes + 1}
	reader := bufio.NewReaderSize(limited, 64*1024)
	result := &ImageGenResult{
		Provider: "chatgpt",
		Model:    fallbackModel,
	}
	var imageB64 string
	for {
		line, err := reader.ReadBytes('\n')
		if limited.N == 0 {
			return result, errors.New("chatgpt image response exceeded maximum byte limit")
		}
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			data := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
			if len(data) > 0 && !bytes.Equal(data, []byte("[DONE]")) {
				var evt struct {
					Type string `json:"type"`
					Item struct {
						Type   string `json:"type"`
						Status string `json:"status"`
						Result string `json:"result"`
					} `json:"item"`
					Response struct {
						ID    string `json:"id"`
						Model string `json:"model"`
						Usage struct {
							InputTokens        int `json:"input_tokens"`
							OutputTokens       int `json:"output_tokens"`
							InputTokensDetails struct {
								CachedTokens int `json:"cached_tokens"`
							} `json:"input_tokens_details"`
						} `json:"usage"`
					} `json:"response"`
				}
				if json.Unmarshal(data, &evt) == nil {
					switch evt.Type {
					case "response.output_item.done":
						if evt.Item.Type == "image_generation_call" && evt.Item.Result != "" {
							imageB64 = evt.Item.Result
						}
					case "response.completed":
						if evt.Response.ID != "" {
							result.RequestID = evt.Response.ID
						}
						if evt.Response.Model != "" {
							result.Model = evt.Response.Model
						}
						result.Usage = Usage{
							InputTokens:       max(0, evt.Response.Usage.InputTokens),
							OutputTokens:      max(0, evt.Response.Usage.OutputTokens),
							CachedInputTokens: max(0, evt.Response.Usage.InputTokensDetails.CachedTokens),
						}
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return result, fmt.Errorf("chatgpt image: read stream: %w", err)
		}
	}
	if imageB64 == "" {
		return result, errors.New("chatgpt image response contained no image_generation_call result")
	}
	if base64.StdEncoding.DecodedLen(len(imageB64)) > MaxImageInputBytes+3 {
		return result, errors.New("chatgpt image exceeded maximum decoded size")
	}
	decoded, err := base64.StdEncoding.DecodeString(imageB64)
	if err != nil {
		return result, fmt.Errorf("chatgpt image: decode base64: %w", err)
	}
	if len(decoded) == 0 || len(decoded) > MaxImageInputBytes {
		return result, errors.New("chatgpt image returned empty or oversized image bytes")
	}
	mediaType := SniffImageType(decoded)
	if mediaType == "" {
		return result, errors.New("chatgpt image returned unsupported image bytes")
	}
	result.Data = decoded
	result.MediaType = mediaType
	return result, nil
}

func chatGPTImageSize(width, height int) string {
	switch {
	case width > height:
		return "1536x1024"
	case height > width:
		return "1024x1536"
	default:
		return "1024x1024"
	}
}

func normalizeImageReasoningEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low", "medium", "high":
		return strings.ToLower(strings.TrimSpace(effort))
	default:
		return "medium"
	}
}
