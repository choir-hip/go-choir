package vmctl

// Station S5a2, home's service supervisor. FAILURE LIST (the plan's S5a2 line
// and I0.7 rules 3 to 5 and 10, with review 1's blocking set; every clause is
// one test below).
//
//	T1  an empty or non-authoritative catalog: the supervisor runs and sends nothing
//	T2  a placed service with no record is started once (boot 1); a healthy one is only looked at
//	T3  a crash: one look does nothing, the second sends service_restart then service_start{Restart}
//	    at boot+1; no stop, no floor
//	T4  an unreachable site, an error from status and Unknown are "unknown": never a look, and they
//	    break a run of looks
//	T5  F8: a record left `starting` by a controller restart is recovered by service_restart then
//	    service_start{Restart, Replaces: boot} at boot+1, never service_stop, no floor
//	T6  N9: home restarts mid-start (a boot in flight): no second start, no restart is accepted
//	T7  I0.7.10: CeilingImage != catalog image waits (nothing sent, nothing counted, one line per
//	    change of the pair) and proceeds when they match; an image change restarts
//	T8  a start refused as a wait: the restart is counted once, no further service_restart is sent
//	    while status is unchanged, the owed start is probed on a status change or after the retry
//	    time, and a first start that waits counts nothing
//	T9  F9: three restarts in an hour, the fourth held; SERVICE-HELD each tick; held_at and
//	    held_reason written; the hold survives a new supervisor and lifts with the window; the
//	    count is durable BEFORE the start is sent (real PostgreSQL store too)
//	T10 a first start refused for a non-wait reason, and a non-wait refusal of service_restart, are
//	    counted and held: the calls sent are bounded
//	T11 F14: removal stops and never deletes; a failed removal stop is retried on a later tick;
//	    an operator stop is not undone; a re-add revives at epoch+1 and starts over with two looks
//	T12 a running copy that outlived a failed removal stop and a re-add is replaced (F8 moves)
//	T13 home-placed, unnamed and site-mismatched rows are not supervised; the placer refuses an
//	    entry naming home
//	T14 a failed boot is recovered by the restart rule and counted; a start whose answer was lost
//	    but applied is healthy on the next look with no second boot
//	T15 a hung site is silent for the rest of the pass: other sites' services are supervised
//	T16 ticks never overlap; Run stops with its context and runs no tick after it
//	T17 a status with no boot epoch is "unknown", not acted on

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

type supRig struct {
	t     *testing.T
	store ServiceStore
	site  *FakeServiceEndpoint
	sup   *ServiceSupervisor
	now   time.Time
	mu    sync.Mutex
	logs  []string
	// wrap lets a test put a decorator between the supervisor and the site.
	wrap func(ServiceEndpoint) ServiceEndpoint
}

func newSupRig(t *testing.T, store ServiceStore, entries ...sc.CatalogEntry) *supRig {
	t.Helper()
	r := &supRig{t: t, store: store, site: NewFakeServiceEndpoint(ServiceCaseSite()), now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	r.sup = r.newSupervisor(entries...)
	return r
}

// newSupervisor is what a vmctl start builds: same store, same site, nothing in memory.
func (r *supRig) endpoints(id string) (ServiceEndpoint, error) {
	if id != r.site.SiteID() {
		return nil, errors.New("no such site " + id)
	}
	if r.wrap != nil {
		return r.wrap(r.site), nil
	}
	return r.site, nil
}

func (r *supRig) newSupervisor(entries ...sc.CatalogEntry) *ServiceSupervisor {
	return &ServiceSupervisor{
		Store: r.store, HomeID: "node-b", Reading: okReading(entries...),
		Endpoints: r.endpoints,
		Placer:    &ServicePlacer{Store: r.store, Endpoints: r.endpoints, HomeID: "node-b"},
		Now:       func() time.Time { return r.now },
		Logf:      func(f string, a ...any) { r.mu.Lock(); r.logs = append(r.logs, fmt.Sprintf(f, a...)); r.mu.Unlock() },
	}
}

func (r *supRig) logged(sub string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, l := range r.logs {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

// tick runs one tick and returns the action for probe.
func (r *supRig) tick() string {
	r.t.Helper()
	for _, s := range r.sup.Tick(context.Background()) {
		if s.Name == "probe" {
			return s.Action
		}
	}
	return ""
}

func (r *supRig) ticks(n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, r.tick())
	}
	return out
}

// nonStatus is the calls that are not a status read.
func (r *supRig) nonStatus() []string {
	var out []string
	for _, c := range r.site.Calls() {
		if !strings.HasPrefix(c, "status ") {
			out = append(out, c)
		}
	}
	return out
}

func (r *supRig) status(name string, epoch int64) ServiceStatus {
	st, err := r.site.Status(context.Background(), "service:"+name, epoch)
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

func (r *supRig) mustBeRunning(name string, boot int64) {
	r.t.Helper()
	st := r.status(name, 1)
	if !st.Running || st.BootEpoch != boot || st.StoppedAt != 0 {
		r.t.Fatalf("want running at boot %d with no floor: %+v", boot, st)
	}
}

// crash takes a running service down and returns when the supervisor has put it back.
func (r *supRig) crashAndRecover() {
	r.t.Helper()
	r.site.Crash("probe")
	if got := r.ticks(2); got[0] != SupFirstLook || got[1] != SupRestarted {
		r.t.Fatalf("crash then two ticks: %v", got)
	}
}

func TestSupEmptyOrUnauthoritativeCatalogDoesNothing(t *testing.T) {
	for name, reading := range map[string]ServiceCatalogReading{
		"empty":       okReading(),
		"unset":       {Status: CatalogUnset},
		"absent":      {Status: CatalogAbsent},
		"corrupt":     {Status: CatalogCorrupt, Err: errors.New("x")},
		"unavailable": {Status: CatalogUnavailable, Err: errors.New("x")},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSupRig(t, NewFakeServiceStore())
			r.sup.Reading = reading
			if got := r.sup.Tick(context.Background()); len(got) != 0 {
				t.Fatalf("%+v", got)
			}
			if len(r.site.Calls()) != 0 {
				t.Fatalf("calls: %v", r.site.Calls())
			}
			if reading.Status == CatalogOK {
				return
			}
			// A placed row that an unusable reading cannot name is not touched either:
			// not supervised, not removed, nothing sent.
			if _, _, err := r.store.EnsureService(context.Background(), "probe", "node-a"); err != nil {
				t.Fatal(err)
			}
			for _, s := range r.sup.Tick(context.Background()) {
				if s.Action != SupNotInCatalog {
					t.Fatalf("%+v", s)
				}
			}
			r.ticks(3)
			if len(r.site.Calls()) != 0 {
				t.Fatalf("calls: %v", r.site.Calls())
			}
			if rows, _ := r.store.ListServices(context.Background(), false); len(rows) != 1 {
				t.Fatalf("a row was removed on an unusable reading: %v", rows)
			}
		})
	}
}

func TestSupStartsOnceAndOnlyLooksAtAHealthyService(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	if got := r.ticks(1)[0]; got != SupStarted {
		t.Fatal(got)
	}
	if got := r.nonStatus(); len(got) != 1 || got[0] != "start probe as service:probe e1 b1 restart=false replaces=0" {
		t.Fatalf("%v", got)
	}
	for i, got := range r.ticks(5) {
		if got != SupHealthy {
			t.Fatalf("tick %d: %s", i, got)
		}
	}
	if len(r.nonStatus()) != 1 {
		t.Fatalf("a healthy service is only looked at: %v", r.nonStatus())
	}
}

func TestSupCrashNeedsTwoLooksThenRestartsWithoutAStop(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.site.Crash("probe")
	before := len(r.nonStatus())
	if got := r.tick(); got != SupFirstLook {
		t.Fatal(got)
	}
	if len(r.nonStatus()) != before {
		t.Fatalf("one look sent something: %v", r.nonStatus())
	}
	if got := r.tick(); got != SupRestarted {
		t.Fatal(got)
	}
	got := r.nonStatus()[before:]
	if len(got) != 2 || got[0] != "restart service:probe body=probe e1 b1" || got[1] != "start probe as service:probe e1 b2 restart=true replaces=1" {
		t.Fatalf("%v", got)
	}
	r.mustBeRunning("probe", 2)
	for _, c := range r.site.Calls() {
		if strings.HasPrefix(c, "stop ") {
			t.Fatalf("a stop leaves a floor: %v", r.site.Calls())
		}
	}
	// A look that finds it healthy again starts the count over.
	r.site.Crash("probe")
	if got := r.tick(); got != SupFirstLook {
		t.Fatalf("looks carried over a recovery: %s", got)
	}
}

// failingStatus decorates the site: Status answers per script, everything else passes through.
type failingStatus struct {
	ServiceEndpoint
	fail func() error
}

func (f failingStatus) Status(ctx context.Context, id string, e int64) (ServiceStatus, error) {
	if err := f.fail(); err != nil {
		return ServiceStatus{}, err
	}
	return f.ServiceEndpoint.Status(ctx, id, e)
}

func TestSupUnknownIsNeverNotRunning(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.site.Crash("probe")
	base := len(r.nonStatus())
	if got := r.tick(); got != SupFirstLook {
		t.Fatal(got)
	}
	// A transport error between the two looks: not a look, and the run restarts.
	broken := true
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return failingStatus{e, func() error {
			if broken {
				return errors.New("tunnel down")
			}
			return nil
		}}
	}
	for i := 0; i < 4; i++ {
		if got := r.tick(); got != SupUnknown {
			t.Fatal(got)
		}
	}
	broken = false
	if got := r.tick(); got != SupFirstLook {
		t.Fatalf("an error counted as, or did not break, the run of looks: %s", got)
	}
	if len(r.nonStatus()) != base {
		t.Fatalf("sent while unknown: %v", r.nonStatus())
	}
	// A refusal is not "not running" either (a typed refusal from status).
	broken = false
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return failingStatus{e, func() error { return sc.Refuse(sc.CodeWrongKind, "x") }}
	}
	if got := r.tick(); got != SupUnknown {
		t.Fatal(got)
	}
	// An unreachable site (no endpoint) is unknown.
	r.wrap = nil
	r.sup.Endpoints = func(string) (ServiceEndpoint, error) { return nil, errors.New("no route") }
	if got := r.tick(); got != SupUnknown {
		t.Fatal(got)
	}
	// The site cannot read its process table: Unknown is not "down".
	r2 := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r2.tick()
	r2.site.SetLive("probe", sc.LiveUnknown)
	for _, got := range r2.ticks(4) {
		if got != SupUnknown {
			t.Fatal(got)
		}
	}
	if len(r2.nonStatus()) != 1 {
		t.Fatalf("%v", r2.nonStatus())
	}
}

func TestSupRecoversAnUnprovenStartingRecordByRestartThenStart(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	spec := sc.ServiceStartSpec{Launch: entry("probe", "node-a").Launch(), BootEpoch: 4}
	r.site.DieMidStart(context.Background(), 1, spec)
	if st := r.status("probe", 1); st.Phase != sc.PhaseStarting || st.Running {
		t.Fatalf("%+v", st)
	}
	if got := r.ticks(2); got[0] != SupFirstLook || got[1] != SupRestarted {
		t.Fatal(got)
	}
	calls := r.nonStatus()
	if len(calls) != 2 || calls[0] != "restart service:probe body=probe e1 b4" || calls[1] != "start probe as service:probe e1 b5 restart=true replaces=4" {
		t.Fatalf("%v", calls)
	}
	r.mustBeRunning("probe", 5)
}

func TestSupHomeRestartMidStartSendsNoSecondStart(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	hold := r.site.HoldNextBoot("probe")
	done := make(chan error, 1)
	go func() {
		done <- r.site.Start(context.Background(), 1, sc.ServiceStartSpec{Launch: entry("probe", "node-a").Launch(), BootEpoch: 1})
	}()
	<-hold.InFlight()
	// A fresh supervisor, as after a restart of vmctl, ticks while the boot is in flight.
	r.sup = r.newSupervisor(entry("probe", "node-a"))
	for _, got := range r.ticks(4) {
		if got != SupFirstLook && got != SupWaitBoot {
			t.Fatal(got)
		}
	}
	hold.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	starts := 0
	for _, c := range r.site.Calls() {
		if strings.HasPrefix(c, "start ") {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("a second start was sent: %v", r.site.Calls())
	}
	if got := r.ticks(2); got[0] != SupHealthy || got[1] != SupHealthy {
		t.Fatal(got)
	}
	if st, _ := r.store.ServiceState(context.Background(), "probe"); len(st.Restarts) != 0 {
		t.Fatalf("a boot in flight counted as a crash: %v", st.Restarts)
	}
}

func TestSupWaitsOnImageSkewAndProceedsWhenTheyMatch(t *testing.T) {
	e := entry("probe", "node-a")
	r := newSupRig(t, NewFakeServiceStore(), e)
	r.tick()
	// Home's catalog moves to the new image; the site's ceiling has not followed.
	e2 := e
	e2.Image = caseImageProbe2
	r.sup.Reading = okReading(e2)
	base := len(r.nonStatus())
	for _, got := range r.ticks(4) {
		if got != SupWaitImage {
			t.Fatal(got)
		}
	}
	if len(r.nonStatus()) != base {
		t.Fatalf("sent during the skew: %v", r.nonStatus())
	}
	r.mustBeRunning("probe", 1) // a running service is left as it is
	if n := r.logged("SERVICE-IMAGE-WAIT site=node-a site_image=" + caseImageProbe + " home_image=" + caseImageProbe2); n != 1 {
		t.Fatalf("one line per change of the pair, got %d: %v", n, r.logs)
	}
	// A crash during the skew stays down, visibly: no start, no count.
	r.site.Crash("probe")
	for _, got := range r.ticks(4) {
		if got != SupWaitImage {
			t.Fatal(got)
		}
	}
	if len(r.nonStatus()) != base {
		t.Fatalf("restarted onto an image the site does not name: %v", r.nonStatus())
	}
	if st, _ := r.store.ServiceState(context.Background(), "probe"); len(st.Restarts) != 0 {
		t.Fatalf("%v", st.Restarts)
	}
	// The site follows: two looks, then the same two moves on the new image.
	r.site.SetCeilingImage("probe", caseImageProbe2)
	if got := r.ticks(3); got[0] != SupFirstLook || got[1] != SupRestarted || got[2] != SupHealthy {
		t.Fatal(got)
	}
	if st := r.status("probe", 1); !st.Running || st.RunningImage != caseImageProbe2 || st.StoppedAt != 0 {
		t.Fatalf("%+v", st)
	}
	// The pair changed again (the site's ceiling now differs): a new line.
	r.site.SetCeilingImage("probe", caseImageProbe)
	r.ticks(2)
	if n := r.logged("SERVICE-IMAGE-WAIT"); n != 2 {
		t.Fatalf("%d lines: %v", n, r.logs)
	}
}

func TestSupAnImageChangeOnARunningServiceRestartsItOnce(t *testing.T) {
	e := entry("probe", "node-a")
	r := newSupRig(t, NewFakeServiceStore(), e)
	r.tick()
	r.site.SetCeilingImage("probe", caseImageProbe2)
	e.Image = caseImageProbe2
	r.sup.Reading = okReading(e)
	if got := r.tick(); got != SupRestarted {
		t.Fatal(got)
	}
	if st := r.status("probe", 1); !st.Running || st.RunningImage != caseImageProbe2 || st.BootEpoch != 2 || st.StoppedAt != 0 {
		t.Fatalf("%+v", st)
	}
	if got := r.ticks(3); got[0] != SupHealthy {
		t.Fatal(got)
	}
	if st, _ := r.store.ServiceState(context.Background(), "probe"); len(st.Restarts) != 1 {
		t.Fatalf("%v", st.Restarts)
	}
}

// counting decorates the site: it counts the mutating calls that reach it.
type counting struct {
	ServiceEndpoint
	mu                      *sync.Mutex
	starts, restarts, stops *int
	start, restart          func() error // when set, the call answers this and does not reach the site
}

func (f counting) Start(ctx context.Context, e int64, s sc.ServiceStartSpec) error {
	f.mu.Lock()
	*f.starts++
	f.mu.Unlock()
	if f.start != nil {
		if err := f.start(); err != nil {
			return err
		}
	}
	return f.ServiceEndpoint.Start(ctx, e, s)
}
func (f counting) Restart(ctx context.Context, id string, e, b int64) error {
	f.mu.Lock()
	*f.restarts++
	f.mu.Unlock()
	if f.restart != nil {
		if err := f.restart(); err != nil {
			return err
		}
	}
	return f.ServiceEndpoint.Restart(ctx, id, e, b)
}

func (r *supRig) counts(start, restart func() error) (*int, *int) {
	var mu sync.Mutex
	var starts, restarts, stops int
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return counting{ServiceEndpoint: e, mu: &mu, starts: &starts, restarts: &restarts, stops: &stops, start: start, restart: restart}
	}
	return &starts, &restarts
}

func TestSupAStartRefusedAsAWaitIsNotRetriedEveryTick(t *testing.T) {
	for _, code := range []string{sc.CodeImageNotCurrent, sc.CodeReleaseMissing} {
		t.Run(code, func(t *testing.T) {
			ctx := context.Background()
			r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
			refuse := true
			starts, restarts := r.counts(func() error {
				if refuse {
					return sc.Refuse(code, "x")
				}
				return nil
			}, nil)
			// A first start refused as a wait: one probe, nothing counted, then silence.
			for _, got := range r.ticks(10) {
				if got != SupWaitImage {
					t.Fatal(got)
				}
			}
			if *starts != 1 || *restarts != 0 {
				t.Fatalf("a first start waited and was retried: starts=%d restarts=%d", *starts, *restarts)
			}
			if n := r.logged("SERVICE-IMAGE-WAIT"); n != 1 {
				t.Fatalf("one line per state, got %d: %v", n, r.logs)
			}
			if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 {
				t.Fatalf("a first start that waits counts nothing: %v", st.Restarts)
			}
			// Let it start, crash it, and refuse the start half of the restart.
			refuse = false
			r.now = r.now.Add(serviceWaitRetry + time.Second)
			if got := r.tick(); got != SupStarted {
				t.Fatal(got)
			}
			refuse = true
			r.site.Crash("probe")
			*starts, *restarts = 0, 0
			if got := r.ticks(2); got[0] != SupFirstLook || got[1] != SupWaitImage {
				t.Fatal(got)
			}
			// The stop half ran once and was counted once; nothing is sent while status is unchanged.
			// The status changed from the one read before the refused call (the
			// record is stopped now): the owed start is probed once, refused again,
			// and then nothing is sent while the new status stays.
			for _, got := range r.ticks(20) {
				if got != SupWaitImage {
					t.Fatal(got)
				}
			}
			if *restarts != 1 || *starts != 2 {
				t.Fatalf("service_restart repeated during a wait: restarts=%d starts=%d", *restarts, *starts)
			}
			if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("%v", st.Restarts)
			}
			// After the retry time only the owed start half is probed, never a service_restart.
			r.now = r.now.Add(serviceWaitRetry + time.Second)
			if got := r.tick(); got != SupWaitImage {
				t.Fatal(got)
			}
			if *restarts != 1 || *starts != 3 {
				t.Fatalf("restarts=%d starts=%d", *restarts, *starts)
			}
			// It proceeds the moment the refusal ends, with no further count.
			refuse = false
			r.now = r.now.Add(serviceWaitRetry + time.Second)
			if got := r.tick(); got != SupRestarted {
				t.Fatal(got)
			}
			r.mustBeRunning("probe", 2)
			if *restarts != 1 {
				t.Fatalf("restarts=%d", *restarts)
			}
			if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("%v", st.Restarts)
			}
		})
	}
	// release_missing the real way: the site's ceiling names an image its release directory lacks.
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.site.cfg.Images = map[string]FakeServiceImage{}
	for _, got := range r.ticks(10) {
		if got != SupWaitImage {
			t.Fatal(got)
		}
	}
	if len(r.nonStatus()) != 1 {
		t.Fatalf("%v", r.nonStatus())
	}
}

func TestSupCrashLoopIsHeldAtTheFourthAndLiftsWithTheWindow(t *testing.T) {
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) { crashLoop(t, mk()) })
	}
}

func crashLoop(t *testing.T, store ServiceStore) {
	ctx := context.Background()
	r := newSupRig(t, store, entry("probe", "node-a"))
	r.tick()
	t0 := r.now
	for i := 0; i < 3; i++ {
		r.now = t0.Add(time.Duration(i) * 10 * time.Minute)
		r.crashAndRecover()
	}
	if st, _ := store.ServiceState(ctx, "probe"); st.HeldAt != nil {
		t.Fatalf("held before the bound: %+v", st)
	}
	r.now = t0.Add(30 * time.Minute)
	r.site.Crash("probe")
	base := len(r.nonStatus())
	got := r.ticks(6)
	if got[0] != SupFirstLook {
		t.Fatal(got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] != SupHeld {
			t.Fatalf("tick %d: %v", i, got)
		}
	}
	if len(r.nonStatus()) != base {
		t.Fatalf("a fourth restart was sent: %v", r.nonStatus()[base:])
	}
	if n := r.logged("SERVICE-HELD"); n != 5 {
		t.Fatalf("SERVICE-HELD on each tick that sees it down: %d: %v", n, r.logs)
	}
	st, _ := store.ServiceState(ctx, "probe")
	if len(st.Restarts) != 3 {
		t.Fatalf("the refused request must not append: %v", st.Restarts)
	}
	if st.HeldAt == nil || st.HeldReason == "" {
		t.Fatalf("held_at and held_reason are written when the hold engages: %+v", st)
	}
	// A vmctl restart: a new supervisor over the same store is still held.
	r.sup = r.newSupervisor(entry("probe", "node-a"))
	for i, g := range r.ticks(3) {
		if i > 0 && g != SupHeld {
			t.Fatalf("%v", g)
		}
	}
	if len(r.nonStatus()) != base {
		t.Fatalf("the hold did not survive a restart: %v", r.nonStatus()[base:])
	}
	// The window passes for the oldest restart only (t0): two remain inside it.
	r.now = t0.Add(61 * time.Minute)
	if got := r.ticks(2); got[0] != SupRestarted || got[1] != SupHealthy {
		t.Fatalf("the hold did not lift: %v", got)
	}
	r.mustBeRunning("probe", 5)
	if st, _ := store.ServiceState(ctx, "probe"); st.HeldAt != nil {
		t.Fatalf("a successful append clears the hold fields: %+v", st)
	}
}

func supStores(t *testing.T) map[string]func() ServiceStore {
	return map[string]func() ServiceStore{
		"fake": func() ServiceStore { return NewFakeServiceStore() },
		"pg":   func() ServiceStore { return newMoveWorld(t).store },
	}
}

func TestSupRemovalStopsNeverDeletesAndAnOperatorStopIsNotUndone(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			e := entry("probe", "node-a")
			r := newSupRig(t, store, e)
			r.tick()

			// Removal: the placer's one stop; the supervisor never starts a tombstone.
			r.sup.Reading = okReading()
			if got := r.sup.Tick(ctx); len(got) != 0 {
				t.Fatalf("a tombstone was supervised: %+v", got)
			}
			rows, _ := store.ListServices(ctx, true)
			if len(rows) != 1 || rows[0].State != placement.StateRemoved {
				t.Fatalf("never deleted: %+v", rows)
			}
			base := len(r.nonStatus())
			for i := 0; i < 5; i++ {
				if got := r.sup.Tick(ctx); len(got) != 0 {
					t.Fatalf("a tombstone was supervised: %+v", got)
				}
			}
			if len(r.nonStatus()) != base {
				t.Fatalf("a held floor is stopped again: %v", r.nonStatus()[base:])
			}
			if st := r.status("probe", 1); st.Running || st.StoppedAt != 1 {
				t.Fatalf("stopped with a floor: %+v", st)
			}

			// Re-add at the same site: epoch 2, state fresh: two looks, then the restart.
			r.sup.Reading = okReading(e)
			if got := r.ticks(3); got[0] != SupFirstLook || got[1] != SupRestarted || got[2] != SupHealthy {
				t.Fatal(got)
			}
			if st := r.status("probe", 2); !st.Running || st.StoppedAt != 1 || st.StartedAtMove != 2 {
				t.Fatalf("%+v", st)
			}

			// An operator's stop (a floor at the row's epoch) is final.
			if err := r.site.Stop(ctx, "service:probe", 2); err != nil {
				t.Fatal(err)
			}
			base = len(r.nonStatus())
			for _, got := range r.ticks(20) {
				if got != SupDownByStop {
					t.Fatal(got)
				}
			}
			if len(r.nonStatus()) != base {
				t.Fatalf("an operator stop was undone: %v", r.nonStatus()[base:])
			}
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("%v", st.Restarts)
			}
		})
	}
}

func TestSupAFailedRemovalStopIsRetriedByALaterTick(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			r := newSupRig(t, store, entry("probe", "node-a"))
			r.tick()
			r.site.FailNextStop("probe")
			r.sup.Reading = okReading()
			r.sup.Tick(ctx) // tombstoned; the stop is refused
			if st := r.status("probe", 1); !st.Running || st.StoppedAt != 0 {
				t.Fatalf("the failed stop must leave it running: %+v", st)
			}
			r.sup.Tick(ctx) // the next tick's placer pass stops it
			if st := r.status("probe", 1); st.Running || st.StoppedAt != 1 {
				t.Fatalf("%+v", st)
			}
			rows, _ := store.ListServices(ctx, true)
			if len(rows) != 1 || rows[0].State != placement.StateRemoved || rows[0].Epoch != 1 {
				t.Fatalf("never deleted: %+v", rows)
			}
			stops := 0
			for _, c := range r.site.Calls() {
				if strings.HasPrefix(c, "stop ") {
					stops++
				}
			}
			if stops != 2 {
				t.Fatalf("one failed stop and one that landed: %v", r.site.Calls())
			}
		})
	}
}

func TestSupAnOldCopyThatOutlivedAFailedRemovalStopIsReplaced(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			e := entry("probe", "node-a")
			r := newSupRig(t, mk(), e)
			r.tick()
			r.site.FailNextStop("probe")
			r.sup.Reading = okReading()
			r.sup.Tick(ctx) // tombstoned at epoch 1; the old copy still runs
			r.sup.Reading = okReading(e)
			base := len(r.nonStatus())
			// Re-added at epoch 2: the old copy has the right image and digest but
			// was booted at epoch 1. It is not healthy: the F8 moves replace it.
			if got := r.tick(); got != SupRestarted {
				t.Fatalf("an old copy was taken for healthy: %s", got)
			}
			calls := r.nonStatus()[base:]
			if len(calls) != 2 || calls[0] != "restart service:probe body=probe e2 b1" || calls[1] != "start probe as service:probe e2 b2 restart=true replaces=1" {
				t.Fatalf("%v", calls)
			}
			if st := r.status("probe", 2); !st.Running || st.StartedAtMove != 2 || st.BootEpoch != 2 || st.StoppedAt != 0 {
				t.Fatalf("%+v", st)
			}
			if got := r.ticks(2); got[0] != SupHealthy {
				t.Fatal(got)
			}
		})
	}
}

func TestSupRefusesHomePlacedUnnamedAndMismatchedRows(t *testing.T) {
	ctx := context.Background()
	store := NewFakeServiceStore()
	r := newSupRig(t, store, entry("probe", "node-a"))
	r.sup.Placer = nil // rows are placed by hand: the placer would tombstone the unnamed one
	for _, n := range []struct{ name, site string }{{"probe", "node-a"}, {"homey", "node-b"}, {"orphan", "node-a"}, {"moved", "node-a"}} {
		if _, _, err := store.EnsureService(ctx, n.name, n.site); err != nil {
			t.Fatal(err)
		}
	}
	r.sup.Reading = okReading(entry("probe", "node-a"), entry("homey", "node-b"), entry("moved", "node-c"))
	got := map[string]string{}
	for _, s := range r.sup.Tick(ctx) {
		got[s.Name] = s.Action
	}
	if got["homey"] != SupHomePlaced || got["orphan"] != SupNotInCatalog || got["moved"] != SupSiteMismatch || got["probe"] != SupStarted {
		t.Fatalf("%v", got)
	}
	for _, c := range r.site.Calls() {
		if strings.Contains(c, "homey") || strings.Contains(c, "orphan") || strings.Contains(c, "moved") {
			t.Fatalf("%v", r.site.Calls())
		}
	}
	// The placer refuses an entry that names the home site: no row is made.
	p := &ServicePlacer{Store: NewFakeServiceStore(), Endpoints: r.endpoints, HomeID: "node-b"}
	rep := p.Apply(ctx, okReading(entry("homey", "node-b")))
	if len(rep.Refused) != 1 || len(rep.Placed) != 0 {
		t.Fatalf("%+v", rep)
	}
	if rows, _ := p.Store.ListServices(ctx, true); len(rows) != 0 {
		t.Fatalf("%v", rows)
	}
}

func TestSupAFailedBootIsRecoveredAndCounted(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.site.FailNextBoot("probe")
	if got := r.tick(); got != SupFailed {
		t.Fatal(got)
	}
	if st := r.status("probe", 1); st.Running || st.Phase != sc.PhaseStopped {
		t.Fatalf("%+v", st)
	}
	if got := r.ticks(2); got[0] != SupFirstLook || got[1] != SupRestarted {
		t.Fatal(got)
	}
	r.mustBeRunning("probe", 2)
	// The failed first boot and the restart that recovered it are both counted.
	if st, _ := r.store.ServiceState(context.Background(), "probe"); len(st.Restarts) != 2 {
		t.Fatalf("%v", st.Restarts)
	}
}

func TestSupRestartOfAnUnreadBootIsUnknown(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.tick()
	r.site.Crash("probe")
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return statusEdit{e, func(s *ServiceStatus) { s.BootEpoch = 0 }}
	}
	got := r.ticks(4)
	if got[0] != SupFirstLook || got[1] != SupUnknown || got[2] != SupFirstLook || got[3] != SupUnknown {
		t.Fatal(got)
	}
	if n := len(r.nonStatus()); n != 1 {
		t.Fatalf("%v", r.nonStatus())
	}
}

type statusEdit struct {
	ServiceEndpoint
	edit func(*ServiceStatus)
}

func (f statusEdit) Status(ctx context.Context, id string, e int64) (ServiceStatus, error) {
	st, err := f.ServiceEndpoint.Status(ctx, id, e)
	f.edit(&st)
	return st, err
}

// slowStatus counts overlap: the supervisor's ticks must never run together.
type slowStatus struct {
	ServiceEndpoint
	in, peak *int32
}

func (f slowStatus) Status(ctx context.Context, id string, e int64) (ServiceStatus, error) {
	n := atomic.AddInt32(f.in, 1)
	for {
		p := atomic.LoadInt32(f.peak)
		if n <= p || atomic.CompareAndSwapInt32(f.peak, p, n) {
			break
		}
	}
	time.Sleep(15 * time.Millisecond)
	defer atomic.AddInt32(f.in, -1)
	return f.ServiceEndpoint.Status(ctx, id, e)
}

func TestSupTicksNeverOverlap(t *testing.T) {
	store := NewFakeServiceStore()
	r := newSupRig(t, store, entry("probe", "node-a"))
	var in, peak int32
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint { return slowStatus{e, &in, &peak} }
	// A computer row beside the service rows is never touched.
	store.AddComputerRowForTest(placement.Placement{ComputerID: "computer-x", SiteID: "node-a", Epoch: 7, State: placement.StatePlaced})
	computers := store.ComputerRows()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r.sup.Tick(context.Background()) }()
	}
	wg.Wait()
	if p := atomic.LoadInt32(&peak); p != 1 {
		t.Fatalf("ticks overlapped: %d", p)
	}
	r.mustBeRunning("probe", 1)
	after := store.ComputerRows()
	if len(after) != len(computers) || after[0] != computers[0] {
		t.Fatalf("a computer row changed: %+v", after)
	}
	for _, c := range r.site.Calls() {
		if strings.Contains(c, "computer-x") {
			t.Fatal(c)
		}
	}
}

// cancelOnStatus cancels a context when the first status is read.
type cancelOnStatus struct {
	ServiceEndpoint
	cancel context.CancelFunc
	n      *int32
}

func (f cancelOnStatus) Status(ctx context.Context, id string, e int64) (ServiceStatus, error) {
	atomic.AddInt32(f.n, 1)
	f.cancel()
	return f.ServiceEndpoint.Status(ctx, id, e)
}

func TestSupRunStopsWithItsContextAndRunsNoTickAfterIt(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	ctx, cancel := context.WithCancel(context.Background())
	var n int32
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint { return cancelOnStatus{e, cancel, &n} }
	done := make(chan struct{})
	go func() { r.sup.Run(ctx, time.Nanosecond); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
	// The tick that was running when the context ended read one status (the
	// placer's pass reads none for a placed service); no later tick ran.
	if got := atomic.LoadInt32(&n); got != 1 {
		t.Fatalf("status reads: %d", got)
	}
}

func TestSupRefusedFirstStartsAndRestartsAreCountedAndHeld(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name+"/first start", func(t *testing.T) {
			r := newSupRig(t, mk(), entry("probe", "node-a"))
			starts, _ := r.counts(func() error { return sc.Refuse(sc.CodeImageCreateFailed, "no space") }, nil)
			got := r.ticks(12)
			if *starts != sc.ServiceMaxRestarts {
				t.Fatalf("a refused first start was sent %d times in 12 ticks, want %d", *starts, sc.ServiceMaxRestarts)
			}
			for i, g := range got {
				if i < sc.ServiceMaxRestarts && g != SupFailed || i >= sc.ServiceMaxRestarts && g != SupHeld {
					t.Fatalf("%v", got)
				}
			}
			if st, _ := r.store.ServiceState(ctx, "probe"); st.HeldAt == nil || len(st.Restarts) != 3 {
				t.Fatalf("%+v", st)
			}
			// The window passes and the refusal has ended: it starts.
			r.wrap = nil
			r.now = r.now.Add(61 * time.Minute)
			if g := r.tick(); g != SupStarted {
				t.Fatal(g)
			}
		})
		t.Run(name+"/restart", func(t *testing.T) {
			r := newSupRig(t, mk(), entry("probe", "node-a"))
			r.tick()
			r.site.Crash("probe")
			_, restarts := r.counts(nil, func() error { return sc.Refuse(sc.CodeNotProvenDown, "x") })
			r.ticks(40)
			if *restarts != sc.ServiceMaxRestarts {
				t.Fatalf("a refused service_restart was sent %d times in 40 ticks, want %d", *restarts, sc.ServiceMaxRestarts)
			}
			if st, _ := r.store.ServiceState(ctx, "probe"); st.HeldAt == nil || len(st.Restarts) != 3 {
				t.Fatalf("%+v", st)
			}
		})
	}
}

// TestSupTheRestartIsCountedBeforeTheStartIsSent: a home that dies while the
// start is in flight has already made the count durable.
func TestSupTheRestartIsCountedBeforeTheStartIsSent(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			r := newSupRig(t, store, entry("probe", "node-a"))
			r.tick()
			r.site.Crash("probe")
			var seen = -1
			r.counts(func() error {
				// This is the start half of the restart: read what the store holds now.
				st, _ := store.ServiceState(ctx, "probe")
				seen = len(st.Restarts)
				return errors.New("home died here") // the call never reaches the site
			}, nil)
			r.ticks(2)
			if seen != 1 {
				t.Fatalf("the start was sent with %d restarts recorded, want 1", seen)
			}
			// A new home sees the count.
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("%v", st.Restarts)
			}
		})
	}
}

func TestSupAStartWhoseAnswerWasLostButApplied(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint { return lostAnswer{e} }
	if got := r.tick(); got != SupFailed {
		t.Fatal(got)
	}
	// The site booted: the next look is healthy and nothing is sent again.
	r.wrap = nil
	if got := r.tick(); got != SupHealthy {
		t.Fatal(got)
	}
	starts := 0
	for _, c := range r.site.Calls() {
		if strings.HasPrefix(c, "start ") {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("%v", r.site.Calls())
	}
	// The same for the start half of a restart.
	r.site.Crash("probe")
	r.ticks(1)
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint { return lostAnswer{e} }
	if got := r.tick(); got != SupFailed {
		t.Fatal(got)
	}
	r.wrap = nil
	if got := r.tick(); got != SupHealthy {
		t.Fatal(got)
	}
	r.mustBeRunning("probe", 2)
	// The lost answer of the first start is counted once (an unknown outcome is a
	// failed attempt) and the restart is counted once; the lost answer of that
	// restart's start half is not counted again: two in all.
	if st, _ := r.store.ServiceState(context.Background(), "probe"); len(st.Restarts) != 2 {
		t.Fatalf("%v", st.Restarts)
	}
}

// lostAnswer applies every start at the site and then loses the answer.
type lostAnswer struct {
	ServiceEndpoint
}

func (f lostAnswer) Start(ctx context.Context, e int64, s sc.ServiceStartSpec) error {
	if err := f.ServiceEndpoint.Start(ctx, e, s); err != nil {
		return err
	}
	return errors.New("the answer never arrived")
}

// deadSite answers every status with a transport error and counts them.
type deadSite struct {
	ServiceEndpoint
	n *int32
}

func (f deadSite) Status(context.Context, string, int64) (ServiceStatus, error) {
	atomic.AddInt32(f.n, 1)
	return ServiceStatus{}, errors.New("tunnel down")
}

func TestSupAHungSiteIsSilentForTheRestOfThePassAndOthersAreServed(t *testing.T) {
	ctx := context.Background()
	store := NewFakeServiceStore()
	a := NewFakeServiceEndpoint(ServiceCaseSite())
	cfgB := ServiceCaseSite()
	cfgB.ID = "node-c"
	b := NewFakeServiceEndpoint(cfgB)
	var dead int32
	sup := &ServiceSupervisor{
		Store: store, HomeID: "node-b", Now: time.Now,
		Endpoints: func(id string) (ServiceEndpoint, error) {
			switch id {
			case "node-a":
				return deadSite{a, &dead}, nil
			case "node-c":
				return b, nil
			}
			return nil, errors.New("no site")
		},
	}
	second := entry("second", "node-a")
	second.Image = caseImageSecond
	// Two services on the dead site, then one on the live one (names sort probe, second, zeta).
	b.AddImage(caseImageProbe, FakeServiceImage{IsService: true, ServiceName: "probe"})
	sup.Reading = okReading(entry("probe", "node-a"), second, entry("zeta", "node-c"))
	cfgZ := b.cfg.Ceiling.Services["probe"]
	b.cfg.Ceiling.Services["zeta"] = cfgZ
	b.AddImage(caseImageProbe, FakeServiceImage{IsService: true, ServiceName: "zeta"})
	sup.Placer = &ServicePlacer{Store: store, Endpoints: sup.Endpoints}
	got := map[string]string{}
	for _, s := range sup.Tick(ctx) {
		got[s.Name] = s.Action
	}
	if got["probe"] != SupUnknown || got["second"] != SupUnknown {
		t.Fatalf("%v", got)
	}
	if n := atomic.LoadInt32(&dead); n != 1 {
		t.Fatalf("a silent site was asked %d times in one pass", n)
	}
	if got["zeta"] != SupStarted {
		t.Fatalf("a hung site stalled another site's service: %v", got)
	}
}

// hangSite answers every call by BLOCKING until its context ends, the way a site
// behind a blackholed tunnel does: no error comes back, only the deadline.
type hangSite struct {
	ServiceEndpoint
	n *int32
}

func (f hangSite) hang(ctx context.Context) error {
	atomic.AddInt32(f.n, 1)
	<-ctx.Done() // hang-guard: the supervisor's own deadline ends it
	return ctx.Err()
}
func (f hangSite) Status(ctx context.Context, _ string, _ int64) (ServiceStatus, error) {
	return ServiceStatus{}, f.hang(ctx)
}
func (f hangSite) Start(ctx context.Context, _ int64, _ sc.ServiceStartSpec) error {
	return f.hang(ctx)
}
func (f hangSite) Stop(ctx context.Context, _ string, _ int64) error       { return f.hang(ctx) }
func (f hangSite) Restart(ctx context.Context, _ string, _, _ int64) error { return f.hang(ctx) }

func shortDeadlines(t *testing.T) {
	st, sa, so := serviceStatusTimeout, serviceStartTimeout, serviceStopTimeout
	serviceStatusTimeout, serviceStartTimeout, serviceStopTimeout = 60*time.Millisecond, 120*time.Millisecond, 90*time.Millisecond
	t.Cleanup(func() { serviceStatusTimeout, serviceStartTimeout, serviceStopTimeout = st, sa, so })
}

func TestSupABlockedSiteCostsOneDeadlineAndOthersAreServed(t *testing.T) {
	shortDeadlines(t)
	ctx := context.Background()
	store := NewFakeServiceStore()
	cfgC := ServiceCaseSite()
	cfgC.ID = "node-c"
	c := NewFakeServiceEndpoint(cfgC)
	var hung int32
	hang := hangSite{NewFakeServiceEndpoint(ServiceCaseSite()), &hung}
	sup := &ServiceSupervisor{
		Store: store, HomeID: "node-b", Now: time.Now,
		Endpoints: func(id string) (ServiceEndpoint, error) {
			switch id {
			case "node-a":
				return hang, nil
			case "node-c":
				return c, nil
			}
			return nil, errors.New("no site")
		},
	}
	sup.Placer = &ServicePlacer{Store: store, Endpoints: sup.Endpoints}
	// A service on the hung site that the catalog dropped (a removal stop to
	// send), one on it to supervise, and one on the live site to start.
	if _, _, err := store.EnsureService(ctx, "second", "node-a"); err != nil {
		t.Fatal(err)
	}
	zeta := entry("zeta", "node-c")
	c.cfg.Ceiling.Services["zeta"] = c.cfg.Ceiling.Services["probe"]
	c.AddImage(caseImageProbe, FakeServiceImage{IsService: true, ServiceName: "zeta"})
	sup.Reading = okReading(entry("probe", "node-a"), zeta)

	start := time.Now()
	got := map[string]string{}
	for _, s := range sup.Tick(ctx) {
		got[s.Name] = s.Action
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("a blocked site held the tick for %s", d)
	}
	if got["zeta"] != SupStarted || got["probe"] != SupUnknown {
		t.Fatalf("%v", got)
	}
	if n := atomic.LoadInt32(&hung); n != 1 {
		t.Fatalf("the blocked site was called %d times in one pass (the removal stop only)", n)
	}
	// Next pass: the tombstone's floor read is the first call and the only one.
	atomic.StoreInt32(&hung, 0)
	start = time.Now()
	got = map[string]string{}
	for _, s := range sup.Tick(ctx) {
		got[s.Name] = s.Action
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("a blocked site held the tick for %s", d)
	}
	if got["zeta"] != SupHealthy || got["probe"] != SupUnknown {
		t.Fatalf("%v", got)
	}
	if n := atomic.LoadInt32(&hung); n != 1 {
		t.Fatalf("the blocked site was called %d times in one pass (the tombstone read only)", n)
	}
	// A start that blocks is cut by its own deadline too.
	c.Crash("zeta")
	sup.Endpoints = func(id string) (ServiceEndpoint, error) {
		if id == "node-c" {
			return hangSite{hangStatusOK{c}, &hung}, nil
		}
		return hang, nil
	}
	sup.Placer.Endpoints = sup.Endpoints
	atomic.StoreInt32(&hung, 0)
	start = time.Now()
	sup.Tick(ctx)
	sup.Tick(ctx)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("a blocked start held the tick for %s", d)
	}
}

// hangStatusOK passes status to the site (so the supervisor reaches a mutating call).
type hangStatusOK struct{ *FakeServiceEndpoint }

func TestSupAPlacerFloorReadIsNotHeldOnAnUnknownAnswer(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	p := r.sup.Placer
	row := placement.Placement{ComputerID: "service:probe", SiteID: "node-a", Epoch: 1}
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return statusEdit{e, func(s *ServiceStatus) { s.Unknown, s.StoppedAt, s.Running = true, 5, false }}
	}
	if held, err := p.floorHeld(context.Background(), row, NewSiteSilence()); held || err == nil {
		t.Fatalf("an unknown answer was taken as held: %v %v", held, err)
	}
}

func TestSupThePlacerSaysNothingTwice(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore())
	var lines []string
	r.sup.Placer.Logf = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	r.sup.Reading = ServiceCatalogReading{Status: CatalogAbsent}
	for i := 0; i < 5; i++ {
		r.sup.Tick(context.Background())
	}
	if len(lines) != 1 {
		t.Fatalf("%v", lines)
	}
	// A tombstone whose floor is held is read once, then not again by this process.
	r.sup.Reading = okReading(entry("probe", "node-a"))
	r.tick()
	r.sup.Reading = okReading()
	r.sup.Tick(context.Background())
	r.sup.Tick(context.Background())
	base := len(r.site.Calls())
	for i := 0; i < 5; i++ {
		r.sup.Tick(context.Background())
	}
	if len(r.site.Calls()) != base {
		t.Fatalf("a held tombstone is read every tick: %v", r.site.Calls()[base:])
	}
}

func TestSupAStartingRecordIsStartingWhateverRunningSays(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.site.DieMidStart(context.Background(), 1, sc.ServiceStartSpec{Launch: entry("probe", "node-a").Launch(), BootEpoch: 1})
	// The real controller's liveness is true once the VM process exists, before
	// the record is `running` (I0.5: no RunningImage while starting).
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return statusEdit{e, func(s *ServiceStatus) {
			if s.Phase == sc.PhaseStarting {
				s.Running, s.Healthy = true, true
			}
		}}
	}
	base := len(r.nonStatus())
	if got := r.tick(); got != SupFirstLook {
		t.Fatalf("a starting record read as a running service with the wrong image: %s", got)
	}
	if len(r.nonStatus()) != base {
		t.Fatalf("%v", r.nonStatus()[base:])
	}
}

func TestSupAStatusWithNoRecordButABootEpochIsNotActedOn(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	r.wrap = func(e ServiceEndpoint) ServiceEndpoint {
		return statusEdit{e, func(s *ServiceStatus) { s.BootEpoch = 3 }}
	}
	for _, got := range r.ticks(3) {
		if got != SupUnknown {
			t.Fatal(got)
		}
	}
	if len(r.nonStatus()) != 0 {
		t.Fatalf("%v", r.nonStatus())
	}
}

func TestSupTheOwedStartIsNeitherCountedTwiceNorSentWhileHeld(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			r := newSupRig(t, store, entry("probe", "node-a"))
			r.tick()
			mode := "wait"
			starts, _ := r.counts(func() error {
				if mode == "wait" {
					return sc.Refuse(sc.CodeReleaseMissing, "x")
				}
				return sc.Refuse(sc.CodeBootFailed, "x")
			}, nil)
			r.site.Crash("probe")
			r.ticks(2) // restart counted once, its start waits
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("%v", st.Restarts)
			}
			// The owed start now fails for another reason: it is not a second count.
			mode = "fail"
			r.now = r.now.Add(serviceWaitRetry + time.Second)
			r.ticks(1)
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
				t.Fatalf("the owed start was counted again: %v", st.Restarts)
			}
			// If the waiting restart was the third in the window, the owed start is not sent.
			store2 := mk()
			r2 := newSupRig(t, store2, entry("probe", "node-a"))
			r2.tick()
			for i := 0; i < 2; i++ {
				store2.RecordServiceRestart(ctx, "probe", r2.now, time.Hour, 3)
			}
			mode2 := true
			starts2, _ := r2.counts(func() error {
				if mode2 {
					return sc.Refuse(sc.CodeReleaseMissing, "x")
				}
				return nil
			}, nil)
			r2.site.Crash("probe")
			r2.ticks(2)
			before := *starts2
			mode2 = false
			r2.now = r2.now.Add(serviceWaitRetry + time.Second)
			if got := r2.tick(); got != SupHeld {
				t.Fatalf("%s", got)
			}
			if *starts2 != before {
				t.Fatal("the owed start was sent while held")
			}
			_ = starts
		})
	}
}

func TestSupAReAddDoesNotInheritTheCrashCount(t *testing.T) {
	ctx := context.Background()
	for name, mk := range supStores(t) {
		t.Run(name, func(t *testing.T) {
			store := mk()
			e := entry("probe", "node-a")
			r := newSupRig(t, store, e)
			r.tick()
			r.crashAndRecover()
			r.crashAndRecover()
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 2 {
				t.Fatalf("%v", st.Restarts)
			}
			r.sup.Reading = okReading()
			r.sup.Tick(ctx)
			r.sup.Reading = okReading(e)
			r.sup.Tick(ctx) // revived at epoch 2
			if st, _ := store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 || st.HeldAt != nil {
				t.Fatalf("a re-add inherited the count: %+v", st)
			}
		})
	}
}
