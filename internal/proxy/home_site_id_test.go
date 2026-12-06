package proxy

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Failure list: no proxy configuration and no new wire field names home. The
// snapshot vmctl has always served carries `site_id`, the id of the vmctl that
// serves it, and only home's vmctl serves that endpoint (a site's has no
// placements route), so that is home's id.
//
//  1. With PROXY_SITE_ID unset the router's local site is the snapshot's
//     site_id; PROXY_SITE_ID still wins.
//  2. An OLD vmctl's body (site_id node-b, rows, nothing else) routes a computer
//     placed on node-b locally and one placed on site-a remotely, through
//     routeThrough, not only known().
//  3. With a home of node-a a row on node-a is local and a row on another site
//     is remote.
//  4. Before any snapshot the view is not used: a home computer is resolved by
//     vmctl as before placements, and a 409 "placed elsewhere" fact is never
//     forwarded on a guess (never the another-site branch while local is
//     unknown): it is refused, retryable.

const oldVmctlBody = `{"site_id":"node-b","sites":[
 {"site_id":"node-b","class":"server","roles":["edge","home","site"],"endpoint":"","state":"active","epoch":1},
 {"site_id":"site-a","class":"platform-server","roles":["site"],"endpoint":"http://10.66.0.2:8083","state":"active","epoch":1}],
 "placements":[
 {"computer_id":"computer-alice","site_id":"node-b","epoch":1,"state":"placed"},
 {"computer_id":"computer-dora","site_id":"site-a","epoch":3,"state":"placed"}],
 "count":2}`

const homeABody = `{"site_id":"node-a","sites":[
 {"site_id":"node-a","class":"server","roles":["edge","home","site"],"endpoint":"","state":"active","epoch":1},
 {"site_id":"site-a","class":"platform-server","roles":["site"],"endpoint":"http://10.66.0.2:8083","state":"active","epoch":1}],
 "placements":[
 {"computer_id":"computer-alice","site_id":"node-a","epoch":1,"state":"placed"},
 {"computer_id":"computer-dora","site_id":"site-a","epoch":3,"state":"placed"}],
 "count":2}`

func (e *routerEnv) setBody(body string) {
	e.t.Helper()
	var snap vmctl.PlacementSnapshot
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		e.t.Fatal(err)
	}
	e.mu.Lock()
	e.snap = snap
	e.mu.Unlock()
}

func TestTheRoutersLocalSiteIsTheSnapshotsSiteIDAndAProxyIDWins(t *testing.T) {
	var snap vmctl.PlacementSnapshot
	if err := json.Unmarshal([]byte(homeABody), &snap); err != nil {
		t.Fatal(err)
	}
	rt := newPlacementRouter(&Config{}, func(context.Context) (*vmctl.PlacementSnapshot, error) { return &snap, nil })
	if id, ok := rt.local(); ok {
		t.Fatalf("local site before any snapshot = %q", id)
	}
	if err := rt.view.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if id, ok := rt.local(); !ok || id != "node-a" {
		t.Fatalf("local site = %q %v", id, ok)
	}
	// node-b is a remote site when node-a is home: a row on it is not local.
	d := rt.decide(placement.Placement{ComputerID: "c", SiteID: "node-b", State: placement.StatePlaced, Epoch: 1}, placement.Site{ID: "node-b", State: placement.SiteActive})
	if d.kind != decRefuse || d.refusal == nil || d.refusal.Kind != routeKindSiteUnset {
		t.Fatalf("a row on node-b with home node-a = %+v, want a site_unset refusal (remote, no endpoint)", d)
	}
	own := newPlacementRouter(&Config{SiteID: "site-x"}, func(context.Context) (*vmctl.PlacementSnapshot, error) { return &snap, nil })
	_ = own.view.refresh(context.Background())
	if id, ok := own.local(); !ok || id != "site-x" {
		t.Fatalf("PROXY_SITE_ID lost: %q %v", id, ok)
	}
}

func TestAnOldVmctlsSnapshotRoutesHomeComputersLocallyAndSiteComputersRemotely(t *testing.T) {
	e := newRouterEnv(t)
	e.setBody(oldVmctlBody)
	e.refresh()
	if w := e.do("alice", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("alice (placed on node-b) = %d %s", w.Code, w.Body)
	}
	if e.edgeGuestHits.Load() != 0 {
		t.Fatal("a computer on node-b was sent to a site")
	}
	e.h.placementRouter().ids.put("dora", "primary", "computer-dora")
	if w := e.do("dora", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("dora (placed on site-a) = %d %s", w.Code, w.Body)
	}
}

func TestWithHomeNodeAARowOnNodeAIsLocalAndASiteRowIsRemote(t *testing.T) {
	e := newRouterEnv(t)
	e.setBody(homeABody)
	e.refresh()
	if w := e.do("alice", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("alice (placed on node-a, home) = %d %s", w.Code, w.Body)
	}
	e.h.placementRouter().ids.put("dora", "primary", "computer-dora")
	if w := e.do("dora", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("dora = %d %s", w.Code, w.Body)
	}
}

func TestBeforeAnySnapshotAHomeComputerIsResolvedByVmctlAndAFactIsNeverForwardedOnAGuess(t *testing.T) {
	e := newRouterEnv(t)
	e.mu.Lock()
	e.placementsStatus = 500 // no snapshot ever lands
	e.elsewhere["dora"] = &vmctl.PlacedElsewhereError{ComputerID: "computer-dora", SiteID: "site-a", Epoch: 3, State: "placed"}
	e.mu.Unlock()
	if w := e.do("alice", "/api/thing"); w.Code != 200 || body(w)["from"] != "home" {
		t.Fatalf("a home computer before any snapshot = %d %s", w.Code, w.Body)
	}
	if e.resolveCalls.Load() == 0 {
		t.Fatal("vmctl was not asked")
	}
	w := e.do("dora", "/api/thing")
	if w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("a fact with an unknown local site = %d %s, want a retryable 503", w.Code, w.Body)
	}
	if e.edgeGuestHits.Load() != 0 || len(e.dials()) != 0 {
		t.Fatalf("a request was forwarded to a site on a guess: hits=%d dials=%v", e.edgeGuestHits.Load(), e.dials())
	}
	// Once a snapshot lands the same request goes to the site.
	e.mu.Lock()
	e.placementsStatus = 200
	e.mu.Unlock()
	e.setBody(oldVmctlBody)
	if w := e.do("dora", "/api/thing"); w.Code != 200 || body(w)["from"] != "site-a" {
		t.Fatalf("after a snapshot = %d %s", w.Code, w.Body)
	}
}
