package youtubeoauth

// Failure list (written before the code):
//  1. the S256 challenge is not base64url(sha256(verifier)) (RFC 7636 B vector),
//     or a verifier is short or repeats;
//  2. a sealed record is plaintext, reuses a nonce, or opens for another owner,
//     purpose or binding;
//  3. a granted scope with anything beyond youtube.readonly (a write scope, an
//     extra scope, an empty one) is accepted;
//  4. the authorize URL omits S256, offline access, consent, include_granted_scopes=false,
//     the exact redirect, or names another scope or host;
//  5. a configuration with a plain-HTTP endpoint, redirect or app link is accepted,
//     a partial environment is silently half-used, or a return target outside
//     the allowlist resolves;
//  6. an upstream error carries a URL, token, code or body, or a redirect from
//     Google is followed;
//  7. missing statistics are invented, or duplicate playlist entries collapse.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func testKey() []byte { return bytes.Repeat([]byte{7}, 32) }

func TestPKCEChallengeMatchesRFC7636Vector(t *testing.T) {
	// RFC 7636 appendix B.
	if got := Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("challenge = %q", got)
	}
	a, _ := NewVerifier()
	b, _ := NewVerifier()
	if len(a) != 43 || a == b {
		t.Fatalf("verifiers %q %q", a, b)
	}
}

func TestSealIsRandomisedAndBoundToOwnerPurposeAndBinding(t *testing.T) {
	pt := []byte("1//refresh-token-plaintext")
	n1, c1, err := Seal(testKey(), "owner-a", "grant-refresh", "1", pt)
	if err != nil {
		t.Fatal(err)
	}
	n2, c2, _ := Seal(testKey(), "owner-a", "grant-refresh", "1", pt)
	if bytes.Equal(n1, n2) || bytes.Equal(c1, c2) {
		t.Fatal("two seals of the same plaintext share a nonce or ciphertext")
	}
	if bytes.Contains(c1, pt) || bytes.Contains(c1, []byte("refresh-token")) {
		t.Fatal("ciphertext contains the plaintext")
	}
	if got, err := Open(testKey(), "owner-a", "grant-refresh", "1", n1, c1); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("open = %q %v", got, err)
	}
	for _, c := range []struct{ owner, purpose, binding string }{{"owner-b", "grant-refresh", "1"}, {"owner-a", "staged-refresh", "1"}, {"owner-a", "grant-refresh", "2"}} {
		if _, err := Open(testKey(), c.owner, c.purpose, c.binding, n1, c1); err == nil {
			t.Fatalf("opened for %+v", c)
		}
	}
	if _, err := Open(bytes.Repeat([]byte{8}, 32), "owner-a", "grant-refresh", "1", n1, c1); err == nil {
		t.Fatal("opened with another master key")
	}
}

func TestOnlyTheReadonlyScopeIsAccepted(t *testing.T) {
	for scope, want := range map[string]bool{
		ScopeReadonly: true,
		"":            false,
		ScopeReadonly + " https://www.googleapis.com/auth/youtube":           false,
		ScopeReadonly + " https://www.googleapis.com/auth/youtube.force-ssl": false,
		"https://www.googleapis.com/auth/youtube":                            false,
		ScopeReadonly + " openid":                                            false,
	} {
		if ScopeOK(scope) != want {
			t.Fatalf("ScopeOK(%q) = %v", scope, !want)
		}
	}
}

func goodConfig() *Config {
	return &Config{ClientID: "id", ClientSecret: "secret", RedirectURI: "https://choir.news/api/platform/youtube/connect/callback", TokenKey: testKey()}
}

func TestAuthorizeURLCarriesEveryParameter(t *testing.T) {
	c := goodConfig()
	u, err := url.Parse(c.AuthorizeURL("STATE", "CHALLENGE"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "accounts.google.com" || u.Path != "/o/oauth2/v2/auth" {
		t.Fatalf("endpoint %s", u)
	}
	want := map[string]string{"client_id": "id", "redirect_uri": c.RedirectURI, "response_type": "code", "scope": ScopeReadonly, "state": "STATE",
		"code_challenge": "CHALLENGE", "code_challenge_method": "S256", "access_type": "offline", "prompt": "consent", "include_granted_scopes": "false"}
	q := u.Query()
	for k, v := range want {
		if q.Get(k) != v {
			t.Fatalf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	if len(q) != len(want) {
		t.Fatalf("extra parameters: %v", q)
	}
	if strings.Contains(u.String(), "secret") {
		t.Fatal("client secret in the authorize URL")
	}
}

func TestConfigRefusesPlainHTTPAndPartialEnvironment(t *testing.T) {
	for name, mut := range map[string]func(*Config){
		"redirect": func(c *Config) { c.RedirectURI = "http://choir.news/cb" },
		"token":    func(c *Config) { c.TokenURL = "http://oauth2.googleapis.com/token" },
		"revoke":   func(c *Config) { c.RevokeURL = "http://oauth2.googleapis.com/revoke" },
		"api":      func(c *Config) { c.APIBase = "http://www.googleapis.com/youtube/v3" },
		"app":      func(c *Config) { c.AppReturnURL = "choir://return" },
		"key":      func(c *Config) { c.TokenKey = []byte("short") },
		"fragment": func(c *Config) { c.RedirectURI = "https://choir.news/cb#x" },
	} {
		c := goodConfig()
		mut(c)
		if err := c.Validate(); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if err := goodConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if c, err := ConfigFromEnv(env(nil)); c != nil || err != nil {
		t.Fatalf("empty env = %v %v", c, err)
	}
	c, err := ConfigFromEnv(env(map[string]string{EnvClientID: "id"}))
	if c != nil || err == nil || !strings.Contains(err.Error(), EnvClientSecret) || strings.Contains(err.Error(), "id\"") {
		t.Fatalf("partial env = %v %v", c, err)
	}
	full := map[string]string{EnvClientID: "id", EnvClientSecret: "secret", EnvRedirectURI: "https://choir.news/cb", EnvTokenKey: base64.StdEncoding.EncodeToString(testKey())}
	if c, err := ConfigFromEnv(env(full)); err != nil || c == nil || c.TokenURL != DefaultTokenURL {
		t.Fatalf("full env = %v %v", c, err)
	}
	full[EnvTokenKey] = "not-a-key"
	if _, err := ConfigFromEnv(env(full)); err == nil {
		t.Fatal("bad key accepted")
	}
}

func TestReturnTargetsAreAnAllowlist(t *testing.T) {
	c := goodConfig()
	if u, ok := c.ReturnURL("web"); !ok || u != "https://choir.news/shows" {
		t.Fatalf("web = %q %v", u, ok)
	}
	if u, ok := c.ReturnURL("app"); !ok || u != "https://choir.news/app/shows" {
		t.Fatalf("app = %q %v", u, ok)
	}
	for _, bad := range []string{"", "https://evil.example/", "//evil.example", "web/../x"} {
		if _, ok := c.ReturnURL(bad); ok {
			t.Fatalf("%q resolved", bad)
		}
	}
	c.AppReturnURL = "https://choir.news/custom/shows"
	if u, ok := c.ReturnURL("app"); !ok || u != c.AppReturnURL {
		t.Fatalf("app = %q %v", u, ok)
	}
	if got := AppendQuery("https://choir.news/shows", "youtube_connect", "h&x=1"); got != "https://choir.news/shows?youtube_connect=h%26x%3D1" {
		t.Fatalf("append = %q", got)
	}
}

func tlsConfig(t *testing.T, h http.Handler) *Config {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	c := goodConfig()
	c.TokenURL, c.RevokeURL, c.APIBase, c.HTTPClient = srv.URL+"/token", srv.URL+"/revoke", srv.URL+"/youtube/v3", srv.Client()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestUpstreamErrorsCarryNoURLTokenOrBody(t *testing.T) {
	c := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked: RT-SECRET code=C-SECRET"}`))
		default:
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":{"code":403,"message":"secret detail AT-SECRET","errors":[{"reason":"quotaExceeded"}]}}`))
		}
	}))
	_, err := c.Refresh(context.Background(), "RT-SECRET")
	if !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("refresh err = %v", err)
	}
	_, err2 := c.Subscriptions(context.Background(), "AT-SECRET", "")
	if !errors.Is(err2, ErrQuota) {
		t.Fatalf("subscriptions err = %v", err2)
	}
	for _, e := range []error{err, err2} {
		for _, leak := range []string{"SECRET", "http", "127.0.0.1", "secret detail", "Token has been"} {
			if strings.Contains(e.Error(), leak) {
				t.Fatalf("error %q leaks %q", e, leak)
			}
		}
	}
	// A transport failure is reduced to a bare class too.
	dead := goodConfig()
	dead.TokenURL = "https://127.0.0.1:1/token"
	_, err = dead.Refresh(context.Background(), "RT-SECRET")
	if !errors.Is(err, ErrTransient) || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "RT-SECRET") {
		t.Fatalf("transport err = %v", err)
	}
}

func TestARedirectFromGoogleIsNotFollowed(t *testing.T) {
	followed := false
	c := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	if _, err := c.Exchange(context.Background(), "C", "V"); err == nil {
		t.Fatal("a redirected token call succeeded")
	}
	if _, err := c.Channel(context.Background(), "AT"); err == nil {
		t.Fatal("a redirected API call succeeded")
	}
	if followed {
		t.Fatal("the redirect was followed")
	}
}

func TestTheAPIKeepsOrderDuplicatesAndOmitsMissingStatistics(t *testing.T) {
	c := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer AT" || r.URL.Query().Get("key") != "" || r.URL.Query().Get("access_token") != "" {
			t.Errorf("credential misplaced on %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/youtube/v3/playlistItems":
			_, _ = w.Write([]byte(`{"items":[
 {"id":"PI1","snippet":{"title":"One","position":0,"resourceId":{"videoId":"aaaaaaaaaaa"}},"contentDetails":{"videoId":"aaaaaaaaaaa"},"status":{"privacyStatus":"public"}},
 {"id":"PI2","snippet":{"title":"One","position":1,"resourceId":{"videoId":"aaaaaaaaaaa"}},"contentDetails":{"videoId":"aaaaaaaaaaa"},"status":{"privacyStatus":"public"}},
 {"id":"PI3","snippet":{"title":"Private video","position":2,"resourceId":{"videoId":"bbbbbbbbbbb"}},"contentDetails":{"videoId":"bbbbbbbbbbb"},"status":{"privacyStatus":"private"}},
 {"id":"PI4","snippet":{"title":"Deleted video","position":3},"status":{"privacyStatus":"public"}}]}`))
		case "/youtube/v3/videos":
			_, _ = w.Write([]byte(`{"items":[{"id":"aaaaaaaaaaa","snippet":{"title":"One"},"contentDetails":{"duration":"PT3M"},"statistics":{"viewCount":"12"},"status":{"embeddable":false}}]}`))
		}
	}))
	pl, err := c.PlaylistItems(context.Background(), "AT", "PL1", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Items) != 4 || pl.Items[0].PlaylistItemID != "PI1" || pl.Items[1].PlaylistItemID != "PI2" || pl.Items[0].VideoID != pl.Items[1].VideoID {
		t.Fatalf("duplicates collapsed or reordered: %+v", pl.Items)
	}
	if !pl.Items[0].Available || pl.Items[2].Available || pl.Items[3].Available || pl.Items[3].VideoID != "" {
		t.Fatalf("availability wrong: %+v", pl.Items)
	}
	v, err := c.Videos(context.Background(), "AT", []string{"aaaaaaaaaaa", "ccccccccccc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Items) != 1 || v.Items[0].ViewCount == nil || *v.Items[0].ViewCount != 12 || v.Items[0].LikeCount != nil || v.Items[0].CommentCount != nil {
		t.Fatalf("statistics invented: %+v", v.Items)
	}
	if v.Items[0].Embeddable == nil || *v.Items[0].Embeddable || len(v.Missing) != 1 || v.Missing[0] != "ccccccccccc" {
		t.Fatalf("embeddable/missing wrong: %+v %v", v.Items[0], v.Missing)
	}
}

func TestStrictIdentifierValidation(t *testing.T) {
	for id, want := range map[string]bool{"dQw4w9WgXcQ": true, "aaaaaaaaaaa": true, "short": false, "dQw4w9WgXcQ1": false, "dQw4w9WgXc!": false, "": false, "a,b,c,d,e,f": false} {
		if ValidVideoID(id) != want {
			t.Fatalf("ValidVideoID(%q) = %v", id, !want)
		}
	}
	if !ValidPageToken("CAoQAA") || ValidPageToken("a b") || ValidPageToken("") || ValidPageToken(strings.Repeat("a", 513)) {
		t.Fatal("page token validation wrong")
	}
	if !ValidSearchQuery("mark rothko") || ValidSearchQuery("") || ValidSearchQuery("   ") || ValidSearchQuery("bad\x00query") || ValidSearchQuery(strings.Repeat("a", MaxSearchQueryRunes+1)) {
		t.Fatal("search query validation wrong")
	}
}

func TestPlaylistsPrependsLikedVideosOnFirstPageOnly(t *testing.T) {
	c := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/youtube/v3/channels":
			_, _ = w.Write([]byte(`{"items":[{"id":"UCmine","snippet":{"title":"Mine"},"contentDetails":{"relatedPlaylists":{"likes":"LL"}}}]}`))
		case "/youtube/v3/playlists":
			if r.URL.Query().Get("pageToken") == "P2" {
				_, _ = w.Write([]byte(`{"items":[{"id":"PL2","snippet":{"title":"Second"},"status":{"privacyStatus":"public"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"nextPageToken":"P2","items":[{"id":"PL1","snippet":{"title":"First"},"status":{"privacyStatus":"private"}}]}`))
		}
	}))
	p1, err := c.Playlists(context.Background(), "AT", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Items) != 2 || p1.Items[0].PlaylistID != "LL" || p1.Items[0].Title != "Liked videos" || p1.Items[1].PlaylistID != "PL1" {
		t.Fatalf("page 1 = %+v", p1.Items)
	}
	p2, err := c.Playlists(context.Background(), "AT", "P2")
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Items) != 1 || p2.Items[0].PlaylistID != "PL2" {
		t.Fatalf("page 2 duplicated liked videos: %+v", p2.Items)
	}
}

func TestSearchValidatesQueryAndReturnsEmbeddableVideos(t *testing.T) {
	var sawEmbeddable, sawType string
	c := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/youtube/v3/search" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		sawEmbeddable = r.URL.Query().Get("videoEmbeddable")
		sawType = r.URL.Query().Get("type")
		_, _ = w.Write([]byte(`{"nextPageToken":"S2","items":[
			{"id":{"kind":"youtube#video","videoId":"aaaaaaaaaaa"},"snippet":{"title":"Talk","channelId":"UC1","channelTitle":"Ch1","publishedAt":"2026-12-19T10:00:00Z","thumbnails":{"medium":{"url":"https://i.ytimg.com/vi/a/mqdefault.jpg"}}}},
			{"id":{"kind":"youtube#channel","channelId":"UC2"},"snippet":{"title":"Channel Result"}},
			{"id":{"kind":"youtube#video","videoId":"bad"},"snippet":{"title":"Bad ID"}}
		]}`))
	}))
	if _, err := c.Search(context.Background(), "AT", "   ", ""); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("empty query err = %v", err)
	}
	res, err := c.Search(context.Background(), "AT", "rothko", "")
	if err != nil {
		t.Fatal(err)
	}
	if sawEmbeddable != "true" || sawType != "video" {
		t.Fatalf("params embeddable=%q type=%q", sawEmbeddable, sawType)
	}
	if len(res.Items) != 1 || res.Items[0].VideoID != "aaaaaaaaaaa" || res.NextPageToken != "S2" {
		t.Fatalf("search = %+v", res)
	}
}

func TestLatestFromSubscriptionsMergesSortsDedupesAndHandlesErrors(t *testing.T) {
	c := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/youtube/v3/subscriptions":
			_, _ = w.Write([]byte(`{"items":[
				{"id":"S1","snippet":{"title":"Alpha","resourceId":{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa"}}},
				{"id":"S2","snippet":{"title":"Beta","resourceId":{"channelId":"UCbbbbbbbbbbbbbbbbbbbbbb"}}},
				{"id":"S3","snippet":{"title":"Empty","resourceId":{"channelId":"UCcccccccccccccccccccccc"}}}
			]}`))
		case "/youtube/v3/channels":
			_, _ = w.Write([]byte(`{"items":[
				{"id":"UCaaaaaaaaaaaaaaaaaaaaaa","contentDetails":{"relatedPlaylists":{"uploads":"UUaaaaaaaaaaaaaaaaaaaaaa"}}},
				{"id":"UCbbbbbbbbbbbbbbbbbbbbbb","contentDetails":{"relatedPlaylists":{"uploads":"UUbbbbbbbbbbbbbbbbbbbbbb"}}},
				{"id":"UCcccccccccccccccccccccc","contentDetails":{"relatedPlaylists":{"uploads":"UUcccccccccccccccccccccc"}}}
			]}`))
		case "/youtube/v3/playlistItems":
			switch r.URL.Query().Get("playlistId") {
			case "UUaaaaaaaaaaaaaaaaaaaaaa":
				_, _ = w.Write([]byte(`{"items":[
					{"id":"P1","snippet":{"title":"Older","videoOwnerChannelTitle":"Alpha","publishedAt":"2026-12-18T10:00:00Z","resourceId":{"videoId":"aaaaaaaaaaa"}},"contentDetails":{"videoId":"aaaaaaaaaaa"},"status":{"privacyStatus":"public"}},
					{"id":"P2","snippet":{"title":"Shared","videoOwnerChannelTitle":"Alpha","publishedAt":"2026-12-19T12:00:00Z","resourceId":{"videoId":"ddddddddddd"}},"contentDetails":{"videoId":"ddddddddddd"},"status":{"privacyStatus":"public"}}
				]}`))
			case "UUbbbbbbbbbbbbbbbbbbbbbb":
				_, _ = w.Write([]byte(`{"items":[
					{"id":"P3","snippet":{"title":"Newest","videoOwnerChannelTitle":"Beta","publishedAt":"2026-12-20T01:00:00Z","resourceId":{"videoId":"bbbbbbbbbbb"}},"contentDetails":{"videoId":"bbbbbbbbbbb"},"status":{"privacyStatus":"public"}},
					{"id":"P4","snippet":{"title":"Shared Dup","videoOwnerChannelTitle":"Beta","publishedAt":"2026-12-19T11:00:00Z","resourceId":{"videoId":"ddddddddddd"}},"contentDetails":{"videoId":"ddddddddddd"},"status":{"privacyStatus":"public"}}
				]}`))
			case "UUcccccccccccccccccccccc":
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`{"error":{"code":404,"errors":[{"reason":"playlistNotFound"}]}}`))
			}
		}
	}))
	page, err := c.LatestFromSubscriptions(context.Background(), "AT", 10)
	if err != nil {
		t.Fatal(err)
	}
	if page.ChannelsChecked != 3 || len(page.Items) != 3 {
		t.Fatalf("latest = %+v", page)
	}
	if page.Items[0].VideoID != "bbbbbbbbbbb" || page.Items[1].VideoID != "ddddddddddd" || page.Items[2].VideoID != "aaaaaaaaaaa" {
		t.Fatalf("order/dedupe wrong: %+v", page.Items)
	}
	// All uploads playlists returning 500 must fail (so caller serves stale cache instead of overwriting with empty).
	cFail := tlsConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/youtube/v3/subscriptions":
			_, _ = w.Write([]byte(`{"items":[{"id":"S1","snippet":{"title":"Alpha","resourceId":{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa"}}}]}`))
		case "/youtube/v3/channels":
			_, _ = w.Write([]byte(`{"items":[{"id":"UCaaaaaaaaaaaaaaaaaaaaaa","contentDetails":{"relatedPlaylists":{"uploads":"UUaaaaaaaaaaaaaaaaaaaaaa"}}}]}`))
		case "/youtube/v3/playlistItems":
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":{"code":503}}`))
		}
	}))
	if _, err := cFail.LatestFromSubscriptions(context.Background(), "AT", 10); !errors.Is(err, ErrTransient) {
		t.Fatalf("all-transient err = %v, want ErrTransient", err)
	}
}
