package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Research external score: Texture's own committed revisions are the external
// witness that a Report's source was used. Failure list, written before the
// code (rules R1-R10 in docs/changes/2026-12-23-research-casts-scored-by-texture-citations.md):
//   - the walk lists or decodes the whole history, uses a union baseline, or
//     settles after hitting the 128-revision cap or a failed read;
//   - the baseline is not the stop revision plus the Cast captures, so a source
//     dropped before the stop revision and cited again is missed;
//   - a Report source is judged at the Cast's first Report time rather than the
//     first Report that brought that source;
//   - unused lands before the final Report, before the eligible third later
//     Texture revision, counts owner/host-written turns, or ignores that the
//     first later turn may have been framed before the Report;
//   - evaluation order is not the parent chain order, so evaluated late or
//     after a restart gives a different terminal verdict;
//   - a failed/timed-out capture URL read is treated as absence instead of
//     unavailable evidence;
//   - a Report linked to an out-of-window Cast is attributed to another Cast
//     in the round;
//   - a full inbox window hides an earlier Report or the Cast and still
//     settles;
//   - the self verdict comes from the self-score record instead of the Report
//     packets, or an unparseable packet settles while other Reports do not
//     decide it;
//   - no forecast record invents a probability and enters Brier.

type extSource struct {
	captureID string
	uri       string
	quote     string
}

func extPacketBytes(sources ...extSource) string {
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

func extPacket(sources ...extSource) string { return extPacketBytes(sources...) }

func extPacketNoClaims(sources ...extSource) string {
	packet := types.SourcePacket{
		SchemaVersion: types.CoagentSourcePacketSchemaV1,
		Kind:          "update_coagent",
		Summary:       "found",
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
	return extRevisionWithMeta(t, s, owner, computer, doc, revID, parent, author, at, nil, cites...)
}

func extRevisionWithMeta(t *testing.T, s *store.Store, owner, computer, doc, revID, parent string, author types.AuthorKind, at time.Time, meta map[string]any, cites ...extSource) types.Revision {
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
	var rawMeta json.RawMessage
	if len(meta) > 0 {
		rawMeta, _ = json.Marshal(meta)
	}
	rev := types.Revision{
		RevisionID: revID, DocID: doc, OwnerID: owner,
		AuthorKind: author, AuthorLabel: string(author), BodyDoc: body, SourceEntities: rawEntities,
		Citations: json.RawMessage("[]"), Metadata: rawMeta, ParentRevisionID: parent, CreatedAt: at,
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

func extCommitReport(t *testing.T, s *store.Store, owner, computer, doc, reportID, rawPacket string, final bool, round int, at time.Time) int64 {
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

func extCommitCast(t *testing.T, rt *Runtime, s *store.Store, owner, computer, doc, castID string, captures []string, at time.Time) {
	t.Helper()
	extCommitCastWithForecast(t, rt, s, owner, computer, doc, castID, captures, at, true)
}

func extCommitCastWithForecast(t *testing.T, rt *Runtime, s *store.Store, owner, computer, doc, castID string, captures []string, at time.Time, forecast bool) {
	t.Helper()
	texture, research := deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc)
	cast := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: castID, Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "find sources"},
		Cast:      &types.CommitmentCast{Captures: captures}, Inbox: research, SenderInbox: texture, Addressee: research,
		ConversationID: types.InboxConversationID(texture, research),
		EmitterKind:    types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: texture, CommittedAt: at.UTC().Format(time.RFC3339Nano)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "ext-cast:" + castID, Records: []types.CommitmentRecord{cast}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	req.CommandDigest = digest
	receipt, err := s.CommitInboxRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("commit cast %s: %v", castID, err)
	}
	// The research desk reads the Cast before it sends a final Report.
	if head, err := s.InboxHead(context.Background(), owner, computer, research); err == nil {
		extReadInbox(t, s, owner, computer, research, head)
	}
	if forecast && rt != nil {
		rt.recordResearchGapForecast(context.Background(), owner, computer, doc, "run-texture", types.InboxRecordReceipt{
			RecordID: castID, Inbox: receipt.Records[0].Inbox, Round: receipt.Records[0].Round,
		})
	}
}

func extSelfScore(t *testing.T, rt *Runtime, owner, computer, doc, castID, reportID, rawPacket string, final bool) {
	t.Helper()
	rt.recordResearchOutcome(context.Background(), owner, computer, doc, "run-research", castID, rawPacket, final, reportID)
}

func extCastReport(t *testing.T, rt *Runtime, s *store.Store, owner, computer, doc, castID, reportID, rawPacket string, final bool, round int, at time.Time) {
	t.Helper()
	extCastReportWithCaptures(t, rt, s, owner, computer, doc, castID, reportID, rawPacket, final, round, at, nil)
}

func extCastReportWithCaptures(t *testing.T, rt *Runtime, s *store.Store, owner, computer, doc, castID, reportID, rawPacket string, final bool, round int, at time.Time, captures []string) {
	t.Helper()
	extCommitCast(t, rt, s, owner, computer, doc, castID, captures, at)
	extCommitReport(t, s, owner, computer, doc, reportID, rawPacket, final, round, at)
	extSelfScore(t, rt, owner, computer, doc, castID, reportID, rawPacket, final)
}

func extEval(t *testing.T, rt *Runtime, owner, computer, doc string) {
	t.Helper()
	if err := rt.settleResearchExternalStory(context.Background(), owner, computer, doc, "run-eval"); err != nil {
		t.Fatalf("settle story %s: %v", doc, err)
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
		if isResearchExternalRecord(rec) {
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

// extCommitFillerRecords commits n non-Cast records to an inbox to fill its
// recent window in window tests.
func extCommitFillerRecords(t *testing.T, s *store.Store, owner, computer, inbox, sender string, n int, at time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		rec := types.CommitmentRecord{
			SchemaID: types.CommitmentRecordSchemaV1, RecordID: fmt.Sprintf("filler-%s-%d", inbox, i), Kind: types.CommitmentKindReport,
			Inbox: inbox, SenderInbox: sender, Addressee: inbox,
			ConversationID: types.InboxConversationID(inbox, sender),
			Report:         &types.CommitmentReport{Summary: "filler"},
			Prediction:     types.CommitmentPrediction{Hypothesis: "{}"},
			EmitterKind:    types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
			Provenance: types.CommitmentProvenance{AgentID: sender, CommittedAt: at.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)},
		}
		req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: fmt.Sprintf("ext-filler-%s-%d", inbox, i), Records: []types.CommitmentRecord{rec}}
		digest, err := store.ComputeCommitInboxRecordsDigest(req)
		if err != nil {
			t.Fatal(err)
		}
		req.CommandDigest = digest
		if _, err := s.CommitInboxRecords(context.Background(), req); err != nil {
			t.Fatalf("commit filler %s/%d: %v", inbox, i, err)
		}
	}
}

// Pure settlement table tests (R1-R6, R9): the function takes Cast, Reports,
// ordered revisions (oldest first, baseline first) and resolved capture keys.
type ruleCase struct {
	name        string
	revs        []researchExternalRevision
	reports     []researchExternalReport
	resolved    researchExternalResolvedKeys
	castCap     []string
	incomplete  bool
	wantVerdict string
	wantSelf    string
	wantClaims  int
}

func rSrc(cap, uri string) researchExternalSource {
	return researchExternalSource{CaptureID: cap, URI: uri}
}

func rReport(id string, final bool, at time.Time, parsed bool, claims int, sources ...researchExternalSource) researchExternalReport {
	if !parsed {
		return researchExternalReport{ID: id, Final: final, CommittedAt: at, TimeOK: true}
	}
	return researchExternalReport{ID: id, Final: final, CommittedAt: at, TimeOK: true, PacketParsed: true, Claims: claims, Sources: sources}
}

func rRev(id string, author types.AuthorKind, at time.Time, sources ...researchExternalSource) researchExternalRevision {
	return researchExternalRevision{ID: id, AuthorKind: author, CreatedAt: at, Sources: sources}
}

func rChain(revs ...researchExternalRevision) []researchExternalRevision {
	for i := range revs {
		if i == 0 {
			revs[i].ParentSources = nil
		} else {
			revs[i].ParentSources = append([]researchExternalSource(nil), revs[i-1].Sources...)
		}
	}
	return revs
}

func TestResearchExternalSettlementTable(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	S := rSrc("cap-s", "https://example.org/s")
	B := rSrc("cap-b", "https://example.org/b")
	owner := types.AuthorUser
	agent := types.AuthorAppAgent
	base := func() researchExternalRevision { return rRev("base", owner, at(0)) }
	textureMisses := func(from, n int) []researchExternalRevision {
		var out []researchExternalRevision
		for i := 0; i < n; i++ {
			out = append(out, rRev(fmt.Sprintf("miss-%d", i), agent, at(from+i)))
		}
		return out
	}
	withBase := func(rest ...researchExternalRevision) []researchExternalRevision {
		return rChain(append([]researchExternalRevision{base()}, rest...)...)
	}

	cases := []ruleCase{
		{
			name: "interim",
			revs: withBase(rRev("rev-1", agent, at(2), S)),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 1, S),
				rReport("report-final", true, at(5), true, 0),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "three revisions stay open (need four)",
			revs: withBase(textureMisses(2, 3)...),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "fourth revision settles unused",
			revs: withBase(textureMisses(2, 4)...),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "final with S, S cited",
			revs: withBase(rRev("rev-1", agent, at(3), S)),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 0),
				rReport("report-final", true, at(2), true, 1, S),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "interim source S is used by a revision before the final Report",
			revs: withBase(rRev("rev-1", agent, at(2), S)),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 1, S),
				rReport("report-final", true, at(9), true, 0),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "revision before its source's own Report time is not used",
			revs: withBase(
				rRev("rev-early", agent, at(2), S),
				rRev("miss-a", agent, at(6)),
				rRev("miss-b", agent, at(7)),
				rRev("miss-c", agent, at(8)),
				rRev("miss-d", agent, at(9)),
			),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 1),
				rReport("report-final", true, at(5), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "three misses then a hit evaluated late",
			revs: withBase(
				rRev("miss-1", agent, at(2)),
				rRev("miss-2", agent, at(3)),
				rRev("miss-3", agent, at(4)),
				rRev("hit", agent, at(5), S),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "four misses then a hit evaluated late is unused",
			revs: withBase(
				rRev("miss-1", agent, at(2)),
				rRev("miss-2", agent, at(3)),
				rRev("miss-3", agent, at(4)),
				rRev("miss-4", agent, at(5)),
				rRev("hit", agent, at(6), S),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "B cited by Texture before the Report that brings B (stop revision baseline)",
			revs: withBase(rRev("rev-1", agent, at(2), B)),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, B),
			},
			// The stop revision is the baseline; an older dropped revision is
			// outside this chain and does not put B in the baseline (loader test
			// covers the full chain).
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "source in the stop revision is baseline, not used",
			revs: rChain(
				rRev("base", owner, at(0), B),
				rRev("rev-1", agent, at(2), B),
				rRev("miss-a", agent, at(3)),
				rRev("miss-b", agent, at(4)),
				rRev("miss-c", agent, at(5)),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, B),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name:    "Cast captures are baseline and excluded",
			castCap: []string{"cap-s"},
			revs: withBase(
				rRev("rev-1", agent, at(2), S),
				rRev("miss-a", agent, at(3)),
				rRev("miss-b", agent, at(4)),
				rRev("miss-c", agent, at(5)),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "owner edits and owner-added citations are neither use nor count",
			revs: withBase(
				rRev("owner-cite", owner, at(2), S),
				rRev("owner-drop", owner, at(3)),
				rRev("miss-1", agent, at(4)),
				rRev("miss-2", agent, at(5)),
				rRev("miss-3", agent, at(6)),
				rRev("miss-4", agent, at(7)),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "Texture introduces a source the owner dropped",
			revs: withBase(
				rRev("owner-cite", owner, at(2), S),
				rRev("owner-drop", owner, at(3)),
				rRev("rev-1", agent, at(4), S),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "Texture carrying a parent's citation does not introduce it",
			revs: withBase(
				rRev("owner-cite", owner, at(2), S),
				rRev("rev-1", agent, at(3), S),
				rRev("miss-a", agent, at(4)),
				rRev("miss-b", agent, at(5)),
				rRev("miss-c", agent, at(6)),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "no final Report never unused",
			revs: withBase(textureMisses(2, 5)...),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 1, S),
			},
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "no final Report may still be used",
			revs: withBase(rRev("rev-1", agent, at(2), S)),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 1, S),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "host-written evidence embed neither uses nor counts",
			revs: func() []researchExternalRevision {
				revs := withBase(
					func() researchExternalRevision {
						r := rRev("host", agent, at(2), S)
						r.HostWritten = true
						return r
					}(),
				)
				return append(revs, textureMisses(3, 4)...)
			}(),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "durable frame read excludes a turn framed before the Report",
			revs: func() []researchExternalRevision {
				revs := withBase()
				before := rRev("framed-before", agent, at(2))
				before.FrameReadKnown, before.FrameReadFinal = true, false
				ok1 := rRev("read-1", agent, at(3))
				ok1.FrameReadKnown, ok1.FrameReadFinal = true, true
				ok2 := rRev("read-2", agent, at(4))
				ok2.FrameReadKnown, ok2.FrameReadFinal = true, true
				ok3 := rRev("read-3", agent, at(5))
				ok3.FrameReadKnown, ok3.FrameReadFinal = true, true
				return append(revs, before, ok1, ok2, ok3)
			}(),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "durable frame read needs only three eligible revisions",
			revs: func() []researchExternalRevision {
				revs := withBase()
				for i, id := range []string{"read-1", "read-2", "read-3"} {
					r := rRev(id, agent, at(2+i))
					r.FrameReadKnown, r.FrameReadFinal = true, true
					revs = append(revs, r)
				}
				return revs
			}(),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "unparseable packet stays open",
			revs: withBase(textureMisses(2, 4)...),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), false, 0),
			},
			wantVerdict: "open", wantSelf: "",
		},
		{
			name: "unparseable packet open while other Reports do not decide",
			revs: withBase(textureMisses(2, 4)...),
			reports: []researchExternalReport{
				rReport("report-parsed", false, at(1), true, 0),
				rReport("report-bad", true, at(2), false, 0),
			},
			wantVerdict: "open", wantSelf: "",
		},
		{
			name: "unparseable packet decided by another Report's claims and use",
			revs: withBase(rRev("rev-1", agent, at(3), S)),
			reports: []researchExternalReport{
				rReport("report-good", false, at(1), true, 1, S),
				rReport("report-bad", true, at(2), false, 0),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "parsed reports with no claims settle unused as self unsupported",
			revs: withBase(textureMisses(2, 4)...),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 0),
			},
			wantVerdict: "unused", wantSelf: "unsupported", wantClaims: 0,
		},
		{
			name: "interim claims with final no claims keeps self supported",
			revs: withBase(rRev("rev-1", agent, at(3), S)),
			reports: []researchExternalReport{
				rReport("report-interim", false, at(1), true, 1, S),
				rReport("report-final", true, at(2), true, 0),
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "unresolved Report capture could change unused to used",
			revs: withBase(
				rRev("miss-a", agent, at(2), rSrc("cap-other", "")),
				rRev("miss-b", agent, at(3)),
				rRev("miss-c", agent, at(4)),
				rRev("miss-d", agent, at(5)),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, rSrc("cap-r", "")),
			},
			resolved: researchExternalResolvedKeys{
				URLs:       map[string]string{"cap-other": "https://example.org/x"},
				Unresolved: map[string]bool{"cap-r": true},
			},
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "unresolved unrelated capture does not change unused",
			revs: withBase(textureMisses(2, 4)...),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, rSrc("cap-r", "")),
			},
			resolved: researchExternalResolvedKeys{
				URLs:       map[string]string{"cap-r": ""},
				Unresolved: map[string]bool{"cap-z": true},
			},
			wantVerdict: "unused", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "unresolved baseline capture could negate definite used",
			revs: rChain(
				rRev("base", owner, at(0), rSrc("cap-baseline", "")),
				rRev("rev-1", agent, at(2), rSrc("cap-r", "")),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, rSrc("cap-r", "")),
			},
			resolved: researchExternalResolvedKeys{
				URLs:       map[string]string{"cap-r": "https://example.org/r"},
				Unresolved: map[string]bool{"cap-baseline": true},
			},
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "unresolved parent capture could negate introduction",
			revs: rChain(
				rRev("base", owner, at(0)),
				rRev("rev-parent", agent, at(2), rSrc("cap-parent", "")),
				rRev("rev-child", agent, at(3), rSrc("cap-r", "")),
			),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, rSrc("cap-r", "")),
			},
			resolved: researchExternalResolvedKeys{
				URLs:       map[string]string{"cap-r": "https://example.org/r"},
				Unresolved: map[string]bool{"cap-parent": true},
			},
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "unresolved key not affecting a definite used does not open",
			revs: withBase(rRev("rev-1", agent, at(2), S)),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			resolved: researchExternalResolvedKeys{
				URLs:       map[string]string{"cap-s": "https://example.org/s"},
				Unresolved: map[string]bool{"cap-z": true},
			},
			wantVerdict: "used", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "incomplete history is open",
			revs: withBase(rRev("rev-1", agent, at(2), S)),
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			incomplete:  true,
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
		{
			name: "no revisions is open",
			revs: nil,
			reports: []researchExternalReport{
				rReport("report-final", true, at(1), true, 1, S),
			},
			wantVerdict: "open", wantSelf: "supported", wantClaims: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cast := researchExternalCast{ID: "cast-1", Captures: tc.castCap, Incomplete: tc.incomplete}
			got := settleResearchExternalCast(cast, tc.reports, tc.revs, tc.resolved)
			if got.Verdict != tc.wantVerdict {
				t.Fatalf("verdict = %q, want %q (settlement %+v)", got.Verdict, tc.wantVerdict, got)
			}
			if tc.wantSelf != "" && got.SelfVerdict != tc.wantSelf {
				t.Fatalf("self verdict = %q, want %q", got.SelfVerdict, tc.wantSelf)
			}
			if got.NewClaims != tc.wantClaims {
				t.Fatalf("new claims = %d, want %d", got.NewClaims, tc.wantClaims)
			}
		})
	}
}

func TestResearchExternalBCitedByTextureBeforeTheReportThatBringsItCountsAsUsed(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	// B is cited by an earlier revision, dropped before the stop revision,
	// then brought by the Report and cited again by Texture: the baseline is
	// only the stop revision, so B counts as used.
	root := extRevision(t, s, owner, computer, doc, "rev-root", "", types.AuthorAppAgent, now.Add(-50*time.Minute),
		extSource{captureID: "cap-b", uri: "https://example.org/b", quote: "old"})
	drop := extRevision(t, s, owner, computer, doc, "rev-drop", root.RevisionID, types.AuthorUser, now.Add(-40*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-b", "report-b",
		extPacket(extSource{captureID: "cap-b", uri: "https://example.org/b"}), true, 1, now.Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-after", drop.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-b", uri: "https://example.org/b", quote: "new"})
	extEval(t, rt, owner, computer, doc)
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("dropped-then-recited source settled %v, want [used]", got)
	}
}

func TestResearchExternalRevisionAfterReportCitesSAnd129LaterOnesCarryItLeaveCastOpen(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-cap-base", "", types.AuthorUser, now.Add(-3*time.Hour))
	extCastReport(t, rt, s, owner, computer, doc, "cast-cap", "report-cap",
		extPacket(extSource{captureID: "cap-s", uri: "https://example.org/s"}), true, 1, now.Add(-2*time.Hour))
	prev := base.RevisionID
	intro := extRevision(t, s, owner, computer, doc, "rev-intro", prev, types.AuthorAppAgent, now.Add(-100*time.Minute),
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
	prev = intro.RevisionID
	for i := 0; i < 129; i++ {
		rev := extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-cap-%d", i), prev, types.AuthorAppAgent,
			now.Add(-99*time.Minute).Add(time.Duration(i)*time.Second),
			extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
		prev = rev.RevisionID
	}
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("136-revision history past the 128 cap settled: %v", extVerdicts(got))
	}
}

func TestResearchExternalRevisionReadFailureLeavesCastOpenAndLogs(t *testing.T) {
	rt, s, owner, computer, _ := extSetup(t)
	doc := "doc-missing-head"
	now := time.Now().UTC()
	if err := s.CreateDocument(context.Background(), types.Document{
		DocID: doc, OwnerID: owner, ComputerID: computer, Title: "Missing head story",
		CurrentRevisionID: "rev-missing", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	const secret = "ZEBRAQUARTZREAD"
	extCastReport(t, rt, s, owner, computer, doc, "cast-missing-head", "report-missing-head",
		extPacket(extSource{captureID: "cap-r", uri: "https://secret.example/" + secret}), true, 1, now.Add(-20*time.Minute))
	var buf bytes.Buffer
	prevOut := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) }()
	if err := rt.settleResearchExternalStory(context.Background(), owner, computer, doc, "run-read-fail"); err != nil {
		t.Fatalf("settle with failed revision read returned error: %v", err)
	}
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("failed revision read settled: %v", extVerdicts(got))
	}
	text := buf.String()
	if !strings.Contains(text, "story="+doc) || !strings.Contains(text, "run=run-read-fail") {
		t.Fatalf("read failure log lacks story/run id: %q", text)
	}
	if strings.Contains(text, secret) || strings.Contains(text, "secret.example") {
		t.Fatalf("read failure log carries packet content: %q", text)
	}
}

func TestResearchExternalOneCaptureReadFailingThenSucceeding(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-flaky-base", "", types.AuthorUser, now.Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-flaky", "report-flaky",
		extPacket(extSource{captureID: "cap-r"}), true, 1, now.Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-flaky-1", base.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-other", quote: "q"})
	const url = "https://news.example/story"
	sink := &ctxSink{urls: map[string]string{"cap-r": url, "cap-other": url}, gone: map[string]bool{"cap-r": true}}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("failed capture URL lookup settled used: %v", extVerdicts(got))
	}
	sink.gone = nil
	extEval(t, rt, owner, computer, doc)
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("successful capture URL lookup settled %v, want [used]", got)
	}
}

func TestResearchExternalReportLinkedToOutOfWindowCastIsNotReassigned(t *testing.T) {
	prevWindow := researchExternalInboxWindow
	researchExternalInboxWindow = 3
	defer func() { researchExternalInboxWindow = prevWindow }()
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-link-base", "", types.AuthorUser, now.Add(-40*time.Minute))
	// linked cast is pushed out of the research window by fillers; only
	// cast-visible remains in the window and in the round.
	extCommitCast(t, rt, s, owner, computer, doc, "cast-linked", nil, now.Add(-30*time.Minute))
	extCommitFillerRecords(t, s, owner, computer, deskmanifest.ResearchInbox(doc), deskmanifest.DocumentInbox(doc), 4, now.Add(-25*time.Minute))
	extCommitCast(t, rt, s, owner, computer, doc, "cast-visible", nil, now.Add(-20*time.Minute))
	// The Report carries an explicit parent link to cast-linked (outside the
	// window), even though cast-visible is the only visible Cast in its round.
	raw := extPacket(extSource{captureID: "cap-s", uri: "https://example.org/s"})
	extCommitReport(t, s, owner, computer, doc, "report-linked", raw, true, 1, now.Add(-18*time.Minute))
	extSelfScore(t, rt, owner, computer, doc, "cast-linked", "report-linked", raw, true)
	extRevision(t, s, owner, computer, doc, "rev-link-1", base.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("Report linked to out-of-window Cast was reassigned: %v", extVerdicts(got))
	}
}

func TestResearchExternalInboxWindowFullLeavesCastOpen(t *testing.T) {
	prevWindow := researchExternalInboxWindow
	researchExternalInboxWindow = 2
	defer func() { researchExternalInboxWindow = prevWindow }()
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-win-base", "", types.AuthorUser, now.Add(-40*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-win", "report-win",
		extPacket(extSource{captureID: "cap-s", uri: "https://example.org/s"}), true, 1, now.Add(-30*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-win-1", base.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
	// Fill the texture inbox past the window after the Cast and Report; the
	// oldest visible texture record postdates the Cast, so hidden records may
	// contain an earlier Report of this Cast.
	extCommitFillerRecords(t, s, owner, computer, deskmanifest.DocumentInbox(doc), deskmanifest.ResearchInbox(doc), 3, now.Add(-5*time.Minute))
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("full inbox window settled while an earlier Report may be hidden: %v", extVerdicts(got))
	}
}

func TestResearchExternalNoOpenCastWithReportDoesNothing(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-no-report-base", "", types.AuthorUser, now.Add(-30*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-no-report-1", base.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
	extCommitCast(t, rt, s, owner, computer, doc, "cast-no-report", nil, now.Add(-20*time.Minute))
	reads := 0
	rt.researchDeps = &researchtools.Dependencies{Captures: countingCaptureSink{ctxSink: &ctxSink{urls: map[string]string{}}, reads: &reads}}
	extEval(t, rt, owner, computer, doc)
	if reads != 0 {
		t.Fatalf("evaluation with no Report read %d captures", reads)
	}
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("open Cast with no Report settled: %v", extVerdicts(got))
	}
}

type countingCaptureSink struct {
	*ctxSink
	reads *int
}

func (s countingCaptureSink) ReadCapture(ctx context.Context, id string, from, max int) (json.RawMessage, error) {
	(*s.reads)++
	return s.ctxSink.ReadCapture(ctx, id, from, max)
}

func TestResearchExternalMissingForecastRecordIsRecordedWithoutBrier(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-nofc-base", "", types.AuthorUser, now.Add(-30*time.Minute))
	raw := extPacket(extSource{captureID: "cap-s", uri: "https://example.org/s"})
	extCommitCastWithForecast(t, rt, s, owner, computer, doc, "cast-nofc", nil, now.Add(-20*time.Minute), false)
	extCommitReport(t, s, owner, computer, doc, "report-nofc", raw, true, 1, now.Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-nofc-1", base.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" {
		t.Fatalf("outcomes = %v, want [used]", extVerdicts(outs))
	}
	if outs[0].Forecast != nil || !outs[0].Outcome.ForecastMissing {
		t.Fatalf("missing forecast invented probability or did not record missing: forecast=%+v missing=%v", outs[0].Forecast, outs[0].Outcome.ForecastMissing)
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Used != 1 || sum.BrierScore != -1 {
		t.Fatalf("summary = %+v, want one used cast with no Brier contribution", sum)
	}
}

func TestResearchExternalSelfVerdictFromReportPacketsNotSelfScore(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	now := time.Now().UTC()
	base := extRevision(t, s, owner, computer, doc, "rev-pkt-base", "", types.AuthorUser, now.Add(-30*time.Minute))
	raw := extPacket(extSource{captureID: "cap-s", uri: "https://example.org/s"})
	extCommitCast(t, rt, s, owner, computer, doc, "cast-pkt", nil, now.Add(-20*time.Minute))
	extCommitReport(t, s, owner, computer, doc, "report-pkt", raw, true, 1, now.Add(-20*time.Minute))
	// No self-score record is written: the packet itself decides the self verdict.
	extRevision(t, s, owner, computer, doc, "rev-pkt-1", base.RevisionID, types.AuthorAppAgent, now.Add(-10*time.Minute),
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "q"})
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" || outs[0].Outcome.SelfVerdict != "supported" {
		t.Fatalf("outcomes = %v, want used/supported from packet", extVerdicts(outs))
	}
}

func TestResearchExternalTerminalOutcomeUsedOnFirstCitingRevision(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-1", "report-1", extPacket(extSource{captureID: "cap-1", uri: "https://example.org/a", quote: "quote"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("open cast settled before any later Texture revision: %v", extVerdicts(got))
	}
	extRevision(t, s, owner, computer, doc, "rev-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute), extSource{captureID: "cap-1", uri: "https://example.org/a", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if got := extVerdicts(outs); len(got) != 1 || got[0] != "used" {
		t.Fatalf("external outcomes = %v, want [used]", got)
	}
	if want := "research-external:" + doc + ":cast-1"; outs[0].DecisionID != want {
		t.Fatalf("decision id = %q, want %q (no verdict in the id)", outs[0].DecisionID, want)
	}
	if outs[0].ParentID != learningRecordID(researchGapDecisionID(doc, "cast-1"), types.LearningStrokeForecast) {
		t.Fatalf("parent = %q", outs[0].ParentID)
	}
	if outs[0].Forecast == nil || outs[0].Forecast.Probability != 0.5 {
		t.Fatalf("external record lacks its own forecast probability: %+v", outs[0].Forecast)
	}
	if outs[0].Outcome == nil || outs[0].Outcome.SelfVerdict != "supported" {
		t.Fatalf("external record lacks Research's self verdict: %+v", outs[0].Outcome)
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Used != 1 || sum.Unused != 0 || sum.Supported != 1 || sum.Wasted != 0 {
		t.Fatalf("summary = %+v, want one used cast", sum)
	}
	if sum.Probability != 0.6 || sum.ExpectedQualityGain != 0.6 || sum.BrierScore != 0.25 {
		t.Fatalf("posterior = p %v gain %v brier %v, want 0.6 0.6 0.25", sum.Probability, sum.ExpectedQualityGain, sum.BrierScore)
	}
	if sum.SelfSupportedUnused != 0 || sum.SelfUnsupportedUsed != 0 {
		t.Fatalf("difference counts = %+v", sum)
	}
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 1 {
		t.Fatalf("replay appended outcomes: %d, want 1", len(got))
	}
}

func TestResearchExternalUnusedOnlyAfterFourOrdinaryTextureRevisions(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-u-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-u", "report-u", extPacket(extSource{captureID: "cap-u", uri: "https://example.org/u"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	revs := []string{base.RevisionID}
	for i := 1; i <= 4; i++ {
		rev := extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-u-%d", i), revs[len(revs)-1], types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-20+i*3)*time.Minute))
		revs = append(revs, rev.RevisionID)
		extEval(t, rt, owner, computer, doc)
		got := extOutcomes(t, rt, owner, computer)
		if i < 4 && len(got) != 0 {
			t.Fatalf("after %d Texture revisions: outcomes %v, want none (open)", i, extVerdicts(got))
		}
		if i == 4 {
			if len(got) != 1 || got[0].Outcome.Verdict != "unused" {
				t.Fatalf("after 4 Texture revisions: outcomes %v, want [unused]", extVerdicts(got))
			}
			if want := "research-external:" + doc + ":cast-u"; got[0].DecisionID != want {
				t.Fatalf("decision id = %q, want %q", got[0].DecisionID, want)
			}
		}
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 1 || sum.Unused != 1 || sum.Used != 0 || sum.Wasted != 1 {
		t.Fatalf("after unused: %+v", sum)
	}
	if sum.Probability != 0.4 || sum.ExpectedQualityGain != 0.4 || sum.BrierScore != 0.25 {
		t.Fatalf("after unused: p=%v gain=%v brier=%v, want 0.4 0.4 0.25", sum.Probability, sum.ExpectedQualityGain, sum.BrierScore)
	}
	if sum.SelfSupportedUnused != 1 || sum.SelfUnsupportedUsed != 0 {
		t.Fatalf("difference = %+v, want self-supported-unused 1", sum)
	}
	extRevision(t, s, owner, computer, doc, "rev-u-5", revs[len(revs)-1], types.AuthorAppAgent, time.Now().UTC(), extSource{captureID: "cap-u", uri: "https://example.org/u", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "unused" {
		t.Fatalf("later citing revision changed terminal outcome: %v", got)
	}
}

func TestResearchExternalOwnerEditsAndRevertsAreNotTextureRevisions(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-o-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-own", "report-own", extPacket(extSource{captureID: "cap-own", uri: "https://example.org/own"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	owner1 := extRevision(t, s, owner, computer, doc, "rev-o-1", base.RevisionID, types.AuthorUser, time.Now().UTC().Add(-15*time.Minute), extSource{captureID: "cap-own", uri: "https://example.org/own", quote: "quote"})
	owner2 := extRevision(t, s, owner, computer, doc, "rev-o-2", owner1.RevisionID, types.AuthorUser, time.Now().UTC().Add(-14*time.Minute))
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("owner citation settled the cast: %v", extVerdicts(got))
	}
	prev := owner2.RevisionID
	for i := 1; i <= 4; i++ {
		prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-o-t%d", i), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-10+i)*time.Minute)).RevisionID
		extEval(t, rt, owner, computer, doc)
		got := extOutcomes(t, rt, owner, computer)
		if i < 4 && len(got) != 0 {
			t.Fatalf("after %d Texture revisions: %v, want open", i, extVerdicts(got))
		}
		if i == 4 && (len(got) != 1 || got[0].Outcome.Verdict != "unused") {
			t.Fatalf("after 4 Texture revisions: %v, want [unused]", extVerdicts(got))
		}
	}
}

func TestResearchExternalExcludesCastCaptures(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-c-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReportWithCaptures(t, rt, s, owner, computer, doc, "cast-cap", "report-cap",
		extPacket(extSource{captureID: "cap-cast", uri: "https://example.org/cast"}), true, 1,
		time.Now().UTC().Add(-20*time.Minute), []string{"cap-cast"})
	r1 := extRevision(t, s, owner, computer, doc, "rev-c-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-cast", uri: "https://example.org/cast", quote: "quote"})
	rev := r1.RevisionID
	for i, id := range []string{"rev-c-2", "rev-c-3", "rev-c-4"} {
		rev = extRevision(t, s, owner, computer, doc, id, rev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-8+i)*time.Minute)).RevisionID
		extEval(t, rt, owner, computer, doc)
		if i < 2 {
			if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
				t.Fatalf("Cast-captured source settled early: %v", extVerdicts(got))
			}
		}
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "unused" {
		t.Fatalf("Cast-captured source settled %v, want [unused]", got)
	}
}

func TestResearchExternalOwnerAddedCitationIsNotTextureUse(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-oa-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-oa", "report-oa", extPacket(extSource{captureID: "cap-oa", uri: "https://example.org/oa"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	ownerRev := extRevision(t, s, owner, computer, doc, "rev-oa-owner", base.RevisionID, types.AuthorUser, time.Now().UTC().Add(-15*time.Minute),
		extSource{captureID: "cap-oa", uri: "https://example.org/oa", quote: "owner added"})
	t1 := extRevision(t, s, owner, computer, doc, "rev-oa-t1", ownerRev.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-oa", uri: "https://example.org/oa", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("owner-added citation counted as Texture's use: %v", extVerdicts(got))
	}
	prev := t1.RevisionID
	for i := 1; i <= 3; i++ {
		prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-oa-t%d", i+1), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-8+i)*time.Minute)).RevisionID
		extEval(t, rt, owner, computer, doc)
		if i < 3 {
			if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
				t.Fatalf("settled early after %d later revisions: %v", i, extVerdicts(got))
			}
		}
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "unused" {
		t.Fatalf("owner-added citation settled %v, want [unused]", got)
	}
	// A source the owner added, then removed, then Texture itself introduces
	// is Texture's own introduction.
	rt2, s2, owner2, computer2, doc2 := extSetup(t)
	base2 := extRevision(t, s2, owner2, computer2, doc2, "rev-o2-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt2, s2, owner2, computer2, doc2, "cast-o2", "report-o2", extPacket(extSource{captureID: "cap-o2", uri: "https://example.org/o2"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	o1 := extRevision(t, s2, owner2, computer2, doc2, "rev-o2-owner", base2.RevisionID, types.AuthorUser, time.Now().UTC().Add(-15*time.Minute),
		extSource{captureID: "cap-o2", uri: "https://example.org/o2", quote: "owner"})
	o2 := extRevision(t, s2, owner2, computer2, doc2, "rev-o2-owner-drop", o1.RevisionID, types.AuthorUser, time.Now().UTC().Add(-14*time.Minute))
	tA := extRevision(t, s2, owner2, computer2, doc2, "rev-o2-ta", o2.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute))
	extRevision(t, s2, owner2, computer2, doc2, "rev-o2-tb", tA.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-9*time.Minute),
		extSource{captureID: "cap-o2", uri: "https://example.org/o2", quote: "texture"})
	extEval(t, rt2, owner2, computer2, doc2)
	if got := extVerdicts(extOutcomes(t, rt2, owner2, computer2)); strings.Join(got, ",") != "used" {
		t.Fatalf("Texture's own introduction after owner drop: %v want [used]", got)
	}
}

func TestResearchExternalHostWrittenEvidenceEmbedExcluded(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-embed-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-embed", "report-embed",
		extPacket(extSource{captureID: "cap-s", uri: "https://example.org/s"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	// Host-written evidence embed cites the Report source but is not a Texture turn.
	host := extRevisionWithMeta(t, s, owner, computer, doc, "rev-embed-host", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-15*time.Minute),
		map[string]any{"texture_evidence_embed": map[string]any{"operation_id": "op-1"}},
		extSource{captureID: "cap-s", uri: "https://example.org/s", quote: "host"})
	extEval(t, rt, owner, computer, doc)
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("host-written evidence embed counted as use: %v", extVerdicts(got))
	}
	prev := host.RevisionID
	for i := 1; i <= 4; i++ {
		prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-embed-t%d", i), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-10+i)*time.Minute)).RevisionID
		extEval(t, rt, owner, computer, doc)
		if i < 4 {
			if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
				t.Fatalf("settled early after %d ordinary revisions: %v", i, extVerdicts(got))
			}
		}
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "unused" {
		t.Fatalf("evidence embed and four ordinary revisions settled %v, want [unused]", got)
	}
}

func TestResearchExternalMatchKeysCaptureURLAndAnotherCapture(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	rt.researchDeps = &researchtools.Dependencies{Captures: &ctxSink{urls: map[string]string{"cap-r": "https://news.example/story"}}}
	base := extRevision(t, s, owner, computer, doc, "rev-url-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-url", "report-url",
		extPacket(extSource{captureID: "cap-r"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-url-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-other", uri: "https://news.example/story/#frag", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("same page by stored capture URL under another capture settled %v, want [used]", got)
	}
	rt2, s2, owner2, computer2, doc2 := extSetup(t)
	base2 := extRevision(t, s2, owner2, computer2, doc2, "rev-uri-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt2, s2, owner2, computer2, doc2, "cast-uri", "report-uri",
		extPacket(extSource{uri: "https://Example.org/story/?ref=1#frag"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s2, owner2, computer2, doc2, "rev-uri-1", base2.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-uri", uri: "https://Example.org/story/?ref=1/#frag", quote: "quote"})
	extEval(t, rt2, owner2, computer2, doc2)
	if got := extVerdicts(extOutcomes(t, rt2, owner2, computer2)); strings.Join(got, ",") != "used" {
		t.Fatalf("normalized URI match settled %v, want [used]", got)
	}
}

func TestResearchExternalTwoCastsOneRoundAttributedBySelfLink(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-two-base", "", types.AuthorUser, time.Now().UTC().Add(-40*time.Minute))
	at := time.Now().UTC().Add(-20 * time.Minute)
	extCastReport(t, rt, s, owner, computer, doc, "cast-a", "report-a", extPacket(extSource{captureID: "cap-a", uri: "https://example.org/a"}), false, 1, at)
	extCastReport(t, rt, s, owner, computer, doc, "cast-b", "report-b", extPacket(extSource{captureID: "cap-b", uri: "https://example.org/b"}), true, 1, at.Add(time.Second))
	r1 := extRevision(t, s, owner, computer, doc, "rev-two-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-a", uri: "https://example.org/a", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	byCast := map[string]string{}
	for _, rec := range extOutcomes(t, rt, owner, computer) {
		for _, c := range []string{"cast-a", "cast-b"} {
			if rec.DecisionID == "research-external:"+doc+":"+c {
				byCast[c] = rec.Outcome.Verdict
			}
		}
	}
	if byCast["cast-a"] != "used" {
		t.Fatalf("cast-a = %q, want used; all = %v", byCast["cast-a"], byCast)
	}
	if _, ok := byCast["cast-b"]; ok {
		t.Fatalf("cast-b settled early: %v", byCast)
	}
	prev := r1.RevisionID
	for i := 1; i <= 3; i++ {
		prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-two-%d", i+1), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-8+i)*time.Minute)).RevisionID
		extEval(t, rt, owner, computer, doc)
	}
	byCast = map[string]string{}
	for _, rec := range extOutcomes(t, rt, owner, computer) {
		for _, c := range []string{"cast-a", "cast-b"} {
			if rec.DecisionID == "research-external:"+doc+":"+c {
				byCast[c] = rec.Outcome.Verdict
			}
		}
	}
	if byCast["cast-a"] != "used" || byCast["cast-b"] != "unused" {
		t.Fatalf("per-cast verdicts = %v, want cast-a used cast-b unused", byCast)
	}
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 2 || sum.Used != 1 || sum.Unused != 1 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestResearchExternalSourceBroughtByTwoCastsCreditsBoth(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-sh-base", "", types.AuthorUser, time.Now().UTC().Add(-40*time.Minute))
	at := time.Now().UTC().Add(-20 * time.Minute)
	extCastReport(t, rt, s, owner, computer, doc, "cast-s1", "report-s1", extPacket(extSource{captureID: "cap-shared", uri: "https://example.org/shared"}), false, 1, at)
	extCastReport(t, rt, s, owner, computer, doc, "cast-s2", "report-s2", extPacket(extSource{captureID: "cap-shared", uri: "https://example.org/shared"}), false, 1, at.Add(time.Second))
	extRevision(t, s, owner, computer, doc, "rev-sh-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-shared", uri: "https://example.org/shared", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if got := extVerdicts(outs); len(got) != 2 || got[0] != "used" || got[1] != "used" {
		t.Fatalf("two Casts bringing one source: outcomes %v, want both used", got)
	}
	if sum := extSummary(t, rt, owner, computer); sum.Total != 2 || sum.Used != 2 {
		t.Fatalf("summary = %+v, want both used", sum)
	}
}

func TestResearchExternalInterimAndFinalAndSelfVerdictAnyReport(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-mix-base", "", types.AuthorUser, time.Now().UTC().Add(-40*time.Minute))
	at := time.Now().UTC().Add(-25 * time.Minute)
	extCommitCast(t, rt, s, owner, computer, doc, "cast-mix", nil, at)
	interimPacket := extPacket(extSource{captureID: "cap-mix", uri: "https://example.org/mix"})
	finalPacket := `{"summary":"done","claims":[],"sources":[],"work_disposition":"completed"}`
	extCommitReport(t, s, owner, computer, doc, "report-interim", interimPacket, false, 1, at)
	extSelfScore(t, rt, owner, computer, doc, "cast-mix", "report-interim", interimPacket, false)
	extCommitReport(t, s, owner, computer, doc, "report-final", finalPacket, true, 1, at.Add(time.Second))
	extSelfScore(t, rt, owner, computer, doc, "cast-mix", "report-final", finalPacket, true)
	extRevision(t, s, owner, computer, doc, "rev-mix-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-mix", uri: "https://example.org/mix", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" {
		t.Fatalf("outcomes = %v, want one used", extVerdicts(outs))
	}
	if outs[0].Outcome.SelfVerdict != "supported" {
		t.Fatalf("self verdict = %q, want supported from interim Report, final no-claims must not erase it", outs[0].Outcome.SelfVerdict)
	}
	if outs[0].Outcome.NewClaims != 1 {
		t.Fatalf("self claims = %d, want max 1 from interim", outs[0].Outcome.NewClaims)
	}
	if sum := extSummary(t, rt, owner, computer); sum.Total != 1 || sum.Used != 1 || sum.SelfSupportedUnused != 0 || sum.SelfUnsupportedUsed != 0 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestResearchExternalMalformedPacketYieldsNoVerdictAndParsedEmptySettlesUnused(t *testing.T) {
	t.Run("malformed packet", func(t *testing.T) {
		rt, s, owner, computer, doc := extSetup(t)
		base := extRevision(t, s, owner, computer, doc, "rev-mal-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
		extCastReport(t, rt, s, owner, computer, doc, "cast-mal", "report-mal", "not json at all", true, 1, time.Now().UTC().Add(-20*time.Minute))
		prev := base.RevisionID
		for i := 1; i <= 4; i++ {
			prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-mal-%d", i), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-15+i*3)*time.Minute)).RevisionID
		}
		extEval(t, rt, owner, computer, doc)
		if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
			t.Fatalf("malformed packet yielded verdicts %v, want none", extVerdicts(got))
		}
		if sum := extSummary(t, rt, owner, computer); sum.Total != 0 {
			t.Fatalf("malformed packet moved summary: %+v", sum)
		}
	})
	t.Run("empty packet string", func(t *testing.T) {
		rt, s, owner, computer, doc := extSetup(t)
		base := extRevision(t, s, owner, computer, doc, "rev-empty-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
		extCastReport(t, rt, s, owner, computer, doc, "cast-empty", "report-empty", "", true, 1, time.Now().UTC().Add(-20*time.Minute))
		prev := base.RevisionID
		for i := 1; i <= 4; i++ {
			prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-empty-%d", i), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-15+i*3)*time.Minute)).RevisionID
		}
		extEval(t, rt, owner, computer, doc)
		if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
			t.Fatalf("empty packet yielded verdicts %v, want none", extVerdicts(got))
		}
	})
	t.Run("parsed with no sources", func(t *testing.T) {
		rt, s, owner, computer, doc := extSetup(t)
		base := extRevision(t, s, owner, computer, doc, "rev-none-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
		extCastReport(t, rt, s, owner, computer, doc, "cast-none", "report-none", extPacketNoClaims(), true, 1, time.Now().UTC().Add(-20*time.Minute))
		prev := base.RevisionID
		for i := 1; i <= 4; i++ {
			prev = extRevision(t, s, owner, computer, doc, fmt.Sprintf("rev-none-%d", i), prev, types.AuthorAppAgent, time.Now().UTC().Add(time.Duration(-15+i*3)*time.Minute)).RevisionID
			extEval(t, rt, owner, computer, doc)
			got := extOutcomes(t, rt, owner, computer)
			if i < 4 && len(got) != 0 {
				t.Fatalf("parsed no-sources settled before 4 revisions: %v", extVerdicts(got))
			}
			if i == 4 && (len(got) != 1 || got[0].Outcome.Verdict != "unused") {
				t.Fatalf("parsed no-sources after 4 revisions = %v, want [unused]", extVerdicts(got))
			}
		}
	})
}

func TestResearchExternalReportVisibleBeforeSelfScoreAndRestart(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-vis-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	at := time.Now().UTC().Add(-20 * time.Minute)
	extCommitCast(t, rt, s, owner, computer, doc, "cast-vis", nil, at)
	raw := extPacket(extSource{captureID: "cap-vis", uri: "https://example.org/vis"})
	extCommitReport(t, s, owner, computer, doc, "report-vis", raw, true, 1, at)
	extRevision(t, s, owner, computer, doc, "rev-vis-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-vis", uri: "https://example.org/vis", quote: "quote"})
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" {
		t.Fatalf("first citing revision with no self-score yet = %v, want [used]", extVerdicts(outs))
	}
	if outs[0].Outcome.SelfVerdict != "supported" {
		t.Fatalf("self verdict = %q, want supported from packet without self-score", outs[0].Outcome.SelfVerdict)
	}
	rt2, s2, owner2, computer2, doc2 := extSetup(t)
	base2 := extRevision(t, s2, owner2, computer2, doc2, "rev-rst-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt2, s2, owner2, computer2, doc2, "cast-rst", "report-rst", extPacket(extSource{captureID: "cap-rst", uri: "https://example.org/rst"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	rA := extRevision(t, s2, owner2, computer2, doc2, "rev-rst-1", base2.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-rst", uri: "https://example.org/rst", quote: "quote"})
	_ = extRevision(t, s2, owner2, computer2, doc2, "rev-rst-2", rA.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-5*time.Minute),
		extSource{captureID: "cap-rst", uri: "https://example.org/rst", quote: "quote"})
	peer := testPeerRuntime(t, rt2, s2)
	extRevision(t, s2, owner2, computer2, doc2, "rev-rst-3", "rev-rst-2", types.AuthorAppAgent, time.Now().UTC())
	peer.ScheduleResearchExternalScore(owner2, computer2, doc2, "run-restart")
	peer.WaitResearchExternalScores()
	got := extOutcomes(t, peer, owner2, computer2)
	if len(got) != 1 || got[0].Outcome.Verdict != "used" {
		t.Fatalf("cold runtime after restart = %v, want [used] from earlier introducing revision", extVerdicts(got))
	}
	if sum := extSummary(t, peer, owner2, computer2); sum.Total != 1 || sum.Used != 1 {
		t.Fatalf("cold summary = %+v", sum)
	}
}

func TestResearchExternalRetryOfEvaluationAndConcurrentRace(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-race-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-race", "report-race", extPacket(extSource{captureID: "cap-race", uri: "https://example.org/race"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-race-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-race", uri: "https://example.org/race", quote: "quote"})
	peer := testPeerRuntime(t, rt, s)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, r := range []*Runtime{rt, peer} {
		wg.Add(1)
		go func(r *Runtime) {
			defer wg.Done()
			errs <- r.settleResearchExternalStory(context.Background(), owner, computer, doc, "run-race")
		}(r)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent settle error: %v", err)
		}
	}
	extEval(t, rt, owner, computer, doc)
	outs := extOutcomes(t, rt, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" {
		t.Fatalf("concurrent/retry outcomes = %v, want exactly one used", extVerdicts(outs))
	}
	for _, r := range []*Runtime{rt, peer} {
		r.resetRouterLearningCacheForTest()
		if sum := extSummary(t, r, owner, computer); sum.Total != 1 || sum.Used != 1 {
			t.Fatalf("summary after cold fold = %+v, want one used", sum)
		}
	}
	rec := LearningRecord{
		Version: types.LearningVersion, DecisionID: "research-external:" + doc + ":cast-race",
		Stroke: types.LearningStrokeOutcome, Desk: deskmanifest.DocumentCustodianName(),
		SubjectRef: "story:" + doc, Action: "cast_research",
		Forecast: &LearningForecast{Action: "cast_research", Probability: 0.5},
		Outcome:  &LearningOutcome{Verdict: "unused", StoryDoc: doc, SelfVerdict: "supported"},
	}
	if err := rt.appendLearningRecord(context.Background(), owner, computer, rec); err != nil {
		t.Fatalf("opposite terminal write: %v", err)
	}
	rt.resetRouterLearningCacheForTest()
	if sum := extSummary(t, rt, owner, computer); sum.Total != 1 || sum.Used != 1 || sum.Unused != 0 {
		t.Fatalf("opposite terminal write changed outcome: %+v", sum)
	}
}

func TestResearchExternalFoldDedupeAndNoEviction(t *testing.T) {
	f := &researchGapFold{}
	var firstID string
	var first LearningRecord
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("learning:research-external:doc:cast-%d:outcome", i)
		rec := LearningRecord{
			Version: types.LearningVersion, DecisionID: fmt.Sprintf("research-external:doc:cast-%d", i),
			Stroke: types.LearningStrokeOutcome, Desk: deskmanifest.DocumentCustodianName(),
			SubjectRef: "story:doc", Action: "cast_research",
			Forecast: &LearningForecast{Action: "cast_research", Probability: 0.5},
			Outcome:  &LearningOutcome{Verdict: "used", Success: true, StoryDoc: "doc", SelfVerdict: "supported", NewClaims: 1},
		}
		if i == 0 {
			firstID, first = id, rec
		}
		f.note(id, rec)
	}
	if f.totals.total != 300 || f.totals.used != 300 || f.totals.selfClaims != 300 {
		t.Fatalf("fold totals after 300 = %+v", f.totals)
	}
	f.note(firstID, first)
	if f.totals.total != 300 || f.totals.used != 300 || f.totals.selfClaims != 300 {
		t.Fatalf("re-noted external record double counted: %+v", f.totals)
	}
}

func TestResearchExternalSelfOnlyHistoryNotCounted(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	ctx := context.Background()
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
	_ = s
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 0 || sum.Used != 0 || sum.Unused != 0 || sum.Supported != 0 || sum.Wasted != 0 ||
		sum.TotalNewClaims != 0 || sum.TotalNewOrigins != 0 || sum.Probability != 0.5 || sum.ExpectedQualityGain != 0.5 || sum.BrierScore != -1 {
		t.Fatalf("old self-only history counted: %+v", sum)
	}
	if text := researchTrackRecordText(deskmanifest.DocumentCustodianName(), sum); text != "" {
		t.Fatalf("empty history carried a track record: %q", text)
	}
}

func TestResearchExternalSummaryDifferenceAndTrackRecord(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-d-base", "", types.AuthorUser, time.Now().UTC().Add(-60*time.Minute))
	at := time.Now().UTC().Add(-40 * time.Minute)
	extCastReport(t, rt, s, owner, computer, doc, "cast-d1", "report-d1",
		extPacket(extSource{captureID: "cap-d1", uri: "https://example.org/d1"}), true, 1, at)
	extCastReport(t, rt, s, owner, computer, doc, "cast-d2", "report-d2",
		extPacket(extSource{captureID: "cap-d2", uri: "https://example.org/d2"}), true, 2, at)
	extCastReport(t, rt, s, owner, computer, doc, "cast-d3", "report-d3",
		`{"summary":"found","claims":[],"sources":[{"source_id":"s1","target":{"kind":"web_url","uri":"https://example.org/d3","capture_id":"cap-d3"}}]}`,
		true, 3, at)
	r1 := extRevision(t, s, owner, computer, doc, "rev-d-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-30*time.Minute),
		extSource{captureID: "cap-d1", uri: "https://example.org/d1", quote: "q"},
		extSource{captureID: "cap-d3", uri: "https://example.org/d3", quote: "q"})
	r2 := extRevision(t, s, owner, computer, doc, "rev-d-2", r1.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-20*time.Minute))
	r3 := extRevision(t, s, owner, computer, doc, "rev-d-3", r2.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-15*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-d-4", r3.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute))
	extEval(t, rt, owner, computer, doc)
	sum := extSummary(t, rt, owner, computer)
	if sum.Total != 3 || sum.Used != 2 || sum.Unused != 1 || sum.SelfSupportedUnused != 1 || sum.SelfUnsupportedUsed != 1 {
		t.Fatalf("difference summary = %+v, want 3 settled, 2 used, 1 unused, 1 each difference", sum)
	}
	if sum.TotalNewClaims != 2 {
		t.Fatalf("self claims total = %d, want 2 (d1+d2; d3 has no claims)", sum.TotalNewClaims)
	}
	for _, desk := range []string{deskmanifest.DocumentCustodianName(), deskmanifest.ResearcherName()} {
		text := researchTrackRecordText(desk, sum)
		for _, want := range []string{"2/3", "used=2", "unused=1", "self score called 1 supported casts that the story did not use", "called 1 casts unsupported that the story did use"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s track record lacks %q: %q", desk, want, text)
			}
		}
		for _, unwanted := range []string{"pending", "independent origin", "example.org", "cap-d", "doc-ext", "cast-d", "a claim"} {
			if strings.Contains(text, unwanted) {
				t.Fatalf("%s track record carries %q: %q", desk, unwanted, text)
			}
		}
	}
}

func TestResearchExternalSettlementDoesNotListLearningInboxOrUseFold(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-nofold-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-nofold", "report-nofold", extPacket(extSource{captureID: "cap-nf", uri: "https://example.org/nf"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-nofold-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-nf", uri: "https://example.org/nf", quote: "q"})
	var listed []string
	rt.routerLearningListHook = func(kind string) { listed = append(listed, kind) }
	rt.resetRouterLearningCacheForTest()
	if err := rt.settleResearchExternalStory(context.Background(), owner, computer, doc, "run-nofold"); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("settlement listed learning inboxes %v; must read only story inboxes by index", listed)
	}
	if cold, _, _ := rt.routerLearningCacheStatsForTest(); cold != 0 {
		t.Fatalf("settlement cold-loaded the learning fold %d times", cold)
	}
	rt.routerLearningListHook = nil
	outs := extOutcomes(t, rt, owner, computer)
	if len(outs) != 1 || outs[0].Outcome.Verdict != "used" {
		t.Fatalf("outcomes = %v, want [used]", extVerdicts(outs))
	}
}
