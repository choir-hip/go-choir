package builderrunner

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// BV3 failure list, the job side (`builder-runner job`, the command of the
// transient unit; design section 4):
//
//	J-1  a spec with a bad repository URL, commit, command, argument or deadline is
//	     refused before anything runs; only scripts/gates and go are commands
//	J-2  the fetch is the job's own, from the public repository, by commit id: hooks
//	     off, no submodules, no LFS, no file transport, no prompts, no user or system
//	     git config (proved with a real git against a file URL it must refuse)
//	J-3  the command's environment is built, never inherited: a sentinel in the
//	     process environment, the credentials directory and the runner's key never
//	     reach it; HOME, TMPDIR and the Go caches are inside the per-job workspace
//	J-4  the command runs in the checkout, its status is the job's, its output is
//	     the log
//	J-5  the deadline kills the command and its whole process group, a double fork
//	     included, and says so
//	J-6  the workspace is wiped at the start (no cache from an earlier job survives
//	     into this one: each job builds cold)
func goodSpec() Spec {
	return Spec{JobID: strings.Repeat("a", 32), Repo: "https://github.com/example/repo.git", Commit: strings.Repeat("b", 40), Argv: []string{"scripts/gates", "--ci"}, DeadlineSeconds: 60}
}

func TestSpecValidation(t *testing.T) {
	if err := goodSpec().Validate(); err != nil {
		t.Fatalf("good spec refused: %v", err)
	}
	bad := map[string]func(s *Spec){
		"file repo":     func(s *Spec) { s.Repo = "file:///etc" },
		"http repo":     func(s *Spec) { s.Repo = "http://github.com/x/y.git" },
		"ssh repo":      func(s *Spec) { s.Repo = "git@github.com:x/y.git" },
		"option repo":   func(s *Spec) { s.Repo = "--upload-pack=x" },
		"ext repo":      func(s *Spec) { s.Repo = "ext::sh -c id" },
		"credentials":   func(s *Spec) { s.Repo = "https://user:pw@github.com/x/y.git" },
		"branch commit": func(s *Spec) { s.Commit = "main" },
		"option commit": func(s *Spec) { s.Commit = "--upload-pack=" + strings.Repeat("a", 26) },
		"shell command": func(s *Spec) { s.Argv = []string{"bash", "-c", "id"} },
		"absolute path": func(s *Spec) { s.Argv = []string{"/bin/sh"} },
		"dotdot path":   func(s *Spec) { s.Argv = []string{"scripts/../../bin/sh"} },
		"other script":  func(s *Spec) { s.Argv = []string{"scripts/land"} },
		"nul in arg":    func(s *Spec) { s.Argv = []string{"go", "test\x00"} },
		"no deadline":   func(s *Spec) { s.DeadlineSeconds = 0 },
		"bad job id":    func(s *Spec) { s.JobID = "x" },
		"empty command": func(s *Spec) { s.Argv = nil },
	}
	for name, m := range bad {
		s := goodSpec()
		m(&s)
		if s.Validate() == nil {
			t.Errorf("%s: accepted %+v", name, s) // J-1
		}
	}
	s := goodSpec()
	s.Argv = []string{"go", "test", "-count=1", "./internal/builderrunner"}
	if err := s.Validate(); err != nil {
		t.Fatalf("a go test set refused: %v", err)
	}
}

func TestFetchStepsAreHardenedAndAFileURLIsRefusedByRealGit(t *testing.T) {
	steps := FetchSteps(goodSpec(), "/ws/src")
	joined := strings.Join(flatten(steps), " ")
	for _, want := range []string{"core.hooksPath=/dev/null", "protocol.allow=never", "protocol.https.allow=always", "protocol.file.allow=never", "--no-recurse-submodules", "--depth=1", goodSpec().Commit, goodSpec().Repo, "checkout"} {
		if !strings.Contains(joined, want) {
			t.Errorf("fetch steps lack %q: %s", want, joined) // J-2
		}
	}
	for _, banned := range []string{"submodule update", "git lfs", "lfs pull", "--recurse-submodules=yes"} {
		if strings.Contains(joined, banned) {
			t.Errorf("fetch steps contain %q", banned)
		}
	}
	env := strings.Join(GitEnv("/ws/home"), "\n")
	for _, want := range []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_LFS_SKIP_SMUDGE=1", "GIT_ALLOW_PROTOCOL=https"} {
		if !strings.Contains(env, want) {
			t.Errorf("git env lacks %q", want)
		}
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git is needed for this test: %v", err)
	}
	// a real repository with a real commit, reached by file URL: the hardened fetch must refuse the transport
	src := t.TempDir()
	run := func(dir string, args ...string) string {
		c := exec.Command(git, args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(src, "init", "-q")
	os.WriteFile(filepath.Join(src, "f"), []byte("x"), 0o644)
	run(src, "add", "f")
	run(src, "commit", "-q", "-m", "c")
	sha := run(src, "rev-parse", "HEAD")
	s := goodSpec()
	s.Repo, s.Commit = "file://"+src, sha
	ws := t.TempDir()
	var out bytes.Buffer
	err = runSteps(context.Background(), FetchSteps(s, filepath.Join(ws, "src")), GitEnv(ws), ws, &out)
	if err == nil {
		t.Fatal("a file URL was fetched: the transport is not fenced") // J-2
	}
	if !strings.Contains(out.String(), "not allowed") && !strings.Contains(out.String(), "protocol") && !strings.Contains(out.String(), "transport") {
		t.Fatalf("refused, but not by the protocol fence:\n%s", out.String())
	}
}

func flatten(steps [][]string) []string {
	var all []string
	for _, s := range steps {
		all = append(all, s...)
		all = append(all, ";")
	}
	return all
}

func TestCommandEnvIsBuiltNotInherited(t *testing.T) {
	t.Setenv("BUILDER_KEY_SENTINEL", "must-not-leak")
	t.Setenv("CREDENTIALS_DIRECTORY", "/run/credentials/builder-runner.service")
	t.Setenv("GOFLAGS", "-mod=vendor")
	t.Setenv("PATH", "/unit/bin")
	t.Setenv("SSL_CERT_FILE", "/unit/ca.crt")
	t.Setenv("NIX_CONFIG", "experimental-features = nix-command")
	env := CommandEnv("/ws")
	joined := strings.Join(env, "\n")
	for _, banned := range []string{"must-not-leak", "BUILDER_KEY", "CREDENTIALS_DIRECTORY", "-mod=vendor", "builder-runner.service"} {
		if strings.Contains(joined, banned) {
			t.Errorf("the job's environment carries %q:\n%s", banned, joined) // J-3
		}
	}
	for _, want := range []string{"PATH=/unit/bin", "HOME=/ws/home", "TMPDIR=/ws/tmp", "GOCACHE=/ws/gocache", "GOMODCACHE=/ws/gomod", "GOTOOLCHAIN=local", "GATES_JOBS=4", "CGO_ENABLED=0", "SSL_CERT_FILE=/unit/ca.crt", "NIX_CONFIG=experimental-features = nix-command"} {
		if !strings.Contains(joined, want) {
			t.Errorf("job environment lacks %q:\n%s", want, joined)
		}
	}
}

func TestRunJobRunsTheCommandInTheCheckoutAndReportsItsStatus(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	s := goodSpec()
	s.Argv = []string{"scripts/gates", "--ci"}
	opts := RunOptions{Fetch: func(ctx context.Context, s Spec, src string, out *bytes.Buffer) error {
		os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
		return os.WriteFile(filepath.Join(src, "scripts", "gates"), []byte("#!/bin/sh\necho \"args: $*\"\necho \"home: $HOME\"\npwd\nexit 3\n"), 0o755)
	}}
	var out bytes.Buffer
	code, err := RunJob(context.Background(), s, ws, &out, opts)
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 {
		t.Fatalf("exit = %d, want the command's 3\n%s", code, out.String()) // J-4
	}
	for _, want := range []string{"args: --ci", "home: " + ws + "/home", ws + "/src"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunJobWipesTheWorkspaceFirst(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	os.MkdirAll(filepath.Join(ws, "gocache"), 0o755)
	os.WriteFile(filepath.Join(ws, "gocache", "warm"), []byte("x"), 0o644)
	opts := RunOptions{Fetch: func(ctx context.Context, s Spec, src string, out *bytes.Buffer) error {
		os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
		return os.WriteFile(filepath.Join(src, "scripts", "gates"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	}}
	if _, err := RunJob(context.Background(), goodSpec(), ws, &bytes.Buffer{}, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, "gocache", "warm")); err == nil {
		t.Fatal("an earlier job's cache survived into this one") // J-6
	}
}

func TestRunJobFetchFailureIsAnErrorNotAStatus(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	opts := RunOptions{Fetch: func(ctx context.Context, s Spec, src string, out *bytes.Buffer) error {
		return os.ErrPermission
	}}
	if code, err := RunJob(context.Background(), goodSpec(), ws, &bytes.Buffer{}, opts); err == nil {
		t.Fatalf("a failed fetch ran the command or reported status %d", code)
	}
}

func TestDeadlineKillsTheWholeProcessGroup(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	s := goodSpec()
	s.DeadlineSeconds = 1
	opts := RunOptions{Fetch: func(ctx context.Context, s Spec, src string, out *bytes.Buffer) error {
		os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
		script := "#!/bin/sh\n(sleep 300 & echo $! > " + pidFile + "; wait) &\nsleep 300\n"
		return os.WriteFile(filepath.Join(src, "scripts", "gates"), []byte(script), 0o755)
	}}
	var out bytes.Buffer
	start := time.Now()
	code, err := RunJob(context.Background(), s, ws, &out, opts)
	if err != nil {
		t.Fatal(err)
	}
	if code != ExitTimedOut {
		t.Fatalf("exit = %d, want %d\n%s", code, ExitTimedOut, out.String()) // J-5
	}
	if time.Since(start) > 20*time.Second {
		t.Fatalf("the deadline took %v", time.Since(start))
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("a forked child (pid %d) outlived the deadline", pid) // J-5
}
