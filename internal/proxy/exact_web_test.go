package proxy

// The /exact/ static site (the Exact Web build) beside the Svelte desktop. Failure list:
//  X1  /exact (no slash) redirects to /exact/ and keeps the query; it is never the Svelte shell.
//  X2  /exact/ is index.html, or shell.html with no index.html, never cached, with no sign-in.
//  X3  a page address (/exact/p/**, /exact/pub/**, any other path with no extension) is shell.html, 200,
//      never cached, even when the address ends in a dotted file name.
//  X4  files routes.json names by their content are immutable; other names are revalidated (ETag, 304,
//      a new ETag for new bytes, no mtime validator: a deploy's copied files all carry the same epoch
//      mtime); shell.html, index.html and app.version.json are never cached.
//  X5  each file kind goes with its media type (wasm, plan, mjs, manifest, …) and nosniff.
//  X6  `..`, backslash, NUL and dot files are 404, decoded or encoded; no file outside the root is read.
//  X7  a symlink that leaves the root is 404.
//  X8  a missing file with an extension outside p/ and pub/ is 404, never the shell, never cached.
//  X9  no build installed (no root, or no shell.html) is a clean 404, and / still serves the Svelte shell.
//  X10 only GET and HEAD; HEAD has the headers and no body.
//  X11 /exact/ takes nothing from /, /assets/, /api/ or look-alike paths such as /exactly.
//  X12 /exact3/ serves its own installed build by the same rules (redirect, index, page shell, immutable
//      names, manifest type); neither /exact/ nor /exact3/ ever answers with the other's files.
//  X13 either build may be missing: its own path is 404 and the other one, and /, still answer.
//  X14 a root Exact 3 build (routes.json base="/") serves /, SPA routes, p/*, pub/*, immutable assets,
//      no-store HTML/app.version.json, 404 on missing extensioned files/dot-files/traversal/symlinks,
//      and only GET/HEAD.
//  X15 when a root Exact 3 build is active, /exact3 and /exact3/<rest> return 308 Permanent Redirect
//      (no-store) to / and /<rest> preserving query, never open-redirecting off-origin; non-GET/HEAD is 405.
//  X16 zero-downtime cutover and rollback: a legacy base="/exact3/" build leaves / on Svelte and serves
//      /exact3/; swapping routes.json base to "/" cuts over atomically; swapping back rolls back;
//      /exact/*, /api/*, /auth/*, /health, /provider/*, /internal/*, /mesm-tts/* are unaffected.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/server"
)

const exactSecret = "outside-the-root-secret"

type exactSite struct {
	handler *Handler
	mux     *server.Server
	root    string
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newExactSite(t *testing.T) *exactSite {
	t.Helper()
	handler, _, _ := testProxyEnv(t)
	base := t.TempDir()
	root := filepath.Join(base, "exact-current")
	for name, body := range map[string]string{
		"index.html":                      "<html>exact-index</html>",
		"shell.html":                      "<html>exact-shell</html>",
		"app-CdRtpDsb.js":                 "app-js",
		"style-HPwYJ.css":                 "style-css",
		"routes.json":                     `{"base":"/exact/","routes":[],"files":{"app.js":"app-CdRtpDsb.js","style.css":"style-HPwYJ.css","assets/appicon/default.png":"assets/appicon/default-fueM.png"}}`,
		"app.plan":                        "plan-v1",
		"sqlite3.wasm":                    "wasm",
		"sqlite3.mjs":                     "mjs",
		"storage-fs.js":                   "storage",
		"manifest.json":                   `{"name":"x"}`,
		"app.version.json":                `{"version":""}`,
		"assets/appicon/default-fueM.png": "png",
		".exact-build.json":               "private-build-record",
		".exact/install.json":             "private-install-record",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), body)
	}
	outside := filepath.Join(base, "outside")
	writeFile(t, filepath.Join(outside, "secret.txt"), exactSecret)
	for link, target := range map[string]string{
		"leak.txt":     filepath.Join(outside, "secret.txt"),
		"relative.txt": "../outside/secret.txt",
		"leakdir":      outside,
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	shell := filepath.Join(base, "frontend-current")
	writeFile(t, filepath.Join(shell, "index.html"), "<html>svelte-shell</html>")
	writeFile(t, filepath.Join(shell, "assets", "svelte.js"), "svelte-asset")
	handler.cfg.PlatformShellRoot = shell
	handler.cfg.ExactWebRoot = root
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)
	return &exactSite{handler: handler, mux: srv, root: root}
}

func (s *exactSite) do(method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func (s *exactSite) get(target string, header ...string) *httptest.ResponseRecorder {
	return s.do(http.MethodGet, target, header...)
}

func TestExactWebRootRedirectsAndIndex(t *testing.T) {
	s := newExactSite(t)
	rec := s.get("/exact?page=paper")
	if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/exact/?page=paper" {
		t.Fatalf("/exact: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = s.get("/exact/")
	if rec.Code != http.StatusOK || rec.Body.String() != "<html>exact-index</html>" {
		t.Fatalf("/exact/: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("content type %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache %q", got)
	}
	if err := os.Remove(filepath.Join(s.root, "index.html")); err != nil {
		t.Fatal(err)
	}
	rec = s.get("/exact/")
	if rec.Code != http.StatusOK || rec.Body.String() != "<html>exact-shell</html>" {
		t.Fatalf("/exact/ without index: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestExactWebPageAddressesServeShell(t *testing.T) {
	s := newExactSite(t)
	for _, target := range []string{
		"/exact/p/choir-desk", "/exact/p/paper", "/exact/p/file/docs/a.md", "/exact/p/file/.hidden",
		"/exact/pub/texture/a-story", "/exact/pub/texture/a.story/v2", "/exact/some-page", "/exact/p",
	} {
		rec := s.get(target)
		if rec.Code != http.StatusOK || rec.Body.String() != "<html>exact-shell</html>" {
			t.Fatalf("%s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("%s: headers %v", target, rec.Header())
		}
	}
}

func TestExactWebCachingAndValidators(t *testing.T) {
	s := newExactSite(t)
	immutable := "public, max-age=31536000, immutable"
	for target, want := range map[string]string{
		"/exact/app-CdRtpDsb.js":                 immutable,
		"/exact/style-HPwYJ.css":                 immutable,
		"/exact/assets/appicon/default-fueM.png": immutable,
		"/exact/app.plan":                        "no-cache",
		"/exact/sqlite3.wasm":                    "no-cache",
		"/exact/storage-fs.js":                   "no-cache",
		"/exact/routes.json":                     "no-cache",
		"/exact/shell.html":                      "no-store",
		"/exact/index.html":                      "no-store",
		"/exact/app.version.json":                "no-store",
	} {
		rec := s.get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d", target, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Fatalf("%s: cache %q, want %q", target, got, want)
		}
		if got := rec.Header().Get("Last-Modified"); got != "" {
			t.Fatalf("%s: Last-Modified %q: a copied build's mtimes are not a validator", target, got)
		}
	}

	first := s.get("/exact/app.plan")
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("app.plan has no ETag")
	}
	again := s.get("/exact/app.plan", "If-None-Match", etag)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("revalidation: status=%d body=%q", again.Code, again.Body.String())
	}
	writeFile(t, filepath.Join(s.root, "app.plan"), "plan-v2")
	next := s.get("/exact/app.plan", "If-None-Match", etag)
	if next.Code != http.StatusOK || next.Body.String() != "plan-v2" || next.Header().Get("ETag") == etag {
		t.Fatalf("new bytes: status=%d body=%q etag=%q", next.Code, next.Body.String(), next.Header().Get("ETag"))
	}

	// With no routes.json nothing is known to be content-named: nothing is immutable.
	if err := os.Remove(filepath.Join(s.root, "routes.json")); err != nil {
		t.Fatal(err)
	}
	if got := s.get("/exact/app-CdRtpDsb.js").Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("without routes.json: cache %q", got)
	}
}

func TestExactWebMediaTypes(t *testing.T) {
	s := newExactSite(t)
	for target, want := range map[string]string{
		"/exact/app-CdRtpDsb.js":                 "text/javascript; charset=utf-8",
		"/exact/sqlite3.mjs":                     "text/javascript; charset=utf-8",
		"/exact/style-HPwYJ.css":                 "text/css; charset=utf-8",
		"/exact/sqlite3.wasm":                    "application/wasm",
		"/exact/app.plan":                        "application/vnd.exact.plan",
		"/exact/routes.json":                     "application/json",
		"/exact/manifest.json":                   "application/manifest+json",
		"/exact/assets/appicon/default-fueM.png": "image/png",
	} {
		rec := s.get(target)
		if got := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || got != want {
			t.Fatalf("%s: status=%d type=%q, want %q", target, rec.Code, got, want)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: no nosniff", target)
		}
	}
}

func TestExactWebRefusesPathsOutsideTheRoot(t *testing.T) {
	s := newExactSite(t)
	refused := []string{
		"/exact/%2e%2e/outside/secret.txt",
		"/exact/%2E%2E%2Foutside%2Fsecret.txt",
		"/exact/assets/%2e%2e/%2e%2e/outside/secret.txt",
		"/exact/p/%2e%2e/%2e%2e/outside/secret.txt",
		"/exact/assets%5c..%5c..%5coutside%5csecret.txt",
		"/exact/app.plan%00.png",
		"/exact/p/x%00",
		"/exact/.exact-build.json",
		"/exact/.exact/install.json",
		"/exact/assets/.hidden.png",
		"/exact/leak.txt",
		"/exact/relative.txt",
		"/exact/leakdir/secret.txt",
	}
	for _, target := range refused {
		// The handler itself, without the mux's path cleaning in front of it.
		rec := httptest.NewRecorder()
		s.handler.HandleExactWeb(rec, httptest.NewRequest(http.MethodGet, target, nil))
		body := rec.Body.String()
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status=%d body=%q", target, rec.Code, body)
		}
		if strings.Contains(body, exactSecret) || strings.Contains(body, "private-") {
			t.Errorf("%s: leaked %q", target, body)
		}
		// Through the mux it is refused or redirected, never served.
		if routed := s.get(target); routed.Code == http.StatusOK {
			t.Errorf("%s routed: status=200 body=%q", target, routed.Body.String())
		}
	}
	literal := httptest.NewRequest(http.MethodGet, "/exact/x", nil)
	literal.URL.Path, literal.URL.RawPath = "/exact/../outside/secret.txt", ""
	rec := httptest.NewRecorder()
	s.handler.HandleExactWeb(rec, literal)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), exactSecret) {
		t.Fatalf("literal ..: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestExactWebMissingFileIsNotTheShell(t *testing.T) {
	s := newExactSite(t)
	for _, target := range []string{"/exact/app-gone.js", "/exact/assets/none.png", "/exact/missing.wasm", "/exact/favicon.ico"} {
		rec := s.get(target)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "exact-shell") {
			t.Fatalf("%s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: cache %q", target, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestExactWebWithoutABuildLeavesTheDesktopAlone(t *testing.T) {
	for name, breakIt := range map[string]func(*exactSite){
		"no root configured": func(s *exactSite) { s.handler.cfg.ExactWebRoot = "" },
		"root absent":        func(s *exactSite) { s.handler.cfg.ExactWebRoot = filepath.Join(s.root, "nowhere") },
		"root is a file":     func(s *exactSite) { s.handler.cfg.ExactWebRoot = filepath.Join(s.root, "app.plan") },
		"no shell.html": func(s *exactSite) {
			if err := os.Remove(filepath.Join(s.root, "shell.html")); err != nil {
				panic(err)
			}
		},
	} {
		s := newExactSite(t)
		breakIt(s)
		for _, target := range []string{"/exact/", "/exact/p/paper", "/exact/app.plan"} {
			rec := s.get(target)
			if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "svelte") {
				t.Fatalf("%s %s: status=%d body=%q", name, target, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s %s: cache %q", name, target, rec.Header().Get("Cache-Control"))
			}
		}
		if rec := s.get("/"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "svelte-shell") {
			t.Fatalf("%s /: status=%d body=%q", name, rec.Code, rec.Body.String())
		}
	}
}

func TestExactWebMethods(t *testing.T) {
	s := newExactSite(t)
	for _, target := range []string{"/exact", "/exact/", "/exact/p/paper", "/exact/app.plan"} {
		if rec := s.do(http.MethodPost, target); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s: status=%d", target, rec.Code)
		}
	}
	for _, target := range []string{"/exact/", "/exact/p/paper", "/exact/app.plan"} {
		rec := s.do(http.MethodHead, target)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") == "" {
			t.Fatalf("HEAD %s: status=%d body=%q headers=%v", target, rec.Code, rec.Body.String(), rec.Header())
		}
	}
}

func TestExactWebTakesNothingFromTheRestOfTheSite(t *testing.T) {
	s := newExactSite(t)
	for target, want := range map[string]string{
		"/":                 "svelte-shell",
		"/index.html":       "",
		"/exactly":          "svelte-shell",
		"/p/paper":          "svelte-shell",
		"/assets/svelte.js": "svelte-asset",
	} {
		rec := s.get(target)
		if strings.Contains(rec.Body.String(), "exact-") {
			t.Fatalf("%s: served the Exact build: %q", target, rec.Body.String())
		}
		if want != "" && (rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want)) {
			t.Fatalf("%s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
	}
	for _, target := range []string{"/api/exact/", "/auth/exact/"} {
		if rec := s.get(target); strings.Contains(rec.Body.String(), "exact-") {
			t.Fatalf("%s: served the Exact build: %q", target, rec.Body.String())
		}
	}
}

func TestLoadConfigExactWebRoot(t *testing.T) {
	t.Setenv("PROXY_EXACT_WEB_ROOT", "")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ExactWebRoot != "/var/www/go-choir/exact-current" {
		t.Fatalf("default ExactWebRoot %q", cfg.ExactWebRoot)
	}
	t.Setenv("PROXY_EXACT_WEB_ROOT", "/srv/exact")
	if cfg, err = LoadConfig(); err != nil || cfg.ExactWebRoot != "/srv/exact" {
		t.Fatalf("ExactWebRoot %q err %v", cfg.ExactWebRoot, err)
	}
}

func TestExact3WebIsIndependentOfExactWeb(t *testing.T) {
	s := newExactSite(t)
	root := filepath.Join(t.TempDir(), "exact3-current")
	for name, body := range map[string]string{
		"index.html":                           "<html>exact3-index</html>",
		"shell.html":                           "<html>exact3-shell</html>",
		"routes.json":                          `{"base":"/exact3/","files":{"motion.wasm":"motion.0123456789ab.wasm"}}`,
		"motion.0123456789ab.wasm":             "wasm3",
		"assets/app.0123456789ab.webmanifest":  `{}`,
		"exact-app-modules/0123456789ab/a.mjs": "mjs3",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), body)
	}
	s.handler.cfg.Exact3WebRoot = root

	rec := s.get("/exact3?page=paper")
	if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/exact3/?page=paper" {
		t.Fatalf("/exact3: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	for target, want := range map[string]string{
		"/exact3/":              "<html>exact3-index</html>",
		"/exact3/p/paper":       "<html>exact3-shell</html>",
		"/exact3/pub/texture/a": "<html>exact3-shell</html>",
		"/exact/":               "<html>exact-index</html>",
		"/exact/p/paper":        "<html>exact-shell</html>",
		"/":                     "<html>svelte-shell</html>",
	} {
		if rec := s.get(target); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
	}
	if got := s.get("/exact3/motion.0123456789ab.wasm").Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("named file cache %q", got)
	}
	if got := s.get("/exact3/assets/app.0123456789ab.webmanifest").Header().Get("Content-Type"); got != "application/manifest+json" {
		t.Fatalf("manifest type %q", got)
	}
	for _, target := range []string{"/exact3/app.plan", "/exact/motion.0123456789ab.wasm", "/exact3/../exact/shell.html"} {
		if rec := s.get(target); rec.Code == http.StatusOK {
			t.Fatalf("%s answered %q", target, rec.Body.String())
		}
	}

	s.handler.cfg.ExactWebRoot = filepath.Join(root, "absent")
	if rec := s.get("/exact/"); rec.Code != http.StatusNotFound {
		t.Fatalf("/exact/ with no build: %d", rec.Code)
	}
	if rec := s.get("/exact3/"); rec.Code != http.StatusOK {
		t.Fatalf("/exact3/ without /exact/: %d", rec.Code)
	}
	s.handler.cfg.ExactWebRoot = s.root
	s.handler.cfg.Exact3WebRoot = filepath.Join(root, "absent")
	if rec := s.get("/exact3/"); rec.Code != http.StatusNotFound {
		t.Fatalf("/exact3/ with no build: %d", rec.Code)
	}
	if rec := s.get("/exact/"); rec.Code != http.StatusOK {
		t.Fatalf("/exact/ without /exact3/: %d", rec.Code)
	}
}

func newRootExact3Site(t *testing.T) (*exactSite, string) {
	t.Helper()
	s := newExactSite(t)
	base := t.TempDir()
	root := filepath.Join(base, "exact3-current")
	for name, body := range map[string]string{
		"index.html":                              `<!doctype html><base href="/"><html>exact3-root-index</html>`,
		"shell.html":                              `<!doctype html><base href="/"><html>exact3-root-shell</html>`,
		"routes.json":                             `{"base":"/","routes":[],"files":{"exact-app.aabbccddeeff.js":"exact-app.aabbccddeeff.js","exact-modules.112233445566.js":"exact-modules.112233445566.js","exact-app-modules/abc/index.mjs":"exact-app-modules/abc/index.mjs","exact-pkg/runtime.js":"exact-pkg/runtime.js","assets/logo.998877665544.png":"assets/logo.998877665544.png"}}`,
		"exact-app.aabbccddeeff.js":               "exact3-app-js",
		"exact-modules.112233445566.js":           "exact3-modules-js",
		"exact-app-modules/abc/index.mjs":         "exact3-app-mjs",
		"exact-pkg/runtime.js":                    "exact3-pkg-js",
		"exact-motion.0123456789ab.wasm":          "exact3-motion-wasm",
		"assets/logo.998877665544.png":            "exact3-logo-png",
		"app.version.json":                        `{"commit":"deadbeef","client":"Autoradio3"}`,
		".exact-build.json":                       "private-exact3-record",
		"assets/.hidden.png":                      "private-hidden-png",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), body)
	}
	outside := filepath.Join(base, "outside")
	writeFile(t, filepath.Join(outside, "secret.txt"), exactSecret)
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	mesmDir := filepath.Join(base, "mesm-tts")
	writeFile(t, filepath.Join(mesmDir, "model.bin"), "mesm-bytes")
	s.handler.cfg.Exact3WebRoot = root
	s.handler.cfg.MesmTTSRoot = mesmDir
	return s, root
}

func TestExact3RootServesSiteAndRedirectsExact3Prefix(t *testing.T) {
	s, root := newRootExact3Site(t)

	// X14: root index, SPA routes, p/*, pub/*
	rec := s.get("/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "exact3-root-index") {
		t.Fatalf("/: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("/: headers=%v", rec.Header())
	}
	for _, target := range []string{
		"/radio", "/paper", "/shows", "/read", "/privacy", "/terms",
		"/support", "/contact", "/recover", "/signin/email", "/desktop",
		"/p/choir-desk:root", "/p/file/docs/a.md", "/pub/other/item",
	} {
		rec := s.get(target)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "exact3-root-shell") {
			t.Fatalf("%s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: headers=%v", target, rec.Header())
		}
	}

	// X14: immutable assets, no-store app.version.json, ETag + no-cache for unhashed files
	immutable := "public, max-age=31536000, immutable"
	for target, wantCache := range map[string]string{
		"/exact-app.aabbccddeeff.js":        immutable,
		"/exact-modules.112233445566.js":    immutable,
		"/exact-app-modules/abc/index.mjs":  immutable,
		"/exact-pkg/runtime.js":             immutable,
		"/assets/logo.998877665544.png":     immutable,
		"/app.version.json":                 "no-store",
		"/routes.json":                      "no-cache",
		"/exact-motion.0123456789ab.wasm":   "no-cache",
	} {
		rec := s.get(target)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != wantCache {
			t.Fatalf("%s: status=%d cache=%q want=%q", target, rec.Code, rec.Header().Get("Cache-Control"), wantCache)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: missing nosniff", target)
		}
	}
	if etag := s.get("/routes.json").Header().Get("ETag"); etag == "" {
		t.Fatal("/routes.json missing ETag")
	}

	// X14: missing files with extensions, dot-files, traversal, and escaping symlinks are 404 (never shell)
	for _, target := range []string{
		"/assets/missing.js", "/foo.png", "/missing.wasm",
		"/.exact-build.json", "/assets/.hidden.png", "/leak.txt",
		"/%2e%2e/outside/secret.txt", "/assets%5c..%5coutside%5csecret.txt", "/foo%00.js",
	} {
		rec := s.get(target)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "exact3-root-shell") || strings.Contains(rec.Body.String(), exactSecret) || strings.Contains(rec.Body.String(), "private-") {
			t.Fatalf("%s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
		if rec.Code == http.StatusNotFound && rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: 404 cache=%q", target, rec.Header().Get("Cache-Control"))
		}
	}

	// X14: HEAD and non-GET/HEAD
	if rec := s.do(http.MethodHead, "/"); rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD /: status=%d body=%d headers=%v", rec.Code, rec.Body.Len(), rec.Header())
	}
	if rec := s.do(http.MethodPost, "/paper"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /paper: status=%d", rec.Code)
	}

	// X14: without index.html, / falls back to shell.html
	if err := os.Remove(filepath.Join(root, "index.html")); err != nil {
		t.Fatal(err)
	}
	if rec := s.get("/"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "exact3-root-shell") {
		t.Fatalf("/ without index.html: status=%d body=%q", rec.Code, rec.Body.String())
	}

	// X15: /exact3 and /exact3/<rest> return 308 Permanent Redirect preserving query
	for target, wantLoc := range map[string]string{
		"/exact3":                            "/",
		"/exact3?page=paper":                 "/?page=paper",
		"/exact3/":                           "/",
		"/exact3/paper?section=world":        "/paper?section=world",
		"/exact3/pub/texture/tide?v=1":       "/pub/texture/tide?v=1",
		"/exact3/p/choir-desk:root":          "/p/choir-desk:root",
	} {
		rec := s.get(target)
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != wantLoc {
			t.Fatalf("%s: status=%d location=%q want=%q", target, rec.Code, rec.Header().Get("Location"), wantLoc)
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: headers=%v", target, rec.Header())
		}
	}
	if rec := s.do(http.MethodHead, "/exact3/paper?section=world"); rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/paper?section=world" || rec.Body.Len() != 0 {
		t.Fatalf("HEAD /exact3/paper: status=%d loc=%q body=%d", rec.Code, rec.Header().Get("Location"), rec.Body.Len())
	}
	if rec := s.do(http.MethodPost, "/exact3/paper"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /exact3/paper: status=%d", rec.Code)
	}
	// Open-redirect defense: percent-encoded or raw control characters and
	// backslashes must be refused with 404 (never passed raw to http.Redirect).
	for _, encoded := range []string{
		"/exact3/%09/evil.com",
		"/exact3/%09%2f%2fevil.com",
		"/exact3/%0d/evil.com",
		"/exact3/%0a/evil.com",
		"/exact3/%00/evil.com",
		"/exact3/%5cevil.com",
	} {
		rec := httptest.NewRecorder()
		s.handler.HandleExact3Web(rec, httptest.NewRequest(http.MethodGet, encoded, nil))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
			t.Fatalf("encoded redirect attack %q: status=%d location=%q", encoded, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, rawPath := range []string{
		"/exact3/\t/evil.com",
		"/exact3/\r/evil.com",
		"/exact3/\n/evil.com",
		"/exact3/\x00/evil.com",
		`/exact3/\evil.com`,
	} {
		req := httptest.NewRequest(http.MethodGet, "/exact3/x", nil)
		req.URL.Path, req.URL.RawPath = rawPath, ""
		rec := httptest.NewRecorder()
		s.handler.HandleExact3Web(rec, req)
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
			t.Fatalf("raw redirect attack %q: status=%d location=%q", rawPath, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Extra leading slashes collapse to a single same-origin leading slash.
	{
		req := httptest.NewRequest(http.MethodGet, "/exact3/x", nil)
		req.URL.Path, req.URL.RawPath = "/exact3//evil.com", "/exact3//evil.com"
		rec := httptest.NewRecorder()
		s.handler.HandleExact3Web(rec, req)
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/evil.com" {
			t.Fatalf("/exact3//evil.com: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
		}
	}
	// Percent-encoded delimiters (? and #) stay escaped in the redirect path.
	for target, wantLoc := range map[string]string{
		"/exact3/a%3Fb":     "/a%3Fb",
		"/exact3/a%23b":     "/a%23b",
		"/exact3/a%3Fb?k=v": "/a%3Fb?k=v",
	} {
		rec := httptest.NewRecorder()
		s.handler.HandleExact3Web(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != wantLoc {
			t.Fatalf("%s: status=%d location=%q want=%q", target, rec.Code, rec.Header().Get("Location"), wantLoc)
		}
	}

	// X16: /exact/*, /api/*, /auth/*, /health, /provider/*, /internal/* unaffected
	if rec := s.get("/exact/"); rec.Code != http.StatusOK || rec.Body.String() != "<html>exact-index</html>" {
		t.Fatalf("/exact/ affected: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := s.get("/health"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "exact3-root") {
		t.Fatalf("/health affected: status=%d body=%q", rec.Code, rec.Body.String())
	}
	for _, controlPath := range []string{"/api/unknown", "/auth/unknown", "/provider/x", "/internal/x"} {
		if rec := s.get(controlPath); strings.Contains(rec.Body.String(), "exact3-root") {
			t.Fatalf("%s served exact3 root: %q", controlPath, rec.Body.String())
		}
	}

	// X16: atomic rollback when routes.json base switches back to /exact3/
	writeFile(t, filepath.Join(root, "routes.json"), `{"base":"/exact3/","files":{"exact-app.aabbccddeeff.js":"exact-app.aabbccddeeff.js"}}`)
	if rec := s.get("/"); rec.Code != http.StatusOK || rec.Body.String() != "<html>svelte-shell</html>" {
		t.Fatalf("/ after rollback to /exact3/: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := s.get("/exact3/"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "exact3-root-shell") {
		t.Fatalf("/exact3/ after rollback: status=%d body=%q", rec.Code, rec.Body.String())
	}
}
