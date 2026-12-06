package platform

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

// Station R1, the boot of a cold-moved computer end to end: a guest on a site
// calls corpusd through a REAL relay (on the site) and a REAL ingress (at
// home) in front of the REAL handlers, behind the real server wrapper (the
// resolver, the host credential middleware). The sequence is the one the mover
// waits on: credential exchange, key delivery, tape head, replay, append. Then
// the same chain refuses what it must.
//
// In-process the ingress cannot dial from the tunnel address (no such
// interface), so it dials from loopback and the resolver is told that loopback
// is the ingress's address (guestident.SetIngressIPForTest, test binaries
// only); production never trusts loopback for it.

type fakeSites map[string]siterelay.Site

func (f fakeSites) Lookup(_ context.Context, id string) (siterelay.Site, error) {
	if s, ok := f[id]; ok {
		return s, nil
	}
	return siterelay.Site{}, siterelay.ErrUnknownSite
}

type siteRig struct {
	relay *httptest.Server
}

type bootRig struct {
	f      *fenceFixture
	front  *httptest.Server // the real corpusd handlers behind server.NewServer
	ingest *httptest.Server // home's ingress for service 8086
	sites  map[string]*siteRig
	keys   map[string]ed25519.PrivateKey
}

func newBootRig(t *testing.T, siteIDs ...string) *bootRig {
	t.Helper()
	restore := guestident.SetIngressIPForTest(net.ParseIP("127.0.0.1"))
	t.Cleanup(restore)
	f := newFenceFixture(t)
	srv := server.NewServer("corpusd", "0")
	RegisterRoutes(srv, f.handler)
	// The object graph routes are registered beside them in cmd/corpusd; a
	// guest is bound to its computer by what vmctl says of (site, address).
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	t.Cleanup(func() { _ = svc.Close() })
	og := NewObjectGraphHandler(svc, mem)
	// The relay sees the guest at 127.0.0.1 in a test: site-a's guest there is
	// the owner's computer; nothing binds on site-b.
	if err := og.ConfigureGuestBinding(fakeGuestLookup{"site-a/127.0.0.1": {Found: true, UserID: "owner-a", ComputerID: "computer-a"}}); err != nil {
		t.Fatal(err)
	}
	og.ConfigureCaptureBodies(t.TempDir())
	RegisterObjectGraphRoutes(srv, og)
	front := httptest.NewServer(srv)
	t.Cleanup(front.Close)

	reg := fakeSites{}
	keys := map[string]ed25519.PrivateKey{}
	for _, id := range siteIDs {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		keys[id] = priv
		reg[id] = siterelay.Site{ID: id, KeyID: siterelay.KeyID(pub), State: "active"}
	}
	ing, err := siterelay.NewIngressHandler(siterelay.IngressConfig{Service: 8086, Backend: strings.TrimPrefix(front.URL, "http://"), Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	ingest := httptest.NewServer(ing)
	t.Cleanup(ingest.Close)
	r := &bootRig{f: f, front: front, ingest: ingest, sites: map[string]*siteRig{}, keys: keys}
	for _, id := range siteIDs {
		h, err := siterelay.NewRelayHandler(siterelay.RelayConfig{Service: 8086, HomeAddr: strings.TrimPrefix(ingest.URL, "http://"),
			Signer: siterelay.Signer{SiteID: id, Key: keys[id]}})
		if err != nil {
			t.Fatal(err)
		}
		rs := httptest.NewServer(h)
		t.Cleanup(rs.Close)
		r.sites[id] = &siteRig{relay: rs}
	}
	return r
}

// call is one guest call to its site's relay, as the guest's kernel-argument
// URL would reach it.
func (r *bootRig) call(t *testing.T, site, method, path, token string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, r.sites[site].relay.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	// What a hostile guest adds: none of it may reach a handler as authority.
	req.Header.Set("X-Internal-Caller", "true")
	req.Header.Set(guestident.HeaderSite, "node-b")
	req.Header.Set(guestident.HeaderGuest, "node-b/10.200.0.2")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestAColdMovedGuestBootsThroughARealRelayAndIngress(t *testing.T) {
	r := newBootRig(t, "site-a", "site-b")
	f := r.f
	head := f.seedHead(t, f.computerID)
	f.place(t)
	escrowPrivate, escrowPublic, err := keyescrow.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	wrapped, err := keyescrow.SealDEK(escrowPublic, f.computerID, bytes.Repeat([]byte{0x5a}, 32))
	if err != nil {
		t.Fatal(err)
	}
	wrappedJSON, _ := json.Marshal(wrapped)
	if err := f.store.UpsertKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian, wrappedJSON, wrapped.KeyDigest); err != nil {
		t.Fatal(err)
	}

	// The mover has written `moving` (target site-a) through its own writer and mints
	// the credentials for the epoch and site the row names; the gate admits the
	// moving target (placement.CheckStart), so no raw write stands in for it.
	f.addSites(t, "site-a", "site-b")
	moving, err := f.places.BeginMove(f.ctx, f.computerID, 1, placement.DefaultHomeSiteID, "site-a", "move:t head:h sha:s")
	if err != nil {
		t.Fatal(err)
	}
	envelope, _, err := f.service.mintEnvelope(f.ctx, f.computerID, "boot-1", "issue-boot-1", time.Time{}, time.Now().UTC().Add(4*time.Minute),
		placement.Admission{Present: true, Epoch: moving.Epoch, Site: "site-a"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := computerevent.CanonicalJSON(envelope)

	// 1. credential exchange: the envelope is the credential.
	code, body := r.call(t, "site-a", "POST", "/internal/computers/credentials/exchange", "", raw)
	if code != http.StatusCreated {
		t.Fatalf("exchange: %d %s", code, body)
	}
	var exchanged CredentialExchangeResult
	if err := json.Unmarshal(body, &exchanged); err != nil || exchanged.Capability == "" {
		t.Fatalf("exchange result %s: %v", body, err)
	}
	token := exchanged.Capability

	// 2. key delivery.
	_, recipientPublic, _ := keyescrow.GenerateKeyPair()
	delivery, _ := json.Marshal(realizationKeyDeliveryRequest{ComputerID: f.computerID, RequestCommitment: envelope.RequestCommitment,
		RecipientPublicKey: base64.RawStdEncoding.EncodeToString(recipientPublic[:])})
	code, body = r.call(t, "site-a", "POST", "/internal/computers/keys/realization-delivery", token, delivery)
	if code != http.StatusOK || !strings.Contains(string(body), "wrapped_key") {
		t.Fatalf("key delivery: %d %s", code, body)
	}

	// 3. consume, head, replay, append.
	consume, _ := json.Marshal(CredentialConsumptionRequest{ComputerID: f.computerID, Nonce: envelope.Nonce, RequestCommitment: envelope.RequestCommitment})
	if code, body = r.call(t, "site-a", "POST", "/internal/computers/credentials/consume", token, consume); code != http.StatusOK {
		t.Fatalf("consume: %d %s", code, body)
	}
	if code, body = r.call(t, "site-a", "GET", "/internal/computers/events/head?computer_id="+f.computerID, token, nil); code != http.StatusOK {
		t.Fatalf("head: %d %s", code, body)
	}
	if code, body = r.call(t, "site-a", "GET", "/internal/computers/events/replay?computer_id="+f.computerID+"&after_sequence=1", token, nil); code != http.StatusOK {
		t.Fatalf("replay: %d %s", code, body)
	}
	appendBody, _ := json.Marshal(accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0')))
	if code, body = r.call(t, "site-a", "POST", "/internal/computers/events/append", token, appendBody); code != http.StatusCreated {
		t.Fatalf("append: %d %s", code, body)
	}
	if f.rows(t) != 1 {
		t.Fatalf("append rows = %d", f.rows(t))
	}

	// What the same chain refuses. (a) Another site, with a key home enrolled
	// for it, using this computer's bearer: the site is not the placement's.
	code, body = r.call(t, "site-b", "GET", "/internal/computers/events/head?computer_id="+f.computerID, token, nil)
	var refusal placement.RefusalBody
	if code != http.StatusForbidden || json.Unmarshal(body, &refusal) != nil || refusal.Code != placement.RefusalCodeSite {
		t.Fatalf("site-b with site-a's bearer: %d %s", code, body)
	}
	// (b) The placement moves on (epoch 3, still site-a): the old bearer is stale.
	if _, err := f.places.CompleteMove(f.ctx, f.computerID, moving.Epoch, "site-a", "move:t done", ""); err != nil {
		t.Fatal(err)
	}
	f.moveSite(t, "site-a", placement.StatePlaced, "")
	code, body = r.call(t, "site-a", "GET", "/internal/computers/events/head?computer_id="+f.computerID, token, nil)
	if code != http.StatusForbidden || json.Unmarshal(body, &refusal) != nil || refusal.Code != placement.RefusalCode {
		t.Fatalf("a stale bearer: %d %s", code, body)
	}
	// (c) Routes the door does not list never reach the handlers: the issuer
	// route and an operator route, and no mint happens.
	issued := f.issuedRows(t)
	if code, _ = r.call(t, "site-a", "POST", "/internal/computers/credentials/issue", "", []byte(`{"computer_id":"x"}`)); code != http.StatusForbidden {
		t.Fatalf("issuer through the door: %d", code)
	}
	if code, _ = r.call(t, "site-a", "POST", "/internal/computers/lifecycle/control", "", []byte(`{}`)); code != http.StatusForbidden {
		t.Fatalf("lifecycle control through the door: %d", code)
	}
	if f.issuedRows(t) != issued {
		t.Fatal("a mint happened")
	}
}

// A guest on home that sets the relayed headers and calls corpusd directly (as
// it can: its platform URL is corpusd's port) is refused before any route runs,
// and a guest that sets them on a route it may call is not believed.
func TestAHomeGuestThatForgesThePairAtCorpusdIsRefused(t *testing.T) {
	r := newBootRig(t, "site-a")
	f := r.f
	f.seedHead(t, f.computerID)
	f.place(t)
	token := f.tokenFor(t, "boot-1")
	// Not from the ingress's address: the test binary's ingress is loopback, so
	// the forger is a host service here; what must hold is that the pair is not
	// believed. A guest-address peer is exercised at the resolver.
	req, _ := http.NewRequest("GET", r.front.URL+"/internal/computers/events/head?computer_id="+f.computerID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(guestident.HeaderSite, "site-a")
	req.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// The peer is "the ingress" in this test (loopback), so the pair is read:
	// the computer is placed on home, not site-a, and the site check refuses.
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a pair naming a site the computer is not placed on: %d", resp.StatusCode)
	}
}

// Every route the ingress lists for corpusd refuses a relayed caller that holds
// no credential and is bound to no computer: none is open by address alone, and
// none answers 2xx (or 5xx: a handler that panics or errors before it asks who
// is calling has not asked) to a stranger. The routes are walked from the
// ingress's own table, so a route added to it is tested here.
func TestEveryRelayedCorpusdRouteRefusesAnUnboundCallerWithNoCredential(t *testing.T) {
	r := newBootRig(t, "site-a")
	f := r.f
	f.seedHead(t, f.computerID)
	f.place(t)
	escrowPrivate, _, err := keyescrow.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	// These two answer "unavailable" before they ask who is calling when no
	// decision poster is wired (this fixture wires none); with one, they ask
	// for the signed capability first (standing_consensus.go:741), which the
	// boot test above and the fence tests cover.
	unwired := map[string]bool{
		"/internal/computers/self-development/consensus":       true,
		"/internal/computers/self-development/package-publish": true,
	}
	routes := siterelay.RelayedRoutes()[8086]
	if len(routes) < 25 {
		t.Fatalf("the corpusd table has %d routes", len(routes))
	}
	for _, line := range routes {
		// RelayedRoutes prints "<methods> <path>" with the methods space
		// separated: split from the right.
		fields := strings.Fields(line)
		path := fields[len(fields)-1]
		methods := strings.Join(fields[:len(fields)-1], " ")
		if strings.HasSuffix(path, "/") {
			path += "x"
		}
		for _, method := range strings.Fields(methods) {
			target := path + "?computer_id=" + f.computerID
			var body []byte
			if method != "GET" {
				body = []byte("{}")
			}
			code, resp := r.call(t, "site-a", method, target, "", body)
			if code == http.StatusServiceUnavailable && unwired[path] && strings.Contains(string(resp), "unavailable") {
				continue
			}
			if code < 400 || code >= 500 {
				t.Errorf("%s %s answered %d %s to a relayed caller with no credential and no binding", method, path, code, resp)
			}
		}
	}
}

// An address-only route, relayed, through the real chain: a guest bound by
// (site, address) reads what its binding allows; the same address from another
// site, and the same site asking for another owner's objects, are refused.
func TestAnAddressOnlyRouteServesARelayedGuestOnlyThroughItsBinding(t *testing.T) {
	r := newBootRig(t, "site-a", "site-b")
	own := "/internal/platform/objects?owner=owner-a&computer=computer-a"
	if code, body := r.call(t, "site-a", "GET", own, "", nil); code != http.StatusOK {
		t.Fatalf("a bound relayed guest reading its own objects: %d %s", code, body)
	}
	if code, _ := r.call(t, "site-b", "GET", own, "", nil); code != http.StatusForbidden {
		t.Fatalf("site-b at the same address: %d", code)
	}
	for _, other := range []string{
		"/internal/platform/objects?owner=owner-b&computer=computer-a",
		"/internal/platform/objects?owner=owner-a&computer=computer-b",
		"/internal/platform/objects",
	} {
		if code, _ := r.call(t, "site-a", "GET", other, "", nil); code != http.StatusForbidden {
			t.Errorf("site-a's guest listing %q: %d", other, code)
		}
	}
	// The writes route is closed to anything but what the binding names.
	write, _ := json.Marshal(map[string]any{"owner_id": "owner-b", "computer_id": "computer-b"})
	if code, _ := r.call(t, "site-a", "POST", "/internal/platform/captures", "", write); code < 400 || code >= 500 {
		t.Errorf("a capture write for another owner: %d", code)
	}
}

// Search leads (the research desk on a moved computer reads and writes them)
// are judged by the same identity rule as captures: the owner and computer a
// request names must be the ones its (site, address) binding resolves to.
func TestSearchLeadsServeARelayedGuestOnlyForItsOwnOwnerAndComputer(t *testing.T) {
	r := newBootRig(t, "site-a", "site-b")
	mine, _ := json.Marshal(map[string]any{"owner_id": "owner-a", "computer_id": "computer-a"})
	other, _ := json.Marshal(map[string]any{"owner_id": "owner-b", "computer_id": "computer-a"})
	for _, path := range []string{"/internal/platform/search-leads", "/internal/platform/search-leads/tried", "/internal/platform/search-leads/by-capture", "/internal/platform/search-leads/by-conversation"} {
		if code, body := r.call(t, "site-a", "POST", path, "", other); code != http.StatusForbidden {
			t.Errorf("%s for another owner: %d %s", path, code, body)
		}
		if code, body := r.call(t, "site-b", "POST", path, "", mine); code != http.StatusForbidden {
			t.Errorf("%s from an unbound site: %d %s", path, code, body)
		}
		// Its own: past the identity gate (the fixture has no lead store: 503).
		if code, body := r.call(t, "site-a", "POST", path, "", mine); code == http.StatusForbidden {
			t.Errorf("%s for its own owner and computer was refused: %d %s", path, code, body)
		}
	}
}
