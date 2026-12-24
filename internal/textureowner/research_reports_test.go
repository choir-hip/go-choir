package textureowner

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The Reports a turn consumes and what its Write did with them. Failure list,
// written before the code:
//   C1 a Write's revision does not say which consumed Reports it used;
//   C2 a flag the turn arrived with is believed;
//   C3 a Wait turn leaves no word of the Report it consumed;
//   C4 a replayed commit answers without them, so a lost append is never
//      repeated;
//   C5 a refused Write leaves a revision or a receipt.

type reportsOf struct {
	Reports []types.ConsumedReport `json:"research_reports"`
}

func researchReports(t *testing.T, raw []byte) []types.ConsumedReport {
	t.Helper()
	var got reportsOf
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return got.Reports
}

func TestTurnSaysWhichConsumedReportsItsWriteUsed(t *testing.T) {
	h, s, rec := cellAuthorSetup(t, "reports")
	ctx := context.Background()
	base := headOf(t, s, rec)
	consumed := []types.ConsumedReport{{RecordID: "rep-court", Final: true}, {RecordID: "rep-other", Used: true}}
	handles := map[string]texturewrite.Source{
		"r1.c1": {RecordID: "rep-court", Handle: "r1.c1", URL: "https://example.org/court"},
		"r2.c1": {RecordID: "rep-other", Handle: "r2.c1", URL: "https://example.org/other"},
	}
	refused := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: base.RevisionID, Handles: handles, Reports: consumed, Write: &yaegikernel.TextureWrite{
		Edits: "@insert end\nA claim {{cite r1.c1 \"words it never said\"}}.", Why: "x"}})
	if out, err := h.CommitCellTextureAuthor(ctx, &rec, refused, "rep-refused"); err == nil || out != "" {
		t.Fatalf("refused Write = %q, %v", out, err)
	}
	body := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: base.RevisionID, Handles: handles, Reports: consumed, Wait: "the appeal", InboxRecords: []types.CommitmentRecord{researchCast(rec, "texture-cell:cast:reports")}, Write: &yaegikernel.TextureWrite{
		Edits: "@replace b2\nThe court ruled {{cite r1.c1 \"the court ruled that the merger may proceed\"}}.", Why: "state the ruling"}})
	out, err := h.CommitCellTextureAuthor(ctx, &rec, body, "rep-write")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	want := []types.ConsumedReport{{RecordID: "rep-court", Final: true, Used: true}, {RecordID: "rep-other"}}
	if got := researchReports(t, []byte(out)); !reflect.DeepEqual(got, want) {
		t.Fatalf("receipt = %+v, want %+v", got, want)
	}
	head := headOf(t, s, rec)
	var meta struct {
		Reports []types.ConsumedReport `json:"texture_research_reports"`
	}
	if err := json.Unmarshal(head.Metadata, &meta); err != nil || !reflect.DeepEqual(meta.Reports, want) {
		t.Fatalf("revision metadata reports = %+v, want %+v (%v)", meta.Reports, want, err)
	}
	again, err := h.CommitCellTextureAuthor(ctx, &rec, body, "rep-write")
	if err != nil || !reflect.DeepEqual(researchReports(t, []byte(again)), want) {
		t.Fatalf("replay = %s, %v", again, err)
	}
	wait := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: head.RevisionID, Wait: "more", Reports: []types.ConsumedReport{{RecordID: "rep-late", Final: true, Used: true}}})
	out, err = h.CommitCellTextureAuthor(ctx, &rec, wait, "rep-wait")
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if got := researchReports(t, []byte(out)); !reflect.DeepEqual(got, []types.ConsumedReport{{RecordID: "rep-late", Final: true}}) {
		t.Fatalf("wait receipt = %+v", got)
	}
}
