//go:build unix

package handoff

// The sweeps of the review of the born-read-only move (seat 1's sweeps, in the house style): each write verb is cut
// before every file operation, with both crash modes, from equal roots and from roots one apart in both directions;
// after every cut, and after every single-copy loss, the decision reader, the gate, unmove-begin, settle and
// restore-handoff are each asked on a clone of the disk, and the answers must be the safe ones.
//
//   TestRestoreCutEveryOperation  restore-handoff cut between every operation, rerun: three copies, the roots at
//                                 the third copy's sequence plus one, byte for byte what the rerun expects.
//   TestSettleSweep               settle from equal roots, root 1 ahead, root 2 ahead (a fixed root order fails it).
//   TestCommitSweep               commit, the same starts.
//   TestUnmoveBeginSweep          unmove-begin, the same starts.
//   TestLoneHomeRootUnmove        unmove-begin on home of layout dirs with one root torn or absent: owner-repair.

import (
	"bytes"
	"fmt"
	"testing"
)

func swPaths() Paths { p := testPaths(); p.State = probeThird; return p }

func swStore(m FS) *Store { return &Store{FS: m, P: swPaths(), Me: me, LockFile: tlPath} }

func swFacts() *fakeFacts {
	f := okRestoreFacts()
	f.claim = Claim{Site: me, Epoch: 3, Phase: "home"}
	f.mount.WUUID, f.mount.MountedUUID = "0a0a0a0a-0000-4000-8000-00000000000a", "0a0a0a0a-0000-4000-8000-00000000000a"
	f.at = SubvolInfo{UUID: "0a0a0a0a-0000-4000-8000-00000000000a"}
	return f
}

func swPut(t *testing.T, m *MemFS, path string, f File, seq uint64) {
	t.Helper()
	m.Put(path, mustEncode(t, f, seq))
}

func swClone(m *MemFS) *MemFS { return m.Crash(CrashMode{EntriesVolatile: true}) }

// swAnswers is what every reader and verb says about one disk; each verb runs on its own clone.
type swAnswers struct {
	cond                    Condition
	state                   State
	pending                 bool
	both                    bool
	gate                    bool
	unmove, settle, restore error
}

func (a swAnswers) String() string {
	return fmt.Sprintf("%s/%s pending=%v both=%v gate=%v unmove=%v settle=%v restore=%v", a.cond, a.state, a.pending, a.both, a.gate, a.unmove, a.settle, a.restore)
}

func swAsk(m *MemFS) swAnswers {
	var a swAnswers
	r := swStore(m).Read()
	a.cond, a.both = r.Condition, r.BothRoots()
	if r.H != nil {
		a.state, a.pending = r.H.State, r.H.C3Pending
	}
	a.gate, _ = r.Gate()
	_, a.unmove = UnmoveBegin(swStore(swClone(m)), tl, swFacts())
	_, a.settle = Settle(swStore(swClone(m)), tl, swFacts(), "5151515a-0000-4000-8000-0000000000a1")
	_, a.restore = RestoreHandoff(swStore(swClone(m)), tl, swFacts())
	return a
}

// swCheck holds in every disk any sweep reaches.
func swCheck(t *testing.T, where string, m *MemFS, a swAnswers) {
	t.Helper()
	if a.cond == Split {
		t.Errorf("%s: the roots stand two apart: %s", where, a)
	}
	if a.gate {
		r := swStore(m).Read()
		for i := 0; i < 2; i++ {
			if r.Copies[i].State == CopyWhole && r.Copies[i].File.C3Pending {
				t.Errorf("%s: the gate is true with root %d pending: %s", where, i+1, a)
			}
		}
	}
	switch {
	case a.cond == OwnerRepair || a.cond == Split:
		if a.gate || a.unmove == nil || a.settle == nil {
			t.Errorf("%s: no decision reading and a verb or the gate went on: %s", where, a)
		}
	case a.state == StateRelaid:
		if a.unmove == nil {
			t.Errorf("%s: unmove-begin accepted after the commit: %s", where, a)
		}
	}
	if a.state == StateRelaid && a.gate && !a.both {
		t.Errorf("%s: gate on a lone relaid root: %s", where, a)
	}
}

// swLosses runs fn on a clone of post after each single-copy loss (and both roots, and none).
func swLosses(post *MemFS, fn func(loss string, d *MemFS)) {
	for _, loss := range []string{"none", "root 1", "root 2", "third", "both roots"} {
		d := swClone(post)
		switch loss {
		case "root 1":
			d.Del(swPaths().Root1)
		case "root 2":
			d.Del(swPaths().Root2)
		case "third":
			d.Del(probeThird)
		case "both roots":
			d.Del(swPaths().Root1)
			d.Del(swPaths().Root2)
		}
		fn(loss, d)
	}
}

// swStarts are the starts of a sweep: both roots equal, root 1 ahead by one, root 2 ahead by one. old is the file
// the lagging root still holds.
func swStarts(t *testing.T, cur, old File, seq uint64) map[string]func() *MemFS {
	mk := func(s1, s2 uint64, f1, f2 File) func() *MemFS {
		return func() *MemFS {
			m := NewMemFS()
			swPut(t, m, swPaths().Root1, f1, s1)
			swPut(t, m, swPaths().Root2, f2, s2)
			swPut(t, m, probeThird, wqFile(StateMoving, false), 5)
			return m
		}
	}
	return map[string]func() *MemFS{
		"equal":       mk(seq, seq, cur, cur),
		"root1 ahead": mk(seq, seq-1, cur, old),
		"root2 ahead": mk(seq-1, seq, old, cur),
	}
}

// swSweep cuts op before every operation, in both crash modes, and hands each crashed disk to check.
func swSweep(t *testing.T, name string, setup func() *MemFS, op func(*Store) error, check func(where string, post *MemFS)) {
	t.Helper()
	ref := setup()
	if err := op(swStore(ref)); err != nil {
		t.Fatalf("%s: the uncut run: %v", name, err)
	}
	total := ref.Ops()
	for _, vol := range []bool{false, true} {
		for n := 0; n <= total; n++ {
			m := setup()
			m.FailAt(n)
			op(swStore(m))
			check(fmt.Sprintf("%s, cut before op %d of %d, entries volatile=%v", name, n, total, vol), m.Crash(CrashMode{EntriesVolatile: vol}))
		}
	}
}

func TestSettleSweep(t *testing.T) {
	pend, moving := wqFile(StateRelaid, true), wqFile(StateMoving, true)
	// the final bytes: what an uncut settle from the equal start leaves in every copy
	refM := NewMemFS()
	swPut(t, refM, swPaths().Root1, pend, 8)
	swPut(t, refM, swPaths().Root2, pend, 8)
	swPut(t, refM, probeThird, moving, 5)
	if _, err := Settle(swStore(refM), tl, swFacts(), "5151515a-0000-4000-8000-0000000000a1"); err != nil {
		t.Fatal(err)
	}
	want, _ := refM.Get(swPaths().Root1)
	for name, setup := range swStarts(t, pend, moving, 8) {
		swSweep(t, "settle from "+name, setup, func(s *Store) error {
			_, err := Settle(s, tl, swFacts(), "5151515a-0000-4000-8000-0000000000a1")
			return err
		}, func(where string, post *MemFS) {
			third, _ := post.Get(probeThird)
			swLosses(post, func(loss string, d *MemFS) {
				w := where + ", loss " + loss
				a := swAsk(d)
				swCheck(t, w, d, a)
				if a.restore == nil && !(a.cond == Absent || a.cond == Torn) {
					t.Errorf("%s: restore-handoff accepted over a root: %s", w, a)
				}
				if a.restore == nil && !bytes.Equal(third, want) && loss != "third" {
					t.Errorf("%s: restore-handoff accepted a third copy that is not final: %s", w, a)
				}
				if loss == "both roots" && bytes.Equal(third, want) && a.restore != nil {
					t.Errorf("%s: both roots lost, third final, restore-handoff refused: %v", w, a.restore)
				}
				if loss == "none" {
					// the rerun, whatever was done, ends in the one end state
					if _, err := Settle(swStore(d), tl, swFacts(), "5151515a-0000-4000-8000-0000000000a1"); err != nil {
						t.Fatalf("%s: the rerun: %v", w, err)
					}
					for _, p := range []string{swPaths().Root1, swPaths().Root2, probeThird} {
						if b, _ := d.Get(p); !bytes.Equal(b, want) {
							t.Fatalf("%s: after the rerun %s is not the end state", w, p)
						}
					}
				}
			})
		})
	}
}

func TestCommitSweep(t *testing.T) {
	pre, old := wqFile(StateMoving, true), wqFile(StateMoving, false)
	for name, setup := range swStarts(t, pre, old, 7) {
		swSweep(t, "commit from "+name, setup, func(s *Store) error { _, err := Commit(s, tl, swFacts()); return err }, func(where string, post *MemFS) {
			committed := false
			for _, p := range []string{swPaths().Root1, swPaths().Root2} {
				b, _ := post.Get(p)
				if f, _, st, _ := Decode(b); st == CopyWhole && f.State == StateRelaid {
					committed = true
				}
			}
			swLosses(post, func(loss string, d *MemFS) {
				w := where + ", loss " + loss
				a := swAsk(d)
				swCheck(t, w, d, a)
				if a.gate {
					t.Errorf("%s: the gate is true: %s", w, a)
				}
				if committed && a.unmove == nil {
					t.Errorf("%s: unmove-begin accepted after a cut commit: %s", w, a)
				}
				if a.cond == OwnerRepair && (a.restore == nil || a.settle == nil) {
					t.Errorf("%s: a repair or settle went on over a lone root: %s", w, a)
				}
				if a.restore == nil {
					t.Errorf("%s: restore-handoff accepted a third copy that reads moving: %s", w, a)
				}
				if a.state == StateRelaid && a.pending && a.cond == Readable && a.settle != nil && a.both {
					t.Errorf("%s: a committed pending file could not be settled: %s (%v)", w, a, a.settle)
				}
			})
		})
	}
}

func TestUnmoveBeginSweep(t *testing.T) {
	pre, old := wqFile(StateMoving, false), wqFile(StateMoving, false)
	for name, setup := range swStarts(t, pre, old, 7) {
		swSweep(t, "unmove-begin from "+name, setup, func(s *Store) error { _, err := UnmoveBegin(s, tl, swFacts()); return err }, func(where string, post *MemFS) {
			swLosses(post, func(loss string, d *MemFS) {
				w := where + ", loss " + loss
				a := swAsk(d)
				swCheck(t, w, d, a)
				if a.gate || a.restore == nil {
					t.Errorf("%s: the gate or a repair went on: %s", w, a)
				}
				if loss != "none" && loss != "third" && a.unmove == nil {
					t.Errorf("%s: unmove-begin accepted with a root lost: %s", w, a)
				}
				if loss == "none" && a.cond == Readable && a.unmove != nil {
					t.Errorf("%s: unmove-begin refused on both roots, pre-commit: %s", w, a)
				}
			})
		})
	}
}

func TestRestoreCutEveryOperation(t *testing.T) {
	third := relaidCopy()
	thirdBytes := mustEncode(t, third, 9)
	want := mustEncode(t, third, 10) // the roots after any run of the repair
	for _, other := range []string{"no roots", "both torn", "one torn, one absent"} {
		setup := func() *MemFS {
			m := NewMemFS()
			m.Put(probeThird, thirdBytes)
			b := mustEncode(t, homeFile(1), 4)
			switch other {
			case "both torn":
				m.Put(testPaths().Root1, b[:len(b)/2])
				m.Put(testPaths().Root2, b[:len(b)/3])
			case "one torn, one absent":
				m.Put(testPaths().Root2, b[:len(b)/2])
			}
			return m
		}
		ref := setup()
		if _, err := RestoreHandoff(restoreStore(ref), tl, okRestoreFacts()); err != nil {
			t.Fatal(other, err)
		}
		total := ref.Ops()
		for _, vol := range []bool{false, true} {
			for n := 0; n <= total; n++ {
				m := setup()
				m.FailAt(n)
				RestoreHandoff(restoreStore(m), tl, okRestoreFacts())
				post := m.Crash(CrashMode{EntriesVolatile: vol})
				w := fmt.Sprintf("%s, cut before op %d of %d, volatile=%v", other, n, total, vol)
				// a lone root, if one stands, is byte for byte what the rerun expects
				for _, p := range []string{testPaths().Root1, testPaths().Root2} {
					if b, ok := post.Get(p); ok {
						if f, _, st, _ := Decode(b); st == CopyWhole && !bytes.Equal(b, want) {
							t.Fatalf("%s: root %s is whole and is not the repair's bytes: %+v", w, p, f)
						}
					}
				}
				if r := restoreStore(post).Read(); r.Condition == OwnerRepair || r.Condition == Torn || r.Condition == Absent || r.Condition == Readable {
				} else {
					t.Fatalf("%s: condition %s", w, r.Condition)
				}
				if _, err := RestoreHandoff(restoreStore(post), tl, okRestoreFacts()); err != nil && RefusalReason(err) != ReasonCopyExists {
					t.Fatalf("%s: the rerun: %v", w, err)
				}
				for _, p := range []string{testPaths().Root1, testPaths().Root2} {
					if b, _ := post.Get(p); !bytes.Equal(b, want) {
						t.Fatalf("%s: after the rerun %s is not the third copy at sequence 10", w, p)
					}
				}
				// the write rewrites the copy inside the state last: it is the original or the repair's bytes, never anything else
				if b, _ := post.Get(probeThird); !bytes.Equal(b, thirdBytes) && !bytes.Equal(b, want) {
					t.Fatalf("%s: the third copy is neither the original nor the repair's bytes", w)
				}
				if r := restoreStore(post).Read(); r.Condition != Readable || r.Seq != 10 || r.H.State != StateRelaid {
					t.Fatalf("%s: after the rerun %s", w, r.Condition)
				}
			}
		}
	}
}

func TestLoneHomeRootUnmove(t *testing.T) {
	for _, which := range []string{"root 1", "root 2"} {
		for _, dead := range []string{"absent", "torn"} {
			m := NewMemFS()
			live, gone := testPaths().Root1, testPaths().Root2
			if which == "root 2" {
				live, gone = gone, live
			}
			b := mustEncode(t, File{Host: me, State: StateHome, Token: 3, Layout: LayoutDirs}, 6)
			m.Put(live, b)
			if dead == "torn" {
				m.Put(gone, b[:len(b)/2])
			}
			before := snapshot(m)
			if _, err := UnmoveBegin(newStore(m), tl, okFacts()); RefusalReason(err) != ReasonOwnerRepair {
				t.Errorf("%s lone, other %s: %v", which, dead, err)
			}
			if snapshot(m) != before || m.Ops() != 0 {
				t.Errorf("%s lone, other %s: the disk changed", which, dead)
			}
		}
	}
}

// the cut commit: root 1 relaid and pending at N+1, root 2 still moving at N. Settle writes the root that is behind
// first (root 2), so no cut leaves a settled root beside a root that is still moving, and the gate is false until
// the last rename.
func TestGateDuringSettleFromTheCutCommit(t *testing.T) {
	for _, moving := range []File{wqFile(StateMoving, true), wqFile(StateMoving, false)} {
		pend := wqFile(StateRelaid, true)
		setup := func() *MemFS {
			m := NewMemFS()
			swPut(t, m, swPaths().Root1, pend, 8)
			swPut(t, m, swPaths().Root2, moving, 7)
			swPut(t, m, probeThird, wqFile(StateMoving, false), 5)
			return m
		}
		ref := setup()
		if _, err := Settle(swStore(ref), tl, swFacts(), "5151515a-0000-4000-8000-0000000000a1"); err != nil {
			t.Fatal(err)
		}
		want, _ := ref.Get(swPaths().Root1)
		reached := map[string]bool{}
		swSweep(t, "settle from the cut commit", setup, func(s *Store) error {
			_, err := Settle(s, tl, swFacts(), "5151515a-0000-4000-8000-0000000000a1")
			return err
		}, func(where string, post *MemFS) {
			r := swStore(post).Read()
			g, why := r.Gate()
			b1, _ := post.Get(swPaths().Root1)
			b2, _ := post.Get(swPaths().Root2)
			f1, _, s1, _ := Decode(b1)
			f2, _, s2, _ := Decode(b2)
			settled := func(f File, st CopyState) bool { return st == CopyWhole && f.State == StateRelaid && !f.C3Pending }
			whole := func(st CopyState) bool { return st == CopyWhole }
			// a settled root beside a root still moving is never reached
			if (settled(f1, s1) && whole(s2) && f2.State == StateMoving) || (settled(f2, s2) && whole(s1) && f1.State == StateMoving) {
				reached["settled beside moving"] = true
				if g {
					t.Errorf("%s: gate true: %s", where, why)
				}
			}
			if settled(f2, s2) && !settled(f1, s1) {
				reached["root 2 settled first"] = true
			}
			if g && !(bytes.Equal(b1, want) && bytes.Equal(b2, want)) {
				t.Errorf("%s: gate true before the last rename", where)
			}
			if !g && bytes.Equal(b1, want) && bytes.Equal(b2, want) {
				t.Errorf("%s: gate false after both roots are final (%s)", where, why)
			}
		})
		if reached["settled beside moving"] {
			t.Error("a cut leaves a settled root beside a root that is still moving")
		}
	}
}
