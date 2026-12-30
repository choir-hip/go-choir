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
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

const (
	embeddingUsageTable       = "embedding_usage_records"
	embeddingUsageScopesTable = "embedding_usage_scopes"
	EmbeddingUsagePath        = "/internal/platform/vectors/embedding-usage"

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

	TokenCountReported    = "reported"
	TokenCountPartial     = "partial"
	TokenCountMissing     = "missing"
	TokenCountSharedBatch = "shared_batch"

	embeddingUsageDefaultLimit = 100
	embeddingUsageMaxLimit     = 1000
	embeddingUsageQueueSize    = 1024
	embeddingUsageWriteTimeout = 2 * time.Second
)

// Tunable shutdown/export bounds (vars so tests can exercise bounded shutdown
// and multi-page NDJSON streaming without long sleeps or huge fixtures).
var (
	embeddingUsageCloseTimeout   = 2 * time.Second
	embeddingUsageCancelGrace    = 500 * time.Millisecond
	embeddingUsageNDJSONPageSize = embeddingUsageMaxLimit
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
	computer_id        TEXT NOT NULL DEFAULT '',
	mixed_scope        BOOLEAN NOT NULL DEFAULT FALSE
);
ALTER TABLE embedding_usage_records
	ADD COLUMN IF NOT EXISTS mixed_scope BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS idx_embedding_usage_occurred
	ON embedding_usage_records (occurred_at DESC, record_id DESC);
CREATE INDEX IF NOT EXISTS idx_embedding_usage_scope_occurred
	ON embedding_usage_records (owner_id, computer_id, occurred_at DESC)
	WHERE owner_id <> '';
CREATE TABLE IF NOT EXISTS embedding_usage_scopes (
	record_id   TEXT NOT NULL REFERENCES embedding_usage_records(record_id) ON DELETE CASCADE,
	owner_id    TEXT NOT NULL,
	computer_id TEXT NOT NULL DEFAULT '',
	item_count  INTEGER NOT NULL,
	input_bytes BIGINT NOT NULL DEFAULT 0,
	input_runes BIGINT NOT NULL DEFAULT 0,
	PRIMARY KEY (record_id, owner_id, computer_id)
);
CREATE INDEX IF NOT EXISTS idx_embedding_usage_scopes_owner
	ON embedding_usage_scopes (owner_id, computer_id, record_id);
`

func (s *Store) ensureEmbeddingUsageTable(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("embedding usage: nil store")
	}
	if s.retrievalState.embeddingUsageReady.Load() {
		return nil
	}
	s.retrievalState.embeddingUsageMu.Lock()
	defer s.retrievalState.embeddingUsageMu.Unlock()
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

// EmbeddingUsageDropped returns how many embedding usage records were dropped
// because the bounded async queue was full or the store was closing.
func (s *Store) EmbeddingUsageDropped() int64 {
	if s == nil {
		return 0
	}
	return s.vec.usageDropped.Load()
}

type embedUsageScopeSlice struct {
	OwnerID    string
	ComputerID string
	ItemCount  int
	InputBytes int64
	InputRunes int64
}

type embedUsageInFlight struct {
	id          uint64
	startedAt   time.Time
	isEmbedCall bool
	owners      map[string]struct{}
	scrubbed    map[string]struct{}
}

type embeddingUsageQueueItem struct {
	rec      *EmbeddingUsageRecord
	scopes   []embedUsageScopeSlice
	inFlight *embedUsageInFlight
	done     chan struct{}
}

// embeddingUsageWriter persists embedding_usage_records (and detachable
// embedding_usage_scopes) asynchronously on a single goroutine without ever
// holding a mutex across channel sends/receives or database I/O.
type embeddingUsageWriter struct {
	store      *Store
	mu         sync.Mutex // guards closed, queue, queuedRecs ONLY
	closed     bool
	queue      []embeddingUsageQueueItem
	queuedRecs int
	notify     chan struct{} // buffered(1), signaled strictly outside mu
	baseCtx    context.Context
	cancel     context.CancelFunc
	doneCh     chan struct{}
}

func (s *Store) getOrStartEmbeddingUsageWriter() *embeddingUsageWriter {
	s.vec.usageWriterMu.Lock()
	if s.vec.usageWriterClosed {
		s.vec.usageWriterMu.Unlock()
		return nil
	}
	w := s.vec.usageWriter
	if w == nil {
		baseCtx, cancel := context.WithCancel(context.Background())
		w = &embeddingUsageWriter{
			store:   s,
			notify:  make(chan struct{}, 1),
			baseCtx: baseCtx,
			cancel:  cancel,
			doneCh:  make(chan struct{}),
		}
		s.vec.usageWriter = w
		go w.run()
	}
	s.vec.usageWriterMu.Unlock()
	return w
}

func (w *embeddingUsageWriter) signal() {
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *embeddingUsageWriter) run() {
	defer close(w.doneCh)
	for {
		w.mu.Lock()
		if len(w.queue) == 0 {
			if w.closed {
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
			<-w.notify
			continue
		}
		item := w.queue[0]
		w.queue[0] = embeddingUsageQueueItem{}
		w.queue = w.queue[1:]
		if item.rec != nil {
			w.queuedRecs--
		}
		if len(w.queue) == 0 {
			w.queue = nil
		}
		w.mu.Unlock()

		if item.rec != nil {
			if w.baseCtx.Err() != nil {
				w.store.vec.usageDropped.Add(1)
			} else {
				w.store.persistEmbeddingUsageRecord(w.baseCtx, *item.rec, item.scopes, item.inFlight)
			}
		}
		if item.inFlight != nil {
			w.store.finishEmbedUsageInFlight(item.inFlight)
		}
		if item.done != nil {
			close(item.done)
		}
	}
}

func (s *Store) closeEmbeddingUsageWriter() {
	if s == nil {
		return
	}
	s.vec.usageWriterMu.Lock()
	s.vec.usageWriterClosed = true
	w := s.vec.usageWriter
	s.vec.usageWriterMu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	w.signal()
	timer := time.NewTimer(embeddingUsageCloseTimeout)
	defer timer.Stop()
	select {
	case <-w.doneCh:
		w.cancel()
	case <-timer.C:
		w.cancel()
		// Bounded grace wait for w.run() to observe cancellation; never block
		// Store.Close() unboundedly if the underlying DB driver ignores cancel.
		cancelTimer := time.NewTimer(embeddingUsageCancelGrace)
		defer cancelTimer.Stop()
		select {
		case <-w.doneCh:
		case <-cancelTimer.C:
			w.mu.Lock()
			if w.queuedRecs > 0 {
				s.vec.usageDropped.Add(int64(w.queuedRecs))
			}
			for _, item := range w.queue {
				if item.inFlight != nil {
					s.finishEmbedUsageInFlight(item.inFlight)
				}
				if item.done != nil {
					close(item.done)
				}
			}
			w.queue = nil
			w.queuedRecs = 0
			w.mu.Unlock()
		}
	}
}

// FlushEmbeddingUsage waits until all embedding usage records queued prior to
// this call have been processed by the async writer, bounded by ctx.
func (s *Store) FlushEmbeddingUsage(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.vec.usageWriterMu.Lock()
	w := s.vec.usageWriter
	s.vec.usageWriterMu.Unlock()
	if w == nil {
		return nil
	}
	done := make(chan struct{})
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		select {
		case <-w.doneCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.queue = append(w.queue, embeddingUsageQueueItem{done: done})
	w.mu.Unlock()
	w.signal()
	select {
	case <-done:
		return nil
	case <-w.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// beginEmbedUsageInFlight atomically samples the monotonic call timestamp and
// registers the call in usageInFlight under usagePurgeMu BEFORE any input
// measurement or embedder I/O. Serializing time sampling with snapshotUsageExport
// and PurgeEmbeddingUsageOwner prevents any call from landing behind a
// complete export watermark or escaping an active purge.
func (s *Store) beginEmbedUsageInFlight(owners []string, parent *embedUsageInFlight) (*embedUsageInFlight, time.Time) {
	if s == nil {
		return nil, time.Now().UTC().Truncate(time.Microsecond)
	}
	ownerSet := map[string]struct{}{}
	for _, o := range owners {
		o = strings.TrimSpace(o)
		if o != "" {
			ownerSet[o] = struct{}{}
		}
	}
	s.vec.usagePurgeMu.Lock()
	defer s.vec.usagePurgeMu.Unlock()
	now := s.clockNow().UTC().Truncate(time.Microsecond)
	if !s.vec.usageWatermarkFloor.IsZero() && now.Before(s.vec.usageWatermarkFloor) {
		now = s.vec.usageWatermarkFloor
	}
	if now.After(s.vec.usageLatestAttempt) {
		s.vec.usageLatestAttempt = now
	}
	s.vec.usageInFlightSeq++
	inf := &embedUsageInFlight{
		id:          s.vec.usageInFlightSeq,
		startedAt:   now,
		isEmbedCall: true,
		owners:      ownerSet,
		scrubbed:    map[string]struct{}{},
	}
	if parent != nil {
		for o := range parent.scrubbed {
			inf.scrubbed[o] = struct{}{}
		}
	}
	for o := range ownerSet {
		if s.vec.usageActivePurge[o] > 0 {
			inf.scrubbed[o] = struct{}{}
		}
	}
	if s.vec.usageInFlight == nil {
		s.vec.usageInFlight = map[uint64]*embedUsageInFlight{}
	}
	s.vec.usageInFlight[inf.id] = inf
	return inf, now
}

// beginEmbedUsagePurgeGuard registers a purge-only lifetime guard in
// usageInFlight BEFORE validating live og_objects membership and calling
// embedInputsBetweenWith. Unlike beginEmbedUsageInFlight, it does not claim an
// embed-call timestamp for export watermarks, while PurgeEmbeddingUsageOwner
// still marks its scrubbed owners so any purge racing after live-membership
// validation scrubs all downstream usage records and fallback retries.
func (s *Store) beginEmbedUsagePurgeGuard(owners []string) *embedUsageInFlight {
	if s == nil {
		return nil
	}
	ownerSet := map[string]struct{}{}
	for _, o := range owners {
		o = strings.TrimSpace(o)
		if o != "" {
			ownerSet[o] = struct{}{}
		}
	}
	if len(ownerSet) == 0 {
		return nil
	}
	s.vec.usagePurgeMu.Lock()
	defer s.vec.usagePurgeMu.Unlock()
	s.vec.usageInFlightSeq++
	inf := &embedUsageInFlight{
		id:          s.vec.usageInFlightSeq,
		isEmbedCall: false,
		owners:      ownerSet,
		scrubbed:    map[string]struct{}{},
	}
	for o := range ownerSet {
		if s.vec.usageActivePurge[o] > 0 {
			inf.scrubbed[o] = struct{}{}
		}
	}
	if s.vec.usageInFlight == nil {
		s.vec.usageInFlight = map[uint64]*embedUsageInFlight{}
	}
	s.vec.usageInFlight[inf.id] = inf
	return inf
}

// ceilMicrosecond returns the smallest PostgreSQL TIMESTAMPTZ (integer
// microsecond precision) >= t. Because PostgreSQL stores TIMESTAMPTZ in
// integer microseconds and pgx/v5 truncates sub-microsecond nanoseconds when
// binding parameters, normalizing half-open query bounds via ceilMicrosecond
// preserves exact mathematical semantics for every persisted microsecond x:
//
//	x >= t  <=>  x >= ceilMicrosecond(t)
//	x <  t  <=>  x <  ceilMicrosecond(t)
//
// Contiguous half-open partitions [a, b) ∪ [b, c) therefore never overlap or
// drop rows for any arbitrary nanosecond boundary.
func ceilMicrosecond(t time.Time) time.Time {
	u := t.UTC()
	tr := u.Truncate(time.Microsecond)
	if u.After(tr) {
		return tr.Add(time.Microsecond)
	}
	return tr
}

// snapshotUsageExport atomically computes the finite microsecond-aligned
// export upper bound, advances usageWatermarkFloor so future calls cannot land
// behind effectiveUntil, and counts in-flight calls started strictly before
// effectiveUntil under usagePurgeMu.
func (s *Store) snapshotUsageExport(reqUntil time.Time) (effectiveUntil time.Time, windowNotClosed bool, inFlight int64) {
	if s == nil {
		return time.Now().UTC().Truncate(time.Microsecond).Add(time.Microsecond), false, 0
	}
	s.vec.usagePurgeMu.Lock()
	defer s.vec.usagePurgeMu.Unlock()
	clockNowUS := s.clockNow().UTC().Truncate(time.Microsecond)
	realSnapshotNow := clockNowUS.Add(time.Microsecond)
	// An idle reader must not advance the next call's timestamp. At the
	// same wall-clock tick the same half-open bound is still valid. A new
	// dispatch at that bound must still appear in the next export.
	snapshotNow := realSnapshotNow
	if s.vec.usageWatermarkFloor.After(snapshotNow) {
		snapshotNow = s.vec.usageWatermarkFloor
	}
	if !s.vec.usageLatestAttempt.Before(snapshotNow) {
		snapshotNow = s.vec.usageLatestAttempt.Add(time.Microsecond)
	}
	if reqUntil.IsZero() {
		effectiveUntil = snapshotNow
	} else {
		reqUntilUS := ceilMicrosecond(reqUntil)
		windowNotClosed = reqUntilUS.After(realSnapshotNow)
		// Prior exports can move the logical clock beyond the requested end.
		// Clamp the read independently of the wall-clock completeness check.
		effectiveUntil = reqUntilUS
		if snapshotNow.Before(effectiveUntil) {
			effectiveUntil = snapshotNow
		}
	}
	if effectiveUntil.After(s.vec.usageWatermarkFloor) {
		s.vec.usageWatermarkFloor = effectiveUntil
	}
	for _, inf := range s.vec.usageInFlight {
		if inf.isEmbedCall && inf.startedAt.Before(effectiveUntil) {
			inFlight++
		}
	}
	return effectiveUntil, windowNotClosed, inFlight
}

// inFlightEmbedCountBefore reports how many embedder calls (or fallback
// batches) started strictly before until are still in flight (not yet written
// to PostgreSQL), so exports withhold completeness when earlier calls could
// still land behind the cursor.
func (s *Store) inFlightEmbedCountBefore(until time.Time) int64 {
	if s == nil {
		return 0
	}
	s.vec.usagePurgeMu.Lock()
	defer s.vec.usagePurgeMu.Unlock()
	var n int64
	for _, inf := range s.vec.usageInFlight {
		if inf.isEmbedCall && (until.IsZero() || inf.startedAt.Before(until)) {
			n++
		}
	}
	return n
}

func (s *Store) syncEmbedUsageParentScrub(inf, parent *embedUsageInFlight) {
	if s == nil || inf == nil || parent == nil {
		return
	}
	s.vec.usagePurgeMu.Lock()
	for o := range parent.scrubbed {
		inf.scrubbed[o] = struct{}{}
	}
	s.vec.usagePurgeMu.Unlock()
}

func (s *Store) finishEmbedUsageInFlight(inf *embedUsageInFlight) {
	if s == nil || inf == nil {
		return
	}
	s.vec.usagePurgeMu.Lock()
	delete(s.vec.usageInFlight, inf.id)
	s.vec.usagePurgeMu.Unlock()
}

func (s *Store) scrubEmbeddingUsageRecord(rec *EmbeddingUsageRecord, scopes *[]embedUsageScopeSlice, inf *embedUsageInFlight) {
	if s == nil || rec == nil {
		return
	}
	s.vec.usagePurgeMu.Lock()
	defer s.vec.usagePurgeMu.Unlock()
	isScrubbed := func(owner string) bool {
		if owner == "" {
			return false
		}
		if s.vec.usageActivePurge[owner] > 0 {
			return true
		}
		if inf != nil {
			_, ok := inf.scrubbed[owner]
			return ok
		}
		return false
	}
	if isScrubbed(rec.OwnerID) {
		rec.OwnerID = ""
		rec.ComputerID = ""
	}
	if scopes != nil && len(*scopes) > 0 {
		kept := (*scopes)[:0]
		for _, sc := range *scopes {
			if isScrubbed(sc.OwnerID) {
				continue
			}
			kept = append(kept, sc)
		}
		*scopes = kept
	}
}

// PurgeEmbeddingUsageOwner scrubs owner_id/computer_id from single-owner rows
// in embedding_usage_records and deletes owner rows from embedding_usage_scopes
// (including records currently queued in the async writer or produced by
// in-flight embedder calls), while preserving shared host cost totals and
// co-batched owners' attribution.
func (s *Store) PurgeEmbeddingUsageOwner(ctx context.Context, userID string) (int64, error) {
	if s == nil {
		return 0, nil
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return 0, nil
	}
	s.vec.usagePurgeMu.Lock()
	if s.vec.usageActivePurge == nil {
		s.vec.usageActivePurge = map[string]int{}
	}
	s.vec.usageActivePurge[userID]++
	for _, inf := range s.vec.usageInFlight {
		if _, ok := inf.owners[userID]; ok {
			inf.scrubbed[userID] = struct{}{}
		}
	}
	s.vec.usagePurgeMu.Unlock()
	defer func() {
		s.vec.usagePurgeMu.Lock()
		if n := s.vec.usageActivePurge[userID] - 1; n <= 0 {
			delete(s.vec.usageActivePurge, userID)
		} else {
			s.vec.usageActivePurge[userID] = n
		}
		s.vec.usagePurgeMu.Unlock()
	}()

	if err := s.FlushEmbeddingUsage(ctx); err != nil {
		return 0, fmt.Errorf("flush: %w", err)
	}
	var total int64
	var regScopes *string
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass($1)::text`, embeddingUsageScopesTable).Scan(&regScopes); err != nil {
		return total, fmt.Errorf("check %s: %w", embeddingUsageScopesTable, err)
	}
	if regScopes != nil {
		res, err := s.corpus().ExecContext(ctx, `DELETE FROM embedding_usage_scopes WHERE owner_id = ?`, userID)
		if err != nil {
			return total, fmt.Errorf("scopes: %w", err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	var regRecs *string
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass($1)::text`, embeddingUsageTable).Scan(&regRecs); err != nil {
		return total, fmt.Errorf("check %s: %w", embeddingUsageTable, err)
	}
	if regRecs != nil {
		res, err := s.corpus().ExecContext(ctx, `UPDATE embedding_usage_records SET owner_id = '', computer_id = '' WHERE owner_id = ?`, userID)
		if err != nil {
			return total, fmt.Errorf("records: %w", err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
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
	SharedBatch      bool      `json:"shared_batch,omitempty"`
}

type embedItemScope struct {
	OwnerID    string
	ComputerID string
}

type embedCallOpts struct {
	BatchID        string
	Shape          string
	Caller         string
	Unit           string
	Attempt        int
	OwnerID        string
	ComputerID     string
	ItemScopes     []embedItemScope
	parentInFlight *embedUsageInFlight
}

func collectEmbedOwners(owner string, scopes []embedItemScope) []string {
	var out []string
	seen := map[string]struct{}{}
	add := func(o string) {
		o = strings.TrimSpace(o)
		if o == "" {
			return
		}
		if _, ok := seen[o]; ok {
			return
		}
		seen[o] = struct{}{}
		out = append(out, o)
	}
	add(owner)
	for _, sc := range scopes {
		add(sc.OwnerID)
	}
	return out
}

// aggregateEmbedScopes determines whether a call is homogeneous (single scope,
// stored directly on embedding_usage_records) or mixed-scope (shared host cost
// stored once on embedding_usage_records with an empty owner and mixed_scope=true,
// plus detachable private per-scope item/byte/rune slices for
// embedding_usage_scopes).
func aggregateEmbedScopes(inputs []string, scopes []embedItemScope, fallbackOwner, fallbackComp string) (ownerID, compID string, mixed bool, slices []embedUsageScopeSlice) {
	if len(scopes) == 0 || len(scopes) != len(inputs) {
		return strings.TrimSpace(fallbackOwner), strings.TrimSpace(fallbackComp), false, nil
	}
	type scopeKey struct {
		owner, comp string
	}
	var order []scopeKey
	byKey := map[scopeKey]*embedUsageScopeSlice{}
	for i, sc := range scopes {
		k := scopeKey{owner: strings.TrimSpace(sc.OwnerID), comp: strings.TrimSpace(sc.ComputerID)}
		sl, ok := byKey[k]
		if !ok {
			sl = &embedUsageScopeSlice{OwnerID: k.owner, ComputerID: k.comp}
			byKey[k] = sl
			order = append(order, k)
		}
		sl.ItemCount++
		sl.InputBytes += int64(len(inputs[i]))
		sl.InputRunes += int64(utf8.RuneCountInString(inputs[i]))
	}
	if len(order) == 1 {
		return order[0].owner, order[0].comp, false, nil
	}
	for _, k := range order {
		if k.owner == "" {
			continue
		}
		slices = append(slices, *byKey[k])
	}
	return "", "", true, slices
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
	// Atomically sample occurred_at and register in usageInFlight BEFORE
	// measuring inputs or invoking the embedder so no concurrent export
	// watermark or purge can slip between time sampling and registration.
	callOwners := collectEmbedOwners(opts.OwnerID, opts.ItemScopes)
	inFlight, now := s.beginEmbedUsageInFlight(callOwners, opts.parentInFlight)
	enqueued := false
	defer func() {
		if !enqueued {
			s.finishEmbedUsageInFlight(inFlight)
		}
	}()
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
	ownerID, compID, mixed, scopeSlices := aggregateEmbedScopes(inputs, opts.ItemScopes, opts.OwnerID, opts.ComputerID)

	batchID := strings.TrimSpace(opts.BatchID)
	if batchID == "" {
		batchID = newEmbedLedgerID("eb", now)
	}
	rec := EmbeddingUsageRecord{
		RecordID:         newEmbedLedgerID("eu", now),
		BatchID:          batchID,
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
		OwnerID:          ownerID,
		ComputerID:       compID,
		SharedBatch:      mixed,
	}
	if emb == nil {
		rec.Status = EmbedStatusFailed
		rec.ErrorClass = "unconfigured"
		rec.LatencyMS = time.Since(monoStart).Milliseconds()
		s.syncEmbedUsageParentScrub(inFlight, opts.parentInFlight)
		enqueued = true
		s.enqueueEmbeddingUsageRecordWithScopes(rec, scopeSlices, inFlight)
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
	// Record server-reported usage truthfully whenever the server returned it
	// (including HTTP 200 responses that failed client vector validation), and
	// never synthesize an omitted prompt_tokens or total_tokens field.
	if usage.Reported {
		if usage.PromptTokensReported && usage.PromptTokens >= 0 {
			pt := usage.PromptTokens
			rec.PromptTokens = &pt
		}
		if usage.TotalTokensReported && usage.TotalTokens >= 0 {
			tt := usage.TotalTokens
			rec.TotalTokens = &tt
		}
		switch {
		case rec.PromptTokens != nil && rec.TotalTokens != nil:
			rec.TokenCountStatus = TokenCountReported
		case rec.PromptTokens != nil || rec.TotalTokens != nil:
			rec.TokenCountStatus = TokenCountPartial
		default:
			rec.TokenCountStatus = TokenCountMissing
		}
	}
	s.syncEmbedUsageParentScrub(inFlight, opts.parentInFlight)
	enqueued = true
	s.enqueueEmbeddingUsageRecordWithScopes(rec, scopeSlices, inFlight)
	return vecs, err
}

// enqueueEmbeddingUsageRecord hands rec to the bounded async writer without
// blocking the caller (live queries never stall on Postgres). If the writer is
// closed or the queue is full, the drop is counted via EmbeddingUsageDropped().
func (s *Store) enqueueEmbeddingUsageRecord(rec EmbeddingUsageRecord, inFlight *embedUsageInFlight) {
	s.enqueueEmbeddingUsageRecordWithScopes(rec, nil, inFlight)
}

func (s *Store) enqueueEmbeddingUsageRecordWithScopes(rec EmbeddingUsageRecord, scopes []embedUsageScopeSlice, inFlight *embedUsageInFlight) {
	if s == nil {
		return
	}
	w := s.getOrStartEmbeddingUsageWriter()
	if w == nil {
		s.vec.usageDropped.Add(1)
		s.finishEmbedUsageInFlight(inFlight)
		return
	}
	cp := rec
	var scopesCopy []embedUsageScopeSlice
	if len(scopes) > 0 {
		scopesCopy = append([]embedUsageScopeSlice(nil), scopes...)
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		s.vec.usageDropped.Add(1)
		s.finishEmbedUsageInFlight(inFlight)
		return
	}
	if w.queuedRecs >= embeddingUsageQueueSize {
		w.mu.Unlock()
		s.vec.usageDropped.Add(1)
		s.finishEmbedUsageInFlight(inFlight)
		log.Printf("corpusd embedding_usage queue full; dropped record=%s shape=%s", rec.RecordID, rec.Shape)
		return
	}
	w.queue = append(w.queue, embeddingUsageQueueItem{rec: &cp, scopes: scopesCopy, inFlight: inFlight})
	w.queuedRecs++
	w.mu.Unlock()
	w.signal()
}

func (s *Store) persistEmbeddingUsageRecord(parentCtx context.Context, rec EmbeddingUsageRecord, scopes []embedUsageScopeSlice, inFlight *embedUsageInFlight) {
	if s == nil {
		return
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	writeCtx, cancel := context.WithTimeout(parentCtx, embeddingUsageWriteTimeout)
	defer cancel()
	if hook := s.vec.usageWriteHook; hook != nil {
		if err := hook(writeCtx, rec); err != nil {
			s.vec.usageWriteErrors.Add(1)
			log.Printf("corpusd embedding_usage write record=%s err=%v", rec.RecordID, err)
			return
		}
	}
	// Apply any concurrent/in-flight account-purge scrubs immediately before
	// writing to PostgreSQL so purged owners are never resurrected.
	s.scrubEmbeddingUsageRecord(&rec, &scopes, inFlight)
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
	insertRec := func(exec sqlExecer) error {
		_, err := exec.ExecContext(writeCtx, `INSERT INTO embedding_usage_records (
			record_id, batch_id, occurred_at, stage, shape, caller, embedder_unit, provider,
			model_hash, served_model, attempt, status, error_class, http_status,
			item_count, input_bytes, input_runes, prompt_tokens, total_tokens,
			token_count_status, latency_ms, owner_id, computer_id, mixed_scope
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (record_id) DO NOTHING`,
			rec.RecordID, rec.BatchID, rec.OccurredAt.UTC(), rec.Stage, rec.Shape, rec.Caller,
			rec.EmbedderUnit, rec.Provider, rec.ModelHash, rec.ServedModel, rec.Attempt,
			rec.Status, rec.ErrorClass, rec.HTTPStatus, rec.ItemCount, rec.InputBytes, rec.InputRunes,
			pt, tt, rec.TokenCountStatus, rec.LatencyMS, rec.OwnerID, rec.ComputerID, rec.SharedBatch)
		return err
	}
	if len(scopes) == 0 {
		if err := insertRec(s.corpus()); err != nil {
			s.vec.usageWriteErrors.Add(1)
			log.Printf("corpusd embedding_usage write record=%s err=%v", rec.RecordID, err)
		}
		return
	}
	tx, err := s.corpus().BeginTx(writeCtx, nil)
	if err != nil {
		s.vec.usageWriteErrors.Add(1)
		log.Printf("corpusd embedding_usage begin tx record=%s err=%v", rec.RecordID, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertRec(tx); err != nil {
		s.vec.usageWriteErrors.Add(1)
		log.Printf("corpusd embedding_usage write record=%s err=%v", rec.RecordID, err)
		return
	}
	for _, sc := range scopes {
		if sc.OwnerID == "" {
			continue
		}
		if _, err := tx.ExecContext(writeCtx, `INSERT INTO embedding_usage_scopes (
			record_id, owner_id, computer_id, item_count, input_bytes, input_runes
		) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (record_id, owner_id, computer_id) DO NOTHING`,
			rec.RecordID, sc.OwnerID, sc.ComputerID, sc.ItemCount, sc.InputBytes, sc.InputRunes); err != nil {
			s.vec.usageWriteErrors.Add(1)
			log.Printf("corpusd embedding_usage write scope record=%s err=%v", rec.RecordID, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.vec.usageWriteErrors.Add(1)
		log.Printf("corpusd embedding_usage commit record=%s err=%v", rec.RecordID, err)
	}
}

// EmbeddingUsageQuery filters durable embedding usage records for internal
// inspection or K27 N0 usage export.
type EmbeddingUsageQuery struct {
	Since          time.Time
	Until          time.Time
	Shape          string
	Status         string
	OwnerID        string
	ComputerID     string
	Limit          int
	After          string // "<RFC3339Nano>|<record_id>"
	snapshotPinned bool
}

func (q EmbeddingUsageQuery) invertedWindow() bool {
	// A pinned end is an internal snapshot bound, not a client-supplied
	// interval. For a future start report incomplete at that watermark.
	return !q.snapshotPinned && !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until)
}

// No cross-process barrier covers calls started by an overlapping writer.
const embeddingCoverageScope = "writer_instance"

// EmbeddingUsagePage holds one keyset-ordered page of EmbeddingUsageRecords
// bounded by a finite SnapshotUntil watermark. CoverageComplete is true ONLY
// when WriteErrors == 0, DroppedRecords == 0, InFlightRecords == 0 before the
// watermark, and the closed window starts within this writer lifetime.
type EmbeddingUsagePage struct {
	Records             []EmbeddingUsageRecord `json:"records"`
	PartialTokenRecords int                    `json:"partial_token_records"`
	MissingTokenRecords int                    `json:"missing_token_records"`
	WriteErrors         int64                  `json:"write_errors"`
	DroppedRecords      int64                  `json:"dropped_records"`
	InFlightRecords     int64                  `json:"in_flight_records"`
	SnapshotUntil       *time.Time             `json:"snapshot_until,omitempty"`
	CoverageScope       string                 `json:"coverage_scope"`
	CoverageSince       time.Time              `json:"coverage_since"`
	CoverageComplete    bool                   `json:"coverage_complete"`
	CoverageReason      string                 `json:"coverage_reason,omitempty"`
	NextCursor          string                 `json:"next_cursor,omitempty"`
}

func (s *Store) usageCoverageState(since, until time.Time, writeErrors, dropped, inFlight int64, windowNotClosed bool) (complete bool, reason string) {
	switch {
	case writeErrors > 0 || dropped > 0:
		return false, "ledger_loss"
	case inFlight > 0:
		return false, "inflight_before_watermark"
	case windowNotClosed || !ceilMicrosecond(since).Before(until):
		return false, "window_not_closed"
	case s.usageStartedAt.IsZero() || since.IsZero() || since.Before(s.usageStartedAt):
		return false, "before_writer_start"
	default:
		return true, ""
	}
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
	page := EmbeddingUsagePage{
		Records:        []EmbeddingUsageRecord{},
		WriteErrors:    s.EmbeddingUsageWriteErrors(),
		DroppedRecords: s.EmbeddingUsageDropped(),
	}
	if s == nil {
		return page, fmt.Errorf("embedding usage: nil store")
	}
	if req.invertedWindow() {
		return page, fmt.Errorf("embedding usage: since must precede until")
	}
	if !req.snapshotPinned {
		if err := s.FlushEmbeddingUsage(ctx); err != nil {
			return page, fmt.Errorf("embedding usage: flush: %w", err)
		}
	}
	var (
		effectiveUntil  time.Time
		windowNotClosed bool
		inFlight        int64
	)
	if req.snapshotPinned && !req.Until.IsZero() {
		effectiveUntil = ceilMicrosecond(req.Until)
		inFlight = s.inFlightEmbedCountBefore(effectiveUntil)
	} else {
		effectiveUntil, windowNotClosed, inFlight = s.snapshotUsageExport(req.Until)
	}
	snapCopy := effectiveUntil
	page.SnapshotUntil = &snapCopy
	page.CoverageScope = embeddingCoverageScope
	page.CoverageSince = s.usageStartedAt
	page.WriteErrors = s.EmbeddingUsageWriteErrors()
	page.DroppedRecords = s.EmbeddingUsageDropped()
	page.InFlightRecords = inFlight
	if hook := s.vec.usageListHook; hook != nil {
		if err := hook(); err != nil {
			return page, err
		}
	}
	if !s.retrievalState.embeddingUsageReady.Load() {
		var exists bool
		if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('embedding_usage_records') IS NOT NULL`).Scan(&exists); err != nil {
			return page, fmt.Errorf("embedding usage: check table: %w", err)
		}
		if !exists {
			return page, fmt.Errorf("embedding usage: missing record ledger")
		}
		s.retrievalState.embeddingUsageReady.Store(true)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = embeddingUsageDefaultLimit
	}
	if limit > embeddingUsageMaxLimit {
		limit = embeddingUsageMaxLimit
	}
	owner := strings.TrimSpace(req.OwnerID)
	comp := strings.TrimSpace(req.ComputerID)
	var conds []string
	var args []any

	var query string
	if owner != "" || comp != "" {
		// Project the requested slice of each mixed batch. Probe the scope
		// primary key per candidate instead of grouping the whole ledger.
		scopeFilter := func(prefix string) string {
			var parts []string
			if owner != "" {
				parts = append(parts, prefix+"owner_id = ?")
				args = append(args, owner)
			}
			if comp != "" {
				parts = append(parts, prefix+"computer_id = ?")
				args = append(args, comp)
			}
			return strings.Join(parts, " AND ")
		}
		subCond := scopeFilter("")
		singleCond := "NOT r.mixed_scope AND " + scopeFilter("r.")
		conds = append(conds, `((`+singleCond+`) OR (r.mixed_scope AND s.record_id IS NOT NULL))`)
		if !req.Since.IsZero() {
			conds = append(conds, `r.occurred_at >= ?`)
			args = append(args, ceilMicrosecond(req.Since))
		}
		conds = append(conds, `r.occurred_at < ?`)
		args = append(args, effectiveUntil)
		if shape := strings.TrimSpace(req.Shape); shape != "" {
			conds = append(conds, `r.shape = ?`)
			args = append(args, shape)
		}
		if st := strings.TrimSpace(req.Status); st != "" {
			if !validEmbedStatus(st) {
				return page, fmt.Errorf("embedding usage: invalid status %q", st)
			}
			conds = append(conds, `r.status = ?`)
			args = append(args, st)
		}
		if strings.TrimSpace(req.After) != "" {
			afterAt, afterID, err := decodeUsageCursor(req.After)
			if err != nil {
				return page, fmt.Errorf("embedding usage: %w", err)
			}
			afterCeil := ceilMicrosecond(afterAt)
			if afterAt.Before(afterCeil) {
				// Sub-microsecond cursor timestamp cannot equal any persisted
				// microsecond row: (x, id) > (afterAt, afterID) <=> x >= ceil_us(afterAt).
				conds = append(conds, `r.occurred_at >= ?`)
				args = append(args, afterCeil)
			} else {
				conds = append(conds, `(r.occurred_at, r.record_id) > (?, ?)`)
				args = append(args, afterCeil, afterID)
			}
		}
		args = append(args, limit+1)
		// Project ONLY the queried owner's slice for mixed_scope batches
		// (never exposing combined batch item_count, input_bytes, tokens,
		// or co-batched owner/computer IDs).
		query = `SELECT
				r.record_id, r.batch_id, r.occurred_at, r.stage, r.shape, r.caller, r.embedder_unit, r.provider,
				r.model_hash, r.served_model, r.attempt, r.status, r.error_class, r.http_status,
				CASE WHEN r.mixed_scope THEN s.item_count ELSE r.item_count END,
				CASE WHEN r.mixed_scope THEN s.input_bytes ELSE r.input_bytes END,
				CASE WHEN r.mixed_scope THEN s.input_runes ELSE r.input_runes END,
				CASE WHEN r.mixed_scope THEN NULL::bigint ELSE r.prompt_tokens END,
				CASE WHEN r.mixed_scope THEN NULL::bigint ELSE r.total_tokens END,
				CASE WHEN r.mixed_scope THEN '` + TokenCountSharedBatch + `' ELSE r.token_count_status END,
				r.latency_ms,
				CASE WHEN r.mixed_scope THEN s.owner_id ELSE r.owner_id END,
				CASE WHEN r.mixed_scope THEN s.computer_id ELSE r.computer_id END,
				r.mixed_scope
				FROM embedding_usage_records r
				LEFT JOIN LATERAL (
                    SELECT record_id,
                        CASE WHEN COUNT(DISTINCT owner_id) = 1 THEN MIN(owner_id) ELSE '' END AS owner_id,
						CASE WHEN COUNT(DISTINCT computer_id) = 1 THEN MIN(computer_id) ELSE '' END AS computer_id,
						SUM(item_count)::integer AS item_count,
						SUM(input_bytes)::bigint AS input_bytes,
						SUM(input_runes)::bigint AS input_runes
					FROM embedding_usage_scopes
					WHERE r.mixed_scope AND record_id = r.record_id AND ` + subCond + `
					GROUP BY record_id
				) s ON s.record_id = r.record_id
				WHERE ` + strings.Join(conds, " AND ") + `
				ORDER BY r.occurred_at ASC, r.record_id ASC
				LIMIT ?`
	} else {
		if !req.Since.IsZero() {
			conds = append(conds, `occurred_at >= ?`)
			args = append(args, ceilMicrosecond(req.Since))
		}
		conds = append(conds, `occurred_at < ?`)
		args = append(args, effectiveUntil)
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
		if strings.TrimSpace(req.After) != "" {
			afterAt, afterID, err := decodeUsageCursor(req.After)
			if err != nil {
				return page, fmt.Errorf("embedding usage: %w", err)
			}
			afterCeil := ceilMicrosecond(afterAt)
			if afterAt.Before(afterCeil) {
				conds = append(conds, `occurred_at >= ?`)
				args = append(args, afterCeil)
			} else {
				conds = append(conds, `(occurred_at, record_id) > (?, ?)`)
				args = append(args, afterCeil, afterID)
			}
		}
		where := ""
		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")
		}
		args = append(args, limit+1)
		query = `SELECT
			record_id, batch_id, occurred_at, stage, shape, caller, embedder_unit, provider,
			model_hash, served_model, attempt, status, error_class, http_status,
			item_count, input_bytes, input_runes, prompt_tokens, total_tokens,
			token_count_status, latency_ms, owner_id, computer_id, mixed_scope
			FROM embedding_usage_records` + where + `
			ORDER BY occurred_at ASC, record_id ASC
			LIMIT ?`
	}

	rows, err := s.corpus().QueryContext(ctx, query, args...)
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
			&pt, &tt, &r.TokenCountStatus, &r.LatencyMS, &r.OwnerID, &r.ComputerID, &r.SharedBatch,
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
		switch r.TokenCountStatus {
		case TokenCountPartial:
			page.PartialTokenRecords++
		case TokenCountMissing:
			page.MissingTokenRecords++
		}
		page.Records = append(page.Records, r)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("embedding usage: rows: %w", err)
	}
	page.CoverageComplete, page.CoverageReason = s.usageCoverageState(req.Since, effectiveUntil,
		page.WriteErrors, page.DroppedRecords, page.InFlightRecords, windowNotClosed,
	)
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
	q, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid usage query"})
		return
	}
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
	// A zero Go bound means omitted. Never turn a supplied timestamp
	// into that sentinel or silently choose between repeated bounds.
	for _, bound := range []struct {
		name string
		dst  *time.Time
	}{
		{"since", &req.Since}, {"until", &req.Until},
	} {
		values, present := q[bound.name]
		if !present {
			continue
		}
		t, err := parseRFC3339Param(strings.TrimSpace(values[0]))
		if len(values) != 1 || err != nil || t.IsZero() {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid " + bound.name})
			return
		}
		*bound.dst = t
	}
	if req.invertedWindow() {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "since must precede until"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format != "" && format != "json" && format != "ndjson" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "format must be json or ndjson"})
		return
	}
	if format == "ndjson" {
		pageReq := req
		bounded := req.Limit > 0
		if !bounded {
			pageReq.Limit = embeddingUsageNDJSONPageSize
			if pageReq.Limit <= 0 {
				pageReq.Limit = embeddingUsageMaxLimit
			}
		}
		// Flush queued items FIRST, then atomically pin a finite snapshot
		// watermark + in-flight count under usagePurgeMu BEFORE fetching page 1
		// so unbounded NDJSON exports always terminate and no post-snapshot
		// call can land behind X-Snapshot-Until.
		if err := h.service.store.FlushEmbeddingUsage(r.Context()); err != nil {
			log.Printf("corpusd embedding usage ndjson flush: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "embedding usage query failed"})
			return
		}
		snapshotUntil, windowNotClosed, startInFlight := h.service.store.snapshotUsageExport(req.Until)
		pageReq.Until = snapshotUntil
		pageReq.snapshotPinned = true

		// Fetch page 1 BEFORE writing HTTP 200 so initial DB errors fail
		// closed with HTTP 500 instead of an empty 200 stream.
		first, err := h.service.store.ListEmbeddingUsage(r.Context(), pageReq)
		if err != nil {
			log.Printf("corpusd embedding usage ndjson: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "embedding usage query failed"})
			return
		}
		inFlight := max(startInFlight, first.InFlightRecords)
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Coverage-Scope", first.CoverageScope)
		w.Header().Set("X-Coverage-Since", first.CoverageSince.Format(time.RFC3339Nano))
		w.Header().Set("X-Snapshot-Until", snapshotUntil.Format(time.RFC3339Nano))
		if bounded {
			complete, reason := h.service.store.usageCoverageState(req.Since, snapshotUntil, first.WriteErrors, first.DroppedRecords, inFlight, windowNotClosed)
			w.Header().Set("X-Usage-Write-Errors", strconv.FormatInt(first.WriteErrors, 10))
			w.Header().Set("X-Usage-Dropped-Records", strconv.FormatInt(first.DroppedRecords, 10))
			w.Header().Set("X-Usage-In-Flight", strconv.FormatInt(inFlight, 10))
			if first.NextCursor != "" {
				w.Header().Set("X-Next-Cursor", first.NextCursor)
			}
			switch {
			case !complete:
				w.Header().Set("X-Stream-Status", "incomplete")
				w.Header().Set("X-Stream-Error", reason)
			case first.NextCursor != "":
				w.Header().Set("X-Stream-Status", "partial")
			default:
				w.Header().Set("X-Stream-Status", "complete")
			}
			w.WriteHeader(http.StatusOK)
			enc := json.NewEncoder(w)
			for _, rec := range first.Records {
				if err := enc.Encode(rec); err != nil {
					return
				}
			}
			return
		}
		// Unbounded stream: declare trailers before 200 OK so consumers can
		// verify zero losses and zero pre-watermark in-flight calls and require
		// X-Stream-Status=complete, failing closed otherwise.
		w.Header().Add("Trailer", "X-Stream-Status")
		w.Header().Add("Trailer", "X-Stream-Error")
		w.Header().Add("Trailer", "X-Usage-Write-Errors")
		w.Header().Add("Trailer", "X-Usage-Dropped-Records")
		w.Header().Add("Trailer", "X-Usage-In-Flight")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		enc := json.NewEncoder(w)
		maxInFlight := inFlight
		setLossTrailers := func() (int64, int64, int64) {
			we := h.service.store.EmbeddingUsageWriteErrors()
			dr := h.service.store.EmbeddingUsageDropped()
			inf := max(maxInFlight, h.service.store.inFlightEmbedCountBefore(snapshotUntil))
			w.Header().Set("X-Usage-Write-Errors", strconv.FormatInt(we, 10))
			w.Header().Set("X-Usage-Dropped-Records", strconv.FormatInt(dr, 10))
			w.Header().Set("X-Usage-In-Flight", strconv.FormatInt(inf, 10))
			return we, dr, inf
		}
		page := first
		for {
			for _, rec := range page.Records {
				if err := enc.Encode(rec); err != nil {
					setLossTrailers()
					w.Header().Set("X-Stream-Status", "error")
					w.Header().Set("X-Stream-Error", "encode_failed")
					return
				}
			}
			if flusher != nil {
				flusher.Flush()
			}
			if page.NextCursor == "" {
				we, dr, inf := setLossTrailers()
				complete, reason := h.service.store.usageCoverageState(req.Since, snapshotUntil, we, dr, inf, windowNotClosed)
				if !complete {
					w.Header().Set("X-Stream-Status", "incomplete")
					w.Header().Set("X-Stream-Error", reason)
				} else {
					w.Header().Set("X-Stream-Status", "complete")
				}
				return
			}
			pageReq.After = page.NextCursor
			page, err = h.service.store.ListEmbeddingUsage(r.Context(), pageReq)
			if err != nil {
				log.Printf("corpusd embedding usage ndjson mid-stream: %v", err)
				setLossTrailers()
				w.Header().Set("X-Stream-Status", "error")
				w.Header().Set("X-Stream-Error", "query_failed")
				return
			}
			if page.InFlightRecords > maxInFlight {
				maxInFlight = page.InFlightRecords
			}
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
