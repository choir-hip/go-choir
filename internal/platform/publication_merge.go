package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Reversible duplicate-story merge. A duplicate Autopaper publication is
// marked state "merged" on its choir.publication object, naming the surviving
// publication and route. It leaves the front list and related stories at once
// (both read state == "published"), keeps every published version and
// immutable manifest intact, and its old route still resolves its immutable
// version history with merged_into / merged_into_route / canonical_route so
// links never break. Unmerge restores state "published" and clears the merge
// fields exactly.

// Internal corpusd routes the proxy's operator-only merge endpoints call.
const (
	PublicationMergeInternalPath   = "/internal/platform/publications/merge"
	PublicationUnmergeInternalPath = "/internal/platform/publications/unmerge"
)

// ErrPublicationMergeRefused marks a merge or unmerge the service refuses.
var ErrPublicationMergeRefused = errors.New("publication merge refused")

// MergeDuplicateRequest names the duplicate publication to fold into the
// surviving canonical publication.
type MergeDuplicateRequest struct {
	DuplicatePublicationID string `json:"duplicate_publication_id"`
	SurvivorPublicationID  string `json:"survivor_publication_id"`
	Reason                 string `json:"reason"`
	ActorID                string `json:"actor_id,omitempty"`
}

// Validate checks the request's shape. The proxy runs it before forwarding;
// the service runs it again.
func (req MergeDuplicateRequest) Validate() error {
	req = req.normalized()
	if req.DuplicatePublicationID == "" || req.SurvivorPublicationID == "" {
		return fmt.Errorf("%w: duplicate_publication_id and survivor_publication_id are required", ErrPublicationMergeRefused)
	}
	if req.DuplicatePublicationID == req.SurvivorPublicationID {
		return fmt.Errorf("%w: a publication cannot be merged into itself", ErrPublicationMergeRefused)
	}
	if req.Reason == "" {
		return fmt.Errorf("%w: a merge names its reason", ErrPublicationMergeRefused)
	}
	if len(req.Reason) > 2000 {
		return fmt.Errorf("%w: reason is at most 2000 bytes", ErrPublicationMergeRefused)
	}
	return nil
}

func (req MergeDuplicateRequest) normalized() MergeDuplicateRequest {
	return MergeDuplicateRequest{
		DuplicatePublicationID: strings.TrimSpace(req.DuplicatePublicationID),
		SurvivorPublicationID:  strings.TrimSpace(req.SurvivorPublicationID),
		Reason:                 strings.TrimSpace(req.Reason),
		ActorID:                strings.TrimSpace(req.ActorID),
	}
}

// UnmergeDuplicateRequest names a merged duplicate publication to restore.
type UnmergeDuplicateRequest struct {
	DuplicatePublicationID string `json:"duplicate_publication_id"`
	Reason                 string `json:"reason,omitempty"`
	ActorID                string `json:"actor_id,omitempty"`
}

// Validate checks the request's shape.
func (req UnmergeDuplicateRequest) Validate() error {
	req = req.normalized()
	if req.DuplicatePublicationID == "" {
		return fmt.Errorf("%w: duplicate_publication_id is required", ErrPublicationMergeRefused)
	}
	if len(req.Reason) > 2000 {
		return fmt.Errorf("%w: reason is at most 2000 bytes", ErrPublicationMergeRefused)
	}
	return nil
}

func (req UnmergeDuplicateRequest) normalized() UnmergeDuplicateRequest {
	return UnmergeDuplicateRequest{
		DuplicatePublicationID: strings.TrimSpace(req.DuplicatePublicationID),
		Reason:                 strings.TrimSpace(req.Reason),
		ActorID:                strings.TrimSpace(req.ActorID),
	}
}

// MergeDuplicateResponse is the auditable result of a merge or unmerge.
type MergeDuplicateResponse struct {
	DuplicatePublicationID string `json:"duplicate_publication_id"`
	DuplicateRoutePath     string `json:"duplicate_route_path,omitempty"`
	SurvivorPublicationID  string `json:"survivor_publication_id,omitempty"`
	SurvivorRoutePath      string `json:"survivor_route_path,omitempty"`
	State                  string `json:"state"`
	MergedInto             string `json:"merged_into,omitempty"`
	MergedIntoRoute        string `json:"merged_into_route,omitempty"`
	MergedReason           string `json:"merged_reason,omitempty"`
	MergedAt               string `json:"merged_at,omitempty"`
	MergedBy               string `json:"merged_by,omitempty"`
	PriorState             string `json:"prior_state,omitempty"`
	Replayed               bool   `json:"replayed,omitempty"`
}

func (s *Service) findPublicationByID(ctx context.Context, og *ObjectGraphStore, rawID string) (objectgraph.Object, frontPublicationMeta, error) {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("%w: publication id is required", ErrPublicationNotFound)
	}
	found, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.publication_id", id, 1)
	if err != nil {
		return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("publication merge: find %s: %w", id, err)
	}
	var obj objectgraph.Object
	if len(found) > 0 {
		obj = found[0]
	} else if strings.HasPrefix(id, "choir.publication:") {
		obj, err = og.GetObject(ctx, id)
		if err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("%w: %s", ErrPublicationNotFound, id)
			}
			return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("publication merge: get %s: %w", id, err)
		}
	} else {
		return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("%w: %s", ErrPublicationNotFound, id)
	}
	if string(obj.ObjectKind) != "choir.publication" {
		return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("%w: %s is not a publication", ErrPublicationNotFound, id)
	}
	var meta frontPublicationMeta
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		return objectgraph.Object{}, frontPublicationMeta{}, fmt.Errorf("%w: publication %s metadata: %v", ErrPublicationMergeRefused, id, err)
	}
	return obj, meta, nil
}

// publicationIDOf prefers the publication's own stable id over the caller's
// spelling.
func publicationIDOf(meta frontPublicationMeta, fallback string) string {
	if id := strings.TrimSpace(meta.PublicationID); id != "" {
		return id
	}
	return strings.TrimSpace(fallback)
}

// samePublicationOwner accepts two publications of the same owner, or two
// publications that are both explicitly platform paper stories (the
// Autopaper owner allowlist when set).
func (s *Service) samePublicationOwner(objA, objB objectgraph.Object, metaA, metaB frontPublicationMeta) bool {
	ownerA := strings.TrimSpace(firstNonEmpty(metaA.OwnerID, objA.OwnerID))
	ownerB := strings.TrimSpace(firstNonEmpty(metaB.OwnerID, objB.OwnerID))
	if ownerA != "" && ownerA == ownerB {
		return true
	}
	if !s.isAutopaperStory(metaA) || !s.isAutopaperStory(metaB) {
		return false
	}
	s.frontMu.RLock()
	defer s.frontMu.RUnlock()
	return s.autopaperOwners != nil && s.autopaperOwners[ownerA] && s.autopaperOwners[ownerB]
}

// MergeDuplicatePublication folds duplicatePublicationID into
// survivorPublicationID. It is idempotent for a duplicate already merged into
// the same survivor, refuses cycles and chains, and writes the merge metadata
// on the duplicate publication only; every version and manifest stays intact.
func (s *Service) MergeDuplicatePublication(ctx context.Context, req MergeDuplicateRequest) (*MergeDuplicateResponse, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	req = req.normalized()
	if err := req.Validate(); err != nil {
		return nil, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	dupObj, dupMeta, err := s.findPublicationByID(ctx, og, req.DuplicatePublicationID)
	if err != nil {
		return nil, err
	}
	survivorObj, survivorMeta, err := s.findPublicationByID(ctx, og, req.SurvivorPublicationID)
	if err != nil {
		return nil, err
	}
	dupID := publicationIDOf(dupMeta, req.DuplicatePublicationID)
	survivorID := publicationIDOf(survivorMeta, req.SurvivorPublicationID)
	if dupID == survivorID {
		return nil, fmt.Errorf("%w: a publication cannot be merged into itself", ErrPublicationMergeRefused)
	}
	if dupObj.Tombstone || survivorObj.Tombstone {
		return nil, fmt.Errorf("%w: tombstoned publications cannot be merged", ErrPublicationMergeRefused)
	}
	if !s.isAutopaperStory(dupMeta) || !s.isAutopaperStory(survivorMeta) {
		return nil, fmt.Errorf("%w: both publications must be Autopaper stories", ErrPublicationMergeRefused)
	}
	if !s.samePublicationOwner(dupObj, survivorObj, dupMeta, survivorMeta) {
		return nil, fmt.Errorf("%w: duplicate and survivor must belong to the same owner or both be platform paper stories", ErrPublicationMergeRefused)
	}
	if strings.TrimSpace(dupMeta.State) == "merged" {
		if strings.TrimSpace(dupMeta.MergedInto) == survivorID {
			return mergeDuplicateResponse(dupMeta, survivorMeta, true), nil
		}
		return nil, fmt.Errorf("%w: publication %s is already merged into %s", ErrPublicationMergeRefused, dupID, strings.TrimSpace(dupMeta.MergedInto))
	}
	if strings.TrimSpace(dupMeta.State) != "published" {
		return nil, fmt.Errorf("%w: duplicate publication %s is %q, not published", ErrPublicationMergeRefused, dupID, dupMeta.State)
	}
	if strings.TrimSpace(survivorMeta.State) != "published" || strings.TrimSpace(survivorMeta.MergedInto) != "" {
		return nil, fmt.Errorf("%w: survivor publication %s is %q, not published (a merged publication cannot be a survivor; unmerge or pick its survivor)", ErrPublicationMergeRefused, survivorID, survivorMeta.State)
	}
	if strings.TrimSpace(survivorMeta.RoutePath) == "" {
		return nil, fmt.Errorf("%w: survivor publication %s has no route", ErrPublicationMergeRefused, survivorID)
	}
	// Refuse chains: if another publication is already merged into the
	// duplicate, merging the duplicate away would leave a chain.
	if targets, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.merged_into", dupID, 1); err != nil {
		return nil, fmt.Errorf("publication merge: check chains of %s: %w", dupID, err)
	} else if len(targets) > 0 {
		return nil, fmt.Errorf("%w: publication %s is the survivor of %s and cannot itself be merged into %s", ErrPublicationMergeRefused, dupID, targets[0].CanonicalID, survivorID)
	}
	now := time.Now().UTC()
	var metadata map[string]any
	if err := json.Unmarshal(dupObj.Metadata, &metadata); err != nil {
		return nil, fmt.Errorf("%w: decode publication %s metadata: %v", ErrPublicationMergeRefused, dupID, err)
	}
	survivorRoute := normalizePublicationRoutePath(survivorMeta.RoutePath)
	metadata["state"] = "merged"
	metadata["merged_into"] = survivorID
	metadata["merged_into_route"] = survivorRoute
	metadata["merged_reason"] = req.Reason
	metadata["merged_at"] = now.Format(time.RFC3339Nano)
	metadata["merged_by"] = req.ActorID
	metadata["prior_state"] = "published"
	updated, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("publication merge: marshal metadata: %w", err)
	}
	// Preserve the publication row's og_objects.updated_at so unmerge restores
	// its exact position in the front-page keyset order.
	dupObj.Metadata = json.RawMessage(updated)
	if err := og.PutObject(ctx, dupObj); err != nil {
		return nil, fmt.Errorf("publication merge: write %s: %w", dupID, err)
	}
	s.invalidatePublishedPiece(dupObj.CanonicalID)
	log.Printf("corpusd: merged publication %s into %s by %s: %s", dupID, survivorID, req.ActorID, req.Reason)
	return mergeDuplicateResponse(frontPublicationMeta{
		PublicationID: dupID, State: "merged", RoutePath: dupMeta.RoutePath,
		MergedInto: survivorID, MergedIntoRoute: survivorRoute, MergedReason: req.Reason,
		MergedAt: metadata["merged_at"].(string), MergedBy: req.ActorID, PriorState: "published",
	}, frontPublicationMeta{PublicationID: survivorID, RoutePath: survivorRoute}, false), nil
}

func mergeDuplicateResponse(dup, survivor frontPublicationMeta, replayed bool) *MergeDuplicateResponse {
	return &MergeDuplicateResponse{
		DuplicatePublicationID: publicationIDOf(dup, ""),
		DuplicateRoutePath:     normalizePublicationRoutePath(dup.RoutePath),
		SurvivorPublicationID:  firstNonEmpty(dup.MergedInto, publicationIDOf(survivor, "")),
		SurvivorRoutePath:      firstNonEmpty(dup.MergedIntoRoute, normalizePublicationRoutePath(survivor.RoutePath)),
		State:                  firstNonEmpty(dup.State, "merged"),
		MergedInto:             dup.MergedInto,
		MergedIntoRoute:        dup.MergedIntoRoute,
		MergedReason:           dup.MergedReason,
		MergedAt:               dup.MergedAt,
		MergedBy:               dup.MergedBy,
		PriorState:             dup.PriorState,
		Replayed:               replayed,
	}
}

// UnmergeDuplicatePublication restores a merged duplicate to published and
// clears its merge fields. Calling it on an already published publication is
// an idempotent replay.
func (s *Service) UnmergeDuplicatePublication(ctx context.Context, req UnmergeDuplicateRequest) (*MergeDuplicateResponse, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	req = req.normalized()
	if err := req.Validate(); err != nil {
		return nil, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	obj, meta, err := s.findPublicationByID(ctx, og, req.DuplicatePublicationID)
	if err != nil {
		return nil, err
	}
	if obj.Tombstone {
		return nil, fmt.Errorf("%w: tombstoned publication cannot be unmerged", ErrPublicationMergeRefused)
	}
	id := publicationIDOf(meta, req.DuplicatePublicationID)
	if strings.TrimSpace(meta.State) == "published" && strings.TrimSpace(meta.MergedInto) == "" {
		return &MergeDuplicateResponse{
			DuplicatePublicationID: id, DuplicateRoutePath: normalizePublicationRoutePath(meta.RoutePath),
			State: "published", Replayed: true,
		}, nil
	}
	if strings.TrimSpace(meta.State) != "merged" {
		return nil, fmt.Errorf("%w: publication %s is %q, not merged", ErrPublicationMergeRefused, id, meta.State)
	}
	prev := mergeDuplicateResponse(meta, frontPublicationMeta{}, false)
	var metadata map[string]any
	if err := json.Unmarshal(obj.Metadata, &metadata); err != nil {
		return nil, fmt.Errorf("%w: decode publication %s metadata: %v", ErrPublicationMergeRefused, id, err)
	}
	metadata["state"] = "published"
	delete(metadata, "merged_into")
	delete(metadata, "merged_into_route")
	delete(metadata, "merged_reason")
	delete(metadata, "merged_at")
	delete(metadata, "merged_by")
	delete(metadata, "prior_state")
	updated, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("publication unmerge: marshal metadata: %w", err)
	}
	// Preserve og_objects.updated_at so the story returns at its original
	// front-page position with matching front_updated_at.
	obj.Metadata = json.RawMessage(updated)
	if err := og.PutObject(ctx, obj); err != nil {
		return nil, fmt.Errorf("publication unmerge: write %s: %w", id, err)
	}
	s.invalidatePublishedPiece(obj.CanonicalID)
	log.Printf("corpusd: unmerged publication %s (was merged into %s) by %s: %s", id, prev.MergedInto, req.ActorID, req.Reason)
	prev.State = "published"
	prev.MergedInto = ""
	prev.MergedIntoRoute = ""
	prev.MergedReason = ""
	prev.MergedAt = ""
	prev.MergedBy = ""
	prev.PriorState = ""
	return prev, nil
}
