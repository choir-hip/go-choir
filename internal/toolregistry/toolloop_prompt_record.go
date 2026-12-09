package toolregistry

import (
	"context"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Desk programs kept (K7 lane k7-desk-programs). The loop.progress line of a
// model call names the tool calls the call issued by id, so a cell's
// tool.result, desk.cell and cell_fate join to the call that issued it by id
// and not by time; it carries the prompt version beside the system_sha256 it
// already had; and the loop hands the text of the system prompt, once per
// loop, to a recorder that keeps it once per distinct hash. None of this is a
// new event per call.

// maxProgressToolCallIDs bounds the id list on one loop.progress line. A
// response that issues more names the first ones and says how many it left
// out; the omitted calls still carry their own call_id on their tool.result.
const maxProgressToolCallIDs = 64

// maxProgressToolCallIDBytes bounds the ids' total bytes on one line. An id is
// never cut: a cut id would join nothing (the cell and its result carry the
// whole id). An id that does not fit is counted in tool_call_ids_omitted.
const maxProgressToolCallIDBytes = 4096

// SystemPromptRecorder keeps the text of a system prompt under its sha256
// (the hex digest loop.progress carries as system_sha256). The loop calls it
// once per RunToolLoop with the text it sends. A recorder that fails must
// log and return: a model call is never refused for it.
type SystemPromptRecorder func(ctx context.Context, sha256, text string)

// WithToolLoopPromptVersion names the version of the desk's prompt in force;
// loop.progress carries it as prompt_version.
func WithToolLoopPromptVersion(version string) ToolLoopOption {
	return func(opts *toolLoopOptions) { opts.promptVersion = strings.TrimSpace(version) }
}

// WithToolLoopSystemPromptRecorder installs the recorder of the system prompt
// text.
func WithToolLoopSystemPromptRecorder(rec SystemPromptRecorder) ToolLoopOption {
	return func(opts *toolLoopOptions) { opts.recordSystemPrompt = rec }
}

// progressToolCallIDs returns the ids of the calls, trimmed as the executor
// trims them (the id a desk.cell and a cell_fate carry), in call order and cut
// at maxProgressToolCallIDs, with how many were left out.
func progressToolCallIDs(calls []types.ToolCall) ([]string, int) {
	ids := make([]string, 0, len(calls))
	omitted, total := 0, 0
	for _, call := range calls {
		id := strings.TrimSpace(call.ID)
		if id == "" {
			continue
		}
		if len(ids) >= maxProgressToolCallIDs || total+len(id) > maxProgressToolCallIDBytes {
			omitted++
			continue
		}
		total += len(id)
		ids = append(ids, id)
	}
	return ids, omitted
}
