package texturedoc_test

// The citation record choir.texture_doc.v2 takes from a Write: quote_tier on a
// source_ref and ref.span. Failure list, written before the code:
//
//	C1  a Write citation (a tier and a span) is refused;
//	C2  quote_tier takes a value v1 never records ("", "fuzzy", a number, null):
//	    an unknown or empty tier would read as exact;
//	C3  a tier the quote matcher has is missing from the closed list, or the list
//	    holds one the matcher does not have;
//	C4  span takes an unknown or case-variant key, a missing start, end or
//	    text_hash, a negative or fractional offset, start after end, a hash not
//	    in the form Write writes, or a scalar in place of the object;
//	C5  segments are unordered, overlap, lie outside the span, are empty, hold
//	    an unknown key or are unbounded;
//	C6  a document that carries neither changes its bytes or its verdict;
//	C7  a span inside the deepest prose nesting passes MaxJSONDepth.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

const citeHash = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func citedV2(t *testing.T, tier, span string) (texturedoc.DocV2, []texturedoc.SourceEntity) {
	t.Helper()
	attrs := `"id":"r1","source_entity_id":"s1","display_mode":"numbered_ref"`
	if tier != "" {
		attrs += `,"quote_tier":` + tier
	}
	ref := `"doc":"cap","quote":"words"`
	if span != "" {
		ref += `,"span":` + span
	}
	raw := `{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"paragraph","attrs":{"id":"p1"},"content":[{"type":"text","text":"A claim. "},{"type":"source_ref","attrs":{` + attrs + `,"ref":{` + ref + `}}}]}]}}`
	doc, err := texturedoc.ParseV2([]byte(raw))
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return doc, []texturedoc.SourceEntity{{SourceEntityID: "s1",
		Target:     texturedoc.SourceTarget{Kind: "web_url", URI: "https://example.org/a"},
		Display:    texturedoc.SourceDisplay{Mode: "numbered_ref"},
		Evidence:   texturedoc.SourceEvidence{State: "available", OpenSurface: "source_viewer"},
		Provenance: texturedoc.SourceEntityProvenance{CreatedBy: "test"}}}
}

func span(body string) string { return `{` + body + `,"text_hash":"` + citeHash + `"}` }

func TestV2AcceptsAWriteCitation(t *testing.T) {
	spans := []string{"", span(`"start":0,"end":5`), span(`"start":3,"end":3`),
		span(`"start":0,"end":20,"segments":[{"start":0,"end":5},{"start":9,"end":20}]`)}
	for _, tier := range []string{"", `"exact"`, `"tolerant_ws_case"`, `"tolerant_punct"`} {
		for _, s := range spans {
			doc, entities := citedV2(t, tier, s)
			if err := texturedoc.ValidateV2(doc, entities); err != nil {
				t.Errorf("tier %s span %s: %v", tier, s, err)
			}
		}
	}
}

func TestV2QuoteTiersAreTheMatchers(t *testing.T) {
	want := []string{string(quotematch.TierExact), string(quotematch.TierWSCase), string(quotematch.TierPunct)}
	if got := strings.Join(texturedoc.SpecV2().Enums["QuoteTiers"], ","); got != strings.Join(want, ",") {
		t.Fatalf("QuoteTiers = %q, the matcher has %q", got, want)
	}
}

func TestV2RefusesABadCitationRecord(t *testing.T) {
	segments := func(s string) string { return span(`"start":2,"end":20,"segments":` + s) }
	many := "[" + strings.TrimSuffix(strings.Repeat(`{"start":2,"end":2},`, texturedoc.MaxQuoteSegments+1), ",") + "]"
	for _, c := range []struct{ name, tier, span, want string }{
		{"empty tier", `""`, "", "quote_tier"},
		{"unknown tier", `"fuzzy"`, "", "quote_tier"},
		{"number tier", `1`, "", "quote_tier"},
		{"null tier", `null`, "", "quote_tier"},
		{"scalar span", "", `"0-5"`, "span"},
		{"number span", "", `5`, "span"},
		{"array span", "", `[0,5]`, "span"},
		{"unknown key", "", span(`"start":0,"end":5,"style":"x"`), "style"},
		{"case variant", "", span(`"Start":0,"end":5`), "Start"},
		{"no start", "", span(`"end":5`), "start"},
		{"no end", "", span(`"start":0`), "end"},
		{"no hash", "", `{"start":0,"end":5}`, "text_hash"},
		{"bad hash", "", `{"start":0,"end":5,"text_hash":"sha256:ABC"}`, "text_hash"},
		{"negative", "", span(`"start":-1,"end":5`), "start"},
		{"fraction", "", span(`"start":0.5,"end":5`), "span"},
		{"string offset", "", span(`"start":"0","end":5`), "span"},
		{"reversed", "", span(`"start":6,"end":5`), "start"},
		{"huge", "", span(`"start":0,"end":1e12`), "end"},
		{"empty segments", "", segments(`[]`), "segments"},
		{"unordered", "", segments(`[{"start":10,"end":12},{"start":2,"end":4}]`), "segments[1]"},
		{"overlap", "", segments(`[{"start":2,"end":8},{"start":7,"end":9}]`), "segments[1]"},
		{"reversed segment", "", segments(`[{"start":4,"end":3}]`), "segments[0]"},
		{"before span", "", segments(`[{"start":1,"end":4}]`), "segments[0]"},
		{"after span", "", segments(`[{"start":2,"end":21}]`), "segments[0]"},
		{"segment key", "", segments(`[{"start":2,"end":4,"text":"x"}]`), "text"},
		{"segment no end", "", segments(`[{"start":2}]`), "end"},
		{"too many", "", segments(many), "segments"},
	} {
		doc, entities := citedV2(t, c.tier, c.span)
		err := texturedoc.ValidateV2(doc, entities)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to name %q", c.name, err, c.want)
		}
	}
}

// The attributes are optional: a document without them is read and written as
// before, byte for byte, and a span nested as deep as prose goes still parses.
func TestV2CitationRecordIsOptionalAndNests(t *testing.T) {
	doc, entities := citedV2(t, "", "")
	before, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := texturedoc.ValidateV2(doc, entities); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(doc)
	if string(before) != string(after) || strings.Contains(string(after), "quote_tier") || strings.Contains(string(after), "span") {
		t.Fatalf("changed: %s", after)
	}
	cited, _ := citedV2(t, `"exact"`, span(`"start":0,"end":20,"segments":[{"start":0,"end":5},{"start":9,"end":20}]`))
	node := *cited.Doc.Content[0].Prose
	for i := 0; i < 6; i++ {
		node = texturedoc.Node{Type: "bullet_list", Attrs: map[string]any{"id": "l" + string(rune('a'+i))}, Content: []texturedoc.Node{
			{Type: "list_item", Attrs: map[string]any{"id": "i" + string(rune('a'+i))}, Content: []texturedoc.Node{node}}}}
	}
	cited.Doc.Content[0].Prose = &node
	raw, err := json.Marshal(cited)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := texturedoc.ParseV2(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := texturedoc.ValidateV2(parsed, entities); err != nil {
		t.Fatal(err)
	}
}
