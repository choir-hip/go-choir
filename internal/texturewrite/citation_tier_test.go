package texturewrite

// Which stored citation a rewritten block's token reuses. Ways it can fail:
//  1. Another block's `exact` relabels this block's `tolerant_punct`.
//  2. An unpaired block takes the strongest, or the last, of candidates that
//     disagree.
//  3. Two citations of one quote in a block trade places or collapse to one.
//  4. A tier is invented (a tier written where the source had none).

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func tierFixture(t *testing.T) (texturedoc.StructuredTextureDoc, []texturedoc.SourceEntity) {
	t.Helper()
	raw, err := os.ReadFile("testdata/v1-write/exact.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		BodyDoc  texturedoc.StructuredTextureDoc `json:"body_doc"`
		Entities []struct {
			Entity texturedoc.SourceEntity `json:"entity"`
		} `json:"source_entities"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	var entities []texturedoc.SourceEntity
	for _, e := range file.Entities {
		entities = append(entities, e.Entity)
	}
	return file.BodyDoc, entities
}

// copyBlock is block with fresh ids and the given tier ("" removes it).
func copyBlock(t *testing.T, block texturedoc.Node, suffix, tier string) texturedoc.Node {
	t.Helper()
	var out texturedoc.Node
	if err := json.Unmarshal([]byte(v2Raw(t, block)), &out); err != nil {
		t.Fatal(err)
	}
	out.Attrs["id"] = "p-" + suffix
	for i := range out.Content {
		if out.Content[i].Type != "source_ref" {
			continue
		}
		out.Content[i].Attrs["id"] = "ref-" + suffix
		if tier == "" {
			delete(out.Content[i].Attrs, tierAttr)
		} else {
			out.Content[i].Attrs[tierAttr] = tier
		}
	}
	return out
}

// tiers is the quote_tier of each citation of a block, "-" when it has none.
func tiers(n texturedoc.Node) string {
	var out []string
	for _, r := range sourceRefs(n) {
		if tier, ok := r.Attrs[tierAttr].(string); ok {
			out = append(out, tier)
		} else {
			out = append(out, "-")
		}
	}
	return strings.Join(out, ",")
}

func applyTiers(t *testing.T, blocks []texturedoc.Node, entities []texturedoc.SourceEntity, script string) []texturedoc.Node {
	t.Helper()
	res, err := Apply(context.Background(), Input{OwnerID: "o", DocID: "d", Seed: "s",
		Base: baseDoc(blocks...), Entities: entities, Script: script})
	if err != nil {
		t.Fatal(err)
	}
	return res.Doc.Doc.Content
}

func TestRewriteKeepsItsOwnCitationTier(t *testing.T) {
	doc, entities := tierFixture(t)
	cited := doc.Doc.Content[1]
	blocks := []texturedoc.Node{doc.Doc.Content[0],
		copyBlock(t, cited, "two", "tolerant_punct"), copyBlock(t, cited, "three", "exact")}
	text := DocBlocks(baseDoc(blocks...))[1].Text
	for name, script := range map[string]string{
		"replace":       "@replace b2\nNew " + text,
		"replace other": "@replace b3\nNew " + text,
	} {
		got := applyTiers(t, blocks, entities, script)
		if a, b := tiers(got[1]), tiers(got[2]); a != "tolerant_punct" || b != "exact" {
			t.Errorf("%s: b2 %s, b3 %s", name, a, b)
		}
	}
}

// An unpaired block takes the weakest of candidates that disagree, whatever
// their order, and never writes a tier no candidate has.
func TestUnpairedTokenTakesTheWeakestCandidate(t *testing.T) {
	doc, entities := tierFixture(t)
	cited := doc.Doc.Content[1]
	for _, c := range []struct{ first, second, want string }{
		{"tolerant_punct", "exact", "tolerant_punct"},
		{"exact", "tolerant_punct", "tolerant_punct"},
		{"exact", "tolerant_ws_case", "tolerant_ws_case"},
		{"tolerant_punct", "tolerant_ws_case", "tolerant_punct"},
		{"", "exact", "exact"}, // they agree: the last, as before
		{"", "tolerant_ws_case", "tolerant_ws_case"},
		{"", "", "-"},
	} {
		blocks := []texturedoc.Node{copyBlock(t, cited, "one", c.first), copyBlock(t, cited, "two", c.second)}
		got := applyTiers(t, blocks, entities, "@insert end\nNew "+DocBlocks(baseDoc(blocks...))[0].Text)
		if tier := tiers(got[2]); tier != c.want {
			t.Errorf("%q then %q: %s, want %s", c.first, c.second, tier, c.want)
		}
	}
}

// A block with two tiers of one quote is writable: its script form reads back
// as itself.
func TestMixedTierBlockIsNotFixed(t *testing.T) {
	doc, entities := tierFixture(t)
	cited := doc.Doc.Content[1]
	two := copyBlock(t, cited, "two", "tolerant_punct")
	two.Content = append(two.Content, copyBlock(t, cited, "twob", "exact").Content...)
	v2 := mustConvert(t, baseDoc(two), entities)
	if fixed := V2Blocks(v2)[0].Fixed; fixed != "" {
		t.Errorf("fixed: %s", fixed)
	}
}

func TestRepeatedCitationsKeepTheirOrder(t *testing.T) {
	doc, entities := tierFixture(t)
	cited := doc.Doc.Content[1]
	two := copyBlock(t, cited, "two", "tolerant_punct")
	two.Content = append(two.Content, copyBlock(t, cited, "twob", "exact").Content...)
	blocks := []texturedoc.Node{two, copyBlock(t, cited, "three", "exact")}
	text := DocBlocks(baseDoc(blocks...))[0].Text
	got := applyTiers(t, blocks, entities, "@replace b1\nNew "+text)
	if tier := tiers(got[0]); tier != "tolerant_punct,exact" {
		t.Errorf("got %s", tier)
	}
	// One more occurrence than the block had takes its own weakest.
	token := TokenText(tokenOf(sourceRefs(two)[0]))
	got = applyTiers(t, blocks, entities, "@replace b1\nNew "+text+" Again "+token+".")
	if tier := tiers(got[0]); tier != "tolerant_punct,exact,tolerant_punct" {
		t.Errorf("got %s", tier)
	}
}
