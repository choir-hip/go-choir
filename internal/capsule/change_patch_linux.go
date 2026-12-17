//go:build linux

package capsule

import (
	"context"
	"errors"
	"fmt"
)

// GrantedSourcePatch renders the live /workspace/platform source diff for a
// bound assignment capability as a bounded unified patch, without freezing or
// quiescing the capsule. It is used by the host completion gate to show Jev
// the change and to pin the diff bytes it read against the Complete.
func (e *Executor) GrantedSourcePatch(ctx context.Context, agentRunID, handle string, maxBytes int) ([]byte, string, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "exec")
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return nil, "", fmt.Errorf("capsule granted change unavailable")
	}
	if caps.paused.Load() || caps.pauseBlock.Load() {
		return nil, "", ErrCapsulePaused
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateActive && state != StateFrozen {
		return nil, "", fmt.Errorf("capsule granted change unavailable in state %s", state)
	}
	changes, err := caps.Diff(ctx)
	if err != nil {
		return nil, "", err
	}
	if caps.Spec.ClaudeDelegate {
		if err := e.refuseClaudeTokenInChanges(ctx, caps, changes); err != nil {
			return nil, "", err
		}
	}
	if maxBytes <= 0 {
		maxBytes = CarriedPatchMaxBytes
	}
	patch, err := UnfinishedPatchFromChanges(ctx, caps.MergedDir, changes, maxBytes)
	if err != nil {
		if errors.Is(err, ErrCarriedPatchEmpty) {
			return nil, "", nil
		}
		return nil, "", err
	}
	return patch.Patch, patch.SHA256, nil
}
