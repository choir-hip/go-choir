package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/yusefmosiah/go-choir/internal/auth"
)

// runComputerEntitlement is `auth computer-entitlement`, the operator's way to
// give an account a cloud computer (docs/definitions/choir-free-tier-and-onboarding-2026-12-21.md,
// station O1). A public sign-up is the free tier and gets no computer; until
// in-app purchase exists, a cloud computer is invite-only and this is the
// invite.
//
//	auth computer-entitlement status -db <auth.db> -email <address>
//	auth computer-entitlement grant  -db <auth.db> -email <address> [-source operator|invited]
//	auth computer-entitlement revoke -db <auth.db> -email <address>
//
// grant asks the host's room first (the same AUTH_ROOM_* settings the service
// runs with) and refuses when the room cannot be read or has no place: a
// computer is what takes disk. revoke returns the account to the free tier and
// touches no computer that exists. Output names the account by its id, never
// its address. Exit 0 done; 1 refused; 2 usage or read error.
func runComputerEntitlement(args []string, out io.Writer, admit func(dbPath string) error) int {
	if len(args) == 0 || (args[0] != "status" && args[0] != "grant" && args[0] != "revoke") {
		fmt.Fprintln(out, "usage: auth computer-entitlement status|grant|revoke -db <auth.db> -email <address> [-source operator|invited]")
		return 2
	}
	fs := flag.NewFlagSet("computer-entitlement "+args[0], flag.ContinueOnError)
	fs.SetOutput(out)
	dbPath := fs.String("db", "", "the auth.db of the running service")
	email := fs.String("email", "", "the account's address")
	source := fs.String("source", auth.EntitlementSourceOperator, "why the account is entitled: operator or invited")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *dbPath == "" || *email == "" {
		fmt.Fprintln(out, "-db and -email are required")
		return 2
	}
	store, err := auth.OpenStore(*dbPath)
	if err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	defer func() { _ = store.Close() }()
	user, err := store.GetUserByEmail(*email)
	if errors.Is(err, sql.ErrNoRows) {
		fmt.Fprintln(out, "refused: no account has that address")
		return 1
	}
	if err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	switch args[0] {
	case "status":
		fmt.Fprintf(out, "user=%s computer_entitled=%t source=%s\n", user.ID, user.ComputerEntitled, user.ComputerEntitlementSource)
		return 0
	case "grant":
		if *source != auth.EntitlementSourceOperator && *source != auth.EntitlementSourceInvited {
			fmt.Fprintln(out, "refused: -source must be operator or invited")
			return 1
		}
		if !user.ComputerEntitled {
			if err := admit(*dbPath); err != nil {
				fmt.Fprintf(out, "refused: the host has no room for another computer, or its room cannot be read: %v\n", err)
				return 1
			}
		}
		if err := store.SetComputerEntitlement(user.ID, true, *source); err != nil {
			fmt.Fprintln(out, err)
			return 2
		}
		fmt.Fprintf(out, "user=%s computer_entitled=true source=%s\n", user.ID, *source)
		return 0
	default: // revoke
		if err := store.SetComputerEntitlement(user.ID, false, ""); err != nil {
			fmt.Fprintln(out, err)
			return 2
		}
		fmt.Fprintf(out, "user=%s computer_entitled=false source=%s (a computer that exists is untouched)\n", user.ID, auth.EntitlementSourceFree)
		return 0
	}
}
