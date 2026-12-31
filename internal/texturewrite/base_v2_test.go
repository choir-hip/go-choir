package texturewrite

// Base reads v1. Failure list: a choir.texture_doc.v2 body is read as v1 (its
// typed blocks dropped), and a Write on it saves v1 over v2; the refusal is not
// a type a caller can tell from a broken body; a v1 body is refused.

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestBaseRefusesAV2Body(t *testing.T) {
	for _, body := range []string{
		`{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"paragraph","attrs":{"id":"p1"},"content":[{"type":"text","text":"Prose."}]}]}}`,
		`{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"frame","id":"f1"}]}}`,
	} {
		rev := types.Revision{RevisionID: "rev-9", DocID: "doc", Content: "Prose.", BodyDoc: json.RawMessage(body)}
		doc, _, err := Base(rev)
		var schema *SchemaError
		if !errors.As(err, &schema) || schema.Schema != texturedoc.SchemaV2 || schema.RevisionID != "rev-9" {
			t.Fatalf("err = %v (%T), doc %+v", err, err, doc)
		}
		if len(doc.Doc.Content) != 0 {
			t.Fatalf("returned blocks beside the refusal: %+v", doc)
		}
		if cites, err := CitesSource(rev); err != nil || cites {
			t.Fatalf("CitesSource(uncited v2) = %v, %v; want false, nil", cites, err)
		}
		if refs, err := CitedCaptureRefs(rev); err != nil || len(refs) != 0 {
			t.Fatalf("CitedCaptureRefs(uncited v2) = %+v, %v; want empty, nil", refs, err)
		}
	}
	citedV2 := types.Revision{
		RevisionID: "rev-10",
		DocID:      "doc",
		Content:    "The harbor reopened.",
		BodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[
			{"type":"transclusion","id":"tr1","ref":{"source_entity_id":"se1"},"quote":"The harbor reopened.","derived_from":[{"source_entity_id":"se1"}]}
		]}}`),
		SourceEntities: json.RawMessage(`[{"source_entity_id":"se1","target":{"kind":"web_url","uri":"https://reuters.com/news","id":"cap-1","metadata":{"capture_doc":"cap-1"}}}]`),
	}
	if cites, err := CitesSource(citedV2); err != nil || !cites {
		t.Fatalf("CitesSource(cited v2 transclusion) = %v, %v; want true, nil", cites, err)
	}
	refs, err := CitedCaptureRefs(citedV2)
	if err != nil || len(refs) != 1 || refs[0].Doc != "cap-1" || refs[0].URI != "https://reuters.com/news" {
		t.Fatalf("CitedCaptureRefs(cited v2 transclusion) = %+v, %v", refs, err)
	}
	rev := types.Revision{RevisionID: "rev-1", DocID: "doc", Content: "Prose.", BodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v1","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"paragraph","attrs":{"id":"p1"},"content":[{"type":"text","text":"Prose."}]}]}}`)}
	if doc, _, err := Base(rev); err != nil || len(doc.Doc.Content) != 1 {
		t.Fatalf("v1: %+v %v", doc, err)
	}
}
