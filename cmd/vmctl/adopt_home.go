package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// parseAdoptHomeArgs is `vmctl adopt-home <from> <to>`: two different site ids.
func parseAdoptHomeArgs(args []string) (from, to string, err error) {
	if len(args) != 2 {
		return "", "", errors.New("usage: vmctl adopt-home <from-site> <to-site>")
	}
	from, to = strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
	if !placement.ValidSiteID(from) || !placement.ValidSiteID(to) {
		return "", "", fmt.Errorf("adopt-home: %q and %q must both be site ids", from, to)
	}
	if from == to {
		return "", "", fmt.Errorf("adopt-home: %s is both the old and the new home", from)
	}
	return from, to, nil
}

// runAdoptHome moves the home and edge roles in the sites table from one site
// to another, in one transaction, in the control database named by
// CHOIR_PG_CONTROL_DSN (placement.Store.AdoptHome). It changes nothing else, and
// it cannot know whether the services are stopped: stop every control service
// on both hosts first. It prints what it did and the steps that remain.
func runAdoptHome(args []string, stdout, stderr io.Writer) int {
	from, to, err := parseAdoptHomeArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "vmctl:", err)
		return 2
	}
	dsn := strings.TrimSpace(os.Getenv("CHOIR_PG_CONTROL_DSN"))
	if dsn == "" {
		fmt.Fprintln(stderr, "vmctl: adopt-home: CHOIR_PG_CONTROL_DSN is not set")
		return 2
	}
	dsn, err = dbcred.ApplyPGDSN(dsn)
	if err != nil {
		fmt.Fprintln(stderr, "vmctl: adopt-home: database credential:", err)
		return 1
	}
	db, err := dbx.OpenPostgres(dsn, dbx.PGOptions{MaxOpenConns: 2, MaxIdleConns: 1})
	if err != nil {
		fmt.Fprintln(stderr, "vmctl: adopt-home: open the control database:", err)
		return 1
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return adoptHome(ctx, placement.NewControlStore(db), from, to, stdout, stderr)
}

// adoptHome runs the act and says truthfully what happened on each path.
func adoptHome(ctx context.Context, store *placement.Store, from, to string, stdout, stderr io.Writer) int {
	res, err := store.AdoptHome(ctx, from, to)
	if err != nil {
		fmt.Fprintf(stderr, "vmctl: adopt-home: NOT changed: %v\n", err)
		return 1
	}
	if res.AlreadyDone {
		fmt.Fprintf(stdout, "vmctl: adopt-home: already done: %s holds home and %s is the site it was adopted from; nothing written\n", to, from)
		return 0
	}
	fmt.Fprintf(stdout, "vmctl: adopt-home: done: %s is home (home, site, edge); %s keeps the site role only\n", to, from)
	if res.FromHostKeyID == "" || res.FromEndpoint == "" {
		fmt.Fprintf(stdout, "vmctl: adopt-home: note: the old home's row (%s) has no host key id or no endpoint, as a home's row never had: enrol it as a site (POST /internal/vmctl/sites) before any computer is placed on or moved to it\n", from)
	}
	fmt.Fprintf(stdout, "vmctl: adopt-home: note: its checks (no computer on %s, nothing moving) were a snapshot of the database; the contract is that every service is stopped, and a service started since could have changed what they saw.\n", from)
	fmt.Fprintf(stdout, "vmctl: adopt-home: remaining steps, none of which this command does:\n")
	fmt.Fprintf(stdout, "  1. the hosts' configurations must be swapped: the host of %s runs vmctl with VMCTL_ROLE=home and VMCTL_SITE_ID=%s (with the control database); the host of %s runs it with VMCTL_ROLE=site and VMCTL_SITE_ID=%s;\n", to, to, from, from)
	fmt.Fprintf(stdout, "  2. a vmctl started in the home role on %s will now REFUSE to start, because the database names %s as home;\n", from, to)
	fmt.Fprintf(stdout, "  3. a proxy takes its own site from vmctl's placements snapshot unless PROXY_SITE_ID is set: a host that sets it must name its own site (%s's host unset or %s, %s's host %s);\n", to, to, from, from)
	fmt.Fprintf(stdout, "  4. the edge role moved with home. Nothing in the code reads the edge role today (only the home role is read), so no step depends on it;\n")
	fmt.Fprintf(stdout, "  5. then start the services on both hosts.\n")
	return 0
}
