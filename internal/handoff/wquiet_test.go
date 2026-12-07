//go:build unix

package handoff

// FAILURE LIST of the amendment +w1h (revision 4, "authority goes to a subvolume born read-only"), written
// before the code. Each line is a test below; each can fail.
//
//  1. FIELDS.     B, wb_path, wt_id, w_path, w and c3_pending are in the bytes and in the checksum (flip each: not whole);
//                 Clone keeps them; Wgen is gone; c3_pending is valid only in moving, unmoving and relaid.   TestWQFields
//  2. TABLE.      the new dump's rows: relaid has two move-state rows, m12b when pending and m13 when settled;
//                 moving, unmoving: unmove only.                                                             TestWQRows, TestModelRows*
//  3. NAMES.      move-begin takes wb_path and wt_id and refuses a missing one, wb_path = w_path, wt_id = a snapshot id.
//                                                                                                             TestWQMoveBeginNames
//  4. IDENTITY.   in moving with W unrecorded the state directory is B (the claim and the third copy bind B); once W is
//                 recorded it is W; with neither, refused.                                                    TestWQIdentity
//  5. DEFERRED.   a write with the state copy deferred leaves the third copy untouched, sets pending in the same bytes,
//                 needs no state directory, binds nothing; a write that is not deferred is refused while pending.
//                                                                                                             TestWQDeferred
//  6. COMMIT.     roots only, pending set, no S1 needed, B and W needed.                                      TestWQCommit
//  7. SETTLE.     m12b: third copy first, then the roots with pending cleared and S1; idempotent; refuses without the
//                 state directory, with a directory that is not W, outside relaid, with another S1.          TestWQSettle
//  8. CRASHES.    settle cut at every operation and every crash: always readable, the gate false while pending, a rerun
//                 ends in the one same end state; the three interruption points (after the third copy, after the first
//                 root, after both) are each met.                                                             TestWQSettleCrashPoints
//  9. COMMIT CUT. a cut between the two root renames of the commit reads as relaid and pending; with the higher root
//                 lost, or the lower, every verb and both repairs refuse and nothing is written.            TestWQCommitCut
// 10. LONE ROOT.  a lone root: allowed when it reads a finished state; moving, unmoving, relaid (settled or not) refuse
//                 with the owner-repair condition, torn or absent alike; roots two apart: split.            TestWQLoneRoot, TestWQSplit
// 11. UNMOVE.     unmove-begin needs both roots in every case; sets pending; leaves the third copy; unmove-end clears
//                 it; refused after the commit in every copy configuration.                                  TestWQUnmove, TestWQUnmoveAfterCommit
// 12. GATE.       false while pending, in moving and unmoving, on layout dirs, with a root unreadable in an in-progress
//                 state, with no reading; true only in settled relaid and home of layout subvol.            TestWQGate
// 13. HEALTHY.    a third copy behind (or ahead) of the roots is healthy exactly while pending.            TestWQHealthyPending
// 14. RESTORE.    restore-handoff refuses a third copy reading moving (the owner's repair) and one that carries pending;
//                 it accepts one settled by m12b.                                                           TestWQRestore
// 15. SET B.      B is recorded once, at m5; S1 is no longer a field of set.                                  TestWQSetB

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func wqFile(state State, pending bool) File {
	f := File{Host: me, State: state, Token: 3, Layout: LayoutDirs, AsideID: "aside-1", Names: []string{"tree|a|/a"},
		Snapshots: []string{"s0", "s1", "s2"}, WPath: "/top/w", WbPath: "/top/wb", WtID: "wt", PGRun: "/run/pg",
		S0: "5050505a-0000-4000-8000-0000000000a0", B: "0b0b0b0b-0000-4000-8000-00000000000b", W: "0a0a0a0a-0000-4000-8000-00000000000a", Keys: map[string]string{"k": "d"}, C3Pending: pending}
	if state == StateRelaid {
		f.Layout = LayoutSubvol
	}
	return f
}

const wqThird = "/w/.choir-handoff.json"

func wqPaths() Paths {
	return Paths{Root1: "/role/handoff-1.json", Root2: "/role/handoff-2.json", State: wqThird}
}

func wqStore(m *MemFS) *Store {
	return &Store{FS: m, P: wqPaths(), Me: me, LockFile: tlPath}
}

func wqPut(t *testing.T, m *MemFS, path string, f File, seq uint64) {
	t.Helper()
	m.Put(path, mustEncode(t, f, seq))
}

func wqFacts() *fakeFacts {
	ff := okFacts()
	ff.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	return ff
}

func TestWQFields(t *testing.T) {
	if _, ok := reflect.TypeOf(File{}).FieldByName("Wgen"); ok {
		t.Error("the dead Wgen field is still there")
	}
	f := wqFile(StateMoving, true)
	b := mustEncode(t, f, 5)
	if g, _, st, err := Decode(b); st != CopyWhole || err != nil || !reflect.DeepEqual(g, f) {
		t.Fatalf("round trip: %v %v %+v", st, err, g)
	}
	for _, c := range [][2]string{
		{`"b":"0b0b0b0b-0000-4000-8000-00000000000b"`, `"b":"b-uuiD"`}, {`"wb_path":"/top/wb"`, `"wb_path":"/top/wc"`}, {`"wt_id":"wt"`, `"wt_id":"wu"`},
		{`"w_path":"/top/w"`, `"w_path":"/top/x"`}, {`"w":"0a0a0a0a-0000-4000-8000-00000000000a"`, `"w":"w-uuiD"`}, {`"c3_pending":true`, `"c3_pending":false`},
	} {
		if !bytes.Contains(b, []byte(c[0])) {
			t.Errorf("the bytes do not carry %s", c[0])
			continue
		}
		bad := bytes.Replace(b, []byte(c[0]), []byte(c[1]), 1)
		if _, _, st, _ := Decode(bad); st == CopyWhole {
			t.Errorf("a flipped %s is still whole", c[0])
		}
	}
	g := f.Clone()
	if !reflect.DeepEqual(f, g) {
		t.Errorf("clone differs: %+v", g)
	}
	g.Keys["k"], g.Names[0] = "x", "y"
	if f.Keys["k"] != "d" || f.Names[0] != "tree|a|/a" {
		t.Error("clone aliases")
	}
	// c3_pending only where a third copy can be behind
	for _, st := range []State{StateMoving, StateUnmoving, StateRelaid} {
		ok := wqFile(st, true)
		if st == StateUnmoving {
			ok.Layout = LayoutDirs
		}
		if err := ok.Validate(); err != nil {
			t.Errorf("%s pending: %v", st, err)
		}
	}
	for _, bad := range []File{
		{Host: me, State: StateHome, Layout: LayoutDirs, Token: 1, C3Pending: true},
		{Host: me, State: StateHome, Layout: LayoutSubvol, Token: 1, C3Pending: true},
		{Host: me, State: StateSite, Token: 1, C3Pending: true},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s with c3_pending validated", bad.State)
		}
	}
}

func TestWQRows(t *testing.T) {
	var m12b, m13 int
	for _, r := range AcceptRows {
		if r.State == StateRelaid && r.Op == OpMoveState {
			switch r.Start {
			case "m12b":
				m12b++
			case "m13":
				m13++
			}
		}
	}
	if m12b != 1 || m13 != 1 {
		t.Fatalf("relaid move-state rows: m12b %d, m13 %d", m12b, m13)
	}
	for _, c := range []struct {
		f     File
		op    Op
		start string
		ok    bool
	}{
		{wqFile(StateRelaid, true), OpMoveState, "m12b", true},
		{wqFile(StateRelaid, false), OpMoveState, "m13", true},
		{wqFile(StateRelaid, true), OpUnmove, "", false},
		{wqFile(StateRelaid, false), OpUnmove, "", false},
		{wqFile(StateMoving, true), OpUnmove, "x0", true},
		{wqFile(StateMoving, false), OpUnmove, "x0", true},
		{wqFile(StateMoving, true), OpMoveState, "", false},
		{wqFile(StateUnmoving, true), OpUnmove, "x1", true},
		{wqFile(StateUnmoving, true), OpMoveState, "", false},
	} {
		d, err := Accept(&c.f, me, c.op, Record{})
		if (err == nil) != c.ok || (c.ok && d.Row.Start != c.start) {
			t.Errorf("%s pending=%v %s: %v start %q, want ok=%v start %q", c.f.State, c.f.C3Pending, c.op, err, d.Row.Start, c.ok, c.start)
		}
	}
	// the write table: m5 and m9w are same-state, m11 is gone, m12d is relaid to relaid
	has := map[string]bool{}
	for _, e := range Edges {
		if e.Op == OpMoveState {
			has[e.Step] = true
		}
	}
	for _, s := range []string{"m0", "m4", "m5", "m8", "m9w", "m12", "m12d", "m15", "m17", "m18"} {
		if !has[s] {
			t.Errorf("no edge %s", s)
		}
	}
	if has["m11"] {
		t.Error("m11 is still an edge: no handoff write sits between the old-tree comparison and the commit")
	}
}

func TestWQMoveBeginNames(t *testing.T) {
	base := beginInput
	for name, mut := range map[string]func(*MoveBeginInput){
		"no wb_path":           func(in *MoveBeginInput) { in.WbPath = "" },
		"no wt_id":             func(in *MoveBeginInput) { in.WtID = "" },
		"wb_path is w_path":    func(in *MoveBeginInput) { in.WbPath = in.WPath },
		"wt_id is a snapshot":  func(in *MoveBeginInput) { in.WtID = in.S1ID },
		"wt_id with a newline": func(in *MoveBeginInput) { in.WtID = "a\nb" },
		"wb_path with a NUL":   func(in *MoveBeginInput) { in.WbPath = "a\x00b" },
	} {
		e := newVerbEnv(t)
		e.put(homeDirs(3))
		in := base
		mut(&in)
		if _, err := MoveBegin(e.s, tl, e.f, in); RefusalReason(err) != ReasonBadValue {
			t.Errorf("%s: %v", name, err)
		}
		if e.file().State != StateHome {
			t.Errorf("%s: the file changed", name)
		}
	}
	e := newVerbEnv(t)
	e.moving()
	if h := e.file(); h.WbPath != "/top/wb" || h.WtID != "wt" || h.B != "" || h.W != "" || h.C3Pending {
		t.Fatalf("move-begin: %+v", h)
	}
}

func TestWQIdentity(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	// neither recorded
	if err := WriteClaim(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonIdentity {
		t.Fatalf("claim with no subvolume recorded: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	if err := e.set("B", `"0b0b0b0b-0000-4000-8000-00000000000b"`); err != nil {
		t.Fatal(err)
	}
	// W unrecorded: B is the state directory
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	if err := WriteClaim(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonIdentity {
		t.Fatalf("claim in a directory that is not B: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	if err := WriteClaim(e.s, tl, e.f, e.state); err != nil {
		t.Fatalf("the claim in B: %v", err)
	}
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); err != nil {
		t.Fatalf("the third copy in B: %v", err)
	}
	b, _ := os.ReadFile(e.third())
	if g, _, st, _ := Decode(b); st != CopyWhole || g.State != StateMoving || g.B != "0b0b0b0b-0000-4000-8000-00000000000b" {
		t.Fatalf("the third copy: %v %+v", st, g)
	}
	// W recorded: the identity is W, B no longer binds
	if err := e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`); err != nil {
		t.Fatal(err)
	}
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonIdentity {
		t.Fatalf("the third copy bound to B after W is recorded: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); err != nil {
		t.Fatalf("the third copy bound to W: %v", err)
	}
}

func TestWQSetB(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	if err := e.set("B", `5`); RefusalReason(err) != ReasonBadValue {
		t.Errorf("B 5: %v", err)
	}
	if err := e.set("B", `""`); RefusalReason(err) != ReasonBadValue {
		t.Errorf("B empty: %v", err)
	}
	if err := e.set("B", `"0b0b0b0b-0000-4000-8000-00000000000b"`); err != nil {
		t.Fatal(err)
	}
	seq := e.s.Read().Seq
	if err := e.set("B", `"0b0b0b0b-0000-4000-8000-00000000000b"`); err != nil || e.s.Read().Seq != seq {
		t.Errorf("the same B again must be done without a write: %v", err)
	}
	if err := e.set("B", `"other"`); RefusalReason(err) != ReasonBadValue {
		t.Errorf("B overwritten: %v", err)
	}
	if e.file().C3Pending {
		t.Error("m5 is before the freeze: it is not deferred")
	}
	if err := e.set("S1", `"5151515a-0000-4000-8000-0000000000a1"`); RefusalReason(err) != ReasonBadValue {
		t.Errorf("S1 is written by settle with the roots, not by set: %v", err)
	}
	// B is for moving only
	e2 := newVerbEnv(t)
	e2.relaid()
	if err := e2.set("B", `"x"`); err == nil {
		t.Error("set B after the commit")
	}
}

func TestWQDeferred(t *testing.T) {
	e := newVerbEnv(t)
	e.building()
	before, _ := os.ReadFile(e.third())
	// the store names the state directory, and the facts name B, which is not W: a deferred write binds and rewrites nothing
	e.s.P.State = e.third()
	seq := e.s.Read().Seq
	if err := e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`); err != nil {
		t.Fatalf("a deferred write with the state directory named: %v", err)
	}
	r := e.s.Read()
	if r.Seq != seq+1 || !r.H.C3Pending || r.H.W != "0a0a0a0a-0000-4000-8000-00000000000a" || r.H.State != StateMoving {
		t.Fatalf("after the deferred write: %+v seq %d", r.H, r.Seq)
	}
	for _, p := range []string{e.s.P.Root1, e.s.P.Root2} {
		b, _ := os.ReadFile(p)
		if _, _, st, _ := Decode(b); st != CopyWhole {
			t.Fatalf("%s is not whole", p)
		}
	}
	if after, _ := os.ReadFile(e.third()); !bytes.Equal(before, after) {
		t.Fatal("a deferred write rewrote the third copy")
	}
	if !r.Healthy() {
		t.Error("a third copy behind the roots is healthy while pending")
	}
	// the commit is deferred too, and so needs no S1
	if _, err := Commit(e.s, tl, e.f); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(e.third()); !bytes.Equal(before, after) {
		t.Fatal("the commit rewrote the third copy")
	}
	// a write that is not deferred is refused while pending, whatever else it would do
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	for name, fn := range map[string]func() error{
		"set extra_snaps": func() error { return e.set("extra_snaps", `["s3"]`) },
		"finish":          func() error { _, err := Finish(e.s, tl, e.f); return err },
		"prune":           func() error { _, err := Prune(e.s, tl, e.f); return err },
	} {
		if err := fn(); err == nil {
			t.Errorf("%s accepted while pending", name)
		}
	}
	if err := e.set("extra_snaps", `["s3"]`); RefusalReason(err) != ReasonPending {
		t.Errorf("set extra_snaps while pending: %v", err)
	}
	if _, err := Finish(e.s, tl, e.f); RefusalReason(err) != ReasonPending {
		t.Errorf("finish while pending: %v", err)
	}
	e.f.claim = Claim{Site: me, Epoch: 3, Phase: "home"}
	if err := ClaimCheck(e.s, e.f, e.state); RefusalReason(err) != ReasonPending {
		t.Errorf("claim-check while pending: %v", err)
	}
	// and with no state directory at all, a deferred write is the only write allowed
	e2 := newVerbEnv(t)
	e2.building()
	if e2.s.P.State != "" {
		t.Fatal("the helper names a state directory")
	}
	if err := e2.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`); err != nil {
		t.Fatalf("deferred, no state directory: %v", err)
	}
}

func TestWQCommit(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	if _, err := Commit(e.s, tl, e.f); RefusalReason(err) != ReasonIncomplete {
		t.Fatalf("nothing recorded: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	e.set("S0", `"5050505a-0000-4000-8000-0000000000a0"`)
	e.set("keys", `{"k":"d"}`)
	e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`)
	_, err := Commit(e.s, tl, e.f)
	if RefusalReason(err) != ReasonIncomplete || !strings.Contains(err.Error(), "B") {
		t.Fatalf("no B: %v", err)
	}
	e2 := newVerbEnv(t)
	e2.building()
	if _, err := Commit(e2.s, tl, e2.f); RefusalReason(err) != ReasonIncomplete || !strings.Contains(err.Error(), "W") {
		t.Fatalf("no W: %v", err)
	}
	e3 := newVerbEnv(t)
	e3.committed()
	h := e3.file()
	if h.State != StateRelaid || h.Layout != LayoutSubvol || !h.C3Pending || h.S1 != "" || h.B != "0b0b0b0b-0000-4000-8000-00000000000b" || h.W != "0a0a0a0a-0000-4000-8000-00000000000a" {
		t.Fatalf("committed: %+v", h)
	}
	if _, err := Commit(e3.s, tl, e3.f); err == nil {
		t.Error("commit twice")
	}
	if g, why := e3.s.Read().Gate(); g {
		t.Errorf("the gate is true after the commit (%s)", why)
	}
}

func TestWQSettle(t *testing.T) {
	e := newVerbEnv(t)
	e.committed()
	committedSeq := e.s.Read().Seq
	thirdBefore, _ := os.ReadFile(e.third())
	// refusals, each with nothing written
	if _, err := Settle(e.s, tl, e.f, "5151515a-0000-4000-8000-0000000000a1"); RefusalReason(err) != ReasonNoStateDir {
		t.Errorf("no state directory: %v", err)
	}
	e.s.P.State = e.third()
	e.f.at = SubvolInfo{UUID: "0b0b0b0b-0000-4000-8000-00000000000b"}
	if _, err := Settle(e.s, tl, e.f, "5151515a-0000-4000-8000-0000000000a1"); RefusalReason(err) != ReasonIdentity {
		t.Errorf("a directory that is not W: %v", err)
	}
	e.f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	if _, err := Settle(e.s, tl, e.f, ""); RefusalReason(err) != ReasonBadValue {
		t.Errorf("no S1: %v", err)
	}
	if after, _ := os.ReadFile(e.third()); !bytes.Equal(thirdBefore, after) || e.s.Read().Seq != committedSeq {
		t.Fatal("a refused settle wrote")
	}
	r, err := Settle(e.s, tl, e.f, "5151515a-0000-4000-8000-0000000000a1")
	if err != nil {
		t.Fatal(err)
	}
	if r.Seq != committedSeq+1 || r.H.State != StateRelaid || r.H.C3Pending || r.H.S1 != "5151515a-0000-4000-8000-0000000000a1" || r.H.W != "0a0a0a0a-0000-4000-8000-00000000000a" || !r.Healthy() {
		t.Fatalf("settled: seq %d %+v healthy %v", r.Seq, r.H, r.Healthy())
	}
	root, _ := os.ReadFile(e.s.P.Root1)
	if third, _ := os.ReadFile(e.third()); !bytes.Equal(third, root) {
		t.Fatal("the third copy is not the final bytes")
	}
	if g, why := r.Gate(); !g {
		t.Errorf("the gate is false after the settle (%s)", why)
	}
	// done is done
	if r2, err := Settle(e.s, tl, e.f, "5151515a-0000-4000-8000-0000000000a1"); err != nil || r2.Seq != r.Seq {
		t.Errorf("settle again: %v seq %d", err, r2.Seq)
	}
	if _, err := Settle(e.s, tl, e.f, "another"); RefusalReason(err) != ReasonBadValue {
		t.Errorf("another S1 after the settle: %v", err)
	}
	// from here the later writes rewrite the third copy again
	if err := e.set("extra_snaps", `["s3"]`); err != nil {
		t.Fatal(err)
	}
	if third, _ := os.ReadFile(e.third()); !bytes.Contains(third, []byte("s3")) {
		t.Error("a write after the settle did not rewrite the third copy")
	}
	// not in other states
	e2 := newVerbEnv(t)
	e2.frozen()
	e2.s.P.State = e2.third()
	if _, err := Settle(e2.s, tl, e2.f, "5151515a-0000-4000-8000-0000000000a1"); err == nil {
		t.Error("settle in moving")
	}
	e3 := newVerbEnv(t)
	e3.put(homeDirs(3))
	e3.s.P.State = e3.third()
	if _, err := Settle(e3.s, tl, e3.f, "5151515a-0000-4000-8000-0000000000a1"); err == nil {
		t.Error("settle in home")
	}
}

// settleFixture is the disk after the commit: both roots relaid and pending, the third copy the one made in B.
func settleFixture(t *testing.T) *MemFS {
	m := NewMemFS()
	wqPut(t, m, wqPaths().Root1, wqFile(StateRelaid, true), 8)
	wqPut(t, m, wqPaths().Root2, wqFile(StateRelaid, true), 8)
	wqPut(t, m, wqThird, wqFile(StateMoving, false), 5)
	return m
}

func TestWQSettleCrashPoints(t *testing.T) {
	// the uninterrupted run
	ref := settleFixture(t)
	s := wqStore(ref)
	if _, err := Settle(s, tl, wqFacts(), "5151515a-0000-4000-8000-0000000000a1"); err != nil {
		t.Fatal(err)
	}
	want, _ := ref.Get(wqPaths().Root1)
	total := ref.Ops()
	for _, p := range []string{wqPaths().Root2, wqThird} {
		if b, _ := ref.Get(p); !bytes.Equal(b, want) {
			t.Fatalf("%s is not the final bytes", p)
		}
	}
	final, seq, st, _ := Decode(want)
	if st != CopyWhole || seq != 9 || final.C3Pending || final.S1 != "5151515a-0000-4000-8000-0000000000a1" {
		t.Fatalf("the final bytes: %v %d %+v", st, seq, final)
	}
	met := map[string]bool{}
	for _, mode := range []CrashMode{{}, {EntriesVolatile: true}} {
		for n := 0; n <= total; n++ {
			m := settleFixture(t)
			m.FailAt(n)
			Settle(wqStore(m), tl, wqFacts(), "5151515a-0000-4000-8000-0000000000a1")
			post := m.Crash(mode)
			ps := wqStore(post)
			r := ps.Read()
			if r.Condition != Readable {
				t.Fatalf("mode %+v cut %d: %s", mode, n, r.Condition)
			}
			b1, _ := post.Get(wqPaths().Root1)
			b2, _ := post.Get(wqPaths().Root2)
			b3, _ := post.Get(wqThird)
			switch {
			case bytes.Equal(b1, want) && bytes.Equal(b2, want):
				met["after both"] = true
			case bytes.Equal(b1, want):
				met["after the first root"] = true
			case bytes.Equal(b3, want):
				met["after the third copy"] = true
			default:
				met["before anything"] = true
			}
			// the third copy is written first: a root that reads settled is never ahead of it
			if (bytes.Equal(b1, want) || bytes.Equal(b2, want)) && !bytes.Equal(b3, want) {
				t.Fatalf("mode %+v cut %d: a root is final and the third copy is not", mode, n)
			}
			if r.H.C3Pending {
				if g, why := r.Gate(); g {
					t.Fatalf("mode %+v cut %d: the gate is true while pending (%s)", mode, n, why)
				}
			}
			// the rerun, whatever was done
			if _, err := Settle(ps, tl, wqFacts(), "5151515a-0000-4000-8000-0000000000a1"); err != nil {
				t.Fatalf("mode %+v cut %d: the rerun: %v", mode, n, err)
			}
			for _, p := range []string{wqPaths().Root1, wqPaths().Root2, wqThird} {
				if b, _ := post.Get(p); !bytes.Equal(b, want) {
					t.Fatalf("mode %+v cut %d: %s differs from the uninterrupted end state after the rerun", mode, n, p)
				}
			}
			if r := ps.Read(); !r.Healthy() {
				t.Fatalf("mode %+v cut %d: not healthy after the rerun", mode, n)
			}
		}
	}
	for _, k := range []string{"before anything", "after the third copy", "after the first root", "after both"} {
		if !met[k] {
			t.Errorf("the interruption point %q was never met", k)
		}
	}
}

// every verb and both repairs, over one store: each refuses and none writes
func wqEveryVerbRefuses(t *testing.T, m *MemFS, name string) {
	t.Helper()
	s := wqStore(m)
	before := snapshot(m)
	ops0 := m.Ops()
	ff := wqFacts()
	ff.claim = Claim{Site: me, Epoch: 3, Phase: "home"}
	for vn, fn := range map[string]func() error{
		"move-begin":      func() error { _, err := MoveBegin(s, tl, ff, beginInput); return err },
		"set":             func() error { _, err := SetField(s, tl, ff, "B", raw(`"x"`)); return err },
		"commit":          func() error { _, err := Commit(s, tl, ff); return err },
		"settle":          func() error { _, err := Settle(s, tl, ff, "s1"); return err },
		"finish":          func() error { _, err := Finish(s, tl, ff); return err },
		"prune":           func() error { _, err := Prune(s, tl, ff); return err },
		"unmove-begin":    func() error { _, err := UnmoveBegin(s, tl, ff); return err },
		"unmove-end":      func() error { _, err := UnmoveEnd(s, tl, ff); return err },
		"claim-check":     func() error { return ClaimCheck(s, ff, "/w") },
		"init-home":       func() error { _, err := InitHome(s, tl, ff, 3); return err },
		"restore-handoff": func() error { _, err := RestoreHandoff(s, tl, okRestoreFacts()); return err },
	} {
		if err := fn(); err == nil {
			t.Errorf("%s: %s accepted", name, vn)
		}
	}
	if snapshot(m) != before || m.Ops() != ops0 {
		t.Errorf("%s: a refused verb touched the disk", name)
	}
}

func TestWQCommitCut(t *testing.T) {
	lowMoving := wqFile(StateMoving, true) // the second root, not yet renamed
	for _, which := range []string{"between the renames", "the higher root lost", "the lower root lost"} {
		m := NewMemFS()
		wqPut(t, m, wqPaths().Root1, wqFile(StateRelaid, true), 8)
		wqPut(t, m, wqPaths().Root2, lowMoving, 7)
		wqPut(t, m, wqThird, wqFile(StateMoving, false), 5)
		s := wqStore(m)
		switch which {
		case "between the renames":
			r := s.Read()
			if r.Condition != Readable || r.H.State != StateRelaid || !r.H.C3Pending || r.Seq != 8 || !r.BothRoots() {
				t.Fatalf("the cut commit reads %s %+v", r.Condition, r.H)
			}
			if g, _ := r.Gate(); g {
				t.Error("the gate is true on a committed-and-pending file")
			}
			// unmove is refused: the table does not accept it after the commit
			if _, err := UnmoveBegin(s, tl, wqFacts()); err == nil {
				t.Error("unmove-begin after the cut commit")
			}
			// the next write completes the pair
			if _, err := Settle(s, tl, wqFacts(), "5151515a-0000-4000-8000-0000000000a1"); err != nil {
				t.Fatalf("settle over the cut commit: %v", err)
			}
			if r := s.Read(); !r.Healthy() || r.H.C3Pending {
				t.Errorf("after the settle: %+v", r.H)
			}
			continue
		case "the higher root lost":
			m.Del(wqPaths().Root1)
		case "the lower root lost":
			m.Del(wqPaths().Root2)
		}
		r := s.Read()
		if r.Condition != OwnerRepair || r.H != nil {
			t.Fatalf("%s: %s", which, r.Condition)
		}
		wqEveryVerbRefuses(t, m, which)
	}
}

func TestWQLoneRoot(t *testing.T) {
	type tc struct {
		name string
		f    File
		ok   bool
	}
	cases := []tc{
		{"home dirs", File{Host: me, State: StateHome, Token: 3, Layout: LayoutDirs}, true},
		{"home subvol", File{Host: me, State: StateHome, Token: 3, Layout: LayoutSubvol}, true},
		{"site", File{Host: me, State: StateSite, Token: 3}, true},
		{"declined", File{Host: me, State: StateDeclined, Token: 3, Layout: LayoutSubvol}, true},
		{"sealed", File{Host: me, State: StateSealed, Token: 3, Layout: LayoutSubvol}, true},
		{"moving", wqFile(StateMoving, false), false},
		{"moving pending", wqFile(StateMoving, true), false},
		{"unmoving", func() File { f := wqFile(StateUnmoving, false); return f }(), false},
		{"unmoving pending", wqFile(StateUnmoving, true), false},
		{"relaid settled", wqFile(StateRelaid, false), false},
		{"relaid pending", wqFile(StateRelaid, true), false},
	}
	for _, c := range cases {
		for _, which := range []string{"root 1 lone", "root 2 lone"} {
			for _, other := range []string{"absent", "torn"} {
				m := NewMemFS()
				p := wqPaths()
				lone, dead := p.Root1, p.Root2
				if which == "root 2 lone" {
					lone, dead = dead, lone
				}
				b := mustEncode(t, c.f, 6)
				m.Put(lone, b)
				if other == "torn" {
					m.Put(dead, b[:len(b)/2])
				}
				r := wqStore(m).Read()
				if c.ok {
					if r.Condition != Readable || r.H == nil || r.H.State != c.f.State || r.BothRoots() {
						t.Errorf("%s %s %s: %s", c.name, which, other, r.Condition)
					}
				} else if r.Condition != OwnerRepair || r.H != nil {
					t.Errorf("%s %s %s: %s", c.name, which, other, r.Condition)
				}
			}
		}
	}
}

func TestWQSplit(t *testing.T) {
	m := NewMemFS()
	wqPut(t, m, wqPaths().Root1, wqFile(StateMoving, false), 5)
	wqPut(t, m, wqPaths().Root2, wqFile(StateMoving, true), 6)
	if r := wqStore(m).Read(); r.Condition != Readable || r.Seq != 6 || !r.H.C3Pending || !r.BothRoots() {
		t.Fatalf("one apart: %s", r.Condition)
	}
	wqPut(t, m, wqPaths().Root1, wqFile(StateMoving, false), 4)
	r := wqStore(m).Read()
	if r.Condition != Split || r.H != nil {
		t.Fatalf("two apart: %s", r.Condition)
	}
	if g, _ := r.Gate(); g {
		t.Error("the gate is true on split roots")
	}
	wqEveryVerbRefuses(t, m, "split roots")
}

func TestWQUnmove(t *testing.T) {
	e := newVerbEnv(t)
	e.building()
	e.s.P.State = e.third() // named, and not rewritten by the deferred write
	before, _ := os.ReadFile(e.third())
	r, err := UnmoveBegin(e.s, tl, e.f)
	if err != nil || r.H.State != StateUnmoving || !r.H.C3Pending {
		t.Fatalf("unmove-begin: %+v %v", r.H, err)
	}
	if after, _ := os.ReadFile(e.third()); !bytes.Equal(before, after) {
		t.Error("unmove-begin rewrote the third copy")
	}
	seq := e.s.Read().Seq
	if _, err := UnmoveBegin(e.s, tl, e.f); err != nil || e.s.Read().Seq != seq {
		t.Fatalf("unmove-begin in unmoving is x1's rerun, no write: %v", err)
	}
	if _, err := UnmoveEnd(e.s, tl, e.f); err != nil {
		t.Fatal(err)
	}
	h := e.file()
	if h.State != StateHome || h.Layout != LayoutDirs || h.C3Pending || h.W != "" || h.B != "" || h.WbPath != "" || h.WtID != "" {
		t.Fatalf("unmove-end: %+v", h)
	}
	// both roots in every case: a lone root reading moving, unmoving or relaid is the owner's
	for _, state := range []State{StateMoving, StateUnmoving} {
		for _, dead := range []string{"root 1", "root 2"} {
			e := newVerbEnv(t)
			e.building()
			if state == StateUnmoving {
				if _, err := UnmoveBegin(e.s, tl, e.f); err != nil {
					t.Fatal(err)
				}
			}
			victim := e.s.P.Root1
			if dead == "root 2" {
				victim = e.s.P.Root2
			}
			os.Remove(victim)
			survivor, _ := os.ReadFile(map[bool]string{true: e.s.P.Root2, false: e.s.P.Root1}[dead == "root 1"])
			if _, err := UnmoveBegin(e.s, tl, e.f); err == nil {
				t.Errorf("%s with %s lost: unmove-begin accepted", state, dead)
			}
			if now, _ := os.ReadFile(map[bool]string{true: e.s.P.Root2, false: e.s.P.Root1}[dead == "root 1"]); !bytes.Equal(now, survivor) {
				t.Errorf("%s with %s lost: the survivor changed", state, dead)
			}
		}
	}
	// the roots one write apart read as the higher, and unmove-begin is accepted on it
	e2 := newVerbEnv(t)
	e2.building()
	b, _ := os.ReadFile(e2.s.P.Root1)
	f, seq1, _, _ := Decode(b)
	os.WriteFile(e2.s.P.Root1, mustEncode(t, f, seq1+1), 0o644)
	if r, err := UnmoveBegin(e2.s, tl, e2.f); err != nil || r.Seq != seq1+2 {
		t.Fatalf("unmove-begin over roots one apart: %v", err)
	}
}

func TestWQUnmoveAfterCommit(t *testing.T) {
	configs := map[string]func(e *verbEnv, moving []byte){
		"pending, both roots": func(e *verbEnv, _ []byte) {},
		"settled, both roots": func(e *verbEnv, _ []byte) {
			if err := e.settle(); err != nil {
				t.Fatal(err)
			}
		},
		"pending, roots one apart (the commit cut)": func(e *verbEnv, moving []byte) { os.WriteFile(e.s.P.Root2, moving, 0o644) },
		"pending, root 1 lost":                      func(e *verbEnv, _ []byte) { os.Remove(e.s.P.Root1) },
		"pending, root 2 lost":                      func(e *verbEnv, _ []byte) { os.Remove(e.s.P.Root2) },
		"cut commit, the higher root lost": func(e *verbEnv, moving []byte) {
			os.WriteFile(e.s.P.Root2, moving, 0o644)
			os.Remove(e.s.P.Root1)
		},
		"settled, root 2 lost": func(e *verbEnv, _ []byte) {
			if err := e.settle(); err != nil {
				t.Fatal(err)
			}
			os.Remove(e.s.P.Root2)
		},
	}
	for name, cfg := range configs {
		e := newVerbEnv(t)
		e.frozen()
		moving, _ := os.ReadFile(e.s.P.Root1) // the file as it stood before the commit: moving, pending
		if _, err := Commit(e.s, tl, e.f); err != nil {
			t.Fatal(err)
		}
		cfg(e, moving)
		snap := map[string][]byte{}
		for _, p := range []string{e.s.P.Root1, e.s.P.Root2, e.third()} {
			snap[p], _ = os.ReadFile(p)
		}
		if _, err := UnmoveBegin(e.s, tl, e.f); err == nil {
			t.Errorf("%s: unmove-begin accepted after the commit", name)
		}
		if _, err := UnmoveEnd(e.s, tl, e.f); err == nil {
			t.Errorf("%s: unmove-end accepted after the commit", name)
		}
		for p, b := range snap {
			if now, _ := os.ReadFile(p); !bytes.Equal(now, b) {
				t.Errorf("%s: %s changed", name, filepath.Base(p))
			}
		}
	}
}

func TestWQGate(t *testing.T) {
	type tc struct {
		name           string
		r1, r2         *File
		s1, s2         uint64
		want           bool
		reasonHas      string
		dropR1, dropR2 bool
	}
	mv, mvp := wqFile(StateMoving, false), wqFile(StateMoving, true)
	um := wqFile(StateUnmoving, true)
	rp, rs := wqFile(StateRelaid, true), wqFile(StateRelaid, false)
	hs := File{Host: me, State: StateHome, Token: 3, Layout: LayoutSubvol}
	hd := File{Host: me, State: StateHome, Token: 3, Layout: LayoutDirs}
	cases := []tc{
		{name: "relaid pending", r1: &rp, r2: &rp, s1: 8, s2: 8, reasonHas: "pending"},
		{name: "relaid settled", r1: &rs, r2: &rs, s1: 9, s2: 9, want: true},
		{name: "relaid pending, roots one apart, the higher still pending", r1: &rp, r2: &mvp, s1: 8, s2: 7, reasonHas: "pending"},
		{name: "home subvol", r1: &hs, r2: &hs, s1: 4, s2: 4, want: true},
		{name: "home subvol, root 2 lost (a finished state: one torn root and a reboot do not take home down)", r1: &hs, dropR2: true, s1: 4, want: true},
		{name: "home subvol, root 1 lost", dropR1: true, r2: &hs, s2: 4, want: true},
		{name: "relaid settled in one root, pending in the other (half-done settle)", r1: &rs, r2: &rp, s1: 9, s2: 8, reasonHas: "pending"},
		{name: "home dirs", r1: &hd, r2: &hd, s1: 4, s2: 4, reasonHas: "dirs"},
		{name: "moving", r1: &mv, r2: &mv, s1: 4, s2: 4, reasonHas: "moving"},
		{name: "moving pending", r1: &mvp, r2: &mvp, s1: 4, s2: 4, reasonHas: "moving"},
		{name: "unmoving", r1: &um, r2: &um, s1: 4, s2: 4, reasonHas: "unmoving"},
		{name: "relaid settled, one root lost (in progress)", r1: &rs, dropR2: true, s1: 9, reasonHas: "owner"},
		{name: "relaid pending, one root lost", dropR1: true, r2: &rp, s2: 8, reasonHas: "owner"},
		{name: "moving, one root lost", r1: &mv, dropR2: true, s1: 4, reasonHas: "owner"},
		{name: "no copy", dropR1: true, dropR2: true, reasonHas: "no"},
	}
	for _, c := range cases {
		m := NewMemFS()
		if !c.dropR1 && c.r1 != nil {
			wqPut(t, m, wqPaths().Root1, *c.r1, c.s1)
		}
		if !c.dropR2 && c.r2 != nil {
			wqPut(t, m, wqPaths().Root2, *c.r2, c.s2)
		}
		r := wqStore(m).Read()
		got, why := r.Gate()
		if got != c.want {
			t.Errorf("%s: gate %v (%s), want %v", c.name, got, why, c.want)
		}
		if strings.ContainsAny(why, "\n\r") || why == "" {
			t.Errorf("%s: the reason is not one line: %q", c.name, why)
		}
		if !c.want && !strings.Contains(why, c.reasonHas) {
			t.Errorf("%s: reason %q lacks %q", c.name, why, c.reasonHas)
		}
	}
}

func TestWQHealthyPending(t *testing.T) {
	e := newVerbEnv(t)
	e.committed()
	e.s.P.State = e.third()
	if r := e.s.Read(); !r.Healthy() {
		t.Error("pending: the third copy is behind the roots and that is healthy")
	}
	if err := e.settle(); err != nil {
		t.Fatal(err)
	}
	if !e.s.Read().Healthy() {
		t.Error("settled and equal: healthy")
	}
	// settled: a third copy that is behind is not healthy
	b, _ := os.ReadFile(e.third())
	f, seq, _, _ := Decode(b)
	os.WriteFile(e.third(), mustEncode(t, f, seq-1), 0o644)
	if e.s.Read().Healthy() {
		t.Error("settled: a third copy behind the roots is healthy")
	}
	// pending: torn is not healthy, whatever
	e2 := newVerbEnv(t)
	e2.committed()
	e2.s.P.State = e2.third()
	os.WriteFile(e2.third(), []byte("{torn"), 0o644)
	if e2.s.Read().Healthy() {
		t.Error("pending: a torn third copy is healthy")
	}
}

func TestWQRestore(t *testing.T) {
	cp := wqFile(StateRelaid, false)
	cp.Keys, cp.S0, cp.Token = nil, "", 4
	for name, tc := range map[string]struct {
		third File
		want  string
	}{
		"moving (the copy inherited from B)": {wqFile(StateMoving, false), ReasonInProgress},
		"unmoving":                           {wqFile(StateUnmoving, false), ReasonInProgress},
		"relaid carrying pending":            {wqFile(StateRelaid, true), ReasonStateCopy},
		"relaid, settled by m12b":            {cp, ""},
	} {
		m := NewMemFS()
		m.Put(probeThird, mustEncode(t, tc.third, 77))
		_, err := RestoreHandoff(restoreStore(m), tl, okRestoreFacts())
		if RefusalReason(err) != tc.want || (tc.want == "") != (err == nil) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

var _ = errors.New
