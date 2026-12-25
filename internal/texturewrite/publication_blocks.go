package texturewrite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// PublicationBlocks extracts deterministic, quotable blocks from a published
// story's stored body_doc and plain-text content. Both corpusd (serving
// /internal/platform/published/story and resolving publication anchors at
// publish time) and Texture use this one projection so block IDs and hashes
// always agree.
//
// For choir.texture_doc.v2 and choir.texture_doc.v4 bodies, blocks are projected
// strictly through texturedoc.PublicViewV4 so non-supported/owner-private claim
// rows and hidden-claim scene cues are never exposed or quotable. Any
// non-empty, non-null bodyDoc fails closed (returns nil) unless it parses
// cleanly as a valid v1, v2, or v4 document with no trailing data (and v2
// documents carrying v4-only blocks fail closed) — never falling back to
// content, which for v2/v4 revisions holds the owner-audience text projection.
func PublicationBlocks(bodyDoc json.RawMessage, content string) []quotematch.Block {
	trimmed := strings.TrimSpace(string(bodyDoc))
	if trimmed == "" || trimmed == "null" {
		return plainContentBlocks(content)
	}
	var top map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(bodyDoc))
	if err := dec.Decode(&top); err != nil || top == nil {
		return nil
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil
	}
	rawSchema, hasSchema := top["schema"]
	if !hasSchema {
		return nil
	}
	var schema string
	if err := json.Unmarshal(rawSchema, &schema); err != nil {
		return nil
	}
	switch schema {
	case texturedoc.SchemaV2, texturedoc.SchemaV4:
		v2, err := texturedoc.ParseTyped(bodyDoc)
		if err != nil {
			return nil
		}
		if v2.Schema == texturedoc.SchemaV2 {
			for _, b := range v2.Doc.Content {
				if b.Chart != nil || b.Graph != nil || b.Scene != nil {
					return nil
				}
			}
		}
		return publicationBlocksV2(texturedoc.PublicViewV4(v2))
	case texturedoc.SchemaV1:
		var doc texturedoc.StructuredTextureDoc
		if err := json.Unmarshal(bodyDoc, &doc); err != nil || doc.Doc.Type != "doc" || len(doc.Doc.Content) == 0 {
			return nil
		}
		out := make([]quotematch.Block, 0, len(doc.Doc.Content))
		for i, b := range doc.Doc.Content {
			text := strings.Join(strings.Fields(plainText(b)), " ")
			if text == "" {
				continue
			}
			id := nodeID(b)
			if id == "" {
				id = fmt.Sprintf("p%d", i+1)
			}
			out = append(out, quotematch.Block{ID: id, Kind: b.Type, Text: text})
		}
		return out
	default:
		return nil
	}
}

func publicationBlocksV2(doc texturedoc.DocV2) []quotematch.Block {
	out := make([]quotematch.Block, 0, len(doc.Doc.Content))
	for i, b := range doc.Doc.Content {
		if b.Changed != nil {
			continue
		}
		text := strings.Join(strings.Fields(v2BlockText(b)), " ")
		if text == "" {
			continue
		}
		id := b.ID()
		if id == "" {
			id = fmt.Sprintf("p%d", i+1)
		}
		out = append(out, quotematch.Block{ID: id, Kind: b.Kind(), Text: text})
	}
	return out
}

func v2BlockText(b texturedoc.BlockV2) string {
	switch {
	case b.Prose != nil:
		return plainText(*b.Prose)
	case b.Para != nil:
		var sb strings.Builder
		for _, s := range b.Para.Spans {
			switch s.Kind {
			case texturedoc.SpanText, texturedoc.SpanStrong, texturedoc.SpanEmph, texturedoc.SpanEntity:
				sb.WriteString(s.Text)
			case texturedoc.SpanQuote:
				sb.WriteByte('"')
				sb.WriteString(s.Text)
				sb.WriteByte('"')
			case texturedoc.SpanQty:
				if s.Value != nil {
					sb.WriteString(texturedoc.FormatNumber(*s.Value))
					sb.WriteString(v2UnitSeparator(s.Unit))
					sb.WriteString(s.Unit)
				}
			}
		}
		return sb.String()
	case b.Claims != nil:
		parts := make([]string, 0, len(b.Claims.Rows))
		for _, r := range b.Claims.Rows {
			if t := strings.TrimSpace(r.Claim); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, " ")
	case b.Matrix != nil:
		parts := make([]string, 0, len(b.Matrix.Rows)+1)
		if c := strings.TrimSpace(b.Matrix.Caption); c != "" {
			parts = append(parts, c)
		}
		for _, row := range b.Matrix.Rows {
			cells := make([]string, 0, len(row.Cells))
			for _, cell := range row.Cells {
				v := strings.TrimSpace(cell.Value)
				if cell.Unit != "" {
					v += v2UnitSeparator(cell.Unit) + cell.Unit
				}
				if v != "" {
					cells = append(cells, v)
				}
			}
			if len(cells) > 0 {
				parts = append(parts, strings.Join(cells, " | "))
			}
		}
		return strings.Join(parts, " ")
	case b.Timeline != nil:
		parts := make([]string, 0, len(b.Timeline.Events))
		for _, e := range b.Timeline.Events {
			parts = append(parts, strings.TrimSpace(e.At+": "+e.Text))
		}
		return strings.Join(parts, " ")
	case b.Scenario != nil:
		return b.Scenario.Caption
	case b.Clip != nil:
		return b.Clip.Caption
	case b.Figure != nil:
		return strings.TrimSpace(b.Figure.Caption + " " + b.Figure.Alt)
	case b.Transclusion != nil:
		return strings.TrimSpace(b.Transclusion.Quote + " " + b.Transclusion.Caption)
	case b.Chart != nil:
		parts := []string{strings.TrimSpace(b.Chart.Caption)}
		for _, s := range b.Chart.Series {
			if l := strings.TrimSpace(s.Label); l != "" {
				parts = append(parts, l)
			}
		}
		for _, a := range b.Chart.Annotations {
			if l := strings.TrimSpace(a.Label); l != "" {
				parts = append(parts, l)
			}
		}
		return strings.Join(parts, " ")
	case b.Graph != nil:
		parts := []string{strings.TrimSpace(b.Graph.Caption)}
		for _, n := range b.Graph.Nodes {
			if l := strings.TrimSpace(n.Label); l != "" {
				parts = append(parts, l)
			}
			if d := strings.TrimSpace(n.Detail); d != "" {
				parts = append(parts, d)
			}
		}
		return strings.Join(parts, " ")
	case b.Scene != nil:
		parts := []string{strings.TrimSpace(b.Scene.Caption)}
		for _, c := range b.Scene.Cues {
			if t := strings.TrimSpace(c.SpokenText); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, " ")
	case b.Frame != nil:
		return b.Frame.Text
	}
	return ""
}

func v2UnitSeparator(unit string) string {
	for _, r := range unit {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return " "
		}
		return ""
	}
	return ""
}

func plainContentBlocks(content string) []quotematch.Block {
	normalized := strings.ReplaceAll(strings.TrimSpace(content), "\r\n", "\n")
	if normalized == "" {
		return nil
	}
	rawParts := strings.Split(normalized, "\n\n")
	out := make([]quotematch.Block, 0, len(rawParts))
	for _, part := range rawParts {
		text := strings.Join(strings.Fields(part), " ")
		if text == "" {
			continue
		}
		out = append(out, quotematch.Block{
			ID:   fmt.Sprintf("p%d", len(out)+1),
			Kind: "paragraph",
			Text: text,
		})
	}
	return out
}
