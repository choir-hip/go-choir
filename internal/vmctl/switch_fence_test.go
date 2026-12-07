package vmctl

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The hold is home's bookkeeping, enforced where instructions are issued. These
// tests run the sequences that get past it against the REAL site controller (the
// SiteController, HostController and instruction verifier of moveWorld, over HTTP),
// and show which comparison refuses each:
//
//  H1 a start still running inside the site after home's call gave up: the stop's
//     Stop takes the VM's gate exclusively (HostController.op), so the boot finishes
//     and is then stopped; the stop does not trust Status (statusOf never waits on the gate)
//  H2 a start instruction issued before the hold, at the old epoch, or at the raised
//     epoch: SiteController.handle's hc.behind refuses the first (the stop's StopForRestart
//     raised the site's high-water mark to the new epoch), HostController.checkStartable
//     refuses the second (epoch <= the floor)
//  H3 a start at an epoch above the floor is accepted again: the release raises the epochs
//  H4 a removed placement's live VM is found by the site's process table and is not "down"

func switchStartSpec(w *moveWorld, epoch int64) StartSpec {
	boot := w.siteStatus().BootEpoch + 1
	return StartSpec{Computer: w.comp, PlacementEpoch: epoch, Site: "node-a", BootEpoch: boot, RealizationID: realizationIDFor(testVM, boot), Restart: true, GuestRelease: "release-test"}
}

func TestH1AStartStillInsideTheSiteIsWaitedForAndStopped(t *testing.T) {
	w, _, _, _ := switchWorld(t)
	ctx := context.Background()
	w.siteH.die(testVM)
	spec := switchStartSpec(w, w.row().Epoch)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.siteH.afterReserve = func() { once.Do(func() { close(entered) }); <-release }
	// home's call: it gives up after 100 ms (a timeout), the site's boot goes on
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	callDone := make(chan error, 1)
	go func() { callDone <- w.client.Start(short, spec) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the start never reached the site's boot")
	}
	select {
	case err := <-callDone:
		if err == nil {
			t.Fatal("home's call did not give up")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("home's call never gave up")
	}
	if n := w.mover.Hold.InFlight(); n != 0 {
		t.Fatalf("home still counts %d start(s): the setup is not the timed-out call", n)
	}
	stopDone := make(chan SwitchStopReport, 1)
	go func() { rep, _ := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{}); stopDone <- rep }()
	select {
	case rep := <-stopDone:
		t.Fatalf("the stop returned while the site was still booting the computer: %+v", rep)
	case <-time.After(400 * time.Millisecond):
	}
	close(release)
	var rep SwitchStopReport
	select {
	case rep = <-stopDone:
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not finish")
	}
	if !rep.Complete {
		t.Fatalf("%+v", rep)
	}
	if st := w.siteStatus(); st.Running || st.StoppedAt < rep.Entries[0].Epoch {
		t.Fatalf("after the stop the site shows %+v: the computer must be down behind its floor", st)
	}
	if vm := w.siteH.GetVM(testVM); vm != nil && vm.State != "stopped" {
		t.Fatalf("the computer the site was booting runs after the stop: %+v", vm)
	}
}

func TestH2APreHoldInstructionAtTheOldEpochOrAtTheFloorIsRefusedBySite(t *testing.T) {
	w, _, _, _ := switchWorld(t)
	ctx := context.Background()
	old := w.row().Epoch
	oldSpec := switchStartSpec(w, old) // signed (at send) with the epoch home issued it under
	rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
	raised := rep.Entries[0].Epoch
	if raised <= old {
		t.Fatalf("the epoch was not raised: %d -> %d", old, raised)
	}
	boots := w.siteH.bootCount()
	// at the old epoch: behind the site's high-water mark (SiteController.handle)
	if err := w.client.Start(ctx, oldSpec); err == nil || !contains(err.Error(), errStaleInstruct.Error()) {
		t.Fatalf("a start at the old epoch = %v, want the stale refusal", err)
	}
	// at the raised epoch (what a release-then-restart would carry before the floor
	// is passed): not behind, but at or below the floor (HostController.checkStartable)
	atFloor := switchStartSpec(w, raised)
	if err := w.client.Start(ctx, atFloor); err == nil || !contains(err.Error(), "nothing starts at or below it") {
		t.Fatalf("a start at the floor = %v, want the floor's refusal", err)
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the site booted a computer behind its fence")
	}
	// H3: the release raises the epoch past the floor and a start is accepted
	if _, err := w.mover.ReleaseSwitch(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.client.Start(ctx, switchStartSpec(w, w.row().Epoch)); err != nil {
		t.Fatalf("a start above the floor after the release = %v", err)
	}
}

func TestH4ARemovedPlacementIsNotDownItsLiveVMIsFound(t *testing.T) {
	w, _, _, _ := switchWorld(t)
	ctx := context.Background()
	if err := w.store.Remove(ctx, testComputer); err != nil {
		t.Fatal(err)
	}
	rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Complete || len(rep.Unnamed) != 1 || rep.Unnamed[0] != "node-a: "+testVM {
		t.Fatalf("a removed placement whose VM runs: %+v", rep)
	}
	// the VM is stopped by hand; the stop is then complete
	if err := w.siteH.StopVM(testVM); err != nil {
		t.Fatal(err)
	}
	rep, err = w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || !rep.Complete || len(rep.Unnamed) != 0 {
		t.Fatalf("after it was stopped: %+v %v", rep, err)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

var _ = errors.Is
var _ = placement.StatePlaced

// Live is the fake home's process table: its one VM while it runs.
func (h *fakeHomeHost) Live(ctx context.Context, c MoveComputer, epoch int64) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running {
		return []string{h.vmID}, nil
	}
	return nil, nil
}
