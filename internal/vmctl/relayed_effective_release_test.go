package vmctl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

// Station P5 of docs/design/the-paper-on-a-site-2026-12-07.md: a computer on a
// site reports the release it runs (POST /internal/vmctl/computers/effective-release,
// at every boot, agentcore/runtime.go:1353). The failure list, at the handler
// with the real resolver and the real (site, address) binding of relayedWorld:
//
//  1. the relayed guest reports for the computer its pair binds to, and the
//     report is recorded on that computer's ownership;
//  2. it cannot report for another computer: a site's other guest, home's
//     computer at the same address, a computer it makes up;
//  3. an address no site binds, and a pair a home guest forges, report nothing;
//  4. X-Internal-Caller on a relayed request is not authority.

func relayedReport(site, addr, computerID string, extraHeaders map[string]string) *http.Request {
	body, _ := json.Marshal(EffectiveReleaseReport{ComputerID: computerID, Release: ReportedRelease{ReleaseDigest: strings.Repeat("a", 64), BuildCommit: strings.Repeat("d", 40)}})
	r := asRelayed("POST", "/internal/vmctl/computers/effective-release", site, addr)
	r.Body = httptest.NewRequest("POST", "/", bytes.NewReader(body)).Body
	for k, v := range extraHeaders {
		r.Header.Set(k, v)
	}
	return r
}

func TestARelayedGuestReportsItsReleaseOnlyForTheComputerItsPairBinds(t *testing.T) {
	w := newRelayedWorld(t)
	seedOwnership(w.h.registry, "user-a", "computer-a", "http://10.200.0.2:8085", VMStateStopped)
	seedOwnership(w.h.registry, "user-b", "computer-b", "http://10.200.0.3:8085", VMStateStopped)
	report := func(r *http.Request) int {
		rec := httptest.NewRecorder()
		w.h.HandleEffectiveReleaseReport(rec, r)
		return rec.Code
	}
	reported := func(computerID string) bool {
		w.h.registry.mu.Lock()
		defer w.h.registry.mu.Unlock()
		own := w.h.registry.byComputerIDLocked(computerID)
		return own != nil && own.ReportedRelease != nil
	}

	// 2 and 3 first, then check nothing was written; 4 with the marker set.
	for _, c := range []struct {
		what, site, addr, computer string
		headers                    map[string]string
	}{
		{"another site's computer", "site-a", "10.200.0.2", "computer-b", nil},
		{"home's computer at the same address", "site-a", "10.200.0.2", "computer-home", nil},
		{"a computer it makes up", "site-a", "10.200.0.2", "computer-x", nil},
		{"an address no site binds", "site-c", "10.200.0.2", "computer-a", nil},
		{"the internal marker, naming another computer", "site-a", "10.200.0.2", "computer-b", map[string]string{"X-Internal-Caller": "true"}},
	} {
		if code := report(relayedReport(c.site, c.addr, c.computer, c.headers)); code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", c.what, code)
		}
	}
	// A home guest that forges the pair is no guest at all.
	forged := relayedReport("site-a", "10.200.0.2", "computer-a", nil)
	forged.RemoteAddr = "10.200.0.2:5000"
	if code := report(forged); code != http.StatusForbidden {
		t.Errorf("a forged pair from a home guest: %d, want 403", code)
	}
	if reported("computer-a") || reported("computer-b") {
		t.Fatal("a refused report was recorded")
	}

	// 1. its own.
	if code := report(relayedReport("site-a", "10.200.0.2", "computer-a", nil)); code != http.StatusOK {
		t.Fatalf("site-a's guest reporting computer-a: %d", code)
	}
	if !reported("computer-a") {
		t.Fatal("the report was not recorded on computer-a")
	}
	if reported("computer-b") {
		t.Fatal("the report was recorded on the wrong computer")
	}
}

// The same, through a REAL relay and a REAL ingress in front of vmctl's real
// handlers (server.NewServer + RegisterRoutes), as the platform tests do for
// corpusd. The ingress consults siterelay.Allowed for every service, vmctl
// included (siterelay/ingress.go:74-76,132): there is no separate /health-only
// gate for 8083. In-process the relay sees the guest at 127.0.0.1, so the
// bindings below are for that address, and the resolver is told loopback is the
// ingress (guestident.SetIngressIPForTest, test binaries only).

type vmctlChain struct {
	h      *Handler
	relays map[string]string
}

type chainSites map[string]siterelay.Site

func (f chainSites) Lookup(_ context.Context, id string) (siterelay.Site, error) {
	if s, ok := f[id]; ok {
		return s, nil
	}
	return siterelay.Site{}, siterelay.ErrUnknownSite
}

func newVMCTLChain(t *testing.T) *vmctlChain {
	t.Helper()
	restore := guestident.SetIngressIPForTest(net.ParseIP("127.0.0.1"))
	t.Cleanup(restore)
	w := newRelayedWorldAt(t, "127.0.0.1")
	seedOwnership(w.h.registry, "user-a", "computer-a", "http://10.200.0.2:8085", VMStateStopped)
	seedOwnership(w.h.registry, "user-b", "computer-b", "http://10.200.0.3:8085", VMStateStopped)
	srv := server.NewServer("vmctl", "0")
	RegisterRoutes(srv, w.h)
	front := httptest.NewServer(srv)
	t.Cleanup(front.Close)
	reg := chainSites{}
	keys := map[string]ed25519.PrivateKey{}
	for _, id := range []string{"site-a", "site-b", "site-c"} {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		keys[id] = priv
		reg[id] = siterelay.Site{ID: id, KeyID: siterelay.KeyID(pub), State: "active"}
	}
	ing, err := siterelay.NewIngressHandler(siterelay.IngressConfig{Service: 8083, Backend: strings.TrimPrefix(front.URL, "http://"), Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	ingest := httptest.NewServer(ing)
	t.Cleanup(ingest.Close)
	c := &vmctlChain{h: w.h, relays: map[string]string{}}
	for id := range reg {
		rh, err := siterelay.NewRelayHandler(siterelay.RelayConfig{Service: 8083, HomeAddr: strings.TrimPrefix(ingest.URL, "http://"), Signer: siterelay.Signer{SiteID: id, Key: keys[id]}})
		if err != nil {
			t.Fatal(err)
		}
		rs := httptest.NewServer(rh)
		t.Cleanup(rs.Close)
		c.relays[id] = rs.URL
	}
	return c
}

func (c *vmctlChain) call(t *testing.T, site, method, path string, body []byte, marker bool) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, c.relays[site]+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if marker { // what a hostile guest adds: none of it is authority
		req.Header.Set("X-Internal-Caller", "true")
		req.Header.Set(guestident.HeaderSite, "site-b")
		req.Header.Set(guestident.HeaderGuest, "site-b/127.0.0.1")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (c *vmctlChain) reported(computerID string) bool {
	c.h.registry.mu.Lock()
	defer c.h.registry.mu.Unlock()
	own := c.h.registry.byComputerIDLocked(computerID)
	return own != nil && own.ReportedRelease != nil
}

func TestTheReleaseReportThroughARealRelayAndIngressIsRecordedForTheBoundComputerOnly(t *testing.T) {
	c := newVMCTLChain(t)
	const path = "/internal/vmctl/computers/effective-release"
	body := func(computer string) []byte {
		b, _ := json.Marshal(EffectiveReleaseReport{ComputerID: computer, Release: ReportedRelease{ReleaseDigest: strings.Repeat("a", 64)}})
		return b
	}
	typed := "caller not bound to the reported computer"
	// Naming another computer, with and without the forged marker and pair,
	// from the bound site, and from a site that binds nothing: the binding's
	// own typed refusal, and nothing recorded.
	for _, marker := range []bool{false, true} {
		for _, k := range []struct{ site, computer string }{{"site-a", "computer-b"}, {"site-a", "computer-home"}, {"site-b", "computer-a"}, {"site-c", "computer-a"}} {
			code, resp := c.call(t, k.site, "POST", path, body(k.computer), marker)
			if code != http.StatusForbidden || !strings.Contains(resp, typed) {
				t.Errorf("%s naming %s (marker %v): %d %s, want 403 %q", k.site, k.computer, marker, code, resp, typed)
			}
		}
	}
	if c.reported("computer-a") || c.reported("computer-b") {
		t.Fatal("a refused report was recorded")
	}
	// The bound guest, through the door, with a real effect.
	if code, resp := c.call(t, "site-a", "POST", path, body("computer-a"), true); code != http.StatusOK {
		t.Fatalf("site-a's guest reporting computer-a through the door: %d %s", code, resp)
	}
	if !c.reported("computer-a") || c.reported("computer-b") {
		t.Fatal("the report was not recorded on computer-a alone")
	}
	// Other methods and the sibling routes the door does not list.
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if code, resp := c.call(t, "site-a", m, path, nil, false); code != http.StatusForbidden || !strings.Contains(resp, "service_restricted") {
			t.Errorf("%s: %d %s, want the door's refusal", m, code, resp)
		}
	}
	if code, resp := c.call(t, "site-a", "POST", "/internal/vmctl/lookup-guest", []byte(`{}`), false); code != http.StatusForbidden || !strings.Contains(resp, "service_restricted") {
		t.Errorf("lookup-guest through the door: %d %s", code, resp)
	}
	// The two existing vmctl rows pass the door the same way: capsule
	// reservations are the handler's own refusal for a computer the pair does
	// not bind, not the door's.
	cr, _ := json.Marshal(CapsuleReservationReport{ComputerID: "computer-b"})
	if code, resp := c.call(t, "site-a", "POST", capsuleReservationsPath, cr, false); code != http.StatusForbidden || !strings.Contains(resp, typed) {
		t.Errorf("capsule reservations naming another computer: %d %s, want the binding's refusal", code, resp)
	}
}
