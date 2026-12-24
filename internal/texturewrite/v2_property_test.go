package texturewrite

// Random edit scripts over fixture documents. Whatever ApplyV2 accepts is a
// valid v2 document, keeps every block no directive claims byte for byte (its
// citations with it) and every typed block, and matches what Apply makes of
// the same script over the v1 document.

import (
	"context"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

type v2Case struct {
	doc      texturedoc.DocV2
	entities []texturedoc.SourceEntity
	unused   []string
}

func v2Cases(t testing.TB) []v2Case {
	t.Helper()
	var out []v2Case
	for _, f := range v1Fixtures(t) {
		unused := unusedOf(f.doc, f.entities)
		if doc, err := ConvertV1(f.doc, f.entities, unused...); err == nil {
			out = append(out, v2Case{doc, f.entities, unused})
		}
	}
	doc := mustConvert(t, structuredBase(), nil)
	out = append(out, v2Case{doc: doc})
	tt, ok := t.(*testing.T)
	if ok {
		typed, entities := typedBase(tt)
		cited, citedEntities := citedV2(tt)
		out = append(out, v2Case{doc: typed, entities: entities}, v2Case{doc: cited, entities: citedEntities})
	}
	return out
}

func randomBody(r *rand.Rand, c v2Case) string {
	blocks := V2Blocks(c.doc)
	pool := []string{
		"Plain words.", "Two words\nover two lines.", "## A heading", "- one\n- two", "3. three\n4. four", "> quoted", "```go\nx := 1\n```", "---",
		"**strong** and *em* and `code`.", "\\@ at the start", "A vector<T>.", "see [3]", "`{{x}}`", "1999. A year", "",
		"{{cite https://example.org/court \"merger may proceed\"}}", "Words {{cite https://example.org/court \"not there\"}}",
		"Words {{ref nothing}}", `{{image ` + strings.Repeat("b", 64) + ` "a" "b"}}`,
	}
	for _, e := range c.entities {
		pool = append(pool, "Kept {{ref "+e.SourceEntityID+"}}.")
	}
	for _, b := range blocks {
		pool = append(pool, b.Text)
	}
	parts := make([]string, 1+r.Intn(3))
	for i := range parts {
		parts[i] = pool[r.Intn(len(pool))]
	}
	return strings.Join(parts, "\n\n")
}

func randomScript(r *rand.Rand, c v2Case) string {
	n := len(c.doc.Doc.Content)
	alias := func() string { return "b" + strconv.Itoa(1+r.Intn(n+1)) }
	var ops []string
	for range 1 + r.Intn(3) {
		switch r.Intn(9) {
		case 0:
			ops = append(ops, "@replace "+alias()+"\n"+randomBody(r, c))
		case 1:
			i := 1 + r.Intn(n)
			ops = append(ops, "@replace b"+strconv.Itoa(i)+"..b"+strconv.Itoa(i+r.Intn(3))+"\n"+randomBody(r, c))
		case 2:
			ops = append(ops, "@insert after "+alias()+"\n"+randomBody(r, c))
		case 3:
			ops = append(ops, "@insert end\n"+randomBody(r, c))
		case 4:
			ops = append(ops, "@delete "+alias())
		case 5:
			ops = append(ops, "@move "+alias()+" before "+alias())
		case 6:
			ops = append(ops, "@section "+alias()+"\n"+randomBody(r, c))
		case 7:
			ops = append(ops, "@all\n"+randomBody(r, c))
		default:
			i := r.Intn(n)
			ops = append(ops, "@replace b"+strconv.Itoa(i+1)+"\n"+V2Blocks(c.doc)[i].Text)
		}
	}
	return strings.Join(ops, "\n")
}

// checkV2Write reports whether the script was accepted, and fails t when an
// accepted result breaks a property.
func checkV2Write(t testing.TB, c v2Case, script string) bool {
	t.Helper()
	res, err := ApplyV2(context.Background(), InputV2{OwnerID: "o", DocID: "d", Seed: "s", Base: c.doc, Entities: c.entities, Unused: c.unused,
		Script: script, Resolver: newFakeCaptures(), Media: anyMedia{}})
	if err != nil {
		return false
	}
	parsed, err := texturedoc.ParseV2([]byte(v2Raw(t, res.Doc)))
	if err == nil {
		err = texturedoc.ValidateV2(parsed, res.Entities)
	}
	if err != nil {
		t.Fatalf("%q made an invalid document: %v", script, err)
	}
	// The blocks a directive claims, read from the script itself.
	var errs Errors
	ops := parse(script, &errs)
	base := v2Base(c.doc)
	claimed := rewritten(base, ops)
	for _, op := range ops {
		if op.Kind == OpDelete {
			for _, a := range op.Targets {
				claimed[a] = op
			}
		}
	}
	have := map[string]int{}
	for _, b := range res.Doc.Doc.Content {
		have[v2Raw(t, b)]++
	}
	for i, b := range c.doc.Doc.Content {
		if _, ok := claimed[base[i].Alias]; ok && b.Prose != nil {
			continue
		}
		raw := v2Raw(t, b)
		if have[raw] == 0 {
			t.Fatalf("%q changed or lost untouched block %s: %s", script, base[i].Alias, raw)
		}
		have[raw]--
	}
	// The same script over the same blocks as v1.
	v1 := texturedoc.StructuredTextureDoc{Schema: texturedoc.SchemaV1, Doc: texturedoc.Node{Type: "doc", Attrs: map[string]any{"id": c.doc.Doc.Attrs.ID}}}
	for _, b := range c.doc.Doc.Content {
		if b.Prose == nil {
			return true
		}
		v1.Doc.Content = append(v1.Doc.Content, *b.Prose)
	}
	for _, r := range sourceRefs(v1.Doc) {
		if stringAttr(r, "display_mode") == "expanded_ref" {
			return true // Apply drops quoteless whole-capture embeds everywhere
		}
	}
	old, err := Apply(context.Background(), Input{OwnerID: "o", DocID: "d", Seed: "s", Base: v1, Entities: c.entities,
		Script: script, Resolver: newFakeCaptures(), Media: anyMedia{}})
	if err != nil {
		t.Fatalf("%q: v2 accepts what v1 refuses: %v", script, err)
	}
	if v2Raw(t, res.Doc.Doc.Content) != v2Raw(t, old.Doc.Doc.Content) {
		t.Fatalf("%q: v2 and v1 blocks differ:\n%s\n%s", script, v2Raw(t, res.Doc.Doc.Content), v2Raw(t, old.Doc.Doc.Content))
	}
	p, err := texturedoc.Project(old.Doc, old.Entities)
	if err != nil {
		t.Fatalf("%q: %v", script, err)
	}
	if p.Text != res.Projection.Text {
		t.Fatalf("%q: v2 and v1 text differ", script)
	}
	return true
}

func TestV2RandomScripts(t *testing.T) {
	cases := v2Cases(t)
	r := rand.New(rand.NewSource(1))
	accepted := 0
	const runs = 3000
	for range runs {
		c := cases[r.Intn(len(cases))]
		if checkV2Write(t, c, randomScript(r, c)) {
			accepted++
		}
	}
	t.Logf("accepted %d of %d over %d documents", accepted, runs, len(cases))
	if accepted < runs/10 {
		t.Errorf("only %d of %d scripts were accepted: the property is barely exercised", accepted, runs)
	}
}

func FuzzV2Write(f *testing.F) {
	cases := v2Cases(f)
	for _, seed := range []string{"@replace b1\nWords.", "@all\nWords.", "@insert end\n- a\n  - b", "@section b1\n# T\n\nx", "@delete b1\n@move b2 after b3"} {
		f.Add(uint(0), seed)
		f.Add(uint(7), seed)
	}
	f.Fuzz(func(t *testing.T, pick uint, script string) {
		checkV2Write(t, cases[pick%uint(len(cases))], script)
	})
}
