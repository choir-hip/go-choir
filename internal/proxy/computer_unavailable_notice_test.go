package proxy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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
	if w.Header().Get("Retry-After") == "" {
		t.Fatalf("%s: no Retry-After", label)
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
		// fetchStatus and fetchKind are what an API caller must still get.
		fetchStatus int
		fetchKind   string
	}{
		{"unavailable", 503, siteforward.KindUnavailable, 5, false, 503, siteforward.KindUnavailable},
		{"starting", 503, siteforward.KindStarting, 3, false, 503, siteforward.KindStarting},
		{"stale", 409, siteforward.KindStale, 0, true, 503, routeKindStale},
		{"forbidden", 403, siteforward.KindForbidden, 0, false, 403, siteforward.KindForbidden},
		{"bad_path", 400, siteforward.KindBadPath, 0, false, 400, siteforward.KindBadPath},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			e := noticeEnv(t)
			e.placeOnSite("amy")
			e.siteSays(k.status, k.kind, k.retry, k.stale)

			requireNoticePage(t, k.name, e.surface("amy", "/", asNavigation), "public-front-page")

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
// promises are pinned in the page: it waits what the server said (not less than
// two seconds), backs off, stops, can be dismissed, probes with a fetch (which
// the proxy answers with JSON, so a 200 means the computer answered), and
// reloads only then.
func TestTheNoticeScriptRetriesBacksOffStopsAndDismisses(t *testing.T) {
	e := noticeEnv(t)
	e.placeOnSite("amy")
	e.siteSays(503, siteforward.KindStarting, 3, false)
	body := e.surface("amy", "/", asNavigation).Body.String()
	for _, want := range []string{
		`data-retry="3"`, "Retry-After", "Math.min", "maxAttempts", "location.reload()", "method:'HEAD'",
		"choir-computer-notice-dismiss", `aria-live`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("notice page lacks %q", want)
		}
	}
	if strings.Contains(body, "http-equiv") {
		t.Error("a meta refresh would reload under a reader who dismissed the notice")
	}
}
