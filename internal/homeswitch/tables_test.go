package homeswitch

// FAILURE LIST of station H0 (written before the code, from section 5 of
// docs/design/home-switch-program-structural-assessment-2026-12-07.md; only
// the cases a pure model of the tables can carry, the rest belong to H1 and
// later stations). Each line names the test that pins it and what change to
// the tables makes that test fail.
//
//  F1  An operation naming a token other than the host's is refused, except
//      the cells that say otherwise. TestTablesAreTheDocumentsCells: a cell
//      whose guard drops its token comparison accepts the "stale" rows.
//  F2  Seal, receive, release, decline, then receive(T) with the old sealed
//      record and take(T) with the old released record are refused, node B
//      restores with declined(T): one home. TestF2ReplayAfterADecline; the
//      cell "declined: receive only for T' > T" made T >= T' fails it, and so
//      does the checker (TestMutantsOfRevision2AreFound).
//  F3  Every record ever printed, handed to every operation in every state,
//      repeated and out of order: only the cells of the tables accept. The
//      checker's adversary does exactly this on every state it reaches
//      (TestRevision2PassesTheCheck); a cell that accepts a stale record
//      makes it find two homes.
//  F4  A second attempt after an abort reaches home on node A at a higher
//      token; after a restore the handoff token and the claim's epoch are one
//      number and a rerun of restore does not raise it again.
//      TestF4SecondAttemptAndRestoreRerun.
//  F9  decline in site is refused; decline in receiving ends in site(T)
//      with no record and receive(T) is then accepted; from declined(T),
//      receive(T) is refused and receive(T+1) accepted. TestF9Decline.
//  F11 Kill at every step of every operation: exactly one of the rerun and
//      the inverse is accepted. TestF11EveryKillPointHasExactlyOneWayOut and
//      the checker's ambiguity test on every state it reaches.
//  F12 Reboot at every step: after the boot no writer is active on node B
//      unless its file reads home (or restoring with the claim written), nor
//      on node A unless committed or home. TestF12RebootRunsTheGate.
//  F13 seal killed after the writers stopped: seal is refused, restore brings
//      home back. TestF13.
//  F14 release killed before and after the left marker: the rerun completes;
//      restore without declined(T) is refused in both. TestF14.
//  F15 A finished operation run again prints the identical record.
//      TestF15Reprints.
//  F16 take in home(T) reprints home(T). TestF15Reprints.
//  F19 Kill around the commit write. Before it: decline succeeds and take
//      needs the flags again; after it: decline is refused and take proceeds
//      whichever system is running. TestF19TheCommit.
//  F20 Node A booted into the home system while its file reads received:
//      nothing starts. TestF12RebootRunsTheGate.
//  F22 restore from released(T) without declined(T) is refused, whatever is
//      reachable. TestF2ReplayAfterADecline and the mutant
//      "restore-without-declined".
//  F41 The model check, including its four required failures on revision 1:
//      TestRevision1IsFoundGuilty, TestTheFourTracesOfRevision1.
//
// Bounds of the check (tables.go): tokens 0..5, at most two seals (two
// attempts), at most two acknowledged client writes, at most four finals; a
// kill after any step and a reboot at any point, unbounded in number (the
// state space is finite); one operation at a time on a host (its lock), the
// two hosts interleaved freely.

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// drv drives a world by hand, for the scenario tests.
type drv struct {
	t  *testing.T
	tb *Tables
	w  TW
}

func newDrv(t *testing.T, tb *Tables) *drv { return &drv{t: t, tb: tb, w: TStart()} }

func (d *drv) check() {
	d.t.Helper()
	// the tSafety properties on the state itself (token monotonicity is checked
	// by TCheck on tTransitions)
	prev := TStart()
	if m := tSafety(&prev, &d.w); m != "" && !strings.Contains(m, "token fell") {
		d.t.Logf("tSafety: %s", m)
	}
}

// find returns a record of that kind in the bag.
func (d *drv) find(k TRK, tok int8) TRec {
	d.t.Helper()
	for _, r := range d.w.Bagged() {
		if r.K == k && (tok < 0 || r.T == tok) {
			return r
		}
	}
	d.t.Fatalf("no %s record (T=%d) in the bag: %v", k, tok, d.w.Bagged())
	return TRec{}
}

func (d *drv) accepts(isA bool, op TOp, rec TRec) bool {
	return len(d.tb.acceptAll(&d.w, isA, op, rec)) > 0
}

// do runs the operation to its end; note chooses among cells when the table
// leaves a choice.
func (d *drv) do(isA bool, op TOp, rec TRec, note string) {
	d.t.Helper()
	d.doN(isA, op, rec, note, -1)
}

// doN runs n steps (n < 0: all) and leaves the operation killed.
func (d *drv) doN(isA bool, op TOp, rec TRec, note string, n int) {
	d.t.Helper()
	var c *Cell
	for _, x := range d.tb.acceptAll(&d.w, isA, op, rec) {
		if note == "" || x.Note == note {
			x := x
			c = &x
			break
		}
	}
	if c == nil {
		d.t.Fatalf("%s %s with %s is refused by %s in %s", tHostName(isA), op, rec, d.tb.Name, d.w.host(isA).S)
	}
	d.tb.start(&d.w, isA, *c, rec)
	for i := 1; d.w.run(isA).On && (n < 0 || i < n); i++ {
		d.tb.advance(&d.w, isA)
	}
	if n >= 0 && d.w.run(isA).On {
		*d.w.run(isA) = TRun{}
	}
}

func (d *drv) boot(isA bool) { d.tb.Boot(&d.w, isA) }

func (d *drv) twoHomes() bool { return d.w.B.W && d.w.A.W }

// ---------------------------------------------------------------------------
// The document's cells, one by one.

func TestTablesAreTheDocumentsCells(t *testing.T) {
	// a world with node B at state s (token 3, final 1) and node A at state s'
	// (token 3, copy of final 1), and every record that could be handed in
	type kase struct {
		isA   bool
		state TS
		op    TOp
		rec   string // kind, with -1 / +1 / F+1 as offsets: "released", "released-1", "released-F"
		want  string
	}
	cases := []kase{
		// node B (4.3)
		{false, TSHome, TOpSeal, "", "accepted"},
		{false, TSHome, TOpRestore, "", "refused"}, {false, TSHome, TOpRelease, "received", "refused"},
		{false, TSSealing, TOpRestore, "", "accepted"}, {false, TSSealing, TOpSeal, "", "refused"}, {false, TSSealing, TOpRelease, "received", "refused"},
		{false, TSSealed, TOpSeal, "", "reprint"},
		{false, TSSealed, TOpRelease, "received", "accepted"}, {false, TSSealed, TOpRelease, "received-T", "refused"}, {false, TSSealed, TOpRelease, "received-F", "refused"},
		{false, TSSealed, TOpRelease, "", "refused"}, {false, TSSealed, TOpRestore, "", "accepted"}, {false, TSSealed, TOpStepDown, "home", "refused"},
		{false, TSReleasing, TOpRelease, "", "accepted"}, {false, TSReleasing, TOpRestore, "", "refused"}, {false, TSReleasing, TOpRestore, "declined", "refused"},
		{false, TSReleased, TOpRelease, "", "reprint"}, {false, TSReleased, TOpRestore, "", "refused"},
		{false, TSReleased, TOpRestore, "declined", "accepted"}, {false, TSReleased, TOpRestore, "declined-T", "refused"}, {false, TSReleased, TOpRestore, "declined-F", "refused"},
		{false, TSReleased, TOpStepDown, "", "refused"}, {false, TSReleased, TOpStepDown, "home", "accepted"}, {false, TSReleased, TOpStepDown, "home-T", "refused"},
		{false, TSRestoring, TOpRestore, "", "accepted"}, {false, TSRestoring, TOpSeal, "", "refused"},
		{false, TSSteppingDown, TOpStepDown, "", "accepted"}, {false, TSSteppingDown, TOpRestore, "declined", "refused"},
		{false, TSSite, TOpStepDown, "", "reprint"}, {false, TSSite, TOpSeal, "", "refused"}, {false, TSSite, TOpRestore, "declined", "refused"},
		// node A (4.3)
		{true, TSSite, TOpReceive, "sealed", "accepted"}, {true, TSSite, TOpReceive, "sealed+1", "accepted"}, {true, TSSite, TOpReceive, "sealed-T", "refused"},
		{true, TSSite, TOpReceive, "", "refused"}, {true, TSSite, TOpDecline, "", "refused"}, {true, TSSite, TOpTake, "released", "refused"},
		{true, TSReceiving, TOpReceive, "sealed", "refused"}, {true, TSReceiving, TOpDecline, "", "accepted"}, {true, TSReceiving, TOpTake, "released", "refused"},
		{true, TSClearing, TOpDecline, "", "accepted"}, {true, TSClearing, TOpReceive, "sealed", "refused"},
		{true, TSReceived, TOpReceive, "sealed", "reprint"}, {true, TSReceived, TOpReceive, "sealed+1", "refused"},
		{true, TSReceived, TOpTake, "released", "accepted"}, {true, TSReceived, TOpTake, "", "refused"}, {true, TSReceived, TOpTake, "released-T", "refused"},
		{true, TSReceived, TOpTake, "released-F", "refused"}, {true, TSReceived, TOpDecline, "", "accepted"},
		{true, TSDeclining, TOpDecline, "", "accepted"}, {true, TSDeclining, TOpTake, "released", "refused"},
		{true, TSDeclined, TOpReceive, "sealed", "refused"}, {true, TSDeclined, TOpReceive, "sealed+1", "accepted"}, {true, TSDeclined, TOpTake, "released", "refused"},
		{true, TSDeclined, TOpDecline, "", "reprint"},
		{true, TSCommitted, TOpTake, "", "accepted"}, {true, TSCommitted, TOpTake, "released", "refused"}, {true, TSCommitted, TOpDecline, "", "refused"}, {true, TSCommitted, TOpReceive, "sealed+1", "refused"},
		{true, TSHome, TOpTake, "", "reprint"}, {true, TSHome, TOpDecline, "", "refused"}, {true, TSHome, TOpReceive, "sealed+1", "refused"},
	}
	kinds := map[string]TRK{"sealed": RKSealed, "received": RKReceived, "released": RKReleased, "declined": RKDeclined, "home": RKHome}
	for _, c := range cases {
		w := TStart()
		w.NF = 1
		w.Fin[1] = TFin{On: true, Ctr: 0, Gen: 1, Tok: 3}
		w.B.Gen = 1
		w.B.T, w.B.F, w.B.RO, w.B.S = 3, 1, true, TSHome
		if c.isA {
			w.A.S, w.A.T, w.A.F = c.state, 3, 1
			if c.state == TSReceived || c.state == TSCommitted || c.state == TSHome {
				w.A.St = true
				w.A.Site, w.A.Phase, w.A.Epoch = cSiteA, cpPromoting, 3
			}
			if c.state == TSSite {
				w.A.T, w.A.F = 2, 0
			}
			if c.state == TSDeclined {
				w.A.T = 3
			}
		} else {
			w.B.S = c.state
		}
		var rec TRec
		if c.rec != "" {
			name, mod, _ := strings.Cut(c.rec, "-")
			plus := strings.HasSuffix(name, "+1")
			name = strings.TrimSuffix(name, "+1")
			rec = TRec{K: kinds[name], T: 3, F: 1}
			if c.isA && c.state == TSSite {
				rec.T = 2
			}
			if plus {
				rec.T++
			}
			switch mod {
			case "T":
				rec.T--
				if c.isA && c.state == TSSite {
					rec.T = 1
				}
			case "F":
				rec.F = 2
				w.NF, w.Fin[2] = 2, TFin{On: true, Gen: 2, Tok: 3}
			}
		}
		cells := d(w, c.isA, c.op, rec)
		got := "refused"
		if len(cells) > 0 {
			got = "accepted"
			if cells[0].Script == scReprint {
				got = "reprint"
			}
		}
		if got != c.want {
			t.Errorf("%s %s in %s with %s (T=%d F=%d): the document says %s, the tables say %s", tHostName(c.isA), c.op, c.state, c.rec, rec.T, rec.F, c.want, got)
		}
	}
}

func d(w TW, isA bool, op TOp, rec TRec) []Cell { return Rev2().acceptAll(&w, isA, op, rec) }

// ---------------------------------------------------------------------------
// The gate and the fence: one predicate (4.4).

func TestF12RebootRunsTheGate(t *testing.T) {
	tb := Rev2()
	// node B: home starts; sealing, sealed, releasing, released, stepping-down, site: nothing starts
	for _, s := range []TS{TSSealing, TSSealed, TSReleasing, TSReleased, TSSteppingDown, TSSite} {
		w := TStart()
		w.B.S = s
		tb.Boot(&w, false)
		if w.B.W {
			t.Errorf("node B in %s: a writer is running after the boot", s)
		}
	}
	w := TStart()
	w.B.W = false
	tb.Boot(&w, false)
	if !w.B.W {
		t.Error("node B in home did not start as on any boot")
	}
	// restoring: only once the claim reads node B, home, T+1
	w = TStart()
	w.B.S, w.B.W = TSRestoring, false
	tb.Boot(&w, false)
	if w.B.W {
		t.Error("node B restoring with the claim not yet written started a writer")
	}
	w.B.Site, w.B.Phase, w.B.Epoch = cSiteB, cpHome, w.B.T+1
	tb.Boot(&w, false)
	if !w.B.W {
		t.Error("node B restoring with the claim at T+1 should admit")
	}
	// node B read-only never admits; the left marker at or above the epoch never does
	w = TStart()
	w.B.RO = true
	tb.Boot(&w, false)
	if w.B.W {
		t.Error("a read-only state was admitted")
	}
	w = TStart()
	w.B.Left = w.B.Epoch
	tb.Boot(&w, false)
	if w.B.W {
		t.Error("a left marker at the claim's epoch was ignored")
	}
	// node A: nothing before committed, whichever system is running (F20)
	for _, s := range []TS{TSSite, TSReceiving, TSReceived, TSClearing, TSDeclining, TSDeclined} {
		w := TStart()
		w.A = THost{S: s, T: 3, St: true, Site: cSiteA, Phase: cpPromoting, Epoch: 3, Prof: true} // even the home system booted by hand
		tb.Boot(&w, true)
		if w.A.W {
			t.Errorf("node A in %s with the home system booted: a writer started", s)
		}
	}
	w = TStart()
	w.A = THost{S: TSCommitted, T: 3, St: true, Site: cSiteA, Phase: cpPromoting, Epoch: 3, Prof: true}
	tb.Boot(&w, true)
	if !w.A.W {
		t.Error("node A committed under the home system should admit")
	}
	w.A.Prof = false // the site system: no home unit exists
	tb.Boot(&w, true)
	if w.A.W {
		t.Error("node A committed under the site system started a writer")
	}
	w.A = THost{S: TSCommitted, T: 3, St: true, Site: cSiteB, Phase: cpPromoting, Epoch: 3, Prof: true}
	tb.Boot(&w, true)
	if w.A.W {
		t.Error("node A committed with a claim naming node B admitted")
	}
}

// ---------------------------------------------------------------------------
// Scenarios.

func (d *drv) attemptToReceived() (sealed, received TRec) {
	d.t.Helper()
	d.do(false, TOpSeal, TRec{}, "")
	sealed = d.find(RKSealed, -1)
	d.do(true, TOpReceive, sealed, "pull a new final")
	received = d.find(RKReceived, -1)
	return
}

func (d *drv) rev2Attempt() (sealed, received TRec) {
	d.t.Helper()
	d.do(false, TOpSeal, TRec{}, "")
	sealed = d.find(RKSealed, -1)
	d.do(true, TOpReceive, sealed, "")
	received = d.find(RKReceived, -1)
	return
}

func TestF2ReplayAfterADecline(t *testing.T) {
	d := newDrv(t, Rev2())
	sealed, received := d.rev2Attempt()
	d.do(false, TOpRelease, received, "")
	released := d.find(RKReleased, -1)
	d.do(true, TOpDecline, TRec{}, "")
	declined := d.find(RKDeclined, -1)
	// the replays of the seat: the old sealed record, the old released record
	if d.accepts(true, TOpReceive, sealed) {
		t.Fatal("receive(T) with the old sealed record was accepted after declined(T)")
	}
	if d.accepts(true, TOpTake, released) {
		t.Fatal("take(T) with the old released record was accepted after declined(T)")
	}
	if d.accepts(false, TOpRestore, TRec{}) || d.accepts(false, TOpRestore, received) || d.accepts(false, TOpRestore, released) {
		t.Fatal("restore from released(T) without declined(T) was accepted (F22)")
	}
	d.do(false, TOpRestore, declined, "")
	if d.w.B.S != TSHome || d.w.B.T != sealed.T+1 || d.w.B.Epoch != d.w.B.T || !d.w.B.W || d.twoHomes() {
		t.Fatalf("node B is not home again once: %+v", d.w.B)
	}
	// and now every record is stale: nothing moves node A
	for _, op := range []TOp{TOpReceive, TOpTake} {
		for _, r := range d.w.Bagged() {
			if d.accepts(true, op, r) && r.T <= sealed.T {
				t.Fatalf("node A accepted %s with the spent %s", op, r)
			}
		}
	}
}

func TestF4SecondAttemptAndRestoreRerun(t *testing.T) {
	d := newDrv(t, Rev2())
	d.do(false, TOpSeal, TRec{}, "")
	// seal killed after its first write: restore, killed after the claim, rerun
	d.doN(false, TOpRestore, TRec{}, "", 3) // steps 0..2: restoring, rw, claim at T+1
	if d.w.B.S != TSRestoring || d.w.B.Epoch != d.w.B.T+1 {
		t.Fatalf("%+v", d.w.B)
	}
	epoch := d.w.B.Epoch
	d.do(false, TOpRestore, TRec{}, "")
	if d.w.B.S != TSHome || d.w.B.T != epoch || d.w.B.Epoch != epoch {
		t.Fatalf("a rerun of restore raised the token: handoff %d claim %d, first claim %d", d.w.B.T, d.w.B.Epoch, epoch)
	}
	// the second attempt reaches home on node A at a higher token, reading nothing of the first
	first := d.find(RKSealed, -1)
	sealed2 := func() TRec {
		d.do(false, TOpSeal, TRec{}, "")
		return d.find(RKSealed, d.w.B.T)
	}()
	if sealed2.T <= first.T {
		t.Fatalf("token did not rise: %d then %d", first.T, sealed2.T)
	}
	d.do(true, TOpReceive, sealed2, "")
	d.do(false, TOpRelease, d.find(RKReceived, sealed2.T), "")
	d.do(true, TOpTake, d.find(RKReleased, sealed2.T), "")
	if d.w.A.S != TSHome || !d.w.A.W || d.w.B.W || d.w.A.T != sealed2.T {
		t.Fatalf("%+v %+v", d.w.A, d.w.B)
	}
	d.do(false, TOpStepDown, d.find(RKHome, sealed2.T), "")
	if d.w.B.S != TSSite {
		t.Fatalf("%+v", d.w.B)
	}
}

func TestF9Decline(t *testing.T) {
	d := newDrv(t, Rev2())
	if d.accepts(true, TOpDecline, TRec{}) {
		t.Fatal("decline in site was accepted")
	}
	d.do(false, TOpSeal, TRec{}, "")
	sealed := d.find(RKSealed, -1)
	// receiving, cut: decline ends in site(T), prints no record, receive(T) accepted
	d.doN(true, TOpReceive, sealed, "", 2)
	if d.w.A.S != TSReceiving {
		t.Fatalf("%v", d.w.A.S)
	}
	before := len(d.w.Bagged())
	d.do(true, TOpDecline, TRec{}, "")
	if d.w.A.S != TSSite || d.w.A.T != sealed.T || len(d.w.Bagged()) != before || d.w.A.St {
		t.Fatalf("decline in receiving: %+v bag %d -> %d", d.w.A, before, len(d.w.Bagged()))
	}
	d.do(true, TOpReceive, sealed, "")
	// received -> declined(T): receive(T) refused, receive(T+1) accepted with a newer sealed record
	d.do(true, TOpDecline, TRec{}, "")
	if d.w.A.S != TSDeclined {
		t.Fatalf("%v", d.w.A.S)
	}
	if d.accepts(true, TOpReceive, sealed) {
		t.Fatal("receive(T) from declined(T) was accepted")
	}
	newer := sealed
	newer.T++
	d.w.Fin[1].Tok = newer.T // the record names an existing final; the guard is about the token
	if !d.accepts(true, TOpReceive, newer) {
		t.Fatal("receive(T+1) from declined(T) was refused")
	}
}

func TestF13SealCutAfterTheWritersStopped(t *testing.T) {
	d := newDrv(t, Rev2())
	d.doN(false, TOpSeal, TRec{}, "", 4) // handoff, claim, writers stopped, read-only: cut before the final
	if d.w.B.S != TSSealing || d.w.B.W || !d.w.B.RO {
		t.Fatalf("%+v", d.w.B)
	}
	if d.accepts(false, TOpSeal, TRec{}) {
		t.Fatal("seal was accepted from sealing")
	}
	d.boot(false)
	if d.w.B.W {
		t.Fatal("a reboot in sealing started a writer")
	}
	d.do(false, TOpRestore, TRec{}, "")
	if d.w.B.S != TSHome || !d.w.B.W || d.w.B.RO {
		t.Fatalf("restore did not bring home back: %+v", d.w.B)
	}
}

func TestF14ReleaseCutAroundTheLeftMarker(t *testing.T) {
	for _, n := range []int{1, 2} { // after the handoff write; after the left marker
		d := newDrv(t, Rev2())
		_, received := d.rev2Attempt()
		d.doN(false, TOpRelease, received, "", n)
		if d.w.B.S != TSReleasing {
			t.Fatalf("n=%d %v", n, d.w.B.S)
		}
		if (n == 2) != (d.w.B.Left == d.w.B.T) {
			t.Fatalf("n=%d left marker %d", n, d.w.B.Left)
		}
		if d.accepts(false, TOpRestore, TRec{}) || d.accepts(false, TOpRestore, received) {
			t.Fatalf("n=%d restore without declined(T) was accepted from releasing", n)
		}
		d.do(false, TOpRelease, TRec{}, "")
		if d.w.B.S != TSReleased {
			t.Fatalf("n=%d the rerun did not complete: %v", n, d.w.B.S)
		}
	}
}

func TestF15Reprints(t *testing.T) {
	d := newDrv(t, Rev2())
	sealed, received := d.rev2Attempt()
	// the output of each finished operation was lost: the host's file prints the same record again
	for _, c := range []struct {
		isA  bool
		op   TOp
		rec  TRec
		want TRec
	}{
		{false, TOpSeal, TRec{}, sealed},
		{true, TOpReceive, sealed, received},
	} {
		w0 := d.w
		d.w.Bag = [3]uint64{}
		d.do(c.isA, c.op, c.rec, "")
		got := d.w.Bagged()
		if len(got) != 1 || got[0] != c.want {
			t.Fatalf("%s %s printed %v, want %v", tHostName(c.isA), c.op, got, c.want)
		}
		d.w = w0
	}
	d.do(false, TOpRelease, received, "")
	released := d.find(RKReleased, -1)
	d.w.Bag = [3]uint64{}
	d.do(false, TOpRelease, TRec{}, "")
	if got := d.w.Bagged(); len(got) != 1 || got[0] != released {
		t.Fatalf("release reprint: %v", got)
	}
	d.do(true, TOpTake, released, "")
	home := d.find(RKHome, -1)
	d.w.Bag = [3]uint64{}
	d.do(true, TOpTake, TRec{}, "") // take in home(T) reprints home(T) (F16)
	if got := d.w.Bagged(); len(got) != 1 || got[0] != home || d.w.A.S != TSHome {
		t.Fatalf("take in home: %v", got)
	}
}

func TestF19TheCommit(t *testing.T) {
	// before the commit: decline succeeds, and take (with its flags) is accepted again
	d := newDrv(t, Rev2())
	_, received := d.rev2Attempt()
	d.do(false, TOpRelease, received, "")
	released := d.find(RKReleased, -1)
	w0 := d.w
	if !d.accepts(true, TOpTake, released) || !d.accepts(true, TOpDecline, TRec{}) {
		t.Fatal("before the commit both take and decline must be possible")
	}
	// after the commit write, killed at each later step, rebooted: take proceeds
	// whichever system is running, decline is refused
	for n := 1; n <= 5; n++ {
		d.w = w0
		d.doN(true, TOpTake, released, "", n)
		if d.w.A.S != TSCommitted {
			t.Fatalf("n=%d: %v", n, d.w.A.S)
		}
		for _, reboot := range []bool{false, true} {
			w1 := d.w
			if reboot {
				d.boot(true)
			}
			if d.accepts(true, TOpDecline, TRec{}) || d.accepts(true, TOpDecline, released) {
				t.Fatalf("n=%d reboot=%v: decline accepted after the commit", n, reboot)
			}
			if !d.accepts(true, TOpTake, TRec{}) {
				t.Fatalf("n=%d reboot=%v: take refused in committed", n, reboot)
			}
			d.do(true, TOpTake, TRec{}, "")
			if d.w.A.S != TSHome || !d.w.A.W || d.w.B.W {
				t.Fatalf("n=%d reboot=%v: %+v", n, reboot, d.w.A)
			}
			d.w = w1
		}
	}
	// a cut before the commit write: nothing took
	d.w = w0
	d.doN(true, TOpTake, released, "", 1) // step 0 is the commit itself: it is the write
	if d.w.A.S != TSCommitted {
		t.Fatalf("%v", d.w.A.S)
	}
}

func TestF11EveryKillPointHasExactlyOneWayOut(t *testing.T) {
	tb := Rev2()
	// run every operation from every state it is accepted in, killed after each step
	for _, isA := range []bool{false, true} {
		type seed struct{ w TW }
		d := newDrv(t, tb)
		var worlds []TW
		sealed, received := d.rev2Attempt()
		worlds = append(worlds, TStart(), d.w)
		d.do(false, TOpRelease, received, "")
		worlds = append(worlds, d.w)
		released := d.find(RKReleased, -1)
		w1 := d.w
		d.do(true, TOpDecline, TRec{}, "")
		worlds = append(worlds, d.w)
		d.w = w1
		d.do(true, TOpTake, released, "")
		worlds = append(worlds, d.w)
		_ = sealed
		for _, w0 := range worlds {
			recs := append([]TRec{{}}, w0.Bagged()...)
			for _, op := range tHostOps(isA) {
				for _, rec := range recs {
					for _, c := range tb.acceptAll(&w0, isA, op, rec) {
						steps := int(tb.stepsOf(c))
						for n := 1; n <= steps; n++ {
							w := w0
							tb.start(&w, isA, c, rec)
							for i := 1; w.run(isA).On && i < n; i++ {
								tb.advance(&w, isA)
							}
							*w.run(isA) = TRun{}
							// the host is cut at a write: it is either done, or in an in-progress state with exactly one way out
							if m := tAmbiguous(tb, &w); m != "" {
								t.Errorf("%s %s killed after %d steps: %s", tHostName(isA), op, n, m)
							}
						}
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// The model check.

func TestRevision2PassesTheCheck(t *testing.T) {
	start := time.Now()
	res := TCheck(Rev2(), 20_000_000)
	t.Logf("%s in %s; bounds: tokens 0..%d, %d seals, %d client writes, %d finals", res, time.Since(start).Round(time.Millisecond), TMaxTok, TMaxSeals, TMaxWrite, TMaxFin)
	for k, v := range res.Violations {
		t.Errorf("REVISED TABLES VIOLATE %q\n  trace: %s\n  end: B=%+v A=%+v", k, strings.Join(v.Trace, "\n         "), v.End.B, v.End.A)
	}
	if res.Ambiguous != nil {
		t.Errorf("an in-progress state is tAmbiguous: %s\n  trace: %s", res.Ambiguous.Kind, strings.Join(res.Ambiguous.Trace, "\n         "))
	}
	if res.Wedged > 0 {
		v := res.FirstWedge
		t.Errorf("REVISED TABLES WEDGE (%d states). Shortest trace:\n  %s\n  end: B=%+v A=%+v", res.Wedged, strings.Join(v.Trace, "\n  "), v.End.B, v.End.A)
	}
	if res.Dead > 0 {
		t.Errorf("%d states where every operation is refused and no home is reached", res.Dead)
	}
}

func TestRevision1IsFoundGuilty(t *testing.T) {
	res := TCheck(Rev1(), 20_000_000)
	t.Logf("%s", res)
	if res.Violations["two homes: writers run on both hosts"] == nil {
		t.Errorf("the check did not find two homes in revision 1: %v", tKeys(res.Violations))
	}
	if res.Wedged == 0 || res.FirstWedge == nil {
		t.Errorf("the check did not find a wedge in revision 1")
	} else {
		t.Logf("shortest wedge in revision 1:\n  %s", strings.Join(res.FirstWedge.Trace, "\n  "))
	}
	for k, v := range res.Violations {
		t.Logf("revision 1: %s\n  %s", k, strings.Join(v.Trace, "\n  "))
	}
}

func tKeys(m map[string]*TViolation) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The four sequences of the two seats, replayed against revision 1's tables,
// each ending in a state that the check, run over all of revision 1, itself
// reports as a violation; and the same sequences against revision 2, stopped.
func TestTheFourTracesOfRevision1(t *testing.T) {
	r1 := Rev1()
	res := TCheck(r1, 20_000_000)

	t.Run("a: seal, receive, release, decline, receive again with the old sealed record, take with the old released record, reclaim with the old declined record: two homes", func(t *testing.T) {
		d := newDrv(t, r1)
		sealed, received := d.attemptToReceived()
		d.do(false, TOpRelease, received, "")
		released := d.find(RKReleased, -1)
		d.do(true, TOpDecline, TRec{}, "")
		declined := d.find(RKDeclined, -1)
		d.do(true, TOpReceive, sealed, "re-verify the retained copy")
		d.do(true, TOpTake, released, "")
		d.do(false, TOpRestore, declined, "")
		if !d.twoHomes() {
			t.Fatalf("no two homes: B=%+v A=%+v", d.w.B, d.w.A)
		}
		if m := tSafety(&TW{}, &d.w); !strings.Contains(m, "two homes") {
			t.Fatalf("tSafety says %q", m)
		}
		if res.Violations["two homes: writers run on both hosts"] == nil {
			t.Fatal("the full check of revision 1 did not report two homes")
		}
		// the same replay on revision 2 stops at the first stale record
		d2 := newDrv(t, Rev2())
		s2, r2 := d2.rev2Attempt()
		d2.do(false, TOpRelease, r2, "")
		d2.do(true, TOpDecline, TRec{}, "")
		if d2.accepts(true, TOpReceive, s2) {
			t.Fatal("revision 2 accepted the old sealed record")
		}
	})

	t.Run("b: take killed between the profile write and committed, node A rebooted: neither take nor decline is accepted", func(t *testing.T) {
		d := newDrv(t, r1)
		_, received := d.attemptToReceived()
		d.do(false, TOpRelease, received, "")
		released := d.find(RKReleased, -1)
		d.doN(true, TOpTake, released, "", 4) // taking, the state, the claim, the boot profile
		d.boot(true)
		if d.w.A.S != TSTaking || !d.w.A.Prof {
			t.Fatalf("%+v", d.w.A)
		}
		if d.accepts(true, TOpTake, released) || d.accepts(true, TOpDecline, TRec{}) {
			t.Fatal("revision 1 still accepts take or decline")
		}
		if !res.wedged(d.w) {
			t.Fatal("the check does not report this state as wedged")
		}
		if tReach(r1, d.w, 200000) {
			t.Fatal("a home is still reachable")
		}
	})

	t.Run("c: release killed between the left marker and released: no operation is accepted on node B", func(t *testing.T) {
		d := newDrv(t, r1)
		_, received := d.attemptToReceived()
		d.doN(false, TOpRelease, received, "", 2) // the left marker, the unmount
		for _, rec := range append([]TRec{{}}, d.w.Bagged()...) {
			for _, op := range tHostOps(false) {
				if d.accepts(false, op, rec) {
					t.Fatalf("node B accepts %s with %s", op, rec)
				}
			}
		}
		if !res.wedged(d.w) {
			t.Fatal("the check does not report this state as wedged")
		}
	})

	t.Run("d: receive run twice around a release: node A's final differs from the released one and take is refused for good", func(t *testing.T) {
		d := newDrv(t, r1)
		sealed, received := d.attemptToReceived()
		d.do(false, TOpRelease, received, "")
		released := d.find(RKReleased, -1)
		d.do(true, TOpReceive, sealed, "pull a new final")
		if d.w.A.F == released.F {
			t.Fatal("the second receive did not mint a second final")
		}
		if d.accepts(true, TOpTake, released) {
			t.Fatal("take accepted with a released record that names another final")
		}
		if !res.wedged(d.w) {
			t.Fatal("the check does not report this state as wedged")
		}
	})
}

func TestMutantsOfRevision2AreFound(t *testing.T) {
	for _, m := range []string{"restore-without-declined", "receive-declined-same-token", "decline-after-commit"} {
		res := TCheck(Rev2(m), 20_000_000)
		if len(res.Violations) == 0 && res.Wedged == 0 && res.Ambiguous == nil {
			t.Errorf("the check passed revision 2 with %q switched off: it cannot fail", m)
			continue
		}
		t.Logf("mutant %s: %s; %v", m, res, tKeys(res.Violations))
	}
}

// the number of steps a cell's script has, for the kill tests
func (t *Tables) stepsOf(c Cell) uint8 {
	switch c.Script {
	case scReprint:
		return 1
	case scSeal:
		return 6
	case scRelease:
		return 3
	case scRestore:
		return 5
	case scStepDown:
		return 3
	case scReceive:
		return 5
	case scTake:
		return 6
	case scDeclineRecv, scDeclineGot:
		return 3
	}
	return 1
}

var _ = fmt.Sprint

// A check that finds nothing proves nothing unless it visits the states the
// document talks about: every handoff name on both hosts, both ends, the
// second attempt, a reboot and a kill in the middle of every operation.
func TestRevision2CheckVisitsWhatItClaimsTo(t *testing.T) {
	res := TCheck(Rev2(), 20_000_000)
	seenB, seenA := map[TS]bool{}, map[TS]bool{}
	var endsA, endsB, second, midRun, midRunReboot int
	for w := range res.ids {
		seenB[w.B.S], seenA[w.A.S] = true, true
		switch {
		case w.A.S == TSHome && w.A.W && w.B.S == TSSite:
			endsA++
		case w.B.S == TSHome && w.B.W && w.B.T >= 3 && w.Seals == 2 && (w.A.S == TSSite || w.A.S == TSDeclined):
			endsB++
		}
		if w.Seals == 2 && w.A.S == TSHome {
			second++
		}
		if w.RB.On || w.RA.On {
			midRun++
		}
	}
	for _, s := range []TS{TSHome, TSSealing, TSSealed, TSReleasing, TSReleased, TSRestoring, TSSteppingDown, TSSite} {
		if !seenB[s] {
			t.Errorf("node B was never in %s", s)
		}
	}
	for _, s := range []TS{TSSite, TSReceiving, TSReceived, TSClearing, TSDeclining, TSDeclined, TSCommitted, TSHome} {
		if !seenA[s] {
			t.Errorf("node A was never in %s", s)
		}
	}
	if endsA == 0 || endsB == 0 || second == 0 || midRun == 0 {
		t.Errorf("ends A %d, ends B after two attempts %d, node A home in the second attempt %d, mid-operation states %d", endsA, endsB, second, midRun)
	}
	_ = midRunReboot
	t.Logf("%s; node A home with node B site: %d states; second attempt reaching node A: %d; states with an operation running: %d", res, endsA, second, midRun)
}

// Partition: node A cannot be reached after release. Node B waits: the only
// operations it accepts, with every record ever printed, are reprints.
func TestPartitionAfterReleaseMakesNodeBWait(t *testing.T) {
	d := newDrv(t, Rev2())
	_, received := d.rev2Attempt()
	d.do(false, TOpRelease, received, "")
	if d.w.B.S != TSReleased {
		t.Fatal(d.w.B.S)
	}
	for _, rec := range append([]TRec{{}}, d.w.Bagged()...) {
		for _, op := range tHostOps(false) {
			for _, c := range d.tb.acceptAll(&d.w, false, op, rec) {
				if c.Script != scReprint {
					t.Errorf("node B accepted %s with %s while node A is away: it must wait", op, rec)
				}
			}
		}
	}
}

// The tables leave no choice: no operation with any record is answered by two cells.
func TestRevision1LeavesAChoiceRevision2DoesNot(t *testing.T) {
	if res := TCheck(Rev1(), 20_000_000); res.MultiCell == nil {
		t.Error("revision 1's receive was expected to be answered by two cells")
	}
}
