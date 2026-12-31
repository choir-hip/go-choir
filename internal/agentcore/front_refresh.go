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

func (rt *Runtime) refreshStaleFront(ctx context.Context, o, c string, now time.Time) (string, error) {
	ctx = newsKernelReader(ctx)
	const desk = deskmanifest.FrontInbox
	host := newsHost(desk)
	at, err := rt.store.ReaderCursor(ctx, o, c, host, host)
	if err != nil || at == 0 {
		return "no_host_cursor", err
	}
	if head, err := rt.store.InboxHead(ctx, o, c, host); err != nil || head != at {
		return "pending_export", err
	}
	head, err := rt.store.InboxHead(ctx, o, c, desk)
	if err != nil || head == 0 {
		return "empty_inbox", err
	}
	// A refresh adds no evidence. Even a new edition retaining old pins or
	// a crash closure must wait for another real Beat assignment.
	tail, err := rt.store.ListInboxRecords(ctx, o, c, desk, head-1, head)
	if err != nil || len(tail) != 1 || !trustedNewsAssignment(tail[0], desk) || tail[0].SubjectRefs["nomination_ref"] == "" {
		return "no_nomination_tail", err
	}
	if open, err := rt.store.OpenRoundBetween(ctx, o, c, host, desk); err != nil || open != nil {
		return "open_round", err
	}
	prior, err := rt.lastNewsHistory(ctx, o, c, desk, at, newsDecisions, nil)
	if err != nil || prior == nil {
		return "no_decision", err
	}
	// The last accepted reply must have answered this nomination round.
	// An interrupted or rejected round cannot borrow an earlier decision.
	if prior.Round != tail[0].Round || prior.ConversationID != tail[0].ConversationID {
		return "unanswered", nil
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
			return "pin_read", err
		}
		if s.revisedAt.IsZero() || now.Sub(s.revisedAt) <= frontStoryAge {
			return "fresh", nil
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
	key := frontSearchKey{head: head, cursor: at, tail: tail[0].RecordID, prior: prior.RecordID, newest: newest}
	evidence, err := rt.searchFront([2]string{o, c}, key, now, func() (string, time.Time, error) {
		var evidence string
		var due time.Time
		err := rt.walkActiveNominations(ctx, o, c, desk, head, 0, nil, func(n liveNomination, _ types.BeatNomination, _ types.LabelSet) bool {
			revised := n.story.revisedAt
			if omitted[n.story.PublicationID] || !revised.After(newest) || now.Sub(revised) > frontStoryAge {
				return true
			}
			if revised.After(now) {
				if due.IsZero() || revised.Before(due) {
					due = revised
				}
				return true
			}
			evidence = n.ref
			return false
		})
		return evidence, due, err
	})
	if err != nil || evidence == "" {
		return "no_evidence", err
	}
	if h, err := rt.store.InboxHead(ctx, o, c, desk); err != nil || h != head {
		return "desk_changed", err
	}
	if h, err := rt.store.InboxHead(ctx, o, c, host); err != nil || h != at {
		return "host_changed", err
	}
	id := "front-refresh:" + newsDigest([]string{o, c, prior.RecordID, evidence})
	cast := newsAssignment(c, desk, id, map[string]string{
		"previous_front_ref":   prior.RecordID,
		"refresh_evidence_ref": evidence,
	}, []string{prior.RecordID, evidence})
	// Fence the accepted predecessor in the same transaction, without
	// consuming a host report or advancing the editor's cursor.
	return "cast", rt.commitNews(ctx, types.CommitInboxRecordsRequest{
		OwnerID: o, ComputerID: c, CommandID: id,
		Records: []types.CommitmentRecord{cast},
		Cursor:  &types.InboxCursorAdvance{ReaderAgentID: host, Inbox: host, ExpectedSeq: at, Seq: at},
	})
}

type frontSearchKey struct {
	head, cursor int64
	tail, prior  string
	newest       time.Time
}
type emptyFrontSearch struct {
	key          frontSearchKey
	checked, due time.Time
}

// A completed negative search exhausts this answered round. A new
// nomination or decision changes the key. An old revision only ages out,
// but a future timestamp can become eligible without another assignment.
func (rt *Runtime) searchFront(scope [2]string, key frontSearchKey, now time.Time, scan func() (string, time.Time, error)) (string, error) {
	if v, ok := rt.frontEmptySearches.Load(scope); ok {
		miss := v.(emptyFrontSearch)
		if miss.key == key && !now.Before(miss.checked) && (miss.due.IsZero() || now.Before(miss.due)) {
			return "", nil
		}
	}
	ref, due, err := scan()
	if err == nil && ref == "" {
		rt.frontEmptySearches.Store(scope, emptyFrontSearch{key, now, due})
	}
	return ref, err
}
