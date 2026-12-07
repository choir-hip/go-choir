package dbxtest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

// markerName is written first in every cluster directory this package makes.
// It is the only thing the sweeper trusts: a directory without it is never
// touched.
const markerName = "choir-test-cluster"

// watchdogScript runs postgres in the foreground of a supervising shell and
// stops it, then removes the cluster directory, when the owner process is gone
// (or its pid now belongs to another process: the start time changed), when
// postgres exits, or when the shell is told to stop. macOS has no
// PR_SET_PDEATHSIG, and the owner may be killed with SIGKILL, so the owner
// cannot be the one to stop it; the shell is its own session and polls.
//
// args: owner pid, owner start time, poll seconds, directory, data directory,
// then postgres arguments.
const watchdogScript = `
owner=$1; start=$2; poll=$3; dir=$4; data=$5; shift 5
postgres -D "$data" "$@" >"$dir/log" 2>&1 </dev/null &
pg=$!
stop() {
	kill -INT "$pg" 2>/dev/null
	i=0
	while kill -0 "$pg" 2>/dev/null && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
	kill -KILL "$pg" 2>/dev/null
	wait "$pg" 2>/dev/null
	rm -rf "$dir"
	exit 0
}
trap stop TERM INT HUP
while kill -0 "$pg" 2>/dev/null; do
	kill -0 "$owner" 2>/dev/null || break
	[ "$(echo $(ps -o lstart= -p "$owner" 2>/dev/null))" = "$start" ] || break
	sleep "$poll"
done
stop
`

// Cluster is a running throwaway server.
type Cluster struct {
	DSN      string
	Dir      string // holds the marker, the socket and the log
	Watchdog int    // pid of the supervising shell
	cmd      *exec.Cmd
}

// Stop asks the watchdog to shut the server down and waits for it.
func (c *Cluster) Stop() {
	if c.cmd == nil || c.cmd.Process == nil {
		return
	}
	_ = c.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = c.cmd.Process.Kill()
	}
	_ = os.RemoveAll(c.Dir)
}

// processStart returns the process's start time as ps prints it, or "" when
// no such process exists. It is the same on macOS and Linux.
func processStart(pid int) string {
	out, err := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	// One space between fields: ps pads, and the shell watchdog compares the
	// same value with its whitespace collapsed.
	return strings.Join(strings.Fields(string(out)), " ")
}

func startClusterFor(owner int, poll string) (*Cluster, error) {
	initdb, err := exec.LookPath("initdb")
	if err != nil {
		return nil, fmt.Errorf("initdb not on PATH: %w", err)
	}
	if _, err := exec.LookPath("postgres"); err != nil {
		return nil, fmt.Errorf("postgres not on PATH: %w", err)
	}
	ownerStart := processStart(owner)
	if ownerStart == "" {
		return nil, fmt.Errorf("owner process %d is not running", owner)
	}
	// Unix socket paths are limited to ~100 bytes; use a short dir.
	dir, err := os.MkdirTemp("", "pgt")
	if err != nil {
		return nil, err
	}
	marker := fmt.Sprintf("owner_pid=%d\nowner_start=%s\n", owner, ownerStart)
	if err := os.WriteFile(filepath.Join(dir, markerName), []byte(marker), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	fail := func(err error) (*Cluster, error) {
		err = explain(err, dir)
		_ = os.RemoveAll(dir)
		return nil, err
	}
	data := filepath.Join(dir, "data")
	out, err := exec.Command(initdb, "-D", data, "-U", "postgres", "-A", "trust", "--no-sync", "-E", "UTF8", "--locale=C").CombinedOutput()
	if err != nil {
		return fail(fmt.Errorf("initdb: %v: %s", err, lastLine(out)))
	}
	args := []string{"-c", watchdogScript, "watchdog", strconv.Itoa(owner), ownerStart, poll, dir, data,
		"-k", dir, "-c", "listen_addresses=", "-c", "fsync=off", "-c", "synchronous_commit=off",
		"-c", "full_page_writes=off", "-c", "max_connections=200"}
	cmd := exec.Command("sh", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("start watchdog: %w", err))
	}
	c := &Cluster{
		DSN:      fmt.Sprintf("host=%s user=postgres dbname=postgres sslmode=disable", dir),
		Dir:      dir,
		Watchdog: cmd.Process.Pid,
		cmd:      cmd,
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		db, err := dbx.OpenPostgres(c.DSN, dbx.PGOptions{MaxOpenConns: 1})
		if err == nil {
			perr := db.PingContext(context.Background())
			_ = db.Close()
			if perr == nil {
				return c, nil
			}
		}
		if syscall.Kill(cmd.Process.Pid, 0) != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	err = explain(fmt.Errorf("postgres did not accept connections"), dir)
	c.Stop()
	return nil, err
}

// explain names the cause when the server's log says it ran out of System V
// shared memory or semaphores, which is what a pile of leaked servers does.
func explain(err error, dir string) error {
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	l := strings.ToLower(err.Error() + " " + string(log))
	if strings.Contains(l, "shared memory") || strings.Contains(l, "semget") ||
		strings.Contains(l, "no space left on device") || strings.Contains(l, "shmget") {
		return fmt.Errorf("no SysV shared memory segment free: %d test clusters running (%v)",
			len(liveClusters(os.TempDir())), err)
	}
	return err
}

func lastLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

type marker struct {
	dir   string
	owner int
	start string
}

func readMarker(dir string) (marker, bool) {
	b, err := os.ReadFile(filepath.Join(dir, markerName))
	if err != nil {
		return marker{}, false
	}
	m := marker{dir: dir, owner: -1}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "owner_pid":
			if n, err := strconv.Atoi(v); err == nil {
				m.owner = n
			}
		case "owner_start":
			m.start = v
		}
	}
	return m, m.owner > 0 && m.start != ""
}

func (m marker) ownerAlive() bool {
	return processStart(m.owner) == m.start
}

func markedDirs(root string) []marker {
	dirs, _ := filepath.Glob(filepath.Join(root, "pgt*"))
	var out []marker
	for _, d := range dirs {
		if m, ok := readMarker(d); ok {
			out = append(out, m)
		}
	}
	return out
}

func liveClusters(root string) []marker {
	var out []marker
	for _, m := range markedDirs(root) {
		if m.ownerAlive() {
			out = append(out, m)
		}
	}
	return out
}

// SweepStale stops and removes the test clusters this package made under root
// whose owning process is gone. A directory with no marker, a marker whose
// owner is alive, and a server that is not positively this directory's own
// postgres are left alone. It returns the directories it removed.
func SweepStale(root string) []string {
	var removed []string
	for _, m := range markedDirs(root) {
		if m.ownerAlive() {
			continue
		}
		if pid, ok := ownPostmaster(m.dir); ok {
			_ = syscall.Kill(pid, syscall.SIGINT)
			for i := 0; i < 100 && syscall.Kill(pid, 0) == nil; i++ {
				time.Sleep(100 * time.Millisecond)
			}
			if syscall.Kill(pid, 0) == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		} else if hasPostmasterPid(m.dir) && pidRunning(m.dir) {
			continue // a live process we cannot tie to a postgres of ours: leave it
		}
		if os.RemoveAll(m.dir) == nil {
			removed = append(removed, m.dir)
		}
	}
	return removed
}

func hasPostmasterPid(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "data", "postmaster.pid"))
	return err == nil
}

// ownPostmaster returns the pid in dir's postmaster.pid only when that process
// is a postgres started on this very data directory.
func ownPostmaster(dir string) (int, bool) {
	data := filepath.Join(dir, "data")
	b, err := os.ReadFile(filepath.Join(data, "postmaster.pid"))
	if err != nil {
		return 0, false
	}
	first, _, _ := strings.Cut(string(b), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil || pid <= 1 {
		return 0, false
	}
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, false
	}
	cmdline := string(out)
	if !strings.Contains(cmdline, "postgres") || !strings.Contains(cmdline, data) {
		return 0, false
	}
	return pid, true
}

// pidRunning reports whether the pid in dir's postmaster.pid is a live process.
func pidRunning(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "data", "postmaster.pid"))
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(string(b), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	return err == nil && pid > 1 && syscall.Kill(pid, 0) == nil
}
