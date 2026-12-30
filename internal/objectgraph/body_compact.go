package objectgraph

import (
	"context"
	"database/sql"
	"strings"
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

// Bound visited headers too. Filtering in WHERE could pin a WAL snapshot
// through millions of excluded or already encoded rows. TEXT is witnessed
// as TEXT, so only BLOBs are eligible for replacement.
func scanBodyPage(ctx context.Context, read *sql.DB, cursor string) (bodyPage, error) {
	var page bodyPage
	args := []any{}
	for _, k := range plainBodyKinds {
		args = append(args, k)
	}
	args = append(args, maxDecodedBody, cursor)
	rows, err := read.QueryContext(ctx, `SELECT h.canonical_id,h.obj_id,h.object_kind,
 CASE WHEN h.object_kind NOT IN (`+strings.TrimSuffix(strings.Repeat("?,", len(plainBodyKinds)), ",")+`)
 AND typeof(b.body)='blob' AND length(b.body) BETWEEN 512 AND ?
 AND substr(b.body,1,4)<>X'28B52FFD' THEN b.body END
 FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id=h.obj_id
 WHERE h.canonical_id>? ORDER BY h.canonical_id LIMIT 200`, args...)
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
func CompactBodyPage(ctx context.Context, read, write *sql.DB, cursor string, total *BodyCompactionStats) (string, error) {
	page, err := scanBodyPage(ctx, read, cursor)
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
