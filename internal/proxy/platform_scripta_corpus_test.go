package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

func TestScriptaCorpusPublicationRequiresAuthAndBindsOwnerFromCredential(t *testing.T) {
	var gotOwner string
	var gotBody platform.ScriptaCorpusHandoffRequest
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/publications/scripta-corpus" {
			t.Errorf("corpusd path = %s", r.URL.Path)
		}
		if r.Header.Get("X-Internal-Caller") != "true" {
			t.Errorf("missing internal caller marker")
		}
		gotOwner = r.URL.Query().Get("owner_id")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(platform.PublishTextureResponse{
			PublicationID: "pub-1", PublicationVersionID: "pub-1-v1",
			RoutePath: "/pub/texture/retention-note", ContentHash: gotBody.ContentSHA256,
			RetrievalSourceID: "src-1", RetrievalSpanIDs: []string{"span-1"},
			CitationIDs: []string{"cite-1"}, State: "published", Revision: 1,
		})
	}))
	defer corpusd.Close()
	h, priv := opinionTestHandler(t, "http://127.0.0.1:1", corpusd.URL)

	now := time.Now().UTC()
	handoff := platform.ScriptaCorpusHandoffRequest{
		Schema: platform.ScriptaCorpusHandoffSchema, SourceDocID: "scripta:doc-1",
		SourceRevisionID: "scripta:v1", RevisionNumber: 1, Title: "Retention note",
		Content: "Public retention note", ContentSHA256: "hash-placeholder",
		Consent:  platform.ScriptaCorpusHandoffConsent{Granted: true, GrantedBy: "user-1", GrantedAt: now.Format(time.RFC3339Nano), Audience: "public", Scope: "document", ContentSHA256: "hash-placeholder"},
		Metadata: platform.ScriptaCorpusHandoffMetadata{SourceKind: "scripta_document", DocumentID: "doc-1", VersionID: "v1", Filename: "note.md"},
	}
	handoff.Metadata.Provenance.Origin = "scripta"
	handoff.Metadata.Provenance.UserID = "user-1"
	raw, _ := json.Marshal(handoff)

	post := func(withCookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/corpus/publications", strings.NewReader(string(raw)))
		if withCookie {
			req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWTWithEmail(priv, "user-1", "owner@example.com")})
		}
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		return w
	}
	if w := post(false); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous corpus handoff = %d, want 401", w.Code)
	}
	if gotOwner != "" {
		t.Fatalf("anonymous call reached corpusd: owner=%q", gotOwner)
	}
	if w := post(true); w.Code != http.StatusCreated {
		t.Fatalf("authenticated corpus handoff = %d body=%s", w.Code, w.Body.String())
	}
	if gotOwner != "user-1" {
		t.Fatalf("corpusd owner = %q, want authenticated user-1", gotOwner)
	}
	if gotBody.Schema != platform.ScriptaCorpusHandoffSchema || gotBody.Metadata.DocumentID != "doc-1" {
		t.Fatalf("forwarded handoff = %+v", gotBody)
	}
}
