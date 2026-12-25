package proxy

// Podcast clips at the proxy (docs/design/podcast-clips-2026-11-15.md 4.1 and
// 4.3). Ways it can fail, written first:
//   - the public clips route asks for a sign-in, or forwards a query corpusd
//     did not get from the allowed parameters, or a stranger's thousand
//     routes reach corpusd;
//   - an operator write route answers an anonymous caller, or a signed-in
//     account that is not on the platform operator roster, or reaches
//     corpusd before the roster said yes;
//   - the episode listing forwards parameters other than need, since, limit
//     and scope=featured, the feeds listing forwards parameters other than
//     numeric limit/offset, or a malformed feeds page reaches corpusd;
//   - a method the route does not take reaches corpusd.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

func TestPublicPodcastClipsRouteNeedsNoSignInAndForwardsOnlyItsQuery(t *testing.T) {
	var mu sync.Mutex
	var got []string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" internal="+r.Header.Get("X-Internal-Caller"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"clips":[]}`))
	}))
	defer corpusd.Close()
	autoputer := httptest.NewServer(http.NewServeMux())
	defer autoputer.Close()
	h, _ := opinionTestHandler(t, autoputer.URL, corpusd.URL)

	req := httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/podcast-clips?route=/a&route=/b&limit=7&secret=1", nil)
	w := httptest.NewRecorder()
	h.HandleAPI(w, req)
	if w.Code != http.StatusOK || w.Body.String() != `{"clips":[]}` {
		t.Fatalf("anonymous read = %d %s", w.Code, w.Body)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=60") {
		t.Fatalf("Cache-Control = %q", cc)
	}
	mu.Lock()
	call := got[0]
	mu.Unlock()
	q := url.Values{"route": {"/a", "/b"}, "limit": {"7"}}.Encode()
	if call != "GET "+platform.PodcastClipsPath+"?"+q+" internal=true" {
		t.Fatalf("corpusd saw %q", call)
	}

	many := url.Values{}
	for i := 0; i < podcastPublicMaxRoutes+1; i++ {
		many.Add("route", fmt.Sprintf("/r%d", i))
	}
	w = httptest.NewRecorder()
	h.HandleAPI(w, httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/podcast-clips?"+many.Encode(), nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("too many routes = %d", w.Code)
	}
	w = httptest.NewRecorder()
	h.HandleAPI(w, httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/podcast-clips?limit=x", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad limit = %d", w.Code)
	}
	w = httptest.NewRecorder()
	h.HandleAPI(w, httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/podcast-clips", strings.NewReader("{}")))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d", w.Code)
	}
	mu.Lock()
	n := len(got)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("corpusd got %d calls, want 1", n)
	}
}

func TestOperatorPodcastRoutesPassTheRosterGate(t *testing.T) {
	var mu sync.Mutex
	var podcastCalls []string
	var bodies []string
	operator := false
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == platform.PlatformOperatorCheckRoute {
			_, _ = fmt.Fprintf(w, `{"operator":%v}`, operator)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		podcastCalls = append(podcastCalls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		bodies = append(bodies, string(raw))
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer corpusd.Close()
	autoputer := httptest.NewServer(http.NewServeMux())
	defer autoputer.Close()
	h, _ := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	h.SetAPIKeyValidator(ownerActsAPIKeys{})

	call := func(method, path, body string, key bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(body))
		if key {
			req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		}
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		return w
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(podcastCalls)
	}
	routes := []struct{ method, path string }{
		{http.MethodPost, "/api/platform/operator/podcasts/episodes"},
		{http.MethodGet, "/api/platform/operator/podcasts/episodes"},
		{http.MethodPut, "/api/platform/operator/podcasts/transcripts"},
		{http.MethodPut, "/api/platform/operator/podcasts/clips"},
		{http.MethodPost, "/api/platform/operator/podcasts/clips/prune"},
		{http.MethodPost, "/api/platform/operator/podcasts/passage-hints"},
		{http.MethodGet, "/api/platform/operator/podcasts/feeds"},
		{http.MethodPut, "/api/platform/operator/podcasts/feeds/listed"},
	}
	for _, rt := range routes {
		if w := call(rt.method, rt.path, `{}`, false); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s = %d", rt.method, rt.path, w.Code)
		}
		if w := call(rt.method, rt.path, `{}`, true); w.Code != http.StatusForbidden {
			t.Fatalf("a key whose account is not an operator, %s %s = %d %s", rt.method, rt.path, w.Code, w.Body)
		}
	}
	if count() != 0 {
		t.Fatalf("corpusd's podcast routes were reached %d times before the roster said yes", count())
	}

	mu.Lock()
	operator = true
	mu.Unlock()
	if w := call(http.MethodPost, "/api/platform/operator/podcasts/episodes", `{"episodes":[]}`, true); w.Code != http.StatusOK {
		t.Fatalf("operator POST episodes = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodGet, "/api/platform/operator/podcasts/episodes?need=transcript&limit=5&since=2026-11-15T00:00:00Z&evil=1", "", true); w.Code != http.StatusOK {
		t.Fatalf("operator GET episodes = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodGet, "/api/platform/operator/podcasts/episodes?need=transcript&limit=50&worker=podcast-worker-b-1234&claim=5&renew=ep-1,ep-2&evil=1", "", true); w.Code != http.StatusOK {
		t.Fatalf("operator GET episodes with worker+claim+renew = %d %s", w.Code, w.Body)
	}
	beforeBadClaim := count()
	for _, badQuery := range []string{
		"need=transcript&worker=bad/id&claim=1",
		"need=transcript&worker=ok&claim=abc",
		"need=transcript&worker=ok&claim=-1",
		"need=transcript&worker=ok&claim=51",
		"need=transcript&worker=ok&renew=bad/id",
		"need=transcript&worker=ok&renew=ep-1,,ep-2",
	} {
		if w := call(http.MethodGet, "/api/platform/operator/podcasts/episodes?"+badQuery, "", true); w.Code != http.StatusBadRequest {
			t.Fatalf("operator GET episodes %s = %d %s, want 400", badQuery, w.Code, w.Body)
		}
	}
	if count() != beforeBadClaim {
		t.Fatalf("invalid worker/claim params reached corpusd (%d calls)", count()-beforeBadClaim)
	}
	if w := call(http.MethodPut, "/api/platform/operator/podcasts/transcripts", `{"episode_id":"x"}`, true); w.Code != http.StatusOK {
		t.Fatalf("operator PUT transcripts = %d", w.Code)
	}
	if w := call(http.MethodPut, "/api/platform/operator/podcasts/clips", `{"clips":[]}`, true); w.Code != http.StatusOK {
		t.Fatalf("operator PUT clips = %d", w.Code)
	}
	if w := call(http.MethodPost, "/api/platform/operator/podcasts/clips/prune", `{"clips":[{"clip_id":"clip-0123456789abcdef01234567","status_code":404}]}`, true); w.Code != http.StatusOK {
		t.Fatalf("operator POST clips/prune = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPost, "/api/platform/operator/podcasts/passage-hints", `{"stories":["/pub/texture/a"]}`, true); w.Code != http.StatusOK {
		t.Fatalf("operator POST passage-hints = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodGet, "/api/platform/operator/podcasts/feeds?need=transcript&evil=1", "", true); w.Code != http.StatusOK {
		t.Fatalf("operator GET feeds = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPut, "/api/platform/operator/podcasts/feeds/listed", `{"feeds":[]}`, true); w.Code != http.StatusOK {
		t.Fatalf("operator PUT feeds/listed = %d", w.Code)
	}
	if w := call(http.MethodGet, "/api/platform/operator/podcasts/episodes?scope=featured&evil=1", "", true); w.Code != http.StatusOK {
		t.Fatalf("operator GET episodes scope=featured = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodGet, "/api/platform/operator/podcasts/episodes?scope=other&evil=1", "", true); w.Code != http.StatusOK {
		t.Fatalf("operator GET episodes scope=other = %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodGet, "/api/platform/operator/podcasts/feeds?limit=500&offset=500&evil=1", "", true); w.Code != http.StatusOK {
		t.Fatalf("operator GET feeds paging = %d %s", w.Code, w.Body)
	}
	beforeInvalid := count()
	for _, query := range []string{"limit=bad", "limit=-1", "offset=bad", "offset=-1"} {
		if w := call(http.MethodGet, "/api/platform/operator/podcasts/feeds?"+query, "", true); w.Code != http.StatusBadRequest {
			t.Fatalf("operator GET feeds %s = %d %s, want 400", query, w.Code, w.Body)
		}
	}
	if count() != beforeInvalid {
		t.Fatalf("invalid feeds paging reached corpusd (%d calls)", count()-beforeInvalid)
	}
	if w := call(http.MethodPost, "/api/platform/operator/podcasts/match", `{"since_hours":72}`, true); w.Code == http.StatusOK {
		t.Fatalf("the match route is not built: operator POST match = %d", w.Code)
	}
	if w := call(http.MethodDelete, "/api/platform/operator/podcasts/clips", ``, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE clips = %d", w.Code)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"POST " + platform.PodcastEpisodesPath + "?",
		"GET " + platform.PodcastEpisodesPath + "?" + url.Values{"need": {"transcript"}, "limit": {"5"}, "since": {"2026-11-15T00:00:00Z"}}.Encode(),
		"GET " + platform.PodcastEpisodesPath + "?" + url.Values{"need": {"transcript"}, "limit": {"50"}, "worker": {"podcast-worker-b-1234"}, "claim": {"5"}, "renew": {"ep-1,ep-2"}}.Encode(),
		"PUT " + platform.PodcastTranscriptsPath + "?",
		"PUT " + platform.PodcastClipsWritePath + "?",
		"POST " + platform.PodcastClipsPrunePath + "?",
		"POST " + platform.PodcastPassageHintsPath + "?",
		"GET " + platform.PodcastOperatorFeedsPath + "?",
		"PUT " + platform.PodcastFeedsListedPath + "?",
		"GET " + platform.PodcastEpisodesPath + "?" + url.Values{"scope": {"featured"}}.Encode(),
		"GET " + platform.PodcastEpisodesPath + "?",
		"GET " + platform.PodcastOperatorFeedsPath + "?" + url.Values{"limit": {"500"}, "offset": {"500"}}.Encode(),
	}
	if strings.Join(podcastCalls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("corpusd saw\n%s\nwant\n%s", strings.Join(podcastCalls, "\n"), strings.Join(want, "\n"))
	}
	if bodies[0] != `{"episodes":[]}` || bodies[3] != `{"episode_id":"x"}` || bodies[5] != `{"clips":[{"clip_id":"clip-0123456789abcdef01234567","status_code":404}]}` || bodies[6] != `{"stories":["/pub/texture/a"]}` {
		t.Fatalf("bodies = %q", bodies)
	}
}

// The public and signed-in podcast reads and account feed reports at the proxy.
// The popular list is public; the transcript and account feed report require a
// sign-in and forward trusted X-Authenticated-User (never client-supplied);
// subpaths under /api/platform/podcast-feeds/ answer 404 and reach neither
// corpusd nor a computer.
func TestPodcastPublicReadRoutesAndAccountFeedReport(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	var seenUsers []string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" body="+string(body))
		seenUsers = append(seenUsers, r.Header.Get("X-Authenticated-User"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer corpusd.Close()
	autoputer := httptest.NewServer(http.NewServeMux())
	defer autoputer.Close()
	h, _ := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	h.SetAPIKeyValidator(ownerActsAPIKeys{})
	call := func(method, path, body string, key bool, extraHeaders ...[2]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(body))
		if key {
			req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		}
		for _, kv := range extraHeaders {
			req.Header.Set(kv[0], kv[1])
		}
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		return w
	}
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		return seen[len(seen)-1]
	}
	lastUser := func() string {
		mu.Lock()
		defer mu.Unlock()
		return seenUsers[len(seenUsers)-1]
	}
	feeds := `{"feeds":[{"feed_url":"https://a.example.test/f.xml","title":"A"}]}`
	// Unsigned POST to /api/platform/podcast-feeds -> 401, no corpusd call.
	if w := call(http.MethodPost, "/api/platform/podcast-feeds", feeds, false, [2]string{"X-Authenticated-User", "spoofed"}); w.Code != http.StatusUnauthorized || len(seen) != 0 {
		t.Fatalf("unsigned feeds report = %d with %d calls, want 401 and 0", w.Code, len(seen))
	}
	// Wrong method -> 405, no corpusd call.
	if w := call(http.MethodGet, "/api/platform/podcast-feeds", "", true); w.Code != http.StatusMethodNotAllowed || len(seen) != 0 {
		t.Fatalf("GET feeds report = %d with %d calls, want 405 and 0", w.Code, len(seen))
	}
	// Subpaths still answer 404, signed in or out, and reach neither corpusd nor a computer.
	for _, signedIn := range []bool{false, true} {
		for _, path := range []string{"/api/platform/podcast-feeds/", "/api/platform/podcast-feeds/x"} {
			if w := call(http.MethodPost, path, feeds, signedIn); w.Code != http.StatusNotFound || len(seen) != 0 {
				t.Fatalf("subpath %s (signed in %v) = %d with %d calls to corpusd, want 404 and none", path, signedIn, w.Code, len(seen))
			}
		}
	}
	// A body above 64 KiB (e.g. 120 KiB, 50 full feeds) is accepted.
	midBody := `{"feeds":[{"feed_url":"https://a.example.test/f.xml","title":"` + strings.Repeat("x", 120<<10) + `"}]}`
	if len(midBody) <= 64<<10 || len(midBody) >= podcastAccountFeedsMaxBody {
		t.Fatalf("120 KiB test body length %d out of expected range", len(midBody))
	}
	if w := call(http.MethodPost, "/api/platform/podcast-feeds", midBody, true); w.Code != http.StatusOK {
		t.Fatalf("120 KiB feeds report = %d %s", w.Code, w.Body)
	}
	if len(seen) != 1 || !strings.Contains(last(), "POST "+platform.PodcastAccountFeedsPath+"? body="+midBody) {
		t.Fatalf("120 KiB feeds report corpusd saw %q (calls=%d)", last(), len(seen))
	}
	// Oversized body (> 256 KiB) rejected before reaching corpusd.
	bigBody := `{"feeds":[{"feed_url":"https://a.example.test/f.xml","title":"` + strings.Repeat("x", podcastAccountFeedsMaxBody) + `"}]}`
	if w := call(http.MethodPost, "/api/platform/podcast-feeds", bigBody, true); w.Code != http.StatusRequestEntityTooLarge || len(seen) != 1 {
		t.Fatalf("oversized feeds report = %d with %d calls, want 413 and no new call", w.Code, len(seen))
	}
	// Signed-in POST forwards body + trusted X-Authenticated-User (spoofed header stripped).
	if w := call(http.MethodPost, "/api/platform/podcast-feeds", feeds, true, [2]string{"X-Authenticated-User", "spoofed"}); w.Code != http.StatusOK {
		t.Fatalf("signed-in feeds report = %d %s", w.Code, w.Body)
	}
	if !strings.Contains(last(), "POST "+platform.PodcastAccountFeedsPath+"? body="+feeds) {
		t.Fatalf("corpusd saw %q", last())
	}
	if u := lastUser(); u != "user-real" {
		t.Fatalf("X-Authenticated-User = %q, want user-real", u)
	}
	if w := call(http.MethodGet, "/api/platform/podcast-popular?limit=5", "", false); w.Code != http.StatusOK || !strings.Contains(last(), "/podcast-popular?limit=5") {
		t.Fatalf("popular: %d %s", w.Code, last())
	}
	n := len(seen)
	if w := call(http.MethodGet, "/api/platform/podcast-transcript?feed=https://a.example.test/f.xml&guid=g", "", false); w.Code != http.StatusUnauthorized || len(seen) != n {
		t.Fatalf("anonymous transcript = %d", w.Code)
	}
	if w := call(http.MethodGet, "/api/platform/podcast-transcript?feed=https://a.example.test/f.xml&guid=g", "", true, [2]string{"X-Authenticated-User", "spoofed"}); w.Code != http.StatusOK || !strings.Contains(last(), "/podcast-transcript?feed=https%3A%2F%2Fa.example.test%2Ff.xml&guid=g") || lastUser() != "user-real" {
		t.Fatalf("signed-in transcript = %d %s user=%q", w.Code, last(), lastUser())
	}
	if w := call(http.MethodGet, "/api/platform/podcast-transcript?feed=x", "", true); w.Code != http.StatusBadRequest {
		t.Fatalf("transcript without a guid = %d", w.Code)
	}
	if w := call(http.MethodGet, "/api/platform/podcast-clips?feed=https://a.example.test/f.xml", "", false); w.Code != http.StatusOK || !strings.Contains(last(), "feed=https%3A%2F%2Fa.example.test%2Ff.xml") {
		t.Fatalf("clips feed filter: %d %s", w.Code, last())
	}
}

// The bounds on one public clips request at the proxy: 60 routes, 60 feeds,
// 512 bytes a route, 2048 bytes a feed, a numeric limit; none reaches corpusd
// when it is broken, and 60 of each does.
func TestPodcastClipsRequestBounds(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"clips":[]}`))
	}))
	defer corpusd.Close()
	autoputer := httptest.NewServer(http.NewServeMux())
	defer autoputer.Close()
	h, _ := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	get := func(q url.Values) int {
		w := httptest.NewRecorder()
		h.HandleAPI(w, httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/podcast-clips?"+q.Encode(), nil))
		return w.Code
	}
	many := func(key string, n int, size int) url.Values {
		q := url.Values{}
		for i := 0; i < n; i++ {
			v := fmt.Sprintf("/%s%d", key, i)
			if size > 0 {
				v = "https://" + strings.Repeat("a", size-len("https://")-len(".example.test/f.xml")) + ".example.test/f.xml"
			}
			q.Add(key, v)
		}
		return q
	}
	if c := get(many("route", podcastPublicMaxRoutes, 0)); c != http.StatusOK {
		t.Fatalf("60 routes = %d", c)
	}
	if c := get(many("feed", podcastPublicMaxRoutes, 0)); c != http.StatusOK {
		t.Fatalf("60 feeds = %d", c)
	}
	before := calls
	for name, q := range map[string]url.Values{
		"61 routes":      many("route", podcastPublicMaxRoutes+1, 0),
		"61 feeds":       many("feed", podcastPublicMaxRoutes+1, 0),
		"a feed of 2049": many("feed", 1, 2049),
		"a route of 513": url.Values{"route": {"/" + strings.Repeat("r", 512)}},
		"a bad limit":    url.Values{"limit": {"lots"}},
	} {
		if c := get(q); c != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, c)
		}
	}
	if calls != before {
		t.Fatalf("a refused request reached corpusd (%d calls)", calls-before)
	}
	if c := get(many("feed", 1, 2048)); c != http.StatusOK {
		t.Fatalf("a feed of 2048 bytes = %d", c)
	}
}
