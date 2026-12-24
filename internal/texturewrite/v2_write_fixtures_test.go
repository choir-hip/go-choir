package texturewrite

// testdata/v1-write holds what v1 Write really produces for a citation: a ref
// with its span, and each quote tier. Failure: a fixture drifts from Write's
// output (regenerate with UPDATE_WRITE_FIXTURES=1), or a tier or the segments
// go missing from the set.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
)

func TestV2WriteFixturesAreWriteOutput(t *testing.T) {
	for _, c := range []struct {
		name, quote string
		tier        quotematch.Tier
		segments    int
	}{
		{"exact", "The court ruled that the merger may proceed", quotematch.TierExact, 0},
		{"tolerant-ws-case", "the COURT ruled that the merger", quotematch.TierWSCase, 0},
		{"tolerant-punct", "may proceed, finally", quotematch.TierPunct, 0},
		{"ellipsis", "The court ruled ... again on Monday", quotematch.TierExact, 2},
	} {
		res, err := Apply(context.Background(), Input{
			OwnerID: "owner", DocID: "doc", Seed: "rev-" + c.name, Base: baseDoc(paragraph("p1", "Opening line.")), Resolver: spanCaptures(),
			Script: "@insert after b1\nThe ruling stands {{cite https://example.org/cafe \"" + c.quote + "\"}}.",
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		r := sourceRefs(res.Doc.Doc)
		ref, ok := RefOf(r[0])
		if len(r) != 1 || !ok || ref.Span == nil || len(ref.Span.Segments) != c.segments || stringAttr(r[0], tierAttr) != string(c.tier) {
			t.Fatalf("%s: tier %q span %+v", c.name, stringAttr(r[0], tierAttr), ref.Span)
		}
		var entities []map[string]any
		for _, e := range res.Entities {
			entities = append(entities, map[string]any{"entity": e})
		}
		got, err := json.MarshalIndent(map[string]any{"body_doc": res.Doc, "source_entities": entities}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, '\n')
		file := filepath.Join("testdata", "v1-write", c.name+".json")
		if os.Getenv("UPDATE_WRITE_FIXTURES") != "" {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != string(got) {
			t.Errorf("%s: fixture differs from Write's output:\n%s", c.name, got)
		}
	}
}
