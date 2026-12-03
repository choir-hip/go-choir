package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Station R1 at the proxy: the guest is bound by (site, address), and a
// guest that is not on home's host is never read back from home (the publish
// path reads the document from the guest's own URL, which home cannot reach on
// another site).

type lookupSpy struct {
	mu   sync.Mutex
	got  []map[string]string
	by   map[string]string // "<site>/<addr>" or "<addr>" -> computer id
	srv  *httptest.Server
	hits int
}

func newLookupSpy(t *testing.T, by map[string]string) *lookupSpy {
	t.Helper()
	s := &lookupSpy{by: by}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.got = append(s.got, body)
		s.mu.Unlock()
		key := body["remote_addr"]
		if body["site"] != "" {
			key = body["site"] + "/" + key
		}
		if c, ok := s.by[key]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"found": true, "user_id": "user-" + c, "computer_id": c})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"found": false})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func relayedReq(method, target, site, addr string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(`{"doc_id":"d","revision_id":"r"}`))
	r.RemoteAddr = guestident.ExampleIngressIP + ":43000"
	r.Header.Set(guestident.HeaderSite, site)
	r.Header.Set(guestident.HeaderGuest, site+"/"+addr)
	return r
}

func TestBoundProxyGuestAsksVmctlBySiteAndAddress(t *testing.T) {
	spy := newLookupSpy(t, map[string]string{"10.200.0.2": "computer-home", "site-a/10.200.0.2": "computer-a", "site-b/10.200.0.2": "computer-b"})
	h := &Handler{vmctlClient: vmctl.NewClient(spy.srv.URL)}
	for _, c := range []struct {
		name string
		req  *http.Request
		want string
	}{
		{"site-a", relayedReq("POST", "/x", "site-a", "10.200.0.2"), "computer-a"},
		{"site-b", relayedReq("POST", "/x", "site-b", "10.200.0.2"), "computer-b"},
		{"home", func() *http.Request {
			r := httptest.NewRequest("POST", "/x", nil)
			r.RemoteAddr = "10.200.0.2:5"
			return r
		}(), "computer-home"},
		{"unbound site", relayedReq("POST", "/x", "site-c", "10.200.0.2"), ""},
	} {
		got, err := h.boundProxyGuest(c.req)
		switch {
		case c.want == "" && err == nil:
			t.Errorf("%s: bound %+v", c.name, got)
		case c.want != "" && (err != nil || got.ComputerID != c.want):
			t.Errorf("%s: %+v %v, want %s", c.name, got, err, c.want)
		}
	}
}

func TestAHomeGuestForgingThePairIsNotLookedUp(t *testing.T) {
	spy := newLookupSpy(t, map[string]string{"site-a/10.200.0.2": "computer-a", "10.200.0.2": "computer-home"})
	h := &Handler{vmctlClient: vmctl.NewClient(spy.srv.URL)}
	r := httptest.NewRequest("POST", "/x", nil)
	r.RemoteAddr = "10.200.0.2:5"
	r.Header.Set(guestident.HeaderSite, "site-a")
	r.Header.Set(guestident.HeaderGuest, "site-a/10.200.0.2")
	if got, err := h.boundProxyGuest(r); err == nil {
		t.Fatalf("a forged pair bound %+v", got)
	}
	if len(spy.got) != 0 {
		t.Fatalf("vmctl was asked about a forged request: %v", spy.got)
	}
	if trustedInternalProxyTransport(relayedReq("POST", "/x", "site-a", "10.200.0.2")) {
		t.Fatal("a relayed request counted as an internal transport")
	}
	loop := httptest.NewRequest("POST", "/x", nil)
	loop.RemoteAddr = "127.0.0.1:5"
	loop.Header.Set(guestident.HeaderSite, "site-a")
	if trustedInternalProxyTransport(loop) {
		t.Fatal("a loopback request carrying a relay header counted as internal")
	}
}

func TestAGuestOnAnotherSiteCannotPublishThroughTheHomeProxy(t *testing.T) {
	// The publish path reads the document and revision from the guest's own
	// URL, which home reaches only for a guest on its own host. A relayed
	// guest binds (vmctl answers it) but has no URL home can dial: refused,
	// before anything is read from anywhere.
	spy := newLookupSpy(t, map[string]string{"site-a/10.200.0.2": "computer-a"})
	h := &Handler{vmctlClient: vmctl.NewClient(spy.srv.URL), lifecycle: newLifecycleRecorder()}
	w := httptest.NewRecorder()
	h.HandleGuestTexturePublication(w, relayedReq("POST", "/internal/platform/texture/publications", "site-a", "10.200.0.2"))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "relayed_publication_unsupported") {
		t.Fatalf("relayed publication = %d %s, want the typed 403 relayed_publication_unsupported", w.Code, w.Body.String())
	}
	if len(spy.got) != 0 {
		t.Fatalf("vmctl was asked before the refusal: %v", spy.got)
	}
}
