package proxy

// The Exact Web builds of mobile/AutoradioLab, served beside the Svelte desktop
// at /: the Exact 2 build under /exact/ and the Exact 3 build under /exact3/,
// each from its own installed directory. Each is a public static site (the shell, like
// frontend-current, needs no sign-in); owner data stays behind /api/*. The
// layout is the one scripts/build-exact-web and scripts/build-exact3-web write:
// index.html, shell.html, routes.json (whose `files` names the content-named
// files) and the app's files.
// Failure list: exact_web_test.go.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
)

const (
	exactWebPrefix  = "/exact/"
	exact3WebPrefix = "/exact3/"
	exactWebShell   = "shell.html"
)

var exactWebContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".json":  "application/json",
	".wasm":  "application/wasm",
	".plan":  "application/vnd.exact.plan",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".svg":   "image/svg+xml",
	".ico":   "image/x-icon",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".wgsl":  "text/wgsl",
	".mp3":   "audio/mpeg",
	".m4a":   "audio/mp4",
	".wav":   "audio/wav",
	".mp4":   "video/mp4",
	".webm":  "video/webm",
	".vtt":   "text/vtt",
	".txt":   "text/plain; charset=utf-8",

	".webmanifest": "application/manifest+json",
}

// HandleExactWeb serves /exact and everything under it.
func (h *Handler) HandleExactWeb(w http.ResponseWriter, r *http.Request) {
	var dir string
	if h != nil && h.cfg != nil {
		dir = h.cfg.ExactWebRoot
	}
	serveExactSite(w, r, exactWebPrefix, dir)
}

// HandleExact3Web serves /exact3 and everything under it. When a root Exact 3
// build ("base": "/") is installed in Exact3WebRoot, GET/HEAD redirects
// permanently (308) to the root path with /exact3 stripped; a legacy
// "/exact3/" build continues serving under /exact3/.
func (h *Handler) HandleExact3Web(w http.ResponseWriter, r *http.Request) {
	var dir string
	if h != nil && h.cfg != nil {
		dir = h.cfg.Exact3WebRoot
	}
	if root, err := openExactRootWeb(dir); err == nil {
		_ = root.Close()
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		target := "/"
		switch {
		case r.URL.Path == strings.TrimSuffix(exact3WebPrefix, "/"):
		case strings.HasPrefix(r.URL.Path, exact3WebPrefix):
			rest := strings.TrimPrefix(r.URL.Path, exact3WebPrefix)
			if strings.ContainsRune(rest, '\\') || strings.IndexFunc(rest, unicode.IsControl) >= 0 {
				exactWebNotFound(w)
				return
			}
			escapedRest, ok := strings.CutPrefix(r.URL.EscapedPath(), exact3WebPrefix)
			if !ok {
				escapedRest = (&url.URL{Path: rest}).EscapedPath()
			}
			if strings.ContainsRune(escapedRest, '\\') || strings.IndexFunc(escapedRest, unicode.IsControl) >= 0 {
				exactWebNotFound(w)
				return
			}
			target = "/" + strings.TrimLeft(escapedRest, "/")
		default:
			exactWebNotFound(w)
			return
		}
		if r.URL.RawQuery != "" {
			if strings.IndexFunc(r.URL.RawQuery, unicode.IsControl) >= 0 {
				exactWebNotFound(w)
				return
			}
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}
	if h != nil && h.cfg != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, exact3WebPrefix) {
		if route, ok := publicTextureRoute(strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(exact3WebPrefix, "/"))); ok {
			if root, err := openExactWeb(dir); err == nil {
				shell, readErr := root.ReadFile(exactWebShell)
				_ = root.Close()
				if readErr == nil {
					w.Header().Set("X-Content-Type-Options", "nosniff")
					h.serveStoryShell(w, r, route, shell, true, false)
					return
				}
			}
		}
	}
	serveExactSite(w, r, exact3WebPrefix, dir)
}

// serveExactRoot serves an installed root Exact 3 build at prefix "/".
func serveExactRoot(w http.ResponseWriter, r *http.Request, root *os.Root) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	name, ok := strings.CutPrefix(r.URL.Path, "/")
	if !ok || strings.ContainsAny(name, "\\\x00") || hasSegment(name, func(s string) bool { return s == "." || s == ".." }) {
		exactWebNotFound(w)
		return
	}
	serveExactPath(w, r, root, name)
}

// serveExactSite serves the build installed in dir under prefix. A path with no
// file and no extension, and every page address under p/ and pub/, is the app
// shell.
func serveExactSite(w http.ResponseWriter, r *http.Request, prefix, dir string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == strings.TrimSuffix(prefix, "/") {
		target := prefix
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok || strings.ContainsAny(name, "\\\x00") || hasSegment(name, func(s string) bool { return s == "." || s == ".." }) {
		exactWebNotFound(w)
		return
	}
	root, err := openExactWeb(dir)
	if err != nil {
		exactWebNotFound(w)
		return
	}
	defer func() { _ = root.Close() }()

	serveExactPath(w, r, root, name)
}

func serveExactPath(w http.ResponseWriter, r *http.Request, root *os.Root, name string) {
	if name == "" {
		if !serveExactFile(w, r, root, "index.html") {
			serveExactShell(w, r, root)
		}
		return
	}
	// Page addresses name no file: a file address may end in any name.
	if first, _, _ := strings.Cut(name, "/"); first == "p" || first == "pub" {
		serveExactShell(w, r, root)
		return
	}
	// Dot files are the build's own records.
	if hasSegment(name, func(s string) bool { return strings.HasPrefix(s, ".") }) {
		exactWebNotFound(w)
		return
	}
	file := strings.TrimSuffix(name, "/")
	info, err := root.Stat(file)
	switch {
	case err == nil && info.Mode().IsRegular():
		if !serveExactFile(w, r, root, file) {
			exactWebNotFound(w)
		}
	case (errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir())) && path.Ext(file) == "":
		serveExactShell(w, r, root)
	default:
		exactWebNotFound(w)
	}
}

func hasSegment(name string, match func(string) bool) bool {
	for _, segment := range strings.Split(name, "/") {
		if match(segment) {
			return true
		}
	}
	return false
}

// openExactWeb opens the installed build. os.Root refuses every name and
// symlink that leaves the directory. A build without its shell is not installed.
func openExactWeb(dir string) (*os.Root, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fs.ErrNotExist
	}
	root, err := os.OpenRoot(strings.TrimSpace(dir))
	if err != nil {
		return nil, err
	}
	if info, err := root.Stat(exactWebShell); err != nil || !info.Mode().IsRegular() {
		_ = root.Close()
		return nil, fs.ErrNotExist
	}
	return root, nil
}

// exactWebBase returns the build's routes.json "base" field, or "" on missing
// or invalid JSON.
func exactWebBase(root *os.Root) string {
	data, err := root.ReadFile("routes.json")
	if err != nil {
		return ""
	}
	var table struct {
		Base string `json:"base"`
	}
	if err := json.Unmarshal(data, &table); err != nil {
		return ""
	}
	return table.Base
}

// openExactRootWeb opens an installed Exact build whose routes.json declares
// "base": "/". A legacy "/exact3/" build or missing directory returns
// fs.ErrNotExist so root routing stays on the previous surface during deploy
// and rollback.
func openExactRootWeb(dir string) (*os.Root, error) {
	root, err := openExactWeb(dir)
	if err != nil {
		return nil, err
	}
	if exactWebBase(root) != "/" {
		_ = root.Close()
		return nil, fs.ErrNotExist
	}
	return root, nil
}

func exactWebNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
}

func serveExactShell(w http.ResponseWriter, r *http.Request, root *os.Root) {
	if !serveExactFile(w, r, root, exactWebShell) {
		exactWebNotFound(w)
	}
}

// serveExactFile writes one regular file of the build; false (nothing written)
// when it cannot be read.
//
// No Last-Modified is sent: an installed build's files can all carry the same
// epoch mtime, which would answer 304 for a new build's bytes. A file whose
// name does not change with its content is revalidated by its hash.
func serveExactFile(w http.ResponseWriter, r *http.Request, root *os.Root, name string) bool {
	file, err := root.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return false
	}
	var content io.ReadSeeker = file
	switch {
	case path.Ext(name) == ".html" || name == "app.version.json":
		w.Header().Set("Cache-Control", "no-store")
	case exactWebContentNamed(root, name):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	default:
		data, err := io.ReadAll(file)
		if err != nil {
			return false
		}
		sum := sha256.Sum256(data)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
		w.Header().Set("Cache-Control", "no-cache")
		content = bytes.NewReader(data)
	}
	contentType := exactWebContentTypes[strings.ToLower(path.Ext(name))]
	switch {
	case name == "manifest.json":
		contentType = "application/manifest+json"
	case contentType == "":
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, name, time.Time{}, content)
	return true
}

// exactWebContentNamed reports whether the build lists name among the files
// named by their content: the values of routes.json `files` (Exact's web-build:
// "a host may cache them for good"). Without that list nothing is, so a name is
// never guessed to be immutable from its spelling.
func exactWebContentNamed(root *os.Root, name string) bool {
	data, err := root.ReadFile("routes.json")
	if err != nil {
		return false
	}
	var table struct {
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(data, &table); err != nil {
		return false
	}
	for _, served := range table.Files {
		if served == name {
			return true
		}
	}
	return false
}
