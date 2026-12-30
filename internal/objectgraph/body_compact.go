package objectgraph

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

type bodyCandidate struct {
	id         int64
	key        string
	kind       ObjectKind
	raw, frame []byte
}
type bodyPage struct {
	cursor string
	rows   []bodyCandidate
}

// Seek past a whole kind at once. SELECT DISTINCT can walk every entry
// of the covering index, including millions of plain SQL JSON headers.
const nextBodyKindSQL = `SELECT object_kind FROM og_objects
 WHERE object_kind>? ORDER BY object_kind LIMIT 1`

// BodyCompactionKinds discovers the pass once, largest targets first,
// preserving the index's lexical order for all remaining kinds.
func BodyCompactionKinds(ctx context.Context, read *sql.DB) ([]ObjectKind, error) {
	var kinds []ObjectKind
	var last ObjectKind
	for {
		var kind ObjectKind
		err := read.QueryRowContext(ctx, nextBodyKindSQL, last).Scan(&kind)
		if err == sql.ErrNoRows {
			break
		}
		if err != nil {
			return nil, err
		}
		last = kind
		if !slices.Contains(plainBodyKinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	var ordered []ObjectKind
	for _, kind := range []ObjectKind{"choir.texture_revision", "choir.source_ref", "choir.source_entity", "choir.run_memory"} {
		if i := slices.Index(kinds, kind); i >= 0 {
			ordered = append(ordered, kind)
			kinds = slices.Delete(kinds, i, i+1)
		}
	}
	return append(ordered, kinds...), nil
}

// CASE keeps the limit on visited headers even for already encoded rows.
// TEXT is witnessed as TEXT, so only BLOBs are eligible for replacement.
const scanBodyPageSQL = `SELECT h.canonical_id,h.obj_id,h.object_kind,
 CASE WHEN typeof(b.body)='blob' AND length(b.body) BETWEEN 512 AND ?
 AND substr(b.body,1,4)<>X'28B52FFD' THEN b.body END
 FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id=h.obj_id
 WHERE h.object_kind=? AND h.canonical_id>? ORDER BY h.canonical_id LIMIT 200`

func scanBodyPage(ctx context.Context, read *sql.DB, kind ObjectKind, cursor string) (bodyPage, error) {
	var page bodyPage
	if slices.Contains(plainBodyKinds, kind) {
		return page, nil
	}
	rows, err := read.QueryContext(ctx, scanBodyPageSQL, maxDecodedBody, kind, cursor)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		var r bodyCandidate
		if err := rows.Scan(&r.key, &r.id, &r.kind, &r.raw); err != nil {
			return page, err
		}
		page.cursor = r.key
		if len(r.raw) > 0 {
			page.rows = append(page.rows, r)
			size += len(r.raw)
			// Allow one final large body, bounded by maxDecodedBody.
			if size >= 4<<20 {
				break
			}
		}
	}
	return page, rows.Err()
}

type BodyCompactionStats struct{ Rows, Logical, Physical int64 }

func applyBodyBatch(ctx context.Context, write *sql.DB, rows []bodyCandidate) (BodyCompactionStats, error) {
	var stats BodyCompactionStats
	tx, err := write.BeginTx(ctx, nil)
	if err != nil {
		return stats, err
	}
	defer tx.Rollback()
	for _, r := range rows {
		res, err := tx.ExecContext(ctx, `UPDATE og_bodies SET body=? WHERE obj_id=? AND body=?
 AND EXISTS (SELECT 1 FROM og_objects WHERE obj_id=og_bodies.obj_id AND canonical_id=? AND object_kind=?)`, r.frame, r.id, r.raw, r.key, r.kind)
		if err != nil {
			return stats, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return stats, err
		}
		stats.Rows += n
		stats.Logical += n * int64(len(r.raw))
		stats.Physical += n * int64(len(r.frame))
	}
	return stats, tx.Commit()
}

// CompactBodyPage releases the read snapshot before encoding and takes
// the writer only for guarded updates. Replaying a partial page is safe.
func CompactBodyPage(ctx context.Context, read, write *sql.DB, kind ObjectKind, cursor string, total *BodyCompactionStats) (string, error) {
	page, err := scanBodyPage(ctx, read, kind, cursor)
	if err != nil {
		return "", err
	}
	batch := page.rows[:0]
	for _, r := range page.rows {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		frame, ok, err := EncodeBodyForKind(r.kind, r.raw)
		if err != nil {
			return "", err
		}
		if ok {
			r.frame = frame
			batch = append(batch, r)
		}
	}
	for len(batch) > 0 {
		n := min(len(batch), 50)
		start := time.Now()
		stats, err := applyBodyBatch(ctx, write, batch[:n])
		if err != nil {
			return "", err
		}
		total.Rows += stats.Rows
		total.Logical += stats.Logical
		total.Physical += stats.Physical
		batch = batch[n:]
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(9 * time.Since(start)):
		}
	}
	return page.cursor, nil
}
