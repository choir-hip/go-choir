package homeswitch

// FAILURE LIST of the third extension of station H0, to revision 3 as restated
// (appendix A of commit 62f20e236), written before the code; each line names the
// test that pins it and what change makes that test fail.
//
//  X1  A.2 is transcribed: its rows as a set, no host restriction (the rows are
//      keyed by the handoff state alone), every other pair refused:
//      TestA2RowsAreTheAppendix, TestA2EveryOtherCellIsRefused.
//  X2  A.3's steps and durable writes, per operation, in order, with step Q
//      after the first write, k7d, and k7, d1, k10 split as the appendix splits
//      them: TestA3StepsAreTheAppendix. A rerun begins with Q (a row that starts
//      mid-script goes through Q first): TestAReRunBeginsWithQ.
//  X3  A.5's expressions, with VM_START and MAINTENANCE as restated, A.4's
//      reboots: TestA5Conditions, TestA4AfterAReboot.
//  X4  Property 6 as restated, four checkable parts, each shown able to fail on a
//      world built to break it: 6a nothing starts where its condition is false,
//      a running controller's start of a computer included (and not while an
//      operation holds the lock); 6b a step with a named proof in A.7 runs only
//      if the proof holds; 6c after a kill the accepted operation runs Q first;
//      6d finished states are clean: TestPropertiesSixAToSixD.
//  X5  Seal's unmount and the holders (kept): TestSealUnmountAndTheHolders;
//      created objects and names, take's taking, untaking, mending
//      (kept): TestObjectsAreNamedBeforeTheyExist, TestTakeIsUndoneFromTaking.
//  X6  The wedge after k10c: under the design's reading (commit 7dea440cd: k7b
//      checks nothing after itself, only k7d, on every run, checks the gate) take
//      completes and the check is clean; the literal reading of k7b (Rev3Lit)
//      is a regression set that still wedges: TestTheWedgeAfterK10c,
//      TestRestatedRevision3UnderTheCheck. A dependent still activating at the
//      stop's deadline is exit 4 (s2, k10b, m1): TestStuckDependentIsExit4.
//  X7  The previous amended revision 3 (e4d923a93) is a fourth regression set in
//      which the five findings are still found:
//      TestPreviousAmendedRevision3StillShowsItsFindings. Revision 3 as of
//      c21d4ba48 still shows trace (i); revision 2's traces (e) to (h):
//      TestRevision3AsOfC21d4ba48StillShowsTraceI, TestSecondReviewTracesInRevision2.
//  X8  The return switch rows exist and work; a host with no file refuses:
//      TestReturnSwitch, TestNoHandoffFile.
//  X9  A kill after every step, a reboot after every step, then every operation
//      offered: TestEveryStepIsAKillPoint.
//  X10 The check can fail on the restated tables: TestMutantsOfRevision3AreFound.
//
// Bounds. Main run: tokens 0..5, ONE seal, one acknowledged client write, four
// finals, one computer per host, the owner's deletion of an old state allowed,
// every move of the adversary present. Second-attempt run (retry after an abort,
// the return switch begun): TWO seals with no client write, no computer and no
// owner deletion, the bounds that give way to fit the suite. Kills after every
// step and reboots at every point unbounded in number; one operation at a time
// on a host; the two hosts interleaved freely.

import (
	"strings"
	"sync"
	"testing"
)

// ---------------------------------------------------------------------------
// the drivers

type xdrv struct {
	t  *testing.T
	tb *XTables
	w  XW
}

func newXDrv(t *testing.T, tb *XTables) *xdrv {
	XCurrent = tb
	d := &xdrv{t: t, tb: tb, w: XStart()}
	d.w.A.Hx, d.w.A.S = true, TSSite // the module's first file, already written
	return d
}

func (d *xdrv) find(k TRK, tok int8) TRec {
	d.t.Helper()
	for _, r := range d.w.Bagged() {
		if r.K == k && (tok < 0 || r.T == tok) {
			return r
		}
	}
	d.t.Fatalf("no %s record (T=%d): %v", k, tok, d.w.Bagged())
	return TRec{}
}

func (d *xdrv) accepts(isA bool, op TOp, rec TRec) bool {
	XCurrent = d.tb
	return len(d.tb.accept(&d.w, isA, op, rec)) > 0
}

// offered: the table accepts and the first step's checks pass (exit 0 or 4, not 3).
func (d *xdrv) offered(isA bool, op TOp, rec TRec) bool {
	XCurrent = d.tb
	for _, row := range d.tb.accept(&d.w, isA, op, rec) {
		w2 := d.w
		if d.tb.begin(&w2, isA, row, rec) {
			return true
		}
	}
	return false
}

// do runs the operation for n steps (n < 0: to the end) and kills it there.
func (d *xdrv) do(isA bool, op TOp, rec TRec, n int) {
	d.t.Helper()
	XCurrent = d.tb
	rows := d.tb.accept(&d.w, isA, op, rec)
	if len(rows) == 0 {
		d.t.Fatalf("%s %s with %s is refused by %s in %s", xHostName(isA), op, rec, d.tb.Name, d.w.host(isA).S)
	}
	if !d.tb.begin(&d.w, isA, rows[0], rec) {
		d.t.Fatalf("%s %s: the first step refused", xHostName(isA), op)
	}
	for i := 1; d.w.run(isA).On && (n < 0 || i < n); i++ {
		d.tb.advance(&d.w, isA, false)
	}
	if n >= 0 {
		*d.w.run(isA) = XRun{}
	}
}

func (d *xdrv) boot(isA bool)  { XCurrent = d.tb; d.tb.Boot(&d.w, isA) }
func (d *xdrv) units(isA bool) { XCurrent = d.tb; d.tb.startUnits(&d.w, isA) }

func (d *xdrv) attempt() (sealed, received TRec) {
	d.do(false, TOpSeal, TRec{}, -1)
	sealed = d.find(RKSealed, -1)
	d.do(true, TOpReceive, sealed, -1)
	received = d.find(RKReceived, -1)
	return
}

// the cache of the big checks, run once per process
var (
	xmu    sync.Mutex
	xcache = map[string]*XResult{}
	xbuild = map[string]func() *XTables{}
)

func xRun(key string, build func() *XTables) *XResult {
	xmu.Lock()
	defer xmu.Unlock()
	if r, ok := xcache[key]; ok {
		return r
	}
	r := xCheck(build(), 30_000_000)
	xcache[key] = r
	return r
}

func rev3Main() *XResult { return xRun("rev3", Rev3Main) }
func rev3Second() *XResult {
	return xRun("rev3-2", func() *XTables {
		t := Rev3()
		t.Name += ": second attempt"
		t.MaxSeals, t.MaxWrites, t.MaxVm, t.OwnerDeletes = 2, 0, 0, false
		return t
	})
}
func rev3LitMain() *XResult {
	return xRun("rev3lit", func() *XTables { t := Rev3Lit(); t.MaxSeals = 1; return t })
}
func rev3W1() *XResult      { return xRun("rev3w1", Rev3W1) }
func rev3Prev() *XResult    { return xRun("rev3prev", Rev3Prev) }
func rev3Old() *XResult     { return xRun("rev3old", Rev3Old) }
func rev2Result() *XResult  { return xRun("rev2", Rev2X) }
func rev2fResult() *XResult { return xRun("rev2f", Rev2XF) }

// Rev3Main is the main run's bounds on revision 3: one seal.
func Rev3Main() *XTables {
	t := Rev3()
	t.MaxSeals = 1
	return t
}

// ---------------------------------------------------------------------------
// A.2 and A.3 as written

func TestA2RowsAreTheAppendix(t *testing.T) {
	type row struct {
		s       TS
		op      TOp
		rec     TRK
		scr     uint8
		start   string
		reprint bool
	}
	tk := Rev3().Scripts[xsTake]
	_ = tk
	want := []row{
		{TSHome, TOpSeal, RKNone, xsSeal, "s0", false},
		{TSSealing, TOpRestore, RKNone, xsRestore, "r0", false},
		{TSSealed, TOpSeal, RKNone, 0, "", true},
		{TSSealed, TOpRelease, RKReceived, xsRelease, "l0", false},
		{TSSealed, TOpRestore, RKNone, xsRestore, "r0", false},
		{TSReleasing, TOpRelease, RKNone, xsRelease, "l1", false},
		{TSReleased, TOpRelease, RKNone, 0, "", true},
		{TSReleased, TOpRestore, RKDeclined, xsRestore, "r0", false},
		{TSReleased, TOpStepDown, RKHome, xsStepDown, "d0", false},
		{TSRestoring, TOpRestore, RKNone, xsRestore, "r1", false},
		{TSSteppingDown, TOpStepDown, RKNone, xsStepDown, "d1a", false},
		{TSSite, TOpReceive, RKSealed, xsReceive, "v0", false},
		{TSReceiving, TOpDecline, RKNone, xsDecline, "n0", false},
		{TSClearing, TOpDecline, RKNone, xsDecline, "n1", false},
		{TSReceived, TOpReceive, RKSealed, 0, "", true},
		{TSReceived, TOpTake, RKReleased, xsTake, "k0", false},
		{TSTaking, TOpDecline, RKNone, xsUntake, "u0", false},
		{TSUntaking, TOpDecline, RKNone, xsUntake, "u1", false},
		{TSMending, TOpTake, RKNone, xsTake, "k10b", false},
		{TSReceived, TOpDecline, RKNone, xsDecline, "n0", false},
		{TSDeclining, TOpDecline, RKNone, xsDecline, "n1", false},
		{TSDeclined, TOpReceive, RKSealed, xsReceive, "v0", false},
		{TSDeclined, TOpDecline, RKNone, 0, "", true},
		{TSCommitted, TOpTake, RKNone, xsTake, "k6", false},
		{TSHome, TOpTake, RKNone, 0, "", true},
	}
	// the appendix has 28 rows; "site(T) step-down" is a noop (no transition), and "A home(T) seal" and
	// "B site(t) receive" are the rows for home and site that any host takes: they are the first and the
	// eleventh above, not extra rows
	t3 := Rev3()
	got := t3.Rows
	if len(got) != len(want) {
		t.Fatalf("%d rows, want %d", len(got), len(want))
	}
	key := func(s TS, op TOp, rec TRK, scr uint8, start uint8, rp bool) [6]int {
		return [6]int{int(s), int(op), int(rec), int(scr), int(start), b2i(rp)}
	}
	have := map[[6]int]int{}
	for _, g := range got {
		if g.Only != 0 {
			t.Errorf("row %s %s is restricted to a host: the rows are keyed by the state alone", g.S, g.Op)
		}
		have[key(g.S, g.Op, g.Rec, g.Scr, g.Start, g.Reprint)]++
	}
	for _, w := range want {
		start := uint8(0)
		if w.start != "" {
			start = at(t3.Scripts[w.scr], w.start)
		}
		k := key(w.s, w.op, w.rec, w.scr, start, w.reprint)
		if have[k] != 1 {
			t.Errorf("the appendix row %s %s (record %s, run %s) is not exactly once among the rows", w.s, w.op, w.rec, w.start)
		}
		have[k]--
	}
	// the minted token, the return switch's rows apply to both hosts
	for _, isA := range []bool{false, true} {
		w := XStart()
		w.A.Hx, w.B.Hx = true, true
		w.host(isA).S = TSHome
		w.host(!isA).S = TSSite
		if len(t3.accept(&w, isA, TOpSeal, TRec{})) != 1 {
			t.Errorf("seal is not accepted from home(t) on %s", xHostName(isA))
		}
		w.host(isA).S = TSSite
		if len(t3.accept(&w, isA, TOpReceive, TRec{RKSealed, 2, 1})) != 1 {
			t.Errorf("receive is not accepted from site(t) on %s", xHostName(isA))
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestA3StepsAreTheAppendix(t *testing.T) {
	want := map[uint8]string{
		xsSeal:     "s0 Q s1 s2 s3 s4 s5 s6 s6b s7 s8",
		xsRestore:  "r0 Q r1 r2 r3 r4 r5 r6",
		xsRelease:  "l0 Q l1 l2",
		xsStepDown: "d0 Q d1a d1b d1c d2 d3 d4",
		xsReceive:  "v0 Q v1 v1b v2 v3 v3b v4 v5a v5b v6",
		xsDecline:  "n0 Q n1 n2 n3 n4 n5",
		xsUntake:   "u0 Q u1 u2",
		xsTake:     "k0 k1 k2 k2w Q k3 k4 k5 k6 k7a k7b k7c k7d k8 k9 k10 k10a k10b k10c k10d k11 k12 k13 k14",
	}
	// the appendix's rows; s6b, v1b, v3b are "H.F / H.R / H.W := uuid, after"; v5a and v5b are one row (the private server)
	wr := map[uint8]string{
		xsSeal: "s0 s1 s6b s8", xsRestore: "r0 r4 r6", xsRelease: "l0 l1 l2", xsStepDown: "d0 d1a d1c d4",
		xsReceive: "v0 v1b v3b v4 v6", xsDecline: "n0 n5", xsUntake: "u0 u2", xsTake: "k2w k5 k7a k7c k10a k10c k11 k14",
	}
	for scr, names := range want {
		var got, wrs []string
		for _, s := range Rev3().Scripts[scr] {
			got = append(got, s.Name)
			if s.Wr {
				wrs = append(wrs, s.Name)
			}
		}
		if strings.Join(got, " ") != names {
			t.Errorf("script %d: %s, the appendix has %s", scr, strings.Join(got, " "), names)
		}
		if strings.Join(wrs, " ") != wr[scr] {
			t.Errorf("script %d writes at %s, the appendix writes at %s", scr, strings.Join(wrs, " "), wr[scr])
		}
	}
}

func TestA2EveryOtherCellIsRefused(t *testing.T) {
	tb := Rev3()
	XCurrent = tb
	listed := map[[2]int]bool{}
	for _, r := range tb.Rows {
		listed[[2]int{int(r.S), int(r.Op)}] = true
	}
	d := newXDrv(t, tb)
	_, received := d.attempt()
	d.do(false, TOpRelease, received, -1)
	d.do(true, TOpDecline, TRec{}, -1)
	recs := append([]TRec{{}}, d.w.Bagged()...)
	for _, isA := range []bool{false, true} {
		for s := TSHome; s <= TSMending; s++ {
			for _, op := range xAllOps {
				if listed[[2]int{int(s), int(op)}] {
					continue
				}
				w := d.w
				w.host(isA).S = s
				for _, rec := range recs {
					if len(tb.accept(&w, isA, op, rec)) > 0 {
						t.Errorf("%s %s in %s with %s is accepted, and the appendix does not list it", xHostName(isA), op, s, rec)
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// A.5 and A.4

func TestA5Conditions(t *testing.T) {
	mk := func(isA bool, s TS, tok, site, phase, epoch, left int8, mnt, ro bool) XW {
		w := XStart()
		h := w.host(isA)
		h.Hx, h.S, h.T, h.Mnt, h.RO, h.Left, h.Wex = true, s, tok, mnt, ro, left, true
		h.Site, h.Phase, h.Epoch = site, phase, epoch
		return w
	}
	type c struct {
		name         string
		w            XW
		isA          bool
		gate, fence  bool
		siteCtl, mnt bool
	}
	cases := []c{
		{"B home, claim home at the token", mk(false, TSHome, 3, cSiteB, cpHome, 3, 0, true, false), false, true, true, false, true},
		{"B home, claim at another epoch", mk(false, TSHome, 3, cSiteB, cpHome, 2, 0, true, false), false, false, false, false, true},
		{"B home, read-only flag set", mk(false, TSHome, 3, cSiteB, cpHome, 3, 0, true, true), false, false, false, false, true},
		{"B home, not mounted", mk(false, TSHome, 3, cSiteB, cpHome, 3, 0, false, false), false, false, false, false, true},
		{"B home, claim names the other host", mk(false, TSHome, 3, cSiteA, cpHome, 3, 0, true, false), false, false, false, false, true},
		{"B home, left marker at the epoch", mk(false, TSHome, 3, cSiteB, cpHome, 3, 3, true, false), false, false, false, false, true},
		{"B home, left marker below the epoch", mk(false, TSHome, 3, cSiteB, cpHome, 3, 2, true, false), false, true, true, false, true},
		{"B home, claim quiesced", mk(false, TSHome, 3, cSiteB, cpQuiesced, 3, 0, true, false), false, false, false, false, true},
		{"B sealing", mk(false, TSSealing, 3, cSiteB, cpHome, 3, 0, true, false), false, false, false, false, false},
		{"B restoring, claim at T+1 home", mk(false, TSRestoring, 3, cSiteB, cpHome, 4, 0, true, false), false, true, true, false, false},
		{"B restoring, claim not yet written", mk(false, TSRestoring, 3, cSiteB, cpQuiesced, 2, 0, true, false), false, false, false, false, false},
		{"B restoring, claim at T", mk(false, TSRestoring, 3, cSiteB, cpHome, 3, 0, true, false), false, false, false, false, false},
		{"B released", mk(false, TSReleased, 3, cSiteB, cpHome, 3, 0, true, false), false, false, false, false, false},
		{"B stepping-down", mk(false, TSSteppingDown, 3, cSiteB, cpHome, 3, 0, true, false), false, false, false, true, false},
		{"B site", mk(false, TSSite, 3, cSiteB, cpHome, 3, 0, false, false), false, false, false, true, true},
		{"A committed, promoting at T", mk(true, TSCommitted, 3, cSiteA, cpPromoting, 3, 0, true, false), true, true, false, false, false},
		{"A committed, home at T", mk(true, TSCommitted, 3, cSiteA, cpHome, 3, 0, true, false), true, true, true, false, false},
		{"A committed, claim at another epoch", mk(true, TSCommitted, 3, cSiteA, cpPromoting, 2, 0, true, false), true, false, false, false, false},
		{"A committed, claim names B", mk(true, TSCommitted, 3, cSiteB, cpPromoting, 3, 0, true, false), true, false, false, false, false},
		{"A committed, unmounted (the site system)", mk(true, TSCommitted, 3, cSiteA, cpPromoting, 3, 0, false, false), true, false, false, false, false},
		{"A received", mk(true, TSReceived, 3, cSiteA, cpPromoting, 3, 0, true, false), true, false, false, true, false},
		{"A taking: the site controller is refused", mk(true, TSTaking, 3, cSiteA, cpPromoting, 3, 0, true, false), true, false, false, false, false},
		{"A untaking: the site controller is admitted", mk(true, TSUntaking, 3, cSiteA, cpPromoting, 3, 0, true, false), true, false, false, true, false},
		{"A mending: the gate is false", mk(true, TSMending, 3, cSiteA, cpPromoting, 3, 0, true, false), true, false, false, false, false},
		{"A home, claim home", mk(true, TSHome, 3, cSiteA, cpHome, 3, 0, true, false), true, true, true, false, true},
		{"A home, claim promoting", mk(true, TSHome, 3, cSiteA, cpPromoting, 3, 0, true, false), true, false, false, false, true},
		{"A receiving", mk(true, TSReceiving, 3, cSiteB, cpQuiesced, 2, 0, false, false), true, false, false, true, false},
		{"A clearing", mk(true, TSClearing, 3, 0, 0, 0, 0, false, false), true, false, false, true, false},
		{"A declining", mk(true, TSDeclining, 3, 0, 0, 0, 0, false, false), true, false, false, true, false},
		{"A declined", mk(true, TSDeclined, 3, 0, 0, 0, 0, false, false), true, false, false, true, true},
		{"A site", mk(true, TSSite, 3, 0, 0, 0, 0, false, false), true, false, false, true, true},
	}
	for _, c := range cases {
		w := c.w
		if g := a5Gate(&w, c.isA); g != c.gate {
			t.Errorf("%s: GATE %v, A.5 says %v", c.name, g, c.gate)
		}
		if f := a5FenceCtl(&w, c.isA); f != c.fence {
			t.Errorf("%s: FENCE_CONTROLLER %v, A.5 says %v", c.name, f, c.fence)
		}
		if s := a5SiteCtl(&w, c.isA); s != c.siteCtl {
			t.Errorf("%s: SITE_CONTROLLER %v, A.5 says %v", c.name, s, c.siteCtl)
		}
		if m := a5Maint(&w, c.isA); m != c.mnt {
			t.Errorf("%s: MAINTENANCE %v, A.5 says %v", c.name, m, c.mnt)
		}
		// VM_START is the site controller's condition for the site role, the home controller's for the home role
		w.host(c.isA).Ctl = ctlSite
		if v := a5VmStart(&w, c.isA); v != c.siteCtl {
			t.Errorf("%s: VM_START in the site role %v, A.5 says %v", c.name, v, c.siteCtl)
		}
		w.host(c.isA).Ctl = ctlHome
		if v := a5VmStart(&w, c.isA); v != c.fence {
			t.Errorf("%s: VM_START in the home role %v, A.5 says %v", c.name, v, c.fence)
		}
	}
	w := XStart()
	w.B.Hx = false
	if a5Gate(&w, false) || a5FenceCtl(&w, false) || a5SiteCtl(&w, false) || a5Maint(&w, false) {
		t.Error("a host with no readable handoff file satisfied a condition")
	}
}

// A rerun begins with step Q: a row that starts in the middle of a script goes
// through Q first, then to the step A.2 names. Fails if the jump is dropped.
func TestAReRunBeginsWithQ(t *testing.T) {
	tb := Rev3()
	XCurrent = tb
	for _, row := range tb.Rows {
		if row.Scr == 0 || row.Start == 0 {
			continue
		}
		sc := tb.Scripts[row.Scr]
		q := qIndex(sc)
		if q < 0 {
			t.Errorf("script %d has no step Q", row.Scr)
			continue
		}
		w := XStart()
		h := &w.A
		h.Hx, h.S, h.Wex, h.Mt = true, row.S, true, true
		ok, ran := tb.beginN(&w, true, row, TRec{})
		if !ok || ran != "Q" {
			t.Errorf("%s from %s: the first step executed is %q, not Q", row.Op, row.S, ran)
		}
		if w.RA.On && w.RA.Step != row.Start {
			t.Errorf("%s from %s: after Q the run continues at %s, not %s", row.Op, row.S, sc[w.RA.Step].Name, sc[row.Start].Name)
		}
		if w.A.Mt {
			t.Errorf("%s from %s: Q left a maintenance unit running", row.Op, row.S)
		}
	}
}

func TestA4AfterAReboot(t *testing.T) {
	tb := Rev3()
	XCurrent = tb
	type exp struct {
		cur, mnt, wr bool
		ctl          int8
		mt           bool
	}
	home, site := true, false
	aHome := func(w *XW, s TS, ph int8) {
		a := &w.A
		a.Hx, a.S, a.Wex, a.Prof, a.T, a.Site, a.Phase, a.Epoch = true, s, true, sysHome, 3, cSiteA, ph, 3
	}
	cases := []struct {
		name  string
		isA   bool
		setup func(w *XW)
		want  exp
	}{
		{"B home", false, func(w *XW) {}, exp{home, true, true, ctlHome, true}},
		{"B sealing, unmounted since s4: a boot mounts it", false, func(w *XW) { w.B.S, w.B.Phase, w.B.Epoch, w.B.Mnt = TSSealing, cpQuiesced, 1, false }, exp{home, true, false, ctlNone, false}},
		{"B sealed, read-only", false, func(w *XW) { w.B.S, w.B.RO = TSSealed, true }, exp{home, true, false, ctlNone, false}},
		{"B releasing", false, func(w *XW) { w.B.S, w.B.RO = TSReleasing, true }, exp{home, true, false, ctlNone, false}},
		{"B released", false, func(w *XW) { w.B.S, w.B.RO, w.B.Left = TSReleased, true, 1 }, exp{home, true, false, ctlNone, false}},
		{"B restoring, claim not on disk", false, func(w *XW) { w.B.S, w.B.Phase = TSRestoring, cpQuiesced }, exp{home, true, false, ctlNone, false}},
		{"B restoring, claim on disk", false, func(w *XW) { w.B.S, w.B.Epoch = TSRestoring, w.B.T+1 }, exp{home, true, true, ctlHome, false}},
		{"B stepping-down, the bootloader holds the home system", false, func(w *XW) { w.B.S, w.B.Prof = TSSteppingDown, sysHome }, exp{home, true, false, ctlNone, false}},
		{"B stepping-down, the site system", false, func(w *XW) { w.B.S, w.B.Prof = TSSteppingDown, sysSite }, exp{site, false, false, ctlSite, false}},
		{"B site", false, func(w *XW) { w.B.S, w.B.Prof = TSSite, sysSite }, exp{site, false, false, ctlSite, true}},
		{"A site", true, func(w *XW) { w.A.Hx, w.A.S = true, TSSite }, exp{site, false, false, ctlSite, true}},
		{"A declined", true, func(w *XW) { w.A.Hx, w.A.S = true, TSDeclined }, exp{site, false, false, ctlSite, true}},
		{"A received, W exists unmounted", true, func(w *XW) { w.A.Hx, w.A.S, w.A.Wex = true, TSReceived, true }, exp{site, false, false, ctlSite, false}},
		{"A taking", true, func(w *XW) { w.A.Hx, w.A.S, w.A.Wex = true, TSTaking, true }, exp{site, false, false, ctlNone, false}},
		{"A untaking", true, func(w *XW) { w.A.Hx, w.A.S, w.A.Wex = true, TSUntaking, true }, exp{site, false, false, ctlSite, false}},
		{"A received, booted by hand into the home system", true, func(w *XW) { aHome(w, TSReceived, cpPromoting) }, exp{home, true, false, ctlNone, false}},
		{"A committed, bootloader not yet written", true, func(w *XW) { aHome(w, TSCommitted, cpPromoting); w.A.Prof = sysSite }, exp{site, false, false, ctlNone, false}},
		{"A committed, bootloader written, claim promoting", true, func(w *XW) { aHome(w, TSCommitted, cpPromoting) }, exp{home, true, true, ctlNone, false}},
		{"A committed, bootloader written, claim home", true, func(w *XW) { aHome(w, TSCommitted, cpHome) }, exp{home, true, true, ctlHome, false}},
		{"A mending: mounted, nothing runs", true, func(w *XW) { aHome(w, TSMending, cpPromoting) }, exp{home, true, false, ctlNone, false}},
		{"A home", true, func(w *XW) { aHome(w, TSHome, cpHome) }, exp{home, true, true, ctlHome, true}},
	}
	for _, c := range cases {
		w := XStart()
		c.setup(&w)
		h := w.host(c.isA)
		h.Wr, h.Ctl, h.Mt = true, ctlHome, true // whatever ran before is gone after the boot
		tb.Boot(&w, c.isA)
		got := exp{h.Cur == sysHome, h.Mnt, h.Wr, h.Ctl, h.Mt}
		if got != c.want {
			t.Errorf("%s: after a reboot home-system=%v mounted=%v writers=%v controller=%d maintenance=%v; A.4 says %+v", c.name, got.cur, got.mnt, got.wr, got.ctl, got.mt, c.want)
		}
	}
}

// ---------------------------------------------------------------------------
// seal's unmount, the holders

func TestSealUnmountAndTheHolders(t *testing.T) {
	tb := Rev3()
	sc := tb.Scripts[xsSeal]
	idx := func(n string) int { return int(at(sc, n)) }
	// a holder present at s0: an early refusal, exit 3, nothing written
	d := newXDrv(t, tb)
	d.w.B.Hold = true
	if d.offered(false, TOpSeal, TRec{}) {
		t.Error("seal was accepted with a holder under the state")
	}
	// a holder that appears after s0: s4's unmount fails, exit 4, sealing(T), and only restore is accepted
	d = newXDrv(t, tb)
	d.do(false, TOpSeal, TRec{}, idx("s4")) // s0 Q s1 s2 s3
	d.w.B.Hold = true
	XCurrent = tb
	if len(tb.accept(&d.w, false, TOpSeal, TRec{})) != 0 {
		t.Error("seal from sealing(T) was accepted")
	}
	w := d.w
	w.RB = XRun{On: true, Op: TOpSeal, Scr: xsSeal, Step: uint8(idx("s4")), T: 2, Q: true}
	tb.advance(&w, false, false) // s4
	if w.RB.On || !w.B.Mnt || w.B.S != TSSealing {
		t.Fatalf("s4 with a holder: run %v mounted %v state %s", w.RB.On, w.B.Mnt, w.B.S)
	}
	if !d.offered(false, TOpRestore, TRec{}) || d.offered(false, TOpRelease, TRec{RKReceived, 2, 1}) {
		t.Error("from sealing(T) only restore may be accepted")
	}
	// a holder writes through its descriptor after the flag while the state is mounted: the write is in S, not in F
	w.B.RO = true
	moves := xTransitions(tb, w)
	found := false
	for _, m := range moves {
		if strings.Contains(m.label(), "holder on B writes through its descriptor") {
			found = true
			if m.to.B.Gen == w.B.Gen {
				t.Error("a held descriptor's write did not move the generation")
			}
		}
	}
	if !found {
		t.Error("the model offers no write through a held descriptor on a mounted, read-only state")
	}
	// a mount pulled back after s4: s5's proof fails, exit 4, the flag is not set
	d = newXDrv(t, tb)
	d.do(false, TOpSeal, TRec{}, idx("s5")) // up to s4: unmounted
	if d.w.B.Mnt {
		t.Fatal("s4 did not unmount")
	}
	d.units(false) // a timer starts a writer: the start pulls the mount before the gate refuses
	if !d.w.B.Mnt || d.w.B.Wr {
		t.Fatalf("mounted %v writers %v", d.w.B.Mnt, d.w.B.Wr)
	}
	w = d.w
	w.RB = XRun{On: true, Op: TOpSeal, Scr: xsSeal, Step: uint8(idx("s5")), T: 2, Q: true}
	tb.advance(&w, false, false)
	if w.RB.On || w.B.S != TSSealing || w.B.RO || w.B.Fx[1] {
		t.Errorf("s5 over a re-pulled mount: run %v state %s flag %v final %v", w.RB.On, w.B.S, w.B.RO, w.B.Fx[1])
	}
	// the whole seal with no holder: unmounted at the end, the generation as the final recorded
	d = newXDrv(t, tb)
	d.do(false, TOpSeal, TRec{}, -1)
	if d.w.B.S != TSSealed || d.w.B.Mnt || !d.w.B.RO || d.w.B.FGen[1] != d.w.B.Gen {
		t.Errorf("sealed: %+v", d.w.B)
	}
}

// ---------------------------------------------------------------------------
// objects, names, take's new states

func TestObjectsAreNamedBeforeTheyExist(t *testing.T) {
	d := newXDrv(t, Rev3())
	d.do(false, TOpSeal, TRec{}, -1)
	sealed := d.find(RKSealed, -1)
	steps := len(Rev3().Scripts[xsReceive])
	for n := 1; n <= steps; n++ {
		w0 := d.w
		d.do(true, TOpReceive, sealed, n)
		a := &d.w.A
		if a.Wex && !a.Wnamed {
			t.Errorf("after %d steps of receive the writable state exists and is not named", n)
		}
		if a.PG && !a.PGnamed {
			t.Errorf("after %d steps of receive the private server runs and is not named", n)
		}
		if n < steps {
			d.do(true, TOpDecline, TRec{}, -1)
			if a.Wex || a.PG || a.S != TSSite {
				t.Errorf("after %d steps of receive, decline left W=%v server=%v in %s", n, a.Wex, a.PG, a.S)
			}
		}
		d.w = w0
	}
	// the inverse removes only what it can identify; anything else blocks, named, exit 4
	d.do(true, TOpReceive, sealed, int(at(Rev3().Scripts[xsReceive], "v3"))) // up to v2: the copy pulled and recorded, no W yet
	d.w.A.Wex, d.w.A.Wsrc = true, 99
	d.do(true, TOpDecline, TRec{}, -1)
	if !d.w.A.Wex || d.w.A.S != TSClearing {
		t.Errorf("decline removed or stepped past a subvolume it cannot identify: %v %s", d.w.A.Wex, d.w.A.S)
	}
	d.w.A.S, d.w.A.T = TSSite, 2
	if d.offered(true, TOpReceive, sealed) {
		t.Error("receive was accepted with a subvolume at the place")
	}
}

func TestTakeIsUndoneFromTaking(t *testing.T) {
	tb := Rev3()
	d := newXDrv(t, tb)
	_, received := d.attempt()
	d.do(false, TOpRelease, received, -1)
	released := d.find(RKReleased, -1)
	w0 := d.w
	// a refusal in k0..k2 changes nothing; stopped after k2w the file reads taking(T), the controller is still up
	for n, want := range map[int]TS{3: TSReceived, 4: TSTaking, 5: TSTaking} { // k0 k1 k2 | k2w | Q
		d.w = w0
		d.do(true, TOpTake, released, n)
		if d.w.A.S != want {
			t.Errorf("after %d steps: %s, want %s", n, d.w.A.S, want)
		}
	}
	// in taking(T) only decline is accepted, and a timer cannot start the controller
	d.w = w0
	d.do(true, TOpTake, released, int(at(tb.Scripts[xsTake], "k4"))) // k0..k3: the controller stopped
	if d.w.A.Ctl != ctlNone || d.w.A.S != TSTaking {
		t.Fatalf("%+v", d.w.A)
	}
	d.units(true)
	if d.w.A.Ctl != ctlNone {
		t.Fatal("a start of the site controller in taking(T) was admitted")
	}
	if d.offered(true, TOpTake, released) || d.offered(true, TOpTake, TRec{}) || !d.offered(true, TOpDecline, TRec{}) {
		t.Fatal("from taking(T) only decline may be accepted")
	}
	d.do(true, TOpDecline, TRec{}, -1)
	if d.w.A.S != TSReceived || d.w.A.Ctl != ctlSite {
		t.Fatalf("decline from taking: %s controller %d", d.w.A.S, d.w.A.Ctl)
	}
	if !d.offered(true, TOpTake, released) {
		t.Fatal("take is not accepted again from received(T)")
	}
	// decline in taking is not final for T; decline in received is
	d.do(true, TOpDecline, TRec{}, -1)
	if d.w.A.S != TSDeclined || d.w.A.Decl != d.w.A.T {
		t.Fatalf("%s", d.w.A.S)
	}
	// mending: the sites row flipped by hand after the commit is repaired, and take completes
	d = newXDrv(t, tb)
	_, received = d.attempt()
	d.do(false, TOpRelease, received, -1)
	d.do(true, TOpTake, d.find(RKReleased, -1), int(at(tb.Scripts[xsTake], "k10"))) // up to k9
	d.w.A.Hme = false
	d.do(true, TOpTake, TRec{}, -1)
	if d.w.A.S != TSHome || !d.w.A.Hme || !d.w.A.Wr {
		t.Fatalf("mending did not complete: %s home-is-me %v writers %v", d.w.A.S, d.w.A.Hme, d.w.A.Wr)
	}
}

func TestReturnSwitch(t *testing.T) {
	tb := Rev3()
	d := newXDrv(t, tb)
	_, received := d.attempt()
	d.do(false, TOpRelease, received, -1)
	d.do(true, TOpTake, d.find(RKReleased, -1), -1)
	d.do(false, TOpStepDown, d.find(RKHome, -1), -1)
	if d.w.A.S != TSHome || d.w.B.S != TSSite || !d.w.A.Wr {
		t.Fatalf("setup: %s %s", d.w.A.S, d.w.B.S)
	}
	// the rows are keyed by state: node A, home(T), seals; node B, site(T), receives
	d.w.Seals = 1
	d.do(true, TOpSeal, TRec{}, -1)
	sealed := d.find(RKSealed, d.w.A.T)
	if d.w.A.S != TSSealed || sealed.T != 3 {
		t.Fatalf("node A: %s %v", d.w.A.S, sealed)
	}
	// node B's old state is at the place: receive is refused until the owner has deleted it
	if d.offered(false, TOpReceive, sealed) {
		t.Fatal("node B received over its old state")
	}
	for _, m := range xTransitions(tb, d.w) {
		if strings.Contains(m.label(), "owner deletes B's old state") {
			d.w = m.to
		}
	}
	if d.w.B.Wex {
		t.Fatal("the owner's deletion was not offered")
	}
	d.do(false, TOpReceive, sealed, -1)
	d.do(true, TOpRelease, d.find(RKReceived, 3), -1)
	d.do(false, TOpTake, d.find(RKReleased, 3), -1)
	if d.w.B.S != TSHome || !d.w.B.Wr || d.w.A.Wr {
		t.Fatalf("the return switch: B %s writers %v, A writers %v", d.w.B.S, d.w.B.Wr, d.w.A.Wr)
	}
	d.do(true, TOpStepDown, d.find(RKHome, 3), -1)
	if d.w.A.S != TSSite {
		t.Fatalf("%s", d.w.A.S)
	}
	if two := d.w.A.Wr && d.w.B.Wr; two {
		t.Fatal("two homes")
	}
}

func TestNoHandoffFile(t *testing.T) {
	tb := Rev3()
	XCurrent = tb
	w := XStart()
	if w.A.Hx {
		t.Fatal("setup")
	}
	for _, op := range xAllOps {
		for _, rec := range []TRec{{}, {RKSealed, 2, 1}, {RKReleased, 2, 1}, {RKDeclined, 2, 1}} {
			if len(tb.accept(&w, true, op, rec)) > 0 {
				t.Errorf("node A with no handoff file accepted %s with %s", op, rec)
			}
		}
	}
	tb.Boot(&w, true)
	if w.A.Wr || w.A.Ctl != ctlNone || w.A.Mt {
		t.Errorf("node A with no handoff file started something: %+v", w.A)
	}
	offered := func(w XW) bool {
		for _, tr := range xTransitions(tb, w) {
			if strings.Contains(tr.label(), "first handoff file") {
				return true
			}
		}
		return false
	}
	if !offered(XStart()) {
		t.Error("the module's first file is not offered on a fresh host")
	}
	w.A.Wex = true
	if offered(w) {
		t.Error("the module wrote a first file over an existing state")
	}
	w = XStart()
	w.B.Hx = false // a host that lost its file: the restore case, not explored: it refuses everything
	for _, op := range xAllOps {
		if len(tb.accept(&w, false, op, TRec{})) > 0 {
			t.Errorf("node B with no handoff file accepted %s", op)
		}
	}
	tb.Boot(&w, false)
	if w.B.Wr || w.B.Ctl != ctlNone {
		t.Error("node B with no handoff file started a unit")
	}
}

// ---------------------------------------------------------------------------
// the check

func TestEveryStepIsAKillPoint(t *testing.T) {
	res := rev3Main()
	seen := map[[2]uint8]bool{}
	for i := range res.states {
		w := &res.states[i]
		for _, isA := range []bool{false, true} {
			if r := w.run(isA); r.On {
				seen[[2]uint8{r.Scr, r.Step}] = true
			}
		}
	}
	for scr, sc := range Rev3().Scripts {
		for i, s := range sc {
			if i == 0 {
				continue // the first step is taken when the operation is accepted
			}
			if !seen[[2]uint8{scr, uint8(i)}] {
				t.Errorf("no reachable state has script %d waiting at step %s: a kill, a reboot and every operation after it were never offered there", scr, s.Name)
			}
		}
	}
	if res.Ambiguous != nil {
		t.Errorf("after a kill at some step the host accepts both or neither of the rerun and the inverse: %s\n  %s", res.Ambiguous.Kind, strings.Join(res.Ambiguous.Trace, "\n  "))
	}
}

// property 6 and trace (i), in revision 3 as it stood before the amendment.
func TestRevision3AsOfC21d4ba48StillShowsTraceI(t *testing.T) {
	res := rev3Old()
	t.Logf("%s", res)
	const vm = "6a: a computer was started on node A by a running controller where VM_START is false or an operation held the lock"
	v := res.Violations[vm]
	if v == nil {
		t.Fatalf("the check no longer finds trace (i) in revision 3 as of c21d4ba48: %v", xKeys(res.Violations))
	}
	t.Logf("trace (i):\n  %s", strings.Join(v.Trace, "\n  "))
	found := false
	for k := range res.Violations {
		if strings.Contains(k, "property 6: the site controller runs on node A in committed") {
			found = true
		}
	}
	if !found {
		t.Errorf("property 6 does not find the controller running in committed: %v", xKeys(res.Violations))
	}
	// the replay: take stops the site controller; a start before the commit; the commit; a computer
	d := newXDrv(t, Rev3Old())
	_, received := d.attempt()
	d.do(false, TOpRelease, received, -1)
	d.do(true, TOpTake, d.find(RKReleased, -1), 5) // k0..k4: the controller is stopped
	if d.w.A.Ctl != ctlNone {
		t.Fatalf("%d", d.w.A.Ctl)
	}
	d.units(true) // a timer, a person or a unit restart
	if d.w.A.Ctl != ctlSite {
		t.Fatal("in revision 3 as of c21d4ba48 the start before the commit is admitted")
	}
	// the amended revision: the same start is refused, from k2w on
	da := newXDrv(t, Rev3())
	_, ra := da.attempt()
	da.do(false, TOpRelease, ra, -1)
	da.do(true, TOpTake, da.find(RKReleased, -1), 6) // k0..k3
	da.units(true)
	if da.w.A.Ctl != ctlNone {
		t.Fatal("the amended revision admits a start of the site controller in taking(T)")
	}
}

// The previous amended revision 3 (e4d923a93) is the fourth regression set: the
// five findings must still be found in it. Nothing is patched.
func TestPreviousAmendedRevision3StillShowsItsFindings(t *testing.T) {
	res := rev3Prev()
	t.Logf("%s", res)
	for _, k := range []string{
		"property 6: a writer of the state runs on node B in sealing, where GATE is false and no operation holds the lock",
		"property 6: the site controller runs on node A in taking, where SITE_CONTROLLER is false and no operation holds the lock",
		"6d: a maintenance unit runs on node A in the finished state received where MAINTENANCE is false",
		"property 6: a writer of the state runs on node A in mending, where GATE is false and no operation holds the lock",
		"6a: a computer was started on node A by a running controller where VM_START is false or an operation held the lock",
	} {
		v := res.Violations[k]
		if v == nil {
			t.Errorf("the finding %q is gone from the fourth regression set", k)
			continue
		}
		t.Logf("%s (%d steps):\n  %s", k, len(v.Trace), strings.Join(v.Trace, "\n  "))
	}
	if res.Wedged == 0 || !strings.Contains(strings.Join(res.FirstWedge.Trace, " "), "step k10c") {
		t.Errorf("the wedge after k10c is gone: %d wedged", res.Wedged)
	}
}

// The restated revision 3 under the check (k7b checks nothing after itself, as
// the design decides): clean, in the main run and the second-attempt run. The
// literal reading of k7b is a regression set that still wedges after k10c.
func TestRestatedRevision3UnderTheCheck(t *testing.T) {
	for _, res := range []*XResult{rev3Main(), rev3Second()} {
		t.Logf("%s; bounds: tokens 0..%d, seals %d, client writes %d, finals %d, computers %d, owner deletes %v", res, TMaxTok, res.T.MaxSeals, res.T.MaxWrites, TMaxFin, res.T.MaxVm, res.T.OwnerDeletes)
		for k, v := range res.Violations {
			t.Errorf("violation %q\n  %s", k, strings.Join(v.Trace, "\n  "))
		}
		if res.Ambiguous != nil || res.Dead != 0 || res.NoRetry != 0 || res.Wedged != 0 {
			t.Errorf("ambiguous %v, dead %d, cannot retry %d, wedged %d", res.Ambiguous, res.Dead, res.NoRetry, res.Wedged)
		}
	}
	lit := rev3LitMain()
	t.Logf("%s", lit)
	if lit.Wedged == 0 || !strings.Contains(strings.Join(lit.FirstWedge.Trace, " "), "step k10c") {
		t.Errorf("the literal reading of k7b: expected the wedge after k10c, got %d wedged", lit.Wedged)
	} else {
		t.Logf("the wedge under the literal reading of k7b, %d steps:\n  %s", len(lit.FirstWedge.Trace), strings.Join(lit.FirstWedge.Trace, "\n  "))
	}
}

func TestTheWedgeAfterK10c(t *testing.T) {
	for _, tb := range []*XTables{Rev3(), Rev3Lit()} {
		d := newXDrv(t, tb)
		_, received := d.attempt()
		d.do(false, TOpRelease, received, -1)
		released := d.find(RKReleased, -1)
		sc := tb.Scripts[xsTake]
		d.do(true, TOpTake, released, int(at(sc, "k10"))) // up to k9
		d.w.A.Hme = false                                 // the sites row flipped by hand
		d.w.RA = XRun{On: true, Op: TOpTake, Scr: xsTake, Step: at(sc, "k10"), T: 2, Rec: released, Q: true}
		for d.w.RA.On && sc[d.w.RA.Step].Name != "k10d" {
			tb.advance(&d.w, true, false)
		}
		*d.w.run(true) = XRun{} // killed after k10c
		if d.w.A.S != TSCommitted || d.w.A.Wr || !d.w.A.Act || d.w.A.Cur != sysHome {
			t.Fatalf("%s setup: %s writers %v activated %v", tb.Name, d.w.A.S, d.w.A.Wr, d.w.A.Act)
		}
		if !d.offered(true, TOpTake, TRec{}) {
			t.Fatal("take is not even accepted")
		}
		d.do(true, TOpTake, TRec{}, -1)
		if tb.Name == Rev3Lit().Name {
			// the literal reading of k7b: its "then: the gate is true; PostgreSQL active" applies when the switch was skipped: nothing starts the services
			if d.w.A.S != TSCommitted || d.w.A.Wr {
				t.Fatalf("literal reading: take completed: %s", d.w.A.S)
			}
			d.boot(true) // a reboot, or a person starting the units, repairs it: no operation does
			d.do(true, TOpTake, TRec{}, -1)
			if d.w.A.S != TSHome {
				t.Fatalf("after a reboot: %s", d.w.A.S)
			}
		} else if d.w.A.S != TSHome || !d.w.A.Wr {
			// the design: k7b checks nothing, k7d ensures the gate and take completes
			t.Fatalf("take did not complete: %s writers %v", d.w.A.S, d.w.A.Wr)
		}
	}
}

func TestSecondReviewTracesInRevision2(t *testing.T) {
	r2 := Rev2XF()
	res := rev2fResult()
	r2n := rev2Result() // revision 2 as it was, with no first file
	t.Logf("%s\n%s", res, r2n)
	t.Run("e: receive killed after the writable state is made; decline; receive: refused for good, an orphan", func(t *testing.T) {
		d := newXDrv(t, r2)
		d.do(false, TOpSeal, TRec{}, -1)
		sealed := d.find(RKSealed, -1)
		d.do(true, TOpReceive, sealed, 5) // v0 v1 v1b v2 v3
		if !d.w.A.Wex || d.w.A.Wnamed {
			t.Fatalf("setup: W exists %v named %v", d.w.A.Wex, d.w.A.Wnamed)
		}
		d.do(true, TOpDecline, TRec{}, -1)
		if d.w.A.S != TSSite || !d.w.A.Wex {
			t.Fatalf("decline: %s, W exists %v", d.w.A.S, d.w.A.Wex)
		}
		if d.offered(true, TOpReceive, sealed) {
			t.Fatal("receive was accepted over the orphan")
		}
		if m := xSafety(r2, &XW{}, &d.w); !strings.Contains(m, "orphan") {
			t.Fatalf("the property says %q", m)
		}
		if !res.wedged(d.w) {
			t.Fatal("the full check does not report this state as wedged")
		}
		d3 := newXDrv(t, Rev3())
		d3.do(false, TOpSeal, TRec{}, -1)
		d3.do(true, TOpReceive, d3.find(RKSealed, -1), 5)
		d3.do(true, TOpDecline, TRec{}, -1)
		if d3.w.A.Wex || d3.w.A.S != TSSite {
			t.Fatalf("revision 3: W exists %v in %s", d3.w.A.Wex, d3.w.A.S)
		}
	})
	t.Run("f: node A with no handoff file: receive is never accepted", func(t *testing.T) {
		if r2n.NoRetry == 0 || !r2n.noRetry(XStart()) {
			t.Fatal("the full check does not report the start state: nothing can make node A home")
		}
		w := XStart()
		XCurrent = Rev2X()
		if len(Rev2X().accept(&w, true, TOpReceive, TRec{RKSealed, 2, 1})) > 0 {
			t.Fatal("accepted")
		}
		if rev3Main().noRetry(XStart()) {
			t.Fatal("revision 3 cannot make node A home from the start")
		}
	})
	t.Run("g: the commit, a power cut, the site system boots, its controller starts a computer", func(t *testing.T) {
		d := newXDrv(t, r2)
		_, received := d.attempt()
		d.do(false, TOpRelease, received, -1)
		d.do(true, TOpTake, d.find(RKReleased, -1), 6) // k0..k5: the commit is the last write
		if d.w.A.S != TSCommitted {
			t.Fatalf("%s", d.w.A.S)
		}
		d.boot(true)
		prev := d.w
		if d.w.A.Ctl != ctlSite {
			t.Fatalf("the site controller did not start: %d", d.w.A.Ctl)
		}
		d.w.A.Vm = 1
		if m := xSafety(r2, &prev, &d.w); !strings.Contains(m, "computer") {
			t.Fatalf("the property says %q", m)
		}
		d3 := newXDrv(t, Rev3())
		_, received3 := d3.attempt()
		d3.do(false, TOpRelease, received3, -1)
		d3.do(true, TOpTake, d3.find(RKReleased, -1), 8) // k0..k5 with k2w
		d3.boot(true)
		if d3.w.A.Ctl != ctlNone {
			t.Fatalf("revision 3: the site controller started in committed(T): %d", d3.w.A.Ctl)
		}
	})
	t.Run("h: the gate on node A after take is refused on the marker: no home", func(t *testing.T) {
		d := newXDrv(t, r2)
		_, received := d.attempt()
		d.do(false, TOpRelease, received, -1)
		d.do(true, TOpTake, d.find(RKReleased, -1), -1)
		if d.w.A.S == TSHome || d.w.A.Wr {
			t.Fatalf("take completed: %s writers %v", d.w.A.S, d.w.A.Wr)
		}
		if !res.wedged(d.w) {
			t.Fatal("the full check does not report this state as wedged")
		}
		if xReach(r2, d.w, 400000) {
			t.Fatal("a home is reachable")
		}
		d3 := newXDrv(t, Rev3())
		_, r3 := d3.attempt()
		d3.do(false, TOpRelease, r3, -1)
		d3.do(true, TOpTake, d3.find(RKReleased, -1), -1)
		if d3.w.A.S != TSHome || !d3.w.A.Wr {
			t.Fatalf("revision 3: %s", d3.w.A.S)
		}
	})
	for _, k := range []string{"6a: a computer was started on node A by a running controller where VM_START is false or an operation held the lock", "an orphan: node A's writable state exists and the handoff file does not name it"} {
		if res.Violations[k] == nil {
			t.Errorf("the full check of revision 2 did not report %q: %v", k, xKeys(res.Violations))
		}
	}
}

// Properties 6a to 6d, each shown able to fail: a world built to break it, and
// the property's own report of it. A property that cannot fail proves nothing.
func TestPropertiesSixAToSixD(t *testing.T) {
	tb := Rev3()
	XCurrent = tb
	base := func() XW {
		w := XStart()
		h := &w.A
		h.Hx, h.S, h.T, h.Wex, h.Mnt, h.Site, h.Phase, h.Epoch = true, TSTaking, 3, true, true, cSiteA, cpPromoting, 3
		return w
	}
	// 6a: a computer starts under a running controller where VM_START is false
	pre := base()
	pre.A.Ctl = ctlSite // taking(T): SITE_CONTROLLER is false
	post := pre
	post.A.Vm = 1
	if m := xSafety(tb, &pre, &post); !strings.HasPrefix(m, "6a") {
		t.Errorf("6a does not fail on a computer started in taking(T): %q", m)
	}
	// ... and the move is not offered by the model for the amended tables
	moves := xTransitions(tb, pre)
	for _, mv := range moves {
		if strings.Contains(mv.label(), "computer") && mv.to.A.Vm > pre.A.Vm {
			t.Errorf("the model starts a computer where VM_START is false: %s", mv.label())
		}
	}
	// 6a: the start of a computer while an operation holds the lock (shared lock refused)
	pre2 := base()
	pre2.A.S, pre2.A.Phase = TSSite, cpHome
	pre2.A.Ctl = ctlSite
	pre2.RA = XRun{On: true, Op: TOpReceive, Scr: xsReceive, Step: 2}
	post2 := pre2
	post2.A.Vm = 1
	if m := xSafety(tb, &pre2, &post2); !strings.HasPrefix(m, "6a") {
		t.Errorf("6a does not fail on a start while an operation holds the lock: %q", m)
	}
	// ... but where VM_START holds and no operation runs the same start is fine
	pre3 := pre2
	pre3.RA = XRun{}
	post3 := pre3
	post3.A.Vm = 1
	if m := xSafety(tb, &pre3, &post3); m != "" {
		t.Errorf("6a fails on a start where VM_START holds: %q", m)
	}
	// 6b: the steps with a proof, offered a world in which it does not hold
	for _, c := range []struct {
		step  string
		prep  func(h *XH)
		scr   uint8
		step0 string
	}{
		{"k5", func(h *XH) { h.Ctl = ctlSite }, xsTake, "k5"},
		{"k7b", func(h *XH) { h.Vm = 1 }, xsTake, "k7b"},
		{"s5", func(h *XH) { h.Hold = true }, xsSeal, "s5"},
	} {
		w := XStart()
		h := &w.A
		h.Hx, h.S, h.T = true, TSTaking, 3
		c.prep(h)
		sc := tb.Scripts[c.scr]
		w.RA = XRun{On: true, Scr: c.scr, Step: at(sc, c.step), Q: true}
		w2 := w
		_, ran := tb.advanceN(&w2, true, false)
		if ran != "" {
			if m := xStepCheck(tb, &w, &w2, true, c.scr, w.RA.Step, ran, true); !strings.HasPrefix(m, "6b") {
				t.Errorf("step %s ran with its proof false and 6b says %q", c.step, m)
			}
		}
	}
	// 6b by the check's own property on a world: s5 run where the proof is false
	{
		w := XStart()
		w.B.Hold = true
		w2 := w
		w2.B.RO = true
		if m := xStepCheck(tb, &w, &w2, false, xsSeal, at(tb.Scripts[xsSeal], "s5"), "s5", true); !strings.HasPrefix(m, "6b") {
			t.Errorf("6b does not fail on s5 with a holder: %q", m)
		}
		w.B.Hold, w.B.Mt = false, true
		if m := xStepCheck(tb, &w, &w2, false, xsSeal, at(tb.Scripts[xsSeal], "s1"), "s1", true); !strings.HasPrefix(m, "6b") {
			t.Errorf("6b does not fail on a step after the first write with a maintenance unit running: %q", m)
		}
	}
	// 6c: a step after the first write that ran before Q
	{
		w := XStart()
		if m := xStepCheck(tb, &w, &w, false, xsSeal, at(tb.Scripts[xsSeal], "s1"), "s1", false); !strings.HasPrefix(m, "6c") {
			t.Errorf("6c does not fail on a step that ran before Q: %q", m)
		}
	}
	// 6d: a finished state with something running whose expression is false
	for _, c := range []struct {
		name string
		prep func(h *XH)
		pfx  string
	}{
		{"a writer in sealed", func(h *XH) { h.S, h.Wr = TSSealed, true }, "6d: a writer"},
		{"the home controller in released", func(h *XH) { h.S, h.Ctl = TSReleased, ctlHome }, "6d: the home controller"},
		{"the site controller in home", func(h *XH) { h.S, h.Ctl = TSHome, ctlSite }, "6d: the site controller"},
		{"maintenance in received", func(h *XH) { h.S, h.Mt = TSReceived, true }, "6d: a maintenance"},
	} {
		post := XStart()
		c.prep(&post.A)
		post.A.Hx, post.A.Site, post.A.Phase, post.A.Epoch = true, cSiteA, cpPromoting, 3
		post.B.Wr, post.B.Ctl, post.B.Mt = false, ctlNone, false
		pre := post // already running: no start edge, only the state
		if m := xSafety(tb, &pre, &post); !strings.HasPrefix(m, c.pfx) {
			t.Errorf("6d does not fail on %s: %q", c.name, m)
		}
	}
}

func TestMutantsOfRevision3AreFound(t *testing.T) {
	type mut struct {
		name   string
		build  func(*XTables)
		want   string
		writes int
		vm     int
	}
	for _, m := range []mut{
		{"the site controller has no condition", func(t *XTables) { t.SiteCtl = func(*XW, bool) bool { return true } }, "site controller", 0, 0},
		{"the maintenance units have no condition", func(t *XTables) { t.Maint = func(*XW, bool) bool { return true } }, "maintenance", 0, 0},
		{"decline does not remove the writable state", func(t *XTables) {
			override(t.Scripts[xsDecline], "n2", func(s *XStep) { s.Must = nil; s.Eff = nil })
		}, "orphan", 0, 0},
		{"no first handoff file", func(t *XTables) { t.ModuleFile = false }, "cannot retry", 0, 0},
		{"seal does not unmount the state", func(t *XTables) {
			override(t.Scripts[xsSeal], "s4", func(s *XStep) { s.Eff = nil; s.Post = nil })
			override(t.Scripts[xsSeal], "s5", func(s *XStep) { s.Post = nil; s.Must = nil })
			override(t.Scripts[xsSeal], "s7", func(s *XStep) {
				s.Must = func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return h.Fx[h.Fid] && h.RO }
			})
		}, "lost", 1, 0},
		{"no step Q", func(t *XTables) {
			for k, sc := range t.Scripts {
				if i := qIndex(sc); i >= 0 {
					override(sc, "Q", func(s *XStep) { s.Eff = nil; s.Post = nil })
					t.Scripts[k] = sc
				}
			}
		}, "6b", 0, 0},
		{"a controller starts a computer with no VM_START", func(t *XTables) { t.VmStart = func(*XW, bool) bool { return true } }, "6a", 0, 1},
		{"take does not write taking(T) before it stops the controller", func(t *XTables) {
			override(t.Scripts[xsTake], "k2w", func(s *XStep) { s.Eff = nil })
			override(t.Scripts[xsTake], "k5", func(s *XStep) { s.Must = nil })
		}, "computer", 0, 1},
	} {
		tb := Rev3()
		m.build(tb)
		tb.Name = "revision 3 without: " + m.name
		tb.MaxSeals, tb.MaxWrites, tb.MaxVm, tb.OwnerDeletes = 1, m.writes, m.vm, false
		res := xCheck(tb, 30_000_000)
		found := res.NoRetry > 0 && m.want == "cannot retry"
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
