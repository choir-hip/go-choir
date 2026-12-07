package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// FAILURE LIST of station B5, the controller for the switch (each line is a
// test below; written before the code; each fails on the commit before it):
//
//  S1  the stop reaches every computer through its site as a planned stop: the guest's marker is
//      written, no stop floor is left, the hold is on disk, every computer has an entry
//  S2  the watcher does not restart a computer the stop left down, on any tick
//  S3  the mover's restart, refresh and move refuse while held
//  S4  an ordinary start of home's own computer (a request's resume), a first boot and a deploy
//      refresh are refused while held, and nothing spawns
//  S5  a restart of the controller (a new registry and a new hold over the same file) is still held
//  S6  release lifts every one of S2 to S4
//  S7  a busy computer is not stopped as a deploy does not stop it, and is when the deploy would;
//      the act is complete only when every computer is down
//  S8  the stop is idempotent (a second run writes no marker) and a site that cannot say is "unknown"
//      and never down
//  S9  a hold file that cannot be read holds, and the stop with nowhere to keep a hold stops nothing
//  S10 with no hold wired, every function is as it was (nil hold)
//  S11 a computer on home itself is stopped by home's host controller
//  S12 the routes: operator only, release works on a home with no mover
//  F1  the first start raises every computer's boot number to the site file's, tested with a site
//      state file a real site controller wrote
//  F2  the stale relayed rows of the file's computers are forgotten
//  F3  a service record is neither adopted nor touched; a null or inconsistent record refuses
//  F4  a computer no ownership names refuses the start when live, is reported when not
//  F5  a second first start changes nothing; a changed site file runs again; a corrupt marker refuses
//  F6  no site file is no first start; an unreadable one refuses
//  F7  a computer of the file starts locally after release, under a boot number above the site's,
//      and a reaper pass does not reap it

type switchMarker struct {
	mu        sync.Mutex
	marks     int
	allowBusy []bool
	targets   []string
	outcome   guestMarkOutcome
	onMark    func() // runs inside the guest's marker request, i.e. in the middle of a stop
}

func (m *switchMarker) mark(ctx context.Context, own VMOwnership, target string, allowBusy bool) (guestMarkOutcome, string) {
	if m.onMark != nil {
		m.onMark()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.marks++
	m.allowBusy = append(m.allowBusy, allowBusy)
	m.targets = append(m.targets, target)
	if m.outcome == guestMarkBusy && allowBusy {
		return guestMarkWritten, ""
	}
	if m.outcome != 0 {
		return m.outcome, "refused"
	}
	return guestMarkWritten, ""
}
func (m *switchMarker) clear(context.Context, VMOwnership) {}
func (m *switchMarker) count() int                         { m.mu.Lock(); defer m.mu.Unlock(); return m.marks }

// switchWorld is a computer running on node-a, home's mover held by a hold file.
func switchWorld(t *testing.T) (*moveWorld, *SiteWatcher, *switchMarker, *SwitchHold) {
	t.Helper()
	w, sw := watchWorld(t)
	rm := &switchMarker{}
	w.site.hc.cfg.Marker = func() guestPlannedRestartMarker { return rm }
	hold := NewSwitchHold(filepath.Join(t.TempDir(), "hold.json"))
	w.mover.Hold = hold
	return w, sw, rm, hold
}

func TestS1TheStopReachesEveryComputerAsAPlannedStopAndHolds(t *testing.T) {
	w, _, rm, hold := switchWorld(t)
	ctx := context.Background()
	rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || !rep.Complete || !rep.Held || len(rep.Entries) != 1 {
		t.Fatalf("report = %+v err %v", rep, err)
	}
	e := rep.Entries[0]
	if e.ComputerID != testComputer || e.Outcome != SwitchStopStopped || e.Site != "node-a" {
		t.Fatalf("entry = %+v", e)
	}
	if rm.count() != 1 || rm.targets[0] != switchStopTarget {
		t.Fatalf("the guest's planned-restart marker was written %d times for %v", rm.count(), rm.targets)
	}
	if vm := w.siteH.GetVM(testVM); vm != nil && vm.State != "stopped" {
		t.Fatalf("the computer still runs on its site: %+v", vm)
	}
	if st := w.siteStatus(); st.Running || st.Unknown || st.StoppedAt != e.Epoch || e.Epoch <= 2 {
		t.Fatalf("site status %+v: it must be down behind a stop floor at the raised epoch %d", st, e.Epoch)
	}
	if rec, err := hold.Get(); err != nil || rec == nil {
		t.Fatalf("the hold is not on disk: %v %v", rec, err)
	}
}

func TestS2TheWatcherDoesNotRestartAComputerTheStopLeftDown(t *testing.T) {
	w, sw, _, _ := switchWorld(t)
	ctx := context.Background()
	if rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{}); err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
	boots := w.siteH.bootCount()
	for i := 0; i < 6; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" {
			t.Fatalf("tick %d acted on a computer stopped for the switch: %q", i, got)
		}
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the watcher booted a computer stopped for the switch")
	}
}

func TestS3TheMoversActsRefuseWhileHeld(t *testing.T) {
	w, _, _, _ := switchWorld(t)
	ctx := context.Background()
	if rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{}); err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
	ep := w.row().Epoch
	if _, err := w.mover.RestartInPlace(ctx, testComputer, ep); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("restart in place = %v", err)
	}
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, ep, false); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("refresh in place = %v", err)
	}
	if _, err := w.mover.Prepare(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: ep}); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("move = %v", err)
	}
	if w.siteH.bootCount() != 1 {
		t.Fatalf("a refused act booted: %d boots", w.siteH.bootCount())
	}
}

func TestS4AnOrdinaryStartOfHomesOwnComputerIsRefusedWhileHeld(t *testing.T) {
	f, _, _, user, pc := homeHostFixture(t)
	hold := NewSwitchHold(filepath.Join(t.TempDir(), "hold.json"))
	f.reg.SetSwitchHold(hold)
	pc.mu.Lock()
	bootsBefore := len(pc.boots) + len(pc.resumes) + len(pc.recovers) + len(pc.refreshes)
	pc.mu.Unlock()
	if _, err := hold.Set(context.Background(), "test", f.reg.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.ResumeVM(user); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("resume while held = %v", err)
	}
	if _, err := f.reg.ResolveOrAssign("a-new-user"); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("a first boot while held = %v", err)
	}
	// a deploy refresh is deferred, not run
	h := NewHandler(f.reg)
	resp, status := h.deployRefreshWith(context.Background(), deployRefreshRequest{UserID: user, DesktopID: PrimaryDesktopID}, nil)
	if status != http.StatusConflict || resp.Outcome != deployRefreshDeferred || !strings.Contains(resp.Reason, "held") {
		t.Fatalf("deploy refresh while held = %d %+v", status, resp)
	}
	pc.mu.Lock()
	spawns := len(pc.boots) + len(pc.resumes) + len(pc.recovers) + len(pc.refreshes)
	pc.mu.Unlock()
	if spawns != bootsBefore {
		t.Fatalf("a refused start spawned: %d -> %d", bootsBefore, spawns)
	}
	// S5: a restart of the controller is the same file read by a new registry
	f2 := newPlacementFixture(t)
	f2.reg.SetVMManager(&processControlVMManager{mockVMManager: f2.mgr, live: map[string][]int{}, oomAdj: map[string]int{}})
	f2.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	if _, err := f2.reg.ResolveOrAssign("user-restart"); err != nil {
		t.Fatal(err)
	}
	f2.sleep("user-restart")
	hold2 := NewSwitchHold(hold.path) // a new process, the same file
	f2.reg.SetSwitchHold(hold2)
	if _, err := f2.reg.ResumeVM("user-restart"); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("resume after a restart of the controller = %v", err)
	}
	// S6: release lifts it
	if was, err := hold2.Release(); err != nil || !was {
		t.Fatalf("release = %v %v", was, err)
	}
	if _, err := f2.reg.ResumeVM("user-restart"); err != nil {
		t.Fatalf("resume after release = %v", err)
	}
}

func TestS6ReleaseRaisesPastTheFloorAndLetsTheWatcherAndTheMoverActAgain(t *testing.T) {
	w, sw, _, hold := switchWorld(t)
	ctx := context.Background()
	if rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{}); err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
	sw.Tick(ctx)
	if _, err := w.mover.ReleaseSwitch(ctx); err != nil {
		t.Fatal(err)
	}
	if hold.Check() != nil {
		t.Fatal("still held after the release")
	}
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("first tick after release = %q", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("second tick after release = %q", got)
	}
}

func TestS7ABusyComputerIsStoppedAsADeployStopsIt(t *testing.T) {
	w, _, rm, hold := switchWorld(t)
	ctx := context.Background()
	rm.outcome = guestMarkBusy
	rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || rep.Complete || rep.Entries[0].Outcome != SwitchStopBusy {
		t.Fatalf("a busy computer: %+v %v", rep, err)
	}
	if !w.siteRunning() || w.siteH.GetVM(testVM).State == "stopped" {
		t.Fatal("a busy computer was stopped")
	}
	if h, _ := hold.Get(); h == nil {
		t.Fatal("home is not held after a stop that could not finish")
	}
	if rm.allowBusy[0] {
		t.Fatal("busy was allowed for a computer the deploy does not interrupt")
	}
	// the deploy's policy allows it for a protected class
	w.mover.BusyAllowed = func(id string) bool { return id == testComputer }
	rep, err = w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || !rep.Complete || !rm.allowBusy[len(rm.allowBusy)-1] {
		t.Fatalf("a protected computer: %+v %v allow=%v", rep, err, rm.allowBusy)
	}
}

func TestS7bTheOperatorCanAllowBusy(t *testing.T) {
	w, _, rm, _ := switchWorld(t)
	rm.outcome = guestMarkBusy
	rep, err := w.mover.StopAllForSwitch(context.Background(), SwitchStopRequest{AllowBusy: true})
	if err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestS8TheStopIsIdempotentAndASiteThatCannotSayIsNotDown(t *testing.T) {
	w, _, rm, _ := switchWorld(t)
	ctx := context.Background()
	if rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{}); err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
	marks := rm.count()
	rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || !rep.Complete || rep.Entries[0].Outcome != SwitchStopAlreadyDown || rm.count() != marks {
		t.Fatalf("second run: %+v %v marks %d->%d", rep, err, marks, rm.count())
	}
	w.siteH.mu.Lock()
	w.siteH.liveErr = context.DeadlineExceeded
	w.siteH.mu.Unlock()
	rep, err = w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || rep.Complete || rep.Entries[0].Outcome != SwitchStopUnknown {
		t.Fatalf("a site that cannot say: %+v %v", rep, err)
	}
	w.srv.Close()
	rep, err = w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || rep.Complete || rep.Entries[0].Outcome != SwitchStopUnknown {
		t.Fatalf("a site that does not answer: %+v %v", rep, err)
	}
}

func TestS9AHoldThatCannotBeReadHoldsAndNoPlaceToHoldStopsNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hold.json")
	for name, content := range map[string]string{"garbage": "{nope", "no reason": `{"reason":""}`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := NewSwitchHold(path).Check(); !errors.Is(err, ErrSwitchHold) {
			t.Fatalf("%s: Check = %v, want held", name, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil { // a directory where the file belongs: unreadable
		t.Fatal(err)
	}
	unreadable := NewSwitchHold(path)
	if err := unreadable.Check(); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("an unreadable hold = %v, want held", err)
	}
	if _, err := unreadable.BeginStart(); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("a start through an unreadable hold = %v", err)
	}
	// no place to keep it: the stop refuses before it stops anything
	w, _, rm, _ := switchWorld(t)
	w.mover.Hold = nil
	if _, err := w.mover.StopAllForSwitch(context.Background(), SwitchStopRequest{}); err == nil {
		t.Fatal("the stop ran with nowhere to keep a hold")
	}
	if rm.count() != 0 {
		t.Fatal("a computer was stopped with no hold")
	}
}

func TestS10NoHoldWiredChangesNothing(t *testing.T) {
	var h *SwitchHold
	if err := h.Check(); err != nil {
		t.Fatalf("a nil hold holds: %v", err)
	}
	if err := NewSwitchHold("").Check(); err != nil {
		t.Fatalf("a hold with no path holds: %v", err)
	}
	// a file that does not exist is not held, and releasing it is not an error
	hold := NewSwitchHold(filepath.Join(t.TempDir(), "none.json"))
	if err := hold.Check(); err != nil {
		t.Fatal(err)
	}
	if was, err := hold.Release(); err != nil || was {
		t.Fatalf("release of nothing = %v %v", was, err)
	}
	// the watcher with no hold on its mover restarts as before
	w, sw := watchWorld(t)
	ctx := context.Background()
	w.siteH.die(testVM)
	sw.Tick(ctx)
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" {
		t.Fatalf("the watcher with no hold = %q", got)
	}
}

// epochManager is a mock with the real manager's epoch semantics: a boot's
// instance runs under the epoch the start reserved (cfg.Epoch), a stop kills the
// process and leaves the instance in its table marked stopped, and reserving an
// epoch for a start that then fails leaves the stored number above what runs.
type epochManager struct{ *processControlVMManager }

func (m epochManager) launched(vmID string, cfg VMManagerConfig) *VMInstanceInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := &VMInstanceInfo{State: "running", Healthy: true, Epoch: cfg.Epoch, HostURL: "http://127.0.0.1:9001"}
	m.getVMs[vmID] = vm
	return vm
}
func (m epochManager) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	if _, err := m.processControlVMManager.BootVM(cfg); err != nil {
		return nil, err
	}
	return m.launched(cfg.VMID, cfg), nil
}
func (m epochManager) RecoverVM(vmID string, cfg VMManagerConfig) (*VMInstanceInfo, error) {
	if _, err := m.processControlVMManager.RecoverVM(vmID, cfg); err != nil {
		return nil, err
	}
	return m.launched(vmID, cfg), nil
}
func (m epochManager) RefreshVM(vmID string, cfg VMManagerConfig) (*VMInstanceInfo, error) {
	if _, err := m.processControlVMManager.RefreshVM(vmID, cfg); err != nil {
		return nil, err
	}
	return m.launched(vmID, cfg), nil
}
func (m epochManager) StopVM(id string) error {
	err := m.processControlVMManager.StopVM(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if vm := m.getVMs[id]; vm != nil {
		vm.State, vm.Healthy = "stopped", false
	}
	return err
}

// homeSwitchWorld is a home with one computer running under the epochManager, and
// a mover over home's own host controller (the production shape of a computer on home).
type homeSwitchWorld struct {
	f    *placementFixture
	hc   *HostController
	c    MoveComputer
	user string
	pc   *processControlVMManager
	mgr  epochManager
	m    *Mover
	hold *SwitchHold
}

func newHomeSwitchWorld(t *testing.T) *homeSwitchWorld {
	t.Helper()
	f, hc, c, user, pc := homeHostFixture(t)
	mgr := epochManager{pc}
	f.reg.SetVMManager(mgr)
	hold := NewSwitchHold(filepath.Join(t.TempDir(), "hold.json"))
	f.reg.SetSwitchHold(hold)
	local := NewLocalEndpoint(placement.DefaultHomeSiteID, f.reg, hc)
	m := &Mover{Store: f.store, Hold: hold, Logf: func(string, ...any) {}, Ready: hc.Degraded,
		Endpoints: func(id string) (MoveEndpoint, error) { return local, nil },
		Computer:  RegistryComputers(f.reg), BusyAllowed: f.reg.DeployBusyAllowed}
	return &homeSwitchWorld{f: f, hc: hc, c: c, user: user, pc: pc, mgr: mgr, m: m, hold: hold}
}

func TestS11AComputerOnHomeIsStoppedByTheEpochItRunsUnder(t *testing.T) {
	w := newHomeSwitchWorld(t)
	ctx := context.Background()
	if _, err := w.f.reg.ResumeVM(w.user); err != nil {
		t.Fatal(err)
	}
	// a start that reserved an epoch and then failed: the stored number is above
	// the running instance's, as Status reports the higher of the two
	running := w.f.reg.GetOwnership(w.user).Epoch
	if n, _ := w.mgr.ReserveBootEpoch(w.c.VMID, 0); n <= running {
		t.Fatalf("the setup did not raise the stored epoch above %d: %d", running, n)
	}
	rep, err := w.m.StopAllForSwitch(ctx, SwitchStopRequest{AllowBusy: true})
	if err != nil || len(rep.Entries) != 1 || rep.Entries[0].ComputerID != w.c.ComputerID {
		t.Fatalf("%+v %v", rep, err)
	}
	if !rep.Complete || rep.Entries[0].Outcome != SwitchStopStopped {
		t.Fatalf("a computer on home: %+v", rep)
	}
	if own := w.f.reg.GetOwnership(w.user); own.State == VMStateActive {
		t.Fatalf("the computer on home is %s after the stop", own.State)
	}
	if got, want := w.hc.StopFloorOf(w.c.ComputerID), rep.Entries[0].Epoch; got != want {
		t.Fatalf("home's stop floor is %d, want the raised epoch %d", got, want)
	}
	if _, err := w.f.reg.ResumeVM(w.user); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("a request started it again: %v", err)
	}
}

func TestS12TheRoutesAreOperatorOnlyThroughTheRealRegistrationAndReleaseNeedsNoMover(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w, _, _, hold := switchWorld(t)
	h := moveHandler(t, w)
	h.SetSwitchHold(hold)
	call := func(hh *Handler, method, path string, token bool) (int, string) {
		srv := server.NewServer("switch-routes-test", "0")
		RegisterRoutes(srv, hh)
		ts := httptest.NewServer(srv)
		defer ts.Close()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(""))
		if token {
			req.Header.Set(hostauth.Header, opToken)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := call(h, "POST", "/internal/vmctl/switch/stop", false); code != http.StatusForbidden {
		t.Fatalf("no credential = %d", code)
	}
	if h0, _ := hold.Get(); h0 != nil {
		t.Fatal("a refused request set the hold")
	}
	code, body := call(h, "POST", "/internal/vmctl/switch/stop", true)
	if code != http.StatusOK {
		t.Fatalf("stop = %d %s", code, body)
	}
	var rep SwitchStopReport
	if err := json.Unmarshal([]byte(body), &rep); err != nil || !rep.Complete {
		t.Fatalf("%s", body)
	}
	if code, body := call(h, "GET", "/internal/vmctl/switch", true); code != 200 || !strings.Contains(body, `"held":true`) {
		t.Fatalf("hold = %d %s", code, body)
	}
	// a home whose mover did not start can still lift the hold
	bare := NewHandler(NewOwnershipRegistry("http://127.0.0.1:8085"))
	bare.SetSwitchHold(hold)
	if code, body := call(bare, "POST", "/internal/vmctl/switch/release", true); code != 200 {
		t.Fatalf("release = %d %s", code, body)
	}
	if h0, _ := hold.Get(); h0 != nil {
		t.Fatal("the hold is still there after release")
	}
}

// ---- the first start ---------------------------------------------------------------

type fakeBootStore struct {
	mu     sync.Mutex
	stored map[string]int64
	calls  []string
}

func (f *fakeBootStore) StoredBootEpoch(id string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stored[id], nil
}
func (f *fakeBootStore) ReserveBootEpoch(id string, min int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	next := f.stored[id] + 1
	if next < min {
		next = min
	}
	f.stored[id] = next
	return next, nil
}

type fakeForgetter struct{ ids []string }

func (f *fakeForgetter) ReleaseSiteGuests(_ context.Context, id string) error {
	f.ids = append(f.ids, id)
	return nil
}

type fakePlacements struct {
	site string
	err  error
	rows map[string]placement.Placement
}

func (f *fakePlacements) GetComputer(_ context.Context, id string) (placement.Placement, error) {
	if f.err != nil {
		return placement.Placement{}, f.err
	}
	p, ok := f.rows[id]
	if !ok {
		return placement.Placement{}, placement.ErrNotFound
	}
	return p, nil
}

type firstStartWorld struct {
	dir     string
	boots   *fakeBootStore
	guests  *fakeForgetter
	places  *fakePlacements
	owners  map[string]*VMOwnership
	live    map[string][]int
	hold    *SwitchHold
	start   *FormerSiteStart
	siteRaw []byte
}

// newFirstStartWorld writes the site state file a REAL site controller wrote for a
// computer it ran (a copy of it, as the switch's copy of Node A's would be), into
// the state directory of a home that is node-a.
func newFirstStartWorld(t *testing.T) *firstStartWorld {
	t.Helper()
	w, _ := watchWorld(t) // the site ran testVM: its file is w.dir/site-state.json
	raw, err := os.ReadFile(filepath.Join(w.dir, "site-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := &firstStartWorld{dir: t.TempDir(), boots: &fakeBootStore{stored: map[string]int64{}}, guests: &fakeForgetter{},
		places: &fakePlacements{rows: map[string]placement.Placement{testComputer: {ComputerID: testComputer, SiteID: "node-a", State: placement.StatePlaced, Epoch: 2}}},
		owners: map[string]*VMOwnership{testVM: {VMID: testVM, ComputerID: testComputer}}, live: map[string][]int{}, siteRaw: raw}
	f.hold = NewSwitchHold(vmrecords.SwitchHold(f.dir))
	f.put(raw)
	f.start = &FormerSiteStart{StateDir: f.dir, SiteID: "node-a", Manager: f.boots, Placements: f.places, Guests: f.guests, Hold: f.hold, Logf: func(string, ...any) {},
		Ownership: func(id string) *VMOwnership { return f.owners[id] },
		Live:      func() (map[string][]int, error) { return f.live, nil }}
	return f
}
func (f *firstStartWorld) put(raw []byte) {
	if err := os.WriteFile(vmrecords.SiteInstructions(f.dir), raw, 0o600); err != nil {
		panic(err)
	}
}
func (f *firstStartWorld) siteBoot(t *testing.T) int64 {
	var st siteState
	if err := json.Unmarshal(f.siteRaw, &st); err != nil || st.VMs[testVM] == nil || st.VMs[testVM].BootEpoch < 1 {
		t.Fatalf("the real site file has no boot number for the computer: %v %s", err, f.siteRaw)
	}
	return st.VMs[testVM].BootEpoch
}

func TestF1TheFirstStartRaisesBootNumbersToTheSiteFile(t *testing.T) {
	f := newFirstStartWorld(t)
	site := f.siteBoot(t)
	rep, err := f.start.Run(context.Background())
	if err != nil || !rep.Former || rep.Computers != 1 || rep.Raised[testVM] != site || !rep.Held {
		t.Fatalf("report %+v err %v", rep, err)
	}
	next, _ := f.boots.ReserveBootEpoch(testVM, 1)
	if next <= site {
		t.Fatalf("home issues boot number %d at or below the site's %d", next, site)
	}
	f2 := newFirstStartWorld(t)
	f2.boots.stored[testVM] = f2.siteBoot(t) + 10
	if _, err := f2.start.Run(context.Background()); err != nil || len(f2.boots.calls) != 0 || f2.boots.stored[testVM] != f2.siteBoot(t)+10 {
		t.Fatalf("a counter above the site's was touched: %v %v", err, f2.boots.calls)
	}
}

func TestF2TheStaleRelayedRowsOfTheFilesComputersPlacedHereAreForgotten(t *testing.T) {
	f := newFirstStartWorld(t)
	if _, err := f.start.Run(context.Background()); err != nil || len(f.guests.ids) != 1 || f.guests.ids[0] != testComputer {
		t.Fatalf("%v %v", err, f.guests.ids)
	}
}

func TestF3AServiceRecordIsLeftAloneAndABadRecordRefuses(t *testing.T) {
	f := newFirstStartWorld(t)
	var doc map[string]any
	if err := json.Unmarshal(f.siteRaw, &doc); err != nil {
		t.Fatal(err)
	}
	vms := doc["vms"].(map[string]any)
	vms["service-abc"] = map[string]any{"computer_id": "service:abc", "vm_id": "service-abc", "kind": "service", "boot_epoch": 99, "phase": "stopped"}
	raw, _ := json.Marshal(doc)
	f.put(raw)
	rep, err := f.start.Run(context.Background())
	if err != nil || rep.Services != 1 || rep.Computers != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	for _, id := range f.boots.calls {
		if strings.HasPrefix(id, "service-") {
			t.Fatal("a service's boot number was raised as a computer's")
		}
	}
	for _, id := range f.guests.ids {
		if strings.Contains(id, "service") {
			t.Fatal("a service's guest rows were forgotten as a computer's")
		}
	}
	for name, rec := range map[string]any{"null": nil, "inconsistent": map[string]any{"computer_id": "service:abc", "vm_id": testVM, "kind": "computer"}} {
		g := newFirstStartWorld(t)
		var d map[string]any
		_ = json.Unmarshal(g.siteRaw, &d)
		d["vms"].(map[string]any)["vm-bad"] = rec
		raw, _ := json.Marshal(d)
		g.put(raw)
		if _, err := g.start.Run(context.Background()); err == nil {
			t.Fatalf("%s record: the start went ahead", name)
		}
		if len(g.boots.calls) != 0 || len(g.guests.ids) != 0 {
			t.Fatalf("%s record: something was written before the refusal", name)
		}
		if _, err := os.Stat(vmrecords.HomeFirstStart(g.dir)); err == nil {
			t.Fatalf("%s record: the marker was written", name)
		}
	}
}

func TestF4ALiveComputerRefusesWhetherOrNotAnOwnershipNamesItAndANilScanRefuses(t *testing.T) {
	for name, owned := range map[string]bool{"named": true, "unnamed": false} {
		g := newFirstStartWorld(t)
		if !owned {
			delete(g.owners, testVM)
		}
		g.live[testVM] = []int{42}
		if _, err := g.start.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "runs on this host") {
			t.Fatalf("%s live computer: %v", name, err)
		}
		if len(g.boots.calls) != 0 || len(g.guests.ids) != 0 {
			t.Fatalf("%s: a write was made before the refusal", name)
		}
		if h, _ := g.hold.Get(); h != nil {
			t.Fatalf("%s: held before the refusal", name)
		}
	}
	f := newFirstStartWorld(t)
	delete(f.owners, testVM)
	rep, err := f.start.Run(context.Background())
	if err != nil || len(rep.Unnamed) != 1 || rep.Unnamed[0] != testVM {
		t.Fatalf("an unnamed computer that is not live: %+v %v", rep, err)
	}
	g := newFirstStartWorld(t)
	g.start.Live = func() (map[string][]int, error) { return nil, nil }
	if _, err := g.start.Run(context.Background()); err == nil {
		t.Fatal("an unscanned process table was taken as nothing live")
	}
	g.start.Live = func() (map[string][]int, error) { return map[string][]int{}, nil }
	if _, err := g.start.Run(context.Background()); err != nil {
		t.Fatalf("a scan that found nothing: %v", err)
	}
}

func TestF5ASecondFirstStartChangesNothing(t *testing.T) {
	f := newFirstStartWorld(t)
	ctx := context.Background()
	if _, err := f.start.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.hold.Release(); err != nil {
		t.Fatal(err)
	}
	calls, ids := len(f.boots.calls), len(f.guests.ids)
	rep, err := f.start.Run(ctx)
	if err != nil || !rep.Done || len(f.boots.calls) != calls || len(f.guests.ids) != ids {
		t.Fatalf("second run: %+v %v", rep, err)
	}
	if h, _ := f.hold.Get(); h != nil {
		t.Fatal("the second first start held home again")
	}
	var doc map[string]any
	_ = json.Unmarshal(f.siteRaw, &doc)
	doc["vms"].(map[string]any)[testVM].(map[string]any)["boot_epoch"] = 500
	raw, _ := json.Marshal(doc)
	f.put(raw)
	if rep, err := f.start.Run(ctx); err != nil || rep.Done || f.boots.stored[testVM] != 500 {
		t.Fatalf("a changed site file: %+v %v stored %d", rep, err, f.boots.stored[testVM])
	}
	if err := os.WriteFile(vmrecords.HomeFirstStart(f.dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start.Run(ctx); err == nil {
		t.Fatal("a corrupt marker was read as none")
	}
}

func TestF6NoSiteFileIsNoFirstStartAndAnUnreadableOneRefuses(t *testing.T) {
	f := newFirstStartWorld(t)
	if err := os.Remove(vmrecords.SiteInstructions(f.dir)); err != nil {
		t.Fatal(err)
	}
	rep, err := f.start.Run(context.Background())
	if err != nil || rep.Former || len(f.boots.calls) != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	if h, _ := f.hold.Get(); h != nil {
		t.Fatal("a host that was never a site is held")
	}
	if _, err := os.Stat(vmrecords.HomeFirstStart(f.dir)); err == nil {
		t.Fatal("a marker was written for a host that was never a site")
	}
	if err := os.Mkdir(vmrecords.SiteInstructions(f.dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start.Run(context.Background()); err == nil {
		t.Fatal("an unreadable site file was read as absence")
	}
}

func TestF8ARecordOfAComputerPlacedElsewhereIsLeftAlone(t *testing.T) {
	f := newFirstStartWorld(t)
	f.places.rows[testComputer] = placement.Placement{ComputerID: testComputer, SiteID: "node-c", State: placement.StatePlaced, Epoch: 9}
	rep, err := f.start.Run(context.Background())
	if err != nil || rep.Computers != 0 || rep.ElsewhereOrGone != 1 || !rep.Held {
		t.Fatalf("a former site with no computer of its own is still held: %+v %v", rep, err)
	}
	if len(f.boots.calls) != 0 || len(f.guests.ids) != 0 {
		t.Fatalf("a computer placed elsewhere was touched: %v %v", f.boots.calls, f.guests.ids)
	}
	// no placement row, and a removed one: the same
	delete(f.places.rows, testComputer)
	g := newFirstStartWorld(t)
	g.places.rows[testComputer] = placement.Placement{ComputerID: testComputer, SiteID: "node-a", State: placement.StateRemoved}
	for _, w := range []*firstStartWorld{f, g} {
		_ = os.Remove(vmrecords.HomeFirstStart(w.dir))
		if rep, err := w.start.Run(context.Background()); err != nil || rep.Computers != 0 || len(w.guests.ids) != 0 {
			t.Fatalf("%+v %v", rep, err)
		}
	}
	// an unfinished move to this host refuses
	m := newFirstStartWorld(t)
	m.places.rows[testComputer] = placement.Placement{ComputerID: testComputer, SiteID: "node-c", TargetSiteID: "node-a", State: placement.StateMoving, Epoch: 9}
	if _, err := m.start.Run(context.Background()); err == nil || len(m.boots.calls) != 0 {
		t.Fatalf("an unfinished move to this host was not refused: %v", err)
	}
	// a placement that cannot be read refuses: the file is not trusted for it
	h := newFirstStartWorld(t)
	h.places.err = errors.New("database down")
	if _, err := h.start.Run(context.Background()); err == nil || len(h.boots.calls) != 0 {
		t.Fatalf("an unreadable placement was read as elsewhere: %v", err)
	}
}

func TestF9TheStateDirectoryIsNamedAndTheFileIsFoundWhereASiteKeptIt(t *testing.T) {
	f := newFirstStartWorld(t)
	f.start.StateDir = ""
	if _, err := f.start.Run(context.Background()); err == nil {
		t.Fatal("an unnamed state directory was read as never a site")
	}
	f.start.StateDir, f.start.SiteID = f.dir, ""
	if _, err := f.start.Run(context.Background()); err == nil {
		t.Fatal("no site id was accepted")
	}
	// a home with a records directory looks there; the site kept its file in the state directory
	g := newFirstStartWorld(t)
	records := t.TempDir()
	t.Setenv(vmrecords.EnvDir, records)
	g.hold = NewSwitchHold(vmrecords.SwitchHold(g.dir))
	g.start.Hold = g.hold
	if err := os.Remove(filepath.Join(records, ".site-instructions.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.WriteFile(vmrecords.SiteInstructionsInStateDir(g.dir), g.siteRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := g.start.Run(context.Background())
	if err != nil || !rep.Former || rep.Computers != 1 {
		t.Fatalf("a site file in the state directory with a records directory set: %+v %v", rep, err)
	}
	// two files at two places is an operator's decision
	if err := os.WriteFile(vmrecords.SiteInstructions(g.dir), g.siteRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(vmrecords.HomeFirstStart(g.dir))
	if _, err := g.start.Run(context.Background()); err == nil {
		t.Fatal("two site files were not refused")
	}
}

func TestF7AComputerOfTheFileStartsLocallyUnderANewBootNumberAndIsNotReaped(t *testing.T) {
	f := newPlacementFixture(t)
	pc := &processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}}
	f.reg.SetVMManager(pc)
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	if _, err := f.reg.ResolveOrAssign("user-site"); err != nil {
		t.Fatal(err)
	}
	own := f.reg.GetOwnership("user-site")
	f.sleep("user-site")
	dir := t.TempDir()
	doc := map[string]any{"vms": map[string]any{own.VMID: map[string]any{"computer_id": f.computerID("user-site"), "vm_id": own.VMID, "boot_epoch": 40, "phase": "stopped"}}}
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(vmrecords.SiteInstructions(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	hold := NewSwitchHold(vmrecords.SwitchHold(dir))
	f.reg.SetSwitchHold(hold)
	start := &FormerSiteStart{StateDir: dir, SiteID: placement.DefaultHomeSiteID, Manager: pc, Placements: f.store, Guests: f.store, Hold: hold, Logf: func(string, ...any) {},
		Ownership: f.reg.GetOwnershipByVMID, Live: func() (map[string][]int, error) { return pc.LiveFirecrackerVMs(), nil }}
	if rep, err := start.Run(context.Background()); err != nil || rep.Computers != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err := f.reg.ResumeVM("user-site"); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("a computer of the file started before home said so: %v", err)
	}
	if _, err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.ResumeVM("user-site"); err != nil {
		t.Fatal(err)
	}
	if got := f.reg.GetOwnership("user-site"); got.State != VMStateActive {
		t.Fatalf("after the start the computer is %s", got.State)
	}
	if n, _ := pc.StoredBootEpoch(own.VMID); n <= 40 {
		t.Fatalf("the boot number issued is %d, not above the site's 40", n)
	}
	pc.live[own.VMID] = []int{77}
	for i := 0; i < 3; i++ {
		if res := f.reg.ReconcileVMProcesses(context.Background(), allowAllRoutes); res.Reaped != 0 {
			t.Fatalf("pass %d reaped the computer: %+v", i, res)
		}
	}
	if len(pc.reaped) != 0 {
		t.Fatalf("reaped %v", pc.reaped)
	}
}
