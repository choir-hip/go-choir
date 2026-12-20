package texturedoc

// Regression tests for the two RED reviews of rev1 (K19 T3, 9d1c718cd). Each failure below was reproduced by a reviewer; each test was written before its fix.
//
//	R1  duplicate JSON keys: the last wins in Go and is invisible to the key check               TestV2RefusesDuplicateKeys
//	R2  split spans, prose markup and citation tokens, prose attrs of a nested shape             TestSplitSpans..., TestProseCarriesNoMarkup..., TestProseAttrsAreScalars
//	R3  semicolon-less entities, emphasis, strikethrough, reference links, "javascript :", U+2028 TestPlainTextRefusesMore
//	R4  a pipe in a matrix cell's unit injects a table column                                    TestMatrixUnitHasNoPipe
//	R5  the public view leaks private row ids and their provenance                               TestPublicViewLeaksNoPrivateIDs
//	R6  the evaluators panic or accept what the grammar does not have                            TestEvaluatorNeverPanics (and texture-scenario.test.ts)
//	R7  net-add counts words only; refs kept compares entity ids only; changed ids may clash     TestNetAdd..., TestRefsKept..., TestChangedIDsAreDisjoint

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestV2RefusesDuplicateKeys(t *testing.T) {
	cases := []struct{ name, old, new string }{
		{"the root attrs twice", `"attrs": {"id": "doc-1"}`, `"attrs": {"id": "doc-1"}, "attrs": {}`},
		{"a block id twice", `"type": "frame", "id": "fr1"`, `"type": "frame", "id": "fr1", "id": "fr2"`},
		{"a prose attr twice", `{"id": "h1", "level": 2}`, `{"id": "h1", "id": "h2", "level": 2}`},
		{"a prose node's attrs twice", `"type": "heading", "attrs": {"id": "h1", "level": 2}`, `"type": "heading", "attrs": {"id": "h1", "level": 2}, "attrs": {"ID": "hidden"}`},
		{"a nested ref twice", `{"source_entity_id": "src_c"}, "start_ms"`, `{"source_entity_id": "src_c", "source_entity_id": "src_a"}, "start_ms"`},
		{"an expression node twice", `{"op": "param", "name": "rate"}, {"op": "param", "name": "lanes"}`, `{"op": "param", "name": "rate", "name": "lanes"}, {"op": "param", "name": "lanes"}`},
		{"a case-variant pair", `"caption": "Budget lines"`, `"caption": "Budget lines", "Caption": "x"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(richV2, c.old) {
				t.Fatalf("the rich document no longer contains %q", c.old)
			}
			_, err := ParseV2([]byte(strings.Replace(richV2, c.old, c.new, 1)))
			if err == nil {
				t.Fatal("accepted")
			}
		})
	}
	// a document through json.Unmarshal (not ParseV2) is held to it too
	var doc DocV2
	if err := json.Unmarshal([]byte(strings.Replace(richV2, `"type": "frame", "id": "fr1"`, `"type": "frame", "id": "fr1", "id": "fr2"`, 1)), &doc); err == nil {
		t.Error("json.Unmarshal accepted a duplicate key in a block")
	}
}

// paraWith replaces the rich document's para spans.
func paraWith(t *testing.T, spans ...map[string]any) string {
	return mutated(t, richV2, func(m map[string]any) {
		var out []any
		for _, s := range spans {
			out = append(out, s)
		}
		block(t, m, "para")["spans"] = out
	})
}

func txt(s string) map[string]any { return map[string]any{"kind": "text", "text": s} }

func TestSplitSpansAreCheckedJoined(t *testing.T) {
	refref := map[string]any{"kind": "ref", "ref": map[string]any{"source_entity_id": "src_a"}}
	srcB := map[string]any{"kind": "ref", "ref": map[string]any{"source_entity_id": "src_b"}}
	_ = srcB
	splits := [][]string{
		{"{{ci", "te src_a}}"}, {"{", "{cite x", "}", "}"}, {"<", "b>bold"}, {"<b", ">bold"}, {"see jav", "ascript:alert(1)"}, {"a *", "*bold*", "*"}, {"~", "~strike~~"},
		{"a [", "1]"}, {"&", "lt;b"}, {"ht", "tp://x.test"}, {"Source", ": x"}, {"line `", "code`"},
	}
	for _, parts := range splits {
		var spans []map[string]any
		for _, p := range parts {
			spans = append(spans, txt(p))
		}
		spans = append(spans, refref)
		raw := paraWith(t, spans...)
		doc, err := ParseV2([]byte(raw))
		if err == nil {
			err = ValidateV2(doc, v2Entities())
		}
		if err == nil {
			t.Errorf("accepted the split %q", parts)
		}
	}
	// across kinds: text, then a strong span, then text
	if raw := paraWith(t, txt("{{"), map[string]any{"kind": "strong", "text": "cite"}, txt("}}"), refref); true {
		if doc, err := ParseV2([]byte(raw)); err == nil {
			if err := ValidateV2(doc, v2Entities()); err == nil {
				t.Error("accepted {{ strong }}")
			}
		}
	}
	// ordinary prose across spans is fine
	accepts(t, paraWith(t, txt("The council "), map[string]any{"kind": "strong", "text": "approved"}, txt(" the budget."), refref))
}

func TestProseCarriesNoMarkupOrCitationTokens(t *testing.T) {
	proseWith := func(typ, text string) string {
		return mutated(t, richV2, func(m map[string]any) {
			block(t, m, "heading")["type"] = typ
			if typ == "heading" {
				block(t, m, "heading")["content"] = []any{map[string]any{"type": "text", "text": text}}
			}
		})
	}
	for _, bad := range []string{"<b>bold</b>", "<script>alert(1)</script>", "{{cite src_a}}", "{{ cite x \"q\" }}", "see </p>", "<img src=x onerror=1>"} {
		refuses(t, proseWith("heading", bad), "")
		// a paragraph and a list item too
		raw := mutated(t, richV2, func(m map[string]any) {
			setContent(m, append(content(m), map[string]any{"type": "bullet_list", "attrs": map[string]any{"id": "bl9"}, "content": []any{map[string]any{"type": "list_item", "attrs": map[string]any{"id": "li9"}, "content": []any{
				map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "pp9"}, "content": []any{map[string]any{"type": "text", "text": bad}}}}}}}))
		})
		refuses(t, raw, "")
	}
	// a code block keeps its code
	accepts(t, mutated(t, richV2, func(m map[string]any) {
		setContent(m, append(content(m), map[string]any{"type": "code_block", "attrs": map[string]any{"id": "cb9", "language": "html"}, "content": []any{map[string]any{"type": "text", "text": "<b>{{x}}</b>"}}}))
	}))
	// a comparison in prose is not markup
	accepts(t, proseWith("heading", "Costs under 5 < 7 and over 3 > 2"))
}

func TestProseAttrsAreScalars(t *testing.T) {
	code := func(language any) string {
		return mutated(t, richV2, func(m map[string]any) {
			setContent(m, append(content(m), map[string]any{"type": "code_block", "attrs": map[string]any{"id": "cb9", "language": language}, "content": []any{map[string]any{"type": "text", "text": "x := 1"}}}))
		})
	}
	accepts(t, code("go"))
	for _, bad := range []any{map[string]any{"a": "b"}, []any{"go"}, 5.0, true, "<b>", "go\nsh", strings.Repeat("a", 40)} {
		refuses(t, code(bad), "")
	}
	for _, attrs := range []map[string]any{{"id": 5.0, "level": 2.0}, {"id": "h9", "level": "2"}, {"id": map[string]any{"x": 1}, "level": 2.0}, {"id": "h9", "level": 2.5}} {
		raw := mutated(t, richV2, func(m map[string]any) {
			setContent(m, append(content(m), map[string]any{"type": "heading", "attrs": attrs, "content": []any{map[string]any{"type": "text", "text": "t"}}}))
		})
		refuses(t, raw, "")
	}
	// a source_ref's label and display_mode are strings
	for _, a := range []map[string]any{{"label": map[string]any{"x": 1}}, {"label": []any{"x"}}, {"display_mode": 5.0}} {
		raw := mutated(t, richV2, func(m map[string]any) {
			attrs := map[string]any{"id": "sr9", "source_entity_id": "src_a", "display_mode": "numbered_ref"}
			for k, v := range a {
				attrs[k] = v
			}
			setContent(m, append(content(m), map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "pp9"}, "content": []any{map[string]any{"type": "source_ref", "attrs": attrs}}}))
		})
		refuses(t, raw, "")
	}
}

func claimText(s string) string {
	return strings.Replace(richV2, `"The vote was seven to four."`, strconvQuote(s), 1)
}

func TestPlainTextRefusesMore(t *testing.T) {
	for _, bad := range []string{
		"&#60", "&#x3C", "&#x3c b", "&lt", "&gt b", "&amp", "&quot x", "&nbsp", "x &#60;b", "&lt;b&gt;",
		"The *contested* vote", "The _contested_ vote", "*a*", "_a_", "(*warn*)", "say _it_.", "~~strike~~", "a ~~b",
		"[x][y]", "see [text][1]", "[a][]",
		"javascript : alert(1)", "javascript:alert(1)", "data: text/html", "data :x", "vbscript : x", "file : x", "File: y", "DATA:x",
		"line\u2028sep", "para\u2029sep", "next\u0085line",
	} {
		doc, err := ParseV2([]byte(claimText(bad)))
		if err == nil {
			err = ValidateV2(doc, v2Entities())
		}
		if err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, good := range []string{
		"snake_case_name works", "2 * 3 * 4 is 24", "AT&T and R&D and Q&A", "it's fine", "a*b is a product", "5 % of 3_000", "x_ and _y stay", "the cost was 5-7 (about 6)",
		"profit & loss", "1 < 2 and 3 > 2", "a~b", "the data was clear", "a file was filed", "a quote: fine", "Tuesday: the vote",
	} {
		accepts(t, claimText(good))
	}
}

func TestMatrixUnitHasNoPipe(t *testing.T) {
	refuses(t, strings.Replace(richV2, `"unit": "M", "ref": {"source_entity_id": "src_a"}}, {"value": "14"`, `"unit": "M|X", "ref": {"source_entity_id": "src_a"}}, {"value": "14"`, 1), "unit")
	refuses(t, strings.Replace(richV2, `"value": "14", "unit": "M"`, `"value": "14", "unit": "|"`, 1), "unit")
	// the table a unit could break stays rectangular for every accepted unit
	doc := accepts(t, richV2)
	p, _ := ProjectV2(doc, v2Entities(), ProjectOptions{})
	for _, line := range strings.Split(p.Text, "\n") {
		if strings.HasPrefix(line, "| ") {
			if got := strings.Count(line, " | "); got != 2 {
				t.Errorf("a matrix row has %d separators: %q", got, line)
			}
		}
	}
}

func TestPublicViewLeaksNoPrivateIDs(t *testing.T) {
	// the hidden row cites a source only it cites among the ledger's refs
	raw := mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "claims")
		rows := c["rows"].([]any)
		rows[3].(map[string]any)["refs"] = []any{map[string]any{"source_entity_id": "src_c"}}
		c["derived_from"] = append(c["derived_from"].([]any), map[string]any{"source_entity_id": "src_c"})
	})
	doc := accepts(t, raw)
	view := PublicViewV2(doc)
	b, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"c1r2", "c1r3", "c1r4", "c0r9"} {
		if strings.Contains(string(b), private) {
			t.Errorf("the public JSON holds the private id %s", private)
		}
	}
	for _, b := range view.Doc.Content {
		if b.Claims != nil {
			for _, r := range b.Claims.DerivedFrom {
				if r.SourceEntityID == "src_c" {
					t.Error("the ledger's derived_from still names a source only a hidden row cites")
				}
			}
		}
		if b.Changed != nil {
			if len(b.Changed.Retired) != 0 {
				t.Errorf("the public changed block names retired ids it cannot show to be public: %v", b.Changed.Retired)
			}
			for _, id := range append(append([]string{}, b.Changed.Added...), b.Changed.Reworded...) {
				if id == "c1r2" {
					t.Errorf("the public changed block names %s", id)
				}
			}
		}
	}
	pub, err := ProjectV2(doc, v2Entities(), ProjectOptions{Audience: AudiencePublic})
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"c1r2", "c0r9", "c1r3"} {
		if strings.Contains(pub.Text, private) {
			t.Errorf("the public text holds %s:\n%s", private, pub.Text)
		}
	}
	if !strings.Contains(pub.Text, "reworded 1 (p1)") {
		t.Errorf("the public changed line lost the visible id p1:\n%s", pub.Text)
	}
	// the owner still sees everything
	own, _ := ProjectV2(doc, v2Entities(), ProjectOptions{})
	if !strings.Contains(own.Text, "c1r2") || !strings.Contains(own.Text, "c0r9") {
		t.Error("the owner's changed line lost an id")
	}
	// the public view does not mutate the full document
	if len(doc.Doc.Content[3].Claims.Rows) != 4 {
		t.Error("PublicViewV2 changed the document it was given")
	}
}

func TestEvaluatorNeverPanics(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	param := ScenarioParam{Name: "x", Unit: "u", Min: f(0), Max: f(10), Default: f(5), Assumption: true}
	num := func(v float64) ExprNode { return ExprNode{Op: OpNum, Value: &v, Assumption: true} }
	x := ExprNode{Op: OpParam, Name: "x"}
	bad := map[string]ExprNode{
		"a num with no value":     {Op: OpNum},
		"pow with no exp":         {Op: OpPow, Args: []ExprNode{x}},
		"pow with exp 5":          {Op: OpPow, Exp: i(5), Args: []ExprNode{x}},
		"pow with exp -1":         {Op: OpPow, Exp: i(-1), Args: []ExprNode{x}},
		"add with one arg":        {Op: OpAdd, Args: []ExprNode{x}},
		"add with no args":        {Op: OpAdd},
		"clamp with two args":     {Op: OpClamp, Args: []ExprNode{x, num(1)}},
		"abs with three args":     {Op: OpAbs, Args: []ExprNode{x, x, x}},
		"if with a bad cmp":       {Op: OpIf, Cmp: "!=", Args: []ExprNode{x, num(1), num(1), num(2)}},
		"if with no cmp":          {Op: OpIf, Args: []ExprNode{x, num(1), num(1), num(2)}},
		"if with three args":      {Op: OpIf, Cmp: "<", Args: []ExprNode{x, num(1), num(1)}},
		"an unknown op":           {Op: "eval", Args: []ExprNode{x}},
		"an empty op":             {},
		"a param with no name":    {Op: OpParam},
		"a param outside the set": {Op: OpParam, Name: "constructor"},
	}
	deep := num(1)
	for d := 0; d < 40; d++ {
		deep = ExprNode{Op: OpAbs, Args: []ExprNode{deep}}
	}
	bad["a tree deeper than the grammar"] = deep
	for name, expr := range bad {
		s := Scenario{Params: []ScenarioParam{param}, Outputs: []ScenarioOutput{{Name: "o", Unit: "u", Expr: expr}}}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic: %v", name, r)
				}
			}()
			if _, err := s.Evaluate(map[string]float64{"x": 5}); err == nil {
				t.Errorf("%s: evaluated", name)
			}
			if _, err := s.Sweep(); err == nil {
				t.Errorf("%s: swept", name)
			}
			if err := s.ValidateMath(); err == nil {
				t.Errorf("%s: validated", name)
			}
		}()
	}
	// a scenario with missing param bounds
	for name, p := range map[string]ScenarioParam{
		"no min": {Name: "x", Unit: "u", Max: f(10), Default: f(5), Assumption: true}, "no max": {Name: "x", Unit: "u", Min: f(0), Default: f(5), Assumption: true},
		"no default": {Name: "x", Unit: "u", Min: f(0), Max: f(10), Assumption: true},
	} {
		s := Scenario{Params: []ScenarioParam{p}, Outputs: []ScenarioOutput{{Name: "o", Unit: "u", Expr: x}}}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic: %v", name, r)
				}
			}()
			// evaluating at a given value needs the range; sweeping needs the default too
			if _, err := s.Evaluate(map[string]float64{"x": 5}); err == nil && name != "no default" {
				t.Errorf("%s: evaluated", name)
			}
			if _, err := s.Sweep(); err == nil {
				t.Errorf("%s: swept", name)
			}
		}()
	}
	// and a document whose scenario is malformed is refused, not projected
	doc := mustParseV2(t, richV2)
	for _, b := range doc.Doc.Content {
		if b.Scenario != nil {
			b.Scenario.Outputs[0].Expr = ExprNode{Op: OpPow, Args: []ExprNode{x}}
		}
	}
	if _, err := ProjectV2(doc, v2Entities(), ProjectOptions{}); err == nil {
		t.Error("a malformed scenario was projected")
	}
	_ = fmt.Sprint
}

// ---- R7 ----

func TestNetAddCountsBlocksAndIgnoresChanged(t *testing.T) {
	base := mustParseV2(t, richV2)
	// a block that adds no words and no claim
	empty := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		setContent(m, append(content(m), map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "pz"}}))
	}))
	if err := CheckNetAdd(base, empty, v2Entities()); err == nil {
		t.Error("a block was added with no new verified claim")
	}
	// the same block comes with a new supported claim
	paid := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		setContent(m, append(content(m), map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "pz"}}))
		c := block(t, m, "claims")
		c["rows"] = append(c["rows"].([]any), map[string]any{"id": "c1r5", "claim": "The clerk confirmed the count.", "refs": []any{map[string]any{"source_entity_id": "src_b"}}, "verdict": "supported", "as_of": "2026-12-03"})
	}))
	if err := CheckNetAdd(base, paid, v2Entities()); err != nil {
		t.Errorf("a block paid for by a claim: %v", err)
	}
	// the host's changed block is not an addition
	without := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		var kept []any
		for _, b := range content(m) {
			if b.(map[string]any)["type"] != "changed" {
				kept = append(kept, b)
			}
		}
		setContent(m, kept)
	}))
	if err := CheckNetAdd(without, base, v2Entities()); err != nil {
		t.Errorf("adding the host's changed block: %v", err)
	}
}

func TestRefsKeptComparesFullRefsAndFormatting(t *testing.T) {
	base := mustParseV2(t, richV2)
	// the selector of a claim's ref was dropped, the claim is the same
	noSel := mustParseV2(t, strings.Replace(richV2, `"refs": [{"source_entity_id": "src_b", "selector": 1}]`, `"refs": [{"source_entity_id": "src_b"}]`, 1))
	if err := CheckRefsKept(base, noSel); err == nil || !strings.Contains(err.Error(), "c1r2") {
		t.Errorf("a selector dropped from an untouched claim: %v", err)
	}
	// a claim that only changed in case and punctuation is the same claim
	recased := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		r := block(t, m, "claims")["rows"].([]any)[0].(map[string]any)
		r["claim"] = "the council approved the 2027 budget on 2026-12-01"
		r["refs"] = []any{map[string]any{"source_entity_id": "src_a"}}
	}))
	if err := CheckRefsKept(base, recased); err == nil {
		t.Error("a ref dropped while only case and punctuation changed")
	}
	// a paragraph where only emphasis changed and a citation was dropped
	emphasis := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "para")
		var spans []any
		for _, s := range p["spans"].([]any) {
			sm := s.(map[string]any)
			switch {
			case sm["kind"] == "ref":
				continue
			case sm["kind"] == "emph":
				sm["kind"] = "strong"
			}
			spans = append(spans, sm)
		}
		p["spans"] = spans
	}))
	if err := CheckRefsKept(base, emphasis); err == nil || !strings.Contains(err.Error(), "p1") {
		t.Errorf("a citation dropped while only emphasis changed: %v", err)
	}
	// a quote's selector dropped inside a para of unchanged words
	quoteSel := strings.Replace(richV2, `"text": "a narrow margin", "ref": {"source_entity_id": "src_b"}`, `"text": "a narrow margin", "ref": {"source_entity_id": "src_b", "selector": 1}`, 1)
	if err := CheckRefsKept(mustParseV2(t, quoteSel), base); err == nil {
		t.Error("a quote's selector was dropped from a para whose words did not change")
	}
	// derived_from compared completely
	dfDrop := mustParseV2(t, strings.Replace(richV2, `"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "claims"`, `"derived_from": [{"source_entity_id": "src_a"}]},
  {"type": "claims"`, 1))
	if err := CheckRefsKept(base, dfDrop); err == nil || !strings.Contains(err.Error(), "derived_from") {
		t.Errorf("a para's derived_from lost a source: %v", err)
	}
	if err := CheckRefsKept(base, base); err != nil {
		t.Errorf("an identical revision: %v", err)
	}
}

func TestChangedIDsAreDisjoint(t *testing.T) {
	for _, c := range []struct{ name, old, new string }{
		{"an id twice in added", `"added": ["c1r2"]`, `"added": ["c1r2", "c1r2"]`},
		{"an id added and retired", `"retired": ["c0r9"]`, `"retired": ["c0r9", "c1r2"]`},
		{"an id retired and reworded", `"reworded": ["p1"]`, `"reworded": ["p1", "c0r9"]`},
		{"an id added and reworded", `"reworded": ["p1"]`, `"reworded": ["p1", "c1r2"]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(richV2, c.old) {
				t.Fatalf("no %q", c.old)
			}
			refuses(t, strings.Replace(richV2, c.old, c.new, 1), "changed")
		})
	}
}
