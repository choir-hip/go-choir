package handoff

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
)

// TestPropertyNoDisagreeingCopies is failure 9: from any reachable state, a random sequence of allowed
// writes, power cuts (every crash the MemFS can leave), tears and losses of a single copy or of both,
// and the two repairs, never yields
//   - two whole root copies with one sequence number and different bodies (so different layouts),
//   - a reading of Conflict, Foreign or Unsupported (nothing here makes them),
//   - a reader that takes a state the operations did not write.
//
// After a cut write the reader sees the file before it or the one it wrote; after the next write the
// copies are whole and equal again unless a fault was injected since.
func TestPropertyNoDisagreeingCopies(t *testing.T) {
	walks, steps := 300, 80
	if testing.Short() {
		walks = 60
	}
	var writes, cuts, tears, repairs, restores int
	for seed := int64(1); seed <= int64(walks); seed++ {
		rng := rand.New(rand.NewSource(seed))
		m := NewMemFS()
		var possible []File // the files the reader may legitimately take now
		trace := []string{}
		fail := func(format string, a ...any) {
			t.Helper()
			t.Fatalf("seed %d after %v: %s", seed, trace, fmt.Sprintf(format, a...))
		}
		mk := func() *Store {
			p := testPaths()
			p.State = probeThird
			return &Store{FS: m, P: p, Me: me, LockFile: tlPath}
		}
		check := func() *Reading {
			r := mk().Read()
			switch r.Condition {
			case Conflict, Foreign, Unsupported:
				fail("reader says %s", r.Condition)
			}
			c0, c1 := r.Copies[0], r.Copies[1]
			if c0.State == CopyWhole && c1.State == CopyWhole && c0.Seq == c1.Seq && !sameContent(&c0, &c1) {
				fail("two whole copies at sequence %d disagree: %+v / %+v", c0.Seq, c0.File, c1.File)
			}
			if r.Condition == Readable && len(possible) > 0 {
				ok := false
				for _, p := range possible {
					if sameFile(*r.H, p) {
						ok = true
					}
				}
				if !ok {
					fail("the reader took a file nobody wrote: %+v (possible %+v)", *r.H, possible)
				}
			}
			return r
		}
		for step := 0; step < steps; step++ {
			r := check()
			s := mk()
			dice := rng.Intn(100)
			switch {
			case r.Condition == OwnerRepair || r.Condition == Split:
				// every operation refuses (section 4); the owner's repair here is to remove the roots, after which the repairs apply
				m.Del(testPaths().Root1)
				m.Del(testPaths().Root2)
				trace = append(trace, "owner repair")
				possible = nil
				continue
			case r.Condition == Absent || r.Condition == Torn:
				// the repairs; the old layout is "in place" only when the world says so
				third := r.Copies[2]
				if rng.Intn(2) == 0 && third.State == CopyWhole {
					ff := okRestoreFacts()
					ff.claim.Epoch = third.File.Token
					rr, err := RestoreHandoff(s, tl, ff)
					good := (third.File.State == StateRelaid || third.File.State == StateHome) && third.File.Layout == LayoutSubvol
					switch {
					case good && RefusalReason(err) == ReasonStaleSeq:
						// a cut left the roots ahead of the copy inside the state: the copy is older, and is refused
					case good && err != nil:
						fail("restore-handoff refused a good third copy %+v: %v", *third.File, err)
					case !good && RefusalReason(err) == "":
						fail("restore-handoff accepted %+v", *third.File)
					case good:
						restores++
						trace = append(trace, "restore-handoff")
						possible = []File{*rr.H}
						continue
					}
				}
				ff := okFacts()
				ff.inplace = rng.Intn(3) != 0
				ff.subvol = third.State == CopyWhole && rng.Intn(2) == 0
				rr, err := InitHome(s, tl, ff, int64(1+rng.Intn(5)))
				switch {
				case err == nil:
					repairs++
					trace = append(trace, "init-home")
					possible = []File{*rr.H}
				case RefusalReason(err) == "":
					fail("init-home: %v", err)
				}
			case dice < 55:
				next := pickNext(rng, r.H)
				if next == nil {
					continue
				}
				create := rng.Intn(4) == 0
				if _, err := s.writeNow(tl, *next, WriteOpts{CreateState: create}); err != nil {
					fail("write: %v", err)
				}
				writes++
				trace = append(trace, "write "+string(next.State))
				possible = []File{next.Clone()}
			case dice < 78:
				next := pickNext(rng, r.H)
				if next == nil {
					continue
				}
				// a power cut inside the write
				probe := NewMemFS()
				for _, p := range m.Names() {
					b, _ := m.Get(p)
					probe.Put(p, b)
				}
				ps := &Store{FS: probe, P: mk().P, Me: me, LockFile: tlPath}
				ps.writeNow(tl, *next, WriteOpts{CreateState: true})
				n := probe.Ops()
				m.FailAt(m.Ops() + rng.Intn(n+1))
				mk().writeNow(tl, *next, WriteOpts{CreateState: true})
				mode := CrashMode{EntriesVolatile: rng.Intn(2) == 0, Tear: rng.Intn(m.Unsynced() + 1), ZeroTail: rng.Intn(3) == 0, Suffix: rng.Intn(5) == 0}
				m = m.Crash(mode)
				cuts++
				trace = append(trace, fmt.Sprintf("cut %s %+v", next.State, mode))
				possible = append(possible, next.Clone()) // the old file, or the new one
			case dice < 90:
				// a media fault on one root copy: torn, zeroed, flipped or lost
				idx := rng.Intn(2)
				path := []string{testPaths().Root1, testPaths().Root2}[idx]
				b, ok := m.Get(path)
				if !ok || len(b) < 3 {
					continue
				}
				switch rng.Intn(4) {
				case 0:
					m.Put(path, b[:rng.Intn(len(b)-1)])
				case 1:
					m.Del(path)
				case 2:
					c := append([]byte(nil), b...)
					c[rng.Intn(len(c)-1)] ^= 1 << rng.Intn(8)
					m.Put(path, c)
				case 3:
					m.Put(path, make([]byte, len(b)))
				}
				tears++
				trace = append(trace, fmt.Sprintf("fault copy %d", idx+1))
				// with both copies whole and equal, one damaged changes nothing the operations can see
				if rr := mk().Read(); r.Condition == Readable && r.Copies[0].State == CopyWhole && r.Copies[1].State == CopyWhole && r.Copies[0].Seq == r.Copies[1].Seq {
					if inprog := r.H.State == StateMoving || r.H.State == StateUnmoving || r.H.State == StateRelaid || r.H.C3Pending; inprog && rr.Condition == OwnerRepair {
						// the amendment's section 4: a lone root reading an in-progress state is the owner's repair
					} else if rr.Condition != Readable || !sameFile(*rr.H, *r.H) {
						fail("one copy damaged and the reading changed: %+v -> %s", *r.H, rr.Condition)
					}
				}
			default:
				// both copies lost or torn
				for _, p := range []string{testPaths().Root1, testPaths().Root2} {
					if b, ok := m.Get(p); ok && len(b) >= 3 {
						if rng.Intn(2) == 0 {
							m.Del(p)
						} else {
							m.Put(p, b[:rng.Intn(len(b)-1)])
						}
					}
				}
				tears++
				trace = append(trace, "both copies lost")
			}
		}
		check()
	}
	if writes < 1000 || cuts < 300 || tears < 200 || repairs < 20 || restores < 5 {
		t.Fatalf("the walks were too thin: %d writes, %d cuts, %d faults, %d init-home, %d restore-handoff", writes, cuts, tears, repairs, restores)
	}
}

func sameFile(a, b File) bool {
	x, _ := Encode(a, 0)
	y, _ := Encode(b, 0)
	return bytes.Equal(x, y)
}

// pickNext chooses an allowed write from h: a random edge, end and token for which Advance succeeds.
func pickNext(rng *rand.Rand, h *File) *File {
	var cands []*File
	for _, e := range Edges {
		if e.Op == OpInitHome || e.Op == OpRestoreHandoff {
			continue
		}
		for _, to := range AllStates {
			for _, tok := range []int64{h.Token, h.Token + 1, h.Token + 2} {
				g, err := Advance(h, me, e.Op, e.Step, to, tok, func(f *File) {
					f.W, f.S = "0a0a0a0a-0000-4000-8000-00000000000a", "0a0a0a0a-0000-4000-8000-00000000000a"
				})
				if err == nil {
					cands = append(cands, g)
				}
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	return cands[rng.Intn(len(cands))]
}
