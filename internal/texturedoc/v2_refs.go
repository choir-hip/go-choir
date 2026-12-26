package texturedoc

import (
	"fmt"
	"strings"
)

// SourceRefOccurrence is one source reference inside a typed (v2/v4) document
// in deterministic document order. Path uniquely identifies the occurrence's
// position inside the document tree; NodeID identifies its owning node or block.
type SourceRefOccurrence struct {
	Path           string
	NodeID         string
	SourceEntityID string
	DisplayMode    string
}

// WalkTypedSourceRefs returns every source reference in a typed v2/v4 document
// (prose source_ref nodes and typed block Ref fields, including derived_from)
// in deterministic document order.
func WalkTypedSourceRefs(doc DocV2) []SourceRefOccurrence {
	var out []SourceRefOccurrence
	emit := func(path, nodeID, sourceEntityID, displayMode string) {
		displayMode = strings.TrimSpace(displayMode)
		if displayMode == "" {
			displayMode = "numbered_ref"
		}
		out = append(out, SourceRefOccurrence{
			Path:           path,
			NodeID:         strings.TrimSpace(nodeID),
			SourceEntityID: strings.TrimSpace(sourceEntityID),
			DisplayMode:    displayMode,
		})
	}
	emitRef := func(path, nodeID string, ref *Ref) {
		if ref == nil {
			return
		}
		emit(path, nodeID, ref.SourceEntityID, "numbered_ref")
	}
	emitRefs := func(basePath, nodeID string, refs []Ref) {
		for j, r := range refs {
			emit(fmt.Sprintf("%s[%d]", basePath, j), nodeID, r.SourceEntityID, "numbered_ref")
		}
	}
	var walkProse func(node Node, path string)
	walkProse = func(node Node, path string) {
		if node.Type == "source_ref" {
			id, _ := node.Attrs["id"].(string)
			legacyID, _ := node.Attrs["source_entity_id"].(string)
			displayMode, _ := node.Attrs["display_mode"].(string)
			emit(path, id, legacyID, displayMode)
		}
		for j, child := range node.Content {
			walkProse(child, fmt.Sprintf("%s.content[%d]", path, j))
		}
	}
	var walkExpr func(ex ExprNode, path, nodeID string)
	walkExpr = func(ex ExprNode, path, nodeID string) {
		emitRef(path+".ref", nodeID, ex.Ref)
		for j, child := range ex.Args {
			walkExpr(child, fmt.Sprintf("%s.args[%d]", path, j), nodeID)
		}
	}

	for i, b := range doc.Doc.Content {
		switch {
		case b.Prose != nil:
			walkProse(*b.Prose, fmt.Sprintf("doc.content[%d]", i))
		case b.Para != nil:
			bp := fmt.Sprintf("doc.content[%d].para", i)
			for j, s := range b.Para.Spans {
				emitRef(fmt.Sprintf("%s.spans[%d].ref", bp, j), b.Para.ID, s.Ref)
			}
			emitRefs(bp+".derived_from", b.Para.ID, b.Para.DerivedFrom)
		case b.Claims != nil:
			bp := fmt.Sprintf("doc.content[%d].claims", i)
			for j, row := range b.Claims.Rows {
				emitRefs(fmt.Sprintf("%s.rows[%d].refs", bp, j), row.ID, row.Refs)
			}
			emitRefs(bp+".derived_from", b.Claims.ID, b.Claims.DerivedFrom)
		case b.Matrix != nil:
			bp := fmt.Sprintf("doc.content[%d].matrix", i)
			for j, row := range b.Matrix.Rows {
				for k, cell := range row.Cells {
					emitRef(fmt.Sprintf("%s.rows[%d].cells[%d].ref", bp, j, k), b.Matrix.ID, cell.Ref)
				}
			}
			emitRefs(bp+".derived_from", b.Matrix.ID, b.Matrix.DerivedFrom)
		case b.Timeline != nil:
			bp := fmt.Sprintf("doc.content[%d].timeline", i)
			for j, ev := range b.Timeline.Events {
				emitRefs(fmt.Sprintf("%s.events[%d].refs", bp, j), ev.ID, ev.Refs)
			}
			emitRefs(bp+".derived_from", b.Timeline.ID, b.Timeline.DerivedFrom)
		case b.Scenario != nil:
			bp := fmt.Sprintf("doc.content[%d].scenario", i)
			for j, p := range b.Scenario.Params {
				emitRef(fmt.Sprintf("%s.params[%d].ref", bp, j), b.Scenario.ID, p.Ref)
			}
			for j, o := range b.Scenario.Outputs {
				walkExpr(o.Expr, fmt.Sprintf("%s.outputs[%d].expr", bp, j), b.Scenario.ID)
			}
			emitRefs(bp+".derived_from", b.Scenario.ID, b.Scenario.DerivedFrom)
		case b.Clip != nil:
			bp := fmt.Sprintf("doc.content[%d].clip", i)
			emit(bp+".source", b.Clip.ID, b.Clip.Source.SourceEntityID, "numbered_ref")
			emitRefs(bp+".derived_from", b.Clip.ID, b.Clip.DerivedFrom)
		case b.Figure != nil:
			bp := fmt.Sprintf("doc.content[%d].figure", i)
			emit(bp+".ref", b.Figure.ID, b.Figure.Ref.SourceEntityID, "numbered_ref")
			emitRefs(bp+".derived_from", b.Figure.ID, b.Figure.DerivedFrom)
		case b.Frame != nil:
			bp := fmt.Sprintf("doc.content[%d].frame", i)
			emitRefs(bp+".derived_from", b.Frame.ID, b.Frame.DerivedFrom)
		case b.Transclusion != nil:
			bp := fmt.Sprintf("doc.content[%d].transclusion", i)
			emit(bp+".ref", b.Transclusion.ID, b.Transclusion.Ref.SourceEntityID, "numbered_ref")
			emitRefs(bp+".derived_from", b.Transclusion.ID, b.Transclusion.DerivedFrom)
		case b.Chart != nil:
			bp := fmt.Sprintf("doc.content[%d].chart", i)
			for j, s := range b.Chart.Series {
				emitRef(fmt.Sprintf("%s.series[%d].ref", bp, j), b.Chart.ID, s.Ref)
				for k, pt := range s.Points {
					emitRef(fmt.Sprintf("%s.series[%d].points[%d].ref", bp, j, k), b.Chart.ID, pt.Ref)
				}
			}
			for j, a := range b.Chart.Annotations {
				emitRef(fmt.Sprintf("%s.annotations[%d].ref", bp, j), b.Chart.ID, a.Ref)
			}
			emitRefs(bp+".derived_from", b.Chart.ID, b.Chart.DerivedFrom)
		case b.Graph != nil:
			bp := fmt.Sprintf("doc.content[%d].graph", i)
			for j, n := range b.Graph.Nodes {
				emitRef(fmt.Sprintf("%s.nodes[%d].ref", bp, j), b.Graph.ID, n.Ref)
			}
			emitRefs(bp+".derived_from", b.Graph.ID, b.Graph.DerivedFrom)
		case b.Scene != nil:
			bp := fmt.Sprintf("doc.content[%d].scene", i)
			for j, c := range b.Scene.Cues {
				emitRefs(fmt.Sprintf("%s.cues[%d].refs", bp, j), b.Scene.ID, c.Refs)
			}
			emitRefs(bp+".derived_from", b.Scene.ID, b.Scene.DerivedFrom)
		}
	}
	return out
}
