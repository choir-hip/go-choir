//go:build unix

package handoff

// The verbs the state-move program calls (A.8 m0 to m18, x0 to x5), as functions over Accept, Advance and Write.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type verbEnv struct {
	t     *testing.T
	dir   string // role directory
	state string // where W is mounted
	s     *Store
	f     *fakeFacts
}

func newVerbEnv(t *testing.T) *verbEnv {
	d := t.TempDir()
	e := &verbEnv{t: t, dir: filepath.Join(d, "role"), state: filepath.Join(d, "w")}
	for _, p := range []string{e.dir, e.state} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.s = &Store{FS: OSFS{}, P: RolePaths(e.dir), Me: me, LockFile: tlPath}
	e.f = okFacts()
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	return e
}

func (e *verbEnv) put(f File) {
	e.t.Helper()
	if _, err := e.s.writeNow(tl, f, WriteOpts{}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *verbEnv) file() *File { return e.s.Read().H }

var beginInput = MoveBeginInput{AsideID: "aside-1", Names: []string{"tree|a|/a", "link|b|/b"}, S0ID: "s0", S1ID: "s1", S2ID: "s2", WPath: "/top/w", WbPath: "/top/wb", WtID: "wt", PGRun: "/run/pg"}

func homeDirs(tok int64) File {
	return File{Host: me, State: StateHome, Token: tok, Layout: LayoutDirs}
}

func (e *verbEnv) moving() {
	e.t.Helper()
	e.put(homeDirs(3))
	if _, err := MoveBegin(e.s, tl, e.f, beginInput); err != nil {
		e.t.Fatal(err)
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func (e *verbEnv) set(field, v string) error {
	_, err := SetField(e.s, tl, e.f, field, raw(v))
	return err
}

// building is m0 to m9: B recorded, the claim and the third copy made in B (the state directory is B until W is
// recorded); the store names no state directory, because the writes from here to the commit are deferred.
func (e *verbEnv) building() {
	e.t.Helper()
	e.moving()
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	for _, kv := range [][2]string{{"S0", `"5050505a-0000-4000-8000-0000000000a0"`}, {"B", `"0b0b0b0b-0000-4000-8000-00000000000b"`}, {"keys", `{"k":"d"}`}} {
		if err := e.set(kv[0], kv[1]); err != nil {
			e.t.Fatal(kv[0], err)
		}
	}
	if err := WriteClaim(e.s, tl, e.f, e.state); err != nil {
		e.t.Fatal(err)
	}
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); err != nil {
		e.t.Fatal(err)
	}
}

// frozen is m9w: W recorded (a deferred write); the directory the facts name is now W.
func (e *verbEnv) frozen() {
	e.t.Helper()
	e.building()
	if err := e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`); err != nil {
		e.t.Fatal(err)
	}
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
}

// committed is m12: relaid(e) with c3_pending set, the third copy still the one made in B.
func (e *verbEnv) committed() {
	e.t.Helper()
	e.frozen()
	if _, err := Commit(e.s, tl, e.f); err != nil {
		e.t.Fatal(err)
	}
}

func (e *verbEnv) third() string { return filepath.Join(e.state, StateCopyName) }

// settle is m12b's verb, W mounted at the state directory.
func (e *verbEnv) settle() error {
	e.s.P.State = e.third()
	_, err := Settle(e.s, tl, e.f, "5151515a-0000-4000-8000-0000000000a1")
	return err
}

// relaid is relaid(e) settled: the third copy and then the roots carry the final bytes; every later write rewrites the third copy.
func (e *verbEnv) relaid() {
	e.t.Helper()
	e.committed()
	if err := e.settle(); err != nil {
		e.t.Fatal(err)
	}
}

func TestMoveBegin(t *testing.T) {
	e := newVerbEnv(t)
	if _, err := MoveBegin(e.s, tl, e.f, beginInput); RefusalReason(err) != ReasonNoCopy {
		t.Fatalf("no file: %v", err)
	}
	e.put(homeDirs(3))
	r, err := MoveBegin(e.s, tl, e.f, beginInput)
	if err != nil {
		t.Fatal(err)
	}
	h := r.H
	if h.State != StateMoving || h.Token != 3 || h.Layout != LayoutDirs || h.AsideID != "aside-1" || len(h.Names) != 2 || h.WPath != "/top/w" || h.PGRun != "/run/pg" ||
		strings.Join(h.Snapshots, ",") != "s0,s1,s2" {
		t.Fatalf("%+v", h)
	}
	// again: moving is resumed by unmove only
	if _, err := MoveBegin(e.s, tl, e.f, beginInput); RefusalReason(err) != ReasonNotAccepted {
		t.Fatalf("move-begin in moving: %v", err)
	}
	for name, in := range map[string]MoveBeginInput{
		"no aside":     {Names: beginInput.Names, S0ID: "a", S1ID: "b", S2ID: "c", WPath: "/w", PGRun: "/p"},
		"no names":     {AsideID: "x", S0ID: "a", S1ID: "b", S2ID: "c", WPath: "/w", PGRun: "/p"},
		"equal ids":    {AsideID: "x", Names: beginInput.Names, S0ID: "a", S1ID: "a", S2ID: "c", WPath: "/w", PGRun: "/p"},
		"no w_path":    {AsideID: "x", Names: beginInput.Names, S0ID: "a", S1ID: "b", S2ID: "c", PGRun: "/p"},
		"empty a name": {AsideID: "x", Names: []string{""}, S0ID: "a", S1ID: "b", S2ID: "c", WPath: "/w", PGRun: "/p"},
	} {
		e2 := newVerbEnv(t)
		e2.put(homeDirs(3))
		if _, err := MoveBegin(e2.s, tl, e2.f, in); RefusalReason(err) != ReasonBadValue {
			t.Errorf("%s: %v", name, err)
		}
		if e2.file().State != StateHome {
			t.Errorf("%s: the file changed", name)
		}
	}
	// layouts and states
	for name, f := range map[string]File{
		"home of layout subvol": {Host: me, State: StateHome, Token: 3, Layout: LayoutSubvol},
		"sealed":                {Host: me, State: StateSealed, Token: 3, Layout: LayoutSubvol},
		"relaid":                {Host: me, State: StateRelaid, Token: 3, Layout: LayoutSubvol, W: "w"},
		"another host":          {Host: "node-a", State: StateHome, Token: 3, Layout: LayoutDirs},
	} {
		e3 := newVerbEnv(t)
		if name == "another host" {
			e3.s.Me = "node-a"
			e3.put(f)
			e3.s.Me = me
		} else {
			e3.put(f)
		}
		if _, err := MoveBegin(e3.s, tl, e3.f, beginInput); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSetFieldAndCommit(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	if err := e.set("m1", `{"head":1}`); RefusalReason(err) != ReasonEdge {
		t.Errorf("set m1 (the model has no write for it): %v", err)
	}
	if err := e.set("bogus", `"x"`); RefusalReason(err) != ReasonBadValue {
		t.Errorf("an unknown field: %v", err)
	}
	for field, bad := range map[string]string{"S0": `5`, "W": `""`, "keys": `["a"]`, "S1": `null`, "extra_snaps": `"x"`, "pending": `{}`, "ack": `1`} {
		if err := e.set(field, bad); err == nil {
			t.Errorf("set %s %s accepted", field, bad)
		}
	}
	// m15's fields are not for moving; m4's are not for relaid
	if err := e.set("ack", `"d"`); err == nil {
		t.Error("set ack in moving")
	}
	if _, err := Commit(e.s, tl, e.f); RefusalReason(err) != ReasonIncomplete {
		t.Errorf("commit with nothing recorded: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	for _, kv := range [][2]string{{"S0", `"5050505a-0000-4000-8000-0000000000a0"`}, {"B", `"0b0b0b0b-0000-4000-8000-00000000000b"`}, {"keys", `{"k":"d"}`}} {
		if err := e.set(kv[0], kv[1]); err != nil {
			t.Fatal(kv[0], err)
		}
	}
	if _, err := Commit(e.s, tl, e.f); RefusalReason(err) != ReasonIncomplete {
		t.Errorf("commit without W: %v", err)
	}
	if err := e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`); err != nil {
		t.Fatal(err)
	}
	// recorded once: the same value again is done, another is refused
	if err := e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`); err != nil {
		t.Errorf("the same W again: %v", err)
	}
	if err := e.set("W", `"other"`); err == nil {
		t.Error("W was overwritten")
	}
	r, err := Commit(e.s, tl, e.f)
	if err != nil || r.H.State != StateRelaid || r.H.Layout != LayoutSubvol || r.H.W != "0a0a0a0a-0000-4000-8000-00000000000a" || r.H.S0 != "5050505a-0000-4000-8000-0000000000a0" || r.H.Keys["k"] != "d" || !r.H.C3Pending {
		t.Fatalf("commit: %+v %v", r.H, err)
	}
	if err := e.set("S0", `"x"`); err == nil {
		t.Error("set S0 after the commit")
	}
	if _, err := Commit(e.s, tl, e.f); err == nil {
		t.Error("commit twice")
	}
}

func TestMoveTail(t *testing.T) {
	e := newVerbEnv(t)
	e.relaid()
	if err := e.set("extra_snaps", `["s3"]`); err != nil {
		t.Fatal(err)
	}
	if _, err := Finish(e.s, tl, e.f); err != nil {
		t.Fatalf("finish with nothing pending: %v", err)
	}
	h := e.file()
	if h.State != StateHome || h.Layout != LayoutSubvol || h.S != "0a0a0a0a-0000-4000-8000-00000000000a" || h.AsideID != "aside-1" || strings.Join(h.Snapshots, ",") != "s0,s1,s2,s3" || h.W != "" || h.Names != nil || h.WPath != "" || h.Keys != nil {
		t.Fatalf("finish: %+v", h)
	}
	// m15's fields, in relaid
	e2 := newVerbEnv(t)
	e2.relaid()
	if err := e2.set("extra_snaps", `["s3"]`); err != nil {
		t.Fatal(err)
	}
	if err := e2.set("pending", `"digest-1"`); err != nil {
		t.Fatal(err)
	}
	if _, err := Finish(e2.s, tl, e2.f); RefusalReason(err) != ReasonIncomplete {
		t.Fatalf("finish with a pending digest: %v", err)
	}
	if err := e2.set("ack", `"other"`); err == nil {
		t.Error("an acknowledgement of a digest that is not the pending one")
	}
	if err := e2.set("pending", `""`); err == nil {
		t.Error("the pending digest was cleared without its acknowledgement")
	}
	if err := e2.set("ack", `"digest-1"`); err != nil {
		t.Fatal(err)
	}
	if err := e2.set("pending", `""`); err != nil {
		t.Fatal(err)
	}
	if _, err := Finish(e2.s, tl, e2.f); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e2.file().Snapshots, ","); got != "s0,s1,s2,s3" {
		t.Fatalf("finish kept %s", got)
	}
	// prune: every snapshot id but the last
	if _, err := Prune(e2.s, tl, e2.f); err != nil {
		t.Fatal(err)
	}
	h = e2.file()
	if strings.Join(h.Snapshots, ",") != "s3" || h.AsideID != "aside-1" || h.ExtraSnaps != nil {
		t.Fatalf("prune: %+v", h)
	}
	seq := e2.s.Read().Seq
	if _, err := Prune(e2.s, tl, e2.f); err != nil || e2.s.Read().Seq != seq {
		t.Fatalf("prune twice must be done without a write: %v", err)
	}
	// prune and finish are refused elsewhere
	e3 := newVerbEnv(t)
	e3.moving()
	for name, fn := range map[string]func() error{
		"finish in moving": func() error { _, err := Finish(e3.s, tl, e3.f); return err },
		"prune in moving":  func() error { _, err := Prune(e3.s, tl, e3.f); return err },
	} {
		if err := fn(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestUnmove(t *testing.T) {
	e := newVerbEnv(t)
	e.put(homeDirs(3))
	if _, err := UnmoveBegin(e.s, tl, e.f); err == nil || e.file().State != StateHome {
		t.Fatalf("unmove-begin on a host that never moved: %v", err)
	}
	e.moving()
	e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`)
	r, err := UnmoveBegin(e.s, tl, e.f)
	if err != nil || r.H.State != StateUnmoving || r.H.W != "0a0a0a0a-0000-4000-8000-00000000000a" || r.H.AsideID != "aside-1" {
		t.Fatalf("%+v %v", r.H, err)
	}
	seq := e.s.Read().Seq
	if _, err := UnmoveBegin(e.s, tl, e.f); err != nil || e.s.Read().Seq != seq {
		t.Fatalf("unmove-begin in unmoving is x1's rerun, no write: %v", err)
	}
	if _, err := UnmoveEnd(e.s, tl, e.f); err != nil {
		t.Fatal(err)
	}
	h := e.file()
	if h.State != StateHome || h.Layout != LayoutDirs || h.Token != 3 || h.Names != nil || h.AsideID != "" || h.Snapshots != nil || h.W != "" {
		t.Fatalf("unmove-end: %+v", h)
	}
	e2 := newVerbEnv(t)
	e2.moving()
	if _, err := UnmoveEnd(e2.s, tl, e2.f); err == nil {
		t.Error("unmove-end from moving")
	}
	e3 := newVerbEnv(t)
	e3.relaid()
	if _, err := UnmoveBegin(e3.s, tl, e3.f); err == nil {
		t.Error("unmove-begin after the commit")
	}
}

func TestClaimThirdCopyAndClaimCheck(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	e.set("B", `"0b0b0b0b-0000-4000-8000-00000000000b"`)
	e.set("S0", `"5050505a-0000-4000-8000-0000000000a0"`)
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	// refusals
	e.f.at = SubvolInfo{UUID: "someone-else"}
	if err := WriteClaim(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonIdentity {
		t.Errorf("claim in a directory that is not W: %v", err)
	}
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonIdentity {
		t.Errorf("third copy in a directory that is not W: %v", err)
	}
	e.f.atErr = os.ErrInvalid
	if err := WriteClaim(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonFactUnknown {
		t.Errorf("an unreadable identity: %v", err)
	}
	e.f.atErr = nil
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	if _, err := os.Stat(filepath.Join(e.state, ClaimFileName)); err == nil {
		t.Fatal("a refused claim wrote")
	}
	// the claim
	if err := WriteClaim(e.s, tl, e.f, e.state); err != nil {
		t.Fatal(err)
	}
	c, err := ReadClaim(e.state)
	if err != nil || c != (Claim{Site: me, Epoch: 3, Phase: "home"}) {
		t.Fatalf("%+v %v", c, err)
	}
	fi, _ := os.Stat(filepath.Join(e.state, ClaimFileName))
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("claim mode %v", fi.Mode())
	}
	if err := WriteClaim(e.s, tl, e.f, e.state); err != nil {
		t.Errorf("the same claim again: %v", err)
	}
	os.WriteFile(filepath.Join(e.state, ClaimFileName), []byte(`{"schema":1,"site_id":"node-b","epoch":9,"phase":"quiesced"}`), 0o644)
	if err := WriteClaim(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonClaim {
		t.Errorf("a different claim already there: %v", err)
	}
	os.Remove(filepath.Join(e.state, ClaimFileName))
	WriteClaim(e.s, tl, e.f, e.state)
	// the third copy, then every later write rewrites it
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); err != nil {
		t.Fatal(err)
	}
	third := filepath.Join(e.state, StateCopyName)
	b, _ := os.ReadFile(third)
	if _, seq, st, _ := Decode(b); st != CopyWhole || seq != e.s.Read().Seq {
		t.Fatalf("third copy: %v %d", st, seq)
	}
	e.s.P.State = third
	e.set("keys", `{"k":"d"}`)
	b, _ = os.ReadFile(third)
	if _, seq, st, _ := Decode(b); st != CopyWhole || seq != e.s.Read().Seq {
		t.Fatalf("the later write did not rewrite the third copy: %v %d", st, seq)
	}
	if !e.s.Read().Healthy() {
		t.Error("not healthy")
	}
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`) // deferred: the third copy stays behind
	// a third copy is refused in states it is not made in
	e2 := newVerbEnv(t)
	e2.put(homeDirs(3))
	if err := WriteThirdCopy(e2.s, tl, e2.f, e2.state); err == nil {
		t.Error("a third copy on layout dirs")
	}
	// the check
	if _, err := Commit(e.s, tl, e.f); err != nil {
		t.Fatal(err)
	}
	if _, err := Settle(e.s, tl, e.f, "5151515a-0000-4000-8000-0000000000a1"); err != nil {
		t.Fatal(err)
	}
	e.f.claim = Claim{Site: me, Epoch: 3, Phase: "home"}
	if err := ClaimCheck(e.s, e.f, e.state); err != nil {
		t.Fatalf("claim-check: %v", err)
	}
	e.f.leftPresent = true
	if err := ClaimCheck(e.s, e.f, e.state); RefusalReason(err) != ReasonLeftMarker {
		t.Errorf("left marker: %v", err)
	}
	e.f.leftPresent = false
	e.f.at = SubvolInfo{UUID: "snap"}
	if err := ClaimCheck(e.s, e.f, e.state); RefusalReason(err) != ReasonIdentity {
		t.Errorf("a directory that is not W: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	e.f.claim.Epoch = 4
	if err := ClaimCheck(e.s, e.f, e.state); RefusalReason(err) != ReasonClaim {
		t.Errorf("a claim at another epoch: %v", err)
	}
}
