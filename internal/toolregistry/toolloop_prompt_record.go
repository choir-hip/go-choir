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

// maxProgressToolCallIDChars bounds one id. Provider ids are well under it.
const maxProgressToolCallIDChars = 128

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
	omitted := 0
	for _, call := range calls {
		id := strings.TrimSpace(call.ID)
		if id == "" {
			continue
		}
		if len(ids) >= maxProgressToolCallIDs {
			omitted++
			continue
		}
		if len(id) > maxProgressToolCallIDChars {
			id = id[:maxProgressToolCallIDChars]
		}
		ids = append(ids, id)
	}
	return ids, omitted
}
