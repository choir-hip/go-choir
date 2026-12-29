package textureowner

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Failure list for HandleOpenTextureFile with owner-literal text (2026-12-21):
//  1. Opening an external owner's imported file whose text contains "[1]", "[1] [1]" or "Source:" succeeds with 201 Created, persists the alias and keeps the literal text.
//  2. Reopening the same source_path resolves the existing alias (200 OK, Created=false).
//  3. Editing that opened non-lifecycle document as plain text keeps "[1]" without validation refusal.
//  4. An in-process caller (empty RemoteAddr) opening text with "[1]" is refused with 400 Bad Request and leaves zero orphan documents or aliases behind.
func TestHandleOpenTextureFileOwnerLiteralAndStrictInProcess(t *testing.T) {
	literal := "Kobo citation [1] [1] dedup fix.\nSource: Overnight Campaign Briefing 2026-12-20."

	t.Run("external owner file open accepts literal [1] and Source:, reopens alias, and allows plain-text edit", func(t *testing.T) {
		_, handler := testAPISetup(t)
		body, _ := json.Marshal(textureOpenFileRequest{
			SourcePath:     "Imported documents/Overnight Campaign Briefing 2026-12-20.md",
			Title:          "Overnight Campaign Briefing 2026-12-20.md",
			InitialContent: literal,
		})
		req := authenticatedRequest(http.MethodPost, "/api/texture/files/open", string(body), "user-file-owner")
		w := httptest.NewRecorder()
		handler.HandleTextureOpenFile(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("HandleTextureOpenFile status = %d, want 201; body=%s", w.Code, w.Body.String())
		}
		var opened textureOpenFileResponse
		if err := json.Unmarshal(w.Body.Bytes(), &opened); err != nil {
			t.Fatalf("decode open response: %v", err)
		}
		if !opened.Created || opened.DocID == "" || opened.CurrentRevisionID == "" {
			t.Fatalf("unexpected open response: %+v", opened)
		}
		rev, err := handler.Store.GetTextureRevisionOG(t.Context(), "user-file-owner", opened.CurrentRevisionID)
		if err != nil {
			t.Fatalf("GetTextureRevisionOG: %v", err)
		}
		if !revisionResponseFromRecord(rev).OwnerLiteral {
			t.Fatal("missing literal edit response hint")
		}
		if rev.Content != literal {
			t.Fatalf("stored content = %q, want %q", rev.Content, literal)
		}

		// Reopen resolves existing alias.
		req2 := authenticatedRequest(http.MethodPost, "/api/texture/files/open", string(body), "user-file-owner")
		w2 := httptest.NewRecorder()
		handler.HandleTextureOpenFile(w2, req2)
		if w2.Code != http.StatusOK {
			t.Fatalf("reopen status = %d, want 200; body=%s", w2.Code, w2.Body.String())
		}
		var reopened textureOpenFileResponse
		if err := json.Unmarshal(w2.Body.Bytes(), &reopened); err != nil {
			t.Fatalf("decode reopen response: %v", err)
		}
		if reopened.Created || reopened.DocID != opened.DocID {
			t.Fatalf("reopen = %+v, want Created=false DocID=%s", reopened, opened.DocID)
		}

		// Subsequent plain-text owner edit preserves [1].
		editedText := literal + "\nEdited note [2]."
		editBody, _ := json.Marshal(map[string]any{
			"content":            editedText,
			"parent_revision_id": opened.CurrentRevisionID,
		})
		editReq := authenticatedRequest(http.MethodPost, "/api/texture/documents/"+opened.DocID+"/revisions", string(editBody), "user-file-owner")
		editW := httptest.NewRecorder()
		handler.HandleTextureRouter(editW, editReq)
		if editW.Code != http.StatusCreated {
			t.Fatalf("edit status = %d, want 201; body=%s", editW.Code, editW.Body.String())
		}
		var editResp textureRevisionResponse
		if err := json.Unmarshal(editW.Body.Bytes(), &editResp); err != nil {
			t.Fatalf("decode edit response: %v", err)
		}
		if editResp.Content != editedText {
			t.Fatalf("edited content = %q, want %q", editResp.Content, editedText)
		}

		// Stale-head rebase on an owner-literal doc preserves [1].
		rebaseBody, _ := json.Marshal(map[string]any{
			"content":            literal + "\nRebased note [3].",
			"parent_revision_id": opened.CurrentRevisionID,
			"allow_rebase":       true,
		})
		rebaseReq := authenticatedRequest(http.MethodPost, "/api/texture/documents/"+opened.DocID+"/revisions", string(rebaseBody), "user-file-owner")
		rebaseW := httptest.NewRecorder()
		handler.HandleTextureRouter(rebaseW, rebaseReq)
		if rebaseW.Code != http.StatusCreated {
			t.Fatalf("rebase status = %d, want 201; body=%s", rebaseW.Code, rebaseW.Body.String())
		}

		var rebaseResp textureRevisionResponse
		if err := json.Unmarshal(rebaseW.Body.Bytes(), &rebaseResp); err != nil {
			t.Fatalf("decode rebase response: %v", err)
		}

		// An in-process caller (RemoteAddr == "") editing an owner-literal doc stays strict.
		inProcEditBody, _ := json.Marshal(map[string]any{
			"content":            "Agent-style claim [1].",
			"parent_revision_id": rebaseResp.RevisionID,
		})
		inProcEditReq := authenticatedRequest(http.MethodPost, "/api/texture/documents/"+opened.DocID+"/revisions", string(inProcEditBody), "user-file-owner")
		inProcEditReq.RemoteAddr = ""
		inProcEditW := httptest.NewRecorder()
		handler.HandleTextureRouter(inProcEditW, inProcEditReq)
		if inProcEditW.Code != http.StatusBadRequest {
			t.Fatalf("in-process edit status = %d, want 400; body=%s", inProcEditW.Code, inProcEditW.Body.String())
		}
	})

	t.Run("in-process caller with [1] is refused with 400 and leaves no orphan document", func(t *testing.T) {
		_, handler := testAPISetup(t)
		body, _ := json.Marshal(textureOpenFileRequest{
			SourcePath:     "Imported documents/InProcess.md",
			Title:          "InProcess.md",
			InitialContent: literal,
		})
		req := authenticatedRequest(http.MethodPost, "/api/texture/files/open", string(body), "user-inprocess")
		req.RemoteAddr = "" // choir.ProductAPI in-process caller marker
		w := httptest.NewRecorder()
		handler.HandleTextureOpenFile(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("in-process HandleTextureOpenFile status = %d, want 400; body=%s", w.Code, w.Body.String())
		}
		docs, err := handler.Store.ListTextureDocumentsByOwnerOG(t.Context(), "user-inprocess", 10)
		if err != nil {
			t.Fatalf("ListTextureDocumentsByOwnerOG: %v", err)
		}
		if len(docs) != 0 {
			t.Fatalf("refused file open left %d orphan document(s): %+v", len(docs), docs)
		}
	})
}

func TestOpenCopyBindsOwnerAndComputerBeforeCreation(t *testing.T) {
	_, handler := testAPISetup(t)
	for _, tc := range []struct {
		owner, computer string
		status          int
	}{
		{"", "", 409}, {"other", "autoputer-test", 409}, {"user-file-owner", "other", 409},
		{"user-file-owner", "autoputer-test", 201}, {"user-file-owner", "autoputer-test", 200},
	} {
		body, _ := json.Marshal(map[string]string{"source_path": "Imported documents/note.md", "title": "note.md", "initial_content": "text", "expected_owner": tc.owner, "expected_computer": tc.computer})
		r := authenticatedRequest(http.MethodPost, "/api/texture/files/open-scoped", string(body), "user-file-owner")
		w := httptest.NewRecorder()
		handler.HandleTextureRouter(w, r)
		if w.Code != tc.status {
			t.Fatalf("got %d want %d", w.Code, tc.status)
		}
	}
}
