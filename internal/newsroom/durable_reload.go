package newsroom

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const durableBatchIntentKind = "newsroom_batch_intent"

type durableBatchIntent struct {
	BatchID                  string    `json:"batch_id"`
	BatchDigest              string    `json:"batch_digest"`
	PreviousProcessedBatches int       `json:"previous_processed_batches"`
	Batch                    Batch     `json:"batch"`
	RecordedAt               time.Time `json:"recorded_at"`
}

func newsroomIntentInbox(ownerID, computerID string) string {
	return "newsroom-intents:" + strings.TrimSpace(ownerID) + ":" + strings.TrimSpace(computerID)
}

func newsroomNoOpInbox(ownerID, computerID string) string {
	return "newsroom-noops:" + strings.TrimSpace(ownerID) + ":" + strings.TrimSpace(computerID)
}

func noOpAuditRecordID(version uint64) string {
	return fmt.Sprintf("newsroom:audit:noops:%020d", version)
}

func newNoOpAuditRecord(ownerID, computerID string, version uint64, seq int64, prevChainDigest string, noops []NoOpRecord, at time.Time) (types.CommitmentRecord, string, error) {
	atStr := at.UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(noops)
	if err != nil {
		return types.CommitmentRecord{}, "", fmt.Errorf("marshal noop audit v%d: %w", version, err)
	}
	inbox := newsroomNoOpInbox(ownerID, computerID)
	recID := noOpAuditRecordID(version)
	digest := shaHex(raw)
	chainDigest := nextNoOpAuditChainDigest(prevChainDigest, ownerID, computerID, inbox, seq, version, recID, digest)
	return types.CommitmentRecord{
		SchemaID:    types.CommitmentRecordSchemaV1,
		RecordID:    recID,
		Kind:        types.CommitmentKindReport,
		Prediction:  types.CommitmentPrediction{Hypothesis: fmt.Sprintf("durable newsroom noop audit v%d", version), CommittedAt: atStr},
		Observation: types.CommitmentObservation{Excerpt: string(raw), SourceRef: digest, ObservedAt: atStr},
		Scores:      []types.CommitmentScore{}, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: durableLearningSender, ModelID: "offline-newsroom-policy",
			CommittedAt: atStr, Desk: durableEngineDeskID,
		},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: inbox, SenderInbox: durableLearningSender, Addressee: inbox,
		SubjectRefs: map[string]string{
			"record_kind":        durableNoOpAuditKind,
			"owner_id":           ownerID,
			"computer_id":        computerID,
			"state_version":      fmt.Sprintf("%d", version),
			"noops_digest":       digest,
			"prev_audit_digest":  prevChainDigest,
			"audit_chain_digest": chainDigest,
		},
	}, chainDigest, nil
}

// lookupAcceptedBatchDigest checks whether batchID was already accepted (either
// committed or crash-interrupted) using the checkpoint-bound authenticated
// Merkle Patricia Trie (O(log_16 N) point reads, proving both membership and
// absence) and cross-verifying the backing newsroom:batch:<batchID> record.
// Legacy pre-index stores fall back to their checkpoint-bound inline maps.
func (e *Engine) lookupAcceptedBatchDigest(ctx context.Context, batchID string) (string, bool, error) {
	batchID = strings.TrimSpace(batchID)
	if batchID == "" {
		return "", false, nil
	}
	// In-memory engines have no guest store.
	if e.durable == nil || e.guest == nil {
		if ib, ok := e.interruptedBatches[batchID]; ok {
			return ib.Digest, true, nil
		}
		if e.batchDigests != nil {
			if prev, ok := e.batchDigests[batchID]; ok {
				return prev, true, nil
			}
		}
		if e.processedIDs != nil && e.processedIDs[batchID] {
			return "", true, nil
		}
		return "", false, nil
	}
	recID := "newsroom:batch:" + batchID
	// Authenticated index mode: active whenever BatchIndexRoot is populated OR
	// on a fresh authenticated store (0 processed batches, no legacy inline maps).
	useAuthIndex := e.batchIndexRoot != "" ||
		(e.intentInbox != "" && e.processedBatches == 0 && len(e.processedIDs) == 0 && len(e.batchDigests) == 0 && len(e.interruptedBatches) == 0)
	if useAuthIndex {
		entry, found, _, err := lookupBatchIndexEntry(ctx, e.guest, e.sc.OwnerID, e.sc.ComputerID, e.batchIndexRoot, batchID)
		if err != nil {
			return "", false, err
		}
		if found {
			if ib, ok := e.interruptedBatches[batchID]; ok {
				if entry.Status != durableBatchIndexStatusInt || (entry.BatchDigest != "" && ib.Digest != entry.BatchDigest) {
					return "", false, fmt.Errorf("durable newsroom: interrupted batch %q disagrees with authenticated batch index", batchID)
				}
			}
			if entry.InputRecordID != "" {
				rec, err := e.guest.GetCommitmentRecord(ctx, e.sc.OwnerID, e.sc.ComputerID, entry.InputRecordID)
				if err != nil {
					return "", false, fmt.Errorf("lookup accepted batch intent %s: %w", entry.InputRecordID, err)
				}
				if rec == nil {
					return "", false, fmt.Errorf("durable newsroom: accepted batch %q missing backing intent record %s", batchID, entry.InputRecordID)
				}
				if !entry.matchesIntentPosition(*rec) {
					return "", false, fmt.Errorf("durable newsroom: indexed batch %q changed intent position", batchID)
				}
				intent, err := verifyBatchIntentRecord(*rec, e.sc.OwnerID, e.sc.ComputerID, batchID, entry.IntentInbox, entry.IntentInboxSeq, entry.IntentInbox != "")
				if err != nil {
					return "", false, fmt.Errorf("durable newsroom: accepted batch %q backing intent invalid: %w", batchID, err)
				}
				if entry.BatchDigest != "" && intent.BatchDigest != entry.BatchDigest {
					return "", false, fmt.Errorf("durable newsroom: accepted batch %q backing intent digest %s disagrees with checkpoint-bound digest %s", batchID, intent.BatchDigest, entry.BatchDigest)
				}
			}
			return entry.BatchDigest, true, nil
		}
		// Authenticated absence proved by Merkle path from e.batchIndexRoot.
		if _, ok := e.interruptedBatches[batchID]; ok {
			return "", false, fmt.Errorf("durable newsroom: interrupted batch %q absent from authenticated batch index", batchID)
		}
		rec, err := e.guest.GetCommitmentRecord(ctx, e.sc.OwnerID, e.sc.ComputerID, recID)
		if err != nil {
			return "", false, fmt.Errorf("lookup absent batch intent %s: %w", recID, err)
		}
		if rec != nil {
			return "", false, fmt.Errorf("durable newsroom: unexpected unindexed batch intent record %s exists despite authenticated absence", recID)
		}
		return "", false, nil
	}

	// Legacy pre-index mode (checkpoint carries inline ProcessedBatchIDs /
	// ProcessedBatchDigests / InterruptedBatches prior to first upgrading commit).
	if ib, ok := e.interruptedBatches[batchID]; ok {
		rec, err := e.guest.GetCommitmentRecord(ctx, e.sc.OwnerID, e.sc.ComputerID, ib.InputRecordID)
		if err != nil {
			return "", false, fmt.Errorf("lookup legacy interrupted batch intent %s: %w", ib.InputRecordID, err)
		}
		if rec == nil {
			return "", false, fmt.Errorf("durable newsroom: legacy interrupted batch %q missing intent record %s", batchID, ib.InputRecordID)
		}
		intent, err := verifyBatchIntentRecord(*rec, e.sc.OwnerID, e.sc.ComputerID, batchID, "", 0, false)
		if err != nil {
			return "", false, err
		}
		if intent.BatchDigest != ib.Digest {
			return "", false, fmt.Errorf("durable newsroom: legacy interrupted batch %q intent digest %s != checkpoint %s", batchID, intent.BatchDigest, ib.Digest)
		}
		return ib.Digest, true, nil
	}
	if e.batchDigests != nil {
		if prev, ok := e.batchDigests[batchID]; ok {
			return prev, true, nil
		}
	}
	if e.processedIDs != nil && e.processedIDs[batchID] {
		return "", true, nil
	}
	rec, err := e.guest.GetCommitmentRecord(ctx, e.sc.OwnerID, e.sc.ComputerID, recID)
	if err != nil {
		return "", false, fmt.Errorf("lookup legacy batch intent %s: %w", recID, err)
	}
	if rec != nil {
		return "", false, fmt.Errorf("durable newsroom: unexpected unrecorded batch intent %s in legacy store", recID)
	}
	return "", false, nil
}

// loadDurableNoOps lazily reconstructs the full NoOpRecord history from the
// scoped indexed audit inbox (0, noOpInboxSeq], verifying record ID, version,
// inbox, sequence, scope, SourceRef, subject digests, strict JSON, and the
// independent checkpoint-bound SHA-256 audit hash chain.
func (e *Engine) loadDurableNoOps(ctx context.Context) ([]NoOpRecord, error) {
	if e.durable == nil || e.guest == nil || e.noOpInbox == "" {
		return append([]NoOpRecord(nil), e.noops...), nil
	}
	wantInbox := newsroomNoOpInbox(e.sc.OwnerID, e.sc.ComputerID)
	if e.noOpInbox != wantInbox {
		return nil, fmt.Errorf("durable newsroom: noop inbox %q does not match %q", e.noOpInbox, wantInbox)
	}
	noOpHead, err := e.guest.InboxHead(ctx, e.sc.OwnerID, e.sc.ComputerID, e.noOpInbox)
	if err != nil {
		return nil, fmt.Errorf("read durable noop inbox head: %w", err)
	}
	if noOpHead != e.noOpInboxSeq {
		return nil, fmt.Errorf("durable newsroom: noop inbox head %d does not match checkpoint seq %d", noOpHead, e.noOpInboxSeq)
	}
	if e.noOpInboxSeq == 0 {
		if e.noOpAuditDigest != "" {
			return nil, fmt.Errorf("durable newsroom: non-empty noop_audit_digest %q with zero noop_inbox_seq", e.noOpAuditDigest)
		}
		return nil, nil
	}
	if !isValidSHA256Hex(e.noOpAuditDigest) {
		return nil, fmt.Errorf("durable newsroom: missing or malformed noop_audit_digest %q for seq %d", e.noOpAuditDigest, e.noOpInboxSeq)
	}
	recs, err := e.guest.ListInboxRecords(ctx, e.sc.OwnerID, e.sc.ComputerID, e.noOpInbox, 0, e.noOpInboxSeq)
	if err != nil {
		return nil, fmt.Errorf("list durable noop audit records: %w", err)
	}
	if int64(len(recs)) != e.noOpInboxSeq {
		return nil, fmt.Errorf("durable newsroom: noop audit inbox gap: got %d records through seq %d", len(recs), e.noOpInboxSeq)
	}
	var out []NoOpRecord
	chainDigest := ""
	var prevVer uint64
	for i, rec := range recs {
		wantSeq := int64(i) + 1
		if rec.Inbox != e.noOpInbox || rec.Addressee != e.noOpInbox || rec.SenderInbox != durableLearningSender {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s inbox/addressee/sender %q/%q/%q does not match %q", rec.RecordID, rec.Inbox, rec.Addressee, rec.SenderInbox, e.noOpInbox)
		}
		if rec.InboxSeq != wantSeq {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s has seq %d, want %d", rec.RecordID, rec.InboxSeq, wantSeq)
		}
		if rec.Kind != types.CommitmentKindReport || rec.EmitterKind != types.CommitmentEmitterSystem {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s has unexpected kind/emitter %q/%q", rec.RecordID, rec.Kind, rec.EmitterKind)
		}
		if rec.ComputerID != e.sc.ComputerID {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s computer_id %q does not match %q", rec.RecordID, rec.ComputerID, e.sc.ComputerID)
		}
		if rec.Provenance.AgentID != durableLearningSender || rec.Provenance.Desk != durableEngineDeskID {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s provenance %q/%q invalid", rec.RecordID, rec.Provenance.AgentID, rec.Provenance.Desk)
		}
		if rec.SubjectRefs["record_kind"] != durableNoOpAuditKind {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s has unexpected record_kind %q", rec.RecordID, rec.SubjectRefs["record_kind"])
		}
		if rec.SubjectRefs["owner_id"] != e.sc.OwnerID || rec.SubjectRefs["computer_id"] != e.sc.ComputerID {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s scope %q/%q does not match %q/%q", rec.RecordID, rec.SubjectRefs["owner_id"], rec.SubjectRefs["computer_id"], e.sc.OwnerID, e.sc.ComputerID)
		}
		ver, err := parseStrictPositiveVersionRef(rec.SubjectRefs["state_version"])
		if err != nil || ver <= prevVer || ver > e.persistVer {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s has invalid state_version %q (prev=%d persistVer=%d)", rec.RecordID, rec.SubjectRefs["state_version"], prevVer, e.persistVer)
		}
		if wantRecID := noOpAuditRecordID(ver); rec.RecordID != wantRecID {
			return nil, fmt.Errorf("durable newsroom: noop audit record id %q does not match canonical %q", rec.RecordID, wantRecID)
		}
		raw := []byte(rec.Observation.Excerpt)
		dig := shaHex(raw)
		if rec.SubjectRefs["noops_digest"] != dig || rec.Observation.SourceRef != dig {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s digest mismatch", rec.RecordID)
		}
		if rec.SubjectRefs["prev_audit_digest"] != chainDigest {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s prev_audit_digest %q != %q", rec.RecordID, rec.SubjectRefs["prev_audit_digest"], chainDigest)
		}
		nextChain := nextNoOpAuditChainDigest(chainDigest, e.sc.OwnerID, e.sc.ComputerID, e.noOpInbox, wantSeq, ver, rec.RecordID, dig)
		if rec.SubjectRefs["audit_chain_digest"] != nextChain {
			return nil, fmt.Errorf("durable newsroom: noop audit record %s audit_chain_digest %q != %q", rec.RecordID, rec.SubjectRefs["audit_chain_digest"], nextChain)
		}
		batch, err := decodeStrictNoOpSlice(raw)
		if err != nil {
			return nil, fmt.Errorf("durable newsroom: decode noop audit record %s: %w", rec.RecordID, err)
		}
		chainDigest = nextChain
		prevVer = ver
		out = append(out, batch...)
	}
	if chainDigest != e.noOpAuditDigest {
		return nil, fmt.Errorf("durable newsroom: noop audit chain digest %s does not match checkpoint digest %s", chainDigest, e.noOpAuditDigest)
	}
	return out, nil
}

func newBatchIntentRecord(ownerID, computerID string, intent durableBatchIntent) types.CommitmentRecord {
	atStr := intent.RecordedAt.UTC().Format(time.RFC3339Nano)
	excerpt, _ := json.Marshal(intent)
	inbox := newsroomIntentInbox(ownerID, computerID)
	return types.CommitmentRecord{
		SchemaID:    types.CommitmentRecordSchemaV1,
		RecordID:    "newsroom:batch:" + intent.BatchID,
		Kind:        types.CommitmentKindReport,
		Prediction:  types.CommitmentPrediction{Hypothesis: "accepted durable newsroom batch input " + intent.BatchID, CommittedAt: atStr},
		Observation: types.CommitmentObservation{Excerpt: string(excerpt), SourceRef: intent.BatchDigest, ObservedAt: atStr},
		Scores:      []types.CommitmentScore{}, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: durableLearningSender, ModelID: "offline-newsroom-policy",
			CommittedAt: atStr, Desk: "newsroom:coordinator",
		},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: inbox, SenderInbox: durableLearningSender, Addressee: inbox,
		SubjectRefs: map[string]string{
			"record_kind": durableBatchIntentKind, "batch_id": intent.BatchID, "batch_digest": intent.BatchDigest,
		},
	}
}

func engineRecordID(version uint64) string {
	return fmt.Sprintf("newsroom:engine:%020d", version)
}

func engineAnchorRecordID(version uint64) string {
	if version == 1 {
		return engineRecordID(1)
	}
	return fmt.Sprintf("newsroom:anchor:engine:%020d", version)
}

func snapshotRecordID(deskID string, version uint64) string {
	return fmt.Sprintf("newsroom:snapshot:%s:%020d", shortHash(deskID), version)
}

func snapshotAnchorRecordID(deskID string, version uint64) string {
	if version == 1 {
		return snapshotRecordID(deskID, 1)
	}
	return fmt.Sprintf("newsroom:anchor:snapshot:%s:%020d", shortHash(deskID), version)
}

func shouldWritePeriodicAnchor(version uint64) bool {
	return version > 1 && (version-1)%durableAnchorInterval == 0
}

func listCommitmentRecordsBySubjectRefAll(ctx context.Context, guest *choirstore.Store, ownerID, computerID, key, value string) ([]types.CommitmentRecord, error) {
	const pageSize = 512
	var out []types.CommitmentRecord
	after := ""
	for {
		page, next, err := guest.ListCommitmentRecordsBySubjectRefPage(ctx, ownerID, computerID, key, value, after, pageSize)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		if next == after {
			return nil, fmt.Errorf("durable newsroom: pagination cursor stalled on %s=%s at %s", key, value, after)
		}
		after = next
	}
}

func cloneEngineSnapshot(in *durableEngineSnapshot) (*durableEngineSnapshot, error) {
	if in == nil {
		return nil, nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var out durableEngineSnapshot
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func cloneDeskSnapshot(in *durableDeskSnapshot) *durableDeskSnapshot {
	if in == nil {
		return nil
	}
	raw, _ := json.Marshal(in)
	var out durableDeskSnapshot
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

func cloneFrontSnapshot(in *durableFrontSnapshot) *durableFrontSnapshot {
	if in == nil {
		return nil
	}
	raw, _ := json.Marshal(in)
	var out durableFrontSnapshot
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

type stateSchemaProbe struct {
	Schema string `json:"schema"`
}

// loadEngineCheckpointChain reads the baseline checkpoint plus every
// incremental delta record that follows it, returning the materialized state
// and the canonical projection event journal persisted with those deltas.
func loadEngineCheckpointChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string) (*durableEngineSnapshot, []editorial.Event, error) {
	saved, journal, _, _, err := loadEngineCheckpointChainVerified(ctx, guest, ownerID, computerID, latestRecID, 0)
	return saved, journal, err
}

func loadEngineCheckpointChainVerified(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, expectedLatestVer uint64) (*durableEngineSnapshot, []editorial.Event, uint64, int, error) {
	saved, journal, _, baseVer, recordsRead, _, _, err := loadEngineCheckpointChainAnchored(ctx, guest, ownerID, computerID, durableTrajectoryMeta{
		engineRecID: latestRecID,
		stateVer:    expectedLatestVer,
	})
	return saved, journal, baseVer, recordsRead, err
}

func loadEngineCheckpointChainAnchored(
	ctx context.Context,
	guest *choirstore.Store,
	ownerID, computerID string,
	frontMeta durableTrajectoryMeta,
) (*durableEngineSnapshot, []editorial.Event, editorial.Cursor, uint64, int, int, int, error) {
	if guest == nil || strings.TrimSpace(frontMeta.engineRecID) == "" {
		return nil, nil, editorial.Cursor{}, 0, 0, 0, 0, fmt.Errorf("durable newsroom: missing engine checkpoint record id")
	}
	type loaded struct {
		recID string
		delta durableEngineDelta
	}
	var deltasRev []loaded
	recordsRead := 0
	anchorBytes := 0
	totalBytes := 0
	var full *durableEngineSnapshot
	var baseVer uint64
	latestVer := frontMeta.stateVer

	if frontMeta.anchored {
		if frontMeta.anchorVer == 0 || frontMeta.anchorVer > frontMeta.stateVer {
			return nil, nil, editorial.Cursor{}, 0, 0, 0, 0, fmt.Errorf("durable newsroom: invalid engine anchor version %d for head %d", frontMeta.anchorVer, frontMeta.stateVer)
		}
		// Walk tail deltas strictly above anchorVer; a full snapshot above
		// anchorVer is refused so mid-chain truncation is impossible.
		for v := frontMeta.stateVer; v > frontMeta.anchorVer; v-- {
			curID := engineRecordID(v)
			rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, curID)
			if err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: load engine record %s: %w", curID, err)
			}
			recordsRead++
			dt, err := verifyEngineCheckpointRecord(rec, computerID, curID, v)
			if err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, err
			}
			raw := dt.State
			totalBytes += len(raw)
			schema, err := probeStateSchema(raw)
			if err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine record %s schema: %w", curID, err)
			}
			if schema != durableEngineDeltaSchema && schema != legacyEngineDeltaSchema {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine record %s (v%d) above anchor v%d must be a delta, got schema %q", curID, v, frontMeta.anchorVer, schema)
			}
			var d durableEngineDelta
			if err := decodeStrictJSON(raw, &d); err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine delta %s: %w", curID, err)
			}
			if d.Schema != schema {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine delta %s schema %q mismatch %q", curID, d.Schema, schema)
			}
			if d.Schema == legacyEngineDeltaSchema && len(d.ResearchAppend) > 0 {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: legacy engine delta %s cannot carry research_append", curID)
			}
			if d.Version != v || d.BaseVersion != v-1 {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine delta %s has non-contiguous version %d/base %d", curID, d.Version, d.BaseVersion)
			}
			deltasRev = append(deltasRev, loaded{recID: curID, delta: d})
		}
		// Load and cryptographically verify the bound engine anchor at anchorVer.
		anchorRecID := frontMeta.anchorEngineRecID
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, anchorRecID)
		if err != nil {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: load engine anchor %s: %w", anchorRecID, err)
		}
		recordsRead++
		dt, err := verifyEngineAnchorRecord(rec, computerID, anchorRecID, frontMeta.anchorVer)
		if err != nil {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, err
		}
		raw := dt.State
		anchorBytes = len(raw)
		totalBytes += len(raw)
		if gotDigest := shaHex(raw); gotDigest != frontMeta.anchorEngineDigest {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine anchor %s digest %s does not match trajectory %s", anchorRecID, gotDigest, frontMeta.anchorEngineDigest)
		}
		schema, err := probeStateSchema(raw)
		if err != nil {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine anchor %s schema: %w", anchorRecID, err)
		}
		if schema != DurableStateSchema {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine anchor %s schema %q is not %q", anchorRecID, schema, DurableStateSchema)
		}
		var s durableEngineSnapshot
		if err := decodeStrictJSON(raw, &s); err != nil {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine anchor %s: %w", anchorRecID, err)
		}
		if s.Schema != DurableStateSchema || s.Version != 1 {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine anchor %s schema %q version %d is not %q version 1", anchorRecID, s.Schema, s.Version, DurableStateSchema)
		}
		if s.PersistVersion != frontMeta.anchorVer {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine anchor %s persist_version %d does not match anchor version %d", anchorRecID, s.PersistVersion, frontMeta.anchorVer)
		}
		baseVer = frontMeta.anchorVer
		full = &s
	} else {
		curID := frontMeta.engineRecID
		expectedVer := frontMeta.stateVer
		latestVer = 0
		seen := map[string]bool{}
		for {
			if seen[curID] {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: checkpoint chain cycle at %s", curID)
			}
			seen[curID] = true
			rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, curID)
			if err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: load engine record %s: %w", curID, err)
			}
			recordsRead++
			dt, err := verifyEngineCheckpointRecord(rec, computerID, curID, expectedVer)
			if err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, err
			}
			if latestVer == 0 {
				latestVer = dt.StateVersion
			}
			raw := dt.State
			totalBytes += len(raw)
			schema, err := probeStateSchema(raw)
			if err != nil {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine record %s schema: %w", curID, err)
			}
			switch schema {
			case durableEngineDeltaSchema, legacyEngineDeltaSchema:
				var d durableEngineDelta
				if err := decodeStrictJSON(raw, &d); err != nil {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine delta %s: %w", curID, err)
				}
				if d.Schema != schema {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine delta %s schema %q mismatch %q", curID, d.Schema, schema)
				}
				if d.Schema == legacyEngineDeltaSchema && len(d.ResearchAppend) > 0 {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: legacy engine delta %s cannot carry research_append", curID)
				}
				if d.Version != dt.StateVersion {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine delta %s payload version %d does not match envelope version %d", curID, d.Version, dt.StateVersion)
				}
				if d.Version <= 1 || d.BaseVersion != d.Version-1 {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine delta %s has non-contiguous version %d/base %d", curID, d.Version, d.BaseVersion)
				}
				deltasRev = append(deltasRev, loaded{recID: curID, delta: d})
				expectedVer = d.BaseVersion
				curID = engineRecordID(d.BaseVersion)
			case DurableStateSchema:
				var s durableEngineSnapshot
				if err := decodeStrictJSON(raw, &s); err != nil {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: decode engine checkpoint %s: %w", curID, err)
				}
				if s.Schema != DurableStateSchema || s.Version != 1 {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine checkpoint %s schema %q version %d is not %q version 1", curID, s.Schema, s.Version, DurableStateSchema)
				}
				if s.PersistVersion != dt.StateVersion {
					return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine checkpoint %s persist_version %d does not match envelope version %d", curID, s.PersistVersion, dt.StateVersion)
				}
				baseVer = dt.StateVersion
				anchorBytes = len(raw)
				full = &s
			default:
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine checkpoint %s has unsupported schema %q", curID, schema)
			}
			if full != nil {
				break
			}
			if len(deltasRev) > 1_000_000 {
				return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: checkpoint chain too long")
			}
		}
	}

	anchorCursor := full.ProjectionCursor
	var journal []editorial.Event
	for i := len(deltasRev) - 1; i >= 0; i-- {
		d := deltasRev[i].delta
		if err := applyEngineDelta(full, &d); err != nil {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: apply engine delta %s: %w", deltasRev[i].recID, err)
		}
		journal = append(journal, d.ProjectionEvents...)
	}
	if full.PersistVersion != latestVer {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: restored engine persist_version %d does not match head version %d", full.PersistVersion, latestVer)
	}
	if frontMeta.hasIntentInbox {
		if full.IntentInbox != frontMeta.intentInbox || full.IntentInboxSeq != frontMeta.intentInboxSeq {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: restored engine intent inbox %q/%d does not match front trajectory %q/%d",
				full.IntentInbox, full.IntentInboxSeq, frontMeta.intentInbox, frontMeta.intentInboxSeq)
		}
	} else if frontMeta.snapRecID != "" && (full.IntentInbox != "" || full.IntentInboxSeq != 0) {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine carries intent inbox %q/%d missing from front trajectory",
			full.IntentInbox, full.IntentInboxSeq)
	}
	if frontMeta.hasNoOpInbox {
		if full.NoOpInbox != frontMeta.noOpInbox || full.NoOpInboxSeq != frontMeta.noOpInboxSeq || full.NoOpAuditDigest != frontMeta.noOpAuditDigest {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: restored engine noop inbox %q/%d/%q does not match front trajectory %q/%d/%q",
				full.NoOpInbox, full.NoOpInboxSeq, full.NoOpAuditDigest, frontMeta.noOpInbox, frontMeta.noOpInboxSeq, frontMeta.noOpAuditDigest)
		}
	} else if frontMeta.snapRecID != "" && (full.NoOpInbox != "" || full.NoOpInboxSeq != 0 || full.NoOpAuditDigest != "") {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine carries noop inbox %q/%d/%q missing from front trajectory",
			full.NoOpInbox, full.NoOpInboxSeq, full.NoOpAuditDigest)
	}
	if full.NoOpInboxSeq == 0 {
		if full.NoOpAuditDigest != "" {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine carries noop_audit_digest %q with zero noop_inbox_seq", full.NoOpAuditDigest)
		}
	} else if !isValidSHA256Hex(full.NoOpAuditDigest) {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine missing valid noop_audit_digest for noop_inbox_seq %d", full.NoOpInboxSeq)
	}
	if frontMeta.hasBatchIndex {
		if full.BatchIndexRoot != frontMeta.batchIndexRoot || full.BatchIndexCount != frontMeta.batchIndexCount {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: restored engine batch index %q/%d does not match front trajectory %q/%d",
				full.BatchIndexRoot, full.BatchIndexCount, frontMeta.batchIndexRoot, frontMeta.batchIndexCount)
		}
	} else if frontMeta.snapRecID != "" && (full.BatchIndexRoot != "" || full.BatchIndexCount != 0) {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine carries batch index %q/%d missing from front trajectory",
			full.BatchIndexRoot, full.BatchIndexCount)
	}
	if full.BatchIndexCount == 0 {
		if full.BatchIndexRoot != "" {
			return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine carries batch_index_root %q with zero batch_index_count", full.BatchIndexRoot)
		}
	} else if !isValidSHA256Hex(full.BatchIndexRoot) {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine missing valid batch_index_root for batch_index_count %d", full.BatchIndexCount)
	}
	if full.BatchIndexRoot == "" && full.ProcessedBatches > len(full.ProcessedBatchIDs)+len(full.InterruptedBatches) {
		return nil, nil, editorial.Cursor{}, 0, recordsRead, anchorBytes, totalBytes, fmt.Errorf("durable newsroom: engine has %d processed batches with neither authenticated batch_index_root nor legacy processed_batch_ids", full.ProcessedBatches)
	}
	return full, journal, anchorCursor, baseVer, recordsRead, anchorBytes, totalBytes, nil
}

func loadDeskSnapshotChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID, deskID string) (*durableDeskSnapshot, error) {
	snap, _, err := loadDeskSnapshotChainVerified(ctx, guest, ownerID, computerID, latestRecID, deskSnapshotExpectation{deskID: deskID})
	return snap, err
}

func loadDeskSnapshotChainVerified(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, exp deskSnapshotExpectation) (*durableDeskSnapshot, int, error) {
	snap, reads, _, _, err := loadDeskSnapshotChainMeasured(ctx, guest, ownerID, computerID, latestRecID, exp)
	return snap, reads, err
}

func loadDeskSnapshotChainMeasured(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, exp deskSnapshotExpectation) (*durableDeskSnapshot, int, int, int, error) {
	if guest == nil || strings.TrimSpace(latestRecID) == "" {
		return nil, 0, 0, 0, fmt.Errorf("desk trajectory snapshot %s missing record id", exp.deskID)
	}
	recordsRead := 0
	anchorBytes := 0
	totalBytes := 0
	var deltasRev []*durableDeskDelta
	var base *durableDeskSnapshot

	if exp.anchored {
		if exp.baseVersion == 0 || exp.expectedVersion == 0 || exp.baseVersion > exp.expectedVersion {
			return nil, 0, 0, 0, fmt.Errorf("desk trajectory %s invalid anchor %d for version %d", exp.deskID, exp.baseVersion, exp.expectedVersion)
		}
		for v := exp.expectedVersion; v > exp.baseVersion; v-- {
			rid := snapshotRecordID(exp.deskID, v)
			rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("load desk trajectory snapshot %s: %w", rid, err)
			}
			recordsRead++
			dt, err := verifyDeskSnapshotRecord(rec, computerID, rid, v, exp)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, err
			}
			raw := dt.State
			totalBytes += len(raw)
			schema, err := probeStateSchema(raw)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode %s trajectory snapshot %s schema: %w", exp.deskID, rid, err)
			}
			if schema != durableDeskDeltaSchema && schema != legacyDeskDeltaSchema {
				if schema == "" {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("desk trajectory %s record %s (v%d) missing delta schema before anchor v%d", exp.deskID, rid, v, exp.baseVersion)
				}
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("unknown desk trajectory schema %q", schema)
			}
			var d durableDeskDelta
			if err := decodeStrictJSON(raw, &d); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode desk delta %s (%s): %w", exp.deskID, rid, err)
			}
			if err := verifyDeskDeltaPayload(&d, schema, exp); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify desk delta %s (%s): %w", exp.deskID, rid, err)
			}
			deltasRev = append(deltasRev, &d)
		}
		anchorID := exp.anchorRecID
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, anchorID)
		if err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("load desk trajectory anchor %s: %w", anchorID, err)
		}
		recordsRead++
		dt, err := verifyDeskAnchorRecord(rec, computerID, anchorID, exp.baseVersion, exp)
		if err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, err
		}
		raw := dt.State
		anchorBytes = len(raw)
		totalBytes += len(raw)
		if gotDigest := shaHex(raw); gotDigest != exp.anchorStateDigest {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("desk trajectory %s anchor %s digest %s does not match trajectory %s", exp.deskID, anchorID, gotDigest, exp.anchorStateDigest)
		}
		schema, err := probeStateSchema(raw)
		if err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode %s trajectory anchor %s schema: %w", exp.deskID, anchorID, err)
		}
		if schema != "" {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("desk trajectory %s anchor %s (v%d) has unexpected schema %q", exp.deskID, anchorID, exp.baseVersion, schema)
		}
		var s durableDeskSnapshot
		if err := decodeStrictJSON(raw, &s); err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode desk anchor %s (%s): %w", exp.deskID, anchorID, err)
		}
		if err := verifyDeskSnapshotPayload(&s, exp); err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify desk anchor %s (%s): %w", exp.deskID, anchorID, err)
		}
		base = &s
	} else {
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, latestRecID)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("load desk trajectory snapshot %s: %w", latestRecID, err)
		}
		recordsRead = 1
		dt, err := verifyDeskSnapshotRecord(rec, computerID, latestRecID, exp.expectedVersion, exp)
		if err != nil {
			return nil, recordsRead, 0, 0, err
		}
		latestVer := dt.StateVersion
		latestSchema, err := probeStateSchema(dt.State)
		if err != nil {
			return nil, recordsRead, 0, 0, fmt.Errorf("decode %s trajectory snapshot schema: %w", exp.deskID, err)
		}
		anchorVer := exp.baseVersion
		if anchorVer == 0 {
			if latestSchema == "" {
				anchorVer = latestVer
			} else {
				anchorVer = 1
			}
		}
		if anchorVer > latestVer {
			return nil, recordsRead, 0, 0, fmt.Errorf("desk trajectory %s baseline anchor %d exceeds latest version %d", exp.deskID, anchorVer, latestVer)
		}

		for v := latestVer; v >= anchorVer; v-- {
			rid := latestRecID
			if v != latestVer {
				rid = snapshotRecordID(exp.deskID, v)
				rec, err = guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
				if err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("load desk trajectory snapshot %s: %w", rid, err)
				}
				recordsRead++
				dt, err = verifyDeskSnapshotRecord(rec, computerID, rid, v, exp)
				if err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, err
				}
			}
			raw := dt.State
			totalBytes += len(raw)
			schema, err := probeStateSchema(raw)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode %s trajectory snapshot %s schema: %w", exp.deskID, rid, err)
			}
			if v > anchorVer {
				if schema != durableDeskDeltaSchema && schema != legacyDeskDeltaSchema {
					if schema == "" {
						return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("desk trajectory %s record %s (v%d) missing delta schema before baseline v%d", exp.deskID, rid, v, anchorVer)
					}
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("unknown desk trajectory schema %q", schema)
				}
				var d durableDeskDelta
				if err := decodeStrictJSON(raw, &d); err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode desk delta %s (%s): %w", exp.deskID, rid, err)
				}
				if err := verifyDeskDeltaPayload(&d, schema, exp); err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify desk delta %s (%s): %w", exp.deskID, rid, err)
				}
				deltasRev = append(deltasRev, &d)
				continue
			}
			if schema != "" {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("desk trajectory %s baseline %s (v%d) has unexpected schema %q", exp.deskID, rid, v, schema)
			}
			var s durableDeskSnapshot
			if err := decodeStrictJSON(raw, &s); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode desk baseline %s (%s): %w", exp.deskID, rid, err)
			}
			if err := verifyDeskSnapshotPayload(&s, exp); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify desk baseline %s (%s): %w", exp.deskID, rid, err)
			}
			anchorBytes = len(raw)
			base = &s
			break
		}
	}
	if base == nil {
		return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("desk trajectory %s has no baseline snapshot at v%d", exp.deskID, exp.baseVersion)
	}
	for i := len(deltasRev) - 1; i >= 0; i-- {
		if err := applyDeskDelta(base, deltasRev[i]); err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("apply desk %s delta: %w", exp.deskID, err)
		}
	}
	if err := verifyDeskSnapshotPayload(base, exp); err != nil {
		return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify materialized desk %s: %w", exp.deskID, err)
	}
	return base, recordsRead, anchorBytes, totalBytes, nil
}

func loadFrontSnapshotChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string) (*durableFrontSnapshot, error) {
	snap, _, err := loadFrontSnapshotChainVerified(ctx, guest, ownerID, computerID, latestRecID, frontSnapshotExpectation{})
	return snap, err
}

func loadFrontSnapshotChainVerified(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, exp frontSnapshotExpectation) (*durableFrontSnapshot, int, error) {
	snap, reads, _, _, err := loadFrontSnapshotChainMeasured(ctx, guest, ownerID, computerID, latestRecID, exp)
	return snap, reads, err
}

func loadFrontSnapshotChainMeasured(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, exp frontSnapshotExpectation) (*durableFrontSnapshot, int, int, int, error) {
	if guest == nil || strings.TrimSpace(latestRecID) == "" {
		return nil, 0, 0, 0, fmt.Errorf("front trajectory snapshot missing record id")
	}
	deskID := worldmachine.NewsroomFrontEntityID
	recordsRead := 0
	anchorBytes := 0
	totalBytes := 0
	var deltasRev []*durableFrontDelta
	var base *durableFrontSnapshot

	if exp.anchored {
		if exp.baseVersion == 0 || exp.expectedVersion == 0 || exp.baseVersion > exp.expectedVersion {
			return nil, 0, 0, 0, fmt.Errorf("front trajectory invalid anchor %d for version %d", exp.baseVersion, exp.expectedVersion)
		}
		for v := exp.expectedVersion; v > exp.baseVersion; v-- {
			rid := snapshotRecordID(deskID, v)
			rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("load front trajectory snapshot %s: %w", rid, err)
			}
			recordsRead++
			dt, err := verifyFrontSnapshotRecord(rec, computerID, rid, v)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, err
			}
			raw := dt.State
			totalBytes += len(raw)
			schema, err := probeStateSchema(raw)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front snapshot %s schema: %w", rid, err)
			}
			if schema != durableFrontDeltaSchema {
				if schema == "" {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front trajectory record %s (v%d) missing delta schema before anchor v%d", rid, v, exp.baseVersion)
				}
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("unknown front trajectory schema %q", schema)
			}
			var d durableFrontDelta
			if err := decodeStrictJSON(raw, &d); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front delta %s: %w", rid, err)
			}
			if d.Schema != durableFrontDeltaSchema || d.DeskID != deskID {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front delta %s invalid schema %q or desk_id %q", rid, d.Schema, d.DeskID)
			}
			deltasRev = append(deltasRev, &d)
		}
		anchorID := exp.anchorRecID
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, anchorID)
		if err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("load front trajectory anchor %s: %w", anchorID, err)
		}
		recordsRead++
		dt, err := verifyFrontAnchorRecord(rec, computerID, anchorID, exp.baseVersion)
		if err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, err
		}
		raw := dt.State
		anchorBytes = len(raw)
		totalBytes += len(raw)
		if gotDigest := shaHex(raw); gotDigest != exp.anchorStateDigest {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front trajectory anchor %s digest %s does not match trajectory %s", anchorID, gotDigest, exp.anchorStateDigest)
		}
		schema, err := probeStateSchema(raw)
		if err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front anchor %s schema: %w", anchorID, err)
		}
		if schema != "" {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front trajectory anchor %s (v%d) has unexpected schema %q", anchorID, exp.baseVersion, schema)
		}
		var s durableFrontSnapshot
		if err := decodeStrictJSON(raw, &s); err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front anchor %s: %w", anchorID, err)
		}
		if err := verifyFrontSnapshotPayload(&s); err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify front anchor %s: %w", anchorID, err)
		}
		base = &s
	} else {
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, latestRecID)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("load front trajectory snapshot %s: %w", latestRecID, err)
		}
		recordsRead = 1
		dt, err := verifyFrontSnapshotRecord(rec, computerID, latestRecID, exp.expectedVersion)
		if err != nil {
			return nil, recordsRead, 0, 0, err
		}
		latestVer := dt.StateVersion
		latestSchema, err := probeStateSchema(dt.State)
		if err != nil {
			return nil, recordsRead, 0, 0, fmt.Errorf("decode front snapshot schema: %w", err)
		}
		anchorVer := exp.baseVersion
		if anchorVer == 0 {
			if latestSchema == "" {
				anchorVer = latestVer
			} else {
				anchorVer = 1
			}
		}
		if anchorVer > latestVer {
			return nil, recordsRead, 0, 0, fmt.Errorf("front trajectory baseline anchor %d exceeds latest version %d", anchorVer, latestVer)
		}

		for v := latestVer; v >= anchorVer; v-- {
			rid := latestRecID
			if v != latestVer {
				rid = snapshotRecordID(deskID, v)
				rec, err = guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
				if err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("load front trajectory snapshot %s: %w", rid, err)
				}
				recordsRead++
				dt, err = verifyFrontSnapshotRecord(rec, computerID, rid, v)
				if err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, err
				}
			}
			raw := dt.State
			totalBytes += len(raw)
			schema, err := probeStateSchema(raw)
			if err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front snapshot %s schema: %w", rid, err)
			}
			if v > anchorVer {
				if schema != durableFrontDeltaSchema {
					if schema == "" {
						return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front trajectory record %s (v%d) missing delta schema before baseline v%d", rid, v, anchorVer)
					}
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("unknown front trajectory schema %q", schema)
				}
				var d durableFrontDelta
				if err := decodeStrictJSON(raw, &d); err != nil {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front delta %s: %w", rid, err)
				}
				if d.Schema != durableFrontDeltaSchema || d.DeskID != deskID {
					return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front delta %s invalid schema %q or desk_id %q", rid, d.Schema, d.DeskID)
				}
				deltasRev = append(deltasRev, &d)
				continue
			}
			if schema != "" {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front trajectory baseline %s (v%d) has unexpected schema %q", rid, v, schema)
			}
			var s durableFrontSnapshot
			if err := decodeStrictJSON(raw, &s); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("decode front baseline %s: %w", rid, err)
			}
			if err := verifyFrontSnapshotPayload(&s); err != nil {
				return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify front baseline %s: %w", rid, err)
			}
			anchorBytes = len(raw)
			base = &s
			break
		}
	}
	if base == nil {
		return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("front trajectory has no baseline snapshot at v%d", exp.baseVersion)
	}
	for i := len(deltasRev) - 1; i >= 0; i-- {
		if err := applyFrontDeltaChecked(base, deltasRev[i]); err != nil {
			return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("apply front delta: %w", err)
		}
	}
	if err := verifyFrontSnapshotPayload(base); err != nil {
		return nil, recordsRead, anchorBytes, totalBytes, fmt.Errorf("verify materialized front: %w", err)
	}
	return base, recordsRead, anchorBytes, totalBytes, nil
}

func verifyProjectionCursorExact(cur, savedCursor editorial.Cursor) error {
	if cur.HeadSequence != savedCursor.HeadSequence || cur.EventCount != savedCursor.EventCount ||
		cur.HeadDigest != savedCursor.HeadDigest || cur.Digest != savedCursor.Digest || cur.Epoch != savedCursor.Epoch {
		return fmt.Errorf("durable projection cursor %d/%d/%s/%s does not match checkpoint %d/%d/%s/%s",
			cur.HeadSequence, cur.EventCount, cur.Digest, cur.Epoch,
			savedCursor.HeadSequence, savedCursor.EventCount, savedCursor.Digest, savedCursor.Epoch)
	}
	return nil
}

func verifyAppliedOverlap(applied, expected []editorial.Event) error {
	if len(applied) > len(expected) {
		return fmt.Errorf("durable editorial projection has %d events in verified window vs %d committed guest events", len(applied), len(expected))
	}
	for i := range applied {
		if applied[i].EventID != expected[i].EventID || applied[i].Sequence != expected[i].Sequence ||
			shaHex(mustJSON(applied[i])) != shaHex(mustJSON(expected[i])) {
			return fmt.Errorf("durable editorial event %d (%s) differs from committed guest journal (%s)", i, applied[i].EventID, expected[i].EventID)
		}
	}
	return nil
}

// collectHistoricalProjectionEvents walks the unbroken engine delta chain
// backwards from startVer down to 2, stopping as soon as all projection events
// strictly after stopAfterSeq have been collected (or at v=1 / legacy full
// snapshot). This runs ONLY when editorial.db lags behind the anchor (for
// example after a crash on an anchor batch or when editorial.db was deleted).
func collectHistoricalProjectionEvents(
	ctx context.Context,
	guest *choirstore.Store,
	ownerID, computerID string,
	startVer uint64,
	stopAfterSeq uint64,
) ([]editorial.Event, error) {
	var chunksRev [][]editorial.Event
	for v := startVer; v >= 2; v-- {
		rid := engineRecordID(v)
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
		if err != nil {
			return nil, fmt.Errorf("durable newsroom: load historical engine delta %s for projection catch-up: %w", rid, err)
		}
		dt, err := verifyEngineCheckpointRecord(rec, computerID, rid, v)
		if err != nil {
			return nil, err
		}
		schema, err := probeStateSchema(dt.State)
		if err != nil {
			return nil, fmt.Errorf("durable newsroom: decode historical engine record %s schema: %w", rid, err)
		}
		if schema == DurableStateSchema {
			// Legacy full snapshot at v > 1: no earlier deltas exist.
			break
		}
		if schema != durableEngineDeltaSchema && schema != legacyEngineDeltaSchema {
			return nil, fmt.Errorf("durable newsroom: historical engine record %s has unsupported schema %q", rid, schema)
		}
		var d durableEngineDelta
		if err := decodeStrictJSON(dt.State, &d); err != nil {
			return nil, fmt.Errorf("durable newsroom: decode historical engine delta %s: %w", rid, err)
		}
		if d.Version != v || d.BaseVersion != v-1 {
			return nil, fmt.Errorf("durable newsroom: historical engine delta %s has non-contiguous version %d/base %d", rid, d.Version, d.BaseVersion)
		}
		// If this delta's resulting cursor is already at or behind stopAfterSeq,
		// all events strictly after stopAfterSeq were already collected in later deltas.
		if stopAfterSeq > 0 && d.ProjectionCursor.HeadSequence <= stopAfterSeq {
			break
		}
		if len(d.ProjectionEvents) > 0 {
			chunksRev = append(chunksRev, d.ProjectionEvents)
			if stopAfterSeq > 0 && d.ProjectionEvents[0].Sequence <= stopAfterSeq+1 {
				break
			}
		}
	}
	var out []editorial.Event
	for i := len(chunksRev) - 1; i >= 0; i-- {
		out = append(out, chunksRev[i]...)
	}
	return out, nil
}

func reconcileEditorialJournalBounded(
	ctx context.Context,
	proj *editorial.Projection,
	guest *choirstore.Store,
	ownerID, computerID, epoch string,
	tailJournal []editorial.Event,
	anchorCursor editorial.Cursor,
	anchorVer uint64,
	savedCursor editorial.Cursor,
) (editorial.Cursor, error) {
	cur, err := proj.Cursor(ctx)
	if err != nil {
		return editorial.Cursor{}, fmt.Errorf("read projection cursor: %w", err)
	}
	if cur.HeadSequence > savedCursor.HeadSequence || cur.EventCount > savedCursor.EventCount {
		return editorial.Cursor{}, fmt.Errorf("durable editorial projection is ahead of the committed guest journal (seq=%d events=%d vs checkpoint seq=%d events=%d); refusing to discard canonical evidence",
			cur.HeadSequence, cur.EventCount, savedCursor.HeadSequence, savedCursor.EventCount)
	}
	// Fast path: editorial.db is already caught up to the committed checkpoint.
	if cur.HeadSequence == savedCursor.HeadSequence {
		if err := verifyProjectionCursorExact(cur, savedCursor); err != nil {
			return editorial.Cursor{}, err
		}
		if len(tailJournal) > 0 {
			appliedTail, err := proj.EventsSince(ctx, tailJournal[0].Sequence)
			if err != nil {
				return editorial.Cursor{}, fmt.Errorf("verify projection tail events: %w", err)
			}
			if len(appliedTail) != len(tailJournal) {
				return editorial.Cursor{}, fmt.Errorf("durable editorial projection tail has %d events vs %d committed guest tail events", len(appliedTail), len(tailJournal))
			}
			if err := verifyAppliedOverlap(appliedTail, tailJournal); err != nil {
				return editorial.Cursor{}, err
			}
		} else if cur.HeadSequence > 0 {
			headEvents, err := proj.EventsSince(ctx, cur.HeadSequence)
			if err != nil {
				return editorial.Cursor{}, fmt.Errorf("verify projection head event: %w", err)
			}
			if len(headEvents) == 0 {
				return editorial.Cursor{}, fmt.Errorf("durable editorial projection missing head event at sequence %d", cur.HeadSequence)
			}
		}
		return cur, nil
	}

	// Lagging projection: use tailJournal if it covers (cur.HeadSequence, savedCursor.HeadSequence],
	// otherwise walk the unbroken engine delta chain back to cur.HeadSequence (or v=1 on full rebuild).
	journal := tailJournal
	if anchorVer > 1 && cur.HeadSequence < anchorCursor.HeadSequence {
		prefix, err := collectHistoricalProjectionEvents(ctx, guest, ownerID, computerID, anchorVer, cur.HeadSequence)
		if err != nil {
			return editorial.Cursor{}, err
		}
		journal = append(prefix, tailJournal...)
	}
	// Verify any overlap between already-applied events in this window and the guest journal.
	if cur.HeadSequence > 0 && len(journal) > 0 && journal[0].Sequence <= cur.HeadSequence {
		appliedWindow, err := proj.EventsSince(ctx, journal[0].Sequence)
		if err != nil {
			return editorial.Cursor{}, fmt.Errorf("load projection overlap window: %w", err)
		}
		var expectedOverlap []editorial.Event
		for _, ev := range journal {
			if ev.Sequence <= cur.HeadSequence {
				expectedOverlap = append(expectedOverlap, ev)
			}
		}
		if len(appliedWindow) != len(expectedOverlap) {
			return editorial.Cursor{}, fmt.Errorf("durable editorial projection overlap has %d events vs %d committed guest events", len(appliedWindow), len(expectedOverlap))
		}
		if err := verifyAppliedOverlap(appliedWindow, expectedOverlap); err != nil {
			return editorial.Cursor{}, err
		}
	}
	var missing []editorial.Event
	for _, ev := range journal {
		if ev.Sequence > cur.HeadSequence {
			missing = append(missing, ev)
		}
	}
	if len(missing) > 0 {
		next, err := proj.ApplyWithExpectation(ctx, epoch, cur.Expectation(), missing)
		if err != nil {
			return editorial.Cursor{}, fmt.Errorf("catch up editorial projection from committed journal: %w", err)
		}
		cur = next
	}
	cur, err = proj.Cursor(ctx)
	if err != nil {
		return editorial.Cursor{}, err
	}
	if err := verifyProjectionCursorExact(cur, savedCursor); err != nil {
		return editorial.Cursor{}, err
	}
	return cur, nil
}

func parseCastDesks(rec types.CommitmentRecord) []string {
	raw := strings.TrimSpace(rec.SubjectRefs["desk_ids"])
	var out []string
	if raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		if d := strings.TrimSpace(rec.Addressee); d != "" {
			out = append(out, d)
		} else if d := strings.TrimSpace(rec.Provenance.Desk); d != "" {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

func parseCommitmentTime(raw string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	return t.UTC()
}
