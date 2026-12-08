package vmmanager

// vmctl's start over every form of VM id (the S3b fix of the platform
// computer outage).
//
// THE RULE: an interface is a service's only by its NAME (vm-0..., see
// tapNameForVMID); every other interface, whatever its VM id's shape, is
// seeded at start exactly as before this change. The tests below hold the start to
// that by comparing the whole firewall after Start with the one the code
// before this change produced (the bare reconcile, which is the
// seeding of origin/main with no service tap), for each id form the
// code base can create or adopt:
//
//	generateVMID                  vm-<32 hex>            internal/vmctl/ownership.go
//	older and test forms          vm-<8 hex>             vmmanager tests, older state
//	the platform computer         vm-universal-wire-platform  internal/vmctl/platform_computer.go
//	named candidates              candidate-<name>       internal/vmctl/retention_prune.go
//	any other ValidVMID           restore-1, my.vm_2     internal/vmctl/service_fence.go ValidVMID
//	a live tap with no directory  (state lost)           seeded as before

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

const (
	vmC1 = "vm-00000000000000000000000000000001"
	vmC2 = "vm-00000000000000000000000000000002"
	vmC3 = "vm-00000000000000000000000000000003"
	vmC4 = "vm-00000000000000000000000000000004"
	vmC5 = "vm-00000000000000000000000000000005"
	vmC6 = "vm-00000000000000000000000000000006"

	platformVMID = "vm-universal-wire-platform" // vmctl.UniversalWirePlatformVMID
)

var allSixComputers = []string{vmC1, vmC2, vmC3, vmC4, vmC5, vmC6}

// every non-service form of a VM id (and look-alikes of the service prefix
// that are not it).
var nonServiceIDForms = []string{
	vmC1, "vm-0123abcd", platformVMID, "candidate-fleet-a", "candidate-control",
	"restore-1", "my.vm_2", "vm-UPPER", "service", "services-x", "Service-x", "xservice-x",
}

func mkVMDir(t *testing.T, root, name string, markers ...string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, m := range markers {
		if err := os.WriteFile(filepath.Join(dir, m), []byte("1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// startScenario: state directories (with markers or without) and live taps.
type startScenario struct {
	name string
	dirs map[string][]string // directory name -> marker files
	live []string            // VM ids whose taps are live (a directory or none)
}

func (s startScenario) build(t *testing.T) *svcFixture {
	f := newSvcFixture(t)
	root := filepath.Join(f.state, "vm-state-under-test")
	f.mgr.cfg.StateDir = root
	_ = os.MkdirAll(root, 0o750)
	for d, markers := range s.dirs {
		mkVMDir(t, root, d, markers...)
	}
	for i, vm := range s.live {
		f.ip.links[tapNameForVMID(vm)] = "10.200." + strconv.Itoa(10+i) + ".1/30"
	}
	return f
}

func TestStartSeedsEveryNonServiceVMAsBefore(t *testing.T) {
	var scenarios []startScenario
	for _, id := range nonServiceIDForms {
		scenarios = append(scenarios,
			startScenario{name: id + " alone, directory with marker", dirs: map[string][]string{id: {"epoch"}}, live: []string{id}},
			startScenario{name: id + " alone, no marker", dirs: map[string][]string{id: nil}, live: []string{id}},
			startScenario{name: id + " alone, directory gone", live: []string{id}},
			startScenario{name: id + " beside the six", dirs: withSix(id), live: append([]string{id}, allSixComputers...)},
		)
	}
	all := map[string][]string{}
	for _, id := range append(append([]string{}, nonServiceIDForms...), allSixComputers...) {
		all[id] = []string{"guest-release.json"}
	}
	all["lost+found"], all["backup"], all[".jail"] = nil, []string{"epoch"}, nil
	scenarios = append(scenarios,
		startScenario{name: "the platform computer alone", dirs: map[string][]string{platformVMID: {"epoch", "data.img"}}, live: []string{platformVMID}},
		startScenario{name: "every form together", dirs: all, live: append(append([]string{}, nonServiceIDForms...), allSixComputers...)},
		startScenario{name: "no state, no taps"},
		startScenario{name: "no state, stale taps", live: allSixComputers},
	)
	for _, scn := range scenarios {
		t.Run(scn.name, func(t *testing.T) {
			got := scn.build(t)
			if err := got.mgr.Start(); err != nil {
				t.Fatalf("Start = %v", err)
			}
			t.Cleanup(got.mgr.StopHealthChecks)
			// The code before this change, for a host with no service: the bare
			// start-up reconcile (no claims).
			want := scn.build(t)
			want.mgr.hostNet.reconcileAtStart()
			// (the seeding walks a map: the order of CHOIR-GUEST-TAPS is not one)
			if sortedLines(got.ipt.dump()) != sortedLines(want.ipt.dump()) {
				t.Fatalf("the firewall after Start differs from the one before this change:\n--- got\n%s\n--- before\n%s", got.ipt.dump(), want.ipt.dump())
			}
			for _, vm := range scn.live {
				seeded := false
				for _, r := range got.ipt.rules("filter", guestTapsChain) {
					seeded = seeded || strings.Contains(r, "-i "+tapNameForVMID(vm)+" ")
				}
				if !seeded {
					t.Errorf("live tap of %s was not seeded", vm)
				}
			}
		})
	}
}

func sortedLines(s string) string {
	l := strings.Split(s, "\n")
	sort.Strings(l)
	return strings.Join(l, "\n")
}

func withSix(id string) map[string][]string {
	m := map[string][]string{id: {"epoch"}}
	for _, vm := range allSixComputers {
		m[vm] = []string{"epoch"}
	}
	return m
}

// A service among non-services: the service gets its policy, and every other
// tap has exactly the rules it has with the service absent.
func TestStartServiceBesideEveryNonServiceForm(t *testing.T) {
	rec := func(f *svcFixture) ServiceLaunchRecord { return f.cfg.Service.Record() }
	live := append(append([]string{}, nonServiceIDForms...), allSixComputers...)
	dirs := map[string][]string{}
	for _, id := range live {
		dirs[id] = []string{"epoch"}
	}
	build := func(withService bool) *svcFixture {
		s := startScenario{dirs: dirs, live: live}
		f := s.build(t)
		if withService {
			r := rec(f)
			if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &r, Epoch: 1}); err != nil {
				t.Fatal(err)
			}
			f.ip.links[tapNameForVMID("service-probe")] = "10.200.99.1/30"
		}
		return f
	}
	with, without := build(true), build(false)
	if err := with.mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer with.mgr.StopHealthChecks()
	if err := without.mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer without.mgr.StopHealthChecks()
	for _, vm := range live {
		tap := tapNameForVMID(vm)
		if a, b := tapLines(with.ipt.dump(), tap), tapLines(without.ipt.dump(), tap); a != b {
			t.Errorf("%s: its rules changed because a service exists:\n%s\n--- without\n%s", vm, a, b)
		}
	}
	if got := len(with.serviceRulesIn("filter", "INPUT")); got != 4 {
		t.Errorf("service INPUT rules = %d, want its policy (4)", got)
	}
	if strings.Contains(tapLines(with.ipt.dump(), tapNameForVMID("service-probe")), "ACCEPT") {
		t.Error("the service tap holds an ACCEPT")
	}
}

// A claimed record that carries an INVALID reach (no stored record can: Validate
// refuses it, so the claim is built by hand) goes through the refusal launch
// uses: the same code, a Start error, and the tap closed, never left as it was.
// (A valid reach is installed: service_reach_test.go.)
func TestStartRefusesAServiceClaimCarryingAnInvalidReach(t *testing.T) {
	f := newSvcFixture(t)
	rec := f.cfg.Service.Record()
	rec.Reach.PublicUDP = []int{53}
	tap := tapNameForVMID("service-probe")
	f.ip.links[tap] = "10.200.7.1/30"
	h := f.mgr.hostNet
	h.claims = &tapClaims{stateDir: "x", service: map[string]serviceClaim{tap: {name: "service-probe", rec: &rec}}}
	err := h.reconcileAtStart()
	if err == nil || sc.CodeOf(err) != sc.CodeReachNotSupported {
		t.Fatalf("reconcileAtStart = %v, want the reach refusal (%q)", err, sc.CodeReachNotSupported)
	}
	if in := f.serviceRulesIn("filter", "INPUT"); len(in) != 1 || !strings.HasSuffix(in[0], "-j DROP") {
		t.Fatalf("INPUT = %v, want the one total drop", in)
	}
}

// An absent state directory is no state.
func TestStartAbsentStateDirectoryIsNoState(t *testing.T) {
	f := newSvcFixture(t)
	f.mgr.cfg.StateDir = filepath.Join(f.state, "does-not-exist")
	f.ip.links[tapNameForVMID(vmC1)] = "10.200.7.1/30"
	if err := f.mgr.Start(); err != nil {
		t.Fatalf("Start = %v", err)
	}
	f.mgr.StopHealthChecks()
}

func tapLines(dump, tap string) string {
	var out []string
	for _, l := range strings.Split(dump, "\n") {
		if strings.Contains(l, tap) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// A failed Start leaves no health loop channels for a later Stop to wait on.
func TestFailedStartLeavesNoHealthLoopForStopToBlockOn(t *testing.T) {
	g := newSvcFixture(t)
	g.ip.links[tapNameForVMID("service-probe")] = "192.168.77.1/30" // a service tap outside the pool: Start fails
	if err := g.mgr.Start(); err == nil {
		t.Fatal("Start succeeded")
	}
	done := make(chan struct{})
	go func() { g.mgr.StopHealthChecks(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop blocked after a failed Start")
	}
}

// IDENTITY BY NAME. A live interface with the service prefix is a service tap
// with no directory, no record and no process: closed totally, never seeded.
func TestServicePrefixedTapWithNothingElseIsClosedTotally(t *testing.T) {
	f := newSvcFixture(t)
	f.mgr.cfg.StateDir = filepath.Join(f.state, "nothing-here")
	tap := tapNameForVMID("service-ghost")
	f.ip.links[tap] = "10.200.7.1/30"
	f.ip.links[tapNameForVMID(platformVMID)] = "10.200.8.1/30"
	if err := f.mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer f.mgr.StopHealthChecks()
	f.assertTotallyClosed(tap)
	if !strings.Contains(tapLines(f.ipt.dump(), tapNameForVMID(platformVMID)), "ACCEPT") {
		t.Fatal("the platform computer was not seeded")
	}
}

// With a readable valid record the same tap gets the policy.
func TestServicePrefixedTapWithAGoodRecordGetsThePolicy(t *testing.T) {
	f := newSvcFixture(t)
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	f.ip.links[tapNameForVMID("service-probe")] = "10.200.7.1/30"
	if err := f.mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer f.mgr.StopHealthChecks()
	if got := len(f.serviceRulesIn("filter", "INPUT")); got != 4 {
		t.Fatalf("INPUT rules = %d, want the policy (4)", got)
	}
}

// An unreadable state directory costs a service its record, not its filter:
// it is closed totally, every computer is seeded as before, and Start goes on.
func TestUnreadableStateDirectoryClosesServicesAndSeedsComputers(t *testing.T) {
	f := newSvcFixture(t)
	f.mgr.cfg.StateDir = filepath.Join(f.state, "a-file")
	if err := os.WriteFile(f.mgr.cfg.StateDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := tapNameForVMID("service-probe")
	f.ip.links[svc] = "10.200.7.1/30"
	f.ip.links[tapNameForVMID(vmC1)] = "10.200.8.1/30"
	if err := f.mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer f.mgr.StopHealthChecks()
	f.assertTotallyClosed(svc)
	if !strings.Contains(tapLines(f.ipt.dump(), tapNameForVMID(vmC1)), "ACCEPT") {
		t.Fatal("a computer was not seeded")
	}
}

// The two tap-name sets are disjoint by construction: a computer's twelve
// characters come from the base32 alphabet (no 0), a service's name has a 0.
func TestServiceAndComputerTapNamesCannotCollide(t *testing.T) {
	for i := 0; i < 20000; i++ {
		id := "vm-" + strconv.Itoa(i)
		tap := tapNameForVMID(id)
		if serviceTapNamePattern.MatchString(tap) || !currentTapNamePattern.MatchString(tap) {
			t.Fatalf("computer %s -> %s is not a computer tap name", id, tap)
		}
		stap := tapNameForVMID("service-" + strconv.Itoa(i))
		if !serviceTapNamePattern.MatchString(stap) || currentTapNamePattern.MatchString(stap) || len(stap) != 15 || !isOwnedTapName(stap) {
			t.Fatalf("service %d -> %s is not a service tap name", i, stap)
		}
	}
	for _, id := range append(nonServiceIDForms, "service", "services-x") {
		if serviceTapNamePattern.MatchString(tapNameForVMID(id)) {
			t.Fatalf("%s got a service tap name", id)
		}
	}
	if len(tapNameForVMID("service-"+strings.Repeat("a", 31))) != 15 {
		t.Fatal("the longest service name overflows an interface name")
	}
}

// A process that exits while the table is read (ESRCH, then ENOENT) is gone,
// not an error; any other read error still refuses.
func TestProcessTableTreatsESRCHAsGone(t *testing.T) {
	m := NewManager(ManagerConfig{StateDir: t.TempDir()})
	root := t.TempDir()
	for _, pid := range []string{"11", "12", "13"} {
		if err := os.MkdirAll(filepath.Join(root, pid), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	m.procRoot = root
	m.procReadFile = func(path string) ([]byte, error) {
		switch filepath.Base(filepath.Dir(path)) {
		case "11":
			return nil, &os.PathError{Op: "read", Path: path, Err: syscall.ESRCH}
		case "12":
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.ENOENT}
		}
		return []byte("/usr/bin/firecracker\x00--id\x00service-x\x00"), nil
	}
	got, err := m.serviceProcessTable()
	if err != nil || len(got["service-x"]) != 1 {
		t.Fatalf("table = %v, err = %v", got, err)
	}
	m.procReadFile = func(path string) ([]byte, error) {
		return nil, &os.PathError{Op: "read", Path: path, Err: syscall.EACCES}
	}
	if _, err := m.serviceProcessTable(); err == nil {
		t.Fatal("an unreadable process entry was read as gone")
	}
}
