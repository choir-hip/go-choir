package proxy

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

// The public landing's prompt bar asks the paper a question with no model
// call: GET /api/platform/publications/ask forwards the visitor's words to
// corpusd's published ask (keyword and vector over published stories) and
// answers anyone, signed in or not. Like the front list it never resolves or
// calls a computer, never forwards the visitor's credentials, and bounds what a
// stranger can send (the words 1 to 300 bytes, the count 1 to 24, default 18).
func TestPlatformPublishedAskIsPublicBoundedAndNeverCallsAComputer(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("ask reached a computer: %s %s", r.Method, r.URL.Path)
		http.Error(w, "computer stopped", http.StatusServiceUnavailable)
	}))
	defer guest.Close()

	var calls int
	var gotInternal, gotAuth, gotCookie string
	var gotQuery url.Values
	corpusdFails := false
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/published/ask" {
			t.Fatalf("corpusd path: got %s", r.URL.Path)
		}
		calls++
		gotInternal = r.Header.Get("X-Internal-Caller")
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		gotQuery = r.URL.Query()
		if corpusdFails {
			http.Error(w, `{"error":"vector store exploded: secret detail"}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(platform.PublishedAsk{
			Query:  r.URL.Query().Get("q"),
			Vector: "answered",
			Stories: []platform.AskedStory{{
				FrontStory: platform.FrontStory{
					PublicationID:  "pub-1",
					Title:          "Taiwan fab expands",
					Dek:            "A new fab breaks ground.",
					VersionCount:   2,
					LatestRevision: 2,
					Route:          platform.FrontRoute{Bare: "/pub/texture/taiwan-fab-abc", Permalink: "/pub/texture/taiwan-fab-abc/v2"},
				},
				KeywordRank: 1,
				VectorRank:  2,
			}},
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
	do := func(method, target string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		if mutate != nil {
			mutate(req)
		}
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		return w
	}
	ask := func(q, limit string) string {
		v := url.Values{}
		v.Set("q", q)
		if limit != "" {
			v.Set("limit", limit)
		}
		return "/api/platform/publications/ask?" + v.Encode()
	}

	// A signed-out GET forwards the words and the default limit and answers JSON.
	w := do(http.MethodGet, ask("  semiconductors and energy ", ""), func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer visitor-secret")
		r.Header.Set("Cookie", "choir_session=visitor-secret")
	})
	if w.Code != http.StatusOK {
		t.Fatalf("ask status: got %d body %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type = %q", ct)
	}
	if gotInternal != "true" {
		t.Fatalf("missing internal caller header")
	}
	if gotAuth != "" || gotCookie != "" {
		t.Fatalf("visitor credentials reached corpusd: authorization=%q cookie=%q", gotAuth, gotCookie)
	}
	if gotQuery.Get("q") != "semiconductors and energy" || gotQuery.Get("limit") != "18" {
		t.Fatalf("corpusd query = %v", gotQuery)
	}
	var out platform.PublishedAsk
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatalf("decode ask: %v", err)
	}
	if out.Vector != "answered" || len(out.Stories) != 1 || out.Stories[0].Route.Bare != "/pub/texture/taiwan-fab-abc" || out.Stories[0].KeywordRank != 1 {
		t.Fatalf("ask answer = %+v", out)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=60" {
		t.Fatalf("Cache-Control = %q", cc)
	}

	// The limit is clamped to 1..24 before it reaches corpusd.
	for _, tc := range []struct{ in, want string }{
		{"5", "5"}, {"24", "24"}, {"25", "24"}, {"9999", "24"}, {"0", "1"}, {"-3", "1"}, {" 7 ", "7"},
	} {
		if w := do(http.MethodGet, ask("ai", tc.in), nil); w.Code != http.StatusOK {
			t.Fatalf("limit %q: status %d body %s", tc.in, w.Code, w.Body.String())
		}
		if gotQuery.Get("limit") != tc.want {
			t.Fatalf("limit %q forwarded as %q, want %q", tc.in, gotQuery.Get("limit"), tc.want)
		}
	}
	before := calls
	if w := do(http.MethodGet, ask("ai", "many"), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("non-numeric limit status: got %d", w.Code)
	}

	// Empty, blank and oversized words are refused here, before corpusd is called.
	for name, target := range map[string]string{
		"missing":            "/api/platform/publications/ask",
		"empty":              ask("", ""),
		"blank":              ask("   \t ", ""),
		"oversize":           ask(strings.Repeat("a", 301), ""),
		"oversize multibyte": ask(strings.Repeat("é", 151), ""),
	} {
		if w := do(http.MethodGet, target, nil); w.Code != http.StatusBadRequest {
			t.Fatalf("%s query status: got %d body %s", name, w.Code, w.Body.String())
		}
	}
	if calls != before {
		t.Fatalf("refused asks reached corpusd %d times", calls-before)
	}
	// Exactly 300 bytes is the largest accepted ask.
	if w := do(http.MethodGet, ask(strings.Repeat("a", 300), ""), nil); w.Code != http.StatusOK {
		t.Fatalf("300 byte query status: got %d body %s", w.Code, w.Body.String())
	}

	// Only GET.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if w := do(method, ask("ai", ""), nil); w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status: got %d", method, w.Code)
		}
	}

	// A corpusd failure is a plain 502 that leaks nothing and is not cacheable.
	corpusdFails = true
	w = do(http.MethodGet, ask("ai", ""), nil)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("corpusd failure status: got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("corpusd's error leaked: %s", w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); strings.Contains(cc, "max-age") {
		t.Fatalf("a failed ask is cacheable: %q", cc)
	}
}
