package builderrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The job side: what runs inside the transient unit builder-job@<id>.service,
// as `builder-runner job`, under a fresh user with a private /tmp and nothing
// of the runner's: the unit's environment is the unit's own, and the key is in
// the runner unit's credentials directory only. This code fetches the pushed
// commit itself, from the public repository, and runs the requested command.

// ExitSetupFailed is the status of `builder-runner job` when the checkout could
// not be made: the command never ran. The reason is the first line of the log. The exit codes
// the result can carry: the command's own status; 128 plus the signal that ended it; 124 the
// deadline; 125 this; and -1, posted by the runner alone, for a job it could not start or had to
// stop (a cancel, its own deadline, an unreadable or signalled unit), with the reason in the log.
const ExitSetupFailed = 125

// ExitTimedOut is the status when the deadline killed the command (the
// convention of timeout(1)).
const ExitTimedOut = 124

// killGrace is how long a command gets between SIGTERM and SIGKILL.
const killGrace = 5 * time.Second

// Spec is what the runner hands the job unit (as a systemd credential, so that
// a job sees its own and no other job's). It carries no secret: a repository,
// a commit, a command and a deadline.
type Spec struct {
	JobID           string   `json:"job_id"`
	Repo            string   `json:"repo"`
	Commit          string   `json:"commit"`
	Argv            []string `json:"argv"`
	DeadlineSeconds int      `json:"deadline_seconds"`
}

// Validate refuses a spec before anything runs. The command is one of the two
// the builder is for: the repository's own scripts/gates, or the Go tool (a go
// test set); no shell, no absolute path, no path out of the checkout.
func (s Spec) Validate() error {
	if !idPattern.MatchString(s.JobID) {
		return errors.New("spec: bad job id")
	}
	u, err := url.Parse(s.Repo)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.HasPrefix(s.Repo, "-") {
		return fmt.Errorf("spec: the repository must be a plain https URL")
	}
	if !commitPattern.MatchString(s.Commit) {
		return errors.New("spec: the commit must be a 40 digit commit id")
	}
	if len(s.Argv) == 0 {
		return errors.New("spec: no command")
	}
	if s.Argv[0] != "scripts/gates" && s.Argv[0] != "go" {
		return fmt.Errorf("spec: command %q is not one the builder runs (scripts/gates or go)", s.Argv[0])
	}
	for _, a := range s.Argv {
		if strings.ContainsRune(a, 0) {
			return errors.New("spec: a NUL byte in the command")
		}
	}
	if s.DeadlineSeconds <= 0 || time.Duration(s.DeadlineSeconds)*time.Second > MaxDeadline {
		return errors.New("spec: deadline out of range")
	}
	return nil
}

// gitConfig is passed with -c on every git command: no hooks, no submodules,
// no LFS filters, no file or ssh or ext transport (https only), no fsmonitor.
var gitConfig = []string{
	"-c", "core.hooksPath=/dev/null",
	"-c", "core.fsmonitor=false",
	"-c", "protocol.allow=never",
	"-c", "protocol.https.allow=always",
	"-c", "protocol.file.allow=never",
	"-c", "submodule.recurse=false",
	"-c", "fetch.recurseSubmodules=false",
	"-c", "filter.lfs.required=false",
	"-c", "filter.lfs.smudge=",
	"-c", "filter.lfs.process=",
}

// FetchSteps are the git commands that make the checkout at src: a fresh
// repository, one fetch of the commit by id (depth 1, no tags, no
// submodules), and a detached checkout.
func FetchSteps(s Spec, src string) [][]string {
	g := func(args ...string) []string {
		return append([]string{"git"}, append(append([]string{}, gitConfig...), args...)...)
	}
	return [][]string{
		{"git", "init", "-q", src},
		g("-C", src, "fetch", "-q", "--no-tags", "--no-recurse-submodules", "--depth=1", "--", s.Repo, s.Commit),
		g("-C", src, "checkout", "-q", "--detach", "FETCH_HEAD"),
	}
}

// GitEnv is git's whole environment: no user or system config, no prompts, no
// LFS smudge, https only. HOME is the job's own.
func GitEnv(home string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_LFS_SKIP_SMUDGE=1",
		"GIT_ALLOW_PROTOCOL=https",
	}
}

// CommandEnv is the command's whole environment, built from nothing: the PATH
// the unit was given (the unit's own, set by the image, not the runner's), the
// workspace for HOME, TMPDIR and the Go caches (a job builds cold), and the
// builder's fixed settings. Nothing is inherited.
func CommandEnv(ws string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + filepath.Join(ws, "home"),
		"TMPDIR=" + filepath.Join(ws, "tmp"),
		"GOCACHE=" + filepath.Join(ws, "gocache"),
		"GOMODCACHE=" + filepath.Join(ws, "gomod"),
		"GOPATH=" + filepath.Join(ws, "gopath"),
		"GOTOOLCHAIN=local",
		"GOFLAGS=-mod=mod",
		"CGO_ENABLED=0",
		"GATES_JOBS=4",
		"LANG=C.UTF-8",
	}
	// the unit's own CA bundle and nix settings, by name, and nothing else of its environment
	for _, k := range []string{"SSL_CERT_FILE", "NIX_SSL_CERT_FILE", "NIX_CONFIG"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Log bounds: the job's output goes to a file on the data disk, so it is bounded there. The first
// LogHeadBytes pass through; after that only the last LogTailBytes are kept, and Close writes them
// after a line that says how much was cut. The runner posts at most 64 MiB, so the file never
// exceeds LogHeadBytes + LogTailBytes + one line.
const (
	LogHeadBytes = 16 << 20
	LogTailBytes = 47 << 20
)

// BoundedLog is an io.Writer over w with the head and tail bounds above (set per instance for tests).
type BoundedLog struct {
	W          io.Writer
	Head, Tail int
	written    int
	ring       []byte
	pos        int // next write in ring once full
	full       bool
	dropped    int64
	mu         sync.Mutex
}

func (b *BoundedLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if b.written < b.Head {
		k := min(len(p), b.Head-b.written)
		if _, err := b.W.Write(p[:k]); err != nil {
			return 0, err
		}
		b.written += k
		p = p[k:]
	}
	for _, c := range p {
		if len(b.ring) < b.Tail {
			b.ring = append(b.ring, c)
			continue
		}
		b.full = true
		b.ring[b.pos] = c
		b.pos = (b.pos + 1) % b.Tail
		b.dropped++
	}
	return n, nil
}

// Close writes the kept tail, after a line saying how much of the middle was cut.
func (b *BoundedLog) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped > 0 {
		if _, err := fmt.Fprintf(b.W, "\nbuilder: %d bytes of the log were cut here; the last %d bytes follow\n", b.dropped, len(b.ring)); err != nil {
			return err
		}
	}
	if b.full {
		if _, err := b.W.Write(b.ring[b.pos:]); err != nil {
			return err
		}
		_, err := b.W.Write(b.ring[:b.pos])
		return err
	}
	_, err := b.W.Write(b.ring)
	return err
}

func runSteps(ctx context.Context, steps [][]string, env []string, dir string, out io.Writer) error {
	for _, step := range steps {
		cmd := exec.CommandContext(ctx, step[0], step[1:]...)
		cmd.Env = env
		cmd.Dir = dir
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(step[:min(len(step), 2)], " "), err)
		}
	}
	return nil
}

// RunOptions lets a test replace the fetch; the default is FetchSteps run with git.
type RunOptions struct {
	Fetch func(ctx context.Context, s Spec, src string, out *bytes.Buffer) error
}

// RunJob wipes ws, fetches the commit into ws/src, runs the command there with
// the deadline, and returns its status (ExitTimedOut when the deadline killed
// it). Everything the command prints goes to out. An error means the command
// did not run: the checkout failed.
func RunJob(ctx context.Context, s Spec, ws string, out io.Writer, opts RunOptions) (int, error) {
	if err := s.Validate(); err != nil {
		return ExitSetupFailed, err
	}
	// each job builds cold: nothing of an earlier job is reused
	if err := os.RemoveAll(ws); err != nil {
		return ExitSetupFailed, fmt.Errorf("wipe workspace: %w", err)
	}
	for _, d := range []string{"src", "home", "tmp", "gocache", "gomod", "gopath"} {
		if err := os.MkdirAll(filepath.Join(ws, d), 0o700); err != nil {
			return ExitSetupFailed, err
		}
	}
	src := filepath.Join(ws, "src")
	fmt.Fprintf(out, "builder: job %s, commit %s\n", s.JobID, s.Commit)
	var fetchLog bytes.Buffer
	var err error
	if opts.Fetch != nil {
		err = opts.Fetch(ctx, s, src, &fetchLog)
	} else {
		err = runSteps(ctx, FetchSteps(s, src), GitEnv(filepath.Join(ws, "home")), ws, &fetchLog)
	}
	out.Write(fetchLog.Bytes())
	if err != nil {
		return ExitSetupFailed, fmt.Errorf("fetch the commit: %w", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(s.DeadlineSeconds)*time.Second)
	defer cancel()
	cmd := exec.Command(s.Argv[0], s.Argv[1:]...)
	if s.Argv[0] == "scripts/gates" {
		cmd.Path = filepath.Join(src, "scripts", "gates")
	}
	cmd.Dir = src
	cmd.Env = CommandEnv(ws)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return ExitSetupFailed, fmt.Errorf("start %s: %w", s.Argv[0], err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return exitStatus(err), nil
	case <-runCtx.Done():
		// the whole group: TERM, a grace, then KILL, then wait for the process
		syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(killGrace):
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(killGrace):
		}
		fmt.Fprintf(out, "builder: the deadline (%d s) passed; the command was killed\n", s.DeadlineSeconds)
		return ExitTimedOut, nil
	}
}

// exitStatus is the shell's reading of how a command ended: its status, or
// 128 plus the signal.
func exitStatus(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return ExitSetupFailed
}

// ReadSpec reads the spec the runner left in the unit's credentials directory.
func ReadSpec(credentialsDir string) (Spec, error) {
	raw, err := os.ReadFile(filepath.Join(credentialsDir, "spec"))
	if err != nil {
		return Spec{}, err
	}
	var s Spec
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Spec{}, fmt.Errorf("decode spec: %w", err)
	}
	return s, s.Validate()
}
