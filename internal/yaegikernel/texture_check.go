package yaegikernel

import (
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// TextureCheckPayload is ActionTextureCheck's request: the candidate Write
// script (K19 T2, choir.CheckWrite) or a choir.texture_doc.v2 body document
// with its source entities (K19 T5, choir.CheckWriteV2 / choir.CheckWrite's
// v2 envelope). Exactly one form is set.
type TextureCheckPayload struct {
	Edits          string `json:"edits,omitempty"`
	BodyDoc        string `json:"body_doc,omitempty"`
	SourceEntities string `json:"source_entities,omitempty"`
}

// TextureCheckResult is the host's read-only verdict for a candidate Texture
// Write, returned inside the cell. Refusals are what choir.Write would refuse
// (the commit's own validator, in order); Dropped lists citations the edit
// would drop; Outlets, LinkOnlyOutlets and PublishHold preview the publish
// gate for a publish-auto story; word fields are the body word change. For a
// v2 document Content and PublicContent are the server's ProjectV2 text
// projection (full and D1 public view).
type TextureCheckResult struct {
	BaseRevisionID  string                         `json:"base_revision_id,omitempty"`
	Refused         bool                           `json:"refused"`
	Refusals        []string                       `json:"refusals,omitempty"`
	Dropped         []texturewrite.DroppedCitation `json:"dropped,omitempty"`
	Outlets         []string                       `json:"outlets,omitempty"`
	LinkOnlyOutlets []string                       `json:"link_only_outlets,omitempty"`
	PublishHold     string                         `json:"publish_hold,omitempty"`
	BaseWords       int                            `json:"base_words"`
	NextWords       int                            `json:"next_words"`
	WordDelta       int                            `json:"word_delta"`
	Content         string                         `json:"content,omitempty"`
	PublicContent   string                         `json:"public_content,omitempty"`
}

// CheckWrite checks a candidate Write script against the commit's exact
// Texture validator in the cell, read-only: it stages no intent and mutates
// no document or store state. A refusal is in the result (Refusals), not an
// error, so the cell can fix the script and call choir.Write in the same turn.
// For a choir.texture_doc.v2 document (a bare v2 document JSON, or the
// envelope {"body_doc": {...}, "source_entities": [...]}) it runs the same
// ValidateV2 + ProjectV2 the commit reducer runs.
func (s *ChoirScope) CheckWrite(edits string) (TextureCheckResult, error) {
	if s == nil || !s.deskModule("CheckWrite") {
		return TextureCheckResult{}, fmt.Errorf("choir: CheckWrite is not part of this desk's surface")
	}
	if bodyDoc, entities, ok, err := textureV2CheckEnvelope(edits); err != nil {
		return TextureCheckResult{}, err
	} else if ok {
		if !s.deskModule("CheckWriteV2") && !s.deskModule("CheckWrite") {
			return TextureCheckResult{}, fmt.Errorf("choir: CheckWrite is not part of this desk's surface")
		}
		return s.CheckWriteV2(bodyDoc, entities)
	}
	if s.doc == nil || strings.TrimSpace(s.doc.RevisionID) == "" {
		return TextureCheckResult{}, fmt.Errorf("choir: CheckWrite has no bound document in this cell")
	}
	var out TextureCheckResult
	if err := s.call(ActionTextureCheck, TextureCheckPayload{Edits: edits}, &out); err != nil {
		return TextureCheckResult{}, err
	}
	return out, nil
}
