package vmctl

import (
	"context"
	"encoding/json"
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

// Station M5, review round 2 (both seats sent it back, narrower). Two classes,
// grepped for across the whole change, each site named in the change entry:
//
//	A  "unknown / unprovable is treated as stopped, or as licence to act"
//	   A1 Reconcile never kills what it cannot adopt
//	   A2 no start anywhere in the mover unless the endpoint proves !Running && !Unknown
//	   A3 home proves a VM down with the same manager + process-table helper as a site
//	   A4 a failed completion never rolls back a target that runs at the epoch
//	B  "a failed or half-done persistence is ignored"
//	   B1 start / quiesce / local start fail (or say so) when their record is not saved
//	   B2 the image install is crash safe at every step, not only one
//	   B3 a refused raise leaves no record
//	C  C1 stuck is loud and retried, C2 the move start is bound to its image,
//	   C3 role and replay, C4 an unmoved computer boots on home as before, C5 temp names

// ---- A1 ---------------------------------------------------------------------

func TestReconcileNeverKillsWhatItCannotAdoptAndRefusesOperationsOnIt(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm-a", 2)
	f.ctl.hc.st.Bound["vm-a"] = "c1"
	f.ctl.hc.st.VMs["vm-a"] = &siteVMRecord{ComputerID: "c1", VMID: "vm-a", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"}
	f.ctl.hc.st.VMs["vm-b"] = &siteVMRecord{ComputerID: "c2", VMID: "vm-b", PlacementEpoch: 2, BootEpoch: 5, Phase: "starting"}
	f.host.orphans["vm-a"], f.host.orphans["vm-b"] = true, true
	f.host.reattachErr = errors.New("the VMM socket does not answer yet")
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if len(f.host.reaped) != 0 {
		t.Fatalf("reconcile killed %v: it may be the rightful current copy\n%s", f.host.reaped, lines)
	}
	if !f.host.orphans["vm-a"] || !f.host.orphans["vm-b"] {
		t.Fatal("a survivor was removed")
	}
	for _, id := range []string{"vm-a", "vm-b"} {
		if !strings.Contains(lines, id) || !strings.Contains(lines, "unproven") {
			t.Errorf("reconcile did not say %s is unproven:\n%s", id, lines)
		}
	}
	if status, _ := f.do("checksum", "POST", "/internal/site/checksum", `{"vm_id":"vm-a"}`, 2); status != http.StatusConflict {
		t.Fatalf("an operation on an unadopted survivor = %d, want 409", status)
	}
	// Only a signed stop instruction kills it.
	if status, _ := f.do("stop", "POST", "/internal/site/stop", `{"vm_id":"vm-a"}`, 2); status != http.StatusOK || len(f.host.reaped) != 1 {
		t.Fatalf("a stop instruction = %d, reaped %v", status, f.host.reaped)
	}
}

// ---- A2 ---------------------------------------------------------------------

func TestNoStartOnATargetThatCannotSayWhetherItRuns(t *testing.T) {
	w := newMoveWorld(t)
	w.wrap("node-a", w.client).statusFn = func(st EndpointStatus) EndpointStatus { st.Unknown = true; return st }
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || f.Step != StepStart {
		t.Fatalf("err = %v, want a failure at the start step", err)
	}
	if w.siteH.bootCount() != 0 {
		t.Fatal("the target was started although it could not say whether it already runs the computer")
	}
}

func TestNoRestartOfASourceThatCannotSayWhetherItRuns(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.wrap(placement.HomeSiteID, w.home).statusFn = func(st EndpointStatus) EndpointStatus { st.Unknown = true; return st }
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) {
		t.Fatalf("err = %v", err)
	}
	if w.homeStarts() != 0 {
		t.Fatal("the source was restarted although it could not say whether it runs")
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Stuck != placement.StuckRollbackPending {
		t.Fatalf("row = %+v, want placed on the source and stuck rollback_pending", p)
	}
}

// ---- A3 ---------------------------------------------------------------------

type unreadableTable struct{ *processControlVMManager }

func (unreadableTable) LiveFirecrackerVMs() map[string][]int { return nil }

func homeEndpointFor(t *testing.T, f *placementFixture, mgr VMManager) (*LocalEndpoint, MoveComputer) {
	t.Helper()
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	if _, err := f.reg.ResolveOrAssign("user-home"); err != nil {
		t.Fatal(err)
	}
	own := f.reg.GetOwnership("user-home")
	f.sleep("user-home")
	f.reg.SetVMManager(mgr)
	e, lerr := NewLocalEndpoint(placement.HomeSiteID, f.reg, "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	e.Marker = fakeMarker{}
	return e, MoveComputer{ComputerID: f.computerID("user-home"), VMID: own.VMID}
}

func TestHomeProvesAVMDownFromTheProcessTableToo(t *testing.T) {
	f := newPlacementFixture(t)
	pc := &processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}}
	e, c := homeEndpointFor(t, f, pc)
	ctx := context.Background()
	pc.live[c.VMID] = []int{4242} // a Firecracker process the manager does not track (a restart's survivor)
	if _, err := e.Checksum(ctx, c, 1); !errors.Is(err, ErrImageBusy) {
		t.Fatalf("checksum under a live process = %v, want ErrImageBusy", err)
	}
	if _, _, _, err := e.ReadChunk(ctx, c, 1, 0, 4); !errors.Is(err, ErrImageBusy) {
		t.Fatalf("read under a live process = %v", err)
	}
	if st, _ := e.Status(ctx, c, 1); !st.Running {
		t.Fatal("status says a VM with a live process is not running")
	}
	pc.reapFails = true
	if err := e.Stop(ctx, c, 1); err == nil {
		t.Fatal("stop declared a VM down while its process runs")
	}
	// A process table that cannot be read is unknown, never down.
	un := unreadableTable{&processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}}}
	f.reg.SetVMManager(un)
	if st, _ := e.Status(ctx, c, 1); !st.Unknown {
		t.Fatal("status with an unreadable process table is not Unknown")
	}
	if err := e.Stop(ctx, c, 1); err == nil {
		t.Fatal("stop declared a VM down with an unreadable process table")
	}
}

// ---- A4 ---------------------------------------------------------------------

func breakTarget(w *moveWorld) func() {
	return func() {
		if _, err := w.db.Exec(`UPDATE placements SET target_site_id = 'node-z' WHERE computer_id = ?`, testComputer); err != nil {
			w.t.Error(err)
		}
	}
}

func fixTarget(w *moveWorld) func() {
	return func() {
		if _, err := w.db.Exec(`UPDATE placements SET target_site_id = 'node-a' WHERE computer_id = ?`, testComputer); err != nil {
			w.t.Error(err)
		}
	}
}

func TestAFailedCompletionNeverRollsBackATargetThatRunsAtTheEpoch(t *testing.T) {
	w := newMoveWorld(t)
	var mu sync.Mutex
	retries := 0
	w.mover.hook = func(step string) error {
		if step == StepStart {
			breakTarget(w)() // the completion's guard no longer matches: a store blip
		}
		return nil
	}
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		retries++
		n := retries
		mu.Unlock()
		if n >= 2 { // the second retry finds the row sound again
			fixTarget(w)()
		}
		return nil
	}
	rc, err := w.move()
	if err != nil {
		t.Fatalf("a completion that succeeds on retry must complete the move: %v", err)
	}
	if rc.Outcome != "moved" || !w.siteRunning() || w.homeRunning() {
		t.Fatalf("outcome %q site running %v home running %v", rc.Outcome, w.siteRunning(), w.homeRunning())
	}
}

func TestACompletionThatKeepsFailingEndsStuckWithTheTargetStillRunning(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(step string) error {
		if step == StepStart {
			breakTarget(w)()
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck || f.RolledBack {
		t.Fatalf("err = %v, want stuck and not rolled back", err)
	}
	if !w.siteRunning() {
		t.Fatal("the target that was healthy at the epoch was stopped: its writes are lost")
	}
	if w.homeStarts() != 0 {
		t.Fatal("the source was restarted under a running target")
	}
}

// ---- B1 ---------------------------------------------------------------------

func TestAStartWhoseRecordCannotBeSavedAfterTheBootDoesNotLeaveARunningVMBehind(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	f.host.afterBoot = func() { f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "gone", "state.json") }
	status, _ := f.do("start", "POST", "/internal/site/start", startBody, 2)
	if status == http.StatusOK {
		t.Fatal("a start answered 200 although its record was not saved")
	}
	if f.host.GetVM("vm1") != nil {
		t.Fatal("the VM it booted still runs although the start failed")
	}
}

func TestAQuiesceThatCannotRecordItsStopFails(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	f.ctl.cfg.Marker = fakeMarker{}
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "gone", "state.json")
	if status, _ := f.do("quiesce", "POST", "/internal/site/quiesce", `{"vm_id":"vm1"}`, 2); status == http.StatusOK {
		t.Fatal("a quiesce answered 200 although it could not record that it stopped the VM")
	}
}

func TestAHomeStartThatHappenedButWasNotRecordedIsNotAFailedStart(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.home.startRecordErr = ErrStartedNotRecorded
	rc, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID})
	if err != nil {
		t.Fatalf("a start that ran but was not recorded rolled the move back: %v", err)
	}
	if p := w.row(); p.SiteID != placement.HomeSiteID || p.State != placement.StatePlaced || !w.homeRunning() {
		t.Fatalf("row %+v home running %v", p, w.homeRunning())
	}
	if len(rc.Warnings) == 0 || !strings.Contains(strings.Join(rc.Warnings, " "), "not saved") {
		t.Fatalf("warnings = %v", rc.Warnings)
	}
}

// ---- B2 ---------------------------------------------------------------------

func TestTheInstallSurvivesACrashAfterEveryOneOfItsSteps(t *testing.T) {
	for _, point := range []string{"intent", "aside", "installed", "verified"} {
		t.Run(point, func(t *testing.T) {
			s := newImageStore(t.TempDir())
			const sumOld = "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589"
			s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
			if err := s.Finish("v", 1, 4, sumOld); err != nil {
				t.Fatal(err)
			}
			nw := []byte("wxyz")
			s.WriteChunk("v", 2, 4, 0, nw, false, 0)
			installCrashHook = func(p string) error {
				if p == point {
					return errCrashed
				}
				return nil
			}
			err := s.Finish("v", 2, 4, fileSumOf(nw))
			installCrashHook = nil
			if !errors.Is(err, errCrashed) {
				t.Fatalf("Finish with a crash at %s = %v (the step has no crash point)", point, err)
			}
			s2 := newImageStore(s.root) // a new process
			info, err := s2.Info("v")
			dir, _ := s2.vmDir("v")
			if point == "intent" {
				// nothing moved yet: the old image is live; a repeated Finish completes
				if err != nil || string(mustRead(t, filepath.Join(dir, "data.img"))) != "abcd" {
					t.Fatalf("after a crash at intent: %+v %v", info, err)
				}
				if err := s2.Finish("v", 2, 4, fileSumOf(nw)); err != nil {
					t.Fatalf("repeated Finish: %v", err)
				}
				info, _ = s2.Info("v")
			}
			if !info.Present || info.Epoch != 2 || info.SHA256 != fileSumOf(nw) {
				t.Fatalf("after a crash at %s: %+v", point, info)
			}
			if got := mustRead(t, filepath.Join(dir, "data.img")); string(got) != "wxyz" {
				t.Fatalf("live image after a crash at %s = %q (the new image must be live, never clobbered)", point, got)
			}
			if old := mustRead(t, filepath.Join(dir, "data.img.superseded-2")); string(old) != "abcd" {
				t.Fatalf("the preserved previous image after a crash at %s = %q", point, old)
			}
			if _, err := os.Stat(filepath.Join(dir, installMeta)); err == nil {
				t.Fatal("the install intent was left behind")
			}
			// And a Finish again is a success that changes nothing.
			if err := s2.Finish("v", 2, 4, fileSumOf(nw)); err != nil {
				t.Fatalf("Finish after recovery: %v", err)
			}
			if got := mustRead(t, filepath.Join(dir, "data.img")); string(got) != "wxyz" {
				t.Fatalf("a repeated Finish changed the live image to %q", got)
			}
		})
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- B3 ---------------------------------------------------------------------

func TestARefusedRaiseLeavesNoRecordBehind(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	// A higher instruction for the computer landed first.
	f.ctl.hc.mu.Lock()
	f.ctl.hc.st.Epochs["c1"] = 10
	f.ctl.hc.mu.Unlock()
	var spec StartSpec
	if err := json.Unmarshal([]byte(startBody), &spec); err != nil {
		t.Fatal(err)
	}
	if err := f.ctl.hc.Start(spec, func() (*VMInstanceInfo, error) { t.Fatal("booted"); return nil, nil }); err == nil {
		t.Fatal("a start whose raise was refused went ahead")
	}
	f.ctl.hc.mu.Lock()
	rec := f.ctl.hc.st.VMs["vm1"]
	f.ctl.hc.mu.Unlock()
	if rec != nil {
		t.Fatalf("a refused start left a phantom record: %+v", rec)
	}
}

// ---- C1 ---------------------------------------------------------------------

func TestTheResolverRetriesAStuckMoveWithoutARestartOfVmctl(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepMarkMoving)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	we := w.wrap("node-a", w.client)
	we.statusErr = errors.New("connection refused")
	m := w.newMover()
	m.RecoverDeadline = 30 * time.Millisecond
	if err := m.ResolveStuck(context.Background()); err == nil {
		t.Fatal("a stuck move reported no error")
	}
	if got := m.StuckMoves(); len(got) != 1 || got[0].ComputerID != testComputer {
		t.Fatalf("StuckMoves = %+v, want the one stuck computer (the health surface)", got)
	}
	delete(w.wrapped, "node-a")
	if err := m.ResolveStuck(context.Background()); err != nil {
		t.Fatalf("the resolver, once the site answers: %v", err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Epoch != 3 || w.homeStarts() != 1 {
		t.Fatalf("row %+v starts %d", p, w.homeStarts())
	}
	if got := m.StuckMoves(); len(got) != 0 {
		t.Fatalf("StuckMoves after the resolve = %+v", got)
	}
}

func TestTheResolverFinishesTheAckPendingRollbackAndRestartsTheSource(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepRouteLag {
			w.fh.pushStatus = http.StatusServiceUnavailable
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("setup: the move did not end stuck")
	}
	if w.homeStarts() != 0 {
		t.Fatal("setup: the source ran before the ack")
	}
	w.fh.pushStatus = 0 // the gateway answers again
	m := w.newMover()
	if err := m.ResolveStuck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.homeStarts() != 1 || !w.homeRunning() {
		t.Fatalf("the resolver did not restart the source (starts %d)", w.homeStarts())
	}
	if rc, _, _ := m.Receipts.Load(testComputer); rc.Outcome != "rolled_back" {
		t.Fatalf("receipt = %+v", rc)
	}
}

func TestTheResolverRestartsASourceThatCouldNotBeProvenDownOnceItCan(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	we := w.wrap(placement.HomeSiteID, w.home)
	we.statusFn = func(st EndpointStatus) EndpointStatus { st.Unknown = true; return st }
	if _, err := w.move(); err == nil {
		t.Fatal("setup")
	}
	delete(w.wrapped, placement.HomeSiteID)
	if err := w.newMover().ResolveStuck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.homeStarts() != 1 {
		t.Fatalf("starts = %d", w.homeStarts())
	}
}

// ---- C2 ---------------------------------------------------------------------

func TestTheMoveStartIsBoundToTheVerifiedImageAtTheGateNotOnlyInTheMoversCall(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	if _, err := f.reg.ResolveOrAssign("user-c2"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-c2")
	own := f.reg.GetOwnership("user-c2")
	f.sleep("user-c2")
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	f.store.Move(ctx, id, 1, "node-a", placement.StatePlaced, "", "t")
	f.store.Move(ctx, id, 2, "node-a", placement.StateMoving, placement.HomeSiteID, "move:x")
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	e, lerr := NewLocalEndpoint(placement.HomeSiteID, f.reg, "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	e.Marker = fakeMarker{}
	release := f.reg.AllowMoveStart(id, 3)
	defer release()
	base := len(f.mgr.boots) + len(f.mgr.resumes)
	// While the mover's window is open, any start that reaches the gate is held to
	// the image rule: the unverified image is not booted by anyone.
	if _, err := f.reg.ResumeVM("user-c2"); err == nil {
		t.Fatal("a start inside the mover's window booted an image that is not the verified one")
	}
	if len(f.mgr.boots)+len(f.mgr.resumes) != base {
		t.Fatal("the manager was asked to start")
	}
	_ = own
}

// ---- C3 ---------------------------------------------------------------------

func TestExplicitHomeWithNoControlDatabaseDoesNotStart(t *testing.T) {
	if err := RoleStartable(SiteRoleHome, false); err == nil {
		t.Fatal("a home with no control database was allowed to start")
	}
	if err := RoleStartable(SiteRoleHome, true); err != nil {
		t.Fatal(err)
	}
	if err := RoleStartable(SiteRoleSite, false); err != nil {
		t.Fatalf("a site needs no control database: %v", err)
	}
}

func TestTheInstructionWindowAfterARestartAllowsForClockSkew(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.cfg.Verifier.NotBefore = time.Now().Add(-60 * time.Second)
	for _, tc := range []struct {
		issuedAgo time.Duration
		want      int
	}{{50 * time.Second, http.StatusUnauthorized}, {20 * time.Second, http.StatusOK}} {
		sg := NewInstructionSigner(f.signer.key)
		ago := tc.issuedAgo
		sg.now = func() time.Time { return time.Now().Add(-ago) }
		if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", func(r *http.Request) {
			_ = sg.Sign(r, "status", "c1", 2, "node-a", nil)
		}); status != tc.want {
			t.Errorf("issued %s before now, site started 60s ago = %d, want %d", ago, status, tc.want)
		}
	}
}

// ---- C4 ---------------------------------------------------------------------

func TestAnUnmovedComputerWithAnUnverifiedImageStillBootsOnHome(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-unmoved"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-unmoved")
	before := len(f.mgr.boots) + len(f.mgr.resumes)
	if _, err := f.reg.ResumeVM("user-unmoved"); err != nil {
		t.Fatalf("an unmoved computer did not boot on home: %v", err)
	}
	if len(f.mgr.boots)+len(f.mgr.resumes) != before+1 {
		t.Fatal("the manager was not asked to start it")
	}
}

func TestOnlyTheMoverReachesLocalEndpointStart(t *testing.T) {
	entries, _ := filepath.Glob("*.go")
	cmd, _ := filepath.Glob("../../cmd/vmctl/*.go")
	for _, name := range append(entries, cmd...) {
		if strings.HasSuffix(name, "_test.go") || strings.Contains(name, "cold_move") || strings.Contains(name, "host_") {
			continue
		}
		raw, _ := os.ReadFile(name)
		if strings.Contains(string(raw), "LocalEndpoint") {
			t.Errorf("%s mentions LocalEndpoint: only the mover starts a computer through it", name)
		}
	}
}

// ---- C5 ---------------------------------------------------------------------

func TestConcurrentAtomicWritesToOnePathDoNotCollide(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				if err := writeJSONAtomic(path, map[string]int{"i": i, "k": k}); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("a concurrent write failed: %v", err)
	}
	var v map[string]int
	if err := readJSON(path, &v); err != nil {
		t.Fatalf("the file is not whole after concurrent writes: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}
