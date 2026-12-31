package proxy

// GET /pub/texture/<slug>[/v<n>] for a reader with no session: the same desktop
// shell HandleComputerSurface serves, with the story written into it, so a
// crawler, a link preview, curl and a browser without scripts get the article
// and a browser with scripts gets the desktop, unchanged. A signed-in request is
// the computer surface as before.
//
// The article is corpusd's own export page (renderPublicationHTML): there is one
// article renderer. Its head tags go into the shell's head and its article into
// a <noscript>, which a browser with scripts reads as inert text.
// Failure list: public_texture_page_test.go.

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

const (
	publicTexturePrefix = "/pub/texture/"
	// publicTexturePageDeadline bounds how long a page load waits for the story
	// before it gets the plain shell, whose script fetches the story itself.
	publicTexturePageDeadline = 5 * time.Second
	publicTextureSlugMaxBytes = 300
)

var publicTextureVersion = regexp.MustCompile(`^v[1-9][0-9]{0,8}$`)

// publicTextureRoute is the publication route a page path names, or false for
// any other path.
func publicTextureRoute(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, publicTexturePrefix)
	if !ok {
		return "", false
	}
	rest = strings.TrimSuffix(rest, "/")
	slug, version, versioned := strings.Cut(rest, "/")
	if slug == "" || slug == "." || slug == ".." || len(slug) > publicTextureSlugMaxBytes || !utf8.ValidString(slug) ||
		strings.ContainsRune(slug, '\\') || strings.IndexFunc(slug, unicode.IsControl) >= 0 {
		return "", false
	}
	if versioned && !publicTextureVersion.MatchString(version) {
		return "", false
	}
	return publicTexturePrefix + rest, true
}

// HandlePublicTexturePage serves the pages under /pub/texture/.
func (h *Handler) HandlePublicTexturePage(w http.ResponseWriter, r *http.Request) {
	route, ok := publicTextureRoute(r.URL.Path)
	if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		h.HandleComputerSurface(w, r)
		return
	}
	var exact3Dir string
	if h != nil && h.cfg != nil {
		exact3Dir = h.cfg.Exact3WebRoot
	}
	if root, err := openExactRootWeb(exact3Dir); err == nil {
		authResult, authErr := h.authenticate(r)
		signedIn := authErr == nil
		if signedIn && !h.authorizeAPIKeyScope(w, r, authResult) {
			_ = root.Close()
			return
		}
		shell, readErr := root.ReadFile(exactWebShell)
		_ = root.Close()
		if readErr == nil {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			h.serveStoryShell(w, r, route, shell, true, signedIn)
			return
		}
	}
	if _, err := h.authenticate(r); err == nil {
		h.HandleComputerSurface(w, r)
		return
	}
	shell, ok := h.publicShellBytes()
	if !ok {
		h.HandleComputerSurface(w, r)
		return
	}

	h.serveStoryShell(w, r, route, shell, false, false)
}

// The only source for either shell is the public export. Its request is
// constructed independently of the visitor's cookies and authorization.
func (h *Handler) serveStoryShell(w http.ResponseWriter, r *http.Request, route string, shell []byte, staticApp, signedIn bool) {
	started := time.Now()
	status, page, outcome := http.StatusOK, shell, "ok"
	story, err := h.fetchPublicTexture(r, route)
	var statusErr *platformStatusError
	switch {
	case errors.As(err, &statusErr) && statusErr.status == http.StatusNotFound:
		if signedIn {
			outcome = "shell_only"
		} else {
			status, outcome = http.StatusNotFound, "not_found"
		}
	case err != nil:
		log.Printf("proxy: public texture page %q: %v", route, err)
		outcome = "shell_only"
	default:
		if out, ok := writeStoryIntoShell(shell, story, staticApp); ok {
			page = out
		} else {
			log.Printf("proxy: public texture page %q: the export page or the shell has no place for the story", route)
			outcome = "shell_only"
		}
	}
	h.lifecycle.record("public_texture.page", outcome, time.Since(started))

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(page)))
	// The same URL is the computer's own surface for a signed-in request.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "Cookie")
	w.Header().Add("Vary", "Authorization")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(page)
	}
}

// publicShellBytes is the desktop shell a signed-out visitor gets.
func (h *Handler) publicShellBytes() ([]byte, bool) {
	if h.cfg == nil || strings.TrimSpace(h.cfg.PlatformShellRoot) == "" {
		return nil, false
	}
	return h.shellBytes(filepath.Join(strings.TrimSpace(h.cfg.PlatformShellRoot), "index.html"))
}

// fetchPublicTexture asks corpusd for the publication's export page. None of the
// reader's headers or cookies are forwarded.
func (h *Handler) fetchPublicTexture(r *http.Request, route string) (string, error) {
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/export")
	if err != nil {
		return "", err
	}
	deadline := h.publicPageTimeout
	if deadline <= 0 {
		deadline = publicTexturePageDeadline
	}
	ctx, cancel := context.WithTimeout(r.Context(), deadline)
	defer cancel()
	query := url.Values{"route": {route}, "format": {"html"}}
	var out platform.PublicationExport
	if _, err := h.getPlatformJSON(r.WithContext(ctx), target+"?"+query.Encode(), &out); err != nil {
		return "", err
	}
	return out.Content, nil
}

// writeStoryIntoShell puts the export page's head tags and article into the
// desktop shell. false when either document lacks a place it needs.
func writeStoryIntoShell(shell []byte, story string, staticApp bool) ([]byte, bool) {
	head, body, ok := readExportPage(story)
	if !ok {
		return nil, false
	}
	headEnd := bytes.Index(shell, []byte("</head>"))
	bodyEnd := bytes.LastIndex(shell, []byte("</body>"))
	if headEnd < 0 || bodyEnd < headEnd {
		return nil, false
	}
	before := shell[:headEnd]
	if start := bytes.Index(before, []byte("<title")); start >= 0 {
		if end := bytes.Index(before[start:], []byte("</title>")); end >= 0 {
			before = append(append([]byte(nil), before[:start]...), before[start+end+len("</title>"):]...)
		}
	}
	// With scripts on, the parser reads a noscript block as text up to the first
	// closing tag: the story must not be able to write one.
	if strings.Contains(strings.ToLower(body), "</noscript") {
		return nil, false
	}
	var out bytes.Buffer
	out.Write(before)
	out.WriteString(head)
	out.Write(shell[headEnd:bodyEnd])
	out.WriteString("<noscript>")
	// Exact prerenders a full viewport of Radio before the article. With
	// scripting enabled this style is inert text in the noscript element.
	if staticApp {
		out.WriteString("<style>body>:not(noscript){display:none!important}html,body{height:auto!important;overflow:visible!important}</style>")
	}
	out.WriteString(body)
	out.WriteString("</noscript>")
	out.Write(shell[bodyEnd:])
	return out.Bytes(), true
}

// readExportPage reads corpusd's export page: the tags a reader of the head
// needs (title, canonical, Open Graph, Twitter, JSON-LD), and the article with
// its style. The export's own records (profile, source manifest) are left out.
func readExportPage(story string) (head, body string, ok bool) {
	doc, err := xhtml.Parse(strings.NewReader(story))
	if err != nil {
		return "", "", false
	}
	var headOut, styleOut, articleOut bytes.Buffer
	var hasTitle, failed bool
	render := func(out *bytes.Buffer, n *xhtml.Node) {
		if err := xhtml.Render(out, n); err != nil {
			failed = true
		}
	}
	var walk func(n *xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			switch n.Data {
			case "title":
				if !hasTitle {
					hasTitle = true
					render(&headOut, n)
				}
				return
			case "link":
				if nodeAttr(n, "rel") == "canonical" {
					render(&headOut, n)
				}
				return
			case "meta":
				if strings.HasPrefix(nodeAttr(n, "property"), "og:") || strings.HasPrefix(nodeAttr(n, "name"), "twitter:") {
					render(&headOut, n)
				}
				return
			case "script":
				if nodeAttr(n, "type") == "application/ld+json" {
					render(&headOut, n)
				}
				return
			case "style":
				render(&styleOut, n)
				return
			case "article":
				if nodeAttr(n, "class") == "texture-publication" && articleOut.Len() == 0 {
					render(&articleOut, n)
				}
				return
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	if failed || !hasTitle || articleOut.Len() == 0 {
		return "", "", false
	}
	// The desktop's stylesheet is in the shell and makes the empty #app a whole
	// screen tall: without scripts, drop it and let the article scroll.
	styleOut.WriteString("<style>html,body{height:auto!important;min-height:0!important;overflow:auto!important}#app{display:none!important}</style>")
	return headOut.String(), styleOut.String() + articleOut.String(), true
}

func nodeAttr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
