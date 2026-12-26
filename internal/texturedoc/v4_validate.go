package texturedoc

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ValidateV4 checks a choir.texture_doc.v4 document strictly.
func ValidateV4(doc DocV4, entities []SourceEntity, unusedSourceEntityIDs ...string) error {
	return ValidateV4With(doc, entities, V2Options{}, unusedSourceEntityIDs...)
}

// ValidateV4With is ValidateV4 with options.
func ValidateV4With(doc DocV4, entities []SourceEntity, opts V2Options, unusedSourceEntityIDs ...string) error {
	return validateDocTyped(doc, entities, opts, true, unusedSourceEntityIDs...)
}

// ValidateTyped validates either a choir.texture_doc.v2 or choir.texture_doc.v4 document.
func ValidateTyped(doc DocV2, entities []SourceEntity, unusedSourceEntityIDs ...string) error {
	return ValidateTypedWith(doc, entities, V2Options{}, unusedSourceEntityIDs...)
}

// ValidateTypedWith is ValidateTyped with options.
func ValidateTypedWith(doc DocV2, entities []SourceEntity, opts V2Options, unusedSourceEntityIDs ...string) error {
	if doc.Schema == SchemaV4 {
		return validateDocTyped(doc, entities, opts, true, unusedSourceEntityIDs...)
	}
	return validateDocTyped(doc, entities, opts, false, unusedSourceEntityIDs...)
}

func validateDocTyped(doc DocV2, entities []SourceEntity, opts V2Options, allowV4 bool, unusedSourceEntityIDs ...string) error {
	v, err := newValidator(entities)
	if err != nil {
		return err
	}
	for i, entity := range entities {
		if entity.SourceEntityID != strings.TrimSpace(entity.SourceEntityID) {
			return fmt.Errorf("source_entities[%d]: source_entity_id %q must not have leading or trailing whitespace", i, entity.SourceEntityID)
		}
	}
	for _, id := range unusedSourceEntityIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, exists := v.entities[id]; !exists {
			return fmt.Errorf("unused source_entity_id %q is not present in source_entities", id)
		}
		v.unused[id] = true
	}
	d := &docV2{Validator: v, opts: opts, ids: map[string]string{}, claims: map[string]string{}}
	return d.validate(doc, allowV4)
}

func (d *docV2) chart(c *Chart, path string) error {
	if err := d.claimID(path, c.ID); err != nil {
		return err
	}
	if !containsString(V4ChartKinds, c.Kind) {
		return fmt.Errorf("%s.kind %q is not one of %s", path, c.Kind, strings.Join(V4ChartKinds, ", "))
	}
	if !containsString(V4ChartXModes, c.XMode) {
		return fmt.Errorf("%s.x_mode %q is not one of %s", path, c.XMode, strings.Join(V4ChartXModes, ", "))
	}
	if err := checkPlain(path+".caption", c.Caption, MaxV4CaptionRunes, false); err != nil {
		return err
	}
	if c.XLabel != "" {
		if err := checkPlain(path+".x_label", c.XLabel, MaxV4LabelRunes, false); err != nil {
			return err
		}
	}
	if c.YLabel != "" {
		if err := checkPlain(path+".y_label", c.YLabel, MaxV4LabelRunes, false); err != nil {
			return err
		}
	}
	if c.YUnit != "" {
		if err := checkPlain(path+".y_unit", c.YUnit, MaxV4UnitRunes, false); err != nil {
			return err
		}
	}
	if len(c.Series) == 0 || len(c.Series) > MaxChartSeries {
		return fmt.Errorf("%s.series has %d entries, from 1 to %d", path, len(c.Series), MaxChartSeries)
	}
	if len(c.Annotations) > MaxChartAnnotations {
		return fmt.Errorf("%s.annotations has %d entries, at most %d", path, len(c.Annotations), MaxChartAnnotations)
	}
	refs := d.newBlockRefs()
	subIDs := map[string]string{}
	for i := range c.Series {
		s := &c.Series[i]
		sp := fmt.Sprintf("%s.series[%d]", path, i)
		if err := checkID(sp, s.ID); err != nil {
			return err
		}
		if prev, dup := subIDs[s.ID]; dup {
			return fmt.Errorf("%s: id %q is already used by %s", sp, s.ID, prev)
		}
		subIDs[s.ID] = sp
		if err := checkPlain(sp+".label", s.Label, MaxV4LabelRunes, false); err != nil {
			return err
		}
		if !containsString(V4Tones, s.Tone) {
			return fmt.Errorf("%s.tone %q is not one of %s", sp, s.Tone, strings.Join(V4Tones, ", "))
		}
		if len(s.Points) == 0 || len(s.Points) > MaxChartPoints {
			return fmt.Errorf("%s.points has %d entries, from 1 to %d", sp, len(s.Points), MaxChartPoints)
		}
		if s.Ref != nil {
			if err := refs.use(*s.Ref, sp+".ref"); err != nil {
				return err
			}
		}
		for j := range s.Points {
			pt := &s.Points[j]
			pp := fmt.Sprintf("%s.points[%d]", sp, j)
			if err := validateChartX(pp+".x", c.XMode, pt.X); err != nil {
				return err
			}
			if pt.Y == nil || !finite(*pt.Y) || math.Abs(*pt.Y) > MaxExprMagnitude {
				return fmt.Errorf("%s.y must be a finite number within +/-%g", pp, MaxExprMagnitude)
			}
			if pt.Label != "" {
				if err := checkPlain(pp+".label", pt.Label, MaxV4LabelRunes, false); err != nil {
					return err
				}
			}
			if pt.Ref != nil {
				if err := refs.use(*pt.Ref, pp+".ref"); err != nil {
					return err
				}
			}
		}
	}
	for i := range c.Annotations {
		a := &c.Annotations[i]
		ap := fmt.Sprintf("%s.annotations[%d]", path, i)
		if err := checkID(ap, a.ID); err != nil {
			return err
		}
		if prev, dup := subIDs[a.ID]; dup {
			return fmt.Errorf("%s: id %q is already used by %s", ap, a.ID, prev)
		}
		subIDs[a.ID] = ap
		if err := validateChartX(ap+".x", c.XMode, a.X); err != nil {
			return err
		}
		if err := checkPlain(ap+".label", a.Label, MaxV4AnnotationRunes, false); err != nil {
			return err
		}
		if !containsString(V4Tones, a.Tone) {
			return fmt.Errorf("%s.tone %q is not one of %s", ap, a.Tone, strings.Join(V4Tones, ", "))
		}
		if a.Ref != nil {
			if err := refs.use(*a.Ref, ap+".ref"); err != nil {
				return err
			}
		}
	}
	return refs.derived(c.DerivedFrom, true, path)
}

func validateChartX(path, mode, x string) error {
	switch mode {
	case "category":
		return checkPlain(path, x, MaxV4LabelRunes, false)
	case "date":
		if strings.Contains(x, "/") {
			return fmt.Errorf("%s %q must be a single date (YYYY-MM-DD) or UTC instant (YYYY-MM-DDTHH:MMZ)", path, x)
		}
		if _, err := parseAt(x); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return nil
	case "number":
		if !numberPattern.MatchString(x) {
			return fmt.Errorf("%s %q is not a finite decimal number", path, x)
		}
		v, err := strconv.ParseFloat(x, 64)
		if err != nil || !finite(v) || math.Abs(v) > MaxExprMagnitude {
			return fmt.Errorf("%s %q is out of range (overflow past %g)", path, x, MaxExprMagnitude)
		}
		return nil
	default:
		return fmt.Errorf("%s: unknown x_mode %q", path, mode)
	}
}

func (d *docV2) graph(g *Graph, path string) error {
	if err := d.claimID(path, g.ID); err != nil {
		return err
	}
	if !containsString(V4GraphLayouts, g.Layout) {
		return fmt.Errorf("%s.layout %q is not one of %s", path, g.Layout, strings.Join(V4GraphLayouts, ", "))
	}
	if err := checkPlain(path+".caption", g.Caption, MaxV4CaptionRunes, false); err != nil {
		return err
	}
	if len(g.Nodes) == 0 || len(g.Nodes) > MaxGraphNodes {
		return fmt.Errorf("%s.nodes has %d entries, from 1 to %d", path, len(g.Nodes), MaxGraphNodes)
	}
	if len(g.Edges) > MaxGraphEdges {
		return fmt.Errorf("%s.edges has %d entries, at most %d", path, len(g.Edges), MaxGraphEdges)
	}
	refs := d.newBlockRefs()
	nodeIDs := map[string]bool{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		np := fmt.Sprintf("%s.nodes[%d]", path, i)
		if err := checkID(np, n.ID); err != nil {
			return err
		}
		if nodeIDs[n.ID] {
			return fmt.Errorf("%s: duplicate node id %q", np, n.ID)
		}
		nodeIDs[n.ID] = true
		if err := checkPlain(np+".label", n.Label, MaxV4LabelRunes, false); err != nil {
			return err
		}
		if n.Group != "" {
			if err := checkPlain(np+".group", n.Group, MaxV4GroupRunes, false); err != nil {
				return err
			}
		}
		if !containsString(V4GraphStatuses, n.Status) {
			return fmt.Errorf("%s.status %q is not one of %s", np, n.Status, strings.Join(V4GraphStatuses, ", "))
		}
		if n.Detail != "" {
			if err := checkPlain(np+".detail", n.Detail, MaxV4DetailRunes, false); err != nil {
				return err
			}
		}
		if n.Ref != nil {
			if err := refs.use(*n.Ref, np+".ref"); err != nil {
				return err
			}
		}
		if n.TargetBlockID != "" {
			if err := checkID(np+".target_block_id", n.TargetBlockID); err != nil {
				return err
			}
		}
	}
	adj := map[string][]string{}
	for i := range g.Edges {
		e := &g.Edges[i]
		ep := fmt.Sprintf("%s.edges[%d]", path, i)
		if !nodeIDs[e.From] {
			return fmt.Errorf("%s.from %q does not match any node in %s", ep, e.From, g.ID)
		}
		if !nodeIDs[e.To] {
			return fmt.Errorf("%s.to %q does not match any node in %s", ep, e.To, g.ID)
		}
		if !containsString(V4GraphEdgeKinds, e.Kind) {
			return fmt.Errorf("%s.kind %q is not one of %s", ep, e.Kind, strings.Join(V4GraphEdgeKinds, ", "))
		}
		if e.Label != "" {
			if err := checkPlain(ep+".label", e.Label, MaxV4EdgeLabelRunes, false); err != nil {
				return err
			}
		}
		if e.Weight != nil && (!finite(*e.Weight) || *e.Weight < 0 || *e.Weight > MaxExprMagnitude) {
			return fmt.Errorf("%s.weight must be finite and within [0, %g]", ep, MaxExprMagnitude)
		}
		adj[e.From] = append(adj[e.From], e.To)
	}
	if g.Layout == "dag" {
		if cycleNode := findDAGCycle(g.Nodes, adj); cycleNode != "" {
			return fmt.Errorf("%s: dag layout rejects directed cycle involving node %q", path, cycleNode)
		}
	}
	return refs.derived(g.DerivedFrom, true, path)
}

func findDAGCycle(nodes []GraphNode, adj map[string][]string) string {
	color := make(map[string]uint8, len(nodes)) // 0=unvisited, 1=visiting, 2=done
	var visit func(id string) string
	visit = func(id string) string {
		color[id] = 1
		for _, next := range adj[id] {
			switch color[next] {
			case 1:
				return next
			case 0:
				if hit := visit(next); hit != "" {
					return hit
				}
			}
		}
		color[id] = 2
		return ""
	}
	for _, n := range nodes {
		if color[n.ID] == 0 {
			if hit := visit(n.ID); hit != "" {
				return hit
			}
		}
	}
	return ""
}

func (d *docV2) scene(s *Scene, path string) error {
	if err := d.claimID(path, s.ID); err != nil {
		return err
	}
	if err := checkPlain(path+".caption", s.Caption, MaxV4CaptionRunes, false); err != nil {
		return err
	}
	if s.FPS < 1 || s.FPS > MaxSceneFPS {
		return fmt.Errorf("%s.fps %d must be between 1 and %d", path, s.FPS, MaxSceneFPS)
	}
	if s.DurationFrames < 1 || s.DurationFrames > MaxSceneDurationFrames {
		return fmt.Errorf("%s.duration_frames %d must be between 1 and %d", path, s.DurationFrames, MaxSceneDurationFrames)
	}
	if len(s.Cues) == 0 || len(s.Cues) > MaxSceneCues {
		return fmt.Errorf("%s.cues has %d entries, from 1 to %d", path, len(s.Cues), MaxSceneCues)
	}
	refs := d.newBlockRefs()
	cueIDs := map[string]bool{}
	for i := range s.Cues {
		c := &s.Cues[i]
		cp := fmt.Sprintf("%s.cues[%d]", path, i)
		if err := checkID(cp, c.ID); err != nil {
			return err
		}
		if cueIDs[c.ID] {
			return fmt.Errorf("%s: duplicate cue id %q", cp, c.ID)
		}
		cueIDs[c.ID] = true
		if c.StartFrame < 0 || c.EndFrame > s.DurationFrames || c.StartFrame >= c.EndFrame {
			return fmt.Errorf("%s: frame span [%d, %d) must satisfy 0 <= start_frame < end_frame <= %d", cp, c.StartFrame, c.EndFrame, s.DurationFrames)
		}
		if i > 0 && c.StartFrame < s.Cues[i-1].EndFrame {
			return fmt.Errorf("%s: start_frame %d overlaps or precedes previous cue end_frame %d", cp, c.StartFrame, s.Cues[i-1].EndFrame)
		}
		if err := checkID(cp+".target_block_id", c.TargetBlockID); err != nil {
			return err
		}
		if c.TargetBlockID == s.ID {
			return fmt.Errorf("%s.target_block_id %q must not reference its own scene", cp, c.TargetBlockID)
		}
		if len(c.FocusIDs) > MaxSceneFocusIDs {
			return fmt.Errorf("%s.focus_ids has %d entries, at most %d", cp, len(c.FocusIDs), MaxSceneFocusIDs)
		}
		seenFocus := map[string]bool{}
		for j, fid := range c.FocusIDs {
			if err := checkID(fmt.Sprintf("%s.focus_ids[%d]", cp, j), fid); err != nil {
				return err
			}
			if seenFocus[fid] {
				return fmt.Errorf("%s.focus_ids[%d]: duplicate focus id %q", cp, j, fid)
			}
			seenFocus[fid] = true
		}
		if len(c.ParamOverrides) > MaxSceneParamOverrides {
			return fmt.Errorf("%s.param_overrides has %d entries, at most %d", cp, len(c.ParamOverrides), MaxSceneParamOverrides)
		}
		seenParams := map[string]bool{}
		for j, ov := range c.ParamOverrides {
			op := fmt.Sprintf("%s.param_overrides[%d]", cp, j)
			if !namePattern.MatchString(ov.Name) {
				return fmt.Errorf("%s.name %q is not a valid param name", op, ov.Name)
			}
			if seenParams[ov.Name] {
				return fmt.Errorf("%s.name %q is listed twice", op, ov.Name)
			}
			seenParams[ov.Name] = true
			if ov.Value == nil || !finite(*ov.Value) || math.Abs(*ov.Value) > MaxExprMagnitude {
				return fmt.Errorf("%s.value must be a finite number within +/-%g", op, MaxExprMagnitude)
			}
		}
		if err := checkPlain(cp+".spoken_text", c.SpokenText, MaxSceneSpokenRunes, false); err != nil {
			return err
		}
		if len(c.Refs) > MaxDerivedFrom {
			return fmt.Errorf("%s.refs has %d entries, at most %d", cp, len(c.Refs), MaxDerivedFrom)
		}
		for j, ref := range c.Refs {
			if err := refs.use(ref, fmt.Sprintf("%s.refs[%d]", cp, j)); err != nil {
				return err
			}
		}
	}
	return refs.derived(s.DerivedFrom, true, path)
}

func validateV4CrossRefs(blocks []BlockV2) error {
	byID := make(map[string]BlockV2, len(blocks))
	for _, b := range blocks {
		if id := b.ID(); id != "" {
			byID[id] = b
		}
	}
	for i, b := range blocks {
		switch {
		case b.Graph != nil:
			for j, n := range b.Graph.Nodes {
				if n.TargetBlockID == "" {
					continue
				}
				if n.TargetBlockID == b.Graph.ID {
					return fmt.Errorf("doc.content[%d].graph.nodes[%d].target_block_id %q must not reference its own graph", i, j, n.TargetBlockID)
				}
				if _, ok := byID[n.TargetBlockID]; !ok {
					return fmt.Errorf("doc.content[%d].graph.nodes[%d].target_block_id %q does not match any block in this document", i, j, n.TargetBlockID)
				}
			}
		case b.Scene != nil:
			for j, c := range b.Scene.Cues {
				cp := fmt.Sprintf("doc.content[%d].scene.cues[%d]", i, j)
				target, ok := byID[c.TargetBlockID]
				if !ok {
					return fmt.Errorf("%s.target_block_id %q does not match any block in this document", cp, c.TargetBlockID)
				}
				if target.Changed != nil {
					return fmt.Errorf("%s.target_block_id %q must not target a changed block", cp, c.TargetBlockID)
				}
				subIDs := blockSubIDs(target)
				for k, fid := range c.FocusIDs {
					if !subIDs[fid] {
						return fmt.Errorf("%s.focus_ids[%d] %q does not exist in target block %q", cp, k, fid, c.TargetBlockID)
					}
				}
				if len(c.ParamOverrides) > 0 {
					if target.Scenario == nil {
						return fmt.Errorf("%s.param_overrides requires target block %q to be a scenario", cp, c.TargetBlockID)
					}
					params := make(map[string]ScenarioParam, len(target.Scenario.Params))
					for _, p := range target.Scenario.Params {
						params[p.Name] = p
					}
					for k, ov := range c.ParamOverrides {
						p, exists := params[ov.Name]
						if !exists {
							return fmt.Errorf("%s.param_overrides[%d]: param %q does not exist in scenario %q", cp, k, ov.Name, c.TargetBlockID)
						}
						if *ov.Value < *p.Min || *ov.Value > *p.Max {
							return fmt.Errorf("%s.param_overrides[%d]: param %q value %v is outside [%v, %v]", cp, k, ov.Name, *ov.Value, *p.Min, *p.Max)
						}
					}
				}
			}
		}
	}
	return nil
}

func blockSubIDs(b BlockV2) map[string]bool {
	out := map[string]bool{}
	switch {
	case b.Chart != nil:
		for _, s := range b.Chart.Series {
			out[s.ID] = true
		}
		for _, a := range b.Chart.Annotations {
			out[a.ID] = true
		}
	case b.Graph != nil:
		for _, n := range b.Graph.Nodes {
			out[n.ID] = true
		}
	case b.Claims != nil:
		for _, r := range b.Claims.Rows {
			out[r.ID] = true
		}
	case b.Timeline != nil:
		for _, e := range b.Timeline.Events {
			out[e.ID] = true
		}
	case b.Scenario != nil:
		for _, p := range b.Scenario.Params {
			out[p.Name] = true
		}
		for _, o := range b.Scenario.Outputs {
			out[o.Name] = true
		}
	}
	return out
}
