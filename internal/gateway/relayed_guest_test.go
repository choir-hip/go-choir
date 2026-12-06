package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station R1 at the gateway. The failure list, written before the code:
//
//  1. a relayed bearer is served only from the site the placement serves (typed
//     403 placement_site_mismatch otherwise), at the epoch the bearer holds
//     (typed stale refusal as before), and for the target of a move;
//  2. a mover's push (epoch and state, no site) does not lock a site out: the
//     entry is read once from the database before it is refused;
//  3. the pin is keyed by (site, address): the same address on two sites is two
//     pins, and a pin taken at a site never matches the same address at home;
//  4. a relayed call with the fence off, or a bearer naming no computer, is
//     refused;
//  5. the relayed headers from a guest on home, or the ingress's address with no
//     pair, make no runtime peer;
//  6. a local guest's call is unchanged.

func relayedCall(h *Handler, rt fenceRoute, raw, site, addr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(inferenceBody()))
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = guestident.ExampleIngressIP + ":45678"
	req.Header.Set(guestident.HeaderSite, site)
	req.Header.Set(guestident.HeaderGuest, site+"/"+addr)
	w := httptest.NewRecorder()
	guestident.Middleware(rt.handler).ServeHTTP(w, req)
	return w
}

func modelsRoute(h *Handler) fenceRoute {
	return fenceRoute{"models", http.MethodGet, "/provider/v1/models", h.HandleModels}
}

func requireGatewaySiteMismatch(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), placement.RefusalCodeSite) {
		t.Fatalf("%s: %d %s, want the typed 403 %s", name, w.Code, w.Body.String(), placement.RefusalCodeSite)
	}
	if strings.Contains(w.Body.String(), "site-a") || strings.Contains(w.Body.String(), fenceProduct) {
		t.Fatalf("%s: the refusal names a site or a computer: %s", name, w.Body.String())
	}
}

func TestRelayedBearerIsServedOnlyFromThePlacedSiteAtItsEpoch(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	if w := push(t, h, fenceProduct, 2, placement.StatePlaced); w.Code != http.StatusOK {
		t.Fatalf("push: %d %s", w.Code, w.Body.String())
	}
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	rt := modelsRoute(h)
	// The push carried no site: the entry is refreshed once, then served.
	if w := relayedCall(h, rt, raw, "site-a", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("relayed from the placed site: %d %s", w.Code, w.Body.String())
	}
	// Another site claiming the computer.
	requireGatewaySiteMismatch(t, "site-b", relayedCall(h, rt, raw, "site-b", "10.200.0.2"))
	requireGatewaySiteMismatch(t, "home's own site id", relayedCall(h, rt, raw, placement.DefaultHomeSiteID, "10.200.0.2"))
	// A local guest's call with the same bearer is as before.
	if w := callRoute(rt, raw); w.Code != http.StatusOK {
		t.Fatalf("local guest: %d %s", w.Code, w.Body.String())
	}
	// Stale: the placement moves on to epoch 3 (site-a again) and the mover pushes.
	places.set(fenceProduct, 3, "site-a", placement.StatePlaced)
	if w := push(t, h, fenceProduct, 3, placement.StatePlaced); w.Code != http.StatusOK {
		t.Fatalf("push: %d %s", w.Code, w.Body.String())
	}
	requireStaleGateway(t, "relayed at a stale epoch", relayedCall(h, rt, raw, "site-a", "10.200.0.2"))
}

func TestAComputerMovedAwayFromASiteIsNotServedToIt(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	rawA := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	if w := relayedCall(h, modelsRoute(h), rawA, "site-a", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("on site-a: %d %s", w.Code, w.Body.String())
	}
	places.set(fenceProduct, 3, "site-b", placement.StatePlaced)
	push(t, h, fenceProduct, 3, placement.StatePlaced)
	rawB := rawTokenOf(t, issueVia(t, h, "vm-b", fenceProduct, admitted(3, "site-b")))
	// The old bearer is stale; the new site's bearer shown by the old site is a
	// site mismatch, not served.
	requireStaleGateway(t, "the old bearer", relayedCall(h, modelsRoute(h), rawA, "site-a", "10.200.0.2"))
	requireGatewaySiteMismatch(t, "the new bearer from the old site", relayedCall(h, modelsRoute(h), rawB, "site-a", "10.200.0.2"))
	if w := relayedCall(h, modelsRoute(h), rawB, "site-b", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("the new site: %d %s", w.Code, w.Body.String())
	}
}

func TestDuringAMoveTheTargetIsServedAndTheSourceIsNot(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	// The bearer is minted for site-b at epoch 3 (the mover's own admission of a
	// moving target is its lane's; here the row is set the way the mover sets
	// it after the mint, at the same epoch).
	places.set(fenceProduct, 3, "site-b", placement.StatePlaced)
	push(t, h, fenceProduct, 3, placement.StatePlaced)
	raw := rawTokenOf(t, issueVia(t, h, "vm-t", fenceProduct, admitted(3, "site-b")))
	places.mu.Lock()
	places.rows[fenceProduct] = placement.Placement{ComputerID: fenceProduct, SiteID: "site-a", Epoch: 3, State: placement.StateMoving, TargetSiteID: "site-b"}
	places.mu.Unlock()
	push(t, h, fenceProduct, 3, placement.StateMoving)
	if w := relayedCall(h, modelsRoute(h), raw, "site-b", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("the target during the move: %d %s", w.Code, w.Body.String())
	}
	requireGatewaySiteMismatch(t, "the source during the move", relayedCall(h, modelsRoute(h), raw, "site-a", "10.200.0.2"))
}

func TestARelayedCallWithNoFenceOrNoComputerIsRefused(t *testing.T) {
	// No fence: a bearer cannot be matched to a placement, so no site is proved.
	h, reg, _ := setupHandler(t)
	h.SetBearerBinding(BindingOff)
	res, err := reg.IssueCredential("vm-nofence")
	if err != nil {
		t.Fatal(err)
	}
	requireGatewaySiteMismatch(t, "no fence", relayedCall(h, modelsRoute(h), res.RawToken, "site-a", "10.200.0.2"))
	// ... and a local call with no fence is as before.
	if w := callRoute(modelsRoute(h), res.RawToken); w.Code != http.StatusOK {
		t.Fatalf("local call, no fence: %d %s", w.Code, w.Body.String())
	}
}

func TestThePinIsKeyedBySiteAndAddress(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	h.SetBearerBinding(BindingEnforce)
	const otherProduct = "computer-fence-b"
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	places.set(otherProduct, 2, "site-b", placement.StatePlaced)
	if err := h.LoadPlacements(t.Context()); err != nil {
		t.Fatal(err)
	}
	rawA := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	rawB := rawTokenOf(t, issueVia(t, h, "vm-b", otherProduct, admitted(2, "site-b")))
	// The same guest address on two sites: each first use pins its own key.
	if w := relayedCall(h, modelsRoute(h), rawA, "site-a", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("site-a: %d %s", w.Code, w.Body.String())
	}
	if w := relayedCall(h, modelsRoute(h), rawB, "site-b", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("site-b: %d %s", w.Code, w.Body.String())
	}
	pin := func(vm string) string {
		reg.mu.Lock()
		defer reg.mu.Unlock()
		return reg.identities[vm].PeerIP
	}
	if pin("vm-a") != "site-a/10.200.0.2" || pin("vm-b") != "site-b/10.200.0.2" {
		t.Fatalf("pins = %q, %q", pin("vm-a"), pin("vm-b"))
	}
	// Neither bearer works as the other, nor from home's own guest at that
	// address: the pin does not match and the call is told to retry (429).
	if w := callRoute(modelsRoute(h), rawA); w.Code != http.StatusTooManyRequests {
		t.Fatalf("a home guest at site-a's address with site-a's bearer: %d %s", w.Code, w.Body.String())
	}
	if w := relayedCall(h, modelsRoute(h), rawA, "site-a", "10.200.0.9"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("another address on the same site: %d %s", w.Code, w.Body.String())
	}
	// A computer placed on site-a, on a pin of site-b's key: the site check
	// refuses first, and the pin is never rewritten.
	requireGatewaySiteMismatch(t, "site-b with site-a's bearer", relayedCall(h, modelsRoute(h), rawA, "site-b", "10.200.0.2"))
	if pin("vm-a") != "site-a/10.200.0.2" {
		t.Fatalf("the pin moved: %q", pin("vm-a"))
	}
}

func TestOnlyTheIngressMakesARelayedRuntimePeer(t *testing.T) {
	mk := func(remote string, site, guest string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/provider/v1/models", nil)
		r.RemoteAddr = remote
		if site != "" {
			r.Header.Set(guestident.HeaderSite, site)
		}
		if guest != "" {
			r.Header.Set(guestident.HeaderGuest, guest)
		}
		return r
	}
	ingress := guestident.ExampleIngressIP + ":1"
	if !isAuthorizedRuntimePeer(mk(ingress, "site-a", "site-a/10.200.0.2")) {
		t.Error("the ingress with a pair is not a runtime peer")
	}
	for name, r := range map[string]*http.Request{
		"a home guest forging the pair": mk("10.200.0.2:5000", "site-a", "site-a/10.200.0.2"),
		"the ingress with no pair":      mk(ingress, "", ""),
		"the ingress, inconsistent":     mk(ingress, "site-a", "site-b/10.200.0.2"),
		"a stranger":                    mk("8.8.8.8:5000", "", ""),
	} {
		if isAuthorizedRuntimePeer(r) {
			t.Errorf("%s is a runtime peer", name)
		}
	}
	// A local guest is as before.
	if !isAuthorizedRuntimePeer(mk("10.200.0.2:5000", "", "")) || !isAuthorizedRuntimePeer(mk("127.0.0.1:5", "", "")) {
		t.Error("a local peer stopped being a runtime peer")
	}
	// The mover's push and the credential routes are closed to a relayed request
	// (covered in placement_fence_test.go); a quick direct check of the ingress
	// address with a valid pair:
	h, _, _ := fencedHandler(t, 1)
	body, _ := json.Marshal(map[string]any{"computer_id": fenceProduct, "epoch": 9})
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/placement/fence", strings.NewReader(string(body)))
	req.RemoteAddr = ingress
	req.Header.Set(internalCallerHeader, "true")
	req.Header.Set(guestident.HeaderSite, "site-a")
	req.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	w := httptest.NewRecorder()
	h.HandlePlacementFence(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("the epoch push through the ingress: %d", w.Code)
	}
}

// The site check does not depend on the server wrapper having stored the
// identity: the gateway resolves it from the request itself.
func TestTheSiteCheckDoesNotNeedTheWrapper(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	rt := modelsRoute(h)
	req := httptest.NewRequest(rt.method, rt.path, nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	req.RemoteAddr = guestident.ExampleIngressIP + ":45678"
	req.Header.Set(guestident.HeaderSite, "site-b")
	req.Header.Set(guestident.HeaderGuest, "site-b/10.200.0.2")
	w := httptest.NewRecorder()
	rt.handler(w, req) // no guestident.Middleware
	requireGatewaySiteMismatch(t, "no wrapper", w)
}

// Named residual (R1b): the Anthropic relay serves only an identity that is
// already pinned and never writes the pin. The host cannot attest a relayed
// guest's address, so the pin is taken at the first use of another route; until
// then the relay answers the retry-shortly 429 (errPeerUnpinned), and after it
// the same call is served. This pins the effect the change entry names.
func TestTheAnthropicRelayWaitsForTheFirstUseOfAnotherRouteToPinARelayedGuest(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	h.SetBearerBinding(BindingEnforce)
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	if err := h.LoadPlacements(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	req := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/provider/anthropic/v1/messages", nil)
		r.RemoteAddr = guestident.ExampleIngressIP + ":45678"
		r.Header.Set(guestident.HeaderSite, "site-a")
		r.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
		return r
	}
	if err := h.relayPeerCheck("vm-a", req()); !errors.Is(err, errPeerUnpinned) {
		t.Fatalf("before any pin: %v, want errPeerUnpinned", err)
	}
	if w := relayedCall(h, modelsRoute(h), raw, "site-a", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("the first use of another route: %d %s", w.Code, w.Body.String())
	}
	if err := h.relayPeerCheck("vm-a", req()); err != nil {
		t.Fatalf("after the pin: %v", err)
	}
}

// R1c. The Anthropic relay's caller check is the same bearer authentication as
// every other route: the placement fence, with the relayed-site check, runs in
// it. A relayed bearer from a site the placement does not serve is refused,
// typed, before the relay reads a grant or spends a key.
func TestTheAnthropicRelayCallerIsSiteFenced(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	mk := func(site string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/provider/anthropic/v1/messages", nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		r.RemoteAddr = guestident.ExampleIngressIP + ":45678"
		r.Header.Set(guestident.HeaderSite, site)
		r.Header.Set(guestident.HeaderGuest, site+"/10.200.0.2")
		return r
	}
	if _, _, err := h.relayCaller(mk("site-a")); err != nil {
		t.Fatalf("the placed site: %v", err)
	}
	_, _, err := h.relayCaller(mk("site-b"))
	var mismatch *placement.SiteMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("another site: %v, want the typed site mismatch", err)
	}
	// And through the route itself: refused, never served.
	w := httptest.NewRecorder()
	guestident.Middleware(http.HandlerFunc(h.HandleAnthropicRelay)).ServeHTTP(w, mk("site-b"))
	if w.Code < 400 || w.Code >= 500 {
		t.Fatalf("the relay route for another site: %d %s", w.Code, w.Body.String())
	}
}

// An in-memory entry answers a relayed-site question only when it carries the
// site; one the mover pushed (epoch and state, no site) is read from the row.
func TestAnEntryWithoutASiteIsReadFromTheRowBeforeItAnswersARelayedCall(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	places.set(fenceProduct, 2, "site-a", placement.StatePlaced)
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(2, "site-a")))
	if w := push(t, h, fenceProduct, 2, placement.StatePlaced); w.Code != http.StatusOK {
		t.Fatalf("push: %d", w.Code)
	}
	before := places.readCount()
	if w := relayedCall(h, modelsRoute(h), raw, "site-a", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if places.readCount() == before {
		t.Fatal("a relayed call was answered from an entry that carries no site")
	}
	// The row changes at the same epoch (a completion the gateway has not
	// loaded): the entry now carries site-a, and a call from the row's site is
	// still served only after the row says so.
	places.set(fenceProduct, 2, "site-b", placement.StatePlaced)
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	if w := relayedCall(h, modelsRoute(h), raw, "site-b", "10.200.0.2"); w.Code != http.StatusOK {
		t.Fatalf("the row's new site: %d %s", w.Code, w.Body.String())
	}
	requireGatewaySiteMismatch(t, "the old site", relayedCall(h, modelsRoute(h), raw, "site-a", "10.200.0.2"))
}
