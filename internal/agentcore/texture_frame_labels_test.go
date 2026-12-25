package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/disclosure"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func persistFrameRun(tb testing.TB, s *store.Store, rec *types.RunRecord) {
	tb.Helper()
	stored := *rec
	// A legacy run record needs no lifecycle activation; the label persist
	// reads and writes the run by owner and run id.
	stored.TrajectoryID = ""
	stored.State = types.RunRunning
	now := time.Now().UTC()
	stored.CreatedAt, stored.UpdatedAt = now, now
	if err := s.CreateRun(context.Background(), stored); err != nil {
		tb.Fatalf("persist run record: %v", err)
	}
}

func storedLabelsOf(tb testing.TB, s *store.Store, rec *types.RunRecord) types.LabelSet {
	tb.Helper()
	set, err := s.RunLabels(context.Background(), rec.OwnerID, rec.ComputerID, rec.RunID)
	if err != nil {
		tb.Fatalf("stored run labels: %v", err)
	}
	return set
}

func frameMessageForTest(tb testing.TB, text string) json.RawMessage {
	tb.Helper()
	raw, err := json.Marshal(map[string]any{
		"role":    "user",
		"content": []any{map[string]string{"type": "text", "text": text}},
	})
	if err != nil {
		tb.Fatalf("marshal frame message: %v", err)
	}
	return raw
}

func frameDocID(rec *types.RunRecord) string {
	return metadataStringValue(rec.Metadata, "doc_id")
}

// Failure list for the frame label skip:
//   - A1 a frame was shown and its labels tainted the in-memory accumulator;
//     a restart clears the accumulator, and the next unchanged turn must keep
//     the run's owner_private label in memory or in the stored run record so
//     gateDisclosure at a publish sink gives the same decision as before.
//   - A2 a frame shown by the old build left a mark in run memory but never
//     persisted its labels; after a restart the first unchanged turn must
//     fold and persist them again once per process.
//   - A3 the capture-trust spot-check requirements registered when a frame was
//     shown are re-registered in the same once-per-process path after a
//     restart.
func TestTextureFrameShownLabelsSurviveRestart(t *testing.T) {
	defer disclosure.SetModeForTest(disclosure.ModeEnforce)()
	privateAtom := types.OwnerPrivateLabel("diary")
	rt, rec, _ := textureFrameFixtureWith(t, 0, []string{privateAtom, types.LabelWorldUntrusted})
	persistFrameRun(t, rt.store, rec)
	ctx := context.Background()
	rt.dropRunLabels(rec.RunID)

	turns, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(turns) != 1 {
		t.Fatalf("first frame = %d turns, %v; want 1", len(turns), err)
	}
	if _, err := rt.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: rec.RunID, OwnerID: rec.OwnerID, Kind: types.RunMemoryEntryMessage,
		Role: types.RunMemoryRoleRuntimeInjection, Message: turns[0],
	}); err != nil {
		t.Fatalf("persist frame: %v", err)
	}
	if got := rt.runLabelSet(rec.RunID); !got.Has(privateAtom) {
		t.Fatalf("shown frame did not taint the run: %v", got)
	}
	errBefore := rt.GateDisclosure(ctx, *rec, disclosure.SinkPublication, frameDocID(rec), "publish a revision")
	if errBefore == nil {
		t.Fatal("an owner_private frame label was allowed to publish before restart")
	}
	covBefore := rt.CaptureSpotCheckCoverage(rec.RunID)
	if len(covBefore.RequiredSpotIDs) == 0 {
		t.Fatal("shown frame registered no capture-trust spot checks")
	}

	// A restart drops the process-local accumulator, capture-read state and
	// per-process label check.
	rt.dropRunLabels(rec.RunID)
	if got := rt.runLabelSet(rec.RunID); len(got) != 0 {
		t.Fatalf("accumulator not cleared for restart: %v", got)
	}

	again, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(again) != 0 {
		t.Fatalf("unchanged frame after restart = %d turns, %v; want 0", len(again), err)
	}
	// The label survives the restart in the run record, and the unchanged
	// turn folds it back into the accumulator.
	if stored := storedLabelsOf(t, rt.store, rec); !stored.Has(privateAtom) {
		t.Fatalf("shown frame's label was not persisted on the run record: %v", stored)
	}
	if got := rt.runLabelSet(rec.RunID); !got.Has(privateAtom) {
		t.Fatalf("next unchanged turn after restart did not fold the frame label: %v", got)
	}
	covAfter := rt.CaptureSpotCheckCoverage(rec.RunID)
	if len(covAfter.RequiredSpotIDs) == 0 || !sameStrings(covAfter.RequiredSpotIDs, covBefore.RequiredSpotIDs) {
		t.Fatalf("spot-check requirements not re-registered after restart: before=%v after=%v", covBefore.RequiredSpotIDs, covAfter.RequiredSpotIDs)
	}
	errAfter := rt.GateDisclosure(ctx, *rec, disclosure.SinkPublication, frameDocID(rec), "publish a revision")
	if errAfter == nil {
		t.Fatal("after restart the owner_private frame label was lost: publication was allowed")
	}
	if errAfter.Error() != errBefore.Error() {
		t.Fatalf("publish decision changed across restart:\nbefore=%v\nafter=%v", errBefore, errAfter)
	}
}

func TestTextureFrameOldBuildMarkBackfillsLabelsOnce(t *testing.T) {
	defer disclosure.SetModeForTest(disclosure.ModeEnforce)()
	privateAtom := types.OwnerPrivateLabel("diary")
	rt, rec, _ := textureFrameFixtureWith(t, 0, []string{privateAtom, types.LabelWorldUntrusted})
	persistFrameRun(t, rt.store, rec)
	ctx := context.Background()
	rt.dropRunLabels(rec.RunID)

	frame, err := rt.currentTextureFrame(ctx, rec)
	if err != nil {
		t.Fatalf("current frame: %v", err)
	}
	// Simulate a frame shown by the old build: the frame turn is in run
	// memory (the mark), its labels were never persisted, and the process
	// restarted before this build ran.
	rt.dropRunLabels(rec.RunID)
	if _, err := rt.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: rec.RunID, OwnerID: rec.OwnerID, Kind: types.RunMemoryEntryMessage,
		Role: types.RunMemoryRoleRuntimeInjection, Message: frameMessageForTest(t, frame.Render()),
	}); err != nil {
		t.Fatalf("persist old frame mark: %v", err)
	}
	if stored := storedLabelsOf(t, rt.store, rec); len(stored) != 0 {
		t.Fatalf("old-build fixture already has stored labels: %v", stored)
	}
	if got := rt.runLabelSet(rec.RunID); len(got) != 0 {
		t.Fatalf("old-build fixture already has in-memory labels: %v", got)
	}

	turns, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(turns) != 0 {
		t.Fatalf("unchanged old mark = %d turns, %v; want 0", len(turns), err)
	}
	if stored := storedLabelsOf(t, rt.store, rec); !stored.Has(privateAtom) {
		t.Fatalf("an old-build mark after restart was skipped without folding its labels: stored=%v", stored)
	}
	if got := rt.runLabelSet(rec.RunID); !got.Has(privateAtom) {
		t.Fatalf("old-build mark after restart did not fold its labels into memory: %v", got)
	}
	if cov := rt.CaptureSpotCheckCoverage(rec.RunID); len(cov.RequiredSpotIDs) == 0 {
		t.Fatal("old-build mark after restart did not re-register the capture-trust spot checks")
	}
	if err := rt.GateDisclosure(ctx, *rec, disclosure.SinkPublication, frameDocID(rec), "publish a revision"); err == nil {
		t.Fatal("old-build mark after restart left the owner_private label unpersisted: publication was allowed")
	}
}

// A4: a label flush failure must return no frame and write no frame mark, so
// the turn runs without a shown frame and the next attempt retries.
func TestTextureFrameFlushFailureInjectsNoFrameOrMark(t *testing.T) {
	privateAtom := types.OwnerPrivateLabel("diary")
	rt, rec, _ := textureFrameFixtureWith(t, 0, []string{privateAtom, types.LabelWorldUntrusted})
	persistFrameRun(t, rt.store, rec)
	ctx := context.Background()
	rt.dropRunLabels(rec.RunID)

	flushErr := errors.New("label store down")
	restore := runLabelsPersist
	runLabelsPersist = func(context.Context, *store.Store, string, string, string, types.LabelSet) (types.LabelSet, error) {
		return nil, flushErr
	}
	t.Cleanup(func() { runLabelsPersist = restore })

	turns, err := rt.textureFrameInjector(rec)(false)
	if !errors.Is(err, flushErr) {
		t.Fatalf("inject with failing flush = %v, want %v", err, flushErr)
	}
	if len(turns) != 0 {
		t.Fatalf("inject with failing flush returned %d turns; want no frame", len(turns))
	}
	entries, err := rt.store.ListRunMemoryEntries(ctx, rec.OwnerID, rec.RunID)
	if err != nil {
		t.Fatalf("list run memory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("inject with failing flush wrote %d run-memory entries; want no frame mark", len(entries))
	}
	if stored := storedLabelsOf(t, rt.store, rec); len(stored) != 0 {
		t.Fatalf("stored labels after failing flush = %v; want none", stored)
	}

	runLabelsPersist = restore
	turns, err = rt.textureFrameInjector(rec)(false)
	if err != nil || len(turns) != 1 {
		t.Fatalf("retry after flush recovery = %d turns, %v; want 1", len(turns), err)
	}
	if stored := storedLabelsOf(t, rt.store, rec); !stored.Has(privateAtom) {
		t.Fatalf("retry did not persist the frame labels: %v", stored)
	}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
