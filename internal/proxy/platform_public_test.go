package proxy

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

func TestPlatformPublicationResolveIsPublicAndInternalOnly(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	var gotInternal, gotView string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotInternal = r.Header.Get("X-Internal-Caller")
		switch r.URL.Path {
		case "/internal/platform/publications/resolve":
			if r.URL.Query().Get("route") != "/pub/texture/test" {
				t.Fatalf("platform route query: %s", r.URL.RawQuery)
			}
			gotView = r.URL.Query().Get("view")
			_ = json.NewEncoder(w).Encode(platform.PublicationBundle{
				Route:       platform.PublicationRoute{Path: "/pub/texture/test", State: "active"},
				Publication: platform.PublicationSummary{ID: "pub-1", Title: "Public"},
				Version:     platform.PublicationVersionSummary{ID: "pubver-1", ContentHash: "hash", SourceRevisionHash: "source-hash"},
				Artifact:    platform.PublicationArtifact{Content: "public content"},
			})
		case "/internal/platform/publications/export":
			if r.URL.Query().Get("route") != "/pub/texture/test" || r.URL.Query().Get("format") != "md" {
				t.Fatalf("platform export query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(platform.PublicationExport{
				RoutePath:            "/pub/texture/test",
				PublicationID:        "pub-1",
				PublicationVersionID: "pubver-1",
				Format:               "md",
				MediaType:            "text/markdown; charset=utf-8",
				Filename:             "test.md",
				Content:              "public content",
				ContentHash:          "hash",
			})
		default:
			t.Fatalf("corpusd path: got %s", r.URL.Path)
		}
	}))
	defer corpusd.Close()

	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0",
		ComputerURL:       "http://127.0.0.1:1",
		AuthPublicKeyPath: "/unused/in/test",
		CorpusdURL:        corpusd.URL}, pub)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/test", nil)
	w := httptest.NewRecorder()
	h.HandleAPI(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve status: got %d body %s", w.Code, w.Body.String())
	}
	if gotInternal != "true" {
		t.Fatalf("missing internal caller header")
	}
	if gotView != "" {
		t.Fatalf("plain resolve forwarded view=%q", gotView)
	}
	// The reader's poll asks for the nav alone; any other view is dropped.
	for _, c := range []struct{ query, want string }{{"&view=nav", "nav"}, {"&view=everything", ""}} {
		gotView = "unset"
		navW := httptest.NewRecorder()
		h.HandleAPI(navW, httptest.NewRequest(http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/test"+c.query, nil))
		if navW.Code != http.StatusOK || gotView != c.want {
			t.Fatalf("resolve%s: status %d, forwarded view=%q, want %q", c.query, navW.Code, gotView, c.want)
		}
	}
	exportReq := httptest.NewRequest(http.MethodGet, "/api/platform/publications/export?route=/pub/texture/test&format=md", nil)
	exportW := httptest.NewRecorder()
	h.HandleAPI(exportW, exportReq)
	if exportW.Code != http.StatusOK {
		t.Fatalf("export status: got %d body %s", exportW.Code, exportW.Body.String())
	}
	var exportResp platform.PublicationExport
	if err := json.NewDecoder(exportW.Body).Decode(&exportResp); err != nil {
		t.Fatalf("decode export response: %v", err)
	}
	if exportResp.Content != "public content" || exportResp.Format != "md" {
		t.Fatalf("export response = %#v", exportResp)
	}
}

func TestPlatformPublicationResolveAndExportPropagateNotFound(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Caller") != "true" {
			t.Fatalf("corpusd missing internal caller header")
		}
		switch r.URL.Path {
		case "/internal/platform/publications/resolve", "/internal/platform/publications/export":
			http.NotFound(w, r)
		default:
			t.Fatalf("corpusd path: got %s", r.URL.Path)
		}
	}))
	defer corpusd.Close()

	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0",
		ComputerURL:       "http://127.0.0.1:1",
		AuthPublicKeyPath: "/unused/in/test",
		CorpusdURL:        corpusd.URL}, pub)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	resolveReq := httptest.NewRequest(http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/private", nil)
	resolveW := httptest.NewRecorder()
	h.HandleAPI(resolveW, resolveReq)
	if resolveW.Code != http.StatusNotFound {
		t.Fatalf("resolve status: got %d body %s, want 404", resolveW.Code, resolveW.Body.String())
	}

	exportReq := httptest.NewRequest(http.MethodGet, "/api/platform/publications/export?route=/pub/texture/private&format=md", nil)
	exportW := httptest.NewRecorder()
	h.HandleAPI(exportW, exportReq)
	if exportW.Code != http.StatusNotFound {
		t.Fatalf("export status: got %d body %s, want 404", exportW.Code, exportW.Body.String())
	}
}

// The Autopaper front list is public (no session) and reads corpusd alone:
// the proxy never resolves or calls a computer for it, so the front page
// stays up while the paper computer is stopped (Cut 2 unit 2b).
func TestPlatformFrontStoriesIsPublicAndNeverCallsAComputer(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("front list reached a computer: %s %s", r.Method, r.URL.Path)
		http.Error(w, "computer stopped", http.StatusServiceUnavailable)
	}))
	defer guest.Close()
	var gotInternal, gotQuery string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/publications/front" {
			t.Fatalf("corpusd path: got %s", r.URL.Path)
		}
		gotInternal = r.Header.Get("X-Internal-Caller")
		gotQuery = r.URL.RawQuery
		if r.URL.Query().Get("cursor") == "bad" || r.URL.Query().Get("section") == "sports" {
			http.Error(w, `{"error":"invalid cursor"}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(platform.FrontPage{
			Stories: []platform.FrontStory{{
				PublicationID:  "pub-1",
				Title:          "Harbor reopens",
				Dek:            "The harbor reopened at dawn.",
				VersionCount:   3,
				LatestRevision: 3,
				Route:          platform.FrontRoute{Bare: "/pub/texture/harbor-abc", Permalink: "/pub/texture/harbor-abc/v3"},
			}},
			NextCursor: "next",
		})
	}))
	defer corpusd.Close()

	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0",
		ComputerURL:       guest.URL,
		AuthPublicKeyPath: "/unused/in/test",
		CorpusdURL:        corpusd.URL}, pub)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/platform/publications/front?limit=5&cursor=abc&section=us_politics", nil)
	w := httptest.NewRecorder()
	h.HandleAPI(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("front status: got %d body %s", w.Code, w.Body.String())
	}
	if gotInternal != "true" {
		t.Fatalf("missing internal caller header")
	}
	if gotQuery != "cursor=abc&limit=5&section=us_politics" {
		t.Fatalf("corpusd query = %q", gotQuery)
	}
	var page platform.FrontPage
	if err := json.NewDecoder(w.Body).Decode(&page); err != nil {
		t.Fatalf("decode front: %v", err)
	}
	if len(page.Stories) != 1 || page.Stories[0].VersionCount != 3 || page.NextCursor != "next" {
		t.Fatalf("front page = %+v", page)
	}

	badW := httptest.NewRecorder()
	h.HandleAPI(badW, httptest.NewRequest(http.MethodGet, "/api/platform/publications/front?cursor=bad", nil))
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor status: got %d", badW.Code)
	}
	badSectionW := httptest.NewRecorder()
	h.HandleAPI(badSectionW, httptest.NewRequest(http.MethodGet, "/api/platform/publications/front?section=sports", nil))
	if badSectionW.Code != http.StatusBadRequest {
		t.Fatalf("bad section status: got %d", badSectionW.Code)
	}
	postW := httptest.NewRecorder()
	h.HandleAPI(postW, httptest.NewRequest(http.MethodPost, "/api/platform/publications/front", nil))
	if postW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status: got %d", postW.Code)
	}
}

// The proposal is recorded for its author by corpusd and nowhere else. R3d
// deleted the author guest's /internal/texture/proposals route; the proxy
// used to POST there anyway (after resolving, and so starting, the author's
// computer) and always fell back (docs/archive/problems/surface-broken-calls-2026-10-14.md,
// item 2). Failure modes pinned: a request reaches the author computer, the
// proxy calls corpusd's delivery-state route, or the client sees a delivery
// state corpusd did not record.
func TestHandlePublicationProposalReadsPrivateDerivativeAndPostsProjection(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var gotPlatformReq platform.SubmitPublicationProposalRequest
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Caller") != "true" {
			t.Fatalf("corpusd missing internal caller header")
		}
		switch r.URL.Path {
		case "/internal/platform/publications/pub-1/proposals":
			if err := json.NewDecoder(r.Body).Decode(&gotPlatformReq); err != nil {
				t.Fatalf("decode platform proposal request: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(platform.SubmitPublicationProposalResponse{
				ProposalID:           "readerprop-1",
				PublicationID:        "pub-1",
				PublicationVersionID: "pubver-1",
				SourceOwnerID:        "author-1",
				SubmitterID:          "reader-1",
				ContentHash:          "hash",
				DeliveryID:           "delivery-1",
				DeliveryState:        "recorded_for_author",
				State:                "proposed",
			})
		default:
			t.Fatalf("corpusd path: got %s", r.URL.Path)
		}
	}))
	defer corpusd.Close()

	autoputer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/texture/documents/doc-1":
			if r.Header.Get("X-Authenticated-User") != "reader-1" {
				t.Fatalf("autoputer trusted user header: got %q", r.Header.Get("X-Authenticated-User"))
			}
			_ = json.NewEncoder(w).Encode(autoputerTextureDocument{
				DocID:             "doc-1",
				OwnerID:           "reader-1",
				Title:             "My derivative",
				CurrentRevisionID: "rev-1",
			})
		case "/api/texture/revisions/rev-1":
			if r.Header.Get("X-Authenticated-User") != "reader-1" {
				t.Fatalf("autoputer trusted user header: got %q", r.Header.Get("X-Authenticated-User"))
			}
			_ = json.NewEncoder(w).Encode(autoputerTextureRevision{
				RevisionID: "rev-1",
				DocID:      "doc-1",
				OwnerID:    "reader-1",
				Content:    "reader proposal content",
			})
		case "/api/texture/documents/doc-1/models":
			http.NotFound(w, r) // a computer that cannot answer publishes without provenance
		default:
			t.Fatalf("autoputer path: got %s", r.URL.Path)
		}
	}))
	defer autoputer.Close()

	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0",
		ComputerURL:       autoputer.URL,
		AuthPublicKeyPath: "/unused/in/test",
		CorpusdURL:        corpusd.URL}, pub)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	body := `{"doc_id":"doc-1","revision_id":"rev-1","publication_version_id":"pubver-1","transclusions":[{"source_kind":"published_texture_span","publication_id":"pub-1","publication_version_id":"pubver-1","span_id":"span-1","content_hash":"hash","snapshot_text":"source"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/platform/publications/pub-1/proposals", strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(priv, "reader-1")})
	w := httptest.NewRecorder()
	h.HandleAPI(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("proposal status: got %d body %s", w.Code, w.Body.String())
	}
	if gotPlatformReq.SubmitterID != "reader-1" || gotPlatformReq.SubmitterDocID != "doc-1" || gotPlatformReq.SubmitterRevisionID != "rev-1" {
		t.Fatalf("platform proposal private source mismatch: %#v", gotPlatformReq)
	}
	if gotPlatformReq.Content != "reader proposal content" {
		t.Fatalf("platform proposal content: %q", gotPlatformReq.Content)
	}
	if len(gotPlatformReq.Transclusions) != 1 || gotPlatformReq.Transclusions[0].SpanID != "span-1" {
		t.Fatalf("platform proposal transclusions: %#v", gotPlatformReq.Transclusions)
	}
	if strings.Contains(w.Body.String(), "source_owner_id") {
		t.Fatalf("client proposal response leaked source owner: %s", w.Body.String())
	}
	var clientResp publicationProposalClientResponse
	if err := json.NewDecoder(w.Body).Decode(&clientResp); err != nil {
		t.Fatalf("decode client proposal response: %v", err)
	}
	if clientResp.DeliveryState != "recorded_for_author" {
		t.Fatalf("client delivery_state = %q, want corpusd's recorded_for_author", clientResp.DeliveryState)
	}
}

func TestPublicEventsReadOnly(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	corpus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/internal/platform/events" || r.URL.RawQuery != "beat=world&limit=1" || r.Header.Get("X-Internal-Caller") != "true" {
			t.Errorf("unexpected relay %v", r.URL)
		}
		w.Write([]byte(`{"events":[{"title":"Harbor"}]}`))
	}))
	defer corpus.Close()
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0", ComputerURL: corpus.URL, AuthPublicKeyPath: "/unused/in/test", CorpusdURL: corpus.URL}, pub)
	if err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]int{"GET": 200, "POST": 405} {
		w := httptest.NewRecorder()
		h.HandleAPI(w, httptest.NewRequest(method, "/api/platform/events?beat=world&limit=1&owner=ignored", nil))
		if w.Code != want || want == 200 && !strings.Contains(w.Body.String(), "Harbor") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}

// Failure list for public resolve & front Cache-Control headers:
//
//	CC1. Explicit historical /api/platform/publications/resolve omits
//	     "public, max-age=60, stale-while-revalidate=300".
//	CC2. /api/platform/publications/resolve?view=nav caches publicly instead of
//	     sending "no-store".
//	CC3. Error responses (404, 502, 400, 405) from resolve or front leak public
//	     max-age headers.
//	CC4. Live Front, section or bare Texture permits stale reuse.
//	CC5. Visitor Authorization or Cookie headers leak to corpusd on resolve or
//	     front requests.
func TestPlatformPublicResolveAndFrontCacheControlAndNoCredentialLeak(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	var gotAuth, gotCookie string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		switch r.URL.Path {
		case "/internal/platform/publications/resolve":
			switch r.URL.Query().Get("route") {
			case "/pub/texture/missing":
				http.NotFound(w, r)
				return
			case "/pub/texture/error":
				http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(platform.PublicationBundle{
				Route:       platform.PublicationRoute{Path: r.URL.Query().Get("route"), State: "active"},
				Publication: platform.PublicationSummary{ID: "pub-1", Title: "Public"},
			})
		case "/internal/platform/publications/front":
			switch r.URL.Query().Get("cursor") {
			case "bad":
				http.Error(w, `{"error":"invalid cursor"}`, http.StatusBadRequest)
				return
			case "boom":
				http.Error(w, `{"error":"db down"}`, http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(platform.FrontPage{
				Stories: []platform.FrontStory{{PublicationID: "pub-1", Title: "Harbor"}},
			})
		default:
			t.Fatalf("unexpected corpusd path: %s", r.URL.Path)
		}
	}))
	defer corpusd.Close()

	h, err := NewHandler(&Config{
		AllowDirectAutoputerForTests: true,
		Port:                         "0",
		ComputerURL:                  "http://127.0.0.1:1",
		AuthPublicKeyPath:            "/unused/in/test",
		CorpusdURL:                   corpusd.URL,
	}, pub)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	call := func(method, target string) *httptest.ResponseRecorder {
		gotAuth, gotCookie = "", ""
		req := httptest.NewRequest(method, target, nil)
		req.Header.Set("Authorization", "Bearer visitor-secret")
		req.Header.Set("Cookie", "choir_access=visitor-secret")
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		if gotAuth != "" || gotCookie != "" {
			t.Fatalf("CC5 credentials leaked to corpusd for %s: auth=%q cookie=%q", target, gotAuth, gotCookie)
		}
		return w
	}

	// CC1: explicit version gets public max-age=60, stale-while-revalidate=300.
	w := call(http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/story/v2")
	if w.Code != http.StatusOK {
		t.Fatalf("resolve status = %d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=60, stale-while-revalidate=300" {
		t.Fatalf("CC1 resolve Cache-Control = %q, want %q", cc, "public, max-age=60, stale-while-revalidate=300")
	}

	// CC2: view=nav poll must send no-store so newer revisions are never stale.
	w = call(http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/story&view=nav")
	if w.Code != http.StatusOK {
		t.Fatalf("resolve nav status = %d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("CC2 resolve view=nav Cache-Control = %q, want no-store", cc)
	}

	// CC3: resolve errors (404, 502, 400, 405) must explicitly send no-store.
	for _, tc := range []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{"resolve 404", http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/missing", http.StatusNotFound},
		{"resolve 502", http.MethodGet, "/api/platform/publications/resolve?route=/pub/texture/error", http.StatusBadGateway},
		{"resolve 400", http.MethodGet, "/api/platform/publications/resolve", http.StatusBadRequest},
		{"resolve 405", http.MethodPost, "/api/platform/publications/resolve?route=/pub/texture/story", http.StatusMethodNotAllowed},
	} {
		w = call(tc.method, tc.path)
		if w.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d", tc.name, w.Code, tc.want)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("CC3 %s Cache-Control = %q, want no-store", tc.name, cc)
		}
	}

	// CC4: each fresh request must reach the live publication resolver.
	for _, path := range []string{"publications/front?limit=20", "publications/front?section=world", "publications/resolve?route=/pub/texture/story", "publications/resolve?route=/pub/texture/desk-front"} {
		w = call(http.MethodGet, "/api/platform/"+path)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("CC4 %s status %d Cache-Control = %q", path, w.Code, w.Header().Get("Cache-Control"))
		}
	}

	// CC3 for front: 400, 502, 405 must explicitly send no-store.
	for _, tc := range []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{"front 400", http.MethodGet, "/api/platform/publications/front?cursor=bad", http.StatusBadRequest},
		{"front 502", http.MethodGet, "/api/platform/publications/front?cursor=boom", http.StatusBadGateway},
		{"front 405", http.MethodPost, "/api/platform/publications/front", http.StatusMethodNotAllowed},
	} {
		w = call(tc.method, tc.path)
		if w.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d", tc.name, w.Code, tc.want)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("CC3 %s Cache-Control = %q, want no-store", tc.name, cc)
		}
	}
}

// Failure list: anonymous nested desk reads require a computer or drop the slug.
func TestPublicDeskTexture(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	corpus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/desks/texture" || r.URL.Query().Get("slug") != "technology/ai" || r.Header.Get("X-Internal-Caller") != "true" {
			t.Error(r.URL)
		}
		w.Write([]byte(`{"desk_slug":"technology/ai","version":2}`))
	}))
	defer corpus.Close()
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0", ComputerURL: corpus.URL, AuthPublicKeyPath: "/unused/in/test", CorpusdURL: corpus.URL}, pub)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.HandleAPI(w, httptest.NewRequest("GET", "/api/platform/desks/texture?slug=technology%2Fai", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "technology/ai") {
		t.Fatal(w.Code, w.Body.String())
	}
}
