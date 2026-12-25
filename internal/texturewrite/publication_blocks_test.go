package texturewrite

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublicationBlocksV1V2AndFallback(t *testing.T) {
	// F1a: v1 structured body keeps block IDs and skips empty blocks.
	v1Body := json.RawMessage(`{
		"schema": "choir.texture_doc.v1",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-1"},
			"content": [
				{"type": "heading", "attrs": {"id": "h-1", "level": 1}, "content": [{"type": "text", "text": "Harbor strike ends"}]},
				{"type": "paragraph", "attrs": {"id": "p-empty"}},
				{"type": "paragraph", "attrs": {"id": "p-1"}, "content": [{"type": "text", "text": "Dockworkers ratified the agreement on Tuesday."}]}
			]
		}
	}`)
	gotV1 := PublicationBlocks(v1Body, "fallback text should not be used")
	if len(gotV1) != 2 {
		t.Fatalf("v1 blocks = %+v, want 2", gotV1)
	}
	if gotV1[0].ID != "h-1" || gotV1[0].Kind != "heading" || gotV1[0].Text != "Harbor strike ends" {
		t.Fatalf("v1[0] = %+v", gotV1[0])
	}
	if gotV1[1].ID != "p-1" || gotV1[1].Kind != "paragraph" || gotV1[1].Text != "Dockworkers ratified the agreement on Tuesday." {
		t.Fatalf("v1[1] = %+v", gotV1[1])
	}

	// F1b: v2 body projects strictly through PublicViewV2 so non-supported
	// claim rows are omitted and never quotable.
	v2Body := json.RawMessage(`{
		"schema": "choir.texture_doc.v2",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v2"},
			"content": [
				{"type": "para", "id": "para-1", "spans": [{"kind": "text", "text": "Public headline context."}], "derived_from": []},
				{"type": "claims", "id": "claims-1", "rows": [
					{"id": "r-ok", "claim": "Port traffic resumed at 06:00.", "refs": [{"source_entity_id": "s1"}], "verdict": "supported", "as_of": "2026-12-24"},
					{"id": "r-secret", "claim": "UNVERIFIED PRIVATE RUMOR", "refs": [{"source_entity_id": "s1"}], "verdict": "open", "as_of": "2026-12-24"}
				], "derived_from": [{"source_entity_id": "s1"}]}
			]
		}
	}`)
	gotV2 := PublicationBlocks(v2Body, "UNVERIFIED PRIVATE RUMOR")
	if len(gotV2) != 2 {
		t.Fatalf("v2 blocks = %+v, want 2", gotV2)
	}
	if gotV2[0].ID != "para-1" || !strings.Contains(gotV2[0].Text, "Public headline context.") {
		t.Fatalf("v2[0] = %+v", gotV2[0])
	}
	if gotV2[1].ID != "claims-1" || !strings.Contains(gotV2[1].Text, "Port traffic resumed at 06:00.") {
		t.Fatalf("v2[1] = %+v", gotV2[1])
	}
	for _, b := range gotV2 {
		if strings.Contains(b.Text, "UNVERIFIED PRIVATE RUMOR") {
			t.Fatalf("non-supported v2 claim row leaked into PublicationBlocks: %+v", gotV2)
		}
	}

	// F1c: ANY malformed, trailing-data, miscased/typo/numeric/missing-schema
	// non-null bodyDoc fails closed instead of falling back to content (which
	// for v2 revisions holds owner-audience text).
	for name, raw := range map[string]string{
		"malformed v2":   `{"schema":"choir.texture_doc.v2","doc":{"broken":true}}`,
		"trailing data":  `{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"para","id":"p1","spans":[{"kind":"text","text":"ok"}],"derived_from":[]}]}} garbage`,
		"truncated json": `{"schema":"choir.texture_doc.v2","doc":{"type":"doc"`,
		"miscased key":   `{"Schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[]}}`,
		"schema typo":    `{"schema":"choir.texture_doc.v2 ","doc":{"type":"doc","attrs":{"id":"d"},"content":[]}}`,
		"missing schema": `{"doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","rows":[]}]}}`,
		"numeric schema": `{"schema":2,"doc":{"type":"doc","attrs":{"id":"d"},"content":[]}}`,
	} {
		if got := PublicationBlocks(json.RawMessage(raw), "OWNER SECRET IN CONTENT"); len(got) != 0 {
			t.Fatalf("%s fell back to content: %+v", name, got)
		}
	}

	// F1d: empty or null bodyDoc falls back to paragraph blocks p1, p2.
	for name, raw := range map[string]json.RawMessage{"nil": nil, "null": json.RawMessage("null")} {
		gotFB := PublicationBlocks(raw, "First paragraph.\n\nSecond paragraph.")
		if len(gotFB) != 2 || gotFB[0].ID != "p1" || gotFB[0].Text != "First paragraph." || gotFB[1].ID != "p2" || gotFB[1].Text != "Second paragraph." {
			t.Fatalf("%s fallback blocks = %+v", name, gotFB)
		}
	}

	// F1e: v2 transclusion block projects quote and optional caption with its ID and kind.
	v2Transclusion := json.RawMessage(`{
		"schema": "choir.texture_doc.v2",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-tr"},
			"content": [
				{"type": "transclusion", "id": "tr-1", "ref": {"source_entity_id": "s1"}, "quote": "The harbor reopened at dawn.", "caption": "Morning dispatch", "derived_from": [{"source_entity_id": "s1"}]},
				{"type": "transclusion", "id": "tr-2", "ref": {"source_entity_id": "s1"}, "quote": "Vessels cleared the channel.", "derived_from": [{"source_entity_id": "s1"}]}
			]
		}
	}`)
	gotTR := PublicationBlocks(v2Transclusion, "fallback unused")
	if len(gotTR) != 2 {
		t.Fatalf("transclusion blocks = %+v, want 2", gotTR)
	}
	if gotTR[0].ID != "tr-1" || gotTR[0].Kind != "transclusion" || gotTR[0].Text != "The harbor reopened at dawn. Morning dispatch" {
		t.Fatalf("tr[0] = %+v", gotTR[0])
	}
	if gotTR[1].ID != "tr-2" || gotTR[1].Kind != "transclusion" || gotTR[1].Text != "Vessels cleared the channel." {
		t.Fatalf("tr[1] = %+v", gotTR[1])
	}
}
