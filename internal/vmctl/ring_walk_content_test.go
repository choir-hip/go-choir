package vmctl

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A deploy that changes no guest content mints new release ids (2026-12-24: a
// host-only deploy restarted the paper). The walk and the sweep compare what a
// release runs; an unknown content is never "the same".

type contentRingManager struct {
	*ringManager
	content map[string]string
	layered string // when set, the proof computer is layered and the others are not
}

func (m *contentRingManager) LayeredGuestReleaseInfo() (string, string) {
	return m.layered, "commit-" + m.layered
}
func (m *contentRingManager) GuestLayeredComputer(id string) bool {
	return m.layered != "" && id == ringProofComputer
}

func (m *contentRingManager) ReleaseContentKey(id string) string { return m.content[id] }

func contentFixture(t *testing.T, content map[string]string) *ringFixture {
	t.Helper()
	f := newRingHandlerFixture(t)
	f.reg.SetVMManager(&contentRingManager{ringManager: f.mgr, content: content})
	return f
}

func (f *ringFixture) walk() *ringWalk {
	r := f.h.ringWalkRunner()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Walk
}

func observed(f *ringFixture) map[string]string {
	got := map[string]string{}
	for _, o := range f.h.ringObservations(context.Background(), false) {
		got[o.VMID] = o.Release
	}
	return got
}

// settle runs the walk with healthy guests until it ends.
func (f *ringFixture) settle(t *testing.T) []ringAction {
	t.Helper()
	r := f.h.ringWalkRunner()
	var acts []ringAction
	now := time.Now().UTC()
	for range 40 {
		now = now.Add(time.Hour)
		obs := f.h.ringObservations(context.Background(), false)
		for i := range obs {
			obs[i].Health = &ringHealth{Answered: true, Status: 200}
		}
		acts = append(acts, r.stepWith(now, obs)...)
		if w := f.walk(); w == nil || w.Status == ringWalkComplete {
			return acts
		}
	}
	t.Fatalf("the walk did not end: %+v", f.walk())
	return nil
}

func TestRingWalkOfTheSameGuestContentRestartsNothing(t *testing.T) {
	f := contentFixture(t, map[string]string{"r1": "a", "r2": "a"})
	f.deploy("r2", "commit-r2")
	f.h.syncRingWalk()
	for _, a := range f.settle(t) {
		if a.Kind == ringActionEnroll {
			t.Errorf("enrolled a computer on the target's content: %+v", a)
		}
	}
}

// A computer an earlier walk left on other content is caught up by the next
// deploy, even one that changes no guest content.
func TestRingWalkOfTheSameContentCatchesUpAStraggler(t *testing.T) {
	f := contentFixture(t, map[string]string{"r0": "old", "r1": "a", "r2": "a"})
	f.mgr.byVM[f.o3.VMID] = GuestReleaseVMStatus{GuestRelease: "r0"}
	f.deploy("r2", "commit-r2")
	f.h.syncRingWalk()
	r := f.h.ringWalkRunner()
	now, enrolled := time.Now().UTC(), map[string]bool{}
	for range 40 {
		now = now.Add(time.Hour)
		obs := f.h.ringObservations(context.Background(), false)
		for i := range obs {
			obs[i].Health = &ringHealth{Answered: true, Status: 200}
		}
		for _, a := range r.stepWith(now, obs) {
			if a.Kind == ringActionEnroll {
				enrolled[a.VMID] = true
			}
		}
	}
	if !enrolled[f.o3.VMID] || enrolled[f.de.VMID] {
		t.Fatalf("enrolled %v; want only the straggler %s", enrolled, f.o3.VMID)
	}
}

func TestRingOtherOrUnknownContentIsNotOnTheTarget(t *testing.T) {
	for name, content := range map[string]map[string]string{
		"moved": {"r1": "a", "r2": "b"}, "new unknown": {"r1": "a"}, "old unknown": {"r2": "a"}, "both unknown": {},
	} {
		f := contentFixture(t, content)
		f.deploy("r2", "commit-r2")
		f.h.syncRingWalk()
		if got := observed(f); got[f.o3.VMID] != "r1" {
			t.Errorf("%s: observed on %q, want r1", name, got[f.o3.VMID])
		}
	}
}

// A deploy back to the baseline's content while a walk is open still walks:
// the opened rings may run the release being left. A computer already on that
// content is counted on the new id and not restarted.
func TestRingRevertDuringAWalkStillWalksAndRestartsOnlyTheOther(t *testing.T) {
	f := contentFixture(t, map[string]string{"r1": "a", "r2": "b", "r3": "a"})
	f.deploy("r2", "commit-r2")
	f.h.TickRingWalk(context.Background())
	f.mgr.byVM[f.de.VMID] = GuestReleaseVMStatus{GuestRelease: "r2"}
	f.deploy("r3", "commit-r3")
	f.h.TickRingWalk(context.Background())
	if w := f.walk(); w == nil || w.To.Single != "r3" {
		t.Fatalf("no walk away from the superseded release: %+v", w)
	}
	got := observed(f)
	if got[f.de.VMID] != "r2" || got[f.o3.VMID] != "r3" {
		t.Fatalf("observed %v; want d@e on r2 and the other counted on r3", got)
	}
}

// In a rolled-back walk a computer on the content returned to has returned,
// under any id, also when both releases have that content: nothing is left to
// restart, so the rollback completes.
func TestRingObservedReleaseInARolledBackWalk(t *testing.T) {
	f := contentFixture(t, map[string]string{"r1": "a", "r2": "b", "r0": "a", "r3": "b", "r4": "a"})
	r := f.h.ringWalkRunner()
	r.mu.Lock()
	r.state.Walk = &ringWalk{From: ringReleasePair{Single: "r1"}, To: ringReleasePair{Single: "r2"}, Status: ringWalkRolledBack}
	r.mu.Unlock()
	for running, want := range map[string]string{"r1": "r1", "r0": "r1", "r2": "r2", "r3": "r2", "rx": "rx", "": ""} {
		if got := f.h.observedRelease(running, false); got != want {
			t.Errorf("running %q is observed as %q, want %q", running, got, want)
		}
	}
	r.mu.Lock()
	r.state.Walk.To.Single = "r4"
	r.mu.Unlock()
	if got := f.h.observedRelease("r4", false); got != "r1" {
		t.Errorf("both releases have one content: observed as %q, want r1", got)
	}
}

// The content rule does not settle the entry of a computer the ring walk holds:
// the ring gate answers for it, as before.
func TestSweepLeavesAHeldComputerToTheRingGate(t *testing.T) {
	f := contentFixture(t, map[string]string{"r1": "a", "r0": "a", "r2": "b"})
	f.mgr.byVM[f.o3.VMID] = GuestReleaseVMStatus{GuestRelease: "r0"}
	f.h.guestServedCommit = func(context.Context, VMOwnership) string { return "commit-r0" }
	f.deploy("r2", "commit-r2")
	f.h.syncRingWalk()
	if !f.h.runsLaunchContentUnderAnotherID(f.o3) || f.h.ringGate(f.o3, "commit-r2") == "" {
		t.Fatal("the fixture does not hold the computer on content it runs")
	}
	f.h.deployRefreshState().ensure(deployRefreshPendingEntry{UserID: "ring-other", DesktopID: "primary", VMID: f.o3.VMID, Target: "commit-r2"})
	logs := captureLog(t)
	f.h.SweepDeployRefreshPending(context.Background())
	logged := logs.String()
	if strings.Contains(logged, "whose guest content is the current release's") || len(f.mgr.refreshes) != 0 {
		t.Fatalf("the sweep excused a held computer or refreshed it (%v):\n%s", f.mgr.refreshes, logged)
	}
}

func TestSweepForgetsAPendingComputerOnTheSameContent(t *testing.T) {
	entry := func(f *ringFixture, kind string) {
		f.h.SetBehindRefresh(1, nil)
		f.h.deployRefreshState().enroll(deployRefreshPendingEntry{UserID: "ring-other", DesktopID: "primary", VMID: f.o3.VMID,
			Target: "commit-r2", Kind: kind, Release: "r1", FirstDeferredAt: time.Now().Add(-time.Hour)})
	}
	for _, tc := range []struct {
		name, kind, served string
		content            map[string]string
		refreshed          bool
	}{
		{"woke behind, same content", deployRefreshKindWokeBehind, "", map[string]string{"r1": "a", "r2": "a"}, false},
		{"woke behind, other content", deployRefreshKindWokeBehind, "", map[string]string{"r1": "a", "r2": "b"}, true},
		{"deploy, same content", "", "commit-r1", map[string]string{"r1": "a", "r2": "a"}, false},
		{"deploy, same content, no answer", "", "", map[string]string{"r1": "a", "r2": "a"}, true},
		{"deploy, other content", "", "commit-r1", map[string]string{"r1": "a", "r2": "b"}, true},
		{"deploy, unknown content", "", "commit-r1", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := contentFixture(t, tc.content)
			f.h.guestServedCommit = func(context.Context, VMOwnership) string { return tc.served }
			f.deploy("r2", "commit-r2")
			// The walk is over and the ring open: only the content decides.
			r := f.h.ringWalkRunner()
			r.mu.Lock()
			r.state.Baseline, r.state.Walk = f.h.currentReleasePair(), nil
			r.mu.Unlock()
			entry(f, tc.kind)
			f.h.SweepDeployRefreshPending(context.Background())
			if got := len(f.mgr.refreshes) > 0; got != tc.refreshed {
				t.Fatalf("refreshes %v, want refreshed=%v", f.mgr.refreshes, tc.refreshed)
			}
			if !tc.refreshed && len(f.h.pendingDeployRefreshes()) != 0 {
				t.Fatalf("kept pending: %+v", f.h.pendingDeployRefreshes())
			}
		})
	}
}

// The owner is offered no update, and an update asked for restarts nothing,
// when the update is the guest content the computer runs.
func TestOwnerUpdateToTheSameContentIsCurrent(t *testing.T) {
	for _, same := range []bool{true, false} {
		content := map[string]string{"r1": "a", "r2": "b"}
		if same {
			content["r2"] = "a"
		}
		f := contentFixture(t, content)
		f.h.guestServedCommit = func(context.Context, VMOwnership) string { return "commit-r1" }
		f.deploy("r2", "commit-r2")
		r := f.h.ringWalkRunner()
		r.mu.Lock()
		r.state.Baseline, r.state.Walk = f.h.currentReleasePair(), nil
		r.mu.Unlock()
		f.h.deployRefreshState().ensure(deployRefreshPendingEntry{UserID: "ring-other", DesktopID: "primary", VMID: f.o3.VMID, Target: "commit-r2"})
		if got := f.h.updateAvailable(context.Background(), "ring-other", "primary"); got.Available == same {
			t.Errorf("same content=%v: update offered=%v", same, got.Available)
		}
		resp, _ := f.h.ownerUpdate(context.Background(), deployRefreshRequest{UserID: "ring-other", DesktopID: "primary"})
		if (resp.Outcome == deployRefreshCurrent) != same || (len(f.mgr.refreshes) == 0) != same {
			t.Errorf("same content=%v: outcome %q, refreshes %v", same, resp.Outcome, f.mgr.refreshes)
		}
	}
	// A guest that does not answer is not known to be current.
	f := contentFixture(t, map[string]string{"r1": "a", "r2": "a"})
	f.deploy("r2", "commit-r2")
	r := f.h.ringWalkRunner()
	r.mu.Lock()
	r.state.Baseline, r.state.Walk = f.h.currentReleasePair(), nil
	r.mu.Unlock()
	f.h.deployRefreshState().ensure(deployRefreshPendingEntry{UserID: "ring-other", DesktopID: "primary", VMID: f.o3.VMID, Target: "commit-r2"})
	if !f.h.updateAvailable(context.Background(), "ring-other", "primary").Available {
		t.Error("a guest that does not answer is offered no update")
	}
	if resp, _ := f.h.ownerUpdate(context.Background(), deployRefreshRequest{UserID: "ring-other", DesktopID: "primary"}); resp.Outcome == deployRefreshCurrent {
		t.Error("a guest that does not answer was called current")
	}
}

// A layered computer is compared with the layered image: the single image's
// content is not what it launches.
func TestRingObservedReleaseOfALayeredComputer(t *testing.T) {
	f := newRingHandlerFixture(t)
	f.reg.SetVMManager(&contentRingManager{ringManager: f.mgr, layered: "l2", content: map[string]string{"r1": "a", "r2": "a", "l1": "l", "l2": "l"}})
	r := f.h.ringWalkRunner()
	r.mu.Lock()
	r.state.Walk = &ringWalk{From: ringReleasePair{Single: "r1", Layered: "l1"}, To: ringReleasePair{Single: "r2", Layered: "l2"}, Status: ringWalkWalking}
	r.mu.Unlock()
	f.mgr.byVM[f.de.VMID] = GuestReleaseVMStatus{GuestRelease: "l1"}
	if got := observed(f); got[f.de.VMID] != "l2" || got[f.o3.VMID] != "r2" {
		t.Fatalf("observed %v; want the layered one on l2 and the single one on r2", got)
	}
	// A layered computer still on the single image runs other content.
	f.mgr.byVM[f.de.VMID] = GuestReleaseVMStatus{GuestRelease: "r1"}
	if got := observed(f); got[f.de.VMID] != "r1" {
		t.Fatalf("a layered computer on the single image is observed on %q, want r1", got[f.de.VMID])
	}
}

// An operator's restart the guest deferred is asked again: that the computer
// runs the current content does not answer it.
func TestSweepKeepsADeferredOperatorRestart(t *testing.T) {
	f := contentFixture(t, map[string]string{"r1": "a", "r2": "a"})
	f.h.guestServedCommit = func(context.Context, VMOwnership) string { return "commit-r1" }
	f.deploy("r2", "commit-r2")
	r := f.h.ringWalkRunner()
	r.mu.Lock()
	r.state.Baseline, r.state.Walk = f.h.currentReleasePair(), nil
	r.mu.Unlock()
	tr := f.h.deployRefreshState()
	past := time.Now().Add(-time.Hour)
	deferred := deployRefreshResponse{Outcome: deployRefreshDeferred, VMID: f.o3.VMID}
	req := deployRefreshRequest{UserID: "ring-other", DesktopID: "primary", Target: "commit-r2", RestartInPlace: true}
	tr.settle(req, deferred, past, false)
	req.RestartInPlace = false
	tr.settle(req, deferred, past, true) // the sweep's own retry keeps it
	f.h.SweepDeployRefreshPending(context.Background())
	if len(f.mgr.refreshes) != 1 {
		t.Fatalf("refreshes %v, want the restart; pending %+v", f.mgr.refreshes, f.h.pendingDeployRefreshes())
	}
	// An owner's update that comes first carries it out too, and does not drop it
	// as "current".
	tr.settle(deployRefreshRequest{UserID: "ring-other", DesktopID: "primary", Target: "commit-r2", RestartInPlace: true}, deferred, past, false)
	if resp, _ := f.h.ownerUpdate(context.Background(), deployRefreshRequest{UserID: "ring-other", DesktopID: "primary"}); resp.Outcome == deployRefreshCurrent || len(f.mgr.refreshes) != 2 {
		t.Fatalf("owner update: %q, refreshes %v; want the pending restart carried out", resp.Outcome, f.mgr.refreshes)
	}
}
