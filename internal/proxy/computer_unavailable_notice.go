package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// A signed-in person whose computer cannot be reached is shown the page a
// signed-out visitor gets for that URL, with a notice laid over it
// (docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md;
// owner: "we should never have this error message ... it should still load the
// logged out page and then show like an error modal on top of that").
//
// This holds for a document navigation only. A fetch or an API call keeps the
// typed JSON answer and status that clients parse. The notice is served by the
// proxy, with its own style and script inline, so it needs neither the
// computer nor the page's own scripts.

// documentNavCtxKey marks a request context as a document navigation, so the
// reverse proxy's response and error hooks (which see the outgoing request) can
// tell a page load from a fetch.
type documentNavCtxKey struct{}

func isDocumentNavRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	v, _ := r.Context().Value(documentNavCtxKey{}).(bool)
	return v
}

// isDocumentNavigation says whether r is a browser loading a page: a GET or
// HEAD that the browser says is a navigation (Sec-Fetch-Dest: document or
// Sec-Fetch-Mode: navigate), or, for a client that sends no Sec-Fetch headers,
// one that accepts text/html. A request that says it is something else (a
// fetch's cors mode, a script, an image) is not, whatever it accepts. Nothing
// under /api/ is a page.
func isDocumentNavigation(r *http.Request) bool {
	if r == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	if p := r.URL.Path; p == "/api" || strings.HasPrefix(p, "/api/") {
		return false
	}
	dest, mode := r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode")
	if dest == "document" || mode == "navigate" {
		return true
	}
	if dest != "" || mode != "" {
		return false
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// computerNotice is what the person is told. Permanent is a refusal that
// retrying will not change: it gets a plain message and no retry script.
type computerNotice struct {
	Title, Detail string
	Retry         int
	Permanent     bool
}

const (
	noticeDetail          = "The public page is below while we keep trying. This page loads your computer by itself when it answers."
	noticeDetailPermanent = "The public page is below."

	// kindNotAvailable is a refusal by the computer that is not a fault of
	// reaching it (an unknown 4xx); kindUpstreamUnavailable is an unknown 5xx,
	// 429 or a connection that failed.
	kindNotAvailable        = "not_available"
	kindUpstreamUnavailable = "upstream_unavailable"
)

// computerNoticeError is returned by the reverse proxy's response hook when a
// computer route answered a document navigation with a JSON refusal, so its
// error hook serves the notice.
type computerNoticeError struct {
	Kind  string
	Retry int
}

func (e *computerNoticeError) Error() string { return "computer unavailable: " + e.Kind }

// noticeForKind is what a navigation gets for each refusal kind:
//
//	computer_unavailable, site_starting, route_stale, computer_moving,
//	computer_recovering, site_unavailable, site_not_configured,
//	placement_disagreement, placement_hold_full, upstream_unavailable
//	    the public page, the notice, retrying
//	forbidden       "This page is not available on your computer." no retry
//	bad_path        "This address is not valid." no retry
//	computer_removed "This computer was removed." no retry
//	not_available (an unknown 4xx other than 429) "This page is not available." no retry
func noticeForKind(kind string, retry int) computerNotice {
	n := computerNotice{Title: "Your computer cannot be reached right now.", Detail: noticeDetail, Retry: retry}
	switch kind {
	case siteforward.KindStarting, routeKindStale, routeKindMoving, routeKindRecovering, routeKindPlacementError, routeKindHoldFull:
		n.Title = "Your computer is starting."
	case siteforward.KindUnavailable:
		n.Title = "Your computer is starting, or cannot be reached right now."
	case siteforward.KindForbidden:
		n.Title, n.Detail, n.Permanent = "This page is not available on your computer.", noticeDetailPermanent, true
	case siteforward.KindBadPath:
		n.Title, n.Detail, n.Permanent = "This address is not valid.", noticeDetailPermanent, true
	case routeKindRemoved:
		n.Title, n.Detail, n.Permanent = "This computer was removed.", noticeDetailPermanent, true
	case kindNotAvailable:
		n.Title, n.Detail, n.Permanent = "This page is not available.", noticeDetailPermanent, true
	}
	return n
}

// maxRefusalBody bounds the JSON body read to classify a refusal.
const maxRefusalBody = 256 << 10

// noticeFromJSONRefusal reads a computer route's answer to a document
// navigation: any application/json error body (status 400 and up) is not for a
// page. A body that names a known kind is that kind; otherwise a 4xx other than
// 429 is a permanent "not available", and anything else (429, 5xx) is transient.
// The body is put back when the answer is not a refusal.
func noticeFromJSONRefusal(resp *http.Response) (*computerNoticeError, bool) {
	if resp == nil || resp.Request == nil || !isDocumentNavRequest(resp.Request) || resp.StatusCode < 400 {
		return nil, false
	}
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		return nil, false
	}
	head, _ := io.ReadAll(io.LimitReader(resp.Body, maxRefusalBody+1))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
	var parsed struct {
		Kind  string `json:"kind"`
		Retry int    `json:"retry_after_seconds"`
	}
	if len(head) <= maxRefusalBody {
		_ = json.Unmarshal(head, &parsed)
	}
	kind := parsed.Kind
	if !knownRefusalKinds[kind] {
		kind = kindUpstreamUnavailable
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			kind = kindNotAvailable
		}
	}
	if parsed.Retry <= 0 {
		parsed.Retry, _ = strconv.Atoi(resp.Header.Get("Retry-After"))
	}
	return &computerNoticeError{Kind: kind, Retry: parsed.Retry}, true
}

// knownRefusalKinds are the kinds a site's controller and home's router answer
// with; noticeForKind words each.
var knownRefusalKinds = map[string]bool{
	siteforward.KindForbidden:   true,
	siteforward.KindStarting:    true,
	siteforward.KindStale:       true,
	siteforward.KindUnavailable: true,
	siteforward.KindBadPath:     true,
	routeKindMoving:             true,
	routeKindRecovering:         true,
	routeKindSiteDown:           true,
	routeKindSiteUnset:          true,
	routeKindHoldFull:           true,
	routeKindRemoved:            true,
	routeKindPlacementError:     true,
}

func markDocumentNavigation(r *http.Request) *http.Request {
	if !isDocumentNavigation(r) {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), documentNavCtxKey{}, true))
}

// serveComputerNotice answers a document navigation whose computer cannot be
// reached: the public page for the URL, status 200, with the notice laid over
// it. The page is never cached (the same URL is a different page for a
// signed-out visitor, and the notice is true for one moment), and Vary says the
// answer depends on the session. With no public page to lay it over (no shell
// configured) it is the small standalone page.
func (h *Handler) serveComputerNotice(w http.ResponseWriter, r *http.Request, n computerNotice) {
	retry := n.Retry
	if retry <= 0 {
		retry = 5
	}
	if retry > 30 {
		retry = 30
	}
	n.Retry = retry
	if !n.Permanent {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "Cookie")

	page, ok := h.publicPageBytes(r)
	if !ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = fmt.Fprintf(w, computerStartingPage, retry, html.EscapeString(n.Title), html.EscapeString(n.Detail))
		}
		return
	}
	out := injectNotice(page, n)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(out)
	}
}

// publicPageBytes is the page a signed-out visitor gets for r's URL: the file
// the platform shell holds for it when it is a page, else its front page.
func (h *Handler) publicPageBytes(r *http.Request) ([]byte, bool) {
	if h == nil || h.cfg == nil || strings.TrimSpace(h.cfg.PlatformShellRoot) == "" {
		return nil, false
	}
	abs, err := filepath.Abs(h.cfg.PlatformShellRoot)
	if err != nil {
		return nil, false
	}
	index := filepath.Join(abs, "index.html")
	rel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
	target := index
	if rel != "" && rel != "." {
		cand := filepath.Join(abs, filepath.FromSlash(rel))
		if strings.HasPrefix(cand, abs+string(filepath.Separator)) && strings.HasSuffix(strings.ToLower(cand), ".html") {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				target = cand
			}
		}
	}
	b, err := os.ReadFile(target)
	if err != nil {
		return nil, false
	}
	return b, true
}

func injectNotice(page []byte, n computerNotice) []byte {
	status, script := "Retrying.", computerNoticeRetryScript
	if n.Permanent {
		status, script = "", computerNoticeDismissScript
	}
	block := []byte(fmt.Sprintf(computerNoticeBlock, n.Retry, html.EscapeString(n.Title), html.EscapeString(n.Detail), status, script))
	if i := bytes.LastIndex(bytes.ToLower(page), []byte("</body>")); i >= 0 {
		out := make([]byte, 0, len(page)+len(block))
		out = append(out, page[:i]...)
		out = append(out, block...)
		return append(out, page[i:]...)
	}
	return append(append([]byte(nil), page...), block...)
}

// computerNoticeBlock is laid before </body>: markup, style and script, all
// inline (the deployed public page sets no Content-Security-Policy; a test reads
// the real shell and the web server's configuration so a future policy fails).
const computerNoticeBlock = `
<style>
#choir-computer-notice{position:fixed;inset:0;z-index:2147483647;display:grid;place-items:center;padding:16px;background:rgba(0,0,0,.45);font:16px/1.5 system-ui,-apple-system,sans-serif}
#choir-computer-notice[hidden]{display:none}
#choir-computer-notice .card{max-width:26rem;width:100%%;box-sizing:border-box;padding:1.25rem;border-radius:12px;background:#f7f7f5;color:#1d1d1b;box-shadow:0 8px 32px rgba(0,0,0,.35)}
#choir-computer-notice h2{font-size:1.1rem;font-weight:600;margin:0 0 .5rem}
#choir-computer-notice p{margin:0 0 .5rem;color:#55554f}
#choir-computer-notice button{font:inherit;padding:.5rem 1rem;border-radius:8px;border:1px solid #8884;background:transparent;color:inherit;cursor:pointer;margin-top:.5rem}
@media (prefers-color-scheme: dark){#choir-computer-notice .card{background:#1c1c1a;color:#ececea}#choir-computer-notice p{color:#a8a8a2}}
</style>
<div id="choir-computer-notice" role="dialog" aria-modal="true" aria-labelledby="choir-computer-notice-title" data-retry="%d">
<div class="card"><h2 id="choir-computer-notice-title">%s</h2><p>%s</p>
<p aria-live="polite" data-notice-status>%s</p>
<button type="button" id="choir-computer-notice-dismiss">Keep reading the public page</button></div></div>
<script>%s</script>
`

// computerNoticeDismissScript is all a permanent refusal runs: the dismiss.
const computerNoticeDismissScript = `
(function(){
  var box=document.getElementById('choir-computer-notice');
  if(!box) return;
  function stop(){ box.hidden=true; }
  document.getElementById('choir-computer-notice-dismiss').addEventListener('click',stop);
  document.addEventListener('keydown',function(e){ if(e.key==='Escape') stop(); });
})();
`

// computerNoticeRetryScript waits what the server said (never under two
// seconds), backs off by half again up to thirty, stops after maxAttempts, and
// probes with a GET of the computer's cheap shell route asking for JSON: while
// the computer is down the proxy answers that with a typed refusal (a 5xx or
// 429), so any other status means it answered, and only then the page reloads.
// Dismissing the notice stops the retries, so the reader is never reloaded under.
const computerNoticeRetryScript = `
(function(){
  var box=document.getElementById('choir-computer-notice');
  if(!box) return;
  var wait=Math.max(2,Math.min(30,parseInt(box.getAttribute('data-retry'),10)||5));
  var maxAttempts=20, attempts=0, stopped=false;
  var status=box.querySelector('[data-notice-status]');
  function say(t){ if(status) status.textContent=t; }
  function stop(){ stopped=true; box.hidden=true; }
  document.getElementById('choir-computer-notice-dismiss').addEventListener('click',stop);
  document.addEventListener('keydown',function(e){ if(e.key==='Escape') stop(); });
  function again(floor){
    if(stopped) return;
    wait=Math.min(30,Math.max(floor||0,Math.ceil(wait*1.5)));
    if(attempts>=maxAttempts){ say('Still not reachable. Reload this page to try again.'); return; }
    setTimeout(probe,wait*1000);
  }
  function probe(){
    if(stopped) return;
    attempts++;
    fetch('/api/shell/bootstrap',{method:'GET',credentials:'same-origin',cache:'no-store',headers:{Accept:'application/json'}}).then(function(res){
      if(stopped) return;
      if(res.status<500 && res.status!==429){ say('Your computer answered. Loading it.'); location.reload(); return; }
      again(parseInt(res.headers.get('Retry-After'),10)||0);
    }).catch(function(){ again(0); });
  }
  setTimeout(probe,wait*1000);
})();
`
