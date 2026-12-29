package newsroom

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// durableHooks is a deterministic failure-injection seam at the actual durable
// commit boundaries: batch intent, research precommit, research report,
// guest checkpoint (worldmachine + learning/trajectory + engine delta in one
// transaction), editorial projection commit, and recovery closure commit.
type durableHooks struct {
	BeforeIntent           func(batchID string) error
	AfterIntent            func(batchID string) error
	BeforePrecommit        func(batchID, questionKey string) error
	AfterPrecommit         func(batchID, questionKey string) error
	BeforeReport           func(batchID, questionKey, recordID string) error
	AfterReport            func(batchID, questionKey, recordID string) error
	BeforeCheckpointCommit func(batchID string, version uint64) error
	AfterCheckpointCommit  func(batchID string, version uint64) error
	BeforeProjectionCommit func(batchID string) error
	AfterProjectionCommit  func(batchID string) error
	BeforeRecoveryCommit   func(version uint64) error
	AfterRecoveryCommit    func(version uint64) error
}

func (h *durableHooks) beforeIntent(id string) error {
	if h != nil && h.BeforeIntent != nil {
		return h.BeforeIntent(id)
	}
	return nil
}
func (h *durableHooks) afterIntent(id string) error {
	if h != nil && h.AfterIntent != nil {
		return h.AfterIntent(id)
	}
	return nil
}
func (h *durableHooks) beforePrecommit(batchID, key string) error {
	if h != nil && h.BeforePrecommit != nil {
		return h.BeforePrecommit(batchID, key)
	}
	return nil
}
func (h *durableHooks) afterPrecommit(batchID, key string) error {
	if h != nil && h.AfterPrecommit != nil {
		return h.AfterPrecommit(batchID, key)
	}
	return nil
}
func (h *durableHooks) beforeReport(batchID, key, recordID string) error {
	if h != nil && h.BeforeReport != nil {
		return h.BeforeReport(batchID, key, recordID)
	}
	return nil
}
func (h *durableHooks) afterReport(batchID, key, recordID string) error {
	if h != nil && h.AfterReport != nil {
		return h.AfterReport(batchID, key, recordID)
	}
	return nil
}
func (h *durableHooks) beforeCheckpoint(batchID string, version uint64) error {
	if h != nil && h.BeforeCheckpointCommit != nil {
		return h.BeforeCheckpointCommit(batchID, version)
	}
	return nil
}
func (h *durableHooks) afterCheckpoint(batchID string, version uint64) error {
	if h != nil && h.AfterCheckpointCommit != nil {
		return h.AfterCheckpointCommit(batchID, version)
	}
	return nil
}
func (h *durableHooks) beforeProjection(batchID string) error {
	if h != nil && h.BeforeProjectionCommit != nil {
		return h.BeforeProjectionCommit(batchID)
	}
	return nil
}
func (h *durableHooks) afterProjection(batchID string) error {
	if h != nil && h.AfterProjectionCommit != nil {
		return h.AfterProjectionCommit(batchID)
	}
	return nil
}
func (h *durableHooks) beforeRecovery(version uint64) error {
	if h != nil && h.BeforeRecoveryCommit != nil {
		return h.BeforeRecoveryCommit(version)
	}
	return nil
}
func (h *durableHooks) afterRecovery(version uint64) error {
	if h != nil && h.AfterRecoveryCommit != nil {
		return h.AfterRecoveryCommit(version)
	}
	return nil
}

type stagedDurableCheckpoint struct {
	engine         *durableEngineSnapshot
	desks          map[string]*durableDeskSnapshot
	front          *durableFrontSnapshot
	engineRecordID string
}

func learningCommitmentRecord(ownerID, computerID, recordID string, body types.LearningRecord, at time.Time) types.CommitmentRecord {
	if body.Version == 0 {
		body.Version = types.LearningVersion
	}
	if strings.TrimSpace(body.PolicyRev) == "" {
		body.PolicyRev = durablePolicyRev
	}
	if strings.TrimSpace(body.CreatedAt) == "" {
		body.CreatedAt = at.UTC().Format(time.RFC3339Nano)
	}
	inbox := "learning:" + ownerID
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: recordID,
		Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: durableLearningSender, ModelID: "offline-newsroom-policy",
			Origin: types.OriginSystem, CommittedAt: at.UTC().Format(time.RFC3339Nano),
			Desk: body.Desk,
		},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: inbox, SenderInbox: durableLearningSender, Addressee: inbox,
		SubjectRefs: map[string]string{
			"decision_id": body.DecisionID, "stroke": body.Stroke,
			"subject_ref": body.SubjectRef, "record_kind": body.Action,
		},
		Learning: &body,
	}
}

func (e *Engine) trailingBatchWakes(batch Batch) []WakeRecord {
	if batch.ID == "" {
		return nil
	}
	start := e.batchWakeStart
	if start < 0 || start > len(e.wakes) {
		start = 0
	}
	var out []WakeRecord
	for _, wake := range e.wakes[start:] {
		if wake.BatchID == batch.ID {
			out = append(out, wake)
		}
	}
	return out
}

func (e *Engine) stageDurableCheckpoint(ctx context.Context, tx *choirstore.GuestTx, batch Batch, nextVer uint64, batchDigest string, projectEvents []editorial.Event, newIndexEntries []durableBatchIndexEntry) (*stagedDurableCheckpoint, error) {
	writeCtx := durableCtx(ctx)
	at := batch.At
	if at.IsZero() {
		at = e.lastBatchAt
	}
	if at.IsZero() {
		at = e.sc.Start
	}
	at = at.UTC()
	var batchNoOps []NoOpRecord
	var noOpRec types.CommitmentRecord
	var wantNoOpRecID string
	prevNoOpInbox, prevNoOpSeq, prevNoOpDigest := e.noOpInbox, e.noOpInboxSeq, e.noOpAuditDigest
	prevIndexRoot, prevIndexCount := e.batchIndexRoot, e.batchIndexCount
	restoreMeta := func() {
		e.noOpInbox, e.noOpInboxSeq, e.noOpAuditDigest = prevNoOpInbox, prevNoOpSeq, prevNoOpDigest
		e.batchIndexRoot, e.batchIndexCount = prevIndexRoot, prevIndexCount
	}
	if len(newIndexEntries) > 0 {
		nextRoot, nextCount, _, err := insertBatchIndexEntries(
			writeCtx, e.guest, tx, e.sc.OwnerID, e.sc.ComputerID,
			e.batchIndexRoot, e.batchIndexCount, newIndexEntries, e.sc.Start,
		)
		if err != nil {
			restoreMeta()
			return nil, fmt.Errorf("stage batch index v%d: %w", nextVer, err)
		}
		e.batchIndexRoot = nextRoot
		e.batchIndexCount = nextCount
	}
	if e.noOpInbox != "" && len(e.noops) > 0 {
		batchNoOps = append([]NoOpRecord(nil), e.noops...)
		nextNoOpSeq := e.noOpInboxSeq + 1
		var nextChain string
		var err error
		noOpRec, nextChain, err = newNoOpAuditRecord(e.sc.OwnerID, e.sc.ComputerID, nextVer, nextNoOpSeq, e.noOpAuditDigest, batchNoOps, at)
		if err != nil {
			restoreMeta()
			return nil, err
		}
		wantNoOpRecID = noOpRec.RecordID
		e.noOpInboxSeq = nextNoOpSeq
		e.noOpAuditDigest = nextChain
	}
	curEngine := e.captureEngineSnapshot(nextVer)
	curDesks := map[string]*durableDeskSnapshot{}
	for deskID := range e.desks {
		if d := e.desks[deskID]; d != nil {
			curDesks[deskID] = snapshotDesk(d)
		}
	}
	curFront := snapshotFront(e.front)
	rt := e.durable
	atStr := at.UTC().Format(time.RFC3339Nano)

	var lrs []types.LearningRecord
	for _, wake := range e.trailingBatchWakes(batch) {
		action := "desk_trajectory_update"
		if wake.DeskID == worldmachine.NewsroomFrontEntityID {
			action = "front_edition"
		}
		lr := types.LearningRecord{
			Version:      types.LearningVersion,
			DecisionID:   "newsroom:" + batch.ID + ":" + wake.DeskID,
			Stroke:       types.LearningStrokeOutcome,
			Desk:         wake.DeskID,
			SubjectRef:   "newsroom:batch:" + batch.ID,
			Action:       action,
			PolicyRev:    durablePolicyRev,
			EvidenceRefs: append([]string(nil), wake.Evidence...),
			Outcome: &types.LearningOutcome{
				Verdict: "observed", Success: true, Summary: wake.Reason,
				ResultCaptureIDs: append([]string(nil), wake.Evidence...),
			},
			CreatedAt: atStr,
		}
		lrs = append(lrs, lr)
	}

	isBaseline := rt.prevEngine == nil && nextVer == 1
	writePeriodicAnchor := !isBaseline && shouldWritePeriodicAnchor(nextVer)
	anchorStateDigests := map[string]string{}
	// Deterministic trajectory order.
	roles := e.trajectoryDesks()
	deskIDs := make([]string, 0, len(roles))
	for id := range roles {
		deskIDs = append(deskIDs, id)
	}
	sort.Strings(deskIDs)
	for _, deskID := range deskIDs {
		role := roles[deskID]
		slug := ""
		var state []byte
		var anchorState []byte
		var err error
		if role == "front" {
			slug = "front"
			if isBaseline || rt.prevFront == nil {
				state, err = json.Marshal(curFront)
			} else {
				d := diffFrontSnapshot(rt.prevFront, curFront)
				if d == nil {
					d = &durableFrontDelta{Schema: durableFrontDeltaSchema, DeskID: curFront.DeskID}
				}
				state, err = json.Marshal(d)
				if err == nil && writePeriodicAnchor {
					anchorState, err = json.Marshal(curFront)
				}
			}
		} else {
			d := e.desks[deskID]
			if d == nil {
				continue
			}
			slug = d.slug
			curD := curDesks[deskID]
			if isBaseline || rt.prevDesks == nil || rt.prevDesks[deskID] == nil {
				state, err = json.Marshal(curD)
			} else {
				dd := diffDeskSnapshot(rt.prevDesks[deskID], curD)
				if dd == nil {
					dd = &durableDeskDelta{
						Schema: durableDeskDeltaSchema, ID: curD.ID, Slug: curD.Slug, Label: curD.Label,
						Policy: curD.Policy, TopicEntities: cloneSet(curD.TopicEntities),
					}
				}
				state, err = json.Marshal(dd)
				if err == nil && writePeriodicAnchor {
					anchorState, err = json.Marshal(curD)
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("marshal %s trajectory delta: %w", role, err)
		}
		recordID := snapshotRecordID(deskID, nextVer)
		lr := types.LearningRecord{
			Version: types.LearningVersion, DecisionID: recordID,
			Stroke: types.LearningStrokeOutcome, Desk: deskID, SubjectRef: deskID,
			Action: durableSnapshotAction, PolicyRev: durablePolicyRev,
			DeskTrajectory: &types.DeskTrajectorySnapshot{
				Schema: DurableTrajectorySchema, DeskID: deskID, BeatSlug: slug, Role: role,
				StateVersion: nextVer, ProcessedBatches: e.processedBatches,
				LastBatchID: batch.ID, State: state,
			},
			CreatedAt: atStr,
		}
		lrs = append(lrs, lr)
		if writePeriodicAnchor {
			anchorRecID := snapshotAnchorRecordID(deskID, nextVer)
			anchorStateDigests[deskID] = shaHex(anchorState)
			anchorLR := types.LearningRecord{
				Version: types.LearningVersion, DecisionID: anchorRecID,
				Stroke: types.LearningStrokeOutcome, Desk: deskID, SubjectRef: deskID,
				Action: durableSnapshotAnchorAction, PolicyRev: durablePolicyRev,
				DeskTrajectory: &types.DeskTrajectorySnapshot{
					Schema: DurableTrajectorySchema, DeskID: deskID, BeatSlug: slug, Role: role,
					StateVersion: nextVer, ProcessedBatches: e.processedBatches,
					LastBatchID: batch.ID, State: anchorState,
				},
				CreatedAt: atStr,
			}
			lrs = append(lrs, anchorLR)
		}
	}

	var engineState []byte
	var anchorEngineState []byte
	var anchorEngineDigest string
	var err error
	if isBaseline || rt.prevEngine == nil {
		engineState, err = json.Marshal(curEngine)
	} else {
		delta := diffEngineSnapshot(rt.prevEngine, &curEngine, nextVer, batch, batchDigest, projectEvents)
		engineState, err = json.Marshal(delta)
		if err == nil && writePeriodicAnchor {
			anchorEngineState, err = json.Marshal(curEngine)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("marshal engine checkpoint: %w", err)
	}
	engineRecID := engineRecordID(nextVer)
	engineLR := types.LearningRecord{
		Version: types.LearningVersion, DecisionID: engineRecID,
		Stroke: types.LearningStrokeOutcome, Desk: durableEngineDeskID, SubjectRef: durableEngineSubjectRef,
		Action: durableEngineAction, PolicyRev: durablePolicyRev,
		DeskTrajectory: &types.DeskTrajectorySnapshot{
			Schema: DurableStateSchema, DeskID: durableEngineDeskID, Role: durableEngineRole,
			StateVersion: nextVer, ProcessedBatches: e.processedBatches,
			LastBatchID: batch.ID, State: engineState,
		},
		CreatedAt: atStr,
	}
	lrs = append(lrs, engineLR)
	if writePeriodicAnchor {
		anchorEngineRecID := engineAnchorRecordID(nextVer)
		anchorEngineDigest = shaHex(anchorEngineState)
		engineAnchorLR := types.LearningRecord{
			Version: types.LearningVersion, DecisionID: anchorEngineRecID,
			Stroke: types.LearningStrokeOutcome, Desk: durableEngineDeskID, SubjectRef: durableEngineSubjectRef,
			Action: durableEngineAnchorAction, PolicyRev: durablePolicyRev,
			DeskTrajectory: &types.DeskTrajectorySnapshot{
				Schema: DurableStateSchema, DeskID: durableEngineDeskID, Role: durableEngineRole,
				StateVersion: nextVer, ProcessedBatches: e.processedBatches,
				LastBatchID: batch.ID, State: anchorEngineState,
			},
			CreatedAt: atStr,
		}
		lrs = append(lrs, engineAnchorLR)
	}

	records := make([]types.CommitmentRecord, 0, len(lrs)+1)
	for _, lr := range lrs {
		recordID := "newsroom:learning:" + lr.DecisionID + ":" + lr.Stroke
		if lr.Action == durableSnapshotAction || lr.Action == durableEngineAction ||
			lr.Action == durableSnapshotAnchorAction || lr.Action == durableEngineAnchorAction {
			recordID = lr.DecisionID
		}
		records = append(records, learningCommitmentRecord(e.sc.OwnerID, e.sc.ComputerID, recordID, lr, at))
	}
	if wantNoOpRecID != "" {
		records = append(records, noOpRec)
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: e.sc.OwnerID, ComputerID: e.sc.ComputerID,
		CommandID: fmt.Sprintf("newsroom:state:%020d", nextVer), Records: records,
	}
	digest, err := choirstore.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		restoreMeta()
		return nil, err
	}
	req.CommandDigest = digest
	commitReceipt, err := tx.CommitInboxRecords(writeCtx, req)
	if err != nil {
		restoreMeta()
		return nil, fmt.Errorf("stage learning checklist v%d: %w", nextVer, err)
	}
	if wantNoOpRecID != "" {
		matched := false
		for _, rr := range commitReceipt.Records {
			if rr.RecordID == wantNoOpRecID {
				if rr.Inbox != e.noOpInbox || rr.InboxSeq != e.noOpInboxSeq || rr.InboxSeq != prevNoOpSeq+1 {
					restoreMeta()
					return nil, fmt.Errorf("stage noop audit v%d: assigned inbox/seq %q/%d != expected %q/%d", nextVer, rr.Inbox, rr.InboxSeq, e.noOpInbox, e.noOpInboxSeq)
				}
				matched = true
				break
			}
		}
		if !matched {
			restoreMeta()
			return nil, fmt.Errorf("stage noop audit v%d: missing receipt for %s", nextVer, wantNoOpRecID)
		}
	}
	for _, deskID := range deskIDs {
		tid := deskTrajectoryID(e.sc.OwnerID, e.sc.ComputerID, deskID)
		patch := map[string]string{
			"latest_snapshot_record": snapshotRecordID(deskID, nextVer),
			"latest_engine_record":   engineRecID,
			"state_version":          strconv.FormatUint(nextVer, 10),
			"processed_batches":      strconv.Itoa(e.processedBatches),
			"last_batch_id":          batch.ID,
			"last_batch_at":          atStr,
		}
		if writePeriodicAnchor {
			patch[durableAnchorVersionRef] = strconv.FormatUint(nextVer, 10)
			patch[durableAnchorEngineRef] = engineAnchorRecordID(nextVer)
			patch[durableAnchorSnapshotRef] = snapshotAnchorRecordID(deskID, nextVer)
			patch[durableAnchorEngineDigestRef] = anchorEngineDigest
			patch[durableAnchorStateDigestRef] = anchorStateDigests[deskID]
		}
		if deskID == worldmachine.NewsroomFrontEntityID {
			if e.intentInbox != "" {
				patch[durableIntentInboxRef] = e.intentInbox
				patch[durableIntentInboxSeqRef] = strconv.FormatInt(e.intentInboxSeq, 10)
				patch[durableBatchIndexRootRef] = e.batchIndexRoot
				patch[durableBatchIndexCountRef] = strconv.FormatUint(e.batchIndexCount, 10)
			}
			if e.noOpInbox != "" {
				patch[durableNoOpInboxRef] = e.noOpInbox
				patch[durableNoOpInboxSeqRef] = strconv.FormatInt(e.noOpInboxSeq, 10)
				patch[durableNoOpAuditDigestRef] = e.noOpAuditDigest
			}
		}
		if _, err := tx.UpdateTrajectorySubjectRefs(writeCtx, e.sc.OwnerID, tid, patch, at); err != nil {
			restoreMeta()
			return nil, fmt.Errorf("stage trajectory refs %s: %w", deskID, err)
		}
	}
	return &stagedDurableCheckpoint{
		engine: &curEngine, desks: curDesks, front: curFront, engineRecordID: engineRecID,
	}, nil
}

func (e *Engine) applyStagedCheckpoint(st *stagedDurableCheckpoint, version uint64) {
	if e.durable == nil || st == nil {
		return
	}
	e.durable.prevEngine = st.engine
	e.durable.prevDesks = map[string]*durableDeskSnapshot{}
	for id, d := range st.desks {
		e.durable.prevDesks[id] = d
	}
	e.durable.prevFront = st.front
	e.persistVer = version
}

func (e *Engine) persistBatchIntent(ctx context.Context, batch Batch, digest string) (int64, error) {
	if batch.ID == "" {
		return 0, nil
	}
	writeCtx := durableCtx(ctx)
	if err := e.durable.hooks.beforeIntent(batch.ID); err != nil {
		return 0, err
	}
	intent := durableBatchIntent{
		BatchID: batch.ID, BatchDigest: digest,
		PreviousProcessedBatches: e.processedBatches,
		Batch:                    batch, RecordedAt: batch.At.UTC(),
	}
	rec := newBatchIntentRecord(e.sc.OwnerID, e.sc.ComputerID, intent)
	req := types.CommitInboxRecordsRequest{
		OwnerID: e.sc.OwnerID, ComputerID: e.sc.ComputerID,
		CommandID: "newsroom:batch-intent:" + batch.ID,
		Records:   []types.CommitmentRecord{rec},
	}
	cmdDigest, err := choirstore.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return 0, fmt.Errorf("digest batch intent %s: %w", batch.ID, err)
	}
	req.CommandDigest = cmdDigest
	tx := e.guest.BeginGuestTx(e.sc.OwnerID, e.sc.ComputerID)
	receipt, err := tx.CommitInboxRecords(writeCtx, req)
	if err != nil {
		return 0, fmt.Errorf("persist batch intent %s: %w", batch.ID, err)
	}
	seq, err := nextIntentSequence(receipt.Records, rec, e.intentInboxSeq)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(writeCtx); err != nil {
		return 0, fmt.Errorf("commit batch intent %s: %w", batch.ID, err)
	}
	if err := e.durable.hooks.afterIntent(batch.ID); err != nil {
		return seq, err
	}
	return seq, nil
}

func (e *Engine) persistCanonicalResearchRecord(ctx context.Context, batchID, questionKey, kind string, rec types.CommitmentRecord, at time.Time) error {
	writeCtx := durableCtx(ctx)
	if kind == "precommit" {
		if err := e.durable.hooks.beforePrecommit(batchID, questionKey); err != nil {
			return err
		}
	} else {
		if err := e.durable.hooks.beforeReport(batchID, questionKey, rec.RecordID); err != nil {
			return err
		}
	}
	tx := e.guest.BeginGuestTx(e.sc.OwnerID, e.sc.ComputerID)
	if _, err := tx.AppendCommitmentRecord(writeCtx, e.sc.OwnerID, e.sc.ComputerID, rec, at); err != nil {
		return err
	}
	if err := tx.Commit(writeCtx); err != nil {
		return err
	}
	if kind == "precommit" {
		if err := e.durable.hooks.afterPrecommit(batchID, questionKey); err != nil {
			return err
		}
	} else {
		if err := e.durable.hooks.afterReport(batchID, questionKey, rec.RecordID); err != nil {
			return err
		}
	}
	if e.commitmentIDs == nil {
		e.commitmentIDs = map[string]bool{}
	}
	e.commitmentIDs[rec.RecordID] = true
	return nil
}

func (e *Engine) processDurableBatchRun(ctx context.Context, batch Batch) (runErr error) {
	digest := shaHex(mustJSON(batch))
	if batch.ID != "" {
		prev, found, err := e.lookupAcceptedBatchDigest(ctx, batch.ID)
		if err != nil {
			return err
		}
		if found {
			if prev != "" && prev != digest {
				return fmt.Errorf("newsroom batch %q conflicts with already accepted batch content", batch.ID)
			}
			return nil
		}
	}
	// Once intent persistence starts, either store may have advanced even
	// when an operation returns an error. Only reopen can reconcile them.
	defer func() {
		if runErr != nil {
			e.reopenErr = fmt.Errorf("newsroom: close and reopen after failed batch %q: %w", batch.ID, runErr)
		}
	}()
	intentSeq, err := e.persistBatchIntent(ctx, batch, digest)
	if err != nil {
		return err
	}
	writeCtx := durableCtx(ctx)
	tx := e.guest.BeginGuestTx(e.sc.OwnerID, e.sc.ComputerID)
	rt := e.durable
	rt.tx = tx
	e.projEvents = nil
	rt.batchProjStart = 0
	rt.active = true
	e.wm = tx.WorldMachine()
	prevIntentInbox, prevIntentSeq := e.intentInbox, e.intentInboxSeq
	prevNoOpInbox, prevNoOpSeq, prevNoOpDigest := e.noOpInbox, e.noOpInboxSeq, e.noOpAuditDigest
	prevIndexRoot, prevIndexCount := e.batchIndexRoot, e.batchIndexCount
	prevNoOps := append([]NoOpRecord(nil), e.noops...)
	if e.noOpInbox != "" {
		e.noops = nil
	}
	restoreWM := func() {
		e.wm = rt.realWM
		rt.tx = nil
		rt.active = false
	}
	if err := e.proj.BeginBatch(ctx, e.projEpoch, e.projCursor.Expectation()); err != nil {
		e.noops = prevNoOps
		restoreWM()
		return fmt.Errorf("begin editorial batch: %w", err)
	}
	rollback := func() {
		_ = e.proj.RollbackBatch()
		e.projEvents = nil
		e.noops = prevNoOps
		e.intentInbox, e.intentInboxSeq = prevIntentInbox, prevIntentSeq
		e.noOpInbox, e.noOpInboxSeq, e.noOpAuditDigest = prevNoOpInbox, prevNoOpSeq, prevNoOpDigest
		e.batchIndexRoot, e.batchIndexCount = prevIndexRoot, prevIndexCount
		restoreWM()
	}
	if err := e.processScenarioBatchCore(ctx, batch); err != nil {
		rollback()
		return err
	}
	if batch.ID != "" {
		e.intentInbox = newsroomIntentInbox(e.sc.OwnerID, e.sc.ComputerID)
		if intentSeq > e.intentInboxSeq {
			e.intentInboxSeq = intentSeq
		}
	}
	if e.noOpInbox == "" {
		e.noOpInbox = newsroomNoOpInbox(e.sc.OwnerID, e.sc.ComputerID)
	}
	nextVer := e.persistVer + 1
	var indexEntries []durableBatchIndexEntry
	if e.batchIndexRoot == "" && (len(e.processedIDs) > 0 || len(e.batchDigests) > 0 || len(e.interruptedBatches) > 0) {
		legacyEntries, err := e.collectLegacyBatchIndexEntries(ctx, nextVer, nil)
		if err != nil {
			rollback()
			return err
		}
		indexEntries = append(indexEntries, legacyEntries...)
	}
	if batch.ID != "" {
		indexEntries = append(indexEntries, durableBatchIndexEntry{
			BatchID:        batch.ID,
			BatchDigest:    digest,
			Status:         durableBatchIndexStatusOK,
			InputRecordID:  "newsroom:batch:" + batch.ID,
			IntentInbox:    e.intentInbox,
			IntentInboxSeq: intentSeq,
			StateVersion:   nextVer,
		})
	}
	start := rt.batchProjStart
	if start < 0 || start > len(e.projEvents) {
		start = len(e.projEvents)
	}
	events := append([]editorial.Event(nil), e.projEvents[start:]...)
	staged, err := e.stageDurableCheckpoint(writeCtx, tx, batch, nextVer, digest, events, indexEntries)
	if err != nil {
		rollback()
		return err
	}
	if err := rt.hooks.beforeCheckpoint(batch.ID, nextVer); err != nil {
		rollback()
		return err
	}
	if err := tx.Commit(writeCtx); err != nil {
		rollback()
		return fmt.Errorf("commit guest checkpoint v%d: %w", nextVer, err)
	}
	if err := rt.hooks.afterCheckpoint(batch.ID, nextVer); err != nil {
		// Simulates a crash after the guest checkpoint committed and before
		// the editorial projection transaction committed.
		_ = e.proj.RollbackBatch()
		e.projEvents = nil
		e.noops = nil
		restoreWM()
		return err
	}
	if err := rt.hooks.beforeProjection(batch.ID); err != nil {
		_ = e.proj.RollbackBatch()
		e.projEvents = nil
		e.noops = nil
		restoreWM()
		return err
	}
	if err := e.proj.CommitBatch(ctx); err != nil {
		e.projEvents = nil
		e.noops = nil
		restoreWM()
		return fmt.Errorf("commit editorial projection batch: %w", err)
	}
	if err := rt.hooks.afterProjection(batch.ID); err != nil {
		e.projEvents = nil
		e.noops = nil
		restoreWM()
		return err
	}
	e.applyStagedCheckpoint(staged, nextVer)
	e.projEvents = nil
	e.noops = nil
	e.processedIDs = map[string]bool{}
	e.batchDigests = map[string]string{}
	e.guest.ResetWorldMachineSnapshotCache()
	restoreWM()
	return nil
}

func nextIntentSequence(rows []types.InboxRecordReceipt, rec types.CommitmentRecord, previous int64) (int64, error) {
	if len(rows) != 1 || rows[0].RecordID != rec.RecordID || rows[0].Inbox != rec.Inbox || rows[0].InboxSeq <= 0 || rows[0].InboxSeq != previous+1 {
		return 0, fmt.Errorf("durable newsroom: invalid intent receipt for %s after %d", rec.RecordID, previous)
	}
	return rows[0].InboxSeq, nil
}
