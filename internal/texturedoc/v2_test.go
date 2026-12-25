package texturedoc

// choir.texture_doc.v2 (K19 T3, docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md section 2.10). The failure list was written
// before the code; each item names the test that answers it.
//
//	#1  a v1 fixture fails to validate as v2, or projects to different `content`      TestEveryV1FixtureIsAV2Story
//	#2  a block carries a style, class, URL or HTML field and is accepted              TestV2RefusesPresentationAndUnknownFields
//	#3  an expr exceeds depth or node bounds, names an unknown param, divides by a
//	    range that includes zero, or overflows; the evaluators disagree                v2_expr_test.go; the shared fixture mobile/fixtures/texture-v2/scenario-eval.json
//	#4  a scenario constant has no ref and no `assumption` and is accepted             TestScenarioConstantsNeedARefOrAnAssumption (v2_expr_test.go)
//	#5  a qty the source does not carry is accepted                                    TestQtyMustBeCarriedByItsSource
//	#6  a claim restated by a second outlet adds a row instead of a ref                TestARestatedClaimCollapsesIntoOneRow
//	#7  a revision adds words with no new distinct verified claim and is accepted      TestNetAddRule
//	#8  a citation is dropped by an edit that did not touch its claim                  TestAnEditThatDoesNotTouchAClaimKeepsItsRefs
//	#9  a raw {{cite}} or a Markdown artifact reaches `content`                        TestV2RefusesHostileAndMarkupStrings; TestProjectionIsCleanText
//	#13 a hostile capture string reaches a client as markup, a link or a command       TestV2RefusesHostileAndMarkupStrings
//	#14 a scenario is shown with a stale as_of as if current                           TestEveryDatedFactCarriesItsDate
//	D1  non-`supported` claims rows are hideable from public readers                   TestPublicViewHidesNonSupportedClaims

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRichDocumentIsValid(t *testing.T) {
	doc := accepts(t, richV2)
	kinds := map[string]bool{}
	for _, b := range doc.Doc.Content {
		kinds[b.Kind()] = true
	}
	for _, k := range V2BlockKinds {
		if containsString(V4OnlyBlockKinds, k) {
			continue
		}
		if !kinds[k] {
			t.Errorf("the rich document does not cover block kind %q", k)
		}
	}
}

func TestV2RoundTripsThroughJSON(t *testing.T) {
	doc := mustParseV2(t, richV2)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal([]byte(richV2), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &b); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Errorf("a v2 document does not round trip:\n got %s\nwant %s", out, richV2)
	}
}

// ---- #1 ----

// v1Fixtures reads every v1 body_doc the repository holds as a fixture: the phone's shared projection corpus and the golden documents.
func v1Fixtures(t *testing.T) []struct {
	name     string
	doc      StructuredTextureDoc
	entities []SourceEntity
} {
	t.Helper()
	type fx = struct {
		name     string
		doc      StructuredTextureDoc
		entities []SourceEntity
	}
	var out []fx
	raw, err := os.ReadFile(phoneProjectionFixture)
	if err != nil {
		t.Fatal(err)
	}
	var f phoneProjectionFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, group := range [][]phoneProjectionCase{f.Projection, f.Merge} {
		for _, c := range group {
			out = append(out, fx{name: "projection.json: " + c.Name, doc: c.BodyDoc})
		}
	}
	files, err := filepath.Glob("golden/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if filepath.Base(file) == "known-differences.json" {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var g goldenFile
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatal(err)
		}
		if g.Artifact.BodyDoc == nil {
			continue
		}
		var ents []SourceEntity
		for _, e := range g.SourceEntities {
			ents = append(ents, e.Entity)
		}
		out = append(out, fx{name: file, doc: *g.Artifact.BodyDoc, entities: ents})
	}
	return out
}

func TestEveryV1FixtureIsAV2Story(t *testing.T) {
	fixtures := v1Fixtures(t)
	if len(fixtures) < 30 {
		t.Fatalf("only %d v1 fixtures were found: the corpus moved", len(fixtures))
	}
	for _, f := range fixtures {
		v1, err := Project(f.doc, f.entities)
		if err != nil {
			t.Errorf("%s: v1 refuses its own fixture: %v", f.name, err)
			continue
		}
		raw, err := json.Marshal(f.doc)
		if err != nil {
			t.Fatal(err)
		}
		relabeled := strings.Replace(string(raw), SchemaV1, SchemaV2, 1)
		doc, err := ParseV2([]byte(relabeled))
		if err != nil {
			t.Errorf("%s: parses as v1 but not as v2: %v", f.name, err)
			continue
		}
		v2, err := ProjectV2(doc, f.entities, ProjectOptions{})
		if err != nil {
			t.Errorf("%s: validates as v1 but not as v2: %v", f.name, err)
			continue
		}
		if v2.Text != v1.Text {
			t.Errorf("%s: v2 projects %q, v1 projects %q", f.name, v2.Text, v1.Text)
		}
		if fmt.Sprint(v2.SourceRefs) != fmt.Sprint(v1.SourceRefs) {
			t.Errorf("%s: v2 source refs %v, v1 %v", f.name, v2.SourceRefs, v1.SourceRefs)
		}
	}
}

func TestV1SchemaIsNotAV2Document(t *testing.T) {
	refuses(t, strings.Replace(richV2, SchemaV2, SchemaV1, 1), "schema")
}

// ---- #2 ----

// formatters is every key a model might use to style a document. None is a field of any block.
var testPresentationKeys = []string{"style", "class", "className", "css", "html", "color", "colour", "background", "font", "fontSize", "size", "width", "height", "href", "url", "src", "onclick", "link", "align", "theme", "density", "icon"}

// objectsOf walks the generic JSON and returns every object that is a typed v2 object (not v1 prose, whose attrs are checked separately).
func v2Objects(v any, path string, out *[]map[string]any, paths *[]string) {
	switch x := v.(type) {
	case map[string]any:
		typ, _ := x["type"].(string)
		isProse := false
		for _, k := range V2ProseKinds {
			if typ == k {
				isProse = true
			}
		}
		if !isProse && typ != "text" && typ != "doc" && typ != "hard_break" && typ != "source_ref" {
			*out = append(*out, x)
			*paths = append(*paths, path)
		}
		for k, c := range x {
			if isProse {
				continue
			}
			v2Objects(c, path+"."+k, out, paths)
		}
	case []any:
		for i, c := range x {
			v2Objects(c, fmt.Sprintf("%s[%d]", path, i), out, paths)
		}
	}
}

func TestV2RefusesPresentationAndUnknownFields(t *testing.T) {
	var base map[string]any
	if err := json.Unmarshal([]byte(richV2), &base); err != nil {
		t.Fatal(err)
	}
	// every object of every new block (and every row, span, cell, event, param, ref and expr node inside one)
	var objs []map[string]any
	var paths []string
	v2Objects(base, "doc", &objs, &paths)
	// objects without a "type" key (spans, rows, refs ...) are found by walking the block subtrees directly
	var all []string
	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch x := v.(type) {
		case map[string]any:
			all = append(all, path)
			for k, c := range x {
				walk(c, path+"/"+k)
			}
		case []any:
			for i, c := range x {
				walk(c, fmt.Sprintf("%s/%d", path, i))
			}
		}
	}
	for i, b := range content(base) {
		typ := b.(map[string]any)["type"].(string)
		isNew := false
		for _, k := range V2BlockKinds {
			if k == typ {
				isNew = true
			}
		}
		if isNew {
			walk(b, fmt.Sprintf("%d", i))
		}
	}
	if len(all) < 60 {
		t.Fatalf("found only %d objects in the new blocks: the walk is broken", len(all))
	}
	for _, path := range all {
		for _, key := range testPresentationKeys {
			raw := mutated(t, richV2, func(m map[string]any) {
				target := any(content(m))
				for _, part := range strings.Split(path, "/") {
					switch tt := target.(type) {
					case []any:
						var idx int
						fmt.Sscanf(part, "%d", &idx)
						target = tt[idx]
					case map[string]any:
						target = tt[part]
					}
				}
				target.(map[string]any)[key] = "x"
			})
			refuses(t, raw, key)
		}
	}
	// the document root and its attrs
	for _, key := range testPresentationKeys {
		refuses(t, mutated(t, richV2, func(m map[string]any) { m[key] = "x" }), key)
		refuses(t, mutated(t, richV2, func(m map[string]any) { m["doc"].(map[string]any)[key] = "x" }), key)
		refuses(t, mutated(t, richV2, func(m map[string]any) { m["doc"].(map[string]any)["attrs"].(map[string]any)[key] = "x" }), key)
	}
	// the v1 prose subset keeps its attrs and nothing else
	for _, key := range testPresentationKeys {
		refuses(t, mutated(t, richV2, func(m map[string]any) {
			block(t, m, "heading")["attrs"].(map[string]any)[key] = "x"
		}), key)
	}
	refuses(t, mutated(t, richV2, func(m map[string]any) { block(t, m, "heading")["style"] = "x" }), "style")
	// an unknown block kind
	refuses(t, mutated(t, richV2, func(m map[string]any) {
		setContent(m, append(content(m), map[string]any{"type": "callout", "id": "x1", "text": "Key takeaways"}))
	}), "callout")
}

func TestV2RefusesCaseVariantKeys(t *testing.T) {
	raw := strings.Replace(richV2, `"caption": "Budget lines"`, `"Caption": "Budget lines"`, 1)
	refuses(t, raw, "Caption")
}

// ---- #9 and #13 ----

var hostileStrings = []string{
	`https://evil.example/x`, `see http://x.test`, `javascript:alert(1)`, `data:text/html,<b>x</b>`, `vbscript:x`, `file:///etc/passwd`, `mailto:a@b.test?subject=x`,
	`<b>bold</b>`, `<script>alert(1)</script>`, `<img src=x onerror=alert(1)>`, `</p>`, `<!-- x -->`, `&lt;b&gt;`, `&#60;b&#62;`,
	`{{cite src_a "quote"}}`, `{{source:abc}}`, `[1]`, `Source: example.com`, `[source: a]`, `[a link](http://x.test)`, `![img](x)`,
	"**bold**", "`code`", "# heading", "> quote", "line one\nline two", "tab\there", "\u0000nul", "\u202eright-to-left",
}

// freeTextKeys are the keys whose values are model-written plain text.
var freeTextKeys = map[string]bool{"text": true, "claim": true, "caption": true, "alt": true, "label": true, "unit": true, "value": true}

func TestV2RefusesHostileAndMarkupStrings(t *testing.T) {
	var base map[string]any
	_ = json.Unmarshal([]byte(richV2), &base)
	type leaf struct{ path []any }
	var leaves [][]any
	var walk func(v any, path []any)
	walk = func(v any, path []any) {
		switch x := v.(type) {
		case map[string]any:
			typ, _ := x["type"].(string)
			if typ == "heading" || typ == "text" {
				return // v1 prose keeps v1's rules
			}
			for k, c := range x {
				if s, ok := c.(string); ok && freeTextKeys[k] && k != "type" {
					_ = s
					leaves = append(leaves, append(append([]any{}, path...), k))
					continue
				}
				walk(c, append(append([]any{}, path...), k))
			}
		case []any:
			for i, c := range x {
				walk(c, append(append([]any{}, path...), i))
			}
		}
	}
	for i, b := range content(base) {
		walk(b, []any{i})
	}
	if len(leaves) < 25 {
		t.Fatalf("found only %d free-text strings: the walk is broken", len(leaves))
	}
	for _, path := range leaves {
		for _, hostile := range hostileStrings {
			raw := mutated(t, richV2, func(m map[string]any) {
				var target any = content(m)
				for _, part := range path[:len(path)-1] {
					switch p := part.(type) {
					case int:
						target = target.([]any)[p]
					case string:
						target = target.(map[string]any)[p]
					}
				}
				target.(map[string]any)[path[len(path)-1].(string)] = hostile
			})
			doc, err := ParseV2([]byte(raw))
			if err == nil {
				err = ValidateV2(doc, v2Entities())
			}
			if err == nil {
				t.Errorf("accepted %q at %v", hostile, path)
			}
		}
	}
}

func TestV2StringsAreCanonical(t *testing.T) {
	for _, s := range []string{" leading", "trailing ", "", "a  b"} {
		refuses(t, strings.Replace(richV2, `"The vote was seven to four."`, strconvQuote(s), 1), "")
	}
	// ordinary punctuation in plain text is fine
	accepts(t, strings.Replace(richV2, `"The vote was seven to four."`, `"The vote was 7-4: a (narrow) win, said the clerk; AT&T's \"no\" came later."`, 1))
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestProjectionIsCleanText(t *testing.T) {
	doc := accepts(t, richV2)
	p, err := ProjectV2(doc, v2Entities(), ProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{{", "}}", "<", "&lt;", "](", "**", "http://", "https://", "javascript:", "null", "<nil>", "map[", "0xc0"} {
		if strings.Contains(p.Text, bad) {
			t.Errorf("the text projection holds %q:\n%s", bad, p.Text)
		}
	}
}

// ---- bounds ----

func TestV2BlockCountsAndSizes(t *testing.T) {
	dup := func(m map[string]any, typ string, n int, idPrefix string) {
		var out []any
		for _, b := range content(m) {
			out = append(out, b)
		}
		src := block(t, m, typ)
		for i := 0; i < n; i++ {
			c := clone(src).(map[string]any)
			c["id"] = fmt.Sprintf("%s%d", idPrefix, i)
			renameInner(c, idPrefix, i)
			out = append(out, c)
		}
		setContent(m, out)
	}
	cases := []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"a second frame", func(m map[string]any) { dup(m, "frame", 1, "fx") }, "frame"},
		{"a fourth matrix", func(m map[string]any) { dup(m, "matrix", 3, "mx") }, "matrix"},
		{"a second timeline", func(m map[string]any) { dup(m, "timeline", 1, "tx") }, "timeline"},
		{"a third scenario", func(m map[string]any) { dup(m, "scenario", 2, "sx") }, "scenario"},
		{"a third claims ledger", func(m map[string]any) { dup(m, "claims", 2, "cx") }, "claims"},
		{"a second changed", func(m map[string]any) { dup(m, "changed", 1, "chx") }, "changed"},
		{"seven matrix columns", func(m map[string]any) {
			mx := block(t, m, "matrix")
			cols := mx["columns"].([]any)
			for len(cols) < 7 {
				cols = append(cols, map[string]any{"label": "c", "numeric": false})
			}
			mx["columns"] = cols
			for _, r := range mx["rows"].([]any) {
				cells := r.(map[string]any)["cells"].([]any)
				for len(cells) < 7 {
					cells = append(cells, map[string]any{"value": "x"})
				}
				r.(map[string]any)["cells"] = cells
			}
		}, "column"},
		{"thirteen matrix rows", func(m map[string]any) {
			mx := block(t, m, "matrix")
			rows := mx["rows"].([]any)
			for len(rows) < 13 {
				rows = append(rows, clone(rows[1]))
			}
			mx["rows"] = rows
		}, "row"},
		{"a row with too few cells", func(m map[string]any) {
			mx := block(t, m, "matrix")
			r := mx["rows"].([]any)[0].(map[string]any)
			r["cells"] = r["cells"].([]any)[:2]
		}, "cell"},
		{"thirteen claim rows", func(m map[string]any) {
			c := block(t, m, "claims")
			rows := c["rows"].([]any)
			for i := 0; len(rows) < 13; i++ {
				r := clone(rows[0]).(map[string]any)
				r["id"] = fmt.Sprintf("cr%d", i)
				r["claim"] = fmt.Sprintf("Distinct claim number %d stands alone.", i)
				rows = append(rows, r)
			}
			c["rows"] = rows
		}, "row"},
		{"a claim of 41 words", func(m map[string]any) {
			block(t, m, "claims")["rows"].([]any)[0].(map[string]any)["claim"] = strings.TrimSpace(strings.Repeat("word ", 41))
		}, "words"},
		{"a frame of 61 words", func(m map[string]any) {
			block(t, m, "frame")["text"] = strings.TrimSpace(strings.Repeat("word ", 61))
		}, "words"},
		{"seven scenario params", func(m map[string]any) {
			s := block(t, m, "scenario")
			ps := s["params"].([]any)
			for i := 0; len(ps) < 7; i++ {
				p := clone(ps[1]).(map[string]any)
				p["name"] = fmt.Sprintf("p%d", i)
				ps = append(ps, p)
			}
			s["params"] = ps
		}, "param"},
		{"five scenario outputs", func(m map[string]any) {
			s := block(t, m, "scenario")
			os := s["outputs"].([]any)
			for i := 0; len(os) < 5; i++ {
				o := clone(os[0]).(map[string]any)
				o["name"] = fmt.Sprintf("o%d", i)
				os = append(os, o)
			}
			s["outputs"] = os
		}, "output"},
		{"an empty claims ledger", func(m map[string]any) { block(t, m, "claims")["rows"] = []any{} }, "row"},
		{"a para with no spans", func(m map[string]any) { block(t, m, "para")["spans"] = []any{} }, "span"},
		{"a timeline with no events", func(m map[string]any) { block(t, m, "timeline")["events"] = []any{} }, "event"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { refuses(t, mutated(t, richV2, c.edit), c.want) })
	}
}

// renameInner gives every row and event of a duplicated block a fresh id.
func renameInner(v any, prefix string, n int) {
	switch x := v.(type) {
	case map[string]any:
		if id, ok := x["id"].(string); ok && !strings.HasPrefix(id, prefix) {
			x["id"] = fmt.Sprintf("%s%d_%s", prefix, n, id)
		}
		for _, c := range x {
			renameInner(c, prefix, n)
		}
	case []any:
		for _, c := range x {
			renameInner(c, prefix, n)
		}
	}
}

func TestV2EveryBlockPaysForItsSources(t *testing.T) {
	for _, typ := range []string{"para", "claims", "matrix", "timeline", "scenario", "clip", "figure"} {
		typ := typ
		t.Run(typ+" without derived_from", func(t *testing.T) {
			refuses(t, mutated(t, richV2, func(m map[string]any) { delete(block(t, m, typ), "derived_from") }), "derived_from")
		})
		t.Run(typ+" with an empty derived_from", func(t *testing.T) {
			refuses(t, mutated(t, richV2, func(m map[string]any) { block(t, m, typ)["derived_from"] = []any{} }), "derived_from")
		})
	}
	t.Run("the frame alone may have none", func(t *testing.T) {
		accepts(t, richV2)
		accepts(t, mutated(t, richV2, func(m map[string]any) { block(t, m, "frame")["derived_from"] = []any{} }))
	})
	t.Run("a ref used inside a block must be in its derived_from", func(t *testing.T) {
		refuses(t, mutated(t, richV2, func(m map[string]any) {
			block(t, m, "para")["derived_from"] = []any{map[string]any{"source_entity_id": "src_a"}}
		}), "derived_from")
	})
	t.Run("a ref that resolves to no source entity", func(t *testing.T) {
		raw := strings.ReplaceAll(richV2, `"source_entity_id": "src_d"`, `"source_entity_id": "src_missing"`)
		refuses(t, raw, "src_missing")
	})
	t.Run("a selector out of range", func(t *testing.T) {
		refuses(t, strings.Replace(richV2, `"selector": 1`, `"selector": 2`, 1), "selector")
		refuses(t, strings.Replace(richV2, `"selector": 1`, `"selector": -1`, 1), "selector")
	})
	t.Run("a source entity nobody cites", func(t *testing.T) {
		doc := mustParseV2(t, richV2)
		extra := append(v2Entities(), v2Entities()[0])
		extra[len(extra)-1].SourceEntityID = "src_unused"
		if err := ValidateV2(doc, extra); err == nil || !strings.Contains(err.Error(), "src_unused") {
			t.Errorf("an uncited source entity: %v", err)
		}
		if err := ValidateV2(doc, extra, "src_unused"); err != nil {
			t.Errorf("an entity marked unused is allowed: %v", err)
		}
	})
}

func TestV2IdsAreUniqueAndSafe(t *testing.T) {
	refuses(t, strings.Replace(richV2, `"id": "c1r2"`, `"id": "c1r1"`, 1), "c1r1")
	refuses(t, strings.Replace(richV2, `"id": "t1e3"`, `"id": "p1"`, 1), "p1")
	for _, bad := range []string{"", "a b", "a/b", "javascript:x", "a<b", strings.Repeat("a", 97), "-a"} {
		refuses(t, strings.Replace(richV2, `"id": "c1r2"`, `"id": `+strconvQuote(bad), 1), "id")
	}
}

func TestV2DatesTimelinesAndEnums(t *testing.T) {
	cases := []struct{ name, old, new, want string }{
		{"a bad verdict", `"verdict": "partial"`, `"verdict": "mostly"`, "verdict"},
		{"a bad status", `"status": "confirmed"`, `"status": "rumoured"`, "status"},
		{"a bad as_of", `"as_of": "2026-12-01", "ref": {"source_entity_id": "src_a"}}`, `"as_of": "2026-13-01", "ref": {"source_entity_id": "src_a"}}`, "as_of"},
		{"a datetime as_of", `"as_of": "2026-12-02"}`, `"as_of": "2026-12-02T10:00Z"}`, "as_of"},
		{"a forecast without resolves_by", `, "resolves_by": "2026-12-12"`, ``, "resolves_by"},
		{"resolves_by before the event", `"resolves_by": "2026-12-12"`, `"resolves_by": "2026-12-09"`, "resolves_by"},
		{"resolves_by on a reported event", `"status": "reported"}`, `"status": "reported", "resolves_by": "2026-12-12"}`, "resolves_by"},
		{"events out of order", `"at": "2026-11-20"`, `"at": "2026-12-20"`, "order"},
		{"a bad interval", `"at": "2026-12-01"`, `"at": "2026-12-05/2026-12-01"`, "at"},
		{"an at with no date", `"at": "2026-12-01"`, `"at": "soon"`, "at"},
		{"a frame range reversed", `"from": "2026-11-01", "to": "2026-12-15"`, `"from": "2026-12-15", "to": "2026-11-01"`, "from"},
		{"a clip that ends before it starts", `"end_ms": 761000`, `"end_ms": 700000`, "end_ms"},
		{"a negative clip start", `"start_ms": 723000`, `"start_ms": -1`, "start_ms"},
		{"a clip of a web page", `"source": {"source_entity_id": "src_c"}`, `"source": {"source_entity_id": "src_a"}`, "audio"},
		{"a figure without alt", `"alt": "A bar chart of budget lines."`, `"alt": ""`, "alt"},
		{"a figure image that is a url", `"image": "sha256:0000000000000000000000000000000000000000000000000000000000000000"`, `"image": "https://x.test/a.png"`, "image"},
		{"a figure path that climbs", `"image": "sha256:0000000000000000000000000000000000000000000000000000000000000000"`, `"image": "Files/../secrets.png"`, "image"},
		{"a numeric column with a word in it", `{"value": "3"}`, `{"value": "three"}`, "numeric"},
		{"a pipe inside a cell", `{"value": "Parks"}`, `{"value": "Pa|rks"}`, "value"},
		{"an unknown span kind", `"kind": "strong"`, `"kind": "blink"`, "kind"},
		{"a qty without a ref", `"unit": "votes", "as_of": "2026-12-01", "ref": {"source_entity_id": "src_a"}`, `"unit": "votes", "as_of": "2026-12-01"`, "ref"},
		{"a qty without as_of", `"unit": "votes", "as_of": "2026-12-01", "ref"`, `"unit": "votes", "ref"`, "as_of"},
		{"a quote without a ref", `"text": "a narrow margin", "ref": {"source_entity_id": "src_b"}`, `"text": "a narrow margin"`, "ref"},
		{"a text span carrying a ref", `{"kind": "text", "text": " by "}`, `{"kind": "text", "text": " by ", "ref": {"source_entity_id": "src_a"}}`, "ref"},
		{"a claim row without refs", `"refs": [{"source_entity_id": "src_b", "selector": 1}]`, `"refs": []`, "refs"},
		{"a claim row without as_of", `"verdict": "partial", "as_of": "2026-12-01"`, `"verdict": "partial"`, "as_of"},
		{"a changed block with derived_from", `"since": "rev-6"`, `"since": "rev-6", "derived_from": []`, "derived_from"},
		{"a scenario without as_of", `"caption": "Cost per lane as the rate moves", "as_of": "2026-12-01"`, `"caption": "Cost per lane as the rate moves"`, "as_of"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(richV2, c.old) {
				t.Fatalf("the rich document no longer contains %q", c.old)
			}
			refuses(t, strings.Replace(richV2, c.old, c.new, 1), c.want)
		})
	}
}

func TestDocumentSizeIsBounded(t *testing.T) {
	huge := strings.Replace(richV2, `"The vote was seven to four."`, `"`+strings.Repeat("a ", MaxDocBytes)+`"`, 1)
	if _, err := ParseV2([]byte(huge)); err == nil {
		t.Error("a document over MaxDocBytes parsed")
	}
}

// ---- #5 ----

func TestQtyMustBeCarriedByItsSource(t *testing.T) {
	doc := mustParseV2(t, richV2)
	seen := 0
	carried := func(ref Ref, value float64, unit string) bool {
		seen++
		return !(value == 7 && unit == "votes")
	}
	err := ValidateV2With(doc, v2Entities(), V2Options{QuantityCarried: carried})
	if err == nil || !strings.Contains(err.Error(), "7") {
		t.Errorf("a quantity its source does not carry was accepted: %v", err)
	}
	if seen == 0 {
		t.Error("the hook was never asked")
	}
	if err := ValidateV2With(doc, v2Entities(), V2Options{QuantityCarried: func(Ref, float64, string) bool { return true }}); err != nil {
		t.Errorf("a carried quantity: %v", err)
	}
}

// ---- #6 ----

func TestARestatedClaimCollapsesIntoOneRow(t *testing.T) {
	restated := mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "claims")
		rows := c["rows"].([]any)
		r := clone(rows[0]).(map[string]any)
		r["id"] = "c1r9"
		r["claim"] = "the council approved the 2027 budget on 2026-12-01"
		r["refs"] = []any{map[string]any{"source_entity_id": "src_b"}}
		c["rows"] = append(rows, r)
	})
	refuses(t, restated, "restate")
	// across ledgers too
	across := mutated(t, richV2, func(m map[string]any) {
		c := clone(block(t, m, "claims")).(map[string]any)
		c["id"] = "c2"
		rows := c["rows"].([]any)[:1]
		rows[0].(map[string]any)["id"] = "c2r1"
		c["rows"] = rows
		setContent(m, append(content(m), c))
	})
	refuses(t, across, "restate")
}

// ---- #7 and #8 ----

func TestNetAddRule(t *testing.T) {
	base := mustParseV2(t, richV2)
	// more words, no new distinct claim: refused
	longer := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "para")
		spans := p["spans"].([]any)
		p["spans"] = append(spans, map[string]any{"kind": "text", "text": " And so the matter stands, as the clerk later added at some length."})
	}))
	if err := CheckNetAdd(base, longer, v2Entities()); err == nil {
		t.Error("a revision that adds words and no distinct verified claim was accepted")
	}
	// the same words with one new supported claim: accepted
	grown := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "para")
		p["spans"] = append(p["spans"].([]any), map[string]any{"kind": "text", "text": " The clerk confirmed the count afterwards."})
		c := block(t, m, "claims")
		c["rows"] = append(c["rows"].([]any), map[string]any{"id": "c1r5", "claim": "The clerk confirmed the count.", "refs": []any{map[string]any{"source_entity_id": "src_b"}}, "verdict": "supported", "as_of": "2026-12-03"})
	}))
	if err := CheckNetAdd(base, grown, v2Entities()); err != nil {
		t.Errorf("a revision that adds a distinct verified claim: %v", err)
	}
	// a new claim that is unsupported does not pay for words
	cheap := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "para")
		p["spans"] = append(p["spans"].([]any), map[string]any{"kind": "text", "text": " The clerk confirmed the count afterwards."})
		c := block(t, m, "claims")
		c["rows"] = append(c["rows"].([]any), map[string]any{"id": "c1r5", "claim": "The clerk confirmed the count.", "refs": []any{map[string]any{"source_entity_id": "src_b"}}, "verdict": "unsupported", "as_of": "2026-12-03"})
	}))
	if err := CheckNetAdd(base, cheap, v2Entities()); err == nil {
		t.Error("an unsupported claim paid for added words")
	}
	// shrinking and reordering are always allowed
	shorter := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "claims")
		c["rows"] = c["rows"].([]any)[:2]
	}))
	if err := CheckNetAdd(base, shorter, v2Entities()); err != nil {
		t.Errorf("a shorter revision: %v", err)
	}
	if err := CheckNetAdd(base, base, v2Entities()); err != nil {
		t.Errorf("an identical revision: %v", err)
	}
}

func TestAnEditThatDoesNotTouchAClaimKeepsItsRefs(t *testing.T) {
	base := mustParseV2(t, richV2)
	dropped := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "claims")
		c["rows"].([]any)[0].(map[string]any)["refs"] = []any{map[string]any{"source_entity_id": "src_a"}}
	}))
	if err := CheckRefsKept(base, dropped); err == nil || !strings.Contains(err.Error(), "c1r1") {
		t.Errorf("a ref dropped from an untouched claim: %v", err)
	}
	reworded := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		r := block(t, m, "claims")["rows"].([]any)[0].(map[string]any)
		r["claim"] = "The council passed the 2027 budget on 2026-12-01."
		r["refs"] = []any{map[string]any{"source_entity_id": "src_a"}}
	}))
	if err := CheckRefsKept(base, reworded); err != nil {
		t.Errorf("a reworded claim may change its refs: %v", err)
	}
	paraDropped := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "para")
		var spans []any
		for _, s := range p["spans"].([]any) {
			if sm := s.(map[string]any); sm["kind"] != "ref" {
				spans = append(spans, s)
			}
		}
		p["spans"] = spans
	}))
	if err := CheckRefsKept(base, paraDropped); err == nil || !strings.Contains(err.Error(), "p1") {
		t.Errorf("a ref span dropped from a paragraph whose words did not change: %v", err)
	}
	if err := CheckRefsKept(base, base); err != nil {
		t.Errorf("an identical revision: %v", err)
	}
}

func TestChangedIsComputedFromTheDiff(t *testing.T) {
	base := mustParseV2(t, richV2)
	next := mustParseV2(t, mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "claims")
		rows := c["rows"].([]any)
		rows[1].(map[string]any)["claim"] = "The vote was seven to four, said the clerk."
		c["rows"] = append(rows[:3], map[string]any{"id": "c1r5", "claim": "The clerk confirmed the count.", "refs": []any{map[string]any{"source_entity_id": "src_b"}}, "verdict": "supported", "as_of": "2026-12-03"})
	}))
	got := ComputeChanged(base, next, "rev-7")
	if got.Since != "rev-7" || fmt.Sprint(got.Added) != "[c1r5]" || fmt.Sprint(got.Retired) != "[c1r4]" || fmt.Sprint(got.Reworded) != "[c1 c1r2]" {
		t.Errorf("changed = %+v", got)
	}
}

// ---- #14 ----

func TestEveryDatedFactCarriesItsDate(t *testing.T) {
	doc := accepts(t, richV2)
	p, err := ProjectV2(doc, v2Entities(), ProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"as of 2026-12-01", "7 votes"} {
		if !strings.Contains(p.Text, want) {
			t.Errorf("the projection does not show %q:\n%s", want, p.Text)
		}
	}
	scenario := p.Text[strings.Index(p.Text, "Scenario"):]
	if !strings.Contains(strings.SplitN(scenario, "\n", 2)[0], "as of 2026-12-01") {
		t.Errorf("the scenario's first line does not carry its date: %q", scenario)
	}
}

// ---- D1 ----

func TestPublicViewHidesNonSupportedClaims(t *testing.T) {
	doc := accepts(t, richV2)
	owner, err := ProjectV2(doc, v2Entities(), ProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	public, err := ProjectV2(doc, v2Entities(), ProjectOptions{Audience: AudiencePublic})
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"seven to four", "mayor will veto", "library hours"} {
		if !strings.Contains(owner.Text, hidden) {
			t.Errorf("the owner's view lost %q", hidden)
		}
		if strings.Contains(public.Text, hidden) {
			t.Errorf("the public view shows %q", hidden)
		}
	}
	if !strings.Contains(public.Text, "approved the 2027 budget on 2026-12-01") {
		t.Errorf("the public view lost the supported row:\n%s", public.Text)
	}
	view := PublicViewV2(doc)
	if n := len(view.Doc.Content); n != len(doc.Doc.Content) {
		t.Errorf("the public view dropped a block that still has a supported row: %d of %d", n, len(doc.Doc.Content))
	}
	for _, b := range view.Doc.Content {
		if b.Claims != nil {
			for _, r := range b.Claims.Rows {
				if r.Verdict != VerdictSupported {
					t.Errorf("row %s (%s) is in the public view", r.ID, r.Verdict)
				}
			}
		}
	}
	// a ledger with no supported row disappears with its separator
	onlyContested := mutated(t, richV2, func(m map[string]any) {
		c := block(t, m, "claims")
		c["rows"] = c["rows"].([]any)[2:]
	})
	odoc := accepts(t, onlyContested)
	pub, err := ProjectV2(odoc, v2Entities(), ProjectOptions{Audience: AudiencePublic})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pub.Text, "\n\n\n") || strings.Contains(pub.Text, "will veto the budget") || strings.Contains(pub.Text, "library hours") {
		t.Errorf("a ledger with no public row leaves a gap or a row:\n%s", pub.Text)
	}
	if len(PublicViewV2(odoc).Doc.Content) != len(odoc.Doc.Content)-1 {
		t.Error("the public view keeps an empty ledger")
	}
	// numbering is contiguous in the public view
	for i, ref := range public.SourceRefs {
		if ref.Number < 1 || ref.Number > len(v2Entities()) {
			t.Errorf("public ref %d has number %d", i, ref.Number)
		}
	}
}
