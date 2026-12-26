package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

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
//
// Version 2 is the backfill marker, stamped on a historical revision whose
// rows are to be retired:
//
//	"source_set": {"form": "projected", "version": 2, "run_id": "<run, may be empty>"}
//
// It invokes the same frozen version 1 projection (run_id is empty when the
// rows carried no created_run_id). Unlike version 1, under which surviving
// rows win, version 2 is AUTHORITATIVE: the readers derive from the revision
// and ignore any rows still stored for it, so a partly finished cleanup cannot
// change what is read. A writer of version 2 must therefore first prove the
// projection equals the rows it retires. Version 2 is honoured only for a
// revision of a computer (as version 1 is). Nothing writes version 2 yet.
//
// A marker on a computer's revision that is neither a valid version 1 nor a
// valid version 2 marker fails every reader before any row is read: it may
// stand on a revision whose rows were retired, and leftover rows are not its
// set.
const (
	textureSourceSetMarkerKey = "source_set"
	textureSourceSetForm      = "projected"
	textureSourceSetVersion1  = 1
	textureSourceSetVersion2  = 2
)

// textureSourceSetMarker is the marker a revision object carries.
func textureSourceSetMarker(runID string) map[string]any {
	return map[string]any{"form": textureSourceSetForm, "version": textureSourceSetVersion1, "run_id": runID}
}

// textureSourceSetMarkerValue is a decoded source_set marker. Present is false
// when the metadata carries no marker (or is not a JSON object).
type textureSourceSetMarkerValue struct {
	Present bool
	Form    string
	Version int
	RunID   string
}

// parseTextureSourceSetMarker decodes one revision metadata JSON's source_set
// marker. A missing marker or metadata that is not a JSON object is absent; a
// marker that is not an object, or whose run_id is present and not a string,
// is an error (the caller formats it).
func parseTextureSourceSetMarker(metadata json.RawMessage) (textureSourceSetMarkerValue, error) {
	var meta map[string]json.RawMessage
	if len(bytes.TrimSpace(metadata)) == 0 || json.Unmarshal(metadata, &meta) != nil {
		return textureSourceSetMarkerValue{}, nil
	}
	rawMarker, marked := meta[textureSourceSetMarkerKey]
	if !marked {
		return textureSourceSetMarkerValue{}, nil
	}
	var marker struct {
		Form    string          `json:"form"`
		Version int             `json:"version"`
		RawRun  json.RawMessage `json:"run_id"`
		RunID   string          `json:"-"`
	}
	err := json.Unmarshal(rawMarker, &marker)
	// run_id is absent or a string: decoding null into a string is silent.
	if err == nil && marker.RawRun != nil {
		if marker.RawRun[0] != '"' {
			err = errors.New("run_id is not a string")
		} else {
			err = json.Unmarshal(marker.RawRun, &marker.RunID)
		}
	}
	if err != nil {
		return textureSourceSetMarkerValue{}, err
	}
	return textureSourceSetMarkerValue{Present: true, Form: marker.Form, Version: marker.Version, RunID: marker.RunID}, nil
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
// are errors, never an empty set. Readers call it when a revision has no rows,
// for either marker version.
func (s *Store) derivedTextureSourceSet(ctx context.Context, ownerID, computerID, docID, revisionID string) (TextureSourceGraphWriteSet, bool, error) {
	return s.readTextureSourceSet(ctx, ownerID, computerID, docID, revisionID, false)
}

// authoritativeTextureSourceSet returns the derived set of a revision that
// carries a version 2 marker, and whether it does. Readers call it BEFORE they
// look at rows: when it answers true the rows of the revision are not read.
// An unmarked, version 1 or absent revision answers false with no error, and
// its readers behave as before. A malformed or unknown marker, and a version 2
// revision that cannot be projected, are errors, never a fallback to rows.
func (s *Store) authoritativeTextureSourceSet(ctx context.Context, ownerID, computerID, docID, revisionID string) (TextureSourceGraphWriteSet, bool, error) {
	return s.readTextureSourceSet(ctx, ownerID, computerID, docID, revisionID, true)
}

func (s *Store) readTextureSourceSet(ctx context.Context, ownerID, computerID, docID, revisionID string, authoritativeOnly bool) (TextureSourceGraphWriteSet, bool, error) {
	obj, err := s.textureSourceSetRevisionObject(ctx, ownerID, computerID, revisionID)
	if err != nil || obj == nil {
		return TextureSourceGraphWriteSet{}, false, err
	}
	return textureSourceSetFromRevisionObject(*obj, docID, revisionID, authoritativeOnly)
}

// textureSourceSetRevisionObject reads the revision object that may carry a
// marker: nil for an owner-level read or a revision that is not found.
func (s *Store) textureSourceSetRevisionObject(ctx context.Context, ownerID, computerID, revisionID string) (*objectgraph.Object, error) {
	ownerID, computerID, revisionID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(revisionID)
	if computerID == "" || revisionID == "" {
		return nil, nil
	}
	obj, err := s.lifecycleGetObject(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ogKindTexRev, ownerID, computerID, revisionID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read revision %s for its source set: %w", revisionID, err)
	}
	return &obj, nil
}

// textureSourceSetFromRevisionObject judges the marker of a revision object
// already read, and derives its set as derivedTextureSourceSet (or, with
// authoritativeOnly, authoritativeTextureSourceSet) says.
func textureSourceSetFromRevisionObject(obj objectgraph.Object, docID, revisionID string, authoritativeOnly bool) (TextureSourceGraphWriteSet, bool, error) {
	docID, revisionID = strings.TrimSpace(docID), strings.TrimSpace(revisionID)
	// A legacy revision object may carry no metadata, or none that is a JSON
	// object: it has no marker (nothing read this metadata before).
	marker, err := parseTextureSourceSetMarker(obj.Metadata)
	if err != nil {
		return TextureSourceGraphWriteSet{}, false, fmt.Errorf("revision %s has a malformed %s marker: %w", revisionID, textureSourceSetMarkerKey, err)
	}
	if !marker.Present {
		return TextureSourceGraphWriteSet{}, false, nil
	}
	if marker.Form != textureSourceSetForm || (marker.Version != textureSourceSetVersion1 && marker.Version != textureSourceSetVersion2) {
		return TextureSourceGraphWriteSet{}, false, fmt.Errorf("revision %s carries source_set form %q version %d, which this reader does not know", revisionID, marker.Form, marker.Version)
	}
	if marker.Version == textureSourceSetVersion1 && strings.TrimSpace(marker.RunID) == "" {
		return TextureSourceGraphWriteSet{}, false, fmt.Errorf("revision %s is marked source_set projected without its run id", revisionID)
	}
	if authoritativeOnly && marker.Version != textureSourceSetVersion2 {
		return TextureSourceGraphWriteSet{}, false, nil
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
	var typedDoc texturedoc.DocV2
	var isTyped bool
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
	} else {
		var head struct {
			Schema string `json:"schema"`
		}
		if json.Unmarshal(bodyDoc, &head) == nil && texturedoc.IsTypedSchema(head.Schema) {
			isTyped = true
			if typedDoc, err = texturedoc.ParseTyped(bodyDoc); err != nil {
				return TextureSourceGraphWriteSet{}, fmt.Errorf("decode body_doc: %w", err)
			}
		} else if err := json.Unmarshal(bodyDoc, &doc); err != nil {
			return TextureSourceGraphWriteSet{}, fmt.Errorf("decode body_doc: %w", err)
		}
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
	var expectedRefs []TextureSourceRefGraphRecord
	if isTyped {
		expectedRefs, err = textureTurnExpectedTypedSourceRefs(rev, typedDoc, byLegacyID, runID)
	} else {
		expectedRefs, err = textureTurnExpectedSourceRefs(rev, doc, byLegacyID, runID)
	}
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

// textureSourceSetInputsUnchanged reports whether two revision object bodies
// give textureTurnProjectSourceSet the same inputs, so that a marker on the
// first still describes the second. A body that cannot be decoded does not.
func textureSourceSetInputsUnchanged(storedBody, nextBody []byte) bool {
	var a, b types.Revision
	if json.Unmarshal(storedBody, &a) != nil || json.Unmarshal(nextBody, &b) != nil {
		return false
	}
	return a.OwnerID == b.OwnerID && a.ComputerID == b.ComputerID && a.DocID == b.DocID &&
		a.RevisionID == b.RevisionID && a.ParentRevisionID == b.ParentRevisionID &&
		a.CreatedAt.Format(time.RFC3339Nano) == b.CreatedAt.Format(time.RFC3339Nano) &&
		bytes.Equal(a.BodyDoc, b.BodyDoc) && bytes.Equal(a.SourceEntities, b.SourceEntities)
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
