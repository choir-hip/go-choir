package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func prepareTextureRevisionV2(rev types.Revision) (types.Revision, string, string, error) {
	return prepareTextureRevision(rev, false)
}

type strictInitialTextKey struct{}

// WithStrictInitialText marks a context so that StartLifecycle prepares a
// user-authored plain-text initial revision with the Texture authoring rules
// (prepareTextureRevisionV2), not the owner-text rule. The HTTP handlers that
// start a Texture from text set it for a caller that is not the owner's
// browser: an empty RemoteAddr is server.GuestHostCaller's in-process marker,
// and choir.ProductAPI (the management desk) is its only producer. The
// marker is on the context, not in the request, so the start-request digest
// and command replay are unchanged. Receipt: round 2 review F1 in
// docs/problems/prompt-bar-refuses-bracketed-index-as-server-error-2026-10-22.md.
func WithStrictInitialText(ctx context.Context) context.Context {
	return context.WithValue(ctx, strictInitialTextKey{}, true)
}

type ownerLiteralHeadKey struct{}

// WithOwnerLiteralHead marks a context so that a plain-text, user-authored
// revision with no body_doc (a lifecycle head commit carrying an owner's
// literal forward, or a non-lifecycle CreateRevision from an owner file open
// or edit of an owner-literal head) is prepared as the owner's literal text,
// as the document's first revision was. A "[1]" or "Source:" line in an
// owner's uploaded PDF, note or taken article is not a citation an agent
// forgot to write as a source_ref, and the strict rule would refuse opening
// or editing such a document. WithStrictInitialText always takes precedence.
func WithOwnerLiteralHead(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownerLiteralHeadKey{}, true)
}

func ownerLiteralHead(ctx context.Context) bool {
	literal, _ := ctx.Value(ownerLiteralHeadKey{}).(bool)
	return literal
}

func prepareTextureRevisionForContext(ctx context.Context, rev types.Revision) (types.Revision, string, string, error) {
	if ownerLiteralHead(ctx) && !strictInitialText(ctx) {
		return prepareOwnerInputTextureRevisionV2(rev)
	}
	return prepareTextureRevisionV2(rev)
}

// ValidateCreateRevision validates a non-lifecycle Texture revision against
// the same preparation rules CreateRevision enforces, without writing any
// store records. Callers that create a document and its initial revision in
// two steps use this before CreateDocument so a refused revision never leaves
// an orphan document behind.
func ValidateCreateRevision(ctx context.Context, rev types.Revision) error {
	if strings.TrimSpace(rev.TrajectoryID) != "" {
		return ErrLifecycleAuthorityRequired
	}
	_, _, _, err := prepareTextureRevisionForContext(ctx, rev)
	return err
}

// IsOwnerLiteralRevision reports whether rev's body is exactly the one the
// store builds from the owner's plain text: a user-authored revision with no
// source entities whose body_doc is the single-paragraph form of its content.
func IsOwnerLiteralRevision(rev types.Revision) bool {
	if rev.AuthorKind != types.AuthorUser || len(strings.TrimSpace(string(rev.BodyDoc))) == 0 {
		return false
	}
	if raw := strings.TrimSpace(string(rev.SourceEntities)); raw != "" && raw != "[]" && raw != "null" {
		return false
	}
	derived, err := json.Marshal(userAuthoredTextStructuredTextureDoc(rev.DocID, rev.RevisionID, rev.Content))
	return err == nil && string(derived) == strings.TrimSpace(string(rev.BodyDoc))
}

func strictInitialText(ctx context.Context) bool {
	strict, _ := ctx.Value(strictInitialTextKey{}).(bool)
	return strict
}

// prepareOwnerInputTextureRevisionV2 prepares the first revision of a new
// lifecycle. When the owner authored it as plain text (no body_doc), that text
// is the owner's literal input and is not checked against the Texture
// authoring rules on text: "[1]", "sys.argv[1]", a footnote and a "Source:"
// line are the owner's words, not citations an agent forgot to write as
// source_ref nodes. A revision with a body_doc, and any revision an agent
// authors, is prepared exactly as prepareTextureRevisionV2 does. Receipt:
// docs/problems/prompt-bar-refuses-bracketed-index-as-server-error-2026-10-22.md.
func prepareOwnerInputTextureRevisionV2(rev types.Revision) (types.Revision, string, string, error) {
	return prepareTextureRevision(rev, true)
}

func prepareTextureRevision(rev types.Revision, ownerInput bool) (types.Revision, string, string, error) {
	hasBodyDoc := len(strings.TrimSpace(string(rev.BodyDoc))) > 0
	sourceEntitiesRaw := strings.TrimSpace(string(rev.SourceEntities))

	var (
		doc      texturedoc.StructuredTextureDoc
		entities []texturedoc.SourceEntity
		err      error
		// literalOwnerText is set for a plain-text owner revision of a new
		// lifecycle: the store builds its document from the owner's text.
		literalOwnerText bool
	)
	if hasBodyDoc {
		var head struct {
			Schema string `json:"schema"`
		}
		if json.Unmarshal(rev.BodyDoc, &head) == nil && texturedoc.IsTypedSchema(head.Schema) {
			return prepareTypedTextureRevision(rev, head.Schema)
		}
		doc, entities, err = decodeStructuredTextureRevision(rev.BodyDoc, rev.SourceEntities, rev.Metadata)
		if err != nil {
			return types.Revision{}, "", "", err
		}
	} else {
		if sourceEntitiesRaw != "" && sourceEntitiesRaw != "[]" && sourceEntitiesRaw != "null" {
			return types.Revision{}, "", "", fmt.Errorf("%w: source_entities require body_doc", ErrInvalidTextureRevision)
		}
		if rev.AuthorKind != types.AuthorUser {
			return types.Revision{}, "", "", fmt.Errorf("%w: body_doc is required for non-user Texture revisions", ErrInvalidTextureRevision)
		}
		doc = userAuthoredTextStructuredTextureDoc(rev.DocID, rev.RevisionID, rev.Content)
		entities = []texturedoc.SourceEntity{}
		literalOwnerText = ownerInput
	}
	if err := rejectLegacySourceSidecars(rev); err != nil {
		return types.Revision{}, "", "", err
	}

	unusedIDs := textureRevisionUnusedSourceEntityIDs(rev.Metadata)
	var projection texturedoc.Projection
	if literalOwnerText {
		projection, err = texturedoc.ProjectOwnerText(doc)
	} else {
		projection, err = texturedoc.Project(doc, entities, unusedIDs...)
	}
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: %v", ErrInvalidTextureRevision, err)
	}
	if hasBodyDoc && strings.TrimSpace(rev.Content) != "" && rev.Content != projection.Text {
		return types.Revision{}, "", "", fmt.Errorf("%w: content must match derived body_doc projection", ErrInvalidTextureRevision)
	}
	rev.Content = projection.Text

	bodyDocJSON, err := json.Marshal(doc)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: marshal body_doc: %v", ErrInvalidTextureRevision, err)
	}
	sourceEntitiesJSON, err := json.Marshal(entities)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: marshal source_entities: %v", ErrInvalidTextureRevision, err)
	}
	rev.BodyDoc = json.RawMessage(bodyDocJSON)
	if len(entities) > 0 {
		rev.SourceEntities = json.RawMessage(sourceEntitiesJSON)
	} else {
		rev.SourceEntities = nil
	}
	return rev, string(bodyDocJSON), string(sourceEntitiesJSON), nil
}

func prepareTypedTextureRevision(rev types.Revision, schema string) (types.Revision, string, string, error) {
	typedDoc, err := texturedoc.ParseTyped(rev.BodyDoc)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: body_doc must be valid %s JSON: %v", ErrInvalidTextureRevision, schema, err)
	}
	var entities []texturedoc.SourceEntity
	sourceEntitiesText := strings.TrimSpace(string(rev.SourceEntities))
	if sourceEntitiesText == "" || sourceEntitiesText == "null" {
		entities = []texturedoc.SourceEntity{}
	} else if err := json.Unmarshal(rev.SourceEntities, &entities); err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: source_entities must be a valid SourceEntity array: %v", ErrInvalidTextureRevision, err)
	}
	unusedIDs := textureRevisionUnusedSourceEntityIDs(rev.Metadata)
	if err := texturedoc.ValidateTyped(typedDoc, entities, unusedIDs...); err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: %v", ErrInvalidTextureRevision, err)
	}
	if err := rejectLegacySourceSidecars(rev); err != nil {
		return types.Revision{}, "", "", err
	}
	ownerProj, err := texturedoc.ProjectTyped(typedDoc, entities, texturedoc.ProjectOptions{}, unusedIDs...)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: %v", ErrInvalidTextureRevision, err)
	}
	pubProj, err := texturedoc.ProjectTyped(typedDoc, entities, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic}, unusedIDs...)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: %v", ErrInvalidTextureRevision, err)
	}
	if strings.TrimSpace(rev.Content) != "" && rev.Content != ownerProj.Text && rev.Content != pubProj.Text {
		return types.Revision{}, "", "", fmt.Errorf("%w: content must match derived body_doc projection", ErrInvalidTextureRevision)
	}
	rev.Content = ownerProj.Text

	bodyDocJSON, err := json.Marshal(typedDoc)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: marshal body_doc: %v", ErrInvalidTextureRevision, err)
	}
	if _, err := texturedoc.ParseTyped(bodyDocJSON); err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: canonical body_doc exceeds typed limits: %v", ErrInvalidTextureRevision, err)
	}
	sourceEntitiesJSON, err := json.Marshal(entities)
	if err != nil {
		return types.Revision{}, "", "", fmt.Errorf("%w: marshal source_entities: %v", ErrInvalidTextureRevision, err)
	}
	rev.BodyDoc = json.RawMessage(bodyDocJSON)
	if len(entities) > 0 {
		rev.SourceEntities = json.RawMessage(sourceEntitiesJSON)
	} else {
		rev.SourceEntities = nil
	}
	return rev, string(bodyDocJSON), string(sourceEntitiesJSON), nil
}

func decodeStructuredTextureRevision(bodyDocRaw, sourceEntitiesRaw json.RawMessage, metadataRaw ...json.RawMessage) (texturedoc.StructuredTextureDoc, []texturedoc.SourceEntity, error) {
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(bodyDocRaw, &doc); err != nil {
		return texturedoc.StructuredTextureDoc{}, nil, fmt.Errorf("%w: body_doc must be valid StructuredTextureDoc JSON: %v", ErrInvalidTextureRevision, err)
	}

	var entities []texturedoc.SourceEntity
	sourceEntitiesText := strings.TrimSpace(string(sourceEntitiesRaw))
	if sourceEntitiesText == "" || sourceEntitiesText == "null" {
		entities = []texturedoc.SourceEntity{}
	} else if err := json.Unmarshal(sourceEntitiesRaw, &entities); err != nil {
		return texturedoc.StructuredTextureDoc{}, nil, fmt.Errorf("%w: source_entities must be a valid SourceEntity array: %v", ErrInvalidTextureRevision, err)
	}

	var unusedIDs []string
	if len(metadataRaw) > 0 {
		unusedIDs = textureRevisionUnusedSourceEntityIDs(metadataRaw[0])
	}
	if err := texturedoc.Validate(doc, entities, unusedIDs...); err != nil {
		return texturedoc.StructuredTextureDoc{}, nil, fmt.Errorf("%w: %v", ErrInvalidTextureRevision, err)
	}
	return doc, entities, nil
}

// textureRevisionUnusedSourceEntityIDs reads the unused_source_entity_ids list
// from revision metadata so the tri-state source invariant round-trips through
// the store's v2 revision preparation.
func textureRevisionUnusedSourceEntityIDs(metadataRaw json.RawMessage) []string {
	if len(strings.TrimSpace(string(metadataRaw))) == 0 {
		return nil
	}
	var meta map[string]any
	if err := json.Unmarshal(metadataRaw, &meta); err != nil {
		return nil
	}
	value, ok := meta["unused_source_entity_ids"]
	if !ok {
		return nil
	}
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func rejectLegacySourceSidecars(rev types.Revision) error {
	if rawJSONCarriesData(rev.Citations, "[]") {
		return fmt.Errorf("%w: citations_json is legacy source identity; use body_doc source_ref nodes plus top-level source_entities", ErrInvalidTextureRevision)
	}
	metadata := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(rev.Metadata))) > 0 {
		if err := json.Unmarshal(rev.Metadata, &metadata); err != nil {
			return fmt.Errorf("%w: metadata must be a JSON object: %v", ErrInvalidTextureRevision, err)
		}
	}
	for _, key := range legacySourceSidecarMetadataKeys {
		raw, ok := metadata[key]
		if !ok || !rawJSONCarriesData(raw, "{}") {
			continue
		}
		return fmt.Errorf("%w: metadata.%s is legacy source identity; use body_doc source_ref nodes plus top-level source_entities", ErrInvalidTextureRevision, key)
	}
	return nil
}

var legacySourceSidecarMetadataKeys = []string{
	"source_entities",
	"media_source_refs",
	"source_gaps",
	"source_repair_resolutions",
	"source_attachment_manifest",
	"source_ref_normalization",
}

func rawJSONCarriesData(raw json.RawMessage, emptyObjectDefault string) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false
	}
	if trimmed == "[]" || trimmed == "{}" || trimmed == emptyObjectDefault {
		return false
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return true
	}
	switch typed := value.(type) {
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	default:
		return true
	}
}

func userAuthoredTextStructuredTextureDoc(docID, revisionID, content string) texturedoc.StructuredTextureDoc {
	docNodeID := stableStructuredNodeID("doc", docID, revisionID, "root")
	paragraphID := stableStructuredNodeID("p", docID, revisionID, "0")
	return texturedoc.StructuredTextureDoc{
		Schema: texturedoc.SchemaV1,
		Doc: texturedoc.Node{
			Type:  "doc",
			Attrs: map[string]any{"id": docNodeID},
			Content: []texturedoc.Node{{
				Type:    "paragraph",
				Attrs:   map[string]any{"id": paragraphID},
				Content: plainTextInlineNodes(content),
			}},
		},
	}
}

func plainTextInlineNodes(content string) []texturedoc.Node {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	if content == "" {
		return nil
	}
	parts := strings.Split(content, "\n")
	nodes := make([]texturedoc.Node, 0, len(parts)*2-1)
	for i, part := range parts {
		if i > 0 {
			nodes = append(nodes, texturedoc.Node{Type: "hard_break"})
		}
		if part != "" {
			nodes = append(nodes, texturedoc.Node{Type: "text", Text: part})
		}
	}
	return nodes
}

func stableStructuredNodeID(prefix, docID, revisionID, suffix string) string {
	parts := []string{strings.TrimSpace(prefix), strings.TrimSpace(docID), strings.TrimSpace(revisionID), strings.TrimSpace(suffix)}
	for i, part := range parts {
		if part == "" {
			parts[i] = "unknown"
		}
	}
	return strings.Join(parts, "-")
}
