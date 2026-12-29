// Package gatewayruntime adapts an autoputer runtime to the host gateway without
// importing host-side provider adapters. VM guests should only know the gateway
// wire contract; provider credentials and upstream adapter code stay host-side.
package gatewayruntime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostlink"

	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Provider routes runtime LLM calls through the host gateway.
type Provider struct {
	gatewayURL      string
	token           string
	httpClient      *http.Client
	llmProvider     string
	llmModel        string
	reasoningEffort string
	resolveImage    ImageResolver
}

// ImageResolver returns a stored image's bytes and media type by its
// artifact:sha256 ref (imageblob.Store.Get).
type ImageResolver func(ref string) ([]byte, string, error)

// SetImageResolver lets transcripts carry image refs: each artifact_ref
// image source is replaced by its bytes in the request body to the gateway
// only, so the bytes never enter a transcript, run event or log
// (docs/archive/problems/models-configured-text-only-2026-10-15.md, FM11).
func (p *Provider) SetImageResolver(resolve ImageResolver) { p.resolveImage = resolve }

// resolveImageRefs returns req with artifact_ref image sources inlined as
// base64, leaving the caller's messages untouched. Without a resolver the
// refs pass through and the gateway refuses them by name.
func (p *Provider) resolveImageRefs(req llmRequest) (llmRequest, error) {
	if p.resolveImage == nil {
		return req, nil
	}
	var messages []message
	for i, msg := range req.Messages {
		copied := false
		for j, b := range msg.Content {
			if b.Type != "image" || b.Source == nil || strings.TrimSpace(b.Source.Kind) != "artifact_ref" {
				continue
			}
			data, mimeType, err := p.resolveImage(b.Source.Ref)
			if err != nil {
				return req, fmt.Errorf("gateway client: resolve image: %w", err)
			}
			if messages == nil {
				messages = append([]message(nil), req.Messages...)
			}
			if !copied {
				messages[i].Content = append([]block(nil), msg.Content...)
				copied = true
			}
			messages[i].Content[j].Source = &mediaSource{Kind: "base64", MIMEType: mimeType, Data: base64.StdEncoding.EncodeToString(data)}
		}
	}
	if messages != nil {
		req.Messages = messages
	}
	return req, nil
}

const gatewayClientTimeout = 10*time.Minute + 30*time.Second

// New creates a gateway-routed runtime provider.
func New(gatewayURL, token string) *Provider {
	return &Provider{
		gatewayURL: strings.TrimRight(strings.TrimSpace(gatewayURL), "/"),
		token:      strings.TrimSpace(token),
		httpClient: hostlink.NewClient(gatewayClientTimeout),
	}
}

// SetRuntimeLLMConfig sets the explicit runtime LLM selection for gateway calls.
func (p *Provider) SetRuntimeLLMConfig(providerName, model, reasoningEffort string) {
	p.llmProvider = strings.TrimSpace(providerName)
	p.llmModel = strings.TrimSpace(model)
	p.reasoningEffort = strings.TrimSpace(reasoningEffort)
}

// ProviderName reports the runtime-visible provider boundary.
func (p *Provider) ProviderName() string { return "gateway" }

// RuntimeProviderPolicy reports gateway-routed model policy.
func (p *Provider) RuntimeProviderPolicy() provideriface.ProviderPolicy {
	return provideriface.ProviderPolicy{
		ActiveProvider:              "gateway",
		DefaultModel:                p.llmModel,
		ModelSelection:              "The autoputer routes through the host gateway with explicit runtime provider/model configuration.",
		SupportsPerRunModelOverride: true,
		Notes: []string{
			"Gateway-routed mode keeps provider credentials on the host side.",
			"Provider/model selection is supplied by runtime configuration, not inferred by the gateway.",
		},
	}
}

// Execute implements provideriface.Provider.
func (p *Provider) Execute(ctx context.Context, task *types.RunRecord, emit provideriface.EventEmitFunc) error {
	ctx = provideriface.WithCaller(ctx, provideriface.Caller{RunID: task.RunID, Desk: task.AgentProfile})
	emit(types.EventRunProgress, "execution", json.RawMessage(`{"status":"started","provider":"gateway","routed":true}`))

	llmConfig := provideriface.ResolvedLLMConfigFromMetadata(task.Metadata)
	providerName := firstNonEmpty(llmConfig.Provider, p.llmProvider)
	model := firstNonEmpty(llmConfig.Model, p.llmModel)
	reasoning := firstNonEmpty(llmConfig.ReasoningEffort, p.reasoningEffort)

	req := llmRequest{
		Provider:        providerName,
		Model:           model,
		System:          "You are a helpful assistant running inside the ChoirOS autoputer runtime. Respond concisely and helpfully.",
		ReasoningEffort: reasoning,
		ConversationID:  task.RunID,

		Messages: []message{
			{Role: "user", Content: []block{{Type: "text", Text: task.Prompt}}},
		},
		MaxTokens: provideriface.MaxInteractiveOutputTokensForSelection(llmConfig, task.AgentProfile),
		Stream:    true,
	}

	log.Printf("gateway-runtime: streaming task %s through gateway (prompt_len=%d)", task.RunID, len(task.Prompt))
	// Task events persist. Hold their boundaries until the gateway confirms
	// success. StreamText has a separate live callback for spoken output.
	var deltas []string
	resp, err := p.stream(ctx, req, func(chunk streamChunk) {
		if chunk.Delta != "" {
			deltas = append(deltas, chunk.Delta)
		}
	})
	if err != nil {
		failPayload, _ := json.Marshal(map[string]string{
			"status":   "failed",
			"provider": "gateway",
			"routed":   "true",
			"error":    err.Error(),
		})
		emit(types.EventRunProgress, "execution", failPayload)
		return fmt.Errorf("gateway call failed: %w", err)
	}

	for _, delta := range deltas {
		deltaPayload, _ := json.Marshal(map[string]string{
			"text":     delta,
			"provider": "gateway",
			"routed":   "true",
		})
		emit(types.EventRunDelta, "execution", deltaPayload)
	}

	progressPayload, _ := json.Marshal(map[string]string{
		"status":         "completed",
		"provider":       resp.ProviderName,
		"routed":         "true",
		"model":          resp.Model,
		"stop_reason":    resp.StopReason,
		"tokens_in":      fmt.Sprintf("%d", resp.Usage.InputTokens),
		"tokens_out":     fmt.Sprintf("%d", resp.Usage.OutputTokens),
		"tokens_cached":  fmt.Sprintf("%d", resp.Usage.CachedInputTokens),
		"cache_reported": fmt.Sprintf("%t", resp.Usage.CacheReported),
	})
	emit(types.EventRunProgress, "execution", progressPayload)
	task.Result = resp.Text
	return nil
}

// CallWithTools implements provideriface.ToolLoopProvider.
func (p *Provider) CallWithTools(ctx context.Context, req provideriface.ToolLoopRequest) (*provideriface.ToolLoopResponse, error) {
	llmReq := llmRequest{
		Provider:        firstNonEmpty(req.Provider, p.llmProvider),
		Model:           firstNonEmpty(req.Model, p.llmModel),
		System:          req.System,
		Messages:        convertRawMessages(req.Messages),
		Tools:           convertToolLoopDefs(req.ToolDefinitions),
		ToolChoice:      req.ToolChoice,
		MaxTokens:       req.MaxTokens,
		Stream:          false,
		ReasoningEffort: firstNonEmpty(req.ReasoningEffort, p.reasoningEffort),
		ConversationID:  req.ConversationID,
		CacheKey:        req.CacheKey,
	}

	resp, err := p.call(ctx, llmReq)
	if err != nil {
		return nil, fmt.Errorf("gateway call failed: %w", err)
	}

	out := &provideriface.ToolLoopResponse{
		ID:               resp.ID,
		StopReason:       convertStopReason(resp.StopReason),
		Text:             resp.Text,
		ReasoningContent: resp.ReasoningContent,
		Usage: provideriface.TokenUsage{
			InputTokens:        resp.Usage.InputTokens,
			OutputTokens:       resp.Usage.OutputTokens,
			CachedInputTokens:  resp.Usage.CachedInputTokens,
			CacheReported:      resp.Usage.CacheReported,
			CacheWrite5mTokens: resp.Usage.CacheWrite5mTokens,
			CacheWrite1hTokens: resp.Usage.CacheWrite1hTokens,
		},
		Model: resp.Model,
	}
	if out.StopReason == "tool_use" {
		out.ToolCalls = extractToolCalls(resp)
	}
	return out, nil
}

// maxRateLimitWaits bounds how many Retry-After windows one call waits out
// before it fails; each wait is at most maxRateLimitWait and never past the
// caller's context.
const (
	maxRateLimitWaits = 10
	maxRateLimitWait  = time.Minute
)

func (p *Provider) call(ctx context.Context, req llmRequest) (*llmResponse, error) {
	req.Stream = false
	req, err := p.resolveImageRefs(req)
	if err != nil {
		return nil, err
	}
	var lastErr error
	rateLimitWaits := 0
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}
		httpResp, err := p.do(ctx, req, "")
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(httpResp.Body)
		_ = httpResp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("gateway client: read response: %w", err)
			continue
		}
		// A 429 with a Retry-After and no type is waited out below, as it
		// was when the gateway had a per-computer limiter (removed
		// 2026-11-10; no route of the gateway sends one now). A provider
		// quota goes to the caller at once, typed, with its reset time; the
		// tool loop switches models on it. A provider's ordinary refusal is
		// typed too (kind upstream_rate_limit) and also goes to the caller.
		if httpResp.StatusCode == http.StatusTooManyRequests {
			stErr := gatewayStatusError(httpResp.Status, body)
			if q, ok := provideriface.AsProviderQuota(stErr); ok {
				return nil, q
			}
			// A provider's refusal is the caller's to wait on or fail over
			// from, with the gateway's Retry-After: never sent again here on
			// our own, which for a burst of callers is a wall of blind retries.
			if refusal, ok := provideriface.AsUpstreamRefusal(stErr); ok {
				if wait, hasWait := retryAfter(httpResp); hasWait {
					refusal.RetryAfter = wait
				}
				return nil, refusal
			}
		}
		if wait, ok := retryAfter(httpResp); ok && httpResp.StatusCode == http.StatusTooManyRequests && rateLimitWaits < maxRateLimitWaits {
			rateLimitWaits++
			lastErr = gatewayStatusError(httpResp.Status, body)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			attempt--
			continue
		}
		if httpResp.StatusCode != http.StatusOK {
			stErr := gatewayStatusError(httpResp.Status, body)
			// An open circuit stays open for its whole window; retrying it
			// here only delays the caller's failover to its next model.
			if strings.Contains(stErr.Error(), "circuit open") {
				return nil, stErr
			}
			if transient, ok := stErr.(interface{ Transient() bool }); ok && transient.Transient() {
				lastErr = stErr
				continue
			}
			return nil, stErr
		}
		var out llmResponse
		if err := json.Unmarshal(body, &out); err != nil {
			// A connection that dropped after ReadAll returned partial bytes
			// without error surfaces as a JSON decode error — most commonly
			// `unexpected end of JSON input`. That is a transient transport
			// failure, not a semantic rejection: retry it like a read/5xx
			// failure so one dropped mid-flight response does not kill the
			// caller's run (sa1 storm drain carrier-kill on owner guest).
			lastErr = fmt.Errorf("gateway client: decode response: %w", err)
			continue
		}
		return &out, nil
	}
	return nil, lastErr
}

// retryAfter reads a Retry-After header given in seconds, capped at
// maxRateLimitWait.
func retryAfter(resp *http.Response) (time.Duration, bool) {
	secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After")))
	if err != nil || secs < 0 {
		return 0, false
	}
	wait := time.Duration(secs) * time.Second
	if wait > maxRateLimitWait {
		wait = maxRateLimitWait
	}
	return wait, true
}

func (p *Provider) stream(ctx context.Context, req llmRequest, onChunk func(streamChunk)) (*llmResponse, error) {
	req.Stream = true
	req, err := p.resolveImageRefs(req)
	if err != nil {
		return nil, err
	}
	httpResp, err := p.do(ctx, req, "text/event-stream")
	if err != nil {
		return nil, err
	}
	defer func() { _ = httpResp.Body.Close() }()
	if httpResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(httpResp.Body)
		return nil, gatewayStatusError(httpResp.Status, body)
	}
	return parseGatewaySSE(httpResp.Body, onChunk)
}

func (p *Provider) do(ctx context.Context, req llmRequest, accept string) (*http.Response, error) {
	if p.gatewayURL == "" {
		return nil, fmt.Errorf("gateway client: missing gateway URL")
	}
	if p.token == "" {
		return nil, fmt.Errorf("gateway client: missing autoputer credential")
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("gateway client: marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.gatewayURL+"/provider/v1/inference", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gateway client: create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.token)
	if accept != "" {
		httpReq.Header.Set("Accept", accept)
	}
	setCallerHeaders(ctx, httpReq.Header)
	// The transport (hostlink) resends a refused dial across a gateway
	// restart (host-deploy-restart-fails-in-flight-guest-turns-2026-10-10).
	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("gateway client: http call: %w", err)
	}
	return resp, nil
}

// gatewayKindProviderQuota is the gateway's typed provider quota answer
// (gateway.ErrorKindProviderQuota).
const gatewayKindProviderQuota = "provider_quota"

// gatewayKindUpstreamRateLimit is the gateway's typed answer to a provider's
// ordinary refusal (gateway.ErrorKindUpstreamRateLimit).
const gatewayKindUpstreamRateLimit = "upstream_rate_limit"

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// gatewayHTTPStatusError preserves the HTTP status the gateway returned so
// callers (the tool loop) can distinguish transient 5xx/429 provider outages
// from hard failures. The message format is unchanged.
type gatewayHTTPStatusError struct {
	status  string
	message string
}

func (e *gatewayHTTPStatusError) Error() string { return e.message }

// Transient reports whether the status is a retriable provider-side failure:
// 429 (rate limit) and 5xx (service unavailable, bad gateway, upstream
// timeouts). A transient error mid-tool-loop must not terminalize a bound
// assignment — the same retry authority a durable obligation owes.
func (e *gatewayHTTPStatusError) Transient() bool {
	if e == nil {
		return false
	}
	code := e.status
	if len(code) > 3 && code[3] == ' ' {
		code = code[:3]
	}
	return code == "429" || (len(code) == 3 && code[0] == '5')
}

// StatusCode is the HTTP status the gateway returned, or 0 when it cannot be
// read. A caller that must tell a deterministic refusal (400) from one a
// smaller request cures (413) reads it.
func (e *gatewayHTTPStatusError) StatusCode() int {
	if e == nil || len(e.status) < 3 {
		return 0
	}
	n := 0
	for _, c := range e.status[:3] {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func gatewayStatusError(status string, body []byte) error {
	var errResp struct {
		Error            string `json:"error"`
		Kind             string `json:"kind"`
		Provider         string `json:"provider"`
		Model            string `json:"model"`
		Reason           string `json:"reason"`
		RetryAt          string `json:"retry_at"`
		RetryAtEstimated bool   `json:"retry_at_estimated"`
	}
	if err := json.Unmarshal(body, &errResp); err == nil && errResp.Kind == gatewayKindProviderQuota {
		// The provider's quota is spent: typed, so the tool loop switches models on
		// it instead of retrying it as an outage
		// (docs/problems/provider-quota-kills-desk-loops-2026-11-04.md).
		q := &provideriface.ProviderQuotaError{Provider: errResp.Provider, Model: errResp.Model, Reason: errResp.Reason,
			Message: firstNonEmptyString(errResp.Error, "provider quota exhausted"), RetryAtEstimated: errResp.RetryAtEstimated}
		if at, perr := time.Parse(time.RFC3339, strings.TrimSpace(errResp.RetryAt)); perr == nil {
			q.RetryAt = at.UTC()
		} else {
			q.RetryAtEstimated = false
		}
		return q
	}
	if err := json.Unmarshal(body, &errResp); err == nil && errResp.Kind == gatewayKindUpstreamRateLimit {
		return &provideriface.UpstreamRefusalError{Provider: errResp.Provider, Model: errResp.Model,
			Message: firstNonEmptyString(errResp.Error, "provider refused the call")}
	}
	if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
		return &gatewayHTTPStatusError{status: status, message: fmt.Sprintf("gateway client: %s", errResp.Error)}
	}
	return &gatewayHTTPStatusError{status: status, message: fmt.Sprintf("gateway client: status %s (sanitized)", status)}
}

// The gateway emits one JSON object per data line, followed by [DONE]
// only on success. Both consumers must reject broken frames and bare EOF.
func scanGatewaySSE(body io.Reader, onChunk func(streamChunk)) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if name, ok := strings.CutPrefix(line, "event:"); ok && strings.TrimSpace(name) == "error" {
			return fmt.Errorf("gateway client: stream failed")
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			return nil
		}
		var chunk streamChunk
		if data[0] != '{' || json.Unmarshal([]byte(data), &chunk) != nil {
			return fmt.Errorf("gateway client: malformed stream chunk")
		}
		if raw := bytes.TrimSpace(chunk.Error); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			// handleStreamingInference sends a sanitized string. Never
			// echo an unexpected object or a content delta as a diagnostic.
			var message string
			if json.Unmarshal(raw, &message) == nil && message != "" {
				return fmt.Errorf("gateway client: stream error: %s", message)
			}
			return fmt.Errorf("gateway client: stream failed")
		}
		if chunk.Type == "error" {
			return fmt.Errorf("gateway client: stream failed")
		}
		onChunk(chunk)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("gateway client: read stream: %w", err)
	}
	return fmt.Errorf("gateway client: stream ended before its completion marker")
}

func parseGatewaySSE(body io.Reader, onChunk func(streamChunk)) (*llmResponse, error) {
	var accumulated llmResponse
	var text, reasoning strings.Builder
	err := scanGatewaySSE(body, func(chunk streamChunk) {
		onChunk(chunk)
		if chunk.ID != "" {
			accumulated.ID = chunk.ID
		}
		if chunk.Model != "" {
			accumulated.Model = chunk.Model
		}
		if chunk.Delta != "" {
			text.WriteString(chunk.Delta)
		}
		if chunk.ReasoningDelta != "" {
			reasoning.WriteString(chunk.ReasoningDelta)
		}
		if chunk.StopReason != "" {
			accumulated.StopReason = chunk.StopReason
		}
		if u := chunk.Usage; u != nil {
			if u.InputTokens > 0 {
				accumulated.Usage.InputTokens = u.InputTokens
			}
			if u.OutputTokens > 0 {
				accumulated.Usage.OutputTokens = u.OutputTokens
			}
			if u.CacheReported {
				if u.CachedInputTokens > 0 || !accumulated.Usage.CacheReported {
					accumulated.Usage.CachedInputTokens = u.CachedInputTokens
				}
				accumulated.Usage.CacheReported = true
			}
		}
	})
	if err != nil {
		return nil, err
	}
	accumulated.Text, accumulated.ReasoningContent = text.String(), reasoning.String()
	accumulated.ProviderName = "gateway"
	return &accumulated, nil
}

func convertRawMessages(raw []json.RawMessage) []message {
	out := make([]message, 0, len(raw))
	for _, r := range raw {
		var msg struct {
			Role             string          `json:"role"`
			Content          json.RawMessage `json:"content"`
			ReasoningContent string          `json:"reasoning_content,omitempty"`
		}
		if err := json.Unmarshal(r, &msg); err != nil {
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text,omitempty"`
			Source    *mediaSource    `json:"source,omitempty"`
			ToolUseID string          `json:"tool_use_id,omitempty"`
			ID        string          `json:"id,omitempty"`
			Name      string          `json:"name,omitempty"`
			Input     json.RawMessage `json:"input,omitempty"`
			Content   string          `json:"content,omitempty"`
			IsError   bool            `json:"is_error,omitempty"`
		}
		if err := json.Unmarshal(msg.Content, &blocks); err != nil {
			var text string
			if err := json.Unmarshal(msg.Content, &text); err == nil {
				out = append(out, message{Role: msg.Role, Content: []block{{Type: "text", Text: text}}, ReasoningContent: msg.ReasoningContent})
			}
			continue
		}
		content := make([]block, 0, len(blocks))
		for _, b := range blocks {
			switch b.Type {
			case "text":
				content = append(content, block{Type: "text", Text: b.Text})
			case "image":
				content = append(content, block{Type: "image", Source: b.Source})
			case "tool_result":
				text := b.Content
				if text == "" {
					text = b.Text
				}
				content = append(content, block{Type: "tool_result", Text: text, ToolUseID: b.ToolUseID, IsError: b.IsError})
			case "tool_use":
				content = append(content, block{Type: "tool_use", ID: b.ID, Name: b.Name, Input: canonicalJSON(b.Input)})
			}
		}
		if len(content) > 0 {
			out = append(out, message{Role: msg.Role, Content: content, ReasoningContent: msg.ReasoningContent})
		}
	}
	return out
}

func convertToolLoopDefs(defs []provideriface.ToolDefinition) []toolDef {
	if len(defs) == 0 {
		return nil
	}
	out := make([]toolDef, 0, len(defs))
	for _, def := range defs {
		out = append(out, toolDef{Name: def.Name, Description: def.Description, InputSchema: def.Parameters})
	}
	return out
}

func extractToolCalls(resp *llmResponse) []types.ToolCall {
	if len(resp.ToolCalls) == 0 {
		return nil
	}
	calls := make([]types.ToolCall, 0, len(resp.ToolCalls))
	for _, tc := range resp.ToolCalls {
		calls = append(calls, types.ToolCall{ID: tc.ID, Name: tc.Name, Arguments: canonicalJSON(tc.Arguments)})
	}
	return calls
}

func convertStopReason(reason string) string {
	switch reason {
	case "end_turn", "stop":
		return "end_turn"
	case "tool_use":
		return "tool_use"
	default:
		return reason
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func canonicalJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return b
}

type llmRequest struct {
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	// CacheKey is the prompt-cache thread key (provideriface.ToolLoopRequest).
	CacheKey string `json:"cache_key,omitempty"`
	// ReasoningOff is set by StreamText only (the autoradio role's exemption).
	ReasoningOff bool `json:"reasoning_off,omitempty"`

	Messages        []message `json:"messages"`
	System          string    `json:"system,omitempty"`
	Tools           []toolDef `json:"tools,omitempty"`
	ToolChoice      string    `json:"tool_choice,omitempty"`
	MaxTokens       int       `json:"max_tokens,omitempty"`
	Stream          bool      `json:"stream,omitempty"`
	ReasoningEffort string    `json:"reasoning_effort,omitempty"`
}

type message struct {
	Role             string  `json:"role"`
	Content          []block `json:"content"`
	ReasoningContent string  `json:"reasoning_content,omitempty"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Source    *mediaSource    `json:"source,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
	// CacheBreak ends a stable prefix (provider.Block.CacheBreak).
	CacheBreak bool `json:"cache_break,omitempty"`
}

type mediaSource struct {
	Kind     string `json:"kind"`
	MIMEType string `json:"mime_type,omitempty"`
	Data     string `json:"data,omitempty"`
	URL      string `json:"url,omitempty"`
	Ref      string `json:"ref,omitempty"`
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
}

type llmResponse struct {
	ID               string            `json:"id"`
	Text             string            `json:"text"`
	ReasoningContent string            `json:"reasoning_content,omitempty"`
	Model            string            `json:"model"`
	StopReason       string            `json:"stop_reason"`
	Usage            tokenUsage        `json:"usage"`
	ToolCalls        []contentToolCall `json:"tool_calls,omitempty"`
	ProviderName     string            `json:"provider_name"`
}

type tokenUsage struct {
	InputTokens       int  `json:"input_tokens"`
	OutputTokens      int  `json:"output_tokens"`
	CachedInputTokens int  `json:"cached_input_tokens,omitempty"`
	CacheReported     bool `json:"cache_reported,omitempty"`
	// Cache writes by lifetime (provider.Usage).
	CacheWrite5mTokens int `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens int `json:"cache_write_1h_tokens,omitempty"`
}

type contentToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type streamChunk struct {
	Error          json.RawMessage `json:"error,omitempty"`
	Type           string          `json:"type"`
	Delta          string          `json:"delta,omitempty"`
	ReasoningDelta string          `json:"reasoning_delta,omitempty"`
	ToolCallDelta  string          `json:"tool_call_delta,omitempty"`
	ToolCallID     string          `json:"tool_call_id,omitempty"`
	ToolCallName   string          `json:"tool_call_name,omitempty"`
	StopReason     string          `json:"stop_reason,omitempty"`
	Usage          *streamUsage    `json:"usage,omitempty"`
	Index          int             `json:"index,omitempty"`
	Model          string          `json:"model,omitempty"`
	ID             string          `json:"id,omitempty"`
}

type streamUsage struct {
	InputTokens       int  `json:"input_tokens"`
	OutputTokens      int  `json:"output_tokens"`
	CachedInputTokens int  `json:"cached_input_tokens,omitempty"`
	CacheReported     bool `json:"cache_reported,omitempty"`
}
