package store

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// DropRedundantObjectIndexes runs on a settled maintenance wake. Avoid the
// writer entirely on fresh and upgraded databases. Recheck the exact catalog
// entry and its replacement in the same transaction as the DDL.
func (s *Store) DropRedundantObjectIndexes(ctx context.Context) ([]string, error) {
	const probe = `SELECT sql FROM main.sqlite_schema WHERE type='index' AND name=? AND tbl_name='og_objects'`
	var ddl string
	if err := s.reader().QueryRowContext(ctx, probe, objectgraph.RetiredScopeIndex).Scan(&ddl); err == sql.ErrNoRows {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	start := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, probe, objectgraph.RetiredScopeIndex).Scan(&ddl); err == sql.ErrNoRows {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if ddl != objectgraph.RetiredScopeIndexSQL {
		return nil, fmt.Errorf("unexpected definition of %s", objectgraph.RetiredScopeIndex)
	}
	if err := tx.QueryRowContext(ctx, probe, "idx_og_objects_owner_computer_kind").Scan(&ddl); err != nil {
		return nil, fmt.Errorf("check surviving scope index: %w", err)
	}
	if ddl != "CREATE INDEX idx_og_objects_owner_computer_kind ON og_objects(owner_id, computer_id, object_kind, canonical_id)" {
		return nil, fmt.Errorf("unexpected surviving scope index definition")
	}
	if _, err := tx.ExecContext(ctx, "DROP INDEX main."+objectgraph.RetiredScopeIndex); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	var pages int64
	if err := s.reader().QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&pages); err != nil {
		pages = -1
	}
	log.Printf("store: dropped %s in %s (freelist_pages=%d)", objectgraph.RetiredScopeIndex, time.Since(start), pages)
	return []string{objectgraph.RetiredScopeIndex}, nil
}
