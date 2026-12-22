package textureowner

import (
	"context"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The Texture wake paths read one trajectory's runs through the trajectory
// index (og_meta_trajectory_id), never ListLifecycleRunsByChannel's whole
// choir.run scan behind ReadObjectSnapshotFiltered's single snapshot slot.
// Failure modes:
//  1. any of the four wake callers calls ReadObjectSnapshotFiltered (and so
//     takes snapshotSem), stalling every other Texture wake;
//  2. textureTurnInterruptedByRestart iterates the trajectory list oldest
//     first, so an older runtime_restarted run hides the newest run;
//  3. a run on another channel that shares the trajectory is mistaken for the
//     document's run.
func TestTextureWakeRunReadsStayOffSnapshotScanAndKeepNewestFirst(t *testing.T) {
	core, handler := testAPISetup(t)
	core.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error {
		return nil
	})
	s := core.Store()
	ctx := context.Background()
	start := startObservationLifecycle(t, s, func(req *types.StartLifecycleRequest) {
		req.InitialWork.AssignedAgentID = req.Agent.AgentID
	})
	doc, err := s.GetLifecycleDocument(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID)
	if err != nil {
		t.Fatalf("load observation document: %v", err)
	}
	agentID := start.Agent.AgentID
	base := time.Now().UTC().Add(-time.Minute)

	seedRun := func(runID string, channelID string, state types.RunState, errText string, createdAt time.Time, metadata map[string]any) {
		t.Helper()
		run := types.RunRecord{
			RunID: runID, OwnerID: doc.OwnerID, ComputerID: doc.ComputerID,
			AgentID: agentID, AgentProfile: "texture", AgentRole: "texture",
			ChannelID: channelID, TrajectoryID: doc.TrajectoryID, State: state, Error: errText,
			CreatedAt: createdAt, UpdatedAt: createdAt, Metadata: metadata,
		}
		req := types.ReplaceLifecycleActivationRequest{
			OwnerID: doc.OwnerID, ComputerID: doc.ComputerID, CommandID: "seed-run:" + runID,
			TrajectoryID: doc.TrajectoryID, AgentID: agentID, Run: run,
		}
		req.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(req)
		if _, err := s.ReplaceLifecycleActivation(ctx, req); err != nil {
			t.Fatalf("seed run %s: %v", runID, err)
		}
	}
	revisionMeta := func() map[string]any {
		return map[string]any{
			"type":                    textureAgentRevisionTaskType,
			"doc_id":                  doc.DocID,
			"current_revision_id":     doc.CurrentRevisionID,
			"lifecycle_work_item_id":  start.InitialWork.WorkItemID,
			"lifecycle_trajectory_id": doc.TrajectoryID,
		}
	}
	runtimeRestarted := func() map[string]any {
		meta := revisionMeta()
		meta["passivated_reason"] = "runtime_restarted"
		return meta
	}

	// The older run was interrupted by a restart; the newer run was not. The
	// newest matching run decides, so the document is not reported interrupted.
	seedRun("run-old-restarted", doc.DocID, types.RunPassivated, "", base, runtimeRestarted())
	seedRun("run-newer-running", doc.DocID, types.RunRunning, "", base.Add(time.Second), revisionMeta())
	// A newest run on another channel sharing the trajectory is not this
	// document's Texture run and must not hide it.
	otherChannel := revisionMeta()
	otherChannel["passivated_reason"] = "runtime_restarted"
	seedRun("run-other-channel", "other-document", types.RunPassivated, "", base.Add(2*time.Second), otherChannel)

	callsBefore := objectgraph.ReadObjectSnapshotFilteredCalls()

	if got := handler.textureTurnInterruptedByRestart(ctx, doc); got != "" {
		t.Fatalf("interrupted by restart = %q; want empty (newer running run is not interrupted)", got)
	}

	// Newest passivated-by-restart run is reported when it is the newest run.
	seedRun("run-newest-restarted", doc.DocID, types.RunPassivated, "", base.Add(3*time.Second), runtimeRestarted())
	if got := handler.textureTurnInterruptedByRestart(ctx, doc); got != "run-newest-restarted" {
		t.Fatalf("interrupted by restart = %q; want run-newest-restarted", got)
	}

	occurrence := agentcore.TextureActorOccurrence{
		OwnerID: doc.OwnerID, ComputerID: doc.ComputerID, TrajectoryID: doc.TrajectoryID,
		DocumentID: doc.DocID, TargetAgentID: agentID, ResolvedTargetWorkItemID: start.InitialWork.WorkItemID,
	}
	if err := handler.validateOccurrenceReconciliationCandidates(ctx, doc, agentID, start.InitialWork.WorkItemID, occurrence); err != nil {
		t.Fatalf("validate occurrence reconciliation candidates: %v", err)
	}
	if rec, reacted, err := handler.reactivatePassivatedTextureRun(ctx, doc, agentID, 0, true, false); err != nil || rec != nil || reacted {
		t.Fatalf("reactivate passivated run = %+v, %v, %v; want none", rec, reacted, err)
	}
	if wakeRun, err := handler.reconcileAgentWakeLockedFor(ctx, doc, agentID, nil); err != nil {
		t.Fatalf("reconcile agent wake: %v", err)
	} else if wakeRun != nil && wakeRun.RunID == "" {
		t.Fatalf("reconcile agent wake returned an empty run id: %+v", wakeRun)
	}
	if calls := objectgraph.ReadObjectSnapshotFilteredCalls() - callsBefore; calls != 0 {
		t.Fatalf("Texture wake callers entered ReadObjectSnapshotFiltered %d times; want 0", calls)
	}
}

// A scope with no runs still consults the trajectory index rather than the
// full-kind channel scan, and an empty trajectory returns without a scan.
func TestTexturePassivatedRunReaderWithNoTrajectorySkipsScan(t *testing.T) {
	_, handler := testAPISetup(t)
	ctx := context.Background()
	doc := types.Document{
		DocID: "doc-no-trajectory", OwnerID: "owner-no-trajectory", ComputerID: "autoputer-test",
		Title: "Unbound", CurrentRevisionID: "rev-unbound",
	}
	callsBefore := objectgraph.ReadObjectSnapshotFilteredCalls()
	if rec, reacted, err := handler.reactivatePassivatedTextureRun(ctx, doc, currentTextureAgentID(doc.DocID), 0, true, false); err != nil || rec != nil || reacted {
		t.Fatalf("reactivate with empty trajectory = %+v, %v, %v; want none", rec, reacted, err)
	}
	if got := handler.textureTurnInterruptedByRestart(ctx, doc); got != "" {
		t.Fatalf("interrupted with empty trajectory = %q; want empty", got)
	}
	if err := handler.validateOccurrenceReconciliationCandidates(ctx, doc, currentTextureAgentID(doc.DocID), "", agentcore.TextureActorOccurrence{
		OwnerID: doc.OwnerID, ComputerID: doc.ComputerID, DocumentID: doc.DocID, TargetAgentID: currentTextureAgentID(doc.DocID),
	}); err != nil {
		t.Fatalf("validate candidates with empty trajectory: %v", err)
	}
	if calls := objectgraph.ReadObjectSnapshotFilteredCalls() - callsBefore; calls != 0 {
		t.Fatalf("empty-trajectory reads entered ReadObjectSnapshotFiltered %d times; want 0", calls)
	}
}
