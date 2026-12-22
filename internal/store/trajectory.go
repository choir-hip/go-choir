package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// CreateTrajectoryIfAbsent durably records a trajectory, keeping the first
// record when one already exists for the ID. Minting is idempotent because
// every run on a trajectory passes through a spawn point that attempts the
// mint; only the root spawn wins.
func (s *Store) CreateTrajectoryIfAbsent(ctx context.Context, rec types.TrajectoryRecord) (types.TrajectoryRecord, error) {
	rec.TrajectoryID = strings.TrimSpace(rec.TrajectoryID)
	if rec.TrajectoryID == "" {
		return types.TrajectoryRecord{}, fmt.Errorf("create trajectory: trajectory_id is required")
	}
	if rec.OwnerID == "" {
		return types.TrajectoryRecord{}, fmt.Errorf("create trajectory: owner_id is required")
	}
	if rec.Kind == "" {
		rec.Kind = types.TrajectoryKindTask
	}
	if rec.Status == "" {
		rec.Status = types.TrajectoryLive
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()

	return s.CreateTrajectoryIfAbsentOG(ctx, rec)
}

// GetTrajectory returns the trajectory with the given ID, owner-scoped.
func (s *Store) GetTrajectory(ctx context.Context, ownerID, trajectoryID string) (types.TrajectoryRecord, error) {
	return s.GetTrajectoryOG(ctx, ownerID, trajectoryID)
}

// ListTrajectoriesByOwner returns trajectories for the owner ordered by most
// recently updated.
func (s *Store) ListTrajectoriesByOwner(ctx context.Context, ownerID string, limit int) ([]types.TrajectoryRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	return s.ListTrajectoriesByOwnerOG(ctx, ownerID, limit)
}

// UpdateTrajectoryStatus transitions a live trajectory to a terminal status.
// Repeating the stored status is idempotent; a terminal trajectory cannot be
// rewritten to a different terminal status.
func (s *Store) UpdateTrajectoryStatus(ctx context.Context, ownerID, trajectoryID string, status types.TrajectoryStatus) (types.TrajectoryRecord, error) {
	if exists, err := s.lifecycleTrajectoryExists(ctx, ownerID, trajectoryID); err != nil {
		return types.TrajectoryRecord{}, err
	} else if exists {
		return types.TrajectoryRecord{}, ErrLifecycleAuthorityRequired
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	return s.UpdateTrajectoryStatusOG(ctx, ownerID, trajectoryID, status)
}

// CancelTrajectoryAuthority atomically cancels a live trajectory and every
// open work item on it. Terminal trajectories are returned unchanged.
func (s *Store) CancelTrajectoryAuthority(ctx context.Context, ownerID, trajectoryID string) (types.TrajectoryRecord, error) {
	if exists, err := s.lifecycleTrajectoryExists(ctx, ownerID, trajectoryID); err != nil {
		return types.TrajectoryRecord{}, err
	} else if exists {
		return types.TrajectoryRecord{}, ErrLifecycleAuthorityRequired
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	return s.cancelTrajectoryAuthorityOG(ctx, ownerID, trajectoryID)
}

// UpdateTrajectorySubjectRefs merges the provided subject refs into the
// trajectory record and stamps updated_at. Empty keys or values are ignored.
// Merge patches are serialized within one Store instance so concurrent callers
// cannot drop each other's keys by overwriting the whole JSON object.
func (s *Store) UpdateTrajectorySubjectRefs(ctx context.Context, ownerID, trajectoryID string, patch map[string]string) (types.TrajectoryRecord, error) {
	if exists, err := s.lifecycleTrajectoryExists(ctx, ownerID, trajectoryID); err != nil {
		return types.TrajectoryRecord{}, err
	} else if exists {
		return types.TrajectoryRecord{}, ErrLifecycleAuthorityRequired
	}
	if len(patch) == 0 {
		return s.GetTrajectory(ctx, ownerID, trajectoryID)
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	s.jsonPatchMu.Lock()
	defer s.jsonPatchMu.Unlock()

	// Fetch the existing OG object to preserve object ID and created_at.
	obj, err := s.getTrajectoryObjectOG(ctx, ownerID, trajectoryID)
	if err != nil {
		return types.TrajectoryRecord{}, err
	}
	var rec types.TrajectoryRecord
	if err := ogDecode(obj, &rec); err != nil {
		return types.TrajectoryRecord{}, err
	}
	if rec.OwnerID != ownerID {
		return types.TrajectoryRecord{}, ErrNotFound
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
	rec.UpdatedAt = time.Now().UTC()
	return s.upsertTrajectoryOG(ctx, rec, obj)
}

// CreateWorkItem records a durable assignment on a trajectory. When a
// fingerprint is provided and an open or completed work item with the same
// (owner, trajectory, fingerprint) exists, the existing record is returned
// instead of inserting a duplicate (the ported continuation dedup).
func (s *Store) CreateWorkItem(ctx context.Context, rec types.WorkItemRecord) (types.WorkItemRecord, error) {
	if rec.OwnerID == "" {
		return types.WorkItemRecord{}, fmt.Errorf("create work item: owner_id is required")
	}
	rec.TrajectoryID = strings.TrimSpace(rec.TrajectoryID)
	if rec.TrajectoryID == "" {
		return types.WorkItemRecord{}, fmt.Errorf("create work item: trajectory_id is required")
	}
	if strings.TrimSpace(rec.Objective) == "" {
		return types.WorkItemRecord{}, fmt.Errorf("create work item: objective is required")
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()

	trajectory, err := s.GetTrajectoryOG(ctx, rec.OwnerID, rec.TrajectoryID)
	if err == nil {
		if trajectory.Status == types.TrajectorySettled || trajectory.Status == types.TrajectoryCancelled {
			return types.WorkItemRecord{}, ErrConcurrentStateChange
		}
	} else if !errors.Is(err, ErrNotFound) {
		return types.WorkItemRecord{}, err
	}

	if fingerprint := strings.TrimSpace(rec.ObjectiveFingerprint); fingerprint != "" {
		existing, ok, err := s.findWorkItemByFingerprint(ctx, rec.OwnerID, rec.TrajectoryID, fingerprint)
		if err != nil {
			return types.WorkItemRecord{}, err
		}
		if ok {
			return existing, nil
		}
	}
	if rec.WorkItemID == "" {
		rec.WorkItemID = uuid.NewString()
	}
	if rec.Status == "" {
		rec.Status = types.WorkItemOpen
	}
	if rec.Details == nil {
		rec.Details = map[string]any{}
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}

	return s.CreateWorkItemOG(ctx, rec)
}

func (s *Store) findWorkItemByFingerprint(ctx context.Context, ownerID, trajectoryID, fingerprint string) (types.WorkItemRecord, bool, error) {
	objs, err := s.ogListByMetadata(ctx, ogKindWorkItem, "objective_fingerprint", fingerprint, 100)
	if err != nil {
		return types.WorkItemRecord{}, false, err
	}
	var earliest *types.WorkItemRecord
	for i := range objs {
		var rec types.WorkItemRecord
		if err := ogDecode(objs[i], &rec); err != nil {
			return types.WorkItemRecord{}, false, err
		}
		if rec.OwnerID != ownerID || rec.TrajectoryID != trajectoryID {
			continue
		}
		if rec.Status != types.WorkItemOpen && rec.Status != types.WorkItemCompleted {
			continue
		}
		if earliest == nil || rec.CreatedAt.Before(earliest.CreatedAt) {
			recCopy := rec
			earliest = &recCopy
		}
	}
	if earliest == nil {
		return types.WorkItemRecord{}, false, nil
	}
	return *earliest, true, nil
}

// FindWorkItemByFingerprint returns the first open or completed work item
// matching the owner/trajectory fingerprint tuple.
func (s *Store) FindWorkItemByFingerprint(ctx context.Context, ownerID, trajectoryID, fingerprint string) (types.WorkItemRecord, bool, error) {
	ownerID = strings.TrimSpace(ownerID)
	trajectoryID = strings.TrimSpace(trajectoryID)
	fingerprint = strings.TrimSpace(fingerprint)
	if ownerID == "" || trajectoryID == "" || fingerprint == "" {
		return types.WorkItemRecord{}, false, nil
	}
	return s.findWorkItemByFingerprint(ctx, ownerID, trajectoryID, fingerprint)
}

// GetWorkItem returns the work item with the given ID, owner-scoped.
func (s *Store) GetWorkItem(ctx context.Context, ownerID, workItemID string) (types.WorkItemRecord, error) {
	return s.GetWorkItemOG(ctx, ownerID, workItemID)
}

// ListWorkItemsByTrajectory returns the trajectory's work items, optionally
// filtered to open ones (the open-obligations query: "what is this
// trajectory waiting on?").
func (s *Store) ListWorkItemsByTrajectory(ctx context.Context, ownerID, trajectoryID string, openOnly bool) ([]types.WorkItemRecord, error) {
	return s.ListWorkItemsByTrajectoryOG(ctx, ownerID, trajectoryID, openOnly)
}

// ListOpenWorkItemsByKind returns open work items whose details.kind matches
// kind, oldest first. A non-positive limit returns every matching marker.
// Missing trajectory rows do not hide orphaned durable recovery markers.
func (s *Store) ListOpenWorkItemsByKind(ctx context.Context, kind string, limit int) ([]types.WorkItemRecord, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return nil, nil
	}
	return s.ListOpenWorkItemsByKindOG(ctx, kind, limit)
}

// ListOpenAssignedWorkItems returns open work items on live trajectories that
// already name the durable agent responsible for processing them. This is the
// boot-recovery query for cold actors whose update_coagent backlog is empty but
// whose trajectory still has assigned work.
// A zero limit returns every eligible item via bounded storage pages; callers
// may impose a positive result cap without imposing a scan cap.
func (s *Store) ListOpenAssignedWorkItems(ctx context.Context, limit int) ([]types.WorkItemRecord, error) {
	if limit < 0 {
		return nil, fmt.Errorf("list open assigned work items: limit must not be negative")
	}
	graph := s.ogReader()
	if graph == nil {
		return nil, fmt.Errorf("list open assigned work items: object graph not initialized")
	}
	const pageSize = 1000
	var candidates []types.WorkItemRecord
	trajectoryStatus := make(map[string]types.TrajectoryStatus)
	after := ""
	for {
		objs, err := graph.ListObjectsPage(ctx, string(ogKindWorkItem), after, pageSize)
		if err != nil {
			return nil, fmt.Errorf("list open assigned work items: %w", err)
		}
		for _, obj := range objs {
			var rec types.WorkItemRecord
			if err := ogDecode(obj, &rec); err != nil {
				return nil, err
			}
			if rec.Status != types.WorkItemOpen || strings.TrimSpace(rec.AssignedAgentID) == "" {
				continue
			}
			key := rec.OwnerID + "\x00" + rec.TrajectoryID
			status, found := trajectoryStatus[key]
			if !found {
				traj, getErr := s.GetTrajectoryOG(ctx, rec.OwnerID, rec.TrajectoryID)
				if getErr != nil {
					trajectoryStatus[key] = ""
					continue
				}
				status = traj.Status
				trajectoryStatus[key] = status
			}
			if status == types.TrajectoryLive {
				candidates = append(candidates, rec)
			}
		}
		if len(objs) < pageSize {
			break
		}
		after = objs[len(objs)-1].CanonicalID
	}
	// Sort by updated_at ASC, created_at ASC, work_item_id ASC.
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].UpdatedAt.Equal(candidates[j].UpdatedAt) {
			return candidates[i].UpdatedAt.Before(candidates[j].UpdatedAt)
		}
		if !candidates[i].CreatedAt.Equal(candidates[j].CreatedAt) {
			return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
		}
		return candidates[i].WorkItemID < candidates[j].WorkItemID
	})
	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates, nil
}

// UpdateWorkItemStatus transitions an open work item to a terminal status.
// Repeating the stored status is idempotent; a terminal work item cannot be
// rewritten to the other terminal status.
func (s *Store) UpdateWorkItemStatus(ctx context.Context, ownerID, workItemID string, status types.WorkItemStatus) (types.WorkItemRecord, error) {
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	return s.UpdateWorkItemStatusOG(ctx, ownerID, workItemID, status)
}

// UpdateWorkItemDetails merges the provided details into the work item and
// stamps updated_at. Empty string keys or nil values are ignored.
// Merge patches are serialized within one Store instance so concurrent callers
// cannot drop each other's keys by overwriting the whole JSON object.
func (s *Store) UpdateWorkItemDetails(ctx context.Context, ownerID, workItemID string, patch map[string]any) (types.WorkItemRecord, error) {
	if len(patch) == 0 {
		return s.GetWorkItem(ctx, ownerID, workItemID)
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	s.jsonPatchMu.Lock()
	defer s.jsonPatchMu.Unlock()

	rec, err := s.GetWorkItemOG(ctx, ownerID, workItemID)
	if err != nil {
		return types.WorkItemRecord{}, err
	}
	if rec.Details == nil {
		rec.Details = map[string]any{}
	}
	changed := false
	for key, value := range patch {
		key = strings.TrimSpace(key)
		if key == "" || value == nil {
			continue
		}
		if existing, ok := rec.Details[key]; ok {
			existingJSON, existingErr := marshalJSON(existing)
			valueJSON, valueErr := marshalJSON(value)
			if existingErr == nil && valueErr == nil && string(existingJSON) == string(valueJSON) {
				continue
			}
		}
		rec.Details[key] = value
		changed = true
	}
	if !changed {
		return rec, nil
	}
	rec.UpdatedAt = time.Now().UTC()
	// Upsert back to OG.
	if _, err := s.CreateWorkItemOG(ctx, rec); err != nil {
		return types.WorkItemRecord{}, fmt.Errorf("update work item details: %w", err)
	}
	return s.GetWorkItemOG(ctx, ownerID, workItemID)
}

// SettleTrajectoryIfIdle settles a live legacy trajectory only if, under the
// trajectory lock, it has no open work item, no pending worker update and no
// non-terminal run. It reports whether it settled. The caller's earlier reads
// are not trusted: work that landed after them keeps the row live.
func (s *Store) SettleTrajectoryIfIdle(ctx context.Context, ownerID, trajectoryID string) (bool, error) {
	if exists, err := s.lifecycleTrajectoryExists(ctx, ownerID, trajectoryID); err != nil {
		return false, err
	} else if exists {
		return false, ErrLifecycleAuthorityRequired
	}
	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	rec, err := s.GetTrajectoryOG(ctx, ownerID, trajectoryID)
	if err != nil {
		return false, err
	}
	if rec.Status != types.TrajectoryLive {
		return false, nil
	}
	open, err := s.ListWorkItemsByTrajectoryOG(ctx, ownerID, trajectoryID, true)
	if err != nil || len(open) > 0 {
		return false, err
	}
	pending, err := s.CountPendingWorkerUpdatesByTrajectory(ctx, ownerID, trajectoryID)
	if err != nil || pending > 0 {
		return false, err
	}
	runs, err := s.ListNonTerminalRunsByTrajectory(ctx, ownerID, trajectoryID, 1)
	if err != nil || len(runs) > 0 {
		return false, err
	}
	if _, err := s.UpdateTrajectoryStatusOG(ctx, ownerID, trajectoryID, types.TrajectorySettled); err != nil {
		return false, err
	}
	return true, nil
}
