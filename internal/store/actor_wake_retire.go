package store

// Actor wake outbox retirement is a tape operation, like telemetry retirement
// (object_retire.go, telemetry_retire.go).
//
// A ProjectionOpActorWakeRetire op removes aged, delivered choir.actor_wake_outbox
// rows from the working store: rows that are projected (json_type(metadata,
// '$.projected') = 'true'), carry no fate (json_extract(metadata, '$.fate') IS
// NULL), are not tombstoned and are older than 7 days. No production reader
// reads them: ListUnprojectedActorWakes reads projected = false and
// ListExhaustedActorWakes reads fate = dispatch_exhausted, which stays along
// with fate = interrupted_by_restart (the crash rule reads it). The rows stay
// on the sealed tape, in the projection batch that recorded each of them: only
// the working-store copy and its derived keys go. The op names a half-open
// time slice [updated_from, updated_before) of at most 24 hours, so live apply
// and replay remove the same rows at the same tape position, and the apply
// reads only its own slice through the partial index
// idx_og_objects_actor_wake_outbox_updated
// (objectgraph.ActorWakeOutboxRetireIndex, created with the schema at open),
// which needs the literal predicate object_kind = 'choir.actor_wake_outbox' in
// the SQL (a bound parameter cannot match a partial index predicate).
//
// Never touched: the tape, the CAS, choir_events, telemetry partitions, the
// actor log and the payload stores.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	actorWakeRetireKind = computerevent.ActorWakeRetireKindOutbox
	// actorWakeRetireWindow is how long a delivered outbox row stays before
	// it is retired.
	actorWakeRetireWindow = computerevent.ActorWakeRetireWindow
	// actorWakeRetireSlice is the longest slice one op covers
	// (computerevent.ActorWakeRetireMaxSlice).
	actorWakeRetireSlice = computerevent.ActorWakeRetireMaxSlice
	// actorWakeRetireTable is the table clause of every slice statement.
	// Without statistics SQLite estimates an equality on idx_og_objects_kind_id
	// as a few rows and prefers it to the partial index's range, which would
	// read every outbox row per op and sort them; INDEXED BY pins the partial
	// index. It exists whenever the store is open (objectgraph EnsureSchema
	// creates it), and every statement that names it carries the literal
	// object_kind predicate the index requires.
	actorWakeRetireTable = `og_objects INDEXED BY ` + objectgraph.ActorWakeOutboxRetireIndex
	// actorWakeRetireRowPredicate is the delivered, no-fate metadata test on
	// the header columns only (metadata is a header column).
	actorWakeRetireRowPredicate = `json_valid(metadata) AND json_type(metadata, '$.projected') = 'true' AND json_extract(metadata, '$.fate') IS NULL`
)

// actorWakeRetireSliceWhere is the og_objects selection of one retire slice:
// the literal kind predicate the partial index needs, the tombstone check and
// the metadata test, over the half-open updated_at bounds.
func actorWakeRetireSliceWhere() string {
	return `object_kind = '` + actorWakeRetireKind + `' AND tombstone = 0 AND updated_at >= ? AND updated_at < ? AND ` + actorWakeRetireRowPredicate
}

var (
	// actorWakeRetireMaxRows is the most rows one op deletes: the emitter
	// records it as MaxRows on the op body, and the apply selects matching
	// rows ordered by (updated_at, canonical_id) LIMIT EffectiveMaxRows, a
	// strict total order. A dense slice is many bounded ops, not one
	// transaction holding the one writer. The slice and bound are recorded on
	// the op, so replay deletes the same rows even when more rows share one
	// updated_at; the emitter re-probes from the slice start so the rest of a
	// tie drains in following ops.
	actorWakeRetireMaxRows = 5000
	// actorWakeRetireMaxOps bounds the ops one pass appends; the next wake
	// continues.
	actorWakeRetireMaxOps = 2000
	// actorWakeRetireReclaimEveryOps is how many committed retire ops between
	// bounded interim incremental_vacuum calls, so a long pass interrupted by
	// a deploy does not pin freed pages in state.db.
	actorWakeRetireReclaimEveryOps = 25
	// actorWakeRetireInterimVacuumMaxPages bounds the pages one interim or
	// end-of-pass reclaim returns, about 256 MiB at 4 KiB pages.
	actorWakeRetireInterimVacuumMaxPages = 65536
)

// actorWakeRetireOldest returns the oldest updated_at of a matching row before
// cutoff, using an indexed MIN lookup to skip over every non-matching row of
// any age, or the zero time when none exists.
func (s *Store) actorWakeRetireOldest(ctx context.Context, cutoff time.Time) (time.Time, error) {
	var raw any
	q := `SELECT MIN(updated_at) FROM ` + actorWakeRetireTable +
		` WHERE object_kind = '` + actorWakeRetireKind + `' AND tombstone = 0 AND updated_at < ? AND ` + actorWakeRetireRowPredicate
	if err := s.retireReader().QueryRowContext(ctx, q, cutoff).Scan(&raw); err != nil {
		return time.Time{}, err
	}
	return retireParseTime(raw)
}

// actorWakeRetireNextStart returns the earliest matching updated_at in
// [from, cutoff), or the zero time when none exists, jumping empty gaps in
// one indexed MIN lookup instead of probing every slice. The emitter probes
// from the start of the op it just appended, so rows sharing that timestamp
// beyond the op's MaxRows are drained by the next bounded op, and once none
// remain at from the probe jumps forward.
func (s *Store) actorWakeRetireNextStart(ctx context.Context, from, cutoff time.Time) (time.Time, error) {
	var raw any
	q := `SELECT MIN(updated_at) FROM ` + actorWakeRetireTable + ` WHERE ` + actorWakeRetireSliceWhere()
	if err := s.retireReader().QueryRowContext(ctx, q, from, cutoff).Scan(&raw); err != nil {
		return time.Time{}, err
	}
	return retireParseTime(raw)
}

// actorWakeRetireSliceExists is the cheap indexed EXISTS probe for one slice.
func (s *Store) actorWakeRetireSliceExists(ctx context.Context, from, before time.Time) (bool, error) {
	var one int
	q := `SELECT 1 FROM ` + actorWakeRetireTable + ` WHERE ` + actorWakeRetireSliceWhere() + ` LIMIT 1`
	err := s.retireReader().QueryRowContext(ctx, q, from, before).Scan(&one)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

// actorWakeRetireRowBound returns the end of the slice [from, end) cut so that
// it holds about actorWakeRetireMaxRows matching rows: the updated_at of the
// row that many past the start, when that is after from and before end; else
// end. The op names the cut slice, so the bound is on the tape and the apply
// reads no clock.
func (s *Store) actorWakeRetireRowBound(ctx context.Context, from, end time.Time) (time.Time, error) {
	maxRows := actorWakeRetireMaxRows
	if maxRows <= 0 {
		maxRows = computerevent.ActorWakeRetireMaxRows
	}
	var raw any
	q := `SELECT updated_at FROM ` + actorWakeRetireTable + ` WHERE ` + actorWakeRetireSliceWhere() +
		` ORDER BY updated_at LIMIT 1 OFFSET ?`
	err := s.retireReader().QueryRowContext(ctx, q, from, end, maxRows).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return end, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	at, err := retireParseTime(raw)
	if err != nil {
		return time.Time{}, err
	}
	if at.After(from) && at.Before(end) {
		return at, nil
	}
	return end, nil
}

// reclaimActorWakeRetireInterim runs one bounded incremental reclaim and logs
// what it returned. It never starts when ctx is already done, so a cancelled
// shutdown exits promptly instead of sitting in vacuum pacing.
func (s *Store) reclaimActorWakeRetireInterim(ctx context.Context) {
	if s == nil || ctx.Err() != nil {
		return
	}
	freed, err := s.reclaimFreePagesBounded(ctx, actorWakeRetireInterimVacuumMaxPages)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("store: incremental vacuum (actor wake outbox retirement): after %d pages: %v", freed, err)
		}
		return
	}
	if freed > 0 {
		log.Printf("store: incremental vacuum (actor wake outbox retirement): %d pages returned", freed)
	}
}

// projectActorWakeRetire applies a retire op in the batch transaction and
// returns the rows it removed. derived keeps the og_key_index side table in
// step, live and on replay (nil only on the dry run, which never applies the
// op). No wall clock is read: the slice bounds and row bound come from the op
// body, and recordedAt is the trusted time the tape recorded the event (zero
// only for a low-level projection without an event). The select orders by
// (updated_at, canonical_id) with LIMIT EffectiveMaxRows, a strict total
// order, so live apply and replay delete the same <= MaxRows rows even when
// more rows share one updated_at.
func projectActorWakeRetire(ctx context.Context, tx *sql.Tx, body []byte, derived *objectgraph.DerivedKeys, recordedAt time.Time) (int64, error) {
	p, err := computerevent.DecodeActorWakeRetire(body)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}
	from, before, err := p.Slice()
	if err != nil {
		return 0, fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}
	if err := p.ValidateRecordedAt(recordedAt); err != nil {
		return 0, fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}
	ids, err := retireSelectIDs(ctx, tx,
		`SELECT canonical_id FROM `+actorWakeRetireTable+` WHERE `+actorWakeRetireSliceWhere()+` ORDER BY updated_at ASC, canonical_id ASC LIMIT ?`,
		[]any{from, before, p.EffectiveMaxRows()})
	if err != nil {
		return 0, fmt.Errorf("actor wake outbox retire: select: %w", err)
	}
	keyed := derived != nil && derived.Keyed(objectgraph.ActorWakeOutboxKind)
	var removed int64
	for start := 0; start < len(ids); start += retireDropBatch {
		chunk := ids[start:min(start+retireDropBatch, len(ids))]
		for _, id := range chunk {
			if keyed {
				derived.Drop(ctx, tx, id)
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, id)
			if err != nil {
				return 0, fmt.Errorf("actor wake outbox retire: delete: %w", err)
			}
			n, _ := res.RowsAffected()
			removed += n
		}
	}
	if removed > 0 {
		log.Printf("store: actor wake outbox retire: removed %d rows (slice=[%s,%s) reason=%q)",
			removed, p.UpdatedFrom, p.UpdatedBefore, p.Reason)
	}
	return removed, nil
}

// RetireActorWakeOutbox appends retire ops for the aged delivered outbox rows
// older than 7 days. For each pass it finds the oldest matching row (read
// pool, outside any write transaction), builds a slice of at most 24 hours cut
// at about actorWakeRetireMaxRows rows, records that slice and MaxRows
// explicitly in the op body, and appends it through the bound projection
// tape. After each op it re-probes from the slice start so rows sharing a
// dense updated_at drain across bounded ops; the select is ordered by
// (updated_at, canonical_id) LIMIT MaxRows, so live apply and replay delete
// the same rows. It jumps empty gaps with an indexed MIN lookup, bounds the
// ops per pass at actorWakeRetireMaxOps, rests between ops with the telemetry
// retirement duty cycle, and reclaims freed pages every few ops and at the end
// of the pass. It returns the ops appended. A store with no bound projection
// tape retires nothing (the test seam keeps no tape, and a delete outside the
// tape would break replay).
func (s *Store) RetireActorWakeOutbox(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.projectionTape == nil {
		return 0, nil
	}
	cutoff := now.UTC().Add(-actorWakeRetireWindow)
	appended := 0
	var cursor time.Time
	defer func() {
		if appended > 0 {
			s.reclaimActorWakeRetireInterim(ctx)
		}
	}()
	for appended < actorWakeRetireMaxOps {
		if err := ctx.Err(); err != nil {
			return appended, err
		}
		var next time.Time
		var err error
		if cursor.IsZero() {
			next, err = s.actorWakeRetireOldest(ctx, cutoff)
		} else {
			next, err = s.actorWakeRetireNextStart(ctx, cursor, cutoff)
		}
		if err != nil {
			return appended, err
		}
		if next.IsZero() || !next.Before(cutoff) {
			break
		}
		from := next.UTC()
		end := from.Add(actorWakeRetireSlice)
		if end.After(cutoff) {
			end = cutoff
		}
		exists, err := s.actorWakeRetireSliceExists(ctx, from, end)
		if err != nil {
			return appended, err
		}
		if !exists {
			// The row MIN saw disappeared under us; move on to the next one.
			cursor = end
			continue
		}
		cut, err := s.actorWakeRetireRowBound(ctx, from, end)
		if err != nil {
			return appended, err
		}
		end = cut
		p := computerevent.ActorWakeRetireProjection{
			ObjectKind:    actorWakeRetireKind,
			UpdatedFrom:   from.Format(time.RFC3339Nano),
			UpdatedBefore: end.Format(time.RFC3339Nano),
			MaxRows:       actorWakeRetireMaxRows,
			Reason:        "actor wake outbox retirement: delivered older than 7 days",
		}
		if err := p.Validate(); err != nil {
			return appended, err
		}
		body, err := json.Marshal(p)
		if err != nil {
			return appended, err
		}
		opStart := time.Now()
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpActorWakeRetire, Body: body}}); err != nil {
			return appended, err
		}
		appended++
		if ctx.Err() == nil && actorWakeRetireReclaimEveryOps > 0 && appended%actorWakeRetireReclaimEveryOps == 0 {
			s.reclaimActorWakeRetireInterim(ctx)
		}
		rest := max(telemetryRetireChunkPause, time.Duration(telemetryRetireRest*float64(time.Since(opStart))))
		select {
		case <-ctx.Done():
			return appended, ctx.Err()
		case <-time.After(rest):
		}
		// Re-probe from the slice start, not its end: an op deletes at most
		// MaxRows matching rows ordered by (updated_at, canonical_id), so rows
		// sharing `from` (or any rows left in the slice) are drained by
		// following bounded ops. Each op deletes at least one matching row (or
		// the probe finds none), so the loop always progresses.
		cursor = from
	}
	if appended > 0 {
		log.Printf("store: actor wake outbox retirement: %d ops appended", appended)
	}
	return appended, nil
}
