package newsroom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/editorial"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const (
	durableEngineDeskID                = "newsroom:coordinator"
	durableEngineSubjectRef            = "newsroom:engine"
	durableEngineAction                = "newsroom_engine_checkpoint"
	durableEngineAnchorAction          = "newsroom_engine_anchor"
	durableSnapshotAction              = "newsroom_trajectory_snapshot"
	durableSnapshotAnchorAction        = "newsroom_trajectory_anchor"
	durableEngineRole                  = "engine"
	durableAnchorInterval       uint64 = 8

	durableAnchorVersionRef      = "anchor_version"
	durableAnchorEngineRef       = "anchor_engine_record"
	durableAnchorSnapshotRef     = "anchor_snapshot_record"
	durableAnchorEngineDigestRef = "anchor_engine_digest"
	durableAnchorStateDigestRef  = "anchor_state_digest"
	durableIntentInboxRef        = "intent_inbox"
	durableIntentInboxSeqRef     = "intent_inbox_seq"
	durableNoOpInboxRef          = "noop_inbox"
	durableNoOpInboxSeqRef       = "noop_inbox_seq"
	durableNoOpAuditDigestRef    = "noop_audit_digest"
	durableBatchIndexRootRef     = "batch_index_root"
	durableBatchIndexCountRef    = "batch_index_count"
	durableNoOpAuditKind         = "newsroom_noops_audit"
)

type durableAnchorSpec struct {
	anchored           bool
	anchorVer          uint64
	anchorEngineRecID  string
	anchorEngineDigest string
}

type durableTrajectoryMeta struct {
	engineRecID        string
	snapRecID          string
	stateVer           uint64
	anchored           bool
	anchorVer          uint64
	anchorEngineRecID  string
	anchorSnapRecID    string
	anchorEngineDigest string
	anchorStateDigest  string
	hasIntentInbox     bool
	intentInbox        string
	intentInboxSeq     int64
	hasNoOpInbox       bool
	noOpInbox          string
	noOpInboxSeq       int64
	noOpAuditDigest    string
	hasBatchIndex      bool
	batchIndexRoot     string
	batchIndexCount    uint64
}

func (m durableTrajectoryMeta) anchorSpec() durableAnchorSpec {
	return durableAnchorSpec{
		anchored:           m.anchored,
		anchorVer:          m.anchorVer,
		anchorEngineRecID:  m.anchorEngineRecID,
		anchorEngineDigest: m.anchorEngineDigest,
	}
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

type deskSnapshotExpectation struct {
	deskID            string
	role              string // exact role when non-empty (deskmanifest.Beat in OpenDurable); else beat or legacy "desk"
	beatSlug          string // exact beat slug when non-empty
	expectedVersion   uint64 // exact latest StateVersion when > 0
	baseVersion       uint64 // exact baseline anchor version when > 0
	anchored          bool
	anchorRecID       string
	anchorStateDigest string
}

type frontSnapshotExpectation struct {
	expectedVersion   uint64 // exact latest StateVersion when > 0
	baseVersion       uint64 // exact baseline anchor version when > 0
	anchored          bool
	anchorRecID       string
	anchorStateDigest string
}

// durableReloadMetrics captures observed cold-reload read work across the
// checkpoint chains, batch intent inbox, and editorial projection.
type durableReloadMetrics struct {
	PersistVersion              uint64
	BaseVersion                 uint64
	Anchored                    bool
	EngineRecordsRead           int
	FrontRecordsRead            int
	DeskRecordsRead             int
	DeskCount                   int
	TotalSnapshotRecords        int
	IntentInboxHead             int64
	IntentInboxCursor           int64
	BatchIntentsListed          int
	TailIndexReads              int
	InterruptedIndexReads       int
	InterruptedBatchIntentsRead int
	InterruptedBatchIntentBytes int
	BatchIndexRootReads         int
	ProjectionJournalEvents     int
	ProjectionEventsRead        int
	EngineAnchorBytes           int
	FrontAnchorBytes            int
	DeskAnchorBytes             int
	TotalSnapshotBytes          int
	Elapsed                     time.Duration
}

func decodeStrictJSON(raw []byte, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("expected JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON data")
	}
	return nil
}

func probeStateSchema(raw []byte) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", fmt.Errorf("expected JSON object")
	}
	var probe stateSchemaProbe
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return "", err
	}
	return probe.Schema, nil
}

func verifyEngineCheckpointRecord(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64) (*types.DeskTrajectorySnapshot, error) {
	return verifyEngineRecordWithAction(rec, computerID, wantRecID, wantVer, durableEngineAction, engineRecordID)
}

func verifyEngineAnchorRecord(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64) (*types.DeskTrajectorySnapshot, error) {
	wantAction := durableEngineAnchorAction
	if wantVer == 1 {
		wantAction = durableEngineAction
	}
	return verifyEngineRecordWithAction(rec, computerID, wantRecID, wantVer, wantAction, engineAnchorRecordID)
}

func verifyEngineRecordWithAction(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64, wantAction string, canonicalIDFn func(uint64) string) (*types.DeskTrajectorySnapshot, error) {
	if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
		return nil, fmt.Errorf("durable newsroom: engine record %s is missing or malformed", wantRecID)
	}
	if rec.RecordID != wantRecID {
		return nil, fmt.Errorf("durable newsroom: engine record id %q does not match requested %q", rec.RecordID, wantRecID)
	}
	if strings.TrimSpace(computerID) != "" && rec.ComputerID != computerID {
		return nil, fmt.Errorf("durable newsroom: engine record %s computer_id %q does not match %q", wantRecID, rec.ComputerID, computerID)
	}
	lr := rec.Learning
	if lr.DecisionID != wantRecID {
		return nil, fmt.Errorf("durable newsroom: engine record %s decision_id %q does not match record id", wantRecID, lr.DecisionID)
	}
	if lr.Action != wantAction {
		return nil, fmt.Errorf("durable newsroom: engine record %s action %q is not %q", wantRecID, lr.Action, wantAction)
	}
	if lr.Desk != durableEngineDeskID || lr.SubjectRef != durableEngineSubjectRef {
		return nil, fmt.Errorf("durable newsroom: engine record %s desk/subject %q/%q mismatch", wantRecID, lr.Desk, lr.SubjectRef)
	}
	dt := lr.DeskTrajectory
	if dt.Schema != DurableStateSchema {
		return nil, fmt.Errorf("durable newsroom: engine record %s envelope schema %q is not %q", wantRecID, dt.Schema, DurableStateSchema)
	}
	if dt.DeskID != durableEngineDeskID || dt.Role != durableEngineRole {
		return nil, fmt.Errorf("durable newsroom: engine record %s desk/role %q/%q invalid", wantRecID, dt.DeskID, dt.Role)
	}
	if dt.StateVersion == 0 {
		return nil, fmt.Errorf("durable newsroom: engine record %s has zero state version", wantRecID)
	}
	if wantVer > 0 && dt.StateVersion != wantVer {
		return nil, fmt.Errorf("durable newsroom: engine record %s state version %d does not match expected %d", wantRecID, dt.StateVersion, wantVer)
	}
	if canonicalID := canonicalIDFn(dt.StateVersion); wantRecID != canonicalID {
		return nil, fmt.Errorf("durable newsroom: engine record id %q does not match canonical id %q for version %d", wantRecID, canonicalID, dt.StateVersion)
	}
	return dt, nil
}

func verifyDeskSnapshotRecord(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64, exp deskSnapshotExpectation) (*types.DeskTrajectorySnapshot, error) {
	return verifyDeskRecordWithAction(rec, computerID, wantRecID, wantVer, exp, durableSnapshotAction, snapshotRecordID)
}

func verifyDeskAnchorRecord(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64, exp deskSnapshotExpectation) (*types.DeskTrajectorySnapshot, error) {
	wantAction := durableSnapshotAnchorAction
	if wantVer == 1 {
		wantAction = durableSnapshotAction
	}
	return verifyDeskRecordWithAction(rec, computerID, wantRecID, wantVer, exp, wantAction, snapshotAnchorRecordID)
}

func verifyDeskRecordWithAction(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64, exp deskSnapshotExpectation, wantAction string, canonicalIDFn func(string, uint64) string) (*types.DeskTrajectorySnapshot, error) {
	if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
		return nil, fmt.Errorf("desk trajectory snapshot %s missing", wantRecID)
	}
	if strings.TrimSpace(exp.deskID) == "" {
		return nil, fmt.Errorf("desk trajectory snapshot %s requires non-empty desk id", wantRecID)
	}
	if rec.RecordID != wantRecID {
		return nil, fmt.Errorf("desk trajectory snapshot id %q does not match requested %q", rec.RecordID, wantRecID)
	}
	if strings.TrimSpace(computerID) != "" && rec.ComputerID != computerID {
		return nil, fmt.Errorf("desk trajectory snapshot %s computer_id %q does not match %q", wantRecID, rec.ComputerID, computerID)
	}
	lr := rec.Learning
	if lr.DecisionID != wantRecID {
		return nil, fmt.Errorf("desk trajectory snapshot %s decision_id %q does not match record id", wantRecID, lr.DecisionID)
	}
	if lr.Action != wantAction {
		return nil, fmt.Errorf("desk trajectory snapshot %s action %q is not %q", wantRecID, lr.Action, wantAction)
	}
	if lr.Desk != exp.deskID || lr.SubjectRef != exp.deskID {
		return nil, fmt.Errorf("desk trajectory snapshot %s desk/subject %q/%q does not match %q", wantRecID, lr.Desk, lr.SubjectRef, exp.deskID)
	}
	dt := lr.DeskTrajectory
	if dt.Schema != DurableTrajectorySchema {
		return nil, fmt.Errorf("desk trajectory snapshot %s envelope schema %q is not %q", wantRecID, dt.Schema, DurableTrajectorySchema)
	}
	if dt.DeskID != exp.deskID {
		return nil, fmt.Errorf("desk trajectory snapshot %s desk_id %q does not match %q", wantRecID, dt.DeskID, exp.deskID)
	}
	if exp.role != "" {
		if dt.Role != exp.role {
			return nil, fmt.Errorf("desk trajectory snapshot %s role %q does not match %q", wantRecID, dt.Role, exp.role)
		}
	} else if dt.Role != deskmanifest.Beat && dt.Role != "desk" {
		return nil, fmt.Errorf("desk trajectory snapshot %s role %q is not a beat desk role", wantRecID, dt.Role)
	}
	if exp.beatSlug != "" && dt.BeatSlug != exp.beatSlug {
		return nil, fmt.Errorf("desk trajectory snapshot %s beat_slug %q does not match %q", wantRecID, dt.BeatSlug, exp.beatSlug)
	}
	if dt.StateVersion == 0 {
		return nil, fmt.Errorf("desk trajectory snapshot %s has zero state version", wantRecID)
	}
	if wantVer > 0 && dt.StateVersion != wantVer {
		return nil, fmt.Errorf("desk trajectory snapshot %s state version %d does not match expected %d", wantRecID, dt.StateVersion, wantVer)
	}
	canonicalID := canonicalIDFn(exp.deskID, dt.StateVersion)
	if wantRecID != canonicalID {
		return nil, fmt.Errorf("desk trajectory snapshot %q does not match canonical id %q for desk %q version %d", wantRecID, canonicalID, exp.deskID, dt.StateVersion)
	}
	return dt, nil
}

func verifyDeskSnapshotPayload(s *durableDeskSnapshot, exp deskSnapshotExpectation) error {
	if s == nil {
		return fmt.Errorf("nil desk baseline snapshot for %s", exp.deskID)
	}
	if s.ID == "" || s.ID != exp.deskID {
		return fmt.Errorf("desk baseline id %q does not match %q", s.ID, exp.deskID)
	}
	if exp.beatSlug != "" && s.Slug != exp.beatSlug {
		return fmt.Errorf("desk baseline slug %q does not match %q", s.Slug, exp.beatSlug)
	}
	for _, inc := range s.Incidents {
		if inc.BeatID != "" && inc.BeatID != exp.deskID {
			return fmt.Errorf("desk %s baseline incident %q carries foreign beat_id %q", exp.deskID, inc.ID, inc.BeatID)
		}
		if exp.beatSlug != "" && inc.BeatSlug != "" && inc.BeatSlug != exp.beatSlug {
			return fmt.Errorf("desk %s baseline incident %q carries foreign beat_slug %q", exp.deskID, inc.ID, inc.BeatSlug)
		}
	}
	return nil
}

func verifyDeskDeltaPayload(d *durableDeskDelta, schema string, exp deskSnapshotExpectation) error {
	if d == nil {
		return fmt.Errorf("nil desk delta for %s", exp.deskID)
	}
	if d.Schema != schema {
		return fmt.Errorf("desk %s delta schema %q mismatch %q", exp.deskID, d.Schema, schema)
	}
	if d.Schema != durableDeskDeltaSchema && !(d.Schema == legacyDeskDeltaSchema && len(d.IncidentChanges) == 0) {
		return fmt.Errorf("desk %s delta schema %q incompatible with payload", exp.deskID, d.Schema)
	}
	if d.ID == "" || d.ID != exp.deskID {
		return fmt.Errorf("desk delta id %q does not match %q", d.ID, exp.deskID)
	}
	if exp.beatSlug != "" && d.Slug != exp.beatSlug {
		return fmt.Errorf("desk delta slug %q does not match %q", d.Slug, exp.beatSlug)
	}
	for _, inc := range d.IncidentsUpsert {
		if inc.BeatID != "" && inc.BeatID != exp.deskID {
			return fmt.Errorf("desk %s delta upsert incident %q carries foreign beat_id %q", exp.deskID, inc.ID, inc.BeatID)
		}
		if exp.beatSlug != "" && inc.BeatSlug != "" && inc.BeatSlug != exp.beatSlug {
			return fmt.Errorf("desk %s delta upsert incident %q carries foreign beat_slug %q", exp.deskID, inc.ID, inc.BeatSlug)
		}
	}
	for _, ch := range d.IncidentChanges {
		if ch.Current.BeatID != "" && ch.Current.BeatID != exp.deskID {
			return fmt.Errorf("desk %s delta incident change %q carries foreign beat_id %q", exp.deskID, ch.Current.ID, ch.Current.BeatID)
		}
		if exp.beatSlug != "" && ch.Current.BeatSlug != "" && ch.Current.BeatSlug != exp.beatSlug {
			return fmt.Errorf("desk %s delta incident change %q carries foreign beat_slug %q", exp.deskID, ch.Current.ID, ch.Current.BeatSlug)
		}
	}
	return nil
}

func verifyFrontSnapshotRecord(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64) (*types.DeskTrajectorySnapshot, error) {
	return verifyFrontRecordWithAction(rec, computerID, wantRecID, wantVer, durableSnapshotAction, snapshotRecordID)
}

func verifyFrontAnchorRecord(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64) (*types.DeskTrajectorySnapshot, error) {
	wantAction := durableSnapshotAnchorAction
	if wantVer == 1 {
		wantAction = durableSnapshotAction
	}
	return verifyFrontRecordWithAction(rec, computerID, wantRecID, wantVer, wantAction, snapshotAnchorRecordID)
}

func verifyFrontRecordWithAction(rec *types.CommitmentRecord, computerID, wantRecID string, wantVer uint64, wantAction string, canonicalIDFn func(string, uint64) string) (*types.DeskTrajectorySnapshot, error) {
	if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
		return nil, fmt.Errorf("front trajectory snapshot %s missing", wantRecID)
	}
	deskID := worldmachine.NewsroomFrontEntityID
	if rec.RecordID != wantRecID {
		return nil, fmt.Errorf("front trajectory snapshot id %q does not match requested %q", rec.RecordID, wantRecID)
	}
	if strings.TrimSpace(computerID) != "" && rec.ComputerID != computerID {
		return nil, fmt.Errorf("front trajectory snapshot %s computer_id %q does not match %q", wantRecID, rec.ComputerID, computerID)
	}
	lr := rec.Learning
	if lr.DecisionID != wantRecID {
		return nil, fmt.Errorf("front trajectory snapshot %s decision_id %q does not match record id", wantRecID, lr.DecisionID)
	}
	if lr.Action != wantAction {
		return nil, fmt.Errorf("front trajectory snapshot %s action %q is not %q", wantRecID, lr.Action, wantAction)
	}
	if lr.Desk != deskID || lr.SubjectRef != deskID {
		return nil, fmt.Errorf("front trajectory snapshot %s desk/subject %q/%q does not match %q", wantRecID, lr.Desk, lr.SubjectRef, deskID)
	}
	dt := lr.DeskTrajectory
	if dt.Schema != DurableTrajectorySchema {
		return nil, fmt.Errorf("front trajectory snapshot %s envelope schema %q is not %q", wantRecID, dt.Schema, DurableTrajectorySchema)
	}
	if dt.DeskID != deskID {
		return nil, fmt.Errorf("front trajectory snapshot %s desk_id %q does not match %q", wantRecID, dt.DeskID, deskID)
	}
	if dt.Role != deskmanifest.Front {
		return nil, fmt.Errorf("front trajectory snapshot %s role %q is not %q", wantRecID, dt.Role, deskmanifest.Front)
	}
	if dt.BeatSlug != "front" {
		return nil, fmt.Errorf("front trajectory snapshot %s beat_slug %q is not %q", wantRecID, dt.BeatSlug, "front")
	}
	if dt.StateVersion == 0 {
		return nil, fmt.Errorf("front trajectory snapshot %s has zero state version", wantRecID)
	}
	if wantVer > 0 && dt.StateVersion != wantVer {
		return nil, fmt.Errorf("front trajectory snapshot %s state version %d does not match expected %d", wantRecID, dt.StateVersion, wantVer)
	}
	canonicalID := canonicalIDFn(deskID, dt.StateVersion)
	if wantRecID != canonicalID {
		return nil, fmt.Errorf("front trajectory snapshot %q does not match canonical id %q for version %d", wantRecID, canonicalID, dt.StateVersion)
	}
	return dt, nil
}

func verifyFrontSnapshotPayload(s *durableFrontSnapshot) error {
	if s == nil {
		return fmt.Errorf("nil front baseline snapshot")
	}
	if s.DeskID != worldmachine.NewsroomFrontEntityID {
		return fmt.Errorf("front baseline desk_id %q does not match %q", s.DeskID, worldmachine.NewsroomFrontEntityID)
	}
	return nil
}

func applyFrontDeltaChecked(base *durableFrontSnapshot, d *durableFrontDelta) error {
	if base == nil || base.DeskID != worldmachine.NewsroomFrontEntityID {
		return fmt.Errorf("invalid front baseline for delta application")
	}
	if d == nil {
		return fmt.Errorf("nil front delta")
	}
	if d.Schema != durableFrontDeltaSchema {
		return fmt.Errorf("unknown front delta schema %q", d.Schema)
	}
	if d.DeskID != worldmachine.NewsroomFrontEntityID {
		return fmt.Errorf("front delta desk_id %q does not match %q", d.DeskID, worldmachine.NewsroomFrontEntityID)
	}
	applyFrontDelta(base, d)
	if base.DeskID != worldmachine.NewsroomFrontEntityID {
		return fmt.Errorf("front delta corrupted desk_id to %q", base.DeskID)
	}
	return nil
}

func verifyDurableTrajectoryRecord(
	traj types.TrajectoryRecord,
	ownerID, computerID, deskID, role, beatSlug string,
	wantEngineRecID string,
	wantVersion uint64,
	wantProcessedBatches int,
	wantAnchor *durableAnchorSpec,
) (durableTrajectoryMeta, error) {
	wantTID := deskTrajectoryID(ownerID, computerID, deskID)
	if traj.TrajectoryID != wantTID {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory id %q does not match %q", traj.TrajectoryID, wantTID)
	}
	if traj.OwnerID != ownerID || traj.ComputerID != computerID {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s owner/computer %q/%q does not match %q/%q", wantTID, traj.OwnerID, traj.ComputerID, ownerID, computerID)
	}
	refs := traj.SubjectRefs
	if refs["schema"] != DurableTrajectorySchema {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s schema %q is not %q", wantTID, refs["schema"], DurableTrajectorySchema)
	}
	if refs["desk_id"] != deskID {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s desk_id %q does not match %q", wantTID, refs["desk_id"], deskID)
	}
	if refs["role"] != role {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s role %q does not match %q", wantTID, refs["role"], role)
	}
	if refs["beat_slug"] != beatSlug {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s beat_slug %q does not match %q", wantTID, refs["beat_slug"], beatSlug)
	}
	if refs["owner_id"] != ownerID || refs["computer_id"] != computerID {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s ref owner/computer %q/%q does not match %q/%q", wantTID, refs["owner_id"], refs["computer_id"], ownerID, computerID)
	}
	engineRecID := strings.TrimSpace(refs["latest_engine_record"])
	if engineRecID == "" {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has no latest_engine_record", wantTID)
	}
	snapRecID := strings.TrimSpace(refs["latest_snapshot_record"])
	if snapRecID == "" {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has no latest_snapshot_record", wantTID)
	}
	verStr := strings.TrimSpace(refs["state_version"])
	stateVer, err := strconv.ParseUint(verStr, 10, 64)
	if err != nil || stateVer == 0 {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has invalid state_version %q", wantTID, verStr)
	}
	if wantVersion > 0 && stateVer != wantVersion {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s state_version %d does not match engine version %d", wantTID, stateVer, wantVersion)
	}
	if wantEngineRecID != "" && engineRecID != wantEngineRecID {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s latest_engine_record %q does not match %q", wantTID, engineRecID, wantEngineRecID)
	}
	if engineRecID != engineRecordID(stateVer) {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s latest_engine_record %q does not match state_version %d (%q)", wantTID, engineRecID, stateVer, engineRecordID(stateVer))
	}
	wantSnapID := snapshotRecordID(deskID, stateVer)
	if snapRecID != wantSnapID {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s latest_snapshot_record %q does not match canonical %q", wantTID, snapRecID, wantSnapID)
	}
	if wantProcessedBatches >= 0 {
		pbStr := strings.TrimSpace(refs["processed_batches"])
		pb, pbErr := strconv.Atoi(pbStr)
		if pbErr != nil || pb != wantProcessedBatches {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s processed_batches %q does not match engine %d", wantTID, pbStr, wantProcessedBatches)
		}
	}
	meta := durableTrajectoryMeta{
		engineRecID: engineRecID,
		snapRecID:   snapRecID,
		stateVer:    stateVer,
	}
	// Anchor refs must either all be present and valid, or all absent (legacy / pre-anchor).
	avStr := strings.TrimSpace(refs[durableAnchorVersionRef])
	aeRec := strings.TrimSpace(refs[durableAnchorEngineRef])
	asRec := strings.TrimSpace(refs[durableAnchorSnapshotRef])
	aeDig := strings.TrimSpace(refs[durableAnchorEngineDigestRef])
	asDig := strings.TrimSpace(refs[durableAnchorStateDigestRef])
	presentCount := 0
	for _, s := range []string{avStr, aeRec, asRec, aeDig, asDig} {
		if s != "" {
			presentCount++
		}
	}
	if presentCount != 0 && presentCount != 5 {
		return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has incomplete anchor refs (%d/5 present)", wantTID, presentCount)
	}
	if presentCount == 5 {
		anchorVer, aErr := strconv.ParseUint(avStr, 10, 64)
		if aErr != nil || anchorVer == 0 || anchorVer > stateVer {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has invalid anchor_version %q for state_version %d", wantTID, avStr, stateVer)
		}
		if wantAE := engineAnchorRecordID(anchorVer); aeRec != wantAE {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s anchor_engine_record %q does not match canonical %q", wantTID, aeRec, wantAE)
		}
		if wantAS := snapshotAnchorRecordID(deskID, anchorVer); asRec != wantAS {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s anchor_snapshot_record %q does not match canonical %q", wantTID, asRec, wantAS)
		}
		if !isValidSHA256Hex(aeDig) {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has malformed anchor_engine_digest %q", wantTID, aeDig)
		}
		if !isValidSHA256Hex(asDig) {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has malformed anchor_state_digest %q", wantTID, asDig)
		}
		meta.anchored = true
		meta.anchorVer = anchorVer
		meta.anchorEngineRecID = aeRec
		meta.anchorSnapRecID = asRec
		meta.anchorEngineDigest = aeDig
		meta.anchorStateDigest = asDig
	}
	if wantAnchor != nil {
		if meta.anchored != wantAnchor.anchored {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s anchored=%v disagrees with front anchored=%v", wantTID, meta.anchored, wantAnchor.anchored)
		}
		if meta.anchored {
			if meta.anchorVer != wantAnchor.anchorVer || meta.anchorEngineRecID != wantAnchor.anchorEngineRecID || meta.anchorEngineDigest != wantAnchor.anchorEngineDigest {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s anchor (%d/%s/%s) disagrees with front (%d/%s/%s)",
					wantTID, meta.anchorVer, meta.anchorEngineRecID, meta.anchorEngineDigest,
					wantAnchor.anchorVer, wantAnchor.anchorEngineRecID, wantAnchor.anchorEngineDigest)
			}
		}
	}
	// Intent, no-op audit, and authenticated batch-index refs live on the front trajectory only.
	inInbox := strings.TrimSpace(refs[durableIntentInboxRef])
	inSeqStr := strings.TrimSpace(refs[durableIntentInboxSeqRef])
	noInbox := strings.TrimSpace(refs[durableNoOpInboxRef])
	noSeqStr := strings.TrimSpace(refs[durableNoOpInboxSeqRef])
	noAuditDig := strings.TrimSpace(refs[durableNoOpAuditDigestRef])
	biRoot := strings.TrimSpace(refs[durableBatchIndexRootRef])
	biCountStr := strings.TrimSpace(refs[durableBatchIndexCountRef])
	if role == deskmanifest.Front {
		if (inInbox == "") != (inSeqStr == "") {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has incomplete intent inbox refs (%q / %q)", wantTID, inInbox, inSeqStr)
		}
		if inInbox != "" {
			wantInbox := newsroomIntentInbox(ownerID, computerID)
			if inInbox != wantInbox {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s intent_inbox %q does not match %q", wantTID, inInbox, wantInbox)
			}
			seq, sErr := strconv.ParseInt(inSeqStr, 10, 64)
			if sErr != nil || seq < 0 {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has invalid intent_inbox_seq %q", wantTID, inSeqStr)
			}
			meta.hasIntentInbox = true
			meta.intentInbox = inInbox
			meta.intentInboxSeq = seq
		}
		if (noInbox == "") != (noSeqStr == "") {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has incomplete noop inbox refs (%q / %q)", wantTID, noInbox, noSeqStr)
		}
		if noInbox != "" {
			wantNoInbox := newsroomNoOpInbox(ownerID, computerID)
			if noInbox != wantNoInbox {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s noop_inbox %q does not match %q", wantTID, noInbox, wantNoInbox)
			}
			seq, sErr := strconv.ParseInt(noSeqStr, 10, 64)
			if sErr != nil || seq < 0 {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has invalid noop_inbox_seq %q", wantTID, noSeqStr)
			}
			if seq == 0 {
				if noAuditDig != "" {
					return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has noop_audit_digest %q with zero noop_inbox_seq", wantTID, noAuditDig)
				}
			} else if !isValidSHA256Hex(noAuditDig) {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s missing or malformed noop_audit_digest %q for noop_inbox_seq %d", wantTID, noAuditDig, seq)
			}
			meta.hasNoOpInbox = true
			meta.noOpInbox = noInbox
			meta.noOpInboxSeq = seq
			meta.noOpAuditDigest = noAuditDig
		} else if noAuditDig != "" {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s carries noop_audit_digest %q without noop_inbox", wantTID, noAuditDig)
		}
		if biCountStr != "" {
			cnt, cErr := strconv.ParseUint(biCountStr, 10, 64)
			if cErr != nil {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s has invalid batch_index_count %q", wantTID, biCountStr)
			}
			if cnt == 0 {
				if biRoot != "" {
					return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s carries batch_index_root %q with zero batch_index_count", wantTID, biRoot)
				}
			} else if !isValidSHA256Hex(biRoot) {
				return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s missing or malformed batch_index_root %q for batch_index_count %d", wantTID, biRoot, cnt)
			}
			meta.hasBatchIndex = true
			meta.batchIndexRoot = biRoot
			meta.batchIndexCount = cnt
		} else if biRoot != "" {
			return durableTrajectoryMeta{}, fmt.Errorf("trajectory %s carries batch_index_root %q without batch_index_count", wantTID, biRoot)
		}
	} else if inInbox != "" || inSeqStr != "" || noInbox != "" || noSeqStr != "" || noAuditDig != "" || biRoot != "" || biCountStr != "" {
		return durableTrajectoryMeta{}, fmt.Errorf("beat trajectory %s unexpectedly carries intent/noop/batch-index refs", wantTID)
	}
	return meta, nil
}

func verifyRestoredLineage(e *Engine, saved *durableEngineSnapshot) error {
	if e == nil || saved == nil {
		return fmt.Errorf("durable newsroom: missing restored engine or snapshot")
	}
	if e.front == nil || e.front.deskID != worldmachine.NewsroomFrontEntityID {
		return fmt.Errorf("durable newsroom: restored front state missing or wrong desk id")
	}
	// Front edition lineage must match restored engine editions in order.
	if len(e.front.editions) != len(e.editions) {
		return fmt.Errorf("durable newsroom: front editions count %d does not match engine editions count %d", len(e.front.editions), len(e.editions))
	}
	for i, ed := range e.editions {
		if e.front.editions[i] != ed.ID {
			return fmt.Errorf("durable newsroom: front edition[%d] %q does not match engine edition %q", i, e.front.editions[i], ed.ID)
		}
	}

	// Collect all incidents across configured beat desks and verify per-desk
	// ownership, uniqueness, and order integrity.
	deskIncidents := map[string]*incidentState{}
	for _, deskID := range e.deskOrder {
		d := e.desks[deskID]
		if d == nil {
			return fmt.Errorf("durable newsroom: restored desk %s is nil", deskID)
		}
		if d.id != deskID {
			return fmt.Errorf("durable newsroom: restored desk id %q does not match %q", d.id, deskID)
		}
		if len(d.incidentOrder) != len(d.incidents) {
			return fmt.Errorf("durable newsroom: desk %s incident_order (%d) disagrees with incidents map (%d)", deskID, len(d.incidentOrder), len(d.incidents))
		}
		seenInDesk := map[string]bool{}
		for _, incID := range d.incidentOrder {
			if seenInDesk[incID] {
				return fmt.Errorf("durable newsroom: desk %s duplicate incident %q in incident_order", deskID, incID)
			}
			seenInDesk[incID] = true
			inc := d.incidents[incID]
			if inc == nil {
				return fmt.Errorf("durable newsroom: desk %s incident_order references missing incident %q", deskID, incID)
			}
			if inc.beatID != deskID || inc.beatSlug != d.slug {
				return fmt.Errorf("durable newsroom: desk %s incident %q carries mismatched beat %q/%q", deskID, incID, inc.beatID, inc.beatSlug)
			}
			if _, dup := deskIncidents[incID]; dup {
				return fmt.Errorf("durable newsroom: incident %q duplicated across desks", incID)
			}
			deskIncidents[incID] = inc
		}
	}

	// Engine IncidentOrder must account for every desk incident with no silent drops.
	e.incidentOrder = nil
	e.incidents = map[string]*incidentState{}
	for _, id := range saved.IncidentOrder {
		if _, dup := e.incidents[id]; dup {
			return fmt.Errorf("durable newsroom: duplicate incident %q in engine incident_order", id)
		}
		inc, ok := deskIncidents[id]
		if !ok {
			return fmt.Errorf("durable newsroom: engine incident %q missing from restored beat desks", id)
		}
		e.incidentOrder = append(e.incidentOrder, id)
		e.incidents[id] = inc
	}
	if len(e.incidents) != len(deskIncidents) {
		return fmt.Errorf("durable newsroom: restored desks hold %d incidents but engine incident_order tracks %d", len(deskIncidents), len(e.incidents))
	}

	for incID := range saved.StoryByIncident {
		if _, ok := e.incidents[incID]; !ok {
			return fmt.Errorf("durable newsroom: story_by_incident references missing incident %q", incID)
		}
	}
	// Revisions use the desk pointer directly, independently of the engine indexes.
	for id, inc := range e.incidents {
		pub := e.storyByIncident[id]
		if pub == nil {
			if inc.publicationID != "" || len(inc.publicationIDs) != 0 {
				return fmt.Errorf("durable newsroom: unpublished incident %q has a revision target", id)
			}
			continue
		}
		if pub.BeatID != inc.beatID || pub.BeatSlug != inc.beatSlug ||
			inc.publicationID != pub.PublicationID || len(inc.publicationIDs) != 1 || inc.publicationIDs[0] != pub.PublicationID {
			return fmt.Errorf("durable newsroom: inconsistent revision target for incident %q", id)
		}
	}
	for capID, capSt := range e.captures {
		if capSt == nil {
			continue
		}
		if capSt.incidentID != "" {
			if _, ok := e.incidents[capSt.incidentID]; !ok {
				return fmt.Errorf("durable newsroom: capture %q references missing incident %q", capID, capSt.incidentID)
			}
		}
		if capSt.beatID != "" {
			if _, ok := e.desks[capSt.beatID]; !ok {
				return fmt.Errorf("durable newsroom: capture %q references unknown beat %q", capID, capSt.beatID)
			}
		}
	}
	return nil
}

func normalizeDurableProjectionPath(raw string) (string, error) {
	path, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("durable newsroom: resolve projection path: %w", err)
	}
	if strings.ContainsAny(path, "?#%") {
		return "", errors.New("durable newsroom: projection path must be a plain filename")
	}
	return path, nil
}

func checkFreshProjectionAbsent(path string) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return fmt.Errorf("durable newsroom: fresh bootstrap requires absent projection %s: %w", path, os.ErrExist)
		}
		return fmt.Errorf("durable newsroom: cannot establish absence of projection %s: %w", path, err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return fmt.Errorf("durable newsroom: fresh bootstrap refuses stale projection sidecar %s%s: %w", path, suffix, os.ErrExist)
			}
			return fmt.Errorf("durable newsroom: cannot establish absence of projection %s: %w", suffix, err)
		}
	}
	return nil
}

func reserveFreshProjectionPath(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("durable newsroom: create projection directory: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return fmt.Errorf("durable newsroom: fresh bootstrap refuses stale projection sidecar %s%s: %w", path, suffix, os.ErrExist)
			}
			return fmt.Errorf("durable newsroom: cannot establish absence of projection %s: %w", suffix, err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("durable newsroom: reserve fresh projection: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("durable newsroom: close reserved fresh projection: %w", err)
	}
	return nil
}

func verifyFreshProjectionEmpty(ctx context.Context, proj *editorial.Projection) (editorial.Cursor, error) {
	cur, err := proj.Cursor(ctx)
	if err != nil {
		return editorial.Cursor{}, fmt.Errorf("read projection cursor: %w", err)
	}
	if cur.HeadSequence != 0 || cur.EventCount != 0 || cur.HeadDigest != "" {
		return editorial.Cursor{}, fmt.Errorf("durable newsroom: fresh bootstrap requires empty projection cursor, got seq=%d events=%d", cur.HeadSequence, cur.EventCount)
	}
	evs, err := proj.Events(ctx)
	if err != nil {
		return editorial.Cursor{}, fmt.Errorf("read fresh projection events: %w", err)
	}
	if len(evs) != 0 {
		return editorial.Cursor{}, fmt.Errorf("durable newsroom: fresh bootstrap requires empty projection log, got %d events", len(evs))
	}
	return cur, nil
}

func verifyGuestFreshForScope(ctx context.Context, guest *choirstore.Store, sc Scenario) error {
	for _, spec := range sc.Beats {
		slug, err := worldmachine.NormalizeBeatSlug(spec.Slug)
		if err != nil {
			continue
		}
		deskID := worldmachine.NewsroomBeatEntityID(slug)
		tid := deskTrajectoryID(sc.OwnerID, sc.ComputerID, deskID)
		if _, err := guest.GetTrajectory(ctx, sc.OwnerID, tid); err == nil {
			return fmt.Errorf("durable newsroom: incomplete guest store missing front trajectory while beat trajectory %s exists", tid)
		} else if !errors.Is(err, choirstore.ErrNotFound) {
			return fmt.Errorf("durable newsroom: check beat trajectory %s: %w", tid, err)
		}
	}
	if rec, err := guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, engineRecordID(1)); err != nil {
		return fmt.Errorf("durable newsroom: check baseline engine record: %w", err)
	} else if rec != nil {
		return fmt.Errorf("durable newsroom: incomplete guest store missing front trajectory while %s exists", engineRecordID(1))
	}
	if intents, err := guest.ListCommitmentRecordsBySubjectRef(ctx, sc.OwnerID, sc.ComputerID, "record_kind", durableBatchIntentKind, 1); err != nil {
		return fmt.Errorf("durable newsroom: check batch intents: %w", err)
	} else if len(intents) > 0 {
		return fmt.Errorf("durable newsroom: incomplete guest store missing front trajectory while batch intent %s exists", intents[0].RecordID)
	}
	if headSeq, err := guest.InboxHead(ctx, sc.OwnerID, sc.ComputerID, newsroomIntentInbox(sc.OwnerID, sc.ComputerID)); err != nil {
		return fmt.Errorf("durable newsroom: check intent inbox head: %w", err)
	} else if headSeq > 0 {
		return fmt.Errorf("durable newsroom: incomplete guest store missing front trajectory while intent inbox head is %d", headSeq)
	}
	if headSeq, err := guest.InboxHead(ctx, sc.OwnerID, sc.ComputerID, newsroomNoOpInbox(sc.OwnerID, sc.ComputerID)); err != nil {
		return fmt.Errorf("durable newsroom: check noop inbox head: %w", err)
	} else if headSeq > 0 {
		return fmt.Errorf("durable newsroom: incomplete guest store missing front trajectory while noop inbox head is %d", headSeq)
	}
	if nodes, err := guest.ListCommitmentRecordsBySubjectRef(ctx, sc.OwnerID, sc.ComputerID, "record_kind", durableBatchIndexNodeKind, 1); err != nil {
		return fmt.Errorf("durable newsroom: check batch index nodes: %w", err)
	} else if len(nodes) > 0 {
		return fmt.Errorf("durable newsroom: incomplete guest store missing front trajectory while batch index node %s exists", nodes[0].RecordID)
	}
	return nil
}

// measureDurableColdReload executes the exact cold-reload chain, intent inbox,
// and editorial projection reads against an existing disposable guest store and
// returns observed read counts and decoded byte sizes.
func measureDurableColdReload(ctx context.Context, sc Scenario, opts DurableOptions) (durableReloadMetrics, error) {
	sc, err := normalizeScenario(sc)
	if err != nil {
		return durableReloadMetrics{}, err
	}
	start := time.Now()
	guest, err := openGuestStore(opts.GuestStorePath, false)
	if err != nil {
		return durableReloadMetrics{}, err
	}
	defer guest.Close()

	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
	traj, err := guest.GetTrajectory(ctx, sc.OwnerID, frontTID)
	if err != nil {
		return durableReloadMetrics{}, err
	}
	frontMeta, err := verifyDurableTrajectoryRecord(
		traj, sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID, deskmanifest.Front, "front", "", 0, -1, nil,
	)
	if err != nil {
		return durableReloadMetrics{}, err
	}
	saved, tailJournal, anchorCursor, baseVer, engineReads, engineAnchorBytes, engineTotalBytes, err := loadEngineCheckpointChainAnchored(ctx, guest, sc.OwnerID, sc.ComputerID, frontMeta)
	if err != nil {
		return durableReloadMetrics{}, err
	}
	_, frontReads, frontAnchorBytes, frontTotalBytes, err := loadFrontSnapshotChainMeasured(ctx, guest, sc.OwnerID, sc.ComputerID, frontMeta.snapRecID, frontSnapshotExpectation{
		expectedVersion:   saved.PersistVersion,
		baseVersion:       baseVer,
		anchored:          frontMeta.anchored,
		anchorRecID:       frontMeta.anchorSnapRecID,
		anchorStateDigest: frontMeta.anchorStateDigest,
	})
	if err != nil {
		return durableReloadMetrics{}, err
	}
	anchorSpec := frontMeta.anchorSpec()
	deskReads := 0
	deskCount := 0
	deskAnchorBytes := 0
	deskTotalBytes := 0
	for _, spec := range sc.Beats {
		slug, slugErr := worldmachine.NormalizeBeatSlug(spec.Slug)
		if slugErr != nil {
			continue
		}
		deskID := worldmachine.NewsroomBeatEntityID(slug)
		tid := deskTrajectoryID(sc.OwnerID, sc.ComputerID, deskID)
		deskTraj, err := guest.GetTrajectory(ctx, sc.OwnerID, tid)
		if err != nil {
			return durableReloadMetrics{}, err
		}
		deskMeta, err := verifyDurableTrajectoryRecord(
			deskTraj, sc.OwnerID, sc.ComputerID, deskID, deskmanifest.Beat, slug, frontMeta.engineRecID, saved.PersistVersion, saved.ProcessedBatches, &anchorSpec,
		)
		if err != nil {
			return durableReloadMetrics{}, err
		}
		_, n, aBytes, tBytes, err := loadDeskSnapshotChainMeasured(ctx, guest, sc.OwnerID, sc.ComputerID, deskMeta.snapRecID, deskSnapshotExpectation{
			deskID:            deskID,
			role:              deskmanifest.Beat,
			beatSlug:          slug,
			expectedVersion:   saved.PersistVersion,
			baseVersion:       baseVer,
			anchored:          deskMeta.anchored,
			anchorRecID:       deskMeta.anchorSnapRecID,
			anchorStateDigest: deskMeta.anchorStateDigest,
		})
		if err != nil {
			return durableReloadMetrics{}, err
		}
		deskReads += n
		deskAnchorBytes += aBytes
		deskTotalBytes += tBytes
		deskCount++
	}
	var intentHead int64
	var intentsListed int
	tailIndexReads := 0
	interruptedIndexReads := 0
	interruptedReads := 0
	interruptedBytes := 0
	if saved.IntentInbox != "" {
		intentHead, err = guest.InboxHead(ctx, sc.OwnerID, sc.ComputerID, saved.IntentInbox)
		if err != nil {
			return durableReloadMetrics{}, err
		}
		if saved.IntentInboxSeq > intentHead {
			return durableReloadMetrics{}, fmt.Errorf("durable newsroom: checkpoint intent_inbox_seq %d exceeds inbox head %d", saved.IntentInboxSeq, intentHead)
		}
		uncommitted, err := guest.ListInboxRecords(ctx, sc.OwnerID, sc.ComputerID, saved.IntentInbox, saved.IntentInboxSeq, 0)
		if err != nil {
			return durableReloadMetrics{}, err
		}
		intentsListed = len(uncommitted)
		if saved.BatchIndexRoot != "" {
			for i, rec := range uncommitted {
				intent, err := verifyBatchIntentRecord(rec, sc.OwnerID, sc.ComputerID, "", saved.IntentInbox, saved.IntentInboxSeq+int64(i)+1, true)
				if err != nil {
					return durableReloadMetrics{}, err
				}
				_, found, reads, err := lookupBatchIndexEntry(ctx, guest, sc.OwnerID, sc.ComputerID, saved.BatchIndexRoot, intent.BatchID)
				if err != nil {
					return durableReloadMetrics{}, err
				}
				if found {
					return durableReloadMetrics{}, fmt.Errorf("indexed batch %q in uncommitted tail", intent.BatchID)
				}
				tailIndexReads += reads
			}
		}
		for _, ib := range saved.InterruptedBatches {
			if saved.BatchIndexRoot != "" {
				entry, found, reads, err := lookupBatchIndexEntry(ctx, guest, sc.OwnerID, sc.ComputerID, saved.BatchIndexRoot, ib.ID)
				if err != nil {
					return durableReloadMetrics{}, err
				}
				if !found || entry.Status != durableBatchIndexStatusInt || entry.InputRecordID != ib.InputRecordID || entry.BatchDigest != ib.Digest {
					return durableReloadMetrics{}, fmt.Errorf("retained interrupted batch %q disagrees with index", ib.ID)
				}
				interruptedIndexReads += reads
			}
			rec, err := guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, ib.InputRecordID)
			if err != nil || rec == nil {
				return durableReloadMetrics{}, fmt.Errorf("missing retained interrupted intent %s: %v", ib.InputRecordID, err)
			}
			interruptedReads++
			interruptedBytes += len(rec.Observation.Excerpt)
		}
	} else {
		legacyIntents, err := listCommitmentRecordsBySubjectRefAll(ctx, guest, sc.OwnerID, sc.ComputerID, "record_kind", durableBatchIntentKind)
		if err != nil {
			return durableReloadMetrics{}, err
		}
		intentsListed = len(legacyIntents)
	}
	if saved.NoOpInbox != "" {
		noOpHead, err := guest.InboxHead(ctx, sc.OwnerID, sc.ComputerID, saved.NoOpInbox)
		if err != nil {
			return durableReloadMetrics{}, err
		}
		if noOpHead != saved.NoOpInboxSeq {
			return durableReloadMetrics{}, fmt.Errorf("durable newsroom: checkpoint noop_inbox_seq %d does not match inbox head %d", saved.NoOpInboxSeq, noOpHead)
		}
	}
	batchIndexRootReads, err := verifyBatchIndexRoot(ctx, guest, sc.OwnerID, sc.ComputerID, saved.BatchIndexRoot, saved.BatchIndexCount)
	if err != nil {
		return durableReloadMetrics{}, err
	}
	projEventsRead := 0
	if strings.TrimSpace(opts.ProjectionPath) != "" {
		if _, statErr := os.Stat(opts.ProjectionPath); statErr == nil {
			proj, pErr := editorial.Open(opts.ProjectionPath)
			if pErr != nil {
				return durableReloadMetrics{}, pErr
			}
			cur, cErr := proj.Cursor(ctx)
			if cErr == nil && cur.HeadSequence == saved.ProjectionCursor.HeadSequence {
				if len(tailJournal) > 0 {
					evs, eErr := proj.EventsSince(ctx, tailJournal[0].Sequence)
					if eErr != nil {
						_ = proj.Close()
						return durableReloadMetrics{}, eErr
					}
					projEventsRead = len(evs)
				} else if cur.HeadSequence > 0 {
					evs, eErr := proj.EventsSince(ctx, cur.HeadSequence)
					if eErr != nil {
						_ = proj.Close()
						return durableReloadMetrics{}, eErr
					}
					projEventsRead = len(evs)
				}
			} else if cErr == nil && cur.HeadSequence < saved.ProjectionCursor.HeadSequence && cur.HeadSequence >= anchorCursor.HeadSequence && len(tailJournal) > 0 {
				evs, eErr := proj.EventsSince(ctx, tailJournal[0].Sequence)
				if eErr != nil {
					_ = proj.Close()
					return durableReloadMetrics{}, eErr
				}
				projEventsRead = len(evs)
			}
			_ = proj.Close()
		}
	}
	return durableReloadMetrics{
		PersistVersion:              saved.PersistVersion,
		BaseVersion:                 baseVer,
		Anchored:                    frontMeta.anchored,
		EngineRecordsRead:           engineReads,
		FrontRecordsRead:            frontReads,
		DeskRecordsRead:             deskReads,
		DeskCount:                   deskCount,
		TotalSnapshotRecords:        engineReads + frontReads + deskReads,
		IntentInboxHead:             intentHead,
		IntentInboxCursor:           saved.IntentInboxSeq,
		BatchIntentsListed:          intentsListed,
		TailIndexReads:              tailIndexReads,
		InterruptedIndexReads:       interruptedIndexReads,
		InterruptedBatchIntentsRead: interruptedReads,
		InterruptedBatchIntentBytes: interruptedBytes,
		BatchIndexRootReads:         batchIndexRootReads,
		ProjectionJournalEvents:     len(tailJournal),
		ProjectionEventsRead:        projEventsRead,
		EngineAnchorBytes:           engineAnchorBytes,
		FrontAnchorBytes:            frontAnchorBytes,
		DeskAnchorBytes:             deskAnchorBytes,
		TotalSnapshotBytes:          engineTotalBytes + frontTotalBytes + deskTotalBytes,
		Elapsed:                     time.Since(start),
	}, nil
}
