package provider

import (
	"io"
	"strings"
	"testing"
)

func TestStreamTerminal(t *testing.T) {
	const chat = `data: {"model":"m","usage":{"prompt_tokens":10,"completion_tokens":2},"choices":[{"delta":{"content":"partial"}}]}

`
	const msg = `data: {"type":"message_start","message":{"model":"m","usage":{"input_tokens":10,"output_tokens":2}}}

`
	const resp = `data: {"type":"response.created","response":{"model":"m","usage":{"input_tokens":10,"output_tokens":2}}}

`
	const done = "data: [DONE]\n\n"
	const stop = `data: {"type":"message_stop"}`
	const completed = `data: {"type":"response.completed","response":{"status":"completed"}}`
	const malformed = "data: {\"error\":\n\n"
	for _, tc := range []struct {
		name    string
		parse   func(io.Reader, string, string, func(StreamChunk)) (*LLMResponse, error)
		body    string
		success bool
	}{
		{"chat/eof", parseOpenAIChatCompletionsStream, chat, false},
		{"chat/finish", parseOpenAIChatCompletionsStream, chat + `data: {"choices":[{"finish_reason":"stop"}]}`, true},
		{"chat/done", parseOpenAIChatCompletionsStream, chat + done, true},
		{"chat/errorFinish", parseOpenAIChatCompletionsStream, chat + `data: {"choices":[{"finish_reason":"error"}]}`, false},
		{"chat/broken", parseOpenAIChatCompletionsStream, chat + malformed + done, false},
		{"chat/event", parseOpenAIChatCompletionsStream, chat + "event: error\ndata: {}\n\n" + done, false},
		{"chat/split", parseOpenAIChatCompletionsStream, chat + `data: {"usage":{"completion_tokens":2}}`, false},
		{"messages/eof", parseSSEStream, msg, false},
		{"messages/stop", parseSSEStream, msg + stop, true},
		{"messages/done", parseSSEStream, msg + done, true},
		{"messages/errorData", parseSSEStream, "event: error\n" + `data: {"type":"error","model":"m","usage":{"input_tokens":10,"output_tokens":2}}`, false},
		{"messages/zero", parseSSEStream, msg + `data: {"type":"message_delta","delta":{},"usage":{"output_tokens":0}}

data: {"error":{}}

` + stop, false},
		{"messages/broken", parseSSEStream, msg + malformed + stop, false},
		{"responses/eof", parseOpenAIStream, resp, false},
		{"responses/doneOnly", parseOpenAIStream, resp + done, false},
		{"responses/complete", parseOpenAIStream, resp + completed, true},
		{"responses/incomplete", parseOpenAIStream, resp + `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`, true},
		{"responses/zero", parseOpenAIStream, resp + `data: {"type":"response.failed","response":{"usage":{"input_tokens":0,"output_tokens":0}}}`, false},
		{"responses/broken", parseOpenAIStream, resp + malformed + completed, false},
		{"responses/named", parseOpenAIStream, resp + "event: response.failed\ndata: {}\n\n" + completed, false},
		{"responses/status", parseOpenAIStream, resp + `data: {"type":"response.completed","response":{"status":"failed"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stops := 0
			r, err := tc.parse(strings.NewReader(tc.body), "alias", "stub", func(c StreamChunk) {
				if c.Type == "message_stop" {
					stops++
				}
			})
			if (err == nil) != tc.success || (!tc.success && stops != 0) {
				t.Errorf("err=%v stops=%d", err, stops)
			}
			if r == nil || r.ReportedModel != "m" || r.Usage.InputTokens != 10 || r.Usage.OutputTokens != 2 || (!tc.success && (r.Text != "" || r.StopReason != "")) {
				t.Errorf("response=%+v", r)
			}
		})
	}
}

func TestStreamTerminalSparseCache(t *testing.T) {
	body := `data: {"type":"message_start","message":{"model":"a","usage":{"input_tokens":6,"cache_creation_input_tokens":4,"output_tokens":1}}}

event: error
data: {"type":"error","model":"b","usage":{"cache_read_input_tokens":2,"output_tokens":3}}

`
	r, err := parseSSEStream(strings.NewReader(body), "alias", "stub", func(StreamChunk) {})
	if err == nil || r == nil || r.ReportedModel != "b" || r.Usage.InputTokens != 12 || r.Usage.OutputTokens != 3 || r.Usage.CachedInputTokens != 2 || r.UnsplitWriteTokens != 4 || r.CacheReadUnknown {
		t.Fatalf("sparse failure: %+v %v", r, err)
	}
}
