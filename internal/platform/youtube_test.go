package platform

// Failure list for the Shows YouTube grant (red), written before the code.
// Each line is a way the boundary fails; each has a test below.
//   F1  the authorize URL lacks S256/offline/consent/include_granted_scopes=false,
//       asks another scope or host, or the exchange verifier does not match the
//       challenge (a wrong verifier must be refused by Google's mock);
//   F2  a state can be replayed, an expired state works, or access_denied leaves
//       a transaction behind;
//   F3  another owner, or the same owner with another session binding, redeems a
//       handle, or a refused attempt leaves the handle usable;
//   F4  the refresh token is stored in clear or with a repeated nonce, or any
//       access token, refresh token, code, verifier or client secret appears in a
//       response body or header, or a response is cacheable;
//   F5  subscriptions, playlists, playlist items and batched videos lose
//       pagination, duplicate entries (by playlistItem id), unavailable markers,
//       or invent missing statistics, or accept a malformed id / over 50 ids;
//   F6  an upstream invalid_grant (or a 401 after a fresh token) leaves the grant
//       or cached rows behind;
//   F7  a row at or past fetched_at + 30 days is served or survives the sweep,
//       or viewing / a failed refresh moves its expiry; a quota or transient
//       failure is reported as revoked;
//   F8  disconnect does not revoke upstream (best effort), keep the epoch
//       monotonic, delete the credential and purge every cached row at once, or
//       it touches another owner;
//   F9  a grant that carries a write (or any extra) scope is attached;
//   F10 an account purge leaves any youtube row; the routes answer when not
//       configured, or accept an untrusted caller, wrong method or missing user.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/youtubeoauth"
)

// --- mock Google ---

type mockGoogle struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	codes      map[string]mockCode // code -> authorization
	refreshes  map[string]string   // refresh token -> owner label
	accessLive map[string]bool
	revoked    []string
	issuedRT   []string // refresh tokens in the order issued
	requests   []string // method path?query of every call, secrets never present
	authHdrs   []string
	n          int

	grantScope     string
	apiStatus      int    // 0 = normal
	apiReason      string // error reason when apiStatus != 0
	invalidGrant   bool
	apiRejectAll   bool // the API answers 401 to every token, fresh or not
	revokeStatus   int
	subsPages      map[string]string // pageToken -> body
	channelTitle   string
	likesPlaylist  string
	searchCalls    int
	playlistCalls  int
	tokenFormsSeen []url.Values
}

type mockCode struct {
	challenge string
	redirect  string
	clientID  string
}

func newMockGoogle(t *testing.T) *mockGoogle {
	g := &mockGoogle{t: t, codes: map[string]mockCode{}, refreshes: map[string]string{}, accessLive: map[string]bool{}, grantScope: youtubeoauth.ScopeReadonly, channelTitle: "Ada's Channel"}
	g.srv = httptest.NewTLSServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *mockGoogle) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	g.authHdrs = append(g.authHdrs, r.Header.Get("Authorization"))
	jsonOut := func(status int, v string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(v))
	}
	switch r.URL.Path {
	case "/token":
		_ = r.ParseForm()
		g.tokenFormsSeen = append(g.tokenFormsSeen, r.PostForm)
		if r.PostForm.Get("client_id") != "client-1" || r.PostForm.Get("client_secret") != "client-secret-XYZ" {
			jsonOut(401, `{"error":"invalid_client"}`)
			return
		}
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			c, ok := g.codes[r.PostForm.Get("code")]
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge || r.PostForm.Get("redirect_uri") != c.redirect {
				jsonOut(400, `{"error":"invalid_grant"}`)
				return
			}
			delete(g.codes, r.PostForm.Get("code"))
			g.n++
			rt, at := fmt.Sprintf("RT-secret-%d", g.n), fmt.Sprintf("AT-secret-%d", g.n)
			g.refreshes[rt] = "x"
			g.issuedRT = append(g.issuedRT, rt)
			g.accessLive[at] = true
			jsonOut(200, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"expires_in":3600,"scope":%q,"token_type":"Bearer"}`, at, rt, g.grantScope))
		case "refresh_token":
			rt := r.PostForm.Get("refresh_token")
			if g.invalidGrant || g.refreshes[rt] == "" {
				jsonOut(400, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
				return
			}
			g.n++
			at := fmt.Sprintf("AT-secret-%d", g.n)
			g.accessLive[at] = true
			jsonOut(200, fmt.Sprintf(`{"access_token":%q,"expires_in":3600,"scope":%q,"token_type":"Bearer"}`, at, g.grantScope))
		default:
			jsonOut(400, `{"error":"unsupported_grant_type"}`)
		}
	case "/revoke":
		_ = r.ParseForm()
		g.revoked = append(g.revoked, r.PostForm.Get("token"))
		if g.revokeStatus != 0 {
			jsonOut(g.revokeStatus, `{"error":"server_error"}`)
			return
		}
		delete(g.refreshes, r.PostForm.Get("token"))
		jsonOut(200, `{}`)
	default:
		if !strings.HasPrefix(r.URL.Path, "/youtube/v3/") {
			jsonOut(404, `{}`)
			return
		}
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !g.accessLive[tok] || g.apiRejectAll {
			jsonOut(401, `{"error":{"code":401,"message":"Invalid Credentials","errors":[{"reason":"authError"}]}}`)
			return
		}
		if g.apiStatus != 0 {
			jsonOut(g.apiStatus, fmt.Sprintf(`{"error":{"code":%d,"message":"SECRET upstream detail","errors":[{"reason":%q}]}}`, g.apiStatus, g.apiReason))
			return
		}
		q := r.URL.Query()
		switch strings.TrimPrefix(r.URL.Path, "/youtube/v3/") {
		case "channels":
			if q.Get("mine") == "true" {
				if g.likesPlaylist != "" {
					jsonOut(200, fmt.Sprintf(`{"items":[{"id":"UCada0000000000000000000","snippet":{"title":%q},"contentDetails":{"relatedPlaylists":{"likes":%q}}}]}`, g.channelTitle, g.likesPlaylist))
					return
				}
				jsonOut(200, fmt.Sprintf(`{"items":[{"id":"UCada0000000000000000000","snippet":{"title":%q}}]}`, g.channelTitle))
				return
			}
			var items []string
			for _, id := range strings.Split(q.Get("id"), ",") {
				switch id {
				case "UCaaaaaaaaaaaaaaaaaaaaaa":
					items = append(items, `{"id":"UCaaaaaaaaaaaaaaaaaaaaaa","contentDetails":{"relatedPlaylists":{"uploads":"UUaaaaaaaaaaaaaaaaaaaaaa"}},"statistics":{"viewCount":"1000","subscriberCount":"250","videoCount":"12"}}`)
				case "UCbbbbbbbbbbbbbbbbbbbbbb": // hidden subscribers, no video count
					items = append(items, `{"id":"UCbbbbbbbbbbbbbbbbbbbbbb","contentDetails":{"relatedPlaylists":{"uploads":"UUbbbbbbbbbbbbbbbbbbbbbb"}},"statistics":{"viewCount":"5","hiddenSubscriberCount":true}}`)
				}
			}
			jsonOut(200, `{"items":[`+strings.Join(items, ",")+`]}`)
		case "subscriptions":
			body, ok := g.subsPages[q.Get("pageToken")]
			if !ok {
				jsonOut(200, `{"items":[]}`)
				return
			}
			jsonOut(200, body)
		case "playlists":
			jsonOut(200, `{"nextPageToken":"PLNEXT","items":[{"id":"PL111","snippet":{"title":"Watch later","thumbnails":{"medium":{"url":"https://i.ytimg.com/p.jpg"}}},"contentDetails":{"itemCount":3},"status":{"privacyStatus":"private"}}]}`)
		case "playlistItems":
			g.playlistCalls++
			jsonOut(200, `{"nextPageToken":"PINEXT","items":[
 {"id":"PI-a","snippet":{"title":"Same","videoOwnerChannelTitle":"Alpha","publishedAt":"2026-12-19T12:00:00Z","position":0,"resourceId":{"videoId":"aaaaaaaaaaa"}},"contentDetails":{"videoId":"aaaaaaaaaaa"},"status":{"privacyStatus":"public"}},
 {"id":"PI-b","snippet":{"title":"Same","videoOwnerChannelTitle":"Alpha","publishedAt":"2026-12-18T12:00:00Z","position":1,"resourceId":{"videoId":"aaaaaaaaaaa"}},"contentDetails":{"videoId":"aaaaaaaaaaa"},"status":{"privacyStatus":"public"}},
 {"id":"PI-c","snippet":{"title":"Private video","position":2,"resourceId":{"videoId":"bbbbbbbbbbb"}},"contentDetails":{"videoId":"bbbbbbbbbbb"},"status":{"privacyStatus":"private"}}]}`)
		case "search":
			g.searchCalls++
			jsonOut(200, `{"nextPageToken":"SNEXT","items":[{"id":{"kind":"youtube#video","videoId":"eeeeeeeeeee"},"snippet":{"title":"Found Video","channelId":"UCaaaaaaaaaaaaaaaaaaaaaa","channelTitle":"Alpha","publishedAt":"2026-12-19T08:00:00Z","thumbnails":{"medium":{"url":"https://i.ytimg.com/vi/e/mqdefault.jpg"}}}}]}`)
		case "videos":
			jsonOut(200, `{"items":[{"id":"aaaaaaaaaaa","snippet":{"title":"Same","channelId":"UCaaaaaaaaaaaaaaaaaaaaaa","channelTitle":"A"},"contentDetails":{"duration":"PT4M5S"},"statistics":{"viewCount":"77","likeCount":"3"},"status":{"embeddable":true,"privacyStatus":"public"}}]}`)
		default:
			jsonOut(404, `{}`)
		}
	}
}

// authorize plays the browser at Google: it checks the URL and issues a code
// for the challenge in it, returning the callback query.
func (g *mockGoogle) authorize(authorizeURL string) url.Values {
	g.t.Helper()
	u, err := url.Parse(authorizeURL)
	if err != nil {
		g.t.Fatal(err)
	}
	q := u.Query()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	code := fmt.Sprintf("code-secret-%d", g.n)
	g.codes[code] = mockCode{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), clientID: q.Get("client_id")}
	return url.Values{"code": {code}, "state": {q.Get("state")}}
}

func (g *mockGoogle) rt(i int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if i >= len(g.issuedRT) {
		g.t.Fatalf("only %d refresh tokens issued", len(g.issuedRT))
	}
	return g.issuedRT[i]
}

func (g *mockGoogle) sawRevoke(token string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range g.revoked {
		if r == token {
			return true
		}
	}
	return false
}

func (g *mockGoogle) apiCalls() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, r := range g.requests {
		if strings.Contains(r, "/youtube/v3/") {
			n++
		}
	}
	return n
}

// --- fixture ---

type ytFixture struct {
	t      *testing.T
	g      *mockGoogle
	store  *Store
	svc    *Service
	ys     *YouTubeService
	h      *Handler
	srv    *server.Server
	token  string
	clock  *time.Time
	secret []string // every credential-shaped string that must never leak
	seen   []string // every response (headers + body) recorded
}

func newYTFixture(t *testing.T) *ytFixture {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	g := newMockGoogle(t)
	cfg := &youtubeoauth.Config{ClientID: "client-1", ClientSecret: "client-secret-XYZ", RedirectURI: "https://choir.test/api/platform/youtube/connect/callback",
		TokenKey: bytes.Repeat([]byte{9}, 32), TokenURL: g.srv.URL + "/token", RevokeURL: g.srv.URL + "/revoke", APIBase: g.srv.URL + "/youtube/v3", HTTPClient: g.srv.Client()}
	h := NewHandler(svc)
	if err := h.ConfigureYouTube(cfg); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("y", 32)
	t.Cleanup(hostauth.SetForTesting(hostauth.ModeEnforce, token))
	now := time.Now().UTC().Truncate(time.Second)
	srv := server.NewServer("platform-test", "0")
	RegisterYouTubeRoutes(srv, h)
	f := &ytFixture{t: t, g: g, store: store, svc: svc, ys: h.youtube, h: h, srv: srv, token: token, clock: &now,
		secret: []string{"client-secret-XYZ", "RT-secret", "AT-secret", "code-secret"}}
	h.youtube.now = func() time.Time { return *f.clock }
	return f
}

func (f *ytFixture) advance(d time.Duration) { *f.clock = f.clock.Add(d) }

// call sends one request to the handler as the trusted proxy would.
func (f *ytFixture) call(method, route, owner string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, YouTubePathPrefix+route, bytes.NewReader(raw))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Internal-Caller", "true")
	req.Header.Set(hostauth.Header, f.token)
	if owner != "" {
		req.Header.Set("X-Authenticated-User", owner)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	f.seen = append(f.seen, fmt.Sprint(rec.Header())+rec.Body.String())
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") || !strings.Contains(cc, "private") {
		f.t.Fatalf("%s %s: Cache-Control = %q", method, route, cc)
	}
	return rec
}

func (f *ytFixture) decode(rec *httptest.ResponseRecorder, v any) {
	f.t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		f.t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
}

type ytStartOut struct {
	AuthorizeURL   string `json:"authorize_url"`
	ExpiresAt      string `json:"expires_at"`
	SessionBinding string `json:"session_binding"`
}

func (f *ytFixture) start(owner string) ytStartOut {
	f.t.Helper()
	rec := f.call(http.MethodPost, "connect/start", owner, map[string]string{"return_target": "web"})
	if rec.Code != http.StatusOK {
		f.t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	var out ytStartOut
	f.decode(rec, &out)
	return out
}

// callback runs Google's redirect and returns the redirect target.
func (f *ytFixture) callback(q url.Values) (int, string) {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, YouTubePathPrefix+"connect/callback?"+q.Encode(), nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Internal-Caller", "true")
	req.Header.Set(hostauth.Header, f.token)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	f.seen = append(f.seen, fmt.Sprint(rec.Header()))
	var out YouTubeCallbackResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.RedirectTo
}

func handleOf(t *testing.T, redirect string) string {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil || u.Query().Get("youtube_connect") == "" {
		t.Fatalf("redirect %q carries no handle", redirect)
	}
	return u.Query().Get("youtube_connect")
}

// connect runs the whole flow for an owner and returns the binding.
func (f *ytFixture) connect(owner string) (binding string) {
	f.t.Helper()
	s := f.start(owner)
	code, redirect := f.callback(f.g.authorize(s.AuthorizeURL))
	if code != http.StatusOK {
		f.t.Fatalf("callback = %d", code)
	}
	handle := handleOf(f.t, redirect)
	rec := f.call(http.MethodPost, "connect/redeem", owner, map[string]string{"handle": handle, "session_binding": s.SessionBinding})
	if rec.Code != http.StatusOK {
		f.t.Fatalf("redeem = %d %s", rec.Code, rec.Body)
	}
	return s.SessionBinding
}

func (f *ytFixture) count(table, owner string) int64 {
	f.t.Helper()
	var n int64
	if err := f.store.corpus().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM `+table+` WHERE owner_id = ?`, owner).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *ytFixture) status(owner string) YouTubeStatus {
	f.t.Helper()
	rec := f.call(http.MethodGet, "status", owner, nil)
	var st YouTubeStatus
	f.decode(rec, &st)
	return st
}

// noLeaks fails if any credential-shaped string reached a response.
func (f *ytFixture) noLeaks() {
	f.t.Helper()
	for _, s := range f.seen {
		for _, secret := range f.secret {
			if strings.Contains(s, secret) {
				f.t.Fatalf("a response leaked %q: %s", secret, s)
			}
		}
	}
}

// --- tests ---

// F10: nothing answers when not configured, and the gates hold.
func TestYouTubeNotConfiguredAnswersStructuredRefusal(t *testing.T) {
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	h := NewHandler(svc)
	if err := h.ConfigureYouTube(nil); err != nil {
		t.Fatal(err)
	}
	srv := server.NewServer("platform-test", "0")
	RegisterYouTubeRoutes(srv, h)
	f := &ytFixture{t: t, h: h, srv: srv, ys: h.youtube, token: strings.Repeat("y", 32), store: store}
	t.Cleanup(hostauth.SetForTesting(hostauth.ModeEnforce, f.token))
	rec := f.call(http.MethodGet, "status", "owner-a", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ method, route string }{{http.MethodPost, "connect/start"}, {http.MethodGet, "subscriptions"}, {http.MethodPost, "disconnect"}, {http.MethodGet, "connect/callback"}} {
		rec := f.call(c.method, c.route, "owner-a", map[string]string{})
		var out map[string]any
		f.decode(rec, &out)
		if rec.Code != http.StatusServiceUnavailable || out["error"] != "not_configured" {
			t.Fatalf("%s %s = %d %s", c.method, c.route, rec.Code, rec.Body)
		}
	}
	// A handler that was never configured at all behaves the same.
	bare := NewHandler(svc)
	bareSrv := server.NewServer("platform-test", "0")
	RegisterYouTubeRoutes(bareSrv, bare)
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, YouTubePathPrefix+"connect/start", strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set("X-Internal-Caller", "true")
	req.Header.Set(hostauth.Header, f.token)
	req.Header.Set("X-Authenticated-User", "owner-a")
	bareSrv.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured handler = %d", rec.Code)
	}
}

func TestYouTubeRoutesRefuseUntrustedCallersWrongMethodsAndNoUser(t *testing.T) {
	f := newYTFixture(t)
	req := httptest.NewRequest(http.MethodGet, YouTubePathPrefix+"status", nil)
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set("X-Authenticated-User", "owner-a") // no internal credential
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("untrusted caller = %d", rec.Code)
	}
	if rec := f.call(http.MethodGet, "status", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no user = %d", rec.Code)
	}
	if rec := f.call(http.MethodGet, "connect/start", "owner-a", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET start = %d", rec.Code)
	}
	if rec := f.call(http.MethodPost, "status", "owner-a", map[string]string{}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", rec.Code)
	}
	if rec := f.call(http.MethodGet, "tokens", "owner-a", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown = %d", rec.Code)
	}
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("read while not connected = %d", rec.Code)
	}
	rec = f.call(http.MethodPost, "connect/start", "owner-a", map[string]string{"return_target": "https://evil.example/"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("open redirect target = %d", rec.Code)
	}
	if rec = f.call(http.MethodPost, "connect/start", "owner-a", map[string]string{"return_target": "app"}); rec.Code != http.StatusOK {
		t.Fatalf("app target without a configured link = %d", rec.Code)
	}
	rec = f.call(http.MethodPost, "connect/start", "owner-a", map[string]any{"return_target": "web", "scope": "x"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d", rec.Code)
	}
}

// Never mix the Google state and the app state, lose it on denial, or echo arbitrary input.
func TestYouTubeClientState(t *testing.T) {
	f := newYTFixture(t)
	start := func(state string) *httptest.ResponseRecorder {
		return f.call(http.MethodPost, "connect/start", "owner-a", map[string]string{"return_target": "app", "client_state": state})
	}
	for _, bad := range []string{"a&b", "a/b", " x", "x\n", "~", "é", strings.Repeat("a", 129)} {
		if r := start(bad); r.Code != 400 || !strings.Contains(r.Body.String(), "youtube_bad_request") {
			t.Fatalf("bad state %q = %d", bad, r.Code)
		}
	}
	for _, state := range []string{"", "a.B_-99", strings.Repeat("x", 128)} {
		for _, deny := range []bool{false, true} {
			var out ytStartOut
			r := start(state)
			if r.Code != 200 {
				t.Fatal(r.Code)
			}
			f.decode(r, &out)
			q := f.g.authorize(out.AuthorizeURL)
			if q.Get("state") == state {
				t.Fatal("client state used as Google state")
			}
			if deny {
				q.Del("code")
				q.Set("error", "access_denied")
			}
			code, back := f.callback(q)
			u, err := url.Parse(back)
			if err != nil || code != 200 || u.Path != "/app/shows" || u.Query().Get("state") != state || u.Query().Has("state") != (state != "") || (deny && u.Query().Get("youtube_connect_error") != "access_denied") || (!deny && u.Query().Get("youtube_connect") == "") {
				t.Fatalf("callback %d %q", code, back)
			}
		}
	}
}

// F1, F4: the full flow, the URL, the verifier, encryption at rest.
func TestYouTubeConnectFlowPKCEAndEncryptionAtRest(t *testing.T) {
	f := newYTFixture(t)
	s := f.start("owner-a")
	u, _ := url.Parse(s.AuthorizeURL)
	q := u.Query()
	if u.Host != "accounts.google.com" || u.Path != "/o/oauth2/v2/auth" || q.Get("scope") != youtubeoauth.ScopeReadonly || q.Get("response_type") != "code" ||
		q.Get("code_challenge_method") != "S256" || q.Get("access_type") != "offline" || q.Get("prompt") != "consent" || q.Get("include_granted_scopes") != "false" ||
		q.Get("redirect_uri") != "https://choir.test/api/platform/youtube/connect/callback" || q.Get("client_id") != "client-1" || q.Get("code_challenge") == "" {
		t.Fatalf("authorize url = %s", s.AuthorizeURL)
	}
	if strings.Contains(s.AuthorizeURL, "client-secret") {
		t.Fatal("client secret in authorize url")
	}
	exp, err := time.Parse(time.RFC3339, s.ExpiresAt)
	if err != nil || exp.After(f.clock.Add(10*time.Minute)) || !exp.After(*f.clock) {
		t.Fatalf("expires_at = %q", s.ExpiresAt)
	}
	// What is stored for the transaction names no verifier or state in clear.
	var verCt []byte
	if err := f.store.corpus().QueryRow(`SELECT verifier_ciphertext FROM youtube_oauth_states WHERE owner_id = 'owner-a'`).Scan(&verCt); err != nil {
		t.Fatal(err)
	}
	var stateHash string
	_ = f.store.corpus().QueryRow(`SELECT state_hash FROM youtube_oauth_states WHERE owner_id = 'owner-a'`).Scan(&stateHash)
	if stateHash == q.Get("state") || strings.Contains(string(verCt), "-") && len(verCt) < 43 {
		t.Fatal("state or verifier stored in clear")
	}

	code, redirect := f.callback(f.g.authorize(s.AuthorizeURL))
	if code != http.StatusOK {
		t.Fatalf("callback = %d", code)
	}
	ru, _ := url.Parse(redirect)
	if ru.Scheme != "https" || ru.Host != "choir.test" || ru.Path != "/shows" || ru.Fragment != "" || ru.Query().Get("youtube_connect") == "" {
		t.Fatalf("redirect = %s", redirect)
	}
	for _, bad := range []string{"AT-secret", "RT-secret", "access_token", "refresh_token", "code-secret", "token"} {
		if strings.Contains(redirect, bad) {
			t.Fatalf("redirect carries %q: %s", bad, redirect)
		}
	}
	// The token endpoint saw the real verifier, the exact redirect and the server credential.
	form := f.g.tokenFormsSeen[0]
	if form.Get("redirect_uri") != "https://choir.test/api/platform/youtube/connect/callback" || len(form.Get("code_verifier")) != 43 || form.Get("grant_type") != "authorization_code" {
		t.Fatalf("exchange form = %v", form)
	}
	handle := handleOf(t, redirect)
	// Inspect names the channel and attaches nothing.
	rec := f.call(http.MethodPost, "connect/inspect", "owner-a", map[string]string{"handle": handle, "session_binding": s.SessionBinding})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Ada's Channel") || !strings.Contains(rec.Body.String(), "UCada0000000000000000000") {
		t.Fatalf("inspect = %d %s", rec.Code, rec.Body)
	}
	if st := f.status("owner-a"); st.Connected {
		t.Fatal("inspect attached the grant")
	}
	// A wrong channel confirmation refuses and burns.
	rec = f.call(http.MethodPost, "connect/redeem", "owner-a", map[string]string{"handle": handle, "session_binding": s.SessionBinding, "confirm_channel_id": "UCother"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("mismatched confirmation = %d", rec.Code)
	}
	if rec = f.call(http.MethodPost, "connect/redeem", "owner-a", map[string]string{"handle": handle, "session_binding": s.SessionBinding}); rec.Code != http.StatusNotFound {
		t.Fatalf("a refused handle was usable again: %d", rec.Code)
	}
	// Do it properly.
	s = f.start("owner-a")
	_, redirect = f.callback(f.g.authorize(s.AuthorizeURL))
	rec = f.call(http.MethodPost, "connect/redeem", "owner-a", map[string]string{"handle": handleOf(t, redirect), "session_binding": s.SessionBinding, "confirm_channel_id": "UCada0000000000000000000"})
	if rec.Code != http.StatusOK {
		t.Fatalf("redeem = %d %s", rec.Code, rec.Body)
	}
	st := f.status("owner-a")
	if !st.Configured || !st.Connected || st.GrantEpoch != 1 || st.ChannelTitle != "Ada's Channel" || st.ChannelID == "" || st.ConnectedAt == "" || st.ExpiresAt == "" || st.LastRefreshedAt == "" {
		t.Fatalf("status = %+v", st)
	}
	wantExp := f.clock.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	if st.ExpiresAt != wantExp {
		t.Fatalf("expires_at = %s, want %s", st.ExpiresAt, wantExp)
	}
	// F4: the credential at rest is ciphertext with a random nonce, per owner.
	var nonce, ct []byte
	if err := f.store.corpus().QueryRow(`SELECT refresh_nonce, refresh_ciphertext FROM youtube_grants WHERE owner_id = 'owner-a'`).Scan(&nonce, &ct); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("RT-secret")) || len(nonce) != 24 || len(ct) <= 16 {
		t.Fatalf("credential not sealed: nonce %d ct %d", len(nonce), len(ct))
	}
	f.connect("owner-b")
	var nonceB, ctB []byte
	_ = f.store.corpus().QueryRow(`SELECT refresh_nonce, refresh_ciphertext FROM youtube_grants WHERE owner_id = 'owner-b'`).Scan(&nonceB, &ctB)
	if bytes.Equal(nonce, nonceB) || bytes.Equal(ct, ctB) {
		t.Fatal("two owners share a nonce or ciphertext")
	}
	// Nothing in any table holds a credential in clear.
	for _, table := range []string{"youtube_grants", "youtube_completions", "youtube_oauth_states", "youtube_cache", "youtube_cleanup_receipts"} {
		var dump string
		if err := f.store.corpus().QueryRow(`SELECT COALESCE(string_agg(t::text, ' '), '') FROM ` + table + ` t`).Scan(&dump); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"RT-secret", "AT-secret", "code-secret", "client-secret-XYZ"} {
			if strings.Contains(dump, secret) {
				t.Fatalf("%s holds %q in clear", table, secret)
			}
		}
	}
	f.noLeaks()
}

// F1: Google's mock enforces S256; a wrong verifier is refused, and the
// server's own exchange passes only with the right one.
func TestYouTubeWrongVerifierIsRefusedByTheClientRegistration(t *testing.T) {
	f := newYTFixture(t)
	s := f.start("owner-a")
	cbq := f.g.authorize(s.AuthorizeURL)
	if _, err := f.ys.cfg.Exchange(context.Background(), cbq.Get("code"), "a-verifier-that-does-not-match-the-challenge-000"); err == nil {
		t.Fatal("a wrong verifier was exchanged")
	}
	// The code survives a refused attempt in the mock only if untouched; issue
	// a fresh one and let the server do it with its own verifier.
	cbq = f.g.authorize(s.AuthorizeURL)
	code, redirect := f.callback(cbq)
	if code != http.StatusOK || handleOf(t, redirect) == "" {
		t.Fatalf("server exchange with its verifier failed: %d %s", code, redirect)
	}
}

// F2: replay, expiry, denial.
func TestYouTubeStateReplayExpiryAndDenial(t *testing.T) {
	f := newYTFixture(t)
	s := f.start("owner-a")
	cbq := f.g.authorize(s.AuthorizeURL)
	if code, _ := f.callback(cbq); code != http.StatusOK {
		t.Fatalf("first callback = %d", code)
	}
	cbq2 := f.g.authorize(s.AuthorizeURL) // same state, fresh code
	if code, _ := f.callback(cbq2); code != http.StatusBadRequest {
		t.Fatalf("replayed state = %d, want 400", code)
	}
	if code, _ := f.callback(url.Values{"code": {"x"}, "state": {"never-issued"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown state = %d", code)
	}
	if code, _ := f.callback(url.Values{"code": {"x"}}); code != http.StatusBadRequest {
		t.Fatalf("no state = %d", code)
	}

	// Expiry: the state dies at 10 minutes.
	s = f.start("owner-b")
	cbq = f.g.authorize(s.AuthorizeURL)
	f.advance(10*time.Minute + time.Second)
	if code, _ := f.callback(cbq); code != http.StatusBadRequest {
		t.Fatalf("expired state = %d", code)
	}
	if f.count("youtube_completions", "owner-b") != 0 {
		t.Fatal("an expired state staged a completion")
	}

	// Denial discards the transaction and returns the safe target with a code only.
	s = f.start("owner-c")
	u, _ := url.Parse(s.AuthorizeURL)
	code, redirect := f.callback(url.Values{"error": {"access_denied"}, "state": {u.Query().Get("state")}})
	if code != http.StatusOK || redirect != "https://choir.test/shows?youtube_connect_error=access_denied" {
		t.Fatalf("denial = %d %q", code, redirect)
	}
	if f.count("youtube_oauth_states", "owner-c") != 0 || f.count("youtube_completions", "owner-c") != 0 {
		t.Fatal("a denied transaction left rows")
	}
	if code, _ := f.callback(f.g.authorize(s.AuthorizeURL)); code != http.StatusBadRequest {
		t.Fatalf("the denied state was usable = %d", code)
	}
	// A state that is marked consumed (a concurrent callback won the atomic
	// consume and has not finished) is refused, not served a second time.
	s = f.start("owner-g")
	if _, err := f.store.corpus().Exec(`UPDATE youtube_oauth_states SET consumed_at = ? WHERE owner_id = 'owner-g'`, *f.clock); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.callback(f.g.authorize(s.AuthorizeURL)); code != http.StatusBadRequest {
		t.Fatalf("a consumed state = %d", code)
	}
	// Eight simultaneous callbacks on one state: exactly one stages a handle.
	s = f.start("owner-h")
	var wg sync.WaitGroup
	results := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		cbq := f.g.authorize(s.AuthorizeURL)
		go func() {
			defer wg.Done()
			resp, err := f.ys.Callback(context.Background(), cbq)
			if err == nil && strings.Contains(resp.RedirectTo, "youtube_connect=") {
				results <- "ok"
			}
		}()
	}
	wg.Wait()
	close(results)
	if n := len(results); n != 1 {
		t.Fatalf("%d concurrent callbacks succeeded, want exactly 1", n)
	}
	// A bound on what one account leaves open.
	for i := 0; i < 9; i++ {
		f.start("owner-d")
	}
	if n := f.count("youtube_oauth_states", "owner-d"); n != youtubeMaxOpenStates {
		t.Fatalf("open states = %d, want %d", n, youtubeMaxOpenStates)
	}
	f.noLeaks()
}

// F3: other owner, other session, expiry; every refusal burns.
func TestYouTubeCrossUserAndCrossSessionRedemptionIsRefusedAndBurns(t *testing.T) {
	f := newYTFixture(t)
	stage := func(owner string) (handle, binding string) {
		s := f.start(owner)
		_, redirect := f.callback(f.g.authorize(s.AuthorizeURL))
		return handleOf(t, redirect), s.SessionBinding
	}
	redeem := func(owner, handle, binding string) int {
		return f.call(http.MethodPost, "connect/redeem", owner, map[string]string{"handle": handle, "session_binding": binding}).Code
	}

	// Another account, with the right binding.
	h, b := stage("owner-a")
	if c := redeem("owner-b", h, b); c != http.StatusForbidden {
		t.Fatalf("cross-user = %d", c)
	}
	if c := redeem("owner-a", h, b); c != http.StatusNotFound {
		t.Fatalf("handle usable after a cross-user attempt = %d", c)
	}
	if st := f.status("owner-a"); st.Connected {
		t.Fatal("connected through a burned handle")
	}

	// The same account, another session (the wrong binding).
	h, b = stage("owner-a")
	if c := redeem("owner-a", h, "another-sessions-binding-secret-value-0123456789"); c != http.StatusForbidden {
		t.Fatalf("cross-session = %d", c)
	}
	if c := redeem("owner-a", h, b); c != http.StatusNotFound {
		t.Fatalf("handle usable after a cross-session attempt = %d", c)
	}
	// A stolen handle with no binding at all.
	h, _ = stage("owner-a")
	if c := redeem("owner-a", h, ""); c != http.StatusBadRequest {
		t.Fatalf("no binding = %d", c)
	}

	// An unknown handle and an expired one.
	if c := redeem("owner-a", "no-such-handle", "b"); c != http.StatusNotFound {
		t.Fatalf("unknown handle = %d", c)
	}
	h, b = stage("owner-a")
	f.advance(5*time.Minute + time.Second)
	if c := redeem("owner-a", h, b); c != http.StatusGone {
		t.Fatalf("expired handle = %d", c)
	}
	if f.count("youtube_completions", "owner-a") != 0 {
		t.Fatal("an expired handle left a row")
	}
	// Inspect enforces the same boundary.
	h, b = stage("owner-a")
	if c := f.call(http.MethodPost, "connect/inspect", "owner-b", map[string]string{"handle": h, "session_binding": b}).Code; c != http.StatusForbidden {
		t.Fatalf("cross-user inspect = %d", c)
	}
	if c := redeem("owner-a", h, b); c != http.StatusNotFound {
		t.Fatalf("handle survived a refused inspect = %d", c)
	}
	// The legitimate pair still works end to end.
	f.connect("owner-a")
	if !f.status("owner-a").Connected {
		t.Fatal("the legitimate redemption failed")
	}
	f.noLeaks()
}

// F9: a write scope is refused and revoked upstream.
func TestYouTubeGrantWithAnExtraScopeIsRefusedAndRevoked(t *testing.T) {
	f := newYTFixture(t)
	f.g.grantScope = youtubeoauth.ScopeReadonly + " https://www.googleapis.com/auth/youtube"
	s := f.start("owner-a")
	code, redirect := f.callback(f.g.authorize(s.AuthorizeURL))
	if code != http.StatusOK || redirect != "https://choir.test/shows?youtube_connect_error=scope" {
		t.Fatalf("callback = %d %q", code, redirect)
	}
	if f.count("youtube_completions", "owner-a") != 0 || f.count("youtube_grants", "owner-a") != 0 {
		t.Fatal("an over-scoped grant was staged")
	}
	if len(f.g.revoked) == 0 {
		t.Fatal("the over-scoped grant was not revoked upstream")
	}
	f.g.grantScope = ""
	s = f.start("owner-a")
	if _, redirect = f.callback(f.g.authorize(s.AuthorizeURL)); !strings.Contains(redirect, "youtube_connect_error=scope") {
		t.Fatalf("empty scope accepted: %s", redirect)
	}
	f.noLeaks()
}

// F5: typed reads, pagination, duplicates, unavailable, strict ids.
func TestYouTubeReadsArePagedTypedAndStrict(t *testing.T) {
	f := newYTFixture(t)
	f.connect("owner-a")
	f.g.subsPages = map[string]string{
		"": `{"nextPageToken":"PAGE2","pageInfo":{"totalResults":3},"items":[
 {"id":"S1","snippet":{"title":"Alpha","description":"d","resourceId":{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa"},"thumbnails":{"default":{"url":"https://yt3.ggpht.com/a"}}}},
 {"id":"S2","snippet":{"title":"Beta","resourceId":{"channelId":"UCbbbbbbbbbbbbbbbbbbbbbb"}}}]}`,
		"PAGE2": `{"pageInfo":{"totalResults":3},"items":[{"id":"S3","snippet":{"title":"Gamma","resourceId":{"channelId":"UCcccccccccccccccccccccc"}}}]}`,
	}
	rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("subscriptions = %d %s", rec.Code, rec.Body)
	}
	var subs struct {
		Items []struct {
			ChannelID string `json:"channel_id"`
			Title     string `json:"title"`
			Uploads   string `json:"uploads_playlist_id"`
			Subs      *int64 `json:"subscriber_count"`
			Views     *int64 `json:"view_count"`
			Videos    *int64 `json:"video_count"`
		} `json:"items"`
		Next  string `json:"next_page_token"`
		Stale bool   `json:"stale"`
		At    string `json:"fetched_at"`
	}
	f.decode(rec, &subs)
	if len(subs.Items) != 2 || subs.Next != "PAGE2" || subs.Stale || subs.At == "" {
		t.Fatalf("subs = %+v", subs)
	}
	a, b := subs.Items[0], subs.Items[1]
	if a.Uploads != "UUaaaaaaaaaaaaaaaaaaaaaa" || a.Subs == nil || *a.Subs != 250 || a.Views == nil || *a.Views != 1000 || a.Videos == nil || *a.Videos != 12 {
		t.Fatalf("alpha = %+v", a)
	}
	if b.Subs != nil || b.Videos != nil || b.Views == nil || *b.Views != 5 || b.Uploads == "" {
		t.Fatalf("beta must omit hidden/missing counts, got %+v", b)
	}
	if strings.Contains(rec.Body.String(), `"subscriber_count":0`) {
		t.Fatal("a missing count was fabricated as zero")
	}
	get := func(path string) *httptest.ResponseRecorder {
		rec := f.call(http.MethodGet, path, "owner-a", nil)
		return rec
	}
	if rr := get("subscriptions?page_token=PAGE2"); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Gamma") || strings.Contains(rr.Body.String(), "next_page_token") {
		t.Fatalf("page 2 = %d %s", rr.Code, rr.Body)
	}
	if rec := get("playlists"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"playlist_id":"PL111"`) || !strings.Contains(rec.Body.String(), `"next_page_token":"PLNEXT"`) || !strings.Contains(rec.Body.String(), `"item_count":3`) {
		t.Fatalf("playlists = %d %s", rec.Code, rec.Body)
	}
	rec = get("playlist-items?playlist_id=PL111")
	var items struct {
		Items []struct {
			ID        string `json:"playlist_item_id"`
			VideoID   string `json:"video_id"`
			Available bool   `json:"available"`
		} `json:"items"`
		Next string `json:"next_page_token"`
	}
	f.decode(rec, &items)
	if len(items.Items) != 3 || items.Items[0].ID != "PI-a" || items.Items[1].ID != "PI-b" || items.Items[0].VideoID != items.Items[1].VideoID ||
		!items.Items[0].Available || items.Items[2].Available || items.Next != "PINEXT" {
		t.Fatalf("playlist items = %+v", items)
	}
	for _, bad := range []string{"playlist-items", "playlist-items?playlist_id=a/b", "playlist-items?playlist_id=PL1&page_token=a%20b", "playlist-items?playlist_id=" + strings.Repeat("a", 65)} {
		if rec := get(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d", bad, rec.Code)
		}
	}
	before := f.g.apiCalls()
	for _, bad := range []string{"videos", "videos?ids=", "videos?ids=short", "videos?ids=aaaaaaaaaaa,bad", "videos?ids=aaaaaaaaaaa,bbbbbbbbbb!", "videos?ids=aaaaaaaaaaa;bbbbbbbbbbb"} {
		if rec := get(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d", bad, rec.Code)
		}
	}
	var many []string
	for i := 0; i < 51; i++ {
		many = append(many, fmt.Sprintf("v%010d", i))
	}
	if rec := get("videos?ids=" + strings.Join(many, ",")); rec.Code != http.StatusBadRequest {
		t.Fatalf("51 ids = %d", rec.Code)
	}
	if f.g.apiCalls() != before {
		t.Fatal("an invalid id reached Google")
	}
	var fifty []string
	for i := 0; i < 50; i++ {
		fifty = append(fifty, fmt.Sprintf("v%010d", i))
	}
	if rec := get("videos?ids=" + strings.Join(fifty, ",")); rec.Code != http.StatusOK {
		t.Fatalf("50 ids = %d", rec.Code)
	}
	rec = get("videos?ids=aaaaaaaaaaa,aaaaaaaaaaa,ccccccccccc")
	var vids struct {
		Items []struct {
			ID         string `json:"video_id"`
			Duration   string `json:"duration"`
			Views      *int64 `json:"view_count"`
			Likes      *int64 `json:"like_count"`
			Comments   *int64 `json:"comment_count"`
			Embeddable *bool  `json:"embeddable"`
		} `json:"items"`
		Missing []string `json:"missing_ids"`
	}
	f.decode(rec, &vids)
	if len(vids.Items) != 1 || vids.Items[0].Duration != "PT4M5S" || vids.Items[0].Views == nil || *vids.Items[0].Views != 77 || vids.Items[0].Likes == nil || vids.Items[0].Comments != nil ||
		vids.Items[0].Embeddable == nil || !*vids.Items[0].Embeddable || len(vids.Missing) != 1 || vids.Missing[0] != "ccccccccccc" {
		t.Fatalf("videos = %s", rec.Body)
	}
	// Google only ever saw bearer credentials, never a key or token in a URL.
	f.g.mu.Lock()
	for i, r := range f.g.requests {
		if strings.Contains(r, "/youtube/v3/") {
			if strings.Contains(r, "key=") || strings.Contains(r, "access_token") || !strings.HasPrefix(f.g.authHdrs[i], "Bearer AT-secret-") {
				t.Errorf("credential misplaced: %s (%q)", r, f.g.authHdrs[i])
			}
		}
	}
	f.g.mu.Unlock()
	f.noLeaks()
}

// F6: invalid_grant at refresh and a 401 after a fresh token revoke locally.
func TestYouTubeInvalidGrantRevokesTheGrantAndPurgesTheCache(t *testing.T) {
	f := newYTFixture(t)
	f.connect("owner-a")
	f.connect("owner-b")
	f.g.subsPages = map[string]string{"": `{"items":[]}`}
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusOK {
		t.Fatalf("read = %d", rec.Code)
	}
	if f.count("youtube_cache", "owner-a") != 1 {
		t.Fatal("no cache row to purge")
	}
	// Force a refresh by ageing the access token out of memory, then fail it.
	f.ys.dropToken("owner-a")
	f.g.mu.Lock()
	f.g.invalidGrant = true
	f.g.mu.Unlock()
	rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "youtube_revoked") {
		t.Fatalf("invalid_grant = %d %s", rec.Code, rec.Body)
	}
	if n := f.count("youtube_cache", "owner-a"); n != 0 {
		t.Fatalf("cache rows after revocation = %d", n)
	}
	var state string
	var cipher []byte
	var epoch int64
	_ = f.store.corpus().QueryRow(`SELECT state, refresh_ciphertext, grant_epoch FROM youtube_grants WHERE owner_id = 'owner-a'`).Scan(&state, &cipher, &epoch)
	if state != "revoked" || cipher != nil || epoch != 2 {
		t.Fatalf("grant after invalid_grant: %s %v epoch %d", state, cipher != nil, epoch)
	}
	if st := f.status("owner-a"); st.Connected {
		t.Fatal("still connected")
	}
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "youtube_not_connected") {
		t.Fatalf("read after revocation = %d %s", rec.Code, rec.Body)
	}
	// Owner B is untouched by owner A's failure (the mock fails all refreshes,
	// but B's access token is still cached in memory).
	if st := f.status("owner-b"); !st.Connected {
		t.Fatal("another owner was disconnected")
	}

	// A 401 from the API even with a fresh token is a revocation too.
	f2 := newYTFixture(t)
	f2.connect("owner-a")
	f2.g.subsPages = map[string]string{"": `{"items":[]}`}
	f2.call(http.MethodGet, "subscriptions", "owner-a", nil)
	f2.g.mu.Lock()
	f2.g.apiRejectAll = true
	f2.g.mu.Unlock()
	f2.ys.dropToken("owner-a")
	rec = f2.call(http.MethodGet, "playlists", "owner-a", nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "youtube_revoked") || f2.count("youtube_cache", "owner-a") != 0 || f2.status("owner-a").Connected {
		t.Fatalf("401 with a fresh token = %d %s", rec.Code, rec.Body)
	}
	f2.noLeaks()
	f.noLeaks()
}

// F7: quota and transient failures are not revocations; stale rows serve only
// until day 30, and viewing never moves the expiry.
func TestYouTubeQuotaTransientAndTheHardDay30Expiry(t *testing.T) {
	f := newYTFixture(t)
	f.connect("owner-a")
	f.g.subsPages = map[string]string{"": `{"items":[{"id":"S1","snippet":{"title":"Alpha","resourceId":{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa"}}}]}`}
	fetchedAt := *f.clock
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusOK {
		t.Fatalf("read = %d", rec.Code)
	}
	readExpiry := func() (cache, grant time.Time) {
		if err := f.store.corpus().QueryRow(`SELECT expires_at FROM youtube_cache WHERE owner_id = 'owner-a'`).Scan(&cache); err != nil {
			t.Fatal(err)
		}
		if err := f.store.corpus().QueryRow(`SELECT expires_at FROM youtube_grants WHERE owner_id = 'owner-a'`).Scan(&grant); err != nil {
			t.Fatal(err)
		}
		return cache.UTC(), grant.UTC()
	}
	cacheExp, grantExp := readExpiry()
	if !cacheExp.Equal(fetchedAt.Add(30*24*time.Hour)) || !grantExp.Equal(fetchedAt.Add(30*24*time.Hour)) {
		t.Fatalf("expiry = %v / %v, want fetched_at + 30d", cacheExp, grantExp)
	}

	// Quota with a cached row: served stale, 200, marked stale; the expiry does not move.
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 403, "quotaExceeded"
	f.g.mu.Unlock()
	f.advance(24 * time.Hour)
	rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stale":true`) || !strings.Contains(rec.Body.String(), "Alpha") {
		t.Fatalf("stale read = %d %s", rec.Code, rec.Body)
	}
	if c, g := readExpiry(); !c.Equal(cacheExp) || !g.Equal(grantExp) {
		t.Fatalf("viewing or a failed refresh moved the expiry: %v %v", c, g)
	}
	// An uncached key under quota is a 429, never "revoked".
	rec = f.call(http.MethodGet, "playlists", "owner-a", nil)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "youtube_quota") {
		t.Fatalf("quota without cache = %d %s", rec.Code, rec.Body)
	}
	if !f.status("owner-a").Connected {
		t.Fatal("quota revoked the grant")
	}
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 503, "backendError"
	f.g.mu.Unlock()
	if rec = f.call(http.MethodGet, "playlists", "owner-a", nil); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "youtube_unavailable") {
		t.Fatalf("5xx without cache = %d %s", rec.Code, rec.Body)
	}
	if !f.status("owner-a").Connected {
		t.Fatal("a transient failure revoked the grant")
	}
	if rec = f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stale":true`) {
		t.Fatalf("stale read under 5xx = %d", rec.Code)
	}

	// One second before day 30 the row still serves; at day 30 it never does,
	// before any sweep has run.
	*f.clock = fetchedAt.Add(30*24*time.Hour - time.Second)
	// The grant's own expiry is the same instant, so extend it by one refresh
	// of a different key to isolate the row's hard expiry.
	f.g.mu.Lock()
	f.g.apiStatus = 0
	f.g.subsPages[""] = `{"items":[]}`
	f.g.mu.Unlock()
	if rec = f.call(http.MethodGet, "playlists", "owner-a", nil); rec.Code != http.StatusOK {
		t.Fatalf("refresh of another key = %d", rec.Code)
	}
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 403, "quotaExceeded"
	f.g.mu.Unlock()
	if rec = f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Alpha") {
		t.Fatalf("a row one second before day 30 was not served: %d %s", rec.Code, rec.Body)
	}
	f.advance(time.Second) // now == fetched_at + 30d exactly
	rec = f.call(http.MethodGet, "subscriptions", "owner-a", nil)
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "Alpha") {
		t.Fatalf("a row at fetched_at + 30d was served: %d %s", rec.Code, rec.Body)
	}
	// The sweep removes it (and only it): the playlists row is younger.
	if err := f.ys.PurgeExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	var keys []string
	rows, _ := f.store.corpus().Query(`SELECT cache_key FROM youtube_cache WHERE owner_id = 'owner-a'`)
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		keys = append(keys, k)
	}
	_ = rows.Close()
	if len(keys) != 1 || keys[0] != "playlists:" {
		t.Fatalf("after the sweep the cache holds %v, want only the younger row", keys)
	}
	f.noLeaks()
}

// F7: the grant itself ends at day 30 from its last successful read, even offline.
func TestYouTubeGrantExpiresAtDay30FromTheLastSuccessfulRead(t *testing.T) {
	f := newYTFixture(t)
	f.connect("owner-a")
	f.g.subsPages = map[string]string{"": `{"items":[]}`}
	f.call(http.MethodGet, "subscriptions", "owner-a", nil)
	last := *f.clock
	f.advance(30*24*time.Hour - time.Second)
	if !f.status("owner-a").Connected {
		t.Fatal("expired a second early")
	}
	f.advance(time.Second)
	if st := f.status("owner-a"); st.Connected {
		t.Fatalf("a grant at day 30 is still connected: %+v", st)
	}
	if f.count("youtube_cache", "owner-a") != 0 {
		t.Fatal("cache survived the grant's expiry")
	}
	if !f.g.sawRevoke(f.g.rt(0)) {
		t.Fatal("an expired grant was not revoked upstream")
	}
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("read after expiry = %d", rec.Code)
	}
	_ = last

	// The sweep ends an expired grant nobody asked about, and keeps a live one.
	f.connect("owner-b")
	f.connect("owner-c")
	f.advance(30 * 24 * time.Hour)
	f.store.corpus().Exec(`UPDATE youtube_grants SET expires_at = ? WHERE owner_id = 'owner-c'`, f.clock.Add(time.Hour))
	if err := f.ys.PurgeExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	var sb, sc string
	_ = f.store.corpus().QueryRow(`SELECT state FROM youtube_grants WHERE owner_id = 'owner-b'`).Scan(&sb)
	_ = f.store.corpus().QueryRow(`SELECT state FROM youtube_grants WHERE owner_id = 'owner-c'`).Scan(&sc)
	if sb != "revoked" || sc != "active" {
		t.Fatalf("sweep left b=%s c=%s", sb, sc)
	}
	// Expired pending transactions and handles go too.
	s := f.start("owner-d")
	f.callback(f.g.authorize(s.AuthorizeURL))
	f.start("owner-e")
	f.advance(11 * time.Minute)
	if err := f.ys.PurgeExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{"owner-d", "owner-e"} {
		if f.count("youtube_oauth_states", o)+f.count("youtube_completions", o) != 0 {
			t.Fatalf("%s left an expired transaction", o)
		}
	}
}

// F8: disconnect.
func TestYouTubeDisconnectRevokesBumpsEpochAndPurgesAtOnce(t *testing.T) {
	f := newYTFixture(t)
	f.connect("owner-a")
	f.connect("owner-b")
	f.g.subsPages = map[string]string{"": `{"items":[]}`}
	for _, o := range []string{"owner-a", "owner-b"} {
		f.call(http.MethodGet, "subscriptions", o, nil)
		f.call(http.MethodGet, "playlists", o, nil)
	}
	f.start("owner-a") // a pending transaction
	if f.count("youtube_cache", "owner-a") != 2 {
		t.Fatal("expected two cache rows")
	}
	rec := f.call(http.MethodPost, "disconnect", "owner-a", map[string]string{})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"disconnected":true`) {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
	}
	if !f.g.sawRevoke(f.g.rt(0)) {
		t.Fatal("not revoked upstream")
	}
	for _, table := range []string{"youtube_cache", "youtube_oauth_states", "youtube_completions"} {
		if n := f.count(table, "owner-a"); n != 0 {
			t.Fatalf("%s holds %d rows after disconnect", table, n)
		}
	}
	var state string
	var cipher []byte
	var epoch int64
	_ = f.store.corpus().QueryRow(`SELECT state, refresh_ciphertext, grant_epoch FROM youtube_grants WHERE owner_id = 'owner-a'`).Scan(&state, &cipher, &epoch)
	if state != "revoked" || cipher != nil || epoch != 2 {
		t.Fatalf("grant after disconnect: %s %v epoch %d", state, cipher != nil, epoch)
	}
	var verified bool
	var upstream bool
	_ = f.store.corpus().QueryRow(`SELECT verified_at IS NOT NULL, upstream_revoked FROM youtube_cleanup_receipts WHERE owner_id = 'owner-a'`).Scan(&verified, &upstream)
	if !verified || !upstream {
		t.Fatalf("receipt verified=%v upstream=%v", verified, upstream)
	}
	if f.count("youtube_cache", "owner-b") != 2 || !f.status("owner-b").Connected {
		t.Fatal("another owner was touched")
	}
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("read after disconnect = %d", rec.Code)
	}
	// Disconnecting again is harmless, and the epoch is monotonic across a reconnect.
	if rec := f.call(http.MethodPost, "disconnect", "owner-a", map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("second disconnect = %d", rec.Code)
	}
	f.connect("owner-a")
	if st := f.status("owner-a"); st.GrantEpoch <= 2 || !st.Connected {
		t.Fatalf("epoch after reconnect = %+v", st)
	}
	// Rows of an older epoch never serve: plant one and make Google fail.
	st := f.status("owner-a")
	f.store.corpus().Exec(`INSERT INTO youtube_cache (owner_id, grant_epoch, cache_key, body, fetched_at, expires_at) VALUES ('owner-a', ?, 'subscriptions:', '{"items":[{"title":"OLD"}]}', ?, ?)`, st.GrantEpoch-1, *f.clock, f.clock.Add(time.Hour))
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 503, "backendError"
	f.g.mu.Unlock()
	if rec := f.call(http.MethodGet, "subscriptions", "owner-a", nil); strings.Contains(rec.Body.String(), "OLD") {
		t.Fatal("a row of an older grant epoch was served")
	}

	// A failed upstream revoke still purges, and the receipt says so.
	f2 := newYTFixture(t)
	f2.connect("owner-a")
	f2.g.subsPages = map[string]string{"": `{"items":[]}`}
	f2.call(http.MethodGet, "subscriptions", "owner-a", nil)
	f2.g.mu.Lock()
	f2.g.revokeStatus = 500
	f2.g.mu.Unlock()
	if rec := f2.call(http.MethodPost, "disconnect", "owner-a", map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("disconnect with a failing revoke = %d", rec.Code)
	}
	_ = f2.store.corpus().QueryRow(`SELECT verified_at IS NOT NULL, upstream_revoked FROM youtube_cleanup_receipts WHERE owner_id = 'owner-a'`).Scan(&verified, &upstream)
	if !verified || upstream || f2.count("youtube_cache", "owner-a") != 0 || f2.status("owner-a").Connected {
		t.Fatalf("failed upstream revoke: verified=%v upstream=%v", verified, upstream)
	}
	// An unverified receipt is retried by the sweep.
	f2.store.corpus().Exec(`UPDATE youtube_cleanup_receipts SET verified_at = NULL WHERE owner_id = 'owner-a'`)
	f2.store.corpus().Exec(`INSERT INTO youtube_cache (owner_id, grant_epoch, cache_key, body, fetched_at, expires_at) VALUES ('owner-a', 1, 'leftover', '{}', ?, ?)`, *f2.clock, f2.clock.Add(time.Hour))
	if err := f2.ys.PurgeExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f2.count("youtube_cache", "owner-a") != 0 {
		t.Fatal("the sweep did not retry the cleanup")
	}
	_ = f2.store.corpus().QueryRow(`SELECT verified_at IS NOT NULL FROM youtube_cleanup_receipts WHERE owner_id = 'owner-a'`).Scan(&verified)
	if !verified {
		t.Fatal("the retried receipt was not verified")
	}
	f.noLeaks()
	f2.noLeaks()
}

// F10: account deletion removes every youtube row, only the account's.
func TestYouTubeAccountPurgeRemovesEveryRowOfTheAccount(t *testing.T) {
	f := newYTFixture(t)
	f.connect("user-a")
	f.connect("user-b")
	f.g.subsPages = map[string]string{"": `{"items":[]}`}
	for _, o := range []string{"user-a", "user-b"} {
		f.call(http.MethodGet, "subscriptions", o, nil)
	}
	f.start("user-a")
	f.call(http.MethodPost, "disconnect", "user-b", map[string]string{}) // leaves a receipt for b
	f.connect("user-a")                                                  // epoch 2, an older receipt-free row
	f.call(http.MethodGet, "subscriptions", "user-a", nil)
	c, err := f.svc.PurgeAccountData(context.Background(), "user-a", nil, acctOld, acctNow)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if c.YouTubeRowsDeleted == 0 {
		t.Fatalf("the purge reports no youtube rows: %+v", c)
	}
	for _, table := range youtubeTables {
		if n := f.count(table, "user-a"); n != 0 {
			t.Fatalf("%s holds %d rows of the purged account", table, n)
		}
	}
	if !f.g.sawRevoke(f.g.rt(2)) {
		t.Fatal("the purged account's grant was not revoked upstream")
	}
	if f.count("youtube_grants", "user-b") != 1 || f.count("youtube_cleanup_receipts", "user-b") != 1 {
		t.Fatal("another account's rows were removed")
	}
	// A service that is not configured still purges the rows.
	f.svc.youtube = nil
	f.store.corpus().Exec(`INSERT INTO youtube_cache (owner_id, grant_epoch, cache_key, body, fetched_at, expires_at) VALUES ('user-b', 5, 'k', '{}', ?, ?)`, *f.clock, f.clock.Add(time.Hour))
	if _, err := f.svc.PurgeAccountData(context.Background(), "user-b", nil, acctOld, acctNow); err != nil {
		t.Fatalf("purge b: %v", err)
	}
	for _, table := range youtubeTables {
		if n := f.count(table, "user-b"); n != 0 {
			t.Fatalf("%s holds %d rows after the second purge", table, n)
		}
	}
}

// F4: even an upstream error body full of secrets never reaches a client.
func TestYouTubeUpstreamErrorDetailNeverReachesTheClient(t *testing.T) {
	f := newYTFixture(t)
	f.connect("owner-a")
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 403, "forbidden"
	f.g.mu.Unlock()
	rec := f.call(http.MethodGet, "playlists", "owner-a", nil)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "SECRET") || strings.Contains(rec.Body.String(), "upstream detail") {
		t.Fatalf("forbidden = %d %s", rec.Code, rec.Body)
	}
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 404, "playlistNotFound"
	f.g.mu.Unlock()
	if rec = f.call(http.MethodGet, "playlists", "owner-a", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("not found = %d", rec.Code)
	}
	f.noLeaks()
}

func TestYouTubeLikedVideosLatestAndSearchRespectFreshnessQuotaAndPurge(t *testing.T) {
	f := newYTFixture(t)
	f.g.mu.Lock()
	f.g.likesPlaylist = "LL"
	f.g.subsPages = map[string]string{
		"": `{"items":[{"id":"S1","snippet":{"title":"Alpha","resourceId":{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa"}}}]}`,
	}
	f.g.mu.Unlock()
	f.connect("owner-a")

	// 1. Playlists page 1 prepends Liked videos ("LL").
	rec := f.call(http.MethodGet, "playlists", "owner-a", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("playlists = %d %s", rec.Code, rec.Body)
	}
	var pl struct {
		Items []youtubeoauth.Playlist `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pl); err != nil || len(pl.Items) < 2 || pl.Items[0].PlaylistID != "LL" || pl.Items[0].Title != "Liked videos" {
		t.Fatalf("liked videos not prepended: %s", rec.Body)
	}

	// 2. Latest caches for 15 minutes; refresh=1 forces a live call; quota falls back to stale cache.
	rec = f.call(http.MethodGet, "latest", "owner-a", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"aaaaaaaaaaa"`) || !strings.Contains(rec.Body.String(), `"stale":false`) {
		t.Fatalf("latest 1 = %d %s", rec.Code, rec.Body)
	}
	f.g.mu.Lock()
	callsAfterFirst := f.g.playlistCalls
	f.g.mu.Unlock()
	rec = f.call(http.MethodGet, "latest", "owner-a", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("latest cached = %d", rec.Code)
	}
	f.g.mu.Lock()
	callsAfterCached := f.g.playlistCalls
	f.g.mu.Unlock()
	if callsAfterCached != callsAfterFirst {
		t.Fatalf("latest freshness cache missed: %d -> %d", callsAfterFirst, callsAfterCached)
	}
	rec = f.call(http.MethodGet, "latest?refresh=1", "owner-a", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("latest refresh = %d", rec.Code)
	}
	f.g.mu.Lock()
	callsAfterRefresh := f.g.playlistCalls
	f.g.apiStatus, f.g.apiReason = 403, "quotaExceeded"
	f.g.mu.Unlock()
	if callsAfterRefresh <= callsAfterCached {
		t.Fatalf("refresh=1 did not bypass freshness cache")
	}
	rec = f.call(http.MethodGet, "latest?refresh=1", "owner-a", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stale":true`) {
		t.Fatalf("latest stale fallback = %d %s", rec.Code, rec.Body)
	}

	// 3. Search validates q, caches for 10 minutes, and is purged on disconnect.
	f.g.mu.Lock()
	f.g.apiStatus, f.g.apiReason = 0, ""
	f.g.mu.Unlock()
	if bad := f.call(http.MethodGet, "search?q=", "owner-a", nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("empty search = %d", bad.Code)
	}
	rec = f.call(http.MethodGet, "search?q=Rothko", "owner-a", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"eeeeeeeeeee"`) {
		t.Fatalf("search 1 = %d %s", rec.Code, rec.Body)
	}
	rec = f.call(http.MethodGet, "search?q=rothko", "owner-a", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search 2 = %d", rec.Code)
	}
	f.g.mu.Lock()
	sc := f.g.searchCalls
	f.g.mu.Unlock()
	if sc != 1 {
		t.Fatalf("search freshness cache missed: searchCalls=%d", sc)
	}
	f.call(http.MethodPost, "disconnect", "owner-a", map[string]string{})
	if n := f.count("youtube_cache", "owner-a"); n != 0 {
		t.Fatalf("disconnect left %d cache rows (latest/search)", n)
	}
	f.noLeaks()
}
