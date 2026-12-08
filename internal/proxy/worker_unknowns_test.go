package proxy

// Station W0 (docs/design/service-vm-worker-slice-2026-12-07.md section 14,
// unknowns W-U1 and W-U2). Both are answered with no host.
//
// Ways the answers could be wrong, written before the tests:
//   - W-U1: a bearer operator key sent from a guest's tap address (a peer in
//     guestident.GuestPools, no identity headers) is refused or changes what
//     it reaches, because the guest-identity layer takes the request first.
//     The answer must hold both on the handler and behind
//     guestident.Middleware, the wrapper every service sits behind.
//   - W-U1 negative: that address grants nothing of its own: a bad key from
//     it is still 401, and a guest that sets the relay's identity headers is
//     refused 403 by the middleware (forged), key or no key.
//   - W-U2: any of the worker's four public reads (front, export, clips,
//     transcript) is refused to a key holding only operator:podcasts, or is
//     refused to a key holding a scope unrelated to it.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// guestPeer is an address inside the guest pool, as a tap-attached worker's
// requests arrive when it is not NATed.
const guestPeer = "172.20.5.2:41234"

// callFrom is call with an explicit peer address and an optional wrapper.
func (e *podcastKeyEnv) callFrom(peer, method, path, authz string, wrap bool, hdr map[string]string) (int, int) {
	before := e.reached()
	req := httptest.NewRequest(method, "https://choir.news"+path, strings.NewReader(`{}`))
	req.RemoteAddr = peer
	if authz != "" {
		req.Header.Set("Authorization", authz)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	var h http.Handler = http.HandlerFunc(e.h.HandleAPI)
	if wrap {
		h = guestident.Middleware(h)
	}
	h.ServeHTTP(w, req)
	return w.Code, e.reached() - before
}

const goodKey = "Bearer " + auth.APIKeyPrefix + "test-secret"

// W-U1: a guest-pool source address with a valid operator key reaches the
// worker's routes exactly as loopback does.
func TestWU1OperatorKeyFromAGuestTapAddressIsServed(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
		for _, rt := range workerRoutes {
			if code, hits := e.callFrom(guestPeer, rt.method, rt.path, goodKey, wrap, nil); code != http.StatusOK || hits != 1 {
				t.Fatalf("wrapped=%v %s %s from a guest address = %d with %d backend calls, want 200 and 1", wrap, rt.method, rt.path, code, hits)
			}
		}
	}
}

// W-U1 negative: the address is no credential, and a forged identity pair is
// refused before the key is read.
func TestWU1GuestAddressGrantsNothingAndForgedHeadersAreRefused(t *testing.T) {
	e := newPodcastKeyEnv(t, scopedKeys{scopes: podcastOnly})
	const ep = "/api/platform/operator/podcasts/episodes"
	if code, hits := e.callFrom(guestPeer, http.MethodGet, ep, "", true, nil); code != http.StatusUnauthorized || hits != 0 {
		t.Fatalf("no key from a guest address = %d with %d calls, want 401 and none", code, hits)
	}
	if code, hits := e.callFrom(guestPeer, http.MethodGet, ep, "Bearer not-a-key", true, nil); code != http.StatusUnauthorized || hits != 0 {
		t.Fatalf("bad key from a guest address = %d with %d calls, want 401 and none", code, hits)
	}
	forged := map[string]string{guestident.HeaderSite: "node-a", guestident.HeaderGuest: "node-a/172.20.5.2"}
	if code, hits := e.callFrom(guestPeer, http.MethodGet, ep, goodKey, true, forged); code != http.StatusForbidden || hits != 0 {
		t.Fatalf("identity headers from a guest address with a valid key = %d with %d calls, want 403 and none", code, hits)
	}
}

// W-U2: the worker's four public reads are served to a key holding only
// operator:podcasts, and to a key holding an unrelated scope.
func TestWU2PublicReadsDoNotNeedReadRuntime(t *testing.T) {
	reads := []string{
		"/api/platform/publications/front?limit=5",
		"/api/platform/publications/export?route=r&format=txt",
		"/api/platform/podcast-clips?feed=https://a.example.test/f.xml",
		"/api/platform/podcast-transcript?feed=https://a.example.test/f.xml&guid=g",
	}
	for _, scopes := range [][]string{podcastOnly, {"read:base"}} {
		e := newPodcastKeyEnv(t, scopedKeys{scopes: scopes})
		for _, path := range reads {
			code, _ := e.call(http.MethodGet, path, true)
			want := http.StatusOK
			if strings.Contains(path, "podcast-transcript") && scopes[0] != "operator:podcasts" {
				want = http.StatusForbidden // signed-in route: the scope is what admits it
			}
			if code != want {
				t.Fatalf("scopes %v GET %s = %d, want %d", scopes, path, code, want)
			}
		}
	}
}
