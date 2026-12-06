package vmctl

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Stack B residuals. The failure list, written first:
//
//  2. a target bound early that then fails its health wait, or whose move is
//     abandoned, has its binding released (the abandon covers the early bind), a
//     start retried by resume re-binds the same address idempotently, and a
//     successor computer can take the address afterwards;
//  3. a hold refused as busy leaves the running guest bound (the release is not
//     left standing when nothing was stopped).

type neverHealthy struct{ MoveEndpoint }

func (n neverHealthy) Status(ctx context.Context, c MoveComputer, e int64) (EndpointStatus, error) {
	st, err := n.MoveEndpoint.Status(ctx, c, e)
	st.Healthy = false
	return st, err
}

func TestAnEarlyBoundTargetThatFailsHealthIsReleasedByTheAbandonAndASuccessorCanTakeTheAddress(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.tape.head = "h"
	w.mover.HealthDeadline = 60 * time.Millisecond
	w.wrapped["node-a"] = neverHealthy{MoveEndpoint: w.client}
	_, err := w.move()
	w.failedAt(StepStart, err)
	if !w.resolves() {
		t.Fatal("the target was not bound early (it ran)")
	}
	row := w.row()
	// Resume once the guest is healthy: the same address binds again, idempotently.
	delete(w.wrapped, "node-a")
	if _, err := w.mover.Resume(ctx, testComputer, row.Epoch, MoveRequest{}); err != nil {
		t.Fatalf("a start retried by resume: %v", err)
	}
	if !w.resolves() {
		t.Fatal("not bound after the resumed move")
	}
	// Abandon path: another world, the same early bind, abandoned.
	w2 := newMoveWorld(t)
	w2.tape.head = "h"
	w2.mover.HealthDeadline = 60 * time.Millisecond
	w2.wrapped["node-a"] = neverHealthy{MoveEndpoint: w2.client}
	_, err = w2.move()
	w2.failedAt(StepStart, err)
	delete(w2.wrapped, "node-a")
	if _, err := w2.mover.Abandon(ctx, testComputer, w2.row().Epoch); err != nil {
		t.Fatal(err)
	}
	if w2.resolves() {
		t.Fatal("the abandoned move's early binding survived")
	}
	if _, _, err := w2.store.Ensure(ctx, "computer-successor", "node-a"); err != nil {
		t.Fatal(err)
	}
	if err := w2.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-successor", Epoch: 1}); err != nil {
		t.Fatalf("a successor could not take the released address: %v", err)
	}
}

type busyHold struct{ MoveEndpoint }

func (busyHold) QuiesceAndHold(ctx context.Context, c MoveComputer, e, m int64, busy bool) (ImageInfo, error) {
	return ImageInfo{}, ErrComputerBusy
}

func TestARefusedBusyHoldLeavesTheRunningGuestBound(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.wrapped["node-a"] = busyHold{MoveEndpoint: w.client}
	_, err := w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	if !errors.Is(err, ErrComputerBusy) {
		t.Fatalf("move = %v, want ErrComputerBusy", err)
	}
	if !w.resolves() {
		t.Fatal("a hold refused as busy left the running guest unbound")
	}
}
