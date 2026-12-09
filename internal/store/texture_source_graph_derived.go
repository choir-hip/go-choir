package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The source set of a Texture turn revision (its choir.source_entity and
// choir.source_ref records) need not be stored as rows. ApplyTextureTurn
// proves (validateTextureTurnSourceManifest) that the set is the exact
// projection of the revision's body_doc and inline source_entities, so
// storing it again wrote about 28 rows per revision whether or not any source
// changed. A revision whose object carries the marker below has no rows, and
// the readers derive the records from the revision: the same ids, versions,
// metadata, created_at and order the rows had. A revision without the marker
// (every revision written before this form, and every revision of the other
// write paths) is read from its rows as before.
//
// The marker is metadata of the revision's object, not part of the revision:
//
//	"source_set": {"form": "projected", "version": 1, "run_id": "<the run>"}
//
// Version 1 is FROZEN: textureTurnProjectSourceSet for version 1 must return
// what it returned when version 1 was first written, or every revision marked
// 1 silently takes new ids. A change to the projection (the source entity or
// ref metadata, the normalization, the ordering) adds a version 2 beside it
// and keeps the version 1 path; a reader that meets a version it does not
// know fails, never answers an empty set. TestProjectedSourceSetVersion1IsFrozen
// pins version 1 with literal ids.
const (
	textureSourceSetMarkerKey = "source_set"
	textureSourceSetForm      = "projected"
	textureSourceSetVersion1  = 1
)

// textureSourceSetMarker is the marker a revision object carries.
func textureSourceSetMarker(runID string) map[string]any {
	return map[string]any{"form": textureSourceSetForm, "version": textureSourceSetVersion1, "run_id": runID}
}

// TextureSourceSetError reports, by revision, the marked revisions of one
// batch read whose source set could not be derived. The batch still returns
// the sets of every other revision.
type TextureSourceSetError struct {
	Revisions map[string]error
}

func (e *TextureSourceSetError) Error() string {
	ids := make([]string, 0, len(e.Revisions))
	for id := range e.Revisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, id+": "+e.Revisions[id].Error())
	}
	return "source set unreadable for " + strings.Join(parts, "; ")
}

// derivedTextureSourceSet returns the derived set of one revision of document
// docID, and whether the revision is of the derived form. A revision that is
// not found, is not of a computer, is of another document, or has no marker is
// not derived (its rows are read, as before). A marker that is malformed or
// of an unknown version, a revision that cannot be read, and any other failure
// are errors, never an empty set.
func (s *Store) derivedTextureSourceSet(ctx context.Context, ownerID, computerID, docID, revisionID string) (TextureSourceGraphWriteSet, bool, error) {
	ownerID, computerID, docID, revisionID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(docID), strings.TrimSpace(revisionID)
	if computerID == "" || revisionID == "" {
		return TextureSourceGraphWriteSet{}, false, nil
	}
	obj, err := s.lifecycleGetObject(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ogKindTexRev, ownerID, computerID, revisionID)
	if errors.Is(err, ErrNotFound) {
		return TextureSourceGraphWriteSet{}, false, nil
	}
	if err != nil {
		return TextureSourceGraphWriteSet{}, false, fmt.Errorf("read revision %s for its source set: %w", revisionID, err)
	}
	// A legacy revision object may carry no metadata, or none that is a JSON
	// object: it has no marker (nothing read this metadata before).
	var meta map[string]json.RawMessage
	if trimmed := bytes.TrimSpace(obj.Metadata); len(trimmed) == 0 || json.Unmarshal(trimmed, &meta) != nil {
		return TextureSourceGraphWriteSet{}, false, nil
	}
	rawMarker, marked := meta[textureSourceSetMarkerKey]
	if !marked {
		return TextureSourceGraphWriteSet{}, false, nil
	}
	var marker struct {
		Form    string `json:"form"`
		Version int    `json:"version"`
		RunID   string `json:"run_id"`
	}
	if err := json.Unmarshal(rawMarker, &marker); err != nil {
		return TextureSourceGraphWriteSet{}, true, fmt.Errorf("revision %s has a malformed %s marker: %w", revisionID, textureSourceSetMarkerKey, err)
	}
	if marker.Form != textureSourceSetForm || marker.Version != textureSourceSetVersion1 {
		return TextureSourceGraphWriteSet{}, true, fmt.Errorf("revision %s carries source_set form %q version %d, which this reader does not know", revisionID, marker.Form, marker.Version)
	}
	if strings.TrimSpace(marker.RunID) == "" {
		return TextureSourceGraphWriteSet{}, true, fmt.Errorf("revision %s is marked source_set projected without its run id", revisionID)
	}
	rev, err := decodeLifecycleObject[types.Revision](obj)
	if err != nil {
		return TextureSourceGraphWriteSet{}, true, fmt.Errorf("decode revision %s for its source set: %w", revisionID, err)
	}
	if docID != "" && rev.DocID != docID {
		// The rows were read by the document: another document's revision has
		// no rows here.
		return TextureSourceGraphWriteSet{}, false, nil
	}
	set, err := textureTurnProjectSourceSet(rev, marker.RunID)
	if err != nil {
		return TextureSourceGraphWriteSet{}, true, fmt.Errorf("project the source set of revision %s: %w", revisionID, err)
	}
	return set, true, nil
}

// textureTurnProjectSourceSet (version 1) is the set the rows held: the
// revision's entities and refs, each normalized as the writer stored it, then
// ordered as a read of the rows answered (by the object's id). It projects the
// raw revision, nothing else: the writer marks a revision only when a replay
// would leave every input of this projection unchanged (the writer's
// textureSourceSetReplaySafe), so the live readers return exactly what the
// rows would have held and nothing outside this function can move version 1.
func textureTurnProjectSourceSet(rev types.Revision, runID string) (TextureSourceGraphWriteSet, error) {
	bodyDoc, sourceEntities := rev.BodyDoc, rev.SourceEntities
	var err error
	var doc texturedoc.StructuredTextureDoc
	var entities []texturedoc.SourceEntity
	if len(strings.TrimSpace(string(sourceEntities))) > 0 {
		if err := json.Unmarshal(sourceEntities, &entities); err != nil {
			return TextureSourceGraphWriteSet{}, fmt.Errorf("decode source_entities: %w", err)
		}
	}
	if trimmed := strings.TrimSpace(string(bodyDoc)); trimmed == "" || trimmed == "null" {
		if len(entities) > 0 {
			return TextureSourceGraphWriteSet{}, fmt.Errorf("a revision with %d source entities has no body_doc", len(entities))
		}
	} else if err := json.Unmarshal(bodyDoc, &doc); err != nil {
		return TextureSourceGraphWriteSet{}, fmt.Errorf("decode body_doc: %w", err)
	}
	var set TextureSourceGraphWriteSet
	byLegacyID := make(map[string]TextureSourceEntityGraphRecord, len(entities))
	for i, entity := range entities {
		expected, err := textureTurnExpectedSourceEntity(rev, entity, runID)
		if err != nil {
			return TextureSourceGraphWriteSet{}, fmt.Errorf("source_entities[%d]: %w", i, err)
		}
		rec, err := normalizeTextureSourceEntityGraphRecord(expected, rev.OwnerID, rev.ComputerID, rev.CreatedAt)
		if err != nil {
			return TextureSourceGraphWriteSet{}, fmt.Errorf("source_entities[%d]: %w", i, err)
		}
		byLegacyID[entity.SourceEntityID] = rec
		set.SourceEntities = append(set.SourceEntities, rec)
	}
	expectedRefs, err := textureTurnExpectedSourceRefs(rev, doc, byLegacyID, runID)
	if err != nil {
		return TextureSourceGraphWriteSet{}, err
	}
	for i, expected := range expectedRefs {
		rec, err := normalizeTextureSourceRefGraphRecord(expected, rev, rev.CreatedAt)
		if err != nil {
			return TextureSourceGraphWriteSet{}, fmt.Errorf("source refs[%d]: %w", i, err)
		}
		set.SourceRefs = append(set.SourceRefs, rec)
	}
	entityKeys := make([]string, len(set.SourceEntities))
	for i, e := range set.SourceEntities {
		if entityKeys[i], err = lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, rev.OwnerID, rev.ComputerID, e.CanonicalID+"\x00"+e.VersionID); err != nil {
			return TextureSourceGraphWriteSet{}, err
		}
	}
	refKeys := make([]string, len(set.SourceRefs))
	for i, r := range set.SourceRefs {
		if refKeys[i], err = lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, rev.OwnerID, rev.ComputerID, r.CanonicalID+"\x00"+r.VersionID); err != nil {
			return TextureSourceGraphWriteSet{}, err
		}
	}
	sort.Stable(byKey{keys: entityKeys, swap: func(i, j int) {
		set.SourceEntities[i], set.SourceEntities[j] = set.SourceEntities[j], set.SourceEntities[i]
	}})
	sort.Stable(byKey{keys: refKeys, swap: func(i, j int) { set.SourceRefs[i], set.SourceRefs[j] = set.SourceRefs[j], set.SourceRefs[i] }})
	return set, nil
}

// byKey sorts a slice by precomputed keys (one hash per record, not one per
// comparison); swap exchanges the records and keys together.
type byKey struct {
	keys []string
	swap func(i, j int)
}

func (b byKey) Len() int           { return len(b.keys) }
func (b byKey) Less(i, j int) bool { return b.keys[i] < b.keys[j] }
func (b byKey) Swap(i, j int) {
	b.keys[i], b.keys[j] = b.keys[j], b.keys[i]
	b.swap(i, j)
}
