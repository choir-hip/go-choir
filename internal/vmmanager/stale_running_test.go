package vmmanager

import (
	"os"
	"os/exec"
	"testing"
)

// A running entry is stale only when it has a PID, the PID is gone, and a
// readable process table shows no Firecracker for the VM: the manager then
// boots over it instead of answering with a guest that is gone (the drill of
// 2026-12-05 on Node A). Every doubt answers "not stale".
func TestARunningEntryIsStaleOnlyWhenEverySignAgrees(t *testing.T) {
	gone := func(int) bool { return true }
	there := func(int) bool { return false }
	none := map[string][]int{}
	some := map[string][]int{"vm1": {7}}
	other := map[string][]int{"vm2": {9}}
	running := &VMInstance{State: StateRunning, PID: 41}
	cases := []struct {
		name string
		inst *VMInstance
		live map[string][]int
		pid  func(int) bool
		want bool
	}{
		{"no process, pid gone", running, none, gone, true},
		{"only another VM's process", running, other, gone, true},
		{"its process is in the table", running, some, gone, false},
		{"the table cannot be read", running, nil, gone, false},
		{"its pid is there though the table shows none", running, none, there, false},
		{"an entry with no pid cannot be judged", &VMInstance{State: StateRunning}, none, gone, false},
		{"pending", &VMInstance{State: StatePending, PID: 41}, none, gone, false},
		{"stopped", &VMInstance{State: StateStopped, PID: 41}, none, gone, false},
		{"failed", &VMInstance{State: StateFailed, PID: 41}, none, gone, false},
		{"nil", nil, none, gone, false},
	}
	for _, c := range cases {
		scans := 0
		table := func() map[string][]int { scans++; return c.live }
		if got := runningEntryHasNoProcess(c.inst, "vm1", table, c.pid); got != c.want {
			t.Errorf("%s: stale = %v, want %v", c.name, got, c.want)
		}
		// The table is read only for a running entry whose PID is gone.
		wantScan := c.inst != nil && c.inst.State == StateRunning && c.inst.PID > 0 && c.pid(c.inst.PID)
		if (scans > 0) != wantScan {
			t.Errorf("%s: the process table was read %d times, want read=%v", c.name, scans, wantScan)
		}
	}
}

// deadPID is the PID of a process that has exited and been waited for.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skipf("cannot run a child process: %v", err)
	}
	return cmd.Process.Pid
}

func TestProcessGoneIsOnlyNoSuchProcess(t *testing.T) {
	if processGone(0) || processGone(-1) {
		t.Fatal("no pid is not a gone process")
	}
	if processGone(1) {
		t.Fatal("pid 1 is there (a process this one may not signal is not gone)")
	}
	if pid := deadPID(t); !processGone(pid) {
		t.Skipf("pid %d of an exited child is in use again", pid)
	}
}

func staleTestManager(t *testing.T) *Manager {
	t.Helper()
	cfg := DefaultManagerConfig()
	cfg.StateDir = t.TempDir()
	cfg.KernelImagePath = "/nonexistent/kernel"
	cfg.RootfsPath = "/nonexistent/rootfs"
	return NewManager(cfg)
}

// The boot itself: over a stale running entry it does not answer with that
// entry; it marks it, zeroes its PID and goes on to launch (which fails here:
// there is no Firecracker). Over a running entry whose process is there, or
// whose process table cannot be read, it answers with the entry and launches
// nothing, as before.
func TestBootReplacesAStaleRunningEntryAndOnlyThat(t *testing.T) {
	pid := deadPID(t)
	if !processGone(pid) {
		t.Skipf("pid %d of an exited child is in use again", pid)
	}
	const vm = "vm-stale-1"
	entry := func(m *Manager, p int) *VMInstance {
		inst := &VMInstance{Config: VMConfig{VMID: vm}, State: StateRunning, Healthy: true, PID: p}
		m.mu.Lock()
		m.vms[vm] = inst
		m.mu.Unlock()
		return inst
	}

	// Stale: the table is readable and empty, the PID is gone.
	m := staleTestManager(t)
	m.liveVMsForTest = func() map[string][]int { return map[string][]int{} }
	stale := entry(m, pid)
	if !m.RunningEntryIsStale(vm) {
		t.Fatal("the entry is not reported stale")
	}
	got, err := m.BootVM(VMConfig{VMID: vm})
	if got == stale {
		t.Fatal("the boot answered with the stale entry")
	}
	if err == nil {
		t.Fatal("the boot reported success with no Firecracker to launch: it did not go on to the launch")
	}
	if stale.State == StateRunning || stale.PID != 0 || stale.Healthy {
		t.Fatalf("the stale entry was left as running: %+v", stale)
	}

	// Its process is in the table: answered as before.
	m = staleTestManager(t)
	m.liveVMsForTest = func() map[string][]int { return map[string][]int{vm: {pid}} }
	live := entry(m, pid)
	if m.RunningEntryIsStale(vm) {
		t.Fatal("an entry whose process is in the table is reported stale")
	}
	if got, err := m.BootVM(VMConfig{VMID: vm}); err != nil || got != live || live.State != StateRunning || live.PID != pid {
		t.Fatalf("boot over a live running entry = %v, %v; entry %+v: want the entry, untouched", got, err, live)
	}

	// The table cannot be read: answered as before.
	m = staleTestManager(t)
	m.liveVMsForTest = func() map[string][]int { return nil }
	blind := entry(m, pid)
	if got, err := m.BootVM(VMConfig{VMID: vm}); err != nil || got != blind || blind.State != StateRunning {
		t.Fatalf("boot with an unreadable process table = %v, %v: want the entry, untouched", got, err)
	}

	// The PID is there (this test's own): answered as before.
	m = staleTestManager(t)
	m.liveVMsForTest = func() map[string][]int { return map[string][]int{} }
	mine := entry(m, os.Getpid())
	if got, err := m.BootVM(VMConfig{VMID: vm}); err != nil || got != mine || mine.State != StateRunning {
		t.Fatalf("boot over an entry whose pid is alive = %v, %v: want the entry, untouched", got, err)
	}

	// No entry at all asks nothing of the rule.
	if staleTestManager(t).RunningEntryIsStale("vm-unknown") {
		t.Fatal("an untracked VM is reported stale")
	}
}
