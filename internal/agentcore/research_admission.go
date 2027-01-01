package agentcore

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// AdmitResearchReport is the admitter's single-record delivery boundary.
// The wake is in the report's transaction. A retry reuses the immutable
// report and deterministic action IDs, without replaying a research turn.
func (rt *Runtime) AdmitResearchReport(ctx context.Context, o, c, id string) error {
	ctx = withKernelReader(ctx)
	rec, err := rt.store.GetCommitmentRecord(ctx, o, c, id)
	if err != nil {
		return err
	}
	requester := deskmanifest.AdmitterInbox(o)
	return rt.admitResearchRecord(ctx, o, c, rec, requester, requester, false)
}

func (rt *Runtime) admitResearchRecord(ctx context.Context, o, c string, rec *types.CommitmentRecord, requester, assignAgentID string, legacy bool) error {
	if rec == nil || !rec.Final || rec.Inbox != requester ||
		rec.Report == nil || rec.Report.Recommendation == nil ||
		rec.EmitterKind != types.CommitmentEmitterAgent || rec.Provenance.AgentID != rec.SenderInbox ||
		rec.Provenance.Origin != types.OriginDeskRun || hasNonCaptureOwnerPrivate(rec.Provenance.Labels) {
		return nil
	}
	rm := types.NormalizeResearchSubbeatRecommendation(*rec.Report.Recommendation)
	slug, ok := deskmanifest.ResearchSubbeatOfInbox(rec.SenderInbox)
	assignID := types.SubbeatResearchAssignmentRecordID(slug, rm.AssignmentID)
	if !ok || rm.Subbeat != slug || types.ValidateResearchSubbeatRecommendation(rm) != nil ||
		(!legacy && rec.ParentID != assignID) || (legacy && rec.ParentID != "" && rec.ParentID != assignID) ||
		len(rec.Report.Claims) == 0 || len(rec.Report.Sources) == 0 {
		return nil
	}
	assignment, err := rt.store.GetCommitmentRecord(ctx, o, c, assignID)
	if err != nil {
		return err
	}
	if assignment == nil || !assignment.IsCast() || assignment.Inbox != rec.SenderInbox ||
		assignment.SenderInbox != requester || assignment.Provenance.AgentID != assignAgentID ||
		assignment.Provenance.Origin != types.OriginSystem ||
		assignment.Round != rec.Round || assignment.ConversationID != rec.ConversationID {
		return nil
	}
	a, ok := researchSubbeatAssignmentOfRecord(*assignment)
	if !ok || a.AssignmentID != rm.AssignmentID || a.Subbeat != slug {
		return nil
	}
	packet := types.SourcePacket{Sources: rec.Report.Sources}
	for _, claim := range rec.Report.Claims {
		packet.Claims = append(packet.Claims, types.CoagentPacketClaim{Text: claim.Text, SourceIDs: claim.Sources})
	}
	if validateSubbeatPacketCitations(packet) != nil {
		return nil
	}
	if err := rt.commitSubbeatClaims(ctx, o, c, rec); err != nil {
		return err
	}
	switch rm.Action {
	case types.ResearchSubbeatActionHold:
		return nil
	case types.ResearchSubbeatActionNew:
		_, _, err = rt.openStoryFromSubbeatResearch(ctx, o, c, slug, *assignment, a, *rec, rm)
	case types.ResearchSubbeatActionExisting:
		_, err = rt.feedStoryFromSubbeatResearch(ctx, o, c, slug, *assignment, a, *rec, rm)
	default:
		return nil
	}
	if errors.Is(err, errSubbeatNoPublicCaptures) || errors.Is(err, errSubbeatInvalidStoryTarget) || errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var out captureOutcomes
	if err := rt.observeCaptureAction(ctx, o, c, a, *rec, rm, &out); err != nil {
		return err
	}
	if m := out.metrics; m.Samples > 0 {
		m.JevBrier /= float64(m.Samples)
		return rt.AssignCaptureLearning(ctx, o, c, m, out.cutoff)
	}
	return nil
}

// legacyResearchSubbeatHostAgentID is the pre-cutover provenance agent written
// on retired research-host:<slug> assignments (upgrade drain only).
const legacyResearchSubbeatHostAgentID = "host:research-subbeat"

// DrainLegacyResearchHostInbox admits unread pre-cutover final reports sitting
// in a retired research-host:<slug> inbox across a live upgrade so in-flight
// committed recommendations are never silently dropped. New sends to
// research-host:* are refused by ResolveAddress; once drained (head <= cur),
// this returns nil without writing.
func (rt *Runtime) DrainLegacyResearchHostInbox(ctx context.Context, ownerID, computerID, hostInbox string) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("legacy research host drain: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	hostInbox = strings.TrimSpace(hostInbox)
	slug, ok := deskmanifest.LegacyResearchHostOfInbox(hostInbox)
	if !ok {
		return nil
	}
	kctx := withKernelReader(ctx)
	after, err := rt.store.ReaderCursor(kctx, ownerID, computerID, hostInbox, hostInbox)
	if err != nil {
		return fmt.Errorf("legacy research host drain: read cursor %s: %w", hostInbox, err)
	}
	head, err := rt.store.InboxHead(kctx, ownerID, computerID, hostInbox)
	if err != nil {
		return fmt.Errorf("legacy research host drain: read head %s: %w", hostInbox, err)
	}
	if head <= after {
		return nil
	}
	const batchSize = 64
	const maxBatches = 16
	for batch := 0; batch < maxBatches && after < head; batch++ {
		through := after + batchSize
		if through > head {
			through = head
		}
		recs, err := rt.store.ListInboxRecords(kctx, ownerID, computerID, hostInbox, after, through)
		if err != nil {
			return fmt.Errorf("legacy research host drain: list %s: %w", hostInbox, err)
		}
		lastSeq := through
		for i := range recs {
			rec := recs[i]
			if rec.InboxSeq > lastSeq {
				lastSeq = rec.InboxSeq
			}
			if err := rt.admitResearchRecord(kctx, ownerID, computerID, &rec, hostInbox, legacyResearchSubbeatHostAgentID, true); err != nil {
				return fmt.Errorf("legacy research host drain: admit %s: %w", rec.RecordID, err)
			}
		}
		if lastSeq <= after {
			break
		}
		curReq := types.CommitInboxRecordsRequest{
			OwnerID:    ownerID,
			ComputerID: computerID,
			CommandID:  fmt.Sprintf("legacy-research-host-cursor:%s:%d", slug, lastSeq),
			Cursor:     &types.InboxCursorAdvance{ReaderAgentID: hostInbox, Inbox: hostInbox, ExpectedSeq: after, Seq: lastSeq},
		}
		digest, err := store.ComputeCommitInboxRecordsDigest(curReq)
		if err != nil {
			return fmt.Errorf("legacy research host drain: digest cursor %s: %w", hostInbox, err)
		}
		curReq.CommandDigest = digest
		if _, err := rt.store.CommitInboxRecords(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), curReq); err != nil {
			return fmt.Errorf("legacy research host drain: advance cursor %s: %w", hostInbox, err)
		}
		after = lastSeq
	}
	if after < head {
		return fmt.Errorf("legacy research host drain %s: partial drain %d/%d (requeue remaining)", hostInbox, after, head)
	}
	return nil
}

// Use the sender's scoped conversation, never a window of unrelated
// admitter traffic. The retired address is a read-only historical prefix.
func (rt *Runtime) subbeatReports(ctx context.Context, o, c, slug string) ([]types.CommitmentRecord, error) {
	ctx = withKernelReader(ctx)
	desk := deskmanifest.ResearchSubbeatInbox(slug)
	rows, err := rt.store.RecentResearchReports(ctx, o, c, desk)
	if err != nil || len(rows) >= 100 {
		return rows, err
	}
	legacy, _, err := rt.newestInboxRecords(ctx, o, c, deskmanifest.ResearchSubbeatHostInbox(slug), 100-int64(len(rows)))
	if err != nil {
		return nil, err
	}
	return append(legacy, rows...), nil
}
