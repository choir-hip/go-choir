package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md,
// the last fix owed: a signed-in person's browser, asking for a page while
// their computer cannot be reached, was handed the refusal as a raw JSON body.
// Owner: "we should never have this error message ... it should still load the
// logged out page and then show like an error modal on top of that."
//
// Failure list, each a test here:
//
//  1. for every refusal of a computer on a site (the site's own kinds, the
//     stale route, a dead tunnel) and every refusal home makes itself (a
//     recovering placement, a site that is down or has no address), a document
//     navigation gets status 200, text/html, the public page for that URL and
//     the notice, with no-store and Retry-After; never JSON;
//  2. the same request as a fetch (Sec-Fetch-Mode cors, or Accept without
//     text/html) keeps its typed JSON answer and status;
//  3. a URL with a public page of its own gets that page; one without gets the
//     front page;
//  4. a signed-out visitor's page carries no notice;
//  5. the notice's script retries by itself, honours the server's wait, backs
//     off, stops, and can be dismissed.

const publicFront = `<!doctype html><html><head><title>Choir</title></head><body><div id="app">public-front-page</div></body></html>`

func noticeEnv(t *testing.T) *routerEnv {
	t.Helper()
	e := newRouterEnv(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(publicFront), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terms.html"), []byte(`<html><body>public-terms-page</body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	e.h.cfg.PlatformShellRoot = dir
	return e
}

// siteSays points home's dial to a site at a stub that answers every forward
// with status, the typed body and the headers given.
func (e *routerEnv) siteSays(status int, kind string, retry int, stale bool) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if retry > 0 {
			w.Header().Set("Retry-After", fmt.Sprint(retry))
		}
		if stale {
			w.Header().Set(siteforward.StaleHeader, "1")
		}
		w.WriteHeader(status)
		body := fmt.Sprintf(`{"error":"x","kind":%q`, kind)
		if retry > 0 {
			body += fmt.Sprintf(`,"retry_after_seconds":%d`, retry)
		}
		_, _ = fmt.Fprint(w, body+"}")
	}))
	e.t.Cleanup(stub.Close)
	e.h.placementRouter().siteHTTP.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, stub.Listener.Addr().String())
	}
	e.h.placementRouter().siteHTTP.CloseIdleConnections()
}

func (e *routerEnv) siteIsDown() {
	e.h.placementRouter().siteHTTP.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, fmt.Errorf("test dial: connection refused")
	}
	e.h.placementRouter().siteHTTP.CloseIdleConnections()
}

func (e *routerEnv) placeOnSite(user string) {
	e.setRows(routerSites, row("computer-"+user, "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put(user, "primary", "computer-"+user)
}

const (
	asNavigation = "navigation"
	asFetch      = "fetch"
)

func (e *routerEnv) surface(user, path, as string) *httptest.ResponseRecorder {
	r := e.req(user, path)
	switch as {
	case asNavigation:
		r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
	case asFetch:
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Sec-Fetch-Dest", "empty")
		r.Header.Set("Sec-Fetch-Mode", "cors")
	}
	w := httptest.NewRecorder()
	e.h.HandleComputerSurface(w, r)
	return w
}

func requireNoticePage(t *testing.T, label string, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	requireNotice(t, label, w, want, false)
}

// requireNotice checks a navigation's answer; permanent says the refusal is one
// retrying will not change: no Retry-After and no retry script.
func requireNotice(t *testing.T, label string, w *httptest.ResponseRecorder, want string, permanent bool) {
	t.Helper()
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("%s: navigation status = %d, want 200 (the public page): %.200s", label, w.Code, body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("%s: navigation Content-Type = %q, never JSON", label, ct)
	}
	if strings.Contains(body, `"kind"`) && strings.HasPrefix(strings.TrimSpace(body), "{") {
		t.Fatalf("%s: raw JSON as the body of a navigation: %s", label, body)
	}
	if !strings.Contains(body, want) {
		t.Fatalf("%s: not the public page (%q missing): %.300s", label, want, body)
	}
	if !strings.Contains(body, `id="choir-computer-notice"`) {
		t.Fatalf("%s: no notice over the page: %.300s", label, body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s: Cache-Control = %q, want no-store", label, w.Header().Get("Cache-Control"))
	}
	if permanent {
		if w.Header().Get("Retry-After") != "" || strings.Contains(body, "kick(wait*1000)") || strings.Contains(body, "Retrying") {
			t.Fatalf("%s: a permanent refusal is retried: %.300s", label, body)
		}
	} else if w.Header().Get("Retry-After") == "" || !strings.Contains(body, "kick(wait*1000)") {
		t.Fatalf("%s: a transient refusal has no Retry-After or no retry", label)
	}
	if !strings.Contains(strings.ToLower(w.Header().Get("Vary")), "cookie") {
		t.Fatalf("%s: Vary = %q, want Cookie (the same URL differs by session)", label, w.Header().Get("Vary"))
	}
}

func TestANavigationToAnUnreachableSiteComputerGetsThePublicPageWithANotice(t *testing.T) {
	kinds := []struct {
		name   string
		status int
		kind   string
		retry  int
		stale  bool
		// permanent: retrying does not change it, so the page says so and does not retry.
		permanent bool
		title     string
		// fetchStatus and fetchKind are what an API caller must still get.
		fetchStatus int
		fetchKind   string
	}{
		{"unavailable", 503, siteforward.KindUnavailable, 5, false, false, "starting, or cannot be reached", 503, siteforward.KindUnavailable},
		{"starting", 503, siteforward.KindStarting, 3, false, false, "is starting", 503, siteforward.KindStarting},
		{"stale", 409, siteforward.KindStale, 0, true, false, "is starting", 503, routeKindStale},
		{"forbidden", 403, siteforward.KindForbidden, 0, false, true, "not available on your computer", 403, siteforward.KindForbidden},
		{"bad_path", 400, siteforward.KindBadPath, 0, false, true, "address is not valid", 400, siteforward.KindBadPath},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			e := noticeEnv(t)
			e.placeOnSite("amy")
			e.siteSays(k.status, k.kind, k.retry, k.stale)

			nav := e.surface("amy", "/", asNavigation)
			requireNotice(t, k.name, nav, "public-front-page", k.permanent)
			if !strings.Contains(nav.Body.String(), k.title) {
				t.Fatalf("%s: notice does not say %q: %s", k.name, k.title, nav.Body)
			}

			f := e.surface("amy", "/", asFetch)
			if f.Code != k.fetchStatus || !strings.HasPrefix(f.Header().Get("Content-Type"), "application/json") ||
				!strings.Contains(f.Body.String(), `"kind":"`+k.fetchKind+`"`) {
				t.Fatalf("fetch: = %d %q %s, want %d JSON kind %s", f.Code, f.Header().Get("Content-Type"), f.Body, k.fetchStatus, k.fetchKind)
			}
			if strings.Contains(f.Body.String(), "choir-computer-notice") {
				t.Fatalf("fetch got the notice page: %s", f.Body)
			}
			if k.retry > 0 && f.Header().Get("Retry-After") != fmt.Sprint(k.retry) {
				t.Fatalf("fetch lost Retry-After: %q", f.Header().Get("Retry-After"))
			}
		})
	}
}

func TestANavigationToASiteThatCannotBeDialledGetsTheNotice(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteIsDown()
	requireNoticePage(t, "dead tunnel", e.surface("amy", "/", asNavigation), "public-front-page")
	f := e.surface("amy", "/", asFetch)
	if f.Code != http.StatusBadGateway || !strings.HasPrefix(f.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("fetch to a dead tunnel = %d %q %s", f.Code, f.Header().Get("Content-Type"), f.Body)
	}
}

func TestANavigationRefusedByHomeItselfGetsTheNotice(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *routerEnv)
		kind  string
	}{
		{"recovering", func(e *routerEnv) {
			e.setRows(routerSites, row("computer-amy", "site-a", "recovering", 3))
		}, routeKindRecovering},
		{"site down", func(e *routerEnv) {
			e.setRows([]placement.Site{siteRow("node-b", "active"), siteRow("site-a", placement.SiteUnreachable)}, row("computer-amy", "site-a", "placed", 3))
		}, routeKindSiteDown},
		{"site without an address", func(e *routerEnv) {
			e.setRows([]placement.Site{siteRow("node-b", "active"), {ID: "site-a", State: "active", Epoch: 1}}, row("computer-amy", "site-a", "placed", 3))
		}, routeKindSiteUnset},
		{"moving past the hold", func(e *routerEnv) {
			e.setRows(routerSites, row("computer-amy", "site-a", "moving", 3))
			e.h.placementRouter().holdBound = 20 * time.Millisecond
		}, routeKindMoving},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := noticeEnv(t)
			c.setup(e)
			e.refresh()
			e.h.placementRouter().ids.put("amy", "primary", "computer-amy")
			requireNoticePage(t, c.name, e.surface("amy", "/", asNavigation), "public-front-page")
			f := e.surface("amy", "/", asFetch)
			if f.Code != http.StatusServiceUnavailable || !strings.HasPrefix(f.Header().Get("Content-Type"), "application/json") ||
				!strings.Contains(f.Body.String(), `"kind":"`+c.kind+`"`) {
				t.Fatalf("fetch = %d %q %s, want 503 JSON %s", f.Code, f.Header().Get("Content-Type"), f.Body, c.kind)
			}
		})
	}
}

func TestTheNoticeIsOverTheSamePageASignedOutVisitorGetsForThatURL(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindUnavailable, 5, false)

	requireNoticePage(t, "page with a public file", e.surface("amy", "/terms.html", asNavigation), "public-terms-page")
	requireNoticePage(t, "no public page: the front page", e.surface("amy", "/some/deep/page", asNavigation), "public-front-page")

	// A signed-out visitor to the same URLs: the page, and no notice.
	r := httptest.NewRequest(http.MethodGet, "/terms.html", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	e.h.HandleComputerSurface(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "public-terms-page") || strings.Contains(w.Body.String(), "choir-computer-notice") {
		t.Fatalf("signed-out visitor = %d %s", w.Code, w.Body)
	}
}

// A browser that sends no Sec-Fetch headers and asks for text/html is
// navigating; a request that says it is a fetch is not, whatever it accepts.
func TestWhatIsADocumentNavigation(t *testing.T) {
	mk := func(method, path string, h map[string]string) *http.Request {
		r := httptest.NewRequest(method, path, nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	yes := []*http.Request{
		mk("GET", "/", map[string]string{"Sec-Fetch-Dest": "document"}),
		mk("GET", "/x", map[string]string{"Sec-Fetch-Mode": "navigate"}),
		mk("GET", "/", map[string]string{"Accept": "text/html,application/xhtml+xml"}),
		mk("HEAD", "/", map[string]string{"Accept": "text/html"}),
	}
	no := []*http.Request{
		mk("GET", "/", map[string]string{"Accept": "application/json"}),
		mk("GET", "/", nil),
		mk("GET", "/", map[string]string{"Accept": "text/html", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}),
		mk("GET", "/assets/a.js", map[string]string{"Accept": "*/*", "Sec-Fetch-Dest": "script"}),
		mk("POST", "/", map[string]string{"Accept": "text/html", "Sec-Fetch-Mode": "navigate"}),
		mk("GET", "/api/shell/bootstrap", map[string]string{"Accept": "text/html"}),
	}
	for _, r := range yes {
		if !isDocumentNavigation(r) {
			t.Errorf("%s %s %v should be a navigation", r.Method, r.URL.Path, r.Header)
		}
	}
	for _, r := range no {
		if isDocumentNavigation(r) {
			t.Errorf("%s %s %v should not be a navigation", r.Method, r.URL.Path, r.Header)
		}
	}
}

// The notice's script is the only code that runs with the computer down, so its
// promises are pinned in the page and executed in TestTheNoticeScriptRuns.
func TestTheNoticeScriptRetriesBacksOffStopsAndDismisses(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindStarting, 3, false)
	body := e.surface("amy", "/", asNavigation).Body.String()
	for _, want := range []string{
		`data-retry="3"`, "Retry-After", "Math.min", "maxAttempts", "location.reload()", "/api/shell/bootstrap",
		"Accept:'application/json'", "choir-computer-notice-dismiss", `aria-live`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("notice page lacks %q", want)
		}
	}
	if strings.Contains(body, "http-equiv") {
		t.Error("a meta refresh would reload under a reader who dismissed the notice")
	}
}

// The notice is inline style and script. That works only while the public page
// is served with no Content-Security-Policy that excludes inline code. None is
// set today: Caddy's site block only compresses and proxies (nix/choir-home.nix),
// the proxy sets none, and the shell's index.html has no meta policy. If one is
// ever added this fails, and the notice needs a per-response nonce first.
func TestThePublicPageHasNoContentSecurityPolicyThatWouldKillTheInlineNotice(t *testing.T) {
	for _, f := range []string{"../../frontend/index.html", "../../frontend/read.html", "../../nix/choir-home.nix"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(b)), "content-security-policy") {
			t.Fatalf("%s now names a Content-Security-Policy: give the notice's inline style and script a per-response nonce and a matching header before this lands", f)
		}
	}
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindUnavailable, 5, false)
	if got := e.surface("amy", "/", asNavigation).Header().Get("Content-Security-Policy"); got != "" {
		t.Fatalf("the notice response sets a CSP %q", got)
	}
}

// A JSON refusal at any error status, from any computer route, is a page on a
// navigation: a local guest's 500 or 429, a body over the old 4 KB peek, an
// unknown 4xx (permanent), the path of the URL preserved through the director.
func TestAnyJSONErrorOnANavigationOfALocalComputerBecomesThePage(t *testing.T) {
	big := `{"error":"` + strings.Repeat("x", 9000) + `","kind":"computer_unavailable"}`
	cases := []struct {
		name      string
		status    int
		body      string
		permanent bool
	}{
		{"500", 500, `{"error":"boom"}`, false},
		{"429", 429, `{"error":"slow down"}`, false},
		{"504", 504, `{"error":"timeout"}`, false},
		{"big body of a known kind", 503, big, false},
		{"unknown 404", 404, `{"error":"no such thing"}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := noticeEnv(t)
			guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/terms.html" {
					t.Errorf("the guest was asked for %q: the path did not survive the director", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = fmt.Fprint(w, c.body)
			}))
			defer guest.Close()
			e.homeURLOverride(guest.URL)
			e.setRows(routerSites, row("computer-amy", "node-b", "placed", 1))
			e.refresh()
			e.h.placementRouter().ids.put("amy", "primary", "computer-amy")
			requireNotice(t, c.name, e.surface("amy", "/terms.html", asNavigation), "public-terms-page", c.permanent)
			f := e.surface("amy", "/terms.html", asFetch)
			if f.Code != c.status || !strings.HasPrefix(f.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("fetch = %d %q, want %d JSON", f.Code, f.Header().Get("Content-Type"), c.status)
			}
		})
	}
}

// A top-level form POST is not a page load: it is not classified as a
// navigation and keeps its JSON. Nothing in the product submits a form to a
// computer route (the shell uses fetch), and a 303 to the GET would drop the
// body the person sent.
func TestAFormPostIsNotANavigation(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	if isDocumentNavigation(r) {
		t.Fatal("a POST was taken for a page load")
	}
}

// The probe's decision is one Go function the script is generated from, so it
// is gated on every run with no JS engine: only a 2xx reloads, 401/407 is sign-in,
// everything else (404, 3xx, 403, 5xx, 429) is "not yet".
func TestTheProbeDecisionTable(t *testing.T) {
	want := map[int]string{
		100: probeWait, 200: probeReload, 204: probeReload, 299: probeReload, 301: probeWait, 304: probeWait,
		400: probeWait, 401: probeSignIn, 403: probeWait, 404: probeWait, 407: probeSignIn, 409: probeWait,
		429: probeWait, 500: probeWait, 502: probeWait, 503: probeWait, 504: probeWait,
	}
	for status, w := range want {
		if got := noticeProbeAction(status); got != w {
			t.Errorf("status %d = %s, want %s", status, got, w)
		}
	}
	for _, status := range []int{-1, 0, 99, 150, 199, 300, 400, 402, 406, 408, 600, 1000} {
		if got := noticeProbeAction(status); got != probeWait {
			t.Errorf("status %d outside every rule = %s, want wait", status, got)
		}
	}
	for _, c := range []string{`[[200,299,"reload"],[401,401,"signin"],[407,407,"signin"]]`, "MAX_RELOADS=3", "STALE_MS=1800000"} {
		if !strings.Contains(computerNoticeRetryScript, c) {
			t.Errorf("the script is not built from the Go constants: lacks %q", c)
		}
	}
	if strings.Contains(computerNoticeRetryScript, "@") {
		t.Error("an unreplaced placeholder is left in the script")
	}
}

// The probe route is the person's computer's, through the same forward as the
// page: with the computer down it gets the typed refusal (which the script reads
// as "not yet"), and with it up, its own 200.
func TestTheProbeRouteIsAnsweredByTheComputerThroughTheSameForward(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	probe := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := e.req("amy", "/api/shell/bootstrap")
		r.Header.Set("Accept", "application/json")
		e.h.HandleAPI(w, r)
		return w
	}
	for _, k := range []struct {
		status int
		kind   string
		stale  bool
	}{{503, siteforward.KindUnavailable, false}, {503, siteforward.KindStarting, false}, {409, siteforward.KindStale, true}} {
		e.siteSays(k.status, k.kind, 5, k.stale)
		w := probe()
		if noticeProbeAction(w.Code) != probeWait || !strings.Contains(w.Body.String(), `"kind"`) {
			t.Fatalf("down (%s): probe = %d %s, must be a typed non-2xx", k.kind, w.Code, w.Body)
		}
	}
	e.siteIsDown()
	if w := probe(); noticeProbeAction(w.Code) != probeWait {
		t.Fatalf("dead tunnel: probe = %d", w.Code)
	}
	// Up: the site's guest answers, and only then is it a 2xx.
	e.h.placementRouter().siteHTTP.DialContext = e.siteDial
	e.h.placementRouter().siteHTTP.CloseIdleConnections()
	if w := probe(); noticeProbeAction(w.Code) != probeReload || body(w)["from"] != "site-a" {
		t.Fatalf("up: probe = %d %s, want the site guest's 200", w.Code, w.Body)
	}
	// A person with no session is told to sign in, not retried.
	w := httptest.NewRecorder()
	e.h.HandleAPI(w, httptest.NewRequest(http.MethodGet, "/api/shell/bootstrap", nil))
	if noticeProbeAction(w.Code) != probeSignIn {
		t.Fatalf("no session: probe = %d", w.Code)
	}
}

// A 401 JSON on a navigation is a sign-in, not "not available"; other JSON
// types leak nothing; a transient 4xx retries; a refused permanent kind with no
// shell is not a retrying "starting" page; the rendered block has no format
// leftovers.
func TestRefusalClassesOnANavigation(t *testing.T) {
	e := noticeEnv(t)
	guestStatus, guestType := 401, "application/json"
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", guestType)
		w.WriteHeader(guestStatus)
		_, _ = fmt.Fprint(w, `{"error":"x"}`)
	}))
	defer guest.Close()
	e.homeURLOverride(guest.URL)
	e.setRows(routerSites, row("computer-amy", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("amy", "primary", "computer-amy")

	w := e.surface("amy", "/", asNavigation)
	requireNotice(t, "401", w, "public-front-page", true)
	if !strings.Contains(w.Body.String(), "Your session has ended.") {
		t.Fatalf("401 is not a sign-in: %s", w.Body)
	}
	guestStatus, guestType = 409, "application/problem+json"
	requireNotice(t, "409 problem+json", e.surface("amy", "/", asNavigation), "public-front-page", false)
	guestStatus, guestType = 408, "application/json"
	requireNotice(t, "408", e.surface("amy", "/", asNavigation), "public-front-page", false)

	if strings.Contains(w.Body.String(), "%!") {
		t.Fatalf("a format leftover in the notice: %s", w.Body)
	}

	// No shell configured: a permanent refusal is a plain page, not a retry.
	e.h.cfg.PlatformShellRoot = ""
	guestStatus, guestType = 404, "application/json"
	f := e.surface("amy", "/", asNavigation)
	if f.Code != http.StatusOK || strings.Contains(f.Body.String(), "http-equiv") || strings.Contains(f.Body.String(), "starting up") || f.Header().Get("Retry-After") != "" {
		t.Fatalf("permanent refusal without a shell = %d %s", f.Code, f.Body)
	}
}

// TestTheNoticeScriptRuns executes the page's script under node with a stub
// document, fetch, timers, sessionStorage and history. It is an extra: node is
// not in the nix dev shell (flake.nix), and the decisions it checks are gated in
// Go by TestTheProbeDecisionTable, so where node is absent it skips and says so.
func TestTheNoticeScriptRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH (not in the nix dev shell): the notice script was not executed")
	}
	harness := `
function run(name, statuses0, o) {
  let statuses = statuses0;
  o = o || {};
  const delays = []; let reloaded = 0, assigned = '', fetched = [], i = 0, hidden = false, clicks = [], text = '', replaced = null;
  const st = { set textContent(v) { text = v; }, get textContent() { return text; } };
  const box = { get hidden() { return hidden; }, set hidden(v) { hidden = v; }, getAttribute: () => String(o.retry === undefined ? 3 : o.retry), querySelector: () => st };
  const act = { hidden: true, textContent: '', onclick: null };
  const dismiss = { addEventListener(_, f) { clicks.push(f); } };
  const store = o.store === null ? null : Object.assign({}, o.store || {});
  const sessionStorage = store === null ? { setItem() { throw new Error('denied'); }, getItem() { throw new Error('denied'); }, removeItem() {} }
    : { setItem: (k, v) => { store[k] = String(v); }, getItem: k => (k in store ? store[k] : null), removeItem: k => { delete store[k]; } };
  let nameVal = o.name || '';
  const shows = []; const win0 = o.nameThrows ? { set name(v) { throw new Error('denied'); }, get name() { return nameVal; } } : { set name(v) { nameVal = v; replaced = v; }, get name() { return nameVal; } };
  const win = Object.defineProperty(win0, 'addEventListener', { value: (ev, f) => { if (ev === 'pageshow') shows.push(f); } });
  const timers = [], deadlines = []; let tid = 0;
  const docL = {}; const doc = { hidden: !!o.docHidden, getElementById: id => id === 'choir-computer-notice' ? box : id === 'choir-computer-notice-action' ? act : dismiss, addEventListener(ev, f) { docL[ev] = f; } };
  const g = {
    document: doc,
    location: { reload() { reloaded++; }, assign(u) { assigned = u; } },
    window: win,
    sessionStorage, Date, JSON,
    setTimeout: (f, ms) => { const id = ++tid; if (ms === 10000) { deadlines.push({ id, f }); return id; } delays.push(ms); timers.push({ id, f }); return id; },
    clearTimeout: (id) => { for (const l of [timers, deadlines]) { const k = l.findIndex(t => t.id === id); if (k >= 0) l.splice(k, 1); } },
    fetch: async (url, x) => { fetched.push(url + ' ' + x.method + ' ' + x.headers.Accept); const s = statuses[Math.min(i++, statuses.length - 1)]; return { status: s, headers: { get: () => o.retryAfter ? String(o.retryAfter) : null } }; },
    parseInt, Math,
  };
  new Function(...Object.keys(g), SCRIPT)(...Object.values(g));
  return (async () => {
    const drain = async (max) => { for (let n = 0; n < max && timers.length; n++) {
      if (o.dismissAfter === n) clicks[0]();
      const t = timers.shift(); t.f(); await new Promise(r => setImmediate(r)); await new Promise(r => setImmediate(r)); } };
    await drain(o.max || 40);
    if (o.hiddenThenShown) { const before = fetched.length; doc.hidden = false; docL.visibilitychange(); o.fetchedWhileHidden = before; await drain(o.max || 40); }
    if (o.thenDismiss) { statuses = o.thenDismiss; i = 0; clicks[0](); await drain(o.max || 40); }
    if (o.pageshow) {
      statuses = o.pageshow; i = 0;
      shows[0]({ persisted: true });
      await drain(o.max || 40);
    }
    return { name, delays, reloaded, assigned, fetched, text, hidden, fetchedWhileHidden: o.fetchedWhileHidden, action: act.hidden ? '' : act.textContent, store, replaced };
  })();
}

// The loop's invariants as a property, over scripted random orders of dismiss,
// hide, show, pageshow, timers firing and answers arriving, with fetches that
// never settle and late settlements of abandoned requests. SAFETY: at most one
// retry timer, one deadline timer and (with AbortController) one live request at
// any instant. LIVENESS: not stopped and visible means a retry timer or a live
// request with a deadline. A stop shows a button, so act.hidden === false is
// "stopped". A late 200 of an abandoned request must not reload or change state.
function fuzz(seed, steps, withAbort) {
  let x = seed >>> 0;
  const rnd = () => { x = (Math.imul(x, 1664525) + 1013904223) >>> 0; return x / 4294967296; };
  let hiddenBox = false, reloaded = 0, retry = [], deadlines = [], tid = 0, max = { retry: 0, deadline: 0, live: 0 }, flight = [], liveness = 0, lateFlip = 0;
  const box = { get hidden() { return hiddenBox; }, set hidden(v) { hiddenBox = v; }, getAttribute: () => '3', querySelector: () => ({ set textContent(v) {} }) };
  const act = { hidden: true, textContent: '', onclick: null };
  let dismissFn = null; const docL = {}; const shows = [];
  const doc = { hidden: false, getElementById: id => id === 'choir-computer-notice' ? box : id === 'choir-computer-notice-action' ? act : { addEventListener(_, f) { dismissFn = f; } }, addEventListener(ev, f) { docL[ev] = f; } };
  const store = {};
  const g = {
    document: doc, location: { reload() { reloaded++; }, assign() {} },
    window: { name: '', addEventListener(ev, f) { if (ev === 'pageshow') shows.push(f); } },
    sessionStorage: { setItem: (k, v) => { store[k] = String(v); }, getItem: k => (k in store ? store[k] : null), removeItem: k => { delete store[k]; } },
    Date, JSON, parseInt, Math,
    setTimeout: (f, ms) => { const id = ++tid; (ms === 10000 ? deadlines : retry).push({ id, f }); return id; },
    clearTimeout: (id) => { for (const l of [retry, deadlines]) { const k = l.findIndex(t => t.id === id); if (k >= 0) l.splice(k, 1); } },
    fetch: (url, o) => new Promise(res => { flight.push({ res, signal: o.signal }); }),
  };
  if (withAbort) g.AbortController = class { constructor() { this.signal = { aborted: false }; } abort() { this.signal.aborted = true; } };
  new Function(...Object.keys(g), SCRIPT)(...Object.values(g));
  const live = () => withAbort ? flight.filter(f => !f.signal.aborted).length : 0;
  return (async () => {
    for (let n = 0; n < steps && !reloaded; n++) {
      const r = rnd();
      if (r < 0.10) dismissFn && dismissFn();
      else if (r < 0.18) doc.hidden = true;
      else if (r < 0.30) { doc.hidden = false; docL.visibilitychange(); }
      else if (r < 0.38) shows[0]({ persisted: true });
      else if (r < 0.42) shows[0]({ persisted: false });
      else if (r < 0.46) docL.keydown && docL.keydown({ key: 'Escape' });
      else if (r < 0.62 && retry.length) { const k = Math.floor(rnd() * retry.length); retry.splice(k, 1)[0].f(); }
      else if (r < 0.72 && deadlines.length) { const k = Math.floor(rnd() * deadlines.length); deadlines.splice(k, 1)[0].f(); }
      else if (flight.length && rnd() < 0.75) {   // a fetch that never settles is one we leave alone
        const k = Math.floor(rnd() * flight.length); const f = flight.splice(k, 1)[0];
        const q = rnd(); const status = q < 0.7 ? 503 : q < 0.8 ? 429 : q < 0.85 ? 401 : 200;
        const before = reloaded, abandoned = withAbort && f.signal.aborted;
        const wasHidden = act.hidden;
        f.res({ status, headers: { get: () => null } }); await new Promise(r => setImmediate(r));
        if (abandoned && (reloaded !== before || act.hidden !== wasHidden)) lateFlip++;
      }
      max.retry = Math.max(max.retry, retry.length); max.deadline = Math.max(max.deadline, deadlines.length); max.live = Math.max(max.live, live());
      const stopped = act.hidden === false;
      if (!reloaded && !stopped && !doc.hidden && retry.length === 0 && !(withAbort ? live() > 0 && deadlines.length > 0 : deadlines.length > 0)) liveness++;
    }
    return { maxRetry: max.retry, maxDeadline: max.deadline, maxLive: max.live, liveness, lateFlip };
  })();
}
// A request that never settles has a deadline: it counts as a failed look and the
// next is scheduled; a late 200 of that request, and of one left behind by a
// restore, is ignored.
async function timeoutCase() {
  const retry = [], dls = []; let tid = 0, reloaded = 0; const fl = []; const shows = []; let hiddenBox = false;
  const box = { get hidden() { return hiddenBox; }, set hidden(v) { hiddenBox = v; }, getAttribute: () => '3', querySelector: () => ({ set textContent(v) {} }) };
  const doc = { hidden: false, getElementById: id => id === 'choir-computer-notice' ? box : { hidden: true, addEventListener() {} }, addEventListener() {} };
  const store = {};
  const g = { document: doc, location: { reload() { reloaded++; }, assign() {} }, window: { name: '', addEventListener(ev, f) { if (ev === 'pageshow') shows.push(f); } },
    sessionStorage: { setItem: (k, v) => { store[k] = String(v); }, getItem: k => (k in store ? store[k] : null), removeItem: k => { delete store[k]; } }, Date, JSON, parseInt, Math,
    setTimeout: (f, ms) => { const id = ++tid; (ms === 10000 ? dls : retry).push({ id, f, ms }); return id; },
    clearTimeout: (id) => { for (const l of [retry, dls]) { const k = l.findIndex(t => t.id === id); if (k >= 0) l.splice(k, 1); } },
    fetch: () => new Promise(res => fl.push(res)) };
  new Function(...Object.keys(g), SCRIPT)(...Object.values(g));
  const settle = async () => { await new Promise(r => setImmediate(r)); await new Promise(r => setImmediate(r)); };
  retry.shift().f(); await settle();                       // look 1, never settles
  const afterFirst = { fetches: fl.length, deadlines: dls.length, retry: retry.length };
  dls.shift().f(); await settle();                          // its deadline: a failed look, next scheduled
  const afterDeadline = { deadlines: dls.length, retry: retry.length };
  fl[0]({ status: 200, headers: { get: () => null } }); await settle();   // late 200 of the timed-out look
  const afterLate = { reloaded, retry: retry.length };
  retry.shift().f(); await settle();                        // look 2, in flight
  shows[0]({ persisted: true }); await settle();            // restore: look 2 is abandoned
  const afterRestore = { retry: retry.length, deadlines: dls.length };
  fl[1]({ status: 200, headers: { get: () => null } }); await settle();   // late 200 of the abandoned look
  const afterLate2 = { reloaded };
  retry.shift().f(); await settle();                        // look 3 after the restore
  fl[2]({ status: 200, headers: { get: () => null } }); await settle();   // the live look answers
  return { afterFirst, afterDeadline, afterLate, afterRestore, afterLate2, reloaded };
}
// The named case: a dismissed notice with a backoff timer outstanding, then a
// back/forward-cache restore: one timer, and exactly one look per round.
async function bfcacheCase() {
  const timers = []; let tid = 0, fetches = 0, hiddenBox = false; const shows = []; let dismissFn = null;
  const box = { get hidden() { return hiddenBox; }, set hidden(v) { hiddenBox = v; }, getAttribute: () => '3', querySelector: () => ({ set textContent(v) {} }) };
  const doc = { hidden: false, getElementById: id => id === 'choir-computer-notice' ? box : { hidden: true, addEventListener(_, f) { dismissFn = f; } }, addEventListener() {} };
  const store = {};
  const g = { document: doc, location: { reload() {}, assign() {} }, window: { name: '', addEventListener(ev, f) { if (ev === 'pageshow') shows.push(f); } },
    sessionStorage: { setItem: (k, v) => { store[k] = String(v); }, getItem: k => (k in store ? store[k] : null), removeItem: k => { delete store[k]; } }, Date, JSON, parseInt, Math,
    setTimeout: (f, ms) => { const id = ++tid; if (ms !== 10000) timers.push({ id, f }); return id; }, clearTimeout: (id) => { const k = timers.findIndex(t => t.id === id); if (k >= 0) timers.splice(k, 1); },
    fetch: async () => { fetches++; return { status: 503, headers: { get: () => null } }; } };
  new Function(...Object.keys(g), SCRIPT)(...Object.values(g));
  const settle = async () => { await new Promise(r => setImmediate(r)); await new Promise(r => setImmediate(r)); };
  dismissFn();
  const rounds = [];
  for (let k = 0; k < 4; k++) {
    shows[0]({ persisted: true });           // restore: the frozen timer must be cancelled
    const timersAfterRestore = timers.length;
    const before = fetches;
    const t = timers.shift(); t.f(); await settle();   // fire the one timer
    rounds.push({ timersAfterRestore, looks: fetches - before, outstanding: timers.length });
  }
  return rounds;
}
(async () => {
  const out = {};
  out.fuzz = []; for (let seed = 1; seed <= 60; seed++) out.fuzz.push(await fuzz(seed, 3000, seed % 2 === 0));
  out.timeout = await timeoutCase();
  out.bfcache = await bfcacheCase();
  const fresh = JSON.stringify({ n: 0, t: Date.now() });
  out.answers = await run('answers', [503, 503, 200]);
  out.refuses = await run('429', [429, 404, 301, 200]);
  out.neverUp = await run('never', [503]);
  out.dismissed = await run('dismissed', [503], { dismissAfter: 1 });
  out.dismissedThenUp = await run('dismissed-up', [503, 200], { dismissAfter: 0 });
  out.dismissedExhausted = await run('dismissed-exhausted', [200], { dismissAfter: 0, store: null, name: 'app-window' });
  out.pageshow = await run('pageshow', [503], { pageshow: [200] });
  out.dismissedLong = await run('dismissed-long', [...Array(45).fill(503), 200], { dismissAfter: 0, max: 100 });
  out.giveUpThenDismiss = await run('giveup-then-dismiss', [503], { thenDismiss: [503, 503, 200], max: 100 });
  out.hiddenTab = await run('hidden-tab', [200], { docHidden: true, hiddenThenShown: true });
  out.retryAfter = await run('retry-after', [503, 200], { retry: 3, retryAfter: 25 });
  out.noHint = await run('floor', [200], { retry: 0 });
  out.signin = await run('401', [503, 401]);
  out.exhausted = await run('exhausted', [200], { store: { 'choir.computer-notice': JSON.stringify({ n: 3, t: Date.now() }) } });
  out.stale = await run('stale', [200], { store: { 'choir.computer-notice': JSON.stringify({ n: 3, t: Date.now() - 31 * 60 * 1000 }) } });
  out.counted = await run('counted', [200], { store: { 'choir.computer-notice': JSON.stringify({ n: 2, t: Date.now() }) } });
  out.noStore = await run('nostore', [200], { store: null });
  out.noStoreAgain = await run('nostore-again', [200], { store: null, name: 'choirNoticeReload:1' });
  out.noStoreUnwritable = await run('nostore-unwritable', [200], { store: null, nameThrows: true });
  out.noStoreTaken = await run('nostore-taken', [200], { store: null, name: 'app-window' });
  // The window of the count starts at its first reload and later ones do not extend it.
  const first = Date.now() - 25 * 60 * 1000;
  const w = await run('window', [200], { store: { 'choir.computer-notice': JSON.stringify({ n: 1, t: first }) } });
  out.window = w; out.window.keptFirst = JSON.parse(w.store['choir.computer-notice']).t === first;
  out.status = await run('status', [150, 600, 199, 300, 200]);
  console.log(JSON.stringify(out));
})();
`
	dir := t.TempDir()
	path := filepath.Join(dir, "notice.js")
	q, _ := json.Marshal(computerNoticeRetryScript)
	if err := os.WriteFile(path, []byte("const SCRIPT = "+string(q)+";\n"+harness), 0o644); err != nil {
		t.Fatal(err)
	}
	outb, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, outb)
	}
	type result struct {
		Delays             []int             `json:"delays"`
		Reloaded           int               `json:"reloaded"`
		Assigned           string            `json:"assigned"`
		Fetched            []string          `json:"fetched"`
		FetchedWhileHidden int               `json:"fetchedWhileHidden"`
		Hidden             bool              `json:"hidden"`
		Text               string            `json:"text"`
		Action             string            `json:"action"`
		Store              map[string]string `json:"store"`
		Replaced           string            `json:"replaced"`
		KeptFirst          bool              `json:"keptFirst"`
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(outb, &raw); err != nil {
		t.Fatalf("%v: %s", err, outb)
	}
	got := map[string]result{}
	for k, v := range raw {
		if k == "fuzz" || k == "bfcache" || k == "timeout" {
			continue
		}
		var r result
		if err := json.Unmarshal(v, &r); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		got[k] = r
	}
	// The loop's invariant: at most one timer and one request at any instant,
	// over sixty scripted random orders of dismiss, hide, show, pageshow,
	// timers firing and answers arriving.
	var fz []struct{ MaxRetry, MaxDeadline, MaxLive, Liveness, LateFlip int }
	if err := json.Unmarshal(raw["fuzz"], &fz); err != nil || len(fz) != 60 {
		t.Fatalf("fuzz: %v %s", err, raw["fuzz"])
	}
	for seed, f := range fz {
		if f.MaxRetry > 1 || f.MaxDeadline > 1 || f.MaxLive > 1 {
			t.Fatalf("seed %d: %+v: more than one timer, deadline or live request at once", seed+1, f)
		}
		if f.Liveness != 0 {
			t.Fatalf("seed %d: %d steps with the loop not stopped, the tab visible and neither a retry timer nor a live request with a deadline", seed+1, f.Liveness)
		}
		if f.LateFlip != 0 {
			t.Fatalf("seed %d: a late settlement of an abandoned request changed state", seed+1)
		}
	}
	var to struct {
		AfterFirst    struct{ Fetches, Deadlines, Retry int }
		AfterDeadline struct{ Deadlines, Retry int }
		AfterLate     struct{ Reloaded, Retry int }
		AfterRestore  struct{ Retry, Deadlines int }
		AfterLate2    struct{ Reloaded int }
		Reloaded      int
	}
	if err := json.Unmarshal(raw["timeout"], &to); err != nil {
		t.Fatalf("timeout: %v %s", err, raw["timeout"])
	}
	if to.AfterFirst.Fetches != 1 || to.AfterFirst.Deadlines != 1 || to.AfterFirst.Retry != 0 ||
		to.AfterDeadline.Deadlines != 0 || to.AfterDeadline.Retry != 1 ||
		to.AfterLate.Reloaded != 0 || to.AfterLate.Retry != 1 ||
		to.AfterRestore.Retry != 1 || to.AfterRestore.Deadlines != 0 ||
		to.AfterLate2.Reloaded != 0 || to.Reloaded != 1 {
		t.Fatalf("a request that never settles has a deadline and a late settlement is ignored: %+v", to)
	}
	// A dismissed notice, a backoff timer outstanding, a bfcache restore: each
	// round has one timer after the restore and exactly one look.
	var bf []struct{ TimersAfterRestore, Looks, Outstanding int }
	if err := json.Unmarshal(raw["bfcache"], &bf); err != nil || len(bf) != 4 {
		t.Fatalf("bfcache: %v %s", err, raw["bfcache"])
	}
	for k, r := range bf {
		if r.TimersAfterRestore != 1 || r.Looks != 1 || r.Outstanding != 1 {
			t.Fatalf("round %d after a restore: %+v (one timer, one look, one timer left)", k+1, r)
		}
	}
	key := "choir.computer-notice"
	if a := got["answers"]; a.Reloaded != 1 || len(a.Fetched) != 3 || a.Delays[0] != 3000 || a.Delays[1] <= a.Delays[0] || a.Delays[2] <= a.Delays[1] ||
		a.Fetched[0] != "/api/shell/bootstrap GET application/json" || !strings.Contains(a.Store[key], `"n":1`) {
		t.Fatalf("a computer that answers on the third look reloads once and counts it: %+v", a)
	}
	if r := got["refuses"]; r.Reloaded != 1 || len(r.Fetched) != 4 {
		t.Fatalf("429, 404 and a 301 are not answers; a 200 is: %+v", r)
	}
	if n := got["neverUp"]; n.Reloaded != 0 || len(n.Fetched) != 20 || !strings.Contains(n.Text, "Reload this page") || n.Action != "Reload" {
		t.Fatalf("a computer that never answers: %d looks, reloaded %d, text %q action %q", len(n.Fetched), n.Reloaded, n.Text, n.Action)
	}
	for _, d := range got["neverUp"].Delays {
		if d > 30000 || d < 2000 {
			t.Fatalf("a wait outside [2s,30s]: %v", got["neverUp"].Delays)
		}
	}
	if d := got["dismissedLong"]; d.Reloaded != 1 || !d.Hidden || len(d.Fetched) != 46 || d.Delays[len(d.Delays)-2] != 60000 {
		t.Fatalf("dismissed, 45 refusals then a 2xx: it keeps looking, once a minute after twenty, and reloads once: %d looks reloaded %d last waits %v", len(d.Fetched), d.Reloaded, d.Delays[len(d.Delays)-3:])
	}
	if d := got["giveUpThenDismiss"]; d.Reloaded != 1 || !d.Hidden {
		t.Fatalf("undismissed gave up; dismissing resumes the quiet looks and the 2xx reloads: %+v", d)
	}
	if d := got["hiddenTab"]; d.FetchedWhileHidden != 0 || d.Reloaded != 1 || len(d.Fetched) != 1 {
		t.Fatalf("a hidden tab makes no look; shown, it looks at once: %+v", d)
	}
	if n := got["neverUp"]; n.Hidden {
		t.Fatalf("an undismissed notice that gave up is not visible: %+v", n)
	}
	if d := got["dismissed"]; d.Reloaded != 0 || !d.Hidden || len(d.Fetched) < 3 {
		t.Fatalf("a dismissed notice stops looking: the reader is stranded when the computer returns: %+v", d)
	}
	if d := got["dismissedThenUp"]; d.Reloaded != 1 || !d.Hidden {
		t.Fatalf("dismissed, the computer returns: one quiet reload: %+v", d)
	}
	if d := got["dismissedExhausted"]; d.Reloaded != 0 || d.Hidden || d.Action != "Reload" {
		t.Fatalf("dismissed, answered, but the reload bound is spent: the card comes back with a Reload button: %+v", d)
	}
	if d := got["pageshow"]; d.Reloaded != 1 || len(d.Fetched) != 21 {
		t.Fatalf("a page restored from the bfcache looks again at once: %+v", d)
	}
	if r := got["retryAfter"]; len(r.Delays) < 2 || r.Delays[1] != 25000 {
		t.Fatalf("the server's Retry-After is the floor of the next wait: %v", r.Delays)
	}
	if s := got["noHint"]; s.Delays[0] != 5000 {
		t.Fatalf("no hint is five seconds: %v", s.Delays)
	}
	if s := got["signin"]; s.Reloaded != 0 || s.Action != "Sign in" || !strings.Contains(s.Text, "session has ended") || len(s.Fetched) != 2 {
		t.Fatalf("a 401 is a sign-in, never a reload: %+v", s)
	}
	if e := got["exhausted"]; e.Reloaded != 0 || len(e.Fetched) != 0 || e.Action != "Reload" {
		t.Fatalf("three reloads already made: the bound holds across reloads: %+v", e)
	}
	if e := got["stale"]; e.Reloaded != 1 || !strings.Contains(e.Store[key], `"n":1`) {
		t.Fatalf("a stored count older than 30 minutes is cleared: %+v", e)
	}
	if e := got["counted"]; e.Reloaded != 1 || !strings.Contains(e.Store[key], `"n":3`) {
		t.Fatalf("the third automatic reload is allowed and counted: %+v", e)
	}
	if e := got["noStore"]; e.Reloaded != 1 || !strings.HasPrefix(e.Replaced, "choirNoticeReload:") {
		t.Fatalf("without storage: one reload, marked in window.name: %+v", e)
	}
	if e := got["noStoreAgain"]; e.Reloaded != 0 || e.Action != "Reload" {
		t.Fatalf("without storage, a second automatic reload: %+v", e)
	}
	if e := got["noStoreUnwritable"]; e.Reloaded != 0 || e.Action != "Reload" {
		t.Fatalf("storage refused and the marker cannot be written: it reloaded anyway: %+v", e)
	}
	if e := got["noStoreTaken"]; e.Reloaded != 0 || e.Replaced != "" {
		t.Fatalf("window.name belongs to the app: do not overwrite it, do not reload: %+v", e)
	}
	if e := got["window"]; e.Reloaded != 1 || !strings.Contains(e.Store[key], `"n":2`) || !e.KeptFirst {
		t.Fatalf("a later reload moved the start of the window: %+v", e)
	}
	if e := got["status"]; e.Reloaded != 1 || len(e.Fetched) != 5 {
		t.Fatalf("statuses outside every rule are not answers: %+v", e)
	}
}

// (c) A computer on home: the probe route reaches its guest the same way, so
// automatic recovery fires there too; down, it is the typed non-2xx.
func TestTheProbeRouteReachesAHomeComputersGuest(t *testing.T) {
	e := noticeEnv(t)
	up := true
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, `{"error":"x","kind":"computer_unavailable"}`)
			return
		}
		if r.URL.Path != "/api/shell/bootstrap" {
			t.Errorf("the guest was probed at %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"from":"home-guest"}`)
	}))
	defer guest.Close()
	e.homeURLOverride(guest.URL)
	e.setRows(routerSites, row("computer-amy", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("amy", "primary", "computer-amy")
	probe := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := e.req("amy", "/api/shell/bootstrap")
		r.Header.Set("Accept", "application/json")
		e.h.HandleAPI(w, r)
		return w
	}
	if w := probe(); noticeProbeAction(w.Code) != probeReload || body(w)["from"] != "home-guest" {
		t.Fatalf("up: %d %s", w.Code, w.Body)
	}
	up = false
	if w := probe(); noticeProbeAction(w.Code) != probeWait {
		t.Fatalf("down: %d %s", w.Code, w.Body)
	}
}

// (d) The sign-in link is "/". For a person whose session ended, "/" is the
// public shell whatever host their computer is on: authentication fails before
// any computer is resolved, so no notice and no forward.
func TestSlashForAnEndedSessionIsThePublicShellForAnyComputer(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindUnavailable, 5, false)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", "choir_access=not-a-valid-token")
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	e.h.HandleComputerSurface(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "public-front-page") || strings.Contains(w.Body.String(), "choir-computer-notice") {
		t.Fatalf("/ with a lapsed session = %d %s", w.Code, w.Body)
	}
}

// The public page must be BEHIND the notice, not a blank field. The shell boots
// as the signed-in app when it sees the person's cookie, asks the computer for
// its bootstrap, and shows "bootstrap failed" over nothing (reproduced in a
// browser, see the change entry). The notice tells the shell, before it boots,
// to start as the public page; and its scrim is light enough to read through.
func TestTheNoticeTellsTheShellToBootPublicAndIsALightScrim(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindUnavailable, 5, false)
	body := e.surface("amy", "/", asNavigation).Body.String()
	flag := strings.Index(body, "window.__choirComputerDown=true")
	if flag < 0 {
		t.Fatalf("the notice does not tell the shell to start as the public page: %.400s", body)
	}
	// The permanent variant too: the shell must not boot the signed-in app.
	e.siteSays(403, siteforward.KindForbidden, 0, false)
	if !strings.Contains(e.surface("amy", "/", asNavigation).Body.String(), "window.__choirComputerDown=true") {
		t.Fatal("a permanent refusal leaves the shell booting the signed-in app")
	}
	m := regexp.MustCompile(`#choir-computer-notice\{[^}]*background:rgba\(0,0,0,([0-9.]+)\)`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no scrim found")
	}
	if a, _ := strconv.ParseFloat(m[1], 64); a > 0.2 {
		t.Fatalf("scrim alpha %v: the public page behind is not readable", a)
	}
}

// What the notice says for a wake that did not finish (the resolve path's
// computerWakeError, whose API body has no kind): each state reads as what it
// shows, title and detail, and the state wins over how the request ended.
func TestTheNoticeWordsAFailedWakeByTheComputersState(t *testing.T) {
	cases := []struct {
		state string
		err   error
		title string
		// detail must contain; never must not appear anywhere on the page.
		detail string
	}{
		{"stopped", errors.New("boom"), "Your computer did not start.", "Waking it has not worked yet."},
		{"hibernated", errors.New("boom"), "Your computer did not start.", "Waking it has not worked yet."},
		{"stopped", context.Canceled, "Your computer did not start.", "Waking it has not worked yet."},
		{"failed", errors.New("boom"), "Your computer stopped unexpectedly.", "Starting it again has not worked yet."},
		{"failed", context.DeadlineExceeded, "Your computer stopped unexpectedly.", "Starting it again has not worked yet."},
		{"degraded", errors.New("boom"), "Your computer is not answering well.", "It is running but not healthy."},
		{"booting", errors.New("boom"), "Your computer is starting.", "reload by itself"},
		{"stopping", context.Canceled, "Your computer is shutting down.", "This page keeps trying."},
		{"", context.Canceled, "Your computer is taking a while to answer.", "This page keeps trying."},
		{"", errors.New("lifecycle authority unavailable"), "Your computer cannot be reached right now.", "This page keeps trying."},
	}
	h := &Handler{cfg: &Config{}}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		h.writeComputerSurfaceResolveError(w, r, &computerWakeError{ComputerID: "c", State: c.state, Cause: "x", Err: c.err})
		body := w.Body.String()
		if !strings.Contains(body, c.title) || !strings.Contains(body, c.detail) {
			t.Errorf("state %q err %v: want %q / %q in %s", c.state, c.err, c.title, c.detail, body)
		}
		for _, never := range []string{"starts again by itself", "starting up", "restarts by itself"} {
			if strings.Contains(body, never) {
				t.Errorf("state %q: the page promises %q: %s", c.state, never, body)
			}
		}
	}
}

// The flag must run before the shell boots. The shell's own scripts are module
// scripts (deferred until the document is parsed), so a flag script anywhere in
// the body runs first. This reads the REAL shell source and fails if it ever
// carries a classic or async script ahead of the flag.
func TestTheFlagScriptRunsBeforeEveryShellScript(t *testing.T) {
	shell, err := os.ReadFile("../../frontend/index.html")
	if err != nil {
		t.Fatal(err)
	}
	out := string(injectNotice(shell, noticeForKind(siteforward.KindUnavailable, 5)))
	flag := strings.Index(out, "window.__choirComputerDown=true")
	if flag < 0 {
		t.Fatal("no flag")
	}
	tags := regexp.MustCompile(`<script[^>]*>`).FindAllStringIndex(out, -1)
	seen := 0
	for _, ix := range tags {
		if ix[0] > flag {
			continue
		}
		tag := out[ix[0]:ix[1]]
		if ix[1] == flag { // the notice's own flag script
			continue
		}
		seen++
		if !strings.Contains(tag, `type="module"`) && !strings.Contains(tag, "defer") || strings.Contains(tag, "async") {
			t.Fatalf("a shell script that runs before the flag: %s", tag)
		}
	}
	if seen == 0 {
		t.Fatal("found no shell script ahead of the flag: the check proves nothing")
	}
}

// Self-reload, with the real proxy and a cookie session: the computer is down
// and a navigation gets the notice; the probe gets typed non-2xx answers; the
// computer comes back and the probe gets its 2xx; the notice page's own script,
// given exactly those statuses, calls location.reload() once and not before.
// (Skips where node is absent; the status sequence is asserted in Go either way.)
func TestSelfReloadWithACookieSessionFixture(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindUnavailable, 5, false)
	nav := e.surface("amy", "/", asNavigation)
	requireNoticePage(t, "down", nav, "public-front-page")
	probe := func() int {
		w := httptest.NewRecorder()
		r := e.req("amy", "/api/shell/bootstrap")
		r.Header.Set("Accept", "application/json")
		e.h.HandleAPI(w, r)
		return w.Code
	}
	var statuses []int
	statuses = append(statuses, probe(), probe())
	e.h.placementRouter().siteHTTP.DialContext = e.siteDial
	e.h.placementRouter().siteHTTP.CloseIdleConnections()
	statuses = append(statuses, probe())
	for i, s := range statuses[:2] {
		if noticeProbeAction(s) != probeWait {
			t.Fatalf("look %d with the computer down = %d", i, s)
		}
	}
	if noticeProbeAction(statuses[2]) != probeReload {
		t.Fatalf("with the computer up the probe = %d, want a 2xx", statuses[2])
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH: the page's script was not run against these statuses")
	}
	// The script as the page carries it (the second <script> block).
	page := nav.Body.String()
	i := strings.LastIndex(page, "<script>")
	j := strings.LastIndex(page, "</script>")
	script, _ := json.Marshal(page[i+len("<script>") : j])
	sj, _ := json.Marshal(statuses)
	js := `const SCRIPT=` + string(script) + `;const statuses=` + string(sj) + `;
let reloaded=0,i=0,timers=[],text='',tid=0;
const box={hidden:false,getAttribute:()=>'5',querySelector:()=>({set textContent(v){text=v}})};
const el={addEventListener(){},hidden:true};
const g={document:{getElementById:id=>id==='choir-computer-notice'?box:el,addEventListener(){}},location:{reload(){reloaded++},assign(){}},
 window:{name:''},sessionStorage:(()=>{const s={};return{setItem:(k,v)=>{s[k]=String(v)},getItem:k=>k in s?s[k]:null,removeItem:k=>{delete s[k]}}})(),Date,JSON,parseInt,Math,
 setTimeout:(f,ms)=>{const id=++tid;if(ms!==10000)timers.push({id,f});return id},clearTimeout:(id)=>{const k=timers.findIndex(t=>t.id===id);if(k>=0)timers.splice(k,1)},fetch:async()=>({status:statuses[i++],headers:{get:()=>null}})};
new Function(...Object.keys(g),SCRIPT)(...Object.values(g));
(async()=>{const seen=[];for(let n=0;n<10&&timers.length;n++){timers.shift().f();await new Promise(r=>setImmediate(r));await new Promise(r=>setImmediate(r));seen.push(reloaded);}console.log(JSON.stringify({seen,reloaded}));})();`
	path := filepath.Join(t.TempDir(), "selfreload.js")
	if err := os.WriteFile(path, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		Seen     []int `json:"seen"`
		Reloaded int   `json:"reloaded"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Reloaded != 1 || len(got.Seen) != 3 || got.Seen[0] != 0 || got.Seen[1] != 0 || got.Seen[2] != 1 {
		t.Fatalf("the page reloads exactly when the computer answers: %s", out)
	}
}
