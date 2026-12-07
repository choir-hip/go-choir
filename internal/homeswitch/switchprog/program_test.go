package switchprog

// FAILURE LIST (written before the tests, as the design's section 5.1 and
// the remaining-path plan's B6b require; a test below exists for each line,
// and each says what change to the program makes it fail).
//
//  P1  A step's journal entry is not durable before the step's first side
//      effect. (TestJournalIsDurableBeforeEveryAct, and that the hook can fail:
//      TestDurabilityHookCanFail; a journal that cannot append stops the act:
//      TestNoActWhenTheJournalCannotAppend.)
//  P2  The dry run performs an act, or skips a read or a check.
//      (TestDryRunReadsAndNeverActs)
//  P3  A kill at any act, before or after its effect, followed by resume, ends
//      anywhere but home on node A. (TestKillAtEveryActThenResume)
//  P4  Resume reads a step number: it works from an empty journal.
//      (TestResumeNeedsNoJournal)
//  P5  An abort at any point before the point of no return does not restore
//      node B and prove it; a kill inside the abort then resume does not.
//      (TestAbortAtEveryPointRestoresAndProves, TestKillInsideAbortThenResume)
//  P6  The abort is allowed after the point of no return, or while node A is
//      unreachable with the promote mark. (TestAbortRefusedPastThePointOfNoReturn,
//      TestAbortWithNodeAUnreachable)
//  P7  After the point of no return an act is not idempotent, or a power cut
//      there loses the follow user check. (TestEveryActIsIdempotent,
//      TestPowerCutAfterThePointOfNoReturn)
//  P8  The program runs in an excluded hour, beside a deploy, a move or a
//      snapshot send, without the owner, without a fresh preflight and warm-up,
//      with the freeze missing or main moved. (TestGuardsRefuseAndChangeNothing)
//  P9  A refusal does not print the facts and an instruction.
//      (TestEveryRefusalPrintsFactsAndAnInstruction)
//  P10 The point of no return is crossed without the owner's word.
//      (TestPointOfNoReturnWaitsForTheOwner)
//  P11 An error is read as absence or as unreachable.
//      (TestErrorsAreNeverAbsence)
//  P12 A second program runs. (TestSecondProgramIsRefused, with the real flock)
//  P13 The credential outside the state is copied before its writer stops, or
//      not compared before the point of no return. (TestCredentialCopiedAfterWriterStops)
//  P14 W4 and W5 do not run before W6's first write, or a failure in them is
//      followed by a write. (TestScratchChecksPrecedeTheLeftMarker)
//  P15 The program changes DNS, touches mail, deletes, or goes on without the
//      owner's flag and the evidence. (TestOwnerActsAreNeverTheProgramsOwn)
//  P16 An action changes no fact and the loop goes on. (TestNoProgressIsAnError)
//  P17 The mapping from readings to facts differs from the model's own facts
//      in what Next decides. (TestMappingGivesTheSameDecisions, TestMappingRefusesWhatItCannotMap)
//  P18 Every kind of action maps to exactly one call. (TestEveryActionKindIsPerformed)
//  P19 The freeze and the preflight record what they should not.
//      (TestFreeze, TestPreflightRecordsOnlyAFullPass)
//  P20 The journal's torn tail is read as absence or middle damage is skipped.
//      (TestJournalTornTailAndMiddleDamage)

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

var bg = context.Background()

func TestJournalIsDurableBeforeEveryAct(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.finish()
	if e.w.acts < 25 {
		t.Fatalf("only %d acts in a whole switch; the hook saw too little", e.w.acts)
	}
	// and the abort's acts, on a fresh world
	e2 := newEnv(t)
	e2.prepare()
	e2.w.budget = 5
	_, _ = e2.p.Run(bg, e2.opts())
	e2 = e2.restart()
	if r, err := e2.p.Abort(bg, e2.opts()); err != nil || r.Outcome != OutAborted {
		t.Fatalf("abort: %v %v\n%s", r, err, e2.out)
	}
}

// lateJournal writes each entry only when the next one arrives: a program that
// appended after its act would look just like this. The hook must see it.
type lateJournal struct {
	inner   Journal
	pending *Entry
}

func (l *lateJournal) Append(e Entry) error {
	if l.pending != nil {
		if err := l.inner.Append(*l.pending); err != nil {
			return err
		}
	}
	l.pending = &e
	return nil
}
func (l *lateJournal) Entries() ([]Entry, error) { return l.inner.Entries() }

func TestDurabilityHookCanFail(t *testing.T) {
	w := newWorld(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "j")
	inner, _ := OpenFileJournal(path)
	// the hook's complaints are counted, not failed
	var complaints int
	w.hook = func(label string) {
		b, _ := os.ReadFile(path)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if !strings.Contains(lines[len(lines)-1], `"label":"`+label+`"`) || !strings.Contains(lines[len(lines)-1], `"kind":"intent"`) {
			complaints++
		}
	}
	// seed the journal with a preflight and a warm-up, written late as well
	lj := &lateJournal{inner: inner}
	p := New(testConfig(), w.deps(lj), &strings.Builder{})
	id := Entry{At: w.now, RecordID: 1, Epoch: 1, Pair: "idA|idB"}
	pre, warm := id, id
	pre.Kind, warm.Kind = KindPreflight, KindWarmup
	_ = lj.Append(pre)
	_ = lj.Append(warm)
	_, _ = p.Run(bg, Options{OwnerPresent: true})
	if complaints == 0 {
		t.Fatal("the durability hook did not notice a journal that lags behind its acts")
	}
}

type failingJournal struct {
	inner    Journal
	failKind string
}

func (f *failingJournal) Append(e Entry) error {
	if e.Kind == f.failKind {
		return errors.New("disk full")
	}
	return f.inner.Append(e)
}
func (f *failingJournal) Entries() ([]Entry, error) { return f.inner.Entries() }

func TestNoActWhenTheJournalCannotAppend(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.p = New(testConfig(), e.w.deps(&failingJournal{inner: e.j, failKind: KindIntent}), e.out)
	_, err := e.p.Run(bg, e.opts())
	if err == nil || !strings.Contains(err.Error(), "journal before") {
		t.Fatalf("want a journal error, got %v", err)
	}
	if e.w.acts != 0 {
		t.Fatalf("%d acts ran although the intent could not be written: %v", e.w.acts, e.w.calls)
	}
}

func TestDryRunReadsAndNeverActs(t *testing.T) {
	e := newEnv(t)
	o := e.opts()
	o.DryRun = true
	res, err := e.p.Run(bg, o)
	if err != nil || res.Outcome != OutDryRun {
		t.Fatalf("%v %v", res, err)
	}
	if e.w.acts != 0 {
		t.Fatalf("a dry run acted: %v", e.w.calls)
	}
	if e.w.reads < 10 {
		t.Fatalf("a dry run read too little: %d reads", e.w.reads)
	}
	plan := strings.Join(res.Plan, "\n")
	for _, want := range []string{"stop-computers", "write-claim(B {node-b e1 quiesced})", "POINT OF NO RETURN", "start-computers", "done:", "no recorded preflight"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan lacks %q:\n%s", want, plan)
		}
	}
	// a dry run licenses nothing: it records no preflight
	if _, ok, _ := e.p.licence(KindPreflight, ""); ok {
		t.Fatal("a dry run wrote a preflight record")
	}
	// and it reports what would hold it
	e.w.busy = []string{"deploy"}
	e.w.probeFail[P4] = true
	e.out.Reset()
	res, _ = e.p.Run(bg, o)
	plan = strings.Join(res.Plan, "\n")
	if !strings.Contains(plan, "would be refused: something is running") || !strings.Contains(plan, "would be refused by preflight: "+string(P4)) {
		t.Fatalf("a dry run did not report its blockers:\n%s", plan)
	}
	if e.w.acts != 0 {
		t.Fatal("a dry run acted")
	}
}

// refStates is the end state of an unfaulted run.
func referenceEnd(t *testing.T) (string, int) {
	e := newEnv(t)
	e.prepare()
	e.finish()
	if !strings.Contains(e.w.summary(), "claim={node-a e2 home}") {
		t.Fatalf("an unfaulted run does not end with home on node A: %s", e.w.summary())
	}
	return e.w.summary(), e.w.acts
}

func TestKillAtEveryActThenResume(t *testing.T) {
	want, n := referenceEnd(t)
	for k := 1; k <= n; k++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("act%d-after=%v", k, after), func(t *testing.T) {
				e := newEnv(t)
				e.prepare()
				e.w.killAt, e.w.killAfter = k, after
				e.drive(true)
				e = e.restart()
				e.finish()
				if got := e.w.summary(); got != want {
					t.Fatalf("after a kill at act %d (after=%v) and resume:\n got %s\nwant %s", k, after, got, want)
				}
			})
		}
	}
}

func TestResumeNeedsNoJournal(t *testing.T) {
	want, _ := referenceEnd(t)
	for _, k := range []int{3, 9, 14, 20} {
		e := newEnv(t)
		e.prepare()
		e.w.budget = k - 1
		_, _ = e.p.Run(bg, e.opts())
		// a different, empty journal: no step number, no history
		e2 := envOn(t, e.w, t.TempDir())
		e2.w.budget = -1
		e2.finishWithout()
		if got := e2.w.summary(); got != want {
			t.Fatalf("from an empty journal after a stop at act %d:\n got %s\nwant %s", k, got, want)
		}
	}
}

// finishWithout is finish for a journal that holds no preflight: the first act
// of an attempt is long done, so none is needed.
func (e *env) finishWithout() { e.finish() }

func TestAbortAtEveryPointRestoresAndProves(t *testing.T) {
	_, n := referenceEnd(t)
	proved := 0
	refusedPast := 0
	for k := 0; k <= n; k++ {
		e := newEnv(t)
		e.prepare()
		e.w.budget = k
		o := e.opts()
		o.ConfirmPONR = true
		if k > 0 {
			_, _ = e.p.Run(bg, o)
		}
		e.w.budget = -1
		before := e.w.F
		res, err := e.p.Abort(bg, e.opts())
		if err != nil {
			t.Fatalf("abort after %d acts: %v\n%s", k, err, e.out)
		}
		switch res.Outcome {
		case OutAborted:
			proved++
			f := e.w.F
			if !(f.B.PG && f.B.Vmctl && f.B.Others && !f.B.ReadOnly && f.B.Mounted && !f.A.Copy.Present && f.Computers) {
				t.Fatalf("abort after %d acts: not restored: %s", k, e.w.summary())
			}
			if f.B.Copy.Claim.Phase != homeswitch.PhaseHome || f.B.Copy.Sites != homeswitch.SiteB {
				t.Fatalf("abort after %d acts: claim %s", k, f.B.Copy.Claim)
			}
		case OutRefused:
			refusedPast++
			if before.A.Boot != homeswitch.NewRole {
				t.Fatalf("abort refused before the point of no return after %d acts: %s\n%s", k, res.Reason, e.out)
			}
		default:
			t.Fatalf("abort after %d acts: %v", k, res.Outcome)
		}
	}
	if proved < 10 || refusedPast < 3 {
		t.Fatalf("too few cases: %d proved, %d refused past the point", proved, refusedPast)
	}
}

func TestKillInsideAbortThenResume(t *testing.T) {
	// stop in the middle of W6b, then abort, and kill the abort at every act
	setup := func() *env {
		e := newEnv(t)
		e.prepare()
		for i := 1; ; i++ {
			e.w.budget = 3
			if _, _ = e.p.Run(bg, e.opts()); e.w.F.A.Copy.Present {
				break
			}
			if i > 60 {
				t.Fatal("never reached W7")
			}
			e.w.budget = -1
		}
		e.w.budget = -1
		return e
	}
	probe := setup()
	probe.w.acts, probe.w.calls = 0, nil
	if r, err := probe.p.Abort(bg, probe.opts()); err != nil || r.Outcome != OutAborted {
		t.Fatalf("%v %v", r, err)
	}
	n := probe.w.acts
	if n < 6 {
		t.Fatalf("the abort had only %d acts", n)
	}
	for k := 1; k <= n; k++ {
		for _, after := range []bool{false, true} {
			e := setup()
			e.w.acts, e.w.calls = 0, nil
			e.w.killAt, e.w.killAfter = k, after
			safeRun(func() { _, _ = e.p.Abort(bg, e.opts()) })
			e = e.restart()
			r, err := e.p.Abort(bg, e.opts())
			if err != nil || r.Outcome != OutAborted {
				t.Fatalf("kill at abort act %d (after=%v), then abort again: %v %v\n%s", k, after, r, err, e.out)
			}
		}
	}
}

func TestAbortRefusedPastThePointOfNoReturn(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.F = pastPONR(e.w.F)
	res, err := e.p.Abort(bg, e.opts())
	if err != nil || res.Outcome != OutRefused {
		t.Fatalf("%v %v", res, err)
	}
	if e.w.acts != 0 || e.w.F.AbortIntent {
		t.Fatal("an abort past the point of no return wrote something")
	}
	if !strings.Contains(e.out.String(), "fix forward") {
		t.Fatalf("no instruction:\n%s", e.out)
	}
}

// pastPONR is node A one write past the point of no return, on the model's own
// transitions.
func pastPONR(f homeswitch.Facts) homeswitch.Facts {
	for i := 0; i < 100; i++ {
		d := homeswitch.Next(f)
		if d.Kind != homeswitch.DecDo {
			break
		}
		f = homeswitch.Apply(f, d.Script[0])
		if f.A.Boot == homeswitch.NewRole {
			return f
		}
	}
	panic("did not reach the point of no return")
}

func TestAbortWithNodeAUnreachable(t *testing.T) {
	// no mark: node B comes home alone, and the program says node A is not finished
	e := newEnv(t)
	e.prepare()
	e.w.F.AUnreach = true
	res, err := e.p.Abort(bg, e.opts())
	if err != nil || res.Outcome != OutAbortedPartial {
		t.Fatalf("%v %v\n%s", res, err, e.out)
	}
	if !(e.w.F.B.PG && e.w.F.B.Vmctl && e.w.F.B.Copy.Claim.Phase == homeswitch.PhaseHome) {
		t.Fatalf("node B is not home again: %s", e.w.summary())
	}
	// with the mark: refused, nothing written
	e2 := newEnv(t)
	e2.prepare()
	e2.w.F.Mark = true
	e2.w.F.AUnreach = true
	res, err = e2.p.Abort(bg, e2.opts())
	if err != nil || res.Outcome != OutRefused || e2.w.acts != 0 {
		t.Fatalf("%v %v acts=%d", res, err, e2.w.acts)
	}
}

func TestEveryActIsIdempotent(t *testing.T) {
	want, _ := referenceEnd(t)
	e := newEnv(t)
	e.w.double = true // every effect is applied twice
	e.prepare()
	e.finish()
	if got := e.w.summary(); got != want {
		t.Fatalf("doubling every effect changed the end:\n got %s\nwant %s", got, want)
	}
	// and a finished switch run again does nothing on any host
	e.w.acts, e.w.calls = 0, nil
	if r, err := e.p.Run(bg, e.opts()); err != nil || r.Outcome != OutDone {
		t.Fatalf("%v %v", r, err)
	}
	if e.w.acts != 0 {
		t.Fatalf("a run after completion acted: %v", e.w.calls)
	}
}

func TestPowerCutAfterThePointOfNoReturn(t *testing.T) {
	for _, id := range []homeswitch.HostID{homeswitch.HostA, homeswitch.HostB} {
		for k := 0; k < 14; k++ {
			e := newEnv(t)
			e.prepare()
			// run until node A's profile is new, then k more acts, then cut power
			o := e.opts()
			o.ConfirmPONR = true
			for n := 0; e.w.F.A.Boot != homeswitch.NewRole && n < 200; n++ {
				e.w.budget = 3
				if _, err := e.p.Run(bg, o); err == nil {
					break
				}
				e.w.budget = -1
			}
			if e.w.F.A.Boot != homeswitch.NewRole {
				t.Fatal("never crossed the point of no return")
			}
			for i := 0; i < k; i++ {
				e.w.budget = 3
				_, _ = e.p.Run(bg, o)
			}
			e.w.budget = -1
			e.w.Reboot(id)
			if id == homeswitch.HostA {
				e.w.follow = e.w.F.A.Cur == homeswitch.OldRole
			}
			e.finish()
			if !strings.Contains(e.w.summary(), "claim={node-a e2 home}") {
				t.Fatalf("cut of %s after %d acts past the point: %s", id, k, e.w.summary())
			}
		}
	}
}

func TestFollowUserSurvivingActivationIsAnError(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.followLeft = true
	o := e.opts()
	o.ConfirmPONR = true
	var err error
	for i := 0; i < 80 && err == nil; i++ {
		var r Result
		r, err = e.p.Run(bg, o)
		if err == nil && r.Outcome == OutOwner && r.Reason != "point-of-no-return" {
			break
		}
	}
	if err == nil || !strings.Contains(err.Error(), "follow user") {
		t.Fatalf("a follow user that survives S_A was not caught: %v", err)
	}
}

func TestGuardsRefuseAndChangeNothing(t *testing.T) {
	at := func(h, m int) func(*world) {
		return func(w *world) { w.now = time.Date(2026, 12, 10, h, m, 0, 0, time.UTC) }
	}
	// an hour case is prepared (preflight and warm-up recorded) just before the
	// hour, then the clock moves into it; a clock that moves back is refused
	// by the journal's own guard and tested apart
	cases := []struct {
		name string
		pre  func(*world)
		set  func(*world)
		want string
	}{
		{"02:25", at(2, 20), at(2, 25), "the hour is excluded"},
		{"02:30", at(2, 20), at(2, 30), "the hour is excluded"},
		{"02:59", at(2, 20), at(2, 59), "the hour is excluded"},
		{"03:04", at(2, 20), at(3, 4), "the hour is excluded"},
		{"04:30", at(4, 20), at(4, 30), "the hour is excluded"},
		{"12:00", at(11, 55), at(12, 0), "the hour is excluded"},
		{"12:59", at(11, 55), at(12, 59), "the hour is excluded"},
		{"deploy", nil, func(w *world) { w.busy = []string{"deploy"} }, "deploy"},
		{"move", nil, func(w *world) { w.busy = []string{"move"} }, "move"},
		{"snapshot send", nil, func(w *world) { w.busy = []string{"snapshot-send"} }, "snapshot-send"},
		{"no freeze file on A", nil, func(w *world) { w.files[homeswitch.HostA] = false }, "freeze file is missing on node A"},
		{"no freeze file on B", nil, func(w *world) { w.files[homeswitch.HostB] = false }, "freeze file is missing on node B"},
		{"workflow enabled", nil, func(w *world) { w.wfOff = false }, "workflow is enabled"},
		{"main moved", nil, func(w *world) { w.head = "head2" }, "main's head moved"},
		{"preflight too old", nil, func(w *world) { w.now = w.now.Add(3 * time.Hour) }, "no preflight of this freeze"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			if c.pre != nil {
				c.pre(e.w)
			}
			e.prepare()
			c.set(e.w)
			res, err := e.p.Run(bg, e.opts())
			if err != nil || res.Outcome != OutRefused || !strings.Contains(res.Reason, c.want) {
				t.Fatalf("%v %v", res, err)
			}
			if e.w.acts != 0 {
				t.Fatalf("a refused start acted: %v", e.w.calls)
			}
		})
	}
	for _, c := range []struct {
		name   string
		hh, mm int
	}{{"02:24", 2, 24}, {"03:05", 3, 5}, {"04:24", 4, 24}, {"04:35", 4, 35}, {"11:59", 11, 59}, {"13:00", 13, 0}} {
		e := newEnv(t)
		at(c.hh, c.mm)(e.w)
		e.prepare()
		if r, err := e.p.Run(bg, e.opts()); err != nil || r.Outcome == OutRefused {
			t.Fatalf("%s should be allowed: %v %v\n%s", c.name, r, err, e.out)
		}
	}
	t.Run("no warm-up", func(t *testing.T) {
		e := newEnv(t)
		if _, err := e.p.Preflight(bg, e.opts()); err != nil {
			t.Fatal(err)
		}
		res, _ := e.p.Run(bg, e.opts())
		if res.Outcome != OutRefused || !strings.Contains(res.Reason, "warm-up") || e.w.acts != 0 {
			t.Fatalf("%v acts=%d", res, e.w.acts)
		}
	})
	t.Run("owner absent", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		res, _ := e.p.Run(bg, Options{})
		if res.Outcome != OutRefused || e.w.acts != 0 {
			t.Fatalf("%v", res)
		}
	})
	t.Run("the abort and the fix-forward are not held by the clock", func(t *testing.T) {
		e := newEnv(t)
		at(2, 15)(e.w)
		e.prepare()
		e.w.budget = 4
		_, _ = e.p.Run(bg, e.opts())
		e.w.budget = -1
		at(2, 45)(e.w)
		e.w.busy = []string{"deploy"}
		if r, err := e.p.Abort(bg, e.opts()); err != nil || r.Outcome != OutAborted {
			t.Fatalf("%v %v\n%s", r, err, e.out)
		}
	})
	t.Run("a busy read that fails is an error, not a go", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		e.w.busyErr = errors.New("cannot list units")
		if _, err := e.p.Run(bg, e.opts()); err == nil || e.w.acts != 0 {
			t.Fatalf("err=%v acts=%d", err, e.w.acts)
		}
	})
}

func TestEveryRefusalPrintsFactsAndAnInstruction(t *testing.T) {
	type tc struct {
		name   string
		reason homeswitch.Reason
		set    func(*world)
	}
	e1 := uint8(1)
	cases := []tc{
		{"epoch range", homeswitch.ReasonEpochRange, func(w *world) { c := w.F.B.Copy.Claim; c.Epoch = e1 + 3; w.F.B.Copy.Claim = c }},
		{"claim unreadable", homeswitch.ReasonClaimUnreadable, func(w *world) { w.F.B.Copy.Claim = homeswitch.Claim{Kind: homeswitch.ClaimUnparseable} }},
		{"A home but sites says B", homeswitch.ReasonAHomeSitesB, func(w *world) {
			w.F.A.Copy = homeswitch.Copy{Present: true, Claim: homeswitch.Claim{Kind: homeswitch.ClaimOK, Site: homeswitch.SiteA, Epoch: 2, Phase: homeswitch.PhaseHome}, Sites: homeswitch.SiteB}
			w.F.A.PG = true
		}},
		{"A claims without a marker", homeswitch.ReasonAClaimNoMarker, func(w *world) {
			w.F.A.Copy = homeswitch.Copy{Present: true, Claim: homeswitch.Claim{Kind: homeswitch.ClaimOK, Site: homeswitch.SiteA, Epoch: 2, Phase: homeswitch.PhasePromoting}}
		}},
		{"B home but fenced", homeswitch.ReasonBHomeFenced, func(w *world) { w.F.B.Left = 1 }},
		{"A boots new without a claim", homeswitch.ReasonBootANewNoClaim, func(w *world) { w.F.A.Boot = homeswitch.NewRole }},
		{"A left marker with A new", homeswitch.ReasonLeftAWithBootA, func(w *world) {
			w.F.A.Boot, w.F.A.Left, w.F.B.Left = homeswitch.NewRole, 2, 1
			w.F.B.Copy.Claim.Phase = homeswitch.PhaseQuiesced
			w.F.A.Copy = homeswitch.Copy{Present: true, Claim: homeswitch.Claim{Kind: homeswitch.ClaimOK, Site: homeswitch.SiteA, Epoch: 2, Phase: homeswitch.PhaseHome}}
		}},
		{"abort past the point", homeswitch.ReasonAbortPastPONR, func(w *world) { w.F = pastPONR(w.F); w.F.AbortIntent = true; w.abortID = w.currentIdent() }},
		{"no row matches", homeswitch.ReasonUnmatched, func(w *world) { w.F.B.Copy.Claim.Phase = homeswitch.PhasePromoting }},
		{"copy corrupt past the point", homeswitch.ReasonCopyCorrupt, func(w *world) { w.F = pastPONR(w.F); w.F.A.Copy.Corrupt = true }},
		{"system changed at W2", homeswitch.ReasonSystemChanged, func(w *world) {
			w.rec.BCur = "sb"
			r := w.rec
			w.recOn[homeswitch.HostA], w.recOn[homeswitch.HostB] = &r, &r
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.prepare()
			c.set(e.w)
			_, mapped, err := e.p.snapshot(bg)
			if err != nil {
				t.Fatal(err)
			}
			d := homeswitch.Next(mapped)
			if d.Kind != homeswitch.DecRefuse || d.Refusal.Reason != c.reason {
				t.Fatalf("the setup does not give %v: %+v", c.reason, d)
			}
			res, err := e.p.Run(bg, e.opts())
			if err != nil || res.Outcome != OutRefused {
				t.Fatalf("%v %v\n%s", res, err, e.out)
			}
			out := e.out.String()
			if !strings.Contains(out, d.Refusal.Instruction) {
				t.Errorf("the instruction is not printed:\n%s", out)
			}
			for _, fact := range []string{"node B: copy=", "node A: copy=", "markers:", "final:", "freeze record:"} {
				if !strings.Contains(out, fact) {
					t.Errorf("the facts are not printed (%q):\n%s", fact, out)
				}
			}
			if e.w.acts != 0 {
				t.Errorf("a refusal acted: %v", e.w.calls)
			}
		})
	}
	t.Run("a system outside the record", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		e.w.override["A.cur"] = "evil"
		res, err := e.p.Run(bg, e.opts())
		if err != nil || res.Outcome != OutRefused || !strings.Contains(e.out.String(), "do this:") || !strings.Contains(e.out.String(), "evil") {
			t.Fatalf("%v %v\n%s", res, err, e.out)
		}
	})
}

func TestPointOfNoReturnWaitsForTheOwner(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	res, err := e.p.Run(bg, e.opts())
	if err != nil || res.Outcome != OutOwner || res.Reason != "point-of-no-return" {
		t.Fatalf("%v %v\n%s", res, err, e.out)
	}
	if e.w.F.A.Boot != homeswitch.OldRole {
		t.Fatal("node A's boot profile was written before the owner's word")
	}
	if !e.w.F.A.Copy.Present {
		t.Fatal("node A should hold its copy at the wait")
	}
	// the abort still works from the wait
	if r, err := e.p.Abort(bg, e.opts()); err != nil || r.Outcome != OutAborted {
		t.Fatalf("%v %v", r, err)
	}
}

func TestErrorsAreNeverAbsence(t *testing.T) {
	for _, name := range []string{"A.Read", "B.Read", "B.ReadMarkers", "Ship.ReadFinal", "Freeze.ReadRecord", "Ctl.Running"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.prepare()
			e.w.readErr[name] = errors.New("garbled")
			res, err := e.p.Run(bg, e.opts())
			if err == nil || res.Outcome == OutWaitA {
				t.Fatalf("an unreadable fact was not an error: %v %v", res, err)
			}
			if e.w.acts != 0 {
				t.Fatalf("acted after an unreadable fact: %v", e.w.calls)
			}
		})
	}
	t.Run("unreachable is a fact", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		e.w.F.AUnreach = true
		res, err := e.p.Run(bg, e.opts())
		if err != nil || res.Outcome != OutWaitA || e.w.acts != 0 {
			t.Fatalf("%v %v acts=%d", res, err, e.w.acts)
		}
	})
	t.Run("A unreachable after the point of no return waits", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		e.w.F = pastPONR(e.w.F)
		e.w.F.AUnreach = true
		res, err := e.p.Run(bg, e.opts())
		if err != nil || res.Outcome != OutWaitA || e.w.acts != 0 {
			t.Fatalf("%v %v acts=%d", res, err, e.w.acts)
		}
	})
	t.Run("a journal that cannot be read does not license a start", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		if err := os.WriteFile(filepath.Join(e.dir, "journal.jsonl"), []byte("{\"kind\":\"preflight-passed\"}\nGARBAGE\n{\"kind\":\"x\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := e.p.Run(bg, e.opts())
		if err == nil || e.w.acts != 0 {
			t.Fatalf("err=%v acts=%d", err, e.w.acts)
		}
	})
}

func TestSecondProgramIsRefused(t *testing.T) {
	dir := t.TempDir()
	l := FlockLocker{Dir: dir}
	rel, err := l.Acquire(bg, "home-switch")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (FlockLocker{Dir: dir}).Acquire(bg, "home-switch"); !errors.Is(err, ErrLocked) {
		t.Fatalf("second flock: %v", err)
	}
	if err := rel(); err != nil {
		t.Fatal(err)
	}
	rel2, err := (FlockLocker{Dir: dir}).Acquire(bg, "home-switch")
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	rel2()
	// the program takes it on every command
	e := newEnv(t)
	e.prepare()
	hold, _ := e.p.d.Locker.Acquire(bg, "home-switch")
	defer hold()
	for name, fn := range map[string]func() error{
		"run":   func() error { _, err := e.p.Run(bg, e.opts()); return err },
		"abort": func() error { _, err := e.p.Abort(bg, e.opts()); return err },
		"dry":   func() error { o := e.opts(); o.DryRun = true; _, err := e.p.Run(bg, o); return err },
		"pre":   func() error { _, err := e.p.Preflight(bg, e.opts()); return err },
		"warm":  func() error { _, err := e.p.WarmUp(bg, e.opts()); return err },
	} {
		if err := fn(); !errors.Is(err, ErrLocked) {
			t.Errorf("%s ran beside another program: %v", name, err)
		}
	}
	if e.w.acts != 0 {
		t.Fatal("acts ran under a held lock")
	}
}

func TestCredentialCopiedAfterWriterStops(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.finishUntilPONRWait()
	if e.w.credA != e.w.credB {
		t.Fatal("the credential was not copied before node A was given a state")
	}
	// order: the copy comes after the last home unit stopped on B and before the snapshot
	idxCopy, idxSnap, idxStop := -1, -1, -1
	for i, c := range e.w.calls {
		switch {
		case c == "copy-credential":
			idxCopy = i
		case c == "snapshot-final-into-@state(A)":
			idxSnap = i
		case strings.HasPrefix(c, "stop(B"):
			idxStop = i
		}
	}
	if !(idxStop < idxCopy && idxCopy < idxSnap) {
		t.Fatalf("order wrong: stop %d copy %d snapshot %d in %v", idxStop, idxCopy, idxSnap, e.w.calls)
	}
	// a digest that drifts before the point of no return stops the crossing
	e.w.credB = "rotated"
	o := e.opts()
	o.ConfirmPONR = true
	if _, err := e.p.Run(bg, o); err == nil || !strings.Contains(err.Error(), "credential") || e.w.F.A.Boot != homeswitch.OldRole {
		t.Fatalf("a drifted credential did not stop the point of no return: %v", err)
	}
	// the writer still running: no copy
	e2 := newEnv(t)
	e2.prepare()
	rd, _, err := e2.p.snapshot(bg)
	if err != nil {
		t.Fatal(err)
	}
	if err := e2.p.ensureCredential(bg, rd, true); err == nil {
		t.Fatal("copied the credential while its writer runs")
	}
}

func (e *env) finishUntilPONRWait() {
	e.t.Helper()
	res, err := e.p.Run(bg, e.opts())
	if err != nil || res.Reason != "point-of-no-return" {
		e.t.Fatalf("%v %v\n%s", res, err, e.out)
	}
}

func TestScratchChecksPrecedeTheLeftMarker(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.finishUntilPONRWait()
	i := func(s string) int {
		for k, c := range e.w.calls {
			if strings.HasPrefix(c, s) {
				return k
			}
		}
		return -1
	}
	if !(i("scratch-verify-final") >= 0 && i("scratch-verify-final") < i("scratch-adopt-home") && i("scratch-adopt-home") < i("write-left-marker(B")) {
		t.Fatalf("W4 and W5 do not precede W6's first write: %v", e.w.calls)
	}
	e2 := newEnv(t)
	e2.prepare()
	e2.w.scratchErr = errors.New("scratch adopt-home failed")
	if _, err := e2.p.Run(bg, e2.opts()); err == nil {
		t.Fatal("a failed scratch run did not stop the program")
	}
	if hasCall(e2.w, "write-left-marker") || e2.w.F.B.Left != 0 {
		t.Fatalf("a left marker was written after a failed W5: %v", e2.w.calls)
	}
}

func TestOwnerActsAreNeverTheProgramsOwn(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	res, _ := e.p.Run(bg, e.opts())
	o := e.opts()
	o.ConfirmPONR = true
	res, err := e.p.Run(bg, o)
	if err != nil || res.Outcome != OutOwner || res.Reason != "dns" {
		t.Fatalf("%v %v\n%s", res, err, e.out)
	}
	if !strings.Contains(res.Instruction, "one.example") || !strings.Contains(res.Instruction, "does not touch DNS") {
		t.Fatalf("the DNS instruction does not say what to do: %s", res.Instruction)
	}
	// without the flag it waits; with the flag but with stale resolvers it waits too
	res, _ = e.p.Run(bg, e.opts())
	if res.Reason != "dns" || res.Outcome != OutOwner {
		t.Fatalf("%v", res)
	}
	o = e.opts()
	o.Confirm = "dns"
	res, _ = e.p.Run(bg, o)
	if res.Outcome != OutOwner || !strings.Contains(res.Instruction, "still answer the old address") {
		t.Fatalf("a confirmation without evidence went through: %v", res)
	}
	if _, ok, _ := e.p.confirmation("dns"); ok {
		t.Fatal("an unsupported confirmation was recorded")
	}
	// a flag for something the program is not waiting on is an error
	o.Confirm = "unfrozen"
	if _, err := e.p.Run(bg, o); err == nil {
		t.Fatal("a flag for another step was accepted")
	}
	e.w.dnsOK = true
	o.Confirm = "dns"
	res, _ = e.p.Run(bg, o)
	if res.Reason != "mail" {
		t.Fatalf("after DNS the next wait should be mail: %v", res)
	}
	o.Confirm = "mail"
	res, _ = e.p.Run(bg, o)
	if res.Reason != "pushed" || !(e.w.seededID != "") || !hasCall(e.w, "seed-source(A)") {
		t.Fatalf("%v seeded=%v", res, (e.w.seededID != ""))
	}
	// the refused push
	o.Confirm = "push-refused"
	res, _ = e.p.Run(bg, o)
	if res.Reason != "push-refused" || !strings.Contains(res.Instruction, "CI is never enabled while main lacks S") {
		t.Fatalf("%v", res)
	}
	// pushed, but main does not hold S: not accepted
	o.Confirm = "pushed"
	res, _ = e.p.Run(bg, o)
	if res.Outcome != OutOwner || !strings.Contains(res.Instruction, "does not contain") {
		t.Fatalf("%v", res)
	}
	e.w.mainHas["s-prime"] = true
	o.SwitchCommit = "s-prime"
	res, _ = e.p.Run(bg, o)
	if res.Reason != "unfrozen" {
		t.Fatalf("%v", res)
	}
	// the freeze still on: not accepted; the program never removes it
	o = e.opts()
	o.Confirm = "unfrozen"
	res, _ = e.p.Run(bg, o)
	if res.Outcome != OutOwner || !e.w.files[homeswitch.HostA] || !strings.Contains(res.Instruction, "freeze file is still on") {
		t.Fatalf("%v", res)
	}
	e.w.files[homeswitch.HostA], e.w.files[homeswitch.HostB], e.w.wfOff = false, false, false
	res, err = e.p.Run(bg, o)
	if err != nil || res.Outcome != OutDone {
		t.Fatalf("%v %v", res, err)
	}
	// nothing in the whole run is a delete, a DNS write or a mail act
	for _, c := range e.w.calls {
		if strings.Contains(c, "delete") || strings.Contains(strings.ToLower(c), "dns") || strings.Contains(strings.ToLower(c), "mail") {
			t.Errorf("the program did %q", c)
		}
	}
}

func TestOnlyTheAbortDeletesAndOnlyTheCopy(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.finishUntilPONRWait()
	if r, err := e.p.Abort(bg, e.opts()); err != nil || r.Outcome != OutAborted {
		t.Fatalf("%v %v", r, err)
	}
	n := 0
	for _, c := range e.w.calls {
		if strings.Contains(c, "delete") {
			n++
			if c != "delete-@state(A)" {
				t.Errorf("unexpected delete %q", c)
			}
		}
	}
	if n != 1 {
		t.Fatalf("the abort deleted %d things: %v", n, e.w.calls)
	}
	// the left marker came first (I1)
	li, di := -1, -1
	for i, c := range e.w.calls {
		if strings.HasPrefix(c, "write-left-marker(A") {
			li = i
		}
		if c == "delete-@state(A)" {
			di = i
		}
	}
	if !(li >= 0 && li < di) {
		t.Fatalf("node A's left marker must precede the delete: %v", e.w.calls)
	}
}

func TestNoProgressIsAnError(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.noEffect["stop-computers"] = true
	_, err := e.p.Run(bg, e.opts())
	if !errors.Is(err, ErrNoProgress) {
		t.Fatalf("got %v", err)
	}
	if n := strings.Count(strings.Join(e.w.calls, ","), "stop-computers"); n != 2 {
		t.Fatalf("the action was tried %d times; the bound is two", n)
	}
}

func TestEveryActionKindIsPerformed(t *testing.T) {
	want := map[homeswitch.Kind]string{
		homeswitch.KStopComputers: "stop-computers", homeswitch.KStartComputers: "start-computers",
		homeswitch.KWriteClaim: "write-claim", homeswitch.KWriteHeads: "write-heads", homeswitch.KStopUnit: "stop(",
		homeswitch.KStartUnit: "start(", homeswitch.KSnapFinal: "snapshot-final(B)", homeswitch.KShipFinal: "ship-final(A)",
		homeswitch.KWriteLeft: "write-left-marker", homeswitch.KSetRO: "set-read-only", homeswitch.KUnmount: "unmount",
		homeswitch.KProfile: "boot-profile", homeswitch.KActivate: "activate", homeswitch.KSnapshotA: "snapshot-final-into-@state(A)",
		homeswitch.KDeleteStateA: "delete-@state(A)", homeswitch.KAdoptHome: "adopt-home(A)", homeswitch.KSyncPtrs: "sync-service-pointers(A)",
		homeswitch.KWriteAbort: "write-abort-intent", homeswitch.KClearAbort: "delete-abort-intent", homeswitch.KMount: "mount",
		homeswitch.KWriteMark: "write-promote-mark(B)",
	}
	acts := map[homeswitch.Kind]homeswitch.Action{
		homeswitch.KStopComputers: homeswitch.StopComputers(), homeswitch.KStartComputers: homeswitch.StartComputers(),
		homeswitch.KWriteClaim: homeswitch.WriteClaim(homeswitch.HostB, homeswitch.Claim{Kind: homeswitch.ClaimOK, Site: homeswitch.SiteB, Epoch: 1, Phase: homeswitch.PhaseQuiesced}),
		homeswitch.KWriteHeads: homeswitch.WriteHeads(), homeswitch.KStopUnit: homeswitch.StopUnit(homeswitch.HostB, homeswitch.UnitPG),
		homeswitch.KStartUnit: homeswitch.StartUnit(homeswitch.HostB, homeswitch.UnitPG), homeswitch.KSnapFinal: homeswitch.SnapFinal(),
		homeswitch.KShipFinal: homeswitch.ShipFinal(), homeswitch.KWriteLeft: homeswitch.WriteLeft(homeswitch.HostB, 1),
		homeswitch.KSetRO: homeswitch.SetRO(homeswitch.HostB, true), homeswitch.KUnmount: homeswitch.Unmount(homeswitch.HostB),
		homeswitch.KProfile: homeswitch.Profile(homeswitch.HostB, homeswitch.NewRole), homeswitch.KActivate: homeswitch.Activate(homeswitch.HostB),
		homeswitch.KSnapshotA: homeswitch.SnapshotA(), homeswitch.KDeleteStateA: homeswitch.DeleteStateA(), homeswitch.KAdoptHome: homeswitch.AdoptHome(),
		homeswitch.KSyncPtrs: homeswitch.SyncPtrs(), homeswitch.KWriteAbort: homeswitch.WriteAbort(), homeswitch.KClearAbort: homeswitch.ClearAbort(),
		homeswitch.KMount: homeswitch.Mount(homeswitch.HostB), homeswitch.KWriteMark: homeswitch.WriteMark(),
	}
	for k := homeswitch.KStopComputers; k <= homeswitch.KWriteMark; k++ {
		e := newEnv(t)
		e.w.hook = nil
		e.w.F.Final = homeswitch.Final{OnB: true, OnA: true, PinB: true, PinA: true, Clean: true, Gen: true, Claim: homeswitch.Claim{Kind: homeswitch.ClaimAbsent}}
		if k == homeswitch.KDeleteStateA {
			e.w.F.A.Copy = homeswitch.Copy{Present: true, Claim: homeswitch.Claim{Kind: homeswitch.ClaimAbsent}}
		}
		a, ok := acts[k]
		if !ok {
			t.Fatalf("kind %d has no test", k)
		}
		rd, f, err := e.p.snapshot(bg)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.p.perform(bg, rd, f, a); err != nil {
			t.Fatalf("%v: %v", a, err)
		}
		if len(e.w.calls) != 1 || !strings.HasPrefix(e.w.calls[0], want[k]) {
			t.Errorf("%v performed %v, want one call starting %q", a, e.w.calls, want[k])
		}
	}
	e := newEnv(t)
	rd, f, _ := e.p.snapshot(bg)
	if err := e.p.perform(bg, rd, f, homeswitch.Action{Kind: 99}); err == nil || e.w.acts != 0 {
		t.Fatal("an unknown action kind was performed")
	}
	// a claim that is not OK is never written
	if err := e.p.perform(bg, rd, f, homeswitch.WriteClaim(homeswitch.HostB, homeswitch.Claim{})); err == nil || e.w.acts != 0 {
		t.Fatal("an absent claim was written")
	}
}

func TestMappingGivesTheSameDecisions(t *testing.T) {
	check := func(e *env, where string) {
		t.Helper()
		_, f, err := e.p.snapshot(bg)
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		a, b := homeswitch.Next(e.w.F), homeswitch.Next(f)
		if a.Kind != b.Kind || a.Refusal != b.Refusal || len(a.Script) != len(b.Script) || (len(a.Script) > 0 && a.Script[0] != b.Script[0]) {
			t.Fatalf("%s: the model decides %+v on its facts and %+v on the mapped reading", where, a, b)
		}
	}
	e := newEnv(t)
	e.prepare()
	o := e.opts()
	o.ConfirmPONR = true
	for i := 0; i < 80; i++ {
		check(e, fmt.Sprintf("forward after %d acts", e.w.acts))
		e.w.budget = 3
		_, _ = e.p.Run(bg, o)
		e.w.budget = -1
		if e.w.F.A.Boot == homeswitch.NewRole && e.w.F.Computers && e.w.F.A.Vmctl {
			break
		}
	}
	// reboots and unreachable states
	for _, id := range []homeswitch.HostID{homeswitch.HostA, homeswitch.HostB} {
		e2 := newEnv(t)
		e2.prepare()
		for i := 0; i < 12; i++ {
			e2.w.budget = 3
			_, _ = e2.p.Run(bg, e2.opts())
			e2.w.budget = -1
			check(e2, "before reboot")
			e2.w.Reboot(id)
			check(e2, "after reboot")
			e2.w.F.AUnreach = true
			check(e2, "A unreachable")
			e2.w.F.AUnreach = false
		}
	}
}

func TestMappingRefusesWhatItCannotMap(t *testing.T) {
	c := testConfig()
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	base := func() Reading {
		w := newWorld(t)
		w.now = now
		return Reading{A: w.hostReading(homeswitch.HostA), B: w.hostReading(homeswitch.HostB), Record: w.rec,
			Markers: Markers{StageID: Ident{1, 1}, Stage: StagePre}, Computers: ComputersReading{6, 6},
			Final: FinalReading{OnB: No, OnA: No}}
	}
	if _, err := c.ToFacts(base(), now); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Reading){
		"left marker above 250":     func(r *Reading) { r.B.Left = At(999) },
		"left marker unknown":       func(r *Reading) { r.B.Left = EpochReading{} },
		"unknown boot":              func(r *Reading) { r.A.BootToplevel = "x" },
		"empty boot":                func(r *Reading) { r.A.BootToplevel = "" },
		"unknown current":           func(r *Reading) { r.B.CurToplevel = "x" },
		"unknown sites":             func(r *Reading) { r.B.SitesHome = "node-z" },
		"sites not readable":        func(r *Reading) { r.B.SitesKnown = Unknown },
		"abort from another record": func(r *Reading) { r.Markers.AbortID = Ident{0, 0}; r.Markers.AbortID = Ident{9, 1} },
		"abort of another epoch":    func(r *Reading) { r.Markers.AbortID = Ident{1, 3} },
		"heads of another record":   func(r *Reading) { r.Markers.HeadsID = Ident{7, 1} },
		"stage of another record":   func(r *Reading) { r.Markers.StageID = Ident{2, 1} },
		"stage missing":             func(r *Reading) { r.Markers = Markers{} },
		"stage unknown value":       func(r *Reading) { r.Markers.Stage = "maybe" },
		"freeze record epoch":       func(r *Reading) { r.Record.Epoch = 400 },
		"record's own system":       func(r *Reading) { r.Record.ABoot = "x" },
		"record without a pair":     func(r *Reading) { r.Record.AID = "" },
		"another host pair":         func(r *Reading) { r.A.Identity = "someone-else" },
		"host clock skewed":         func(r *Reading) { r.B.Now = now.Add(5 * time.Minute) },
		"host clock missing":        func(r *Reading) { r.A.Now = time.Time{} },
		"boot id empty":             func(r *Reading) { r.B.BootID = "" },
		"content id empty":          func(r *Reading) { r.B.ContentID = "" },
		"content rev empty":         func(r *Reading) { r.B.ContentRev = "" },
		"copy whole unknown": func(r *Reading) {
			r.A.CopyPresent, r.A.CopyWhole, r.A.SitesKnown, r.A.ContentID, r.A.ContentRev, r.A.Claim = Yes, Unknown, Yes, "x", "y", ClaimReading{State: ClaimAbsent}
		},
		"claim unread":              func(r *Reading) { r.B.Claim = ClaimReading{} },
		"mounted unknown":           func(r *Reading) { r.B.Mounted = Unknown },
		"state held unknown":        func(r *Reading) { r.B.StateHeld = Unknown },
		"others unknown":            func(r *Reading) { r.B.Others = Unknown },
		"ptr synced unknown":        func(r *Reading) { r.A.PtrSynced = Unknown },
		"copy present unknown":      func(r *Reading) { r.A.CopyPresent = Unknown },
		"computers zero total":      func(r *Reading) { r.Computers = ComputersReading{} },
		"computers more than total": func(r *Reading) { r.Computers = ComputersReading{7, 6} },
		"final presence unknown":    func(r *Reading) { r.Final.OnB = Unknown },
		"final present, id empty": func(r *Reading) {
			r.Final = FinalReading{OnB: Yes, OnA: No, PinB: Yes, Corrupt: No, Clean: Yes, SourceRev: "r", BootID: "b", ContentID: "d", Claim: ClaimReading{State: ClaimAbsent}}
		},
		"final present, pin unknown": func(r *Reading) {
			r.Final = FinalReading{OnB: Yes, OnA: No, ID: "f", Corrupt: No, Clean: Yes, SourceRev: "r", BootID: "b", ContentID: "d", Claim: ClaimReading{State: ClaimAbsent}}
		},
	}
	for name, mut := range cases {
		rd := base()
		mut(&rd)
		if _, err := c.ToFacts(rd, now); err == nil {
			t.Errorf("%s: mapped without an error", name)
		}
	}
	rd := base()
	rd.B.Claim.Epoch = 300 // a claim past the range is unreadable, not absent
	if f, err := c.ToFacts(rd, now); err != nil || f.B.Copy.Claim.Kind != homeswitch.ClaimUnparseable {
		t.Fatalf("%v %v", f.B.Copy.Claim, err)
	}
	rd = base()
	rd.B.Claim.Site = "node-z" // a claim naming a site we do not know is unreadable, not absent
	if f, err := c.ToFacts(rd, now); err != nil || f.B.Copy.Claim.Kind != homeswitch.ClaimUnparseable {
		t.Fatalf("%v %v", f.B.Copy.Claim, err)
	}
	// node A unreachable: nothing about node A is carried, and its absence is not an error
	rd = base()
	rd.AUnreach = true
	rd.A = HostReading{}
	rd.Computers = ComputersReading{}
	if f, err := c.ToFacts(rd, now); err != nil || f.A.Copy.Present {
		t.Fatalf("%v %v", f.A.Copy.Present, err)
	}
	// an identifier that is empty is never equal to another empty one
	var in interner
	if _, err := in.id("x", ""); err == nil {
		t.Fatal("an empty identifier was interned")
	}
	for i := 0; i < 300; i++ {
		if _, err := in.id("x", fmt.Sprint(i)); err != nil {
			return
		}
	}
	t.Fatal("the interner wrapped past 250 identifiers")
}

func TestFreeze(t *testing.T) {
	mk := func() *env {
		e := newEnv(t)
		e.w.files = map[homeswitch.HostID]bool{}
		e.w.recOn = map[homeswitch.HostID]*FreezeRecord{}
		e.w.stagePresent, e.w.stageID = false, Ident{}
		return e
	}
	o := Options{OwnerPresent: true, SA: "sa", SB: "sb", SCommit: "scommit"}
	e := mk()
	res, err := e.p.Freeze(bg, o)
	if err != nil || res.Outcome != OutFrozen {
		t.Fatalf("%v %v", res, err)
	}
	if !e.w.files[homeswitch.HostA] || !e.w.files[homeswitch.HostB] || e.w.recOn[homeswitch.HostA] == nil || *e.w.recOn[homeswitch.HostA] != *e.w.recOn[homeswitch.HostB] {
		t.Fatal("the freeze was not written on both hosts")
	}
	r := e.w.recOn[homeswitch.HostB]
	if r.Epoch != 1 || r.GA0 != "ga0" || r.GB0 != "gb0" || r.MainHead != "head1" || r.ID != 1 {
		t.Fatalf("%+v", r)
	}
	for name, mut := range map[string]func(*env){
		"workflow enabled":   func(e *env) { e.w.wfOff = false },
		"B not home":         func(e *env) { e.w.F.B.Copy.Claim.Phase = homeswitch.PhaseQuiesced },
		"A holds a state":    func(e *env) { e.w.F.A.Copy.Present = true },
		"left marker":        func(e *env) { e.w.F.B.Left = 1 },
		"A running not boot": func(e *env) { e.w.override["A.cur"] = "ga1" },
		"A unreachable":      func(e *env) { e.w.F.AUnreach = true },
	} {
		e := mk()
		mut(e)
		if _, err := e.p.Freeze(bg, o); err == nil {
			t.Errorf("%s: froze", name)
		}
		if e.w.acts != 0 {
			t.Errorf("%s: wrote before refusing", name)
		}
	}
	e = mk()
	bad := o
	bad.SA = "ga0"
	if _, err := e.p.Freeze(bg, bad); err == nil || e.w.acts != 0 {
		t.Fatal("S_A equal to the present system was accepted")
	}
	if _, err := e.p.Freeze(bg, Options{}); err == nil {
		t.Fatal("a freeze without S was accepted")
	}
}

func TestPreflightRecordsOnlyAFullPass(t *testing.T) {
	for _, id := range AllChecks {
		e := newEnv(t)
		e.w.probeFail[id] = true
		res, err := e.p.Preflight(bg, e.opts())
		if err != nil || res.Outcome != OutRefused || !strings.Contains(e.out.String(), string(id)) {
			t.Fatalf("%s: %v %v", id, res, err)
		}
		if _, ok, _ := e.p.licence(KindPreflight, ""); ok {
			t.Fatalf("%s: a failed preflight was recorded", id)
		}
	}
	e := newEnv(t)
	e.w.probeErr = errors.New("host down")
	if _, err := e.p.Preflight(bg, e.opts()); err == nil {
		t.Fatal("a probe error passed")
	}
	if _, ok, _ := e.p.licence(KindPreflight, ""); ok {
		t.Fatal("recorded after an error")
	}
	for name, mut := range map[string]func(*world){
		"excluded hour":   func(w *world) { w.now = time.Date(2026, 12, 10, 2, 40, 0, 0, time.UTC) },
		"freeze file":     func(w *world) { w.files[homeswitch.HostB] = false },
		"A holds a state": func(w *world) { w.F.A.Copy.Present = true },
		"a deploy":        func(w *world) { w.busy = []string{"deploy"} },
	} {
		e := newEnv(t)
		mut(e.w)
		if res, _ := e.p.Preflight(bg, e.opts()); res.Outcome != OutRefused {
			t.Errorf("%s: preflight passed", name)
		}
	}
}

func TestJournalTornTailAndMiddleDamage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "j")
	j, _ := OpenFileJournal(path)
	for i := 0; i < 3; i++ {
		if err := j.Append(Entry{Kind: KindIntent, Label: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	// a crash cut the fourth line
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"seq":4,"kind":"intent","lab`)
	f.Close()
	j2, err := OpenFileJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	es, err := j2.Entries()
	if err != nil || len(es) != 4 || es[3].Kind != KindSealed {
		t.Fatalf("%v %v", es, err)
	}
	if err := j2.Append(Entry{Kind: KindDone, Label: "after"}); err != nil {
		t.Fatal(err)
	}
	if es, err = j2.Entries(); err != nil || len(es) != 5 || es[4].Seq != 5 {
		t.Fatalf("%v %v", es, err)
	}
	j3, err := OpenFileJournal(path)
	if err != nil {
		t.Fatalf("a sealed journal does not reopen: %v", err)
	}
	if es, _ = j3.Entries(); len(es) != 5 {
		t.Fatal("reopen lost entries")
	}
	// middle damage is refused
	b, _ := os.ReadFile(path)
	lines := strings.Split(string(b), "\n")
	lines[0] = "garbage"
	os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600)
	if _, err := OpenFileJournal(path); err == nil {
		t.Fatal("a damaged middle line was skipped")
	}
}

func TestAppendFsyncsAndCreatesDurably(t *testing.T) {
	// the file exists with the entry on disk the moment Append returns
	path := filepath.Join(t.TempDir(), "j")
	j, _ := OpenFileJournal(path)
	if err := j.Append(Entry{Kind: KindStart}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), `"kind":"start"`) || !strings.HasSuffix(string(b), "\n") {
		t.Fatalf("%q %v", b, err)
	}
}

func TestExcludedNow(t *testing.T) {
	for _, c := range []struct {
		h, m int
		bad  bool
	}{{2, 24, false}, {2, 25, true}, {3, 4, true}, {3, 5, false}, {4, 24, false}, {4, 25, true}, {4, 34, true}, {4, 35, false}, {11, 59, false}, {12, 0, true}, {12, 59, true}, {13, 0, false}} {
		if _, bad := ExcludedNow(time.Date(2026, 12, 10, c.h, c.m, 0, 0, time.UTC)); bad != c.bad {
			t.Errorf("%02d:%02d excluded=%v", c.h, c.m, bad)
		}
	}
	// the clock is read in UTC
	loc := time.FixedZone("x", 5*3600)
	if _, bad := ExcludedNow(time.Date(2026, 12, 10, 7, 40, 0, 0, loc)); !bad {
		t.Error("07:40 at +05:00 is 02:40 UTC")
	}
}
