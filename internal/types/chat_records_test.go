package types

import "testing"

// Failure list for the chat record kinds (K18 G3), written before the code:
//   - a chat record kind has no owner-private label, or one of another kind;
//   - a record of record_kind chat.* with no label, or the other kind's label,
//     passes CheckChatLabel;
//   - a record of an unknown chat.* kind passes;
//   - a record of another family (autoradio.*, no record_kind) is touched.

func TestChatRecordKindsTable(t *testing.T) {
	want := map[string]string{ChatKindPrompt: "chat_prompt", ChatKindReply: "chat_reply"}
	if len(ChatRecordKinds) != len(want) {
		t.Fatalf("table has %d kinds, want %d", len(ChatRecordKinds), len(want))
	}
	for _, k := range ChatRecordKinds {
		if want[k.Kind] != k.Label {
			t.Fatalf("%s label = %q", k.Kind, k.Label)
		}
		label, ok := ChatKindLabel(k.Kind)
		if !ok || label != OwnerPrivateLabel(k.Label) {
			t.Fatalf("ChatKindLabel(%s) = %q %v", k.Kind, label, ok)
		}
	}
	if _, ok := ChatKindLabel("chat.nope"); ok {
		t.Fatal("unknown kind has a label")
	}
}

func TestCheckChatLabel(t *testing.T) {
	for _, k := range ChatRecordKinds {
		label, _ := ChatKindLabel(k.Kind)
		rec := CommitmentRecord{RecordID: "r1", SubjectRefs: map[string]string{"record_kind": k.Kind}}
		if err := CheckChatLabel(rec); err == nil {
			t.Fatalf("%s with no label passed", k.Kind)
		}
		rec.Provenance.Labels = []string{OwnerPrivateLabel("chat_other")}
		if err := CheckChatLabel(rec); err == nil {
			t.Fatalf("%s with another kind's label passed", k.Kind)
		}
		rec.Provenance.Labels = []string{OwnerPrivateLabel("prompt_bar"), label}
		if err := CheckChatLabel(rec); err != nil {
			t.Fatalf("%s with its label (and another) refused: %v", k.Kind, err)
		}
	}
	unknown := CommitmentRecord{RecordID: "r2", SubjectRefs: map[string]string{"record_kind": "chat.nope"}, Provenance: CommitmentProvenance{Labels: []string{OwnerPrivateLabel("chat_prompt")}}}
	if err := CheckChatLabel(unknown); err == nil {
		t.Fatal("an unknown chat kind passed")
	}
	for _, other := range []CommitmentRecord{
		{SubjectRefs: map[string]string{"record_kind": "autoradio.turn"}},
		{SubjectRefs: map[string]string{"desk": "app:autoradio"}},
		{},
	} {
		if err := CheckChatLabel(other); err != nil {
			t.Fatalf("another family was touched: %v", err)
		}
	}
}
