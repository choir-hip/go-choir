package texturedoc

// choir.texture_doc.v2 (K19 T3; docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md sections 2.3 to 2.5 and 2.8).
//
// A v2/v4 revision is an ordered list of blocks: the v1 prose subset (a v1 story that validates here projects to the same `content`; v2_validate.go says what it refuses), and
// thirteen typed editorial and visualization blocks (v2 holds ten; choir.texture_doc.v4 adds chart, graph and scene). A block is data. It has an id, typed fields, plain-text strings with length bounds and its sources as refs. There is no field
// for colour, size, font, class, style, markup or a URL; the decoder refuses an unknown key (and a key spelled in another case), so the model cannot ask for
// a look. Exact's themes own the look.
//
// No production producer writes v2 in this station: this package holds the types, the validator (v2_validate.go), the text projection (v2_project.go), the
// scenario evaluator (v2_expr.go) and the vocabulary the lock is built from (v2_spec.go; the lock itself is internal/texturedoc/v2lock and lock/).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// SchemaV2 is the schema id of a v2 document.
const SchemaV2 = "choir.texture_doc.v2"

// V2Version is the locked vocabulary version, MAJOR.MINOR.PATCH. It names the lock the current source must equal: lock/<V2Version>.json. It moves when the
// extracted surface moves, by at least the bump the change classifies as (a closed enum gaining a value is major, as in internal/deskprotocol).
const V2Version = "4.1.0"

// The block kinds a v2/v4 document adds to the v1 prose subset.
const (
	BlockPara         = "para"
	BlockClaims       = "claims"
	BlockMatrix       = "matrix"
	BlockTimeline     = "timeline"
	BlockScenario     = "scenario"
	BlockClip         = "clip"
	BlockFigure       = "figure"
	BlockChanged      = "changed"
	BlockFrame        = "frame"
	BlockTransclusion = "transclusion"
	BlockChart        = "chart"
	BlockGraph        = "graph"
	BlockScene        = "scene"
)

// V2BlockKinds is the closed set of typed editorial and visualization blocks. The validator and the lock read this one list.
var V2BlockKinds = []string{BlockPara, BlockClaims, BlockMatrix, BlockTimeline, BlockScenario, BlockClip, BlockFigure, BlockChanged, BlockFrame, BlockTransclusion, BlockChart, BlockGraph, BlockScene}

// V2ProseKinds is the v1 vocabulary a v2 document keeps, byte for byte: the top-level block types v1's validateBlock accepts.
var V2ProseKinds = []string{"paragraph", "heading", "bullet_list", "ordered_list", "list_item", "blockquote", "code_block", "horizontal_rule", "embed"}

// Span kinds of a para.
const (
	SpanText   = "text"
	SpanStrong = "strong"
	SpanEmph   = "emph"
	SpanQuote  = "quote"
	SpanQty    = "qty"
	SpanEntity = "entity"
	SpanRef    = "ref"
)

// V2SpanKinds is the closed set of spans.
var V2SpanKinds = []string{SpanText, SpanStrong, SpanEmph, SpanQuote, SpanQty, SpanEntity, SpanRef}

// Verdicts of a claims row (the values of choir.support_verdict a ledger shows).
const (
	VerdictSupported   = "supported"
	VerdictPartial     = "partial"
	VerdictContested   = "contested"
	VerdictUnsupported = "unsupported"
)

// V2Verdicts is the closed set of verdicts. D1 default: a public reader sees only the `supported` rows; the verdict is stored, the view hides (PublicViewV2).
var V2Verdicts = []string{VerdictSupported, VerdictPartial, VerdictContested, VerdictUnsupported}

// Status of a timeline event.
const (
	StatusReported  = "reported"
	StatusConfirmed = "confirmed"
	StatusForecast  = "forecast"
)

// V2EventStatuses is the closed set of timeline statuses.
var V2EventStatuses = []string{StatusReported, StatusConfirmed, StatusForecast}

// Expression ops of a scenario (design 2.4): number literals, param references, + - * /, min, max, clamp, abs, pow, if.
const (
	OpNum   = "num"
	OpParam = "param"
	OpAdd   = "add"
	OpSub   = "sub"
	OpMul   = "mul"
	OpDiv   = "div"
	OpMin   = "min"
	OpMax   = "max"
	OpClamp = "clamp"
	OpAbs   = "abs"
	OpPow   = "pow"
	OpIf    = "if"
)

// V2ExprOps is the closed expression grammar.
var V2ExprOps = []string{OpNum, OpParam, OpAdd, OpSub, OpMul, OpDiv, OpMin, OpMax, OpClamp, OpAbs, OpPow, OpIf}

// V2Comparators are the comparisons `if` may make.
var V2Comparators = []string{"<", "<=", ">", ">=", "=="}

// The bounds. Each is a bound on what an input can cause (CLAUDE.md allows these), taken from the design's starting hypotheses (2.5) and the phone's
// reading width; raising one is a minor change of the lock, lowering one is major.
const (
	MaxDocBytes          = 1 << 20 // a serialized document
	MaxJSONDepth         = 64      // object and array nesting of a serialized document
	MaxFrames            = 1
	MaxChanged           = 1
	MaxTimelines         = 1
	MaxMatrices          = 3
	MaxScenarios         = 2
	MaxClaimsList        = 2 // claims ledgers per document
	MaxTransclusions     = 36
	MaxTransclusionRunes = 1600

	MaxMatrixColumns   = 6
	MaxMatrixRows      = 12
	MaxClaimRows       = 12
	MaxClaimWords      = 40
	MaxClaimRunes      = 400
	MaxClaimRefs       = 6
	MaxTimelineEvents  = 20
	MaxScenarioParams  = 6
	MaxScenarioOutputs = 4

	MaxExprDepth = 8
	MaxExprNodes = 40
	MaxExprPow   = 4

	MaxFrameWords   = 60
	MaxFrameRunes   = 600
	MaxSpans        = 64
	MaxSpanRunes    = 600
	MaxParaRunes    = 1600
	MaxCaptionRunes = 200
	MaxAltRunes     = 200
	MaxCellRunes    = 80
	MaxLabelRunes   = 60
	MaxUnitRunes    = 24
	MaxNameRunes    = 32
	MaxIDRunes      = 96
	MaxDerivedFrom  = 24
	MaxChangedIDs   = 64
	MaxClipMillis   = 24 * 60 * 60 * 1000
	MaxFingerprint  = 2048
	MaxPathRunes    = 200
	MaxEventRunes   = 240
)

// MaxExprMagnitude bounds every number in a scenario: literals, params and every intermediate value. A result outside it is an overflow, refused at
// validation (by interval analysis) and again at evaluation.
const MaxExprMagnitude = 1e12

// DocV2 is a choir.texture_doc.v2 document.
type DocV2 struct {
	Schema string `json:"schema"`
	Doc    RootV2 `json:"doc"`
}

// RootV2 is the document's root node.
type RootV2 struct {
	Type    string    `json:"type"`
	Attrs   RootAttrs `json:"attrs"`
	Content []BlockV2 `json:"content"`
}

// RootAttrs is all a root carries.
type RootAttrs struct {
	ID string `json:"id"`
}

// BlockV2 is one top-level block: exactly one of its fields is set. Prose is a v1 node (any of V2ProseKinds).
type BlockV2 struct {
	Prose        *Node
	Para         *Para
	Claims       *Claims
	Matrix       *Matrix
	Timeline     *Timeline
	Scenario     *Scenario
	Clip         *Clip
	Figure       *Figure
	Changed      *Changed
	Frame        *Frame
	Transclusion *Transclusion
	Chart        *Chart
	Graph        *Graph
	Scene        *Scene
}

// Kind returns the block's type string.
func (b BlockV2) Kind() string {
	switch {
	case b.Prose != nil:
		return b.Prose.Type
	case b.Para != nil:
		return BlockPara
	case b.Claims != nil:
		return BlockClaims
	case b.Matrix != nil:
		return BlockMatrix
	case b.Timeline != nil:
		return BlockTimeline
	case b.Scenario != nil:
		return BlockScenario
	case b.Clip != nil:
		return BlockClip
	case b.Figure != nil:
		return BlockFigure
	case b.Changed != nil:
		return BlockChanged
	case b.Frame != nil:
		return BlockFrame
	case b.Transclusion != nil:
		return BlockTransclusion
	case b.Chart != nil:
		return BlockChart
	case b.Graph != nil:
		return BlockGraph
	case b.Scene != nil:
		return BlockScene
	}
	return ""
}

// ID returns the block's id: the typed block's own id, or a prose node's attrs.id.
func (b BlockV2) ID() string {
	switch {
	case b.Prose != nil:
		return nodeID(*b.Prose)
	case b.Para != nil:
		return b.Para.ID
	case b.Claims != nil:
		return b.Claims.ID
	case b.Matrix != nil:
		return b.Matrix.ID
	case b.Timeline != nil:
		return b.Timeline.ID
	case b.Scenario != nil:
		return b.Scenario.ID
	case b.Clip != nil:
		return b.Clip.ID
	case b.Figure != nil:
		return b.Figure.ID
	case b.Changed != nil:
		return b.Changed.ID
	case b.Frame != nil:
		return b.Frame.ID
	case b.Transclusion != nil:
		return b.Transclusion.ID
	case b.Chart != nil:
		return b.Chart.ID
	case b.Graph != nil:
		return b.Graph.ID
	case b.Scene != nil:
		return b.Scene.ID
	}
	return ""
}

// typed returns the pointer to the set field.
func (b BlockV2) typed() any {
	switch {
	case b.Prose != nil:
		return b.Prose
	case b.Para != nil:
		return b.Para
	case b.Claims != nil:
		return b.Claims
	case b.Matrix != nil:
		return b.Matrix
	case b.Timeline != nil:
		return b.Timeline
	case b.Scenario != nil:
		return b.Scenario
	case b.Clip != nil:
		return b.Clip
	case b.Figure != nil:
		return b.Figure
	case b.Changed != nil:
		return b.Changed
	case b.Frame != nil:
		return b.Frame
	case b.Transclusion != nil:
		return b.Transclusion
	case b.Chart != nil:
		return b.Chart
	case b.Graph != nil:
		return b.Graph
	case b.Scene != nil:
		return b.Scene
	}
	return nil
}

// MarshalJSON writes the block as its own type.
func (b BlockV2) MarshalJSON() ([]byte, error) {
	v := b.typed()
	if v == nil {
		return nil, fmt.Errorf("texturedoc: an empty v2 block")
	}
	return json.Marshal(v)
}

// UnmarshalJSON reads a block by its `type`, strictly: an unknown block kind, an unknown field and a field spelled in another case are errors.
func (b *BlockV2) UnmarshalJSON(data []byte) error {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(data, &head); err != nil {
		return fmt.Errorf("a block must be an object: %w", err)
	}
	var typ string
	if raw, ok := head["type"]; !ok || json.Unmarshal(raw, &typ) != nil || typ == "" {
		return fmt.Errorf("a block needs a string type")
	}
	*b = BlockV2{}
	switch typ {
	case BlockPara:
		b.Para = new(Para)
		return decodeStrict(data, b.Para)
	case BlockClaims:
		b.Claims = new(Claims)
		return decodeStrict(data, b.Claims)
	case BlockMatrix:
		b.Matrix = new(Matrix)
		return decodeStrict(data, b.Matrix)
	case BlockTimeline:
		b.Timeline = new(Timeline)
		return decodeStrict(data, b.Timeline)
	case BlockScenario:
		b.Scenario = new(Scenario)
		return decodeStrict(data, b.Scenario)
	case BlockClip:
		b.Clip = new(Clip)
		return decodeStrict(data, b.Clip)
	case BlockFigure:
		b.Figure = new(Figure)
		return decodeStrict(data, b.Figure)
	case BlockChanged:
		b.Changed = new(Changed)
		return decodeStrict(data, b.Changed)
	case BlockFrame:
		b.Frame = new(Frame)
		return decodeStrict(data, b.Frame)
	case BlockTransclusion:
		b.Transclusion = new(Transclusion)
		return decodeStrict(data, b.Transclusion)
	case BlockChart:
		b.Chart = new(Chart)
		return decodeStrict(data, b.Chart)
	case BlockGraph:
		b.Graph = new(Graph)
		return decodeStrict(data, b.Graph)
	case BlockScene:
		b.Scene = new(Scene)
		return decodeStrict(data, b.Scene)
	}
	for _, k := range V2ProseKinds {
		if typ == k {
			b.Prose = new(Node)
			return decodeStrict(data, b.Prose)
		}
	}
	return fmt.Errorf("block type %q is not part of choir.texture_doc.v2/v4", typ)
}

// Para is a paragraph of spans. A citation is a span with a ref, not a token inside a string.
type Para struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Spans       []Span `json:"spans"`
	DerivedFrom []Ref  `json:"derived_from"`
}

// Span is one run of a para. Which fields a kind carries is fixed (validateSpan): text, strong and emph carry text; quote text and ref; qty value, unit, as_of
// and ref; entity entity_id and text; ref a ref.
type Span struct {
	Kind     string   `json:"kind"`
	Text     string   `json:"text,omitempty"`
	Ref      *Ref     `json:"ref,omitempty"`
	Value    *float64 `json:"value,omitempty"`
	Unit     string   `json:"unit,omitempty"`
	AsOf     string   `json:"as_of,omitempty"`
	EntityID string   `json:"entity_id,omitempty"`
}

// Ref points at a source entity, optionally at one of its selectors (an index into the entity's Selectors).
type Ref struct {
	SourceEntityID string `json:"source_entity_id"`
	Selector       *int   `json:"selector,omitempty"`
}

// Transclusion is an excerpt transcluded from a cited source entity
// (an own published story, a podcast clip/span, or a Texture). Schema
// validation enforces plain text and source attribution; verbatim quote
// matching is enforced by anchoring and callers. Presentation and navigation
// come from the server-validated source entity, never from a look or URL field
// on the block.
type Transclusion struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Ref         Ref    `json:"ref"`
	Quote       string `json:"quote"`
	Caption     string `json:"caption,omitempty"`
	DerivedFrom []Ref  `json:"derived_from"`
}

// Claims is a ledger: one row per distinct claim; a restatement by another outlet adds a ref to the row, not a row.
type Claims struct {
	Type        string     `json:"type"`
	ID          string     `json:"id"`
	Rows        []ClaimRow `json:"rows"`
	DerivedFrom []Ref      `json:"derived_from"`
}

// ClaimRow is one claim, its sources and what the sources support.
type ClaimRow struct {
	ID      string `json:"id"`
	Claim   string `json:"claim"`
	Refs    []Ref  `json:"refs"`
	Verdict string `json:"verdict"`
	AsOf    string `json:"as_of"`
}

// Matrix is a comparison table.
type Matrix struct {
	Type        string         `json:"type"`
	ID          string         `json:"id"`
	Caption     string         `json:"caption,omitempty"`
	Columns     []MatrixColumn `json:"columns"`
	Rows        []MatrixRow    `json:"rows"`
	DerivedFrom []Ref          `json:"derived_from"`
}

// MatrixColumn is a heading; a numeric column holds numbers.
type MatrixColumn struct {
	Label   string `json:"label"`
	Numeric bool   `json:"numeric"`
}

// MatrixRow holds one cell per column.
type MatrixRow struct {
	Cells []MatrixCell `json:"cells"`
}

// MatrixCell is a value with an optional unit, source and date.
type MatrixCell struct {
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
	Ref   *Ref   `json:"ref,omitempty"`
	AsOf  string `json:"as_of,omitempty"`
}

// Timeline is a dated list. A forecast event carries resolves_by and is closed by the host.
type Timeline struct {
	Type        string          `json:"type"`
	ID          string          `json:"id"`
	Events      []TimelineEvent `json:"events"`
	DerivedFrom []Ref           `json:"derived_from"`
}

// TimelineEvent is one dated sentence. `at` is a date (2026-12-01), a UTC instant (2026-12-01T09:30Z) or an interval of two of them joined by "/".
type TimelineEvent struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	Text       string `json:"text"`
	Refs       []Ref  `json:"refs"`
	Status     string `json:"status"`
	ResolvesBy string `json:"resolves_by,omitempty"`
}

// Scenario is a source-bound explorer: the reader moves a param and sees the outputs follow. Outputs are expressions in the closed grammar (ExprNode).
type Scenario struct {
	Type        string           `json:"type"`
	ID          string           `json:"id"`
	Caption     string           `json:"caption"`
	AsOf        string           `json:"as_of"`
	Params      []ScenarioParam  `json:"params"`
	Outputs     []ScenarioOutput `json:"outputs"`
	DerivedFrom []Ref            `json:"derived_from"`
}

// ScenarioParam is a number the reader may move, between Min and Max. It has a source or is marked an assumption (never both, never neither).
type ScenarioParam struct {
	Name       string   `json:"name"`
	Unit       string   `json:"unit"`
	Min        *float64 `json:"min"`
	Max        *float64 `json:"max"`
	Default    *float64 `json:"default"`
	Ref        *Ref     `json:"ref,omitempty"`
	Assumption bool     `json:"assumption,omitempty"`
}

// ScenarioOutput is a named result.
type ScenarioOutput struct {
	Name string   `json:"name"`
	Unit string   `json:"unit"`
	Expr ExprNode `json:"expr"`
}

// ExprNode is one node of the expression AST. Which fields a node carries is fixed by its op (validateExpr).
type ExprNode struct {
	Op         string     `json:"op"`
	Value      *float64   `json:"value,omitempty"`
	Name       string     `json:"name,omitempty"`
	Args       []ExprNode `json:"args,omitempty"`
	Exp        *int       `json:"exp,omitempty"`
	Cmp        string     `json:"cmp,omitempty"`
	Ref        *Ref       `json:"ref,omitempty"`
	Assumption bool       `json:"assumption,omitempty"`
}

// Clip is a transcluded span of audio or video.
type Clip struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Source      Ref    `json:"source"`
	StartMs     int64  `json:"start_ms"`
	EndMs       int64  `json:"end_ms"`
	Fingerprint string `json:"fingerprint"`
	Caption     string `json:"caption"`
	DerivedFrom []Ref  `json:"derived_from"`
}

// Figure is an image with its alt text; the image is a digest or a Files path, never a URL.
type Figure struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Image       string `json:"image"`
	Caption     string `json:"caption"`
	Alt         string `json:"alt"`
	Ref         Ref    `json:"ref"`
	DerivedFrom []Ref  `json:"derived_from"`
}

// Changed is host-written, never author-written: what this revision changed, derived from the diff (ComputeChanged). It names block and row ids, not sources,
// so it carries no refs.
type Changed struct {
	Type     string   `json:"type"`
	ID       string   `json:"id"`
	Since    string   `json:"since"`
	Added    []string `json:"added"`
	Retired  []string `json:"retired"`
	Reworded []string `json:"reworded"`
}

// Frame is the one paragraph that says what the document is and the dates it covers. The only block allowed no refs.
type Frame struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Text        string `json:"text"`
	From        string `json:"from"`
	To          string `json:"to"`
	DerivedFrom []Ref  `json:"derived_from,omitempty"`
}

// ---- strict decoding ----

// LimitError is a serialized v2 document over MaxDocBytes or MaxJSONDepth.
type LimitError struct{ msg string }

func (e *LimitError) Error() string { return e.msg }

// CheckV2Wire serializes doc and reads it back with ParseV2: a producer asks it
// before it returns a document, so that it never makes one the reader refuses.
// ValidateV2 judges the decoded document and knows nothing of its bytes.
func CheckV2Wire(doc DocV2) error {
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	_, err = ParseV2(raw)
	return err
}

// ParseV2 reads a v2 document strictly. It refuses a document over MaxDocBytes or MaxJSONDepth, an unknown or case-variant key anywhere, an unknown block kind
// and trailing data. It does not validate: ValidateV2 does.
func ParseV2(raw []byte) (DocV2, error) {
	var doc DocV2
	if len(raw) > MaxDocBytes {
		return doc, &LimitError{fmt.Sprintf("a v2 document is at most %d bytes, this one is %d", MaxDocBytes, len(raw))}
	}
	if err := jsonDepthWithin(raw, MaxJSONDepth); err != nil {
		return doc, err
	}
	if err := decodeStrict(raw, &doc); err != nil {
		return DocV2{}, err
	}
	return doc, nil
}

// presentationKeys are keys a model might use to ask for a look. None is a field of any block; a refusal that names one says so.
var presentationKeys = map[string]bool{
	"style": true, "class": true, "classname": true, "css": true, "html": true, "color": true, "colour": true, "background": true, "bg": true, "font": true,
	"fontsize": true, "fontfamily": true, "size": true, "width": true, "height": true, "href": true, "url": true, "src": true, "onclick": true, "link": true,
	"align": true, "theme": true, "density": true, "icon": true, "script": true,
}

// decodeStrict decodes data into dst (a pointer to a struct or a slice of them), refusing any key the type does not name exactly.
func decodeStrict(data []byte, dst any) error {
	if err := jsonDepthWithin(data, MaxJSONDepth); err != nil {
		return err
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return err
	}
	if err := checkKeys(data, reflect.TypeOf(dst).Elem(), reflect.TypeOf(dst).Elem().Name()); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data after the document")
	}
	return nil
}

var blockV2Type = reflect.TypeOf(BlockV2{})

// checkKeys walks the JSON next to the Go type and refuses a key the type does not spell exactly (encoding/json matches keys without regard to case, so
// "Caption" would otherwise be read as "caption"). BlockV2 is checked by its own UnmarshalJSON.
func checkKeys(data json.RawMessage, t reflect.Type, where string) error {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == blockV2Type {
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
			return nil // a type mismatch is the decoder's to report
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			fields[name] = f.Type
		}
		for key, val := range obj {
			ft, ok := fields[key]
			if !ok {
				if presentationKeys[strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))] {
					return fmt.Errorf("%s: field %q is a presentation field: a document never styles itself, Exact's themes own the look", where, key)
				}
				return fmt.Errorf("%s: field %q is not part of choir.texture_doc.v2 (keys are exact)", where, key)
			}
			if err := checkKeys(val, ft, where+"."+key); err != nil {
				return err
			}
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil
		}
		var arr []json.RawMessage
		if err := json.Unmarshal(data, &arr); err != nil {
			return nil
		}
		for i, el := range arr {
			if err := checkKeys(el, t.Elem(), fmt.Sprintf("%s[%d]", where, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// jsonDepthWithin refuses JSON nested deeper than max (outside strings), before anything walks it.
func jsonDepthWithin(raw []byte, max int) error {
	depth, inString, escaped := 0, false, false
	for _, c := range raw {
		switch {
		case inString:
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			depth++
			if depth > max {
				return &LimitError{fmt.Sprintf("a v2 document nests objects and arrays at most %d deep", max)}
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return nil
}

// rejectDuplicateKeys refuses an object that names a key twice, at any depth, whatever the case of the two spellings: encoding/json keeps the last, so a
// second "attrs" or "id" would otherwise replace the first after every check had read it. It reads tokens, before anything is unmarshalled. It keeps a stack of
// path segments and writes the path out only for an error.
func rejectDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var path []pathSeg
	return scanKeys(dec, &path)
}

// pathSeg is one step of the path to a value: an object key or an array index.
type pathSeg struct {
	key   string
	index int
	isKey bool
}

func pathString(path []pathSeg) string {
	var b strings.Builder
	for _, seg := range path {
		if seg.isKey {
			b.WriteString("." + seg.key)
		} else {
			fmt.Fprintf(&b, "[%d]", seg.index)
		}
	}
	return b.String()
}

func scanKeys(dec *json.Decoder, path *[]pathSeg) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]string{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return err
			}
			key, _ := kt.(string)
			folded := strings.ToLower(key)
			if prev, dup := seen[folded]; dup {
				return fmt.Errorf("%s: the key %q appears twice (as %q and %q)", pathString(*path), key, prev, key)
			}
			seen[folded] = key
			*path = append(*path, pathSeg{key: key, isKey: true})
			if err := scanKeys(dec, path); err != nil {
				return err
			}
			*path = (*path)[:len(*path)-1]
		}
	case '[':
		for i := 0; dec.More(); i++ {
			*path = append(*path, pathSeg{index: i})
			if err := scanKeys(dec, path); err != nil {
				return err
			}
			*path = (*path)[:len(*path)-1]
		}
	}
	_, err = dec.Token()
	return err
}
