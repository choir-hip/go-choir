//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/handoff"
)

// heldLock takes the env's lock file and returns the descriptor number the caller would pass.
func (e env) heldLock(t *testing.T) (fd int, release func()) {
	l, err := os.OpenFile(e.lock, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockEx(l); err != nil {
		t.Fatal(err)
	}
	return int(l.Fd()), func() { l.Close() }
}

// vargs builds: --host H --role-dir D --lock-file F [--lock-held FD] VERB ARGS...
func (e env) vargs(fd int, verb string, rest ...string) []string {
	a := []string{"--host", "node-b", "--role-dir", e.role, "--lock-file", e.lock}
	if fd > 0 {
		a = append(a, "--lock-held", strconv.Itoa(fd))
	}
	return append(append(a, verb), rest...)
}

func verbFacts(e env) facts {
	return facts{subvol: true, points: true, inplace: true, claim: handoff.Claim{Site: "node-b", Epoch: 3, Phase: "home"}}
}

func TestLockHeldIsProvedByTheDescriptor(t *testing.T) {
	e := newEnv(t)
	d := testDeps(verbFacts(e))
	good := handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}
	if _, err := e.write(t, good, handoff.WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(t.TempDir(), "m0.json")
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","pg_run":"/pg"}`), 0o644)
	// no --lock-held at all
	if code, _, errs := do(t, d, e.vargs(0, "move-begin", in)); code != 52 || !strings.Contains(errs, "lock") {
		t.Fatalf("no --lock-held: %d %s", code, errs)
	}
	// a bare flag is not a proof
	if code, _, _ := do(t, d, []string{"--host", "node-b", "--role-dir", e.role, "--lock-file", e.lock, "--lock-held", "move-begin", in}); code != exitUsage {
		t.Fatalf("a bare --lock-held: %d", code)
	}
	// a descriptor that is not the lock file
	other, _ := os.Open(in)
	defer other.Close()
	if code, _, errs := do(t, d, e.vargs(int(other.Fd()), "move-begin", in)); code != 59 || !strings.Contains(errs, "lock file") {
		t.Fatalf("another file: %d %s", code, errs)
	}
	// the lock file, but nobody holds it
	f, _ := os.OpenFile(e.lock, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	defer f.Close()
	if code, _, errs := do(t, d, e.vargs(int(f.Fd()), "move-begin", in)); code != 59 || !strings.Contains(errs, "nobody holds") {
		t.Fatalf("an unlocked descriptor: %d %s", code, errs)
	}
	// held by another open file description
	fd, release := e.heldLock(t)
	g, _ := os.OpenFile(e.lock, os.O_WRONLY|os.O_APPEND, 0o600)
	defer g.Close()
	if code, _, errs := do(t, d, e.vargs(int(g.Fd()), "move-begin", in)); code != 59 || !strings.Contains(errs, "another open file description") {
		t.Fatalf("a descriptor of a lock held elsewhere: %d %s", code, errs)
	}
	if r := e.store().Read(); r.H.State != handoff.StateHome {
		t.Fatal("a refused verb changed the file")
	}
	// the holder's own descriptor
	if code, out, errs := do(t, d, e.vargs(fd, "move-begin", in)); code != 0 {
		t.Fatalf("the held descriptor: %d %s %s", code, out, errs)
	}
	release()
	if r := e.store().Read(); r.H.State != handoff.StateMoving || r.H.AsideID != "a1" {
		t.Fatalf("%+v", r.H)
	}
}

func TestVerbsEndToEnd(t *testing.T) {
	e := newEnv(t)
	d := testDeps(verbFacts(e))
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	fd, release := e.heldLock(t)
	defer release()
	run1 := func(verb string, rest ...string) (int, string, string) {
		if verb == "set" && rest[0] == "S1" || verb == "commit" || verb == "finish" || verb == "prune" || verb == "set" && (rest[0] == "extra_snaps" || rest[0] == "pending" || rest[0] == "ack") {
			return do(t, d, append([]string{"--state-dir", e.state}, e.vargs(fd, verb, rest...)...)) // from m9 on W's directory is named
		}
		return do(t, d, e.vargs(fd, verb, rest...))
	}
	in := filepath.Join(t.TempDir(), "m0.json")
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x","link|y|/y"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","pg_run":"/pg"}`), 0o644)
	steps := []struct {
		verb string
		args []string
		want int
	}{
		{"move-begin", []string{in}, 0},
		{"set", []string{"S0", `"s0u"`}, 0},
		{"set", []string{"W", `"w"`}, 0},
		{"set", []string{"keys", `{"k":"d"}`}, 0},
		{"set", []string{"m1", `{"x":1}`}, 55},
		{"claim", []string{e.state}, 0},
		{"third-copy", []string{e.state}, 0},
		{"set", []string{"S1", `"s1u"`}, 0},
		{"set", []string{"S1", `5`}, 57},
		{"commit", nil, 0},
		{"claim-check", []string{e.state}, 0},
		{"set", []string{"extra_snaps", `["s3"]`}, 0},
		{"set", []string{"pending", `"dg"`}, 0},
		{"finish", nil, 58},
		{"set", []string{"pending", `"other"`}, 57},
		{"set", []string{"ack", `"dg"`}, 0},
		{"set", []string{"pending", `""`}, 0},
		{"finish", nil, 0},
		{"prune", nil, 0},
		{"unmove-begin", nil, 56},
	}
	for _, s := range steps {
		if code, out, errs := run1(s.verb, s.args...); code != s.want {
			t.Fatalf("%s %v: exit %d (want %d)\n%s%s", s.verb, s.args, code, s.want, out, errs)
		}
	}
	r := e.store().Read()
	if r.H.State != handoff.StateHome || r.H.Layout != handoff.LayoutSubvol || r.H.S != "w" || strings.Join(r.H.Snapshots, ",") != "s3" {
		t.Fatalf("%+v", r.H)
	}
	// the other direction
	e2 := newEnv(t)
	e2.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	fd2, rel2 := e2.heldLock(t)
	defer rel2()
	for _, s := range []struct {
		verb string
		args []string
		want int
	}{{"move-begin", []string{in}, 0}, {"unmove-begin", nil, 0}, {"unmove-begin", nil, 0}, {"commit", nil, 55}, {"unmove-end", nil, 0}, {"unmove-end", nil, 55}} {
		if code, out, errs := do(t, d, e2.vargs(fd2, s.verb, s.args...)); code != s.want {
			t.Fatalf("%s: exit %d (want %d)\n%s%s", s.verb, code, s.want, out, errs)
		}
	}
	if r := e2.store().Read(); r.H.State != handoff.StateHome || r.H.Layout != handoff.LayoutDirs || r.H.AsideID != "" {
		t.Fatalf("%+v", r.H)
	}
}

// the program reads `status --json` with jq: the fields it names
func TestStatusJSONHasTheProgramsFields(t *testing.T) {
	e := newEnv(t)
	d := testDeps(verbFacts(e))
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	fd, release := e.heldLock(t)
	defer release()
	in := filepath.Join(t.TempDir(), "m0.json")
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","pg_run":"/pg"}`), 0o644)
	do(t, d, e.vargs(fd, "move-begin", in))
	do(t, d, e.vargs(fd, "set", "W", `"wu"`))
	code, out, _ := do(t, d, e.vargs(0, "status", "--json"))
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 0 {
		t.Fatalf("%d %v %s", code, err, out)
	}
	for k, want := range map[string]any{"readable": true, "host": "node-b", "state": "moving", "layout": "dirs", "epoch": float64(3), "aside_id": "a1", "s0_id": "s0", "s1_id": "s1", "s2_id": "s2", "w_path": "/w", "pg_run": "/pg", "W": "wu"} {
		if m[k] != want {
			t.Errorf("%s = %v, want %v", k, m[k], want)
		}
	}
	if n, _ := m["names"].([]any); len(n) != 1 || n[0] != "tree|x|/x" {
		t.Errorf("names %v", m["names"])
	}
	// a readable file with one torn copy is readable: exit 0 (the file changes nothing: F84); the alert asks for health
	p := handoff.RolePaths(e.role)
	b, _ := os.ReadFile(p.Root2)
	os.WriteFile(p.Root2, b[:20], 0o644)
	if code, out, _ := do(t, d, e.vargs(0, "status", "--json")); code != 0 || !strings.Contains(out, `"readable":true`) || !strings.Contains(out, `"healthy":false`) {
		t.Fatalf("one torn copy: %d %s", code, out)
	}
	if code, _, _ := do(t, d, e.vargs(0, "status", "--json", "--require-healthy")); code != exitStatusWarn {
		t.Fatalf("--require-healthy: %d", code)
	}
	os.WriteFile(p.Root1, b[:20], 0o644)
	if code, out, _ := do(t, d, e.vargs(0, "status", "--json")); code != exitTorn || !strings.Contains(out, `"readable":false`) {
		t.Fatalf("both torn: %d %s", code, out)
	}
}

func TestEnvironmentDefaults(t *testing.T) {
	e := newEnv(t)
	t.Setenv("CHOIR_HANDOFF_HOST", "node-b")
	t.Setenv("CHOIR_HANDOFF_ROLE_DIR", e.role)
	t.Setenv("CHOIR_HANDOFF_LOCK_FILE", e.lock)
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	if code, out, _ := do(t, testDeps(facts{}), []string{"status", "--json"}); code != 0 || !strings.Contains(out, `"state":"home"`) {
		t.Fatalf("%d %s", code, out)
	}
}

func TestMoveBeginRefusesTrailingData(t *testing.T) {
	e := newEnv(t)
	d := testDeps(verbFacts(e))
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	fd, release := e.heldLock(t)
	defer release()
	in := filepath.Join(t.TempDir(), "m0.json")
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","pg_run":"/pg"} {"aside_id":"evil"}`), 0o644)
	if code, _, errs := do(t, d, e.vargs(fd, "move-begin", in)); code != exitRefused || !strings.Contains(errs, "trailing") {
		t.Fatalf("%d %s", code, errs)
	}
	if e.store().Read().H.State != handoff.StateHome {
		t.Fatal("the file changed")
	}
}
