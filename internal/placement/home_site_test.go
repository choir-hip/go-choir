package placement

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
)

// Failure list: which site is home lives in ONE place, the sites table.
//
//  1. Today's database (one home row, node-b) must start every process with
//     no configuration, and HomeSite(ctx) must say node-b.
//  2. A fresh database must have NO home row until a home vmctl seeds its own
//     id: EnsureSchema through the production constructor (the gateway, the
//     platform bootstrap) must not create one.
//  3. Two vmctls seeding at once with different ids must leave exactly one home
//     row, and the loser must be refused (ErrHomeMismatch), not retried.
//  4. The database itself must refuse a second row holding the home role (a
//     unique index), and adding the index to today's database must be safe,
//     repeatable and concurrent-safe.
//  5. HomeSite(ctx) with no home row is a typed error: nothing guesses. A home
//     that is draining is still home (the role, not admission). Once read it is
//     cached for the process.
//  6. AdoptHome must refuse: bad or equal ids; a `from` that is not the lone
//     home (even when `to` already holds home and `from` is a third site or
//     missing); a `to` that is missing or not active; any placement not
//     `removed` that names `from` as its site or target; any moving or
//     recovering placement or any stuck mark anywhere. `removed` rows must not
//     count. It must be quiet only for the exact pair already adopted (`from`
//     is the site that WAS home, `to` holds home) and an ERROR for reversed
//     arguments or a plain site that never was home. After it the old home's
//     seed is refused and the new one's accepted.
//  6b. A seed that fails must say what can actually succeed.
//  7. No production code outside a short list of files uses DefaultHomeSiteID.

func homeIDs(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT site_id, roles FROM sites ORDER BY site_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, roles string
		if err := rows.Scan(&id, &roles); err != nil {
			t.Fatal(err)
		}
		for _, r := range splitRoles(roles) {
			if r == RoleHome {
				out = append(out, id)
			}
		}
	}
	return out
}

func requireOneHome(t *testing.T, db *sql.DB, want string) {
	t.Helper()
	if h := homeIDs(t, db); len(h) != 1 || h[0] != want {
		t.Fatalf("home rows = %v, want [%s]", h, want)
	}
}

func enrollPlain(t *testing.T, db *sql.DB, id, state string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES (?, 'platform-server', 'site', ?, 1, now())`, id, state); err != nil {
		t.Fatal(err)
	}
}

// freshControl is a database with the schema and NO home row, as the gateway
// or corpusd leaves it.
func freshControl(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	db := dbxtest.Postgres(t)
	s := NewControlStore(db)
	if err := s.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db, s
}

func TestTodaysDatabaseStartsWithNoConfiguration(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	if err := NewStore(db).EnsureSchema(ctx); err != nil { // seeds node-b as it always did
		t.Fatal(err)
	}
	requireOneHome(t, db, "node-b")
	for i := 0; i < 2; i++ {
		c := NewControlStore(db)
		if err := c.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		if got, err := c.HomeSite(ctx); err != nil || got != "node-b" {
			t.Fatalf("HomeSite = %q, %v", got, err)
		}
		if err := c.SeedHome(ctx, "node-b"); err != nil {
			t.Fatalf("home vmctl on today's database: %v", err)
		}
	}
	requireOneHome(t, db, "node-b")
}

func TestAProductionStoreNeverCreatesAHomeRow(t *testing.T) {
	ctx := context.Background()
	db, s := freshControl(t)
	if h := homeIDs(t, db); len(h) != 0 {
		t.Fatalf("home rows = %v", h)
	}
	if _, err := s.HomeSite(ctx); !errors.Is(err, ErrNoHome) {
		t.Fatalf("HomeSite on a database with no home = %v", err)
	}
}

func TestAHomeVmctlSeedsItsOwnIDOnceAndTheLoserIsRefused(t *testing.T) {
	ctx := context.Background()
	db, s := freshControl(t)
	if err := s.SeedHome(ctx, "node-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedHome(ctx, "node-a"); err != nil {
		t.Fatalf("the same id again: %v", err)
	}
	requireOneHome(t, db, "node-a")
	err := NewControlStore(db).SeedHome(ctx, "node-b")
	if !errors.Is(err, ErrHomeMismatch) || !strings.Contains(err.Error(), "node-a") || !strings.Contains(err.Error(), "node-b") || !strings.Contains(err.Error(), "adopt-home") {
		t.Fatalf("a different id: %v", err)
	}
	requireOneHome(t, db, "node-a")
	if err := s.SeedHome(ctx, "Not A Site"); err == nil {
		t.Fatal("an invalid id was seeded")
	}
}

func TestASeedThatCannotSucceedSaysWhatCan(t *testing.T) {
	ctx := context.Background()
	db, s := freshControl(t)
	enrollPlain(t, db, "node-a", SiteActive) // a row that exists without the role, on a database with no home
	err := s.SeedHome(ctx, "node-a")
	if !errors.Is(err, ErrHomeMismatch) || strings.Contains(err.Error(), "adopt-home <old-home> node-a") || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("a row without the role, no home: %v", err)
	}
	if h := homeIDs(t, db); len(h) != 0 {
		t.Fatalf("a row was promoted: %v", h)
	}
}

func TestTwoSeedersWithDifferentIDsLeaveOneHome(t *testing.T) {
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		db, _ := freshControl(t)
		// The index is created by EnsureSchema while the seeders run, as when a
		// gateway starts beside two vmctls on a database from before the index.
		if _, err := db.Exec(`DROP INDEX sites_one_home`); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range []string{"node-a", "node-b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = NewControlStore(db).SeedHome(ctx, id)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := NewControlStore(db).EnsureSchema(ctx); err != nil {
				t.Error(err)
			}
		}()
		wg.Wait()
		if _, err := db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-z', 'x', 'home', 'active', 1, now())`); err == nil {
			t.Fatal("the index was not there after the race")
		}
		h := homeIDs(t, db)
		if len(h) != 1 {
			t.Fatalf("home rows = %v", h)
		}
		wins, losses := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				wins++
			case errors.Is(err, ErrHomeMismatch):
				losses++
			default:
				t.Fatalf("unexpected error %v", err)
			}
		}
		if wins != 1 || losses != 1 {
			t.Fatalf("wins=%d losses=%d errs=%v", wins, losses, errs)
		}
	}
}

func TestTheDatabaseRefusesASecondHomeRow(t *testing.T) {
	db := dbxtest.Postgres(t)
	if err := NewStore(db).EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	enrollPlain(t, db, "node-a", SiteActive)
	if _, err := db.Exec(`UPDATE sites SET roles = 'edge,home,site' WHERE site_id = 'node-a'`); err == nil {
		t.Fatal("a second row took the home role")
	}
	if _, err := db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-c', 'x', 'home', 'active', 1, now())`); err == nil {
		t.Fatal("a second home row was inserted")
	}
	// Roles that merely contain the letters are not home.
	if _, err := db.Exec(`UPDATE sites SET roles = 'homeless,site' WHERE site_id = 'node-a'`); err != nil {
		t.Fatalf("a role that only starts with home: %v", err)
	}
}

func TestTheIndexIsAddedToAnOlderDatabaseSafelyAndRepeatedly(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	if err := NewStore(db).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP INDEX sites_one_home`); err != nil { // the database as it is today
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := NewControlStore(db).EnsureSchema(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	enrollPlain(t, db, "node-a", SiteActive)
	if _, err := db.Exec(`UPDATE sites SET roles = 'home,site' WHERE site_id = 'node-a'`); err == nil {
		t.Fatal("the index was not recreated")
	}
	requireOneHome(t, db, "node-b")
}

func TestHomeSiteIsTypedWhenItCannotBeSaidAndCachedOnceRead(t *testing.T) {
	ctx := context.Background()
	db, s := freshControl(t)
	if _, err := s.HomeSite(ctx); !errors.Is(err, ErrNoHome) {
		t.Fatalf("no home: %v", err)
	}
	if err := s.SeedHome(ctx, "node-a"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.HomeSite(ctx); err != nil || got != "node-a" {
		t.Fatalf("HomeSite = %q %v", got, err)
	}
	// Home changes only with every service stopped: a store that has read it
	// keeps it for its life, a new one reads again.
	if _, err := db.Exec(`UPDATE sites SET roles = 'site' WHERE site_id = 'node-a'`); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.HomeSite(ctx); got != "node-a" {
		t.Fatalf("not cached: %q", got)
	}
	if _, err := NewControlStore(db).HomeSite(ctx); !errors.Is(err, ErrNoHome) {
		t.Fatalf("a new store: %v", err)
	}
	// A draining home is still home: the role is about who holds it, not about
	// whether it admits new placements.
	if _, err := db.Exec(`UPDATE sites SET roles = 'edge,home,site', state = 'draining' WHERE site_id = 'node-a'`); err != nil {
		t.Fatal(err)
	}
	if got, err := NewControlStore(db).HomeSite(ctx); err != nil || got != "node-a" {
		t.Fatalf("a draining home = %q %v", got, err)
	}
	var nilStore *Store
	if _, err := nilStore.HomeSite(ctx); err == nil {
		t.Fatal("a nil store said a home")
	}
}

func adoptWorld(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	db := dbxtest.Postgres(t)
	s := NewStore(db) // seeds node-b
	if err := s.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	enrollPlain(t, db, "node-a", SiteActive)
	enrollPlain(t, db, "node-d", SiteDraining)
	enrollPlain(t, db, "node-e", SiteActive)
	return db, s
}

func TestAdoptHomeRefusals(t *testing.T) {
	ctx := context.Background()
	db, s := adoptWorld(t)
	cases := map[string][2]string{
		"the same id":            {"node-b", "node-b"},
		"a bad from":             {"Node B", "node-a"},
		"a bad to":               {"node-b", "no de"},
		"from is a third site":   {"node-e", "node-a"},
		"from is missing":        {"node-z", "node-a"},
		"to is missing":          {"node-b", "node-z"},
		"to is not active":       {"node-b", "node-d"},
		"neither holds the role": {"node-a", "node-d"},
		"reversed arguments":     {"node-a", "node-b"},
	}
	for name, c := range cases {
		if _, err := s.AdoptHome(ctx, c[0], c[1]); err == nil {
			t.Fatalf("%s: adopted", name)
		}
	}
	requireOneHome(t, db, "node-b")
}

func TestAdoptHomeRefusesAHomeThatHoldsComputersOrWhileAnythingMoves(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]struct {
		sql     string
		mention string
	}{
		"placed on the old home":     {`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, updated_at) VALUES ('c1', 'node-b', 1, 'placed', '', '', now())`, "c1"},
		"moving to the old home":     {`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, updated_at) VALUES ('c2', 'node-e', 2, 'moving', 'node-b', 'move:x', now())`, "c2"},
		"moving elsewhere":           {`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, updated_at) VALUES ('c3', 'node-e', 2, 'moving', 'node-a', 'move:x', now())`, "c3"},
		"recovering elsewhere":       {`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, stuck, updated_at) VALUES ('c4', 'node-e', 2, 'recovering', '', 'r', 'abandoning@x', now())`, "c4"},
		"stuck mark on a placed row": {`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, stuck, updated_at) VALUES ('c5', 'node-e', 2, 'placed', '', 'r', 'failed@copy', now())`, "c5"},
	} {
		db, s := adoptWorld(t)
		if _, err := db.Exec(setup.sql); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, err := s.AdoptHome(ctx, "node-b", "node-a")
		if err == nil || !strings.Contains(err.Error(), setup.mention) {
			t.Fatalf("%s: %v", name, err)
		}
		requireOneHome(t, db, "node-b")
	}
}

func TestAdoptHomeIgnoresRemovedRowsAndPlacedRowsOnOtherSites(t *testing.T) {
	ctx := context.Background()
	db, s := adoptWorld(t)
	for _, q := range []string{
		`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, updated_at) VALUES ('c-gone', 'node-b', 3, 'removed', '', '', now())`,
		`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, updated_at) VALUES ('c-there', 'node-e', 1, 'placed', '', '', now())`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := s.AdoptHome(ctx, "node-b", "node-a"); err != nil || !res.Changed {
		t.Fatalf("adopt: %+v %v", res, err)
	}
}

func TestAdoptHomeMovesTheRolesIsQuietForTheExactPairAndFlipsWhoMayStart(t *testing.T) {
	ctx := context.Background()
	db, s := adoptWorld(t)
	res, err := s.AdoptHome(ctx, "node-b", "node-a")
	if err != nil || !res.Changed {
		t.Fatalf("adopt: %+v %v", res, err)
	}
	// The old home had no host key and no endpoint: the result says so.
	if res.FromHostKeyID != "" || res.FromEndpoint != "" {
		t.Fatalf("from = %+v", res)
	}
	requireOneHome(t, db, "node-a")
	a, _ := s.Site(ctx, "node-a")
	b, _ := s.Site(ctx, "node-b")
	if !a.HasRole(RoleHome) || !a.HasRole(RoleEdge) || !a.HasRole(RoleSite) {
		t.Fatalf("node-a = %v", a.Roles)
	}
	if b.HasRole(RoleHome) || b.HasRole(RoleEdge) || !b.HasRole(RoleSite) {
		t.Fatalf("node-b = %v", b.Roles)
	}
	if res, err := s.AdoptHome(ctx, "node-b", "node-a"); err != nil || res.Changed || !res.AlreadyDone {
		t.Fatalf("the exact pair again: %+v %v", res, err)
	}
	// A plain site that never was home, a missing site, the same id: all errors
	// that say nothing changed, never a quiet success.
	for _, c := range [][2]string{{"node-e", "node-a"}, {"node-d", "node-a"}, {"node-z", "node-a"}, {"node-a", "node-a"}} {
		if _, err := s.AdoptHome(ctx, c[0], c[1]); err == nil {
			t.Fatalf("AdoptHome(%s, %s) was accepted", c[0], c[1])
		}
	}
	requireOneHome(t, db, "node-a")
	if err := NewControlStore(db).SeedHome(ctx, "node-b"); !errors.Is(err, ErrHomeMismatch) {
		t.Fatalf("the old home's vmctl: %v", err)
	}
	if err := NewControlStore(db).SeedHome(ctx, "node-a"); err != nil {
		t.Fatalf("the new home's vmctl: %v", err)
	}
	requireOneHome(t, db, "node-a")
}

// 7. DefaultHomeSiteID is the seed default of VMCTL_SITE_ID, a test
// constructor's seed and nothing else. This checks uses of that name in
// production Go files against the list of files that are allowed to have it;
// it does not (and cannot) prove no other code writes the literal.
func TestDefaultHomeSiteIDIsUsedOnlyWhereItIsAllowed(t *testing.T) {
	allowed := map[string]bool{
		"internal/placement/store.go":      true, // the definition and the test constructor's seed
		"internal/vmctl/placement_gate.go": true, // VMCTL_SITE_ID's default
	}
	root := "../.."
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "vendor", "node_modules", ".lane", "mobile":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if strings.Contains(string(b), "DefaultHomeSiteID") && !allowed[filepath.ToSlash(rel)] {
			t.Errorf("%s uses DefaultHomeSiteID: which site is home is the database's to say (Store.HomeSite)", rel)
		}
		for _, banned := range []string{"placement.NewStore("} {
			if strings.Contains(string(b), banned) {
				t.Errorf("%s calls %s (a test constructor that seeds node-b)", rel, banned)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Failure list, round four:
//
//  R1. ONE rule: home is the lone holder of the home role whatever its state
//      EXCEPT `retired` (a site's removed state). A retired row is never home:
//      not HomeSite, not SeedHome's holder, not the unique index's business, and
//      AdoptHome refuses a retired `from` or `to`.
//  R2. joinRoles must never write `site,site`.
//  R3. An object named sites_one_home that is not a unique index is a loud
//      error, not a pass.
//  R4. AdoptHome must refuse (not hang) when placements are being written, and
//      its mark that the old home was home must survive an enrolment rewriting
//      the row's capacity, including a capacity of JSON `null`.

func TestARetiredSiteIsNeverHome(t *testing.T) {
	ctx := context.Background()
	db, s := adoptWorld(t) // node-b is home; node-a, node-e active, node-d draining
	if _, err := db.Exec(`UPDATE sites SET state = 'retired' WHERE site_id = 'node-b'`); err != nil {
		t.Fatal(err)
	}
	if _, err := NewControlStore(db).HomeSite(ctx); !errors.Is(err, ErrNoHome) {
		t.Fatalf("a retired holder is home: %v", err)
	}
	// The index leaves a retired row alone: another site may take the role, and
	// the seed treats a retired holder as no holder.
	if err := NewControlStore(db).SeedHome(ctx, "node-f"); err != nil {
		t.Fatalf("seed with only a retired holder: %v", err)
	}
	if got, err := NewControlStore(db).HomeSite(ctx); err != nil || got != "node-f" {
		t.Fatalf("home = %q %v", got, err)
	}
	// AdoptHome refuses a retired from or to.
	if _, err := db.Exec(`UPDATE sites SET state = 'retired' WHERE site_id = 'node-e'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdoptHome(ctx, "node-f", "node-e"); err == nil {
		t.Fatal("adopted onto a retired site")
	}
	if _, err := db.Exec(`UPDATE sites SET state = 'retired' WHERE site_id = 'node-f'`); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(db).AdoptHome(ctx, "node-f", "node-a"); err == nil {
		t.Fatal("adopted away from a retired home")
	}
}

func TestJoinRolesNeverRepeatsARole(t *testing.T) {
	if got := joinRoles([]string{"site", "site", "home", "edge", "home"}); got != "edge,home,site" {
		t.Fatalf("joinRoles = %q", got)
	}
	if got := joinRoles(nil); got != "" {
		t.Fatalf("joinRoles(nil) = %q", got)
	}
}

func TestAnObjectNamedLikeTheHomeIndexThatIsNotUniqueIsRefused(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	if err := NewControlStore(db).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP INDEX sites_one_home`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE INDEX sites_one_home ON sites (state)`); err != nil {
		t.Fatal(err)
	}
	err := NewControlStore(db).EnsureSchema(ctx)
	if err == nil || !strings.Contains(err.Error(), "sites_one_home") || !strings.Contains(err.Error(), "unique") {
		t.Fatalf("a non-unique sites_one_home passed: %v", err)
	}
}

func TestAdoptHomeRefusesWhilePlacementsAreBeingWritten(t *testing.T) {
	ctx := context.Background()
	db, s := adoptWorld(t)
	old := adoptLockTimeout
	adoptLockTimeout = 200 * time.Millisecond
	t.Cleanup(func() { adoptLockTimeout = old })
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`LOCK TABLE placements IN ROW EXCLUSIVE MODE`); err != nil { // a mover writing
		t.Fatal(err)
	}
	_, err = s.AdoptHome(ctx, "node-b", "node-a")
	if err == nil || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "stop every service") {
		t.Fatalf("a busy placements table: %v", err)
	}
	requireOneHome(t, db, "node-b")
}

func TestTheFormerHomeMarkSurvivesAnEnrolmentRewritingCapacity(t *testing.T) {
	ctx := context.Background()
	db, s := adoptWorld(t)
	if _, err := db.Exec(`UPDATE sites SET capacity = 'null' WHERE site_id = 'node-b'`); err != nil {
		t.Fatal(err)
	}
	if res, err := s.AdoptHome(ctx, "node-b", "node-a"); err != nil || !res.Changed {
		t.Fatalf("a capacity of null: %+v %v", res, err)
	}
	for _, c := range []string{`{"guest_pools":["10.66.1.0/24"]}`, `null`, `not json at all`} {
		if _, err := db.Exec(`UPDATE sites SET capacity = ? WHERE site_id = 'node-b'`, c); err != nil {
			t.Fatal(err)
		}
		if res, err := s.AdoptHome(ctx, "node-b", "node-a"); err != nil || !res.AlreadyDone {
			t.Fatalf("after capacity %q: %+v %v", c, res, err)
		}
	}
}
