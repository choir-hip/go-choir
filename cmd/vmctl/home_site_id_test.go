package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Failure list:
//  1. A home vmctl that is not the database's home is permanent: the start-up
//     retry returns it at once instead of retrying behind a down health.
//  2. adopt-home takes exactly two valid, different site ids.
//  3. adopt-home says truthfully what it did on each path: refused (NOT
//     changed), done (with the remaining steps, the role swap, and what the old
//     home's row lacks), and nothing written.

func TestAHomeMismatchIsNotRetried(t *testing.T) {
	calls := 0
	p := retryPolicy{AttemptTimeout: time.Second, Initial: time.Second, Max: time.Second, Sleep: func(context.Context, time.Duration) bool {
		t.Fatal("slept after a home mismatch")
		return false
	}}
	err := retryWithBackoff(context.Background(), p, "placements", func(context.Context) error {
		calls++
		return fmt.Errorf("initialize: %w", placement.ErrHomeMismatch)
	})
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestAdoptHomeArguments(t *testing.T) {
	for _, bad := range [][]string{nil, {"node-b"}, {"node-b", "node-a", "x"}, {"node-b", "node-b"}, {"Node B", "node-a"}} {
		if _, _, err := parseAdoptHomeArgs(bad); err == nil {
			t.Fatalf("%v was accepted", bad)
		}
	}
	from, to, err := parseAdoptHomeArgs([]string{" node-b", "node-a "})
	if err != nil || from != "node-b" || to != "node-a" {
		t.Fatalf("%q %q %v", from, to, err)
	}
}

func TestAdoptHomeSaysWhatItDidOnEachPath(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	s := placement.NewStore(db)
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a', 'platform-server', 'site', 'active', 1, now())`); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := adoptHome(ctx, s, "node-z", "node-a", &out, &errb); code != 1 || !strings.Contains(errb.String(), "NOT changed") {
		t.Fatalf("a refusal: %d %q %q", code, out.String(), errb.String())
	}
	// Reversed arguments (node-a never was home) are an error, not a quiet success.
	out.Reset()
	errb.Reset()
	if code := adoptHome(ctx, s, "node-a", "node-b", &out, &errb); code != 1 || !strings.Contains(errb.String(), "never was") || !strings.Contains(errb.String(), "nothing changed") {
		t.Fatalf("reversed: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := adoptHome(ctx, s, "node-b", "node-a", &out, &errb); code != 0 {
		t.Fatalf("done: %d %q", code, errb.String())
	}
	for _, want := range []string{"node-a is home", "enrol", "VMCTL_ROLE=home", "VMCTL_ROLE=site", "REFUSE to start", "PROXY_SITE_ID", "edge role"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the report lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if code := adoptHome(ctx, placement.NewControlStore(db), "node-b", "node-a", &out, &errb); code != 0 || !strings.Contains(out.String(), "already done: node-a holds home") {
		t.Fatalf("again: %d %q", code, out.String())
	}
}

// Failure list, round four: a home host started as a site must be refused.
//  S1. A site-role vmctl with the control database configured, whose own site id
//      is the database's home, refuses to start, naming the id and what to do.
//  S2. One whose id is not home starts.
//  S3. One that cannot read the database (outage, timeout, no home row) starts,
//      and says so.

func homeStore(t *testing.T, home string) (*sql.DB, *placement.Store) {
	t.Helper()
	db := dbxtest.Postgres(t)
	if err := placement.NewControlStore(db).EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := placement.NewControlStore(db).SeedHome(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	return db, placement.NewControlStore(db)
}

func TestASiteRoleVmctlOnTheDatabasesHomeIsRefused(t *testing.T) {
	_, store := homeStore(t, "node-a")
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	err := siteRoleHomeCheck(context.Background(), store, "node-a", logf)
	for _, want := range []string{"node-a", "VMCTL_ROLE=home", "adopt-home"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("the home host started as a site: %v (want %q)", err, want)
		}
	}
}

func TestASiteRoleVmctlThatIsNotHomeStarts(t *testing.T) {
	_, store := homeStore(t, "node-b")
	if err := siteRoleHomeCheck(context.Background(), store, "node-a", func(string, ...any) {}); err != nil {
		t.Fatalf("a real site was refused: %v", err)
	}
}

func TestASiteRoleVmctlThatCannotReadTheDatabaseStartsAndSaysSo(t *testing.T) {
	db, store := homeStore(t, "node-a")
	_ = db.Close() // an outage
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	if err := siteRoleHomeCheck(context.Background(), store, "node-a", logf); err != nil {
		t.Fatalf("an outage refused a site: %v", err)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "could not read") {
		t.Fatalf("logs = %q", logs)
	}
	// No home row at all is the same: nothing to refuse on.
	_, empty := func() (*sql.DB, *placement.Store) {
		db := dbxtest.Postgres(t)
		s := placement.NewControlStore(db)
		if err := s.EnsureSchema(context.Background()); err != nil {
			t.Fatal(err)
		}
		return db, s
	}()
	if err := siteRoleHomeCheck(context.Background(), empty, "node-a", logf); err != nil {
		t.Fatalf("no home row refused a site: %v", err)
	}
}
