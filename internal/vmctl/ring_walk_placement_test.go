package vmctl

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station A4, the stale-row wake spam (docs/definitions/choir-durable-hosts-2026-12-08.md,
// node_differences). Home keeps a hibernated ownership row for a computer
// placed on Node A (session lookup reads it). The ring walk read that row as a
// down local computer and asked for an R0 wake every backoff gap; the
// placement gate refused each one ("not placed on this host").
//
// The failure list, written before the fix:
//
//  1. A computer whose placement names another site, with a stale hibernated
//     home row: the walk asks for no wake (the observation is not a local
//     computer), the member records no wake attempt.
//  2. A computer whose placement is moving or recovering, on either side of
//     the move: no wake either (the gate refuses a start the mover does not
//     make).
//  3. A computer placed on this host: the wake is asked, as before.
//  4. No row, a removed row, an unreadable store and a handler with no
//     placements at all: the wake is asked, as before. Only a read row that
//     names another site or another state leaves the walk; a refusal the gate
//     would still make stays the gate's.
//  5. The home row stays: the ownership registry is not touched.

const ringPlacementHome = "node-b"

// ringElsewhereFixture is the ring fixture with d@e hibernated, a release
// walking, and a placement read that answers get (nil: no placements at all).
func ringElsewhereFixture(t *testing.T, get func(context.Context, string) (placement.Placement, error)) (*ringFixture, *int) {
	t.Helper()
	f := newRingHandlerFixture(t)
	f.reg.mu.Lock()
	own := f.reg.ownerships[ownershipKey("ring-de", "primary")]
	own.State = VMStateHibernated
	f.reg.mu.Unlock()
	if get != nil {
		f.h.SetPlacements(placement.NewStore(nil), ringPlacementHome)
		f.h.placementGet = get
	}
	woke := 0
	f.h.ringWaker = func(ringAction) { woke++ }
	f.deploy("r2", "commit-r2")
	f.h.syncRingWalk()
	return f, &woke
}

// tickLater runs one walk tick past R0's enroll grace, as the ticker does.
func tickLater(f *ringFixture) {
	now := time.Now().UTC().Add(ringR0EnrollGrace + time.Minute)
	obs := f.h.ringObservations(context.Background(), false)
	f.h.applyRingActions(now, f.h.ringWalkRunner().stepWith(now, obs))
}

func placementFor(site, state, target string) func(context.Context, string) (placement.Placement, error) {
	return func(_ context.Context, id string) (placement.Placement, error) {
		return placement.Placement{ComputerID: id, SiteID: site, State: state, TargetSiteID: target, Epoch: 3}, nil
	}
}

func TestRingWalkDoesNotWakeAComputerPlacedElsewhere(t *testing.T) {
	cases := []struct {
		name string
		get  func(context.Context, string) (placement.Placement, error)
		want int // wakes asked
	}{
		{"placed on another site", placementFor("node-a", placement.StatePlaced, ""), 0},
		{"moving off another site", placementFor("node-a", placement.StateMoving, "node-c"), 0},
		{"moving from this host to a site", placementFor(ringPlacementHome, placement.StateMoving, "node-a"), 0},
		{"moving from a site to this host", placementFor("node-a", placement.StateMoving, ringPlacementHome), 0},
		{"recovering on a site", placementFor("node-a", placement.StateRecovering, ""), 0},
		{"recovering on this host", placementFor(ringPlacementHome, placement.StateRecovering, ""), 0},

		{"placed on this host", placementFor(ringPlacementHome, placement.StatePlaced, ""), 1},
		{"no placement row", func(context.Context, string) (placement.Placement, error) {
			return placement.Placement{}, placement.ErrNotFound
		}, 1},
		{"removed row", placementFor("node-a", placement.StateRemoved, ""), 1},
		{"store unreadable", func(context.Context, string) (placement.Placement, error) {
			return placement.Placement{}, errors.New("control database down")
		}, 1},
		{"no placements installed", nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, woke := ringElsewhereFixture(t, tc.get)
			tickLater(f)
			if *woke != tc.want {
				t.Fatalf("wakes asked = %d, want %d", *woke, tc.want)
			}
			// No later tick makes the spam either: the backoff is the walk's, and
			// a skipped computer never starts it.
			if tc.want == 0 {
				for i := 0; i < 3; i++ {
					tickLater(f)
				}
				if *woke != 0 {
					t.Fatalf("wakes asked after more ticks = %d, want 0", *woke)
				}
				for _, m := range ringStatusMembers(f, ringR0) {
					if m.WakeAttempts != 0 {
						t.Fatalf("the walk counted %d wake attempts for a computer this host does not serve: %+v", m.WakeAttempts, m)
					}
				}
			}
			// The home row stays for session lookup, whatever the walk does.
			got := f.reg.GetOwnershipForDesktop("ring-de", "primary")
			if got == nil || got.State != VMStateHibernated {
				t.Fatalf("the ownership row was changed: %+v", got)
			}
		})
	}
}

// A computer placed elsewhere is never observed as a local one (the proof
// computer is observed as a site computer); one placed here is local.
func TestRingObservationsNeverReadAComputerPlacedElsewhereAsLocal(t *testing.T) {
	f, _ := ringElsewhereFixture(t, placementFor("node-a", placement.StatePlaced, ""))
	for _, o := range f.h.ringObservations(context.Background(), false) {
		if o.UserID == "ring-de" && (!o.Remote || o.Active || o.Release != "") {
			t.Fatalf("a computer placed on node-a was observed as a local one: %+v", o)
		}
	}
	// The same read answers for every computer.
	f2, _ := ringElsewhereFixture(t, placementFor(ringPlacementHome, placement.StatePlaced, ""))
	seen := map[string]bool{}
	for _, o := range f2.h.ringObservations(context.Background(), false) {
		seen[o.UserID] = true
	}
	if !seen["ring-de"] || !seen["ring-other"] {
		t.Fatalf("computers placed here must be observed: %v", seen)
	}
}

// ringStatusMembers is the walk's members of one ring.
func ringStatusMembers(f *ringFixture, ring ringID) []*ringMember {
	r := f.h.ringWalkRunner()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Walk == nil {
		return nil
	}
	var out []*ringMember
	for _, p := range r.state.Walk.Rings {
		if p.Ring == ring {
			for _, m := range p.Members {
				out = append(out, m)
			}
		}
	}
	return out
}
