package proxy

// Station BV2: the builder queue's two key scopes, service:jobs (submitters)
// and service:builder (the runner), each with its own exact route table, on
// the pattern of K1's operator:podcasts. Ways it could fail, written before
// the code:
//
//	P1 service:jobs does not pass its five method-and-path pairs, or
//	   service:builder its three (TestJobsScopesPassTheirOwnTables)
//	P2 either scope passes a route of the other's table, another method, a
//	   trailing-slash or dotted spelling, the podcast operator routes, another
//	   operator route or a generic /api route
//	   (TestJobsScopesRefuseEverythingElse)
//	P3 the roster stops applying, or a computer-bound key is accepted
//	   (TestJobsRoutesStillNeedTheRoster, TestJobsRoutesRefuseAComputerBoundKey)
//	P4 a roster key holding only the broad runtime scopes reaches the builder
//	   routes (the runner's three are the builder scope's alone), or the
//	   operator:podcasts key reaches either table
//	   (TestBuilderRoutesNeedTheBuilderScope)
//	P5 an unauthenticated call reaches corpusd (TestJobsRoutesNeedAuth)
//	P6 the proxy forwards what the caller wrote instead of its own account id
//	   as the submitter, forwards a parameter outside id, limit and exit_code,
//	   or loses the lease header (TestJobsProxyForwardsOnlyWhatItShould)
//	P8 a roster key holding only the broad runtime scopes submits, or an exit
//	   code outside int32 reaches corpusd (TestBuilderRoutesNeedTheBuilderScope,
//	   TestJobsProxyForwardsOnlyWhatItShould)
//	P7 either scope is missing from the auth service's validScopes
//	   (TestJobsScopesAreIssuable)

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

var jobsOnly = []string{"service:jobs"}
var builderOnly = []string{"service:builder"}

// The test's own statement of each table, spelled out and not read from the
// proxy.
var jobsKeySet = []struct{ method, path string }{
	{http.MethodPost, "/api/platform/operator/jobs"},
	{http.MethodGet, "/api/platform/operator/jobs?limit=5"},
	{http.MethodGet, "/api/platform/operator/job?id=0123456789abcdef0123456789abcdef"},
	{http.MethodPost, "/api/platform/operator/job?id=0123456789abcdef0123456789abcdef"},
	{http.MethodGet, "/api/platform/operator/job/log?id=0123456789abcdef0123456789abcdef"},
}
var builderKeySet = []struct{ method, path string }{
	{http.MethodPost, "/api/platform/operator/builder/claim"},
	{http.MethodPost, "/api/platform/operator/builder/heartbeat?id=0123456789abcdef0123456789abcdef"},
	{http.MethodPost, "/api/platform/operator/builder/result?id=0123456789abcdef0123456789abcdef&exit_code=0"},
}

func TestJobsScopesPassTheirOwnTables(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: jobsOnly})
	for _, rt := range jobsKeySet {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusOK || hits != 1 {
			t.Fatalf("service:jobs %s %s = %d with %d backend calls, want 200 and 1", rt.method, rt.path, code, hits)
		}
	}
	e = newPodcastKeyEnv(t, scopedKeys{scopes: builderOnly})
	for _, rt := range builderKeySet {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusOK || hits != 1 {
			t.Fatalf("service:builder %s %s = %d with %d backend calls, want 200 and 1", rt.method, rt.path, code, hits)
		}
	}
}

func TestJobsScopesRefuseEverythingElse(t *testing.T) {
	near := []struct{ method, path string }{
		{http.MethodPut, "/api/platform/operator/jobs"},
		{http.MethodDelete, "/api/platform/operator/jobs"},
		{http.MethodGet, "/api/platform/operator/jobs/"},
		{http.MethodGet, "/api/platform/operator/jobs/x"},
		{http.MethodPost, "/api/platform/operator/job/log"},
		{http.MethodPut, "/api/platform/operator/job"},
		{http.MethodGet, "/api/platform/operator/job/"},
		{http.MethodGet, "/api/platform/operator/job/../capacity"},
		{http.MethodGet, "/api/platform/operator/builder/claim"},
		{http.MethodPut, "/api/platform/operator/builder/result"},
		{http.MethodPost, "/api/platform/operator/builder/claim/"},
		{http.MethodPost, "/api/platform/operator/builder/log"},
		{http.MethodPost, "/api/platform/operator/builder/bundle"},
		{http.MethodGet, "/api/platform/operator/builder"},
		{http.MethodGet, "/api/platform/operator/podcasts/episodes"},
		{http.MethodPost, "/api/platform/operator/podcasts/episodes"},
		{http.MethodPut, "/api/platform/operator/podcasts/clips"},
		{http.MethodGet, "/api/platform/podcast-transcript?feed=a&guid=g"},
		{http.MethodPost, platformOperatorYankPath},
		{http.MethodGet, platformOperatorCapacityPath},
		{http.MethodGet, platformOperatorComputersPath},
		{http.MethodPost, takesYankPath},
		{http.MethodGet, "/api/runs"},
		{http.MethodPost, "/api/runs"},
		{http.MethodGet, "/api/precommit/claims"},
		{http.MethodPut, "/api/base/files"},
		{http.MethodGet, "/api/texture/documents"},
	}
	cross := map[string][]struct{ method, path string }{"service:jobs": builderKeySet, "service:builder": jobsKeySet}
	for scope, other := range cross {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: []string{scope}})
		for _, rt := range append(append([]struct{ method, path string }{}, near...), other...) {
			if scope == "service:jobs" && isInTable(rt, jobsKeySet) || scope == "service:builder" && isInTable(rt, builderKeySet) {
				continue
			}
			if code, hits := e.call(rt.method, rt.path, true); !isRefusal(code) || hits != 0 {
				t.Fatalf("%s %s %s = %d with %d backend calls, want a refusal and none", scope, rt.method, rt.path, code, hits)
			}
		}
	}
	// And the podcast worker's key reaches neither table.
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	for _, rt := range append(append([]struct{ method, path string }{}, jobsKeySet...), builderKeySet...) {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
			t.Fatalf("operator:podcasts %s %s = %d with %d backend calls, want 403 and none", rt.method, rt.path, code, hits)
		}
	}
}

func isInTable(rt struct{ method, path string }, table []struct{ method, path string }) bool {
	p := strings.SplitN(rt.path, "?", 2)[0]
	for _, t := range table {
		if t.method == rt.method && strings.SplitN(t.path, "?", 2)[0] == p {
			return true
		}
	}
	return false
}

func TestJobsRoutesStillNeedTheRoster(t *testing.T) {
	for scope, table := range map[string][]struct{ method, path string }{"service:jobs": jobsKeySet, "service:builder": builderKeySet} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: []string{scope}})
		e.operator = false
		for _, rt := range table {
			if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
				t.Fatalf("%s %s %s, account off the roster = %d with %d backend calls, want 403 and none", scope, rt.method, rt.path, code, hits)
			}
		}
	}
}

func TestJobsRoutesRefuseAComputerBoundKey(t *testing.T) {
	for scope, table := range map[string][]struct{ method, path string }{"service:jobs": jobsKeySet, "service:builder": builderKeySet} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: []string{scope}, computerID: "computer-1"})
		for _, rt := range table {
			if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
				t.Fatalf("%s %s %s with a bound key = %d with %d backend calls, want 403 and none", scope, rt.method, rt.path, code, hits)
			}
		}
	}
}

func TestBuilderRoutesNeedTheBuilderScope(t *testing.T) {
	for _, scopes := range [][]string{{"read:runtime", "write:runtime"}, jobsOnly, podcastOnly} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: scopes})
		for _, rt := range builderKeySet {
			if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
				t.Fatalf("%v %s %s = %d with %d backend calls, want 403 and none", scopes, rt.method, rt.path, code, hits)
			}
		}
	}
	// A roster key with only the broad scopes does not submit: the queue's
	// own scope (or the owner's session) is what makes a submitter.
	e := newPodcastKeyEnv(t, scopedKeys{scopes: []string{"read:runtime", "write:runtime"}})
	for _, rt := range jobsKeySet {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
			t.Fatalf("broad scopes %s %s = %d with %d, want 403 and none", rt.method, rt.path, code, hits)
		}
	}
	// The default key sets hold service:jobs, so the owner's agents submit.
	e = newPodcastKeyEnv(t, scopedKeys{scopes: append([]string{"read:runtime", "write:runtime"}, jobsOnly...)})
	for _, rt := range jobsKeySet {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusOK || hits != 1 {
			t.Fatalf("broad scopes with service:jobs %s %s = %d with %d, want 200 and 1", rt.method, rt.path, code, hits)
		}
	}
	// The builder's key does not submit or read jobs.
	e = newPodcastKeyEnv(t, scopedKeys{scopes: builderOnly})
	for _, rt := range jobsKeySet {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
			t.Fatalf("service:builder on the jobs table %s %s = %d with %d, want 403 and none", rt.method, rt.path, code, hits)
		}
	}
}

func TestJobsRoutesNeedAuth(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: jobsOnly})
	for _, rt := range append(append([]struct{ method, path string }{}, jobsKeySet...), builderKeySet...) {
		if code, hits := e.call(rt.method, rt.path, false); code != http.StatusUnauthorized || hits != 0 {
			t.Fatalf("no credential %s %s = %d with %d backend calls, want 401 and none", rt.method, rt.path, code, hits)
		}
	}
}

// recordingEnv is an env whose corpusd keeps the requests it saw.
func TestJobsProxyForwardsOnlyWhatItShould(t *testing.T) {
	var mu sync.Mutex
	var seen []*http.Request
	var bodies []string
	e := newPodcastKeyEnv(t, scopedKeys{scopes: []string{"service:jobs"}})
	// Swap in a recording corpusd by pointing the handler at it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != platform.PlatformOperatorCheckRoute {
			mu.Lock()
			seen = append(seen, r)
			bodies = append(bodies, string(b))
			mu.Unlock()
		}
		if r.URL.Path == platform.PlatformOperatorCheckRoute {
			_, _ = w.Write([]byte(`{"operator":true}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/job/log") {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("log text\n"))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	e.h.cfg.CorpusdURL = srv.URL

	send := func(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.h.HandleAPI(w, req)
		return w
	}
	w := send(http.MethodPost, "/api/platform/operator/jobs", `{"lane":"bv2"}`, map[string]string{"X-Choir-Submitter": "forged", "X-Authenticated-User": "forged"})
	if w.Code != 200 {
		t.Fatalf("submit = %d %s", w.Code, w.Body)
	}
	last := seen[len(seen)-1]
	if last.Header.Get("X-Choir-Submitter") != "user-real" {
		t.Fatalf("submitter forwarded as %q, want the key's account", last.Header.Get("X-Choir-Submitter"))
	}
	if bodies[len(bodies)-1] != `{"lane":"bv2"}` {
		t.Fatalf("body = %q", bodies[len(bodies)-1])
	}
	send(http.MethodGet, "/api/platform/operator/job?id=0123456789abcdef0123456789abcdef&evil=1&exit_code=9", "", nil)
	if q := seen[len(seen)-1].URL.RawQuery; q != "id=0123456789abcdef0123456789abcdef" {
		t.Fatalf("query forwarded = %q, want only id", q)
	}
	w = send(http.MethodGet, "/api/platform/operator/job/log?id=0123456789abcdef0123456789abcdef", "", nil)
	if w.Code != 200 || w.Body.String() != "log text\n" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("log = %d %q %s", w.Code, w.Body, w.Header().Get("Content-Type"))
	}
	// A malformed id never reaches corpusd.
	n := len(seen)
	if w := send(http.MethodGet, "/api/platform/operator/job?id=../../x", "", nil); w.Code != http.StatusBadRequest || len(seen) != n {
		t.Fatalf("malformed id = %d, forwarded %d calls", w.Code, len(seen)-n)
	}

	// The builder's side: the lease header and exit code go through.
	e.h.apiKeyValidator = scopedKeys{scopes: builderOnly}
	w = send(http.MethodPost, "/api/platform/operator/builder/result?id=0123456789abcdef0123456789abcdef&exit_code=7&x=1", "the log", map[string]string{"X-Choir-Lease": "abc123"})
	if w.Code != 200 {
		t.Fatalf("result = %d %s", w.Code, w.Body)
	}
	last = seen[len(seen)-1]
	if last.Header.Get("X-Choir-Lease") != "abc123" || last.URL.Query().Get("exit_code") != "7" || last.URL.Query().Get("x") != "" || bodies[len(bodies)-1] != "the log" {
		t.Fatalf("result forwarded as %v %q %q", last.Header, last.URL.RawQuery, bodies[len(bodies)-1])
	}
	for _, bad := range []string{"2147483648", "-2147483649", "x", "", "99999999999999999999"} {
		n := len(seen)
		if w := send(http.MethodPost, "/api/platform/operator/builder/result?id=0123456789abcdef0123456789abcdef&exit_code="+bad, "x", map[string]string{"X-Choir-Lease": "abc123"}); w.Code != http.StatusBadRequest || len(seen) != n {
			t.Fatalf("exit_code %q = %d, forwarded %d calls, want 400 and none", bad, w.Code, len(seen)-n)
		}
	}
	if w := send(http.MethodPost, "/api/platform/operator/builder/result?id=0123456789abcdef0123456789abcdef&exit_code=7", "x", map[string]string{"X-Choir-Lease": "bad lease!"}); w.Code != http.StatusBadRequest {
		t.Fatalf("a malformed lease = %d, want 400", w.Code)
	}
}

func TestJobsScopesAreIssuable(t *testing.T) {
	for _, s := range []string{auth.JobsScope, auth.BuilderScope} {
		if !auth.ValidScope(s) {
			t.Fatalf("%s is not in the auth service's validScopes", s)
		}
	}
	if auth.JobsScope != "service:jobs" || auth.BuilderScope != "service:builder" {
		t.Fatalf("scope names changed: %q %q", auth.JobsScope, auth.BuilderScope)
	}
}
