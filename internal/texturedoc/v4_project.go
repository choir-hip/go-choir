package texturedoc

import (
	"fmt"
	"strings"
)

// PublicViewV4 returns a v4 document filtered for public readers (D1).
// It keeps all v2 D1 claims filtering and additionally removes scene cues
// targeting hidden/removed blocks or exclusively hidden claim rows, clears
// graph node target_block_id pointers to removed blocks, and drops any scene
// left with zero visible cues.
func PublicViewV4(doc DocV4) DocV4 {
	return PublicViewV2(doc)
}

// ProjectV4 validates a choir.texture_doc.v4 document and projects it to text.
func ProjectV4(doc DocV4, entities []SourceEntity, opts ProjectOptions, unusedSourceEntityIDs ...string) (Projection, error) {
	if err := ValidateV4(doc, entities, unusedSourceEntityIDs...); err != nil {
		return Projection{}, err
	}
	if opts.Audience == AudiencePublic {
		doc = PublicViewV4(doc)
	}
	return projectV2(doc, entities), nil
}

// ProjectTyped validates and projects either a choir.texture_doc.v2 or choir.texture_doc.v4 document.
func ProjectTyped(doc DocV2, entities []SourceEntity, opts ProjectOptions, unusedSourceEntityIDs ...string) (Projection, error) {
	if err := ValidateTyped(doc, entities, unusedSourceEntityIDs...); err != nil {
		return Projection{}, err
	}
	if opts.Audience == AudiencePublic {
		doc = PublicViewV2(doc)
	}
	return projectV2(doc, entities), nil
}

func (p *projector) renderChart(c *Chart) {
	fmt.Fprintf(&p.builder, "Chart (%s): %s", c.Kind, c.Caption)
	var axes []string
	if c.XLabel != "" {
		axes = append(axes, "x="+c.XLabel)
	}
	if c.YLabel != "" {
		yDesc := "y=" + c.YLabel
		if c.YUnit != "" {
			yDesc += " (" + c.YUnit + ")"
		}
		axes = append(axes, yDesc)
	} else if c.YUnit != "" {
		axes = append(axes, "unit="+c.YUnit)
	}
	if len(axes) > 0 {
		fmt.Fprintf(&p.builder, " [%s]", strings.Join(axes, ", "))
	}
	emittedRef := false
	unit := c.YUnit
	for _, s := range c.Series {
		if len(s.Points) == 0 {
			continue
		}
		first := s.Points[0]
		last := s.Points[len(s.Points)-1]
		minV := *first.Y
		maxV := *first.Y
		var innerRefs []Ref
		if s.Ref != nil {
			innerRefs = append(innerRefs, *s.Ref)
		}
		for _, pt := range s.Points {
			if *pt.Y < minV {
				minV = *pt.Y
			}
			if *pt.Y > maxV {
				maxV = *pt.Y
			}
			if pt.Ref != nil {
				innerRefs = append(innerRefs, *pt.Ref)
			}
		}
		line := fmt.Sprintf("\n- %s: first=%s:%s, min=%s, max=%s, last=%s:%s",
			s.Label,
			first.X, formatChartVal(*first.Y, unit),
			formatChartVal(minV, unit),
			formatChartVal(maxV, unit),
			last.X, formatChartVal(*last.Y, unit))
		p.builder.WriteString(line)
		if len(innerRefs) > 0 {
			p.builder.WriteByte(' ')
			p.builder.WriteString(p.markers(innerRefs, c.ID))
			emittedRef = true
		}
	}
	for _, a := range c.Annotations {
		fmt.Fprintf(&p.builder, "\n- Note at %s: %s", a.X, a.Label)
		if a.Ref != nil {
			p.builder.WriteByte(' ')
			p.builder.WriteString(p.markers([]Ref{*a.Ref}, c.ID))
			emittedRef = true
		}
	}
	if !emittedRef && len(c.DerivedFrom) > 0 {
		p.builder.WriteByte(' ')
		p.builder.WriteString(p.markers(c.DerivedFrom, c.ID))
	}
}

func formatChartVal(v float64, unit string) string {
	if unit == "" {
		return FormatNumber(v)
	}
	return FormatNumber(v) + unitSeparator(unit) + unit
}

func (p *projector) renderGraph(g *Graph) {
	fmt.Fprintf(&p.builder, "Graph (%s): %s", g.Layout, g.Caption)
	labels := make(map[string]string, len(g.Nodes))
	emittedRef := false
	for _, n := range g.Nodes {
		labels[n.ID] = n.Label
		fmt.Fprintf(&p.builder, "\n- %s (%s)", n.Label, n.Status)
		if n.Detail != "" {
			fmt.Fprintf(&p.builder, ": %s", n.Detail)
		}
		if n.Ref != nil {
			p.builder.WriteByte(' ')
			p.builder.WriteString(p.markers([]Ref{*n.Ref}, g.ID))
			emittedRef = true
		}
	}
	for _, e := range g.Edges {
		fromLabel := labels[e.From]
		toLabel := labels[e.To]
		fmt.Fprintf(&p.builder, "\n- %s %s %s", fromLabel, e.Kind, toLabel)
		if e.Label != "" {
			fmt.Fprintf(&p.builder, " (%s)", e.Label)
		}
	}
	if !emittedRef && len(g.DerivedFrom) > 0 {
		p.builder.WriteByte(' ')
		p.builder.WriteString(p.markers(g.DerivedFrom, g.ID))
	}
}

func (p *projector) renderScene(s *Scene) {
	durSec := float64(s.DurationFrames) / float64(s.FPS)
	fmt.Fprintf(&p.builder, "Scene: %s (%ss at %d fps)", s.Caption, FormatNumber(durSec), s.FPS)
	emittedRef := false
	for _, c := range s.Cues {
		startSec := float64(c.StartFrame) / float64(s.FPS)
		endSec := float64(c.EndFrame) / float64(s.FPS)
		fmt.Fprintf(&p.builder, "\n- [%ss-%ss] %s", FormatNumber(startSec), FormatNumber(endSec), c.SpokenText)
		if len(c.Refs) > 0 {
			p.builder.WriteByte(' ')
			p.builder.WriteString(p.markers(c.Refs, s.ID))
			emittedRef = true
		}
	}
	if !emittedRef && len(s.DerivedFrom) > 0 {
		p.builder.WriteByte(' ')
		p.builder.WriteString(p.markers(s.DerivedFrom, s.ID))
	}
}
