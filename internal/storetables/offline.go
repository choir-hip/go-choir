package storetables

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"
)

// Queryer is the query surface ReadComplete needs. Both *sql.DB and *sql.Tx
// satisfy it, so an offline reading can run inside one read-only transaction.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ReadComplete reads a sealed SQLite copy completely: the header, every table
// and index tree, and the rowid extents. There is no budget share and no live
// 15 s per-tree cap; the caller's context is the only deadline. It returns an
// error if the header or schema cannot be read or if any tree is incomplete.
// It never writes. The caller must open the file read-only and immutable.
func ReadComplete(ctx context.Context, db Queryer) (*Reading, error) {
	if db == nil {
		return nil, errors.New("storetables: no database")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	started := time.Now()
	r := &Reading{ReadAt: started.UTC(), Trees: []Tree{}, Tables: []TableTotal{}}
	h := readHeader(ctx, db)
	if h.Error != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("storetables: header: %s", h.Error)
	}
	r.Header = h
	list, err := readSchema(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("storetables: schema: %w", err)
	}
	share := offlineShare(ctx)
	deadline := time.Now().Add(share)
	for _, t := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tr := Tree{Name: t.name, Type: t.typ, Table: t.table, keyed: !t.rowid && t.typ == "table" || t.typ == "index"}
		walkTree(ctx, db, &tr, share)
		if !tr.Complete {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if tr.Error != "" {
				return nil, fmt.Errorf("storetables: tree %q incomplete: %s", tr.Name, tr.Error)
			}
			return nil, fmt.Errorf("storetables: tree %q incomplete", tr.Name)
		}
		if t.rowid {
			readExtents(ctx, db, &tr, deadline)
		}
		r.Trees = append(r.Trees, tr)
	}
	r.Tables = TableTotals(r.Trees)
	var seen int64
	for _, tr := range r.Trees {
		seen += tr.Bytes
	}
	r.UnattributedBytes = unattributed(r.Header, seen)
	r.Truncated = false
	sortTrees(r.Trees)
	r.ElapsedMillis = time.Since(started).Milliseconds()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r, nil
}

func offlineShare(ctx context.Context) time.Duration {
	if d, ok := ctx.Deadline(); ok {
		if rem := time.Until(d); rem > 0 {
			return rem
		}
		return time.Nanosecond
	}
	return time.Duration(math.MaxInt64)
}
