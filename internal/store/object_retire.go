package store

// Telemetry retirement is a tape operation
// (docs/design/object-graph-redesign-2026-10-30.md sections 11.3 and 11.6).
//
// A ProjectionOpObjectRetire op removes the aged choir.event rows of named
// event kinds from the working store (og_objects, and choir_events for the
// stamped rows). The rows stay on the sealed tape, in the projection batch
// that recorded each of them: only the working-store copy goes. The op names
// a half-open time slice [updated_from, updated_before) of at most 24 hours,
// so live apply and replay remove the same rows at the same tape position,
// and the apply reads only its own slice: the select uses the partial index
// idx_og_objects_choir_event_updated (objectgraph.ChoirEventUpdatedIndex,
// created with the schema at open), which
// needs the literal predicate object_kind = 'choir.event' in the SQL (a bound
// parameter cannot match a partial index predicate). Validation restricts
// object_kind to that value, so the literal is the op's meaning.
//
// An event line's kind is in its metadata ("kind", written by
// buildEventObject), and choir_events keeps it in event_kind. The phase of a
// progress line is in the payload ("payload.phase"; the store keeps the
// payload, not EventRecord.Phase, so runEventEmitter writes it there), with
// metadata.phase as the fallback for a row that carries it only there.
//
// Never touched: the tape, the CAS and the payload stores. The agent traces
// are the owner's data and stay sealed.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// retireDropBatch bounds the ids one derived-key drop and delete handles.
const retireDropBatch = 500

// retireOGTable is the table clause of every slice statement. Without
// statistics SQLite estimates an equality on idx_og_objects_kind_id as a few
// rows and prefers it to the partial index's range, which would read all 2.5
// million events per op and sort them; INDEXED BY pins the partial index. It
// exists whenever the store is open (objectgraph EnsureSchema creates it), and
// every statement that names it carries the literal object_kind predicate the
// index requires.
//
// The index is (event_kind, updated_at, event_phase) over header columns:
// the kind filter is the index key and the phase is tested on the index
// entry, so a slice reads only its own rows' headers and never a body
// (objectgraph.ChoirEventRetireIndex).
const retireOGTable = `og_objects INDEXED BY ` + objectgraph.ChoirEventRetireIndex

// retireOGTableFor is the table clause of p's slice statements: one index
// serves every phase mode.
func retireOGTableFor(p computerevent.ObjectRetireProjection) string {
	_ = p
	return retireOGTable
}

// retireOGPhasePredicate is the og_objects phase test of p, on the typed
// header column event_phase (the writers compute it with
// objectgraph.BodyDerivedSQL, the expression retireEventPhaseSQL evaluated
// over the body on the pre-split layout).
func retireOGPhasePredicate(p computerevent.ObjectRetireProjection) string {
	switch p.Phase {
	case computerevent.ObjectRetirePhaseNone:
		return ` AND event_phase = ''`
	case computerevent.ObjectRetirePhaseSome:
		return ` AND event_phase <> ''`
	}
	return ""
}

// retireEventPhaseSQL is the phase of the event whose body is body and whose
// metadata is meta: the payload's phase, else the metadata's, else ”. A body
// or metadata that is not JSON reads as phaseless rather than failing the
// whole statement (a projection that errors on one row would wedge replay).
func retireEventPhaseSQL(body, meta string) string {
	return objectgraph.ChoirEventPhaseSQLFor(body, meta)
}

// retirePhasePredicate is the choir_events phase test of p, on the typed
// header column event_phase (insertChoirEventRow computes it with
// retireEventPhaseSQL over the body and metadata it writes).
func retirePhasePredicate(p computerevent.ObjectRetireProjection) string {
	switch p.Phase {
	case computerevent.ObjectRetirePhaseNone:
		return ` AND event_phase = ''`
	case computerevent.ObjectRetirePhaseSome:
		return ` AND event_phase <> ''`
	}
	return ""
}

// retireKeepCitedPredicate keeps the rows whose event a stored run acceptance
// cites in its evidence_refs. A body or metadata that is not JSON neither
// cites nor is cited (a statement that errors on one row would wedge replay),
// and the cited set excludes NULL, which would make NOT IN match nothing.
//
// cited, when set, is the run's snapshot of the cited ids (Store.retireCited):
// the predicate then tests against that JSON array bound as one parameter and
// reads no run acceptance. Without it the predicate reads them itself (replay,
// and any apply outside a telemetry run), so the same rows go either way.
func retireKeepCitedPredicate(p computerevent.ObjectRetireProjection, meta string, cited *string) (string, []any) {
	if p.KeepCited != computerevent.ObjectRetireKeepRunAcceptance {
		return "", nil
	}
	if cited != nil {
		return ` AND COALESCE(CASE WHEN json_valid(` + meta + `) THEN CAST(json_extract(` + meta + `, '$.event_id') AS TEXT) END, '') NOT IN (SELECT value FROM json_each(?))`, []any{*cited}
	}
	return ` AND COALESCE(CASE WHEN json_valid(` + meta + `) THEN CAST(json_extract(` + meta + `, '$.event_id') AS TEXT) END, '') NOT IN (
		SELECT CAST(json_extract(e.value, '$.event_id') AS TEXT)
		FROM og_objects ra JOIN og_bodies rb ON rb.obj_id = ra.obj_id, json_each(CASE WHEN json_valid(CAST(rb.body AS TEXT)) THEN CAST(rb.body AS TEXT) ELSE '{}' END, '$.evidence_refs') e
		WHERE ra.object_kind = '` + string(ogKindRunAccept) + `' AND json_extract(e.value, '$.event_id') IS NOT NULL)`, nil
}

func retireKindPlaceholders(p computerevent.ObjectRetireProjection) (string, []any) {
	marks := make([]string, len(p.EventKinds))
	args := make([]any, len(p.EventKinds))
	for i, k := range p.EventKinds {
		marks[i], args[i] = "?", k
	}
	return strings.Join(marks, ","), args
}

// retireOGWhereBase is the og_objects selection of a retire op without the
// keep_cited predicate (and without any json_each): kinds, slice and phase
// only.
func retireOGWhereBase(p computerevent.ObjectRetireProjection, from, before time.Time) (string, []any) {
	marks, kindArgs := retireKindPlaceholders(p)
	where := `object_kind = 'choir.event' AND event_kind IN (` + marks + `) AND updated_at >= ? AND updated_at < ?` +
		retireOGPhasePredicate(p)
	args := append(append([]any{}, kindArgs...), from, before)
	return where, args
}

// retireOGWhere is the og_objects selection of a retire op, with its args.
// The object kind is the literal 'choir.event', never a parameter, so the
// planner can use the partial index (Validate admits no other kind).
func retireOGWhere(p computerevent.ObjectRetireProjection, from, before time.Time, cited *string) (string, []any) {
	where, args := retireOGWhereBase(p, from, before)
	keep, keepArgs := retireKeepCitedPredicate(p, "metadata", cited)
	if keep != "" {
		where += keep
		args = append(args, keepArgs...)
	}
	return where, args
}

// retireTableWhereBase is the choir_events selection of a retire op without
// the keep_cited predicate.
func retireTableWhereBase(p computerevent.ObjectRetireProjection, from, before time.Time) (string, []any) {
	marks, kindArgs := retireKindPlaceholders(p)
	where := `updated_at >= ? AND updated_at < ? AND event_kind IN (` + marks + `)` + retirePhasePredicate(p)
	args := append(append([]any{from, before}, kindArgs...))
	return where, args
}

// retireTableWhere is the choir_events selection of a retire op.
func retireTableWhere(p computerevent.ObjectRetireProjection, from, before time.Time, cited *string) (string, []any) {
	where, args := retireTableWhereBase(p, from, before)
	keep, keepArgs := retireKeepCitedPredicate(p, "metadata", cited)
	if keep != "" {
		where += keep
		args = append(args, keepArgs...)
	}
	return where, args
}

// projectObjectRetire applies a retire op in the batch transaction and
// returns the rows it removed. derived keeps the og_key_index side table in
// step, live and on replay (nil only on the dry run; a choir.event has no
// derived-key family today, so there is nothing to drop, but the drop is
// written for the day it has one).
//
// The op reaches the telemetry partitions too (retirePartitions): a day it
// covers whole is retired at pos, a day it covers in part loses the matching
// rows, through pb.
func projectObjectRetire(ctx context.Context, tx *sql.Tx, body []byte, derived *objectgraph.DerivedKeys, pos uint64, pb *partitionBatch) (int64, error) {
	var cited *string
	if pb != nil {
		cited = pb.cited
		if cited != nil && pb.citedFP != nil {
			// The snapshot is good only while no acceptance changed since it was
			// read; otherwise read them in this transaction, as replay does.
			fp, err := retireCitedFingerprint(ctx, tx)
			if err != nil {
				return 0, fmt.Errorf("object retire: acceptance fingerprint: %w", err)
			}
			if fp != *pb.citedFP {
				cited = nil
				pb.cited = nil // the partitions of this batch read them too
			}
		}
	}
	p, err := computerevent.DecodeObjectRetire(body)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}
	from, before, err := p.Slice()
	if err != nil {
		return 0, fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}
	var removed int64

	where, args := retireOGWhere(p, from, before, cited)
	if derived.Keyed(objectgraph.ObjectKind(p.ObjectKind)) {
		ids, err := retireSelectIDs(ctx, tx, `SELECT canonical_id FROM `+retireOGTableFor(p)+` WHERE `+where, args)
		if err != nil {
			return 0, fmt.Errorf("object retire: select: %w", err)
		}
		for start := 0; start < len(ids); start += retireDropBatch {
			chunk := ids[start:min(start+retireDropBatch, len(ids))]
			marks := make([]string, len(chunk))
			chunkArgs := make([]any, len(chunk))
			for i, id := range chunk {
				derived.Drop(ctx, tx, id)
				marks[i], chunkArgs[i] = "?", id
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id IN (`+strings.Join(marks, ",")+`)`, chunkArgs...)
			if err != nil {
				return 0, fmt.Errorf("object retire: delete: %w", err)
			}
			n, _ := res.RowsAffected()
			removed += n
		}
	} else {
		res, err := tx.ExecContext(ctx, `DELETE FROM `+retireOGTableFor(p)+` WHERE `+where, args...)
		if err != nil {
			return 0, fmt.Errorf("object retire: delete: %w", err)
		}
		n, _ := res.RowsAffected()
		removed += n
	}

	twhere, targs := retireTableWhere(p, from, before, cited)
	res, err := tx.ExecContext(ctx, `DELETE FROM `+choirEventsTable+` WHERE `+twhere, targs...)
	if err != nil {
		return 0, fmt.Errorf("object retire: delete %s: %w", choirEventsTable, err)
	}
	n, _ := res.RowsAffected()
	removed += n
	parts, err := retirePartitions(ctx, tx, p, from, before, pos, pb)
	if err != nil {
		return 0, fmt.Errorf("object retire: %w", err)
	}
	removed += parts
	if removed > 0 {
		log.Printf("store: object retire: removed %d %s rows (kinds=%v slice=[%s,%s) phase=%q reason=%q)",
			removed, p.ObjectKind, p.EventKinds, p.UpdatedFrom, p.UpdatedBefore, p.Phase, p.Reason)
	}
	return removed, nil
}

func retireSelectIDs(ctx context.Context, tx *sql.Tx, query string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// retireMatchExists reports whether any row would be removed by the op: the
// emitter's read-only probe on the read pool, so a slice with nothing to
// retire appends nothing. With keep_cited set, it first runs the cheap
// indexed probe without json_each(?) and only runs the cited-exclusion
// query when the slice holds at least one matching row.
func (s *Store) retireMatchExists(ctx context.Context, p computerevent.ObjectRetireProjection) (bool, error) {
	from, before, err := p.Slice()
	if err != nil {
		return false, err
	}
	if p.KeepCited != "" {
		exists, err := s.retireUnfilteredMatchExists(ctx, p, from, before)
		if err != nil || !exists {
			return false, err
		}
	}
	if retireProbeHook != nil {
		retireProbeHook(p, false)
	}
	cited := s.retireCited.Load()
	where, args := retireOGWhere(p, from, before, cited)
	var one int
	err = s.retireReader().QueryRowContext(ctx, `SELECT 1 FROM `+retireOGTableFor(p)+` WHERE `+where+` LIMIT 1`, args...).Scan(&one)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	twhere, targs := retireTableWhere(p, from, before, cited)
	err = s.retireReader().QueryRowContext(ctx, `SELECT 1 FROM `+choirEventsTable+` WHERE `+twhere+` LIMIT 1`, targs...).Scan(&one)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

// retireUnfilteredMatchExists is the cheap header-only probe: does any row
// of the op's kinds, phase and slice exist, ignoring keep_cited? It binds no
// json_each array.
func (s *Store) retireUnfilteredMatchExists(ctx context.Context, p computerevent.ObjectRetireProjection, from, before time.Time) (bool, error) {
	if retireProbeHook != nil {
		retireProbeHook(p, true)
	}
	var one int
	where, args := retireOGWhereBase(p, from, before)
	err := s.retireReader().QueryRowContext(ctx, `SELECT 1 FROM `+retireOGTableFor(p)+` WHERE `+where+` LIMIT 1`, args...).Scan(&one)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	twhere, targs := retireTableWhereBase(p, from, before)
	err = s.retireReader().QueryRowContext(ctx, `SELECT 1 FROM `+choirEventsTable+` WHERE `+twhere+` LIMIT 1`, targs...).Scan(&one)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

// retireNextSliceStart returns the earliest updated_at >= from and < cutoff
// among rows matching the group's kinds and phase, without json_each(?), or
// the zero time when none exists. Two indexed MIN lookups jump across months
// of empty hours in one statement each: the og_objects query rides the
// partial idx_og_objects_choir_event_retire index and the choir_events query
// rides idx_choir_events_kind_updated_phase.
func (s *Store) retireNextSliceStart(ctx context.Context, g telemetryRetireGroup, from, cutoff time.Time) (time.Time, error) {
	if !from.Before(cutoff) {
		return time.Time{}, nil
	}
	p := g.projection(from, cutoff)
	marks, kindArgs := retireKindPlaceholders(p)
	queries := []struct {
		sql  string
		args []any
	}{
		{
			`SELECT MIN(updated_at) FROM og_objects INDEXED BY ` + objectgraph.ChoirEventRetireIndex +
				` WHERE object_kind = 'choir.event' AND event_kind IN (` + marks + `) AND updated_at >= ? AND updated_at < ?` +
				retireOGPhasePredicate(p),
			append(append([]any{}, kindArgs...), from, cutoff),
		},
		{
			`SELECT MIN(updated_at) FROM ` + choirEventsTable + ` INDEXED BY idx_choir_events_kind_updated_phase` +
				` WHERE event_kind IN (` + marks + `) AND updated_at >= ? AND updated_at < ?` +
				retirePhasePredicate(p),
			append(append([]any{}, kindArgs...), from, cutoff),
		},
	}
	var next time.Time
	for _, q := range queries {
		var raw any
		if err := s.retireReader().QueryRowContext(ctx, q.sql, q.args...).Scan(&raw); err != nil {
			return time.Time{}, err
		}
		t, err := retireParseTime(raw)
		if err != nil {
			return time.Time{}, err
		}
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	return next, nil
}

// retireOldest is the oldest updated_at of any choir.event row before cutoff
// (the kind is not filtered: an over-approximation that keeps the query on
// the partial index), or the zero time when there is none.
func (s *Store) retireOldest(ctx context.Context, cutoff time.Time) (time.Time, error) {
	var oldest time.Time
	for _, q := range []string{
		`SELECT MIN(updated_at) FROM og_objects INDEXED BY ` + objectgraph.ChoirEventUpdatedIndex + ` WHERE object_kind = 'choir.event' AND updated_at < ?`,
		`SELECT MIN(updated_at) FROM ` + choirEventsTable + ` WHERE updated_at < ?`,
	} {
		var raw any
		if err := s.retireReader().QueryRowContext(ctx, q, cutoff).Scan(&raw); err != nil {
			return time.Time{}, err
		}
		t, err := retireParseTime(raw)
		if err != nil {
			return time.Time{}, err
		}
		if !t.IsZero() && (oldest.IsZero() || t.Before(oldest)) {
			oldest = t
		}
	}
	return oldest, nil
}

// retireReader is the read pool, or the write handle where there is none: the
// emitter's probes run outside any write transaction.
func (s *Store) retireReader() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

// retireParseTime reads a MIN(updated_at) result: nil for no row, a time, or
// the driver's text form.
func retireParseTime(raw any) (time.Time, error) {
	switch v := raw.(type) {
	case nil:
		return time.Time{}, nil
	case time.Time:
		return v.UTC(), nil
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02 15:04:05.999999999"} {
			if t, err := time.Parse(layout, v); err == nil {
				return t.UTC(), nil
			}
		}
		return time.Time{}, fmt.Errorf("store: unreadable updated_at %q", v)
	case []byte:
		return retireParseTime(string(v))
	}
	return time.Time{}, fmt.Errorf("store: unreadable updated_at of type %T", raw)
}

// citedEventIDsJSON reads the event ids the stored run acceptances cite, once,
// as the JSON array the retire predicate binds: the json_each pass over every
// acceptance body that each statement used to repeat (about 600 MB read per op
// on the paper, docs/problems/telemetry-retirement-reads-14gb-per-run-2026-11-01.md).
func citedEventIDsJSON(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (*string, error) {
	ids, err := citedEventIDs(ctx, q)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(append([]string{}, ids...))
	if err != nil {
		return nil, err
	}
	out := string(raw)
	return &out, nil
}

// retireRowBound returns the end of the slice [from, end) cut so that it holds
// about telemetryRetireMaxRows matching rows: the updated_at of the row that
// many past the start, in either table, when that is after from and before end;
// else end. The op names the cut slice, so the bound is on the tape.
func (s *Store) retireRowBound(ctx context.Context, p computerevent.ObjectRetireProjection, from, end time.Time) (time.Time, error) {
	if telemetryRetireMaxRows <= 0 {
		return end, nil
	}
	cited := s.retireCited.Load()
	where, args := retireOGWhere(p, from, end, cited)
	twhere, targs := retireTableWhere(p, from, end, cited)
	cut := end
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`SELECT updated_at FROM ` + retireOGTableFor(p) + ` WHERE ` + where + ` ORDER BY updated_at LIMIT 1 OFFSET ?`, args},
		{`SELECT updated_at FROM ` + choirEventsTable + ` WHERE ` + twhere + ` ORDER BY updated_at LIMIT 1 OFFSET ?`, targs},
	} {
		var raw any
		err := s.retireReader().QueryRowContext(ctx, q.sql, append(append([]any{}, q.args...), telemetryRetireMaxRows)...).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return time.Time{}, err
		}
		at, err := retireParseTime(raw)
		if err != nil {
			return time.Time{}, err
		}
		if at.After(from) && at.Before(cut) {
			cut = at
		}
	}
	return cut, nil
}

// retireCitedFingerprint names the state of the run acceptances: a hash over
// every acceptance's canonical id, content hash (which covers its body, so the
// ids it cites), tombstone and superseded_by, in id order. The cited-id snapshot
// of a telemetry run is used by an apply only while this is unchanged, so an
// acceptance recorded or changed after the snapshot is read by the apply from its
// own transaction, as replay reads it at the op's position: live and replay then
// keep the same rows. Nothing in it depends on a clock, so a clock stepping back
// cannot hide a change. Cost: one pass over the acceptance headers (no bodies).
const retireCitedFingerprintSQL = `SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT COALESCE(canonical_id, '') || ':' || COALESCE(content_hash, '') || ':' || COALESCE(tombstone, 0) || ':' || COALESCE(superseded_by, '') AS x FROM og_objects WHERE object_kind = '` + string(ogKindRunAccept) + `' ORDER BY canonical_id)`

func retireCitedFingerprint(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (string, error) {
	var joined string
	if err := q.QueryRowContext(ctx, retireCitedFingerprintSQL).Scan(&joined); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(joined))
	return hex.EncodeToString(sum[:]), nil
}
