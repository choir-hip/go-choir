package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// K23 slice C: home's ring walk observes a computer placed on a site
// (docs/problems/ring-walk-r0-skips-site-placed-dae-freezing-rollback-baseline-2026-12-22.md).
//
// The failure list, written before the fix:
//
//  1. d@e placed on a site (home row hibernated), site healthy on the target:
//     R0 closes clean and the walk completes, so the baseline moves to the
//     target.
//  2. The site runs it on an earlier release: R0 holds; no wake, enroll or
//     refresh of the stale home row.
//  3. The site does not answer, cannot say, is not running it, runs it under
//     another placement epoch, or does not report the guest's /health: R0 does
//     not close; no rollback (nothing was proved about the release).
//  4. The guest answers non-200, or is wedged: R0 does not close, and three
//     (two for a wedge) consecutive probes breach. The rollback enrolls,
//     wakes and refreshes nothing on home, on any later tick, and is not
//     reported complete while the site still runs the release.
//  5. An expedited walk never closes R0 on an earlier healthy sample while the
//     guest is down or unhealthy now.
//  6. A site-placed computer outside the watched rings is never woken or
//     enrolled, and does not hold its ring while it is not on the release.
//  7. A site computer of an opened ring, never seen on the release before the
//     rollback, cannot be seen during it: the rollback is not complete.
//  8. A 200 /health whose body is cut off or is not a JSON object is not a
//     healthy guest and does not close R0.
//  9. A remote R0 seen healthy, then held or divergent: an expedited R0 does
//     not close on the earlier sample.
// 10. During a rollback a site guest runs but names no release: the rollback
//     is not complete.
// 11. Local and site probes share one tick deadline.

type ringSiteEndpoint struct {
	MoveEndpoint // any act other than Status panics
	mu           sync.Mutex
	st           EndpointStatus
	err          error
	calls        int
	seen         func(context.Context)
}

func (e *ringSiteEndpoint) SiteID() string { return "node-a" }

func (e *ringSiteEndpoint) Status(context.Context, MoveComputer, int64) (EndpointStatus, error) {
	panic("the ring walk asks with the guest's health")
}

func (e *ringSiteEndpoint) StatusWithGuestHealth(ctx context.Context, _ MoveComputer, _ int64) (EndpointStatus, error) {
	if e.seen != nil {
		e.seen(ctx)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	return e.st, e.err
}

func (e *ringSiteEndpoint) set(f func(*EndpointStatus)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f(&e.st)
}

func siteOn(release string) EndpointStatus {
	return EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 7, StartedAtMove: 3,
		RunningRelease: release, LaunchRelease: release, GuestRelease: release,
		GuestHealth: &ringHealth{Answered: true, Status: http.StatusOK}}
}

type ringSiteWorld struct {
	*ringFixture
	ep     *ringSiteEndpoint
	wakes  int
	remote map[string]bool // users placed on node-a
}

func newRingSiteWorld(t *testing.T, users ...string) *ringSiteWorld {
	t.Helper()
	w := &ringSiteWorld{ringFixture: newRingHandlerFixture(t), ep: &ringSiteEndpoint{st: siteOn("r2")}, remote: map[string]bool{}}
	ids := map[string]string{}
	w.reg.mu.Lock()
	for _, user := range users {
		own := w.reg.ownerships[ownershipKey(user, PrimaryDesktopID)]
		own.State = VMStateHibernated
		id := stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
		ids[id], w.remote[user] = user, true
	}
	w.reg.mu.Unlock()
	w.h.SetPlacements(placement.NewStore(nil), ringPlacementHome)
	w.h.placementGet = func(_ context.Context, id string) (placement.Placement, error) {
		site := ringPlacementHome
		if ids[id] != "" {
			site = "node-a"
		}
		return placement.Placement{ComputerID: id, SiteID: site, State: placement.StatePlaced, Epoch: 3}, nil
	}
	w.h.SetMover(&Mover{
		Endpoints: func(context.Context, string) (MoveEndpoint, error) { return w.ep, nil },
		Computer: func(_ context.Context, id string) (MoveComputer, error) {
			return MoveComputer{ComputerID: id, VMID: "vm-site"}, nil
		},
	})
	w.h.ringWaker = func(ringAction) { w.wakes++ }
	w.h.ringHealthProbe = func(_ context.Context, own VMOwnership) ringHealth {
		if w.remote[own.UserID] {
			t.Errorf("home probed the stale row of site computer %s", own.UserID)
		}
		return ringHealth{Answered: true, Status: http.StatusOK}
	}
	return w
}

func (w *ringSiteWorld) localOnTarget() {
	for _, own := range w.reg.ListOwnerships() {
		if !w.remote[own.UserID] {
			w.mgr.byVM[own.VMID] = GuestReleaseVMStatus{GuestRelease: "r2"}
		}
	}
}

// tickAt is one walk tick at now+d (health strikes need minutes).
func (w *ringSiteWorld) tickAt(d time.Duration) {
	now := time.Now().UTC().Add(d)
	obs := w.h.ringObservations(context.Background(), true)
	w.h.applyRingActions(now, w.h.ringWalkRunner().stepWith(now, obs))
}

func (w *ringSiteWorld) snapshot() (status string, baseline string, r0 ringProgress) {
	r := w.h.ringWalkRunner()
	r.mu.Lock()
	defer r.mu.Unlock()
	if walk := r.state.Walk; walk != nil {
		status = walk.Status
		for _, p := range walk.Rings {
			if p.Ring == ringR0 {
				r0 = *p
			}
		}
	}
	return status, r.state.Baseline.Single, r0
}

func (w *ringSiteWorld) returnCompleted() bool {
	r := w.h.ringWalkRunner()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Walk.ReturnCompleted
}

func (w *ringSiteWorld) assertNoLocalAct(t *testing.T) {
	t.Helper()
	if w.wakes != 0 {
		t.Fatalf("home asked %d wakes", w.wakes)
	}
	for user := range w.remote {
		if pending, _ := w.h.deployRefreshState().pendingAndFailed(user, PrimaryDesktopID); pending {
			t.Fatalf("home enrolled a refresh of the site computer %s", user)
		}
		own := w.reg.GetOwnershipForDesktop(user, PrimaryDesktopID)
		if own.State != VMStateHibernated {
			t.Fatalf("home's row of %s is %s", user, own.State)
		}
	}
}

func (w *ringSiteWorld) start() {
	w.deploy("r2", "commit-r2")
	w.h.syncRingWalk()
}

func TestRingSiteProofComputerClosesR0AndAdvancesBaseline(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	w.localOnTarget()
	w.start()
	for i := 0; i < 4; i++ {
		w.h.TickRingWalk(context.Background())
	}
	status, baseline, r0 := w.snapshot()
	if r0.Outcome != ringOutcomeClean || len(r0.Members) != 1 {
		t.Fatalf("R0 = %+v", r0)
	}
	if status != ringWalkComplete || baseline != "r2" {
		t.Fatalf("walk %s, baseline %s", status, baseline)
	}
	w.assertNoLocalAct(t)
}

func TestRingSiteContentEqualReleaseIsOnTarget(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	w.ep.set(func(s *EndpointStatus) { s.RunningRelease, s.RunningContent, s.LaunchContent = "r1", "c", "c" })
	w.start()
	w.tickAt(0)
	if _, _, r0 := w.snapshot(); r0.Outcome != ringOutcomeClean {
		t.Fatalf("R0 = %+v", r0)
	}
}

func TestRingSiteNotYetOnTargetHoldsWithoutLocalAct(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	w.ep.set(func(s *EndpointStatus) { *s = siteOn("r1") })
	w.start()
	for i := 0; i < 5; i++ {
		w.tickAt(time.Duration(i+1) * ringR0EnrollGrace)
	}
	status, baseline, r0 := w.snapshot()
	if status != ringWalkWalking || baseline != "r1" || !r0.ClosedAt.IsZero() || r0.Waiting == "" {
		t.Fatalf("walk %s baseline %s R0 %+v", status, baseline, r0)
	}
	w.assertNoLocalAct(t)
}

func TestRingSiteUnobservedFailsClosedWithoutRollback(t *testing.T) {
	cases := map[string]func(*ringSiteEndpoint){
		"site does not answer": func(e *ringSiteEndpoint) { e.err = errors.New("no route to site") },
		"site cannot say":      func(e *ringSiteEndpoint) { e.st.Unknown = true },
		"not running":          func(e *ringSiteEndpoint) { e.st.Running = false },
		"other placement":      func(e *ringSiteEndpoint) { e.st.StartedAtMove = 2 },
		"other site answers":   func(e *ringSiteEndpoint) { e.st.Site = "node-c" },
		"no guest health":      func(e *ringSiteEndpoint) { e.st.GuestHealth = nil },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			w := newRingSiteWorld(t, "ring-de")
			breakIt(w.ep)
			w.start()
			for i := 0; i < 8; i++ {
				w.tickAt(time.Duration(i) * 6 * time.Minute)
			}
			status, baseline, r0 := w.snapshot()
			if status != ringWalkWalking || baseline != "r1" || !r0.ClosedAt.IsZero() || r0.Breach != nil {
				t.Fatalf("walk %s baseline %s R0 %+v", status, baseline, r0)
			}
			w.assertNoLocalAct(t)
		})
	}
}

func TestRingSiteUnhealthyBreachesAndRollbackActsOnNothingLocal(t *testing.T) {
	cases := map[string]struct {
		health ringHealth
		guard  string
	}{
		"non-200":     {ringHealth{Answered: true, Status: 503}, ringGuardReadiness},
		"no answer":   {ringHealth{Detail: "refused"}, ringGuardReadiness},
		"wedged body": {ringHealth{Answered: true, Status: 200, Wedged: true}, ringGuardWedge},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := newRingSiteWorld(t, "ring-de")
			w.ep.set(func(s *EndpointStatus) { s.Healthy, s.GuestHealth = false, &tc.health })
			w.start()
			w.tickAt(0)
			for i := 1; i <= 3; i++ {
				w.tickAt(ringReadinessInitialDelay + time.Duration(i)*time.Minute)
			}
			status, baseline, r0 := w.snapshot()
			if status != ringWalkRolledBack || baseline != "r1" || r0.Breach == nil || r0.Breach.Guard != tc.guard {
				t.Fatalf("walk %s baseline %s R0 %+v", status, baseline, r0)
			}
			for i := 4; i < 8; i++ {
				w.tickAt(time.Duration(i) * ringReenrollGap)
			}
			w.assertNoLocalAct(t)
			r := w.h.ringWalkRunner()
			done := func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.state.Walk.ReturnCompleted }
			if done() {
				t.Fatal("rollback reported complete while the site runs the release")
			}
			w.ep.mu.Lock()
			w.ep.err = errors.New("down")
			w.ep.mu.Unlock()
			w.tickAt(time.Hour)
			if done() {
				t.Fatal("rollback reported complete while the site cannot be seen")
			}
			w.ep.mu.Lock()
			w.ep.st, w.ep.err = siteOn("r1"), nil
			w.ep.mu.Unlock()
			w.tickAt(2 * time.Hour)
			if !done() {
				t.Fatal("rollback not complete once the site runs the earlier release")
			}
		})
	}
}

func TestRingSiteExpeditedDoesNotCloseOnAnEarlierHealthySample(t *testing.T) {
	for name, after := range map[string]func(*ringSiteEndpoint){
		"guest down": func(e *ringSiteEndpoint) { e.st.Running = false },
		"site gone":  func(e *ringSiteEndpoint) { e.err = errors.New("gone") },
		"non-200":    func(e *ringSiteEndpoint) { e.st.GuestHealth = &ringHealth{Answered: true, Status: 503} },
	} {
		t.Run(name, func(t *testing.T) {
			w := newRingSiteWorld(t, "ring-de")
			w.localOnTarget()
			w.start()
			if _, err := w.h.ringWalkRunner().expedite(time.Now().UTC(), "test", "test", ""); err != nil {
				t.Fatal(err)
			}
			w.tickAt(0)
			w.ep.mu.Lock()
			after(w.ep)
			w.ep.mu.Unlock()
			w.tickAt(ringExpediteWatch + time.Minute)
			status, baseline, r0 := w.snapshot()
			if status == ringWalkComplete || baseline != "r1" || r0.Outcome == ringOutcomeClean {
				t.Fatalf("walk %s baseline %s R0 %+v", status, baseline, r0)
			}
			w.assertNoLocalAct(t)
		})
	}
}

func TestRingSiteExpeditedHealthyClosesR0(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	w.localOnTarget()
	w.start()
	if _, err := w.h.ringWalkRunner().expedite(time.Now().UTC(), "test", "test", ""); err != nil {
		t.Fatal(err)
	}
	w.tickAt(0)
	w.tickAt(ringExpediteWatch + time.Minute)
	// The fixture has no paper, so an expedited walk holds at R5 as before.
	if _, _, r0 := w.snapshot(); r0.Outcome != ringOutcomeClean {
		t.Fatalf("R0 = %+v", r0)
	}
	w.assertNoLocalAct(t)
}

// Station A4 holds outside the proof ring: a site computer is never a local
// one, and while it is not on the release it holds nothing.
func TestRingSiteOtherRingIsNeitherWokenNorHeld(t *testing.T) {
	for name, st := range map[string]EndpointStatus{"old release": siteOn("r1"), "down": {Site: "node-a"}} {
		t.Run(name, func(t *testing.T) {
			w := newRingSiteWorld(t, "ring-other")
			w.ep.st = st
			w.mgr.byVM[w.de.VMID] = GuestReleaseVMStatus{GuestRelease: "r2"}
			w.start()
			for i := 0; i < 4; i++ {
				w.tickAt(time.Duration(i+1) * ringR0EnrollGrace)
			}
			if status, baseline, _ := w.snapshot(); status != ringWalkComplete || baseline != "r2" {
				t.Fatalf("walk %s baseline %s", status, baseline)
			}
			w.assertNoLocalAct(t)
		})
	}
}

// The rollback breaches on a local proof computer while a site computer of an
// opened ring was never seen on the release.
func TestRingSiteNeverSeenComputerHoldsRollbackOpenWhileUnseen(t *testing.T) {
	w := newRingSiteWorld(t, "ring-other") // R3; d@e stays local
	w.ep.err = errors.New("unreachable")
	code := http.StatusServiceUnavailable
	w.h.ringHealthProbe = func(context.Context, VMOwnership) ringHealth {
		return ringHealth{Answered: true, Status: code}
	}
	w.mgr.byVM[w.de.VMID] = GuestReleaseVMStatus{GuestRelease: "r2"}
	w.start()
	if _, err := w.h.ringWalkRunner().expedite(time.Now().UTC(), "test", "test", ""); err != nil {
		t.Fatal(err)
	}
	w.tickAt(0)
	for i := 1; i <= 3; i++ {
		w.tickAt(ringReadinessInitialDelay + time.Duration(i)*time.Minute)
	}
	if status, _, _ := w.snapshot(); status != ringWalkRolledBack {
		t.Fatalf("walk %s", status)
	}
	w.mgr.byVM[w.de.VMID] = GuestReleaseVMStatus{GuestRelease: "r1"}
	w.tickAt(time.Hour)
	if w.returnCompleted() {
		t.Fatal("rollback reported complete while an opened ring's site computer is unseen")
	}
	w.ep.mu.Lock()
	w.ep.st, w.ep.err = siteOn("r1"), nil
	w.ep.mu.Unlock()
	w.tickAt(2 * time.Hour)
	if !w.returnCompleted() {
		t.Fatal("rollback not complete once the site computer is seen on the earlier release")
	}
}

func TestRingSiteRunningWithNoReleaseHoldsRollbackOpen(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	w.ep.set(func(s *EndpointStatus) { s.GuestHealth = &ringHealth{Answered: true, Status: 503} })
	w.start()
	w.tickAt(0)
	for i := 1; i <= 3; i++ {
		w.tickAt(ringReadinessInitialDelay + time.Duration(i)*time.Minute)
	}
	if status, _, _ := w.snapshot(); status != ringWalkRolledBack {
		t.Fatalf("walk %s", status)
	}
	w.ep.set(func(s *EndpointStatus) { s.RunningRelease = "" })
	w.tickAt(time.Hour)
	if w.returnCompleted() {
		t.Fatal("rollback reported complete while the site guest names no release")
	}
}

func TestRingSiteExpeditedDoesNotCloseOnAMemberNowHeldOrDivergent(t *testing.T) {
	for name, mark := range map[string]func(*VMOwnership){
		"held":      func(o *VMOwnership) { o.HoldStatus = &MaintenanceHold{} },
		"divergent": func(o *VMOwnership) { o.DivergenceStatus = "divergent" },
	} {
		t.Run(name, func(t *testing.T) {
			w := newRingSiteWorld(t, "ring-de")
			w.localOnTarget()
			w.start()
			if _, err := w.h.ringWalkRunner().expedite(time.Now().UTC(), "test", "test", ""); err != nil {
				t.Fatal(err)
			}
			w.tickAt(0)
			if _, _, r0 := w.snapshot(); r0.Members[ringProofComputer].ExposedAt.IsZero() {
				t.Fatalf("not exposed: %+v", r0)
			}
			w.reg.mu.Lock()
			mark(w.reg.ownerships[ownershipKey("ring-de", PrimaryDesktopID)])
			w.reg.mu.Unlock()
			w.ep.mu.Lock()
			w.ep.err = errors.New("gone")
			w.ep.mu.Unlock()
			w.tickAt(ringExpediteWatch + time.Minute)
			if _, _, r0 := w.snapshot(); !r0.ClosedAt.IsZero() {
				t.Fatalf("R0 closed on a stale sample: %+v", r0)
			}
		})
	}
}

// A 200 whose body cannot be read whole as a JSON object proves nothing.
func TestRingHealthCutOrMalformedBodyIsNotHealthy(t *testing.T) {
	for _, body := range []string{"", "{", `{"status":"o`, "null", "[]", "<html>ok</html>"} {
		if h := parseRingHealth(http.StatusOK, []byte(body)); h.Answered && !h.Wedged {
			t.Errorf("body %q passed as healthy: %+v", body, h)
		}
	}
	// A valid object cut short of its Content-Length.
	guest := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Length", "100")
		_, _ = rw.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(guest.Close)
	h := httpRingHealth(context.Background(), VMOwnership{ComputerURL: guest.URL})
	if h.Answered {
		t.Fatalf("a cut body passed as an answer: %+v", h)
	}
	w := newRingSiteWorld(t, "ring-de")
	bad := parseRingHealth(http.StatusOK, []byte(`{"status":"o`))
	w.ep.set(func(s *EndpointStatus) { s.GuestHealth = &bad })
	w.start()
	w.tickAt(0)
	if _, _, r0 := w.snapshot(); !r0.ClosedAt.IsZero() {
		t.Fatalf("R0 closed on a cut body: %+v", r0)
	}
}

func TestRingLocalAndSiteProbesShareOneDeadline(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	var mu sync.Mutex
	var deadlines []time.Time
	note := func(ctx context.Context) {
		d, _ := ctx.Deadline()
		mu.Lock()
		defer mu.Unlock()
		deadlines = append(deadlines, d)
	}
	w.h.ringHealthProbe = func(ctx context.Context, _ VMOwnership) ringHealth {
		note(ctx)
		return ringHealth{Answered: true, Status: http.StatusOK}
	}
	w.ep.seen = note
	// Every ring is sampled, so the local computer and the site one are both asked.
	w.localOnTarget()
	w.start()
	if _, err := w.h.ringWalkRunner().expedite(time.Now().UTC(), "test", "test", ""); err != nil {
		t.Fatal(err)
	}
	w.tickAt(0)
	if len(deadlines) != 2 || deadlines[0].IsZero() || !deadlines[0].Equal(deadlines[1]) {
		t.Fatalf("probe deadlines %v", deadlines)
	}
}

// The real wiring: home's signed status request has the site read its guest's
// /health, body included; a plain status does not.
func TestSiteStatusReportsTheGuestHealthHomeAsksFor(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	w.siteH.release = "release-test"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	code, body := http.StatusOK, `{"status":"ok"}`
	guest := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		rw.WriteHeader(code)
		_, _ = rw.Write([]byte(body))
	}))
	t.Cleanup(guest.Close)
	w.siteH.mu.Lock()
	vm := *w.siteH.vms[testVM]
	vm.HostURL = guest.URL
	w.siteH.vms[testVM] = &vm
	w.siteH.mu.Unlock()

	epoch := w.row().Epoch
	ask := func() *ringHealth {
		st, err := w.client.StatusWithGuestHealth(context.Background(), w.comp, epoch)
		if err != nil {
			t.Fatal(err)
		}
		return st.GuestHealth
	}
	if h := ask(); h == nil || !h.Answered || h.Status != 200 || h.Wedged {
		t.Fatalf("healthy guest: %+v", h)
	}
	mu.Lock()
	body = `{"status":"degraded","projection_repair_required":{"first_error":"boom"}}`
	mu.Unlock()
	if h := ask(); h == nil || !h.Wedged {
		t.Fatalf("wedged guest: %+v", h)
	}
	mu.Lock()
	code, body = 503, `{}`
	mu.Unlock()
	if h := ask(); h == nil || h.Status != 503 {
		t.Fatalf("unready guest: %+v", h)
	}
	st, err := w.client.Status(context.Background(), w.comp, epoch)
	if err != nil || st.GuestHealth != nil {
		t.Fatalf("a plain status read the guest: %+v %v", st.GuestHealth, err)
	}
}

func TestRingSiteRollbackNotCompleteWhilePlacementUnreadable(t *testing.T) {
	w := newRingSiteWorld(t, "ring-de")
	w.ep.set(func(s *EndpointStatus) { s.Healthy, s.GuestHealth = false, &ringHealth{Answered: true, Status: 503} })
	w.start()
	w.tickAt(0)
	for i := 1; i <= 3; i++ {
		w.tickAt(ringReadinessInitialDelay + time.Duration(i)*time.Minute)
	}
	if status, _, _ := w.snapshot(); status != ringWalkRolledBack {
		t.Fatalf("walk %s", status)
	}
	read := w.h.placementGet
	w.h.placementGet = func(context.Context, string) (placement.Placement, error) {
		return placement.Placement{}, errors.New("control database down")
	}
	// The first tick's read fails; the second falls in the cooldown.
	for i := 1; i <= 2; i++ {
		w.tickAt(time.Duration(i) * time.Hour)
		if w.returnCompleted() {
			t.Fatalf("tick %d: rollback reported complete with the placement unreadable", i)
		}
	}
	w.assertNoLocalAct(t)
	w.h.placementGet = read
	w.h.placementSkipUntil.Store(0)
	w.ep.set(func(s *EndpointStatus) { *s = siteOn("r1") })
	w.tickAt(3 * time.Hour)
	if !w.returnCompleted() {
		t.Fatal("rollback not complete once the placement reads and the site runs the earlier release")
	}
}

func TestRingHealthBodyOverCapIsNoAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		size     int
		answered bool
	}{
		"at the cap":   {maxRingHealthBody, true},
		"over the cap": {maxRingHealthBody + 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			// A whole object followed by spaces: cut at the cap it still parses.
			body := `{"status":"ok"}`
			body += strings.Repeat(" ", tc.size-len(body))
			srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
				_, _ = rw.Write([]byte(body))
			}))
			defer srv.Close()
			got := httpRingHealth(context.Background(), VMOwnership{ComputerURL: srv.URL})
			if got.Answered != tc.answered || got.Status != http.StatusOK {
				t.Fatalf("health = %+v", got)
			}
			if !tc.answered && got.Detail != "health response exceeds 256 KiB" {
				t.Fatalf("detail = %q", got.Detail)
			}
		})
	}
}
