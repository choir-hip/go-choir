package stateship

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// realPG starts PostgreSQL on a writable copy, inside a network namespace
// that has a loopback and nothing else. It writes its own configuration and
// gives every setting that matters for isolation on the command line, which
// wins over postgresql.auto.conf. It never touches the live cluster's files.
// Its run directory (configuration, unix socket) is under the replica root,
// never /tmp. It has not run for real in the fake-tier tests; the real tier
// (scripts/test-state-ship-real.sh) runs it.
type realPG struct{ cfg *Config }

// lockedBuf is a bounded buffer safe for the concurrent writes of os/exec.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() < 64<<10 {
		l.b.Write(p)
	}
	return len(p), nil
}
func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type pgInst struct {
	cfg    *Config
	ns     string
	run    string
	port   int
	cmd    *exec.Cmd
	exited chan error
	log    lockedBuf
}

func (p *realPG) runDir() string { return filepath.Join(p.cfg.ReplicaRoot, "run") }

func (p *realPG) priv(args ...string) []string {
	return append([]string{"--reuid", strconv.Itoa(int(p.cfg.PGUID)), "--regid", strconv.Itoa(int(p.cfg.PGGID)), "--clear-groups", "--"}, args...)
}

// nsExists reports whether the namespace is listed; a failure to list means "cannot say":
// it is treated as existing, never as absent.
func nsExists(ctx context.Context, ip, ns string) bool {
	list, _, err := runOut(ctx, 30*time.Second, ip, "netns", "list")
	if err != nil {
		return true
	}
	for _, line := range strings.Split(list, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == ns {
			return true
		}
	}
	return false
}

// nsPids lists the processes in the namespace. A failure to list is an error, not an
// empty namespace, unless the namespace is shown to be absent.
func nsPids(ctx context.Context, ip, ns string) ([]int, error) {
	out, _, err := runOut(ctx, 30*time.Second, ip, "netns", "pids", ns)
	if err != nil {
		if !nsExists(ctx, ip, ns) {
			return nil, nil
		}
		return nil, err
	}
	var pids []int
	for _, f := range strings.Fields(out) {
		if pid, perr := strconv.Atoi(f); perr == nil && pid > 1 {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// ownedPid: the process runs as the rehearsal's database user (or is the root
// `ip` wrapper that becomes it). A namespace that holds anything else is not ours to kill.
func (p *realPG) ownedPid(pid int) bool {
	st, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return true // gone while we looked
	}
	for _, l := range strings.Split(string(st), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "Uid:" {
			return f[1] == strconv.Itoa(int(p.cfg.PGUID)) || strings.HasPrefix(l, "Uid:\t0") && strings.Contains(string(st), "Name:\tip")
		}
	}
	return false
}

// emptyNs signals every process of ours in the namespace with sig and waits, up to
// wait, for none to remain. It reports whether the namespace is PROVEN empty: a
// listing error or a process that is not ours is not empty.
func (p *realPG) emptyNs(ctx context.Context, ip, ns string, sig syscall.Signal, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		pids, err := nsPids(ctx, ip, ns)
		if err == nil && len(pids) == 0 {
			return true
		}
		if err == nil {
			for _, pid := range pids {
				if !p.ownedPid(pid) {
					return false // not ours: neither killed nor "empty"
				}
			}
			for _, pid := range pids {
				_ = syscall.Kill(pid, sig)
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Sweep kills what a killed rehearsal left in the namespace, waits until no
// process is left in it, and only then removes the namespace and the run
// directory (deleting the namespace first would orphan a live server).
func (p *realPG) Sweep(ctx context.Context) error {
	ip := bin(p.cfg.IPBin, "ip")
	ns := p.cfg.netns()
	var errs []string
	if !p.emptyNs(ctx, ip, ns, syscall.SIGKILL, 20*time.Second) {
		errs = append(errs, fmt.Sprintf("processes remain in namespace %s after SIGKILL; it is not deleted", ns))
	} else if list, _, err := runOut(ctx, 30*time.Second, ip, "netns", "list"); err == nil {
		for _, line := range strings.Split(list, "\n") {
			if f := strings.Fields(line); len(f) > 0 && f[0] == ns {
				if _, es, derr := runOut(ctx, 30*time.Second, ip, "netns", "del", ns); derr != nil {
					errs = append(errs, fmt.Sprintf("ip netns del %s: %v: %s", ns, derr, strings.TrimSpace(es)))
				}
			}
		}
	}
	if err := os.RemoveAll(p.runDir()); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func (p *realPG) Start(ctx context.Context, dataDir string, port int) (inst PGInstance, err error) {
	ip := bin(p.cfg.IPBin, "ip")
	ns := p.cfg.netns()
	if err := p.Sweep(ctx); err != nil {
		return nil, err
	}
	nsMade := false
	run := p.runDir()
	defer func() {
		if err != nil { // nothing is left behind by a Start that failed
			if nsMade {
				_, _, _ = runOut(context.WithoutCancel(ctx), 30*time.Second, ip, "netns", "del", ns)
			}
			_ = os.RemoveAll(run)
		}
	}()
	if _, es, aerr := runOut(ctx, 30*time.Second, ip, "netns", "add", ns); aerr != nil {
		return nil, fmt.Errorf("ip netns add: %w: %s", aerr, es)
	}
	nsMade = true
	if _, es, lerr := runOut(ctx, 30*time.Second, ip, "-n", ns, "link", "set", "lo", "up"); lerr != nil {
		return nil, fmt.Errorf("lo up in the namespace: %w: %s", lerr, es)
	}
	if err := os.MkdirAll(run, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chown(run, int(p.cfg.PGUID), int(p.cfg.PGGID)); err != nil {
		return nil, err
	}
	conf := filepath.Join(run, "postgresql.conf")
	hba := filepath.Join(run, "pg_hba.conf")
	ident := filepath.Join(run, "pg_ident.conf")
	for path, body := range map[string]string{
		hba:   "local all all trust\n",
		ident: "",
		conf:  "fsync = on\nfull_page_writes = on\nmax_connections = 50\nshared_buffers = 128MB\nlogging_collector = off\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			return nil, err
		}
		if err := os.Chown(path, int(p.cfg.PGUID), int(p.cfg.PGGID)); err != nil {
			return nil, err
		}
	}
	postgres := filepath.Join(p.cfg.PGBin, "postgres")
	// Every setting that could reach outside the copy is on the command line:
	// it outranks postgresql.auto.conf (which is also set aside in the copy).
	flags := []string{
		"-D", dataDir, "-c", "config_file=" + conf,
		"-c", "hba_file=" + hba, "-c", "ident_file=" + ident,
		"-c", "listen_addresses=127.0.0.1", "-c", "port=" + strconv.Itoa(port),
		"-c", "unix_socket_directories=" + run, "-c", "unix_socket_permissions=0700",
		"-c", "archive_mode=off", "-c", "archive_command=", "-c", "restore_command=",
		"-c", "primary_conninfo=", "-c", "primary_slot_name=", "-c", "recovery_target_action=pause",
		"-c", "external_pid_file=", "-c", "shared_preload_libraries=", "-c", "ssl=off",
		"-c", "log_destination=stderr", "-c", "logging_collector=off",
		"-c", "max_wal_senders=0", "-c", "restart_after_crash=off",
	}
	args := append([]string{"netns", "exec", ns, bin(p.cfg.SetprivBin, "setpriv")}, p.priv(append([]string{postgres}, flags...)...)...)
	pi := &pgInst{cfg: p.cfg, ns: ns, run: run, port: port, exited: make(chan error, 1)}
	pi.cmd = exec.Command(ip, args...)
	pi.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // the whole server is one group
	pi.cmd.WaitDelay = 10 * time.Second                      // the server's workers must not hold Wait after the postmaster is gone
	pi.cmd.Stdout, pi.cmd.Stderr = &pi.log, &pi.log
	if err := pi.cmd.Start(); err != nil {
		return nil, err
	}
	go func() { pi.exited <- pi.cmd.Wait() }()
	return pi, nil
}

func (i *pgInst) tool(name string, args ...string) []string {
	return append([]string{"--reuid", strconv.Itoa(int(i.cfg.PGUID)), "--regid", strconv.Itoa(int(i.cfg.PGGID)), "--clear-groups", "--", filepath.Join(i.cfg.PGBin, name)}, args...)
}

func (i *pgInst) conn() []string {
	return []string{"-h", i.run, "-p", strconv.Itoa(i.port), "-U", orStr(i.cfg.PGSuperuser, "postgres")}
}

func orStr(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

func (i *pgInst) WaitReady(ctx context.Context) error {
	for {
		select {
		case err := <-i.exited:
			i.exited <- err
			return fmt.Errorf("postgres exited during recovery: %v: %s", err, tail(i.log.String()))
		case <-ctx.Done():
			return fmt.Errorf("recovery did not finish: %w: %s", ctx.Err(), tail(i.log.String()))
		case <-time.After(time.Second):
		}
		if _, _, err := runOut(ctx, 15*time.Second, bin(i.cfg.SetprivBin, "setpriv"), i.tool("pg_isready", i.conn()...)...); err == nil {
			return nil
		}
	}
}

func tail(s string) string {
	if len(s) > 600 {
		return s[len(s)-600:]
	}
	return s
}

func (i *pgInst) Query(ctx context.Context, db, query string) ([]string, error) {
	args := append(i.conn(), "-X", "-A", "-t", "-F", FieldSep, "-d", db, "-c", query)
	out, es, err := runOut(ctx, 10*time.Minute, bin(i.cfg.SetprivBin, "setpriv"), i.tool("psql", args...)...)
	if err != nil {
		return nil, fmt.Errorf("psql %s: %w: %s", db, err, strings.TrimSpace(tail(es)))
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

func (i *pgInst) Structure(ctx context.Context) (string, error) {
	// --install-missing creates the amcheck extension in the copy, which is
	// writable and thrown away
	args := append(i.conn(), "--all", "--install-missing", "--jobs", "2")
	// the caller's context is the time box
	out, es, err := runOut(ctx, 24*time.Hour, bin(i.cfg.SetprivBin, "setpriv"), i.tool("pg_amcheck", args...)...)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("pg_amcheck was killed when its time box ended: %w", err)
	}
	return tail(out + es), err
}

func (i *pgInst) Stop(ctx context.Context) error {
	var errs []string
	ip := bin(i.cfg.IPBin, "ip")
	ctx = context.WithoutCancel(ctx)
	if i.cmd.Process != nil {
		// fast shutdown to the whole group (the postmaster and what it started),
		// not to `ip`: signalling the wrapper alone can leave the server alive
		_ = syscall.Kill(-i.cmd.Process.Pid, syscall.SIGINT)
		select {
		case <-i.exited:
		case <-time.After(2 * time.Minute):
		}
	}
	// no process of the server survives, and only then is the namespace deleted
	if !(&realPG{cfg: i.cfg}).emptyNs(ctx, ip, i.ns, syscall.SIGKILL, 30*time.Second) {
		errs = append(errs, "the namespace is not proven empty after SIGKILL (a process remains, is not ours, or the listing failed); it is not deleted")
	} else if _, es, err := runOut(ctx, 30*time.Second, ip, "netns", "del", i.ns); err != nil {
		errs = append(errs, fmt.Sprintf("ip netns del: %v: %s", err, strings.TrimSpace(es)))
	}
	if err := os.RemoveAll(i.run); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}
