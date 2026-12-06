package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Station R1 at corpusd. The failure list, written before the code:
//
//  1. a relayed call for a computer placed on another site is refused, typed
//     (403, code placement_site_mismatch), and a call at the right site is
//     served;
//  2. a relayed call at a stale epoch is refused, typed, as before (the
//     bearer's epoch check is unchanged);
//  3. a computer moved away from a site, and a computer with no placement row,
//     are not served to that site;
//  4. during a move the TARGET is served and the source is not;
//  5. a local caller is served exactly as before, whatever the placement;
//  6. an address-only route binds a relayed guest by (site, address): the same
//     address at home and on two sites is three computers, a home guest that
//     forges the headers is refused, an unbound site is refused;
//  7. a relayed request is never a host-internal transport, and the issuer route
//     refuses it whatever else it carries.

func (f *fenceFixture) addSites(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		f.addSite(t, id)
	}
}

func (f *fenceFixture) moveSite(t *testing.T, site, state, target string) placement.Placement {
	t.Helper()
	f.addSites(t, site)
	p, err := f.places.Get(f.ctx, f.computerID)
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.places.Move(f.ctx, f.computerID, p.Epoch, site, state, target, "test")
	if err != nil {
		t.Fatal(err)
	}
	return next
}

// tokenFor mints and exchanges an envelope at the placement's epoch for the
// site the controller admits (the target of a move, else the placed site).
func (f *fenceFixture) tokenFor(t *testing.T, realization string) string {
	t.Helper()
	p, err := f.places.Get(f.ctx, f.computerID)
	if err != nil {
		t.Fatal(err)
	}
	site := p.SiteID
	envelope, _, err := f.service.mintEnvelope(f.ctx, f.computerID, realization, "issue-"+realization, time.Time{}, time.Now().UTC().Add(4*time.Minute), placement.Admission{Present: true, Epoch: p.Epoch, Site: site})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := computerevent.CanonicalJSON(envelope)
	result, err := f.service.exchangeComputerCredentialEnvelope(f.ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	return result.Capability
}

// head is the tape head read the way a guest does it, as a relayed guest of
// `site` ("" is a local caller).
func (f *fenceFixture) head(token, site string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/internal/computers/events/head?computer_id="+f.computerID, nil)
	r.RemoteAddr = "172.16.0.2:40000"
	r.Header.Set("Authorization", "Bearer "+token)
	if site != "" {
		r = r.WithContext(guestident.WithIdentity(r.Context(), guestident.Identity{Site: site, Address: "10.200.0.2"}))
	}
	w := httptest.NewRecorder()
	f.handler.HandleComputerEventHead(w, r)
	return w
}

func requireSiteMismatch(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var body placement.RefusalBody
	if w.Code != http.StatusForbidden || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != placement.RefusalCodeSite {
		t.Fatalf("got %d %s, want the typed 403 %s", w.Code, w.Body.String(), placement.RefusalCodeSite)
	}
	if strings.Contains(w.Body.String(), "site-") || strings.Contains(w.Body.String(), f2ComputerHint) {
		t.Fatalf("the refusal names a site or a computer: %s", w.Body.String())
	}
}

const f2ComputerHint = "computer-"

func TestRelayedCallIsServedOnlyForTheSiteThePlacementServes(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a", "site-b")
	f.moveSite(t, "site-a", placement.StatePlaced, "")
	token := f.tokenFor(t, "r-1")

	if w := f.head(token, "site-a"); w.Code != http.StatusOK {
		t.Fatalf("relayed from the placed site: %d %s", w.Code, w.Body.String())
	}
	// A site claiming a computer placed elsewhere.
	requireSiteMismatch(t, f.head(token, "site-b"))
	// The home's own site id is no relaying site either.
	requireSiteMismatch(t, f.head(token, placement.DefaultHomeSiteID))
	// A local caller is served as before, for the same bearer.
	if w := f.head(token, ""); w.Code != http.StatusOK {
		t.Fatalf("local caller: %d %s", w.Code, w.Body.String())
	}
}

func TestRelayedCallAtAStaleEpochIsRefusedTyped(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a")
	f.moveSite(t, "site-a", placement.StatePlaced, "")
	old := f.tokenFor(t, "r-old")
	f.moveSite(t, "site-a", placement.StatePlaced, "") // epoch 3, same site
	requireStaleRefusal(t, f.head(old, "site-a"), 2, 3)
	if w := f.head(f.tokenFor(t, "r-new"), "site-a"); w.Code != http.StatusOK {
		t.Fatalf("the new epoch: %d %s", w.Code, w.Body.String())
	}
}

func TestAComputerMovedAwayFromASiteIsNotServedToIt(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a", "site-b")
	f.moveSite(t, "site-a", placement.StatePlaced, "")
	f.moveSite(t, "site-b", placement.StatePlaced, "")
	// A current-epoch bearer (site-b's) presented by site-a: refused by site.
	requireSiteMismatch(t, f.head(f.tokenFor(t, "r-b"), "site-a"))
	// Home again: nothing relayed is served for a computer placed on home.
	f.moveSite(t, placement.DefaultHomeSiteID, placement.StatePlaced, "")
	tok := f.tokenFor(t, "r-home")
	requireSiteMismatch(t, f.head(tok, "site-a"))
	requireSiteMismatch(t, f.head(tok, "site-b"))
	if w := f.head(tok, ""); w.Code != http.StatusOK {
		t.Fatalf("home's own guest: %d %s", w.Code, w.Body.String())
	}
}

// moving sets the row the way the mover does after it has minted for the
// target: moving, the source's site, the target named, the SAME epoch. (The
// mover's own admission of a moving target is its lane's; the credentials here
// are minted just before, at the epoch and for the site the row then names.)
func (f *fenceFixture) forceMoving(t *testing.T, source, target string) {
	t.Helper()
	if _, err := f.store.db.ExecContext(f.ctx, `UPDATE placements SET state = 'moving', site_id = ?, target_site_id = ? WHERE computer_id = ?`, source, target, f.computerID); err != nil {
		t.Fatal(err)
	}
}

func TestDuringAMoveTheTargetIsServedAndTheSourceIsNot(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a", "site-b")
	f.moveSite(t, "site-b", placement.StatePlaced, "")
	token := f.tokenFor(t, "r-target")
	f.forceMoving(t, "site-a", "site-b")
	if w := f.head(token, "site-b"); w.Code != http.StatusOK {
		t.Fatalf("the target during the move: %d %s", w.Code, w.Body.String())
	}
	requireSiteMismatch(t, f.head(token, "site-a"))
}

func TestARelayedCallForAComputerWithNoPlacementRowIsRefused(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	token, err := MintComputerCapability(ComputerCapability{
		Version: 1, ComputerID: f.computerID, Scopes: []string{"event:read"},
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute).Truncate(time.Microsecond).Format(time.RFC3339Nano), Nonce: "pre-fence-nonce",
	}, f.service.signingKey.Private)
	if err != nil {
		t.Fatal(err)
	}
	if w := f.head(token, ""); w.Code != http.StatusOK {
		t.Fatalf("a local call for a computer with no row stays served: %d %s", w.Code, w.Body.String())
	}
	var body placement.RefusalBody
	w := f.head(token, "site-a")
	if w.Code != http.StatusForbidden || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != placement.RefusalCodeMissing {
		t.Fatalf("a relayed call with no placement row: %d %s", w.Code, w.Body.String())
	}
}

// ---- address-only routes ---------------------------------------------------

type siteAddrLookup map[string]*vmctl.GuestOwnership

func (l siteAddrLookup) LookupGuestContext(_ context.Context, id guestident.Identity) (*vmctl.GuestOwnership, error) {
	if o, ok := l[id.Key()]; ok {
		return o, nil
	}
	return &vmctl.GuestOwnership{Found: false}, nil
}

func ownedBy(user, computer string) *vmctl.GuestOwnership {
	return &vmctl.GuestOwnership{Found: true, UserID: user, ComputerID: computer}
}

func relayedRequest(method, target, site, addr string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = guestident.ExampleIngressIP + ":43000"
	r.Header.Set(guestident.HeaderSite, site)
	r.Header.Set(guestident.HeaderGuest, site+"/"+addr)
	return r
}

func TestAnAddressOnlyRouteBindsARelayedGuestBySiteAndAddress(t *testing.T) {
	lookup := siteAddrLookup{
		"10.200.0.2":        ownedBy("user-home", "computer-home"),
		"site-a/10.200.0.2": ownedBy("user-a", "computer-a"),
		"site-b/10.200.0.2": ownedBy("user-b", "computer-b"),
	}
	bind := func(r *http.Request) string {
		o, err := bindTapCaller(context.Background(), lookup, r)
		if err != nil {
			return ""
		}
		return o.ComputerID
	}
	if got := bind(relayedRequest("GET", "/x", "site-a", "10.200.0.2")); got != "computer-a" {
		t.Fatalf("site-a's guest = %q", got)
	}
	if got := bind(relayedRequest("GET", "/x", "site-b", "10.200.0.2")); got != "computer-b" {
		t.Fatalf("site-b's guest = %q", got)
	}
	home := httptest.NewRequest("GET", "/x", nil)
	home.RemoteAddr = "10.200.0.2:5000"
	if got := bind(home); got != "computer-home" {
		t.Fatalf("home's guest at the shared address = %q", got)
	}
	// An unbound site, a malformed pair and a forged pair bind nothing.
	if got := bind(relayedRequest("GET", "/x", "site-c", "10.200.0.2")); got != "" {
		t.Fatalf("an unbound site bound %q", got)
	}
	forged := httptest.NewRequest("GET", "/x", nil)
	forged.RemoteAddr = "10.200.0.2:5000"
	forged.Header.Set(guestident.HeaderSite, "site-a")
	forged.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	if got := bind(forged); got != "" {
		t.Fatalf("a home guest that forged the headers bound %q", got)
	}
	bad := relayedRequest("GET", "/x", "site-a", "10.200.0.2")
	bad.Header.Set(guestident.HeaderGuest, "site-b/10.200.0.2")
	if got := bind(bad); got != "" {
		t.Fatalf("an inconsistent pair bound %q", got)
	}
}

func TestARelayedWriteIsBoundToTheOwnerAndComputerItNames(t *testing.T) {
	lookup := siteAddrLookup{"site-a/10.200.0.2": ownedBy("user-a", "computer-a")}
	ctx := context.Background()
	r := relayedRequest("POST", "/internal/platform/captures", "site-a", "10.200.0.2")
	if err := requireInternalOrBoundGuestWrite(ctx, lookup, r, "user-a", "computer-a"); err != nil {
		t.Fatalf("its own write: %v", err)
	}
	for _, c := range [][2]string{{"user-b", "computer-a"}, {"user-a", "computer-b"}, {"", ""}} {
		if err := requireInternalOrBoundGuestWrite(ctx, lookup, r, c[0], c[1]); err == nil {
			t.Errorf("a write naming %v was admitted", c)
		}
	}
}

func TestARelayedRequestIsNeverAHostInternalTransport(t *testing.T) {
	for _, remote := range []string{"127.0.0.1:1", "[::1]:1", guestident.ExampleIngressIP + ":1", "192.0.2.1:1"} {
		r := relayedRequest("POST", "/internal/computers/credentials/issue", "site-a", "10.200.0.2")
		r.RemoteAddr = remote
		r.Header.Set("X-Internal-Caller", "true")
		if trustedInternalTransport(r) || trustedInternalCaller(r) {
			t.Errorf("%s: a relayed request counted as a host-internal caller", remote)
		}
		// The issuer route refuses it whatever it carries (a loopback peer in a
		// test stands for a misconfigured ingress address).
		w := httptest.NewRecorder()
		(&Handler{service: &Service{}}).HandleComputerCredentialIssue(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: issuer route = %d, want 403", remote, w.Code)
		}
	}
}

// The issuer route is for home's own vmctl: a request through a relay is
// refused whatever credentials it carries, and mints nothing; the same request
// without the relay headers is served.
func TestTheIssuerRouteRefusesARelayedRequestWithEveryCredential(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	adm := placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}
	if w := f.issue(t, "r-plain", adm); w.Code != http.StatusCreated {
		t.Fatalf("the issuer route without the relay headers: %d %s", w.Code, w.Body.String())
	}
	before := f.issuedRows(t)
	handler := hostauth.Middleware(http.HandlerFunc(f.handler.HandleComputerCredentialIssue))
	body, _ := json.Marshal(computerCredentialIssueRequest{ComputerID: f.computerID, RealizationID: "r-relayed", IdempotencyKey: "issue-r-relayed"})
	r := httptest.NewRequest(http.MethodPost, "/internal/computers/credentials/issue", strings.NewReader(string(body)))
	r.Header.Set("X-Internal-Caller", "true")
	r.Header.Set(hostauth.Header, internalToken)
	r.Header.Set(hostauth.IssuerHeader, issuerToken)
	r.Header.Set(guestident.HeaderSite, "site-a")
	r.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	adm.Mark(r)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || f.issuedRows(t) != before {
		t.Fatalf("a relayed issuance: %d %s (rows %d -> %d)", w.Code, w.Body.String(), before, f.issuedRows(t))
	}
}

func TestAPublishedReadAdmitsARelayedGuestOnlyThroughItsBinding(t *testing.T) {
	h := &Handler{}
	h.guestLookup = siteAddrLookup{"site-a/10.200.0.2": ownedBy("user-a", "computer-a")}
	read := func(r *http.Request) int {
		w := httptest.NewRecorder()
		if h.admitPublishedRead(w, r) {
			return http.StatusOK
		}
		return w.Code
	}
	if c := read(relayedRequest("GET", "/internal/platform/published/search", "site-a", "10.200.0.2")); c != http.StatusOK {
		t.Fatalf("a bound relayed guest: %d", c)
	}
	if c := read(relayedRequest("GET", "/internal/platform/published/search", "site-b", "10.200.0.2")); c != http.StatusForbidden {
		t.Fatalf("an unbound site's guest at the same address: %d", c)
	}
	home := httptest.NewRequest("GET", "/internal/platform/published/search", nil)
	home.RemoteAddr = "10.200.0.2:5000"
	if c := read(home); c != http.StatusForbidden {
		t.Fatalf("a home guest at the same address binds no one here: %d", c)
	}
}

// R1c: a relayed credential exchange is site-fenced like every other relayed
// call: an envelope the placement does not serve to the relaying site at its
// epoch is refused, typed, and no token is minted.
func TestARelayedExchangeIsSiteFenced(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a", "site-b")
	moved := f.moveSite(t, "site-a", placement.StatePlaced, "")
	mint := func(real string) []byte {
		env, _, err := f.service.mintEnvelope(f.ctx, f.computerID, real, "issue-"+real, time.Time{}, time.Now().UTC().Add(4*time.Minute),
			placement.Admission{Present: true, Epoch: moved.Epoch, Site: "site-a"})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := computerevent.CanonicalJSON(env)
		return raw
	}
	exchange := func(site string, raw []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/internal/computers/credentials/exchange", strings.NewReader(string(raw)))
		r.RemoteAddr = guestident.ExampleIngressIP + ":43000"
		r.Header.Set(guestident.HeaderSite, site)
		r.Header.Set(guestident.HeaderGuest, site+"/10.200.0.2")
		w := httptest.NewRecorder()
		f.handler.HandleComputerCredentialExchange(w, r) // no wrapper: the handler resolves the request itself
		return w
	}
	requireSiteMismatch(t, exchange("site-b", mint("x-1")))
	if w := exchange("site-a", mint("x-2")); w.Code != http.StatusCreated {
		t.Fatalf("the placed site: %d %s", w.Code, w.Body.String())
	}
}
