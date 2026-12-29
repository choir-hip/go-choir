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
	"github.com/yusefmosiah/go-choir/internal/types"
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
	if _, err := s.corpus().ExecContext(ctx, captureReadinessDDL); err != nil {
		return fmt.Errorf("create capture readiness table: %w", err)
	}
	s.retrievalState.captureReadinessReady.Store(true)
	return nil
}

// CaptureReadinessWriteErrors returns the count of capture_readiness write
// failures observed by this process (non-blocking telemetry health signal).
func (s *Store) CaptureReadinessWriteErrors() int64 {
	if s == nil {
		return 0
	}
	return s.vec.readinessWriteErrors.Load()
}

// recordCaptureIngested persists host-observed ingestion time for genuinely
// newly-inserted choir.web_capture objects. Live owner-private captures are
// immediately marked owner_excluded (with zero raw private material). Never
// overwrites an existing ingested_at or ready_at and never fails the caller.
func (s *Store) recordCaptureIngested(ctx context.Context, source string, objs ...objectgraph.Object) {
	if s == nil || len(objs) == 0 {
		return
	}
	if err := s.ensureCaptureReadinessTable(ctx); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness ensure: %v", err)
		return
	}
	now := s.clockNow()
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
		if _, err := s.corpus().ExecContext(ctx, `INSERT INTO capture_readiness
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
			s.vec.readinessWriteErrors.Add(1)
			log.Printf("corpusd capture_readiness ingest capture=%s err=%v", obj.CanonicalID, err)
		}
	}
}

// recordCaptureObjectUpdated updates existing capture_readiness rows when an
// already-stored web capture is mutated (for example, stamped owner_private).
// It never inserts a row for an untracked historic capture and never fabricates
// readiness on tombstone or supersession.
func (s *Store) recordCaptureObjectUpdated(ctx context.Context, objs ...objectgraph.Object) {
	if s == nil || len(objs) == 0 {
		return
	}
	if err := s.ensureCaptureReadinessTable(ctx); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness ensure: %v", err)
		return
	}
	now := s.clockNow()
	for _, obj := range objs {
		if obj.ObjectKind != objectgraph.WebCaptureObjectKind || strings.TrimSpace(obj.CanonicalID) == "" {
			continue
		}
		private := captureMetadataIsOwnerPrivate(obj.Metadata)
		live := !obj.Tombstone && strings.TrimSpace(obj.SupersededBy) == ""
		var err error
		if live && private {
			_, err = s.corpus().ExecContext(ctx, `UPDATE capture_readiness SET
				owner_private = TRUE,
				ready_at = CASE WHEN ready_at IS NULL THEN GREATEST(?, COALESCE(ingested_at, ?)) ELSE ready_at END,
				ready_reason = CASE WHEN ready_at IS NULL THEN ? ELSE ready_reason END,
				ready_source = CASE WHEN ready_at IS NULL THEN ? ELSE ready_source END,
				last_seen_at = GREATEST(last_seen_at, ?)
				WHERE capture_id = ?`,
				now, now, CaptureReadyReasonOwnerExcluded, CaptureReadySourceObjectUpdate, now, obj.CanonicalID)
		} else if private {
			_, err = s.corpus().ExecContext(ctx, `UPDATE capture_readiness SET
				owner_private = TRUE,
				last_seen_at = GREATEST(last_seen_at, ?)
				WHERE capture_id = ?`,
				now, obj.CanonicalID)
		} else {
			_, err = s.corpus().ExecContext(ctx, `UPDATE capture_readiness SET
				last_seen_at = GREATEST(last_seen_at, ?)
				WHERE capture_id = ?`,
				now, obj.CanonicalID)
		}
		if err != nil {
			s.vec.readinessWriteErrors.Add(1)
			log.Printf("corpusd capture_readiness update capture=%s err=%v", obj.CanonicalID, err)
		}
	}
}

// observeCaptureRedelivery increments redelivery_count and refreshes
// last_seen_at for an already-tracked capture without modifying ingested_at or
// ready_at. Untracked historic captures are left untouched (never fabricated).
func (s *Store) observeCaptureRedelivery(ctx context.Context, captureID string) {
	if s == nil || strings.TrimSpace(captureID) == "" {
		return
	}
	if !s.retrievalState.captureReadinessReady.Load() {
		if err := s.ensureCaptureReadinessTable(ctx); err != nil {
			s.vec.readinessWriteErrors.Add(1)
			log.Printf("corpusd capture_readiness ensure: %v", err)
			return
		}
	}
	now := s.clockNow()
	if _, err := s.corpus().ExecContext(ctx, `UPDATE capture_readiness
		SET redelivery_count = redelivery_count + 1, last_seen_at = GREATEST(last_seen_at, ?)
		WHERE capture_id = ?`, now, captureID); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness redelivery capture=%s err=%v", captureID, err)
	}
}

func (s *Store) deleteCaptureReadiness(ctx context.Context, captureID string) {
	if s == nil || !s.retrievalState.captureReadinessReady.Load() || strings.TrimSpace(captureID) == "" {
		return
	}
	if _, err := s.corpus().ExecContext(ctx, `DELETE FROM capture_readiness WHERE capture_id = ?`, captureID); err != nil {
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness delete capture=%s err=%v", captureID, err)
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

// recordCaptureVectorReadyTx records host-observed first vector readiness inside
// the vec_captures write transaction. Callers pass ONLY captures whose
// vec_captures row was newly inserted (xmax = 0), so overwriting a pre-existing
// historic vector row never fabricates a first-readiness timestamp.
func (s *Store) recordCaptureVectorReadyTx(ctx context.Context, tx *sql.Tx, events []captureVectorReadyEvent) error {
	if s == nil || len(events) == 0 {
		return nil
	}
	now := s.clockNow()
	for _, ev := range events {
		if strings.TrimSpace(ev.CaptureID) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO capture_readiness
			(capture_id, owner_id, computer_id, ingested_at, ingested_source, ready_at, ready_reason, ready_source, ready_model, ready_error_class, redelivery_count, last_seen_at, owner_private)
			VALUES (?, ?, ?, NULL, '', ?, ?, ?, ?, ?, 0, ?, FALSE)
			ON CONFLICT (capture_id) DO UPDATE SET
				ready_at = CASE WHEN capture_readiness.ready_at IS NULL THEN GREATEST(EXCLUDED.ready_at, COALESCE(capture_readiness.ingested_at, EXCLUDED.ready_at)) ELSE capture_readiness.ready_at END,
				ready_reason = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_reason ELSE capture_readiness.ready_reason END,
				ready_source = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_source ELSE capture_readiness.ready_source END,
				ready_model = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_model ELSE capture_readiness.ready_model END,
				ready_error_class = CASE WHEN capture_readiness.ready_at IS NULL THEN EXCLUDED.ready_error_class ELSE capture_readiness.ready_error_class END,
				last_seen_at = GREATEST(capture_readiness.last_seen_at, EXCLUDED.last_seen_at)`,
			ev.CaptureID, ev.OwnerID, ev.ComputerID, now, ev.Reason, ev.Source, ev.Model, ev.ErrorClass, now); err != nil {
			return fmt.Errorf("capture readiness vector commit %s: %w", ev.CaptureID, err)
		}
	}
	return nil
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
	AvailabilityStatus string     `json:"availability_status"`
}

// CaptureReadinessQuery selects capture readiness rows for internal inspection
// or K27 N0 export. Public-only by default (IncludePrivate=false).
type CaptureReadinessQuery struct {
	OwnerID        string
	ComputerID     string
	CaptureIDs     []string
	Since          time.Time
	Until          time.Time
	IncludePrivate bool
	Limit          int
	After          string
}

// CaptureReadinessPage is one deterministic page of CaptureReadinessRecords.
type CaptureReadinessPage struct {
	Records                 []CaptureReadinessRecord `json:"records"`
	ObservedCount           int                      `json:"observed_count"`
	WaitingCount            int                      `json:"waiting_count"`
	MissingObservationCount int                      `json:"missing_observation_count"`
	ExcludedPrivateCount    int                      `json:"excluded_private_count"`
	WriteErrors             int64                    `json:"write_errors"`
	NextCursor              string                   `json:"next_cursor,omitempty"`
}

// ListCaptureReadiness reads live web captures joined with capture_readiness
// (and vec_captures presence when the vector table exists), honestly reporting
// missing historic observations without fabricating timestamps.
func (s *Store) ListCaptureReadiness(ctx context.Context, req CaptureReadinessQuery) (CaptureReadinessPage, error) {
	page := CaptureReadinessPage{Records: []CaptureReadinessRecord{}, WriteErrors: s.CaptureReadinessWriteErrors()}
	if s == nil {
		return page, fmt.Errorf("capture readiness: nil store")
	}
	if err := s.ensureCaptureReadinessTable(ctx); err != nil {
		return page, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = captureReadinessDefaultLimit
	}
	if limit > captureReadinessMaxLimit {
		limit = captureReadinessMaxLimit
	}
	var hasVecTable bool
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('vec_captures') IS NOT NULL`).Scan(&hasVecTable); err != nil {
		return page, fmt.Errorf("capture readiness: check vec_captures: %w", err)
	}

	var args []any
	vecJoin := ""
	vecCols := "FALSE AS has_vec"
	if hasVecTable {
		vecJoin = ` LEFT JOIN vec_captures vc ON vc.capture_id = o.canonical_id AND vc.model = ?`
		vecCols = `vc.capture_id IS NOT NULL AS has_vec`
		args = append(args, embedder.ModelHash)
	}
	var conds []string
	conds = append(conds, `o.object_kind = ?`, `NOT o.tombstone`, `COALESCE(o.superseded_by, '') = ''`)
	args = append(args, string(objectgraph.WebCaptureObjectKind))

	if owner := strings.TrimSpace(req.OwnerID); owner != "" {
		conds = append(conds, `o.owner_id = ?`)
		args = append(args, owner)
	}
	if comp := strings.TrimSpace(req.ComputerID); comp != "" {
		conds = append(conds, `o.computer_id = ?`)
		args = append(args, comp)
	}
	if !req.IncludePrivate {
		// Fail closed: require BOTH readiness flag and live og_objects metadata
		// to be non-private so a capture privatized later never leaks.
		conds = append(conds, `COALESCE(cr.owner_private, FALSE) = FALSE`, `position('`+types.LabelOwnerPrivatePrefix+`' in o.metadata) = 0`)
	}
	if len(req.CaptureIDs) > 0 {
		clean := make([]string, 0, len(req.CaptureIDs))
		seen := map[string]bool{}
		for _, id := range req.CaptureIDs {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				clean = append(clean, id)
			}
		}
		if len(clean) == 0 {
			return page, nil
		}
		if len(clean) > captureReadinessMaxLimit {
			return page, fmt.Errorf("capture readiness: at most %d capture_ids", captureReadinessMaxLimit)
		}
		ph := make([]string, len(clean))
		for i, id := range clean {
			ph[i] = "?"
			args = append(args, id)
		}
		conds = append(conds, `o.canonical_id IN (`+strings.Join(ph, ",")+`)`)
	}
	if !req.Since.IsZero() {
		conds = append(conds, `COALESCE(cr.ready_at, cr.ingested_at, o.updated_at) >= ?`)
		args = append(args, req.Since.UTC())
	}
	if !req.Until.IsZero() {
		conds = append(conds, `COALESCE(cr.ready_at, cr.ingested_at, o.updated_at) < ?`)
		args = append(args, req.Until.UTC())
	}
	if after := strings.TrimSpace(req.After); after != "" {
		conds = append(conds, `o.canonical_id > ?`)
		args = append(args, after)
	}
	args = append(args, limit+1)

	q := `SELECT o.canonical_id, o.owner_id, o.computer_id,
			(COALESCE(cr.owner_private, FALSE) OR position('` + types.LabelOwnerPrivatePrefix + `' in o.metadata) > 0) AS is_private,
			cr.ingested_at, COALESCE(cr.ingested_source, ''),
			cr.ready_at, COALESCE(cr.ready_reason, ''), COALESCE(cr.ready_source, ''),
			COALESCE(cr.ready_model, ''), COALESCE(cr.ready_error_class, ''),
			COALESCE(cr.redelivery_count, 0), cr.last_seen_at, ` + vecCols + `
		FROM og_objects o
		LEFT JOIN capture_readiness cr ON cr.capture_id = o.canonical_id` + vecJoin + `
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY o.canonical_id ASC
		LIMIT ?`

	rows, err := s.corpus().QueryContext(ctx, q, args...)
	if err != nil {
		return page, fmt.Errorf("capture readiness: query: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		if len(page.Records) == limit {
			page.NextCursor = page.Records[len(page.Records)-1].CaptureID
			break
		}
		var (
			r           CaptureReadinessRecord
			ingestedAt  sql.NullTime
			readyAt     sql.NullTime
			lastSeenAt  sql.NullTime
			hasVec      bool
		)
		if err := rows.Scan(
			&r.CaptureID, &r.OwnerID, &r.ComputerID, &r.OwnerPrivate,
			&ingestedAt, &r.IngestedSource,
			&readyAt, &r.ReadyReason, &r.ReadySource,
			&r.ReadyModel, &r.ReadyErrorClass,
			&r.RedeliveryCount, &lastSeenAt, &hasVec,
		); err != nil {
			return page, fmt.Errorf("capture readiness: scan: %w", err)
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
		case hasVec || r.OwnerPrivate:
			// Already vectorized or private without a host readiness observation:
			// historic capture predating this seam. Report explicitly missing.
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
				page.MissingObservationCount++
			}
		}
		page.Records = append(page.Records, r)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("capture readiness: rows: %w", err)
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
	if raw := strings.TrimSpace(q.Get("since")); raw != "" {
		t, err := parseRFC3339Param(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid since: " + err.Error()})
			return
		}
		req.Since = t
	}
	if raw := strings.TrimSpace(q.Get("until")); raw != "" {
		t, err := parseRFC3339Param(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid until: " + err.Error()})
			return
		}
		req.Until = t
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
