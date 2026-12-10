package proxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Station P3: the proxy routes each request for a computer to the site where
// the computer is placed (docs/design/multi-host-2026-12-02.md, 4.1).
//
//   - Placed on this site: the request goes the way it always went. Nothing in
//     the dial changes; the router only reads memory (placement_view.go).
//   - Placed on another site: the request is forwarded over the tunnel to that
//     site's vmctl (/internal/site/forward/, internal/siteforward) at the
//     endpoint of the site's row, read from the view at the time of the request
//     and held to the rule the mover holds it to (placement.Tunnel.CheckEndpoint:
//     inside the tunnel network, not home's own address, not a guest pool). No
//     client, guest or environment variable names a site. The request carries a
//     signature over the identity the proxy alone sets (site_forward.go), made
//     with the forwarding key, never the instruction key. The site checks its
//     own record of the computer again.
//   - Moving: the request is held, up to the hold bound, in a bounded gate.

// holdBound is how long a request waits for a move to finish (design: 60 s).
const defaultHoldBound = 60 * time.Second

// holdFallbackPoll is how often a held request asks vmctl itself when the
// view cannot be trusted.
const holdFallbackPoll = 2 * time.Second

// holdFallbackPollMax is where that backs off to.
const holdFallbackPollMax = 10 * time.Second

type siteRoute struct {
	SiteID     string
	Epoch      int64
	ComputerID string
	Endpoint   string
}

// computerRoute is where one request goes.
type computerRoute struct {
	URL  string     // the upstream base URL (a guest, or a site endpoint)
	Site *siteRoute // non-nil: forward to the site
	Want *routeWant // non-nil: pin the request to this placement
}

// local is this proxy's own site: PROXY_SITE_ID when set (a proxy on a site),
// else the home the last snapshot named (home's own proxy). false: not known.
func (rt *placementRouter) local() (string, bool) {
	if rt.localSite != "" {
		return rt.localSite, true
	}
	return rt.view.homeSite()
}

type placementRouter struct {
	localSite string
	tunnel    placement.Tunnel
	signKey   ed25519.PrivateKey
	keyID     string
	// dial reaches a site's tunnel address; siteHTTP and siteWS use it and no
	// proxy from the environment.
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	siteHTTP *http.Transport
	siteWS   *websocket.Dialer
	badSites sync.Map // "site endpoint" already logged as refused

	view *placementView
	ids  idMemo

	warned    atomic.Bool
	holdBound time.Duration
	holds     holdGate
	nonces    func() string
}

func newPlacementRouter(cfg *Config, fetch func(context.Context) (*vmctl.PlacementSnapshot, error)) *placementRouter {
	rt := &placementRouter{
		localSite: strings.TrimSpace(cfg.SiteID),
		tunnel:    cfg.Tunnel,
		view:      newPlacementView(fetch),
		holdBound: defaultHoldBound,
		holds:     holdGate{maxTotal: defaultHoldMaxTotal, maxPerCompu: defaultHoldMaxPer},
		nonces:    randomNonce,
	}
	rt.keyID = cfg.SiteSigningKeyID
	rt.dial = cfg.SiteDial
	if rt.dial == nil {
		rt.dial = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	rt.siteHTTP = &http.Transport{
		Proxy: nil, DialContext: rt.dial, ForceAttemptHTTP2: false,
		MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 0,
	}
	rt.siteWS = &websocket.Dialer{Proxy: nil, NetDialContext: rt.dial, HandshakeTimeout: 45 * time.Second}
	if p := strings.TrimSpace(cfg.SiteSigningKeyPath); p != "" {
		key, err := loadSiteSigningKey(p)
		if err != nil {
			// Unusable key: every remote route refuses (site_not_configured);
			// home-placed computers are unaffected.
			fmt.Fprintf(os.Stderr, "proxy: site signing key unusable, remote sites are refused: %v\n", err)
		} else {
			rt.signKey = key
		}
	}
	return rt
}

func randomNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// loadSiteSigningKey reads a PKCS#8 PEM Ed25519 private key.
func loadSiteSigningKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return siteforward.LoadSigningKey(data)
}

type decisionKind int

const (
	decProceed decisionKind = iota // the way it always went (vmctl resolve)
	decRemote
	decHold
	decRefuse
)

type routeDecision struct {
	kind    decisionKind
	site    *siteRoute
	want    *routeWant
	refusal *routeRefusal
}

// decide turns a placement row into a decision. siteState is the state of the
// row's site when known ("" when the view cannot say).
func (rt *placementRouter) warnLocalMissing() {
	if rt.warned.CompareAndSwap(false, true) {
		id, _ := rt.local()
		log.Printf("proxy: site %q is not in the home's sites table (PROXY_SITE_ID, or the home the snapshot names): placements are ignored until it is", id)
	}
}

func (rt *placementRouter) decide(p placement.Placement, site placement.Site) routeDecision {
	switch p.State {
	case placement.StateMoving:
		return routeDecision{kind: decHold}
	case placement.StateRecovering:
		return routeDecision{kind: decRefuse, refusal: &routeRefusal{Kind: routeKindRecovering, Message: "This computer is being recovered. Please try again in a minute.", RetryAfterSeconds: 10}}
	case placement.StateRemoved: // !ClaimsSite: vmctl decides
		return routeDecision{kind: decProceed}
	case placement.StatePlaced:
	default:
		// A state this code does not know is not served anywhere: the same
		// answer a pin gives it (violation), so one predicate decides both.
		return routeDecision{kind: decRefuse, refusal: &routeRefusal{Kind: routeKindStale, Message: "This computer's placement is changing. Please retry.", RetryAfterSeconds: 5}}
	}
	if id, ok := rt.local(); ok && p.SiteID == id {
		return routeDecision{kind: decProceed, want: &routeWant{ComputerID: p.ComputerID, SiteID: p.SiteID, Epoch: p.Epoch}}
	}
	if siteState := site.State; siteState != "" && siteState != placement.SiteActive && siteState != placement.SiteDraining {
		return routeDecision{kind: decRefuse, refusal: &routeRefusal{Kind: routeKindSiteDown, Message: "The host this computer runs on is not answering. Please try again later.", RetryAfterSeconds: 30}}
	}
	endpoint := rt.siteEndpoint(site)
	if endpoint == "" || len(rt.signKey) == 0 {
		return routeDecision{kind: decRefuse, refusal: &routeRefusal{Kind: routeKindSiteUnset, Message: "The host this computer runs on cannot be reached from here.", RetryAfterSeconds: 30}}
	}
	return routeDecision{
		kind: decRemote,
		site: &siteRoute{SiteID: p.SiteID, Epoch: p.Epoch, ComputerID: p.ComputerID, Endpoint: endpoint},
		want: &routeWant{ComputerID: p.ComputerID, SiteID: p.SiteID, Epoch: p.Epoch},
	}
}

// siteEndpoint is the endpoint of the site's row if it is one home may send a
// signed identity to, else "": the mover's rule, applied here at every use, so a
// row written by hand or changed since is refused as it would be at a move.
func (rt *placementRouter) siteEndpoint(site placement.Site) string {
	if err := rt.tunnel.CheckEndpoint(site.Endpoint); err != nil {
		if _, seen := rt.badSites.LoadOrStore(site.ID+" "+site.Endpoint, true); !seen {
			log.Printf("proxy: site %q cannot be reached from here, its endpoint is refused: %v", site.ID, err)
		}
		return ""
	}
	return strings.TrimRight(site.Endpoint, "/")
}

// known decides from memory alone: the remembered id and a fresh view.
func (rt *placementRouter) known(userID, desktopID, computerID string) (routeDecision, bool) {
	if computerID == "" {
		computerID = rt.ids.get(userID, desktopID)
	}
	p, site, ok := rt.view.lookup(computerID)
	if !ok {
		return routeDecision{}, false
	}
	local, ok := rt.local()
	if !ok {
		// This proxy does not know its own site yet: no snapshot has landed. The
		// view cannot be read against it, so it is not used and the request goes
		// to vmctl's resolve, which is the authority and refuses a computer that
		// is not placed on its site (409 placed_elsewhere): the way it went
		// before placements. Nothing is guessed.
		return routeDecision{}, false
	}
	if !rt.view.hasSite(local) {
		// This proxy's own site is not in the home's table (a mismatched
		// PROXY_SITE_ID): the view cannot be read against it, so it is not
		// used, and every request goes the way it went before placements.
		rt.warnLocalMissing()
		return routeDecision{}, false
	}
	return rt.decide(p, site), true
}

// routeThrough is the one loop every computer resolve goes through. proceed is
// the resolve as it was before this station; it runs only when the placement
// says the computer is served here (or cannot be read).
func (h *Handler) routeThrough(ctx context.Context, userID, desktopID, knownID string, proceed func(context.Context) (string, error), noHold ...bool) (*computerRoute, error) {
	rt := h.placementRouter()
	failFast := len(noHold) > 0 && noHold[0]
	pollWait := holdFallbackPoll
	rt.view.touch()
	if knownID != "" {
		rt.ids.put(userID, desktopID, knownID)
	}
	var (
		releaseHold func()
		deadline    time.Time
		fact        *placement.Placement
	)
	defer func() {
		if releaseHold != nil {
			releaseHold()
		}
	}()
	for {
		var (
			dec     routeDecision
			haveDec bool
		)
		if fact != nil && !fact.ClaimsSite() {
			// vmctl does not answer "elsewhere" for a row that claims no site
			// (placement.Placement.ClaimsSite); an answer that does is not
			// consistent with the placements this proxy reads.
			return nil, &routeRefusal{Kind: routeKindPlacementError, Message: "This computer's placement is not consistent. Please try again shortly.", RetryAfterSeconds: 5}
		}
		if fact != nil {
			local, known := rt.local()
			if !known {
				// vmctl answered "elsewhere" but this proxy has not read its own
				// site yet: read once, and if it is still not known say so rather
				// than take the another-site branch on a guess (a fact read against
				// an unknown local site would send home's own computers to a site).
				rctx, cancel := context.WithTimeout(ctx, placementViewReadTime)
				_ = rt.view.refresh(rctx)
				cancel()
				if local, known = rt.local(); !known {
					return nil, &routeRefusal{Kind: routeKindStale, Message: "This computer's placement is being read. Please retry.", RetryAfterSeconds: 2}
				}
			}
			site := rt.view.site(fact.SiteID)
			if site.ID == "" && fact.SiteID != local {
				// vmctl says the computer is placed on another site and the view
				// has not read that site's row yet (the first request after the
				// reader was idle): the endpoint is the row's, so read it once.
				rctx, cancel := context.WithTimeout(ctx, placementViewReadTime)
				_ = rt.view.refresh(rctx)
				cancel()
				site = rt.view.site(fact.SiteID)
			}
			dec, haveDec = rt.decide(*fact, site), true
		} else {
			dec, haveDec = rt.known(userID, desktopID, knownID)
			if !haveDec && failFast && rt.view != nil && rt.view.fetch != nil && !rt.view.fresh() && (rt.signKey != nil || rt.localSite != "") {
				// A fail-fast (no-wake) caller's local callback does not dial
				// vmctl /resolve, so it will not return PlacedElsewhereError
				// when home holds a stale hibernated row. On a multi-site host,
				// if the placement view is cold or expired, refresh it once
				// synchronously before falling back to local.
				rctx, cancel := context.WithTimeout(ctx, placementViewReadTime)
				_ = rt.view.refresh(rctx)
				cancel()
				dec, haveDec = rt.known(userID, desktopID, knownID)
			}
		}
		fromFact := fact != nil
		fact = nil
		if haveDec {
			switch dec.kind {
			case decRemote:
				h.dropRouteCache(userID, desktopID)
				return &computerRoute{URL: dec.site.Endpoint, Site: dec.site, Want: dec.want}, nil
			case decRefuse:
				h.dropRouteCache(userID, desktopID)
				return nil, dec.refusal
			case decHold:
				h.dropRouteCache(userID, desktopID)
				if failFast {
					// A read that must not wake or wait (an owner act that
					// rewrites guest state, a diagnostic read) is refused
					// at once.
					return nil, movingRefusal(5)
				}
				id := dec.computerIDForHold(rt, userID, desktopID, knownID)
				if releaseHold == nil {
					rel, ok := rt.holds.acquire(id)
					if !ok {
						return nil, &routeRefusal{Kind: routeKindHoldFull, Message: "Many requests are waiting for this computer. Please try again shortly.", RetryAfterSeconds: 5}
					}
					releaseHold = rel
					deadline = time.Now().Add(rt.holdBound)
				}
				if err := rt.waitForChange(ctx, deadline, pollWait); err != nil {
					return nil, err
				}
				// While the view cannot be read, each wake asks vmctl; the
				// asks back off so held requests are not a load on it.
				if pollWait *= 2; pollWait > holdFallbackPollMax {
					pollWait = holdFallbackPollMax
				}
				continue
			case decProceed:
				if fromFact {
					return nil, &routeRefusal{Kind: routeKindPlacementError, Message: "This computer's placement is not consistent. Please try again shortly.", RetryAfterSeconds: 5}
				}
			}
		}
		url, err := proceed(ctx)
		var elsewhere *vmctl.PlacedElsewhereError
		if errors.As(err, &elsewhere) {
			rt.ids.put(userID, desktopID, elsewhere.ComputerID)
			knownID = elsewhere.ComputerID
			fact = &placement.Placement{ComputerID: elsewhere.ComputerID, SiteID: elsewhere.SiteID, Epoch: elsewhere.Epoch, State: elsewhere.State, TargetSiteID: elsewhere.TargetSiteID}
			continue
		}
		if err != nil {
			return nil, err
		}
		route := &computerRoute{URL: url}
		if haveDec {
			route.Want = dec.want
		} else if d, ok := rt.known(userID, desktopID, knownID); ok && d.kind == decProceed {
			route.Want = d.want
		}
		return route, nil
	}
}

func (d routeDecision) computerIDForHold(rt *placementRouter, userID, desktopID, knownID string) string {
	if knownID != "" {
		return knownID
	}
	if id := rt.ids.get(userID, desktopID); id != "" {
		return id
	}
	return idMemoKey(userID, desktopID)
}

// waitForChange waits for the next view read, a fallback poll, the hold
// deadline or the client going away, whichever is first. It returns nil to ask
// the caller to decide again.
func (rt *placementRouter) waitForChange(ctx context.Context, deadline time.Time, poll time.Duration) error {
	ch, release := rt.view.wait()
	defer release()
	left := time.Until(deadline)
	if left <= 0 {
		return movingRefusal(5)
	}
	if left < poll {
		poll = left
	}
	timer := time.NewTimer(poll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ch:
		return nil
	case <-timer.C:
		if time.Until(deadline) <= 0 {
			return movingRefusal(5)
		}
		return nil
	}
}

func (h *Handler) dropRouteCache(userID, desktopID string) {
	h.routeCacheMu.Lock()
	delete(h.routeCache, routeCacheKey(userID, desktopID))
	h.routeCacheMu.Unlock()
}

// placementRouter returns the handler's router, built on first use.
func (h *Handler) placementRouter() *placementRouter {
	h.routerOnce.Do(func() {
		if h.router != nil {
			return
		}
		cfg := h.cfg
		if cfg == nil {
			cfg = &Config{}
		}
		if cfg.PlacementSource != nil {
			h.router = newPlacementRouter(cfg, cfg.PlacementSource)
			return
		}
		h.router = newPlacementRouter(cfg, func(ctx context.Context) (*vmctl.PlacementSnapshot, error) {
			if h.vmctlClient == nil {
				return nil, errors.New("no vmctl client")
			}
			return h.vmctlClient.Placements(ctx)
		})
	})
	return h.router
}

type siteRouteCtxKey struct{}

// beginRoute pins the request to its placement for as long as it runs and
// carries the site route to the transport. It returns the request to serve,
// and the release to defer. A refusal means the placement moved between the
// resolve and now: nothing was sent.
func (h *Handler) beginRoute(r *http.Request, route *computerRoute) (*http.Request, func(), *routeRefusal) {
	ctx, release, ref := h.beginRouteContext(r.Context(), route)
	if ref != nil {
		return r, func() {}, ref
	}
	if ctx == r.Context() {
		return r, release, nil
	}
	return r.WithContext(ctx), release, nil
}

// beginRouteContext is beginRoute for a caller that holds a context and no
// request (an operator's call of a computer's guest).
func (h *Handler) beginRouteContext(ctx context.Context, route *computerRoute) (context.Context, func(), *routeRefusal) {
	if route == nil || (route.Want == nil && route.Site == nil) {
		return ctx, func() {}, nil
	}
	if route.Site != nil {
		ctx = context.WithValue(ctx, siteRouteCtxKey{}, route.Site)
	}
	release := func() {}
	if route.Want != nil {
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		unpin, ref := h.placementRouter().view.register(*route.Want, func(ref *routeRefusal) { cancel(ref) })
		if ref != nil {
			cancel(ref)
			return ctx, func() {}, ref
		}
		release = func() { unpin(); cancel(nil) }
	}
	return ctx, release, nil
}

// cutCause is the route refusal that ended a request's context, or nil.
func cutCause(ctx context.Context) *routeRefusal {
	var ref *routeRefusal
	if errors.As(context.Cause(ctx), &ref) {
		return ref
	}
	return nil
}

// The reverse proxy's transport: the plain default transport, and, for a
// request routed to another site, the signed site headers over the tunnel.
type siteTransport struct {
	h *Handler
}

func (t *siteTransport) base() http.RoundTripper { return http.DefaultTransport }

// siteRequest is req as the site's vmctl receives it: the guest path under the
// site's forward prefix, signed as the guest path. The host dialled is the one
// the router validated for this request.
func (rt *placementRouter) siteRequest(req *http.Request, route *siteRoute) (*http.Request, error) {
	if err := rt.tunnel.CheckEndpoint(route.Endpoint); err != nil {
		return nil, fmt.Errorf("site endpoint refused: %w", err)
	}
	if u, err := url.Parse(route.Endpoint); err != nil || u.Host != req.URL.Host {
		return nil, errors.New("site endpoint is not the one routed to")
	}
	scrubSiteHeaders(req.Header)
	// The person's session stays at home: the site's controller never sees it,
	// and the guest is given none on the local path either.
	for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization"} {
		req.Header.Del(k)
	}
	signSiteRequest(rt.signKey, rt.keyID, route, req.Method, req.URL.EscapedPath(), req.URL.RawQuery, req.Header, time.Now(), rt.nonces())
	out := req.Clone(req.Context())
	out.URL.Path = siteforward.Prefix + req.URL.Path
	if req.URL.RawPath != "" {
		out.URL.RawPath = siteforward.Prefix + req.URL.RawPath
	}
	return out, nil
}

// siteWSTarget is the URL a websocket to a site is dialled at and the guest path
// that is signed for it. The path signed is the path dialled (under the forward
// prefix), and the host dialled is exactly the endpoint that passed the tunnel
// rule: any other host, port or credential is refused, never dialled.
func (rt *placementRouter) siteWSTarget(route *siteRoute, wsURL string) (dial, guestPath string, err error) {
	if err := rt.tunnel.CheckEndpoint(route.Endpoint); err != nil {
		return "", "", fmt.Errorf("site endpoint refused: %w", err)
	}
	ep, err := url.Parse(route.Endpoint)
	if err != nil {
		return "", "", err
	}
	u, err := url.Parse(wsURL)
	if err != nil || u.User != nil || u.Host != ep.Host {
		return "", "", errors.New("site dial host is not the endpoint that was checked")
	}
	guestPath = u.EscapedPath()
	u.Path = siteforward.Prefix + u.Path
	if u.RawPath != "" {
		u.RawPath = siteforward.Prefix + u.RawPath
	}
	return u.String(), guestPath, nil
}

func (t *siteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	route, _ := req.Context().Value(siteRouteCtxKey{}).(*siteRoute)
	if route == nil || t.h == nil {
		return t.base().RoundTrip(req)
	}
	rt := t.h.placementRouter()
	out, err := rt.siteRequest(req, route)
	if err != nil {
		return nil, err
	}
	resp, err := rt.siteHTTP.RoundTrip(out)
	if err == nil && resp.StatusCode == http.StatusConflict && resp.Header.Get(siteStaleHeader) != "" {
		// The far site says the computer is not placed on it at this epoch:
		// read the placements again and tell the client to retry.
		rt.view.forceRefresh()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		ref := &routeRefusal{Kind: routeKindStale, Message: "This computer moved to another host. Please retry.", RetryAfterSeconds: 1}
		body := fmt.Sprintf(`{"error":%q,"kind":%q,"retry_after_seconds":1}`, ref.Message, ref.Kind)
		h := http.Header{"Content-Type": {"application/json"}, "Retry-After": {"1"}}
		return &http.Response{
			Status: "503 Service Unavailable", StatusCode: http.StatusServiceUnavailable,
			Proto: resp.Proto, ProtoMajor: resp.ProtoMajor, ProtoMinor: resp.ProtoMinor,
			Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: req,
		}, nil
	}
	return resp, err
}

// cutFarewell is what an event stream is told at the cut, as one last event,
// before it ends cleanly.
func cutFarewell(ref *routeRefusal) []byte {
	return []byte("event: choir.cut\ndata: {\"kind\":" + strconv.Quote(ref.Kind) + ",\"retry\":true}\n\n")
}

// cutBody ends an event stream cleanly when its request was cut: the read that
// the cancellation failed returns the farewell event and then EOF.
type cutBody struct {
	io.ReadCloser
	ctx  context.Context
	rest []byte
	done bool
	mu   sync.Mutex
}

func (b *cutBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if len(b.rest) > 0 {
		n := copy(p, b.rest)
		b.rest = b.rest[n:]
		b.mu.Unlock()
		return n, nil
	}
	if b.done {
		b.mu.Unlock()
		return 0, io.EOF
	}
	b.mu.Unlock()
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		if ref := cutCause(b.ctx); ref != nil {
			b.mu.Lock()
			b.done = true
			b.rest = cutFarewell(ref)
			m := copy(p[n:], b.rest)
			b.rest = b.rest[m:]
			b.mu.Unlock()
			return n + m, nil
		}
	}
	return n, err
}

// modifyUpstreamResponse wraps event streams so a cut ends them with a reason.
func modifyUpstreamResponse(resp *http.Response) error {
	if resp == nil || resp.Request == nil {
		return nil
	}
	// A site's refusal of a page load becomes the notice, never its JSON.
	if ne, ok := noticeFromJSONRefusal(resp); ok {
		return ne
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		resp.Body = &cutBody{ReadCloser: resp.Body, ctx: resp.Request.Context()}
	}
	return nil
}

// defaultWSCloseGrace is how long a closing websocket waits for the far side
// to answer the close frame before both sockets are closed under it.
const defaultWSCloseGrace = 2 * time.Second

func (h *Handler) wsCloseGrace() time.Duration {
	if h.wsGrace > 0 {
		return h.wsGrace
	}
	return defaultWSCloseGrace
}

// StartPlacementView lets the placement reader run. cmd/proxy calls it once
// after NewHandler; until then (a handler built by a test, a tool) requests
// route by vmctl's answers alone, which is the behavior before placements.
func (h *Handler) StartPlacementView() {
	h.placementRouter().view.enabled.Store(true)
}
