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
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","wb_path":"/wb","wt_id":"wt","pg_run":"/pg"}`), 0o644)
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
	dB := d
	dB = testDeps(facts{subvol: true, points: true, inplace: true, at: "0b0b0b0b-0000-4000-8000-00000000000b", claim: handoff.Claim{Site: "node-b", Epoch: 3, Phase: "home"}})
	run1 := func(dd deps, verb string, rest ...string) (int, string, string) {
		if verb == "settle" || verb == "finish" || verb == "prune" || verb == "set" && (rest[0] == "extra_snaps" || rest[0] == "pending" || rest[0] == "ack") {
			return do(t, dd, append([]string{"--state-dir", e.state}, e.vargs(fd, verb, rest...)...)) // from m12b on W's directory is named
		}
		return do(t, dd, e.vargs(fd, verb, rest...))
	}
	in := filepath.Join(t.TempDir(), "m0.json")
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x","link|y|/y"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","wb_path":"/wb","wt_id":"wt","pg_run":"/pg"}`), 0o644)
	steps := []struct {
		inB  bool // the directory the facts name is B
		verb string
		args []string
		want int
	}{
		{true, "move-begin", []string{in}, 0},
		{true, "set", []string{"S0", `"5050505a-0000-4000-8000-0000000000a0"`}, 0},
		{true, "set", []string{"B", `"0b0b0b0b-0000-4000-8000-00000000000b"`}, 0},
		{true, "set", []string{"keys", `{"k":"d"}`}, 0},
		{true, "set", []string{"m1", `{"x":1}`}, 55},
		{true, "claim", []string{e.state}, 0},
		{true, "third-copy", []string{e.state}, 0},
		{false, "set", []string{"W", `"0a0a0a0a-0000-4000-8000-00000000000a"`}, 0},
		{false, "set", []string{"S1", `"5151515a-0000-4000-8000-0000000000a1"`}, 57},
		{false, "commit", nil, 0},
		{false, "claim-check", []string{e.state}, 63},
		{false, "finish", nil, 63},
		{false, "settle", []string{"5151515a-0000-4000-8000-0000000000a1"}, 0},
		{false, "settle", []string{"5151515a-0000-4000-8000-0000000000a1"}, 0},
		{false, "claim-check", []string{e.state}, 0},
		{false, "set", []string{"extra_snaps", `["s3"]`}, 0},
		{false, "set", []string{"pending", `"dg"`}, 0},
		{false, "finish", nil, 58},
		{false, "set", []string{"pending", `"other"`}, 57},
		{false, "set", []string{"ack", `"dg"`}, 0},
		{false, "set", []string{"pending", `""`}, 0},
		{false, "finish", nil, 0},
		{false, "prune", nil, 0},
		{false, "unmove-begin", nil, 56},
	}
	for _, s := range steps {
		dd := d
		if s.inB {
			dd = dB
		}
		if code, out, errs := run1(dd, s.verb, s.args...); code != s.want {
			t.Fatalf("%s %v: exit %d (want %d)\n%s%s", s.verb, s.args, code, s.want, out, errs)
		}
	}
	r := e.store().Read()
	if r.H.State != handoff.StateHome || r.H.Layout != handoff.LayoutSubvol || r.H.S != "0a0a0a0a-0000-4000-8000-00000000000a" || strings.Join(r.H.Snapshots, ",") != "s3" {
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
	}{{"move-begin", []string{in}, 0}, {"unmove-begin", nil, 0}, {"unmove-begin", nil, 0}, {"commit", nil, 55}, {"set", []string{"B", `"0b0b0b0b-0000-4000-8000-00000000000b"`}, 55}, {"unmove-end", nil, 0}, {"unmove-end", nil, 55}} {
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
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","wb_path":"/wb","wt_id":"wt","pg_run":"/pg"}`), 0o644)
	do(t, d, e.vargs(fd, "move-begin", in))
	do(t, d, e.vargs(fd, "set", "B", `"0b0b0b0b-0000-4000-8000-00000000000b"`))
	do(t, d, e.vargs(fd, "set", "W", `"0a0a0a0a-0000-4000-8000-00000000000a"`))
	code, out, _ := do(t, d, e.vargs(0, "status", "--json"))
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 0 {
		t.Fatalf("%d %v %s", code, err, out)
	}
	for k, want := range map[string]any{"readable": true, "host": "node-b", "state": "moving", "layout": "dirs", "epoch": float64(3), "aside_id": "a1", "s0_id": "s0", "s1_id": "s1", "s2_id": "s2", "w_path": "/w", "pg_run": "/pg", "W": "0a0a0a0a-0000-4000-8000-00000000000a"} {
		if m[k] != want {
			t.Errorf("%s = %v, want %v", k, m[k], want)
		}
	}
	if n, _ := m["names"].([]any); len(n) != 1 || n[0] != "tree|x|/x" {
		t.Errorf("names %v", m["names"])
	}
	for k, want := range map[string]any{"B": "0b0b0b0b-0000-4000-8000-00000000000b", "wb_path": "/wb", "wt_id": "wt", "c3_pending": true, "both_roots": true, "gate": false} {
		if m[k] != want {
			t.Errorf("%s = %v, want %v", k, m[k], want)
		}
	}
	// one torn root while the file reads moving: the owner's repair, exit 17, and the gate says no
	p := handoff.RolePaths(e.role)
	b, _ := os.ReadFile(p.Root2)
	os.WriteFile(p.Root2, b[:20], 0o644)
	if code, out, _ := do(t, d, e.vargs(0, "status", "--json")); code != exitOwnerRepair || !strings.Contains(out, `"readable":false`) || !strings.Contains(out, `"condition":"owner-repair"`) || !strings.Contains(out, `"gate":false`) {
		t.Fatalf("one torn copy in moving: %d %s", code, out)
	}
	if code, out, _ := do(t, d, e.vargs(0, "gate")); code != exitOwnerRepair || !strings.HasPrefix(out, "gate: false") {
		t.Fatalf("gate with one torn copy in moving: %d %s", code, out)
	}
	// a finished state with one torn copy is readable (F84); the alert asks for health
	e3 := newEnv(t)
	e3.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutSubvol}, handoff.WriteOpts{})
	p3 := handoff.RolePaths(e3.role)
	b3, _ := os.ReadFile(p3.Root2)
	os.WriteFile(p3.Root2, b3[:20], 0o644)
	if code, out, _ := do(t, d, e3.vargs(0, "status", "--json")); code != 0 || !strings.Contains(out, `"readable":true`) || !strings.Contains(out, `"healthy":false`) {
		t.Fatalf("one torn copy: %d %s", code, out)
	}
	if code, _, _ := do(t, d, e3.vargs(0, "status", "--json", "--require-healthy")); code != exitStatusWarn {
		t.Fatalf("--require-healthy: %d", code)
	}
	if code, out, _ := do(t, d, e3.vargs(0, "gate")); code != 0 || !strings.HasPrefix(out, "gate: true") {
		t.Fatalf("gate in home of layout subvol with a root torn: %d %s", code, out)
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
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","wb_path":"/wb","wt_id":"wt","pg_run":"/pg"} {"aside_id":"evil"}`), 0o644)
	if code, _, errs := do(t, d, e.vargs(fd, "move-begin", in)); code != exitRefused || !strings.Contains(errs, "trailing") {
		t.Fatalf("%d %s", code, errs)
	}
	if e.store().Read().H.State != handoff.StateHome {
		t.Fatal("the file changed")
	}
}

// the gate predicate: no parsing in the caller, one line, and a distinct exit for each way it can be false
func TestGateAndStatusExitCodes(t *testing.T) {
	file := func(st handoff.State, ly handoff.Layout, pending bool) handoff.File {
		return handoff.File{Host: "node-b", State: st, Token: 3, Layout: ly, C3Pending: pending}
	}
	for _, c := range []struct {
		name string
		f    handoff.File
		want int
		out  string
	}{
		{"home subvol", file(handoff.StateHome, handoff.LayoutSubvol, false), 0, "gate: true"},
		{"relaid settled", file(handoff.StateRelaid, handoff.LayoutSubvol, false), 0, "gate: true"},
		{"relaid pending", file(handoff.StateRelaid, handoff.LayoutSubvol, true), exitGateFalse, "pending"},
		{"moving", file(handoff.StateMoving, handoff.LayoutDirs, true), exitGateFalse, "moving"},
		{"home dirs", file(handoff.StateHome, handoff.LayoutDirs, false), exitGateFalse, "dirs"},
	} {
		e := newEnv(t)
		e.write(t, c.f, handoff.WriteOpts{DeferState: c.f.C3Pending})
		for _, args := range [][]string{{"gate"}, {"status", "--gate"}} {
			code, out, _ := do(t, testDeps(facts{}), e.vargs(0, args[0], args[1:]...))
			if code != c.want || !strings.Contains(out, c.out) || strings.Count(out, "\n") != 1 {
				t.Errorf("%s %v: %d %q", c.name, args, code, out)
			}
		}
	}
	// roots two writes apart
	e := newEnv(t)
	p := handoff.RolePaths(e.role)
	for i, path := range []string{p.Root1, p.Root2} {
		b, err := handoff.Encode(handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutSubvol}, uint64(4+2*i))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(path, b, 0o644)
	}
	if code, out, _ := do(t, testDeps(facts{}), e.vargs(0, "status")); code != exitSplit || !strings.Contains(out, "condition=split") {
		t.Fatalf("split: %d %s", code, out)
	}
	if code, _, _ := do(t, testDeps(facts{}), e.vargs(0, "gate")); code != exitSplit {
		t.Fatalf("gate on split roots: %d", code)
	}
	// no copy at all
	if code, _, _ := do(t, testDeps(facts{}), newEnv(t).vargs(0, "gate")); code != exitAbsent {
		t.Fatalf("gate with no copy: %d", code)
	}
}

// gate takes no flag that makes it another question
func TestGateFlagsAreUsageErrors(t *testing.T) {
	e := newEnv(t)
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutSubvol}, handoff.WriteOpts{})
	d := testDeps(facts{})
	for _, args := range [][]string{{"status", "--gate", "--json"}, {"status", "--gate", "--require-healthy"}, {"gate", "--gate=false"}, {"gate", "--json"}, {"gate", "--require-healthy"}, {"gate", "--gate"}} {
		code, out, _ := do(t, d, e.vargs(0, args[0], args[1:]...))
		if code != exitUsage || strings.Contains(out, "gate: ") {
			t.Errorf("%v: exit %d, out %q", args, code, out)
		}
	}
	if code, out, _ := do(t, d, e.vargs(0, "gate")); code != 0 || !strings.HasPrefix(out, "gate: true") {
		t.Errorf("gate: %d %s", code, out)
	}
}

// home of layout dirs with one root torn or absent: unmove-begin says owner-repair (64), and nothing is written
func TestUnmoveBeginWithALoneHomeRootIsOwnerRepair(t *testing.T) {
	for _, torn := range []bool{false, true} {
		e := newEnv(t)
		d := testDeps(verbFacts(e))
		e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
		p := handoff.RolePaths(e.role)
		if torn {
			b, _ := os.ReadFile(p.Root2)
			os.WriteFile(p.Root2, b[:20], 0o644)
		} else {
			os.Remove(p.Root2)
		}
		fd, release := e.heldLock(t)
		before, _ := os.ReadFile(p.Root1)
		if code, _, errs := do(t, d, e.vargs(fd, "unmove-begin")); code != 64 || !strings.Contains(errs, "owner-repair") {
			t.Errorf("torn=%v: exit %d %s", torn, code, errs)
		}
		after, _ := os.ReadFile(p.Root1)
		release()
		if string(before) != string(after) {
			t.Errorf("torn=%v: root 1 changed", torn)
		}
	}
}

// the real system facts, pointed at a scratch tree by the environment, read nothing of the host's: whatever the
// answer on this platform, no production path is named in it
func TestRealFactsReadOnlyTheEnvironmentsRoots(t *testing.T) {
	e := newEnv(t)
	tmp := t.TempDir()
	mi := filepath.Join(tmp, "mountinfo")
	os.WriteFile(mi, nil, 0o644)
	t.Setenv("CHOIR_HANDOFF_GO_CHOIR", filepath.Join(tmp, "gc"))
	t.Setenv("CHOIR_HANDOFF_PGDATA", filepath.Join(tmp, "pg"))
	t.Setenv("CHOIR_HANDOFF_STATE_PLACE", filepath.Join(tmp, "place"))
	t.Setenv("CHOIR_HANDOFF_W_PATH", filepath.Join(tmp, "w"))
	t.Setenv("CHOIR_HANDOFF_MOUNTINFO", mi)
	fd, release := e.heldLock(t)
	defer release()
	for _, args := range [][]string{{"init-home", "--epoch", "3"}, {"restore-handoff"}} {
		_, out, errs := do(t, defaultDeps(), append([]string{"--lock-held", strconv.Itoa(fd)}, e.vargs(0, args[0], args[1:]...)...))
		t.Logf("%v: %s%s", args, out, errs)
		for _, bad := range []string{"/var/lib/", "/proc/"} {
			if strings.Contains(out+errs, bad) {
				t.Errorf("%v names %s: %s%s", args, bad, out, errs)
			}
		}
	}
	// the flags are the same set
	if code, _, errs := do(t, defaultDeps(), e.vargs(fd, "init-home", "--epoch", "3", "--go-choir", filepath.Join(tmp, "gc"), "--pgdata", filepath.Join(tmp, "pg"), "--mountinfo", mi, "--state-place", filepath.Join(tmp, "place"), "--w-path", filepath.Join(tmp, "w"))); strings.Contains(errs, "/var/lib/") {
		t.Errorf("flags: %d %s", code, errs)
	}
}

// status --json says which tree the tool reads
func TestStatusJSONReportsItsRoots(t *testing.T) {
	e := newEnv(t)
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	get := func() map[string]any {
		_, out, _ := do(t, testDeps(facts{}), e.vargs(0, "status", "--json"))
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatal(err, out)
		}
		return m["roots"].(map[string]any)
	}
	r := get()
	for k, want := range map[string]string{"go_choir": "/var/lib/go-choir", "pgdata": "/var/lib/postgresql/17", "state_place": "/var/lib/choir-state", "mountinfo": "/proc/self/mountinfo"} {
		if r[k] != want {
			t.Errorf("default %s = %v, want %s", k, r[k], want)
		}
	}
	t.Setenv("CHOIR_HANDOFF_GO_CHOIR", "/x/gc")
	t.Setenv("CHOIR_HANDOFF_PGDATA", "/x/pg")
	t.Setenv("CHOIR_HANDOFF_STATE_PLACE", "/x/place")
	t.Setenv("CHOIR_HANDOFF_MOUNTINFO", "/x/mi")
	r = get()
	for k, want := range map[string]string{"go_choir": "/x/gc", "pgdata": "/x/pg", "state_place": "/x/place", "mountinfo": "/x/mi"} {
		if r[k] != want {
			t.Errorf("set %s = %v, want %s", k, r[k], want)
		}
	}
}

// the state place the flag or the variable names reaches the facts of every verb and repair (it is not dropped or overwritten)
func TestStatePlaceReachesTheFacts(t *testing.T) {
	e := newEnv(t)
	var seen []string
	d := deps{fs: handoff.OSFS{}, facts: func(w, place, r string, roots handoff.Roots) handoff.Facts {
		if place != "" {
			roots.StatePlace = place
		}
		seen = append(seen, roots.StatePlace)
		return facts{subvol: true, points: true, inplace: true}
	}}
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	t.Setenv("CHOIR_HANDOFF_STATE_PLACE", "/env/place")
	do(t, d, e.vargs(0, "claim-check", e.state))
	if len(seen) != 1 || seen[0] != "/env/place" {
		t.Fatalf("a verb: %v", seen)
	}
	seen = nil
	do(t, d, e.vargs(0, "restore-handoff", "--w-path", "/w"))
	if len(seen) != 1 || seen[0] != "/env/place" {
		t.Fatalf("restore-handoff from the variable: %v", seen)
	}
	seen = nil
	do(t, d, e.vargs(0, "restore-handoff", "--w-path", "/w", "--state-place", "/flag/place"))
	if len(seen) != 1 || seen[0] != "/flag/place" {
		t.Fatalf("restore-handoff from the flag: %v", seen)
	}
	seen = nil
	do(t, d, e.vargs(0, "--state-place", "/before/place", "claim-check", e.state))
	if len(seen) != 1 || seen[0] != "/before/place" {
		t.Fatalf("a flag before the verb: %v", seen)
	}
}

// a run whose places differ from the defaults says so on stderr, once, and refuses nothing; the defaults say nothing
func TestMutatingVerbsAnnounceTheirRoots(t *testing.T) {
	e := newEnv(t)
	d := testDeps(verbFacts(e))
	e.write(t, handoff.File{Host: "node-b", State: handoff.StateHome, Token: 3, Layout: handoff.LayoutDirs}, handoff.WriteOpts{})
	fd, release := e.heldLock(t)
	defer release()
	in := filepath.Join(t.TempDir(), "m0.json")
	os.WriteFile(in, []byte(`{"aside_id":"a1","names":["tree|x|/x"],"s0_id":"s0","s1_id":"s1","s2_id":"s2","w_path":"/w","wb_path":"/wb","wt_id":"wt","pg_run":"/pg"}`), 0o644)
	code, _, errs := do(t, d, e.vargs(fd, "move-begin", in))
	// the role dir of this env is not the default: the verb says so, and only that
	if code != 0 || strings.Count(errs, "roots differ from the defaults") != 1 || strings.Contains(errs, "go_choir=") || strings.Contains(errs, "w_path=") {
		t.Fatalf("one place differs: %d %s", code, errs)
	}
	code, _, errs = do(t, d, e.vargs(fd, "unmove-begin"))
	if code != 0 || strings.Count(errs, "roots differ from the defaults") != 1 || !strings.Contains(errs, "role_dir="+e.role) {
		t.Fatalf("%d %s", code, errs)
	}
	t.Setenv("CHOIR_HANDOFF_GO_CHOIR", "/x/gc")
	t.Setenv("CHOIR_HANDOFF_W_PATH", "/x/w")
	_, _, errs = do(t, d, e.vargs(fd, "unmove-end"))
	if !strings.Contains(errs, "go_choir=/x/gc") || !strings.Contains(errs, "w_path=/x/w") {
		t.Fatalf("%s", errs)
	}
	// status --json reports w_path and role_dir
	_, out, _ := do(t, d, e.vargs(0, "status", "--json"))
	var m map[string]any
	json.Unmarshal([]byte(out), &m)
	r := m["roots"].(map[string]any)
	if r["w_path"] != "/x/w" || r["role_dir"] != e.role {
		t.Errorf("roots: %v", r)
	}
}
