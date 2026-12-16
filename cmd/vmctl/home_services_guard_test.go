package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
)

// fakeProver stands a process table in for the host's. The zero value is a
// host with nothing running and a readable table.
type fakeProver struct {
	live    map[string][]int // VM id -> pids found by the scan
	scanErr error            // the scan cannot be made
	noScan  bool             // the scan returns the zero ProcessScan and no error (a defect the guard must not read as "none")
	running map[string]bool  // the manager's proof says this service is alive (a witness)
	doubt   map[string]bool  // the manager's proof cannot be made
	proofs  []string         // the services the proof was asked about
}

func (f *fakeProver) ScanVMMProcesses() (vmmanager.ProcessScan, error) {
	switch {
	case f.scanErr != nil:
		return vmmanager.ProcessScan{}, f.scanErr
	case f.noScan:
		return vmmanager.ProcessScan{}, nil
	}
	return vmmanager.NewProcessScan(f.live), nil
}

func (f *fakeProver) ServiceNotRunning(name string) (bool, error) {
	f.proofs = append(f.proofs, name)
	if f.doubt[name] {
		return false, errors.New("the witness cannot be read")
	}
	return !f.running[name], nil
}

// withProver makes every guard in this package use p for the test.
func withProver(t *testing.T, p HostProver) {
	t.Helper()
	old := proverFor
	proverFor = func(string) HostProver { return p }
	t.Cleanup(func() { proverFor = old })
}

// realStopped is the state file the real controller writes after a start and a
// stop of a service (internal/vmctl's TestServiceTracesGoldenIsWhatTheWriterWrites
// fails if the writer drifts from it).
func realStopped(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/real-stopped-service-state.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Every refusal the S2a guard made still refuses, except the ones S5b1 turns
// into tolerated traces (a stopped service's directory, record, binding, epoch
// and floor, in the form the real writer leaves them, proven down).
func TestRefuseHomeWithServices(t *testing.T) {
	computers := `{"epochs":{"c1":1},"stop_floor":{},"bound":{"vm-1":"c1"},"vms":{"vm-1":{"computer_id":"c1","vm_id":"vm-1","phase":"running"},"vm-2":{"computer_id":"c2","vm_id":"vm-2","kind":"computer","phase":"stopped"}}}`
	none := &fakeProver{}

	t.Run("starts with none", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.Mkdir(filepath.Join(dir, "vm-1"), 0o755)
		_ = os.Mkdir(filepath.Join(dir, "vm-service-x"), 0o755) // a computer's entries that merely contain the word
		_ = os.Mkdir(filepath.Join(dir, ".data-image-templates"), 0o755)
		st := write(t, dir, "host-ops-state.json", computers)
		if err := RefuseHomeWithServices(dir, &fakeProver{live: map[string][]int{"vm-1": {10}, "vm-2": {11}}}, st); err != nil {
			t.Fatalf("a home with no service refused: %v", err)
		}
	})
	t.Run("nothing at all", func(t *testing.T) {
		if err := RefuseHomeWithServices(filepath.Join(t.TempDir(), "absent"), none, filepath.Join(t.TempDir(), "absent.json")); err != nil {
			t.Fatalf("a fresh home (no state dir, no file) refused: %v", err)
		}
		if err := RefuseHomeWithServices("", none, ""); err != nil {
			t.Fatalf("empty paths refused: %v", err)
		}
	})
	t.Run("a service directory is a trace, tolerated", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.Mkdir(filepath.Join(dir, "service-probe"), 0o755)
		p := &fakeProver{}
		if err := RefuseHomeWithServices(dir, p, ""); err != nil {
			t.Fatalf("a stopped service's directory stopped a home: %v", err)
		}
		if len(p.proofs) != 1 || p.proofs[0] != "probe" {
			t.Fatalf("the directory was tolerated without asking the manager's proof of down: %v", p.proofs)
		}
	})
	t.Run("a service entry that is not a directory", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "service-probe", "x")
		if err := RefuseHomeWithServices(dir, none, ""); err == nil {
			t.Fatal("a service-named file did not stop a home")
		}
	})
	t.Run("a service directory with an invalid name", func(t *testing.T) {
		for _, n := range []string{"service-", "service-a_b", "service-" + strings.Repeat("a", 40), "service-A"} {
			dir := t.TempDir()
			_ = os.Mkdir(filepath.Join(dir, n), 0o755)
			if err := RefuseHomeWithServices(dir, none, ""); err == nil {
				t.Errorf("%q passed", n)
			}
		}
	})
	t.Run("a live service process", func(t *testing.T) {
		err := RefuseHomeWithServices(t.TempDir(), &fakeProver{live: map[string][]int{"vm-1": {1}, "service-probe": {42}}}, "")
		if err == nil || !strings.Contains(err.Error(), "service-probe") {
			t.Fatalf("a live service did not stop a home: %v", err)
		}
	})
	t.Run("a live service process whose directory and record are gone", func(t *testing.T) {
		if err := RefuseHomeWithServices(filepath.Join(t.TempDir(), "absent"), &fakeProver{live: map[string][]int{"service-ghost": {7}}}, ""); err == nil {
			t.Fatal("an unowned live service did not stop a home")
		}
	})
	t.Run("a service record", func(t *testing.T) {
		for name, body := range map[string]string{
			"kind service":                `{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service"}}}`,
			"an empty kind, service id":   `{"vms":{"service-probe":{"computer_id":"c1","vm_id":"service-probe"}}}`,
			"a service principal":         `{"vms":{"vm-1":{"computer_id":"service:probe","vm_id":"vm-1"}}}`,
			"a service vm id in a record": `{"vms":{"vm-1":{"computer_id":"c1","vm_id":"service-x"}}}`,
			"kind service on a computer":  `{"vms":{"vm-1":{"computer_id":"c1","vm_id":"vm-1","kind":"service"}}}`,
			"a null record":               `{"vms":{"service-probe":null}}`,
			"an empty service object":     `{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service","phase":"stopped","service":{}}}}`,
		} {
			dir := t.TempDir()
			st := write(t, dir, "host-ops-state.json", body)
			if err := RefuseHomeWithServices(dir, none, st); err == nil {
				t.Errorf("%s did not stop a home", name)
			}
		}
	})
	t.Run("a state file that cannot be read", func(t *testing.T) {
		dir := t.TempDir()
		for name, body := range map[string]string{"not json": `{not json`, "JSON null": `null`, "an array": `[]`, "empty": ``} {
			st := write(t, dir, "host-ops-state.json", body)
			if err := RefuseHomeWithServices(dir, none, st); err == nil {
				t.Errorf("%s passed: it cannot prove there is no service", name)
			}
		}
	})
	t.Run("a state file that is a directory", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.Mkdir(filepath.Join(dir, "host-ops-state.json"), 0o755)
		if err := RefuseHomeWithServices(dir, none, filepath.Join(dir, "host-ops-state.json")); err == nil {
			t.Fatal("an unreadable state file passed")
		}
	})
	t.Run("a state path that is not a directory", func(t *testing.T) {
		dir := t.TempDir()
		f := write(t, dir, "state", "x")
		if err := RefuseHomeWithServices(f, none, ""); err == nil {
			t.Error("a VM state directory that is a file passed")
		}
		if err := RefuseHomeWithServices(dir, none, filepath.Join(f, "host-ops-state.json")); err == nil {
			t.Error("a state file under a file passed")
		}
	})
	t.Run("a role flip with a running service", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.Mkdir(filepath.Join(dir, "service-probe"), 0o755)
		running := strings.Replace(realStopped(t), `"phase":"stopped"`, `"phase":"running","host_url":"http://10.0.0.9:8085"`, 1)
		st := write(t, dir, ".site-instructions.json", running)
		if err := RefuseHomeWithServices(dir, &fakeProver{live: map[string][]int{"service-probe": {7}}}, st); err == nil {
			t.Fatal("a flipped site with a running service started as home")
		}
		err := RefuseHomeWithServices(dir, none, st)
		if err == nil || !strings.Contains(err.Error(), "service-probe") || !strings.Contains(err.Error(), "stopped") {
			t.Fatalf("a running record with no process (unproven) did not refuse with the id and the remedy: %v", err)
		}
		// Once the record says stopped (the real writer's bytes) and nothing
		// runs, the same host starts, with everything kept.
		stopped := realStopped(t)
		st = write(t, dir, ".site-instructions.json", stopped)
		if err := RefuseHomeWithServices(dir, none, st); err != nil {
			t.Fatalf("a host whose service is stopped still refused: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "service-probe")); err != nil {
			t.Fatalf("the guard removed the directory: %v", err)
		}
		if b, _ := os.ReadFile(st); string(b) != stopped {
			t.Fatal("the guard changed the state file")
		}
	})
}

// S5b1: the process proof. Every way the proof cannot be made refuses, and a
// stopped record is never enough without it.
func TestRefuseHomeNeedsAProofOfDown(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "service-probe"), 0o755)
	st := write(t, dir, "host-ops-state.json", realStopped(t))
	if err := RefuseHomeWithServices(dir, &fakeProver{}, st); err != nil {
		t.Fatalf("the proven-down service refused: %v", err)
	}
	for name, p := range map[string]HostProver{
		"a nil prover":                  nil,
		"the process table unreadable":  &fakeProver{scanErr: errors.New("read /proc: permission denied")},
		"an absent /proc":               &fakeProver{scanErr: os.ErrNotExist},
		"a scan that was not made":      &fakeProver{noScan: true},
		"a witness that says alive":     &fakeProver{running: map[string]bool{"probe": true}},
		"a witness that cannot be read": &fakeProver{doubt: map[string]bool{"probe": true}},
		"a jailer of the service":       &fakeProver{live: map[string][]int{"service-probe": {3}}},
	} {
		if err := RefuseHomeWithServices(dir, p, st); err == nil {
			t.Errorf("%s: the guard started a home", name)
		}
	}
	// even with nothing recorded, an unreadable table refuses
	if err := RefuseHomeWithServices(t.TempDir(), &fakeProver{scanErr: errors.New("x")}, ""); err == nil {
		t.Error("an unreadable process table passed on an empty host")
	}
}

// S5b1: bindings, epochs and floors. The real writer's forms pass (the golden
// holds all three); every other service-like form refuses.
func TestRefuseHomeBoundPairsAndEpochKeys(t *testing.T) {
	for name, body := range map[string]string{
		"bound key, computer owner":  `{"bound":{"service-probe":"c1"}}`,
		"bound key, upper":           `{"bound":{"SERVICE-probe":"service:probe"}}`,
		"bound value, computer vm":   `{"bound":{"vm-1":"service:probe"}}`,
		"bound value, upper":         `{"bound":{"vm-1":"SERVICE:probe"}}`,
		"bound pair of two services": `{"bound":{"service-probe":"service:other"}}`,
		"bound bad name":             `{"bound":{"service-":"service:"}}`,
		"epoch key, upper":           `{"epochs":{"Service:probe":3}}`,
		"epoch key, vm form":         `{"epochs":{"service-probe":3}}`,
		"floor key, vm form":         `{"stop_floor":{"service-probe":0}}`,
		"epoch key, bad name":        `{"epochs":{"service:":3}}`,
		"epoch negative":             `{"epochs":{"service:probe":-1}}`,
		"floor key, upper":           `{"stop_floor":{"SERVICE:probe":3}}`,
		"floor negative":             `{"stop_floor":{"service:probe":-3}}`,
		"epoch a string":             `{"epochs":{"service:probe":"3"}}`,
	} {
		dir := t.TempDir()
		p := write(t, dir, "s.json", body)
		if err := RefuseHomeWithServices(dir, &fakeProver{}, p); err == nil {
			t.Errorf("%s did not stop a home", name)
		}
	}
	for name, body := range map[string]string{
		"computers only":  `{"epochs":{"c1":3},"stop_floor":{"c1":1},"bound":{"vm-1":"c1"}}`,
		"a floor of zero": `{"stop_floor":{"service:probe":0}}`,
		"the real writer's traces of a stopped service": realStopped(t),
	} {
		dir := t.TempDir()
		p := write(t, dir, "s.json", body)
		if err := RefuseHomeWithServices(dir, &fakeProver{}, p); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
}

// S5b1: the real writer's record with one field changed refuses, and the
// message names the id. (vmctl's own test covers the full list of mutations.)
func TestRefuseHomeMutationsOfTheRealStoppedState(t *testing.T) {
	base := realStopped(t)
	for name, mut := range map[string]func(string) string{
		"running":  func(s string) string { return strings.Replace(s, `"phase":"stopped"`, `"phase":"running"`, 1) },
		"starting": func(s string) string { return strings.Replace(s, `"phase":"stopped"`, `"phase":"starting"`, 1) },
		"a host url": func(s string) string {
			return strings.Replace(s, `"phase":"stopped"`, `"phase":"stopped","host_url":"http://x"`, 1)
		},
		"no service object": func(s string) string { return strings.Replace(s, `"service":{`, `"servicex":{`, 1) },
		"another vm id":     func(s string) string { return strings.Replace(s, `"vm_id":"service-probe"`, `"vm_id":"service-p"`, 1) },
	} {
		got := mut(base)
		if got == base {
			t.Errorf("%s: the mutation changed nothing", name)
			continue
		}
		dir := t.TempDir()
		err := RefuseHomeWithServices(dir, &fakeProver{}, write(t, dir, "s.json", got))
		if err == nil {
			t.Errorf("%s: tolerated", name)
		}
	}
	dir := t.TempDir()
	err := RefuseHomeWithServices(dir, &fakeProver{}, write(t, dir, "s.json", strings.Replace(base, `"phase":"stopped"`, `"phase":"running"`, 1)))
	if err == nil || !strings.Contains(err.Error(), "service-probe") {
		t.Fatalf("the refusal does not name the id: %v", err)
	}
}

func TestRefuseHomeCaseVariantsAndLiveKeys(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "SERVICE-probe"), 0o755)
	if err := RefuseHomeWithServices(dir, &fakeProver{}, ""); err == nil {
		t.Error("an upper-case service directory did not stop a home")
	}
	if err := RefuseHomeWithServices(t.TempDir(), &fakeProver{live: map[string][]int{"Service-probe": {5}}}, ""); err == nil {
		t.Error("an upper-case live service key did not stop a home")
	}
	d2 := t.TempDir()
	p := filepath.Join(d2, "s.json")
	_ = os.WriteFile(p, []byte(`{"vms":{"SERVICE-x":{"computer_id":"c1","vm_id":"SERVICE-x"}}}`), 0o600)
	if err := RefuseHomeWithServices(d2, &fakeProver{}, p); err == nil {
		t.Error("an upper-case record key did not stop a home")
	}
	_ = os.WriteFile(p, []byte(`{"vms":{"vm-1":{"computer_id":"SERVICE:probe","vm_id":"vm-1"}}}`), 0o600)
	if err := RefuseHomeWithServices(d2, &fakeProver{}, p); err == nil {
		t.Error("an upper-case service principal did not stop a home")
	}
}

func TestRefuseHomeUnreadableStateDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "state")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if err := RefuseHomeWithServices(locked, &fakeProver{}, ""); err == nil {
		t.Fatal("an unreadable state directory passed: it cannot prove there is no service")
	}
}

// The real manager as the prover: where the host has a readable /proc and no
// service runs the guard starts; where it has none (a dev Mac) it refuses.
func TestRefuseHomeWithTheRealManagerReadsTheRealProcessTable(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "service-probe"), 0o755)
	err := RefuseHomeWithServices(dir, vmmanager.NewManager(vmmanager.ManagerConfig{StateDir: dir}), write(t, dir, "host-ops-state.json", realStopped(t)))
	if _, perr := os.ReadDir("/proc"); perr != nil {
		if err == nil {
			t.Fatal("a host with no readable process table started as home")
		}
		return
	}
	if err != nil {
		t.Fatalf("a readable process table with no service refused: %v", err)
	}
}

// With no state directory configured nothing is read: no path relative to the
// working directory is invented.
func TestHomeGuardOnThisHostDoesNothingWithoutAStateDir(t *testing.T) {
	withProver(t, &fakeProver{})
	cwd := t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "host-ops-state.json"), []byte(`{"vms":{"service-x":{"kind":"service"}}}`), 0o600)
	_ = os.Mkdir(filepath.Join(cwd, "service-x"), 0o755)
	old, _ := os.Getwd()
	defer os.Chdir(old)
	_ = os.Chdir(cwd)
	if err := homeGuardFor(""); err != nil {
		t.Fatalf("an empty state directory read the working directory: %v", err)
	}
	if err := homeGuardFor(cwd); err == nil {
		t.Fatal("a configured state directory with a service did not stop a home")
	}
}

// main must call the guard, for the home role only, after the role is resolved
// and before the registry, the host guard or anything else is built. Deleting
// the block fails this test.
func TestMainCallsTheHomeGuardBeforeAnythingIsBuilt(t *testing.T) {
	raw, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	call := strings.Index(src, "refuseHomeWithServicesOnThisHost()")
	role := strings.Index(src, "vmctl.ResolveRoleChecked(")
	reg := strings.Index(src, "vmctl.NewOwnershipRegistry(")
	site := strings.Index(src, "runSiteMode(roleSiteID)")
	if call < 0 || role < 0 || reg < 0 || site < 0 || !(role < call && call < reg) {
		t.Fatalf("the home guard is not called between the role and the registry (call %d role %d registry %d)", call, role, reg)
	}
	// and it sits under the home role's condition, before the site branch's return
	i := strings.LastIndex(src[:call], "if role == vmctl.SiteRoleHome")
	if i < 0 || strings.Contains(src[i:call], "}") {
		t.Fatal("the home guard is not directly under `if role == vmctl.SiteRoleHome`")
	}
}

func TestFenceAuditCommand(t *testing.T) {
	withProver(t, &fakeProver{})
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "host-ops-state.json"), []byte(`{"vms":{"vm-1":{"computer_id":"someone","vm_id":"vm-1"}},"bound":{"vm-1":"someone"}}`), 0o600)
	var out, errb strings.Builder
	if code := runFenceAudit([]string{"--state-dir", dir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "summary records=1 bound=1 refused=0") || strings.Contains(out.String(), "someone") {
		t.Fatalf("clean audit: code %d out %q err %q", code, out.String(), errb.String())
	}
	_ = os.WriteFile(filepath.Join(dir, ".site-instructions.json"), []byte(`{"vms":{"service-x":{"computer_id":"someone","vm_id":"service-x"}}}`), 0o600)
	out.Reset()
	if code := runFenceAudit([]string{"--state-dir", dir}, &out, &errb); code != 1 || !strings.Contains(out.String(), "REFUSED") {
		t.Fatalf("refusing audit: code %d out %q", code, out.String())
	}
	if code := runFenceAudit(nil, &out, &errb); code != 2 {
		t.Fatalf("no flag: code %d", code)
	}
	if code := runFenceAudit([]string{"--state-dir", filepath.Join(dir, "absent")}, &out, &errb); code != 2 {
		t.Fatalf("absent dir: code %d", code)
	}
}

// The directory the guard reads is the one the host guard writes to: under
// each deployed configuration the registry's data-image state directory is
// among the directories the guard scans.
func TestHomeGuardScansTheRegistrysStateDirectory(t *testing.T) {
	t.Setenv("VMCTL_RECORDS_DIR", "")
	for name, env := range map[string]map[string]string{
		"vm state dir, reclaim configured":     {"VM_STATE_DIR": "/srv/a", "VMCTL_PRESSURE_RECLAIM_MODE": "dry-run"},
		"vm state dir, reclaim not configured": {"VM_STATE_DIR": "/srv/b"},
		"nothing configured":                   {},
	} {
		for _, k := range []string{"VM_STATE_DIR", "VMCTL_PRESSURE_RECLAIM_MODE"} {
			t.Setenv(k, "")
		}
		for k, v := range env {
			t.Setenv(k, v)
		}
		reg := vmctl.NewOwnershipRegistry("http://127.0.0.1:8085")
		if cfg, ok := pressureReclaimConfigFromEnv(); ok {
			reg.SetPressureReclaimConfig(cfg)
		}
		want := reg.DataImageStateDir()
		found := false
		for _, d := range controllerStateDirs("") {
			if d == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: the registry writes its state to %q, the guard scans %v", name, want, controllerStateDirs(""))
		}
	}
}

func TestFenceAuditHomeRoleLineAndIDs(t *testing.T) {
	withProver(t, &fakeProver{})
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "host-ops-state.json"), []byte(`{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service"}},"bound":{"service-probe":"service:probe"}}`), 0o600)
	var out, errb strings.Builder
	if code := runFenceAudit([]string{"--state-dir", dir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "home_role_would_refuse=yes") || strings.Contains(out.String(), "service-probe") {
		t.Fatalf("a consistent service record: code %d (a site would refuse nothing), out %q", code, out.String())
	}
	clean := t.TempDir()
	_ = os.WriteFile(filepath.Join(clean, "host-ops-state.json"), []byte(`{"vms":{"vm-1":{"computer_id":"c1","vm_id":"vm-1"}}}`), 0o600)
	out.Reset()
	if code := runFenceAudit([]string{"--state-dir", clean}, &out, &errb); code != 0 || !strings.Contains(out.String(), "home_role_would_refuse=no") {
		t.Fatalf("a clean directory: code %d out %q", code, out.String())
	}
	bad := t.TempDir()
	_ = os.WriteFile(filepath.Join(bad, "host-ops-state.json"), []byte(`{"vms":{"vm-1":{"computer_id":"secret-computer","vm_id":"vm-1"}},"bound":{"vm-1":"other-owner"}}`), 0o600)
	out.Reset()
	if code := runFenceAudit([]string{"--state-dir", bad}, &out, &errb); code != 1 || strings.Contains(out.String(), "secret-computer") || strings.Contains(out.String(), "other-owner") {
		t.Fatalf("a bound owner that differs: code %d out %q", code, out.String())
	}
	out.Reset()
	if code := runFenceAudit([]string{"--state-dir", bad, "--ids"}, &out, &errb); code != 1 || !strings.Contains(out.String(), "id=vm-1") || !strings.Contains(out.String(), "principal=secret-computer") {
		t.Fatalf("--ids: code %d out %q", code, out.String())
	}
}

// The directories the guard scans are the ones the controller uses: the
// manager's VM directory and the registry's data-image directory, no more; one
// function gives them to the boot guard and to the audit's home-role line, and
// the audit says how many it scanned.
func TestControllerStateDirsAreExactlyWhatTheControllerUses(t *testing.T) {
	t.Setenv("VMCTL_RECORDS_DIR", "")
	t.Setenv("VMCTL_PRESSURE_RECLAIM_MODE", "")
	t.Setenv("VM_STATE_DIR", "/srv/vm")
	// no reclaim configured: the registry uses its compiled-in directory (host_ops_state_path_test pins it)
	got := controllerStateDirs("")
	if len(got) != 2 || got[0] != "/srv/vm" || got[1] != "/var/lib/go-choir/vm-state" {
		t.Fatalf("dirs = %v", got)
	}
	t.Setenv("VMCTL_PRESSURE_RECLAIM_MODE", "active")
	if got := controllerStateDirs(""); len(got) != 1 || got[0] != "/srv/vm" {
		t.Fatalf("with reclaim the two are one: %v", got)
	}
	// an explicit directory (the audit's flag) replaces VM_STATE_DIR in both
	if got := controllerStateDirs("/other"); len(got) != 1 || got[0] != "/other" {
		t.Fatalf("with an explicit directory: %v", got)
	}
}

func TestFenceAuditPrintsHowManyDirectoriesItScannedForTheHomeLine(t *testing.T) {
	withProver(t, &fakeProver{})
	t.Setenv("VMCTL_RECORDS_DIR", "")
	t.Setenv("VMCTL_PRESSURE_RECLAIM_MODE", "active")
	dir := t.TempDir()
	var out, errb strings.Builder
	if code := runFenceAudit([]string{"--state-dir", dir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "home_role_would_refuse=no home_dirs_scanned=1") {
		t.Fatalf("code %d out %q", code, out.String())
	}
}

// Station S5b: home tolerates its own consistent active (running/starting)
// service records in host-ops-state.json alongside their matching live
// processes, while still refusing unowned live service-* processes, running
// records in .site-instructions.json, and corrupt records.
func TestRefuseHomeWithServicesS5bActiveHomeServices(t *testing.T) {
	runningBody := strings.Replace(realStopped(t), `"phase": "stopped"`, `"phase": "running", "host_url": "http://172.16.0.2:8085"`, 1)
	if !strings.Contains(runningBody, `"phase": "running"`) {
		runningBody = strings.Replace(realStopped(t), `"phase":"stopped"`, `"phase":"running","host_url":"http://172.16.0.2:8085"`, 1)
	}
	if !strings.Contains(runningBody, `"running"`) {
		t.Fatalf("fixture did not contain stopped phase: %s", runningBody)
	}

	t.Run("owned running service in host-ops-state.json passes with live process", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "service-probe"), 0o755); err != nil {
			t.Fatal(err)
		}
		st := write(t, dir, "host-ops-state.json", runningBody)
		prover := &fakeProver{
			live:    map[string][]int{"service-probe": {1234}},
			running: map[string]bool{"probe": true},
		}
		if err := RefuseHomeWithServices(dir, prover, st); err != nil {
			t.Fatalf("S5b owned active service on home must pass, got: %v", err)
		}
	})

	t.Run("unowned live service process beside owned one still refuses", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "service-probe"), 0o755); err != nil {
			t.Fatal(err)
		}
		st := write(t, dir, "host-ops-state.json", runningBody)
		prover := &fakeProver{
			live:    map[string][]int{"service-probe": {1234}, "service-rogue": {5678}},
			running: map[string]bool{"probe": true, "rogue": true},
		}
		if err := RefuseHomeWithServices(dir, prover, st); err == nil || !strings.Contains(err.Error(), "service-rogue") {
			t.Fatalf("unowned live service-rogue must still refuse, got: %v", err)
		}
	})

	t.Run("running service in .site-instructions.json still refuses", func(t *testing.T) {
		dir := t.TempDir()
		st := write(t, dir, ".site-instructions.json", runningBody)
		if err := RefuseHomeWithServices(dir, &fakeProver{}, st); err == nil {
			t.Fatal("running service in .site-instructions.json must still refuse")
		}
	})
}
