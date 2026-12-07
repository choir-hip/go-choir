package vmctl

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

// Station G1: the move refuses a computer whose work the destination cannot
// carry. The failure list, written first:
//
//  1. the platform computer to a site whose relay refuses a route its work
//     needs: ErrPreflight (409), naming the routes, and NOTHING changed: the row,
//     the hold, the image, the running source, the saved receipt;
//  2. the same with every needed route relayed: admitted;
//  3. an ordinary computer is admitted with a route closed, and its receipt says
//     what a computer on a site cannot do;
//  4. a move to home is never asked, whatever the class and the relay;
//  5. a resume toward home of a stuck row is never blocked by the check;
//  6. a class that cannot be read is a refusal, not an ordinary computer;
//  7. the default rule is the relay's own (siterelay.Allowed): no copy of it;
//  8. a resume of a held row toward a site that cannot carry the work refuses
//     before the hold is granted again and leaves the row as it was.

func platformClass(context.Context, string) (string, error) { return "critical_protected", nil }
func ordinaryClass(context.Context, string) (string, error) { return "primary", nil }

func relayNothing(int, string, string) bool    { return false }
func relayEverything(int, string, string) bool { return true }

func (w *moveWorld) assertUntouched(before placement.Placement) {
	w.t.Helper()
	if got := w.row(); got != before {
		w.t.Fatalf("the row changed: %+v -> %+v", before, got)
	}
	if !w.homeRunning() || w.siteRunning() {
		w.t.Fatalf("the source stopped or the site started (home %v, site %v)", w.homeRunning(), w.siteRunning())
	}
	if img, _ := w.home.images.Info(testVM); img.Moved != 0 || !img.Present {
		w.t.Fatalf("the source image was touched: %+v", img)
	}
	w.home.mu.Lock()
	holds := w.home.holds
	w.home.mu.Unlock()
	if holds != 0 {
		w.t.Fatalf("a hold was made: %d", holds)
	}
	if rc, ok, _ := w.mover.Receipts.Load(testComputer); ok {
		w.t.Fatalf("a receipt was saved for a refused move: %+v", rc)
	}
}

func TestThePlatformComputerIsNotMovedToASiteThatRefusesItsRoutes(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class, w.mover.RelayAllows = platformClass, relayNothing
	before := w.row()
	_, err := w.move()
	if !errors.Is(err, ErrPreflight) {
		t.Fatalf("move = %v, want ErrPreflight", err)
	}
	for _, want := range []string{"/internal/platform/texture/publications", "/internal/platform/support-verdicts", "/internal/platform/story-entities/candidates", "nothing was held"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
	w.assertUntouched(before)
}

func TestThePlatformComputerIsAdmittedWhenTheRoutesAreRelayed(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class, w.mover.RelayAllows = platformClass, relayEverything
	if _, err := w.move(); err != nil {
		t.Fatalf("move = %v", err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" {
		t.Fatalf("row = %+v", p)
	}
}

// One route still closed refuses, and only that route is named.
func TestOneClosedRouteRefusesAndIsTheOnlyOneNamed(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class = platformClass
	w.mover.RelayAllows = func(svc int, method, uri string) bool { return uri != "/internal/computers/files/snapshot-root" }
	_, err := w.move()
	if !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "snapshot-root") || strings.Contains(err.Error(), "publications") {
		t.Fatalf("move = %v", err)
	}
}

func TestAnOrdinaryComputerIsAdmittedAndTheReceiptSaysWhatASiteCannotDo(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class, w.mover.RelayAllows = ordinaryClass, relayNothing
	rc, err := w.move()
	if err != nil {
		t.Fatalf("move = %v", err)
	}
	said := strings.Join(rc.Warnings, "\n")
	for _, want := range []string{"cannot do the following today", "/internal/computers/files/snapshot-root", "/internal/platform/texture/publications", "ports 8088 and 8089"} {
		if !strings.Contains(said, want) {
			t.Errorf("the receipt does not say %q: %q", want, said)
		}
	}
	// What is relayed is not said.
	w2 := newMoveWorld(t)
	w2.mover.Class, w2.mover.RelayAllows = ordinaryClass, relayEverything
	rc2, err := w2.move()
	if err != nil {
		t.Fatal(err)
	}
	if said2 := strings.Join(rc2.Warnings, "\n"); strings.Contains(said2, "snapshot-root") {
		t.Errorf("a relayed route is still said to be a limit: %q", said2)
	}
}

func TestAMoveToHomeIsNeverAskedWhatTheRelayCarries(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.mover.Class = platformClass
	w.mover.RelayAllows = func(int, string, string) bool { t.Error("the relay was asked about a move to home"); return false }
	if _, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch}); err != nil {
		t.Fatalf("move home = %v", err)
	}
	if p := w.row(); p.SiteID != placement.DefaultHomeSiteID || p.State != placement.StatePlaced {
		t.Fatalf("row = %+v", p)
	}
}

// A move stuck on its way home, resumed with the platform class and a closed
// relay: the check is not made.
func TestAResumeTowardHomeIsNeverBlocked(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.mover.Class = platformClass
	w.mover.RelayAllows = relayNothing
	w.home.startErr = errors.New("no kernel")
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	w.failedAt(StepStart, err)
	w.home.startErr = nil
	w.mover.RelayAllows = func(int, string, string) bool {
		t.Error("the relay was asked while resuming toward home")
		return false
	}
	if _, err := w.mover.Resume(context.Background(), testComputer, w.row().Epoch, MoveRequest{}); err != nil {
		t.Fatalf("resume = %v", err)
	}
	if p := w.row(); p.SiteID != placement.DefaultHomeSiteID || p.State != placement.StatePlaced || p.Stuck != "" {
		t.Fatalf("row = %+v", p)
	}
}

// A resume of a held row (placed, holding) toward a site that cannot carry the
// work refuses in the preflight, as a move would, before the hold is granted
// again; the mark the operator reads is the one it was.
func TestAResumeOfAHeldRowTowardASiteThatCannotCarryTheWorkRefuses(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(s string) error {
		if s == StepHold {
			return errCrashed
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	before := w.row()
	w.mover.Class, w.mover.RelayAllows = platformClass, relayNothing
	_, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	if !errors.Is(err, ErrPreflight) {
		t.Fatalf("resume = %v, want ErrPreflight", err)
	}
	if got := w.row(); got != before {
		t.Fatalf("the row changed: %+v -> %+v", before, got)
	}
}

func TestAClassThatCannotBeReadIsARefusalNotAnOrdinaryComputer(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class = func(context.Context, string) (string, error) { return "", errors.New("registry unreadable") }
	w.mover.RelayAllows = relayEverything
	before := w.row()
	_, err := w.move()
	if !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "registry unreadable") {
		t.Fatalf("move = %v", err)
	}
	w.assertUntouched(before)
}

// With no injected rule the mover asks the relay itself: whatever the relay
// carries is what decides, so the refusal ends when the routes are relayed.
func TestTheDefaultRuleIsTheRelaysOwn(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class = platformClass
	needs, _ := siterelay.NeedsOf("critical_protected")
	closed := siterelay.Closed(needs)
	_, err := w.move()
	if len(closed) > 0 {
		if !errors.Is(err, ErrPreflight) {
			t.Fatalf("the relay refuses %d needed route(s) and the move = %v", len(closed), err)
		}
		for _, n := range closed {
			if !strings.Contains(err.Error(), n.Path) {
				t.Errorf("the refusal does not name %s", n.Path)
			}
		}
		return
	}
	if err != nil {
		t.Fatalf("the relay carries every needed route and the move = %v", err)
	}
}
