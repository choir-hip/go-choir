package store

import (
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestInboxLegacyCrashMixedHeads(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	seedOpenRounds(t, s, 1)
	for _, slug := range []string{"sports", "science", "health"} {
		from, to := deskmanifest.ResearchSubbeatHostInbox(slug), deskmanifest.ResearchSubbeatInbox(slug)
		id := types.InboxConversationID(from, to)
		if slug != "science" {
			mustCommitInbox(t, s, slug, nil, inboxCast(slug, from, to, types.CommitmentCast{}))
		}
		if slug == "health" {
			continue
		}
		h, err := loadInboxCached[types.ConversationHead](ctx, s, ogKindConversationHead, inboxTestOwner, inboxTestComputer, id)
		if err != nil {
			t.Fatal(err)
		}
		h.value = types.ConversationHead{ConversationID: id, Round: 1, Open: true, CasterInbox: from, RecipientInbox: to}
		obj, _, err := h.write(ogKindConversationHead, inboxTestOwner, inboxTestComputer, map[string]any{"conversation_id": id}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ogStore.PutObject(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	// Scoped readers recover only their own index and fail closed on a
	// missing Cast. Neither read should rewrite the underlying legacy head.
	sports, err := s.PendingRounds(ctx, inboxTestOwner, inboxTestComputer, deskmanifest.ResearchSubbeatInbox("sports"), false)
	if err != nil || len(sports) != 1 || sports[0].PendingCasts["sports"] != 1 {
		t.Fatal("legacy recovery", sports, err)
	}
	if _, err := s.PendingRounds(ctx, inboxTestOwner, inboxTestComputer, deskmanifest.ResearchSubbeatInbox("science"), false); err == nil {
		t.Fatal("accepted an unrecoverable legacy request")
	}
	heads, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer)
	if err != nil || len(heads) != 4 {
		t.Fatal("crash enumeration", len(heads), err)
	}
	var reqs []types.CommitInboxRecordsRequest
	for _, h := range heads {
		if h.RecipientInbox == deskmanifest.ResearchSubbeatInbox("sports") && h.PendingCasts != nil {
			t.Fatal("crash path reconstructed legacy index")
		}
		reqs = append(reqs, closureRequest(t, types.NewRoundClosureRecord(h.CasterInbox, h.RecipientInbox, h.Round, types.ClosureReasonInterruptedByRestart, time.Now().UTC().Format(time.RFC3339Nano))))
	}
	if _, err := s.CommitInboxRecordsBatch(ctx, reqs); err != nil {
		t.Fatal(err)
	}
	if open, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer); err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
}
