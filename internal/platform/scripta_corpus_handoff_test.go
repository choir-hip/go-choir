package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testScriptaHandoff(owner, content, hash string, now time.Time) ScriptaCorpusHandoffRequest {
	project := "project-scripta-1"
	return ScriptaCorpusHandoffRequest{
		Schema:           ScriptaCorpusHandoffSchema,
		SourceDocID:      "scripta:doc-scripta-1",
		SourceRevisionID: "scripta:version-scripta-1",
		RevisionNumber:   1,
		Title:            "Retention field note",
		Content:          content,
		ContentSHA256:    hash,
		Consent: ScriptaCorpusHandoffConsent{
			Granted:       true,
			GrantedBy:     owner,
			GrantedAt:     now.Format(time.RFC3339Nano),
			Audience:      "public",
			Scope:         "document",
			ContentSHA256: hash,
		},
		Metadata: ScriptaCorpusHandoffMetadata{
			SourceKind: "scripta_document",
			DocumentID: "doc-scripta-1",
			VersionID:  "version-scripta-1",
			Filename:   "Retention Field Note.md",
			ProjectID:  &project,
		},
	}
}

func TestScriptaCorpusHandoffPublishesAndIndexesForRetrieval(t *testing.T) {
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), "")
	handler := NewHandler(svc)
	ctx := context.Background()
	now := time.Now().UTC()
	owner := "owner-scripta-1"
	scriptaUser := "scripta-user-1"
	content := "Grounded field note: the retention schedule keeps records for seven years. Quote this sentence."
	hash := sha256Hex([]byte(content))
	req := testScriptaHandoff(owner, content, hash, now)
	req.Metadata.Provenance.Origin = "scripta"
	req.Metadata.Provenance.UserID = scriptaUser
	req.Metadata.Provenance.ExtractedAt = now.Format(time.RFC3339Nano)

	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	route := "/internal/platform/publications/scripta-corpus?owner_id=" + owner
	do := func(body []byte, internal bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body))
		if internal {
			r.Header.Set("X-Internal-Caller", "true")
		}
		w := httptest.NewRecorder()
		handler.HandleInternalScriptaCorpusHandoff(w, r)
		return w
	}

	if w := do(body, false); w.Code != http.StatusForbidden {
		t.Fatalf("missing internal caller = %d, want 403", w.Code)
	}

	// Wrong consent/hash/content are refused by the receiver itself.
	for name, mutate := range map[string]func(*ScriptaCorpusHandoffRequest){
		"no consent":         func(r *ScriptaCorpusHandoffRequest) { r.Consent.Granted = false },
		"nonpublic":          func(r *ScriptaCorpusHandoffRequest) { r.Consent.Audience = "private" },
		"wrong owner":        func(r *ScriptaCorpusHandoffRequest) { r.Consent.GrantedBy = "someone-else" },
		"wrong hash":         func(r *ScriptaCorpusHandoffRequest) { r.Consent.ContentSHA256 = strings.Repeat("0", 64) },
		"bad content":        func(r *ScriptaCorpusHandoffRequest) { r.Content = "changed after consent" },
		"wrong schema":       func(r *ScriptaCorpusHandoffRequest) { r.Schema = "other" },
		"no provenance user": func(r *ScriptaCorpusHandoffRequest) { r.Metadata.Provenance.UserID = "" },
		"wrong origin":       func(r *ScriptaCorpusHandoffRequest) { r.Metadata.Provenance.Origin = "other" },
	} {
		bad := req
		mutate(&bad)
		raw, _ := json.Marshal(bad)
		if w := do(raw, true); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, body %s; want 400", name, w.Code, w.Body.String())
		}
	}

	w := do(body, true)
	if w.Code != http.StatusCreated {
		t.Fatalf("valid handoff = %d body=%s", w.Code, w.Body.String())
	}
	var resp PublishTextureResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.PublicationID == "" || resp.PublicationVersionID == "" || resp.RoutePath == "" ||
		resp.ContentHash != hash || resp.RetrievalSourceID == "" || len(resp.RetrievalSpanIDs) == 0 {
		t.Fatalf("incomplete publication response: %+v", resp)
	}
	if len(resp.CitationIDs) == 0 || resp.State != "published" {
		t.Fatalf("publication response lacks citations/state: %+v", resp)
	}

	// Publishing the same revision again replays the existing version.
	if replayW := do(body, true); replayW.Code != http.StatusCreated {
		t.Fatalf("replay handoff = %d body=%s", replayW.Code, replayW.Body.String())
	} else {
		var replay PublishTextureResponse
		if err := json.NewDecoder(replayW.Body).Decode(&replay); err != nil {
			t.Fatal(err)
		}
		if !replay.Replayed || replay.PublicationID != resp.PublicationID || replay.PublicationVersionID != resp.PublicationVersionID {
			t.Fatalf("replay response = %+v, want same publication marked replayed", replay)
		}
		if replay.RetrievalSourceID != resp.RetrievalSourceID || len(replay.RetrievalSpanIDs) != 1 || replay.RetrievalSpanIDs[0] != resp.RetrievalSpanIDs[0] {
			t.Fatalf("replay retrieval ids = source %q spans %v, want source %q spans %v", replay.RetrievalSourceID, replay.RetrievalSpanIDs, resp.RetrievalSourceID, resp.RetrievalSpanIDs)
		}
	}

	// The existing Choir retrieval search now returns the handed-off work
	// with the publication, source, span and content provenance Scripta needs.
	found, err := svc.SearchPublished(ctx, "retention schedule")
	if err != nil {
		t.Fatalf("search published: %v", err)
	}
	if len(found.Results) != 1 {
		t.Fatalf("retrieval results = %+v, want 1", found.Results)
	}
	got := found.Results[0]
	if got.PublicationID != resp.PublicationID || got.PublicationVersionID != resp.PublicationVersionID ||
		got.Title != req.Title || got.RoutePath != resp.RoutePath ||
		got.ContentHash != hash || got.SourceID != resp.RetrievalSourceID ||
		got.SpanID != resp.RetrievalSpanIDs[0] || !strings.Contains(got.Snippet, "retention schedule") {
		t.Fatalf("retrieval result = %+v; response=%+v", got, resp)
	}
}
