package vmctl

import (
	"context"
	"errors"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station R1 meets the mover. The failure list, written first:
//
//  a. a site's status reports the guest's address once the guest runs;
//  b. the mover binds the target site's guest after the start is verified and before
//     the completion, for a site target only; a refused bind is address_held@bind
//     whose one exit is resume;
//  c. the mover's own epoch-bumping writers forget older bindings (placement tests),
//     and the completion keeps the one it just made;
//  d. a stop on a site without a placement change, and an abandon after the target is
//     proven down, release the computer's bindings; an abandon that restarts the
//     source on a site binds it again at the new epoch;
//  e. end to end: the relayed identity resolves for the target at the moving epoch and
//     after completion, does not after a move back or an abandon, and a second computer
//     cannot take the address while the first holds it.

const guestAddr = "10.200.0.2"

func (w *moveWorld) resolves() bool {
	_, err := w.store.ResolveRelayed(context.Background(), "node-a", guestAddr)
	return err == nil
}

func TestASiteReportsTheGuestAddressOnceTheGuestRuns(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	if st := f.ctl.hc.Status("vm1"); st.GuestAddress != "" {
		t.Fatalf("a guest that does not run reports %q", st.GuestAddress)
	}
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != 200 {
		t.Fatalf("start = %d %s", status, body)
	}
	if st := f.ctl.hc.Status("vm1"); st.GuestAddress != guestAddr {
		t.Fatalf("guest address = %q, want %s", st.GuestAddress, guestAddr)
	}
}

func TestTheMoverBindsTheTargetGuestBeforeTheCompletion(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	var seenMoving bool
	w.mover.hook = func(s string) error {
		if s == StepBind {
			seenMoving = w.row().State == placement.StateMoving && w.resolves()
		}
		return nil
	}
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if !seenMoving {
		t.Fatal("the relayed identity did not resolve for the target at the moving epoch")
	}
	if !w.resolves() {
		t.Fatal("the relayed identity does not resolve after completion")
	}
}

func TestAMoveToHomeBindsNothing(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	if err != nil {
		t.Fatal(err)
	}
	if w.resolves() {
		t.Fatal("the relayed identity still resolves after a move back to home")
	}
}

func TestAnAddressHeldIsATypedStuckWithOneExit(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	// Another computer holds the address on node-a at its epoch.
	if _, _, err := w.store.Ensure(ctx, "computer-other", "node-a"); err != nil {
		t.Fatal(err)
	}
	if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-other", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := w.move()
	w.failedAt(StepStart, err)
	p := w.row()
	if p.State != placement.StateMoving || p.Stuck != placement.StuckMark(placement.StuckAddressHeld, StepStart) {
		t.Fatalf("row = %+v, want moving address_held@start", p)
	}
	// The one exit: the address is freed, then resume binds and completes.
	if err := w.store.ReleaseSiteGuests(ctx, "computer-other"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{}); err != nil {
		t.Fatalf("resume after the address was freed: %v", err)
	}
	if q := w.row(); q.SiteID != "node-a" || q.Stuck != "" || !w.resolves() {
		t.Fatalf("%+v resolves %v", q, w.resolves())
	}
}

func TestASecondComputerCannotTakeTheAddressWhileTheFirstHoldsIt(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.store.Ensure(ctx, "computer-second", "node-a"); err != nil {
		t.Fatal(err)
	}
	err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-second", Epoch: 1})
	if !errors.Is(err, placement.ErrAddressHeld) {
		t.Fatalf("a second computer binding the held address = %v, want ErrAddressHeld", err)
	}
}

func TestAnAbandonAfterTheBindForgetsItAndAHoldOnASiteReleasesIt(t *testing.T) {
	ctx := context.Background()
	// An abandon after the bind: the identity must not resolve any more.
	w := newMoveWorld(t)
	w.tape.head = "h"
	w.mover.hook = func(s string) error {
		if s == StepBind {
			return errCrashed
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	row := w.row()
	if !w.resolves() {
		t.Fatal("not bound at the crash after the bind")
	}
	if _, err := w.mover.Abandon(ctx, testComputer, row.Epoch); err != nil {
		t.Fatal(err)
	}
	if w.resolves() {
		t.Fatal("the relayed identity still resolves after an abandon")
	}
	// A hold on a site stops the computer with no placement change: released.
	w2 := newMoveWorld(t)
	w2.tape.head = "h"
	if _, err := w2.move(); err != nil {
		t.Fatal(err)
	}
	w2.mover.hook = func(s string) error {
		if s == StepHold {
			return errCrashed
		}
		return nil
	}
	_, _ = w2.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w2.row().Epoch})
	w2.mover.hook = nil
	if w2.resolves() {
		t.Fatal("a computer stopped on a site (row still placed there) is still reachable by its address")
	}
}

func TestAnAbandonThatRestartsTheSourceOnASiteBindsItAgainAtTheNewEpoch(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.home.startErr = errors.New("home cannot start")
	_, err := w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	w.failedAt(StepStart, err)
	if _, err := w.mover.Abandon(ctx, testComputer, w.row().Epoch); err != nil {
		t.Fatal(err)
	}
	if !w.resolves() {
		t.Fatal("the restarted source on node-a is not reachable by its address: it was not bound again")
	}
}
