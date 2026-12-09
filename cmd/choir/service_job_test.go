package main

// BV2: `choir service job submit|list|result|cancel`. Ways it could fail,
// written before the code:
//
//	C1 submit sends a commit that is not HEAD, a lane other than the one
//	   named, or an argv changed by the CLI's own flag parsing (the words
//	   after -- belong to the job)                         (TestServiceJobSubmitSendsTheCommit)
//	C2 submit accepts a dirty tree, or a HEAD that origin/lane/<branch> does
//	   not hold                                            (TestServiceJobSubmitRefusesADirtyOrUnpushedTree)
//	C3 --follow exits 0 for a failed job, loses the job's own exit code, or
//	   exits 0 for a job that did not run to the end; the state is not the
//	   last stderr line then; the log is not printed at the end
//	                                                       (TestServiceJobFollowExitCodes)
//	C4 list, result and cancel call other routes or methods; result --log
//	   does not print the log                              (TestServiceJobListResultCancel)
//	C6 under --follow a poll or network error after the job exists exits with
//	   a job's code instead of 255, or a failed job with no exit code exits 0
//	   (TestServiceJobFollowErrorsExit255)
//	C5 a missing --lane or argv is sent to the server      (TestServiceJobSubmitNeedsLaneAndArgv)

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// laneRepo makes a clone whose branch lane/bv2 is pushed, and chdirs into it.
func laneRepo(t *testing.T) (dir, head string) {
	t.Helper()
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	gitIn(t, root, "init", "-q", "--bare", bare)
	dir = filepath.Join(root, "work")
	gitIn(t, root, "clone", "-q", bare, dir)
	gitIn(t, dir, "checkout", "-q", "-b", "bv2")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "a.txt")
	gitIn(t, dir, "commit", "-q", "-m", "a")
	gitIn(t, dir, "push", "-q", "origin", "bv2:lane/bv2")
	prev, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	return dir, gitIn(t, dir, "rev-parse", "HEAD")
}

type jobServer struct {
	mu     sync.Mutex
	reqs   []captured
	state  []string // job states to answer, one per GET job; the last repeats
	exit   *int
	log    string
	polls  int
	submit string
}

func (s *jobServer) start(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.reqs = append(s.reqs, captured{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: raw})
		switch {
		case r.URL.Path == "/api/platform/operator/jobs" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"id":"` + strings.Repeat("a", 32) + `","state":"queued"}`))
		case r.URL.Path == "/api/platform/operator/jobs":
			_, _ = w.Write([]byte(`{"jobs":[]}`))
		case r.URL.Path == "/api/platform/operator/job/log":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(s.log))
		case r.URL.Path == "/api/platform/operator/job":
			st := s.state[len(s.state)-1]
			if s.polls < len(s.state) {
				st = s.state[s.polls]
			}
			s.polls++
			j := map[string]any{"id": strings.Repeat("a", 32), "state": st}
			if s.exit != nil && st != "queued" && st != "running" {
				j["exit_code"] = *s.exit
			}
			_ = json.NewEncoder(w).Encode(j)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv(hostEnvVar, srv.URL)
	t.Setenv(apiKeyEnvVar, "choir_sk_test")
	prev := jobPollInterval
	jobPollInterval = time.Millisecond
	t.Cleanup(func() { jobPollInterval = prev })
}

func TestServiceJobSubmitSendsTheCommit(t *testing.T) {
	_, head := laneRepo(t)
	s := &jobServer{}
	s.start(t)
	var out bytes.Buffer
	code := run([]string{"service", "job", "submit", "--lane", "bv2", "--deadline", "30m", "--", "scripts/gates", "--ci", "-x"}, &out, io.Discard)
	if code != 0 || len(s.reqs) != 1 {
		t.Fatalf("exit %d, %d requests", code, len(s.reqs))
	}
	var body struct {
		Lane            string   `json:"lane"`
		Commit          string   `json:"commit"`
		Argv            []string `json:"argv"`
		DeadlineSeconds int      `json:"deadline_seconds"`
	}
	if err := json.Unmarshal(s.reqs[0].body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Lane != "bv2" || body.Commit != head || strings.Join(body.Argv, "|") != "scripts/gates|--ci|-x" || body.DeadlineSeconds != 1800 {
		t.Fatalf("body = %s", s.reqs[0].body)
	}
	if !strings.Contains(out.String(), strings.Repeat("a", 32)) {
		t.Fatalf("stdout = %s", out.String())
	}
	// "lane/bv2" names the same lane.
	s.reqs = nil
	if code := run([]string{"service", "job", "submit", "--lane", "lane/bv2", "--", "true"}, io.Discard, io.Discard); code != 0 || !strings.Contains(string(s.reqs[0].body), `"lane":"bv2"`) {
		t.Fatalf("lane/ prefix: exit %d body %s", code, s.reqs[0].body)
	}
}

func TestServiceJobSubmitRefusesADirtyOrUnpushedTree(t *testing.T) {
	dir, _ := laneRepo(t)
	s := &jobServer{}
	s.start(t)
	// Dirty: an untracked file counts, a tracked edit counts.
	for name, edit := range map[string]func(){
		"untracked": func() { _ = os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o644) },
		"modified":  func() { _ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed"), 0o644) },
	} {
		edit()
		var errb bytes.Buffer
		if code := run([]string{"service", "job", "submit", "--lane", "bv2", "--", "true"}, io.Discard, &errb); code == 0 || !strings.Contains(errb.String(), "uncommitted") {
			t.Fatalf("%s: exit %d stderr %q, want a refusal naming uncommitted changes", name, code, errb.String())
		}
		gitIn(t, dir, "checkout", "-q", "--", "a.txt")
		_ = os.Remove(filepath.Join(dir, "new.txt"))
	}
	// Clean but not pushed.
	_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o644)
	gitIn(t, dir, "add", "b.txt")
	gitIn(t, dir, "commit", "-q", "-m", "b")
	var errb bytes.Buffer
	if code := run([]string{"service", "job", "submit", "--lane", "bv2", "--", "true"}, io.Discard, &errb); code == 0 || !strings.Contains(errb.String(), "not pushed") {
		t.Fatalf("unpushed: exit %d stderr %q, want a refusal naming push", code, errb.String())
	}
	// A lane origin does not have.
	errb.Reset()
	if code := run([]string{"service", "job", "submit", "--lane", "nolane", "--", "true"}, io.Discard, &errb); code == 0 || !strings.Contains(errb.String(), "not pushed") {
		t.Fatalf("no such lane: exit %d stderr %q", code, errb.String())
	}
	if len(s.reqs) != 0 {
		t.Fatalf("a refused submit reached the server: %d requests", len(s.reqs))
	}
}

func TestServiceJobSubmitNeedsLaneAndArgv(t *testing.T) {
	laneRepo(t)
	s := &jobServer{}
	s.start(t)
	for name, args := range map[string][]string{
		"no lane": {"service", "job", "submit", "--", "true"},
		"no argv": {"service", "job", "submit", "--lane", "bv2"},
	} {
		if code := run(args, io.Discard, io.Discard); code != 2 {
			t.Fatalf("%s: exit %d, want 2", name, code)
		}
	}
	if len(s.reqs) != 0 {
		t.Fatal("a refused command reached the server")
	}
}

func TestServiceJobFollowExitCodes(t *testing.T) {
	laneRepo(t)
	ip := func(n int) *int { return &n }
	for _, tc := range []struct {
		name   string
		states []string
		exit   *int
		want   int
		state  string // wanted last stderr line, "" for none
	}{
		{"succeeded", []string{"queued", "running", "succeeded"}, ip(0), 0, ""},
		{"failed with 3", []string{"running", "failed"}, ip(3), 3, ""},
		{"failed with 1", []string{"failed"}, ip(1), 1, ""},
		{"failed with 255", []string{"failed"}, ip(255), 254, ""},
		{"lost", []string{"running", "lost"}, nil, 255, "state: lost"},
		{"timed out", []string{"timed_out"}, nil, 255, "state: timed_out"},
		{"cancelled", []string{"cancelled"}, ip(137), 255, "state: cancelled"},
	} {
		s := &jobServer{state: tc.states, exit: tc.exit, log: "the log\nlast line\n"}
		s.start(t)
		var out, errb bytes.Buffer
		code := run([]string{"service", "job", "submit", "--lane", "bv2", "--follow", "--", "scripts/gates", "--ci"}, &out, &errb)
		if code != tc.want {
			t.Fatalf("%s: exit %d, want %d (stderr %q)", tc.name, code, tc.want, errb.String())
		}
		if !strings.HasSuffix(out.String(), "the log\nlast line\n") {
			t.Fatalf("%s: stdout does not end with the log: %q", tc.name, out.String())
		}
		lines := strings.Split(strings.TrimRight(errb.String(), "\n"), "\n")
		if last := lines[len(lines)-1]; tc.state != "" && !strings.HasSuffix(last, tc.state) {
			t.Fatalf("%s: last stderr line %q, want it to end %q", tc.name, last, tc.state)
		}
		if tc.state == "" && strings.Contains(errb.String(), "state:") {
			t.Fatalf("%s: stderr names a state for a job that ran to the end: %q", tc.name, errb.String())
		}
	}
}

func TestServiceJobListResultCancel(t *testing.T) {
	s := &jobServer{state: []string{"succeeded"}, log: "hello\n"}
	zero := 0
	s.exit = &zero
	s.start(t)
	id := strings.Repeat("a", 32)
	for _, args := range [][]string{{"service", "job", "list"}, {"service", "job", "result", id}, {"service", "job", "cancel", id}} {
		if code := run(args, io.Discard, io.Discard); code != 0 {
			t.Fatalf("%v exit %d", args, code)
		}
	}
	want := []string{"GET /api/platform/operator/jobs", "GET /api/platform/operator/job?id=" + id, "POST /api/platform/operator/job?id=" + id}
	for i, w := range want {
		r := s.reqs[i]
		got := r.method + " " + r.path
		if r.query != "" {
			got += "?" + r.query
		}
		if got != w {
			t.Fatalf("request %d = %s, want %s", i, got, w)
		}
	}
	var out bytes.Buffer
	if code := run([]string{"service", "job", "result", id, "--log"}, &out, io.Discard); code != 0 || out.String() != "hello\n" {
		t.Fatalf("result --log: exit %d, stdout %q", code, out.String())
	}
	if code := run([]string{"service", "job", "result", "not-an-id"}, io.Discard, io.Discard); code != 2 {
		t.Fatalf("a malformed id: exit %d, want 2", code)
	}
}

func TestServiceJobFollowErrorsExit255(t *testing.T) {
	laneRepo(t)
	// A failed job with no exit code is 254, never 0.
	s := &jobServer{state: []string{"failed"}, log: "x\n"}
	s.start(t)
	if code := run([]string{"service", "job", "submit", "--lane", "bv2", "--follow", "--", "true"}, io.Discard, io.Discard); code != 254 {
		t.Fatalf("failed without an exit code: exit %d, want 254", code)
	}
	// The server goes away after the submit: 255 and the job on stderr.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"` + strings.Repeat("b", 32) + `","state":"queued"}`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	t.Setenv(hostEnvVar, srv.URL)
	var errb bytes.Buffer
	code := run([]string{"service", "job", "submit", "--lane", "bv2", "--follow", "--", "true"}, io.Discard, &errb)
	lines := strings.Split(strings.TrimRight(errb.String(), "\n"), "\n")
	if code != 255 || !strings.Contains(lines[len(lines)-1], strings.Repeat("b", 32)) || !strings.Contains(lines[len(lines)-1], "state: unknown") {
		t.Fatalf("poll error: exit %d, stderr %q, want 255 and the job's state unknown", code, errb.String())
	}
}
