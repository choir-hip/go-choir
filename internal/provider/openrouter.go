package provider

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
)

// OpenRouterProvider implements the Provider interface for OpenRouter's
// OpenAI-compatible Chat Completions API (owner 2026-11-03: a free week of
// stealth/crouton-alpha). One key, OPENROUTER_API_KEY, held only by the
// gateway; it is the key the Jev Decisions route already uses
// (docs/problems/openrouter-provider-crouton-alpha-2026-11-03.md).
type OpenRouterProvider struct {
	apiKey     string // loaded at init time, never logged
	modelID    string
	baseURL    string
	httpClient *http.Client
}

// OpenRouterConfig holds configuration for creating an OpenRouterProvider.
type OpenRouterConfig struct {
	APIKey  string
	ModelID string
	BaseURL string // defaults to https://openrouter.ai/api/v1
}

const openRouterDefaultBaseURL = "https://openrouter.ai/api/v1"

// NewOpenRouterProvider creates an OpenRouter provider from the given config.
func NewOpenRouterProvider(cfg OpenRouterConfig) (*OpenRouterProvider, error) {
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("openrouter provider requires api key")
	}
	modelID := strings.TrimSpace(cfg.ModelID)
	if modelID == "" {
		return nil, fmt.Errorf("openrouter provider requires model_id")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = openRouterDefaultBaseURL
	}
	return &OpenRouterProvider{
		apiKey:     apiKey,
		modelID:    modelID,
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: defaultProviderHTTPTimeout},
	}, nil
}

// NewOpenRouterProviderFromEnv creates an OpenRouter provider from
// OPENROUTER_API_KEY and the optional OPENROUTER_BASE_URL.
func NewOpenRouterProviderFromEnv(modelID string) (*OpenRouterProvider, error) {
	p, err := NewOpenRouterProvider(OpenRouterConfig{
		APIKey:  os.Getenv("OPENROUTER_API_KEY"),
		ModelID: modelID,
		BaseURL: os.Getenv("OPENROUTER_BASE_URL"),
	})
	if err != nil {
		return nil, fmt.Errorf("openrouter from env: %w", err)
	}
	return p, nil
}

func (p *OpenRouterProvider) Name() string { return "openrouter" }
func (p *OpenRouterProvider) IsReal() bool { return true }

func (p *OpenRouterProvider) Call(ctx context.Context, req LLMRequest) (*LLMResponse, error) {
	return p.call(ctx, req, func(StreamChunk) {})
}

func (p *OpenRouterProvider) Stream(ctx context.Context, req LLMRequest, onChunk func(StreamChunk)) (*LLMResponse, error) {
	req.Stream = true
	return p.call(ctx, req, onChunk)
}

func (p *OpenRouterProvider) call(ctx context.Context, req LLMRequest, onChunk func(StreamChunk)) (*LLMResponse, error) {
	modelID := effectiveModel(req.Model, p.modelID)
	req, releaseMedia, mediaErr := prepareMediaRequest(ctx, "openrouter", modelID, req)
	defer releaseMedia() // the downscaled images live for the whole upstream call (F7)
	if mediaErr != nil {
		return nil, fmt.Errorf("openrouter: %w", mediaErr)
	}
	body := openAIChatCompletionRequest{
		Model:           modelID,
		Messages:        convertOpenAIChatMessages(req.System, req.Messages),
		Tools:           convertOpenAIChatTools(req.Tools),
		ToolChoice:      openRouterToolChoice(modelID, req.ToolChoice),
		Stream:          req.Stream,
		ReasoningEffort: openRouterReasoningEffort(modelID, req.ReasoningEffort),
		SessionID:       openRouterSessionID(req),
	}
	if req.MaxTokens > 0 {
		maxTokens := req.MaxTokens
		body.MaxTokens = &maxTokens
	}
	httpReq, err := newJSONRequest(ctx, http.MethodPost, openCodeEndpoint(p.baseURL, "chat/completions"), body)
	if err != nil {
		return nil, fmt.Errorf("openrouter: build request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "choir-gateway/0.1")
	setOpenRouterAttribution(httpReq.Header)
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	} else {
		httpReq.Header.Set("Accept", "application/json")
	}

	log.Printf("provider: openrouter call model=%s stream=%t reasoning=%s", logModel(modelID), req.Stream, logModel(body.ReasoningEffort))
	resp, err := doInference(p.httpClient, httpReq, modelID)
	if err != nil {
		return nil, fmt.Errorf("openrouter: http call: %w", err)
	}
	logRateLimitHeaders("openrouter", modelID, resp.StatusCode, resp.Header)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		reason := logRejectedRequest("openrouter", resp)
		// Structured refusal lines for the host alert sweep (PAYMENT_PATTERN,
		// "refused payment"): HTTP 402 is insufficient account credits, HTTP
		// 429 free-models-per-day* is the free-model daily quota, which the
		// sweep reports as a distinct incident so the two are never confused.
		if resp.StatusCode == http.StatusPaymentRequired {
			log.Printf("gateway: the openrouter inference provider refused payment (402, insufficient credits)")
		} else if resp.StatusCode == http.StatusTooManyRequests {
			if tag, ok := openRouterFreeModelDailyQuotaTag(reason); ok {
				log.Printf("gateway: the openrouter inference provider refused payment (429, %s)", tag)
			}
		}
		// 402 is spent credits; a 429 that names a quota or limit is a
		// spent allowance (a free model's daily cap). Both are quota: the
		// gateway cools the model at once. Any other status keeps the
		// sanitized status text the breaker reads.
		if resp.StatusCode == http.StatusPaymentRequired ||
			(resp.StatusCode == http.StatusTooManyRequests && openRouterRateLimitIsQuota(reason)) {
			return nil, newQuotaError("openrouter", resp)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			// A short rate limit (the per-minute cap): the guest retries
			// the same model, and the breaker counts it only in a long
			// streak, as Synthetic's concurrency 429. The arm pins one
			// model, so a burst must not open its breaker (review r1b).
			return nil, &upstreamConcurrencyError{provider: "openrouter", status: resp.Status}
		}
		return nil, fmt.Errorf("openrouter: status %s (sanitized)", resp.Status)
	}
	if !req.Stream {
		return parseOpenAIChatCompletionsResponse(resp, modelID, "openrouter")
	}
	return parseOpenAIChatCompletionsStream(resp.Body, modelID, "openrouter", onChunk)
}

// OpenRouter app attribution (https://openrouter.ai/docs/app-attribution, read
// 2026-11-09): HTTP-Referer identifies the app, X-OpenRouter-Title names it
// (X-Title is its older spelling, still supported) and
// X-OpenRouter-Categories files it, at most two values from OpenRouter's
// fixed list. Choir is a command-line agent platform at choir.news. Some free
// models are served only to listed apps
// (docs/problems/crouton-retired-inkling-gated-2026-11-09.md). Never another
// app's name or referer.
const (
	openRouterAppReferer    = "https://choir.news"
	openRouterAppTitle      = "Choir"
	openRouterAppCategories = "cli-agent"
)

func setOpenRouterAttribution(h http.Header) {
	h.Set("HTTP-Referer", openRouterAppReferer)
	h.Set("X-OpenRouter-Title", openRouterAppTitle)
	h.Set("X-Title", openRouterAppTitle)
	h.Set("X-OpenRouter-Categories", openRouterAppCategories)
}

// openRouterToolChoice is the request's tool_choice for model. A model whose
// OpenRouter listing does not support the tool_choice parameter
// (thinkingmachines/inkling-2-small:free, 2026-11-09) is called without one:
// the tools are still sent, and the tool loop's required-tool re-prompt
// answers a turn that did not call the tool it was asked to.
//
// ~recursive/flint-latest:free and the ids it resolves to list no tool_choice
// and get none. A dropped "required" or "function:<name>" is not lost: the
// tool loop decides from the RESPONSE, and re-prompts a prose turn after an
// exact "function:<name>" choice (internal/toolregistry/toolloop.go, the
// end_turn case, initial and required next tool; pinned by
// TestRunToolLoopExactChoiceRepromptsUntilBoundThenFailsButBareRequiredAcceptsProse).
// It does not re-prompt after a bare "required" or "any": that prose turn is
// accepted. The rules key on exact ids, not families: openRouterIsFlint. The
// catalogue cannot express "no tool_choice"; this does.
func openRouterToolChoice(model, choice string) any {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "thinkingmachines/inkling-"), openRouterIsFlint(m):
		return nil
	}
	return openAIChatToolChoice(choice)
}

// openRouterIsFlint is the Flint alias and the id it resolves to today
// (recursive/flint-v1.1, which OpenRouter returns with or without ":free").
// flint-v1.0:free is a different, dead id and keeps the default rules.
func openRouterIsFlint(model string) bool {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "~recursive/flint-latest:free", "recursive/flint-v1.1", "recursive/flint-v1.1:free":
		return true
	}
	return false
}

// openRouterIsIntellect4 is Prime Intellect's INTELLECT-4 on OpenRouter
// (free slug and canonical slug variants). Its listing (2026-12-24) makes
// reasoning mandatory with supported_efforts [max, high, low] and default max.
func openRouterIsIntellect4(model string) bool {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "prime-intellect/intellect-4:free",
		"prime-intellect/intellect-4",
		"prime-intellect/intellect-4-20261218",
		"prime-intellect/intellect-4-20261218:free":
		return true
	}
	return false
}

// openRouterRateLimitIsQuota reports whether an OpenRouter 429 is a spent
// allowance: the shared quota markers, or OpenRouter's daily free-model cap
// (code "free-models-per-day"). Its per-minute cap ("free-models-per-min")
// clears in seconds and is not quota, though its message also offers
// credits and names a daily allowance.
func openRouterRateLimitIsQuota(reason string) bool {
	r := strings.ToLower(reason)
	if strings.Contains(r, "per-min") {
		return false
	}
	return reasonSaysQuota(r) || strings.Contains(r, "per-day")
}

// openRouterFreeModelDailyQuotaTag returns the fixed tag for a 429 whose reason
// names OpenRouter's free-model daily quota (free-models-per-day or
// free-models-per-day-high-balance), and false for any other 429.
func openRouterFreeModelDailyQuotaTag(reason string) (string, bool) {
	r := strings.ToLower(reason)
	if !strings.Contains(r, "free-models-per-day") {
		return "", false
	}
	if strings.Contains(r, "free-models-per-day-high-balance") {
		return "free-models-per-day-high-balance", true
	}
	return "free-models-per-day", true
}

// openRouterReasoningEffort maps Choir's effort to the values the models
// listing advertises for the model. stealth/crouton-alpha (2026-11-03: max,
// xhigh, high, medium, low, minimal) makes reasoning mandatory, so "none" is
// a 400 ("cannot be disabled") and the disable spellings map to minimal.
// deepseek/deepseek-v4.1-flash-1017 (2026-11-04: max, high, low, none;
// optional) takes Synthetic's meaning for the same snapshot: the disable
// spellings and minimal are none, medium is high, and xhigh, which this
// listing lacks, is max. An unknown value is a 400 on either, so it is
// omitted (model default).
func openRouterReasoningEffort(model, effort string) string {
	if openRouterIsFlint(model) {
		// The vendor's listing for the Flint alias advertises no
		// reasoning_effort (2026-12-09); its reasoning is mandatory and
		// not settable, so none is sent.
		return ""
	}
	e := strings.ToLower(strings.TrimSpace(effort))
	if strings.HasPrefix(strings.ToLower(model), "deepseek/") || openRouterIsIntellect4(model) {
		switch e {
		case "low", "high", "max":
			return e
		case "none", "minimal", "off", "disabled", "false":
			// Thinking is never off (owner 2026-11-09): floor is low.
			return "low"
		case "medium":
			return "high"
		case "xhigh":
			return "max"
		default:
			return ""
		}
	}
	switch e {
	case "minimal", "low", "medium", "high", "xhigh", "max":
		return e
	case "none", "off", "disabled", "false":
		return "minimal"
	default:
		return ""
	}
}

// openRouterSessionID is the desk thread's cache key (else the run's
// conversation id), sent as OpenRouter's session_id so follow-up requests
// stick to the upstream provider that holds the prefix cache; without it
// OpenRouter may hop upstreams and re-send the whole context uncached
// (stealth/crouton-alpha, 2026-11-04: cached_in=0 on 1109 calls, 205M input
// tokens). OpenRouter caps the id at 256 characters.
func openRouterSessionID(req LLMRequest) string {
	id := cacheRoutingKey(req)
	if len(id) > 256 {
		id = id[:256]
	}
	return id
}
