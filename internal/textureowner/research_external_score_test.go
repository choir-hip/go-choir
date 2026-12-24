package textureowner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The real Texture commit path schedules the external score of an open
// Research Cast from committed state, off the commit's path. Failure modes:
//   - a Texture commit citing a source its stored Research Report brought
//     leaves the Cast without its terminal external outcome;
//   - the commit wait for or fail with the background learning evaluation;
//   - replaying the same commit's evaluation appends a second outcome.

func commitExternalTestReport(t *testing.T, s *store.Store, owner, computer, doc, reportID, rawPacket string) int64 {
	t.Helper()
	texture, research := deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: reportID, Kind: types.CommitmentKindReport,
		Inbox: texture, SenderInbox: research, Addressee: texture,
		ConversationID: types.InboxConversationID(texture, research),
		Final:          true,
		Report:         &types.CommitmentReport{Summary: "found", StopReason: "answered"},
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
	return receipt.Records[0].InboxSeq
}

func commitExternalTestCast(t *testing.T, s *store.Store, owner, computer, doc, castID string) {
	t.Helper()
	texture, research := deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: castID, Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "find sources"},
		Cast:      &types.CommitmentCast{}, Inbox: research, SenderInbox: texture, Addressee: research,
		ConversationID: types.InboxConversationID(texture, research),
		EmitterKind:    types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: texture, CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "ext-owner-cast:" + castID, Records: []types.CommitmentRecord{rec}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	if _, err := s.CommitInboxRecords(context.Background(), req); err != nil {
		t.Fatalf("commit Cast %s: %v", castID, err)
	}
	if head, err := s.InboxHead(context.Background(), owner, computer, research); err == nil && head > 0 {
		if cursor, err := s.ReaderCursor(context.Background(), owner, computer, research, research); err == nil && head > cursor {
			read := types.CommitInboxRecordsRequest{
				OwnerID: owner, ComputerID: computer, CommandID: "ext-owner-read:" + castID,
				Cursor: &types.InboxCursorAdvance{ReaderAgentID: research, Inbox: research, ExpectedSeq: cursor, Seq: head},
			}
			read.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(read)
			if _, err := s.CommitInboxRecords(context.Background(), read); err != nil {
				t.Fatalf("read Cast %s: %v", castID, err)
			}
		}
	}
}

func externalOutcomesOf(t *testing.T, core interface {
	LearningRecords(context.Context, string, string) ([]types.LearningRecord, error)
}, owner, computer string) []types.LearningRecord {
	t.Helper()
	recs, err := core.LearningRecords(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	var out []types.LearningRecord
	for _, lr := range recs {
		if lr.Action == "cast_research" && lr.Stroke == types.LearningStrokeOutcome &&
			lr.Outcome != nil && lr.Desk == deskmanifest.DocumentCustodianName() &&
			strings.HasPrefix(strings.TrimSpace(lr.DecisionID), "research-external:") {
			out = append(out, lr)
		}
	}
	return out
}

func TestTextureCommitSettlesResearchExternalUse(t *testing.T) {
	core, h, s, _ := storySetup(t)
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
	castID := "texture-cell:cast:ext-use"
	commitExternalTestCast(t, s, owner, computer, doc, castID)
	commitExternalTestReport(t, s, owner, computer, doc, "research-report-external-use", string(packet))

	base := headOf(t, s, rec)
	writeTurn := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: base.RevisionID, Write: &yaegikernel.TextureWrite{
		Edits: "@all\n# Harbor\n\nThe court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}.",
		Why:   "report the court ruling",
	}})
	if _, err := h.CommitCellTextureAuthor(context.Background(), &rec, writeTurn, "write-ext-use"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// A retry of the same committed turn (same revision identity) returns its
	// replay receipt and schedules no second commit path.
	if receipt, err := h.CommitCellTextureAuthor(context.Background(), &rec, writeTurn, "write-ext-use"); err != nil || !strings.Contains(receipt, `"replay":true`) {
		t.Fatalf("replayed Write receipt = %q, %v", receipt, err)
	}
	core.WaitResearchExternalScores()

	outs := externalOutcomesOf(t, core, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" {
		var got []string
		for _, o := range outs {
			got = append(got, o.Outcome.Verdict)
		}
		t.Fatalf("Texture commit did not settle the Research Cast used; outcomes: %v", got)
	}
	if want := "research-external:" + doc + ":" + castID; outs[0].DecisionID != want {
		t.Fatalf("decision id = %q, want %q", outs[0].DecisionID, want)
	}
	if outs[0].ParentID != "learning:research-gap:"+doc+":"+castID+":forecast" {
		t.Fatalf("parent = %q", outs[0].ParentID)
	}
	// A retry of the evaluation appends no second outcome either.
	core.ScheduleResearchExternalScore(owner, computer, doc, "run-retry")
	core.WaitResearchExternalScores()
	if again := externalOutcomesOf(t, core, owner, computer); len(again) != 1 {
		t.Fatalf("retry appended outcomes: %d, want 1", len(again))
	}
}

func TestTextureCommitUnusedNeedsFourTextureRevisions(t *testing.T) {
	core, h, s, _ := storySetup(t)
	rec := openStoryForTexture(t, h, s, "ext-unused", "")
	owner, computer, doc := rec.OwnerID, rec.ComputerID, rec.ChannelID
	packet, _ := json.Marshal(types.SourcePacket{
		SchemaVersion: types.CoagentSourcePacketSchemaV1, Kind: "update_coagent", Summary: "found",
		Claims: []types.CoagentPacketClaim{{Text: "A claim."}},
		Sources: []types.CoagentPacketSource{{
			SourceID: "s1", Kind: "web_url",
			Target: types.CoagentPacketSourceTarget{URI: "https://example.org/unused", CaptureID: "cap-unused"},
		}},
	})
	castID := "texture-cell:cast:ext-unused"
	commitExternalTestCast(t, s, owner, computer, doc, castID)
	commitExternalTestReport(t, s, owner, computer, doc, "research-report-ext-unused", string(packet))
	for i := 1; i <= 3; i++ {
		storyWrite(t, h, s, &rec, "write-unused-"+string(rune('0'+i)), "The harbor reopens on day "+string(rune('0'+i))+".")
		core.WaitResearchExternalScores()
		if got := externalOutcomesOf(t, core, owner, computer); len(got) != 0 {
			t.Fatalf("after %d Texture revisions: outcomes %v, want open", i, got)
		}
	}
	storyWrite(t, h, s, &rec, "write-unused-4", "The harbor reopens on day four.")
	core.WaitResearchExternalScores()
	outs := externalOutcomesOf(t, core, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "unused" {
		t.Fatalf("after 4 Texture revisions: outcomes %v, want [unused]", outs)
	}
}
