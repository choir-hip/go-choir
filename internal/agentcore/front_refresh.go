package agentcore

import (
	"context"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Match scripts/check-live-paper-health's strict age boundary. The guest
// knows the creation time of the exact acknowledged revision, not Store B's
// publication clock. This is a reason to ask the editor, never to publish.
const frontStoryAge = 90 * time.Minute

func (rt *Runtime) refreshStaleFront(ctx context.Context, o, c string, now time.Time) error {
	ctx = newsKernelReader(ctx)
	const desk = deskmanifest.FrontInbox
	host := newsHost(desk)
	at, err := rt.store.ReaderCursor(ctx, o, c, host, host)
	if err != nil || at == 0 {
		return err
	}
	if head, err := rt.store.InboxHead(ctx, o, c, host); err != nil || head != at {
		return err
	}
	head, err := rt.store.InboxHead(ctx, o, c, desk)
	if err != nil || head == 0 {
		return err
	}
	// A refresh adds no evidence. Even a new edition retaining old pins or
	// a crash closure must wait for another real Beat assignment.
	tail, err := rt.store.ListInboxRecords(ctx, o, c, desk, head-1, head)
	if err != nil || len(tail) != 1 || !trustedNewsAssignment(tail[0], desk) || tail[0].SubjectRefs["nomination_ref"] == "" {
		return err
	}
	if open, err := rt.store.OpenRoundBetween(ctx, o, c, host, desk); err != nil || open != nil {
		return err
	}
	prior, err := rt.lastNewsDecision(ctx, o, c, desk, at, false)
	if err != nil || prior == nil {
		return err
	}
	// The last accepted reply must have answered this nomination round.
	// An interrupted or rejected round cannot borrow an earlier decision.
	if prior.Round != tail[0].Round || prior.ConversationID != tail[0].ConversationID {
		return nil
	}
	var newest time.Time
	for _, e := range prior.Report.FrontDecision.Entries {
		s, err := rt.publishedPin(ctx, o, c, e.BeatSlug, e)
		if isPermanentNewsError(err) {
			// A retired pin contributes no freshness. Even an entirely retired
			// edition keeps its predecessor identity for the next editor reply.
			continue
		}
		if err != nil {
			return err
		}
		if s.revisedAt.IsZero() || now.Sub(s.revisedAt) <= frontStoryAge {
			return nil
		}
		if s.revisedAt.After(newest) {
			newest = s.revisedAt
		}
	}
	omitted := make(map[string]bool)
	for _, omission := range prior.Report.FrontDecision.Omissions {
		omitted[omission.PublicationID] = true
	}
	// Stop on the first witness. Do not order the candidates or put any
	// candidate in the brief. The desk reads the same fold through its frame.
	var evidence string
	err = rt.walkActiveNominations(ctx, o, c, desk, head, 0, nil, func(n liveNomination, _ types.BeatNomination, _ types.LabelSet) bool {
		if omitted[n.story.PublicationID] || !n.story.revisedAt.After(newest) ||
			n.story.revisedAt.After(now) || now.Sub(n.story.revisedAt) > frontStoryAge {
			return true
		}
		evidence = n.ref
		return false
	})
	if err != nil || evidence == "" {
		return err
	}
	if h, err := rt.store.InboxHead(ctx, o, c, desk); err != nil || h != head {
		return err
	}
	if h, err := rt.store.InboxHead(ctx, o, c, host); err != nil || h != at {
		return err
	}
	id := "front-refresh:" + newsDigest([]string{o, c, prior.RecordID, evidence})
	cast := newsAssignment(c, desk, id, map[string]string{
		"previous_front_ref":   prior.RecordID,
		"refresh_evidence_ref": evidence,
	}, []string{prior.RecordID, evidence})
	// Fence the accepted predecessor in the same transaction, without
	// consuming a host report or advancing the editor's cursor.
	return rt.commitNews(ctx, types.CommitInboxRecordsRequest{
		OwnerID: o, ComputerID: c, CommandID: id,
		Records: []types.CommitmentRecord{cast},
		Cursor:  &types.InboxCursorAdvance{ReaderAgentID: host, Inbox: host, ExpectedSeq: at, Seq: at},
	})
}
