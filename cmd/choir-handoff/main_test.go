//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/handoff"
)

type facts struct {
	place                                  string
	inplace, subvol, mounted, points, left bool
	claim                                  handoff.Claim
	err                                    error
	at                                     string // the uuid SubvolAt reports; "w" when empty
}

func (f facts) Inplace() (bool, string, error)     { return f.inplace, "a tree is gone", f.err }
func (f facts) SubvolumeAtWPath() (bool, error)    { return f.subvol, f.err }
func (f facts) MountedAtStatePlace() (bool, error) { return f.mounted, f.err }
func (f facts) Points() (bool, string, error)      { return f.points, "bare name", f.err }
func (f facts) StateMount() (handoff.StateMount, error) {
	if !f.subvol {
		return handoff.StateMount{}, f.err
	}
	return handoff.StateMount{Place: f.place, MountedUUID: "0a0a0a0a-0000-4000-8000-00000000000a", WUUID: "0a0a0a0a-0000-4000-8000-00000000000a", MountRW: true}, f.err
}
func (f facts) SubvolAt(string) (handoff.SubvolInfo, error) {
	if f.at != "" {
		return handoff.SubvolInfo{UUID: f.at}, f.err
	}
	return handoff.SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}, f.err
}
func (f facts) ClaimIn(string) (handoff.Claim, error) {
	return f.claim, f.err
}
func (f facts) LeftMarker() (int64, bool, error) { return 0, f.left, f.err }

func testDeps(f facts) deps {
	return deps{fs: handoff.OSFS{}, facts: func(w, place, r string, _ handoff.Roots) handoff.Facts { f.place = place; return f }}
}

type env struct {
	role, state, lock string
}

func newEnv(t *testing.T) env {
	d := t.TempDir()
	e := env{role: filepath.Join(d, "role"), state: filepath.Join(d, "state"), lock: filepath.Join(d, "gate.lock")}
	for _, p := range []string{e.role, e.state} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e env) args(cmd string, extra ...string) []string {
	return append([]string{cmd, "--host", "node-b", "--role-dir", e.role, "--lock-file", e.lock, "--lock-wait", "200ms"}, extra...)
}

func (e env) write(t *testing.T, f handoff.File, o handoff.WriteOpts) (*handoff.Reading, error) {
	l, err := handoff.AcquireLock(e.lock, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st := e.store()
	return st.Write(l, handoff.Derived{File: f, Pred: st.Read().Pred()}, o)
}

func (e env) store() *handoff.Store {
	p := handoff.RolePaths(e.role)
	p.State = filepath.Join(e.state, handoff.StateCopyName)
	return &handoff.Store{FS: handoff.OSFS{}, P: p, Me: "node-b", LockFile: e.lock}
}

func do(t *testing.T, d deps, args []string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb, d)
	return code, out.String(), errb.String()
}

func list(t *testing.T, dir string) string {
	ents, _ := os.ReadDir(dir)
	var n []string
	for _, e := range ents {
		fi, _ := e.Info()
		n = append(n, e.Name()+":"+fi.ModTime().String()+":"+string(rune('0'+fi.Size()%10)))
	}
	return strings.Join(n, ",")
}

func TestInitHomeTakesNoStateDir(t *testing.T) {
	e := newEnv(t)
	if code, _, _ := do(t, testDeps(facts{inplace: true}), e.args("init-home", "--epoch", "3", "--w-path", "/x", "--state-dir", e.state)); code != exitUsage {
		t.Fatalf("init-home accepted --state-dir: %d", code)
	}
	if code, _, _ := do(t, testDeps(facts{}), e.args("restore-handoff", "--w-path", "/x", "--state-dir", e.state)); code != exitUsage {
		t.Fatalf("restore-handoff accepted a free --state-dir: %d", code)
	}
}

// wantHeld and wantFree are what status prints: /proc/locks on Linux; elsewhere it takes no probe and says unknown.
func wantHeld() string {
	if runtime.GOOS == "linux" {
		return "held"
	}
	return "unknown"
}

func wantFree() string {
	if runtime.GOOS == "linux" {
		return "free"
	}
	return "unknown"
}

func TestUsage(t *testing.T) {
	d := testDeps(facts{})
	for _, a := range [][]string{{}, {"nope"}, {"status"}, {"status", "--host", "x", "extra"}, {"init-home", "--host", "x"}, {"restore-handoff", "--host", "x"}, {"init-home", "--bogus"}} {
		if code, _, _ := do(t, d, a); code != exitUsage {
			t.Errorf("%v: exit %d", a, code)
		}
	}
	if code, out, _ := do(t, d, []string{"help"}); code != 0 || !strings.Contains(out, "exit codes") {
		t.Errorf("help: %d", code)
	}
}

func TestExitCodesAreDistinct(t *testing.T) {
	seen := map[int]string{}
	for r, c := range refusalCodes {
		if o, dup := seen[c]; dup {
			t.Errorf("exit %d is both %s and %s", c, o, r)
		}
		seen[c] = r
		for _, reserved := range []int{exitOK, exitUsage, exitRefused, exitAfterWrite, exitLockBusy, exitStatusWarn, exitAbsent, exitTorn, exitConflict, exitForeign, exitUnsupported} {
			if c == reserved {
				t.Errorf("%s uses reserved code %d", r, c)
			}
		}
	}
}

func TestStatus(t *testing.T) {
	e := newEnv(t)
	d := testDeps(facts{})
	code, out, _ := do(t, d, e.args("status"))
	if code != exitAbsent || !strings.Contains(out, "condition=absent") {
		t.Fatalf("absent: %d %s", code, out)
	}
	good := handoff.File{Host: "node-b", State: handoff.StateHome, Token: 5, Layout: handoff.LayoutSubvol}
	if _, err := e.write(t, good, handoff.WriteOpts{CreateState: true}); err != nil {
		t.Fatal(err)
	}
	code, out, _ = do(t, d, append(e.args("status"), "--state-dir", e.state))
	if code != exitOK {
		t.Fatalf("healthy: %d %s", code, out)
	}
	for _, want := range []string{"host=node-b", "condition=readable", "state=home", "token=5", "layout=subvol", "sequence=1", "copy.root-1=whole sequence=1", "copy.root-2=whole sequence=1", "copy.state=whole sequence=1", "healthy=true", "lock=" + wantFree()} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("status output lacks %q:\n%s", want, out)
		}
	}
	// one copy torn: readable, warn
	p := handoff.RolePaths(e.role)
	b, _ := os.ReadFile(p.Root2)
	os.WriteFile(p.Root2, b[:20], 0o644)
	code, out, _ = do(t, d, append(e.args("status"), "--state-dir", e.state))
	if code != 0 || !strings.Contains(out, "copy.root-2=torn") || !strings.Contains(out, "healthy=false") || !strings.Contains(out, "state=home") {
		t.Fatalf("one torn: %d %s", code, out)
	}
	// both torn
	os.WriteFile(p.Root1, b[:20], 0o644)
	if code, out, _ = do(t, d, e.args("status")); code != exitTorn || strings.Contains(out, "\nstate=") {
		t.Fatalf("both torn: %d %s", code, out)
	}
	// foreign, conflict, unsupported
	other, _ := handoff.Encode(handoff.File{Host: "node-a", State: handoff.StateSite}, 3)
	os.WriteFile(p.Root1, other, 0o644)
	os.WriteFile(p.Root2, other, 0o644)
	if code, _, _ = do(t, d, e.args("status")); code != exitForeign {
		t.Fatalf("foreign: %d", code)
	}
	a, _ := handoff.Encode(good, 4)
	c, _ := handoff.Encode(handoff.File{Host: "node-b", State: handoff.StateHome, Token: 6, Layout: handoff.LayoutSubvol}, 4)
	os.WriteFile(p.Root1, a, 0o644)
	os.WriteFile(p.Root2, c, 0o644)
	if code, _, _ = do(t, d, e.args("status")); code != exitConflict {
		t.Fatalf("conflict: %d", code)
	}
	// json
	os.WriteFile(p.Root2, a, 0o644)
	code, out, _ = do(t, d, append(e.args("status"), "--json"))
	var js statusJSON
	if err := json.Unmarshal([]byte(out), &js); err != nil || code != 0 || js.State != "home" || *js.Token != 5 || js.Copies["state"] != "not-in-play" || !js.Healthy {
		t.Fatalf("json: %d %v %+v", code, err, js)
	}
}

// TestStatusUnderHeldLock is measurement line 14's "status under a held lock" (F17): it answers, takes no lock, changes nothing, does not wait.
func TestStatusUnderHeldLock(t *testing.T) {
	e := newEnv(t)
	d := testDeps(facts{})
	if _, err := e.write(t, handoff.File{Host: "node-b", State: handoff.StateSealing, Token: 6, Layout: handoff.LayoutSubvol}, handoff.WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	l, err := handoff.AcquireLock(e.lock, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	before := list(t, e.role)
	args := e.args("status")
	args = append(args, "--lock-wait", "1h") // a status that waited would hang here
	start := time.Now()
	done := make(chan struct{})
	var code int
	var out string
	go func() { code, out, _ = do(t, d, args); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("status blocked under a held lock")
	}
	if time.Since(start) > 5*time.Second || code != exitOK || !strings.Contains(out, "state=sealing") || !strings.Contains(out, "lock="+wantHeld()) {
		t.Fatalf("status under a held lock: %d after %v\n%s", code, time.Since(start), out)
	}
	if list(t, e.role) != before {
		t.Fatal("status changed the role directory")
	}
	// the lock is still ours: status took none and let none go
	if _, err := handoff.AcquireLock(e.lock, 0); !errors.Is(err, handoff.ErrLockBusy) {
		t.Fatalf("the lock was released or taken by status: %v", err)
	}
	// and with the lock file absent status creates nothing
	e2 := newEnv(t)
	do(t, d, e2.args("status"))
	if _, err := os.Stat(e2.lock); err == nil {
		t.Fatal("status created the lock file")
	}
}

func TestInitHomeCommand(t *testing.T) {
	e := newEnv(t)
	good := facts{inplace: true, points: true}
	// refusals
	refusals := []struct {
		name string
		f    facts
		args []string
		want int
	}{
		{"not in place", facts{inplace: false}, nil, 34},
		{"subvolume exists", facts{inplace: true, subvol: true}, nil, 35},
		{"mounted", facts{inplace: true, mounted: true}, nil, 36},
		{"a fact unreadable", facts{inplace: true, err: errors.New("eio")}, nil, 37},
	}
	for _, c := range refusals {
		code, _, errs := do(t, testDeps(c.f), e.args("init-home", "--epoch", "3", "--w-path", "/top/state"))
		if code != c.want || !strings.Contains(errs, "refused") {
			t.Errorf("%s: %d %s", c.name, code, errs)
		}
		if _, err := os.Stat(handoff.RolePaths(e.role).Root1); err == nil {
			t.Fatalf("%s: wrote a file", c.name)
		}
	}
	if code, _, _ := do(t, testDeps(good), e.args("init-home", "--epoch", "0", "--w-path", "/x")); code != 38 {
		t.Errorf("epoch 0: %d", code)
	}
	// the lock held: nothing is written, exit 6
	l, err := handoff.AcquireLock(e.lock, 0)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errs := do(t, testDeps(good), e.args("init-home", "--epoch", "3", "--w-path", "/x"))
	if code != exitLockBusy || !strings.Contains(errs, "lock") {
		t.Errorf("busy: %d %s", code, errs)
	}
	if _, err := os.Stat(handoff.RolePaths(e.role).Root1); err == nil {
		t.Fatal("wrote a file without the lock")
	}
	l.Close()
	// accepted
	code, out, errs := do(t, testDeps(good), e.args("init-home", "--epoch", "3", "--w-path", "/x"))
	if code != 0 || !strings.Contains(out, "home(3) layout dirs") {
		t.Fatalf("init-home: %d %s %s", code, out, errs)
	}
	if code, _, _ := do(t, testDeps(good), e.args("status")); code != 0 {
		t.Fatalf("status after init-home: %d", code)
	}
	// a second one: a readable copy exists
	if code, _, _ := do(t, testDeps(good), e.args("init-home", "--epoch", "3", "--w-path", "/x")); code != 30 {
		t.Fatalf("init-home twice: %d", code)
	}
	// the lock is released after the run
	l2, err := handoff.AcquireLock(e.lock, 0)
	if err != nil {
		t.Fatalf("the command kept the lock: %v", err)
	}
	l2.Close()
}

func TestRestoreHandoffCommand(t *testing.T) {
	e := newEnv(t)
	cp := handoff.File{Host: "node-b", State: handoff.StateRelaid, Token: 4, Layout: handoff.LayoutSubvol, W: "0a0a0a0a-0000-4000-8000-00000000000a"}
	b, _ := handoff.Encode(cp, 9)
	if err := os.WriteFile(filepath.Join(e.state, handoff.StateCopyName), b, 0o644); err != nil {
		t.Fatal(err)
	}
	args := e.args("restore-handoff", "--state-place", e.state, "--w-path", "/x")
	ok := facts{points: true, subvol: true, claim: handoff.Claim{Site: "node-b", Epoch: 4, Phase: "home"}}
	for _, c := range []struct {
		name string
		f    facts
		want int
	}{
		{"no mount points", facts{subvol: true, claim: ok.claim}, 43},
		{"no subvolume", facts{points: true, claim: ok.claim}, 44},
		{"claim", facts{points: true, subvol: true, claim: handoff.Claim{Site: "node-b", Epoch: 5, Phase: "home"}}, 45},
		{"left marker", facts{points: true, subvol: true, claim: ok.claim, left: true}, 46},
		{"unreadable", facts{points: true, err: errors.New("eio")}, 37},
	} {
		if code, _, errs := do(t, testDeps(c.f), args); code != c.want {
			t.Errorf("%s: %d %s", c.name, code, errs)
		}
	}
	if code, out, errs := do(t, testDeps(ok), args); code != 0 || !strings.Contains(out, "relaid(4) layout subvol") {
		t.Fatalf("restore-handoff: %d %s %s", code, out, errs)
	}
	if code, _, _ := do(t, testDeps(ok), args); code != 30 {
		t.Fatalf("again: %d", code)
	}
	// the copy inside the state absent
	e2 := newEnv(t)
	if code, _, _ := do(t, testDeps(ok), e2.args("restore-handoff", "--state-place", e2.state, "--w-path", "/x")); code != 40 {
		t.Fatalf("no state copy: %d", code)
	}
	// moving: the owner's
	mv, _ := handoff.Encode(handoff.File{Host: "node-b", State: handoff.StateMoving, Token: 4, Layout: handoff.LayoutDirs}, 9)
	os.WriteFile(filepath.Join(e2.state, handoff.StateCopyName), mv, 0o644)
	if code, _, errs := do(t, testDeps(ok), e2.args("restore-handoff", "--state-place", e2.state, "--w-path", "/x")); code != 42 || !strings.Contains(errs, "owner") {
		t.Fatalf("moving: %d %s", code, errs)
	}
}
