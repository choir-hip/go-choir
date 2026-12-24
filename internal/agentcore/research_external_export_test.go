package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// CommitResearchReportThroughReducerForTest drives a Research Report through
// the real records-route reducer for an end-to-end test in agentcore_test. The
// Report record and the self-score record are both written by production code.
func CommitResearchReportThroughReducerForTest(t *testing.T, rt *Runtime, ownerID, computerID, doc, castID, rawPacket string, final bool) string {
	t.Helper()
	return CommitResearchReportThroughReducerNamedForTest(t, rt, ownerID, computerID, doc, castID, "report", rawPacket, final)
}

// CommitResearchReportThroughReducerNamedForTest is the same with a report key
// so one Cast can commit an interim and a final Report.
func CommitResearchReportThroughReducerNamedForTest(t *testing.T, rt *Runtime, ownerID, computerID, doc, castID, key, rawPacket string, final bool) string {
	t.Helper()
	if final {
		var body map[string]any
		if err := json.Unmarshal([]byte(rawPacket), &body); err != nil {
			t.Fatalf("decode research report packet: %v", err)
		}
		body["work_disposition"] = string(types.WorkItemCompleted)
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode final research report packet: %v", err)
		}
		rawPacket = string(raw)
	}
	researchInbox := deskmanifest.ResearchInbox(doc)
	textureInbox := deskmanifest.DocumentInbox(doc)
	if final {
		// A final Report requires the Cast to have been read by the research
		// desk; the real frame advances this cursor. The test helper commits the
		// same cursor advance directly.
		readCtx := context.Background()
		if head, err := rt.store.InboxHead(readCtx, ownerID, computerID, researchInbox); err == nil && head > 0 {
			if cursor, err := rt.store.ReaderCursor(readCtx, ownerID, computerID, researchInbox, researchInbox); err == nil && head > cursor {
				req := types.CommitInboxRecordsRequest{
					OwnerID: ownerID, ComputerID: computerID, CommandID: "test-read-cast:" + doc + ":" + castID + ":" + key,
					Cursor: &types.InboxCursorAdvance{ReaderAgentID: researchInbox, Inbox: researchInbox, ExpectedSeq: cursor, Seq: head},
				}
				if d, derr := store.ComputeCommitInboxRecordsDigest(req); derr == nil {
					req.CommandDigest = d
					if _, cerr := rt.store.CommitInboxRecords(readCtx, req); cerr != nil {
						t.Fatalf("advance research cursor: %v", cerr)
					}
				}
			}
		}
	}
	run := types.RunRecord{
		RunID: "run-research-e2e-" + castID + "-" + key, OwnerID: ownerID, ComputerID: computerID,
		AgentID: researchInbox, AgentProfile: agentprofile.Research, AgentRole: agentprofile.Research,
		ChannelID: doc, State: types.RunRunning,
		Metadata: map[string]any{runMetadataResearchCastID: castID},
	}
	scope := ReductionScope{
		FromAgentID: researchInbox, DeskAgentID: researchInbox, FromRole: agentprofile.Research,
		ChannelID: doc, RunID: run.RunID, OwnerID: ownerID, ComputerID: computerID,
		CellID: "cell-research-e2e-" + castID + "-" + key, ReturnTo: textureInbox,
	}
	reduction := &rlmCallReduction{active: true, mb: rt, st: rt.store, ledger: rt.store, scope: scope, rec: &run}
	receipt := ReductionReceipt{}
	localID := "report-" + key
	if _, err := reduction.commitRecordsRoute(testReductionCtx(scope), []yaegikernel.StagedIntent{{
		LocalID: localID, Kind: yaegikernel.IntentReport, ToDesk: "texture:" + doc,
		Packet: rawPacket, Claim: "research report",
	}}, &receipt); err != nil {
		t.Fatalf("reduce research Report: %v", err)
	}
	recordID := fmt.Sprintf("%s:%s:%s", scope.CellID, yaegikernel.IntentReport, localID)
	if rec, err := rt.store.GetCommitmentRecord(testReductionCtx(scope), ownerID, computerID, recordID); err != nil || rec == nil || rec.Report == nil {
		t.Fatalf("research Report record %s not committed: %+v, %v", recordID, rec, err)
	}
	return recordID
}
