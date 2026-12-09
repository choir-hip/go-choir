package toolregistry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Desk programs kept (K7 lane k7-desk-programs). Ways the loop's record of a
// model call can fail to be joined to what the call did, written first:
//
//	(a) loop.progress names the tools called but not their ids, so a cell
//	    (tool.result, desk.cell, cell_fate) joins to the call that issued it
//	    only by time;
//	(b) a call with many tool calls writes an unbounded id list;
//	(c) the prompt version is not on the line, so a hash cannot be read as
//	    "which edition of the desk's prompt";
//	(d) the system prompt text reaches the recorder once per call, not once
//	    per loop, or its hash is not the system_sha256 the lines carry;
//	(e) the recorder is handed the base prompt and not the text the model is
//	    sent (with the tool catalog).
func progressPayloads(t *testing.T, run func(emit func(types.EventKind, string, json.RawMessage))) []map[string]any {
	t.Helper()
	var out []map[string]any
	run(func(kind types.EventKind, phase string, payload json.RawMessage) {
		if kind != types.EventRunProgress || phase != "tool_loop" {
			return
		}
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil {
			t.Fatalf("progress payload: %v", err)
		}
		out = append(out, p)
	})
	return out
}

func TestLoopProgressCarriesToolCallIdsAndPromptVersion(t *testing.T) {
	registry := NewToolRegistry()
	if err := registry.Register(Tool{Name: "desk_go_eval", Description: "Run a cell.", Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
		Func: func(context.Context, json.RawMessage) (string, error) { return `{"ok":true}`, nil }}); err != nil {
		t.Fatal(err)
	}
	provider := newMockToolLoopProvider(
		&provideriface.ToolLoopResponse{StopReason: "tool_use", Model: "m", ToolCalls: []types.ToolCall{
			{ID: "call-a", Name: "desk_go_eval", Arguments: json.RawMessage(`{}`)},
			{ID: " call-b ", Name: "desk_go_eval", Arguments: json.RawMessage(`{}`)},
		}},
		&provideriface.ToolLoopResponse{StopReason: "end_turn", Text: "done", Model: "m"},
	)
	var recorded []string
	var recordedSHA []string
	lines := progressPayloads(t, func(emit func(types.EventKind, string, json.RawMessage)) {
		_, _, err := RunToolLoop(context.Background(), provider, registry,
			[]json.RawMessage{json.RawMessage(`{"role":"user","content":"go"}`)}, "You are a desk.", 0, emit, nil,
			WithToolLoopPromptVersion("pv-1"),
			WithToolLoopSystemPromptRecorder(func(_ context.Context, sha, text string) {
				recordedSHA = append(recordedSHA, sha)
				recorded = append(recorded, text)
			}))
		if err != nil {
			t.Fatal(err)
		}
	})
	if len(lines) != 2 {
		t.Fatalf("want 2 tool_loop lines, got %d", len(lines))
	}
	// (a): ids, in call order, trimmed as the executor trims them.
	ids, _ := lines[0]["tool_call_ids"].([]any)
	if len(ids) != 2 || ids[0] != "call-a" || ids[1] != "call-b" {
		t.Fatalf("tool_call_ids = %v, want [call-a call-b]", lines[0]["tool_call_ids"])
	}
	if _, has := lines[1]["tool_call_ids"]; has && len(lines[1]["tool_call_ids"].([]any)) != 0 {
		t.Fatalf("a call with no tool calls named ids: %v", lines[1]["tool_call_ids"])
	}
	// (c)
	for i, l := range lines {
		if l["prompt_version"] != "pv-1" {
			t.Fatalf("line %d prompt_version = %v", i, l["prompt_version"])
		}
	}
	// (d), (e): once per loop, the rendered text, under the hash the lines carry.
	if len(recorded) != 1 {
		t.Fatalf("recorder called %d times for 2 model calls, want once", len(recorded))
	}
	if !strings.HasPrefix(recorded[0], "You are a desk.") || !strings.Contains(recorded[0], "desk_go_eval") {
		t.Fatalf("recorder was not given the rendered prompt: %q", recorded[0])
	}
	if recordedSHA[0] != lines[0]["system_sha256"] || recordedSHA[0] != lines[1]["system_sha256"] || recordedSHA[0] != toolOutputSHA256Hex(recorded[0]) {
		t.Fatalf("recorder hash %s is not the lines' system_sha256 %v / %v", recordedSHA[0], lines[0]["system_sha256"], lines[1]["system_sha256"])
	}
}

func TestLoopProgressBoundsTheToolCallIdList(t *testing.T) {
	registry := NewToolRegistry()
	if err := registry.Register(Tool{Name: "noop", Func: func(context.Context, json.RawMessage) (string, error) { return `{}`, nil }}); err != nil {
		t.Fatal(err)
	}
	var calls []types.ToolCall
	for i := 0; i < maxProgressToolCallIDs+5; i++ {
		calls = append(calls, types.ToolCall{ID: fmt.Sprintf("call-%03d", i), Name: "noop", Arguments: json.RawMessage(`{}`)})
	}
	provider := newMockToolLoopProvider(
		&provideriface.ToolLoopResponse{StopReason: "tool_use", Model: "m", ToolCalls: calls},
		&provideriface.ToolLoopResponse{StopReason: "end_turn", Text: "done", Model: "m"},
	)
	lines := progressPayloads(t, func(emit func(types.EventKind, string, json.RawMessage)) {
		if _, _, err := RunToolLoop(context.Background(), provider, registry, []json.RawMessage{json.RawMessage(`{"role":"user","content":"go"}`)}, "p", 0, emit, nil); err != nil {
			t.Fatal(err)
		}
	})
	ids, _ := lines[0]["tool_call_ids"].([]any)
	if len(ids) != maxProgressToolCallIDs {
		t.Fatalf("id list has %d entries, want the bound %d", len(ids), maxProgressToolCallIDs)
	}
	if lines[0]["tool_call_ids_omitted"] != float64(5) || lines[0]["tool_calls"] != float64(maxProgressToolCallIDs+5) {
		t.Fatalf("the cut is not stated: omitted=%v tool_calls=%v", lines[0]["tool_call_ids_omitted"], lines[0]["tool_calls"])
	}
}

// Seat 2, finding 5: an id is never cut, and the line's id bytes are bounded.
func TestLoopProgressNeverCutsAnIdAndBoundsTheBytes(t *testing.T) {
	long := strings.Repeat("x", 300)
	ids, omitted := progressToolCallIDs([]types.ToolCall{{ID: long}, {ID: " padded "}})
	if len(ids) != 2 || ids[0] != long || ids[1] != "padded" || omitted != 0 {
		t.Fatalf("ids = %v omitted %d", ids, omitted)
	}
	var many []types.ToolCall
	for i := 0; i < 60; i++ {
		many = append(many, types.ToolCall{ID: strings.Repeat("y", 200) + fmt.Sprint(i)})
	}
	ids, omitted = progressToolCallIDs(many)
	total := 0
	for _, id := range ids {
		total += len(id)
	}
	if total > maxProgressToolCallIDBytes || len(ids)+omitted != 60 {
		t.Fatalf("%d ids, %d bytes, %d omitted", len(ids), total, omitted)
	}
}
