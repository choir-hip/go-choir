package frontoverlay

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/sectionlist"
)

func TestParseScoresFileSectionPolicyAndLegacy(t *testing.T) {
	list := sectionlist.House().Published()
	hash := map[string]string{}
	house := sectionlist.House()
	for i := range list.Entries {
		hash[house.Sections[i].ID] = sectionlist.Hash(house.Sections[i].Question)
	}
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"scores": map[string]any{
			"pub-sports": map[string]any{
				"revision": 1, "prominence": 0, "promo": true,
				"section_p": map[string]any{
					hash["world"]: 0.8, hash["us"]: 0.65, hash["sports"]: 0.9,
				},
			},
			"pub-fallback": map[string]any{
				"revision": 1, "section_p": map[string]any{
					hash["sports"]: 0.44, hash["culture"]: 0.41,
				},
			},
			"pub-bad-prom": map[string]any{
				"revision": 1, "prominence": 1.5, "section": "world",
			},
			"pub-bad-prob": map[string]any{
				"revision": 1, "section_p": map[string]any{
					hash["world"]: 7.0, hash["sports"]: -1.0,
				},
			},
		},
		"section_list": list,
	})
	if err != nil {
		t.Fatal(err)
	}
	scores, gotList, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if gotList == nil || gotList.ListID != "house" {
		t.Fatalf("section list = %+v", gotList)
	}
	if _, ok := scores["pub-bad-prom"]; ok {
		t.Fatalf("out-of-range prominence row was not dropped: %+v", scores["pub-bad-prom"])
	}
	s := scores["pub-sports"]
	if s.Prominence == nil || *s.Prominence != 0 || !s.Promo || s.Section != "sports" || s.SectionFallback {
		t.Fatalf("sports row = %+v", s)
	}
	if len(s.Sections) != 3 || s.Sections[0] != "world" || s.Sections[1] != "us" || s.Sections[2] != "sports" {
		t.Fatalf("sports sections = %+v, want list order [world us sports]", s.Sections)
	}
	fb := scores["pub-fallback"]
	if fb.Section != "sports" || !fb.SectionFallback || len(fb.Sections) != 1 || fb.Sections[0] != "sports" {
		t.Fatalf("fallback row = %+v", fb)
	}
	bp := scores["pub-bad-prob"]
	if bp.Section != "" || len(bp.Sections) != 0 || bp.SectionFallback {
		t.Fatalf("out-of-range probabilities placed story: %+v", bp)
	}

	// Without a list, only the four legacy sections survive.
	legacy, err := json.Marshal(map[string]any{
		"version": 1,
		"scores": map[string]any{
			"pub-world":  map[string]any{"revision": 1, "section": "world"},
			"pub-sports": map[string]any{"revision": 1, "section": "sports"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	legacyScores, legacyList, err := Parse(legacy)
	if err != nil || legacyList != nil {
		t.Fatalf("legacy parse list=%+v err=%v", legacyList, err)
	}
	if got := legacyScores["pub-world"]; got.Section != "world" || len(got.Sections) != 1 || got.Sections[0] != "world" {
		t.Fatalf("legacy world row = %+v", got)
	}
	if got := legacyScores["pub-sports"]; got.Section != "" || len(got.Sections) != 0 {
		t.Fatalf("legacy sports row = %+v", got)
	}

	// Wrong version is refused.
	if _, _, err := Parse([]byte(`{"version":2,"scores":{}}`)); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("version 2 err = %v, want ErrUnsupportedVersion", err)
	}
}
