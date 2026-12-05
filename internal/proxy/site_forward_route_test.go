package proxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// A browser reaches a computer that was moved to a site: the proxy reads the
// site's endpoint from the row it already views, applies the mover's endpoint
// rule, signs, and sends over the tunnel to the real site controller
// (site_edge_fixture_test.go). Failure list, each a test here or in
// internal/siteforward and internal/vmctl:
//
//  1. a request for a computer placed on a site reaches its guest through the real
//     site route, with body, query, escaped path, status and identity;
//  2. an event stream and a websocket pass (TestRouterWebSocketAcrossAMove and the
//     stream test below);
//  3. an endpoint that is outside the tunnel, home's own, a name, https, a
//     loopback or in a guest pool is refused with the typed refusal and never dialled;
//  4. with no tunnel configured (no seam: no site enrolled) a remote placement is
//     refused and nothing is dialled; home-placed computers are as before;
//  5. after the computer moves back the proxy serves locally, and a forward signed
//     for the old placement is refused by the site;
//  6. the headers the site strips before the guest are at least those the proxy
//     strips (one list, checked here);
//  7. the endpoint is read from the row at the time of use: a row that changes
//     takes effect on the next request with no restart.

func TestARequestForASiteComputerReachesItsGuestThroughTheSiteRoute(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-amy", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("amy", "primary", "computer-amy")

	r := httptest.NewRequest(http.MethodPost, "/api/a%2Fb?x=1&y=2", strings.NewReader("payload"))
	r.Header.Set("Cookie", "choir_access="+issueTestAccessJWT(e.priv, "amy"))
	w := httptest.NewRecorder()
	e.h.HandleProtectedAPI(w, r)
	if w.Code != 200 || body(w)["from"] != "site-a" || body(w)["user"] != "amy" {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	if d := e.dials(); len(d) != 1 || d[0] != "10.66.0.2:8083" {
		t.Fatalf("dialled %v: the endpoint is the row's", d)
	}
	got := <-e.siteSeen
	if got.Get("X-Authenticated-User") != "amy" || got.Get("Cookie") != "" || got.Get("Authorization") != "" {
		t.Fatalf("the far guest saw %v", got)
	}
	if e.homeHits.Load() != 0 || e.resolveCalls.Load() != 0 {
		t.Fatal("a remote computer touched home's guest or vmctl")
	}
}

func TestAnEventStreamForASiteComputerPasses(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-ben", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("ben", "primary", "computer-ben")
	proxySrv := httptest.NewServer(http.HandlerFunc(e.h.HandleProtectedAPI))
	defer proxySrv.Close()
	req, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/api/stream", nil)
	req.Header.Set("Cookie", "choir_access="+issueTestAccessJWT(e.priv, "ben"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if !strings.Contains(string(buf[:n]), "hello") {
		t.Fatalf("first event = %q: a stream through the site must not wait for its end", buf[:n])
	}
	// The move away ends it cleanly with the reason, as for a local stream.
	e.setRows(routerSites, row("computer-ben", "site-a", "moving", 4))
	e.refresh()
	rest, err := io.ReadAll(resp.Body)
	if err != nil || !strings.Contains(string(rest), "event: choir.cut") {
		t.Fatalf("end = %q %v", rest, err)
	}
}

func TestASiteEndpointOutsideTheMoversRuleIsRefusedAndNeverDialled(t *testing.T) {
	for name, endpoint := range map[string]string{
		"outside the tunnel network": "http://10.99.0.2:8083",
		"home's own address":         "http://10.66.0.1:8083",
		"a host name":                "http://site-a.example.invalid:8083",
		"https":                      "https://10.66.0.2:8083",
		"loopback":                   "http://127.0.0.1:8083",
		"a guest pool":               "http://10.200.0.5:8083",
		"credentials":                "http://u:p@10.66.0.2:8083",
		"a path":                     "http://10.66.0.2:8083/x",
		"no port":                    "http://10.66.0.2",
		"empty":                      "",
	} {
		e := newRouterEnv(t)
		bad := placement.Site{ID: "site-a", State: "active", Epoch: 1, Endpoint: endpoint}
		e.setRows([]placement.Site{siteRow("node-b", "active"), bad}, row("computer-cal", "site-a", "placed", 3))
		e.refresh()
		e.h.placementRouter().ids.put("cal", "primary", "computer-cal")
		w := e.do("cal", "/api/thing")
		if w.Code != 503 || body(w)["kind"] != routeKindSiteUnset || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: = %d %s, want the typed site_not_configured 503", name, w.Code, w.Body)
		}
		if d := e.dials(); len(d) != 0 || e.edgeGuestHits.Load() != 0 {
			t.Errorf("%s: dialled %v", name, d)
		}
	}
}

func TestWithNoTunnelNoSiteIsReachedAndHomePlacedIsAsBefore(t *testing.T) {
	e := newRouterEnv(t)
	e.h.cfg.Tunnel = placement.Tunnel{} // no seam on this host
	e.h.router = nil
	e.h.routerOnce = sync.Once{}
	rt := e.h.placementRouter()
	rt.view.enabled.Store(true)
	rt.view.interval = 10 * time.Millisecond
	rt.view.maxAge = time.Minute
	e.setRows(routerSites, row("computer-dee", "site-a", "placed", 3), row("computer-eve", "node-b", "placed", 1))
	e.refresh()
	rt.ids.put("dee", "primary", "computer-dee")
	rt.ids.put("eve", "primary", "computer-eve")
	if w := e.do("dee", "/api/thing"); w.Code != 503 || body(w)["kind"] != routeKindSiteUnset {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	if len(e.dials()) != 0 {
		t.Fatal("dialled with no tunnel")
	}
	if w := e.do("eve", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("home-placed = %d %s", w.Code, w.Body)
	}
}

func TestTheEndpointIsReadFromTheRowAtTheTimeOfUse(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-fox", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("fox", "primary", "computer-fox")
	if w := e.do("fox", "/api/thing"); w.Code != 200 {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	// The operator re-enrols the site at an address outside the tunnel: the
	// next request is refused with no restart of the proxy.
	e.setRows([]placement.Site{siteRow("node-b", "active"), {ID: "site-a", State: "active", Epoch: 2, Endpoint: "http://10.99.0.2:8083"}}, row("computer-fox", "site-a", "placed", 3))
	e.refresh()
	n := len(e.dials())
	if w := e.do("fox", "/api/thing"); w.Code != 503 || body(w)["kind"] != routeKindSiteUnset {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	if len(e.dials()) != n {
		t.Fatal("dialled the new, invalid endpoint")
	}
}

func TestAfterAMoveBackTheProxyServesLocallyAndTheSiteRefusesTheOldForward(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-gil", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("gil", "primary", "computer-gil")
	if w := e.do("gil", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("on the site = %d %s", w.Code, w.Body)
	}
	// Home signs a forward for the old placement, as the proxy would, and keeps it.
	rt := e.h.placementRouter()
	old := func(nonce string) *http.Request {
		h := http.Header{"X-Authenticated-User": {"gil"}}
		signSiteRequest(rt.signKey, "", &siteRoute{SiteID: "site-a", ComputerID: "computer-gil", Epoch: 3}, "GET", "/api/thing", "", h, time.Now(), nonce)
		r, _ := http.NewRequest("GET", e.edge.URL+siteforward.Prefix+"/api/thing", nil)
		r.Header = h
		return r
	}
	if resp, err := http.DefaultClient.Do(old("before")); err != nil || resp.StatusCode != 200 {
		t.Fatalf("a forward before the move back: %v %v", resp, err)
	}
	// The move back: the site is told to stop at the newer epoch; the row says home.
	e.site.stops("computer-gil", 4)
	e.setRows(routerSites, row("computer-gil", "node-b", "placed", 4))
	e.refresh()
	hits := e.edgeGuestHits.Load()
	if w := e.do("gil", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("after the move back = %d %s", w.Code, w.Body)
	}
	resp, err := http.DefaultClient.Do(old("after"))
	if err != nil || resp.StatusCode != http.StatusConflict || resp.Header.Get(siteforward.StaleHeader) == "" {
		t.Fatalf("the old forward after the move back: %v %v", resp, err)
	}
	if e.edgeGuestHits.Load() != hits {
		t.Fatal("the site's guest was reached after the computer moved back")
	}
}

// The site strips before the guest every header the proxy strips on the way in:
// one list, kept in step by this test.
func TestTheSiteStripsEveryHeaderTheProxyStrips(t *testing.T) {
	have := map[string]bool{}
	for _, k := range siteforward.StripFromGuest {
		have[http.CanonicalHeaderKey(k)] = true
	}
	for _, k := range append(append([]string{"Authorization", "Cookie"}, clientIdentityHeaders...), proxyCarrierHeaders...) {
		if !have[http.CanonicalHeaderKey(k)] {
			t.Errorf("the site does not strip %s", k)
		}
	}
}

// vmctl says a computer is placed on another site and the placement view has not
// been read yet (the first request after the reader was idle, or a proxy that just
// started): the endpoint is the site row's, so the router reads the view once
// instead of refusing a computer that can be reached.
func TestTheFirstRequestReadsTheSiteRowWhenVmctlSaysElsewhere(t *testing.T) {
	e := newRouterEnv(t)
	e.h.placementRouter().view.enabled.Store(false) // no background reader: nothing has been read
	e.setRows(routerSites, row("computer-hub", "site-a", "placed", 3))
	e.mu.Lock()
	e.elsewhere["hub"] = &vmctl.PlacedElsewhereError{ComputerID: "computer-hub", SiteID: "site-a", Epoch: 3, State: "placed"}
	e.mu.Unlock()
	if w := e.do("hub", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
}

// The person's credentials stop at home: the site's controller never sees the
// session, on HTTP or on a websocket.
func TestThePersonsCredentialsNeverCrossTheTunnel(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-kim", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("kim", "primary", "computer-kim")
	check := func(what string) {
		t.Helper()
		e.site.mu.Lock()
		defer e.site.mu.Unlock()
		if len(e.site.incoming) == 0 {
			t.Fatalf("%s: the site received nothing", what)
		}
		for _, h := range e.site.incoming {
			for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization"} {
				if h.Get(k) != "" {
					t.Errorf("%s: the site received %s", what, k)
				}
			}
		}
		e.site.incoming = nil
	}
	r := e.req("kim", "/api/thing")
	r.Header.Set("Authorization", "Bearer secret")
	r.Header.Set("Proxy-Authorization", "Basic x")
	w := httptest.NewRecorder()
	e.h.HandleProtectedAPI(w, r)
	if w.Code != 200 {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	check("http")
	srv := wsProxy(e)
	defer srv.Close()
	c := dialWS(t, e, srv, "kim")
	defer c.Close()
	if got := echo(t, c, "x"); got != "site-a:x" {
		t.Fatalf("ws = %q", got)
	}
	check("ws")

	// And siteRequest itself removes them, whatever reached it.
	rt := e.h.placementRouter()
	in, _ := http.NewRequest("GET", siteAEndpoint+"/api/x", nil)
	in.Header.Set("Cookie", "choir_access=s")
	in.Header.Set("Authorization", "Bearer s")
	in.Header.Set("Proxy-Authorization", "Basic s")
	out, err := rt.siteRequest(in, &siteRoute{SiteID: "site-a", ComputerID: "computer-kim", Epoch: 3, Endpoint: siteAEndpoint})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization"} {
		if out.Header.Get(k) != "" {
			t.Errorf("siteRequest kept %s", k)
		}
	}
}

// A site header on a guest's answer does not make home re-read or retry.
func TestAGuestsStaleHeaderDoesNotMakeHomeRetry(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-lee", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("lee", "primary", "computer-lee")
	w := e.do("lee", "/api/liar")
	if w.Code != 200 || w.Body.String() != "liar" {
		t.Fatalf("through the real site = %d %s", w.Code, w.Body)
	}
	if w.Header().Get(siteStaleHeader) != "" {
		t.Fatal("the guest's stale header reached the browser")
	}
	// A site that answers 200 with the header (a faulty or hostile one) is not
	// believed either: only a 409 is a stale route.
	liar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(siteStaleHeader, "1")
		_, _ = io.WriteString(w, "from a liar")
	}))
	defer liar.Close()
	e.h.placementRouter().siteHTTP.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, liar.Listener.Addr().String())
	}
	e.h.placementRouter().siteHTTP.CloseIdleConnections()
	if w := e.do("lee", "/api/thing"); w.Code != 200 || w.Body.String() != "from a liar" {
		t.Fatalf("a 200 with the stale header = %d %s", w.Code, w.Body)
	}
	if e.resolveCalls.Load() != 0 {
		t.Fatal("home asked vmctl again because a 200 carried the header")
	}
}

// The websocket dial is signed for the path it dials and goes only to the host
// that passed the endpoint check.
func TestTheWebSocketDialIsSignedForItsPathAndOnlyToTheCheckedHost(t *testing.T) {
	e := newRouterEnv(t)
	rt := e.h.placementRouter()
	route := &siteRoute{SiteID: "site-a", ComputerID: "computer-x", Epoch: 3, Endpoint: siteAEndpoint}
	dial, guestPath, err := rt.siteWSTarget(route, "ws://10.66.0.2:8083/api/ws?x=1")
	if err != nil || guestPath != "/api/ws" || dial != "ws://10.66.0.2:8083"+siteforward.Prefix+"/api/ws?x=1" {
		t.Fatalf("= %q %q %v", dial, guestPath, err)
	}
	for _, bad := range []string{"ws://10.66.0.9:8083/api/ws", "ws://evil.example.invalid:8083/api/ws", "ws://10.66.0.2:9999/api/ws", "ws://u@10.66.0.2:8083/api/ws"} {
		if _, _, err := rt.siteWSTarget(route, bad); err == nil {
			t.Errorf("%s was accepted for dialling", bad)
		}
	}
	other := &siteRoute{SiteID: "site-a", ComputerID: "computer-x", Epoch: 3, Endpoint: "http://10.99.0.2:8083"}
	if _, _, err := rt.siteWSTarget(other, "ws://10.99.0.2:8083/api/ws"); err == nil {
		t.Error("an endpoint that fails the tunnel rule was dialled")
	}
}
