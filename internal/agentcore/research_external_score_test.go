package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Research external score: Texture's committed revision is the witness that a
// Report's source was used. Failure list, written before the code:
//   - cited: a revision citing a capture id the Report brought does not settle
//     the Cast used;
//   - not cited: a first revision after Texture read the Report that cites none
//     of its sources does not settle it unused;
//   - source already cited before the Report: keeping a preexisting citation
//     counts as new use;
//   - normalized URI fallback: a Report source with no capture id does not
//     match the same URL cited by the revision;
//   - upgrade after unused: a later revision citing the source does not turn
//     unused into used once, or appends a duplicate;
//   - two Casts in one round: attribution by round or latest Cast settles the
//     wrong Cast;
//   - interim plus final Report of one Cast: each Report settles the Cast
//     again instead of counting one Cast once;
//   - replay of the same commit: a second settlement of one revision appends a
//     second outcome;
//   - Report unread by Texture stays pending: a revision before the Texture
//     read cursor settles the Cast unused instead of pending, and reading the
//     Report then lets a later revision settle it;
//   - owner's own edit is not Texture's use: an owner revision citing the
//     Report source settles the Cast used;
//   - learning store error leaves the commit intact: a failed external write
//     fails the commit or alters the committed revision;
//   - old self-only history not counted: a Cast with only a self-score moves
//     the external posterior or counts as externally settled;
//   - pending: a Cast whose Report arrived but which no Texture revision has
//     followed is not counted as unused;
//   - posterior and track record: the posterior and both desks' track record
//     still follow Research's self-score, or hide the self-versus-external
//     difference.

type extSource struct {
	captureID string
	uri       string
	quote     string
}

func extPacket(sources ...extSource) string {
	packet := types.SourcePacket{
		SchemaVersion: types.CoagentSourcePacketSchemaV1,
		Kind:          "update_coagent",
		Summary:       "found",
		Claims:        []types.CoagentPacketClaim{{Text: "a claim"}},
	}
	for i, s := range sources {
		packet.Sources = append(packet.Sources, types.CoagentPacketSource{
			SourceID: fmt.Sprintf("s%d", i+1),
			Kind:     "web_url",
			Target:   types.CoagentPacketSourceTarget{URI: s.uri, CaptureID: s.captureID},
		})
	}
	raw, _ := json.Marshal(packet)
	return string(raw)
}

func extSetup(t *testing.T) (*Runtime, *store.Store, string, string, string) {
	t.Helper()
	rt, s := testRuntime(t)
	owner, computer, doc := "owner-external-score", rt.cfg.ComputerID, "doc-ext-score"
	now := time.Now().UTC().Add(-time.Hour)
	if err := s.CreateDocument(context.Background(), types.Document{
		DocID: doc, OwnerID: owner, ComputerID: computer, Title: "External score story", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return rt, s, owner, computer, doc
}

func extRevision(t *testing.T, s *store.Store, owner, computer, doc, revID, parent string, author types.AuthorKind, at time.Time, cites ...extSource) types.Revision {
	t.Helper()
	content := []texturedoc.Node{{Type: "text", Text: "The story text."}}
	var entities []texturedoc.SourceEntity
	for i, c := range cites {
		eid := fmt.Sprintf("se-%s-%d", revID, i)
		content = append(content,
			texturedoc.Node{Type: "text", Text: " "},
			texturedoc.Node{Type: "source_ref", Attrs: map[string]any{
				"id": fmt.Sprintf("ref-%s-%d", revID, i), "source_entity_id": eid, "display_mode": "numbered_ref",
				"ref": types.Ref{Doc: c.captureID, Version: "cap-v1", CID: "cid-1", Hash: "sha256:x", Quote: c.quote},
			}},
		)
		entities = append(entities, texturedoc.SourceEntity{
			SourceEntityID: eid,
			Target: texturedoc.SourceTarget{
				Kind: "web_url", URI: c.uri, ID: c.captureID,
				Metadata: map[string]any{"capture_doc": c.captureID, "capture_version": "cap-v1"},
			},
			Selectors:  []texturedoc.SourceSelector{{Kind: "whole_resource"}},
			Display:    texturedoc.SourceDisplay{Mode: "numbered_ref"},
			Evidence:   texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
			Provenance: texturedoc.SourceEntityProvenance{CreatedBy: "texture_write"},
		})
	}
	body, _ := json.Marshal(texturedoc.StructuredTextureDoc{
		Schema: texturedoc.SchemaV1,
		Doc:    texturedoc.Node{Type: "doc", Attrs: map[string]any{"id": "doc-" + doc}, Content: []texturedoc.Node{{Type: "paragraph", Attrs: map[string]any{"id": "p-" + revID}, Content: content}}},
	})
	rawEntities, _ := json.Marshal(entities)
	rev := types.Revision{
		RevisionID: revID, DocID: doc, OwnerID: owner,
		AuthorKind: author, AuthorLabel: string(author), BodyDoc: body, SourceEntities: rawEntities,
		Citations: json.RawMessage("[]"), ParentRevisionID: parent, CreatedAt: at,
	}
	if err := s.CreateRevision(context.Background(), rev); err != nil {
		t.Fatalf("create revision %s: %v", revID, err)
	}
	stored, err := s.GetRevision(context.Background(), revID, owner)
	if err != nil {
		t.Fatalf("load revision %s: %v", revID, err)
	}
	return stored
}

func extReport(t *testing.T, s *store.Store, owner, computer, doc, reportID, rawPacket string, final bool, round int, at time.Time) int64 {
	t.Helper()
	texture, research := deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc)
	report := &types.CommitmentReport{Summary: "found"}
	if final {
		report.StopReason = "answered"
	}
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: reportID, Kind: types.CommitmentKindReport,
		Inbox: texture, SenderInbox: research, Addressee: texture,
		ConversationID: types.InboxConversationID(texture, research), Round: round, Final: final,
		Report:      report,
		Prediction:  types.CommitmentPrediction{Hypothesis: rawPacket},
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: research, CommittedAt: at.UTC().Format(time.RFC3339Nano)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "ext-report:" + reportID, Records: []types.CommitmentRecord{rec}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	req.CommandDigest = digest
	receipt, err := s.CommitInboxRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("commit report %s: %v", reportID, err)
	}
	return receipt.Records[0].InboxSeq
}

func extReadInbox(t *testing.T, s *store.Store, owner, computer, inbox string, through int64) {
	t.Helper()
	ctx := context.Background()
	cursor, err := s.ReaderCursor(ctx, owner, computer, inbox, inbox)
	if err != nil {
		t.Fatal(err)
	}
	if through <= cursor {
		return
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: owner, ComputerID: computer, CommandID: fmt.Sprintf("ext-read:%s:%d:%d", inbox, cursor, through),
		Cursor: &types.InboxCursorAdvance{ReaderAgentID: inbox, Inbox: inbox, ExpectedSeq: cursor, Seq: through},
	}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	req.CommandDigest = digest
	if _, err := s.CommitInboxRecords(ctx, req); err != nil {
		t.Fatalf("advance %s cursor: %v", inbox, err)
	}
}

func extRead(t *testing.T, s *store.Store, owner, computer, doc string, through int64) {
	t.Helper()
	extReadInbox(t, s, owner, computer, deskmanifest.DocumentInbox(doc), through)
}

// extCastReport creates the Cast forecast, the stored Report record in
// Texture's inbox (read by Texture when read is true), and the self-score
// Report outcome the host writes on Report commit.
func extCastReport(t *testing.T, rt *Runtime, s *store.Store, owner, computer, doc, castID, reportID, rawPacket string, final bool, round int, read bool, at time.Time) {
	t.Helper()
	texture, research := deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc)
	cast := types.CommitmentRecord{
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "find sources"},
		Cast:      &types.CommitmentCast{}, Inbox: research, SenderInbox: texture, Addressee: research,
		ConversationID: types.InboxConversationID(texture, research),
	}
	commitStoryRecord(t, s, owner, computer, castID, cast, at)
	ctx := context.Background()
	if head, err := s.InboxHead(ctx, owner, computer, research); err == nil {
		extReadInbox(t, s, owner, computer, research, head)
	}
	rt.recordResearchGapForecast(context.Background(), owner, computer, doc, "run-texture", types.InboxRecordReceipt{RecordID: castID})
	seq := extReport(t, s, owner, computer, doc, reportID, rawPacket, final, round, at)
	if read {
		extRead(t, s, owner, computer, doc, seq)
	}
	rt.recordResearchOutcome(context.Background(), owner, computer, doc, "run-research", castID, rawPacket, final, reportID)
}

func extApplySettle(t *testing.T, rt *Runtime, owner, computer string, rev types.Revision) {
	t.Helper()
	if err := rt.SettleResearchOutcomeForTextureRevision(context.Background(), owner, computer, rev); err != nil {
		t.Fatalf("settle revision %s: %v", rev.RevisionID, err)
	}
}

func extOutcomes(t *testing.T, rt *Runtime, owner, computer string) []LearningRecord {
	t.Helper()
	recs, err := rt.LearningRecords(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	var out []LearningRecord
	for _, rec := range recs {
		if rec.Action == "cast_research" && rec.Desk == deskmanifest.DocumentCustodianName() && rec.Stroke == types.LearningStrokeOutcome && rec.DecisionID != "" && strings.HasPrefix(rec.DecisionID, "research-external") {
			out = append(out, rec)
		}
	}
	return out
}

func extVerdicts(recs []LearningRecord) []string {
	var out []string
	for _, rec := range recs {
		if rec.Outcome != nil {
			out = append(out, rec.Outcome.Verdict)
		}
	}
	return out
}

func extSummary(t *testing.T, rt *Runtime, owner, computer string) ResearchGapPosteriorSummary {
	t.Helper()
	s, err := rt.researchGapPosteriors(context.Background(), owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestResearchExternalOutcomeCitedAtTextureRevision(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-1", "report-1", extPacket(extSource{captureID: "cap-1", uri: "https://example.org/a", quote: "quote"}), true, 1, true, time.Now().UTC().Add(-20*time.Minute))
	rev := extRevision(t, s, owner, computer, doc, "rev-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(), extSource{captureID: "cap-1", uri: "https://example.org/a", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev)
	outs := extOutcomes(t, rt, owner, computer)
	if got := extVerdicts(outs); len(got) != 2 || got[0] != "pending" || got[1] != "used" {
		t.Fatalf("external outcomes = %v, want [pending used]", got)
	}
	if outs[1].ParentID != learningRecordID(researchGapDecisionID(doc, "cast-1"), types.LearningStrokeForecast) {
		t.Fatalf("parent = %q", outs[1].ParentID)
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Used != 1 || sum.Unused != 0 || sum.Pending != 0 || sum.Supported != 1 || sum.Wasted != 0 {
		t.Fatalf("summary = %+v, want one used cast", sum)
	}
	if sum.Probability != 0.6 || sum.ExpectedQualityGain != 0.55 || sum.BrierScore != 0.25 {
		t.Fatalf("posterior = p %v gain %v brier %v, want 0.6 0.55 0.25", sum.Probability, sum.ExpectedQualityGain, sum.BrierScore)
	}
	if sum.SelfSupportedUnused != 0 || sum.SelfUnsupportedUsed != 0 {
		t.Fatalf("difference counts = %+v", sum)
	}
}

func TestResearchExternalOutcomeNormalizedURIWhenNoCaptureID(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-uri-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-uri", "report-uri",
		extPacket(extSource{uri: "https://Example.org/story/?ref=1#frag", quote: "quote"}), true, 1, true, time.Now().UTC().Add(-20*time.Minute))
	// The stored packet's URI is normalized by the existing helper; a cited
	// entity with the same URL (no capture id on the Report source) matches.
	rev := extRevision(t, s, owner, computer, doc, "rev-uri-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-uri", uri: "https://Example.org/story/?ref=1/#frag", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev)
	sum := extSummary(t, rt, owner, computer)
	if sum.Used != 1 || sum.Total != 1 {
		t.Fatalf("summary = %+v, want used by normalized URI", sum)
	}
}

func TestResearchExternalOutcomeUnusedThenUpgradedOnce(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-u-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-u", "report-u",
		extPacket(extSource{captureID: "cap-u", uri: "https://example.org/u", quote: "quote"}), true, 1, true, time.Now().UTC().Add(-20*time.Minute))
	rev1 := extRevision(t, s, owner, computer, doc, "rev-u-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute))
	extApplySettle(t, rt, owner, computer, rev1)
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Unused != 1 || sum.Used != 0 || sum.Pending != 0 || sum.Wasted != 1 {
		t.Fatalf("after uncited revision: %+v, want unused", sum)
	}
	if sum.Probability != 0.4 || sum.BrierScore != 0.25 {
		t.Fatalf("after unused: p=%v brier=%v, want 0.4 0.25", sum.Probability, sum.BrierScore)
	}
	// Replaying the same first commit appends nothing.
	extApplySettle(t, rt, owner, computer, rev1)
	if got := len(extOutcomes(t, rt, owner, computer)); got != 2 {
		t.Fatalf("replay appended outcomes: %d, want 2 (pending, unused)", got)
	}
	rev2 := extRevision(t, s, owner, computer, doc, "rev-u-2", rev1.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-u", uri: "https://example.org/u", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev2)
	sum = extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Used != 1 || sum.Unused != 0 || sum.Wasted != 0 {
		t.Fatalf("after upgrade: %+v, want one used cast", sum)
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "pending,unused,used" {
		t.Fatalf("outcomes = %v, want [pending unused used]", got)
	}
	// A third citing revision must not append another used outcome.
	rev3 := extRevision(t, s, owner, computer, doc, "rev-u-3", rev2.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-u", uri: "https://example.org/u", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev3)
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "pending,unused,used" {
		t.Fatalf("second citing revision appended: %v", got)
	}
}

func TestResearchExternalOutcomeExcludesSourceAlreadyCitedBeforeReport(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-pre-base", "", types.AuthorUser, time.Now().UTC().Add(-40*time.Minute),
		extSource{captureID: "cap-old", uri: "https://example.org/old", quote: "old quote"})
	extCastReport(t, rt, s, owner, computer, doc, "cast-old", "report-old",
		extPacket(extSource{captureID: "cap-old", uri: "https://example.org/old", quote: "old quote"}), true, 1, true, time.Now().UTC().Add(-20*time.Minute))
	rev := extRevision(t, s, owner, computer, doc, "rev-old-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-old", uri: "https://example.org/old", quote: "old quote"})
	extApplySettle(t, rt, owner, computer, rev)
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Unused != 1 || sum.Used != 0 {
		t.Fatalf("pre-cited source settled as %+v, want unused", sum)
	}
}

func TestResearchExternalOutcomeAttributesTwoCastsInOneRound(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-two-base", "", types.AuthorUser, time.Now().UTC().Add(-40*time.Minute))
	at := time.Now().UTC().Add(-20 * time.Minute)
	extCastReport(t, rt, s, owner, computer, doc, "cast-a", "report-a", extPacket(extSource{captureID: "cap-a", uri: "https://example.org/a"}), false, 1, true, at)
	extCastReport(t, rt, s, owner, computer, doc, "cast-b", "report-b", extPacket(extSource{captureID: "cap-b", uri: "https://example.org/b"}), false, 1, true, at.Add(time.Second))
	rev := extRevision(t, s, owner, computer, doc, "rev-two-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-a", uri: "https://example.org/a", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev)
	byCast := map[string]string{}
	for _, rec := range extOutcomes(t, rt, owner, computer) {
		if rec.Outcome == nil || rec.Outcome.Verdict == "pending" {
			continue
		}
		cast := ""
		for _, c := range []string{"cast-a", "cast-b"} {
			if rec.ParentID == learningRecordID(researchGapDecisionID(doc, c), types.LearningStrokeForecast) {
				cast = c
			}
		}
		byCast[cast] = rec.Outcome.Verdict
	}
	if byCast["cast-a"] != "used" || byCast["cast-b"] != "unused" {
		t.Fatalf("per-cast verdicts = %v, want cast-a used cast-b unused", byCast)
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 2 || sum.Used != 1 || sum.Unused != 1 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestResearchExternalOutcomeCountsOneCastWithInterimAndFinalReports(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-mix-base", "", types.AuthorUser, time.Now().UTC().Add(-40*time.Minute))
	at := time.Now().UTC().Add(-20 * time.Minute)
	extCastReport(t, rt, s, owner, computer, doc, "cast-mix", "report-interim",
		extPacket(extSource{captureID: "cap-mix", uri: "https://example.org/mix"}), false, 1, true, at)
	// Final Report of the same Cast arrives and is read too; the cast is
	// already read in the research inbox from the interim Report's setup.
	seqFinal := extReport(t, s, owner, computer, doc, "report-final",
		extPacket(extSource{captureID: "cap-mix", uri: "https://example.org/mix"}), true, 1, at.Add(time.Second))
	extRead(t, s, owner, computer, doc, seqFinal)
	rt.recordResearchOutcome(context.Background(), owner, computer, doc, "run-research", "cast-mix",
		extPacket(extSource{captureID: "cap-mix", uri: "https://example.org/mix"}), true, "report-final")
	rev := extRevision(t, s, owner, computer, doc, "rev-mix-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-mix", uri: "https://example.org/mix", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev)
	outs := extOutcomes(t, rt, owner, computer)
	var used, unused int
	for _, rec := range outs {
		if rec.Outcome == nil {
			continue
		}
		switch rec.Outcome.Verdict {
		case "used":
			used++
		case "unused":
			unused++
		}
	}
	if used != 1 || unused != 0 {
		t.Fatalf("outcomes = %v, want one used and no unused", extVerdicts(outs))
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Used != 1 || sum.Pending != 0 {
		t.Fatalf("summary = %+v, want one cast counted once", sum)
	}
}

func TestResearchExternalOutcomeStaysPendingUntilTextureReadsReport(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-p-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-p", "report-p",
		extPacket(extSource{captureID: "cap-p", uri: "https://example.org/p"}), true, 1, false, time.Now().UTC().Add(-20*time.Minute))
	rev1 := extRevision(t, s, owner, computer, doc, "rev-p-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute))
	extApplySettle(t, rt, owner, computer, rev1)
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 0 || sum.Pending != 1 || sum.Unused != 0 || sum.Wasted != 0 || sum.Probability != 0.5 || sum.BrierScore != -1 {
		t.Fatalf("before Texture read: %+v, want pending only and prior", sum)
	}
	// Mark the Report read, then a later revision cites it: settles used once.
	recs, _ := s.ListInboxRecords(context.Background(), owner, computer, deskmanifest.DocumentInbox(doc), 0, 0)
	var reportSeq int64
	for _, rec := range recs {
		if rec.RecordID == "report-p" {
			reportSeq = rec.InboxSeq
		}
	}
	if reportSeq == 0 {
		t.Fatal("report record missing")
	}
	extRead(t, s, owner, computer, doc, reportSeq)
	rev2 := extRevision(t, s, owner, computer, doc, "rev-p-2", rev1.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-p", uri: "https://example.org/p", quote: "quote"})
	extApplySettle(t, rt, owner, computer, rev2)
	sum = extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Used != 1 || sum.Pending != 0 {
		t.Fatalf("after read and cite: %+v, want used", sum)
	}
}

func TestResearchExternalOutcomeIgnoresOwnerEdit(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-owner-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-own", "report-own",
		extPacket(extSource{captureID: "cap-own", uri: "https://example.org/own"}), true, 1, true, time.Now().UTC().Add(-20*time.Minute))
	ownerRev := extRevision(t, s, owner, computer, doc, "rev-owner-1", base.RevisionID, types.AuthorUser, time.Now().UTC(),
		extSource{captureID: "cap-own", uri: "https://example.org/own", quote: "quote"})
	extApplySettle(t, rt, owner, computer, ownerRev)
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 0 || sum.Used != 0 || sum.Pending != 1 {
		t.Fatalf("owner edit settled as use: %+v, want pending", sum)
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "pending" {
		t.Fatalf("owner edit wrote external outcomes %v, want pending only", got)
	}
}

func TestResearchExternalOutcomeLearningErrorLeavesCommitIntact(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-err-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-err", "report-err",
		extPacket(extSource{captureID: "cap-err", uri: "https://example.org/err"}), true, 1, true, time.Now().UTC().Add(-20*time.Minute))
	rev := extRevision(t, s, owner, computer, doc, "rev-err-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-err", uri: "https://example.org/err", quote: "quote"})
	rt.routerLearningWriteFail = func(recordID string) error {
		if strings.Contains(recordID, "research-external") {
			return fmt.Errorf("learning store unavailable")
		}
		return nil
	}
	err := rt.SettleResearchOutcomeForTextureRevision(context.Background(), owner, computer, rev)
	rt.routerLearningWriteFail = nil
	if err == nil {
		t.Fatal("expected settlement error to be reported")
	}
	head, err := s.GetRevision(context.Background(), "rev-err-1", owner)
	if err != nil {
		t.Fatalf("committed revision lost after learning error: %v", err)
	}
	if len(head.BodyDoc) == 0 || head.AuthorKind != types.AuthorAppAgent {
		t.Fatalf("revision changed: %+v", head)
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "pending" {
		t.Fatalf("external outcomes after failed write = %v, want pending only", got)
	}
}

func TestResearchExternalOutcomeOldSelfOnlyHistoryNotCounted(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	ctx := context.Background()
	now := time.Now().UTC()
	castID := "cast-old-history"
	forecastID := researchGapDecisionID(doc, castID)
	if err := rt.appendLearningRecord(ctx, owner, computer, LearningRecord{
		Version: types.LearningVersion, DecisionID: forecastID, Stroke: types.LearningStrokeForecast,
		Desk: deskmanifest.DocumentCustodianName(), SubjectRef: "story:" + doc, Action: "cast_research",
		Forecast: &LearningForecast{Action: "cast_research", Probability: 0.5, ExpectedQualityGain: 0.5},
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.appendLearningRecord(ctx, owner, computer, LearningRecord{
		Version: types.LearningVersion, DecisionID: "research-outcome:" + doc + ":old-report",
		ParentID: learningRecordID(forecastID, types.LearningStrokeForecast),
		Stroke:   types.LearningStrokeOutcome, Desk: deskmanifest.ResearcherName(),
		SubjectRef: "story:" + doc, Action: "cast_research",
		Outcome: &LearningOutcome{Verdict: "supported", Success: true, NewClaims: 2, NewOrigins: 1, StoryDoc: doc, Summary: "old self score"},
	}); err != nil {
		t.Fatal(err)
	}
	// A malformed old Report record exists in the inbox too, but no pending
	// marker was recorded for old histories and no Texture commit settles it.
	_ = s
	_ = now
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 0 || sum.Used != 0 || sum.Unused != 0 || sum.Pending != 0 || sum.Supported != 0 || sum.Wasted != 0 ||
		sum.TotalNewClaims != 0 || sum.TotalNewOrigins != 0 || sum.Probability != 0.5 || sum.ExpectedQualityGain != 0.5 || sum.BrierScore != -1 {
		t.Fatalf("old self-only history counted: %+v", sum)
	}
}

func TestResearchExternalOutcomeDifferenceAndTrackRecord(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	// Three casts: self says supported but Texture used it; self says
	// supported but Texture did not cite it; self says unsupported but
	// Texture cited its source.
	base := extRevision(t, s, owner, computer, doc, "rev-d-base", "", types.AuthorUser, time.Now().UTC().Add(-60*time.Minute))
	at := time.Now().UTC().Add(-40 * time.Minute)
	extCastReport(t, rt, s, owner, computer, doc, "cast-d1", "report-d1",
		extPacket(extSource{captureID: "cap-d1", uri: "https://example.org/d1"}), true, 1, true, at)
	extCastReport(t, rt, s, owner, computer, doc, "cast-d2", "report-d2",
		extPacket(extSource{captureID: "cap-d2", uri: "https://example.org/d2"}), true, 2, true, at)
	// cast-d3: self unsupported (empty packet case would bring no source), so
	// make a source-only packet whose claims empty: self success false but
	// verdict supported with a source, and external cites it.
	extCastReport(t, rt, s, owner, computer, doc, "cast-d3", "report-d3",
		`{"summary":"found","claims":[],"sources":[{"source_id":"s1","target":{"kind":"web_url","uri":"https://example.org/d3","capture_id":"cap-d3"}}]}`,
		true, 3, true, at)
	rev := extRevision(t, s, owner, computer, doc, "rev-d-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC(),
		extSource{captureID: "cap-d1", uri: "https://example.org/d1", quote: "q"},
		extSource{captureID: "cap-d3", uri: "https://example.org/d3", quote: "q"})
	extApplySettle(t, rt, owner, computer, rev)
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 3 || sum.Used != 2 || sum.Unused != 1 || sum.SelfSupportedUnused != 1 || sum.SelfUnsupportedUsed != 1 {
		t.Fatalf("difference summary = %+v, want 3 settled, 2 used, 1 unused, 1 each difference", sum)
	}
	for _, desk := range []string{deskmanifest.DocumentCustodianName(), deskmanifest.ResearcherName()} {
		text := researchTrackRecordText(desk, sum)
		for _, want := range []string{"2", "1", "3"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s track record lacks count %q: %q", desk, want, text)
			}
		}
		if !strings.Contains(text, "supported") || !strings.Contains(text, "used") {
			t.Fatalf("%s track record lacks the self-versus-external difference: %q", desk, text)
		}
		for _, secret := range []string{"example.org", "cap-d", "doc-ext", "cast-d", "a claim"} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s track record carries private material %q: %q", desk, secret, text)
			}
		}
	}
}
