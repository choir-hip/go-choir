package handoff

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"testing"
)

// modelRow is a line of testdata/model-rows.txt.
type modelRow struct {
	set              string
	state, op, input string
	reprint          bool
	start            string
	steps, writes    []string // the model script's steps from its first, and those that write H
	layouts          []string // the layouts the row's guard accepts (dump, not a hand copy)
}

type modelProg struct{ set, state, rerun, undo string }

func readModel(t *testing.T) ([]modelRow, []modelProg) {
	t.Helper()
	f, err := os.Open("testdata/model-rows.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []modelRow
	var progs []modelProg
	set := ""
	sc := bufio.NewScanner(f)
	hash := false
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, "e886ec2b6") {
			hash = true
		}
		if strings.HasPrefix(line, "# ") && !strings.HasPrefix(line, "# The ") && !strings.HasPrefix(line, "# Produced") && !strings.HasPrefix(line, "# A '#") {
			set = strings.TrimPrefix(line, "# ")
			continue
		}
		fields := map[string]string{}
		parts := strings.Fields(line)
		if len(parts) == 0 || strings.HasPrefix(line, "#") {
			continue
		}
		for _, p := range parts[1:] {
			if k, v, ok := strings.Cut(p, "="); ok {
				fields[k] = v
			}
		}
		switch parts[0] {
		case "row":
			rows = append(rows, modelRow{set, fields["state"], fields["op"], fields["input"], fields["reprint"] == "true", fields["start"], splitList(fields["steps"]), splitList(fields["writes"]), splitList(fields["layouts"])})
		case "inprogress":
			progs = append(progs, modelProg{set, fields["state"], fields["rerun"], fields["undo"]})
		}
	}
	if !hash {
		t.Fatal("testdata/model-rows.txt does not name the model commit")
	}
	if len(rows) < 30 || len(progs) < 10 {
		t.Fatalf("the model data is short: %d rows, %d in-progress", len(rows), len(progs))
	}
	return rows, progs
}

func mstate(s string) State {
	if s == "-" {
		return StateNone
	}
	return State(s)
}

func minput(s string) RecordKind { return RecordKind(s) }

// TestModelRowsArePresent is failure 6: every row of the model's table is a row of AcceptRows,
// and AcceptRows has no row the model lacks but the one noop A.2 names.
func TestModelRowsArePresent(t *testing.T) {
	rows, _ := readModel(t)
	find := func(m modelRow) *AcceptRow {
		for i := range AcceptRows {
			r := &AcceptRow{}
			*r = AcceptRows[i]
			if r.State == mstate(m.state) && string(r.Op) == m.op && r.Input == minput(m.input) &&
				(r.Verdict == VerdictReprint) == m.reprint && r.Start == m.start {
				return r
			}
		}
		return nil
	}
	used := map[int]bool{}
	for _, m := range rows {
		r := find(m)
		if r == nil {
			t.Errorf("model row (%s) %s %s %s reprint=%v start=%q is not in AcceptRows", m.set, m.state, m.op, m.input, m.reprint, m.start)
			continue
		}
		for i := range AcceptRows {
			if AcceptRows[i].State == r.State && AcceptRows[i].Op == r.Op && AcceptRows[i].Input == r.Input && AcceptRows[i].Start == r.Start {
				used[i] = true
			}
		}
	}
	for i, r := range AcceptRows {
		if used[i] {
			continue
		}
		if r.Verdict == VerdictNoop && r.State == StateSite && r.Op == OpStepDown {
			continue // A.2: "step-down in site(T) exits 0 and prints the state"; the model has no transition for it
		}
		t.Errorf("AcceptRows has a row the model does not: %+v", r)
	}
}

// TestModelInProgress: the model's in-progress states accept their rerun and their undo.
func TestModelInProgress(t *testing.T) {
	_, progs := readModel(t)
	for _, p := range progs {
		st := State(p.state)
		if !st.InProgress() {
			t.Errorf("%s is in progress in the model and not here", st)
		}
		// "from every in-progress state exactly one of the same operation again and its inverse is accepted" (4.4):
		// the model names the candidates; exactly one is a row here, and no other operation is
		n := 0
		for _, op := range []string{p.rerun, p.undo} {
			if op == "-" {
				continue
			}
			for _, r := range AcceptRows {
				if r.State == st && string(r.Op) == op {
					n++
					break
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %d of {%s, %s} are accepted, want exactly one", st, n, p.rerun, p.undo)
		}
		for _, r := range AcceptRows {
			if r.State == st && string(r.Op) != p.rerun && string(r.Op) != p.undo {
				t.Errorf("%s accepts %s, which the model does not name as its rerun or undo", st, r.Op)
			}
		}
	}
	for _, st := range AllStates {
		in := false
		for _, p := range progs {
			if State(p.state) == st {
				in = true
			}
		}
		if st.InProgress() && !in && st != StateMending && st != StateCommitted {
			t.Errorf("%s is in progress here and the model does not list it", st)
		}
	}
}

var allInputs = []RecordKind{RecordNone, RecordSealed, RecordReceived, RecordReleased, RecordDeclined, RecordHome}
var allOps = []Op{OpSeal, OpRelease, OpRestore, OpStepDown, OpReceive, OpTake, OpDecline, OpMoveState, OpUnmove, OpInitHome, OpRestoreHandoff}

// TestAcceptIsTotal is the table's last rule: every (state, operation, input) the model has no row for is refused.
func TestAcceptIsTotal(t *testing.T) {
	rows, _ := readModel(t)
	want := map[string]bool{}
	for _, m := range rows {
		want[m.state+"|"+m.op+"|"+m.input] = true
	}
	want["site|step-down|-"] = true // the noop
	accepted, refused := 0, 0
	for _, st := range append([]State{StateNone}, AllStates...) {
		for _, op := range allOps {
			for _, in := range allInputs {
				ok := false
				for _, ly := range []Layout{LayoutNone, LayoutDirs, LayoutSubvol} {
					for _, tok := range []int64{3, 4, 5} {
						var h *File
						if st != StateNone {
							h = &File{Host: me, State: st, Token: 4, Layout: ly, F: "f1"}
						}
						_, err := Accept(h, me, op, Record{Kind: in, Token: tok, Final: "f1"})
						if err == nil {
							ok = true
						}
					}
					if st == StateNone {
						break
					}
				}
				key := st.String() + "|" + string(op) + "|" + string(in)
				if st == StateNone && (op == OpInitHome || op == OpRestoreHandoff) {
					// with no readable copy the repairs are accepted by the table; their conditions are repair.go's
					// (the model's row has input "-" only)
					continue // the repairs' acceptance is the repairs' (repair_test.go); their row's input is none
				}
				if ok != want[key] {
					t.Errorf("%s: accepted=%v, the model says %v", key, ok, want[key])
				}
				if ok {
					accepted++
				} else {
					refused++
				}
			}
		}
	}
	if accepted < 30 || refused < 1000 {
		t.Errorf("exercised %d accepted and %d refused", accepted, refused)
	}
}

// TestAcceptRefusals: the token, the final, the layout and the host.
func TestAcceptRefusals(t *testing.T) {
	file := func(st State, tok int64, ly Layout) *File {
		return &File{Host: me, State: st, Token: tok, Layout: ly, F: "f1"}
	}
	cases := []struct {
		name string
		h    *File
		op   Op
		rec  Record
		ok   bool
		why  string
	}{
		{"F1 release with another token", file(StateSealed, 3, LayoutSubvol), OpRelease, Record{RecordReceived, 4, "f1"}, false, ReasonToken},
		{"release with the stored final", file(StateSealed, 3, LayoutSubvol), OpRelease, Record{RecordReceived, 3, "f1"}, true, ""},
		{"release with another final", file(StateSealed, 3, LayoutSubvol), OpRelease, Record{RecordReceived, 3, "f2"}, false, ReasonFinal},
		{"release with the wrong kind of record", file(StateSealed, 3, LayoutSubvol), OpRelease, Record{RecordSealed, 3, "f1"}, false, ReasonRecordKind},
		{"release with no record", file(StateSealed, 3, LayoutSubvol), OpRelease, Record{}, false, ReasonRecordKind},
		{"F2 restore from released with an old declined", file(StateReleased, 5, LayoutSubvol), OpRestore, Record{RecordDeclined, 4, "f1"}, false, ReasonToken},
		{"restore from released with declined(T)", file(StateReleased, 5, LayoutSubvol), OpRestore, Record{RecordDeclined, 5, "f1"}, true, ""},
		{"F22 restore from released with no record", file(StateReleased, 5, LayoutSubvol), OpRestore, Record{}, false, ReasonRecordKind},
		{"F9 receive in site(t): T >= t", file(StateSite, 3, LayoutNone), OpReceive, Record{RecordSealed, 3, "f1"}, true, ""},
		{"receive in site(t): T < t", file(StateSite, 3, LayoutNone), OpReceive, Record{RecordSealed, 2, "f1"}, false, ReasonToken},
		{"F9 receive in declined(T)", file(StateDeclined, 3, LayoutSubvol), OpReceive, Record{RecordSealed, 3, "f1"}, false, ReasonToken},
		{"receive in declined(T+2)", file(StateDeclined, 3, LayoutSubvol), OpReceive, Record{RecordSealed, 5, "f1"}, true, ""},
		{"F15 receive in received(T) with a sealed that differs", file(StateReceived, 3, LayoutSubvol), OpReceive, Record{RecordSealed, 3, "f2"}, false, ReasonFinal},
		{"F15 receive in received(T) reprints", file(StateReceived, 3, LayoutSubvol), OpReceive, Record{RecordSealed, 3, "f1"}, true, ""},
		{"take in received(T) with released(T-1)", file(StateReceived, 3, LayoutSubvol), OpTake, Record{RecordReleased, 2, "f1"}, false, ReasonToken},
		{"step-down in released(T) with home(T)", file(StateReleased, 3, LayoutSubvol), OpStepDown, Record{RecordHome, 3, ""}, true, ""},
		{"step-down in released(T) with home(T-1)", file(StateReleased, 3, LayoutSubvol), OpStepDown, Record{RecordHome, 2, ""}, false, ReasonToken},
		{"A.8 seal on home of layout dirs", file(StateHome, 3, LayoutDirs), OpSeal, Record{}, false, ReasonLayout},
		{"seal on home of layout subvol", file(StateHome, 3, LayoutSubvol), OpSeal, Record{}, true, ""},
		{"take on home of layout dirs reprints (the model accepts it)", file(StateHome, 3, LayoutDirs), OpTake, Record{}, true, ""},
		{"move-state on home dirs", file(StateHome, 3, LayoutDirs), OpMoveState, Record{}, true, ""},
		{"move-state on home subvol is the repair", file(StateHome, 3, LayoutSubvol), OpMoveState, Record{}, true, ""},
		{"unmove on home subvol", file(StateHome, 3, LayoutSubvol), OpUnmove, Record{}, false, ReasonLayout},
		{"unmove on home dirs", file(StateHome, 3, LayoutDirs), OpUnmove, Record{}, true, ""},
		{"F5 a file for another host", &File{Host: "node-a", State: StateHome, Token: 3, Layout: LayoutSubvol}, OpSeal, Record{}, false, ReasonForeign},
		{"F5 no readable copy", nil, OpSeal, Record{}, false, ReasonNoCopy},
		{"a repair with a readable copy", file(StateHome, 3, LayoutSubvol), OpInitHome, Record{}, false, ReasonCopyExists},
		{"A.8 seal while moving", file(StateMoving, 3, LayoutDirs), OpSeal, Record{}, false, ReasonNotAccepted},
		{"A.8 move-state while moving (it is unmove that is accepted)", file(StateMoving, 3, LayoutDirs), OpMoveState, Record{}, false, ReasonNotAccepted},
		{"A.8 unmove after the commit", file(StateRelaid, 3, LayoutSubvol), OpUnmove, Record{}, false, ReasonNotAccepted},
	}
	for _, c := range cases {
		_, err := Accept(c.h, me, c.op, c.rec)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
			continue
		}
		if !c.ok && RefusalReason(err) != c.why {
			t.Errorf("%s: reason %q, want %q (%v)", c.name, RefusalReason(err), c.why, err)
		}
	}
}

// expected write pairs, typed a second time from the "H :=" lines of A.3 and A.8
var expectedWrites = []string{
	"seal s0 home>sealing", "seal s8 sealing>sealed",
	"restore r0 sealing>restoring", "restore r0 sealed>restoring", "restore r0 released>restoring", "restore r6 restoring>home",
	"release l0 sealed>releasing", "release l2 releasing>released",
	"step-down d0 released>stepping-down", "step-down d4 stepping-down>site",
	"receive v0 site>receiving", "receive v0 declined>receiving", "receive v6 receiving>received",
	"decline n0 receiving>clearing", "decline n0 received>declining", "decline n5 clearing>site", "decline n5 declining>declined",
	"decline u0 taking>untaking", "decline u2 untaking>received",
	"take k2w received>taking", "take k5 taking>committed", "take k10a committed>mending", "take k10c mending>committed", "take k14 committed>home",
	"init-home i0 ->home", "restore-handoff r0h ->relaid", "restore-handoff r0h ->home",
	"move-state m0 home>moving", "move-state m12 moving>relaid", "move-state m17 relaid>home",
	"unmove x0 moving>unmoving", "unmove x5 unmoving>home",
}

// TestWriteTableMatchesText: the state-changing writes the table allows are exactly the ones the design's text names.
func TestWriteTableMatchesText(t *testing.T) {
	got := map[string]bool{}
	for _, e := range Edges {
		for _, from := range e.From {
			for _, to := range AllStates {
				resolved, ok := edgeTo(e, from, to)
				_ = resolved
				if !ok || to == from {
					continue
				}
				got[fmt.Sprintf("%s %s %s>%s", e.Op, e.Step, from, to)] = true
			}
		}
	}
	want := map[string]bool{}
	for _, w := range expectedWrites {
		want[w] = true
	}
	var extra, missing []string
	for g := range got {
		if !want[g] {
			extra = append(extra, g)
		}
	}
	for w := range want {
		if !got[w] {
			missing = append(missing, w)
		}
	}
	sort.Strings(extra)
	sort.Strings(missing)
	if len(extra) > 0 || len(missing) > 0 {
		t.Fatalf("write table differs from the text:\nextra: %v\nmissing: %v", extra, missing)
	}
}

// TestAcceptEndsAreReachable: every run row's start state reaches its EndsIn through the write table, by the same operation (or
// the row's own: restore from released, whose ends are the operation's).
func TestAcceptEndsAreReachable(t *testing.T) {
	for _, r := range AcceptRows {
		if r.Verdict != VerdictRun || r.EndsIn == StateNone {
			continue
		}
		if r.Op == OpRestoreHandoff {
			continue
		}
		seen := map[State]bool{r.State: true}
		queue := []State{r.State}
		found := false
		for len(queue) > 0 && !found {
			cur := queue[0]
			queue = queue[1:]
			for _, e := range Edges {
				if e.Op != r.Op {
					continue
				}
				for _, f := range e.From {
					if f != cur {
						continue
					}
					for _, to := range AllStates {
						if _, ok := edgeTo(e, cur, to); !ok {
							continue
						}
						if to == r.EndsIn {
							found = true
						}
						if !seen[to] {
							seen[to] = true
							queue = append(queue, to)
						}
					}
				}
			}
		}
		if !found {
			t.Errorf("%s in %s should end in %s and the write table does not lead there", r.Op, r.State, r.EndsIn)
		}
	}
}

func TestAdvance(t *testing.T) {
	h := &File{Host: me, State: StateHome, Token: 4, Layout: LayoutSubvol, S: "s"}
	// seal s0 mints t+1 and keeps the layout
	g, err := Advance(h, me, OpSeal, "s0", StateSealing, 0, func(f *File) { f.FinalID = "fin" })
	if err != nil || g.Token != 5 || g.State != StateSealing || g.FinalID != "fin" || g.Layout != LayoutSubvol || h.State != StateHome || h.FinalID != "" {
		t.Fatalf("s0: %+v %v (the input must be untouched)", g, err)
	}
	// restore r6 leaves node B at T+1
	r := &File{Host: me, State: StateRestoring, Token: 5, Layout: LayoutSubvol}
	if g, err := Advance(r, me, OpRestore, "r6", StateHome, 0, nil); err != nil || g.Token != 6 {
		t.Fatalf("r6: %+v %v", g, err)
	}
	// init-home
	if g, err := Advance(nil, me, OpInitHome, "i0", StateHome, 3, nil); err != nil || g.Layout != LayoutDirs || g.Token != 3 || g.Host != me {
		t.Fatalf("i0: %+v %v", g, err)
	}
	if _, err := Advance(nil, me, OpInitHome, "i0", StateHome, 0, nil); RefusalReason(err) != ReasonToken {
		t.Fatalf("i0 with epoch 0: %v", err)
	}
	// m12 is the commit: dirs to subvol
	mv := &File{Host: me, State: StateMoving, Token: 3, Layout: LayoutDirs}
	if g, err := Advance(mv, me, OpMoveState, "m12", StateRelaid, 0, nil); err != nil || g.Layout != LayoutSubvol || g.State != StateRelaid {
		t.Fatalf("m12: %+v %v", g, err)
	}
	// x5 returns the old layout
	um := &File{Host: me, State: StateUnmoving, Token: 3, Layout: LayoutDirs}
	if g, err := Advance(um, me, OpUnmove, "x5", StateHome, 0, nil); err != nil || g.Layout != LayoutDirs {
		t.Fatalf("x5: %+v %v", g, err)
	}
	// k14 on a host that was a site gains the layout
	cm := &File{Host: me, State: StateCommitted, Token: 5, Layout: LayoutNone}
	if g, err := Advance(cm, me, OpTake, "k14", StateHome, 0, nil); err != nil || g.Layout != LayoutSubvol {
		t.Fatalf("k14: %+v %v", g, err)
	}
	// v0: tokens
	site := &File{Host: me, State: StateSite, Token: 3}
	if _, err := Advance(site, me, OpReceive, "v0", StateReceiving, 2, nil); RefusalReason(err) != ReasonToken {
		t.Fatalf("v0 with a falling token: %v", err)
	}
	if g, err := Advance(site, me, OpReceive, "v0", StateReceiving, 3, nil); err != nil || g.Token != 3 {
		t.Fatalf("v0 same token: %v", err)
	}
	dec := &File{Host: me, State: StateDeclined, Token: 3, Layout: LayoutSubvol}
	if _, err := Advance(dec, me, OpReceive, "v0", StateReceiving, 3, nil); RefusalReason(err) != ReasonToken {
		t.Fatalf("v0 from declined(T) with T: %v", err)
	}
	// refusals
	bad := []struct {
		name string
		h    *File
		op   Op
		step string
		to   State
		why  string
	}{
		{"unknown step", h, OpSeal, "s99", StateSealing, ReasonEdge},
		{"wrong operation for the step", h, OpRelease, "s0", StateSealing, ReasonEdge},
		{"from the wrong state", &File{Host: me, State: StateSealed, Token: 1, Layout: LayoutSubvol}, OpSeal, "s0", StateSealing, ReasonEdge},
		{"to the wrong state", h, OpSeal, "s0", StateSealed, ReasonEdge},
		{"seal on layout dirs", &File{Host: me, State: StateHome, Token: 1, Layout: LayoutDirs}, OpSeal, "s0", StateSealing, ReasonLayout},
		{"m0 on layout subvol", h, OpMoveState, "m0", StateMoving, ReasonLayout},
		{"another host", &File{Host: "node-a", State: StateHome, Token: 1, Layout: LayoutSubvol}, OpSeal, "s0", StateSealing, ReasonForeign},
		{"init-home over a file", h, OpInitHome, "i0", StateHome, ReasonEdge},
		{"x5 from moving", &File{Host: me, State: StateMoving, Token: 1, Layout: LayoutDirs}, OpUnmove, "x5", StateHome, ReasonEdge},
		{"m17 from moving (the commit not made)", &File{Host: me, State: StateMoving, Token: 1, Layout: LayoutDirs}, OpMoveState, "m17", StateHome, ReasonEdge},
		{"k5 from received (take's first write is k2w)", &File{Host: me, State: StateReceived, Token: 1}, OpTake, "k5", StateCommitted, ReasonEdge},
	}
	for _, c := range bad {
		if _, err := Advance(c.h, me, c.op, c.step, c.to, 9, nil); RefusalReason(err) != c.why {
			t.Errorf("%s: %v, want reason %s", c.name, err, c.why)
		}
	}
	// an edit beyond the edge
	for name, mut := range map[string]func(*File){
		"state":  func(f *File) { f.State = StateHome },
		"token":  func(f *File) { f.Token = 99 },
		"host":   func(f *File) { f.Host = "node-a" },
		"layout": func(f *File) { f.Layout = LayoutDirs },
	} {
		if _, err := Advance(h, me, OpSeal, "s0", StateSealing, 0, mut); RefusalReason(err) == "" {
			t.Errorf("a write that edited the %s beyond the edge was accepted", name)
		}
	}
}

// TestAdvanceIsExhaustivelyClosed: over every file shape and every step, Advance accepts only what the text's pairs allow.
func TestAdvanceIsExhaustivelyClosed(t *testing.T) {
	want := map[string]bool{}
	for _, w := range expectedWrites {
		want[w] = true
	}
	accepted := 0
	for _, e := range Edges {
		for _, from := range append([]State{StateNone}, AllStates...) {
			for _, to := range append([]State{StateNone}, AllStates...) {
				for _, ly := range []Layout{LayoutNone, LayoutDirs, LayoutSubvol} {
					var h *File
					if from != StateNone {
						h = &File{Host: me, State: from, Token: 4, Layout: ly}
						if h.Validate() != nil {
							continue
						}
					} else if ly != LayoutNone {
						continue
					}
					out, err := Advance(h, me, e.Op, e.Step, to, 6, func(f *File) {
						if e.Op == OpRestoreHandoff {
							f.Layout = LayoutSubvol
						}
					})
					if err != nil {
						continue
					}
					accepted++
					if from != to || e.Op == OpRestoreHandoff {
						key := fmt.Sprintf("%s %s %s>%s", e.Op, e.Step, from, to)
						if from == StateNone {
							key = fmt.Sprintf("%s %s ->%s", e.Op, e.Step, to)
						}
						if !want[key] {
							t.Errorf("Advance accepted %s (%+v)", key, out)
						}
					}
					if out.Token < 4 && h != nil {
						t.Errorf("a token fell: %+v from %+v", out, h)
					}
				}
			}
		}
	}
	if accepted < 40 {
		t.Fatalf("only %d writes were accepted", accepted)
	}
}

func TestValidateInvariants(t *testing.T) {
	bad := []File{
		{State: StateHome, Layout: LayoutDirs},
		{Host: me, State: "bogus"},
		{Host: me, State: StateHome, Layout: "x"},
		{Host: me, State: StateSealed, Layout: LayoutDirs},
		{Host: me, State: StateMoving, Layout: LayoutSubvol},
		{Host: me, State: StateRelaid, Layout: LayoutDirs},
		{Host: me, State: StateHome, Layout: LayoutNone},
		{Host: me, State: StateHome, Layout: LayoutDirs, Token: -1},
	}
	for _, f := range bad {
		if err := f.Validate(); err == nil {
			t.Errorf("%+v validated", f)
		}
	}
	good := []File{
		{Host: me, State: StateSite},
		{Host: me, State: StateHome, Layout: LayoutDirs, Token: 1},
		{Host: me, State: StateMoving, Layout: LayoutDirs},
		{Host: me, State: StateRelaid, Layout: LayoutSubvol},
	}
	for _, f := range good {
		if err := f.Validate(); err != nil {
			t.Errorf("%+v: %v", f, err)
		}
	}
}

func splitList(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// TestStartStepsAreModelSteps: every accepted start step is a step of the model's own script for that row,
// and every step that writes H in a model script (but for the ones that write another file) is an edge.
func TestStartStepsAreModelSteps(t *testing.T) {
	rows, _ := readModel(t)
	// writes the model marks Wr that are not writes of the handoff file by the design's text (the left marker l1; the
	// claim s1, r4, k11 and their kind; the controller's profile writes d1a, k7a) are not edges
	notH := map[string]bool{"l1": true, "s1": true, "r4": true, "k11": true, "d1a": true, "k7a": true, "m9": true}
	for _, m := range rows {
		if m.reprint || m.start == "" {
			continue
		}
		found := false
		for _, s := range m.steps {
			if s == m.start {
				found = true
			}
		}
		if !found {
			t.Errorf("model row %s %s: start %s is not in its script %v", m.state, m.op, m.start, m.steps)
		}
		for _, w := range m.writes {
			if notH[w] {
				continue
			}
			has := false
			for _, e := range Edges {
				if string(e.Op) == m.op && e.Step == w {
					has = true
				}
			}
			if !has {
				t.Errorf("model row %s %s writes H at step %s and Edges has no such write", m.state, m.op, w)
			}
		}
	}
}

// modelOps is the set of operations the model accepts in a state of a layout: a row whose guard accepts the layout
// (the dump's layouts column), but for A.8's table row that seal, step-down and receive are refused on home(e) of
// layout dirs (design text; the model refuses them by the first step's precondition, not by a guard).
func modelOps(rows []modelRow, st State, ly Layout) map[Op]bool {
	out := map[Op]bool{}
	for _, m := range rows {
		if mstate(m.state) != st {
			continue
		}
		op := Op(m.op)
		if ly == LayoutDirs && st == StateHome && (op == OpSeal || op == OpStepDown || op == OpReceive) {
			continue
		}
		in := false
		for _, l := range m.layouts {
			if l == ly.String() {
				in = true
			}
		}
		if !in {
			continue
		}
		out[op] = true
	}
	return out
}

func goOps(st State, ly Layout) map[Op]bool {
	out := map[Op]bool{}
	for _, op := range allOps {
		for _, in := range allInputs {
			for _, tok := range []int64{3, 4, 5} {
				h := &File{Host: me, State: st, Token: 4, Layout: ly, F: "f1"}
				// the noop (A.2: step-down in site exits 0 and changes nothing) is the model's "no transition"
				if d, err := Accept(h, me, op, Record{Kind: in, Token: tok, Final: "f1"}); err == nil && d.Row.Verdict != VerdictNoop {
					out[op] = true
				}
			}
		}
	}
	return out
}

func setString(m map[Op]bool) string {
	var o []string
	for k := range m {
		o = append(o, string(k))
	}
	sort.Strings(o)
	return strings.Join(o, " ")
}

// TestEveryStateAcceptsWhatTheModelAccepts: for every (state, layout) the set of operations is the model's, so that
// every in-progress state is resumed or undone as the model says (moving: unmove; relaid: move-state).
func TestEveryStateAcceptsWhatTheModelAccepts(t *testing.T) {
	rows, _ := readModel(t)
	for _, st := range AllStates {
		for _, ly := range []Layout{LayoutNone, LayoutDirs, LayoutSubvol} {
			f := File{Host: me, State: st, Layout: ly}
			if f.Validate() != nil {
				continue
			}
			want, got := modelOps(rows, st, ly), goOps(st, ly)
			delete(want, OpInitHome)
			delete(want, OpRestoreHandoff)
			if setString(want) != setString(got) {
				t.Errorf("%s/%s: the model accepts {%s}, Go accepts {%s}", st, ly, setString(want), setString(got))
			}
		}
	}
}

// TestModelTraces replays traces generated from the model's rows through Accept and Advance, with a crash after
// every write: at every state the run passes through, the accepted operations are the model's, and the run ends
// where the row says.
func TestModelTraces(t *testing.T) {
	rows, _ := readModel(t)
	notH := map[string]bool{"l1": true, "s1": true, "r4": true, "k11": true, "d1a": true, "k7a": true, "m9": true}
	crashes, runs := 0, 0
	traces := int64(400)
	if testing.Short() {
		traces = 120
	}
	for seed := int64(1); seed <= traces; seed++ {
		rng := rand.New(rand.NewSource(seed))
		h := &File{Host: me, State: StateHome, Token: 1, Layout: LayoutDirs}
		for step := 0; step < 14; step++ {
			want := modelOps(rows, h.State, h.Layout)
			if got := goOps(h.State, h.Layout); setString(want) != setString(got) {
				t.Fatalf("seed %d: in %s/%s the model accepts {%s}, Go {%s}", seed, h.State, h.Layout, setString(want), setString(got))
			}
			var cands []modelRow
			for _, m := range rows {
				if mstate(m.state) != h.State || m.reprint || m.start == "" || !want[Op(m.op)] {
					continue
				}
				if !contains(m.layouts, h.Layout.String()) {
					continue
				}
				cands = append(cands, m)
			}
			if len(cands) == 0 {
				break
			}
			m := cands[rng.Intn(len(cands))]
			// the record handed in
			rec := Record{Kind: RecordKind(m.input), Token: h.Token, Final: h.F}
			if h.State == StateDeclined {
				rec.Token++
			}
			if _, err := Accept(h, me, Op(m.op), rec); err != nil {
				t.Fatalf("seed %d: Accept(%s, %s, %s): %v", seed, h.State, m.op, rec, err)
			}
			runs++
			// the run: the model's writes from its start step on, in order
			i := 0
			for i < len(m.steps) && m.steps[i] != m.start {
				i++
			}
			for _, name := range m.steps[i:] {
				isWrite := false
				for _, w := range m.writes {
					if w == name {
						isWrite = true
					}
				}
				if !isWrite || notH[name] {
					continue
				}
				var next *File
				for _, to := range AllStates {
					tok := h.Token
					if name == "v0" {
						tok = rec.Token
					}
					if g, err := Advance(h, me, Op(m.op), name, to, tok, func(f *File) {
						if name == "s0" {
							f.FinalID = "f1"
						}
					}); err == nil {
						if next != nil {
							t.Fatalf("seed %d: write %s %s from %s is ambiguous", seed, m.op, name, h.State)
						}
						next = g
					}
				}
				if next == nil {
					t.Fatalf("seed %d: the model writes %s in %s from %s/%s and Advance refuses every end", seed, name, m.op, h.State, h.Layout)
				}
				h = next
				if h.F == "" {
					h.F = "f1"
				}
				// a crash here: what is accepted is the model's
				crashes++
				if want, got := modelOps(rows, h.State, h.Layout), goOps(h.State, h.Layout); setString(want) != setString(got) {
					t.Fatalf("seed %d: crash after %s %s in %s/%s: the model accepts {%s}, Go {%s}", seed, m.op, name, h.State, h.Layout, setString(want), setString(got))
				}
			}
		}
	}
	if !testing.Short() && (runs < 1500 || crashes < 2500) {
		t.Fatalf("thin traces: %d runs, %d crash points", runs, crashes)
	}
}

func contains(a []string, x string) bool {
	for _, y := range a {
		if y == x {
			return true
		}
	}
	return false
}

// TestLayoutsColumnIsDumped: the dump carries the guards (a stale dump without the column would make every row
// accept every layout and the test above meaningless).
func TestLayoutsColumnIsDumped(t *testing.T) {
	rows, _ := readModel(t)
	var m0, m13 bool
	for _, m := range rows {
		if m.state == "home" && m.op == "move-state" && m.start == "m0" && strings.Join(m.layouts, ",") == "dirs" {
			m0 = true
		}
		if m.state == "home" && m.op == "move-state" && m.start == "m13" && strings.Join(m.layouts, ",") == "subvol" {
			m13 = true
		}
	}
	if !m0 || !m13 {
		t.Fatalf("the dump lacks the layout guards of home's two move-state rows (m0 %v, m13 %v)", m0, m13)
	}
}
