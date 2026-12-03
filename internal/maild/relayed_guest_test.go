package maild

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// Station R1 at maild: the owner binding asks vmctl about (site, address). A
// relayed guest is a guest (never a loopback host service), bound to its owner
// only; a home guest that forges the pair is refused.

type maildLookupSpy struct {
	mu  sync.Mutex
	got []map[string]string
}

func (s *maildLookupSpy) server(t *testing.T, owners map[string]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.got = append(s.got, body)
		s.mu.Unlock()
		key := body["remote_addr"]
		if body["site"] != "" {
			key = body["site"] + "/" + key
		}
		if owner, ok := owners[key]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"found": true, "user_id": owner, "computer_id": "computer-" + owner})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"found": false})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func relayedMailRequest(site, addr, owner string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/email/messages/msg-1", nil)
	r.RemoteAddr = guestident.ExampleIngressIP + ":43000"
	r.Header.Set(guestident.HeaderSite, site)
	r.Header.Set(guestident.HeaderGuest, site+"/"+addr)
	r.Header.Set("X-Authenticated-User", owner)
	return r
}

func TestARelayedGuestIsBoundToItsOwnerBySiteAndAddress(t *testing.T) {
	spy := &maildLookupSpy{}
	srv := spy.server(t, map[string]string{
		"10.200.0.2":        "owner-home",
		"site-a/10.200.0.2": "owner-a",
		"site-b/10.200.0.2": "owner-b",
	})
	store, cfg := newTestStore(t)
	cfg.VmctlURL = srv.URL
	h := NewHandler(cfg, store)

	call := func(r *http.Request) (maildCaller, int) {
		w := httptest.NewRecorder()
		c, ok := h.authenticateCaller(w, r)
		if ok {
			return c, http.StatusOK
		}
		return c, w.Code
	}
	if c, code := call(relayedMailRequest("site-a", "10.200.0.2", "owner-a")); code != http.StatusOK || c.Class != callerGuest || c.OwnerID != "owner-a" {
		t.Fatalf("site-a's guest: %d %+v", code, c)
	}
	if c, code := call(relayedMailRequest("site-b", "10.200.0.2", "owner-b")); code != http.StatusOK || c.OwnerID != "owner-b" {
		t.Fatalf("site-b's guest: %d %+v", code, c)
	}
	// Neither acts as the other owner, nor as home's, at the same address.
	for _, r := range []*http.Request{
		relayedMailRequest("site-a", "10.200.0.2", "owner-b"),
		relayedMailRequest("site-b", "10.200.0.2", "owner-a"),
		relayedMailRequest("site-a", "10.200.0.2", "owner-home"),
		relayedMailRequest("site-c", "10.200.0.2", "owner-a"),
	} {
		if _, code := call(r); code != http.StatusForbidden {
			t.Errorf("%s as %s: %d, want 403", r.Header.Get(guestident.HeaderGuest), r.Header.Get("X-Authenticated-User"), code)
		}
	}
	// Home's own guest at the same address is home's owner only.
	home := httptest.NewRequest(http.MethodGet, "/api/email/messages/msg-1", nil)
	home.RemoteAddr = "10.200.0.2:5000"
	home.Header.Set("X-Authenticated-User", "owner-home")
	if c, code := call(home); code != http.StatusOK || c.Class != callerGuest {
		t.Fatalf("home's guest: %d %+v", code, c)
	}
	home2 := httptest.NewRequest(http.MethodGet, "/api/email/messages/msg-1", nil)
	home2.RemoteAddr = "10.200.0.2:5000"
	home2.Header.Set("X-Authenticated-User", "owner-a")
	if _, code := call(home2); code != http.StatusForbidden {
		t.Fatalf("home's guest as site-a's owner: %d", code)
	}
}

func TestAHomeGuestForgingThePairIsRefusedWithoutALookup(t *testing.T) {
	spy := &maildLookupSpy{}
	srv := spy.server(t, map[string]string{"site-a/10.200.0.2": "owner-a", "10.200.0.2": "owner-home"})
	store, cfg := newTestStore(t)
	cfg.VmctlURL = srv.URL
	h := NewHandler(cfg, store)
	r := httptest.NewRequest(http.MethodGet, "/api/email/messages/msg-1", nil)
	r.RemoteAddr = "10.200.0.2:5000"
	r.Header.Set(guestident.HeaderSite, "site-a")
	r.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	r.Header.Set("X-Authenticated-User", "owner-a")
	w := httptest.NewRecorder()
	if _, ok := h.authenticateCaller(w, r); ok || w.Code != http.StatusForbidden {
		t.Fatalf("forged pair: ok=%v code=%d", ok, w.Code)
	}
	if len(spy.got) != 0 {
		t.Fatalf("vmctl was asked about a forged request: %v", spy.got)
	}
	// A loopback peer with the headers and no credential is not a guest and
	// not a host service either.
	loop := httptest.NewRequest(http.MethodGet, "/api/email/messages/msg-1", nil)
	loop.RemoteAddr = "127.0.0.1:5"
	loop.Header.Set("X-Authenticated-User", "owner-a")
	loop.Header.Set(guestident.HeaderSite, "site-a")
	w = httptest.NewRecorder()
	if _, ok := h.authenticateCaller(w, loop); ok {
		t.Fatal("a loopback request with no credential was admitted")
	}
}

// R1c: through the wrapper the route a relayed guest uses binds by (site,
// address); a forged pair is refused before the handler; with no ingress
// configured nothing relayed is believed and the host-service path is unchanged.
func TestARelayedMessageReadBindsBySiteAndAddressThroughTheWrapper(t *testing.T) {
	spy := &maildLookupSpy{}
	srv := spy.server(t, map[string]string{"site-a/10.200.0.2": "owner-a"})
	store, cfg := newTestStore(t)
	cfg.VmctlURL = srv.URL
	h := NewHandler(cfg, store)
	wrapped := guestident.Middleware(http.HandlerFunc(h.HandleMessages))
	call := func(r *http.Request) int {
		w := httptest.NewRecorder()
		wrapped.ServeHTTP(w, r)
		return w.Code
	}
	if c := call(relayedMailRequest("site-a", "10.200.0.2", "owner-a")); c == http.StatusForbidden || c == http.StatusUnauthorized {
		t.Fatalf("a bound relayed guest reading its mail: %d", c)
	}
	if c := call(relayedMailRequest("site-b", "10.200.0.2", "owner-a")); c != http.StatusForbidden {
		t.Fatalf("an unbound site: %d", c)
	}
	forged := httptest.NewRequest(http.MethodGet, "/api/email/messages/msg-1", nil)
	forged.RemoteAddr = "10.200.0.2:5000"
	forged.Header.Set(guestident.HeaderSite, "site-a")
	forged.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	forged.Header.Set("X-Authenticated-User", "owner-a")
	if c := call(forged); c != http.StatusForbidden {
		t.Fatalf("a forged pair: %d", c)
	}
}

func TestWithNoIngressConfiguredTheLoopbackPathIsUnchanged(t *testing.T) {
	restore := guestident.SetIngressIPForTest(nil)
	defer restore()
	store, cfg := newTestStore(t)
	h := NewHandler(cfg, store)
	wrapped := guestident.Middleware(http.HandlerFunc(h.HandleMessages))
	// A host service on loopback without the credential: as before, refused.
	r := httptest.NewRequest(http.MethodGet, "/api/email/messages", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	setInternalOwner(r, "owner-x")
	w := httptest.NewRecorder()
	wrapped.ServeHTTP(w, r)
	direct := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodGet, "/api/email/messages", nil)
	r2.RemoteAddr = "127.0.0.1:5000"
	setInternalOwner(r2, "owner-x")
	h.HandleMessages(direct, r2)
	if w.Code != direct.Code {
		t.Fatalf("the wrapper changed the host-service answer: %d vs %d", w.Code, direct.Code)
	}
	// The would-be ingress address with a pair is not believed: forged.
	f := relayedMailRequest("site-a", "10.200.0.2", "owner-a")
	w = httptest.NewRecorder()
	wrapped.ServeHTTP(w, f)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a pair with no ingress configured: %d", w.Code)
	}
}
