package texturewrite

// The Write script compiled to choir.texture_doc.v2
// (docs/design/one-write-verb-for-exact-textures-2026-12-23.md, steps 1 and
// 2). Nothing in production calls this yet. It is prose only: a v2 prose block
// is the v1 node, so the parser, the inline scanner, the quote check, the
// reconcile and the citation carry are v1's own.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// NoV2Form is one block of a v1 document that choir.texture_doc.v2 cannot hold
// as it is. Alias is empty for the document itself.
type NoV2Form struct {
	Alias  string
	ID     string
	Kind   string
	Reason string
}

// NoV2Forms is every block ConvertV1 refused.
type NoV2Forms []NoV2Form

func (f NoV2Forms) Error() string {
	parts := make([]string, len(f))
	for i, n := range f {
		name := "the document"
		if n.Alias != "" {
			name = fmt.Sprintf("block %s (%s %s)", n.Alias, n.Kind, n.ID)
		}
		parts[i] = name + " has no choir.texture_doc.v2 form: " + n.Reason
	}
	return strings.Join(parts, "; ")
}

// ConvertV1 is a v1 document as v2: the same blocks, byte for byte, under the
// v2 schema. It refuses, naming every such block, anything v2 cannot hold;
// nothing is dropped or rewritten.
func ConvertV1(doc texturedoc.StructuredTextureDoc, entities []texturedoc.SourceEntity, unusedSourceEntityIDs ...string) (texturedoc.DocV2, error) {
	whole := func(format string, args ...any) (texturedoc.DocV2, error) {
		return texturedoc.DocV2{}, NoV2Forms{{Reason: fmt.Sprintf(format, args...)}}
	}
	if doc.Schema != texturedoc.SchemaV1 {
		return whole("schema %q is not %q", doc.Schema, texturedoc.SchemaV1)
	}
	if doc.Doc.Text != "" || len(doc.Doc.Marks) != 0 {
		return whole("the root node carries text or marks")
	}
	for key := range doc.Doc.Attrs {
		if key != "id" {
			return whole("the root attribute %q is not part of v2", key)
		}
	}
	// The root id as stored: nodeID would trim it.
	rootID, _ := doc.Doc.Attrs["id"].(string)
	out := texturedoc.DocV2{Schema: texturedoc.SchemaV2, Doc: texturedoc.RootV2{Type: doc.Doc.Type, Attrs: texturedoc.RootAttrs{ID: rootID}}}
	var refusals NoV2Forms
	known := entitiesByID(entities)
	for i := range doc.Doc.Content {
		n := doc.Doc.Content[i]
		if reason := noV2Form(n, known); reason != "" {
			refusals = append(refusals, NoV2Form{Alias: "b" + strconv.Itoa(i+1), ID: nodeID(n), Kind: n.Type, Reason: reason})
		}
		out.Doc.Content = append(out.Doc.Content, texturedoc.BlockV2{Prose: &n})
	}
	if len(refusals) > 0 {
		return texturedoc.DocV2{}, refusals
	}
	if err := texturedoc.ValidateV2(out, entities, unusedSourceEntityIDs...); err != nil {
		return whole("%v", err)
	}
	if err := texturedoc.CheckV2Wire(out); err != nil {
		return texturedoc.DocV2{}, fmt.Errorf("the document has no choir.texture_doc.v2 form: %w", err)
	}
	return out, nil
}

func entitiesByID(entities []texturedoc.SourceEntity) map[string]texturedoc.SourceEntity {
	out := make(map[string]texturedoc.SourceEntity, len(entities))
	for _, e := range entities {
		out[e.SourceEntityID] = e
	}
	return out
}

// noV2Form says why ValidateV2 cannot hold this block, or "". The verdict is
// ValidateV2's own, asked of the block alone with the sources it cites, so a
// document costs its blocks and not its blocks times its sources.
func noV2Form(n texturedoc.Node, known map[string]texturedoc.SourceEntity) string {
	one := texturedoc.DocV2{Schema: texturedoc.SchemaV2, Doc: texturedoc.RootV2{
		Type: "doc", Attrs: texturedoc.RootAttrs{ID: "one"}, Content: []texturedoc.BlockV2{{Prose: &n}},
	}}
	cited := map[string]bool{}
	citedEntities(texturedoc.BlockV2{Prose: &n}, cited)
	var entities []texturedoc.SourceEntity
	var ids []string
	for id := range cited {
		if e, ok := known[id]; ok {
			entities, ids = append(entities, e), append(ids, id)
		}
	}
	if err := texturedoc.ValidateV2(one, entities, ids...); err != nil {
		return err.Error()
	}
	return ""
}

// V2Block is one block of a v2 document as the script addresses it. Text is
// what to write to keep it; Fixed, when set, says why the script can keep,
// move or delete the block but not rewrite it.
type V2Block struct {
	Block
	Fixed string `json:"fixed,omitempty"`
}

// V2Blocks lists a v2 document's blocks in the Write grammar. A typed block
// has no script form yet: it shows as a read-only line.
func V2Blocks(doc texturedoc.DocV2) []V2Block {
	base := v2Base(doc)
	out := make([]V2Block, len(base))
	for i, b := range base {
		fixed := ""
		if slices.Contains(texturedoc.V2BlockKinds, b.Kind) {
			fixed = "a typed block has no script form yet"
		} else {
			fixed = fixedReason(b)
		}
		b.Text = escapeDirectives(b.Text)
		out[i] = V2Block{Block: b, Fixed: fixed}
	}
	return out
}

// v2Base is the document as the v1 materializer reads it: a prose block is its
// node, a typed block a stand-in holding its kind and id.
func v2Base(doc texturedoc.DocV2) []Block {
	out := make([]Block, len(doc.Doc.Content))
	for i, b := range doc.Doc.Content {
		alias := "b" + strconv.Itoa(i+1)
		if b.Prose != nil {
			out[i] = Block{Alias: alias, ID: b.ID(), Kind: b.Prose.Type, Text: renderBlock(*b.Prose), Node: *b.Prose}
			continue
		}
		out[i] = Block{Alias: alias, ID: b.ID(), Kind: b.Kind(), Text: "[" + b.Kind() + " block " + b.ID() + ": typed, read-only]",
			Node: texturedoc.Node{Type: b.Kind(), Attrs: map[string]any{"id": b.ID()}}}
	}
	return out
}

var directiveLineRE = regexp.MustCompile(`(?m)^@[A-Za-z]`)

// escapeDirectives writes a text line that starts like a directive as \@, which
// parse reads back as @.
func escapeDirectives(text string) string {
	return directiveLineRE.ReplaceAllStringFunc(text, func(m string) string { return `\` + m })
}

// InputV2 is one Write against a v2 document. The fields are Input's.
type InputV2 struct {
	OwnerID, DocID, Seed string
	Base                 texturedoc.DocV2
	Entities             []texturedoc.SourceEntity
	// Unused are the base's mark_source_unused entities.
	Unused   []string
	Script   string
	Handles  map[string]Source
	Resolver CaptureSource
	Media    Media
}

// ResultV2 is the next v2 document and its text.
type ResultV2 struct {
	Doc        texturedoc.DocV2
	Entities   []texturedoc.SourceEntity
	Projection texturedoc.Projection
	Dropped    []DroppedCitation
	Ops        int
}

// ApplyV2 materializes a Write over a v2 document. Every result passes
// ValidateV2; every refusal is an Errors of line-located refusals.
//
// Unlike Apply it never rewrites a block no directive names: stored
// whole-capture embeds stay.
func ApplyV2(ctx context.Context, in InputV2) (ResultV2, error) {
	if err := texturedoc.ValidateTyped(in.Base, in.Entities, in.Unused...); err != nil {
		return ResultV2{}, Errors{{Line: 1, Msg: "the base is not a valid typed document: " + err.Error()}}
	}
	base := v2Base(in.Base)
	typed := map[string]texturedoc.BlockV2{}
	var nested []string
	for _, b := range in.Base.Doc.Content {
		if b.Prose == nil {
			typed[b.ID()] = b
			walkJSON(b, func(key, value string) {
				if key == "id" {
					nested = append(nested, value)
				}
			})
		}
	}
	w, ops, content, err := plan(ctx, Input{
		OwnerID: in.OwnerID, DocID: in.DocID, Seed: in.Seed, Entities: in.Entities, Script: in.Script,
		Handles: in.Handles, Resolver: in.Resolver, Media: in.Media,
	}, base, refuseTypedTargets, nested...)
	if err != nil {
		return ResultV2{}, err
	}
	if err := keepEmbedBlocks(base, content, ops[0].Line); err != nil {
		return ResultV2{}, err
	}
	if err := keepFixedBlocks(base, content, ops); err != nil {
		return ResultV2{}, err
	}
	if len(content) == 0 {
		return ResultV2{}, Errors{{Line: ops[0].Line, Msg: "the Write leaves the document empty; a document keeps at least one block"}}
	}
	schema := in.Base.Schema
	if !texturedoc.IsTypedSchema(schema) {
		schema = texturedoc.SchemaV2
	}
	doc := texturedoc.DocV2{Schema: schema, Doc: texturedoc.RootV2{Type: in.Base.Doc.Type, Attrs: in.Base.Doc.Attrs}}
	used := map[string]bool{}
	unchanged := map[string]bool{}
	for _, b := range base {
		unchanged[jsonOf(b.Node)] = true
	}
	var errs Errors
	known := w.entities
	for i, n := range content {
		block, isTyped := typed[nodeID(n)]
		if !isTyped || n.Type != block.Kind() {
			node := n
			block = texturedoc.BlockV2{Prose: &node}
			if !unchanged[jsonOf(n)] {
				if reason := noV2Form(n, known); reason != "" {
					errs.add(w.lineOf(n, ops[0].Line), "the new block b%d (%s) has no choir.texture_doc.v2 form: %s", i+1, n.Type, reason)
				}
			}
		}
		citedEntities(block, used)
		doc.Doc.Content = append(doc.Doc.Content, block)
	}
	if len(errs) > 0 {
		return ResultV2{}, errs.sorted()
	}
	entities := w.orderedEntities(used)
	projection, perr := texturedoc.ProjectTyped(doc, entities, texturedoc.ProjectOptions{})
	if perr != nil {
		return ResultV2{}, Errors{{Line: ops[0].Line, Msg: "the result is not a valid document: " + perr.Error()}}
	}
	if err := texturedoc.CheckTypedWire(doc); err != nil {
		return ResultV2{}, Errors{{Line: ops[0].Line, Msg: "the result cannot be stored: " + err.Error(), Cause: err}}
	}
	return ResultV2{Doc: doc, Entities: entities, Projection: projection, Dropped: w.dropped, Ops: len(ops)}, nil
}

// citedEntities adds every source a block names, in a source_ref node or in a
// typed block's refs.
func citedEntities(b texturedoc.BlockV2, used map[string]bool) {
	walkJSON(b, func(key, value string) {
		if key == "source_entity_id" {
			used[strings.TrimSpace(value)] = true
		}
	})
}

// walkJSON calls f on every string field of v's JSON form, at any depth.
func walkJSON(v any, f func(key, value string)) {
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if s, ok := c.(string); ok {
					f(k, s)
				}
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	var decoded any
	if json.Unmarshal([]byte(jsonOf(v)), &decoded) == nil {
		walk(decoded)
	}
}

func jsonOf(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "unencodable: " + err.Error()
	}
	return string(raw)
}

// rewritten maps each base alias an op rewrites (not one it deletes or moves)
// to the line of that op.
func rewritten(base []Block, ops []Op) map[string]Op {
	index := map[string]int{}
	for i, b := range base {
		index[b.Alias] = i
	}
	out := map[string]Op{}
	for _, op := range ops {
		switch op.Kind {
		case OpReplace:
			for _, t := range op.Targets {
				out[t] = op
			}
		case OpSection:
			for _, b := range sectionSpan(base, index[op.Targets[0]]) {
				out[b.Alias] = op
			}
		case OpAll:
			for _, b := range base {
				out[b.Alias] = op
			}
		}
	}
	return out
}

// refuseTypedTargets refuses every directive that names a typed block or whose
// span holds one. An @insert or @move may still be placed beside it.
func refuseTypedTargets(base []Block, ops []Op, errs *Errors) {
	over := rewritten(base, ops)
	for _, op := range ops {
		if op.Kind == OpDelete || op.Kind == OpMove {
			for _, t := range op.Targets {
				over[t] = op
			}
		}
	}
	for _, b := range base {
		if op, ok := over[b.Alias]; ok && slices.Contains(texturedoc.V2BlockKinds, b.Kind) {
			errs.add(op.Line, "@%s reaches %s, a typed %s block, which the Write script cannot change yet; name only the prose blocks around it", op.Kind, b.Alias, b.Kind)
		}
	}
}

// keepFixedBlocks refuses a rewrite that would lose what the script cannot
// write: each such block in a rewritten span comes out exactly as it was.
// @delete, which says so, still removes one, and naming an empty paragraph to
// fill it loses nothing.
func keepFixedBlocks(base []Block, content []texturedoc.Node, ops []Op) error {
	over := rewritten(base, ops)
	after := map[string]bool{}
	for _, n := range content {
		after[jsonOf(n)] = true
	}
	var errs Errors
	for _, b := range base {
		op, ok := over[b.Alias]
		if !ok || after[jsonOf(b.Node)] || (op.Kind == OpReplace && len(op.Targets) == 1 && emptyParagraph(b.Node)) {
			continue
		}
		if reason := fixedReason(b); reason != "" {
			errs.add(op.Line, "@%s would lose %s (%s): %s. Keep it exactly as shown, or remove it with @delete and write new blocks with @insert", op.Kind, b.Alias, b.Kind, reason)
		}
	}
	if len(errs) > 0 {
		return errs.sorted()
	}
	return nil
}

// emptyParagraph is a paragraph with nothing to lose: no citation, no line
// break, no words.
func emptyParagraph(n texturedoc.Node) bool {
	return n.Type == "paragraph" && len(sourceRefs(n)) == 0 && strings.TrimSpace(plainText(n)) == "" &&
		!holdsBreak(n)
}

func holdsBreak(n texturedoc.Node) bool {
	return slices.ContainsFunc(n.Content, func(c texturedoc.Node) bool { return c.Type == "hard_break" })
}

// fixedReason says why the script cannot write this prose block, or "": its
// rendered text is parsed and built again, and must give the same block, ids
// and whitespace aside. An evidence embed is keepEmbedBlocks's to hold.
func fixedReason(b Block) string {
	var errs Errors
	ops := parse("@replace b1\n"+escapeDirectives(b.Text), &errs)
	if len(errs) > 0 || len(ops) != 1 || len(ops[0].Body) != 1 || normalizeText(bodyText(ops[0].Body[0])) != normalizeText(b.Text) {
		if strings.TrimSpace(b.Text) == "" && holdsBreak(b.Node) {
			return lossName(b.Node) // nothing but line breaks
		}
		return "it has no script form (its text does not read back as one block)"
	}
	w := &writer{errs: &errs, ids: map[string]bool{}, entities: map[string]texturedoc.SourceEntity{}}
	w.base = []Block{b}
	w.indexBase()
	body := ops[0].Body[0]
	if spec := body.Embed; spec != nil {
		if m := digestRefRE.FindStringSubmatch(spec.Ref); m != nil {
			spec.Digest = m[1]
		}
	}
	// A {{ref}} names an entity by id; the block alone is enough to know them.
	for _, r := range sourceRefs(b.Node) {
		w.entities[stringAttr(r, "source_entity_id")] = texturedoc.SourceEntity{}
	}
	again := w.node(body, "")
	// A citation record the rewrite would take from another copy is not a loss.
	if len(errs) == 0 && jsonOf(skeleton(again)) == jsonOf(skeleton(w.takeReuse(b.Node))) {
		return ""
	}
	return lossName(b.Node)
}

// lossName names what a block holds that its script form does not.
func lossName(n texturedoc.Node) string {
	var breaks, nested bool
	var walk func(texturedoc.Node, int)
	walk = func(n texturedoc.Node, depth int) {
		breaks = breaks || n.Type == "hard_break"
		nested = nested || ((n.Type == "list_item" || n.Type == "blockquote") && (len(n.Content) != 1 || n.Content[0].Type != "paragraph"))
		for _, c := range n.Content {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	switch {
	case n.Type == "embed" && n.Attrs["kind"] == texturedoc.EmbedKindCapsuleEvidence:
		return "it is evidence, which stays as written"
	case nested:
		return "it nests blocks (a list in a list, or a second paragraph)"
	case breaks:
		return "it holds line breaks"
	case n.Type == "embed":
		return "it records details its token does not carry, such as a picture's size"
	}
	return "its stored formatting is more than the script can write"
}

// skeleton is a block with what a rewrite may change freely taken out: ids,
// how a text run is split, edge and repeated whitespace, and a file card's
// media type, which the computer's Files give.
func skeleton(n texturedoc.Node) texturedoc.Node {
	out := n
	out.Attrs = copyAttrs(n.Attrs)
	delete(out.Attrs, "id")
	if n.Type == "ordered_list" {
		out.Attrs["start"] = max(intAttr(n, "start"), 1)
	}
	if target, ok := out.Attrs["target"].(map[string]any); ok {
		target = copyAttrs(target)
		delete(target, "mime")
		out.Attrs["target"] = target
	}
	if len(out.Attrs) == 0 {
		out.Attrs = nil
	}
	out.Content = nil
	for _, c := range n.Content {
		c = skeleton(c)
		if k := len(out.Content) - 1; n.Type != "code_block" && k >= 0 && c.Type == "text" && out.Content[k].Type == "text" && sameMarks(nodeMarks(c), nodeMarks(out.Content[k])) {
			out.Content[k].Text += c.Text
			continue
		}
		out.Content = append(out.Content, c)
	}
	// A code block's text nodes are its lines, joined by newlines wherever it is
	// read.
	if n.Type == "code_block" && len(n.Content) > 0 {
		lines := make([]string, len(n.Content))
		for i, c := range n.Content {
			lines[i] = c.Text
		}
		out.Content = []texturedoc.Node{{Type: "text", Text: strings.Join(lines, "\n")}}
		return out
	}
	if n.Type == "paragraph" || n.Type == "heading" {
		for i := range out.Content {
			c := &out.Content[i]
			if c.Type != "text" {
				continue
			}
			text := spaceRunRE.ReplaceAllString(c.Text, " ")
			if i == 0 {
				text = strings.TrimLeft(text, " ")
			}
			if i == len(out.Content)-1 {
				text = strings.TrimRight(text, " ")
			}
			c.Text = text
		}
	}
	return out
}

var spaceRunRE = regexp.MustCompile(`\s+`)
