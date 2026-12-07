package vmctl

// Station S7a: the operator's stop and start of a service, on the revised shape
// (docs/design/service-operator-stop-structural-assessment-2026-12-07.md). The
// failure list is the design's section 4 and is copied into the change entry
// docs/changes/2026-12-07-service-operator-routes.md; the numbers below are its.
// Each test says what change makes it fail.
//
//	Store  1 to 7   (here and in internal/placement/service_operator_store_test.go)
//	Loop   8 to 17, 26 to 30
//	Routes 18 to 25 (24 is in cmd/vmctl)
//
// Case 14, second half (a stop holding the service's lock while a start waits as
// `starting`), and the untracked variant of case 15 on the real controller are not
// built here; see the change entry.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

type opRig struct {
	*supRig
	op    *ServiceOperator
	mux   *http.ServeMux
	wakes int32
}

func newOpRig(t *testing.T, store ServiceStore, entries ...sc.CatalogEntry) *opRig {
	t.Helper()
	r := &opRig{supRig: newSupRig(t, store, entries...)}
	r.op = &ServiceOperator{Store: store, Endpoints: r.endpoints, Reading: okReading(entries...), HomeID: "node-b",
		Now: func() time.Time { return r.now }, Wake: func() { atomic.AddInt32(&r.wakes, 1) }}
	r.mux = http.NewServeMux()
	r.op.RegisterOperatorRoutes(func(p string, h http.HandlerFunc) { r.mux.HandleFunc(p, h) })
	return r
}

type opResp struct {
	code int
	body string
}

func (r *opRig) do(method, path, body string, mut func(*http.Request)) opResp {
	r.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set(hostauth.Header, opToken)
	if mut != nil {
		mut(req)
	}
	rec := httptest.NewRecorder()
	hostauth.Middleware(r.mux).ServeHTTP(rec, req)
	return opResp{rec.Code, rec.Body.String()}
}

func opItoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func (r *opRig) stop(name string) opResp {
	return r.do("POST", "/internal/vmctl/services/"+name+"/stop", `{}`, nil)
}
func (r *opRig) start(name string, epoch int64) opResp {
	return r.do("POST", "/internal/vmctl/services/"+name+"/start", `{"epoch":`+opItoa(epoch)+`}`, nil)
}
func (r *opRig) list() opResp { return r.do("GET", "/internal/vmctl/services", "", nil) }

func (r *opRig) listItems() map[string]ServiceListItem {
	r.t.Helper()
	resp := r.list()
	if resp.code != 200 {
		r.t.Fatalf("list: %d %s", resp.code, resp.body)
	}
	var out struct {
		Services []ServiceListItem `json:"services"`
	}
	if err := json.Unmarshal([]byte(resp.body), &out); err != nil {
		r.t.Fatal(err)
	}
	m := map[string]ServiceListItem{}
	for _, s := range out.Services {
		m[s.Name] = s
	}
	return m
}

func (r *opRig) row(name string) placement.ServiceRow {
	r.t.Helper()
	rows, err := r.store.ListServiceRows(context.Background(), true)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, p := range rows {
		if p.ComputerID == "service:"+name {
			return p
		}
	}
	r.t.Fatalf("no row %s", name)
	return placement.ServiceRow{}
}

// since counts the site calls after index base that begin with a prefix.
func since(r *supRig, base int, prefixes ...string) int {
	n := 0
	for _, c := range r.site.Calls()[base:] {
		for _, p := range prefixes {
			if strings.HasPrefix(c, p) {
				n++
			}
		}
	}
	return n
}

// ---- store (1 to 6), on both stores ----

func TestOpStoreSetOperatorStopChangesOnlyTheBit(t *testing.T) { // cases 1 and 2; fails if a stop bumps the epoch, writes a computer row or invents a row
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			if fs, ok := store.(*FakeServiceStore); ok {
				fs.AddComputerRowForTest(placement.Placement{ComputerID: "computer-1", SiteID: "node-a", Epoch: 1, State: placement.StatePlaced})
			}
			if _, found, err := store.SetOperatorStop(ctx, "probe"); found || err != nil {
				t.Fatalf("an absent name: %v %v", found, err)
			}
			if _, found, err := store.SetOperatorStop(ctx, "computer-1"); found || err != nil {
				t.Fatalf("a computer's id as a name: %v %v", found, err)
			}
			if _, _, err := store.SetOperatorStop(ctx, "service:probe"); sc.CodeOf(err) != sc.CodeWrongKind {
				t.Fatalf("the service form: %v", err)
			}
			if rows, _ := store.ListServiceRows(ctx, true); len(rows) != 0 {
				t.Fatalf("a stop invented a row: %+v", rows)
			}
			if _, _, err := store.EnsureService(ctx, "probe", "node-a"); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				row, found, err := store.SetOperatorStop(ctx, "probe")
				if err != nil || !found || !row.OperatorStopped || row.Epoch != 1 || row.Reason != "operator_stop" || row.State != placement.StatePlaced {
					t.Fatalf("set %d: %+v %v %v", i, row, found, err)
				}
			}
			if rows, _ := store.ListServiceRows(ctx, false); len(rows) != 1 || !rows[0].OperatorStopped {
				t.Fatalf("%+v", rows)
			}
			if fs, ok := store.(*FakeServiceStore); ok {
				if c := fs.ComputerRows(); len(c) != 1 || c[0].Epoch != 1 {
					t.Fatalf("a computer row moved: %+v", c)
				}
			}
		})
	}
}

func TestOpStoreLiftRaisesTheEpochOnceAndTheNewestStopStands(t *testing.T) { // cases 3 and 4; fails if the lift compares nothing, or two starts both win
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			store.EnsureService(ctx, "probe", "node-a")
			if _, ok, _ := store.LiftOperatorStop(ctx, "probe", 1); ok {
				t.Fatal("a lift with no stop matched")
			}
			store.SetOperatorStop(ctx, "probe")
			row, ok, err := store.LiftOperatorStop(ctx, "probe", 1)
			if err != nil || !ok || row.Epoch != 2 || row.OperatorStopped || row.Reason != "operator_start" {
				t.Fatalf("%+v %v %v", row, ok, err)
			}
			if _, ok, _ := store.LiftOperatorStop(ctx, "probe", 1); ok {
				t.Fatal("the second lift at the same observed epoch matched")
			}
			// A start that observed epoch 1 arrives after another's start and a newer stop.
			store.SetOperatorStop(ctx, "probe")
			if _, ok, _ := store.LiftOperatorStop(ctx, "probe", 1); ok {
				t.Fatal("a late start lifted a newer stop")
			}
			if rows, _ := store.ListServiceRows(ctx, true); !rows[0].OperatorStopped || rows[0].Epoch != 2 {
				t.Fatalf("the newer stop must stand: %+v", rows[0])
			}
			// Eight starts that observed the same row: exactly one wins; stops racing them never fail.
			var wins int32
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(2)
				go func() {
					defer wg.Done()
					if _, ok, err := store.LiftOperatorStop(ctx, "probe", 2); ok && err == nil {
						atomic.AddInt32(&wins, 1)
					}
				}()
				go func() {
					defer wg.Done()
					if _, found, err := store.SetOperatorStop(ctx, "probe"); !found || err != nil {
						t.Errorf("a stop failed: %v %v", found, err)
					}
				}()
			}
			wg.Wait()
			rows, _ := store.ListServiceRows(ctx, true)
			if wins > 1 || (wins == 1) != (rows[0].Epoch == 3) {
				t.Fatalf("wins %d, epoch %d", wins, rows[0].Epoch)
			}
		})
	}
}

func TestOpStoreTheBitSurvivesRemovalAndReAddAtTheSameSiteOnly(t *testing.T) { // case 5; fails if a revive clears the bit or a re-add moves the site
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			store.EnsureService(ctx, "probe", "node-a")
			store.SetOperatorStop(ctx, "probe")
			store.RemoveService(ctx, "probe", 1)
			row, _, err := store.EnsureService(ctx, "probe", "node-a")
			if err != nil || row.Epoch != 2 {
				t.Fatalf("%+v %v", row, err)
			}
			if rows, _ := store.ListServiceRows(ctx, true); !rows[0].OperatorStopped || rows[0].Epoch != 2 || rows[0].State != placement.StatePlaced {
				t.Fatalf("stop, removal, re-add: %+v", rows[0])
			}
			// Removal, then stop on the tombstone, then re-add: the same.
			store.RemoveService(ctx, "probe", 2)
			if row, found, _ := store.SetOperatorStop(ctx, "probe"); !found || row.State != placement.StateRemoved || row.Epoch != 2 {
				t.Fatalf("a stop on a tombstone: %+v %v", row, found)
			}
			store.EnsureService(ctx, "probe", "node-a")
			if rows, _ := store.ListServiceRows(ctx, true); !rows[0].OperatorStopped || rows[0].Epoch != 3 {
				t.Fatalf("%+v", rows[0])
			}
			// Another site on the store directly: refused, row and bit unchanged.
			store.RemoveService(ctx, "probe", 3)
			if _, _, err := store.EnsureService(ctx, "probe", "node-c"); sc.CodeOf(err) != sc.CodeSiteChangeRefused {
				t.Fatalf("%v", err)
			}
			if rows, _ := store.ListServiceRows(ctx, true); rows[0].SiteID != "node-a" || !rows[0].OperatorStopped || rows[0].State != placement.StateRemoved {
				t.Fatalf("%+v", rows[0])
			}
		})
	}
}

func TestOpStartRacingARemovalIsServiceRemovedFromTheSecondRead(t *testing.T) { // case 6; fails if the answer is stale_epoch
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			r := newOpRig(t, mk(), entry("probe", "node-a"))
			r.tick()
			if got := r.stop("probe"); got.code != 200 {
				t.Fatal(got)
			}
			r.store.RemoveService(context.Background(), "probe", 1)
			if got := r.start("probe", 1); got.code != 409 || !strings.Contains(got.body, opRemoved) {
				t.Fatalf("%d %s", got.code, got.body)
			}
		})
	}
}

// ---- the loop (8 to 17, 26 to 30) ----

// opSiteDown makes every call to the site fail without a typed answer.
type opSiteDown struct{ ServiceEndpoint }

func (opSiteDown) Status(context.Context, string, int64) (ServiceStatus, error) {
	return ServiceStatus{}, errors.New("tunnel down")
}
func (opSiteDown) Stop(context.Context, string, int64) error { return errors.New("tunnel down") }
func (opSiteDown) Start(context.Context, int64, sc.ServiceStartSpec) error {
	return errors.New("tunnel down")
}
func (opSiteDown) Restart(context.Context, string, int64, int64) error {
	return errors.New("tunnel down")
}

func TestOpAStopRecordedWhileTheSiteIsUnreachableIsMadeTrueWhenItReturns(t *testing.T) { // case 8; fails if the stop depends on memory, the route, or a first attempt
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			e := entry("probe", "node-a")
			r := newOpRig(t, store, e)
			r.tick()
			for cycle := 0; cycle < 3; cycle++ {
				row := r.row("probe")
				r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opSiteDown{r.site} }
				if got := r.stop("probe"); got.code != 200 {
					t.Fatalf("cycle %d: %d %s", cycle, got.code, got.body)
				}
				for i := 0; i < 3; i++ { // each attempt fails; the clock passes the backoff between them
					r.now = r.now.Add(serviceDownBackoffMax + time.Second)
					if g := r.tick(); g != SupStopFailed {
						t.Fatalf("cycle %d: %s", cycle, g)
					}
				}
				if g := r.tick(); g != SupBackoff {
					t.Fatalf("cycle %d: a failed stop is not retried every tick: %s", cycle, g)
				}
				if st := r.status("probe", row.Epoch); cycle == 0 && !st.Running {
					t.Fatalf("the service should still run: %+v", st)
				}
				r.wrap = nil
				if cycle == 1 {
					r.sup = r.newSupervisor(e) // across a restart of vmctl: nothing in memory
				}
				r.now = r.now.Add(serviceDownBackoffMax + time.Second)
				if g := r.tick(); g != SupStopSent {
					t.Fatalf("cycle %d: the site returned and the stop did not land: %s", cycle, g)
				}
				if st := r.status("probe", row.Epoch); st.Running || st.StoppedAt != row.Epoch {
					t.Fatalf("cycle %d: %+v", cycle, st)
				}
				if got := r.start("probe", row.Epoch); got.code != 200 {
					t.Fatalf("cycle %d: %d %s", cycle, got.code, got.body)
				}
				if got := r.ticks(3); got[len(got)-1] != SupHealthy {
					t.Fatalf("cycle %d: %v", cycle, got)
				}
			}
		})
	}
}

func TestOpAStopIsSentWhateverTheCatalogOrTheReadingSays(t *testing.T) { // case 9; fails if the down pass sits under the catalog gate
	ctx := context.Background()
	e := entry("probe", "node-a")
	bad := ServiceCatalogReading{Status: CatalogOK, Skipped: []sc.CatalogSkip{{Index: 0, Name: "probe", Code: sc.CodeInvalidLaunch}}}
	readings := map[string]ServiceCatalogReading{
		"the entry is missing":             okReading(),
		"the entry failed validation":      bad,
		"the entry names another site":     okReading(func() sc.CatalogEntry { x := e; x.Site = "node-c"; return x }()),
		"the reading is not authoritative": {Status: CatalogCorrupt, Err: errors.New("x")},
		"the reading is unreadable":        {Status: CatalogUnreadable, Err: errors.New("x")},
	}
	for name, reading := range readings {
		for _, how := range []string{"stopped", "removed", "removed and stopped"} {
			t.Run(name+"/"+how, func(t *testing.T) {
				r := newOpRig(t, NewFakeServiceStore(), e)
				r.tick()
				if strings.Contains(how, "stopped") {
					r.store.SetOperatorStop(ctx, "probe")
				}
				if strings.Contains(how, "removed") {
					r.store.RemoveService(ctx, "probe", 1)
				}
				r.sup.Reading = reading
				base := len(r.site.Calls())
				got := r.ticks(3)
				if got[0] != SupStopSent || got[1] != SupProvenDown || got[2] != SupProvenDown {
					t.Fatalf("%v", got)
				}
				// One status read and one stop, then proven down: no further call.
				if since(r.supRig, base, "stop") != 1 || since(r.supRig, base, "status") != 1 || since(r.supRig, base, "start", "restart") != 0 {
					t.Fatalf("%v", r.site.Calls()[base:])
				}
				if st := r.status("probe", 1); st.Running || st.StoppedAt != 1 {
					t.Fatalf("%+v", st)
				}
			})
		}
	}
	// A plain tombstone under a non-authoritative reading (the defect on main: the sweep was skipped).
	r := newOpRig(t, NewFakeServiceStore(), e)
	r.tick()
	r.store.RemoveService(ctx, "probe", 1)
	r.sup.Reading = ServiceCatalogReading{Status: CatalogAbsent}
	if g := r.tick(); g != SupStopSent {
		t.Fatalf("%s", g)
	}
	if st := r.status("probe", 1); st.Running {
		t.Fatalf("%+v", st)
	}
}

func TestOpTheNextStopLandsWhenTheSiteForgotOrAProcessReappears(t *testing.T) { // case 10; fails if a stop is remembered as done
	ctx := context.Background()
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.stop("probe")
	r.tick()
	if st := r.status("probe", 1); st.Running || st.StoppedAt != 1 {
		t.Fatalf("%+v", st)
	}
	// The site loses its state (a restored disk): a fresh site that runs the service at epoch 1.
	fresh := NewFakeServiceEndpoint(ServiceCaseSite())
	if err := fresh.Start(ctx, 1, sc.ServiceStartSpec{Launch: entry("probe", "node-a").Launch(), BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	r.site = fresh
	if g := r.tick(); g != SupProvenDown {
		t.Fatalf("a proof is trusted for %s: %s", serviceDownReverify, g)
	}
	r.now = r.now.Add(serviceDownReverify + time.Minute)
	if g := r.tick(); g != SupStopSent {
		t.Fatal(g)
	}
	if st := r.status("probe", 1); st.Running || st.StoppedAt != 1 {
		t.Fatalf("the next stop must land: %+v", st)
	}
	// A process reappears beside the record: the next stop reaps it.
	r.site.SetLive("probe", sc.LiveUntracked)
	r.now = r.now.Add(serviceDownReverify + time.Minute)
	r.tick()
	if st := r.status("probe", 1); st.Live == sc.LiveUntracked {
		t.Fatalf("an untracked process survived the stop: %+v", st)
	}
}

func TestOpAStoppedRowSendsNoStartOrRestartAndIsProvenDown(t *testing.T) { // case 11; fails if anything but the down pass talks to the site for a stopped row
	ctx := context.Background()
	e := entry("probe", "node-a")
	r := newOpRig(t, NewFakeServiceStore(), e)
	r.tick()
	r.stop("probe")
	base := len(r.site.Calls())
	quiet := func(what string) {
		t.Helper()
		for _, g := range r.ticks(5) {
			if g != SupStopSent && g != SupProvenDown {
				t.Fatalf("%s: %s", what, g)
			}
		}
		// Only the down pass talks to the site: its one status read and stop, never a start or restart.
		if since(r.supRig, base, "start", "restart") != 0 || since(r.supRig, base, "status") > 1 || since(r.supRig, base, "stop") > 1 {
			t.Fatalf("%s: %v", what, r.site.Calls()[base:])
		}
		base = len(r.site.Calls())
	}
	quiet("many ticks")
	r.sup = r.newSupervisor(e)
	quiet("a new supervisor")
	e2 := e
	e2.Image = caseImageProbe2
	r.site.SetCeilingImage("probe", caseImageProbe2)
	r.sup = r.newSupervisor(e2)
	quiet("a new image")
	r.sup.Reading = okReading()
	quiet("removed")
	r.sup.Reading = okReading(e2)
	quiet("re-added")
	if rw := r.row("probe"); !rw.OperatorStopped || rw.Epoch != 2 {
		t.Fatalf("%+v", rw)
	}
	_ = ctx
}

type opBeforeRestart struct {
	ServiceEndpoint
	hook func()
}

func (o opBeforeRestart) Restart(ctx context.Context, id string, e, b int64) error {
	o.hook()
	return o.ServiceEndpoint.Restart(ctx, id, e, b)
}

func TestOpAStopThenStartIsNeverACrash(t *testing.T) { // case 15; fails if an operator start is charged, or the fourth cycle is held
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			for _, variant := range []string{"obeyed", "never obeyed", "untracked copy"} {
				t.Run(variant, func(t *testing.T) {
					store := mk()
					r := newOpRig(t, store, entry("probe", "node-a"))
					r.tick()
					for i := 0; i < 4; i++ {
						row := r.row("probe")
						if variant != "obeyed" { // the stop never reaches the site: the copy still runs at the old epoch
							r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opSiteDown{r.site} }
						}
						if variant == "untracked copy" { // and the site cannot place the process
							r.site.SetLive("probe", sc.LiveUntracked)
						}
						if got := r.stop("probe"); got.code != 200 {
							t.Fatal(got)
						}
						r.tick()
						r.wrap = nil
						if got := r.start("probe", row.Epoch); got.code != 200 {
							t.Fatalf("cycle %d: %d %s", i, got.code, got.body)
						}
						ok := false
						for k := 0; k < 4 && !ok; k++ {
							ok = r.tick() == SupHealthy
						}
						if !ok {
							t.Fatalf("cycle %d: the service did not come back", i)
						}
						if st := r.status("probe", row.Epoch+1); !st.Running {
							t.Fatalf("cycle %d: %+v", i, st)
						}
						if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 {
							t.Fatalf("cycle %d: an operator start was charged: %v", i, st.Restarts)
						}
					}
					// A real crash afterwards is charged as always.
					r.site.Crash("probe")
					r.ticks(2)
					if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
						t.Fatalf("%v", st.Restarts)
					}
				})
			}
		})
	}
}

func TestOpAnOperatorStartClearsTheHoldAndItStaysClearedAcrossARestart(t *testing.T) { // review r2 nb4; case 16 is amended: an operator start is the one act that resets the bound
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			e := entry("probe", "node-a")
			r := newOpRig(t, store, e)
			r.tick()
			for i := 0; i < sc.ServiceMaxRestarts; i++ {
				store.RecordServiceRestart(ctx, "probe", r.now.Add(-time.Duration(i)*time.Minute), sc.ServiceRestartWindow, sc.ServiceMaxRestarts)
			}
			r.site.Crash("probe")
			if g := r.ticks(2); g[1] != SupHeld {
				t.Fatalf("setup: the service must be held: %v", g)
			}
			if got := r.stop("probe"); got.code != 200 {
				t.Fatal(got)
			}
			r.tick()
			got := r.start("probe", 1)
			var ans StartAnswer
			if got.code != 200 || json.Unmarshal([]byte(got.body), &ans) != nil || ans.Hold.Held == nil || *ans.Hold.Held || ans.Hold.Restarts != 0 || !strings.Contains(ans.Note, "hold was cleared") {
				t.Fatalf("%d %s", got.code, got.body)
			}
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 || st.HeldAt != nil {
				t.Fatalf("the store still holds: %+v", st)
			}
			// vmctl restarts: a new supervisor over the same store; the service comes up, not held.
			r.sup = r.newSupervisor(e)
			ok := false
			for i := 0; i < 4 && !ok; i++ {
				ok = r.tick() == SupHealthy
			}
			if !ok {
				t.Fatal("the service did not come up after the restart of vmctl")
			}
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 {
				t.Fatalf("the start was charged: %v", st.Restarts)
			}
		})
	}
}

func TestOpARowBehindTheSitesObeyedEpochSendsNothingThatCouldStart(t *testing.T) { // case 17 (U3); fails if a start is sent that cannot be obeyed
	store := NewFakeServiceStore()
	r := newOpRig(t, store, entry("probe", "node-a"))
	r.tick()
	r.site.Stop(context.Background(), "service:probe", 3) // the site obeyed epoch 3: the row (restored database) says 1
	base := len(r.site.Calls())
	for _, g := range r.ticks(3) {
		if g != SupUnknown {
			t.Fatal(g)
		}
	}
	if since(r.supRig, base, "start", "restart", "stop") != 0 {
		t.Fatalf("%v", r.site.Calls()[base:])
	}
	if it := r.listItems()["probe"]; it.ObservedError == "" || it.Converged != nil {
		t.Fatalf("the list must show the error: %+v", it)
	}
	// A stop at the old epoch is refused every tick, nothing else is sent.
	r.store.SetOperatorStop(context.Background(), "probe")
	if g := r.tick(); g != SupStopFailed {
		t.Fatal(g) // the stop is refused stale: the operator's stop is not delivered, and the list shows it
	}
	if g := r.tick(); g != SupBackoff {
		t.Fatal(g)
	}
	if it := r.listItems()["probe"]; !it.OperatorStopped || it.Converged != nil || it.ObservedError == "" {
		t.Fatalf("%+v", it)
	}
	if since(r.supRig, base, "start", "restart") != 0 {
		t.Fatalf("%v", r.site.Calls()[base:])
	}
}

func TestOpOneHungSiteCostsOneDeadlineAndAnotherSitesServiceIsStopped(t *testing.T) { // case 27; fails if a hung site delays the others or its failure is logged every tick
	shortDeadlines(t)
	ctx := context.Background()
	store := NewFakeServiceStore()
	a := NewFakeServiceEndpoint(ServiceCaseSite())
	cfgC := ServiceCaseSite()
	cfgC.ID = "node-c"
	c := NewFakeServiceEndpoint(cfgC)
	var hung int32
	store.EnsureService(ctx, "alpha", "node-a")
	store.EnsureService(ctx, "beta", "node-a")
	store.EnsureService(ctx, "zeta", "node-c")
	for _, n := range []string{"alpha", "beta", "zeta"} {
		store.SetOperatorStop(ctx, n)
	}
	var logs []string
	var mu sync.Mutex
	sup := &ServiceSupervisor{Store: store, HomeID: "node-b", Reading: okReading(),
		Endpoints: func(id string) (ServiceEndpoint, error) {
			if id == "node-a" {
				return hangSite{a, &hung}, nil
			}
			return c, nil
		},
		Logf: func(f string, args ...any) { mu.Lock(); logs = append(logs, fmt.Sprintf(f, args...)); mu.Unlock() }}
	start := time.Now()
	got := map[string]string{}
	for _, s := range sup.Tick(ctx) {
		got[s.Name] = s.Action
	}
	if time.Since(start) > time.Second {
		t.Fatalf("the tick took %s", time.Since(start))
	}
	if got["alpha"] != SupStopFailed || got["beta"] != SupStopFailed || got["zeta"] != SupStopSent {
		t.Fatalf("%v", got)
	}
	if n := atomic.LoadInt32(&hung); n != 2 { // the first row's status read and its stop (a status that fails never suppresses the stop); the second row is skipped
		t.Fatalf("a silent site was called %d times in one pass", n)
	}
	for i := 0; i < 4; i++ {
		sup.Tick(ctx)
	}
	mu.Lock()
	defer mu.Unlock()
	failed := 0
	for _, l := range logs {
		if strings.Contains(l, "alpha") && strings.Contains(l, "cannot be proven down") {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("a failing stop was logged %d times in five ticks: %v", failed, logs)
	}
}

func TestOpAnUnknownPhaseForOneServiceDoesNotPreventAnotherServicesStop(t *testing.T) { // case 28; fails if the down pass runs after a status read
	ctx := context.Background()
	store := NewFakeServiceStore()
	r := newSupRig(t, store, entry("probe", "node-a"), func() sc.CatalogEntry { x := entry("second", "node-a"); x.Image = caseImageSecond; return x }())
	r.tick()
	store.SetOperatorStop(ctx, "second")
	r.wrap = func(ep ServiceEndpoint) ServiceEndpoint {
		return statusEdit{ep, func(s *ServiceStatus) { s.Phase = "backoff" }}
	}
	got := map[string]string{}
	for _, s := range r.sup.Tick(ctx) {
		got[s.Name] = s.Action
	}
	if got["probe"] != SupUnknown || got["second"] != SupStopSent {
		t.Fatalf("%v", got)
	}
	if st, _ := r.site.Status(ctx, "service:second", 1); st.Running || st.StoppedAt != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestOpAStatusWithoutLiveBehavesAsMainDoes(t *testing.T) { // case 29; fails if an older site's status is read differently
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.wrap = func(ep ServiceEndpoint) ServiceEndpoint {
		return statusEdit{ep, func(s *ServiceStatus) { s.Live = "" }}
	}
	if got := r.ticks(4); got[0] != SupStarted || got[1] != SupHealthy {
		t.Fatal(got)
	}
	r.site.Crash("probe")
	if got := r.ticks(3); got[0] != SupFirstLook || got[1] != SupRestarted || got[2] != SupHealthy {
		t.Fatal(got)
	}
}

func TestOpAWakeDuringATickCausesOneMoreTickAndNoMore(t *testing.T) { // case 30; fails if wakes pile up, a wake is lost, or a wake costs the timer's tick too
	var lists int32
	inTick := make(chan struct{})
	release := make(chan struct{})
	store := &opCountingStore{ServiceStore: NewFakeServiceStore(), lists: &lists}
	store.hold = func(n int32) {
		if n == 2 { // the tick the first wake causes: hold it while more wakes arrive
			close(inTick)
			select {
			case <-release:
			case <-time.After(10 * time.Second):
			}
		}
	}
	sup := &ServiceSupervisor{Store: store, HomeID: "node-b", Reading: okReading(), Endpoints: func(string) (ServiceEndpoint, error) { return nil, errors.New("none") }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); sup.Run(ctx, time.Hour) }()
	waitFor := func(n int32) {
		t.Helper()
		for i := 0; i < 300 && atomic.LoadInt32(&lists) < n; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		if got := atomic.LoadInt32(&lists); got != n {
			t.Fatalf("%d ticks, want %d", got, n)
		}
	}
	waitFor(1) // the first tick, at once
	sup.Wake()
	select {
	case <-inTick:
	case <-time.After(5 * time.Second):
		t.Fatal("a wake did not cause a tick")
	}
	for i := 0; i < 20; i++ { // wakes during the tick: they must not queue beyond one
		sup.Wake()
	}
	close(release)
	waitFor(3) // exactly one more
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

type opCountingStore struct {
	ServiceStore
	lists *int32
	hold  func(n int32)
}

func (s *opCountingStore) ListServiceRows(ctx context.Context, all bool) ([]placement.ServiceRow, error) {
	n := atomic.AddInt32(s.lists, 1)
	if s.hold != nil {
		s.hold(n)
	}
	return s.ServiceStore.ListServiceRows(ctx, all)
}

// ---- routes (18 to 23) ----

func TestOpRoutesAreInternalCallersOnlyAndStopAndStartAreAttributed(t *testing.T) { // cases 18; fails if a handler skips isInternalCaller or the attribution
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	base := len(r.site.Calls())
	cases := map[string]func(*http.Request){
		"a guest address":   func(q *http.Request) { q.RemoteAddr = "10.200.0.2:5000" },
		"no token":          func(q *http.Request) { q.Header.Del(hostauth.Header) },
		"a wrong token":     func(q *http.Request) { q.Header.Set(hostauth.Header, "nope") },
		"a relayed request": func(q *http.Request) { q.Header.Set("X-Choir-Relayed-Site", "node-a") },
	}
	for name, mut := range cases {
		for _, c := range [][3]string{{"GET", "/internal/vmctl/services", ""}, {"POST", "/internal/vmctl/services/probe/stop", `{}`}, {"POST", "/internal/vmctl/services/probe/start", `{"epoch":1}`}} {
			if got := r.do(c[0], c[1], c[2], mut); got.code != http.StatusForbidden {
				t.Fatalf("%s %s %s: %d %s", name, c[0], c[1], got.code, got.body)
			}
		}
	}
	if len(r.site.Calls()) != base || r.row("probe").OperatorStopped || r.row("probe").Epoch != 1 || atomic.LoadInt32(&r.wakes) != 0 {
		t.Fatal("a refused caller changed something")
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(osStderr())
	hdr := func(q *http.Request) { q.Header.Set(LifecycleCallerHeader, "the-lead") }
	if got := r.do("POST", "/internal/vmctl/services/probe/stop", `{}`, hdr); got.code != 200 {
		t.Fatal(got)
	}
	if got := r.do("POST", "/internal/vmctl/services/probe/start", `{"epoch":1}`, hdr); got.code != 200 {
		t.Fatal(got)
	}
	if n := strings.Count(buf.String(), `caller="the-lead"`); n != 2 {
		t.Fatalf("the caller header is logged on stop and start: %d in %q", n, buf.String())
	}
}

func TestOpRequestHygieneAndNames(t *testing.T) { // case 19; fails if a body, a name or a method slips through
	fs := NewFakeServiceStore()
	fs.AddComputerRowForTest(placement.Placement{ComputerID: "computer-1", SiteID: "node-a", Epoch: 1, State: placement.StatePlaced})
	r := newOpRig(t, fs, entry("probe", "node-a"))
	r.tick()
	big := `{"epoch":1,"pad":"` + strings.Repeat("x", 5000) + `"}`
	for _, c := range []struct{ path, body string }{
		{"stop", `{"epoch":1}`}, {"stop", `{"x":1}`}, {"stop", `{} {}`}, {"stop", `{}x`}, {"stop", `[]`}, {"stop", ``}, {"stop", big},
		{"start", ``}, {"start", `{}`}, {"start", `{"epoch":0}`}, {"start", `{"epoch":1,"epoch":1}`}, {"start", `{"epoch":1}{"epoch":1}`}, {"start", `{"epoch":1,"x":1}`}, {"start", big},
	} {
		if got := r.do("POST", "/internal/vmctl/services/probe/"+c.path, c.body, nil); got.code != 400 {
			t.Fatalf("%s %q: %d %s", c.path, c.body[:min(len(c.body), 40)], got.code, got.body)
		}
	}
	for _, name := range []string{"computer-1", "service:probe", "Service:probe", "%20", "a%2Fb"} {
		for _, verb := range []string{"stop", "start"} {
			if got := r.do("POST", "/internal/vmctl/services/"+name+"/"+verb, `{"epoch":1}`, nil); got.code != 400 && got.code != 403 && got.code != 404 {
				t.Fatalf("%s %s: %d %s", verb, name, got.code, got.body)
			}
		}
	}
	if got := r.stop("nope"); got.code != 404 {
		t.Fatalf("%d %s", got.code, got.body)
	}
	if got := r.do("GET", "/internal/vmctl/services/probe/stop", "", nil); got.code != 405 {
		t.Fatalf("%d", got.code)
	}
	if rw := r.row("probe"); rw.OperatorStopped || rw.Epoch != 1 {
		t.Fatalf("a refused request changed the row: %+v", rw)
	}
	if c := fs.ComputerRows(); len(c) != 1 || c[0].Epoch != 1 {
		t.Fatalf("%+v", c)
	}
}

type opPanics struct{ ServiceEndpoint }

func TestOpStopAndStartCallNoEndpoint(t *testing.T) { // case 20; fails if a route calls a site
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.op.Endpoints = func(string) (ServiceEndpoint, error) { panic("a route called a site") }
	if got := r.stop("probe"); got.code != 200 {
		t.Fatalf("%d %s", got.code, got.body)
	}
	if got := r.start("probe", 1); got.code != 200 {
		t.Fatalf("%d %s", got.code, got.body)
	}
	if atomic.LoadInt32(&r.wakes) != 2 {
		t.Fatalf("a successful stop and start each wake the loop: %d", r.wakes)
	}
}

// opFailingStore fails the named writes.
type opFailingStore struct {
	ServiceStore
	failSet, failLift, failList, failState bool
}

func (s *opFailingStore) SetOperatorStop(ctx context.Context, n string) (placement.ServiceRow, bool, error) {
	if s.failSet {
		return placement.ServiceRow{}, false, errors.New("db down")
	}
	return s.ServiceStore.SetOperatorStop(ctx, n)
}
func (s *opFailingStore) LiftOperatorStop(ctx context.Context, n string, e int64) (placement.ServiceRow, bool, error) {
	if s.failLift {
		return placement.ServiceRow{}, false, errors.New("db down")
	}
	return s.ServiceStore.LiftOperatorStop(ctx, n, e)
}
func (s *opFailingStore) ListServiceRows(ctx context.Context, all bool) ([]placement.ServiceRow, error) {
	if s.failList {
		return nil, errors.New("db down")
	}
	return s.ServiceStore.ListServiceRows(ctx, all)
}
func (s *opFailingStore) ServiceState(ctx context.Context, n string) (sc.ServiceState, error) {
	if s.failState {
		return sc.ServiceState{}, errors.New("db down")
	}
	return s.ServiceStore.ServiceState(ctx, n)
}

func TestOpTheStoreFailingIsA503AndASuccessIsTheStatementsOwnRow(t *testing.T) { // case 21; fails if a failure is a state or a later read changes the answer
	inner := NewFakeServiceStore()
	fs := &opFailingStore{ServiceStore: inner}
	r := newOpRig(t, fs, entry("probe", "node-a"))
	r.tick()
	fs.failSet = true
	if got := r.stop("probe"); got.code != 503 {
		t.Fatalf("%d %s", got.code, got.body)
	}
	fs.failSet = false
	if rw := r.row("probe"); rw.OperatorStopped {
		t.Fatal("recorded after a failure")
	}
	fs.failList = true
	if got := r.stop("probe"); got.code != 503 {
		t.Fatalf("a list failure: %d %s", got.code, got.body)
	}
	fs.failList = false
	got := r.stop("probe")
	var ans StopAnswer
	if got.code != 200 || json.Unmarshal([]byte(got.body), &ans) != nil || ans.Epoch != 1 || !ans.OperatorStopped || ans.Placement != placement.StatePlaced {
		t.Fatalf("%d %s", got.code, got.body)
	}
	fs.failLift = true
	if got := r.start("probe", 1); got.code != 503 {
		t.Fatalf("%d %s", got.code, got.body)
	}
	fs.failLift = false
	fs.failList = true // the lift matches nothing and the second read fails: the answer says so
	if got := r.start("probe", 7); got.code != 409 || !strings.Contains(got.body, opNotApplied) || !strings.Contains(got.body, "could not be read") {
		t.Fatalf("%d %s", got.code, got.body)
	}
}

func TestOpListIsBoundedAndEachSiteIsObservedOnce(t *testing.T) { // case 22; fails if a hung, slow or failing site stalls the others or is asked per service
	prevS, prevT := serviceListStatusTimeout, serviceListTotalTimeout
	serviceListStatusTimeout, serviceListTotalTimeout = 80*time.Millisecond, 3*time.Second
	t.Cleanup(func() { serviceListStatusTimeout, serviceListTotalTimeout = prevS, prevT })
	ctx := context.Background()
	store := NewFakeServiceStore()
	sites := map[string]*FakeServiceEndpoint{}
	for _, id := range []string{"node-a", "node-c", "node-d", "node-e"} {
		cfg := ServiceCaseSite()
		cfg.ID = id
		sites[id] = NewFakeServiceEndpoint(cfg)
	}
	place := map[string]string{"a1": "node-a", "a2": "node-a", "c1": "node-c", "c2": "node-c", "d1": "node-d", "e1": "node-e"}
	for n, s := range place {
		store.EnsureService(ctx, n, s)
	}
	var hung, slow, typed int32
	op := &ServiceOperator{Store: store, HomeID: "node-b", Endpoints: func(id string) (ServiceEndpoint, error) {
		switch id {
		case "node-a":
			return hangSite{sites[id], &hung}, nil
		case "node-c":
			return opCountedSlow{sites[id], &slow, 20 * time.Millisecond}, nil
		case "node-d":
			return opTypedErr{sites[id], &typed}, nil
		}
		return sites[id], nil
	}}
	mux := http.NewServeMux()
	op.RegisterOperatorRoutes(func(p string, h http.HandlerFunc) { mux.HandleFunc(p, h) })
	req := httptest.NewRequest("GET", "/internal/vmctl/services", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set(hostauth.Header, opToken)
	rec := httptest.NewRecorder()
	start := time.Now()
	hostauth.Middleware(mux).ServeHTTP(rec, req)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("the list took %s", d)
	}
	var out struct {
		Services []ServiceListItem `json:"services"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Services) != 6 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, it := range out.Services {
		switch it.Site {
		case "node-a", "node-d":
			if it.Phase != "" || it.ObservedError == "" || it.Converged != nil {
				t.Fatalf("an unanswering site: %+v", it)
			}
		default:
			if it.ObservedError != "" || it.Phase == "" || it.Live == "" {
				t.Fatalf("a site that answers must be listed: %+v", it)
			}
		}
	}
	if atomic.LoadInt32(&hung) != 1 || atomic.LoadInt32(&typed) != 1 {
		t.Fatalf("asked per service: hung %d typed %d", hung, typed)
	}
}

type opCountedSlow struct {
	ServiceEndpoint
	n *int32
	d time.Duration
}

func (o opCountedSlow) Status(ctx context.Context, id string, e int64) (ServiceStatus, error) {
	atomic.AddInt32(o.n, 1)
	time.Sleep(o.d)
	return o.ServiceEndpoint.Status(ctx, id, e)
}

type opTypedErr struct {
	ServiceEndpoint
	n *int32
}

func (o opTypedErr) Status(context.Context, string, int64) (ServiceStatus, error) {
	atomic.AddInt32(o.n, 1)
	return ServiceStatus{}, sc.Refuse(sc.CodeStaleEpoch, "behind")
}

func TestOpListShowsWhatWasLearnedAndNothingElse(t *testing.T) { // case 23; fails if an unreadable hold reads as "not held" or a stopped tombstone is hidden
	ctx := context.Background()
	inner := NewFakeServiceStore()
	fs := &opFailingStore{ServiceStore: inner}
	second := entry("second", "node-a")
	second.Image = caseImageSecond
	r := newOpRig(t, fs, entry("probe", "node-a"), second)
	r.tick()
	inner.SetOperatorStop(ctx, "second")
	r.tick()
	inner.RemoveService(ctx, "second", 1)
	r.op.Reading = okReading(entry("probe", "node-a")) // second left the catalog; a placed row the reading lacks is added below
	inner.EnsureService(ctx, "lost", "node-a")
	items := r.listItems()
	if p := items["probe"]; p.Want != wantUp || !p.InCatalog || p.Converged == nil || !*p.Converged || p.Hold.Held == nil || *p.Hold.Held {
		t.Fatalf("%+v", p)
	}
	if s := items["second"]; s.Placement != placement.StateRemoved || !s.OperatorStopped || s.Want != wantDown || s.Converged == nil || !*s.Converged || s.InCatalog {
		t.Fatalf("a stopped tombstone must be listed and converged: %+v", s)
	}
	if l := items["lost"]; l.InCatalog || l.Want != wantLeave || l.Converged != nil {
		t.Fatalf("a placed row the reading lacks: %+v", l)
	}
	fs.failState = true
	resp := r.list()
	if resp.code != 200 || strings.Contains(resp.body, `"held"`) {
		t.Fatalf("an unreadable hold must not say held or not held: %s", resp.body)
	}
	fs.failState = false
	// A site that has not converged says so.
	r.site.Crash("probe")
	if p := r.listItems()["probe"]; p.Converged == nil || *p.Converged || p.Live != sc.LiveDown {
		t.Fatalf("%+v", p)
	}
}

func osStderr() *os.File { return os.Stderr }

// ---- seat 1 of the review of a0dda08a1: one accounting rule for every start ----

// opRefuseStart refuses every start (and restart) with a typed, non-wait,
// pre-effect code, and counts them.
type opRefuseStart struct {
	ServiceEndpoint
	n *int32
}

func (o opRefuseStart) Start(context.Context, int64, sc.ServiceStartSpec) error {
	atomic.AddInt32(o.n, 1)
	return sc.Refuse(sc.CodeInvalidLaunch, "the site refuses this launch")
}

func TestOpARefusedStartAtABehindEpochIsBoundedHeldAndReArmedByAnOperatorStart(t *testing.T) { // review B1; fails if a refused start at a behind epoch is sent every tick, or an operator start does not re-arm it
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			for _, variant := range []string{"never started (firstStart)", "stopped record (startAtNewEpoch)"} {
				t.Run(variant, func(t *testing.T) {
					ctx := context.Background()
					e := entry("probe", "node-a")
					r := newOpRig(t, mk(), e)
					if strings.HasPrefix(variant, "never") {
						r.sup.Placer.Apply(ctx, okReading(e)) // placed, never started
					} else {
						r.tick()
					}
					var refused int32
					cycle := func(epoch int64) {
						t.Helper()
						if got := r.stop("probe"); got.code != 200 {
							t.Fatal(got)
						}
						if g := r.tick(); g != SupStopSent {
							t.Fatal(g)
						}
						r.wrap = func(ep ServiceEndpoint) ServiceEndpoint { return opRefuseStart{ep, &refused} }
						if got := r.start("probe", epoch); got.code != 200 {
							t.Fatalf("%d %s", got.code, got.body)
						}
						atomic.StoreInt32(&refused, 0)
						var last SupervisedService
						for i := 0; i < 10; i++ {
							for _, s := range r.sup.Tick(ctx) {
								if s.Name == "probe" {
									last = s
								}
							}
						}
						if n := atomic.LoadInt32(&refused); n != serviceStartRefusalBound {
							t.Fatalf("a permanently refused start was sent %d times in 10 ticks, want %d", n, serviceStartRefusalBound)
						}
						if last.Action != SupHeld || last.Err == nil || !strings.Contains(last.Err.Error(), sc.CodeInvalidLaunch) {
							t.Fatalf("held, with the site's code: %+v", last)
						}
						if r.logged("SERVICE-REFUSED-HELD") == 0 {
							t.Fatalf("no SERVICE-REFUSED-HELD line: %v", r.logs)
						}
					}
					cycle(r.row("probe").Epoch)
					// An operator start is the only reset: stop and start again, and it is sent again, up to the bound.
					cycle(r.row("probe").Epoch)
					// And the service comes back when the site accepts the start.
					r.wrap = nil
					if got := r.stop("probe"); got.code != 200 {
						t.Fatal(got)
					}
					r.tick()
					if got := r.start("probe", r.row("probe").Epoch); got.code != 200 {
						t.Fatal(got)
					}
					ok := false
					for i := 0; i < 4 && !ok; i++ {
						ok = r.tick() == SupHealthy
					}
					if !ok {
						t.Fatal("the service did not come back once the site accepted the start")
					}
				})
			}
		})
	}
}

func TestOpARefusedFirstStartAtTheRowsOwnEpochIsStillBoundedByTheSameRule(t *testing.T) { // the rule has no exception for a site that is not behind
	ctx := context.Background()
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	var refused int32
	r.wrap = func(ep ServiceEndpoint) ServiceEndpoint { return opRefuseStart{ep, &refused} }
	for i := 0; i < 10; i++ {
		r.sup.Tick(ctx)
	}
	if n := atomic.LoadInt32(&refused); n != serviceStartRefusalBound {
		t.Fatalf("%d sends, want %d", n, serviceStartRefusalBound)
	}
	// The backoff: one probe once the window since the last refusal has passed, then held again.
	r.now = r.now.Add(sc.ServiceRestartWindow + time.Minute)
	for i := 0; i < 5; i++ {
		r.sup.Tick(ctx)
	}
	if n := atomic.LoadInt32(&refused); n != serviceStartRefusalBound+1 {
		t.Fatalf("%d sends after the window, want one probe more", n)
	}
}

func TestOpAContradictoryLiveIsAnErrorNeverAValue(t *testing.T) { // review non-blocking 2; fails if "dwon", running with live down, or unknown with a live value passes
	mk := func(live string, running, unknown bool, phase string) ServiceStatus {
		st := ServiceStatus{Live: live, Phase: phase}
		st.Running, st.Unknown = running, unknown
		return st
	}
	good := []ServiceStatus{
		mk("", false, false, ""), mk("", true, false, ""),
		mk(sc.LiveUp, true, false, sc.PhaseRunning), mk(sc.LiveDown, false, false, ""), mk(sc.LiveUntracked, false, false, ""),
		mk(sc.LiveUnknown, false, true, ""), mk(sc.LiveUp, false, false, sc.PhaseStarting),
	}
	bad := []ServiceStatus{
		mk("dwon", false, false, ""), mk(sc.LiveDown, true, false, ""), mk(sc.LiveUntracked, true, false, ""),
		mk(sc.LiveUnknown, false, false, ""), mk(sc.LiveUp, false, true, ""), mk(sc.LiveDown, false, true, ""),
	}
	for i, st := range good {
		if err := checkServiceStatusLive(st); err != nil {
			t.Errorf("good %d: %v", i, err)
		}
	}
	for i, st := range bad {
		if err := checkServiceStatusLive(st); err == nil {
			t.Errorf("bad %d accepted: %+v", i, st)
		}
	}
}

func TestOpATombstoneOfASiteNotInTheEndpointTableIsKeptWithOneNotice(t *testing.T) { // review non-blocking 8; the rule: a tombstone is never retired, and that is bounded
	ctx := context.Background()
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.store.EnsureService(ctx, "ghost", "node-x") // a site the endpoint table no longer has
	r.store.RemoveService(ctx, "ghost", 1)
	base := len(r.site.Calls())
	got := map[string]int{}
	for i := 0; i < 6; i++ {
		for _, s := range r.sup.Tick(ctx) {
			got[s.Name+"/"+s.Action]++
		}
	}
	if got["ghost/"+SupCannotProve] != 6 || got["probe/"+SupHealthy] != 6 {
		t.Fatalf("%v", got)
	}
	if n := r.logged("ghost cannot be proven down: its site node-x"); n != 1 {
		t.Fatalf("a gone site's stop failure was logged %d times in six ticks", n)
	}
	if since(r.supRig, base, "start", "restart", "stop") != 0 {
		t.Fatalf("the gone site's tombstone made a call elsewhere: %v", r.site.Calls()[base:])
	}
	if rows, _ := r.store.ListServiceRows(ctx, true); len(rows) != 2 {
		t.Fatalf("a tombstone is never deleted: %+v", rows)
	}
}

// ---- review of a0dda08a1, seat 2 ----

func TestOpAnUntrackedCopyBesideAStoppedRecordIsReapedAndTheServiceComesBackByItself(t *testing.T) { // round 2, seat 2 B1; fails if the reap leaves a floor, charges the reap, or needs an operator
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			r := newOpRig(t, store, entry("probe", "node-a"))
			r.tick()
			// A controller crash: the record is stopped (no floor) and an orphan process lives.
			r.site.Crash("probe")
			r.site.SetLive("probe", sc.LiveUntracked)
			r.site.RestartForTest("probe")
			base := len(r.site.Calls())
			if g := r.tick(); g != SupReaped {
				t.Fatalf("%s", g)
			}
			if st := r.status("probe", 1); st.StoppedAt != 0 || st.Live == sc.LiveUntracked {
				t.Fatalf("the reap must kill the orphan and leave no floor: %+v", st)
			}
			ok := false
			for i := 0; i < 4 && !ok; i++ {
				if g := r.tick(); g == SupDownByStop {
					t.Fatalf("a reap must never read as down by instruction")
				} else {
					ok = g == SupHealthy
				}
			}
			if !ok {
				t.Fatal("the service did not come back by itself")
			}
			if st := r.status("probe", 1); !st.Running || st.StoppedAt != 0 || st.StartedAtMove != 1 {
				t.Fatalf("%+v", st)
			}
			if since(r.supRig, base, "stop") != 0 {
				t.Fatalf("a stop (which floors) was sent: %v", r.site.Calls()[base:])
			}
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) > 1 {
				t.Fatalf("only the ordinary restart may be charged: %v", st.Restarts)
			}
		})
	}
	t.Run("the site is behind the row (after an operator stop and start)", func(t *testing.T) {
		store := NewFakeServiceStore()
		r := newOpRig(t, store, entry("probe", "node-a"))
		r.tick()
		r.stop("probe")
		r.tick() // stopped record, floor 1
		r.site.SetLive("probe", sc.LiveUntracked)
		if got := r.start("probe", 1); got.code != 200 {
			t.Fatal(got)
		}
		if g := r.tick(); g != SupReaped {
			t.Fatalf("%s", g)
		}
		ok := false
		for i := 0; i < 4 && !ok; i++ {
			ok = r.tick() == SupHealthy
		}
		if !ok {
			t.Fatal("the service did not come back")
		}
	})
}

func TestOpTheSameSequenceOnTheRealController(t *testing.T) { // case 14, second half: built; a controller crash leaves an orphan beside a stopped record
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	e := entry("probe", "node-a")
	store := NewFakeServiceStore()
	sup := &ServiceSupervisor{Store: store, HomeID: "node-b", Reading: okReading(e), Endpoints: func(string) (ServiceEndpoint, error) { return rig, nil }, Placer: &ServicePlacer{Store: store, HomeID: "node-b"}}
	tick := func() string {
		for _, s := range sup.Tick(ctx) {
			if s.Name == "probe" {
				return s.Action
			}
		}
		return ""
	}
	if g := tick(); g != SupStarted {
		t.Fatalf("%s", g)
	}
	// The record becomes stopped with no floor (a restart's stop half), then a process the
	// controller does not track appears: what a controller crash leaves.
	st, err := rig.Status(ctx, "service:probe", 1)
	if err != nil || !st.Running {
		t.Fatalf("%+v %v", st, err)
	}
	if err := rig.Restart(ctx, "service:probe", 1, st.BootEpoch); err != nil {
		t.Fatal(err)
	}
	rig.host.smu.Lock()
	rig.host.alive["probe"], rig.host.tracked["probe"] = true, false
	rig.host.smu.Unlock()
	if st, _ := rig.Status(ctx, "service:probe", 1); st.Live != sc.LiveUntracked || st.Phase != sc.PhaseStopped || st.StoppedAt != 0 {
		t.Fatalf("setup: %+v", st)
	}
	// The supervisor reaps it, with no operator call, and starts the service again at the row's epoch.
	if g := tick(); g != SupReaped {
		t.Fatalf("%s", g)
	}
	ok := false
	for i := 0; i < 4 && !ok; i++ {
		g := tick()
		if g == SupDownByStop {
			t.Fatal("a reap read as down by instruction")
		}
		ok = g == SupHealthy
	}
	if !ok {
		t.Fatal("the service did not come back on the real controller")
	}
	if st, _ := rig.Status(ctx, "service:probe", 1); !st.Running || st.StoppedAt != 0 || st.Live != sc.LiveUp {
		t.Fatalf("%+v", st)
	}
}

// opMalformedStatus answers every status with a plain error, as a client does for
// a status that decodes but contradicts itself.
type opMalformedStatus struct{ ServiceEndpoint }

func (opMalformedStatus) Status(context.Context, string, int64) (ServiceStatus, error) {
	return ServiceStatus{}, errors.New("site node-a answered a service status that contradicts itself: running with live \"down\"")
}

func TestOpAStatusThatNeverReadsDoesNotSuppressTheStop(t *testing.T) { // round 2, seat 2 nb2 and seat 1 departure 3; fails if a failed status read skips the stop
	for _, mode := range []string{"stopped", "removed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
			r.tick()
			if mode == "stopped" {
				r.store.SetOperatorStop(ctx, "probe")
			} else {
				r.sup.Reading = okReading()
				r.store.RemoveService(ctx, "probe", 1)
			}
			r.wrap = func(ep ServiceEndpoint) ServiceEndpoint { return opMalformedStatus{ep} }
			for i := 0; i < 3; i++ {
				r.now = r.now.Add(time.Minute)
				if g := r.tick(); g == SupProvenDown {
					t.Fatal("a status that never reads cannot prove anything")
				}
				if st, _ := r.site.Status(ctx, "service:probe", 1); !st.Running && st.StoppedAt == 1 {
					return // the stop landed although every status read failed
				}
			}
			t.Fatal("the stop was suppressed by a failing status read")
		})
	}
}

func TestOpManyProvenTombstonesCostNothingAndAreReVerified(t *testing.T) { // seat 2 B2; fails if a proven tombstone is called every tick, never re-read, or deleted
	ctx := context.Background()
	store := NewFakeServiceStore()
	r := newOpRig(t, store, entry("probe", "node-a"))
	r.tick()
	for i := 0; i < 20; i++ {
		n := fmt.Sprintf("old%02d", i)
		store.EnsureService(ctx, n, "node-a")
		store.RemoveService(ctx, n, 1)
	}
	r.sup.Tick(ctx) // each is read once and stopped once: a floor-only record
	base := len(r.site.Calls())
	for i := 0; i < 10; i++ {
		r.sup.Tick(ctx)
	}
	if n := since(r.supRig, base, "stop", "start", "restart"); n != 0 {
		t.Fatalf("proven tombstones were sent %d calls", n)
	}
	// Only the live service's own status read remains: one per tick.
	if n := since(r.supRig, base, "status"); n != 10 {
		t.Fatalf("%d status reads in ten ticks, want only the one live service's", n)
	}
	// A proof is re-verified after the interval: one read per tombstone, no stop.
	r.now = r.now.Add(serviceDownReverify + time.Minute)
	base = len(r.site.Calls())
	r.sup.Tick(ctx)
	if n := since(r.supRig, base, "status"); n != 21 || since(r.supRig, base, "stop") != 0 {
		t.Fatalf("%v", r.site.Calls()[base:])
	}
	if rows, _ := store.ListServiceRows(ctx, true); len(rows) != 21 {
		t.Fatalf("a tombstone is never deleted: %d rows", len(rows))
	}
}

func TestOpAnUnreadableSiteIsRetriedOnABackoffNotEveryTick(t *testing.T) { // seat 2 B2; fails if a tombstone at a dead site is called every tick
	ctx := context.Background()
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.sup.Reading = okReading()
	r.store.RemoveService(ctx, "probe", 1)
	r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opSiteDown{r.site} }
	attempts := 0
	for i := 0; i < 40; i++ { // twenty minutes of 30 s ticks
		r.now = r.now.Add(DefaultServiceSupervisorInterval)
		for _, s := range r.sup.Tick(ctx) {
			if s.Action == SupStopFailed {
				attempts++
			}
		}
	}
	if attempts < 3 || attempts > 8 {
		t.Fatalf("%d attempts in twenty minutes: the backoff must bound them", attempts)
	}
}

func TestOpTheUpPassSendsNothingAfterAStopCommittedBetweenTheListAndTheCall(t *testing.T) { // seat 2 B3 (replaces the old case 13 pin); fails if a start follows a committed stop
	ctx := context.Background()
	for _, variant := range []string{"restart", "first start"} {
		t.Run(variant, func(t *testing.T) {
			store := NewFakeServiceStore()
			r := newOpRig(t, store, entry("probe", "node-a"))
			if variant == "restart" {
				r.tick()
				r.site.Crash("probe")
				r.tick() // first look
			}
			// The operator's stop commits after the tick listed the row, while it reads the status.
			r.wrap = func(ep ServiceEndpoint) ServiceEndpoint {
				return statusEdit{ep, func(*ServiceStatus) { store.SetOperatorStop(ctx, "probe") }}
			}
			base := len(r.site.Calls())
			var got string
			if variant == "restart" {
				got = r.tick()
			} else {
				store.EnsureService(ctx, "probe", "node-a")
				got = r.tick()
			}
			r.wrap = nil
			if got != SupSuperseded {
				t.Fatalf("%s", got)
			}
			if since(r.supRig, base, "start", "restart") != 0 {
				t.Fatalf("a call followed the stop: %v", r.site.Calls()[base:])
			}
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 {
				t.Fatalf("nothing is charged: %v", st.Restarts)
			}
			if g := r.tick(); g != SupStopSent {
				t.Fatalf("the next tick stops it: %s", g)
			}
		})
	}
}
