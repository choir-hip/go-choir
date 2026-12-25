package proxy

// Station K1: the narrow key scope operator:podcasts
// (docs/design/service-vm-worker-slice-2026-12-07.md section 6.4).
//
// Ways it could fail, written before the code:
//   - the scope does not pass one of the worker's routes and methods
//     (GET and POST episodes, PUT transcripts, PUT clips, PUT feeds/listed,
//     and the signed-in transcript read the worker's matcher makes);
//   - it passes one more: another method on those paths, a trailing-slash or
//     dotted spelling, another operator route (yank, capacity, platform
//     computers, take yank), a generic /api/* route, /api/precommit/,
//     /api/base/, /api/texture/, or a route added to the proxy later (the
//     census below reads every "/api/" literal in the package, so a new route
//     is refused by default and a leak fails the test, not a reviewer);
//   - the roster check or the computer binding stops applying to it;
//   - a key that does not hold it behaves differently from before (the
//     reference copy of the old gate, compared over the whole census);
//   - the broad runtime scopes stop passing the podcast routes.

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// scopedKeys is an API key validator whose one key holds exactly these scopes.
type scopedKeys struct {
	scopes     []string
	computerID string
}

func (k scopedKeys) GetAPIKeyByHash(context.Context, string) (*auth.APIKey, error) {
	return &auth.APIKey{ID: "key-podcasts", UserID: "user-real", Scopes: k.scopes, ComputerID: k.computerID}, nil
}
func (scopedKeys) TouchAPIKeyLastUsed(context.Context, string) error { return nil }
func (scopedKeys) GetUserByID(id string) (*auth.User, error) {
	if id != "user-real" {
		return nil, sql.ErrNoRows
	}
	return &auth.User{ID: id, Email: "owner@example.com"}, nil
}

// podcastKeyEnv is a handler over a corpusd, a computer, a vmctl and a maild
// that answer everything, and count what reached each of them (the roster
// question to corpusd is not counted).
type podcastKeyEnv struct {
	h        *Handler
	mu       sync.Mutex
	operator bool
	hits     int // calls to any backend other than the roster question
	corpusd  []string
}

func newPodcastKeyEnv(t *testing.T, key scopedKeys) *podcastKeyEnv {
	t.Helper()
	e := &podcastKeyEnv{operator: true}
	backend := func(isCorpusd bool) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			e.mu.Lock()
			defer e.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if isCorpusd && r.URL.Path == platform.PlatformOperatorCheckRoute {
				_, _ = fmt.Fprintf(w, `{"operator":%v}`, e.operator)
				return
			}
			e.hits++
			if isCorpusd {
				e.corpusd = append(e.corpusd, r.Method+" "+r.URL.RequestURI())
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	corpusd, computer, vmctlSrv, maild := backend(true), backend(false), backend(false), backend(false)
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0", ComputerURL: computer.URL,
		AuthPublicKeyPath: "/unused/in/test", CorpusdURL: corpusd.URL, VmctlURL: vmctlSrv.URL,
		VmctlTimeout: 5 * time.Second, MaildURL: maild.URL}, pub)
	if err != nil {
		t.Fatal(err)
	}
	e.h = h
	e.h.SetAPIKeyValidator(key)
	return e
}

func (e *podcastKeyEnv) reached() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hits
}

// call sends one request, with the key or without, and returns the status and
// how many backend calls it caused.
func (e *podcastKeyEnv) call(method, path string, withKey bool) (int, int) {
	before := e.reached()
	req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(`{}`))
	if withKey {
		req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
	}
	w := httptest.NewRecorder()
	e.h.HandleAPI(w, req)
	return w.Code, e.reached() - before
}

// workerRoutes is what the transcription worker calls with its key (read from
// internal/podcastworker in the podcast-service lane): the operator routes of
// podcastOperatorRoutes and the signed-in transcript read.
var workerRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/platform/operator/podcasts/episodes?need=transcript&limit=5"},
	{http.MethodPost, "/api/platform/operator/podcasts/episodes"},
	{http.MethodPut, "/api/platform/operator/podcasts/transcripts"},
	{http.MethodPut, "/api/platform/operator/podcasts/clips"},
	{http.MethodGet, "/api/platform/operator/podcasts/feeds"},
	{http.MethodPut, "/api/platform/operator/podcasts/feeds/listed"},
	{http.MethodPost, "/api/platform/operator/podcasts/clips/prune"},
	{http.MethodPost, "/api/platform/operator/podcasts/passage-hints"},
	{http.MethodGet, "/api/platform/podcast-transcript?feed=https://a.example.test/f.xml&guid=g"},
}

var podcastOnly = []string{"operator:podcasts"}

// workerKeySet is the test's own statement of what the worker's key may call,
// spelled out here and not read from the proxy: editing the proxy's list or
// table without editing this one fails a test.
var workerKeySet = map[string]bool{
	"GET /api/platform/operator/podcasts/episodes":       true,
	"POST /api/platform/operator/podcasts/episodes":      true,
	"PUT /api/platform/operator/podcasts/transcripts":    true,
	"PUT /api/platform/operator/podcasts/clips":          true,
	"GET /api/platform/operator/podcasts/feeds":          true,
	"PUT /api/platform/operator/podcasts/feeds/listed":   true,
	"POST /api/platform/operator/podcasts/clips/prune":   true,
	"POST /api/platform/operator/podcasts/passage-hints": true,
	"GET /api/platform/podcast-transcript":               true,
}

// refusedOperatorPodcastRoutes is where a route added to podcastOperatorRoutes
// is recorded as decided NOT for the worker's key. Empty today.
var refusedOperatorPodcastRoutes = map[string]bool{}

func workerAdmits(method, path string) bool { return workerKeySet[method+" "+path] }

// A route added to the operator table without a decision here fails this test;
// and the frozen list the gate reads must equal the decision, both ways. So a
// later operator podcast route is refused to the scope by default.
func TestPodcastWorkerKeyListCoversTheOperatorTableByDecision(t *testing.T) {
	for path, methods := range podcastOperatorRoutes {
		for method := range methods {
			k := method + " " + path
			if !workerKeySet[k] && !refusedOperatorPodcastRoutes[k] {
				t.Fatalf("%s is in podcastOperatorRoutes and nobody decided whether the worker's key may call it: add it to workerKeySet and podcastWorkerKeyRoutes, or to refusedOperatorPodcastRoutes", k)
			}
			if refusedOperatorPodcastRoutes[k] && podcastWorkerKeyRoutes[k] {
				t.Fatalf("%s is decided refused but the gate admits it", k)
			}
		}
	}
	if len(podcastWorkerKeyRoutes) != len(workerKeySet) {
		t.Fatalf("the gate's frozen list has %d entries, the decision %d", len(podcastWorkerKeyRoutes), len(workerKeySet))
	}
	for k := range workerKeySet {
		if !podcastWorkerKeyRoutes[k] {
			t.Fatalf("%s is decided for the worker but the gate does not admit it", k)
		}
	}
}

// K1-1: the scope passes exactly the worker's routes (and the roster still
// decides first).
func TestOperatorPodcastsScopePassesTheWorkersRoutes(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	for _, rt := range workerRoutes {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusOK || hits != 1 {
			t.Fatalf("%s %s with only operator:podcasts = %d with %d backend calls, want 200 and 1", rt.method, rt.path, code, hits)
		}
	}
}

// K1-2: the roster check stays: an account that is not an operator is refused
// on every operator route even with the scope. (The transcript read is a
// signed-in route with no roster, as it is today.)
func TestOperatorPodcastsScopeStillNeedsTheRoster(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	e.operator = false
	for _, rt := range workerRoutes[:7] {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
			t.Fatalf("%s %s, account off the roster = %d with %d backend calls, want 403 and none", rt.method, rt.path, code, hits)
		}
	}
}

// K1-3: a computer-bound key is refused on the operator routes whatever it
// holds (the existing rule).
func TestOperatorPodcastsScopeOnAComputerBoundKeyIsRefused(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly, computerID: "computer-1"})
	for _, rt := range workerRoutes[:7] {
		if code, hits := e.call(rt.method, rt.path, true); code != http.StatusForbidden || hits != 0 {
			t.Fatalf("%s %s with a bound key = %d with %d backend calls, want 403 and none", rt.method, rt.path, code, hits)
		}
	}
}

// isRefusal is an explicit refusal status: not "anything but 200".
func isRefusal(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusNotFound || code == http.StatusMethodNotAllowed
}

// K1-4: a method or a spelling the table does not name is refused with the
// scope, and still answers as before with the broad scope.
func TestOperatorPodcastsScopeRefusesOtherMethodsAndSpellings(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	for _, rt := range []struct{ method, path string }{
		{http.MethodPut, "/api/platform/operator/podcasts/episodes"},
		{http.MethodGet, "/api/platform/operator/podcasts/transcripts"},
		{http.MethodGet, "/api/platform/operator/podcasts/clips"},
		{http.MethodPost, "/api/platform/operator/podcasts/clips"},
		{http.MethodGet, "/api/platform/operator/podcasts/clips/prune"},
		{http.MethodGet, "/api/platform/operator/podcasts/passage-hints"},
		{http.MethodPut, "/api/platform/operator/podcasts/passage-hints"},
		{http.MethodDelete, "/api/platform/operator/podcasts/passage-hints"},
		{http.MethodPost, "/api/platform/operator/podcasts/passage-hints/"},
		{http.MethodDelete, "/api/platform/operator/podcasts/clips"},
		{http.MethodHead, "/api/platform/operator/podcasts/episodes"},
		{http.MethodGet, "/api/platform/operator/podcasts/episodes/"},
		{http.MethodPut, "/api/platform/operator/podcasts/clips/"},
		{http.MethodPut, "/api/platform/operator/podcasts/feeds"},
		{http.MethodPost, "/api/platform/operator/podcasts/feeds"},
		{http.MethodGet, "/api/platform/operator/podcasts/feeds/"},
		{http.MethodPost, "/api/platform/podcast-feeds"},
		{http.MethodPut, "/api/platform/operator/podcasts/feeds/listed/x"},
		{http.MethodPost, "/api/platform/operator/podcasts/match"},
		{http.MethodGet, "/api/platform/operator/podcasts/../capacity"},
		{http.MethodPost, "/api/platform/podcast-transcript?feed=a&guid=g"},
		{http.MethodGet, "/api/platform/podcast-transcript/"},
	} {
		if code, hits := e.call(rt.method, rt.path, true); !isRefusal(code) || hits != 0 {
			t.Fatalf("%s %s with only operator:podcasts = %d with %d backend calls, want 401, 403, 404 or 405 and none", rt.method, rt.path, code, hits)
		}
	}
}

// K1-5: the other operator routes refuse a key holding only the scope, and
// the refusal is the scope gate's, before the roster is asked.
func TestOperatorPodcastsScopeIsRefusedOnTheOtherOperatorRoutes(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, platformOperatorYankPath},
		{http.MethodGet, platformOperatorCapacityPath},
		{http.MethodGet, platformOperatorComputersPath},
		{http.MethodPost, platformOperatorComputersPath + "/computer-1/restart"},
		{http.MethodPost, takesYankPath},
		{http.MethodGet, "/api/runs"},
		{http.MethodPost, "/api/runs"},
		{http.MethodGet, "/api/precommit/claims"},
		{http.MethodPost, "/api/precommit/claims"},
		{http.MethodGet, "/api/base/files"},
		{http.MethodPut, "/api/base/files"},
		{http.MethodGet, "/api/texture/documents"},
		{http.MethodPost, "/api/texture/documents"},
	} {
		code, hits := e.call(rt.method, rt.path, true)
		if code != http.StatusForbidden || hits != 0 {
			t.Fatalf("%s %s with only operator:podcasts = %d with %d backend calls, want 403 and none", rt.method, rt.path, code, hits)
		}
	}
}

// K1-6: the broad scopes still pass the podcast routes, and still obey the
// method rule (write for a PUT, read for a GET).
func TestBroadRuntimeScopesStillPassThePodcastRoutes(t *testing.T) {
	for _, scopes := range [][]string{
		{"read:runtime", "write:runtime"},
		{"admin"},
		{"read:runtime", "write:runtime", "operator:podcasts"},
	} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: scopes})
		for _, rt := range workerRoutes {
			if code, hits := e.call(rt.method, rt.path, true); code != http.StatusOK || hits != 1 {
				t.Fatalf("scopes %v: %s %s = %d with %d backend calls, want 200 and 1", scopes, rt.method, rt.path, code, hits)
			}
		}
	}
	// A key that holds only one half of the broad pair is refused where it
	// was refused before.
	e := newPodcastKeyEnv(t, scopedKeys{scopes: []string{"write:runtime"}})
	if code, hits := e.call(http.MethodGet, "/api/platform/operator/podcasts/episodes", true); code != http.StatusForbidden || hits != 0 {
		t.Fatalf("write:runtime GET episodes = %d with %d calls, want 403", code, hits)
	}
	e = newPodcastKeyEnv(t, scopedKeys{scopes: []string{"read:runtime"}})
	if code, hits := e.call(http.MethodPut, "/api/platform/operator/podcasts/clips", true); code != http.StatusForbidden || hits != 0 {
		t.Fatalf("read:runtime PUT clips = %d with %d calls, want 403", code, hits)
	}
}

// K1-7 (design W-U2): the public reads need no scope at all, so the key's
// scope does not matter on them and the client keeps sending the one header.
func TestPublicPodcastReadsServeAKeyHoldingOnlyThePodcastScope(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	for _, path := range []string{
		"/api/platform/podcast-clips?feed=https://a.example.test/f.xml",
		"/api/platform/podcast-popular?limit=5",
	} {
		if code, hits := e.call(http.MethodGet, path, true); code != http.StatusOK || hits != 1 {
			t.Fatalf("GET %s = %d with %d calls, want 200 and 1", path, code, hits)
		}
	}
	for _, path := range []string{
		"/api/platform/publications/front?limit=5",
		"/api/platform/publications/export?route=r&format=txt",
	} {
		anonCode, _ := e.call(http.MethodGet, path, false)
		keyCode, _ := e.call(http.MethodGet, path, true)
		if anonCode != keyCode {
			t.Fatalf("GET %s: anonymous %d, key %d: the key's scope changes the answer of a public read", path, anonCode, keyCode)
		}
	}
}

// oldAuthorizeAPIKeyScope is the gate as it was before K1, kept here verbatim
// so the new one is compared with it over the whole census.
func oldAuthorizeAPIKeyScope(r *http.Request, authResult *AuthResult) bool {
	if authResult == nil || authResult.AuthMethod != "api_key" {
		return true
	}
	requiredScope := requiredAPIKeyScope(r)
	return requiredScope == "" || hasAPIKeyScope(authResult.Scopes, "admin") || hasAPIKeyScope(authResult.Scopes, requiredScope)
}

// The census is blind to: paths built from another package's constants
// (added by hand below), multi-segment dynamic routes such as
// /api/catalog/records/<id>/listing (added by hand), routes registered on a
// mux outside HandleAPI, and non-/api paths (the computer surface, /auth/*
// served by the auth service). The last two are covered by explicit cases in
// TestOperatorPodcastsScopeIsRefusedOnTheOtherSurfaces. A route added later in
// one of those shapes needs a case there.
//
// censusPaths reads every "/api/" string literal in the proxy package's
// non-test files, and the keys of the real podcast route table. A literal that
// ends in "/" is a prefix route and is also tried with a tail; a literal that
// is a suffix ("/checkpoints") is tried under the computer prefixes. A route
// added later is in the census because its literal is in the package.
func censusPaths(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var suffixes []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || strings.ContainsAny(s, " \t\n%?{}*") {
				return true
			}
			switch {
			case strings.HasPrefix(s, "/api/"):
				seen[s] = true
			case strings.HasPrefix(s, "/") && len(s) > 1 && len(s) <= 48 && !strings.HasPrefix(s, "/internal/") && !strings.HasPrefix(s, "/auth/"):
				suffixes = append(suffixes, s)
			}
			return true
		})
	}
	for p := range podcastOperatorRoutes {
		seen[p] = true
	}
	// What the census above cannot see, added by hand: paths built from
	// another package's constants, routes with a dynamic middle segment, and
	// the computer surface (non-/api paths; HandleAPI is not their entry, so
	// they are asserted at the gate in TestOperatorPodcastsScopeIsRefusedOnTheOtherSurfaces).
	for _, p := range []string{
		types.EntityGrowthPath, types.EntityPagePrefix + "x",
		"/api/platform/publications/x/proposals", "/api/catalog/records/x/listing", "/api/catalog/records/x/force-request",
		"/api/catalog/records", "/api/email/x", "/api/notifications/x", "/api/compute/status", "/api/compute/recovery",
		"/api/computers/computer-1/update", "/api/shell/bootstrap", "/api/acceptance/execution-identity",
		"/api/platform/operator/computers/computer-1/restart", "/api/platform/operator/computers/computer-1/guest/x",
	} {
		seen[p] = true
	}
	for _, base := range []string{"/api/computers/computer-1", platformOperatorComputersPath + "/computer-1"} {
		seen[base] = true
		for _, s := range suffixes {
			seen[base+s] = true
		}
	}
	var out []string
	for p := range seen {
		out = append(out, p)
		if strings.HasSuffix(p, "/") {
			out = append(out, p+"x", p+"x/y")
		}
	}
	sort.Strings(out)
	if len(out) < 60 {
		t.Fatalf("census found only %d paths; it is not reading the package", len(out))
	}
	return out
}

var censusMethods = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// K1-8: the scope gate. Over every route in the census and every method, a
// key holding only operator:podcasts is refused unless the request is one of
// the table's; a key that does not hold the scope gets exactly the answer the
// old gate gave. A route added later is refused by default.
func TestOperatorPodcastsScopeAdmitsOnlyTheWorkerTableAcrossTheCensus(t *testing.T) {
	h, _ := opinionTestHandler(t, "http://127.0.0.1:1", "http://127.0.0.1:1")
	admitted := workerAdmits
	keySets := [][]string{
		podcastOnly, {}, {"read:runtime"}, {"write:runtime"}, {"read:runtime", "write:runtime"},
		{"read:base", "write:base", "read:texture", "write:texture"}, {"precommit:read", "precommit:write"},
		{"admin"}, {"manage:keys", "computer:lifecycle", "acceptance:read"},
	}
	paths := censusPaths(t)
	checked := 0
	for _, path := range paths {
		for _, method := range censusMethods {
			for _, scopes := range keySets {
				r := httptest.NewRequest(method, "https://choir.news"+path, nil)
				ar := &AuthResult{UserID: "u", Valid: true, AuthMethod: "api_key", Scopes: scopes}
				w := httptest.NewRecorder()
				got := h.authorizeAPIKeyScope(w, r, ar)
				checked++
				old := oldAuthorizeAPIKeyScope(r, ar)
				holdsNew := hasAPIKeyScope(scopes, "operator:podcasts")
				switch {
				case !holdsNew && got != old:
					t.Fatalf("%s %s with %v: gate answered %v, the old gate %v", method, path, scopes, got, old)
				case got != old && !(got && admitted(method, path)):
					t.Fatalf("%s %s with %v: gate answered %v, the old gate %v, and the worker table does not admit it", method, path, scopes, got, old)
				case len(scopes) == 1 && holdsNew && got != admitted(method, path):
					t.Fatalf("%s %s with only operator:podcasts: gate answered %v, the worker table says %v", method, path, got, admitted(method, path))
				}
			}
		}
	}
	if checked < 1000 {
		t.Fatalf("only %d checks ran", checked)
	}
}

// K1-9: the same census end to end, through HandleAPI. A key holding only the
// scope may not cause anything a request without a key does not cause: the
// answer is a 401, 403 or 405, or exactly the anonymous answer (a public
// route), and no more backend calls than the anonymous request made. This
// finds a route that authenticates a key and never asks its scope. The
// worker's own routes are the only exceptions.
func TestOperatorPodcastsKeyReachesNothingBeyondTheWorkerRoutesAcrossTheCensus(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	admitted := workerAdmits
	var leaks []string
	for _, path := range censusPaths(t) {
		for _, method := range censusMethods {
			if admitted(method, path) {
				continue
			}
			anonCode, anonHits := e.call(method, path, false)
			keyCode, keyHits := e.call(method, path, true)
			// An explicit refusal that reached no more backends than the
			// anonymous request, or exactly the anonymous answer (a public route).
			refused := isRefusal(keyCode) && keyHits <= anonHits
			if !refused && (keyCode != anonCode || keyHits > anonHits) {
				leaks = append(leaks, fmt.Sprintf("%s %s: key %d (%d backend calls), anonymous %d (%d)", method, path, keyCode, keyHits, anonCode, anonHits))
			}
		}
	}
	if len(leaks) > 0 {
		t.Fatalf("a key holding only operator:podcasts was served on %d requests it should be refused:\n%s", len(leaks), strings.Join(leaks, "\n"))
	}
}

// The surfaces the census cannot see (see its comment): the computer surface
// (a non-/api path, a different handler) and the gate itself on non-/api paths.
func TestOperatorPodcastsScopeIsRefusedOnTheOtherSurfaces(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	for _, path := range []string{"/", "/desktop", "/app/texture", "/assets/x.js", "/pub/texture/x"} {
		req := httptest.NewRequest(http.MethodGet, "https://choir.news"+path, nil)
		req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		w := httptest.NewRecorder()
		before := e.reached()
		e.h.HandleComputerSurface(w, req)
		// A key that is refused here gets the 403; the platform shell (200) is
		// what an unsigned caller gets and is not a backend call either.
		if w.Code == http.StatusOK && e.reached() == before {
			continue
		}
		if w.Code != http.StatusForbidden || e.reached() != before {
			t.Fatalf("computer surface %s with only operator:podcasts = %d with %d backend calls", path, w.Code, e.reached()-before)
		}
	}
	h, _ := opinionTestHandler(t, "http://127.0.0.1:1", "http://127.0.0.1:1")
	for _, path := range []string{"/", "/desktop", "/ws", "/api/ws", "/auth/whoami"} {
		r := httptest.NewRequest(http.MethodGet, "https://choir.news"+path, nil)
		if h.authorizeAPIKeyScope(httptest.NewRecorder(), r, &AuthResult{AuthMethod: "api_key", Scopes: podcastOnly}) {
			t.Fatalf("the gate admits only operator:podcasts on %s", path)
		}
	}
}

// The transcript read is the one non-operator route the scope passes. Its gate
// is checked on its own here: keys without the scope are refused as before, the
// scope passes, and the proxy forwards only feed and guid to corpusd's one fixed
// route, whatever else the request carries. That handler
// (corpusd's HandlePodcastTranscript over GetPodcastTranscriptFor,
// internal/platform/podcast_feeds.go) reads a stored transcript of a featured
// feed and fetches nothing, so a feed value naming an internal address is only
// a lookup key.
func TestTranscriptReadGateAndForwardingForTheWorkersKey(t *testing.T) {
	path := "/api/platform/podcast-transcript?feed=http://169.254.169.254/latest/meta-data/&guid=x&evil=1&_=2"
	for _, tc := range []struct {
		scopes []string
		want   int
	}{
		{podcastOnly, http.StatusOK},
		{[]string{"read:runtime"}, http.StatusOK},
		{[]string{"write:runtime"}, http.StatusForbidden},
		{[]string{"precommit:read", "read:base", "read:texture"}, http.StatusForbidden},
		{[]string{"operator:podcast"}, http.StatusForbidden},
	} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: tc.scopes})
		code, hits := e.call(http.MethodGet, path, true)
		if code != tc.want || (tc.want == http.StatusOK) != (hits == 1) {
			t.Fatalf("scopes %v: transcript read = %d with %d backend calls, want %d", tc.scopes, code, hits, tc.want)
		}
		if tc.want == http.StatusOK {
			want := "GET " + platform.PodcastTranscriptPath + "?" + url.Values{"feed": {"http://169.254.169.254/latest/meta-data/"}, "guid": {"x"}}.Encode()
			if len(e.corpusd) != 1 || e.corpusd[0] != want {
				t.Fatalf("corpusd saw %q, want exactly %q", e.corpusd, want)
			}
		}
	}
}

// A method override header changes nothing: the gate and the dispatch both read
// r.Method, and nothing in the proxy reads these headers.
func TestMethodOverrideHeadersChangeNothingForTheWorkersKey(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	do := func(method, path, header, value string) (int, int) {
		before := e.reached()
		req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		req.Header.Set(header, value)
		w := httptest.NewRecorder()
		e.h.HandleAPI(w, req)
		return w.Code, e.reached() - before
	}
	for _, header := range []string{"X-HTTP-Method-Override", "X-Method-Override", "X-HTTP-Method", "Method-Override"} {
		// A method outside the list, overridden to one inside it: refused.
		if code, hits := do(http.MethodDelete, "/api/platform/operator/podcasts/clips", header, "PUT"); !isRefusal(code) || hits != 0 {
			t.Fatalf("%s: DELETE clips overridden to PUT = %d with %d calls", header, code, hits)
		}
		if code, hits := do(http.MethodPost, "/api/platform/operator/podcasts/transcripts", header, "PUT"); !isRefusal(code) || hits != 0 {
			t.Fatalf("%s: POST transcripts overridden to PUT = %d with %d calls", header, code, hits)
		}
		// A method inside the list, overridden to one outside it: still the listed one.
		e.mu.Lock()
		e.corpusd = nil
		e.mu.Unlock()
		if code, hits := do(http.MethodPost, "/api/platform/operator/podcasts/episodes", header, "DELETE"); code != http.StatusOK || hits != 1 {
			t.Fatalf("%s: POST episodes overridden to DELETE = %d with %d calls, want the listed POST", header, code, hits)
		}
		if len(e.corpusd) != 1 || !strings.HasPrefix(e.corpusd[0], "POST ") {
			t.Fatalf("%s: corpusd saw %q, want one POST", header, e.corpusd)
		}
	}
}
