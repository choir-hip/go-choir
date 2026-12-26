package objectgraph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// FindObjectByKindOwnerWhere walks the objects of one kind for one owner
// newest first, over the headers ListObjectsByKindOwnerWhere would read (the
// newest limit, or all when limit < 0), and returns the first one accept
// takes. keep sees every header up to that point and no body; only a header
// keep takes has its body loaded and handed to accept. Unlike
// ListObjectsByKindOwnerWhere it reads nothing past the accepted object, so
// keep errors and missing bodies of older rows are not reached. An error from
// keep or accept ends the walk with that error.
func (s *SQLStore) FindObjectByKindOwnerWhere(ctx context.Context, kind, ownerID string, limit int, keep func(HeaderRow) (bool, error), accept func(Object) (bool, error)) (Object, bool, error) {
	var none Object
	if s == nil || s.db == nil {
		return none, false, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return none, false, err
	}
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return none, false, fmt.Errorf("objectgraph sql: owner_id is required")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return none, false, fmt.Errorf("objectgraph sql: begin kind owner tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	query, args := headersByKindOwnerSQL(kind, ownerID, limit)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return none, false, fmt.Errorf("objectgraph sql: list headers by kind owner: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		h, err := scanHeader(rows)
		if err != nil {
			return none, false, err
		}
		if keep != nil {
			ok, err := keep(h)
			if err != nil {
				return none, false, err
			}
			if !ok {
				continue
			}
		}
		obj := h.Object
		var body []byte
		if err := tx.QueryRowContext(ctx, `SELECT body FROM og_bodies WHERE obj_id = ?`, h.ObjID).Scan(&body); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return none, false, fmt.Errorf("%w: %s", ErrMissingBody, obj.CanonicalID)
			}
			return none, false, fmt.Errorf("objectgraph sql: fetch body: %w", err)
		}
		obj.Body = body
		ok, err := accept(obj)
		if err != nil {
			return none, false, err
		}
		if ok {
			return obj, true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return none, false, fmt.Errorf("objectgraph sql: iterate headers by kind owner: %w", err)
	}
	return none, false, nil
}
