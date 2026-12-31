package yaegikernel

import (
	"strings"
	"testing"
)

func TestEditorDocumentContinuity(t *testing.T) {
	_, _, scope, _ := testChoirFixture(t)
	hooks := scope.BindCell()
	begin := hooks.Begin
	doc := &DocSnapshot{DocID: "beat-index:world", RevisionID: "r1", BodyDoc: "first"}
	cold := SessionFrame{Doc: doc}
	cold.prepareEditorDocument("")
	begin(cold)
	hooks.End()
	if scope.ReadDoc().DocID != "" {
		t.Fatal("read outside cell")
	}
	warm := SessionFrame{Doc: doc}
	warm.prepareEditorDocument(cold.EditorRevision)
	if warm.Doc != nil || warm.EditorRevision == "" {
		t.Fatal("warm frame resends body or lacks identity")
	}
	begin(warm)
	if scope.ReadDoc().BodyDoc != "first" {
		t.Fatal("lost unchanged body")
	}
	next := SessionFrame{Doc: &DocSnapshot{DocID: doc.DocID, RevisionID: "r2", BodyDoc: "second"}}
	next.prepareEditorDocument(warm.EditorRevision)
	hooks.End()
	begin(next)
	if scope.ReadDoc().BodyDoc != "second" {
		t.Fatal("stale revision")
	}
	hooks.End()
	begin(warm)
	if d := scope.ReadDoc(); d.DocID != "" || !strings.Contains(d.Content, "unavailable") {
		t.Fatal("stale reference reused or silently lost")
	}
	begin(cold)
	hooks.End()
	if scope.ReadDoc().DocID != "" {
		t.Fatal("read outside cell")
	}
	begin(SessionFrame{})
	if scope.ReadDoc().DocID != "" {
		t.Fatal("unrelated frame inherited document")
	}
}

func TestEditorDocumentContinuityOversize(t *testing.T) {
	f := SessionFrame{Doc: &DocSnapshot{DocID: "desk", RevisionID: "v1", BodyDoc: strings.Repeat("x", MaxFramePayload)}}
	f.prepareEditorDocument("")
	_, sent, err := fitFrame(f)
	if err != nil || sent.EditorRevision == f.EditorRevision {
		t.Fatal("oversized edition blocks repair or poisons cache", err)
	}
	_, _, scope, _ := testChoirFixture(t)
	scope.BindCell().Begin(sent)
	if d := scope.ReadDoc(); d.BodyDoc != "" || !strings.Contains(d.Content, "unavailable") {
		t.Fatal("missing explicit recovery state")
	}
}

// Even below the absolute transport cap an edition can consume the
// headroom and leave no room for the record asking the desk to repair it.
func TestEditorDocumentContinuityHeadroom(t *testing.T) {
	f := SessionFrame{Doc: &DocSnapshot{DocID: "desk", RevisionID: "v1", BodyDoc: strings.Repeat("x", MaxFramePayload-frameHeadroom/2)}, Records: []InboxRecord{{Seq: 1, Body: "repair"}}}
	f.prepareEditorDocument("")
	_, sent, err := fitFrame(f)
	if err != nil || sent.EditorRevision != EditorUnavailable || len(sent.Records) != 1 || sent.Records[0].Body != "repair" {
		t.Fatal("edition crowded out repair", err)
	}
}
