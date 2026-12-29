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
	"encoding/base64"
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
	SchemaName          = "choir.guest-history-catalog.v1"
	CapabilityRead      = "history.read"
	DefaultPageMax      = 2048
	maxHandleLength     = 128
	cursorSchemaMetaKey = "verified_cursor_schema"
	cursorSchemaVersion = "1"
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
	// Logical event metadata carried beside the tape projection entry. The
	// event id/kind here are the application event record's, distinct from
	// EventID/EventKind (the canonical computer event that carried the op).
	LogicalEventID  string    `json:"logical_event_id,omitempty"`
	LogicalKind     string    `json:"logical_kind,omitempty"`
	TrajectoryID    string    `json:"trajectory_id,omitempty"`
	EventTimestamp  time.Time `json:"event_timestamp,omitempty"`
	ObjectUpdatedAt time.Time `json:"object_updated_at,omitempty"`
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
// with path vocabulary excluded for unstructured legacy identifiers.
func ValidOpaqueHandle(h string) bool {
	if len(h) < 16 || len(h) > maxHandleLength || !handleRE.MatchString(h) {
		return false
	}
	// A versioned record token carries arbitrary binary data. Incidental
	// letter sequences in its encoded digest have no path semantics.
	if len(h) == 44 {
		if raw, err := base64.RawURLEncoding.DecodeString(h); err == nil && len(raw) == 33 && raw[0] == 1 {
			return true
		}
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
  computer_id TEXT NOT NULL DEFAULT '',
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
  logical_event_id TEXT NOT NULL DEFAULT '',
  logical_kind TEXT NOT NULL DEFAULT '',
  trajectory_id TEXT NOT NULL DEFAULT '',
  event_timestamp_unix_nano INTEGER NOT NULL DEFAULT 0,
  object_updated_at_unix_nano INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (identity_key, tape_seq, op_index),
  UNIQUE (identity_key, canonical_id)
);
CREATE INDEX IF NOT EXISTS idx_history_catalog_entries_seq ON history_catalog_entries(identity_key, logical_seq, stream_seq, tape_seq, op_index);
CREATE INDEX IF NOT EXISTS idx_history_catalog_entries_kind ON history_catalog_entries(identity_key, logical_kind, event_timestamp_unix_nano, logical_event_id);
CREATE INDEX IF NOT EXISTS idx_history_catalog_entries_stream ON history_catalog_entries(identity_key, stream_seq, logical_seq, tape_seq, op_index);
CREATE TABLE IF NOT EXISTS history_catalog_tape_steps (
  computer_id TEXT NOT NULL,
  tape_seq INTEGER NOT NULL,
  event_id TEXT NOT NULL,
  event_digest TEXT NOT NULL,
  previous_head TEXT NOT NULL,
  event_kind TEXT NOT NULL,
  privacy_class TEXT NOT NULL,
  payload_digest TEXT NOT NULL,
  event_head_receipt_digest TEXT NOT NULL,
  event_pin_receipt_digest TEXT NOT NULL,
  payload_pin_receipt_digest TEXT NOT NULL,
  op_count INTEGER NOT NULL,
  unreadable INTEGER NOT NULL DEFAULT 0,
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (computer_id, tape_seq)
);
CREATE INDEX IF NOT EXISTS idx_history_catalog_tape_steps_unreadable ON history_catalog_tape_steps(computer_id, tape_seq) WHERE unreadable=1;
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
CREATE TABLE IF NOT EXISTS history_catalog_verified_cursors (
  computer_id TEXT PRIMARY KEY,
  tape_seq INTEGER NOT NULL,
  event_digest TEXT NOT NULL,
  unreadable_count INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS history_catalog_run_memory (
  computer_id TEXT NOT NULL,
  entry_id TEXT NOT NULL,
  run_id TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  agent_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  seq INTEGER NOT NULL,
  created_at_ns INTEGER NOT NULL,
  tape_seq INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  entry_index INTEGER NOT NULL,
  entry_sha256 TEXT NOT NULL,
  event_id TEXT NOT NULL,
  event_kind TEXT NOT NULL,
  event_digest TEXT NOT NULL,
  payload_digest TEXT NOT NULL,
  event_receipt_digest TEXT NOT NULL,
  payload_receipt_digest TEXT NOT NULL,
  privacy_class TEXT NOT NULL,
  opaque_handle TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (computer_id, tape_seq, op_index, entry_index),
  UNIQUE (computer_id, entry_id)
);
CREATE INDEX IF NOT EXISTS idx_history_catalog_run_memory_run ON history_catalog_run_memory(computer_id, owner_id, run_id, seq, tape_seq, op_index, entry_index);
CREATE INDEX IF NOT EXISTS idx_history_catalog_run_memory_agent ON history_catalog_run_memory(computer_id, owner_id, agent_id, created_at_ns, seq, tape_seq, op_index, entry_index);
CREATE TABLE IF NOT EXISTS history_catalog_run_memory_retires (
  computer_id TEXT NOT NULL,
  tape_seq INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  run_id TEXT NOT NULL,
  keep_kinds_json TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (computer_id, tape_seq, op_index, run_id)
);
CREATE INDEX IF NOT EXISTS idx_history_catalog_run_memory_retires_run ON history_catalog_run_memory_retires(computer_id, run_id, tape_seq, op_index);
CREATE TABLE IF NOT EXISTS history_catalog_run_memory_retire_keeps (
  computer_id TEXT NOT NULL,
  tape_seq INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  kind TEXT NOT NULL,
  PRIMARY KEY (computer_id, tape_seq, op_index, kind)
);
CREATE TABLE IF NOT EXISTS history_catalog_run_records (
  computer_id TEXT NOT NULL,
  canonical_id TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  metadata_agent_id TEXT NOT NULL,
  run_id TEXT NOT NULL DEFAULT '',
  tape_seq INTEGER NOT NULL,
  op_index INTEGER NOT NULL,
  content_sha256 TEXT NOT NULL,
  object_updated_at_ns INTEGER NOT NULL,
  tombstone INTEGER NOT NULL DEFAULT 0,
  event_id TEXT NOT NULL,
  event_kind TEXT NOT NULL,
  event_digest TEXT NOT NULL,
  payload_digest TEXT NOT NULL,
  event_receipt_digest TEXT NOT NULL,
  payload_receipt_digest TEXT NOT NULL,
  privacy_class TEXT NOT NULL,
  opaque_handle TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (computer_id, canonical_id, tape_seq, op_index)
);
CREATE INDEX IF NOT EXISTS idx_history_catalog_run_records_stream ON history_catalog_run_records(computer_id, owner_id, metadata_agent_id, tape_seq, op_index);
`

// catalogTriggersDDL invalidates the durable verified cursor whenever any
// underlying tape step or catalog entry changes outside RecordBatch (a raw
// mutation, a partial restore or a replacement). RecordBatch restores the
// cursor in the same transaction after its own inserts.
const catalogTriggersDDL = `
CREATE TRIGGER IF NOT EXISTS history_catalog_steps_invalidate_insert
AFTER INSERT ON history_catalog_tape_steps
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = NEW.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_steps_invalidate_update
AFTER UPDATE ON history_catalog_tape_steps
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id IN (OLD.computer_id, NEW.computer_id);
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_steps_invalidate_delete
AFTER DELETE ON history_catalog_tape_steps
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = OLD.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_entries_invalidate_insert
AFTER INSERT ON history_catalog_entries
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = NEW.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_entries_invalidate_update
AFTER UPDATE ON history_catalog_entries
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id IN (OLD.computer_id, NEW.computer_id);
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_entries_invalidate_delete
AFTER DELETE ON history_catalog_entries
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = OLD.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_invalidate_insert
AFTER INSERT ON history_catalog_run_memory
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = NEW.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_invalidate_update
AFTER UPDATE ON history_catalog_run_memory
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id IN (OLD.computer_id, NEW.computer_id);
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_invalidate_delete
AFTER DELETE ON history_catalog_run_memory
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = OLD.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_retires_invalidate_insert
AFTER INSERT ON history_catalog_run_memory_retires
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = NEW.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_retires_invalidate_update
AFTER UPDATE ON history_catalog_run_memory_retires
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id IN (OLD.computer_id, NEW.computer_id);
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_retires_invalidate_delete
AFTER DELETE ON history_catalog_run_memory_retires
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = OLD.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_keep_invalidate_insert
AFTER INSERT ON history_catalog_run_memory_retire_keeps
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = NEW.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_keep_invalidate_update
AFTER UPDATE ON history_catalog_run_memory_retire_keeps
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id IN (OLD.computer_id, NEW.computer_id);
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_memory_keep_invalidate_delete
AFTER DELETE ON history_catalog_run_memory_retire_keeps
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = OLD.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_records_invalidate_insert
AFTER INSERT ON history_catalog_run_records
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = NEW.computer_id;
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_records_invalidate_update
AFTER UPDATE ON history_catalog_run_records
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id IN (OLD.computer_id, NEW.computer_id);
END;
CREATE TRIGGER IF NOT EXISTS history_catalog_run_records_invalidate_delete
AFTER DELETE ON history_catalog_run_records
BEGIN
  DELETE FROM history_catalog_verified_cursors WHERE computer_id = OLD.computer_id;
END;
`

const cursorSelectSQL = `SELECT tape_seq, event_digest, unreadable_count FROM history_catalog_verified_cursors WHERE computer_id=?`

const stepSelectSQL = `SELECT computer_id, tape_seq, event_id, event_digest, previous_head, event_kind, privacy_class, payload_digest, event_head_receipt_digest, event_pin_receipt_digest, payload_pin_receipt_digest, op_count, unreadable FROM history_catalog_tape_steps WHERE computer_id=? AND tape_seq=?`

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
	// Validate existing markers before changing journal mode or installing DDL.
	var objects, preRunMemoryTable, preRunRecordTable int
	err = db.QueryRow("SELECT count(*),count(CASE WHEN type='table' AND name='history_catalog_run_memory' THEN 1 END),count(CASE WHEN type='table' AND name='history_catalog_run_records' THEN 1 END) FROM sqlite_master WHERE name NOT GLOB 'sqlite_*'").Scan(&objects, &preRunMemoryTable, &preRunRecordTable)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: inspect schema: %w", err)
	}
	if objects > 0 {
		var marker string
		if err := db.QueryRow("SELECT value FROM history_catalog_meta WHERE key='schema'").Scan(&marker); err != nil || marker != SchemaName {
			db.Close()
			return nil, fmt.Errorf("%w: missing or unsupported history schema %q", ErrCorrupt, marker)
		}
		for _, feature := range []string{"run_memory_schema", "run_record_schema"} {
			err := db.QueryRow("SELECT value FROM history_catalog_meta WHERE key=?", feature).Scan(&marker)
			if err != sql.ErrNoRows && (err != nil || marker != "1") {
				db.Close()
				return nil, fmt.Errorf("%w: unsupported %s", ErrCorrupt, feature)
			}
		}
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: pragma: %w", err)
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		return nil, err
	}
	if _, err = tx.Exec(catalogDDL); err == nil {
		if objects == 0 {
			_, err = tx.Exec("INSERT INTO history_catalog_meta(key,value) VALUES ('schema',?),('run_memory_schema','1'),('run_record_schema','1')", SchemaName)
		} else {
			if preRunMemoryTable == 0 {
				// Legacy steps cannot establish complete memory coverage until rebuilt.
				_, err = tx.Exec("DELETE FROM history_catalog_meta WHERE key='run_memory_schema'")
			}
			if err == nil && preRunRecordTable == 0 {
				_, err = tx.Exec("DELETE FROM history_catalog_meta WHERE key='run_record_schema'")
			}
		}
	}
	if err != nil {
		tx.Rollback()
		db.Close()
		return nil, fmt.Errorf("history catalog: initialize: %w", err)
	}
	if err = tx.Commit(); err != nil {
		db.Close()
		return nil, err
	}
	for _, col := range []struct{ name, decl string }{
		{"computer_id", "TEXT NOT NULL DEFAULT ''"},
		{"logical_event_id", "TEXT NOT NULL DEFAULT ''"},
		{"logical_kind", "TEXT NOT NULL DEFAULT ''"},
		{"trajectory_id", "TEXT NOT NULL DEFAULT ''"},
		{"event_timestamp_unix_nano", "INTEGER NOT NULL DEFAULT 0"},
		{"object_updated_at_unix_nano", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := ensureColumn(db, "history_catalog_entries", col.name, col.decl); err != nil {
			db.Close()
			return nil, fmt.Errorf("history catalog: schema column %s: %w", col.name, err)
		}
	}
	if err := fillEntryComputerIDs(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: fill entry computer ids: %w", err)
	}
	if _, err := db.Exec(catalogTriggersDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("history catalog: triggers: %w", err)
	}
	if err := validateAndInitializeVerifiedCursors(db); err != nil {
		db.Close()
		return nil, err
	}
	c := &Catalog{db: db, path: path}
	return c, nil
}

func (c *Catalog) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}

type verifiedCursor struct {
	Sequence        uint64
	EventDigest     string
	UnreadableCount int
}

// fillEntryComputerIDs backfills the computer id column on catalogs created
// before it existed so entry mutation triggers can invalidate the right
// verified cursor. It runs before the triggers are installed.
func fillEntryComputerIDs(db *sql.DB) error {
	rows, err := db.Query(`SELECT rowid, identity_json FROM history_catalog_entries WHERE computer_id=''`)
	if err != nil {
		return err
	}
	type pending struct {
		rowid int64
		id    string
	}
	var fix []pending
	for rows.Next() {
		var rowid int64
		var raw string
		if err := rows.Scan(&rowid, &raw); err != nil {
			rows.Close()
			return err
		}
		var ident LogicalIdentity
		if err := json.Unmarshal([]byte(raw), &ident); err != nil || strings.TrimSpace(ident.ComputerID) == "" {
			rows.Close()
			return fmt.Errorf("%w: entry row %d has an invalid identity", ErrCorrupt, rowid)
		}
		fix = append(fix, pending{rowid: rowid, id: ident.ComputerID})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, p := range fix {
		if _, err := db.Exec(`UPDATE history_catalog_entries SET computer_id=? WHERE rowid=?`, p.id, p.rowid); err != nil {
			return err
		}
	}
	return nil
}

// validateAndInitializeVerifiedCursors scans the tape-step table once at open
// (and on a rebuild) to prove the stored durable cursor is exactly the
// contiguous verified prefix. A missing cursor on a catalog already marked
// with cursor schema is corruption (a step or entry was changed outside
// RecordBatch), never silently rebuilt. Catalogs created before the cursor
// schema are migrated once here.
func validateAndInitializeVerifiedCursors(db *sql.DB) error {
	var marker string
	markerErr := db.QueryRow(`SELECT value FROM history_catalog_meta WHERE key=?`, cursorSchemaMetaKey).Scan(&marker)
	hasMarker := markerErr == nil
	if markerErr != nil && !errors.Is(markerErr, sql.ErrNoRows) {
		return markerErr
	}
	if hasMarker && marker != cursorSchemaVersion {
		return fmt.Errorf("history catalog: unsupported verified cursor schema %q", marker)
	}
	stored := map[string]verifiedCursor{}
	cursorRows, err := db.Query(`SELECT computer_id, tape_seq, event_digest, unreadable_count FROM history_catalog_verified_cursors`)
	if err != nil {
		return err
	}
	for cursorRows.Next() {
		var id string
		var c verifiedCursor
		if err := cursorRows.Scan(&id, &c.Sequence, &c.EventDigest, &c.UnreadableCount); err != nil {
			cursorRows.Close()
			return err
		}
		stored[id] = c
	}
	if err := cursorRows.Err(); err != nil {
		cursorRows.Close()
		return err
	}
	if err := cursorRows.Close(); err != nil {
		return err
	}
	type expectedCursor struct {
		computer string
		cursor   verifiedCursor
	}
	var expected []expectedCursor
	stepRows, err := db.Query(`SELECT computer_id, tape_seq, event_id, event_digest, previous_head, event_kind, privacy_class, payload_digest, event_head_receipt_digest, event_pin_receipt_digest, payload_pin_receipt_digest, op_count, unreadable FROM history_catalog_tape_steps ORDER BY computer_id ASC, tape_seq ASC`)
	if err != nil {
		return err
	}
	var current string
	var lastSeq uint64
	var lastDigest string
	var unreadableCount int
	seen := map[string]bool{}
	flush := func() error {
		if current == "" {
			return nil
		}
		exp := verifiedCursor{Sequence: lastSeq, EventDigest: lastDigest, UnreadableCount: unreadableCount}
		seen[current] = true
		if got, ok := stored[current]; ok {
			if got != exp {
				return fmt.Errorf("%w: durable verified cursor for %s does not match step prefix", ErrCorrupt, current)
			}
			return nil
		}
		if hasMarker {
			return fmt.Errorf("%w: durable verified cursor is missing or invalidated for %s", ErrCorrupt, current)
		}
		expected = append(expected, expectedCursor{computer: current, cursor: exp})
		return nil
	}
	for stepRows.Next() {
		var s TapeStep
		var unreadable int
		if err := stepRows.Scan(&s.ComputerID, &s.Sequence, &s.EventID, &s.EventDigest, &s.PreviousHead, &s.EventKind, &s.PrivacyClass, &s.PayloadDigest, &s.EventHeadReceiptDigest, &s.EventPinReceiptDigest, &s.PayloadPinReceiptDigest, &s.OpCount, &unreadable); err != nil {
			stepRows.Close()
			return err
		}
		s.Unreadable = unreadable != 0
		if err := s.Validate(); err != nil {
			stepRows.Close()
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		if s.ComputerID != current {
			if err := flush(); err != nil {
				stepRows.Close()
				return err
			}
			current = s.ComputerID
			lastSeq, lastDigest, unreadableCount = 0, "", 0
		}
		if s.Sequence != lastSeq+1 {
			stepRows.Close()
			return fmt.Errorf("%w: tape step gap at %d after %d", ErrCorrupt, lastSeq+1, lastSeq)
		}
		if s.Sequence > 1 && s.PreviousHead != lastDigest {
			stepRows.Close()
			return fmt.Errorf("%w: tape step %d lineage does not match step %d", ErrCorrupt, s.Sequence, s.Sequence-1)
		}
		lastSeq = s.Sequence
		lastDigest = s.EventDigest
		if s.Unreadable {
			unreadableCount++
		}
	}
	if err := stepRows.Err(); err != nil {
		stepRows.Close()
		return err
	}
	if err := stepRows.Close(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	for id := range stored {
		if !seen[id] {
			return fmt.Errorf("%w: durable verified cursor exists without tape steps for %s", ErrCorrupt, id)
		}
	}
	if hasMarker {
		return nil
	}
	for _, exp := range expected {
		if _, err := db.Exec(`INSERT INTO history_catalog_verified_cursors (computer_id, tape_seq, event_digest, unreadable_count) VALUES (?,?,?,?) ON CONFLICT(computer_id) DO UPDATE SET tape_seq=excluded.tape_seq, event_digest=excluded.event_digest, unreadable_count=excluded.unreadable_count`,
			exp.computer, exp.cursor.Sequence, exp.cursor.EventDigest, exp.cursor.UnreadableCount); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`INSERT INTO history_catalog_meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, cursorSchemaMetaKey, cursorSchemaVersion); err != nil {
		return err
	}
	return nil
}

func readVerifiedCursorRow(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, computerID string) (verifiedCursor, bool, error) {
	var c verifiedCursor
	err := q.QueryRowContext(ctx, cursorSelectSQL, computerID).Scan(&c.Sequence, &c.EventDigest, &c.UnreadableCount)
	if errors.Is(err, sql.ErrNoRows) {
		return verifiedCursor{}, false, nil
	}
	if err != nil {
		return verifiedCursor{}, false, fmt.Errorf("history catalog: read verified cursor: %w", err)
	}
	if c.Sequence == 0 || c.UnreadableCount < 0 || !sha256RE.MatchString(c.EventDigest) {
		return verifiedCursor{}, false, fmt.Errorf("%w: durable verified cursor is malformed for %s", ErrCorrupt, computerID)
	}
	return c, true, nil
}

func (c *Catalog) stepAt(ctx context.Context, computerID string, sequence uint64) (TapeStep, bool, error) {
	var s TapeStep
	var unreadable int
	err := c.db.QueryRowContext(ctx, stepSelectSQL, computerID, sequence).Scan(&s.ComputerID, &s.Sequence, &s.EventID, &s.EventDigest, &s.PreviousHead, &s.EventKind, &s.PrivacyClass, &s.PayloadDigest, &s.EventHeadReceiptDigest, &s.EventPinReceiptDigest, &s.PayloadPinReceiptDigest, &s.OpCount, &unreadable)
	if errors.Is(err, sql.ErrNoRows) {
		return TapeStep{}, false, nil
	}
	if err != nil {
		return TapeStep{}, false, err
	}
	s.Unreadable = unreadable != 0
	return s, true, nil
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
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cursor, hasCursor, err := readVerifiedCursorRow(ctx, tx, identity.ComputerID)
	if err != nil {
		return err
	}
	if err := insertEntryTx(ctx, tx, identity, entry); err != nil {
		return err
	}
	// Entry mutation triggers conservatively invalidate the cursor; this API
	// write restores the same verified step cursor in its transaction, while
	// raw SQL mutation remains invalidated.
	if hasCursor {
		if err := writeVerifiedCursorTx(ctx, tx, identity.ComputerID, cursor); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func writeVerifiedCursorTx(ctx context.Context, tx *sql.Tx, computerID string, cursor verifiedCursor) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_verified_cursors (computer_id, tape_seq, event_digest, unreadable_count) VALUES (?,?,?,?) ON CONFLICT(computer_id) DO UPDATE SET tape_seq=excluded.tape_seq, event_digest=excluded.event_digest, unreadable_count=excluded.unreadable_count`,
		computerID, cursor.Sequence, cursor.EventDigest, cursor.UnreadableCount); err != nil {
		return fmt.Errorf("history catalog: update verified cursor: %w", err)
	}
	return nil
}

func normalizeEntryTimes(entry Entry) Entry {
	if entry.EventTimestamp.IsZero() {
		entry.EventTimestamp = time.Time{}
	} else {
		entry.EventTimestamp = entry.EventTimestamp.UTC()
	}
	if entry.ObjectUpdatedAt.IsZero() {
		entry.ObjectUpdatedAt = time.Time{}
	} else {
		entry.ObjectUpdatedAt = entry.ObjectUpdatedAt.UTC()
	}
	entry.RecordedAt = time.Time{}
	return entry
}

func insertEntryTx(ctx context.Context, tx *sql.Tx, identity LogicalIdentity, entry Entry) error {
	identityJSON, err := json.Marshal(identity)
	if err != nil {
		return err
	}
	var existing Entry
	var existingIdentity string
	var existingEventNanos, existingUpdatedNanos int64
	err = tx.QueryRowContext(ctx, `SELECT identity_json, tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle, logical_event_id, logical_kind, trajectory_id, event_timestamp_unix_nano, object_updated_at_unix_nano FROM history_catalog_entries WHERE identity_key=? AND (canonical_id=? OR (tape_seq=? AND op_index=?)) LIMIT 1`,
		identity.Key(), entry.CanonicalID, entry.Ordinal.TapeSeq, entry.Ordinal.OpIndex).Scan(&existingIdentity, &existing.Ordinal.TapeSeq, &existing.Ordinal.OpIndex, &existing.LogicalSeq, &existing.StreamSeq, &existing.CanonicalID, &existing.EventID, &existing.EventKind, &existing.EventDigest, &existing.PayloadDigest, &existing.EventReceiptDigest, &existing.PayloadReceiptDigest, &existing.ContentSHA256, &existing.PrivacyClass, &existing.OpaqueHandle, &existing.LogicalEventID, &existing.LogicalKind, &existing.TrajectoryID, &existingEventNanos, &existingUpdatedNanos)
	if existingEventNanos != 0 {
		existing.EventTimestamp = time.Unix(0, existingEventNanos).UTC()
	}
	if existingUpdatedNanos != 0 {
		existing.ObjectUpdatedAt = time.Unix(0, existingUpdatedNanos).UTC()
	}
	if err == nil {
		if normalizeEntryTimes(existing) == normalizeEntryTimes(entry) && existingIdentity == string(identityJSON) {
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
		(identity_key, identity_json, computer_id, tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle, recorded_at, logical_event_id, logical_kind, trajectory_id, event_timestamp_unix_nano, object_updated_at_unix_nano)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		identity.Key(), string(identityJSON), identity.ComputerID, entry.Ordinal.TapeSeq, entry.Ordinal.OpIndex, entry.LogicalSeq, entry.StreamSeq, entry.CanonicalID, entry.EventID, entry.EventKind, entry.EventDigest, entry.PayloadDigest, entry.EventReceiptDigest, entry.PayloadReceiptDigest, entry.ContentSHA256, entry.PrivacyClass, entry.OpaqueHandle, recorded.Format(time.RFC3339Nano), entry.LogicalEventID, entry.LogicalKind, entry.TrajectoryID, nanosOrZero(entry.EventTimestamp), nanosOrZero(entry.ObjectUpdatedAt)); err != nil {
		return fmt.Errorf("history catalog: insert entry: %w", err)
	}
	return nil
}

func ensureColumn(db *sql.DB, table, column, decl string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + decl)
	return err
}

// TapeStep is one verified canonical tape event in the computer's history,
// including its exact lineage and how many projection ops it carried. A step
// is recorded only after the event head receipt and (for a projection batch)
// both pin receipts verified. Empty batches and batches with no matching
// stream rows still record a step, so contiguous coverage proves there is no
// unseen row between two entries.
type TapeStep struct {
	ComputerID              string    `json:"computer_id"`
	Sequence                uint64    `json:"tape_seq"`
	EventID                 string    `json:"event_id"`
	EventDigest             string    `json:"event_digest"`
	PreviousHead            string    `json:"previous_head"`
	EventKind               string    `json:"event_kind"`
	PrivacyClass            string    `json:"privacy_class"`
	PayloadDigest           string    `json:"payload_digest"`
	EventHeadReceiptDigest  string    `json:"event_head_receipt_digest"`
	EventPinReceiptDigest   string    `json:"event_pin_receipt_digest,omitempty"`
	PayloadPinReceiptDigest string    `json:"payload_pin_receipt_digest,omitempty"`
	OpCount                 int       `json:"op_count"`
	Unreadable              bool      `json:"unreadable,omitempty"`
	RecordedAt              time.Time `json:"recorded_at,omitempty"`
}

var zeroHead = strings.Repeat("0", 64)

func (s TapeStep) Validate() error {
	if strings.TrimSpace(s.ComputerID) == "" || strings.TrimSpace(s.EventID) == "" || !identRE.MatchString(s.EventKind) {
		return errors.New("history catalog: tape step computer, event id and kind are required")
	}
	if s.Sequence == 0 {
		return errors.New("history catalog: tape step sequence must be positive")
	}
	for name, v := range map[string]string{
		"event_digest": s.EventDigest, "previous_head": s.PreviousHead, "payload_digest": s.PayloadDigest,
		"event_head_receipt_digest": s.EventHeadReceiptDigest,
	} {
		if !sha256RE.MatchString(v) {
			return fmt.Errorf("history catalog: tape step %s must be lowercase SHA-256", name)
		}
	}
	if s.EventPinReceiptDigest != "" && !sha256RE.MatchString(s.EventPinReceiptDigest) {
		return errors.New("history catalog: tape step event pin receipt digest must be lowercase SHA-256")
	}
	if s.PayloadPinReceiptDigest != "" && !sha256RE.MatchString(s.PayloadPinReceiptDigest) {
		return errors.New("history catalog: tape step payload pin receipt digest must be lowercase SHA-256")
	}
	if strings.TrimSpace(s.PrivacyClass) == "" {
		return errors.New("history catalog: tape step privacy class is required")
	}
	if s.OpCount < 0 {
		return errors.New("history catalog: tape step op count must not be negative")
	}
	if s.Unreadable && s.OpCount != 0 {
		return errors.New("history catalog: unreadable tape step cannot claim ops")
	}
	if s.Sequence == 1 && s.PreviousHead != zeroHead {
		return errors.New("history catalog: tape step 1 must follow the zero head")
	}
	if s.Sequence > 1 && s.PreviousHead == zeroHead {
		return errors.New("history catalog: tape step after 1 cannot follow the zero head")
	}
	return nil
}

// BatchEntry is one verified catalog entry in a batch, with the receipt
// bytes the catalog verifies before inserting.
type BatchEntry struct {
	Identity           LogicalIdentity
	Entry              Entry
	EventReceiptJSON   []byte
	PayloadReceiptJSON []byte
}

// RecordBatch atomically verifies the receipts for a projection batch and
// records its entries and its tape step in one transaction. For a projection
// batch both pin receipts are required even when the batch yields no entries
// (an empty or unrelated batch): coverage may not advance on an unverified
// receipt. Non-batch tape events have no payload pin and record a lineage step
// whose signed event head receipt the producer has already verified. The
// step must follow the previous recorded step's digest exactly; a gap or a
// conflicting existing step is refused.
func (c *Catalog) RecordBatch(ctx context.Context, verifier ReceiptVerifier, step TapeStep, eventReceiptJSON, payloadReceiptJSON []byte, entries []BatchEntry) error {
	return c.RecordBatchWithRunMemory(ctx, verifier, step, eventReceiptJSON, payloadReceiptJSON, entries, nil, nil)
}

// RecordBatchWithRunMemory is RecordBatch plus verified run-memory entries
// and retirements from the same projection batch, recorded atomically with
// the tape step and durable cursor.
func (c *Catalog) RecordBatchWithRunMemory(ctx context.Context, verifier ReceiptVerifier, step TapeStep, eventReceiptJSON, payloadReceiptJSON []byte, entries []BatchEntry, memory []RunMemoryRecord, retires []RunMemoryRetireRecord) error {
	return c.RecordBatchWithRunRecords(ctx, verifier, step, eventReceiptJSON, payloadReceiptJSON, entries, memory, retires, nil)
}

// RecordBatchWithRunRecords is RecordBatchWithRunMemory plus verified run
// object versions from the same projection batch, recorded atomically with the
// tape step and cursor.
func (c *Catalog) RecordBatchWithRunRecords(ctx context.Context, verifier ReceiptVerifier, step TapeStep, eventReceiptJSON, payloadReceiptJSON []byte, entries []BatchEntry, memory []RunMemoryRecord, retires []RunMemoryRetireRecord, records []RunRecord) error {
	if err := step.Validate(); err != nil {
		return err
	}
	if verifier == nil {
		return fmt.Errorf("%w: a receipt verifier is required", ErrForbidden)
	}
	if step.RecordedAt.IsZero() {
		step.RecordedAt = time.Now().UTC()
	}
	hasProof := len(eventReceiptJSON) > 0 || len(payloadReceiptJSON) > 0
	if hasProof {
		if len(eventReceiptJSON) == 0 || len(payloadReceiptJSON) == 0 {
			return fmt.Errorf("%w: both pin receipts are required", ErrCorrupt)
		}
		if !sha256RE.MatchString(step.EventPinReceiptDigest) || !sha256RE.MatchString(step.PayloadPinReceiptDigest) {
			return fmt.Errorf("%w: tape step is missing pin receipt digests", ErrCorrupt)
		}
		if sha256Sum(eventReceiptJSON) != step.EventPinReceiptDigest || sha256Sum(payloadReceiptJSON) != step.PayloadPinReceiptDigest {
			return fmt.Errorf("%w: receipt bytes do not match tape step digests", ErrCorrupt)
		}
		proofEntry := Entry{
			Ordinal: OpOrdinal{TapeSeq: step.Sequence, OpIndex: 0}, LogicalSeq: int64(step.Sequence), StreamSeq: int64(step.Sequence),
			CanonicalID: step.EventID, EventID: step.EventID, EventKind: step.EventKind,
			EventDigest: step.EventDigest, PayloadDigest: step.PayloadDigest,
			EventReceiptDigest: step.EventPinReceiptDigest, PayloadReceiptDigest: step.PayloadPinReceiptDigest,
			ContentSHA256: sha256Sum(eventReceiptJSON), PrivacyClass: step.PrivacyClass,
			OpaqueHandle: "opaqueHandleProof0001",
		}
		if err := verifier.VerifyHistoryReceipt(ctx, proofEntry, eventReceiptJSON); err != nil {
			return fmt.Errorf("%w: event receipt verification: %v", ErrCorrupt, err)
		}
		if err := verifier.VerifyHistoryReceipt(ctx, proofEntry, payloadReceiptJSON); err != nil {
			return fmt.Errorf("%w: payload receipt verification: %v", ErrCorrupt, err)
		}
	} else if step.EventKind == "projection_batch_recorded" || len(entries) > 0 || len(memory) > 0 || len(retires) > 0 || len(records) > 0 {
		return fmt.Errorf("%w: a projection batch step requires both signed pin receipts", ErrCorrupt)
	}
	if err := validateRunMemoryBatch(step, memory, retires, hasProof); err != nil {
		return err
	}
	if err := validateRunRecordBatch(step, records, hasProof); err != nil {
		return err
	}
	ordinals := map[OpOrdinal]string{}
	for i, be := range entries {
		if err := be.Identity.Validate(); err != nil {
			return fmt.Errorf("history catalog: batch entry %d identity: %w", i, err)
		}
		if be.Identity.ComputerID != step.ComputerID {
			return fmt.Errorf("%w: batch entry %d computer does not match tape step", ErrForbidden, i)
		}
		if err := be.Entry.Validate(); err != nil {
			return fmt.Errorf("history catalog: batch entry %d: %w", i, err)
		}
		if be.Entry.Ordinal.TapeSeq != step.Sequence || be.Entry.Ordinal.OpIndex < 0 || be.Entry.Ordinal.OpIndex >= step.OpCount {
			return fmt.Errorf("%w: batch entry %d ordinal is outside the step's op range", ErrConflict, i)
		}
		if be.Entry.EventDigest != step.EventDigest || be.Entry.PayloadDigest != step.PayloadDigest || be.Entry.PrivacyClass != step.PrivacyClass {
			return fmt.Errorf("%w: batch entry %d does not match tape step event", ErrConflict, i)
		}
		if hasProof {
			if sha256Sum(be.EventReceiptJSON) != be.Entry.EventReceiptDigest || sha256Sum(be.PayloadReceiptJSON) != be.Entry.PayloadReceiptDigest {
				return fmt.Errorf("%w: batch entry %d receipt bytes do not match entry digests", ErrCorrupt, i)
			}
			if be.Entry.EventReceiptDigest != step.EventPinReceiptDigest || be.Entry.PayloadReceiptDigest != step.PayloadPinReceiptDigest {
				return fmt.Errorf("%w: batch entry %d receipt digests do not match tape step", ErrConflict, i)
			}
			if err := verifier.VerifyHistoryReceipt(ctx, be.Entry, be.EventReceiptJSON); err != nil {
				return fmt.Errorf("%w: batch entry %d event receipt: %v", ErrCorrupt, i, err)
			}
			if err := verifier.VerifyHistoryReceipt(ctx, be.Entry, be.PayloadReceiptJSON); err != nil {
				return fmt.Errorf("%w: batch entry %d payload receipt: %v", ErrCorrupt, i, err)
			}
		}
		if prev, ok := ordinals[be.Entry.Ordinal]; ok && prev != be.Entry.CanonicalID {
			return fmt.Errorf("%w: two batch entries share ordinal %d:%d", ErrConflict, be.Entry.Ordinal.TapeSeq, be.Entry.Ordinal.OpIndex)
		}
		ordinals[be.Entry.Ordinal] = be.Entry.CanonicalID
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cursor, hasCursor, err := readVerifiedCursorRow(ctx, tx, step.ComputerID)
	if err != nil {
		return err
	}
	var existing TapeStep
	var unreadable int
	err = tx.QueryRowContext(ctx, stepSelectSQL, step.ComputerID, step.Sequence).Scan(&existing.ComputerID, &existing.Sequence, &existing.EventID, &existing.EventDigest, &existing.PreviousHead, &existing.EventKind, &existing.PrivacyClass, &existing.PayloadDigest, &existing.EventHeadReceiptDigest, &existing.EventPinReceiptDigest, &existing.PayloadPinReceiptDigest, &existing.OpCount, &unreadable)
	if err == nil {
		existing.Unreadable = unreadable != 0
		if existing.ComputerID != step.ComputerID || existing.Sequence != step.Sequence || existing.EventID != step.EventID || existing.EventDigest != step.EventDigest || existing.PreviousHead != step.PreviousHead || existing.EventKind != step.EventKind || existing.PrivacyClass != step.PrivacyClass || existing.PayloadDigest != step.PayloadDigest || existing.EventHeadReceiptDigest != step.EventHeadReceiptDigest || existing.EventPinReceiptDigest != step.EventPinReceiptDigest || existing.PayloadPinReceiptDigest != step.PayloadPinReceiptDigest || existing.OpCount != step.OpCount || existing.Unreadable != step.Unreadable {
			return fmt.Errorf("%w: conflicting tape step at sequence %d", ErrConflict, step.Sequence)
		}
		if !hasCursor {
			return fmt.Errorf("%w: verified cursor missing for existing tape step %d", ErrCorrupt, step.Sequence)
		}
		if step.Sequence > cursor.Sequence {
			return fmt.Errorf("%w: verified cursor behind existing tape step %d", ErrCorrupt, step.Sequence)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		if !hasCursor {
			var anyStep int
			anyErr := tx.QueryRowContext(ctx, `SELECT 1 FROM history_catalog_tape_steps WHERE computer_id=? LIMIT 1`, step.ComputerID).Scan(&anyStep)
			if anyErr == nil {
				return fmt.Errorf("%w: verified cursor missing while tape steps exist", ErrCorrupt)
			}
			if !errors.Is(anyErr, sql.ErrNoRows) {
				return anyErr
			}
			if step.Sequence != 1 {
				return fmt.Errorf("%w: tape step %d has no contiguous predecessor at %d", ErrIncomplete, step.Sequence, step.Sequence-1)
			}
		} else {
			if step.Sequence <= cursor.Sequence {
				return fmt.Errorf("%w: tape step %d would fill a gap behind %d", ErrIncomplete, step.Sequence, cursor.Sequence)
			}
			if cursor.Sequence != step.Sequence-1 || cursor.EventDigest != step.PreviousHead {
				return fmt.Errorf("%w: tape step %d has no contiguous predecessor at %d", ErrIncomplete, step.Sequence, step.Sequence-1)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_tape_steps
			(computer_id, tape_seq, event_id, event_digest, previous_head, event_kind, privacy_class, payload_digest, event_head_receipt_digest, event_pin_receipt_digest, payload_pin_receipt_digest, op_count, unreadable, recorded_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			step.ComputerID, step.Sequence, step.EventID, step.EventDigest, step.PreviousHead, step.EventKind, step.PrivacyClass, step.PayloadDigest, step.EventHeadReceiptDigest, step.EventPinReceiptDigest, step.PayloadPinReceiptDigest, step.OpCount, boolInt(step.Unreadable), step.RecordedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("history catalog: insert tape step: %w", err)
		}
		cursor = verifiedCursor{Sequence: step.Sequence, EventDigest: step.EventDigest, UnreadableCount: cursor.UnreadableCount}
		if step.Unreadable {
			cursor.UnreadableCount++
		}
		hasCursor = true
	} else {
		return err
	}
	for _, be := range entries {
		if err := insertEntryTx(ctx, tx, be.Identity, be.Entry); err != nil {
			return err
		}
	}
	if err := insertRunMemoryTx(ctx, tx, step, memory, retires); err != nil {
		return err
	}
	if err := insertRunRecordTx(ctx, tx, step, records); err != nil {
		return err
	}
	if !hasCursor {
		return fmt.Errorf("%w: verified cursor unavailable after recording tape step %d", ErrCorrupt, step.Sequence)
	}
	// The entry/step triggers invalidate the cursor on every write above; the
	// same transaction restores the exact contiguous verified cursor.
	if err := writeVerifiedCursorTx(ctx, tx, step.ComputerID, cursor); err != nil {
		return err
	}
	return tx.Commit()
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// verifiedCursorFor reads the durable verified cursor and proves it still
// names the newest tape step for computerID. The max(tape_seq) query is an
// indexed primary-key lookup; no step prefix is scanned. A missing cursor
// with steps present, or a cursor that disagrees with the newest step, is
// corruption (mutation invalidation), never silently rebuilt on a read.
func (c *Catalog) verifiedCursorFor(ctx context.Context, computerID string) (verifiedCursor, bool, error) {
	var maxSeq uint64
	if err := c.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(tape_seq), 0) FROM history_catalog_tape_steps WHERE computer_id=?`, computerID).Scan(&maxSeq); err != nil {
		return verifiedCursor{}, false, fmt.Errorf("history catalog: read newest tape step: %w", err)
	}
	cursor, found, err := readVerifiedCursorRow(ctx, c.db, computerID)
	if err != nil {
		return verifiedCursor{}, false, err
	}
	if !found {
		if maxSeq > 0 {
			return verifiedCursor{}, false, fmt.Errorf("%w: durable verified cursor is missing or invalidated for %s", ErrCorrupt, computerID)
		}
		return verifiedCursor{}, false, nil
	}
	if cursor.Sequence != maxSeq {
		return verifiedCursor{}, false, fmt.Errorf("%w: durable verified cursor at %d does not match newest tape step %d", ErrCorrupt, cursor.Sequence, maxSeq)
	}
	step, ok, err := c.stepAt(ctx, computerID, cursor.Sequence)
	if err != nil {
		return verifiedCursor{}, false, err
	}
	if !ok {
		return verifiedCursor{}, false, fmt.Errorf("%w: durable verified cursor names missing tape step %d", ErrCorrupt, cursor.Sequence)
	}
	if err := step.Validate(); err != nil {
		return verifiedCursor{}, false, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if step.EventDigest != cursor.EventDigest {
		return verifiedCursor{}, false, fmt.Errorf("%w: durable verified cursor digest does not match tape step %d", ErrCorrupt, cursor.Sequence)
	}
	return cursor, true, nil
}

// LastTapeStep returns the newest contiguous verified tape step for a
// computer. The durable verified cursor and primary-key step lookup make this
// bounded work independent of the verified prefix length. A gap, broken
// lineage or invalidated cursor is corruption and refused.
func (c *Catalog) LastTapeStep(ctx context.Context, computerID string) (TapeStep, bool, error) {
	cursor, found, err := c.verifiedCursorFor(ctx, computerID)
	if err != nil {
		return TapeStep{}, false, err
	}
	if !found {
		return TapeStep{}, false, nil
	}
	step, ok, err := c.stepAt(ctx, computerID, cursor.Sequence)
	if err != nil {
		return TapeStep{}, false, err
	}
	if !ok {
		return TapeStep{}, false, fmt.Errorf("%w: verified cursor names missing tape step %d", ErrCorrupt, cursor.Sequence)
	}
	if err := step.Validate(); err != nil {
		return TapeStep{}, false, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if step.Sequence != cursor.Sequence || step.EventDigest != cursor.EventDigest {
		return TapeStep{}, false, fmt.Errorf("%w: verified cursor does not match tape step %d", ErrCorrupt, cursor.Sequence)
	}
	return step, true, nil
}

// TapeCoverageStatus proves contiguous verified lineage from tape sequence 1
// through throughHead and that the step at throughHead has headDigest. It
// reads the durable verified cursor and two primary-key lookups instead of
// scanning the verified prefix. An unreadable projection batch in the covered
// range is refused as incomplete.
func (c *Catalog) TapeCoverageStatus(ctx context.Context, computerID string, throughHead uint64, headDigest string) error {
	if throughHead == 0 {
		return fmt.Errorf("%w: head must be positive", ErrIncomplete)
	}
	cursor, found, err := c.verifiedCursorFor(ctx, computerID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: no verified tape steps for %s", ErrIncomplete, computerID)
	}
	if cursor.Sequence < throughHead {
		return fmt.Errorf("%w: verified tape coverage reaches head %d, requested %d", ErrIncomplete, cursor.Sequence, throughHead)
	}
	step, ok, err := c.stepAt(ctx, computerID, throughHead)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: verified tape prefix is missing step %d", ErrCorrupt, throughHead)
	}
	if err := step.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if throughHead == cursor.Sequence && step.EventDigest != cursor.EventDigest {
		return fmt.Errorf("%w: tape step %d does not match the verified cursor", ErrCorrupt, throughHead)
	}
	if headDigest != "" && step.EventDigest != headDigest {
		return fmt.Errorf("%w: verified head digest does not match requested %s", ErrIncomplete, headDigest)
	}
	if cursor.UnreadableCount > 0 {
		var one int
		err := c.db.QueryRowContext(ctx, `SELECT 1 FROM history_catalog_tape_steps WHERE computer_id=? AND tape_seq<=? AND unreadable=1 LIMIT 1`, computerID, throughHead).Scan(&one)
		if err == nil {
			return fmt.Errorf("%w: unreadable projection batch step(s) in covered range", ErrIncomplete)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("history catalog: read unreadable steps: %w", err)
		}
	}
	return nil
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
	var one int
	stepErr := c.db.QueryRowContext(ctx, `SELECT 1 FROM history_catalog_tape_steps WHERE computer_id=? LIMIT 1`, identity.ComputerID).Scan(&one)
	if stepErr == nil {
		return c.TapeCoverageStatus(ctx, identity.ComputerID, throughHead, headDigest)
	}
	if !errors.Is(stepErr, sql.ErrNoRows) {
		return fmt.Errorf("history catalog: read tape steps: %w", stepErr)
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
	var eventNanos, updatedNanos int64
	err := c.db.QueryRowContext(ctx, entrySelectColumns+` FROM history_catalog_entries WHERE identity_key=? AND tape_seq=? AND op_index=?`,
		identity.Key(), ordinal.TapeSeq, ordinal.OpIndex).Scan(entryScanDest(&e, &eventNanos, &updatedNanos)...)
	if err == nil {
		e.EventTimestamp = timeFromNanos(eventNanos)
		e.ObjectUpdatedAt = timeFromNanos(updatedNanos)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, fmt.Errorf("%w: no entry at %d:%d", ErrAbsent, ordinal.TapeSeq, ordinal.OpIndex)
	}
	if err != nil {
		return Entry{}, fmt.Errorf("history catalog: entry lookup: %w", err)
	}
	return e, nil
}

const entrySelectColumns = `tape_seq, op_index, logical_seq, stream_seq, canonical_id, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest, content_sha256, privacy_class, opaque_handle, logical_event_id, logical_kind, trajectory_id, event_timestamp_unix_nano, object_updated_at_unix_nano`

func entryScanDest(e *Entry, eventNanos, updatedNanos *int64) []any {
	return []any{&e.Ordinal.TapeSeq, &e.Ordinal.OpIndex, &e.LogicalSeq, &e.StreamSeq, &e.CanonicalID, &e.EventID, &e.EventKind, &e.EventDigest, &e.PayloadDigest, &e.EventReceiptDigest, &e.PayloadReceiptDigest, &e.ContentSHA256, &e.PrivacyClass, &e.OpaqueHandle, &e.LogicalEventID, &e.LogicalKind, &e.TrajectoryID, eventNanos, updatedNanos}
}

func nanosOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixNano()
}

func timeFromNanos(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

func (c *Catalog) queryEntries(ctx context.Context, query string, args ...any) ([]Entry, error) {
	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("history catalog: entry query: %w", err)
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var eventNanos, updatedNanos int64
		if err := rows.Scan(entryScanDest(&e, &eventNanos, &updatedNanos)...); err != nil {
			return nil, err
		}
		e.EventTimestamp = timeFromNanos(eventNanos)
		e.ObjectUpdatedAt = timeFromNanos(updatedNanos)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// LookupRunEventsOfKind returns all entries of one logical event kind in a
// verified run stream, ordered as Store.ListRunEventsOfKind (timestamp, then
// event id).
func (c *Catalog) LookupRunEventsOfKind(ctx context.Context, auth Authz, identity LogicalIdentity, kind string, throughHead uint64, headDigest string) ([]Entry, error) {
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return nil, err
	}
	if err := c.CoverageStatus(ctx, auth, identity, throughHead, headDigest); err != nil {
		return nil, err
	}
	return c.queryEntries(ctx, `SELECT `+entrySelectColumns+` FROM history_catalog_entries WHERE identity_key=? AND logical_kind=? AND tape_seq<=? ORDER BY event_timestamp_unix_nano ASC, logical_event_id ASC, tape_seq ASC, op_index ASC`, identity.Key(), kind, throughHead)
}

// LookupTrajectoryWindow returns the newest eventTrajectoryWindow entries of a
// verified trajectory stream ordered newest first, matching the legacy
// trajectory window before the reader's owner filter and cut.
func (c *Catalog) LookupTrajectoryWindow(ctx context.Context, auth Authz, identity LogicalIdentity, window int, throughHead uint64, headDigest string) ([]Entry, error) {
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return nil, err
	}
	if err := c.CoverageStatus(ctx, auth, identity, throughHead, headDigest); err != nil {
		return nil, err
	}
	if window <= 0 {
		window = 10000
	}
	return c.queryEntries(ctx, `SELECT `+entrySelectColumns+` FROM history_catalog_entries WHERE identity_key=? AND tape_seq<=? ORDER BY object_updated_at_unix_nano DESC, stream_seq DESC, tape_seq DESC, op_index DESC LIMIT ?`, identity.Key(), throughHead, window)
}

// LookupOwnerEventsAfter returns owner-stream entries with stream_seq >
// afterSeq ordered by stream_seq, the legacy SSE catch-up read.
func (c *Catalog) LookupOwnerEventsAfter(ctx context.Context, auth Authz, identity LogicalIdentity, afterSeq int64, limit int, throughHead uint64, headDigest string) ([]Entry, error) {
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return nil, err
	}
	if err := c.CoverageStatus(ctx, auth, identity, throughHead, headDigest); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > DefaultPageMax {
		limit = DefaultPageMax
	}
	return c.queryEntries(ctx, `SELECT `+entrySelectColumns+` FROM history_catalog_entries WHERE identity_key=? AND stream_seq>? AND tape_seq<=? ORDER BY stream_seq ASC, logical_seq ASC, tape_seq ASC, op_index ASC LIMIT ?`, identity.Key(), afterSeq, throughHead, limit)
}

// LookupOwnerEventsNewest returns owner-stream entries newest first (timestamp,
// then stream_seq), the legacy ListEventsByOwner read.
func (c *Catalog) LookupOwnerEventsNewest(ctx context.Context, auth Authz, identity LogicalIdentity, limit int, throughHead uint64, headDigest string) ([]Entry, error) {
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	if err := c.authorizeStreamOwner(ctx, identity); err != nil {
		return nil, err
	}
	if err := c.CoverageStatus(ctx, auth, identity, throughHead, headDigest); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > DefaultPageMax {
		limit = DefaultPageMax
	}
	return c.queryEntries(ctx, `SELECT `+entrySelectColumns+` FROM history_catalog_entries WHERE identity_key=? AND tape_seq<=? ORDER BY event_timestamp_unix_nano DESC, stream_seq DESC, tape_seq DESC, op_index DESC LIMIT ?`, identity.Key(), throughHead, limit)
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
	out, err := c.queryEntries(ctx, `SELECT `+entrySelectColumns+`
		FROM history_catalog_entries WHERE identity_key=? AND logical_seq > ? AND tape_seq <= ?
		ORDER BY logical_seq ASC, stream_seq ASC, tape_seq ASC, op_index ASC LIMIT ?`, identity.Key(), afterSeq, throughHead, limit+1)
	if err != nil {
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
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("history catalog: cannot establish absence of destination sidecar %s", suffix)
		}
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".history-rebuild-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "catalog.db")
	cat, err := Open(tmp)
	if err != nil {
		return nil, err
	}
	defer cat.Close()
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
	// Schema markers describe the empty typed tables. Only verified tape
	// steps (never logical coverage rows) authorize historical memory reads.
	var busy, frames, checkpointed int
	if err := cat.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &checkpointed); err != nil {
		return nil, fmt.Errorf("history catalog: checkpoint rebuild: %w", err)
	}
	if busy != 0 || frames != 0 || checkpointed != 0 {
		return nil, fmt.Errorf("history catalog: incomplete rebuild checkpoint (%d %d %d)", busy, frames, checkpointed)
	}
	if err := cat.Close(); err != nil {
		return nil, err
	}
	if info, err := os.Stat(tmp + "-wal"); !errors.Is(err, os.ErrNotExist) && (err != nil || info.Size() != 0) {
		return nil, errors.New("history catalog: unverified WAL after rebuild")
	}
	// A concurrent creator must win. Never replace its database by rename.
	if err := os.Link(tmp, path); err != nil {
		return nil, fmt.Errorf("history catalog: install rebuilt catalog: %w", err)
	}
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
