// Package editorial replays actual Autopaper projection events into an
// incremental SQLite read model and produces fixed-head, fixed-clock witnesses
// ordered by the production front-page ranker.
//
// Events are production projection batches (projection_batch_recorded):
// their object_recorded and object_edge_recorded ops carry the real
// choir.publication, choir.publication_version, choir.artifact_manifest,
// choir.wm_event, choir.wm_settlement and choir.wm_citation objects emitted
// by Autopaper and the world machine. The deterministic reducer materializes
// publication state from the canonical (sequence, op index) order; the
// witness builds production front rows and calls frontrank.RankScored. Every
// known publication is reported either as an included story (with ordered
// routes, revision identity, score and basis) or as an explicit exclusion with
// its production reason.
//
// An Apply commits events, affected publication read models and the cursor in
// one SQLite transaction. Duplicate delivery is idempotent, conflicting
// duplicates are refused, and stale cursors/epochs are refused instead of
// silently applying to another lineage. No wall clock is read inside the
// reducer or the witness: the witness clock is explicit and forecast
// settlement/expiry are evaluated at it.
package editorial

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

const SchemaName = "choir.editorial-projection.v3"

var (
	ErrInvalidEvent         = errors.New("editorial: invalid event")
	ErrDuplicate            = errors.New("editorial: conflicting duplicate event")
	ErrStaleHead            = errors.New("editorial: witness head is behind the applied cursor")
	ErrFutureHead           = errors.New("editorial: witness head is ahead of the applied cursor")
	ErrStaleCursor          = errors.New("editorial: stale cursor")
	ErrEpochMismatch        = errors.New("editorial: source epoch mismatch")
	ErrScoreOverlayMismatch = errors.New("editorial: score overlay digest mismatch")
	ErrInvalidSection       = errors.New("editorial: invalid section")
)

// Event is one actual production projection event. Batch is the decoded
// projection batch_recorded payload; EventID/Sequence/EventDigest bind it to
// the canonical tape position. OccurredAt participates in duplicate identity but never serves as
// the witness clock.
type Event struct {
	EventID     string                        `json:"event_id"`
	Sequence    uint64                        `json:"sequence"`
	EventDigest string                        `json:"event_digest,omitempty"`
	OccurredAt  time.Time                     `json:"occurred_at,omitempty"`
	Batch       computerevent.ProjectionBatch `json:"batch"`
}

func NewEvent(sequence uint64, eventID, eventDigest string, occurredAt time.Time, batch computerevent.ProjectionBatch) (Event, error) {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		eventID = strings.TrimSpace(batch.EventID)
	}
	if strings.TrimSpace(batch.EventID) == "" {
		batch.EventID = eventID
	}
	if strings.TrimSpace(eventDigest) != "" && strings.TrimSpace(batch.EventDigest) == "" {
		batch.EventDigest = eventDigest
	}
	e := Event{EventID: eventID, Sequence: sequence, EventDigest: strings.TrimSpace(eventDigest), OccurredAt: occurredAt.UTC(), Batch: batch}
	if e.Batch.EventDigest != "" && e.EventDigest == "" {
		e.EventDigest = e.Batch.EventDigest
	}
	if err := e.Validate(); err != nil {
		return Event{}, err
	}
	return e, nil
}

// DecodeProjectionEvent decodes a production projection_batch_recorded
// plaintext payload through computerevent.DecodeProjectionBatch.
func DecodeProjectionEvent(sequence uint64, eventID, eventDigest string, occurredAt time.Time, batchJSON []byte) (Event, error) {
	batch, err := computerevent.DecodeProjectionBatch(batchJSON)
	if err != nil {
		return Event{}, err
	}
	return NewEvent(sequence, eventID, eventDigest, occurredAt, batch)
}

func (e Event) Validate() error {
	if strings.TrimSpace(e.EventID) == "" || e.Sequence == 0 {
		return fmt.Errorf("%w: event_id and positive sequence are required", ErrInvalidEvent)
	}
	if strings.ContainsAny(e.EventID, "\x00\r\n") {
		return fmt.Errorf("%w: invalid event_id", ErrInvalidEvent)
	}
	if err := e.Batch.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidEvent, err)
	}
	if strings.TrimSpace(e.Batch.EventID) != strings.TrimSpace(e.EventID) {
		return fmt.Errorf("%w: batch event_id %q does not match event %q", ErrInvalidEvent, e.Batch.EventID, e.EventID)
	}
	if e.Batch.EventDigest != "" && !computerevent.IsSHA256(e.Batch.EventDigest) {
		return fmt.Errorf("%w: batch event digest is not sha256", ErrInvalidEvent)
	}
	if e.EventDigest != "" && !computerevent.IsSHA256(e.EventDigest) {
		return fmt.Errorf("%w: event digest is not sha256", ErrInvalidEvent)
	}
	if e.EventDigest != "" && e.Batch.EventDigest != "" && e.EventDigest != e.Batch.EventDigest {
		return fmt.Errorf("%w: event digest disagrees with batch digest", ErrInvalidEvent)
	}
	return nil
}

func (e Event) canonicalHash() (string, error) {
	raw, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return shaHex(raw), nil
}

// Cursor is the committed incremental cursor. Digest and HeadDigest are
// deterministic across arrival batches: HeadDigest chains the canonical events
// and Digest chains HeadDigest with the materialized publication state hashes.
// BatchCount and UpdatedAt are informational only.
type Cursor struct {
	Epoch        string    `json:"epoch"`
	HeadSequence uint64    `json:"head_sequence"`
	HeadDigest   string    `json:"head_digest"`
	EventCount   int       `json:"event_count"`
	BatchCount   int       `json:"batch_count"`
	Digest       string    `json:"digest"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// CursorExpectation guards a resume against a stale cursor or another source
// epoch. Empty fields are wildcards.
type CursorExpectation struct {
	Epoch        string `json:"epoch,omitempty"`
	HeadSequence uint64 `json:"head_sequence,omitempty"`
	HeadDigest   string `json:"head_digest,omitempty"`
	Digest       string `json:"digest,omitempty"`
}

func (c Cursor) Expectation() *CursorExpectation {
	return &CursorExpectation{Epoch: c.Epoch, HeadSequence: c.HeadSequence, HeadDigest: c.HeadDigest, Digest: c.Digest}
}

// Projection is a SQLite incremental editorial read model.
type Projection struct {
	db       *sql.DB
	path     string
	now      func() time.Time
	batchTx  *sql.Tx
	batchCur Cursor
}

// ErrScopeMismatch means an editorial projection path is already bound to a
// different owner/computer/epoch/scenario scope.
var ErrScopeMismatch = errors.New("editorial: projection scope mismatch")

const projectionDDL = `
CREATE TABLE IF NOT EXISTS editorial_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS editorial_events (
  event_id TEXT PRIMARY KEY,
  sequence INTEGER NOT NULL,
  event_hash TEXT NOT NULL,
  event_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_editorial_events_sequence ON editorial_events(sequence, event_id);
CREATE TABLE IF NOT EXISTS editorial_objects (
  canonical_id TEXT PRIMARY KEY,
  object_kind TEXT NOT NULL,
  publication_id TEXT NOT NULL DEFAULT '',
  doc_id TEXT NOT NULL DEFAULT '',
  sequence INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  object_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_editorial_objects_pub ON editorial_objects(publication_id);
CREATE INDEX IF NOT EXISTS idx_editorial_objects_doc ON editorial_objects(doc_id);
CREATE INDEX IF NOT EXISTS idx_editorial_objects_kind_doc ON editorial_objects(object_kind, doc_id);
CREATE INDEX IF NOT EXISTS idx_editorial_objects_pub_kind ON editorial_objects(publication_id, object_kind, sequence);
CREATE TABLE IF NOT EXISTS editorial_edges (
  edge_id TEXT PRIMARY KEY,
  from_id TEXT NOT NULL,
  to_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  sequence INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  edge_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_editorial_edges_from_kind ON editorial_edges(from_id, kind);
CREATE TABLE IF NOT EXISTS editorial_publications (
  publication_id TEXT PRIMARY KEY,
  doc_id TEXT NOT NULL DEFAULT '',
  state_json TEXT NOT NULL,
  state_hash TEXT NOT NULL,
  max_sequence INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_editorial_publications_doc ON editorial_publications(doc_id);
CREATE TABLE IF NOT EXISTS editorial_event_docs (
  event_id TEXT PRIMARY KEY,
  doc_id TEXT NOT NULL,
  sequence INTEGER NOT NULL,
  op_index INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_editorial_event_docs_doc ON editorial_event_docs(doc_id);
CREATE TABLE IF NOT EXISTS editorial_wm_refs (
  object_canonical_id TEXT NOT NULL,
  event_id TEXT NOT NULL,
  PRIMARY KEY(object_canonical_id, event_id)
);
CREATE INDEX IF NOT EXISTS idx_editorial_wm_refs_event ON editorial_wm_refs(event_id);
CREATE TABLE IF NOT EXISTS editorial_cursor (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  epoch TEXT NOT NULL DEFAULT '',
  head_sequence INTEGER NOT NULL,
  head_digest TEXT NOT NULL DEFAULT '',
  event_count INTEGER NOT NULL,
  batch_count INTEGER NOT NULL,
  digest TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`

func Open(path string) (*Projection, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("editorial: path required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(cursorPragmas()); err != nil {
		db.Close()
		return nil, err
	}
	if err := initSchema(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	p := &Projection{db: db, path: path, now: func() time.Time { return time.Now().UTC() }}
	return p, nil
}

func initSchema(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, projectionDDL); err != nil {
		return fmt.Errorf("editorial: schema: %w", err)
	}
	var existing string
	err := db.QueryRowContext(ctx, `SELECT value FROM editorial_meta WHERE key='schema'`).Scan(&existing)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := db.ExecContext(ctx, `INSERT INTO editorial_meta(key, value) VALUES ('schema', ?)`, SchemaName); err != nil {
			return fmt.Errorf("editorial: schema marker: %w", err)
		}
	case err != nil:
		return fmt.Errorf("editorial: schema marker: %w", err)
	case existing != SchemaName:
		return fmt.Errorf("editorial: unsupported schema %q, want %q", existing, SchemaName)
	}
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO editorial_cursor(id, epoch, head_sequence, head_digest, event_count, batch_count, digest, updated_at) VALUES (1, '', 0, '', 0, 0, '', ?)`, time.Time{}.UTC().Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("editorial: cursor init: %w", err)
	}
	return nil
}

func cursorPragmas() string { return "PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;" }

func (p *Projection) Close() error {
	if p == nil || p.db == nil {
		return nil
	}
	if p.batchTx != nil {
		_ = p.batchTx.Rollback()
		p.batchTx = nil
	}
	return p.db.Close()
}

func (p *Projection) Path() string { return p.path }

// BindScope records/checks the owner+computer+epoch+scenario scope of this
// editorial projection path. Reusing one projection file for a different
// scope is refused instead of mixing another computer's events or cursor.
func (p *Projection) BindScope(ctx context.Context, scope string) error {
	if p == nil || p.db == nil {
		return errors.New("editorial: nil projection")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return fmt.Errorf("%w: empty scope", ErrScopeMismatch)
	}
	var existing string
	err := p.db.QueryRowContext(ctx, `SELECT value FROM editorial_meta WHERE key='scope'`).Scan(&existing)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := p.db.ExecContext(ctx, `INSERT INTO editorial_meta(key, value) VALUES ('scope', ?)`, scope); err != nil {
			return fmt.Errorf("editorial: bind scope: %w", err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("editorial: read scope: %w", err)
	case existing != scope:
		return fmt.Errorf("%w: projection %s is bound to %s, not %s", ErrScopeMismatch, p.path, existing, scope)
	}
	return nil
}

func (p *Projection) queryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if p.batchTx != nil {
		return p.batchTx.QueryContext(ctx, query, args...)
	}
	return p.db.QueryContext(ctx, query, args...)
}

// Events returns the applied production projection event log in canonical
// (sequence, event_id) order. It is a read-only resume helper: a durable caller
// can rebuild earlier witnesses from the persisted log without replaying input
// batches or guessing the order.
func (p *Projection) Events(ctx context.Context) ([]Event, error) {
	return p.EventsSince(ctx, 0)
}

// EventsSince returns applied production projection events with sequence >= minSeq
// in canonical (sequence, event_id) order using idx_editorial_events_sequence.
// When minSeq == 0 it returns all applied events.
func (p *Projection) EventsSince(ctx context.Context, minSeq uint64) ([]Event, error) {
	return p.readEvents(ctx, minSeq, nil)
}

// VerifiedEvents checks the full ordered event log against a caller-held
// checkpoint. A self-consistent subset is not a complete history.
func (p *Projection) VerifiedEvents(ctx context.Context, expected Cursor) ([]Event, error) {
	return p.readEvents(ctx, 0, &expected)
}

func (p *Projection) readEvents(ctx context.Context, minSeq uint64, expected *Cursor) ([]Event, error) {
	if p == nil || p.db == nil {
		return nil, errors.New("editorial: nil projection")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var rows *sql.Rows
	var err error
	if minSeq == 0 {
		rows, err = p.queryContext(ctx, `SELECT event_hash, event_json FROM editorial_events ORDER BY sequence ASC, event_id ASC`)
	} else {
		rows, err = p.queryContext(ctx, `SELECT event_hash, event_json FROM editorial_events WHERE sequence >= ? ORDER BY sequence ASC, event_id ASC`, minSeq)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	h := sha256.New()
	var out []Event
	for rows.Next() {
		var storedHash, raw string
		if err := rows.Scan(&storedHash, &raw); err != nil {
			return nil, err
		}
		var ev Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return nil, fmt.Errorf("editorial: decode event: %w", err)
		}
		if err := ev.Validate(); err != nil {
			return nil, fmt.Errorf("editorial: stored event invalid: %w", err)
		}
		gotHash, err := ev.canonicalHash()
		if err != nil {
			return nil, fmt.Errorf("editorial: hash stored event: %w", err)
		}
		if gotHash != storedHash {
			return nil, fmt.Errorf("editorial: stored event %s hash %s does not match recorded %s", ev.EventID, gotHash, storedHash)
		}
		if expected != nil {
			fmt.Fprintf(h, "%d\x00%s\x00%s\n", ev.Sequence, ev.EventID, gotHash)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if expected != nil {
		var head uint64
		if len(out) > 0 {
			head = out[len(out)-1].Sequence
		}
		if len(out) != expected.EventCount || head != expected.HeadSequence ||
			(len(out) > 0 || expected.HeadDigest != "") && hex.EncodeToString(h.Sum(nil)) != expected.HeadDigest {
			return nil, errors.New("editorial: event history disagrees with checkpoint")
		}
	}
	return out, nil
}

// SetClock sets the clock used only for Cursor.UpdatedAt. It never changes the
// reducer or witness; witnesses take an explicit clock in WitnessOptions.
func (p *Projection) SetClock(now func() time.Time) {
	if p != nil && now != nil {
		p.now = now
	}
}

func (p *Projection) Cursor(ctx context.Context) (Cursor, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if p.batchTx != nil {
		return readCursorTx(ctx, p.batchTx)
	}
	var c Cursor
	var updated string
	err := p.db.QueryRowContext(ctx, `SELECT epoch, head_sequence, head_digest, event_count, batch_count, digest, updated_at FROM editorial_cursor WHERE id=1`).Scan(
		&c.Epoch, &c.HeadSequence, &c.HeadDigest, &c.EventCount, &c.BatchCount, &c.Digest, &updated)
	if err != nil {
		return Cursor{}, err
	}
	c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return c, nil
}

func readCursorTx(ctx context.Context, tx *sql.Tx) (Cursor, error) {
	var c Cursor
	var updated string
	err := tx.QueryRowContext(ctx, `SELECT epoch, head_sequence, head_digest, event_count, batch_count, digest, updated_at FROM editorial_cursor WHERE id=1`).Scan(
		&c.Epoch, &c.HeadSequence, &c.HeadDigest, &c.EventCount, &c.BatchCount, &c.Digest, &updated)
	if err != nil {
		return Cursor{}, err
	}
	c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return c, nil
}

// failureHook is a test seam inside Apply's transaction.
var failureHook func() error

// Apply ingests a batch into the current epoch with no cursor guard. It is the
// convenience form; stream writers use ApplyWithExpectation.
func (p *Projection) Apply(ctx context.Context, events []Event) (Cursor, error) {
	return p.ApplyWithExpectation(ctx, "", nil, events)
}

// ApplyWithExpectation ingests production projection events atomically with
// their affected publication states and cursor. epoch, when non-empty, is
// bound on the first apply and must match thereafter (ErrEpochMismatch). When
// expected is non-nil, the live cursor must match it before any event is
// applied (ErrStaleCursor or ErrEpochMismatch), so a resumed worker with an old
// cursor cannot double-apply or skip. Duplicate delivery with identical
// content is a no-op; a conflicting duplicate is refused and rolls back
// everything.
//
// Inside BeginBatch/CommitBatch, applies participate in the caller's one open
// SQLite transaction; a crash before CommitBatch rolls the whole batch back.
func (p *Projection) ApplyWithExpectation(ctx context.Context, epoch string, expected *CursorExpectation, events []Event) (Cursor, error) {
	if p == nil || p.db == nil {
		return Cursor{}, errors.New("editorial: nil projection")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Cursor{}, err
	}
	for i := range events {
		if err := events[i].Validate(); err != nil {
			return Cursor{}, fmt.Errorf("event %d: %w", i, err)
		}
	}
	if p.batchTx != nil {
		cur, err := p.applyEventsTx(ctx, p.batchTx, p.batchCur, epoch, expected, events)
		if err != nil {
			return Cursor{}, err
		}
		p.batchCur = cur
		return cur, nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return Cursor{}, err
	}
	defer tx.Rollback()
	cur, err := readCursorTx(ctx, tx)
	if err != nil {
		return Cursor{}, err
	}
	cur, err = p.applyEventsTx(ctx, tx, cur, epoch, expected, events)
	if err != nil {
		return Cursor{}, err
	}
	if err := tx.Commit(); err != nil {
		return Cursor{}, err
	}
	return cur, nil
}

// BeginBatch opens one SQLite write transaction for a whole newsroom batch so
// its projection events, affected publications and cursor commit together (or
// roll back together on crash). It refuses a stale cursor or wrong epoch.
func (p *Projection) BeginBatch(ctx context.Context, epoch string, expected *CursorExpectation) error {
	if p == nil || p.db == nil {
		return errors.New("editorial: nil projection")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if p.batchTx != nil {
		return errors.New("editorial: batch transaction already open")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	cur, err := readCursorTx(ctx, tx)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	epoch = strings.TrimSpace(epoch)
	if expected != nil {
		if err := checkExpectation(cur, epoch, expected); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if epoch != "" {
		if cur.Epoch == "" && cur.EventCount == 0 {
			cur.Epoch = epoch
		} else if cur.Epoch != epoch {
			_ = tx.Rollback()
			return fmt.Errorf("%w: cursor epoch %q, this batch epoch %q", ErrEpochMismatch, cur.Epoch, epoch)
		}
	}
	p.batchTx = tx
	p.batchCur = cur
	return nil
}

// CommitBatch commits the open batch transaction.
func (p *Projection) CommitBatch(ctx context.Context) error {
	if p == nil || p.batchTx == nil {
		return errors.New("editorial: no open batch transaction")
	}
	tx := p.batchTx
	p.batchTx = nil
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

// RollbackBatch rolls back the open batch transaction, discarding every
// uncommitted projection event and cursor change.
func (p *Projection) RollbackBatch() error {
	if p == nil || p.batchTx == nil {
		return nil
	}
	tx := p.batchTx
	p.batchTx = nil
	return tx.Rollback()
}

func (p *Projection) applyEventsTx(ctx context.Context, tx *sql.Tx, cur Cursor, epoch string, expected *CursorExpectation, events []Event) (Cursor, error) {
	epoch = strings.TrimSpace(epoch)
	if expected != nil {
		if err := checkExpectation(cur, epoch, expected); err != nil {
			return Cursor{}, err
		}
	}
	if epoch != "" {
		if cur.Epoch == "" && cur.EventCount == 0 {
			cur.Epoch = epoch
		} else if cur.Epoch != epoch {
			return Cursor{}, fmt.Errorf("%w: cursor epoch %q, this batch epoch %q", ErrEpochMismatch, cur.Epoch, epoch)
		}
	}
	inserted := make(map[string]bool)
	scope := newApplyScope()
	for i := range events {
		ev := events[i]
		hash, err := ev.canonicalHash()
		if err != nil {
			return Cursor{}, err
		}
		var existingHash string
		err = tx.QueryRowContext(ctx, `SELECT event_hash FROM editorial_events WHERE event_id=?`, ev.EventID).Scan(&existingHash)
		if err == nil {
			if existingHash != hash {
				return Cursor{}, fmt.Errorf("%w: %s", ErrDuplicate, ev.EventID)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Cursor{}, err
		}
		raw, err := json.Marshal(ev)
		if err != nil {
			return Cursor{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO editorial_events(event_id, sequence, event_hash, event_json) VALUES (?,?,?,?)`,
			ev.EventID, ev.Sequence, hash, string(raw)); err != nil {
			return Cursor{}, err
		}
		if err := applyEventObjectsTx(ctx, tx, ev, scope); err != nil {
			return Cursor{}, fmt.Errorf("event %s: %w", ev.EventID, err)
		}
		inserted[ev.EventID] = true
	}
	if len(inserted) > 0 {
		if scope.all {
			ids, err := allPublicationIDsTx(ctx, tx)
			if err != nil {
				return Cursor{}, err
			}
			for _, id := range ids {
				scope.addPub(id)
			}
		}
		if err := resolveAffectedPublicationsTx(ctx, tx, scope); err != nil {
			return Cursor{}, err
		}
		names := make([]string, 0, len(scope.pubs))
		for id := range scope.pubs {
			if strings.TrimSpace(id) != "" {
				names = append(names, id)
			}
		}
		sort.Strings(names)
		for _, pubID := range names {
			if failureHook != nil {
				if err := failureHook(); err != nil {
					return Cursor{}, err
				}
			}
			if err := materializeAndStorePublicationTx(ctx, tx, pubID); err != nil {
				return Cursor{}, fmt.Errorf("publication %s: %w", pubID, err)
			}
		}
		nextCur, err := refreshCursorTx(ctx, tx, cur, inserted)
		if err != nil {
			return Cursor{}, err
		}
		cur = nextCur
		cur.BatchCount++
		cur.UpdatedAt = p.now().UTC()
		if _, err := tx.ExecContext(ctx, `UPDATE editorial_cursor SET epoch=?, head_sequence=?, head_digest=?, event_count=?, batch_count=?, digest=?, updated_at=? WHERE id=1`,
			cur.Epoch, cur.HeadSequence, cur.HeadDigest, cur.EventCount, cur.BatchCount, cur.Digest, cur.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
			return Cursor{}, err
		}
	} else if epoch != "" && cur.Epoch != epoch {
		// Unreachable: epoch mismatch was refused above; keep the invariant
		// explicit for empty duplicate batches.
		return Cursor{}, fmt.Errorf("%w: cursor epoch %q, this batch epoch %q", ErrEpochMismatch, cur.Epoch, epoch)
	}
	return cur, nil
}

func checkExpectation(cur Cursor, epoch string, expected *CursorExpectation) error {
	if expected.Epoch != "" && cur.Epoch != "" && expected.Epoch != cur.Epoch {
		return fmt.Errorf("%w: expected epoch %q, cursor epoch %q", ErrEpochMismatch, expected.Epoch, cur.Epoch)
	}
	if epoch != "" && cur.Epoch != "" && epoch != cur.Epoch {
		return fmt.Errorf("%w: batch epoch %q, cursor epoch %q", ErrEpochMismatch, epoch, cur.Epoch)
	}
	if expected.Epoch != "" && cur.Epoch == "" && (expected.HeadSequence > 0 || expected.HeadDigest != "" || expected.Digest != "") {
		return fmt.Errorf("%w: expected epoch %q but the projection has no epoch", ErrStaleCursor, expected.Epoch)
	}
	if expected.HeadSequence != 0 && expected.HeadSequence != cur.HeadSequence {
		return fmt.Errorf("%w: expected head %d, cursor head %d", ErrStaleCursor, expected.HeadSequence, cur.HeadSequence)
	}
	if expected.HeadDigest != "" && expected.HeadDigest != cur.HeadDigest {
		return fmt.Errorf("%w: expected head digest %s, cursor %s", ErrStaleCursor, expected.HeadDigest, cur.HeadDigest)
	}
	if expected.Digest != "" && expected.Digest != cur.Digest {
		return fmt.Errorf("%w: expected cursor digest %s, cursor %s", ErrStaleCursor, expected.Digest, cur.Digest)
	}
	return nil
}

func refreshCursorTx(ctx context.Context, tx *sql.Tx, cur Cursor, inserted map[string]bool) (Cursor, error) {
	var head uint64
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0), COUNT(*) FROM editorial_events`).Scan(&head, &count); err != nil {
		return Cursor{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT event_id, sequence, event_hash FROM editorial_events ORDER BY sequence ASC, event_id ASC`)
	if err != nil {
		return Cursor{}, err
	}
	// Reuse the ordered scan to verify the exact pre-insert log. Filtering
	// by inserted IDs also handles backdated events and duplicate deliveries.
	prior := sha256.New()
	var priorHead uint64
	h := sha256.New()
	for rows.Next() {
		var id, hash string
		var seq uint64
		if err := rows.Scan(&id, &seq, &hash); err != nil {
			rows.Close()
			return Cursor{}, err
		}
		if inserted != nil && !inserted[id] {
			fmt.Fprintf(prior, "%d\x00%s\x00%s\n", seq, id, hash)
			priorHead = seq
		}
		fmt.Fprintf(h, "%d\x00%s\x00%s\n", seq, id, hash)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Cursor{}, err
	}
	rows.Close()
	if inserted != nil && (count-len(inserted) != cur.EventCount || priorHead != cur.HeadSequence ||
		(cur.EventCount != 0 || cur.HeadDigest != "") && hex.EncodeToString(prior.Sum(nil)) != cur.HeadDigest) {
		return Cursor{}, fmt.Errorf("%w: prior event log disagrees with cursor", ErrStaleCursor)
	}
	headDigest := hex.EncodeToString(h.Sum(nil))
	stateRows, err := tx.QueryContext(ctx, `SELECT publication_id, state_hash FROM editorial_publications ORDER BY publication_id ASC`)
	if err != nil {
		return Cursor{}, err
	}
	sh := sha256.New()
	fmt.Fprintf(sh, "head:%d:%s\n", head, headDigest)
	for stateRows.Next() {
		var id, hash string
		if err := stateRows.Scan(&id, &hash); err != nil {
			stateRows.Close()
			return Cursor{}, err
		}
		fmt.Fprintf(sh, "%s:%s\n", id, hash)
	}
	if err := stateRows.Err(); err != nil {
		stateRows.Close()
		return Cursor{}, err
	}
	stateRows.Close()
	cur.HeadSequence = head
	cur.HeadDigest = headDigest
	cur.EventCount = count
	cur.Digest = hex.EncodeToString(sh.Sum(nil))
	return cur, nil
}

// FullWitness computes the same witness purely from the event list by
// rebuilding a fresh in-memory projection from the canonical event prefix up
// to opts.Head, without reading any incremental state. It is the full
// reconstruction oracle for parity tests and lost-index comparisons.
func FullWitness(events []Event, opts WitnessOptions) (Witness, error) {
	if opts.Head == 0 || opts.Clock.IsZero() {
		return Witness{}, fmt.Errorf("%w: head and explicit clock required", ErrInvalidEvent)
	}
	seen := map[string]string{}
	maxSequence := uint64(0)
	var filtered []Event
	for i, ev := range events {
		if err := ev.Validate(); err != nil {
			return Witness{}, fmt.Errorf("event %d: %w", i, err)
		}
		hash, err := ev.canonicalHash()
		if err != nil {
			return Witness{}, err
		}
		if prev, ok := seen[ev.EventID]; ok {
			if prev != hash {
				return Witness{}, fmt.Errorf("%w: %s", ErrDuplicate, ev.EventID)
			}
			continue
		}
		seen[ev.EventID] = hash
		if ev.Sequence > opts.Head {
			continue
		}
		if ev.Sequence > maxSequence {
			maxSequence = ev.Sequence
		}
		filtered = append(filtered, ev)
	}
	if maxSequence < opts.Head {
		return Witness{}, fmt.Errorf("%w: no event at requested head %d (max %d)", ErrFutureHead, opts.Head, maxSequence)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Sequence != filtered[j].Sequence {
			return filtered[i].Sequence < filtered[j].Sequence
		}
		return filtered[i].EventID < filtered[j].EventID
	})
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return Witness{}, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := initSchema(context.Background(), db); err != nil {
		return Witness{}, err
	}
	mem := &Projection{db: db, path: ":memory:", now: func() time.Time { return opts.Clock.UTC() }}
	if _, err := mem.ApplyWithExpectation(context.Background(), opts.Epoch, nil, filtered); err != nil {
		return Witness{}, err
	}
	return mem.Witness(context.Background(), opts)
}

// Rebuild constructs a fresh incremental projection at path from the full
// event log and returns it. The target must not already exist (no silent
// overwrite). It applies canonical events in order so a lost read model is
// rebuildable from the log and produces the same witness.
func Rebuild(ctx context.Context, path string, events []Event) (*Projection, error) {
	return RebuildWithEpoch(ctx, path, "", events)
}

func RebuildWithEpoch(ctx context.Context, path, epoch string, events []Event) (*Projection, error) {
	path = strings.TrimSpace(path)
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("editorial: rebuild refuses existing projection %s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for i := range events {
		if err := events[i].Validate(); err != nil {
			return nil, fmt.Errorf("event %d: %w", i, err)
		}
	}
	sorted := append([]Event(nil), events...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Sequence != sorted[j].Sequence {
			return sorted[i].Sequence < sorted[j].Sequence
		}
		return sorted[i].EventID < sorted[j].EventID
	})
	p, err := Open(path)
	if err != nil {
		return nil, err
	}
	if len(sorted) == 0 {
		return p, nil
	}
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, sorted); err != nil {
		_ = p.Close()
		_ = os.Remove(path)
		_ = os.Remove(path + "-wal")
		_ = os.Remove(path + "-shm")
		return nil, err
	}
	return p, nil
}

// MigrateRebuildDerived rebuilds the derived object/edge/publication tables
// inside an existing projection from its durable event log in one transaction,
// leaving the event log and epoch intact. It is the migration function used on
// an isolated copy to prove pre/post witness parity and exact-byte rollback.
func MigrateRebuildDerived(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA busy_timeout=5000`); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := readCursorTx(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM editorial_publications`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM editorial_edges`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM editorial_objects`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM editorial_wm_refs`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM editorial_event_docs`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT event_id, event_json FROM editorial_events ORDER BY sequence ASC, event_id ASC`)
	if err != nil {
		return err
	}
	var events []Event
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		var ev Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			rows.Close()
			return fmt.Errorf("editorial migration: decode event %s: %w", id, err)
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, ev := range events {
		scope := newApplyScope()
		if err := applyEventObjectsTx(ctx, tx, ev, scope); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO editorial_cursor(id, epoch, head_sequence, head_digest, event_count, batch_count, digest, updated_at) VALUES (1, '', 0, '', 0, 0, '', ?)`, time.Time{}.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	// Recompute every known publication without applying the failure hook.
	ids, err := allPublicationIDsTx(ctx, tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := materializeAndStorePublicationTx(ctx, tx, id); err != nil {
			return err
		}
	}
	cur, err = refreshCursorTx(ctx, tx, cur, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE editorial_cursor SET head_sequence=?, head_digest=?, event_count=?, digest=? WHERE id=1`,
		cur.HeadSequence, cur.HeadDigest, cur.EventCount, cur.Digest); err != nil {
		return err
	}
	return tx.Commit()
}

func allPublicationIDsTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT publication_id FROM editorial_objects
		WHERE publication_id<>'' AND object_kind IN ('choir.publication','choir.publication_version','choir.artifact_manifest')
		UNION
		SELECT DISTINCT publication_id FROM editorial_publications
		ORDER BY publication_id`)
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

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
