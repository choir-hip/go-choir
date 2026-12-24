package agentcore

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The host names the Reports a turn consumes. Failure list, written before
// the code: a Report the cursor passes is not named; another record is; a
// turn that moves no cursor names one; what the cell staged is believed.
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
		"consumed":  {cellRecords{inbox: "texture:doc", through: 4, view: view}, []types.ConsumedReport{{RecordID: "rep-1"}, {RecordID: "rep-2", Final: true}}},
		"no cursor": {cellRecords{inbox: "texture:doc"}, nil},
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
