package texturedoc

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"
)

type v4StateGoldenFile struct {
	Comment string `json:"comment"`
	Scenes  []struct {
		Name  string        `json:"name"`
		Scene ResolvedScene `json:"scene"`
		Cases []struct {
			Name  string          `json:"name"`
			Frame int             `json:"frame"`
			Want  SceneFrameState `json:"want"`
		} `json:"cases"`
	} `json:"scenes"`
}

func TestV4StateAtGolden(t *testing.T) {
	raw, err := os.ReadFile("../../mobile/fixtures/texture-v2/v4-state-eval.json")
	if err != nil {
		t.Fatal(err)
	}
	var f v4StateGoldenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Scenes) == 0 {
		t.Fatal("golden/v4-state-eval.json has no scenes")
	}
	for _, sc := range f.Scenes {
		for _, tc := range sc.Cases {
			got := StateAt(sc.Scene, tc.Frame)
			if got.Frame != tc.Want.Frame ||
				got.ClampedFrame != tc.Want.ClampedFrame ||
				got.ActiveCueID != tc.Want.ActiveCueID ||
				got.TargetBlockID != tc.Want.TargetBlockID ||
				got.SpokenText != tc.Want.SpokenText ||
				math.Float64bits(got.Progress) != math.Float64bits(tc.Want.Progress) ||
				!reflect.DeepEqual(got.FocusIDs, tc.Want.FocusIDs) ||
				!reflect.DeepEqual(got.ParamValues, tc.Want.ParamValues) {
				t.Errorf("%s/%s: StateAt(%d) =\n%+v\nwant\n%+v", sc.Name, tc.Name, tc.Frame, got, tc.Want)
			}
		}
	}
}

func TestV4StateAtIgnoresNonFiniteOverrides(t *testing.T) {
	nan := math.NaN()
	pinf := math.Inf(1)
	ninf := math.Inf(-1)
	ok := 42.0
	sc := ResolvedScene{
		ID:             "sc-nf",
		FPS:            10,
		DurationFrames: 20,
		Cues: []SceneCue{{
			ID:            "q1",
			StartFrame:    0,
			EndFrame:      20,
			TargetBlockID: "s1",
			SpokenText:    "Check non-finite.",
			ParamOverrides: []SceneParamOverride{
				{Name: "nan", Value: &nan},
				{Name: "pinf", Value: &pinf},
				{Name: "ninf", Value: &ninf},
				{Name: "ok", Value: &ok},
			},
		}},
	}
	got := StateAt(sc, 5)
	if len(got.ParamValues) != 1 || got.ParamValues["ok"] != 42 {
		t.Fatalf("ParamValues = %+v, want map[ok:42]", got.ParamValues)
	}
}
