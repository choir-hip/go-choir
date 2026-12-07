package dbxtest

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// shortTmp is a directory with a path short enough for a unix socket.
func shortTmp(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "dbt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func alive(pid int) bool { return pid > 1 && syscall.Kill(pid, 0) == nil }

func postmasterPid(t *testing.T, dir string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "data", "postmaster.pid"))
	if err != nil {
		t.Fatalf("postmaster.pid: %v", err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		t.Fatalf("postmaster pid: %v", err)
	}
	return pid
}

func waitGone(t *testing.T, what string, pid int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if !alive(pid) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s (pid %d) still running after %v", what, pid, within)
}

// TestHelperCluster is the child of the kill tests: it starts a cluster, says
// where it is, and waits to be killed. It does nothing in a normal run.
func TestHelperCluster(t *testing.T) {
	if os.Getenv("DBXTEST_HELPER") != "1" {
		return // not a skip: a skip reads as a pass

	}
	c, err := startClusterFor(os.Getpid(), "1")
	if err != nil {
		t.Fatal(err)
	}
	_ = c
	os.Stdout.WriteString("READY " + c.Dir + "\n")
	time.Sleep(10 * time.Minute)
}

func startHelper(t *testing.T, extra ...string) (cmd *exec.Cmd, dir string, pg int) {
	t.Helper()
	args := append([]string{"-test.run=^TestHelperCluster$", "-test.v"}, extra...)
	cmd = exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "DBXTEST_HELPER=1", "TMPDIR="+shortTmp(t))
	cmd.Dir = t.TempDir()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "READY "); ok {
			dir = d
			break
		}
	}
	if dir == "" {
		t.Fatal("helper never reported a cluster")
	}
	pg = postmasterPid(t, dir)
	t.Cleanup(func() {
		if alive(pg) { // a failed assertion must not leave a server behind
			_ = syscall.Kill(pg, syscall.SIGINT)
		}
	})
	return cmd, dir, pg
}

func TestServerDoesNotOutliveAKilledTestProcess(t *testing.T) {
	cmd, dir, pg := startHelper(t)
	if !alive(pg) {
		t.Fatal("server not running before the kill")
	}
	_ = cmd.Process.Signal(syscall.SIGKILL) // no cleanup in the owner can run
	_ = cmd.Wait()
	waitGone(t, "postgres", pg, 20*time.Second)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("cluster directory still present after the owner died")
}

func TestServerDoesNotOutliveATimedOutTestProcess(t *testing.T) {
	// A -timeout expiry panics the test binary and exits it; the sleeping
	// helper test below is cut off by a one-second timeout.
	cmd, _, pg := startHelper(t, "-test.timeout=8s")
	_ = cmd.Wait() // exits on its own, with the timeout's panic
	waitGone(t, "postgres", pg, 20*time.Second)
}

func TestSweepLeavesForeignAndLiveOwnedAlone(t *testing.T) {
	root := t.TempDir()

	// 1. A directory that looks like a cluster but has no marker: foreign.
	foreign := filepath.Join(root, "pgtforeign")
	if err := os.MkdirAll(filepath.Join(foreign, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	sleeper := exec.Command("sleep", "300")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() }()
	os.WriteFile(filepath.Join(foreign, "data", "postmaster.pid"), []byte(strconv.Itoa(sleeper.Process.Pid)+"\n"), 0o600)

	// 2. A marked directory whose owner is alive (this process).
	live := filepath.Join(root, "pgtlive")
	os.MkdirAll(live, 0o700)
	os.WriteFile(filepath.Join(live, markerName),
		[]byte("owner_pid="+strconv.Itoa(os.Getpid())+"\nowner_start="+processStart(os.Getpid())+"\n"), 0o600)

	// 3. A marked directory whose owner is dead but whose pid file names a
	// process that is not a postgres on that directory: not ours to stop.
	deadOwner := exec.Command("true")
	_ = deadOwner.Run()
	notOurs := filepath.Join(root, "pgtnotours")
	os.MkdirAll(filepath.Join(notOurs, "data"), 0o700)
	os.WriteFile(filepath.Join(notOurs, markerName),
		[]byte("owner_pid="+strconv.Itoa(deadOwner.Process.Pid)+"\nowner_start=Thu Jan  1 00:00:00 1970\n"), 0o600)
	os.WriteFile(filepath.Join(notOurs, "data", "postmaster.pid"), []byte(strconv.Itoa(sleeper.Process.Pid)+"\n"), 0o600)

	if removed := SweepStale(root); len(removed) != 0 {
		t.Fatalf("sweeper removed %v, want nothing", removed)
	}
	for _, d := range []string{foreign, live, notOurs} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s was removed", d)
		}
	}
	if !alive(sleeper.Process.Pid) {
		t.Fatal("sweeper stopped a process that is not a test postgres")
	}
}

func TestSweepStopsAStaleClusterOfOurs(t *testing.T) {
	root := shortTmp(t)
	t.Setenv("TMPDIR", root)
	owner := exec.Command("sleep", "300")
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Process.Kill(); _ = owner.Wait() }()
	// A long poll, and the watchdog killed outright: only the sweeper is left.
	c, err := startClusterFor(owner.Process.Pid, "300")
	if err != nil {
		t.Fatal(err)
	}
	pg := postmasterPid(t, c.Dir)
	t.Cleanup(func() {
		if alive(pg) {
			_ = syscall.Kill(pg, syscall.SIGINT)
		}
	})
	if got := SweepStale(root); len(got) != 0 {
		t.Fatalf("swept a cluster with a live owner: %v", got)
	}
	_ = syscall.Kill(c.Watchdog, syscall.SIGKILL)
	_ = c.cmd.Wait()
	_ = owner.Process.Kill()
	_ = owner.Wait()
	if !alive(pg) {
		t.Fatal("postgres died with its watchdog; the sweeper has nothing to prove")
	}
	removed := SweepStale(root)
	if len(removed) != 1 || removed[0] != c.Dir {
		t.Fatalf("removed %v, want [%s]", removed, c.Dir)
	}
	waitGone(t, "postgres", pg, 5*time.Second)
}

func TestMissingServerFailsRatherThanSkips(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := startClusterFor(os.Getpid(), "1"); err == nil {
		t.Fatal("start succeeded with no initdb on PATH")
	}
}

// The watchdog compares the owner's start time as ps prints it (padded, with
// a double space in a one-digit day); a mismatch stopped live servers.
func TestWatchdogKeepsAServerWhoseOwnerLives(t *testing.T) {
	t.Setenv("TMPDIR", shortTmp(t))
	c, err := startClusterFor(os.Getpid(), "1")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	pg := postmasterPid(t, c.Dir)
	time.Sleep(4 * time.Second)
	if !alive(pg) {
		t.Fatal("watchdog stopped a server whose owner is alive")
	}
}
