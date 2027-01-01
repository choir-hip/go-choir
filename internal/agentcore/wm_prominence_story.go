package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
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
	revisionID = strings.TrimSpace(revisionID)
	if snap, release, ok := rt.acquireWarmOrFastWMSnapshot(wmKernelContext(ctx), ownerID, computerID, wmHotReadTimeout); ok {
		defer release()
		return worldmachine.StoryRevisionProminenceScore(snap, docID, revisionID, now), nil
	}
	if err := ctx.Err(); err != nil {
		return worldmachine.StoryProminenceSummary{}, err
	}
	if revisionID == "" {
		return worldmachine.StoryProminenceSummary{StoryDocID: docID}, nil
	}

	// Only custom horizons need metadata. Scores always come from WM events.
	readCtx := withKindReader(ctx, "choir.texture_revision")
	rev, err := rt.store.GetLifecycleRevision(readCtx, ownerID, computerID, revisionID)
	if errors.Is(err, store.ErrNotFound) {
		rev, err = rt.store.GetRevision(readCtx, revisionID, ownerID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return worldmachine.StoryProminenceSummary{}, err
	}
	var meta struct {
		Horizons []types.ProminenceForecastSpec `json:"prominence_horizons"`
	}
	var horizons []int
	if rev.DocID == docID && json.Unmarshal(rev.Metadata, &meta) == nil {
		for _, spec := range meta.Horizons {
			horizons = append(horizons, spec.HorizonHours)
		}
	}
	return rt.store.WorldMachine(ownerID, computerID).StoryRevisionProminenceScoreCold(wmKernelContext(ctx), docID, revisionID, horizons, now)
}
