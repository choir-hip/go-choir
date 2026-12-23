package proxy

// The /mesm-tts/ static route: 27 allowlisted Apache-2.0 voice assets served
// read-only from host disk, never reaching a computer. Failure list:
//  M1  every allowlisted path answers 200 with its exact bytes, exact
//      Content-Type, nosniff, Cache-Control public max-age=86400 and a strong
//      ETag; no Last-Modified is sent.
//  M2  the Go allowlist is exactly MESM_ASSETS parsed from
//      ../../mobile/AutoradioLab/mesm-tts.ts (27 unique paths), so serve and
//      pin lists never drift.
//  M3  ETag is the SHA-256 of the bytes (16-byte hex word); If-None-Match
//      answers 304 with no body; new bytes answer a new ETag.
//  M4  everything not allowlisted is 404 JSON {"error":"not found"} with
//      Cache-Control: no-store and nosniff: empty path, espeak.mjs,
//      kokoro-phonemize.mjs, unknown paths, dotfiles, dot segments, .., `.`,
//      backslashes, NUL bytes, trailing or doubled slashes, directories and
//      missing files.
//  M5  only GET and HEAD; other methods answer 405 JSON
//      {"error":"method not allowed"} with nosniff; HEAD has headers and no body.
//  M6  symlinks (escaping or internal), a missing/directory file, and an
//      unset/absent/file MesmTTSRoot are clean 404s; nothing outside the root
//      is ever served.
//  M7  /mesm-tts/ takes nothing from /, /exact/, /assets/ or /api/ and
//      look-alike paths take nothing from /mesm-tts/.
//  M8  default MesmTTSRoot is /var/www/go-choir/mesm-tts-current, overridden by
//      PROXY_MESM_TTS_ROOT.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/server"
)

type mesmSite struct {
	handler *Handler
	mux     *server.Server
	root    string
	outside string
}

func mesmAssetBody(name string) string { return "mesm-asset:" + name }

func writeMesmAssets(t *testing.T, root string) {
	t.Helper()
	for name := range mesmTTSAssets {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), mesmAssetBody(name))
	}
}

func newMesmSite(t *testing.T) *mesmSite {
	t.Helper()
	handler, _, _ := testProxyEnv(t)
	base := t.TempDir()
	root := filepath.Join(base, "mesm-tts-current")
	writeMesmAssets(t, root)
	outside := filepath.Join(base, "outside")
	writeFile(t, filepath.Join(outside, "secret.txt"), exactSecret)
	// The Exact Web and desktop shell stay beside the voice assets.
	writeFile(t, filepath.Join(base, "exact-current", "shell.html"), "<html>exact-shell</html>")
	writeFile(t, filepath.Join(base, "exact-current", "index.html"), "<html>exact-index</html>")
	writeFile(t, filepath.Join(base, "frontend-current", "index.html"), "<html>svelte-shell</html>")
	handler.cfg.ExactWebRoot = filepath.Join(base, "exact-current")
	handler.cfg.PlatformShellRoot = filepath.Join(base, "frontend-current")
	handler.cfg.MesmTTSRoot = root
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)
	return &mesmSite{handler: handler, mux: srv, root: root, outside: outside}
}

func (s *mesmSite) do(method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func (s *mesmSite) get(target string, header ...string) *httptest.ResponseRecorder {
	return s.do(http.MethodGet, target, header...)
}

// rawMesmGet calls the handler with the literal path, without the mux's path
// cleaning, so traversal attempts reach the handler itself.
func (s *mesmSite) rawMesmGet(path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL.Path, req.URL.RawPath = path, ""
	rec := httptest.NewRecorder()
	s.handler.HandleMesmTTS(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON error %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

func TestMesmTTSAllowlistMatchesPinnedAssets(t *testing.T) {
	data, err := os.ReadFile("../../mobile/AutoradioLab/mesm-tts.ts")
	if err != nil {
		t.Fatalf("read mesm-tts.ts: %v", err)
	}
	source := string(data)
	if m := regexp.MustCompile(`MESM_REVISION = '([0-9a-f]{40})'`).FindStringSubmatch(source); len(m) != 2 {
		t.Fatal("mesm-tts.ts has no pinned 40-hex MESM_REVISION")
	}
	paths := map[string]bool{}
	for _, m := range regexp.MustCompile(`\basset\('([^']+)',\s*(\d+),\s*'([0-9a-f]{64})'\)`).FindAllStringSubmatch(source, -1) {
		paths[m[1]] = true
	}
	weightCall := regexp.MustCompile(`const weights = \(id: string, sha256: string, bytes = (\d+)\)`).FindStringSubmatch(source)
	if len(weightCall) != 2 {
		t.Fatal("mesm-tts.ts has no weights(...) default size")
	}
	for _, m := range regexp.MustCompile(`\bweights\('([a-z0-9_-]+)',\s*'([0-9a-f]{64})'`).FindAllStringSubmatch(source, -1) {
		paths["voices/"+m[1]+".pdn"] = true
	}
	if len(paths) != 27 {
		t.Fatalf("parsed %d paths from mesm-tts.ts, want 27: %v", len(paths), sortedKeys(paths))
	}
	if len(mesmTTSAssets) != len(paths) {
		t.Fatalf("Go allowlist has %d paths, mesm-tts.ts has %d", len(mesmTTSAssets), len(paths))
	}
	for path := range paths {
		contentType, ok := mesmTTSAssets[path]
		if !ok {
			t.Errorf("mesm-tts.ts asset %q is not in the Go allowlist", path)
			continue
		}
		if contentType == "" {
			t.Errorf("allowlisted asset %q has no Content-Type", path)
		}
	}
	for path := range mesmTTSAssets {
		if !paths[path] {
			t.Errorf("Go allowlist path %q is not in mesm-tts.ts MESM_ASSETS", path)
		}
	}
	for _, forbidden := range []string{"espeak.mjs", "kokoro-phonemize.mjs"} {
		if mesmTTSAssets[forbidden] != "" {
			t.Errorf("forbidden file %q is in the allowlist", forbidden)
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestMesmTTSServesAllowlistedAssets(t *testing.T) {
	s := newMesmSite(t)
	for name, wantType := range mesmTTSAssets {
		rec := s.get("/mesm-tts/" + name)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%q", name, rec.Code, rec.Body.String())
		}
		if got := rec.Body.String(); got != mesmAssetBody(name) {
			t.Fatalf("%s: body=%q", name, got)
		}
		if got := rec.Header().Get("Content-Type"); got != wantType {
			t.Fatalf("%s: Content-Type=%q, want %q", name, got, wantType)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options=%q", name, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=86400" {
			t.Fatalf("%s: Cache-Control=%q", name, got)
		}
		if rec.Header().Get("Last-Modified") != "" {
			t.Fatalf("%s: Last-Modified=%q", name, rec.Header().Get("Last-Modified"))
		}
		sum := sha256.Sum256([]byte(mesmAssetBody(name)))
		wantETag := `"` + hex.EncodeToString(sum[:16]) + `"`
		if got := rec.Header().Get("ETag"); got != wantETag {
			t.Fatalf("%s: ETag=%q, want %q", name, got, wantETag)
		}
	}
	// The four exact media types the live deploy check names, plus text/plain.
	for name, want := range map[string]string{
		"LICENSE":                    "text/plain; charset=utf-8",
		"NOTICE":                     "text/plain; charset=utf-8",
		"v3/paradee.mjs":             "text/javascript; charset=utf-8",
		"v3/frontend/misaki.js":      "text/javascript; charset=utf-8",
		"v3/engine/pdn.wasm":         "application/wasm",
		"v3/frontend/us.plx2":        "application/octet-stream",
		"v3/models/v3.pdn":           "application/octet-stream",
		"voices/wren.pdn":            "application/octet-stream",
		"v3/frontend/tokenizer.json": "application/json",
	} {
		rec := s.get("/mesm-tts/" + name)
		if got := rec.Header().Get("Content-Type"); got != want {
			t.Fatalf("%s: Content-Type=%q, want %q", name, got, want)
		}
	}
}

func TestMesmTTSRevalidatesByHash(t *testing.T) {
	s := newMesmSite(t)
	first := s.get("/mesm-tts/v3/paradee.mjs")
	etag := first.Header().Get("ETag")
	if etag == "" || first.Code != http.StatusOK {
		t.Fatalf("first GET: status=%d etag=%q", first.Code, etag)
	}
	again := s.get("/mesm-tts/v3/paradee.mjs", "If-None-Match", etag)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("revalidation: status=%d body=%q", again.Code, again.Body.String())
	}
	if got := again.Header().Get("Cache-Control"); got != "public, max-age=86400" {
		t.Fatalf("304 Cache-Control=%q", got)
	}
	writeFile(t, filepath.Join(s.root, "v3", "paradee.mjs"), "new-voice-engine")
	next := s.get("/mesm-tts/v3/paradee.mjs", "If-None-Match", etag)
	if next.Code != http.StatusOK || next.Body.String() != "new-voice-engine" || next.Header().Get("ETag") == etag {
		t.Fatalf("new bytes: status=%d body=%q etag=%q", next.Code, next.Body.String(), next.Header().Get("ETag"))
	}
}

func TestMesmTTSRefusesNonAllowlistedPaths(t *testing.T) {
	s := newMesmSite(t)
	refused := []string{
		"/mesm-tts/",
		"/mesm-tts/.",
		"/mesm-tts/..",
		"/mesm-tts/../exact/shell.html",
		"/mesm-tts/../outside/secret.txt",
		"/mesm-tts/v3/../LICENSE",
		"/mesm-tts/v3/./models/v3.pdn",
		"/mesm-tts//LICENSE",
		"/mesm-tts/LICENSE/",
		"/mesm-tts/voices/wren.pdn/",
		"/mesm-tts/voices\\wren.pdn",
		"/mesm-tts/v3\\engine\\pdn.wasm",
		"/mesm-tts/LICENSE\x00",
		"/mesm-tts/LICENSE%00",
		"/mesm-tts/espeak.mjs",
		"/mesm-tts/kokoro-phonemize.mjs",
		"/mesm-tts/web/espeak.mjs",
		"/mesm-tts/web/v3/paradee.mjs",
		"/mesm-tts/voices.json",
		"/mesm-tts/v3/README.md",
		"/mesm-tts/v3/models/v4.pdn",
		"/mesm-tts/voices/sarah.pdn",
		"/mesm-tts/.hidden",
		"/mesm-tts/v3/.hidden",
		"/mesm-tts/.git/config",
		"/mesm-tts/v3",
		"/mesm-tts/v3/",
		"/mesm-tts/missing.txt",
		"/mesm-tts/voices",
	}
	for _, target := range refused {
		rec := s.rawMesmGet(target)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%q: status=%d body=%q", target, rec.Code, rec.Body.String())
			continue
		}
		if errText := decodeError(t, rec); errText != "not found" {
			t.Errorf("%q: error=%q", target, errText)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%q: Cache-Control=%q", target, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%q: X-Content-Type-Options=%q", target, got)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("%q: Content-Type=%q", target, got)
		}
		if strings.Contains(rec.Body.String(), exactSecret) {
			t.Errorf("%q: leaked %q", target, rec.Body.String())
		}
		// Through the mux it is refused or redirected, never served. (A literal
		// NUL cannot be parsed into a request URL, so only the handler sees it.)
		if !strings.ContainsRune(target, '\x00') {
			if routed := s.get(target); routed.Code == http.StatusOK {
				t.Errorf("%q routed: status=200 body=%q", target, routed.Body.String())
			}
		}
	}
}

func TestMesmTTSMethods(t *testing.T) {
	s := newMesmSite(t)
	for _, target := range []string{"/mesm-tts/LICENSE", "/mesm-tts/", "/mesm-tts/espeak.mjs"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
			rec := s.do(method, target)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: status=%d", method, target, rec.Code)
				continue
			}
			if errText := decodeError(t, rec); errText != "method not allowed" {
				t.Errorf("%s %s: error=%q", method, target, errText)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("%s %s: X-Content-Type-Options=%q", method, target, got)
			}
		}
	}
	for _, target := range []string{"/mesm-tts/LICENSE", "/mesm-tts/v3/paradee.mjs", "/mesm-tts/v3/engine/pdn.wasm"} {
		rec := s.do(http.MethodHead, target)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Errorf("HEAD %s: status=%d body=%q", target, rec.Code, rec.Body.String())
			continue
		}
		if rec.Header().Get("Content-Length") == "" || rec.Header().Get("ETag") == "" {
			t.Errorf("HEAD %s: headers=%v", target, rec.Header())
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("HEAD %s: X-Content-Type-Options=%q", target, got)
		}
	}
}

func TestMesmTTSRefusesSymlinksDirectoriesAndMissingRoots(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), exactSecret)

	t.Run("escaping symlink at allowlisted path", func(t *testing.T) {
		s := newMesmSite(t)
		target := filepath.Join(s.root, "voices", "hugh.pdn")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "secret.txt"), target); err != nil {
			t.Fatal(err)
		}
		rec := s.rawMesmGet("/mesm-tts/voices/hugh.pdn")
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), exactSecret) {
			t.Fatalf("escaping symlink: status=%d body=%q", rec.Code, rec.Body.String())
		}
	})
	t.Run("relative escaping symlink", func(t *testing.T) {
		s := newMesmSite(t)
		target := filepath.Join(s.root, "LICENSE")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../outside/secret.txt", target); err != nil {
			t.Fatal(err)
		}
		rec := s.rawMesmGet("/mesm-tts/LICENSE")
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), exactSecret) {
			t.Fatalf("relative symlink: status=%d body=%q", rec.Code, rec.Body.String())
		}
	})
	t.Run("internal symlink", func(t *testing.T) {
		s := newMesmSite(t)
		target := filepath.Join(s.root, "LICENSE")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("NOTICE", target); err != nil {
			t.Fatal(err)
		}
		rec := s.rawMesmGet("/mesm-tts/LICENSE")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("internal symlink: status=%d body=%q", rec.Code, rec.Body.String())
		}
	})
	t.Run("symlinked directory escaping", func(t *testing.T) {
		s := newMesmSite(t)
		if err := os.RemoveAll(filepath.Join(s.root, "voices")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(s.root, "voices")); err != nil {
			t.Fatal(err)
		}
		rec := s.rawMesmGet("/mesm-tts/voices/wren.pdn")
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), exactSecret) {
			t.Fatalf("symlinked dir: status=%d body=%q", rec.Code, rec.Body.String())
		}
	})
	t.Run("missing allowlisted file", func(t *testing.T) {
		s := newMesmSite(t)
		if err := os.Remove(filepath.Join(s.root, "v3", "models", "v3.pdn")); err != nil {
			t.Fatal(err)
		}
		rec := s.rawMesmGet("/mesm-tts/v3/models/v3.pdn")
		if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("missing file: status=%d headers=%v", rec.Code, rec.Header())
		}
	})
	t.Run("directory at allowlisted path", func(t *testing.T) {
		s := newMesmSite(t)
		target := filepath.Join(s.root, "v3", "paradee.mjs")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		rec := s.rawMesmGet("/mesm-tts/v3/paradee.mjs")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("directory at file path: status=%d body=%q", rec.Code, rec.Body.String())
		}
	})
	t.Run("root configured wrong", func(t *testing.T) {
		for name, setRoot := range map[string]func(*mesmSite){
			"empty":      func(s *mesmSite) { s.handler.cfg.MesmTTSRoot = "" },
			"whitespace": func(s *mesmSite) { s.handler.cfg.MesmTTSRoot = "   " },
			"absent":     func(s *mesmSite) { s.handler.cfg.MesmTTSRoot = filepath.Join(s.root, "nowhere") },
			"file":       func(s *mesmSite) { s.handler.cfg.MesmTTSRoot = filepath.Join(s.root, "LICENSE") },
		} {
			s := newMesmSite(t)
			setRoot(s)
			rec := s.rawMesmGet("/mesm-tts/LICENSE")
			if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s root: status=%d headers=%v", name, rec.Code, rec.Header())
			}
		}
	})
	t.Run("nil handler and nil config", func(t *testing.T) {
		for _, h := range []*Handler{nil, {}} {
			rec := httptest.NewRecorder()
			h.HandleMesmTTS(rec, httptest.NewRequest(http.MethodGet, "/mesm-tts/LICENSE", nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("nil/empty handler: status=%d", rec.Code)
			}
		}
	})
}

func TestMesmTTSTakesNothingFromTheRestOfTheSite(t *testing.T) {
	s := newMesmSite(t)
	for target, want := range map[string]string{
		"/":                        "svelte-shell",
		"/exact/":                  "exact-index",
		"/exact/shell.html":        "exact-shell",
		"/mesm-tts/LICENSE":        mesmAssetBody("LICENSE"),
		"/mesm-tts-lookalike/":     "",
		"/mesm-ttsnot/LICENSE":     "",
		"/api/mesm-tts/LICENSE":    "",
		"/assets/mesm-tts/LICENSE": "",
	} {
		rec := s.get(target)
		if want == "" {
			if strings.HasPrefix(rec.Body.String(), "mesm-asset:") {
				t.Fatalf("%s: served the voice assets: %q", target, rec.Body.String())
			}
			continue
		}
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s: status=%d body=%q, want %q", target, rec.Code, rec.Body.String(), want)
		}
	}
	if rec := s.get("/exact/"); strings.HasPrefix(rec.Body.String(), "mesm-asset:") {
		t.Fatalf("/exact/ served the voice assets: %q", rec.Body.String())
	}
}

func TestLoadConfigMesmTTSRoot(t *testing.T) {
	t.Setenv("PROXY_MESM_TTS_ROOT", "")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MesmTTSRoot != "/var/www/go-choir/mesm-tts-current" {
		t.Fatalf("default MesmTTSRoot %q", cfg.MesmTTSRoot)
	}
	t.Setenv("PROXY_MESM_TTS_ROOT", "/srv/mesm-tts")
	if cfg, err = LoadConfig(); err != nil || cfg.MesmTTSRoot != "/srv/mesm-tts" {
		t.Fatalf("MesmTTSRoot %q err %v", cfg.MesmTTSRoot, err)
	}
}
