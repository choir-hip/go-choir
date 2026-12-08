package vmctl

import (
	"context"
	"errors"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station A4 (mission K6): a refresh in place cut by a site restart leaves a
// computer running on its site with no address bound, and nothing retried the
// bind (docs/problems/a-refresh-cut-by-a-site-restart-leaves-the-computer-unbound-2026-12-08.md).
// The failure list, written first:
//
//  a. a computer that runs under its placement epoch with no site_guests row
//     is bound by the watch on its next look, with nothing started;
//  b. a row bound to another VM id (a stale binding) is replaced by the
//     registry's VM id on the next look;
//  c. a computer already bound (this computer, this epoch, this VM id) causes
//     no act: the watch does not write the table every minute;
//  d. nothing is bound while another act holds the computer (a move, a
//     refresh), and nothing is spent: the next look binds;
//  e. a refused bind (the address is held by a live computer) is tried again
//     on each next look, once per look, and binds when the holder is gone;
//  f. nothing is bound for a VM the site reports under another placement
//     epoch, or one it cannot say is running, or one that is down;
//  g. a bind that fails after a refresh in place started the computer is
//     finished by the next look (the drill's case), with no second boot.

// statusFor wraps an endpoint and edits the status it reports.
type statusFor struct {
	MoveEndpoint
	edit func(*EndpointStatus)
}

func (s statusFor) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	st, err := s.MoveEndpoint.Status(ctx, c, epoch)
	if err == nil && s.edit != nil {
		s.edit(&st)
	}
	return st, err
}

// unbound is a world whose computer runs on node-a with its address unbound.
func unboundWorld(t *testing.T) (*moveWorld, *SiteWatcher) {
	w, sw := watchWorld(t)
	if err := w.store.ReleaseSiteGuests(context.Background(), testComputer); err != nil {
		t.Fatal(err)
	}
	if w.resolves() {
		t.Fatal("setup: the address is still bound")
	}
	return w, sw
}

func TestTheWatchBindsARunningUnboundComputerOnItsNextLook(t *testing.T) { // a
	w, sw := unboundWorld(t)
	boots := w.siteH.bootCount()
	acts := sw.Tick(context.Background())
	if got := actsOf(acts); got != "bound;" {
		t.Fatalf("tick = %q, want bound", got)
	}
	if !w.resolves() {
		t.Fatal("the address is not bound after the look")
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the bind started the computer")
	}
	if got := actsOf(sw.Tick(context.Background())); got != "" {
		t.Fatalf("a second look = %q, want nothing", got)
	}
}

func TestTheWatchReplacesABindingForAnotherVM(t *testing.T) { // b
	w, sw := unboundWorld(t)
	ctx := context.Background()
	if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: testComputer, Epoch: w.row().Epoch, VMID: "vm-stale"}); err != nil {
		t.Fatal(err)
	}
	if got := actsOf(sw.Tick(ctx)); got != "bound;" {
		t.Fatalf("tick = %q, want bound", got)
	}
	g, err := w.store.SiteGuestAt(ctx, "node-a", guestAddr)
	if err != nil || g.VMID != testVM || g.ComputerID != testComputer {
		t.Fatalf("binding = %+v, %v: want the registry's VM %s", g, err, testVM)
	}
}

func TestTheWatchLeavesABoundComputerAlone(t *testing.T) { // c
	w, sw := watchWorld(t)
	if !w.resolves() {
		t.Fatal("setup: a moved computer should be bound")
	}
	before, err := w.store.SiteGuestAt(context.Background(), "node-a", guestAddr)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if acts := sw.Tick(context.Background()); len(acts) != 0 {
			t.Fatalf("look %d acted on a bound computer: %s", i, actsOf(acts))
		}
	}
	if after, _ := w.store.SiteGuestAt(context.Background(), "node-a", guestAddr); after != before {
		t.Fatalf("the binding was rewritten: %+v -> %+v", before, after)
	}
}

func TestTheWatchDoesNotBindWhileAnotherActHoldsTheComputer(t *testing.T) { // d
	w, sw := unboundWorld(t)
	ctx := context.Background()
	if !w.mover.begin(testComputer) {
		t.Fatal("could not hold the computer")
	}
	for i := 0; i < 3; i++ {
		acts := sw.Tick(ctx)
		if len(acts) != 1 || acts[0].Act != "bind waits" || !errors.Is(acts[0].Err, ErrMoveBusy) {
			t.Fatalf("look %d = %q %v, want bind waits (busy)", i, actsOf(acts), acts)
		}
		if w.resolves() {
			t.Fatal("bound while another act held the computer")
		}
	}
	w.mover.end(testComputer)
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("once free = %q, bound %v", got, w.resolves())
	}
}

func TestARefusedBindIsTriedOnEachNextLookAndNotInALoop(t *testing.T) { // e
	w, sw := unboundWorld(t)
	ctx := context.Background()
	if _, _, err := w.store.Ensure(ctx, "computer-squat", "node-a"); err != nil {
		t.Fatal(err)
	}
	if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-squat", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	w.wrapped["node-a"] = statusFor{MoveEndpoint: w.client, edit: func(*EndpointStatus) { calls++ }}
	for i := 0; i < 3; i++ {
		before := calls
		acts := sw.Tick(ctx)
		if len(acts) != 1 || acts[0].Act != "bind failed" || !errors.Is(acts[0].Err, placement.ErrAddressHeld) {
			t.Fatalf("look %d = %q %v, want bind failed (held)", i, actsOf(acts), acts)
		}
		// One look: the watch's status call, the act's, and the bind's read
		// of the address (already known: no polling).
		if n := calls - before; n > 3 {
			t.Fatalf("look %d made %d status calls: a bind retried inside one look", i, n)
		}
	}
	if err := w.store.ReleaseSiteGuests(ctx, "computer-squat"); err != nil {
		t.Fatal(err)
	}
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("after the holder left = %q, bound %v", got, w.resolves())
	}
}

func TestTheWatchBindsNothingForAnotherEpochOrAnUnsureOrDownSite(t *testing.T) { // f
	for name, edit := range map[string]func(*EndpointStatus){
		"another placement epoch": func(s *EndpointStatus) { s.StartedAtMove-- },
		"unknown":                 func(s *EndpointStatus) { s.Unknown = true },
		"no guest address yet":    func(s *EndpointStatus) { s.GuestAddress = "" },
	} {
		t.Run(name, func(t *testing.T) {
			w, sw := unboundWorld(t)
			w.wrapped["node-a"] = statusFor{MoveEndpoint: w.client, edit: edit}
			for i := 0; i < 2; i++ {
				for _, a := range sw.Tick(context.Background()) {
					if a.Act == "bound" || a.Act == "bind failed" || a.Act == "bind waits" {
						t.Fatalf("look %d: %s", i, a.Act)
					}
				}
			}
			if w.resolves() {
				t.Fatal("bound on a status that does not say this VM runs under this placement")
			}
		})
	}
	// A VM that is down is the restart's, not the bind's.
	w, sw := unboundWorld(t)
	w.siteH.die(testVM)
	if got := actsOf(sw.Tick(context.Background())); got != "seen down;" || w.resolves() {
		t.Fatalf("a dead computer: %q, bound %v", got, w.resolves())
	}
}

func TestBindInPlaceRefusesAComputerTheSiteDoesNotRunUnderThisEpoch(t *testing.T) { // f at the act
	w, _ := unboundWorld(t)
	ctx := context.Background()
	if _, err := w.mover.BindInPlace(ctx, testComputer, w.row().Epoch+1); !errors.Is(err, ErrRowChanged) {
		t.Fatalf("a stale epoch = %v, want ErrRowChanged", err)
	}
	w.siteH.die(testVM)
	if _, err := w.mover.BindInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, ErrSiteNotRunning) {
		t.Fatalf("a computer that is down = %v, want ErrSiteNotRunning", err)
	}
	if w.resolves() {
		t.Fatal("bound a computer that is down")
	}
}

func TestARefreshWhoseBindFailedIsBoundByTheNextLook(t *testing.T) { // g
	w, sw := watchWorld(t)
	ctx := context.Background()
	if err := w.store.ReleaseSiteGuests(ctx, testComputer); err != nil {
		t.Fatal(err)
	}
	// The site's controller restarted after the start: home's bind cannot read
	// the status. The start went through.
	cut := &statusCut{MoveEndpoint: w.client}
	w.wrapped["node-a"] = cut
	// A restart in place of a dead computer is the same shape as a refresh's
	// start followed by a bind: the start happens, then the bind fails.
	w.siteH.die(testVM)
	cut.after = true
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); err == nil {
		t.Fatal("the bind should have failed")
	}
	if !w.siteRunning() || w.resolves() {
		t.Fatalf("setup: running %v, bound %v; want running and unbound", w.siteRunning(), w.resolves())
	}
	cut.fail = false
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("next look = %q, bound %v", got, w.resolves())
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the next look booted the computer again")
	}
}

// statusCut fails Status once Start has returned, as a site whose controller
// restarted between the start and the bind does.
type statusCut struct {
	MoveEndpoint
	after bool
	fail  bool
}

func (s *statusCut) Start(ctx context.Context, spec StartSpec) error {
	err := s.MoveEndpoint.Start(ctx, spec)
	if s.after {
		s.fail = true
	}
	return err
}

func (s *statusCut) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	if s.fail {
		return EndpointStatus{}, errors.New("connection refused")
	}
	return s.MoveEndpoint.Status(ctx, c, epoch)
}
