package auth

// K21 O1 failure list, written before the code (computer_entitlement.go):
//
//	E1 a pre-existing account loses its computer entitlement in the migration
//	E2 a public sign-up is entitled, or its tier is not reported
//	E3 a bad source or a missing user changes a row
//	E4 a server-made account (CreateUser) is not entitled
//	E5 the migration is not idempotent

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestMigrationGrandfathersEveryExistingAccountAndRepeats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.db")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("old-1", "old1@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("old-2", "old2@example.com"); err != nil {
		t.Fatal(err)
	}
	// Put the database back to how it was before the columns existed.
	for _, q := range []string{`ALTER TABLE users DROP COLUMN computer_entitled`, `ALTER TABLE users DROP COLUMN computer_entitlement_source`} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = s.Close()

	for pass := 0; pass < 3; pass++ { // E5: opening again is a no-op
		s, err = OpenStore(path)
		if err != nil {
			t.Fatalf("open %d: %v", pass, err)
		}
		for _, id := range []string{"old-1", "old-2"} {
			u, err := s.GetUserByID(id)
			if err != nil {
				t.Fatal(err)
			}
			if !u.ComputerEntitled || u.ComputerEntitlementSource != EntitlementSourceGrandfathered {
				t.Fatalf("E1: pass %d: %s entitled=%t source=%q, want grandfathered", pass, id, u.ComputerEntitled, u.ComputerEntitlementSource)
			}
		}
		_ = s.Close()
	}
}

func TestServerMadeAccountIsEntitled(t *testing.T) { // E4
	h, _ := testHandlerEnv(t)
	u, err := h.store.CreateUser("server-made", "server-made@example.com")
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.store.GetUserByID(u.ID)
	if err != nil || !got.ComputerEntitled {
		t.Fatalf("a server-made account is not entitled: %+v %v", got, err)
	}
	if ok, err := h.store.ComputerEntitled(u.ID); err != nil || !ok {
		t.Fatalf("ComputerEntitled = %t %v", ok, err)
	}
}

func TestFreeSignUpIsReportedFreeOnSessionAndWhoami(t *testing.T) { // E2
	h := appEnv(t)
	created := decodeMap(t, createAccount(t, h, "free-listener@example.com", newSoftPasskey(t), testOrigin))
	secret, _ := created["api_key"].(string)
	user, err := h.store.GetUserByEmail("free-listener@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if user.ComputerEntitled || user.ComputerEntitlementSource != EntitlementSourceFree {
		t.Fatalf("sign-up is entitled=%t source=%q", user.ComputerEntitled, user.ComputerEntitlementSource)
	}
	if info := h.browserUserInfo(user); info.ComputerEntitled {
		t.Fatal("/auth/session would report a free account entitled")
	}
	rec := httptest.NewRecorder()
	h.HandleWhoami(rec, bearerReq(http.MethodGet, "/auth/whoami", nil, secret))
	if rec.Code != http.StatusOK {
		t.Fatalf("whoami = %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec)["computer_entitled"]; got != false {
		t.Fatalf("whoami computer_entitled = %v, want false: %s", got, rec.Body.String())
	}

	// An operator entitles it; whoami follows, nothing else changes.
	if err := h.store.SetComputerEntitlement(user.ID, true, EntitlementSourceInvited); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.HandleWhoami(rec, bearerReq(http.MethodGet, "/auth/whoami", nil, secret))
	if got := decodeMap(t, rec)["computer_entitled"]; got != true {
		t.Fatalf("whoami after a grant = %v: %s", got, rec.Body.String())
	}
}

func TestEntitlementWritesAreChecked(t *testing.T) { // E3
	h, _ := testHandlerEnv(t)
	if _, err := h.store.CreateUser("grantee", "grantee@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetComputerEntitlement("grantee", false, ""); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetComputerEntitlement("grantee", true, "free"); !errors.Is(err, ErrBadEntitlementSource) {
		t.Fatalf("a grant with source free = %v", err)
	}
	if err := h.store.SetComputerEntitlement("grantee", true, ""); !errors.Is(err, ErrBadEntitlementSource) {
		t.Fatalf("a grant with no source = %v", err)
	}
	if ok, _ := h.store.ComputerEntitled("grantee"); ok {
		t.Fatal("a refused grant entitled the account")
	}
	if err := h.store.SetComputerEntitlement("nobody", true, EntitlementSourceOperator); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a grant to a missing user = %v", err)
	}
	if _, err := h.store.ComputerEntitled("nobody"); err == nil {
		t.Fatal("a missing user read as an answer, not an error (the proxy must fail closed)")
	}
	if err := h.store.SetComputerEntitlement("grantee", true, EntitlementSourceOperator); err != nil {
		t.Fatal(err)
	}
	if u, _ := h.store.GetUserByID("grantee"); !u.ComputerEntitled || u.ComputerEntitlementSource != EntitlementSourceOperator {
		t.Fatalf("grant: %+v", u)
	}
	if err := h.store.SetComputerEntitlement("grantee", false, "operator"); err != nil {
		t.Fatal(err)
	}
	if u, _ := h.store.GetUserByID("grantee"); u.ComputerEntitled || u.ComputerEntitlementSource != EntitlementSourceFree {
		t.Fatalf("revoke: %+v", u)
	}
}
