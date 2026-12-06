package vmmanager

// Station S3a of docs/design/service-vm-build-plan-2026-12-06.md: the VM
// manager's service launch path. The failure list these tests cover (written
// first; each test names its items):
//
//	F4   a service launch carries no gateway token, no credential disk, no
//	     choir.* kernel argument, no host service URL and no computer artifact;
//	     checked against an ALLOW-LIST of Firecracker config keys, drives, kernel
//	     arguments, jail files and state files, so anything added later to the
//	     computer path does not leak in silently.
//	F5   a service never launches direct, whatever the host's computer setting.
//	F7   reattach reconstructs exactly the record's config, never reaps or
//	     re-launches a live service, and a missing or corrupt record never
//	     yields computer rules.
//	F-disk  the data image is created blank at the configured size, never
//	     seeded, never resized and never shrunk.
//	N6/N7 the launch record is durable before the tap policy; the policy for a
//	     service is default-nothing in S3a; a service tap is never seeded with a
//	     computer egress ACCEPT at vmctl start.
//
// These prove argument building, file layout, record ordering and the tap
// decision against the manager's recording fakes. They do not prove that a
// jailed Firecracker boots a service image; that is the host run named in the
// change entry.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

const svcSentinelToken = "SENTINEL-GATEWAY-TOKEN-must-never-reach-a-service"

type svcFixture struct {
	t        *testing.T
	mgr      *Manager
	chown    *chownRecorder
	ipt      *fakeIPTables
	ip       *fakeIP
	state    string
	releases string
	mkfsLog  string

	mu      sync.Mutex
	started [][]string     // every launcher invocation's arguments
	oom     [][2]int       // (pid, adj)
	pid     int            // the last stand-in process
	spawn   bool           // false: the launcher leaves the instance with no process
	tokens  map[int]uint64 // the stand-in processes' start times, as /proc/<pid>/stat field 22 would say
	nextTok uint64
	freeB   uint64 // the free bytes the fixture reports
	bootID  string // the kernel boot id the fixture reports

	cfg VMConfig
}

func (f *svcFixture) launches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func writeServiceRelease(t *testing.T, dir, id, name string) {
	t.Helper()
	writeTestRelease(t, dir, id, defaultRelPolicy(time.Hour))
	if name != "" {
		if err := os.WriteFile(filepath.Join(dir, id, "service.json"), []byte(fmt.Sprintf(`{"schema":1,"name":%q}`, name)), 0o444); err != nil {
			t.Fatal(err)
		}
	}
}

func svcConfig(name, image string, diskGiB int) VMConfig {
	l := sc.ServiceLaunch{Name: name, ImageID: image, VCPU: 1, MemMiB: 256, DiskGiB: diskGiB, GuestPort: 8085}
	return VMConfig{
		VMID: "service-" + name,
		Service: &ServiceConfig{
			Name: name, ImageID: image, VCPU: 1, MemMiB: 256, DiskGiB: diskGiB, GuestPort: 8085,
			LaunchDigest: l.Digest(), PlacementEpoch: 3, BootEpoch: 1,
		},
	}
}

func newSvcFixture(t *testing.T) *svcFixture {
	t.Helper()
	state := t.TempDir()
	mgr, rec := jailedManager(t, state)
	f := &svcFixture{t: t, mgr: mgr, chown: rec, state: state, spawn: true}
	f.ipt, f.ip = newFakeIPTables(t), newFakeIP(nil)
	mgr.hostNet = newFakeHostNet(t, f.ipt, f.ip)
	f.releases = filepath.Join(state, "service-releases")
	mgr.cfg.ServiceReleasesDir = f.releases
	mgr.cfg.BootReadyTimeout = 3 * time.Second
	// Computer defaults a service must never inherit.
	mgr.cfg.KernelImagePath = "/sentinel/computer/vmlinux"
	mgr.cfg.InitrdPath = "/sentinel/computer/initrd"
	mgr.cfg.RootfsPath = "/sentinel/computer/rootfs.ext4"
	mgr.cfg.StoreDiskPath = "/sentinel/computer/storedisk.erofs"
	mgr.cfg.KernelParams = "SENTINEL-COMPUTER-KERNEL-PARAMS"
	// A blank-image maker that records how it was called.
	f.mkfsLog = filepath.Join(state, "mkfs.log")
	script := filepath.Join(state, "fake-mkfs")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" >> "+f.mkfsLog+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr.cfg.MkfsExt4Path = script
	f.tokens, f.freeB, f.bootID = map[int]uint64{}, 1<<50, "boot-id-one"
	mgr.procRoot = t.TempDir() // a readable, empty process table; the stand-ins are found by their recorded start time
	f.seams(mgr)
	mgr.guestProbeFn = func(string) guestHealthProbeResult {
		return guestHealthProbeResult{Healthy: true, Status: http.StatusOK}
	}
	mgr.oomScoreFn = func(pid, adj int) error {
		f.mu.Lock()
		f.oom = append(f.oom, [2]int{pid, adj})
		f.mu.Unlock()
		return nil
	}
	mgr.firecrackerStarter = f.starterFor(mgr)
	writeServiceRelease(t, f.releases, relR1, "probe")
	f.cfg = svcConfig("probe", relR1, 1)
	return f
}

func (f *svcFixture) starterFor(mgr *Manager) func(string, []string) error {
	t := f.t
	return func(vmID string, args []string) error {
		f.mu.Lock()
		f.started = append(f.started, append([]string{vmID}, args...))
		f.mu.Unlock()
		inst, ok := mgr.vms[vmID] // the launcher runs under the manager lock
		if !ok || !f.spawn {
			return nil
		}
		// A real child stands in for the jailed Firecracker, so liveness,
		// kill and the exit watch behave as they do for a real one.
		cmd := exec.Command("sleep", "300")
		if err := cmd.Start(); err != nil {
			return err
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
		inst.PID, inst.done = cmd.Process.Pid, done
		f.mu.Lock()
		f.pid = cmd.Process.Pid
		f.nextTok++
		f.tokens[cmd.Process.Pid] = f.nextTok
		f.mu.Unlock()
		return nil
	}
}

// seams gives a manager the fixture's stand-ins for /proc/<pid>/stat and
// statfs: a real child process is "alive" while it exists, with the start
// time the fixture gave it (and a different one if a test says its pid was
// reused).
func (f *svcFixture) seams(m *Manager) {
	m.procStartTicksFn = func(pid int) (uint64, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !processExists(pid) {
			return 0, os.ErrNotExist
		}
		tok, ok := f.tokens[pid]
		if !ok {
			return 0, fmt.Errorf("no start time for pid %d", pid)
		}
		return tok, nil
	}
	m.bootIDFn = func() (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.bootID, nil
	}
	m.freeBytesFn = func(string) (uint64, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.freeB, nil
	}
}

// restart is a controller restart: a second manager over the same state and
// the same kernel (the fake firewall), knowing nothing of the first's memory.
func (f *svcFixture) restart() *Manager {
	f.t.Helper()
	m2, _ := jailedManager(f.t, f.state)
	m2.cfg = f.mgr.cfg
	m2.hostNet = f.mgr.hostNet
	m2.cgroupRoot, m2.procRoot = f.mgr.cgroupRoot, f.mgr.procRoot
	m2.jailerHostErr = nil
	m2.guestProbeFn, m2.oomScoreFn, m2.firecrackerStarter = f.mgr.guestProbeFn, f.mgr.oomScoreFn, f.starterFor(m2)
	f.seams(m2)
	return m2
}

// kill ends the stand-in process of the last launch and waits for it to go.
func (f *svcFixture) kill() {
	f.t.Helper()
	f.mu.Lock()
	pid := f.pid
	f.mu.Unlock()
	proc, err := os.FindProcess(pid)
	if err != nil {
		f.t.Fatal(err)
	}
	_ = proc.Kill()
	for deadline := time.Now().Add(5 * time.Second); processExists(pid); {
		if time.Now().After(deadline) {
			f.t.Fatalf("process %d did not exit", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func refusalCode(err error) string { return sc.CodeOf(err) }

// bootService is what the site controller does: the image step, then the boot.
func bootService(m *Manager, cfg VMConfig) (*VMInstance, error) {
	if err := m.CreateServiceDataImage(cfg); err != nil {
		return nil, err
	}
	return m.BootVM(cfg)
}

func (f *svcFixture) mustBoot(cfg VMConfig) *VMInstance {
	f.t.Helper()
	inst, err := bootService(f.mgr, cfg)
	if err != nil {
		f.t.Fatalf("BootVM(service): %v", err)
	}
	return inst
}

func (f *svcFixture) nothingWritten(vmID string) {
	f.t.Helper()
	for _, name := range []string{"data.img", launchRecordName, "fc-config.json", "epoch"} {
		if _, err := os.Lstat(filepath.Join(f.mgr.vmStateDir(vmID), name)); err == nil {
			f.t.Fatalf("a refused launch left %s in the state directory", name)
		}
	}
	if _, err := os.Lstat(f.mgr.jailDir(vmID)); err == nil {
		f.t.Fatal("a refused launch left a jail")
	}
	if n := f.launches(); n != 0 {
		f.t.Fatalf("a refused launch started a process (%d launches)", n)
	}
	if f.ip.has(tapNameForVMID(vmID)) {
		f.t.Fatal("a refused launch created a tap")
	}
}

// --- the contract's own shape ---------------------------------------------

// A computer's JSON is byte for byte what it was: the new fields are omitted.
func TestComputerRecordsCarryNoServiceFields(t *testing.T) {
	data, err := json.Marshal(launchRecord{Release: "r", Epoch: 2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "kind") || strings.Contains(string(data), "service") {
		t.Fatalf("a computer launch record gained fields: %s", data)
	}
	data, _ = json.Marshal(VMConfig{VMID: "vm-a"})
	if strings.Contains(strings.ToLower(string(data)), "service") {
		t.Fatalf("a computer VMConfig gained a field: %s", data)
	}
}

// --- F4: every blank is an error, not a default -----------------------------

func TestServiceRefusesComputerFields(t *testing.T) {
	f := newSvcFixture(t)
	mutations := map[string]func(c *VMConfig){
		"token":         func(c *VMConfig) { c.GatewayToken = svcSentinelToken },
		"envelope":      func(c *VMConfig) { c.ComputerCredentialEnvelope = "env" },
		"new computer":  func(c *VMConfig) { c.NewComputer = true },
		"computer kind": func(c *VMConfig) { c.ComputerKind = "interactive" },
		"owner":         func(c *VMConfig) { c.OwnerID = "owner-1" },
		"desktop":       func(c *VMConfig) { c.DesktopID = "d" },
		"computer id":   func(c *VMConfig) { c.ComputerID = "c" },
		"realization":   func(c *VMConfig) { c.RealizationID = "r" },
		"kernel path":   func(c *VMConfig) { c.KernelImagePath = "/x/vmlinux" },
		"initrd path":   func(c *VMConfig) { c.InitrdPath = "/x/initrd" },
		"rootfs path":   func(c *VMConfig) { c.RootfsPath = "/x/rootfs" },
		"store disk":    func(c *VMConfig) { c.StoreDiskPath = "/x/store" },
		"base disk":     func(c *VMConfig) { c.BaseDiskPath = "/x/base" },
		"tool disks":    func(c *VMConfig) { c.ToolDisks = []ToolDisk{{Name: "t", Path: "/x/t"}} },
		"kernel params": func(c *VMConfig) { c.KernelParams = "choir.gateway_url=http://x" },
		"release":       func(c *VMConfig) { c.GuestRelease = relR1 },
		"persist dir":   func(c *VMConfig) { c.PersistentDir = "/x/persist" },
		"maintenance":   func(c *VMConfig) { c.MaintenanceHold = true },
		"replay only":   func(c *VMConfig) { c.RecoveryReplayOnly = true },
		"warmness":      func(c *VMConfig) { c.WarmnessClass = "test" },
		"vsock":         func(c *VMConfig) { c.VsockPort = 5 },
		"boot kind":     func(c *VMConfig) { c.BootKind = "refresh" },
		"foreign epoch": func(c *VMConfig) { c.Epoch = 9 },
		"other cpus":    func(c *VMConfig) { c.MachineCPUCount = 8 },
		"other memory":  func(c *VMConfig) { c.MachineMemSizeMib = 4096 },
		"other port":    func(c *VMConfig) { c.GuestPort = 9999 },
		"hook":          func(c *VMConfig) { c.OfflineMaintenance = func(string) error { return nil } },
		"credential disk": func(c *VMConfig) {
			c.credentialDiskPath = "/x/credential.img"
		},
	}
	names := make([]string, 0, len(mutations))
	for n := range mutations {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		cfg := svcConfig("probe", relR1, 1)
		mutations[n](&cfg)
		_, err := f.mgr.BootVM(cfg)
		if refusalCode(err) != sc.CodeInvalidLaunch {
			t.Errorf("%s: err = %v, want invalid_launch", n, err)
		}
		f.nothingWritten("service-probe")
	}
	// Derived fields are accepted only when they equal what the service names
	// (a tracked instance's config goes back through here on a recover).
	cfg := svcConfig("probe", relR1, 1)
	cfg.Epoch, cfg.GuestPort, cfg.MachineCPUCount, cfg.MachineMemSizeMib = 1, 8085, 1, 256
	if _, err := bootService(f.mgr, cfg); err != nil {
		t.Fatalf("a config carrying only derived-equal fields was refused: %v", err)
	}
}

// Both kind witnesses: the VM id and the Service field. Either says service.
func TestServiceKindWitnesses(t *testing.T) {
	f := newSvcFixture(t)
	// A service VM id with no Service: never launched as a computer.
	_, err := f.mgr.BootVM(VMConfig{VMID: "service-probe", GuestPort: 8085})
	if refusalCode(err) != sc.CodeWrongKind {
		t.Fatalf("service id without Service: %v, want wrong_kind", err)
	}
	f.nothingWritten("service-probe")
	// A Service on another VM id.
	cfg := svcConfig("probe", relR1, 1)
	cfg.VMID = "vm-0123abcd"
	_, err = f.mgr.BootVM(cfg)
	if refusalCode(err) != sc.CodePrincipalVMMismatch {
		t.Fatalf("service on a computer VM id: %v, want principal_vm_mismatch", err)
	}
	f.nothingWritten("vm-0123abcd")
	// Another service's name in the VM id.
	cfg = svcConfig("probe", relR1, 1)
	cfg.VMID = "service-other"
	if _, err = f.mgr.BootVM(cfg); refusalCode(err) != sc.CodePrincipalVMMismatch {
		t.Fatalf("service on another service's VM id: %v", err)
	}
	// Digest not of the fields, bad bounds, epochs.
	for name, mut := range map[string]func(s *ServiceConfig){
		"digest":      func(s *ServiceConfig) { s.LaunchDigest = strings.Repeat("0", 64) },
		"bad image":   func(s *ServiceConfig) { s.ImageID = "../../etc/passwd" },
		"reach":       func(s *ServiceConfig) { s.Reach = sc.ServiceReach{DNS: true} },
		"epoch":       func(s *ServiceConfig) { s.PlacementEpoch = 0 },
		"boot epoch":  func(s *ServiceConfig) { s.BootEpoch = 0 },
		"disk bounds": func(s *ServiceConfig) { s.DiskGiB = 0 },
	} {
		c := svcConfig("probe", relR1, 1)
		mut(c.Service)
		_, err := f.mgr.BootVM(c)
		if err == nil || refusalCode(err) == "" {
			t.Errorf("%s: err = %v, want a typed refusal", name, err)
		}
		f.nothingWritten("service-probe")
	}
}

// --- the image is resolved by the manager, from the id ----------------------

func TestServiceImageResolution(t *testing.T) {
	f := newSvcFixture(t)
	other := "44444444444444444444444444444444"

	// Not in the service release directory at all.
	cfg := svcConfig("probe", other, 1)
	if _, err := f.mgr.BootVM(cfg); refusalCode(err) != sc.CodeReleaseMissing {
		t.Fatalf("missing image: %v, want release_missing", err)
	}
	f.nothingWritten("service-probe")

	// Present only in the COMPUTER release directory: still missing.
	f.mgr.cfg.GuestReleasesDir = filepath.Join(f.state, "guest-releases")
	writeTestRelease(t, f.mgr.cfg.GuestReleasesDir, other, defaultRelPolicy(time.Hour))
	if _, err := f.mgr.BootVM(cfg); refusalCode(err) != sc.CodeReleaseMissing {
		t.Fatalf("a computer release was taken as a service image: %v", err)
	}

	// A computer image in the service directory: no service.json.
	writeServiceRelease(t, f.releases, other, "")
	if _, err := f.mgr.BootVM(cfg); refusalCode(err) != sc.CodeImageNotAService {
		t.Fatalf("image without service.json: %v, want image_not_a_service", err)
	}
	// service.json naming another service.
	writeServiceRelease(t, f.releases, other, "different")
	if _, err := f.mgr.BootVM(cfg); refusalCode(err) != sc.CodeImageNameMismatch {
		t.Fatalf("image of another name: %v, want image_name_mismatch", err)
	}
	// A layered release is not a service image.
	writeServiceRelease(t, f.releases, other, "probe")
	if err := os.WriteFile(filepath.Join(f.releases, other, "layers.json"), []byte(`{}`), 0o444); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.BootVM(cfg); err == nil {
		t.Fatal("a layered release launched as a service")
	}
	_ = os.Remove(filepath.Join(f.releases, other, "layers.json"))
	// An image whose own kernel parameters set launch-owned arguments.
	for _, bad := range []string{"choir.gateway_url=http://x", "vm_id=service-evil", "epoch=9", "guest_port=1", "ip=1.2.3.4::5.6.7.8:255.255.255.252::eth0:off"} {
		if err := os.Remove(filepath.Join(f.releases, other, "kernel-params")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.releases, other, "kernel-params"), []byte("root=fstab "+bad+"\n"), 0o444); err != nil {
			t.Fatal(err)
		}
		if _, err := f.mgr.BootVM(cfg); refusalCode(err) != sc.CodeImageNotAService {
			t.Fatalf("kernel-params %q: %v, want image_not_a_service", bad, err)
		}
	}
	f.nothingWritten("service-probe")
}

// --- the data image -----------------------------------------------------------

func TestServiceDataImage(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	dataImg := filepath.Join(f.mgr.vmStateDir("service-probe"), "data.img")
	info, err := os.Stat(dataImg)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 1<<30 {
		t.Fatalf("data image size = %d, want 1 GiB", info.Size())
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("data image mode %v is not owner-only", info.Mode().Perm())
	}
	log, _ := os.ReadFile(f.mkfsLog)
	if strings.Contains(string(log), " -d") || strings.Contains(string(log), "-d ") {
		t.Fatalf("the blank image was seeded from a directory: %q", log)
	}
	if strings.Count(string(log), "\n") != 1 {
		t.Fatalf("mkfs ran %d times", strings.Count(string(log), "\n"))
	}
	// A service never seeds a checkout, whatever the manager's seed setting.
	if _, err := os.Stat(filepath.Join(f.state, "service-probe", "persist")); err == nil {
		t.Fatal("a service state directory has a persist directory")
	}

	// A second boot of the existing image: untouched (same inode, no mkfs).
	before, _ := inodeKey(dataImg)
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg
	svc := *cfg.Service
	svc.BootEpoch = 2
	cfg.Service = &svc
	f.mustBoot(cfg)
	after, _ := inodeKey(dataImg)
	if before != after {
		t.Fatal("an existing data image was replaced")
	}
	log2, _ := os.ReadFile(f.mkfsLog)
	if string(log2) != string(log) {
		t.Fatal("mkfs ran against an existing data image")
	}
	if info2, _ := os.Stat(dataImg); info2.Size() != 1<<30 {
		t.Fatal("an existing data image changed size")
	}

	// One rule (contract revision 6): the size must EQUAL the launch's; both directions are disk_shrink.
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	launched := f.launches()
	smaller := svcConfig("probe", relR1, 1)
	smaller.Service.DiskGiB = 1
	// 1 is the minimum: shrink is exercised by growing the file first.
	if err := os.Truncate(dataImg, 2<<30); err != nil {
		t.Fatal(err)
	}
	smaller.Service.BootEpoch = 3
	if _, err := f.mgr.BootVM(smaller); refusalCode(err) != sc.CodeDiskShrink {
		t.Fatalf("shrink: %v, want disk_shrink", err)
	}
	if err := os.Truncate(dataImg, 1<<30); err != nil {
		t.Fatal(err)
	}
	bigger := svcConfig("probe", relR1, 2)
	bigger.Service.BootEpoch = 3
	if _, err := f.mgr.BootVM(bigger); refusalCode(err) != sc.CodeDiskShrink {
		t.Fatalf("grow: %v, want disk_shrink (its size would change)", err)
	}
	if f.launches() != launched {
		t.Fatal("a refused size change started a process")
	}
	if info3, _ := os.Stat(dataImg); info3.Size() != 1<<30 {
		t.Fatal("a refused size change touched the image")
	}
}

// --- F5: always under the jailer ---------------------------------------------

func TestServiceNeverLaunchesDirect(t *testing.T) {
	cases := map[string]func(f *svcFixture){
		"jailer disabled": func(f *svcFixture) { f.mgr.cfg.Jailer.Enabled = false },
		"host unprepared": func(f *svcFixture) { f.mgr.jailerHostErr = errors.New("iptables missing") },
		"slice missing":   func(f *svcFixture) { f.mgr.cgroupRoot = t.TempDir() },
		"no cgroup parent": func(f *svcFixture) {
			f.mgr.cfg.Jailer.CgroupParent = ""
		},
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSvcFixture(t)
			mut(f)
			_, err := f.mgr.BootVM(f.cfg)
			if refusalCode(err) != sc.CodeJailerRequired {
				t.Fatalf("err = %v, want jailer_required", err)
			}
			f.nothingWritten("service-probe")
		})
	}
}

// The host's computer selector (VMCTL_JAILER_ONLY) neither admits nor excludes
// a service: it is always jailed, and never has to join a computer class.
func TestServiceJailedWhateverTheComputerSelector(t *testing.T) {
	for _, only := range [][]string{nil, {"some-computer"}, {"class:test"}, {"service-probe"}} {
		f := newSvcFixture(t)
		f.mgr.cfg.Jailer.Only = only
		f.mustBoot(f.cfg)
		f.mu.Lock()
		args := f.started[0]
		f.mu.Unlock()
		if !containsArg(args, "--new-pid-ns") || !containsArg(args, "--exec-file") {
			t.Fatalf("only=%v: launcher args are not the jailer's: %v", only, args)
		}
		receipt := f.mgr.loadConfinement("service-probe")
		if receipt == nil || receipt.Mode != ConfinementJailer || !receipt.jailed() {
			t.Fatalf("only=%v: confinement receipt = %+v", only, receipt)
		}
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// --- F4: the allow-lists --------------------------------------------------------

// Everything a service launch may put in the Firecracker config, the boot
// arguments, the jail and the state directory. A new entry must be argued
// into these lists; it cannot arrive by being added to the computer path.
var (
	serviceFCConfigKeys = []string{"boot-source", "drives", "machine-config", "network-interfaces"}
	serviceBootSource   = []string{"boot_args", "initrd_path", "kernel_image_path"}
	serviceDriveIDs     = []string{"data", "store"}
	serviceBootArgKeys  = []string{
		"console", "reboot", "panic", "i8042.noaux", "i8042.nomux", "i8042.nopnp", "i8042.dumbkbd",
		"guest_port", "vm_id", "epoch", "ip",
	}
	serviceJailFiles = []string{"data.img", "fc-config.json", "initrd", "store.img", "vmlinux"}
	// State directory entries a service launch (and its boot receipts) may
	// leave. credential.img, persist/ and a gateway token are not here.
	serviceStateFiles = []string{
		"boot-timeline.json", "confinement.json", "data.img", "epoch", "fc-config.json", "firecracker.pid", "guest-release.json", "process.json", "vmm-build.json", "vmm-uid",
	}
)

func svcSortedKeys(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestServiceLaunchAllowList(t *testing.T) {
	f := newSvcFixture(t)
	// Plant every computer-side input a leak could come from.
	persist := filepath.Join(f.state, "service-probe", "persist")
	if err := os.MkdirAll(persist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(persist, "gateway-token"), []byte(svcSentinelToken), 0o600); err != nil {
		t.Fatal(err)
	}
	f.mgr.cfg.HibernateMode = HibernateModeSnapshot // a computer's launch would take the API socket
	f.mustBoot(f.cfg)

	raw, err := os.ReadFile(filepath.Join(f.mgr.jailRoot("service-probe"), jailConfigName))
	if err != nil {
		t.Fatal(err)
	}
	var fc map[string]interface{}
	if err := json.Unmarshal(raw, &fc); err != nil {
		t.Fatal(err)
	}
	if got := svcSortedKeys(fc); !reflect.DeepEqual(got, serviceFCConfigKeys) {
		t.Fatalf("firecracker config keys = %v, want exactly %v", got, serviceFCConfigKeys)
	}
	boot := fc["boot-source"].(map[string]interface{})
	if got := svcSortedKeys(boot); !reflect.DeepEqual(got, serviceBootSource) {
		t.Fatalf("boot-source keys = %v, want %v", got, serviceBootSource)
	}
	if boot["kernel_image_path"] != "/vmlinux" || boot["initrd_path"] != "/initrd" {
		t.Fatalf("boot-source paths = %v (they are the jail's)", boot)
	}
	var driveIDs []string
	drives := fc["drives"].([]interface{})
	for _, d := range drives {
		dm := d.(map[string]interface{})
		driveIDs = append(driveIDs, dm["drive_id"].(string))
		if dm["drive_id"] == "store" && dm["is_read_only"] != true {
			t.Fatal("the store disk is writable")
		}
		if _, ok := dm["rate_limiter"]; ok {
			t.Fatalf("unexpected drive key: %v", dm)
		}
	}
	sort.Strings(driveIDs)
	if !reflect.DeepEqual(driveIDs, serviceDriveIDs) || len(drives) != 2 {
		t.Fatalf("drives = %v, want exactly %v", driveIDs, serviceDriveIDs)
	}
	if first := drives[0].(map[string]interface{})["drive_id"]; first != "store" {
		t.Fatalf("first drive = %v; the data volume must be the second virtio-blk", first)
	}
	if nets := fc["network-interfaces"].([]interface{}); len(nets) != 1 {
		t.Fatalf("network interfaces = %v", nets)
	}

	// The kernel command line: the release's params, then exactly the allowed
	// launch arguments, each once.
	bootArgs := boot["boot_args"].(string)
	rel, err := f.mgr.releaseByIDIn(f.releases, relR1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(bootArgs, rel.KernelParams+" ") {
		t.Fatalf("boot args %q do not start with the release's kernel-params %q", bootArgs, rel.KernelParams)
	}
	allowed := map[string]bool{}
	for _, k := range serviceBootArgKeys {
		allowed[k] = true
	}
	for _, tok := range strings.Fields(strings.TrimPrefix(bootArgs, rel.KernelParams+" ")) {
		key := strings.SplitN(tok, "=", 2)[0]
		if !allowed[key] {
			t.Errorf("boot argument %q is not on the service allow-list", tok)
		}
		delete(allowed, key)
	}
	if len(allowed) != 0 {
		t.Errorf("boot arguments missing from the command line: %v", allowed)
	}
	guestIP, hostIP := f.mgr.guestAndHostIP(f.hostPortOf(t))
	for _, want := range []string{"console=ttyS0,115200", "reboot=k", "panic=1", "guest_port=8085", "vm_id=service-probe", "epoch=1",
		fmt.Sprintf("ip=%s::%s:255.255.255.252::eth0:off", guestIP, hostIP)} {
		if !containsArg(strings.Fields(bootArgs), want) {
			t.Errorf("boot args lack %q: %s", want, bootArgs)
		}
	}

	// The jail holds exactly the allowed files (the jailer adds its own at run
	// time; nothing of vmctl's reaches it).
	if got := dirNames(t, f.mgr.jailRoot("service-probe")); !reflect.DeepEqual(got, serviceJailFiles) {
		t.Fatalf("jail root = %v, want exactly %v", got, serviceJailFiles)
	}
	// The state directory holds nothing of a computer's.
	for _, name := range dirNames(t, f.mgr.vmStateDir("service-probe")) {
		if name == "persist" {
			continue // planted above; asserted unread below
		}
		if !containsString(serviceStateFiles, name) {
			t.Errorf("state directory entry %q is not on the service allow-list", name)
		}
	}

	// No secret, host URL or computer path anywhere a launch wrote or passed.
	f.mu.Lock()
	args := strings.Join(f.started[0], "\n")
	f.mu.Unlock()
	if containsArg(strings.Split(args, "\n"), "--api-sock") || !containsArg(strings.Split(args, "\n"), "--no-api") {
		t.Fatalf("service launched with an API socket: %s", args)
	}
	corpus := args + "\n" + string(raw)
	for _, name := range []string{"guest-release.json", "fc-config.json", "confinement.json"} {
		data, err := os.ReadFile(filepath.Join(f.mgr.vmStateDir("service-probe"), name))
		if err != nil {
			t.Fatal(err)
		}
		corpus += "\n" + string(data)
	}
	for _, banned := range []string{svcSentinelToken, "choir.", "gateway", "credential", "SENTINEL-COMPUTER", "/sentinel/computer", "persistent=", ":8084", ":8083", ":8087", ":8086", ":8082"} {
		if strings.Contains(corpus, banned) {
			t.Errorf("a service launch carries %q", banned)
		}
	}
	// The token file planted in the state directory was neither read nor
	// copied into the jail.
	filepath.Walk(f.mgr.jailDir("service-probe"), func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() && info.Size() < 1<<16 {
			if data, _ := os.ReadFile(p); strings.Contains(string(data), svcSentinelToken) {
				t.Errorf("the gateway token reached %s", p)
			}
		}
		return nil
	})
}

func (f *svcFixture) hostPortOf(t *testing.T) int {
	t.Helper()
	inst := f.mgr.GetVM("service-probe")
	if inst == nil {
		t.Fatal("service not tracked")
	}
	port, ok := f.mgr.hostPortFromHostURL(inst.HostURL)
	if !ok {
		t.Fatalf("no host port in %q", inst.HostURL)
	}
	return port
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// The jailer's own command line: the real launch flags of the U1F fact.
func TestServiceJailerArguments(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	f.mu.Lock()
	args := f.started[0]
	f.mu.Unlock()
	if args[0] != "service-probe" || argAfter(args, "--id") != "service-probe" {
		t.Fatalf("jailer id: %v", args)
	}
	for _, flag := range []string{"--new-pid-ns", "--uid", "--gid", "--chroot-base-dir", "--exec-file", "--cgroup-version", "--parent-cgroup"} {
		if !containsArg(args, flag) {
			t.Errorf("jailer args lack %s: %v", flag, args)
		}
	}
	if argAfter(args, "--cgroup-version") != "2" {
		t.Errorf("cgroup version = %q", argAfter(args, "--cgroup-version"))
	}
	uid := argAfter(args, "--uid")
	if uid == "" || uid != argAfter(args, "--gid") {
		t.Errorf("uid %q gid %q", uid, argAfter(args, "--gid"))
	}
	if !strings.Contains(strings.Join(args, " "), "memory.high=") || !strings.Contains(strings.Join(args, " "), "memory.swap.max=0") {
		t.Errorf("the memory backstops are missing: %v", args)
	}
	sep := -1
	for i, a := range args {
		if a == "--" {
			sep = i
		}
	}
	if sep < 0 || !reflect.DeepEqual(args[sep+1:], []string{"--no-api", "--enable-pci", "--config-file", "/fc-config.json"}) {
		t.Errorf("firecracker args = %v", args[sep+1:])
	}
}

// --- N6: the record is durable before the tap policy; the policy is nothing ---

func TestServiceRecordPrecedesTheTap(t *testing.T) {
	f := newSvcFixture(t)
	tap := tapNameForVMID("service-probe")
	var seen []string
	orig := f.mgr.hostNet.ip
	f.mgr.hostNet.ip = func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		// Only what builds or changes the tap: a stale-tap look or delete
		// before the launch is cleanup, not policy.
		if strings.Contains(joined, tap) && (strings.HasPrefix(joined, "tuntap add") || strings.HasPrefix(joined, "addr add") || strings.HasPrefix(joined, "link set")) {
			rec, err := f.mgr.readLaunchRecordRaw("service-probe")
			switch {
			case err != nil:
				seen = append(seen, "NO RECORD at: "+joined)
			case rec.Kind != RecordKindService || rec.Service == nil:
				seen = append(seen, "record without the kind at: "+joined)
			}
		}
		return orig(args...)
	}
	f.mustBoot(f.cfg)
	if len(seen) != 0 {
		t.Fatalf("the tap was touched before a service record existed: %v", seen)
	}
	rec, err := f.mgr.readLaunchRecordRaw("service-probe")
	if err != nil {
		t.Fatal(err)
	}
	want := f.cfg.Service.Record()
	if rec.Kind != RecordKindService || rec.Service == nil || !reflect.DeepEqual(*rec.Service, want) || rec.Epoch != want.BootEpoch {
		t.Fatalf("record = %+v, want kind service carrying %+v", rec, want)
	}
	if rec.Release != "" || rec.ImageTarget != "" {
		t.Fatalf("a service record names a computer release or image link: %+v", rec)
	}
	if err := rec.Service.Validate("service-probe"); err != nil {
		t.Fatalf("the written record does not validate: %v", err)
	}
}

func TestServiceTapPolicyInstallsNothingPermissive(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	tap := tapNameForVMID("service-probe")
	if !f.ip.has(tap) {
		t.Fatal("the service has no tap")
	}
	for _, table := range []string{"filter", "nat"} {
		for chain := range f.ipt.tables[table].chains {
			for _, rule := range f.ipt.rules(table, chain) {
				if strings.Contains(rule, tap) || strings.Contains(rule, "go-choir-vm-"+tap) {
					t.Errorf("S3a installed a rule for the service tap in %s/%s: %s (the per-tap chain is S3b)", table, chain, rule)
				}
			}
		}
	}
	// And nothing is reachable: no verdict ACCEPTs a packet from the guest.
	guestIP, _ := f.mgr.guestAndHostIP(f.hostPortOf(t))
	if v := f.ipt.verdict("FORWARD", fakePacket{in: tap, src: guestIP, dst: "93.184.216.34", proto: "tcp", dport: "443"}); v == "ACCEPT" {
		t.Fatalf("a service packet to a public address is %s", v)
	}
	if v := f.ipt.verdict("FORWARD", fakePacket{in: tap, src: guestIP, dst: "10.201.0.2", proto: "tcp", dport: "8085"}); v == "ACCEPT" {
		t.Fatalf("a service packet to another guest is %s", v)
	}
	// Stop removes the tap.
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if f.ip.has(tap) {
		t.Fatal("the tap survived a stop")
	}
}

// A service with no valid record never gets a computer's tap rules at launch.
func TestServiceNetworkRefusedWithoutRecord(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	for name, setup := range map[string]func(){
		"missing": func() {},
		"corrupt": func() {
			_ = os.MkdirAll(f.mgr.vmStateDir(vm), 0o755)
			_ = os.WriteFile(f.mgr.launchRecordPath(vm), []byte("{not json"), 0o644)
		},
		"computer record": func() {
			_ = os.MkdirAll(f.mgr.vmStateDir(vm), 0o755)
			_ = f.mgr.storeLaunchRecord(vm, launchRecord{Epoch: 1})
		},
		"invalid service": func() {
			_ = os.MkdirAll(f.mgr.vmStateDir(vm), 0o755)
			bad := f.cfg.Service.Record()
			bad.LaunchDigest = strings.Repeat("a", 64)
			_ = f.mgr.storeLaunchRecord(vm, launchRecord{Kind: RecordKindService, Service: &bad, Epoch: 1})
		},
	} {
		_ = os.RemoveAll(f.mgr.vmStateDir(vm))
		setup()
		if err := f.mgr.prepareServiceNetwork(vm, 9100, 900001); err == nil {
			t.Errorf("%s: a service network was prepared without a valid record", name)
		}
		if f.ip.has(tapNameForVMID(vm)) {
			t.Errorf("%s: a tap was created", name)
		}
	}
	// The computer entry points refuse a service outright.
	if err := f.mgr.prepareVMNetwork(vm, 9100, 8085, -1); err == nil {
		t.Fatal("prepareVMNetwork installed computer rules for a service")
	}
}

// --- the single kind decision ----------------------------------------------------

func TestTapPolicyDecision(t *testing.T) {
	f := newSvcFixture(t)
	m := f.mgr
	rec := f.cfg.Service.Record()
	write := func(vm string, r launchRecord) {
		if err := m.storeLaunchRecord(vm, r); err != nil {
			t.Fatal(err)
		}
	}
	corrupt := func(vm string) {
		_ = os.MkdirAll(m.vmStateDir(vm), 0o755)
		if err := os.WriteFile(m.launchRecordPath(vm), []byte("{{"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1})
	write("vm-record-says-service", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}) // inconsistent
	write("service-name-no-kind", launchRecord{Epoch: 1})                                           // inconsistent
	_ = os.MkdirAll(m.vmStateDir("service-no-record"), 0o755)
	corrupt("service-corrupt")
	write("vm-0123abcd", launchRecord{Epoch: 1})
	_ = os.MkdirAll(m.vmStateDir("vm-no-record"), 0o755)
	corrupt("vm-corrupt-record") // a computer's record was never required; unchanged

	want := map[string]tapPolicy{
		"service-probe":          tapPolicyServiceNothing,
		"vm-record-says-service": tapPolicyServiceNothing, // either witness: the stricter wins
		"service-name-no-kind":   tapPolicyServiceNothing,
		"service-no-record":      tapPolicyServiceNothing, // a MISSING record never yields computer egress
		"service-corrupt":        tapPolicyServiceNothing, // nor a corrupt one
		"service-absent-dir":     tapPolicyServiceNothing,
		"vm-0123abcd":            tapPolicyComputer,
		"vm-no-record":           tapPolicyComputer,
		"vm-corrupt-record":      tapPolicyComputer,
	}
	for vm, w := range want {
		if got := m.tapPolicyFor(vm); got != w {
			t.Errorf("tapPolicyFor(%s) = %v, want %v", vm, got, w)
		}
	}
	// Only a record that validates against its directory is "valid".
	if _, ok := m.serviceRecordFor("service-probe"); !ok {
		t.Error("a valid record was not accepted")
	}
	for _, vm := range []string{"vm-record-says-service", "service-name-no-kind", "service-no-record", "service-corrupt", "service-absent-dir"} {
		if _, ok := m.serviceRecordFor(vm); ok {
			t.Errorf("serviceRecordFor(%s) accepted an invalid record", vm)
		}
	}
}

// Reattach (and every rebuild through reconcileTapIsolation) installs the
// service policy, which is nothing; a service with no record gets nothing.
func TestReconcileTapIsolationOfAService(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	before := f.ipt.dump()
	hostURL := f.mgr.GetVM("service-probe").HostURL
	f.mgr.reconcileTapIsolation("service-probe", hostURL)
	if after := f.ipt.dump(); after != before {
		t.Fatalf("reconcileTapIsolation changed the rules of a service tap:\n%s\n---\n%s", before, after)
	}
	// Record gone: still nothing, never the computer's rules.
	if err := os.Remove(f.mgr.launchRecordPath("service-probe")); err != nil {
		t.Fatal(err)
	}
	f.mgr.reconcileTapIsolation("service-probe", hostURL)
	if after := f.ipt.dump(); after != before {
		t.Fatalf("a service with no record got rules:\n%s", after)
	}
	// A computer is unchanged: its tap gets the rules.
	f.mgr.reconcileTapIsolation("vm-0123abcd", hostURL)
	if !strings.Contains(f.ipt.dump(), tapNameForVMID("vm-0123abcd")) {
		t.Fatal("the computer path no longer installs its tap rules")
	}
}

// N7: vmctl's start seeds an egress ACCEPT for every live tap; never a service's.
func TestServiceTapNeverSeededAtStart(t *testing.T) {
	f := newSvcFixture(t)
	m := f.mgr
	rec := f.cfg.Service.Record()
	if err := m.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.vmStateDir("service-orphan"), 0o755); err != nil { // no record at all
		t.Fatal(err)
	}
	if err := m.storeLaunchRecord("vm-0123abcd", launchRecord{Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	svcTap, orphanTap, compTap := tapNameForVMID("service-probe"), tapNameForVMID("service-orphan"), tapNameForVMID("vm-0123abcd")
	f.ip.links[svcTap], f.ip.links[orphanTap], f.ip.links[compTap] = "10.200.7.1/30", "10.200.8.1/30", "10.200.9.1/30"

	m.hostNet.seedSkip = m.serviceTapNames()
	m.hostNet.reconcileAtStart()
	dump := f.ipt.dump()
	if strings.Contains(dump, svcTap) || strings.Contains(dump, orphanTap) {
		t.Fatalf("reconcileAtStart seeded a service tap:\n%s", dump)
	}
	if !strings.Contains(dump, compTap) {
		t.Fatalf("reconcileAtStart no longer seeds a computer tap:\n%s", dump)
	}
	// Start wires it: the real Start path computes the skip set itself.
	f2 := newSvcFixture(t)
	if err := f2.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	f2.ip.links[svcTap] = "10.200.7.1/30"
	f2.mgr.Start()
	t.Cleanup(f2.mgr.StopHealthChecks)
	if strings.Contains(f2.ipt.dump(), svcTap) {
		t.Fatalf("Manager.Start seeded a service tap:\n%s", f2.ipt.dump())
	}
}

// --- F7: reattach ---------------------------------------------------------------

func TestReattachServiceConfigIsTheRecords(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	cfg, err := f.mgr.reattachServiceConfig("service-probe", 0, VMConfig{})
	if err != nil {
		t.Fatal(err)
	}
	want := *f.cfg.Service
	if cfg.Service == nil || !reflect.DeepEqual(*cfg.Service, want) {
		t.Fatalf("reattach config service = %+v, want exactly the catalog's %+v", cfg.Service, want)
	}
	if cfg.VMID != "service-probe" || cfg.Epoch != 1 || cfg.GuestPort != 8085 || cfg.MachineCPUCount != 1 || cfg.MachineMemSizeMib != 256 {
		t.Fatalf("reattach config = %+v", cfg)
	}
	// Derived fields only: nothing of the computer's defaults.
	probe := cfg
	probe.Service = nil
	probe.VMID = ""
	probe.Epoch, probe.GuestPort, probe.MachineCPUCount, probe.MachineMemSizeMib = 0, 0, 0, 0
	if !reflect.ValueOf(probe).IsZero() {
		t.Fatalf("reattach config carries computer fields: %+v", probe)
	}
	if _, err := checkServiceVMConfig(cfg); err != nil {
		t.Fatalf("the reattach config does not pass launch validation: %v", err)
	}

	// A stale epoch, overrides, a missing, corrupt or inconsistent record: refused.
	if _, err := f.mgr.reattachServiceConfig("service-probe", 7, VMConfig{}); refusalCode(err) != sc.CodeStaleEpoch {
		t.Errorf("wrong epoch: %v", err)
	}
	if _, err := f.mgr.reattachServiceConfig("service-probe", 0, VMConfig{StoreDiskPath: "/x"}); refusalCode(err) != sc.CodeInvalidLaunch {
		t.Errorf("overrides: %v", err)
	}
	if err := os.WriteFile(f.mgr.launchRecordPath("service-probe"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.reattachServiceConfig("service-probe", 0, VMConfig{}); refusalCode(err) != sc.CodeInvalidLaunch {
		t.Errorf("corrupt record: %v", err)
	}
	if err := os.Remove(f.mgr.launchRecordPath("service-probe")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.reattachServiceConfig("service-probe", 0, VMConfig{}); refusalCode(err) != sc.CodeInvalidLaunch {
		t.Errorf("missing record: %v", err)
	}
	bad := f.cfg.Service.Record()
	bad.Name = "other"
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &bad, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.reattachServiceConfig("service-probe", 0, VMConfig{}); err == nil {
		t.Error("a record naming another service was accepted")
	}
	good := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &good, Epoch: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.reattachServiceConfig("service-probe", 0, VMConfig{}); err == nil {
		t.Error("a record whose epoch is not its boot epoch was accepted")
	}
}

// A live service is adopted after a controller restart: same process, no
// kill, no relaunch, the record's config, the nothing policy. Linux only (the
// identity check reads /proc).
func TestReattachLiveService(t *testing.T) {
	if _, err := os.Stat("/proc/self/cmdline"); err != nil {
		t.Skip("needs /proc")
	}
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	vm := "service-probe"
	// A process that identifies as this VM's Firecracker.
	script := filepath.Join(t.TempDir(), "firecracker")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", script, "--id", vm)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for deadline := time.Now().Add(5 * time.Second); !firecrackerCmdlineMatchesVM(cmd.Process.Pid, vm); {
		if time.Now().After(deadline) {
			t.Fatal("fake firecracker never exec'd")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := f.mgr.savePID(vm, cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	// A new manager over the same state, as after a controller restart.
	m2, _ := jailedManager(t, f.state)
	ipt2, ip2 := newFakeIPTables(t), newFakeIP(nil)
	m2.hostNet = newFakeHostNet(t, ipt2, ip2)
	m2.cfg.ServiceReleasesDir = f.releases
	m2.cfg.HealthCheckTimeout = time.Second
	m2.oomScoreFn = f.mgr.oomScoreFn
	// The launch's own witness names the stand-in launcher process; this test
	// swaps in a fake Firecracker, so it is witnessed as the launch would have
	// (real start time and boot id from /proc).
	if err := m2.writeServiceWitness(vm, cmd.Process.Pid); err != nil {
		t.Fatalf("witness: %v", err)
	}
	m2.guestProbeFn = f.mgr.guestProbeFn
	hostURL := f.mgr.GetVM(vm).HostURL // the guest's own address, so the tap policy is derived
	inst, err := m2.ReattachVM(vm, hostURL, 0)
	if err != nil {
		t.Fatalf("ReattachVM: %v", err)
	}
	if inst.PID != cmd.Process.Pid || inst.State != StateRunning {
		t.Fatalf("adopted %+v", inst)
	}
	if inst.Config.Service == nil || !reflect.DeepEqual(*inst.Config.Service, *f.cfg.Service) || inst.Config.GatewayToken != "" {
		t.Fatalf("adopted config = %+v", inst.Config)
	}
	if !processExists(cmd.Process.Pid) {
		t.Fatal("reattach killed the live service")
	}
	for _, rule := range strings.Split(ipt2.dump(), "\n") {
		if strings.Contains(rule, tapNameForVMID(vm)) {
			t.Fatalf("reattach installed a rule for the service tap: %s", rule)
		}
	}
	f.mu.Lock()
	last := f.oom[len(f.oom)-1]
	f.mu.Unlock()
	if last[1] != serviceOOMScoreAdj {
		t.Fatalf("reattach did not hold the service OOM score: %v", f.oom)
	}

	// Without a valid record the process is left alone and not adopted.
	m3, _ := jailedManager(t, f.state)
	m3.hostNet = newFakeHostNet(t, newFakeIPTables(t), newFakeIP(nil))
	if err := os.Remove(m3.launchRecordPath(vm)); err != nil {
		t.Fatal(err)
	}
	if _, err := m3.ReattachVM(vm, hostURL, 0); err == nil {
		t.Fatal("a service with no record was adopted")
	}
	if !processExists(cmd.Process.Pid) {
		t.Fatal("a refused reattach killed the process")
	}
}

// --- boot epoch, idempotence, stop -----------------------------------------------

func TestServiceBootEpochReservation(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	// The reservation the manager already has: a service reuses it.
	got, err := f.mgr.ReserveBootEpoch(vm, 5)
	if err != nil || got != 5 {
		t.Fatalf("ReserveBootEpoch = %d, %v", got, err)
	}
	stale := svcConfig("probe", relR1, 1) // boot epoch 1 < 5
	if _, err := f.mgr.BootVM(stale); refusalCode(err) != sc.CodeStaleEpoch {
		t.Fatalf("stale boot epoch: %v, want stale_epoch", err)
	}
	if f.launches() != 0 {
		t.Fatal("a stale epoch started a process")
	}
	cfg := svcConfig("probe", relR1, 1)
	cfg.Service.BootEpoch = 5
	inst := f.mustBoot(cfg)
	if inst.Config.Epoch != 5 {
		t.Fatalf("instance epoch = %d", inst.Config.Epoch)
	}
	stored, _ := f.mgr.StoredBootEpoch(vm)
	if stored != 5 {
		t.Fatalf("stored boot epoch = %d", stored)
	}
	rec, _ := f.mgr.readLaunchRecordRaw(vm)
	if rec.Service.BootEpoch != 5 || rec.Epoch != 5 {
		t.Fatalf("record epoch = %+v", rec)
	}
	if !strings.Contains(f.bootArgs(t), "epoch=5") {
		t.Fatalf("boot args lack epoch=5: %s", f.bootArgs(t))
	}
}

func (f *svcFixture) bootArgs(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.mgr.vmStateDir("service-probe"), "fc-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fc struct {
		Boot struct {
			Args string `json:"boot_args"`
		} `json:"boot-source"`
	}
	if err := json.Unmarshal(raw, &fc); err != nil {
		t.Fatal(err)
	}
	return fc.Boot.Args
}

func TestServiceBootIsIdempotentAndNeverDoubled(t *testing.T) {
	f := newSvcFixture(t)
	first := f.mustBoot(f.cfg)
	second, err := f.mgr.BootVM(f.cfg)
	if err != nil || second != first {
		t.Fatalf("repeat boot = %v, %v; want the same running instance", second, err)
	}
	if f.launches() != 1 {
		t.Fatalf("a repeat boot launched again (%d launches)", f.launches())
	}
	// A different launch while one runs is refused, never replaced.
	other := svcConfig("probe", relR1, 1)
	other.Service.BootEpoch = 2
	other.Service.MemMiB = 512
	l := sc.ServiceLaunch{Name: "probe", ImageID: relR1, VCPU: 1, MemMiB: 512, DiskGiB: 1, GuestPort: 8085}
	other.Service.LaunchDigest = l.Digest()
	if _, err := f.mgr.BootVM(other); refusalCode(err) != sc.CodeAlreadyRunning {
		t.Fatalf("a different launch over a running service: %v, want already_running", err)
	}
	if f.launches() != 1 {
		t.Fatal("a refused boot launched")
	}
}

func TestServiceStopAndReboot(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	inst := f.mgr.GetVM("service-probe")
	if inst.State != StateStopped || inst.PID != 0 {
		t.Fatalf("after stop: %+v", inst)
	}
	if f.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("tap survived stop")
	}
	// The planned restart's start half: a higher boot epoch, same placement.
	cfg := svcConfig("probe", relR1, 1)
	cfg.Service.BootEpoch = 2
	again := f.mustBoot(cfg)
	if again.State != StateRunning || again.Config.Epoch != 2 {
		t.Fatalf("restart boot = %+v", again)
	}
	if f.launches() != 2 {
		t.Fatalf("launches = %d", f.launches())
	}
}

// --- OOM score ------------------------------------------------------------------

func TestServiceOOMScore(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	f.mu.Lock()
	got := append([][2]int(nil), f.oom...)
	f.mu.Unlock()
	f.mu.Lock()
	pid := f.pid
	f.mu.Unlock()
	if len(got) != 1 || got[0] != [2]int{pid, 900} || pid == 0 {
		t.Fatalf("oom scores = %v, want [{%d 900}]", got, pid)
	}

	// A failure to apply it stops the VM and fails the boot.
	g := newSvcFixture(t)
	g.mgr.oomScoreFn = func(int, int) error { return errors.New("denied") }
	if _, err := bootService(g.mgr, g.cfg); err == nil {
		t.Fatal("boot succeeded though the OOM score could not be set")
	}
	inst := g.mgr.GetVM("service-probe")
	if inst == nil || inst.State == StateRunning || inst.PID != 0 {
		t.Fatalf("after an OOM score failure: %+v", inst)
	}
	if g.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("tap survived a failed boot")
	}
	// No pid to score is the same failure.
	h := newSvcFixture(t)
	h.spawn = false
	if _, err := bootService(h.mgr, h.cfg); err == nil {
		t.Fatal("boot succeeded with no pid to score")
	}
}

// --- a boot that never gets healthy tears down ----------------------------------

func TestServiceBootFailureTearsDown(t *testing.T) {
	f := newSvcFixture(t)
	f.mgr.cfg.BootReadyTimeout = 200 * time.Millisecond
	f.mgr.guestProbeFn = func(string) guestHealthProbeResult {
		return guestHealthProbeResult{Status: http.StatusServiceUnavailable}
	}
	if _, err := bootService(f.mgr, f.cfg); err == nil {
		t.Fatal("an unhealthy service booted")
	}
	if inst := f.mgr.GetVM("service-probe"); inst == nil || inst.State == StateRunning {
		t.Fatalf("instance after a failed boot: %+v", inst)
	}
	if f.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("tap survived")
	}
	// A starter that fails: no tap either, and no instance running.
	g := newSvcFixture(t)
	g.mgr.firecrackerStarter = func(string, []string) error { return errors.New("spawn refused") }
	if _, err := bootService(g.mgr, g.cfg); err == nil {
		t.Fatal("boot succeeded with a failing launcher")
	}
	if g.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("tap survived a failed launch")
	}
}

// --- never snapshotted ---------------------------------------------------------------

func TestServiceIsNeverHibernatedOrResumed(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	if err := f.mgr.HibernateVM("service-probe"); refusalCode(err) != sc.CodeWrongKind {
		t.Fatalf("HibernateVM: %v, want wrong_kind", err)
	}
	if _, err := f.mgr.ResumeVM("service-probe"); refusalCode(err) != sc.CodeWrongKind {
		t.Fatalf("ResumeVM: %v, want wrong_kind", err)
	}
	if _, err := f.mgr.ResumeVMFromSnapshot("service-probe", VMConfig{}, nil); refusalCode(err) != sc.CodeWrongKind {
		t.Fatalf("ResumeVMFromSnapshot: %v, want wrong_kind", err)
	}
	if inst := f.mgr.GetVM("service-probe"); inst.State != StateRunning {
		t.Fatalf("a refused hibernate changed the state: %v", inst.State)
	}
}

// --- the kind decision is one function and a service never reaches the computer path

// Anything that would hand a service a computer boot: VMConfig carrying a
// Service goes to the service path even when asked through the generic
// entry points, and the computer bootVM never sees it.
func TestComputerBootIsUnchangedByTheServicePath(t *testing.T) {
	m := NewManager(ManagerConfig{StateDir: t.TempDir(), HostBasePort: 9000})
	m.hostNet = newFakeHostNet(t, newFakeIPTables(t), newFakeIP(nil))
	calls := 0
	m.firecrackerStarter = func(string, []string) error { calls++; return errors.New("test: no firecracker") }
	_, err := m.BootVM(VMConfig{VMID: "vm-0123abcd", GuestPort: 8085})
	if err == nil || sc.CodeOf(err) != "" {
		t.Fatalf("computer boot error = %v (a computer boot must not produce a service refusal)", err)
	}
	if calls != 1 {
		t.Fatalf("starter calls = %d", calls)
	}
	if _, err := os.Stat(filepath.Join(m.vmStateDir("vm-0123abcd"), "persist")); err != nil {
		t.Fatal("the computer path no longer makes its persist dir")
	}
}

// --- contract revision 6: image creation is its own step; boot_failed; proof of down ---

func (f *svcFixture) failingMkfs() {
	script := filepath.Join(f.state, "failing-mkfs")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'mkfs: no space left' >&2\nexit 1\n"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.mgr.cfg.MkfsExt4Path = script
}

// The step the site controller calls before it writes the record.
func TestCreateServiceDataImageIsIdempotentAndAtomic(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	img := filepath.Join(f.mgr.vmStateDir(vm), "data.img")
	if err := f.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatalf("CreateServiceDataImage: %v", err)
	}
	if info, err := os.Stat(img); err != nil || info.Size() != 1<<30 {
		t.Fatalf("image = %v, %v", info, err)
	}
	// It is only the image: no record, no epoch, no jail, no tap, no process.
	for _, name := range []string{launchRecordName, "epoch", "fc-config.json", "data.img.creating.stale"} {
		if _, err := os.Lstat(filepath.Join(f.mgr.vmStateDir(vm), name)); err == nil {
			t.Errorf("the image step left %s", name)
		}
	}
	if f.launches() != 0 || f.ip.has(tapNameForVMID(vm)) {
		t.Fatal("the image step launched something")
	}
	if stored, _ := f.mgr.StoredBootEpoch(vm); stored != 0 {
		t.Fatalf("the image step raised the boot epoch to %d", stored)
	}
	// Idempotent: a repeat, and the boot after it, make no second image.
	inode, _ := inodeKey(img)
	if err := f.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatal(err)
	}
	f.mustBoot(f.cfg)
	if again, _ := inodeKey(img); again != inode {
		t.Fatal("the image was replaced")
	}
	if log, _ := os.ReadFile(f.mkfsLog); strings.Count(string(log), "\n") != 1 {
		t.Fatalf("mkfs ran %d times", strings.Count(string(log), "\n"))
	}
	// A size that would change is disk_shrink, either way, and touches nothing.
	for _, gib := range []int{2} {
		bad := svcConfig("probe", relR1, gib)
		if err := f.mgr.CreateServiceDataImage(bad); refusalCode(err) != sc.CodeDiskShrink {
			t.Errorf("size %d: %v, want disk_shrink", gib, err)
		}
	}
	// A config that is not a valid service config never reaches the disk.
	if err := f.mgr.CreateServiceDataImage(VMConfig{VMID: "vm-0123abcd"}); err == nil {
		t.Fatal("a computer config was accepted")
	}
}

func TestCreateServiceDataImageFailureLeavesNothing(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	f.failingMkfs()
	err := f.mgr.CreateServiceDataImage(f.cfg)
	if refusalCode(err) != sc.CodeImageCreateFailed {
		t.Fatalf("err = %v, want image_create_failed", err)
	}
	if sc.Applied(refusalCode(err)) {
		t.Fatal("image_create_failed is a pre-effect refusal, not an applied failure")
	}
	// Nothing: not the image, not its temporary, not the directory.
	if _, err := os.Lstat(f.mgr.vmStateDir(vm)); err == nil {
		t.Fatalf("a failed image creation left %v", dirNames(t, f.mgr.vmStateDir(vm)))
	}
	// A directory that was already there stays, with only its own content.
	if err := os.MkdirAll(f.mgr.vmStateDir(vm), 0o750); err != nil {
		t.Fatal(err)
	}
	// A crash's leftover temporary is never counted as an image, and is replaced.
	if err := os.WriteFile(filepath.Join(f.mgr.vmStateDir(vm), "data.img.creating.stale"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.CreateServiceDataImage(f.cfg); refusalCode(err) != sc.CodeImageCreateFailed {
		t.Fatalf("err = %v", err)
	}
	if got := dirNames(t, f.mgr.vmStateDir(vm)); len(got) != 0 {
		t.Fatalf("the directory holds %v after a failed creation", got)
	}
	// The leftover does not stop the next try, and a partial file named
	// data.img.creating.stale is never taken for the image.
	if err := os.WriteFile(filepath.Join(f.mgr.vmStateDir(vm), "data.img.creating.stale"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := f // mkfs works again
	script := filepath.Join(f.state, "fake-mkfs")
	g.mgr.cfg.MkfsExt4Path = script
	if err := g.mgr.CreateServiceDataImage(f.cfg); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := dirNames(t, f.mgr.vmStateDir(vm)); !reflect.DeepEqual(got, []string{"data.img"}) {
		t.Fatalf("directory = %v", got)
	}
}

// A boot whose image cannot be created is a pre-effect refusal: no record, no
// epoch, nothing launched; a stale epoch is refused before any image is made.
func TestServiceBootImageBeforeEverythingElse(t *testing.T) {
	f := newSvcFixture(t)
	f.failingMkfs()
	// The controller's image step fails first: pre-effect, nothing written.
	err := f.mgr.CreateServiceDataImage(f.cfg)
	if refusalCode(err) != sc.CodeImageCreateFailed || sc.Applied(refusalCode(err)) {
		t.Fatalf("err = %v, want the pre-effect image_create_failed", err)
	}
	f.nothingWritten("service-probe")
	if stored, _ := f.mgr.StoredBootEpoch("service-probe"); stored != 0 {
		t.Fatalf("a failed image raised the boot epoch to %d", stored)
	}
	// Stale epoch: refused before an image exists.
	g := newSvcFixture(t)
	if _, err := g.mgr.ReserveBootEpoch("service-probe", 5); err != nil {
		t.Fatal(err)
	}
	if _, err := g.mgr.BootVM(g.cfg); refusalCode(err) != sc.CodeStaleEpoch {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(g.mgr.vmStateDir("service-probe"), "data.img")); err == nil {
		t.Fatal("a stale boot made an image")
	}
}

// Failures after the image exists are boot_failed, the APPLIED failure, and
// keep the image.
func TestServiceBootFailureAfterTheImageIsBootFailed(t *testing.T) {
	check := func(name string, f *svcFixture) {
		t.Helper()
		_, err := bootService(f.mgr, f.cfg)
		if refusalCode(err) != sc.CodeBootFailed || !sc.Applied(refusalCode(err)) {
			t.Errorf("%s: err = %v, want boot_failed (applied)", name, err)
		}
		if _, e := os.Stat(filepath.Join(f.mgr.vmStateDir("service-probe"), "data.img")); e != nil {
			t.Errorf("%s: the image was not kept", name)
		}
		if f.ip.has(tapNameForVMID("service-probe")) {
			t.Errorf("%s: a tap survived", name)
		}
	}
	a := newSvcFixture(t)
	a.mgr.firecrackerStarter = func(string, []string) error { return errors.New("spawn refused") }
	check("launcher", a)
	b := newSvcFixture(t)
	b.mgr.cfg.BootReadyTimeout = 150 * time.Millisecond
	b.mgr.guestProbeFn = func(string) guestHealthProbeResult { return guestHealthProbeResult{} }
	check("health", b)
	c := newSvcFixture(t)
	c.mgr.oomScoreFn = func(int, int) error { return errors.New("denied") }
	check("oom score", c)
}

// A tracked instance with a live process is not down even when the table (a
// restricted /proc) shows nothing; once the process exits it is.
func TestServiceProvenDownSeesTheTrackedProcess(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	if down, err := f.mgr.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("a running tracked service: down=%v err=%v", down, err)
	}
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if down, err := f.mgr.ServiceProvenDown("probe"); err != nil || !down {
		t.Fatalf("after stop: down=%v err=%v", down, err)
	}
}

// S2b: the two read-only checks a site controller makes before it writes a
// record are the checks BootVM makes, and they write nothing.
func TestServiceSiteChecksAreTheBootsAndWriteNothing(t *testing.T) {
	f := newSvcFixture(t)
	other := "44444444444444444444444444444444"
	cfg := svcConfig("probe", other, 1)
	if err := f.mgr.CheckServiceRelease(cfg); refusalCode(err) != sc.CodeReleaseMissing {
		t.Fatalf("missing: %v", err)
	}
	writeServiceRelease(t, f.releases, other, "")
	if err := f.mgr.CheckServiceRelease(cfg); refusalCode(err) != sc.CodeImageNotAService {
		t.Fatalf("no service.json: %v", err)
	}
	writeServiceRelease(t, f.releases, other, "different")
	if err := f.mgr.CheckServiceRelease(cfg); refusalCode(err) != sc.CodeImageNameMismatch {
		t.Fatalf("other name: %v", err)
	}
	writeServiceRelease(t, f.releases, other, "probe")
	if err := f.mgr.CheckServiceRelease(cfg); err != nil {
		t.Fatalf("a held release for the name: %v", err)
	}
	// An invalid config is the config check's, not a release's.
	bad := cfg
	bad.Service = nil
	if err := f.mgr.CheckServiceRelease(bad); refusalCode(err) != sc.CodeWrongKind {
		t.Fatalf("no Service: %v", err)
	}
	f.nothingWritten("service-probe")

	if err := f.mgr.ServiceJailerReady("service-probe"); err != nil {
		t.Fatalf("a ready host: %v", err)
	}
	f.mgr.cfg.Jailer.Enabled = false
	if err := f.mgr.ServiceJailerReady("service-probe"); refusalCode(err) != sc.CodeJailerRequired {
		t.Fatalf("jailer off: %v", err)
	}
	f.nothingWritten("service-probe")
}
