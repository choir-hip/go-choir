package vmmanager

// Review of S3a and S3b by two seats (2026-12-06): the failure list, written
// before the fixes. Each test here failed on the commit it reviewed.
//
//	R1  ServiceProvenDown after a REAL launch and a controller restart (a
//	    second manager over the same state): a live service is never proven
//	    down, whatever shape its argv has; a live jailer for the id, a tracked
//	    instance not yet started, a reused pid are each decided correctly; and
//	    bootServiceVM refuses to boot over a live process by the same witness.
//	R2  every failure after the image exists is boot_failed; admission
//	    (already_running) comes before the image; the image step's only outcomes
//	    are success, image_create_failed with nothing left, and disk_shrink.
//	R3  create and boot of one service never race on the image.
//	R4  the IPv6 drop is part of the service path; a refused reattach closes the
//	    tap; a state directory that cannot be read changes no computer's seeding;
//	    start-up installs a service's rules above the base jumps.
//
// The argv shapes below are the REAL ones. The jailer prepends
// `--id <id> --start-time-us N --start-time-cpu-us N --parent-cpu-time-us N`
// to the binary's arguments (Firecracker's jailer; docs/archive/reports/
// computer-isolation-security-review-2026-10-14.md, "always prepends --id <id>
// --start-time-us ..."), then execs it, so a jailed Firecracker's own argv
// carries --id: that is how the computer detector (firecrackerVMIDsFromEntries,
// scripts/vmm_confinement_verify.py) finds the six live computers, and what
// the Node A U1F run's cleanup relied on. What our launch passes after "--" is
// asserted in TestServiceJailerArguments.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

const realFirecrackerArgv = "/nix/store/x-firecracker/bin/firecracker\x00--id\x00%s\x00--start-time-us\x00123\x00--start-time-cpu-us\x0045\x00--parent-cpu-time-us\x0067\x00--no-api\x00--enable-pci\x00--config-file\x00/fc-config.json\x00"
const realJailerArgv = "/nix/store/x-firecracker/bin/jailer\x00--id\x00%s\x00--exec-file\x00/nix/store/x-firecracker/bin/firecracker\x00--uid\x00900001\x00--gid\x00900001\x00--chroot-base-dir\x00/b\x00--new-pid-ns\x00--cgroup-version\x002\x00--\x00--no-api\x00--enable-pci\x00--config-file\x00/fc-config.json\x00"

// R1: the process this launch creates, found after a controller restart.
func TestServiceProvenDownAfterARealLaunchAndRestart(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	// The witness is written at launch, beside the record.
	if data, err := os.ReadFile(filepath.Join(f.mgr.vmStateDir("service-probe"), "process.json")); err != nil || !strings.Contains(string(data), "start_ticks") {
		t.Fatalf("no process witness at launch: %q, %v", data, err)
	}
	m2 := f.restart() // knows nothing but the state directory
	if down, err := m2.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("a live service after a controller restart: down=%v err=%v, want not down", down, err)
	}
	// A second boot over the live process is refused, and launches nothing.
	again := svcConfig("probe", relR1, 1)
	again.Service.BootEpoch = 2
	if _, err := m2.BootVM(again); refusalCode(err) != sc.CodeNotProvenDown {
		t.Fatalf("boot over a live untracked service: %v, want not_proven_down", err)
	}
	if f.launches() != 1 {
		t.Fatalf("a second Firecracker was launched (%d launches)", f.launches())
	}
	// Once the process is gone it is proven down, and a boot goes ahead.
	f.kill()
	if down, err := m2.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("after the process exited: down=%v err=%v, want down", down, err)
	}
	if _, err := m2.BootVM(again); err != nil {
		t.Fatalf("boot after proven down: %v", err)
	}
}

// A pid the kernel gave to another process is not the service.
func TestServiceProvenDownIgnoresAReusedPid(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	m2 := f.restart()
	f.mu.Lock()
	f.tokens[f.pid]++ // the same pid, a different process (another start time)
	f.mu.Unlock()
	if down, err := m2.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("a reused pid kept the service 'alive' for ever: down=%v err=%v", down, err)
	}
	// The same through the tracked instance of the first manager (adopted or
	// launched): a tracked pid is alive only if it is still that process.
	if down, err := f.mgr.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("tracked pid reused: down=%v err=%v", down, err)
	}
}

// A corrupt witness is doubt, not "down"; a missing one is no witness.
func TestServiceProvenDownDoubtsACorruptWitness(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	f.kill()
	m2 := f.restart()
	path := filepath.Join(f.mgr.vmStateDir("service-probe"), "process.json")
	if err := os.WriteFile(path, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if down, err := m2.ServiceProvenDown("probe"); err == nil || down {
		t.Fatalf("corrupt witness: down=%v err=%v, want an error", down, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if down, err := m2.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("no witness and nothing else alive: down=%v err=%v", down, err)
	}
}

// R1 with the real argv shapes in a process table.
func TestServiceProvenDownReadsTheRealArgv(t *testing.T) {
	m := NewManager(ManagerConfig{StateDir: t.TempDir()})
	proc := t.TempDir()
	m.procRoot = proc
	put := func(pid, cmdline string) {
		dir := filepath.Join(proc, pid)
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	put("101", "/usr/bin/sshd\x00-D\x00")
	put("102", strings.Replace(realFirecrackerArgv, "%s", "service-other", 1))
	if down, err := m.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("another service's process: down=%v err=%v", down, err)
	}
	// A jailer still setting up for this id (before it execs Firecracker).
	put("103", strings.Replace(realJailerArgv, "%s", "service-probe", 1))
	if down, err := m.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("a live jailer for the id: down=%v err=%v, want not down", down, err)
	}
	if err := os.RemoveAll(filepath.Join(proc, "103")); err != nil {
		t.Fatal(err)
	}
	put("104", strings.Replace(realFirecrackerArgv, "%s", "service-probe", 1))
	if down, err := m.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("the real Firecracker argv: down=%v err=%v, want not down", down, err)
	}
	if down, err := m.ServiceProvenDown("other"); err != nil || down {
		t.Fatalf("other: down=%v err=%v", down, err)
	}
	// A process that merely names the id is not a VMM.
	if err := os.RemoveAll(filepath.Join(proc, "104")); err != nil {
		t.Fatal(err)
	}
	put("105", "/usr/bin/tail\x00--id\x00service-probe\x00")
	if down, err := m.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("a tail naming the id: down=%v err=%v", down, err)
	}
}

// A tracked instance registered before its process started (pid 0) is not down.
func TestServiceProvenDownNotWhileTheLaunchIsPending(t *testing.T) {
	m := NewManager(ManagerConfig{StateDir: t.TempDir()})
	m.procRoot = t.TempDir()
	m.vms["service-probe"] = &VMInstance{State: StatePending}
	if down, err := m.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("a pending launch: down=%v err=%v, want not down", down, err)
	}
	m.vms["service-probe"].State = StateFailed
	if down, err := m.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("a failed launch with no process: down=%v err=%v", down, err)
	}
}

// If the witness cannot be recorded the boot does not stand.
func TestServiceBootWithoutAWitnessFails(t *testing.T) {
	f := newSvcFixture(t)
	f.mgr.procStartTicksFn = func(int) (uint64, error) { return 0, os.ErrPermission }
	_, err := bootService(f.mgr, f.cfg)
	if refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("err = %v, want boot_failed", err)
	}
	if inst := f.mgr.GetVM("service-probe"); inst == nil || inst.State == StateRunning {
		t.Fatalf("instance = %+v", inst)
	}
	if f.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("tap survived")
	}
}

// R2: admission first, and one outcome per step.
func TestServiceAlreadyRunningOutranksTheDiskRule(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	other := svcConfig("probe", relR1, 2)
	other.Service.BootEpoch = 2
	if _, err := f.mgr.BootVM(other); refusalCode(err) != sc.CodeAlreadyRunning {
		t.Fatalf("err = %v, want already_running (not disk_shrink)", err)
	}
}

func TestServiceBootFailureAfterTheImageIsBootFailedWhateverTheCause(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}
	f := newSvcFixture(t)
	if err := f.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatal(err)
	}
	dir := f.mgr.vmStateDir("service-probe")
	if err := os.Chmod(dir, 0o500); err != nil { // the epoch cannot be written
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) })
	_, err := f.mgr.BootVM(f.cfg)
	if refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("an epoch write failure after the image: %v, want boot_failed", err)
	}
	if f.launches() != 0 {
		t.Fatal("launched")
	}
}

func TestServiceImageStepOutcomes(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	// data.img that is not a regular file: nothing of ours, and image_create_failed.
	if err := os.MkdirAll(filepath.Join(f.mgr.vmStateDir(vm), "data.img"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.CreateServiceDataImage(f.cfg); refusalCode(err) != sc.CodeImageCreateFailed {
		t.Fatalf("a directory at data.img: %v, want image_create_failed", err)
	}
	_ = os.RemoveAll(filepath.Join(f.mgr.vmStateDir(vm), "data.img"))
	// A free-disk floor: the image size plus a margin must be free.
	f.mu.Lock()
	f.freeB = (1 << 30) + 1<<20
	f.mu.Unlock()
	if err := f.mgr.CreateServiceDataImage(f.cfg); refusalCode(err) != sc.CodeImageCreateFailed {
		t.Fatalf("a full disk: %v, want image_create_failed", err)
	}
	if _, err := os.Lstat(filepath.Join(f.mgr.vmStateDir(vm), "data.img")); err == nil {
		t.Fatal("an image was made on a full disk")
	}
	f.mu.Lock()
	f.freeB = 1 << 50
	f.mu.Unlock()
	if err := f.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatal(err)
	}
	// An existing image never consults the disk.
	f.mu.Lock()
	f.freeB = 0
	f.mu.Unlock()
	if err := f.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatalf("an existing image needs no space: %v", err)
	}
}

// A retry at the same boot epoch after boot_failed is the manager's to allow:
// the controller raises the epoch, the manager does not insist on it.
func TestServiceRetryAfterBootFailedAtTheSameEpoch(t *testing.T) {
	f := newSvcFixture(t)
	fail := true
	real := f.mgr.firecrackerStarter
	f.mgr.firecrackerStarter = func(vm string, args []string) error {
		if fail {
			return os.ErrPermission
		}
		return real(vm, args)
	}
	if _, err := bootService(f.mgr, f.cfg); refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("err = %v", err)
	}
	fail = false
	if _, err := f.mgr.BootVM(f.cfg); err != nil { // the image is there from the first try
		t.Fatalf("retry at the same epoch: %v", err)
	}
}

// R3: the image step and a boot of one service, at once. BootVM creates
// nothing, so the two cannot disturb one another: the image is made once and a
// boot that ran first is boot_failed (and succeeds when retried).
func TestServiceCreateAndBootRaceOnTheImage(t *testing.T) {
	f := newSvcFixture(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = f.mgr.CreateServiceDataImage(f.cfg) }()
	go func() { defer wg.Done(); _, errs[1] = f.mgr.BootVM(f.cfg) }()
	wg.Wait()
	if errs[0] != nil {
		t.Fatalf("create: %v", errs[0])
	}
	if errs[1] != nil && refusalCode(errs[1]) != sc.CodeBootFailed {
		t.Fatalf("boot: %v, want success or boot_failed", errs[1])
	}
	if errs[1] != nil {
		if _, err := f.mgr.BootVM(f.cfg); err != nil {
			t.Fatalf("retry: %v", err)
		}
	}
	if log, _ := os.ReadFile(f.mkfsLog); strings.Count(string(log), "\n") != 1 {
		t.Fatalf("mkfs ran %d times for one image", strings.Count(string(log), "\n"))
	}
	for _, name := range dirNames(t, f.mgr.vmStateDir("service-probe")) {
		if strings.Contains(name, "creating") {
			t.Fatalf("temporary %s left", name)
		}
	}
}

// DiskGiB is bounded by the contract, so no size computation can overflow.
func TestServiceDiskBoundsRefuseOverflow(t *testing.T) {
	f := newSvcFixture(t)
	for _, gib := range []int{0, -1, 257, 1 << 40} {
		cfg := svcConfig("probe", relR1, 1)
		cfg.Service.DiskGiB = gib
		cfg.Service.LaunchDigest = sc.ServiceLaunch{Name: "probe", ImageID: relR1, VCPU: 1, MemMiB: 256, DiskGiB: gib, GuestPort: 8085}.Digest()
		if err := f.mgr.CreateServiceDataImage(cfg); refusalCode(err) != sc.CodeInvalidLaunch {
			t.Errorf("DiskGiB %d: %v, want invalid_launch", gib, err)
		}
	}
	f.nothingWritten("service-probe")
}

// --- second review (seat 2, S3a nb2, nb4, nb5, nb6, nb7) ---

// After the image exists every failure is boot_failed, a typed pre-effect
// code raised late included.
func TestBootFailedMapsEveryCode(t *testing.T) {
	for _, code := range []string{sc.CodeJailerRequired, sc.CodeStaleEpoch, sc.CodeNotProvenDown, sc.CodeImageCreateFailed, sc.CodeInvalidLaunch} {
		if got := refusalCode(bootFailed(sc.Refuse(code, "late"))); got != sc.CodeBootFailed {
			t.Errorf("a late %s surfaced as %q, want boot_failed", code, got)
		}
	}
	if got := refusalCode(bootFailed(os.ErrPermission)); got != sc.CodeBootFailed {
		t.Errorf("a plain error surfaced as %q", got)
	}
	if !sc.Applied(refusalCode(bootFailed(sc.Refuse(sc.CodeJailerRequired, "x")))) {
		t.Error("boot_failed must be the applied failure")
	}
}

// The witness carries the kernel boot id; a witness of another boot is no
// witness (nothing survives a reboot), and an unreadable boot id is doubt.
func TestServiceWitnessCarriesTheBootID(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	data, _ := os.ReadFile(filepath.Join(f.mgr.vmStateDir("service-probe"), "process.json"))
	if !strings.Contains(string(data), `"boot_id":"boot-id-one"`) {
		t.Fatalf("witness = %s", data)
	}
	m2 := f.restart()
	if down, err := m2.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("same boot: down=%v err=%v", down, err)
	}
	good := m2.bootIDFn
	m2.bootIDFn = func() (string, error) { return "", os.ErrPermission }
	if down, err := m2.ServiceProvenDown("probe"); err == nil || down {
		t.Fatalf("an unreadable boot id: down=%v err=%v, want doubt", down, err)
	}
	m2.bootIDFn = good
	f.mu.Lock()
	f.bootID = "boot-id-two" // the host rebooted; the same pid and start time are another process
	f.mu.Unlock()
	if down, err := m2.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("a witness of another boot kept the service alive: down=%v err=%v", down, err)
	}
}

// The real launch writes the pid file, and reattach adopts a live service only
// when the pid is still the witnessed process.
func TestServiceReattachChecksThePidAgainstTheWitness(t *testing.T) {
	f := newSvcFixture(t)
	inst := f.mustBoot(f.cfg)
	vm := "service-probe"
	if pid, err := f.mgr.loadPID(vm); err != nil || pid != inst.PID {
		t.Fatalf("the launch's pid file = %d, %v; want %d", pid, err, inst.PID)
	}
	hostURL := inst.HostURL
	// A pid that has gone to another process is not adopted, and not killed.
	m2 := f.restart()
	f.mu.Lock()
	f.tokens[f.pid]++
	f.mu.Unlock()
	if _, err := m2.ReattachVM(vm, hostURL, 0); err == nil {
		t.Fatal("a reused pid was adopted")
	}
	if m2.GetVM(vm) != nil || !processExists(inst.PID) {
		t.Fatal("a refused reattach tracked or killed the process")
	}
	f.mu.Lock()
	f.tokens[f.pid]--
	f.mu.Unlock()
	// No witness: not adopted.
	witness := filepath.Join(f.mgr.vmStateDir(vm), "process.json")
	saved, _ := os.ReadFile(witness)
	if err := os.Remove(witness); err != nil {
		t.Fatal(err)
	}
	if _, err := f.restart().ReattachVM(vm, hostURL, 0); err == nil {
		t.Fatal("a service with no witness was adopted")
	}
	if err := os.WriteFile(witness, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	// The witnessed process is adopted (no /proc needed: the witness is the identity).
	m3 := f.restart()
	got, err := m3.ReattachVM(vm, hostURL, 0)
	if err != nil || got.PID != inst.PID || got.State != StateRunning {
		t.Fatalf("reattach = %+v, %v", got, err)
	}
}

// Reattach and boot agree on a failed OOM score: the service is not left
// managed at the wrong score. (Boot kills its own new process; reattach leaves
// the process it did not launch alone and does not adopt it.)
func TestServiceReattachRefusesWhenTheOOMScoreCannotBeSet(t *testing.T) {
	f := newSvcFixture(t)
	inst := f.mustBoot(f.cfg)
	if _, err := f.restart().ReattachVM("service-probe", inst.HostURL, 0); err != nil { // the control: it is adoptable
		t.Fatalf("setup: %v", err)
	}
	m2 := f.restart()
	m2.oomScoreFn = func(int, int) error { return os.ErrPermission }
	if _, err := m2.ReattachVM("service-probe", inst.HostURL, 0); err == nil {
		t.Fatal("adopted a service whose OOM score could not be set")
	}
	if m2.GetVM("service-probe") != nil || !processExists(inst.PID) {
		t.Fatal("a refused reattach tracked or killed the process")
	}
}

// BootVM runs after the controller wrote the record; its image step only
// checks. image_create_failed can therefore never arrive with a record present.
func TestServiceBootNeverCreatesTheImage(t *testing.T) {
	f := newSvcFixture(t)
	_, err := f.mgr.BootVM(f.cfg) // no image: the controller's step was skipped
	if refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("err = %v, want boot_failed", err)
	}
	if _, e := os.Lstat(filepath.Join(f.mgr.vmStateDir("service-probe"), "data.img")); e == nil {
		t.Fatal("BootVM created the image")
	}
	if log, _ := os.ReadFile(f.mkfsLog); len(log) != 0 {
		t.Fatalf("mkfs ran in BootVM: %q", log)
	}
	if f.launches() != 0 || f.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("launched without an image")
	}
	// A wrong-sized image is still the pre-effect disk rule, never created over.
	if err := f.mgr.CreateServiceDataImage(svcConfig("probe", relR1, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.BootVM(svcConfig("probe", relR1, 2)); refusalCode(err) != sc.CodeDiskShrink {
		t.Fatalf("err = %v, want disk_shrink", err)
	}
}

// --- third review (seat 2): nb1 and the late disk rule ---

// An old witness must not stay as permanent doubt: it goes with a clean stop
// and with a proven exit.
func TestServiceWitnessIsDeletedOnStopAndOnProvenExit(t *testing.T) {
	f := newSvcFixture(t)
	witness := filepath.Join(f.mgr.vmStateDir("service-probe"), "process.json")
	f.mustBoot(f.cfg)
	if _, err := os.Stat(witness); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(witness); err == nil {
		t.Fatal("the witness survived a clean stop")
	}
	// A proven exit (the process died on its own; a controller asks).
	cfg := svcConfig("probe", relR1, 1)
	cfg.Service.BootEpoch = 2
	f.mustBoot(cfg)
	f.kill()
	m2 := f.restart()
	if down, err := m2.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("down=%v err=%v", down, err)
	}
	if _, err := os.Stat(witness); err == nil {
		t.Fatal("the witness of a process proven gone was kept")
	}
	// The same answer without it.
	if down, err := m2.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("down=%v err=%v", down, err)
	}
}

// A disk rule violated between admission and the check at boot is the late
// refusal, and after the admission it is boot_failed.
func TestServiceLateDiskRuleIsBootFailed(t *testing.T) {
	f := newSvcFixture(t)
	if err := f.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(f.mgr.vmStateDir("service-probe"), "data.img")
	f.mgr.liveVMsForTest = func() map[string][]int { // read between the admission check and the image check
		_ = os.Truncate(img, 2<<30)
		return map[string][]int{}
	}
	_, err := f.mgr.BootVM(f.cfg)
	if refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("err = %v, want boot_failed (a late disk_shrink)", err)
	}
	if f.launches() != 0 {
		t.Fatal("launched")
	}
}

// "The process is gone" is an explicit precondition of deleting the witness:
// a stop whose kill did not take (a loop that timed out) keeps it.
func TestServiceWitnessIsKeptWhileTheProcessLives(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	witness := filepath.Join(f.mgr.vmStateDir("service-probe"), "process.json")
	f.mgr.clearServiceWitnessIfGone("service-probe") // the launched process is alive
	if _, err := os.Stat(witness); err != nil {
		t.Fatalf("a live process lost its witness: %v", err)
	}
	f.kill()
	f.mgr.clearServiceWitnessIfGone("service-probe")
	if _, err := os.Stat(witness); err == nil {
		t.Fatal("the witness of a gone process was kept")
	}
	// Doubt (a boot id that cannot be read) keeps it too.
	cfg := svcConfig("probe", relR1, 1)
	cfg.Service.BootEpoch = 2
	m2 := f.restart()
	if _, err := bootService(m2, cfg); err != nil {
		t.Fatal(err)
	}
	f.kill()
	m2.bootIDFn = func() (string, error) { return "", os.ErrPermission }
	m2.clearServiceWitnessIfGone("service-probe")
	if _, err := os.Stat(witness); err != nil {
		t.Fatalf("a witness was deleted under doubt: %v", err)
	}
}
