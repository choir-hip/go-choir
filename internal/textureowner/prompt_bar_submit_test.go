package textureowner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
)

// SubmitPromptBar, the prompt bar's submit as a service (K18 G3). The failure
// list, written before the extraction:
//
//  P1 the handler and the service are two submits: the service does not give
//     the receipt /api/prompt-bar answers with, or does not replay on its
//     command id, or loses the 409 of a command whose text changed;
//  P2 a failure is not a *agentcore.PromptBarError carrying the status the
//     handler shows (and wrapping its cause, so errors.Is still finds it);
//  P3 a submit that names the document desk is routed away (a bare media link
//     opens its app and creates no Texture);
//  P4 the service does not satisfy the interface agentcore binds at route
//     registration, so a chat turn addressed to the desk reaches nothing.

var _ agentcore.PromptBarSubmitter = (*Handler)(nil)

func TestSubmitPromptBarReplaysOnItsCommandIDAndRefusesAChangedText(t *testing.T) {
	_, handler := testAPISetup(t)
	in := agentcore.PromptBarSubmission{
		OwnerID: "user-submit-service", CommandID: "chat-turn-1", Direct: true,
		Text: "Draft a short durable note about retry-safe chat turns and why one turn id makes one document.",
	}
	first, err := handler.SubmitPromptBar(context.Background(), in)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if first.SubmissionID == "" || first.DocID == "" || first.TrajectoryID == "" || first.RevisionID == "" ||
		first.CommandID != "chat-turn-1" || first.StatusURL != "/api/prompt-bar/submissions/"+first.SubmissionID || first.CreatedAt.IsZero() {
		t.Fatalf("receipt %+v", first)
	}
	replay, err := handler.SubmitPromptBar(context.Background(), in)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !reflect.DeepEqual(first, replay) {
		t.Fatalf("replay changed the receipt: %+v vs %+v", first, replay)
	}
	changed := in
	changed.Text += " changed"
	_, err = handler.SubmitPromptBar(context.Background(), changed)
	var pe *agentcore.PromptBarError
	if !errors.As(err, &pe) || pe.Status != http.StatusConflict || !errors.Is(err, agentcore.ErrPromptCommandConflict) {
		t.Fatalf("a changed text under one command id = %v, want a 409 PromptBarError wrapping ErrPromptCommandConflict", err)
	}
}

func TestSubmitPromptBarDirectIsNotRoutedAway(t *testing.T) {
	_, handler := testAPISetup(t)
	// A bare media link is the content-URL rule's: the prompt bar opens its app
	// and creates no Texture. An owner who addresses the document desk gets the
	// Texture.
	const link = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	routed, err := handler.SubmitPromptBar(context.Background(), agentcore.PromptBarSubmission{OwnerID: "user-direct", CommandID: "cmd-routed", Text: link})
	if err != nil {
		t.Fatal(err)
	}
	if routed.DocID != "" {
		t.Fatalf("the prompt bar's own submit of a media link created a Texture: %+v", routed)
	}
	direct, err := handler.SubmitPromptBar(context.Background(), agentcore.PromptBarSubmission{OwnerID: "user-direct", CommandID: "cmd-direct", Text: link, Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	if direct.DocID == "" || direct.TrajectoryID == "" {
		t.Fatalf("a submit addressed to the document desk was routed away: %+v", direct)
	}
}

func TestSubmitPromptBarAnswersThePromptBarHandlerReceipt(t *testing.T) {
	_, handler := testAPISetup(t)
	req := authenticatedRequest(http.MethodPost, "/api/prompt-bar", `{"text":"Draft a short note about the shared submit.","command_id":"svc-1"}`, "user-same-submit")
	w := newRecorder()
	handler.HandlePromptBar(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("handler = %d %s", w.Code, w.Body.String())
	}
	got, err := handler.SubmitPromptBar(context.Background(), agentcore.PromptBarSubmission{OwnerID: "user-same-submit", CommandID: "svc-1", Text: "Draft a short note about the shared submit."})
	if err != nil {
		t.Fatalf("the service does not replay the handler's submit: %v", err)
	}
	var resp promptBarSubmitResponse
	decodeBody(t, w, &resp)
	if resp.SubmissionID != got.SubmissionID || resp.DocID != got.DocID || resp.RevisionID != got.RevisionID || resp.TrajectoryID != got.TrajectoryID || resp.StatusURL != got.StatusURL || resp.CommandID != got.CommandID {
		t.Fatalf("handler %+v vs service %+v: two submits", resp, got)
	}
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func decodeBody(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(w.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}
