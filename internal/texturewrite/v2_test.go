package texturewrite

// Ways compiling a Write to choir.texture_doc.v2 can fail, written before the
// code (docs/design/one-write-verb-for-exact-textures-2026-12-23.md, steps 1
// and 2):
//
//  1. A v1 construct with no v2 form is dropped or flattened to text instead of
//     being refused with an error that names the block.
//  2. Converting v1 to v2 changes the text projection, a citation, a quote, a
//     ref, a mark, an id or an embed.
//  3. Writing a block back as the frame shows it changes its bytes, id or refs.
//  4. An edit flattens structure the script cannot write (a nested list, a
//     second paragraph in a quote, a line break) without saying so.
//  5. A block with no script form (an empty paragraph, a paragraph that reads
//     as a list marker) is lost when @all writes the document back.
//  6. An edit to one block loses a citation or bytes in an untouched block.
//  7. A typed block in the base is changed, dropped or targeted by a prose
//     directive without a refusal.
//  8. A source entity only a typed block cites is pruned.
//  9. The v2 text of a Write differs from the v1 text of the same Write.
// 10. A new citation's quote_tier or span is stripped to get past ValidateV2,
//     or the refusal names neither the line nor the block.
// 11. A quote refusal reads differently from the v1 one.
// 12. A result that ValidateV2 refuses (markup, a citation token in a code
//     span) is returned.
// 13. A line that starts with @ is read as a directive on write-back.
// 14. An evidence embed is removed.
// 15. An invalid base is compiled.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func v2Raw(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mustConvert(t testing.TB, doc texturedoc.StructuredTextureDoc, entities []texturedoc.SourceEntity) texturedoc.DocV2 {
	t.Helper()
	out, err := ConvertV1(doc, entities)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	return out
}

func v2Apply(doc texturedoc.DocV2, entities []texturedoc.SourceEntity, script string) (ResultV2, error) {
	return ApplyV2(context.Background(), InputV2{
		OwnerID: "owner", DocID: "doc", Seed: "rev-1", Base: doc, Entities: entities,
		Script: script, Resolver: newFakeCaptures(),
	})
}

// refused asserts a refusal whose text holds every want.
func refused(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted, want a refusal holding %q", want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("refusal %q does not say %q", err, w)
		}
	}
}

// citedV2 is a v2 document with one citation as Write records it: a ref with
// its span, and the tier.
func citedV2(t *testing.T) (texturedoc.DocV2, []texturedoc.SourceEntity) {
	t.Helper()
	doc, entities := citedBase(t)
	return mustConvert(t, doc, entities), entities
}

// Failure 2 and 3: blocks are the same bytes after conversion and after each
// is written back.
func TestV2WriteBackKeepsCitedBlockBytes(t *testing.T) {
	doc, entities := citedV2(t)
	for _, b := range V2Blocks(doc) {
		res, err := v2Apply(doc, entities, "@replace "+b.Alias+"\n"+b.Text)
		if err != nil {
			t.Fatalf("%s: %v", b.Alias, err)
		}
		if got, want := v2Raw(t, res.Doc), v2Raw(t, doc); got != want {
			t.Errorf("%s write-back changed the document:\n%s\n%s", b.Alias, got, want)
		}
		if got, want := v2Raw(t, res.Entities), v2Raw(t, entities); got != want {
			t.Errorf("%s write-back changed the entities:\n%s\n%s", b.Alias, got, want)
		}
	}
}

// Failure 6: an edit elsewhere leaves the cited block and its entity alone.
func TestV2EditKeepsUntouchedCitation(t *testing.T) {
	doc, entities := citedV2(t)
	res, err := v2Apply(doc, entities, "@replace b3\nA new closing line.")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v2Raw(t, res.Doc.Doc.Content[1]), v2Raw(t, doc.Doc.Content[1]); got != want {
		t.Errorf("cited block changed:\n%s\n%s", got, want)
	}
	if len(res.Entities) != 1 {
		t.Errorf("entities %d, want 1", len(res.Entities))
	}
}

// Failure 10: a new citation keeps the tier and the span the quote check
// found, the same ref as v1's Write of the same script.
func TestV2NewCitationCarriesTierAndSpan(t *testing.T) {
	script := "@insert after b1\nThe merger may proceed {{cite https://example.org/court \"Merger May Proceed\"}}."
	res, err := v2Apply(mustConvert(t, baseDoc(paragraph("p1", "Opening line.")), nil), nil, script)
	if err != nil {
		t.Fatal(err)
	}
	refs := sourceRefs(*res.Doc.Doc.Content[1].Prose)
	if len(refs) != 1 || stringAttr(refs[0], tierAttr) != "tolerant_ws_case" {
		t.Fatalf("refs %+v", refs)
	}
	if ref, ok := RefOf(refs[0]); !ok || ref.Span == nil || ref.Span.TextHash == "" || ref.Span.End <= ref.Span.Start {
		t.Fatalf("no span: %+v", refs[0].Attrs)
	}
	v1, err := Apply(context.Background(), Input{OwnerID: "owner", DocID: "doc", Seed: "rev-1",
		Base: baseDoc(paragraph("p1", "Opening line.")), Resolver: newFakeCaptures(), Script: script})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v2Raw(t, res.Doc.Doc.Content), v2Raw(t, mustConvert(t, v1.Doc, v1.Entities).Doc.Content); got != want {
		t.Errorf("v2 differs from v1:\n%s\n%s", got, want)
	}
}

// Failure 11: the quote check is v1's, with v1's words.
func TestV2QuoteRefusalIsV1s(t *testing.T) {
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening line.")), nil)
	for _, script := range []string{
		"@insert end\nNo {{cite https://example.org/court \"never said\"}}.",
		"@insert end\nNo {{cite https://example.org/nowhere \"never said\"}}.",
		"@replace b9\nx",
		"@insert end\nsee [3]",
		"@insert end\n{{embed r1.c1}}",
		"hello",
	} {
		_, want := Apply(context.Background(), Input{OwnerID: "owner", DocID: "doc", Seed: "rev-1",
			Base: baseDoc(paragraph("p1", "Opening line.")), Script: script, Resolver: newFakeCaptures()})
		_, got := v2Apply(doc, nil, script)
		if want == nil || got == nil || want.Error() != got.Error() {
			t.Errorf("%q: v2 says %v, v1 says %v", script, got, want)
		}
	}
}

// Failure 1: constructs with no v2 form, each refused naming its block.
func TestConvertRefusesWithBlockName(t *testing.T) {
	code := func(text string) texturedoc.Node {
		return texturedoc.Node{Type: "paragraph", Attrs: map[string]any{"id": "bad"}, Content: []texturedoc.Node{
			{Type: "text", Text: text, Marks: []texturedoc.Mark{{Type: "code"}}}}}
	}
	for name, n := range map[string]texturedoc.Node{
		"markup":          paragraph("bad", "A vector<T> of them."),
		"entity":          paragraph("bad", "Fish &amp; chips."),
		"token text":      paragraph("bad", "Write {{cite}} here."),
		"code with tag":   code("<div>"),
		"code with brace": code("{{ x }}"),
		"table":           {Type: "table", Attrs: map[string]any{"id": "bad"}},
		"extra attr":      {Type: "paragraph", Attrs: map[string]any{"id": "bad", "align": "center"}},
		"long language":   {Type: "code_block", Attrs: map[string]any{"id": "bad", "language": strings.Repeat("x", 33)}},
	} {
		_, err := ConvertV1(baseDoc(paragraph("p1", "Fine."), n), nil)
		var forms NoV2Forms
		if !errors.As(err, &forms) || len(forms) != 1 || forms[0].Alias != "b2" || forms[0].ID != "bad" {
			t.Errorf("%s: %v", name, err)
		}
	}
	root := baseDoc(paragraph("p1", "Fine."))
	root.Doc.Attrs["title"] = "x"
	_, err := ConvertV1(root, nil)
	refused(t, err, "doc", "title")
}

// Failure 12: a Write whose result v2 cannot hold is refused at its line.
func TestV2RefusesNewTextV2CannotHold(t *testing.T) {
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening line.")), nil)
	_, err := v2Apply(doc, nil, "@insert end\nFine.\n\nA vector<T> of them.")
	refused(t, err, "line 4", "b3", "paragraph")
}

func listItem(id string, blocks ...texturedoc.Node) texturedoc.Node {
	return texturedoc.Node{Type: "list_item", Attrs: map[string]any{"id": id}, Content: blocks}
}

func structuredBase() texturedoc.StructuredTextureDoc {
	nested := texturedoc.Node{Type: "bullet_list", Attrs: map[string]any{"id": "l1"}, Content: []texturedoc.Node{
		listItem("li1", paragraph("lp1", "East"), texturedoc.Node{Type: "bullet_list", Attrs: map[string]any{"id": "l2"}, Content: []texturedoc.Node{
			listItem("li2", paragraph("lp2", "Harbour")),
		}}),
	}}
	quote := texturedoc.Node{Type: "blockquote", Attrs: map[string]any{"id": "q1"}, Content: []texturedoc.Node{paragraph("qp1", "One."), paragraph("qp2", "Two.")}}
	broken := texturedoc.Node{Type: "paragraph", Attrs: map[string]any{"id": "br"}, Content: []texturedoc.Node{
		{Type: "text", Text: "Line one"}, {Type: "hard_break"}, {Type: "text", Text: "line two"}}}
	return baseDoc(paragraph("p1", "Opening."), nested, quote, broken)
}

// Failure 4: unchanged, moved or deleted is fine; rewritten is refused.
func TestV2StructureTheScriptCannotWrite(t *testing.T) {
	doc := mustConvert(t, structuredBase(), nil)
	blocks := V2Blocks(doc)
	for _, b := range blocks[1:] {
		if b.Fixed == "" {
			t.Errorf("%s is not marked fixed", b.Alias)
		}
		res, err := v2Apply(doc, nil, "@replace "+b.Alias+"\n"+b.Text)
		if err != nil || v2Raw(t, res.Doc) != v2Raw(t, doc) {
			t.Errorf("%s written back: %v", b.Alias, err)
		}
		_, err = v2Apply(doc, nil, "@replace "+b.Alias+"\nSomething else.")
		refused(t, err, "line 1", b.Alias, b.Kind)
		if _, err := v2Apply(doc, nil, "@delete "+b.Alias); err != nil {
			t.Errorf("delete %s: %v", b.Alias, err)
		}
		if _, err := v2Apply(doc, nil, "@move "+b.Alias+" before b1"); err != nil {
			t.Errorf("move %s: %v", b.Alias, err)
		}
	}
	if blocks[0].Fixed != "" {
		t.Errorf("a plain paragraph is marked fixed: %s", blocks[0].Fixed)
	}
	var all []string
	for _, b := range blocks {
		all = append(all, b.Text)
	}
	res, err := v2Apply(doc, nil, "@all\n"+strings.Join(all, "\n\n"))
	if err != nil || v2Raw(t, res.Doc) != v2Raw(t, doc) {
		t.Errorf("@all write-back: %v", err)
	}
	_, err = v2Apply(doc, nil, "@all\nOnly this.")
	refused(t, err, "b2", "b3", "b4")
}

// Failure 5: a block with no script form is never lost by writing back.
func TestV2BlocksWithNoScriptForm(t *testing.T) {
	empty := texturedoc.Node{Type: "paragraph", Attrs: map[string]any{"id": "e"}}
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening."), empty, paragraph("m", "- not a list"), paragraph("n", "12. Not a list either.")), nil)
	_, err := v2Apply(doc, nil, "@all\nOpening.\n\n- not a list\n\n12. Not a list either.")
	refused(t, err, "b2")
	_, err = v2Apply(doc, nil, "@replace b3\n- not a list")
	if err != nil {
		t.Errorf("the same text keeps the old block: %v", err)
	}
	_, err = v2Apply(doc, nil, "@replace b3\n- a changed list")
	refused(t, err, "b3")
	// An empty paragraph holds nothing, so naming it to fill it is fine.
	if _, err := v2Apply(doc, nil, "@replace b2\nNow with words."); err != nil {
		t.Errorf("fill the empty paragraph: %v", err)
	}
}

// Failure 13.
func TestV2LinesStartingWithAt(t *testing.T) {
	code := texturedoc.Node{Type: "code_block", Attrs: map[string]any{"id": "c"}, Content: []texturedoc.Node{{Type: "text", Text: "@media print {\n}"}}}
	doc := mustConvert(t, baseDoc(paragraph("p1", "@all is a directive."), code), nil)
	for _, b := range V2Blocks(doc) {
		res, err := v2Apply(doc, nil, "@replace "+b.Alias+"\n"+b.Text)
		if err != nil || v2Raw(t, res.Doc) != v2Raw(t, doc) {
			t.Errorf("%s written back: %v", b.Alias, err)
		}
	}
}

func typedBase(t *testing.T) (texturedoc.DocV2, []texturedoc.SourceEntity) {
	t.Helper()
	_, entities := citedBase(t)
	src := texturedoc.Ref{SourceEntityID: entities[0].SourceEntityID}
	doc := mustConvert(t, baseDoc(heading("h1", 1, "Merger"), paragraph("p1", "Opening."), heading("h2", 2, "Claims"), paragraph("p2", "Closing.")), nil)
	claims := texturedoc.BlockV2{Claims: &texturedoc.Claims{Type: texturedoc.BlockClaims, ID: "c1", DerivedFrom: []texturedoc.Ref{src},
		Rows: []texturedoc.ClaimRow{{ID: "r1", Claim: "The merger may proceed.", Refs: []texturedoc.Ref{src}, Verdict: texturedoc.VerdictSupported, AsOf: "2026-12-01"}}}}
	doc.Doc.Content = append(doc.Doc.Content[:3], claims, doc.Doc.Content[3])
	if err := texturedoc.ValidateV2(doc, entities); err != nil {
		t.Fatal(err)
	}
	return doc, entities
}

// Failures 7 and 8.
func TestV2TypedBlocks(t *testing.T) {
	doc, entities := typedBase(t)
	res, err := v2Apply(doc, entities, "@replace b2\nA new opening.\n\n@insert after b4\nAfter the ledger.\n\n@insert before b4\nBefore it.")
	if err != nil {
		t.Fatal(err)
	}
	if got := v2Raw(t, res.Doc.Doc.Content[4]); got != v2Raw(t, doc.Doc.Content[3]) {
		t.Errorf("typed block changed: %s", got)
	}
	if v2Raw(t, res.Entities) != v2Raw(t, entities) {
		t.Errorf("the ledger's source was pruned: %s", v2Raw(t, res.Entities))
	}
	line := V2Blocks(doc)[3].Text
	for _, script := range []string{
		"@replace b4\nprose", "@replace b4\n" + line, "@delete b4", "@move b4 before b1",
		"@replace b3..b5\nprose", "@section b3\n## Claims\n\nprose", "@section b1\n# Merger", "@all\nprose",
	} {
		_, err := v2Apply(doc, entities, script)
		refused(t, err, "line 1", "b4", "claims")
	}
}

// Failure 14.
func TestV2EvidenceEmbedStays(t *testing.T) {
	embed := texturedoc.Node{Type: "embed", Attrs: map[string]any{"id": "e1", "kind": "capsule_evidence", "alt": "shot", "caption": "after",
		"target": map[string]any{"digest": strings.Repeat("a", 64), "operation_id": "op", "computer_id": "c", "route": "/x", "width": 10, "height": 10}}}
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening."), embed), nil)
	_, err := v2Apply(doc, nil, "@delete b2")
	refused(t, err, "evidence embed b2")
}

// Failure 15.
func TestV2RefusesInvalidBase(t *testing.T) {
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening.")), nil)
	doc.Schema = texturedoc.SchemaV1
	_, err := v2Apply(doc, nil, "@insert end\nx")
	refused(t, err, "base", "schema")
}

// Failure 9: one script, both paths, the same blocks and the same text.
func TestV2ProjectsAsV1(t *testing.T) {
	base := baseDoc(heading("h1", 1, "Merger"), paragraph("p1", "Opening."), paragraph("p2", "Closing."))
	script := "@replace b2\nA **new** opening with `code`.\n\n## Part\n\n- one\n- two\n\n> said\n\n```go\nx := 1\n```\n\n---\n\n@move b3 before b1"
	v1, err := Apply(context.Background(), Input{OwnerID: "owner", DocID: "doc", Seed: "rev-1", Base: base, Script: script})
	if err != nil {
		t.Fatal(err)
	}
	res, err := v2Apply(mustConvert(t, base, nil), nil, script)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := texturedoc.Project(v1.Doc, v1.Entities)
	if err != nil {
		t.Fatal(err)
	}
	if res.Projection.Text != p1.Text {
		t.Errorf("v2 text:\n%s\nv1 text:\n%s", res.Projection.Text, p1.Text)
	}
	if got, want := v2Raw(t, res.Doc.Doc.Content), v2Raw(t, v1.Doc.Doc.Content); got != want {
		t.Errorf("blocks differ:\n%s\n%s", got, want)
	}
}

// A line break is all this paragraph holds; it is not an empty one to fill.
func TestV2ReplaceRefusesToDropALoneBreak(t *testing.T) {
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening."), texturedoc.Node{Type: "paragraph", Attrs: map[string]any{"id": "br"},
		Content: []texturedoc.Node{{Type: "hard_break"}}}), nil)
	_, err := v2Apply(doc, nil, "@replace b2\nWords.")
	refused(t, err, "line 1", "b2", "line breaks")
}

// The root id is the document's own: it is kept as it is.
func TestConvertKeepsTheRootID(t *testing.T) {
	doc := baseDoc(paragraph("p1", "Fine."))
	doc.Doc.Attrs["id"] = " root "
	out := mustConvert(t, doc, nil)
	if got := out.Doc.Attrs.ID; got != " root " {
		t.Errorf("root id %q", got)
	}
}

// A new prose block never takes the id of a typed block's row or event.
func TestV2MintedIDsAvoidNestedTypedIDs(t *testing.T) {
	doc, entities := typedBase(t)
	probe, err := v2Apply(doc, entities, "@insert end\nProbe.")
	if err != nil {
		t.Fatal(err)
	}
	minted := probe.Doc.Doc.Content[len(probe.Doc.Doc.Content)-1].ID()
	var row *string
	for _, b := range doc.Doc.Content {
		switch {
		case b.Claims != nil:
			row = &b.Claims.Rows[0].ID
		case b.Timeline != nil:
			row = &b.Timeline.Events[0].ID
		}
	}
	if row == nil {
		t.Fatal("the typed base has no row or event")
	}
	*row = minted
	res, err := v2Apply(doc, entities, "@insert end\nProbe.")
	if err != nil {
		t.Fatalf("the minted id collided with a row: %v", err)
	}
	if res.Doc.Doc.Content[len(res.Doc.Doc.Content)-1].ID() == minted {
		t.Errorf("minted %s, a row's id", minted)
	}
}
