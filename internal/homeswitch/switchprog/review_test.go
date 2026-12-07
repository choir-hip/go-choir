package switchprog

// Tests for the classes the first review found (identity, the point of no
// return, unknown readings, guards past the point, the refused-push recovery,
// the clock, the fakes). Each says what change makes it fail.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

func freezeOpts() Options { return Options{OwnerPresent: true, SA: "sa", SB: "sb", SCommit: "scommit"} }

// crossPONR runs the program with the owner's word until node A's boot profile
// is new and the activation is done.
func (e *env) crossPONR() {
	e.t.Helper()
	o := e.opts()
	o.ConfirmPONR = true
	for i := 0; i < 60 && !(e.w.F.A.Boot == homeswitch.NewRole && e.w.F.A.Cur == homeswitch.NewRole); i++ {
		e.w.budget = 3
		_, _ = e.p.Run(bg, o)
	}
	e.w.budget = -1
	if e.w.F.A.Cur != homeswitch.NewRole {
		e.t.Fatal("did not cross the point of no return")
	}
}

// ---- 1. identity

// Change that makes it fail: Freeze not archiving the markers, or a marker
// consumed without its identity, or a second freeze reusing the first's
// preflight.
func TestSecondAttemptAfterAbortAtEveryStep(t *testing.T) {
	_, n := referenceEnd(t)
	second := 0
	for k := 0; k <= n; k++ {
		e := newEnv(t)
		e.prepare()
		e.w.budget = k
		if k > 0 {
			_, _ = e.p.Run(bg, e.opts())
		}
		e.w.budget = -1
		res, err := e.p.Abort(bg, e.opts())
		if err != nil {
			t.Fatalf("k=%d: %v", k, err)
		}
		if res.Outcome != OutAborted {
			continue // past the point of no return: no second attempt from an abort
		}
		// the second attempt: freeze again, prepare again, and a whole run
		fr, err := e.p.Freeze(bg, freezeOpts())
		if err != nil || fr.Outcome != OutFrozen {
			t.Fatalf("k=%d: second freeze: %v %v\n%s", k, fr, err, e.out)
		}
		if e.w.recOn[homeswitch.HostB].ID != 2 {
			t.Fatalf("k=%d: the second freeze did not advance the record id", k)
		}
		e.prepare()
		e.finish()
		f := e.w.F
		if !(f.A.Copy.Claim.Phase == homeswitch.PhaseHome && f.A.Vmctl && f.A.PG && f.Computers && f.A.Copy.Claim.Site == homeswitch.SiteA) {
			t.Fatalf("k=%d: the second attempt did not end home on A: %s", k, e.w.summary())
		}
		second++
	}
	if second < 10 {
		t.Fatalf("only %d second attempts ran", second)
	}
}

func TestFreezeInvalidatesPreflightAndWarmup(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	if r, err := e.p.Freeze(bg, freezeOpts()); err != nil || r.Outcome != OutFrozen {
		t.Fatalf("%v %v", r, err)
	}
	e.w.acts, e.w.calls = 0, nil
	res, err := e.p.Run(bg, e.opts())
	if err != nil || e.w.acts != 0 {
		t.Fatalf("%v %v acts=%v", res, err, e.w.calls)
	}
	if !strings.Contains(res.Reason, "no preflight of this freeze") {
		t.Fatalf("an old freeze's preflight licensed the new one: %v", res)
	}
	if hasCall(e.w, "stop-computers") {
		t.Fatal("started on another freeze's preflight")
	}
}

func TestStaleMarkersAreArchivedByFreezeAndRefusedByRun(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	// a leftover abort intent and heads of record 1, under record 1's identity
	e.w.F.AbortIntent, e.w.abortID = true, Ident{1, 1}
	e.w.F.Heads, e.w.headsID = homeswitch.Heads{Present: true, BootID: 1}, Ident{1, 1}
	// record 2 appears on the hosts without the archive (a partial freeze): refused, never reused
	r := *e.w.recOn[homeswitch.HostB]
	r.ID = 2
	e.w.recOn[homeswitch.HostA], e.w.recOn[homeswitch.HostB] = &r, &r
	_, err := e.p.Run(bg, e.opts())
	if err == nil || !strings.Contains(err.Error(), "stage file") {
		t.Fatalf("a stage of another record was not refused: %v", err)
	}
	// freeze archives them with evidence in the journal
	e = newEnv(t)
	e.w.F.AbortIntent, e.w.abortID = true, Ident{1, 1}
	e.w.F.Heads, e.w.headsID = homeswitch.Heads{Present: true, BootID: 1}, Ident{1, 1}
	if r, err := e.p.Freeze(bg, freezeOpts()); err != nil || r.Outcome != OutFrozen {
		t.Fatalf("%v %v", r, err)
	}
	if e.w.archived != 1 || e.w.F.AbortIntent || e.w.F.Heads.Present {
		t.Fatalf("the leftovers were not archived: %d", e.w.archived)
	}
	es, _ := e.j.Entries()
	found := false
	for _, x := range es {
		if x.Kind == KindFreeze && x.Label == "markers-found" && strings.Contains(x.Detail, "abort at {RecordID:1 Epoch:1}") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the journal has no evidence of what was archived: %+v", es)
	}
	e.prepare()
	e.finish()
}

func TestJournalOfAnotherPairOrAttemptLicensesNothing(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	// another pair: refused outright
	if err := e.j.Append(Entry{At: e.w.now, Kind: KindOwner, Label: "unfrozen", RecordID: 1, Epoch: 1, Pair: "x|y"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.p.Run(bg, e.opts()); err == nil || !strings.Contains(err.Error(), "another host pair") || e.w.acts != 0 {
		t.Fatalf("err=%v acts=%d", err, e.w.acts)
	}
	// another record and another epoch on the same pair: ignored, never used
	e = newEnv(t)
	e.prepare()
	for _, l := range []string{"dns", "mail", "pushed", "unfrozen"} {
		for _, id := range []Ident{{9, 1}, {1, 9}} {
			if err := e.j.Append(Entry{At: e.w.now, Kind: KindOwner, Label: l, Detail: "forged", RecordID: id.RecordID, Epoch: id.Epoch, Pair: "idA|idB"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.crossPONR()
	res, err := e.p.Run(bg, e.opts())
	if err != nil || res.Reason != "dns" {
		t.Fatalf("a foreign confirmation skipped the DNS step: %v %v", res, err)
	}
	// and a journal entry without identity does not license a start
	e = newEnv(t)
	for _, k := range []string{KindPreflight, KindWarmup} {
		_ = e.j.Append(Entry{At: e.w.now, Kind: k})
	}
	if res, _ := e.p.Run(bg, e.opts()); res.Outcome != OutRefused {
		t.Fatalf("%v", res)
	}
}

// ---- 2. the point of no return

func TestMarkIsDurableBeforeAnyStateOnA(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.finish()
	mark, snap := -1, -1
	for i, c := range e.w.calls {
		if c == "write-promote-mark(B)" {
			mark = i
		}
		if c == "snapshot-final-into-@state(A)" {
			snap = i
		}
	}
	if mark < 0 || snap < 0 || mark > snap {
		t.Fatalf("the promote mark must precede node A's first state: %v", e.w.calls)
	}
}

// Change that makes it fail: licensing the abort on "mark absent" or on an
// absent stage file.
func TestAbortIsNeverLicensedByAbsence(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.F.AUnreach = true
	e.w.stagePresent = false
	res, err := e.p.Abort(bg, e.opts())
	if err == nil || !strings.Contains(err.Error(), "stage file") || e.w.acts != 0 || e.w.F.AbortIntent {
		t.Fatalf("%v %v acts=%d", res, err, e.w.acts)
	}
	e = newEnv(t)
	e.prepare()
	e.w.F.AUnreach = true
	e.w.stageID = Ident{5, 5} // another attempt's stage
	if _, err := e.p.Abort(bg, e.opts()); err == nil || e.w.acts != 0 {
		t.Fatalf("a foreign stage licensed the abort: %v", err)
	}
}

// Change that makes it fail: zeroing node A's good reading when the controller
// or the record read on node A reports it unreachable.
func TestAGoodReadingIsNeverDiscardedForAnotherInterface(t *testing.T) {
	for _, name := range []string{"Ctl.Running", "Freeze.ReadRecord.A", "Ship.ReadFinal"} {
		e := newEnv(t)
		e.prepare()
		e.crossPONR()
		e.w.readErr[name] = ErrUnreachable
		acts := e.w.acts
		res, err := e.p.Abort(bg, e.opts())
		if !errors.Is(err, ErrAFlapped) && !(name == "Ship.ReadFinal" && err != nil) {
			t.Fatalf("%s: got %v %v", name, res, err)
		}
		if e.w.acts != acts || e.w.F.AbortIntent {
			t.Fatalf("%s: an abort was written past the point of no return", name)
		}
	}
}

func TestResumedAbortReestablishesTheProof(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	_, _ = e.p.Run(bg, e.opts()) // to the owner's question, A holds its promoting copy
	e.w.budget = 1
	_, _ = e.p.Abort(bg, e.opts()) // the intent only
	e.w.budget = -1
	if !e.w.F.AbortIntent {
		t.Fatal("the intent was not written")
	}
	e.w.F.A.Boot = homeswitch.NewRole // someone crossed it meanwhile
	acts := e.w.acts
	res, err := e.p.Abort(bg, e.opts())
	if err != nil || res.Outcome != OutRefused || e.w.acts != acts {
		t.Fatalf("a resumed abort ran past the point of no return: %v %v", res, err)
	}
	// and the abort rows of drive check it too
	res, err = e.p.Run(bg, e.opts())
	if err != nil || res.Outcome != OutRefused || e.w.acts != acts {
		t.Fatalf("%v %v", res, err)
	}
}

func TestAbortWhenAUnreachableAndAlreadyStartedWaitsNotPartial(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.F.B.Copy.Claim.Phase = homeswitch.PhaseQuiesced // node B is not restored yet
	e.w.F.Mark, e.w.F.AbortIntent, e.w.abortID, e.w.F.AUnreach = true, true, e.w.currentIdent(), true
	res, err := e.p.Run(bg, e.opts())
	if err != nil || res.Outcome != OutWaitA || e.w.acts != 0 {
		t.Fatalf("%v %v", res, err)
	}
}

func TestAbortProofChecksTheWholeStartingState(t *testing.T) {
	for name, mut := range map[string]func(*world){
		"one computer of six":      func(w *world) { one := 1; w.runningOverride = &one },
		"a computer not ready":     func(w *world) { w.verifyErr = errors.New("one is not ready") },
		"deploy user not restored": func(w *world) { w.deploy = false },
		"node A still runs a unit": func(w *world) { w.F.A.Others = true },
	} {
		e := newEnv(t)
		e.prepare()
		e.w.budget = 6
		_, _ = e.p.Run(bg, e.opts())
		e.w.budget = -1
		if res, err := e.p.Abort(bg, e.opts()); err != nil || res.Outcome != OutAborted {
			t.Fatalf("%s: setup: %v %v", name, res, err)
		}
		// the abort restored everything; now one thing is wrong and it is not proved
		mut(e.w)
		rd, f, _ := e.p.snapshot(bg)
		res, err := e.p.proveAbort(bg, rd, f)
		if err != nil || res.Outcome != OutRefused {
			t.Errorf("%s: the abort was proved: %v %v", name, res, err)
		}
	}
}

// ---- 3. unknown is not a value

// Change that makes it fail: mapping a Tri, an EpochReading, an id or a
// listing that was not known as no, none or equal.
func TestEveryUnknownReadingRefusesAtTheStart(t *testing.T) {
	keys := []string{"A.CopyPresent", "A.Mounted", "A.ReadOnly", "A.PG", "A.Vmctl", "A.Others", "A.OthersStale", "A.PtrSynced", "A.StateHeld",
		"A.Left", "A.Now", "A.Identity", "B.CopyPresent", "B.Mounted", "B.ReadOnly", "B.PG", "B.Vmctl", "B.Others", "B.StateHeld", "B.Left",
		"B.BootID", "B.SitesKnown", "B.ContentID", "B.ContentRev", "B.Claim", "B.Now", "B.Identity"}
	for _, k := range keys {
		e := newEnv(t)
		e.prepare()
		e.w.unknown[k] = true
		res, err := e.p.Run(bg, e.opts())
		if err == nil && res.Outcome != OutRefused {
			t.Errorf("%s unknown: the program went on: %v", k, res)
		}
		if e.w.acts != 0 {
			t.Errorf("%s unknown: acted: %v", k, e.w.calls)
		}
	}
	for name, mut := range map[string]func(*world){
		"busy listing incomplete": func(w *world) { w.busyIncomplete = true },
		"busy listing failed":     func(w *world) { w.busyErr = errors.New("systemctl failed") },
	} {
		e := newEnv(t)
		e.prepare()
		mut(e.w)
		if _, err := e.p.Run(bg, e.opts()); err == nil || e.w.acts != 0 {
			t.Errorf("%s: err=%v acts=%d", name, err, e.w.acts)
		}
		if _, err := e.p.Freeze(bg, freezeOpts()); err == nil || e.w.acts != 0 {
			t.Errorf("%s: freeze err=%v", name, err)
		}
	}
	e := newEnv(t)
	e.w.probeUnknown[P9] = true
	if _, err := e.p.Preflight(bg, e.opts()); err == nil {
		t.Error("a check that could not be made passed the preflight")
	}
	if _, ok, _ := e.p.licence(KindPreflight, ""); ok {
		t.Error("recorded")
	}
}

func TestUnknownFinalIsRefusedOnceItExists(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.budget = 8
	_, _ = e.p.Run(bg, e.opts())
	e.w.budget = -1
	if !e.w.F.Final.OnB {
		t.Fatal("no final yet")
	}
	acts := e.w.acts
	for _, k := range []string{"Final.ID", "Final.OnB"} {
		e.w.unknown[k] = true
		if _, err := e.p.Run(bg, e.opts()); err == nil || e.w.acts != acts {
			t.Errorf("%s: err=%v acts=%d", k, err, e.w.acts-acts)
		}
		delete(e.w.unknown, k)
	}
}

func TestConfigRefusesEmptyPublicNames(t *testing.T) {
	if err := DefaultConfig().Validate(); err == nil || !strings.Contains(err.Error(), "PublicNames") {
		t.Fatalf("%v", err)
	}
	e := newEnv(t)
	cfg := testConfig()
	cfg.PublicNames = nil
	e.p = New(cfg, e.w.deps(e.j), e.out)
	for name, fn := range map[string]func() error{
		"run":       func() error { _, err := e.p.Run(bg, e.opts()); return err },
		"abort":     func() error { _, err := e.p.Abort(bg, e.opts()); return err },
		"freeze":    func() error { _, err := e.p.Freeze(bg, freezeOpts()); return err },
		"preflight": func() error { _, err := e.p.Preflight(bg, e.opts()); return err },
	} {
		if err := fn(); err == nil || !strings.Contains(err.Error(), "PublicNames") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if e.w.acts != 0 {
		t.Fatal("acted with an empty PublicNames")
	}
	bad := testConfig()
	bad.PublicNames = []string{"a", "a"}
	if bad.Validate() == nil {
		t.Fatal("a repeated name passed")
	}
}

func TestDNSEvidenceIsPerNameAndPerRecordType(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.crossPONR()
	o := e.opts()
	res, _ := e.p.Run(bg, o)
	if res.Reason != "dns" {
		t.Fatalf("%v", res)
	}
	e.w.dnsOK = true
	e.w.dnsStale["two.example AAAA"] = true // the missed AAAA
	o.Confirm = "dns"
	res, err := e.p.Run(bg, o)
	if err != nil || res.Outcome != OutOwner || !strings.Contains(res.Instruction, "two.example AAAA") {
		t.Fatalf("a stale AAAA passed: %v %v", res, err)
	}
	if _, ok, _ := e.p.confirmation("dns"); ok {
		t.Fatal("recorded")
	}
	delete(e.w.dnsStale, "two.example AAAA")
	res, _ = e.p.Run(bg, o)
	if res.Reason != "mail" {
		t.Fatalf("%v", res)
	}
}

// ---- 4. guards after the point of no return

func TestGuardsPastThePointOfNoReturn(t *testing.T) {
	setup := func() *env {
		e := newEnv(t)
		e.prepare()
		o := e.opts()
		o.ConfirmPONR = true
		// cross the point and stop right after the activation
		for i := 0; i < 80 && e.w.F.A.Cur != homeswitch.NewRole; i++ {
			e.w.budget = 3
			_, _ = e.p.Run(bg, o)
		}
		e.w.budget = -1
		return e
	}
	t.Run("owner absent", func(t *testing.T) {
		e := setup()
		acts := e.w.acts
		res, err := e.p.Run(bg, Options{})
		if err != nil || res.Outcome != OutRefused || e.w.acts != acts {
			t.Fatalf("%v %v", res, err)
		}
	})
	t.Run("busy", func(t *testing.T) {
		e := setup()
		acts := e.w.acts
		e.w.busy = []string{"snapshot-send"}
		res, err := e.p.Run(bg, e.opts())
		if err != nil || res.Outcome != OutRefused || e.w.acts != acts {
			t.Fatalf("%v %v", res, err)
		}
	})
	t.Run("the clock does not hold the fix-forward", func(t *testing.T) {
		e := setup()
		e.w.now = time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC) // forward in time, in an excluded hour
		res, err := e.p.Run(bg, e.opts())
		if err != nil || res.Outcome == OutRefused {
			t.Fatalf("an excluded hour held the fix-forward: %v %v\n%s", res, err, e.out)
		}
		if !e.w.F.A.Vmctl {
			t.Fatal("the fix-forward did not run")
		}
	})
	t.Run("the post phase needs the owner too", func(t *testing.T) {
		e := setup()
		e.finishUntil("dns")
		acts := e.w.acts
		res, err := e.p.Run(bg, Options{})
		if err != nil || res.Outcome != OutRefused || e.w.acts != acts {
			t.Fatalf("%v %v", res, err)
		}
	})
}

func (e *env) finishUntil(reason string) {
	e.t.Helper()
	o := e.opts()
	o.ConfirmPONR = true
	for i := 0; i < 20; i++ {
		res, err := e.p.Run(bg, o)
		if err != nil {
			e.t.Fatal(err)
		}
		if res.Reason == reason {
			return
		}
	}
	e.t.Fatalf("never reached %s", reason)
}

func TestFreezeTakesTheGuards(t *testing.T) {
	for name, set := range map[string]func(*world, *Options){
		"owner absent": func(w *world, o *Options) { o.OwnerPresent = false },
		"busy":         func(w *world, o *Options) { w.busy = []string{"snapshot-send"} },
		"hour":         func(w *world, o *Options) { w.now = time.Date(2026, 12, 10, 2, 40, 0, 0, time.UTC) },
	} {
		e := newEnv(t)
		o := freezeOpts()
		set(e.w, &o)
		res, err := e.p.Freeze(bg, o)
		if err != nil || res.Outcome != OutRefused || e.w.acts != 0 {
			t.Errorf("%s: %v %v acts=%d", name, res, err, e.w.acts)
		}
	}
}

// ---- 5. the refused push, modelled to the unfreeze

func TestRefusedPushRecoveryToUnfrozen(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.finishUntil("dns")
	o := e.opts()
	o.Confirm = "dns"
	e.w.dnsOK = true
	if r, _ := e.p.Run(bg, o); r.Reason != "mail" {
		t.Fatalf("%v", r)
	}
	o.Confirm = "mail"
	if r, _ := e.p.Run(bg, o); r.Reason != "pushed" {
		t.Fatalf("%v", r)
	}
	o.Confirm = "push-refused"
	res, err := e.p.Run(bg, o)
	if err != nil || res.Reason != "push-refused" || !strings.Contains(res.Instruction, "rebased") {
		t.Fatalf("%v %v", res, err)
	}
	// S'_A and S'_B are activated on the hosts, as the instruction says
	e.w.topSA, e.w.topSB, e.w.head = "sa2", "sb2", "head2"
	res, err = e.p.Run(bg, e.opts())
	if err != nil || res.Outcome != OutRefused {
		t.Fatalf("before the record is revised the new systems are refused: %v %v", res, err)
	}
	if r, err := e.p.Rebased(bg, Options{OwnerPresent: true, SA: "sa", SB: "sb2", SwitchCommit: "s2"}); err == nil {
		t.Fatalf("a host that is not on the given toplevel was accepted: %v", r)
	}
	if r, err := e.p.Rebased(bg, Options{OwnerPresent: true, SA: "sa2", SB: "sb2", SwitchCommit: "s2"}); err != nil || r.Outcome != OutFrozen {
		t.Fatalf("%v %v\n%s", r, err, e.out)
	}
	if e.w.recOn[homeswitch.HostA].Rev != 1 || e.w.recOn[homeswitch.HostB].SA != "sa2" || e.w.recOn[homeswitch.HostB].ID != 1 {
		t.Fatalf("%+v", e.w.recOn[homeswitch.HostB])
	}
	o = e.opts()
	o.Confirm = "pushed"
	o.SwitchCommit = "s2"
	res, _ = e.p.Run(bg, o)
	if res.Outcome != OutOwner || !strings.Contains(res.Instruction, "does not contain s2") {
		t.Fatalf("%v", res)
	}
	e.w.mainHas["s2"] = true
	res, err = e.p.Run(bg, o)
	if err != nil || res.Reason != "unfrozen" {
		t.Fatalf("%v %v\n%s", res, err, e.out)
	}
	e.w.files[homeswitch.HostA], e.w.files[homeswitch.HostB], e.w.wfOff = false, false, false
	o = e.opts()
	o.Confirm = "unfrozen"
	res, err = e.p.Run(bg, o)
	if err != nil || res.Outcome != OutDone {
		t.Fatalf("%v %v\n%s", res, err, e.out)
	}
	// rebased before a refused push, or before the switch is complete, is refused
	e2 := newEnv(t)
	e2.prepare()
	if _, err := e2.p.Rebased(bg, Options{OwnerPresent: true, SA: "sa2", SB: "sb2", SwitchCommit: "s2"}); err == nil {
		t.Fatal("rebased without a refused push")
	}
}

// ---- 7. the clock

func TestClockRefusals(t *testing.T) {
	t.Run("a step backward", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		e.w.now = e.w.now.Add(-time.Hour)
		res, err := e.p.Run(bg, e.opts())
		if err == nil || !strings.Contains(err.Error(), "behind the newest journal entry") || e.w.acts != 0 {
			t.Fatalf("%v %v", res, err)
		}
	})
	t.Run("a licence from the future", func(t *testing.T) {
		e := newEnv(t)
		e.prepare()
		for _, k := range []string{KindPreflight, KindWarmup} {
			_ = e.j.Append(Entry{At: e.w.now.Add(30 * time.Minute), Kind: k, RecordID: 1, Epoch: 1, Pair: "idA|idB"})
		}
		if _, err := e.p.Run(bg, e.opts()); err == nil || e.w.acts != 0 {
			t.Fatalf("err=%v acts=%d", err, e.w.acts)
		}
	})
	t.Run("host skew", func(t *testing.T) {
		for _, id := range []homeswitch.HostID{homeswitch.HostA, homeswitch.HostB} {
			e := newEnv(t)
			e.prepare()
			e.w.skew[id] = 2 * time.Minute
			if _, err := e.p.Run(bg, e.opts()); err == nil || !strings.Contains(err.Error(), "clock differs") || e.w.acts != 0 {
				t.Fatalf("%s: %v", id, err)
			}
			e.w.skew[id] = -20 * time.Second // inside the bound
			if _, err := e.p.Run(bg, e.opts()); err != nil {
				t.Fatalf("%s: a small skew refused: %v", id, err)
			}
		}
	})
	t.Run("freeze reads the host clocks", func(t *testing.T) {
		e := newEnv(t)
		e.w.skew[homeswitch.HostA] = time.Hour
		if _, err := e.p.Freeze(bg, freezeOpts()); err == nil || e.w.acts != 0 {
			t.Fatalf("%v", err)
		}
	})
}

// ---- 6 (rest) and 8. the loop, the fakes

func TestW5RebootOfBDuringTheScratchChecksWritesNoLeftMarker(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	rebooted := false
	e.w.scratchHook = func() {
		if !rebooted {
			rebooted = true
			// the reboot starts node B's other units, which write under the state
			e.w.F = homeswitch.Boot(e.w.F, homeswitch.HostB)
		}
	}
	e.finishUntilPONRWait()
	if !rebooted {
		t.Fatal("the hook did not run")
	}
	// the left marker was written only after a new final pass: two finals were made
	snaps := 0
	for _, c := range e.w.calls {
		if c == "snapshot-final(B)" {
			snaps++
		}
	}
	if snaps < 2 {
		t.Fatalf("a reboot during W4/W5 did not force a new final pass: %v", e.w.calls)
	}
	left := -1
	for i, c := range e.w.calls {
		if strings.HasPrefix(c, "write-left-marker(B") && left < 0 {
			left = i
		}
	}
	lastSnap := -1
	for i, c := range e.w.calls {
		if c == "snapshot-final(B)" {
			lastSnap = i
		}
	}
	if !(left > lastSnap) {
		t.Fatalf("the left marker was written before the last final: %v", e.w.calls)
	}
}

func TestFakesCheckTheirArguments(t *testing.T) {
	w := newWorld(t)
	d := w.deps(&memJournal{})
	if err := d.Ctl.StartAll(bg, homeswitch.HostA); err == nil {
		t.Error("StartAll on the wrong host succeeded")
	}
	if err := d.Ship.SeedReplica(bg, ""); err == nil {
		t.Error("a seed with an empty final succeeded")
	}
	if _, err := d.Resolver.Lookup(bg, "other.example", "A"); err == nil {
		t.Error("a lookup of a name nobody named succeeded")
	}
	if _, err := d.A.UserAbsent(bg, "choir-deploy"); err == nil {
		t.Error("the wrong user on node A was checked")
	}
	if err := d.A.Activate(bg, "gb0"); err == nil {
		t.Error("activate of another host's toplevel succeeded")
	}
	if err := d.A.DeleteState(bg, "final-false"); err == nil {
		t.Error("a delete with no copy and no pinned final succeeded")
	}
	if err := d.B.WriteMark(bg, Ident{9, 9}); err == nil {
		t.Error("a mark under another identity succeeded")
	}
	if err := d.B.ArchiveMarkers(bg, Ident{1, 1}); err == nil {
		t.Error("archiving a marker at the keep id succeeded")
	}
}

type memJournal struct{ es []Entry }

func (m *memJournal) Append(e Entry) error      { m.es = append(m.es, e); return nil }
func (m *memJournal) Entries() ([]Entry, error) { return m.es, nil }

func TestPostPhaseFailuresAreErrors(t *testing.T) {
	for name, mut := range map[string]func(*world){
		"the computers are not ready": func(w *world) { w.verifyErr = errors.New("one not ready") },
		"the edge check fails":        func(w *world) { w.edgeErr = errors.New("certificate wrong") },
		"the no-op build differs":     func(w *world) { w.buildErr = errors.New("different path") },
	} {
		e := newEnv(t)
		e.prepare()
		e.finishUntil("dns")
		mut(e.w)
		o := e.opts()
		o.Confirm = "dns"
		e.w.dnsOK = true
		if name == "the no-op build differs" {
			// walk to the build
			e.w.verifyErr, e.w.edgeErr = nil, nil
			for _, c := range []string{"dns", "mail"} {
				o.Confirm = c
				_, _ = e.p.Run(bg, o)
			}
			e.w.mainHas["scommit"] = true
			o.Confirm = "pushed"
		}
		if _, err := e.p.Run(bg, o); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestHalfDoneStepIsReportedOnResume(t *testing.T) {
	e := newEnv(t)
	e.prepare()
	e.w.killAt = 2
	safeRun(func() { _, _ = e.p.Run(bg, e.opts()) })
	e = e.restart()
	_, _ = e.p.Run(bg, e.opts())
	if !strings.Contains(e.out.String(), "ended inside the step") {
		t.Fatalf("the half-done step was not reported:\n%s", e.out)
	}
}

func TestFileJournalSyncsFileAndDirectory(t *testing.T) {
	path := t.TempDir() + "/j"
	j, _ := OpenFileJournal(path)
	n := 0
	j.syncFile = func(f *os.File) error { n++; return f.Sync() }
	if err := j.Append(Entry{Kind: KindStart}); err != nil {
		t.Fatal(err)
	}
	if n != 2 { // the file, and the directory because it was created
		t.Fatalf("%d syncs on the first append, want 2", n)
	}
	if err := j.Append(Entry{Kind: KindDone}); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("%d syncs after the second append, want 3", n)
	}
	j.syncFile = func(*os.File) error { return fmt.Errorf("disk gone") }
	if err := j.Append(Entry{Kind: KindDone}); err == nil {
		t.Fatal("a failed fsync was not an error")
	}
}

func TestOutcomeZeroValueIsNotSuccess(t *testing.T) {
	var r Result
	if r.Outcome != OutNone || OutNone.ExitCode() == 0 {
		t.Fatal("the zero Result must not exit 0")
	}
}
