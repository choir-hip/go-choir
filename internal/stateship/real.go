package stateship

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// The real implementations. They are thin: each builds one command line from
// fixed words and identifiers this program validated, and runs it with no
// shell. They have not run against a real btrfs, ssh or PostgreSQL in this
// change; only the fakes in the tests have.

func bin(configured, fallback string) string {
	if configured != "" {
		return configured
	}
	return fallback
}

// runOut runs one external command with a deadline. When the deadline ends it,
// the error names the command (the program and its first arguments, which are
// fixed words and validated identifiers) and the limit. WaitDelay frees the
// call from a grandchild that still holds the output pipe.
func runOut(ctx context.Context, limit time.Duration, name string, args ...string) (string, string, error) {
	ctx2, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx2, name, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &limitWriter{w: &errb, left: 64 << 10, soft: true}
	err := cmd.Run()
	if err != nil && errors.Is(ctx2.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("%s was killed after %s: %w", describeCmd(name, args), limit, err)
	}
	return out.String(), errb.String(), err
}

func describeCmd(name string, args []string) string {
	if len(args) > 4 {
		args = args[:4]
	}
	return strings.TrimSpace(filepath.Base(name) + " " + strings.Join(args, " "))
}

// NewRealDeps is what the command uses.
func NewRealDeps(cfg *Config) *Deps {
	return &Deps{
		Btrfs:  &realBtrfs{bin: bin(cfg.BtrfsBin, "btrfs")},
		Sys:    newRealSys(cfg),
		PG:     &realPG{cfg: cfg},
		SQLite: realSQLite{},
		Now:    time.Now,
	}
}

type realBtrfs struct{ bin string }

// btrfsLimit bounds the short btrfs commands; a delete of a large subvolume
// gets longer. send and receive have none (the stall detector ends them).
const btrfsLimit = 5 * time.Minute

func (b *realBtrfs) run(ctx context.Context, args ...string) (string, error) {
	limit := btrfsLimit
	if len(args) >= 2 && args[1] == "delete" {
		limit = 30 * time.Minute
	}
	out, errs, err := runOut(ctx, limit, b.bin, args...)
	if err != nil {
		return out + errs, fmt.Errorf("btrfs %s: %w: %s", strings.Join(args[:min(len(args), 2)], " "), err, strings.TrimSpace(errs))
	}
	return out, nil
}

func (b *realBtrfs) SnapshotRO(ctx context.Context, src, dst string) error {
	_, err := b.run(ctx, "subvolume", "snapshot", "-r", src, dst)
	return err
}
func (b *realBtrfs) SnapshotRW(ctx context.Context, src, dst string) error {
	_, err := b.run(ctx, "subvolume", "snapshot", src, dst)
	return err
}
func (b *realBtrfs) Delete(ctx context.Context, path string) error {
	_, err := b.run(ctx, "subvolume", "delete", path)
	return err
}
func (b *realBtrfs) Send(ctx context.Context, snap, parent string, w io.Writer) error {
	args := []string{"send", "--compressed-data"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	args = append(args, snap)
	cmd := exec.CommandContext(ctx, b.bin, args...)
	cmd.WaitDelay = 10 * time.Second
	var errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = w, &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}
func (b *realBtrfs) Receive(ctx context.Context, dir string, r io.Reader) error {
	cmd := exec.CommandContext(ctx, b.bin, "receive", dir)
	cmd.WaitDelay = 10 * time.Second
	var errb bytes.Buffer
	cmd.Stdin, cmd.Stderr = r, &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}
func (b *realBtrfs) Info(ctx context.Context, path string) (SubvolInfo, error) {
	out, err := b.run(ctx, "subvolume", "show", path)
	if err != nil {
		return SubvolInfo{}, err
	}
	var i SubvolInfo
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "UUID":
			i.UUID = v
		case "Received UUID":
			if v != "-" {
				i.ReceivedUUID = v
			}
		case "Flags":
			i.ReadOnly = strings.Contains(v, "readonly")
		}
	}
	return i, nil
}
func (b *realBtrfs) NestedSubvolumes(ctx context.Context, path string) ([]string, error) {
	out, err := b.run(ctx, "subvolume", "list", "-o", path)
	if err != nil {
		return nil, err
	}
	var l []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			l = append(l, line)
		}
	}
	return l, nil
}
func (b *realBtrfs) QuotaEnabled(ctx context.Context, path string) (bool, error) {
	out, err := b.run(ctx, "qgroup", "show", path)
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(out), "not enabled") {
		return false, nil
	}
	return false, err
}

// sshRemote runs the three source commands over ssh, each with its own key.
type sshRemote struct {
	cfg *Config
	m   mods
}

// NewSSHRemote: final and full are the replica's modes; they become the words
// before the argument (the source's grammar in ids.go).
func NewSSHRemote(cfg *Config, final, full bool) Remote {
	return &sshRemote{cfg: cfg, m: mods{Final: final, Full: full}}
}

func (r *sshRemote) cmd(ctx context.Context, key, arg string) *exec.Cmd {
	args := []string{
		"-F", "/dev/null", "-p", strconv.Itoa(orInt(r.cfg.SSHPort, 22)), "-i", key, "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + r.cfg.KnownHosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=4", "-o", "ConnectTimeout=30",
		"-o", "ClearAllForwardings=yes", "-T", "-l", r.cfg.SSHUser, r.cfg.Peer,
	}
	if arg != "" {
		args = append(args, arg) // an identifier or "none", validated by the caller
	} // the manifest key's command takes no argument: no remote command is given
	c := exec.CommandContext(ctx, bin(r.cfg.SSHBin, "ssh"), args...)
	c.WaitDelay = 10 * time.Second // ssh may leave a child holding the pipe
	return c
}

type sshStream struct {
	rc  io.ReadCloser
	cmd *exec.Cmd
	eof bool
	err bytes.Buffer
}

func (s *sshStream) Read(p []byte) (int, error) {
	n, err := s.rc.Read(p)
	if err == io.EOF {
		s.eof = true
	}
	return n, err
}

// Abort kills the ssh process: used when the transfer has failed.
func (s *sshStream) Abort() { _ = s.cmd.Process.Kill() }

// sshGrace is how long ssh may take to deliver the end of the stream after
// btrfs receive has exited: receive returns at the stream's END command,
// before ssh has necessarily forwarded the end of the pipe.
const sshGrace = 15 * time.Second

func (s *sshStream) Close() error {
	if !s.eof {
		done := make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, s.rc); close(done) }()
		select {
		case <-done:
			s.eof = true
		case <-time.After(sshGrace):
			_ = s.cmd.Process.Kill()
		}
	}
	err := s.cmd.Wait()
	if err != nil && !s.eof {
		return fmt.Errorf("ssh ended before the stream did: %w", err)
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(s.err.String()))
	}
	return nil
}

func (r *sshRemote) Send(ctx context.Context, parent string) (io.ReadCloser, error) {
	if _, err := ParseSendArg(parent); err != nil {
		return nil, err
	}
	cmd := r.cmd(ctx, r.cfg.SendKey, r.m.prefix()+parent)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	s := &sshStream{rc: out, cmd: cmd}
	cmd.Stderr = &limitWriter{w: &s.err, left: 64 << 10, soft: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return s, nil
}

func (r *sshRemote) Confirm(ctx context.Context, id string) error {
	if _, err := ParseConfirmArg(id); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := r.cmd(ctx, r.cfg.ConfirmKey, mods{Final: r.m.Final}.prefix()+id)
	cmd.WaitDelay = 5 * time.Second
	var errb, outb bytes.Buffer
	cmd.Stderr = &limitWriter{w: &errb, left: 64 << 10, soft: true}
	cmd.Stdout = &limitWriter{w: &outb, left: 64 << 10, soft: true}
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("ssh confirm was killed after 5m0s: %w", err)
		}
		// the source's refusal is on stdout, in-band
		return refusalFrom(outb.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String())))
	}
	return nil
}

func (r *sshRemote) Manifest(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	manifestArg := ""
	if r.m.Final {
		manifestArg = "final"
	}
	cmd := r.cmd(ctx, r.cfg.ManifestKey, manifestArg)
	var out, errb bytes.Buffer
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdout, cmd.Stderr = &limitWriter{w: &out, left: 64 << 20}, &errb
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("ssh manifest was killed after 10m0s: %w", err)
		}
		return nil, refusalFrom(out.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String())))
	}
	if first, _, _ := strings.Cut(out.String(), "\n"); strings.HasPrefix(first, refusedMagic) {
		return nil, refusalFrom(out.String(), errors.New("refusal record without a failure status"))
	}
	return out.Bytes(), nil
}

type limitWriter struct {
	w    io.Writer
	left int
	soft bool // drop the excess instead of failing
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if len(p) > l.left {
		if l.soft {
			n := len(p)
			_, _ = l.w.Write(p[:l.left])
			l.left = 0
			return n, nil
		}
		return 0, errors.New("manifest: output too large")
	}
	l.left -= len(p)
	return l.w.Write(p)
}

type realSQLite struct{}

func (realSQLite) Integrity(ctx context.Context, path string) (string, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return "", err
		}
		lines = append(lines, s)
		if len(lines) >= 10 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(lines) == 1 && lines[0] == "ok" {
		return "ok", nil
	}
	return strings.Join(lines, "; "), nil
}

func orInt(v, def int) int {
	if v != 0 {
		return v
	}
	return def
}
