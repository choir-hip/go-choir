package guestident

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Station R1, the failure list for the resolver (written before the code).
//
//  1. a guest on home that sets the relayed headers is refused, never believed;
//  2. a host service (loopback, socket, in-process) handed the headers by the
//     public path ignores them: they carry no authority;
//  3. the pair is read only from the ingress's own source address, and there
//     it must be complete, single-valued and consistent;
//  4. the same address on two sites is two identities with two keys, and neither
//     equals a home guest's;
//  5. a local guest resolves exactly as before (its source address);
//  6. the ingress address can never be loopback.

func req(remote string, h map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.RemoteAddr = remote
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return r
}

func TestAGuestOnHomeCannotSetTheRelayedHeaders(t *testing.T) {
	for _, remote := range []string{"172.16.0.2:5000", "10.200.0.2:5000", "10.66.0.2:5000", "192.0.2.1:1"} {
		_, err := Resolve(req(remote, map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"}))
		if err != ErrForged {
			t.Errorf("%s: err = %v, want ErrForged", remote, err)
		}
		// One header alone is forged too.
		if _, err := Resolve(req(remote, map[string]string{HeaderSite: "site-a"})); err != ErrForged {
			t.Errorf("%s (site only): err = %v", remote, err)
		}
	}
}

func TestAHostServiceIgnoresHeadersItWasHanded(t *testing.T) {
	for _, remote := range []string{"127.0.0.1:5000", "[::1]:5000", "", "@", "/run/x.sock"} {
		id, err := Resolve(req(remote, map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"}))
		if err != nil || id != (Identity{}) {
			t.Errorf("%q: %+v %v, want the zero local identity", remote, id, err)
		}
	}
}

func TestThePairIsReadOnlyFromTheIngress(t *testing.T) {
	ingress := net.JoinHostPort(DefaultIngressIP, "41000")
	id, err := Resolve(req(ingress, map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"}))
	if err != nil || id != (Identity{Site: "site-a", Address: "10.200.0.2"}) || !id.Relayed() {
		t.Fatalf("ingress pair: %+v %v", id, err)
	}
	bad := []map[string]string{
		nil,
		{HeaderSite: "site-a"},
		{HeaderGuest: "site-a/10.200.0.2"},
		{HeaderSite: "site-a", HeaderGuest: "site-b/10.200.0.2"},   // site disagrees
		{HeaderSite: "site-a", HeaderGuest: "10.200.0.2"},          // not namespaced
		{HeaderSite: "site-a", HeaderGuest: "site-a/not-an-ip"},    // not an address
		{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2/x"}, // trailing
		{HeaderSite: "", HeaderGuest: "/10.200.0.2"},
		{HeaderSite: "a/b", HeaderGuest: "a/b/10.200.0.2"},
	}
	for _, h := range bad {
		if id, err := Resolve(req(ingress, h)); err != ErrMalformed {
			t.Errorf("%v: %+v %v, want ErrMalformed", h, id, err)
		}
	}
	// A repeated header is malformed, not "the first one".
	r := req(ingress, map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"})
	r.Header.Add(HeaderSite, "site-b")
	if _, err := Resolve(r); err != ErrMalformed {
		t.Errorf("repeated site header: %v", err)
	}
}

func TestTheSameAddressOnTwoSitesIsTwoIdentities(t *testing.T) {
	a := Identity{Site: "site-a", Address: "10.200.0.2"}
	b := Identity{Site: "site-b", Address: "10.200.0.2"}
	home := Identity{Address: "10.200.0.2"}
	keys := map[string]bool{a.Key(): true, b.Key(): true, home.Key(): true}
	if len(keys) != 3 {
		t.Fatalf("keys collide: %v", keys)
	}
	if home.Relayed() || !home.LocalGuest() || a.LocalGuest() {
		t.Fatal("local and relayed are mixed up")
	}
}

func TestALocalGuestResolvesAsBefore(t *testing.T) {
	id, err := Resolve(req("10.200.0.2:5000", nil))
	if err != nil || id != (Identity{Address: "10.200.0.2"}) {
		t.Fatalf("local guest: %+v %v", id, err)
	}
	for _, remote := range []string{"127.0.0.1:1", "[::1]:1", "", "@", "/run/s"} {
		if id, err := Resolve(req(remote, nil)); err != nil || id.Address != "" {
			t.Errorf("%q: %+v %v, want no address", remote, id, err)
		}
	}
}

func TestTheIngressAddressIsNeverLoopback(t *testing.T) {
	t.Setenv(EnvIngressIP, "127.0.0.1")
	ingressIP.Store(nil)
	t.Cleanup(func() { ingressIP.Store(nil) })
	if got := IngressIP().String(); got != DefaultIngressIP {
		t.Fatalf("IngressIP = %s, want the default", got)
	}
	// A loopback peer therefore never carries a relayed identity.
	if _, err := Resolve(req("127.0.0.1:1", map[string]string{HeaderSite: "s", HeaderGuest: "s/10.1.1.2"})); err != nil {
		t.Fatalf("loopback peer: %v", err)
	}
}

func TestMiddlewareRefusesForgedAndStoresTheIdentity(t *testing.T) {
	var seen Identity
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = FromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req("10.200.0.2:1", map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"}))
	if w.Code != http.StatusForbidden || w.Header().Get("X-Choir-Refusal") != RefusalCode {
		t.Fatalf("forged: %d %v", w.Code, w.Header())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req(DefaultIngressIP+":2", map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"}))
	if w.Code != http.StatusNoContent || seen != (Identity{Site: "site-a", Address: "10.200.0.2"}) {
		t.Fatalf("relayed: %d %+v", w.Code, seen)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req("10.200.0.2:3", nil))
	if w.Code != http.StatusNoContent || seen != (Identity{Address: "10.200.0.2"}) {
		t.Fatalf("local: %d %+v", w.Code, seen)
	}
}
