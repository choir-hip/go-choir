package yaegikernel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// K19 T5: the recursive beat.spawn RLM and the live choir.texture_doc.v2/v4
// authoring surface. A beat (or front) holds beat.spawn (BeatSpawn) and
// beat.index (WriteV2), plus doc.read (CheckWrite / CheckWriteV2). Its cells
// author only their own beat index Texture; the reducer validates the same
// v2/v4 document with the same texturedoc.ValidateTyped + ProjectTyped and
// refuses any other subject.

// BeatSpawnRequest is the typed spec choir.BeatSpawn takes (a JSON string, or
// any value that marshals to this shape). A cell can name the child and ask
// for a narrower grant set; the reducer refuses any grant its parent beat or
// front lacks, research's grants, and a child past MaxBeatRLMDepth.
type BeatSpawnRequest struct {
	// Parent is the parent beat subject (a beat slug or desk:newsroom:beat:
	// id). Empty means the calling beat's own subject.
	Parent string `json:"parent,omitempty"`
	// Slug is the child beat's slug (bare, or composed under Parent). Its
	// depth is bounded by MaxBeatRLMDepth.
	Slug string `json:"slug"`
	// Label is the child beat's human-readable label.
	Label string `json:"label,omitempty"`
	// TopicEntities and TopicTags carry the child's sparse-beat topics.
	TopicEntities []string `json:"topic_entities,omitempty"`
	TopicTags     []string `json:"topic_tags,omitempty"`
	// Grants optionally narrows the child further. Empty inherits the beat
	// manifest grants; every named grant must be held by the parent.
	Grants []string `json:"grants,omitempty"`
}

// MaxBeatRLMDepth is the deepest beat/sub-beat slug (a/b/c/d): four segments,
// matching worldmachine.NormalizeBeatSlug's bound. A beat grants beat.spawn to
// itself recursively, and this bound is what stops the recursion.
const MaxBeatRLMDepth = 4

// CheckWriteV2 checks a choir.texture_doc.v2 or choir.texture_doc.v4 body
// document and its source entities through the host's read-only
// ActionTextureCheck, which runs texturedoc.ValidateTyped + ProjectTyped (the
// same validator and projection the commit reducer runs). It stages no intent
// and mutates nothing. A refusal is in TextureCheckResult.Refusals, not a
// transport error.
func (s *ChoirScope) CheckWriteV2(bodyDoc, sourceEntities string) (TextureCheckResult, error) {
	if s == nil || !s.deskModule("CheckWriteV2") {
		return TextureCheckResult{}, fmt.Errorf("choir: CheckWriteV2 is not part of this desk's surface")
	}
	if strings.TrimSpace(bodyDoc) == "" {
		return TextureCheckResult{}, fmt.Errorf("choir: CheckWriteV2 needs a choir.texture_doc.v2 or choir.texture_doc.v4 body document")
	}
	if strings.TrimSpace(sourceEntities) == "" {
		sourceEntities = "[]"
	}
	var out TextureCheckResult
	if err := s.call(ActionTextureCheck, TextureCheckPayload{BodyDoc: bodyDoc, SourceEntities: sourceEntities}, &out); err != nil {
		return TextureCheckResult{}, err
	}
	return out, nil
}

// WriteV2 stages the cell's choir.texture_doc.v2 or choir.texture_doc.v4
// revision of its own beat index Texture (beat.index). bodyDoc is the v2/v4
// document JSON and why says what this revision does; optional sourceEntities
// is the JSON array of SourceEntity records the document's refs resolve
// against. The commit reducer runs the same texturedoc.ValidateTyped +
// ProjectTyped as choir.CheckWrite, preserves the server's text projection as
// content, and refuses any subject other than the beat's own index Texture.
// One Write or WriteV2 per cell.
func (s *ChoirScope) WriteV2(bodyDoc, why string, sourceEntities ...string) (string, error) {
	t, err := s.boundTray("write v2")
	if err != nil {
		return "", err
	}
	if s == nil || !s.deskModule("WriteV2") {
		return "", fmt.Errorf("choir: WriteV2 is not part of this desk's surface")
	}
	if strings.TrimSpace(bodyDoc) == "" {
		return "", fmt.Errorf("choir: WriteV2 refused, nothing staged: bodyDoc is required")
	}
	why = strings.TrimSpace(why)
	if why == "" {
		return "", fmt.Errorf("choir: WriteV2 refused, nothing staged: why is required")
	}
	if len(sourceEntities) > 1 {
		return "", fmt.Errorf("choir: WriteV2 refused, nothing staged: at most one sourceEntities JSON string")
	}
	entities := "[]"
	if len(sourceEntities) == 1 && strings.TrimSpace(sourceEntities[0]) != "" {
		entities = sourceEntities[0]
	}
	base := ""
	if s.doc != nil {
		base = s.doc.RevisionID
	}
	id, err := t.TextureTurn(base, func(turn *TextureTurn) error {
		switch {
		case turn.Write != nil:
			return fmt.Errorf("choir: one Write or WriteV2 per cell; put every change in one revision")
		case turn.Wait != "":
			return fmt.Errorf("choir: this cell already called Wait, which records a turn without a revision; a cell either Writes or Waits")
		}
		turn.Write = &TextureWrite{BodyDoc: bodyDoc, SourceEntities: entities, Why: why}
		return nil
	})
	if err != nil {
		t.noteWriteRefused(err.Error())
		return "", err
	}
	return id, nil
}

// BeatSpawn stages a sub-beat spawn under the calling beat (beat.spawn). spec
// is a BeatSpawnRequest (a Go map/struct or a JSON string): {"parent": ...,
// "slug": "...", "label": "...", "topic_entities": [...], "topic_tags": [...],
// "grants": [...]}. The reducer enforces the depth bound, the parent's grant
// subset and the ban on research's grants; a refused spawn commits nothing.
func (s *ChoirScope) BeatSpawn(spec any) (string, error) {
	if s == nil || !s.deskModule("BeatSpawn") {
		return "", fmt.Errorf("choir: BeatSpawn is not part of this desk's surface")
	}
	t, err := s.boundTray("beat spawn")
	if err != nil {
		return "", err
	}
	raw, err := jsonCellArg(spec)
	if err != nil {
		return "", fmt.Errorf("choir: BeatSpawn: %w", err)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("choir: BeatSpawn needs a beat spec (slug, optional parent/label/topics/grants)")
	}
	var req BeatSpawnRequest
	if strings.HasPrefix(raw, "{") {
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return "", fmt.Errorf("choir: BeatSpawn: %w", err)
		}
	} else {
		req.Slug = raw
	}
	if strings.TrimSpace(req.Slug) == "" {
		return "", fmt.Errorf("choir: BeatSpawn needs a slug")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("choir: BeatSpawn: %w", err)
	}
	return t.BeatSpawn(string(body))
}

// textureV2CheckEnvelope recognizes the v2 form choir.CheckWrite accepts: a
// bare choir.texture_doc.v2 document, or the strict envelope {"body_doc":
// <doc>, "source_entities": [...]}. ok is false for an ordinary v1 Write
// script.
func textureV2CheckEnvelope(edits string) (bodyDoc, entities string, ok bool, err error) {
	trimmed := strings.TrimSpace(edits)
	if !strings.HasPrefix(trimmed, "{") {
		return "", "", false, nil
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return "", "", false, nil // not JSON object: let the v1 grammar name the line
	}
	if raw, hasSchema := probe["schema"]; hasSchema {
		var schema string
		if json.Unmarshal(raw, &schema) != nil || (schema != "choir.texture_doc.v2" && schema != "choir.texture_doc.v4") {
			return "", "", false, nil
		}
		return trimmed, "[]", true, nil
	}
	if _, hasBody := probe["body_doc"]; !hasBody {
		return "", "", false, nil
	}
	// Strict envelope: unknown keys are refused rather than ignored.
	var env struct {
		BodyDoc        json.RawMessage `json:"body_doc"`
		SourceEntities json.RawMessage `json:"source_entities"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(trimmed)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return "", "", false, fmt.Errorf("choir: CheckWrite: v2 envelope: %w", err)
	}
	body := strings.TrimSpace(string(env.BodyDoc))
	if strings.HasPrefix(body, `"`) {
		var s string
		if err := json.Unmarshal(env.BodyDoc, &s); err == nil {
			body = s
		}
	}
	if body == "" || body == "null" {
		return "", "", false, fmt.Errorf("choir: CheckWrite: v2 envelope needs body_doc")
	}
	ents := strings.TrimSpace(string(env.SourceEntities))
	if ents == "" || ents == "null" {
		ents = "[]"
	}
	return body, ents, true, nil
}
