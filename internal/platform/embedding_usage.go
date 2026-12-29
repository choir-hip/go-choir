package platform

// Durable per-call embedding usage, latency, retry, and failure ledger (K27
// GAP-N0-4, docs/problems/k27-n0-capture-readiness-and-embedding-usage-producers-2026-12-29.md).
//
// Authority and custody: corpusd is the sole writer of embedding_usage_records
// in PostgreSQL `graph` (Store B). Every corpusd call to the bulk or query
// embedder flows through Store.embedWithUsage, recording exact invocation
// count, item count, input bytes/runes, server-reported tokens (or explicit
// missing status when omitted/failed), latency_ms, retry attempt, batch
// correlation, and normalized error_class — NEVER raw input/query text or
// upstream error bodies.
//
// Rollback: DROP TABLE IF EXISTS embedding_usage_records.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

const (
	embeddingUsageTable = "embedding_usage_records"
	EmbeddingUsagePath  = "/internal/platform/vectors/embedding-usage"

	EmbeddingStage         = "embedding"
	EmbeddingProviderLocal = "local_embedder"

	EmbedderUnitBulk  = "bulk"
	EmbedderUnitQuery = "query"

	// Status values aligned with K27 N0 UsageRecord vocabulary.
	EmbedStatusSucceeded   = "succeeded"
	EmbedStatusRefused     = "refused"
	EmbedStatusFailed      = "failed"
	EmbedStatusTimedOut    = "timed_out"
	EmbedStatusRateLimited = "rate_limited"
	EmbedStatusCancelled   = "cancelled"

	TokenCountReported = "reported"
	TokenCountMissing  = "missing"

	embeddingUsageDefaultLimit = 100
	embeddingUsageMaxLimit     = 1000
	embeddingUsageWriteTimeout = 5 * time.Second
)

const embeddingUsageDDL = `
CREATE TABLE IF NOT EXISTS embedding_usage_records (
	record_id          TEXT NOT NULL PRIMARY KEY,
	batch_id           TEXT NOT NULL DEFAULT '',
	occurred_at        TIMESTAMPTZ NOT NULL,
	stage              TEXT NOT NULL DEFAULT 'embedding',
	shape              TEXT NOT NULL,
	caller             TEXT NOT NULL DEFAULT '',
	embedder_unit      TEXT NOT NULL DEFAULT 'bulk',
	provider           TEXT NOT NULL DEFAULT 'local_embedder',
	model_hash         TEXT NOT NULL,
	served_model       TEXT NOT NULL DEFAULT '',
	attempt            INTEGER NOT NULL DEFAULT 1,
	status             TEXT NOT NULL,
	error_class        TEXT NOT NULL DEFAULT '',
	http_status        INTEGER NOT NULL DEFAULT 0,
	item_count         INTEGER NOT NULL,
	input_bytes        BIGINT NOT NULL DEFAULT 0,
	input_runes        BIGINT NOT NULL DEFAULT 0,
	prompt_tokens      BIGINT NULL,
	total_tokens       BIGINT NULL,
	token_count_status TEXT NOT NULL DEFAULT 'missing',
	latency_ms         BIGINT NOT NULL,
	owner_id           TEXT NOT NULL DEFAULT '',
	computer_id        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_embedding_usage_occurred
	ON embedding_usage_records (occurred_at DESC, record_id DESC);
CREATE INDEX IF NOT EXISTS idx_embedding_usage_scope_occurred
	ON embedding_usage_records (owner_id, computer_id, occurred_at DESC)
	WHERE owner_id <> '';
`

func (s *Store) ensureEmbeddingUsageTable(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("embedding usage: nil store")
	}
	if s.retrievalState.embeddingUsageReady.Load() {
		return nil
	}
	if _, err := s.corpus().ExecContext(ctx, embeddingUsageDDL); err != nil {
		return fmt.Errorf("create embedding usage table: %w", err)
	}
	s.retrievalState.embeddingUsageReady.Store(true)
	return nil
}

// EmbeddingUsageWriteErrors returns how many embedding_usage_records writes
// failed in this process so missing ledger writes are observable.
func (s *Store) EmbeddingUsageWriteErrors() int64 {
	if s == nil {
		return 0
	}
	return s.vec.usageWriteErrors.Load()
}

// EmbeddingUsageRecord is one durable embedder invocation (succeeded, refused,
// retried, timed out, rate limited, cancelled, or failed). It never carries
// raw input text, query text, or raw upstream error bodies.
type EmbeddingUsageRecord struct {
	RecordID         string    `json:"record_id"`
	BatchID          string    `json:"batch_id,omitempty"`
	OccurredAt       time.Time `json:"occurred_at"`
	Stage            string    `json:"stage"`
	Shape            string    `json:"shape"`
	Caller           string    `json:"caller,omitempty"`
	EmbedderUnit     string    `json:"embedder_unit"`
	Provider         string    `json:"provider"`
	ModelHash        string    `json:"model_hash"`
	ServedModel      string    `json:"served_model,omitempty"`
	Attempt          int       `json:"attempt"`
	Status           string    `json:"status"`
	ErrorClass       string    `json:"error_class,omitempty"`
	HTTPStatus       int       `json:"http_status,omitempty"`
	ItemCount        int       `json:"item_count"`
	InputBytes       int64     `json:"input_bytes"`
	InputRunes       int64     `json:"input_runes"`
	PromptTokens     *int64    `json:"prompt_tokens,omitempty"`
	TotalTokens      *int64    `json:"total_tokens,omitempty"`
	TokenCountStatus string    `json:"token_count_status"`
	LatencyMS        int64     `json:"latency_ms"`
	OwnerID          string    `json:"owner_id,omitempty"`
	ComputerID       string    `json:"computer_id,omitempty"`
}

type embedCallOpts struct {
	BatchID    string
	Shape      string
	Caller     string
	Unit       string
	Attempt    int
	OwnerID    string
	ComputerID string
}

func newEmbedLedgerID(prefix string, at time.Time) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + at.UTC().Format("20060102T150405.000000000Z") + "-" + hex.EncodeToString(b[:])
}

func measureEmbedInputs(inputs []string) (bytesCount, runesCount int64) {
	for _, in := range inputs {
		bytesCount += int64(len(in))
		runesCount += int64(utf8.RuneCountInString(in))
	}
	return bytesCount, runesCount
}

// classifyEmbedUsageError maps an embedder call error to a normalized status,
// sanitized error_class (never containing raw user text), and optional HTTP status.
func classifyEmbedUsageError(ctx context.Context, err error) (status, errorClass string, httpStatus int) {
	if err == nil {
		return EmbedStatusSucceeded, "", 0
	}
	var ir *embedder.InputRefusedError
	if errors.As(err, &ir) {
		return EmbedStatusRefused, CaptureRefusalClassInputTooLarge, ir.Code
	}
	var se *embedder.StatusError
	if errors.As(err, &se) {
		switch {
		case se.Code == http.StatusTooManyRequests:
			return EmbedStatusRateLimited, "http_429", se.Code
		case se.Code == http.StatusRequestTimeout || se.Code == http.StatusGatewayTimeout:
			return EmbedStatusTimedOut, fmt.Sprintf("http_%d", se.Code), se.Code
		case se.Code >= 100 && se.Code <= 599:
			return EmbedStatusFailed, fmt.Sprintf("http_%d", se.Code), se.Code
		default:
			return EmbedStatusFailed, "http_error", se.Code
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return EmbedStatusTimedOut, "timeout", 0
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return EmbedStatusTimedOut, "timeout", 0
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return EmbedStatusCancelled, "cancelled", 0
	}
	msg := err.Error()
	if strings.Contains(msg, "embedder: decode:") || strings.Contains(msg, "vectors for") ||
		strings.Contains(msg, "bad index") || strings.Contains(msg, "non-finite") ||
		strings.Contains(msg, "zero vector") || strings.Contains(msg, "want at least") {
		return EmbedStatusFailed, "invalid_response", 0
	}
	return EmbedStatusFailed, "transport", 0
}

// embedWithUsage invokes emb once (using UsageEmbedder when implemented, else
// Embedder.Embed) and durably records one EmbeddingUsageRecord. Recording never
// makes a second embedder call and never fails the caller when the ledger write
// errors (write errors are logged and counted via EmbeddingUsageWriteErrors).
func (s *Store) embedWithUsage(ctx context.Context, emb embedder.Embedder, opts embedCallOpts, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	now := s.clockNow()
	monoStart := time.Now()
	inBytes, inRunes := measureEmbedInputs(inputs)
	attempt := opts.Attempt
	if attempt < 1 {
		attempt = 1
	}
	unit := opts.Unit
	if unit == "" {
		unit = EmbedderUnitBulk
	}
	shape := strings.TrimSpace(opts.Shape)
	if shape == "" {
		shape = "unknown"
	}
	rec := EmbeddingUsageRecord{
		RecordID:         newEmbedLedgerID("eu", now),
		BatchID:          strings.TrimSpace(opts.BatchID),
		OccurredAt:       now,
		Stage:            EmbeddingStage,
		Shape:            shape,
		Caller:           strings.TrimSpace(opts.Caller),
		EmbedderUnit:     unit,
		Provider:         EmbeddingProviderLocal,
		ModelHash:        embedder.ModelHash,
		Attempt:          attempt,
		ItemCount:        len(inputs),
		InputBytes:       inBytes,
		InputRunes:       inRunes,
		TokenCountStatus: TokenCountMissing,
		OwnerID:          strings.TrimSpace(opts.OwnerID),
		ComputerID:       strings.TrimSpace(opts.ComputerID),
	}
	if emb == nil {
		rec.Status = EmbedStatusFailed
		rec.ErrorClass = "unconfigured"
		rec.LatencyMS = time.Since(monoStart).Milliseconds()
		s.writeEmbeddingUsageRecord(ctx, rec)
		return nil, fmt.Errorf("%w: no embedder configured", errEmbedderDown)
	}
	var (
		vecs  [][]float32
		usage embedder.CallUsage
		err   error
	)
	if ue, ok := emb.(embedder.UsageEmbedder); ok {
		vecs, usage, err = ue.EmbedWithUsage(ctx, inputs)
	} else {
		vecs, err = emb.Embed(ctx, inputs)
	}
	rec.LatencyMS = time.Since(monoStart).Milliseconds()
	rec.ServedModel = strings.TrimSpace(usage.ServedModel)
	rec.Status, rec.ErrorClass, rec.HTTPStatus = classifyEmbedUsageError(ctx, err)
	if err == nil && usage.Reported && usage.PromptTokens >= 0 && usage.TotalTokens >= 0 {
		pt, tt := usage.PromptTokens, usage.TotalTokens
		rec.PromptTokens = &pt
		rec.TotalTokens = &tt
		rec.TokenCountStatus = TokenCountReported
	}
	s.writeEmbeddingUsageRecord(ctx, rec)
	return vecs, err
}

func (s *Store) writeEmbeddingUsageRecord(ctx context.Context, rec EmbeddingUsageRecord) {
	if s == nil {
		return
	}
	// Detach from caller cancellation so timed_out/cancelled embed calls are
	// still durably recorded in Postgres within a short bounded deadline.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), embeddingUsageWriteTimeout)
	defer cancel()
	if err := s.ensureEmbeddingUsageTable(writeCtx); err != nil {
		s.vec.usageWriteErrors.Add(1)
		log.Printf("corpusd embedding_usage ensure: %v", err)
		return
	}
	var pt, tt any
	if rec.PromptTokens != nil {
		pt = *rec.PromptTokens
	}
	if rec.TotalTokens != nil {
		tt = *rec.TotalTokens
	}
	if _, err := s.corpus().ExecContext(writeCtx, `INSERT INTO embedding_usage_records (
		record_id, batch_id, occurred_at, stage, shape, caller, embedder_unit, provider,
		model_hash, served_model, attempt, status, error_class, http_status,
		item_count, input_bytes, input_runes, prompt_tokens, total_tokens,
		token_count_status, latency_ms, owner_id, computer_id
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT (record_id) DO NOTHING`,
		rec.RecordID, rec.BatchID, rec.OccurredAt.UTC(), rec.Stage, rec.Shape, rec.Caller,
		rec.EmbedderUnit, rec.Provider, rec.ModelHash, rec.ServedModel, rec.Attempt,
		rec.Status, rec.ErrorClass, rec.HTTPStatus, rec.ItemCount, rec.InputBytes, rec.InputRunes,
		pt, tt, rec.TokenCountStatus, rec.LatencyMS, rec.OwnerID, rec.ComputerID); err != nil {
		s.vec.usageWriteErrors.Add(1)
		log.Printf("corpusd embedding_usage write record=%s err=%v", rec.RecordID, err)
	}
}

// EmbeddingUsageQuery filters durable embedding usage records for internal
// inspection or K27 N0 usage export.
type EmbeddingUsageQuery struct {
	Since      time.Time
	Until      time.Time
	Shape      string
	Status     string
	OwnerID    string
	ComputerID string
	Limit      int
	After      string // "<RFC3339Nano>|<record_id>"
}

// EmbeddingUsagePage holds one keyset-ordered page of EmbeddingUsageRecords.
type EmbeddingUsagePage struct {
	Records             []EmbeddingUsageRecord `json:"records"`
	MissingTokenRecords int                    `json:"missing_token_records"`
	WriteErrors         int64                  `json:"write_errors"`
	NextCursor          string                 `json:"next_cursor,omitempty"`
}

func validEmbedStatus(st string) bool {
	switch st {
	case EmbedStatusSucceeded, EmbedStatusRefused, EmbedStatusFailed,
		EmbedStatusTimedOut, EmbedStatusRateLimited, EmbedStatusCancelled:
		return true
	default:
		return false
	}
}

func encodeUsageCursor(at time.Time, id string) string {
	return at.UTC().Format(time.RFC3339Nano) + "|" + id
}

func decodeUsageCursor(raw string) (time.Time, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, "", nil
	}
	atStr, id, ok := strings.Cut(raw, "|")
	if !ok || strings.TrimSpace(id) == "" {
		return time.Time{}, "", fmt.Errorf("invalid cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, atStr)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("invalid cursor time")
	}
	return t.UTC(), id, nil
}

// ListEmbeddingUsage reads embedding_usage_records ordered oldest-first by
// (occurred_at, record_id) for deterministic window export and pagination.
func (s *Store) ListEmbeddingUsage(ctx context.Context, req EmbeddingUsageQuery) (EmbeddingUsagePage, error) {
	page := EmbeddingUsagePage{Records: []EmbeddingUsageRecord{}, WriteErrors: s.EmbeddingUsageWriteErrors()}
	if s == nil {
		return page, fmt.Errorf("embedding usage: nil store")
	}
	if err := s.ensureEmbeddingUsageTable(ctx); err != nil {
		return page, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = embeddingUsageDefaultLimit
	}
	if limit > embeddingUsageMaxLimit {
		limit = embeddingUsageMaxLimit
	}
	var conds []string
	var args []any
	if !req.Since.IsZero() {
		conds = append(conds, `occurred_at >= ?`)
		args = append(args, req.Since.UTC())
	}
	if !req.Until.IsZero() {
		conds = append(conds, `occurred_at < ?`)
		args = append(args, req.Until.UTC())
	}
	if shape := strings.TrimSpace(req.Shape); shape != "" {
		conds = append(conds, `shape = ?`)
		args = append(args, shape)
	}
	if st := strings.TrimSpace(req.Status); st != "" {
		if !validEmbedStatus(st) {
			return page, fmt.Errorf("embedding usage: invalid status %q", st)
		}
		conds = append(conds, `status = ?`)
		args = append(args, st)
	}
	if owner := strings.TrimSpace(req.OwnerID); owner != "" {
		conds = append(conds, `owner_id = ?`)
		args = append(args, owner)
	}
	if comp := strings.TrimSpace(req.ComputerID); comp != "" {
		conds = append(conds, `computer_id = ?`)
		args = append(args, comp)
	}
	if strings.TrimSpace(req.After) != "" {
		afterAt, afterID, err := decodeUsageCursor(req.After)
		if err != nil {
			return page, fmt.Errorf("embedding usage: %w", err)
		}
		conds = append(conds, `(occurred_at, record_id) > (?, ?)`)
		args = append(args, afterAt, afterID)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit+1)

	rows, err := s.corpus().QueryContext(ctx, `SELECT
		record_id, batch_id, occurred_at, stage, shape, caller, embedder_unit, provider,
		model_hash, served_model, attempt, status, error_class, http_status,
		item_count, input_bytes, input_runes, prompt_tokens, total_tokens,
		token_count_status, latency_ms, owner_id, computer_id
		FROM embedding_usage_records`+where+`
		ORDER BY occurred_at ASC, record_id ASC
		LIMIT ?`, args...)
	if err != nil {
		return page, fmt.Errorf("embedding usage: query: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		if len(page.Records) == limit {
			last := page.Records[len(page.Records)-1]
			page.NextCursor = encodeUsageCursor(last.OccurredAt, last.RecordID)
			break
		}
		var (
			r  EmbeddingUsageRecord
			pt sql.NullInt64
			tt sql.NullInt64
		)
		if err := rows.Scan(
			&r.RecordID, &r.BatchID, &r.OccurredAt, &r.Stage, &r.Shape, &r.Caller,
			&r.EmbedderUnit, &r.Provider, &r.ModelHash, &r.ServedModel, &r.Attempt,
			&r.Status, &r.ErrorClass, &r.HTTPStatus, &r.ItemCount, &r.InputBytes, &r.InputRunes,
			&pt, &tt, &r.TokenCountStatus, &r.LatencyMS, &r.OwnerID, &r.ComputerID,
		); err != nil {
			return page, fmt.Errorf("embedding usage: scan: %w", err)
		}
		r.OccurredAt = r.OccurredAt.UTC()
		if pt.Valid {
			v := pt.Int64
			r.PromptTokens = &v
		}
		if tt.Valid {
			v := tt.Int64
			r.TotalTokens = &v
		}
		if r.TokenCountStatus != TokenCountReported {
			page.MissingTokenRecords++
		}
		page.Records = append(page.Records, r)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("embedding usage: rows: %w", err)
	}
	return page, nil
}

// HandleEmbeddingUsage serves GET /internal/platform/vectors/embedding-usage.
// Host-internal authority only (guests and public proxy are refused).
func (h *Handler) HandleEmbeddingUsage(w http.ResponseWriter, r *http.Request) {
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
	req := EmbeddingUsageQuery{
		Shape:      strings.TrimSpace(q.Get("shape")),
		Status:     strings.TrimSpace(q.Get("status")),
		OwnerID:    strings.TrimSpace(q.Get("owner_id")),
		ComputerID: strings.TrimSpace(q.Get("computer_id")),
		After:      strings.TrimSpace(q.Get("after")),
	}
	if req.Status != "" && !validEmbedStatus(req.Status) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid status"})
		return
	}
	if req.After != "" {
		if _, _, err := decodeUsageCursor(req.After); err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > embeddingUsageMaxLimit {
			writeJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("limit must be between 1 and %d", embeddingUsageMaxLimit)})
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
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format != "" && format != "json" && format != "ndjson" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "format must be json or ndjson"})
		return
	}
	if format == "ndjson" {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		enc := json.NewEncoder(w)
		pageReq := req
		if pageReq.Limit <= 0 {
			pageReq.Limit = embeddingUsageMaxLimit
		}
		for {
			page, err := h.service.store.ListEmbeddingUsage(r.Context(), pageReq)
			if err != nil {
				log.Printf("corpusd embedding usage ndjson: %v", err)
				return
			}
			for _, rec := range page.Records {
				if err := enc.Encode(rec); err != nil {
					return
				}
			}
			if flusher != nil {
				flusher.Flush()
			}
			if page.NextCursor == "" || req.Limit > 0 {
				return
			}
			pageReq.After = page.NextCursor
		}
	}
	page, err := h.service.store.ListEmbeddingUsage(r.Context(), req)
	if err != nil {
		log.Printf("corpusd embedding usage: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "embedding usage query failed"})
		return
	}
	writeJSON(w, http.StatusOK, page)
}
