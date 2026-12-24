package texturewrite

// The measurement the design rests on: every v1 document in the repository's
// JSON fixtures, converted, compared and written back through the script. The
// counts and every refusal are pinned, so a change that loses a document or a
// block fails here.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

type v1Fixture struct {
	name     string
	doc      texturedoc.StructuredTextureDoc
	entities []texturedoc.SourceEntity
}

// v1Fixtures is every v1 body in the golden documents and the phone's
// fixtures, with the source entities stored beside it.
func v1Fixtures(t testing.TB) []v1Fixture {
	t.Helper()
	files, err := filepath.Glob("../texturedoc/golden/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{"../../mobile/fixtures/texture/*.json", "../../mobile/fixtures/texture-body/*.json", "testdata/v1-write/*.json"} {
		more, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, more...)
	}
	var out []v1Fixture
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var top any
		if err := json.Unmarshal(raw, &top); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var entities []texturedoc.SourceEntity
		if m, ok := top.(map[string]any); ok {
			list, _ := m["source_entities"].([]any)
			for _, item := range list {
				if wrapped, ok := item.(map[string]any); ok {
					var e texturedoc.SourceEntity
					if err := json.Unmarshal([]byte(v2Raw(t, wrapped["entity"])), &e); err != nil {
						t.Fatal(err)
					}
					entities = append(entities, e)
				}
			}
		}
		var walk func(any, string)
		walk = func(v any, path string) {
			switch x := v.(type) {
			case map[string]any:
				if x["schema"] == texturedoc.SchemaV1 {
					var doc texturedoc.StructuredTextureDoc
					if err := json.Unmarshal([]byte(v2Raw(t, x)), &doc); err != nil {
						t.Fatalf("%s%s: %v", file, path, err)
					}
					out = append(out, v1Fixture{name: filepath.Base(file) + path, doc: doc, entities: entities})
					return
				}
				keys := make([]string, 0, len(x))
				for k := range x {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					walk(x[k], path+"."+k)
				}
			case []any:
				for i, c := range x {
					walk(c, fmt.Sprintf("%s[%d]", path, i))
				}
			}
		}
		walk(top, "")
	}
	return out
}

// stubEntities is one minimal entity per source the document names, for the
// fixtures that are stored without their entities.
func stubEntities(doc texturedoc.StructuredTextureDoc) []texturedoc.SourceEntity {
	var out []texturedoc.SourceEntity
	seen := map[string]bool{}
	for _, r := range sourceRefs(doc.Doc) {
		id := stringAttr(r, "source_entity_id")
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, texturedoc.SourceEntity{SourceEntityID: id,
			Target:     texturedoc.SourceTarget{Kind: "web_url", URI: "https://example.org/" + id},
			Display:    texturedoc.SourceDisplay{Mode: "numbered_ref"},
			Evidence:   texturedoc.SourceEvidence{State: "available", OpenSurface: "source_viewer"},
			Provenance: texturedoc.SourceEntityProvenance{CreatedBy: "test"}})
	}
	return out
}

type anyMedia struct{}

func (anyMedia) HasImage(string) bool { return true }
func (anyMedia) ImportImage(context.Context, string) (string, int, int, error) {
	return strings.Repeat("a", 64), 1, 1, nil
}
func (anyMedia) FileInfo(context.Context, string) (string, error) { return "application/pdf", nil }

func unusedOf(doc texturedoc.StructuredTextureDoc, entities []texturedoc.SourceEntity) []string {
	cited := map[string]bool{}
	for _, r := range sourceRefs(doc.Doc) {
		cited[stringAttr(r, "source_entity_id")] = true
	}
	var out []string
	for _, e := range entities {
		if !cited[e.SourceEntityID] {
			out = append(out, e.SourceEntityID)
		}
	}
	return out
}

func TestV2FixtureRoundTrip(t *testing.T) {
	var docs, v1Valid, converted, stubbed, blocks, writtenBack, fixed, refusedBlocks, citations, quoted, allOK int
	// The refusals by name: whole documents and their blocks, single blocks that
	// could not be written back, and documents @all refused.
	var refused, notWritten, allRefused []string
	refuse := func(name string, err error) {
		forms, _ := err.(NoV2Forms)
		refusedBlocks += len(forms)
		aliases := make([]string, len(forms))
		for i, n := range forms {
			aliases[i] = n.Alias
		}
		refused = append(refused, name+" "+strings.Join(aliases, ","))
	}
	for _, f := range v1Fixtures(t) {
		docs++
		entities := f.entities
		unused := unusedOf(f.doc, entities)
		if err := texturedoc.Validate(f.doc, entities, unused...); err != nil {
			stub := stubEntities(f.doc)
			if texturedoc.Validate(f.doc, stub) != nil {
				_, cerr := ConvertV1(f.doc, entities, unused...)
				if cerr == nil {
					t.Errorf("%s: v1 refuses it (%v) and v2 takes it", f.name, err)
					continue
				}
				refuse(f.name, cerr)
				t.Logf("REFUSED %s: v1: %v | v2: %v", f.name, err, cerr)
				continue
			}
			t.Logf("STUB ENTITIES %s: %v", f.name, err)
			stubbed++
			entities, unused = stub, nil
		} else {
			v1Valid++
		}
		v2, err := ConvertV1(f.doc, entities, unused...)
		if err != nil {
			refuse(f.name, err)
			t.Logf("REFUSED %s: %v", f.name, err)
			continue
		}
		converted++

		// Conversion: the same blocks, ids, marks, citations and embeds.
		parsed, err := texturedoc.ParseV2([]byte(v2Raw(t, v2)))
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		if v2Raw(t, parsed) != v2Raw(t, v2) || v2Raw(t, parsed.Doc.Content) != v2Raw(t, f.doc.Doc.Content) {
			t.Errorf("%s: blocks differ after conversion", f.name)
		}
		p1, err := texturedoc.Project(f.doc, entities, unused...)
		if err != nil {
			t.Fatal(err)
		}
		p2, err := texturedoc.ProjectV2(parsed, entities, texturedoc.ProjectOptions{}, unused...)
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		if p1.Text != p2.Text || !reflect.DeepEqual(p1.SourceRefs, p2.SourceRefs) {
			t.Errorf("%s: projections differ", f.name)
		}
		for _, r := range sourceRefs(f.doc.Doc) {
			citations++
			if ref, ok := RefOf(r); ok && ref.Quote != "" {
				quoted++
			}
		}

		// The script: each block written back as shown, then all of them.
		var texts []string
		anyFixedUnwritable := false
		for i, b := range V2Blocks(v2) {
			blocks++
			texts = append(texts, b.Text)
			if b.Fixed != "" {
				fixed++
				t.Logf("FIXED %s %s (%s): %s", f.name, b.Alias, b.Kind, b.Fixed)
			}
			if strings.Contains(b.Fixed, "no script form") {
				anyFixedUnwritable = true
			}
			if b.Text == "" || strings.TrimSpace(b.Text) == "" {
				continue // nothing to write; keeping it is writing nothing
			}
			res, err := ApplyV2(context.Background(), InputV2{OwnerID: "o", DocID: "d", Seed: "s", Base: v2, Entities: entities, Unused: unused,
				Script: "@replace " + b.Alias + "\n" + b.Text, Media: anyMedia{}})
			if err != nil {
				notWritten = append(notWritten, f.name+" "+b.Alias)
				t.Logf("NOT WRITTEN BACK %s %s: %v", f.name, b.Alias, err)
				continue
			}
			if v2Raw(t, res.Doc.Doc.Content[i]) != v2Raw(t, v2.Doc.Content[i]) || v2Raw(t, res.Doc) != v2Raw(t, v2) || res.Projection.Text != p1.Text {
				t.Errorf("%s %s: writing it back changed it", f.name, b.Alias)
				continue
			}
			writtenBack++
		}
		res, err := ApplyV2(context.Background(), InputV2{OwnerID: "o", DocID: "d", Seed: "s", Base: v2, Entities: entities, Unused: unused,
			Script: "@all\n" + strings.Join(texts, "\n\n"), Media: anyMedia{}})
		switch {
		case err != nil:
			allRefused = append(allRefused, f.name)
			t.Logf("@all REFUSED %s: %v", f.name, err)
			if !anyFixedUnwritable {
				t.Errorf("%s: @all write-back refused: %v", f.name, err)
			}
		case v2Raw(t, res.Doc) != v2Raw(t, v2):
			t.Errorf("%s: @all write-back changed the document", f.name)
		default:
			allOK++
		}
	}
	got := fmt.Sprintf("docs=%d v1valid=%d stubbed=%d converted=%d refusedBlocks=%d blocks=%d writtenBack=%d fixed=%d citations=%d quoted=%d allOK=%d",
		docs, v1Valid, stubbed, converted, refusedBlocks, blocks, writtenBack, fixed, citations, quoted, allOK)
	const want = "docs=44 v1valid=41 stubbed=0 converted=41 refusedBlocks=8 blocks=170 writtenBack=165 fixed=23 citations=19 quoted=11 allOK=37"
	if got != want {
		t.Errorf("counts\n got %s\nwant %s", got, want)
	}
	for _, c := range []struct {
		what      string
		got, want []string
	}{
		{"refused", refused, []string{
			"letter-citations-embed.json.body_doc b2,b3",
			"rich-mixed.json.body_doc b2,b3,b5,b7",
			"story-ev-charging.json.artifact.body_doc b5,b10",
		}},
		{"not written back", notWritten, nil},
		{"@all refused", allRefused, []string{
			"edge-shapes.json.artifact.body_doc",
			"projection.json.merge[1].head_body",
			"projection.json.projection[3].body_doc",
			"projection.json.projection[4].body_doc",
		}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, c.got, c.want)
		}
	}
}
