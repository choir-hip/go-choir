package vmmanager

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// startFakeFirecracker starts a process that looks like a VM's Firecracker the
// way a real one does: argv[0] is a program named firecracker, followed by
// `--id <vm>`. It is this test binary under a symlink named firecracker, which
// runs TestFakeFirecrackerHelper and waits. (A shell script under that name
// shows /bin/sh at argv[0], which no real launch does.) Linux only.
func startFakeFirecracker(t *testing.T, vmID string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	fc := filepath.Join(t.TempDir(), "firecracker")
	if err := os.Symlink(os.Args[0], fc); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(fc, "-test.run=^TestFakeFirecrackerHelper$", "--", "--id", vmID)
	cmd.Env = append(os.Environ(), "FAKE_FIRECRACKER_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for deadline := time.Now().Add(5 * time.Second); !firecrackerCmdlineMatchesVM(cmd.Process.Pid, vmID); {
		if time.Now().After(deadline) {
			t.Fatalf("fake firecracker for %s never exec'd", vmID)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cmd
}

func TestFakeFirecrackerHelper(t *testing.T) {
	if os.Getenv("FAKE_FIRECRACKER_HELPER") != "1" {
		return
	}
	time.Sleep(time.Minute)
}

// The pure matcher, over every form (runs everywhere, no /proc).
func TestFirecrackerVMIDFromArgsForEveryRealForm(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"direct, pinned path", []string{"/nix/store/x-firecracker/bin/firecracker", "--api-sock", "/s", "--id", "vm-a", "--config-file", "/c"}, "vm-a"},
		{"direct, bare name", []string{"firecracker", "--id", "vm-a"}, "vm-a"},
		{"direct, --id=", []string{"/usr/bin/firecracker", "--id=vm-a"}, "vm-a"},
		{"jailed exec", []string{"/firecracker", "--id", "vm-a", "--start-time-us", "1"}, "vm-a"},
		{"a next-build name", []string{"/opt/firecracker-next/firecracker", "--id", "vm-a"}, "vm-a"},
		{"the jailer itself", []string{"/usr/bin/jailer", "--id", "vm-a", "--exec-file", "/nix/store/x-firecracker/bin/firecracker"}, ""},
		{"an interpreter running a script named firecracker", []string{"/bin/sh", "/tmp/firecracker", "--id", "vm-a"}, ""},
		{"a shell that names firecracker later", []string{"/bin/sh", "-c", "/usr/bin/firecracker", "--id", "vm-a"}, ""},
		{"no id", []string{"/usr/bin/firecracker", "--api-sock", "/s"}, ""},
		{"id flag last", []string{"/usr/bin/firecracker", "--id"}, ""},
		{"empty", nil, ""},
		{"a program in a firecracker-named directory", []string{"/opt/firecracker-tools/sleep", "--id", "vm-a"}, ""},
		// Contains, not equality, as the live view always did: the launched build's
		// name is configured (VM_FIRECRACKER_NEXT_*), and only the jailed binary is
		// required to be named like the direct one, so an exact basename is not
		// safe to demand.
		{"a binary whose name contains firecracker", []string{"/opt/bin/firecracker-helper", "--id", "vm-a"}, "vm-a"},
		{"a jailer whose name contains firecracker", []string{"/opt/bin/firecracker-jailer", "--id", "vm-a", "--exec-file", "/x/firecracker"}, ""},
		{"a suffix id", []string{"/usr/bin/firecracker", "--id", "xvm-a"}, "xvm-a"},
		// VM ids never carry spaces (they are file and tap names); the value is
		// trimmed, so surrounding space around an id is not another id.
		{"padded id value", []string{"/usr/bin/firecracker", "--id= vm-a "}, "vm-a"},
	}
	for _, c := range cases {
		if got := firecrackerVMIDFromArgs(c.args); got != c.want {
			t.Errorf("%s: id = %q, want %q", c.name, got, c.want)
		}
		raw := []byte(strings.Join(c.args, "\x00"))
		if got := firecrackerVMIDFromCmdline(raw); got != c.want {
			t.Errorf("%s: live view = %q, want %q", c.name, got, c.want)
		}
		if match := firecrackerCmdlineBytesMatchVM(raw, "vm-a"); match != (c.want == "vm-a") {
			t.Errorf("%s: matcher = %v", c.name, match)
		}
	}
	// Whole-id comparison: a prefix or a longer id is another VM.
	raw := []byte(strings.Join([]string{"/usr/bin/firecracker", "--id", "vm-a1"}, "\x00"))
	if firecrackerCmdlineBytesMatchVM(raw, "vm-a") || !firecrackerCmdlineBytesMatchVM(raw, "vm-a1") {
		t.Error("the id is not compared whole")
	}
}

// The jailer term of the matcher cannot fire on a real jailed Firecracker: its
// argv is "/firecracker --id <vm> <timing flags> <jailFirecrackerLaunchArgs>",
// which carries no --exec-file (that is the jailer's own flag) and whose
// argv[0] is not a jailer.
func TestAJailedFirecrackersArgvIsNeverTakenForTheJailer(t *testing.T) {
	for _, api := range []bool{true, false} {
		args := append([]string{"/firecracker", "--id", "vm-a", "--start-time-us", "1", "--start-time-cpu-us", "2", "--parent-cpu-time-us", "3"}, jailFirecrackerLaunchArgs(api)...)
		if isJailerCmdline(args) {
			t.Fatalf("a jailed firecracker (api %v) reads as the jailer: %v", api, args)
		}
		if got := firecrackerVMIDFromArgs(args); got != "vm-a" {
			t.Fatalf("jailed firecracker (api %v) id = %q", api, got)
		}
	}
	restore := append([]string{"/firecracker", "--id", "vm-a"}, jailFirecrackerRestoreArgs()...)
	if isJailerCmdline(restore) || firecrackerVMIDFromArgs(restore) != "vm-a" {
		t.Fatalf("jailed restore form: %v", restore)
	}
}
