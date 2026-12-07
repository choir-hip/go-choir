package vmctl

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station R1: vmctl binds a guest by (site, address). The failure list:
//
//  1. the same address on home and on two sites is three computers, and none
//     can act as another (lookup-guest and the bound guest routes);
//  2. a relayed guest binds only while the placement serves its site;
//  3. a home guest that sets the relayed headers binds nothing;
//  4. a relayed request cannot ask lookup-guest anything itself;
//  5. the route-slot and any-ownership binds agree with the computer bind.

type relayedWorld struct {
	h      *Handler
	places *placement.Store
}

func newRelayedWorld(t *testing.T) *relayedWorld { return newRelayedWorldAt(t, "10.200.0.2") }

// newRelayedWorldAt binds each site's computer at guestAddr.
func newRelayedWorldAt(t *testing.T, guestAddr string) *relayedWorld {
	t.Helper()
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	places := placement.NewStore(db)
	if err := places.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"site-a", "site-b"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES (?, 'server', 'site', 'active', 1, now()) ON CONFLICT DO NOTHING`, id); err != nil {
			t.Fatal(err)
		}
	}
	reg := NewOwnershipRegistry("http://127.0.0.1")
	// Home's own computer holds 10.200.0.2 on home's tap.
	seedOwnership(reg, "user-home", "computer-home", "http://10.200.0.2:8085", VMStateActive)
	h := NewHandler(reg)
	h.placements = places
	w := &relayedWorld{h: h, places: places}
	for _, c := range []struct{ id, user, site string }{{"computer-a", "user-a", "site-a"}, {"computer-b", "user-b", "site-b"}} {
		if _, _, err := places.Ensure(ctx, c.id, c.site); err != nil {
			t.Fatal(err)
		}
		if err := places.BindSiteGuest(ctx, placement.SiteGuest{SiteID: c.site, Address: guestAddr, ComputerID: c.id, Epoch: 1, UserID: c.user, DesktopID: PrimaryDesktopID, VMID: "vm-" + c.id}); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// asRelayed is a request from the ingress's address with the pair it sets.
func asRelayed(method, target, site, addr string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = guestident.ExampleIngressIP + ":43000"
	r.Header.Set(guestident.HeaderSite, site)
	r.Header.Set(guestident.HeaderGuest, site+"/"+addr)
	return r
}

func (w *relayedWorld) lookup(t *testing.T, site, addr string) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"remote_addr": addr, "site": site})
	req := httptest.NewRequest(http.MethodPost, "/internal/vmctl/lookup-guest", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	w.h.HandleLookupGuestOwnership(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup %s/%s = %d %s", site, addr, rec.Code, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheSameAddressOnHomeAndTwoSitesIsThreeComputers(t *testing.T) {
	w := newRelayedWorld(t)
	want := map[string]string{"": "computer-home", "site-a": "computer-a", "site-b": "computer-b"}
	for site, computer := range want {
		got := w.lookup(t, site, "10.200.0.2")
		if got["found"] != true || got["computer_id"] != computer {
			t.Errorf("site %q: %v, want %s", site, got, computer)
		}
	}
	if got := w.lookup(t, "site-c", "10.200.0.2"); got["found"] != false {
		t.Errorf("a site with no guest bound %v", got)
	}
	// An address only home's registry holds is not a site's guest, and the
	// other way round.
	if got := w.lookup(t, "site-a", "10.200.9.9"); got["found"] != false {
		t.Errorf("site-a unknown address bound %v", got)
	}
}

func TestNeitherSitesGuestCanActAsTheOther(t *testing.T) {
	w := newRelayedWorld(t)
	// The capsule-reservation route: the guest must be the computer it names.
	ok := func(r *http.Request, computer string) bool {
		return w.h.bindRequestToGuestComputer(r, computer) == nil
	}
	a := func() *http.Request { return asRelayed("POST", "/x", "site-a", "10.200.0.2") }
	b := func() *http.Request { return asRelayed("POST", "/x", "site-b", "10.200.0.2") }
	if !ok(a(), "computer-a") || !ok(b(), "computer-b") {
		t.Fatal("a site's own guest does not bind its own computer")
	}
	if ok(a(), "computer-b") || ok(b(), "computer-a") {
		t.Fatal("a site's guest acted as the other site's computer")
	}
	if ok(a(), "computer-home") || ok(b(), "computer-home") {
		t.Fatal("a relayed guest acted as home's computer with the same address")
	}
	// Home's own guest at the same address binds only home's computer.
	home := httptest.NewRequest("POST", "/x", nil)
	home.RemoteAddr = "10.200.0.2:5000"
	if !ok(home, "computer-home") || ok(home, "computer-a") || ok(home, "computer-b") {
		t.Fatal("home's guest at the shared address binds the wrong computer")
	}
	// The route-slot bind and the any-ownership bind give the same answers.
	if err := w.h.bindRequestToRouteSlot(a(), "user-a", PrimaryDesktopID); err != nil {
		t.Errorf("route slot of site-a's own guest: %v", err)
	}
	if err := w.h.bindRequestToRouteSlot(a(), "user-b", PrimaryDesktopID); err == nil {
		t.Error("site-a's guest bound site-b's route slot")
	}
	if !w.h.callerBoundToAnyOwnership(a()) || w.h.callerBoundToAnyOwnership(asRelayed("POST", "/x", "site-c", "10.200.0.2")) {
		t.Error("any-ownership bind disagrees with the (site, address) bind")
	}
}

func TestARelayedGuestBindsOnlyWhileThePlacementServesItsSite(t *testing.T) {
	ctx := context.Background()
	w := newRelayedWorld(t)
	a := func() *http.Request { return asRelayed("POST", "/x", "site-a", "10.200.0.2") }
	if w.h.bindRequestToGuestComputer(a(), "computer-a") != nil {
		t.Fatal("not bound at the start")
	}
	// The computer is moved away from site-a (epoch bumps, placed on site-b).
	p, _ := w.places.Get(ctx, "computer-a")
	if _, err := w.places.Move(ctx, "computer-a", p.Epoch, "site-b", placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	if w.h.bindRequestToGuestComputer(a(), "computer-a") == nil {
		t.Fatal("a computer moved away from the site still bound its old guest")
	}
	// And site-b, the new site, claiming the old address is not served either:
	// nothing was bound there at the new epoch.
	if w.h.bindRequestToGuestComputer(asRelayed("POST", "/x", "site-b", "10.200.0.2"), "computer-a") == nil {
		t.Fatal("a site bound a computer it never reported a guest for")
	}
}

func TestAHomeGuestThatSetsTheRelayedHeadersBindsNothing(t *testing.T) {
	w := newRelayedWorld(t)
	r := httptest.NewRequest("POST", "/x", nil)
	r.RemoteAddr = "10.200.0.2:5000" // home's own guest
	r.Header.Set(guestident.HeaderSite, "site-a")
	r.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	if err := w.h.bindRequestToGuestComputer(r, "computer-a"); err == nil {
		t.Fatal("a home guest became site-a's computer by setting the headers")
	}
	if err := w.h.bindRequestToGuestComputer(r, "computer-home"); err == nil {
		t.Fatal("a home guest that forged headers was still believed as itself")
	}
	if w.h.callerBoundToAnyOwnership(r) {
		t.Fatal("any-ownership bound a forged request")
	}
}

func TestARelayedRequestCannotCallLookupGuestAndIsNeverInternal(t *testing.T) {
	w := newRelayedWorld(t)
	body, _ := json.Marshal(map[string]string{"remote_addr": "10.200.0.2", "site": "site-a"})
	req := httptest.NewRequest(http.MethodPost, "/internal/vmctl/lookup-guest", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5000" // as if the ingress were loopback in a test
	req.Header.Set(guestident.HeaderSite, "site-a")
	req.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	rec := httptest.NewRecorder()
	w.h.HandleLookupGuestOwnership(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a relayed lookup-guest = %d %s, want 403", rec.Code, rec.Body)
	}
	if isInternalCaller(req) {
		t.Fatal("a request with the relayed headers is an internal caller")
	}
}

// R1c: a request that carries the relayed headers is never internal, even from
// a host service (loopback) that holds the host credential.
func TestARequestWithRelayedHeadersIsNeverInternalEvenWithTheCredential(t *testing.T) {
	const token = "vmctl-relayed-test-token-0123456789abcdef012345"
	restore := hostauth.SetForTesting(hostauth.ModeEnforce, token)
	defer restore()
	plain := func(r *http.Request) {}
	relayed := func(r *http.Request) {
		r.Header.Set(guestident.HeaderSite, "site-a")
		r.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	}
	got := func(mutate func(*http.Request)) bool {
		var internal bool
		req := httptest.NewRequest(http.MethodGet, "/internal/vmctl/list", nil)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set(hostauth.Header, token)
		mutate(req)
		hostauth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { internal = isInternalCaller(r) })).ServeHTTP(httptest.NewRecorder(), req)
		return internal
	}
	if !got(plain) {
		t.Fatal("a host service with the credential is not internal (the baseline)")
	}
	if got(relayed) {
		t.Fatal("a host service carrying relayed headers is internal")
	}
}
