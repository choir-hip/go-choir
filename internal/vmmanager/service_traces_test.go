package vmmanager

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// S5b1: a stopped service's directory is left alone by the two sweeps of a
// host's computer directories. (Removing the serviceLikeDirName skip fails the
// snapshot case: the committed snapshot directory is removed.)
func TestSweepsLeaveAServiceDirectoryAlone(t *testing.T) {
	cfg := DefaultManagerConfig()
	cfg.StateDir = shortStateDir(t)
	mgr := NewManager(cfg)
	svc := filepath.Join(cfg.StateDir, "service-probe")
	if err := os.MkdirAll(filepath.Join(svc, snapshotDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc, "data.img"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if removed := mgr.SweepOrphanSnapshots(func(string) bool { return false }); len(removed) != 0 {
		t.Fatalf("the snapshot sweep removed %v", removed)
	}
	// an unreadable service directory does not make the quarantine sweep fail
	if os.Geteuid() != 0 {
		locked := filepath.Join(cfg.StateDir, "service-locked")
		if err := os.Mkdir(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
	}
	if n, err := mgr.PruneRecoveryQuarantines(cfg.StateDir, 1); err != nil || n != 0 {
		t.Fatalf("the quarantine sweep: %d %v", n, err)
	}
	for _, p := range []string{filepath.Join(svc, snapshotDirName), filepath.Join(svc, "data.img")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

// The scan result is typed: the zero value is "not scanned", and a scan of a
// process table that cannot be read is an error, never "none".
func TestScanVMMProcessesNeverReadsDoubtAsNone(t *testing.T) {
	var zero ProcessScan
	if zero.Scanned() || len(zero.IDs()) != 0 {
		t.Fatal("the zero ProcessScan claims a scan")
	}
	mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
	mgr.procRoot = filepath.Join(t.TempDir(), "absent")
	if s, err := mgr.ScanVMMProcesses(); err == nil || s.Scanned() {
		t.Fatalf("an absent /proc scanned: %v", err)
	}
	root := t.TempDir()
	mgr.procRoot = root
	if s, err := mgr.ScanVMMProcesses(); err != nil || !s.Scanned() || len(s.IDs()) != 0 {
		t.Fatalf("an empty readable /proc: %v %v", s, err)
	}
	// a process whose command line cannot be read (here: not a file, so the
	// read fails with a non-ENOENT error even for root) is doubt, not "not a VM"
	if err := os.MkdirAll(filepath.Join(root, "77", "cmdline"), 0o755); err != nil {
		t.Fatal(err)
	}
	if s, err := mgr.ScanVMMProcesses(); err == nil || s.Scanned() {
		t.Fatalf("an unreadable command line was read as none: %v", err)
	}
	if err := os.Remove(filepath.Join(root, "77", "cmdline")); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "77"), 0o755)
	// a jailer counts, a firecracker counts, any other process does not
	if err := os.WriteFile(filepath.Join(root, "77", "cmdline"), []byte("/bin/jailer\x00--id\x00service-probe\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "78"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "78", "cmdline"), []byte("/bin/sleep\x0030\x00"), 0o600)
	s, err := mgr.ScanVMMProcesses()
	if err != nil || len(s.IDs()) != 1 || s.IDs()[0] != "service-probe" {
		t.Fatalf("%v %v", s.IDs(), err)
	}
	if down, err := mgr.ServiceNotRunning("probe"); err != nil || down {
		t.Fatalf("a live jailer was proven down: %v %v", down, err)
	}
}

// ServiceNotRunning removes nothing, and a witness that cannot be read is doubt.
func TestServiceNotRunningClearsNothingAndReadsDoubtAsDoubt(t *testing.T) {
	mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
	root := t.TempDir()
	mgr.procRoot = root
	dir := filepath.Join(mgr.cfg.StateDir, "service-probe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	w := filepath.Join(dir, serviceWitnessFile)
	if err := os.WriteFile(w, []byte(`{"pid":5,"start_ticks":9,"boot_id":"gone"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.bootIDFn = func() (string, error) { return "now", nil } // a witness from before a reboot: that process is gone
	if down, err := mgr.ServiceNotRunning("probe"); err != nil || !down {
		t.Fatalf("a witness from before a reboot: %v %v", down, err)
	}
	if _, err := os.Stat(w); err != nil {
		t.Fatalf("ServiceNotRunning removed the witness: %v", err)
	}
	if err := os.WriteFile(w, []byte(`{corrupt`), 0o600); err != nil {
		t.Fatal(err)
	}
	if down, err := mgr.ServiceNotRunning("probe"); err == nil || down {
		t.Fatalf("a corrupt witness was read as down: %v %v", down, err)
	}
}

// The witness cases of the proof of down, in one boot: the launched process is
// gone, it is alive, and its pid was reused by another process (a different
// start time). Only the first and last are down.
func TestServiceNotRunningWitnessCases(t *testing.T) {
	mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
	mgr.procRoot = t.TempDir() // an empty process table: only the witness speaks
	dir := filepath.Join(mgr.cfg.StateDir, "service-probe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, serviceWitnessFile), []byte(`{"pid":5,"start_ticks":900,"boot_id":"b1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.bootIDFn = func() (string, error) { return "b1", nil }
	for name, c := range map[string]struct {
		ticks func(int) (uint64, error)
		down  bool
		err   bool
	}{
		"the pid is gone":               {func(int) (uint64, error) { return 0, os.ErrNotExist }, true, false},
		"the same process is alive":     {func(int) (uint64, error) { return 900, nil }, false, false},
		"the pid was reused":            {func(int) (uint64, error) { return 901, nil }, true, false},
		"the start time cannot be read": {func(int) (uint64, error) { return 0, os.ErrPermission }, false, true},
	} {
		mgr.procStartTicksFn = c.ticks
		down, err := mgr.ServiceNotRunning("probe")
		if down != c.down || (err != nil) != c.err {
			t.Errorf("%s: down=%v err=%v", name, down, err)
		}
	}
	// the witness is never cleared by the read-only proof
	if _, err := os.Stat(filepath.Join(dir, serviceWitnessFile)); err != nil {
		t.Fatalf("the witness was removed: %v", err)
	}
}

// The default constructor reads the real /proc: a regression of the default
// (an empty or test root) would make the home guard pass every host.
func TestDefaultManagerReadsTheRealProcessTable(t *testing.T) {
	mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
	if mgr.procRootDir() != "/proc" {
		t.Fatalf("the default process root is %q", mgr.procRootDir())
	}
	if _, err := os.ReadDir("/proc"); err != nil {
		if s, serr := mgr.ScanVMMProcesses(); serr == nil || s.Scanned() {
			t.Fatal("a host with no /proc scanned")
		}
		return
	}
	if s, err := mgr.ScanVMMProcesses(); err != nil || !s.Scanned() {
		t.Fatalf("the real /proc was not scanned: %v", err)
	}
}

// A pid that exits between the listing and the read of its command line is
// skipped (not an error); a permission error on a live entry still refuses
// (TestScanVMMProcessesNeverReadsDoubtAsNone).
func TestScanSkipsAPidThatVanished(t *testing.T) {
	mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
	root := t.TempDir()
	mgr.procRoot = root
	if err := os.MkdirAll(filepath.Join(root, "99"), 0o755); err != nil { // no cmdline file: it exited
		t.Fatal(err)
	}
	if s, err := mgr.ScanVMMProcesses(); err != nil || !s.Scanned() || len(s.IDs()) != 0 {
		t.Fatalf("a vanished pid: %v %v", s.IDs(), err)
	}
}

// The exact command lines the site's launcher produces (realFirecrackerArgv and
// realJailerArgv, service_review_test.go: the jailer prepends --id to
// Firecracker's own arguments and execs it, so a launched Firecracker's argv
// carries --id itself): each is found by the scan, and with no witness and no pid
// file the service is NOT proven down while either runs.
func TestRealLauncherCommandLinesAreFoundWithNoWitness(t *testing.T) {
	for name, argv := range map[string]string{"firecracker": realFirecrackerArgv, "jailer": realJailerArgv} {
		mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
		root := t.TempDir()
		mgr.procRoot = root
		if err := os.MkdirAll(filepath.Join(root, "321"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "321", "cmdline"), []byte(fmt.Sprintf(argv, "service-probe")), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := mgr.ScanVMMProcesses()
		if err != nil || len(s.IDs()) != 1 || s.IDs()[0] != "service-probe" {
			t.Fatalf("%s: %v %v", name, s.IDs(), err)
		}
		if down, err := mgr.ServiceNotRunning("probe"); err != nil || down {
			t.Fatalf("%s with no witness and no pid file was proven down: %v %v", name, down, err)
		}
		// a wrapper in front of the program does not hide it
		wrapped := "/usr/bin/env\x00" + fmt.Sprintf(argv, "service-probe")
		_ = os.WriteFile(filepath.Join(root, "321", "cmdline"), []byte(wrapped), 0o600)
		if s, err := mgr.ScanVMMProcesses(); err != nil || len(s.IDs()) != 1 {
			t.Fatalf("%s behind a wrapper: %v %v", name, s.IDs(), err)
		}
	}
}

// A witness with an empty boot id or start time is corrupt: doubt, never "another boot".
func TestServiceNotRunningEmptyWitnessFieldsAreDoubt(t *testing.T) {
	for _, body := range []string{`{"pid":5,"start_ticks":9,"boot_id":""}`, `{"pid":5,"start_ticks":0,"boot_id":"b"}`, `{"pid":0,"start_ticks":9,"boot_id":"b"}`} {
		mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
		mgr.procRoot = t.TempDir()
		dir := filepath.Join(mgr.cfg.StateDir, "service-probe")
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, serviceWitnessFile), []byte(body), 0o600)
		mgr.bootIDFn = func() (string, error) { return "b", nil }
		if down, err := mgr.ServiceNotRunning("probe"); err == nil || down {
			t.Errorf("%s was read as down: %v %v", body, down, err)
		}
	}
}

// A scan that comes back with no table is an error, not an empty scan.
func TestScanWithANilTableIsAnError(t *testing.T) {
	mgr := NewManager(ManagerConfig{StateDir: t.TempDir()})
	mgr.liveVMsForTest = func() map[string][]int { return nil }
	if s, err := mgr.ScanVMMProcesses(); err == nil || s.Scanned() {
		t.Fatalf("a nil table scanned: %v", err)
	}
	mgr.liveVMsForTest = func() map[string][]int { return map[string][]int{} }
	if s, err := mgr.ScanVMMProcesses(); err != nil || !s.Scanned() {
		t.Fatalf("an empty table: %v", err)
	}
}
