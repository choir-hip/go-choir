package computerevent

import (
	"context"
	"errors"
	"testing"
	"time"
)

type deadlineCheckProjection struct {
	*memoryProjection
	deadlines []time.Duration
	minWait   time.Duration
}

func (p *deadlineCheckProjection) Finalize(ctx context.Context, computerID, eventDigest string, receipt Receipt) error {
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		p.deadlines = append(p.deadlines, rem)
		if rem < p.minWait {
			return context.DeadlineExceeded
		}
	}
	return p.memoryProjection.Finalize(ctx, computerID, eventDigest, receipt)
}

func TestInPlaceRecoveryTimeoutMatchesFinalizeTimeout(t *testing.T) {
	if inPlaceRecoveryTimeout < finalizeTimeout {
		t.Fatalf("inPlaceRecoveryTimeout = %s, want >= finalizeTimeout (%s)", inPlaceRecoveryTimeout, finalizeTimeout)
	}
	if inPlaceRecoveryTimeout < 5*time.Minute {
		t.Fatalf("inPlaceRecoveryTimeout = %s, want >= 5m", inPlaceRecoveryTimeout)
	}

	// Verify recoverPreparedInPlaceLocked derives its context deadline from
	// inPlaceRecoveryTimeout rather than a hardcoded 1m value.
	old := inPlaceRecoveryTimeout
	inPlaceRecoveryTimeout = 2 * time.Minute
	t.Cleanup(func() { inPlaceRecoveryTimeout = old })

	baseProj := &memoryProjection{failFinalizeOnce: true}
	appender, _, _ := newRecoveryTestAppender(t, baseProj)
	event := testEvent(t, nil, EventGenesisImported)
	event.ResultingEffectiveCommitment = testDigestA
	input := TransitionInput{TargetStateCommitment: testDigestA}
	bindTestRequest(t, &event, input, nil)
	if _, err := appender.Append(context.Background(), event, input, nil); !errors.Is(err, ErrNeedsProjectionRepair) {
		t.Fatalf("setup append error = %v, want projection repair", err)
	}
	proj := &deadlineCheckProjection{
		memoryProjection: baseProj,
		minWait:          90 * time.Second,
	}
	appender.projection = proj
	if _, err := appender.AppendNew(context.Background(), testEvent(t, nil, EventTrajectoryStarted), TransitionInput{}, nil); err != nil {
		t.Fatalf("recovery append failed: %v (deadlines %v)", err, proj.deadlines)
	}
	if len(proj.deadlines) < 1 {
		t.Fatalf("expected at least 1 finalize call with deadline, got 0")
	}
	// First Finalize is the in-place recovery of the prepared row.
	if proj.deadlines[0] < 90*time.Second || proj.deadlines[0] > 2*time.Minute {
		t.Fatalf("recovery finalize deadline = %s, want within [90s, 2m] (all: %v)", proj.deadlines[0], proj.deadlines)
	}
}
