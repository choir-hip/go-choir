package homeswitch

// FAILURE LIST of the window 1 pass of station H0 (appendix A.8 at commit
// 7dea440cd), written before the code; each line names the test that pins it
// and what change makes the test fail.
//
//  W1  A.8's rows: move-state from home(e) with layout dirs, relaid(e) only;
//      unmove from moving(e) and unmoving(e) only; move-state on home(e) with
//      layout subvol is no transition; seal, step-down and receive on home(e)
//      with layout dirs are refused; node A has none of them. Fails if a row is
//      added or dropped or the layout test is removed: TestW1RowsAreA8.
//  W2  A.8's steps in order, Q after m0's and x0's write: TestW1StepsAreA8.
//  W3  A closure built for the other layout has a false gate, in every state and
//      after a boot-menu choice; relaid(e) is in the new closure's ROLE only;
//      MAINTENANCE and VM_START are false in moving, unmoving, relaid:
//      TestW1GatesByLayout, TestW1AfterAReboot.
//  W4  Kill after every step of m0 to m14 and x0 to x7, then a reboot or not:
//      exactly one of move-state and unmove is accepted, it begins with Q, and
//      it ends in home(e) of one layout that holds every write accepted before
//      the kill (before the commit unmove, after it move-state):
//      TestW1KillAfterEveryStep.
//  W5  unmove from every step reaches the old layout with nothing lost, also
//      from every reachable world (the check explores all of them):
//      TestW1UnmoveFromEveryReachableWorld.
//  W6  A holder before the overmount is named by m2 (exit 4); a write to an old
//      tree after S0 is named by m10's difference (exit 4) and the run ends in
//      unmove with the write kept: TestW1HoldersAndTheDifference.
//  W9  +w1b (commit 9bc841588): the gate is false in unmoving(e); unmove writes
//      home(e) only after the overmounts are gone, then ensures the gate; home(e)
//      with layout dirs accepts unmove (x7 only); a reboot is an ordinary edge.
//      The previous window 1 (gate true in unmoving, x6 starting the writers
//      before x7's write) is a regression set in which a writer of the old
//      directories runs under an overmount: TestW1BeforeW1bAllowedAWriterUnderAnOvermount.
//  W7  A dependent still activating at the stop's deadline is exit 4 in s2, k10b
//      and m1, and nothing later proceeds: TestStuckDependentIsExit4.
//  W8  At every world at most one layout is the one writers can run on, it holds
//      every accepted write, a finished home has exactly its own and is clean:
//      TestW1UnderTheCheck. The check can fail on it: TestW1MutantsAreFound.
//
// Bounds of the window 1 run: node B alone (node A has no handoff file and no
// operation), two acknowledged client writes, one controller, no computers,
// no maintenance beyond the one unit, every move of the adversary present
// (kills, reboots, the units started, a holder opening an old tree while no
// overmount stands, a holder's write, a slow dependent just before a stop, a
// boot-menu choice of the other generation, maintenance finishing).

import (
	"strings"
	"testing"
)

func newW1Drv(t *testing.T, tb *XTables) *xdrv {
	XCurrent = tb
	return &xdrv{t: t, tb: tb, w: XStartW1()}
}

func w1names(sc []XStep) string {
	var n []string
	for _, s := range sc {
		n = append(n, s.Name)
	}
	return strings.Join(n, " ")
}

func TestW1StepsAreA8(t *testing.T) {
	tb := Rev3W1()
	if got, want := w1names(tb.Scripts[xsMove]), "m0 Q m1 m2 m3 m4 m5 m6 m7 m8 m9a m9b m10 m11 m12a m12b1 m12b2 m12c m12d m13 m14a m14b"; got != want {
		t.Errorf("move-state steps %q, A.8 says %q (A.8's explicit splits m9a/b, m12b1/b2, m14a/b)", got, want)
	}
	if got, want := w1names(tb.Scripts[xsUnmove]), "x0 Q x1 x2 x3 x4 x5 x6 x7"; got != want {
		t.Errorf("unmove steps %q, A.8 says %q", got, want)
	}
}

func TestW1RowsAreA8(t *testing.T) {
	tb := Rev3WithW1()
	type c struct {
		s        TS
		lay      int8
		op       TOp
		accepted bool // the table accepts the pair (a row exists)
		offered  bool // and the first step passes
		isA      bool
	}
	for _, x := range []c{
		{TSHome, layDirs, TOpMove, true, true, false},
		{TSHome, laySubvol, TOpMove, false, false, false}, // a noop, exit 0: no transition
		{TSMoving, layDirs, TOpUnmove, true, true, false},
		{TSMoving, layDirs, TOpMove, false, false, false},
		{TSUnmoving, layDirs, TOpUnmove, true, true, false},
		{TSUnmoving, layDirs, TOpMove, false, false, false},
		{TSRelaid, laySubvol, TOpMove, true, true, false},
		{TSRelaid, laySubvol, TOpUnmove, false, false, false},
		{TSHome, laySubvol, TOpUnmove, false, false, false},
		{TSHome, layDirs, TOpUnmove, true, true, false}, // +w1b: runs x7 only
		{TSHome, layDirs, TOpSeal, true, false, false},  // the row exists, s0 refuses: layout dirs
		{TSHome, laySubvol, TOpSeal, true, true, false},
		{TSHome, layDirs, TOpStepDown, false, false, false},
		{TSHome, layDirs, TOpReceive, false, false, false},
		{TSHome, layDirs, TOpMove, false, false, true}, // node A has no state and no such row
	} {
		d := newW1Drv(t, tb)
		h := d.w.host(x.isA)
		h.Hx, h.S, h.Lay, h.T = true, x.s, x.lay, 1
		if x.lay == laySubvol {
			h.Cur, h.Prof, h.WW, h.Mnt = sysNew, sysNew, true, true
		}
		if x.isA {
			h.Cur, h.Prof = sysHome, sysHome
		}
		if got := d.accepts(x.isA, x.op, TRec{}); got != x.accepted {
			t.Errorf("%s layout %d, %s: the table accepts %v, A.8 says %v", x.s, x.lay, x.op, got, x.accepted)
		}
		if got := d.offered(x.isA, x.op, TRec{}); got != x.offered {
			t.Errorf("%s layout %d, %s: the first step passes %v, A.8 says %v", x.s, x.lay, x.op, got, x.offered)
		}
	}
}

func TestW1GatesByLayout(t *testing.T) {
	mk := func(s TS, lay, cur int8) XW {
		w := XStartW1()
		h := &w.B
		h.S, h.Lay, h.Cur, h.Prof = s, lay, cur, cur
		if lay == laySubvol || cur == sysNew {
			h.WW, h.Mnt = true, true
		}
		return w
	}
	for _, c := range []struct {
		name string
		w    XW
		gate bool
	}{
		{"old closure, home, dirs", mk(TSHome, layDirs, sysHome), true},
		{"old closure, unmoving, dirs: +w1b the gate is false", mk(TSUnmoving, layDirs, sysHome), false},
		{"old closure, moving", mk(TSMoving, layDirs, sysHome), false},
		{"old closure, relaid", mk(TSRelaid, laySubvol, sysHome), false},
		{"old closure, home, subvol: F76 the old system chosen at the boot menu", mk(TSHome, laySubvol, sysHome), false},
		{"new closure, home, subvol", mk(TSHome, laySubvol, sysNew), true},
		{"new closure, relaid", mk(TSRelaid, laySubvol, sysNew), true},
		{"new closure, moving: F76 the new one chosen in moving(e)", mk(TSMoving, layDirs, sysNew), false},
		{"new closure, unmoving", mk(TSUnmoving, layDirs, sysNew), false},
		{"new closure, home, dirs", mk(TSHome, layDirs, sysNew), false},
	} {
		w := c.w
		if g := a5Gate(&w, false); g != c.gate {
			t.Errorf("%s: GATE %v, A.8 says %v", c.name, g, c.gate)
		}
		w.B.Ctl = ctlHome
		if v := a5VmStart(&w, false); v != (c.gate && w.B.Cur == sysNew || c.gate && w.B.Cur == sysHome) {
			t.Errorf("%s: VM_START %v", c.name, v)
		}
	}
	for _, s := range []TS{TSMoving, TSUnmoving, TSRelaid} {
		w := XStartW1()
		w.B.S = s
		if a5Maint(&w, false) {
			t.Errorf("MAINTENANCE is true in %s: A.8 says false in moving, unmoving, relaid", s)
		}
	}
}

func TestW1AfterAReboot(t *testing.T) {
	tb := Rev3W1()
	XCurrent = tb
	type exp struct {
		cur     int8
		wr, ctl bool
	}
	for _, c := range []struct {
		name  string
		setup func(h *XH)
		want  exp
	}{
		{"home(e), dirs", func(h *XH) {}, exp{sysHome, true, true}},
		{"moving(e): nothing starts, W may exist unmounted", func(h *XH) { h.S, h.WW = TSMoving, true }, exp{sysHome, false, false}},
		{"unmoving(e): +w1b nothing starts", func(h *XH) { h.S, h.WW = TSUnmoving, true }, exp{sysHome, false, false}},
		{"relaid(e), before m12b wrote the bootloader's entry", func(h *XH) { h.S, h.Lay, h.WW = TSRelaid, laySubvol, true }, exp{sysHome, false, false}},
		{"relaid(e), after it", func(h *XH) { h.S, h.Lay, h.WW, h.Prof = TSRelaid, laySubvol, true, sysNew }, exp{sysNew, true, true}},
		{"home(e), subvol", func(h *XH) { h.Lay, h.WW, h.Prof = laySubvol, true, sysNew }, exp{sysNew, true, true}},
		{"home(e), subvol, an old-layout generation chosen by hand", func(h *XH) { h.Lay, h.WW, h.Prof = laySubvol, true, sysHome }, exp{sysHome, false, false}},
	} {
		w := XStartW1()
		c.setup(&w.B)
		tb.Boot(&w, false)
		got := exp{w.B.Cur, w.B.Wr, w.B.Ctl == ctlHome}
		if got != c.want {
			t.Errorf("%s: after a reboot %+v, A.8 says %+v", c.name, got, c.want)
		}
		if w.B.Ov || w.B.Hold || w.B.Mt && !a5Maint(&w, false) {
			t.Errorf("%s: overmounts, holders or maintenance survived a reboot: %+v", c.name, w.B)
		}
	}
}

// finish runs whatever operation the file accepts (exactly one) to its end, with no fault.
func (d *xdrv) finishW1() {
	d.t.Helper()
	if d.w.B.S == TSHome { // a finished home: with layout dirs and no writers yet (x6 written, x7 not run), unmove runs x7 only
		if d.w.B.Lay == layDirs && !d.w.B.Wr {
			d.do(false, TOpUnmove, TRec{}, -1)
		}
		return
	}
	moves, unmoves := d.accepts(false, TOpMove, TRec{}), d.accepts(false, TOpUnmove, TRec{})
	if moves == unmoves {
		d.t.Fatalf("in %s accepts: move-state %v, unmove %v: not exactly one", d.w.B.S, moves, unmoves)
	}
	op := TOpUnmove
	if moves {
		op = TOpMove
	}
	d.do(false, op, TRec{}, -1)
}

func w1Home(t *testing.T, w *XW, lay int8) {
	t.Helper()
	h := &w.B
	if h.S != TSHome || h.Lay != lay || !h.Wr || h.Ctl != ctlHome {
		t.Fatalf("not a serving home of layout %d: %+v", lay, *h)
	}
	if h.ctr() != w.Acked {
		t.Errorf("a write is lost: the layout serves up to write %d, the last accepted is %d", h.ctr(), w.Acked)
	}
	if h.S0x || h.S1x || h.Ov || h.PG || (lay == layDirs && h.WW) || (lay == laySubvol && !h.WW) {
		t.Errorf("leftovers: %+v", *h)
	}
}

// W4 and W5: a kill after every step, a reboot or not, then the one accepted operation.
func TestW1KillAfterEveryStep(t *testing.T) {
	tb := Rev3W1()
	for _, op := range []TOp{TOpMove, TOpUnmove} {
		scr := xsMove
		if op == TOpUnmove {
			scr = xsUnmove
		}
		sc := tb.Scripts[scr]
		for n := 1; n < len(sc); n++ {
			for _, reboot := range []bool{false, true} {
				for _, write := range []bool{false, true} {
					d := newW1Drv(t, tb)
					if op == TOpUnmove { // unmove is begun from a moving state: run move-state up to m2 first, then undo
						d.do(false, TOpMove, TRec{}, int(at(tb.Scripts[xsMove], "m3")))
					}
					d.do(false, op, TRec{}, n)
					name := op.String() + " killed after " + sc[n-1].Name
					if reboot {
						d.boot(false)
						name += ", rebooted"
					}
					if write && d.w.B.Wr && !d.w.B.Ov {
						d.w.clientWrite(false, false) // a client write between the kill and the rerun
						name += ", a write"
					}
					committed := d.w.B.S == TSRelaid || d.w.B.S == TSHome && d.w.B.Lay == laySubvol
					d.finishW1()
					if committed {
						w1Home(t, &d.w, laySubvol)
					} else {
						w1Home(t, &d.w, layDirs)
					}
					if t.Failed() {
						t.Fatalf("%s", name)
					}
				}
			}
		}
	}
}

// W5 over every reachable world: unmove, from every world in moving or unmoving, ends in home(e) of the old layout with nothing lost.
func TestW1UnmoveFromEveryReachableWorld(t *testing.T) {
	res := rev3W1()
	tb := res.T
	n := 0
	for i := range res.states {
		w := res.states[i]
		if (w.B.S != TSMoving && w.B.S != TSUnmoving) || w.RB.On {
			continue
		}
		if w.B.Cur != sysHome || w.B.Prof != sysHome {
			continue // x5: a generation chosen at the boot menu is the person's reboot first (reported by the check as an ordinary edge)
		}
		n++
		d := &xdrv{t: t, tb: tb, w: w}
		d.finishW1()
		w1Home(t, &d.w, layDirs)
		if t.Failed() {
			t.Fatalf("from world %+v", w.B)
		}
	}
	if n < 100 {
		t.Errorf("only %d reachable worlds in moving or unmoving: the check does not explore the move", n)
	}
	t.Logf("%d reachable worlds in moving or unmoving, unmove from each ends in home(e) of the old layout with every accepted write", n)
}

func TestW1HoldersAndTheDifference(t *testing.T) {
	tb := Rev3W1()
	sc := tb.Scripts[xsMove]
	// a holder before the overmount: m2's scan names it, exit 4, the run ends in moving(e)
	d := newW1Drv(t, tb)
	d.do(false, TOpMove, TRec{}, int(at(sc, "m2")))
	d.w.B.Hold = true
	w := d.w
	w.RB = XRun{On: true, Op: TOpMove, Scr: xsMove, Step: at(sc, "m2"), T: 1, Q: true}
	tb.advance(&w, false, false)
	if w.RB.On || w.B.S != TSMoving || w.B.S0x {
		t.Errorf("m2 with a holder: run on %v, state %s, S0 %v", w.RB.On, w.B.S, w.B.S0x)
	}
	if XCurrent = tb; len(tb.accept(&w, false, TOpMove, TRec{})) != 0 {
		t.Error("move-state is accepted from moving(e)")
	}
	d.w = w
	d.w.B.Hold = false
	d.finishW1()
	w1Home(t, &d.w, layDirs)

	// a write to an old tree after S0 (a holder the scan did not name): m10's difference names it, exit 4, the write is kept by unmove
	d = newW1Drv(t, tb)
	d.do(false, TOpMove, TRec{}, int(at(sc, "m4"))) // m0 Q m1 m2 m3
	if !d.w.B.S0x || !d.w.B.Ov {
		t.Fatalf("setup: S0 %v ov %v", d.w.B.S0x, d.w.B.Ov)
	}
	d.w.B.Hold = true
	d.w.clientWrite(false, true)
	w = d.w
	w.RB = XRun{On: true, Op: TOpMove, Scr: xsMove, Step: at(sc, "m10"), T: 1, Q: true}
	_, ran := tb.advanceN(&w, false, false)
	if ran != "m10" || w.RB.On || w.B.S != TSMoving {
		t.Errorf("m10 with a write since S0: ran %q, run on %v, state %s", ran, w.RB.On, w.B.S)
	}
	d.w = w
	d.finishW1()
	w1Home(t, &d.w, layDirs)
	if d.w.B.Ctr != d.w.Acked {
		t.Error("the write to the old tree was lost")
	}
}

func TestStuckDependentIsExit4(t *testing.T) {
	for _, c := range []struct {
		name string
		tb   *XTables
		isA  bool
		scr  uint8
		step string
		st   TS
	}{
		{"s2", Rev3(), false, xsSeal, "s2", TSSealing},
		{"m1", Rev3W1(), false, xsMove, "m1", TSMoving},
		{"k10b", Rev3(), true, xsTake, "k10b", TSMending},
	} {
		XCurrent = c.tb
		w := XStart()
		if c.name == "m1" {
			w = XStartW1()
		}
		h := w.host(c.isA)
		h.Hx, h.S, h.Wr, h.Stuck, h.T = true, c.st, true, true, 2
		h.Wex, h.Site, h.Phase, h.Epoch = true, meSite(c.isA), cpHome, 2
		sc := c.tb.Scripts[c.scr]
		*w.run(c.isA) = XRun{On: true, Scr: c.scr, Step: at(sc, c.step), T: 2, Q: true}
		_, ran := c.tb.advanceN(&w, c.isA, false)
		if ran != c.step || w.run(c.isA).On {
			t.Errorf("%s: ran %q, run still on %v: a dependent still activating at the deadline must end the run (exit 4)", c.name, ran, w.run(c.isA).On)
		}
		if h = w.host(c.isA); !h.Wr || h.Stuck || (c.name == "k10b" && h.Hme) {
			t.Errorf("%s: writers %v stuck %v adopted %v: the writers are not proven stopped and nothing later may run", c.name, h.Wr, h.Stuck, h.Hme)
		}
	}
}

func TestW1UnderTheCheck(t *testing.T) {
	res := rev3W1()
	t.Logf("%s; bounds: node B alone, two client writes, tokens 0..%d", res, TMaxTok)
	for k, v := range res.Violations {
		t.Errorf("violation %q\n  %s", k, strings.Join(v.Trace, "\n  "))
	}
	if res.Wedged != 0 || res.Dead != 0 || res.Ambiguous != nil {
		t.Errorf("wedged %d, dead %d, ambiguous %v", res.Wedged, res.Dead, res.Ambiguous)
	}
	seen := map[string]bool{}
	for i := range res.states {
		w := &res.states[i]
		seen[w.B.S.String()] = true
		if w.B.S == TSHome && w.B.Lay == laySubvol && w.Writes > 0 {
			seen["a write on the subvolume"] = true
		}
		if w.B.S == TSUnmoving && w.B.Wr {
			seen["writers in unmoving"] = true
		}
		if w.B.Cur == sysNew && w.B.Prof == sysHome {
			seen["the new generation chosen at the boot menu"] = true
		}
	}
	for _, k := range []string{"moving", "unmoving", "relaid", "home", "a write on the subvolume", "writers in unmoving", "the new generation chosen at the boot menu"} {
		if !seen[k] {
			t.Errorf("no reachable world: %s", k)
		}
	}
}

func TestW1MutantsAreFound(t *testing.T) {
	for _, m := range []struct {
		name  string
		build func(*XTables)
		want  string
	}{
		{"no difference check at m10 and m11 and no overmount", func(t *XTables) {
			override(t.Scripts[xsMove], "m2", func(s *XStep) { s.Eff = nil; s.Post = nil })
			override(t.Scripts[xsMove], "m3", func(s *XStep) { s.Must = nil })
			override(t.Scripts[xsMove], "m10", func(s *XStep) { s.Post = nil })
			override(t.Scripts[xsMove], "m11", func(s *XStep) { s.Must = nil })
		}, "lacks an accepted write"},
		{"the commit does not change the layout", func(t *XTables) {
			override(t.Scripts[xsMove], "m11", func(s *XStep) { s.Eff = func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSRelaid } })
		}, "wedge"},
		{"a closure's gate ignores the layout", func(t *XTables) {
			t.Gate = func(w *XW, isA bool) bool {
				h := w.host(isA)
				return h.Hx && (h.S == TSHome || h.S == TSUnmoving || h.S == TSRelaid || h.S == TSMoving)
			}
		}, "where A.5 says none may"},
		{"unmove does not stop the private server before it deletes W", func(t *XTables) {
			override(t.Scripts[xsUnmove], "x1", func(s *XStep) { s.Eff = nil })
			override(t.Scripts[xsUnmove], "x2", func(s *XStep) { s.Must = nil })
		}, "private server"},
		{"move does not check the layout of the system that runs", func(t *XTables) {
			override(t.Scripts[xsMove], "m0", func(s *XStep) {
				s.Must = func(w *XW, isA bool, r *XRun) bool { return w.host(isA).S == TSHome && w.host(isA).Lay == layDirs }
			})
			override(t.Scripts[xsMove], "m1", func(s *XStep) { s.Eff = nil; s.Post = nil })
			override(t.Scripts[xsMove], "m3", func(s *XStep) { s.Must = nil })
		}, "overmounts stand"},
		{"move does not stop maintenance (no Q)", func(t *XTables) {
			override(t.Scripts[xsMove], "Q", func(s *XStep) { s.Eff = nil; s.Post = nil })
		}, "6b"},
	} {
		tb := Rev3W1()
		m.build(tb)
		tb.Name = "window 1 without: " + m.name
		res := xCheck(tb, 30_000_000)
		found := m.want == "wedge" && res.Wedged > 0
		for k := range res.Violations {
			if strings.Contains(k, m.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: the check found nothing named %q: %s %v", m.name, m.want, res, xKeys(res.Violations))
		}
	}
}

// Rev3W1Prev is window 1 before +w1b: the old closure's gate true in unmoving(e), unmove's x6
// starting the writers and x7 writing home(e), no row for unmove on home(e).
func Rev3W1Prev() *XTables {
	t := Rev3W1()
	t.Name = "window 1 before +w1b"
	t.GateUnmoving = true
	sc := t.Scripts[xsUnmove]
	x6, x7 := at(sc, "x6"), at(sc, "x7")
	sc[x6] = XStep{Name: "x6", Eff: func(w *XW, isA bool, r *XRun) { XCurrent.startUnits(w, isA) }, Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Wr }}
	sc[x7] = XStep{Name: "x7", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
		h := w.host(isA)
		h.S, h.Lay, h.Act = TSHome, layDirs, false
	}}
	t.Rows = t.Rows[:len(t.Rows)-1]
	return t
}

// What the old order allowed and the new forbids: a writer started by a timer or a person in unmoving(e)
// while the overmounts stand, which sees empty read-only trees. Reported verbatim by the check.
func TestW1BeforeW1bAllowedAWriterUnderAnOvermount(t *testing.T) {
	const want = "w1: a writer of the old directories runs on node B while their overmounts stand"
	old := xRun("rev3w1prev", Rev3W1Prev)
	t.Logf("%s", old)
	v := old.Violations[want]
	if v == nil {
		t.Fatalf("the check no longer finds a writer under an overmount in the old window 1: %v", xKeys(old.Violations))
	}
	t.Logf("the old order allowed (%d steps):\n  %s", len(v.Trace), strings.Join(v.Trace, "\n  "))
	if cur := rev3W1(); cur.Violations[want] != nil {
		t.Errorf("the new tables still allow it")
	}
}
