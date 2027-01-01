package objectgraph

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// The fallback and online validation use the same expressions as maintenance.
// CASE guards JSON extraction even when SQLite reorders WHERE terms.
const wmRevisionPredicate = `tombstone=0 AND CASE WHEN json_valid(metadata) THEN json_extract(metadata,'$.wm_id') GLOB 'wm:texture_rev:*' END`
const wmBackingValue = `CASE WHEN tombstone=0 AND json_valid(metadata) THEN CASE WHEN json_type(metadata,'$.event_id')='text' THEN NULLIF(json_extract(metadata,'$.event_id'),'') END END`
const wmCitationValue = `CASE WHEN tombstone=0 AND json_valid(metadata) THEN CASE WHEN json_type(metadata,'$.from_event_id')='text' THEN NULLIF(json_extract(metadata,'$.from_event_id'),'') END END`

// Keep missing headers visible to readDerivedTx's stale-row tripwire.
const wmProvenanceIDsSQL = `SELECT og_key_index.canonical_id,og_key_index.owner_id,og_key_index.updated_at,og_key_index.content_hash
 FROM og_key_index INDEXED BY idx_og_key_index_recent
 LEFT JOIN og_objects h ON h.canonical_id=og_key_index.canonical_id
 WHERE key_name=? AND key_value=? AND og_key_index.owner_id=? AND (h.computer_id=? OR h.obj_id IS NULL)`

// LoadWMProvenance selects Texture revision candidates or the canonical
// relations of one event. It never enters the shared snapshot queue.
func (b *ScopedBackend) LoadWMProvenance(ctx context.Context, owner, computer string, kind ObjectKind, event string) ([]Object, error) {
	var name, field string
	value := event
	switch {
	case kind == "choir.wm_event" && event == "":
		name, field, value = KeyWMTextureRevision, "wm_id", "1"
	case kind == "choir.wm_backing" && event != "":
		name, field = KeyWMBackingEvent, "event_id"
	case kind == "choir.wm_citation" && event != "":
		name, field = KeyWMCitationFrom, "from_event_id"
	}
	if b == nil || b.readStore == nil || owner == "" || computer == "" || name == "" {
		return nil, fmt.Errorf("objectgraph: invalid WM provenance scope or key")
	}
	ctx = ensureReader(ctx)
	if err := checkReadKind(ctx, kind); err != nil {
		return nil, err
	}
	if s, ok := b.readStore.(*SQLStore); ok {
		fam := derivedFamilyByName(name)
		if s.derived.readable(name) {
			rows, trusted, err := s.readDerived(ctx, fam, wmProvenanceIDsSQL, []any{name, value, owner, computer})
			if trusted || err != nil {
				return rows, err
			}
		}
		// During backfill or after a tripwire, use only scoped live headers
		// under the caller's story deadline. Never return a partial key set.
		query := scopedObjectSelectSQL + " WHERE h.owner_id=? AND h.computer_id=? AND h.object_kind=? AND (" + fam.expr + ")"
		if fam.sparseValue {
			return s.queryObjects(ctx, query+"=?", owner, computer, string(kind), event)
		}
		return s.queryObjects(ctx, query, owner, computer, string(kind))
	}
	dead := false
	rows, err := b.readStore.ListObjects(ctx, ListFilter{OwnerID: owner, ComputerID: computer, Kind: kind, Tombstone: &dead, Limit: 1 << 30})
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, obj := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var meta map[string]json.RawMessage
		var key string
		if json.Unmarshal(obj.Metadata, &meta) != nil || json.Unmarshal(meta[field], &key) != nil {
			continue
		}
		if (event == "" && strings.HasPrefix(key, "wm:texture_rev:")) || (event != "" && key == event) {
			out = append(out, obj)
		}
	}
	return out, nil
}
