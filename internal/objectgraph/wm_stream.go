package objectgraph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// A missing body must remain visible as corruption. The scope index yields
// canonical order within each kind without sorting the joined bodies.
const scopeBodiesSQL = `SELECT h.canonical_id,h.content_hash,h.tombstone,b.obj_id,b.body
 FROM og_objects h INDEXED BY idx_og_objects_owner_computer_kind
 LEFT JOIN og_bodies b ON b.obj_id=h.obj_id
 WHERE h.owner_id=? AND h.computer_id=? AND h.object_kind=?
 ORDER BY h.canonical_id`

// VisitScopeBodies feeds a private snapshot builder. Only kind, canonical ID,
// content hash and decoded body are supplied. Ordering between kinds is
// unspecified. The visitor must not reenter the store and must discard all
// results on any error, including one returned by the final read commit.
func (b *ScopedBackend) VisitScopeBodies(ctx context.Context, owner, computer string, kinds []ObjectKind, visit func(Object) error) (result error) {
	owner, computer = strings.TrimSpace(owner), strings.TrimSpace(computer)
	if b == nil || b.readStore == nil || owner == "" || computer == "" || len(kinds) == 0 || visit == nil {
		return fmt.Errorf("objectgraph: invalid body scan")
	}
	ctx = ensureReader(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkReadKinds(ctx, kinds); err != nil {
		return err
	}
	kinds = slices.Clone(kinds)
	slices.Sort(kinds)
	kinds = slices.Compact(kinds)
	s, ok := b.readStore.(*SQLStore)
	if !ok {
		objs, err := b.LoadScope(ctx, owner, computer, kinds)
		if err != nil {
			return err
		}
		for _, obj := range objs {
			if err := ctx.Err(); err != nil {
				return err
			}
			if obj.Tombstone {
				continue
			}
			if err := visit(obj); err != nil {
				return err
			}
		}
		return nil
	}
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph: nil scope reader")
	}

	start := time.Now()
	count := 0
	phase := "slot"
	var slotWait time.Duration
	defer func() {
		outcome := "ok"
		if result != nil {
			switch {
			case errors.Is(result, ErrStreamWAL):
				outcome = "wal_pressure"
			case errors.Is(result, ErrStreamStalled):
				outcome = "stalled"
			default:
				outcome = classifySnapshotFailureErr(ctx, result)
			}
		}
		log.Printf("objectgraph: scope body scan rows=%d elapsed=%s success=%t slot_wait=%s phase=%s outcome=%s", count, time.Since(start).Round(time.Millisecond), phase == "done" && result == nil, slotWait.Round(time.Millisecond), phase, outcome)
	}()
	var release func()
	var err error
	if s.stream != nil {
		release, err = acquireReadSlot(ctx, s.stream.slot)
	} else {
		release, err = s.acquireSnapshotSlot(ctx)
	}
	slotWait = time.Since(start)
	if err != nil {
		return err
	}
	defer release()
	phase = "gap"
	if s.beforeSnapshot != nil {
		s.beforeSnapshot(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	var progress atomic.Uint64
	var check func() error
	if s.stream != nil {
		phase = "guard"
		check = s.stream.newCheck()
		if err := check(); err != nil {
			return err
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		defer func() {
			if cause := context.Cause(ctx); cause != nil {
				result = cause
			}
		}()
		defer s.stream.watch(ctx, cancel, &progress, check)()
	}
	phase = "begin"
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, k := range kinds {
		phase = "query"
		rows, err := tx.QueryContext(ctx, scopeBodiesSQL, owner, computer, string(k))
		if err != nil {
			return fmt.Errorf("scope body query: %w", err)
		}
		phase = "scan"
		for rows.Next() {
			o := Object{ObjectKind: k}
			var id sql.NullInt64
			if err = rows.Scan(&o.CanonicalID, &o.ContentHash, &o.Tombstone, &id, ScanBody(&o.Body)); err != nil {
				break
			}
			if !id.Valid {
				err = fmt.Errorf("%w: %s", ErrMissingBody, o.CanonicalID)
				break
			}
			progress.Add(1)
			if o.Tombstone {
				continue
			}
			if err = visit(o); err != nil {
				phase = "decode"
				break
			}
			count++
		}
		closeErr := rows.Close()
		if err == nil {
			err = rows.Err()
		}
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return fmt.Errorf("scope body scan after %d rows in %s: %w", count, time.Since(start).Round(time.Millisecond), err)
		}
	}
	if check != nil {
		phase = "guard"
		// The final sample must not race a periodic check.
		if err := check(); err != nil {
			return err
		}
	}
	phase = "commit"
	err = tx.Commit()
	if err == nil {
		phase = "done"
	}
	return err
}
