package store

import (
	"errors"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestDeskMethodCASAndScope(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	d := deskmanifest.ResearchSubbeatInbox("sports")
	v1, err := s.SaveDeskMethod(ctx, "owner", "computer", types.DeskMethod{Author: d, Name: "check", Prompt: "one", RunID: "run"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, prompt := range []string{"two", "three"} {
		wg.Go(func() {
			_, err := s.SaveDeskMethod(ctx, "owner", "computer", types.DeskMethod{Author: d, Name: "check", Prompt: prompt, RunID: "run", Previous: v1.Digest})
			errs <- err
		})
	}
	wg.Wait()
	a, b := <-errs, <-errs
	if !(a == nil && errors.Is(b, objectgraph.ErrConflict) || b == nil && errors.Is(a, objectgraph.ErrConflict)) {
		t.Fatal(a, b)
	}
	head, err := s.ReadDeskMethod(ctx, "owner", "computer", d, "check", "")
	if err != nil || head.Digest == v1.Digest || head.Previous != v1.Digest {
		t.Fatal(head, err)
	}
	old, err := s.ReadDeskMethod(ctx, "owner", "computer", d, "check", v1.Digest)
	if err != nil || old.Prompt != "one" {
		t.Fatal(old, err)
	}
	for _, scope := range [][4]string{{"other", "computer", d, "check"}, {"owner", "other", d, "check"}, {"owner", "computer", d + "x", "check"}, {"owner", "computer", d, "other"}} {
		if _, err := s.ReadDeskMethod(ctx, scope[0], scope[1], scope[2], scope[3], v1.Digest); err == nil {
			t.Fatal(scope)
		}
	}
}

func TestInboxSubbeatFinalBindsOneCast(t *testing.T) {
	s := openTestStore(t)
	from, to := deskmanifest.ResearchSubbeatInbox("sports"), deskmanifest.ResearchSubbeatInbox("science")
	for _, id := range []string{"a", "b"} {
		mustCommitInbox(t, s, id, nil, inboxCast(id, from, to, types.CommitmentCast{}))
	}
	for i, id := range []string{"b", "a"} {
		r := inboxReport("reply-"+id, to, from, true, types.CommitmentReport{Summary: "answered", StopReason: "completed"})
		r.ParentID = id
		var cursor *types.InboxCursorAdvance
		if i == 0 {
			cursor = &types.InboxCursorAdvance{ReaderAgentID: to, Inbox: to, Seq: 2}
		}
		mustCommitInbox(t, s, r.RecordID, cursor, r)
		state, err := s.ConversationState(t.Context(), inboxTestOwner, inboxTestComputer, types.InboxConversationID(from, to))
		if err != nil || state.Open != (i == 0) || len(state.PendingCasts) != 1-i || state.PendingCasts[id] != 0 {
			t.Fatal(state, err)
		}
		if problems, err := s.VerifyInboxHeads(t.Context(), inboxTestOwner, inboxTestComputer); err != nil || len(problems) > 0 {
			t.Fatal(problems, err)
		}
	}
}
