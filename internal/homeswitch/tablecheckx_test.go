package homeswitch

// The checker of the extended model (tablesx.go). Its adversary: any of the
// seven operations on either host at any time with any record ever printed (the
// rows are keyed by the handoff state, not by the host); a kill after any step
// of any operation (so before the next); a reboot of either host at any point,
// which boots what A.4 says; the units of either host started again at any
// time, by a timer, a socket or a person, as far as their conditions let them
// (a start of any writer pulls the state's mount); a virtual machine started by
// a controller that is running; a process that opens a file under the state
// while it is mounted writable, and that writes through its descriptor
// whatever the read-only flag says, as long as the state stays mounted; the
// sites row flipped by hand; an acknowledged client write; node A or B away for
// any span (the absence of operations on it). The normal edges also carry the
// moves that are no fault: a maintenance unit finishing, the lead stopping the
// computers or a holder by hand, the owner deleting a host's old state, the host
// module writing a fresh host's first handoff file. Not modelled, as the
// document says: a forged record, and a host whose handoff file is lost or
// rolled back (a host without one refuses everything: tested, not explored).

import (
	"fmt"
	"strings"
)

func xHostName(isA bool) string { return tHostName(isA) }

var xAllOps = []TOp{TOpSeal, TOpRelease, TOpRestore, TOpStepDown, TOpReceive, TOpTake, TOpDecline, TOpMove, TOpUnmove}

type xtrans struct {
	label func() string
	to    XW
	kind  tedgeKind
	viol  string // a violation of 6b or 6c by the step this transition executed
}

// firstWrite is the index of a script's first durable write.
func firstWrite(sc []XStep) int {
	for i := range sc {
		if sc[i].Wr {
			return i
		}
	}
	return len(sc)
}

// xStepCheck is properties 6b and 6c for one executed step: pre and post are the
// worlds before and after, idx the step's place in its script.
func xStepCheck(t *XTables, pre, post *XW, isA bool, scr uint8, idx uint8, ran string, hadQ bool) string {
	if ran == "" || ran == "reprint" {
		return ""
	}
	p, q := pre.host(isA), post.host(isA)
	n := xHostName(isA)
	sc := t.Scripts[scr]
	// 6b: A.7, each step with a named proof runs only when the proof holds in the world
	bad := ""
	switch ran {
	case "s5":
		if p.Wr || p.Mnt || p.Hold {
			bad = "the flag was set while a writer, a holder or the mount was not proven gone"
		}
	case "k5":
		if p.Ctl != ctlNone || p.Vm != 0 {
			bad = "the commit was written with a controller or a computer not proven gone"
		}
	case "k7b":
		if p.Vm != 0 || p.Ctl == ctlSite {
			bad = "the switch ran with the old controller or a computer not proven gone"
		}
	case "k12":
		if p.Vm != 0 {
			bad = "the controller was restarted with a computer not proven gone"
		}
	case "k10b":
		if q.Hme && !p.Hme && q.Wr {
			bad = "the private server adopted home while a writer was running"
		}
	case "v6", "k1":
		if p.PG {
			bad = "W was read with the private server not proven gone"
		}
	case "m3":
		if p.Wr || p.Hold || !p.Ov {
			bad = "S0 was taken with a writer or a holder not proven gone, or the old trees not overmounted"
		}
	case "m11":
		if p.Ctr != p.S0c || p.Hold || !p.Ov {
			bad = "the commit was written with a write to an old tree since S0, or a holder, not excluded"
		}
	case "m12b", "m12bu":
		if p.Wr && p.Cur == sysHome {
			bad = "the switch ran with a writer on the old layout"
		}
	case "x2":
		if p.PG {
			bad = "W was deleted with the private server not proven gone"
		}
	case "n2":
		if p.Wex && !q.Wex && p.Mnt {
			bad = "the writable state was deleted while mounted"
		}
	}
	if bad != "" {
		return fmt.Sprintf("6b: step %s on node %s: %s (A.7)", ran, n, bad)
	}
	fw := firstWrite(sc)
	if int(idx) > fw && ran != "Q" && qIndex(sc) >= 0 {
		if p.Mt {
			return fmt.Sprintf("6b: step %s on node %s proceeded with a maintenance unit running (Q's proof)", ran, n)
		}
		if !hadQ {
			return fmt.Sprintf("6c: step %s on node %s ran before step Q", ran, n)
		}
	}
	return ""
}

// isStopStep: the steps that stop the gate and prove it (s2, k10b, m1): a dependent that is slow matters only just before one.
func isStopStep(n string) bool { return n == "s2" || n == "k10b" || n == "m1" }

func xTransitions(t *XTables, w XW) []xtrans {
	var out []xtrans
	XCurrent = t
	add := func(l string, w2 XW, k tedgeKind) { out = append(out, xtrans{lbl(l), w2, k, ""}) }
	for _, isA := range []bool{false, true} {
		hn := xHostName(isA)
		h := w.host(isA)
		if r := w.run(isA); r.On {
			name := t.Scripts[r.Scr][r.Step].Name
			w2 := w
			_, ran := t.advanceN(&w2, isA, false)
			out = append(out, xtrans{lbl(hn + ": step " + name), w2, ekNormal, xStepCheck(t, &w, &w2, isA, r.Scr, r.Step, ran, r.Q)})
			w3 := w
			*w3.run(isA) = XRun{}
			add("kill "+hn, w3, ekFault)
		} else {
			recs := append([]TRec{{}}, w.Bagged()...)
			for _, op := range xAllOps {
				for _, rec := range recs {
					for _, row := range t.accept(&w, isA, op, rec) {
						w2 := w
						ok, ran := t.beginN(&w2, isA, row, rec)
						if !ok {
							continue
						}
						first := row.Start
						if q := qIndex(t.Scripts[row.Scr]); q >= 0 && row.Start > 0 {
							first = uint8(q)
						}
						op, rec := op, rec
						out = append(out, xtrans{func() string { return fmt.Sprintf("%s: %s with %s", hn, op, rec) }, w2, ekNormal, xStepCheck(t, &w, &w2, isA, row.Scr, first, ran, false)})
					}
				}
			}
		}
		wr := w
		t.Boot(&wr, isA)
		if wr != w {
			if t.W1 && h.Cur != h.Prof {
				// a generation other than the default is running (chosen at the boot menu, or the entry written and the units not
				// yet switched): the person's reboot into the default is the way out, an ordinary edge
				add("reboot "+hn+" into the default generation", wr, ekNormal)
			} else {
				add("reboot "+hn, wr, ekFault)
			}
		}
		wu := w
		t.startUnits(&wu, isA)
		if wu != w {
			add("start the units of "+hn, wu, ekFault)
		}
		if h.Wr && !h.Ov && int(w.Writes) < t.MaxWrites {
			wc := w
			wc.clientWrite(isA, false)
			add("client write on "+hn, wc, ekClient)
		}
		if h.Lay == layDirs && !h.Ov && !h.Hold {
			wo := w
			wo.host(isA).Hold = true
			add("a process outside every unit opens a file under an old tree on "+hn, wo, ekFault)
		}
		if r := w.run(isA); h.Wr && !h.Stuck && r.On && isStopStep(t.Scripts[r.Scr][r.Step].Name) {
			ws := w
			ws.host(isA).Stuck = true
			add("a dependent of the gate on "+hn+" is slow to stop", ws, ekFault)
		}
		if h.Stuck {
			wn := w
			wn.host(isA).Stuck = false
			add("the slow dependent of the gate on "+hn+" settles", wn, ekNormal)
		}
		if t.W1 {
			wb := w
			hb := wb.host(isA)
			*wb.run(isA) = XRun{}
			hb.Wr, hb.Ctl, hb.Mt, hb.Vm, hb.Hold, hb.Ov, hb.Stuck, hb.Mnt = false, ctlNone, false, 0, false, false, false, false
			if hb.Cur == sysHome {
				hb.Cur = sysNew
			} else if hb.Cur == sysNew {
				hb.Cur = sysHome
			}
			if hb.Cur != h.Cur {
				t.startUnits(&wb, isA)
				add("reboot "+hn+" into the other generation, chosen at the boot menu", wb, ekFault)
			}
		}
		if !t.W1 && h.Wex && h.Mnt && !h.RO && !h.Hold {
			wo := w
			wo.host(isA).Hold = true
			add("a process outside the gate opens a file under the state on "+hn, wo, ekFault)
		}
		if h.Hold {
			if int(w.Writes) < t.MaxWrites {
				wc := w
				wc.clientWrite(isA, h.Lay == layDirs)
				add("the holder on "+hn+" writes through its descriptor", wc, ekClient)
			}
			wx := w
			wx.host(isA).Hold = false
			add("the holder on "+hn+" exits", wx, ekNormal)
		}
		if h.Mt {
			wm := w
			wm.host(isA).Mt = false
			add("a maintenance unit on "+hn+" finishes", wm, ekNormal)
		}
		if h.Hme && h.Wex && h.Wsrc != 0 {
			wf := w
			wf.host(isA).Hme = false
			add("the sites row on "+hn+" is flipped by hand", wf, ekFault)
		}
		if h.Ctl != ctlNone && int(h.Vm) < t.MaxVm && (t.VmStart == nil || t.VmStart(&w, isA)) {
			wv := w
			wv.host(isA).Vm++
			add("a controller on "+hn+" starts a computer", wv, ekFault)
		}
		if h.Vm > 0 {
			wq := w
			wq.host(isA).Vm = 0
			add("the lead stops the computers on "+hn+" by hand", wq, ekNormal)
		}
		if t.ModuleFile && !h.Hx && !h.Wex {
			wm := w
			wm.host(isA).Hx, wm.host(isA).S, wm.host(isA).T = true, TSSite, 0
			add("the host module writes "+hn+"'s first handoff file", wm, ekNormal)
		}
		if t.OwnerDeletes && h.Wex && h.Wsrc == 0 && (h.S == TSSite || h.S == TSDeclined) && !h.Mnt && !w.run(isA).On {
			wd := w
			hd := wd.host(isA)
			hd.Wex, hd.Site, hd.Phase, hd.Epoch, hd.Mk, hd.Ctr, hd.Gen, hd.RO, hd.Left = false, 0, 0, 0, 0, 0, 0, false, 0
			add("the owner deletes "+hn+"'s old state", wd, ekNormal)
		}
	}
	return out
}

// xSafety returns the property the transition from prev to w breaks, or "".
func xSafety(t *XTables, prev, w *XW) string {
	if a5Gate(w, false) && a5Gate(w, true) {
		return "two homes: the gate's expression is true on both hosts"
	}
	if w.B.Wr && w.A.Wr {
		return "two homes: writers run on both hosts"
	}
	for _, isA := range []bool{false, true} {
		h, p := w.host(isA), prev.host(isA)
		n := xHostName(isA)
		if h.Wr && h.ctr() != w.Acked {
			return fmt.Sprintf("an acknowledged write is lost: node %s serves with a state that lacks it", n)
		}
		if h.T < p.T {
			return "a token fell"
		}
		if a5Gate(w, isA) && (h.S == TSCommitted || h.S == TSMending) && h.Wsrc != h.Fid {
			return fmt.Sprintf("node %s's gate is true but its state is not a snapshot of the received copy of its final", n)
		}
		// no actor starts where A.5 says none may
		if h.Wr && !p.Wr && !a5Gate(w, isA) {
			return fmt.Sprintf("a writer of the state started on node %s where A.5 says none may", n)
		}
		if h.Ctl == ctlHome && p.Ctl != ctlHome && !a5FenceCtl(w, isA) {
			return fmt.Sprintf("the home controller started on node %s where A.5 says none may", n)
		}
		if h.Ctl == ctlSite && p.Ctl != ctlSite && !a5SiteCtl(w, isA) {
			return fmt.Sprintf("the site controller started on node %s where A.5 says none may", n)
		}
		if h.Mt && !p.Mt && !a5Maint(w, isA) {
			return fmt.Sprintf("a maintenance unit started on node %s where A.5 says none may", n)
		}
		// 6a: a running controller starts a computer only when VM_START holds at that instant, with no operation holding the lock
		if h.Vm > p.Vm && !(!prev.run(isA).On && a5VmStart(prev, isA)) {
			return fmt.Sprintf("6a: a computer was started on node %s by a running controller where VM_START is false or an operation held the lock", n)
		}
		// 6d: in a finished state nothing runs whose expression is false
		switch h.S {
		case TSHome, TSSealed, TSReleased, TSSite, TSReceived, TSDeclined:
			if !w.run(isA).On {
				switch {
				case h.Wr && !a5Gate(w, isA):
					return fmt.Sprintf("6d: a writer of the state runs on node %s in the finished state %s where GATE is false", n, h.S)
				case h.Ctl == ctlHome && !a5FenceCtl(w, isA):
					return fmt.Sprintf("6d: the home controller runs on node %s in the finished state %s where its condition is false", n, h.S)
				case h.Ctl == ctlSite && !a5SiteCtl(w, isA):
					return fmt.Sprintf("6d: the site controller runs on node %s in the finished state %s where SITE_CONTROLLER is false", n, h.S)
				case h.Mt && !a5Maint(w, isA):
					return fmt.Sprintf("6d: a maintenance unit runs on node %s in the finished state %s where MAINTENANCE is false", n, h.S)
				}
			}
		}
		// property 6 in its first wording (the earlier fixtures): whenever no operation holds the host's lock, what runs on it runs only if its expression is true
		if t.LegacyP6 && !w.run(isA).On {
			switch {
			case h.Wr && !a5Gate(w, isA):
				return fmt.Sprintf("property 6: a writer of the state runs on node %s in %s, where GATE is false and no operation holds the lock", n, h.S)
			case h.Ctl == ctlHome && !a5FenceCtl(w, isA):
				return fmt.Sprintf("property 6: the home controller runs on node %s in %s, where its condition is false and no operation holds the lock", n, h.S)
			case h.Ctl == ctlSite && !a5SiteCtl(w, isA):
				return fmt.Sprintf("property 6: the site controller runs on node %s in %s, where SITE_CONTROLLER is false and no operation holds the lock", n, h.S)
			case h.Mt && !a5Maint(w, isA):
				return fmt.Sprintf("property 6: a maintenance unit runs on node %s in %s, where MAINTENANCE is false and no operation holds the lock", n, h.S)
			}
		}
		// window 1: at every moment (so after every kill and every reboot) at most one layout is the
		// one writers can run on, it holds every write accepted so far, and a finished home has exactly its own
		if h.Lay != layNone {
			set := w1Layouts(t, w, isA)
			if set[layDirs] && set[laySubvol] {
				return fmt.Sprintf("w1: writers can run on both layouts on node %s", n)
			}
			if set[layDirs] && h.Ctr != w.Acked {
				return fmt.Sprintf("w1: writers can run on the old directories of node %s and they lack an accepted write", n)
			}
			if set[laySubvol] && h.WCtr != w.Acked {
				return fmt.Sprintf("w1: writers can run on the subvolume of node %s and it lacks an accepted write", n)
			}
			if h.S == TSHome && !w.run(isA).On {
				if (h.Lay == layDirs && !set[layDirs]) || (h.Lay == laySubvol && !set[laySubvol]) {
					return fmt.Sprintf("w1: node %s is home on layout %d and writers cannot run on that layout", n, h.Lay)
				}
				if h.S0x || h.S1x || h.Ov || h.PG || (h.Lay == layDirs && h.WW) || (h.Lay == laySubvol && !h.WW) {
					return fmt.Sprintf("w1: node %s is home and not clean: snapshots %v %v, overmounts %v, private server %v, W %v", n, h.S0x, h.S1x, h.Ov, h.PG, h.WW)
				}
			}
		}
		// nothing orphaned
		inReceive := h.S == TSReceiving || h.S == TSClearing || h.S == TSReceived || h.S == TSDeclining || h.S == TSTaking || h.S == TSUntaking || h.S == TSCommitted || h.S == TSMending
		if h.Wex && h.Wsrc != 0 && inReceive && !h.Wnamed {
			return fmt.Sprintf("an orphan: node %s's writable state exists and the handoff file does not name it", n)
		}
		if h.PG && !h.PGnamed {
			return fmt.Sprintf("an orphan: node %s's private server runs and the handoff file does not name it", n)
		}
		if h.Wex && h.Wsrc != 0 && (h.S == TSSite || h.S == TSDeclined) {
			return fmt.Sprintf("an orphan: node %s's writable state is left behind in a state that cannot remove it", n)
		}
		switch h.S {
		case TSReceiving, TSReceived, TSTaking, TSUntaking, TSCommitted, TSMending:
			if h.Decl > 0 && h.T == h.Decl {
				return fmt.Sprintf("node %s is in a state for a token it declined", n)
			}
		}
	}
	return ""
}

func xNoRuns(w *XW) bool { return !w.RB.On && !w.RA.On }

// xHomeOf returns the host that is home and serving, and whether exactly one is.
func xGoal(w *XW) (home bool, isA bool) {
	if !xNoRuns(w) {
		return false, false
	}
	for _, a := range []bool{false, true} {
		h, o := w.host(a), w.host(!a)
		if h.S == TSHome && h.Wr && !o.Wr && (!o.Hx || o.S == TSSite || o.S == TSDeclined || o.S == TSReleased || o.S == TSSteppingDown) {
			return true, a
		}
	}
	return false, false
}

func xGoalAny(w *XW) bool { ok, _ := xGoal(w); return ok }

// xClean: exactly one home, and the other host holds no leftover of a receive.
func xClean(w *XW) bool {
	ok, a := xGoal(w)
	if !ok {
		return false
	}
	o := w.host(!a)
	if h := w.host(a); h.Lay != layNone && (h.S0x || h.S1x || h.Ov || h.PG || (h.Lay == layDirs && h.WW) || (h.Lay == laySubvol && !h.WW)) {
		return false
	}
	return !o.PG && !(o.Wex && o.Wsrc != 0)
}

// xSwitched: a clean home whose state is a received copy: a switch completed.
func xSwitched(w *XW) bool {
	ok, a := xGoal(w)
	return ok && xClean(w) && w.host(a).Wsrc != 0
}

// xRetriable: a clean home with its original state and an attempt to spare.
func xRetriable(t *XTables, w *XW) bool {
	ok, a := xGoal(w)
	return ok && xClean(w) && w.host(a).Wsrc == 0 && int(w.Seals) < t.MaxSeals
}

func xAmbiguous(t *XTables, w *XW) string {
	for _, p := range t.Prog {
		for _, isA := range []bool{false, true} {
			if w.host(isA).S != p.S || w.run(isA).On {
				continue
			}
			any := func(op TOp) bool {
				if op == TOpNone {
					return false
				}
				for _, r := range append([]TRec{{}}, w.Bagged()...) {
					if len(t.accept(w, isA, op, r)) > 0 {
						return true
					}
				}
				return false
			}
			rr, uu := any(p.Rerun), any(p.Undo)
			if rr && uu {
				return fmt.Sprintf("%s in %s accepts both %s and %s", xHostName(isA), p.S, p.Rerun, p.Undo)
			}
			if !rr && !uu {
				return fmt.Sprintf("%s in %s accepts neither %s nor %s", xHostName(isA), p.S, p.Rerun, p.Undo)
			}
		}
	}
	return ""
}

type XViolation struct {
	Kind  string
	Trace []string
	End   XW
}

type XResult struct {
	T            *XTables
	States       int
	Edges        int
	Violations   map[string]*XViolation
	Wedged       int
	Dead         int
	FirstWedge   *XViolation
	NoRetry      int
	FirstNoRetry *XViolation
	Ambiguous    *XViolation
	ids          map[XW]int32
	canReach     []bool
	canSwitch    []bool
	states       []XW
}

func (r *XResult) wedged(w XW) bool { id, ok := r.ids[w]; return ok && !r.canReach[id] }
func (r *XResult) noRetry(w XW) bool {
	id, ok := r.ids[w]
	return ok && xRetriable(r.T, &w) && !r.canSwitch[id]
}

func (r *XResult) String() string {
	return fmt.Sprintf("%s: %d states, %d edges, %d wedged, %d dead, %d cannot retry, %d safety kinds", r.T.Name, r.States, r.Edges, r.Wedged, r.Dead, r.NoRetry, len(r.Violations))
}

func xKeys(m map[string]*XViolation) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func xCheck(t *XTables, limit int) *XResult {
	XCurrent = t
	res := &XResult{T: t, Violations: map[string]*XViolation{}, ids: map[XW]int32{}}
	init := XStart()
	if t.Init != nil {
		init = t.Init()
	}
	states := []XW{init}
	parent := []int32{0}
	label := []string{""}
	bad := []bool{false}
	res.ids[init] = 0
	adjStart := []int32{}
	var adj []int32
	trace := func(id int32) []string { return tTraceOf(parent, label, id) }
	for i := 0; i < len(states); i++ {
		w := states[i]
		adjStart = append(adjStart, int32(len(adj)))
		if bad[i] {
			continue
		}
		if m := xAmbiguous(t, &w); m != "" && res.Ambiguous == nil {
			res.Ambiguous = &XViolation{Kind: m, Trace: trace(int32(i)), End: w}
		}
		for _, tr := range xTransitions(t, w) {
			id, seen := res.ids[tr.to]
			if !seen {
				if len(states) >= limit {
					panic(fmt.Sprintf("state space over the limit %d", limit))
				}
				id = int32(len(states))
				res.ids[tr.to] = id
				states = append(states, tr.to)
				parent = append(parent, int32(i))
				label = append(label, tr.label())
				m := xSafety(t, &w, &tr.to)
				if m == "" {
					m = tr.viol
				}
				hard := strings.Contains(m, "two homes") || strings.Contains(m, "lost") || strings.Contains(m, "token fell")
				bad = append(bad, hard)
				if m != "" && res.Violations[m] == nil {
					res.Violations[m] = &XViolation{Kind: m, Trace: trace(id), End: tr.to}
				}
			}
			res.Edges++
			if tr.kind == ekNormal {
				adj = append(adj, id)
			}
		}
	}
	adjStart = append(adjStart, int32(len(adj)))
	n := len(states)
	res.States = n
	res.states = states
	reverse := func(isGoal func(*XW) bool) []bool {
		indeg := make([]int32, n+1)
		for i := 0; i < n; i++ {
			for _, j := range adj[adjStart[i]:adjStart[i+1]] {
				indeg[j+1]++
			}
		}
		for i := 0; i < n; i++ {
			indeg[i+1] += indeg[i]
		}
		radj := make([]int32, len(adj))
		fill := append([]int32(nil), indeg[:n]...)
		for i := 0; i < n; i++ {
			for _, j := range adj[adjStart[i]:adjStart[i+1]] {
				radj[fill[j]] = int32(i)
				fill[j]++
			}
		}
		reach := make([]bool, n)
		var q []int32
		for i := 0; i < n; i++ {
			if isGoal(&states[i]) {
				reach[i] = true
				q = append(q, int32(i))
			}
		}
		for len(q) > 0 {
			j := q[0]
			q = q[1:]
			for _, i := range radj[indeg[j]:indeg[j+1]] {
				if !reach[i] {
					reach[i] = true
					q = append(q, i)
				}
			}
		}
		return reach
	}
	res.canReach = reverse(xClean)
	res.canSwitch = reverse(xSwitched)
	for i := 0; i < n; i++ {
		if !res.canReach[i] {
			res.Wedged++
			if res.FirstWedge == nil {
				res.FirstWedge = &XViolation{Kind: "wedge: no sequence of operations reaches exactly one clean home", Trace: trace(int32(i)), End: states[i]}
			}
		}
		if xRetriable(t, &states[i]) && !res.canSwitch[i] {
			res.NoRetry++
			if res.FirstNoRetry == nil {
				res.FirstNoRetry = &XViolation{Kind: "no retry: a host is home with its original state, the other is idle and clean, an attempt remains, and the switch can never complete", Trace: trace(int32(i)), End: states[i]}
			}
		}
		if adjStart[i] == adjStart[i+1] && !xClean(&states[i]) && !bad[i] {
			res.Dead++
		}
	}
	return res
}

// xReach: from w, can fault-free operations reach exactly one clean home?
func xReach(t *XTables, w XW, limit int) bool {
	XCurrent = t
	seen := map[XW]bool{w: true}
	q := []XW{w}
	for len(q) > 0 && len(seen) < limit {
		x := q[0]
		q = q[1:]
		if xClean(&x) {
			return true
		}
		for _, tr := range xTransitions(t, x) {
			if tr.kind == ekNormal && !seen[tr.to] {
				seen[tr.to] = true
				q = append(q, tr.to)
			}
		}
	}
	return false
}
