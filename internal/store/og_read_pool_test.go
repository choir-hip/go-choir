package store

import (
	"context"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list:
//   - ListLifecycleSubjects pages agent objects on s.ogStore (the
//     one-connection write pool) instead of s.ogReadStore, blocking behind a
//     write transaction;
//   - ListOpenAssignedWorkItems pages work items on the write pool;
//   - ListCoagentMailboxBacklogAll pages worker updates on the write pool.
func TestObjectGraphReadOnlyPageScansUseReadPoolWhileWriteConnectionHeld(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if s.ogReadStore == nil {
		t.Fatal("test store has no object-graph read store")
	}
	if s.ogReader() != s.ogReadStore {
		t.Fatal("ogReader() did not select the read store")
	}
	if (&Store{ogStore: s.ogStore}).ogReader() != s.ogStore {
		t.Fatal("ogReader() without a read store did not fall back to the write store")
	}

	startReq := lifecycleStartFixture()
	startReq.StartRequestDigest, _ = ComputeStartLifecycleRequestDigest(startReq)
	if _, err := s.StartLifecycle(ctx, startReq); err != nil {
		t.Fatalf("start lifecycle: %v", err)
	}

	if _, err := s.CreateTrajectoryIfAbsent(ctx, types.TrajectoryRecord{
		OwnerID: "user-og-reader", TrajectoryID: "traj-og-reader", Kind: types.TrajectoryKindTask,
	}); err != nil {
		t.Fatalf("create trajectory: %v", err)
	}
	work, err := s.CreateWorkItem(ctx, types.WorkItemRecord{
		OwnerID: "user-og-reader", TrajectoryID: "traj-og-reader",
		Objective: "scan on the read pool", AssignedAgentID: "engineering:reader",
	})
	if err != nil {
		t.Fatalf("create work item: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	updateID := "update-og-read-pool"
	targetAgentID := "management:user-og-reader"
	update := types.CoagentSourcePacket{
		UpdateID:      updateID,
		OwnerID:       "user-og-reader",
		AgentID:       "texture:doc-og-reader",
		TargetAgentID: targetAgentID,
		ChannelID:     "doc-og-reader",
		Role:          "texture",
		Packet:        testStoreCoagentPacket("execution_request", updateID),
		Content:       updateID,
		CreatedAt:     now,
	}
	message := types.ChannelMessage{
		ChannelID: update.ChannelID, FromAgentID: update.AgentID, ToAgentID: update.TargetAgentID,
		Role: update.Role, Content: update.Content, Timestamp: update.CreatedAt,
	}
	if _, _, err := s.DispatchWorkerUpdate(ctx, update, &message); err != nil {
		t.Fatalf("dispatch worker update: %v", err)
	}
	// Persist the mailbox cursor before holding the write pool: the backlog
	// scan reads it, and an absent cursor's first read writes one.
	if _, _, _, err := s.GetCoagentMailboxCursor(ctx, update.OwnerID, targetAgentID); err != nil {
		t.Fatalf("persist coagent mailbox cursor: %v", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin write transaction: %v", err)
	}
	defer tx.Rollback()

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	begin := time.Now()

	subjects, err := s.ListLifecycleSubjects(readCtx, startReq.ComputerID)
	if err != nil {
		t.Fatalf("ListLifecycleSubjects blocked or failed while write connection held: %v", err)
	}
	foundSubject := false
	for _, subject := range subjects {
		if subject.AgentID == startReq.Agent.AgentID && subject.ComputerID == startReq.ComputerID {
			foundSubject = true
		}
	}
	if !foundSubject {
		t.Fatalf("ListLifecycleSubjects = %+v, want agent %s", subjects, startReq.Agent.AgentID)
	}

	items, err := s.ListOpenAssignedWorkItems(readCtx, 20)
	if err != nil {
		t.Fatalf("ListOpenAssignedWorkItems blocked or failed while write connection held: %v", err)
	}
	foundWork := false
	for _, item := range items {
		if item.WorkItemID == work.WorkItemID {
			foundWork = true
		}
	}
	if !foundWork {
		t.Fatalf("ListOpenAssignedWorkItems = %+v, want work item %s", items, work.WorkItemID)
	}

	backlog, err := s.ListCoagentMailboxBacklogAll(readCtx, 10)
	if err != nil {
		t.Fatalf("ListCoagentMailboxBacklogAll blocked or failed while write connection held: %v", err)
	}
	foundUpdate := false
	for _, packet := range backlog {
		if packet.UpdateID == updateID {
			foundUpdate = true
		}
	}
	if !foundUpdate {
		t.Fatalf("ListCoagentMailboxBacklogAll = %+v, want update %s", backlog, updateID)
	}

	if elapsed := time.Since(begin); elapsed > 1500*time.Millisecond {
		t.Fatalf("object-graph page scans waited %s behind the held write connection", elapsed)
	}
}
