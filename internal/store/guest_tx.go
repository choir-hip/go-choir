package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// ErrCommitmentRecordConflict is returned when a deterministic commitment
// record id already exists with different body content. Re-transmitting the
// same record id and body stays an idempotent no-op.
var ErrCommitmentRecordConflict = errors.New("store: commitment record content conflicts with existing record")

// GuestTx stages world-machine, commitment-record, learning-inbox and
// trajectory writes on an in-memory objectgraph.StagedStore and flushes them
// through the guest store's existing atomic conditional batch transaction.
// A crash before Commit leaves the guest store unchanged; Commit either lands
// every staged write or none of them.
type GuestTx struct {
	s          *Store
	ownerID    string
	computerID string
	staged     *objectgraph.StagedStore
	wm         *worldmachine.Store
}

// BeginGuestTx opens a staged guest transaction scoped to one owner/computer.
func (s *Store) BeginGuestTx(ownerID, computerID string) *GuestTx {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	var read, write objectgraph.Store
	if s != nil {
		if s.ogStore != nil {
			write = s.ogStore
		}
		if s.ogReadStore != nil {
			read = s.ogReadStore
		} else {
			read = write
		}
	}
	staged := objectgraph.NewStagedStore(read, write)
	tx := &GuestTx{s: s, ownerID: ownerID, computerID: computerID, staged: staged}
	if s != nil && write != nil {
		tx.wm = worldmachine.NewStoreReadWrite(staged, staged, worldmachine.Scope{OwnerID: ownerID, ComputerID: computerID}, nil)
	}
	return tx
}

// Staged exposes the overlay for diagnostics/tests.
func (tx *GuestTx) Staged() *objectgraph.StagedStore {
	if tx == nil {
		return nil
	}
	return tx.staged
}

// WorldMachine returns a worldmachine.Store whose reads and writes see the
// staged overlay over this transaction's guest store scope. The snapshot cache
// is deliberately disabled: the real cache is invalidated on Commit.
func (tx *GuestTx) WorldMachine() *worldmachine.Store {
	if tx == nil {
		return nil
	}
	return tx.wm
}

// Commit flushes every staged object, edge and base compare condition in ONE
// existing guest SQLite conditional-batch transaction.
func (tx *GuestTx) Commit(ctx context.Context) error {
	if tx == nil || tx.s == nil || tx.s.ogStore == nil {
		return fmt.Errorf("guest tx: store not initialized")
	}
	if tx.ownerID == "" || tx.computerID == "" {
		return fmt.Errorf("guest tx: owner_id and computer_id are required")
	}
	return tx.staged.Commit(ctx, tx.s.ogStore)
}

func (tx *GuestTx) checkScope(ownerID, computerID string) error {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID != tx.ownerID || (computerID != "" && computerID != tx.computerID) {
		return fmt.Errorf("guest tx: write for (%s,%s) does not match transaction scope (%s,%s)", ownerID, computerID, tx.ownerID, tx.computerID)
	}
	return nil
}

// AppendCommitmentRecord stages a commitment record under the same
// deterministic identity as Store.AppendCommitmentRecord, but refuses a
// different body under an existing record id instead of silently keeping the
// old body. at fixes provenance timestamps for deterministic retries; zero
// uses the current UTC time.
func (tx *GuestTx) AppendCommitmentRecord(ctx context.Context, ownerID, computerID string, rec types.CommitmentRecord, at time.Time) (string, error) {
	if tx == nil || tx.s == nil || tx.staged == nil {
		return "", fmt.Errorf("guest tx: not initialized")
	}
	if err := tx.checkScope(ownerID, computerID); err != nil {
		return "", err
	}
	if rec.RecordID == "" {
		return "", fmt.Errorf("commitment record requires a record_id")
	}
	if rec.Provenance.AgentID == "" {
		return "", fmt.Errorf("commitment record %s requires a committing agent", rec.RecordID)
	}
	if err := types.CheckAutoradioLabel(rec); err != nil {
		return "", err
	}
	if err := types.CheckChatLabel(rec); err != nil {
		return "", err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	stamp := at.Format(time.RFC3339Nano)
	metadata := map[string]any{
		"record_id":   rec.RecordID,
		"agent_id":    rec.Provenance.AgentID,
		"model_id":    rec.Provenance.ModelID,
		"discrepancy": string(rec.Discrepancy),
		"schema_id":   rec.SchemaID,
		"created_at":  stamp,
		"updated_at":  stamp,
	}
	obj, err := lifecycleObject(ogKindCommitmentRecord, tx.ownerID, tx.computerID, rec.RecordID, rec, metadata, at, at)
	if err != nil {
		return "", err
	}
	existing, err := tx.staged.GetObject(ctx, obj.CanonicalID)
	if err == nil {
		if !bytes.Equal(existing.Body, obj.Body) {
			return "", fmt.Errorf("%w: %s", ErrCommitmentRecordConflict, rec.RecordID)
		}
		return obj.CanonicalID, nil
	}
	if !errors.Is(err, objectgraph.ErrNotFound) {
		return "", err
	}
	cond := []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}
	if err := tx.staged.PutBatchConditional(ctx, cond, objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			// A concurrent/matching record existed in the base store.
			existing, getErr := tx.staged.GetObject(ctx, obj.CanonicalID)
			if getErr == nil && bytes.Equal(existing.Body, obj.Body) {
				return obj.CanonicalID, nil
			}
			return "", fmt.Errorf("%w: %s", ErrCommitmentRecordConflict, rec.RecordID)
		}
		return "", err
	}
	return obj.CanonicalID, nil
}

// inboxStageKey is confined to one synchronous planning call. Reads of
// command receipts, heads, records and cursors must use the same overlay.
type inboxStageKey struct{}

func inboxStage(ctx context.Context) *objectgraph.StagedStore {
	stage, _ := ctx.Value(inboxStageKey{}).(*objectgraph.StagedStore)
	return stage
}

// CommitInboxRecords stages one idempotent inbox command using the store's
// existing planner (planInboxCommand) and replays a previously committed
// command receipt with the same digest. The planned record/wake/head objects
// join the caller's single guest transaction.
func (tx *GuestTx) CommitInboxRecords(ctx context.Context, req types.CommitInboxRecordsRequest) (types.InboxCommitReceipt, error) {
	if tx == nil || tx.s == nil || tx.staged == nil {
		return types.InboxCommitReceipt{}, fmt.Errorf("guest tx: not initialized")
	}
	if tx.s.ogStore == nil {
		return types.InboxCommitReceipt{}, fmt.Errorf("guest tx: object graph not initialized")
	}
	if err := tx.checkScope(req.OwnerID, req.ComputerID); err != nil {
		return types.InboxCommitReceipt{}, err
	}
	ctx = context.WithValue(ctx, inboxStageKey{}, tx.staged)
	req.OwnerID, req.ComputerID = tx.ownerID, tx.computerID
	req, err := normalizeInboxCommand(req)
	if err != nil {
		return types.InboxCommitReceipt{}, err
	}
	if replay, found, err := tx.s.replayInboxCommand(ctx, req.OwnerID, req.ComputerID, req.CommandID, req.CommandDigest); found || err != nil {
		return replay, err
	}
	now := time.Now().UTC()
	objects, conditions, openings, receipt, err := tx.s.planInboxCommand(ctx, req, now)
	if err != nil {
		return types.InboxCommitReceipt{}, err
	}
	if len(openings) > 0 {
		return types.InboxCommitReceipt{}, fmt.Errorf("guest tx: inbox command %s opens stories which this transaction does not support", req.CommandID)
	}
	if err := tx.staged.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			if replay, found, replayErr := tx.s.replayInboxCommand(ctx, req.OwnerID, req.ComputerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
				return replay, replayErr
			}
		}
		return types.InboxCommitReceipt{}, err
	}
	return receipt, nil
}

// CreateTrajectoryIfAbsent stages a choir.trajectory record if its canonical id
// is absent. An existing record with different content is refused so a
// changed body can never hide under the same trajectory id.
func (tx *GuestTx) CreateTrajectoryIfAbsent(ctx context.Context, rec types.TrajectoryRecord) (types.TrajectoryRecord, error) {
	if tx == nil || tx.staged == nil {
		return types.TrajectoryRecord{}, fmt.Errorf("guest tx: not initialized")
	}
	if err := tx.checkScope(rec.OwnerID, rec.ComputerID); err != nil {
		return types.TrajectoryRecord{}, err
	}
	rec.TrajectoryID = strings.TrimSpace(rec.TrajectoryID)
	if rec.TrajectoryID == "" {
		return types.TrajectoryRecord{}, fmt.Errorf("create trajectory: trajectory_id is required")
	}
	if rec.Kind == "" {
		rec.Kind = types.TrajectoryKindTask
	}
	if rec.Status == "" {
		rec.Status = types.TrajectoryLive
	}
	suffix := objectgraph.StableSuffixFromKey(rec.TrajectoryID)
	canonicalID, err := objectgraph.BuildCanonicalID(ogKindTrajectory, rec.OwnerID, suffix)
	if err != nil {
		return types.TrajectoryRecord{}, err
	}
	if existing, err := tx.staged.GetObject(ctx, canonicalID); err == nil {
		var existingRec types.TrajectoryRecord
		if err := ogDecode(existing, &existingRec); err != nil {
			return types.TrajectoryRecord{}, err
		}
		if strings.TrimSpace(existingRec.OwnerID) != rec.OwnerID || strings.TrimSpace(existingRec.ComputerID) != rec.ComputerID {
			return types.TrajectoryRecord{}, fmt.Errorf("%w: trajectory %s scope mismatch", ErrConcurrentStateChange, rec.TrajectoryID)
		}
		// Retry omitted timestamps against the original generated values. Every
		// explicit field must match the complete persisted representation.
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = existingRec.CreatedAt
		}
		if rec.UpdatedAt.IsZero() {
			rec.UpdatedAt = existingRec.UpdatedAt
		}
		before, err := json.Marshal(existingRec)
		if err != nil {
			return types.TrajectoryRecord{}, err
		}
		after, err := json.Marshal(rec)
		if err != nil {
			return types.TrajectoryRecord{}, err
		}
		if !bytes.Equal(before, after) {
			return types.TrajectoryRecord{}, fmt.Errorf("%w: trajectory %s content conflicts with existing trajectory", ErrConcurrentStateChange, rec.TrajectoryID)
		}
		return existingRec, nil
	} else if !errors.Is(err, objectgraph.ErrNotFound) {
		return types.TrajectoryRecord{}, err
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}
	bodyJSON, err := json.Marshal(rec)
	if err != nil {
		return types.TrajectoryRecord{}, fmt.Errorf("marshal trajectory: %w", err)
	}
	metaJSON, err := objectgraph.NormalizeMetadata(trajectoryMetadata(rec))
	if err != nil {
		return types.TrajectoryRecord{}, err
	}
	obj := objectgraph.Object{
		CanonicalID: canonicalID, ObjectKind: ogKindTrajectory,
		OwnerID: rec.OwnerID, ComputerID: rec.ComputerID,
		ContentHash: objectgraph.ContentHash(ogKindTrajectory, bodyJSON, metaJSON),
		Body:        bodyJSON, Metadata: metaJSON,
		CreatedAt: rec.CreatedAt.UTC(), UpdatedAt: rec.UpdatedAt.UTC(),
	}
	cond := []objectgraph.ObjectCondition{{CanonicalID: canonicalID, Exists: false}}
	if err := tx.staged.PutBatchConditional(ctx, cond, objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
		return types.TrajectoryRecord{}, err
	}
	return rec, nil
}

// UpdateTrajectorySubjectRefs stages the same merge patch as
// Store.UpdateTrajectorySubjectRefs on the staged overlay with a content-hash
// CAS condition against the base object.
func (tx *GuestTx) UpdateTrajectorySubjectRefs(ctx context.Context, ownerID, trajectoryID string, patch map[string]string, at time.Time) (types.TrajectoryRecord, error) {
	if tx == nil || tx.staged == nil {
		return types.TrajectoryRecord{}, fmt.Errorf("guest tx: not initialized")
	}
	if err := tx.checkScope(ownerID, tx.computerID); err != nil {
		return types.TrajectoryRecord{}, err
	}
	trajectoryID = strings.TrimSpace(trajectoryID)
	if trajectoryID == "" {
		return types.TrajectoryRecord{}, fmt.Errorf("update trajectory: trajectory_id is required")
	}
	canonicalID, err := objectgraph.BuildCanonicalID(ogKindTrajectory, tx.ownerID, objectgraph.StableSuffixFromKey(trajectoryID))
	if err != nil {
		return types.TrajectoryRecord{}, err
	}
	obj, err := tx.staged.GetObject(ctx, canonicalID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return types.TrajectoryRecord{}, ErrNotFound
		}
		return types.TrajectoryRecord{}, err
	}
	var rec types.TrajectoryRecord
	if err := ogDecode(obj, &rec); err != nil {
		return types.TrajectoryRecord{}, err
	}
	if rec.OwnerID != tx.ownerID || strings.TrimSpace(rec.ComputerID) != tx.computerID || rec.TrajectoryID != trajectoryID {
		return types.TrajectoryRecord{}, ErrNotFound
	}
	if len(patch) == 0 {
		return rec, nil
	}
	if rec.SubjectRefs == nil {
		rec.SubjectRefs = map[string]string{}
	}
	changed := false
	for key, value := range patch {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		if rec.SubjectRefs[key] == value {
			continue
		}
		rec.SubjectRefs[key] = value
		changed = true
	}
	if !changed {
		return rec, nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	rec.UpdatedAt = at
	updated, err := trajectoryObject(rec, obj)
	if err != nil {
		return types.TrajectoryRecord{}, err
	}
	updated.ContentHash = objectgraph.ContentHash(ogKindTrajectory, updated.Body, updated.Metadata)
	cond := []objectgraph.ObjectCondition{{
		CanonicalID:         obj.CanonicalID,
		Exists:              true,
		ExpectedContentHash: obj.ContentHash,
		AllowTombstone:      obj.Tombstone,
	}}
	if err := tx.staged.PutBatchConditional(ctx, cond, objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		return types.TrajectoryRecord{}, err
	}
	return rec, nil
}
