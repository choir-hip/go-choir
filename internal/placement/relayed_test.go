package placement

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
)

// Station R1: a relayed guest is the pair (site, address); the same address on
// two sites is two computers, and a binding serves a call only while the
// placement is at the epoch it was bound at and serves the site.

func addSite(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES (?, 'server', 'site', 'active', 1, now()) ON CONFLICT DO NOTHING`, id); err != nil {
		t.Fatal(err)
	}
}

func TestServesRelayedTable(t *testing.T) {
	cases := []struct {
		name string
		p    Placement
		site string
		ok   bool
	}{
		{"placed here", Placement{State: StatePlaced, SiteID: "a"}, "a", true},
		{"placed elsewhere", Placement{State: StatePlaced, SiteID: "b"}, "a", false},
		{"moving, the target", Placement{State: StateMoving, SiteID: "home", TargetSiteID: "a"}, "a", true},
		{"moving, the source", Placement{State: StateMoving, SiteID: "a", TargetSiteID: "b"}, "a", false},
		{"moving with no target", Placement{State: StateMoving, SiteID: "a"}, "a", false},
		{"recovering", Placement{State: StateRecovering, SiteID: "a"}, "a", false},
		{"removed", Placement{State: StateRemoved, SiteID: "a"}, "a", false},
		{"no site claimed", Placement{State: StatePlaced, SiteID: ""}, "", false},
	}
	for _, c := range cases {
		err := ServesRelayed(c.p, c.site)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
		if err != nil && RefusalWire(err).Code == "" {
			t.Errorf("%s: the refusal is not typed: %v", c.name, err)
		}
	}
}

func TestTheSameAddressOnTwoSitesIsTwoComputers(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	addSite(t, s, "site-b")
	for _, c := range []struct{ id, site string }{{"computer-a1", "site-a"}, {"computer-b1", "site-b"}} {
		if _, _, err := s.Ensure(ctx, c.id, c.site); err != nil {
			t.Fatal(err)
		}
		if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: c.site, Address: "10.200.0.2", ComputerID: c.id, Epoch: 1, UserID: "u-" + c.id}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := s.ResolveRelayed(ctx, "site-a", "10.200.0.2")
	if err != nil || a.ComputerID != "computer-a1" || a.UserID != "u-computer-a1" {
		t.Fatalf("site-a: %+v %v", a, err)
	}
	b, err := s.ResolveRelayed(ctx, "site-b", "10.200.0.2")
	if err != nil || b.ComputerID != "computer-b1" {
		t.Fatalf("site-b: %+v %v", b, err)
	}
	// Neither can act as the other: the other site's address binds nothing here.
	if _, err := s.ResolveRelayed(ctx, "site-c", "10.200.0.2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unbound site: %v", err)
	}
	// Re-binding one site's address does not touch the other's.
	if _, _, err := s.Ensure(ctx, "computer-a2", "site-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseSiteGuests(ctx, "computer-a1"); err != nil { // the old holder stopped
		t.Fatal(err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-a2", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.ResolveRelayed(ctx, "site-b", "10.200.0.2"); g.ComputerID != "computer-b1" {
		t.Fatalf("site-b changed with site-a: %+v", g)
	}
	if g, _ := s.ResolveRelayed(ctx, "site-a", "10.200.0.2"); g.ComputerID != "computer-a2" {
		t.Fatalf("site-a did not rebind: %+v", g)
	}
}

func TestABindingServesOnlyWhilePlacementIsAtItsEpochAndSite(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	addSite(t, s, "site-b")
	if _, _, err := s.Ensure(ctx, "computer-x", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	// Moving to site-a at epoch 2: the target is served, at the bound epoch.
	moving, err := s.Move(ctx, "computer-x", 1, DefaultHomeSiteID, StateMoving, "site-a", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-x", Epoch: moving.Epoch}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveRelayed(ctx, "site-a", "10.200.0.2"); err != nil {
		t.Fatalf("the target of a move: %v", err)
	}
	// A site claiming a computer that is placed elsewhere cannot even bind it.
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-b", Address: "10.200.0.9", ComputerID: "computer-x", Epoch: moving.Epoch}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a site binding a computer placed elsewhere: %v", err)
	}
	if _, err := s.ResolveRelayed(ctx, "site-b", "10.200.0.9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a site claiming a computer placed elsewhere: %v", err)
	}
	// The computer moves away from site-a: its old binding binds nothing.
	cur, _ := s.Get(ctx, "computer-x")
	rolled, err := s.Rollback(ctx, "computer-x", cur.Epoch, DefaultHomeSiteID, "site-a", "move:x rolled", StuckMark(StuckAbandoning, "stop"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishAbandon(ctx, "computer-x", rolled.Epoch, DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStuck(ctx, "computer-x", rolled.Epoch, StatePlaced, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveRelayed(ctx, "site-a", "10.200.0.2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a computer moved away from the site: %v", err)
	}
	// The same site again, at a higher epoch than the binding: the stale
	// binding (an old boot's) binds nothing until it is rebound.
	cur, _ = s.Get(ctx, "computer-x")
	again, err := s.Move(ctx, "computer-x", cur.Epoch, "site-a", StatePlaced, "", "to site-a again")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveRelayed(ctx, "site-a", "10.200.0.2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a binding from an earlier epoch: %v", err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-x", Epoch: again.Epoch}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveRelayed(ctx, "site-a", "10.200.0.2"); err != nil {
		t.Fatalf("rebound at the current epoch: %v", err)
	}
}

func TestBindSiteGuestRefusesWhatIsNotAnAddressOrASite(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	for _, g := range []SiteGuest{
		{SiteID: "site-a", Address: "not-an-ip", ComputerID: "c", Epoch: 1},
		{SiteID: "site-a", Address: "10.0.0.2", ComputerID: "", Epoch: 1},
		{SiteID: "site-a", Address: "10.0.0.2", ComputerID: "c", Epoch: 0},
		{SiteID: "", Address: "10.0.0.2", ComputerID: "c", Epoch: 1},
		{SiteID: "no-such-site", Address: "10.0.0.2", ComputerID: "c", Epoch: 1},
	} {
		if err := s.BindSiteGuest(ctx, g); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", g, err)
		}
	}
}

func TestRemovingAComputerForgetsItsSiteGuests(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	if _, _, err := s.Ensure(ctx, "computer-gone", "site-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-gone", Epoch: 1, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "computer-gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SiteGuestAt(ctx, "site-a", "10.200.0.2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the binding of a removed computer: %v", err)
	}
	if err := s.Remove(ctx, "computer-gone"); err != nil { // idempotent
		t.Fatal(err)
	}
}

// The interface the mover calls (station R1): BindSiteGuest and its clearing.
// The failure list, written before the code:
//  1. a binding for a computer whose placement is at another epoch, or does not
//     serve the site, is refused (ErrInvalid) and writes nothing;
//  2. every placement write that bumps the epoch forgets the computer's older
//     bindings, so a fenced boot's address binds nothing and is not even kept;
func TestBindSiteGuestRefusesAPlacementThatDoesNotServeTheSiteAtTheEpoch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	addSite(t, s, "site-b")
	if _, _, err := s.Ensure(ctx, "computer-y", "site-a"); err != nil {
		t.Fatal(err)
	}
	for name, g := range map[string]SiteGuest{
		"another epoch": {SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-y", Epoch: 2},
		"another site":  {SiteID: "site-b", Address: "10.200.0.2", ComputerID: "computer-y", Epoch: 1},
		"no computer":   {SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-none", Epoch: 1},
	} {
		if err := s.BindSiteGuest(ctx, g); err == nil {
			t.Errorf("%s: the binding was written", name)
		}
		if _, err := s.SiteGuestAt(ctx, g.SiteID, g.Address); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: a row exists: %v", name, err)
		}
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-y", Epoch: 1}); err != nil {
		t.Fatalf("the right site at the right epoch: %v", err)
	}
}

func TestAPlacementWriteForgetsOlderBindings(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	if _, _, err := s.Ensure(ctx, "computer-z", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	moving, err := s.Move(ctx, "computer-z", 1, DefaultHomeSiteID, StateMoving, "site-a", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-z", Epoch: moving.Epoch}); err != nil {
		t.Fatal(err)
	}
	// A write that does not bump the epoch (the mover's completion, which is
	// not in this lane) must keep it: the binding is of the moving epoch.
	if _, err := s.SiteGuestAt(ctx, "site-a", "10.200.0.2"); err != nil {
		t.Fatalf("the binding of the current epoch: %v", err)
	}
	if _, err := s.Rollback(ctx, "computer-z", moving.Epoch, DefaultHomeSiteID, "site-a", "move:z rolled", StuckMark(StuckAbandoning, "stop")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SiteGuestAt(ctx, "site-a", "10.200.0.2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a write that bumped the epoch kept the older binding: %v", err)
	}
}

// R1c: addresses have one spelling in the table; a bind never silently
// replaces a live sibling's; release frees the address.
func TestSiteGuestsAreKeyedByTheCanonicalAddress(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	if _, _, err := s.Ensure(ctx, "computer-m", "site-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "::ffff:10.200.0.2", ComputerID: "computer-m", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	for _, spelling := range []string{"10.200.0.2", "::ffff:10.200.0.2", "0:0:0:0:0:ffff:10.200.0.2"} {
		if g, err := s.ResolveRelayed(ctx, "site-a", spelling); err != nil || g.Address != "10.200.0.2" {
			t.Errorf("%s: %+v %v", spelling, g, err)
		}
	}
}

func TestABindNeverReplacesALiveSiblingAndReleaseFreesTheAddress(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	for _, c := range []string{"computer-1", "computer-2"} {
		if _, _, err := s.Ensure(ctx, c, "site-a"); err != nil {
			t.Fatal(err)
		}
	}
	bind := func(c string) error {
		return s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: c, Epoch: 1})
	}
	if err := bind("computer-1"); err != nil {
		t.Fatal(err)
	}
	if err := bind("computer-1"); err != nil { // the same computer again
		t.Fatalf("a rebind by the holder: %v", err)
	}
	if err := bind("computer-2"); !errors.Is(err, ErrAddressHeld) {
		t.Fatalf("a live sibling's address was taken: %v", err)
	}
	if g, _ := s.ResolveRelayed(ctx, "site-a", "10.200.0.2"); g.ComputerID != "computer-1" {
		t.Fatalf("the holder lost the address: %+v", g)
	}
	if err := s.ReleaseSiteGuests(ctx, "computer-1"); err != nil {
		t.Fatal(err)
	}
	if err := bind("computer-2"); err != nil {
		t.Fatalf("after the release: %v", err)
	}
	// A holder whose placement moved on (its binding is stale) does not hold it.
	cur, _ := s.Get(ctx, "computer-2")
	if _, err := s.Move(ctx, "computer-2", cur.Epoch, "site-a", StatePlaced, "", "bump"); err != nil {
		t.Fatal(err)
	}
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: "10.200.0.2", ComputerID: "computer-1", Epoch: 1}); err != nil {
		t.Fatalf("a stale holder (its row was dropped by the epoch bump): %v", err)
	}
}

// Two binds of different computers to one (site, address) at once, with no row
// there yet: a lock on a row that does not exist locks nothing. Exactly one
// wins, the other is refused ErrAddressHeld, the winner's row is intact.
func TestTwoConcurrentBindsToOneAddressExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	for _, c := range []string{"computer-p", "computer-q"} {
		if _, _, err := s.Ensure(ctx, c, "site-a"); err != nil {
			t.Fatal(err)
		}
	}
	for round := 0; round < 50; round++ {
		addr := "10.201." + strconv.Itoa(round/200) + "." + strconv.Itoa(round%200+2)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, c := range []string{"computer-p", "computer-q"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = s.BindSiteGuest(ctx, SiteGuest{SiteID: "site-a", Address: addr, ComputerID: c, Epoch: 1, UserID: "u-" + c})
			}()
		}
		close(start)
		wg.Wait()
		wins := 0
		for _, e := range errs {
			switch {
			case e == nil:
				wins++
			case !errors.Is(e, ErrAddressHeld):
				t.Fatalf("round %d: %v", round, e)
			}
		}
		g, err := s.SiteGuestAt(ctx, "site-a", addr)
		if wins != 1 || err != nil {
			t.Fatalf("round %d: %d winners (%v, %v), row %+v %v", round, wins, errs[0], errs[1], g, err)
		}
		winner := "computer-p"
		if errs[1] == nil {
			winner = "computer-q"
		}
		if g.ComputerID != winner || g.UserID != "u-"+winner {
			t.Fatalf("round %d: the winner %s lost its row: %+v", round, winner, g)
		}
	}
}

// Station R1 meets M5: the mover's own writers forget older bindings in the same
// transaction as the epoch bump, and its completion (same epoch) keeps the binding
// it just made.
func TestTheMoversWritersForgetOlderBindingsAndItsCompletionKeepsTheNewOne(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addSite(t, s, "site-a")
	bind := func(id string, epoch int64, site string) {
		t.Helper()
		if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: site, Address: "10.200.0.2", ComputerID: id, Epoch: epoch}); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(why string) {
		t.Helper()
		if _, err := s.SiteGuestAt(ctx, "site-a", "10.200.0.2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s kept an older binding: %v", why, err)
		}
	}
	// BeginMove: placed on site-a with a binding at epoch 1; the move bumps.
	if _, _, err := s.Ensure(ctx, "c-begin", "site-a"); err != nil {
		t.Fatal(err)
	}
	bind("c-begin", 1, "site-a")
	if _, err := s.BeginMove(ctx, "c-begin", 1, "site-a", DefaultHomeSiteID, "move:b head:h sha:s"); err != nil {
		t.Fatal(err)
	}
	gone("BeginMove")
	// Rollback.
	if _, _, err := s.Ensure(ctx, "c-roll", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	mv, err := s.BeginMove(ctx, "c-roll", 1, DefaultHomeSiteID, "site-a", "move:r head:h sha:s")
	if err != nil {
		t.Fatal(err)
	}
	bind("c-roll", mv.Epoch, "site-a")
	if _, err := s.Rollback(ctx, "c-roll", mv.Epoch, DefaultHomeSiteID, "site-a", "move:r rolled", StuckMark(StuckAbandoning, "stop")); err != nil {
		t.Fatal(err)
	}
	gone("Rollback")
	// Reclaim.
	if _, _, err := s.Ensure(ctx, "c-reclaim", "site-a"); err != nil {
		t.Fatal(err)
	}
	bind("c-reclaim", 1, "site-a")
	if err := s.SetStuck(ctx, "c-reclaim", 1, StatePlaced, StuckMark(StuckHolding, "hold")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reclaim(ctx, "c-reclaim", 1, "site-a", "move:q reclaimed held:2"); err != nil {
		t.Fatal(err)
	}
	gone("Reclaim")
	// CompleteMove keeps the binding of its own epoch.
	if _, _, err := s.Ensure(ctx, "c-done", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	mv, err = s.BeginMove(ctx, "c-done", 1, DefaultHomeSiteID, "site-a", "move:d head:h sha:s")
	if err != nil {
		t.Fatal(err)
	}
	bind("c-done", mv.Epoch, "site-a")
	if _, err := s.CompleteMove(ctx, "c-done", mv.Epoch, "site-a", "move:d done", ""); err != nil {
		t.Fatal(err)
	}
	if g, err := s.SiteGuestAt(ctx, "site-a", "10.200.0.2"); err != nil || g.ComputerID != "c-done" {
		t.Fatalf("the completion forgot the binding it just made: %v %+v", err, g)
	}
}
