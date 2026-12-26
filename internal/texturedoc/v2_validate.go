package texturedoc

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// V2Options are what a caller can add to validation. QuantityCarried is the number check of design 2.6: asked of every qty span and of every numeric matrix
// cell that has a source, it says whether the source carries that value and unit (the cell's builder, T2, implements it against the capture; the validator
// has no capture text). A false answer refuses the document: an unsourced number is not representable. nil means the caller cannot check, and the value
// still needs its ref and its date.
type V2Options struct {
	QuantityCarried func(ref Ref, value float64, unit string) bool
}

// ValidateV2 checks a v2 document: the rules of v1 for the prose subset and narrower ones of v2 (a closed list of attributes, no markup, entity or citation
// token in text), and for each typed block its fields, bounds, strings, refs and, for a scenario, its expressions. So not every v1 document validates as v2.
// It judges the decoded document; the serialized size and depth bounds are ParseV2's (a producer asks CheckV2Wire).
func ValidateV2(doc DocV2, entities []SourceEntity, unusedSourceEntityIDs ...string) error {
	return ValidateV2With(doc, entities, V2Options{}, unusedSourceEntityIDs...)
}

// ValidateV2With is ValidateV2 with options.
func ValidateV2With(doc DocV2, entities []SourceEntity, opts V2Options, unusedSourceEntityIDs ...string) error {
	return validateDocTyped(doc, entities, opts, false, unusedSourceEntityIDs...)
}

// docV2 is the validator's state for one document.
type docV2 struct {
	*Validator
	opts   V2Options
	ids    map[string]string // every id of a typed block, row or event, to where it was seen
	claims map[string]string // normalized claim text to the row that holds it
}

func (d *docV2) validate(doc DocV2, allowV4 bool) error {
	if allowV4 {
		if doc.Schema != SchemaV4 {
			return fmt.Errorf("schema %q is not %q", doc.Schema, SchemaV4)
		}
	} else if doc.Schema != SchemaV2 {
		return fmt.Errorf("schema %q is not %q", doc.Schema, SchemaV2)
	}
	if doc.Doc.Type != "doc" {
		return fmt.Errorf("root node type %q is not doc", doc.Doc.Type)
	}
	if strings.TrimSpace(doc.Doc.Attrs.ID) == "" {
		return fmt.Errorf("doc attrs.id is required")
	}
	if len(doc.Doc.Content) == 0 {
		return fmt.Errorf("doc content must contain at least one block")
	}
	counts := map[string]int{}
	embedIDs := map[string]bool{}
	proseIDs := map[string]bool{}
	for i, b := range doc.Doc.Content {
		kind := b.Kind()
		counts[kind]++
		path := fmt.Sprintf("doc.content[%d].%s", i, kind)
		var err error
		switch {
		case b.Prose != nil:
			err = d.validateProseBlock(*b.Prose)
			if id := nodeID(*b.Prose); id != "" {
				proseIDs[id] = true
			}
			if b.Prose.Type == "embed" {
				id := nodeID(*b.Prose)
				if embedIDs[id] {
					return fmt.Errorf("doc.content.embed attrs.id %q is not unique", id)
				}
				embedIDs[id] = true
			}
		case b.Para != nil:
			err = d.para(b.Para, path)
		case b.Claims != nil:
			err = d.claimsBlock(b.Claims, path)
		case b.Matrix != nil:
			err = d.matrix(b.Matrix, path)
		case b.Timeline != nil:
			err = d.timeline(b.Timeline, path)
		case b.Scenario != nil:
			err = d.scenario(b.Scenario, path)
		case b.Clip != nil:
			err = d.clip(b.Clip, path)
		case b.Figure != nil:
			err = d.figure(b.Figure, path)
		case b.Changed != nil:
			err = d.changed(b.Changed, path)
		case b.Frame != nil:
			err = d.frame(b.Frame, path)
		case b.Transclusion != nil:
			err = d.transclusion(b.Transclusion, path)
		case b.Chart != nil:
			if !allowV4 {
				return fmt.Errorf("block type %q requires schema %q", BlockChart, SchemaV4)
			}
			err = d.chart(b.Chart, path)
		case b.Graph != nil:
			if !allowV4 {
				return fmt.Errorf("block type %q requires schema %q", BlockGraph, SchemaV4)
			}
			err = d.graph(b.Graph, path)
		case b.Scene != nil:
			if !allowV4 {
				return fmt.Errorf("block type %q requires schema %q", BlockScene, SchemaV4)
			}
			err = d.scene(b.Scene, path)
		default:
			err = fmt.Errorf("%s: an empty block", path)
		}
		if err != nil {
			return err
		}
	}
	limits := []struct {
		kind string
		max  int
	}{{BlockFrame, MaxFrames}, {BlockChanged, MaxChanged}, {BlockTimeline, MaxTimelines}, {BlockMatrix, MaxMatrices}, {BlockScenario, MaxScenarios}, {BlockClaims, MaxClaimsList}, {BlockTransclusion, MaxTransclusions}}
	if allowV4 {
		limits = append(limits,
			struct {
				kind string
				max  int
			}{BlockChart, MaxCharts},
			struct {
				kind string
				max  int
			}{BlockGraph, MaxGraphs},
			struct {
				kind string
				max  int
			}{BlockScene, MaxScenes},
		)
	}
	for _, c := range limits {
		if counts[c.kind] > c.max {
			return fmt.Errorf("a document has at most %d %s block(s), this one has %d", c.max, c.kind, counts[c.kind])
		}
	}
	for id, where := range d.ids {
		if proseIDs[id] {
			return fmt.Errorf("%s: id %q is also the id of a prose block", where, id)
		}
	}
	if allowV4 {
		if err := validateV4CrossRefs(doc.Doc.Content); err != nil {
			return err
		}
	}
	for sourceEntityID := range d.entities {
		if !d.refs[sourceEntityID] && !d.unused[sourceEntityID] {
			return fmt.Errorf("source_entity_id %q is not referenced by a source_ref node or a block's refs; cite it or mark it unused", sourceEntityID)
		}
	}
	return nil
}

// ---- v1 prose ----

// proseAttrs are the attributes each v1 node keeps in v2: what v1 fixtures carry and what Write records, nothing that styles.
var proseAttrs = map[string][]string{
	"paragraph":       {"id"},
	"heading":         {"id", "level"},
	"bullet_list":     {"id"},
	"ordered_list":    {"id", "start"},
	"list_item":       {"id"},
	"blockquote":      {"id"},
	"code_block":      {"id", "language"},
	"horizontal_rule": {"id"},
	"text":            {},
	"hard_break":      {},
	"source_ref":      {"id", "source_entity_id", "display_mode", "label", "ref", "quote_tier"},
}

func (d *docV2) validateProseBlock(node Node) error {
	if err := checkProseAttrs(node, "doc.content"); err != nil {
		return err
	}
	return d.validateBlock(node, "doc.content")
}

func checkProseAttrs(node Node, path string) error { return checkProse(node, path, false) }

// langPattern is what a code block may name as its language.
var langPattern = regexp.MustCompile(`^[A-Za-z0-9_+.#-]{1,32}$`)

// checkProseText is the rule for v2 prose text, a paragraph's or a heading's text nodes read together as well as each alone: no raw HTML (a tag starts `<` and a
// letter, `/`, `!` or `?`, so "a < b" is prose), no entity, no citation token. A code block's text is code and is not checked.
func checkProseText(path, text string) error {
	if htmlLike.MatchString(text) || htmlEntity.MatchString(text) || strings.Contains(text, "{{") || strings.Contains(text, "}}") {
		return fmt.Errorf("%s holds raw HTML, an entity or a citation token: v2 prose is plain text", path)
	}
	return nil
}

// checkProse holds a v1 prose node to what v1 fixtures carry and no more: its attributes are the listed ones with scalar values of the right type, a mark is
// bare, and its text carries no raw HTML and no citation token ({{...}}), which v1 let through. A code block's text is code and keeps whatever it holds.
func checkProse(node Node, path string, inCode bool) error {
	if node.Type != "embed" { // an embed's attributes are validated by validateEmbed against its own closed list
		allowed, ok := proseAttrs[node.Type]
		if !ok {
			return fmt.Errorf("%s: %q is not a v1 prose node", path, node.Type)
		}
		for key, val := range node.Attrs {
			if !containsString(allowed, key) {
				return fmt.Errorf("%s.%s attrs.%s is not an attribute of %s: a document never styles itself", path, node.Type, key, node.Type)
			}
			if err := checkProseAttrValue(node.Type, key, val, path); err != nil {
				return err
			}
		}
		if (node.Type == "paragraph" || node.Type == "heading") && !inCode {
			var joined strings.Builder
			for _, child := range node.Content {
				if child.Type == "text" {
					joined.WriteString(child.Text)
				}
			}
			if err := checkProseText(path+"."+node.Type, joined.String()); err != nil {
				return err
			}
		}
		if node.Type == "text" && !inCode {
			if err := checkProseText(path+".text", node.Text); err != nil {
				return err
			}
		}
	}
	for i, m := range node.Marks {
		if len(m.Attrs) != 0 {
			return fmt.Errorf("%s.%s.marks[%d] carries attributes: a mark is a bare kind", path, node.Type, i)
		}
	}
	for i := range node.Content {
		if err := checkProse(node.Content[i], fmt.Sprintf("%s.%s.content[%d]", path, node.Type, i), inCode || node.Type == "code_block"); err != nil {
			return err
		}
	}
	return nil
}

func checkProseAttrValue(nodeType, key string, val any, path string) error {
	at := fmt.Sprintf("%s.%s attrs.%s", path, nodeType, key)
	switch key {
	case "id", "source_entity_id", "display_mode", "label":
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", at)
		}
		if nodeType == "source_ref" && key == "source_entity_id" && s != strings.TrimSpace(s) {
			return fmt.Errorf("%s %q must not have leading or trailing whitespace", at, s)
		}
	case "level", "start":
		switch n := val.(type) {
		case int, int32, int64:
		case float64:
			if n != float64(int64(n)) {
				return fmt.Errorf("%s must be an integer", at)
			}
		default:
			return fmt.Errorf("%s must be an integer", at)
		}
	case "quote_tier":
		if s, ok := val.(string); !ok || !containsString(V2QuoteTiers, s) {
			return fmt.Errorf("%s must be one of %s", at, strings.Join(V2QuoteTiers, ", "))
		}
	case "language":
		s, ok := val.(string)
		if !ok || !langPattern.MatchString(s) {
			return fmt.Errorf("%s must be a plain language name", at)
		}
	case "ref":
		ref, isMap := val.(map[string]any)
		if !isMap {
			return fmt.Errorf("%s must be an object", at)
		}
		for rk, rv := range ref {
			if rk == "span" && rv != nil {
				if err := checkQuoteSpan(at+".span", rv); err != nil {
					return err
				}
				continue
			}
			switch rv.(type) {
			case string, float64, bool, nil:
			default:
				return fmt.Errorf("%s.%s must be a scalar", at, rk)
			}
		}
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---- refs ----

// blockRefs collects the refs a block uses, so that each can be checked against the block's derived_from.
type blockRefs struct {
	d    *docV2
	used map[string]bool
}

func (d *docV2) newBlockRefs() *blockRefs { return &blockRefs{d: d, used: map[string]bool{}} }

// use resolves a ref against the source entities and records that the block uses it.
func (b *blockRefs) use(r Ref, path string) error {
	if err := b.d.resolve(r, path); err != nil {
		return err
	}
	b.used[r.SourceEntityID] = true
	return nil
}

func (d *docV2) resolve(r Ref, path string) error {
	entity, ok := d.entities[r.SourceEntityID]
	if !ok {
		return fmt.Errorf("%s: source_entity_id %q does not resolve", path, r.SourceEntityID)
	}
	if r.Selector != nil && (*r.Selector < 0 || *r.Selector >= len(entity.Selectors)) {
		return fmt.Errorf("%s: selector %d is out of range: source entity %q has %d selector(s)", path, *r.Selector, r.SourceEntityID, len(entity.Selectors))
	}
	d.refs[r.SourceEntityID] = true
	return nil
}

// derived checks a block's derived_from: every entry resolves, none repeats, and every ref the block uses is among them. A block pays for itself with
// sources (design 2.5 rule 1): only the frame may have none.
func (b *blockRefs) derived(declared []Ref, required bool, path string) error {
	if required && len(declared) == 0 {
		return fmt.Errorf("%s.derived_from must name at least one source: a block is paid for with evidence", path)
	}
	if len(declared) > MaxDerivedFrom {
		return fmt.Errorf("%s.derived_from has %d entries, at most %d", path, len(declared), MaxDerivedFrom)
	}
	have := map[string]bool{}
	for i, r := range declared {
		if err := b.d.resolve(r, fmt.Sprintf("%s.derived_from[%d]", path, i)); err != nil {
			return err
		}
		if have[r.SourceEntityID] {
			return fmt.Errorf("%s.derived_from[%d]: source %q is listed twice", path, i, r.SourceEntityID)
		}
		have[r.SourceEntityID] = true
	}
	for id := range b.used {
		if !have[id] {
			return fmt.Errorf("%s: it uses source %q, which is not in its derived_from", path, id)
		}
	}
	return nil
}

// ---- plain text ----

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}$`)
	namePattern   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	numberPattern = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	fingerprintRe = regexp.MustCompile(`^[A-Za-z0-9+/_=-]{16,}$`)
	filesPathRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)

	htmlLike = regexp.MustCompile(`<[A-Za-z/!?]`)
	// an entity with or without its semicolon: numeric (&#60, &#x3C) and the named ones a browser reads without one (&lt), and any named entity with it
	htmlEntity   = regexp.MustCompile(`(?i)&#x?[0-9a-f]+|&(?:lt|gt|amp|quot|apos|nbsp)|&(?:copy|reg|ndash|mdash|hellip|laquo|raquo|shy|zwj|zwnj)\b|&[a-z][a-z0-9]{1,31};`)
	urlScheme    = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://`)
	opaqueScheme = regexp.MustCompile(`(?i)\b(?:javascript|vbscript|data|file|blob|mailto|tel|sms|intent|about)\s*:`)
	// Markdown a span could carry whole: *emphasis*, _emphasis_ (not snake_case, not a product), ~~strikethrough~~ and a reference link [text][id]
	mdStar       = regexp.MustCompile(`(?:^|[^\w*])\*(?:[^\s*]|[^\s*][^*]*[^\s*])\*(?:[^\w*]|$)`)
	mdUnder      = regexp.MustCompile(`(?:^|\W)_(?:[^\s_]|[^\s_][^_]*[^\s_])_(?:\W|$)`)
	mdRefLnk     = regexp.MustCompile(`\[[^\]]*\]\[[^\]]*\]`)
	markdownLead = regexp.MustCompile(`^(?:#{1,6}\s|>|[-*+]\s|[0-9]+[.)]\s)`)
)

// checkPlain is the rule for every string a model writes into a typed block (design 2.7: untrusted text stays text). It is plain text: valid UTF-8, no control
// or format characters (no newline, tab or bidi override), no markup (HTML, an entity, Markdown emphasis, a code span, a link or a heading), no URL or opaque
// scheme (a link is a ref to a source entity), no legacy citation syntax ({{source:}}, [1], a "Source:" line), no run of two spaces. edgeSpace lets a span
// keep one leading and one trailing space, which prose between spans needs.
func checkPlain(path, s string, max int, edgeSpace bool) error {
	if s == "" {
		return fmt.Errorf("%s must not be empty", path)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s is not valid UTF-8", path)
	}
	if n := utf8.RuneCountInString(s); n > max {
		return fmt.Errorf("%s is %d characters, at most %d", path, n, max)
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Cs, unicode.Co, unicode.Zl, unicode.Zp) {
			return fmt.Errorf("%s holds a control, format, separator or private-use character (U+%04X): plain text only", path, r)
		}
	}
	if !edgeSpace && s != strings.TrimSpace(s) {
		return fmt.Errorf("%s must not start or end with a space", path)
	}
	if strings.Contains(s, "  ") {
		return fmt.Errorf("%s holds a run of spaces", path)
	}
	return checkPatterns(path, s)
}

// checkPatterns is the markup, scheme and citation-token half of checkPlain. A para runs it over its spans joined as well as over each span, so a token cut
// across two spans ("{{ci" and "te x}}") is read whole.
func checkPatterns(path, s string) error {
	switch {
	case htmlLike.MatchString(s), htmlEntity.MatchString(s):
		return fmt.Errorf("%s holds markup: plain text only", path)
	case urlScheme.MatchString(s), opaqueScheme.MatchString(s):
		return fmt.Errorf("%s holds a URL or scheme: a link is a ref to a source entity", path)
	case strings.Contains(s, "{{"), strings.Contains(s, "}}"), strings.Contains(s, "]("), strings.Contains(s, "!["),
		strings.Contains(s, "**"), strings.Contains(s, "__"), strings.Contains(s, "~~"), strings.Contains(s, "`"), markdownLead.MatchString(s),
		mdStar.MatchString(s), mdUnder.MatchString(s), mdRefLnk.MatchString(s):
		return fmt.Errorf("%s holds Markdown or a citation token: plain text only", path)
	}
	return validateTextPayload(s, path)
}

func checkID(path, id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("%s id %q must be 1 to %d characters of letters, digits, '_', '.' and '-', starting with a letter or digit", path, id, MaxIDRunes)
	}
	return nil
}

// claimID records a typed block's, row's or event's id and refuses a second use of it.
func (d *docV2) claimID(path, id string) error {
	if err := checkID(path, id); err != nil {
		return err
	}
	if where, dup := d.ids[id]; dup {
		return fmt.Errorf("%s: id %q is already used by %s", path, id, where)
	}
	d.ids[id] = path
	return nil
}

func countWords(s string) int { return len(strings.Fields(s)) }

func validDate(s string) bool {
	t, err := time.Parse("2006-01-02", s)
	return err == nil && t.Format("2006-01-02") == s
}

func requireDate(path, s string) error {
	if !validDate(s) {
		return fmt.Errorf("%s %q must be a date, YYYY-MM-DD", path, s)
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// ---- para ----

func (d *docV2) para(p *Para, path string) error {
	if err := d.claimID(path, p.ID); err != nil {
		return err
	}
	if len(p.Spans) == 0 {
		return fmt.Errorf("%s must hold at least one span", path)
	}
	if len(p.Spans) > MaxSpans {
		return fmt.Errorf("%s has %d spans, at most %d", path, len(p.Spans), MaxSpans)
	}
	refs := d.newBlockRefs()
	runes := 0
	var joined strings.Builder
	for i := range p.Spans {
		n, err := d.span(&p.Spans[i], refs, fmt.Sprintf("%s.spans[%d]", path, i))
		if err != nil {
			return err
		}
		runes += n
		joined.WriteString(spanText(p.Spans[i]))
	}
	if err := checkPatterns(path+".spans (read together)", joined.String()); err != nil {
		return err
	}
	if runes > MaxParaRunes {
		return fmt.Errorf("%s holds %d characters of text, at most %d: split it", path, runes, MaxParaRunes)
	}
	return refs.derived(p.DerivedFrom, true, path)
}

// spanText is what a span reads as in the paragraph, so the paragraph can be checked as a reader sees it.
func spanText(s Span) string {
	switch s.Kind {
	case SpanQuote:
		return `"` + s.Text + `"`
	case SpanQty:
		if s.Value != nil {
			return formatQty(*s.Value, s.Unit)
		}
		return ""
	case SpanRef:
		return ""
	}
	return s.Text
}

// span validates one span and returns the characters of text it holds.
func (d *docV2) span(s *Span, refs *blockRefs, path string) (int, error) {
	has := map[string]bool{
		"text": s.Text != "", "ref": s.Ref != nil, "value": s.Value != nil, "unit": s.Unit != "", "as_of": s.AsOf != "", "entity_id": s.EntityID != "",
	}
	var required, allowed []string
	switch s.Kind {
	case SpanText, SpanStrong, SpanEmph:
		required = []string{"text"}
	case SpanQuote:
		required = []string{"text", "ref"}
	case SpanQty:
		required = []string{"value", "unit", "as_of", "ref"}
	case SpanEntity:
		required = []string{"entity_id", "text"}
	case SpanRef:
		required = []string{"ref"}
	default:
		return 0, fmt.Errorf("%s: kind %q is not a span kind (%s)", path, s.Kind, strings.Join(V2SpanKinds, ", "))
	}
	allowed = required
	for field, present := range has {
		if present && !containsString(allowed, field) {
			return 0, fmt.Errorf("%s: a %s span does not carry %s", path, s.Kind, field)
		}
	}
	for _, field := range required {
		if !has[field] {
			return 0, fmt.Errorf("%s: a %s span needs %s", path, s.Kind, field)
		}
	}
	runes := 0
	if s.Text != "" {
		edge := s.Kind == SpanText || s.Kind == SpanStrong || s.Kind == SpanEmph
		if err := checkPlain(path+".text", s.Text, MaxSpanRunes, edge); err != nil {
			return 0, err
		}
		runes = utf8.RuneCountInString(s.Text)
	}
	if s.EntityID != "" {
		if err := checkID(path+".entity_id", s.EntityID); err != nil {
			return 0, err
		}
	}
	if s.Ref != nil {
		if err := refs.use(*s.Ref, path+".ref"); err != nil {
			return 0, err
		}
	}
	if s.Kind == SpanQty {
		if !finite(*s.Value) || math.Abs(*s.Value) > MaxExprMagnitude {
			return 0, fmt.Errorf("%s.value %v is out of range (overflow past %g)", path, *s.Value, MaxExprMagnitude)
		}
		if err := checkPlain(path+".unit", s.Unit, MaxUnitRunes, false); err != nil {
			return 0, err
		}
		if err := requireDate(path+".as_of", s.AsOf); err != nil {
			return 0, err
		}
		if d.opts.QuantityCarried != nil && !d.opts.QuantityCarried(*s.Ref, *s.Value, s.Unit) {
			return 0, fmt.Errorf("%s: source %q does not carry %s %s", path, s.Ref.SourceEntityID, FormatNumber(*s.Value), s.Unit)
		}
	}
	return runes, nil
}

// ---- claims ----

// normalizeClaim is the key under which two rows are one claim: case, punctuation and spacing do not make a new claim.
func normalizeClaim(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		default:
			space = true
		}
	}
	return b.String()
}

func (d *docV2) claimsBlock(c *Claims, path string) error {
	if err := d.claimID(path, c.ID); err != nil {
		return err
	}
	if len(c.Rows) == 0 {
		return fmt.Errorf("%s must hold at least one row", path)
	}
	if len(c.Rows) > MaxClaimRows {
		return fmt.Errorf("%s has %d rows, at most %d: a story that outgrows its ledger opens a successor", path, len(c.Rows), MaxClaimRows)
	}
	refs := d.newBlockRefs()
	for i := range c.Rows {
		r := &c.Rows[i]
		rp := fmt.Sprintf("%s.rows[%d]", path, i)
		if err := d.claimID(rp, r.ID); err != nil {
			return err
		}
		if err := checkPlain(rp+".claim", r.Claim, MaxClaimRunes, false); err != nil {
			return err
		}
		if n := countWords(r.Claim); n > MaxClaimWords {
			return fmt.Errorf("%s.claim is %d words, at most %d: one sentence", rp, n, MaxClaimWords)
		}
		key := normalizeClaim(r.Claim)
		if other, dup := d.claims[key]; dup {
			return fmt.Errorf("%s restates the claim of row %s: a restatement adds a ref to that row, not a row", rp, other)
		}
		d.claims[key] = r.ID
		if !containsString(V2Verdicts, r.Verdict) {
			return fmt.Errorf("%s.verdict %q is not one of %s", rp, r.Verdict, strings.Join(V2Verdicts, ", "))
		}
		if err := requireDate(rp+".as_of", r.AsOf); err != nil {
			return err
		}
		if len(r.Refs) == 0 {
			return fmt.Errorf("%s.refs must name at least one source", rp)
		}
		if len(r.Refs) > MaxClaimRefs {
			return fmt.Errorf("%s.refs has %d entries, at most %d", rp, len(r.Refs), MaxClaimRefs)
		}
		seen := map[string]bool{}
		for j, ref := range r.Refs {
			if err := refs.use(ref, fmt.Sprintf("%s.refs[%d]", rp, j)); err != nil {
				return err
			}
			key := refKey(ref)
			if seen[key] {
				return fmt.Errorf("%s.refs[%d] repeats a ref", rp, j)
			}
			seen[key] = true
		}
	}
	return refs.derived(c.DerivedFrom, true, path)
}

// refKey names a ref by its source and selector. The source is length-prefixed, so no source id can be read as another source with a selector ("a#1" is not
// "a" at selector 1).
func refKey(r Ref) string {
	key := strconv.Itoa(len(r.SourceEntityID)) + ":" + r.SourceEntityID
	if r.Selector == nil {
		return key
	}
	return key + "#" + strconv.Itoa(*r.Selector)
}

// ---- matrix ----

func (d *docV2) matrix(m *Matrix, path string) error {
	if err := d.claimID(path, m.ID); err != nil {
		return err
	}
	if m.Caption != "" {
		if err := checkPlain(path+".caption", m.Caption, MaxCaptionRunes, false); err != nil {
			return err
		}
	}
	if len(m.Columns) == 0 || len(m.Columns) > MaxMatrixColumns {
		return fmt.Errorf("%s has %d columns, from 1 to %d", path, len(m.Columns), MaxMatrixColumns)
	}
	if len(m.Rows) == 0 || len(m.Rows) > MaxMatrixRows {
		return fmt.Errorf("%s has %d rows, from 1 to %d", path, len(m.Rows), MaxMatrixRows)
	}
	for i, c := range m.Columns {
		if err := checkPlain(fmt.Sprintf("%s.columns[%d].label", path, i), c.Label, MaxLabelRunes, false); err != nil {
			return err
		}
		if strings.Contains(c.Label, "|") {
			return fmt.Errorf("%s.columns[%d].label must not hold '|'", path, i)
		}
	}
	refs := d.newBlockRefs()
	for i, row := range m.Rows {
		if len(row.Cells) != len(m.Columns) {
			return fmt.Errorf("%s.rows[%d] has %d cells for %d columns", path, i, len(row.Cells), len(m.Columns))
		}
		for j, cell := range row.Cells {
			cp := fmt.Sprintf("%s.rows[%d].cells[%d]", path, i, j)
			if err := checkPlain(cp+".value", cell.Value, MaxCellRunes, false); err != nil {
				return err
			}
			if strings.Contains(cell.Value, "|") {
				return fmt.Errorf("%s.value must not hold '|'", cp)
			}
			if m.Columns[j].Numeric && !numberPattern.MatchString(cell.Value) {
				return fmt.Errorf("%s.value %q is not a number, and column %d is numeric", cp, cell.Value, j)
			}
			if cell.Unit != "" {
				if err := checkPlain(cp+".unit", cell.Unit, MaxUnitRunes, false); err != nil {
					return err
				}
				if strings.Contains(cell.Unit, "|") {
					return fmt.Errorf("%s.unit must not hold '|'", cp)
				}
			}
			if cell.AsOf != "" {
				if err := requireDate(cp+".as_of", cell.AsOf); err != nil {
					return err
				}
			}
			if cell.Ref != nil {
				if err := refs.use(*cell.Ref, cp+".ref"); err != nil {
					return err
				}
				if m.Columns[j].Numeric && d.opts.QuantityCarried != nil {
					v, _ := strconv.ParseFloat(cell.Value, 64)
					if !d.opts.QuantityCarried(*cell.Ref, v, cell.Unit) {
						return fmt.Errorf("%s: source %q does not carry %s %s", cp, cell.Ref.SourceEntityID, cell.Value, cell.Unit)
					}
				}
			}
		}
	}
	return refs.derived(m.DerivedFrom, true, path)
}

// ---- timeline ----

// parseAt reads a timeline `at`: a date, a UTC instant, or an interval of two of them. It returns the start.
func parseAt(s string) (time.Time, error) {
	one := func(x string) (time.Time, error) {
		if t, err := time.Parse("2006-01-02", x); err == nil && t.Format("2006-01-02") == x {
			return t, nil
		}
		if t, err := time.Parse("2006-01-02T15:04Z", x); err == nil && t.Format("2006-01-02T15:04Z") == x {
			return t, nil
		}
		return time.Time{}, fmt.Errorf("%q is not a date (YYYY-MM-DD) or a UTC instant (YYYY-MM-DDTHH:MMZ)", x)
	}
	if a, b, ok := strings.Cut(s, "/"); ok {
		start, err := one(a)
		if err != nil {
			return time.Time{}, err
		}
		end, err := one(b)
		if err != nil {
			return time.Time{}, err
		}
		if end.Before(start) {
			return time.Time{}, fmt.Errorf("the interval %q ends before it starts", s)
		}
		return start, nil
	}
	return one(s)
}

func (d *docV2) timeline(t *Timeline, path string) error {
	if err := d.claimID(path, t.ID); err != nil {
		return err
	}
	if len(t.Events) == 0 || len(t.Events) > MaxTimelineEvents {
		return fmt.Errorf("%s has %d events, from 1 to %d", path, len(t.Events), MaxTimelineEvents)
	}
	refs := d.newBlockRefs()
	var prev time.Time
	for i, e := range t.Events {
		ep := fmt.Sprintf("%s.events[%d]", path, i)
		if err := d.claimID(ep, e.ID); err != nil {
			return err
		}
		start, err := parseAt(e.At)
		if err != nil {
			return fmt.Errorf("%s.at: %w", ep, err)
		}
		if start.Before(prev) {
			return fmt.Errorf("%s.at %q is out of order: events run from the earliest to the latest", ep, e.At)
		}
		prev = start
		if err := checkPlain(ep+".text", e.Text, MaxEventRunes, false); err != nil {
			return err
		}
		if !containsString(V2EventStatuses, e.Status) {
			return fmt.Errorf("%s.status %q is not one of %s", ep, e.Status, strings.Join(V2EventStatuses, ", "))
		}
		switch {
		case e.Status == StatusForecast && e.ResolvesBy == "":
			return fmt.Errorf("%s: a forecast event needs resolves_by, the date the host closes it", ep)
		case e.Status != StatusForecast && e.ResolvesBy != "":
			return fmt.Errorf("%s.resolves_by belongs to a forecast event only", ep)
		case e.ResolvesBy != "":
			if err := requireDate(ep+".resolves_by", e.ResolvesBy); err != nil {
				return err
			}
			if rb, _ := time.Parse("2006-01-02", e.ResolvesBy); rb.Before(start.Truncate(24 * time.Hour)) {
				return fmt.Errorf("%s.resolves_by %q is before the event it resolves", ep, e.ResolvesBy)
			}
		}
		if len(e.Refs) == 0 || len(e.Refs) > MaxClaimRefs {
			return fmt.Errorf("%s.refs has %d entries, from 1 to %d", ep, len(e.Refs), MaxClaimRefs)
		}
		for j, ref := range e.Refs {
			if err := refs.use(ref, fmt.Sprintf("%s.refs[%d]", ep, j)); err != nil {
				return err
			}
		}
	}
	return refs.derived(t.DerivedFrom, true, path)
}

// ---- clip, figure, changed, frame ----

func (d *docV2) clip(c *Clip, path string) error {
	if err := d.claimID(path, c.ID); err != nil {
		return err
	}
	refs := d.newBlockRefs()
	if err := refs.use(c.Source, path+".source"); err != nil {
		return err
	}
	if kind := d.entities[c.Source.SourceEntityID].Target.Kind; kind != "audio" && kind != "video" {
		return fmt.Errorf("%s.source must be an audio or video source entity, %q is %q", path, c.Source.SourceEntityID, kind)
	}
	if c.StartMs < 0 || c.EndMs > MaxClipMillis {
		return fmt.Errorf("%s.start_ms and end_ms must lie within 0 and %d", path, MaxClipMillis)
	}
	if c.EndMs <= c.StartMs {
		return fmt.Errorf("%s.end_ms %d must be after start_ms %d", path, c.EndMs, c.StartMs)
	}
	if len(c.Fingerprint) > MaxFingerprint || !fingerprintRe.MatchString(c.Fingerprint) {
		return fmt.Errorf("%s.fingerprint must be 16 to %d characters of base64 or base64url", path, MaxFingerprint)
	}
	if err := checkPlain(path+".caption", c.Caption, MaxCaptionRunes, false); err != nil {
		return err
	}
	return refs.derived(c.DerivedFrom, true, path)
}

func (d *docV2) figure(f *Figure, path string) error {
	if err := d.claimID(path, f.ID); err != nil {
		return err
	}
	if !digestPattern.MatchString(f.Image) && !(filesPathRe.MatchString(f.Image) && !strings.Contains(f.Image, "..") && !strings.Contains(f.Image, "//") && !strings.HasSuffix(f.Image, "/")) {
		return fmt.Errorf("%s.image must be a sha256 digest or a relative Files path, never a URL", path)
	}
	if err := checkPlain(path+".caption", f.Caption, MaxCaptionRunes, false); err != nil {
		return err
	}
	if err := checkPlain(path+".alt", f.Alt, MaxAltRunes, false); err != nil {
		return err
	}
	refs := d.newBlockRefs()
	if err := refs.use(f.Ref, path+".ref"); err != nil {
		return err
	}
	return refs.derived(f.DerivedFrom, true, path)
}

func (d *docV2) changed(c *Changed, path string) error {
	if err := d.claimID(path, c.ID); err != nil {
		return err
	}
	if err := checkID(path+".since", c.Since); err != nil {
		return err
	}
	seen := map[string]string{}
	for _, g := range []struct {
		name string
		list []string
	}{{"added", c.Added}, {"retired", c.Retired}, {"reworded", c.Reworded}} {
		if len(g.list) > MaxChangedIDs {
			return fmt.Errorf("%s.%s has %d ids, at most %d", path, g.name, len(g.list), MaxChangedIDs)
		}
		for i, id := range g.list {
			if err := checkID(fmt.Sprintf("%s.%s[%d]", path, g.name, i), id); err != nil {
				return err
			}
			if where, dup := seen[id]; dup {
				return fmt.Errorf("%s: id %q is named in %s and in %s: a block, row or event is added, retired or reworded, never two of them", path, id, where, g.name)
			}
			seen[id] = g.name
		}
	}
	return nil
}

func (d *docV2) frame(f *Frame, path string) error {
	if err := d.claimID(path, f.ID); err != nil {
		return err
	}
	if err := checkPlain(path+".text", f.Text, MaxFrameRunes, false); err != nil {
		return err
	}
	if n := countWords(f.Text); n > MaxFrameWords {
		return fmt.Errorf("%s.text is %d words, at most %d", path, n, MaxFrameWords)
	}
	if err := requireDate(path+".from", f.From); err != nil {
		return err
	}
	if err := requireDate(path+".to", f.To); err != nil {
		return err
	}
	if f.To < f.From {
		return fmt.Errorf("%s.from %q is after to %q", path, f.From, f.To)
	}
	return d.newBlockRefs().derived(f.DerivedFrom, false, path)
}

func (d *docV2) transclusion(t *Transclusion, path string) error {
	if err := d.claimID(path, t.ID); err != nil {
		return err
	}
	if err := checkPlain(path+".quote", t.Quote, MaxTransclusionRunes, false); err != nil {
		return err
	}
	if t.Caption != "" {
		if err := checkPlain(path+".caption", t.Caption, MaxCaptionRunes, false); err != nil {
			return err
		}
	}
	refs := d.newBlockRefs()
	if err := refs.use(t.Ref, path+".ref"); err != nil {
		return err
	}
	return refs.derived(t.DerivedFrom, true, path)
}
