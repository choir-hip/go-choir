package agentcore

import (
	"context"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// DeskTestWorkerBin lets the external test package run real desk cells.
func DeskTestWorkerBin(t *testing.T) { deskTestWorkerBin(t) }

// ShowTextureFrameForTest injects the run's current frame the way its next
// model call would, and records it in the run's memory.
func ShowTextureFrameForTest(t *testing.T, rt *Runtime, rec *types.RunRecord) {
	t.Helper()
	turns, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(turns) != 1 {
		t.Fatalf("frame turns = %d, %v", len(turns), err)
	}
	if _, err := rt.store.AppendRunMemoryEntry(context.Background(), types.RunMemoryEntry{RunID: rec.RunID, OwnerID: rec.OwnerID, AgentID: rec.AgentID,
		Kind: types.RunMemoryEntryMessage, Role: types.RunMemoryRoleRuntimeInjection, Message: turns[0]}); err != nil {
		t.Fatal(err)
	}
}

// ResearchGapPosteriorsForTest reads the summary the next forecast starts from.
func ResearchGapPosteriorsForTest(t *testing.T, rt *Runtime, ownerID, computerID string) ResearchGapPosteriorSummary {
	t.Helper()
	s, err := rt.researchGapPosteriors(context.Background(), ownerID, computerID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
