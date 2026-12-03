package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// Station R1: every service built on NewServer resolves the relayed identity
// the one way, so no service can forget to. A guest forging the pair is
// refused before any route; a pair from the ingress reaches the handler as an
// identity in the context; a local guest is untouched.
func TestNewServerResolvesTheRelayedIdentityForEveryRoute(t *testing.T) {
	s := NewServer("relayed-test", "0")
	var seen guestident.Identity
	s.HandleFunc("/probe", func(w http.ResponseWriter, r *http.Request) {
		seen, _ = guestident.FromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})
	do := func(remote string, hdr map[string]string) int {
		seen = guestident.Identity{}
		r := httptest.NewRequest(http.MethodGet, "/probe", nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	pair := map[string]string{guestident.HeaderSite: "site-a", guestident.HeaderGuest: "site-a/10.200.0.2"}
	if code := do("10.200.0.2:5000", pair); code != http.StatusForbidden {
		t.Errorf("a home guest forging the pair: %d", code)
	}
	if code := do(guestident.DefaultIngressIP+":5000", pair); code != http.StatusNoContent || seen != (guestident.Identity{Site: "site-a", Address: "10.200.0.2"}) {
		t.Errorf("the ingress's pair: %d %+v", code, seen)
	}
	if code := do(guestident.DefaultIngressIP+":5000", nil); code != http.StatusForbidden {
		t.Errorf("the ingress's address with no pair: %d", code)
	}
	if code := do("10.200.0.2:5000", nil); code != http.StatusNoContent || seen != (guestident.Identity{Address: "10.200.0.2"}) {
		t.Errorf("a local guest: %d %+v", code, seen)
	}
	// /health is behind it too.
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.RemoteAddr = "10.200.0.2:5000"
	r.Header.Set(guestident.HeaderSite, "site-a")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("a forged pair at /health: %d", w.Code)
	}
}
