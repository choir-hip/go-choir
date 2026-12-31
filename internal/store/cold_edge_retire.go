package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

// ColdEdgePredicate is shared by the offline scan and the transactional
// delete. Keep these replay semantics fixed. Age belongs only to the scan.
func ColdEdgePredicate(mode string) (string, error) {
	switch mode {
	case "orphan":
		return `(NOT EXISTS (SELECT 1 FROM og_objects o WHERE o.canonical_id=og_edges.from_id)
 OR NOT EXISTS (SELECT 1 FROM og_objects o WHERE o.canonical_id=og_edges.to_id))`, nil
	case "wm_unused":
		return `kind IN ('wm_mentions','wm_joins','wm_backs','wm_cites')`, nil
	default:
		return "", errors.New("unknown edge retirement mode")
	}
}

func projectColdEdgeRetire(ctx context.Context, tx *sql.Tx, body json.RawMessage) error {
	p, err := computerevent.DecodeColdEdgeRetire(body)
	if err != nil {
		return err
	}
	predicate, err := ColdEdgePredicate(p.Mode)
	if err != nil {
		return err
	}
	args := make([]any, len(p.EdgeIDs))
	for i, id := range p.EdgeIDs {
		args[i] = id
	}
	marks := strings.Repeat("?,", len(args)-1) + "?"
	_, err = tx.ExecContext(ctx, `DELETE FROM og_edges WHERE edge_id IN (`+marks+`) AND `+predicate, args...)
	return err
}

type RetireColdEdgeReport struct {
	Batches        int   `json:"batches"`
	CandidateEdges int   `json:"candidate_edges"`
	ReclaimedPages int64 `json:"reclaimed_pages"`
}

// ValidateColdEdgeBatches also checks tape scope during a host dry run.
func (s *Store) ValidateColdEdgeBatches(ctx context.Context, batches []computerevent.ColdEdgeRetireProjection) error {
	if s == nil || s.projectionTape == nil {
		return errors.New("cold edge retirement requires a bound projection tape")
	}
	for i, p := range batches {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.Validate(); err != nil {
			return fmt.Errorf("batch %d: %w", i, err)
		}
		if p.ComputerID != s.projectionTape.computerID {
			return fmt.Errorf("batch %d: computer mismatch", i)
		}
	}
	return nil
}

// RetireColdEdgeBatches counts confirmed candidates, including stale IDs.
// An error reclaiming pages leaves that batch committed.
func (s *Store) RetireColdEdgeBatches(ctx context.Context, batches []computerevent.ColdEdgeRetireProjection) (RetireColdEdgeReport, error) {
	var r RetireColdEdgeReport
	if err := s.ValidateColdEdgeBatches(ctx, batches); err != nil {
		return r, err
	}
	for _, p := range batches {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		body, err := json.Marshal(p)
		if err != nil {
			return r, err
		}
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpColdEdgeRetire, Body: body}}); err != nil {
			return r, err
		}
		r.Batches++
		r.CandidateEdges += len(p.EdgeIDs)
		pages, err := s.reclaimFreePagesBounded(ctx, 1024)
		r.ReclaimedPages += pages
		if err != nil {
			return r, err
		}
	}
	return r, ctx.Err()
}
