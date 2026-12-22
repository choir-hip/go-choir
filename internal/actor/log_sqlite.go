package actor

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// SQLiteLog is the durable update log over a SQLite database. It can share
// the runtime's database or use its own file; the schema is self-contained.
// Reads go through readDB when set (the WAL read pool), so read-only polls do
// not queue behind the single-connection write pool; every write stays on db.
type SQLiteLog struct {
	db     *sql.DB
	readDB *sql.DB
	// pruneAfterRowID is where the next PruneProcessedContent call looks from.
	// Zero starts over.
	pruneAfterRowID atomic.Int64
}

// SetReadDB routes read-only queries to db, a WAL read pool over the same
// database file as the write handle. Nil keeps reads on the write handle.
// Call it before serving concurrent traffic.
func (l *SQLiteLog) SetReadDB(db *sql.DB) {
	l.readDB = db
}

// reader is the handle for read-only queries: the read pool when set, else
// the write handle.
func (l *SQLiteLog) reader() *sql.DB {
	if l.readDB != nil {
		return l.readDB
	}
	return l.db
}

// NewSQLiteLog initializes the schema and returns a log over db.
func NewSQLiteLog(db *sql.DB) (*SQLiteLog, error) {
	const schema = `
CREATE TABLE IF NOT EXISTS actor_updates (
  update_id     TEXT PRIMARY KEY,
  to_agent_id   TEXT NOT NULL,
  from_agent_id TEXT NOT NULL DEFAULT '',
  kind          TEXT NOT NULL DEFAULT '',
  content       TEXT NOT NULL DEFAULT '',
  trajectory_id TEXT NOT NULL DEFAULT '',
  created_at    TIMESTAMP NOT NULL,
  processed_at  TIMESTAMP,
  not_before    TIMESTAMP,
  epoch         INTEGER NOT NULL DEFAULT 0,
  defer_count   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_actor_updates_backlog
  ON actor_updates(to_agent_id, created_at) WHERE processed_at IS NULL;
CREATE TABLE IF NOT EXISTS actor_snapshots (
  agent_id   TEXT PRIMARY KEY,
  memory     BLOB,
  updated_at TIMESTAMP NOT NULL
);
CREATE TABLE IF NOT EXISTS actor_heads (
  agent_id TEXT PRIMARY KEY,
  epoch    INTEGER NOT NULL DEFAULT 0,
  head     TEXT NOT NULL DEFAULT ''
);`
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("actor log schema: %w", err)
	}
	// Migrate pre-kernel rows: add not_before/epoch columns if absent.
	for _, col := range []string{
		`ALTER TABLE actor_updates ADD COLUMN not_before TIMESTAMP`,
		`ALTER TABLE actor_updates ADD COLUMN epoch INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE actor_updates ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE actor_updates ADD COLUMN defer_count INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := db.Exec(col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return nil, fmt.Errorf("actor log migrate %q: %w", col, err)
		}
	}
	// The not_before-dependent index can only be created after the column
	// exists (a pre-kernel actor_updates table lacks it until the ALTER above
	// runs - creating this index in the DDL block aborts boot on such rows).
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_actor_updates_due
  ON actor_updates(not_before) WHERE processed_at IS NULL AND not_before IS NOT NULL`); err != nil {
		return nil, fmt.Errorf("actor log due index: %w", err)
	}
	return &SQLiteLog{db: db}, nil
}

func (l *SQLiteLog) Append(ctx context.Context, u Update) (bool, error) {
	var nb interface{}
	if !u.NotBefore.IsZero() {
		nb = u.NotBefore.UTC()
	}
	res, err := l.db.ExecContext(ctx, `
INSERT INTO actor_updates (update_id, to_agent_id, from_agent_id, kind, content, trajectory_id, created_at, not_before)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(update_id) DO NOTHING`,
		u.UpdateID, u.ToAgentID, u.FromAgentID, u.Kind, u.Content, u.TrajectoryID, u.CreatedAt.UTC(), nb)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (l *SQLiteLog) Unprocessed(ctx context.Context, agentID string) ([]Update, error) {
	rows, err := l.reader().QueryContext(ctx, `
SELECT update_id, to_agent_id, from_agent_id, kind, content, trajectory_id, created_at, not_before
FROM actor_updates
WHERE to_agent_id = ? AND processed_at IS NULL
ORDER BY created_at, update_id`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Update
	for rows.Next() {
		var u Update
		var nb sql.NullTime
		if err := rows.Scan(&u.UpdateID, &u.ToAgentID, &u.FromAgentID, &u.Kind, &u.Content, &u.TrajectoryID, &u.CreatedAt, &nb); err != nil {
			return nil, err
		}
		if nb.Valid {
			u.NotBefore = nb.Time
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (l *SQLiteLog) MarkProcessed(ctx context.Context, agentID, updateID string) error {
	_, err := l.db.ExecContext(ctx, `
UPDATE actor_updates SET processed_at = ?
WHERE update_id = ? AND to_agent_id = ? AND processed_at IS NULL`,
		time.Now().UTC(), updateID, agentID)
	return err
}

// RecordAttempt durably increments the dispatch-attempt counter for an
// unprocessed update and returns the new count. Retry accounting is itself
// durable state, so poison detection survives a dispatcher restart
// (ontology: dispatch_attempted/delivery_failed are tape events).
func (l *SQLiteLog) RecordAttempt(ctx context.Context, agentID, updateID string) (int, error) {
	res, err := l.db.ExecContext(ctx, `
UPDATE actor_updates SET attempts = attempts + 1
WHERE update_id = ? AND to_agent_id = ? AND processed_at IS NULL`, updateID, agentID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, nil // already processed or absent
	}
	var attempts int
	if err := l.db.QueryRowContext(ctx, `SELECT attempts FROM actor_updates WHERE update_id = ?`, updateID).Scan(&attempts); err != nil {
		return 0, err
	}
	return attempts, nil
}

// DeferUpdate re-arms an unprocessed update to fire again after notBefore,
// rolls back the just-recorded delivery attempt, and bumps a separate
// defer_count. A handler deferral (ErrDeferUnprocessed) is a wait for an
// out-of-band wake, not a delivery failure — it backs off without consuming
// the poison (attempt) budget. But an unbounded deferral is the dispatcher
// live-lock: defer_count bounds it. Returns the post-increment defer_count;
// the dispatcher poisons when it exceeds MaxDeferrals.
func (l *SQLiteLog) DeferUpdate(ctx context.Context, agentID, updateID string, notBeforeFor func(deferCount int) time.Time) (int, error) {
	// Atomically roll back the attempt and bump defer_count, then read the
	// post-increment counter so the backoff scales on it (not on the
	// rolled-back delivery attempt, which never grows across deferrals).
	_, err := l.db.ExecContext(ctx, `
UPDATE actor_updates SET attempts = MAX(attempts - 1, 0), defer_count = defer_count + 1
WHERE update_id = ? AND to_agent_id = ? AND processed_at IS NULL`,
		updateID, agentID)
	if err != nil {
		return 0, err
	}
	var n int
	if err := l.db.QueryRowContext(ctx, `SELECT defer_count FROM actor_updates WHERE update_id = ?`, updateID).Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil // already processed or absent
	}
	notBefore := notBeforeFor(n)
	if _, err := l.db.ExecContext(ctx, `UPDATE actor_updates SET not_before = ? WHERE update_id = ? AND to_agent_id = ?`, notBefore.UTC(), updateID, agentID); err != nil {
		return 0, err
	}
	return n, nil
}

// ErrEpochConflict is returned by Commit when the actor's durable epoch has
// advanced past the epoch the activation started from — a stale or preempted
// activation may not commit.
var ErrEpochConflict = fmt.Errorf("actor: epoch conflict on fenced commit")

// Commit is the fenced atomic commit (ontology Move 1): an activation's
// emitted events and its new state head land in ONE transaction, conditional
// on the actor's epoch still being expectEpoch. The conditional head-append
// is the lease/epoch relocated into the commit — a killed or stale
// activation's commit fails its epoch check, so preemption is safe.
//
// emitted are the updates this activation produced (appended idempotently).
// incorporated are the update IDs this activation folded into its state head
// (marked processed). memory is the actor's folded snapshot. All three land
// atomically with the epoch bump — the snapshot is inside the transaction,
// so a crash cannot mark an event delivered while dropping its memory.
func (l *SQLiteLog) Commit(ctx context.Context, agentID string, expectEpoch int64, emitted []Update, incorporated []string, memory []byte) (newEpoch int64, err error) {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// Fence: read-and-check the actor's epoch inside the transaction.
	var cur int64
	var head string
	row := tx.QueryRowContext(ctx, `SELECT epoch, head FROM actor_heads WHERE agent_id = ?`, agentID)
	switch scanErr := row.Scan(&cur, &head); {
	case scanErr == sql.ErrNoRows:
		cur = 0
	case scanErr != nil:
		return 0, scanErr
	}
	if cur != expectEpoch {
		return 0, ErrEpochConflict
	}
	newEpoch = cur + 1

	// Append emitted events (idempotent on update_id).
	for _, u := range emitted {
		var nb interface{}
		if !u.NotBefore.IsZero() {
			nb = u.NotBefore.UTC()
		}
		if _, err = tx.ExecContext(ctx, `
INSERT INTO actor_updates (update_id, to_agent_id, from_agent_id, kind, content, trajectory_id, created_at, not_before, epoch)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(update_id) DO NOTHING`,
			u.UpdateID, u.ToAgentID, u.FromAgentID, u.Kind, u.Content, u.TrajectoryID, u.CreatedAt.UTC(), nb, newEpoch); err != nil {
			return 0, err
		}
	}

	// Mark incorporated events processed (the state head advance).
	now := time.Now().UTC()
	for _, id := range incorporated {
		if _, err = tx.ExecContext(ctx, `
UPDATE actor_updates SET processed_at = ? WHERE update_id = ? AND to_agent_id = ? AND processed_at IS NULL`,
			now, id, agentID); err != nil {
			return 0, err
		}
	}

	// Advance the actor head: new epoch + latest incorporated id as head.
	newHead := head
	if len(incorporated) > 0 {
		newHead = incorporated[len(incorporated)-1]
	}
	if _, err = tx.ExecContext(ctx, `
INSERT INTO actor_heads (agent_id, epoch, head) VALUES (?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET epoch = excluded.epoch, head = excluded.head`,
		agentID, newEpoch, newHead); err != nil {
		return 0, err
	}

	// Persist the folded memory snapshot inside the same transaction — the
	// state head and the memory it points at commit atomically.
	if _, err = tx.ExecContext(ctx, `
INSERT INTO actor_snapshots (agent_id, memory, updated_at) VALUES (?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET memory = excluded.memory, updated_at = excluded.updated_at`,
		agentID, memory, now); err != nil {
		return 0, err
	}

	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return newEpoch, nil
}

// Epoch returns the actor's current durable epoch (0 if unseen).
func (l *SQLiteLog) Epoch(ctx context.Context, agentID string) (int64, error) {
	var epoch int64
	err := l.reader().QueryRowContext(ctx, `SELECT epoch FROM actor_heads WHERE agent_id = ?`, agentID).Scan(&epoch)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return epoch, nil
}

// PendingAgents returns the dispatcher's tape-derived pending projection:
// agents with at least one unprocessed update that is due (not_before absent
// or elapsed). This is the ONLY scan the kernel permits — the dispatcher's
// internal projection, never an independent trigger.
//
// Agents come oldest due first: an update is due since its not_before when
// it has one (a schedule or a deferral) and since it was created otherwise.
// The dispatcher fills free slots in this order, so the agent that has waited
// longest gets the next slot. Unordered, the rows came back in agent-id
// order and an id that sorts late waited until nothing earlier was due
// (docs/problems/research-more-slow-and-hidden-2026-10-21.md, E6).
// Timestamps are stored as UTC time.Time strings, which sort as times.
func (l *SQLiteLog) PendingAgents(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := l.reader().QueryContext(ctx, `
SELECT to_agent_id FROM actor_updates
WHERE processed_at IS NULL AND (not_before IS NULL OR not_before <= ?)
GROUP BY to_agent_id
ORDER BY MIN(COALESCE(not_before, created_at)), to_agent_id`, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// NextDue returns the earliest not_before among unprocessed scheduled events,
// for the dispatcher's due-index self-wake. Returns false when none is due
// in the future.
func (l *SQLiteLog) NextDue(ctx context.Context, now time.Time) (time.Time, bool, error) {
	var raw sql.NullString
	err := l.reader().QueryRowContext(ctx, `
SELECT MIN(not_before) FROM actor_updates
WHERE processed_at IS NULL AND not_before IS NOT NULL AND not_before > ?`, now.UTC()).Scan(&raw)
	if err != nil {
		return time.Time{}, false, err
	}
	if !raw.Valid || raw.String == "" {
		return time.Time{}, false, nil
	}
	// not_before is stored via time.Time.String() ("2006-01-02 15:04:05.999
	// -0700 MST"); MIN() returns the literal string. Parse that layout, then
	// RFC3339 as a fallback.
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05.999999999Z07:00",
		time.RFC3339Nano,
	} {
		if t, perr := time.Parse(layout, raw.String); perr == nil {
			return t, true, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("parse not_before %q", raw.String)
}

// UpdateStatus reports whether an exact actor occurrence exists and whether it
// has been processed. It is used only to derive deterministic recovery
// occurrences; it does not mutate or reopen durable history.
func (l *SQLiteLog) UpdateStatus(ctx context.Context, agentID, updateID string) (exists, processed bool, err error) {
	var processedAt sql.NullTime
	err = l.reader().QueryRowContext(ctx, `SELECT processed_at FROM actor_updates WHERE update_id = ? AND to_agent_id = ?`, updateID, agentID).Scan(&processedAt)
	if err == sql.ErrNoRows {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, processedAt.Valid, nil
}

// redriveFamilySQL reads the identity and its salted generations by two
// primary-key seeks. One OR/LIKE predicate cannot use the key, and walked
// every processed row.
const redriveFamilySQL = `
SELECT processed_at IS NULL FROM actor_updates WHERE update_id = ? AND to_agent_id = ?
UNION ALL
SELECT processed_at IS NULL FROM actor_updates WHERE update_id >= ? AND update_id < ? AND to_agent_id = ?`

// RedriveFamilyStatus reports the delivery state of a deterministic update
// identity and every salted redrive generation minted for it. The adapter
// uses it when re-sending a logical occurrence whose earlier delivery was
// already consumed: the update_id is content-derived, so a plain resend of a
// processed row is a durable no-op and the obligation stays stranded forever.
// Returns total family size and whether any member is still unprocessed.
func (l *SQLiteLog) RedriveFamilyStatus(ctx context.Context, agentID, updateID string) (size int, pending bool, err error) {
	// Every salted generation sorts in [updateID#redrive-, updateID#redrive.):
	// '.' is the byte after '-'.
	rows, err := l.reader().QueryContext(ctx, redriveFamilySQL,
		updateID, agentID, updateID+"#redrive-", updateID+"#redrive.", agentID)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var unprocessed bool
		if err := rows.Scan(&unprocessed); err != nil {
			return 0, false, err
		}
		size++
		if unprocessed {
			pending = true
		}
	}
	return size, pending, rows.Err()
}

// MailboxIdentities lists every durable actor identity, including identities
// retained only by processed history or a compacted snapshot.
func (l *SQLiteLog) MailboxIdentities(ctx context.Context) ([]string, error) {
	rows, err := l.reader().QueryContext(ctx, `
SELECT mailbox_id FROM (
	SELECT to_agent_id AS mailbox_id FROM actor_updates
	UNION
	SELECT agent_id AS mailbox_id FROM actor_snapshots
) ORDER BY mailbox_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var mailboxID string
		if err := rows.Scan(&mailboxID); err != nil {
			return nil, err
		}
		out = append(out, mailboxID)
	}
	return out, rows.Err()
}

func (l *SQLiteLog) SaveSnapshot(ctx context.Context, agentID string, memory []byte) error {
	_, err := l.db.ExecContext(ctx, `
INSERT INTO actor_snapshots (agent_id, memory, updated_at) VALUES (?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET memory = excluded.memory, updated_at = excluded.updated_at`,
		agentID, memory, time.Now().UTC())
	return err
}

func (l *SQLiteLog) LoadSnapshot(ctx context.Context, agentID string) ([]byte, error) {
	var memory []byte
	err := l.reader().QueryRowContext(ctx, `
SELECT memory FROM actor_snapshots WHERE agent_id = ?`, agentID).Scan(&memory)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return memory, err
}

// MailboxRebind names one legacy-to-scoped identity migration.
type MailboxRebind struct {
	LegacyID string
	ScopedID string
}

// RebindMailbox atomically moves one actor identity.
func (l *SQLiteLog) RebindMailbox(ctx context.Context, legacyID, scopedID string) (bool, error) {
	return l.RebindMailboxes(ctx, []MailboxRebind{{LegacyID: legacyID, ScopedID: scopedID}})
}

// RebindMailboxes atomically converges a complete set of legacy actor update
// histories and snapshots onto scoped identities. Mixed source/destination
// state is merged so interrupted or cross-generation migrations can restart.
func (l *SQLiteLog) RebindMailboxes(ctx context.Context, plan []MailboxRebind) (bool, error) {
	legacyIDs := make(map[string]struct{}, len(plan))
	scopedIDs := make(map[string]struct{}, len(plan))
	for _, rebind := range plan {
		if rebind.LegacyID == "" || rebind.ScopedID == "" || rebind.LegacyID == rebind.ScopedID {
			return false, fmt.Errorf("actor log rebind requires distinct non-empty mailbox identities")
		}
		if _, duplicate := legacyIDs[rebind.LegacyID]; duplicate {
			return false, fmt.Errorf("actor log rebind duplicates legacy identity %q", rebind.LegacyID)
		}
		if _, duplicate := scopedIDs[rebind.ScopedID]; duplicate {
			return false, fmt.Errorf("actor log rebind duplicates scoped identity %q", rebind.ScopedID)
		}
		legacyIDs[rebind.LegacyID] = struct{}{}
		scopedIDs[rebind.ScopedID] = struct{}{}
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("actor log rebind begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	active := make([]MailboxRebind, 0, len(plan))
	for _, rebind := range plan {
		var legacyUpdateCount, legacySnapshotCount int
		if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM actor_updates WHERE to_agent_id = ?),
			(SELECT COUNT(*) FROM actor_snapshots WHERE agent_id = ?)`,
			rebind.LegacyID, rebind.LegacyID,
		).Scan(&legacyUpdateCount, &legacySnapshotCount); err != nil {
			return false, fmt.Errorf("actor log inspect mailbox identities: %w", err)
		}
		if legacyUpdateCount == 0 && legacySnapshotCount == 0 {
			continue
		}
		active = append(active, rebind)
	}

	var changed bool
	for _, rebind := range active {
		updateResult, err := tx.ExecContext(ctx, `UPDATE actor_updates SET to_agent_id = ? WHERE to_agent_id = ?`, rebind.ScopedID, rebind.LegacyID)
		if err != nil {
			return false, fmt.Errorf("actor log rebind updates: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO actor_snapshots (agent_id, memory, updated_at)
			SELECT ?, memory, updated_at FROM actor_snapshots WHERE agent_id = ?
			ON CONFLICT(agent_id) DO UPDATE SET
				memory = excluded.memory,
				updated_at = excluded.updated_at
			WHERE excluded.updated_at > actor_snapshots.updated_at`,
			rebind.ScopedID, rebind.LegacyID,
		); err != nil {
			return false, fmt.Errorf("actor log merge snapshot: %w", err)
		}
		snapshotResult, err := tx.ExecContext(ctx, `DELETE FROM actor_snapshots WHERE agent_id = ?`, rebind.LegacyID)
		if err != nil {
			return false, fmt.Errorf("actor log remove legacy snapshot: %w", err)
		}
		updateCount, err := updateResult.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("actor log rebind update count: %w", err)
		}
		snapshotCount, err := snapshotResult.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("actor log rebind snapshot count: %w", err)
		}
		changed = changed || updateCount > 0 || snapshotCount > 0
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("actor log rebind commit: %w", err)
	}
	return changed, nil
}

// PruneMailboxes atomically removes orphaned legacy mailbox identities that
// have no surviving agent or run witness. It must only be called for mailboxes
// the store cannot resolve to an owner; ambiguity and other resolution errors
// fail closed before this method runs.
func (l *SQLiteLog) PruneMailboxes(ctx context.Context, mailboxIDs []string) (bool, error) {
	if len(mailboxIDs) == 0 {
		return false, nil
	}
	seen := make(map[string]struct{}, len(mailboxIDs))
	for _, id := range mailboxIDs {
		if id == "" {
			return false, fmt.Errorf("actor log prune requires non-empty mailbox identity")
		}
		if _, duplicate := seen[id]; duplicate {
			return false, fmt.Errorf("actor log prune duplicates identity %q", id)
		}
		seen[id] = struct{}{}
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("actor log prune begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	changed := false
	for _, id := range mailboxIDs {
		updateResult, err := tx.ExecContext(ctx, `DELETE FROM actor_updates WHERE to_agent_id = ?`, id)
		if err != nil {
			return false, fmt.Errorf("actor log prune updates: %w", err)
		}
		snapshotResult, err := tx.ExecContext(ctx, `DELETE FROM actor_snapshots WHERE agent_id = ?`, id)
		if err != nil {
			return false, fmt.Errorf("actor log prune snapshot: %w", err)
		}
		updateCount, err := updateResult.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("actor log prune update count: %w", err)
		}
		snapshotCount, err := snapshotResult.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("actor log prune snapshot count: %w", err)
		}
		changed = changed || updateCount > 0 || snapshotCount > 0
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("actor log prune commit: %w", err)
	}
	return changed, nil
}

// PruneProcessedContent blanks the content of at most batchLimit updates
// processed before olderThan and returns how many it blanked. No row is ever
// deleted: update_id is the replay-dedup key and RedriveFamilyStatus counts a
// family's rows. Nothing reads a processed update's content (Unprocessed is
// the one reader of content, and it takes processed_at IS NULL rows only).
//
// This log is a local file and is not on the tape, so blanked content cannot
// be recovered from it; the tape still holds the original records.
//
// The search runs on the read pool, so it does not hold the one writer; the
// write names rows by rowid. Successive calls walk up the table and start
// over after a call that finds fewer than batchLimit rows, so a drain reads
// the table once, not once a batch. SQLite keeps the freed pages for reuse;
// the file does not shrink (the log has no auto_vacuum).
func (l *SQLiteLog) PruneProcessedContent(ctx context.Context, olderThan time.Time, batchLimit int) (int64, error) {
	if batchLimit <= 0 {
		return 0, fmt.Errorf("actor log prune content: batch limit %d must be positive", batchLimit)
	}
	cutoff := olderThan.UTC()
	rows, err := l.reader().QueryContext(ctx, `
SELECT rowid FROM actor_updates
WHERE rowid > ? AND processed_at IS NOT NULL AND processed_at < ? AND content != ''
ORDER BY rowid LIMIT ?`, l.pruneAfterRowID.Load(), cutoff, batchLimit)
	if err != nil {
		return 0, fmt.Errorf("actor log prune content: select: %w", err)
	}
	defer rows.Close()
	args := []any{cutoff}
	var last int64
	for rows.Next() {
		if err := rows.Scan(&last); err != nil {
			return 0, fmt.Errorf("actor log prune content: scan: %w", err)
		}
		args = append(args, last)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("actor log prune content: select: %w", err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("actor log prune content: select: %w", err)
	}
	found := len(args) - 1
	var blanked int64
	if found > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", found), ",")
		res, err := l.db.ExecContext(ctx, `
UPDATE actor_updates SET content = ''
WHERE processed_at IS NOT NULL AND processed_at < ? AND content != '' AND rowid IN (`+marks+`)`, args...)
		if err != nil {
			return 0, fmt.Errorf("actor log prune content: update: %w", err)
		}
		if blanked, err = res.RowsAffected(); err != nil {
			return 0, fmt.Errorf("actor log prune content: count: %w", err)
		}
	}
	if found < batchLimit {
		last = 0
	}
	l.pruneAfterRowID.Store(last)
	return blanked, nil
}

// DrainProcessedContent runs PruneProcessedContent until a batch comes back
// short, resting pause between batches so the dispatcher's writes get the
// writer. It returns the rows blanked.
func (l *SQLiteLog) DrainProcessedContent(ctx context.Context, olderThan time.Time, batchLimit int, pause time.Duration) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := l.PruneProcessedContent(ctx, olderThan, batchLimit)
		total += n
		if err != nil || n < int64(batchLimit) {
			return total, err
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(pause):
		}
	}
}

// UnprocessedSample is one unprocessed actor update, for the "what is owed"
// surface.
type UnprocessedSample struct {
	UpdateID   string
	ToAgentID  string
	Kind       string
	CreatedAt  time.Time
	NotBefore  time.Time
	DeferCount int
	Attempts   int
}

// UnprocessedSummary is the actor tape's share of what a computer owes:
// unprocessed updates that are due now and those deferred to a future
// not_before.
type UnprocessedSummary struct {
	Due           int
	Deferred      int
	MaxDeferCount int
	OldestCreated time.Time
	NextNotBefore time.Time
	ByKind        map[string]int
	Samples       []UnprocessedSample // oldest first, at most 20
	Truncated     bool                // more than limit rows exist
}

// UnprocessedSummary reads at most limit unprocessed updates (oldest first,
// on the backlog partial index) and summarizes them.
func (l *SQLiteLog) UnprocessedSummary(ctx context.Context, now time.Time, limit int) (UnprocessedSummary, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := l.reader().QueryContext(ctx, `
SELECT update_id, to_agent_id, kind, created_at, not_before, defer_count, attempts
FROM actor_updates
WHERE processed_at IS NULL
ORDER BY created_at, update_id
LIMIT ?`, limit+1)
	if err != nil {
		return UnprocessedSummary{}, err
	}
	defer rows.Close()
	out := UnprocessedSummary{ByKind: map[string]int{}}
	now = now.UTC()
	n := 0
	for rows.Next() {
		var s UnprocessedSample
		var nb sql.NullTime
		if err := rows.Scan(&s.UpdateID, &s.ToAgentID, &s.Kind, &s.CreatedAt, &nb, &s.DeferCount, &s.Attempts); err != nil {
			return UnprocessedSummary{}, err
		}
		n++
		if n > limit {
			out.Truncated = true
			break
		}
		if nb.Valid {
			s.NotBefore = nb.Time
		}
		if !s.NotBefore.IsZero() && s.NotBefore.After(now) {
			out.Deferred++
			if out.NextNotBefore.IsZero() || s.NotBefore.Before(out.NextNotBefore) {
				out.NextNotBefore = s.NotBefore
			}
		} else {
			out.Due++
		}
		if s.DeferCount > out.MaxDeferCount {
			out.MaxDeferCount = s.DeferCount
		}
		if out.OldestCreated.IsZero() || s.CreatedAt.Before(out.OldestCreated) {
			out.OldestCreated = s.CreatedAt
		}
		out.ByKind[s.Kind]++
		if len(out.Samples) < 20 {
			out.Samples = append(out.Samples, s)
		}
	}
	return out, rows.Err()
}
