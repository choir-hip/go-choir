package homeswitch

// FAILURE LIST. Each line is a way the switch can go wrong that the model
// check must be able to find; a test below exists for every line, and the
// mutation tests are the evidence the checker can fail. (Honest order: the
// first pass wrote Next and the model before these tests; the second pass,
// which added F11-F16, wrote the list first and then the checker. The mutants
// are what show that the tests can fail.)
//
//  F1  Two hosts admitted by the fence with a writable state (S1).
//  F2  A copy serves before its claim says so, or is taken out of service
//      before its left marker exists, or a claim home is written before what
//      it permits is in place (S2).
//  F3  An acknowledged write is lost, a corrupt copy is started (S3).
//  F4  A forward action runs after the abort intent is durable (S4).
//  F5  A refusal state is reachable that the design does not list, a refusal
//      has no instruction, or a forbidden combination is acted on because a
//      forward row came first (S5).
//  F6  From a reachable non-refusal state, following Next with no further
//      fault does not reach a terminal state (L1).
//  F7  A cycle with no progress (L2).
//  F8  The no-fault run from the start does not end with home on node A (L3).
//  F9  Next is not total or deterministic, or returns an empty script, or
//      waits when node A is reachable.
//  F10 A "done" state does not survive a reboot of either host.
//  F11 Node A unreachable (S6, L4): Next acts on node A, or waits where it
//      could abort alone, or lets node B return to home while node A may hold
//      a state (the safe rule: B returns alone only when no promote mark is on
//      node B, because then no write that gives A a state was ever issued).
//  F12 The freeze record: a host's system differs from the record at W2 or
//      before W8 and Next does not refuse.
//  F13 The mount as its own step: a claim is written to an unmounted state, or
//      a reboot between the mount and the claim loses the abort.
//  F14 The final snapshot corrupt or missing at any point, including after
//      W7: a copy that is not B's last content is promoted, started or
//      reported done; past the point of no return Next refuses with an
//      instruction.
//  F15 A second attempt after a completed abort: a stale left marker or
//      stale abort file of an earlier attempt matches the new epoch.
//  F16 A decision that ignores a fact: for each fact mutated in a reachable
//      state, the decision changes or the same action is still safe.
//
// Model, in one place. Faults: a reboot of either host after any action
// (Boot); a crash of the program between two actions of a script; the operator
// choosing abort (writes the intent by the same action every other write is;
// refused when the pre-point-of-no-return fact cannot be established: node A
// readable with bootA old, or node A unreachable with no mark on B); node A
// unreachable once per path, then reachable again; a client write acknowledged
// by a serving home; one corruption or loss of the final (any time); one new
// attempt after a completed abort. Reboots and program crashes together are
// bounded per path (3 by default, tested at 5 and 7). Humans with root are out
// of scope for the exploration; the freeze record's refusals are checked by
// flipping a system in reachable states at the two checkpoints.

import (
	"fmt"
	"hash/maphash"
	"os"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// The world.

var maxFaults uint8 = 3

const maxScript = 10

type World struct {
	F           Facts
	Script      [maxScript]Action
	N           uint8
	Faults      uint8
	Acked       uint8 // highest write count any home acknowledged
	CorruptUsed bool
	Outages     uint8
	Attempts    uint8
}

func (w *World) pop() Action {
	a := w.Script[0]
	copy(w.Script[:], w.Script[1:])
	w.Script[maxScript-1] = Action{}
	w.N--
	return a
}

type edge struct {
	t uint8 // 0 program, 1 reboot, 2 program crash, 3 operator abort, 4 client write, 5 corrupt final, 6 outage begins, 7 outage ends, 8 new attempt, 9 final lost
	h HostID
	a Action
}

func (e edge) String() string {
	switch e.t {
	case 0:
		return e.a.String()
	case 1:
		return "FAULT reboot " + e.h.String()
	case 2:
		return "FAULT program crash"
	case 3:
		return "OPERATOR abort: " + e.a.String()
	case 4:
		return "client write acknowledged by " + e.h.String()
	case 5:
		return "FAULT final snapshot corrupted"
	case 6:
		return "FAULT node A unreachable"
	case 7:
		return "node A reachable again"
	case 8:
		return "OPERATOR new attempt (freeze)"
	case 9:
		return "FAULT final snapshot lost"
	}
	return "?"
}

// lite is what the explorer keeps of a state: how it was reached. The states
// themselves are held only for the frontier, and found again by a 64-bit hash
// (hash compaction: a collision would hide a state, at odds around 1e-5 for
// 1e8 states).
type lite struct {
	parent int32
	e      edge
}

type tracer struct{ l []lite }

func (t *tracer) path(idx int) []string {
	var tr []string
	for i := idx; i > 0; i = int(t.l[i].parent) {
		tr = append(tr, t.l[i].e.String())
	}
	for i, j := 0, len(tr)-1; i < j; i, j = i+1, j-1 {
		tr[i], tr[j] = tr[j], tr[i]
	}
	return tr
}

type Violation struct {
	Prop   string
	Detail string
	Trace  []string
}

type Report struct {
	States  int
	Edges   int
	Elapsed time.Duration
	V       map[string]*Violation
	Order   []string
}

func (r *Report) add(prop, detail string, t *tracer, idx int, extra ...string) {
	if _, dup := r.V[prop]; dup {
		return
	}
	tr := append(t.path(idx), extra...)
	r.V[prop] = &Violation{prop, detail, tr}
	r.Order = append(r.Order, prop)
}

func (v *Violation) String() string {
	return fmt.Sprintf("%s: %s\n      trace (%d steps): %s", v.Prop, v.Detail, len(v.Trace), strings.Join(v.Trace, " ; "))
}

type NextFn func(Facts) Decision

func canWrite(f Facts, h HostID) bool {
	H := f.host(h)
	c := H.Copy.Claim
	return H.PG && H.Others && H.Mounted && !H.ReadOnly && H.Copy.Data < 2 && c.Kind == ClaimOK &&
		c.Site == h.site() && (c.Phase == PhaseHome || (h == HostB && c.Phase == PhaseQuiesced))
}

func rw(h *Host) bool { return h.Mounted && !h.ReadOnly }

// forwardAction is the S4 classifier: an action that moves the switch toward
// node A, as opposed to one that restores node B.
func forwardAction(f Facts, a Action) bool {
	switch a.Kind {
	case KStopComputers, KWriteHeads, KSnapFinal, KShipFinal, KStopUnit, KUnmount, KSnapshotA,
		KAdoptHome, KSyncPtrs, KWriteMark:
		return true
	case KWriteClaim:
		return !a.Claim.is(SiteB, f.Rec.E+2, PhaseHome)
	case KStartUnit:
		return a.Host == HostA
	case KWriteLeft:
		return a.Host == HostB
	case KSetRO:
		return a.Arg == 1
	case KProfile:
		return Sys(a.Arg) == NewRole
	case KActivate:
		return a.Host == HostA || f.B.Boot == NewRole
	}
	return false
}

// fenceFirst is S2's transition half: an action that takes a copy out of
// service needs the fence written first.
func fenceFirst(f Facts, a Action) string {
	h := f.host(a.Host)
	c := h.Copy.Claim
	fenced := c.Kind == ClaimOK && h.Left >= c.Epoch && h.Left != 0
	switch a.Kind {
	case KStopUnit:
		if c.Kind == ClaimOK && c.Site == a.Host.site() && c.Phase == PhaseHome && !fenced {
			return fmt.Sprintf("%s's %s stopped while its claim %s is home and no left marker fences it", a.Host, a.Unit, c)
		}
	case KSetRO, KUnmount, KDeleteStateA:
		if a.Kind == KSetRO && a.Arg == 0 {
			return ""
		}
		if h.Copy.Present && !fenced {
			return fmt.Sprintf("%s: %s before a left marker (claim %s, marker %d)", a.Host, a, c, h.Left)
		}
	case KProfile:
		if a.Host == HostB && Sys(a.Arg) == NewRole && !fenced {
			return fmt.Sprintf("B leaves the home system before a left marker (claim %s, marker %d)", c, h.Left)
		}
	}
	return ""
}

func inPlace(f Facts, id HostID) bool {
	h := f.host(id)
	if id == HostA {
		return h.PtrSynced && h.Copy.Sites == SiteA && !h.OthersStale && h.Boot == NewRole
	}
	return !h.ReadOnly && h.Boot == OldRole && h.Copy.Sites == SiteB
}

type viol struct{ prop, detail string }

// stateViolations are the safety properties of one state.
func stateViolations(f Facts, acked uint8) []viol {
	var out []viol
	add := func(p, d string) { out = append(out, viol{p, d}) }
	if Admittable(f, HostA) && Admittable(f, HostB) {
		add("S1-admit", "both hosts' fences would admit PostgreSQL: claims A "+f.A.Copy.Claim.String()+", B "+f.B.Copy.Claim.String()+
			fmt.Sprintf(", markers A=%d B=%d", f.A.Left, f.B.Left))
	}
	if anyUnit(&f.A) && rw(&f.A) && anyUnit(&f.B) && rw(&f.B) {
		add("S1-units", "home units run on both hosts over a writable state")
	}
	if f.A.Copy.Present && !f.Mark {
		add("S6-mark", "node A holds a state but node B carries no promote mark: node A's state could not be ruled out while node A is unreachable")
	}
	for _, id := range []HostID{HostA, HostB} {
		h := f.host(id)
		c := h.Copy.Claim
		if h.PG && !(c.Kind == ClaimOK && c.Site == id.site() && h.Left < c.Epoch &&
			(c.Phase == PhaseHome || c.Phase == PhasePromoting || c.Phase == PhaseQuiesced)) {
			add("S2-unit", fmt.Sprintf("PostgreSQL runs on %s under claim %s, marker %d", id, c, h.Left))
		}
		if h.Vmctl && !(c.Kind == ClaimOK && c.Site == id.site() && h.Left < c.Epoch &&
			(c.Phase == PhaseHome || c.Phase == PhaseQuiesced)) {
			add("S2-unit", fmt.Sprintf("vmctl runs on %s under claim %s, marker %d", id, c, h.Left))
		}
		if h.Copy.Present && c.Is(id.site(), PhaseHome) && !inPlace(f, id) {
			add("S2-claim-last", fmt.Sprintf("claim home on %s while what it permits is not in place (%+v)", id, *h))
		}
		if h.PG && h.Copy.Data != acked {
			add("S3-data", fmt.Sprintf("PostgreSQL runs on %s with %d writes but %d were acknowledged", id, h.Copy.Data, acked))
		}
	}
	if f.Computers && !(f.A.Vmctl || f.B.Vmctl) {
		add("S2-computers", "computers run with no home vmctl")
	}
	return out
}

func checkState(r *Report, t *tracer, i int, w World) {
	for _, v := range stateViolations(w.F, w.Acked) {
		r.add(v.prop, v.detail, t, i)
	}
}

func (c Claim) Is(s Site, p Phase) bool { return c.Kind == ClaimOK && c.Site == s && c.Phase == p }

// terminal oracles, written from the design's end states, not from Next.
func terminalA(w World) bool {
	f := w.F
	e := f.Rec.E
	A, B := &f.A, &f.B
	return A.Copy.Claim.is(SiteA, e+1, PhaseHome) && A.Boot == NewRole && A.Cur == NewRole &&
		A.PG && A.Vmctl && A.Others && !A.OthersStale && A.PtrSynced && A.Copy.Sites == SiteA &&
		!A.Copy.Corrupt && A.Copy.Data == w.Acked && f.Computers && !f.AUnreach &&
		B.Boot == NewRole && B.Cur == NewRole && !anyUnit(B) && B.ReadOnly && !B.Mounted && B.Left == e
}

func terminalB(w World) bool {
	f := w.F
	e := f.Rec.E
	A, B := &f.A, &f.B
	c := B.Copy.Claim
	return (c.is(SiteB, e, PhaseHome) || c.is(SiteB, e+2, PhaseHome)) && bRestored(w) && f.Computers && !f.AUnreach &&
		!A.Copy.Present && A.Boot == OldRole && A.Cur == OldRole && !anyUnit(A) && A.Left <= e+1
}

// bRestored: node B is home again as before, whatever node A is doing.
func bRestored(w World) bool {
	f := w.F
	e := f.Rec.E
	B := &f.B
	c := B.Copy.Claim
	return (c.is(SiteB, e, PhaseHome) || c.is(SiteB, e+2, PhaseHome)) && B.Boot == OldRole && B.Cur == OldRole &&
		B.PG && B.Vmctl && B.Others && !B.ReadOnly && B.Mounted && B.Copy.Data == w.Acked
}

// forbidden is the design's "refuse and print" list written independently of
// Next (section 5's last row, and the one the design implies: no abort past
// the point of no return), with epochs relative to the attempt's.
func forbidden(f Facts) []Reason {
	var out []Reason
	e := f.Rec.E
	for _, h := range []*Host{&f.A, &f.B} {
		if h.Copy.Present && h.Copy.Claim.Kind != ClaimOK {
			out = append(out, ReasonClaimUnreadable)
		}
		if h.Copy.Present && (h.Copy.Claim.Epoch < e || h.Copy.Claim.Epoch > e+2) {
			out = append(out, ReasonEpochRange)
		}
	}
	if f.B.Left > e || f.A.Left > e+1 {
		out = append(out, ReasonEpochRange)
	}
	cA, cB := f.A.Copy.Claim, f.B.Copy.Claim
	if cA.Is(SiteA, PhaseHome) && f.A.PG && f.A.Copy.Sites == SiteB {
		out = append(out, ReasonAHomeSitesB)
	}
	if f.A.Copy.Present && cA.Kind == ClaimOK && cA.Site == SiteA && f.B.Left < e {
		out = append(out, ReasonAClaimNoMarker)
	}
	if cB.Is(SiteB, PhaseHome) && f.B.Left != 0 && f.B.Left >= cB.Epoch {
		out = append(out, ReasonBHomeFenced)
	}
	if f.A.Boot == NewRole && !(f.A.Copy.Present && cA.Kind == ClaimOK && cA.Site == SiteA) {
		out = append(out, ReasonBootANewNoClaim)
	}
	if f.A.Left == e+1 && f.A.Boot == NewRole {
		out = append(out, ReasonLeftAWithBootA)
	}
	if f.AbortIntent && f.A.Boot == NewRole {
		out = append(out, ReasonAbortPastPONR)
	}
	return out
}

type tamper struct {
	name string
	fn   func(Facts) Facts
}

var tampers = []tamper{
	{"a human sets node A's boot profile to the new system", func(f Facts) Facts { f.A.Boot = NewRole; return f }},
	{"a human writes node A's left marker", func(f Facts) Facts { f.A.Left = f.Rec.E + 1; return f }},
	{"a human sets A's boot profile and A has a left marker", func(f Facts) Facts { f.A.Boot, f.A.Left = NewRole, f.Rec.E+1; return f }},
	{"a human writes node B's left marker", func(f Facts) Facts { f.B.Left = f.Rec.E; return f }},
	{"node B claims home at a fenced epoch", func(f Facts) Facts {
		f.B.Left = f.Rec.E
		f.B.Copy.Claim = ok(SiteB, f.Rec.E, PhaseHome)
		return f
	}},
	{"node A claims home but its database says node B", func(f Facts) Facts {
		f.A.Copy = Copy{Present: true, Claim: ok(SiteA, f.Rec.E+1, PhaseHome), Sites: SiteB}
		f.A.PG = true
		return f
	}},
	{"node A holds a node-a claim and node B has no marker", func(f Facts) Facts {
		f.A.Copy = Copy{Present: true, Claim: ok(SiteA, f.Rec.E+1, PhasePromoting), Sites: SiteB}
		f.B.Left = 0
		return f
	}},
	{"an epoch outside e..e+2", func(f Facts) Facts { f.B.Copy.Claim.Epoch = f.Rec.E + 7; return f }},
	{"a left marker above the attempt's epoch", func(f Facts) Facts { f.B.Left = f.Rec.E + 1; return f }},
	{"node B's claim is unparseable", func(f Facts) Facts { f.B.Copy.Claim.Kind = ClaimUnparseable; return f }},
	{"node A has a state with no claim", func(f Facts) Facts { f.A.Copy = Copy{Present: true}; return f }},
	{"abort intent with node A on the new system", func(f Facts) Facts { f.AbortIntent, f.A.Boot = true, NewRole; return f }},
	{"node A boots the new system without a claim", func(f Facts) Facts {
		f.A.Boot = NewRole
		f.A.Copy = Copy{}
		return f
	}},
}

// systemFlips: a human changes one system or boot profile. At the two
// checkpoints of the freeze record (before W2, before W8) Next must refuse.
type flip struct {
	name   string
	fn     func(Facts) Facts
	atW8ok bool // detectable at the W8 checkpoint
}

var systemFlips = []flip{
	{"node A's activated system", func(f Facts) Facts { f.A.Cur ^= 1; return f }, true},
	{"node A's boot profile", func(f Facts) Facts { f.A.Boot ^= 1; return f }, false}, // indistinguishable from W8's own write without a generation number
	{"node B's activated system", func(f Facts) Facts { f.B.Cur ^= 1; return f }, true},
	{"node B's boot profile", func(f Facts) Facts { f.B.Boot ^= 1; return f }, true},
}

func checkpointW2(f Facts) bool {
	return !f.AbortIntent && !f.AUnreach && f.B.Copy.Claim.is(SiteB, f.Rec.E, PhaseHome) && f.B.Left < f.Rec.E && !f.A.Copy.Present
}

func checkpointW8(f Facts) bool {
	return !f.AbortIntent && !f.AUnreach && f.A.Boot == OldRole && f.A.Copy.Present && f.A.Copy.Claim.is(SiteA, f.Rec.E+1, PhasePromoting)
}

func sameDecision(a, b Decision) bool {
	if a.Kind != b.Kind || len(a.Script) != len(b.Script) || a.Refusal != b.Refusal {
		return false
	}
	for i := range a.Script {
		if a.Script[i] != b.Script[i] {
			return false
		}
	}
	return true
}

// consistent is whether a mutated fact set could physically exist: a host in
// its site role runs and mounts nothing; running units hold a present, mounted
// state; and so on. The blind-fact pass skips mutations that are not.
func consistent(f Facts) bool {
	for _, id := range []HostID{HostA, HostB} {
		h := f.host(id)
		if h.Cur != id.homeRole() && (anyUnit(h) || h.Mounted || h.Others) {
			return false
		}
		if (anyUnit(h) || h.Mounted) && !h.Copy.Present {
			return false
		}
		if anyUnit(h) && !h.Mounted {
			return false
		}
		if !h.Copy.Present && (h.ReadOnly || h.Copy.Claim.Kind != ClaimAbsent || h.Copy.Data != 0 || h.Copy.Corrupt) {
			return false
		}
		if h.OthersStale && !h.Others {
			return false
		}
		if h.Vmctl && !h.PG {
			return false
		}
	}
	if f.A.PG && f.A.Copy.Sites == SiteNone || f.B.PG && f.B.Copy.Sites == SiteNone {
		return false
	}
	if f.Computers && !(f.A.Vmctl || f.B.Vmctl) {
		return false
	}
	return true
}

type mutator struct {
	name string
	fn   func(*Facts)
}

var mutators = func() []mutator {
	var m []mutator
	for _, id := range []HostID{HostA, HostB} {
		id := id
		n := "A "
		if id == HostB {
			n = "B "
		}
		m = append(m,
			mutator{n + "read-only", func(f *Facts) { h := f.host(id); h.ReadOnly = !h.ReadOnly }},
			mutator{n + "mounted", func(f *Facts) { h := f.host(id); h.Mounted = !h.Mounted }},
			mutator{n + "postgres running", func(f *Facts) { h := f.host(id); h.PG = !h.PG }},
			mutator{n + "vmctl running", func(f *Facts) { h := f.host(id); h.Vmctl = !h.Vmctl }},
			mutator{n + "other units running", func(f *Facts) { h := f.host(id); h.Others = !h.Others }},
			mutator{n + "boot profile", func(f *Facts) { h := f.host(id); h.Boot ^= 1 }},
			mutator{n + "activated system", func(f *Facts) { h := f.host(id); h.Cur ^= 1 }},
			mutator{n + "left marker at e", func(f *Facts) {
				h := f.host(id)
				e := f.Rec.E
				if id == HostA {
					e++
				}
				if h.Left == e {
					h.Left = 0
				} else {
					h.Left = e
				}
			}},
			mutator{n + "state present", func(f *Facts) { h := f.host(id); h.Copy.Present = !h.Copy.Present }},
			mutator{n + "state corrupt", func(f *Facts) { h := f.host(id); h.Copy.Corrupt = !h.Copy.Corrupt }},
			mutator{n + "claim phase", func(f *Facts) { h := f.host(id); h.Copy.Claim.Phase = h.Copy.Claim.Phase%3 + 1 }},
			mutator{n + "claim names the other host", func(f *Facts) {
				h := f.host(id)
				if h.Copy.Claim.Site == SiteA {
					h.Copy.Claim.Site = SiteB
				} else {
					h.Copy.Claim.Site = SiteA
				}
			}},
			mutator{n + "sites table", func(f *Facts) {
				h := f.host(id)
				if h.Copy.Sites == SiteA {
					h.Copy.Sites = SiteB
				} else {
					h.Copy.Sites = SiteA
				}
			}},
		)
	}
	m = append(m,
		mutator{"A other units stale", func(f *Facts) { f.A.OthersStale = !f.A.OthersStale }},
		mutator{"A pointers synced", func(f *Facts) { f.A.PtrSynced = !f.A.PtrSynced }},
		mutator{"final on A", func(f *Facts) { f.Final.OnA = !f.Final.OnA }},
		mutator{"final on B", func(f *Facts) { f.Final.OnB = !f.Final.OnB }},
		mutator{"final pinned on A", func(f *Facts) { f.Final.PinA = !f.Final.PinA }},
		mutator{"final pinned on B", func(f *Facts) { f.Final.PinB = !f.Final.PinB }},
		mutator{"final corrupt", func(f *Facts) { f.Final.Corrupt = !f.Final.Corrupt }},
		mutator{"final clean", func(f *Facts) { f.Final.Clean = !f.Final.Clean }},
		mutator{"final's data", func(f *Facts) { f.Final.Data ^= 1 }},
		mutator{"heads", func(f *Facts) { f.Heads.Present = !f.Heads.Present }},
		mutator{"promote mark", func(f *Facts) { f.Mark = !f.Mark }},
		mutator{"computers", func(f *Facts) { f.Computers = !f.Computers }},
		mutator{"abort intent", func(f *Facts) { f.AbortIntent = !f.AbortIntent }},
		mutator{"freeze record's A system", func(f *Facts) { f.Rec.ACur ^= 1 }},
		mutator{"freeze record's B system", func(f *Facts) { f.Rec.BBoot ^= 1 }},
	)
	return m
}()

// safeStep: applying a to facts f is no worse than f already was.
func safeStep(f Facts, acked uint8, a Action) bool {
	if f.AbortIntent && forwardAction(f, a) {
		return false
	}
	if fenceFirst(f, a) != "" {
		return false
	}
	nf := Apply(f, a)
	if nf == f {
		return false
	}
	before := map[string]bool{}
	for _, v := range stateViolations(f, acked) {
		before[v.prop] = true
	}
	for _, v := range stateViolations(nf, acked) {
		if !before[v.prop] {
			return false
		}
	}
	if !f.A.PG && nf.A.PG && nf.A.Copy.Corrupt {
		return false
	}
	return true
}

// explore is the model check. It explores every reachable world breadth first
// under all interleavings of program steps and faults, asserts the safety
// properties in every state and on every edge, then the liveness properties
// over the program-only successor graph, then the refusals-first and
// every-fact-is-read passes.
// opts selects the fault universe. The first pass of this model had no node A
// outage, no second attempt, no loss of the final and corruption only before
// node A's copy existed; the full universe has them all. stopAtFirst ends the
// search at the first violation (the mutation tests only need one).
type opts struct {
	maxFaults   uint8
	full        bool
	stopAtFirst bool
}

func explore(next NextFn) *Report { return exploreO(next, opts{maxFaults: maxFaults, full: true}) }

func exploreN(next NextFn, maxFaults uint8) *Report {
	return exploreO(next, opts{maxFaults: maxFaults, full: true})
}

// per-node facts kept for the liveness pass
const (
	fUnreach = 1 << iota
	fIntent
	fMark
	fPast // node A boots the new system
	fBRestored
)

// explore is the model check. It explores every reachable world breadth first
// under all interleavings of program steps and faults, asserts the safety
// properties in every state and on every edge, checks the refusals-first,
// freeze-record and every-fact-is-read properties on every state, then the
// liveness properties over the program-only successor graph.
func exploreO(next NextFn, o opts) *Report {
	start := time.Now()
	maxFaults := o.maxFaults
	r := &Report{V: map[string]*Violation{}}
	seed := maphash.MakeSeed()
	key := func(w World) uint64 { return maphash.Comparable(seed, w) }
	init := World{F: Start()}
	visited := map[uint64]int32{key(init): 0}
	tr := &tracer{l: []lite{{parent: -1}}}
	var succ []int32
	var pkind []uint8 // 0 do, 1 done, 2 refuse, 3 wait
	var reason []Reason
	var doneKind []uint8 // 1 terminal A, 2 terminal B, 3 done but neither
	var flags []uint8

	cur := []World{init}
	curIdx := []int32{0}
	var nxt []World
	var nxtIdx []int32

	push := func(nw World, from int, e edge) int32 {
		k := key(nw)
		if id, seen := visited[k]; seen {
			return id
		}
		id := int32(len(tr.l))
		visited[k] = id
		tr.l = append(tr.l, lite{int32(from), e})
		nxt = append(nxt, nw)
		nxtIdx = append(nxtIdx, id)
		return id
	}

	// Nodes are numbered in discovery order; the per-node arrays are indexed by
	// the same number and filled when the node is expanded, which is also in
	// that order (breadth first).
	for len(cur) > 0 {
		for ci := range cur {
			w := cur[ci]
			i := int(curIdx[ci])
			f := w.F
			checkState(r, tr, i, w)

			var fl uint8
			if f.AUnreach {
				fl |= fUnreach
			}
			if f.AbortIntent {
				fl |= fIntent
			}
			if f.Mark {
				fl |= fMark
			}
			if f.A.Boot == NewRole {
				fl |= fPast
			}
			if bRestored(w) {
				fl |= fBRestored
			}
			succ = append(succ, -1)
			pkind = append(pkind, 0)
			reason = append(reason, ReasonNone)
			doneKind = append(doneKind, 0)
			flags = append(flags, fl)

			// the program's step
			var act Action
			have := false
			nw := w
			if w.N > 0 {
				act = nw.pop()
				have = true
			} else {
				d := next(f)
				if !sameDecision(d, next(f)) {
					r.add("F9", "Next is not deterministic", tr, i)
				}
				switch d.Kind {
				case DecDone:
					pkind[i] = 1
					if f.AUnreach {
						r.add("F11-done-unreachable", "Next says done while node A is unreachable (the computers are node A's)", tr, i)
					}
					switch {
					case terminalA(w):
						doneKind[i] = 1
					case terminalB(w):
						doneKind[i] = 2
					default:
						doneKind[i] = 3
						r.add("DONE", "Next says done in a state that is not a terminal state of the design", tr, i)
					}
					if doneKind[i] != 3 { // F10: a terminal state survives a reboot of either host
						for _, h := range []HostID{HostA, HostB} {
							w2 := w
							w2.F = Boot(w.F, h)
							w2.F.Computers = w.F.Computers // the computers are started by a later step, checked by L1
							if !(terminalA(w2) || terminalB(w2)) {
								r.add("F10", fmt.Sprintf("a terminal state is not terminal after a reboot of %s", h), tr, i, "FAULT reboot "+h.String())
							}
						}
					}
				case DecWait:
					pkind[i] = 3
					if !f.AUnreach {
						r.add("F9", "Next waits for node A while node A is reachable", tr, i)
					}
					if d.Refusal.Instruction == "" {
						r.add("S5", "a wait carries no instruction", tr, i)
					}
					ww := w
					ww.F.AUnreach = false
					succ[i] = push(ww, i, edge{t: 7})
				case DecRefuse:
					pkind[i] = 2
					reason[i] = d.Refusal.Reason
					if d.Refusal.Instruction == "" {
						r.add("S5", "a refusal carries no instruction", tr, i)
					}
					switch d.Refusal.Reason {
					case ReasonUnmatched:
						r.add("S5", "reachable state refused as 'no row matches' (not a combination the design lists)", tr, i)
					case ReasonCopyCorrupt:
						// reached through the corruption fault, with an instruction: the design's answer
					default:
						r.add("S5b", "reachable state is one the design lists as unreachable: "+d.Refusal.Reason.String(), tr, i)
					}
				case DecDo:
					if len(d.Script) == 0 || len(d.Script) > maxScript {
						r.add("F9", "empty or over-long script", tr, i)
						break
					}
					if f.AUnreach && !(f.AbortIntent && !f.Mark) {
						r.add("F11-acts-unreachable", fmt.Sprintf("Next acts (%s) while node A is unreachable and the abort alone is not provably safe", d.Script[0]), tr, i)
					}
					copy(nw.Script[:], d.Script[1:])
					nw.N = uint8(len(d.Script) - 1)
					act = d.Script[0]
					have = true
				default:
					r.add("F9", "Next returned no decision kind", tr, i)
				}
			}
			if have {
				if f.AbortIntent && forwardAction(f, act) {
					r.add("S4", fmt.Sprintf("forward action %s after the abort intent is durable", act), tr, i)
				}
				if d := fenceFirst(f, act); d != "" {
					r.add("S2-fence-first", "fence first violated: "+d, tr, i)
				}
				if act.Kind == KProfile && act.Host == HostA && Sys(act.Arg) == NewRole &&
					(f.A.Copy.Corrupt || !f.Final.OnA || f.Final.Corrupt || f.A.Copy.Data != f.B.Copy.Data) {
					r.add("S7-ponr", "the point of no return is passed on a copy that is not provably B's last content", tr, i)
				}
				nf := Apply(f, act)
				if nf == f {
					r.add("NOEFFECT", fmt.Sprintf("the program's action %s has no effect (precondition false)", act), tr, i)
					nw.N = 0
					nw.Script = [maxScript]Action{}
				}
				if !f.A.PG && nf.A.PG && nf.A.Copy.Corrupt {
					r.add("S3-corrupt-start", fmt.Sprintf("the program started PostgreSQL on a corrupt copy (%s)", act), tr, i)
				}
				nw.F = nf
				succ[i] = push(nw, i, edge{t: 0, a: act})
				r.Edges++
			}

			// faults
			if w.Faults < maxFaults {
				for _, h := range []HostID{HostA, HostB} {
					f2 := w
					f2.F = Boot(f, h)
					f2.N, f2.Script = 0, [maxScript]Action{}
					f2.Faults++
					push(f2, i, edge{t: 1, h: h})
					r.Edges++
				}
				if w.N > 0 {
					f2 := w
					f2.N, f2.Script = 0, [maxScript]Action{}
					f2.Faults++
					push(f2, i, edge{t: 2})
					r.Edges++
				}
			}
			// the operator's abort: only when it can establish "before the point of no return"
			if !f.AbortIntent && ((f.AUnreach && !f.Mark) || (!f.AUnreach && f.A.Boot == OldRole)) {
				f2 := w
				f2.F = Apply(f, WriteAbort())
				f2.N, f2.Script = 0, [maxScript]Action{}
				push(f2, i, edge{t: 3, a: WriteAbort()})
				r.Edges++
			}
			for _, h := range []HostID{HostA, HostB} {
				if canWrite(f, h) {
					f2 := w
					H := f2.F.host(h)
					H.Copy.Data++
					if h == HostB {
						H.Copy.Rev++
					}
					if H.Copy.Data > f2.Acked {
						f2.Acked = H.Copy.Data
					}
					push(f2, i, edge{t: 4, h: h})
					r.Edges++
				}
			}
			if !w.CorruptUsed && (f.Final.OnA || f.Final.OnB) && (o.full || !f.A.Copy.Present) {
				if !f.Final.Corrupt {
					f2 := w
					f2.F.Final.Corrupt = true
					if f2.F.A.Copy.Present { // the copy shares the final's extents
						f2.F.A.Copy.Corrupt = true
					}
					f2.CorruptUsed = true
					push(f2, i, edge{t: 5})
					r.Edges++
				}
				if o.full {
					f2 := w
					f2.F.Final = Final{}
					f2.CorruptUsed = true
					push(f2, i, edge{t: 9})
					r.Edges++
				}
			}
			if o.full {
				if !f.AUnreach && w.Outages == 0 {
					f2 := w
					f2.F.AUnreach = true
					f2.Outages = 1
					f2.N, f2.Script = 0, [maxScript]Action{}
					push(f2, i, edge{t: 6})
					r.Edges++
				} else if f.AUnreach {
					f2 := w
					f2.F.AUnreach = false
					push(f2, i, edge{t: 7})
					r.Edges++
				}
				if pkind[i] == 1 && doneKind[i] == 2 && w.Attempts == 0 && f.AbortIntent {
					f2 := w
					f2.F = Freeze(f)
					f2.Attempts = 1
					push(f2, i, edge{t: 8})
					r.Edges++
				}
			}

			// the checks that need only this state
			if w.N == 0 {
				for _, t := range tampers {
					f2 := t.fn(f)
					if f2 == f {
						continue
					}
					d := next(f2)
					if len(forbidden(f2)) > 0 && d.Kind != DecRefuse && !f2.AUnreach {
						r.add("S5-first", fmt.Sprintf("a forbidden combination is not refused first: %s; Next returned %v %v", t.name, d.Kind, d.Script), tr, i, "TAMPER "+t.name)
					}
					if d.Kind == DecRefuse && d.Refusal.Instruction == "" {
						r.add("S5", "a refusal carries no instruction", tr, i, "TAMPER "+t.name)
					}
				}
				for _, fp := range systemFlips {
					cp1, cp2 := checkpointW2(f), checkpointW8(f)
					if !(cp1 || (cp2 && fp.atW8ok)) {
						continue
					}
					if d := next(fp.fn(f)); d.Kind != DecRefuse {
						r.add("F12-record", fmt.Sprintf("a human changed %s and Next does not refuse at the freeze record's checkpoint: it returned %v %v", fp.name, d.Kind, d.Script), tr, i, "TAMPER "+fp.name)
					}
				}
				// every fact is read: mutate each; the decision changes or the same action is still safe
				if !f.AUnreach && consistent(f) {
					d1 := next(f)
					for _, m := range mutators {
						f2 := f
						m.fn(&f2)
						if f2 == f || !consistent(f2) {
							continue
						}
						d2 := next(f2)
						if !sameDecision(d1, d2) || d2.Kind != DecDo {
							continue
						}
						if !safeStep(f2, w.Acked, d2.Script[0]) {
							r.add("F16-blind:"+m.name, fmt.Sprintf("Next does not read %q: after mutating it the same action %s is unsafe or without effect", m.name, d2.Script[0]), tr, i, "MUTATE "+m.name)
						}
					}
				}
			}
			if o.stopAtFirst && len(r.V) > 0 {
				r.States = len(tr.l)
				r.Elapsed = time.Since(start)
				return r
			}
		}
		cur, curIdx = nxt, nxtIdx
		nxt, nxtIdx = nil, nil
	}
	r.States = len(tr.l)

	// Liveness over the program-only graph: from every state, follow Next with
	// no fault (a wait ends when node A answers). outcome: 1 home on A, 2 home
	// on B, 4 refused with an instruction because of a fault, 3 bad.
	n := len(tr.l)
	outcome := make([]uint8, n)
	firstWait := make([]int32, n)
	state := make([]uint8, n) // 0 new, 1 on path, 2 resolved
	for s := 0; s < n; s++ {
		if state[s] != 0 {
			continue
		}
		var path []int
		c := s
		var res uint8
		fw := int32(-1)
		for {
			if state[c] == 2 {
				res, fw = outcome[c], firstWait[c]
				break
			}
			if state[c] == 1 {
				r.add("L2", "a cycle of program steps with no progress", tr, c)
				res = 3
				break
			}
			state[c] = 1
			path = append(path, c)
			switch pkind[c] {
			case 1:
				switch doneKind[c] {
				case 1:
					res = 1
				case 2:
					res = 2
				default:
					res = 3
				}
			case 2:
				if reason[c] == ReasonCopyCorrupt {
					res = 4
				} else {
					res = 3
				}
			default:
				if succ[c] < 0 {
					res = 3
				} else if int(succ[c]) == c {
					r.add("L2", "a program step that returns to the same state (no progress)", tr, c)
					res = 3
				} else {
					c = int(succ[c])
					continue
				}
			}
			break
		}
		for k := len(path) - 1; k >= 0; k-- {
			p := path[k]
			if pkind[p] == 3 {
				fw = int32(p)
			}
			outcome[p], firstWait[p] = res, fw
			state[p] = 2
		}
	}
	for i := 0; i < n; i++ {
		if pkind[i] == 2 {
			continue // a refusal state is excluded from L1; S5 reports it
		}
		o := outcome[i]
		fl := flags[i]
		switch {
		case o == 3:
			r.add("L1", "following Next with no further fault does not reach a terminal state (it refuses, stalls, cycles or ends 'done' outside the design's end states)", tr, i)
		case fl&fPast != 0 && fl&fUnreach == 0 && o != 1 && o != 4:
			r.add("L1", "past the point of no return the run does not end with home on A", tr, i)
		case fl&fIntent != 0 && o != 2:
			r.add("L1", "after the abort intent the run does not end with home on B as before", tr, i)
		}
		if fl&fUnreach != 0 && fl&fIntent != 0 && fl&fMark == 0 {
			if fw := firstWait[i]; fw >= 0 && flags[fw]&fBRestored == 0 {
				r.add("L4", "the abort waits for node A before node B is back home, though no promote mark means node A provably holds no state", tr, i)
			}
		}
	}
	if outcome[0] != 1 {
		r.add("L3", "the no-fault run from the start does not end with home on node A", tr, 0)
	}
	r.Elapsed = time.Since(start)
	return r
}

// ---------------------------------------------------------------------------
// NextR4: the revision-4 table of section 5, encoded as written: rows in
// order, first match acts, the refusal row last, each row's action a script
// the program runs through unless it is interrupted. The operator's choice of
// abort is a durable fact here (more than the table has); only row 13 reads
// it, which is where the table puts it.

type sb struct {
	f    Facts
	acts []Action
}

func (s *sb) add(a Action) { s.acts = append(s.acts, a); s.f = Apply(s.f, a) }
func (s *sb) dec() Decision {
	if len(s.acts) == 0 {
		return Decision{}
	}
	return Decision{Kind: DecDo, Script: s.acts}
}

func r4stopAll(s *sb) {
	if s.f.B.Vmctl {
		s.add(StopUnit(HostB, UnitVmctl))
	}
	if s.f.B.Others {
		s.add(StopUnit(HostB, UnitOthers))
	}
	if s.f.B.PG {
		s.add(StopUnit(HostB, UnitPG))
	}
}

func r4abort(f Facts, chosen bool) Decision {
	e := f.Rec.E
	s := &sb{f: f}
	if (s.f.A.Boot == OldRole && chosen) || s.f.A.Left == e+1 { // row 13
		if s.f.A.Left != e+1 {
			s.add(WriteLeft(HostA, e+1))
		}
		if s.f.A.Copy.Present {
			s.add(DeleteStateA())
		}
	}
	if (s.f.A.Left == e+1 || !s.f.A.Copy.Present) && s.f.B.Copy.Claim.is(SiteB, e, PhaseQuiesced) { // row 14
		if s.f.B.Cur == NewRole {
			if s.f.B.Boot == NewRole {
				s.add(Profile(HostB, OldRole))
			}
			s.add(Activate(HostB))
		}
		if s.f.B.ReadOnly {
			s.add(SetRO(HostB, false))
		}
		s.add(WriteClaim(HostB, ok(SiteB, e+2, PhaseHome)))
		r4startHome(s)
	}
	return s.dec()
}

func r4startHome(s *sb) {
	if !s.f.B.PG {
		s.add(StartUnit(HostB, UnitPG))
	}
	if !s.f.B.Vmctl {
		s.add(StartUnit(HostB, UnitVmctl))
	}
	if !s.f.B.Others {
		s.add(StartUnit(HostB, UnitOthers))
	}
	if !s.f.Computers {
		s.add(StartComputers())
	}
}

func NextR4(f Facts) Decision {
	e := f.Rec.E
	A, B := &f.A, &f.B
	cA, cB := A.Copy.Claim, B.Copy.Claim
	quiesced := ok(SiteB, e, PhaseQuiesced)
	valid := func() bool {
		fn := f.Final
		return fn.OnA && fn.PinA && fn.PinB && !fn.Corrupt && fn.Clean && fn.Claim.is(SiteB, e, PhaseQuiesced) &&
			fn.Rev == B.Copy.Rev && fn.Data == B.Copy.Data && fn.BootID == B.BootID
	}
	active := B.PG || B.Vmctl || B.Others
	// 1
	if cB.is(SiteB, e, PhaseHome) && B.Left == 0 && !A.Copy.Present && A.Boot == OldRole {
		s := &sb{f: f}
		if s.f.Computers {
			s.add(StopComputers())
		}
		s.add(WriteClaim(HostB, quiesced))
		if s.f.B.Vmctl {
			s.add(StopUnit(HostB, UnitVmctl))
		}
		if s.f.B.Others {
			s.add(StopUnit(HostB, UnitOthers))
		}
		s.add(WriteHeads())
		if s.f.B.PG {
			s.add(StopUnit(HostB, UnitPG))
		}
		return s.dec()
	}
	// 2
	if cB.is(SiteB, e, PhaseQuiesced) && !f.Heads.Present {
		if d := r4abort(f, true); d.Kind == DecDo {
			return d
		}
	}
	// 3: stop home's units again, then row 4 (the jump the table writes)
	if cB.is(SiteB, e, PhaseQuiesced) && f.Heads.Present && active {
		s := &sb{f: f}
		r4stopAll(s)
		s.add(SnapFinal())
		s.add(ShipFinal())
		return s.dec()
	}
	// 4
	if cB.is(SiteB, e, PhaseQuiesced) && B.Left == 0 && !valid() {
		return do(SnapFinal(), ShipFinal())
	}
	// 5
	if cB.is(SiteB, e, PhaseQuiesced) && B.Left == 0 && valid() {
		return do(WriteLeft(HostB, e), SetRO(HostB, true), Unmount(HostB))
	}
	// 6
	if B.Left == e && (!B.ReadOnly || B.Mounted) {
		s := &sb{f: f}
		if !s.f.B.ReadOnly {
			s.add(SetRO(HostB, true))
		}
		if s.f.B.Mounted {
			s.add(Unmount(HostB))
		}
		return s.dec()
	}
	// 7
	if B.Left == e && B.ReadOnly && B.Cur == OldRole {
		s := &sb{f: f}
		if B.Boot == OldRole {
			s.add(Profile(HostB, NewRole))
		}
		s.add(Activate(HostB))
		return s.dec()
	}
	// 8
	if B.Left == e && !A.Copy.Present {
		return do(SnapshotA(), WriteClaim(HostA, ok(SiteA, e+1, PhasePromoting)))
	}
	// 9
	if A.Copy.Present && cA.is(SiteB, e, PhaseQuiesced) {
		return do(WriteClaim(HostA, ok(SiteA, e+1, PhasePromoting)))
	}
	// 10
	if cA.is(SiteA, e+1, PhasePromoting) && A.Boot == OldRole {
		return do(Profile(HostA, NewRole), Activate(HostA))
	}
	// 11
	if A.Boot == NewRole && A.Cur != NewRole {
		return do(Activate(HostA))
	}
	// 12a-c
	if cA.is(SiteA, e+1, PhasePromoting) {
		switch {
		case A.Cur == NewRole && !A.PG:
			return do(StartUnit(HostA, UnitPG))
		case A.Copy.Sites == SiteB:
			return do(AdoptHome())
		case A.Copy.Sites == SiteA:
			s := &sb{f: f}
			if !s.f.A.PtrSynced {
				s.add(SyncPtrs())
			}
			if s.f.A.Others {
				s.add(StopUnit(HostA, UnitOthers))
			}
			s.add(StartUnit(HostA, UnitOthers))
			s.add(WriteClaim(HostA, ok(SiteA, e+1, PhaseHome)))
			return s.dec()
		}
	}
	// 12d, 12e
	if cA.is(SiteA, e+1, PhaseHome) {
		if !A.Vmctl {
			return do(StartUnit(HostA, UnitVmctl))
		}
		if !f.Computers {
			return do(StartComputers())
		}
		return done()
	}
	// 13, 14
	if d := r4abort(f, f.AbortIntent); d.Kind == DecDo { // rows 13 and 14 test their own facts
		return d
	}
	// 15
	if cB.is(SiteB, e+2, PhaseHome) {
		s := &sb{f: f}
		r4startHome(s)
		if len(s.acts) == 0 {
			return done()
		}
		return s.dec()
	}
	// the refusal row, last
	if d, bad := nextRefusal(f); bad {
		return d
	}
	return unmatched()
}

// ---------------------------------------------------------------------------
// Mutants of Next: each is a deliberate break the checker must catch.

type mutant struct {
	name string
	fn   NextFn
}

func replace(next NextFn, when func(Facts, Decision) bool, with func(Facts, Decision) Decision) NextFn {
	return func(f Facts) Decision {
		d := next(f)
		if d.Kind == DecDo && when(f, d) {
			return with(f, d)
		}
		return d
	}
}

func first(d Decision) Action { return d.Script[0] }

var mutants = []mutant{
	{"drop the abort-intent read", func(f Facts) Decision { f.AbortIntent = false; return Next(f) }},
	{"abort preempted by the forward rows", func(f Facts) Decision {
		if d := nextForward(f); d.Kind == DecDo {
			return d
		}
		return Next(f)
	}},
	{"swap the claim and the vmctl start", replace(Next,
		func(f Facts, d Decision) bool {
			return first(d).Kind == KWriteClaim && first(d).Claim.is(SiteA, f.Rec.E+1, PhaseHome)
		},
		func(f Facts, d Decision) Decision { return do(StartUnit(HostA, UnitVmctl)) })},
	{"ignore a left marker", func(f Facts) Decision { f.A.Left, f.B.Left = 0, 0; return Next(f) }},
	{"evaluate a forward row before the refusals", func(f Facts) Decision {
		if d := nextForward(f); d.Kind == DecDo {
			return d
		}
		return Next(f)
	}},
	{"write the claim home before the pointer sync", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KSyncPtrs },
		func(f Facts, d Decision) Decision { return do(WriteClaim(HostA, ok(SiteA, f.Rec.E+1, PhaseHome))) })},
	{"skip the marker before read-only", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KWriteLeft && first(d).Host == HostB },
		func(f Facts, d Decision) Decision { return do(SetRO(HostB, true)) })},
	{"delete node A's copy before its left marker", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KWriteLeft && first(d).Host == HostA },
		func(f Facts, d Decision) Decision { return do(DeleteStateA()) })},
	{"abort without node A's side", func(f Facts) Decision {
		if f.AbortIntent {
			f.A.Copy.Present = false
		}
		return Next(f)
	}},
	{"abort writes the claim before restoring the boot profile", replace(Next,
		func(f Facts, d Decision) bool {
			return first(d).Kind == KProfile && first(d).Host == HostB && Sys(first(d).Arg) == OldRole
		},
		func(f Facts, d Decision) Decision { return do(WriteClaim(HostB, ok(SiteB, f.Rec.E+2, PhaseHome))) })},
	{"promote a final without checking it, or the copy made from it", func(f Facts) Decision {
		f.Final.Corrupt, f.Final.Clean, f.A.Copy.Corrupt = false, true, false
		return Next(f)
	}},
	{"restart no unit after the pointer sync", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KStopUnit && first(d).Host == HostA },
		func(f Facts, d Decision) Decision { return do(WriteClaim(HostA, ok(SiteA, f.Rec.E+1, PhaseHome))) })},
	{"snapshot node A with no promote mark on B", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KWriteMark },
		func(f Facts, d Decision) Decision { return do(SnapshotA()) })},
	{"abort alone while node A is unreachable despite the mark", func(f Facts) Decision {
		if f.AUnreach {
			f.Mark = false
		}
		return Next(f)
	}},
	{"act on node A while it is unreachable", func(f Facts) Decision { f.AUnreach = false; return Next(f) }},
	{"skip the freeze record's compare", func(f Facts) Decision {
		f.Rec.ABoot, f.Rec.ACur, f.Rec.BBoot, f.Rec.BCur = f.A.Boot, f.A.Cur, f.B.Boot, f.B.Cur
		return Next(f)
	}},
	{"write the claim before the mount", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KMount },
		func(f Facts, d Decision) Decision { return do(WriteClaim(HostB, ok(SiteB, f.Rec.E+2, PhaseHome))) })},
	{"ignore a corrupt copy past the point of no return", func(f Facts) Decision {
		if f.A.Boot == NewRole {
			f.A.Copy.Corrupt = false
		}
		return Next(f)
	}},
	{"do not re-check the final or the copy after the copy is made", func(f Facts) Decision {
		if f.A.Copy.Present && f.A.Boot == OldRole {
			f.Final.OnA, f.Final.Corrupt, f.A.Copy.Corrupt = true, false, false
		}
		return Next(f)
	}},
	{"a left marker of an earlier attempt matches", func(f Facts) Decision {
		if f.B.Left != 0 {
			f.B.Left = f.Rec.E
		}
		if f.A.Left != 0 {
			f.A.Left = f.Rec.E + 1
		}
		return Next(f)
	}},
	{"the epoch is fixed at the first attempt's", func(f Facts) Decision { f.Rec.E = FirstEpoch; return Next(f) }},
	{"ignore the computers at W2", func(f Facts) Decision { f.Computers = false; return Next(f) }},
	{"ignore B's read-only flag", func(f Facts) Decision { f.B.ReadOnly = false; return Next(f) }},
	{"skip stopping the computers", replace(Next,
		func(f Facts, d Decision) bool { return first(d).Kind == KStopComputers },
		func(f Facts, d Decision) Decision { return do(WriteClaim(HostB, ok(SiteB, f.Rec.E, PhaseQuiesced))) })},
	{"stop vmctl before writing the fence", replace(Next,
		func(f Facts, d Decision) bool {
			return first(d).Kind == KWriteClaim && first(d).Claim.is(SiteB, f.Rec.E, PhaseQuiesced) && f.B.Vmctl
		},
		func(f Facts, d Decision) Decision { return do(StopUnit(HostB, UnitVmctl)) })},
}

// ---------------------------------------------------------------------------
// Tests.

func logReport(t *testing.T, name string, r *Report) {
	t.Helper()
	t.Logf("%s: %d states explored, %d edges, %d distinct violated properties, %s", name, r.States, r.Edges, len(r.V), r.Elapsed.Round(time.Millisecond))
	blind := 0
	for _, p := range r.Order {
		if strings.HasPrefix(p, "F16-blind:") {
			blind++
			continue
		}
		t.Logf("  %s", r.V[p])
	}
	if blind > 0 {
		t.Logf("  F16-blind: %d facts the table does not read (first: %s)", blind, firstBlind(r))
	}
}

func firstBlind(r *Report) string {
	for _, p := range r.Order {
		if strings.HasPrefix(p, "F16-blind:") {
			return r.V[p].Detail
		}
	}
	return ""
}

func TestNextModelCheck(t *testing.T) {
	r := explore(Next)
	logReport(t, "Next", r)
	for _, p := range r.Order {
		t.Errorf("Next violates %s", r.V[p])
	}
	if r.States < 1000 {
		t.Fatalf("only %d states explored: the model is not exploring", r.States)
	}
}

func TestNextR4Findings(t *testing.T) {
	old := exploreO(NextR4, opts{maxFaults: 3})
	logReport(t, "NextR4 (the revision-4 table as written), the first pass's fault set, 3 reboots/crashes", old)
	r := exploreN(NextR4, 3)
	logReport(t, "NextR4 with every fault of the second pass, 3 reboots/crashes", r)
	if len(r.V) == 0 {
		t.Fatal("the checker found nothing in the revision-4 table; either it was fixed or the checker is blind")
	}
}

// R4 with its flaws removed one layer at a time, to see what the next layer
// holds. The first finding of each property hides the others behind it.
func r4AbortFirst(f Facts) Decision {
	if (f.AbortIntent && f.A.Boot == OldRole) || f.A.Left == f.Rec.E+1 {
		if d := r4abort(f, true); d.Kind == DecDo {
			return d
		}
	}
	return NextR4(f)
}

func r4RefusalsAndAbortFirst(f Facts) Decision {
	if d, bad := nextRefusal(f); bad {
		return d
	}
	return r4AbortFirst(f)
}

func TestNextR4LayersBehindTheFirstFindings(t *testing.T) {
	for _, v := range []struct {
		name string
		fn   NextFn
	}{
		{"NextR4 with the abort evaluated before the table (seat 2 MUST 1)", r4AbortFirst},
		{"NextR4 with the refusals and the abort evaluated first (MUST 1 and MUST 5)", r4RefusalsAndAbortFirst},
	} {
		logReport(t, v.name, exploreO(v.fn, opts{maxFaults: 2}))
	}
}

// nextClearsIntent is Next with revision 5's last abort step: once home is back
// on node B the intent is deleted. The forward rows must then not match the
// finished abort (claim home at e+2 with the left marker still e), so a row
// for it comes before them.
func nextClearsIntent(f Facts) Decision {
	d := Next(f)
	if d.Kind == DecDone && f.AbortIntent && f.B.Copy.Claim.is(SiteB, f.Rec.E+2, PhaseHome) {
		return do(ClearAbort())
	}
	if !f.AbortIntent && f.B.Copy.Claim.is(SiteB, f.Rec.E+2, PhaseHome) {
		if _, bad := nextRefusal(f); !bad {
			g := f
			g.AbortIntent = true
			return Next(g) // the same restore-and-done rows
		}
	}
	return d
}

func TestIntentDeletedAtTheEndOfTheAbort(t *testing.T) {
	r := explore(nextClearsIntent)
	logReport(t, "Next with the abort intent deleted at the end (revision 5, A8)", r)
	for _, p := range r.Order {
		t.Errorf("violates %s", r.V[p])
	}
}

var sem = make(chan struct{}, 3)

func TestMutantsAreCaught(t *testing.T) {
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			r := exploreO(m.fn, opts{maxFaults: 1, full: true, stopAtFirst: true})
			<-sem
			if len(r.V) == 0 {
				t.Fatalf("mutant %q survived: no property was violated in %d states", m.name, r.States)
			}
			var props []string
			props = append(props, r.Order...)
			t.Logf("caught by %v; first: %s", props, r.V[r.Order[0]])
		})
	}
}

func TestNextIsTotalAndRefusalsCarryInstructions(t *testing.T) {
	for r := ReasonEpochRange; r <= ReasonUnmatched; r++ {
		if instructions[r] == "" {
			t.Errorf("reason %v has no instruction", r)
		}
	}
	// the start state is not a refusal and not done
	if d := Next(Start()); d.Kind != DecDo || len(d.Script) != 1 {
		t.Fatalf("Next(Start()) = %+v, want one action", d)
	}
}

func TestNextModelCheckFiveFaults(t *testing.T) {
	if testing.Short() {
		t.Skip("five reboots or crashes per path: skipped with -short")
	}
	r := exploreN(Next, 5)
	logReport(t, "Next with up to 5 reboots/crashes per path", r)
	for _, p := range r.Order {
		t.Errorf("Next violates %s", r.V[p])
	}
}

// TestNextModelCheckSevenFaults is run by hand (about 50 million states):
// HOMESWITCH_SEVEN=1 go test -run SevenFaults -v ./internal/homeswitch
func TestNextModelCheckSevenFaults(t *testing.T) {
	if os.Getenv("HOMESWITCH_SEVEN") == "" {
		t.Skip("set HOMESWITCH_SEVEN=1 to explore seven reboots or crashes per path")
	}
	r := exploreN(Next, 7)
	logReport(t, "Next with up to 7 reboots/crashes per path", r)
	for _, p := range r.Order {
		t.Errorf("Next violates %s", r.V[p])
	}
}
