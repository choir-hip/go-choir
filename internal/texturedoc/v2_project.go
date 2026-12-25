package texturedoc

import (
	"fmt"
	"strings"
	"unicode"
)

// The text projection of a v2 revision is its `content` (design 2.3, tier T0): what Kobo, TTS and mail read without ever drawing a block. The prose subset
// projects exactly as v1 (the same renderer); each typed block defines its own text, below. The server writes it; a client that draws blocks and a client that
// reads text read one revision.

// Audience says who the projection is for.
type Audience string

const (
	// AudienceOwner is the zero value: every claims row, with its verdict.
	AudienceOwner Audience = ""
	// AudiencePublic hides every claims row whose verdict is not `supported` (owner decision D1, default: those stay owner-private until resolved; the
	// verdict is stored, the view hides). A ledger left with no row disappears.
	AudiencePublic Audience = "public"
)

// ProjectOptions are the options of ProjectV2.
type ProjectOptions struct {
	Audience Audience
}

// ProjectV2 validates a v2 document and projects it to text. The document is validated whole, whatever the audience; the public text is the projection of
// PublicViewV2.
func ProjectV2(doc DocV2, entities []SourceEntity, opts ProjectOptions, unusedSourceEntityIDs ...string) (Projection, error) {
	if err := ValidateV2(doc, entities, unusedSourceEntityIDs...); err != nil {
		return Projection{}, err
	}
	if opts.Audience == AudiencePublic {
		doc = PublicViewV2(doc)
	}
	return projectV2(doc, entities), nil
}

// PublicViewV2 returns the document as a public reader may see it. A claims row that is not `supported` is removed, and with it everything that would say it
// existed: a ledger with no row left is removed; a ledger's derived_from keeps only the refs its visible rows hold (a ref with a selector only when a visible
// row holds that very selector; a source cited by a visible row only at another selector is named by that row's ref); and the host's `changed` block keeps only
// ids the public document shows (an allowlist: an id of a hidden row, of a removed ledger or of nothing in the document is dropped, and so are `retired` ids,
// which name things no longer in the document and so cannot be shown to have been public). It does not validate (the full document did); a revision stores the
// full document.
func PublicViewV2(doc DocV2) DocV2 {
	visibleBlockIDs := map[string]bool{}
	hiddenSubIDsByBlock := map[string]map[string]bool{}
	hiddenClaimSources := map[string]bool{}
	visibleBlockSources := map[string]bool{}
	keptClaims := map[int]Claims{}
	for i, b := range doc.Doc.Content {
		if b.Claims != nil {
			kept := *b.Claims
			kept.Rows = nil
			hidden := map[string]bool{}
			var visibleRefs []Ref
			for _, r := range b.Claims.Rows {
				if r.Verdict == VerdictSupported {
					kept.Rows = append(kept.Rows, r)
					visibleRefs = append(visibleRefs, r.Refs...)
					for _, ref := range r.Refs {
						if ref.SourceEntityID != "" {
							visibleBlockSources[ref.SourceEntityID] = true
						}
					}
				} else {
					hidden[r.ID] = true
					for _, ref := range r.Refs {
						if ref.SourceEntityID != "" {
							hiddenClaimSources[ref.SourceEntityID] = true
						}
					}
				}
			}
			if len(hidden) > 0 {
				hiddenSubIDsByBlock[b.Claims.ID] = hidden
			}
			if len(kept.Rows) > 0 {
				kept.DerivedFrom = nil
				for _, d := range b.Claims.DerivedFrom {
					if ref, ok := publicDerived(d, visibleRefs); ok {
						kept.DerivedFrom = append(kept.DerivedFrom, ref)
					}
				}
				keptClaims[i] = kept
				visibleBlockIDs[b.Claims.ID] = true
			}
			continue
		}
		if b.Changed != nil || b.Scene != nil {
			continue
		}
		if b.Chart != nil {
			for _, s := range b.Chart.Series {
				if s.Ref != nil && s.Ref.SourceEntityID != "" {
					visibleBlockSources[s.Ref.SourceEntityID] = true
				}
				for _, p := range s.Points {
					if p.Ref != nil && p.Ref.SourceEntityID != "" {
						visibleBlockSources[p.Ref.SourceEntityID] = true
					}
				}
			}
			continue
		}
		if id := b.ID(); id != "" {
			visibleBlockIDs[id] = true
		}
		for srcID := range blockSourceEntityIDs(b) {
			visibleBlockSources[srcID] = true
		}
	}
	hiddenClaimOnlySources := map[string]bool{}
	for srcID := range hiddenClaimSources {
		if !visibleBlockSources[srcID] {
			hiddenClaimOnlySources[srcID] = true
		}
	}
	keptCharts := map[int]Chart{}
	for i, b := range doc.Doc.Content {
		if b.Chart == nil {
			continue
		}
		outCh := *b.Chart
		outCh.Annotations = nil
		outCh.DerivedFrom = nil
		var keptChartRefs []Ref
		for _, s := range b.Chart.Series {
			if s.Ref != nil {
				keptChartRefs = append(keptChartRefs, *s.Ref)
			}
			for _, p := range s.Points {
				if p.Ref != nil {
					keptChartRefs = append(keptChartRefs, *p.Ref)
				}
			}
		}
		droppedChartAnnSources := map[string]bool{}
		for _, a := range b.Chart.Annotations {
			if a.Ref != nil && hiddenClaimOnlySources[a.Ref.SourceEntityID] {
				droppedChartAnnSources[a.Ref.SourceEntityID] = true
				if b.Chart.ID != "" && a.ID != "" {
					if hiddenSubIDsByBlock[b.Chart.ID] == nil {
						hiddenSubIDsByBlock[b.Chart.ID] = map[string]bool{}
					}
					hiddenSubIDsByBlock[b.Chart.ID][a.ID] = true
				}
				continue
			}
			outCh.Annotations = append(outCh.Annotations, a)
			if a.Ref != nil {
				keptChartRefs = append(keptChartRefs, *a.Ref)
			}
		}
		for _, d := range b.Chart.DerivedFrom {
			if ref, ok := publicDerived(d, keptChartRefs); ok {
				outCh.DerivedFrom = append(outCh.DerivedFrom, ref)
			} else if !droppedChartAnnSources[d.SourceEntityID] && !hiddenClaimOnlySources[d.SourceEntityID] {
				outCh.DerivedFrom = append(outCh.DerivedFrom, d)
			}
		}
		if len(b.Chart.DerivedFrom) > 0 && len(outCh.DerivedFrom) == 0 {
			continue
		}
		keptCharts[i] = outCh
		if b.Chart.ID != "" {
			visibleBlockIDs[b.Chart.ID] = true
		}
	}
	visibleScenes := map[int]bool{}
	filterScene := func(s Scene) (Scene, bool) {
		outS := s
		outS.Cues = nil
		var keptCueRefs []Ref
		droppedCueSources := map[string]bool{}
		for _, c := range s.Cues {
			origRefs := c.Refs
			keep := visibleBlockIDs[c.TargetBlockID]
			if keep {
				if hidden := hiddenSubIDsByBlock[c.TargetBlockID]; len(hidden) > 0 && len(c.FocusIDs) > 0 {
					var keptFocus []string
					for _, fid := range c.FocusIDs {
						if !hidden[fid] {
							keptFocus = append(keptFocus, fid)
						}
					}
					if len(keptFocus) == 0 {
						keep = false
					} else {
						c.FocusIDs = keptFocus
					}
				}
			}
			if keep && len(origRefs) > 0 {
				var filteredRefs []Ref
				for _, ref := range origRefs {
					if !hiddenClaimOnlySources[ref.SourceEntityID] {
						filteredRefs = append(filteredRefs, ref)
					}
				}
				if len(filteredRefs) == 0 {
					keep = false
				} else {
					c.Refs = filteredRefs
				}
			}
			if !keep {
				for _, ref := range origRefs {
					if ref.SourceEntityID != "" {
						droppedCueSources[ref.SourceEntityID] = true
					}
				}
				continue
			}
			keptCueRefs = append(keptCueRefs, c.Refs...)
			outS.Cues = append(outS.Cues, c)
		}
		if len(outS.Cues) == 0 {
			return Scene{}, false
		}
		outS.DerivedFrom = nil
		for _, d := range s.DerivedFrom {
			if ref, ok := publicDerived(d, keptCueRefs); ok {
				outS.DerivedFrom = append(outS.DerivedFrom, ref)
			} else if !droppedCueSources[d.SourceEntityID] && !hiddenClaimOnlySources[d.SourceEntityID] {
				outS.DerivedFrom = append(outS.DerivedFrom, d)
			}
		}
		if len(s.DerivedFrom) > 0 && len(outS.DerivedFrom) == 0 {
			return Scene{}, false
		}
		return outS, true
	}
	for progressed := true; progressed; {
		progressed = false
		for i, b := range doc.Doc.Content {
			if b.Scene == nil || visibleScenes[i] {
				continue
			}
			if _, ok := filterScene(*b.Scene); ok {
				visibleScenes[i] = true
				if b.Scene.ID != "" {
					visibleBlockIDs[b.Scene.ID] = true
				}
				progressed = true
			}
		}
	}
	keptScenes := map[int]Scene{}
	for i, b := range doc.Doc.Content {
		if b.Scene == nil || !visibleScenes[i] {
			continue
		}
		if s, ok := filterScene(*b.Scene); ok {
			keptScenes[i] = s
		}
	}
	out := doc
	out.Doc.Content = nil
	for i, b := range doc.Doc.Content {
		switch {
		case b.Claims != nil:
			kept, ok := keptClaims[i]
			if !ok {
				continue
			}
			out.Doc.Content = append(out.Doc.Content, BlockV2{Claims: &kept})
		case b.Chart != nil:
			kept, ok := keptCharts[i]
			if !ok {
				continue
			}
			out.Doc.Content = append(out.Doc.Content, BlockV2{Chart: &kept})
		case b.Graph != nil:
			g := *b.Graph
			g.Nodes = append([]GraphNode(nil), b.Graph.Nodes...)
			for j := range g.Nodes {
				if g.Nodes[j].TargetBlockID != "" && !visibleBlockIDs[g.Nodes[j].TargetBlockID] {
					g.Nodes[j].TargetBlockID = ""
				}
			}
			out.Doc.Content = append(out.Doc.Content, BlockV2{Graph: &g})
		case b.Scene != nil:
			s, ok := keptScenes[i]
			if !ok {
				continue
			}
			out.Doc.Content = append(out.Doc.Content, BlockV2{Scene: &s})
		default:
			out.Doc.Content = append(out.Doc.Content, b)
		}
	}
	visible := map[string]bool{}
	for _, b := range out.Doc.Content {
		if b.Changed != nil {
			continue
		}
		if id := b.ID(); id != "" {
			visible[id] = true
		}
		if b.Claims != nil {
			for _, r := range b.Claims.Rows {
				visible[r.ID] = true
			}
		}
		if b.Timeline != nil {
			for _, e := range b.Timeline.Events {
				visible[e.ID] = true
			}
		}
		if b.Chart != nil {
			for _, s := range b.Chart.Series {
				visible[b.Chart.ID+"."+s.ID] = true
			}
			for _, a := range b.Chart.Annotations {
				visible[b.Chart.ID+"."+a.ID] = true
			}
		}
		if b.Graph != nil {
			for _, n := range b.Graph.Nodes {
				visible[b.Graph.ID+"."+n.ID] = true
			}
		}
		if b.Scene != nil {
			for _, c := range b.Scene.Cues {
				visible[b.Scene.ID+"."+c.ID] = true
			}
		}
	}
	for i, b := range out.Doc.Content {
		if b.Changed == nil {
			continue
		}
		c := *b.Changed
		c.Added, c.Reworded, c.Retired = onlyVisible(c.Added, visible), onlyVisible(c.Reworded, visible), []string{}
		out.Doc.Content[i] = BlockV2{Changed: &c}
	}
	return out
}

// CitedSourceEntityIDs returns every source_entity_id referenced anywhere in doc.
func CitedSourceEntityIDs(doc DocV2) map[string]bool {
	out := map[string]bool{}
	for _, b := range doc.Doc.Content {
		for id := range blockSourceEntityIDs(b) {
			out[id] = true
		}
	}
	return out
}

// FilterSourceEntities returns the subset of entities referenced by doc, in original order.
func FilterSourceEntities(doc DocV2, entities []SourceEntity) []SourceEntity {
	cited := CitedSourceEntityIDs(doc)
	out := []SourceEntity{}
	for _, e := range entities {
		if cited[e.SourceEntityID] {
			out = append(out, e)
		}
	}
	return out
}

func blockSourceEntityIDs(b BlockV2) map[string]bool {
	out := map[string]bool{}
	addID := func(id string) {
		if id != "" {
			out[id] = true
		}
	}
	addRef := func(r *Ref) {
		if r != nil {
			addID(r.SourceEntityID)
		}
	}
	addRefs := func(refs []Ref) {
		for _, r := range refs {
			addID(r.SourceEntityID)
		}
	}
	var walkProse func(n Node)
	walkProse = func(n Node) {
		if n.Type == "source_ref" {
			if id, ok := n.Attrs["source_entity_id"].(string); ok {
				addID(id)
			}
		}
		for _, child := range n.Content {
			walkProse(child)
		}
	}
	switch {
	case b.Prose != nil:
		walkProse(*b.Prose)
	case b.Para != nil:
		for _, s := range b.Para.Spans {
			addRef(s.Ref)
		}
		addRefs(b.Para.DerivedFrom)
	case b.Claims != nil:
		for _, r := range b.Claims.Rows {
			addRefs(r.Refs)
		}
		addRefs(b.Claims.DerivedFrom)
	case b.Matrix != nil:
		for _, row := range b.Matrix.Rows {
			for _, cell := range row.Cells {
				addRef(cell.Ref)
			}
		}
		addRefs(b.Matrix.DerivedFrom)
	case b.Timeline != nil:
		for _, ev := range b.Timeline.Events {
			addRefs(ev.Refs)
		}
		addRefs(b.Timeline.DerivedFrom)
	case b.Scenario != nil:
		var walkExpr func(ex ExprNode)
		walkExpr = func(ex ExprNode) {
			addRef(ex.Ref)
			for _, child := range ex.Args {
				walkExpr(child)
			}
		}
		for _, p := range b.Scenario.Params {
			addRef(p.Ref)
		}
		for _, o := range b.Scenario.Outputs {
			walkExpr(o.Expr)
		}
		addRefs(b.Scenario.DerivedFrom)
	case b.Clip != nil:
		addRef(&b.Clip.Source)
		addRefs(b.Clip.DerivedFrom)
	case b.Figure != nil:
		addRef(&b.Figure.Ref)
		addRefs(b.Figure.DerivedFrom)
	case b.Frame != nil:
		addRefs(b.Frame.DerivedFrom)
	case b.Transclusion != nil:
		addRef(&b.Transclusion.Ref)
		addRefs(b.Transclusion.DerivedFrom)
	case b.Chart != nil:
		for _, s := range b.Chart.Series {
			addRef(s.Ref)
			for _, pt := range s.Points {
				addRef(pt.Ref)
			}
		}
		for _, a := range b.Chart.Annotations {
			addRef(a.Ref)
		}
		addRefs(b.Chart.DerivedFrom)
	case b.Graph != nil:
		for _, n := range b.Graph.Nodes {
			addRef(n.Ref)
		}
		addRefs(b.Graph.DerivedFrom)
	case b.Scene != nil:
		for _, c := range b.Scene.Cues {
			addRefs(c.Refs)
		}
		addRefs(b.Scene.DerivedFrom)
	}
	return out
}

// publicDerived is a declared derived_from entry as the public may see it: the entry itself when it names no selector (the source is cited by a visible row) or
// a selector a visible row holds; otherwise the first visible ref to that source; and nothing when no visible row cites the source.
func publicDerived(d Ref, visible []Ref) (Ref, bool) {
	var first *Ref
	for i, v := range visible {
		if v.SourceEntityID != d.SourceEntityID {
			continue
		}
		if refKey(v) == refKey(d) {
			return d, true
		}
		if first == nil {
			first = &visible[i]
		}
	}
	switch {
	case first == nil:
		return Ref{}, false
	case d.Selector == nil:
		return d, true
	}
	return *first, true
}

func onlyVisible(ids []string, visible map[string]bool) []string {
	out := []string{}
	for _, id := range ids {
		if visible[id] {
			out = append(out, id)
		}
	}
	return out
}

func projectV2(doc DocV2, entities []SourceEntity) Projection {
	entityByID := make(map[string]SourceEntity, len(entities))
	for _, entity := range entities {
		entityByID[entity.SourceEntityID] = entity
	}
	p := projector{entities: entityByID, numbers: make(map[string]int)}
	n := len(doc.Doc.Content)
	for i, b := range doc.Doc.Content {
		if b.Prose != nil {
			p.renderBlock(*b.Prose, 0)
		} else {
			p.renderTyped(b)
		}
		if i < n-1 {
			p.writeParagraphBreak()
		}
	}
	return Projection{Text: strings.TrimRight(p.builder.String(), "\n"), SourceRefs: p.refs}
}

// marker writes "[n]" for a source and records the anchor.
func (p *projector) marker(r Ref, nodeID string) string {
	number := p.numberFor(r.SourceEntityID)
	entity := p.entities[r.SourceEntityID]
	p.refs = append(p.refs, ProjectedSourceRef{
		Number: number, NodeID: nodeID, SourceEntityID: r.SourceEntityID, DisplayMode: "numbered_ref",
		Title: sourceTitle(entity), TargetKind: entity.Target.Kind,
	})
	return fmt.Sprintf("[%d]", number)
}

// markers is the markers of refs, one per distinct source, in order, with no space between.
func (p *projector) markers(refs []Ref, nodeID string) string {
	var b strings.Builder
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.SourceEntityID] {
			continue
		}
		seen[r.SourceEntityID] = true
		b.WriteString(p.marker(r, nodeID))
	}
	return b.String()
}

func (p *projector) renderTyped(b BlockV2) {
	switch {
	case b.Para != nil:
		p.renderPara(b.Para)
	case b.Claims != nil:
		p.renderClaims(b.Claims)
	case b.Matrix != nil:
		p.renderMatrix(b.Matrix)
	case b.Timeline != nil:
		p.renderTimeline(b.Timeline)
	case b.Scenario != nil:
		p.renderScenario(b.Scenario)
	case b.Clip != nil:
		c := b.Clip
		fmt.Fprintf(&p.builder, "%s %s (clip %s-%s)", c.Caption, p.marker(c.Source, c.ID), formatClock(c.StartMs), formatClock(c.EndMs))
	case b.Figure != nil:
		f := b.Figure
		fmt.Fprintf(&p.builder, "Figure: %s (image: %s) %s", f.Caption, f.Alt, p.marker(f.Ref, f.ID))
	case b.Changed != nil:
		p.renderChanged(b.Changed)
	case b.Frame != nil:
		p.builder.WriteString(b.Frame.Text)
	case b.Transclusion != nil:
		t := b.Transclusion
		if t.Caption != "" {
			fmt.Fprintf(&p.builder, "\"%s\" — %s %s", t.Quote, t.Caption, p.marker(t.Ref, t.ID))
		} else {
			fmt.Fprintf(&p.builder, "\"%s\" %s", t.Quote, p.marker(t.Ref, t.ID))
		}
	case b.Chart != nil:
		p.renderChart(b.Chart)
	case b.Graph != nil:
		p.renderGraph(b.Graph)
	case b.Scene != nil:
		p.renderScene(b.Scene)
	}
}

func (p *projector) renderPara(para *Para) {
	for _, s := range para.Spans {
		switch s.Kind {
		case SpanText, SpanStrong, SpanEmph, SpanEntity:
			p.builder.WriteString(s.Text)
		case SpanQuote:
			p.builder.WriteString(`"` + s.Text + `"`)
			p.writeAdjacentMarker(*s.Ref, para.ID)
		case SpanQty:
			p.builder.WriteString(formatQty(*s.Value, s.Unit))
			p.writeAdjacentMarker(*s.Ref, para.ID)
		case SpanRef:
			p.writeAdjacentMarker(*s.Ref, para.ID)
		}
	}
}

// writeAdjacentMarker is v1's rule: adjacent citations of one source read as one marker ("[1] [1]" was in 25% of stored texts), each anchor still recorded.
func (p *projector) writeAdjacentMarker(r Ref, nodeID string) {
	marker := fmt.Sprintf("[%d]", p.numberFor(r.SourceEntityID))
	written := p.marker(r, nodeID)
	if strings.HasSuffix(strings.TrimRight(p.builder.String(), " "), marker) {
		return
	}
	p.builder.WriteString(written)
}

func (p *projector) renderClaims(c *Claims) {
	for i, r := range c.Rows {
		fmt.Fprintf(&p.builder, "%d. %s %s (%s, as of %s)", i+1, r.Claim, p.markers(r.Refs, r.ID), r.Verdict, r.AsOf)
		if i < len(c.Rows)-1 {
			p.builder.WriteByte('\n')
		}
	}
}

func (p *projector) renderMatrix(m *Matrix) {
	if m.Caption != "" {
		p.builder.WriteString(m.Caption)
		p.builder.WriteByte('\n')
	}
	labels, rules := make([]string, len(m.Columns)), make([]string, len(m.Columns))
	for i, c := range m.Columns {
		labels[i] = c.Label
		rules[i] = "---"
		if c.Numeric {
			rules[i] = "---:"
		}
	}
	p.builder.WriteString("| " + strings.Join(labels, " | ") + " |\n")
	p.builder.WriteString("| " + strings.Join(rules, " | ") + " |")
	for _, row := range m.Rows {
		cells := make([]string, len(row.Cells))
		for j, cell := range row.Cells {
			text := cell.Value
			if cell.Unit != "" {
				text += unitSeparator(cell.Unit) + cell.Unit
			}
			if cell.Ref != nil {
				text += " " + p.marker(*cell.Ref, m.ID)
			}
			if cell.AsOf != "" {
				text += " (as of " + cell.AsOf + ")"
			}
			cells[j] = text
		}
		p.builder.WriteString("\n| " + strings.Join(cells, " | ") + " |")
	}
}

func (p *projector) renderTimeline(t *Timeline) {
	for i, e := range t.Events {
		label := ""
		switch e.Status {
		case StatusConfirmed:
			label = " (confirmed)"
		case StatusForecast:
			label = " (forecast, resolves by " + e.ResolvesBy + ")"
		}
		fmt.Fprintf(&p.builder, "- %s%s: %s %s", e.At, label, e.Text, p.markers(e.Refs, e.ID))
		if i < len(t.Events)-1 {
			p.builder.WriteByte('\n')
		}
	}
}

// renderScenario writes the outputs at the defaults and at each param's min and max (computed by the host with the evaluator the phone's twin is held to),
// then the params with their sources: a number the sources do not carry says it is an assumption.
func (p *projector) renderScenario(s *Scenario) {
	fmt.Fprintf(&p.builder, "Scenario: %s (as of %s)", s.Caption, s.AsOf)
	rows, err := s.Sweep()
	if err != nil {
		p.builder.WriteString("\n(the outputs cannot be computed)")
		return
	}
	for i, o := range s.Outputs {
		var parts []string
		for j, row := range rows {
			if j == 0 {
				parts = append(parts, FormatNumber(row.Outputs[i])+" at the defaults")
			} else {
				parts = append(parts, FormatNumber(row.Outputs[i])+" at "+row.Label)
			}
		}
		fmt.Fprintf(&p.builder, "\n- %s (%s): %s", o.Name, o.Unit, strings.Join(parts, "; "))
	}
	var params []string
	for _, prm := range s.Params {
		text := fmt.Sprintf("%s (%s) runs %s to %s, default %s", prm.Name, prm.Unit, FormatNumber(*prm.Min), FormatNumber(*prm.Max), FormatNumber(*prm.Default))
		if prm.Ref != nil {
			text += " " + p.marker(*prm.Ref, s.ID)
		} else {
			text += " (an assumption)"
		}
		params = append(params, text)
	}
	p.builder.WriteString("\n- " + strings.Join(params, "; "))
}

func (p *projector) renderChanged(c *Changed) {
	var parts []string
	for _, g := range []struct {
		name string
		ids  []string
	}{{"added", c.Added}, {"retired", c.Retired}, {"reworded", c.Reworded}} {
		if len(g.ids) > 0 {
			parts = append(parts, fmt.Sprintf("%s %d (%s)", g.name, len(g.ids), strings.Join(g.ids, ", ")))
		}
	}
	if len(parts) == 0 {
		fmt.Fprintf(&p.builder, "Changed since %s: nothing.", c.Since)
		return
	}
	fmt.Fprintf(&p.builder, "Changed since %s: %s.", c.Since, strings.Join(parts, "; "))
}

// unitSeparator is a space before a unit that starts with a letter or digit ("12 kg") and none before a symbol ("5%").
func unitSeparator(unit string) string {
	for _, r := range unit {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return " "
		}
		return ""
	}
	return ""
}

func formatQty(v float64, unit string) string {
	return FormatNumber(v) + unitSeparator(unit) + unit
}

// formatClock is m:ss, or h:mm:ss from an hour on.
func formatClock(ms int64) string {
	total := ms / 1000
	h, m, s := total/3600, (total/60)%60, total%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", total/60, s)
}
