package siterelay

import (
	"net/http"
	"strings"
	"testing"
)

// Station R1: the ingress relays only the routes of docs/reference/COLD-MOVE.md,
// per service. The failure list, written before the table:
//
//  1. every route the table lists is relayed, with the methods a guest uses;
//  2. every kind the table leaves out is refused at the door: a mint (issuer,
//     envelope import), the mover's epoch push, an operator route, an unlisted
//     route of a service whose other routes are open, another service's route
//     at this port, and an unlisted method of a listed route;
//  3. a path that is not clean, or that carries an encoded slash, is refused
//     whatever it would match once the service cleaned it;
//  4. GET /health reaches every service and nothing else with that prefix does;
//  5. a guest cannot take the relayed pair away or replace it.

func TestEveryListedRouteIsRelayedWithItsMethods(t *testing.T) {
	for _, c := range []struct {
		service       int
		method, route string
	}{
		{8086, "POST", "/internal/computers/credentials/exchange"},
		{8086, "POST", "/internal/computers/credentials/consume"},
		{8086, "POST", "/internal/computers/keys/realization-delivery"},
		{8086, "GET", "/internal/computers/events/head?computer_id=c"},
		{8086, "GET", "/internal/computers/events/replay?computer_id=c&after=1"},
		{8086, "GET", "/internal/computers/events/payload?computer_id=c"},
		{8086, "POST", "/internal/computers/events/append"},
		{8086, "POST", "/internal/computers/events/pin"},
		{8086, "POST", "/internal/computers/credentials/renew"},
		{8086, "PUT", "/internal/computers/keys/escrow"},
		{8086, "GET", "/internal/computers/keys/escrow/status?computer_id=c"},
		{8086, "GET", "/internal/computers/keys/escrow-public-key?computer_id=c"},
		{8086, "PUT", "/internal/computers/files/root"},
		{8086, "GET", "/internal/computers/files/roots?computer_id=c"},
		{8086, "PUT", "/internal/computers/files/chunks/ab12?computer_id=c"},
		{8086, "POST", "/internal/computers/checkpoints"},
		{8086, "GET", "/internal/computers/checkpoints/list?computer_id=c"},
		{8086, "GET", "/internal/computers/platform-updates/blob/abc"},
		{8086, "POST", "/internal/computers/self-development/consensus?computer_id=c"},
		{8086, "POST", "/internal/platform/captures"},
		{8086, "GET", "/internal/platform/captures/bodies/abc"},
		{8086, "GET", "/internal/platform/captures/search?q=x"},
		{8086, "GET", "/internal/platform/objects?owner=o&computer=c"},
		{8086, "GET", "/internal/platform/published/search?q=x"},
		{8086, "GET", "/internal/platform/publications/related?route=/pub/texture/a&limit=5"},
		{8086, "GET", "/internal/platform/published/podcast-clips?route=a&limit=200"},
		{8086, "GET", "/internal/platform/opeds"},
		{8086, "GET", "/internal/platform/notices"},
		{8086, "POST", "/internal/platform/search-leads"},
		{8086, "POST", "/internal/platform/search-leads/by-capture"},
		{8086, "POST", "/internal/platform/search-leads/tried"},
		{8082, "POST", "/internal/platform/worldmachine/anon-aggregates"},
		{8084, "POST", "/provider/v1/inference"},
		{8084, "POST", "/provider/v1/judgments"},
		{8084, "POST", "/provider/v1/search"},
		{8084, "POST", "/provider/v1/source-api"},
		{8084, "POST", "/provider/v1/fetch"},
		{8084, "POST", "/provider/anthropic/v1/messages"},
		{8083, "POST", "/internal/vmctl/computers/capsule-reservations"},
		{8083, "GET", "/internal/vmctl/computer-version-routes/resolve?route_slot_id=s"},
		{8087, "GET", "/api/email/messages/msg-1"},
	} {
		if !Allowed(c.service, c.method, c.route) {
			t.Errorf("%d %s %s is not relayed", c.service, c.method, c.route)
		}
	}
}

func TestEveryKindTheTableLeavesOutIsRefusedAtTheDoor(t *testing.T) {
	closed := []struct {
		kind    string
		service int
		method  string
		route   string
	}{
		// mints and imports
		{"issuer", 8086, "POST", "/internal/computers/credentials/issue"},
		{"gateway issue", 8084, "POST", "/provider/v1/credentials/issue"},
		{"gateway ensure (import)", 8084, "POST", "/provider/v1/credentials/ensure"},
		{"gateway forget", 8084, "POST", "/provider/v1/credentials/forget"},
		{"platform-update offer mint", 8086, "POST", "/internal/computers/platform-updates/offer"},
		// the mover's push
		{"fence push", 8084, "POST", "/provider/v1/placement/fence"},
		// operator and host-internal routes
		{"lifecycle control", 8086, "POST", "/internal/computers/lifecycle/control"},
		{"unwrap requests", 8086, "GET", "/internal/computers/keys/unwrap-requests"},
		{"transparency head", 8086, "GET", "/internal/computers/keys/transparency-head"},
		{"verifier repin", 8086, "POST", "/internal/computers/verifier-key/repin"},
		{"tape bundle", 8086, "GET", "/internal/computers/tape/bundle"},
		{"host builds", 8086, "POST", "/internal/computers/host-builds"},
		{"account purge", 8086, "POST", "/internal/platform/account/purge"},
		{"artifact gc", 8086, "POST", "/internal/platform/artifact-gc"},
		{"vector import", 8086, "POST", "/internal/platform/vectors/import"},
		{"snapshot currency", 8086, "GET", "/internal/platform/snapshots/currency"},
		{"publication proposal write", 8086, "POST", "/internal/platform/publications/p-1/accept"},
		{"gateway spend", 8084, "GET", "/provider/v1/spend"},
		{"gateway breakers reset", 8084, "POST", "/provider/v1/breakers/reset"},
		{"gateway host judgments", 8084, "POST", "/provider/v1/host/judgments"},
		// vmctl: everything but its two guest routes
		{"vmctl resolve", 8083, "POST", "/internal/vmctl/resolve"},
		{"vmctl lookup-guest", 8083, "POST", "/internal/vmctl/lookup-guest"},
		{"vmctl move", 8083, "POST", "/internal/vmctl/computers/c1/move"},
		{"vmctl placements", 8083, "GET", "/internal/vmctl/placements"},
		{"vmctl site state", 8083, "POST", "/internal/vmctl/sites/node-a/state"},
		{"vmctl site enrolment", 8083, "POST", "/internal/vmctl/sites"},
		{"vmctl site list", 8083, "GET", "/internal/vmctl/sites"},
		{"vmctl remove", 8083, "POST", "/internal/vmctl/remove"},
		{"vmctl inputs resolve", 8083, "POST", "/internal/vmctl/computer-version-inputs/resolve"},
		{"vmctl apply route projection", 8083, "POST", "/internal/vmctl/computer-version-routes/apply-self-development"},
		// unlisted routes of a service whose others are open, and the methods
		{"proxy object graph", 8082, "POST", "/internal/platform/captures"},
		{"the clips read is corpusd's, not the proxy's", 8082, "GET", "/internal/platform/published/podcast-clips"},
		{"the clips read by POST", 8086, "POST", "/internal/platform/published/podcast-clips"},
		{"proxy publication with GET", 8082, "GET", "/internal/platform/texture/publications"},
		{"proxy publication with PUT", 8082, "PUT", "/internal/platform/texture/publications"},
		{"proxy publication with a tail", 8082, "POST", "/internal/platform/texture/publications/x"},
		{"proxy publication with a trailing slash", 8082, "POST", "/internal/platform/texture/publications/"},
		{"proxy publication with an encoded slash", 8082, "POST", "/internal/platform/texture%2fpublications"},
		{"proxy publication with an encoded dot segment", 8082, "POST", "/internal/platform/texture/publications/%2e%2e/captures"},
		{"proxy publication as a longer name", 8082, "POST", "/internal/platform/texture/publicationsx"},
		{"proxy owner publish route", 8082, "POST", "/api/platform/texture/publications"},
		{"proxy verdicts", 8082, "POST", "/internal/platform/support-verdicts"},
		{"search leads with GET", 8086, "GET", "/internal/platform/search-leads"},
		{"anon-aggregates with GET at proxy", 8082, "GET", "/internal/platform/worldmachine/anon-aggregates"},
		{"anon-aggregates direct at corpusd", 8086, "POST", "/internal/platform/worldmachine/anon-aggregates"},
		{"anon-aggregates with GET at corpusd", 8086, "GET", "/internal/platform/worldmachine/anon-aggregates"},
		{"proxy anything else", 8082, "GET", "/api/anything"},
		{"maild send", 8087, "POST", "/api/email/drafts"},
		{"maild message mutate", 8087, "DELETE", "/api/email/messages/msg-1"},
		{"another service's route at this port", 8084, "POST", "/internal/computers/events/append"},
		{"corpusd route at maild", 8087, "POST", "/internal/computers/events/append"},
		{"head with POST", 8086, "POST", "/internal/computers/events/head"},
		{"append with GET", 8086, "GET", "/internal/computers/events/append"},
		{"inference with GET", 8084, "GET", "/provider/v1/inference"},
		// the prefix is not the route
		{"prefix without a tail", 8086, "GET", "/internal/computers/platform-updates/blob/"},
		{"a longer name", 8086, "POST", "/internal/computers/credentials/exchanger"},
		{"health lookalike", 8083, "GET", "/healthz"},
		{"health with POST", 8083, "POST", "/health"},
		{"health as a prefix", 8083, "GET", "/health/../internal/vmctl/list"},
		// path shapes
		{"dot segments", 8086, "GET", "/internal/platform/captures/../../computers/credentials/issue"},
		{"doubled slash", 8086, "POST", "/internal/computers//credentials/exchange"},
		{"encoded slash", 8086, "GET", "/internal/platform/captures/a%2f..%2f..%2fcomputers%2fcredentials%2fissue"},
		{"encoded backslash", 8086, "GET", "/internal/platform/captures/a%5c..%5cx"},
		{"backslash", 8086, "GET", "/internal/platform/captures/a\\b"},
		{"no path", 8086, "GET", "*"},
		{"absolute URI", 8086, "POST", "http://x/internal/computers/credentials/exchange"},
		{"absolute URI https", 8084, "POST", "https://home/provider/v1/inference"},
		{"scheme-relative", 8084, "POST", "//home/provider/v1/inference"},
	}
	for _, c := range closed {
		if Allowed(c.service, c.method, c.route) {
			t.Errorf("%s: %d %s %s is relayed", c.kind, c.service, c.method, c.route)
		}
	}
	// Health reaches every service, by GET only.
	for _, port := range Ports {
		if !Allowed(port, "GET", "/health") || !Allowed(port, "GET", "/health?x=1") {
			t.Errorf("GET /health is not relayed to %d", port)
		}
	}
	if Allowed(9999, "POST", "/provider/v1/inference") {
		t.Error("an unknown service port relays routes")
	}
}

func TestNoListedRouteIsAMintOrAnOperatorRoute(t *testing.T) {
	for service, routes := range RelayedRoutes() {
		for _, r := range routes {
			for _, bad := range []string{"/issue", "/ensure", "/forget", "/import", "/fence", "/operator", "/move", "/yank", "/purge", "/lookup-guest", "/placements", "/sites/", "/lifecycle", "/offer", "/repin", "/unwrap"} {
				if strings.Contains(r, bad) {
					t.Errorf("service %d relays %q, which names %s", service, r, bad)
				}
			}
		}
	}
}

func TestADoorWithTheRealTableRefusesAClosedRouteAndForwardsAListedOne(t *testing.T) {
	r := newRigWithRoutes(t)
	relay := r.relay(t)
	resp, _ := get(t, relay.URL+"/provider/v1/credentials/issue", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a mint through the door: %d", resp.StatusCode)
	}
	r.neverForwarded(t)
	resp, _ = get(t, relay.URL+"/provider/v1/models", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("an unlisted gateway route: %d", resp.StatusCode)
	}
	r.neverForwarded(t)
	req, _ := http.NewRequest("POST", relay.URL+"/provider/v1/inference", strings.NewReader("{}"))
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("a listed route through the door: %d", resp2.StatusCode)
	}
	got := <-r.seen
	if got.Header.Get(HeaderRelayedSite) != "node-a" {
		t.Errorf("the pair was not set: %v", got.Header)
	}
}

func TestAGuestCannotRemoveOrReplaceTheRelayedPair(t *testing.T) {
	r := newRigWithRoutes(t)
	relay := r.relay(t)
	// Naming the pair in Connection asks a proxy to drop it on the way: the
	// ingress sets it after hop-by-hop headers are removed.
	req, _ := http.NewRequest("POST", relay.URL+"/provider/v1/inference", strings.NewReader("{}"))
	req.Header.Set("Connection", "X-Choir-Relayed-Site, X-Choir-Relayed-Guest")
	req.Header.Set("X-Choir-Relayed-Site", "site-b")
	req.Header.Add("X-Choir-Relayed-Site", "site-c")
	req.Header.Set("X-Choir-Relayed-Guest", "site-b/10.200.0.99")
	req.Header.Set("x-choir-relayed-guest", "site-c/10.200.0.98")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got := <-r.seen
	if sites := got.Header.Values(HeaderRelayedSite); len(sites) != 1 || sites[0] != "node-a" {
		t.Errorf("sites = %v, want the one verified site", sites)
	}
	if guests := got.Header.Values(HeaderRelayedGuest); len(guests) != 1 || guests[0] != "node-a/127.0.0.1" {
		t.Errorf("guests = %v, want the one address the relay saw", guests)
	}
}

// The proxy's publication route and opt-in anonymous aggregate route are
// relayed (station P2 + K9 WM8 rev2): only those two routes, only POST; every
// other route stays closed with the one ordinary refusal.
func TestThePublicationRouteIsRelayedAndNothingElseAtTheProxy(t *testing.T) {
	if !Allowed(8082, "POST", "/internal/platform/texture/publications") {
		t.Fatal("the publication route is not relayed")
	}
	if !Allowed(8082, "POST", "/internal/platform/worldmachine/anon-aggregates") {
		t.Fatal("the anon-aggregates route is not relayed at proxy")
	}
	for _, rt := range RelayedRoutes()[8082] {
		if rt != "POST /internal/platform/texture/publications" && rt != "POST /internal/platform/worldmachine/anon-aggregates" {
			t.Fatalf("the proxy relays unexpected route %q", rt)
		}
	}
	for _, c := range []struct {
		service int
		method  string
		route   string
	}{
		{8082, "POST", "/internal/platform/texture/publications"},
		{8082, "GET", "/api/anything"},
		{8086, "POST", "/internal/computers/credentials/issue"},
	} {
		if code, _ := RefusalFor(c.service, c.method, c.route); code != "service_restricted" {
			t.Fatalf("%v: refusal %q", c, code)
		}
	}
}
