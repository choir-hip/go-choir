package objectgraph

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// ObjectRow is one object and the og_objects row id it was read with. The row
// id is the header's obj_id from the same statement as the object and its
// body, never from a second query; it is only meaningful inside that read
// snapshot and is never state or serialized.
type ObjectRow struct {
	ObjID int64
	Object
}

// MetadataFieldRow is one object, its row id, and the text value of one
// metadata field, all read from the same row in one statement. HasField is
// false when the field is missing or NULL.
type MetadataFieldRow struct {
	ObjID    int64
	Field    string
	HasField bool
	Object
}

// metadataNewestWithRowIDSQL is ListObjectsByMetadataNewestWithRowID's query:
// kind + metadata equality (the generated column when one covers the field,
// the JSON path otherwise), newest updated_at first and equal updated_at rows
// by higher obj_id first. That is the order the (kind, column, updated_at)
// recency index is walked backwards, and the rule the channel window evicts
// by (internal/store/event_channel_index.go). metadataListSQL is left as it
// was for its other callers.
func metadataNewestWithRowIDSQL(kind, jsonPath, value string, limit int) (string, []any) {
	query := `SELECT ` + objectColumnsSQL + `, h.obj_id` + objectFromSQL + ` WHERE h.object_kind = ?`
	args := []any{kind}
	if mc, ok := metadataColumnFor(kind, jsonPath); ok {
		query += ` AND h.` + mc.Column + ` = ?`
		args = append(args, value)
	} else {
		query += ` AND ` + jsonTextSQL(`h.metadata`, `?`) + ` = ?`
		args = append(args, jsonTextArgs(jsonPath)...)
		args = append(args, value)
	}
	query += ` ORDER BY h.updated_at DESC, h.obj_id DESC LIMIT ?`
	args = append(args, NormalizedLimit(limit))
	return query, args
}

// ListObjectsByMetadataNewestWithRowID returns up to limit objects matching
// kind + jsonPath equality, newest updated_at first and equal updated_at by
// obj_id DESC. Each object is read with its row id by one query, so the
// object, its body and its row id are one snapshot; the read gate of kind
// applies.
func (s *SQLStore) ListObjectsByMetadataNewestWithRowID(ctx context.Context, kind, jsonPath, value string, limit int) ([]ObjectRow, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	query, args := metadataNewestWithRowIDSQL(kind, jsonPath, value, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list objects by metadata newest: %w", err)
	}
	defer rows.Close()
	var out []ObjectRow
	for rows.Next() {
		var id int64
		obj, err := scanObject(extraScan{row: rows, extra: &id})
		if err != nil {
			return nil, err
		}
		if id <= 0 {
			return nil, fmt.Errorf("objectgraph sql: object %s has invalid row id %d", obj.CanonicalID, id)
		}
		out = append(out, ObjectRow{ObjID: id, Object: obj})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: iterate objects by metadata newest: %w", err)
	}
	return out, nil
}

// metadataFieldScan scans one objectColumnsSQL row plus the two columns
// that follow it: the row id and the metadata field value.
type metadataFieldScan struct {
	row   rowScanner
	id    *int64
	field *sql.NullString
}

func (m metadataFieldScan) Scan(dest ...any) error {
	all := make([]any, 0, len(dest)+2)
	all = append(all, dest...)
	all = append(all, m.id, m.field)
	return m.row.Scan(all...)
}

// GetObjectsByIDsWithMetadataField returns each existing object of kind whose
// canonical_id is in ids, with its row id and the text value of jsonPath, all
// read from one row of one query (the read gate of kind applies). Missing ids
// or ids of another kind are omitted; duplicate ids return one row; rows come
// in canonical_id order. ids is bound as one IN list, so callers pass a
// bounded chunk of ids.
func (s *SQLStore) GetObjectsByIDsWithMetadataField(ctx context.Context, kind, jsonPath string, ids []string) ([]MetadataFieldRow, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	query := `SELECT ` + objectColumnsSQL + `, h.obj_id, `
	var args []any
	if mc, ok := metadataColumnFor(kind, jsonPath); ok {
		query += `h.` + mc.Column
	} else {
		query += jsonTextSQL(`h.metadata`, `?`)
		args = append(args, jsonTextArgs(jsonPath)...)
	}
	query += objectFromSQL + ` WHERE h.object_kind = ? AND h.canonical_id IN (` +
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `) ORDER BY h.canonical_id ASC`
	args = append(args, kind)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: get objects by ids with metadata field: %w", err)
	}
	defer rows.Close()
	var out []MetadataFieldRow
	for rows.Next() {
		var id int64
		var field sql.NullString
		obj, err := scanObject(metadataFieldScan{row: rows, id: &id, field: &field})
		if err != nil {
			return nil, err
		}
		if id <= 0 {
			return nil, fmt.Errorf("objectgraph sql: object %s has invalid row id %d", obj.CanonicalID, id)
		}
		out = append(out, MetadataFieldRow{ObjID: id, Field: field.String, HasField: field.Valid, Object: obj})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: iterate objects by ids: %w", err)
	}
	return out, nil
}
