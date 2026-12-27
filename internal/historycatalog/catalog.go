// Package historycatalog is the guest-owned history catalog for the storage
// redesign. It maps a logical history identity (kind/schema/owner/computer/
// stream key) and op ordinal to a verified tape receipt and one opaque host
// lookup handle. The guest is the authority: an entry is recorded only after
// its receipt has been verified, coverage is kept contiguous through the
// requested tape head, and the guest never stores a host path, segment number
// or byte offset. The host index is disposable and resolves only the opaque
// handle.
//
// Status is explicit:
//   - ErrIncomplete: the catalog cannot prove coverage through the requested
//     head (gap, unverified range or a lower head);
//   - ErrAbsent: coverage is complete and the requested ordinal/stream item
//     is not present;
//   - ErrForbidden: the caller's authorization does not cover the identity;
//   - ErrUnavailable: a referenced tape record could not be resolved;
//   - ErrCorrupt: a returned record or receipt did not verify.
package historycatalog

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
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	SchemaName      = "choir.guest-history-catalog.v1"
	CapabilityRead  = "history.read"
	DefaultPageMax  = 2048
	maxHandleLength = 128
)

var (
	ErrIncomplete  = errors.New("history catalog: coverage incomplete")
	ErrAbsent      = errors.New("history catalog: absent in verified coverage")
	ErrForbidden   = errors.New("history catalog: forbidden")
	ErrUnavailable = errors.New("history catalog: tape record unavailable")
	ErrCorrupt     = errors.New("history catalog: record or receipt corrupt")
	ErrConflict    = errors.New("history catalog: conflicting entry for ordinal")
)

var (
	sha256RE        = regexp.MustCompile(`^[0-9a-f]{64}$`)
	handleRE        = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	identRE         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)
	streamRE        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,255}$`)
	forbiddenHandle = []string{"/", "\\", ".", "..", "tape-seg", "seg-", "sha256"}
)

// LogicalIdentity is the stable guest-side key of one history stream. It is
// independent of segments, offsets and content-addressed blob names.
type LogicalIdentity struct {
	Kind       string `json:"kind"`
	Schema     string `json:"schema"`
	ComputerID string `json:"computer_id"`
	OwnerID    string `json:"owner_id"`
	StreamKey  string `json:"stream_key"`
}

func (i LogicalIdentity) Validate() error {
	if !identRE.MatchString(i.Kind) || !identRE.MatchString(i.Schema) {
		return fmt.Errorf("history catalog: invalid kind or schema %q/%q", i.Kind, i.Schema)
	}
	if strings.TrimSpace(i.ComputerID) == "" || strings.TrimSpace(i.OwnerID) == "" {
		return errors.New("history catalog: computer and owner are required")
	}
	if !streamRE.MatchString(i.StreamKey) {
		return fmt.Errorf("history catalog: invalid stream key %q", i.StreamKey)
	}
	return nil
}

// Key is the canonical stable string key of the identity.
func (i LogicalIdentity) Key() string {
	return i.Kind + "\x00" + i.Schema + "\x00" + i.ComputerID + "\x00" + i.OwnerID + "\x00" + i.StreamKey
}

// OpOrdinal is the tape position (projection event sequence and op index) of
// one logical record. It is not a byte offset or page address.
type OpOrdinal struct {
	TapeSeq uint64 `json:"tape_seq"`
	OpIndex int    `json:"op_index"`
}

func CompareOrdinal(a, b OpOrdinal) int {
	if a.TapeSeq != b.TapeSeq {
		if a.TapeSeq < b.TapeSeq {
			return -1
		}
		return 1
	}
	if a.OpIndex < b.OpIndex {
		return -1
	}
	if a.OpIndex > b.OpIndex {
		return 1
	}
	return 0
}

func (o OpOrdinal) Validate() error {
	if o.TapeSeq == 0 {
		return errors.New("history catalog: op ordinal tape sequence must be positive")
	}
	if o.OpIndex < 0 {
		return errors.New("history catalog: op ordinal index must not be negative")
	}
	return nil
}

// Entry is one verified catalog record. Every digest is lowercase SHA-256.
// OpaqueHandle is a host lookup token only: it carries no host path, segment
// number or offset and the guest never receives a locator.
type Entry struct {
	Ordinal              OpOrdinal `json:"ordinal"`
	LogicalSeq           int64     `json:"logical_seq"`
	StreamSeq            int64     `json:"stream_seq"`
	CanonicalID          string    `json:"canonical_id"`
	EventID              string    `json:"event_id"`
	EventKind            string    `json:"event_kind"`
	EventDigest          string    `json:"event_digest"`
	PayloadDigest        string    `json:"payload_digest"`
	EventReceiptDigest   string    `json:"event_receipt_digest"`
	PayloadReceiptDigest string    `json:"payload_receipt_digest"`
	ContentSHA256        string    `json:"content_sha256"`
	PrivacyClass         string    `json:"privacy_class"`
	OpaqueHandle         string    `json:"opaque_handle"`
	RecordedAt           time.Time `json:"recorded_at,omitempty"`
}

func (e Entry) Validate() error {
	if err := e.Ordinal.Validate(); err != nil {
		return err
	}
	if e.LogicalSeq < 0 || e.StreamSeq < 0 {
		return errors.New("history catalog: logical and stream sequences must not be negative")
	}
	if strings.TrimSpace(e.CanonicalID) == "" || strings.TrimSpace(e.EventID) == "" || !identRE.MatchString(e.EventKind) {
		return errors.New("history catalog: canonical id, event id and event kind are required")
	}
	for name, value := range map[string]string{
		"event_digest": e.EventDigest, "payload_digest": e.PayloadDigest,
		"event_receipt_digest": e.EventReceiptDigest, "payload_receipt_digest": e.PayloadReceiptDigest,
		"content_sha256": e.ContentSHA256,
	} {
		if !sha256RE.MatchString(value) {
			return fmt.Errorf("history catalog: %s must be lowercase SHA-256", name)
		}
	}
	if strings.TrimSpace(e.PrivacyClass) == "" {
		return errors.New("history catalog: privacy class is required")
	}
	if !ValidOpaqueHandle(e.OpaqueHandle) {
		return fmt.Errorf("history catalog: invalid opaque host handle")
	}
	return nil
}

// ValidOpaqueHandle enforces the opaque token shape: base64url-ish, bounded
// and free of any host path/segment vocabulary.
func ValidOpaqueHandle(h string) bool {
	if len(h) < 16 || len(h) > maxHandleLength || !handleRE.MatchString(h) {
		return false
	}
	lower := strings.ToLower(h)
	for _, bad := range forbiddenHandle {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	return true
}

// Authz is the guest-side authorization for reading one identity. The caller
// must present the computer and owner that own the stream and the read
// capability.
type Authz struct {
	ComputerID string
	OwnerID    string
	Capability string
}

func (a Authz) Authorize(i LogicalIdentity) error {
	if a.Capability != CapabilityRead {
		return fmt.Errorf("%w: missing %s capability", ErrForbidden, CapabilityRead)
	}
	if strings.TrimSpace(a.ComputerID) == "" || strings.TrimSpace(a.OwnerID) == "" {
		return fmt.Errorf("%w: missing caller identity", ErrForbidden)
	}
	if a.ComputerID != i.ComputerID || a.OwnerID != i.OwnerID {
		return fmt.Errorf("%w: identity scope does not match caller", ErrForbidden)
	}
	return nil
}

// ReceiptVerifier verifies the receipt bytes for one entry. In production this
// is the existing computerevent.Receipt.Verify with the platform key resolver;
// tests inject a real verifier. A catalog entry is never stored before this
// returns nil.
type ReceiptVerifier interface {
	VerifyHistoryReceipt(ctx context.Context, entry Entry, receiptBytes []byte) error
}

// Coverage is one contiguous verified range of tape sequences for an
// identity. ThroughHeadSequence/ThroughHeadDigest state the head the range
// was verified against. A range is only usable when Verified is true.
type Coverage struct {
	Identity            LogicalIdentity `json:"identity"`
	FromTapeSeq         uint64          `json:"from_tape_seq"`
	ToTapeSeq           uint64          `json:"to_tape_seq"`
	ThroughHeadSequence uint64          `json:"through_head_sequence"`
	ThroughHeadDigest   string          `json:"through_head_digest"`
	StartReceiptDigest  string          `json:"start_receipt_digest"`
	EndReceiptDigest    string          `json:"end_receipt_digest"`
	Verified            bool            `json:"verified"`
}

func (c Coverage) Validate() error {
	if err := c.Identity.Validate(); err != nil {
		return err
	}
	if c.FromTapeSeq == 0 || c.ToTapeSeq < c.FromTapeSeq || c.ThroughHeadSequence < c.ToTapeSeq {
		return errors.New("history catalog: invalid coverage range")
	}
	if !sha256RE.MatchString(c.ThroughHeadDigest) || !sha256RE.MatchString(c.StartReceiptDigest) || !sha256RE.MatchString(c.EndReceiptDigest) {
		return errors.New("history catalog: coverage requires valid head and receipt digests")
	}
	if !c.Verified {
		return errors.New("history catalog: coverage must be verified")
	}
	return nil
}

// Catalog is the guest SQLite catalog. It is safe for sequential use and
// uses one connection; callers serialize access.
type Catalog struct {
	db   *sql.DB
	path string
}

const catalogDDL = `
CREATE TABLE IF NOT EXISTS history_catalog_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS history_catalog_streams (
  kind TEXT NOT NULL,
  schema TEXT NOT NULL,
  stream_key TEXT NOT NULL,
  computer_id TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  PRIMARY KEY (kind, schema, stream_key)
);
CREATE TABLE IF NOT EXISTS history_catalog_entries (
  identity_key TEXT NOT NULL,
  identity_json TEXT NOT NULL,
  tape_seq INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  logical_seq INTEGER NOT NULL,
  stream_seq INTEGER NOT NULL,
  canonical_id TEXT NOT NULL,
  event_id TEXT NOT NULL,
  event_kind TEXT NOT NULL,
  event_digest TEXT NOT NULL,
  payload_digest TEXT NOT NULL,
  event_receipt_digest TEXT NOT NULL,
  payload_receipt_digest TEXT NOT NULL,
  content_sha256 TEXT NOT NULL,
  privacy_class TEXT NOT NULL,
  opaque_handle TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (identity_key, tape_seq, op_index),
  UNIQUE (identity_key, canonical_id)
);
CREATE INDEX IF NOT EXISTS idx_history_catalog_entries_seq ON history_catalog_entries(identity_key, logical_seq, stream_seq, tape_seq, op_index);
CREATE TABLE IF NOT EXISTS history_catalog_coverage (
  identity_key TEXT NOT NULL,
  identity_json TEXT NOT NULL,
  from_tape_seq INTEGER NOT NULL,
  to_tape_seq INTEGER NOT NULL,
  through_head_sequence INTEGER NOT NULL,
  through_head_digest TEXT NOT NULL,
  start_receipt_digest TEXT NOT NULL,
  end_receipt_digest TEXT NOT NULL,
  verified INTEGER NOT NULL,
  PRIMARY KEY (identity_key, from_tape_seq)
);
`

// Open opens or creates a guest catalog at path. The catalog is a guest-side
// file: the host has no path to it and no write authority over it.
func Open(path string) (*Catalog, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("history catalog: path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("history catalog: create directory: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("history catalog: open: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: pragma: %w", err)
	}
	if _, err := db.Exec(catalogDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: schema: %w", err)
	}
	c := &Catalog{db: db, path: path}
	if _, err := db.Exec(`INSERT INTO history_catalog_meta(key, value) VALUES ('schema', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, SchemaName); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: schema marker: %w", err)
	}
	var marker string
	if err := db.QueryRow(`SELECT value FROM history_catalog_meta WHERE key='schema'`).Scan(&marker); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: read schema marker: %w", err)
	}
	if marker != SchemaName {
		db.Close()
		return nil, fmt.Errorf("history catalog: unsupported schema %q", marker)
	}
	return c, nil
}

func (c *Catalog) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}

func (c *Catalog) Path() string { return c.path }

// Schema returns the catalog schema marker.
func (c *Catalog) Schema(ctx context.Context) (string, error) {
	var marker string
	if err := c.db.QueryRowContext(ctx, `SELECT value FROM history_catalog_meta WHERE key='schema'`).Scan(&marker); err != nil {
		return "", err
	}
	return marker, nil
}

// RecordEntryForIdentity records one entry and verifies its receipt before
// writing. The entry is stored only after the receipt digest and signature
// verify; an identical re-record is idempotent and a conflicting one refused.
func (c *Catalog) RecordEntryForIdentity(ctx context.Context, auth Authz, verifier ReceiptVerifier, identity LogicalIdentity, entry Entry, receiptDigest string, receiptBytes []byte) error {
	if err := identity.Validate(); err != nil {
		return err
	}
	if err := auth.Authorize(identity); err != nil {
		return err
	}
	if err := entry.Validate(); err != nil {
		return err
	}
	if !sha256RE.MatchString(receiptDigest) || (receiptDigest != entry.EventReceiptDigest && receiptDigest != entry.PayloadReceiptDigest) {
		return fmt.Errorf("%w: receipt digest is not one named by the entry", ErrCorrupt)
	}
	if sha256Sum(receiptBytes) != receiptDigest {
		return fmt.Errorf("%w: receipt bytes do not hash to %s", ErrCorrupt, receiptDigest)
	}
	if verifier == nil {
		return fmt.Errorf("%w: a receipt verifier is required", ErrForbidden)
	}
	if err := verifier.VerifyHistoryReceipt(ctx, entry, receiptBytes); err != nil {
		return fmt.Errorf("%w: receipt verification: %v", ErrCorrupt, err)
	}
	return c.insertEntry(ctx, identity, entry)
}

// RecordEntryWithReceipts verifies both the event pin receipt and the payload
// pin receipt before storing one entry. A catalog never records an entry from
// only one unverified half: both digests and both signatures must verify.
func (c *Catalog) RecordEntryWithReceipts(ctx context.Context, auth Authz, verifier ReceiptVerifier, identity LogicalIdentity, entry Entry, eventReceiptJSON, payloadReceiptJSON []byte) error {
	if err := identity.Validate(); err != nil {
		return err
	}
	if err := auth.Authorize(identity); err != nil {
		return err
	}
	if err := entry.Validate(); err != nil {
		return err
	}
	if verifier == nil {
		return fmt.Errorf("%w: a receipt verifier is required", ErrForbidden)
	}
	if sha256Sum(eventReceiptJSON) != entry.EventReceiptDigest {
		return fmt.Errorf("%w: event receipt bytes do not hash to entry digest", ErrCorrupt)
	}
	if sha256Sum(payloadReceiptJSON) != entry.PayloadReceiptDigest {
		return fmt.Errorf("%w: payload receipt bytes do not hash to entry digest", ErrCorrupt)
	}
	if err := verifier.VerifyHistoryReceipt(ctx, entry, eventReceiptJSON); err != nil {
		return fmt.Errorf("%w: event receipt verification: %v", ErrCorrupt, err)
	}
	if err := verifier.VerifyHistoryReceipt(ctx, entry, payloadReceiptJSON); err != nil {
		return fmt.Errorf("%w: payload receipt verification: %v", ErrCorrupt, err)
	}
	return c.insertEntry(ctx, identity, entry)
}

func (c *Catalog) insertEntry(ctx context.Context, identity LogicalIdentity, entry Entry) error {
	identityJSON, err := json.Marshal(identity)
	if err != nil {
		return err
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existing Entry
	var existingIdentity string
	err = tx.QueryRowContext(ctx, `SELECT identity_json, tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle FROM history_catalog_entries WHERE identity_key=? AND (canonical_id=? OR (tape_seq=? AND op_index=?)) LIMIT 1`,
		identity.Key(), entry.CanonicalID, entry.Ordinal.TapeSeq, entry.Ordinal.OpIndex).Scan(&existingIdentity, &existing.Ordinal.TapeSeq, &existing.Ordinal.OpIndex, &existing.LogicalSeq, &existing.StreamSeq, &existing.CanonicalID, &existing.EventID, &existing.EventKind, &existing.EventDigest, &existing.PayloadDigest, &existing.EventReceiptDigest, &existing.PayloadReceiptDigest, &existing.ContentSHA256, &existing.PrivacyClass, &existing.OpaqueHandle)
	if err == nil {
		if existing == entry && existingIdentity == string(identityJSON) {
			return nil
		}
		return fmt.Errorf("%w: %s at %d:%d", ErrConflict, entry.CanonicalID, entry.Ordinal.TapeSeq, entry.Ordinal.OpIndex)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("history catalog: lookup existing: %w", err)
	}
	if err := ensureStreamOwnerTx(ctx, tx, identity); err != nil {
		return err
	}
	recorded := entry.RecordedAt.UTC()
	if recorded.IsZero() {
		recorded = time.Now().UTC()
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_entries
		(identity_key, identity_json, tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle, recorded_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		identity.Key(), string(identityJSON), entry.Ordinal.TapeSeq, entry.Ordinal.OpIndex, entry.LogicalSeq, entry.StreamSeq, entry.CanonicalID, entry.EventID, entry.EventKind, entry.EventDigest, entry.PayloadDigest, entry.EventReceiptDigest, entry.PayloadReceiptDigest, entry.ContentSHA256, entry.PrivacyClass, entry.OpaqueHandle, recorded.Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("history catalog: insert entry: %w", err)
	}
	return tx.Commit()
}

func ensureStreamOwnerTx(ctx context.Context, tx *sql.Tx, identity LogicalIdentity) error {
	var computer, owner string
	err := tx.QueryRowContext(ctx, `SELECT computer_id, owner_id FROM history_catalog_streams WHERE kind=? AND schema=? AND stream_key=?`,
		identity.Kind, identity.Schema, identity.StreamKey).Scan(&computer, &owner)
	if err == nil {
		if owner != identity.OwnerID || computer != identity.ComputerID {
			return fmt.Errorf("%w: stream belongs to another owner or computer", ErrForbidden)
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("history catalog: stream owner lookup: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_streams(kind, schema, stream_key, computer_id, owner_id) VALUES (?,?,?,?,?)`,
		identity.Kind, identity.Schema, identity.StreamKey, identity.ComputerID, identity.OwnerID); err != nil {
		return fmt.Errorf("history catalog: record stream owner: %w", err)
	}
	return nil
}

func (c *Catalog) authorizeStreamOwner(ctx context.Context, identity LogicalIdentity) error {
	var computer, owner string
	err := c.db.QueryRowContext(ctx, `SELECT computer_id, owner_id FROM history_catalog_streams WHERE kind=? AND schema=? AND stream_key=?`,
		identity.Kind, identity.Schema, identity.StreamKey).Scan(&computer, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("history catalog: stream owner lookup: %w", err)
	}
	if owner != identity.OwnerID || computer != identity.ComputerID {
		return fmt.Errorf("%w: stream belongs to another owner or computer", ErrForbidden)
	}
	return nil
}

func sha256Sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// RecordCoverage adds a verified contiguous coverage range. Adjacent or
// overlapping ranges for the same identity are merged into one contiguous
// range; a gap is never filled in. The through-head marker only moves
// forward; a lower head cannot weaken an existing verified coverage.
func (c *Catalog) RecordCoverage(ctx context.Context, auth Authz, cov Coverage) error {
	if err := cov.Validate(); err != nil {
		return err
	}
	if err := auth.Authorize(cov.Identity); err != nil {
		return err
	}
	identityJSON, err := json.Marshal(cov.Identity)
	if err != nil {
		return err
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureStreamOwnerTx(ctx, tx, cov.Identity); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT from_tape_seq, to_tape_seq, through_head_sequence, through_head_digest, start_receipt_digest, end_receipt_digest, verified FROM history_catalog_coverage WHERE identity_key=? ORDER BY from_tape_seq`, cov.Identity.Key())
	if err != nil {
		return err
	}
	type interval struct {
		from, to, head uint64
		headDigest     string
		start, end     string
		verified       bool
	}
	var existing []interval
	for rows.Next() {
		var iv interval
		var verified int
		if err := rows.Scan(&iv.from, &iv.to, &iv.head, &iv.headDigest, &iv.start, &iv.end, &verified); err != nil {
			rows.Close()
			return err
		}
		iv.verified = verified != 0
		existing = append(existing, iv)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	// Refuse a range that contradicts an existing verified head marker.
	for _, iv := range existing {
		if iv.verified && iv.head == cov.ThroughHeadSequence && iv.headDigest != cov.ThroughHeadDigest {
			return fmt.Errorf("%w: conflicting head digest for sequence %d", ErrConflict, cov.ThroughHeadSequence)
		}
		if iv.verified && iv.head > cov.ThroughHeadSequence {
			return fmt.Errorf("%w: coverage head %d would move backwards below %d", ErrConflict, cov.ThroughHeadSequence, iv.head)
		}
	}
	// Merge if adjacent/overlap. from/to are tape sequences; adjacent means
	// no missing sequence (prev.to+1 >= next.from).
	mergedFrom, mergedTo := cov.FromTapeSeq, cov.ToTapeSeq
	mergedHead, mergedHeadDigest := cov.ThroughHeadSequence, cov.ThroughHeadDigest
	mergedStart, mergedEnd := cov.StartReceiptDigest, cov.EndReceiptDigest
	merge := func(iv interval) {
		if iv.from < mergedFrom {
			mergedFrom = iv.from
			mergedStart = iv.start
		}
		if iv.to > mergedTo {
			mergedTo = iv.to
			if iv.end != "" {
				mergedEnd = iv.end
			}
		}
		if iv.head > mergedHead {
			mergedHead = iv.head
			mergedHeadDigest = iv.headDigest
		}
	}
	absorbed := map[uint64]bool{}
	for _, iv := range existing {
		if iv.from <= mergedTo+1 && iv.to+1 >= mergedFrom {
			merge(iv)
			absorbed[iv.from] = true
		}
	}
	// Re-run merge for any interval newly connected by extension.
	changed := true
	for changed {
		changed = false
		for _, iv := range existing {
			if absorbed[iv.from] {
				continue
			}
			if iv.from <= mergedTo+1 && iv.to+1 >= mergedFrom {
				merge(iv)
				absorbed[iv.from] = true
				changed = true
			}
		}
	}
	for from := range absorbed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_catalog_coverage WHERE identity_key=? AND from_tape_seq=?`, cov.Identity.Key(), from); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_coverage
		(identity_key, identity_json, from_tape_seq, to_tape_seq, through_head_sequence, through_head_digest, start_receipt_digest, end_receipt_digest, verified)
		VALUES (?,?,?,?,?,?,?,?,1)
		ON CONFLICT(identity_key, from_tape_seq) DO UPDATE SET
		  to_tape_seq=excluded.to_tape_seq,
		  through_head_sequence=excluded.through_head_sequence,
		  through_head_digest=excluded.through_head_digest,
		  start_receipt_digest=excluded.start_receipt_digest,
		  end_receipt_digest=excluded.end_receipt_digest,
		  verified=excluded.verified`,
		cov.Identity.Key(), string(identityJSON), mergedFrom, mergedTo, mergedHead, mergedHeadDigest, mergedStart, mergedEnd); err != nil {
		return fmt.Errorf("history catalog: record coverage: %w", err)
	}
	return tx.Commit()
}

// CoverageStatus reports whether the identity has contiguous verified
// coverage from sequence 1 through head and up to throughHead. A missing
// range, gap, unverified interval, mismatched digest or insufficient head
// returns ErrIncomplete.
func (c *Catalog) CoverageStatus(ctx context.Context, auth Authz, identity LogicalIdentity, throughHead uint64, headDigest string) error {
	if err := identity.Validate(); err != nil {
		return err
	}
	if err := auth.Authorize(identity); err != nil {
		return err
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return err
	}
	if throughHead == 0 {
		return fmt.Errorf("%w: head must be positive", ErrIncomplete)
	}
	rows, err := c.db.QueryContext(ctx, `SELECT from_tape_seq, to_tape_seq, through_head_sequence, through_head_digest, verified FROM history_catalog_coverage WHERE identity_key=? AND verified=1 ORDER BY from_tape_seq`, identity.Key())
	if err != nil {
		return fmt.Errorf("history catalog: read coverage: %w", err)
	}
	defer rows.Close()
	next := uint64(1)
	coveredHead := uint64(0)
	var seenHeadDigest string
	for rows.Next() {
		var from, to, head uint64
		var hd string
		var verified int
		if err := rows.Scan(&from, &to, &head, &hd, &verified); err != nil {
			return err
		}
		if verified == 0 {
			continue
		}
		if from > throughHead {
			break
		}
		if from > next {
			return fmt.Errorf("%w: gap at tape sequence %d", ErrIncomplete, next)
		}
		if to+1 > next {
			next = to + 1
		}
		if next > throughHead+1 {
			next = throughHead + 1
		}
		if head > coveredHead {
			coveredHead = head
			seenHeadDigest = hd
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if next <= throughHead {
		return fmt.Errorf("%w: missing coverage from tape sequence %d through %d", ErrIncomplete, next, throughHead)
	}
	if coveredHead < throughHead {
		return fmt.Errorf("%w: verified coverage reaches head %d, requested %d", ErrIncomplete, coveredHead, throughHead)
	}
	if headDigest != "" && seenHeadDigest != headDigest {
		return fmt.Errorf("%w: verified head digest does not match requested %s", ErrIncomplete, headDigest)
	}
	return nil
}

// EntryAt returns the entry at an op ordinal when coverage is complete
// through head. If the ordinal is absent inside verified coverage, ErrAbsent
// is returned (distinct from ErrIncomplete and ErrForbidden).
func (c *Catalog) EntryAt(ctx context.Context, auth Authz, identity LogicalIdentity, ordinal OpOrdinal, throughHead uint64, headDigest string) (Entry, error) {
	if err := identity.Validate(); err != nil {
		return Entry{}, err
	}
	if err := auth.Authorize(identity); err != nil {
		return Entry{}, err
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return Entry{}, err
	}
	if err := c.CoverageStatus(ctx, auth, identity, throughHead, headDigest); err != nil {
		return Entry{}, err
	}
	if ordinal.TapeSeq > throughHead {
		return Entry{}, fmt.Errorf("%w: ordinal beyond requested head", ErrAbsent)
	}
	var e Entry
	err := c.db.QueryRowContext(ctx, `SELECT tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle FROM history_catalog_entries WHERE identity_key=? AND tape_seq=? AND op_index=?`,
		identity.Key(), ordinal.TapeSeq, ordinal.OpIndex).Scan(&e.Ordinal.TapeSeq, &e.Ordinal.OpIndex, &e.LogicalSeq, &e.StreamSeq, &e.CanonicalID, &e.EventID, &e.EventKind, &e.EventDigest, &e.PayloadDigest, &e.EventReceiptDigest, &e.PayloadReceiptDigest, &e.ContentSHA256, &e.PrivacyClass, &e.OpaqueHandle)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, fmt.Errorf("%w: no entry at %d:%d", ErrAbsent, ordinal.TapeSeq, ordinal.OpIndex)
	}
	if err != nil {
		return Entry{}, fmt.Errorf("history catalog: entry lookup: %w", err)
	}
	return e, nil
}

// Page is one bounded page of verified-coverage entries ordered by logical
// sequence (then op ordinal). More says another entry exists past Limit.
type Page struct {
	Entries []Entry
	More    bool
}

// LookupPage returns entries with logical sequence > afterSeq for a verified
// coverage through head, bounded by limit (capped at DefaultPageMax). A
// short page inside verified coverage is a proven absence of more entries in
// the requested window, not an incomplete read.
func (c *Catalog) LookupPage(ctx context.Context, auth Authz, identity LogicalIdentity, afterSeq int64, limit int, throughHead uint64, headDigest string) (Page, error) {
	if err := identity.Validate(); err != nil {
		return Page{}, err
	}
	if err := auth.Authorize(identity); err != nil {
		return Page{}, err
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > DefaultPageMax {
		limit = DefaultPageMax
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return Page{}, err
	}
	if err := c.CoverageStatus(ctx, auth, identity, throughHead, headDigest); err != nil {
		return Page{}, err
	}
	rows, err := c.db.QueryContext(ctx, `SELECT tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle
		FROM history_catalog_entries WHERE identity_key=? AND logical_seq > ? AND tape_seq <= ?
		ORDER BY logical_seq ASC, stream_seq ASC, tape_seq ASC, op_index ASC LIMIT ?`, identity.Key(), afterSeq, throughHead, limit+1)
	if err != nil {
		return Page{}, fmt.Errorf("history catalog: page query: %w", err)
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.Ordinal.TapeSeq, &e.Ordinal.OpIndex, &e.LogicalSeq, &e.StreamSeq, &e.CanonicalID, &e.EventID, &e.EventKind, &e.EventDigest, &e.PayloadDigest, &e.EventReceiptDigest, &e.PayloadReceiptDigest, &e.ContentSHA256, &e.PrivacyClass, &e.OpaqueHandle); err != nil {
			return Page{}, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	if out == nil {
		out = []Entry{}
	}
	return Page{Entries: out, More: more}, nil
}

// SignedRecord is one entry with its receipt bytes for rebuild.
type SignedRecord struct {
	Identity           LogicalIdentity `json:"identity"`
	Entry              Entry           `json:"entry"`
	ReceiptDigest      string          `json:"receipt_digest,omitempty"`
	ReceiptBytes       []byte          `json:"receipt_bytes,omitempty"`
	EventReceiptJSON   []byte          `json:"event_receipt_json,omitempty"`
	PayloadReceiptJSON []byte          `json:"payload_receipt_json,omitempty"`
}

// Rebuild recreates a lost guest catalog at path from signed records. Every
// receipt is verified before any record is written; the new catalog is built
// in a sibling temporary file and renamed into place only after all records
// and coverage verify. Existing path is refused unless lost is true, in
// which case it must not exist (no silent overwrite of a live catalog).
func Rebuild(ctx context.Context, path string, verifier ReceiptVerifier, records []SignedRecord, coverages []Coverage, lost bool) (*Catalog, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("history catalog: path is required")
	}
	if verifier == nil {
		return nil, fmt.Errorf("%w: a receipt verifier is required", ErrForbidden)
	}
	if _, err := os.Stat(path); err == nil {
		if !lost {
			return nil, fmt.Errorf("history catalog: rebuild refuses to overwrite existing catalog %s", path)
		}
		return nil, fmt.Errorf("history catalog: lost rebuild refuses an existing catalog %s; remove only a proven lost index after evidence", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	tmp := path + ".rebuild.tmp"
	_ = os.Remove(tmp)
	cat, err := Open(tmp)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = cat.Close()
			_ = os.Remove(tmp)
			_ = os.Remove(tmp + "-wal")
			_ = os.Remove(tmp + "-shm")
		}
	}()
	rebuildAuth := func(i LogicalIdentity) Authz {
		return Authz{ComputerID: i.ComputerID, OwnerID: i.OwnerID, Capability: CapabilityRead}
	}
	for _, rec := range records {
		if len(rec.EventReceiptJSON) > 0 || len(rec.PayloadReceiptJSON) > 0 {
			if err := cat.RecordEntryWithReceipts(ctx, rebuildAuth(rec.Identity), verifier, rec.Identity, rec.Entry, rec.EventReceiptJSON, rec.PayloadReceiptJSON); err != nil {
				return nil, fmt.Errorf("history catalog: rebuild record: %w", err)
			}
			continue
		}
		if err := cat.RecordEntryForIdentity(ctx, rebuildAuth(rec.Identity), verifier, rec.Identity, rec.Entry, rec.ReceiptDigest, rec.ReceiptBytes); err != nil {
			return nil, fmt.Errorf("history catalog: rebuild record: %w", err)
		}
	}
	for _, cov := range coverages {
		if err := cat.RecordCoverage(ctx, rebuildAuth(cov.Identity), cov); err != nil {
			return nil, fmt.Errorf("history catalog: rebuild coverage: %w", err)
		}
	}
	if err := cat.Close(); err != nil {
		return nil, err
	}
	_ = os.Remove(tmp + "-wal")
	_ = os.Remove(tmp + "-shm")
	if err := os.Rename(tmp, path); err != nil {
		return nil, fmt.Errorf("history catalog: install rebuilt catalog: %w", err)
	}
	ok = true
	return Open(path)
}

// CoverageRows returns the stored coverage rows for one identity (guest-local
// inspection and tests).
func (c *Catalog) CoverageRows(ctx context.Context, identity LogicalIdentity) ([]Coverage, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT from_tape_seq, to_tape_seq, through_head_sequence, through_head_digest, start_receipt_digest, end_receipt_digest, verified FROM history_catalog_coverage WHERE identity_key=? ORDER BY from_tape_seq`, identity.Key())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Coverage
	for rows.Next() {
		cov := Coverage{Identity: identity}
		var verified int
		if err := rows.Scan(&cov.FromTapeSeq, &cov.ToTapeSeq, &cov.ThroughHeadSequence, &cov.ThroughHeadDigest, &cov.StartReceiptDigest, &cov.EndReceiptDigest, &verified); err != nil {
			return nil, err
		}
		cov.Verified = verified != 0
		out = append(out, cov)
	}
	return out, rows.Err()
}

// EntryCount returns the number of stored entries for one identity.
func (c *Catalog) EntryCount(ctx context.Context, identity LogicalIdentity) (int, error) {
	var n int
	if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_catalog_entries WHERE identity_key=?`, identity.Key()).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
