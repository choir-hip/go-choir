package homeswitch

// Station H0 of docs/design/home-switch-program-structural-assessment-2026-12-07.md:
// the per-host state tables of its section 4.3 as pure data and pure
// functions, and the machinery the model check of 4.7 runs on. Nothing here
// does I/O. One host is a handoff file (a state name and a token), the few
// durable facts the gate and the fence read, and the operations that move it.
// An operation is a script of durable writes ("steps"); a kill leaves the host
// after any step, a reboot drops the running operation and boots what the
// tables say boots.
//
// The older model in model.go and next.go (the switch program's decision
// function) is not touched; it is superseded by this one and is deleted when
// the owner of the plan says so.

import "fmt"

// Bounds of the check, stated in one place; tables_test.go reports the states
// it explored under them.
const (
	TMaxTok   = 5 // tokens 0..5 (node B starts at 1; a seal mints t+1, a restore writes T+1)
	TMaxFin   = 4 // finals 1..4 (revision 2 makes at most one per seal)
	TMaxSeals = 2 // two attempts
	TMaxWrite = 2 // acknowledged client writes, in all
)

// TS is a handoff state name. Node B uses the first group, node A the second;
// site is both hosts' name for "not home".
type TS uint8

const (
	TSNone TS = iota
	TSHome
	TSSealing
	TSSealed
	TSReleasing
	TSReleased
	TSRestoring
	TSSteppingDown
	TSSite
	TSReceiving
	TSReceived
	TSClearing
	TSDeclining
	TSDeclined
	TSTaking    // revision 1's in-progress state of take; in revision 3 the state take writes before it stops the controller
	TSCommitted // node A, after the one write that is the point of no return
	TSUntaking  // revision 3: decline undoing take
	TSMending   // revision 3: take's repair of the sites row, the gate false
	TSMoving    // window 1 (+w1): move-state in progress, before its commit
	TSUnmoving  // window 1: unmove in progress
	TSRelaid    // window 1: move-state past its commit
)

var tsNames = [...]string{"-", "home", "sealing", "sealed", "releasing", "released", "restoring", "stepping-down", "site",
	"receiving", "received", "clearing", "declining", "declined", "taking", "committed", "untaking", "mending", "moving", "unmoving", "relaid"}

func (s TS) String() string { return tsNames[s] }

// TOp is an operation.
type TOp uint8

const (
	TOpNone TOp = iota
	TOpSeal
	TOpRelease
	TOpRestore // revision 1: unseal and reclaim
	TOpStepDown
	TOpReceive
	TOpTake
	TOpDecline
	TOpMove   // window 1: move-state
	TOpUnmove // window 1: unmove
	nTOps
)

var topNames = [...]string{"-", "seal", "release", "restore", "step-down", "receive", "take", "decline", "move-state", "unmove"}

func (o TOp) String() string { return topNames[o] }

// TRK is the kind of a record. A record names its token and the final it
// vouches for; the host it is from and for follow from its kind.
type TRK uint8

const (
	RKNone TRK = iota
	RKSealed
	RKReceived
	RKReleased
	RKDeclined
	RKHome
	RKAny // in a cell: no record needed, any handed in is ignored
)

var rkNames = [...]string{"-", "sealed", "received", "released", "declined", "home", "any"}

func (k TRK) String() string { return rkNames[k] }

// TRec is a record.
type TRec struct {
	K    TRK
	T, F int8
}

func (r TRec) String() string {
	if r.K == RKNone {
		return "no record"
	}
	return fmt.Sprintf("%s(T=%d,F=%d)", r.K, r.T, r.F)
}

func (r TRec) idx() int {
	return (int(r.K)-1)*(TMaxTok+1)*(TMaxFin+1) + int(r.T)*(TMaxFin+1) + int(r.F)
}

// Claim sites and phases, as the claim file inside the state reads.
const (
	cNone int8 = iota
	cSiteB
	cSiteA
)
const (
	cpNone int8 = iota
	cpHome
	cpQuiesced
	cpPromoting
)

// THost is one host: its handoff file and the facts the gate reads.
type THost struct {
	S      TS
	T      int8 // the token in the handoff file; never falls
	F      int8 // the final the host vouches for (node B: its seal's; node A: the received copy's)
	W      bool // writers of the state are running
	RO     bool // node B: the state is read-only
	Site   int8 // the claim: who
	Phase  int8 // the claim: phase
	Epoch  int8 // the claim: epoch
	Left   int8 // node B: the left marker's epoch
	Ctr    int8 // the writes the host's writable state holds
	St     bool // the writable state exists
	Unm    bool // revision 1: node B's state is unmounted
	Prof   bool // node B: the profile is the site system; node A: the profile is the home system
	Gen    int8 // node B: the state's generation
	StF    int8 // node A: the final its writable state was made from
	Rcv    [TMaxFin + 1]bool
	RcvCtr [TMaxFin + 1]int8
}

// TFin is a final on node B.
type TFin struct {
	On       bool
	Ctr, Gen int8
	Tok      int8
}

// TRun is the operation running on a host, between two of its steps.
type TRun struct {
	On     bool
	Op     TOp
	Script uint8
	T, F   int8
	Step   uint8
	Rec    TRec // what a reprint prints
}

// TW is the world: both hosts, node B's finals, every record ever printed,
// and the ghosts the properties need.
type TW struct {
	B, A    THost
	Fin     [TMaxFin + 1]TFin
	NF      int8
	Seals   int8
	Writes  int8
	Acked   int8
	Bag     [3]uint64 // every record ever printed: replayable, never forgotten
	RB, RA  TRun
	MaxDecl int8 // ghost: the highest token node A declined
}

// Start is the state before the switch: node B home(1) and serving, node A a
// site at token 0.
func TStart() TW {
	return TW{
		B: THost{S: TSHome, T: 1, W: true, Site: cSiteB, Phase: cpHome, Epoch: 1, St: true},
		A: THost{S: TSSite},
	}
}

func (w *TW) host(isA bool) *THost {
	if isA {
		return &w.A
	}
	return &w.B
}

func (w *TW) run(isA bool) *TRun {
	if isA {
		return &w.RA
	}
	return &w.RB
}

func (w *TW) emit(r TRec) {
	i := r.idx()
	w.Bag[i/64] |= 1 << (i % 64)
}

// Bagged returns every record ever printed, in a fixed order.
func (w *TW) Bagged() []TRec {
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

// Cell is one answer of a table: in handoff state S, operation Op, given a
// record of kind Rec, if Guard holds (it sees the host's own facts and the
// record, and nothing of the other host but what a pull of a named final
// reads), the operation starts at script step Start. Every cell not listed is
// "refused, exit 3, nothing changed" (the tables are total by construction).
type Cell struct {
	S      TS
	Op     TOp
	Rec    TRK
	Guard  func(w *TW, h *THost, r TRec) bool
	Script uint8
	Start  uint8
	Mint   bool // the operation mints the next token (seal)
	Note   string
}

// InProgress names, for a state, the operation that finishes it and the one
// that undoes it; the check asserts the tables never accept both.
type InProgress struct {
	S           TS
	Rerun, Undo TOp
}

// Tables is a complete set of tables for the two hosts, with the gate and the
// scripts that give the operations their effects. Revision 2 (this file) and
// revision 1 (a fixture in the tests) are two values of it.
type Tables struct {
	Name  string
	B, A  []Cell
	Gate  func(w *TW, isA bool) bool // the gate and fence predicate, read at every start
	Exec  func(t *Tables, w *TW, isA bool, r *TRun) bool
	Steps map[uint8]uint8 // script -> number of steps
	Prog  []InProgress
	// The bounds of the check for these tables.
	MaxSeals, MaxFin, MaxWrites int
	// Opt lets the tests turn one rule off to see the check find it.
	Opt map[string]bool
}

// accept finds the cell that answers (host, op, record) or reports a refusal.
func (t *Tables) accept(w *TW, isA bool, op TOp, rec TRec) (Cell, bool) {
	if cs := t.acceptAll(w, isA, op, rec); len(cs) > 0 {
		return cs[0], true
	}
	return Cell{}, false
}

// acceptAll returns every cell that answers: more than one means the table
// leaves a choice (revision 1's receive does) and the check explores each.
func (t *Tables) acceptAll(w *TW, isA bool, op TOp, rec TRec) []Cell {
	var out []Cell
	cells := t.B
	if isA {
		cells = t.A
	}
	h := w.host(isA)
	for _, c := range cells {
		if c.S != h.S || c.Op != op {
			continue
		}
		switch {
		case c.Rec == RKNone || c.Rec == RKAny:
			if rec.K != RKNone {
				continue
			}
		case c.Rec != rec.K:
			continue
		}
		if c.Guard != nil && !c.Guard(w, h, rec) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// start applies an accepted cell: the run is set and its first step is taken.
func (t *Tables) start(w *TW, isA bool, c Cell, rec TRec) {
	h := w.host(isA)
	r := w.run(isA)
	*r = TRun{On: true, Op: c.Op, Script: c.Script, Step: c.Start, T: rec.T, F: rec.F, Rec: rec}
	if c.Rec == RKAny || c.Rec == RKNone {
		r.T, r.F = h.T, h.F
	}
	if c.Mint {
		r.T = h.T + 1
		w.Seals++
	}
	if c.Script == scReprint {
		r.Rec = TRec{K: reprintKind[h.S], T: h.T, F: h.F}
	}
	t.advance(w, isA)
}

// advance executes the run's next step, and ends the run after the last.
func (t *Tables) advance(w *TW, isA bool) {
	r := w.run(isA)
	done := t.Exec(t, w, isA, r)
	r.Step++
	if done {
		*r = TRun{}
	}
}

// reprintKind is the record a finished state prints again.
var reprintKind = [16]TRK{TSSealed: RKSealed, TSReleased: RKReleased, TSReceived: RKReceived, TSDeclined: RKDeclined, TSHome: RKHome}

// Boot is what a host does when it is rebooted: its running operation is gone,
// its writers are down, and it starts what its system and its gate say.
func (t *Tables) Boot(w *TW, isA bool) {
	*w.run(isA) = TRun{}
	h := w.host(isA)
	h.W = false
	if isA != h.Prof { // node A boots the home system iff its profile says so; node B the site system iff its profile does
		return
	}
	h.W = t.Gate(w, isA)
}

// Admits is the gate for one host now.
func (t *Tables) Admits(w *TW, isA bool) bool { return t.Gate(w, isA) }

// ---------------------------------------------------------------------------
// Revision 2: the tables of section 4.3 and the predicate of 4.4.

// Scripts of revision 2.
const (
	scReprint uint8 = iota + 1
	scSeal
	scRelease
	scRestore
	scStepDown
	scReceive
	scTake
	scDeclineRecv
	scDeclineGot
)

func gate2(w *TW, isA bool) bool {
	h := w.host(isA)
	if h.RO || !h.St {
		return false
	}
	if !isA {
		switch {
		case h.S == TSHome:
		case h.S == TSRestoring && h.Site == cSiteB && h.Phase == cpHome && h.Epoch == h.T+1:
		default:
			return false
		}
		return (h.Site == cSiteB && (h.Phase == cpHome || h.Phase == cpPromoting)) && h.Left < h.Epoch
	}
	switch {
	case h.S == TSCommitted && h.Site == cSiteA && h.Epoch == h.T && (h.Phase == cpPromoting || h.Phase == cpHome):
		return true
	case h.S == TSHome && h.Site == cSiteA && h.Epoch == h.T && h.Phase == cpHome:
		return true
	}
	return false
}

func (w *TW) setClaim(h *THost, site, phase, epoch int8) {
	h.Site, h.Phase, h.Epoch = site, phase, epoch
}

func exec2(t *Tables, w *TW, isA bool, r *TRun) bool {
	b, a := &w.B, &w.A
	switch r.Script {
	case scReprint:
		if r.Rec.K != RKNone {
			w.emit(r.Rec)
		}
		return true
	case scSeal: // node B, T minted by the cell
		switch r.Step {
		case 0:
			b.S, b.T = TSSealing, r.T
		case 1: // claim -> quiesced, at the epoch it held
			b.Phase = cpQuiesced
		case 2: // systemctl stop of the gate: every writer, dependents first
			b.W = false
		case 3:
			b.RO = true
		case 4: // the pinned final, after the flag: the only final of this token
			w.NF++
			f := w.NF
			b.Gen++
			w.Fin[f] = TFin{On: true, Ctr: b.Ctr, Gen: b.Gen, Tok: r.T}
			r.F = f
		case 5:
			b.S, b.F = TSSealed, r.F
			w.emit(TRec{RKSealed, r.T, r.F})
			return true
		}
	case scRelease:
		switch r.Step {
		case 0:
			b.S = TSReleasing
		case 1:
			b.Left = r.T
		case 2:
			b.S = TSReleased
			w.emit(TRec{RKReleased, r.T, b.F})
			return true
		}
	case scRestore:
		switch r.Step {
		case 0:
			b.S = TSRestoring
		case 1:
			b.RO = false
		case 2:
			w.setClaim(b, cSiteB, cpHome, r.T+1)
		case 3:
			b.W = t.Gate(w, false)
		case 4:
			b.S, b.T = TSHome, r.T+1
			return true
		}
	case scStepDown:
		switch r.Step {
		case 0:
			b.S = TSSteppingDown
		case 1:
			b.Prof, b.W = true, false
		case 2:
			b.S = TSSite
			return true
		}
	case scReceive: // node A, the named final F pulled
		switch r.Step {
		case 0:
			a.S, a.T = TSReceiving, r.T
		case 1:
			a.F = r.F
			a.Rcv[r.F], a.RcvCtr[r.F] = true, w.Fin[r.F].Ctr
		case 2:
			a.St, a.Ctr, a.StF = true, a.RcvCtr[r.F], r.F
		case 3:
			w.setClaim(a, cSiteA, cpPromoting, r.T)
		case 4:
			a.S = TSReceived
			w.emit(TRec{RKReceived, r.T, r.F})
			return true
		}
	case scTake:
		switch r.Step {
		case 0: // the commit: the point of no return
			a.S = TSCommitted
		case 1: // the pointer sync: no effect on the model
		case 2:
			a.Prof = true
		case 3: // switch-to-configuration: the gate admits, the home units start
			a.W = t.Gate(w, true)
		case 4:
			a.Phase = cpHome
		case 5:
			a.S = TSHome
			w.emit(TRec{RKHome, a.T, a.F})
			return true
		}
	case scDeclineRecv: // receiving or clearing -> site, no record
		switch r.Step {
		case 0:
			a.S = TSClearing
		case 1:
			a.St = false
		case 2:
			a.S = TSSite
			return true
		}
	case scDeclineGot: // received or declining -> declined, a record
		switch r.Step {
		case 0:
			a.S = TSDeclining
		case 1:
			a.St = false
		case 2:
			a.S = TSDeclined
			if a.T > w.MaxDecl {
				w.MaxDecl = a.T
			}
			w.emit(TRec{RKDeclined, a.T, a.F})
			return true
		}
	}
	return false
}

// Rev2 returns the tables of revision 2 (section 4.3), optionally with named
// rules removed, which the tests use to show the check finds each one.
func Rev2(opt ...string) *Tables {
	off := map[string]bool{}
	for _, o := range opt {
		off[o] = true
	}
	t := &Tables{Name: "revision 2", Gate: gate2, Exec: exec2, Opt: off, MaxSeals: TMaxSeals, MaxFin: TMaxFin, MaxWrites: TMaxWrite}
	sameT := func(w *TW, h *THost, r TRec) bool { return r.T == h.T && r.F == h.F }
	t.B = []Cell{
		// home(t): seal mints T = t+1
		{S: TSHome, Op: TOpSeal, Rec: RKNone, Script: scSeal, Mint: true, Guard: func(w *TW, h *THost, r TRec) bool {
			return int(h.T)+1 <= TMaxTok && int(w.Seals) < t.MaxSeals
		}, Note: "mints T = t+1"},
		// sealing(T): only the inverse
		{S: TSSealing, Op: TOpRestore, Rec: RKAny, Script: scRestore, Note: "accepted, no record"},
		// sealed(T)
		{S: TSSealed, Op: TOpSeal, Rec: RKNone, Script: scReprint, Note: "reprint sealed(T)"},
		{S: TSSealed, Op: TOpRelease, Rec: RKReceived, Script: scRelease, Guard: func(w *TW, h *THost, r TRec) bool {
			f := w.Fin[r.F]
			return sameT(w, h, r) && h.RO && f.On && f.Gen == h.Gen
		}},
		{S: TSSealed, Op: TOpRestore, Rec: RKAny, Script: scRestore, Note: "accepted, no record"},
		// releasing(T): the same again
		{S: TSReleasing, Op: TOpRelease, Rec: RKAny, Script: scRelease},
		// released(T)
		{S: TSReleased, Op: TOpRelease, Rec: RKNone, Script: scReprint},
		{S: TSReleased, Op: TOpRestore, Rec: RKDeclined, Script: scRestore, Guard: sameT, Note: "only with declined(T)"},
		{S: TSReleased, Op: TOpStepDown, Rec: RKHome, Script: scStepDown, Guard: sameT, Note: "only with home(T)"},
		// restoring(T): the same again
		{S: TSRestoring, Op: TOpRestore, Rec: RKAny, Script: scRestore},
		// stepping-down(T): the same again
		{S: TSSteppingDown, Op: TOpStepDown, Rec: RKAny, Script: scStepDown},
		// site(T): reprint
		{S: TSSite, Op: TOpStepDown, Rec: RKNone, Script: scReprint},
	}
	if off["restore-without-declined"] {
		t.B = append(t.B, Cell{S: TSReleased, Op: TOpRestore, Rec: RKAny, Script: scRestore})
	}
	t.A = []Cell{
		// site(t): receive for T >= t, with sealed(T)
		{S: TSSite, Op: TOpReceive, Rec: RKSealed, Script: scReceive, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T >= h.T && !h.St && w.Fin[r.F].On
		}},
		// receiving(T)
		{S: TSReceiving, Op: TOpDecline, Rec: RKAny, Script: scDeclineRecv, Note: "ends in site(T), prints no record"},
		{S: TSClearing, Op: TOpDecline, Rec: RKAny, Script: scDeclineRecv, Start: 1},
		// received(T)
		{S: TSReceived, Op: TOpReceive, Rec: RKSealed, Script: scReprint, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T == h.T && r.F == h.F
		}, Note: "already received"},
		{S: TSReceived, Op: TOpTake, Rec: RKReleased, Script: scTake, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T == h.T && r.F == h.F && h.St && h.Site == cSiteA && h.Phase == cpPromoting && h.Epoch == h.T && !h.Prof
		}, Note: "with released(T) and both flags"},
		{S: TSReceived, Op: TOpDecline, Rec: RKAny, Script: scDeclineGot},
		{S: TSDeclining, Op: TOpDecline, Rec: RKAny, Script: scDeclineGot, Start: 1},
		// declined(T): final for T
		{S: TSDeclined, Op: TOpReceive, Rec: RKSealed, Script: scReceive, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T > h.T && !h.St && w.Fin[r.F].On
		}, Note: "only for T' > T"},
		{S: TSDeclined, Op: TOpDecline, Rec: RKNone, Script: scReprint, Note: "reprint declined(T)"},
		// committed(T): the same again, no flags, no record
		{S: TSCommitted, Op: TOpTake, Rec: RKAny, Script: scTake, Start: 1},
		// home(T)
		{S: TSHome, Op: TOpTake, Rec: RKNone, Script: scReprint},
	}
	if off["receive-declined-same-token"] {
		t.A = append(t.A, Cell{S: TSDeclined, Op: TOpReceive, Rec: RKSealed, Script: scReceive, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T >= h.T && !h.St && w.Fin[r.F].On
		}})
	}
	if off["decline-after-commit"] {
		t.A = append(t.A, Cell{S: TSCommitted, Op: TOpDecline, Rec: RKAny, Script: scDeclineGot})
	}
	t.Prog = []InProgress{
		{TSSealing, TOpSeal, TOpRestore}, {TSReleasing, TOpRelease, TOpRestore}, {TSRestoring, TOpRestore, TOpNone},
		{TSSteppingDown, TOpStepDown, TOpNone}, {TSReceiving, TOpReceive, TOpDecline}, {TSClearing, TOpDecline, TOpNone},
		{TSDeclining, TOpDecline, TOpNone},
	}
	return t
}
