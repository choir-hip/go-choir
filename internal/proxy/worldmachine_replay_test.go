package proxy

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"testing"
)

// K9 WM3b: verify GET /api/worldmachine/replay is gated by proxy authentication
// (401 signed out), strips spoofed identity headers, and forwards cleanly to
// the authenticated owner's computer.
func TestWorldMachineReplayProxyAuthAndForwarding(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	var gotPath, gotUser string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotUser = r.Header.Get("X-Authenticated-User")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"Entities":{},"Sources":{},"Events":{},"Backings":{},"Citations":{},"Supersessions":{},"Settlements":{}}`))
	}))
	defer upstream.Close()

	handler, err := NewHandler(&Config{
		AllowDirectAutoputerForTests: true,
		Port:                         "0",
		ComputerURL:                  upstream.URL,
		AuthPublicKeyPath:            "/unused",
	}, pub)
	if err != nil {
		t.Fatal(err)
	}

	// Signed-out caller gets 401.
	unauth := httptest.NewRecorder()
	handler.HandleAPI(unauth, httptest.NewRequest(http.MethodGet, "/api/worldmachine/replay", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out GET /api/worldmachine/replay = %d, want 401", unauth.Code)
	}

	// Authenticated owner forwards cleanly with verified X-Authenticated-User.
	req := httptest.NewRequest(http.MethodGet, "/api/worldmachine/replay", nil)
	req.Header.Set("X-Authenticated-User", "spoofed-attacker")
	req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWTWithEmail(priv, "owner-replay", "owner@example.com")})
	rec := httptest.NewRecorder()
	handler.HandleAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /api/worldmachine/replay = %d body=%s", rec.Code, rec.Body.String())
	}
	if gotPath != "/api/worldmachine/replay" || gotUser != "owner-replay" {
		t.Fatalf("upstream received path=%q user=%q, want /api/worldmachine/replay and owner-replay", gotPath, gotUser)
	}

	// Same proxy auth gate applies to /api/worldmachine/ci-schedule.
	unauthSched := httptest.NewRecorder()
	handler.HandleAPI(unauthSched, httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", nil))
	if unauthSched.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out POST /api/worldmachine/ci-schedule = %d, want 401", unauthSched.Code)
	}
	schedReq := httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", nil)
	schedReq.Header.Set("X-Authenticated-User", "spoofed-attacker")
	schedReq.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWTWithEmail(priv, "owner-replay", "owner@example.com")})
	schedRec := httptest.NewRecorder()
	handler.HandleAPI(schedRec, schedReq)
	if schedRec.Code != http.StatusOK {
		t.Fatalf("authenticated POST /api/worldmachine/ci-schedule = %d body=%s", schedRec.Code, schedRec.Body.String())
	}
	if gotPath != "/api/worldmachine/ci-schedule" || gotUser != "owner-replay" {
		t.Fatalf("upstream received path=%q user=%q, want /api/worldmachine/ci-schedule and owner-replay", gotPath, gotUser)
	}

	// Same proxy auth gate applies to GET /api/worldmachine/tree (K9 WM5).
	unauthTree := httptest.NewRecorder()
	handler.HandleAPI(unauthTree, httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil))
	if unauthTree.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out GET /api/worldmachine/tree = %d, want 401", unauthTree.Code)
	}
	treeReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
	treeReq.Header.Set("X-Authenticated-User", "spoofed-attacker")
	treeReq.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWTWithEmail(priv, "owner-replay", "owner@example.com")})
	treeRec := httptest.NewRecorder()
	handler.HandleAPI(treeRec, treeReq)
	if treeRec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /api/worldmachine/tree = %d body=%s", treeRec.Code, treeRec.Body.String())
	}
	if gotPath != "/api/worldmachine/tree" || gotUser != "owner-replay" {
		t.Fatalf("upstream received path=%q user=%q, want /api/worldmachine/tree and owner-replay", gotPath, gotUser)
	}
}
