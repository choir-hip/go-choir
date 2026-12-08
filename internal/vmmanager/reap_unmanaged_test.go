package vmmanager

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A site's reconcile reaps a cut start with the manager's table EMPTY (a
// restart). ReapUnmanagedVM is parameterized by the one VM id: two live
// firecracker-named processes, `vm1` and `vm10`, and only vm1's is signalled
// (Linux: it reads /proc; skipped elsewhere).
func TestReapUnmanagedVMSignalsOnlyTheNamedVMWithAnEmptyTable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	dir := t.TempDir()
	fc := filepath.Join(dir, "firecracker")
	if err := os.Symlink(os.Args[0], fc); err != nil {
		t.Fatal(err)
	}
	start := func(id string) *exec.Cmd {
		c := exec.Command(fc, "-test.run=TestReapHelperProcess", "--", "--id", id)
		c.Env = append(os.Environ(), "REAP_HELPER=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
		return c
	}
	a, b := start("vm1"), start("vm10")
	// wait until both show their argv in /proc
	deadline := time.Now().Add(5 * time.Second)
	for len(firecrackerPIDsForVM("vm1")) == 0 || len(firecrackerPIDsForVM("vm10")) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("helpers not visible: %v %v", firecrackerPIDsForVM("vm1"), firecrackerPIDsForVM("vm10"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	m := balloonTestManager(t, nil) // empty VM table, as after a restart
	done := make(chan error, 1)
	go func() { done <- a.Wait() }()
	if err := m.ReapUnmanagedVM("vm1"); err != nil {
		t.Fatalf("reap vm1: %v", err)
	}
	<-done
	if _, err := os.Stat("/proc/" + strconv.Itoa(b.Process.Pid)); err != nil {
		t.Fatalf("vm10's process was signalled: %v", err)
	}
	if got := firecrackerPIDsForVM("vm10"); len(got) != 1 {
		t.Fatalf("vm10 pids = %v", got)
	}
}

func TestReapHelperProcess(t *testing.T) {
	if os.Getenv("REAP_HELPER") != "1" || !strings.Contains(strings.Join(os.Args, " "), "--id") {
		return
	}
	time.Sleep(time.Minute)
}
