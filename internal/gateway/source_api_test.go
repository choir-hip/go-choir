package gateway

// Failure modes the source-api route must hold against (written before the
// code; docs/problems/keyed-source-apis-2026-10-20.md section 2):
//
//  1. a caller without a valid gateway token gets a key-bearing call: 401.
//  2. an unknown provider, endpoint or parameter reaches upstream: 400, no
//     upstream call.
//  3. a parameter carries a path segment, host, scheme or query separator
//     into the URL: refused, never a different path.
//  4. the key appears in a response body, log line, error string or
//     guest-visible field: never.
//  5. a provider without a key loaded is called: 503, no upstream call.
//  6. a provider over its daily budget is called: 429, no upstream call.
//  7. an upstream body larger than the cap is read whole: cut, reported as
//     truncated.
//  8. an upstream 4xx/5xx body (which may echo the request) reaches the
//     guest: only the status.

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testSourceKey = "k3y-0123456789abcdef0123456789abcdef"

type upstreamSeen struct {
	calls  atomic.Int32
	path   atomic.Value
	query  atomic.Value
	header atomic.Value
	body   atomic.Value
}

func newSourceUpstream(t *testing.T, status int, body string) (*httptest.Server, *upstreamSeen) {
	t.Helper()
	seen := &upstreamSeen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.calls.Add(1)
		seen.path.Store(r.URL.EscapedPath())
		seen.query.Store(r.URL.RawQuery)
		seen.header.Store(r.Header.Clone())
		b, _ := io.ReadAll(r.Body)
		seen.body.Store(string(b))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

// sourceTestHandler builds a handler whose source-api client points every
// provider at base, with the test key loaded for each provider in keyed.
func sourceTestHandler(t *testing.T, base string, keyed []string, daily map[string]int) (*Handler, string) {
	t.Helper()
	registry := NewIdentityRegistry(time.Hour)
	h := NewHandlerWithRateLimit(registry, nil, nil)
	keys := map[string]string{}
	for _, p := range keyed {
		keys[p] = testSourceKey
	}
	h.sourceAPI = newSourceAPIClientForTest(base, keys, daily)
	cred, err := registry.IssueCredential("computer-source-api")
	if err != nil {
		t.Fatalf("issue credential: %v", err)
	}
	return h, cred.RawToken
}

func callSourceAPI(h *Handler, token string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/source-api", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.HandleSourceAPI(w, req)
	return w
}

func captureGatewayLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

func allProviders() []string {
	return []string{"fred", "congress", "courtlistener", "youtube", "newsapi_ai"}
}

func TestSourceAPIRequiresGatewayToken(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{}`)
	h, _ := sourceTestHandler(t, srv.URL, allProviders(), nil)
	for _, token := range []string{"", "not-a-token"} {
		w := callSourceAPI(h, token, `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE"}}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d, want 401", token, w.Code)
		}
	}
	if seen.calls.Load() != 0 {
		t.Fatalf("upstream called without a valid gateway token")
	}
}

func TestSourceAPIRefusesUnknownOrUnsafeRequests(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{}`)
	h, token := sourceTestHandler(t, srv.URL, allProviders(), nil)
	cases := map[string]string{
		"bad json":            `{`,
		"unknown provider":    `{"provider":"evil","endpoint":"x","params":{}}`,
		"unknown endpoint":    `{"provider":"fred","endpoint":"anything","params":{}}`,
		"unknown parameter":   `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE","api_key":"mine"}}`,
		"missing required":    `{"provider":"fred","endpoint":"series","params":{}}`,
		"traversal in id":     `{"provider":"courtlistener","endpoint":"docket","params":{"id":"../../admin"}}`,
		"slash in path param": `{"provider":"congress","endpoint":"bill","params":{"congress":119,"type":"hr/../../x","number":1}}`,
		"query in id":         `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE&api_key=x"}}`,
		"url as id":           `{"provider":"fred","endpoint":"series","params":{"series_id":"https://evil.example/"}}`,
		"int out of range":    `{"provider":"fred","endpoint":"series_observations","params":{"series_id":"UNRATE","limit":100000}}`,
		"int as text":         `{"provider":"congress","endpoint":"bill","params":{"congress":"119/x","type":"hr","number":1}}`,
		"bad enum":            `{"provider":"congress","endpoint":"bill","params":{"congress":119,"type":"zz","number":1}}`,
		"bad date":            `{"provider":"fred","endpoint":"series_observations","params":{"series_id":"UNRATE","observation_start":"yesterday"}}`,
		"control char text":   `{"provider":"courtlistener","endpoint":"search","params":{"q":"a\u0000b"}}`,
		"too many video ids":  `{"provider":"youtube","endpoint":"videos","params":{"id":"` + strings.TrimSuffix(strings.Repeat("jNQXAC9IVRw,", 51), ",") + `"}}`,
		"bad video id":        `{"provider":"youtube","endpoint":"videos","params":{"id":"jNQXAC9IVRw,../x"}}`,
	}
	for name, body := range cases {
		w := callSourceAPI(h, token, body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400 (%s)", name, w.Code, w.Body.String())
		}
	}
	if n := seen.calls.Load(); n != 0 {
		t.Fatalf("upstream called %d times for refused requests", n)
	}
}

func TestSourceAPIPlacesKeyOnHostAndNeverReturnsIt(t *testing.T) {
	cases := []struct {
		name, body, wantPath string
		check                func(t *testing.T, s *upstreamSeen)
	}{
		{"fred query key", `{"provider":"fred","endpoint":"series_observations","params":{"series_id":"UNRATE","limit":3,"sort_order":"desc"}}`,
			"/fred/series/observations", func(t *testing.T, s *upstreamSeen) {
				q := s.query.Load().(string)
				for _, want := range []string{"api_key=" + testSourceKey, "file_type=json", "series_id=UNRATE", "limit=3", "sort_order=desc"} {
					if !strings.Contains(q, want) {
						t.Fatalf("query %q lacks %q", strings.ReplaceAll(q, testSourceKey, "[key]"), strings.ReplaceAll(want, testSourceKey, "[key]"))
					}
				}
			}},
		{"congress header key", `{"provider":"congress","endpoint":"bill_actions","params":{"congress":119,"type":"hr","number":1,"limit":5}}`,
			"/v3/bill/119/hr/1/actions", func(t *testing.T, s *upstreamSeen) {
				if s.header.Load().(http.Header).Get("X-Api-Key") != testSourceKey {
					t.Fatalf("congress key not in X-Api-Key")
				}
				if strings.Contains(s.query.Load().(string), testSourceKey) {
					t.Fatalf("congress key in the query")
				}
			}},
		{"courtlistener token header", `{"provider":"courtlistener","endpoint":"docket","params":{"id":4214664}}`,
			"/api/rest/v4/dockets/4214664/", func(t *testing.T, s *upstreamSeen) {
				if s.header.Load().(http.Header).Get("Authorization") != "Token "+testSourceKey {
					t.Fatalf("courtlistener key not in Authorization: Token")
				}
			}},
		{"youtube header key", `{"provider":"youtube","endpoint":"videos","params":{"id":"jNQXAC9IVRw,dQw4w9WgXcQ"}}`,
			"/youtube/v3/videos", func(t *testing.T, s *upstreamSeen) {
				if s.header.Load().(http.Header).Get("X-Goog-Api-Key") != testSourceKey {
					t.Fatalf("youtube key not in X-Goog-Api-Key")
				}
				if q := s.query.Load().(string); !strings.Contains(q, "id=jNQXAC9IVRw%2CdQw4w9WgXcQ") || !strings.Contains(q, "part=") {
					t.Fatalf("youtube query %q", q)
				}
			}},
		{"newsapi body key", `{"provider":"newsapi_ai","endpoint":"articles","params":{"keyword":"Taiwan","lang":"zho","count":5}}`,
			"/api/v1/article/getArticles", func(t *testing.T, s *upstreamSeen) {
				var b map[string]any
				if err := json.Unmarshal([]byte(s.body.Load().(string)), &b); err != nil {
					t.Fatalf("newsapi body not JSON: %v", err)
				}
				if b["apiKey"] != testSourceKey || b["keyword"] != "Taiwan" || b["lang"] != "zho" || b["articlesCount"] != float64(5) {
					t.Fatalf("newsapi body fields wrong")
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureGatewayLog(t)
			// The upstream echoes the key, as a careless API might.
			srv, seen := newSourceUpstream(t, 200, `{"echo":"`+testSourceKey+`","ok":true}`)
			h, token := sourceTestHandler(t, srv.URL, allProviders(), nil)
			w := callSourceAPI(h, token, tc.body)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if seen.calls.Load() != 1 {
				t.Fatalf("upstream calls = %d, want 1", seen.calls.Load())
			}
			if got := seen.path.Load().(string); got != tc.wantPath {
				t.Fatalf("upstream path %q, want %q", got, tc.wantPath)
			}
			tc.check(t, seen)
			if strings.Contains(w.Body.String(), testSourceKey) {
				t.Fatalf("key reached the guest response")
			}
			if strings.Contains(logs.String(), testSourceKey) {
				t.Fatalf("key reached the log")
			}
			var env SourceAPIResponse
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("response not JSON: %v", err)
			}
			if env.UpstreamStatus != 200 || env.Truncated || !strings.Contains(string(env.Body), `"ok":true`) {
				t.Fatalf("envelope %+v", env)
			}
		})
	}
}

func TestSourceAPIProviderWithoutKeyIsUnavailable(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{}`)
	h, token := sourceTestHandler(t, srv.URL, []string{"congress"}, nil)
	w := callSourceAPI(h, token, `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE"}}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", w.Code)
	}
	if seen.calls.Load() != 0 {
		t.Fatalf("upstream called for a provider with no key")
	}
}

func TestSourceAPIDailyBudget(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{}`)
	h, token := sourceTestHandler(t, srv.URL, allProviders(), map[string]int{"newsapi_ai": 2})
	body := `{"provider":"newsapi_ai","endpoint":"articles","params":{"keyword":"x"}}`
	for i := 0; i < 2; i++ {
		if w := callSourceAPI(h, token, body); w.Code != http.StatusOK {
			t.Fatalf("call %d: status %d", i, w.Code)
		}
	}
	w := callSourceAPI(h, token, body)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("over budget: status %d, want 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatalf("429 without Retry-After")
	}
	if seen.calls.Load() != 2 {
		t.Fatalf("upstream calls = %d, want 2", seen.calls.Load())
	}
	// The usage endpoint costs nothing and is not counted.
	if w := callSourceAPI(h, token, `{"provider":"newsapi_ai","endpoint":"usage","params":{}}`); w.Code != http.StatusOK {
		t.Fatalf("usage over budget: status %d, want 200", w.Code)
	}
	// Another provider has its own budget.
	if w := callSourceAPI(h, token, `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE"}}`); w.Code != http.StatusOK {
		t.Fatalf("fred: status %d", w.Code)
	}
}

func TestSourceAPITruncatesLargeBody(t *testing.T) {
	big := `{"x":"` + strings.Repeat("a", sourceAPIMaxBody+1024) + `"}`
	srv, _ := newSourceUpstream(t, 200, big)
	h, token := sourceTestHandler(t, srv.URL, allProviders(), nil)
	w := callSourceAPI(h, token, `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if !env.Truncated || len(env.Text) > sourceAPIMaxBody || len(env.Body) != 0 {
		t.Fatalf("truncated=%v text=%d body=%d", env.Truncated, len(env.Text), len(env.Body))
	}
}

func TestSourceAPIUpstreamErrorPassesOnlyStatus(t *testing.T) {
	logs := captureGatewayLog(t)
	srv, _ := newSourceUpstream(t, 400, `{"error":"bad request for api_key=`+testSourceKey+` details"}`)
	h, token := sourceTestHandler(t, srv.URL, allProviders(), nil)
	w := callSourceAPI(h, token, `{"provider":"fred","endpoint":"series","params":{"series_id":"NOPE"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 envelope", w.Code)
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if env.UpstreamStatus != 400 || len(env.Body) != 0 || env.Text != "" || env.Error == "" {
		t.Fatalf("envelope %+v", env)
	}
	if strings.Contains(w.Body.String(), "details") || strings.Contains(w.Body.String(), testSourceKey) {
		t.Fatalf("upstream error body reached the guest: %s", w.Body.String())
	}
	if strings.Contains(logs.String(), testSourceKey) {
		t.Fatalf("key reached the log")
	}
}

func TestSourceAPIUnreachableUpstreamHidesURL(t *testing.T) {
	logs := captureGatewayLog(t)
	srv, _ := newSourceUpstream(t, 200, `{}`)
	base := srv.URL
	srv.Close()
	h, token := sourceTestHandler(t, base, allProviders(), nil)
	w := callSourceAPI(h, token, `{"provider":"fred","endpoint":"series","params":{"series_id":"UNRATE"}}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", w.Code)
	}
	if strings.Contains(w.Body.String(), testSourceKey) || strings.Contains(logs.String(), testSourceKey) {
		t.Fatalf("key leaked through a transport error")
	}
}

func TestParseSourceAPIDaily(t *testing.T) {
	got := parseSourceAPIDaily("fred=10, newsapi_ai=0 ,bogus, youtube=-3,congress=x")
	if got["fred"] != 10 || got["newsapi_ai"] != 0 {
		t.Fatalf("parsed %v", got)
	}
	if _, ok := got["youtube"]; ok {
		t.Fatalf("negative budget accepted")
	}
	if _, ok := got["congress"]; ok {
		t.Fatalf("non-numeric budget accepted")
	}
}

func TestSourceAPIStatusNamesProvidersNotKeys(t *testing.T) {
	c := newSourceAPIClientForTest("http://127.0.0.1:1", map[string]string{"fred": testSourceKey}, nil)
	s := c.Status()
	if strings.Contains(s, testSourceKey) || !strings.Contains(s, "fred: key loaded, 2000 a day") || !strings.Contains(s, "youtube: no key") {
		t.Fatalf("Status = %q", strings.ReplaceAll(s, testSourceKey, "[key]"))
	}
}

// github_repo provider failure list (written before the code):
//  1. An owner/repo outside the strict allowlist (default choir-hip/go-choir
//     plus CHOIR_GITHUB_REPO_ALLOWLIST), a path traversal, URL, query,
//     unknown endpoint or unknown/invalid parameter is refused 400 with zero
//     upstream calls.
//  2. releases, pulls and commits reach exactly /repos/<owner>/<repo>/... with
//     GitHub API headers, inject Authorization: Bearer <GITHUB_REPO_TOKEN>,
//     never leak the token into responses or logs, and scrub echoed tokens.
//  3. Real 429/403 rate-limit refusals start provider backoff separate from
//     github_actions; the 60s no-header fallback applies.
//  4. Missing GITHUB_REPO_TOKEN is 503 with no fallback to GITHUB_ACTIONS_TOKEN
//     or GITHUB_TOKEN; Status names github_repo without its key.
//  5. Redirects are NOT followed (no key forwarded), oversized responses are
//     truncated at sourceAPIMaxBody, upstream timeouts return 502, and the
//     request body cap stays 413.

func TestGitHubRepoAllowlistAndParamRefusals(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `[]`)
	h, token := sourceTestHandler(t, srv.URL, []string{"github_repo"}, nil)

	allowed := []string{
		`{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","per_page":5}}`,
		`{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir","state":"all","sort":"updated","direction":"desc","per_page":5}}`,
		`{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","sha":"main","since":"2026-12-01T00:00:00Z","until":"2026-12-19","per_page":5}}`,
	}
	for _, body := range allowed {
		if w := callSourceAPI(h, token, body); w.Code != http.StatusOK {
			t.Fatalf("allowed request failed: %d %s", w.Code, w.Body.String())
		}
	}
	callsAfterAllowed := seen.calls.Load()
	if int(callsAfterAllowed) != len(allowed) {
		t.Fatalf("upstream calls = %d, want %d", callsAfterAllowed, len(allowed))
	}

	refused := map[string]string{
		"missing repo":            `{"provider":"github_repo","endpoint":"releases","params":{}}`,
		"repo not allowlisted":    `{"provider":"github_repo","endpoint":"releases","params":{"repo":"evil/repo"}}`,
		"repo traversal":          `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/../go-choir"}}`,
		"repo nested traversal":   `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir/../../etc"}}`,
		"repo query injection":    `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir?x=1"}}`,
		"repo arbitrary URL":      `{"provider":"github_repo","endpoint":"releases","params":{"repo":"https://github.com/choir-hip/go-choir"}}`,
		"repo encoded slash":      `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip%2Fgo-choir"}}`,
		"repo scheme":             `{"provider":"github_repo","endpoint":"releases","params":{"repo":"git@github.com:choir-hip/go-choir"}}`,
		"unknown endpoint":        `{"provider":"github_repo","endpoint":"tags","params":{"repo":"choir-hip/go-choir"}}`,
		"unknown parameter":       `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","url":"https://evil.example"}}`,
		"per_page zero":           `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","per_page":0}}`,
		"per_page over 100":       `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","per_page":101}}`,
		"page over 10":            `{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir","page":11}}`,
		"bad pull state":          `{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir","state":"merged"}}`,
		"bad pull sort":           `{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir","sort":"random"}}`,
		"bad pull direction":      `{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir","direction":"sideways"}}`,
		"bad commit sha":          `{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","sha":"../../etc"}}`,
		"bad commit sha query":    `{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","sha":"main?x=1"}}`,
		"bad commit since":        `{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","since":"yesterday"}}`,
		"bad commit until":        `{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","until":"2026-99-99"}}`,
		"arbitrary token param":   `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","token":"x"}}`,
		"arbitrary owner param":   `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","owner":"evil"}}`,
		"arbitrary path override": `{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","path":"../../x"}}`,
	}
	for name, body := range refused {
		t.Run(name, func(t *testing.T) {
			w := callSourceAPI(h, token, body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
			}
		})
	}
	if n := seen.calls.Load(); n != callsAfterAllowed {
		t.Fatalf("upstream called %d times for refused requests", n-callsAfterAllowed)
	}

	// Owner-configured OSS repos arrive through CHOIR_GITHUB_REPO_ALLOWLIST.
	t.Setenv(EnvGitHubRepoAllowlist, "oss/tool, bad/repo/extra, ,invalid")
	h2, token2 := sourceTestHandler(t, srv.URL, []string{"github_repo"}, nil)
	if w := callSourceAPI(h2, token2, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"oss/tool"}}`); w.Code != http.StatusOK {
		t.Fatalf("owner-configured repo refused: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{
		`{"provider":"github_repo","endpoint":"releases","params":{"repo":"bad/repo/extra"}}`,
		`{"provider":"github_repo","endpoint":"releases","params":{"repo":"invalid"}}`,
		`{"provider":"github_repo","endpoint":"releases","params":{"repo":"oss/other"}}`,
	} {
		if w := callSourceAPI(h2, token2, body); w.Code != http.StatusBadRequest {
			t.Fatalf("malformed/unlisted allowlist entry admitted: %d %s", w.Code, w.Body.String())
		}
	}
}

func TestGitHubRepoEndpointsInjectTokenAndNeverLeak(t *testing.T) {
	logs := captureGatewayLog(t)
	type callSeen struct {
		path, query string
		header      http.Header
	}
	var calls []callSeen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, callSeen{path: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header.Clone()})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"echo":"`+testSourceKey+`","ok":true}`)
	}))
	t.Cleanup(srv.Close)
	h, token := sourceTestHandler(t, srv.URL, []string{"github_repo"}, nil)

	requests := []struct {
		body     string
		path     string
		contains []string
	}{
		{`{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir","per_page":5,"page":2}}`,
			"/repos/choir-hip/go-choir/releases", []string{"per_page=5", "page=2"}},
		{`{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir","state":"all","sort":"updated","direction":"desc","per_page":10}}`,
			"/repos/choir-hip/go-choir/pulls", []string{"state=all", "sort=updated", "direction=desc", "per_page=10"}},
		{`{"provider":"github_repo","endpoint":"commits","params":{"repo":"choir-hip/go-choir","sha":"lane/k9","since":"2026-12-01T00:00:00Z","until":"2026-12-19","per_page":10}}`,
			"/repos/choir-hip/go-choir/commits", []string{"sha=lane%2Fk9", "since=2026-12-01T00%3A00%3A00Z", "until=2026-12-19", "per_page=10"}},
	}
	for i, req := range requests {
		w := callSourceAPI(h, token, req.body)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: status %d: %s", i, w.Code, w.Body.String())
		}
		if len(calls) != i+1 {
			t.Fatalf("request %d: upstream calls = %d", i, len(calls))
		}
		seen := calls[i]
		if seen.path != req.path {
			t.Fatalf("request %d: path = %q, want %q", i, seen.path, req.path)
		}
		if seen.header.Get("Authorization") != "Bearer "+testSourceKey {
			t.Fatalf("request %d: Authorization header missing or wrong", i)
		}
		if seen.header.Get("X-GitHub-Api-Version") != "2022-11-28" || !strings.Contains(seen.header.Get("Accept"), "application/vnd.github+json") {
			t.Fatalf("request %d: GitHub API headers missing: %+v", i, seen.header)
		}
		for _, want := range req.contains {
			if !strings.Contains(seen.query, want) {
				t.Fatalf("request %d: query %q lacks %q", i, seen.query, want)
			}
		}
		if strings.Contains(w.Body.String(), testSourceKey) || strings.Contains(logs.String(), testSourceKey) {
			t.Fatalf("request %d: token leaked into response or logs", i)
		}
		var env SourceAPIResponse
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("request %d: unmarshal envelope: %v", i, err)
		}
		if env.Provider != "github_repo" || env.UpstreamStatus != 200 || !strings.Contains(string(env.Body), "[redacted]") {
			t.Fatalf("request %d: unexpected envelope: %+v body=%s", i, env, string(env.Body))
		}
	}

	// The guest request body cap is the shared source-api cap.
	big := strings.Repeat(" ", sourceAPIMaxRequest+1024) + `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`
	if w := callSourceAPI(h, token, big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized source-api body = %d, want 413", w.Code)
	}
}

func TestGitHubRepoRateLimitBackoffSeparateFromGitHubActions(t *testing.T) {
	logs := captureGatewayLog(t)
	var repoCalls, actionCalls atomic.Int32
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/choir-hip/go-choir/releases":
			if repoCalls.Add(1) == 1 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(now.Add(120*time.Second).Unix(), 10))
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"API rate limit exceeded for token `+testSourceKey+`"}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[]`)
		case "/repos/choir-hip/go-choir/actions/workflows/ci.yml/runs":
			actionCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"total_count":0,"workflow_runs":[]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	h, gwTok := sourceTestHandler(t, srv.URL, []string{"github_repo", "github_actions"}, nil)
	h.sourceAPI.now = func() time.Time { return now }

	w1 := callSourceAPI(h, gwTok, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("first call status %d: %s", w1.Code, w1.Body.String())
	}
	if strings.Contains(w1.Body.String(), testSourceKey) || strings.Contains(w1.Body.String(), "API rate limit exceeded") || strings.Contains(logs.String(), testSourceKey) {
		t.Fatalf("github_repo rate-limit body or token leaked: %s", w1.Body.String())
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.UpstreamStatus != 403 || env.RetryAfterSeconds != 120 {
		t.Fatalf("unexpected rate-limit envelope: %+v", env)
	}

	// During github_repo backoff, github_repo is refused locally...
	w2 := callSourceAPI(h, gwTok, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`)
	if w2.Code != http.StatusTooManyRequests || w2.Header().Get("Retry-After") == "" {
		t.Fatalf("during github_repo backoff = %d %q, want 429 + Retry-After", w2.Code, w2.Header().Get("Retry-After"))
	}
	if repoCalls.Load() != 1 {
		t.Fatalf("github_repo upstream called %d times during backoff", repoCalls.Load())
	}
	// ...while github_actions has its own independent backoff and still works.
	w3 := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w3.Code != http.StatusOK || actionCalls.Load() != 1 {
		t.Fatalf("github_actions blocked by github_repo backoff: %d calls=%d %s", w3.Code, actionCalls.Load(), w3.Body.String())
	}
	now = now.Add(121 * time.Second)
	w4 := callSourceAPI(h, gwTok, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`)
	if w4.Code != http.StatusOK || repoCalls.Load() != 2 {
		t.Fatalf("after backoff = %d calls=%d %s", w4.Code, repoCalls.Load(), w4.Body.String())
	}

	// 429 without Retry-After or X-RateLimit-Reset uses GitHub's 60s guidance.
	now2 := time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)
	srv2, _ := newSourceUpstream(t, http.StatusTooManyRequests, `{"message":"secondary rate limit"}`)
	h2, gwTok2 := sourceTestHandler(t, srv2.URL, []string{"github_repo"}, nil)
	h2.sourceAPI.now = func() time.Time { return now2 }
	w := callSourceAPI(h2, gwTok2, `{"provider":"github_repo","endpoint":"pulls","params":{"repo":"choir-hip/go-choir"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("429 fallback status = %d, want 200", w.Code)
	}
	var env2 SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env2.UpstreamStatus != http.StatusTooManyRequests || env2.RetryAfterSeconds != 60 {
		t.Fatalf("unexpected 60s fallback envelope: %+v", env2)
	}
}

func TestGitHubRepoRequiresDedicatedTokenRedirectRefusedAndCaps(t *testing.T) {
	// Missing key: 503 and zero upstream calls.
	srv, seen := newSourceUpstream(t, 200, `[]`)
	h, gwTok := sourceTestHandler(t, srv.URL, nil, nil)
	if w := callSourceAPI(h, gwTok, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing key status = %d, want 503", w.Code)
	}
	if seen.calls.Load() != 0 {
		t.Fatalf("upstream called without key")
	}

	// No fallback to GITHUB_ACTIONS_TOKEN or broad GITHUB_TOKEN.
	t.Setenv(EnvGitHubRepoToken, "")
	t.Setenv(EnvGitHubActionsToken, "ghp_actions000000000000000000000000000000")
	t.Setenv("GITHUB_TOKEN", "ghp_broad00000000000000000000000000000000")
	c1 := NewSourceAPIClientFromEnv()
	if c1.keys["github_repo"] != "" {
		t.Fatalf("github_repo fell back to another GitHub token: %q", c1.keys["github_repo"][:4])
	}
	if s := c1.Status(); !strings.Contains(s, "github_repo: no key") {
		t.Fatalf("Status missing github_repo: no key: %q", s)
	}
	const dedicated = "ghp_repodedicated000000000000000000000000"
	t.Setenv(EnvGitHubRepoToken, dedicated)
	c2 := NewSourceAPIClientFromEnv()
	if c2.keys["github_repo"] != dedicated {
		t.Fatalf("GITHUB_REPO_TOKEN not loaded")
	}
	if s := c2.Status(); strings.Contains(s, dedicated) || !strings.Contains(s, "github_repo: key loaded, 5000 a day") {
		t.Fatalf("unexpected Status(): %q", strings.ReplaceAll(s, dedicated, "[redacted]"))
	}
	if c2.http.Timeout != sourceAPITimeout {
		t.Fatalf("github_repo client timeout = %s, want %s", c2.http.Timeout, sourceAPITimeout)
	}

	// Redirect refused: nothing is followed and the token is never forwarded.
	logs := captureGatewayLog(t)
	var evilHit atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit.Add(1)
		_, _ = io.WriteString(w, "stolen")
	}))
	t.Cleanup(evil.Close)
	autoFollow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", evil.URL+"/steal")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(autoFollow.Close)
	hRedir, tokRedir := sourceTestHandler(t, autoFollow.URL, []string{"github_repo"}, nil)
	wRedir := callSourceAPI(hRedir, tokRedir, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`)
	if wRedir.Code != http.StatusOK {
		t.Fatalf("redirect status = %d, want 200 envelope", wRedir.Code)
	}
	var redirEnv SourceAPIResponse
	if err := json.Unmarshal(wRedir.Body.Bytes(), &redirEnv); err != nil {
		t.Fatalf("unmarshal redirect envelope: %v", err)
	}
	if redirEnv.UpstreamStatus != http.StatusFound || redirEnv.Error == "" || len(redirEnv.Body) != 0 {
		t.Fatalf("unexpected redirect envelope: %+v", redirEnv)
	}
	if evilHit.Load() != 0 {
		t.Fatalf("github_repo followed a redirect and contacted %d external host(s)", evilHit.Load())
	}
	if strings.Contains(wRedir.Body.String(), testSourceKey) || strings.Contains(logs.String(), testSourceKey) {
		t.Fatalf("token leaked through redirect refusal")
	}

	// Oversized response bounded at sourceAPIMaxBody.
	big := `{"x":"` + strings.Repeat("a", sourceAPIMaxBody+2048) + `"}`
	srvBig, _ := newSourceUpstream(t, 200, big)
	hBig, tokBig := sourceTestHandler(t, srvBig.URL, []string{"github_repo"}, nil)
	wBig := callSourceAPI(hBig, tokBig, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`)
	if wBig.Code != http.StatusOK {
		t.Fatalf("big response status = %d", wBig.Code)
	}
	var bigEnv SourceAPIResponse
	if err := json.Unmarshal(wBig.Body.Bytes(), &bigEnv); err != nil {
		t.Fatalf("unmarshal big envelope: %v", err)
	}
	if !bigEnv.Truncated || len(bigEnv.Text) > sourceAPIMaxBody || len(bigEnv.Body) != 0 {
		t.Fatalf("expected bounded truncation, got truncated=%v text=%d body=%d", bigEnv.Truncated, len(bigEnv.Text), len(bigEnv.Body))
	}

	// Upstream timeout returns 502 without leaking the token.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(slow.Close)
	hSlow, tokSlow := sourceTestHandler(t, slow.URL, []string{"github_repo"}, nil)
	hSlow.sourceAPI.http.Timeout = 50 * time.Millisecond
	wSlow := callSourceAPI(hSlow, tokSlow, `{"provider":"github_repo","endpoint":"releases","params":{"repo":"choir-hip/go-choir"}}`)
	if wSlow.Code != http.StatusBadGateway {
		t.Fatalf("timeout status = %d, want 502", wSlow.Code)
	}
	if strings.Contains(wSlow.Body.String(), testSourceKey) || strings.Contains(logs.String(), testSourceKey) {
		t.Fatalf("token leaked through timeout error")
	}
}
