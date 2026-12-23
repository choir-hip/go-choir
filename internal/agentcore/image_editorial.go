package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Texture's explicit story image choice or refusal. The host binds the call
// to the cell's own owner, computer and document (never a document named by
// the model), and forwards it to corpusd's publication image route, which
// revalidates the candidate and writes the attachment or refusal marker.

type storyImageClient interface {
	StoryImage(ctx context.Context, req map[string]any) (json.RawMessage, error)
}

func storyImageDocID(exec toolregistry.ExecutionContext) string {
	if exec.RunRecord != nil {
		if id := strings.TrimSpace(metadataStringValue(exec.RunRecord.Metadata, "doc_id")); id != "" {
			return id
		}
	}
	return strings.TrimSpace(exec.ChannelID)
}

func (rt *Runtime) storyImageEgress(ctx context.Context, deskRole string, cellExec toolregistry.ExecutionContext, action yaegikernel.BrokerAction, payload json.RawMessage) (json.RawMessage, error) {
	if !deskmanifest.IsDocumentCustodian(deskRole) {
		return nil, fmt.Errorf("refused: desk %q may not choose story images", deskRole)
	}
	owner := strings.TrimSpace(cellExec.OwnerID)
	computer := strings.TrimSpace(cellExec.ComputerID)
	if owner == "" && cellExec.RunRecord != nil {
		owner = strings.TrimSpace(cellExec.RunRecord.OwnerID)
	}
	if computer == "" && cellExec.RunRecord != nil {
		computer = strings.TrimSpace(cellExec.RunRecord.ComputerID)
	}
	docID := storyImageDocID(cellExec)
	if owner == "" || computer == "" || docID == "" {
		return nil, fmt.Errorf("story image: the cell names no owner, computer or document")
	}
	body := map[string]any{"owner_id": owner, "computer_id": computer, "doc_id": docID}
	switch action {
	case yaegikernel.ActionSelectStoryImage:
		var req yaegikernel.SelectStoryImagePayload
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("story image: decode selection: %w", err)
		}
		if strings.TrimSpace(req.CandidateID) == "" {
			return nil, fmt.Errorf("story image: candidate_id is required")
		}
		if strings.TrimSpace(req.AltText) == "" {
			return nil, fmt.Errorf("story image: alt_text is required")
		}
		body["action"] = "select"
		body["candidate_id"] = strings.TrimSpace(req.CandidateID)
		body["alt_text"] = strings.TrimSpace(req.AltText)
		body["caption"] = strings.TrimSpace(req.Caption)
		body["label"] = strings.TrimSpace(req.Label)
	case yaegikernel.ActionRefuseStoryImage:
		var req yaegikernel.RefuseStoryImagePayload
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("story image: decode refusal: %w", err)
		}
		body["action"] = "refuse"
		body["reason"] = strings.TrimSpace(req.Reason)
	default:
		return nil, fmt.Errorf("story image: unsupported action %s", action)
	}
	if rt.researchDeps == nil {
		return nil, fmt.Errorf("story image: the shared corpus store is not configured")
	}
	client, ok := rt.researchDeps.Captures.(storyImageClient)
	if !ok {
		return nil, fmt.Errorf("story image: the shared corpus store is not configured")
	}
	return client.StoryImage(ctx, body)
}
