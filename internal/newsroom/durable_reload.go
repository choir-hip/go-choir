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

func newBatchIntentRecord(ownerID, computerID string, intent durableBatchIntent) types.CommitmentRecord {
	atStr := intent.RecordedAt.UTC().Format(time.RFC3339Nano)
	excerpt, _ := json.Marshal(intent)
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
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID, Addressee: "system:newsroom",
		SubjectRefs: map[string]string{
			"record_kind": durableBatchIntentKind, "batch_id": intent.BatchID, "batch_digest": intent.BatchDigest,
		},
	}
}

func engineRecordID(version uint64) string {
	return fmt.Sprintf("newsroom:engine:%020d", version)
}

func snapshotRecordID(deskID string, version uint64) string {
	return fmt.Sprintf("newsroom:snapshot:%s:%020d", shortHash(deskID), version)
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
	if guest == nil || strings.TrimSpace(latestRecID) == "" {
		return nil, nil, 0, 0, fmt.Errorf("durable newsroom: missing engine checkpoint record id")
	}
	type loaded struct {
		recID string
		delta durableEngineDelta
	}
	var deltasRev []loaded
	curID := latestRecID
	expectedVer := expectedLatestVer
	var latestVer uint64
	var baseVer uint64
	var full *durableEngineSnapshot
	recordsRead := 0
	seen := map[string]bool{}
	for {
		if seen[curID] {
			return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: checkpoint chain cycle at %s", curID)
		}
		seen[curID] = true
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, curID)
		if err != nil {
			return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: load engine record %s: %w", curID, err)
		}
		recordsRead++
		dt, err := verifyEngineCheckpointRecord(rec, computerID, curID, expectedVer)
		if err != nil {
			return nil, nil, 0, recordsRead, err
		}
		if latestVer == 0 {
			latestVer = dt.StateVersion
		}
		raw := dt.State
		schema, err := probeStateSchema(raw)
		if err != nil {
			return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: decode engine record %s schema: %w", curID, err)
		}
		switch schema {
		case durableEngineDeltaSchema, legacyEngineDeltaSchema:
			var d durableEngineDelta
			if err := decodeStrictJSON(raw, &d); err != nil {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: decode engine delta %s: %w", curID, err)
			}
			if d.Schema != schema {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: engine delta %s schema %q mismatch %q", curID, d.Schema, schema)
			}
			if d.Schema == legacyEngineDeltaSchema && len(d.ResearchAppend) > 0 {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: legacy engine delta %s cannot carry research_append", curID)
			}
			if d.Version != dt.StateVersion {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: engine delta %s payload version %d does not match envelope version %d", curID, d.Version, dt.StateVersion)
			}
			if d.Version <= 1 || d.BaseVersion != d.Version-1 {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: engine delta %s has non-contiguous version %d/base %d", curID, d.Version, d.BaseVersion)
			}
			deltasRev = append(deltasRev, loaded{recID: curID, delta: d})
			expectedVer = d.BaseVersion
			curID = engineRecordID(d.BaseVersion)
		case DurableStateSchema:
			var s durableEngineSnapshot
			if err := decodeStrictJSON(raw, &s); err != nil {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: decode engine checkpoint %s: %w", curID, err)
			}
			if s.Schema != DurableStateSchema || s.Version != 1 {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: engine checkpoint %s schema %q version %d is not %q version 1", curID, s.Schema, s.Version, DurableStateSchema)
			}
			if s.PersistVersion != dt.StateVersion {
				return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: engine checkpoint %s persist_version %d does not match envelope version %d", curID, s.PersistVersion, dt.StateVersion)
			}
			baseVer = dt.StateVersion
			full = &s
		default:
			return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: engine checkpoint %s has unsupported schema %q", curID, schema)
		}
		if full != nil {
			break
		}
		if len(deltasRev) > 1_000_000 {
			return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: checkpoint chain too long")
		}
	}
	var journal []editorial.Event
	for i := len(deltasRev) - 1; i >= 0; i-- {
		d := deltasRev[i].delta
		if err := applyEngineDelta(full, &d); err != nil {
			return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: apply engine delta %s: %w", deltasRev[i].recID, err)
		}
		journal = append(journal, d.ProjectionEvents...)
	}
	if full.PersistVersion != latestVer {
		return nil, nil, 0, recordsRead, fmt.Errorf("durable newsroom: restored engine persist_version %d does not match head version %d", full.PersistVersion, latestVer)
	}
	return full, journal, baseVer, recordsRead, nil
}

func loadDeskSnapshotChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID, deskID string) (*durableDeskSnapshot, error) {
	snap, _, err := loadDeskSnapshotChainVerified(ctx, guest, ownerID, computerID, latestRecID, deskSnapshotExpectation{deskID: deskID})
	return snap, err
}

func loadDeskSnapshotChainVerified(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, exp deskSnapshotExpectation) (*durableDeskSnapshot, int, error) {
	if guest == nil || strings.TrimSpace(latestRecID) == "" {
		return nil, 0, fmt.Errorf("desk trajectory snapshot %s missing record id", exp.deskID)
	}
	rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, latestRecID)
	if err != nil {
		return nil, 0, fmt.Errorf("load desk trajectory snapshot %s: %w", latestRecID, err)
	}
	recordsRead := 1
	dt, err := verifyDeskSnapshotRecord(rec, computerID, latestRecID, exp.expectedVersion, exp)
	if err != nil {
		return nil, recordsRead, err
	}
	latestVer := dt.StateVersion
	latestSchema, err := probeStateSchema(dt.State)
	if err != nil {
		return nil, recordsRead, fmt.Errorf("decode %s trajectory snapshot schema: %w", exp.deskID, err)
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
		return nil, recordsRead, fmt.Errorf("desk trajectory %s baseline anchor %d exceeds latest version %d", exp.deskID, anchorVer, latestVer)
	}

	var deltasRev []*durableDeskDelta
	var base *durableDeskSnapshot
	for v := latestVer; v >= anchorVer; v-- {
		rid := latestRecID
		if v != latestVer {
			rid = snapshotRecordID(exp.deskID, v)
			rec, err = guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
			if err != nil {
				return nil, recordsRead, fmt.Errorf("load desk trajectory snapshot %s: %w", rid, err)
			}
			recordsRead++
			dt, err = verifyDeskSnapshotRecord(rec, computerID, rid, v, exp)
			if err != nil {
				return nil, recordsRead, err
			}
		}
		raw := dt.State
		schema, err := probeStateSchema(raw)
		if err != nil {
			return nil, recordsRead, fmt.Errorf("decode %s trajectory snapshot %s schema: %w", exp.deskID, rid, err)
		}
		if v > anchorVer {
			if schema != durableDeskDeltaSchema && schema != legacyDeskDeltaSchema {
				if schema == "" {
					return nil, recordsRead, fmt.Errorf("desk trajectory %s record %s (v%d) missing delta schema before baseline v%d", exp.deskID, rid, v, anchorVer)
				}
				return nil, recordsRead, fmt.Errorf("unknown desk trajectory schema %q", schema)
			}
			var d durableDeskDelta
			if err := decodeStrictJSON(raw, &d); err != nil {
				return nil, recordsRead, fmt.Errorf("decode desk delta %s (%s): %w", exp.deskID, rid, err)
			}
			if err := verifyDeskDeltaPayload(&d, schema, exp); err != nil {
				return nil, recordsRead, fmt.Errorf("verify desk delta %s (%s): %w", exp.deskID, rid, err)
			}
			deltasRev = append(deltasRev, &d)
			continue
		}
		if schema != "" {
			return nil, recordsRead, fmt.Errorf("desk trajectory %s baseline %s (v%d) has unexpected schema %q", exp.deskID, rid, v, schema)
		}
		var s durableDeskSnapshot
		if err := decodeStrictJSON(raw, &s); err != nil {
			return nil, recordsRead, fmt.Errorf("decode desk baseline %s (%s): %w", exp.deskID, rid, err)
		}
		if err := verifyDeskSnapshotPayload(&s, exp); err != nil {
			return nil, recordsRead, fmt.Errorf("verify desk baseline %s (%s): %w", exp.deskID, rid, err)
		}
		base = &s
		break
	}
	if base == nil {
		return nil, recordsRead, fmt.Errorf("desk trajectory %s has no baseline snapshot at v%d", exp.deskID, anchorVer)
	}
	for i := len(deltasRev) - 1; i >= 0; i-- {
		if err := applyDeskDelta(base, deltasRev[i]); err != nil {
			return nil, recordsRead, fmt.Errorf("apply desk %s delta: %w", exp.deskID, err)
		}
	}
	if err := verifyDeskSnapshotPayload(base, exp); err != nil {
		return nil, recordsRead, fmt.Errorf("verify materialized desk %s: %w", exp.deskID, err)
	}
	return base, recordsRead, nil
}

func loadFrontSnapshotChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string) (*durableFrontSnapshot, error) {
	snap, _, err := loadFrontSnapshotChainVerified(ctx, guest, ownerID, computerID, latestRecID, frontSnapshotExpectation{})
	return snap, err
}

func loadFrontSnapshotChainVerified(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string, exp frontSnapshotExpectation) (*durableFrontSnapshot, int, error) {
	if guest == nil || strings.TrimSpace(latestRecID) == "" {
		return nil, 0, fmt.Errorf("front trajectory snapshot missing record id")
	}
	deskID := worldmachine.NewsroomFrontEntityID
	rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, latestRecID)
	if err != nil {
		return nil, 0, fmt.Errorf("load front trajectory snapshot %s: %w", latestRecID, err)
	}
	recordsRead := 1
	dt, err := verifyFrontSnapshotRecord(rec, computerID, latestRecID, exp.expectedVersion)
	if err != nil {
		return nil, recordsRead, err
	}
	latestVer := dt.StateVersion
	latestSchema, err := probeStateSchema(dt.State)
	if err != nil {
		return nil, recordsRead, fmt.Errorf("decode front snapshot schema: %w", err)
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
		return nil, recordsRead, fmt.Errorf("front trajectory baseline anchor %d exceeds latest version %d", anchorVer, latestVer)
	}

	var deltasRev []*durableFrontDelta
	var base *durableFrontSnapshot
	for v := latestVer; v >= anchorVer; v-- {
		rid := latestRecID
		if v != latestVer {
			rid = snapshotRecordID(deskID, v)
			rec, err = guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
			if err != nil {
				return nil, recordsRead, fmt.Errorf("load front trajectory snapshot %s: %w", rid, err)
			}
			recordsRead++
			dt, err = verifyFrontSnapshotRecord(rec, computerID, rid, v)
			if err != nil {
				return nil, recordsRead, err
			}
		}
		raw := dt.State
		schema, err := probeStateSchema(raw)
		if err != nil {
			return nil, recordsRead, fmt.Errorf("decode front snapshot %s schema: %w", rid, err)
		}
		if v > anchorVer {
			if schema != durableFrontDeltaSchema {
				if schema == "" {
					return nil, recordsRead, fmt.Errorf("front trajectory record %s (v%d) missing delta schema before baseline v%d", rid, v, anchorVer)
				}
				return nil, recordsRead, fmt.Errorf("unknown front trajectory schema %q", schema)
			}
			var d durableFrontDelta
			if err := decodeStrictJSON(raw, &d); err != nil {
				return nil, recordsRead, fmt.Errorf("decode front delta %s: %w", rid, err)
			}
			if d.Schema != durableFrontDeltaSchema || d.DeskID != deskID {
				return nil, recordsRead, fmt.Errorf("front delta %s invalid schema %q or desk_id %q", rid, d.Schema, d.DeskID)
			}
			deltasRev = append(deltasRev, &d)
			continue
		}
		if schema != "" {
			return nil, recordsRead, fmt.Errorf("front trajectory baseline %s (v%d) has unexpected schema %q", rid, v, schema)
		}
		var s durableFrontSnapshot
		if err := decodeStrictJSON(raw, &s); err != nil {
			return nil, recordsRead, fmt.Errorf("decode front baseline %s: %w", rid, err)
		}
		if err := verifyFrontSnapshotPayload(&s); err != nil {
			return nil, recordsRead, fmt.Errorf("verify front baseline %s: %w", rid, err)
		}
		base = &s
		break
	}
	if base == nil {
		return nil, recordsRead, fmt.Errorf("front trajectory has no baseline snapshot at v%d", anchorVer)
	}
	for i := len(deltasRev) - 1; i >= 0; i-- {
		if err := applyFrontDeltaChecked(base, deltasRev[i]); err != nil {
			return nil, recordsRead, fmt.Errorf("apply front delta: %w", err)
		}
	}
	if err := verifyFrontSnapshotPayload(base); err != nil {
		return nil, recordsRead, fmt.Errorf("verify materialized front: %w", err)
	}
	return base, recordsRead, nil
}

func reconcileEditorialJournal(ctx context.Context, proj *editorial.Projection, epoch string, journal []editorial.Event, savedCursor editorial.Cursor) (editorial.Cursor, []editorial.Event, error) {
	applied, err := proj.Events(ctx)
	if err != nil {
		return editorial.Cursor{}, nil, fmt.Errorf("load projection event log: %w", err)
	}
	if len(journal) == 0 && len(applied) > 0 && savedCursor.HeadSequence > 0 {
		// Legacy full-snapshot store from the previous adapter implementation.
		cur, err := proj.Cursor(ctx)
		if err != nil {
			return editorial.Cursor{}, nil, err
		}
		if cur.HeadSequence != savedCursor.HeadSequence || cur.HeadDigest != savedCursor.HeadDigest ||
			cur.Digest != savedCursor.Digest || cur.Epoch != savedCursor.Epoch {
			return editorial.Cursor{}, nil, fmt.Errorf("durable projection cursor %d/%s/%s does not match checkpoint %d/%s/%s",
				cur.HeadSequence, cur.Digest, cur.Epoch,
				savedCursor.HeadSequence, savedCursor.Digest, savedCursor.Epoch)
		}
		return cur, applied, nil
	}
	if len(applied) > len(journal) {
		return editorial.Cursor{}, nil, fmt.Errorf("durable editorial projection is ahead of the committed guest journal (%d applied vs %d journal); refusing to discard canonical evidence", len(applied), len(journal))
	}
	for i := range applied {
		if applied[i].EventID != journal[i].EventID || applied[i].Sequence != journal[i].Sequence ||
			shaHex(mustJSON(applied[i])) != shaHex(mustJSON(journal[i])) {
			return editorial.Cursor{}, nil, fmt.Errorf("durable editorial event %d (%s) differs from committed guest journal (%s)", i, applied[i].EventID, journal[i].EventID)
		}
	}
	if len(applied) < len(journal) {
		cur, err := proj.Cursor(ctx)
		if err != nil {
			return editorial.Cursor{}, nil, err
		}
		missing := journal[len(applied):]
		next, err := proj.ApplyWithExpectation(ctx, epoch, cur.Expectation(), missing)
		if err != nil {
			return editorial.Cursor{}, nil, fmt.Errorf("catch up editorial projection from committed journal: %w", err)
		}
		cur = next
	}
	cur, err := proj.Cursor(ctx)
	if err != nil {
		return editorial.Cursor{}, nil, err
	}
	if cur.HeadSequence != savedCursor.HeadSequence || cur.HeadDigest != savedCursor.HeadDigest ||
		cur.Digest != savedCursor.Digest || cur.Epoch != savedCursor.Epoch {
		return editorial.Cursor{}, nil, fmt.Errorf("durable projection cursor %d/%s/%s does not match checkpoint %d/%s/%s",
			cur.HeadSequence, cur.Digest, cur.Epoch,
			savedCursor.HeadSequence, savedCursor.Digest, savedCursor.Epoch)
	}
	return cur, journal, nil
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
