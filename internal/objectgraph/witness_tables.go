package objectgraph

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
)

// ObjectsWitnessQuery reads og_objects as the one table it was before the
// header/body split: exactly its stored pre-split columns in declaration
// order, body in place, in primary-key (canonical_id) order. obj_id,
// og_rec_claim, event_phase and the VIRTUAL columns are not state and are
// left out, so a split store's og_objects digest equals the digest of the
// same rows in the pre-split layout.
const ObjectsWitnessQuery = `SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.version_id, h.content_hash, b.body, h.metadata, h.created_at, h.updated_at, h.tombstone, h.superseded_by
	FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
	ORDER BY h.canonical_id`

// WitnessLogicalTables are the object graph's logical tables for the state
// witness (computerversion.SQLiteStateExtractor.LogicalTables).
func WitnessLogicalTables() map[string]computerversion.LogicalTable {
	return map[string]computerversion.LogicalTable{
		"og_objects": {Query: ObjectsWitnessQuery, Members: []string{"og_objects", "og_bodies"}, DecodeRow: decodeObjectsWitnessRow},
	}
}

func witnessValueBytes(v any) ([]byte, bool) {
	switch t := v.(type) {
	case []byte:
		return t, true
	case string:
		return []byte(t), true
	default:
		return nil, false
	}
}

func witnessValueString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

// decodeObjectsWitnessRow restores the canonical body bytes of a shared
// content reference before the witness hashes the logical table. Inline
// bodies and non-reference rows pass through unchanged; a corrupt or
// unavailable reference fails the witness extraction.
func decodeObjectsWitnessRow(ctx context.Context, tx *sql.Tx, columns []string, values []any) error {
	idx := make(map[string]int, len(columns))
	for i, c := range columns {
		idx[c] = i
	}
	bodyIdx, ok := idx["body"]
	if !ok || bodyIdx >= len(values) {
		return nil
	}
	body, ok := witnessValueBytes(values[bodyIdx])
	if !ok || len(body) == 0 || !contentmanifest.IsReference(body) {
		return nil
	}
	obj := Object{}
	if i, ok := idx["canonical_id"]; ok && i < len(values) {
		obj.CanonicalID = witnessValueString(values[i])
	}
	if i, ok := idx["object_kind"]; ok && i < len(values) {
		obj.ObjectKind = ObjectKind(witnessValueString(values[i]))
	}
	if i, ok := idx["owner_id"]; ok && i < len(values) {
		obj.OwnerID = witnessValueString(values[i])
	}
	if i, ok := idx["computer_id"]; ok && i < len(values) {
		obj.ComputerID = witnessValueString(values[i])
	}
	if i, ok := idx["content_hash"]; ok && i < len(values) {
		obj.ContentHash = witnessValueString(values[i])
	}
	if i, ok := idx["metadata"]; ok && i < len(values) {
		if meta, ok := witnessValueBytes(values[i]); ok {
			obj.Metadata = meta
		}
	}
	obj.Body = body
	decoded, err := DecodeContentBodyReference(ctx, tx, obj, body)
	if err != nil {
		return fmt.Errorf("decode shared body %s: %w", obj.CanonicalID, err)
	}
	values[bodyIdx] = decoded
	return nil
}
