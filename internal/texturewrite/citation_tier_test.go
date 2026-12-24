package texturewrite

// Which stored citation a rewritten block's token reuses: one choice per token
// over the whole base document, whatever the block or the order. Ways it can
// fail:
//  1. A rewritten or new block takes a stronger tier than the weakest stored
//     copy of its token, by its position, its pair or the block's own copy:
//     under @all, a range, a merge, a split, a repeated token, or the deletion
//     of the weaker copy.
//  2. The carry of a dropped token keeps the stronger of two copies.
//  3. A block no directive rewrites, or a moved one, loses its own citation.
//  4. A tier is invented (a tier written where no copy had it).
//  5. A block whose copies disagree is called unwritable.
//  6. The token takes a copy whose source a reader sees differently.
//  7. v1 and v2 choose differently.

import (
	"context"
	"encoding/json"
	"math/rand"
	"os"
	"strconv"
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

// tierWriters runs a script through Apply and through ApplyV2 over the same
// blocks.
var tierWriters = []struct {
	name  string
	apply func(*testing.T, []texturedoc.Node, []texturedoc.SourceEntity, string) ([]texturedoc.Node, error)
}{
	{"v1", func(t *testing.T, blocks []texturedoc.Node, entities []texturedoc.SourceEntity, script string) ([]texturedoc.Node, error) {
		res, err := Apply(context.Background(), Input{OwnerID: "o", DocID: "d", Seed: "s",
			Base: baseDoc(blocks...), Entities: entities, Script: script})
		return res.Doc.Doc.Content, err
	}},
	{"v2", func(t *testing.T, blocks []texturedoc.Node, entities []texturedoc.SourceEntity, script string) ([]texturedoc.Node, error) {
		// v2 refuses a source no block cites.
		var used []texturedoc.SourceEntity
		for _, e := range entities {
			if strings.Contains(v2Raw(t, blocks), `"`+e.SourceEntityID+`"`) {
				used = append(used, e)
			}
		}
		entities = used
		doc := mustConvert(t, baseDoc(blocks...), entities)
		res, err := ApplyV2(context.Background(), InputV2{OwnerID: "o", DocID: "d", Seed: "s",
			Base: doc, Entities: entities, Script: script})
		var out []texturedoc.Node
		for _, b := range res.Doc.Doc.Content {
			out = append(out, *b.Prose)
		}
		return out, err
	}},
}

// cited is a paragraph "lead T ...", one stored copy of the fixture's
// citation per tier.
func cited(t *testing.T, fixture texturedoc.Node, suffix, lead string, tier ...string) texturedoc.Node {
	t.Helper()
	out := paragraph("p-"+suffix, "")
	out.Content = nil
	for i, tr := range tier {
		ref := sourceRefs(copyBlock(t, fixture, suffix+strconv.Itoa(i), tr))[0]
		text := lead + " "
		if i > 0 {
			text = " and " + lead + " "
		}
		out.Content = append(out.Content, texturedoc.Node{Type: "text", Text: text}, ref)
	}
	return out
}

// blockTiers is tiers of each block, "|" between blocks.
func blockTiers(blocks []texturedoc.Node) string {
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = tiers(b)
	}
	return strings.Join(out, "|")
}

func TestRewriteNeverStrengthensACitation(t *testing.T) {
	doc, entities := tierFixture(t)
	fx := doc.Doc.Content[1]
	token := TokenText(tokenOf(sourceRefs(fx)[0]))
	quote := tokenOf(sourceRefs(fx)[0]).Quote
	two := []texturedoc.Node{cited(t, fx, "a", "First", "exact"), cited(t, fx, "b", "Second", "tolerant_punct")}
	reversed := []texturedoc.Node{cited(t, fx, "a", "First", "tolerant_punct"), cited(t, fx, "b", "Second", "exact")}
	one := []texturedoc.Node{cited(t, fx, "a", "First", "exact", "tolerant_punct")}
	const weak = "tolerant_punct"
	for _, c := range []struct {
		name   string
		base   []texturedoc.Node
		script string
		want   string
	}{
		{"all, one edited", two, "@all\nSecond edited " + token, weak},
		{"range merged", two, "@replace b1..b2\nFirst " + token + " Second " + token, weak + "," + weak},
		{"one paragraph", one, "@replace b1\nSecond " + token + ".", weak},
		{"replace the exact one", two, "@replace b1\nNew " + token, weak + "|" + weak},
		{"replace the weak one", two, "@replace b2\nNew " + token, "exact|" + weak},
		{"reversed order", reversed, "@replace b2\nNew " + token, weak + "|" + weak},
		{"range", two, "@replace b1..b2\nNew " + token + "\n\nOther " + token, weak + "|" + weak},
		{"split", two, "@replace b1\nNew " + token + "\n\nOther " + token, weak + "|" + weak + "|" + weak},
		{"section-free all", two, "@all\nOne " + token + "\n\nTwo " + token, weak + "|" + weak},
		{"insert", two, "@insert start\nNew " + token, weak + "|exact|" + weak},
		{"move and rewrite", two, "@move b2 before b1\n@replace b1\nNew " + token, weak + "|" + weak},
		{"move alone keeps its own", two, "@move b1 after b2", weak + "|exact"},
		{"repeated", two, "@replace b1\n" + token + " again " + token + " and " + token, weak + "," + weak + "," + weak + "|" + weak},
		{"delete the weak copy", two, "@delete b2\n@replace b1\nNew " + token, weak},
		{"delete the exact copy", two, "@delete b1\n@replace b2\nNew " + token, weak},
		{"delete alone", two, "@delete b2", "exact"},
		{"carry, one paragraph", one, "@replace b1\nIt says " + quote, weak},
		{"carry, other block weaker", two, "@replace b1\nIt says " + quote, weak + "|" + weak},
		{"carry, own weaker", two, "@replace b2\nIt says " + quote, "exact|" + weak},
		{"absent is exact", []texturedoc.Node{cited(t, fx, "a", "First", ""), cited(t, fx, "b", "Second", "tolerant_ws_case")},
			"@replace b1\nNew " + token, "tolerant_ws_case|tolerant_ws_case"},
		{"agreeing copies", []texturedoc.Node{cited(t, fx, "a", "First", ""), cited(t, fx, "b", "Second", "")},
			"@replace b1\nNew " + token, "-|-"},
	} {
		for _, w := range tierWriters {
			got, err := w.apply(t, c.base, entities, c.script)
			if err != nil {
				t.Errorf("%s %s: %v", w.name, c.name, err)
				continue
			}
			if have := blockTiers(got); have != c.want {
				t.Errorf("%s %s: %s, want %s", w.name, c.name, have, c.want)
			}
		}
	}
}

// The choice does not depend on order: the weakest tier wins, the first of
// them in the document with its span.
func TestDisagreeingCopiesTakeTheWeakest(t *testing.T) {
	doc, entities := tierFixture(t)
	fx := doc.Doc.Content[1]
	token := TokenText(tokenOf(sourceRefs(fx)[0]))
	for _, c := range []struct{ first, second, third, want string }{
		{"tolerant_punct", "exact", "exact", "tolerant_punct"},
		{"exact", "tolerant_punct", "exact", "tolerant_punct"},
		{"exact", "tolerant_ws_case", "", "tolerant_ws_case"},
		{"tolerant_ws_case", "exact", "tolerant_punct", "tolerant_punct"},
	} {
		blocks := []texturedoc.Node{cited(t, fx, "a", "A", c.first), cited(t, fx, "b", "B", c.second), cited(t, fx, "c", "C", c.third)}
		for _, w := range tierWriters {
			got, err := w.apply(t, blocks, entities, "@insert end\nNew "+token)
			if err != nil {
				t.Fatal(err)
			}
			if tier := tiers(got[3]); tier != c.want {
				t.Errorf("%s %v: %s, want %s", w.name, c, tier, c.want)
			}
		}
	}
	// Two weak copies with different spans: the first.
	a, b := cited(t, fx, "a", "A", "tolerant_punct"), cited(t, fx, "b", "B", "tolerant_punct")
	span := func(n texturedoc.Node, start int) {
		ref := n.Content[1].Attrs[refAttr].(map[string]any)
		ref["span"] = map[string]any{"start": start, "end": 64, "text_hash": TextHash("x")}
	}
	span(a, 12)
	span(b, 21)
	for _, w := range tierWriters {
		got, err := w.apply(t, []texturedoc.Node{a, b}, entities, "@insert end\nNew "+token)
		if err != nil {
			t.Fatal(err)
		}
		if ref, _ := RefOf(sourceRefs(got[2])[0]); ref.Span == nil || ref.Span.Start != 12 {
			t.Errorf("%s: span %+v", w.name, ref.Span)
		}
	}
}

// A block whose copies of a quote disagree is writable, and rewriting it
// takes the weakest.
func TestMixedTierBlockIsNotFixed(t *testing.T) {
	doc, entities := tierFixture(t)
	fx := doc.Doc.Content[1]
	two := []texturedoc.Node{cited(t, fx, "a", "First", "exact", "tolerant_punct")}
	v2 := mustConvert(t, baseDoc(two...), entities)
	listed := V2Blocks(v2)[0]
	if listed.Fixed != "" {
		t.Fatalf("fixed: %s", listed.Fixed)
	}
	for _, w := range tierWriters {
		got, err := w.apply(t, two, entities, "@replace b1\nNow "+listed.Text)
		if err != nil {
			t.Errorf("%s: %v", w.name, err)
		} else if tier := tiers(got[0]); tier != "tolerant_punct,tolerant_punct" {
			t.Errorf("%s: %s", w.name, tier)
		}
	}
}

// Copies that name different source entities take the same tie-break when a
// reader sees the same source, and are refused when they could not.
func TestDisagreeingSourceEntities(t *testing.T) {
	doc, entities := tierFixture(t)
	fx := doc.Doc.Content[1]
	token := TokenText(tokenOf(sourceRefs(fx)[0]))
	quote := tokenOf(sourceRefs(fx)[0]).Quote
	a, b := cited(t, fx, "a", "First", "exact"), cited(t, fx, "b", "Second", "exact")
	b.Content[1].Attrs["source_entity_id"] = "src_other"
	same := entities[0]
	same.SourceEntityID = "src_other"
	same.Provenance.CreatedBy = "someone_else"
	for _, w := range tierWriters {
		got, err := w.apply(t, []texturedoc.Node{a, b}, append(entities[:1:1], same), "@insert end\nNew "+token)
		if err != nil {
			t.Errorf("%s: %v", w.name, err)
		} else if id := stringAttr(sourceRefs(got[2])[0], "source_entity_id"); id != entities[0].SourceEntityID {
			t.Errorf("%s: %s", w.name, id)
		}
	}
	differs := same
	differs.Display.Title = "Another title"
	base, both := []texturedoc.Node{a, b}, append(entities[:1:1], differs)
	for _, w := range tierWriters {
		_, err := w.apply(t, base, both, "@insert end\nNew "+token)
		refused(t, err, "line 2", "reader would see differently", "frame handle")
		// Nothing to choose: a block kept, moved or carrying its own citation.
		for _, script := range []string{"@insert end\nPlain.", "@move b1 after b2", "@replace b2\nIt says " + quote} {
			if _, err := w.apply(t, base, both, script); err != nil {
				t.Errorf("%s %q: %v", w.name, script, err)
			}
		}
	}
}

// Over random documents whose copies disagree and random scripts, no citation
// of a rewritten or new block is stronger than the weakest stored copy of its
// token.
func TestRandomRewritesNeverStrengthen(t *testing.T) {
	doc, entities := tierFixture(t)
	fx := doc.Doc.Content[1]
	rank := map[string]int{"-": 3, "exact": 3, "tolerant_ws_case": 2, "tolerant_punct": 1}
	stored := []string{"", "exact", "tolerant_ws_case", "tolerant_punct"}
	// Two tokens: the fixture's quote and part of it.
	whole := tokenOf(sourceRefs(fx)[0])
	part := whole
	part.Quote = strings.Join(strings.Fields(whole.Quote)[1:], " ")
	r := rand.New(rand.NewSource(1))
	accepted, checked := 0, 0
	const runs = 4000
	for run := range runs {
		var blocks []texturedoc.Node
		for i := range 1 + r.Intn(5) {
			tier := make([]string, r.Intn(3))
			for k := range tier {
				tier[k] = stored[r.Intn(len(stored))]
			}
			b := cited(t, fx, strconv.Itoa(i), []string{"One", "Two", "Three"}[r.Intn(3)], tier...)
			for k := range b.Content {
				if ref, ok := b.Content[k].Attrs[refAttr].(map[string]any); ok && r.Intn(3) == 0 {
					ref["quote"] = part.Quote
				}
			}
			if len(tier) == 0 {
				b = paragraph("p-"+strconv.Itoa(i), "Plain "+strconv.Itoa(r.Intn(3)))
			}
			blocks = append(blocks, b)
		}
		weakest := map[string]int{}
		kept := map[string]int{}
		for _, b := range blocks {
			kept[v2Raw(t, b)]++
			for _, ref := range sourceRefs(b) {
				key := tokenKey(tokenOf(ref))
				if have, ok := weakest[key]; !ok || rank[tiers(ref)] < have {
					weakest[key] = rank[tiers(ref)]
				}
			}
		}
		pool := []string{"Plain words.", "It says " + whole.Quote, "Also " + part.Quote,
			TokenText(whole), "Words " + TokenText(part) + " more " + TokenText(part)}
		for _, b := range DocBlocks(baseDoc(blocks...)) {
			pool = append(pool, b.Text, "New "+b.Text)
		}
		body := func() string {
			parts := make([]string, 1+r.Intn(3))
			for i := range parts {
				parts[i] = pool[r.Intn(len(pool))]
			}
			return strings.Join(parts, []string{"\n\n", " "}[r.Intn(2)])
		}
		n := len(blocks)
		at := func() string { return "b" + strconv.Itoa(1+r.Intn(n)) }
		var ops []string
		for range 1 + r.Intn(2) {
			switch r.Intn(6) {
			case 0:
				ops = append(ops, "@replace "+at()+"\n"+body())
			case 1:
				i := 1 + r.Intn(n)
				ops = append(ops, "@replace b"+strconv.Itoa(i)+"..b"+strconv.Itoa(i+r.Intn(n-i+1))+"\n"+body())
			case 2:
				ops = append(ops, "@insert end\n"+body())
			case 3:
				ops = append(ops, "@delete "+at())
			case 4:
				ops = append(ops, "@move "+at()+" before "+at())
			default:
				ops = append(ops, "@all\n"+body())
			}
		}
		script := strings.Join(ops, "\n")
		w := tierWriters[run%2]
		got, err := w.apply(t, blocks, entities, script)
		if err != nil {
			continue
		}
		accepted++
		for _, b := range got {
			if raw := v2Raw(t, b); kept[raw] > 0 {
				kept[raw]--
				continue
			}
			for _, ref := range sourceRefs(b) {
				checked++
				if limit, ok := weakest[tokenKey(tokenOf(ref))]; !ok || rank[tiers(ref)] > limit {
					t.Fatalf("%s %q over %s: stored %s is stronger than rank %d (known %v)", w.name, script, v2Raw(t, blocks), tiers(ref), limit, ok)
				}
			}
		}
	}
	t.Logf("accepted %d of %d scripts, checked %d citations of rewritten blocks", accepted, runs, checked)
	if checked < runs/4 {
		t.Errorf("only %d citations checked", checked)
	}
}
