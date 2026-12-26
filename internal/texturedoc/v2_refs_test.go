package texturedoc

// Failure list for WalkTypedSourceRefs:
//  1. Every typed block kind carrying refs (para, claims, matrix, timeline,
//     scenario, clip, figure, frame, transclusion, chart, graph, scene) and
//     nested prose source_ref nodes are visited in deterministic document order.
//  2. Changed blocks emit no refs.
//  3. Every emitted occurrence carries a unique Path, non-empty NodeID,
//     non-empty SourceEntityID, and DisplayMode.
//  4. Calling WalkTypedSourceRefs twice returns identical slices.
//  5. Whitespace-only display_mode normalizes to "numbered_ref".
//  6. ValidateTyped rejects untrimmed entity source_entity_id, coexisting
//     trimmed/untrimmed IDs, and untrimmed prose source_ref attrs.source_entity_id.

import (
	"reflect"
	"testing"
)

func TestWalkTypedSourceRefsCoversAllBlockKinds(t *testing.T) {
	doc := mustParseV4(t, richV4)
	// Add a prose paragraph containing a source_ref, plus para, matrix, timeline,
	// clip, figure, frame, and transclusion blocks from richV2 so every single
	// block kind is covered in one deterministic test.
	v2Doc := mustParseV2(t, richV2)
	doc.Doc.Content = append([]BlockV2{
		{Prose: &Node{
			Type:  "paragraph",
			Attrs: map[string]any{"id": "prose-p1"},
			Content: []Node{
				{Type: "text", Text: "Prose "},
				{Type: "source_ref", Attrs: map[string]any{"id": "prose-ref-1", "source_entity_id": "src_a", "display_mode": "expanded_ref"}},
			},
		}},
	}, doc.Doc.Content...)
	for _, b := range v2Doc.Doc.Content {
		switch b.Kind() {
		case BlockPara, BlockMatrix, BlockTimeline, BlockClip, BlockFigure, BlockFrame, BlockTransclusion:
			doc.Doc.Content = append(doc.Doc.Content, b)
		}
	}

	got := WalkTypedSourceRefs(doc)
	if len(got) == 0 {
		t.Fatal("WalkTypedSourceRefs returned no refs")
	}
	again := WalkTypedSourceRefs(doc)
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("WalkTypedSourceRefs is not deterministic:\nfirst=%+v\nsecond=%+v", got, again)
	}

	seenPath := map[string]bool{}
	seenNodeID := map[string]bool{}
	seenEntities := map[string]bool{}
	for i, occ := range got {
		if occ.Path == "" {
			t.Fatalf("occ[%d] has empty path: %+v", i, occ)
		}
		if seenPath[occ.Path] {
			t.Fatalf("duplicate path %q at occ[%d]", occ.Path, i)
		}
		seenPath[occ.Path] = true
		if occ.NodeID == "" {
			t.Fatalf("occ[%d] has empty node id: %+v", i, occ)
		}
		if occ.SourceEntityID == "" {
			t.Fatalf("occ[%d] has empty source_entity_id: %+v", i, occ)
		}
		if occ.DisplayMode == "" {
			t.Fatalf("occ[%d] has empty display_mode: %+v", i, occ)
		}
		seenNodeID[occ.NodeID] = true
		seenEntities[occ.SourceEntityID] = true
	}

	// Verify prose node preserves its explicit display_mode.
	if got[0].NodeID != "prose-ref-1" || got[0].SourceEntityID != "src_a" || got[0].DisplayMode != "expanded_ref" {
		t.Fatalf("first ref (prose) = %+v, want prose-ref-1/src_a/expanded_ref", got[0])
	}

	for _, wantNodeID := range []string{"prose-ref-1", "c1r1", "c1r2", "c1", "s1", "ch1", "g1", "sc1", "p1", "m1", "t1e1", "t1", "k1", "f1", "tr1"} {
		if !seenNodeID[wantNodeID] {
			t.Fatalf("missing refs for node/block %q; seen=%v", wantNodeID, seenNodeID)
		}
	}
	for _, wantEntity := range []string{"src_a", "src_b", "src_c", "src_d"} {
		if !seenEntities[wantEntity] {
			t.Fatalf("missing entity %q; seen=%v", wantEntity, seenEntities)
		}
	}
}

func TestWalkTypedSourceRefsTrimsWhitespaceDisplayMode(t *testing.T) {
	doc := mustParseV2(t, richV2)
	doc.Doc.Content = append([]BlockV2{
		{Prose: &Node{
			Type:  "paragraph",
			Attrs: map[string]any{"id": "prose-ws"},
			Content: []Node{
				{Type: "source_ref", Attrs: map[string]any{"id": "ref-ws", "source_entity_id": "src_a", "display_mode": "   "}},
			},
		}},
	}, doc.Doc.Content...)
	got := WalkTypedSourceRefs(doc)
	if len(got) == 0 || got[0].NodeID != "ref-ws" || got[0].DisplayMode != "numbered_ref" {
		t.Fatalf("first ref = %+v, want ref-ws with display_mode numbered_ref", got[0])
	}
}

func TestValidateTypedRejectsUntrimmedSourceEntityIDs(t *testing.T) {
	mkEntity := func(id string) SourceEntity {
		return SourceEntity{
			SourceEntityID: id,
			Target:         SourceTarget{Kind: "web_url", URI: "https://example.com/" + id},
			Selectors:      []SourceSelector{{Kind: "whole_resource"}},
			Display:        SourceDisplay{Mode: "numbered_ref", Title: id},
			Evidence:       SourceEvidence{State: "available", OpenSurface: "source"},
			Provenance:     SourceEntityProvenance{CreatedBy: "test"},
		}
	}
	baseDoc := DocV2{
		Schema: SchemaV4,
		Doc: RootV2{
			Type:  "doc",
			Attrs: RootAttrs{ID: "doc-ws"},
			Content: []BlockV2{
				{Claims: &Claims{
					ID: "c1",
					Rows: []ClaimRow{
						{ID: "r1", Claim: "Valid claim.", Refs: []Ref{{SourceEntityID: " src_a "}}, Verdict: "supported", AsOf: "2026-12-26"},
					},
					DerivedFrom: []Ref{{SourceEntityID: " src_a "}},
				}},
			},
		},
	}
	if err := ValidateTyped(baseDoc, []SourceEntity{mkEntity(" src_a ")}); err == nil {
		t.Fatal("expected ValidateTyped to reject untrimmed entity source_entity_id")
	}

	coexistDoc := DocV2{
		Schema: SchemaV4,
		Doc: RootV2{
			Type:  "doc",
			Attrs: RootAttrs{ID: "doc-coexist"},
			Content: []BlockV2{
				{Claims: &Claims{
					ID: "c1",
					Rows: []ClaimRow{
						{ID: "r1", Claim: "First claim.", Refs: []Ref{{SourceEntityID: "src_a"}}, Verdict: "supported", AsOf: "2026-12-26"},
						{ID: "r2", Claim: "Second claim.", Refs: []Ref{{SourceEntityID: " src_a "}}, Verdict: "supported", AsOf: "2026-12-26"},
					},
					DerivedFrom: []Ref{{SourceEntityID: "src_a"}, {SourceEntityID: " src_a "}},
				}},
			},
		},
	}
	if err := ValidateTyped(coexistDoc, []SourceEntity{mkEntity("src_a"), mkEntity(" src_a ")}); err == nil {
		t.Fatal("expected ValidateTyped to reject coexisting trimmed and untrimmed source_entity_id")
	}

	proseDoc := DocV2{
		Schema: SchemaV4,
		Doc: RootV2{
			Type:  "doc",
			Attrs: RootAttrs{ID: "doc-prose-ws"},
			Content: []BlockV2{
				{Prose: &Node{
					Type:  "paragraph",
					Attrs: map[string]any{"id": "p1"},
					Content: []Node{
						{Type: "source_ref", Attrs: map[string]any{"id": "sr1", "source_entity_id": " src_a ", "display_mode": "numbered_ref"}},
					},
				}},
			},
		},
	}
	if err := ValidateTyped(proseDoc, []SourceEntity{mkEntity("src_a")}); err == nil {
		t.Fatal("expected ValidateTyped to reject untrimmed prose source_ref attrs.source_entity_id")
	}
}
