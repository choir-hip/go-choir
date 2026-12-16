package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// egressEvidenceTool maps the read-only evidence + run-memory tool names to
// their rt-bound Funcs so a desk cell's choir.* egress verbs resolve through
// the same tool surface — one behavior/ledger, the cell never holds a socket.
// Generic direct evidence writes (save_evidence) were retired in WM2.
// Keyed by tool name (== the broker action string).
func (rt *Runtime) egressEvidenceTool() map[string]toolregistry.ToolFunc {
	m := map[string]toolregistry.ToolFunc{}
	for _, tool := range []toolregistry.Tool{
		newReadEvidenceTool(rt),
		newListEvidenceTool(rt),
		newGetRunMemoryEntryTool(rt),
	} {
		if tool.Func != nil {
			m[tool.Name] = tool.Func
		}
	}
	return m
}

func newGetRunMemoryEntryTool(rt *Runtime) toolregistry.Tool {
	type args struct {
		EntryID string `json:"entry_id"`
	}
	return toolregistry.Tool{Name: "get_run_memory_entry",
		Description: "Retrieve an exact durable run-memory message or compaction by entry_id when a checkpoint summary is insufficient.",
		Parameters: toolregistry.JSONSchemaObject(map[string]any{
			"entry_id": map[string]any{"type": "string"},
		}, []string{"entry_id"}, false),
		Func: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var in args
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", fmt.Errorf("decode get_run_memory_entry args: %w", err)
			}
			ownerID := toolregistry.ExecutionContextFrom(ctx).OwnerID
			if ownerID == "" {
				return "", fmt.Errorf("get_run_memory_entry missing owner context")
			}
			entryID := strings.TrimSpace(in.EntryID)
			if entryID == "" {
				return "", fmt.Errorf("entry_id must not be empty")
			}
			// X18 (MA3.7b): a run reads only its own run's entries. A
			// checkpoint names entry ids of the run that wrote it, so no
			// cell needs another run's; an entry of another run reads as
			// absent, with the same error as a missing one, which also
			// hides that it exists.
			entry, err := rt.store.GetRunMemoryEntry(ctx, ownerID, entryID)
			if err != nil || !runMemoryEntryInScope(toolregistry.ExecutionContextFrom(ctx).RunID, entry) {
				return "", fmt.Errorf("run memory entry %q not found in this run", entryID)
			}
			return toolregistry.ResultJSON(map[string]any{
				"entry_id":            entry.EntryID,
				"loop_id":             entry.RunID,
				"seq":                 entry.Seq,
				"kind":                entry.Kind,
				"role":                entry.Role,
				"message":             string(entry.Message),
				"summary":             entry.Summary,
				"first_kept_entry_id": entry.FirstKeptEntryID,
				"tokens_before":       entry.TokensBefore,
				"reason":              entry.Reason,
				"details":             entry.Details,
				"created_at":          entry.CreatedAt.Format(time.RFC3339Nano),
			})
		}}
}

func newReadEvidenceTool(rt *Runtime) toolregistry.Tool {
	type args struct {
		EvidenceID string `json:"evidence_id"`
	}
	return toolregistry.Tool{Name: "read_evidence",
		Description: "Read a saved evidence record from embedded Dolt.",
		Parameters: toolregistry.JSONSchemaObject(map[string]any{
			"evidence_id": map[string]any{"type": "string"},
		}, []string{"evidence_id"}, false),
		Func: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var in args
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", fmt.Errorf("decode read_evidence args: %w", err)
			}
			ownerID := toolregistry.ExecutionContextFrom(ctx).OwnerID
			if ownerID == "" {
				return "", fmt.Errorf("read_evidence missing owner context")
			}
			rec, err := rt.store.GetEvidence(ctx, strings.TrimSpace(in.EvidenceID), ownerID)
			if err != nil {
				return "", err
			}
			return toolregistry.ResultJSON(map[string]any{
				"evidence_id": rec.EvidenceID,
				"owner_id":    rec.OwnerID,
				"agent_id":    rec.AgentID,
				"kind":        rec.Kind,
				"source_uri":  rec.SourceURI,
				"title":       rec.Title,
				"content":     rec.Content,
				"metadata":    rec.Metadata,
				"created_at":  rec.CreatedAt.Format(time.RFC3339Nano),
			})
		}}
}

// maxListEvidenceLimit is the most evidence records one list_evidence call returns.
const maxListEvidenceLimit = 200

func newListEvidenceTool(rt *Runtime) toolregistry.Tool {
	type args struct {
		AgentID string `json:"agent_id,omitempty"`
		Limit   int    `json:"limit,omitempty"`
	}
	return toolregistry.Tool{Name: "list_evidence",
		Description: "List recent saved evidence records for an agent or owner scope.",
		Parameters: toolregistry.JSONSchemaObject(map[string]any{
			"agent_id": map[string]any{"type": "string"},
			"limit":    map[string]any{"type": "integer", "minimum": 1},
		}, nil, false),
		Func: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var in args
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", fmt.Errorf("decode list_evidence args: %w", err)
			}
			ownerID := toolregistry.ExecutionContextFrom(ctx).OwnerID
			if ownerID == "" {
				return "", fmt.Errorf("list_evidence missing owner context")
			}
			agentID := strings.TrimSpace(in.AgentID)
			if agentID == "" {
				agentID = toolregistry.ExecutionContextFrom(ctx).AgentID
			}
			// The cell chooses the limit (MA6.3): a page is bounded here as
			// well as in the frame check.
			if in.Limit < 0 {
				in.Limit = 0
			}
			if in.Limit > maxListEvidenceLimit {
				in.Limit = maxListEvidenceLimit
			}
			recs, err := rt.store.ListEvidenceByAgent(ctx, ownerID, agentID, in.Limit)
			if err != nil {
				return "", err
			}
			items := make([]map[string]any, 0, len(recs))
			for _, rec := range recs {
				items = append(items, map[string]any{
					"evidence_id": rec.EvidenceID,
					"agent_id":    rec.AgentID,
					"kind":        rec.Kind,
					"source_uri":  rec.SourceURI,
					"title":       rec.Title,
					"created_at":  rec.CreatedAt.Format(time.RFC3339Nano),
				})
			}
			return toolregistry.ResultJSON(map[string]any{
				"agent_id": agentID,
				"items":    items,
			})
		}}
}
