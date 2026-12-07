package homeswitch

// The checker of section 4.7: a breadth-first exploration of every state the
// adversary can tReach, and the properties checked on it. The adversary is an
// operator who may run any operation on either host at any time with any
// record ever printed (the bag only grows and is never forgotten), a kill of a
// running operation after any of its steps, a reboot of either host at any
// point, and, being able to stay away from a host for any span, a partition
// (which is only the absence of operations on one host, and so needs no
// transition of its own). Not modelled, as the document says: a forged record,
// and a host whose handoff file is lost or rolled back.

import (
	"fmt"
	"strings"
)

type tedgeKind uint8

const (
	ekNormal tedgeKind = iota
	ekFault            // kill or reboot
	ekClient           // an acknowledged client write
)

type ttrans struct {
	label func() string
	to    TW
	kind  tedgeKind
}

func lbl(s string) func() string { return func() string { return s } }

func tHostName(isA bool) string {
	if isA {
		return "A"
	}
	return "B"
}

func tHostOps(isA bool) []TOp {
	if isA {
		return []TOp{TOpReceive, TOpTake, TOpDecline}
	}
	return []TOp{TOpSeal, TOpRelease, TOpRestore, TOpStepDown}
}

// tTransitions are every successor of w.
func tTransitions(t *Tables, w TW) []ttrans {
	var out []ttrans
	for _, isA := range []bool{false, true} {
		hn := tHostName(isA)
		if w.run(isA).On {
			w2 := w
			t.advance(&w2, isA)
			out = append(out, ttrans{lbl(hn + ": step"), w2, ekNormal})
			w3 := w
			*w3.run(isA) = TRun{}
			out = append(out, ttrans{lbl("kill " + hn), w3, ekFault})
		} else {
			recs := append([]TRec{{}}, w.Bagged()...)
			for _, op := range tHostOps(isA) {
				for _, rec := range recs {
					cs := t.acceptAll(&w, isA, op, rec)
					for _, c := range cs {
						w2 := w
						t.start(&w2, isA, c, rec)
						op, rec, c, multi := op, rec, c, len(cs) > 1
						out = append(out, ttrans{func() string {
							l := fmt.Sprintf("%s: %s with %s", hn, op, rec)
							if multi {
								l += " [" + c.Note + "]"
							}
							return l
						}, w2, ekNormal})
					}
				}
			}
		}
		wr := w
		t.Boot(&wr, isA)
		if wr != w {
			out = append(out, ttrans{lbl("reboot " + hn), wr, ekFault})
		}
		h := w.host(isA)
		if h.W && int(w.Writes) < t.MaxWrites {
			wc := w
			hc := wc.host(isA)
			hc.Ctr++
			if !isA {
				hc.Gen++
			}
			wc.Acked = hc.Ctr
			wc.Writes++
			out = append(out, ttrans{lbl("client write on " + hn), wc, ekClient})
		}
	}
	return out
}

// tSafety returns the property a transition from prev to w breaks, or "".
func tSafety(prev, w *TW) string {
	switch {
	case w.B.W && w.A.W:
		return "two homes: writers run on both hosts"
	case w.B.W && w.B.Ctr != w.Acked:
		return "an acknowledged write is lost: node B serves with a state that lacks it"
	case w.A.W && w.A.Ctr != w.Acked:
		return "an acknowledged write is lost: node A serves with a state that lacks it"
	case w.B.T < prev.B.T || w.A.T < prev.A.T:
		return "a token fell"
	}
	switch w.A.S {
	case TSReceiving, TSReceived, TSTaking, TSCommitted, TSHome:
		if w.MaxDecl > 0 && w.A.T == w.MaxDecl {
			return "node A is in a state for a token it declined"
		}
	}
	return ""
}

func tGoal(w *TW) bool {
	if w.RB.On || w.RA.On {
		return false
	}
	if w.B.S == TSHome && w.B.W && (w.A.S == TSSite || w.A.S == TSDeclined) && !w.A.W {
		return true // node B home, node A never committed
	}
	if w.A.S == TSHome && w.A.W && !w.B.W && (w.B.S == TSReleased || w.B.S == TSSteppingDown || w.B.S == TSSite) {
		return true // node A home, node B inert
	}
	return false
}

// tAmbiguous reports an in-progress state that accepts both its rerun and its
// inverse, or neither.
func tAmbiguous(t *Tables, w *TW) string {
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
					if len(t.acceptAll(w, isA, op, r)) > 0 {
						return true
					}
				}
				return false
			}
			rr, uu := any(p.Rerun), any(p.Undo)
			if rr && uu {
				return fmt.Sprintf("%s in %s accepts both %s and %s", tHostName(isA), p.S, p.Rerun, p.Undo)
			}
			if !rr && !uu {
				return fmt.Sprintf("%s in %s accepts neither %s nor %s", tHostName(isA), p.S, p.Rerun, p.Undo)
			}
		}
	}
	return ""
}

type TViolation struct {
	Kind  string
	Trace []string
	End   TW
}

type TCheckResult struct {
	T          *Tables
	States     int
	Edges      int
	Violations map[string]*TViolation
	Wedged     int
	Dead       int
	FirstWedge *TViolation
	ids        map[TW]int32
	canReach   []bool
	Ambiguous  *TViolation
	MultiCell  *TViolation // an (operation, record) that two cells answer: a table that leaves a choice
}

func (r *TCheckResult) wedged(w TW) bool {
	id, ok := r.ids[w]
	return ok && !r.canReach[id]
}

func tTraceOf(parent []int32, label []string, id int32) []string {
	var tr []string
	for i := id; i > 0; i = parent[i] {
		tr = append(tr, label[i])
	}
	for i, j := 0, len(tr)-1; i < j; i, j = i+1, j-1 {
		tr[i], tr[j] = tr[j], tr[i]
	}
	return tr
}

// TCheck explores every reachable state of the tables and reports every kind
// of violation with its shortest trace, then every state from which no
// sequence of fault-free operations reaches exactly one home.
func TCheck(t *Tables, limit int) *TCheckResult {
	res := &TCheckResult{T: t, Violations: map[string]*TViolation{}, ids: map[TW]int32{}}
	init := TStart()
	states := []TW{init}
	parent := []int32{0}
	label := []string{""}
	res.ids[init] = 0
	adjStart := []int32{}
	bad := []bool{false}
	var adj []int32
	note := func(kind string, id int32) {
		if res.Violations[kind] == nil {
			res.Violations[kind] = &TViolation{Kind: kind, Trace: tTraceOf(parent, label, id), End: states[id]}
		}
	}
	for i := 0; i < len(states); i++ {
		w := states[i]
		adjStart = append(adjStart, int32(len(adj)))
		if bad[i] {
			continue // a state that broke a safety property is reported, not explored from
		}
		if m := tAmbiguous(t, &w); m != "" && res.Ambiguous == nil {
			res.Ambiguous = &TViolation{Kind: m, Trace: tTraceOf(parent, label, int32(i)), End: w}
		}
		if res.MultiCell == nil {
			for _, isA := range []bool{false, true} {
				if w.run(isA).On {
					continue
				}
				for _, op := range tHostOps(isA) {
					for _, rec := range append([]TRec{{}}, w.Bagged()...) {
						if len(t.acceptAll(&w, isA, op, rec)) > 1 {
							res.MultiCell = &TViolation{Kind: fmt.Sprintf("%s %s with %s is answered by more than one cell", tHostName(isA), op, rec), Trace: tTraceOf(parent, label, int32(i)), End: w}
						}
					}
				}
			}
		}
		for _, tr := range tTransitions(t, w) {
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
				m := tSafety(&w, &tr.to)
				// the structural property (a state for a declined token) is reported but not a
				// reason to stop exploring: the harm it leads to is what the others find
				bad = append(bad, m != "" && !strings.Contains(m, "declined"))
				if m != "" {
					note(m, id)
				}
			}
			res.Edges++
			if tr.kind == ekNormal {
				adj = append(adj, id)
			}
		}
	}
	adjStart = append(adjStart, int32(len(adj)))
	res.States = len(states)
	// reverse reachability to a tGoal over the fault-free edges
	n := len(states)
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
	res.canReach = make([]bool, n)
	var queue []int32
	for i := 0; i < n; i++ {
		if tGoal(&states[i]) {
			res.canReach[i] = true
			queue = append(queue, int32(i))
		}
	}
	for len(queue) > 0 {
		j := queue[0]
		queue = queue[1:]
		for _, i := range radj[indeg[j]:indeg[j+1]] {
			if !res.canReach[i] {
				res.canReach[i] = true
				queue = append(queue, i)
			}
		}
	}
	for i := 0; i < n; i++ {
		if !res.canReach[i] {
			res.Wedged++
			if res.FirstWedge == nil {
				res.FirstWedge = &TViolation{Kind: "wedge: no sequence of operations reaches exactly one home", Trace: tTraceOf(parent, label, int32(i)), End: states[i]}
			}
		}
		if adjStart[i] == adjStart[i+1] && !tGoal(&states[i]) {
			res.Dead++
		}
	}
	return res
}

func (r *TCheckResult) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d states, %d edges, %d wedged, %d dead, %d tSafety kinds", r.T.Name, r.States, r.Edges, r.Wedged, r.Dead, len(r.Violations))
	return b.String()
}

// tReach reports whether, from w, some sequence of fault-free operations
// reaches exactly one home, searching at most limit states.
func tReach(t *Tables, w TW, limit int) bool {
	seen := map[TW]bool{w: true}
	q := []TW{w}
	for len(q) > 0 && len(seen) < limit {
		x := q[0]
		q = q[1:]
		if tGoal(&x) {
			return true
		}
		for _, tr := range tTransitions(t, x) {
			if tr.kind == ekNormal && !seen[tr.to] {
				seen[tr.to] = true
				q = append(q, tr.to)
			}
		}
	}
	return false
}
