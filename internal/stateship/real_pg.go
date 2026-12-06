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

// Sweep kills what a killed rehearsal left in the namespace and removes the
// namespace and the run directory. Only the rehearsal's own namespace is named.
func (p *realPG) Sweep(ctx context.Context) error {
	ip := bin(p.cfg.IPBin, "ip")
	ns := p.cfg.netns()
	var errs []string
	if out, err := exec.CommandContext(ctx, ip, "netns", "pids", ns).Output(); err == nil {
		for _, f := range strings.Fields(string(out)) {
			if pid, perr := strconv.Atoi(f); perr == nil && pid > 1 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if list, err := exec.CommandContext(ctx, ip, "netns", "list").Output(); err == nil {
		for _, line := range strings.Split(string(list), "\n") {
			if f := strings.Fields(line); len(f) > 0 && f[0] == ns {
				if out, derr := exec.CommandContext(ctx, ip, "netns", "del", ns).CombinedOutput(); derr != nil {
					errs = append(errs, fmt.Sprintf("ip netns del %s: %v: %s", ns, derr, strings.TrimSpace(string(out))))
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
				_ = exec.Command(ip, "netns", "del", ns).Run()
			}
			_ = os.RemoveAll(run)
		}
	}()
	if out, aerr := exec.CommandContext(ctx, ip, "netns", "add", ns).CombinedOutput(); aerr != nil {
		return nil, fmt.Errorf("ip netns add: %w: %s", aerr, out)
	}
	nsMade = true
	if out, lerr := exec.CommandContext(ctx, ip, "-n", ns, "link", "set", "lo", "up").CombinedOutput(); lerr != nil {
		return nil, fmt.Errorf("lo up in the namespace: %w: %s", lerr, out)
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
		cmd := exec.CommandContext(ctx, bin(i.cfg.SetprivBin, "setpriv"), i.tool("pg_isready", i.conn()...)...)
		if cmd.Run() == nil {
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
	cmd := exec.CommandContext(ctx, bin(i.cfg.SetprivBin, "setpriv"), i.tool("psql", args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("psql %s: %w: %s", db, err, strings.TrimSpace(tail(errb.String())))
	}
	var lines []string
	for _, l := range strings.Split(out.String(), "\n") {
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
	cmd := exec.CommandContext(ctx, bin(i.cfg.SetprivBin, "setpriv"), i.tool("pg_amcheck", args...)...)
	var out lockedBuf
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return tail(out.String()), err
}

func (i *pgInst) Stop(ctx context.Context) error {
	var errs []string
	if i.cmd.Process != nil {
		_ = i.cmd.Process.Signal(syscall.SIGINT) // fast shutdown
		select {
		case <-i.exited:
		case <-time.After(2 * time.Minute):
			_ = i.cmd.Process.Kill()
			<-i.exited
		}
	}
	if out, err := exec.Command(bin(i.cfg.IPBin, "ip"), "netns", "del", i.ns).CombinedOutput(); err != nil {
		errs = append(errs, fmt.Sprintf("ip netns del: %v: %s", err, strings.TrimSpace(string(out))))
	}
	if err := os.RemoveAll(i.run); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}
