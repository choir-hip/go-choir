//go:build unix

package handoff

// The host lock tests (failure 8). flock(2) and close-on-exec behave the same on
// darwin and Linux, so these run on this Mac; the wrapper-compatibility test
// that runs the flock(1) program is skipped where the program is absent
// (darwin has none).

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperProcess is not a test: it is the child the lock tests start.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("HANDOFF_HELPER")
	if mode == "" {
		return
	}
	path := os.Getenv("HANDOFF_PATH")
	switch mode {
	case "hold", "hold-child", "hold-sh":
		l, err := AcquireLock(path, 0)
		if err != nil {
			fmt.Println("error", err)
			os.Exit(2)
		}
		_ = l
		pid := 0
		switch mode {
		case "hold-child":
			c := exec.Command("sleep", "60")
			if err := c.Start(); err != nil {
				fmt.Println("error", err)
				os.Exit(2)
			}
			pid = c.Process.Pid
		case "hold-sh":
			// a shell and its background child, as a host operation's scripts would start
			c := exec.Command("sh", "-c", "sleep 60 & echo $!; wait")
			out, _ := c.StdoutPipe()
			if err := c.Start(); err != nil {
				fmt.Println("error", err)
				os.Exit(2)
			}
			line, _ := bufio.NewReader(out).ReadString('\n')
			pid, _ = strconv.Atoi(strings.TrimSpace(line))
		}
		fmt.Println("locked", pid)
		time.Sleep(time.Minute)
	case "leak":
		// the mutant: the descriptor is handed to a child on purpose
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			os.Exit(2)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			os.Exit(2)
		}
		c := exec.Command("sleep", "60")
		c.ExtraFiles = []*os.File{f}
		if err := c.Start(); err != nil {
			os.Exit(2)
		}
		fmt.Println("locked", c.Process.Pid)
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func startHelper(t *testing.T, mode, path string) (*exec.Cmd, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), "HANDOFF_HELPER="+mode, "HANDOFF_PATH="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "locked") {
		t.Fatalf("helper %s said %q (%v)", mode, line, err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "locked")))
	return cmd, pid
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func killOwn(t *testing.T, pid int) {
	if pid > 0 {
		syscall.Kill(pid, syscall.SIGKILL)
	}
}

func TestLockExcludes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.lock")
	l, err := AcquireLock(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ce, err := l.CloseOnExec(); err != nil || !ce {
		t.Fatalf("the lock's descriptor is not close-on-exec: %v %v", ce, err)
	}
	if held, err := LockHeld(path); runtime.GOOS == "linux" && (!held || err != nil) || runtime.GOOS != "linux" && !errors.Is(err, ErrLockUnknown) {
		t.Fatalf("LockHeld: %v %v", held, err)
	}
	if _, err := AcquireLock(path, 0); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("a second taker with no wait: %v", err)
	}
	start := time.Now()
	if _, err := AcquireLock(path, 150*time.Millisecond); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("a second taker with a wait: %v", err)
	}
	if d := time.Since(start); d < 140*time.Millisecond || d > 2*time.Second {
		t.Fatalf("the wait was %v, not bounded near 150ms", d)
	}
	// a taker that waits gets it when the holder lets go
	done := make(chan error, 1)
	go func() {
		l2, err := AcquireLock(path, 5*time.Second)
		if err == nil {
			l2.Close()
		}
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	l.Close()
	if err := <-done; err != nil {
		t.Fatalf("the waiter: %v", err)
	}
	if held, _ := LockHeld(path); held {
		t.Fatal("held after every close")
	}
	if held, err := LockHeld(path + ".none"); held || (err != nil && !errors.Is(err, ErrLockUnknown)) {
		t.Fatalf("a lock file that does not exist: %v %v", held, err)
	}
}

func TestLockFreedBySIGKILL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.lock")
	cmd, _ := startHelper(t, "hold", path)
	if _, err := AcquireLock(path, 0); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("the helper does not hold it: %v", err)
	}
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	l, err := AcquireLock(path, time.Second)
	if err != nil {
		t.Fatalf("the kernel did not free the lock of a killed holder: %v", err)
	}
	l.Close()
}

// TestLockNotInheritedByChildren is the second half of measurement line 10: a killed operation's children do not hold the lock.
func TestLockNotInheritedByChildren(t *testing.T) {
	for _, mode := range []string{"hold-child", "hold-sh"} {
		path := filepath.Join(t.TempDir(), "gate.lock")
		cmd, child := startHelper(t, mode, path)
		if child <= 0 || !alive(child) {
			t.Fatalf("%s: no child", mode)
		}
		t.Cleanup(func() { killOwn(t, child) })
		cmd.Process.Signal(syscall.SIGKILL)
		cmd.Wait()
		if !alive(child) {
			t.Fatalf("%s: the child died with its parent: the test proves nothing", mode)
		}
		l, err := AcquireLock(path, time.Second)
		if err != nil {
			t.Fatalf("%s: a child of the killed holder keeps the lock: %v", mode, err)
		}
		l.Close()
	}
}

// TestLockLeakIsDetected: the same test with a descriptor deliberately handed on fails, so the one above is not vacuous.
func TestLockLeakIsDetected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.lock")
	cmd, child := startHelper(t, "leak", path)
	t.Cleanup(func() { killOwn(t, child) })
	cmd.Process.Signal(syscall.SIGKILL)
	cmd.Wait()
	if _, err := AcquireLock(path, 100*time.Millisecond); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("a child that was handed the descriptor does not keep the lock: %v", err)
	}
	killOwn(t, child)
	for i := 0; i < 100 && alive(child); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if l, err := AcquireLock(path, time.Second); err != nil {
		t.Fatalf("after the child ended: %v", err)
	} else {
		l.Close()
	}
}

// TestLockIsTheWrappers: the library takes the file the deploy wrapper takes, the way it takes it.
func TestLockIsTheWrappers(t *testing.T) {
	data, err := os.ReadFile("../../scripts/node-b-ci-gate")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	var floor string
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, "floor_file=") {
			floor = strings.Trim(strings.TrimPrefix(line, "floor_file="), `"`)
		}
	}
	if floor == "" || floor+".lock" != DefaultLockPath {
		t.Fatalf("the wrapper's lock is %q.lock, the library's default is %q", floor, DefaultLockPath)
	}
	if !strings.Contains(s, `exec 9>>"${floor_file}.lock"`) || !strings.Contains(s, "flock -x") {
		t.Fatal("the wrapper no longer opens the lock file for append and takes an exclusive flock: read it again")
	}
	fl, err := exec.LookPath("flock")
	if err != nil {
		t.Skip("no flock(1) on this host (darwin): the wrapper's own program was not run against the library's lock")
	}
	path := filepath.Join(t.TempDir(), "gate.lock")
	l, err := AcquireLock(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(fl, "-x", "-n", path, "true").Run(); err == nil {
		t.Fatal("flock(1) took a lock the library holds")
	}
	l.Close()
	cmd := exec.Command("bash", "-c", fmt.Sprintf(`exec 9>>%q; flock -x -n 9 && echo locked && sleep 5`, path))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); !strings.HasPrefix(line, "locked") {
		t.Fatalf("the wrapper's shell did not take the lock: %q", line)
	}
	if _, err := AcquireLock(path, 0); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("the library took a lock the wrapper's shell holds: %v", err)
	}
}

// a refusal, and a Lock closed after success, leave the caller's descriptor open and the same file (no GC involved)
func TestLockFromDescriptorLeavesTheCallersDescriptor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.lock")
	held, err := AcquireLock(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	open := func(p string) *os.File {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	same := func(name string, f *os.File, want syscall.Stat_t) {
		t.Helper()
		var got syscall.Stat_t
		if err := syscall.Fstat(int(f.Fd()), &got); err != nil {
			t.Errorf("%s: the caller's descriptor is closed: %v", name, err)
			return
		}
		if got.Dev != want.Dev || got.Ino != want.Ino {
			t.Errorf("%s: the caller's descriptor is another file now", name)
		}
	}
	stat := func(f *os.File) (st syscall.Stat_t) { syscall.Fstat(int(f.Fd()), &st); return }

	// not the lock file
	other := open(filepath.Join(t.TempDir(), "other"))
	defer other.Close()
	if _, err := LockFromDescriptor(int(other.Fd()), path); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("another file: %v", err)
	}
	same("another file", other, stat(other))
	// the lock file, nobody holds it through this descriptor (held elsewhere)
	g := open(path)
	defer g.Close()
	if _, err := LockFromDescriptor(int(g.Fd()), path); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("held elsewhere: %v", err)
	}
	same("held elsewhere", g, stat(g))
	// a lock file nobody holds
	free := filepath.Join(t.TempDir(), "free.lock")
	fr := open(free)
	defer fr.Close()
	if _, err := LockFromDescriptor(int(fr.Fd()), free); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("unheld: %v", err)
	}
	same("unheld", fr, stat(fr))
	// the lock file cannot be opened
	if _, err := LockFromDescriptor(int(fr.Fd()), filepath.Join(t.TempDir(), "missing")); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("missing: %v", err)
	}
	same("missing", fr, stat(fr))
	// a descriptor that is not open, and one below 3
	if _, err := LockFromDescriptor(9999, path); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("closed fd: %v", err)
	}
	if _, err := LockFromDescriptor(2, path); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("low fd: %v", err)
	}
	// success: the Lock's own descriptor is close-on-exec and closing it leaves the caller's open and the lock held
	h2 := filepath.Join(t.TempDir(), "h2.lock")
	owner, err := AcquireLock(h2, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	of := owner.f
	want := stat(of)
	l, err := LockFromDescriptor(int(of.Fd()), h2)
	if err != nil {
		t.Fatal(err)
	}
	if ce, err := l.CloseOnExec(); err != nil || !ce {
		t.Errorf("the duplicate is not close-on-exec: %v %v", ce, err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	same("after Lock.Close", of, want)
	if _, err := AcquireLock(h2, 0); !errors.Is(err, ErrLockBusy) {
		t.Errorf("the lock was released by closing the duplicate: %v", err)
	}
}
