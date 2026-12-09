package vmctl

import (
	"context"
	"testing"
)

// A maintenance hold (an operator's, or the crash-loop bound's) stops home's
// automatic lifecycle paths. The site watch was not one of them
// (2026-12-09: a hold on a computer on Node A did not stop a guest-changing
// deploy's refresh). The failure list, written first:
//
//  a. a held computer on a site whose release is behind is not refreshed; the
//     act is "held";
//  b. a held computer that is down on a site is not restarted, and does not
//     count toward MaxRestarts or SITE-COMPUTER-DOWN;
//  c. after unhold the next tick refreshes or restarts as before: a skip for
//     a hold does not mark the release tried, and the sighting is fresh;
//  d. a running unbound held computer is still bound (a bind starts nothing);
//  e. the operator's refresh and restart still work on a held computer;
//  f. RegistryHeld reads the registry's hold, whoever set it.

func heldFlag(sw *SiteWatcher) *bool {
	held := new(bool)
	sw.Held = func(string) bool { return *held }
	return held
}

func TestAHeldComputerBehindHomesReleaseIsNotRefreshed(t *testing.T) { // a, c
	w := refreshWorld(t)
	sw := &SiteWatcher{Mover: w.mover}
	held := heldFlag(sw)
	*held = true
	ctx := context.Background()
	boots := w.siteH.bootCount()
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "held;" || w.siteH.bootCount() != boots {
			t.Fatalf("held tick %d: %q, %d boots", i, got, w.siteH.bootCount()-boots)
		}
	}
	*held = false
	if got := actsOf(sw.Tick(ctx)); got != "refreshed;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("after unhold: %q", got)
	}
}

func TestAHeldComputerDownOnASiteIsNotRestartedNorCounted(t *testing.T) { // b, c
	w, sw := watchWorld(t)
	held := heldFlag(sw)
	*held = true
	ctx := context.Background()
	boots := w.siteH.bootCount()
	w.siteH.die(testVM)
	for i := 0; i < 8; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "held;" || w.siteH.bootCount() != boots {
			t.Fatalf("held tick %d: %q, %d boots", i, got, w.siteH.bootCount()-boots)
		}
	}
	if len(sw.restarts[testComputer]) != 0 || len(sw.gaveUp) != 0 {
		t.Fatalf("a hold counted: restarts %v, gave up %v", sw.restarts, sw.gaveUp)
	}
	*held = false
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("first tick after unhold = %q, want a fresh sighting", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("second tick after unhold = %q", got)
	}
}

// A bind starts nothing, and a running computer with no address bound is
// unreachable, so the hold does not block it: it only repairs what the
// computer already was.
func TestAHeldRunningUnboundComputerIsStillBound(t *testing.T) { // d
	w, sw := unboundWorld(t)
	held := heldFlag(sw)
	*held = true
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(context.Background())); got != "bound;held;" || !w.resolves() || w.siteH.bootCount() != boots {
		t.Fatalf("held bind = %q, resolves %v", got, w.resolves())
	}
}

// The operator's acts do not read the hold: it stops what is automatic.
func TestTheOperatorsRefreshAndRestartWorkOnAHeldComputer(t *testing.T) { // e
	w := refreshWorld(t)
	sw := &SiteWatcher{Mover: w.mover}
	*heldFlag(sw) = true
	ctx := context.Background()
	p := w.row()
	if rc, err := w.mover.RefreshInPlace(ctx, testComputer, p.Epoch, false); err != nil || rc.Outcome != "refreshed" {
		t.Fatalf("refresh = %q, %v", rc.Outcome, err)
	}
	w.siteH.die(testVM)
	if rc, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); err != nil || rc.Outcome != "restarted" {
		t.Fatalf("restart = %q, %v", rc.Outcome, err)
	}
}

func TestRegistryHeldReadsAnyHold(t *testing.T) { // f
	r := NewOwnershipRegistry("")
	r.ownerships["u"] = &VMOwnership{ComputerID: "c-held", UserID: "u", DesktopID: "primary", VMID: "vm-h"}
	held := RegistryHeld(r)
	if held("c-held") || held("nobody") {
		t.Fatal("held before any hold")
	}
	if err := r.SetHold("c-held", "maintenance", "operator"); err != nil {
		t.Fatal(err)
	}
	if !held("c-held") {
		t.Fatal("an operator's hold is not read")
	}
	if err := r.ClearHold("c-held"); err != nil || held("c-held") {
		t.Fatalf("clear: %v, held %v", err, held("c-held"))
	}
}
