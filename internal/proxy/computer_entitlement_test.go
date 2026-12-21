package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// K21 O1 failure list, written before the gate: (a) a free account's request
// creates no computer, (b) it is answered 403 cloud_computer_not_entitled,
// (c) an entitled or existing-computer account resolves as before, (d) an
// unreadable entitlement refuses (503) and never creates, (e) the platform's
// own computer is not gated.

// failingEntitlements is an auth store whose entitlement read fails.
type failingEntitlements struct{ *auth.Store }

func (failingEntitlements) ComputerEntitled(string) (bool, error) {
	return false, errors.New("auth db unreadable")
}

// countingEnv is the vmctl proxy env with a counter in front of the real vmctl,
// so a test sees exactly how many creating resolves reached it.
func countingEnv(t *testing.T) (*Handler, *auth.Store, func(string) string, *atomic.Int64) {
	t.Helper()
	handler, priv, _, vmctlServer := testVMctlProxyEnv(t)
	dbStore, err := auth.OpenStore(t.TempDir() + "/auth.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })
	handler.SetAPIKeyValidator(dbStore)
	target, _ := url.Parse(vmctlServer.URL)
	var resolves atomic.Int64
	rp := httputil.NewSingleHostReverseProxy(target)
	counter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/vmctl/resolve" {
			resolves.Add(1)
		}
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(counter.Close)
	handler.vmctlClient = vmctl.NewClient(counter.URL)
	return handler, dbStore, func(userID string) string { return issueTestAccessJWT(priv, userID) }, &resolves
}

func bootstrap(h *Handler, jwt string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/shell/bootstrap", nil)
	req.AddCookie(&http.Cookie{Name: "choir_access", Value: jwt})
	rec := httptest.NewRecorder()
	h.HandleAPI(rec, req)
	return rec
}

func TestFreeAccountIsRefusedAComputerAndNoneIsCreated(t *testing.T) {
	h, store, jwt, resolves := countingEnv(t)
	if _, err := store.CreateUser("free-user", "free@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetComputerEntitlement("free-user", false, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		rec := bootstrap(h, jwt("free-user"))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("free account request %d = %d %s, want 403", i, rec.Code, rec.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["code"] != "cloud_computer_not_entitled" {
			t.Fatalf("body = %s, want code cloud_computer_not_entitled", rec.Body.String())
		}
	}
	if n := resolves.Load(); n != 0 {
		t.Fatalf("a free account reached vmctl resolve %d times, want 0", n)
	}
	if own, err := h.vmctlClient.LookupDesktopContext(context.Background(), "free-user", vmctl.PrimaryDesktopID); err != nil || own != nil {
		t.Fatalf("a computer exists for a free account: %+v %v", own, err)
	}
}

func TestEntitledAccountStillGetsItsComputer(t *testing.T) {
	h, store, jwt, resolves := countingEnv(t)
	// CreateUser is what the server makes itself and what every account that
	// existed before the column is: entitled.
	if _, err := store.CreateUser("old-user", "old@example.com"); err != nil {
		t.Fatal(err)
	}
	if rec := bootstrap(h, jwt("old-user")); rec.Code != http.StatusOK {
		t.Fatalf("entitled account = %d %s", rec.Code, rec.Body.String())
	}
	if resolves.Load() == 0 {
		t.Fatal("an entitled account's computer was not resolved")
	}
	// A free account an operator entitles gets one.
	if _, err := store.CreateUser("granted-user", "granted@example.com"); err != nil {
		t.Fatal(err)
	}
	_ = store.SetComputerEntitlement("granted-user", false, "")
	if rec := bootstrap(h, jwt("granted-user")); rec.Code != http.StatusForbidden {
		t.Fatalf("before the grant = %d", rec.Code)
	}
	if err := store.SetComputerEntitlement("granted-user", true, auth.EntitlementSourceOperator); err != nil {
		t.Fatal(err)
	}
	if rec := bootstrap(h, jwt("granted-user")); rec.Code != http.StatusOK {
		t.Fatalf("after the grant = %d %s", rec.Code, rec.Body.String())
	}
}

// Revoking never takes a computer that exists, and neither does an unreadable
// entitlement: only creation is gated.
func TestAnExistingComputerIsServedWhateverTheEntitlement(t *testing.T) {
	h, store, jwt, _ := countingEnv(t)
	if _, err := store.CreateUser("owner-user", "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if rec := bootstrap(h, jwt("owner-user")); rec.Code != http.StatusOK {
		t.Fatalf("create while entitled = %d %s", rec.Code, rec.Body.String())
	}
	if err := store.SetComputerEntitlement("owner-user", false, ""); err != nil {
		t.Fatal(err)
	}
	h.routeCacheMu.Lock()
	h.routeCache = nil
	h.routeCacheMu.Unlock()
	if rec := bootstrap(h, jwt("owner-user")); rec.Code != http.StatusOK {
		t.Fatalf("existing computer after revoke = %d %s", rec.Code, rec.Body.String())
	}
	h.SetAPIKeyValidator(failingEntitlements{store})
	h.routeCacheMu.Lock()
	h.routeCache = nil
	h.routeCacheMu.Unlock()
	if rec := bootstrap(h, jwt("owner-user")); rec.Code != http.StatusOK {
		t.Fatalf("existing computer with an unreadable entitlement = %d %s", rec.Code, rec.Body.String())
	}
}

func TestUnreadableEntitlementRefusesCreationAndCreatesNothing(t *testing.T) {
	h, store, jwt, resolves := countingEnv(t)
	if _, err := store.CreateUser("new-user", "new@example.com"); err != nil {
		t.Fatal(err)
	}
	h.SetAPIKeyValidator(failingEntitlements{store})
	rec := bootstrap(h, jwt("new-user"))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "computer_entitlement_unavailable") {
		t.Fatalf("unreadable entitlement = %d %s, want 503 computer_entitlement_unavailable", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("an unreadable refusal carries no Retry-After")
	}
	if n := resolves.Load(); n != 0 {
		t.Fatalf("unreadable entitlement reached vmctl resolve %d times, want 0", n)
	}
}

func TestThePlatformComputerIsNotGated(t *testing.T) {
	h, store, _, _ := countingEnv(t)
	h.SetAPIKeyValidator(failingEntitlements{store})
	if err := h.admitComputerCreation(context.Background(), vmctl.UniversalWirePlatformOwnerID, vmctl.UniversalWirePlatformDesktopID); err != nil {
		t.Fatalf("the platform computer was gated: %v", err)
	}
	if err := h.admitComputerCreation(context.Background(), "someone", vmctl.PrimaryDesktopID); computerNotEntitledFromError(err) == nil {
		t.Fatalf("an unreadable account was admitted: %v", err)
	}
}

// A free account's owner-wide key polling /api/compute/status is told it has
// no cloud computer and starts nothing.
func TestOwnerWideKeyStatusOnAFreeAccountStartsNoComputer(t *testing.T) {
	h, store, _, resolves := countingEnv(t)
	if _, err := store.CreateUser("free-key-user", "freekey@example.com"); err != nil {
		t.Fatal(err)
	}
	_ = store.SetComputerEntitlement("free-key-user", false, "")
	_, secret, err := store.CreateAPIKey(t.Context(), "free-key-user", "free", []string{"read:runtime"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/compute/status", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		h.HandleAPI(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "cloud_computer_not_entitled") || !strings.Contains(rec.Body.String(), "not_entitled") {
			t.Fatalf("poll %d = %d %s", i, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "being created") {
			t.Fatalf("a free account was told its computer is being created: %s", rec.Body.String())
		}
	}
	time.Sleep(100 * time.Millisecond)
	if n := resolves.Load(); n != 0 {
		t.Fatalf("status polls on a free account reached vmctl resolve %d times", n)
	}
}
