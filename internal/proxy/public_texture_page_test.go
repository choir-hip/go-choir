package proxy

// GET /pub/texture/<slug>[/v<n>] for a signed-out reader: the desktop shell, with the
// story in it. Failure list:
//  P1  a signed-out GET has the story's title, canonical link, Open Graph and Twitter tags,
//      JSON-LD and article text, and still the desktop's script and #app; one <title>.
//      The article and its style are inside <noscript>, so a browser with scripts is unchanged.
//      Without scripts the desktop's empty, screen-tall #app is hidden, so the article is not
//      below a blank first screen.
//  P2  a pinned /v<n> asks for that version and names it as canonical.
//  P3  an unknown slug or version is 404 with the desktop shell (the app still opens).
//  P4  corpusd failing, slow past the deadline, refusing the html export, or answering
//      something that is not a publication page leaves the plain shell, 200, as before.
//  P5  a signed-in request is the computer surface as before; the publication is not fetched.
//  P6  HEAD has the same status and headers and no body; other methods answer as before.
//  P7  words in a story that look like markup stay words.
//  P8  other paths (/, /pub/texture/, deeper paths, other packages' /pub/) are unchanged.
//  P9  with no desktop shell the answer is as before.
//  P10 the real corpusd renderer's page is what is read (a change to its markup fails here).
//  P11 when a root Exact 3 build (routes.json base="/") is installed, both signed-out and signed-in
//      GET/HEAD /pub/texture/<slug>[/v<n>] serve Exact 3 shell.html + SSR head/noscript without dialing
//      the guest VM; signed-out 404 stays 404, signed-in 404 (private doc) returns 200 shell_only, and
//      a podcast-scoped API key still receives 403.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

const desktopShell = `<!DOCTYPE html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <title>Choir</title>
    <script type="module" crossorigin src="/assets/index-abc.js"></script>
    <link rel="stylesheet" href="/assets/index.css">
  </head>
  <body>
    <div id="app"></div>
  </body>
</html>
`

// exportPage has the shape corpusd's renderPublicationHTML writes.
func exportPage(title, canonical, body string) string {
	return `<!doctype html>
<html><head><meta charset="utf-8"><title>` + title + `</title><link rel="canonical" href="` + canonical + `"><meta name="generator" content="Choir">` +
		`<meta property="og:type" content="article"><meta property="og:title" content="` + title + `"><meta property="og:url" content="` + canonical + `">` +
		`<meta name="twitter:card" content="summary"><meta name="twitter:title" content="` + title + `">` +
		`<meta name="choir-export-profile" content="p"><script type="application/json" id="choir-export-profile">{"id":"p"}</script>` +
		`<style>body{margin:0}.texture-publication{max-width:720px}</style>` +
		`<script type="application/ld+json">{"@type":"CreativeWork","url":"` + canonical + `"}</script>` +
		`<script type="application/json" id="choir-source-manifest">{"private":"not-for-the-page"}</script>` +
		`</head><body><article class="texture-publication"><h1>` + title + `</h1><p>` + body + `</p></article></body></html>
`
}

type publicPage struct {
	handler *Handler
	mux     *server.Server
	mu      sync.Mutex
	routes  []string
	answer  func(w http.ResponseWriter, route string)
}

func newPublicPage(t *testing.T) (*publicPage, func() []string) {
	t.Helper()
	handler, _, _ := testProxyEnv(t)
	p := &publicPage{handler: handler}
	p.answer = func(w http.ResponseWriter, route string) {
		content := ""
		switch route {
		case "/pub/texture/tide":
			content = exportPage("The long tide", "https://choir.news/pub/texture/tide", "Second reading of the tide.")
		case "/pub/texture/tide/v1":
			content = exportPage("The long tide", "https://choir.news/pub/texture/tide/v1", "First reading of the tide.")
		default:
			http.NotFound(w, nil)
			return
		}
		_ = json.NewEncoder(w).Encode(platform.PublicationExport{RoutePath: route, Format: "html", Content: content})
	}
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/publications/export" || r.URL.Query().Get("format") != "html" || r.Header.Get("X-Internal-Caller") != "true" {
			t.Errorf("corpusd request %s %v", r.URL.String(), r.Header.Get("X-Internal-Caller"))
		}
		p.mu.Lock()
		p.routes = append(p.routes, r.URL.Query().Get("route"))
		answer := p.answer
		p.mu.Unlock()
		answer(w, r.URL.Query().Get("route"))
	}))
	t.Cleanup(corpusd.Close)
	shell := t.TempDir()
	writeFile(t, filepath.Join(shell, "index.html"), desktopShell)
	handler.cfg.PlatformShellRoot = shell
	handler.cfg.CorpusdURL = corpusd.URL
	p.mux = server.NewServer("proxy-test", "0")
	RegisterRoutes(p.mux, handler)
	return p, func() []string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return append([]string(nil), p.routes...)
	}
}

func serve(mux http.Handler, method, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// outsideNoscript is the page as a browser with scripts reads it.
func outsideNoscript(t *testing.T, page string) string {
	t.Helper()
	start := strings.Index(page, "<noscript>")
	end := strings.Index(page, "</noscript>")
	if start < 0 || end < start || strings.Count(page, "<noscript>") != 1 || strings.Count(page, "</noscript>") != 1 {
		t.Fatalf("no single noscript block:\n%s", page)
	}
	return page[:start] + page[end+len("</noscript>"):]
}

func wantAll(t *testing.T, page string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %q:\n%s", want, page)
		}
	}
}

func TestPublicTexturePageCarriesTheStory(t *testing.T) {
	p, routes := newPublicPage(t)
	for _, target := range []string{"/pub/texture/tide", "/pub/texture/tide/", "/pub/texture/tide?utm=x"} {
		rec := serve(p.mux, http.MethodGet, target)
		page := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", target, rec.Code, page)
		}
		if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Fatalf("content type %q", got)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("cache %q", rec.Header().Get("Cache-Control"))
		}
		wantAll(t, page,
			`<title>The long tide</title>`,
			`<link rel="canonical" href="https://choir.news/pub/texture/tide"/>`,
			`<meta property="og:title" content="The long tide"/>`,
			`<meta property="og:url" content="https://choir.news/pub/texture/tide"/>`,
			`<meta property="og:type" content="article"/>`,
			`<meta name="twitter:title" content="The long tide"/>`,
			`<script type="application/ld+json">{"@type":"CreativeWork","url":"https://choir.news/pub/texture/tide"}</script>`,
			`Second reading of the tide.`,
			`#app{display:none!important}`,
		)
		if n := strings.Count(page, "<title>"); n != 1 {
			t.Fatalf("%d titles", n)
		}
		if strings.Contains(page, "not-for-the-page") || strings.Contains(page, "choir-export-profile") {
			t.Fatalf("export's own records are in the page:\n%s", page)
		}
		scripted := outsideNoscript(t, page)
		wantAll(t, scripted, `<script type="module" crossorigin src="/assets/index-abc.js"></script>`, `<div id="app"></div>`, `<link rel="stylesheet" href="/assets/index.css">`)
		for _, hidden := range []string{"Second reading", "texture-publication", "<style>"} {
			if strings.Contains(scripted, hidden) {
				t.Fatalf("%q is outside noscript:\n%s", hidden, scripted)
			}
		}
	}
	for _, route := range routes() {
		if route != "/pub/texture/tide" {
			t.Fatalf("corpusd was asked for %q", route)
		}
	}
}

func TestPublicTexturePagePinnedVersion(t *testing.T) {
	p, routes := newPublicPage(t)
	rec := serve(p.mux, http.MethodGet, "/pub/texture/tide/v1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	wantAll(t, rec.Body.String(), "First reading of the tide.", `<link rel="canonical" href="https://choir.news/pub/texture/tide/v1"/>`)
	if got := routes(); len(got) != 1 || got[0] != "/pub/texture/tide/v1" {
		t.Fatalf("asked %v", got)
	}
}

func TestPublicTexturePageUnknownIsNotFound(t *testing.T) {
	p, _ := newPublicPage(t)
	for _, target := range []string{"/pub/texture/nothing", "/pub/texture/tide/v9"} {
		rec := serve(p.mux, http.MethodGet, target)
		if rec.Code != http.StatusNotFound || rec.Body.String() != desktopShell {
			t.Fatalf("%s: status=%d body=%s", target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Type") != "text/html; charset=utf-8" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: headers %v", target, rec.Header())
		}
	}
}

func TestPublicTexturePageFailsToThePlainShell(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter, string){
		"corpusd error": func(w http.ResponseWriter, _ string) { http.Error(w, "boom", http.StatusInternalServerError) },
		"export refused": func(w http.ResponseWriter, _ string) {
			http.Error(w, `{"error":"export format html is not allowed by publication policy"}`, http.StatusBadRequest)
		},
		"not a publication page": func(w http.ResponseWriter, _ string) {
			_ = json.NewEncoder(w).Encode(platform.PublicationExport{Content: "<html><body>other</body></html>"})
		},
		"slow": func(w http.ResponseWriter, _ string) { time.Sleep(300 * time.Millisecond) },
	} {
		p, _ := newPublicPage(t)
		p.answer = answer
		p.handler.publicPageTimeout = 50 * time.Millisecond
		rec := serve(p.mux, http.MethodGet, "/pub/texture/tide")
		if rec.Code != http.StatusOK || rec.Body.String() != desktopShell {
			t.Fatalf("%s: status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: cache %q", name, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestPublicTexturePageLeavesSignedInRequestsAlone(t *testing.T) {
	var guestPaths atomic.Value
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestPaths.Store(r.URL.Path)
		_, _ = w.Write([]byte("guest-surface"))
	}))
	defer guest.Close()
	p, routes := newPublicPage(t)
	handler, privateKey, _, authStore := testProxyEnvWithAuthStore(t)
	if _, err := authStore.CreateUser("owner-a", "owner-a@example.com"); err != nil {
		t.Fatal(err)
	}
	handler.cfg.PlatformShellRoot = p.handler.cfg.PlatformShellRoot
	handler.cfg.CorpusdURL = p.handler.cfg.CorpusdURL
	handler.cfg.ComputerURL = guest.URL
	cookie := &http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(privateKey, "owner-a")}

	mux := server.NewServer("proxy-test", "0")
	RegisterRoutes(mux, handler)
	through := serve(mux, http.MethodGet, "/pub/texture/tide", cookie)
	req := httptest.NewRequest(http.MethodGet, "/pub/texture/tide", nil)
	req.AddCookie(cookie)
	direct := httptest.NewRecorder()
	handler.HandleComputerSurface(direct, req)
	if through.Code != direct.Code || through.Body.String() != direct.Body.String() {
		t.Fatalf("signed in: %d %q, the computer surface answers %d %q", through.Code, through.Body.String(), direct.Code, direct.Body.String())
	}
	if got := routes(); len(got) != 0 {
		t.Fatalf("a signed-in request fetched the publication: %v", got)
	}
	if strings.Contains(through.Body.String(), "long tide") {
		t.Fatalf("signed-in answer was rewritten: %s", through.Body.String())
	}
}

func TestPublicTexturePageMethods(t *testing.T) {
	p, _ := newPublicPage(t)
	get := serve(p.mux, http.MethodGet, "/pub/texture/tide")
	head := serve(p.mux, http.MethodHead, "/pub/texture/tide")
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") || head.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD status=%d len=%q body=%d, GET len=%q", head.Code, head.Header().Get("Content-Length"), head.Body.Len(), get.Header().Get("Content-Length"))
	}
	if rec := serve(p.mux, http.MethodHead, "/pub/texture/nothing"); rec.Code != http.StatusNotFound || rec.Body.Len() != 0 {
		t.Fatalf("HEAD unknown: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := serve(p.mux, http.MethodPost, "/pub/texture/tide"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status=%d", rec.Code)
	}
}

func TestPublicTexturePageOtherPathsUnchanged(t *testing.T) {
	p, routes := newPublicPage(t)
	for _, target := range []string{
		"/", "/pub/texture/", "/pub/texture/tide/v0", "/pub/texture/tide/latest", "/pub/texture/tide/v1/x",
		"/pub/other/tide", "/pub/texture/a%5cb", "/pub/texture/a%00",
	} {
		rec := serve(p.mux, http.MethodGet, target)
		if rec.Code != http.StatusOK || rec.Body.String() != desktopShell {
			t.Fatalf("%s: status=%d body=%s", target, rec.Code, rec.Body.String())
		}
	}
	if got := routes(); len(got) != 0 {
		t.Fatalf("corpusd was asked: %v", got)
	}
}

func TestPublicTexturePageWithoutAShell(t *testing.T) {
	p, _ := newPublicPage(t)
	p.handler.cfg.PlatformShellRoot = ""
	rec := serve(p.mux, http.MethodGet, "/pub/texture/tide")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// The page corpusd really renders, from a real publication.
func TestPublicTexturePageFromTheRealRenderer(t *testing.T) {
	root := t.TempDir()
	control, err := dbx.OpenPostgres(dbxtest.PostgresDSN(t), dbx.PGOptions{})
	if err != nil {
		t.Fatal(err)
	}
	graph, err := dbx.OpenPostgres(dbxtest.PostgresDSN(t), dbx.PGOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := platform.NewStore(control, graph)
	if err := store.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := platform.NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "platform-signing.key"))
	corpusd := httptest.NewServer(http.HandlerFunc(platform.NewHandler(service).HandleInternalExportPublication))
	t.Cleanup(corpusd.Close)

	const title = `Tide </title></noscript><script>alert("t")</script> tables`
	publish := func(revision int, content string) *platform.PublishTextureResponse {
		t.Helper()
		resp, err := service.PublishTexture(context.Background(), platform.PublishTextureRequest{
			OwnerID: "owner-a", RequestedBy: "owner-a", SourceDocID: "doc-tide",
			SourceRevisionID: "doc-tide-rev-" + string(rune('0'+revision)), RevisionNumber: revision,
			Title: title, Content: content, PublishMode: platform.PublishModeOwner,
		})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	first := publish(1, "# Harbor\n\nThe **first** reading </noscript><script>alert(1)</script>\n\n[source](javascript:alert(2))")
	publish(2, "# Harbor\n\nThe **second** reading, with a [chart](https://example.org/chart).")

	p, _ := newPublicPage(t)
	p.handler.cfg.CorpusdURL = corpusd.URL
	bare := serve(p.mux, http.MethodGet, first.RoutePath)
	pinned := serve(p.mux, http.MethodGet, first.RoutePath+"/v1")
	for name, c := range map[string]struct {
		rec            *httptest.ResponseRecorder
		route, reading string
	}{
		"latest": {bare, first.RoutePath, "<strong>second</strong> reading"},
		"pinned": {pinned, first.RoutePath + "/v1", "<strong>first</strong> reading"},
	} {
		page := c.rec.Body.String()
		if c.rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", name, c.rec.Code, page)
		}
		canonical := "https://choir.news" + c.route
		wantAll(t, page,
			`<link rel="canonical" href="`+canonical+`"/>`,
			`<meta property="og:url" content="`+canonical+`"/>`,
			`<meta property="og:type" content="article"/>`,
			`<meta property="og:title" content="Tide &lt;/title&gt;&lt;/noscript&gt;&lt;script&gt;alert(&#34;t&#34;)&lt;/script&gt; tables"/>`,
			`<script type="application/ld+json">`,
			`<article class="texture-publication">`,
			c.reading,
		)
		scripted := outsideNoscript(t, page)
		for _, live := range []string{"<script>alert", "javascript:alert"} {
			if strings.Contains(scripted, live) {
				t.Fatalf("%s: story words are live markup (%q):\n%s", name, live, scripted)
			}
		}
		if n := strings.Count(page, "<title>"); n != 1 {
			t.Fatalf("%s: %d titles", name, n)
		}
	}
	if rec := serve(p.mux, http.MethodGet, first.RoutePath+"/v3"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown version: status=%d", rec.Code)
	}
	if rec := serve(p.mux, http.MethodGet, "/pub/texture/no-such-story"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown slug: status=%d", rec.Code)
	}
}

func TestExact3PublicStory(t *testing.T) {
	p, routes := newPublicPage(t)
	dir := t.TempDir()
	p.handler.cfg.Exact3WebRoot = dir
	shell := strings.ReplaceAll(desktopShell, "/assets/", "/exact3/assets/")
	writeFile(t, filepath.Join(dir, exactWebShell), shell)
	for _, tc := range []struct{ suffix, body string }{{"", "Second reading"}, {"/v1", "First reading"}} {
		route := "/pub/texture/tide" + tc.suffix
		rec := serve(p.mux, "GET", "/exact3"+route)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(rec.Code, rec.Header())
		}
		wantAll(t, rec.Body.String(), "<noscript><style>body>:not(noscript)", tc.body, "https://choir.news"+route, "/exact3/assets/index-abc.js")
		if strings.Contains(outsideNoscript(t, rec.Body.String()), tc.body) {
			t.Fatal("scripted page duplicated article")
		}
		head := serve(p.mux, "HEAD", "/exact3"+route)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != rec.Header().Get("Content-Length") {
			t.Fatal("wrong HEAD")
		}
	}
	if rec := serve(p.mux, "GET", "/exact3/pub/texture/unknown"); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
	if rec := serve(p.mux, "POST", "/exact3/pub/texture/tide"); rec.Code != 405 {
		t.Fatal(rec.Code)
	}
	if len(routes()) != 5 {
		t.Fatal(routes())
	}
}

func TestRootExact3PublicTexturePageSignedOutSignedInAndScopedKey(t *testing.T) {
	var guestHits atomic.Int32
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestHits.Add(1)
		_, _ = w.Write([]byte("guest-surface"))
	}))
	defer guest.Close()
	ownership := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id": "computer-a", "desktop_id": "primary", "user_id": "owner-a",
			"state": "active", "computer_url": guest.URL,
		})
	}))
	defer ownership.Close()

	p, routes := newPublicPage(t)
	handler, privateKey, _, authStore := testProxyEnvWithAuthStore(t)
	if _, err := authStore.CreateUser("owner-a", "owner-a@example.com"); err != nil {
		t.Fatal(err)
	}
	handler.cfg.PlatformShellRoot = p.handler.cfg.PlatformShellRoot
	handler.cfg.CorpusdURL = p.handler.cfg.CorpusdURL
	handler.vmctlClient = vmctl.NewClient(ownership.URL)

	exact3Dir := t.TempDir()
	exact3Shell := `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><base href="/"><title>Choir Exact3</title><script src="/exact-app.aabbccddeeff.js"></script></head><body><div id="exact-root">exact3</div></body></html>`
	writeFile(t, filepath.Join(exact3Dir, exactWebShell), exact3Shell)
	writeFile(t, filepath.Join(exact3Dir, "index.html"), exact3Shell)
	writeFile(t, filepath.Join(exact3Dir, "routes.json"), `{"base":"/","files":{"exact-app.aabbccddeeff.js":"exact-app.aabbccddeeff.js"}}`)
	handler.cfg.Exact3WebRoot = exact3Dir

	mux := server.NewServer("proxy-test", "0")
	RegisterRoutes(mux, handler)

	// Signed-out public story (bare + pinned version) gets 200 with Exact 3 shell + SSR head & noscript.
	for _, tc := range []struct{ route, body string }{
		{"/pub/texture/tide", "Second reading of the tide."},
		{"/pub/texture/tide/v1", "First reading of the tide."},
	} {
		rec := serve(mux, http.MethodGet, tc.route)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("signed-out %s: status=%d headers=%v", tc.route, rec.Code, rec.Header())
		}
		wantAll(t, rec.Body.String(), "<noscript><style>body>:not(noscript)", tc.body, "https://choir.news"+tc.route, "/exact-app.aabbccddeeff.js")
		if strings.Contains(outsideNoscript(t, rec.Body.String()), tc.body) {
			t.Fatalf("signed-out %s: duplicated article outside noscript", tc.route)
		}
		head := serve(mux, http.MethodHead, tc.route)
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != rec.Header().Get("Content-Length") {
			t.Fatalf("signed-out HEAD %s: status=%d len=%q", tc.route, head.Code, head.Header().Get("Content-Length"))
		}
	}

	// Signed-out unknown slug stays 404 with Exact 3 shell.
	rec404 := serve(mux, http.MethodGet, "/pub/texture/private-or-missing")
	if rec404.Code != http.StatusNotFound || rec404.Body.String() != exact3Shell {
		t.Fatalf("signed-out 404: status=%d body=%q", rec404.Code, rec404.Body.String())
	}

	// Signed-in (JWT cookie) public story gets 200 with Exact 3 shell + SSR (never dials guest).
	cookie := &http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(privateKey, "owner-a")}
	recInPub := serve(mux, http.MethodGet, "/pub/texture/tide", cookie)
	if recInPub.Code != http.StatusOK || recInPub.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("signed-in public story: status=%d headers=%v", recInPub.Code, recInPub.Header())
	}
	wantAll(t, recInPub.Body.String(), "<noscript><style>body>:not(noscript)", "Second reading of the tide.", "/exact-app.aabbccddeeff.js")

	// Signed-in private/unlisted story (public export returns 404) gets 200 with Exact 3 shell so the app resolves it via authenticated API.
	recInPriv := serve(mux, http.MethodGet, "/pub/texture/owner-private-draft", cookie)
	if recInPriv.Code != http.StatusOK || recInPriv.Body.String() != exact3Shell {
		t.Fatalf("signed-in private story: status=%d body=%q", recInPriv.Code, recInPriv.Body.String())
	}
	if guestHits.Load() != 0 {
		t.Fatalf("root Exact 3 /pub/texture/ dialed guest %d times", guestHits.Load())
	}

	// Podcast-scoped API key MUST still receive 403 and NOT fetch corpusd.
	routesBefore := len(routes())
	handler.SetAPIKeyValidator(scopedKeys{scopes: podcastOnly})
	reqKey := httptest.NewRequest(http.MethodGet, "/pub/texture/tide", nil)
	reqKey.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
	recKey := httptest.NewRecorder()
	mux.ServeHTTP(recKey, reqKey)
	if recKey.Code != http.StatusForbidden {
		t.Fatalf("podcast key /pub/texture/tide: status=%d body=%q want 403", recKey.Code, recKey.Body.String())
	}
	if len(routes()) != routesBefore {
		t.Fatalf("podcast key fetched corpusd: %v", routes())
	}

	// POST still returns 405.
	if rec := serve(mux, http.MethodPost, "/pub/texture/tide"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /pub/texture/tide: status=%d", rec.Code)
	}

	// Legacy base="/exact3/" falls back to existing behavior (signed-in reaches guest).
	writeFile(t, filepath.Join(exact3Dir, "routes.json"), `{"base":"/exact3/","files":{"exact-app.aabbccddeeff.js":"exact-app.aabbccddeeff.js"}}`)
	recLegacyIn := serve(mux, http.MethodGet, "/pub/texture/tide", cookie)
	if recLegacyIn.Code != http.StatusOK || recLegacyIn.Body.String() != "guest-surface" || guestHits.Load() != 1 {
		t.Fatalf("legacy signed-in /pub/texture/tide: status=%d body=%q guestHits=%d", recLegacyIn.Code, recLegacyIn.Body.String(), guestHits.Load())
	}
}
