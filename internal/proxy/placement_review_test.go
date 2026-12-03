package proxy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// The mover's contract (internal/placement/route_lag.go) is a sum of the
// reader's constants; this fails when they change past it.
func TestRouteLagBoundCoversTheReaderAndTheRouteCache(t *testing.T) {
	read, interval, maxAge, cache := placementViewReadTime, placementViewInterval, placementViewMaxAge, defaultRouteCacheTTL
	tail := interval + read
	if maxAge > tail {
		tail = maxAge
	}
	if got := read + tail + cache; got > placement.RouteLagBound {
		t.Fatalf("reader %v + max(interval %v + read, maxAge %v) + route cache %v = %v exceeds placement.RouteLagBound %v: the mover's wait is too short",
			read, interval, maxAge, cache, got, placement.RouteLagBound)
	}
}

// --- the real reader loop, with injected source and clock ---

func TestViewReaderLoopTicksSwapsGoesStaleAndIgnoresBadAnswers(t *testing.T) {
	var mu sync.Mutex
	rows := []placement.Placement{row("computer-a", "node-b", "placed", 1)}
	var fail atomic.Bool
	var slow atomic.Bool
	var calls atomic.Int64
	fetch := func(ctx context.Context) (*vmctl.PlacementSnapshot, error) {
		calls.Add(1)
		if slow.Load() {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if fail.Load() {
			return nil, errors.New("garbage")
		}
		mu.Lock()
		defer mu.Unlock()
		return &vmctl.PlacementSnapshot{Sites: routerSites, Placements: append([]placement.Placement(nil), rows...)}, nil
	}
	v := newPlacementView(fetch)
	v.readTimeout = 50 * time.Millisecond
	v.maxAge = 200 * time.Millisecond
	v.idleExit = time.Hour
	tick := make(chan time.Time)
	v.after = func(time.Duration) <-chan time.Time { return tick }
	v.enabled.Store(true)

	v.touch()
	waitFor(t, func() bool { _, _, ok := v.lookup("computer-a"); return ok })
	// A tick reads again and the view swaps.
	mu.Lock()
	rows = []placement.Placement{row("computer-a", "site-a", "placed", 2)}
	mu.Unlock()
	tick <- time.Now()
	waitFor(t, func() bool { p, _, ok := v.lookup("computer-a"); return ok && p.Epoch == 2 })
	// A garbage answer changes nothing.
	fail.Store(true)
	tick <- time.Now()
	waitFor(t, func() bool { return calls.Load() >= 3 })
	if p, _, ok := v.lookup("computer-a"); ok && p.Epoch != 2 {
		t.Fatalf("a bad answer changed the view: %+v", p)
	}
	// A slow answer is cut at the read timeout and the view then ages out.
	slow.Store(true)
	tick <- time.Now()
	waitFor(t, func() bool { _, _, ok := v.lookup("computer-a"); return !ok })
	// Recovery: the next good read makes it fresh again.
	slow.Store(false)
	fail.Store(false)
	tick <- time.Now()
	waitFor(t, func() bool { _, _, ok := v.lookup("computer-a"); return ok })
}

func TestViewReaderStopsWhenIdleAndStartsAgainOnATouch(t *testing.T) {
	var calls atomic.Int64
	v := newPlacementView(func(context.Context) (*vmctl.PlacementSnapshot, error) {
		calls.Add(1)
		return &vmctl.PlacementSnapshot{Sites: routerSites}, nil
	})
	v.idleExit = 20 * time.Millisecond
	v.after = func(time.Duration) <-chan time.Time { return time.After(15 * time.Millisecond) }
	// Not started: a touch reads nothing.
	v.touch()
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("a view that was not started read %d times", calls.Load())
	}
	v.enabled.Store(true)
	v.touch()
	waitFor(t, func() bool { return calls.Load() >= 1 })
	waitFor(t, func() bool { return !v.running.Load() })
	n := calls.Load()
	v.touch()
	waitFor(t, func() bool { return calls.Load() > n })
}

func TestViewOlderReadNeverOverwritesANewerOne(t *testing.T) {
	v := newPlacementView(nil)
	v.apply(2, &vmctl.PlacementSnapshot{Sites: routerSites, Placements: []placement.Placement{row("c", "site-a", "placed", 2)}})
	v.apply(1, &vmctl.PlacementSnapshot{Sites: routerSites, Placements: []placement.Placement{row("c", "node-b", "placed", 1)}})
	if p, _, ok := v.lookup("c"); !ok || p.Epoch != 2 {
		t.Fatalf("an older read overwrote a newer one: %+v", p)
	}
}

func TestForceRefreshIsSingleFlightAndRateLimited(t *testing.T) {
	var calls atomic.Int64
	release := make(chan struct{})
	v := newPlacementView(func(context.Context) (*vmctl.PlacementSnapshot, error) {
		calls.Add(1)
		<-release
		return &vmctl.PlacementSnapshot{Sites: routerSites}, nil
	})
	for i := 0; i < 50; i++ {
		v.forceRefresh()
	}
	waitFor(t, func() bool { return calls.Load() == 1 })
	close(release)
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < 50; i++ {
		v.forceRefresh()
	}
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("fifty stale answers made %d reads, want 1 inside a second", calls.Load())
	}
}

// --- decisions ---

func TestRouterDecisionsAgreeWithPinsOnUnknownStatesAndRemovedFacts(t *testing.T) {
	e := newRouterEnv(t)
	rt := e.h.placementRouter()
	d := rt.decide(row("c", "node-b", "mystery", 1), "active")
	if d.kind != decRefuse || violation(routeWant{ComputerID: "c", SiteID: "node-b", Epoch: 1}, map[string]placement.Placement{"c": row("c", "node-b", "mystery", 1)}) == nil {
		t.Fatalf("an unknown state: decide=%v, pin must refuse it too", d.kind)
	}
	// One predicate (placement.Placement.ClaimsSite): a removed row claims no
	// site, so the view's decision proceeds to vmctl, and a vmctl that answers
	// "placed elsewhere" for one has broken its contract, which is a
	// disagreement, never a silent proceed.
	rem := row("c", "site-a", "removed", 4)
	if d := rt.decide(rem, "active"); d.kind != decProceed || rem.ClaimsSite() {
		t.Fatalf("removed row: decide=%v claims=%v", d.kind, rem.ClaimsSite())
	}
	e.mu.Lock()
	e.elsewhere["rem"] = &vmctl.PlacedElsewhereError{ComputerID: "computer-rem", SiteID: "node-b", Epoch: 4, State: "removed"}
	e.mu.Unlock()
	w := e.do("rem", "/api/thing")
	if w.Code != 503 || body(w)["kind"] != routeKindPlacementError {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
}

func TestRouterIgnoresAViewThatDoesNotKnowItsOwnSite(t *testing.T) {
	e := newRouterEnv(t)
	e.h.placementRouter().localSite = "node-x" // a mismatched PROXY_SITE_ID
	e.setRows(routerSites, row("computer-q", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("q", "primary", "computer-q")
	if w := e.do("q", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("= %d %s: a mismatched site id must not turn home requests into refusals", w.Code, w.Body)
	}
}

// A read that must not wake or wait is refused at once, not held.
func TestRouterDoesNotHoldAReadThatMustNotWait(t *testing.T) {
	e := newRouterEnv(t)
	e.setRows(routerSites, row("computer-nw", "node-b", "moving", 2))
	e.refresh()
	e.h.placementRouter().ids.put("nw", "primary", "computer-nw")
	h := e.h
	target := &resolvedComputerTarget{ComputerID: "computer-nw", UserID: "nw", DesktopID: "primary", State: "active", ComputerURL: e.home.URL}
	start := time.Now()
	_, err := h.resolveActiveComputerURLForComputerTarget(context.Background(), &AuthResult{UserID: "nw", AuthMethod: "api_key", ComputerID: "computer-nw"}, target, "primary")
	var ref *routeRefusal
	if !errors.As(err, &ref) || ref.Kind != routeKindMoving || time.Since(start) > time.Second {
		t.Fatalf("err=%v after %v, want an immediate moving refusal", err, time.Since(start))
	}
	if h.placementRouter().holds.total != 0 {
		t.Fatal("a slot was taken")
	}
}

// --- authentication comes before any hold ---

func TestRouterUnauthenticatedRequestsNeverOccupyAHoldSlot(t *testing.T) {
	e := newRouterEnv(t)
	rt := e.h.placementRouter()
	rt.ids.put("victim", "primary", "computer-victim")
	e.setRows(routerSites, row("computer-victim", "node-b", "moving", 2))
	e.refresh()
	paths := []struct {
		name string
		h    http.HandlerFunc
		path string
	}{
		{"api", e.h.HandleProtectedAPI, "/api/thing"},
		{"bootstrap", e.h.HandleBootstrap, "/api/shell/bootstrap"},
		{"ws", e.h.HandleWS, "/api/ws"},
	}
	for _, p := range paths {
		for _, cookie := range []string{"", "choir_access=not-a-token", "choir_access=" + issueTestAccessJWTWithTTL(e.priv, "victim", -time.Minute)} {
			r := httptest.NewRequest(http.MethodGet, p.path, nil)
			if cookie != "" {
				r.Header.Set("Cookie", cookie)
			}
			w := httptest.NewRecorder()
			start := time.Now()
			p.h(w, r)
			if w.Code != http.StatusUnauthorized || time.Since(start) > time.Second {
				t.Fatalf("%s %q = %d after %v, want an immediate 401", p.name, cookie, w.Code, time.Since(start))
			}
		}
	}
	rt.holds.mu.Lock()
	defer rt.holds.mu.Unlock()
	if rt.holds.total != 0 || rt.holds.acquired != 0 {
		t.Fatalf("an unauthenticated request reached the hold gate: total %d acquired %d", rt.holds.total, rt.holds.acquired)
	}
}

func TestNonceSetPrunesByTimeAndStaysBounded(t *testing.T) {
	s := &nonceSet{max: 100, m: map[string]time.Time{}}
	now := time.Now()
	for i := 0; i < 100; i++ {
		if !s.add(string(rune('a'+i%26))+time.Duration(i).String(), now, time.Minute) {
			t.Fatalf("refused nonce %d under the cap", i)
		}
	}
	if s.add("overflow", now, time.Minute) {
		t.Fatal("a full window accepted another nonce")
	}
	// A minute later every nonce has expired and the set takes new ones.
	if !s.add("later", now.Add(2*time.Minute), time.Minute) || len(s.m) != 1 || len(s.order) != 1 {
		t.Fatalf("expired nonces were not dropped: %d %d", len(s.m), len(s.order))
	}
	if s.add("later", now.Add(2*time.Minute), time.Minute) {
		t.Fatal("a replay was accepted")
	}
}

func TestParseSiteEndpointsRefusesPlainHTTPToAPublicAddress(t *testing.T) {
	for _, ok := range []string{"a=https://site-a.example.invalid", "a=http://10.1.2.3:9", "a=http://127.0.0.1:9", "a=http://localhost:9"} {
		if _, err := parseSiteEndpoints(ok); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"a=http://203.0.113.9", "a=http://site-a.example.invalid"} {
		_, err := parseSiteEndpoints(bad)
		if err == nil {
			t.Fatalf("%s parsed: signed identity would cross it unencrypted", bad)
		}
		// The error says exactly what is accepted.
		for _, want := range []string{"localhost", "loopback or private IP address", "https"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: %q does not say %q", bad, err, want)
			}
		}
	}
}
