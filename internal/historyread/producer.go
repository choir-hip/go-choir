package historyread

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	TrajectoryEventsKind   = "trajectory_events"
	TrajectoryEventsSchema = "choir.trajectory_events.v1"
	OwnerEventsKind        = "owner_events"
	OwnerEventsSchema      = "choir.owner_events.v1"
	choirEventObjectKind   = "choir.event"
	choirRunObjectKind     = "choir.run"
)

// ProjectionRecorder is the production guest history producer. It is called
// by the store after every finalized projection event (live apply, replay and
// catch-up), verifies the signed event head receipt and the opaque host tape
// record (both pin receipts, digests and encrypted payload), extracts the
// logical event rows from the verified projection batch, and records the
// entries plus one contiguous tape step in the guest catalog. Backfill calls
// the same recorder with the canonical durable event from the host replay
// page when the catalog is absent or behind. The host never learns a logical
// identity; it only resolves the opaque handle derived from the event digest.
type ProjectionRecorder struct {
	catalog    *historycatalog.Catalog
	lookup     HostLookup
	cipher     *computerevent.PrivateArtifactCipher
	keys       computerevent.KeyResolver
	computerID string
	now        func() time.Time
}

func NewProjectionRecorder(catalog *historycatalog.Catalog, lookup HostLookup, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver, computerID string) (*ProjectionRecorder, error) {
	if catalog == nil || lookup == nil || cipher == nil || keys == nil || strings.TrimSpace(computerID) == "" {
		return nil, errors.New("history read: recorder needs catalog, host lookup, cipher, keys and computer id")
	}
	return &ProjectionRecorder{
		catalog: catalog, lookup: lookup, cipher: cipher, keys: keys,
		computerID: strings.TrimSpace(computerID), now: func() time.Time { return time.Now().UTC() },
	}, nil
}

// RecordProjectionHistory implements store.ProjectionHistoryRecorder.
func (r *ProjectionRecorder) RecordProjectionHistory(ctx context.Context, record store.ProjectionHistoryRecord) error {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return fmt.Errorf("%w: recorder is not configured", historycatalog.ErrCorrupt)
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if strings.TrimSpace(record.ComputerID) != r.computerID {
		return fmt.Errorf("%w: record computer %q does not match recorder %q", historycatalog.ErrCorrupt, record.ComputerID, r.computerID)
	}
	if record.Sequence == 0 || !computerevent.IsSHA256(record.EventDigest) {
		return fmt.Errorf("%w: record needs a positive sequence and event digest", historycatalog.ErrCorrupt)
	}
	event, err := computerevent.DecodeHistoricEvent(record.EventJSON)
	if err != nil {
		return fmt.Errorf("%w: decode event: %v", historycatalog.ErrCorrupt, err)
	}
	digest, err := event.Digest()
	if err != nil || digest != record.EventDigest {
		return fmt.Errorf("%w: event digest does not match record", historycatalog.ErrCorrupt)
	}
	if event.ComputerID != r.computerID || event.Sequence != record.Sequence || event.EventID != record.EventID || string(event.EventKind) != record.EventKind {
		return fmt.Errorf("%w: event scope does not match record", historycatalog.ErrCorrupt)
	}
	canonicalEvent, err := event.CanonicalBytes()
	if err != nil || !bytes.Equal(canonicalEvent, record.EventJSON) {
		return fmt.Errorf("%w: event bytes are not canonical", historycatalog.ErrCorrupt)
	}
	pins, err := r.verifyEventHeadReceipt(record, event)
	if err != nil {
		return err
	}
	verifier := GuestReceiptVerifier{ComputerID: r.computerID, Keys: r.keys}
	recordedAt := r.now()
	if event.EventKind != computerevent.EventProjectionBatchRecorded {
		eventPin := ""
		if len(pins) > 0 {
			eventPin = pins[0]
		}
		step := historycatalog.TapeStep{
			ComputerID: r.computerID, Sequence: event.Sequence, EventID: event.EventID,
			EventDigest: record.EventDigest, PreviousHead: event.PreviousHead,
			EventKind: string(event.EventKind), PrivacyClass: event.PrivacyClass,
			PayloadDigest:          event.PayloadCommitment,
			EventHeadReceiptDigest: shaHex(record.EventHeadReceiptJSON),
			EventPinReceiptDigest:  eventPin, OpCount: 0, RecordedAt: recordedAt,
		}
		return r.catalog.RecordBatch(ctx, verifier, step, nil, nil, nil)
	}
	handle, err := historyarchive.RecordHandle(record.EventDigest)
	if err != nil {
		return fmt.Errorf("%w: record handle: %v", historycatalog.ErrCorrupt, err)
	}
	hostRecord, err := r.lookup.Lookup(ctx, r.computerID, handle)
	if err != nil {
		return mapHostError(err)
	}
	if hostRecord == nil {
		return fmt.Errorf("%w: host returned an empty record for handle", historycatalog.ErrCorrupt)
	}
	if !bytes.Equal(hostRecord.EventJSON, record.EventJSON) {
		return fmt.Errorf("%w: host event bytes do not match the finalized event", historycatalog.ErrCorrupt)
	}
	if len(pins) != 2 || shaHex(hostRecord.EventReceiptJSON) != pins[0] || shaHex(hostRecord.PayloadReceiptJSON) != pins[1] {
		return fmt.Errorf("%w: pin receipts do not match the signed event head receipt", historycatalog.ErrCorrupt)
	}
	eventReceiptDigest := pins[0]
	payloadReceiptDigest := pins[1]
	// Verify the host sealed record against the same replay authority the
	// store uses: a private sealed batch whose plaintext fails JSON syntax is
	// the no-change unreadable stand-in; every other payload or validation
	// failure is corrupt. Both live/recovery records and backfill records
	// with Batch nil pass through this one classification.
	verified, err := VerifyProjectionRecord(ctx, r.keys, r.cipher, r.computerID, record.EventDigest, hostRecord)
	if err != nil {
		return err
	}
	if verified.Batch.Unreadable {
		if record.Batch != nil && !sameProjectionBatch(*record.Batch, verified.Batch) {
			return fmt.Errorf("%w: host projection batch is unreadable under replay authority but the applied batch differs", historycatalog.ErrCorrupt)
		}
		step := historycatalog.TapeStep{
			ComputerID: r.computerID, Sequence: event.Sequence, EventID: event.EventID,
			EventDigest: record.EventDigest, PreviousHead: event.PreviousHead,
			EventKind: string(event.EventKind), PrivacyClass: event.PrivacyClass,
			PayloadDigest:          event.PayloadCommitment,
			EventHeadReceiptDigest: shaHex(record.EventHeadReceiptJSON),
			EventPinReceiptDigest:  eventReceiptDigest, PayloadPinReceiptDigest: payloadReceiptDigest,
			OpCount: 0, Unreadable: true, RecordedAt: recordedAt,
		}
		return r.catalog.RecordBatch(ctx, verifier, step, hostRecord.EventReceiptJSON, hostRecord.PayloadReceiptJSON, nil)
	}
	if record.Batch != nil && !sameProjectionBatch(*record.Batch, verified.Batch) {
		return fmt.Errorf("%w: host projection batch differs from the applied batch", historycatalog.ErrCorrupt)
	}
	entries, err := r.extractEntries(verified.Batch, handle, verified.Event, record.Sequence, eventReceiptDigest, payloadReceiptDigest)
	if err != nil {
		return err
	}
	for i := range entries {
		entries[i].EventReceiptJSON = hostRecord.EventReceiptJSON
		entries[i].PayloadReceiptJSON = hostRecord.PayloadReceiptJSON
	}
	memory, retires, merr := r.extractRunMemory(verified.Batch, handle, verified.Event, record.EventDigest, record.Sequence, eventReceiptDigest, payloadReceiptDigest)
	if merr != nil {
		return merr
	}
	runRecords, err := r.extractRunRecords(verified.Batch, handle, verified.Event, record.EventDigest, record.Sequence, eventReceiptDigest, payloadReceiptDigest)
	if err != nil {
		return err
	}
	step := historycatalog.TapeStep{
		ComputerID: r.computerID, Sequence: event.Sequence, EventID: event.EventID,
		EventDigest: record.EventDigest, PreviousHead: event.PreviousHead,
		EventKind: string(event.EventKind), PrivacyClass: event.PrivacyClass,
		PayloadDigest:          event.PayloadCommitment,
		EventHeadReceiptDigest: shaHex(record.EventHeadReceiptJSON),
		EventPinReceiptDigest:  eventReceiptDigest, PayloadPinReceiptDigest: payloadReceiptDigest,
		OpCount: len(verified.Batch.Ops), RecordedAt: recordedAt,
	}
	return r.catalog.RecordBatchWithRunRecords(ctx, verifier, step, hostRecord.EventReceiptJSON, hostRecord.PayloadReceiptJSON, entries, memory, retires, runRecords)
}

func (r *ProjectionRecorder) verifyEventHeadReceipt(record store.ProjectionHistoryRecord, event computerevent.Event) ([]string, error) {
	var receipt computerevent.Receipt
	if err := json.Unmarshal(record.EventHeadReceiptJSON, &receipt); err != nil {
		return nil, fmt.Errorf("%w: decode event head receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if receipt.ReceiptKind != "EventHeadReceipt" || receipt.Issuer != "corpusd" {
		return nil, fmt.Errorf("%w: event head receipt kind or issuer", historycatalog.ErrCorrupt)
	}
	if err := computerevent.RequireEventHeadFields(receipt); err != nil {
		return nil, fmt.Errorf("%w: event head receipt fields: %v", historycatalog.ErrCorrupt, err)
	}
	if err := receipt.Verify(r.keys); err != nil {
		return nil, fmt.Errorf("%w: event head receipt signature: %v", historycatalog.ErrCorrupt, err)
	}
	for name, want := range map[string]any{
		"computer_id":        r.computerID,
		"previous_head":      event.PreviousHead,
		"event_digest":       record.EventDigest,
		"sequence":           event.Sequence,
		"event_kind":         string(event.EventKind),
		"request_commitment": event.RequestCommitment,
	} {
		actual, ok := receipt.KindFields[name]
		if !ok || !canonicalEqual(actual, want) {
			return nil, fmt.Errorf("%w: event head receipt %s mismatch", historycatalog.ErrCorrupt, name)
		}
	}
	pins, ok := receiptPinDigestList(receipt.KindFields)
	if !ok || len(pins) == 0 || !computerevent.IsSHA256(pins[0]) {
		return nil, fmt.Errorf("%w: event head receipt pin digests are missing", historycatalog.ErrCorrupt)
	}
	for _, p := range pins {
		if !computerevent.IsSHA256(p) {
			return nil, fmt.Errorf("%w: event head receipt has an invalid pin digest", historycatalog.ErrCorrupt)
		}
	}
	return pins, nil
}

func canonicalEqual(a, b any) bool {
	aj, err := computerevent.CanonicalJSON(a)
	if err != nil {
		return false
	}
	bj, err := computerevent.CanonicalJSON(b)
	if err != nil {
		return false
	}
	return bytes.Equal(aj, bj)
}

func receiptPinDigestList(fields map[string]any) ([]string, bool) {
	switch raw := fields["pin_receipt_digests"].(type) {
	case []string:
		return append([]string(nil), raw...), true
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			v, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}
	return nil, false
}

func sameProjectionBatch(a, b computerevent.ProjectionBatch) bool {
	if a.EventDigest == "" {
		a.EventDigest = b.EventDigest
	}
	if b.EventDigest == "" {
		b.EventDigest = a.EventDigest
	}
	if a.Version != b.Version || a.ProjectorVersion != b.ProjectorVersion || a.ComputerID != b.ComputerID ||
		a.EventID != b.EventID || a.EventDigest != b.EventDigest || a.Unreadable != b.Unreadable || len(a.Ops) != len(b.Ops) {
		return false
	}
	for i := range a.Ops {
		if a.Ops[i].Kind != b.Ops[i].Kind || a.Ops[i].CanonicalID != b.Ops[i].CanonicalID || a.Ops[i].Table != b.Ops[i].Table || !bytes.Equal(a.Ops[i].Body, b.Ops[i].Body) {
			return false
		}
	}
	return true
}

func (r *ProjectionRecorder) extractEntries(batch computerevent.ProjectionBatch, handle string, event computerevent.Event, sequence uint64, eventReceiptDigest, payloadReceiptDigest string) ([]historycatalog.BatchEntry, error) {
	var out []historycatalog.BatchEntry
	for opIndex, op := range batch.Ops {
		if strings.TrimSpace(op.Kind) != computerevent.ProjectionOpObject {
			continue
		}
		var obj objectgraph.Object
		if err := json.Unmarshal(op.Body, &obj); err != nil {
			return nil, fmt.Errorf("%w: decode object op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
		}
		if string(obj.ObjectKind) != choirEventObjectKind {
			continue
		}
		if len(obj.Body) == 0 {
			return nil, fmt.Errorf("%w: choir.event op %d has no body", historycatalog.ErrCorrupt, opIndex)
		}
		var rec types.EventRecord
		if err := json.Unmarshal(obj.Body, &rec); err != nil {
			return nil, fmt.Errorf("%w: decode event record op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
		}
		owner := strings.TrimSpace(obj.OwnerID)
		if owner == "" {
			owner = strings.TrimSpace(rec.OwnerID)
		}
		if owner == "" {
			return nil, fmt.Errorf("%w: event record op %d has no owner", historycatalog.ErrCorrupt, opIndex)
		}
		if strings.TrimSpace(rec.OwnerID) != "" && strings.TrimSpace(rec.OwnerID) != owner {
			return nil, fmt.Errorf("%w: event record op %d owner disagrees with object", historycatalog.ErrCorrupt, opIndex)
		}
		if strings.TrimSpace(obj.CanonicalID) == "" {
			return nil, fmt.Errorf("%w: event record op %d has no canonical id", historycatalog.ErrCorrupt, opIndex)
		}
		base := historycatalog.Entry{
			Ordinal:              historycatalog.OpOrdinal{TapeSeq: sequence, OpIndex: opIndex},
			LogicalSeq:           rec.Seq,
			StreamSeq:            rec.StreamSeq,
			CanonicalID:          obj.CanonicalID,
			EventID:              event.EventID,
			EventKind:            string(event.EventKind),
			EventDigest:          batch.EventDigest,
			PayloadDigest:        event.PayloadCommitment,
			EventReceiptDigest:   eventReceiptDigest,
			PayloadReceiptDigest: payloadReceiptDigest,
			ContentSHA256:        shaHex(obj.Body),
			PrivacyClass:         event.PrivacyClass,
			OpaqueHandle:         handle,
			LogicalEventID:       rec.EventID,
			LogicalKind:          string(rec.Kind),
			TrajectoryID:         rec.TrajectoryID,
			EventTimestamp:       rec.Timestamp.UTC(),
			ObjectUpdatedAt:      obj.UpdatedAt.UTC(),
		}
		appendForIdentity := func(kind, schema, streamKey string) error {
			identity := historycatalog.LogicalIdentity{
				Kind: kind, Schema: schema, ComputerID: r.computerID, OwnerID: owner, StreamKey: streamKey,
			}
			if err := identity.Validate(); err != nil {
				return fmt.Errorf("%w: projection stream for op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
			}
			entry := base
			if err := entry.Validate(); err != nil {
				return fmt.Errorf("%w: projection entry for op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
			}
			out = append(out, historycatalog.BatchEntry{
				Identity: identity, Entry: entry,
				EventReceiptJSON: nil, PayloadReceiptJSON: nil,
			})
			return nil
		}
		if strings.TrimSpace(rec.RunID) != "" {
			if err := appendForIdentity(RunEventsKind, RunEventsSchema, strings.TrimSpace(rec.RunID)); err != nil {
				return nil, err
			}
		}
		if strings.TrimSpace(rec.TrajectoryID) != "" {
			if err := appendForIdentity(TrajectoryEventsKind, TrajectoryEventsSchema, strings.TrimSpace(rec.TrajectoryID)); err != nil {
				return nil, err
			}
		}
		if err := appendForIdentity(OwnerEventsKind, OwnerEventsSchema, owner); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// runMemoryProjectionDigest is the content digest bound to one catalog
// run-memory record and checked again after decrypting the projection batch.
func runMemoryProjectionDigest(p computerevent.RunMemoryEntryProjection) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return shaHex(raw), nil
}

func runMemoryCreatedAt(value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, errors.New("run memory entry created_at is empty")
	}
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, err
	}
	return at.UTC(), nil
}

// extractRunMemory derives run-memory catalog metadata from a verified
// projection batch. It records only logical keys, ordering metadata, the
// per-entry projection digest and retirement markers; bodies stay encrypted
// on the sealed tape and are decrypted and verified by the guest on read.
func (r *ProjectionRecorder) extractRunMemory(batch computerevent.ProjectionBatch, handle string, event computerevent.Event, eventDigest string, sequence uint64, eventReceiptDigest, payloadReceiptDigest string) ([]historycatalog.RunMemoryRecord, []historycatalog.RunMemoryRetireRecord, error) {
	var memory []historycatalog.RunMemoryRecord
	var retires []historycatalog.RunMemoryRetireRecord
	base := historycatalog.RunMemoryRecord{
		TapeSeq: sequence, EventID: event.EventID, EventKind: string(event.EventKind),
		EventDigest: eventDigest, PayloadDigest: event.PayloadCommitment,
		EventReceiptDigest: eventReceiptDigest, PayloadReceiptDigest: payloadReceiptDigest,
		PrivacyClass: event.PrivacyClass, OpaqueHandle: handle,
	}
	addEntry := func(opIndex, entryIndex int, p computerevent.RunMemoryEntryProjection) error {
		created, err := runMemoryCreatedAt(p.CreatedAt)
		if err != nil {
			return fmt.Errorf("%w: run memory entry %s created_at: %v", historycatalog.ErrCorrupt, p.EntryID, err)
		}
		digest, err := runMemoryProjectionDigest(p)
		if err != nil {
			return fmt.Errorf("%w: run memory entry %s digest: %v", historycatalog.ErrCorrupt, p.EntryID, err)
		}
		rec := base
		rec.EntryID, rec.RunID, rec.OwnerID, rec.AgentID = p.EntryID, p.RunID, p.OwnerID, p.AgentID
		rec.Kind, rec.Seq, rec.CreatedAt = p.Kind, p.Seq, created
		rec.OpIndex, rec.EntryIndex, rec.EntrySHA256 = opIndex, entryIndex, digest
		if err := rec.Validate(); err != nil {
			return fmt.Errorf("%w: run memory entry %s: %v", historycatalog.ErrCorrupt, p.EntryID, err)
		}
		memory = append(memory, rec)
		return nil
	}
	for opIndex, op := range batch.Ops {
		switch strings.TrimSpace(op.Kind) {
		case computerevent.ProjectionOpRunMemoryEntry:
			var p computerevent.RunMemoryEntryProjection
			if err := json.Unmarshal(op.Body, &p); err != nil {
				return nil, nil, fmt.Errorf("%w: decode run memory entry op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
			}
			if err := addEntry(opIndex, 0, p); err != nil {
				return nil, nil, err
			}
		case computerevent.ProjectionOpRunMemoryEntries:
			p, err := computerevent.DecodeRunMemoryEntries(op.Body)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: decode run memory entries op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
			}
			for entryIndex, entry := range p.Entries {
				if err := addEntry(opIndex, entryIndex, entry); err != nil {
					return nil, nil, err
				}
			}
		case computerevent.ProjectionOpRunMemoryRetire:
			p, err := computerevent.DecodeRunMemoryRetire(op.Body)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: decode run memory retire op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
			}
			for _, runID := range p.RunIDs {
				rec := historycatalog.RunMemoryRetireRecord{
					TapeSeq: sequence, OpIndex: opIndex, RunID: runID,
					KeepKinds: append([]string(nil), p.KeepKinds...), EventDigest: eventDigest,
				}
				if err := rec.Validate(); err != nil {
					return nil, nil, fmt.Errorf("%w: run memory retire op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
				}
				retires = append(retires, rec)
			}
		}
	}
	return memory, retires, nil
}

// extractRunRecords derives run-object catalog metadata from a verified
// projection batch. Every choir.run object version is recorded with its body
// digest, update time and tombstone flag; bodies stay encrypted on the sealed
// tape and are verified again on read. Records without a metadata agent_id
// are skipped exactly as the hot metadata query never selects them.
func (r *ProjectionRecorder) extractRunRecords(batch computerevent.ProjectionBatch, handle string, event computerevent.Event, eventDigest string, sequence uint64, eventReceiptDigest, payloadReceiptDigest string) ([]historycatalog.RunRecord, error) {
	var out []historycatalog.RunRecord
	base := historycatalog.RunRecord{
		TapeSeq: sequence, EventID: event.EventID, EventKind: string(event.EventKind),
		EventDigest: eventDigest, PayloadDigest: event.PayloadCommitment,
		EventReceiptDigest: eventReceiptDigest, PayloadReceiptDigest: payloadReceiptDigest,
		PrivacyClass: event.PrivacyClass, OpaqueHandle: handle,
	}
	for opIndex, op := range batch.Ops {
		if strings.TrimSpace(op.Kind) != computerevent.ProjectionOpObject {
			continue
		}
		var obj objectgraph.Object
		if err := json.Unmarshal(op.Body, &obj); err != nil {
			return nil, fmt.Errorf("%w: decode run object op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
		}
		if string(obj.ObjectKind) != choirRunObjectKind {
			continue
		}
		var metadata map[string]any
		if err := json.Unmarshal(obj.Metadata, &metadata); err != nil {
			continue
		}
		agentID, _ := metadata["agent_id"].(string)
		agentID = strings.TrimSpace(agentID)
		ownerID := strings.TrimSpace(obj.OwnerID)
		if agentID == "" || ownerID == "" {
			continue
		}
		updated := obj.UpdatedAt.UTC()
		if updated.IsZero() {
			updated = obj.CreatedAt.UTC()
		}
		rec := base
		rec.CanonicalID = obj.CanonicalID
		rec.OwnerID = ownerID
		rec.MetadataAgentID = agentID
		rec.OpIndex = opIndex
		rec.ContentSHA256 = shaHex(obj.Body)
		rec.ObjectUpdatedAt = updated
		rec.Tombstone = obj.Tombstone
		if !obj.Tombstone {
			var body types.RunRecord
			if err := json.Unmarshal(obj.Body, &body); err == nil {
				rec.RunID = body.RunID
			}
		}
		if err := rec.Validate(); err != nil {
			return nil, fmt.Errorf("%w: run object op %d: %v", historycatalog.ErrCorrupt, opIndex, err)
		}
		out = append(out, rec)
	}
	return out, nil
}
