package vmctl

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Failure list (S5a1 placer, written before the code), all against
// FakeServiceStore and FakeServiceEndpoint.
//
//  1. Every catalog entry is ensured at the site it names: a new one at epoch
//     1; a second Apply, and a hundred, never bump an existing placed row.
//  2. A catalog that moves a placed service to another site is refused with
//     site_change_refused (reported, row unchanged, nothing sent); the other
//     entries are placed.
//  3. An entry that left the catalog is tombstoned (never deleted) and one
//     service_stop is sent to its site at the row's epoch; a second Apply
//     tombstones nothing and sends nothing (the floor is held).
//  4. A removal whose stop failed is retried by the next Apply (the tombstone
//     sweep), and a tombstone whose site holds no floor is stopped.
//  5. A re-add at the tombstone's site revives at epoch+1; at another site it
//     is site_change_refused.
//  6. Tombstones are never started or restarted: no start or restart call is
//     ever sent for a removed row, nor on any later Apply.
//  7. A reading that is not authoritative (unset, absent, unreadable, corrupt,
//     unavailable) yields no action: no ensure, no removal, no call.
//  8. A bad row never causes a removal: its name is protected; a bad row whose
//     name cannot be read protects every placed service for this pass.
//  9. A store that cannot list services removes nothing.
// 10. A site home cannot reach: the row is still tombstoned, the failed stop is
//     reported, and the next Apply retries it.
// 11. The placer sends only stop and status, never a start or a restart.

type placerRig struct {
	store *FakeServiceStore
	sites map[string]*FakeServiceEndpoint
	p     *ServicePlacer
	logs  []string
}

func newPlacerRig(sites ...string) *placerRig {
	r := &placerRig{store: NewFakeServiceStore(), sites: map[string]*FakeServiceEndpoint{}}
	for _, id := range sites {
		cfg := ServiceCaseSite()
		cfg.ID = id
		r.sites[id] = NewFakeServiceEndpoint(cfg)
	}
	r.p = &ServicePlacer{
		Store: r.store,
		Endpoints: func(id string) (ServiceEndpoint, error) {
			if e, ok := r.sites[id]; ok {
				return e, nil
			}
			return nil, errors.New("no such site " + id)
		},
		Logf: func(f string, a ...any) { r.logs = append(r.logs, f) },
	}
	return r
}

func entry(name, site string) sc.CatalogEntry {
	return sc.CatalogEntry{Name: name, Image: caseImageProbe, Site: site, VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085, Persistence: "cache", Desired: "running"}
}

func okReading(entries ...sc.CatalogEntry) ServiceCatalogReading {
	return ServiceCatalogReading{Status: CatalogOK, Entries: entries}
}

func (r *placerRig) row(t *testing.T, name string) placement.Placement {
	t.Helper()
	rows, _ := r.store.ListServices(context.Background(), true)
	for _, p := range rows {
		if p.ComputerID == "service:"+name {
			return p
		}
	}
	t.Fatalf("no row for %s", name)
	return placement.Placement{}
}

func callsWith(e *FakeServiceEndpoint, prefix string) int {
	n := 0
	for _, c := range e.Calls() {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestPlacerEnsuresAtTheNamedSiteAndNeverBumps(t *testing.T) {
	r := newPlacerRig("node-a", "node-b")
	ctx := context.Background()
	rep := r.p.Apply(ctx, okReading(entry("probe", "node-a"), entry("second", "node-b")))
	if len(rep.Placed) != 2 || !rep.Placed[0].Created || !rep.Placed[1].Created {
		t.Fatalf("%+v", rep)
	}
	if p := r.row(t, "probe"); p.SiteID != "node-a" || p.Epoch != 1 || p.State != placement.StatePlaced {
		t.Fatalf("%+v", p)
	}
	if p := r.row(t, "second"); p.SiteID != "node-b" || p.Epoch != 1 {
		t.Fatalf("%+v", p)
	}
	for i := 0; i < 100; i++ {
		rep = r.p.Apply(ctx, okReading(entry("probe", "node-a"), entry("second", "node-b")))
		if rep.Placed[0].Created || rep.Placed[0].Placement.Epoch != 1 {
			t.Fatalf("reload %d bumped: %+v", i, rep.Placed[0])
		}
	}
	if r.row(t, "probe").Epoch != 1 || r.row(t, "second").Epoch != 1 {
		t.Fatal("a reload bumped an epoch")
	}
	for _, e := range r.sites {
		if len(e.Calls()) != 0 {
			t.Fatalf("placing sends nothing to a site (the supervisor does): %v", e.Calls())
		}
	}
}

func TestPlacerRefusesASiteChangeAndPlacesTheRest(t *testing.T) {
	r := newPlacerRig("node-a", "node-b")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	rep := r.p.Apply(ctx, okReading(entry("probe", "node-b"), entry("other", "node-b")))
	if len(rep.Refused) != 1 || rep.Refused[0].Name != "probe" || sc.CodeOf(rep.Refused[0].Err) != sc.CodeSiteChangeRefused {
		t.Fatalf("%+v", rep.Refused)
	}
	if len(rep.Placed) != 1 || rep.Placed[0].Entry.Name != "other" {
		t.Fatalf("%+v", rep.Placed)
	}
	if p := r.row(t, "probe"); p.SiteID != "node-a" || p.State != placement.StatePlaced || p.Epoch != 1 {
		t.Fatalf("the row moved: %+v", p)
	}
	if len(rep.Removed) != 0 {
		t.Fatalf("a refused site change is not a removal: %+v", rep.Removed)
	}
}

func TestPlacerRemovalStopsOnceAndTombstones(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	a := r.sites["node-a"]
	r.p.Apply(ctx, okReading(entry("probe", "node-a"), entry("second", "node-a")))
	if err := a.Start(ctx, 1, sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	rep := r.p.Apply(ctx, okReading(entry("second", "node-a")))
	if len(rep.Removed) != 1 || rep.Removed[0].Name != "probe" || !rep.Removed[0].Tombstoned || !rep.Removed[0].Stopped {
		t.Fatalf("%+v", rep.Removed)
	}
	if p := r.row(t, "probe"); p.State != placement.StateRemoved || p.Epoch != 1 {
		t.Fatalf("the row must be a tombstone at its epoch, not deleted: %+v", p)
	}
	st, err := a.Status(ctx, "service:probe", 1)
	if err != nil || st.Running || st.StoppedAt != 1 {
		t.Fatalf("the site must be stopped with a floor: %+v %v", st, err)
	}
	before := callsWith(a, "stop")
	rep = r.p.Apply(ctx, okReading(entry("second", "node-a")))
	if len(rep.Removed) != 0 || callsWith(a, "stop") != before {
		t.Fatalf("a second apply must do nothing: %+v stops %d->%d", rep.Removed, before, callsWith(a, "stop"))
	}
}

// failingStop wraps an endpoint whose Stop fails until healed.
type failingStop struct {
	ServiceEndpoint
	fail bool
}

func (f *failingStop) Stop(ctx context.Context, id string, e int64) error {
	if f.fail {
		return errors.New("tunnel down")
	}
	return f.ServiceEndpoint.Stop(ctx, id, e)
}

func TestPlacerRetriesAFailedRemovalStopAtTheNextApply(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	a := r.sites["node-a"]
	flaky := &failingStop{ServiceEndpoint: a, fail: true}
	r.p.Endpoints = func(string) (ServiceEndpoint, error) { return flaky, nil }
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if err := a.Start(ctx, 1, sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	rep := r.p.Apply(ctx, okReading())
	if len(rep.Removed) != 1 || !rep.Removed[0].Tombstoned || rep.Removed[0].Stopped || rep.Removed[0].StopErr == nil {
		t.Fatalf("%+v", rep.Removed)
	}
	if st, _ := a.Status(ctx, "service:probe", 1); !st.Running {
		t.Fatal("the service must still run: the stop failed")
	}
	// The next start of vmctl: the tombstone is found, the site still runs it.
	flaky.fail = false
	rep = r.p.Apply(ctx, okReading())
	if len(rep.Swept) != 1 || rep.Swept[0].Name != "probe" || !rep.Swept[0].Stopped {
		t.Fatalf("%+v", rep)
	}
	if st, _ := a.Status(ctx, "service:probe", 1); st.Running || st.StoppedAt != 1 {
		t.Fatalf("%+v", st)
	}
	// Held now: a further apply sends no stop.
	n := callsWith(a, "stop")
	r.p.Apply(ctx, okReading())
	if callsWith(a, "stop") != n {
		t.Fatal("a held floor must not be stopped again")
	}
}

func TestPlacerReAddRevivesAtTheSameSiteOnly(t *testing.T) {
	r := newPlacerRig("node-a", "node-b")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	r.p.Apply(ctx, okReading())
	rep := r.p.Apply(ctx, okReading(entry("probe", "node-b")))
	if len(rep.Refused) != 1 || sc.CodeOf(rep.Refused[0].Err) != sc.CodeSiteChangeRefused {
		t.Fatalf("a re-add at another site: %+v", rep)
	}
	if r.row(t, "probe").State != placement.StateRemoved {
		t.Fatal("the tombstone must stay")
	}
	rep = r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if len(rep.Placed) != 1 || !rep.Placed[0].Created || rep.Placed[0].Placement.Epoch != 2 || rep.Placed[0].Placement.State != placement.StatePlaced {
		t.Fatalf("%+v", rep.Placed)
	}
}

func TestPlacerNeverStartsOrRestarts(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	r.p.Apply(ctx, okReading())
	r.p.Apply(ctx, okReading())
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	r.p.Apply(ctx, okReading())
	for _, c := range r.sites["node-a"].Calls() {
		if strings.HasPrefix(c, "start") || strings.HasPrefix(c, "restart") {
			t.Fatalf("the placer sent %q", c)
		}
	}
}

func TestPlacerActsOnNothingButAnAuthoritativeReading(t *testing.T) {
	for _, status := range []string{CatalogUnset, CatalogAbsent, CatalogUnreadable, CatalogCorrupt, CatalogUnavailable} {
		r := newPlacerRig("node-a")
		ctx := context.Background()
		r.p.Apply(ctx, okReading(entry("probe", "node-a")))
		reading := ServiceCatalogReading{Status: status, Err: errors.New("x"), Entries: []sc.CatalogEntry{entry("ghost", "node-a")}}
		rep := r.p.Apply(ctx, reading)
		if len(rep.Placed)+len(rep.Removed)+len(rep.Refused)+len(rep.Swept) != 0 || rep.Note == "" {
			t.Fatalf("%s: %+v", status, rep)
		}
		rows, _ := r.store.ListServices(ctx, true)
		if len(rows) != 1 || rows[0].State != placement.StatePlaced || rows[0].ComputerID != "service:probe" {
			t.Fatalf("%s: rows changed: %+v", status, rows)
		}
		if len(r.sites["node-a"].Calls()) != 0 {
			t.Fatalf("%s: a call was sent: %v", status, r.sites["node-a"].Calls())
		}
	}
}

func TestPlacerABadRowNeverRemovesAService(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a"), entry("second", "node-a")))
	// probe's row is bad now (a typo): skipped, its name known; second is gone on purpose.
	reading := ServiceCatalogReading{Status: CatalogOK, Skipped: []sc.CatalogSkip{{Index: 0, Name: "probe", Code: sc.CodeInvalidLaunch}}}
	rep := r.p.Apply(ctx, reading)
	if len(rep.Removed) != 1 || rep.Removed[0].Name != "second" {
		t.Fatalf("%+v", rep.Removed)
	}
	if r.row(t, "probe").State != placement.StatePlaced {
		t.Fatal("a bad row removed its service")
	}
	// A bad row whose name cannot be read: no removal at all this pass.
	r2 := newPlacerRig("node-a")
	r2.p.Apply(ctx, okReading(entry("probe", "node-a")))
	rep = r2.p.Apply(ctx, ServiceCatalogReading{Status: CatalogOK, Skipped: []sc.CatalogSkip{{Index: 0, Name: "", Code: sc.CodeInvalidLaunch}}})
	if len(rep.Removed) != 0 || r2.row(t, "probe").State != placement.StatePlaced || !strings.Contains(rep.Note, "name") {
		t.Fatalf("%+v", rep)
	}
}

type brokenList struct{ ServiceStore }

func (brokenList) ListServices(context.Context, bool) ([]placement.Placement, error) {
	return nil, errors.New("db down")
}

func TestPlacerAStoreThatCannotListRemovesNothing(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	r.p.Store = brokenList{r.store}
	rep := r.p.Apply(ctx, okReading())
	if len(rep.Removed) != 0 || rep.Note == "" || len(r.sites["node-a"].Calls()) != 0 {
		t.Fatalf("%+v", rep)
	}
	if r.row(t, "probe").State != placement.StatePlaced {
		t.Fatal("removed on a failed list")
	}
}

func TestPlacerAnUnreachableSiteStillTombstonesAndIsRetried(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	reach := false
	good := r.p.Endpoints
	r.p.Endpoints = func(id string) (ServiceEndpoint, error) {
		if !reach {
			return nil, errors.New("site has no endpoint")
		}
		return good(id)
	}
	rep := r.p.Apply(ctx, okReading())
	if len(rep.Removed) != 1 || !rep.Removed[0].Tombstoned || rep.Removed[0].Stopped || rep.Removed[0].StopErr == nil {
		t.Fatalf("%+v", rep.Removed)
	}
	reach = true
	rep = r.p.Apply(ctx, okReading())
	if len(rep.Swept) != 1 || !rep.Swept[0].Stopped {
		t.Fatalf("the next apply must stop it: %+v", rep)
	}
}

// S5a2 review 2 changed this: a re-add is an explicit start, so it does not
// inherit the crash count of the copy that was removed (a tombstone alone keeps it).
func TestPlacerAReAddDoesNotInheritTheCrashCount(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if _, err := r.store.RecordServiceRestart(ctx, "probe", time.Now(), time.Hour, 3); err != nil {
		t.Fatal(err)
	}
	r.p.Apply(ctx, okReading())
	if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
		t.Fatalf("a tombstone keeps the count: %+v", st)
	}
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 || st.HeldAt != nil {
		t.Fatalf("a re-add must not inherit the count: %+v", st)
	}
}

// Stopped then running is remove then re-add (`desired: "stopped"` is refused):
// the stop leaves a floor at the row's epoch and the revived row's epoch is
// above it, so a start at the new epoch passes.
func TestPlacerStoppedThenRunningIsRemoveThenReAdd(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	a := r.sites["node-a"]
	l := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if err := a.Start(ctx, 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	r.p.Apply(ctx, okReading())
	if st, _ := a.Status(ctx, "service:probe", 1); st.Running || st.StoppedAt != 1 {
		t.Fatalf("%+v", st)
	}
	rep := r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if len(rep.Placed) != 1 || rep.Placed[0].Placement.Epoch != 2 {
		t.Fatalf("%+v", rep.Placed)
	}
	if err := a.Start(ctx, 2, sc.ServiceStartSpec{Launch: l, BootEpoch: 2}); err != nil {
		t.Fatalf("the start at the revived epoch must pass: %v", err)
	}
}

// Review round 1 (blocking). Each of these failed before the placer was fixed.

// stoppedFailsOnce sets up a probe that runs on node-a and was removed from the
// catalog while its stop failed: a tombstone at epoch 1 whose site holds no floor.
func tombstoneWithFailedStop(t *testing.T, sites ...string) (*placerRig, *failingStop) {
	t.Helper()
	r := newPlacerRig(append([]string{"node-a"}, sites...)...)
	ctx := context.Background()
	a := r.sites["node-a"]
	flaky := &failingStop{ServiceEndpoint: a, fail: true}
	good := r.p.Endpoints
	r.p.Endpoints = func(id string) (ServiceEndpoint, error) {
		if id == "node-a" {
			return flaky, nil
		}
		return good(id)
	}
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	if err := a.Start(ctx, 1, sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	rep := r.p.Apply(ctx, okReading())
	if len(rep.Removed) != 1 || rep.Removed[0].Stopped {
		t.Fatalf("setup: %+v", rep.Removed)
	}
	return r, flaky
}

func requireStoppedAfter(t *testing.T, r *placerRig, flaky *failingStop, reading ServiceCatalogReading) {
	t.Helper()
	ctx := context.Background()
	if st, _ := r.sites["node-a"].Status(ctx, "service:probe", 1); !st.Running {
		t.Fatal("setup: the service must still run")
	}
	flaky.fail = false
	rep := r.p.Apply(ctx, reading)
	if len(rep.Swept) != 1 || rep.Swept[0].Name != "probe" || !rep.Swept[0].Stopped {
		t.Fatalf("the tombstone must be swept every pass: %+v (note %q)", rep, rep.Note)
	}
	if st, _ := r.sites["node-a"].Status(ctx, "service:probe", 1); st.Running || st.StoppedAt != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestPlacerSweepsATombstoneWhoseNameIsASkippedRow(t *testing.T) {
	r, flaky := tombstoneWithFailedStop(t)
	requireStoppedAfter(t, r, flaky, ServiceCatalogReading{Status: CatalogOK, Skipped: []sc.CatalogSkip{{Index: 0, Name: "probe", Code: sc.CodeInvalidLaunch}}})
}

func TestPlacerSweepsATombstoneWhenASkippedNameCannotBeRead(t *testing.T) {
	r, flaky := tombstoneWithFailedStop(t)
	requireStoppedAfter(t, r, flaky, ServiceCatalogReading{Status: CatalogOK, Skipped: []sc.CatalogSkip{{Index: 0, Name: "", Code: sc.CodeInvalidLaunch}}})
}

func TestPlacerSweepsATombstoneWhoseReAddAtAnotherSiteIsRefused(t *testing.T) {
	r, flaky := tombstoneWithFailedStop(t, "node-b")
	requireStoppedAfter(t, r, flaky, okReading(entry("probe", "node-b")))
	if p := r.row(t, "probe"); p.State != placement.StateRemoved || p.SiteID != "node-a" {
		t.Fatalf("the tombstone stays where the disk is: %+v", p)
	}
}

// gate pauses the placer after it has listed placed services.
type listGate struct {
	ServiceStore
	reached chan struct{}
	release chan struct{}
	after   func()
	once    sync.Once
}

func (g *listGate) ListServices(ctx context.Context, includeRemoved bool) ([]placement.Placement, error) {
	rows, err := g.ServiceStore.ListServices(ctx, includeRemoved)
	if !includeRemoved {
		// Once: the field the test waits on is never written, so there is no race.
		g.once.Do(func() {
			close(g.reached)
			select {
			case <-g.release:
			case <-time.After(30 * time.Second):
				// The test never released the gate: go on, and its own assertions fail.
			}
			if g.after != nil {
				g.after()
			}
		})
	}
	return rows, err
}

func TestPlacerSerializesOverlappingPasses(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	g := &listGate{ServiceStore: r.store, reached: make(chan struct{}), release: make(chan struct{})}
	r.p.Store = g
	older := make(chan PlacerReport, 1)
	newer := make(chan PlacerReport, 1)
	go func() { older <- r.p.Apply(ctx, okReading()) }() // the older catalog has no probe
	<-g.reached
	go func() { newer <- r.p.Apply(ctx, okReading(entry("probe", "node-a"))) }() // the newer one has
	time.Sleep(100 * time.Millisecond)
	close(g.release)
	<-older
	<-newer
	p := r.row(t, "probe")
	if p.State != placement.StatePlaced || p.Epoch != 2 {
		t.Fatalf("the newer catalog was applied last and must win: %+v", p)
	}
}

func TestPlacerAStaleRowCannotTombstoneARevivedEpoch(t *testing.T) {
	r := newPlacerRig("node-a")
	ctx := context.Background()
	a := r.sites["node-a"]
	r.p.Apply(ctx, okReading(entry("probe", "node-a")))
	g := &listGate{ServiceStore: r.store, reached: make(chan struct{}), release: make(chan struct{})}
	// While the pass holds its stale view (probe at epoch 1), the row is
	// tombstoned and revived at epoch 2 by someone else.
	g.after = func() {
		r.store.RemoveService(ctx, "probe", 1)
		r.store.EnsureService(ctx, "probe", "node-a")
	}
	r.p.Store = g
	done := make(chan PlacerReport, 1)
	go func() { done <- r.p.Apply(ctx, okReading()) }()
	<-g.reached
	close(g.release)
	rep := <-done
	if p := r.row(t, "probe"); p.State != placement.StatePlaced || p.Epoch != 2 {
		t.Fatalf("a stale read tombstoned the revived epoch: %+v", p)
	}
	if len(rep.Removed) != 0 || callsWith(a, "stop") != 0 {
		t.Fatalf("nothing was tombstoned by this pass, so nothing is stopped: %+v %v", rep.Removed, a.Calls())
	}
}
