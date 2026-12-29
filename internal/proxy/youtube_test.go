package proxy

// Failure list for the YouTube proxy routes (written before the code):
//  1. a read, connect or disconnect reaches corpusd without a cookie or unbound app
//     session, or with a client-supplied X-Authenticated-User;
//  2. a POST without application/json (a cross-site form) reaches corpusd;
//  3. a GET forwards a query parameter beyond page_token, playlist_id, ids;
//  4. the Google callback needs a session, forwards more than code, state and
//     error, or answers anything but a 302 to the https URL corpusd chose;
//  5. any answer is cacheable by a shared cache;
//  6. an unknown route or a wrong method reaches corpusd.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
)

type youtubeKeys struct {
	ownerActsAPIKeys
	key auth.APIKey
}

func (k youtubeKeys) GetAPIKeyByHash(context.Context, string) (*auth.APIKey, error) {
	return &k.key, nil
}

func TestYouTubeAppSessionBoundary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) }))
	defer srv.Close()
	h, _ := opinionTestHandler(t, srv.URL, srv.URL)
	for _, tc := range []struct {
		scopes   []string
		computer string
		want     int
	}{
		{[]string{auth.AppSessionScope}, "", 200},
		{[]string{auth.AppSessionScope}, "computer-1", 403},
		{[]string{"admin"}, "", 403}, {[]string{auth.OwnerActsScope}, "", 403}, {auth.AllScopes(), "", 403},
	} {
		h.SetAPIKeyValidator(youtubeKeys{key: auth.APIKey{ID: "key-1", UserID: "user-real", Scopes: tc.scopes, ComputerID: tc.computer}})
		r := httptest.NewRequest("GET", "https://choir.news/api/platform/youtube/status", nil)
		r.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		w := httptest.NewRecorder()
		h.HandleAPI(w, r)
		if w.Code != tc.want {
			t.Errorf("scopes %v bound %q: %d want %d", tc.scopes, tc.computer, w.Code, tc.want)
		}
	}
}

func TestYouTubeRoutesNeedASessionAndForwardOnlyWhatTheyShould(t *testing.T) {
	var mu sync.Mutex
	var seen, users []string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" body="+string(body))
		users = append(users, r.Header.Get("X-Authenticated-User"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/connect/callback") {
			_, _ = w.Write([]byte(`{"redirect_to":"https://choir.news/shows?youtube_connect=HANDLE"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer corpusd.Close()
	autoputer := httptest.NewServer(http.NewServeMux())
	defer autoputer.Close()
	h, priv := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	h.SetAPIKeyValidator(ownerActsAPIKeys{})
	calls := func() int { mu.Lock(); defer mu.Unlock(); return len(seen) }

	do := func(method, path, body, ctype string, cookie, key bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(body))
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		if cookie {
			req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(priv, "user-1")})
		}
		if key {
			req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		}
		req.Header.Set("X-Authenticated-User", "spoofed")
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		return w
	}

	// 1. no session, an API key, and a spoofed header all stop at the proxy.
	for _, p := range []string{"/api/platform/youtube/status", "/api/platform/youtube/subscriptions"} {
		if w := do(http.MethodGet, p, "", "", false, false); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s = %d", p, w.Code)
		}
		if w := do(http.MethodGet, p, "", "", false, true); w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
			t.Fatalf("api key %s = %d", p, w.Code)
		}
	}
	if w := do(http.MethodPost, "/api/platform/youtube/connect/start", `{}`, "application/json", false, true); w.Code == http.StatusOK {
		t.Fatalf("an API key started a connect")
	}
	if calls() != 0 {
		t.Fatalf("corpusd was called %d times without a cookie session", calls())
	}

	// 2. JSON only.
	if w := do(http.MethodPost, "/api/platform/youtube/connect/start", `return_target=web`, "application/x-www-form-urlencoded", true, false); w.Code != http.StatusUnsupportedMediaType || calls() != 0 {
		t.Fatalf("form post = %d with %d calls", w.Code, calls())
	}
	w := do(http.MethodPost, "/api/platform/youtube/connect/start", `{"return_target":"web"}`, "application/json", true, false)
	if w.Code != http.StatusOK || !strings.Contains(seen[0], "POST /internal/platform/youtube/connect/start? body={\"return_target\":\"web\"}") || users[0] != "user-1" {
		t.Fatalf("start = %d %s; corpusd saw %v as %v", w.Code, w.Body, seen, users)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") || !strings.Contains(cc, "private") {
		t.Fatalf("Cache-Control = %q", cc)
	}

	// 3. only allowlisted parameters are forwarded (including latest & search).
	if w := do(http.MethodGet, "/api/platform/youtube/playlist-items?playlist_id=PL1&page_token=ab&access_token=x&key=y", "", "", true, false); w.Code != http.StatusOK {
		t.Fatalf("playlist-items = %d", w.Code)
	}
	if got := seen[len(seen)-1]; got != "GET /internal/platform/youtube/playlist-items?page_token=ab&playlist_id=PL1 body=" {
		t.Fatalf("corpusd saw %q", got)
	}
	if w := do(http.MethodGet, "/api/platform/youtube/latest?refresh=1&evil=1", "", "", true, false); w.Code != http.StatusOK {
		t.Fatalf("latest = %d", w.Code)
	}
	if got := seen[len(seen)-1]; got != "GET /internal/platform/youtube/latest?refresh=1 body=" {
		t.Fatalf("latest forwarded %q", got)
	}
	if w := do(http.MethodGet, "/api/platform/youtube/search?q=rothko&page_token=S2&evil=1", "", "", true, false); w.Code != http.StatusOK {
		t.Fatalf("search = %d", w.Code)
	}
	if got := seen[len(seen)-1]; got != "GET /internal/platform/youtube/search?page_token=S2&q=rothko body=" {
		t.Fatalf("search forwarded %q", got)
	}

	// 4. the callback needs no session and redirects to what corpusd chose.
	n := calls()
	w = do(http.MethodGet, "/api/platform/youtube/connect/callback?code=C&state=S&scope=zzz&access_token=q", "", "", false, false)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://choir.news/shows?youtube_connect=HANDLE" {
		t.Fatalf("callback = %d Location %q", w.Code, w.Header().Get("Location"))
	}
	if got := seen[n]; got != "GET /internal/platform/youtube/connect/callback?code=C&state=S body=" || users[n] != "spoofed" && users[n] != "" {
		t.Fatalf("callback forwarded %q as user %q", got, users[n])
	}
	if users[n] != "" {
		t.Fatalf("the callback carried a user header %q to corpusd", users[n])
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("callback Cache-Control = %q", cc)
	}

	// 6. unknown routes and wrong methods stop here.
	n = calls()
	if w := do(http.MethodGet, "/api/platform/youtube/tokens", "", "", true, false); w.Code != http.StatusNotFound {
		t.Fatalf("unknown route = %d", w.Code)
	}
	if w := do(http.MethodGet, "/api/platform/youtube/disconnect", "", "", true, false); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET disconnect = %d", w.Code)
	}
	if w := do(http.MethodPost, "/api/platform/youtube/status", `{}`, "application/json", true, false); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", w.Code)
	}
	if calls() != n {
		t.Fatalf("a refused request reached corpusd")
	}
}

func TestYouTubeScopedWrites(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Authenticated-User") != "listener" || !strings.HasSuffix(r.URL.Path, "/youtube/disconnect") {
			t.Error("wrong upstream target")
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	h, priv := opinionTestHandler(t, server.URL, server.URL)
	for _, c := range []struct {
		op, owner string
		want      int
	}{
		{"disconnect", "other", 409}, {"connect/start", "", 409}, {"connect/redeem", "other", 409}, {"connect/inspect", "other", 409}, {"disconnect", "listener", 200}, {"status", "listener", 404}, {"connect/callback", "listener", 404},
	} {
		r := httptest.NewRequest("POST", "https://choir.news/api/platform/youtube/scoped/"+c.op, strings.NewReader("{}"))
		r.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(priv, "listener")})
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Choir-Expected-Owner", c.owner)
		w := httptest.NewRecorder()
		h.HandleAPI(w, r)
		if w.Code != c.want {
			t.Errorf("%s: got %d want %d", c.op, w.Code, c.want)
		}
	}
}

func TestYouTubeCookieDisconnectUsesDisplayedOwner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) }))
	defer srv.Close()
	h, priv := opinionTestHandler(t, srv.URL, srv.URL)
	call := func(method, path, user, expected string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://choir.news/api/platform/youtube/"+path, strings.NewReader("{}"))
		r.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(priv, user)})
		r.Header.Set("Content-Type", "application/json")
		if expected != "" {
			r.Header.Set("X-Choir-Expected-Owner", expected)
		}
		w := httptest.NewRecorder()
		h.HandleAPI(w, r)
		return w
	}
	owner := call("GET", "status", "first", "").Header().Get("X-Choir-YouTube-Owner")
	if owner != "first" || call("POST", "disconnect", "second", owner).Code != 409 || call("POST", "disconnect", "first", "").Code != 409 || call("POST", "disconnect", "first", owner).Code != 200 {
		t.Fatal("disconnect must match the owner of the displayed status")
	}
}
