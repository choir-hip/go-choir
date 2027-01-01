package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func projectColdPackRetire(ctx context.Context, tx *sql.Tx, body json.RawMessage, d *objectgraph.DerivedKeys, heads *conversationChanges) error {
	p, err := computerevent.DecodeColdPackRetire(body)
	if err != nil {
		return err
	}
	check, err := tx.PrepareContext(ctx, `SELECT 1 FROM og_objects WHERE canonical_id=? AND object_kind=? AND owner_id=? AND computer_id=? AND version_id=? AND content_hash=?`)
	if err != nil {
		return err
	}
	defer check.Close()
	var matched []string
	var args []any
	for _, item := range p.Items {
		var found int
		err := check.QueryRowContext(ctx, item.CanonicalID, p.ObjectKind, p.OwnerID, p.ComputerID, item.VersionID, item.ContentHash).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		matched = append(matched, item.CanonicalID)
		args = append(args, item.CanonicalID)
	}
	if len(matched) == 0 {
		return nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(matched)), ",")
	if d != nil {
		d.DropBatch(ctx, tx, matched)
		// DropBatch invalidates the cache on failure without returning an error.
		// Refuse the transaction if any of these objects would leave orphan keys.
		var remaining bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM og_key_index WHERE canonical_id IN (`+marks+`))`, args...).Scan(&remaining); err != nil {
			return err
		}
		if remaining {
			return errors.New("cold pack retirement: derived keys remain")
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id IN (`+marks+`)`, args...)
	if err == nil {
		heads.retire(p.ObjectKind, matched)
	}
	return err
}

var ErrColdPackComputerMismatch = errors.New("cold pack retirement: computer mismatch")

type RetireColdPackReport struct {
	Batches        int   `json:"batches"`
	CandidateItems int   `json:"candidate_items"`
	ReclaimedPages int64 `json:"reclaimed_pages"`
}

// RetireColdPackBatches accepts batches from a trusted BuildRetirePlan caller.
// Counts describe successful appends, including stale or absent candidates.
// A vacuum error after an append leaves that append committed and retryable.
func (s *Store) RetireColdPackBatches(ctx context.Context, batches []computerevent.ColdPackRetireProjection) (RetireColdPackReport, error) {
	var r RetireColdPackReport
	if s == nil || s.projectionTape == nil {
		return r, errors.New("cold pack retirement requires a bound projection tape")
	}
	for i, p := range batches {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		if err := p.Validate(); err != nil {
			return r, fmt.Errorf("batch %d: %w", i, err)
		}
		if p.ComputerID != s.projectionTape.computerID {
			return r, fmt.Errorf("batch %d: %w", i, ErrColdPackComputerMismatch)
		}
	}
	for _, p := range batches {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		body, err := json.Marshal(p)
		if err != nil {
			return r, err
		}
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpColdPackRetire, Body: body}}); err != nil {
			return r, err
		}
		r.Batches++
		r.CandidateItems += len(p.Items)
		pages, err := s.reclaimFreePagesBounded(ctx, 1024)
		r.ReclaimedPages += pages
		if err != nil {
			return r, err
		}
	}
	return r, ctx.Err()
}
