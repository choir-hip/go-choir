package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/deskprotocol"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vocabmigrate"
)

var (
	ErrLifecycleCommandConflict   = errors.New("lifecycle command digest conflict")
	ErrLifecycleInvalidTransition = errors.New("lifecycle invalid transition")
	// ErrLifecycleStoredRevisionUnavailable is a command that names a revision
	// the store cannot read. It is deliberately not ErrNotFound: callers read
	// ErrNotFound as "no such command or turn", and a command that exists but
	// cannot return its revision is a broken invariant, not an absent turn.
	ErrLifecycleStoredRevisionUnavailable = errors.New("lifecycle stored revision unavailable")
	ErrLifecycleCursorExpired             = errors.New("lifecycle cursor expired")
)

type lifecycleSequence struct {
	TrajectoryID string `json:"trajectory_id"`
	ReducerSeq   int64  `json:"reducer_seq"`
}

// arrivalSequence is the durable computer-scoped FIFO counter behind the
// scheduling contract (choir-doctrine I26): one monotonic ordinal per
// execution-request arrival across all trajectories on one computer.
// ReducerSeq is trajectory-local and cannot order cross-trajectory arrivals,
// which is exactly the assignment-supersession loop defect
// (effects-red-assignment-supersession-loop-2026-08-21).
type arrivalSequence struct {
	ComputerID string `json:"computer_id"`
	Ordinal    int64  `json:"ordinal"`
}

const arrivalSequenceKey = "scheduling:arrival"

func (s *Store) nextArrivalOrdinal(ctx context.Context, ownerID, computerID string) (int64, error) {
	obj, getErr := s.lifecycleGetObject(ctx, ogKindSchedulerSeq, ownerID, computerID, arrivalSequenceKey)
	var sequence arrivalSequence
	switch {
	case getErr == nil:
		if sequence, getErr = decodeLifecycleObject[arrivalSequence](obj); getErr != nil {
			return 0, getErr
		}
	case errors.Is(getErr, ErrNotFound):
		sequence = arrivalSequence{ComputerID: strings.TrimSpace(computerID), Ordinal: 0}
	default:
		return 0, getErr
	}
	sequence.Ordinal++
	next := sequence
	updated, err := lifecycleObject(ogKindSchedulerSeq, ownerID, computerID, arrivalSequenceKey, next,
		lifecycleMetadata("trajectory_id", "scheduling", computerID, "scheduling", sequence.Ordinal), time.Now().UTC(), time.Now().UTC())
	if err != nil {
		return 0, err
	}
	condition := objectgraph.ObjectCondition{CanonicalID: updated.CanonicalID}
	if getErr == nil {
		condition.Exists = true
		condition.ExpectedContentHash = obj.ContentHash
	}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{condition}, objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			return 0, ErrConcurrentStateChange
		}
		return 0, err
	}
	return next.Ordinal, nil
}

func (s *Store) peekArrivalOrdinal(ctx context.Context, ownerID, computerID string) (int64, bool, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindSchedulerSeq, ownerID, computerID, arrivalSequenceKey)
	if errors.Is(err, ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	sequence, err := decodeLifecycleObject[arrivalSequence](obj)
	if err != nil {
		return 0, false, err
	}
	return sequence.Ordinal, true, nil
}

// nextArrivalOrdinalFrom is the test seam for stale-allocator conflicts: it
// allocates as if the caller had read the supplied content hash.
func (s *Store) nextArrivalOrdinalFrom(ctx context.Context, ownerID, computerID, staleHash string) (int64, error) {
	updated, err := lifecycleObject(ogKindSchedulerSeq, ownerID, computerID, arrivalSequenceKey,
		arrivalSequence{ComputerID: strings.TrimSpace(computerID), Ordinal: 999},
		lifecycleMetadata("trajectory_id", "scheduling", computerID, "scheduling", 999), time.Now().UTC(), time.Now().UTC())
	if err != nil {
		return 0, err
	}
	condition := objectgraph.ObjectCondition{CanonicalID: updated.CanonicalID, Exists: true, ExpectedContentHash: staleHash}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{condition}, objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			return 0, ErrConcurrentStateChange
		}
		return 0, err
	}
	return 999, nil
}

func lifecycleTerminalTrajectoryRef(trajectoryID string) string {
	return "trajectory:" + strings.TrimSpace(trajectoryID)
}

func lifecycleScopedKey(computerID, key string) string {
	return strings.TrimSpace(computerID) + "\x00" + strings.TrimSpace(key)
}

func (s *Store) nextPostTerminalSequence(ctx context.Context, ownerID, computerID string, trajectory types.TrajectoryRecord, now time.Time) (int64, objectgraph.Object, objectgraph.ObjectCondition, error) {
	sequenceObj, err := s.lifecycleGetObject(ctx, ogKindLifecycleSeq, ownerID, computerID, trajectory.TrajectoryID)
	sequence := lifecycleSequence{TrajectoryID: trajectory.TrajectoryID, ReducerSeq: trajectory.ReducerSeq}
	createdAt := now
	condition := objectgraph.ObjectCondition{}
	if err == nil {
		if sequence, err = decodeLifecycleObject[lifecycleSequence](sequenceObj); err != nil {
			return 0, objectgraph.Object{}, objectgraph.ObjectCondition{}, err
		}
		if sequence.TrajectoryID != trajectory.TrajectoryID || sequence.ReducerSeq < trajectory.ReducerSeq {
			return 0, objectgraph.Object{}, objectgraph.ObjectCondition{}, ErrLifecycleInvalidTransition
		}
		createdAt = sequenceObj.CreatedAt
		condition = objectgraph.ObjectCondition{CanonicalID: sequenceObj.CanonicalID, Exists: true, ExpectedContentHash: sequenceObj.ContentHash}
	} else if !errors.Is(err, ErrNotFound) {
		return 0, objectgraph.Object{}, objectgraph.ObjectCondition{}, err
	}
	sequence.ReducerSeq++
	updated, err := lifecycleObject(ogKindLifecycleSeq, ownerID, computerID, trajectory.TrajectoryID, sequence, lifecycleMetadata("trajectory_id", trajectory.TrajectoryID, computerID, trajectory.TrajectoryID, sequence.ReducerSeq), createdAt, now)
	if err != nil {
		return 0, objectgraph.Object{}, objectgraph.ObjectCondition{}, err
	}
	if condition.CanonicalID == "" {
		condition.CanonicalID = updated.CanonicalID
	}
	return sequence.ReducerSeq, updated, condition, nil
}

func lifecycleDigest(value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return objectgraph.SHA256(payload), nil
}

func ComputeStartLifecycleRequestDigest(req types.StartLifecycleRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.StartRequestDigest = "", "", ""
	req.InitialWork.OwnerID, req.InitialWork.ComputerID = "", ""
	req.InitialWork.CreatedByRunID = ""
	req.InitialWork.CreatedAt, req.InitialWork.UpdatedAt = time.Time{}, time.Time{}
	req.InitialDocument.OwnerID, req.InitialDocument.ComputerID = "", ""
	req.InitialDocument.CreatedAt, req.InitialDocument.UpdatedAt = time.Time{}, time.Time{}
	req.InitialRevision.OwnerID, req.InitialRevision.ComputerID = "", ""
	req.InitialRevision.CreatedAt = time.Time{}
	if len(req.InitialRevision.Metadata) != 0 {
		var metadata map[string]any
		if err := json.Unmarshal(req.InitialRevision.Metadata, &metadata); err != nil {
			return "", fmt.Errorf("start lifecycle revision metadata: %w", err)
		}
		delete(metadata, "conductor_loop_id")
		delete(metadata, "prompt_unix_ts")
		req.InitialRevision.Metadata, _ = json.Marshal(metadata)
	}
	req.Agent.OwnerID, req.Agent.ComputerID, req.Agent.ComputerID = "", "", ""
	req.Agent.CreatedAt, req.Agent.UpdatedAt = time.Time{}, time.Time{}
	return lifecycleDigest(req)
}

func normalizeApplyLifecycleRevisionDigest(revision *types.Revision) error {
	revision.OwnerID, revision.ComputerID, revision.CreatedAt = "", "", time.Time{}
	if len(revision.Provenance) == 0 {
		return nil
	}
	var provenance map[string]any
	if err := json.Unmarshal(revision.Provenance, &provenance); err != nil {
		return fmt.Errorf("apply lifecycle revision provenance: %w", err)
	}
	delete(provenance, "authored_at")
	normalized, err := json.Marshal(provenance)
	if err != nil {
		return fmt.Errorf("normalize apply lifecycle revision provenance: %w", err)
	}
	revision.Provenance = normalized
	return nil
}

func normalizeApplyLifecycleSourceGraphDigest(graph TextureSourceGraphWriteSet) TextureSourceGraphWriteSet {
	normalized := TextureSourceGraphWriteSet{
		SourceEntities: append([]TextureSourceEntityGraphRecord(nil), graph.SourceEntities...),
		SourceRefs:     append([]TextureSourceRefGraphRecord(nil), graph.SourceRefs...),
	}
	for i := range normalized.SourceEntities {
		normalized.SourceEntities[i].OwnerID = ""
		normalized.SourceEntities[i].ComputerID = ""
		normalized.SourceEntities[i].CreatedAt = time.Time{}
	}
	for i := range normalized.SourceRefs {
		normalized.SourceRefs[i].OwnerID = ""
		normalized.SourceRefs[i].ComputerID = ""
		normalized.SourceRefs[i].CreatedAt = time.Time{}
	}
	return normalized
}

func normalizeApplyLifecycleDigestRequest(req types.ApplyLifecycleUpdateRequest) (types.ApplyLifecycleUpdateRequest, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.UpdateID, req.ChannelID, req.Role, req.SourceRunID, req.Content = "", "", "", "", ""
	req.MessageSeq = 0
	req.Packet = types.SourcePacket{}
	if err := normalizeApplyLifecycleRevisionDigest(&req.Revision); err != nil {
		return req, err
	}
	req.WorkItemID = strings.TrimSpace(req.WorkItemID)
	var err error
	if req.WorkDisposition, err = normalizeUpdateWorkDisposition(req.WorkDisposition); err != nil {
		return req, err
	}
	req.RelatedUpdates = append([]types.ApplyLifecycleRelatedUpdate(nil), req.RelatedUpdates...)
	for i := range req.RelatedUpdates {
		related := &req.RelatedUpdates[i]
		related.TargetAgentID = strings.TrimSpace(related.TargetAgentID)
		related.ProducerAgentID = strings.TrimSpace(related.ProducerAgentID)
		related.ProducerUpdateID = strings.TrimSpace(related.ProducerUpdateID)
		related.UpdateID = strings.TrimSpace(related.UpdateID)
		related.UpdateID = ""
		related.DispositionRef = strings.TrimSpace(related.DispositionRef)
		related.WorkItemID = strings.TrimSpace(related.WorkItemID)
		related.WorkResultRef = strings.TrimSpace(related.WorkResultRef)
		related.Reason = strings.TrimSpace(related.Reason)
		if related.WorkDisposition, err = normalizeUpdateWorkDisposition(related.WorkDisposition); err != nil {
			return req, err
		}
	}
	sort.Slice(req.RelatedUpdates, func(i, j int) bool {
		left := req.RelatedUpdates[i].TargetAgentID + "\x00" + req.RelatedUpdates[i].ProducerAgentID + "\x00" + req.RelatedUpdates[i].ProducerUpdateID
		right := req.RelatedUpdates[j].TargetAgentID + "\x00" + req.RelatedUpdates[j].ProducerAgentID + "\x00" + req.RelatedUpdates[j].ProducerUpdateID
		return left < right
	})
	return req, nil
}

func ComputeApplyLifecycleUpdateDigest(req types.ApplyLifecycleUpdateRequest) (string, error) {
	req, err := normalizeApplyLifecycleDigestRequest(req)
	if err != nil {
		return "", err
	}
	return lifecycleDigest(req)
}

func ComputeApplyLifecycleUpdateWithSourceGraphDigest(req types.ApplyLifecycleUpdateRequest, graph TextureSourceGraphWriteSet) (string, error) {
	req, err := normalizeApplyLifecycleDigestRequest(req)
	if err != nil {
		return "", err
	}
	return lifecycleDigest(struct {
		Request types.ApplyLifecycleUpdateRequest `json:"request"`
		Graph   TextureSourceGraphWriteSet        `json:"source_graph"`
	}{Request: req, Graph: normalizeApplyLifecycleSourceGraphDigest(graph)})
}

func ComputeCommitLifecycleArtifactHeadDigest(req types.CommitLifecycleArtifactHeadRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.Revision.OwnerID, req.Revision.ComputerID, req.Revision.CreatedAt = "", "", time.Time{}
	return lifecycleDigest(req)
}

func ComputeCommitLifecycleArtifactHeadWithSourceGraphDigest(req types.CommitLifecycleArtifactHeadRequest, graph TextureSourceGraphWriteSet) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.Revision.OwnerID, req.Revision.ComputerID, req.Revision.CreatedAt = "", "", time.Time{}
	return lifecycleDigest(struct {
		Request types.CommitLifecycleArtifactHeadRequest `json:"request"`
		Graph   TextureSourceGraphWriteSet               `json:"source_graph"`
	}{Request: req, Graph: normalizeApplyLifecycleSourceGraphDigest(graph)})
}

func ComputeOpenLifecycleWorkDigest(req types.OpenLifecycleWorkRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeAmendLifecycleWorkDigest(req types.AmendLifecycleWorkRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeReplaceLifecycleActivationDigest(req types.ReplaceLifecycleActivationRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeTerminalizeRunDigest(req types.TerminalizeRunRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeReactivateRunDigest(req types.ReactivateRunRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeRecordLifecycleRefsDigest(req types.RecordLifecycleRefsRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.ArtifactRefs, req.EvidenceRefs = normalizeLifecycleRefs(req.ArtifactRefs), normalizeLifecycleRefs(req.EvidenceRefs)
	return lifecycleDigest(req)
}

func ComputeQueueLifecycleUpdateDigest(req types.QueueLifecycleUpdateRequest) (string, error) {
	workDisposition, err := normalizeUpdateWorkDisposition(req.WorkDisposition)
	if err != nil {
		return "", err
	}
	// Historical producer reports must retain their byte-identical digest
	// shape so receipts written before target-work correlation replay forever.
	return lifecycleDigest(struct {
		CommandID, TrajectoryID, TargetAgentID, ProducerAgentID string
		UpdateID, ProducerUpdateID, PayloadDigest, WorkItemID   string
		SourceRunID, ChannelID, Role                            string
		WorkDisposition                                         types.WorkItemStatus
	}{
		CommandID: strings.TrimSpace(req.CommandID), TrajectoryID: strings.TrimSpace(req.TrajectoryID),
		TargetAgentID: strings.TrimSpace(req.TargetAgentID), ProducerAgentID: strings.TrimSpace(req.ProducerAgentID),
		UpdateID: strings.TrimSpace(req.UpdateID), ProducerUpdateID: strings.TrimSpace(req.ProducerUpdateID), PayloadDigest: strings.TrimSpace(req.PayloadDigest),
		SourceRunID: strings.TrimSpace(req.SourceRunID), ChannelID: strings.TrimSpace(req.ChannelID), Role: strings.TrimSpace(req.Role),
		WorkItemID: strings.TrimSpace(req.WorkItemID), WorkDisposition: workDisposition,
	})
}

func ComputeQueuePersistentManagementReportDigest(req types.QueueLifecycleUpdateRequest) (string, error) {
	workDisposition, err := normalizeUpdateWorkDisposition(req.WorkDisposition)
	if err != nil {
		return "", err
	}
	consumed := make([]string, 0, len(req.ConsumedDeliveryUpdateIDs))
	for _, id := range req.ConsumedDeliveryUpdateIDs {
		if id = strings.TrimSpace(id); id != "" {
			consumed = append(consumed, id)
		}
	}
	if len(consumed) > 0 {
		return lifecycleDigest(struct {
			Domain                                                  string
			CommandID, TrajectoryID, TargetAgentID, ProducerAgentID string
			UpdateID, ProducerUpdateID, PayloadDigest, WorkItemID   string
			SourceRunID, ChannelID, Role                            string
			ControlBindingID, TargetWorkItemID                      string
			ConsumedDeliveryUpdateIDs                               []string
			WorkDisposition                                         types.WorkItemStatus
		}{
			Domain: "choir.lifecycle.persistent-super-report/v2", CommandID: strings.TrimSpace(req.CommandID), TrajectoryID: strings.TrimSpace(req.TrajectoryID),
			TargetAgentID: strings.TrimSpace(req.TargetAgentID), ProducerAgentID: strings.TrimSpace(req.ProducerAgentID),
			UpdateID: strings.TrimSpace(req.UpdateID), ProducerUpdateID: strings.TrimSpace(req.ProducerUpdateID), PayloadDigest: strings.TrimSpace(req.PayloadDigest),
			SourceRunID: strings.TrimSpace(req.SourceRunID), ChannelID: strings.TrimSpace(req.ChannelID), Role: strings.TrimSpace(req.Role),
			ControlBindingID: strings.TrimSpace(req.ControlBindingID), TargetWorkItemID: strings.TrimSpace(req.TargetWorkItemID), ConsumedDeliveryUpdateIDs: consumed,
			WorkItemID: strings.TrimSpace(req.WorkItemID), WorkDisposition: workDisposition,
		})
	}
	// Empty consumption sets retain the historical v1 shape for old receipts.
	return lifecycleDigest(struct {
		Domain                                                  string
		CommandID, TrajectoryID, TargetAgentID, ProducerAgentID string
		UpdateID, ProducerUpdateID, PayloadDigest, WorkItemID   string
		SourceRunID, ChannelID, Role                            string
		ControlBindingID, TargetWorkItemID                      string
		WorkDisposition                                         types.WorkItemStatus
	}{
		Domain:    "choir.lifecycle.persistent-super-report/v1",
		CommandID: strings.TrimSpace(req.CommandID), TrajectoryID: strings.TrimSpace(req.TrajectoryID),
		TargetAgentID: strings.TrimSpace(req.TargetAgentID), ProducerAgentID: strings.TrimSpace(req.ProducerAgentID),
		UpdateID: strings.TrimSpace(req.UpdateID), ProducerUpdateID: strings.TrimSpace(req.ProducerUpdateID), PayloadDigest: strings.TrimSpace(req.PayloadDigest),
		SourceRunID: strings.TrimSpace(req.SourceRunID), ChannelID: strings.TrimSpace(req.ChannelID), Role: strings.TrimSpace(req.Role),
		ControlBindingID: strings.TrimSpace(req.ControlBindingID), TargetWorkItemID: strings.TrimSpace(req.TargetWorkItemID),
		WorkItemID: strings.TrimSpace(req.WorkItemID), WorkDisposition: workDisposition,
	})
}

func ComputeSettleLifecycleWorkDigest(req types.SettleLifecycleWorkRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.ActingAgentID = strings.TrimSpace(req.ActingAgentID)
	return lifecycleDigest(req)
}

func ComputeRefuseLifecycleWorkDigest(req types.RefuseLifecycleWorkRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.ActingAgentID = strings.TrimSpace(req.ActingAgentID)
	return lifecycleDigest(req)
}
func ComputeSettleLifecycleTrajectoryDigest(req types.SettleLifecycleTrajectoryRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeSettleLifecycleProducerReportsDigest(req types.SettleLifecycleProducerReportsRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeCancelLifecycleDigest(req types.CancelLifecycleRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	// RequestedLifecycleVersion preserves the caller's original CAS identity
	// while ExpectedLifecycleVersion may advance only to finish a previously
	// durable cancellation intent after assignment revoke transitions.
	if req.RequestedLifecycleVersion > 0 {
		req.ExpectedLifecycleVersion = req.RequestedLifecycleVersion
		req.RequestedLifecycleVersion = 0
	}
	return lifecycleDigest(req)
}

func ComputeArchiveLifecycleArtifactDigest(req types.ArchiveLifecycleArtifactRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	return lifecycleDigest(req)
}

func ComputeLifecycleUpdatePayloadDigest(packet types.SourcePacket, content string) (string, error) {
	return lifecycleDigest(struct {
		Packet  types.SourcePacket `json:"packet"`
		Content string             `json:"content"`
	}{Packet: packet, Content: content})
}

func requireLifecycleDigest(got string, computed string, err error) error {
	if err != nil {
		return err
	}
	if strings.TrimSpace(got) != computed {
		return fmt.Errorf("lifecycle: command digest does not match canonical request: %w", ErrLifecycleCommandConflict)
	}
	return nil
}

func lifecycleCanonicalID(kind objectgraph.ObjectKind, ownerID, computerID, key string) (string, error) {
	return objectgraph.BuildCanonicalID(kind, strings.TrimSpace(ownerID), objectgraph.StableSuffixFromKey(lifecycleScopedKey(computerID, key)))
}

func lifecycleObject(kind objectgraph.ObjectKind, ownerID, computerID, key string, body any, metadata map[string]any, createdAt, updatedAt time.Time) (objectgraph.Object, error) {
	canonicalID, err := lifecycleCanonicalID(kind, ownerID, computerID, key)
	if err != nil {
		return objectgraph.Object{}, err
	}
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return objectgraph.Object{}, fmt.Errorf("marshal %s: %w", kind, err)
	}
	metadataJSON, err := objectgraph.NormalizeMetadata(metadata)
	if err != nil {
		return objectgraph.Object{}, fmt.Errorf("metadata %s: %w", kind, err)
	}
	if createdAt.IsZero() {
		createdAt = updatedAt
	}
	return objectgraph.Object{
		CanonicalID: canonicalID,
		ObjectKind:  kind,
		OwnerID:     strings.TrimSpace(ownerID),
		ComputerID:  strings.TrimSpace(computerID),
		ContentHash: objectgraph.ContentHash(kind, bodyJSON, metadataJSON),
		Body:        bodyJSON,
		Metadata:    metadataJSON,
		CreatedAt:   createdAt.UTC(),
		UpdatedAt:   updatedAt.UTC(),
	}, nil
}

func lifecycleMetadata(idField, id, computerID, trajectoryID string, seq int64) map[string]any {
	return map[string]any{
		idField:           id,
		"computer_id":     computerID,
		"trajectory_id":   trajectoryID,
		"reducer_version": types.LifecycleReducerVersion,
		"reducer_seq":     seq,
	}
}

// ActorWakeOutbox is the durable store→actor handoff. Its body contains the
// complete immutable actor occurrence so the projector never has to re-read or
// interpret the source transition.
type ActorWakeOutbox struct {
	CanonicalID    string    `json:"-"`
	SourceUpdateID string    `json:"source_update_id"`
	UpdateID       string    `json:"update_id"`
	OwnerID        string    `json:"owner_id"`
	ComputerID     string    `json:"computer_id"`
	TargetAgentID  string    `json:"target_agent_id"`
	TrajectoryID   string    `json:"trajectory_id"`
	AgentID        string    `json:"agent_id"`
	Kind           string    `json:"kind"`
	Content        string    `json:"content"`
	NotBefore      time.Time `json:"not_before,omitempty"`
	// CreatedAt is the source object's creation (an assignment's open, kept
	// by every later version); the crash rule reads it (preBootWorkWake).
	CreatedAt time.Time `json:"created_at"`
	// MintedAt is when the source version that minted (or re-armed) this
	// wake committed: the outbox row's updated_at, read from the row and
	// never part of the body. Latency is measured from it.
	MintedAt time.Time `json:"-"`
}

type actorWakeWorkAssignedContent struct {
	WorkItemID   string `json:"work_item_id"`
	TrajectoryID string `json:"trajectory_id"`
}

type actorWakeOwnerRevisionContent struct {
	RevisionID       string `json:"revision_id"`
	RequestID        string `json:"request_id"`
	LifecycleVersion int64  `json:"lifecycle_version"`
	ReducerSeq       int64  `json:"reducer_seq"`
}

type actorWakeEngineeringDeadlineContent struct {
	AssignmentID string `json:"assignment_id"`
	Attempt      uint64 `json:"attempt"`
}

func actorWakeOutboxFromWorkerUpdate(worker objectgraph.Object, resolver []objectgraph.Object) (ActorWakeOutbox, objectgraph.Object, error) {
	update, err := decodeLifecycleObject[types.CoagentSourcePacket](worker)
	if err != nil {
		return ActorWakeOutbox{}, objectgraph.Object{}, err
	}
	if strings.TrimSpace(update.TargetAgentID) == "" ||
		(update.Disposition != "" && update.Disposition != types.UpdatePending) {
		return ActorWakeOutbox{}, objectgraph.Object{}, nil
	}
	// A pending update that was bound to a delivery run but never consumed is
	// still owed a wake when that run can no longer deliver: a crash between
	// binding (delivered_to_loop_id set) and consumption strands the control
	// forever if the wake is suppressed on the mere presence of the binding.
	// Suppress only when the bound run is still Active (pending/running/
	// blocked) and can inject it; a passivated or terminal bound run — or a
	// bound run that cannot be resolved — leaves the obligation undischarged.
	if bound := strings.TrimSpace(update.DeliveredToRunID); bound != "" {
		for _, obj := range resolver {
			if obj.ObjectKind != ogKindRun {
				continue
			}
			run, decErr := decodeLifecycleObject[types.RunRecord](obj)
			if decErr != nil || run.RunID != bound {
				continue
			}
			if run.State.Active() {
				return ActorWakeOutbox{}, objectgraph.Object{}, nil
			}
			break
		}
	}
	content := types.LifecycleControlActorOccurrenceContent(update)
	// Directive packets deliver computer-scoped acts (persistent Management
	// has no trajectory); producer/control packets stay trajectory-bound.
	if content == "" || strings.TrimSpace(update.AgentID) == "" ||
		(strings.TrimSpace(update.TrajectoryID) == "" && update.Direction != types.LifecyclePacketDirectionDirective) {
		return ActorWakeOutbox{}, objectgraph.Object{}, ErrLifecycleInvalidTransition
	}
	// Generic worker updates are written through ogPut, whose object envelope
	// predates computer scoping. Their immutable body is the authority for the
	// outbox scope; lifecycle reducer objects already carry the same scope.
	worker.OwnerID = update.OwnerID
	worker.ComputerID = update.ComputerID
	if strings.TrimSpace(worker.OwnerID) == "" || strings.TrimSpace(worker.ComputerID) == "" {
		return ActorWakeOutbox{}, objectgraph.Object{}, nil
	}
	return actorWakeOutbox(worker, strings.TrimSpace(update.UpdateID), strings.TrimSpace(update.TargetAgentID),
		strings.TrimSpace(update.TrajectoryID), strings.TrimSpace(update.AgentID), "coagent_result", content, time.Time{}, "wake:"+worker.CanonicalID)
}

// EngineeringAdmissionMailbox is the mailbox engineering admission's wakes
// go to (agentcore.EngineeringAdmissionMailbox), the open commit's spawn wake
// among them, so a request's first admission attempt does not wait for the
// casting agent's turn to end
// (docs/problems/fp4-actor-retry-no-backoff-wake-latency-spawn-mailbox-2026-10-22.md F3).
const EngineeringAdmissionMailbox = "engineering-admission"

// actorWakeOutboxFromObject derives every durable actor wake a committed
// object owes. Most kinds owe at most one; an engineering assignment at its
// initial bound commit owes two — the run dispatch (the crash-gap repair for
// the bind→activate window) and the progress-overdue deadline — so the return
// is a slice and the caller mints each unprojected entry.
func actorWakeOutboxFromObject(obj objectgraph.Object, objects []objectgraph.Object) ([]objectgraph.Object, error) {
	switch obj.ObjectKind {
	case ogKindWorkerUpdate:
		_, outbox, err := actorWakeOutboxFromWorkerUpdate(obj, objects)
		if err != nil || outbox.CanonicalID == "" {
			return nil, err
		}
		return []objectgraph.Object{outbox}, nil
	case ogKindCommitmentRecord:
		// An install-path install-review-owed record or notice owes its own
		// re-entry wakes (the review's clock), minted in the record's
		// transaction so a record never waits without one
		// (docs/design/desk-install-review-2026-11-08.md 7.2).
		rec, err := decodeLifecycleObject[types.CommitmentRecord](obj)
		if err != nil {
			return nil, err
		}
		dues, notBefore := types.InstallReviewDueWakes(rec, obj.CreatedAt)
		var wakes []objectgraph.Object
		for i, due := range dues {
			content, err := json.Marshal(due)
			if err != nil {
				return nil, err
			}
			sourceID := "install-review:" + rec.RecordID + ":" + due.Stage
			_, outbox, err := actorWakeOutbox(obj, sourceID, rec.Inbox, "", "", types.InstallReviewDueWakeKind, string(content), notBefore[i], "wake:"+obj.CanonicalID+":"+sourceID)
			if err != nil || outbox.CanonicalID == "" {
				return nil, err
			}
			wakes = append(wakes, outbox)
		}
		return wakes, nil
	case ogKindWorkItem:
		work, err := decodeLifecycleObject[types.WorkItemRecord](obj)
		if err != nil {
			return nil, err
		}
		if work.Status != types.WorkItemOpen || work.LifecycleVersion != 1 || strings.TrimSpace(work.AssignedAgentID) == "" || strings.TrimSpace(work.TrajectoryID) == "" {
			return nil, nil
		}
		content, err := json.Marshal(actorWakeWorkAssignedContent{WorkItemID: work.WorkItemID, TrajectoryID: work.TrajectoryID})
		if err != nil {
			return nil, err
		}
		sourceID := "work:" + work.WorkItemID + ":" + fmt.Sprint(work.LifecycleVersion)
		_, outbox, err := actorWakeOutbox(obj, sourceID, work.AssignedAgentID, work.TrajectoryID, "", "lifecycle_work_assigned", string(content), time.Time{}, "wake:"+obj.CanonicalID+":"+sourceID)
		if err != nil || outbox.CanonicalID == "" {
			return nil, err
		}
		return []objectgraph.Object{outbox}, nil
	case ogKindLifecycleCancelIntent:
		intent, err := decodeLifecycleObject[types.LifecycleCancellationIntent](obj)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(intent.TrajectoryID) == "" || strings.TrimSpace(intent.OwnerID) == "" {
			return nil, ErrLifecycleInvalidTransition
		}
		_, outbox, err := actorWakeOutbox(obj, "cancel:"+intent.CommandID, deskmanifest.AdmitterInbox(intent.OwnerID), intent.TrajectoryID, "",
			"lifecycle_cancellation", intent.TrajectoryID, time.Time{}, "wake:"+obj.CanonicalID+":"+intent.CommandID)
		if err != nil || outbox.CanonicalID == "" {
			return nil, err
		}
		return []objectgraph.Object{outbox}, nil
	case ogKindEngineeringAssignment:
		assignment, err := decodeLifecycleObject[types.EngineeringAssignment](obj)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(assignment.Binding.ParentAgentID) == "" {
			return nil, nil
		}
		sourceID := "assignment:" + assignment.AssignmentID + ":" + fmt.Sprint(assignment.Binding.Attempt)
		var wakes []objectgraph.Object
		appendWake := func(sourceIDSuffix, targetAgentID, kind, content string, notBefore time.Time) error {
			_, outbox, wakeErr := actorWakeOutbox(obj, sourceID+sourceIDSuffix, targetAgentID, assignment.Binding.TrajectoryID, "",
				kind, content, notBefore, "wake:"+obj.CanonicalID+":"+sourceID+sourceIDSuffix)
			if wakeErr != nil {
				return wakeErr
			}
			if outbox.CanonicalID != "" {
				wakes = append(wakes, outbox)
			}
			return nil
		}
		// A freshly opened assignment owes its spawn saga — minted atomically
		// in the same commit, so a crash between durable open and any
		// post-commit arm can no longer strand the row open+unbound. Owner
		// and delegated casts share this wake; the handler re-reads durable
		// state and derives objective/candidate from the work item/binding.
		// The six-hour bound deadline is armed at bind, from bind time
		// (armAssignedEngineeringDeadline), not here. The wake goes to the
		// admission mailbox, not the casting agent's: admission reads
		// nothing of the caster's actor state, and on the caster's mailbox
		// it waited for the casting turn to end.
		if assignment.Disposition == types.EngineeringAssignmentOpen && assignment.LifecycleVersion == 1 {
			spawnContent, spawnErr := json.Marshal(actorWakeEngineeringDeadlineContent{AssignmentID: assignment.AssignmentID, Attempt: assignment.Binding.Attempt})
			if spawnErr != nil {
				return nil, spawnErr
			}
			if err := appendWake(":spawn", EngineeringAdmissionMailbox, "delegated_assignment_spawn_deadline", string(spawnContent), time.Time{}); err != nil {
				return nil, err
			}
			return wakes, nil
		}
		// G9: a committed disposition that leaves pending fate work owes an
		// immediate re-drive — the watchdog arms after commit, so a crash in
		// between would strand the saga without this derivable wake. The
		// handler (resumeStrandedFateAssignmentIfPending) is idempotent.
		if assignment.Disposition == types.EngineeringAssignmentBound && assignment.PendingProposal != nil {
			switch assignment.CapsuleDisposition {
			case types.EngineeringCapsuleFreezeRequested, types.EngineeringCapsuleFrozen, types.EngineeringCapsuleRevokeRequested, types.EngineeringCapsuleRevoked:
				content, contentErr := json.Marshal(actorWakeEngineeringDeadlineContent{AssignmentID: assignment.AssignmentID, Attempt: assignment.Binding.Attempt})
				if contentErr != nil {
					return nil, contentErr
				}
				if err := appendWake(":fate", assignment.Binding.ParentAgentID, "assigned_engineering_fate_deadline", string(content), time.Time{}); err != nil {
					return nil, err
				}
				return wakes, nil
			}
		}
		if assignment.Disposition == types.EngineeringAssignmentBound && assignment.PendingProposal == nil &&
			assignment.CapsuleDisposition == types.EngineeringCapsuleActive {
			// Bind→activate crash gap: the first bound commit mints the run's
			// initial_dispatch durably, so a process death between the bind
			// commit and rt.activate no longer strands a bound run pending
			// forever. The wake replays the exact content rt.activate sends;
			// handleInitialDispatch re-reads run state and no-ops once the
			// run is past pending. LifecycleVersion==2 names the first bind
			// commit only — later bound commits (fate proposals, report
			// recording) must not re-dispatch a consumed initial_dispatch.
			if assignment.LifecycleVersion == 2 && strings.TrimSpace(assignment.BoundRunID) != "" &&
				strings.TrimSpace(assignment.Binding.AssignedAgentID) != "" {
				if err := appendWake(":dispatch", assignment.Binding.AssignedAgentID, "initial_dispatch", assignment.BoundRunID, time.Time{}); err != nil {
					return nil, err
				}
			}
		}
		return wakes, nil
	case ogKindTexRev:
		revision, err := decodeLifecycleObject[types.Revision](obj)
		if err != nil {
			return nil, err
		}
		if revision.AuthorKind != types.AuthorUser || strings.TrimSpace(revision.DocID) == "" || strings.TrimSpace(revision.TrajectoryID) == "" {
			return nil, nil
		}
		profile := deskmanifest.DocumentCustodianName()
		for _, candidate := range objects {
			if candidate.ObjectKind != ogKindAgent {
				continue
			}
			agent, decodeErr := decodeLifecycleObject[types.AgentRecord](candidate)
			if decodeErr != nil || agent.ChannelID != revision.DocID {
				continue
			}
			if candidateProfile, canonical := agentprofile.Canonical(agent.Profile); canonical == nil &&
				(candidateProfile == deskmanifest.DocumentCustodianName() || deskmanifest.IsAssignmentPerformer(candidateProfile)) {
				profile = candidateProfile
				break
			}
		}
		lifecycleVersion, reducerSeq := actorWakeRevisionVersions(revision.TrajectoryID, obj, objects)
		content, err := json.Marshal(actorWakeOwnerRevisionContent{RevisionID: revision.RevisionID, RequestID: revision.RevisionID,
			LifecycleVersion: lifecycleVersion, ReducerSeq: reducerSeq})
		if err != nil {
			return nil, err
		}
		sourceID := "revision:" + revision.RevisionID
		_, outbox, err := actorWakeOutbox(obj, sourceID, profile+":"+revision.DocID, revision.TrajectoryID, "owner:"+revision.OwnerID,
			"owner_revision", string(content), time.Time{}, "wake:"+obj.CanonicalID+":"+sourceID)
		if err != nil || outbox.CanonicalID == "" {
			return nil, err
		}
		return []objectgraph.Object{outbox}, nil
	case ogKindRun:
		run, err := decodeLifecycleObject[types.RunRecord](obj)
		if err != nil {
			return nil, err
		}
		// The mint's initial_dispatch obligation is derivable: a run object
		// whose first durable projection is still pending owes its agent the
		// activation wake. rt.activate dispatches it synchronously and only
		// logs on loss — this outbox row is the re-drive authority that makes
		// sweepActorWakeOutbox the retry path instead of a fresh-mint
		// watchdog. UpdatedAt==CreatedAt names the mint projection only:
		// every later durable write bumps UpdatedAt, so a pending run that was
		// written again (passivate, reconcile, metadata refresh) does not
		// re-emit — and if it did, handleInitialDispatch no-ops past pending
		// and the deterministic update_id dedups against the activate row.
		// Passivated runs are covered by the reactivation resume path, not a
		// second initial dispatch.
		if run.State != types.RunPending ||
			!obj.UpdatedAt.Equal(obj.CreatedAt) ||
			strings.TrimSpace(run.AgentID) == "" {
			return nil, nil
		}
		if reactivated, _ := run.Metadata["actor_reactivated_from_passivated"].(bool); reactivated {
			return nil, nil
		}
		// FromAgentID stays empty to match rt.activate's dispatch call, so the
		// replayed occurrence collapses onto the same deterministic update_id.
		sourceID := "run:" + run.RunID + ":initial_dispatch"
		_, outbox, err := actorWakeOutbox(obj, sourceID, run.AgentID, run.TrajectoryID, "",
			"initial_dispatch", run.RunID, time.Time{}, "wake:"+obj.CanonicalID+":"+sourceID)
		if err != nil || outbox.CanonicalID == "" {
			return nil, err
		}
		return []objectgraph.Object{outbox}, nil
	default:
		return nil, nil
	}
}

func actorWakeReducerSeq(metadata json.RawMessage) int64 {
	var values map[string]any
	if json.Unmarshal(metadata, &values) != nil {
		return 0
	}
	if seq, ok := values["reducer_seq"].(float64); ok {
		return int64(seq)
	}
	return 0
}

func actorWakeRevisionVersions(trajectoryID string, revision objectgraph.Object, objects []objectgraph.Object) (int64, int64) {
	for _, candidate := range objects {
		if candidate.ObjectKind != ogKindTrajectory {
			continue
		}
		trajectory, err := decodeLifecycleObject[types.TrajectoryRecord](candidate)
		if err == nil && trajectory.TrajectoryID == trajectoryID {
			return trajectory.LifecycleVersion, trajectory.ReducerSeq
		}
	}
	seq := actorWakeReducerSeq(revision.Metadata)
	return seq, seq
}

func (s *Store) actorWakeResolverObjects(ctx context.Context, obj objectgraph.Object, objects []objectgraph.Object) []objectgraph.Object {
	if obj.ObjectKind == ogKindWorkerUpdate {
		// A pending control bound to a delivery run owes its wake only when the
		// bound run is no longer Active (passivated/terminal/unresolvable). The
		// resolver therefore needs the bound run's projection so the caller can
		// distinguish a live bound run (suppress) from a stranded one (mint).
		update, err := decodeLifecycleObject[types.CoagentSourcePacket](obj)
		if err != nil || strings.TrimSpace(update.DeliveredToRunID) == "" {
			return objects
		}
		if runObj, runErr := s.getRunObjectByOwnerOG(ctx, update.OwnerID, update.DeliveredToRunID); runErr == nil {
			return append(append([]objectgraph.Object{}, objects...), runObj)
		}
		return objects
	}
	if obj.ObjectKind != ogKindTexRev {
		return objects
	}
	revision, err := decodeLifecycleObject[types.Revision](obj)
	if err != nil || strings.TrimSpace(revision.DocID) == "" {
		return objects
	}
	// Executor before supervisor: an engineering-bound document also carries a
	// durable texture:<docID> supervision subject (the report-return surface
	// minted by the assignment commit). Owner revisions are cast directives —
	// they must reach the engineering desk occurrence consumer, never the
	// supervision agent that shares the document channel.
	for _, profile := range []string{deskmanifest.PerformerName(), deskmanifest.DocumentCustodianName()} {
		agent, getErr := s.lifecycleGetObject(ctx, ogKindAgent, revision.OwnerID, revision.ComputerID, profile+":"+revision.DocID)
		if getErr == nil {
			return append(append([]objectgraph.Object{}, objects...), agent)
		}
	}
	return objects
}

func actorWakeOutbox(source objectgraph.Object, sourceID, targetAgentID, trajectoryID, agentID, kind, content string, notBefore time.Time, key string) (ActorWakeOutbox, objectgraph.Object, error) {
	wake := ActorWakeOutbox{
		SourceUpdateID: strings.TrimSpace(sourceID), OwnerID: strings.TrimSpace(source.OwnerID), ComputerID: strings.TrimSpace(source.ComputerID),
		TargetAgentID: strings.TrimSpace(targetAgentID), TrajectoryID: strings.TrimSpace(trajectoryID), AgentID: strings.TrimSpace(agentID),
		Kind: strings.TrimSpace(kind), Content: content, NotBefore: notBefore.UTC(), CreatedAt: source.CreatedAt.UTC(),
	}
	if wake.OwnerID == "" || wake.ComputerID == "" || wake.TargetAgentID == "" || wake.Kind == "" || wake.Content == "" {
		return ActorWakeOutbox{}, objectgraph.Object{}, ErrLifecycleInvalidTransition
	}
	// The wake key is the deterministic obligation identity. ActorWakeUpdateID
	// falls back to a random UUID for non-coagent_result kinds, which would make
	// the outbox body unstable across consecutive transitions on the same source
	// and defeat the idempotent re-mint below — so pin it to the key. NOTE: this
	// UpdateID is the outbox obligation identity only; sweepActorWakeOutbox does
	// NOT pass it to the delivery tape (the adapter mints a fresh occurrence id
	// per drain). It must never be wired into the tape append without a re-arm
	// generation, or a consumed row would silently drop the re-drive.
	wake.UpdateID = types.ActorWakeUpdateID(wake.OwnerID, wake.ComputerID, wake.TargetAgentID, wake.Kind, wake.Content, wake.TrajectoryID, wake.AgentID)
	if wake.Kind != "coagent_result" || wake.TrajectoryID == "" {
		// Non-coagent kinds — and coagent packets with no trajectory (record-
		// native computer-scoped directives) — get no deterministic identity
		// from ActorWakeUpdateID; it falls back to a random UUID, an unstable
		// body that defeats the idempotent re-mint above. Pin to the key hash.
		wake.UpdateID = uuid.NewSHA1(uuid.NameSpaceOID, []byte("choir:actor-wake-outbox:v1:"+key)).String()
	}
	metadata := map[string]any{"source_update_id": wake.SourceUpdateID, "update_id": wake.UpdateID, "target_agent_id": wake.TargetAgentID,
		"trajectory_id": wake.TrajectoryID, "projected": false}
	outbox, err := lifecycleObject(ogKindActorWakeOutbox, wake.OwnerID, wake.ComputerID, key, wake, metadata, source.CreatedAt, source.UpdatedAt)
	if err != nil {
		return ActorWakeOutbox{}, objectgraph.Object{}, err
	}
	wake.CanonicalID = outbox.CanonicalID
	return wake, outbox, nil
}

// ListUnprojectedActorWakes reads the metadata-indexed durable outbox. The
// caller must mark a wake projected only after the SQLite actor append succeeds.
func (s *Store) ListUnprojectedActorWakes(ctx context.Context) ([]ActorWakeOutbox, error) {
	objects, err := s.ogListAllByMetadata(ctx, ogKindActorWakeOutbox, "projected", "false")
	if err != nil {
		return nil, fmt.Errorf("list unprojected actor wakes: %w", err)
	}
	wakes := make([]ActorWakeOutbox, 0, len(objects))
	for _, obj := range objects {
		wake, err := decodeLifecycleObject[ActorWakeOutbox](obj)
		if err != nil {
			return nil, fmt.Errorf("decode actor wake outbox %s: %w", obj.CanonicalID, err)
		}
		wake.CanonicalID = obj.CanonicalID
		wake.MintedAt = obj.UpdatedAt.UTC()
		wakes = append(wakes, wake)
	}
	return wakes, nil
}

// MarkActorWakeProjected changes only the outbox projection state. A compare-
// and-write condition makes racing projector instances harmless.
func (s *Store) MarkActorWakeProjected(ctx context.Context, canonicalID string) error {
	if s.ogStore == nil {
		return fmt.Errorf("mark actor wake projected: object graph not initialized")
	}
	obj, err := s.ogStore.GetObject(ctx, strings.TrimSpace(canonicalID))
	if err != nil {
		return err
	}
	if obj.ObjectKind != ogKindActorWakeOutbox {
		return fmt.Errorf("mark actor wake projected: object %s is not an actor wake outbox", canonicalID)
	}
	metadata := map[string]any{}
	if err := json.Unmarshal(obj.Metadata, &metadata); err != nil {
		return fmt.Errorf("mark actor wake projected: decode metadata: %w", err)
	}
	if projected, _ := metadata["projected"].(bool); projected {
		return nil
	}
	metadata["projected"] = true
	rawMetadata, err := objectgraph.NormalizeMetadata(metadata)
	if err != nil {
		return fmt.Errorf("mark actor wake projected: normalize metadata: %w", err)
	}
	updated := obj
	updated.Metadata = rawMetadata
	updated.UpdatedAt = time.Now().UTC()
	updated.ContentHash = objectgraph.ContentHash(updated.ObjectKind, updated.Body, updated.Metadata)
	condition := objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{condition}, objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			return ErrConcurrentStateChange
		}
		return err
	}
	return nil
}

// migrateActorWakeOutboxMarkerKey is the versioned one-shot gate for the
// pre-outbox-fold backfill. Version bumps re-run the pass; within a version
// the marker row makes re-entry a no-op so boot never re-scans history.
const migrateActorWakeOutboxMarkerKey = "actor-wake-outbox:v2"

// actorWakeOutboxMigrationMarker is the durable record that the backfill pass
// ran to completion (or partially — rerun safety comes from idempotent CAS
// writes and deterministic command IDs, so a crash mid-pass retries cleanly).
type actorWakeOutboxMigrationMarker struct {
	Version   string    `json:"version"`
	AppliedAt time.Time `json:"applied_at"`
	Minted    int       `json:"minted"`
	Expired   int       `json:"expired"`
}

// StalePendingLifecyclePacketReason proves a pending, unbound packet can
// never deliver. Returned reasons feed both the expire command's recorded
// event and the caller's skip decision. A packet is stale only against an
// affirmative closed authority (settled work, terminated trajectory, missing
// record) — a missing-but-retryable read is NOT stale and returns "".
func (s *Store) StalePendingLifecyclePacketReason(ctx context.Context, update types.CoagentSourcePacket) string {
	// Rows that can never resolve into reconcile's pending view are stale by
	// definition: the pending lister requires a positive lifecycle version,
	// and an empty-direction row has no dispatch contract. Without these
	// discharges a malformed packet wedged the whole desk — the occurrence
	// finder still matched it, resolve exact-id'ed it, and reconcile
	// reported "not pending" forever (sa1 residue storm).
	if update.LifecycleVersion <= 0 {
		return "missing_lifecycle_version"
	}
	switch update.Direction {
	case types.LifecyclePacketDirectionControl, types.LifecyclePacketDirectionProducerReport:
		trajectoryID := strings.TrimSpace(update.TrajectoryID)
		if trajectoryID == "" {
			return "missing_trajectory"
		}
		trajectory, err := s.GetLifecycleTrajectory(ctx, update.OwnerID, update.ComputerID, trajectoryID)
		if err != nil || trajectory.Status != types.TrajectoryLive {
			if err != nil && !errors.Is(err, ErrNotFound) {
				return "" // read failure: retryable, not stale
			}
			return "trajectory_not_live"
		}
		workID := strings.TrimSpace(update.TargetWorkItemID)
		if update.Direction == types.LifecyclePacketDirectionProducerReport {
			workID = strings.TrimSpace(firstNonEmptyStore(update.ProducerWorkItemID, update.WorkItemID))
		}
		if workID != "" {
			work, workErr := s.GetLifecycleWorkItem(ctx, update.OwnerID, update.ComputerID, workID)
			if workErr != nil && !errors.Is(workErr, ErrNotFound) {
				return ""
			}
			if workErr != nil || work.Status != types.WorkItemOpen {
				return "work_item_not_open"
			}
		}
		return ""
	case types.LifecyclePacketDirectionDirective:
		recordID := strings.TrimSpace(update.SourceRecordID)
		if recordID == "" {
			return "missing_source_record"
		}
		if _, err := s.GetCommitmentRecord(ctx, update.OwnerID, update.ComputerID, recordID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return "source_record_missing"
			}
			return ""
		}
		return ""
	default:
		return "" // unrecognized direction — cannot classify, cannot expire
	}
}

// firstNonEmptyStore returns the first non-empty trimmed string.
func firstNonEmptyStore(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// expireStalePacketCommandID is deterministic per packet+version so a
// mid-migration crash replays into the stored receipt instead of double
// committing.
func expireStalePacketCommandID(update types.CoagentSourcePacket) string {
	return fmt.Sprintf("expire-stale-packet:%s:%d", strings.TrimSpace(update.UpdateID), update.LifecycleVersion)
}

// ExpireStalePendingLifecyclePacket discharges one stale unbound packet
// through the recorded expire command and marks its deterministic wake row
// projected in the same commit. Returns true when a command was issued.
func (s *Store) ExpireStalePendingLifecyclePacket(ctx context.Context, update types.CoagentSourcePacket, reason string) (bool, error) {
	wakeID := ""
	if update.Direction == types.LifecyclePacketDirectionControl ||
		update.Direction == types.LifecyclePacketDirectionProducerReport ||
		update.Direction == types.LifecyclePacketDirectionDirective {
		wakeKey := "wake:" + updateObjectCanonicalID(update)
		if id, err := lifecycleCanonicalID(ogKindActorWakeOutbox, update.OwnerID, update.ComputerID, wakeKey); err == nil {
			wakeID = id
		}
	}
	req := types.ExpireStaleLifecyclePacketRequest{
		OwnerID:                  update.OwnerID,
		ComputerID:               update.ComputerID,
		CommandID:                expireStalePacketCommandID(update),
		UpdateID:                 update.UpdateID,
		ProducerAgentID:          update.AgentID,
		ProducerUpdateID:         update.ProducerUpdateID,
		TrajectoryID:             update.TrajectoryID,
		TargetAgentID:            update.TargetAgentID,
		ExpectedLifecycleVersion: update.LifecycleVersion,
		ExpectedRunID:            update.DeliveredToRunID,
		StaleReason:              reason,
		WakeCanonicalID:          wakeID,
	}
	digest, err := ComputeExpireStaleLifecyclePacketDigest(req)
	if err != nil {
		return false, err
	}
	req.CommandDigest = digest
	if _, err := s.ExpireStaleLifecyclePacket(ctx, req); err != nil {
		if errors.Is(err, ErrLifecycleCommandConflict) {
			return false, nil // packet moved under us — next pass or the live path owns it
		}
		return false, err
	}
	return true, nil
}

// updateObjectCanonicalID reconstructs a worker_update row's canonical ID
// from its immutable body fields — the envelope's OwnerID/ComputerID may be
// empty on pre-scope rows, so the body is the authority.
func updateObjectCanonicalID(update types.CoagentSourcePacket) string {
	key := strings.TrimSpace(update.TrajectoryID) + "\x00" + strings.TrimSpace(update.TargetAgentID) + "\x00" + strings.TrimSpace(update.AgentID) + "\x00" + strings.TrimSpace(update.ProducerUpdateID)
	id, err := lifecycleCanonicalID(ogKindWorkerUpdate, update.OwnerID, update.ComputerID, key)
	if err != nil {
		return ""
	}
	return id
}

// MigrateActorWakeOutbox mints the durable actor-wake outbox objects for every
// obligation-bearing canonical object that predates the outbox fold. It runs
// once per marker version inside the write fence at kernel cutover; before
// minting, it discharges pending packets that can never deliver (settled
// work, dead trajectory, missing record) through the recorded expire command
// so stale obligations converge instead of re-arming every boot. Returns the
// number of outbox objects minted.
func (s *Store) MigrateActorWakeOutbox(ctx context.Context) (int, error) {
	if s.ogStore == nil {
		return 0, fmt.Errorf("migrate actor wake outbox: object graph not initialized")
	}
	markerID, err := lifecycleCanonicalID(ogKindMigrationMarker, "system", "", migrateActorWakeOutboxMarkerKey)
	if err != nil {
		return 0, fmt.Errorf("migrate actor wake outbox: marker id: %w", err)
	}
	if _, err := s.ogStore.GetObject(ctx, markerID); err == nil {
		return 0, nil // already ran at this version
	} else if !errors.Is(err, objectgraph.ErrNotFound) && !errors.Is(err, ErrNotFound) {
		return 0, fmt.Errorf("migrate actor wake outbox: read marker: %w", err)
	}
	kinds := []objectgraph.ObjectKind{
		ogKindWorkerUpdate, ogKindWorkItem, ogKindLifecycleCancelIntent,
		ogKindEngineeringAssignment, ogKindTexRev, ogKindRun,
	}
	minted := 0
	expired := 0
	for _, kind := range kinds {
		// The host lists each kind on its custodian's behalf (a Texture
		// revision is kept by Texture); read undeclared, the reader gate
		// refuses the list at enforce and the pass aborts every boot.
		listCtx := ctx
		if _, ok := objectgraph.CustodianOf(kind); ok {
			listCtx = objectgraph.WithCustodianReader(ctx, kind)
		}
		objects, err := s.ogListAllObjectsByKind(listCtx, kind)
		if err != nil {
			return minted, fmt.Errorf("migrate actor wake outbox: list %s: %w", kind, err)
		}
		for _, obj := range objects {
			// Stale pending packets discharge before a wake can be minted for
			// them: an undeliverable obligation re-armed forever is the storm
			// this pass retires (sa1-wake-outbox-rearm-storm-2026-10-06).
			if kind == ogKindWorkerUpdate {
				update, decErr := decodeLifecycleObject[types.CoagentSourcePacket](obj)
				if decErr == nil && update.Disposition == types.UpdatePending &&
					update.LifecycleVersion > 0 &&
					strings.TrimSpace(update.DeliveredToRunID) == "" {
					if reason := s.StalePendingLifecyclePacketReason(ctx, update); reason != "" {
						discharged, expErr := s.ExpireStalePendingLifecyclePacket(ctx, update, reason)
						if expErr != nil {
							log.Printf("migrate actor wake outbox: expire stale packet %s: %v", update.UpdateID, expErr)
						} else if discharged {
							expired++
							continue // discharged — no wake owed
						}
					}
				}
			}
			outboxes, err := actorWakeOutboxFromObject(obj, s.actorWakeResolverObjects(ctx, obj, objects))
			if err != nil {
				// One malformed/unmappable object must not abort the migration
				// and strand every later pending packet — now that the boot
				// wake-loop is removed this outbox is the only delivery path.
				log.Printf("migrate actor wake outbox: skip %s %s: %v", kind, obj.CanonicalID, err)
				continue
			}
			for _, outbox := range outboxes {
				if outbox.CanonicalID == "" {
					continue
				}
				// Fresh obligation: mint only if no wake row exists yet.
				condition := objectgraph.ObjectCondition{CanonicalID: outbox.CanonicalID, Exists: false}
				if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{condition}, objectgraph.Batch{Objects: []objectgraph.Object{outbox}}); err != nil {
					if !errors.Is(err, objectgraph.ErrConflict) {
						return minted, fmt.Errorf("migrate actor wake outbox: mint %s: %w", outbox.CanonicalID, err)
					}
					// A wake row already exists. If it is projected but its source
					// obligation is still open (e.g. delivered-bound to a run that
					// died before consuming), the projector has nothing left to
					// drain — re-arm it so the pending work resumes from the tape.
					existing, getErr := s.ogStore.GetObject(ctx, outbox.CanonicalID)
					if getErr != nil {
						continue
					}
					var existingMeta struct {
						Projected bool `json:"projected"`
					}
					if json.Unmarshal(existing.Metadata, &existingMeta) != nil || !existingMeta.Projected {
						continue // unprojected wake will drain; nothing to do
					}
					rearmed := outbox
					rearmed.CreatedAt = existing.CreatedAt
					rearmed.UpdatedAt = time.Now().UTC()
					rearmed.ContentHash = objectgraph.ContentHash(rearmed.ObjectKind, rearmed.Body, rearmed.Metadata)
					recond := objectgraph.ObjectCondition{CanonicalID: outbox.CanonicalID, Exists: true, ExpectedContentHash: existing.ContentHash}
					if rerr := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{recond}, objectgraph.Batch{Objects: []objectgraph.Object{rearmed}}); rerr == nil {
						minted++
					}
				} else {
					minted++
				}
			}
		}
	}
	// Marker commits last: a crash before it reruns the (idempotent) pass;
	// after it, boot never scans again at this version.
	markerBody := actorWakeOutboxMigrationMarker{Version: migrateActorWakeOutboxMarkerKey, AppliedAt: time.Now().UTC(), Minted: minted, Expired: expired}
	markerObj, err := lifecycleObject(ogKindMigrationMarker, "system", "", migrateActorWakeOutboxMarkerKey, markerBody, map[string]any{"migration": migrateActorWakeOutboxMarkerKey}, markerBody.AppliedAt, markerBody.AppliedAt)
	if err != nil {
		return minted, fmt.Errorf("migrate actor wake outbox: build marker: %w", err)
	}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: markerID, Exists: false}}, objectgraph.Batch{Objects: []objectgraph.Object{markerObj}}); err != nil && !errors.Is(err, objectgraph.ErrConflict) {
		return minted, fmt.Errorf("migrate actor wake outbox: write marker: %w", err)
	}
	if expired > 0 {
		log.Printf("migrate actor wake outbox: expired %d stale pending packets", expired)
	}
	if minted > 0 {
		s.signalActorWakes()
	}
	return minted, nil
}

func (s *Store) lifecycleGraph() objectgraph.Store {
	if s.ogReadStore != nil {
		return s.ogReadStore
	}
	return s.ogStore
}

func (s *Store) lifecycleGetObject(ctx context.Context, kind objectgraph.ObjectKind, ownerID, computerID, key string) (objectgraph.Object, error) {
	graph := s.lifecycleGraph()
	if stage := inboxStage(ctx); stage != nil {
		graph = stage
	}
	if graph == nil {
		return objectgraph.Object{}, fmt.Errorf("store: object graph not initialized")
	}
	id, err := lifecycleCanonicalID(kind, ownerID, computerID, key)
	if err != nil {
		return objectgraph.Object{}, err
	}
	obj, err := graph.GetObject(ctx, id)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return objectgraph.Object{}, ErrNotFound
	}
	return obj, err
}

func decodeLifecycleObject[T any](obj objectgraph.Object) (T, error) {
	var rec T
	if err := json.Unmarshal(obj.Body, &rec); err != nil {
		return rec, err
	}
	// R5a frozen-vocabulary decode boundary: a persisted kind string is
	// interpreted here. Kinds outside the frozen table are not frozen
	// vocabulary and refuse loudly instead of minting silent semantics.
	switch typed := any(rec).(type) {
	case types.LifecycleCommandReceipt:
		if _, ok := vocabmigrate.DecodeLifecycleCommandKind(typed.Kind); !ok {
			return rec, fmt.Errorf("lifecycle: unknown frozen command kind %q", string(typed.Kind))
		}
	case types.LifecycleEvent:
		if _, ok := vocabmigrate.DecodeLifecycleEventKind(typed.Kind); !ok {
			return rec, fmt.Errorf("lifecycle: unknown frozen event kind %q", string(typed.Kind))
		}
	}
	return rec, nil
}

func normalizeLifecycleScope(ownerID, computerID string) (string, string, error) {
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return "", "", fmt.Errorf("lifecycle: owner_id and computer_id are required")
	}
	return ownerID, computerID, nil
}

func (s *Store) replayLifecycleCommand(ctx context.Context, ownerID, computerID, commandID, digest string) (types.LifecycleResult, bool, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindLifecycleCmd, ownerID, computerID, commandID)
	if errors.Is(err, ErrNotFound) {
		return types.LifecycleResult{}, false, nil
	}
	if err != nil {
		return types.LifecycleResult{}, false, err
	}
	receipt, err := decodeLifecycleObject[types.LifecycleCommandReceipt](obj)
	if err != nil {
		return types.LifecycleResult{}, false, err
	}
	if receipt.CommandDigest != digest {
		return types.LifecycleResult{}, true, ErrLifecycleCommandConflict
	}
	if receipt.StoredResult != nil {
		stored := receipt.StoredResult
		receipt.StoredResult = nil
		revision, revisionErr := s.lifecycleStoredRevision(ctx, ownerID, computerID, commandID, stored)
		if revisionErr != nil {
			return types.LifecycleResult{}, true, revisionErr
		}
		return types.LifecycleResult{
			Receipt: receipt, Trajectory: stored.Trajectory, Schema: stored.Schema,
			WorkItem: stored.WorkItem, Agent: stored.Agent, Update: stored.Update,
			Events: stored.Events, Replay: true, Document: stored.Document, Revision: revision,
			TextureTurn: stored.TextureTurn, Controls: stored.Controls, TargetWorkItems: stored.TargetWorkItems,
		}, true, nil
	}
	result := types.LifecycleResult{Receipt: receipt, Replay: true}
	if receipt.TrajectoryID != "" {
		trajectory, getErr := s.GetLifecycleTrajectory(ctx, ownerID, computerID, receipt.TrajectoryID)
		if getErr != nil {
			return types.LifecycleResult{}, true, getErr
		}
		result.Trajectory = trajectory
		snapshot, snapshotErr := s.GetLifecycleSnapshot(ctx, ownerID, computerID, receipt.TrajectoryID)
		if snapshotErr != nil {
			return types.LifecycleResult{}, true, snapshotErr
		}
		result.Document, result.Revision = &snapshot.Document, &snapshot.HeadRevision
	}
	for _, ref := range receipt.ResultEventRefs {
		eventObj, getErr := s.lifecycleGraph().GetObject(ctx, ref)
		if getErr != nil {
			return types.LifecycleResult{}, true, getErr
		}
		event, decodeErr := decodeLifecycleObject[types.LifecycleEvent](eventObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, true, decodeErr
		}
		result.Events = append(result.Events, event)
	}
	if receipt.Kind == types.LifecycleCommitArtifactHead && len(result.Events) == 1 {
		refs := result.Events[0].ArtifactRefs
		if len(refs) == 2 {
			revisionObj, getErr := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, refs[1])
			if getErr != nil {
				return types.LifecycleResult{}, true, getErr
			}
			revision, decodeErr := decodeLifecycleObject[types.Revision](revisionObj)
			if decodeErr != nil {
				return types.LifecycleResult{}, true, decodeErr
			}
			result.Revision = &revision
		}
	}
	return result, true, nil
}

// lifecycleStoredRevision returns the revision a command's stored result
// carries: the embedded copy, or the revision object the command names by id.
// A revision is immutable and is read by its own id, never as the document's
// latest head, so a later revision cannot leak into an earlier command's
// result. A revision a command names must never be retired; a missing one is
// an error, never a nil revision.
//
// The read declares the revision's custodian as reader. That is not a
// widening: the caller already read this command (choir.lifecycle_command is
// kernel-owned, readable by any reader), and a command written before
// store-once carried this very revision inside it. The store is rebuilding a
// value the command held, not opening Texture's revisions to a new reader.
func (s *Store) lifecycleStoredRevision(ctx context.Context, ownerID, computerID, commandID string, stored *types.LifecycleStoredResult) (*types.Revision, error) {
	if stored.Revision != nil || strings.TrimSpace(stored.RevisionID) == "" {
		return stored.Revision, nil
	}
	revision, err := s.GetLifecycleRevision(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ownerID, computerID, stored.RevisionID)
	if err != nil {
		// The cause is formatted with %v, deliberately not wrapped with %w: a
		// chain would re-match ErrNotFound, which callers read as "no such
		// turn". So errors.Is on the cause never fires; the revision id and
		// command id in the message carry the detail.
		return nil, fmt.Errorf("%w: revision %q named by command %q: %v", ErrLifecycleStoredRevisionUnavailable, stored.RevisionID, commandID, err)
	}
	return &revision, nil
}

// The forms a stored result takes, counted per committed command.
const (
	lifecycleFormSlim             = "slim"              // the revision is named by id
	lifecycleFormEmbeddedMismatch = "embedded_mismatch" // the batch writes the revision, but its object body is not the revision's own JSON
	lifecycleFormEmbeddedHead     = "embedded_head"     // the revision was written by an earlier batch (a head the command read)
	lifecycleFormNoRevision       = "no_revision"       // the command carries no revision
)

// lifecycleBatchRevisionForm decides the form of a command's stored result:
// slim only when the batch writes exactly this revision, meaning an object at
// the revision's canonical id whose body is the revision's own JSON. Only
// then is a second copy in the command redundant; any doubt keeps it embedded.
// The second json.Marshal of the revision below is the proof of "the revision's
// own JSON": it is the same call lifecycleObject made for the object body, so
// byte equality means the reader will decode exactly what the command would
// have embedded. Do not replace it with a cheaper check.
func lifecycleBatchRevisionForm(objects []objectgraph.Object, ownerID, computerID string, revision *types.Revision) string {
	if revision == nil || strings.TrimSpace(revision.RevisionID) == "" {
		return lifecycleFormNoRevision
	}
	canonicalID, err := lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, revision.RevisionID)
	if err != nil {
		return lifecycleFormEmbeddedMismatch
	}
	body, err := json.Marshal(revision)
	if err != nil {
		return lifecycleFormEmbeddedMismatch
	}
	for _, obj := range objects {
		if obj.ObjectKind == ogKindTexRev && obj.CanonicalID == canonicalID {
			if bytes.Equal(obj.Body, body) {
				return lifecycleFormSlim
			}
			return lifecycleFormEmbeddedMismatch
		}
	}
	return lifecycleFormEmbeddedHead
}

func validateLifecycleCommand(commandID, digest, trajectoryID string) error {
	if strings.TrimSpace(commandID) == "" || strings.TrimSpace(digest) == "" || strings.TrimSpace(trajectoryID) == "" {
		return fmt.Errorf("lifecycle: command_id, command digest, and trajectory_id are required")
	}
	return nil
}

// validateLifecycleSettlementRule enforces the closed durable-work/v1 predicate vocabulary.
func validateLifecycleSettlementRule(rule types.SettlementRule, subjectRefs map[string]string) error {
	if rule.Version != types.LifecycleReducerVersion || !rule.RequireNoOpenWorkItems || len(rule.RequiredSubjectRefs) == 0 {
		return fmt.Errorf("lifecycle settlement rule requires version %q, no-open-work, and subject refs: %w", types.LifecycleReducerVersion, ErrLifecycleInvalidTransition)
	}
	seen := make(map[string]struct{}, len(rule.RequiredSubjectRefs))
	for _, rawKey := range rule.RequiredSubjectRefs {
		key := strings.TrimSpace(rawKey)
		if key == "" || strings.TrimSpace(subjectRefs[key]) == "" {
			return fmt.Errorf("lifecycle settlement rule subject ref %q is unavailable: %w", rawKey, ErrLifecycleInvalidTransition)
		}
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("lifecycle settlement rule subject ref %q is duplicated: %w", key, ErrLifecycleInvalidTransition)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// StartLifecycle atomically creates one trajectory, initial work item, durable agent activation, event, and command receipt. Effects remain disabled.
func (s *Store) StartLifecycle(ctx context.Context, req types.StartLifecycleRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID = strings.TrimSpace(req.CommandID)
	req.StartRequestDigest = strings.TrimSpace(req.StartRequestDigest)
	req.TrajectoryID = strings.TrimSpace(req.TrajectoryID)
	if err := validateLifecycleCommand(req.CommandID, req.StartRequestDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedStartDigest, startDigestErr := ComputeStartLifecycleRequestDigest(req)
	if err := requireLifecycleDigest(req.StartRequestDigest, computedStartDigest, startDigestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	docID := strings.TrimSpace(req.InitialDocument.DocID)
	deskProfile := strings.TrimSpace(req.Agent.Profile)
	if deskProfile != deskmanifest.DocumentCustodianName() && !deskmanifest.IsAssignmentPerformer(deskProfile) {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: durable subject profile must be texture or engineering: %w", ErrLifecycleInvalidTransition)
	}
	expectedAgentID := deskProfile + ":" + docID
	if req.InitialWork.WorkItemID == "" || docID == "" || strings.TrimSpace(req.InitialRevision.RevisionID) == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: initial doc_id, revision_id, and work_item_id are required")
	}
	if strings.TrimSpace(req.Agent.AgentID) != expectedAgentID ||
		strings.TrimSpace(req.Agent.Role) != deskProfile ||
		strings.TrimSpace(req.Agent.ChannelID) != docID {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: durable subject must be %s with matching profile/role and document channel: %w", expectedAgentID, ErrLifecycleInvalidTransition)
	}
	if assigned := strings.TrimSpace(req.InitialWork.AssignedAgentID); assigned != "" && assigned != expectedAgentID {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: initial work assignment must target %s: %w", expectedAgentID, ErrLifecycleInvalidTransition)
	}
	if req.InitialRevision.DocID != "" && strings.TrimSpace(req.InitialRevision.DocID) != strings.TrimSpace(req.InitialDocument.DocID) {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: initial revision doc_id mismatch")
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	subjectRefs := make(map[string]string, len(req.SubjectRefs)+1)
	for key, value := range req.SubjectRefs {
		subjectRefs[key] = value
	}
	if err := validateLifecycleSettlementRule(req.SettlementRule, subjectRefs); err != nil {
		return types.LifecycleResult{}, err
	}
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.StartRequestDigest); found || replayErr != nil {
		return replay, replayErr
	}
	now := time.Now().UTC()
	trajectory := types.TrajectoryRecord{
		TrajectoryID: req.TrajectoryID, OwnerID: ownerID, ComputerID: computerID,
		Kind: req.Kind, SubjectRefs: subjectRefs, Status: types.TrajectoryLive,
		SettlementRule: req.SettlementRule, LifecycleVersion: 1, ReducerSeq: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	if trajectory.Kind == "" {
		trajectory.Kind = types.TrajectoryKindTask
	}
	if trajectory.SubjectRefs == nil {
		trajectory.SubjectRefs = make(map[string]string)
	}
	trajectory.SubjectRefs["doc_id"] = strings.TrimSpace(req.InitialDocument.DocID)
	workInput := req.InitialWork
	if strings.TrimSpace(workInput.AssignedAgentID) == "" {
		workInput.AssignedAgentID = strings.TrimSpace(req.Agent.AgentID)
	}
	work, err := normalizeLifecycleWork(workInput, ownerID, computerID, req.TrajectoryID, now)
	if err != nil {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: initial work: %w", err)
	}
	work.LifecycleVersion, work.LastReducerSeq = 1, 1
	agent := req.Agent
	if strings.TrimSpace(agent.ActiveRunID) != "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: active_run_id is reducer-owned: %w", ErrLifecycleInvalidTransition)
	}
	agent.OwnerID, agent.ComputerID = ownerID, computerID
	if strings.TrimSpace(agent.Profile) != strings.TrimSpace(agent.Role) {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: agent profile and role must match: %w", ErrLifecycleInvalidTransition)
	}
	// "processor" and "reconciler" are frozen-history recognition for replay,
	// not live agent profiles.
	switch strings.TrimSpace(agent.Profile) {
	case deskmanifest.DocumentCustodianName(), deskmanifest.PerformerName(), deskmanifest.ResearcherName(), "processor", "reconciler":
	default:
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: effects-capable agent profile is not admissible: %w", ErrLifecycleInvalidTransition)
	}
	if strings.TrimSpace(work.AuthorityProfile) == "" {
		work.AuthorityProfile = agent.Profile
	}
	if strings.TrimSpace(work.AuthorityProfile) != strings.TrimSpace(agent.Profile) {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: initial work authority does not match assigned agent: %w", ErrLifecycleInvalidTransition)
	}
	if agent.ComputerID == "" {
		agent.ComputerID = computerID
	}
	agent.LifecycleVersion, agent.LastReducerSeq = 1, 1
	if agent.CreatedAt.IsZero() {
		agent.CreatedAt = now
	}
	agent.UpdatedAt = now
	document := req.InitialDocument
	document.DocID, document.OwnerID, document.ComputerID, document.TrajectoryID = strings.TrimSpace(document.DocID), ownerID, computerID, req.TrajectoryID
	document.CurrentRevisionID, document.CreatedAt, document.UpdatedAt = strings.TrimSpace(req.InitialRevision.RevisionID), now, now
	revision := req.InitialRevision
	revision.RevisionID, revision.DocID = strings.TrimSpace(revision.RevisionID), document.DocID
	revision.OwnerID, revision.ComputerID, revision.TrajectoryID = ownerID, computerID, req.TrajectoryID
	revision.VersionNumber, revision.ParentRevisionID, revision.CreatedAt = 0, "", now
	if revision.AuthorKind == "" {
		revision.AuthorKind = types.AuthorAppAgent
	}
	if strictInitialText(ctx) {
		// The caller is not the owner's browser (a desk's in-process
		// choir.ProductAPI call): its text keeps the authoring rules.
		revision, _, _, err = prepareTextureRevisionV2(revision)
	} else {
		revision, _, _, err = prepareOwnerInputTextureRevisionV2(revision)
	}
	if err != nil {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: prepare initial revision: %w", err)
	}
	expectedRevisionHash := types.ComputeStructuredRevisionHash("", revision.Content, revision.BodyDoc, revision.SourceEntities, revision.Provenance)
	if revision.RevisionHash != "" && revision.RevisionHash != expectedRevisionHash {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle start: initial revision hash mismatch: %w", ErrLifecycleInvalidTransition)
	}
	revision.RevisionHash = expectedRevisionHash

	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, WorkItemID: work.WorkItemID,
		Kind: types.LifecycleTrajectoryStarted, ReducerVersion: types.LifecycleReducerVersion,
		ReducerSeq: 1, CommandID: req.CommandID, CommandDigest: req.StartRequestDigest,
		ArtifactRefs: []string{document.DocID, revision.RevisionID}, CreatedAt: now,
	}

	trajectoryObj, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, 1), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	workObj, err := lifecycleObject(ogKindWorkItem, ownerID, computerID, work.WorkItemID, work, lifecycleMetadata("work_item_id", work.WorkItemID, computerID, req.TrajectoryID, 1), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	agentMeta := lifecycleMetadata("agent_id", agent.AgentID, computerID, req.TrajectoryID, 1)
	agentMeta["channel_id"] = agent.ChannelID
	agentObj, err := lifecycleObject(ogKindAgent, ownerID, computerID, agent.AgentID, agent, agentMeta, agent.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	documentMeta := lifecycleMetadata("doc_id", document.DocID, computerID, req.TrajectoryID, 1)
	documentMeta["current_revision_id"] = document.CurrentRevisionID
	documentObj, err := lifecycleObject(ogKindTexDoc, ownerID, computerID, document.DocID, document, documentMeta, now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	revisionMeta := lifecycleMetadata("revision_id", revision.RevisionID, computerID, req.TrajectoryID, 1)
	revisionMeta["doc_id"] = document.DocID
	revisionMeta["revision_hash"] = revision.RevisionHash
	revisionObj, err := lifecycleObject(ogKindTexRev, ownerID, computerID, revision.RevisionID, revision, revisionMeta, now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	revisionDocumentEdgeID, err := objectgraph.BuildEdgeID(revisionObj.CanonicalID, documentObj.CanonicalID, ogEdgeDocRevision, json.RawMessage(`{}`))
	if err != nil {
		return types.LifecycleResult{}, err
	}
	revisionDocumentEdge := objectgraph.Edge{EdgeID: revisionDocumentEdgeID, FromID: revisionObj.CanonicalID, ToID: documentObj.CanonicalID, Kind: ogEdgeDocRevision, Metadata: json.RawMessage(`{}`), CreatedAt: now}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, 1), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt := types.LifecycleCommandReceipt{
		CommandID: req.CommandID, CommandDigest: req.StartRequestDigest, Kind: types.LifecycleStart,
		OwnerID: ownerID, ComputerID: computerID, TrajectoryID: req.TrajectoryID,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: 1,
		ResultEventRefs: []string{eventObj.CanonicalID}, CreatedAt: now,
	}
	receiptObj, err := lifecycleObject(ogKindLifecycleCmd, ownerID, computerID, req.CommandID, receipt, lifecycleMetadata("command_id", req.CommandID, computerID, req.TrajectoryID, 1), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}

	legacyTrajectoryID, err := objectgraph.BuildCanonicalID(ogKindTrajectory, ownerID, objectgraph.StableSuffixFromKey(req.TrajectoryID))
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID}, {CanonicalID: workObj.CanonicalID},
		{CanonicalID: documentObj.CanonicalID}, {CanonicalID: revisionObj.CanonicalID},
		{CanonicalID: eventObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
	}
	if legacyTrajectoryID != trajectoryObj.CanonicalID {
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: legacyTrajectoryID})
	}
	if existingAgent, getErr := s.lifecycleGetObject(ctx, ogKindAgent, ownerID, computerID, agent.AgentID); getErr == nil {
		storedAgent, decodeErr := decodeLifecycleObject[types.AgentRecord](existingAgent)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		if storedAgent.AgentID != agent.AgentID || storedAgent.OwnerID != ownerID ||
			storedAgent.ComputerID != computerID ||
			storedAgent.Profile != agent.Profile || storedAgent.Role != agent.Role ||
			storedAgent.ChannelID != agent.ChannelID {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle start: existing durable subject binding conflicts with %s", agent.AgentID)
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: existingAgent.CanonicalID, Exists: true, ExpectedContentHash: existingAgent.ContentHash})
		agent.ActiveRunID = storedAgent.ActiveRunID
		agent.CreatedAt = storedAgent.CreatedAt
		agentObj, err = lifecycleObject(ogKindAgent, ownerID, computerID, agent.AgentID, agent, agentMeta, existingAgent.CreatedAt, now)
		if err != nil {
			return types.LifecycleResult{}, err
		}
	} else if errors.Is(getErr, ErrNotFound) {
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: agentObj.CanonicalID})
	} else {
		return types.LifecycleResult{}, getErr
	}
	result := types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, WorkItem: &work, Agent: &agent, Document: &document, Revision: &revision, Events: []types.LifecycleEvent{event}}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.StartRequestDigest, conditions,
		[]objectgraph.Object{documentObj, revisionObj, trajectoryObj, workObj, agentObj, eventObj, receiptObj},
		result, revisionDocumentEdge)
}

func (s *Store) lifecycleTrajectoryExists(ctx context.Context, ownerID, trajectoryID string) (bool, error) {
	ownerID, trajectoryID = strings.TrimSpace(ownerID), strings.TrimSpace(trajectoryID)
	if ownerID == "" || trajectoryID == "" {
		return false, nil
	}
	objs, err := s.ogListAllByMetadata(ctx, ogKindTrajectory, "trajectory_id", trajectoryID)
	if err != nil {
		return false, err
	}
	for _, obj := range objs {
		trajectory, decodeErr := decodeLifecycleObject[types.TrajectoryRecord](obj)
		if decodeErr != nil {
			return false, decodeErr
		}
		if trajectory.OwnerID == ownerID && trajectory.TrajectoryID == trajectoryID && trajectory.LifecycleVersion > 0 {
			return true, nil
		}
	}
	return false, nil
}
func (s *Store) GetLifecycleTrajectory(ctx context.Context, ownerID, computerID, trajectoryID string) (types.TrajectoryRecord, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindTrajectory, ownerID, computerID, trajectoryID)
	if err != nil {
		return types.TrajectoryRecord{}, err
	}
	return decodeLifecycleObject[types.TrajectoryRecord](obj)
}

func (s *Store) GetLifecycleDocument(ctx context.Context, ownerID, computerID, docID string) (types.Document, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if err != nil {
		return types.Document{}, err
	}
	return decodeLifecycleObject[types.Document](obj)
}

func (s *Store) GetLifecycleRevision(ctx context.Context, ownerID, computerID, revisionID string) (types.Revision, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, revisionID)
	if err != nil {
		return types.Revision{}, err
	}
	return decodeLifecycleObject[types.Revision](obj)
}
func (s *Store) GetLifecycleRun(ctx context.Context, ownerID, computerID, runID string) (types.RunRecord, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindRun, ownerID, computerID, runID)
	if err != nil {
		return types.RunRecord{}, err
	}
	run, err := decodeLifecycleObject[types.RunRecord](obj)
	if err != nil {
		return types.RunRecord{}, err
	}
	if run.OwnerID != strings.TrimSpace(ownerID) || run.ComputerID != strings.TrimSpace(computerID) || run.RunID != strings.TrimSpace(runID) {
		return types.RunRecord{}, ErrLifecycleInvalidTransition
	}
	return run, nil
}

// UpdateLifecycleDocumentTitleAuthority changes only the owner-visible title
// projection. It preserves lifecycle state, artifact head, and reducer
// sequencing while conditionally replacing the scoped document object.
func (s *Store) UpdateLifecycleDocumentTitleAuthority(ctx context.Context, ownerID, computerID, docID, title string) (types.Document, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return types.Document{}, err
	}
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return types.Document{}, ErrNotFound
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	documentObj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if err != nil {
		return types.Document{}, err
	}
	document, err := decodeLifecycleObject[types.Document](documentObj)
	if err != nil {
		return types.Document{}, err
	}
	now := time.Now().UTC()
	document.Title, document.UpdatedAt = title, now
	var metadata map[string]any
	if err := json.Unmarshal(documentObj.Metadata, &metadata); err != nil {
		return types.Document{}, fmt.Errorf("decode lifecycle document metadata: %w", err)
	}
	metadata["title"], metadata["updated_at"] = title, now.Format(time.RFC3339Nano)
	updated, err := lifecycleObject(ogKindTexDoc, ownerID, computerID, docID, document, metadata, documentObj.CreatedAt, now)
	if err != nil {
		return types.Document{}, err
	}
	condition := objectgraph.ObjectCondition{
		CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash,
	}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{condition}, objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			return types.Document{}, ErrConcurrentStateChange
		}
		return types.Document{}, err
	}
	return document, nil
}

// ListLifecycleRunsByState returns lifecycle-owned runs in one computer with
// the requested state. A non-empty ownerID narrows the result; the boot
// recovery caller intentionally exhausts all owners. Legacy runs are excluded.
func (s *Store) ListLifecycleRunsByState(ctx context.Context, ownerID, computerID string, state types.RunState) ([]types.RunRecord, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if computerID == "" {
		return nil, fmt.Errorf("list lifecycle runs: computer_id is required")
	}
	if !state.Valid() {
		return nil, fmt.Errorf("list lifecycle runs: invalid state %q", state)
	}
	objs, err := s.ogListAllByMetadata(ctx, ogKindRun, "state", string(state))
	if err != nil {
		return nil, fmt.Errorf("list lifecycle runs: %w", err)
	}
	runs := make([]types.RunRecord, 0, len(objs))
	for _, obj := range objs {
		if (ownerID != "" && obj.OwnerID != ownerID) || obj.ComputerID != computerID {
			continue
		}
		run, decodeErr := decodeLifecycleObject[types.RunRecord](obj)
		if decodeErr != nil || !lifecycleRunProjection(obj, run) ||
			(ownerID != "" && run.OwnerID != ownerID) || run.ComputerID != computerID || run.State != state {
			continue
		}
		runs = append(runs, run)
	}
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].CreatedAt.Equal(runs[j].CreatedAt) {
			return runs[i].RunID < runs[j].RunID
		}
		return runs[i].CreatedAt.Before(runs[j].CreatedAt)
	})
	return runs, nil
}

// ForEachLifecycleRunsByState visits lifecycle-owned runs in one computer and
// state, one object-graph page at a time. A non-empty ownerID narrows the
// result. It does not accumulate the full metadata keyset.
func (s *Store) ForEachLifecycleRunsByState(ctx context.Context, ownerID, computerID string, state types.RunState, fn func(types.RunRecord) error) error {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if computerID == "" {
		return fmt.Errorf("list lifecycle runs: computer_id is required")
	}
	if !state.Valid() {
		return fmt.Errorf("list lifecycle runs: invalid state %q", state)
	}
	if fn == nil {
		return fmt.Errorf("list lifecycle runs: callback is required")
	}
	return s.ogForEachByMetadata(ctx, ogKindRun, "state", string(state), func(obj objectgraph.Object) error {
		if (ownerID != "" && obj.OwnerID != ownerID) || obj.ComputerID != computerID {
			return nil
		}
		run, decodeErr := decodeLifecycleObject[types.RunRecord](obj)
		if decodeErr != nil || !lifecycleRunProjection(obj, run) ||
			(ownerID != "" && run.OwnerID != ownerID) || run.ComputerID != computerID || run.State != state {
			return nil
		}
		return fn(run)
	})
}

func (s *Store) ListLifecycleTrajectoriesByOwner(ctx context.Context, ownerID, computerID string, limit int) ([]types.TrajectoryRecord, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("lifecycle trajectories: object graph not initialized")
	}
	objs, err := graph.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, []objectgraph.ObjectKind{ogKindTrajectory}, nil)
	if err != nil {
		return nil, err
	}
	trajectories := make([]types.TrajectoryRecord, 0)
	for _, obj := range objs {
		if obj.ObjectKind != ogKindTrajectory {
			continue
		}
		trajectory, decodeErr := decodeLifecycleObject[types.TrajectoryRecord](obj)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if trajectory.OwnerID == ownerID && trajectory.ComputerID == computerID && trajectory.LifecycleVersion > 0 {
			trajectories = append(trajectories, trajectory)
		}
	}
	sort.Slice(trajectories, func(i, j int) bool {
		if !trajectories[i].UpdatedAt.Equal(trajectories[j].UpdatedAt) {
			return trajectories[i].UpdatedAt.After(trajectories[j].UpdatedAt)
		}
		return trajectories[i].TrajectoryID < trajectories[j].TrajectoryID
	})
	if limit > 0 && len(trajectories) > limit {
		trajectories = trajectories[:limit]
	}
	return trajectories, nil
}

func (s *Store) ListLifecycleRunsByOwner(ctx context.Context, ownerID, computerID string, limit int) ([]types.RunRecord, error) {
	return s.listLifecycleRunsByScope(ctx, ownerID, computerID, limit, nil)
}

func (s *Store) ListLifecycleRunsByChannel(ctx context.Context, ownerID, computerID, channelID string, limit int) ([]types.RunRecord, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, ErrLifecycleInvalidTransition
	}
	// Metadata prefilter: skip rows whose metadata names another channel.
	// Lifecycle run writers omit channel_id, so a row without it is kept and
	// decided on its body.
	return s.listLifecycleRunsByScopeFiltered(ctx, ownerID, computerID, limit, func(metadata json.RawMessage) bool {
		var meta struct {
			ChannelID string `json:"channel_id"`
		}
		if json.Unmarshal(metadata, &meta) != nil {
			return true
		}
		return meta.ChannelID == "" || strings.TrimSpace(meta.ChannelID) == channelID
	}, func(run types.RunRecord) bool {
		return strings.TrimSpace(run.ChannelID) == channelID
	})
}

func (s *Store) listLifecycleRunsByScope(ctx context.Context, ownerID, computerID string, limit int, match func(types.RunRecord) bool) ([]types.RunRecord, error) {
	return s.listLifecycleRunsByScopeFiltered(ctx, ownerID, computerID, limit, nil, match)
}

func (s *Store) listLifecycleRunsByScopeFiltered(ctx context.Context, ownerID, computerID string, limit int, keepMetadata func(json.RawMessage) bool, match func(types.RunRecord) bool) ([]types.RunRecord, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("lifecycle runs: object graph not initialized")
	}
	// Run-kind rows only, scoped to the owner/computer columns, with bodies
	// fetched in batches inside one read transaction. Point-fetching each run
	// body under the engine mutex was the largest boot cost once per Texture
	// document (docs/archive/problems/texture-list-cold-latency-2026-10-09.md).
	objects, err := graph.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, []objectgraph.ObjectKind{ogKindRun}, func(_ objectgraph.ObjectKind, metadata json.RawMessage) bool {
		return keepMetadata == nil || keepMetadata(metadata)
	})
	if err != nil {
		return nil, fmt.Errorf("list lifecycle runs by scope: %w", err)
	}
	runs := make([]types.RunRecord, 0)
	for _, obj := range objects {
		run, decodeErr := decodeLifecycleObject[types.RunRecord](obj)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if run.OwnerID == ownerID && run.ComputerID == computerID && (match == nil || match(run)) {
			runs = append(runs, run)
		}
	}
	sort.Slice(runs, func(i, j int) bool {
		if !runs[i].CreatedAt.Equal(runs[j].CreatedAt) {
			return runs[i].CreatedAt.After(runs[j].CreatedAt)
		}
		return runs[i].RunID < runs[j].RunID
	})
	if limit > 0 && len(runs) > limit {
		runs = runs[:limit]
	}
	return runs, nil
}

func (s *Store) ListLifecycleRunsByTrajectory(ctx context.Context, ownerID, computerID, trajectoryID string, limit int) ([]types.RunRecord, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	trajectoryID = strings.TrimSpace(trajectoryID)
	if trajectoryID == "" {
		return nil, ErrLifecycleInvalidTransition
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("lifecycle runs: object graph not initialized")
	}
	objs, err := readTrajectoryKind(ctx, graph, ownerID, computerID, trajectoryID, ogKindRun)
	if err != nil {
		return nil, err
	}
	runs := make([]types.RunRecord, 0)
	for _, obj := range objs {
		if obj.ObjectKind != ogKindRun {
			continue
		}
		run, decodeErr := decodeLifecycleObject[types.RunRecord](obj)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if run.OwnerID == ownerID && run.ComputerID == computerID && run.TrajectoryID == trajectoryID {
			runs = append(runs, run)
		}
	}
	sort.Slice(runs, func(i, j int) bool {
		if !runs[i].CreatedAt.Equal(runs[j].CreatedAt) {
			return runs[i].CreatedAt.Before(runs[j].CreatedAt)
		}
		return runs[i].RunID < runs[j].RunID
	})
	if limit > 0 && len(runs) > limit {
		runs = runs[:limit]
	}
	return runs, nil
}

func (s *Store) ListActiveLifecycleRunsByTrajectory(ctx context.Context, ownerID, computerID, trajectoryID string, limit int) ([]types.RunRecord, error) {
	runs, err := s.ListLifecycleRunsByTrajectory(ctx, ownerID, computerID, trajectoryID, 0)
	if err != nil {
		return nil, err
	}
	active := make([]types.RunRecord, 0, len(runs))
	for _, run := range runs {
		if run.State.Active() {
			active = append(active, run)
		}
	}
	if limit > 0 && len(active) > limit {
		active = active[:limit]
	}
	return active, nil
}

func (s *Store) GetLifecycleWorkItem(ctx context.Context, ownerID, computerID, workItemID string) (types.WorkItemRecord, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindWorkItem, ownerID, computerID, workItemID)
	if err != nil {
		return types.WorkItemRecord{}, err
	}
	return decodeLifecycleObject[types.WorkItemRecord](obj)
}

// ListOpenAssignedLifecycleWorkItems returns every open lifecycle-owned work
// item assigned in one computer. The boot caller intentionally exhausts all
// owners so a process restart cannot strand a durable obligation.
func (s *Store) ListOpenAssignedLifecycleWorkItems(ctx context.Context, computerID string, limit int) ([]types.WorkItemRecord, error) {
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		return nil, fmt.Errorf("list open assigned lifecycle work items: computer_id is required")
	}
	if limit < 0 {
		return nil, fmt.Errorf("list open assigned lifecycle work items: limit must not be negative")
	}
	objs, err := s.ogListAllObjectsByKind(ctx, ogKindWorkItem)
	if err != nil {
		return nil, fmt.Errorf("list open assigned lifecycle work items: %w", err)
	}
	items := make([]types.WorkItemRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.ComputerID != computerID {
			continue
		}
		item, decodeErr := decodeLifecycleObject[types.WorkItemRecord](obj)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if item.ComputerID != computerID || item.Status != types.WorkItemOpen ||
			item.LifecycleVersion <= 0 || strings.TrimSpace(item.AssignedAgentID) == "" {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].WorkItemID < items[j].WorkItemID
		}
		return items[i].UpdatedAt.Before(items[j].UpdatedAt)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func (s *Store) ListLifecycleEvents(ctx context.Context, ownerID, computerID, trajectoryID string) ([]types.LifecycleEvent, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("lifecycle events: object graph not initialized")
	}
	objs, err := readTrajectoryKind(ctx, graph, ownerID, computerID, trajectoryID, ogKindLifecycleEvent)
	if err != nil {
		return nil, err
	}
	events := make([]types.LifecycleEvent, 0)
	for _, obj := range objs {
		if obj.ObjectKind != ogKindLifecycleEvent {
			continue
		}
		event, decodeErr := decodeLifecycleObject[types.LifecycleEvent](obj)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if event.TrajectoryID == trajectoryID {
			events = append(events, event)
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].ReducerSeq == events[j].ReducerSeq {
			return events[i].EventID < events[j].EventID
		}
		return events[i].ReducerSeq < events[j].ReducerSeq
	})
	return events, nil
}
func (s *Store) ListLifecycleEventPage(ctx context.Context, ownerID, computerID, trajectoryID string, after int64, limit int) (types.LifecycleEventPage, error) {
	if after < 0 {
		return types.LifecycleEventPage{}, fmt.Errorf("lifecycle events: after must be non-negative")
	}
	if limit <= 0 {
		limit = 100
	}

	if limit > 1000 {
		limit = 1000
	}
	all, err := s.ListLifecycleEvents(ctx, ownerID, computerID, trajectoryID)
	if err != nil {
		return types.LifecycleEventPage{}, err
	}
	watermark := int64(0)
	if len(all) > 0 {
		watermark = all[len(all)-1].ReducerSeq
	}
	page := types.LifecycleEventPage{Schema: types.DurableWorkSchemaV1, Events: make([]types.LifecycleEvent, 0, limit), NextCursor: after, Watermark: watermark}
	if after > watermark || (len(all) > 0 && after+1 < all[0].ReducerSeq) {
		return types.LifecycleEventPage{Schema: types.DurableWorkSchemaV1, CursorExpired: true, ReplayRequired: true, NextCursor: after, Watermark: watermark}, ErrLifecycleCursorExpired
	}
	for _, event := range all {
		if event.ReducerSeq <= after {
			continue
		}
		page.Events = append(page.Events, event)
		page.NextCursor = event.ReducerSeq
		if len(page.Events) == limit {
			break
		}
	}
	return page, nil
}

func (s *Store) ListLifecycleSubjects(ctx context.Context, computerID string) ([]types.AgentRecord, error) {
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		return nil, fmt.Errorf("list lifecycle subjects: computer_id is required")
	}
	graph := s.ogReader()
	if graph == nil {
		return nil, fmt.Errorf("list lifecycle subjects: object graph not initialized")
	}
	var objs []objectgraph.Object
	after := ""
	for {
		page, err := graph.ListObjectsPage(ctx, string(ogKindAgent), after, 1000)
		if err != nil {
			return nil, err
		}
		for _, obj := range page {
			if obj.ComputerID == computerID {
				objs = append(objs, obj)
			}
		}
		if len(page) < 1000 {
			break
		}
		after = page[len(page)-1].CanonicalID
	}
	subjects := make([]types.AgentRecord, 0, len(objs))
	for _, obj := range objs {
		agent, decodeErr := decodeLifecycleObject[types.AgentRecord](obj)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if agent.LifecycleVersion > 0 && agent.OwnerID != "" && agent.ComputerID != "" {
			subjects = append(subjects, agent)
		}
	}
	sort.Slice(subjects, func(i, j int) bool {
		if subjects[i].OwnerID != subjects[j].OwnerID {
			return subjects[i].OwnerID < subjects[j].OwnerID
		}
		if subjects[i].ComputerID != subjects[j].ComputerID {
			return subjects[i].ComputerID < subjects[j].ComputerID
		}
		return subjects[i].AgentID < subjects[j].AgentID
	})
	return subjects, nil
}

func (s *Store) ListPendingLifecycleUpdates(ctx context.Context, ownerID, computerID, targetAgentID string, limit int) ([]types.CoagentSourcePacket, error) {
	if limit <= 0 {
		limit = 100
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("lifecycle updates: object graph not initialized")
	}
	targetAgentID = strings.TrimSpace(targetAgentID)
	rows, err := graph.ListJSONBodyFieldsByKindOwner(ctx, string(ogKindWorkerUpdate), ownerID, []string{
		"$.target_agent_id",
		"$.disposition",
		"$.delivered_to_loop_id",
	}, lifecycleWorkerUpdateScanCap+1)
	if err != nil {
		return nil, err
	}
	if len(rows) > lifecycleWorkerUpdateScanCap {
		return nil, fmt.Errorf("lifecycle updates: scan cap %d exceeded for owner %s computer %s", lifecycleWorkerUpdateScanCap, ownerID, computerID)
	}
	canonicalIDs := make([]string, 0)
	for _, row := range rows {
		if len(row.Fields) < 3 {
			continue
		}
		if computerID != "" && strings.TrimSpace(row.ComputerID) != computerID {
			continue
		}
		if strings.TrimSpace(row.Fields[0]) != targetAgentID || strings.TrimSpace(row.Fields[1]) != string(types.UpdatePending) || strings.TrimSpace(row.Fields[2]) != "" {
			continue
		}
		if id := strings.TrimSpace(row.CanonicalID); id != "" {
			canonicalIDs = append(canonicalIDs, id)
		}
	}
	updates := make([]types.CoagentSourcePacket, 0)
	for _, id := range canonicalIDs {
		update, getErr := s.GetCoagentSourcePacket(ctx, id)
		if getErr != nil {
			if errors.Is(getErr, ErrNotFound) {
				continue
			}
			return nil, getErr
		}
		if update.LifecycleVersion > 0 && update.TargetAgentID == targetAgentID && update.Disposition == types.UpdatePending && update.DeliveredAt == nil && strings.TrimSpace(update.DeliveredToRunID) == "" {
			updates = append(updates, update)
		}
	}
	sort.Slice(updates, func(i, j int) bool {
		// Scheduling contract (I26): ArrivalOrdinal takes precedence over trajectory-local
		// ReducerSeq to guarantee cross-trajectory FIFO selection.
		if updates[i].ArrivalOrdinal != updates[j].ArrivalOrdinal {
			if updates[i].ArrivalOrdinal > 0 && updates[j].ArrivalOrdinal > 0 {
				return updates[i].ArrivalOrdinal < updates[j].ArrivalOrdinal
			}
			if updates[i].ArrivalOrdinal > 0 {
				return true
			}
			if updates[j].ArrivalOrdinal > 0 {
				return false
			}
		}
		if updates[i].ReducerSeq != updates[j].ReducerSeq {
			return updates[i].ReducerSeq < updates[j].ReducerSeq
		}
		return updates[i].UpdateID < updates[j].UpdateID
	})
	if len(updates) > limit {
		updates = updates[:limit]
	}
	return updates, nil
}

// ListAllPendingLifecycleUpdates is the activation-selection view. It avoids a
// fixed prefix cap so one exact trajectory/work occurrence set is never split
// merely because it contains occurrence 101.
func (s *Store) ListAllPendingLifecycleUpdates(ctx context.Context, ownerID, computerID, targetAgentID string) ([]types.CoagentSourcePacket, error) {
	return s.ListPendingLifecycleUpdates(ctx, ownerID, computerID, targetAgentID, int(^uint(0)>>1))
}

// ListActionablePendingLifecycleUpdates is the boot-sweep wake view: every
// producer report whose disposition is still pending for the target — unbound
// AND bound. DeliveredAt is the claim timestamp set at bind, not consumption,
// so it cannot filter here; consume-at-commit flips Disposition at commit, and
// a bound-but-pending packet is still an exact pending trigger whose claim run
// may have died without consuming it.
func (s *Store) ListActionablePendingLifecycleUpdates(ctx context.Context, ownerID, computerID, targetAgentID string) ([]types.CoagentSourcePacket, error) {
	targetAgentID = strings.TrimSpace(targetAgentID)
	byTarget, err := s.listActionablePendingLifecycleUpdates(ctx, ownerID, func(target string) bool { return target == targetAgentID })
	if err != nil {
		return nil, err
	}
	updates := byTarget[targetAgentID]
	if updates == nil {
		updates = make([]types.CoagentSourcePacket, 0)
	}
	return updates, nil
}

func (s *Store) listActionablePendingLifecycleUpdates(ctx context.Context, ownerID string, wantTarget func(string) bool) (map[string][]types.CoagentSourcePacket, error) {
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("lifecycle updates: object graph not initialized")
	}
	rows, err := graph.ListJSONBodyFieldsByKindOwner(ctx, string(ogKindWorkerUpdate), ownerID, []string{
		"$.target_agent_id",
		"$.disposition",
	}, lifecycleWorkerUpdateScanCap+1)
	if err != nil {
		return nil, err
	}
	if len(rows) > lifecycleWorkerUpdateScanCap {
		return nil, fmt.Errorf("lifecycle updates: scan cap %d exceeded for owner %s", lifecycleWorkerUpdateScanCap, ownerID)
	}
	byTarget := make(map[string][]types.CoagentSourcePacket)
	for _, row := range rows {
		if len(row.Fields) < 2 || strings.TrimSpace(row.Fields[1]) != string(types.UpdatePending) {
			continue
		}
		rowTarget := strings.TrimSpace(row.Fields[0])
		if wantTarget != nil && !wantTarget(rowTarget) {
			continue
		}
		update, getErr := s.GetCoagentSourcePacket(ctx, strings.TrimSpace(row.CanonicalID))
		if getErr != nil {
			if errors.Is(getErr, ErrNotFound) {
				continue
			}
			return nil, getErr
		}
		if update.Disposition == types.UpdatePending && update.TargetAgentID == rowTarget {
			byTarget[rowTarget] = append(byTarget[rowTarget], update)
		}
	}
	for target, updates := range byTarget {
		sortActionablePendingLifecycleUpdates(updates)
		byTarget[target] = updates
	}
	return byTarget, nil
}

func sortActionablePendingLifecycleUpdates(updates []types.CoagentSourcePacket) {
	sort.Slice(updates, func(i, j int) bool {
		// Scheduling contract (I26): same as ListPendingLifecycleUpdates —
		// ArrivalOrdinal takes precedence over trajectory-local ReducerSeq.
		if updates[i].ArrivalOrdinal != updates[j].ArrivalOrdinal {
			if updates[i].ArrivalOrdinal > 0 && updates[j].ArrivalOrdinal > 0 {
				return updates[i].ArrivalOrdinal < updates[j].ArrivalOrdinal
			}
			if updates[i].ArrivalOrdinal > 0 {
				return true
			}
			if updates[j].ArrivalOrdinal > 0 {
				return false
			}
		}
		if updates[i].ReducerSeq != updates[j].ReducerSeq {
			return updates[i].ReducerSeq < updates[j].ReducerSeq
		}
		return updates[i].UpdateID < updates[j].UpdateID
	})
}

func (s *Store) GetLifecycleUpdate(ctx context.Context, ownerID, computerID, trajectoryID, targetAgentID, producerAgentID, producerUpdateID string) (types.CoagentSourcePacket, error) {
	key := strings.TrimSpace(trajectoryID) + "\x00" + strings.TrimSpace(targetAgentID) + "\x00" + strings.TrimSpace(producerAgentID) + "\x00" + strings.TrimSpace(producerUpdateID)
	obj, err := s.lifecycleGetObject(ctx, ogKindWorkerUpdate, ownerID, computerID, key)
	if err != nil {
		return types.CoagentSourcePacket{}, err
	}
	return decodeLifecycleObject[types.CoagentSourcePacket](obj)
}

// GetLifecycleHeadView returns the trajectory, its bound document, and the
// head the snapshot would bind (Trajectory, Document, HeadRevision,
// CurrentDocumentHead), by point reads. It omits the trajectory's work items,
// runs, agents, updates, assignments, and events, so it is the read for
// classifying a document's activation at boot and wake.
func (s *Store) GetLifecycleHeadView(ctx context.Context, ownerID, computerID, trajectoryID string) (types.LifecycleSnapshot, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return types.LifecycleSnapshot{}, err
	}
	trajectoryID = strings.TrimSpace(trajectoryID)
	if trajectoryID == "" {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle head view: trajectory_id is required")
	}
	trajectory, err := s.GetLifecycleTrajectory(ctx, ownerID, computerID, trajectoryID)
	if err != nil {
		return types.LifecycleSnapshot{}, err
	}
	if trajectory.TrajectoryID != trajectoryID || trajectory.LifecycleVersion <= 0 {
		return types.LifecycleSnapshot{}, ErrNotFound
	}
	docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
	document, err := s.GetLifecycleDocument(ctx, ownerID, computerID, docID)
	if err != nil {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle head view: bound document %q: %w", docID, err)
	}
	headRevisionID := document.CurrentRevisionID
	if trajectory.Status != types.TrajectoryLive && strings.TrimSpace(trajectory.TerminalArtifactHeadRef) != "" {
		headRevisionID = trajectory.TerminalArtifactHeadRef
	}
	head, err := s.GetLifecycleRevision(ctx, ownerID, computerID, headRevisionID)
	if err != nil {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle head view: bound head revision %q: %w", headRevisionID, err)
	}
	view := types.LifecycleSnapshot{Schema: types.DurableWorkSchemaV1, Trajectory: trajectory, Document: document, HeadRevision: head}
	if document.CurrentRevisionID != headRevisionID {
		current, err := s.GetLifecycleRevision(ctx, ownerID, computerID, document.CurrentRevisionID)
		if err != nil {
			return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle head view: current document head revision %q: %w", document.CurrentRevisionID, err)
		}
		view.CurrentDocumentHead = &current
	}
	return view, nil
}

func (s *Store) GetLifecycleSnapshot(ctx context.Context, ownerID, computerID, trajectoryID string) (types.LifecycleSnapshot, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return types.LifecycleSnapshot{}, err
	}
	trajectoryID = strings.TrimSpace(trajectoryID)
	if trajectoryID == "" {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle snapshot: trajectory_id is required")
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle snapshot: object graph not initialized")
	}
	// Scope the snapshot read to the kinds the assembly consumes and, within
	// those, to the trajectory's rows — so the serializable read fetches
	// bodies for this trajectory's lifecycle objects (plus the doc/revision
	// chain, which is addressed by canonical id and may predate trajectory
	// metadata) instead of every object in the computer.
	//
	// The document binding (subject_refs.doc_id) is fixed when the trajectory
	// starts, so it is read first and documents and revisions are narrowed to
	// that one document. Without it every Texture document and revision in the
	// computer was fetched, once per document at boot
	// (docs/archive/problems/texture-list-cold-latency-2026-10-09.md).
	bound, err := s.GetLifecycleTrajectory(ctx, ownerID, computerID, trajectoryID)
	if err != nil {
		return types.LifecycleSnapshot{}, err
	}
	boundDocID := strings.TrimSpace(bound.SubjectRefs["doc_id"])
	if objects, ok, err := s.readLifecycleTrajectoryObjects(ctx, graph, ownerID, computerID, trajectoryID, boundDocID); err != nil {
		return types.LifecycleSnapshot{}, err
	} else if ok {
		snapshot, err := assembleLifecycleSnapshot(objects, trajectoryID)
		if err == nil {
			return snapshot, nil
		}
		// A document or revision not under its key, or a row without its
		// trajectory metadata: the scan below decides, as it always did.
		log.Printf("lifecycle snapshot: index read for trajectory %s fell back to the scan: %v", trajectoryID, err)
	}
	objects, err := s.scanLifecycleSnapshotObjects(ctx, graph, ownerID, computerID, trajectoryID, boundDocID)
	if err != nil {
		return types.LifecycleSnapshot{}, err
	}
	return assembleLifecycleSnapshot(objects, trajectoryID)
}

// lifecycleTrajectoryKinds are the snapshot's kinds whose rows carry the
// trajectory in their metadata.
// readTrajectoryKind reads one kind's objects of one trajectory through the
// (object_kind, og_meta_trajectory_id) index, the way the lifecycle snapshot
// reads them. A read of the computer's whole snapshot, then a filter, read
// every body on the computer to return a few (2026-11-01).
func readTrajectoryKind(ctx context.Context, graph *objectgraph.SQLStore, ownerID, computerID, trajectoryID string, kind objectgraph.ObjectKind) ([]objectgraph.Object, error) {
	keep := func(_ objectgraph.ObjectKind, metadata json.RawMessage) bool {
		var meta struct {
			TrajectoryID string `json:"trajectory_id"`
		}
		return json.Unmarshal(metadata, &meta) == nil && meta.TrajectoryID == trajectoryID
	}
	objs, _, err := graph.ReadTrajectorySnapshot(ctx, ownerID, computerID, trajectoryID, []objectgraph.ObjectKind{kind}, keep, nil)
	return objs, err
}

var lifecycleTrajectoryKinds = []objectgraph.ObjectKind{
	ogKindTrajectory, ogKindWorkItem, ogKindRun, ogKindAgent, ogKindWorkerUpdate,
	ogKindEngineeringAssignment, ogKindLifecycleEvent,
}

// readLifecycleTrajectoryObjects reads a snapshot's objects through the
// trajectory index: the trajectory's rows, then the bound document and the
// revisions the assembly needs (its current head, and a terminal
// trajectory's artifact head), by key, in the same read transaction. ok is
// false when the index read is not available. The scan it replaces read the
// metadata of every lifecycle object, document and revision of the computer:
// 416 ms per call on the paper
// (docs/problems/research-more-slow-and-hidden-2026-10-21.md, E6).
func (s *Store) readLifecycleTrajectoryObjects(ctx context.Context, graph *objectgraph.SQLStore, ownerID, computerID, trajectoryID, boundDocID string) ([]objectgraph.Object, bool, error) {
	if boundDocID == "" {
		return nil, false, nil
	}
	docKey, err := lifecycleCanonicalID(ogKindTexDoc, ownerID, computerID, boundDocID)
	if err != nil {
		return nil, false, err
	}
	keep := func(_ objectgraph.ObjectKind, metadata json.RawMessage) bool {
		var meta struct {
			TrajectoryID string `json:"trajectory_id"`
		}
		return json.Unmarshal(metadata, &meta) == nil && meta.TrajectoryID == trajectoryID
	}
	follow := func(have []objectgraph.Object) []string {
		next := []string{docKey}
		for _, obj := range have {
			var revisionID string
			switch obj.ObjectKind {
			case ogKindTexDoc:
				if doc, err := decodeLifecycleObject[types.Document](obj); err == nil && doc.DocID == boundDocID {
					revisionID = doc.CurrentRevisionID
				}
			case ogKindTrajectory:
				if traj, err := decodeLifecycleObject[types.TrajectoryRecord](obj); err == nil && traj.TrajectoryID == trajectoryID && traj.Status != types.TrajectoryLive {
					revisionID = traj.TerminalArtifactHeadRef
				}
			}
			if revisionID = strings.TrimSpace(revisionID); revisionID != "" {
				if key, err := lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, revisionID); err == nil {
					next = append(next, key)
				}
			}
		}
		return next
	}
	return graph.ReadTrajectorySnapshot(ctx, ownerID, computerID, trajectoryID, lifecycleTrajectoryKinds, keep, follow)
}

// scanLifecycleSnapshotObjects reads a snapshot's objects by scanning the
// metadata of every object of the snapshot's kinds.
func (s *Store) scanLifecycleSnapshotObjects(ctx context.Context, graph *objectgraph.SQLStore, ownerID, computerID, trajectoryID, boundDocID string) ([]objectgraph.Object, error) {
	snapshotKinds := []objectgraph.ObjectKind{
		ogKindTrajectory, ogKindTexDoc, ogKindTexRev, ogKindWorkItem,
		ogKindRun, ogKindAgent, ogKindWorkerUpdate, ogKindEngineeringAssignment,
		ogKindLifecycleEvent,
	}
	objects, err := graph.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, snapshotKinds, func(kind objectgraph.ObjectKind, metadata json.RawMessage) bool {
		var meta struct {
			TrajectoryID string `json:"trajectory_id"`
			DocID        string `json:"doc_id"`
		}
		decodeErr := json.Unmarshal(metadata, &meta)
		if kind == ogKindTexDoc || kind == ogKindTexRev {
			// Keep anything that cannot be attributed to another document.
			return boundDocID == "" || decodeErr != nil || meta.DocID == "" || meta.DocID == boundDocID
		}
		if decodeErr != nil {
			return false
		}
		return meta.TrajectoryID == trajectoryID
	})
	if err != nil {
		return nil, err
	}
	return objects, nil
}

// assembleLifecycleSnapshot builds a trajectory's snapshot from its objects.
func assembleLifecycleSnapshot(objects []objectgraph.Object, trajectoryID string) (types.LifecycleSnapshot, error) {
	snapshot := types.LifecycleSnapshot{Schema: types.DurableWorkSchemaV1}
	documents := make(map[string]types.Document)
	revisions := make(map[string]types.Revision)
	trajectoryFound := false
	var activationCreatedAt time.Time
	for _, obj := range objects {
		switch obj.ObjectKind {
		case ogKindTrajectory:
			trajectory, decodeErr := decodeLifecycleObject[types.TrajectoryRecord](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if trajectory.TrajectoryID == trajectoryID && trajectory.LifecycleVersion > 0 {
				snapshot.Trajectory = trajectory
				trajectoryFound = true
			}
		case ogKindTexDoc:
			document, decodeErr := decodeLifecycleObject[types.Document](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			documents[document.DocID] = document
		case ogKindTexRev:
			revision, decodeErr := decodeLifecycleObject[types.Revision](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			revisions[revision.RevisionID] = revision
		case ogKindWorkItem:
			work, decodeErr := decodeLifecycleObject[types.WorkItemRecord](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if work.TrajectoryID == trajectoryID && work.LifecycleVersion > 0 {
				snapshot.WorkItems = append(snapshot.WorkItems, work)
			}
		case ogKindRun:
			run, decodeErr := decodeLifecycleObject[types.RunRecord](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if run.TrajectoryID == trajectoryID && (activationCreatedAt.IsZero() || run.CreatedAt.After(activationCreatedAt)) {
				activationCreatedAt = run.CreatedAt
				snapshot.Activation = types.LifecycleActivationProjection{AgentID: run.AgentID, RunID: run.RunID, State: run.State}
			}
		case ogKindAgent:
			agent, decodeErr := decodeLifecycleObject[types.AgentRecord](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if agent.LifecycleVersion > 0 && lifecycleObjectTrajectoryID(obj) == trajectoryID {
				snapshot.Agents = append(snapshot.Agents, agent)
			}
		case ogKindWorkerUpdate:
			update, decodeErr := decodeLifecycleObject[types.CoagentSourcePacket](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if update.TrajectoryID == trajectoryID && update.LifecycleVersion > 0 {
				snapshot.Updates = append(snapshot.Updates, update)
			}
		case ogKindEngineeringAssignment:
			assignment, decodeErr := decodeLifecycleObject[types.EngineeringAssignment](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if assignment.Binding.TrajectoryID == trajectoryID {
				snapshot.EngineeringAssignments = append(snapshot.EngineeringAssignments, assignment)
			}
		case ogKindLifecycleEvent:
			event, decodeErr := decodeLifecycleObject[types.LifecycleEvent](obj)
			if decodeErr != nil {
				return types.LifecycleSnapshot{}, decodeErr
			}
			if event.TrajectoryID == trajectoryID {
				snapshot.Events = append(snapshot.Events, event)
			}
		}
	}
	if !trajectoryFound {
		return types.LifecycleSnapshot{}, ErrNotFound
	}
	docID := strings.TrimSpace(snapshot.Trajectory.SubjectRefs["doc_id"])
	document, ok := documents[docID]
	if !ok {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle snapshot: bound document %q not found", docID)
	}
	headRevisionID := document.CurrentRevisionID
	if snapshot.Trajectory.Status != types.TrajectoryLive && strings.TrimSpace(snapshot.Trajectory.TerminalArtifactHeadRef) != "" {
		headRevisionID = snapshot.Trajectory.TerminalArtifactHeadRef
	}
	head, ok := revisions[headRevisionID]
	if !ok {
		return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle snapshot: bound head revision %q not found", headRevisionID)
	}
	snapshot.Document, snapshot.HeadRevision = document, head
	if document.CurrentRevisionID != headRevisionID {
		current, currentOK := revisions[document.CurrentRevisionID]
		if !currentOK {
			return types.LifecycleSnapshot{}, fmt.Errorf("lifecycle snapshot: current document head revision %q not found", document.CurrentRevisionID)
		}
		snapshot.CurrentDocumentHead = &current
	}
	sort.Slice(snapshot.WorkItems, func(i, j int) bool { return snapshot.WorkItems[i].WorkItemID < snapshot.WorkItems[j].WorkItemID })
	sort.Slice(snapshot.Agents, func(i, j int) bool { return snapshot.Agents[i].AgentID < snapshot.Agents[j].AgentID })
	sort.Slice(snapshot.EngineeringAssignments, func(i, j int) bool {
		if snapshot.EngineeringAssignments[i].AssignmentID != snapshot.EngineeringAssignments[j].AssignmentID {
			return snapshot.EngineeringAssignments[i].AssignmentID < snapshot.EngineeringAssignments[j].AssignmentID
		}
		return snapshot.EngineeringAssignments[i].Binding.Attempt < snapshot.EngineeringAssignments[j].Binding.Attempt
	})
	sort.Slice(snapshot.Updates, func(i, j int) bool {
		if snapshot.Updates[i].ReducerSeq == snapshot.Updates[j].ReducerSeq {
			return snapshot.Updates[i].UpdateID < snapshot.Updates[j].UpdateID
		}
		return snapshot.Updates[i].ReducerSeq < snapshot.Updates[j].ReducerSeq
	})
	sort.Slice(snapshot.Events, func(i, j int) bool {
		if snapshot.Events[i].ReducerSeq == snapshot.Events[j].ReducerSeq {
			return snapshot.Events[i].EventID < snapshot.Events[j].EventID
		}
		return snapshot.Events[i].ReducerSeq < snapshot.Events[j].ReducerSeq
	})
	if snapshot.Activation.AgentID == "" && len(snapshot.Agents) > 0 {
		snapshot.Activation = types.LifecycleActivationProjection{
			AgentID: snapshot.Agents[0].AgentID,
			State:   types.RunPassivated,
		}
	}
	if len(snapshot.Events) > 0 {
		snapshot.Watermark = snapshot.Events[len(snapshot.Events)-1].ReducerSeq
		snapshot.SnapshotCursor = snapshot.Watermark
	}
	return snapshot, nil
}

func lifecycleObjectTrajectoryID(obj objectgraph.Object) string {
	var metadata struct {
		TrajectoryID string `json:"trajectory_id"`
	}
	if json.Unmarshal(obj.Metadata, &metadata) != nil {
		return ""
	}
	return strings.TrimSpace(metadata.TrajectoryID)
}

func (s *Store) lifecycleTransitionObjects(ctx context.Context, kind objectgraph.ObjectKind, trajectoryID, ownerID, computerID string) ([]objectgraph.Object, error) {
	objs, err := s.ogListAllByMetadata(ctx, kind, "trajectory_id", trajectoryID)
	if err != nil {
		return nil, err
	}
	filtered := objs[:0]
	for _, obj := range objs {
		if obj.OwnerID == ownerID && obj.ComputerID == computerID {
			filtered = append(filtered, obj)
			continue
		}
		var scope struct {
			OwnerID    string `json:"owner_id"`
			ComputerID string `json:"computer_id"`
		}
		if json.Unmarshal(obj.Body, &scope) == nil && scope.OwnerID == ownerID && scope.ComputerID == computerID {
			filtered = append(filtered, obj)
		}
	}
	return filtered, nil
}

func (s *Store) lifecycleTransitionReceipt(now time.Time, ownerID, computerID, trajectoryID, commandID, digest string, kind types.LifecycleCommandKind, seq int64, events []objectgraph.Object) (types.LifecycleCommandReceipt, objectgraph.Object, error) {
	refs := make([]string, 0, len(events))
	for _, event := range events {
		refs = append(refs, event.CanonicalID)
	}
	receipt := types.LifecycleCommandReceipt{
		CommandID: commandID, CommandDigest: digest, Kind: kind,
		OwnerID: ownerID, ComputerID: computerID, TrajectoryID: trajectoryID,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: seq,
		ResultEventRefs: refs, CreatedAt: now,
	}
	obj, err := lifecycleObject(ogKindLifecycleCmd, ownerID, computerID, commandID, receipt, lifecycleMetadata("command_id", commandID, computerID, trajectoryID, seq), now, now)
	return receipt, obj, err
}

func (s *Store) commitLifecycleTransition(ctx context.Context, ownerID, computerID, commandID, digest string, conditions []objectgraph.ObjectCondition, objects []objectgraph.Object, result types.LifecycleResult, edges ...objectgraph.Edge) (types.LifecycleResult, error) {
	if s.ogStore == nil {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle: object graph not initialized")
	}
	storedReceipt := result.Receipt
	if trajectoryID := strings.TrimSpace(storedReceipt.TrajectoryID); trajectoryID != "" && commandID != "" {
		if intentObj, intentErr := s.lifecycleGetObject(ctx, ogKindLifecycleCancelIntent, ownerID, computerID, trajectoryID); intentErr == nil {
			intent, decodeErr := decodeLifecycleObject[types.LifecycleCancellationIntent](intentObj)
			allowedFate := storedReceipt.Kind == types.LifecycleSetEngineeringCapsuleDisposition || storedReceipt.Kind == types.LifecycleCancelEngineeringAssignment || storedReceipt.Kind == types.LifecycleRecordEngineeringAssignment || storedReceipt.Kind == types.LifecycleTerminalizeRun || storedReceipt.Kind == types.LifecycleReactivateRun || storedReceipt.Kind == types.LifecycleExpireStalePacket
			lateEvidence := false
			for _, event := range result.Events {
				if event.Kind == types.LifecycleUpdateLate {
					lateEvidence = true
					break
				}
			}
			if decodeErr != nil || (commandID != intent.CommandID && !allowedFate && !lateEvidence) {
				return types.LifecycleResult{}, ErrConcurrentStateChange
			}
		} else if !errors.Is(intentErr, ErrNotFound) {
			return types.LifecycleResult{}, intentErr
		}
	}
	storedReceipt.StoredResult = &types.LifecycleStoredResult{
		Trajectory: result.Trajectory, Schema: result.Schema, WorkItem: result.WorkItem,
		Agent: result.Agent, Update: result.Update, Events: result.Events,
		Document: result.Document, Revision: result.Revision, TextureTurn: result.TextureTurn,
		Controls: result.Controls, TargetWorkItems: result.TargetWorkItems,
	}
	// A revision this batch writes is named, not copied: the revision object
	// is the one home of its body (store once, R1). The form of every command
	// is counted, so a byte mismatch that keeps the revision embedded shows
	// as embedded_mismatch instead of a silent zero saving.
	form := lifecycleBatchRevisionForm(objects, ownerID, computerID, result.Revision)
	if form == lifecycleFormSlim {
		storedReceipt.StoredResult.Revision = nil
		storedReceipt.StoredResult.RevisionID = result.Revision.RevisionID
	}
	receiptObj, err := lifecycleObject(ogKindLifecycleCmd, ownerID, computerID, commandID, storedReceipt,
		lifecycleMetadata("command_id", commandID, computerID, result.Receipt.TrajectoryID, result.Receipt.ReducerSeq),
		result.Receipt.CreatedAt, result.Receipt.CreatedAt)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	replacedReceipt := false
	for i := range objects {
		if objects[i].CanonicalID == receiptObj.CanonicalID {
			objects[i] = receiptObj
			replacedReceipt = true
			break
		}
	}
	if !replacedReceipt {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle: transition receipt missing from atomic batch")
	}
	objects, conditions, err = s.appendActorWakeOutboxes(ctx, objects, conditions)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if err := s.ogStore.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects, Edges: edges}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, commandID, digest); found || replayErr != nil {
				return replay, replayErr
			}
			return types.LifecycleResult{}, ErrConcurrentStateChange
		}
		return types.LifecycleResult{}, err
	}
	// Counted on the success path only: a lost condition or a failed outbox
	// append commits nothing and counts nothing.
	s.telemetryStats.countLifecycleCommandForm(form)
	s.noteLifecycleRunWrites(result.Receipt.Kind, objects)
	s.signalActorWakesIfAny(objects)
	return result, nil
}

// appendActorWakeOutboxes derives every durable actor wake the batch's objects
// owe and appends the new (or re-armed) outbox rows plus their commit
// conditions. Idempotent: the wake key is deterministic, so a prior transition
// on the same source may already have minted it — an existing unprojected wake
// with identical body is kept (guard on its hash); an already-projected wake is
// re-armed for this transition (the obligation it signals is still open); only
// a body drift on a pending wake is a real conflict.
func (s *Store) appendActorWakeOutboxes(ctx context.Context, objects []objectgraph.Object, conditions []objectgraph.ObjectCondition) ([]objectgraph.Object, []objectgraph.ObjectCondition, error) {
	seenObjects := make(map[string]struct{}, len(objects))
	for _, obj := range objects {
		seenObjects[obj.CanonicalID] = struct{}{}
	}
	seenConditions := make(map[string]struct{}, len(conditions))
	for _, condition := range conditions {
		seenConditions[condition.CanonicalID] = struct{}{}
	}
	for _, obj := range objects {
		outboxes, outboxErr := actorWakeOutboxFromObject(obj, s.actorWakeResolverObjects(ctx, obj, objects))
		if outboxErr != nil {
			return nil, nil, fmt.Errorf("lifecycle: derive actor wake outbox: %w", outboxErr)
		}
		for _, outbox := range outboxes {
			if outbox.CanonicalID == "" {
				continue
			}
			if _, exists := seenObjects[outbox.CanonicalID]; !exists {
				existing, getErr := s.lifecycleGraph().GetObject(ctx, outbox.CanonicalID)
				switch {
				case errors.Is(getErr, objectgraph.ErrNotFound):
					objects = append(objects, outbox)
					seenObjects[outbox.CanonicalID] = struct{}{}
					conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: outbox.CanonicalID})
					seenConditions[outbox.CanonicalID] = struct{}{}
				case getErr != nil:
					return nil, nil, getErr
				default:
					var existingMeta struct {
						Projected bool `json:"projected"`
					}
					if json.Unmarshal(existing.Metadata, &existingMeta) != nil {
						return nil, nil, fmt.Errorf("lifecycle: decode actor wake outbox %s metadata", outbox.CanonicalID)
					}
					conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: outbox.CanonicalID, Exists: true, ExpectedContentHash: existing.ContentHash})
					seenConditions[outbox.CanonicalID] = struct{}{}
					if existingMeta.Projected {
						// Re-arm: the prior wake was consumed but the obligation is
						// still open, so this transition re-mints it unprojected.
						rearmed := outbox
						rearmed.CreatedAt = existing.CreatedAt
						objects = append(objects, rearmed)
						seenObjects[outbox.CanonicalID] = struct{}{}
					} else if !bytes.Equal(existing.Body, outbox.Body) {
						// Body (not metadata timestamps) carries the obligation; a
						// pending wake whose body changed means the source was
						// concurrently transitioned by a different command — the
						// canonical concurrent-state-change signal.
						//
						// CreatedAt is bookkeeping copied from the source object;
						// the store rounds DATETIME writes to whole seconds, so a
						// wake re-derived from a round-tripped source differs in
						// that field alone without any obligation change. Decode
						// both and compare the obligation fields before declaring
						// drift.
						var existingWake, newWake ActorWakeOutbox
						if json.Unmarshal(existing.Body, &existingWake) != nil || json.Unmarshal(outbox.Body, &newWake) != nil {
							return nil, nil, ErrConcurrentStateChange
						}
						existingWake.CreatedAt, newWake.CreatedAt = time.Time{}, time.Time{}
						if existingWake != newWake {
							return nil, nil, ErrConcurrentStateChange
						}
					}
				}
			}
			if _, exists := seenConditions[outbox.CanonicalID]; !exists {
				conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: outbox.CanonicalID})
				seenConditions[outbox.CanonicalID] = struct{}{}
			}
		}
	}
	return objects, conditions, nil
}

func (s *Store) lifecycleTrajectoryObject(ctx context.Context, ownerID, computerID, trajectoryID string) (objectgraph.Object, types.TrajectoryRecord, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindTrajectory, ownerID, computerID, trajectoryID)
	if err != nil {
		return objectgraph.Object{}, types.TrajectoryRecord{}, err
	}
	rec, err := decodeLifecycleObject[types.TrajectoryRecord](obj)
	return obj, rec, err
}

func (s *Store) lifecycleWorkObject(ctx context.Context, ownerID, computerID, workItemID string) (objectgraph.Object, types.WorkItemRecord, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindWorkItem, ownerID, computerID, workItemID)
	if err != nil {
		return objectgraph.Object{}, types.WorkItemRecord{}, err
	}
	rec, err := decodeLifecycleObject[types.WorkItemRecord](obj)
	return obj, rec, err
}

// workItemTerminal reads the desk protocol's transition table
// (internal/deskprotocol/transitions.go): a work item is terminal when the
// table names its state and no move leaves it.
func workItemTerminal(status types.WorkItemStatus) bool {
	return deskprotocol.Terminal(deskprotocol.MachineWorkItem, string(status))
}

// trajectoryMayMoveTo reports whether the table lets a trajectory in status
// move to next.
func trajectoryMayMoveTo(status, next types.TrajectoryStatus) bool {
	return deskprotocol.Allowed(deskprotocol.MachineTrajectory, string(status), string(next))
}

func (s *Store) lifecycleSettlementReady(ctx context.Context, trajectory types.TrajectoryRecord, prospectiveWork *types.WorkItemRecord, prospectiveUpdate *types.CoagentSourcePacket) (bool, error) {
	if err := validateLifecycleSettlementRule(trajectory.SettlementRule, trajectory.SubjectRefs); err != nil {
		return false, err
	}
	if trajectory.Kind == types.TrajectoryKindStory {
		// A living story has no work items (Cut 2 2b), so "no open work"
		// holds from its first commit: it never settles by draining work.
		return false, nil
	}
	if strings.TrimSpace(trajectory.TerminalArtifactHeadRef) == "" {
		return false, nil
	}
	for _, key := range trajectory.SettlementRule.RequiredSubjectRefs {
		if strings.TrimSpace(trajectory.SubjectRefs[key]) == "" {
			return false, nil
		}
	}
	// On the records route the records are the work (Cut 2 B10): a document
	// trajectory is not ready while its Texture has unread records or one of
	// its conversations has an open round.
	if docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"]); docID != "" {
		inbox := deskmanifest.DocumentInbox(docID)
		head, err := s.InboxHead(ctx, trajectory.OwnerID, trajectory.ComputerID, inbox)
		if err != nil {
			return false, err
		}
		if head > 0 {
			cursor, err := s.ReaderCursor(ctx, trajectory.OwnerID, trajectory.ComputerID, inbox, inbox)
			if err != nil {
				return false, err
			}
			if cursor < head {
				return false, nil
			}
		}
		rounds, err := s.OpenRounds(ctx, trajectory.OwnerID, trajectory.ComputerID, inbox)
		if err != nil {
			return false, err
		}
		if len(rounds) > 0 {
			return false, nil
		}
	}
	workObjs, err := s.lifecycleTransitionObjects(ctx, ogKindWorkItem, trajectory.TrajectoryID, trajectory.OwnerID, trajectory.ComputerID)
	if err != nil {
		return false, err
	}
	for _, obj := range workObjs {
		rec, decodeErr := decodeLifecycleObject[types.WorkItemRecord](obj)
		if decodeErr != nil {
			return false, decodeErr
		}
		if prospectiveWork != nil && rec.WorkItemID == prospectiveWork.WorkItemID {
			rec = *prospectiveWork
		}
		if !workItemTerminal(rec.Status) {
			return false, nil
		}
	}
	updateObjs, err := s.lifecycleTransitionObjects(ctx, ogKindWorkerUpdate, trajectory.TrajectoryID, trajectory.OwnerID, trajectory.ComputerID)
	if err != nil {
		return false, err
	}
	for _, obj := range updateObjs {
		update, decodeErr := decodeLifecycleObject[types.CoagentSourcePacket](obj)
		if decodeErr != nil {
			return false, decodeErr
		}
		if prospectiveUpdate != nil && update.UpdateID == prospectiveUpdate.UpdateID {
			update = *prospectiveUpdate
		}
		if update.Disposition == "" || update.Disposition == types.UpdatePending {
			return false, nil
		}
	}
	return true, nil
}

// QueueLifecycleUpdate atomically accepts one producer-scoped update into the
// durable backlog. Incorporation is a separate reducer transition.
func normalizeLifecycleWork(work types.WorkItemRecord, ownerID, computerID, trajectoryID string, now time.Time) (types.WorkItemRecord, error) {
	work.WorkItemID = strings.TrimSpace(work.WorkItemID)
	work.Objective = strings.TrimSpace(work.Objective)
	work.AssignedAgentID = strings.TrimSpace(work.AssignedAgentID)
	if work.WorkItemID == "" || work.Objective == "" || work.AssignedAgentID == "" {
		return types.WorkItemRecord{}, fmt.Errorf("lifecycle work: work_item_id, objective, and assigned_agent_id are required")
	}
	work.OwnerID, work.ComputerID, work.TrajectoryID = ownerID, computerID, trajectoryID
	work.Status, work.ResultRef = types.WorkItemOpen, ""
	work.ObjectiveFingerprint = objectgraph.SHA256([]byte(work.Objective))
	work.CreatedByRunID = ""
	if work.CreatedAt.IsZero() {
		work.CreatedAt = now
	}
	work.UpdatedAt = now
	return work, nil
}

func (s *Store) requireLifecycleAssignedAgent(ctx context.Context, ownerID, computerID, agentID string) (types.AgentRecord, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return types.AgentRecord{}, ErrLifecycleInvalidTransition
	}
	agent, err := s.GetAgentByScope(ctx, ownerID, computerID, agentID)
	if err != nil {
		return types.AgentRecord{}, err
	}
	// "processor" and "reconciler" are frozen-history recognition for replay,
	// not live agent profiles.
	switch strings.TrimSpace(agent.Profile) {
	case deskmanifest.DocumentCustodianName(), deskmanifest.PerformerName(), deskmanifest.ResearcherName(), "processor", "reconciler":
	default:
		return types.AgentRecord{}, ErrLifecycleInvalidTransition
	}
	if strings.TrimSpace(agent.Role) != strings.TrimSpace(agent.Profile) {
		return types.AgentRecord{}, ErrLifecycleInvalidTransition
	}
	if (deskmanifest.IsDocumentInbox(agentID) || deskmanifest.IsAssignmentInbox(agentID)) && agent.LifecycleVersion <= 0 {
		return types.AgentRecord{}, ErrLifecycleInvalidTransition
	}
	return agent, nil
}

func lifecycleWorkFingerprintAvailable(snapshot types.LifecycleSnapshot, workItemID, fingerprint string) bool {
	for _, existing := range snapshot.WorkItems {
		if existing.WorkItemID != workItemID && existing.ObjectiveFingerprint == fingerprint && existing.Status == types.WorkItemOpen {
			return false
		}
	}
	return true
}

func (s *Store) OpenLifecycleWork(ctx context.Context, req types.OpenLifecycleWorkRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest, req.TrajectoryID = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest), strings.TrimSpace(req.TrajectoryID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeOpenLifecycleWorkDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.Status != types.TrajectoryLive {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	now := time.Now().UTC()
	work, err := normalizeLifecycleWork(req.WorkItem, ownerID, computerID, req.TrajectoryID, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	// Open-work provenance participates in the command digest and is required
	// to prove later controller-to-target bindings. Initial lifecycle work still
	// discards caller retry ephemera in normalizeLifecycleWork.
	work.CreatedByRunID = strings.TrimSpace(req.WorkItem.CreatedByRunID)
	assignedAgent, agentErr := s.requireLifecycleAssignedAgent(ctx, ownerID, computerID, work.AssignedAgentID)
	var resultAgent *types.AgentRecord
	if errors.Is(agentErr, ErrNotFound) {
		// "processor" and "reconciler" are frozen-history recognition for replay,
		// not live agent profiles.
		switch strings.TrimSpace(work.AuthorityProfile) {
		case deskmanifest.PerformerName(), deskmanifest.ResearcherName(), "processor", "reconciler":
		default:
			return types.LifecycleResult{}, fmt.Errorf("lifecycle open work: assigned agent profile: %w", ErrLifecycleInvalidTransition)
		}
		if deskmanifest.IsDocumentInbox(work.AssignedAgentID) || deskmanifest.IsAssignmentInbox(work.AssignedAgentID) {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle open work: assigned agent: %w", ErrLifecycleInvalidTransition)
		}
	} else if agentErr != nil {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle open work: assigned agent: %w", agentErr)
	} else {
		if strings.TrimSpace(work.AuthorityProfile) != strings.TrimSpace(assignedAgent.Profile) {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle open work: authority profile does not match assigned agent: %w", ErrLifecycleInvalidTransition)
		}
		resultAgent = &assignedAgent
	}
	snapshot, err := s.GetLifecycleSnapshot(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if !lifecycleWorkFingerprintAvailable(snapshot, work.WorkItemID, work.ObjectiveFingerprint) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	nextSeq := trajectory.ReducerSeq + 1
	work.LifecycleVersion, work.LastReducerSeq = 1, nextSeq
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, WorkItemID: work.WorkItemID, Kind: types.LifecycleWorkOpened,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest, CreatedAt: now,
	}
	workObj, err := lifecycleObject(ogKindWorkItem, ownerID, computerID, work.WorkItemID, work, lifecycleMetadata("work_item_id", work.WorkItemID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleOpenWork, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: workObj.CanonicalID}, {CanonicalID: eventObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
	}
	objects := []objectgraph.Object{trajectoryUpdated, workObj, eventObj, receiptObj}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, WorkItem: &work, Agent: resultAgent, Events: []types.LifecycleEvent{event},
	})
}

// ReplaceLifecycleActivation atomically advances the durable subject to a new
// ephemeral run and records that run in the same object-graph transaction.
func (s *Store) ReplaceLifecycleActivation(ctx context.Context, req types.ReplaceLifecycleActivationRequest) (types.LifecycleResult, error) {
	return s.projectLifecycleRunWithRetry(ctx, req)
}

func lifecycleRunOwnsActivation(state types.RunState) bool {
	return state == types.RunPending || state == types.RunRunning
}

// lifecycleRunEndsActivation reports a state that releases the active slot
// and may settle the trajectory: a terminal state, or a passivation (a
// work-bound run passivates after the turn that settles its work; without
// this its trajectory stayed live forever,
// problems/passivated-final-turn-never-settles-trajectory-2026-11-05.md).
func lifecycleRunEndsActivation(state types.RunState) bool {
	return state.Terminal() || state == types.RunPassivated
}

func (s *Store) projectLifecycleRunWithRetry(ctx context.Context, req types.ReplaceLifecycleActivationRequest) (types.LifecycleResult, error) {
	for attempt := 0; attempt < 8; attempt++ {
		result, err := s.projectLifecycleRun(ctx, req)
		if !errors.Is(err, ErrConcurrentStateChange) {
			return result, err
		}
	}
	return types.LifecycleResult{}, ErrConcurrentStateChange
}

func lifecycleActivationWorkItemIDs(metadata map[string]any) ([]string, error) {
	if metadata == nil {
		return nil, nil
	}
	ids := make([]string, 0)
	seen := make(map[string]struct{})
	appendID := func(value string) error {
		value = strings.TrimSpace(value)
		if value == "" {
			return ErrLifecycleInvalidTransition
		}
		if _, duplicate := seen[value]; !duplicate {
			seen[value] = struct{}{}
			ids = append(ids, value)
		}
		return nil
	}
	rawList, hasList := metadata["work_item_ids"]
	if hasList {
		switch values := rawList.(type) {
		case []string:
			for _, value := range values {
				if err := appendID(value); err != nil {
					return nil, err
				}
			}
		case []any:
			for _, raw := range values {
				value, ok := raw.(string)
				if !ok {
					return nil, ErrLifecycleInvalidTransition
				}
				if err := appendID(value); err != nil {
					return nil, err
				}
			}
		default:
			return nil, ErrLifecycleInvalidTransition
		}
		if len(ids) == 0 {
			return nil, ErrLifecycleInvalidTransition
		}
	}
	if rawSingular, present := metadata["lifecycle_work_item_id"]; present {
		singular, ok := rawSingular.(string)
		if !ok || strings.TrimSpace(singular) == "" {
			return nil, ErrLifecycleInvalidTransition
		}
		singular = strings.TrimSpace(singular)
		if hasList {
			if _, found := seen[singular]; !found {
				return nil, ErrLifecycleInvalidTransition
			}
		} else if err := appendID(singular); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

var lifecycleControlRunAuthorityMetadataKeys = [...]string{
	"lifecycle_control_bindings",
	"assignment_trajectory_id",
	"trajectory_id",
	"lifecycle_work_item_id",
	"work_item_ids",
	"lifecycle_logical_activation_key",
	"lifecycle_failed_attempt_key",
	"lifecycle_activation_build_commit",
	"lifecycle_activation_versions",
	"request_source",
}

// preserveLifecycleControlRunAuthority makes the canonical object-graph run
// the sole authority for lifecycle control identity. Provider and actor state
// writers may be based on an older run body; they may update execution fields,
// but cannot erase a control appended after they loaded that body.
func preserveLifecycleControlRunAuthority(stored types.RunRecord, proposed *types.RunRecord) {
	if proposed == nil || metadataStringValueStore(stored.Metadata, "request_source") != "lifecycle_texture_control" {
		return
	}
	proposed.Prompt = stored.Prompt
	merged := make(map[string]any, len(proposed.Metadata)+len(lifecycleControlRunAuthorityMetadataKeys))
	for key, value := range proposed.Metadata {
		merged[key] = value
	}
	for _, key := range lifecycleControlRunAuthorityMetadataKeys {
		if value, exists := stored.Metadata[key]; exists {
			merged[key] = value
		} else {
			delete(merged, key)
		}
	}
	proposed.Metadata = merged
}

// ProjectTerminalLifecycleRun records the terminal state of an activation after
// its trajectory has already become terminal. It updates only the run
// projection: trajectory, work, update, event, and receipt authority are
// deliberately untouched.
func (s *Store) ProjectTerminalLifecycleRun(ctx context.Context, req types.ReplaceLifecycleActivationRequest) (types.LifecycleResult, error) {
	return s.projectLifecycleRunWithRetry(ctx, req)
}

func (s *Store) projectLifecycleRun(ctx context.Context, req types.ReplaceLifecycleActivationRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.AgentID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.AgentID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeReplaceLifecycleActivationDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	run := req.Run
	run.RunID, run.OwnerID, run.AgentID = strings.TrimSpace(run.RunID), strings.TrimSpace(run.OwnerID), strings.TrimSpace(run.AgentID)
	run.ComputerID, run.TrajectoryID = strings.TrimSpace(run.ComputerID), strings.TrimSpace(run.TrajectoryID)
	if run.RunID == "" || run.OwnerID != ownerID || run.ComputerID != computerID ||
		run.AgentID != req.AgentID || run.TrajectoryID != req.TrajectoryID || !run.State.Valid() {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.Status == types.TrajectoryCancelled && run.State != types.RunCancelled {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if trajectory.Status != types.TrajectoryLive && lifecycleRunOwnsActivation(run.State) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	runCanonicalID, err := lifecycleCanonicalID(ogKindRun, ownerID, computerID, run.RunID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runCondition := objectgraph.ObjectCondition{CanonicalID: runCanonicalID}
	var storedRun types.RunRecord
	existingRunObj, getRunErr := s.lifecycleGraph().GetObject(ctx, runCanonicalID)
	if getRunErr == nil {
		var decodeErr error
		storedRun, decodeErr = decodeLifecycleObject[types.RunRecord](existingRunObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		if storedRun.OwnerID != ownerID || storedRun.ComputerID != computerID ||
			storedRun.TrajectoryID != req.TrajectoryID || storedRun.AgentID != req.AgentID {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
		if storedRun.State.Terminal() && storedRun.State != run.State &&
			!(trajectory.Status == types.TrajectoryCancelled && run.State == types.RunCancelled) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		run.CreatedAt = storedRun.CreatedAt
		// Labels only grow, merged from the read this write is conditional on (MA3.5).
		mergeStoredRunLabels(storedRun, &run)
		runCondition.Exists, runCondition.ExpectedContentHash = true, existingRunObj.ContentHash
	} else if !errors.Is(getRunErr, objectgraph.ErrNotFound) {
		return types.LifecycleResult{}, getRunErr
	} else if trajectory.Status != types.TrajectoryLive {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if getRunErr == nil {
		preserveLifecycleControlRunAuthority(storedRun, &run)
	}
	boundWorkItemIDs, bindingErr := lifecycleActivationWorkItemIDs(run.Metadata)
	if bindingErr != nil {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}

	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		runCondition,
	}
	if errors.Is(getRunErr, objectgraph.ErrNotFound) && run.State.Active() && len(boundWorkItemIDs) > 0 {
		updateObjs, updatesErr := s.lifecycleTransitionObjects(ctx, ogKindWorkerUpdate, req.TrajectoryID, ownerID, computerID)
		if updatesErr != nil {
			return types.LifecycleResult{}, updatesErr
		}
		pendingTerminal := make(map[string]bool)
		for _, updateObj := range updateObjs {
			update, decodeErr := decodeLifecycleObject[types.CoagentSourcePacket](updateObj)
			if decodeErr != nil {
				return types.LifecycleResult{}, decodeErr
			}
			if strings.TrimSpace(update.AgentID) == req.AgentID &&
				update.Disposition == types.UpdatePending &&
				update.WorkDisposition != "" && update.WorkDisposition != types.WorkItemOpen {
				pendingTerminal[strings.TrimSpace(update.WorkItemID)] = true
			}
		}
		for _, workItemID := range boundWorkItemIDs {
			workObj, work, workErr := s.lifecycleWorkObject(ctx, ownerID, computerID, workItemID)
			if workErr != nil {
				return types.LifecycleResult{}, workErr
			}
			if work.LifecycleVersion <= 0 || strings.TrimSpace(work.OwnerID) != ownerID ||
				strings.TrimSpace(work.ComputerID) != computerID ||
				strings.TrimSpace(work.TrajectoryID) != req.TrajectoryID ||
				work.Status != types.WorkItemOpen ||
				strings.TrimSpace(work.AssignedAgentID) != req.AgentID ||
				pendingTerminal[workItemID] {
				return types.LifecycleResult{}, ErrLifecycleInvalidTransition
			}
			conditions = append(conditions, objectgraph.ObjectCondition{
				CanonicalID: workObj.CanonicalID, Exists: true, ExpectedContentHash: workObj.ContentHash,
			})
		}
	}
	agentObj, agentErr := s.lifecycleGetObject(ctx, ogKindAgent, ownerID, computerID, req.AgentID)
	if agentErr != nil {
		return types.LifecycleResult{}, agentErr
	}
	agent, decodeErr := decodeLifecycleObject[types.AgentRecord](agentObj)
	if decodeErr != nil {
		return types.LifecycleResult{}, decodeErr
	}
	if agent.OwnerID != ownerID || agent.ComputerID != computerID || agent.AgentID != req.AgentID ||
		strings.TrimSpace(agent.Profile) != strings.TrimSpace(run.AgentProfile) ||
		strings.TrimSpace(agent.Role) != strings.TrimSpace(run.AgentRole) ||
		(agent.Profile == deskmanifest.DocumentCustodianName() && agent.LifecycleVersion <= 0) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	conditions = append(conditions, objectgraph.ObjectCondition{
		CanonicalID: agentObj.CanonicalID, Exists: true, ExpectedContentHash: agentObj.ContentHash,
	})
	previousActiveRunID := strings.TrimSpace(agent.ActiveRunID)
	previousLifecycleVersion := agent.LifecycleVersion
	metadata := make(map[string]any, len(run.Metadata)+1)
	for key, value := range run.Metadata {
		if key != lifecycleTerminalSettlementKey {
			metadata[key] = value
		}
	}
	run.Metadata = metadata
	// A request carries over only from a terminal run (a re-projection of the
	// same end); a passivated run that is later replaced and ends must not
	// settle over its replacement.
	settlementRequested := getRunErr == nil && storedRun.State.Terminal() && lifecycleTerminalSettlementRequested(storedRun)
	if trajectory.Status == types.TrajectoryLive && lifecycleRunEndsActivation(run.State) && getRunErr == nil &&
		lifecycleRunOwnsActivation(storedRun.State) && previousActiveRunID == run.RunID {
		settlementRequested = true
	}
	if settlementRequested {
		run.Metadata[lifecycleTerminalSettlementKey] = true
	}
	if lifecycleRunOwnsActivation(run.State) && previousActiveRunID != "" && previousActiveRunID != run.RunID {
		previousRunObj, previousRunErr := s.lifecycleGetObject(ctx, ogKindRun, ownerID, computerID, previousActiveRunID)
		if previousRunErr != nil {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		previousRun, previousDecodeErr := decodeLifecycleObject[types.RunRecord](previousRunObj)
		if previousDecodeErr != nil {
			return types.LifecycleResult{}, previousDecodeErr
		}
		if lifecycleRunOwnsActivation(previousRun.State) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
	}
	if lifecycleRunOwnsActivation(run.State) {
		agent.ActiveRunID = run.RunID
	} else if previousActiveRunID == run.RunID {
		agent.ActiveRunID = ""
	}
	// The first valid work-bound Research activation is the cutover from a
	// generic durable agent record to lifecycle identity. Projection does not
	// advance the trajectory reducer, so it adopts the current reducer sequence.
	if deskmanifest.SpawnsResearch(agent.Profile) && agent.LifecycleVersion <= 0 && len(boundWorkItemIDs) > 0 && lifecycleRunOwnsActivation(run.State) {
		agent.LifecycleVersion = 1
		agent.LastReducerSeq = trajectory.ReducerSeq
	}
	agentProjectionChanged := strings.TrimSpace(agent.ActiveRunID) != previousActiveRunID || agent.LifecycleVersion != previousLifecycleVersion

	runMetadata := map[string]any{
		"run_id": run.RunID, "agent_id": run.AgentID, "channel_id": run.ChannelID,
		"requested_by_run_id": run.RequestedByRunID, "trajectory_id": run.TrajectoryID,
		"agent_profile": run.AgentProfile, "agent_role": run.AgentRole, "computer_id": run.ComputerID,
		"state": string(run.State), "created_at": run.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at": run.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if settlementRequested {
		runMetadata[lifecycleTerminalSettlementKey] = true
	}
	runBody, err := json.Marshal(run)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runMetadataJSON, err := objectgraph.NormalizeMetadata(runMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runObj := objectgraph.Object{
		CanonicalID: runCanonicalID, ObjectKind: ogKindRun, OwnerID: ownerID, ComputerID: computerID,
		ContentHash: objectgraph.ContentHash(ogKindRun, runBody, runMetadataJSON), Body: runBody, Metadata: runMetadataJSON,
		CreatedAt: run.CreatedAt.UTC(), UpdatedAt: run.UpdatedAt.UTC(),
	}
	if getRunErr == nil {
		runObj.CreatedAt = existingRunObj.CreatedAt
		if runObj.ContentHash == existingRunObj.ContentHash && !agentProjectionChanged {
			return types.LifecycleResult{Trajectory: trajectory, Replay: true}, nil
		}
	}
	objects := []objectgraph.Object{runObj}
	if agentProjectionChanged {
		agent.UpdatedAt = run.UpdatedAt.UTC()
		agentMeta := lifecycleMetadata("agent_id", agent.AgentID, computerID, req.TrajectoryID, agent.LastReducerSeq)
		agentMeta["channel_id"] = agent.ChannelID
		updatedAgentObj, agentObjectErr := lifecycleObject(
			ogKindAgent, ownerID, computerID, agent.AgentID, agent, agentMeta, agentObj.CreatedAt, agent.UpdatedAt,
		)
		if agentObjectErr != nil {
			return types.LifecycleResult{}, agentObjectErr
		}
		objects = append(objects, updatedAgentObj)
	}
	// Fold the caller's runtime event into the same batch so the activation
	// state change and its choir.event commit atomically.
	if req.Event != nil {
		eventObj, eventErr := buildEventObject(req.Event, run.UpdatedAt.UTC())
		if eventErr != nil {
			return types.LifecycleResult{}, eventErr
		}
		objects = append(objects, eventObj)
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: eventObj.CanonicalID})
	}
	// A pending-mint run owes its agent the initial_dispatch wake; deriving it
	// here commits the obligation atomically with the run instead of relying
	// solely on rt.activate's synchronous send + log (the desk-run dispatch
	// stall: a lost send stranded runs pending with no re-drive authority).
	objects, conditions, err = s.appendActorWakeOutboxes(ctx, objects, conditions)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if err := s.ogStore.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			return types.LifecycleResult{}, ErrConcurrentStateChange
		}
		return types.LifecycleResult{}, err
	}
	// Counter only: after the put committed. The run is runObj; its previous
	// body is the stored one this write was conditional on, or none.
	var previousRunBody []byte
	if getRunErr == nil {
		previousRunBody = existingRunObj.Body
	}
	s.noteRunWrite(runSiteActivation, previousRunBody, runObj.Body)
	s.signalActorWakesIfAny(objects)
	return types.LifecycleResult{Trajectory: trajectory}, nil
}

func (s *Store) AmendLifecycleWork(ctx context.Context, req types.AmendLifecycleWorkRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest, req.TrajectoryID, req.WorkItemID = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest), strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.WorkItemID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeAmendLifecycleWorkDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}

	if req.WorkItemID == "" || req.ExpectedLifecycleVersion <= 0 {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle amend work: work_item_id and expected_lifecycle_version are required")
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	workObj, existing, err := s.lifecycleWorkObject(ctx, ownerID, computerID, req.WorkItemID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.Status != types.TrajectoryLive || existing.TrajectoryID != req.TrajectoryID || existing.LifecycleVersion != req.ExpectedLifecycleVersion || existing.Status != types.WorkItemOpen {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	now := time.Now().UTC()
	work, err := normalizeLifecycleWork(req.WorkItem, ownerID, computerID, req.TrajectoryID, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if work.WorkItemID != req.WorkItemID {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if _, err := s.requireLifecycleAssignedAgent(ctx, ownerID, computerID, work.AssignedAgentID); err != nil {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle amend work: assigned agent: %w", err)
	}
	snapshot, err := s.GetLifecycleSnapshot(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if !lifecycleWorkFingerprintAvailable(snapshot, work.WorkItemID, work.ObjectiveFingerprint) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	nextSeq := trajectory.ReducerSeq + 1
	work.CreatedAt = existing.CreatedAt
	work.LifecycleVersion, work.LastReducerSeq = existing.LifecycleVersion+1, nextSeq
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, WorkItemID: work.WorkItemID, Kind: types.LifecycleWorkAmended,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest, Reason: work.Reason, CreatedAt: now,
	}
	workUpdated, err := lifecycleObject(ogKindWorkItem, ownerID, computerID, work.WorkItemID, work, lifecycleMetadata("work_item_id", work.WorkItemID, computerID, req.TrajectoryID, nextSeq), workObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleAmendWork, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: workObj.CanonicalID, Exists: true, ExpectedContentHash: workObj.ContentHash},
		{CanonicalID: eventObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
	}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, []objectgraph.Object{trajectoryUpdated, workUpdated, eventObj, receiptObj}, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, WorkItem: &work, Events: []types.LifecycleEvent{event},
	})
}

func normalizeLifecycleRefs(refs []string) []string {
	seen := make(map[string]struct{}, len(refs))
	normalized := make([]string, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		normalized = append(normalized, ref)
	}
	sort.Strings(normalized)
	return normalized
}

func (s *Store) RecordLifecycleRefs(ctx context.Context, req types.RecordLifecycleRefsRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest, req.TrajectoryID, req.WorkItemID = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest), strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.WorkItemID)
	req.ArtifactRefs, req.EvidenceRefs = normalizeLifecycleRefs(req.ArtifactRefs), normalizeLifecycleRefs(req.EvidenceRefs)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeRecordLifecycleRefsDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	if len(req.ArtifactRefs) == 0 && len(req.EvidenceRefs) == 0 && len(req.SubjectRefs) == 0 {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle record refs: artifact_refs, evidence_refs, or subject_refs are required")
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.Status != types.TrajectoryLive {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if req.WorkItemID != "" {
		work, workErr := s.GetLifecycleWorkItem(ctx, ownerID, computerID, req.WorkItemID)
		if workErr != nil {
			return types.LifecycleResult{}, workErr
		}
		if work.TrajectoryID != req.TrajectoryID {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
	}
	now := time.Now().UTC()
	if trajectory.SubjectRefs == nil {
		trajectory.SubjectRefs = make(map[string]string)
	}
	for key, value := range req.SubjectRefs {
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "" || value == "" {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle record refs: subject ref keys and values must be non-empty")
		}
		trajectory.SubjectRefs[key] = value
	}
	nextSeq := trajectory.ReducerSeq + 1
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, WorkItemID: req.WorkItemID, Kind: types.LifecycleRefsRecorded,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: req.ArtifactRefs, EvidenceRefs: req.EvidenceRefs, Reason: strings.TrimSpace(req.Reason), CreatedAt: now,
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleRecordRefs, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: eventObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
	}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, []objectgraph.Object{trajectoryUpdated, eventObj, receiptObj}, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, Events: []types.LifecycleEvent{event},
	})
}

func normalizeUpdateWorkDisposition(value types.WorkItemStatus) (types.WorkItemStatus, error) {
	disposition := types.WorkItemStatus(strings.TrimSpace(string(value)))
	switch disposition {
	case "", types.WorkItemOpen, types.WorkItemCompleted, types.WorkItemRefused:
		return disposition, nil
	default:
		return "", fmt.Errorf("lifecycle update work_disposition must be open, completed, or refused")
	}
}

func validateUpdateWorkConsequence(disposition types.WorkItemStatus, workItemID, operation string) error {
	hasWorkItem := strings.TrimSpace(workItemID) != ""
	if disposition == types.WorkItemCompleted || disposition == types.WorkItemRefused {
		if !hasWorkItem {
			return fmt.Errorf("%s: terminal work disposition requires work_item_id", operation)
		}
		return nil
	}
	if hasWorkItem && disposition == "" {
		return fmt.Errorf("%s: work_item_id requires explicit work disposition", operation)
	}
	return nil
}

func runMemoryMessageTexts(raw json.RawMessage) []string {
	var message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &message) != nil || strings.TrimSpace(message.Role) != "user" {
		return nil
	}
	var scalar string
	if json.Unmarshal(message.Content, &scalar) == nil {
		return []string{scalar}
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(message.Content, &blocks) != nil {
		return nil
	}
	out := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			out = append(out, block.Text)
		}
	}
	return out
}

// lifecycleUpdateIDsInAuthenticatedRunMemory derives occurrence authority only
// from durable messages bearing the runtime-owned injection role and an exact
// lifecycle envelope for this run. Run metadata and caller-supplied IDs are not
// evidence that a packet entered provider context.
func lifecycleUpdateIDsInAuthenticatedRunMemory(entries []types.RunMemoryEntry, run types.RunRecord, trajectoryID string) map[string]bool {
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.Kind != types.RunMemoryEntryMessage || entry.Role != types.RunMemoryRoleRuntimeInjection ||
			entry.OwnerID != run.OwnerID || entry.RunID != run.RunID || entry.AgentID != run.AgentID || len(entry.Message) == 0 {
			continue
		}
		for _, text := range runMemoryMessageTexts(entry.Message) {
			start := strings.Index(text, "{")
			if start < 0 {
				continue
			}
			var envelope struct {
				Schema        string `json:"schema"`
				PacketType    string `json:"packet_type"`
				OwnerID       string `json:"owner_id"`
				ComputerID    string `json:"computer_id"`
				TrajectoryID  string `json:"trajectory_id"`
				TargetAgentID string `json:"target_agent_id"`
				TargetRunID   string `json:"target_run_id"`
				Updates       []struct {
					UpdateID string `json:"update_id"`
				} `json:"updates"`
			}
			if json.Unmarshal([]byte(text[start:]), &envelope) != nil || envelope.Schema != "choir.lifecycle_injection.v1" ||
				envelope.PacketType != "coagent_update" || strings.TrimSpace(envelope.OwnerID) != run.OwnerID ||
				strings.TrimSpace(envelope.ComputerID) != run.ComputerID || strings.TrimSpace(envelope.TrajectoryID) != trajectoryID ||
				strings.TrimSpace(envelope.TargetAgentID) != run.AgentID || strings.TrimSpace(envelope.TargetRunID) != run.RunID {
				continue
			}
			for _, update := range envelope.Updates {
				if id := strings.TrimSpace(update.UpdateID); id != "" {
					seen[id] = true
				}
			}
		}
	}
	return seen
}

func (s *Store) QueueLifecycleUpdate(ctx context.Context, req types.QueueLifecycleUpdateRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.UpdateID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.UpdateID)
	req.TargetAgentID, req.ProducerAgentID = strings.TrimSpace(req.TargetAgentID), strings.TrimSpace(req.ProducerAgentID)
	req.ProducerUpdateID, req.PayloadDigest = strings.TrimSpace(req.ProducerUpdateID), strings.TrimSpace(req.PayloadDigest)
	req.SourceRunID, req.ChannelID, req.Role = strings.TrimSpace(req.SourceRunID), strings.TrimSpace(req.ChannelID), strings.TrimSpace(req.Role)
	req.ControlBindingID, req.TargetWorkItemID = strings.TrimSpace(req.ControlBindingID), strings.TrimSpace(req.TargetWorkItemID)
	for i := range req.ConsumedDeliveryUpdateIDs {
		req.ConsumedDeliveryUpdateIDs[i] = strings.TrimSpace(req.ConsumedDeliveryUpdateIDs[i])
	}
	req.WorkItemID = strings.TrimSpace(req.WorkItemID)
	req.WorkDisposition, err = normalizeUpdateWorkDisposition(req.WorkDisposition)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if err := validateUpdateWorkConsequence(req.WorkDisposition, req.WorkItemID, "lifecycle queue update"); err != nil {
		return types.LifecycleResult{}, err
	}
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.UpdateID == "" || req.TargetAgentID == "" || req.ProducerAgentID == "" || req.ProducerUpdateID == "" || req.PayloadDigest == "" || strings.TrimSpace(req.SourceRunID) == "" || req.WorkItemID == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle queue update: update_id, target_agent_id, producer_agent_id, producer_update_id, source_run_id, work_item_id, and payload_digest are required")
	}
	payloadDigest, digestErr := ComputeLifecycleUpdatePayloadDigest(req.Packet, req.Content)
	if digestErr != nil {
		return types.LifecycleResult{}, digestErr
	}
	if payloadDigest != req.PayloadDigest {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle queue update: payload digest mismatch: %w", ErrLifecycleCommandConflict)
	}
	computedCommandDigest, commandDigestErr := ComputeQueueLifecycleUpdateDigest(req)
	if req.ControlBindingID != "" || req.TargetWorkItemID != "" {
		computedCommandDigest, commandDigestErr = ComputeQueuePersistentManagementReportDigest(req)
	}
	if err := requireLifecycleDigest(req.CommandDigest, computedCommandDigest, commandDigestErr); err != nil {
		return types.LifecycleResult{}, err
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	// Terminal trajectories accept only authenticated historical evidence. The
	// late branch below writes an update/event/receipt without mutating the
	// trajectory, actor, run, or work projections.
	lateEvidenceOnly := trajectory.Status != types.TrajectoryLive
	documentID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
	if documentID == "" || strings.TrimSpace(req.ChannelID) != documentID ||
		(req.TargetAgentID != deskmanifest.DocumentInbox(documentID) && req.TargetAgentID != deskmanifest.PerformerInbox(documentID)) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	documentObj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, documentID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	document, err := decodeLifecycleObject[types.Document](documentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if document.DocID != documentID || document.OwnerID != ownerID || document.ComputerID != computerID {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if document.TrajectoryID != req.TrajectoryID {
		// A continued document points at its next trajectory (F1). Late
		// evidence for an earlier episode of the same document is still
		// recorded on that episode, so the late branch admits a trajectory
		// in the pointer's lineage; a live update never does.
		if !lateEvidenceOnly {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		lineage, lineageErr := s.LifecycleTrajectoryLineage(ctx, ownerID, computerID, document.TrajectoryID, 0)
		if lineageErr != nil {
			return types.LifecycleResult{}, lineageErr
		}
		if !slices.Contains(lineage, req.TrajectoryID) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
	}
	agentObj, err := s.lifecycleGetObject(ctx, ogKindAgent, ownerID, computerID, req.TargetAgentID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	agent, err := decodeLifecycleObject[types.AgentRecord](agentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if agent.AgentID != req.TargetAgentID || agent.OwnerID != ownerID || agent.ComputerID != computerID ||
		agent.LifecycleVersion <= 0 || agent.Profile != agent.Role || strings.TrimSpace(agent.ChannelID) != documentID ||
		(agent.Profile != deskmanifest.DocumentCustodianName() && !deskmanifest.IsAssignmentPerformer(agent.Profile)) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	var producerRunObj objectgraph.Object
	var producerRun types.RunRecord
	var producerAuthorityConditions []objectgraph.ObjectCondition
	type deliveredPacketConsumption struct {
		object objectgraph.Object
		update types.CoagentSourcePacket
		key    string
	}
	var deliveredPacketConsumptions []deliveredPacketConsumption
	persistentManagementProducer := req.ProducerAgentID == deskmanifest.AdmitterInbox(ownerID)
	if persistentManagementProducer {
		if req.ControlBindingID == "" || req.TargetWorkItemID == "" || !deskmanifest.AdmitsAssignments(req.Role) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		producerRunObj, err = s.getRunObjectByOwnerOG(ctx, ownerID, req.SourceRunID)
		if err == nil {
			producerRun, err = decodeLifecycleObject[types.RunRecord](producerRunObj)
		}
		if err != nil {
			return types.LifecycleResult{}, err
		}
		producerRunStateAllowed := persistentManagementRunStateAllowed(producerRun.State)
		if lateEvidenceOnly {
			producerRunStateAllowed = persistentManagementHistoricalReportRunStateAllowed(producerRun.State)
		}
		// Backlog-minted drain carriers (request_source=update_coagent) bind
		// packets across trajectories — they carry no single
		// assignment_trajectory_id and their run TrajectoryID is the run's own
		// ID (mint-defaulted). The run-to-packet authority is already proven
		// by control.DeliveredToRunID == req.SourceRunID below; the
		// single-trajectory mint fields are a contract only lifecycle-control
		// carriers can satisfy. Relax them for drain carriers.
		drainCarrier := metadataExactString(producerRun.Metadata, "request_source") == "update_coagent"
		runBound := producerRun.TrajectoryID == "" &&
			metadataExactString(producerRun.Metadata, "assignment_trajectory_id") == req.TrajectoryID &&
			persistentManagementControlBinding(producerRun.Metadata, req.TrajectoryID, req.WorkItemID, req.ControlBindingID)
		if producerRunObj.ComputerID != "" || producerRun.RunID != req.SourceRunID || producerRun.OwnerID != ownerID ||
			producerRun.ComputerID != computerID || producerRun.AgentID != req.ProducerAgentID ||
			!deskmanifest.AdmitsAssignments(producerRun.AgentProfile) || !deskmanifest.AdmitsAssignments(producerRun.AgentRole) || !producerRunStateAllowed ||
			producerRun.ChannelID != req.ChannelID ||
			(!drainCarrier && !runBound) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		controlKey := req.TrajectoryID + "\x00" + req.ProducerAgentID + "\x00" + req.TargetAgentID + "\x00" + req.ControlBindingID
		controlObj, control, controlErr := s.textureTurnUpdateObject(ctx, ownerID, computerID, controlKey)
		if controlErr != nil {
			return types.LifecycleResult{}, controlErr
		}
		if control.UpdateID != req.ControlBindingID || control.ProducerUpdateID != req.ControlBindingID ||
			control.Direction != types.LifecyclePacketDirectionControl || control.AgentID != req.TargetAgentID ||
			control.TargetAgentID != req.ProducerAgentID || control.TargetWorkItemID != req.WorkItemID ||
			control.TrajectoryID != req.TrajectoryID || control.DeliveredToRunID != req.SourceRunID || control.DeliveredAt == nil ||
			(!lateEvidenceOnly && control.Disposition != types.UpdatePending) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		targetRunObj, targetRun, targetErr := s.textureTurnRunObject(ctx, ownerID, computerID, control.SourceRunID)
		if targetErr != nil {
			return types.LifecycleResult{}, targetErr
		}
		targetWorkObj, targetWork, targetErr := s.lifecycleWorkObject(ctx, ownerID, computerID, req.TargetWorkItemID)
		if targetErr != nil {
			return types.LifecycleResult{}, targetErr
		}
		targetAuthorityStateAllowed := targetWork.Status == types.WorkItemOpen && targetRun.State.Valid()
		if lateEvidenceOnly {
			targetAuthorityStateAllowed = workItemTerminal(targetWork.Status) &&
				(targetRun.State.Terminal() || targetRun.State == types.RunPassivated)
		}
		if targetRun.RunID != control.SourceRunID || targetRun.AgentID != req.TargetAgentID || targetRun.TrajectoryID != req.TrajectoryID ||
			targetRun.AgentProfile != deskmanifest.DocumentCustodianName() || targetRun.AgentRole != deskmanifest.DocumentCustodianName() || !targetAuthorityStateAllowed ||
			!lifecycleRunBindsWork(targetRun, req.TargetWorkItemID) ||
			targetWork.TrajectoryID != req.TrajectoryID || targetWork.AssignedAgentID != req.TargetAgentID || targetWork.AuthorityProfile != deskmanifest.DocumentCustodianName() {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		producerAuthorityConditions = append(producerAuthorityConditions,
			engineeringObjectCondition(controlObj), engineeringObjectCondition(targetRunObj), engineeringObjectCondition(targetWorkObj))

		if !lateEvidenceOnly {
			// The complete consumable set is the canonical exact-run delivery order
			// intersected with authenticated durable runtime-injection memory. A packet
			// bound while the provider is in flight is deliberately left pending until
			// a later turn appends it; a caller cannot omit an already appended packet.
			var delivered []types.CoagentSourcePacket
			var after int64
			for {
				page, pageErr := s.ListLifecycleControlsDeliveredToRunPage(ctx, ownerID, computerID, req.TrajectoryID, req.ProducerAgentID, req.SourceRunID, after, 100)
				if pageErr != nil {
					return types.LifecycleResult{}, pageErr
				}
				delivered = append(delivered, page.Packets...)
				if !page.HasMore {
					break
				}
				if page.NextCursor <= after {
					return types.LifecycleResult{}, ErrConcurrentStateChange
				}
				after = page.NextCursor
			}
			// Dependency hold: this lifecycle transition is an atomic store
			// transaction validating the source run's memory tail and authenticated
			// delivery set. Moving it to the archive would put a host lookup inside a
			// canonical write lock without a transactional head/tail precondition, so
			// it stays on the complete hot store and is an explicit audited reader
			// hold (run_memory.lifecycle_source).
			memoryEntries, memoryErr := s.ListRunMemoryEntries(ctx, ownerID, req.SourceRunID)
			if memoryErr != nil {
				return types.LifecycleResult{}, memoryErr
			}
			memorySeen := lifecycleUpdateIDsInAuthenticatedRunMemory(memoryEntries, producerRun, req.TrajectoryID)
			expectedConsumed := make([]types.CoagentSourcePacket, 0, len(delivered))
			unseenPending := false
			for _, packet := range delivered {
				if memorySeen[strings.TrimSpace(packet.UpdateID)] {
					expectedConsumed = append(expectedConsumed, packet)
				} else if packet.Disposition == types.UpdatePending {
					unseenPending = true
				}
			}
			// The selected direction itself must have entered this exact run's
			// durable provider context. This closes the empty-proof/direct-Store path.
			if !memorySeen[req.ControlBindingID] || len(expectedConsumed) == 0 {
				return types.LifecycleResult{}, ErrLifecycleInvalidTransition
			}
			// Do not terminalize a Management obligation while an arrival-during-provider
			// packet remains unseen: it must stay executable by a later same-run turn.
			if unseenPending && req.WorkDisposition != types.WorkItemOpen {
				return types.LifecycleResult{}, ErrConcurrentStateChange
			}
			if len(expectedConsumed) != len(req.ConsumedDeliveryUpdateIDs) {
				return types.LifecycleResult{}, ErrConcurrentStateChange
			}
			for i, packet := range expectedConsumed {
				if req.ConsumedDeliveryUpdateIDs[i] == "" || req.ConsumedDeliveryUpdateIDs[i] != packet.UpdateID {
					return types.LifecycleResult{}, ErrConcurrentStateChange
				}
				if packet.Disposition != types.UpdatePending {
					continue
				}
				key := packet.TrajectoryID + "\x00" + packet.TargetAgentID + "\x00" + packet.AgentID + "\x00" + packet.ProducerUpdateID
				packetObj, storedPacket, packetErr := s.textureTurnUpdateObject(ctx, ownerID, computerID, key)
				if packetErr != nil {
					return types.LifecycleResult{}, packetErr
				}
				if storedPacket.UpdateID != packet.UpdateID || storedPacket.DeliveredToRunID != req.SourceRunID || storedPacket.Disposition != types.UpdatePending {
					return types.LifecycleResult{}, ErrConcurrentStateChange
				}
				deliveredPacketConsumptions = append(deliveredPacketConsumptions, deliveredPacketConsumption{object: packetObj, update: storedPacket, key: key})
			}
		}

	} else {
		if req.ControlBindingID != "" || req.TargetWorkItemID != "" {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		producerRunObj, err = s.lifecycleGetObject(ctx, ogKindRun, ownerID, computerID, req.SourceRunID)
		if err == nil {
			producerRun, err = decodeLifecycleObject[types.RunRecord](producerRunObj)
		}
		if err != nil {
			return types.LifecycleResult{}, err
		}
		boundWorkItemIDs, bindingErr := lifecycleActivationWorkItemIDs(producerRun.Metadata)
		if bindingErr != nil || producerRun.RunID != req.SourceRunID || producerRun.OwnerID != ownerID ||
			producerRun.ComputerID != computerID || producerRun.TrajectoryID != req.TrajectoryID || producerRun.AgentID != req.ProducerAgentID ||
			strings.TrimSpace(producerRun.AgentProfile) == "" || strings.TrimSpace(producerRun.AgentRole) == "" || !producerRun.State.Valid() ||
			strings.TrimSpace(producerRun.AgentProfile) != strings.TrimSpace(producerRun.AgentRole) ||
			strings.TrimSpace(producerRun.AgentRole) != req.Role || strings.TrimSpace(producerRun.ChannelID) != req.ChannelID ||
			!containsLifecycleIdentity(boundWorkItemIDs, req.WorkItemID) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
	}
	workObj, work, err := s.lifecycleWorkObject(ctx, ownerID, computerID, req.WorkItemID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if work.TrajectoryID != req.TrajectoryID || strings.TrimSpace(work.AssignedAgentID) != req.ProducerAgentID ||
		strings.TrimSpace(work.AuthorityProfile) != strings.TrimSpace(producerRun.AgentProfile) ||
		(lateEvidenceOnly && persistentManagementProducer && !workItemTerminal(work.Status)) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	updateKey := req.TrajectoryID + "\x00" + req.TargetAgentID + "\x00" + req.ProducerAgentID + "\x00" + req.ProducerUpdateID
	updateCanonicalID, err := lifecycleCanonicalID(ogKindWorkerUpdate, ownerID, computerID, updateKey)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if existingObj, getErr := s.lifecycleGraph().GetObject(ctx, updateCanonicalID); getErr == nil {
		stored, decodeErr := decodeLifecycleObject[types.CoagentSourcePacket](existingObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		if stored.Direction != types.LifecyclePacketDirectionProducerReport || stored.UpdateID != req.UpdateID ||
			stored.OwnerID != ownerID || stored.ComputerID != computerID || stored.TrajectoryID != req.TrajectoryID ||
			stored.TargetAgentID != req.TargetAgentID || stored.AgentID != req.ProducerAgentID || stored.ProducerUpdateID != req.ProducerUpdateID ||
			strings.TrimSpace(stored.SourceRunID) != req.SourceRunID || strings.TrimSpace(stored.ChannelID) != req.ChannelID || strings.TrimSpace(stored.Role) != req.Role ||
			stored.PayloadDigest != req.PayloadDigest || strings.TrimSpace(stored.ProducerWorkItemID) != req.WorkItemID ||
			strings.TrimSpace(stored.WorkItemID) != req.WorkItemID || strings.TrimSpace(stored.ControlBindingID) != req.ControlBindingID ||
			strings.TrimSpace(stored.TargetWorkItemID) != req.TargetWorkItemID || stored.WorkDisposition != req.WorkDisposition {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
		return types.LifecycleResult{Trajectory: trajectory, Agent: &agent, Update: &stored, Replay: true}, nil
	} else if !errors.Is(getErr, objectgraph.ErrNotFound) {
		return types.LifecycleResult{}, getErr
	}
	now := time.Now().UTC()
	if lateEvidenceOnly {
		nextSeq, sequenceUpdated, sequenceCondition, sequenceErr := s.nextPostTerminalSequence(ctx, ownerID, computerID, trajectory, now)
		if sequenceErr != nil {
			return types.LifecycleResult{}, sequenceErr
		}
		update := types.CoagentSourcePacket{
			UpdateID: req.UpdateID, ProducerUpdateID: req.ProducerUpdateID,
			OwnerID: ownerID, ComputerID: computerID, AgentID: req.ProducerAgentID,
			TargetAgentID: req.TargetAgentID, TrajectoryID: req.TrajectoryID,
			ChannelID: req.ChannelID, Role: req.Role, SourceRunID: req.SourceRunID,
			Direction:          types.LifecyclePacketDirectionProducerReport,
			ControlBindingID:   req.ControlBindingID,
			ProducerWorkItemID: req.WorkItemID,
			TargetWorkItemID:   req.TargetWorkItemID,
			WorkItemID:         req.WorkItemID, WorkDisposition: req.WorkDisposition,
			MessageSeq: nextSeq, PayloadDigest: req.PayloadDigest,
			Disposition: types.UpdateLate, DispositionRef: lifecycleTerminalTrajectoryRef(req.TrajectoryID),
			DispositionReason: "trajectory is terminal", LifecycleVersion: 1, ReducerSeq: nextSeq,
			Packet: req.Packet, Content: req.Content, CreatedAt: now,
		}
		event := types.LifecycleEvent{
			EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
			TrajectoryID: req.TrajectoryID, UpdateID: req.UpdateID, Kind: types.LifecycleUpdateLate,
			ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
			CommandID: req.CommandID, CommandDigest: req.CommandDigest,
			Reason: update.DispositionReason, CreatedAt: now,
		}
		updateMeta := lifecycleMetadata("update_id", req.UpdateID, computerID, req.TrajectoryID, nextSeq)
		updateMeta["producer_update_id"], updateMeta["target_agent_id"] = req.ProducerUpdateID, req.TargetAgentID
		updateObj, buildErr := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, updateKey, update, updateMeta, now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		eventObj, buildErr := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		receipt, receiptObj, buildErr := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleQueueUpdate, nextSeq, []objectgraph.Object{eventObj})
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		conditions := []objectgraph.ObjectCondition{
			sequenceCondition,
			{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
			{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
			{CanonicalID: agentObj.CanonicalID, Exists: true, ExpectedContentHash: agentObj.ContentHash},
			{CanonicalID: producerRunObj.CanonicalID, Exists: true, ExpectedContentHash: producerRunObj.ContentHash},
			{CanonicalID: workObj.CanonicalID, Exists: true, ExpectedContentHash: workObj.ContentHash},
			{CanonicalID: updateObj.CanonicalID}, {CanonicalID: eventObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
		}
		conditions = append(conditions, producerAuthorityConditions...)
		return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, []objectgraph.Object{sequenceUpdated, updateObj, eventObj, receiptObj}, types.LifecycleResult{
			Receipt: receipt, Trajectory: trajectory, Agent: &agent, Update: &update, Events: []types.LifecycleEvent{event},
		})
	}
	if work.Status != types.WorkItemOpen {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	nextSeq := trajectory.ReducerSeq
	events := make([]types.LifecycleEvent, 0, len(deliveredPacketConsumptions)+1)
	eventObjs := make([]objectgraph.Object, 0, len(deliveredPacketConsumptions)+1)
	consumedObjects := make([]objectgraph.Object, 0, len(deliveredPacketConsumptions))
	consumedConditions := make([]objectgraph.ObjectCondition, 0, len(deliveredPacketConsumptions))
	for i := range deliveredPacketConsumptions {
		consumed := &deliveredPacketConsumptions[i]
		nextSeq++
		consumed.update.Disposition = types.UpdateIncorporated
		consumed.update.DispositionRef = req.UpdateID
		consumed.update.DispositionReason = "authenticated durable run-memory delivery incorporated by Management report"
		consumed.update.LifecycleVersion++
		consumed.update.ReducerSeq = nextSeq
		updatedMeta := lifecycleMetadata("update_id", consumed.update.UpdateID, computerID, req.TrajectoryID, nextSeq)
		updatedMeta["producer_update_id"], updatedMeta["target_agent_id"] = consumed.update.ProducerUpdateID, consumed.update.TargetAgentID
		updatedObj, buildErr := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, consumed.key, consumed.update, updatedMeta, consumed.object.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		consumedConditions = append(consumedConditions, engineeringObjectCondition(consumed.object))
		consumedObjects = append(consumedObjects, updatedObj)
		event := types.LifecycleEvent{
			EventID: req.CommandID + ":" + fmt.Sprintf("%d", len(events)+1), OwnerID: ownerID, ComputerID: computerID,
			TrajectoryID: req.TrajectoryID, WorkItemID: consumed.update.TargetWorkItemID, UpdateID: consumed.update.UpdateID,
			Kind: types.LifecycleUpdateApplied, ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
			CommandID: req.CommandID, CommandDigest: req.CommandDigest, Reason: consumed.update.DispositionReason, CreatedAt: now,
		}
		eventObj, buildErr := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		events, eventObjs = append(events, event), append(eventObjs, eventObj)
	}
	nextSeq++
	update := types.CoagentSourcePacket{
		UpdateID: req.UpdateID, ProducerUpdateID: req.ProducerUpdateID,
		OwnerID: ownerID, ComputerID: computerID, AgentID: req.ProducerAgentID,
		TargetAgentID: req.TargetAgentID, TrajectoryID: req.TrajectoryID,
		ChannelID: req.ChannelID, Role: req.Role, SourceRunID: req.SourceRunID,
		Direction:          types.LifecyclePacketDirectionProducerReport,
		ControlBindingID:   req.ControlBindingID,
		ProducerWorkItemID: req.WorkItemID,
		TargetWorkItemID:   req.TargetWorkItemID,
		WorkItemID:         req.WorkItemID, WorkDisposition: req.WorkDisposition,
		PayloadDigest: req.PayloadDigest, Disposition: types.UpdatePending,
		MessageSeq:       nextSeq,
		LifecycleVersion: 1, ReducerSeq: nextSeq, Packet: req.Packet,
		Content: req.Content, CreatedAt: now,
	}
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	agent.LastReducerSeq, agent.LifecycleVersion, agent.UpdatedAt = nextSeq, agent.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":" + fmt.Sprintf("%d", len(events)+1), OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, UpdateID: req.UpdateID, Kind: types.LifecycleUpdateQueued,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest, CreatedAt: now,
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	agentUpdated, err := lifecycleObject(ogKindAgent, ownerID, computerID, agent.AgentID, agent, lifecycleMetadata("agent_id", agent.AgentID, computerID, req.TrajectoryID, nextSeq), agentObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	updateMeta := lifecycleMetadata("update_id", req.UpdateID, computerID, req.TrajectoryID, nextSeq)
	updateMeta["producer_update_id"] = req.ProducerUpdateID
	updateMeta["target_agent_id"] = req.TargetAgentID
	updateObj, err := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, updateKey, update, updateMeta, now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	events, eventObjs = append(events, event), append(eventObjs, eventObj)
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleQueueUpdate, nextSeq, eventObjs)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
		{CanonicalID: agentObj.CanonicalID, Exists: true, ExpectedContentHash: agentObj.ContentHash},
		{CanonicalID: producerRunObj.CanonicalID, Exists: true, ExpectedContentHash: producerRunObj.ContentHash},
		{CanonicalID: workObj.CanonicalID, Exists: true, ExpectedContentHash: workObj.ContentHash},
		{CanonicalID: updateObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
	}
	seenConditions := make(map[string]bool, len(conditions)+len(producerAuthorityConditions)+len(consumedConditions)+len(eventObjs))
	for _, condition := range conditions {
		seenConditions[condition.CanonicalID] = true
	}
	appendCondition := func(condition objectgraph.ObjectCondition) {
		if !seenConditions[condition.CanonicalID] {
			conditions = append(conditions, condition)
			seenConditions[condition.CanonicalID] = true
		}
	}
	for _, condition := range producerAuthorityConditions {
		appendCondition(condition)
	}
	for _, condition := range consumedConditions {
		appendCondition(condition)
	}
	for _, eventObject := range eventObjs {
		appendCondition(objectgraph.ObjectCondition{CanonicalID: eventObject.CanonicalID})
	}
	objects := []objectgraph.Object{trajectoryUpdated, agentUpdated, updateObj}
	objects = append(objects, consumedObjects...)
	objects = append(objects, eventObjs...)
	objects = append(objects, receiptObj)
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, Agent: &agent, Update: &update, Events: events})

}

func unscopedGraphObject(kind objectgraph.ObjectKind, ownerID, identityKey string, body any, metadata map[string]any, now time.Time) (objectgraph.Object, error) {
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return objectgraph.Object{}, err
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return objectgraph.Object{}, err
	}
	metadataJSON, err = objectgraph.NormalizeMetadata(metadataJSON)
	if err != nil {
		return objectgraph.Object{}, err
	}
	canonicalID, err := objectgraph.BuildCanonicalID(kind, ownerID, objectgraph.StableSuffixFromKey(identityKey))
	if err != nil {
		return objectgraph.Object{}, err
	}
	return objectgraph.Object{
		CanonicalID: canonicalID, ObjectKind: kind, OwnerID: ownerID,
		ContentHash: objectgraph.ContentHash(kind, bodyJSON, metadataJSON),
		Body:        bodyJSON, Metadata: metadataJSON, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func lifecycleSourceGraphCanonicalID(kind objectgraph.ObjectKind, ownerID, computerID, identityKey string) (string, error) {
	return objectgraph.BuildCanonicalID(kind, ownerID, objectgraph.StableSuffixFromKey(lifecycleScopedKey(computerID, identityKey)))
}

func lifecycleSourceGraphObject(kind objectgraph.ObjectKind, ownerID, computerID, identityKey string, body any, metadata map[string]any, now time.Time) (objectgraph.Object, error) {
	metadata["computer_id"] = computerID
	obj, err := unscopedGraphObject(kind, ownerID, lifecycleScopedKey(computerID, identityKey), body, metadata, now)
	if err != nil {
		return objectgraph.Object{}, err
	}
	obj.ComputerID = computerID
	return obj, nil
}

func validateLifecycleSourceEntityIdentity(rec TextureSourceEntityGraphRecord) error {
	var metadata struct {
		SourceKind string `json:"source_kind"`
		Target     struct {
			Identity string `json:"identity"`
		} `json:"target"`
	}
	if err := json.Unmarshal(rec.Metadata, &metadata); err != nil {
		return fmt.Errorf("lifecycle source entity identity metadata: %w", err)
	}
	ownerScope := rec.OwnerID + "\x00" + rec.ComputerID
	expected, err := BuildTextureSourceEntityCanonicalID(rec.OwnerID, ownerScope, metadata.SourceKind, metadata.Target.Identity)
	if err != nil {
		return fmt.Errorf("lifecycle source entity identity: %w", err)
	}
	if rec.CanonicalID != expected {
		return fmt.Errorf("lifecycle source entity canonical_id %q does not match computer-scoped identity %q", rec.CanonicalID, expected)
	}
	return nil
}

func validateLifecycleSourceRefIdentity(rec TextureSourceRefGraphRecord) error {
	var metadata struct {
		IdentityKey string `json:"identity_key"`
	}
	if err := json.Unmarshal(rec.Metadata, &metadata); err != nil {
		return fmt.Errorf("lifecycle source ref identity metadata: %w", err)
	}
	expected, err := BuildTextureSourceRefCanonicalIDByScope(rec.OwnerID, rec.ComputerID, rec.TextureRevisionID, metadata.IdentityKey)
	if err != nil {
		return fmt.Errorf("lifecycle source ref identity: %w", err)
	}
	if rec.CanonicalID != expected {
		return fmt.Errorf("lifecycle source ref canonical_id %q does not match computer-scoped identity %q", rec.CanonicalID, expected)
	}
	return nil
}

func (s *Store) lifecycleSourceGraphBatch(ctx context.Context, rev types.Revision, graph TextureSourceGraphWriteSet, now time.Time) ([]objectgraph.Object, []objectgraph.ObjectCondition, error) {
	objects := make([]objectgraph.Object, 0, len(graph.SourceEntities)+len(graph.SourceRefs))
	conditions := make([]objectgraph.ObjectCondition, 0, len(graph.SourceEntities)+len(graph.SourceRefs)*2)
	entityIDs := make(map[string]objectgraph.Object, len(graph.SourceEntities))
	for _, input := range graph.SourceEntities {
		rec, err := normalizeTextureSourceEntityGraphRecord(input, rev.OwnerID, rev.ComputerID, now)
		if err != nil {
			return nil, nil, err
		}
		if rec.ComputerID != "" {
			if err := validateLifecycleSourceEntityIdentity(rec); err != nil {
				return nil, nil, err
			}
		}
		identityKey := rec.CanonicalID + "\x00" + rec.VersionID
		obj, err := lifecycleSourceGraphObject(TextureSourceEntityObjectKind, rec.OwnerID, rec.ComputerID, identityKey, rec, map[string]any{
			"canonical_id": rec.CanonicalID, "version_id": rec.VersionID,
			"entity_version_key": entityVersionKey(rec.CanonicalID, rec.VersionID),
			"created_at":         rec.CreatedAt.UTC().Format(time.RFC3339Nano),
		}, now)
		if err != nil {
			return nil, nil, err
		}
		if existing, getErr := s.lifecycleGraph().GetObject(ctx, obj.CanonicalID); getErr == nil {
			if existing.ContentHash != obj.ContentHash {
				return nil, nil, fmt.Errorf("lifecycle source entity conflict for %s/%s", rec.CanonicalID, rec.VersionID)
			}
			conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: existing.CanonicalID, Exists: true, ExpectedContentHash: existing.ContentHash})
			entityIDs[entityVersionKey(rec.CanonicalID, rec.VersionID)] = existing
		} else if errors.Is(getErr, objectgraph.ErrNotFound) {
			conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID})
			objects = append(objects, obj)
			entityIDs[entityVersionKey(rec.CanonicalID, rec.VersionID)] = obj
		} else {
			return nil, nil, getErr
		}
	}
	for _, input := range graph.SourceRefs {
		rec, err := normalizeTextureSourceRefGraphRecord(input, rev, now)
		if err != nil {
			return nil, nil, err
		}
		if rec.ComputerID != "" {
			if err := validateLifecycleSourceRefIdentity(rec); err != nil {
				return nil, nil, err
			}
		}
		entityKey := entityVersionKey(rec.SourceEntityCanonicalID, rec.SourceEntityVersionID)
		if _, ok := entityIDs[entityKey]; !ok {
			entityCanonicalID, buildErr := lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, rec.OwnerID, rec.ComputerID, rec.SourceEntityCanonicalID+"\x00"+rec.SourceEntityVersionID)
			if buildErr != nil {
				return nil, nil, buildErr
			}
			entityObj, getErr := s.lifecycleGraph().GetObject(ctx, entityCanonicalID)
			if getErr != nil {
				return nil, nil, fmt.Errorf("texture source ref: missing source entity version %s/%s", rec.SourceEntityCanonicalID, rec.SourceEntityVersionID)
			}
			conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: entityObj.CanonicalID, Exists: true, ExpectedContentHash: entityObj.ContentHash})
		}
		identityKey := rec.CanonicalID + "\x00" + rec.VersionID
		obj, err := lifecycleSourceGraphObject(TextureSourceRefObjectKind, rec.OwnerID, rec.ComputerID, identityKey, rec, map[string]any{
			"canonical_id": rec.CanonicalID, "version_id": rec.VersionID, "ref_version_key": identityKey,
			"doc_id": rec.DocID, "texture_revision_id": rec.TextureRevisionID,
			"created_at": rec.CreatedAt.UTC().Format(time.RFC3339Nano),
		}, now)
		if err != nil {
			return nil, nil, err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID})
		objects = append(objects, obj)
	}
	return objects, conditions, nil
}

// ApplyLifecycleUpdate incorporates one producer-scoped update exactly once.
// CommitLifecycleArtifactHead advances a live lifecycle artifact head under
// trajectory/document/head CAS and emits the durable reducer event atomically.
func (s *Store) CommitLifecycleArtifactHead(ctx context.Context, req types.CommitLifecycleArtifactHeadRequest) (types.LifecycleResult, error) {
	return s.CommitLifecycleArtifactHeadWithSourceGraph(ctx, req, TextureSourceGraphWriteSet{})
}

// CommitLifecycleArtifactHeadWithSourceGraph is the canonical object-graph
// command for an owner editor revision: revision/source graph, head CAS,
// correction obligation, events, and receipt fate-share one conditional batch.
func (s *Store) CommitLifecycleArtifactHeadWithSourceGraph(ctx context.Context, req types.CommitLifecycleArtifactHeadRequest, sourceGraph TextureSourceGraphWriteSet) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.ExpectedHeadRevisionID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.ExpectedHeadRevisionID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.ExpectedLifecycleVersion <= 0 || req.ExpectedHeadRevisionID == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle commit head: expected lifecycle version and head are required")
	}
	var computedDigest string
	var digestErr error
	if len(sourceGraph.SourceEntities) == 0 && len(sourceGraph.SourceRefs) == 0 {
		computedDigest, digestErr = ComputeCommitLifecycleArtifactHeadDigest(req)
		if digestErr == nil && strings.TrimSpace(req.CommandDigest) != computedDigest {
			// The explicit WithSourceGraph entry point has its own joined digest
			// domain, while the legacy wrapper must replay historical receipts.
			computedDigest, digestErr = ComputeCommitLifecycleArtifactHeadWithSourceGraphDigest(req, sourceGraph)
		}
	} else {
		computedDigest, digestErr = ComputeCommitLifecycleArtifactHeadWithSourceGraphDigest(req, sourceGraph)
	}
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.LifecycleVersion != req.ExpectedLifecycleVersion {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	if (trajectory.Status == types.TrajectoryLive) == req.Unbound {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
	if docID == "" {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	documentObj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	document, err := decodeLifecycleObject[types.Document](documentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if document.ArchivedAt != nil || document.TrajectoryID != req.TrajectoryID || document.CurrentRevisionID != req.ExpectedHeadRevisionID {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	headObj, err := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, req.ExpectedHeadRevisionID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	head, err := decodeLifecycleObject[types.Revision](headObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	now := time.Now().UTC()
	revision := req.Revision
	revision.OwnerID, revision.ComputerID = ownerID, computerID
	if req.Unbound {
		revision.TrajectoryID = ""
	} else {
		revision.TrajectoryID = req.TrajectoryID
	}
	revision.DocID, revision.ParentRevisionID = docID, req.ExpectedHeadRevisionID
	revision.CreatedAt = now
	revision, _, _, err = prepareTextureRevisionForContext(ctx, revision)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	document, revision, err = commitTextureHeadAuthority(document, &head, revision, now)
	if errors.Is(err, ErrStaleDocumentHead) {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if req.Unbound {
		return s.commitUnboundTextureArtifactHead(ctx, req, trajectoryObj, trajectory, documentObj, document, headObj, revision, sourceGraph, now)
	}
	seq := trajectory.ReducerSeq + 1
	revisionSeq := seq
	revisionMeta := lifecycleMetadata("revision_id", revision.RevisionID, computerID, req.TrajectoryID, revisionSeq)
	revisionMeta["doc_id"], revisionMeta["revision_hash"] = docID, revision.RevisionHash
	revisionObj, err := lifecycleObject(ogKindTexRev, ownerID, computerID, revision.RevisionID, revision, revisionMeta, now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	documentMeta := lifecycleMetadata("doc_id", docID, computerID, req.TrajectoryID, revisionSeq)
	documentMeta["current_revision_id"] = revision.RevisionID
	documentUpdated, err := lifecycleObject(ogKindTexDoc, ownerID, computerID, docID, document, documentMeta, documentObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	objects := []objectgraph.Object{documentUpdated, revisionObj}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
		{CanonicalID: headObj.CanonicalID, Exists: true, ExpectedContentHash: headObj.ContentHash},
		{CanonicalID: revisionObj.CanonicalID},
	}
	sourceObjects, sourceConditions, sourceErr := s.lifecycleSourceGraphBatch(ctx, revision, sourceGraph, now)
	if sourceErr != nil {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle commit head source graph: %w", sourceErr)
	}
	objects, conditions = append(objects, sourceObjects...), append(conditions, sourceConditions...)
	events := []types.LifecycleEvent{{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleArtifactHeadAdvanced,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: revisionSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: []string{docID, revision.RevisionID}, CreatedAt: now,
	}}
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = seq, trajectory.LifecycleVersion+1, now
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory,
		lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, seq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	objects = append(objects, trajectoryUpdated)
	eventObjs := make([]objectgraph.Object, 0, len(events))
	for _, event := range events {
		eventObj, buildErr := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event,
			lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, event.ReducerSeq), now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: eventObj.CanonicalID})
		objects, eventObjs = append(objects, eventObj), append(eventObjs, eventObj)
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleCommitArtifactHead, seq, eventObjs)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: receiptObj.CanonicalID})
	objects = append(objects, receiptObj)
	edgeMetadata := json.RawMessage(`{}`)
	documentEdgeID, err := objectgraph.BuildEdgeID(revisionObj.CanonicalID, documentUpdated.CanonicalID, ogEdgeDocRevision, edgeMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	parentEdgeID, err := objectgraph.BuildEdgeID(revisionObj.CanonicalID, headObj.CanonicalID, ogEdgeRevParent, edgeMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	result := types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, Document: &document, Revision: &revision, Events: events}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, result,
		objectgraph.Edge{EdgeID: documentEdgeID, FromID: revisionObj.CanonicalID, ToID: documentUpdated.CanonicalID, Kind: ogEdgeDocRevision, Metadata: edgeMetadata, CreatedAt: now},
		objectgraph.Edge{EdgeID: parentEdgeID, FromID: revisionObj.CanonicalID, ToID: headObj.CanonicalID, Kind: ogEdgeRevParent, Metadata: edgeMetadata, CreatedAt: now},
	)

}

func (s *Store) commitUnboundTextureArtifactHead(
	ctx context.Context,
	req types.CommitLifecycleArtifactHeadRequest,
	trajectoryObj objectgraph.Object,
	trajectory types.TrajectoryRecord,
	documentObj objectgraph.Object,
	document types.Document,
	headObj objectgraph.Object,
	revision types.Revision,
	sourceGraph TextureSourceGraphWriteSet,
	now time.Time,
) (types.LifecycleResult, error) {
	ownerID, computerID := req.OwnerID, req.ComputerID
	nextSeq, sequenceUpdated, sequenceCondition, sequenceErr := s.nextPostTerminalSequence(ctx, ownerID, computerID, trajectory, now)
	if sequenceErr != nil {
		return types.LifecycleResult{}, sequenceErr
	}
	revisionMeta := lifecycleMetadata("revision_id", revision.RevisionID, computerID, "", nextSeq)
	revisionMeta["doc_id"], revisionMeta["revision_hash"] = document.DocID, revision.RevisionHash
	revisionObj, err := lifecycleObject(ogKindTexRev, ownerID, computerID, revision.RevisionID, revision, revisionMeta, now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	documentMeta := lifecycleMetadata("doc_id", document.DocID, computerID, req.TrajectoryID, nextSeq)
	documentMeta["current_revision_id"] = revision.RevisionID
	documentUpdated, err := lifecycleObject(ogKindTexDoc, ownerID, computerID, document.DocID, document, documentMeta, documentObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":" + fmt.Sprintf("%d", nextSeq), OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleArtifactHeadAdvanced,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: []string{document.DocID, revision.RevisionID}, CreatedAt: now,
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(
		now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest,
		types.LifecycleCommitArtifactHead, nextSeq, []objectgraph.Object{eventObj},
	)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	edgeMetadata := json.RawMessage(`{}`)
	documentEdgeID, err := objectgraph.BuildEdgeID(revisionObj.CanonicalID, documentUpdated.CanonicalID, ogEdgeDocRevision, edgeMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	parentEdgeID, err := objectgraph.BuildEdgeID(revisionObj.CanonicalID, headObj.CanonicalID, ogEdgeRevParent, edgeMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	sourceObjects, sourceConditions, sourceErr := s.lifecycleSourceGraphBatch(ctx, revision, sourceGraph, now)
	if sourceErr != nil {
		return types.LifecycleResult{}, fmt.Errorf("unbound lifecycle commit head source graph: %w", sourceErr)
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
		{CanonicalID: headObj.CanonicalID, Exists: true, ExpectedContentHash: headObj.ContentHash},
		{CanonicalID: revisionObj.CanonicalID},
		{CanonicalID: eventObj.CanonicalID},
		{CanonicalID: receiptObj.CanonicalID},
		sequenceCondition,
	}
	conditions = append(conditions, sourceConditions...)
	result := types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, Document: &document, Revision: &revision,
		Events: []types.LifecycleEvent{event},
	}
	return s.commitLifecycleTransition(
		ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions,
		append([]objectgraph.Object{documentUpdated, revisionObj, eventObj, receiptObj, sequenceUpdated}, sourceObjects...), result,
		objectgraph.Edge{EdgeID: documentEdgeID, FromID: revisionObj.CanonicalID, ToID: documentUpdated.CanonicalID, Kind: ogEdgeDocRevision, Metadata: edgeMetadata, CreatedAt: now},
		objectgraph.Edge{EdgeID: parentEdgeID, FromID: revisionObj.CanonicalID, ToID: headObj.CanonicalID, Kind: ogEdgeRevParent, Metadata: edgeMetadata, CreatedAt: now},
	)
}

func (s *Store) ApplyLifecycleUpdate(ctx context.Context, req types.ApplyLifecycleUpdateRequest) (types.LifecycleResult, error) {
	return s.applyLifecycleUpdate(ctx, req, TextureSourceGraphWriteSet{}, false)
}

func (s *Store) ApplyLifecycleUpdateWithSourceGraph(ctx context.Context, req types.ApplyLifecycleUpdateRequest, graph TextureSourceGraphWriteSet) (types.LifecycleResult, error) {
	return s.applyLifecycleUpdate(ctx, req, graph, true)
}

func (s *Store) applyLifecycleUpdate(ctx context.Context, req types.ApplyLifecycleUpdateRequest, sourceGraph TextureSourceGraphWriteSet, includeSourceGraph bool) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.UpdateID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.UpdateID)
	req.TargetAgentID, req.ProducerAgentID = strings.TrimSpace(req.TargetAgentID), strings.TrimSpace(req.ProducerAgentID)
	req.ProducerUpdateID, req.PayloadDigest = strings.TrimSpace(req.ProducerUpdateID), strings.TrimSpace(req.PayloadDigest)
	req.WorkItemID = strings.TrimSpace(req.WorkItemID)
	req.WorkDisposition, err = normalizeUpdateWorkDisposition(req.WorkDisposition)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if err := validateUpdateWorkConsequence(req.WorkDisposition, req.WorkItemID, "lifecycle apply update"); err != nil {
		return types.LifecycleResult{}, err
	}
	req.RelatedUpdates = append([]types.ApplyLifecycleRelatedUpdate(nil), req.RelatedUpdates...)
	seenRelatedUpdates := map[string]struct{}{}
	seenWorkItems := map[string]struct{}{}
	if req.WorkItemID != "" && req.WorkDisposition != types.WorkItemOpen {
		seenWorkItems[req.WorkItemID] = struct{}{}
	}
	for i := range req.RelatedUpdates {
		related := &req.RelatedUpdates[i]
		related.TargetAgentID = strings.TrimSpace(related.TargetAgentID)
		related.ProducerAgentID = strings.TrimSpace(related.ProducerAgentID)
		related.ProducerUpdateID = strings.TrimSpace(related.ProducerUpdateID)
		related.UpdateID = strings.TrimSpace(related.UpdateID)
		related.DispositionRef = strings.TrimSpace(related.DispositionRef)
		related.WorkItemID = strings.TrimSpace(related.WorkItemID)
		related.WorkResultRef = strings.TrimSpace(related.WorkResultRef)
		related.Reason = strings.TrimSpace(related.Reason)
		related.WorkDisposition, err = normalizeUpdateWorkDisposition(related.WorkDisposition)
		if err != nil {
			return types.LifecycleResult{}, err
		}
		if err := validateUpdateWorkConsequence(related.WorkDisposition, related.WorkItemID, "lifecycle apply related update"); err != nil {
			return types.LifecycleResult{}, err
		}
		if related.TargetAgentID == "" || related.ProducerAgentID == "" || related.ProducerUpdateID == "" || related.UpdateID == "" {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle apply related update: target_agent_id, producer_agent_id, producer_update_id, and update_id are required")
		}
		if related.TargetAgentID != req.TargetAgentID ||
			(related.Disposition != types.UpdateIncorporated && related.Disposition != types.UpdateRejected) {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle apply related update must explicitly incorporate or reject an update for the primary target")
		}
		if related.Disposition == types.UpdateRejected && related.Reason == "" {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle apply related rejected update requires reason")
		}
		relatedKey := related.TargetAgentID + "\x00" + related.ProducerAgentID + "\x00" + related.ProducerUpdateID
		if _, duplicate := seenRelatedUpdates[relatedKey]; duplicate ||
			(related.TargetAgentID == req.TargetAgentID && related.ProducerAgentID == req.ProducerAgentID && related.ProducerUpdateID == req.ProducerUpdateID) {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle apply related update is duplicated")
		}
		seenRelatedUpdates[relatedKey] = struct{}{}
		if related.WorkItemID != "" && related.WorkDisposition != types.WorkItemOpen {
			if _, duplicate := seenWorkItems[related.WorkItemID]; duplicate {
				return types.LifecycleResult{}, fmt.Errorf("lifecycle apply related updates reuse terminal work_item_id %q", related.WorkItemID)
			}
			seenWorkItems[related.WorkItemID] = struct{}{}
		}
	}
	sort.Slice(req.RelatedUpdates, func(i, j int) bool {
		left := req.RelatedUpdates[i].TargetAgentID + "\x00" + req.RelatedUpdates[i].ProducerAgentID + "\x00" + req.RelatedUpdates[i].ProducerUpdateID
		right := req.RelatedUpdates[j].TargetAgentID + "\x00" + req.RelatedUpdates[j].ProducerAgentID + "\x00" + req.RelatedUpdates[j].ProducerUpdateID
		return left < right
	})
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.UpdateID == "" || req.TargetAgentID == "" || req.ProducerAgentID == "" || req.ProducerUpdateID == "" || req.PayloadDigest == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle apply update: update_id, target_agent_id, producer_agent_id, producer_update_id, and payload_digest are required")
	}
	payloadDigest, digestErr := ComputeLifecycleUpdatePayloadDigest(req.Packet, req.Content)
	if digestErr != nil {
		return types.LifecycleResult{}, digestErr
	}
	if payloadDigest != req.PayloadDigest {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle apply update: payload digest mismatch: %w", ErrLifecycleCommandConflict)
	}
	var computedCommandDigest string
	var commandDigestErr error
	if includeSourceGraph {
		computedCommandDigest, commandDigestErr = ComputeApplyLifecycleUpdateWithSourceGraphDigest(req, sourceGraph)
	} else {
		computedCommandDigest, commandDigestErr = ComputeApplyLifecycleUpdateDigest(req)
	}
	if err := requireLifecycleDigest(req.CommandDigest, computedCommandDigest, commandDigestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	requestedDisposition := req.Disposition
	if requestedDisposition == "" {
		requestedDisposition = types.UpdateIncorporated
	}
	if requestedDisposition != types.UpdateIncorporated && requestedDisposition != types.UpdateRejected {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle apply update: unsupported disposition %q", requestedDisposition)
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.Status != types.TrajectoryLive {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	agentObj, err := s.lifecycleGetObject(ctx, ogKindAgent, ownerID, computerID, req.TargetAgentID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	agent, err := decodeLifecycleObject[types.AgentRecord](agentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}

	updateKey := req.TrajectoryID + "\x00" + req.TargetAgentID + "\x00" + req.ProducerAgentID + "\x00" + req.ProducerUpdateID
	updateCanonicalID, err := lifecycleCanonicalID(ogKindWorkerUpdate, ownerID, computerID, updateKey)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	existingUpdate, err := s.lifecycleGraph().GetObject(ctx, updateCanonicalID)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return types.LifecycleResult{}, ErrNotFound
	}
	if err != nil {
		return types.LifecycleResult{}, err
	}
	update, err := decodeLifecycleObject[types.CoagentSourcePacket](existingUpdate)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if update.UpdateID != req.UpdateID || update.PayloadDigest != req.PayloadDigest ||
		update.ProducerUpdateID != req.ProducerUpdateID || update.AgentID != req.ProducerAgentID ||
		update.TargetAgentID != req.TargetAgentID {
		return types.LifecycleResult{}, ErrLifecycleCommandConflict
	}
	expectedWorkDisposition := update.WorkDisposition
	if requestedDisposition == types.UpdateRejected && expectedWorkDisposition != types.WorkItemOpen {
		expectedWorkDisposition = types.WorkItemRefused
	}
	if strings.TrimSpace(update.WorkItemID) != req.WorkItemID ||
		expectedWorkDisposition != req.WorkDisposition {
		return types.LifecycleResult{}, ErrLifecycleCommandConflict
	}
	if update.Disposition != "" && update.Disposition != types.UpdatePending {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	updateCreatedAt := existingUpdate.CreatedAt

	now := time.Now().UTC()
	nextSeq := trajectory.ReducerSeq + 1
	update.Disposition = requestedDisposition
	eventKind := types.LifecycleUpdateApplied
	if requestedDisposition == types.UpdateRejected {
		eventKind = types.LifecycleUpdateRejected
	}
	update.DispositionRef = strings.TrimSpace(req.DispositionRef)
	update.DispositionReason = strings.TrimSpace(req.Reason)
	update.LifecycleVersion++
	update.ReducerSeq = nextSeq

	var artifactObjects []objectgraph.Object
	var artifactConditions []objectgraph.ObjectCondition
	var artifactEdges []objectgraph.Edge
	var resultDocument *types.Document
	var resultRevision *types.Revision
	artifactRefs := []string{}
	if requestedDisposition == types.UpdateIncorporated && req.ReferenceExistingArtifact {
		docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
		documentObj, getErr := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		document, decodeErr := decodeLifecycleObject[types.Document](documentObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		if document.ArchivedAt != nil {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		if docID == "" || strings.TrimSpace(req.DispositionRef) == "" || document.CurrentRevisionID != strings.TrimSpace(req.DispositionRef) {
			return types.LifecycleResult{}, ErrConcurrentStateChange
		}
		headObj, getErr := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, document.CurrentRevisionID)
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		head, decodeErr := decodeLifecycleObject[types.Revision](headObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		artifactConditions = append(artifactConditions,
			objectgraph.ObjectCondition{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
			objectgraph.ObjectCondition{CanonicalID: headObj.CanonicalID, Exists: true, ExpectedContentHash: headObj.ContentHash},
		)
		artifactRefs = []string{docID, document.CurrentRevisionID}
		resultDocument, resultRevision = &document, &head
	} else if requestedDisposition == types.UpdateIncorporated {
		docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
		if docID == "" || strings.TrimSpace(req.Revision.RevisionID) == "" {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle incorporate update: doc_id subject and revision_id are required")
		}
		documentObj, getErr := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		document, decodeErr := decodeLifecycleObject[types.Document](documentObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		if document.ArchivedAt != nil {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		headObj, getErr := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, document.CurrentRevisionID)
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		head, decodeErr := decodeLifecycleObject[types.Revision](headObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		revision := req.Revision
		revision.RevisionID, revision.DocID = strings.TrimSpace(revision.RevisionID), docID
		revision.OwnerID, revision.ComputerID, revision.TrajectoryID = ownerID, computerID, req.TrajectoryID
		if revision.ParentRevisionID == "" {
			revision.ParentRevisionID = document.CurrentRevisionID
		}
		revision, _, _, err = prepareTextureRevisionV2(revision)
		if err != nil {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle incorporate update: prepare revision: %w", err)
		}
		document, revision, buildErr := commitTextureHeadAuthority(document, &head, revision, now)
		if errors.Is(buildErr, ErrStaleDocumentHead) {
			return types.LifecycleResult{}, ErrConcurrentStateChange
		}
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		revision.OwnerID, revision.ComputerID, revision.TrajectoryID = ownerID, computerID, req.TrajectoryID
		revisionMeta := lifecycleMetadata("revision_id", revision.RevisionID, computerID, req.TrajectoryID, nextSeq)
		revisionMeta["doc_id"], revisionMeta["revision_hash"] = docID, revision.RevisionHash
		revisionObj, buildErr := lifecycleObject(ogKindTexRev, ownerID, computerID, revision.RevisionID, revision, revisionMeta, now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		documentMeta := lifecycleMetadata("doc_id", docID, computerID, req.TrajectoryID, nextSeq)
		documentMeta["current_revision_id"] = revision.RevisionID
		documentUpdated, buildErr := lifecycleObject(ogKindTexDoc, ownerID, computerID, docID, document, documentMeta, documentObj.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		edgeMetadata := json.RawMessage(`{}`)
		documentEdgeID, buildErr := objectgraph.BuildEdgeID(revisionObj.CanonicalID, documentUpdated.CanonicalID, ogEdgeDocRevision, edgeMetadata)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		parentEdgeID, buildErr := objectgraph.BuildEdgeID(revisionObj.CanonicalID, headObj.CanonicalID, ogEdgeRevParent, edgeMetadata)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		artifactObjects = []objectgraph.Object{documentUpdated, revisionObj}
		artifactConditions = []objectgraph.ObjectCondition{
			{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
			{CanonicalID: revisionObj.CanonicalID},
		}
		artifactEdges = []objectgraph.Edge{
			{EdgeID: documentEdgeID, FromID: revisionObj.CanonicalID, ToID: documentUpdated.CanonicalID, Kind: ogEdgeDocRevision, Metadata: edgeMetadata, CreatedAt: now},
			{EdgeID: parentEdgeID, FromID: revisionObj.CanonicalID, ToID: headObj.CanonicalID, Kind: ogEdgeRevParent, Metadata: edgeMetadata, CreatedAt: now},
		}
		if includeSourceGraph {
			sourceObjects, sourceConditions, sourceErr := s.lifecycleSourceGraphBatch(ctx, revision, sourceGraph, now)
			if sourceErr != nil {
				return types.LifecycleResult{}, fmt.Errorf("lifecycle incorporate source graph: %w", sourceErr)
			}
			artifactObjects = append(artifactObjects, sourceObjects...)
			artifactConditions = append(artifactConditions, sourceConditions...)
		}
		if update.DispositionRef == "" {
			update.DispositionRef = revision.RevisionID
		} else if update.DispositionRef != revision.RevisionID {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
		artifactRefs = []string{docID, revision.RevisionID}
		resultDocument, resultRevision = &document, &revision
	} else if requestedDisposition == types.UpdateRejected && update.DispositionRef == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle reject update: disposition_ref is required")
	}
	if trajectory.SubjectRefs == nil {
		trajectory.SubjectRefs = make(map[string]string)
	}
	for key, value := range req.SubjectRefs {
		if strings.TrimSpace(key) != "" && strings.TrimSpace(value) != "" {
			trajectory.SubjectRefs[key] = strings.TrimSpace(value)
		}
	}
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, UpdateID: req.UpdateID, Kind: eventKind,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: artifactRefs, Reason: update.DispositionReason, CreatedAt: now,
	}
	events := []types.LifecycleEvent{event}
	mutationSeq := nextSeq
	var resultWork *types.WorkItemRecord
	if req.WorkItemID != "" && req.WorkDisposition != types.WorkItemOpen {
		if requestedDisposition == types.UpdateIncorporated && req.WorkDisposition != types.WorkItemCompleted {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle incorporate update work consequence requires completed work_disposition")
		}
		if requestedDisposition == types.UpdateRejected && req.WorkDisposition != types.WorkItemRefused {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle reject update work consequence requires refused work_disposition")
		}
	}
	if strings.TrimSpace(req.WorkItemID) != "" && req.WorkDisposition != types.WorkItemOpen {
		workObj, work, getErr := s.lifecycleWorkObject(ctx, ownerID, computerID, strings.TrimSpace(req.WorkItemID))
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		if work.TrajectoryID != req.TrajectoryID || workItemTerminal(work.Status) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		if strings.TrimSpace(work.AssignedAgentID) != req.ProducerAgentID {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle update work consequence producer %q does not own assigned work %q: %w", req.ProducerAgentID, work.WorkItemID, ErrLifecycleInvalidTransition)
		}
		mutationSeq++
		workEventKind := types.LifecycleWorkSettled
		workEventRefs := []string{}
		if requestedDisposition == types.UpdateRejected {
			work.Status, work.Reason, work.ResultRef = types.WorkItemRefused, strings.TrimSpace(req.Reason), strings.TrimSpace(update.DispositionRef)
			workEventKind = types.LifecycleWorkRefused
			workEventRefs = append(workEventRefs, work.ResultRef)
		} else {
			if strings.TrimSpace(req.WorkResultRef) == "" {
				return types.LifecycleResult{}, fmt.Errorf("lifecycle incorporate update work consequence: work_result_ref is required")
			}
			work.Status, work.ResultRef = types.WorkItemCompleted, strings.TrimSpace(req.WorkResultRef)
			workEventRefs = append(workEventRefs, work.ResultRef)
		}
		work.LifecycleVersion++
		work.LastReducerSeq, work.UpdatedAt = mutationSeq, now
		workUpdated, buildErr := lifecycleObject(ogKindWorkItem, ownerID, computerID, work.WorkItemID, work, lifecycleMetadata("work_item_id", work.WorkItemID, computerID, req.TrajectoryID, mutationSeq), workObj.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		artifactConditions = append(artifactConditions, objectgraph.ObjectCondition{CanonicalID: workObj.CanonicalID, Exists: true, ExpectedContentHash: workObj.ContentHash})
		artifactObjects = append(artifactObjects, workUpdated)
		events = append(events, types.LifecycleEvent{
			EventID: req.CommandID + ":2", OwnerID: ownerID, ComputerID: computerID,
			TrajectoryID: req.TrajectoryID, WorkItemID: work.WorkItemID, UpdateID: req.UpdateID, Kind: workEventKind,
			ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: mutationSeq,
			CommandID: req.CommandID, CommandDigest: req.CommandDigest,
			ArtifactRefs: workEventRefs, Reason: work.Reason, CreatedAt: now,
		})
		resultWork = &work
	}
	for _, related := range req.RelatedUpdates {
		relatedKey := req.TrajectoryID + "\x00" + related.TargetAgentID + "\x00" + related.ProducerAgentID + "\x00" + related.ProducerUpdateID
		relatedCanonicalID, getErr := lifecycleCanonicalID(ogKindWorkerUpdate, ownerID, computerID, relatedKey)
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		relatedObj, getErr := s.lifecycleGraph().GetObject(ctx, relatedCanonicalID)
		if errors.Is(getErr, objectgraph.ErrNotFound) {
			return types.LifecycleResult{}, ErrNotFound
		}
		if getErr != nil {
			return types.LifecycleResult{}, getErr
		}
		relatedUpdate, decodeErr := decodeLifecycleObject[types.CoagentSourcePacket](relatedObj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		if relatedUpdate.UpdateID != related.UpdateID ||
			relatedUpdate.ProducerUpdateID != related.ProducerUpdateID ||
			relatedUpdate.AgentID != related.ProducerAgentID ||
			relatedUpdate.TargetAgentID != related.TargetAgentID ||
			strings.TrimSpace(relatedUpdate.WorkItemID) != related.WorkItemID {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
		expectedWorkDisposition := relatedUpdate.WorkDisposition
		if related.Disposition == types.UpdateRejected && expectedWorkDisposition != types.WorkItemOpen {
			expectedWorkDisposition = types.WorkItemRefused
		}
		if related.WorkDisposition != expectedWorkDisposition {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
		if relatedUpdate.Disposition != "" && relatedUpdate.Disposition != types.UpdatePending {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		dispositionRef := related.DispositionRef
		if dispositionRef == "" {
			dispositionRef = strings.TrimSpace(req.DispositionRef)
		}
		if dispositionRef == "" || dispositionRef != strings.TrimSpace(req.DispositionRef) {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
		mutationSeq++
		relatedUpdate.Disposition = related.Disposition
		relatedUpdate.DispositionRef = dispositionRef
		relatedUpdate.DispositionReason = related.Reason
		relatedUpdate.LifecycleVersion++
		relatedUpdate.ReducerSeq = mutationSeq
		relatedMeta := lifecycleMetadata("update_id", related.UpdateID, computerID, req.TrajectoryID, mutationSeq)
		relatedMeta["producer_update_id"] = related.ProducerUpdateID
		relatedMeta["target_agent_id"] = related.TargetAgentID
		relatedUpdated, buildErr := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, relatedKey, relatedUpdate, relatedMeta, relatedObj.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		artifactConditions = append(artifactConditions, objectgraph.ObjectCondition{
			CanonicalID: relatedObj.CanonicalID, Exists: true, ExpectedContentHash: relatedObj.ContentHash,
		})
		artifactObjects = append(artifactObjects, relatedUpdated)
		updateEventKind := types.LifecycleUpdateApplied
		if related.Disposition == types.UpdateRejected {
			updateEventKind = types.LifecycleUpdateRejected
		}
		events = append(events, types.LifecycleEvent{
			EventID: req.CommandID + ":" + fmt.Sprintf("%d", len(events)+1),
			OwnerID: ownerID, ComputerID: computerID, TrajectoryID: req.TrajectoryID,
			UpdateID: related.UpdateID, WorkItemID: related.WorkItemID, Kind: updateEventKind,
			ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: mutationSeq,
			CommandID: req.CommandID, CommandDigest: req.CommandDigest,
			ArtifactRefs: artifactRefs, Reason: related.Reason, CreatedAt: now,
		})
		if related.WorkItemID == "" {
			continue
		}
		relatedWorkObj, relatedWork, workErr := s.lifecycleWorkObject(ctx, ownerID, computerID, related.WorkItemID)
		if workErr != nil {
			return types.LifecycleResult{}, workErr
		}
		if relatedWork.TrajectoryID != req.TrajectoryID || workItemTerminal(relatedWork.Status) {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		if strings.TrimSpace(relatedWork.AssignedAgentID) != related.ProducerAgentID {
			return types.LifecycleResult{}, fmt.Errorf("lifecycle related update producer %q does not own assigned work %q: %w", related.ProducerAgentID, relatedWork.WorkItemID, ErrLifecycleInvalidTransition)
		}
		if related.WorkDisposition == types.WorkItemOpen {
			if related.WorkItemID != req.WorkItemID || req.WorkDisposition == types.WorkItemOpen {
				artifactConditions = append(artifactConditions, objectgraph.ObjectCondition{
					CanonicalID: relatedWorkObj.CanonicalID, Exists: true, ExpectedContentHash: relatedWorkObj.ContentHash,
				})
			}
			continue
		}
		artifactConditions = append(artifactConditions, objectgraph.ObjectCondition{
			CanonicalID: relatedWorkObj.CanonicalID, Exists: true, ExpectedContentHash: relatedWorkObj.ContentHash,
		})
		mutationSeq++
		workEventKind := types.LifecycleWorkSettled
		workEventRefs := []string{}
		if related.Disposition == types.UpdateRejected {
			if related.WorkDisposition != types.WorkItemRefused {
				return types.LifecycleResult{}, fmt.Errorf("lifecycle reject related update work consequence requires refused disposition")
			}
			relatedWork.Status, relatedWork.Reason, relatedWork.ResultRef = types.WorkItemRefused, related.Reason, dispositionRef
			workEventKind = types.LifecycleWorkRefused
			workEventRefs = append(workEventRefs, relatedWork.ResultRef)
		} else {
			if related.WorkDisposition != types.WorkItemCompleted || related.WorkResultRef == "" {
				return types.LifecycleResult{}, fmt.Errorf("lifecycle incorporate related update terminal work consequence requires completed disposition and work_result_ref")
			}
			relatedWork.Status, relatedWork.ResultRef = types.WorkItemCompleted, related.WorkResultRef
			workEventRefs = append(workEventRefs, relatedWork.ResultRef)
		}
		relatedWork.LifecycleVersion++
		relatedWork.LastReducerSeq, relatedWork.UpdatedAt = mutationSeq, now
		relatedWorkUpdated, buildErr := lifecycleObject(ogKindWorkItem, ownerID, computerID, relatedWork.WorkItemID, relatedWork, lifecycleMetadata("work_item_id", relatedWork.WorkItemID, computerID, req.TrajectoryID, mutationSeq), relatedWorkObj.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		artifactObjects = append(artifactObjects, relatedWorkUpdated)
		events = append(events, types.LifecycleEvent{
			EventID: req.CommandID + ":" + fmt.Sprintf("%d", len(events)+1),
			OwnerID: ownerID, ComputerID: computerID, TrajectoryID: req.TrajectoryID,
			WorkItemID: relatedWork.WorkItemID, UpdateID: related.UpdateID, Kind: workEventKind,
			ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: mutationSeq,
			CommandID: req.CommandID, CommandDigest: req.CommandDigest,
			ArtifactRefs: workEventRefs, Reason: relatedWork.Reason, CreatedAt: now,
		})
	}
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = mutationSeq, trajectory.LifecycleVersion+1, now
	agent.LastReducerSeq, agent.LifecycleVersion, agent.UpdatedAt = mutationSeq, agent.LifecycleVersion+1, now
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, trajectory.ReducerSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	agentUpdated, err := lifecycleObject(ogKindAgent, ownerID, computerID, agent.AgentID, agent, lifecycleMetadata("agent_id", agent.AgentID, computerID, req.TrajectoryID, mutationSeq), agentObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	updateMeta := lifecycleMetadata("update_id", req.UpdateID, computerID, req.TrajectoryID, nextSeq)
	updateMeta["producer_update_id"] = req.ProducerUpdateID
	updateMeta["target_agent_id"] = req.TargetAgentID
	updateObj, err := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, updateKey, update, updateMeta, updateCreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObjs := make([]objectgraph.Object, 0, len(events))
	for _, lifecycleEvent := range events {
		eventObj, buildErr := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, lifecycleEvent.EventID, lifecycleEvent, lifecycleMetadata("event_id", lifecycleEvent.EventID, computerID, req.TrajectoryID, lifecycleEvent.ReducerSeq), now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		eventObjs = append(eventObjs, eventObj)
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleApplyUpdate, trajectory.ReducerSeq, eventObjs)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: agentObj.CanonicalID, Exists: true, ExpectedContentHash: agentObj.ContentHash},
		{CanonicalID: receiptObj.CanonicalID},
		{CanonicalID: existingUpdate.CanonicalID, Exists: true, ExpectedContentHash: existingUpdate.ContentHash},
	}
	conditions = append(conditions, artifactConditions...)
	objects := []objectgraph.Object{trajectoryUpdated, agentUpdated, updateObj}
	objects = append(objects, artifactObjects...)
	for _, eventObj := range eventObjs {
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: eventObj.CanonicalID})
		objects = append(objects, eventObj)
	}
	objects = append(objects, receiptObj)
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, WorkItem: resultWork, Agent: &agent, Document: resultDocument, Revision: resultRevision, Events: events}, artifactEdges...)
}

func (s *Store) settleOrRefuseLifecycleWork(ctx context.Context, ownerID, computerID, commandID, digest, trajectoryID, workItemID, actingAgentID, resultRef, reason string, refusal bool) (types.LifecycleResult, error) {
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, trajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.Status != types.TrajectoryLive {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	workObj, work, err := s.lifecycleWorkObject(ctx, ownerID, computerID, workItemID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if work.TrajectoryID != trajectoryID || workItemTerminal(work.Status) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if strings.TrimSpace(actingAgentID) == "" || strings.TrimSpace(work.AssignedAgentID) != strings.TrimSpace(actingAgentID) {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle resolve work actor %q does not own assigned work %q: %w", actingAgentID, work.WorkItemID, ErrLifecycleInvalidTransition)
	}
	now := time.Now().UTC()
	nextSeq := trajectory.ReducerSeq + 1
	eventKind := types.LifecycleWorkSettled
	commandKind := types.LifecycleSettleWork
	if strings.TrimSpace(resultRef) == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle resolve work: result_ref is required")
	}
	work.ResultRef = strings.TrimSpace(resultRef)
	if refusal {
		work.Status, work.Reason = types.WorkItemRefused, reason
		eventKind, commandKind = types.LifecycleWorkRefused, types.LifecycleRefuseWork
	} else {
		work.Status = types.WorkItemCompleted
	}
	work.LifecycleVersion, work.LastReducerSeq, work.UpdatedAt = work.LifecycleVersion+1, nextSeq, now
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: commandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: trajectoryID, WorkItemID: workItemID, Kind: eventKind,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: commandID, CommandDigest: digest, ArtifactRefs: []string{work.ResultRef},
		Reason: reason, CreatedAt: now,
	}
	events := []types.LifecycleEvent{event}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, trajectoryID, trajectory, lifecycleMetadata("trajectory_id", trajectoryID, computerID, trajectoryID, trajectory.ReducerSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	workUpdated, err := lifecycleObject(ogKindWorkItem, ownerID, computerID, workItemID, work, lifecycleMetadata("work_item_id", workItemID, computerID, trajectoryID, work.LastReducerSeq), workObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObjs := make([]objectgraph.Object, 0, len(events))
	for _, lifecycleEvent := range events {
		eventObj, buildErr := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, lifecycleEvent.EventID, lifecycleEvent, lifecycleMetadata("event_id", lifecycleEvent.EventID, computerID, trajectoryID, lifecycleEvent.ReducerSeq), now, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		eventObjs = append(eventObjs, eventObj)
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, trajectoryID, commandID, digest, commandKind, trajectory.ReducerSeq, eventObjs)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: workObj.CanonicalID, Exists: true, ExpectedContentHash: workObj.ContentHash},
		{CanonicalID: receiptObj.CanonicalID},
	}
	objects := []objectgraph.Object{trajectoryUpdated, workUpdated}
	for _, eventObj := range eventObjs {
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: eventObj.CanonicalID})
		objects = append(objects, eventObj)
	}
	objects = append(objects, receiptObj)
	return s.commitLifecycleTransition(ctx, ownerID, computerID, commandID, digest, conditions, objects, types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, WorkItem: &work, Events: events})
}

func (s *Store) SettleLifecycleWork(ctx context.Context, req types.SettleLifecycleWorkRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.WorkItemID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.WorkItemID)
	req.ActingAgentID, req.ResultRef = strings.TrimSpace(req.ActingAgentID), strings.TrimSpace(req.ResultRef)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.ActingAgentID == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle settle work: acting_agent_id is required")
	}
	computedDigest, digestErr := ComputeSettleLifecycleWorkDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	return s.settleOrRefuseLifecycleWork(ctx, ownerID, computerID, strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest), strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.WorkItemID), req.ActingAgentID, req.ResultRef, "", false)
}

func (s *Store) RefuseLifecycleWork(ctx context.Context, req types.RefuseLifecycleWorkRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.WorkItemID, req.ActingAgentID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.WorkItemID), strings.TrimSpace(req.ActingAgentID)
	req.Reason, req.RefusalRef = strings.TrimSpace(req.Reason), strings.TrimSpace(req.RefusalRef)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeRefuseLifecycleWorkDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.ActingAgentID == "" || req.Reason == "" || req.RefusalRef == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle refuse work: acting_agent_id, reason, and refusal_ref are required")
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	return s.settleOrRefuseLifecycleWork(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, req.TrajectoryID, req.WorkItemID, req.ActingAgentID, req.RefusalRef, req.Reason, true)
}

// CancelLifecycleTrajectory atomically cancels the trajectory, every open work
func (s *Store) SettleLifecycleTrajectory(ctx context.Context, req types.SettleLifecycleTrajectoryRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.ExpectedHeadRevisionID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.ExpectedHeadRevisionID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeSettleLifecycleTrajectoryDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.ExpectedLifecycleVersion <= 0 || req.ExpectedHeadRevisionID == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle settle trajectory: expected_lifecycle_version and expected_head_revision_id are required")
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if !trajectoryMayMoveTo(trajectory.Status, types.TrajectorySettled) || trajectory.LifecycleVersion != req.ExpectedLifecycleVersion {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
	if docID == "" {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	documentObj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	document, err := decodeLifecycleObject[types.Document](documentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if document.CurrentRevisionID != req.ExpectedHeadRevisionID {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	headObj, err := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, document.CurrentRevisionID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	head, err := decodeLifecycleObject[types.Revision](headObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	prospective := trajectory
	prospective.TerminalArtifactHeadRef = document.CurrentRevisionID
	ready, err := s.lifecycleSettlementReady(ctx, prospective, nil, nil)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if !ready {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	now := time.Now().UTC()
	nextSeq := trajectory.ReducerSeq + 1
	settledAt := now
	trajectory.Status, trajectory.SettledAt = types.TrajectorySettled, &settledAt
	trajectory.TerminalArtifactHeadRef = document.CurrentRevisionID
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleTrajectorySettled,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: []string{document.DocID, document.CurrentRevisionID}, CreatedAt: now,
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleSettleTrajectory, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: eventObj.CanonicalID},
		{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
		{CanonicalID: headObj.CanonicalID, Exists: true, ExpectedContentHash: headObj.ContentHash},
		{CanonicalID: receiptObj.CanonicalID},
	}
	objects := []objectgraph.Object{trajectoryUpdated, eventObj, receiptObj}
	workObjs, err := s.lifecycleTransitionObjects(ctx, ogKindWorkItem, req.TrajectoryID, ownerID, computerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	updateObjs, err := s.lifecycleTransitionObjects(ctx, ogKindWorkerUpdate, req.TrajectoryID, ownerID, computerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	for _, obj := range append(workObjs, updateObjs...) {
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash})
	}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, Document: &document, Revision: &head, Events: []types.LifecycleEvent{event},
	})
}

// terminalizeRunOnce is one attempt of TerminalizeRun. It atomically moves a lifecycle-bound run to a terminal state
// and records the transition as a canonical lifecycle event in the same
// batch. It replaces the bare UpdateRun + separate AppendEvent path so the
// state change and its event commit together, and the outbox fold derives
// any wake from the committed objects.
func (s *Store) terminalizeRunOnce(ctx context.Context, req types.TerminalizeRunRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.AgentID, req.RunID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.AgentID), strings.TrimSpace(req.RunID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.RunID == "" || req.AgentID == "" || !req.TerminalState.Valid() || !req.TerminalState.Terminal() {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle terminalize run: run_id, agent_id, and a terminal terminal_state are required")
	}
	computedDigest, digestErr := ComputeTerminalizeRunDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runCanonicalID, err := lifecycleCanonicalID(ogKindRun, ownerID, computerID, req.RunID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runObj, err := s.lifecycleGetObject(ctx, ogKindRun, ownerID, computerID, req.RunID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	run, err := decodeLifecycleObject[types.RunRecord](runObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if run.RunID != req.RunID || run.OwnerID != ownerID || run.ComputerID != computerID ||
		run.TrajectoryID != req.TrajectoryID || run.AgentID != req.AgentID {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if run.State.Terminal() && run.State != req.TerminalState &&
		!(trajectory.Status == types.TrajectoryCancelled && req.TerminalState == types.RunCancelled) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	terminalizeRunAfterRead()
	now := time.Now().UTC()
	nextSeq := trajectory.ReducerSeq + 1
	run.State = req.TerminalState
	run.Error = req.Reason
	if req.Result != "" {
		run.Result = req.Result
	}
	run.UpdatedAt = now
	run.FinishedAt = &now
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleRunTerminalized,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: []string{run.RunID}, CreatedAt: now,
	}
	runMetadata := map[string]any{
		"run_id": run.RunID, "agent_id": run.AgentID, "channel_id": run.ChannelID,
		"requested_by_run_id": run.RequestedByRunID, "trajectory_id": run.TrajectoryID,
		"agent_profile": run.AgentProfile, "agent_role": run.AgentRole, "computer_id": run.ComputerID,
		"state": string(run.State), "created_at": run.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at": run.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	runBody, err := json.Marshal(run)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runMetadataJSON, err := objectgraph.NormalizeMetadata(runMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runUpdated := objectgraph.Object{
		CanonicalID: runCanonicalID, ObjectKind: ogKindRun, OwnerID: ownerID, ComputerID: computerID,
		ContentHash: objectgraph.ContentHash(ogKindRun, runBody, runMetadataJSON), Body: runBody, Metadata: runMetadataJSON,
		CreatedAt: runObj.CreatedAt, UpdatedAt: now,
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleTerminalizeRun, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: runObj.CanonicalID, Exists: true, ExpectedContentHash: runObj.ContentHash},
		{CanonicalID: eventObj.CanonicalID},
		{CanonicalID: receiptObj.CanonicalID},
	}
	objects := []objectgraph.Object{runUpdated, trajectoryUpdated, eventObj, receiptObj}
	// Clear agent.ActiveRunID when the terminalizing run is the agent's live
	// activation. TerminalizeRun is the canonical cancel path; without this the
	// agent keeps a dead run as ActiveRunID, and
	// ResolveLifecycleControlActivation's active-run gate
	// (lifecycleRunOwnsActivation fails on the terminal state) rejects the next
	// carrier reconcile — the freed control re-strands. Mirrors the clear in
	// projectLifecycleRun: a terminal run must never remain ActiveRunID.
	if agentObj, agentErr := s.lifecycleGetObject(ctx, ogKindAgent, ownerID, computerID, req.AgentID); agentErr == nil {
		if agent, decodeErr := decodeLifecycleObject[types.AgentRecord](agentObj); decodeErr == nil {
			if strings.TrimSpace(agent.ActiveRunID) == run.RunID {
				agent.ActiveRunID = ""
				agent.UpdatedAt = now
				agentMeta := lifecycleMetadata("agent_id", agent.AgentID, computerID, req.TrajectoryID, agent.LastReducerSeq)
				agentMeta["channel_id"] = agent.ChannelID
				if updatedAgentObj, objErr := lifecycleObject(ogKindAgent, ownerID, computerID, agent.AgentID, agent, agentMeta, agentObj.CreatedAt, now); objErr == nil {
					objects = append(objects, updatedAgentObj)
					conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: agentObj.CanonicalID, Exists: true, ExpectedContentHash: agentObj.ContentHash})
				}
			}
		}
	}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, Events: []types.LifecycleEvent{event},
	})
}

// reactivateRunOnce is one attempt of ReactivateRun. It atomically moves a passivated or interrupted lifecycle-bound
// run back to RunPending/RunRunning and records the transition as a
// canonical run_reactivated event in the same batch. MetadataPatch merges
// into the run's metadata. It replaces the bare UpdateRun reactivation path
// so the state change and its event commit together.
func (s *Store) reactivateRunOnce(ctx context.Context, req types.ReactivateRunRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.AgentID, req.RunID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.AgentID), strings.TrimSpace(req.RunID)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.RunID == "" || req.AgentID == "" || (req.TargetState != types.RunPending && req.TargetState != types.RunRunning) {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle reactivate run: run_id, agent_id, and a target_state of pending/running are required")
	}
	computedDigest, digestErr := ComputeReactivateRunDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runCanonicalID, err := lifecycleCanonicalID(ogKindRun, ownerID, computerID, req.RunID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runObj, err := s.lifecycleGetObject(ctx, ogKindRun, ownerID, computerID, req.RunID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	run, err := decodeLifecycleObject[types.RunRecord](runObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if run.RunID != req.RunID || run.OwnerID != ownerID || run.ComputerID != computerID ||
		run.TrajectoryID != req.TrajectoryID || run.AgentID != req.AgentID {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	// Reactivation is only valid from a non-terminal, non-active state. A run
	// already in the target state is an idempotent no-op (a retried wake
	// re-driving a pending run), not an invalid transition.
	if run.State.Terminal() {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	if run.State == req.TargetState {
		return types.LifecycleResult{Trajectory: trajectory}, nil
	}
	now := time.Now().UTC()
	nextSeq := trajectory.ReducerSeq + 1
	run.State = req.TargetState
	run.Error = ""
	run.Result = ""
	run.FinishedAt = nil
	if run.Metadata == nil {
		run.Metadata = map[string]any{}
	}
	for key, value := range req.MetadataPatch {
		if key = strings.TrimSpace(key); key != "" {
			run.Metadata[key] = value
		}
	}
	run.UpdatedAt = now
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleRunReactivated,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: []string{run.RunID}, CreatedAt: now,
	}
	runMetadata := map[string]any{
		"run_id": run.RunID, "agent_id": run.AgentID, "channel_id": run.ChannelID,
		"requested_by_run_id": run.RequestedByRunID, "trajectory_id": run.TrajectoryID,
		"agent_profile": run.AgentProfile, "agent_role": run.AgentRole, "computer_id": run.ComputerID,
		"state": string(run.State), "created_at": run.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at": run.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	runBody, err := json.Marshal(run)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runMetadataJSON, err := objectgraph.NormalizeMetadata(runMetadata)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	runUpdated := objectgraph.Object{
		CanonicalID: runCanonicalID, ObjectKind: ogKindRun, OwnerID: ownerID, ComputerID: computerID,
		ContentHash: objectgraph.ContentHash(ogKindRun, runBody, runMetadataJSON), Body: runBody, Metadata: runMetadataJSON,
		CreatedAt: runObj.CreatedAt, UpdatedAt: now,
	}
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleReactivateRun, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: runObj.CanonicalID, Exists: true, ExpectedContentHash: runObj.ContentHash},
		{CanonicalID: eventObj.CanonicalID},
		{CanonicalID: receiptObj.CanonicalID},
	}
	objects := []objectgraph.Object{runUpdated, trajectoryUpdated, eventObj, receiptObj}
	// A pending or running run owns its agent's activation slot, as
	// projectLifecycleRun sets it. Parking the run (a planned restart's boot
	// passivation, a durable transition) cleared the slot, so the reactivation
	// restores it; without that a work-bound Research run is refused at
	// provider admission ("does not own the exact live run") on its one resume
	// and its round stays open
	// (docs/problems/research-round-stranded-by-restart-2026-11-10.md).
	if lifecycleRunOwnsActivation(run.State) {
		agentObj, agentErr := s.lifecycleGetObject(ctx, ogKindAgent, ownerID, computerID, req.AgentID)
		if agentErr != nil && !errors.Is(agentErr, ErrNotFound) {
			return types.LifecycleResult{}, agentErr
		}
		if agentErr == nil {
			agent, decodeErr := decodeLifecycleObject[types.AgentRecord](agentObj)
			if decodeErr != nil {
				return types.LifecycleResult{}, decodeErr
			}
			if previous := strings.TrimSpace(agent.ActiveRunID); previous != run.RunID {
				if previous != "" {
					// One live activation per agent: the slot's holder must have ended.
					previousObj, previousErr := s.lifecycleGetObject(ctx, ogKindRun, ownerID, computerID, previous)
					if previousErr != nil && !errors.Is(previousErr, ErrNotFound) {
						return types.LifecycleResult{}, previousErr
					}
					if previousErr == nil {
						previousRun, previousDecodeErr := decodeLifecycleObject[types.RunRecord](previousObj)
						if previousDecodeErr != nil {
							return types.LifecycleResult{}, previousDecodeErr
						}
						if lifecycleRunOwnsActivation(previousRun.State) {
							return types.LifecycleResult{}, ErrLifecycleInvalidTransition
						}
					}
				}
				agent.ActiveRunID = run.RunID
				agent.UpdatedAt = now
				agentMeta := lifecycleMetadata("agent_id", agent.AgentID, computerID, req.TrajectoryID, agent.LastReducerSeq)
				agentMeta["channel_id"] = agent.ChannelID
				updatedAgentObj, objErr := lifecycleObject(ogKindAgent, ownerID, computerID, agent.AgentID, agent, agentMeta, agentObj.CreatedAt, now)
				if objErr != nil {
					return types.LifecycleResult{}, objErr
				}
				objects = append(objects, updatedAgentObj)
				conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: agentObj.CanonicalID, Exists: true, ExpectedContentHash: agentObj.ContentHash})
			}
		}
	}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, Events: []types.LifecycleEvent{event},
	})
}

// ArchiveLifecycleArtifact records logical archival while retaining the
// document, immutable revision history, source graph, and lifecycle evidence.
func (s *Store) ArchiveLifecycleArtifact(ctx context.Context, req types.ArchiveLifecycleArtifactRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.ExpectedHeadRevisionID = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.ExpectedHeadRevisionID)
	req.Reason = strings.TrimSpace(req.Reason)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	computedDigest, digestErr := ComputeArchiveLifecycleArtifactDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	if req.ExpectedLifecycleVersion <= 0 || req.ExpectedHeadRevisionID == "" {
		return types.LifecycleResult{}, fmt.Errorf("lifecycle archive artifact: expected_lifecycle_version and expected_head_revision_id are required")
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if trajectory.LifecycleVersion != req.ExpectedLifecycleVersion {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	if trajectory.Status == types.TrajectoryLive {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
	if docID == "" {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	documentObj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	document, err := decodeLifecycleObject[types.Document](documentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if document.ArchivedAt != nil {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	// A settled trajectory whose document moved on to a continuing trajectory
	// (F1, ContinueLifecycleDocument) no longer owns the document.
	if document.CurrentRevisionID != req.ExpectedHeadRevisionID || document.TrajectoryID != req.TrajectoryID {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	headObj, err := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, document.CurrentRevisionID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	head, err := decodeLifecycleObject[types.Revision](headObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}

	now := time.Now().UTC()
	nextSeq, sequenceUpdated, sequenceCondition, sequenceErr := s.nextPostTerminalSequence(ctx, ownerID, computerID, trajectory, now)
	if sequenceErr != nil {
		return types.LifecycleResult{}, sequenceErr
	}
	document.ArchivedAt, document.UpdatedAt = &now, now
	documentMeta := lifecycleMetadata("doc_id", docID, computerID, req.TrajectoryID, nextSeq)
	documentMeta["current_revision_id"] = document.CurrentRevisionID
	documentMeta["archived_at"] = now.Format(time.RFC3339Nano)
	documentUpdated, err := lifecycleObject(ogKindTexDoc, ownerID, computerID, docID, document, documentMeta, documentObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleArtifactArchived,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		ArtifactRefs: []string{docID, document.CurrentRevisionID}, Reason: req.Reason, CreatedAt: now,
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleArchiveArtifact, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		sequenceCondition,
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
		{CanonicalID: headObj.CanonicalID, Exists: true, ExpectedContentHash: headObj.ContentHash},
		{CanonicalID: eventObj.CanonicalID},
		{CanonicalID: receiptObj.CanonicalID},
	}
	objects := []objectgraph.Object{sequenceUpdated, documentUpdated, eventObj, receiptObj}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{
		Receipt: receipt, Trajectory: trajectory, Document: &document, Revision: &head, Events: []types.LifecycleEvent{event},
	})
}

// PrepareLifecycleCancellation durably records the exact caller cancellation
// authority before any capsule revoke/destroy/inspection effect. Equal retry is
// idempotent; command, original CAS, head, or reason conflict fail closed.
func (s *Store) PrepareLifecycleCancellation(ctx context.Context, req types.CancelLifecycleRequest) (types.LifecycleCancellationIntent, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest, req.TrajectoryID = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest), strings.TrimSpace(req.TrajectoryID)
	req.ExpectedHeadRevisionID, req.Reason = strings.TrimSpace(req.ExpectedHeadRevisionID), strings.TrimSpace(req.Reason)
	if req.RequestedLifecycleVersion == 0 {
		req.RequestedLifecycleVersion = req.ExpectedLifecycleVersion
	}
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil || req.RequestedLifecycleVersion <= 0 || req.ExpectedLifecycleVersion != req.RequestedLifecycleVersion || req.ExpectedHeadRevisionID == "" || req.Reason == "" {
		return types.LifecycleCancellationIntent{}, ErrLifecycleInvalidTransition
	}
	computed, digestErr := ComputeCancelLifecycleDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computed, digestErr); err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	intentKey := req.TrajectoryID
	if existing, getErr := s.lifecycleGetObject(ctx, ogKindLifecycleCancelIntent, ownerID, computerID, intentKey); getErr == nil {
		intent, decodeErr := decodeLifecycleObject[types.LifecycleCancellationIntent](existing)
		if decodeErr != nil {
			return types.LifecycleCancellationIntent{}, decodeErr
		}
		if intent.CommandID != req.CommandID || intent.CommandDigest != req.CommandDigest || intent.RequestedLifecycleVersion != req.RequestedLifecycleVersion || intent.ExpectedHeadRevisionID != req.ExpectedHeadRevisionID || intent.Reason != req.Reason {
			return types.LifecycleCancellationIntent{}, ErrLifecycleCommandConflict
		}
		return intent, nil
	} else if !errors.Is(getErr, ErrNotFound) {
		return types.LifecycleCancellationIntent{}, getErr
	}
	snapshot, err := s.GetLifecycleSnapshot(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	if snapshot.Trajectory.Status != types.TrajectoryLive || snapshot.Trajectory.LifecycleVersion != req.RequestedLifecycleVersion || snapshot.HeadRevision.RevisionID != req.ExpectedHeadRevisionID {
		return types.LifecycleCancellationIntent{}, ErrConcurrentStateChange
	}
	now := time.Now().UTC()
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	if trajectory.Status != types.TrajectoryLive || trajectory.LifecycleVersion != req.RequestedLifecycleVersion {
		return types.LifecycleCancellationIntent{}, ErrConcurrentStateChange
	}
	seq := trajectory.ReducerSeq + 1
	intent := types.LifecycleCancellationIntent{OwnerID: ownerID, ComputerID: computerID, TrajectoryID: req.TrajectoryID,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest, RequestedLifecycleVersion: req.RequestedLifecycleVersion,
		ExpectedHeadRevisionID: req.ExpectedHeadRevisionID, Reason: req.Reason, CreatedAt: now}
	intentObj, err := lifecycleObject(ogKindLifecycleCancelIntent, ownerID, computerID, intentKey, intent,
		lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, seq), now, now)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	intentCommandID := req.CommandID + ":intent"
	intentCommandDigest, err := lifecycleDigest(struct {
		Domain, CancelCommandID, CancelCommandDigest string
	}{Domain: "choir.lifecycle.cancel-intent/v1", CancelCommandID: req.CommandID, CancelCommandDigest: req.CommandDigest})
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	event := types.LifecycleEvent{EventID: intentCommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleTrajectoryCancellationRequested,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: seq, CommandID: intentCommandID,
		CommandDigest: intentCommandDigest, ArtifactRefs: []string{intentObj.CanonicalID}, Reason: req.Reason, CreatedAt: now}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event,
		lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, seq), now, now)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = seq, trajectory.LifecycleVersion+1, now
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory,
		lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, seq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID,
		intentCommandID, intentCommandDigest, types.LifecyclePrepareCancelTrajectory, seq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: intentObj.CanonicalID}, {CanonicalID: eventObj.CanonicalID}, {CanonicalID: receiptObj.CanonicalID},
	}
	_, err = s.commitLifecycleTransition(ctx, ownerID, computerID, intentCommandID, intentCommandDigest, conditions,
		[]objectgraph.Object{trajectoryUpdated, intentObj, eventObj, receiptObj},
		types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, Events: []types.LifecycleEvent{event}})
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	return intent, nil
}

func (s *Store) GetLifecycleCancellationIntent(ctx context.Context, ownerID, computerID, trajectoryID string) (types.LifecycleCancellationIntent, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindLifecycleCancelIntent, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(trajectoryID))
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	intent, err := decodeLifecycleObject[types.LifecycleCancellationIntent](obj)
	if err != nil {
		return types.LifecycleCancellationIntent{}, err
	}
	return intent, nil
}

// item, and every pending update in the same reducer transition.
func (s *Store) CancelLifecycleTrajectory(ctx context.Context, req types.CancelLifecycleRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	req.TrajectoryID, req.Reason = strings.TrimSpace(req.TrajectoryID), strings.TrimSpace(req.Reason)
	if err := validateLifecycleCommand(req.CommandID, req.CommandDigest, req.TrajectoryID); err != nil {
		return types.LifecycleResult{}, err
	}
	req.ExpectedHeadRevisionID = strings.TrimSpace(req.ExpectedHeadRevisionID)
	computedDigest, digestErr := ComputeCancelLifecycleDigest(req)
	if req.ExpectedLifecycleVersion <= 0 || req.ExpectedHeadRevisionID == "" {
		return types.LifecycleResult{}, fmt.Errorf("cancel lifecycle: expected lifecycle version and head revision are required")
	}
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, req.TrajectoryID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	if req.RequestedLifecycleVersion > 0 {
		intentObj, intentErr := s.lifecycleGetObject(ctx, ogKindLifecycleCancelIntent, ownerID, computerID, req.TrajectoryID)
		if intentErr != nil {
			return types.LifecycleResult{}, ErrLifecycleInvalidTransition
		}
		intent, decodeErr := decodeLifecycleObject[types.LifecycleCancellationIntent](intentObj)
		if decodeErr != nil || intent.CommandID != req.CommandID || intent.CommandDigest != req.CommandDigest ||
			intent.RequestedLifecycleVersion != req.RequestedLifecycleVersion || intent.ExpectedHeadRevisionID != req.ExpectedHeadRevisionID || intent.Reason != req.Reason {
			return types.LifecycleResult{}, ErrLifecycleCommandConflict
		}
	}
	if !trajectoryMayMoveTo(trajectory.Status, types.TrajectoryCancelled) {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	docID := strings.TrimSpace(trajectory.SubjectRefs["doc_id"])
	if docID == "" {
		return types.LifecycleResult{}, ErrLifecycleInvalidTransition
	}
	documentObj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	document, err := decodeLifecycleObject[types.Document](documentObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	headObj, err := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, document.CurrentRevisionID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	head, err := decodeLifecycleObject[types.Revision](headObj)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	now := time.Now().UTC()
	nextSeq := trajectory.ReducerSeq + 1
	if trajectory.LifecycleVersion != req.ExpectedLifecycleVersion || document.CurrentRevisionID != req.ExpectedHeadRevisionID {
		return types.LifecycleResult{}, ErrConcurrentStateChange
	}
	cancelledAt := now
	trajectory.Status, trajectory.CancelledAt = types.TrajectoryCancelled, &cancelledAt
	trajectory.TerminalArtifactHeadRef = document.CurrentRevisionID
	trajectory.ReducerSeq, trajectory.LifecycleVersion, trajectory.UpdatedAt = nextSeq, trajectory.LifecycleVersion+1, now
	trajectoryUpdated, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, req.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", req.TrajectoryID, computerID, req.TrajectoryID, nextSeq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash},
		{CanonicalID: documentObj.CanonicalID, Exists: true, ExpectedContentHash: documentObj.ContentHash},
		{CanonicalID: headObj.CanonicalID, Exists: true, ExpectedContentHash: headObj.ContentHash},
	}
	objects := []objectgraph.Object{trajectoryUpdated}

	workObjs, err := s.lifecycleTransitionObjects(ctx, ogKindWorkItem, req.TrajectoryID, ownerID, computerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	for _, obj := range workObjs {
		work, decodeErr := decodeLifecycleObject[types.WorkItemRecord](obj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash})
		if workItemTerminal(work.Status) {
			continue
		}
		work.Status, work.Reason = types.WorkItemCancelled, strings.TrimSpace(req.Reason)
		work.LifecycleVersion, work.LastReducerSeq, work.UpdatedAt = work.LifecycleVersion+1, nextSeq, now
		updated, buildErr := lifecycleObject(ogKindWorkItem, ownerID, computerID, work.WorkItemID, work, lifecycleMetadata("work_item_id", work.WorkItemID, computerID, req.TrajectoryID, nextSeq), obj.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		objects = append(objects, updated)
	}
	updateObjs, err := s.lifecycleTransitionObjects(ctx, ogKindWorkerUpdate, req.TrajectoryID, ownerID, computerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	for _, obj := range updateObjs {
		update, decodeErr := decodeLifecycleObject[types.CoagentSourcePacket](obj)
		if decodeErr != nil {
			return types.LifecycleResult{}, decodeErr
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash})
		if update.Disposition != "" && update.Disposition != types.UpdatePending {
			continue
		}
		update.Disposition, update.DispositionReason = types.UpdateCancelled, strings.TrimSpace(req.Reason)
		update.DispositionRef = lifecycleTerminalTrajectoryRef(req.TrajectoryID)
		update.LifecycleVersion, update.ReducerSeq = update.LifecycleVersion+1, nextSeq
		meta := lifecycleMetadata("update_id", update.UpdateID, computerID, req.TrajectoryID, nextSeq)
		meta["producer_update_id"] = update.ProducerUpdateID
		key := req.TrajectoryID + "\x00" + update.TargetAgentID + "\x00" + update.AgentID + "\x00" + update.ProducerUpdateID
		updated, buildErr := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, key, update, meta, obj.CreatedAt, now)
		if buildErr != nil {
			return types.LifecycleResult{}, buildErr
		}
		objects = append(objects, updated)
	}
	event := types.LifecycleEvent{
		EventID: req.CommandID + ":1", OwnerID: ownerID, ComputerID: computerID,
		TrajectoryID: req.TrajectoryID, Kind: types.LifecycleTrajectoryCancelled,
		ReducerVersion: types.LifecycleReducerVersion, ReducerSeq: nextSeq,
		CommandID: req.CommandID, CommandDigest: req.CommandDigest,
		Reason: strings.TrimSpace(req.Reason), CreatedAt: now,
		ArtifactRefs: []string{document.DocID, document.CurrentRevisionID},
	}
	eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, req.TrajectoryID, nextSeq), now, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, req.TrajectoryID, req.CommandID, req.CommandDigest, types.LifecycleCancelTrajectory, nextSeq, []objectgraph.Object{eventObj})
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: eventObj.CanonicalID}, objectgraph.ObjectCondition{CanonicalID: receiptObj.CanonicalID})
	objects = append(objects, eventObj, receiptObj)
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, types.LifecycleResult{Receipt: receipt, Trajectory: trajectory, Document: &document, Revision: &head, Events: []types.LifecycleEvent{event}})
}

func (s *Store) ListPendingProducerReports(ctx context.Context, ownerID, computerID, requestedByAgentID string) ([]types.CoagentSourcePacket, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	targetAgentID := deskmanifest.AdmitterInbox(ownerID)
	updates, err := s.ListAllPendingLifecycleUpdates(ctx, ownerID, computerID, targetAgentID)
	if err != nil {
		return nil, err
	}
	var out []types.CoagentSourcePacket
	for _, u := range updates {
		if u.Direction != types.LifecyclePacketDirectionProducerReport &&
			u.Direction != types.LifecyclePacketDirectionDirective {
			continue
		}
		if u.Disposition != types.UpdatePending {
			continue
		}
		if u.DeliveredAt != nil || strings.TrimSpace(u.DeliveredToRunID) != "" {
			continue
		}
		if requestedByAgentID != "" && strings.TrimSpace(u.AgentID) != strings.TrimSpace(requestedByAgentID) {
			continue
		}
		out = append(out, u)
	}
	return out, nil
}

// ListDeliveredPendingProducerReports returns producer reports addressed to
// the persistent Management that are still pending disposition but already
// delivered to a run — the delivered half of the storm-era residue class.
func (s *Store) ListDeliveredPendingProducerReports(ctx context.Context, ownerID, computerID, requestedByAgentID string) ([]types.CoagentSourcePacket, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	targetAgentID := deskmanifest.AdmitterInbox(ownerID)
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("delivered producer reports: object graph not initialized")
	}
	rows, err := graph.ListJSONBodyFieldsByKindOwner(ctx, string(ogKindWorkerUpdate), ownerID, []string{
		"$.target_agent_id",
		"$.disposition",
		"$.delivered_to_loop_id",
	}, lifecycleWorkerUpdateScanCap+1)
	if err != nil {
		return nil, err
	}
	if len(rows) > lifecycleWorkerUpdateScanCap {
		return nil, fmt.Errorf("delivered producer reports: scan cap %d exceeded for owner %s", lifecycleWorkerUpdateScanCap, ownerID)
	}
	canonicalIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		if len(row.Fields) < 3 {
			continue
		}
		if strings.TrimSpace(row.Fields[0]) != targetAgentID || strings.TrimSpace(row.Fields[1]) != string(types.UpdatePending) || strings.TrimSpace(row.Fields[2]) == "" {
			continue
		}
		if id := strings.TrimSpace(row.CanonicalID); id != "" {
			canonicalIDs = append(canonicalIDs, id)
		}
	}
	var out []types.CoagentSourcePacket
	for _, id := range canonicalIDs {
		update, getErr := s.GetCoagentSourcePacket(ctx, id)
		if getErr != nil {
			if errors.Is(getErr, ErrNotFound) {
				continue
			}
			return nil, getErr
		}
		if (update.Direction != types.LifecyclePacketDirectionProducerReport &&
			update.Direction != types.LifecyclePacketDirectionDirective) ||
			update.Disposition != types.UpdatePending || strings.TrimSpace(update.DeliveredToRunID) == "" {
			continue
		}
		if requestedByAgentID != "" && strings.TrimSpace(update.AgentID) != strings.TrimSpace(requestedByAgentID) {
			continue
		}
		out = append(out, update)
	}
	return out, nil
}

// ListBoundPendingUpdatesForTarget returns pending updates already claimed by
// a delivery run for ONE target agent — the stranded-repair input for
// consume-at-commit. Producer reports and control packets both appear;
// unbound and non-pending rows never do.
func (s *Store) ListBoundPendingUpdatesForTarget(ctx context.Context, ownerID, computerID, targetAgentID string) ([]types.CoagentSourcePacket, error) {
	ownerID, computerID, err := normalizeLifecycleScope(ownerID, computerID)
	if err != nil {
		return nil, err
	}
	targetAgentID = strings.TrimSpace(targetAgentID)
	if targetAgentID == "" {
		return nil, fmt.Errorf("bound pending updates: target agent id is required")
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("bound pending updates: object graph not initialized")
	}
	rows, err := graph.ListJSONBodyFieldsByKindOwner(ctx, string(ogKindWorkerUpdate), ownerID, []string{
		"$.target_agent_id",
		"$.disposition",
		"$.delivered_to_loop_id",
	}, lifecycleWorkerUpdateScanCap+1)
	if err != nil {
		return nil, err
	}
	if len(rows) > lifecycleWorkerUpdateScanCap {
		return nil, fmt.Errorf("bound pending updates: scan cap %d exceeded for owner %s", lifecycleWorkerUpdateScanCap, ownerID)
	}
	var out []types.CoagentSourcePacket
	for _, row := range rows {
		if len(row.Fields) < 3 ||
			strings.TrimSpace(row.Fields[0]) != targetAgentID ||
			strings.TrimSpace(row.Fields[1]) != string(types.UpdatePending) ||
			strings.TrimSpace(row.Fields[2]) == "" {
			continue
		}
		update, getErr := s.GetCoagentSourcePacket(ctx, strings.TrimSpace(row.CanonicalID))
		if getErr != nil {
			if errors.Is(getErr, ErrNotFound) {
				continue
			}
			return nil, getErr
		}
		if (update.Direction != types.LifecyclePacketDirectionProducerReport &&
			update.Direction != types.LifecyclePacketDirectionControl &&
			update.Direction != types.LifecyclePacketDirectionDirective) ||
			update.Disposition != types.UpdatePending || strings.TrimSpace(update.DeliveredToRunID) == "" {
			continue
		}
		out = append(out, update)
	}
	return out, nil
}

func (s *Store) SettleLifecycleProducerReports(ctx context.Context, req types.SettleLifecycleProducerReportsRequest) (types.LifecycleResult, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID = strings.TrimSpace(req.CommandID)
	if req.CommandID == "" {
		return types.LifecycleResult{}, fmt.Errorf("settle producer reports: command_id is required")
	}
	computedDigest, digestErr := ComputeSettleLifecycleProducerReportsDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computedDigest, digestErr); err != nil {
		return types.LifecycleResult{}, err
	}
	if replay, found, replayErr := s.replayLifecycleCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
		return replay, replayErr
	}
	if len(req.ReportIDs) == 0 {
		return types.LifecycleResult{}, fmt.Errorf("settle producer reports: report_ids must not be empty")
	}
	terminalDisposition := req.TerminalDisposition
	if terminalDisposition == "" {
		terminalDisposition = types.UpdateLate
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "settled producer report as late evidence"
	}

	graph := s.ogStore
	if graph == nil {
		return types.LifecycleResult{}, fmt.Errorf("settle producer reports: object graph not initialized")
	}

	now := time.Now().UTC()
	var conditions []objectgraph.ObjectCondition
	var objects []objectgraph.Object
	var events []types.LifecycleEvent
	var eventObjs []objectgraph.Object
	var settledUpdates []types.CoagentSourcePacket

	trajectoryID := strings.TrimSpace(req.TrajectoryID)
	seenReports := make(map[string]bool)

	type reportTarget struct {
		obj    objectgraph.Object
		update types.CoagentSourcePacket
	}
	var targets []reportTarget

	for _, reportID := range req.ReportIDs {
		reportID = strings.TrimSpace(reportID)
		if reportID == "" || seenReports[reportID] {
			continue
		}
		seenReports[reportID] = true

		objs, err := s.ogListAllByMetadata(ctx, ogKindWorkerUpdate, "update_id", reportID)
		if err != nil {
			return types.LifecycleResult{}, fmt.Errorf("settle producer report %s: %w", reportID, err)
		}
		var matchedObj *objectgraph.Object
		var matchedUpdate types.CoagentSourcePacket
		for i := range objs {
			if objs[i].OwnerID != ownerID || (computerID != "" && objs[i].ComputerID != computerID) {
				continue
			}
			var u types.CoagentSourcePacket
			if err := ogDecode(objs[i], &u); err != nil {
				continue
			}
			if strings.TrimSpace(u.UpdateID) == reportID {
				matchedObj = &objs[i]
				matchedUpdate = u
				break
			}
		}
		if matchedObj == nil {
			return types.LifecycleResult{}, fmt.Errorf("settle producer report %s: %w", reportID, ErrNotFound)
		}

		if matchedUpdate.Disposition != types.UpdatePending {
			return types.LifecycleResult{}, fmt.Errorf("settle producer report %s: invalid disposition %q (want %q): %w", reportID, matchedUpdate.Disposition, types.UpdatePending, ErrLifecycleInvalidTransition)
		}
		deliveredTo := strings.TrimSpace(matchedUpdate.DeliveredToRunID)
		if deliveredTo != "" && !req.IncludeDeliveredStale {
			return types.LifecycleResult{}, fmt.Errorf("settle producer report %s: already delivered to run %q: %w", reportID, deliveredTo, ErrLifecycleInvalidTransition)
		}
		if deliveredTo != "" && req.ExcludeDeliveredToRunID != "" && deliveredTo == strings.TrimSpace(req.ExcludeDeliveredToRunID) {
			return types.LifecycleResult{}, fmt.Errorf("settle producer report %s: delivered to protected run %q: %w", reportID, deliveredTo, ErrLifecycleInvalidTransition)
		}

		if trajectoryID == "" {
			trajectoryID = strings.TrimSpace(matchedUpdate.TrajectoryID)
		}
		targets = append(targets, reportTarget{obj: *matchedObj, update: matchedUpdate})
	}

	if trajectoryID == "" {
		return types.LifecycleResult{}, fmt.Errorf("settle producer reports: trajectory_id required")
	}

	trajectoryObj, trajectory, err := s.lifecycleTrajectoryObject(ctx, ownerID, computerID, trajectoryID)
	if err != nil {
		return types.LifecycleResult{}, fmt.Errorf("settle producer reports trajectory %s: %w", trajectoryID, err)
	}

	conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: trajectoryObj.CanonicalID, Exists: true, ExpectedContentHash: trajectoryObj.ContentHash})
	seq := trajectory.ReducerSeq

	for i, target := range targets {
		seq++
		update := target.update
		update.Disposition = terminalDisposition
		update.DispositionReason = reason
		update.DispositionRef = req.CommandID
		update.LifecycleVersion++
		update.ReducerSeq = seq

		meta := lifecycleMetadata("update_id", update.UpdateID, computerID, trajectoryID, seq)
		meta["producer_update_id"] = update.ProducerUpdateID
		meta["target_agent_id"] = update.TargetAgentID
		key := update.TrajectoryID + "\x00" + update.TargetAgentID + "\x00" + update.AgentID + "\x00" + update.ProducerUpdateID
		updatedObj, err := lifecycleObject(ogKindWorkerUpdate, ownerID, computerID, key, update, meta, target.obj.CreatedAt, now)
		if err != nil {
			return types.LifecycleResult{}, err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: target.obj.CanonicalID, Exists: true, ExpectedContentHash: target.obj.ContentHash})
		objects = append(objects, updatedObj)
		settledUpdates = append(settledUpdates, update)

		event := types.LifecycleEvent{
			EventID:        req.CommandID + ":" + fmt.Sprintf("%d", i+1),
			OwnerID:        ownerID,
			ComputerID:     computerID,
			TrajectoryID:   trajectoryID,
			UpdateID:       update.UpdateID,
			Kind:           types.LifecycleUpdateLate,
			ReducerVersion: types.LifecycleReducerVersion,
			ReducerSeq:     seq,
			CommandID:      req.CommandID,
			CommandDigest:  req.CommandDigest,
			Reason:         reason,
			CreatedAt:      now,
		}
		eventObj, err := lifecycleObject(ogKindLifecycleEvent, ownerID, computerID, event.EventID, event, lifecycleMetadata("event_id", event.EventID, computerID, trajectoryID, seq), now, now)
		if err != nil {
			return types.LifecycleResult{}, err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: eventObj.CanonicalID})
		objects = append(objects, eventObj)
		events = append(events, event)
		eventObjs = append(eventObjs, eventObj)
	}

	trajectory.ReducerSeq = seq
	trajectory.LifecycleVersion++
	trajectory.UpdatedAt = now
	updatedTrajectoryObj, err := lifecycleObject(ogKindTrajectory, ownerID, computerID, trajectory.TrajectoryID, trajectory, lifecycleMetadata("trajectory_id", trajectory.TrajectoryID, computerID, trajectory.TrajectoryID, seq), trajectoryObj.CreatedAt, now)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	objects = append(objects, updatedTrajectoryObj)

	receipt, receiptObj, err := s.lifecycleTransitionReceipt(now, ownerID, computerID, trajectoryID, req.CommandID, req.CommandDigest, types.LifecycleSettleProducerReports, seq, eventObjs)
	if err != nil {
		return types.LifecycleResult{}, err
	}
	conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: receiptObj.CanonicalID})
	objects = append(objects, receiptObj)

	result := types.LifecycleResult{
		Receipt:    receipt,
		Trajectory: trajectory,
		Events:     events,
		Controls:   settledUpdates,
	}
	return s.commitLifecycleTransition(ctx, ownerID, computerID, req.CommandID, req.CommandDigest, conditions, objects, result)
}

// TerminalizeRun retries on a concurrent change to the run (MA3.5): the run object
// is shared with the label persist, which writes on every reducer commit, so a
// hash conflict here means another writer finished, not that the transition is
// wrong. Each attempt re-reads and re-checks every precondition; the retry is
// bounded and has no sleep.
func (s *Store) TerminalizeRun(ctx context.Context, req types.TerminalizeRunRequest) (types.LifecycleResult, error) {
	result, err := retryRunConflict(func() (types.LifecycleResult, error) { return s.terminalizeRunOnce(ctx, req) })
	if err == nil {
		s.noteRunTerminal(req.RunID)
	}
	return result, err
}

// ReactivateRun retries on a concurrent change to the run (MA3.5): the run object
// is shared with the label persist, which writes on every reducer commit, so a
// hash conflict here means another writer finished, not that the transition is
// wrong. Each attempt re-reads and re-checks every precondition; the retry is
// bounded and has no sleep.
func (s *Store) ReactivateRun(ctx context.Context, req types.ReactivateRunRequest) (types.LifecycleResult, error) {
	return retryRunConflict(func() (types.LifecycleResult, error) { return s.reactivateRunOnce(ctx, req) })
}

// retryRunConflict runs one attempt of a run transition until it stops
// failing with ErrConcurrentStateChange, up to runWriteAttempts.
func retryRunConflict(attempt func() (types.LifecycleResult, error)) (types.LifecycleResult, error) {
	for i := 0; i < runWriteAttempts; i++ {
		result, err := attempt()
		if !errors.Is(err, ErrConcurrentStateChange) {
			return result, err
		}
	}
	return types.LifecycleResult{}, ErrConcurrentStateChange
}

// terminalizeRunAfterRead is a test hook: it runs between terminalizeRunOnce's
// read of the run and its conditional write.
var terminalizeRunAfterRead = func() {}
