package agentcore

import (
	"context"
	"strings"
	"testing"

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

func TestAssignSubbeatResearchConcurrentAndReverse(t *testing.T) {
	rt, o, c := eventRuntime(t, nil)
	ctx := t.Context()
	d := deskmanifest.ResearchSubbeatInbox("news")
	results := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		go func() {
			_, err := rt.AssignSubbeatResearch(ctx, o, c, types.ResearchSubbeatAssignment{AssignmentID: id, Subbeat: "news", Question: "verify " + id, CaptureIDs: []string{"d1"}})
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	rows, err := rt.store.ListInboxRecords(ctx, o, c, d, 0, 0)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	advanceSubbeatCursor(t, rt, o, c, d, 0, 2, "read")
	for i := 1; i >= 0; i-- {
		a := rows[i].Cast.ResearchSubbeat
		commitSubbeatFinalReportForTest(t, rt, o, c, "news", a.AssignmentID, types.ResearchSubbeatRecommendation{AssignmentID: a.AssignmentID, Subbeat: "news", Action: types.ResearchSubbeatActionHold, Reason: "Hold."})
		page, err := rt.loadCellRecords(ctx, o, c, d, "next")
		if err != nil || len(page.view) != i || i == 1 && page.view[0].RecordID != rows[0].RecordID {
			t.Fatal(page.view, err)
		}
		if problems, err := rt.store.VerifyInboxHeads(ctx, o, c); err != nil || len(problems) != 0 {
			t.Fatal(problems, err)
		}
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
