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
	if guest == nil || strings.TrimSpace(latestRecID) == "" {
		return nil, nil, fmt.Errorf("durable newsroom: missing engine checkpoint record id")
	}
	type loaded struct {
		rec   *types.CommitmentRecord
		raw   []byte
		probe stateSchemaProbe
	}
	var deltasRev []loaded
	curID := latestRecID
	var full *durableEngineSnapshot
	seen := map[string]bool{}
	for {
		if seen[curID] {
			return nil, nil, fmt.Errorf("durable newsroom: checkpoint chain cycle at %s", curID)
		}
		seen[curID] = true
		rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, curID)
		if err != nil {
			return nil, nil, fmt.Errorf("durable newsroom: load engine record %s: %w", curID, err)
		}
		if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
			return nil, nil, fmt.Errorf("durable newsroom: engine record %s is missing or malformed", curID)
		}
		raw := rec.Learning.DeskTrajectory.State
		var probe stateSchemaProbe
		if err := json.Unmarshal(raw, &probe); err != nil {
			return nil, nil, fmt.Errorf("durable newsroom: decode engine record %s schema: %w", curID, err)
		}
		switch probe.Schema {
		case durableEngineDeltaSchema, legacyEngineDeltaSchema:
			var d durableEngineDelta
			if err := json.Unmarshal(raw, &d); err != nil {
				return nil, nil, fmt.Errorf("durable newsroom: decode engine delta %s: %w", curID, err)
			}
			deltasRev = append(deltasRev, loaded{rec: rec, raw: raw, probe: probe})
			curID = engineRecordID(d.BaseVersion)
		default:
			var s durableEngineSnapshot
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, nil, fmt.Errorf("durable newsroom: decode engine checkpoint %s: %w", curID, err)
			}
			if s.Schema != DurableStateSchema || s.Version != 1 {
				return nil, nil, fmt.Errorf("durable newsroom: engine checkpoint %s schema %q version %d is not %q version 1", curID, s.Schema, s.Version, DurableStateSchema)
			}
			full = &s
		}
		if full != nil {
			break
		}
		if len(deltasRev) > 1_000_000 {
			return nil, nil, fmt.Errorf("durable newsroom: checkpoint chain too long")
		}
	}
	var journal []editorial.Event
	for i := len(deltasRev) - 1; i >= 0; i-- {
		var d durableEngineDelta
		if err := json.Unmarshal(deltasRev[i].raw, &d); err != nil {
			return nil, nil, fmt.Errorf("durable newsroom: decode engine delta: %w", err)
		}
		if err := applyEngineDelta(full, &d); err != nil {
			return nil, nil, fmt.Errorf("durable newsroom: apply engine delta %s: %w", deltasRev[i].rec.RecordID, err)
		}
		journal = append(journal, d.ProjectionEvents...)
	}
	return full, journal, nil
}

func loadDeskSnapshotChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID, deskID string) (*durableDeskSnapshot, error) {
	rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, latestRecID)
	if err != nil {
		return nil, fmt.Errorf("load desk trajectory snapshot %s: %w", latestRecID, err)
	}
	if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
		return nil, fmt.Errorf("desk trajectory snapshot %s missing", latestRecID)
	}
	var probe stateSchemaProbe
	if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &probe); err != nil {
		return nil, fmt.Errorf("decode %s trajectory snapshot schema: %w", deskID, err)
	}
	if probe.Schema != "" && !(probe.Schema == durableDeskDeltaSchema || probe.Schema == legacyDeskDeltaSchema) {
		return nil, fmt.Errorf("unknown desk trajectory schema %q", probe.Schema)
	}
	if probe.Schema == "" {
		var s durableDeskSnapshot
		if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &s); err != nil {
			return nil, fmt.Errorf("decode desk trajectory %s: %w", deskID, err)
		}
		return &s, nil
	}
	version := rec.Learning.DeskTrajectory.StateVersion
	if version == 0 {
		return nil, fmt.Errorf("desk trajectory delta %s has no state version", latestRecID)
	}
	var deltasRev []*durableDeskDelta
	var base *durableDeskSnapshot
	for v := version; v > 0; v-- {
		if v == version {
			// latest record was already loaded above
		} else {
			rid := snapshotRecordID(deskID, v)
			rec, err = guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
			if err != nil {
				return nil, fmt.Errorf("load desk trajectory snapshot %s: %w", rid, err)
			}
			if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
				return nil, fmt.Errorf("desk trajectory snapshot %s missing", rid)
			}
		}
		raw := rec.Learning.DeskTrajectory.State
		var p stateSchemaProbe
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("decode %s trajectory snapshot schema: %w", deskID, err)
		}
		if p.Schema == durableDeskDeltaSchema || p.Schema == legacyDeskDeltaSchema {
			var d durableDeskDelta
			if err := json.Unmarshal(raw, &d); err != nil {
				return nil, fmt.Errorf("decode desk delta %s: %w", deskID, err)
			}
			deltasRev = append(deltasRev, &d)
			continue
		}
		if p.Schema != "" {
			return nil, fmt.Errorf("unknown desk baseline schema %q", p.Schema)
		}
		var s durableDeskSnapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("decode desk baseline %s: %w", deskID, err)
		}
		base = &s
		break
	}
	if base == nil {
		return nil, fmt.Errorf("desk trajectory %s has no baseline snapshot", deskID)
	}
	for i := len(deltasRev) - 1; i >= 0; i-- {
		if err := applyDeskDelta(base, deltasRev[i]); err != nil {
			return nil, fmt.Errorf("apply desk %s delta: %w", deskID, err)
		}
	}
	return base, nil
}

func loadFrontSnapshotChain(ctx context.Context, guest *choirstore.Store, ownerID, computerID, latestRecID string) (*durableFrontSnapshot, error) {
	rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, latestRecID)
	if err != nil {
		return nil, fmt.Errorf("load front trajectory snapshot %s: %w", latestRecID, err)
	}
	if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
		return nil, fmt.Errorf("front trajectory snapshot %s missing", latestRecID)
	}
	deskID := worldmachine.NewsroomFrontEntityID
	var probe stateSchemaProbe
	if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &probe); err != nil {
		return nil, fmt.Errorf("decode front snapshot schema: %w", err)
	}
	if probe.Schema != "" && !(probe.Schema == durableFrontDeltaSchema) {
		return nil, fmt.Errorf("unknown front trajectory schema %q", probe.Schema)
	}
	if probe.Schema == "" {
		var s durableFrontSnapshot
		if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &s); err != nil {
			return nil, fmt.Errorf("decode front trajectory snapshot: %w", err)
		}
		return &s, nil
	}
	version := rec.Learning.DeskTrajectory.StateVersion
	if version == 0 {
		return nil, fmt.Errorf("front trajectory delta %s has no state version", latestRecID)
	}
	var deltasRev []*durableFrontDelta
	var base *durableFrontSnapshot
	for v := version; v > 0; v-- {
		if v == version {
		} else {
			rid := snapshotRecordID(deskID, v)
			rec, err = guest.GetCommitmentRecord(ctx, ownerID, computerID, rid)
			if err != nil {
				return nil, fmt.Errorf("load front trajectory snapshot %s: %w", rid, err)
			}
			if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
				return nil, fmt.Errorf("front trajectory snapshot %s missing", rid)
			}
		}
		raw := rec.Learning.DeskTrajectory.State
		var p stateSchemaProbe
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("decode front snapshot schema: %w", err)
		}
		if p.Schema == durableFrontDeltaSchema {
			var d durableFrontDelta
			if err := json.Unmarshal(raw, &d); err != nil {
				return nil, fmt.Errorf("decode front delta: %w", err)
			}
			deltasRev = append(deltasRev, &d)
			continue
		}
		if p.Schema != "" {
			return nil, fmt.Errorf("unknown front baseline schema %q", p.Schema)
		}
		var s durableFrontSnapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("decode front baseline: %w", err)
		}
		base = &s
		break
	}
	if base == nil {
		return nil, fmt.Errorf("front trajectory has no baseline snapshot")
	}
	for i := len(deltasRev) - 1; i >= 0; i-- {
		applyFrontDelta(base, deltasRev[i])
	}
	return base, nil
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
