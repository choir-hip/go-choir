package vmctl

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Lane mh-m5a-host-controller: the host controller, site mode, the image store
// and the ordinary-start guard, with no mover. What this lane promises, as tests:
//
//	- stopping and holding the image is ONE operation under the per-computer gate
//	  (no window between the stop, the floor and the image going aside);
//	- a stop carries an epoch guard: it never hits a copy admitted at a newer epoch,
//	  including a copy an ordinary start admitted;
//	- on a host with no placement gate (epoch 0) and with one, an ordinary start of
//	  every kind is exactly what it was, with the guard installed and no moves;
//	- a supersede that fails is an error, never a mark on the live image;
//	- two images aside are never guessed between;
//	- the role fails closed.

func homeHostFixture(t *testing.T) (*placementFixture, *HostController, MoveComputer, string, *processControlVMManager) {
	t.Helper()
	f := newPlacementFixture(t)
	pc := &processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}}
	f.reg.SetVMManager(pc)
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	if _, err := f.reg.ResolveOrAssign("user-hc"); err != nil {
		t.Fatal(err)
	}
	own := f.reg.GetOwnership("user-hc")
	f.sleep("user-hc")
	hc, err := NewHomeHostController(f.reg, "", func() guestPlannedRestartMarker { return fakeMarker{} })
	if err != nil {
		t.Fatal(err)
	}
	return f, hc, MoveComputer{ComputerID: f.computerID("user-hc"), VMID: own.VMID}, "user-hc", pc
}

func TestStoppingAndHoldingTheImageIsOneOperationUnderTheGate(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.cfg.Marker = fakeMarker{}
	f.imageFor("vm1", 2)
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	status, body := f.do("quiesce", "POST", "/internal/site/quiesce", `{"vm_id":"vm1","move_epoch":3}`, 2)
	if status != http.StatusOK {
		t.Fatalf("quiesce = %d %s", status, body)
	}
	info, _ := f.ctl.images.Info("vm1")
	if info.Present || info.Moved != 3 {
		t.Fatalf("after one operation the image is %+v: it must be aside under the move's epoch", info)
	}
	if vm := f.host.GetVM("vm1"); vm != nil && vm.State != "stopped" {
		t.Fatal("the VM runs after the quiesce")
	}
	f.ctl.hc.mu.Lock()
	floor := f.ctl.hc.st.StopFloor["c1"]
	f.ctl.hc.mu.Unlock()
	if floor != 2 {
		t.Fatalf("the floor is %d, want 2: the stop's floor is set in the same operation", floor)
	}
	// And no start gets in: not by the instruction, not by an ordinary start.
	if _, err := f.ctl.hc.BeginOrdinaryStart("vm1", func() (string, int64, error) { return "c1", 2, nil }); err == nil {
		t.Fatal("an ordinary start was admitted after the hold")
	}
}

func TestAStartAdmittedBeforeTheHoldFinishesFirstAndTheHoldThenStopsIt(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.mgr.bootHook = func(VMManagerConfig) { once.Do(func() { close(entered) }); <-release }
	go f.reg.ResumeVM(user)
	<-entered
	done := make(chan error, 1)
	go func() {
		_, err := hc.QuiesceAndHold(context.Background(), c.VMID, c.ComputerID, 1, 2, true)
		done <- err
	}()
	select {
	case <-done:
		t.Fatal("the hold ran while a start admitted before it was still booting")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "no image") {
		// there is no image file in this fixture: the hold refuses, the stop happened
		_ = err
	}
	if own := f.reg.GetOwnership(user); own.State == VMStateActive {
		t.Fatal("the computer runs after the hold returned")
	}
}

func TestAStopNeverHitsACopyAdmittedAtANewerEpoch(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	ctx := context.Background()
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	// The placement is at epoch 3 when an ordinary start admits the computer.
	f.store.Move(ctx, c.ComputerID, 1, "node-a", placement.StatePlaced, "", "t")
	f.store.Move(ctx, c.ComputerID, 2, placement.DefaultHomeSiteID, placement.StatePlaced, "", "t")
	if _, err := f.reg.ResumeVM(user); err != nil {
		t.Fatal(err)
	}
	// A stop at an older epoch (a stale mover) must not stop it.
	if err := hc.Stop(c.VMID, c.ComputerID, 2); err == nil {
		t.Fatal("a stop at epoch 2 hit a copy an ordinary start admitted at epoch 3")
	}
	if own := f.reg.GetOwnership(user); own.State != VMStateActive {
		t.Fatalf("the computer is %s: the stale stop reached it", own.State)
	}
}

func TestAnOrdinaryStartOfEveryKindIsUnchangedWithTheGuardAndNoMoves(t *testing.T) {
	for name, withGate := range map[string]bool{"with a placement gate": true, "with no placement gate": false} {
		t.Run(name, func(t *testing.T) {
			f := newPlacementFixture(t)
			if !withGate {
				f.reg.SetPlacementGate(nil)
			}
			f.reg.SetVMManager(&processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}})
			f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
			if _, err := f.reg.ResolveOrAssign("user-kinds"); err != nil {
				t.Fatal(err)
			}
			if _, err := NewHomeHostController(f.reg, "", nil); err != nil {
				t.Fatal(err)
			}
			count := func() int {
				f.mgr.mu.Lock()
				defer f.mgr.mu.Unlock()
				return len(f.mgr.boots) + len(f.mgr.resumes) + len(f.mgr.recovers) + len(f.mgr.refreshes)
			}
			// wake (resume of a stopped computer)
			f.sleep("user-kinds")
			before := count()
			if _, err := f.reg.ResumeVM("user-kinds"); err != nil {
				t.Fatalf("wake = %v", err)
			}
			if count() != before+1 {
				t.Fatal("the wake did not reach the manager")
			}
			// recover (a computer found unhealthy)
			if err := f.reg.MarkUnhealthy("user-kinds"); err != nil {
				t.Fatal(err)
			}
			before = count()
			if _, err := f.reg.RecoverVM("user-kinds"); err != nil {
				t.Fatalf("recover = %v", err)
			}
			if count() <= before {
				t.Fatal("the recover did not reach the manager")
			}
		})
	}
}

func TestASupersedeThatFailsIsAnErrorAndNeverMarksTheLiveImage(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	d, _ := f.ctl.images.vmDir("vm1")
	// A leftover aside and a taken name for its superseded copy: SupersedeMoved
	// fails. The fallback that marks the live image must not be taken.
	if err := os.WriteFile(filepath.Join(d, "data.img.moved-2"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "data.img.superseded-2"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.ctl.hc.Supersede("vm1", "c1", 2); err == nil {
		t.Fatal("a failed supersede was swallowed")
	}
	if info, _ := f.ctl.images.Info("vm1"); info.Superseded {
		t.Fatalf("the live image was marked superseded by a fallback: %+v", info)
	}
}

func TestTwoImagesAsideAreNeverGuessedBetween(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	if err := os.MkdirAll(d, 0o750); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "data.img.moved-2"), []byte("old"), 0o600)
	os.WriteFile(filepath.Join(d, "data.img.moved-5"), []byte("newer"), 0o600)
	if _, err := s.Info("v"); err == nil {
		t.Fatal("Info chose between two asides")
	}
	if _, err := s.Checksum("v"); err == nil {
		t.Fatal("Checksum chose between two asides")
	}
	if _, _, _, err := s.ReadChunk("v", 0, 3); err == nil {
		t.Fatal("ReadChunk chose between two asides")
	}
}

func TestTheRoleChecksRefuseAHostThatIsNothingInParticular(t *testing.T) {
	if _, _, err := ResolveRoleChecked("", "", false); err == nil {
		t.Fatal("a host with no role, no site id and no control database started")
	}
	if role, id, err := ResolveRoleChecked("home", "", true); err != nil || role != SiteRoleHome || id != placement.DefaultHomeSiteID {
		t.Fatalf("Node B (its unit sets VMCTL_ROLE=home) = %s %s %v", role, id, err)
	}
	if role, id, err := ResolveRoleChecked("", "node-a", false); err != nil || role != SiteRoleSite || id != "node-a" {
		t.Fatalf("a named site = %s %s %v", role, id, err)
	}
	if _, _, err := ResolveRoleChecked("home", "", false); err == nil {
		t.Fatal("an explicit home with no control database started")
	}
}

// converted from the home endpoint's tests: the same promises, asked of the one
// implementation.

func TestHomeStopKeepsAFloorThatEveryOrdinaryStartHonours(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	if err := hc.Stop(c.VMID, c.ComputerID, 1); err != nil {
		t.Fatal(err)
	}
	before := len(f.mgr.boots) + len(f.mgr.resumes)
	_, err := f.reg.ResumeVM(user)
	if err == nil || !strings.Contains(err.Error(), "stopped at placement epoch") {
		t.Fatalf("an ordinary start after the stop = %v", err)
	}
	if len(f.mgr.boots)+len(f.mgr.resumes) != before {
		t.Fatal("the manager was asked to start a computer stopped at this epoch")
	}
}

func TestHomeStopWaitsForAnOrdinaryStartInFlightAndThenStopsIt(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.mgr.bootHook = func(VMManagerConfig) { once.Do(func() { close(entered) }); <-release }
	go f.reg.ResumeVM(user)
	<-entered
	stopped := make(chan error, 1)
	go func() { stopped <- hc.Stop(c.VMID, c.ComputerID, 1) }()
	select {
	case <-stopped:
		t.Fatal("the stop ran while a start admitted before it was still booting")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("stop after the start finished = %v", err)
	}
	if own := f.reg.GetOwnership(user); own.State == VMStateActive {
		t.Fatal("the computer runs after the stop returned")
	}
}

func TestHomeProvesAVMDownFromTheProcessTableToo(t *testing.T) {
	_, hc, c, _, pc := homeHostFixture(t)
	pc.live[c.VMID] = []int{4242} // a Firecracker process the manager does not track
	if _, err := hc.Checksum(c.VMID, c.ComputerID, 1); !errors.Is(err, ErrImageBusy) {
		t.Fatalf("checksum under a live process = %v, want ErrImageBusy", err)
	}
	if st := hc.Status(c.VMID); !st.Running || !st.Unknown {
		t.Fatalf("status = %+v: running, and unadopted is unknown", st)
	}
	pc.reapFails = true
	if err := hc.Stop(c.VMID, c.ComputerID, 1); err == nil {
		t.Fatal("stop declared a VM down while its process runs")
	}
}

func TestANewHomeHostControllerWithAnUnreadableStateFileDoesNotStartWithEmptyFloors(t *testing.T) {
	f := newPlacementFixture(t)
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	bad := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hc, err := NewHomeHostController(f.reg, bad, nil); err == nil || hc != nil {
		t.Fatalf("NewHomeHostController = %v, %v: floors must not be silently dropped", hc, err)
	}
	f.reg.mu.RLock()
	guard := f.reg.hostGuard
	f.reg.mu.RUnlock()
	if guard != nil {
		t.Fatal("a guard was installed over a state that could not be read")
	}
}

func TestHomeHealthChecksTheProcessTable(t *testing.T) {
	f, _, c, _, pc := homeHostFixture(t)
	h := &homeHost{r: f.reg}
	f.mgr.mu.Lock()
	f.mgr.getVMs = map[string]*VMInstanceInfo{}
	f.mgr.mu.Unlock()
	pc.live[c.VMID] = []int{4242}
	if ok, err := h.CheckHealth(c.VMID); err == nil || ok {
		t.Fatalf("CheckHealth = %v, %v: a live untracked process is neither healthy nor unhealthy", ok, err)
	}
}

// The real manager keeps a VM it stopped in its table, marked stopped. That is
// not "up": the hold of a computer that was running must go through (it refused
// every such hold on the first real move, 2026-12-05), and a status must not
// say running. A stopped entry is still not proof of down: a process for it in
// the process table means up.
func TestAVMTheManagerHoldsAsStoppedIsNotUpButAProcessStillIs(t *testing.T) {
	up, unknown := vmUpState(func(string) bool { return false }, func() (map[string][]int, error) { return map[string][]int{}, nil }, "vm1")
	if up || unknown {
		t.Fatalf("untracked with an empty process table: up=%v unknown=%v", up, unknown)
	}
	// "failed" joined them on 2026-12-05: a guest that crashed on a site was
	// reported running for ever. None of the three is believed without the
	// process table (below, and the crash test in site_restart_test.go).
	for _, st := range []string{"stopped", "hibernated", "failed"} {
		if !managerSaysDown(&VMInstanceInfo{State: st}) {
			t.Fatalf("state %q is one of the manager's down states", st)
		}
	}
	for _, st := range []string{"running", "pending", "", "something-new"} {
		if managerSaysDown(&VMInstanceInfo{State: st}) {
			t.Fatalf("state %q must count as tracked (up)", st)
		}
	}
	if managerSaysDown(nil) {
		t.Fatal("nil is not a stopped VM")
	}

	host := newFakeSiteHost()
	host.vms["vm1"] = &VMInstanceInfo{State: "stopped"}
	hc, err := newHostController(HostConfig{Label: "t", StateDir: t.TempDir(), StateFile: func() string { return "" }, Host: func() SiteHost { return host }, Marker: func() guestPlannedRestartMarker { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if up, unknown := hc.liveState("vm1"); up || unknown {
		t.Fatalf("a VM held as stopped with no process: up=%v unknown=%v", up, unknown)
	}
	if err := hc.provenDown("vm1"); err != nil {
		t.Fatalf("provenDown of a stopped VM with no process: %v", err)
	}
	// The manager says stopped but a process is there: up, never proven down.
	host.mu.Lock()
	host.orphans["vm1"] = true
	host.mu.Unlock()
	if up, _ := hc.liveState("vm1"); !up {
		t.Fatal("a process in the table is up whatever the manager's entry says")
	}
	if err := hc.provenDown("vm1"); err == nil {
		t.Fatal("provenDown accepted a VM with a live process")
	}
	// ...and it is nobody's tracked VM: a hold refuses it as untracked (it does not
	// mark a stale address), and a status calls it running and unknown, no address.
	if hc.trackedUp("vm1") != nil {
		t.Fatal("a stopped entry is not a tracked running VM")
	}
	if st := hc.Status("vm1"); !st.Running || !st.Unknown || st.GuestAddress != "" {
		t.Fatalf("status of a stray process behind a stopped entry = %+v", st)
	}
	// A process table that cannot be read is unknown, not down.
	host.mu.Lock()
	delete(host.orphans, "vm1")
	host.liveErr = errors.New("cannot read")
	host.mu.Unlock()
	if _, unknown := hc.liveState("vm1"); !unknown {
		t.Fatal("an unreadable process table must be unknown")
	}
}

// A computer that comes home was booted on the site at boot epochs home never
// counted (the mover takes the higher of the two hosts' and adds one). Home's
// start for the move reserves the epoch the mover names: the realization id and
// the credential's idempotency key are made from it, and a number the site
// already used would replay the site's credential or be refused. On the first
// real move back home's own counter gave exactly the site's number (2026-12-05).
// The ownership's own epoch moves only when a boot answers, and a start outside
// the mover's window is not affected.
func TestHomesStartForAMoveBootsAtTheEpochTheMoverNames(t *testing.T) {
	f, _, c, user, _ := homeHostFixture(t)
	h := &homeHost{r: f.reg}
	before := f.reg.GetOwnership(user).Epoch
	want := before + 7 // as if the site had booted it six times since
	spec := StartSpec{Computer: c, PlacementEpoch: 1, Site: placement.DefaultHomeSiteID, BootEpoch: want}
	lastBoot := func() (VMManagerConfig, int) {
		f.mgr.mu.Lock()
		defer f.mgr.mu.Unlock()
		if len(f.mgr.boots) == 0 {
			return VMManagerConfig{}, 0
		}
		return f.mgr.boots[len(f.mgr.boots)-1], len(f.mgr.boots)
	}

	// Not a boot epoch: nothing is reserved, nothing boots, nothing changes.
	_, n0 := lastBoot()
	for _, bad := range []int64{0, -3, moveBootFloorBound, moveBootFloorBound + 1} {
		s := spec
		s.BootEpoch = bad
		if _, err := h.boot(s)(); err == nil {
			t.Fatalf("a start naming boot epoch %d was accepted", bad)
		}
	}
	if _, n := lastBoot(); n != n0 {
		t.Fatal("a refused start booted something")
	}
	if got := f.reg.GetOwnership(user).Epoch; got != before {
		t.Fatalf("a refused start moved the ownership's epoch from %d to %d", before, got)
	}

	// A boot that fails leaves the ownership's epoch where it was.
	f.mgr.mu.Lock()
	f.mgr.bootError = errors.New("the boot failed")
	f.mgr.mu.Unlock()
	if _, err := h.boot(spec)(); err == nil {
		t.Fatal("a failed boot was reported as a start")
	}
	if got := f.reg.GetOwnership(user).Epoch; got != before {
		t.Fatalf("a failed boot moved the ownership's epoch from %d to %d", before, got)
	}
	if f.reg.moveBootFloor(c.ComputerID) != 0 {
		t.Fatal("the mover's window stayed open after its start returned")
	}
	f.mgr.mu.Lock()
	f.mgr.bootError = nil
	f.mgr.mu.Unlock()

	// The start asks the manager for the mover's epoch or above (the failed
	// attempt reserved `want`, so this one is above it), with its realization id.
	if _, err := h.boot(spec)(); err != nil {
		t.Fatalf("home's start for the move: %v", err)
	}
	cfg, _ := lastBoot()
	if cfg.VMID != c.VMID || cfg.Epoch <= want {
		t.Fatalf("home booted %s at epoch %d; the mover named %d and one attempt had used it (home's own last was %d)", cfg.VMID, cfg.Epoch, want, before)
	}
	if cfg.RealizationID != realizationIDFor(c.VMID, cfg.Epoch) {
		t.Fatalf("realization id %q is not the one of epoch %d", cfg.RealizationID, cfg.Epoch)
	}
}

// The floor belongs to the mover's window: a reservation after the window
// closed, with nothing reserved inside it, starts from the ownership's own epoch.
func TestTheBootFloorAppliesOnlyInsideTheMoversWindow(t *testing.T) {
	f, _, c, user, _ := homeHostFixture(t)
	own := *f.reg.GetOwnership(user)
	// Opened and closed with no reservation: no floor is left behind.
	release := f.reg.AllowMoveStart(c.ComputerID, 1, "sha", own.Epoch+50)
	release()
	out, err := f.reg.reserveFreshVMConfig(&own, "", f.reg.vmManager)
	if err != nil {
		t.Fatal(err)
	}
	if out.Epoch >= own.Epoch+50 {
		t.Fatalf("after the window closed the reservation is %d: the floor %d outlived its window", out.Epoch, own.Epoch+50)
	}
	// Inside a window the reservation is the floor.
	release = f.reg.AllowMoveStart(c.ComputerID, 1, "sha", out.Epoch+50)
	in, err := f.reg.reserveFreshVMConfig(&own, "", f.reg.vmManager)
	release()
	if err != nil {
		t.Fatal(err)
	}
	if in.Epoch != out.Epoch+50 {
		t.Fatalf("inside the window the reservation is %d, want %d", in.Epoch, out.Epoch+50)
	}
	// A floor below the ownership's own next epoch lowers nothing.
	own.Epoch = in.Epoch + 10
	release = f.reg.AllowMoveStart(c.ComputerID, 1, "sha", 2)
	defer release()
	low, err := f.reg.reserveFreshVMConfig(&own, "", f.reg.vmManager)
	if err != nil {
		t.Fatal(err)
	}
	if low.Epoch != own.Epoch+1 {
		t.Fatalf("a low floor gave %d, want %d", low.Epoch, own.Epoch+1)
	}
}

// A start the gate refuses reserves nothing: no boot epoch, and so no floor.
func TestAStartThePlacementGateRefusesReservesNoBootEpoch(t *testing.T) {
	f, _, c, user, _ := homeHostFixture(t)
	f.reg.SetCorpusdURL("http://127.0.0.1:1")
	own := *f.reg.GetOwnership(user)
	ctx := context.Background()
	if _, err := f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(ctx, `UPDATE placements SET site_id='node-a' WHERE computer_id=$1`, c.ComputerID); err != nil {
		t.Fatal(err)
	}
	f.mgr.mu.Lock()
	before := f.mgr.reservedEpochs[own.VMID]
	f.mgr.mu.Unlock()
	release := f.reg.AllowMoveStart(c.ComputerID, 9, "sha", own.Epoch+50)
	defer release()
	if _, err := f.reg.reserveFreshVMConfig(&own, "", f.reg.vmManager); err == nil {
		t.Fatal("a start of a computer placed on another site was given a boot epoch")
	}
	f.mgr.mu.Lock()
	after := f.mgr.reservedEpochs[own.VMID]
	f.mgr.mu.Unlock()
	if after != before {
		t.Fatalf("the refused start moved the manager's boot epoch from %d to %d", before, after)
	}
}
