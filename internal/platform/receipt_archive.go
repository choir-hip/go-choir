package platform

// Append-receipt archive (K11 station D3c). computer_event_append_receipts
// held 30 GB on Node B on 2026-12-16, and more than 99% of the rows of the
// largest computer are projection_batch_recorded receipts far below its oldest
// snapshot root. This file moves aged runs of those rows to S3 and deletes
// exactly those rows, so the table (and, after a reindex, its indexes) can
// shrink while the chain stays provable.
//
// What is archived. For one computer, the rows with
//
//	event_kind = 'projection_batch_recorded' AND sequence > 1
//	AND sequence < MIN(head_sequence) of the NAMED computer_snapshot_roots
//	AND sequence < the first projection_batch_recorded row younger than
//	    now - minAge
//
// and nothing else. A root is named when a snapshot_recorded row after its
// head carries the key snapshot:<root> (bundle.readNamedSnapshotRoot): a root
// whose event never landed is not a restore base. Genesis, every other event
// kind (they are the lookups of checkpoints, receipt indexes, snapshot naming
// and clean rebase), every row at or above the oldest named root and every
// row from the first young batch row up stay in the table. The age is a stop,
// not a filter: created_at is a wall clock that can step back, so the archive
// takes the rows in sequence order and stops at the first young one, and a
// computer's archive rows are strictly disjoint and rise (each run starts
// above the highest archived sequence). A computer with no named snapshot
// root is skipped: without a verified root there is no tape position a
// restore could start from, so nothing below the head is cold.
//
// Ways it could fail, written before the code (tests name them):
//
//  A1. a row is deleted that was not archived: the delete is bounded by the
//      chunk's sequence range, the kind, sequence > 1 and the age, inside the
//      transaction that inserts the archive row, and the transaction rolls
//      back unless it removed exactly the rows the object holds;
//  A2. the object is not durable when the rows go: the delete happens only
//      after PutFile returned and HeadObject reported the exact size and
//      SHA-256 of the local file; any failure leaves the table untouched;
//  A3. the archive is lossy: each row is written with its column values as
//      stored (the receipt body as the stored text, compact or full), and a
//      rehydrate puts back byte-identical rows;
//  A4. the tape sweep reads an archived gap as damage, or an unarchived gap
//      as archived: see walkTapeChainWith (an absent sequence passes only
//      inside an archive row's range, and no more of them than the row's
//      row_count);
//  A5. the sweep deletes files only archived rows named: a walk that skips
//      archived rows cannot see their references and refuses the orphan sweep
//      (tape_sweep.go). The stored reference chunks are not dropped: they hold
//      those references, and the archive keeps the rows they were read from;
//  A6. the object store loses an object: rehydrate-receipts restores the
//      rows from the object and removes the archive row; before that the
//      range is a hole in the table. EventsPage reads past it when an archive
//      row covers every missing sequence (the boot scan from sequence 0 needs
//      that: snapshot.Scan, planRestoreTarget), and refuses with a chain gap
//      for a sequence no archive row covers (fail closed). The strict replay
//      readers (the HTTP replay client, the appender, catch-up, event bodies)
//      still fail closed across an archived range: they never ask for one,
//      because they start at or above the oldest named root.
//
// The writers of the table are listed in TestAppendReceiptRowWritersAreKnown.

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

const receiptArchiveSchemaDDL = `
CREATE TABLE IF NOT EXISTS computer_event_receipt_archives (
  computer_id VARCHAR(128) NOT NULL,
  min_seq BIGINT NOT NULL,
  max_seq BIGINT NOT NULL,
  row_count BIGINT NOT NULL,
  s3_key TEXT NOT NULL,
  sha256 CHAR(64) NOT NULL,
  size_bytes BIGINT NOT NULL,
  archived_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (computer_id, min_seq, max_seq)
);`

const (
	// DefaultReceiptArchiveMinAge is the hot window: receipts younger than
	// this are never archived.
	DefaultReceiptArchiveMinAge = 14 * 24 * time.Hour
	// DefaultReceiptArchiveChunkRows bounds one object and one delete
	// transaction.
	DefaultReceiptArchiveChunkRows = 50_000

	receiptArchiveKind        = "projection_batch_recorded"
	receiptArchiveInsertBatch = 500
	receiptArchiveColumns     = `computer_id, idempotency_key, request_commitment, sequence, event_kind, event_digest, event_pin_receipt_digest, event_head_receipt_id, event_head_receipt_json, created_at`
)

var receiptArchiveSafeComputerID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ReceiptArchiveOptions selects what ArchiveAppendReceipts moves.
type ReceiptArchiveOptions struct {
	// Computers limits the run to these ids (empty = every computer with a
	// head).
	Computers []string
	// MinAge is the hot window (default DefaultReceiptArchiveMinAge).
	// AllowZeroAge makes a zero MinAge mean zero instead of the default.
	MinAge       time.Duration
	AllowZeroAge bool
	// ChunkRows is the rows per object (default DefaultReceiptArchiveChunkRows).
	ChunkRows int
	// MaxChunks stops the run after this many objects (0 = unlimited).
	MaxChunks int
	// TimeBudget stops the run cleanly before starting another object once
	// it has been spent (0 = unlimited).
	TimeBudget time.Duration
	// DryRun counts what would be archived and writes nothing.
	DryRun bool
	// TempDir holds the object while it is built (default os.TempDir()).
	TempDir  string
	Now      func() time.Time
	Progress func(string)
}

// ReceiptArchiveReport is what a run did.
type ReceiptArchiveReport struct {
	Computers          int    `json:"computers"`
	SkippedNoSnapshot  int    `json:"skipped_no_snapshot_root"`
	Chunks             int    `json:"chunks"`
	Rows               int64  `json:"rows"`
	Bytes              int64  `json:"bytes"`
	WouldArchiveChunks int    `json:"would_archive_chunks"`
	WouldArchiveRows   int64  `json:"would_archive_rows"`
	StoppedByBudget    bool   `json:"stopped_by_budget,omitempty"`
	DryRun             bool   `json:"dry_run,omitempty"`
	CutoffBefore       string `json:"cutoff_before"`
}

// receiptArchiveLine is one row of an object, one JSON object per line. The
// column values are the stored ones; EventHeadReceiptJSON is the stored text
// of the column (a compact body stays compact).
type receiptArchiveLine struct {
	ComputerID            string `json:"computer_id"`
	IdempotencyKey        string `json:"idempotency_key"`
	RequestCommitment     string `json:"request_commitment"`
	Sequence              int64  `json:"sequence"`
	EventKind             string `json:"event_kind"`
	EventDigest           string `json:"event_digest"`
	EventPinReceiptDigest string `json:"event_pin_receipt_digest"`
	EventHeadReceiptID    string `json:"event_head_receipt_id"`
	EventHeadReceiptJSON  string `json:"event_head_receipt_json"`
	CreatedAt             string `json:"created_at"`
}

func receiptArchiveKey(prefix, computerID string, minSeq, maxSeq int64) string {
	return path.Join(strings.Trim(prefix, "/"), "receipts", computerID, fmt.Sprintf("seq-%d-%d.jsonl.gz", minSeq, maxSeq))
}

// ArchiveAppendReceipts archives aged projection_batch_recorded receipts of
// every selected computer to store, fail closed: a row leaves the table only
// after its object is in S3 with the exact size and SHA-256 and the archive
// row is committed with the delete.
func ArchiveAppendReceipts(ctx context.Context, db *sql.DB, store tapestore.ColdSegmentStore, opts ReceiptArchiveOptions) (ReceiptArchiveReport, error) {
	var rep ReceiptArchiveReport
	if db == nil {
		return rep, errors.New("receipt archive: database is required")
	}
	if store == nil && !opts.DryRun {
		return rep, errors.New("receipt archive: object store is required")
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	minAge := opts.MinAge
	if minAge == 0 && !opts.AllowZeroAge {
		minAge = DefaultReceiptArchiveMinAge
	}
	if minAge < 0 {
		return rep, errors.New("receipt archive: min age must not be negative")
	}
	chunkRows := opts.ChunkRows
	if chunkRows <= 0 {
		chunkRows = DefaultReceiptArchiveChunkRows
	}
	started := now()
	cutoff := started.UTC().Add(-minAge)
	rep.DryRun = opts.DryRun
	rep.CutoffBefore = cutoff.Format(time.RFC3339Nano)
	progress := func(format string, args ...any) {
		if opts.Progress != nil {
			opts.Progress(fmt.Sprintf(format, args...))
		}
	}

	ids, err := receiptArchiveComputers(ctx, db, opts.Computers)
	if err != nil {
		return rep, err
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		minSnap, err := receiptArchiveNamedRootHead(ctx, db, id)
		if err != nil {
			return rep, err
		}
		if !minSnap.Valid {
			rep.SkippedNoSnapshot++
			progress("computer %s: no named snapshot root; skipped", id)
			continue
		}
		var archivedMax sql.NullInt64
		if err := db.QueryRowContext(ctx, `SELECT MAX(max_seq) FROM computer_event_receipt_archives WHERE computer_id=?`, id).Scan(&archivedMax); err != nil {
			return rep, fmt.Errorf("receipt archive: archive rows of %s: %w", id, err)
		}
		rep.Computers++
		// Genesis is never archived, and a run starts above everything
		// already archived, so the ranges of a computer are disjoint and rise.
		after := max(int64(1), archivedMax.Int64)
		for {
			if opts.MaxChunks > 0 && rep.Chunks+rep.WouldArchiveChunks >= opts.MaxChunks {
				return rep, nil
			}
			if opts.TimeBudget > 0 && now().Sub(started) >= opts.TimeBudget {
				rep.StoppedByBudget = true
				return rep, nil
			}
			if err := ctx.Err(); err != nil {
				return rep, err
			}
			if opts.DryRun {
				n, last, young, err := receiptArchiveCountChunk(ctx, db, id, after, minSnap.Int64, cutoff, chunkRows)
				if err != nil {
					return rep, err
				}
				if n == 0 {
					break
				}
				rep.WouldArchiveChunks++
				rep.WouldArchiveRows += n
				after = last
				if young {
					break
				}
				continue
			}
			done, rows, size, last, young, err := archiveReceiptChunk(ctx, db, store, id, after, minSnap.Int64, cutoff, chunkRows, opts.TempDir, now)
			if err != nil {
				return rep, err
			}
			if done {
				break
			}
			rep.Chunks++
			rep.Rows += rows
			rep.Bytes += size
			after = last
			progress("computer %s: archived %d rows through sequence %d (%d bytes)", id, rows, last, size)
			if young {
				break // the first young batch row ends the run for this computer
			}
		}
	}
	return rep, nil
}

func receiptArchiveComputers(ctx context.Context, db *sql.DB, only []string) ([]string, error) {
	if len(only) > 0 {
		seen := map[string]bool{}
		var out []string
		for _, id := range only {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		sort.Strings(out)
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT computer_id FROM computer_event_heads ORDER BY computer_id`)
	if err != nil {
		return nil, fmt.Errorf("receipt archive: list computers: %w", err)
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

// receiptArchiveNamedRootHead is the head sequence of the computer's oldest
// snapshot root that the tape names: a snapshot_recorded row after the root's
// head with the key snapshot:<root> (the predicate of
// bundle.readNamedSnapshotRoot). A root without such a row is not a restore
// base and sets no cutoff.
func receiptArchiveNamedRootHead(ctx context.Context, db *sql.DB, id string) (sql.NullInt64, error) {
	var head sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT MIN(r.head_sequence) FROM computer_snapshot_roots r WHERE r.computer_id=? AND EXISTS (SELECT 1 FROM computer_event_append_receipts a WHERE a.computer_id=r.computer_id AND a.idempotency_key='snapshot:' || r.root AND a.event_kind='snapshot_recorded' AND a.sequence>r.head_sequence)`, id).Scan(&head)
	if err != nil {
		return head, fmt.Errorf("receipt archive: named snapshot roots of %s: %w", id, err)
	}
	return head, nil
}

// receiptArchiveEligible selects the batch rows of one chunk by place alone;
// their age is read with them, and the first young row ends the chunk.
const receiptArchiveEligible = `computer_id=? AND event_kind='` + receiptArchiveKind + `' AND sequence>? AND sequence<?`

// receiptArchiveCountChunk counts the next chunk's rows without reading their
// bodies (the dry run). young is true when the chunk ended at a young row.
func receiptArchiveCountChunk(ctx context.Context, db *sql.DB, id string, after, minSnap int64, cutoff time.Time, limit int) (n, last int64, young bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT sequence, created_at FROM computer_event_append_receipts WHERE `+receiptArchiveEligible+` ORDER BY sequence ASC LIMIT ?`, id, after, minSnap, limit)
	if err != nil {
		return 0, 0, false, fmt.Errorf("receipt archive: count %s: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var created time.Time
		if err := rows.Scan(&seq, &created); err != nil {
			return 0, 0, false, err
		}
		if !created.Before(cutoff) {
			return n, last, true, nil
		}
		last = seq
		n++
	}
	return n, last, false, rows.Err()
}

// archiveReceiptChunk archives the next chunk after `after`. done is true
// when no eligible row is left.
func archiveReceiptChunk(ctx context.Context, db *sql.DB, store tapestore.ColdSegmentStore, id string, after, minSnap int64, cutoff time.Time, limit int, tempDir string, now func() time.Time) (done bool, rows, size, last int64, young bool, err error) {
	if !receiptArchiveSafeComputerID.MatchString(id) {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: computer id %q is not safe for an object key", id)
	}
	tmp, err := os.CreateTemp(tempDir, "receipt-archive-*.jsonl.gz")
	if err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()
	hasher := sha256.New()
	counter := &countingWriter{}
	gz := gzip.NewWriter(io.MultiWriter(tmp, hasher, counter))
	enc := json.NewEncoder(gz)
	enc.SetEscapeHTML(false)

	rs, err := db.QueryContext(ctx, `SELECT `+receiptArchiveColumns+` FROM computer_event_append_receipts WHERE `+receiptArchiveEligible+` ORDER BY sequence ASC LIMIT ?`, id, after, minSnap, limit)
	if err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: read %s: %w", id, err)
	}
	var minSeq, maxSeq int64
	for rs.Next() {
		var l receiptArchiveLine
		var created time.Time
		if err := rs.Scan(&l.ComputerID, &l.IdempotencyKey, &l.RequestCommitment, &l.Sequence, &l.EventKind, &l.EventDigest, &l.EventPinReceiptDigest, &l.EventHeadReceiptID, &l.EventHeadReceiptJSON, &created); err != nil {
			rs.Close()
			return false, 0, 0, 0, false, fmt.Errorf("receipt archive: scan %s: %w", id, err)
		}
		// The query already says most of this; the rows are checked again
		// because they decide what is deleted.
		if l.ComputerID != id || l.EventKind != receiptArchiveKind || l.Sequence <= 1 || l.Sequence >= minSnap || l.Sequence <= maxSeq || l.Sequence <= after {
			rs.Close()
			return false, 0, 0, 0, false, fmt.Errorf("receipt archive: row %d of %s is outside the archive rule", l.Sequence, id)
		}
		// The first young row ends the chunk: the rows are taken in sequence
		// order and none above a young one, whatever the order of created_at.
		if !created.Before(cutoff) {
			young = true
			break
		}
		l.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		if rows == 0 {
			minSeq = l.Sequence
		}
		maxSeq = l.Sequence
		if err := enc.Encode(&l); err != nil {
			rs.Close()
			return false, 0, 0, 0, false, fmt.Errorf("receipt archive: encode %s sequence %d: %w", id, l.Sequence, err)
		}
		rows++
	}
	if err := rs.Err(); err != nil {
		rs.Close()
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: read %s: %w", id, err)
	}
	rs.Close()
	if rows == 0 {
		return true, 0, 0, 0, false, nil
	}
	if err := gz.Close(); err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: compress: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: sync temp file: %w", err)
	}
	size = counter.n
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	if info, err := tmp.Stat(); err != nil || info.Size() != size {
		return false, 0, 0, 0, false, errors.New("receipt archive: the temp file is not the compressed stream")
	}
	key := receiptArchiveKey(store.Prefix(), id, minSeq, maxSeq)
	if err := store.PutFile(ctx, key, tmpPath, shaHex, size); err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: upload %s: %w", key, err)
	}
	meta, err := store.HeadObject(ctx, key)
	if err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: verify %s: %w", key, err)
	}
	if !meta.Exists || meta.Size != size || meta.SHA256 != shaHex {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: object %s does not match the upload (exists=%t size=%d want %d)", key, meta.Exists, meta.Size, size)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: begin: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO computer_event_receipt_archives (computer_id, min_seq, max_seq, row_count, s3_key, sha256, size_bytes, archived_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, minSeq, maxSeq, rows, key, shaHex, size, now().UTC()); err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: record %s: %w", key, err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence>=? AND sequence<=? AND event_kind='`+receiptArchiveKind+`' AND sequence>1 AND sequence<? AND created_at<?`,
		id, minSeq, maxSeq, minSnap, cutoff)
	if err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: delete %s: %w", key, err)
	}
	if affected, err := res.RowsAffected(); err != nil || affected != rows {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: delete of %s removed %d rows, the object holds %d (rolled back)", key, affected, rows)
	}
	if err := tx.Commit(); err != nil {
		return false, 0, 0, 0, false, fmt.Errorf("receipt archive: commit %s: %w", key, err)
	}
	return false, rows, size, maxSeq, young, nil
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// ReceiptRehydrateOptions selects what RehydrateAppendReceipts restores.
type ReceiptRehydrateOptions struct {
	Computers []string
	MaxChunks int
	DryRun    bool
	TempDir   string
	Progress  func(string)
}

// ReceiptRehydrateReport is what a rehydrate did.
type ReceiptRehydrateReport struct {
	Chunks         int   `json:"chunks"`
	Rows           int64 `json:"rows"`
	WouldRehydrate int   `json:"would_rehydrate"`
	WouldRows      int64 `json:"would_rehydrate_rows"`
	DryRun         bool  `json:"dry_run,omitempty"`
}

type receiptArchiveRow struct {
	computerID string
	minSeq     int64
	maxSeq     int64
	rowCount   int64
	s3Key      string
	sha256     string
	sizeBytes  int64
}

// RehydrateAppendReceipts restores archived receipts: it downloads each
// object, checks its SHA-256, size, row count and every row's place, inserts
// the rows, checks each one against the table (sequence, key and digest) and
// removes the archive row in one transaction. The objects stay in the
// bucket.
func RehydrateAppendReceipts(ctx context.Context, db *sql.DB, fetch tapestore.ColdFetcher, opts ReceiptRehydrateOptions) (ReceiptRehydrateReport, error) {
	rep := ReceiptRehydrateReport{DryRun: opts.DryRun}
	if db == nil {
		return rep, errors.New("receipt rehydrate: database is required")
	}
	if fetch == nil && !opts.DryRun {
		return rep, errors.New("receipt rehydrate: object fetcher is required")
	}
	query := `SELECT computer_id, min_seq, max_seq, row_count, s3_key, sha256, size_bytes FROM computer_event_receipt_archives`
	var args []any
	if len(opts.Computers) > 0 {
		query += ` WHERE computer_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(opts.Computers)), ",") + `)`
		for _, id := range opts.Computers {
			args = append(args, id)
		}
	}
	query += ` ORDER BY computer_id, min_seq`
	list, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return rep, fmt.Errorf("receipt rehydrate: list archives: %w", err)
	}
	var archives []receiptArchiveRow
	for list.Next() {
		var a receiptArchiveRow
		if err := list.Scan(&a.computerID, &a.minSeq, &a.maxSeq, &a.rowCount, &a.s3Key, &a.sha256, &a.sizeBytes); err != nil {
			list.Close()
			return rep, fmt.Errorf("receipt rehydrate: scan archive: %w", err)
		}
		archives = append(archives, a)
	}
	if err := list.Err(); err != nil {
		list.Close()
		return rep, err
	}
	list.Close()
	if opts.MaxChunks > 0 && len(archives) > opts.MaxChunks {
		archives = archives[:opts.MaxChunks]
	}
	for _, a := range archives {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if opts.DryRun {
			rep.WouldRehydrate++
			rep.WouldRows += a.rowCount
			continue
		}
		if err := rehydrateReceiptArchive(ctx, db, fetch, a, opts.TempDir); err != nil {
			return rep, err
		}
		rep.Chunks++
		rep.Rows += a.rowCount
		if opts.Progress != nil {
			opts.Progress(fmt.Sprintf("computer %s: restored %d rows of sequences %d..%d", a.computerID, a.rowCount, a.minSeq, a.maxSeq))
		}
	}
	return rep, nil
}

func rehydrateReceiptArchive(ctx context.Context, db *sql.DB, fetch tapestore.ColdFetcher, a receiptArchiveRow, tempDir string) error {
	dir, err := os.MkdirTemp(tempDir, "receipt-rehydrate-*")
	if err != nil {
		return fmt.Errorf("receipt rehydrate: temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, "object.jsonl.gz")
	n, err := fetch.Fetch(ctx, a.s3Key, local, a.sha256)
	if err != nil {
		return fmt.Errorf("receipt rehydrate: fetch %s: %w", a.s3Key, err)
	}
	if n != a.sizeBytes {
		return fmt.Errorf("receipt rehydrate: object %s is %d bytes, the archive row says %d", a.s3Key, n, a.sizeBytes)
	}
	// Pass one validates the whole object; nothing is written until it holds.
	count, err := scanReceiptArchiveObject(local, a, nil)
	if err != nil {
		return err
	}
	if count != a.rowCount {
		return fmt.Errorf("receipt rehydrate: object %s holds %d rows, the archive row says %d", a.s3Key, count, a.rowCount)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("receipt rehydrate: begin: %w", err)
	}
	defer tx.Rollback()
	var batch []receiptArchiveLine
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		q := `INSERT INTO computer_event_append_receipts (` + receiptArchiveColumns + `) VALUES ` + strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?,?),", len(batch)), ",") + ` ON CONFLICT (computer_id, idempotency_key) DO NOTHING`
		vals := make([]any, 0, len(batch)*10)
		for _, l := range batch {
			created, err := time.Parse(time.RFC3339Nano, l.CreatedAt)
			if err != nil {
				return fmt.Errorf("receipt rehydrate: created_at of sequence %d: %w", l.Sequence, err)
			}
			vals = append(vals, l.ComputerID, l.IdempotencyKey, l.RequestCommitment, l.Sequence, l.EventKind, l.EventDigest, l.EventPinReceiptDigest, l.EventHeadReceiptID, l.EventHeadReceiptJSON, created.UTC())
		}
		if _, err := tx.ExecContext(ctx, q, vals...); err != nil {
			return fmt.Errorf("receipt rehydrate: insert: %w", err)
		}
		// A row the insert skipped on its idempotency key must be the
		// archived row itself, already back; anything else is a conflict to
		// refuse. Every row of the batch is looked up by its sequence and
		// compared (sequence, key, digest): a count would pass a table that
		// holds another row of the kind inside the range.
		args := make([]any, 0, len(batch)+1)
		args = append(args, a.computerID)
		for _, l := range batch {
			args = append(args, l.Sequence)
		}
		got, err := tx.QueryContext(ctx, `SELECT sequence, idempotency_key, event_digest FROM computer_event_append_receipts WHERE computer_id=? AND sequence IN (`+strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")+`)`, args...)
		if err != nil {
			return fmt.Errorf("receipt rehydrate: verify: %w", err)
		}
		type stored struct{ key, digest string }
		have := make(map[int64]stored, len(batch))
		for got.Next() {
			var seq int64
			var st stored
			if err := got.Scan(&seq, &st.key, &st.digest); err != nil {
				got.Close()
				return fmt.Errorf("receipt rehydrate: verify: %w", err)
			}
			have[seq] = st
		}
		err = got.Err()
		got.Close()
		if err != nil {
			return fmt.Errorf("receipt rehydrate: verify: %w", err)
		}
		for _, l := range batch {
			st, ok := have[l.Sequence]
			switch {
			case !ok:
				return fmt.Errorf("receipt rehydrate: sequence %d of %s is not in the table after the insert (its key %q is held by another row); rolled back", l.Sequence, a.computerID, l.IdempotencyKey)
			case st.key != l.IdempotencyKey || st.digest != l.EventDigest:
				return fmt.Errorf("receipt rehydrate: sequence %d of %s holds another row (key %q digest %s), the object says key %q digest %s; rolled back", l.Sequence, a.computerID, st.key, st.digest, l.IdempotencyKey, l.EventDigest)
			}
		}
		batch = batch[:0]
		return nil
	}
	if _, err := scanReceiptArchiveObject(local, a, func(l receiptArchiveLine) error {
		batch = append(batch, l)
		if len(batch) >= receiptArchiveInsertBatch {
			return flush()
		}
		return nil
	}); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM computer_event_receipt_archives WHERE computer_id=? AND min_seq=? AND max_seq=?`, a.computerID, a.minSeq, a.maxSeq)
	if err != nil {
		return fmt.Errorf("receipt rehydrate: remove archive row: %w", err)
	}
	if affected, err := res.RowsAffected(); err != nil || affected != 1 {
		return fmt.Errorf("receipt rehydrate: archive row of %s %d..%d was not there (rolled back)", a.computerID, a.minSeq, a.maxSeq)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("receipt rehydrate: commit: %w", err)
	}
	return nil
}

// scanReceiptArchiveObject decodes the object and checks every row: its
// computer, its place in [min_seq, max_seq], strictly rising sequences and a
// complete row. visit, when set, sees each row. It returns the row count.
func scanReceiptArchiveObject(file string, a receiptArchiveRow, visit func(receiptArchiveLine) error) (int64, error) {
	return scanReceiptArchiveObjectContext(context.Background(), file, a, visit)
}

// scanReceiptArchiveObjectContext is scanReceiptArchiveObject checking ctx
// before each row decode and after each visit, so a cancelled archived receipt
// lookup stops decoding and returns the context error instead of reading on.
func scanReceiptArchiveObjectContext(ctx context.Context, file string, a receiptArchiveRow, visit func(receiptArchiveLine) error) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, fmt.Errorf("receipt rehydrate: open object: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return 0, fmt.Errorf("receipt rehydrate: object %s is not gzip: %w", a.s3Key, err)
	}
	defer gz.Close()
	dec := json.NewDecoder(gz)
	dec.DisallowUnknownFields()
	var count, prev int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		var l receiptArchiveLine
		if err := dec.Decode(&l); err == io.EOF {
			break
		} else if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return 0, cerr
			}
			return 0, fmt.Errorf("receipt rehydrate: object %s row %d: %w", a.s3Key, count+1, err)
		}
		switch {
		case l.ComputerID != a.computerID:
			return 0, fmt.Errorf("receipt rehydrate: object %s holds a row of computer %q", a.s3Key, l.ComputerID)
		case l.Sequence < a.minSeq || l.Sequence > a.maxSeq || l.Sequence <= prev:
			return 0, fmt.Errorf("receipt rehydrate: object %s has sequence %d outside %d..%d or out of order", a.s3Key, l.Sequence, a.minSeq, a.maxSeq)
		case l.EventKind != receiptArchiveKind || l.IdempotencyKey == "" || l.EventDigest == "" || l.EventHeadReceiptJSON == "" || l.CreatedAt == "":
			return 0, fmt.Errorf("receipt rehydrate: object %s has an incomplete row at sequence %d", a.s3Key, l.Sequence)
		}
		prev = l.Sequence
		count++
		if visit != nil {
			if err := visit(l); err != nil {
				return 0, err
			}
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	return count, nil
}

// receiptArchiveSpans is a computer's archive rows as sorted, disjoint spans
// of sequences (overlapping and touching rows merged), for EventsPage.
type receiptArchiveSpans []struct{ min, max uint64 }

// loadReceiptArchiveIntervals reads the computer's archive rows that reach
// above afterSequence. It returns nil when there are none: the reader then
// takes its unchanged point-lookup path.
func loadReceiptArchiveIntervals(ctx context.Context, db *sql.DB, computerID string, afterSequence uint64) (receiptArchiveSpans, error) {
	rows, err := db.QueryContext(ctx, `SELECT min_seq, max_seq FROM computer_event_receipt_archives WHERE computer_id=? AND max_seq>? ORDER BY min_seq ASC`, computerID, afterSequence)
	if err != nil {
		return nil, fmt.Errorf("archive rows of %s: %w", computerID, err)
	}
	defer rows.Close()
	var out receiptArchiveSpans
	for rows.Next() {
		var lo, hi uint64
		if err := rows.Scan(&lo, &hi); err != nil {
			return nil, fmt.Errorf("archive row of %s: %w", computerID, err)
		}
		if lo > hi {
			return nil, fmt.Errorf("archive row of %s spans %d..%d", computerID, lo, hi)
		}
		if n := len(out); n > 0 && lo <= out[n-1].max+1 {
			out[n-1].max = max(out[n-1].max, hi)
			continue
		}
		out = append(out, struct{ min, max uint64 }{lo, hi})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive rows of %s: %w", computerID, err)
	}
	return out, nil
}

// covers reports whether every sequence of [lo, hi] lies inside the spans, and
// the first one that does not. It touches only the spans the interval crosses:
// a hole is up to 16.8 million sequences, never walked one at a time.
func (r receiptArchiveSpans) covers(lo, hi uint64) (firstUncovered uint64, ok bool) {
	i := sort.Search(len(r), func(i int) bool { return r[i].max >= lo })
	for cursor := lo; cursor <= hi; {
		if i >= len(r) || r[i].min > cursor {
			return cursor, false
		}
		cursor = r[i].max + 1
		i++
	}
	return 0, true
}

// receiptArchiveRange is one archive row's span of sequences.
type receiptArchiveRange struct {
	min, max, rows uint64
}

// archivedReceiptRows is the number of receipts of the computer that sit in
// cold storage at or below head: what the tape sweep adds to the table's
// count to compare with the chain it walked.
func (s *Service) archivedReceiptRows(ctx context.Context, computerID string, head uint64) (uint64, error) {
	var n sql.NullInt64
	if err := s.store.db.QueryRowContext(ctx, `SELECT SUM(row_count) FROM computer_event_receipt_archives WHERE computer_id=? AND max_seq<=?`, computerID, head).Scan(&n); err != nil {
		return 0, fmt.Errorf("tape sweep: archived receipts of %s: %w", computerID, err)
	}
	if n.Int64 < 0 {
		return 0, fmt.Errorf("tape sweep: archived receipts of %s: negative count", computerID)
	}
	return uint64(n.Int64), nil
}

// receiptArchiveCover answers, for one chain walk, whether an absent sequence
// is covered by an archive row, and counts the sequences each row covers. The
// ranges are read when the first absent sequence is seen and again when a
// sequence is not covered (an archive may have landed since), so a walk that
// runs while an archive commits does not read the archive as damage.
type receiptArchiveCover struct {
	s          *Service
	computerID string
	from, to   uint64
	ranges     []receiptArchiveRange
	loaded     bool
	counts     map[uint64]uint64
	skipped    uint64
}

func (c *receiptArchiveCover) load(ctx context.Context) error {
	rows, err := c.s.store.db.QueryContext(ctx, `SELECT min_seq, max_seq, row_count FROM computer_event_receipt_archives WHERE computer_id=? AND max_seq>? AND min_seq<=? ORDER BY min_seq`, c.computerID, c.from, c.to)
	if err != nil {
		return fmt.Errorf("tape sweep: chain %s: archive ranges: %w", c.computerID, err)
	}
	defer rows.Close()
	c.ranges = c.ranges[:0]
	for rows.Next() {
		var r receiptArchiveRange
		if err := rows.Scan(&r.min, &r.max, &r.rows); err != nil {
			return fmt.Errorf("tape sweep: chain %s: archive range: %w", c.computerID, err)
		}
		c.ranges = append(c.ranges, r)
	}
	c.loaded = true
	return rows.Err()
}

func (c *receiptArchiveCover) find(seq uint64) (receiptArchiveRange, bool) {
	i := sort.Search(len(c.ranges), func(i int) bool { return c.ranges[i].max >= seq })
	if i < len(c.ranges) && c.ranges[i].min <= seq {
		return c.ranges[i], true
	}
	return receiptArchiveRange{}, false
}

// skip accepts the absent sequence seq when an archive row covers it, and is
// the gap error otherwise.
func (c *receiptArchiveCover) skip(ctx context.Context, seq uint64) error {
	if !c.loaded {
		if err := c.load(ctx); err != nil {
			return err
		}
	}
	r, ok := c.find(seq)
	if !ok {
		if err := c.load(ctx); err != nil {
			return err
		}
		r, ok = c.find(seq)
	}
	if !ok {
		return fmt.Errorf("tape sweep: chain %s: gap at sequence %d", c.computerID, seq)
	}
	if c.counts == nil {
		c.counts = map[uint64]uint64{}
	}
	c.counts[r.min]++
	if c.counts[r.min] > r.rows {
		return fmt.Errorf("tape sweep: chain %s: gap at sequence %d (the archive of sequences %d..%d holds %d rows, fewer than the sequences missing from it)", c.computerID, seq, r.min, r.max, r.rows)
	}
	c.skipped++
	return nil
}
