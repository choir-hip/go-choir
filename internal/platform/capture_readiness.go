package platform

// Host-observed capture arrival and first-eligibility readiness (K27 GAP-N0-1,
// docs/problems/k27-n0-capture-readiness-and-embedding-usage-producers-2026-12-29.md).
//
// Authority and custody: corpusd is the sole writer of capture_readiness in
// PostgreSQL `graph` (Store B). Records hold identity, host-observed arrival
// (ingested_at), host-observed first eligibility (ready_at: vector_stored,
// vector_refused, or owner_excluded), provenance, sanitized refusal class,
// redelivery count, and a boolean owner_private flag — NEVER raw private
// material (no titles, URLs, bodies, leads, snippets, or label payloads).
//
// Historic captures written before this seam never have ingested_at or ready_at
// fabricated from guest-claimed fetched_at, published_at, og_objects.created_at,
// or vec_captures.embedded_on: missing observations stay NULL and report
// explicit missing status.
//
// Rollback: DROP TABLE IF EXISTS capture_readiness.

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	captureReadinessTable = "capture_readiness"
	CaptureReadinessPath  = "/internal/platform/vectors/capture-readiness"

	// First-eligibility readiness reasons.
	CaptureReadyReasonVectorStored  = "vector_stored"
	CaptureReadyReasonVectorRefused = "vector_refused"
	CaptureReadyReasonOwnerExcluded = "owner_excluded"

	// Explicit observation statuses (missing observations are never fabricated).
	ObservationStatusObserved = "observed"
	ObservationStatusWaiting  = "waiting"
	ObservationStatusMissing  = "missing"

	// Derived availability statuses for read/export consumers.
	CaptureAvailabilityReady              = "ready"
	CaptureAvailabilityWaiting            = "waiting"
	CaptureAvailabilityMissingObservation = "missing_observation"
	CaptureAvailabilityExcludedPrivate    = "excluded_private"

	// Current og_objects lifecycle state of a capture alongside its immutable
	// historical readiness evidence.
	CaptureObjectStateLive       = "live"
	CaptureObjectStateTombstoned = "tombstoned"
	CaptureObjectStateSuperseded = "superseded"
	CaptureObjectStateAbsent     = "absent"

	// Provenance sources for ingestion and readiness transitions.
	CaptureIngestSourceWrite         = "capture_write"
	CaptureIngestSourcePut           = "object_put"
	CaptureReadySourceWorkerFast     = "worker_fast"
	CaptureReadySourceWorkerBackfill = "worker_backfill"
	CaptureReadySourceVectorImport   = "vector_import"
	CaptureReadySourceIngest         = "capture_ingest"
	CaptureReadySourceObjectUpdate   = "object_update"

	// Sanitized refusal classes (never raw capture text or upstream bodies).
	CaptureRefusalClassInputTooLarge = "input_too_large"
	CaptureRefusalClassEmptyInput    = "empty_input"
	CaptureRefusalClassOther         = "refused"

	captureReadinessDefaultLimit = 100
	captureReadinessMaxLimit     = 500
	captureReadinessWriteTimeout = 2 * time.Second
)

const captureReadinessDDL = `
CREATE TABLE IF NOT EXISTS capture_readiness (
	capture_id        TEXT COLLATE "C" NOT NULL PRIMARY KEY,
	owner_id          TEXT NOT NULL,
	computer_id       TEXT NOT NULL DEFAULT '',
	ingested_at       TIMESTAMPTZ NULL,
	ingested_source   TEXT NOT NULL DEFAULT '',
	ready_at          TIMESTAMPTZ NULL,
	ready_reason      TEXT NOT NULL DEFAULT '',
	ready_source      TEXT NOT NULL DEFAULT '',
	ready_model       TEXT NOT NULL DEFAULT '',
	ready_error_class TEXT NOT NULL DEFAULT '',
	redelivery_count  INTEGER NOT NULL DEFAULT 0,
	last_seen_at      TIMESTAMPTZ NOT NULL,
	owner_private     BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX IF NOT EXISTS idx_capture_readiness_scope_id
 ON capture_readiness (owner_id, computer_id, capture_id) INCLUDE (ingested_at, ready_at, owner_private);
CREATE INDEX IF NOT EXISTS idx_capture_readiness_scope_ingested
	ON capture_readiness (owner_id, computer_id, ingested_at DESC NULLS LAST, capture_id DESC);
CREATE INDEX IF NOT EXISTS idx_capture_readiness_scope_ready
	ON capture_readiness (owner_id, computer_id, ready_at DESC NULLS LAST, capture_id DESC);
`

func (s *Store) ensureCaptureReadinessTable(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("capture readiness: nil store")
	}
	if s.retrievalState.captureReadinessReady.Load() {
		return nil
	}
	s.retrievalState.captureReadinessMu.Lock()
	defer s.retrievalState.captureReadinessMu.Unlock()
	if s.retrievalState.captureReadinessReady.Load() {
		return nil
	}
	if _, err := s.corpus().ExecContext(ctx, captureReadinessDDL); err != nil {
		return fmt.Errorf("create capture readiness table: %w", err)
	}
	s.retrievalState.captureReadinessReady.Store(true)
	return nil
}

// captureReadinessTableExists performs a read-only catalog lookup (no DDL) so
// read paths never run DDL. Returns (false, err) on query/context errors so
// callers like ListCaptureReadiness fail closed instead of treating a DB error
// as an absent table.
func (s *Store) captureReadinessTableExists(ctx context.Context) (bool, error) {
	if s == nil {
		return false, fmt.Errorf("capture readiness: nil store")
	}
	if s.retrievalState.captureReadinessReady.Load() {
		return true, nil
	}
	var exists bool
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('capture_readiness') IS NOT NULL`).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		s.retrievalState.captureReadinessReady.Store(true)
	}
	return exists, nil
}

// PurgeCaptureReadinessOwner deletes capture_readiness rows owned by userID.
// Uses unqualified to_regclass resolution matching captureReadinessDDL/search_path
// and propagates catalog lookup errors rather than silently skipping purge.
func (s *Store) PurgeCaptureReadinessOwner(ctx context.Context, userID string) (int64, error) {
	if s == nil {
		return 0, nil
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return 0, nil
	}
	var reg *string
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass($1)::text`, captureReadinessTable).Scan(&reg); err != nil {
		return 0, fmt.Errorf("check %s: %w", captureReadinessTable, err)
	}
	if reg == nil {
		return 0, nil
	}
	res, err := s.corpus().ExecContext(ctx, `DELETE FROM capture_readiness WHERE owner_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// CaptureReadinessWriteErrors returns the count of capture_readiness write
// failures observed by this process (non-blocking telemetry health signal).
func (s *Store) CaptureReadinessWriteErrors() int64 {
	if s == nil {
		return 0
	}
	return s.vec.readinessWriteErrors.Load()
}

func (s *Store) ensureCaptureReadinessTableBestEffort(ctx context.Context) {
	if s == nil {
		return
	}
	if err := s.ensureCaptureReadinessTable(ctx); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness ensure: %v", err)
	}
}

func (s *Store) execCaptureReadinessSavepoint(ctx context.Context, tx *sql.Tx, label string, fn func(exec sqlExecer) error) {
	if s == nil || tx == nil {
		return
	}
	if _, err := tx.ExecContext(ctx, `SAVEPOINT sp_capture_readiness`); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness %s savepoint: %v", label, err)
		return
	}
	if err := fn(tx); err != nil {
		_, _ = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT sp_capture_readiness`)
		_, _ = tx.ExecContext(ctx, `RELEASE SAVEPOINT sp_capture_readiness`)
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness %s rollback: %v", label, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `RELEASE SAVEPOINT sp_capture_readiness`); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness %s release: %v", label, err)
	}
}

func (s *Store) insertCaptureIngestedRows(ctx context.Context, exec sqlExecer, source string, objs ...objectgraph.Object) error {
	now := s.clockNow().UTC().Truncate(time.Microsecond)
	if source == "" {
		source = CaptureIngestSourcePut
	}
	for _, obj := range objs {
		if obj.ObjectKind != objectgraph.WebCaptureObjectKind || strings.TrimSpace(obj.CanonicalID) == "" {
			continue
		}
		private := captureMetadataIsOwnerPrivate(obj.Metadata)
		live := !obj.Tombstone && strings.TrimSpace(obj.SupersededBy) == ""
		var readyAt any
		readyReason, readySource := "", ""
		if live && private {
			readyAt = now
			readyReason = CaptureReadyReasonOwnerExcluded
			readySource = CaptureReadySourceIngest
		}
		if _, err := exec.ExecContext(ctx, `INSERT INTO capture_readiness
			(capture_id, owner_id, computer_id, ingested_at, ingested_source, ready_at, ready_reason, ready_source, ready_model, ready_error_class, redelivery_count, last_seen_at, owner_private)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', '', 0, ?, ?)
			ON CONFLICT (capture_id) DO UPDATE SET
				ingested_at = COALESCE(capture_readiness.ingested_at, EXCLUDED.ingested_at),
				ingested_source = CASE WHEN capture_readiness.ingested_at IS NULL THEN EXCLUDED.ingested_source ELSE capture_readiness.ingested_source END,
				ready_at = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_at ELSE capture_readiness.ready_at END,
				ready_reason = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_reason ELSE capture_readiness.ready_reason END,
				ready_source = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_source ELSE capture_readiness.ready_source END,
				owner_private = capture_readiness.owner_private OR EXCLUDED.owner_private,
				last_seen_at = GREATEST(capture_readiness.last_seen_at, EXCLUDED.last_seen_at)`,
			obj.CanonicalID, obj.OwnerID, obj.ComputerID, now, source, readyAt, readyReason, readySource, now, private); err != nil {
			return fmt.Errorf("ingest capture=%s: %w", obj.CanonicalID, err)
		}
	}
	return nil
}

// recordCaptureIngestedTxSavepoint persists host-observed ingestion time inside
// the object write transaction using a SAVEPOINT so normal writes commit
// og_objects + capture_readiness atomically while any readiness failure rolls
// back only the savepoint and never breaks capture writes.
func (s *Store) recordCaptureIngestedTxSavepoint(ctx context.Context, tx *sql.Tx, source string, objs ...objectgraph.Object) {
	if s == nil || len(objs) == 0 {
		return
	}
	s.execCaptureReadinessSavepoint(ctx, tx, "ingest", func(exec sqlExecer) error {
		return s.insertCaptureIngestedRows(ctx, exec, source, objs...)
	})
}

func (s *Store) updateCaptureObjectReadinessRows(ctx context.Context, exec sqlExecer, objs ...objectgraph.Object) error {
	now := s.clockNow().UTC().Truncate(time.Microsecond)
	for _, obj := range objs {
		if obj.ObjectKind != objectgraph.WebCaptureObjectKind || strings.TrimSpace(obj.CanonicalID) == "" {
			continue
		}
		private := captureMetadataIsOwnerPrivate(obj.Metadata)
		live := !obj.Tombstone && strings.TrimSpace(obj.SupersededBy) == ""
		// Never transfer a previous scope's observations to the new one.
		_, err := exec.ExecContext(ctx, `DELETE FROM capture_readiness WHERE capture_id = ? AND (owner_id <> ? OR computer_id <> ?)`, obj.CanonicalID, obj.OwnerID, obj.ComputerID)
		if err != nil {
			return fmt.Errorf("discard moved observation: %w", err)
		}
		if live && private {
			_, err = exec.ExecContext(ctx, `UPDATE capture_readiness SET
				owner_private = TRUE,
				ready_at = CASE WHEN ready_at IS NULL THEN GREATEST(?, COALESCE(ingested_at, ?)) ELSE ready_at END,
				ready_reason = CASE WHEN ready_at IS NULL THEN ? ELSE ready_reason END,
				ready_source = CASE WHEN ready_at IS NULL THEN ? ELSE ready_source END,
				last_seen_at = GREATEST(last_seen_at, ?)
				WHERE capture_id = ?`,
				now, now, CaptureReadyReasonOwnerExcluded, CaptureReadySourceObjectUpdate, now, obj.CanonicalID)
		} else if private {
			_, err = exec.ExecContext(ctx, `UPDATE capture_readiness SET
				owner_private = TRUE,
				last_seen_at = GREATEST(last_seen_at, ?)
				WHERE capture_id = ?`,
				now, obj.CanonicalID)
		} else {
			_, err = exec.ExecContext(ctx, `UPDATE capture_readiness SET
				last_seen_at = GREATEST(last_seen_at, ?)
				WHERE capture_id = ?`,
				now, obj.CanonicalID)
		}
		if err != nil {
			return fmt.Errorf("update capture=%s: %w", obj.CanonicalID, err)
		}
	}
	return nil
}

// recordCaptureObjectUpdatedTxSavepoint updates existing capture_readiness rows
// inside the object write transaction via SAVEPOINT. It never inserts a row for
// an untracked historic capture and never fabricates readiness on tombstone or
// supersession.
func (s *Store) recordCaptureObjectUpdatedTxSavepoint(ctx context.Context, tx *sql.Tx, objs ...objectgraph.Object) {
	if s == nil || len(objs) == 0 {
		return
	}
	s.execCaptureReadinessSavepoint(ctx, tx, "update", func(exec sqlExecer) error {
		return s.updateCaptureObjectReadinessRows(ctx, exec, objs...)
	})
}

// observeCaptureRedelivery increments redelivery_count and refreshes
// last_seen_at for an already-tracked capture without modifying ingested_at or
// ready_at. Uses a bounded detached context so caller cancellation after
// duplicate detection does not lose redelivery telemetry. Untracked historic
// captures are left untouched (never fabricated).
func (s *Store) observeCaptureRedelivery(ctx context.Context, captureID string) {
	if s == nil || strings.TrimSpace(captureID) == "" {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), captureReadinessWriteTimeout)
	defer cancel()
	if !s.retrievalState.captureReadinessReady.Load() {
		if err := s.ensureCaptureReadinessTable(writeCtx); err != nil {
			s.vec.readinessWriteErrors.Add(1)
			log.Printf("corpusd capture_readiness ensure: %v", err)
			return
		}
	}
	now := s.clockNow().UTC().Truncate(time.Microsecond)
	if _, err := s.corpus().ExecContext(writeCtx, `UPDATE capture_readiness
		SET redelivery_count = redelivery_count + 1, last_seen_at = GREATEST(last_seen_at, ?)
		WHERE capture_id = ?`, now, captureID); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness redelivery capture=%s err=%v", captureID, err)
	}
}

func sanitizeCaptureRefusalClass(refused string) string {
	r := strings.ToLower(strings.TrimSpace(refused))
	switch {
	case r == "":
		return ""
	case strings.HasPrefix(r, "empty:"):
		return CaptureRefusalClassEmptyInput
	case strings.Contains(r, "too large") || strings.Contains(r, "max context"):
		return CaptureRefusalClassInputTooLarge
	default:
		return CaptureRefusalClassOther
	}
}

type captureVectorReadyEvent struct {
	CaptureID  string
	OwnerID    string
	ComputerID string
	Reason     string
	ErrorClass string
	Source     string
	Model      string
}

// recordCaptureVectorReadyTxSavepoint records the first vector outcome, leaving
// ready_at NULL until the committed result is visible. It runs inside the vec_captures transaction using a SAVEPOINT. Callers pass
// ONLY captures whose vec_captures row was newly inserted (xmax = 0), so
// overwriting a pre-existing historic vector row never fabricates a
// first-readiness timestamp. On normal paths vec_captures and capture_readiness
// commit atomically; on readiness table failure only the savepoint rolls back,
// preserving vec_captures storage and incrementing CaptureReadinessWriteErrors.
func (s *Store) recordCaptureVectorReadyTxSavepoint(ctx context.Context, tx *sql.Tx, events []captureVectorReadyEvent) {
	if s == nil || len(events) == 0 {
		return
	}
	now := s.clockNow().UTC().Truncate(time.Microsecond)
	s.execCaptureReadinessSavepoint(ctx, tx, "vector_ready", func(exec sqlExecer) error {
		for _, ev := range events {
			if strings.TrimSpace(ev.CaptureID) == "" {
				continue
			}
			if _, err := exec.ExecContext(ctx, `INSERT INTO capture_readiness
				(capture_id, owner_id, computer_id, ingested_at, ingested_source, ready_at, ready_reason, ready_source, ready_model, ready_error_class, redelivery_count, last_seen_at, owner_private)
				SELECT ?, ?, ?, NULL, '', NULL, ?, ?, ?, ?, 0, ?, FALSE
				WHERE EXISTS (
					SELECT 1 FROM og_objects o
					WHERE o.canonical_id = ? AND o.object_kind = ? AND o.owner_id = ? AND o.computer_id = ?
					  AND NOT o.tombstone AND COALESCE(o.superseded_by, '') = ''
				)
				ON CONFLICT (capture_id) DO UPDATE SET
					ready_reason = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_reason ELSE capture_readiness.ready_reason END,
					ready_source = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_source ELSE capture_readiness.ready_source END,
					ready_model = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_model ELSE capture_readiness.ready_model END,
					ready_error_class = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_error_class ELSE capture_readiness.ready_error_class END,
					last_seen_at = GREATEST(capture_readiness.last_seen_at, EXCLUDED.last_seen_at)`,
				ev.CaptureID, ev.OwnerID, ev.ComputerID, ev.Reason, ev.Source, ev.Model, ev.ErrorClass, now,
				ev.CaptureID, string(objectgraph.WebCaptureObjectKind), ev.OwnerID, ev.ComputerID); err != nil {
				return fmt.Errorf("capture=%s: %w", ev.CaptureID, err)
			}
		}
		return nil
	})
}

// confirmCaptureVisibility samples an upper bound on first visibility only
// after the vector transaction commits. A crash or error leaves the reason
// without a timestamp, which the export treats as missing evidence. An UPDATE
// cannot restore deleted observations. Re-embedding does not call this helper.
func (s *Store) confirmCaptureVisibility(ctx context.Context, events []captureVectorReadyEvent) {
	if len(events) == 0 || !s.retrievalState.captureReadinessReady.Load() {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), captureReadinessWriteTimeout)
	defer cancel()
	// Sample on the database after the statement snapshot has been acquired.
	// Deterministic fixtures supply the same clock as the other host events.
	var fixtureClock any
	if s.nowFn != nil {
		fixtureClock = ceilMicrosecond(s.clockNow())
	}
	args := []any{fixtureClock, CaptureReadyReasonVectorStored, CaptureReadyReasonVectorRefused}
	for _, ev := range events {
		args = append(args, ev.CaptureID, ev.OwnerID, ev.ComputerID)
	}
	ids := strings.TrimSuffix(strings.Repeat("(?,?,?),", len(events)), ",")
	if _, err := s.corpus().ExecContext(writeCtx, `UPDATE capture_readiness SET
 ready_at=GREATEST(COALESCE(?::timestamptz,clock_timestamp()),ingested_at,last_seen_at)
 WHERE ready_at IS NULL AND NOT owner_private AND ready_reason IN (?,?)
 AND (capture_id,owner_id,computer_id) IN (`+ids+`)`, args...); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness visibility confirmation failed: %v", err)
	}
}

// CaptureReadinessRecord is the host-authoritative arrival and first-eligibility
// record for one capture. Missing historic observations are reported explicitly
// with nil timestamps and status="missing". No raw capture content is carried.
type CaptureReadinessRecord struct {
	CaptureID          string     `json:"capture_id"`
	OwnerID            string     `json:"owner_id"`
	ComputerID         string     `json:"computer_id,omitempty"`
	IngestedAt         *time.Time `json:"ingested_at,omitempty"`
	IngestedStatus     string     `json:"ingested_status"`
	IngestedSource     string     `json:"ingested_source,omitempty"`
	ReadyAt            *time.Time `json:"ready_at,omitempty"`
	ReadyStatus        string     `json:"ready_status"`
	ReadyReason        string     `json:"ready_reason,omitempty"`
	ReadySource        string     `json:"ready_source,omitempty"`
	ReadyModel         string     `json:"ready_model,omitempty"`
	ReadyErrorClass    string     `json:"ready_error_class,omitempty"`
	RedeliveryCount    int        `json:"redelivery_count"`
	LastSeenAt         *time.Time `json:"last_seen_at,omitempty"`
	OwnerPrivate       bool       `json:"owner_private,omitempty"`
	ObjectState        string     `json:"object_state"`
	AvailabilityStatus string     `json:"availability_status"`
}

// CaptureReadinessQuery selects capture readiness rows for internal inspection
// or K27 N0 export. Public-only by default (IncludePrivate=false). Time filters
// target explicit immutable host clocks (IngestedSince/IngestedUntil on
// capture_readiness.ingested_at and/or ReadySince/ReadyUntil on
// capture_readiness.ready_at) and NEVER fall back to mutable og_objects.updated_at.
type CaptureReadinessQuery struct {
	OwnerID        string
	ComputerID     string
	CaptureIDs     []string
	IngestedSince  time.Time
	IngestedUntil  time.Time
	ReadySince     time.Time
	ReadyUntil     time.Time
	IncludePrivate bool
	Limit          int
	After          string
}

// CaptureReadinessPage is one deterministic page of CaptureReadinessRecords.
// ObservedCount, WaitingCount, MissingObservationCount, and ExcludedPrivateCount
// partition Records into strictly disjoint buckets whose sum equals len(Records).
// MissingIngestedCount separately counts rows in ObservedCount whose ready_at
// was observed while ingested_at was missing (pre-deploy historic captures
// embedded after deploy).
type CaptureReadinessPage struct {
	Records                 []CaptureReadinessRecord `json:"records"`
	ObservedCount           int                      `json:"observed_count"`
	WaitingCount            int                      `json:"waiting_count"`
	MissingObservationCount int                      `json:"missing_observation_count"`
	MissingIngestedCount    int                      `json:"missing_ingested_count"`
	ExcludedPrivateCount    int                      `json:"excluded_private_count"`
	WriteErrors             int64                    `json:"write_errors"`
	NextCursor              string                   `json:"next_cursor,omitempty"`
}

// captureReadinessPageKeys limits each source before fetching
// metadata or joining vectors. Historic objects lack both observation clocks.
func captureReadinessPageKeys(req CaptureReadinessQuery, ids []string, after string, size int) (string, []any) {
	var args []any
	arm := func(historic bool) string {
		id, table := "capture_id", "capture_readiness"
		var where []string
		if historic {
			id, table = "canonical_id", "og_objects"
			// A constant predicate also matches the partial index in generic plans.
			where = append(where, "object_kind = 'choir.web_capture'", "NOT tombstone", "COALESCE(superseded_by,'') = ''",
				`NOT EXISTS (SELECT 1 FROM capture_readiness cr
                    WHERE cr.capture_id = og_objects.canonical_id
                    AND cr.owner_id = og_objects.owner_id
                    AND cr.computer_id = og_objects.computer_id)`)
		} else {
			if !req.IncludePrivate {
				where = append(where, "NOT owner_private")
			}
			for _, bound := range []struct {
				expr string
				at   time.Time
			}{
				{"ingested_at >= ?", req.IngestedSince}, {"ingested_at < ?", req.IngestedUntil},
				{"ready_at >= ?", req.ReadySince}, {"ready_at < ?", req.ReadyUntil},
			} {
				if !bound.at.IsZero() {
					where = append(where, bound.expr)
					args = append(args, ceilMicrosecond(bound.at))
				}
			}
		}
		if owner := strings.TrimSpace(req.OwnerID); owner != "" {
			where = append(where, "owner_id = ?")
			args = append(args, owner)
		}
		if comp := strings.TrimSpace(req.ComputerID); comp != "" {
			where = append(where, "computer_id = ?")
			args = append(args, comp)
		}
		if len(ids) > 0 {
			where = append(where, id+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")")
			for _, v := range ids {
				args = append(args, v)
			}
		}
		if after != "" {
			where = append(where, id+" > ?")
			args = append(args, after)
		}
		q := "SELECT " + id + " AS capture_id FROM " + table
		if len(where) > 0 {
			q += " WHERE " + strings.Join(where, " AND ")
		}
		args = append(args, size)
		return q + " ORDER BY " + id + " LIMIT ?"
	}
	q := arm(false)
	if req.IngestedSince.IsZero() && req.IngestedUntil.IsZero() && req.ReadySince.IsZero() && req.ReadyUntil.IsZero() {
		// A stale scope can place the same key in both limited arms.
		q = "(" + q + ") UNION (" + arm(true) + ") ORDER BY capture_id LIMIT ?"
		args = append(args, size)
	}
	return q, args
}

// ListCaptureReadiness reads web captures joined with capture_readiness (and
// vec_captures presence when the vector table exists), honestly reporting
// missing historic observations without fabricating timestamps and NEVER
// running DDL on the read path.
//
// Any capture already recorded in capture_readiness remains visible in window
// exports even if later tombstoned or superseded (with explicit object_state),
// so historical window evidence cannot be mutated by later object writes.
// Privacy filtering uses Go's canonical captureMetadataIsOwnerPrivate predicate
// (matching JSON-escaped labels as well as raw substrings) and never exposes
// raw metadata.
func (s *Store) ListCaptureReadiness(ctx context.Context, req CaptureReadinessQuery) (CaptureReadinessPage, error) {
	page := CaptureReadinessPage{Records: []CaptureReadinessRecord{}, WriteErrors: s.CaptureReadinessWriteErrors()}
	if s == nil {
		return page, fmt.Errorf("capture readiness: nil store")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = captureReadinessDefaultLimit
	}
	if limit > captureReadinessMaxLimit {
		limit = captureReadinessMaxLimit
	}
	var cleanIDs []string
	if len(req.CaptureIDs) > 0 {
		seen := map[string]bool{}
		for _, id := range req.CaptureIDs {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				cleanIDs = append(cleanIDs, id)
			}
		}
		if len(cleanIDs) == 0 {
			return page, nil
		}
		if len(cleanIDs) > captureReadinessMaxLimit {
			return page, fmt.Errorf("capture readiness: at most %d capture_ids", captureReadinessMaxLimit)
		}
	}
	hasReadinessTable, err := s.captureReadinessTableExists(ctx)
	if err != nil {
		return page, fmt.Errorf("capture readiness: check table: %w", err)
	}
	if !hasReadinessTable && (!req.IngestedSince.IsZero() || !req.IngestedUntil.IsZero() || !req.ReadySince.IsZero() || !req.ReadyUntil.IsZero()) {
		return page, nil
	}
	var hasVecTable bool
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('vec_captures') IS NOT NULL`).Scan(&hasVecTable); err != nil {
		return page, fmt.Errorf("capture readiness: check vec_captures: %w", err)
	}

	afterCursor := strings.TrimSpace(req.After)
	batchSize := limit + 1
	for {
		var (
			q    string
			args []any
		)
		if hasReadinessTable {
			keys, keyArgs := captureReadinessPageKeys(req, cleanIDs, afterCursor, batchSize)
			args = append(keyArgs, string(objectgraph.WebCaptureObjectKind))
			idExpr := "k.capture_id"
			ownerExpr := "COALESCE(o.owner_id, cr.owner_id)"
			compExpr := "COALESCE(o.computer_id, cr.computer_id, '')"
			vecJoin := ""
			vecCols := "FALSE AS has_vec"
			if hasVecTable {
				vecJoin = ` LEFT JOIN vec_captures vc ON vc.capture_id COLLATE "C" = ` + idExpr + ` AND vc.model = ?`
				vecCols = `vc.capture_id IS NOT NULL AS has_vec`
				args = append(args, embedder.ModelHash)
			}
			q = `WITH k AS MATERIALIZED (` + keys + `) SELECT ` + idExpr + ` AS capture_id,
					` + ownerExpr + ` AS owner_id,
					` + compExpr + ` AS computer_id,
					cr.capture_id IS NOT NULL AS has_readiness,
					COALESCE(cr.owner_private, FALSE) AS cr_private,
					COALESCE(o.metadata, '') AS raw_metadata,
					CASE
						WHEN o.canonical_id IS NULL THEN '` + CaptureObjectStateAbsent + `'
						WHEN o.tombstone THEN '` + CaptureObjectStateTombstoned + `'
						WHEN COALESCE(o.superseded_by, '') <> '' THEN '` + CaptureObjectStateSuperseded + `'
						ELSE '` + CaptureObjectStateLive + `'
					END AS object_state,
					cr.ingested_at, COALESCE(cr.ingested_source, ''),
					cr.ready_at, COALESCE(cr.ready_reason, ''), COALESCE(cr.ready_source, ''),
					COALESCE(cr.ready_model, ''), COALESCE(cr.ready_error_class, ''),
					COALESCE(cr.redelivery_count, 0), cr.last_seen_at, ` + vecCols + `
				FROM k
                LEFT JOIN og_objects o ON o.canonical_id=k.capture_id AND o.object_kind = ?
                LEFT JOIN capture_readiness cr ON cr.capture_id=k.capture_id
                  AND (o.canonical_id IS NULL OR (o.owner_id=cr.owner_id AND o.computer_id=cr.computer_id))` + vecJoin + `
                ORDER BY k.capture_id`
		} else {
			vecJoin := ""
			vecCols := "FALSE AS has_vec"
			if hasVecTable {
				vecJoin = ` LEFT JOIN vec_captures vc ON vc.capture_id COLLATE "C" = o.canonical_id COLLATE "C" AND vc.model = ?`
				vecCols = `vc.capture_id IS NOT NULL AS has_vec`
				args = append(args, embedder.ModelHash)
			}
			conds := []string{`o.object_kind = ?`, `NOT o.tombstone`, `COALESCE(o.superseded_by, '') = ''`}
			args = append(args, string(objectgraph.WebCaptureObjectKind))
			if owner := strings.TrimSpace(req.OwnerID); owner != "" {
				conds = append(conds, `o.owner_id = ?`)
				args = append(args, owner)
			}
			if comp := strings.TrimSpace(req.ComputerID); comp != "" {
				conds = append(conds, `o.computer_id = ?`)
				args = append(args, comp)
			}
			if len(cleanIDs) > 0 {
				ph := make([]string, len(cleanIDs))
				for i, id := range cleanIDs {
					ph[i] = "?"
					args = append(args, id)
				}
				conds = append(conds, `o.canonical_id COLLATE "C" IN (`+strings.Join(ph, ",")+`)`)
			}
			if afterCursor != "" {
				conds = append(conds, `o.canonical_id COLLATE "C" > ? COLLATE "C"`)
				args = append(args, afterCursor)
			}
			args = append(args, batchSize)
			q = `SELECT o.canonical_id, o.owner_id, o.computer_id,
					FALSE AS has_readiness,
					FALSE AS cr_private,
					COALESCE(o.metadata, '') AS raw_metadata,
					'` + CaptureObjectStateLive + `' AS object_state,
					NULL::timestamptz, '',
					NULL::timestamptz, '', '',
					'', '',
					0, NULL::timestamptz, ` + vecCols + `
				FROM og_objects o` + vecJoin + `
				WHERE ` + strings.Join(conds, " AND ") + `
				ORDER BY o.canonical_id COLLATE "C" ASC
				LIMIT ?`
		}

		rows, err := s.corpus().QueryContext(ctx, q, args...)
		if err != nil {
			return page, fmt.Errorf("capture readiness: query: %w", err)
		}
		scanned := 0
		lastID := ""
		done := false
		for rows.Next() {
			scanned++
			var (
				r            CaptureReadinessRecord
				hasReadiness bool
				crPrivate    bool
				rawMeta      string
				ingestedAt   sql.NullTime
				readyAt      sql.NullTime
				lastSeenAt   sql.NullTime
				hasVec       bool
			)
			if err := rows.Scan(
				&r.CaptureID, &r.OwnerID, &r.ComputerID,
				&hasReadiness, &crPrivate, &rawMeta, &r.ObjectState,
				&ingestedAt, &r.IngestedSource,
				&readyAt, &r.ReadyReason, &r.ReadySource,
				&r.ReadyModel, &r.ReadyErrorClass,
				&r.RedeliveryCount, &lastSeenAt, &hasVec,
			); err != nil {
				rows.Close()
				return page, fmt.Errorf("capture readiness: scan: %w", err)
			}
			lastID = r.CaptureID
			// A stale scoped key alone cannot satisfy a time window.
			if !hasReadiness && (!req.IngestedSince.IsZero() || !req.IngestedUntil.IsZero() || !req.ReadySince.IsZero() || !req.ReadyUntil.IsZero()) {
				continue
			}
			// Recheck the current object's scope after joining historical keys.
			if owner := strings.TrimSpace(req.OwnerID); owner != "" && owner != r.OwnerID {
				continue
			}
			if comp := strings.TrimSpace(req.ComputerID); comp != "" && comp != r.ComputerID {
				continue
			}
			// Canonical Go privacy check: catches JSON-escaped labels and keeps
			// SQL + Go privacy semantics strictly identical (rawMeta is never returned).
			r.OwnerPrivate = crPrivate || captureMetadataIsOwnerPrivate([]byte(rawMeta))
			if !req.IncludePrivate && r.OwnerPrivate {
				continue
			}
			if len(page.Records) == limit {
				page.NextCursor = page.Records[len(page.Records)-1].CaptureID
				done = true
				break
			}
			if ingestedAt.Valid {
				t := ingestedAt.Time.UTC()
				r.IngestedAt = &t
				r.IngestedStatus = ObservationStatusObserved
			} else {
				r.IngestedStatus = ObservationStatusMissing
			}
			if lastSeenAt.Valid {
				t := lastSeenAt.Time.UTC()
				r.LastSeenAt = &t
			}
			switch {
			case readyAt.Valid:
				t := readyAt.Time.UTC()
				r.ReadyAt = &t
				r.ReadyStatus = ObservationStatusObserved
			case !hasReadiness || hasVec || r.ReadyReason != "" || r.OwnerPrivate || r.ObjectState != CaptureObjectStateLive:
				// Absent capture_readiness row (historic unembedded capture
				// predating this seam), already vectorized, private, or no
				// longer live without a host readiness observation: report
				// explicitly missing (never conflate absence with waiting).
				r.ReadyStatus = ObservationStatusMissing
			default:
				r.ReadyStatus = ObservationStatusWaiting
			}
			switch {
			case r.OwnerPrivate:
				r.AvailabilityStatus = CaptureAvailabilityExcludedPrivate
				page.ExcludedPrivateCount++
			case r.ReadyStatus == ObservationStatusMissing:
				r.AvailabilityStatus = CaptureAvailabilityMissingObservation
				page.MissingObservationCount++
			case r.ReadyStatus == ObservationStatusWaiting:
				r.AvailabilityStatus = CaptureAvailabilityWaiting
				page.WaitingCount++
			default:
				r.AvailabilityStatus = CaptureAvailabilityReady
				page.ObservedCount++
				if r.IngestedStatus == ObservationStatusMissing {
					page.MissingIngestedCount++
				}
			}
			page.Records = append(page.Records, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return page, fmt.Errorf("capture readiness: rows: %w", err)
		}
		rows.Close()
		if done || scanned < batchSize || lastID == "" {
			break
		}
		afterCursor = lastID
	}
	return page, nil
}

// HandleCaptureReadiness serves GET /internal/platform/vectors/capture-readiness.
// Host-internal authority only (guests and public proxy are refused).
func (h *Handler) HandleCaptureReadiness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if h == nil || h.service == nil || h.service.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "platform service unavailable"})
		return
	}
	q := r.URL.Query()
	req := CaptureReadinessQuery{
		OwnerID:    strings.TrimSpace(q.Get("owner_id")),
		ComputerID: strings.TrimSpace(q.Get("computer_id")),
		After:      strings.TrimSpace(q.Get("after")),
	}
	if raw := strings.TrimSpace(q.Get("capture_ids")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if id := strings.TrimSpace(part); id != "" {
				req.CaptureIDs = append(req.CaptureIDs, id)
			}
		}
		if len(req.CaptureIDs) > captureReadinessMaxLimit {
			writeJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("at most %d capture_ids", captureReadinessMaxLimit)})
			return
		}
	}
	if raw := strings.TrimSpace(q.Get("include_private")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid include_private"})
			return
		}
		req.IncludePrivate = v
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > captureReadinessMaxLimit {
			writeJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("limit must be between 1 and %d", captureReadinessMaxLimit)})
			return
		}
		req.Limit = n
	}
	if strings.TrimSpace(q.Get("since")) != "" || strings.TrimSpace(q.Get("until")) != "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "ambiguous time window: use ingested_since/ingested_until or ready_since/ready_until"})
		return
	}
	if raw := strings.TrimSpace(q.Get("ingested_since")); raw != "" {
		t, err := parseRFC3339Param(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid ingested_since: " + err.Error()})
			return
		}
		req.IngestedSince = t
	}
	if raw := strings.TrimSpace(q.Get("ingested_until")); raw != "" {
		t, err := parseRFC3339Param(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid ingested_until: " + err.Error()})
			return
		}
		req.IngestedUntil = t
	}
	if raw := strings.TrimSpace(q.Get("ready_since")); raw != "" {
		t, err := parseRFC3339Param(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid ready_since: " + err.Error()})
			return
		}
		req.ReadySince = t
	}
	if raw := strings.TrimSpace(q.Get("ready_until")); raw != "" {
		t, err := parseRFC3339Param(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid ready_until: " + err.Error()})
			return
		}
		req.ReadyUntil = t
	}
	page, err := h.service.store.ListCaptureReadiness(r.Context(), req)
	if err != nil {
		log.Printf("corpusd capture readiness: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "capture readiness query failed"})
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func parseRFC3339Param(raw string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("want RFC3339 timestamp")
}
