package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestStreamFailureMetadata(t *testing.T) {
	const chat = `data: {"id":"x","model":"served","choices":[{"delta":{"content":"partial","reasoning_content":"hidden"}}],"usage":{"prompt_tokens":12,"completion_tokens":3,"prompt_cache_hit_tokens":4}}

`
	const messages = `data: {"type":"message_start","message":{"id":"x","model":"served","usage":{"input_tokens":8,"cache_creation_input_tokens":4,"output_tokens":3}}}

data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"partial"}}

`
	const responses = `data: {"type":"response.created","response":{"id":"x","model":"served","usage":{"input_tokens":12,"output_tokens":3,"input_tokens_details":{"cached_tokens":4}}}}

data: {"type":"response.output_text.delta","delta":"partial"}

`
	const failure = `data: {"error":{"message":"PRIVATE"}}

`
	for _, tc := range []struct {
		name             string
		parse            func(io.Reader, string, string, func(StreamChunk)) (*LLMResponse, error)
		prefix, terminal string
	}{
		{"chat/error", parseOpenAIChatCompletionsStream, chat, failure},
		{"chat/split", parseOpenAIChatCompletionsStream, chat, `data: {"error":{},"usage":{"completion_tokens":3}}`},
		{"chat/pending", parseOpenAIChatCompletionsStream, strings.TrimSpace(chat), ""},
		{"chat/read", parseOpenAIChatCompletionsStream, chat, ""},
		{"messages/type", parseSSEStream, messages, `data: {"type":"error","error":{"type":"PRIVATE"}}`},
		{"messages/event", parseSSEStream, messages, "event: error\n" + failure},
		{"messages/lateRead", parseSSEStream, messages + `data: {"type":"message_stop"}`, ""},
		{"messages/read", parseSSEStream, messages, ""},
		{"responses/error", parseOpenAIStream, responses, `data: {"type":"error","message":"PRIVATE"}`},
		{"responses/failed", parseOpenAIStream, responses, `data: {"type":"response.failed","response":{"model":"final","usage":{"output_tokens":5},"error":{"code":"PRIVATE"}}}`},
		{"responses/envelope", parseOpenAIStream, "", `data: {"error":{},"model":"served","usage":{"input_tokens":12,"output_tokens":3,"input_tokens_details":{"cached_tokens":4}}}`},
		{"responses/read", parseOpenAIStream, responses, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader = strings.NewReader(tc.prefix + tc.terminal)
			if tc.terminal == "" {
				body = io.MultiReader(body, iotest.ErrReader(context.Canceled))
			}
			r, err := tc.parse(body, "alias", "stub", func(c StreamChunk) {
				if tc.name == "chat/pending" {
					t.Error("published unterminated data after read failure")
				}
				if c.Type == "message_stop" {
					t.Error("published success")
				}
			})
			if err == nil || strings.Contains(err.Error(), "PRIVATE") || (tc.terminal == "" && !errors.Is(err, context.Canceled)) {
				t.Errorf("unexpected error %v", err)
			}
			model, out := "served", 3
			if tc.name == "responses/failed" {
				model, out = "final", 5
			}
			if r == nil || r.ReportedModel != model || r.Model != model || r.ProviderName != "stub" || r.Usage.InputTokens != 12 || r.Usage.OutputTokens != out {
				t.Fatalf("lost evidence: %+v", r)
			}
			if strings.HasPrefix(tc.name, "messages/") {
				if !r.CacheReadUnknown || r.UnsplitWriteTokens != 4 || r.Usage.CacheWrite1hTokens != 4 {
					t.Errorf("cache provenance: %+v", r)
				}
			} else if !r.Usage.CacheReported || r.Usage.CachedInputTokens != 4 {
				t.Errorf("cache: %+v", r)
			}
			if r.ID != "" || r.Text != "" || r.ReasoningContent != "" || len(r.ToolCalls) != 0 || r.StopReason != "" {
				t.Error("partial answer escaped")
			}
		})
	}
}

func TestStreamFailureDoesNotRotateKey(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"model":"served","usage":{"prompt_tokens":11},"error":{"code":429},"choices":[{"delta":{"content":"bad"}}]}

data: [DONE]

`)
	}))
	defer s.Close()
	p := &OpenCodeProvider{keys: newOpenCodeKeyPool([]openCodeKey{{name: "a", value: "a"}, {name: "b", value: "b"}}), modelID: "deepseek-v4.1-flash", providerName: "opencode-go", baseURL: s.URL, httpClient: s.Client()}
	var statuses []int
	ctx := WithInferenceAttempts(context.Background(), func(string) func(int) { return func(status int) { statuses = append(statuses, status) } })
	r, err := p.Stream(ctx, LLMRequest{ConversationID: "stub"}, func(StreamChunk) { t.Error("emitted chunk from failure") })
	if err == nil || r == nil || r.ReportedModel != "served" || r.Usage.InputTokens != 11 || len(statuses) != 1 || statuses[0] != 200 {
		t.Fatalf("response=%+v err=%v statuses=%v", r, err, statuses)
	}
}
