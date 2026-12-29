package historycatalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RunRecord is one verified historical version of a choir.run object discovered
// in a sealed projection batch. The guest catalog stores only its logical
// identity, object body digest, tombstone flag and opaque host handle; the
// authoritative run-record body stays encrypted on the tape and is verified and
// decrypted again on read. Multiple versions of one canonical run object are
// kept in tape order so carry selection sees the same latest row as the hot
// object graph.
type RunRecord struct {
	CanonicalID          string    `json:"canonical_id"`
	OwnerID              string    `json:"owner_id"`
	MetadataAgentID      string    `json:"metadata_agent_id"`
	RunID                string    `json:"run_id,omitempty"`
	TapeSeq              uint64    `json:"tape_seq"`
	OpIndex              int       `json:"op_index"`
	ContentSHA256        string    `json:"content_sha256"`
	ObjectUpdatedAt      time.Time `json:"object_updated_at"`
	Tombstone            bool      `json:"tombstone,omitempty"`
	EventID              string    `json:"event_id"`
	EventKind            string    `json:"event_kind"`
	EventDigest          string    `json:"event_digest"`
	PayloadDigest        string    `json:"payload_digest"`
	EventReceiptDigest   string    `json:"event_receipt_digest"`
	PayloadReceiptDigest string    `json:"payload_receipt_digest"`
	PrivacyClass         string    `json:"privacy_class"`
	OpaqueHandle         string    `json:"opaque_handle"`
}

func (r RunRecord) Validate() error {
	if strings.TrimSpace(r.CanonicalID) == "" || strings.TrimSpace(r.OwnerID) == "" || strings.TrimSpace(r.MetadataAgentID) == "" {
		return errors.New("history catalog: run record canonical id, owner and metadata agent are required")
	}
	if r.TapeSeq == 0 || r.OpIndex < 0 || r.ObjectUpdatedAt.IsZero() {
		return errors.New("history catalog: run record ordinal or update time is invalid")
	}
	if strings.TrimSpace(r.EventID) == "" || !identRE.MatchString(r.EventKind) || strings.TrimSpace(r.PrivacyClass) == "" {
		return errors.New("history catalog: run record event identity is required")
	}
	for name, v := range map[string]string{
		"content_sha256": r.ContentSHA256, "event_digest": r.EventDigest, "payload_digest": r.PayloadDigest,
		"event_receipt_digest": r.EventReceiptDigest, "payload_receipt_digest": r.PayloadReceiptDigest,
	} {
		if !sha256RE.MatchString(v) {
			return fmt.Errorf("history catalog: run record %s must be lowercase SHA-256", name)
		}
	}
	if !ValidOpaqueHandle(r.OpaqueHandle) {
		return errors.New("history catalog: run record has an invalid opaque host handle")
	}
	return nil
}

func validateRunRecordBatch(step TapeStep, records []RunRecord, hasProof bool) error {
	if len(records) == 0 {
		return nil
	}
	if !hasProof {
		return fmt.Errorf("%w: run records require both signed pin receipts", ErrCorrupt)
	}
	seen := map[string]bool{}
	for i, r := range records {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("history catalog: run record %d: %w", i, err)
		}
		if r.TapeSeq != step.Sequence || r.OpIndex < 0 || r.OpIndex >= step.OpCount {
			return fmt.Errorf("%w: run record %d ordinal is outside the step's op range", ErrConflict, i)
		}
		if r.EventID != step.EventID || r.EventKind != step.EventKind || r.EventDigest != step.EventDigest ||
			r.PayloadDigest != step.PayloadDigest || r.EventReceiptDigest != step.EventPinReceiptDigest ||
			r.PayloadReceiptDigest != step.PayloadPinReceiptDigest || r.PrivacyClass != step.PrivacyClass {
			return fmt.Errorf("%w: run record %d does not match tape step event", ErrConflict, i)
		}
		k := fmt.Sprintf("%d:%d:%s", r.TapeSeq, r.OpIndex, r.CanonicalID)
		if seen[k] {
			return fmt.Errorf("%w: duplicate run record ordinal %s", ErrConflict, k)
		}
		seen[k] = true
	}
	return nil
}

const runRecordSelectColumns = `canonical_id, owner_id, metadata_agent_id, run_id, tape_seq, op_index,
	content_sha256, object_updated_at_ns, tombstone, event_id, event_kind, event_digest, payload_digest,
	event_receipt_digest, payload_receipt_digest, privacy_class, opaque_handle`

func scanRunRecord(scanner interface{ Scan(...any) error }) (RunRecord, error) {
	var r RunRecord
	var updatedNanos int64
	var tombstone int
	err := scanner.Scan(&r.CanonicalID, &r.OwnerID, &r.MetadataAgentID, &r.RunID, &r.TapeSeq, &r.OpIndex,
		&r.ContentSHA256, &updatedNanos, &tombstone, &r.EventID, &r.EventKind, &r.EventDigest, &r.PayloadDigest,
		&r.EventReceiptDigest, &r.PayloadReceiptDigest, &r.PrivacyClass, &r.OpaqueHandle)
	if err != nil {
		return RunRecord{}, err
	}
	r.ObjectUpdatedAt = timeFromNanos(updatedNanos)
	r.Tombstone = tombstone != 0
	return r, nil
}

func insertRunRecordTx(ctx context.Context, tx *sql.Tx, step TapeStep, records []RunRecord) error {
	for _, r := range records {
		existing, err := scanRunRecord(tx.QueryRowContext(ctx, `SELECT `+runRecordSelectColumns+`
			FROM history_catalog_run_records
			WHERE computer_id=? AND canonical_id=? AND tape_seq=? AND op_index=?`,
			step.ComputerID, r.CanonicalID, r.TapeSeq, r.OpIndex))
		if err == nil {
			same := existing.CanonicalID == r.CanonicalID && existing.OwnerID == r.OwnerID &&
				existing.MetadataAgentID == r.MetadataAgentID && existing.RunID == r.RunID &&
				existing.TapeSeq == r.TapeSeq && existing.OpIndex == r.OpIndex &&
				existing.ContentSHA256 == r.ContentSHA256 && existing.ObjectUpdatedAt.Equal(r.ObjectUpdatedAt) &&
				existing.Tombstone == r.Tombstone && existing.EventID == r.EventID && existing.EventKind == r.EventKind &&
				existing.EventDigest == r.EventDigest && existing.PayloadDigest == r.PayloadDigest &&
				existing.EventReceiptDigest == r.EventReceiptDigest && existing.PayloadReceiptDigest == r.PayloadReceiptDigest &&
				existing.PrivacyClass == r.PrivacyClass && existing.OpaqueHandle == r.OpaqueHandle
			if same {
				continue
			}
			return fmt.Errorf("%w: run record %s at %d:%d conflicts with existing record", ErrConflict, r.CanonicalID, r.TapeSeq, r.OpIndex)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("history catalog: lookup run record: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_run_records
			(computer_id, canonical_id, owner_id, metadata_agent_id, run_id, tape_seq, op_index, content_sha256,
			 object_updated_at_ns, tombstone, event_id, event_kind, event_digest, payload_digest,
			 event_receipt_digest, payload_receipt_digest, privacy_class, opaque_handle, recorded_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			step.ComputerID, r.CanonicalID, r.OwnerID, r.MetadataAgentID, r.RunID, r.TapeSeq, r.OpIndex,
			r.ContentSHA256, nanosOrZero(r.ObjectUpdatedAt), boolInt(r.Tombstone), r.EventID, r.EventKind,
			r.EventDigest, r.PayloadDigest, r.EventReceiptDigest, r.PayloadReceiptDigest, r.PrivacyClass,
			r.OpaqueHandle, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("history catalog: insert run record: %w", err)
		}
	}
	return nil
}

func (c *Catalog) runRecordSchemaReady(ctx context.Context) error {
	var marker string
	err := c.db.QueryRowContext(ctx, `SELECT value FROM history_catalog_meta WHERE key='run_record_schema'`).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: run record catalog marker is absent (legacy catalog needs rebuild)", ErrIncomplete)
	}
	if err != nil {
		return fmt.Errorf("history catalog: read run record schema marker: %w", err)
	}
	if marker != "1" {
		return fmt.Errorf("%w: run record catalog marker %q is unsupported", ErrIncomplete, marker)
	}
	return nil
}

// LookupRunRecords returns every recorded run-object version for one owner and
// metadata agent_id through the requested verified head, ordered in tape order.
// The reader resolves the latest row per canonical id and verifies each row's
// tape bytes again. A legacy catalog without the run-record marker reports
// ErrIncomplete instead of an authoritative empty set.
func (c *Catalog) LookupRunRecords(ctx context.Context, auth Authz, ownerID, agentID string, throughHead uint64, headDigest string) ([]RunRecord, error) {
	ownerID, agentID = strings.TrimSpace(ownerID), strings.TrimSpace(agentID)
	if auth.Capability != CapabilityRead || strings.TrimSpace(auth.ComputerID) == "" || strings.TrimSpace(auth.OwnerID) == "" ||
		ownerID == "" || agentID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: run record read scope", ErrForbidden)
	}
	if err := c.TapeCoverageStatus(ctx, auth.ComputerID, throughHead, headDigest); err != nil {
		return nil, err
	}
	if err := c.runRecordSchemaReady(ctx); err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, `SELECT `+runRecordSelectColumns+`
		FROM history_catalog_run_records
		WHERE computer_id=? AND owner_id=? AND metadata_agent_id=? AND tape_seq<=?
		ORDER BY tape_seq ASC, op_index ASC`,
		auth.ComputerID, ownerID, agentID, throughHead)
	if err != nil {
		return nil, fmt.Errorf("history catalog: run record query: %w", err)
	}
	defer rows.Close()
	var out []RunRecord
	for rows.Next() {
		r, err := scanRunRecord(rows)
		if err != nil {
			return nil, err
		}
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("history catalog: run record query: %w", err)
	}
	if out == nil {
		out = []RunRecord{}
	}
	return out, nil
}
