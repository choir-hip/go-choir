package agentcore

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The host names the Reports a turn consumes. Failure list, written before
// the code: a Report the cursor passes is not named; another record is; a
// turn that moves no cursor names one; a Report no frame showed is named; what
// the cell staged is believed.
func TestFoldNamesTheResearchReportsTheTurnConsumes(t *testing.T) {
	body, err := json.Marshal(yaegikernel.TextureTurn{Wait: "w", Reports: []types.ConsumedReport{{RecordID: "forged", Used: true}}})
	if err != nil {
		t.Fatal(err)
	}
	staged := []yaegikernel.StagedIntent{{LocalID: "t", Kind: yaegikernel.IntentTextureTurn, Body: string(body)}}
	view := []yaegikernel.InboxRecord{
		{Seq: 1, RecordID: "cast-echo", From: "research:doc", Kind: "closure"},
		{Seq: 2, RecordID: "rep-1", From: "research:doc", Kind: "report", Report: &types.CommitmentReport{}},
		{Seq: 3, RecordID: "from-management", From: "management:o", Kind: "report", Report: &types.CommitmentReport{}},
		{Seq: 4, RecordID: "rep-2", From: "research:doc", Kind: "report", Report: &types.CommitmentReport{}, Final: true},
	}
	for name, c := range map[string]struct {
		records cellRecords
		want    []types.ConsumedReport
	}{
		"consumed":   {capToTextureFrame(cellRecords{inbox: "texture:doc", through: 4, view: view}, textureFrameMark{through: 4, ok: true}), []types.ConsumedReport{{RecordID: "rep-1"}, {RecordID: "rep-2", Final: true}}},
		"past frame": {capToTextureFrame(cellRecords{inbox: "texture:doc", through: 4, view: view}, textureFrameMark{through: 3, ok: true}), []types.ConsumedReport{{RecordID: "rep-1"}}},
		"no cursor":  {capToTextureFrame(cellRecords{inbox: "texture:doc"}, textureFrameMark{ok: true}), nil},
		"no frame":   {capToTextureFrame(cellRecords{inbox: "texture:doc", through: 4, view: view}, textureFrameMark{}), nil},
	} {
		out, _, err := foldTextureDispatch(staged, ReductionScope{DeskAgentID: "texture:doc", OwnerID: "o"}, c.records)
		if err != nil {
			t.Fatal(err)
		}
		var turn yaegikernel.TextureTurn
		if err := json.Unmarshal([]byte(out[0].Body), &turn); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(turn.Reports, c.want) {
			t.Errorf("%s: reports = %+v, want %+v", name, turn.Reports, c.want)
		}
	}
}

// A cell committed before a turn named its Reports must replay under the same
// identity after it: a new one would commit the turn a second time.
func TestTurnIdentityLeavesOutWhoBroughtTheSources(t *testing.T) {
	old := yaegikernel.TextureTurn{Wait: "w", Handles: map[string]texturewrite.Source{
		"r1.c1": {Handle: "r1.c1", URL: "https://example.org/a"}, "r2.c1": {Handle: "r2.c1", CaptureID: "cap-2"}}}
	raw := func(turn yaegikernel.TextureTurn) string {
		b, err := json.Marshal(turn)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := raw(old)
	named := old
	named.Reports = []types.ConsumedReport{{RecordID: "rep-1", Final: true}}
	named.Handles = map[string]texturewrite.Source{}
	for k, s := range old.Handles {
		s.RecordID = "rep-1"
		named.Handles[k] = s
	}
	if got := textureTurnIdentityBody(raw(named)); got != before {
		t.Fatalf("identity body = %s\nwant %s", got, before)
	}
	changed := named
	changed.Wait = "another"
	if textureTurnIdentityBody(raw(changed)) == before {
		t.Fatal("two different turns share one identity")
	}
	for _, body := range []string{before, `{ "wait": "w" }`, "not json"} {
		if got := textureTurnIdentityBody(body); got != body {
			t.Fatalf("a body with nothing to leave out changed: %q", got)
		}
	}
}
