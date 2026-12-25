package texturedoc

// Shared helpers for the choir.texture_doc.v2 tests: one rich valid document (every new block kind), its source
// entities, and JSON mutation helpers so each refusal test changes exactly one thing in a document known to be valid.

import (
	"encoding/json"
	"strings"
	"testing"
)

// v2Entities are the source entities the rich document cites. src_c is audio (the clip), src_d an image (the figure).
func v2Entities() []SourceEntity {
	mk := func(id, kind, uri, title string) SourceEntity {
		return SourceEntity{
			SourceEntityID: id,
			Target:         SourceTarget{Kind: kind, URI: uri},
			Selectors:      []SourceSelector{{Kind: "whole_resource"}, {Kind: "text_quote", Data: map[string]any{"exact": "x"}}},
			Display:        SourceDisplay{Mode: "numbered_ref", Title: title},
			Evidence:       SourceEvidence{State: "available", OpenSurface: "source"},
			Provenance:     SourceEntityProvenance{CreatedBy: "test"},
		}
	}
	return []SourceEntity{
		mk("src_a", "web_url", "https://example.com/budget", "Budget statement"),
		mk("src_b", "web_url", "https://example.org/vote", "Vote report"),
		mk("src_c", "audio", "https://example.net/ep1.mp3", "Council podcast"),
		mk("src_d", "image", "https://example.net/chart.png", "Chart"),
	}
}

// richV2 is a valid document with one of every block kind. Tests mutate copies of it.
const richV2 = `{
 "schema": "choir.texture_doc.v2",
 "doc": {"type": "doc", "attrs": {"id": "doc-1"}, "content": [
  {"type": "frame", "id": "fr1", "text": "The council's vote on the 2027 budget and what followed.", "from": "2026-11-01", "to": "2026-12-15"},
  {"type": "heading", "attrs": {"id": "h1", "level": 2}, "content": [{"type": "text", "text": "What happened"}]},
  {"type": "para", "id": "p1", "spans": [
    {"kind": "text", "text": "The council approved the budget"},
    {"kind": "ref", "ref": {"source_entity_id": "src_a"}},
    {"kind": "text", "text": " with "},
    {"kind": "qty", "value": 7, "unit": "votes", "as_of": "2026-12-01", "ref": {"source_entity_id": "src_a"}},
    {"kind": "text", "text": " in favour, "},
    {"kind": "quote", "text": "a narrow margin", "ref": {"source_entity_id": "src_b"}},
    {"kind": "text", "text": " by "},
    {"kind": "entity", "entity_id": "ent-council", "text": "the council"},
    {"kind": "text", "text": ". It was "},
    {"kind": "strong", "text": "not"},
    {"kind": "text", "text": " "},
    {"kind": "emph", "text": "unanimous"},
    {"kind": "text", "text": "."}
   ], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "claims", "id": "c1", "rows": [
    {"id": "c1r1", "claim": "The council approved the 2027 budget on 2026-12-01.", "refs": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}], "verdict": "supported", "as_of": "2026-12-01"},
    {"id": "c1r2", "claim": "The vote was seven to four.", "refs": [{"source_entity_id": "src_b", "selector": 1}], "verdict": "partial", "as_of": "2026-12-01"},
    {"id": "c1r3", "claim": "The mayor will veto the budget.", "refs": [{"source_entity_id": "src_b"}], "verdict": "contested", "as_of": "2026-12-02"},
    {"id": "c1r4", "claim": "The budget cuts library hours.", "refs": [{"source_entity_id": "src_a"}], "verdict": "unsupported", "as_of": "2026-12-02"}
   ], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "matrix", "id": "m1", "caption": "Budget lines", "columns": [{"label": "Line", "numeric": false}, {"label": "2026", "numeric": true}, {"label": "2027", "numeric": true}],
   "rows": [
    {"cells": [{"value": "Roads"}, {"value": "12.5", "unit": "M", "ref": {"source_entity_id": "src_a"}}, {"value": "14", "unit": "M", "ref": {"source_entity_id": "src_a"}, "as_of": "2026-12-01"}]},
    {"cells": [{"value": "Parks"}, {"value": "3"}, {"value": "2.5", "unit": "M", "ref": {"source_entity_id": "src_a"}}]}
   ], "derived_from": [{"source_entity_id": "src_a"}]},
  {"type": "timeline", "id": "t1", "events": [
    {"id": "t1e1", "at": "2026-11-20", "text": "The budget committee met.", "refs": [{"source_entity_id": "src_b"}], "status": "confirmed"},
    {"id": "t1e2", "at": "2026-12-01", "text": "The council voted.", "refs": [{"source_entity_id": "src_a"}], "status": "reported"},
    {"id": "t1e3", "at": "2026-12-10", "text": "The mayor decides on a veto.", "refs": [{"source_entity_id": "src_b"}], "status": "forecast", "resolves_by": "2026-12-12"}
   ], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "scenario", "id": "s1", "caption": "Cost per lane as the rate moves", "as_of": "2026-12-01",
   "params": [
    {"name": "rate", "unit": "%", "min": 1, "max": 10, "default": 5, "ref": {"source_entity_id": "src_a"}},
    {"name": "lanes", "unit": "lanes", "min": 1, "max": 8, "default": 4, "assumption": true}
   ],
   "outputs": [
    {"name": "load", "unit": "units", "expr": {"op": "div", "args": [{"op": "mul", "args": [{"op": "param", "name": "rate"}, {"op": "param", "name": "lanes"}]}, {"op": "num", "value": 100, "assumption": true}]}},
    {"name": "per_lane", "unit": "units", "expr": {"op": "div", "args": [{"op": "num", "value": 1, "assumption": true}, {"op": "max", "args": [{"op": "param", "name": "rate"}, {"op": "num", "value": 0.5, "ref": {"source_entity_id": "src_a"}}]}]}}
   ], "derived_from": [{"source_entity_id": "src_a"}]},
  {"type": "clip", "id": "k1", "source": {"source_entity_id": "src_c"}, "start_ms": 723000, "end_ms": 761000, "fingerprint": "AQEBAQEBAQEBAQEBAQEBAQ==", "caption": "The mayor discusses the veto.", "derived_from": [{"source_entity_id": "src_c"}]},
  {"type": "figure", "id": "f1", "image": "sha256:0000000000000000000000000000000000000000000000000000000000000000", "caption": "Budget by line.", "alt": "A bar chart of budget lines.", "ref": {"source_entity_id": "src_d"}, "derived_from": [{"source_entity_id": "src_d"}]},
  {"type": "transclusion", "id": "tr1", "ref": {"source_entity_id": "src_b"}, "quote": "A narrow margin carried the vote.", "caption": "Vote report", "derived_from": [{"source_entity_id": "src_b"}]},
  {"type": "changed", "id": "ch1", "since": "rev-6", "added": ["c1r2"], "retired": ["c0r9"], "reworded": ["p1"]}
 ]}
}`

// parseRich parses a JSON v2 document or fails the test.
func mustParseV2(t *testing.T, raw string) DocV2 {
	t.Helper()
	doc, err := ParseV2([]byte(raw))
	if err != nil {
		t.Fatalf("ParseV2: %v", err)
	}
	return doc
}

// mutated applies edit to the generic JSON of the rich document and returns the new JSON.
func mutated(t *testing.T, base string, edit func(doc map[string]any)) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(base), &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// content returns doc.content as a slice of generic blocks.
func content(m map[string]any) []any { return m["doc"].(map[string]any)["content"].([]any) }

// block returns the first block of the given type, as a generic map.
func block(t *testing.T, m map[string]any, typ string) map[string]any {
	t.Helper()
	for _, b := range content(m) {
		if bm := b.(map[string]any); bm["type"] == typ {
			return bm
		}
	}
	t.Fatalf("no %s block", typ)
	return nil
}

func setContent(m map[string]any, blocks []any) { m["doc"].(map[string]any)["content"] = blocks }

// clone deep-copies generic JSON.
func clone(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// refuses asserts parse-or-validate refuses the JSON, with want in the error.
func refuses(t *testing.T, raw string, want string) {
	t.Helper()
	doc, err := ParseV2([]byte(raw))
	if err == nil {
		err = ValidateV2(doc, v2Entities())
	}
	if err == nil {
		t.Errorf("accepted, want a refusal mentioning %q", want)
		return
	}
	if want != "" && !strings.Contains(err.Error(), want) {
		t.Errorf("refused with %q, want it to mention %q", err.Error(), want)
	}
}

// accepts asserts the JSON parses and validates.
func accepts(t *testing.T, raw string) DocV2 {
	t.Helper()
	doc, err := ParseV2([]byte(raw))
	if err == nil {
		err = ValidateV2(doc, v2Entities())
	}
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	return doc
}
