package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
)

// `auth computer-entitlement`: grant asks the host's room first, names the
// account by id and never by address, and changes no computer.
func entitlementFixture(t *testing.T, entitled bool) (dbPath string) {
	t.Helper()
	dbPath = filepath.Join(t.TempDir(), "auth.db")
	store, err := auth.OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.CreateUser("ent-user", "ent-user@example.com"); err != nil {
		t.Fatal(err)
	}
	if !entitled {
		if err := store.SetComputerEntitlement("ent-user", false, ""); err != nil {
			t.Fatal(err)
		}
	}
	return dbPath
}

func entitledNow(t *testing.T, dbPath string) bool {
	t.Helper()
	store, err := auth.OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ok, err := store.ComputerEntitled("ent-user")
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestEntitlementGrantNeedsRoomAndNamesNoAddress(t *testing.T) {
	db := entitlementFixture(t, false)
	var out bytes.Buffer
	args := []string{"grant", "-db", db, "-email", "ent-user@example.com"}

	closed := func(string) error { return errors.New("the host's room cannot be read") }
	if code := runComputerEntitlement(args, &out, closed); code != 1 || entitledNow(t, db) {
		t.Fatalf("a grant with no readable room = %d, entitled=%t: %s", code, entitledNow(t, db), out.String())
	}
	out.Reset()
	if code := runComputerEntitlement(args, &out, func(string) error { return nil }); code != 0 || !entitledNow(t, db) {
		t.Fatalf("a grant with room = %d, entitled=%t: %s", code, entitledNow(t, db), out.String())
	}
	if strings.Contains(out.String(), "example.com") {
		t.Fatalf("the grant printed an address: %s", out.String())
	}
	out.Reset()
	if code := runComputerEntitlement([]string{"revoke", "-db", db, "-email", "ent-user@example.com"}, &out, closed); code != 0 || entitledNow(t, db) {
		t.Fatalf("revoke = %d, entitled=%t: %s", code, entitledNow(t, db), out.String())
	}
}

func TestEntitlementRefusesBadInput(t *testing.T) {
	db := entitlementFixture(t, false)
	ok := func(string) error { return nil }
	for name, args := range map[string][]string{
		"unknown address": {"grant", "-db", db, "-email", "nobody@example.com"},
		"bad source":      {"grant", "-db", db, "-email", "ent-user@example.com", "-source", "free"},
	} {
		var out bytes.Buffer
		if code := runComputerEntitlement(args, &out, ok); code != 1 || entitledNow(t, db) {
			t.Fatalf("%s = %d entitled=%t: %s", name, code, entitledNow(t, db), out.String())
		}
	}
	var out bytes.Buffer
	if code := runComputerEntitlement([]string{"grant"}, &out, ok); code != 2 {
		t.Fatalf("no flags = %d", code)
	}
}
