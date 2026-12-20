package texturedoc

// Regression tests for the third round (K19 T3 rev3): what the re-review of rev2 still found. Each was written before its fix.
//
//	S1  an opaque scheme with whitespace before the colon, for every scheme                       TestOpaqueSchemesWithWhitespace
//	S2  prose tokens split across text nodes; "a < b" stays prose; entities in prose; &ltimg      TestProseSplit..., TestEntityBoundary, TestProseAttrsAcceptGoInts
//	S3  the public view's derived_from by full ref, and changed ids by allowlist                  TestPublicViewDerivedFromIsExact, TestPublicChangedIsAnAllowlist
//	S5  a renamed row id drops a citation; refKey collisions                                      TestRefsKeptSurvivesARenamedRow, TestRefKeyIsUnambiguous
//	S6  the duplicate-key scanner builds a path string per token                                  TestDuplicateKeyScanAllocatesLittle

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestOpaqueSchemesWithWhitespace(t *testing.T) {
	for _, bad := range []string{
		"mailto: a@b.test", "tel: +1555", "blob: x", "intent: x", "about: x", "sms: 123", "mailto :a@b.test", "TEL : 1", "javascript : x", "see data : x", "File : y",
	} {
		doc, err := ParseV2([]byte(claimText(bad)))
		if err == nil {
			err = ValidateV2(doc, v2Entities())
		}
		if err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, good := range []string{"a quote: fine", "Tuesday: the vote", "the telephone rang", "an aboutface", "smsx is a word"} {
		accepts(t, claimText(good))
	}
}

// proseText builds a top-level prose block of the type with the given inline text nodes.
func proseNodes(typ string, texts ...string) map[string]any {
	var inline []any
	for _, s := range texts {
		inline = append(inline, map[string]any{"type": "text", "text": s})
	}
	attrs := map[string]any{"id": "px9"}
	if typ == "heading" {
		attrs["level"] = 2.0
	}
	return map[string]any{"type": typ, "attrs": attrs, "content": inline}
}

func withBlock(t *testing.T, b map[string]any) string {
	return mutated(t, richV2, func(m map[string]any) { setContent(m, append(content(m), b)) })
}

func TestProseSplitTokensAreReadTogether(t *testing.T) {
	splits := [][]string{{"{{cite ", "x}}"}, {"{{", "cite x", "}}"}, {"<b", ">hello"}, {"<", "b>hello"}, {"see </", "p>"}, {"&", "lt;b"}, {"&#", "60;"}, {"{", "{x}", "}"}}
	for _, typ := range []string{"paragraph", "heading"} {
		for _, parts := range splits {
			refuses(t, withBlock(t, proseNodes(typ, parts...)), "")
		}
	}
	// inside a list item and a quote
	for _, parts := range splits {
		inner := proseNodes("paragraph", parts...)
		inner["attrs"] = map[string]any{"id": "pi9"}
		refuses(t, withBlock(t, map[string]any{"type": "blockquote", "attrs": map[string]any{"id": "bq9"}, "content": []any{inner}}), "")
		li := map[string]any{"type": "list_item", "attrs": map[string]any{"id": "li9"}, "content": []any{inner}}
		refuses(t, withBlock(t, map[string]any{"type": "bullet_list", "attrs": map[string]any{"id": "bl9"}, "content": []any{li}}), "")
	}
	// a code block keeps its code, split or not
	accepts(t, withBlock(t, map[string]any{"type": "code_block", "attrs": map[string]any{"id": "cb9"}, "content": []any{map[string]any{"type": "text", "text": "{{"}, map[string]any{"type": "text", "text": "x}} <b"}}}))
	// valid v1 prose: comparisons and ampersands in names
	for _, ok := range []string{"a < b", "x < y and y > z", "AT&T and R&D", "5 < 7"} {
		accepts(t, withBlock(t, proseNodes("paragraph", ok)))
		accepts(t, withBlock(t, proseNodes("paragraph", "x ", ok)))
	}
}

func TestEntityBoundary(t *testing.T) {
	for _, bad := range []string{"&ltimg", "&ltb", "&gtx", "&ampx", "&quotx", "&lt", "&#60", "x &lt;b"} {
		doc, err := ParseV2([]byte(claimText(bad)))
		if err == nil {
			err = ValidateV2(doc, v2Entities())
		}
		if err == nil {
			t.Errorf("typed string accepted %q", bad)
		}
		refuses(t, withBlock(t, proseNodes("paragraph", bad)), "")
	}
	for _, good := range []string{"AT&T", "R&D", "Q&A", "a < b", "x < y"} {
		accepts(t, claimText(good))
	}
}

func TestProseAttrsAcceptGoInts(t *testing.T) {
	doc := DocV2{Schema: SchemaV2, Doc: RootV2{Type: "doc", Attrs: RootAttrs{ID: "d"}, Content: []BlockV2{
		{Prose: &Node{Type: "heading", Attrs: map[string]any{"id": "h", "level": 2}, Content: []Node{{Type: "text", Text: "t"}}}},
		{Prose: &Node{Type: "ordered_list", Attrs: map[string]any{"id": "o", "start": int64(3)}, Content: []Node{{Type: "list_item", Attrs: map[string]any{"id": "i"}, Content: []Node{{Type: "paragraph", Attrs: map[string]any{"id": "p"}}}}}}},
	}}}
	if err := ValidateV2(doc, nil); err != nil {
		t.Errorf("Go ints refused: %v", err)
	}
	doc.Doc.Content[0].Prose.Attrs["level"] = 2.5
	if err := ValidateV2(doc, nil); err == nil {
		t.Error("a fractional level was accepted")
	}
}

func TestPublicViewDerivedFromIsExact(t *testing.T) {
	// the hidden row cites src_b at selector 1; the visible row cites src_b with no selector; the ledger's derived_from carries selector 1
	raw := strings.Replace(richV2, `"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "matrix"`, `"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b", "selector": 1}]},
  {"type": "matrix"`, 1)
	doc := accepts(t, raw)
	var ledger *Claims
	for _, b := range PublicViewV2(doc).Doc.Content {
		if b.Claims != nil {
			ledger = b.Claims
		}
	}
	if ledger == nil {
		t.Fatal("no public ledger")
	}
	visible := map[string]bool{}
	for _, r := range ledger.Rows {
		for _, ref := range r.Refs {
			visible[refKey(ref)] = true
		}
	}
	seen := map[string]bool{}
	for _, d := range ledger.DerivedFrom {
		if d.Selector != nil && !visible[refKey(d)] {
			t.Errorf("the public derived_from keeps %s, a ref no visible row holds", refKey(d))
		}
		seen[d.SourceEntityID] = true
	}
	for _, r := range ledger.Rows {
		for _, ref := range r.Refs {
			if !seen[ref.SourceEntityID] {
				t.Errorf("a visible row cites %s and the public derived_from does not", ref.SourceEntityID)
			}
		}
	}
	// and the public JSON never names the private selector
	b, _ := json.Marshal(ledger)
	if strings.Contains(string(b), `"selector":1`) {
		t.Errorf("the public ledger names selector 1: %s", b)
	}
	// the view is still a valid document of the visible sources
	if err := ValidateV2(PublicViewV2(doc), v2Entities(), "src_c", "src_d"); err != nil {
		t.Errorf("the public view does not validate: %v", err)
	}
}

func TestPublicChangedIsAnAllowlist(t *testing.T) {
	raw := mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "changed")
		c["added"] = []any{"ghost", "c1r2", "c1r1"}
		c["reworded"] = []any{"p1", "ghost2", "c1"}
		c["retired"] = []any{"c0r9"}
	})
	doc := accepts(t, raw)
	var got *Changed
	for _, b := range PublicViewV2(doc).Doc.Content {
		if b.Changed != nil {
			got = b.Changed
		}
	}
	if got == nil {
		t.Fatal("no changed block")
	}
	if strings.Join(got.Added, ",") != "c1r1" || strings.Join(got.Reworded, ",") != "p1,c1" || len(got.Retired) != 0 {
		t.Errorf("public changed = %+v", got)
	}
}

func TestRefsKeptSurvivesARenamedRow(t *testing.T) {
	base := mustParseV2(t, richV2)
	renamed := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		r := block(t, m, "claims")["rows"].([]any)[0].(map[string]any)
		r["id"] = "c1r1-renamed"
		r["refs"] = []any{map[string]any{"source_entity_id": "src_a"}}
	}))
	if err := CheckRefsKept(base, renamed); err == nil {
		t.Error("renaming a row id dropped a citation unseen")
	}
	same := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		block(t, m, "claims")["rows"].([]any)[0].(map[string]any)["id"] = "c1r1-renamed"
	}))
	if err := CheckRefsKept(base, same); err != nil {
		t.Errorf("a pure rename: %v", err)
	}
}

func TestRefKeyIsUnambiguous(t *testing.T) {
	one := 1
	a, b := refKey(Ref{SourceEntityID: "src_b#1"}), refKey(Ref{SourceEntityID: "src_b", Selector: &one})
	if a == b {
		t.Errorf("refKey collides: %q", a)
	}
	for _, id := range []string{"a", "a#1", "a\x00", "1:a", ""} {
		for _, id2 := range []string{"a", "a#1", "a\x00", "1:a", ""} {
			if id != id2 && refKey(Ref{SourceEntityID: id}) == refKey(Ref{SourceEntityID: id2}) {
				t.Errorf("refKey(%q) == refKey(%q)", id, id2)
			}
		}
	}
	if refKey(Ref{SourceEntityID: "x"}) == refKey(Ref{SourceEntityID: "x", Selector: &one}) {
		t.Error("a selector does not change the key")
	}
}

func TestDuplicateKeyScanAllocatesLittle(t *testing.T) {
	// 64 levels of a 100-character key, then a thousand numbers: about 8 KB. A path string per token and per element cost 10 MB.
	key := strings.Repeat("k", 100)
	var b strings.Builder
	for i := 0; i < 60; i++ {
		b.WriteString(`{"` + key + `":`)
	}
	b.WriteString("[" + strings.TrimSuffix(strings.Repeat("1,", 1000), ",") + "]")
	b.WriteString(strings.Repeat("}", 60))
	data := []byte(b.String())
	if len(data) > 10000 {
		t.Fatalf("the input is %d bytes", len(data))
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if err := rejectDuplicateKeys(data); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Errorf("scanning %d bytes allocated %d bytes", len(data), used)
	}
	// the path is still named when there is an error
	dup := `{"a":{"b":[{"c":1,"c":2}]}}`
	if err := rejectDuplicateKeys([]byte(dup)); err == nil || !strings.Contains(err.Error(), ".a.b[0]") {
		t.Errorf("the duplicate is not located: %v", err)
	}
}
