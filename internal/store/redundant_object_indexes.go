package store

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// DropRedundantObjectIndexes removes retired full-table secondary indexes on
// og_objects (objectgraph.RedundantObjectIndexes) from an existing store.
//
// It is intentionally run from the background maintenance wake rather than
// store.Open so upgrading a multi-GB store never blocks boot. It probes
// sqlite_master on the read handle first so already-upgraded stores perform
// zero write-connection work, and it only ever drops names present in the
// fixed allowlist. Dropping secondary indexes does not alter logical table
// rows, witness digests, or the canonical tape.
func (s *Store) DropRedundantObjectIndexes(ctx context.Context) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	allowlist := objectgraph.RedundantObjectIndexes()
	if len(allowlist) == 0 {
		return nil, nil
	}

	allowed := make(map[string]struct{}, len(allowlist))
	placeholders := make([]string, len(allowlist))
	args := make([]any, len(allowlist))
	for i, name := range allowlist {
		allowed[name] = struct{}{}
		placeholders[i] = "?"
		args[i] = name
	}

	readHandle := s.reader()
	if readHandle == nil {
		readHandle = s.db
	}
	query := fmt.Sprintf(
		`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'og_objects' AND name IN (%s) ORDER BY name`,
		strings.Join(placeholders, ", "),
	)
	rows, err := readHandle.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: inspect redundant object indexes: %w", err)
	}
	var existing []string
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("store: scan redundant object index name: %w", scanErr)
		}
		if _, ok := allowed[name]; ok {
			existing = append(existing, name)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("store: iterate redundant object indexes: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("store: close redundant object indexes rows: %w", err)
	}
	if len(existing) == 0 {
		return nil, nil
	}

	dropped := make([]string, 0, len(existing))
	for _, name := range existing {
		if err := ctx.Err(); err != nil {
			return dropped, err
		}
		start := time.Now()
		if _, err := s.db.ExecContext(ctx, `DROP INDEX IF EXISTS "`+name+`"`); err != nil {
			return dropped, fmt.Errorf("store: drop redundant object index %s: %w", name, err)
		}
		dropped = append(dropped, name)
		var freelist int64
		_ = s.db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&freelist)
		log.Printf("store: dropped redundant object index %s in %s (freelist_pages=%d)",
			name, time.Since(start).Round(time.Millisecond), freelist)
	}
	return dropped, nil
}
