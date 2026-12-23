package agentcore

// Failure list for the desk egress of editorial images:
//  1. SearchImages in a research or Texture cell does not reach corpusd with
//     the run's own owner and computer; the result is not returned to the cell.
//  2. Texture's SelectStoryImage/RefuseStoryImage drops the host-bound owner,
//     computer or document, accepts a document named by the model, or is
//     served to a desk other than Texture.
//  3. The disclosure gate or run labels omit the new egress calls.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func newImageEgressRuntime(t *testing.T, seen *[]map[string]any) *Runtime {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if seen != nil {
			*seen = append(*seen, body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "action": body["action"], "path": r.URL.Path})
	}))
	t.Cleanup(srv.Close)
	return &Runtime{researchDeps: &researchtools.Dependencies{
		Captures: researchtools.NewCorpusdCaptureSink(srv.URL),
	}}
}

func TestResearchImageSearchEgressReachesCorpusdWithRunScope(t *testing.T) { // 1
	var seen []map[string]any
	rt := newImageEgressRuntime(t, &seen)
	exec := toolregistry.ExecutionContext{RunID: "run-r", OwnerID: "owner-paper", ComputerID: "computer-paper", ChannelID: "doc-r"}
	ctx := toolregistry.WithExecutionContext(context.Background(), exec)
	payload, _ := json.Marshal(yaegikernel.ImageSearchPayload{Query: "Harbor solar array", Entities: []string{"Harbor Authority"}, Limit: 5})
	out, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionImageSearch, payload)
	if err != nil || len(seen) != 1 {
		t.Fatalf("image search egress: out=%s err=%v seen=%v", out, err, seen)
	}
	if seen[0]["owner_id"] != "owner-paper" || seen[0]["computer_id"] != "computer-paper" ||
		seen[0]["query"] != "Harbor solar array" || seen[0]["limit"] != float64(5) {
		t.Fatalf("forwarded image search: %v", seen[0])
	}
	if entities, _ := seen[0]["entities"].([]any); len(entities) != 1 || entities[0] != "Harbor Authority" {
		t.Fatalf("forwarded entities: %v", seen[0])
	}
}

func TestTextureStoryImageEgressBindsOwnerComputerAndDoc(t *testing.T) { // 2
	var seen []map[string]any
	rt := newImageEgressRuntime(t, &seen)
	exec := toolregistry.ExecutionContext{RunID: "run-t", OwnerID: "owner-paper", ComputerID: "computer-paper", ChannelID: "doc-story"}
	ctx := toolregistry.WithExecutionContext(context.Background(), exec)
	selectPayload, _ := json.Marshal(yaegikernel.SelectStoryImagePayload{
		CandidateID: "commons:File:Harbor.jpg", AltText: "The harbor solar array at dawn", Caption: "The harbor solar array", Label: "File photo",
	})
	if out, err := rt.deskEgressRead(ctx, "texture", exec, yaegikernel.ActionSelectStoryImage, selectPayload); err != nil || len(seen) != 1 {
		t.Fatalf("select egress: out=%s err=%v seen=%v", out, err, seen)
	}
	body := seen[0]
	if body["owner_id"] != "owner-paper" || body["computer_id"] != "computer-paper" || body["doc_id"] != "doc-story" ||
		body["action"] != "select" || body["candidate_id"] != "commons:File:Harbor.jpg" ||
		body["alt_text"] != "The harbor solar array at dawn" || body["caption"] != "The harbor solar array" || body["label"] != "File photo" {
		t.Fatalf("forwarded selection: %v", body)
	}
	refusePayload, _ := json.Marshal(yaegikernel.RefuseStoryImagePayload{Reason: "no candidate honestly fits"})
	if _, err := rt.deskEgressRead(ctx, "texture", exec, yaegikernel.ActionRefuseStoryImage, refusePayload); err != nil || len(seen) != 2 {
		t.Fatalf("refuse egress: err=%v seen=%v", err, seen)
	}
	if seen[1]["action"] != "refuse" || seen[1]["reason"] != "no candidate honestly fits" || seen[1]["doc_id"] != "doc-story" {
		t.Fatalf("forwarded refusal: %v", seen[1])
	}
	// Another desk cannot choose images even if it could forge a frame.
	if _, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionSelectStoryImage, selectPayload); err == nil {
		t.Fatal("research desk was served SelectStoryImage")
	}
	if len(seen) != 2 {
		t.Fatalf("refused desk reached corpusd: %v", seen)
	}
	// A Texture cell whose execution context names no document cannot choose one.
	noDoc := toolregistry.ExecutionContext{RunID: "run-t2", OwnerID: "owner-paper", ComputerID: "computer-paper"}
	if _, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), noDoc), "texture", noDoc, yaegikernel.ActionSelectStoryImage, selectPayload); err == nil {
		t.Fatal("a cell naming no document chose an image")
	}
}

func TestEditorialImageEgressIsGatedAndLabelled(t *testing.T) { // 3
	for _, action := range []yaegikernel.BrokerAction{
		yaegikernel.ActionImageSearch, yaegikernel.ActionSelectStoryImage, yaegikernel.ActionRefuseStoryImage,
	} {
		_, _, gated := egressDisclosure(action, json.RawMessage(`{}`))
		if gated != yaegikernel.DisclosureSinkActions[action] || !gated {
			t.Errorf("%s: gate sink %v, frame loop %v", action, gated, yaegikernel.DisclosureSinkActions[action])
		}
	}
	for _, action := range []yaegikernel.BrokerAction{yaegikernel.ActionImageSearch, yaegikernel.ActionSelectStoryImage} {
		labels, reads := egressReadLabels(action, nil, nil)
		if !reads || !labels.Has(types.LabelWorldUntrusted) {
			t.Errorf("%s: labels %v reads %v, want world untrusted", action, labels, reads)
		}
	}
}
