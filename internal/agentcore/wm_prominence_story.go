package agentcore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// StoryProminenceScore returns the normalized multi-horizon prominence summary
// for docID from the computer's world-machine snapshot. Callers use it to
// export a live story's prominence with its revision/publication.
func (rt *Runtime) StoryProminenceScore(ctx context.Context, ownerID, computerID, docID string, now time.Time) (worldmachine.StoryProminenceSummary, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.StoryProminenceSummary{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = strings.TrimSpace(rt.TextureComputerID())
	}
	docID = strings.TrimSpace(docID)
	if ownerID == "" || computerID == "" || docID == "" {
		return worldmachine.StoryProminenceSummary{}, fmt.Errorf("%w: owner_id, computer_id and doc_id are required", worldmachine.ErrInvalidInput)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmKernelContext(ctx))
	if err != nil {
		return worldmachine.StoryProminenceSummary{}, err
	}
	defer release()
	return worldmachine.StoryProminenceScore(snap, docID, now), nil
}

// StoryRevisionProminenceScore returns the normalized multi-horizon prominence
// summary strictly for revisionID of docID, preventing a newer revision that
// omitted prominence declarations from silently inheriting an earlier score.
func (rt *Runtime) StoryRevisionProminenceScore(ctx context.Context, ownerID, computerID, docID, revisionID string, now time.Time) (worldmachine.StoryProminenceSummary, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.StoryProminenceSummary{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = strings.TrimSpace(rt.TextureComputerID())
	}
	docID = strings.TrimSpace(docID)
	if ownerID == "" || computerID == "" || docID == "" {
		return worldmachine.StoryProminenceSummary{}, fmt.Errorf("%w: owner_id, computer_id and doc_id are required", worldmachine.ErrInvalidInput)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmKernelContext(ctx))
	if err != nil {
		return worldmachine.StoryProminenceSummary{}, err
	}
	defer release()
	return worldmachine.StoryRevisionProminenceScore(snap, docID, revisionID, now), nil
}
