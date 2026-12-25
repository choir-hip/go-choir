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

	// F1f: v4 chart, graph, and scene blocks project deterministically and stay behind PublicViewV4.
	v4Body := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4"},
			"content": [
				{"type": "claims", "id": "c1", "rows": [
					{"id": "r-priv", "claim": "HIDDEN CLAIM", "refs": [{"source_entity_id": "s1"}], "verdict": "partial", "as_of": "2026-12-25"}
				], "derived_from": [{"source_entity_id": "s1"}]},
				{"type": "chart", "id": "ch1", "kind": "bar", "x_mode": "category", "caption": "Daily throughput",
					"series": [{"id": "ser1", "label": "Stories", "tone": "primary", "points": [{"x": "Mon", "y": 12}]}],
					"annotations": [{"id": "a1", "x": "Mon", "label": "Peak", "tone": "ok"}],
					"derived_from": [{"source_entity_id": "s1"}]},
				{"type": "graph", "id": "g1", "layout": "dag", "caption": "Pipeline",
					"nodes": [{"id": "n1", "label": "Ingest", "status": "ok", "detail": "Reads feed."}],
					"edges": [],
					"derived_from": [{"source_entity_id": "s1"}]},
				{"type": "scene", "id": "sc1", "caption": "Briefing", "fps": 10, "duration_frames": 60,
					"cues": [
						{"id": "q-priv", "start_frame": 0, "end_frame": 30, "target_block_id": "c1", "spoken_text": "HIDDEN CUE"},
						{"id": "q-pub", "start_frame": 30, "end_frame": 60, "target_block_id": "g1", "focus_ids": ["n1"], "spoken_text": "Ingest runs cleanly."}
					],
					"derived_from": [{"source_entity_id": "s1"}]}
			]
		}
	}`)
	gotV4 := PublicationBlocks(v4Body, "HIDDEN CLAIM HIDDEN CUE")
	if len(gotV4) != 3 {
		t.Fatalf("v4 blocks = %+v, want 3 (hidden claims dropped)", gotV4)
	}
	if gotV4[0].ID != "ch1" || gotV4[0].Kind != "chart" || gotV4[0].Text != "Daily throughput Stories Peak" {
		t.Fatalf("v4[0] = %+v", gotV4[0])
	}
	if gotV4[1].ID != "g1" || gotV4[1].Kind != "graph" || gotV4[1].Text != "Pipeline Ingest Reads feed." {
		t.Fatalf("v4[1] = %+v", gotV4[1])
	}
	if gotV4[2].ID != "sc1" || gotV4[2].Kind != "scene" || gotV4[2].Text != "Briefing Ingest runs cleanly." {
		t.Fatalf("v4[2] = %+v", gotV4[2])
	}
}
