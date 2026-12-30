package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// textureRetireSpareReason says why retirement left a revision's source rows
// in place. The values are fixed words: they reach the console, so they never
// carry an id, a field's content or an error's text. Empty means not spared.
type textureRetireSpareReason string

const (
	textureRetireSpareKeysNotValidated  textureRetireSpareReason = "keys_not_validated"
	textureRetireSpareNullDocKey        textureRetireSpareReason = "null_doc_key"
	textureRetireSpareDocTooLarge       textureRetireSpareReason = "doc_too_large"
	textureRetireSpareRevTooLarge       textureRetireSpareReason = "rev_too_large"
	textureRetireSpareRevisionUnusable  textureRetireSpareReason = "revision_unusable"
	textureRetireSpareRevisionMetadata  textureRetireSpareReason = "revision_metadata"
	textureRetireSpareMarker            textureRetireSpareReason = "marker"
	textureRetireSpareNoRefs            textureRetireSpareReason = "no_refs"
	textureRetireSpareRefsUnreadable    textureRetireSpareReason = "refs_unreadable"
	textureRetireSpareRunIDs            textureRetireSpareReason = "run_ids"
	textureRetireSpareProjection        textureRetireSpareReason = "projection"
	textureRetireSpareRefCount          textureRetireSpareReason = "ref_count"
	textureRetireSpareRefIdentity       textureRetireSpareReason = "ref_identity"
	textureRetireSpareRefOuter          textureRetireSpareReason = "ref_outer_metadata"
	textureRetireSpareEntityCount       textureRetireSpareReason = "entity_count"
	textureRetireSpareEntityUnreadable  textureRetireSpareReason = "entity_unreadable"
	textureRetireSpareEntityOuter       textureRetireSpareReason = "entity_outer_metadata"
	textureRetireSpareReplayIDs         textureRetireSpareReason = "replay_ids"
	textureRetireSpareReplayBody        textureRetireSpareReason = "replay_body_doc"
	textureRetireSpareReplayEntities    textureRetireSpareReason = "replay_source_entities"
	textureRetireSpareRefFieldPrefix    textureRetireSpareReason = "ref_field_"
	textureRetireSpareEntityFieldPrefix textureRetireSpareReason = "entity_field_"
)

var errTextureRetireNullDocKey = errors.New("texture source set retire: NULL source_ref.doc_id key exists; failing closed")

// textureRetireSpared is one revision a pass left alone.
type textureRetireSpared struct {
	canonicalID string
	reason      textureRetireSpareReason
}

// textureRetireReplayReason names the input that made
// textureSourceSetRetireReplaySafe refuse rev. It only describes that refusal.
func textureRetireReplayReason(rev types.Revision, runID string) textureRetireSpareReason {
	bare := rev
	bare.BodyDoc, bare.SourceEntities = nil, nil
	if !textureSourceSetRetireReplaySafe(bare, runID) {
		return textureRetireSpareReplayIDs
	}
	bare.BodyDoc = rev.BodyDoc
	if !textureSourceSetRetireReplaySafe(bare, runID) {
		return textureRetireSpareReplayBody
	}
	return textureRetireSpareReplayEntities
}

// textureRetireRefFieldReason names the first field on which a stored ref
// differs from its projection. Metadata comes before the hashes and version it
// determines, so the cause is named and not its consequence.
func textureRetireRefFieldReason(stored, want TextureSourceRefGraphRecord) textureRetireSpareReason {
	field := "other"
	switch {
	case !bytes.Equal(stored.Metadata, want.Metadata):
		field = "metadata" + textureRetireMetadataKeyDiff(stored.Metadata, want.Metadata)
	case !stored.CreatedAt.Equal(want.CreatedAt):
		field = "created_at" + textureRetireTimeDiff(stored.CreatedAt, want.CreatedAt)
	case stored.ContentHash != want.ContentHash:
		field = "content_hash"
	case stored.DisplayMode != want.DisplayMode:
		field = "display_mode"
	case stored.CitationState != want.CitationState:
		field = "citation_state"
	case stored.BodyNodeID != want.BodyNodeID || stored.BodyNodePathHash != want.BodyNodePathHash:
		field = "body_node"
	case stored.OwnerID != want.OwnerID || stored.ComputerID != want.ComputerID || stored.CanonicalID != want.CanonicalID:
		field = "identity"
	case stored.DocID != want.DocID || stored.TextureRevisionID != want.TextureRevisionID:
		field = "revision"
	case stored.LegacySourceEntityID != want.LegacySourceEntityID ||
		stored.SourceEntityCanonicalID != want.SourceEntityCanonicalID || stored.SourceEntityVersionID != want.SourceEntityVersionID:
		field = "entity"
	case stored.VersionID != want.VersionID:
		field = "version"
	}
	return textureRetireSpareRefFieldPrefix + textureRetireSpareReason(field)
}

// textureRetireEntityFieldReason is textureRetireRefFieldReason for an entity.
func textureRetireEntityFieldReason(stored, want TextureSourceEntityGraphRecord) textureRetireSpareReason {
	field := "other"
	switch {
	case !bytes.Equal(stored.Metadata, want.Metadata):
		field = "metadata" + textureRetireMetadataKeyDiff(stored.Metadata, want.Metadata)
	case !bytes.Equal(stored.Body, want.Body):
		field = "body"
	case !stored.CreatedAt.Equal(want.CreatedAt):
		field = "created_at" + textureRetireTimeDiff(stored.CreatedAt, want.CreatedAt)
	case stored.ContentHash != want.ContentHash:
		field = "content_hash"
	case stored.OwnerID != want.OwnerID || stored.ComputerID != want.ComputerID || stored.CanonicalID != want.CanonicalID:
		field = "identity"
	case stored.LegacySourceEntityID != want.LegacySourceEntityID:
		field = "entity"
	case stored.VersionID != want.VersionID:
		field = "version"
	}
	return textureRetireSpareEntityFieldPrefix + textureRetireSpareReason(field)
}

// textureRetireTimeDiff separates a time that only lost precision from another
// time.
func textureRetireTimeDiff(a, b time.Time) string {
	if d := a.Sub(b); d > -time.Second && d < time.Second {
		return "_subsecond"
	}
	return ""
}

// textureRetireMetadataKeys are the keys the writers put in source graph
// metadata. A difference is named only by one of them, never by a stored key.
var textureRetireMetadataKeys = []string{
	"schema_version", "identity_key", "legacy_entity_id", "legacy_source_entity_id", "source_kind", "target",
	"display", "display_mode", "evidence", "provenance", "selectors", "reader_snapshot_status", "citation_state",
	"doc_id", "texture_doc_id", "texture_revision_id", "texture_parent_revision", "texture_parent_revision_id",
	"body_node_id", "body_node_path_hash", "source_entity_canonical_id", "source_entity_version_id",
	"computer_id", "created_run_id",
}

func textureRetireMetadataKeyDiff(stored, want json.RawMessage) string {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(stored, &a) != nil || json.Unmarshal(want, &b) != nil {
		return "_undecodable"
	}
	for _, key := range textureRetireMetadataKeys {
		if !bytes.Equal(a[key], b[key]) {
			return "_" + key
		}
	}
	return ""
}

// formatTextureRetireSpared renders the counts most frequent first.
func formatTextureRetireSpared(spared map[textureRetireSpareReason]int) string {
	if len(spared) == 0 {
		return "none"
	}
	reasons := make([]textureRetireSpareReason, 0, len(spared))
	for reason := range spared {
		reasons = append(reasons, reason)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if spared[reasons[i]] != spared[reasons[j]] {
			return spared[reasons[i]] > spared[reasons[j]]
		}
		return reasons[i] < reasons[j]
	})
	parts := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		parts = append(parts, fmt.Sprintf("%s:%d", reason, spared[reason]))
	}
	return strings.Join(parts, ",")
}
