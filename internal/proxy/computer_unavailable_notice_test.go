package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
		if w.Header().Get("Retry-After") != "" || strings.Contains(body, "setTimeout(probe") || strings.Contains(body, "Retrying") {
			t.Fatalf("%s: a permanent refusal is retried: %.300s", label, body)
		}
	} else if w.Header().Get("Retry-After") == "" || !strings.Contains(body, "setTimeout(probe") {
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

// TestTheNoticeScriptRuns executes the page's script under node with a stub
// document, fetch and timers: the waits honour the server and back off, a 5xx
// or 429 is not an answer, anything else reloads, a dismissed notice never
// retries, and it gives up after maxAttempts. node is not in the Go dev shell
// (flake.nix), so where it is absent this is skipped and says so.
func TestTheNoticeScriptRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH (not in the nix dev shell): the notice script was not executed")
	}
	harness := `
function run(name, statuses, opts) {
  opts = opts || {};
  const delays = []; let reloaded = 0, fetched = [], i = 0, hidden = false, clicks = [], text = '';
  const st = { set textContent(v) { text = v; }, get textContent() { return text; } };
  const box = { get hidden() { return hidden; }, set hidden(v) { hidden = v; }, getAttribute: () => String(opts.retry === undefined ? 3 : opts.retry), querySelector: () => st };
  const btn = { addEventListener(_, f) { clicks.push(f); } };
  const timers = [];
  const g = {
    document: { getElementById: id => id === 'choir-computer-notice' ? box : btn, addEventListener() {} },
    location: { reload() { reloaded++; } },
    setTimeout: (f, ms) => { delays.push(ms); timers.push(f); },
    fetch: async (url, o) => { fetched.push(url + ' ' + o.method + ' ' + o.headers.Accept); const s = statuses[Math.min(i++, statuses.length - 1)]; return { status: s, headers: { get: () => opts.retryAfter ? String(opts.retryAfter) : null } }; },
    parseInt, Math,
  };
  new Function(...Object.keys(g), SCRIPT)(...Object.values(g));
  return (async () => {
    for (let n = 0; n < 40 && timers.length; n++) {
      if (opts.dismissAfter === n) clicks[0]();
      const f = timers.shift(); f(); await new Promise(r => setImmediate(r)); await new Promise(r => setImmediate(r));
    }
    return { name, delays, reloaded, fetched, text, hidden };
  })();
}
(async () => {
  const out = {};
  out.answers = await run('answers', [503, 503, 200]);
  out.refuses = await run('429', [429, 200]);
  out.neverUp = await run('never', [503]);
  out.dismissed = await run('dismissed', [503], { dismissAfter: 1 });
  out.retryAfter = await run('retry-after', [503, 200], { retry: 3, retryAfter: 25 });
  out.slow = await run('floor', [200], { retry: 0 });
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
		Delays   []int    `json:"delays"`
		Reloaded int      `json:"reloaded"`
		Fetched  []string `json:"fetched"`
		Hidden   bool     `json:"hidden"`
		Text     string   `json:"text"`
	}
	var got map[string]result
	if err := json.Unmarshal(outb, &got); err != nil {
		t.Fatalf("%v: %s", err, outb)
	}
	if a := got["answers"]; a.Reloaded != 1 || len(a.Fetched) != 3 || a.Delays[0] != 3000 || a.Delays[1] <= a.Delays[0] || a.Delays[2] <= a.Delays[1] ||
		a.Fetched[0] != "/api/shell/bootstrap GET application/json" {
		t.Fatalf("a computer that answers on the third look: %+v", a)
	}
	if r := got["refuses"]; r.Reloaded != 1 || len(r.Fetched) != 2 {
		t.Fatalf("429 is not an answer, then 200 is: %+v", r)
	}
	if n := got["neverUp"]; n.Reloaded != 0 || len(n.Fetched) != 20 || !strings.Contains(n.Text, "Reload this page") {
		t.Fatalf("a computer that never answers: %d looks, reloaded %d, text %q", len(n.Fetched), n.Reloaded, n.Text)
	}
	for _, d := range got["neverUp"].Delays {
		if d > 30000 || d < 2000 {
			t.Fatalf("a wait outside [2s,30s]: %v", got["neverUp"].Delays)
		}
	}
	if d := got["dismissed"]; d.Reloaded != 0 || !d.Hidden || len(d.Fetched) > 1 {
		t.Fatalf("a dismissed notice kept retrying: %+v", d)
	}
	if r := got["retryAfter"]; len(r.Delays) < 2 || r.Delays[1] != 25000 {
		t.Fatalf("the server's Retry-After is the floor of the next wait: %v", r.Delays)
	}
	if s := got["slow"]; s.Delays[0] != 5000 {
		t.Fatalf("no hint is five seconds: %v", s.Delays)
	}
}
