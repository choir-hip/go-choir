package homeswitch

// Window 1 (+w1) of the structural assessment: appendix A.8, transcribed. The
// state move is a host operation on node B alone, move-state with its inverse
// unmove, over the handoff file's states moving(e), unmoving(e) and relaid(e)
// and its layout field. A system closure carries the layout it was built for
// (sysHome: the old directories, sysNew: the subvolume), and a closure whose
// layout differs from the file's has a false gate.
//
// What the world holds for it (XH): Lay, WW (the subvolume at w_path), Ctr (the
// newest write the old directories hold) and WCtr (W's), S0c (the newest write
// the old directories held when S0 was taken), S0x and S1x (the snapshots), Ov
// (the overmounts of the old trees), Hold (a process that holds a descriptor
// under an old tree: it can only come into being while no overmount stands),
// PG (shipping's private server on W). Measured host facts assumed, as the
// coordinator gave them (4.8): the snapshot difference names descriptor writes,
// mapped writes, deletes and renames, so diff0 is "no write to an old tree since
// S0"; an unmount fails with any holder.

// Scripts of A.8.
const (
	xsMove uint8 = iota + 20
	xsUnmove
)

// a8Gate is the gate of the running closure, A.8's conditions.
func a8Gate(w *XW, isA bool) bool {
	h := w.host(isA)
	if !h.Hx {
		return false
	}
	switch h.Cur {
	case sysHome: // built for the old directories
		return h.Lay == layDirs && (h.S == TSHome || (h.S == TSUnmoving && XCurrent != nil && XCurrent.GateUnmoving)) // +w1b: false in unmoving
	case sysNew: // built for the subvolume: A.5's GATE, with relaid in ROLE, and the layout
		if h.Lay != laySubvol || !a5Base(w, isA) {
			return false
		}
		_, phase, epoch, _ := xClaim(w, isA)
		return a5Role(w, isA) || (h.S == TSRelaid && epoch == h.T && phase == cpHome)
	}
	return false
}

// stopGate is `systemctl stop` of the gate and the proof that follows it, "stopped" in
// k10b's sense: the stop returned, then every dependent is inactive or failed with no queued
// job and an empty control group by the stop timeout. A dependent still activating then
// (h.Stuck) is not stopped: the proof fails, the run ends with exit 4 and nothing later runs.
func stopGate(w *XW, isA bool) {
	h := w.host(isA)
	if h.Stuck {
		h.Stuck = false // it is stopped in the end, but not by the deadline
		return
	}
	h.Wr, h.Ctl = false, ctlNone
}

func stoppedProof(w *XW, isA bool, r *XRun) bool {
	return !w.host(isA).Wr && w.host(isA).Ctl == ctlNone
}

func moveScript() []XStep {
	P := func(f func(h *XH)) func(w *XW, isA bool, r *XRun) {
		return func(w *XW, isA bool, r *XRun) { f(w.host(isA)) }
	}
	M := func(f func(h *XH) bool) func(w *XW, isA bool, r *XRun) bool {
		return func(w *XW, isA bool, r *XRun) bool { return f(w.host(isA)) }
	}
	sc := []XStep{
		{Name: "m0", Wr: true, // H := moving(e) {the names}
			Must: M(func(h *XH) bool {
				return h.S == TSHome && h.Lay == layDirs && h.Cur == sysHome && !h.WW && !h.Mnt && !h.S0x && !h.S1x
			}),
			Eff: P(func(h *XH) { h.S = TSMoving; h.Act = false })},
		{Name: "m1", Eff: func(w *XW, isA bool, r *XRun) { stopGate(w, isA) }, Post: stoppedProof},              // stop the gate; the proof
		{Name: "m2", Eff: P(func(h *XH) { h.Ov = true }), Post: M(func(h *XH) bool { return h.Ov && !h.Hold })}, // overmount; mountinfo; hold0
		{Name: "m3", Wr: true, Must: M(func(h *XH) bool { return h.Ov && !h.Hold && !h.Wr }), // S0 after: the read-only snapshot
			Eff: P(func(h *XH) { h.S0x, h.S0c = true, h.Ctr })},
		{Name: "m4", Wr: true, Eff: P(func(h *XH) { h.WW, h.WCtr = true, 0 })}, // create the subvolume at w_path; H.W after
		{Name: "m5", Eff: P(func(h *XH) { h.WCtr = h.S0c })},                   // reflink copy of every tree from S0 into W
		{Name: "m6"}, // verify W against S0
		{Name: "m7"}, // the key files into W
		{Name: "m8", Eff: P(func(h *XH) { h.Site, h.Phase, h.Epoch = cSiteB, cpHome, h.T })}, // the claim (me, e, home) in W
		{Name: "m9a", Eff: P(func(h *XH) { h.PG, h.PGnamed = true, true })},                  // private PostgreSQL on W ...
		{Name: "m9b", Eff: P(func(h *XH) { h.PG = false })},                                  // ... clean stop; the run directory gone
		{Name: "m10", Wr: true, Eff: P(func(h *XH) { h.S1x = true }), // S1 after; diff0, ov and hold0 again
			Post: M(func(h *XH) bool { return h.Ctr == h.S0c && h.Ov && !h.Hold })},
		{Name: "m11", Wr: true, // the commit
			Must: M(func(h *XH) bool { return h.Ctr == h.S0c && h.Ov && !h.Hold && !h.PG && h.S0x && h.S1x }),
			Eff:  P(func(h *XH) { h.S, h.Lay = TSRelaid, laySubvol })},
		{Name: "m12a"}, // profile := new_closure
		{Name: "m12b1", Eff: P(func(h *XH) { // the bootloader's entry
			h.Prof = sysNew
		})},
		{Name: "m12b2", Eff: func(w *XW, isA bool, r *XRun) { // then the units; skip only if activated and cur equals it
			h := w.host(isA)
			if !(h.Act && h.Cur == sysNew) {
				h.Cur = sysNew
				XCurrent.startUnits(w, isA)
			}
		}},
		{Name: "m12c", Wr: true, Eff: P(func(h *XH) { h.Act = true })},
		{Name: "m12d", Eff: func(w *XW, isA bool, r *XRun) { XCurrent.startUnits(w, isA) }, // ensure the gate, never skipped
			Post: M(func(h *XH) bool { return h.Cur == sysNew && h.Mnt && h.Wr })},
		{Name: "m13", Must: func(w *XW, isA bool, r *XRun) bool { // the claim, the running home, the controller healthy
			h := w.host(isA)
			s, p, e, ok := xClaim(w, isA)
			return h.Mnt && !h.RO && ok && s == cSiteB && p == cpHome && e == h.T && h.Wr && h.Ctl == ctlHome
		}},
		{Name: "m14a", Eff: P(func(h *XH) { h.Ov, h.S0x, h.S1x = false, false, false })}, // remove the overmounts; delete S0 and S1, before the write
		{Name: "m14b", Wr: true, Eff: P(func(h *XH) { h.S, h.Act = TSHome, false })},     // H := home(e), layout subvol, S := W
	}
	return withQ(sc, "m0")
}

func unmoveScript() []XStep {
	P := func(f func(h *XH)) func(w *XW, isA bool, r *XRun) {
		return func(w *XW, isA bool, r *XRun) { f(w.host(isA)) }
	}
	sc := []XStep{
		{Name: "x0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).S == TSMoving }, Eff: P(func(h *XH) { h.S = TSUnmoving })},
		{Name: "x1", Eff: P(func(h *XH) { h.PG = false })}, // stop the private server if pg_run exists
		{Name: "x2", Must: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).PG }, // W not mounted, no holder of W
			Eff: P(func(h *XH) { h.WW, h.WCtr = false, 0 })},
		{Name: "x3", Eff: P(func(h *XH) { h.S0x, h.S1x = false, false })},
		{Name: "x4", Eff: P(func(h *XH) { h.Ov = false })},
		{Name: "x5", Must: func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return h.Cur == sysHome && h.Prof == sysHome }}, // cur = cur0 and prof = prof0
		{Name: "x6", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Ov }, // the overmounts are gone (x4): then home(e), layout dirs
			Eff: P(func(h *XH) { h.S, h.Lay, h.Act = TSHome, layDirs, false })},
		{Name: "x7", Eff: func(w *XW, isA bool, r *XRun) { XCurrent.startUnits(w, isA) }, // ensure the gate, never skipped
			Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Wr }},
	}
	return withQ(sc, "x0")
}

// w1Rows are A.8's transitions, node B only (everything else refused, exit 3).
func w1Rows(t *XTables) []XRow {
	mv, um := t.Scripts[xsMove], t.Scripts[xsUnmove]
	dirs := func(w *XW, h *XH, r TRec) bool { return h.Lay == layDirs }
	return []XRow{
		{Only: 1, S: TSHome, Op: TOpMove, Scr: xsMove, Guard: dirs},
		{Only: 1, S: TSMoving, Op: TOpUnmove, Scr: xsUnmove},
		{Only: 1, S: TSUnmoving, Op: TOpUnmove, Scr: xsUnmove, Start: at(um, "x1")},
		{Only: 1, S: TSRelaid, Op: TOpMove, Scr: xsMove, Start: at(mv, "m12a")},
		{Only: 1, S: TSHome, Op: TOpUnmove, Scr: xsUnmove, Start: at(um, "x7"), Guard: dirs}, // +w1b: x7 only
	}
}

// XStartW1 is node B in the old layout: home(1), layout dirs, the old directories in use,
// nothing mounted at the state's place; node A has no state.
func XStartW1() XW {
	return XW{
		B: XH{Hx: true, S: TSHome, T: 1, Lay: layDirs, Cur: sysHome, Prof: sysHome, Wex: true, Site: cSiteB, Phase: cpHome, Epoch: 1, Mk: cSiteB, Wr: true, Ctl: ctlHome},
		A: XH{Cur: sysSite, Prof: sysSite},
	}
}

// Rev3W1 is window 1 on node B alone: A.8's two operations and nothing of the switch.
func Rev3W1() *XTables {
	t := &XTables{Name: "window 1 (+w1)", Gate: a5Gate, FenceCtl: a5FenceCtl, SiteCtl: a5SiteCtl, Maint: a5Maint, W1: true, Init: XStartW1,
		MaxWrites: 2, MaxSeals: 0}
	t.Scripts = map[uint8][]XStep{xsMove: moveScript(), xsUnmove: unmoveScript()}
	t.Rows = w1Rows(t)
	t.Prog = []InProgress{{TSMoving, TOpMove, TOpUnmove}, {TSUnmoving, TOpNone, TOpUnmove}, {TSRelaid, TOpMove, TOpUnmove}}
	return t
}

// Rev3WithW1 is the switch's tables and window 1's rows together, for the tests of what is refused
// where the two meet (it is not explored: the product of the two is far larger than either).
func Rev3WithW1() *XTables {
	t := Rev3()
	t.Name = "revision 3 and window 1"
	t.W1 = true
	t.Scripts[xsMove], t.Scripts[xsUnmove] = moveScript(), unmoveScript()
	t.Rows = append(t.Rows, w1Rows(t)...)
	return t
}

// w1Layouts are the layouts the writers could run on: the ones that run now, the ones a start of
// the units would run on, the ones after a reboot.
func w1Layouts(t *XTables, w *XW, isA bool) (set [3]bool) {
	h := w.host(isA)
	if h.Lay == layNone {
		return
	}
	lay := func(sys int8) int8 {
		if sys == sysNew {
			return laySubvol
		}
		return layDirs
	}
	if h.Wr {
		set[lay(h.Cur)] = true
	}
	w2 := *w
	XCurrent = t
	t.startUnits(&w2, isA)
	if w2.host(isA).Wr {
		set[lay(h.Cur)] = true
	}
	w3 := *w
	t.Boot(&w3, isA)
	if w3.host(isA).Wr {
		set[lay(h.Prof)] = true
	}
	return
}
