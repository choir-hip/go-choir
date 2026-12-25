package texturedoc

import "fmt"

// choir.texture_doc.v4 (owner ruling of 2026-12-25; docs/design/texture-doc-v4-visualizations-2026-12-25.md).
//
// v4 keeps the full v1 prose subset and all ten 3.0.0 typed editorial blocks
// and adds three declarative visualization block kinds: chart, graph, and scene.
// Lock 4.0.0 records the combined vocabulary; historical locks 2.0.0, 2.1.0,
// and 3.0.0 remain immutable.

// SchemaV4 is the schema id of a v4 document.
const SchemaV4 = "choir.texture_doc.v4"

// V4Version is the locked vocabulary version for v4 (shared lock sequence with v2).
const V4Version = V2Version

// IsTypedSchema reports whether schema is a typed Texture document schema (v2 or v4).
func IsTypedSchema(schema string) bool {
	return schema == SchemaV2 || schema == SchemaV4
}

// Type aliases so v4 callers can speak in v4 names while sharing one representation.
type (
	DocV4   = DocV2
	RootV4  = RootV2
	BlockV4 = BlockV2
)

// V4OnlyBlockKinds are the block kinds introduced by choir.texture_doc.v4.
// Documents with schema choir.texture_doc.v2 continue to refuse these kinds.
var V4OnlyBlockKinds = []string{BlockChart, BlockGraph, BlockScene}

// Closed enums for v4 visualization blocks. The validator and the lock read these lists.
var (
	V4ChartKinds     = []string{"line", "bar", "area", "scatter"}
	V4ChartXModes    = []string{"category", "date", "number"}
	V4Tones          = []string{"primary", "secondary", "ok", "warn", "bad", "neutral"}
	V4GraphLayouts   = []string{"dag", "hierarchy", "radial", "flow"}
	V4GraphStatuses  = []string{"ok", "warn", "bad", "pending", "neutral"}
	V4GraphEdgeKinds = []string{"flows", "depends", "cites", "owns", "measures"}
)

// Quotas for v4 visualization blocks.
const (
	MaxCharts = 4
	MaxGraphs = 4
	MaxScenes = 2

	MaxChartSeries      = 8
	MaxChartPoints      = 120
	MaxChartAnnotations = 12

	MaxGraphNodes = 64
	MaxGraphEdges = 128

	MaxSceneFPS            = 60
	MaxSceneDurationFrames = 18000
	MaxSceneCues           = 64
	MaxSceneFocusIDs       = 16
	MaxSceneSpokenRunes    = 400
	MaxSceneParamOverrides = 8

	MaxV4CaptionRunes    = 240
	MaxV4LabelRunes      = 80
	MaxV4UnitRunes       = 32
	MaxV4AnnotationRunes = 120
	MaxV4GroupRunes      = 40
	MaxV4DetailRunes     = 240
	MaxV4EdgeLabelRunes  = 60
)

// Chart visualizes time-series, categorical, or numeric distributions backed by cited sources.
type Chart struct {
	Type        string            `json:"type"`
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	XMode       string            `json:"x_mode"`
	Caption     string            `json:"caption"`
	XLabel      string            `json:"x_label,omitempty"`
	YLabel      string            `json:"y_label,omitempty"`
	YUnit       string            `json:"y_unit,omitempty"`
	Series      []ChartSeries     `json:"series"`
	Annotations []ChartAnnotation `json:"annotations,omitempty"`
	DerivedFrom []Ref             `json:"derived_from"`
}

// ChartSeries is one named data series inside a Chart.
type ChartSeries struct {
	ID     string       `json:"id"`
	Label  string       `json:"label"`
	Tone   string       `json:"tone"`
	Points []ChartPoint `json:"points"`
	Ref    *Ref         `json:"ref,omitempty"`
}

// ChartPoint is one finite datum inside a ChartSeries.
type ChartPoint struct {
	X     string   `json:"x"`
	Y     *float64 `json:"y"`
	Label string   `json:"label,omitempty"`
	Ref   *Ref     `json:"ref,omitempty"`
}

// ChartAnnotation marks an x-position on a Chart with plain text.
type ChartAnnotation struct {
	ID    string `json:"id"`
	X     string `json:"x"`
	Label string `json:"label"`
	Tone  string `json:"tone"`
	Ref   *Ref   `json:"ref,omitempty"`
}

// Graph visualizes directed, hierarchical, radial, or flow relationships.
type Graph struct {
	Type        string      `json:"type"`
	ID          string      `json:"id"`
	Layout      string      `json:"layout"`
	Caption     string      `json:"caption"`
	Nodes       []GraphNode `json:"nodes"`
	Edges       []GraphEdge `json:"edges"`
	DerivedFrom []Ref       `json:"derived_from"`
}

// GraphNode is one node in a Graph.
type GraphNode struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Group         string `json:"group,omitempty"`
	Status        string `json:"status"`
	Detail        string `json:"detail,omitempty"`
	Ref           *Ref   `json:"ref,omitempty"`
	TargetBlockID string `json:"target_block_id,omitempty"`
}

// GraphEdge connects two declared nodes inside the same Graph.
type GraphEdge struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Label  string   `json:"label,omitempty"`
	Kind   string   `json:"kind"`
	Weight *float64 `json:"weight,omitempty"`
}

// Scene coordinates interactive stepping, narration cues, and frame-addressed inspection across blocks.
type Scene struct {
	Type           string     `json:"type"`
	ID             string     `json:"id"`
	Caption        string     `json:"caption"`
	FPS            int        `json:"fps"`
	DurationFrames int        `json:"duration_frames"`
	Cues           []SceneCue `json:"cues"`
	DerivedFrom    []Ref      `json:"derived_from"`
}

// SceneParamOverride sets one named scenario parameter value while a cue is active.
type SceneParamOverride struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
}

// SceneCue describes one frame span inside a Scene.
type SceneCue struct {
	ID             string               `json:"id"`
	StartFrame     int                  `json:"start_frame"`
	EndFrame       int                  `json:"end_frame"`
	TargetBlockID  string               `json:"target_block_id"`
	FocusIDs       []string             `json:"focus_ids,omitempty"`
	ParamOverrides []SceneParamOverride `json:"param_overrides,omitempty"`
	SpokenText     string               `json:"spoken_text"`
	Refs           []Ref                `json:"refs,omitempty"`
}

// ParseV4 reads a choir.texture_doc.v4 document strictly.
func ParseV4(raw []byte) (DocV4, error) {
	doc, err := ParseV2(raw)
	if err != nil {
		return DocV4{}, err
	}
	if doc.Schema != SchemaV4 {
		return DocV4{}, fmt.Errorf("schema %q is not %q", doc.Schema, SchemaV4)
	}
	return doc, nil
}

// ParseTyped reads either a choir.texture_doc.v2 or choir.texture_doc.v4 document strictly.
func ParseTyped(raw []byte) (DocV2, error) {
	doc, err := ParseV2(raw)
	if err != nil {
		return DocV2{}, err
	}
	if !IsTypedSchema(doc.Schema) {
		return DocV2{}, fmt.Errorf("schema %q is not %q or %q", doc.Schema, SchemaV2, SchemaV4)
	}
	return doc, nil
}

// CheckV4Wire serializes a v4 document and verifies ParseV4 accepts it.
func CheckV4Wire(doc DocV4) error {
	if doc.Schema != SchemaV4 {
		return fmt.Errorf("schema %q is not %q", doc.Schema, SchemaV4)
	}
	return CheckV2Wire(doc)
}

// CheckTypedWire serializes a v2 or v4 document and verifies ParseTyped accepts it.
func CheckTypedWire(doc DocV2) error {
	if !IsTypedSchema(doc.Schema) {
		return fmt.Errorf("schema %q is not %q or %q", doc.Schema, SchemaV2, SchemaV4)
	}
	return CheckV2Wire(doc)
}
