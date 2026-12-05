package proxy

import (
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A transport failure against a cached route drops the entry at once, so the
// next request resolves again: the request handler stashes the resolved URL
// and the invalidator on the request, and the reverse proxy's ErrorHandler
// must find both there.
func TestATransportErrorDropsTheCachedRoute(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0", ComputerURL: "http://127.0.0.1:1", AuthPublicKeyPath: "/unused"}, pub)
	if err != nil {
		t.Fatal(err)
	}
	const dead = "http://127.0.0.1:9"
	const other = "http://127.0.0.1:10"
	h.routeCacheMu.Lock()
	if h.routeCache == nil {
		h.routeCache = map[string]routeCacheEntry{}
	}
	h.routeCache[routeCacheKey("user-a", "desktop-a")] = routeCacheEntry{computerURL: dead, routeOK: true, expiresAt: time.Now().Add(time.Hour)}
	h.routeCache[routeCacheKey("user-b", "desktop-b")] = routeCacheEntry{computerURL: other, routeOK: true, expiresAt: time.Now().Add(time.Hour)}
	h.routeCacheMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/anything", nil)
	h.setResolvedRouteContext(req, dead)
	rec := httptest.NewRecorder()
	h.reverseProxy.ErrorHandler(rec, req, errors.New("dial tcp: connection refused"))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if _, ok := h.routeCacheGet("user-a", "desktop-a"); ok {
		t.Fatalf("the entry for the failed address is still cached")
	}
	if _, ok := h.routeCacheGet("user-b", "desktop-b"); !ok {
		t.Fatalf("an entry for another address was dropped")
	}
}
