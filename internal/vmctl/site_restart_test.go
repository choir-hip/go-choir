package vmctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// die is the guest process of the test computer gone from the site, as after
// a crash: nothing stopped it, so no stop floor was left.
func (h *fakeSiteHost) die(vmID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.vms, vmID)
}

// crash is the guest process gone while the site's controller lives: the real
// manager keeps the instance and marks it failed.
func (h *fakeSiteHost) crash(vmID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if vm := h.vms[vmID]; vm != nil {
		failed := *vm
		failed.State, failed.Healthy = "failed", false
		h.vms[vmID] = &failed
	}
}

// A guest that crashed under a living controller is reported down (the
// process table proves it) and is restarted in place like one that vanished.
func TestAGuestThatCrashedUnderALivingControllerIsDownAndRestartsInPlace(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	p := w.row()
	w.siteH.crash(testVM)
	st, err := w.client.Status(ctx, w.comp, p.Epoch)
	if err != nil || st.Running || st.Unknown {
		t.Fatalf("status of a crashed guest = running %v unknown %v, %v: want proven down", st.Running, st.Unknown, err)
	}
	rc, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch)
	if err != nil || rc.Outcome != "restarted" {
		t.Fatalf("restart in place of a crashed guest = %q, %v", rc.Outcome, err)
	}
	if st, err := w.client.Status(ctx, w.comp, p.Epoch); err != nil || !st.Running {
		t.Fatalf("after the restart: running %v, %v", st.Running, err)
	}
	// A failed entry whose process is still there is not down.
	w.siteH.crash(testVM)
	w.siteH.mu.Lock()
	w.siteH.orphans[testVM] = true
	w.siteH.mu.Unlock()
	st, err = w.client.Status(ctx, w.comp, p.Epoch)
	if err != nil || (!st.Running && !st.Unknown) {
		t.Fatalf("a failed entry with a live process: running %v unknown %v, %v: it is not down", st.Running, st.Unknown, err)
	}
	boots := w.siteH.bootCount()
	if _, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); !errors.Is(err, ErrSiteNotDown) {
		t.Fatalf("a restart of a computer whose process still lives = %v, want ErrSiteNotDown", err)
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("a computer whose process still lives was booted again")
	}
}

// A site that cannot say whether the computer runs: nothing is started, and
// the refusal is typed.
func TestARestartInPlaceRefusesASiteThatCannotSay(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.siteH.die(testVM)
	w.siteH.mu.Lock()
	w.siteH.liveErr = errors.New("the process table cannot be read")
	w.siteH.mu.Unlock()
	boots := w.siteH.bootCount()
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, ErrSiteNotDown) {
		t.Fatalf("a site that cannot say: %v, want ErrSiteNotDown", err)
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("a start was sent to a site that could not say the computer was down")
	}
}

// A restart whose bind is refused says so, and running it again binds the
// guest that already runs: it never answers "already running" for a guest
// nobody can reach.
func TestARestartInPlaceWhoseBindFailedIsFinishedByRunningItAgain(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	p := w.row()
	w.siteH.die(testVM)
	if err := w.store.ReleaseSiteGuests(ctx, testComputer); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.store.Ensure(ctx, "computer-squat", "node-a"); err != nil {
		t.Fatal(err)
	}
	holdOther := func() {
		if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-squat", Epoch: 1}); err != nil {
			t.Fatal(err)
		}
	}
	w.wrapped["node-a"] = &afterStart{MoveEndpoint: w.client, after: holdOther}
	if _, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); !errors.Is(err, placement.ErrAddressHeld) {
		t.Fatalf("a restart whose bind is refused = %v, want ErrAddressHeld", err)
	}
	if !w.siteRunning() {
		t.Fatal("the guest should run after the start, though unbound")
	}
	if err := w.store.ReleaseSiteGuests(ctx, "computer-squat"); err != nil {
		t.Fatal(err)
	}
	delete(w.wrapped, "node-a")
	boots := w.siteH.bootCount()
	rc, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch)
	if err != nil || rc.Outcome != "already running" {
		t.Fatalf("the second run = %q, %v", rc.Outcome, err)
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the second run booted the computer again")
	}
	if !w.resolves() {
		t.Fatal("the second run did not bind the running guest's address")
	}
}

// The operator's route: a restart of a dead computer is 200 restarted; of a
// row the operator did not read, 409; of a computer the site cannot say is
// down, 409.
func TestTheRestartActOverHTTP(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	token := func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }
	path := "/internal/vmctl/computers/" + testComputer + "/move/restart"
	body := fmt.Sprintf(`{"expected_epoch":%d}`, w.row().Epoch)
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("no credential = %d, want 403", rec.Code)
	}
	if rec := serve(h, "POST", path, `{"expected_epoch":1}`, "127.0.0.1:5000", token); rec.Code != http.StatusConflict {
		t.Fatalf("a stale epoch = %d %s, want 409", rec.Code, rec.Body)
	}
	w.siteH.die(testVM)
	w.siteH.mu.Lock()
	w.siteH.liveErr = errors.New("unreadable")
	w.siteH.mu.Unlock()
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", token); rec.Code != http.StatusConflict {
		t.Fatalf("a site that cannot say = %d %s, want 409", rec.Code, rec.Body)
	}
	w.siteH.mu.Lock()
	w.siteH.liveErr = nil
	w.siteH.mu.Unlock()
	rec := serve(h, "POST", path, body, "127.0.0.1:5000", token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outcome":"restarted"`) {
		t.Fatalf("restart = %d %s", rec.Code, rec.Body)
	}
}

// A computer placed on a site whose process died is started again there by
// home's instruction: same placement, a boot epoch never used, a credential
// minted for that placement, and its address bound again.
func TestAComputerThatDiedOnASiteIsRestartedInPlace(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	before := w.row()
	bootsBefore := w.siteH.bootCount()
	mintedBefore := len(w.minter.boots)
	w.siteH.die(testVM)
	if w.siteRunning() {
		t.Fatal("the fixture's guest did not die")
	}
	rc, err := w.mover.RestartInPlace(ctx, testComputer, before.Epoch)
	if err != nil {
		t.Fatalf("restart in place: %v", err)
	}
	if !w.siteRunning() {
		t.Fatal("the computer does not run on the site after the restart")
	}
	after := w.row()
	if after.Epoch != before.Epoch || after.SiteID != "node-a" || after.State != placement.StatePlaced || after.Stuck != "" {
		t.Fatalf("the row changed: %+v, was %+v", after, before)
	}
	if got := w.siteH.bootCount(); got != bootsBefore+1 {
		t.Fatalf("the site booted %d times, want one more than %d", got, bootsBefore)
	}
	if len(w.minter.boots) != mintedBefore+1 {
		t.Fatalf("minted %d credentials, want one more than %d", len(w.minter.boots), mintedBefore)
	}
	last := len(w.minter.boots) - 1
	if w.minter.boots[last] <= w.minter.boots[last-1] {
		t.Fatalf("the restart's boot epoch %d is not above the move's %d", w.minter.boots[last], w.minter.boots[last-1])
	}
	if adm := w.minter.adms[last]; adm.Epoch != before.Epoch || adm.Site != "node-a" {
		t.Fatalf("the credential was minted for %+v, want placement epoch %d on node-a", adm, before.Epoch)
	}
	if !w.resolves() {
		t.Fatal("the restarted computer is not reachable by its address: it was not bound again")
	}
	if rc.Outcome != "restarted" {
		t.Fatalf("receipt outcome = %q", rc.Outcome)
	}
}

// A computer that runs is left alone: no second start, no credential.
func TestARestartInPlaceOfARunningComputerDoesNothing(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	boots, minted := w.siteH.bootCount(), len(w.minter.boots)
	rc, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Outcome != "already running" {
		t.Fatalf("outcome = %q", rc.Outcome)
	}
	if w.siteH.bootCount() != boots || len(w.minter.boots) != minted {
		t.Fatal("a running computer was started or minted for again")
	}
}

// What the act refuses: a row the operator did not read, a computer at home
// (home restarts its own), a row that is not simply placed.
func TestARestartInPlaceRefusesWhatIsNotAPlacedComputerOnASite(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	// At home.
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("a computer at home: %v, want nothing to do", err)
	}
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.siteH.die(testVM)
	// The wrong epoch.
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch-1); !errors.Is(err, ErrRowChanged) {
		t.Fatalf("a stale epoch: %v, want the row changed", err)
	}
	// A stuck row is a move's business.
	p := w.row()
	if err := w.store.SetStuck(ctx, testComputer, p.Epoch, placement.StatePlaced, placement.StuckMark(placement.StuckFailed, StepStart)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("a stuck row: %v, want nothing to do", err)
	}
	if w.siteRunning() {
		t.Fatal("a refused restart started the computer")
	}
}

// The boot epoch of a restart on a site is reserved at home, like a move's.
func TestARestartInPlaceReservesItsBootEpochAtHome(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	rm := &reservingMinter{taken: 40}
	w.mover.Minter = rm
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	rm.mu.Lock()
	rm.taken = 90 // home reserved more since
	rm.mu.Unlock()
	w.siteH.die(testVM)
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); err != nil {
		t.Fatal(err)
	}
	if got := rm.boots[len(rm.boots)-1]; got <= 90 {
		t.Fatalf("the restart minted for boot epoch %d, not above home's 90", got)
	}
}

// A computer the site was told to stop left a stop floor at its epoch: a
// restart in place does not revive it. Only a crash, which leaves no floor,
// is restarted at an unchanged epoch.
func TestARestartInPlaceDoesNotReviveAComputerTheSiteWasToldToStop(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	p := w.row()
	if err := w.client.Stop(ctx, w.comp, p.Epoch); err != nil {
		t.Fatal(err)
	}
	boots := w.siteH.bootCount()
	if _, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); err == nil {
		t.Fatal("a computer stopped by instruction at this epoch was restarted in place")
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the stopped computer was booted")
	}
	if st, err := w.client.Status(ctx, w.comp, p.Epoch); err != nil || st.Running {
		t.Fatalf("after the refused restart: running %v, %v", st.Running, err)
	}
}

// vanish is the guest process gone while the manager still calls the VM
// running: what happens to a guest the controller re-adopted after its own
// restart (it holds no handle on the process, so it never learns of the exit).
func (h *fakeSiteHost) vanish(vmID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gone == nil {
		h.gone = map[string]bool{}
	}
	h.gone[vmID] = true
}

// On a site a VM the manager calls running is up only while the process
// table shows its process: with the table readable and no process there it
// is down, and a restart in place starts it (the drill of 2026-12-05
// answered "already running" for a dead re-adopted guest).
func TestOnASiteAGuestCalledRunningWithNoProcessIsDownAndRestarts(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	p := w.row()
	w.siteH.vanish(testVM)
	st, err := w.client.Status(ctx, w.comp, p.Epoch)
	if err != nil || st.Running || st.Unknown {
		t.Fatalf("status = running %v unknown %v, %v: want proven down", st.Running, st.Unknown, err)
	}
	boots := w.siteH.bootCount()
	rc, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch)
	if err != nil || rc.Outcome != "restarted" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("restart in place = %q, %v (boots %d, was %d)", rc.Outcome, err, w.siteH.bootCount(), boots)
	}
}
