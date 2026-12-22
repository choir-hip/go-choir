package vmctl

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Failure list: which site is home is the sites table's to say; no process is
// told.
//
//  1. Today's database (home node-b) with no configuration: the home vmctl
//     starts (InitPlacements) and everything behaves as before.
//  2. A fresh database: the home vmctl seeds ITS OWN site id once; a home vmctl
//     whose site id is not the database's home refuses with ErrHomeMismatch
//     naming both ids and `adopt-home`.
//  3. A site controller is built with any non-empty id and is told nothing
//     about home.
//  4. The mover's restart and refresh in place, its guest bind, its release of
//     the source's address before the hold, and the watcher use the home the
//     database names (node-a here) with no other input, and refuse to act when
//     the database names none.
//  5. The placements snapshot says which site is home.
//  6. The home host controller's log label is the database's home.

func TestInitPlacementsOnTodaysDatabaseNeedsNoConfiguration(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	if err := placement.NewStore(db).EnsureSchema(ctx); err != nil { // node-b is home, as in production
		t.Fatal(err)
	}
	store, err := InitPlacements(ctx, NewOwnershipRegistry("http://127.0.0.1:8085"), db, "")
	if err != nil {
		t.Fatal(err)
	}
	if home, err := store.HomeSite(ctx); err != nil || home != "node-b" {
		t.Fatalf("home = %q %v", home, err)
	}
}

func TestInitPlacementsSeedsItsOwnIDOnAFreshDatabaseAndRefusesAnotherSite(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	reg := NewOwnershipRegistry("http://127.0.0.1:8085")
	store, err := InitPlacements(ctx, reg, db, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	if home, err := store.HomeSite(ctx); err != nil || home != "node-a" {
		t.Fatalf("home = %q %v", home, err)
	}
	reg2 := NewOwnershipRegistry("http://127.0.0.1:8085")
	_, err = InitPlacements(ctx, reg2, db, "node-b")
	for _, want := range []string{"node-a", "node-b", "adopt-home"} {
		if !errors.Is(err, placement.ErrHomeMismatch) || !strings.Contains(err.Error(), want) {
			t.Fatalf("a home vmctl on another site: %v (want %s)", err, want)
		}
	}
	if reg2.placementGateHandle() != nil {
		t.Fatal("a gate was installed for a refused home")
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sites`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sites = %d %v", n, err)
	}
}

func TestASiteControllerIsToldNothingAboutHome(t *testing.T) {
	for _, id := range []string{"node-a", "node-b", "site-x"} {
		if _, err := NewSiteController(SiteConfig{SiteID: id, StateDir: t.TempDir()}); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := NewSiteController(SiteConfig{SiteID: "", StateDir: t.TempDir()}); err == nil {
		t.Fatal("a site with no id was built")
	}
}

// makeHome moves the home role to id in a move world's database by hand, as
// the world after an adoption looks, and gives the mover a store that reads it.
func makeHome(t *testing.T, db *sql.DB, id string) *placement.Store {
	t.Helper()
	for _, q := range []string{`UPDATE sites SET roles = 'site' WHERE roles LIKE '%home%'`, `UPDATE sites SET roles = 'edge,home,site' WHERE site_id = '` + id + `'`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return placement.NewControlStore(db)
}

var errNoEndpoint = errors.New("no endpoint in this test")

// A mover whose home is node-a because the database says so; the computer's
// row says node-b, which is a site.
func homeAMover(t *testing.T) (*moveWorld, *Mover) {
	w := newMoveWorld(t)
	m := w.newMover()
	m.Store = makeHome(t, w.db, "node-a")
	m.Endpoints = func(_ context.Context, id string) (MoveEndpoint, error) {
		return nil, fmt.Errorf("%w: %s", errNoEndpoint, id)
	}
	return w, m
}

func TestTheMoversInPlaceActsUseTheDatabasesHome(t *testing.T) {
	ctx := context.Background()
	w, m := homeAMover(t)
	if _, err := m.RestartInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, errNoEndpoint) || !strings.Contains(err.Error(), "node-b") {
		t.Fatalf("restart on node-b with home node-a = %v, want the endpoint error for node-b", err)
	}
	if _, err := m.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, errNoEndpoint) || !strings.Contains(err.Error(), "node-b") {
		t.Fatalf("refresh on node-b with home node-a = %v, want the endpoint error for node-b", err)
	}
	if _, err := w.db.ExecContext(ctx, `UPDATE placements SET site_id = 'node-a' WHERE computer_id = $1`, testComputer); err != nil {
		t.Fatal(err)
	}
	m.Store = placement.NewControlStore(w.db)
	if _, err := m.RestartInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("restart on home = %v", err)
	}
	if _, err := m.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("refresh on home = %v", err)
	}
}

func TestTheMoverRefusesToActWhenTheDatabaseNamesNoHome(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	if _, err := w.db.ExecContext(ctx, `UPDATE sites SET roles = 'site'`); err != nil {
		t.Fatal(err)
	}
	m := w.newMover()
	m.Store = placement.NewControlStore(w.db)
	if _, err := m.RestartInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, placement.ErrNoHome) {
		t.Fatalf("restart with no home = %v", err)
	}
	if got := actsOf((&SiteWatcher{Mover: m}).Tick(ctx)); got != "" {
		t.Fatalf("the watcher acted with no home: %q", got)
	}
}

type statusFails struct{ MoveEndpoint }

func (statusFails) Status(context.Context, MoveComputer, int64) (EndpointStatus, error) {
	return EndpointStatus{}, errors.New("status asked")
}

func TestTheMoversGuestBindUsesTheDatabasesHome(t *testing.T) {
	ctx := context.Background()
	w, m := homeAMover(t)
	r := &moveRun{m: m, c: w.comp, rc: MoveReceipt{Source: "node-b", Target: "node-a"}, dst: statusFails{}, src: statusFails{}}
	if note, err := r.bindGuest(ctx, w.row()); err != nil || !strings.HasPrefix(note, "home") {
		t.Fatalf("a target that is home binds nothing: %q %v", note, err)
	}
	r.rc.Target = "node-b"
	if _, err := r.bindGuest(ctx, w.row()); err == nil || !strings.Contains(err.Error(), "status") {
		t.Fatalf("node-b is a site when the database's home is node-a, and binds: %v", err)
	}
	w2 := newMoveWorld(t) // today's database: node-b is home
	d := &moveRun{m: w2.newMover(), c: w2.comp, rc: MoveReceipt{Target: "node-b"}}
	if note, err := d.bindGuest(ctx, w2.row()); err != nil || !strings.HasPrefix(note, "home") {
		t.Fatalf("today's home: %q %v", note, err)
	}
}

func TestTheWatcherWatchesNodeBAndLeavesTheDatabasesHomeAlone(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	asked := map[string]int{}
	m := w.newMover()
	m.Store = makeHome(t, w.db, "node-a")
	m.Endpoints = func(_ context.Context, id string) (MoveEndpoint, error) {
		asked[id]++
		return nil, errors.New("no endpoint in this test")
	}
	sw := &SiteWatcher{Mover: m}
	sw.Tick(ctx) // the row is on node-b, a site now
	if asked["node-b"] == 0 {
		t.Fatalf("a row on node-b was not watched with home node-a: %v", asked)
	}
	if _, err := w.db.ExecContext(ctx, `UPDATE placements SET site_id = 'node-a' WHERE computer_id = $1`, testComputer); err != nil {
		t.Fatal(err)
	}
	asked = map[string]int{}
	sw.Tick(ctx)
	if len(asked) != 0 {
		t.Fatalf("a row on the database's home was watched: %v", asked)
	}
}

// guestBoundProbe is the source endpoint of a move that says, at the moment the
// hold begins, whether the computer's guest address on the source site is still
// bound.
type guestBoundProbe struct {
	MoveEndpoint
	store *placement.Store
	addr  string
	bound *bool
}

func (p guestBoundProbe) QuiesceAndHold(ctx context.Context, c MoveComputer, e, moveEpoch int64, allowBusy bool) (ImageInfo, error) {
	_, err := p.store.SiteGuestAt(ctx, "node-b", p.addr)
	*p.bound = err == nil
	return p.MoveEndpoint.QuiesceAndHold(ctx, c, e, moveEpoch, allowBusy)
}

// A move whose source is node-b is a move OFF A SITE when the database's home
// is node-a: the guest address on the source is released before the hold. On
// today's database (home node-b) it is a move off home and nothing is released.
func TestAMoveFromNodeBReleasesTheSourceGuestWhenTheDatabasesHomeIsNodeA(t *testing.T) {
	for _, c := range []struct {
		home        string
		wantBoundAt bool
	}{{"node-a", false}, {"node-b", true}} {
		w := newMoveWorld(t)
		w.mover.Store = makeHome(t, w.db, c.home)
		ctx := context.Background()
		const addr = "10.66.0.9"
		if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-b", Address: addr, ComputerID: testComputer, Epoch: w.row().Epoch, UserID: "owner-1", DesktopID: "primary", VMID: testVM}); err != nil {
			t.Fatalf("home %s: %v", c.home, err)
		}
		var bound bool
		w.wrapped["node-b"] = guestBoundProbe{MoveEndpoint: w.home, store: w.store, addr: addr, bound: &bound}
		if _, err := w.move(); err != nil {
			t.Fatalf("home %s: %v", c.home, err)
		}
		if bound != c.wantBoundAt {
			t.Fatalf("home %s: the source guest was bound at the hold = %v, want %v", c.home, bound, c.wantBoundAt)
		}
	}
}

// The snapshot's `site_id` is the id of the home vmctl that serves it (a site's
// vmctl has no placements route), which is how the proxy knows home. Nothing
// else on the wire names it.
func TestThePlacementsSnapshotCarriesOnlyTheServingVmctlsSiteID(t *testing.T) {
	_, h := placementRoutesFixture(t) // SetPlacements(store, "node-b")
	w := httptest.NewRecorder()
	h.HandlePlacements(w, internalReq(http.MethodGet, "/internal/vmctl/placements", ""))
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil || w.Code != 200 {
		t.Fatalf("%d %v %s", w.Code, err, w.Body)
	}
	var id string
	_ = json.Unmarshal(raw["site_id"], &id)
	if id != "node-b" {
		t.Fatalf("site_id = %q", id)
	}
	if _, ok := raw["home_site_id"]; ok {
		t.Fatal("the snapshot carries a field old proxies and old vmctls do not know")
	}
	// A draining home still serves its placements: it is still home.
	f2, h2 := placementRoutesFixture(t)
	if _, err := f2.db.Exec(`UPDATE sites SET state = 'draining' WHERE site_id = 'node-b'`); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h2.HandlePlacements(w, internalReq(http.MethodGet, "/internal/vmctl/placements", ""))
	if w.Code != 200 {
		t.Fatalf("a draining home: %d %s", w.Code, w.Body)
	}
}

func TestTheHomeHostControllerCanBeRelabelled(t *testing.T) {
	f := newPlacementFixture(t)
	hc, err := NewHomeHostController(f.reg, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if hc.siteLabel() != "home" {
		t.Fatalf("default label = %q", hc.siteLabel())
	}
	hc.SetLabel("node-a")
	if hc.siteLabel() != "node-a" {
		t.Fatalf("label = %q", hc.siteLabel())
	}
}

// A tick that cannot read home's id neither acts nor forgets: the down-counts a
// watcher has built survive the error and the tick after it acts on them.
func TestTheWatcherKeepsItsCountsAcrossATickThatCannotReadHome(t *testing.T) {
	ctx := context.Background()
	w, sw := watchWorld(t)
	w.siteH.die(testVM)
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("first tick = %q", got)
	}
	if _, err := w.db.ExecContext(ctx, `UPDATE sites SET roles = 'site'`); err != nil {
		t.Fatal(err)
	}
	good := sw.Mover.Store
	sw.Mover.Store = placement.NewControlStore(w.db)
	boots := w.siteH.bootCount()
	for i := 0; i < 2; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" {
			t.Fatalf("a tick with no home acted: %q", got)
		}
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("a computer was booted with no home")
	}
	if _, err := w.db.ExecContext(ctx, `UPDATE sites SET roles = 'edge,home,site' WHERE site_id = 'node-b'`); err != nil {
		t.Fatal(err)
	}
	sw.Mover.Store = good
	if got := actsOf(sw.Tick(ctx)); !strings.Contains(got, "restarted") {
		t.Fatalf("the sighting was forgotten across the error: %q", got)
	}
}

// The real handler says the store's home, not the id it was constructed with:
// after an adoption (home node-a) a handler built with the old id (node-b)
// still emits node-a, so a regression to a compile-time or constructor default
// fails here.
func TestThePlacementsHandlerEmitsTheStoresHomeAfterAnAdoption(t *testing.T) {
	ctx := context.Background()
	f := newPlacementFixture(t) // node-b is home, no computers placed
	if _, err := f.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a', 'platform-server', 'site', 'active', 1, now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.AdoptHome(ctx, "node-b", "node-a"); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(f.reg)
	h.SetPlacements(placement.NewControlStore(f.db), "node-b") // the id this process was started with
	w := httptest.NewRecorder()
	h.HandlePlacements(w, internalReq(http.MethodGet, "/internal/vmctl/placements", ""))
	var snap PlacementSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil || w.Code != 200 {
		t.Fatalf("%d %v %s", w.Code, err, w.Body)
	}
	if snap.SiteID != "node-a" {
		t.Fatalf("site_id = %q, want the store's home node-a", snap.SiteID)
	}
}
