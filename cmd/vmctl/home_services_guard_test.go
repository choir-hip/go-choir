package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// I0.7 item 9 / S2a 13: a home-role controller refuses to start while this host
// holds a service VM's directory, a live service process or a service record,
// and starts with none.
func TestRefuseHomeWithServices(t *testing.T) {
	write := func(t *testing.T, dir, name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	computers := `{"epochs":{"c1":1},"stop_floor":{},"bound":{"vm-1":"c1"},"vms":{"vm-1":{"computer_id":"c1","vm_id":"vm-1","phase":"running"},"vm-2":{"computer_id":"c2","vm_id":"vm-2","kind":"computer","phase":"stopped"}}}`

	t.Run("starts with none", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "vm-1"), 0o755); err != nil {
			t.Fatal(err)
		}
		// a computer's entries that merely contain the word are not services
		_ = os.Mkdir(filepath.Join(dir, "vm-service-x"), 0o755)
		_ = os.Mkdir(filepath.Join(dir, ".data-image-templates"), 0o755)
		st := write(t, dir, "host-ops-state.json", computers)
		live := map[string][]int{"vm-1": {10}, "vm-2": {11}}
		if err := RefuseHomeWithServices(dir, live, st); err != nil {
			t.Fatalf("a home with no service refused: %v", err)
		}
	})
	t.Run("nothing at all", func(t *testing.T) {
		if err := RefuseHomeWithServices(filepath.Join(t.TempDir(), "absent"), nil, filepath.Join(t.TempDir(), "absent.json")); err != nil {
			t.Fatalf("a fresh home (no state dir, no file, no process table) refused: %v", err)
		}
		if err := RefuseHomeWithServices("", nil, ""); err != nil {
			t.Fatalf("empty paths refused: %v", err)
		}
	})
	t.Run("a service directory", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.Mkdir(filepath.Join(dir, "service-probe"), 0o755)
		err := RefuseHomeWithServices(dir, nil, "")
		if err == nil || !strings.Contains(err.Error(), "service-probe") {
			t.Fatalf("a service directory did not stop a home: %v", err)
		}
	})
	t.Run("a service entry that is not a directory", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "service-probe", "x")
		if err := RefuseHomeWithServices(dir, nil, ""); err == nil {
			t.Fatal("a service-named file did not stop a home")
		}
	})
	t.Run("a live service process", func(t *testing.T) {
		dir := t.TempDir()
		err := RefuseHomeWithServices(dir, map[string][]int{"vm-1": {1}, "service-probe": {42}}, "")
		if err == nil || !strings.Contains(err.Error(), "service-probe") {
			t.Fatalf("a live service did not stop a home: %v", err)
		}
	})
	t.Run("a service record", func(t *testing.T) {
		for name, body := range map[string]string{
			"kind service":                `{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service"}}}`,
			"an empty kind, service id":   `{"vms":{"service-probe":{"computer_id":"c1","vm_id":"service-probe"}}}`,
			"a service principal":         `{"vms":{"vm-1":{"computer_id":"service:probe","vm_id":"vm-1"}}}`,
			"a service vm id in a record": `{"vms":{"vm-1":{"computer_id":"c1","vm_id":"service-x"}}}`,
			"kind service on a computer":  `{"vms":{"vm-1":{"computer_id":"c1","vm_id":"vm-1","kind":"service"}}}`,
		} {
			dir := t.TempDir()
			st := write(t, dir, "host-ops-state.json", body)
			if err := RefuseHomeWithServices(dir, nil, st); err == nil {
				t.Errorf("%s did not stop a home", name)
			}
		}
	})
	t.Run("a state file that cannot be read", func(t *testing.T) {
		dir := t.TempDir()
		st := write(t, dir, "host-ops-state.json", `{not json`)
		if err := RefuseHomeWithServices(dir, nil, st); err == nil {
			t.Fatal("an unparseable state file passed: it cannot prove there is no service")
		}
	})
	t.Run("a role flip with a running service", func(t *testing.T) {
		// A site that ran a service is flipped to home: its site state file, its
		// directory and its process are all there. Any one is enough.
		dir := t.TempDir()
		_ = os.Mkdir(filepath.Join(dir, "service-probe"), 0o755)
		st := write(t, dir, ".site-instructions.json", `{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service","phase":"running"}}}`)
		if err := RefuseHomeWithServices(dir, map[string][]int{"service-probe": {7}}, st); err == nil {
			t.Fatal("a flipped site with a running service started as home")
		}
		// After the operator stops the service, moves the directory away and the
		// record is gone, the same host starts.
		_ = os.RemoveAll(filepath.Join(dir, "service-probe"))
		_ = os.Remove(st)
		if err := RefuseHomeWithServices(dir, map[string][]int{}, st); err != nil {
			t.Fatalf("a host with the service removed still refused: %v", err)
		}
	})
}

func TestRefuseHomeCaseVariantsAndLiveKeys(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "SERVICE-probe"), 0o755)
	if err := RefuseHomeWithServices(dir, nil, ""); err == nil {
		t.Error("an upper-case service directory did not stop a home")
	}
	if err := RefuseHomeWithServices(t.TempDir(), map[string][]int{"Service-probe": {5}}, ""); err == nil {
		t.Error("an upper-case live service key did not stop a home")
	}
	d2 := t.TempDir()
	p := filepath.Join(d2, "s.json")
	_ = os.WriteFile(p, []byte(`{"vms":{"SERVICE-x":{"computer_id":"c1","vm_id":"SERVICE-x"}}}`), 0o600)
	if err := RefuseHomeWithServices(d2, nil, p); err == nil {
		t.Error("an upper-case record key did not stop a home")
	}
	// a record whose key is an ordinary VM id but whose principal is a service
	// principal in another case
	_ = os.WriteFile(p, []byte(`{"vms":{"vm-1":{"computer_id":"SERVICE:probe","vm_id":"vm-1"}}}`), 0o600)
	if err := RefuseHomeWithServices(d2, nil, p); err == nil {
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
	if err := RefuseHomeWithServices(locked, nil, ""); err == nil {
		t.Fatal("an unreadable state directory passed: it cannot prove there is no service")
	}
}

// With no state directory configured nothing is read: no path relative to the
// working directory is invented.
func TestHomeGuardOnThisHostDoesNothingWithoutAStateDir(t *testing.T) {
	cwd := t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "host-ops-state.json"), []byte(`{"vms":{"service-x":{"kind":"service"}}}`), 0o600)
	_ = os.Mkdir(filepath.Join(cwd, "service-x"), 0o755)
	old, _ := os.Getwd()
	defer os.Chdir(old)
	_ = os.Chdir(cwd)
	if err := homeGuardFor("", nil); err != nil {
		t.Fatalf("an empty state directory read the working directory: %v", err)
	}
	if err := homeGuardFor(cwd, nil); err == nil {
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

// The guard also reads the bound pairs and the epoch keys: a trace of a service
// with no record (or only its high-water mark) still stops a home.
func TestRefuseHomeBoundPairsAndEpochKeys(t *testing.T) {
	for name, body := range map[string]string{
		"bound key":          `{"bound":{"service-probe":"c1"}}`,
		"bound key, upper":   `{"bound":{"SERVICE-probe":"c1"}}`,
		"bound value":        `{"bound":{"vm-1":"service:probe"}}`,
		"bound value, upper": `{"bound":{"vm-1":"SERVICE:probe"}}`,
		"epoch key":          `{"epochs":{"service:probe":3}}`,
		"epoch key, upper":   `{"epochs":{"Service:probe":3}}`,
		"stop floor key":     `{"stop_floor":{"service:probe":3}}`,
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, "s.json")
		_ = os.WriteFile(p, []byte(body), 0o600)
		if err := RefuseHomeWithServices(dir, nil, p); err == nil {
			t.Errorf("%s did not stop a home", name)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "s.json")
	_ = os.WriteFile(p, []byte(`{"epochs":{"c1":3},"stop_floor":{"c1":1},"bound":{"vm-1":"c1"}}`), 0o600)
	if err := RefuseHomeWithServices(dir, nil, p); err != nil {
		t.Errorf("an ordinary state refused: %v", err)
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
	t.Setenv("VMCTL_RECORDS_DIR", "")
	t.Setenv("VMCTL_PRESSURE_RECLAIM_MODE", "active")
	dir := t.TempDir()
	var out, errb strings.Builder
	if code := runFenceAudit([]string{"--state-dir", dir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "home_role_would_refuse=no home_dirs_scanned=1") {
		t.Fatalf("code %d out %q", code, out.String())
	}
}
