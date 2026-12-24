package textureowner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The real Texture commit path settles an open Research Cast from the
// committed revision's citations and the stored Report packet. Failure mode:
// a Texture commit citing a source its Research Report brought leaves the
// Cast pending instead of recording the external used outcome.
func commitExternalTestReport(t *testing.T, s *store.Store, owner, computer, doc, reportID, rawPacket string) int64 {
	t.Helper()
	texture, research := deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: reportID, Kind: types.CommitmentKindReport,
		Inbox: texture, SenderInbox: research, Addressee: texture,
		ConversationID: types.InboxConversationID(texture, research),
		Report:         &types.CommitmentReport{Summary: "found"},
		Prediction:     types.CommitmentPrediction{Hypothesis: rawPacket},
		EmitterKind:    types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: research, CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "ext-owner-report:" + reportID, Records: []types.CommitmentRecord{rec}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	receipt, err := s.CommitInboxRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("commit Report %s: %v", reportID, err)
	}
	seq := receipt.Records[0].InboxSeq
	textureInbox := texture
	cursor, err := s.ReaderCursor(context.Background(), owner, computer, textureInbox, textureInbox)
	if err != nil {
		t.Fatal(err)
	}
	req = types.CommitInboxRecordsRequest{
		OwnerID: owner, ComputerID: computer, CommandID: fmt.Sprintf("ext-owner-read:%s:%d", doc, seq),
		Cursor: &types.InboxCursorAdvance{ReaderAgentID: textureInbox, Inbox: textureInbox, ExpectedSeq: cursor, Seq: seq},
	}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	if _, err := s.CommitInboxRecords(context.Background(), req); err != nil {
		t.Fatalf("advance Texture cursor: %v", err)
	}
	return seq
}

func commitExternalTestLearning(t *testing.T, s *store.Store, owner, computer string, rec types.LearningRecord) {
	t.Helper()
	rec.Version = types.LearningVersion
	recordID := "learning:" + rec.DecisionID + ":" + rec.Stroke
	body := rec
	now := time.Now().UTC().Format(time.RFC3339Nano)
	record := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: recordID, Kind: types.CommitmentKindReport,
		Discrepancy: types.DiscrepancyUnresolved, EmitterKind: types.CommitmentEmitterSystem,
		ComputerID: computer, Inbox: "learning:" + owner, SenderInbox: "system:capture_router", Addressee: "learning:" + owner,
		SubjectRefs: map[string]string{"decision_id": rec.DecisionID, "stroke": rec.Stroke, "subject_ref": rec.SubjectRef},
		Provenance:  types.CommitmentProvenance{AgentID: "system:capture_router", Origin: types.OriginSystem, CommittedAt: now},
		Learning:    &body,
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: recordID, Records: []types.CommitmentRecord{record}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	if _, err := s.CommitInboxRecords(context.Background(), req); err != nil {
		t.Fatalf("commit learning record %s: %v", recordID, err)
	}
}

func TestTextureCommitSettlesResearchExternalUse(t *testing.T) {
	_, h, s, _ := storySetup(t)
	rec := openStoryForTexture(t, h, s, "ext-use", "")
	owner, computer, doc := rec.OwnerID, rec.ComputerID, rec.ChannelID
	packet, _ := json.Marshal(types.SourcePacket{
		SchemaVersion: types.CoagentSourcePacketSchemaV1, Kind: "update_coagent", Summary: "found",
		Claims: []types.CoagentPacketClaim{{Text: "The court ruled."}},
		Sources: []types.CoagentPacketSource{{
			SourceID: "s1", Kind: "web_url",
			Target: types.CoagentPacketSourceTarget{URI: "https://example.org/court", CaptureID: "cap-court"},
		}},
	})
	reportID := "research-report-external-use"
	commitExternalTestReport(t, s, owner, computer, doc, reportID, string(packet))
	castID := "texture-cell:cast:ext-use"
	forecastID := "research-gap:" + doc + ":" + castID
	parentID := "learning:" + forecastID + ":forecast"
	commitExternalTestLearning(t, s, owner, computer, types.LearningRecord{
		DecisionID: forecastID, Stroke: types.LearningStrokeForecast,
		Desk: deskmanifest.DocumentCustodianName(), SubjectRef: "story:" + doc, Action: "cast_research",
		Forecast: &types.LearningForecast{Action: "cast_research", Probability: 0.5, ExpectedQualityGain: 0.5},
	})
	commitExternalTestLearning(t, s, owner, computer, types.LearningRecord{
		DecisionID: "research-outcome:" + doc + ":" + reportID, ParentID: parentID,
		Stroke: types.LearningStrokeOutcome, Desk: deskmanifest.ResearcherName(),
		SubjectRef: "story:" + doc, Action: "cast_research",
		Outcome: &types.LearningOutcome{Verdict: "supported", Success: true, NewClaims: 1, NewOrigins: 1, StoryDoc: doc, Summary: "research report"},
	})
	commitExternalTestLearning(t, s, owner, computer, types.LearningRecord{
		DecisionID: "research-external-pending:" + doc + ":" + castID, ParentID: parentID,
		Stroke: types.LearningStrokeOutcome, Desk: deskmanifest.DocumentCustodianName(),
		SubjectRef: "story:" + doc, Action: "cast_research",
		Outcome: &types.LearningOutcome{Verdict: "pending", StoryDoc: doc, Summary: "waiting"},
	})

	storyWrite(t, h, s, &rec, "write-ext-use", "The court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}.")

	recs, err := h.Core.LearningRecords(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, lr := range recs {
		if lr.DecisionID == "research-external-used:"+doc+":"+castID && lr.Outcome != nil && lr.Outcome.Verdict == "used" {
			found = true
			if lr.ParentID != parentID || lr.Desk != deskmanifest.DocumentCustodianName() {
				t.Fatalf("external record = %+v", lr)
			}
		}
	}
	if !found {
		var ids []string
		for _, lr := range recs {
			if strings.Contains(lr.DecisionID, "external") {
				ids = append(ids, lr.DecisionID)
			}
		}
		t.Fatalf("Texture commit did not settle the Research Cast used; external records: %v", ids)
	}
}
