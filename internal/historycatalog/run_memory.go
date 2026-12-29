package historycatalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// RunMemoryRecord is one verified run-memory entry discovered in a sealed
// projection batch. The guest catalog stores only its logical identity,
// ordering metadata, content digest and opaque host handle; the authoritative
// row bytes remain encrypted on the tape and are verified again on read.
type RunMemoryRecord struct {
	EntryID              string    `json:"entry_id"`
	RunID                string    `json:"run_id"`
	OwnerID              string    `json:"owner_id"`
	AgentID              string    `json:"agent_id"`
	Kind                 string    `json:"kind"`
	Seq                  int64     `json:"seq"`
	CreatedAt            time.Time `json:"created_at"`
	TapeSeq              uint64    `json:"tape_seq"`
	OpIndex              int       `json:"op_index"`
	EntryIndex           int       `json:"entry_index"`
	EntrySHA256          string    `json:"entry_sha256"`
	EventID              string    `json:"event_id"`
	EventKind            string    `json:"event_kind"`
	EventDigest          string    `json:"event_digest"`
	PayloadDigest        string    `json:"payload_digest"`
	EventReceiptDigest   string    `json:"event_receipt_digest"`
	PayloadReceiptDigest string    `json:"payload_receipt_digest"`
	PrivacyClass         string    `json:"privacy_class"`
	OpaqueHandle         string    `json:"opaque_handle"`
}

func (r RunMemoryRecord) Validate() error {
	if strings.TrimSpace(r.EntryID) == "" || strings.TrimSpace(r.RunID) == "" || strings.TrimSpace(r.Kind) == "" {
		return errors.New("history catalog: run memory entry identity fields are required")
	}
	if r.Seq <= 0 || r.CreatedAt.IsZero() {
		return errors.New("history catalog: run memory entry sequence and creation time are required")
	}
	if r.TapeSeq == 0 || r.OpIndex < 0 || r.EntryIndex < 0 {
		return errors.New("history catalog: run memory entry ordinal is invalid")
	}
	if strings.TrimSpace(r.EventID) == "" || !identRE.MatchString(r.EventKind) || strings.TrimSpace(r.PrivacyClass) == "" {
		return errors.New("history catalog: run memory entry event identity is required")
	}
	for name, v := range map[string]string{
		"entry_sha256": r.EntrySHA256, "event_digest": r.EventDigest, "payload_digest": r.PayloadDigest,
		"event_receipt_digest": r.EventReceiptDigest, "payload_receipt_digest": r.PayloadReceiptDigest,
	} {
		if !sha256RE.MatchString(v) {
			return fmt.Errorf("history catalog: run memory %s must be lowercase SHA-256", name)
		}
	}
	if !ValidOpaqueHandle(r.OpaqueHandle) {
		return errors.New("history catalog: run memory entry has an invalid opaque host handle")
	}
	return nil
}

// RunMemoryRetireRecord is one run-memory retirement recorded by a verified
// projection batch. Reads apply these in tape order (retire op after entry)
// so archived run memory matches the live projection after retirement.
type RunMemoryRetireRecord struct {
	TapeSeq     uint64   `json:"tape_seq"`
	OpIndex     int      `json:"op_index"`
	RunID       string   `json:"run_id"`
	KeepKinds   []string `json:"keep_kinds,omitempty"`
	EventDigest string   `json:"event_digest"`
}

func (r RunMemoryRetireRecord) Validate() error {
	if r.TapeSeq == 0 || r.OpIndex < 0 || strings.TrimSpace(r.RunID) == "" || !sha256RE.MatchString(r.EventDigest) {
		return errors.New("history catalog: run memory retire record is invalid")
	}
	for _, kind := range r.KeepKinds {
		if strings.TrimSpace(kind) == "" || kind != strings.TrimSpace(kind) {
			return errors.New("history catalog: run memory retire kind is blank or padded")
		}
	}
	return nil
}

func validateRunMemoryBatch(step TapeStep, memory []RunMemoryRecord, retires []RunMemoryRetireRecord, hasProof bool) error {
	if len(memory) == 0 && len(retires) == 0 {
		return nil
	}
	if !hasProof {
		return fmt.Errorf("%w: run memory records require both signed pin receipts", ErrCorrupt)
	}
	type memKey struct {
		seq uint64
		op  int
		idx int
	}
	seenMem := map[memKey]string{}
	for i, m := range memory {
		if err := m.Validate(); err != nil {
			return fmt.Errorf("history catalog: run memory record %d: %w", i, err)
		}
		if m.TapeSeq != step.Sequence || m.OpIndex < 0 || m.OpIndex >= step.OpCount || m.EntryIndex < 0 {
			return fmt.Errorf("%w: run memory record %d ordinal is outside the step's op range", ErrConflict, i)
		}
		if m.EventID != step.EventID || m.EventKind != step.EventKind || m.EventDigest != step.EventDigest ||
			m.PayloadDigest != step.PayloadDigest || m.EventReceiptDigest != step.EventPinReceiptDigest ||
			m.PayloadReceiptDigest != step.PayloadPinReceiptDigest || m.PrivacyClass != step.PrivacyClass {
			return fmt.Errorf("%w: run memory record %d does not match tape step event", ErrConflict, i)
		}
		k := memKey{m.TapeSeq, m.OpIndex, m.EntryIndex}
		if prev, ok := seenMem[k]; ok && prev != m.EntryID {
			return fmt.Errorf("%w: two run memory records share ordinal %d:%d:%d", ErrConflict, m.TapeSeq, m.OpIndex, m.EntryIndex)
		}
		seenMem[k] = m.EntryID
	}
	// One retirement operation applies the same keep set to every run.
	// The derived keep index is keyed by operation, not run.
	policies := map[int][]string{}
	seenRetire := map[string]bool{}
	for i, r := range retires {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("history catalog: run memory retire record %d: %w", i, err)
		}
		if r.TapeSeq != step.Sequence || r.OpIndex < 0 || r.OpIndex >= step.OpCount || r.EventDigest != step.EventDigest {
			return fmt.Errorf("%w: run memory retire record %d does not match tape step", ErrConflict, i)
		}
		k := fmt.Sprintf("%d:%d:%s", r.TapeSeq, r.OpIndex, r.RunID)
		if seenRetire[k] {
			return fmt.Errorf("%w: duplicate run memory retire record %s", ErrConflict, k)
		}
		kinds := normalizeKeepKinds(r.KeepKinds)
		slices.Sort(kinds)
		if prior, ok := policies[r.OpIndex]; ok && !slices.Equal(prior, kinds) {
			return fmt.Errorf("%w: inconsistent keep policy at operation %d", ErrConflict, r.OpIndex)
		}
		policies[r.OpIndex] = kinds
		seenRetire[k] = true
	}
	return nil
}

const runMemorySelectColumns = `m.computer_id, m.entry_id, m.run_id, m.owner_id, m.agent_id, m.kind, m.seq, m.created_at_ns,
	m.tape_seq, m.op_index, m.entry_index, m.entry_sha256, m.event_id, m.event_kind, m.event_digest,
	m.payload_digest, m.event_receipt_digest, m.payload_receipt_digest, m.privacy_class, m.opaque_handle`

func scanRunMemoryRecord(scanner interface{ Scan(...any) error }) (string, RunMemoryRecord, error) {
	var computerID string
	var r RunMemoryRecord
	var createdNanos int64
	err := scanner.Scan(&computerID, &r.EntryID, &r.RunID, &r.OwnerID, &r.AgentID, &r.Kind, &r.Seq, &createdNanos,
		&r.TapeSeq, &r.OpIndex, &r.EntryIndex, &r.EntrySHA256, &r.EventID, &r.EventKind, &r.EventDigest,
		&r.PayloadDigest, &r.EventReceiptDigest, &r.PayloadReceiptDigest, &r.PrivacyClass, &r.OpaqueHandle)
	if err != nil {
		return "", RunMemoryRecord{}, err
	}
	r.CreatedAt = timeFromNanos(createdNanos)
	return computerID, r, nil
}

func insertRunMemoryTx(ctx context.Context, tx *sql.Tx, step TapeStep, memory []RunMemoryRecord, retires []RunMemoryRetireRecord) error {
	for _, m := range memory {
		var existingComputer, existingEntry, existingRun, existingOwner, existingAgent, existingKind string
		var existingSeq, existingCreated int64
		var existingTapeSeq uint64
		var existingOp, existingIdx int
		var existingSHA, existingEventID, existingEventKind, existingEventDigest, existingPayloadDigest string
		var existingEventReceipt, existingPayloadReceipt, existingPrivacy, existingHandle string
		err := tx.QueryRowContext(ctx, `SELECT computer_id, entry_id, run_id, owner_id, agent_id, kind, seq, created_at_ns,
			tape_seq, op_index, entry_index, entry_sha256, event_id, event_kind, event_digest, payload_digest,
			event_receipt_digest, payload_receipt_digest, privacy_class, opaque_handle
			FROM history_catalog_run_memory
			WHERE (computer_id=? AND tape_seq=? AND op_index=? AND entry_index=?) OR (computer_id=? AND entry_id=?)
			LIMIT 1`,
			step.ComputerID, m.TapeSeq, m.OpIndex, m.EntryIndex, step.ComputerID, m.EntryID).Scan(
			&existingComputer, &existingEntry, &existingRun, &existingOwner, &existingAgent, &existingKind, &existingSeq, &existingCreated,
			&existingTapeSeq, &existingOp, &existingIdx, &existingSHA, &existingEventID, &existingEventKind, &existingEventDigest, &existingPayloadDigest,
			&existingEventReceipt, &existingPayloadReceipt, &existingPrivacy, &existingHandle)
		if err == nil {
			same := existingComputer == step.ComputerID && existingEntry == m.EntryID && existingRun == m.RunID &&
				existingOwner == m.OwnerID && existingAgent == m.AgentID && existingKind == m.Kind && existingSeq == m.Seq &&
				existingCreated == nanosOrZero(m.CreatedAt) && existingTapeSeq == m.TapeSeq && existingOp == m.OpIndex &&
				existingIdx == m.EntryIndex && existingSHA == m.EntrySHA256 && existingEventID == m.EventID &&
				existingEventKind == m.EventKind && existingEventDigest == m.EventDigest && existingPayloadDigest == m.PayloadDigest &&
				existingEventReceipt == m.EventReceiptDigest && existingPayloadReceipt == m.PayloadReceiptDigest &&
				existingPrivacy == m.PrivacyClass && existingHandle == m.OpaqueHandle
			if same {
				continue
			}
			return fmt.Errorf("%w: run memory entry %s conflicts with existing record", ErrConflict, m.EntryID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("history catalog: lookup run memory entry: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_run_memory
			(computer_id, entry_id, run_id, owner_id, agent_id, kind, seq, created_at_ns, tape_seq, op_index, entry_index,
			 entry_sha256, event_id, event_kind, event_digest, payload_digest, event_receipt_digest, payload_receipt_digest,
			 privacy_class, opaque_handle, recorded_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			step.ComputerID, m.EntryID, m.RunID, m.OwnerID, m.AgentID, m.Kind, m.Seq, nanosOrZero(m.CreatedAt),
			m.TapeSeq, m.OpIndex, m.EntryIndex, m.EntrySHA256, m.EventID, m.EventKind, m.EventDigest, m.PayloadDigest,
			m.EventReceiptDigest, m.PayloadReceiptDigest, m.PrivacyClass, m.OpaqueHandle, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("history catalog: insert run memory entry: %w", err)
		}
	}
	for _, r := range retires {
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT keep_kinds_json FROM history_catalog_run_memory_retires WHERE computer_id=? AND tape_seq=? AND op_index=? AND run_id=?`,
			step.ComputerID, r.TapeSeq, r.OpIndex, r.RunID).Scan(&existing)
		keeps, _ := json.Marshal(normalizeKeepKinds(r.KeepKinds))
		if err == nil {
			if existing != string(keeps) {
				return fmt.Errorf("%w: run memory retire record for %s conflicts", ErrConflict, r.RunID)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("history catalog: lookup run memory retire: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_run_memory_retires
			(computer_id, tape_seq, op_index, run_id, keep_kinds_json, recorded_at) VALUES (?,?,?,?,?,?)`,
			step.ComputerID, r.TapeSeq, r.OpIndex, r.RunID, string(keeps), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("history catalog: insert run memory retire: %w", err)
		}
		for _, kind := range normalizeKeepKinds(r.KeepKinds) {
			if _, err := tx.ExecContext(ctx, `INSERT INTO history_catalog_run_memory_retire_keeps
				(computer_id, tape_seq, op_index, kind) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`,
				step.ComputerID, r.TapeSeq, r.OpIndex, kind); err != nil {
				return fmt.Errorf("history catalog: insert run memory retire keep kind: %w", err)
			}
		}
	}
	return nil
}

func normalizeKeepKinds(kinds []string) []string {
	if len(kinds) == 0 {
		return []string{}
	}
	out := append([]string(nil), kinds...)
	// Keep the caller's order in the stored JSON while deduplicating exact
	// empties (validation already refuses padded/blank values).
	seen := map[string]bool{}
	n := 0
	for _, k := range out {
		if seen[k] {
			continue
		}
		seen[k] = true
		out[n] = k
		n++
	}
	return out[:n]
}

func (c *Catalog) runMemorySchemaReady(ctx context.Context) error {
	var marker string
	err := c.db.QueryRowContext(ctx, `SELECT value FROM history_catalog_meta WHERE key='run_memory_schema'`).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: run memory catalog marker is absent (legacy catalog needs rebuild)", ErrIncomplete)
	}
	if err != nil {
		return fmt.Errorf("history catalog: read run memory schema marker: %w", err)
	}
	if marker != "1" {
		return fmt.Errorf("%w: run memory catalog marker %q is unsupported", ErrIncomplete, marker)
	}
	return nil
}

const runMemoryNotRetired = ` AND NOT EXISTS (
	SELECT 1 FROM history_catalog_run_memory_retires r
	WHERE r.computer_id=m.computer_id AND r.run_id=m.run_id
	  AND r.tape_seq<=? AND (r.tape_seq>m.tape_seq OR (r.tape_seq=m.tape_seq AND r.op_index>m.op_index))
	  AND NOT EXISTS (
	    SELECT 1 FROM history_catalog_run_memory_retire_keeps k
	    WHERE k.computer_id=r.computer_id AND k.tape_seq=r.tape_seq AND k.op_index=r.op_index AND k.kind=m.kind
	  )
)`

// LookupRunMemoryEntries returns the verified run-memory metadata for one run
// and owner ordered as Store.ListRunMemoryEntries, applying recorded
// retirements through the requested head.
func (c *Catalog) LookupRunMemoryEntries(ctx context.Context, auth Authz, ownerID, runID string, throughHead uint64, headDigest string) ([]RunMemoryRecord, error) {
	ownerID, runID = strings.TrimSpace(ownerID), strings.TrimSpace(runID)
	if auth.Capability != CapabilityRead || strings.TrimSpace(auth.ComputerID) == "" || strings.TrimSpace(auth.OwnerID) == "" ||
		ownerID == "" || runID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: run memory read scope", ErrForbidden)
	}
	if err := c.TapeCoverageStatus(ctx, auth.ComputerID, throughHead, headDigest); err != nil {
		return nil, err
	}
	if err := c.runMemorySchemaReady(ctx); err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, `SELECT `+runMemorySelectColumns+`
		FROM history_catalog_run_memory m
		WHERE m.computer_id=? AND m.owner_id=? AND m.run_id=? AND m.tape_seq<=?`+runMemoryNotRetired+`
		ORDER BY m.seq ASC, m.tape_seq ASC, m.op_index ASC, m.entry_index ASC`,
		auth.ComputerID, ownerID, runID, throughHead, throughHead)
	if err != nil {
		return nil, fmt.Errorf("history catalog: run memory query: %w", err)
	}
	defer rows.Close()
	var out []RunMemoryRecord
	for rows.Next() {
		computerID, r, err := scanRunMemoryRecord(rows)
		if err != nil {
			return nil, err
		}
		if computerID != auth.ComputerID {
			return nil, fmt.Errorf("%w: run memory record computer mismatch", ErrCorrupt)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("history catalog: run memory query: %w", err)
	}
	if out == nil {
		out = []RunMemoryRecord{}
	}
	return out, nil
}

// LookupRunMemoryEntriesForAgent returns verified run-memory metadata for one
// agent (optionally filtered by kinds) ordered as
// Store.ListRunMemoryEntriesForAgent, applying recorded retirements through
// the requested head.
func (c *Catalog) LookupRunMemoryEntriesForAgent(ctx context.Context, auth Authz, ownerID, agentID string, kinds []string, throughHead uint64, headDigest string) ([]RunMemoryRecord, error) {
	ownerID, agentID = strings.TrimSpace(ownerID), strings.TrimSpace(agentID)
	if auth.Capability != CapabilityRead || strings.TrimSpace(auth.ComputerID) == "" || strings.TrimSpace(auth.OwnerID) == "" ||
		ownerID == "" || agentID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: run memory agent read scope", ErrForbidden)
	}
	if err := c.TapeCoverageStatus(ctx, auth.ComputerID, throughHead, headDigest); err != nil {
		return nil, err
	}
	if err := c.runMemorySchemaReady(ctx); err != nil {
		return nil, err
	}
	query := `SELECT ` + runMemorySelectColumns + `
		FROM history_catalog_run_memory m
		WHERE m.computer_id=? AND m.owner_id=? AND m.agent_id=? AND m.tape_seq<=?`
	args := []any{auth.ComputerID, ownerID, agentID, throughHead}
	if len(kinds) > 0 {
		marks := make([]string, len(kinds))
		for i, kind := range kinds {
			marks[i] = "?"
			args = append(args, kind)
		}
		query += ` AND m.kind IN (` + strings.Join(marks, ",") + `)`
	}
	query += runMemoryNotRetired + ` ORDER BY m.created_at_ns ASC, m.seq ASC, m.tape_seq ASC, m.op_index ASC, m.entry_index ASC`
	args = append(args, throughHead)
	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("history catalog: run memory agent query: %w", err)
	}
	defer rows.Close()
	var out []RunMemoryRecord
	for rows.Next() {
		computerID, r, err := scanRunMemoryRecord(rows)
		if err != nil {
			return nil, err
		}
		if computerID != auth.ComputerID {
			return nil, fmt.Errorf("%w: run memory record computer mismatch", ErrCorrupt)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("history catalog: run memory agent query: %w", err)
	}
	if out == nil {
		out = []RunMemoryRecord{}
	}
	return out, nil
}
