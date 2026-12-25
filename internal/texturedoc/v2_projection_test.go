package texturedoc

// The text projection of a v2 revision is `content`: what Kobo, TTS and mail read without ever drawing a block (design 2.3, 2.7 tier T0). The shared
// fixture mobile/fixtures/texture-v2/projection.json holds authored v2 documents, one per block kind and one with all of them; the server's `content`
// (owner view) and `public_content` (the D1 public view) are WRITTEN by this test (UPDATE_TEXTURE_V2=1), never by hand. The Exact test
// (mobile/AutoradioLab/texture-blocks.test.ts) reads the same file: it must cover every block kind of the contract, and the scenario lines it computes with the
// TypeScript evaluator must be the ones the server wrote.
//
// Ways it can fail, written before the code: a block kind with no projection (a text client shows nothing for it); a projection that changes without the fixture
// changing; a kind the fixture does not cover; a scenario line computed differently by the two evaluators.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const projectionV2Fixture = "../../mobile/fixtures/texture-v2/projection.json"

type projectionV2Case struct {
	Name          string          `json:"name"`
	Covers        []string        `json:"covers"`
	Entities      []SourceEntity  `json:"entities"`
	BodyDoc       json.RawMessage `json:"body_doc"`
	Content       string          `json:"content"`
	PublicContent string          `json:"public_content"`
}

type projectionV2File struct {
	Comment string             `json:"comment"`
	Cases   []projectionV2Case `json:"cases"`
}

func TestProjectionV2Fixture(t *testing.T) {
	raw, err := os.ReadFile(projectionV2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var f projectionV2File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	update := os.Getenv("UPDATE_TEXTURE_V2") == "1"
	covered := map[string]bool{}
	for i := range f.Cases {
		c := &f.Cases[i]
		doc, err := ParseTyped(c.BodyDoc)
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		owner, err := ProjectTyped(doc, c.Entities, ProjectOptions{})
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		public, err := ProjectTyped(doc, c.Entities, ProjectOptions{Audience: AudiencePublic})
		if err != nil {
			t.Errorf("%s (public): %v", c.Name, err)
			continue
		}
		for _, k := range c.Covers {
			covered[k] = true
		}
		for _, b := range doc.Doc.Content {
			covered[b.Kind()] = true
		}
		if update {
			c.Content, c.PublicContent = owner.Text, public.Text
			continue
		}
		if owner.Text != c.Content {
			t.Errorf("%s: the server projects\n%s\nthe fixture says\n%s", c.Name, owner.Text, c.Content)
		}
		if public.Text != c.PublicContent {
			t.Errorf("%s (public): the server projects\n%s\nthe fixture says\n%s", c.Name, public.Text, c.PublicContent)
		}
		if strings.TrimSpace(c.Content) == "" {
			t.Errorf("%s: an empty projection", c.Name)
		}
	}
	for _, k := range append(append([]string{}, V2BlockKinds...), V2ProseKinds...) {
		if k == "list_item" {
			continue // only ever inside a list
		}
		if !covered[k] {
			t.Errorf("the fixture covers no %q block", k)
		}
	}
	if update {
		out, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(projectionV2Fixture, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEveryNewBlockKindHasAProjection(t *testing.T) {
	doc := mustParseV2(t, richV2)
	for _, b := range doc.Doc.Content {
		one := DocV2{Schema: SchemaV2, Doc: RootV2{Type: "doc", Attrs: RootAttrs{ID: "d"}, Content: []BlockV2{b}}}
		p, err := ProjectV2(one, v2Entities(), ProjectOptions{})
		if err != nil {
			// a block whose refs need entities that are not "cited" in this one-block doc: project without the unused rule
			p, err = ProjectV2(one, v2Entities(), ProjectOptions{}, "src_a", "src_b", "src_c", "src_d")
		}
		if err != nil {
			t.Errorf("%s: %v", b.Kind(), err)
			continue
		}
		if strings.TrimSpace(p.Text) == "" {
			t.Errorf("%s projects to nothing", b.Kind())
		}
	}
}

func TestProjectionOfEachBlock(t *testing.T) {
	doc := accepts(t, richV2)
	p, err := ProjectV2(doc, v2Entities(), ProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"The council's vote on the 2027 budget and what followed.",
		"## What happened",
		`The council approved the budget[1] with 7 votes[1] in favour, "a narrow margin"[2] by the council. It was not unanimous.`,
		"1. The council approved the 2027 budget on 2026-12-01. [1][2] (supported, as of 2026-12-01)\n2. The vote was seven to four. [2] (partial, as of 2026-12-01)\n3. The mayor will veto the budget. [2] (contested, as of 2026-12-02)\n4. The budget cuts library hours. [1] (unsupported, as of 2026-12-02)",
		"Budget lines\n| Line | 2026 | 2027 |\n| --- | ---: | ---: |\n| Roads | 12.5 M [1] | 14 M [1] (as of 2026-12-01) |\n| Parks | 3 | 2.5 M [1] |",
		"- 2026-11-20 (confirmed): The budget committee met. [2]\n- 2026-12-01: The council voted. [1]\n- 2026-12-10 (forecast, resolves by 2026-12-12): The mayor decides on a veto. [2]",
		"Scenario: Cost per lane as the rate moves (as of 2026-12-01)\n- load (units): 0.2 at the defaults; 0.04 at rate=1; 0.4 at rate=10; 0.05 at lanes=1; 0.4 at lanes=8\n- per_lane (units): 0.2 at the defaults; 1 at rate=1; 0.1 at rate=10; 0.2 at lanes=1; 0.2 at lanes=8\n- rate (%) runs 1 to 10, default 5 [1]; lanes (lanes) runs 1 to 8, default 4 (an assumption)",
		"The mayor discusses the veto. [3] (clip 12:03-12:41)",
		"Figure: Budget by line. (image: A bar chart of budget lines.) [4]",
		`"A narrow margin carried the vote." — Vote report [2]`,
		"Changed since rev-6: added 1 (c1r2); retired 1 (c0r9); reworded 1 (p1).",
	}, "\n\n")
	if p.Text != want {
		t.Errorf("projection:\n%s\nwant:\n%s", p.Text, want)
	}
}
