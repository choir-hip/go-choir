package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

func TestIsComputerSurfacePathSplitsControlPlane(t *testing.T) {
	for _, path := range []string{"/api/texture", "/auth/login", "/health", "/provider/x", "/internal/vmctl/lookup"} {
		if isComputerSurfacePath(path) {
			t.Fatalf("%s must stay control-plane", path)
		}
	}
	for _, path := range []string{"/", "/index.html", "/assets/app.js", "/desktop"} {
		if !isComputerSurfacePath(path) {
			t.Fatalf("%s must be computer surface", path)
		}
	}
}

func TestComputerSurfaceSelectsGuestBytesAfterResolve(t *testing.T) {
	var guestHits atomic.Int32
	guestA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestHits.Add(1)
		if r.URL.Path == "/assets/app.js" {
			_, _ = w.Write([]byte("asset-a"))
			return
		}
		_, _ = w.Write([]byte("ui-a"))
	}))
	defer guestA.Close()
	guestB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestHits.Add(1)
		_, _ = w.Write([]byte("ui-b"))
	}))
	defer guestB.Close()

	ownership := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/vmctl/resolve" {
			t.Fatalf("unexpected vmctl path %s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var req struct {
			UserID    string `json:"user_id"`
			DesktopID string `json:"desktop_id"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		url := guestA.URL
		computerID := "computer-a"
		switch req.UserID {
		case "owner-a":
		case "owner-b":
			url = guestB.URL
			computerID = "computer-b"
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id": computerID, "desktop_id": "primary", "user_id": req.UserID,
			"state": "active", "computer_url": url,
		})
	}))
	defer ownership.Close()

	shellDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(shellDir, "index.html"), []byte("platform-shell"), 0o644); err != nil {
		t.Fatal(err)
	}

	handler, privateKey, _, authStore := testProxyEnvWithAuthStore(t)
	// The owners are accounts: the free-tier gate reads their entitlement
	// (CreateUser is entitled), so the fake vmctl sees only the resolve.
	for _, id := range []string{"owner-a", "owner-b"} {
		if _, err := authStore.CreateUser(id, id+"@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	handler.cfg.PlatformShellRoot = shellDir
	handler.vmctlClient = vmctl.NewClient(ownership.URL)

	unsigned := httptest.NewRequest(http.MethodGet, "/", nil)
	unsignedRec := httptest.NewRecorder()
	handler.HandleComputerSurface(unsignedRec, unsigned)
	if unsignedRec.Code != http.StatusOK || !strings.Contains(unsignedRec.Body.String(), "platform-shell") {
		t.Fatalf("unsigned surface status=%d body=%s", unsignedRec.Code, unsignedRec.Body.String())
	}
	if guestHits.Load() != 0 {
		t.Fatalf("unsigned surface hit guest %d times", guestHits.Load())
	}

	reqA := httptest.NewRequest(http.MethodGet, "/", nil)
	reqA.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(privateKey, "owner-a")})
	recA := httptest.NewRecorder()
	handler.HandleComputerSurface(recA, reqA)
	if recA.Code != http.StatusOK || recA.Body.String() != "ui-a" {
		t.Fatalf("computer-a surface status=%d body=%s", recA.Code, recA.Body.String())
	}

	reqAsset := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	reqAsset.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(privateKey, "owner-a")})
	recAsset := httptest.NewRecorder()
	handler.HandleComputerSurface(recAsset, reqAsset)
	if recAsset.Code != http.StatusOK || recAsset.Body.String() != "asset-a" {
		t.Fatalf("computer-a asset status=%d body=%s", recAsset.Code, recAsset.Body.String())
	}

	reqB := httptest.NewRequest(http.MethodGet, "/", nil)
	reqB.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(privateKey, "owner-b")})
	recB := httptest.NewRecorder()
	handler.HandleComputerSurface(recB, reqB)
	if recB.Code != http.StatusOK || recB.Body.String() != "ui-b" {
		t.Fatalf("computer-b surface status=%d body=%s", recB.Code, recB.Body.String())
	}
	if recA.Body.String() == recB.Body.String() {
		t.Fatal("two computers served the same UI")
	}
}

func TestPlatformShellRefusesMissingHashedAssetWithoutHTMLFallback(t *testing.T) {
	shellDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(shellDir, "index.html"), []byte("<html>platform-shell</html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	handler, _, _, _ := testProxyEnvWithAuthStore(t)
	handler.cfg.PlatformShellRoot = shellDir

	// Missing asset must return 404 with no-store, NEVER index.html
	missingAsset := httptest.NewRecorder()
	handler.HandleComputerSurface(missingAsset, httptest.NewRequest(http.MethodGet, "/assets/SettingsApp-DtEB7MbW.css", nil))
	if missingAsset.Code != http.StatusNotFound {
		t.Fatalf("missing platform shell asset status=%d want 404", missingAsset.Code)
	}
	if strings.Contains(missingAsset.Body.String(), "<html>platform-shell</html>") {
		t.Fatalf("missing asset fell back to HTML: %s", missingAsset.Body.String())
	}
	if missingAsset.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing asset cache header = %q want no-store", missingAsset.Header().Get("Cache-Control"))
	}
}

func TestComputerSurfaceServesRootExact3WithoutDialingGuestAndEnforcesAPIKeyScope(t *testing.T) {
	var guestHits, vmctlHits atomic.Int32
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestHits.Add(1)
		_, _ = w.Write([]byte("guest-svelte"))
	}))
	defer guest.Close()
	ownership := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vmctlHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id": "computer-a", "desktop_id": "primary", "user_id": "owner-a",
			"state": "active", "computer_url": guest.URL,
		})
	}))
	defer ownership.Close()

	base := t.TempDir()
	shellDir := filepath.Join(base, "frontend-current")
	writeFile(t, filepath.Join(shellDir, "index.html"), "platform-shell")
	exact3Dir := filepath.Join(base, "exact3-current")
	writeFile(t, filepath.Join(exact3Dir, "index.html"), `<!doctype html><base href="/">exact3-root-index`)
	writeFile(t, filepath.Join(exact3Dir, "shell.html"), `<!doctype html><base href="/">exact3-root-shell`)
	writeFile(t, filepath.Join(exact3Dir, "routes.json"), `{"base":"/","files":{"assets/app.1234567890ab.js":"assets/app.1234567890ab.js"}}`)
	writeFile(t, filepath.Join(exact3Dir, "assets", "app.1234567890ab.js"), "exact3-js")

	handler, privateKey, _, authStore := testProxyEnvWithAuthStore(t)
	if _, err := authStore.CreateUser("owner-a", "owner-a@example.com"); err != nil {
		t.Fatal(err)
	}
	handler.cfg.PlatformShellRoot = shellDir
	handler.cfg.Exact3WebRoot = exact3Dir
	handler.vmctlClient = vmctl.NewClient(ownership.URL)

	// Signed-out GET / serves Exact 3 root index without dialing vmctl/guest.
	recOut := httptest.NewRecorder()
	handler.HandleComputerSurface(recOut, httptest.NewRequest(http.MethodGet, "/", nil))
	if recOut.Code != http.StatusOK || !strings.Contains(recOut.Body.String(), "exact3-root-index") {
		t.Fatalf("signed-out /: status=%d body=%q", recOut.Code, recOut.Body.String())
	}

	// Signed-in (JWT cookie) GET /, /paper, and /assets/<hashed> serve Exact 3 root without dialing vmctl/guest.
	cookie := &http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(privateKey, "owner-a")}
	for target, want := range map[string]string{
		"/":                        "exact3-root-index",
		"/paper":                   "exact3-root-shell",
		"/assets/app.1234567890ab.js": "exact3-js",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.HandleComputerSurface(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("signed-in %s: status=%d body=%q", target, rec.Code, rec.Body.String())
		}
	}
	if guestHits.Load() != 0 || vmctlHits.Load() != 0 {
		t.Fatalf("root Exact 3 dialed guest=%d vmctl=%d, want 0", guestHits.Load(), vmctlHits.Load())
	}

	// Podcast-scoped API key MUST still receive 403 on / and /assets/* even when root Exact 3 is active.
	handler.SetAPIKeyValidator(scopedKeys{scopes: podcastOnly})
	for _, target := range []string{"/", "/paper", "/assets/app.1234567890ab.js"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"test-secret")
		rec := httptest.NewRecorder()
		handler.HandleComputerSurface(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("podcast key %s: status=%d body=%q want 403", target, rec.Code, rec.Body.String())
		}
	}
	if guestHits.Load() != 0 || vmctlHits.Load() != 0 {
		t.Fatalf("podcast key dialed guest=%d vmctl=%d, want 0", guestHits.Load(), vmctlHits.Load())
	}

	// Legacy /exact3/ build falls through cleanly to PlatformShellRoot (signed-out) and guest VM (signed-in).
	writeFile(t, filepath.Join(exact3Dir, "routes.json"), `{"base":"/exact3/","files":{"assets/app.1234567890ab.js":"assets/app.1234567890ab.js"}}`)
	recLegacyOut := httptest.NewRecorder()
	handler.HandleComputerSurface(recLegacyOut, httptest.NewRequest(http.MethodGet, "/", nil))
	if recLegacyOut.Code != http.StatusOK || recLegacyOut.Body.String() != "platform-shell" {
		t.Fatalf("legacy signed-out /: status=%d body=%q", recLegacyOut.Code, recLegacyOut.Body.String())
	}
	reqLegacyIn := httptest.NewRequest(http.MethodGet, "/", nil)
	reqLegacyIn.AddCookie(cookie)
	recLegacyIn := httptest.NewRecorder()
	handler.HandleComputerSurface(recLegacyIn, reqLegacyIn)
	if recLegacyIn.Code != http.StatusOK || recLegacyIn.Body.String() != "guest-svelte" || guestHits.Load() != 1 {
		t.Fatalf("legacy signed-in /: status=%d body=%q guestHits=%d", recLegacyIn.Code, recLegacyIn.Body.String(), guestHits.Load())
	}
}
