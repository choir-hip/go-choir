package texturedoc

// Failure list for choir.texture_doc.v2 BlockTransclusion (Stage 2, lock 3.0.0):
//   T1  valid transclusion block (with and without caption) passes ParseV2, ValidateV2, ProjectV2 (owner & public), CheckV2Wire
//   T2  rejects empty/oversize quote, oversize caption, HTML/entities/{{/}}, unknown fields (url/style/color),
//       missing/undeclared ref, derived_from omitting ref, and > MaxTransclusions blocks in one doc
//   T3  PublicViewV2 preserves transclusion & its id in changed; CheckRefsKept refuses dropping ref/derived_from
//       when quote is unchanged (normalized) and allows changing ref when quote is reworded
//   T4  ProjectV2 text matches "\"<quote>\" — <caption> [n]" (with caption) and "\"<quote>\" [n]" (without caption)

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func transclusionDocJSON(blocks ...string) string {
	return `{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"doc-tr"},"content":[` + strings.Join(blocks, ",") + `]}}`
}

func TestTransclusionValidAndProjection(t *testing.T) {
	all := v2Entities()
	withCaption := transclusionDocJSON(`{"type":"transclusion","id":"tr1","ref":{"source_entity_id":"src_b"},"quote":"The harbor reopened at dawn.","caption":"From Harbor Strike Ends","derived_from":[{"source_entity_id":"src_b"}]}`)
	noCaption := transclusionDocJSON(`{"type":"transclusion","id":"tr2","ref":{"source_entity_id":"src_a"},"quote":"Approved seven to four.","derived_from":[{"source_entity_id":"src_a"}]}`)

	for _, tc := range []struct {
		name     string
		raw      string
		entities []SourceEntity
		want     string
	}{
		{"with caption", withCaption, []SourceEntity{all[1]}, `"The harbor reopened at dawn." — From Harbor Strike Ends [1]`},
		{"without caption", noCaption, []SourceEntity{all[0]}, `"Approved seven to four." [1]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := ParseV2([]byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseV2: %v", err)
			}
			if err := CheckV2Wire(doc); err != nil {
				t.Fatalf("CheckV2Wire: %v", err)
			}
			owner, err := ProjectV2(doc, tc.entities, ProjectOptions{})
			if err != nil {
				t.Fatalf("ProjectV2(owner): %v", err)
			}
			pub, err := ProjectV2(doc, tc.entities, ProjectOptions{Audience: AudiencePublic})
			if err != nil {
				t.Fatalf("ProjectV2(public): %v", err)
			}
			if owner.Text != tc.want || pub.Text != tc.want {
				t.Fatalf("projection owner=%q public=%q, want %q", owner.Text, pub.Text, tc.want)
			}
		})
	}
}

func TestTransclusionRefusals(t *testing.T) {
	entities := v2Entities()[:2]
	valid := func(over map[string]any) string {
		m := map[string]any{
			"type":         "transclusion",
			"id":           "tr1",
			"ref":          map[string]any{"source_entity_id": "src_b"},
			"quote":        "The harbor reopened at dawn.",
			"caption":      "Harbor report",
			"derived_from": []any{map[string]any{"source_entity_id": "src_b"}},
		}
		for k, v := range over {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return transclusionDocJSON(string(b))
	}

	cases := []struct {
		name string
		raw  string
	}{
		{"empty quote", valid(map[string]any{"quote": ""})},
		{"oversize quote", valid(map[string]any{"quote": strings.Repeat("a", MaxTransclusionRunes+1)})},
		{"oversize caption", valid(map[string]any{"caption": strings.Repeat("c", MaxCaptionRunes+1)})},
		{"html in quote", valid(map[string]any{"quote": "<b>bad</b>"})},
		{"entity in quote", valid(map[string]any{"quote": "bad &amp; worse"})},
		{"brace token in quote", valid(map[string]any{"quote": "bad {{cite x}}"})},
		{"html in caption", valid(map[string]any{"caption": "<script>x</script>"})},
		{"unknown field url", valid(map[string]any{"url": "https://evil.example"})},
		{"unknown field style", valid(map[string]any{"style": "color:red"})},
		{"unknown field color", valid(map[string]any{"color": "#fff"})},
		{"missing ref", valid(map[string]any{"ref": nil})},
		{"undeclared ref", valid(map[string]any{"ref": map[string]any{"source_entity_id": "src_missing"}, "derived_from": []any{map[string]any{"source_entity_id": "src_missing"}}})},
		{"derived_from omits ref", valid(map[string]any{"derived_from": []any{map[string]any{"source_entity_id": "src_a"}}})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := ParseV2([]byte(tc.raw))
			if err != nil {
				return
			}
			if err := ValidateV2(doc, entities); err == nil {
				t.Fatalf("expected refusal for %s, got nil", tc.name)
			}
		})
	}

	var many []string
	for i := 0; i < MaxTransclusions+1; i++ {
		many = append(many, fmt.Sprintf(`{"type":"transclusion","id":"tr-%d","ref":{"source_entity_id":"src_b"},"quote":"Quote %d.","derived_from":[{"source_entity_id":"src_b"}]}`, i, i))
	}
	doc, err := ParseV2([]byte(transclusionDocJSON(many...)))
	if err != nil {
		t.Fatalf("ParseV2(many): %v", err)
	}
	if err := ValidateV2(doc, entities); err == nil {
		t.Fatalf("expected refusal for %d transclusion blocks (max %d)", len(many), MaxTransclusions)
	}
}

func TestTransclusionPublicViewAndRefsKept(t *testing.T) {
	baseRaw := transclusionDocJSON(
		`{"type":"transclusion","id":"tr1","ref":{"source_entity_id":"src_b"},"quote":"The harbor reopened at dawn.","caption":"Harbor","derived_from":[{"source_entity_id":"src_b"}]}`,
		`{"type":"changed","id":"ch1","since":"rev-1","added":["tr1"],"retired":[],"reworded":[]}`,
	)
	base := mustParseV2(t, baseRaw)
	pub := PublicViewV2(base)
	if len(pub.Doc.Content) != 2 || pub.Doc.Content[0].Transclusion == nil || len(pub.Doc.Content[1].Changed.Added) != 1 || pub.Doc.Content[1].Changed.Added[0] != "tr1" {
		t.Fatalf("PublicViewV2 dropped transclusion or its changed id: %+v", pub.Doc.Content)
	}

	// Same quote (different case/punctuation), ref changed -> refused.
	droppedRef := mustParseV2(t, transclusionDocJSON(
		`{"type":"transclusion","id":"tr1","ref":{"source_entity_id":"src_a"},"quote":"the harbor reopened at dawn","caption":"Harbor","derived_from":[{"source_entity_id":"src_a"}]}`,
	))
	if err := CheckRefsKept(base, droppedRef); err == nil {
		t.Fatal("expected CheckRefsKept to refuse changing ref when quote is unchanged")
	}

	// Same quote, derived_from dropped -> refused.
	droppedDerived := mustParseV2(t, transclusionDocJSON(
		`{"type":"transclusion","id":"tr1","ref":{"source_entity_id":"src_b"},"quote":"The harbor reopened at dawn.","caption":"Harbor","derived_from":[]}`,
	))
	if err := CheckRefsKept(base, droppedDerived); err == nil {
		t.Fatal("expected CheckRefsKept to refuse dropping derived_from when quote is unchanged")
	}

	// Reworded quote, ref changed -> allowed.
	reworded := mustParseV2(t, transclusionDocJSON(
		`{"type":"transclusion","id":"tr1","ref":{"source_entity_id":"src_a"},"quote":"Terminals opened at noon.","caption":"Harbor","derived_from":[{"source_entity_id":"src_a"}]}`,
	))
	if err := CheckRefsKept(base, reworded); err != nil {
		t.Fatalf("expected CheckRefsKept to allow changing ref when quote is reworded, got %v", err)
	}

	// ComputeChanged tracks transclusion as added, reworded, and retired.
	empty := mustParseV2(t, transclusionDocJSON(`{"type":"frame","id":"fr1","text":"Summary.","from":"2026-12-01","to":"2026-12-02"}`))
	added := ComputeChanged(empty, reworded, "rev-0")
	if len(added.Added) != 1 || added.Added[0] != "tr1" {
		t.Fatalf("ComputeChanged(added) = %+v, want added=[tr1]", added)
	}
	chReword := ComputeChanged(base, reworded, "rev-1")
	if len(chReword.Reworded) != 1 || chReword.Reworded[0] != "tr1" {
		t.Fatalf("ComputeChanged(reworded) = %+v, want reworded=[tr1]", chReword)
	}
	retired := ComputeChanged(reworded, empty, "rev-2")
	if len(retired.Retired) != 1 || retired.Retired[0] != "tr1" {
		t.Fatalf("ComputeChanged(retired) = %+v, want retired=[tr1]", retired)
	}
}

// Failure list: the seventh pin becomes prose or the new quota ships under the old lock.
func TestDeskTransclusionVocabulary(t *testing.T) {
	if MaxTransclusions != 36 || V2Version != "4.1.0" {
		t.Fatal(MaxTransclusions, V2Version)
	}
}

// A full broadsheet and its six selected child desks must fit together.
func TestDeskDocumentFullPage(t *testing.T) {
	var pins []DeskPin
	for i := 1; i <= 36; i++ {
		id := fmt.Sprintf("pub-%d", i)
		pins = append(pins, DeskPin{PublicationID: id, RevisionID: "rev-" + id, Route: "/pub/texture/" + id, Quote: "Pinned headline", Version: i})
	}
	doc, es, err := DeskDocument("beat-index:front", pins)
	if err != nil || len(doc.Doc.Content) != 36 || len(es) != 36 {
		t.Fatal(len(es), err)
	}
	for i, b := range doc.Doc.Content {
		if b.Transclusion == nil || b.Transclusion.Ref.SourceEntityID != es[i].SourceEntityID || !strings.HasSuffix(es[i].Target.URI, fmt.Sprintf("/v%d", i+1)) {
			t.Fatal(i, b)
		}
	}
	if _, _, err := DeskDocument("beat-index:front", append(pins, pins[0])); err == nil {
		t.Fatal("accepted 37 blocks")
	}
}
