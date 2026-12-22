package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list (Seat 1 + Seat 2 RED review finding B2):
//   - CommitInboxRecords accepted a chat.prompt record with no labels or with
//     a wrong owner_private label because validateInboxRecordShape did not call
//     types.CheckChatLabel.
func TestCommitInboxRecordsEnforcesChatLabels(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)

	mkRec := func(id string, labels []string) types.CommitmentRecord {
		return types.CommitmentRecord{
			SchemaID:       types.CommitmentRecordSchemaV1,
			RecordID:       id,
			Kind:           types.CommitmentKindDirective,
			Inbox:          "management:owner-1",
			SenderInbox:    "owner:owner-1",
			Addressee:      "management:owner-1",
			EmitterKind:    types.CommitmentEmitterOwner,
			ComputerID:     "comp-1",
			Discrepancy:    types.DiscrepancyUnresolved,
			ConversationID: types.InboxConversationID("management:owner-1", "owner:owner-1"),
			Provenance: types.CommitmentProvenance{
				AgentID:     "owner:owner-1",
				Origin:      types.OriginOwner,
				ModelID:     "owner",
				RunID:       id,
				CommittedAt: now.Format(time.RFC3339Nano),
				Labels:      labels,
			},
			Directive: &types.CommitmentDirective{
				Subtype:   types.CommitmentDirectiveCast,
				Objective: "Review the latest front.",
				Body:      "Review the latest front.",
			},
			SubjectRefs: map[string]string{
				"record_kind": types.ChatKindPrompt,
				"chat_role":   "prompt",
				"chat_thread": "th-label-check",
			},
		}
	}

	commit := func(rec types.CommitmentRecord) error {
		req := types.CommitInboxRecordsRequest{
			OwnerID:    "owner-1",
			ComputerID: "comp-1",
			CommandID:  rec.RecordID,
			Records:    []types.CommitmentRecord{rec},
		}
		digest, err := ComputeCommitInboxRecordsDigest(req)
		if err != nil {
			t.Fatal(err)
		}
		req.CommandDigest = digest
		_, err = h.store.CommitInboxRecords(ctx, req)
		return err
	}

	if err := commit(mkRec("chat-turn-req:missing-label", nil)); err == nil || !strings.Contains(err.Error(), "chat_prompt") {
		t.Fatalf("unlabelled chat.prompt via CommitInboxRecords err = %v, want refusal naming chat_prompt", err)
	}
	if err := commit(mkRec("chat-turn-req:wrong-label", []string{types.OwnerPrivateLabel("chat_reply")})); err == nil || !strings.Contains(err.Error(), "chat_prompt") {
		t.Fatalf("wrongly labelled chat.prompt via CommitInboxRecords err = %v, want refusal naming chat_prompt", err)
	}
	wantLabel, ok := types.ChatKindLabel(types.ChatKindPrompt)
	if !ok {
		t.Fatal("ChatKindLabel(chat.prompt) missing")
	}
	if err := commit(mkRec("chat-turn-req:valid-label", []string{wantLabel})); err != nil {
		t.Fatalf("validly labelled chat.prompt via CommitInboxRecords failed: %v", err)
	}
}
