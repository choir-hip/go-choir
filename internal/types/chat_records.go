package types

import (
	"fmt"
	"strings"
)

// Chat record kinds (K18 G3, docs/design/autoradio-gzhel-swipe-chat-and-scripta-
// unification-2026-12-20.md section 5.3). A turn the owner sends to a desk
// through POST /api/chat/turns leaves a prompt record (chat-turn-req:<turn_id>)
// and, once the desk or the host has something to say, a reply record
// (chat-turn-rep:<turn_id>). Both are commitment records on the owner's own
// computer, owner-private by label. The Autoradio desk keeps its own
// autoradio.turn record ids; those records carry the same chat subject refs so
// one thread reads across both families.
const (
	// ChatKindPrefix begins every chat record_kind.
	ChatKindPrefix = "chat."
	// ChatKindPrompt is the owner's prompt to a desk.
	ChatKindPrompt = "chat.prompt"
	// ChatKindReply is the desk's (or host's) settlement of a prompt.
	ChatKindReply = "chat.reply"

	// ChatRolePrompt and ChatRoleReply are the values of the chat_role subject
	// ref carried by every chat-turn record of either family (a chat.* record
	// or an autoradio.turn record written for a chat turn).
	ChatRolePrompt = "prompt"
	ChatRoleReply  = "reply"
)

// ChatRecordKind is one row of the chat record table: a record_kind and the
// word its owner-private label is made from.
type ChatRecordKind struct {
	Kind  string
	Label string
}

// ChatRecordKinds is the table of chat record kinds. A kind with the chat.
// prefix outside it is refused at append (CheckChatLabel).
var ChatRecordKinds = []ChatRecordKind{
	{ChatKindPrompt, "chat_prompt"},
	{ChatKindReply, "chat_reply"},
}

// ChatKindLabel returns the owner-private label atom of a chat record kind,
// and false for a kind outside the table.
func ChatKindLabel(kind string) (string, bool) {
	for _, k := range ChatRecordKinds {
		if k.Kind == kind {
			return OwnerPrivateLabel(k.Label), true
		}
	}
	return "", false
}

// CheckChatLabel refuses a record of a chat. record_kind that is outside the
// table or does not carry its kind's owner-private label (other atoms may
// ride along: labels only ever join). A record of any other kind passes.
func CheckChatLabel(rec CommitmentRecord) error {
	kind := strings.TrimSpace(rec.SubjectRefs["record_kind"])
	if !strings.HasPrefix(kind, ChatKindPrefix) {
		return nil
	}
	label, ok := ChatKindLabel(kind)
	if !ok {
		return fmt.Errorf("commitment record %s: %q is not a chat record kind", rec.RecordID, kind)
	}
	if !NewLabelSet(rec.Provenance.Labels...).Has(label) {
		return fmt.Errorf("commitment record %s of kind %s requires the label %s", rec.RecordID, kind, label)
	}
	return nil
}
