package vmctl

// Station S7a, home's operator routes for services: list, stop, start (design
// docs/design/service-vm-worker-slice-2026-12-07.md section 11; plan I0.7, I0.14,
// F14, F19). FAILURE LIST, written before the code; every clause is a test below
// (each on the fake store and on the real PostgreSQL store where it reads or
// writes the store). What makes each fail is named in its comment.
//
//	O1  a caller that is not the internal one (a guest address, a relayed request, no token under
//	    enforce) is refused on all three routes, with no site call and no store change
//	O2  nothing can name a computer: a computer's id, a "service:" id and a malformed name are
//	    refused (or not found) before any site call; a computer row is untouched; the list shows
//	    services only
//	O3  stop with a stale epoch, on a removed row and on an unknown service is refused and changes
//	    nothing (no site call, no floor)
//	O4  an operator stop is durable: not undone by the supervisor's next ticks, a new supervisor
//	    (a vmctl restart), or a deploy (a new catalog image and a site that follows it)
//	O5  a stop the site did not answer is an error that says nothing changed, never a success
//	O6  a stop that landed at an epoch the row has since left is reported superseded, not stopped
//	O7  start lifts exactly the stop: it refuses a running, a crashed and a never-stopped service,
//	    and a status it could not read or that is Unknown (epoch unchanged, no restart sent)
//	O8  start after a stop raises the epoch once and the supervisor starts the service (two looks,
//	    one restart counted); a repeat with the same observed epoch is refused and bumps nothing
//	O9  start does not clear a crash-loop hold, and its answer says so; the service stays down
//	O10 start on a tombstone is refused and changes nothing
//	O11 list: placement, the site's status, operator stop, restart count and hold per service; a
//	    removed row is listed and its site is not asked; "unknown" is never "stopped"
//	O12 list is bounded: a hung site gives "unknown" for its services (asked once), the others are
//	    listed, and the call returns within its bound
//	O13 the routes touch only the service store methods and the four service site calls: no
//	    computer call exists on the operator's endpoint (compile-time, ServiceEndpoint) and an
//	    operator act on one service leaves another service's row and floor as they were

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

type opRig struct {
	*supRig
	op  *ServiceOperator
	mux *http.ServeMux
}

func opStores(t *testing.T) map[string]func() ServiceStore {
	return supStores(t)
}

func newOpRig(t *testing.T, store ServiceStore, entries ...sc.CatalogEntry) *opRig {
	t.Helper()
	os, ok := store.(ServiceOperatorStore)
	if !ok {
		t.Fatalf("%T is not a ServiceOperatorStore", store)
	}
	r := &opRig{supRig: newSupRig(t, store, entries...)}
	r.op = &ServiceOperator{Store: os, Endpoints: r.endpoints, Reading: okReading(entries...), HomeID: "node-b", Now: func() time.Time { return r.now }}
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

func (r *opRig) stop(name string, epoch int64) opResp {
	return r.do("POST", "/internal/vmctl/services/"+name+"/stop", `{"epoch":`+opItoa(epoch)+`}`, nil)
}
func (r *opRig) start(name string, epoch int64) opResp {
	return r.do("POST", "/internal/vmctl/services/"+name+"/start", `{"epoch":`+opItoa(epoch)+`}`, nil)
}
func (r *opRig) list() opResp { return r.do("GET", "/internal/vmctl/services", "", nil) }

func opItoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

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

func (r *opRig) row(name string) placement.Placement {
	r.t.Helper()
	rows, err := r.store.ListServices(context.Background(), true)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, p := range rows {
		if p.ComputerID == "service:"+name {
			return p
		}
	}
	r.t.Fatalf("no row %s", name)
	return placement.Placement{}
}

func TestOpRoutesAreInternalCallersOnly(t *testing.T) { // fails if any handler skips isInternalCaller
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	base := len(r.site.Calls())
	cases := map[string]func(*http.Request){
		"a guest address":    func(q *http.Request) { q.RemoteAddr = "10.200.0.2:5000" },
		"no token":           func(q *http.Request) { q.Header.Del(hostauth.Header) },
		"a wrong token":      func(q *http.Request) { q.Header.Set(hostauth.Header, "nope") },
		"a relayed request":  func(q *http.Request) { q.Header.Set("X-Choir-Relayed-Site", "node-a") },
		"a relay guest name": func(q *http.Request) { q.Header.Set("X-Choir-Relayed-Guest", "10.200.0.2") },
	}
	for name, mut := range cases {
		for _, c := range [][3]string{
			{"GET", "/internal/vmctl/services", ""},
			{"POST", "/internal/vmctl/services/probe/stop", `{"epoch":1}`},
			{"POST", "/internal/vmctl/services/probe/start", `{"epoch":1}`},
		} {
			if got := r.do(c[0], c[1], c[2], mut); got.code != http.StatusForbidden {
				t.Fatalf("%s %s %s: %d %s", name, c[0], c[1], got.code, got.body)
			}
		}
	}
	if len(r.site.Calls()) != base || r.row("probe").Epoch != 1 {
		t.Fatalf("a refused caller changed something: %v", r.site.Calls()[base:])
	}
	if st := r.status("probe", 1); !st.Running || st.StoppedAt != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestOpNothingNamesAComputer(t *testing.T) { // fails if a name reaches the store or a site unchecked
	fs := NewFakeServiceStore()
	fs.AddComputerRowForTest(placement.Placement{ComputerID: "computer-1", SiteID: "node-a", Epoch: 1, State: placement.StatePlaced})
	r := newOpRig(t, fs, entry("probe", "node-a"))
	r.tick()
	base := len(r.site.Calls())
	for _, name := range []string{"computer-1", "service:probe", "Service:probe", "%20", "a%2Fb"} {
		for _, verb := range []string{"stop", "start"} {
			got := r.do("POST", "/internal/vmctl/services/"+name+"/"+verb, `{"epoch":1}`, nil)
			if got.code != 400 && got.code != 404 {
				t.Fatalf("%s %s: %d %s", verb, name, got.code, got.body)
			}
		}
	}
	if len(r.site.Calls()) != base {
		t.Fatalf("a computer or malformed name reached a site: %v", r.site.Calls()[base:])
	}
	if rows := fs.ComputerRows(); len(rows) != 1 || rows[0].Epoch != 1 {
		t.Fatalf("%+v", rows)
	}
	if _, ok := r.listItems()["computer-1"]; ok || len(r.listItems()) != 1 {
		t.Fatal("the list names a computer")
	}
}

func TestOpStopRefusalsChangeNothing(t *testing.T) { // fails if the epoch, tombstone or name check is dropped
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			r := newOpRig(t, mk(), entry("probe", "node-a"))
			r.tick()
			base := len(r.nonStatus())
			if got := r.stop("probe", 7); got.code != 409 || !strings.Contains(got.body, sc.CodeStaleEpoch) {
				t.Fatalf("stale epoch: %d %s", got.code, got.body)
			}
			if got := r.stop("nope", 1); got.code != 404 {
				t.Fatalf("unknown: %d %s", got.code, got.body)
			}
			for _, body := range []string{``, `{}`, `{"epoch":0}`, `{"epoch":1,"x":1}`, `{"epoch":1}{"epoch":1}`, `[1]`} {
				if got := r.do("POST", "/internal/vmctl/services/probe/stop", body, nil); got.code != 400 {
					t.Fatalf("body %q: %d %s", body, got.code, got.body)
				}
			}
			if got := r.do("GET", "/internal/vmctl/services/probe/stop", "", nil); got.code != 405 {
				t.Fatalf("GET stop: %d", got.code)
			}
			if len(r.nonStatus()) != base {
				t.Fatalf("a refused stop sent: %v", r.nonStatus()[base:])
			}
			// A tombstone: removed from the catalog.
			r.sup.Reading = okReading()
			r.sup.Tick(context.Background())
			base = len(r.nonStatus())
			if got := r.stop("probe", 1); got.code != 409 || !strings.Contains(got.body, opRemoved) {
				t.Fatalf("tombstone: %d %s", got.code, got.body)
			}
			if len(r.nonStatus()) != base {
				t.Fatal("a stop of a tombstone sent a call")
			}
		})
	}
}

func TestOpAStopIsDurableAcrossTicksARestartAndADeploy(t *testing.T) { // fails if the stop were only a flag in memory, or a floor below the epoch
	ctx := context.Background()
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			e := entry("probe", "node-a")
			r := newOpRig(t, store, e)
			r.tick()
			if got := r.stop("probe", 1); got.code != 200 || !strings.Contains(got.body, `"floor_confirmed":true`) {
				t.Fatalf("stop: %d %s", got.code, got.body)
			}
			if st := r.status("probe", 1); st.Running || st.StoppedAt != 1 {
				t.Fatalf("%+v", st)
			}
			base := len(r.nonStatus())
			check := func(what string, n int) {
				t.Helper()
				for _, got := range r.ticks(n) {
					if got != SupDownByStop {
						t.Fatalf("%s: %s", what, got)
					}
				}
				if len(r.nonStatus()) != base {
					t.Fatalf("%s: the stop was undone: %v", what, r.nonStatus()[base:])
				}
			}
			check("next ticks", 10)
			// vmctl restarts: a new supervisor over the same store and site, nothing in memory.
			r.sup = r.newSupervisor(e)
			check("a vmctl restart", 5)
			// A deploy with a new image: the catalog names it and the site's ceiling follows.
			e2 := e
			e2.Image = caseImageProbe2
			r.site.SetCeilingImage("probe", caseImageProbe2)
			r.sup = r.newSupervisor(e2)
			check("a deploy with a new image", 5)
			// A deploy with the same image, and a second restart.
			r.sup = r.newSupervisor(e2)
			check("a deploy with the same image", 5)
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 {
				t.Fatalf("a stop counted as a crash: %v", st.Restarts)
			}
		})
	}
}

func TestOpAStopThatDidNotLandIsNotASuccess(t *testing.T) { // fails if a transport error or a refusal is answered 200
	r := newOpRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.wrap = func(ServiceEndpoint) ServiceEndpoint { var n int32; shortDeadlines(t); return hangSite{r.site, &n} }
	got := r.stop("probe", 1)
	if got.code != http.StatusBadGateway || !strings.Contains(got.body, "nothing is known to have changed") {
		t.Fatalf("%d %s", got.code, got.body)
	}
	r.wrap = nil
	if st := r.status("probe", 1); !st.Running || st.StoppedAt != 0 {
		t.Fatalf("%+v", st)
	}
	// A site that answers the stop but cannot confirm: success with floor_confirmed false.
	r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opStatusFails{r.site} }
	got = r.stop("probe", 1)
	if got.code != 200 || !strings.Contains(got.body, `"floor_confirmed":false`) {
		t.Fatalf("%d %s", got.code, got.body)
	}
}

// opStatusFails answers every status read with an error.
type opStatusFails struct{ ServiceEndpoint }

func (opStatusFails) Status(context.Context, string, int64) (ServiceStatus, error) {
	return ServiceStatus{}, context.DeadlineExceeded
}

// opBumpingStop raises the row's epoch while the stop is in flight.
type opBumpingStop struct {
	ServiceEndpoint
	store ServiceOperatorStore
}

func (b opBumpingStop) Stop(ctx context.Context, id string, epoch int64) error {
	err := b.ServiceEndpoint.Stop(ctx, id, epoch)
	_, _, _ = b.store.BumpServiceEpoch(ctx, "probe", epoch)
	return err
}

func TestOpAStopThatLandedAtAnOldEpochIsSuperseded(t *testing.T) { // fails if the row is not read again after the site answered
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			r := newOpRig(t, mk(), entry("probe", "node-a"))
			r.tick()
			r.wrap = func(ep ServiceEndpoint) ServiceEndpoint { return opBumpingStop{ep, r.op.Store} }
			got := r.stop("probe", 1)
			if got.code != 409 || !strings.Contains(got.body, opSuperseded) {
				t.Fatalf("%d %s", got.code, got.body)
			}
		})
	}
}

func TestOpStartLiftsOnlyAnOperatorStop(t *testing.T) { // fails if start bumps without reading a floor, or reads an error as "stopped"
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			r := newOpRig(t, mk(), entry("probe", "node-a"))
			r.tick()
			base := len(r.nonStatus())
			expect := func(what string, code int, sub string) {
				t.Helper()
				got := r.start("probe", 1)
				if got.code != code || !strings.Contains(got.body, sub) {
					t.Fatalf("%s: %d %s", what, got.code, got.body)
				}
				if r.row("probe").Epoch != 1 || len(r.nonStatus()) != base {
					t.Fatalf("%s: changed something (epoch %d, calls %v)", what, r.row("probe").Epoch, r.nonStatus()[base:])
				}
			}
			expect("a running service", 409, opNotStopped)
			r.site.Crash("probe")
			expect("a crashed service", 409, opNotStopped)
			r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opStatusFails{r.site} }
			expect("a status that failed", 502, opSiteUnavailable)
			r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opUnknownStatus{r.site} }
			expect("an unknown status", 502, opSiteUnavailable)
		})
	}
}

type opUnknownStatus struct{ ServiceEndpoint }

func (u opUnknownStatus) Status(ctx context.Context, id string, e int64) (ServiceStatus, error) {
	st, err := u.ServiceEndpoint.Status(ctx, id, e)
	st.Unknown, st.StoppedAt = true, 99 // even a floor in the body is not read when the site cannot say
	return st, err
}

func TestOpStartRaisesTheEpochOnceAndTheSupervisorStartsIt(t *testing.T) { // fails if start bumps twice, bumps without the CAS, or the service never comes back
	ctx := context.Background()
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			e := entry("probe", "node-a")
			r := newOpRig(t, store, e)
			r.tick()
			if got := r.stop("probe", 1); got.code != 200 {
				t.Fatalf("%d %s", got.code, got.body)
			}
			got := r.start("probe", 1)
			if got.code != 200 {
				t.Fatalf("%d %s", got.code, got.body)
			}
			var ans StartAnswer
			if err := json.Unmarshal([]byte(got.body), &ans); err != nil || ans.Epoch != 2 || ans.PreviousEpoch != 1 || ans.Hold.Held || !ans.Hold.Known {
				t.Fatalf("%+v %v", ans, err)
			}
			// The same observed epoch again: refused, bumped nothing.
			if again := r.start("probe", 1); again.code != 409 || !strings.Contains(again.body, sc.CodeStaleEpoch) {
				t.Fatalf("repeat: %d %s", again.code, again.body)
			}
			if r.row("probe").Epoch != 2 {
				t.Fatalf("bumped twice: %+v", r.row("probe"))
			}
			// A stop at the old epoch is stale now.
			if s := r.stop("probe", 1); s.code != 409 {
				t.Fatalf("%d %s", s.code, s.body)
			}
			// The supervisor: two looks, one counted restart, healthy.
			if got := r.ticks(3); got[0] != SupFirstLook || got[1] != SupRestarted || got[2] != SupHealthy {
				t.Fatal(got)
			}
			if st := r.status("probe", 2); !st.Running || st.StartedAtMove != 2 {
				t.Fatalf("%+v", st)
			}
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("the start must count as one restart: %v", st.Restarts)
			}
			// And a second stop and start cycle works at epoch 2.
			if s := r.stop("probe", 2); s.code != 200 {
				t.Fatalf("%d %s", s.code, s.body)
			}
			if got := r.ticks(3); got[0] != SupDownByStop {
				t.Fatal(got)
			}
		})
	}
}

func TestOpStartDoesNotClearACrashLoopHold(t *testing.T) { // fails if start clears the restart times or does not report the hold
	ctx := context.Background()
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			r := newOpRig(t, store, entry("probe", "node-a"))
			r.tick()
			for i := 0; i < sc.ServiceMaxRestarts; i++ {
				if _, err := store.RecordServiceRestart(ctx, "probe", r.now.Add(-time.Duration(i)*time.Minute), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := store.ServiceState(ctx, "probe")
			if r.stop("probe", 1).code != 200 {
				t.Fatal("stop")
			}
			got := r.start("probe", 1)
			var ans StartAnswer
			if got.code != 200 || json.Unmarshal([]byte(got.body), &ans) != nil || !ans.Hold.Held || ans.Hold.Restarts != sc.ServiceMaxRestarts ||
				!strings.Contains(ans.Note, "does not clear that hold") {
				t.Fatalf("%d %s", got.code, got.body)
			}
			after, _ := store.ServiceState(ctx, "probe")
			if len(after.Restarts) != len(before.Restarts) {
				t.Fatalf("start touched the restart times: %v -> %v", before.Restarts, after.Restarts)
			}
			// The supervisor still holds it: nothing is started.
			base := len(r.nonStatus())
			for _, g := range r.ticks(6)[1:] {
				if g != SupHeld {
					t.Fatalf("the hold did not hold: %s", g)
				}
			}
			if len(r.nonStatus()) != base {
				t.Fatalf("a held service was sent calls: %v", r.nonStatus()[base:])
			}
			if st := r.status("probe", 2); st.Running {
				t.Fatal("a held service runs")
			}
			// The listing shows the hold.
			if it := r.listItems()["probe"]; !it.Hold.Held || it.Hold.Restarts != sc.ServiceMaxRestarts {
				t.Fatalf("%+v", it)
			}
		})
	}
}

func TestOpStartOnATombstoneIsRefused(t *testing.T) { // fails if start revives a removed row
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			r := newOpRig(t, mk(), entry("probe", "node-a"))
			r.tick()
			r.sup.Reading = okReading()
			r.sup.Tick(context.Background())
			base := len(r.site.Calls())
			if got := r.start("probe", 1); got.code != 409 || !strings.Contains(got.body, opRemoved) {
				t.Fatalf("%d %s", got.code, got.body)
			}
			if r.row("probe").State != placement.StateRemoved || r.row("probe").Epoch != 1 || len(r.site.Calls()) != base {
				t.Fatal("a refused start changed something")
			}
		})
	}
}

func TestOpListReportsEachServiceAndNeverReadsUnknownAsStopped(t *testing.T) { // fails if an error maps to "stopped" or a tombstone is asked
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := mk()
			second := entry("second", "node-a")
			second.Image = caseImageSecond
			gone := entry("gone", "node-a")
			r := newOpRig(t, store, entry("probe", "node-a"), second)
			// A third service that was placed, then left the catalog.
			r.sup.Reading = okReading(entry("probe", "node-a"), second, gone)
			r.sup.Tick(ctx)
			r.sup.Reading = okReading(entry("probe", "node-a"), second)
			r.sup.Tick(ctx)
			if r.stop("second", 1).code != 200 {
				t.Fatal("stop second")
			}
			r.site.Crash("probe")
			base := len(r.site.Calls())
			items := r.listItems()
			if n := countPrefix(r.site.Calls()[base:], "status"); n != 2 {
				t.Fatalf("a removed row was asked, or a live one not: %d status calls", n)
			}
			p, s, g := items["probe"], items["second"], items["gone"]
			if p.SiteStatus != SiteStatusDown {
				t.Fatalf("a crashed service is %q", p.SiteStatus)
			}
			if p.Placement != placement.StatePlaced || !p.InCatalog || p.Epoch != 1 || p.Site != "node-a" || p.OperatorStopped == nil || *p.OperatorStopped {
				t.Fatalf("probe: %+v", p)
			}
			if s.SiteStatus != SiteStatusStopped || s.OperatorStopped == nil || !*s.OperatorStopped {
				t.Fatalf("second: %+v", s)
			}
			if g.SiteStatus != SiteStatusRemoved || g.Placement != placement.StateRemoved || g.InCatalog || g.OperatorStopped != nil {
				t.Fatalf("gone: %+v", g)
			}
			// A site that cannot be read is unknown, with the reason, and no operator_stopped claim.
			r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opStatusFails{r.site} }
			for _, it := range r.listItems() {
				if it.Placement == placement.StatePlaced && (it.SiteStatus != SiteStatusUnknown || it.SiteError == "" || it.OperatorStopped != nil) {
					t.Fatalf("an unreadable site is reported as %+v", it)
				}
			}
			r.wrap = func(ServiceEndpoint) ServiceEndpoint { return opUnknownStatus{r.site} }
			for _, it := range r.listItems() {
				if it.Placement == placement.StatePlaced && (it.SiteStatus != SiteStatusUnknown || it.OperatorStopped != nil) {
					t.Fatalf("an Unknown status is reported as %+v", it)
				}
			}
		})
	}
}

func countPrefix(calls []string, p string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, p) {
			n++
		}
	}
	return n
}

func TestOpListIsBoundedAndASilentSiteGivesUnknownWhileOthersAreListed(t *testing.T) { // fails if the hung site is asked per service or stalls the others
	prevS, prevT := serviceListStatusTimeout, serviceListTotalTimeout
	serviceListStatusTimeout, serviceListTotalTimeout = 60*time.Millisecond, 2*time.Second
	t.Cleanup(func() { serviceListStatusTimeout, serviceListTotalTimeout = prevS, prevT })
	store := NewFakeServiceStore()
	a := NewFakeServiceEndpoint(ServiceCaseSite())
	cfgC := ServiceCaseSite()
	cfgC.ID = "node-c"
	c := NewFakeServiceEndpoint(cfgC)
	var hung int32
	for _, n := range []string{"alpha", "beta", "zeta"} {
		store.EnsureService(context.Background(), n, map[string]string{"alpha": "node-a", "beta": "node-a", "zeta": "node-c"}[n])
	}
	op := &ServiceOperator{Store: store, HomeID: "node-b", Endpoints: func(id string) (ServiceEndpoint, error) {
		switch id {
		case "node-a":
			return hangSite{a, &hung}, nil
		case "node-c":
			return c, nil
		}
		return nil, context.Canceled
	}}
	mux := http.NewServeMux()
	op.RegisterOperatorRoutes(func(p string, h http.HandlerFunc) { mux.HandleFunc(p, h) })
	req := httptest.NewRequest("GET", "/internal/vmctl/services", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set(hostauth.Header, opToken)
	rec := httptest.NewRecorder()
	start := time.Now()
	hostauth.Middleware(mux).ServeHTTP(rec, req)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the list took %s", d)
	}
	var out struct {
		Services []ServiceListItem `json:"services"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Services) != 3 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, it := range out.Services {
		switch it.Name {
		case "alpha", "beta":
			if it.SiteStatus != SiteStatusUnknown || it.SiteError == "" || it.OperatorStopped != nil {
				t.Fatalf("%+v", it)
			}
		case "zeta":
			if it.SiteStatus != SiteStatusNone || it.SiteError != "" || it.OperatorStopped == nil {
				t.Fatalf("a silent site stalled another: %+v", it)
			}
		}
	}
	if n := hung; n != 1 {
		t.Fatalf("a silent site was asked %d times in one call", n)
	}
}

func TestOpAnActOnOneServiceLeavesAnotherAlone(t *testing.T) { // fails if stop or start is not scoped to its name
	for name, mk := range opStores(t) {
		t.Run(name, func(t *testing.T) {
			second := entry("second", "node-a")
			second.Image = caseImageSecond
			r := newOpRig(t, mk(), entry("probe", "node-a"), second)
			r.tick()
			if r.stop("probe", 1).code != 200 || r.start("probe", 1).code != 200 {
				t.Fatal("stop and start")
			}
			if st, err := r.site.Status(context.Background(), "service:second", 1); err != nil || !st.Running || st.StoppedAt != 0 {
				t.Fatalf("%+v %v", st, err)
			}
			if r.row("second").Epoch != 1 {
				t.Fatal("another service's epoch moved")
			}
		})
	}
}
