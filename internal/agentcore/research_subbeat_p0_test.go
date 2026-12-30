package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func advanceSubbeatCursor(t *testing.T, rt *Runtime, owner, computer, deskID string, expected, seq int64, cmdID string) {
	t.Helper()
	curReq := types.CommitInboxRecordsRequest{
		OwnerID:    owner,
		ComputerID: computer,
		CommandID:  cmdID,
		Cursor:     &types.InboxCursorAdvance{ReaderAgentID: deskID, Inbox: deskID, ExpectedSeq: expected, Seq: seq},
	}
	digest, err := store.ComputeCommitInboxRecordsDigest(curReq)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	curReq.CommandDigest = digest
	if _, err := rt.store.CommitInboxRecords(context.Background(), curReq); err != nil {
		t.Fatalf("advance cursor: %v", err)
	}
}

func TestAssignSubbeatResearchReclaimsOrphanedOpenRoundOnlyWhenIdleAndRead(t *testing.T) {
	rt, owner, computer := eventRuntime(t, nil)
	ctx := context.Background()
	deskID := deskmanifest.ResearchSubbeatInbox("news")
	var dispatches []string
	rt.SetDispatchActor(func(_ context.Context, _, _, to, kind, content, _, _ string) error {
		if to == deskID && kind == "inbox_record" {
			dispatches = append(dispatches, content)
		}
		return nil
	})

	// Round 1 opens; inbox has unread record (head=1, cursor=0).
	r1, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-orphan-1",
		Subbeat:      "news",
		Question:     "Investigate event one",
		CaptureIDs:   []string{"cap-1"},
	})
	if err != nil {
		t.Fatalf("first assignment: %v", err)
	}
	if r1.Round != 1 {
		t.Fatalf("round = %d, want 1", r1.Round)
	}

	// While unread (head=1 > cursor=0), a second assignment must STILL be refused
	// and nudge with round+head so future rounds produce distinct wake IDs.
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-orphan-2",
		Subbeat:      "news",
		Question:     "Investigate event two",
		CaptureIDs:   []string{"cap-2"},
	}); !errors.Is(err, ErrSubbeatResearchAssignmentOpen) {
		t.Fatalf("expected ErrSubbeatResearchAssignmentOpen while unread, got %v", err)
	}
	if len(dispatches) == 0 {
		t.Fatal("expected re_wake dispatch while unread")
	}
	var wake1 map[string]any
	if err := json.Unmarshal([]byte(dispatches[len(dispatches)-1]), &wake1); err != nil {
		t.Fatalf("decode re_wake payload: %v", err)
	}
	if wake1["round"] != float64(1) || wake1["head"] != float64(1) {
		t.Fatalf("re_wake payload = %+v, want round=1 head=1", wake1)
	}

	// Advance reader cursor to head=1 with NO active run.
	advanceSubbeatCursor(t, rt, owner, computer, deskID, 0, 1, "test-advance-news-cursor-1")

	// Deterministic closure digest: calling ComputeCommitInboxRecordsDigest twice
	// with empty committedAt yields identical digests (no ErrLifecycleCommandConflict on retry).
	hostInbox := deskmanifest.ResearchSubbeatHostInbox("news")
	conv := types.InboxConversationID(hostInbox, deskID)
	c1 := types.NewRoundClosureRecord(hostInbox, deskID, 1, "orphaned_round_reclaimed", "")
	c1.ComputerID = computer
	req1 := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "subbeat-orphan-closure:" + conv + ":1", Records: []types.CommitmentRecord{c1}}
	d1, err := store.ComputeCommitInboxRecordsDigest(req1)
	if err != nil {
		t.Fatalf("digest 1: %v", err)
	}
	d2, err := store.ComputeCommitInboxRecordsDigest(req1)
	if err != nil || d1 != d2 {
		t.Fatalf("non-deterministic closure digest: %q vs %q (%v)", d1, d2, err)
	}

	// Now AssignSubbeatResearch must reclaim the orphaned round 1 and open round 2.
	r2, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-orphan-2",
		Subbeat:      "news",
		Question:     "Investigate event two",
		CaptureIDs:   []string{"cap-2"},
	})
	if err != nil {
		t.Fatalf("second assignment after orphaned round: %v", err)
	}
	if r2.Round != 2 {
		t.Fatalf("round = %d, want 2", r2.Round)
	}

	// Round 2 unread nudge must carry round=2, head=2 (distinct from round 1).
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-orphan-3",
		Subbeat:      "news",
		Question:     "Investigate event three",
		CaptureIDs:   []string{"cap-3"},
	}); !errors.Is(err, ErrSubbeatResearchAssignmentOpen) {
		t.Fatalf("expected ErrSubbeatResearchAssignmentOpen on round 2 unread, got %v", err)
	}
	var wake2 map[string]any
	if err := json.Unmarshal([]byte(dispatches[len(dispatches)-1]), &wake2); err != nil {
		t.Fatalf("decode round 2 re_wake payload: %v", err)
	}
	if wake2["round"] != float64(2) || wake2["head"] != float64(2) {
		t.Fatalf("round 2 re_wake payload = %+v, want round=2 head=2", wake2)
	}
}

func TestAssignSubbeatResearchPreservesBlockedAndRestartParkedRuns(t *testing.T) {
	rt, owner, computer := eventRuntime(t, nil)
	ctx := context.Background()
	deskID := deskmanifest.ResearchSubbeatInbox("science")

	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-keep-1",
		Subbeat:      "science",
		Question:     "Investigate science event",
		CaptureIDs:   []string{"cap-1"},
	}); err != nil {
		t.Fatalf("assign round 1: %v", err)
	}
	advanceSubbeatCursor(t, rt, owner, computer, deskID, 0, 1, "test-advance-science-cursor-1")

	now := time.Now().UTC()
	blockedRun := types.RunRecord{
		RunID:      "run-science-blocked",
		OwnerID:    owner,
		ComputerID: computer,
		AgentID:    deskID,
		State:      types.RunBlocked,
		CreatedAt:  now,
		UpdatedAt:  now,
		Metadata:   map[string]any{"profile": "research"},
	}
	if err := rt.store.CreateRun(ctx, blockedRun); err != nil {
		t.Fatalf("CreateRun blocked: %v", err)
	}

	// 1. RunBlocked must keep round 1 open (not reclaimed).
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-keep-2",
		Subbeat:      "science",
		Question:     "Should wait for blocked run",
		CaptureIDs:   []string{"cap-2"},
	}); !errors.Is(err, ErrSubbeatResearchAssignmentOpen) {
		t.Fatalf("expected RunBlocked to preserve open round, got %v", err)
	}

	// 2. RunPassivated with passivated_reason="runtime_restarted" and NO mailbox
	// reader bound must fail closed and keep round 1 open.
	parkedRun := blockedRun
	parkedRun.State = types.RunPassivated
	parkedRun.UpdatedAt = now.Add(time.Second)
	parkedRun.Metadata = map[string]any{"profile": "research", "passivated_reason": "runtime_restarted"}
	if err := rt.store.UpdateRun(ctx, parkedRun); err != nil {
		t.Fatalf("UpdateRun parked: %v", err)
	}
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-keep-2",
		Subbeat:      "science",
		Question:     "Should wait without mailbox inspector",
		CaptureIDs:   []string{"cap-2"},
	}); !errors.Is(err, ErrSubbeatResearchAssignmentOpen) {
		t.Fatalf("expected runtime_restarted without mailbox inspector to preserve open round, got %v", err)
	}

	// 3. With mailbox inspector wired and reporting pending=true, must STILL preserve open round.
	rt.SetActorMailboxPendingReader(func(context.Context, string, string, string) (bool, error) {
		return true, nil
	})
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-keep-2",
		Subbeat:      "science",
		Question:     "Should wait while initial_dispatch is pending",
		CaptureIDs:   []string{"cap-2"},
	}); !errors.Is(err, ErrSubbeatResearchAssignmentOpen) {
		t.Fatalf("expected pending mailbox wake to preserve open round, got %v", err)
	}

	// 4. Once mailbox inspector confirms zero unprocessed wakes (initial_dispatch already consumed),
	// the orphaned round is safely reclaimed and round 2 opens.
	rt.SetActorMailboxPendingReader(func(context.Context, string, string, string) (bool, error) {
		return false, nil
	})
	r2, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-keep-2",
		Subbeat:      "science",
		Question:     "Reclaim once no pending wake exists",
		CaptureIDs:   []string{"cap-2"},
	})
	if err != nil {
		t.Fatalf("expected reclaim once mailbox empty, got %v", err)
	}
	if r2.Round != 2 {
		t.Fatalf("round = %d, want 2", r2.Round)
	}
}

func TestRecordBriefThreadsUsesSubbeatEvidenceInsteadOfBoilerplateObjective(t *testing.T) {
	rec := types.CommitmentRecord{
		Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{
			Subtype:   types.CommitmentDirectiveCast,
			Objective: "Investigate this corroborated event against prior reporting, existing stories, and independent sources; recommend new, existing, or hold with updated pastcast, nowcast, and forecast.",
		},
		Cast: &types.CommitmentCast{
			ResearchSubbeat: &types.ResearchSubbeatAssignment{
				AssignmentID: "asgn-ev-1",
				Subbeat:      "economy",
				Question:     "Investigate this corroborated event against prior reporting...",
				Questions:    []string{"Does the central bank rate cut apply immediately?"},
			},
			EvidencePacket: &types.EvidencePacket{
				Headline: "Central Bank Cuts Benchmark Rate by 50 Basis Points",
				Captures: []types.EvidenceCapture{
					{CaptureID: "cap-0", Title: "Central Bank Cuts Benchmark Rate by 50 Basis Points"},
					{CaptureID: "cap-1", Title: "Central Bank Announces 50 bps Cut"},
					{CaptureID: "cap-2", Title: "Markets Rally After Rate Decision"},
					{CaptureID: "cap-3", Title: "Third Capture Title Beyond Cap"},
				},
			},
		},
	}
	threads := recordBriefThreads(rec)
	if len(threads) != 4 {
		t.Fatalf("expected headline + question + 2 unique capture titles, got %d: %+v", len(threads), threads)
	}
	if threads[0].Text != "Central Bank Cuts Benchmark Rate by 50 Basis Points" {
		t.Fatalf("first thread = %q, want headline", threads[0].Text)
	}
	if threads[2].Text != "Central Bank Announces 50 bps Cut" || threads[3].Text != "Markets Rally After Rate Decision" {
		t.Fatalf("expected duplicate capture title skipped before cap, got %+v", threads)
	}
	for _, th := range threads {
		if strings.Contains(th.Text, "Investigate this corroborated event") {
			t.Fatalf("boilerplate objective leaked into corpus brief thread: %q", th.Text)
		}
	}
}
