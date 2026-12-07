package homeswitch

// The extended model of station H0: revision 3 of the structural assessment,
// appendix A, by transcription (A.2 the transitions, A.3 the steps, A.4 what
// boots and mounts and runs after a reboot, A.5 the unit conditions), over a
// world that also holds what the reviews found missing from the first one:
//
//   - the objects an operation creates (a final on node B; on node A the
//     received copy, the writable state, the private server's run directory)
//     and whether the handoff file names each, so that an inverse removes only
//     what it can identify and an unnamed object at a place blocks creation;
//   - the mount of the state's place, the read-only flag, the boot profile and
//     the running system, and what a reboot mounts and starts;
//   - the three kinds of actor the unit conditions govern (writers of the
//     state, the controller in its site or home role, the maintenance units)
//     and a virtual-machine count that only a running site or home controller
//     can raise;
//   - a handoff file that does not exist yet (a fresh host).
//
// An operation is a script of steps (A.3); each step is its own transition and
// a kill, or a reboot, may follow any of them. Nothing here does I/O.

// Bounds, in addition to those of tables.go: virtual machines 0..1.
const xMaxVm = 1

// System: which of the two systems is booted or running.
const (
	sysSite int8 = iota
	sysHome
	sysNew // window 1: the home system built for the subvolume layout (sysHome is then the one built for the old directories)
)

// Layout of the state (window 1): the handoff file's layout field.
const (
	layNone int8 = iota // the model without window 1: one layout, nothing to say
	layDirs
	laySubvol
)

// Controller role running.
const (
	ctlNone int8 = iota
	ctlSite
	ctlHome
)

// XH is one host in the extended model. The two hosts have the same fields and
// the same operations: appendix A keys its rows by the handoff state alone.
type XH struct {
	// the handoff file
	Hx                               bool // the file exists and is readable
	S                                TS
	T                                int8
	Fid                              int8 // H.final_id, and for node A the final the sealed record named
	Fset                             bool // H.F: the final's uuid is recorded (node B)
	Rset                             bool // H.R recorded (node A)
	Wnamed, Wset, PGnamed, Clo, Cur0 bool
	Auth                             uint8 // node B: what authorised the restore (1 sealing or sealed, 2 released with declined)

	// the host
	Cur, Prof int8
	Mnt, RO   bool
	Site      int8 // the claim inside the state (node A: inside W)
	Phase     int8
	Epoch     int8
	Mk        int8 // revision 2 only: whom the move's marker inside the state names
	Left      int8
	Ctr, Gen  int8

	// node B: finals; node A: received copies, the writable state, the private server
	Fx   [TMaxFin + 1]bool
	FCtr [TMaxFin + 1]int8
	FGen [TMaxFin + 1]int8
	Rx   [TMaxFin + 1]bool
	RCtr [TMaxFin + 1]int8
	Wex  bool // the state subvolume exists (node B's own at the start; a writable snapshot of a received copy later)
	Wsrc int8 // the final it was made from (0: the host's own original)
	PG   bool
	// window 1 (+w1): layout, the state subvolume W and its newest write, the two snapshots, the overmounts
	Lay          int8
	WW           bool // the subvolume at w_path exists
	WCtr         int8 // the newest write W holds (Ctr is the old directories')
	S0c          int8 // the newest write the old directories held when S0 was taken
	S0x, S1x, Ov bool
	Stuck        bool // a dependent of the gate is slow: the next stop's proof sees it still activating at the deadline
	Hold         bool // a process that is no dependent of the gate holds a descriptor open for writing under the mounted state
	Swt          bool // H.switched (step-down d1c)
	Act          bool // H.activated (take k7c)
	Hme          bool // home, read from the running database, is this host
	Decl         int8 // ghost: the highest token this host declined

	// actors
	Wr  bool // writers of the state run
	Ctl int8
	Mt  bool
	Vm  int8
}

// XRun is the operation running on a host between two of its steps.
type XRun struct {
	On    bool
	Op    TOp
	Scr   uint8
	Step  uint8
	T, F  int8
	Rec   TRec
	Wrote bool
	Q     bool  // step Q has run in this run
	Jmp   uint8 // after step Q, continue at this step (a rerun begins with Q)
}

// XW is the extended world.
type XW struct {
	B, A   XH
	NF     int8
	Seals  int8
	Writes int8
	Acked  int8
	Bag    [3]uint64
	RB, RA XRun
}

func (w *XW) host(isA bool) *XH {
	if isA {
		return &w.A
	}
	return &w.B
}
func (w *XW) run(isA bool) *XRun {
	if isA {
		return &w.RA
	}
	return &w.RB
}
func (w *XW) other(isA bool) *XH { return w.host(!isA) }

// ctr is the newest write in the place the running writers serve from: with
// window 1 the old directories or W, by the layout of the closure that runs.
func (h *XH) ctr() int8 {
	if h.Lay != layNone && h.Cur == sysNew {
		return h.WCtr
	}
	return h.Ctr
}

// clientWrite is one acknowledged write: by a writer, into the place it serves
// from (toOld: by a process that holds a descriptor under an old tree).
func (w *XW) clientWrite(isA, toOld bool) {
	h := w.host(isA)
	if h.Lay == layNone {
		h.Ctr++
		h.Gen++
		w.Acked = h.Ctr
		w.Writes++
		return
	}
	w.Writes++
	h.Gen++
	id := w.Writes
	if toOld || h.Cur != sysNew {
		h.Ctr = id
	} else {
		h.WCtr = id
	}
	w.Acked = id
}

// meSite is the name a host writes in a claim.
func meSite(isA bool) int8 {
	if isA {
		return cSiteA
	}
	return cSiteB
}
func (w *XW) emit(r TRec) {
	i := r.idx()
	w.Bag[i/64] |= 1 << (i % 64)
}
func (w *XW) Bagged() []TRec {
	var out []TRec
	for k := RKSealed; k <= RKHome; k++ {
		for t := 0; t <= TMaxTok; t++ {
			for f := 0; f <= TMaxFin; f++ {
				r := TRec{K: k, T: int8(t), F: int8(f)}
				if w.Bag[r.idx()/64]>>(r.idx()%64)&1 == 1 {
					out = append(out, r)
				}
			}
		}
	}
	return out
}

// XStart is the state before the switch: node B home(1) serving, node A a
// fresh host with no handoff file yet and nothing at the state's place.
func XStart() XW {
	return XW{
		B: XH{Hx: true, S: TSHome, T: 1, Cur: sysHome, Prof: sysHome, Wex: true, Mnt: true, Site: cSiteB, Phase: cpHome, Epoch: 1, Mk: cSiteB, Wr: true, Ctl: ctlHome},
		A: XH{Cur: sysSite, Prof: sysSite},
	}
}

// ---------------------------------------------------------------------------
// A.1 facts and A.5 unit conditions, with the names of the document. These
// five functions are the specification the properties are checked against,
// whatever table set is under test.

func xClaim(w *XW, isA bool) (site, phase, epoch int8, ok bool) {
	h := w.host(isA)
	if !h.Wex || (h.Lay != layNone && !h.WW) {
		return 0, 0, 0, false
	}
	return h.Site, h.Phase, h.Epoch, true
}

func a5Base(w *XW, isA bool) bool {
	h := w.host(isA)
	me := meSite(isA)
	site, _, epoch, ok := xClaim(w, isA)
	return h.Hx && h.Mnt && !h.RO && ok && site == me && (h.Left == 0 || h.Left < epoch)
}

func a5Role(w *XW, isA bool) bool {
	h := w.host(isA)
	_, phase, epoch, ok := xClaim(w, isA)
	if !ok {
		return false
	}
	switch {
	case h.S == TSHome && epoch == h.T && phase == cpHome:
		return true
	case h.S == TSRestoring && epoch == h.T+1 && phase == cpHome:
		return true
	case h.S == TSCommitted && epoch == h.T && (phase == cpPromoting || phase == cpHome):
		return true
	}
	return false
}

func a5Gate(w *XW, isA bool) bool {
	if w.host(isA).Lay != layNone {
		return a8Gate(w, isA)
	}
	return a5Base(w, isA) && a5Role(w, isA)
}
func a5FenceCtl(w *XW, isA bool) bool {
	if h := w.host(isA); h.Lay != layNone {
		_, phase, _, _ := xClaim(w, isA)
		return a8Gate(w, isA) && (h.Cur == sysHome || phase == cpHome)
	}
	_, phase, _, _ := xClaim(w, isA)
	return a5Gate(w, isA) && phase == cpHome
}
func a5SiteCtl(w *XW, isA bool) bool {
	h := w.host(isA)
	if !h.Hx {
		return false
	}
	switch h.S {
	case TSSite, TSReceiving, TSClearing, TSReceived, TSUntaking, TSDeclining, TSDeclined, TSSteppingDown:
		return true
	}
	return false // taking, committed, mending, home, and every state of the sealing host
}

// a5VmStart is VM_START: the running controller's own condition, evaluated
// holding the operation lock shared before every start of a computer.
func a5VmStart(w *XW, isA bool) bool {
	h := w.host(isA)
	return (h.Ctl == ctlSite && a5SiteCtl(w, isA)) || (h.Ctl == ctlHome && a5FenceCtl(w, isA))
}

func a5Maint(w *XW, isA bool) bool {
	h := w.host(isA)
	return h.Hx && (h.S == TSHome || h.S == TSSite || h.S == TSDeclined)
}

// ---------------------------------------------------------------------------
// The tables and the engine.

// XStep is one row of A.3.
type XStep struct {
	Name string
	Must func(w *XW, isA bool, r *XRun) bool // before the step: false ends the run (exit 3 before the first durable write, 4 after)
	Eff  func(w *XW, isA bool, r *XRun)
	Post func(w *XW, isA bool, r *XRun) bool // after the effect (A.3's "after the effect"): false ends the run, the effect stays
	Fail func(w *XW, isA bool, r *XRun)      // what a refusing step undoes before it exits
	Wr   bool                                // the step is a durable write
}

// XRow is one row of A.2.
type XRow struct {
	Only    int8 // 0: either host; 1: node B only; 2: node A only (the earlier revisions' chains)
	S       TS
	Op      TOp
	Rec     TRK // the input record's kind; RKNone: none
	Guard   func(w *XW, h *XH, rec TRec) bool
	Scr     uint8
	Start   uint8
	Mint    bool
	Reprint bool
	Note    string
}

// XTables is a table set: the rows, the scripts, and the unit conditions the
// hosts of that revision enforce.
type XTables struct {
	Name     string
	Rows     []XRow
	Scripts  map[uint8][]XStep
	Gate     func(w *XW, isA bool) bool
	FenceCtl func(w *XW, isA bool) bool
	SiteCtl  func(w *XW, isA bool) bool
	Maint    func(w *XW, isA bool) bool
	// ModuleFile: the host module writes a fresh host's first handoff file
	// (A.2 of the contract; revision 2 had no such writer)
	ModuleFile bool
	// VmStart: whether a running controller may start a computer now (nil: whenever one runs)
	VmStart func(w *XW, isA bool) bool
	// LegacyP6 checks the first wording of property 6 as well (the earlier fixtures)
	LegacyP6 bool
	// W1: window 1 (+w1): node B alone, the move-state and unmove operations, the layout field, the boot menu
	W1 bool
	// GateUnmoving: the old closure's gate is true in unmoving(e) (window 1 before +w1b; a regression set)
	GateUnmoving bool
	Init         func() XW // the first world (nil: XStart)
	// OwnerDeletes: the owner deletes a host's old state when it is idle (the return switch needs it)
	OwnerDeletes bool
	Prog         []InProgress
	MaxSeals     int
	MaxVm        int // computers a controller may start, per host
	MaxWrites    int
}

// scripts of revision 3
const (
	xsSeal uint8 = iota + 1
	xsRestore
	xsRelease
	xsStepDown
	xsReceive
	xsDecline
	xsTake
	xsReprint
	xsUntake
)

func (t *XTables) startUnits(w *XW, isA bool) {
	h := w.host(isA)
	if h.Cur == sysHome || h.Cur == sysNew {
		if h.Lay == layNone && h.Wex || h.Lay != layNone && h.Cur == sysNew && h.WW {
			h.Mnt = true // a writer's start pulls the gate, and the gate pulls the mount, before it refuses
		}
		if !h.Wr && t.Gate(w, isA) {
			h.Wr = true
		}
		if h.Ctl == ctlNone && t.FenceCtl(w, isA) {
			h.Ctl = ctlHome
		}
	} else if h.Ctl == ctlNone && t.SiteCtl(w, isA) {
		h.Ctl = ctlSite
	}
	if !h.Mt && t.Maint(w, isA) {
		h.Mt = true
	}
}

// Boot is A.4: the running operation is gone, every actor is down, the host
// runs what its boot profile names, the state is mounted where that system
// mounts it, and the units start as their conditions let them.
func (t *XTables) Boot(w *XW, isA bool) {
	*w.run(isA) = XRun{}
	h := w.host(isA)
	h.Wr, h.Ctl, h.Mt, h.Vm, h.Hold, h.Ov, h.Stuck = false, ctlNone, false, 0, false, false, false
	h.Cur = h.Prof
	h.Mnt = false
	t.startUnits(w, isA)
}

func (t *XTables) accept(w *XW, isA bool, op TOp, rec TRec) []XRow {
	h := w.host(isA)
	if !h.Hx {
		return nil
	}
	var out []XRow
	for _, r := range t.Rows {
		if (r.Only == 1 && isA) || (r.Only == 2 && !isA) || r.S != h.S || r.Op != op {
			continue
		}
		if r.Rec != rec.K {
			continue
		}
		if r.Guard != nil && !r.Guard(w, h, rec) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// begin starts an accepted row. It reports whether the first step passed its
// check (a step that refuses at the start is exit 3: not a transition).
func (t *XTables) begin(w *XW, isA bool, row XRow, rec TRec) bool {
	ok, _ := t.beginN(w, isA, row, rec)
	return ok
}

// beginN is begin, and also names the step it executed.
func (t *XTables) beginN(w *XW, isA bool, row XRow, rec TRec) (bool, string) {
	h := w.host(isA)
	r := w.run(isA)
	*r = XRun{On: true, Op: row.Op, Scr: row.Scr, Step: row.Start, T: h.T, F: h.Fid, Rec: rec}
	if rec.K != RKNone {
		r.T, r.F = rec.T, rec.F
	}
	if row.Mint {
		r.T = h.T + 1
		w.Seals++
	}
	if row.Reprint {
		r.Rec = TRec{K: xReprintKind[h.S], T: h.T, F: h.Fid}
		if r.Rec.K != RKNone {
			w.emit(r.Rec)
		}
		*r = XRun{}
		return true, "reprint"
	}
	if q := qIndex(t.Scripts[row.Scr]); q >= 0 && row.Start > 0 {
		r.Jmp, r.Step = row.Start, uint8(q) // a rerun begins with step Q
	}
	return t.advanceN(w, isA, true)
}

var xReprintKind = [20]TRK{TSSealed: RKSealed, TSReleased: RKReleased, TSReceived: RKReceived, TSDeclined: RKDeclined, TSHome: RKHome}

// qIndex is the place of step Q in a script, or -1.
func qIndex(sc []XStep) int {
	for i := range sc {
		if sc[i].Name == "Q" {
			return i
		}
	}
	return -1
}

// advance executes the next step of the run. ok is false when the step's
// check refused before it did anything.
func (t *XTables) advance(w *XW, isA bool, first bool) bool {
	ok, _ := t.advanceN(w, isA, first)
	return ok
}

// advanceN is advance, and also names the step it executed ("" if its check refused).
func (t *XTables) advanceN(w *XW, isA bool, first bool) (bool, string) {
	r := w.run(isA)
	sc := t.Scripts[r.Scr]
	st := sc[r.Step]
	if st.Must != nil && !st.Must(w, isA, r) {
		if st.Fail != nil {
			st.Fail(w, isA, r)
		}
		*r = XRun{}
		return !first, ""
	}
	if st.Eff != nil {
		st.Eff(w, isA, r)
	}
	if st.Wr {
		r.Wrote = true
	}
	if st.Name == "Q" {
		r.Q = true
	}
	if st.Post != nil && !st.Post(w, isA, r) {
		*r = XRun{}
		return true, st.Name
	}
	if st.Name == "Q" && r.Jmp > 0 {
		r.Step, r.Jmp = r.Jmp, 0
	} else {
		r.Step++
	}
	if int(r.Step) >= len(sc) {
		*r = XRun{}
	}
	return true, st.Name
}

// ---------------------------------------------------------------------------
// Revision 3, amended (appendix A of commit e4d923a93), transcribed.

// XCurrent is the table set whose scripts are running; the scripts start the
// units their own revision's conditions allow. The checker runs one table set
// at a time and no test runs in parallel with it.
var XCurrent *XTables

func sameTF(w *XW, h *XH, r TRec) bool { return r.T == h.T && r.F == h.Fid }

// at finds a step by name.
func at(sc []XStep, name string) uint8 {
	for i := range sc {
		if sc[i].Name == name {
			return uint8(i)
		}
	}
	panic("no step " + name)
}

func clearNames(h *XH) {
	h.Wnamed, h.Wset, h.Rset, h.PGnamed, h.Clo, h.Cur0, h.Fset = false, false, false, false, false, false, false
}

func startHomeUnits(t *XTables, w *XW, isA bool) {
	h := w.host(isA)
	if h.Cur == sysHome {
		if t.Gate(w, isA) {
			h.Wr = true
		}
		if t.FenceCtl(w, isA) {
			h.Ctl = ctlHome
		}
	}
}

// ---------------------------------------------------------------------------
// Revision 3, restated (appendix A of commit 62f20e236): step Q, k7d, the proofs
// of A.7, VM_START.

// qStep is step Q: stop every maintenance unit and a running balance; the proof
// is that none is active.
func qStep() XStep {
	return XStep{Name: "Q", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Mt = false },
		Post: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Mt }}
}

// withQ puts step Q right after the named step (the operation's first durable write).
func withQ(sc []XStep, after string) []XStep {
	i := int(at(sc, after)) + 1
	out := append([]XStep(nil), sc[:i]...)
	out = append(out, qStep())
	return append(out, sc[i:]...)
}

// k7b: the design (commit 7dea440cd) decides that it checks nothing after itself,
// whether it ran or was skipped; only k7d, on every run, checks the gate and
// PostgreSQL. Rev3 is that; Rev3Lit (tablesx_prev.go) is the literal reading of
// the earlier text, a regression set in which the wedge after k10c remains.

func sealScriptR() []XStep {
	sc := prevSealScript()
	override(sc, "s0", func(s *XStep) {
		s.Must = func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.Hx && h.S == TSHome && h.Phase == cpHome && h.Site == meSite(isA) && h.Epoch == h.T && (h.Left == 0 || h.Left < h.T) &&
				h.Mnt && !h.Hold && h.Lay != layDirs // M, RW, the holder scan finds nothing: an early refusal; a running balance is Q's; a host with a state refuses in the old layout (+w1)
		}
	})
	override(sc, "s2", func(s *XStep) { // stop the gate: k10b's sense of "stopped"
		s.Eff = func(w *XW, isA bool, r *XRun) { stopGate(w, isA) }
		s.Post = stoppedProof
	})
	override(sc, "s5", func(s *XStep) {
		s.Must = func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return !h.Wr && !h.Mnt && !h.Hold } // the proof before the flag: s2's check, s4's unmount
	})
	return withQ(sc, "s0")
}

func restoreScriptR() []XStep  { return withQ(prevRestoreScript(), "r0") }
func releaseScriptR() []XStep  { return withQ(prevReleaseScript(), "l0") }
func stepDownScriptR() []XStep { return withQ(prevStepDownScript(), "d0") }
func receiveScriptR() []XStep  { return withQ(prevReceiveScript(), "v0") }
func declineScriptR() []XStep  { return withQ(prevDeclineScript(), "n0") }
func untakeScriptR() []XStep   { return withQ(prevUntakeScript(), "u0") }

func takeScriptR(literal bool) []XStep {
	sc := withQ(prevTakeScript(), "k2w") // first: the jumps below are computed on the final indices
	override(sc, "k5", func(s *XStep) {  // the commit: k3's ctl=inactive and k4's scan, no start since k2w
		s.Must = func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.S == TSTaking && h.Ctl == ctlNone && h.Vm == 0
		}
	})
	override(sc, "k7b", func(s *XStep) {
		old := s.Eff
		s.Must = func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return h.Vm == 0 && h.Ctl != ctlSite } // k6's stop and scan
		s.Eff = old
		if !literal {
			s.Post = nil // k7b checks nothing after itself, run or skipped
		}
	})
	override(sc, "k10b", func(s *XStep) { // stop the gate; the proof (k10b's sense of "stopped"); then the private server's adoption
		s.Eff = func(w *XW, isA bool, r *XRun) {
			stopGate(w, isA)
			if h := w.host(isA); !h.Wr {
				h.Hme = true
			}
		}
		s.Post = stoppedProof
	})
	// k7d: ensure the gate, never skipped
	k7d := XStep{Name: "k7d", Eff: func(w *XW, isA bool, r *XRun) { startHomeUnits(XCurrent, w, isA) }, Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Wr }}
	i := int(at(sc, "k7c")) + 1
	sc = append(sc[:i], append([]XStep{k7d}, sc[i:]...)...)
	k7dIdx := at(sc, "k7d")
	override(sc, "k10d", func(s *XStep) {
		s.Eff = nil
		s.Post = func(w *XW, isA bool, r *XRun) bool { r.Step = k7dIdx - 1; return true }
	})
	// the jumps of k10 were computed on the old indices: recompute
	k11, k10a := at(sc, "k11"), at(sc, "k10a")
	override(sc, "k10", func(s *XStep) {
		s.Eff = func(w *XW, isA bool, r *XRun) {
			if w.host(isA).Hme {
				r.Step = k11 - 1
			} else {
				r.Step = k10a - 1
			}
		}
	})
	override(sc, "k14", func(s *XStep) {
		old := s.Eff
		s.Eff = func(w *XW, isA bool, r *XRun) { old(w, isA, r); h := w.host(isA); clearNames(h); h.Act = false }
	})
	return sc
}

// Rev3 is appendix A, restated at commit 7dea440cd, row by row.
func Rev3() *XTables {
	t := &XTables{Name: "revision 3, restated at 7dea440cd", Gate: a5Gate, FenceCtl: a5FenceCtl, SiteCtl: a5SiteCtl, Maint: a5Maint, ModuleFile: true, OwnerDeletes: true, MaxSeals: TMaxSeals, MaxWrites: 1, MaxVm: xMaxVm}
	t.VmStart = func(w *XW, isA bool) bool { return !w.run(isA).On && a5VmStart(w, isA) } // the lock, shared, and VM_START
	t.Scripts = map[uint8][]XStep{xsSeal: sealScriptR(), xsRestore: restoreScriptR(), xsRelease: releaseScriptR(), xsStepDown: stepDownScriptR(),
		xsReceive: receiveScriptR(), xsDecline: declineScriptR(), xsTake: takeScriptR(false), xsUntake: untakeScriptR()}
	t.Rows = rev3Rows(t)
	t.Prog = rev3Prog()
	return t
}

// rev3Rows are A.2's rows, each with the step it runs from (found by name in
// the table set's own scripts).
func rev3Rows(t *XTables) []XRow {
	tk := t.Scripts[xsTake]
	sealOK := func(w *XW, h *XH, r TRec) bool { return int(h.T)+1 <= TMaxTok && int(w.Seals) < t.MaxSeals }
	_ = sealOK
	return []XRow{
		{S: TSHome, Op: TOpSeal, Rec: RKNone, Scr: xsSeal, Mint: true, Guard: sealOK}, // any host in home(t): also the return switch
		{S: TSSealing, Op: TOpRestore, Rec: RKNone, Scr: xsRestore},
		{S: TSSealed, Op: TOpSeal, Rec: RKNone, Reprint: true},
		{S: TSSealed, Op: TOpRelease, Rec: RKReceived, Scr: xsRelease, Guard: sameTF},
		{S: TSSealed, Op: TOpRestore, Rec: RKNone, Scr: xsRestore},
		{S: TSReleasing, Op: TOpRelease, Rec: RKNone, Scr: xsRelease, Start: at(t.Scripts[xsRelease], "l1")},
		{S: TSReleased, Op: TOpRelease, Rec: RKNone, Reprint: true},
		{S: TSReleased, Op: TOpRestore, Rec: RKDeclined, Scr: xsRestore, Guard: sameTF},
		{S: TSReleased, Op: TOpStepDown, Rec: RKHome, Scr: xsStepDown, Guard: sameTF},
		{S: TSRestoring, Op: TOpRestore, Rec: RKNone, Scr: xsRestore, Start: at(t.Scripts[xsRestore], "r1")},
		{S: TSSteppingDown, Op: TOpStepDown, Rec: RKNone, Scr: xsStepDown, Start: at(t.Scripts[xsStepDown], "d1a")}, // d1a
		// site(T) step-down: noop, exit 0: no transition
		{S: TSSite, Op: TOpReceive, Rec: RKSealed, Scr: xsReceive, Guard: func(w *XW, h *XH, r TRec) bool { return r.T >= h.T }}, // either host
		{S: TSReceiving, Op: TOpDecline, Rec: RKNone, Scr: xsDecline},
		{S: TSClearing, Op: TOpDecline, Rec: RKNone, Scr: xsDecline, Start: at(t.Scripts[xsDecline], "n1")},
		{S: TSReceived, Op: TOpReceive, Rec: RKSealed, Reprint: true, Guard: sameTF},
		{S: TSReceived, Op: TOpTake, Rec: RKReleased, Scr: xsTake, Guard: sameTF},
		{S: TSTaking, Op: TOpDecline, Rec: RKNone, Scr: xsUntake},
		{S: TSUntaking, Op: TOpDecline, Rec: RKNone, Scr: xsUntake, Start: at(t.Scripts[xsUntake], "u1")},
		{S: TSMending, Op: TOpTake, Rec: RKNone, Scr: xsTake, Start: at(tk, "k10b")},
		{S: TSReceived, Op: TOpDecline, Rec: RKNone, Scr: xsDecline},
		{S: TSDeclining, Op: TOpDecline, Rec: RKNone, Scr: xsDecline, Start: at(t.Scripts[xsDecline], "n1")},
		{S: TSDeclined, Op: TOpReceive, Rec: RKSealed, Scr: xsReceive, Guard: func(w *XW, h *XH, r TRec) bool { return r.T > h.T }},
		{S: TSDeclined, Op: TOpDecline, Rec: RKNone, Reprint: true},
		{S: TSCommitted, Op: TOpTake, Rec: RKNone, Scr: xsTake, Start: at(tk, "k6")},
		{S: TSHome, Op: TOpTake, Rec: RKNone, Reprint: true},
	}
}

func rev3Prog() []InProgress {
	return []InProgress{

		{TSSealing, TOpSeal, TOpRestore}, {TSReleasing, TOpRelease, TOpNone}, {TSRestoring, TOpRestore, TOpNone},
		{TSSteppingDown, TOpStepDown, TOpNone}, {TSReceiving, TOpReceive, TOpDecline}, {TSClearing, TOpDecline, TOpNone},
		{TSDeclining, TOpDecline, TOpNone}, {TSTaking, TOpTake, TOpDecline}, {TSUntaking, TOpDecline, TOpNone},
		{TSCommitted, TOpTake, TOpNone}, {TSMending, TOpTake, TOpNone},
	}
}

func override(sc []XStep, name string, f func(*XStep)) {
	for i := range sc {
		if sc[i].Name == name {
			f(&sc[i])
			return
		}
	}
	panic("no step " + name)
}
