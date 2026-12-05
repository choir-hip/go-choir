package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A site's vmctl on the tunnel address answers /health with liveness and nothing
// else: no build, no address, no state. On loopback it keeps the full answer.
func TestASiteOnTheTunnelAnswersABareHealth(t *testing.T) {
	if siteHealthHandler("127.0.0.1") != nil || siteHealthHandler("") != nil {
		t.Fatal("a loopback listener lost its full health answer")
	}
	h := siteHealthHandler("10.66.0.2")
	if h == nil {
		t.Fatal("a tunnel listener keeps the full health answer")
	}
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodGet, "/health", nil))
	var got map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got["status"] != "ok" {
		t.Fatalf("health = %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodPost, "/health", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST health = %d", w.Code)
	}
}
