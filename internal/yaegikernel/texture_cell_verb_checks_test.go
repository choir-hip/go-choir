package yaegikernel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// Failure list, written first:
//  1. a Texture cell's choir.Write("@section b2\n...") targeting a block that
//     is not a heading returns nil and stages a turn; only the commit refuses
//     it, so the turn is lost;
//  2. a cell's choir.Cast with a packet that is not valid JSON returns nil and
//     stages a Cast; only the reducer refuses it, so the cell loses its whole
//     turn;
//  3. the fix must not refuse what the commit accepts: @section on a heading,
//     @replace on a paragraph, a Cast with a JSON object or an empty packet;
//  4. a refused Write or Cast stages nothing, and its error names what was
//     wrong and what to do;
//  5. a cell that ignores a refused Cast and calls Done closes the request
//     with its dispatch lost: before the cell checked the packet, the commit
//     refused that whole turn;
//  6. Done stays refused after the Cast was called again and staged;
//  7. a JSON packet with a field of the wrong type is told it is not JSON,
//     or shown a Go struct type.
func textureVerbCheckCell(t *testing.T, doc *DocSnapshot, source string) SessionResult {
	t.Helper()
	broker, issuer, _, _ := testChoirFixture(t)
	scope, err := NewChoirScope(broker, issuer, "computer-choir", "activation-texture-checks", 1, "texture", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := NewSession(NewAllowlist(DefaultSafeStdlibPackagesList()...), scope.ChoirExports())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	hooks := scope.BindCell()
	out, err := serveCell(sess, SessionFrame{ID: "cell", Source: source, Doc: doc}, nil, &hooks)
	if err != nil || out.Error != "" {
		t.Fatalf("cell failed: %v %s", err, out.Error)
	}
	return out
}

func TestCellWriteChecksSectionTargetIsAHeading(t *testing.T) {
	doc := &DocSnapshot{DocID: "doc-1", RevisionID: "rev-1", Blocks: []texturewrite.Block{
		{Alias: "b1", ID: "h1", Kind: "heading", Text: "# Title"},
		{Alias: "b2", ID: "p1", Kind: "paragraph", Text: "Body."},
	}}
	out := textureVerbCheckCell(t, doc, `_, err := choir.Write("@section b2\nNew text.", "change")
fmt.Println(err)`)
	if len(out.Intents) != 0 {
		t.Fatalf("@section on a paragraph staged %d intents: %+v", len(out.Intents), out.Intents)
	}
	got := out.Stdout + out.Stderr
	for _, want := range []string{"line 1: @section b2: b2 is not a heading", "use @replace for a single block"} {
		if !strings.Contains(got, want) {
			t.Errorf("cell output %q lacks %q", got, want)
		}
	}

	for _, tc := range []struct {
		name   string
		script string
	}{
		{name: "@section on a heading", script: "@section b1\n## New heading\n\nNew text."},
		{name: "@replace on a paragraph", script: "@replace b2\nNew text."},
	} {
		out := textureVerbCheckCell(t, doc, `_, err := choir.Write("`+strings.ReplaceAll(tc.script, "\n", `\n`)+`", "change")
fmt.Println(err)`)
		if len(out.Intents) != 1 || out.Intents[0].Kind != IntentTextureTurn {
			t.Fatalf("%s: intents = %+v, want one texture turn", tc.name, out.Intents)
		}
		if strings.Contains(out.Stdout+out.Stderr, "refused") {
			t.Errorf("%s: refused a Write the commit accepts: %q", tc.name, out.Stdout+out.Stderr)
		}
	}
}

func TestCellCastChecksPacketBeforeStaging(t *testing.T) {
	doc := &DocSnapshot{DocID: "doc-1", RevisionID: "rev-1"}
	req := `map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"}`
	for _, tc := range []struct {
		name     string
		specExpr string
		want     []string
	}{
		{name: "not JSON", specExpr: `"not-an-object"`, want: []string{"a Cast's packet is not JSON", "pass the packet as a JSON object"}},
		{name: "JSON scalar", specExpr: `"true"`, want: []string{"a Cast's packet is a JSON bool, not an object", "pass the packet as a JSON object"}},
		{name: "JSON list", specExpr: `[]string{"c1"}`, want: []string{"a Cast's packet is a JSON array, not an object"}},
		{name: "text for a list", specExpr: `map[string]any{"captures": "c1"}`, want: []string{"a Cast's packet field captures is a string; it must be a list"}},
		{name: "number for text", specExpr: `map[string]any{"publish": 1}`, want: []string{"a Cast's packet field publish is a number; it must be a string"}},
		{name: "text for a number", specExpr: `map[string]any{"hypotheses": []any{map[string]any{"statement": "s", "probability": "0.5"}}}`, want: []string{"probability is a string; it must be a number"}},
		{name: "unknown publish mode", specExpr: `map[string]any{"publish": "weekly"}`, want: []string{"auto"}},
	} {
		out := textureVerbCheckCell(t, doc, `_, err := choir.Cast("research", "cover chips", `+tc.specExpr+`, `+req+`)
fmt.Println(err)`)
		if len(out.Intents) != 0 {
			t.Fatalf("%s: Cast staged %d intents: %+v", tc.name, len(out.Intents), out.Intents)
		}
		got := out.Stdout + out.Stderr
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: cell output %q lacks %q", tc.name, got, want)
			}
		}
		if strings.Contains(got, "struct {") || strings.Contains(got, "Go value") {
			t.Errorf("%s: cell output shows a Go type: %q", tc.name, got)
		}
	}

	for _, tc := range []struct {
		name     string
		specExpr string
	}{
		{name: "JSON object", specExpr: `map[string]any{"kind": "question"}`},
		{name: "JSON string object", specExpr: `"{}"`},
		{name: "empty packet", specExpr: `nil`},
		{name: "null packet", specExpr: `"null"`},
	} {
		out := textureVerbCheckCell(t, doc, `_, err := choir.Cast("research", "cover chips", `+tc.specExpr+`, `+req+`)
fmt.Println(err)`)
		if len(out.Intents) != 1 || out.Intents[0].Kind != IntentCast {
			t.Fatalf("%s: intents = %+v, want one Cast", tc.name, out.Intents)
		}
		if strings.Contains(out.Stdout+out.Stderr, "refused") {
			t.Errorf("%s: refused a Cast the commit accepts: %q", tc.name, out.Stdout+out.Stderr)
		}
	}
}

func TestCellDoneRefusedAfterARefusedCast(t *testing.T) {
	doc := &DocSnapshot{DocID: "doc-1", RevisionID: "rev-1", Blocks: []texturewrite.Block{
		{Alias: "b1", ID: "p1", Kind: "paragraph", Text: "Body."},
	}}
	req := `map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"}`
	const write = `choir.Write("@replace b1\nNew text.", "change")
`
	done := `_, err := choir.Done("answered")
fmt.Println("done:", err)`
	badCast := `choir.Cast("research", "cover chips", "not-an-object", ` + req + `)
`
	goodCast := `choir.Cast("research", "cover chips", nil, ` + req + `)
`
	turn := func(out SessionResult) (done bool) {
		t.Helper()
		for _, in := range out.Intents {
			if in.Kind != IntentTextureTurn {
				continue
			}
			var body TextureTurn
			if err := json.Unmarshal([]byte(in.Body), &body); err != nil {
				t.Fatalf("decode turn %q: %v", in.Body, err)
			}
			done = done || body.Done != ""
		}
		return done
	}
	for name, src := range map[string]string{
		"bad packet":         badCast + write + done,
		"no request fields":  `choir.Cast("research", "cover chips", nil)` + "\n" + write + done,
		"unencodable packet": `choir.Cast("research", "cover chips", func() {}, ` + req + `)` + "\n" + write + done,
	} {
		out := textureVerbCheckCell(t, doc, src)
		if turn(out) || !strings.Contains(out.Stdout, "Done refused, nothing staged: this cell's Cast was refused") {
			t.Errorf("%s: Done closed the request without its Cast: %q %+v", name, out.Stdout, out.Intents)
		}
	}
	for name, src := range map[string]string{
		"called again and staged": badCast + goodCast + write + done,
		"no refusal":              goodCast + write + done,
	} {
		out := textureVerbCheckCell(t, doc, src)
		if !turn(out) || !strings.Contains(out.Stdout, "done: <nil>") {
			t.Errorf("%s: Done refused: %q %+v", name, out.Stdout, out.Intents)
		}
	}
}
