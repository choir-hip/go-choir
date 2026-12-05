package proxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Station P3 failure list, as tests (docs/design/multi-host-2026-12-02.md):
// home-placed unchanged; other-site routed there; moving held then released;
// moving past the bound; client cancels while held; flood bounded; other
// computers not held; epoch moves between resolve and dial; site not active;
// websocket across a move; event streams cut with a reason.

type routerEnv struct {
	t       *testing.T
	h       *Handler
	priv    ed25519.PrivateKey
	vm      *httptest.Server
	home    *httptest.Server
	siteG   *httptest.Server // the guest on site-a
	edge    *httptest.Server // site-a's edge
	homeKey ed25519.PublicKey

	mu               sync.Mutex
	snap             vmctl.PlacementSnapshot
	elsewhere        map[string]*vmctl.PlacedElsewhereError // user -> 409 answer
	onResolve        func(user string)
	placementsStatus int
	homeURL          string

	resolveCalls, placementCalls atomic.Int64
	homeSeen, siteSeen           chan http.Header
	edgePlacement                func(id string) (placement.Placement, error)
	edgeGuestHits                atomic.Int64
	homeHits                     atomic.Int64
}

// homeURLOverride makes vmctl answer the home guest's address as url.
func (e *routerEnv) homeURLOverride(url string) {
	e.mu.Lock()
	e.homeURL = url
	e.mu.Unlock()
}

func (e *routerEnv) setRows(sites []placement.Site, rows ...placement.Placement) {
	e.mu.Lock()
	e.snap = vmctl.PlacementSnapshot{SiteID: "node-b", Sites: sites, Placements: rows}
	e.mu.Unlock()
}

func (e *routerEnv) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := e.h.placementRouter().view.refresh(ctx); err != nil {
		e.t.Fatalf("refresh: %v", err)
	}
}

func siteRow(id, state string) placement.Site { return placement.Site{ID: id, State: state, Epoch: 1} }
func row(id, site, state string, epoch int64) placement.Placement {
	return placement.Placement{ComputerID: id, SiteID: site, State: state, Epoch: epoch}
}

var routerSites = []placement.Site{siteRow("node-b", "active"), siteRow("site-a", "active")}

func sseAndEcho(hits *atomic.Int64, seen chan http.Header, tag string) http.Handler {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(mt, []byte(tag+":"+string(msg)))
		}
	})
	mux.HandleFunc("/api/stream", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "data: hello\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case seen <- r.Header.Clone():
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"from": tag, "user": r.Header.Get("X-Authenticated-User"), "path": r.URL.Path})
	})
	return mux
}

func newRouterEnv(t *testing.T) *routerEnv {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	e := &routerEnv{t: t, priv: priv, elsewhere: map[string]*vmctl.PlacedElsewhereError{},
		homeSeen: make(chan http.Header, 16), siteSeen: make(chan http.Header, 16), placementsStatus: 200}
	e.setRows(routerSites)

	e.home = httptest.NewServer(sseAndEcho(&e.homeHits, e.homeSeen, "home"))
	e.siteG = httptest.NewServer(sseAndEcho(&e.edgeGuestHits, e.siteSeen, "site-a"))
	t.Cleanup(e.home.Close)
	t.Cleanup(e.siteG.Close)

	// A key pair for the home's signature; the edge holds the public half.
	hpub, hpriv, _ := ed25519.GenerateKey(rand.Reader)
	e.homeKey = hpub
	der, _ := x509.MarshalPKCS8PrivateKey(hpriv)
	keyPath := filepath.Join(t.TempDir(), "site.pem")
	_ = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)

	e.edgePlacement = func(id string) (placement.Placement, error) {
		return placement.Placement{ComputerID: id, SiteID: "site-a", State: placement.StatePlaced, Epoch: 3}, nil
	}
	e.edge = httptest.NewServer(NewSiteEdge(SiteEdgeConfig{
		SiteID: "site-a", HomeKey: hpub,
		Placements: edgePlacements(func(ctx context.Context, id string) (placement.Placement, error) { return e.edgePlacement(id) }),
		GuestURL:   func(context.Context, string) (string, error) { return e.siteG.URL, nil },
	}))
	t.Cleanup(e.edge.Close)

	vmux := http.NewServeMux()
	vmux.HandleFunc("/internal/vmctl/resolve", func(w http.ResponseWriter, r *http.Request) {
		e.resolveCalls.Add(1)
		var req struct {
			UserID string `json:"user_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		e.mu.Lock()
		pe, onResolve := e.elsewhere[req.UserID], e.onResolve
		e.mu.Unlock()
		if onResolve != nil {
			onResolve(req.UserID)
		}
		if pe != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "elsewhere", "kind": "placed_elsewhere", "computer_id": pe.ComputerID,
				"site_id": pe.SiteID, "placement_epoch": pe.Epoch, "placement_state": pe.State})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"vm_id": "vm-" + req.UserID, "computer_id": "computer-" + req.UserID, "user_id": req.UserID,
			"desktop_id": "primary", "computer_url": e.guestURL(), "state": "active"})
	})
	vmux.HandleFunc("/internal/vmctl/placements", func(w http.ResponseWriter, r *http.Request) {
		e.placementCalls.Add(1)
		e.mu.Lock()
		snap, status := e.snap, e.placementsStatus
		e.mu.Unlock()
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(snap)
	})
	e.vm = httptest.NewServer(vmux)
	t.Cleanup(e.vm.Close)

	// The placement reader outlives the test (it exits only after the view's
	// idle time), and e.vm is closed at cleanup: a read after that dials a
	// port another test's server may by then hold (CI failed expand tests
	// with "unexpected paper call GET /internal/vmctl/placements"). The
	// source reads vmctl as the default source does, and stops reading once
	// the test is over.
	var over atomic.Bool
	t.Cleanup(func() { over.Store(true) })
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, ComputerURL: e.home.URL, VmctlURL: e.vm.URL, AuthPublicKeyPath: "/unused",
		SiteEndpoints: map[string]string{"site-a": e.edge.URL}, SiteSigningKeyPath: keyPath,
		PlacementSource: func(ctx context.Context) (*vmctl.PlacementSnapshot, error) {
			if over.Load() {
				return nil, errors.New("test over")
			}
			return e.h.vmctlClient.Placements(ctx)
		}}, pub)
	if err != nil {
		t.Fatal(err)
	}
	e.h = h
	rt := h.placementRouter()
	rt.view.enabled.Store(true)
	rt.view.interval = 10 * time.Millisecond
	rt.view.maxAge = time.Minute
	rt.holdBound = 5 * time.Second
	return e
}

type edgePlacements func(ctx context.Context, id string) (placement.Placement, error)

func (f edgePlacements) Placement(ctx context.Context, id string) (placement.Placement, error) {
	return f(ctx, id)
}

func (e *routerEnv) req(user string, path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Cookie", "choir_access="+issueTestAccessJWT(e.priv, user))
	return r
}

func (e *routerEnv) do(user, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.h.HandleProtectedAPI(w, e.req(user, path))
	return w
}

func body(w *httptest.ResponseRecorder) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return m
}

// --- home-placed computers: unchanged ---

func TestRouterHomePlacedIsUnchanged(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-alice", "node-b", "placed", 1))
	e.refresh()

	// Spoofed site headers and identity never reach the guest.
	r := e.req("alice", "/api/thing?q=1")
	for _, k := range siteForwardHeaders {
		r.Header.Set(k, "forged")
	}
	r.Header.Set("X-Authenticated-User", "mallory")
	w := httptest.NewRecorder()
	e.h.HandleProtectedAPI(w, r)
	if w.Code != 200 || body(w)["from"] != "home" || body(w)["user"] != "alice" {
		t.Fatalf("home request = %d %s", w.Code, w.Body)
	}
	got := <-e.homeSeen
	for _, k := range siteForwardHeaders {
		if got.Get(k) != "" {
			t.Fatalf("site header %s reached the guest: %q", k, got.Get(k))
		}
	}
	// The same vmctl conversation as before: one resolve, then the route
	// cache answers (the only new call is the placements read).
	if e.resolveCalls.Load() != 1 {
		t.Fatalf("resolve calls = %d, want 1", e.resolveCalls.Load())
	}
	if w := e.do("alice", "/api/thing"); w.Code != 200 || e.resolveCalls.Load() != 1 {
		t.Fatalf("second request = %d, resolves %d (route cache must still serve)", w.Code, e.resolveCalls.Load())
	}
	if e.edgeGuestHits.Load() != 0 {
		t.Fatal("home-placed request reached a site")
	}
}

func TestRouterHomePlacedSurvivesAnUnreadablePlacementView(t *testing.T) {
	e := newRouterEnv(t)
	e.mu.Lock()
	e.placementsStatus = 500
	e.mu.Unlock()
	// No view has ever been read: the request goes the way it always went.
	if w := e.do("bob", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("with no view = %d %s", w.Code, w.Body)
	}
	// A view that aged out is ignored the same way.
	e.mu.Lock()
	e.placementsStatus = 200
	e.mu.Unlock()
	e.setRows(routerSites, row("computer-bob", "site-a", "placed", 3))
	e.refresh()
	e.mu.Lock()
	e.placementsStatus = 500
	e.mu.Unlock()
	e.h.placementRouter().view.maxAge = time.Nanosecond
	time.Sleep(5 * time.Millisecond)
	e.h.dropRouteCache("bob", "primary")
	if w := e.do("bob", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("with an aged-out view = %d %s (vmctl is the authority then)", w.Code, w.Body)
	}
}

// --- other site ---

func TestRouterOtherSiteRoutedThereWithSignedIdentity(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-carol", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("carol", "primary", "computer-carol")

	r := e.req("carol", "/api/thing")
	r.Header.Set("X-Choir-Site-Computer", "computer-evil")
	r.Header.Set("X-Authenticated-Computer", "evil")
	w := httptest.NewRecorder()
	e.h.HandleProtectedAPI(w, r)
	if w.Code != 200 || body(w)["from"] != "site-a" || body(w)["user"] != "carol" {
		t.Fatalf("remote request = %d %s", w.Code, w.Body)
	}
	if e.homeHits.Load() != 0 || e.resolveCalls.Load() != 0 {
		t.Fatalf("home guest hits %d, vmctl resolves %d: a remote computer must touch neither", e.homeHits.Load(), e.resolveCalls.Load())
	}
	got := <-e.siteSeen
	if got.Get("X-Authenticated-Computer") != "" || got.Get(siteHdrComputer) != "" || got.Get(siteHdrSignature) != "" {
		t.Fatalf("site headers or a forged identity reached the far guest: %v", got)
	}
}

func TestRouterLearnsTheSiteFromVmctlWhenTheIdIsUnknown(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-dora", "site-a", "placed", 3))
	e.mu.Lock()
	e.elsewhere["dora"] = &vmctl.PlacedElsewhereError{ComputerID: "computer-dora", SiteID: "site-a", Epoch: 3, State: "placed"}
	e.mu.Unlock()
	if w := e.do("dora", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	if e.homeHits.Load() != 0 {
		t.Fatal("the home guest was reached")
	}
}

func TestRouterSiteEdgeRefusesWhatIsNotPlacedOnIt(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-erin", "site-a", "placed", 3))
	e.refresh()
	e.h.placementRouter().ids.put("erin", "primary", "computer-erin")
	// The site's own record says the computer is at another epoch.
	e.edgePlacement = func(id string) (placement.Placement, error) {
		return placement.Placement{ComputerID: id, SiteID: "site-a", State: placement.StatePlaced, Epoch: 4}, nil
	}
	w := e.do("erin", "/api/thing")
	if w.Code != 503 || body(w)["kind"] != routeKindStale || w.Header().Get("Retry-After") == "" {
		t.Fatalf("stale route = %d %s", w.Code, w.Body)
	}
	if e.edgeGuestHits.Load() != 0 {
		t.Fatal("a guest was reached for a computer not placed on the site")
	}
	// Placed elsewhere / moving on the site's record: also refused.
	for _, p := range []placement.Placement{
		{SiteID: "node-b", State: placement.StatePlaced, Epoch: 3},
		{SiteID: "site-a", State: placement.StateMoving, Epoch: 3},
	} {
		p := p
		e.edgePlacement = func(id string) (placement.Placement, error) { p.ComputerID = id; return p, nil }
		if w := e.do("erin", "/api/thing"); w.Code != 503 {
			t.Fatalf("%+v = %d", p, w.Code)
		}
	}
	if e.edgeGuestHits.Load() != 0 {
		t.Fatal("a guest was reached")
	}
}

func TestSiteEdgeRefusesUnsignedForgedAndReplayedRequests(t *testing.T) {
	e := newRouterEnv(t)
	do := func(mod func(*http.Request)) int {
		r, _ := http.NewRequest(http.MethodGet, e.edge.URL+"/api/thing", nil)
		mod(r)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if c := do(func(r *http.Request) { r.Header.Set("X-Authenticated-User", "root") }); c != 403 {
		t.Fatalf("unsigned = %d", c)
	}
	rt := e.h.placementRouter()
	signed := func(site string, epoch int64, now time.Time, nonce string, user string) func(*http.Request) {
		return func(r *http.Request) {
			r.Header.Set("X-Authenticated-User", user)
			signSiteRequest(rt.signKey, "", &siteRoute{SiteID: site, ComputerID: "computer-x", Epoch: epoch}, r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header, now, nonce)
		}
	}
	if c := do(signed("site-a", 3, time.Now(), "n1", "u")); c != 200 {
		t.Fatalf("signed = %d", c)
	}
	if c := do(signed("site-a", 3, time.Now(), "n1", "u")); c != 403 {
		t.Fatalf("replayed nonce = %d", c)
	}
	if c := do(signed("site-b", 3, time.Now(), "n2", "u")); c != 403 {
		t.Fatalf("signed for another site = %d", c)
	}
	if c := do(signed("site-a", 3, time.Now().Add(-5*time.Minute), "n3", "u")); c != 403 {
		t.Fatalf("old = %d", c)
	}
	if c := do(func(r *http.Request) {
		signed("site-a", 3, time.Now(), "n4", "u")(r)
		r.Header.Set("X-Authenticated-User", "root") // identity changed after signing
	}); c != 403 {
		t.Fatalf("tampered identity = %d", c)
	}
	if c := do(func(r *http.Request) {
		signed("site-a", 3, time.Now(), "n5", "u")(r)
		r.URL.Path = "/api/other" // path changed after signing
	}); c != 403 {
		t.Fatalf("tampered path = %d", c)
	}
}

func TestRouterSiteStatesAndConfiguration(t *testing.T) {
	e := newRouterEnv(t)
	e.h.placementRouter().ids.put("fay", "primary", "computer-fay")
	for state, want := range map[string]int{"active": 200, "draining": 200, "unreachable": 503, "lost": 503, "retired": 503, "joining": 503} {
		e.setRows([]placement.Site{siteRow("node-b", "active"), siteRow("site-a", state)}, row("computer-fay", "site-a", "placed", 3))
		e.refresh()
		w := e.do("fay", "/api/thing")
		if w.Code != want {
			t.Fatalf("site %s = %d %s, want %d", state, w.Code, w.Body, want)
		}
		if want == 503 && (body(w)["kind"] != routeKindSiteDown || w.Header().Get("Retry-After") == "") {
			t.Fatalf("site %s answer is not the typed 503: %s", state, w.Body)
		}
	}
	// A site with no configured endpoint is refused, and nothing is sent.
	e.setRows(append([]placement.Site{siteRow("site-z", "active")}, routerSites...), row("computer-fay", "site-z", "placed", 1))
	e.refresh()
	if w := e.do("fay", "/api/thing"); w.Code != 503 || body(w)["kind"] != routeKindSiteUnset {
		t.Fatalf("unconfigured = %d %s", w.Code, w.Body)
	}
	// The home site being marked draining changes nothing for its own computers.
	e.setRows([]placement.Site{siteRow("node-b", "draining")}, row("computer-gus", "node-b", "placed", 1))
	e.refresh()
	if w := e.do("gus", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("home draining = %d %s", w.Code, w.Body)
	}
}

// --- moving ---

func TestRouterMovingIsHeldThenReleasedToTheNewSite(t *testing.T) {
	e := newRouterEnv(t)
	e.h.placementRouter().ids.put("hal", "primary", "computer-hal")
	e.setRows(routerSites, row("computer-hal", "node-b", "moving", 2))
	e.refresh()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do("hal", "/api/thing") }()
	select {
	case <-done:
		t.Fatal("a request for a moving computer was not held")
	case <-time.After(150 * time.Millisecond):
	}
	if e.homeHits.Load() != 0 || e.edgeGuestHits.Load() != 0 {
		t.Fatal("a held request reached a guest")
	}
	e.setRows(routerSites, row("computer-hal", "site-a", "placed", 3))
	select {
	case w := <-done:
		if w.Code != 200 || body(w)["from"] != "site-a" {
			t.Fatalf("released = %d %s, want the new site's answer", w.Code, w.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("held request was not released after the move")
	}
	if e.homeHits.Load() != 0 {
		t.Fatal("the old site received traffic")
	}
}

func TestRouterMovingPastTheBoundIsATypedRetryable503(t *testing.T) {
	e := newRouterEnv(t)
	e.h.placementRouter().holdBound = 120 * time.Millisecond
	e.h.placementRouter().ids.put("ivy", "primary", "computer-ivy")
	e.setRows(routerSites, row("computer-ivy", "node-b", "moving", 2))
	e.refresh()
	start := time.Now()
	w := e.do("ivy", "/api/thing")
	if w.Code != 503 || body(w)["kind"] != routeKindMoving || w.Header().Get("Retry-After") == "" {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > 2*time.Second {
		t.Fatalf("held for %v, want about the bound", d)
	}
	if e.homeHits.Load() != 0 || e.edgeGuestHits.Load() != 0 {
		t.Fatal("a guest was reached while moving")
	}
}

func TestRouterClientCancelWhileHeldFreesTheSlot(t *testing.T) {
	e := newRouterEnv(t)
	rt := e.h.placementRouter()
	rt.ids.put("jo", "primary", "computer-jo")
	e.setRows(routerSites, row("computer-jo", "node-b", "moving", 2))
	e.refresh()
	ctx, cancel := context.WithCancel(context.Background())
	r := e.req("jo", "/api/thing").WithContext(ctx)
	done := make(chan struct{})
	go func() { e.h.HandleProtectedAPI(httptest.NewRecorder(), r); close(done) }()
	waitFor(t, func() bool { rt.holds.mu.Lock(); defer rt.holds.mu.Unlock(); return rt.holds.total == 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a canceled client stayed held")
	}
	rt.holds.mu.Lock()
	defer rt.holds.mu.Unlock()
	if rt.holds.total != 0 || len(rt.holds.per) != 0 {
		t.Fatalf("hold slots leaked: %d %v", rt.holds.total, rt.holds.per)
	}
}

func TestRouterFloodWhileHeldIsBoundedAndOtherComputersAreNotHeld(t *testing.T) {
	e := newRouterEnv(t)
	rt := e.h.placementRouter()
	rt.holds.maxPerCompu, rt.holds.maxTotal = 3, 5
	rt.ids.put("kim", "primary", "computer-kim")
	e.setRows(routerSites, row("computer-kim", "node-b", "moving", 2), row("computer-lee", "node-b", "placed", 1))
	e.refresh()
	rt.ids.put("lee", "primary", "computer-lee")

	var refused, served atomic.Int64
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			e.h.HandleProtectedAPI(w, e.req("kim", "/api/thing").WithContext(ctx))
			if w.Code == 503 && body(w)["kind"] == routeKindHoldFull {
				refused.Add(1)
			}
		}()
	}
	waitFor(t, func() bool { return refused.Load() == 17 })
	rt.holds.mu.Lock()
	held := rt.holds.total
	rt.holds.mu.Unlock()
	if held != 3 {
		t.Fatalf("held = %d, want exactly the per-computer bound 3", held)
	}
	// Another computer is not held by any of this.
	start := time.Now()
	if w := e.do("lee", "/api/thing"); w.Code != 200 || time.Since(start) > time.Second {
		t.Fatalf("other computer = %d after %v", w.Code, time.Since(start))
	}
	served.Add(1)
	cancel()
	wg.Wait()
	rt.holds.mu.Lock()
	defer rt.holds.mu.Unlock()
	if rt.holds.total != 0 {
		t.Fatalf("slots leaked: %d", rt.holds.total)
	}
}

// --- stale routes ---

func TestRouterEpochMovesBetweenResolveAndDial(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-mo", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("mo", "primary", "computer-mo")
	// While vmctl is answering the resolve, the placement moves on and the
	// view reads it: the old site must not be dialed.
	e.mu.Lock()
	e.onResolve = func(string) {
		e.setRows(routerSites, row("computer-mo", "site-a", "placed", 2))
		e.refresh()
	}
	e.mu.Unlock()
	w := e.do("mo", "/api/thing")
	if w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("= %d %s, want a typed retryable 503", w.Code, w.Body)
	}
	if e.homeHits.Load() != 0 {
		t.Fatal("the old site received traffic after the epoch moved")
	}
	// The retry goes to the new site.
	e.edgePlacement = func(id string) (placement.Placement, error) {
		return placement.Placement{ComputerID: id, SiteID: "site-a", State: placement.StatePlaced, Epoch: 2}, nil
	}
	e.mu.Lock()
	e.onResolve = nil
	e.mu.Unlock()
	if w := e.do("mo", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("retry = %d %s", w.Code, w.Body)
	}
}

// --- streams and websockets ---

func TestRouterEventStreamIsCutCleanlyWithAReason(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-ned", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("ned", "primary", "computer-ned")
	proxySrv := httptest.NewServer(http.HandlerFunc(e.h.HandleProtectedAPI))
	defer proxySrv.Close()
	req, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/api/stream", nil)
	req.Header.Set("Cookie", "choir_access="+issueTestAccessJWT(e.priv, "ned"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if !strings.Contains(string(buf[:n]), "hello") {
		t.Fatalf("first event = %q", buf[:n])
	}
	e.setRows(routerSites, row("computer-ned", "node-b", "moving", 2))
	e.refresh()
	rest, err := io.ReadAll(resp.Body)
	if err != nil || !strings.Contains(string(rest), "event: choir.cut") || !strings.Contains(string(rest), routeKindMoving) {
		t.Fatalf("stream end = %q err=%v, want a clean end with the cut event", rest, err)
	}
}

func wsProxy(e *routerEnv) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ws", e.h.HandleWS)
	return httptest.NewServer(mux)
}

func dialWS(t *testing.T, e *routerEnv, srv *httptest.Server, user string) *websocket.Conn {
	h := http.Header{"Cookie": {"choir_access=" + issueTestAccessJWT(e.priv, user)}}
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws", h)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return c
}

func echo(t *testing.T, c *websocket.Conn, msg string) string {
	t.Helper()
	_ = c.WriteMessage(websocket.TextMessage, []byte(msg))
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, got, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(got)
}

func TestRouterWebSocketAcrossAMove(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-pat", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("pat", "primary", "computer-pat")
	srv := wsProxy(e)
	defer srv.Close()

	c := dialWS(t, e, srv, "pat")
	defer c.Close()
	if got := echo(t, c, "one"); got != "home:one" {
		t.Fatalf("home ws = %q", got)
	}
	// The move begins: the open connection is closed with a code and a reason
	// the client can act on.
	e.setRows(routerSites, row("computer-pat", "node-b", "moving", 2))
	e.refresh()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err := c.ReadMessage()
	ce, ok := err.(*websocket.CloseError)
	if !ok || ce.Code != websocket.CloseServiceRestart || ce.Text != routeKindMoving {
		t.Fatalf("close = %v, want 1012 %s", err, routeKindMoving)
	}
	// A reconnect during the move is held, and lands on the new site, relayed
	// with the signed identity.
	var c2 *websocket.Conn
	opened := make(chan struct{})
	go func() { c2 = dialWS(t, e, srv, "pat"); close(opened) }()
	select {
	case <-opened:
		t.Fatal("a websocket for a moving computer was not held")
	case <-time.After(150 * time.Millisecond):
	}
	e.setRows(routerSites, row("computer-pat", "site-a", "placed", 3))
	select {
	case <-opened:
	case <-time.After(3 * time.Second):
		t.Fatal("held websocket was not released")
	}
	defer c2.Close()
	if got := echo(t, c2, "two"); got != "site-a:two" {
		t.Fatalf("relayed ws = %q", got)
	}
}

// --- the wire contract ---

func TestSiteForwardSignatureCoversWhatTheEdgeTrusts(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	h := http.Header{"X-Authenticated-User": {"u"}}
	signSiteRequest(priv, "k", &siteRoute{SiteID: "site-a", ComputerID: "c", Epoch: 7}, "GET", "/a%2Fb", "x=1", h, now, "n")
	mk := func() *http.Request {
		r := httptest.NewRequest("GET", "/a%2Fb?x=1", nil)
		r.Header = h.Clone()
		return r
	}
	if _, err := VerifySiteForward(pub, "site-a", mk(), now); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*http.Request){
		"epoch":  func(r *http.Request) { r.Header.Set(siteHdrEpoch, "8") },
		"comp":   func(r *http.Request) { r.Header.Set(siteHdrComputer, "d") },
		"user":   func(r *http.Request) { r.Header.Set("X-Authenticated-User", "v") },
		"scopes": func(r *http.Request) { r.Header.Set("X-Authenticated-Scopes", "admin") },
		"query":  func(r *http.Request) { r.URL.RawQuery = "x=2" },
		"method": func(r *http.Request) { r.Method = "POST" },
	} {
		r := mk()
		mod(r)
		if _, err := VerifySiteForward(pub, "site-a", r, now); err == nil {
			t.Fatalf("a changed %s verified", name)
		}
	}
}

func TestParseSiteEndpointsRefusesCredentialsAndOtherSchemes(t *testing.T) {
	if m, err := parseSiteEndpoints("a=https://site-a.example.invalid/, b=http://10.0.0.2:9"); err != nil || m["a"] != "https://site-a.example.invalid" || len(m) != 2 {
		t.Fatalf("%v %v", m, err)
	}
	for _, bad := range []string{"a", "a=ftp://x", "a=https://u:p@x", "=https://x"} {
		if _, err := parseSiteEndpoints(bad); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(fmt.Sprint("condition not reached"))
}

func (e *routerEnv) guestURL() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.homeURL != "" {
		return e.homeURL
	}
	return e.home.URL
}
