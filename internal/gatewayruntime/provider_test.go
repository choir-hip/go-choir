package gatewayruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestCallWithToolsRoutesThroughGatewayWireContract(t *testing.T) {
	var gotAuth string
	var gotReq llmRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/provider/v1/inference" {
			t.Fatalf("path = %q, want /provider/v1/inference", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		writeJSON(t, w, llmResponse{
			ID:               "resp-1",
			Text:             "using a tool",
			ReasoningContent: "hidden provider state",
			Model:            gotReq.Model,
			StopReason:       "tool_use",
			Usage:            tokenUsage{InputTokens: 11, OutputTokens: 7},
			ToolCalls: []contentToolCall{{
				ID:        "tool-1",
				Name:      "lookup",
				Arguments: json.RawMessage(`{"query":"choir"}`),
			}},
			ProviderName: "fireworks",
		})
	}))
	defer server.Close()

	provider := New(server.URL, "autoputer-token")
	provider.SetRuntimeLLMConfig("fireworks", "accounts/fireworks/models/deepseek-v4-flash", "none")

	resp, err := provider.CallWithTools(context.Background(), provideriface.ToolLoopRequest{
		System:         "system",
		Messages:       []json.RawMessage{json.RawMessage(`{"role":"user","content":[{"type":"text","text":"hi"}]}`)},
		ToolChoice:     "required",
		ConversationID: "run-gateway-runtime",
		CacheKey:       "choir-research-scope-version",

		MaxTokens: 2048,
		ToolDefinitions: []provideriface.ToolDefinition{{
			Name:        "lookup",
			Description: "look something up",
			Parameters:  map[string]any{"type": "object"},
		}},
	})
	if err != nil {
		t.Fatalf("CallWithTools returned error: %v", err)
	}
	if gotAuth != "Bearer autoputer-token" {
		t.Fatalf("authorization = %q, want bearer token", gotAuth)
	}
	if gotReq.Provider != "fireworks" || gotReq.Model != "accounts/fireworks/models/deepseek-v4-flash" || gotReq.ReasoningEffort != "none" {
		t.Fatalf("gateway request policy = provider %q model %q reasoning %q", gotReq.Provider, gotReq.Model, gotReq.ReasoningEffort)
	}
	if gotReq.ConversationID != "run-gateway-runtime" {
		t.Fatalf("conversation_id = %q, want run-gateway-runtime", gotReq.ConversationID)
	}
	// The desk's prompt-cache thread key rides beside the run identity
	// (docs/problems/prompt-cache-breaks-across-turns-2026-10-14.md).
	if gotReq.CacheKey != "choir-research-scope-version" {
		t.Fatalf("cache_key = %q, want choir-research-scope-version", gotReq.CacheKey)
	}

	if gotReq.Stream {
		t.Fatal("CallWithTools should use non-streaming gateway request")
	}
	if gotReq.ToolChoice != "required" {
		t.Fatalf("tool_choice = %q, want required", gotReq.ToolChoice)
	}
	if len(gotReq.Tools) != 1 || gotReq.Tools[0].Name != "lookup" {
		t.Fatalf("tools = %+v, want lookup tool", gotReq.Tools)
	}
	if resp.StopReason != "tool_use" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "lookup" {
		t.Fatalf("tool response = %+v", resp)
	}
	if resp.ReasoningContent != "hidden provider state" {
		t.Fatalf("reasoning_content = %q", resp.ReasoningContent)
	}
}

func TestExecuteStreamsGatewayDeltas(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"type":"message_start","id":"resp-2","model":"m"}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"content_block_delta","delta":"hello "}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"content_block_delta","delta":"world"}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"message_delta","stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	provider := New(server.URL, "autoputer-token")
	provider.SetRuntimeLLMConfig("fireworks", "accounts/fireworks/models/deepseek-v4-flash", "none")
	run := &types.RunRecord{RunID: "run-1", Prompt: "tell me a story"}
	var deltas []string
	err := provider.Execute(context.Background(), run, func(kind types.EventKind, phase string, payload json.RawMessage) {
		if kind != types.EventRunDelta {
			return
		}
		var body map[string]string
		if err := json.Unmarshal(payload, &body); err == nil {
			deltas = append(deltas, body["text"])
		}
	})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if run.Result != "hello world" {
		t.Fatalf("run result = %q, want streamed text", run.Result)
	}
	if got := len(deltas); got != 2 {
		t.Fatalf("delta count = %d, want 2 (%v)", got, deltas)
	}
}

func TestExecuteStreamsGatewayReasoningWithoutRendering(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"type":"message_start","id":"resp-3","model":"m"}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"reasoning_delta","reasoning_delta":"hidden "}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"reasoning_delta","reasoning_delta":"state"}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"content_block_delta","delta":"visible"}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"message_delta","stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	provider := New(server.URL, "autoputer-token")
	provider.SetRuntimeLLMConfig("fireworks", "accounts/fireworks/models/kimi-k2p6", "medium")
	run := &types.RunRecord{RunID: "run-1", Prompt: "tell me a story"}
	var deltas []string
	err := provider.Execute(context.Background(), run, func(kind types.EventKind, phase string, payload json.RawMessage) {
		if kind != types.EventRunDelta {
			return
		}
		var body map[string]string
		if err := json.Unmarshal(payload, &body); err == nil {
			deltas = append(deltas, body["text"])
		}
	})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if run.Result != "visible" {
		t.Fatalf("run result = %q, want visible", run.Result)
	}
	if len(deltas) != 1 || deltas[0] != "visible" {
		t.Fatalf("visible deltas = %#v", deltas)
	}
}

func TestCallWithToolsRetriesTruncatedJSONBody(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		if attempts == 1 {
			// Connection dropped after headers — ReadAll returned partial
			// bytes without error, leaving decode with an unexpected EOF.
			_, _ = w.Write([]byte(`{"id":"r1","text":"part`))
			return
		}
		writeJSON(t, w, llmResponse{
			ID: "r1", Text: "ok", Model: "m", StopReason: "end_turn",
			Usage: tokenUsage{InputTokens: 1, OutputTokens: 1},
		})
	}))
	defer server.Close()

	provider := New(server.URL, "autoputer-token")
	resp, err := provider.CallWithTools(context.Background(), provideriface.ToolLoopRequest{
		Messages: []json.RawMessage{json.RawMessage(`{"role":"user","content":[{"type":"text","text":"hi"}]}`)},
	})
	if err != nil {
		t.Fatalf("CallWithTools err = %v, want nil after retrying truncated body", err)
	}
	if attempts < 2 {
		t.Fatalf("attempts = %d, want >=2", attempts)
	}
	if resp.Text != "ok" {
		t.Fatalf("resp.Text = %q, want ok", resp.Text)
	}
}

func TestCallWithToolsPermanentJSONFailureBounded(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"r1","text":"part`))
	}))
	defer server.Close()

	provider := New(server.URL, "autoputer-token")
	_, err := provider.CallWithTools(context.Background(), provideriface.ToolLoopRequest{
		Messages: []json.RawMessage{json.RawMessage(`{"role":"user","content":[{"type":"text","text":"hi"}]}`)},
	})
	if err == nil {
		t.Fatal("expected error when every attempt returns truncated JSON")
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3 (bounded retries)", attempts)
	}
	if !strings.Contains(err.Error(), "decode response") {
		t.Fatalf("err = %q, want decode response", err.Error())
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

func TestExecuteGatewayErrorAfterDelta(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"content_block_delta\",\"delta\":\"partial\"}\n\ndata: {\"error\":\"stream failed\"}\n\n"))
	}))
	defer server.Close()
	p := New(server.URL, "fixture")
	p.SetRuntimeLLMConfig("fireworks", "accounts/fireworks/models/deepseek-v4-flash", "none")
	run := &types.RunRecord{RunID: "fixture", Prompt: "fixture"}
	err := p.Execute(t.Context(), run, func(kind types.EventKind, _ string, _ json.RawMessage) {
		if kind == types.EventRunDelta {
			t.Error("failed task published a delta")
		}
	})
	if err == nil || run.Result != "" {
		t.Fatal("partial stream accepted as final")
	}
}
