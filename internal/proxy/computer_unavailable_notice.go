package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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
	kindSignedOut           = "signed_out"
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
//	not_available (an unknown 4xx other than 401, 407, 408, 409, 425, 429) "This page is not available." no retry
//	signed_out (401, 407) "Your session has ended." no retry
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
	case kindSignedOut:
		n.Title, n.Detail, n.Permanent = "Your session has ended.", "Sign in again from the public page below.", true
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
	if !isJSONContentType(resp.Header.Get("Content-Type")) {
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
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusProxyAuthRequired:
			kind = kindSignedOut
		case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooEarly, http.StatusTooManyRequests:
			// transient: a retry may succeed
		default:
			if resp.StatusCode < 500 {
				kind = kindNotAvailable
			}
		}
	}
	if parsed.Retry <= 0 {
		parsed.Retry, _ = strconv.Atoi(resp.Header.Get("Retry-After"))
	}
	return &computerNoticeError{Kind: kind, Retry: parsed.Retry}, true
}

// isJSONContentType is application/json, text/json and any +json type
// (application/problem+json).
func isJSONContentType(v string) bool {
	mt, _, err := mime.ParseMediaType(v)
	if err != nil {
		return false
	}
	return mt == "application/json" || mt == "text/json" || strings.HasSuffix(mt, "+json")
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
		status, refresh := http.StatusServiceUnavailable, fmt.Sprintf(`<meta http-equiv="refresh" content="%d">`, retry)
		if n.Permanent {
			// Retrying will not change it: no refresh, and not a server fault.
			status, refresh = http.StatusOK, ""
			w.Header().Del("Retry-After")
		}
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = fmt.Fprintf(w, computerStartingPage, refresh, html.EscapeString(n.Title), html.EscapeString(n.Detail))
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
	return h.shellBytes(target)
}

// shellBytes reads a shell page, kept until the file's mtime or size changes,
// so a wide outage is not a disk read and a copy per refused request.
func (h *Handler) shellBytes(path string) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, false
	}
	h.shellMu.Lock()
	defer h.shellMu.Unlock()
	if c, ok := h.shellCache[path]; ok && c.mod.Equal(info.ModTime()) && c.size == info.Size() {
		return c.b, true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	if h.shellCache == nil || len(h.shellCache) > 64 {
		h.shellCache = map[string]shellEntry{}
	}
	h.shellCache[path] = shellEntry{b: b, mod: info.ModTime(), size: info.Size()}
	return b, true
}

type shellEntry struct {
	b    []byte
	mod  time.Time
	size int64
}

func injectNotice(page []byte, n computerNotice) []byte {
	status, script := "Retrying.", computerNoticeRetryScript
	if n.Permanent {
		status, script = "", computerNoticeDismissScript
	}
	block := []byte(fmt.Sprintf(computerNoticeBlock, n.Retry, html.EscapeString(n.Title), html.EscapeString(n.Detail), status, script))
	i := bytes.LastIndex(page, []byte("</body>"))
	if i < 0 {
		i = bytes.LastIndex(page, []byte("</BODY>"))
	}
	if i >= 0 {
		out := make([]byte, 0, len(page)+len(block))
		out = append(out, page[:i]...)
		out = append(out, block...)
		return append(out, page[i:]...)
	}
	return append(append([]byte(nil), page...), block...)
}

// computerNoticeBlock is laid before </body>: a flag the shell reads before it
// boots (the module script is deferred, so this runs first): the computer is
// down, so start as the public page and do not boot the signed-in app, which
// would ask the refused computer for its bootstrap and show an error over an
// empty field (frontend/src/App.svelte checkSession). Then markup, style and
// script, all inline (the deployed public page sets no Content-Security-Policy; a test reads
// the real shell and the web server's configuration so a future policy fails).
const computerNoticeBlock = `
<script>window.__choirComputerDown=true</script>
<style>
#choir-computer-notice{position:fixed;inset:0;z-index:2147483647;display:grid;place-items:center;padding:16px;background:rgba(0,0,0,.15);font:16px/1.5 system-ui,-apple-system,sans-serif}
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
<button type="button" id="choir-computer-notice-action" hidden></button>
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

// The probe's decision, one place for Go and the script: the script is built
// from these constants and a Go table test pins the function.
const (
	probeReload = "reload"
	probeSignIn = "signin"
	probeWait   = "wait"

	// noticeMaxReloads bounds the automatic reloads of one tab session; the
	// count lives in sessionStorage, so a reload cannot reset it. The count's
	// window starts at its FIRST reload and is not refreshed by later ones: at
	// most noticeMaxReloads per noticeStaleMinutes. A count whose window has
	// passed is cleared at the start of a notice.
	noticeMaxReloads   = 3
	noticeStaleMinutes = 30
)

// probeRules is the one table of the probe's decisions: the Go function and the
// generated script both read it, so they cannot drift. A status in no rule is
// "not yet". The probe is a GET of /api/shell/bootstrap, which the proxy
// forwards to the person's computer by the same route as the page
// (HandleBootstrap: resolve, beginRoute, the site forward, or the home guest),
// so a down computer answers it with the typed refusal (503, or 502/504/429)
// and only the computer's own 2xx is an answer.
var probeRules = [][3]any{
	{200, 299, probeReload},
	{401, 401, probeSignIn},
	{407, 407, probeSignIn},
}

func noticeProbeAction(status int) string {
	for _, r := range probeRules {
		if status >= r[0].(int) && status <= r[1].(int) {
			return r[2].(string)
		}
	}
	return probeWait
}

var computerNoticeRetryScript = strings.NewReplacer(
	"@RULES@", func() string { b, _ := json.Marshal(probeRules); return string(b) }(),
	"@MAX_RELOADS@", strconv.Itoa(noticeMaxReloads), "@STALE_MS@", strconv.Itoa(noticeStaleMinutes*60*1000),
).Replace(computerNoticeRetryScriptTemplate)

// computerNoticeRetryScriptTemplate waits what the server said (never under two
// seconds), backs off by half again up to thirty, stops after maxAttempts looks,
// and probes with a GET asking for JSON. Only a 2xx reloads, and the page
// reloads at most @MAX_RELOADS@ times per tab session (sessionStorage; without
// storage, once, marked in window.name; failing that, never): then it says so
// and offers a manual reload. A 401 or 407 means the session ended: it stops and
// offers the public page to sign in from. Any other status is "not yet".
// Dismissing hides the card and the looks go on quietly with no end (slowed to
// once a minute after twenty, paused while the tab is hidden), so a person is not
// left on the public page when the computer returns; only a 2xx-gated reload,
// at most MAX_RELOADS per window, ever moves the page.
const computerNoticeRetryScriptTemplate = `
(function(){
  var box=document.getElementById('choir-computer-notice');
  if(!box) return;
  var RULES=@RULES@;
  function decide(s){ for(var i=0;i<RULES.length;i++){ if(s>=RULES[i][0]&&s<=RULES[i][1]) return RULES[i][2]; } return 'wait'; }
  var KEY='choir.computer-notice', MAX_RELOADS=@MAX_RELOADS@, STALE_MS=@STALE_MS@;
  var FIRST=Math.max(2,Math.min(30,parseInt(box.getAttribute('data-retry'),10)||5));
  var wait=FIRST, maxAttempts=20, attempts=0;
  var status=box.querySelector('[data-notice-status]');
  var act=document.getElementById('choir-computer-notice-action');
  function say(t){ if(status) status.textContent=t; }
  function offer(label,fn){ if(!act) return; act.textContent=label; act.hidden=false; act.onclick=fn; }

  // THE LOOP. State: stopped (terminal until a pageshow or a dismiss resumes it;
  // every stop shows a button, so "stopped" is visible), dismissed, gaveUp,
  // pending (a look was due while the tab was hidden), timer (the one retry
  // timer handle), inflight (the one request flag), gen (the request's
  // generation) and dl (the one deadline timer handle of the live request).
  //
  // SAFETY: at any instant there is at most one retry timer and at most one live
  // request (with its one deadline timer). kick(ms) is the ONLY way a look is
  // scheduled: it cancels the retry timer first, so a restart (pageshow, dismiss,
  // visibility) can never leave a second chain behind; probe() returns at once
  // while a live request is out; the timer's callback returns if stopped.
  //
  // LIVENESS: while the loop is not stopped and the tab is visible there is
  // always a retry timer or a live request, and a live request always has a
  // deadline (DEADLINE ms, an AbortController abort where there is one, and a
  // generation check everywhere): a request that never settles counts as a
  // failed look and schedules the next through kick; a late settlement of an
  // abandoned request (timed out, or left behind by a bfcache freeze) is ignored,
  // so it can neither reload a second time nor flip state.
  var DEADLINE=10000, stopped=false, dismissed=false, gaveUp=false, pending=false, timer=null, inflight=false, gen=0, dl=null, ac=null;
  function kick(ms){
    if(timer!==null){ clearTimeout(timer); timer=null; }
    pending=false;
    if(stopped) return;
    timer=setTimeout(fire,ms);
  }
  function fire(){
    timer=null;
    if(stopped) return;
    if(document.hidden){ pending=true; return; }
    probe();
  }
  function abandon(){
    gen++; inflight=false;
    if(dl!==null){ clearTimeout(dl); dl=null; }
    if(ac){ try{ ac.abort(); }catch(e){} ac=null; }
  }
  // Undismissed: backed-off looks, at most maxAttempts, then a visible card with
  // a Reload button and the loop stops. Dismissed: the looks never end (once a
  // minute after maxAttempts), none while the tab is hidden, one when it is shown.
  // The only bound on what a look can do is the reload rule: a 2xx, at most
  // MAX_RELOADS per window.
  function giveUp(){ stopped=true; gaveUp=true; box.hidden=false; say('Still not reachable. Reload this page to try again.'); offer('Reload',reload); }
  function resume(){ stopped=false; gaveUp=false; if(act) act.hidden=true; }
  function again(floor){
    if(stopped) return;
    wait=Math.min(30,Math.max(floor||0,Math.ceil(wait*1.5)));
    if(attempts>=maxAttempts){
      if(!dismissed){ giveUp(); return; }
      wait=60;
    }
    kick(wait*1000);
  }
  function probe(){
    if(inflight||stopped) return;
    inflight=true; attempts++;
    var my=++gen;
    var opts={method:'GET',credentials:'same-origin',cache:'no-store',headers:{Accept:'application/json'}};
    try{ if(typeof AbortController!=='undefined'){ ac=new AbortController(); opts.signal=ac.signal; } }catch(e){ ac=null; }
    dl=setTimeout(function(){ dl=null; if(my!==gen) return; abandon(); again(0); },DEADLINE);
    fetch('/api/shell/bootstrap',opts).then(function(res){
      if(my!==gen) return;
      abandon();
      if(stopped) return;
      var s=res.status, d=decide(s);
      if(d==='reload'){
        if(mayReload()){ say('Your computer answered. Loading it.'); autoReload(); }
        else { stopped=true; box.hidden=false; say('Your computer answered. Reload this page to load it.'); offer('Reload',reload); }
        return;
      }
      if(d==='signin'){ stopped=true; box.hidden=false; say('Your session has ended. Sign in again from the public page.'); offer('Sign in',function(){ location.assign('/'); }); return; }
      again(parseInt(res.headers.get('Retry-After'),10)||0);
    },function(){ if(my!==gen) return; abandon(); again(0); });
  }

  // Dismissing hides the card and keeps reading the public page; the loop goes on.
  function dismiss(){
    dismissed=true; box.hidden=true;
    if(gaveUp){ resume(); wait=60; kick(wait*1000); }
  }
  document.getElementById('choir-computer-notice-dismiss').addEventListener('click',dismiss);
  document.addEventListener('keydown',function(e){ if(e.key==='Escape') dismiss(); });

  var haveStore=false, state=null, now=Date.now();
  try{ sessionStorage.setItem(KEY+'.p','1'); sessionStorage.removeItem(KEY+'.p'); haveStore=true; }catch(e){}
  if(haveStore){
    try{ state=JSON.parse(sessionStorage.getItem(KEY)||'null'); }catch(e){ state=null; }
    if(!state||typeof state.n!=='number'||typeof state.t!=='number'||(state.n>0&&now-state.t>STALE_MS)) state={n:0,t:now};
    try{ sessionStorage.setItem(KEY,JSON.stringify(state)); }catch(e){ haveStore=false; }
  }
  var NAME='choirNoticeReload:';
  function mayReload(){
    if(haveStore) return state.n<MAX_RELOADS;
    try{ return String(window.name||'').indexOf(NAME)!==0; }catch(e){ return false; }
  }
  function reload(){ location.reload(); }
  // Reload only once the bound is recorded where a reload keeps it; if it
  // cannot be recorded (storage refused, window.name taken or unwritable), do
  // not reload: stop and offer the manual button.
  function autoReload(){
    var marked=false;
    if(haveStore){
      if(state.n===0) state.t=Date.now();
      state.n++;
      try{ sessionStorage.setItem(KEY,JSON.stringify(state)); marked=true; }catch(e){}
    } else {
      try{ if(!window.name||String(window.name).indexOf(NAME)===0){ window.name=NAME+Date.now(); marked=String(window.name).indexOf(NAME)===0; } }catch(e){}
    }
    if(marked) reload(); else { stopped=true; box.hidden=false; say('Your computer answered. Reload this page to load it.'); offer('Reload',reload); }
  }

  // A page restored from the back/forward cache is this same document with its
  // timer frozen: start over through kick, which cancels that timer.
  if(window.addEventListener) window.addEventListener('pageshow',function(e){
    if(!e.persisted) return;
    abandon(); resume(); attempts=0; wait=FIRST;
    if(!dismissed&&!mayReload()&&haveStore){ giveUp(); return; }
    kick(0);
  });
  // A tab shown again after being hidden looks at once.
  document.addEventListener('visibilitychange',function(){
    if(!document.hidden&&pending&&!stopped) kick(0);
  });
  if(!mayReload()&&haveStore){ giveUp(); return; }
  kick(wait*1000);
})();
`
