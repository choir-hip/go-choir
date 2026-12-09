package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// openFreezeCandidate opens the promotion candidate for an engineering
// assignment that freezes a change with no candidate yet (Gate 2 track D:
// self-development is not a special operation; any request whose capsule
// result would change the computer becomes a candidate). The candidate is
// keyed by the assignment, bound to the assignment's trajectory, pins the
// current heads, and opens only when the computer's signed mode authorizes
// proposals. Verification, decision, materialization and rollback key off
// the operation unchanged.
func openFreezeCandidate(ctx context.Context, operations *selfdev.Store, authorizeProposal func(context.Context) error, computerID, trajectoryID, assignmentID, objective string) (selfdev.Operation, error) {
	computerID, trajectoryID, assignmentID = strings.TrimSpace(computerID), strings.TrimSpace(trajectoryID), strings.TrimSpace(assignmentID)
	if operations == nil || authorizeProposal == nil || computerID == "" || trajectoryID == "" || assignmentID == "" {
		return selfdev.Operation{}, fmt.Errorf("self-development candidate: incomplete freeze identity")
	}
	// C1e D2: the operation is the assignment's, resolved by its idempotency
	// key. An existing one is returned before the mode is consulted, so a
	// re-freeze after the mode is switched off still reaches its own
	// operation; a retry on the same trajectory opens its own.
	// Engineer reuse (engineer_reuse.go): the current revision is returned
	// unless management rejected it while its engineer was live, which
	// opens the next revision of the same assignment.
	revision := 1
	if existing, current, found, err := assignmentOperation(ctx, operations, computerID, assignmentID); err != nil {
		return selfdev.Operation{}, fmt.Errorf("self-development candidate: %w", err)
	} else if found && !freezeOpensNextRevision(existing, current) {
		return advanceFreezeCandidate(ctx, operations, existing)
	} else if found {
		revision = current + 1
	}
	idempotencyKey := store.EngineeringFreezeRevisionIdempotencyKey(assignmentID, revision)
	if err := authorizeProposal(ctx); err != nil {
		return selfdev.Operation{}, fmt.Errorf("self-development candidate: the computer's mode does not authorize a proposal: %w", err)
	}
	promptRef, err := computerevent.ArtifactRefFromDigest(computerevent.DigestBytes([]byte(strings.TrimSpace(objective))))
	if err != nil {
		return selfdev.Operation{}, err
	}
	operation, err := operations.Start(ctx, selfdev.StartRequest{
		ComputerID: computerID, IdempotencyKey: idempotencyKey, PromptArtifactRef: promptRef.String(),
		OperationID: store.EngineeringFreezeRevisionOperationID(computerID, assignmentID, revision), TrajectoryID: trajectoryID,
	})
	if errors.Is(err, selfdev.ErrOperationOpen) {
		// One open operation per computer. A completed assignment's frozen
		// candidate stays open for management's Verify and the owner's
		// decision, so the next assignment cannot freeze until then. Say so
		// on this assignment's run, so it reports instead of retrying until
		// its deadline (review round 2, R3). The advice is a failed report:
		// a partial one does not end the assignment, and the completion
		// guard then cancels it (FP4 round 3, P2).
		log.Printf("selfdev: assignment %s cannot freeze: %v", assignmentID, err)
		return selfdev.Operation{}, fmt.Errorf("self-development candidate: assignment %s cannot freeze until the open candidate settles (%w); "+
			"a frozen, verified or awaiting_approval candidate waits for management's Verify and the owner's decision, which this assignment cannot make; "+
			"report the work as failed: Complete with result failed and this refusal as the reason, instead of retrying the freeze", assignmentID, err)
	}
	if err != nil {
		return selfdev.Operation{}, fmt.Errorf("self-development candidate: open: %w", err)
	}
	return advanceFreezeCandidate(ctx, operations, operation)
}

// operationStateTerminal reports whether an operation has left flight: it
// failed, was rejected, was rolled back, or was applied.
func operationStateTerminal(state string) bool {
	switch state {
	case selfdev.StateFailed, selfdev.StateRejected, selfdev.StateRolledBack, selfdev.StateApplied:
		return true
	}
	return false
}

// pickTrajectoryOperation is the explicit pick a trajectory-wide caller makes
// among a trajectory's operations (C1e D2: each assignment opens its own, so
// a trajectory can carry several). It names the newest operation still in
// flight, or else the newest. ops is in creation order (ListByTrajectory).
// A caller that must not treat a finished operation as current uses
// pickLiveTrajectoryOperation instead.
func pickTrajectoryOperation(ops []selfdev.Operation) (selfdev.Operation, bool) {
	if op, ok := pickLiveTrajectoryOperation(ops); ok {
		return op, true
	}
	if len(ops) == 0 {
		return selfdev.Operation{}, false
	}
	return ops[len(ops)-1], true
}

// pickLiveTrajectoryOperation names the newest operation still in flight, and
// none when every operation on the trajectory is terminal. The Texture run
// context supervises only a live operation (R10-1): a document whose round
// failed is not supervising it, and an owner revision on that document is new
// work, not a forbidden re-run.
func pickLiveTrajectoryOperation(ops []selfdev.Operation) (selfdev.Operation, bool) {
	for i := len(ops) - 1; i >= 0; i-- {
		if operationStateTerminal(ops[i].State) {
			continue
		}
		return ops[i], true
	}
	return selfdev.Operation{}, false
}

func advanceFreezeCandidate(ctx context.Context, operations *selfdev.Store, operation selfdev.Operation) (selfdev.Operation, error) {
	if operation.State != selfdev.StateRequested {
		return operation, nil
	}
	return operations.Transition(ctx, operation.ComputerID, operation.OperationID, selfdev.StateRequested, selfdev.StateExecuting, nil)
}

// selfDevelopmentProposalAuthorized reports whether the computer's current
// mode authorizes opening a proposal. Off does not; a platform computer does
// not self-develop whatever its mode (owner ruling 2026-11-06); a computer
// with no mode row is apply.
func (rt *Runtime) selfDevelopmentProposalAuthorized(ctx context.Context) error {
	if err := rt.selfDevelopmentModeAuthorizes(ctx); err != nil {
		return err
	}
	// A correctness refusal: a placement the host build is closed to cannot
	// finish a candidate, so none is opened (self_development_placement.go).
	if msg, refused := rt.placementRefusal(ctx); refused {
		return errors.New(msg)
	}
	return nil
}

// selfDevelopmentModeAuthorizes is the mode half of the check, with no
// placement question.
func (rt *Runtime) selfDevelopmentModeAuthorizes(ctx context.Context) error {
	if rt == nil || rt.selfdevControl == nil {
		return fmt.Errorf("self-development mode authority unavailable")
	}
	if platform.IsPlatformComputer(rt.standingComputerID()) {
		return fmt.Errorf("a platform computer does not self-develop (owner ruling 2026-11-06)")
	}
	mode, err := rt.selfdevControl.SelfDevelopmentMode(ctx)
	if err != nil {
		return err
	}
	if canonical := platform.CanonicalSelfDevelopmentMode(mode.Mode); canonical != platform.SelfDevelopmentModeApply {
		return fmt.Errorf("mode is %q", canonical)
	}
	return nil
}

// selfDevelopmentProposalAdvertised is the read-only form of
// selfDevelopmentProposalAuthorized for the prompt builder: it reads the mode
// and the recorded placement refusal, never probes the relay and never deletes
// the record. Probing stays on the work-start paths.
func (rt *Runtime) selfDevelopmentProposalAdvertised(ctx context.Context) bool {
	if rt.placementRefusalRecorded() {
		return false
	}
	return rt.selfDevelopmentModeAuthorizes(ctx) == nil
}
