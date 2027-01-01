package worldmachine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Scope identifies the owner and computer scope within an objectgraph.Store.
type Scope struct {
	OwnerID    string
	ComputerID string
}

// Store is the append-once hypergraph storage layer backed directly by an
// objectgraph.Store via objectgraph.ScopedBackend (MemoryStore, guest SQLStore,
// or corpus ObjectGraphStore).
type Store struct {
	mu      sync.Mutex
	backend *objectgraph.ScopedBackend
	scope   Scope
	cache   *SnapshotCache
}

var allWorldMachineKinds = []objectgraph.ObjectKind{
	KindEntity, KindSource, KindEvent, KindBacking, KindCitation, KindSettlement,
}

// NewStore creates a world-machine store backed by og under scope.
func NewStore(og objectgraph.Store, scope Scope) *Store {
	return NewStoreReadWrite(og, og, scope, nil)
}

// NewStoreReadWrite creates a world-machine store whose reads use readStore
// and whose conditional commits use writeStore, optionally sharing cache
// across Store handles of the same scope.
func NewStoreReadWrite(readStore, writeStore objectgraph.Store, scope Scope, cache *SnapshotCache) *Store {
	var backend *objectgraph.ScopedBackend
	if readStore != nil || writeStore != nil {
		backend = objectgraph.NewScopedBackendReadWrite(readStore, writeStore)
	}
	return &Store{
		backend: backend,
		scope:   Scope{OwnerID: strings.TrimSpace(scope.OwnerID), ComputerID: strings.TrimSpace(scope.ComputerID)},
		cache:   cache,
	}
}

// Scope returns the owner and computer bound to this handle.
func (s *Store) Scope() Scope { return s.scope }

func (s *Store) checkReady() error {
	if s == nil || s.backend == nil {
		return fmt.Errorf("%w: nil objectgraph store", ErrInvalidInput)
	}
	if s.scope.OwnerID == "" || s.scope.ComputerID == "" {
		return fmt.Errorf("%w: scope owner_id and computer_id are required", ErrInvalidInput)
	}
	return nil
}

func (s *Store) canonicalID(kind objectgraph.ObjectKind, logicalID string) (string, error) {
	key := s.scope.ComputerID + ":" + logicalID
	return objectgraph.BuildCanonicalID(kind, s.scope.OwnerID, objectgraph.StableSuffixFromKey(key))
}

func (s *Store) marshalObject(kind objectgraph.ObjectKind, logicalID string, value any, meta map[string]any, at time.Time) (objectgraph.Object, error) {
	cid, err := s.canonicalID(kind, logicalID)
	if err != nil {
		return objectgraph.Object{}, fmt.Errorf("%w: canonical id for %s/%s: %v", ErrInvalidInput, kind, logicalID, err)
	}
	body, err := json.Marshal(value)
	if err != nil {
		return objectgraph.Object{}, fmt.Errorf("marshal %s %s: %w", kind, logicalID, err)
	}
	if meta == nil {
		meta = map[string]any{}
	}
	meta["wm_id"] = logicalID
	normMeta, err := objectgraph.NormalizeMetadata(meta)
	if err != nil {
		return objectgraph.Object{}, fmt.Errorf("normalize metadata %s %s: %w", kind, logicalID, err)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	ch := objectgraph.ContentHash(kind, body, normMeta)
	return objectgraph.Object{
		CanonicalID: cid,
		ObjectKind:  kind,
		OwnerID:     s.scope.OwnerID,
		ComputerID:  s.scope.ComputerID,
		ContentHash: ch,
		Body:        body,
		Metadata:    normMeta,
		CreatedAt:   at,
		UpdatedAt:   at,
	}, nil
}

func makeEdge(fromID, toID string, kind objectgraph.EdgeKind, meta map[string]any, at time.Time, tombstone bool) (objectgraph.Edge, error) {
	normMeta, err := objectgraph.NormalizeMetadata(meta)
	if err != nil {
		return objectgraph.Edge{}, err
	}
	eid, err := objectgraph.BuildEdgeID(fromID, toID, kind, normMeta)
	if err != nil {
		return objectgraph.Edge{}, err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	return objectgraph.Edge{
		EdgeID:    eid,
		FromID:    fromID,
		ToID:      toID,
		Kind:      kind,
		Metadata:  normMeta,
		CreatedAt: at,
		Tombstone: tombstone,
	}, nil
}

func (s *Store) commitConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	commitObserverMu.RLock()
	observer := commitObserver
	commitObserverMu.RUnlock()
	if observer != nil {
		observer(s.scope, len(conditions), len(batch.Objects), len(batch.Edges))
	}
	if s.cache != nil {
		lock := s.cache.writeLock(s.scope)
		lock.Lock()
		defer lock.Unlock()
	}
	// Nothing is written after the caller's context has ended, so the cached
	// snapshot is still right. Dropping it would make every other caller wait
	// for a full reload.
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.backend.CommitConditional(ctx, conditions, batch)
	if s.cache != nil {
		switch {
		case err == nil:
			s.cache.ApplyObjects(s.scope, batch.Objects)
		case errors.Is(err, objectgraph.ErrWriteNotStarted):
		default:
			// A racing writer or a partial apply must never leave a cached
			// snapshot serving the old scope.
			s.cache.Invalidate(s.scope)
		}
	}
	if errors.Is(err, objectgraph.ErrConflict) {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return err
}

// SetCommitObserverForTests installs a best-effort observer called on every
// conditional world-machine commit attempt (success or conflict), and returns
// the previous observer so a test can restore it. It is a test seam only.
func SetCommitObserverForTests(fn func(scope Scope, conditions, objects, edges int)) func(scope Scope, conditions, objects, edges int) {
	commitObserverMu.Lock()
	defer commitObserverMu.Unlock()
	prev := commitObserver
	commitObserver = fn
	return prev
}

var (
	commitObserverMu sync.RWMutex
	commitObserver   func(scope Scope, conditions, objects, edges int)
)

// Snapshot reads all stored world-machine relations in this scope. On SQLStore
// this runs inside a single serializable read transaction via ReadObjectSnapshot.
// With a shared cache, concurrent callers for the same scope share one load
// and receive isolated clones.
func (s *Store) Snapshot(ctx context.Context) (*Snapshot, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		snap, _, err := s.cache.get(ctx, s.scope, s.loadSnapshot, getClone, s.snapshotBudget())
		return snap, err
	}
	return s.loadSnapshot(ctx)
}

// TryAcquireSharedSnapshot borrows an already loaded snapshot without waiting
// or initiating a load. On success the AcquireSharedSnapshot lifetime rules apply.
func (s *Store) TryAcquireSharedSnapshot() (*Snapshot, func(), bool) {
	if s.checkReady() != nil {
		return nil, nil, false
	}
	return s.cache.TryAcquireSharedSnapshot(s.scope)
}

// AcquireSharedSnapshot is SharedSnapshot for a caller that says when it has
// finished: the snapshot and its maps stay unchanged until release, and a
// write made after every holder released copies nothing. The caller must not
// mutate it, and must not keep it or its maps past release (values read out of
// it may be kept). release is never nil; only its first call counts.
func (s *Store) AcquireSharedSnapshot(ctx context.Context) (*Snapshot, func(), error) {
	if err := s.checkReady(); err != nil {
		return nil, noRelease, err
	}
	if err := ctx.Err(); err != nil {
		return nil, noRelease, err
	}
	if s.cache != nil {
		return s.cache.get(ctx, s.scope, s.loadSnapshot, getAcquire, s.snapshotBudget())
	}
	snap, err := s.loadSnapshot(ctx)
	return snap, noRelease, err
}

// AcquirePromotionSnapshot is AcquireSharedSnapshot for a caller that
// registers entities: the returned snapshot has its own Entities map, which the
// caller may change, and shares the read-only rest.
func (s *Store) AcquirePromotionSnapshot(ctx context.Context) (*Snapshot, func(), error) {
	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil || snap == nil {
		return snap, release, err
	}
	view := *snap
	view.derived = nil
	view.copyMaps(mapEntities)
	return &view, release, nil
}

// SharedSnapshot is Snapshot for a caller that only reads: it copies nothing,
// and concurrent callers may hold the same value. The caller must not mutate
// it or anything it holds. The cache holds it for good, so the next write
// copies the maps it touches; prefer AcquireSharedSnapshot.
func (s *Store) SharedSnapshot(ctx context.Context) (*Snapshot, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		snap, _, err := s.cache.get(ctx, s.scope, s.loadSnapshot, getPinned, s.snapshotBudget())
		return snap, err
	}
	return s.loadSnapshot(ctx)
}

func (s *Store) snapshotBudget() time.Duration {
	// 535,155 rows in 300 s on Paper implies 881 s for 1,570,935.
	// Allow a slower tail and slot wait only on a monitored SQL reader.
	if s.backend.GuardedStream() {
		return 25 * time.Minute
	}
	return snapshotLoadTimeout
}

func (s *Store) loadSnapshot(ctx context.Context) (*Snapshot, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	snap := newWorldSnapshot()
	// Each kind populates disjoint maps. Within a kind keep canonical
	// order for duplicate citation keys. Publish only after the read commits.
	err := s.backend.VisitScopeBodies(ctx, s.scope.OwnerID, s.scope.ComputerID, allWorldMachineKinds, func(obj objectgraph.Object) error {
		apply, _, err := decodeSnapshotObject(obj)
		if err != nil {
			return err
		}
		apply(snap)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load worldmachine scope: %w", err)
	}
	return snap, nil
}

func isSnapshotKind(kind objectgraph.ObjectKind) bool {
	return slices.Contains(allWorldMachineKinds, kind)
}

// snapshotOp is one decoded live world-machine object update for SnapshotCache.
type snapshotOp struct {
	apply          func(*Snapshot)
	maps           snapshotMaps
	eventID        string
	newEvent       *Event
	groundTargetID string
	beatEntity     bool // a beat or story entity
	deskEntity     bool // decoded entity body identifies a desk
}

// decodeSnapshotObject decodes one live world-machine object into the change
// it makes to a Snapshot. loadSnapshot and SnapshotCache.ApplyObjects share
// it, so a written-through snapshot matches a fresh load.
func decodeSnapshotObject(obj objectgraph.Object) (func(*Snapshot), snapshotMaps, error) {
	op, err := decodeSnapshotOp(obj)
	return op.apply, op.maps, err
}

func decodeSnapshotOp(obj objectgraph.Object) (snapshotOp, error) {
	switch obj.ObjectKind {
	case KindEntity:
		var e Entity
		if err := json.Unmarshal(obj.Body, &e); err != nil {
			return snapshotOp{}, fmt.Errorf("decode entity %s: %w", obj.CanonicalID, err)
		}
		return snapshotOp{
			apply:      func(snap *Snapshot) { snap.Entities[e.ID] = e },
			maps:       mapEntities,
			deskEntity: e.Kind == EntityDesk,
			beatEntity: IsNewsroomBeat(e.ID) || IsNewsroomStory(e.ID),
		}, nil
	case KindSource:
		var src Source
		if err := json.Unmarshal(obj.Body, &src); err != nil {
			return snapshotOp{}, fmt.Errorf("decode source %s: %w", obj.CanonicalID, err)
		}
		return snapshotOp{apply: func(snap *Snapshot) { snap.Sources[src.ID] = src }, maps: mapSources}, nil
	case KindEvent:
		var ev Event
		if err := json.Unmarshal(obj.Body, &ev); err != nil {
			return snapshotOp{}, fmt.Errorf("decode event %s: %w", obj.CanonicalID, err)
		}
		return snapshotOp{
			apply:    func(snap *Snapshot) { snap.Events[ev.Envelope.ID] = ev },
			maps:     mapEvents,
			eventID:  ev.Envelope.ID,
			newEvent: &ev,
		}, nil
	case KindBacking:
		var b Backing
		if err := json.Unmarshal(obj.Body, &b); err != nil {
			return snapshotOp{}, fmt.Errorf("decode backing %s: %w", obj.CanonicalID, err)
		}
		hash := obj.ContentHash
		return snapshotOp{
			apply: func(snap *Snapshot) {
				snap.Backings[b.SourceID] = b
				snap.backingHashes[b.SourceID] = hash
			},
			maps: mapBackings,
		}, nil
	case KindCitation:
		var c Citation
		if err := json.Unmarshal(obj.Body, &c); err != nil {
			return snapshotOp{}, fmt.Errorf("decode citation %s: %w", obj.CanonicalID, err)
		}
		touched := mapCitations
		groundTarget := ""
		if c.Kind == CiteSupersedes {
			touched = mapSupersessions
			groundTarget = c.ToEventID
		}
		return snapshotOp{
			apply: func(snap *Snapshot) {
				if c.Kind == CiteSupersedes {
					snap.Supersessions[c.ToEventID] = c.FromEventID
				} else {
					snap.Citations[citationKey(c.FromEventID, c.ToEventID)] = c
				}
			},
			maps:           touched,
			groundTargetID: groundTarget,
		}, nil
	case KindSettlement:
		var st HorizonSettlement
		if err := json.Unmarshal(obj.Body, &st); err != nil {
			return snapshotOp{}, fmt.Errorf("decode settlement %s: %w", obj.CanonicalID, err)
		}
		return snapshotOp{
			apply:          func(snap *Snapshot) { snap.Settlements[st.ForecastEventID] = st },
			maps:           mapSettlements,
			groundTargetID: st.ForecastEventID,
		}, nil
	}
	return snapshotOp{}, fmt.Errorf("decode %s: unknown world-machine kind %q", obj.CanonicalID, obj.ObjectKind)
}

// GetEntity reads one entity by id without loading the scope. ok is false when
// no live record exists.
func (s *Store) GetEntity(ctx context.Context, id string) (Entity, bool, error) {
	if err := s.checkReady(); err != nil {
		return Entity{}, false, err
	}
	id = strings.TrimSpace(id)
	cid, err := s.canonicalID(KindEntity, id)
	if err != nil {
		return Entity{}, false, err
	}
	obj, err := s.backend.LoadObject(ctx, cid)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return Entity{}, false, nil
	}
	if err != nil {
		return Entity{}, false, fmt.Errorf("load entity %s: %w", id, err)
	}
	if obj.Tombstone {
		return Entity{}, false, nil
	}
	var e Entity
	if err := json.Unmarshal(obj.Body, &e); err != nil {
		return Entity{}, false, fmt.Errorf("decode entity %s: %w", id, err)
	}
	return e, true, nil
}

// GetSource reads one source by id without loading the scope. ok is false when
// no live record exists.
func (s *Store) GetSource(ctx context.Context, id string) (Source, bool, error) {
	if err := s.checkReady(); err != nil {
		return Source{}, false, err
	}
	id = strings.TrimSpace(id)
	cid, err := s.canonicalID(KindSource, id)
	if err != nil {
		return Source{}, false, err
	}
	obj, err := s.backend.LoadObject(ctx, cid)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return Source{}, false, nil
	}
	if err != nil {
		return Source{}, false, fmt.Errorf("load source %s: %w", id, err)
	}
	if obj.Tombstone {
		return Source{}, false, nil
	}
	var e Source
	if err := json.Unmarshal(obj.Body, &e); err != nil {
		return Source{}, false, fmt.Errorf("decode source %s: %w", id, err)
	}
	return e, true, nil
}

// GetEvent reads one event by id without loading the scope. ok is false when
// no live record exists.
func (s *Store) GetEvent(ctx context.Context, id string) (Event, bool, error) {
	if err := s.checkReady(); err != nil {
		return Event{}, false, err
	}
	id = strings.TrimSpace(id)
	cid, err := s.canonicalID(KindEvent, id)
	if err != nil {
		return Event{}, false, err
	}
	obj, err := s.backend.LoadObject(ctx, cid)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, fmt.Errorf("load event %s: %w", id, err)
	}
	if obj.Tombstone {
		return Event{}, false, nil
	}
	var ev Event
	if err := json.Unmarshal(obj.Body, &ev); err != nil {
		return Event{}, false, fmt.Errorf("decode event %s: %w", id, err)
	}
	return ev, true, nil
}

// PutEntity writes an entity(id) record append-once (idempotent if identical).
// Rejects self-parenting and cyclic parent chains with ErrInvalidInput.
func (s *Store) PutEntity(ctx context.Context, e Entity) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	e.ID = strings.TrimSpace(e.ID)
	e.ParentEntityID = strings.TrimSpace(e.ParentEntityID)
	if e.ID == "" {
		return fmt.Errorf("%w: entity id is required", ErrInvalidInput)
	}
	if e.ParentEntityID != "" && e.ParentEntityID == e.ID {
		return fmt.Errorf("%w: entity %s cannot be its own parent", ErrInvalidInput, e.ID)
	}
	if e.Kind == "" {
		e.Kind = EntityOther
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	} else {
		e.CreatedAt = e.CreatedAt.UTC()
	}
	obj, err := s.marshalObject(KindEntity, e.ID, e, map[string]any{"entity_kind": string(e.Kind)}, e.CreatedAt)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: entity %s", ErrAlreadyExists, e.ID)
	}
	if e.ParentEntityID != "" {
		chainSnap := &Snapshot{Entities: make(map[string]Entity)}
		cur := e.ParentEntityID
		for cur != "" {
			if _, seen := chainSnap.Entities[cur]; seen {
				break
			}
			parentCID, cidErr := s.canonicalID(KindEntity, cur)
			if cidErr != nil {
				return cidErr
			}
			parentObj, loadErr := s.backend.LoadObject(ctx, parentCID)
			if loadErr != nil {
				if errors.Is(loadErr, objectgraph.ErrNotFound) {
					break
				}
				return loadErr
			}
			if parentObj.Tombstone {
				break
			}
			var parentEnt Entity
			if unmarshalErr := json.Unmarshal(parentObj.Body, &parentEnt); unmarshalErr != nil {
				return fmt.Errorf("decode parent entity %s: %w", cur, unmarshalErr)
			}
			chainSnap.Entities[cur] = parentEnt
			cur = strings.TrimSpace(parentEnt.ParentEntityID)
		}
		if isSelfOrAncestor(chainSnap, e.ID, e.ParentEntityID) {
			return fmt.Errorf("%w: entity %s parent %s creates a lineage cycle", ErrInvalidInput, e.ID, e.ParentEntityID)
		}
	}
	return s.commitConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
	})
}

// Arrive writes an immutable source(id, arrived_at, body_ref) together with its
// mentions(source, entity) edges (append-once; idempotent if identical).
func (s *Store) Arrive(ctx context.Context, src Source) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	src.ID = strings.TrimSpace(src.ID)
	src.BodyRef = strings.TrimSpace(src.BodyRef)
	if src.ID == "" || src.BodyRef == "" || src.ArrivedAt.IsZero() {
		return fmt.Errorf("%w: source id, body_ref, and arrived_at are required", ErrInvalidInput)
	}
	if !validVector(src.Vector) {
		return fmt.Errorf("%w: source vector contains NaN or Inf", ErrInvalidInput)
	}
	src.ArrivedAt = src.ArrivedAt.UTC()
	src.Mentions = normalizeIDs(src.Mentions)

	obj, err := s.marshalObject(KindSource, src.ID, src, map[string]any{
		"origin_publisher": src.OriginPublisher,
	}, src.ArrivedAt)
	if err != nil {
		return err
	}

	edges := make([]objectgraph.Edge, 0, len(src.Mentions))
	for _, entID := range src.Mentions {
		entCID, err := s.canonicalID(KindEntity, entID)
		if err != nil {
			return err
		}
		edge, err := makeEdge(obj.CanonicalID, entCID, EdgeMentions, map[string]any{
			"source_id": src.ID,
			"entity_id": entID,
		}, src.ArrivedAt, false)
		if err != nil {
			return err
		}
		edges = append(edges, edge)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: source %s", ErrAlreadyExists, src.ID)
	}
	return s.commitConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
		Edges:   edges,
	})
}

func (s *Store) prepareEvent(ev Event) (Event, objectgraph.Object, []objectgraph.Edge, error) {
	ev.Envelope.ID = strings.TrimSpace(ev.Envelope.ID)
	ev.Envelope.AuthorEntityID = strings.TrimSpace(ev.Envelope.AuthorEntityID)
	if ev.Envelope.ID == "" || ev.Envelope.AuthorEntityID == "" {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: event id and author_entity_id are required", ErrInvalidInput)
	}
	if !validStroke(ev.Envelope.Stroke) {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: invalid stroke %q", ErrInvalidInput, ev.Envelope.Stroke)
	}
	if !validTense(ev.Envelope.Tense) {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: invalid tense %q", ErrInvalidInput, ev.Envelope.Tense)
	}
	if !validBackingKind(ev.Envelope.BackingKind) {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: invalid backing_kind %q", ErrInvalidInput, ev.Envelope.BackingKind)
	}
	if ev.Envelope.InterventionMode == "" {
		ev.Envelope.InterventionMode = InterventionBaseline
	}
	if !validInterventionMode(ev.Envelope.InterventionMode) {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: invalid intervention_mode %q", ErrInvalidInput, ev.Envelope.InterventionMode)
	}
	if ev.Envelope.CreatedAt.IsZero() {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: event created_at is required", ErrInvalidInput)
	}
	ev.Envelope.CreatedAt = ev.Envelope.CreatedAt.UTC()
	if !ev.Envelope.Span.Start.IsZero() {
		ev.Envelope.Span.Start = ev.Envelope.Span.Start.UTC()
	}
	if !ev.Envelope.Span.End.IsZero() {
		ev.Envelope.Span.End = ev.Envelope.Span.End.UTC()
	}
	if !ev.Envelope.Span.Start.IsZero() && !ev.Envelope.Span.End.IsZero() && ev.Envelope.Span.End.Before(ev.Envelope.Span.Start) {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: span end before start", ErrInvalidInput)
	}
	if !validVector(ev.Envelope.Vector) {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: event vector contains NaN or Inf", ErrInvalidInput)
	}
	ev.Envelope.JoinedEntities = normalizeIDs(ev.Envelope.JoinedEntities)
	ev.Envelope.ParentLessonIDs = normalizeIDs(ev.Envelope.ParentLessonIDs)
	ev.Envelope.TopicTags = normalizeIDs(ev.Envelope.TopicTags)
	ev.Envelope.ProvenanceLabels = normalizeIDs(ev.Envelope.ProvenanceLabels)
	ev.Envelope.SupersedesEventID = strings.TrimSpace(ev.Envelope.SupersedesEventID)

	if ev.Envelope.GraceBuffer < 0 {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: negative grace_buffer", ErrInvalidInput)
	}
	// Normalize Horizon / GraceBuffer onto Envelope so sealed forecasts retain
	// horizon routing without opening Payload.
	if ev.Payload != nil && ev.Payload.Claim != nil {
		if ev.Payload.Claim.GraceBuffer < 0 {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: negative claim grace_buffer", ErrInvalidInput)
		}
		if !ev.Payload.Claim.Horizon.IsZero() {
			ev.Payload.Claim.Horizon = ev.Payload.Claim.Horizon.UTC()
			if ev.Envelope.Horizon.IsZero() {
				ev.Envelope.Horizon = ev.Payload.Claim.Horizon
			}
		} else if !ev.Envelope.Horizon.IsZero() {
			ev.Payload.Claim.Horizon = ev.Envelope.Horizon.UTC()
		}
		if ev.Envelope.GraceBuffer == 0 && ev.Payload.Claim.GraceBuffer > 0 {
			ev.Envelope.GraceBuffer = ev.Payload.Claim.GraceBuffer
		} else if ev.Payload.Claim.GraceBuffer == 0 && ev.Envelope.GraceBuffer > 0 {
			ev.Payload.Claim.GraceBuffer = ev.Envelope.GraceBuffer
		}
	}
	if !ev.Envelope.Horizon.IsZero() {
		ev.Envelope.Horizon = ev.Envelope.Horizon.UTC()
	}

	if ev.Envelope.Sealed {
		if ev.Payload != nil {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: sealed event must not store cleartext payload", ErrInvalidInput)
		}
		if strings.TrimSpace(ev.Envelope.PayloadDigest) == "" {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: sealed event requires payload_digest", ErrInvalidInput)
		}
	} else if ev.Payload != nil {
		d, err := computePayloadDigest(ev.Payload)
		if err != nil {
			return Event{}, objectgraph.Object{}, nil, err
		}
		if ev.Envelope.PayloadDigest != "" && ev.Envelope.PayloadDigest != d {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: payload_digest mismatch", ErrInvalidInput)
		}
		ev.Envelope.PayloadDigest = d
	} else if strings.TrimSpace(ev.Envelope.PayloadDigest) != "" {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: unsealed event without payload must not set payload_digest", ErrInvalidInput)
	}

	obj, err := s.marshalObject(KindEvent, ev.Envelope.ID, ev, map[string]any{
		"author_entity_id":  ev.Envelope.AuthorEntityID,
		"stroke":            string(ev.Envelope.Stroke),
		"tense":             string(ev.Envelope.Tense),
		"backing_kind":      string(ev.Envelope.BackingKind),
		"intervention_mode": string(ev.Envelope.InterventionMode),
	}, ev.Envelope.CreatedAt)
	if err != nil {
		return Event{}, objectgraph.Object{}, nil, err
	}

	edges := make([]objectgraph.Edge, 0, len(ev.Envelope.JoinedEntities))
	for _, entID := range ev.Envelope.JoinedEntities {
		entCID, err := s.canonicalID(KindEntity, entID)
		if err != nil {
			return Event{}, objectgraph.Object{}, nil, err
		}
		edge, err := makeEdge(obj.CanonicalID, entCID, EdgeJoins, map[string]any{
			"event_id":  ev.Envelope.ID,
			"entity_id": entID,
		}, ev.Envelope.CreatedAt, false)
		if err != nil {
			return Event{}, objectgraph.Object{}, nil, err
		}
		edges = append(edges, edge)
	}
	return ev, obj, edges, nil
}

// OpenOutcomeEvent creates a source-backed outcome event (BackingSources) to
// which captures may be attached via Attach.
func (s *Store) OpenOutcomeEvent(ctx context.Context, ev Event) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if ev.Envelope.BackingKind != BackingSources {
		return fmt.Errorf("%w: outcome event must have backing_kind=%s", ErrInvalidInput, BackingSources)
	}
	if ev.Envelope.Stroke != StrokeOutcome || ev.Envelope.Tense == TenseForecast {
		return fmt.Errorf("%w: outcome event requires stroke=%s and tense!=%s", ErrInvalidInput, StrokeOutcome, TenseForecast)
	}
	if !ev.Envelope.Horizon.IsZero() {
		return fmt.Errorf("%w: outcome event cannot set horizon", ErrInvalidInput)
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		return fmt.Errorf("%w: outcome event cannot set supersedes_event_id", ErrInvalidInput)
	}
	if ev.Payload != nil {
		return fmt.Errorf("%w: outcome event must not carry claim/lesson/score/collision payload", ErrInvalidInput)
	}
	_, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: event %s", ErrAlreadyExists, ev.Envelope.ID)
	}
	return s.commitConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
		Edges:   edges,
	})
}

// Attach writes backs(event, source), enforcing Law L2 (each source attaches to
// at most one outcome event).
func (s *Store) Attach(ctx context.Context, sourceID, eventID, attachedBy string, at time.Time) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	sourceID = strings.TrimSpace(sourceID)
	eventID = strings.TrimSpace(eventID)
	if sourceID == "" || eventID == "" {
		return fmt.Errorf("%w: source_id and event_id are required", ErrInvalidInput)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}

	srcCID, err := s.canonicalID(KindSource, sourceID)
	if err != nil {
		return err
	}
	evCID, err := s.canonicalID(KindEvent, eventID)
	if err != nil {
		return err
	}

	backing := Backing{
		SourceID:   sourceID,
		EventID:    eventID,
		AttachedAt: at,
		AttachedBy: strings.TrimSpace(attachedBy),
	}
	backingObj, err := s.marshalObject(KindBacking, sourceID, backing, map[string]any{
		"source_id": sourceID,
		"event_id":  eventID,
	}, at)
	if err != nil {
		return err
	}
	edge, err := makeEdge(evCID, srcCID, EdgeBacks, map[string]any{
		"event_id":  eventID,
		"source_id": sourceID,
	}, at, false)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.backend.LoadObject(ctx, srcCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: source %s", ErrNotFound, sourceID)
		}
		return err
	}
	evObj, err := s.backend.LoadObject(ctx, evCID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: event %s", ErrNotFound, eventID)
		}
		return err
	}
	var ev Event
	if err := json.Unmarshal(evObj.Body, &ev); err != nil {
		return fmt.Errorf("decode event %s: %w", eventID, err)
	}
	if ev.Envelope.BackingKind != BackingSources {
		return fmt.Errorf("%w: cannot attach source to non-source-backed event %s", ErrInvalidInput, eventID)
	}
	if existing, err := s.backend.LoadObject(ctx, backingObj.CanonicalID); err == nil && !existing.Tombstone {
		return fmt.Errorf("%w: source %s", ErrAlreadyAttached, sourceID)
	}

	err = s.commitConditional(ctx, []objectgraph.ObjectCondition{
		{CanonicalID: backingObj.CanonicalID, Exists: false},
	}, objectgraph.Batch{
		Objects: []objectgraph.Object{backingObj},
		Edges:   []objectgraph.Edge{edge},
	})
	if errors.Is(err, ErrConflict) {
		return fmt.Errorf("%w: source %s", ErrAlreadyAttached, sourceID)
	}
	return err
}

// Split moves a strict non-empty proper subset of fromEventID's backing sources
// to a fresh empty outcome event newEvent in one atomic batch (Law L2).
// Every current backing of fromEventID (both moved and unmoved) is guarded by
// ExpectedContentHash in PutBatchConditional so concurrent disjoint splits
// across Store handles cannot both commit and empty fromEventID.
func (s *Store) Split(ctx context.Context, fromEventID string, newEvent Event, moveSourceIDs []string, actor string, at time.Time) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	fromEventID = strings.TrimSpace(fromEventID)
	moveIDs := normalizeIDs(moveSourceIDs)
	if fromEventID == "" || len(moveIDs) == 0 {
		return fmt.Errorf("%w: from_event_id and non-empty move_source_ids are required", ErrInvalidInput)
	}
	if newEvent.Envelope.BackingKind != BackingSources {
		return fmt.Errorf("%w: split target must have backing_kind=%s", ErrInvalidInput, BackingSources)
	}
	if newEvent.Envelope.Stroke != StrokeOutcome || newEvent.Envelope.Tense == TenseForecast {
		return fmt.Errorf("%w: split target requires stroke=%s and tense!=%s", ErrInvalidInput, StrokeOutcome, TenseForecast)
	}
	if !newEvent.Envelope.Horizon.IsZero() {
		return fmt.Errorf("%w: split target cannot set horizon", ErrInvalidInput)
	}
	if strings.TrimSpace(newEvent.Envelope.SupersedesEventID) != "" {
		return fmt.Errorf("%w: split target cannot set supersedes_event_id", ErrInvalidInput)
	}
	if newEvent.Payload != nil {
		return fmt.Errorf("%w: split target must not carry claim/lesson/score/collision payload", ErrInvalidInput)
	}
	if strings.TrimSpace(newEvent.Envelope.ID) == fromEventID {
		return fmt.Errorf("%w: split target must differ from source event", ErrInvalidInput)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}

	_, newEvObj, newEvEdges, err := s.prepareEvent(newEvent)
	if err != nil {
		return err
	}
	fromCID, err := s.canonicalID(KindEvent, fromEventID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return err
	}
	defer release()
	fromEv, ok := snap.Events[fromEventID]
	if !ok {
		return fmt.Errorf("%w: source event %s", ErrNotFound, fromEventID)
	}
	if fromEv.Envelope.BackingKind != BackingSources {
		return fmt.Errorf("%w: cannot split non-source-backed event %s", ErrInvalidInput, fromEventID)
	}
	if _, exists := snap.Events[newEvent.Envelope.ID]; exists {
		return fmt.Errorf("%w: split target event %s already exists", ErrAlreadyExists, newEvent.Envelope.ID)
	}

	currentOfFrom := make(map[string]Backing)
	var allFromSourceIDs []string
	for srcID, b := range snap.Backings {
		if b.EventID == fromEventID {
			currentOfFrom[srcID] = b
			allFromSourceIDs = append(allFromSourceIDs, srcID)
		}
	}
	sort.Strings(allFromSourceIDs)
	if len(moveIDs) >= len(currentOfFrom) {
		return fmt.Errorf("%w: split must move a strict proper subset (%d of %d)", ErrInvalidInput, len(moveIDs), len(currentOfFrom))
	}

	moveSet := make(map[string]bool, len(moveIDs))
	for _, srcID := range moveIDs {
		if _, ok := currentOfFrom[srcID]; !ok {
			return fmt.Errorf("%w: source %s does not back event %s", ErrInvalidInput, srcID, fromEventID)
		}
		moveSet[srcID] = true
	}

	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: newEvObj.CanonicalID, Exists: false},
	}
	batch := objectgraph.Batch{
		Objects: []objectgraph.Object{newEvObj},
		Edges:   newEvEdges,
	}

	// Guard EVERY backing of fromEventID (moved and unmoved) using the exact
	// ContentHash captured inside the Snapshot read above (never re-reading
	// after Snapshot), so two concurrent disjoint Splits across separate Store
	// handles serialize atomically in SQLite without ever emptying fromEventID.
	for _, srcID := range allFromSourceIDs {
		bCID, err := s.canonicalID(KindBacking, srcID)
		if err != nil {
			return err
		}
		snapHash := snap.backingHashes[srcID]
		if snapHash == "" {
			return fmt.Errorf("%w: missing snapshot content hash for backing %s", ErrConflict, srcID)
		}
		conditions = append(conditions, objectgraph.ObjectCondition{
			CanonicalID:         bCID,
			Exists:              true,
			ExpectedContentHash: snapHash,
		})
		if !moveSet[srcID] {
			continue
		}
		updated := Backing{
			SourceID:   srcID,
			EventID:    newEvent.Envelope.ID,
			AttachedAt: at,
			AttachedBy: strings.TrimSpace(actor),
		}
		updatedObj, err := s.marshalObject(KindBacking, srcID, updated, map[string]any{
			"source_id": srcID,
			"event_id":  newEvent.Envelope.ID,
		}, at)
		if err != nil {
			return err
		}
		batch.Objects = append(batch.Objects, updatedObj)

		srcCID, err := s.canonicalID(KindSource, srcID)
		if err != nil {
			return err
		}
		oldEdge, err := makeEdge(fromCID, srcCID, EdgeBacks, map[string]any{
			"event_id":  fromEventID,
			"source_id": srcID,
		}, at, true)
		if err != nil {
			return err
		}
		newEdge, err := makeEdge(newEvObj.CanonicalID, srcCID, EdgeBacks, map[string]any{
			"event_id":  newEvent.Envelope.ID,
			"source_id": srcID,
		}, at, false)
		if err != nil {
			return err
		}
		batch.Edges = append(batch.Edges, oldEdge, newEdge)
	}

	release()
	return s.commitConditional(ctx, conditions, batch)
}

// Merge atomically moves all backing sources from fromEventID into intoEventID
// without losing or duplicating any source (Law L2).
func (s *Store) Merge(ctx context.Context, fromEventID, intoEventID, actor string, at time.Time) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	fromEventID = strings.TrimSpace(fromEventID)
	intoEventID = strings.TrimSpace(intoEventID)
	if fromEventID == "" || intoEventID == "" || fromEventID == intoEventID {
		return fmt.Errorf("%w: distinct from_event_id and into_event_id are required", ErrInvalidInput)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}

	fromCID, err := s.canonicalID(KindEvent, fromEventID)
	if err != nil {
		return err
	}
	intoCID, err := s.canonicalID(KindEvent, intoEventID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return err
	}
	defer release()
	fromEv, ok := snap.Events[fromEventID]
	if !ok {
		return fmt.Errorf("%w: from event %s", ErrNotFound, fromEventID)
	}
	intoEv, ok := snap.Events[intoEventID]
	if !ok {
		return fmt.Errorf("%w: into event %s", ErrNotFound, intoEventID)
	}
	if fromEv.Envelope.BackingKind != BackingSources || intoEv.Envelope.BackingKind != BackingSources {
		return fmt.Errorf("%w: merge requires source-backed events", ErrInvalidInput)
	}

	var moveIDs []string
	for srcID, b := range snap.Backings {
		if b.EventID == fromEventID {
			moveIDs = append(moveIDs, srcID)
		}
	}
	if len(moveIDs) == 0 {
		return fmt.Errorf("%w: from event %s has no backing sources to merge", ErrInvalidInput, fromEventID)
	}
	sort.Strings(moveIDs)

	var conditions []objectgraph.ObjectCondition
	var batch objectgraph.Batch
	for _, srcID := range moveIDs {
		bCID, err := s.canonicalID(KindBacking, srcID)
		if err != nil {
			return err
		}
		snapHash := snap.backingHashes[srcID]
		if snapHash == "" {
			return fmt.Errorf("%w: missing snapshot content hash for backing %s", ErrConflict, srcID)
		}
		conditions = append(conditions, objectgraph.ObjectCondition{
			CanonicalID:         bCID,
			Exists:              true,
			ExpectedContentHash: snapHash,
		})
		updated := Backing{
			SourceID:   srcID,
			EventID:    intoEventID,
			AttachedAt: at,
			AttachedBy: strings.TrimSpace(actor),
		}
		updatedObj, err := s.marshalObject(KindBacking, srcID, updated, map[string]any{
			"source_id": srcID,
			"event_id":  intoEventID,
		}, at)
		if err != nil {
			return err
		}
		batch.Objects = append(batch.Objects, updatedObj)

		srcCID, err := s.canonicalID(KindSource, srcID)
		if err != nil {
			return err
		}
		oldEdge, err := makeEdge(fromCID, srcCID, EdgeBacks, map[string]any{
			"event_id":  fromEventID,
			"source_id": srcID,
		}, at, true)
		if err != nil {
			return err
		}
		newEdge, err := makeEdge(intoCID, srcCID, EdgeBacks, map[string]any{
			"event_id":  intoEventID,
			"source_id": srcID,
		}, at, false)
		if err != nil {
			return err
		}
		batch.Edges = append(batch.Edges, oldEdge, newEdge)
	}

	release()
	return s.commitConditional(ctx, conditions, batch)
}

// Call writes a claim-backed event (past, nowcast, or forecast), validates any
// R92 supersession chain atomically across Store handles using a single-slot
// supersession citation keyed by supersessionSlotKey(supID) and an unsettled
// condition on KindSettlement(supID).
func validateCallEvent(ev Event) (Event, error) {
	if ev.Envelope.BackingKind != BackingClaim {
		return Event{}, fmt.Errorf("%w: Call requires backing_kind=%s", ErrInvalidInput, BackingClaim)
	}
	if ev.Envelope.Stroke != StrokeForecast && ev.Envelope.Stroke != StrokeOutcome {
		return Event{}, fmt.Errorf("%w: Call requires stroke=%s or %s", ErrInvalidInput, StrokeForecast, StrokeOutcome)
	}
	if ev.Payload != nil {
		if ev.Payload.Lesson != nil || ev.Payload.Score != nil || ev.Payload.Collision != nil {
			return Event{}, fmt.Errorf("%w: Call payload may only carry claim", ErrInvalidInput)
		}
		if ev.Payload.Claim != nil {
			claimCopy := *ev.Payload.Claim
			ev.Payload = &EventPayload{Claim: &claimCopy}
		}
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" && ev.Envelope.Stroke != StrokeForecast {
		return Event{}, fmt.Errorf("%w: only a forecast event may set supersedes_event_id", ErrInvalidInput)
	}
	if ev.Envelope.Stroke == StrokeForecast {
		if len(normalizeIDs(ev.Envelope.JoinedEntities)) == 0 {
			return Event{}, fmt.Errorf("%w: forecast must join at least one entity", ErrInvalidInput)
		}
		if ev.EffectiveHorizon().IsZero() {
			return Event{}, fmt.Errorf("%w: forecast requires a non-zero horizon", ErrInvalidInput)
		}
		if !ev.Envelope.Sealed {
			if ev.Payload == nil || ev.Payload.Claim == nil {
				return Event{}, fmt.Errorf("%w: unsealed forecast requires payload.claim", ErrInvalidInput)
			}
			if !validProb(ev.Payload.Claim.Probability) {
				return Event{}, fmt.Errorf("%w: forecast probability out of [0,1]", ErrInvalidInput)
			}
		}
	} else if !ev.Envelope.Sealed && ev.Payload != nil && ev.Payload.Claim != nil {
		if !validProb(ev.Payload.Claim.Probability) {
			return Event{}, fmt.Errorf("%w: claim probability out of [0,1]", ErrInvalidInput)
		}
	}
	return ev, nil
}

func (s *Store) Call(ctx context.Context, ev Event) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	var err error
	ev, err = validateCallEvent(ev)
	if err != nil {
		return err
	}

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: event %s", ErrAlreadyExists, ev.Envelope.ID)
	}

	conditions := []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}
	batch := objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
		Edges:   edges,
	}

	// R92 supersession validation: target must be a live forecast by the same
	// author, created at or before this call, not already superseded, and not
	// yet settled. Enforced atomically via single-slot supersessionSlotKey(supID)
	// and settlement absence conditions in PutBatchConditional.
	release := noRelease
	if supID := ev.Envelope.SupersedesEventID; supID != "" {
		if supID == ev.Envelope.ID {
			return fmt.Errorf("%w: forecast cannot supersede itself", ErrInvalidInput)
		}
		snap, held, err := s.AcquireSharedSnapshot(ctx)
		if err != nil {
			return err
		}
		release = held
		defer held()
		conds, extraObj, extraEdge, err := s.buildSupersessionWrite(snap, ev, supID)
		if err != nil {
			return err
		}
		conditions = append(conditions, conds...)
		batch.Objects = append(batch.Objects, extraObj)
		batch.Edges = append(batch.Edges, extraEdge)
	}

	release()
	return s.commitConditional(ctx, conditions, batch)
}

func (s *Store) buildSupersessionWrite(snap *Snapshot, ev Event, supID string) ([]objectgraph.ObjectCondition, objectgraph.Object, objectgraph.Edge, error) {
	if supID == ev.Envelope.ID {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: forecast cannot supersede itself", ErrInvalidInput)
	}
	target, ok := snap.Events[supID]
	if !ok {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: superseded forecast %s", ErrNotFound, supID)
	}
	if target.Envelope.Stroke != StrokeForecast {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: superseded event %s is not a forecast", ErrInvalidInput, supID)
	}
	if target.Envelope.AuthorEntityID != ev.Envelope.AuthorEntityID {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: supersession requires same author (%s != %s)", ErrInvalidInput, ev.Envelope.AuthorEntityID, target.Envelope.AuthorEntityID)
	}
	if ev.Envelope.CreatedAt.Before(target.Envelope.CreatedAt) {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: superseding forecast %s precedes target %s", ErrInvalidInput, ev.Envelope.ID, supID)
	}
	if _, settled := snap.Settlements[supID]; settled {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: cannot supersede settled forecast %s", ErrInvalidInput, supID)
	}
	for _, other := range snap.Events {
		if other.Envelope.SupersedesEventID == supID {
			return nil, objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: forecast %s is already superseded by %s", ErrConflict, supID, other.Envelope.ID)
		}
	}
	citeObj, citeEdge, err := s.buildCitationWithKey(Citation{
		FromEventID:    ev.Envelope.ID,
		ToEventID:      supID,
		Kind:           CiteSupersedes,
		CreatedAt:      ev.Envelope.CreatedAt,
		AuthorEntityID: ev.Envelope.AuthorEntityID,
	}, supersessionSlotKey(supID))
	if err != nil {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, err
	}
	settleCID, err := s.canonicalID(KindSettlement, supID)
	if err != nil {
		return nil, objectgraph.Object{}, objectgraph.Edge{}, err
	}
	conds := []objectgraph.ObjectCondition{
		{CanonicalID: citeObj.CanonicalID, Exists: false},
		{CanonicalID: settleCID, Exists: false},
	}
	return conds, citeObj, citeEdge, nil
}

// callBatch validates and commits multiple claim-backed events in one
// conditional batch (and at most one shared snapshot acquisition when any
// event supersedes another). On duplicate event IDs within the batch, existing
// differing objects, or conditional conflicts, it returns ErrAlreadyExists or
// ErrConflict so the caller can fall back to per-item Call semantics.
func (s *Store) callBatch(ctx context.Context, events []Event) error {
	return s.callBatchWithTargets(ctx, events, nil)
}

// A private cold prominence view already contains the target forecasts and
// their settlement and supersession state. Always enforce the same atomic
// absence conditions at commit, including on per-item retries.
func (s *Store) callBatchWithTargets(ctx context.Context, events []Event, snap *Snapshot) error {
	if len(events) == 0 {
		return nil
	}
	if len(events) == 1 && snap == nil {
		return s.Call(ctx, events[0])
	}
	if err := s.checkReady(); err != nil {
		return err
	}
	type prepared struct {
		ev    Event
		obj   objectgraph.Object
		edges []objectgraph.Edge
	}
	items := make([]prepared, 0, len(events))
	seenCID := make(map[string]int, len(events))
	needSnap := false
	for _, raw := range events {
		ev, err := validateCallEvent(raw)
		if err != nil {
			return err
		}
		ev, obj, edges, err := s.prepareEvent(ev)
		if err != nil {
			return err
		}
		if prevIdx, dup := seenCID[obj.CanonicalID]; dup {
			if bytes.Equal(items[prevIdx].obj.Body, obj.Body) {
				continue
			}
			return fmt.Errorf("%w: event %s", ErrAlreadyExists, ev.Envelope.ID)
		}
		seenCID[obj.CanonicalID] = len(items)
		if ev.Envelope.SupersedesEventID != "" {
			needSnap = true
		}
		items = append(items, prepared{ev: ev, obj: obj, edges: edges})
	}
	if len(items) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		conditions []objectgraph.ObjectCondition
		batch      objectgraph.Batch
		release    = noRelease
	)
	if needSnap && snap == nil {
		var err error
		snap, release, err = s.AcquireSharedSnapshot(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	seenSup := make(map[string]string)
	for _, it := range items {
		if existing, err := s.backend.LoadObject(ctx, it.obj.CanonicalID); err == nil && !existing.Tombstone {
			if bytes.Equal(existing.Body, it.obj.Body) {
				continue
			}
			return fmt.Errorf("%w: event %s", ErrAlreadyExists, it.ev.Envelope.ID)
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: it.obj.CanonicalID, Exists: false})
		batch.Objects = append(batch.Objects, it.obj)
		batch.Edges = append(batch.Edges, it.edges...)
		if supID := it.ev.Envelope.SupersedesEventID; supID != "" {
			if by, dup := seenSup[supID]; dup {
				return fmt.Errorf("%w: forecast %s is already superseded by %s", ErrConflict, supID, by)
			}
			conds, citeObj, citeEdge, err := s.buildSupersessionWrite(snap, it.ev, supID)
			if err != nil {
				return err
			}
			seenSup[supID] = it.ev.Envelope.ID
			conditions = append(conditions, conds...)
			batch.Objects = append(batch.Objects, citeObj)
			batch.Edges = append(batch.Edges, citeEdge)
		}
	}
	release()
	if len(batch.Objects) == 0 {
		return nil
	}
	return s.commitConditional(ctx, conditions, batch)
}

func (s *Store) buildCitation(c Citation) (objectgraph.Object, objectgraph.Edge, error) {
	return s.buildCitationWithKey(c, citationKey(strings.TrimSpace(c.FromEventID), strings.TrimSpace(c.ToEventID)))
}

func (s *Store) buildCitationWithKey(c Citation, logicalKey string) (objectgraph.Object, objectgraph.Edge, error) {
	c.FromEventID = strings.TrimSpace(c.FromEventID)
	c.ToEventID = strings.TrimSpace(c.ToEventID)
	c.Kind = strings.TrimSpace(c.Kind)
	if c.FromEventID == "" || c.ToEventID == "" || c.FromEventID == c.ToEventID {
		return objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: distinct from_event_id and to_event_id are required", ErrInvalidInput)
	}
	if c.Kind == "" {
		c.Kind = CiteDefault
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	} else {
		c.CreatedAt = c.CreatedAt.UTC()
	}
	fromCID, err := s.canonicalID(KindEvent, c.FromEventID)
	if err != nil {
		return objectgraph.Object{}, objectgraph.Edge{}, err
	}
	toCID, err := s.canonicalID(KindEvent, c.ToEventID)
	if err != nil {
		return objectgraph.Object{}, objectgraph.Edge{}, err
	}
	obj, err := s.marshalObject(KindCitation, logicalKey, c, map[string]any{
		"from_event_id": c.FromEventID,
		"to_event_id":   c.ToEventID,
		"citation_kind": c.Kind,
	}, c.CreatedAt)
	if err != nil {
		return objectgraph.Object{}, objectgraph.Edge{}, err
	}
	edge, err := makeEdge(fromCID, toCID, EdgeCites, map[string]any{
		"from_event_id": c.FromEventID,
		"to_event_id":   c.ToEventID,
		"citation_kind": c.Kind,
	}, c.CreatedAt, false)
	if err != nil {
		return objectgraph.Object{}, objectgraph.Edge{}, err
	}
	return obj, edge, nil
}

// Cite writes an append-once cites(from_event, to_event) link + wm_cites edge.
// A context pin carries no backing. Changing it to a supporting transclusion
// requires a new revision because (from, to) is immutable.
// Only explicit kinds (cites, supports, transcludes, context and
// prediction) are accepted; structural kinds (supersedes, score_of,
// lesson_evidence, retracts_lesson, collision_*) are reserved for their
// dedicated Store instructions. Citation.AuthorEntityID must match the from
// event's AuthorEntityID (Law L9 anti-forgery).
func (s *Store) Cite(ctx context.Context, c Citation) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if !isExplicitCiteKind(c.Kind) {
		return fmt.Errorf("%w: Cite does not accept reserved structural citation kind %q", ErrInvalidInput, c.Kind)
	}
	c.AuthorEntityID = strings.TrimSpace(c.AuthorEntityID)
	if c.AuthorEntityID == "" {
		return fmt.Errorf("%w: citation author_entity_id is required", ErrInvalidInput)
	}
	obj, edge, err := s.buildCitation(c)
	if err != nil {
		return err
	}
	fromCID, err := s.canonicalID(KindEvent, strings.TrimSpace(c.FromEventID))
	if err != nil {
		return err
	}
	toCID, err := s.canonicalID(KindEvent, strings.TrimSpace(c.ToEventID))
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fromObj, err := s.backend.LoadObject(ctx, fromCID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: from event %s", ErrNotFound, c.FromEventID)
		}
		return err
	}
	var fromEv Event
	if err := json.Unmarshal(fromObj.Body, &fromEv); err != nil {
		return fmt.Errorf("decode from event %s: %w", c.FromEventID, err)
	}
	if c.AuthorEntityID != fromEv.Envelope.AuthorEntityID {
		return fmt.Errorf("%w: citation author %s does not match from event author %s", ErrInvalidInput, c.AuthorEntityID, fromEv.Envelope.AuthorEntityID)
	}
	if _, err := s.backend.LoadObject(ctx, toCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: to event %s", ErrNotFound, c.ToEventID)
		}
		return err
	}
	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: citation %s->%s", ErrAlreadyExists, c.FromEventID, c.ToEventID)
	}
	return s.commitConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
		Edges:   []objectgraph.Edge{edge},
	})
}

// Learn writes a world-modeling lesson event backed by cited events, requiring
// its own testable forecast ClaimSpec (R55) and writing its citations atomically.
func (s *Store) Learn(ctx context.Context, ev Event, citedEventIDs []string) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if ev.Envelope.Stroke != StrokeLesson || ev.Envelope.BackingKind != BackingEvents {
		return fmt.Errorf("%w: Learn requires stroke=%s and backing_kind=%s", ErrInvalidInput, StrokeLesson, BackingEvents)
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		return fmt.Errorf("%w: lesson event cannot set supersedes_event_id", ErrInvalidInput)
	}
	if len(normalizeIDs(ev.Envelope.JoinedEntities)) == 0 {
		return fmt.Errorf("%w: lesson must join at least one entity so its own forecast can be tested (R55)", ErrInvalidInput)
	}
	if ev.Payload == nil || ev.Payload.Lesson == nil || strings.TrimSpace(ev.Payload.Lesson.Text) == "" {
		return fmt.Errorf("%w: lesson payload with non-empty text is required", ErrInvalidInput)
	}
	if ev.Payload.Score != nil || ev.Payload.Collision != nil {
		return fmt.Errorf("%w: Learn payload may only carry lesson and claim", ErrInvalidInput)
	}
	if ev.Payload.Claim == nil || !validProb(ev.Payload.Claim.Probability) || ev.EffectiveHorizon().IsZero() {
		return fmt.Errorf("%w: every lesson must carry its own forecast claim with probability in [0,1] and non-zero horizon (R55)", ErrInvalidInput)
	}
	// Copy LessonSpec to avoid mutating caller's pointer.
	lessonCopy := *ev.Payload.Lesson
	if strings.TrimSpace(lessonCopy.ScopeDeskID) == "" {
		lessonCopy.ScopeDeskID = ev.Envelope.AuthorEntityID
	}
	lessonCopy.ScopeDeskID = strings.TrimSpace(lessonCopy.ScopeDeskID)
	lessonCopy.TargetEntities = normalizeIDs(lessonCopy.TargetEntities)
	lessonCopy.RetractsLessonID = strings.TrimSpace(lessonCopy.RetractsLessonID)
	lessonCopy.ProvenanceLabels = normalizeIDs(lessonCopy.ProvenanceLabels)
	claimCopy := *ev.Payload.Claim
	ev.Payload = &EventPayload{Lesson: &lessonCopy, Claim: &claimCopy}

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	allCited := append([]string{}, citedEventIDs...)
	if lessonCopy.RetractsLessonID != "" {
		allCited = append(allCited, lessonCopy.RetractsLessonID)
	}
	allCited = normalizeIDs(allCited)

	s.mu.Lock()
	defer s.mu.Unlock()

	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return err
	}
	defer release()
	// Authenticate lesson scope: author must be ScopeDeskID or an ancestor of it.
	if !isSelfOrAncestor(snap, ev.Envelope.AuthorEntityID, lessonCopy.ScopeDeskID) {
		return fmt.Errorf("%w: author %s cannot write lesson scoped to unrelated desk %s", ErrInvalidInput, ev.Envelope.AuthorEntityID, lessonCopy.ScopeDeskID)
	}
	// Authenticate retraction: target must exist, be a lesson, and author must
	// own or be an ancestor of the retracted lesson's scope desk.
	if lessonCopy.RetractsLessonID != "" {
		target, ok := snap.Events[lessonCopy.RetractsLessonID]
		if !ok {
			return fmt.Errorf("%w: retracted lesson %s", ErrNotFound, lessonCopy.RetractsLessonID)
		}
		if target.Envelope.Stroke != StrokeLesson || target.Payload == nil || target.Payload.Lesson == nil {
			return fmt.Errorf("%w: retracted target %s is not a lesson", ErrInvalidInput, lessonCopy.RetractsLessonID)
		}
		targetScope := strings.TrimSpace(target.Payload.Lesson.ScopeDeskID)
		if targetScope == "" {
			targetScope = target.Envelope.AuthorEntityID
		}
		if !isSelfOrAncestor(snap, ev.Envelope.AuthorEntityID, targetScope) {
			return fmt.Errorf("%w: author %s cannot retract lesson %s scoped to %s", ErrInvalidInput, ev.Envelope.AuthorEntityID, lessonCopy.RetractsLessonID, targetScope)
		}
	}

	release()
	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: lesson %s", ErrAlreadyExists, ev.Envelope.ID)
	}

	conditions := []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}
	batch := objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
		Edges:   edges,
	}

	for _, cid := range allCited {
		targetCID, err := s.canonicalID(KindEvent, cid)
		if err != nil {
			return err
		}
		if _, err := s.backend.LoadObject(ctx, targetCID); err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				return fmt.Errorf("%w: cited event %s", ErrNotFound, cid)
			}
			return err
		}
		kind := CiteLessonEvidence
		if cid == ev.Payload.Lesson.RetractsLessonID {
			kind = CiteRetractsLesson
		}
		citeObj, citeEdge, err := s.buildCitation(Citation{
			FromEventID:    ev.Envelope.ID,
			ToEventID:      cid,
			Kind:           kind,
			CreatedAt:      ev.Envelope.CreatedAt,
			AuthorEntityID: ev.Envelope.AuthorEntityID,
		})
		if err != nil {
			return err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: citeObj.CanonicalID, Exists: false})
		batch.Objects = append(batch.Objects, citeObj)
		batch.Edges = append(batch.Edges, citeEdge)
	}

	return s.commitConditional(ctx, conditions, batch)
}

// RecordScore writes an append-once authored score event (self or external,
// R35-R38) citing the target forecast. Enforces strict self vs. external
// separation (Law L8): ScoreSelf requires scorer == forecast author; every
// external direction requires scorer != forecast author AND scorer != subject.
func (s *Store) RecordScore(ctx context.Context, ev Event) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if ev.Envelope.BackingKind != BackingEvents || ev.Payload == nil || ev.Payload.Score == nil {
		return fmt.Errorf("%w: RecordScore requires backing_kind=%s and payload.score", ErrInvalidInput, BackingEvents)
	}
	if ev.Envelope.Stroke != StrokeTrust && ev.Envelope.Stroke != StrokeOutcome {
		return fmt.Errorf("%w: score event requires stroke=%s or %s", ErrInvalidInput, StrokeTrust, StrokeOutcome)
	}
	if !ev.Envelope.Horizon.IsZero() {
		return fmt.Errorf("%w: score event cannot set horizon", ErrInvalidInput)
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		return fmt.Errorf("%w: score event cannot set supersedes_event_id", ErrInvalidInput)
	}
	if ev.Payload.Claim != nil || ev.Payload.Lesson != nil || ev.Payload.Collision != nil {
		return fmt.Errorf("%w: RecordScore payload may only carry score", ErrInvalidInput)
	}
	scCopy := *ev.Payload.Score
	sc := &scCopy
	ev.Payload = &EventPayload{Score: sc}
	sc.ForecastEventID = strings.TrimSpace(sc.ForecastEventID)
	sc.ScorerEntityID = strings.TrimSpace(sc.ScorerEntityID)
	sc.SubjectEntityID = strings.TrimSpace(sc.SubjectEntityID)
	if sc.ForecastEventID == "" || sc.ScorerEntityID == "" || !validScoreDirection(sc.Direction) || !validProb(sc.Value) {
		return fmt.Errorf("%w: valid forecast_event_id, scorer_entity_id, direction, and value in [0,1] are required", ErrInvalidInput)
	}
	if sc.ScorerEntityID != strings.TrimSpace(ev.Envelope.AuthorEntityID) {
		return fmt.Errorf("%w: score scorer_entity_id must match event author_entity_id", ErrInvalidInput)
	}
	if !validWeight(sc.Weight) {
		return fmt.Errorf("%w: score weight must be finite and in [0,1000]", ErrInvalidInput)
	}

	fcCID, err := s.canonicalID(KindEvent, sc.ForecastEventID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fcObj, err := s.backend.LoadObject(ctx, fcCID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: forecast %s", ErrNotFound, sc.ForecastEventID)
		}
		return err
	}
	var fc Event
	if err := json.Unmarshal(fcObj.Body, &fc); err != nil {
		return fmt.Errorf("decode forecast %s: %w", sc.ForecastEventID, err)
	}
	if fc.Envelope.Stroke != StrokeForecast && fc.Envelope.Stroke != StrokeLesson {
		return fmt.Errorf("%w: target %s is not a forecast or lesson", ErrInvalidInput, sc.ForecastEventID)
	}
	if sc.SubjectEntityID == "" {
		sc.SubjectEntityID = fc.Envelope.AuthorEntityID
	}
	if sc.Direction == ScoreSelf && sc.ScorerEntityID != fc.Envelope.AuthorEntityID {
		return fmt.Errorf("%w: ScoreSelf requires scorer == forecast author (%s != %s)", ErrInvalidInput, sc.ScorerEntityID, fc.Envelope.AuthorEntityID)
	}
	if sc.Direction.IsExternal() {
		if sc.ScorerEntityID == fc.Envelope.AuthorEntityID {
			return fmt.Errorf("%w: external score %s cannot be written by forecast author %s", ErrInvalidInput, sc.Direction, sc.ScorerEntityID)
		}
		if sc.ScorerEntityID == sc.SubjectEntityID {
			return fmt.Errorf("%w: external score %s cannot target scorer %s itself", ErrInvalidInput, sc.Direction, sc.ScorerEntityID)
		}
		if sc.SubjectEntityID == NewsroomFrontEntityID || fc.Envelope.AuthorEntityID == NewsroomFrontEntityID {
			snap, release, err := s.AcquireSharedSnapshot(ctx)
			if err != nil {
				return err
			}
			err = isAllowedFrontTeacher(snap, sc.ScorerEntityID, sc.Direction, sc.Notes, ev.Envelope.TopicTags)
			release()
			if err != nil {
				return err
			}
		}
	}

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}
	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: score event %s", ErrAlreadyExists, ev.Envelope.ID)
	}

	citeObj, citeEdge, err := s.buildCitation(Citation{
		FromEventID:    ev.Envelope.ID,
		ToEventID:      sc.ForecastEventID,
		Kind:           CiteScoreOf,
		CreatedAt:      ev.Envelope.CreatedAt,
		AuthorEntityID: ev.Envelope.AuthorEntityID,
	})
	if err != nil {
		return err
	}

	return s.commitConditional(ctx, []objectgraph.ObjectCondition{
		{CanonicalID: obj.CanonicalID, Exists: false},
		{CanonicalID: citeObj.CanonicalID, Exists: false},
	}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj, citeObj},
		Edges:   append(edges, citeEdge),
	})
}

// RecordCollision writes a capture desk's structured neighborhood collision
// event (confirms/adds/repeats/contradicts) citing the collided local-region event.
func (s *Store) RecordCollision(ctx context.Context, ev Event) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if ev.Envelope.BackingKind != BackingEvents || ev.Payload == nil || ev.Payload.Collision == nil {
		return fmt.Errorf("%w: RecordCollision requires backing_kind=%s and payload.collision", ErrInvalidInput, BackingEvents)
	}
	if ev.Envelope.Stroke != StrokeOutcome {
		return fmt.Errorf("%w: collision event requires stroke=%s", ErrInvalidInput, StrokeOutcome)
	}
	if !ev.Envelope.Horizon.IsZero() {
		return fmt.Errorf("%w: collision event cannot set horizon", ErrInvalidInput)
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		return fmt.Errorf("%w: collision event cannot set supersedes_event_id", ErrInvalidInput)
	}
	if ev.Payload.Claim != nil || ev.Payload.Lesson != nil || ev.Payload.Score != nil {
		return fmt.Errorf("%w: RecordCollision payload may only carry collision", ErrInvalidInput)
	}
	colCopy := *ev.Payload.Collision
	col := &colCopy
	ev.Payload = &EventPayload{Collision: col}
	col.CaptureSourceID = strings.TrimSpace(col.CaptureSourceID)
	col.TargetEventID = strings.TrimSpace(col.TargetEventID)
	if col.CaptureSourceID == "" || col.TargetEventID == "" || !validCollisionRelation(col.Relation) || !validProb(col.Uncertainty) {
		return fmt.Errorf("%w: valid capture_source_id, target_event_id, relation, and uncertainty in [0,1] are required", ErrInvalidInput)
	}

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}
	srcCID, err := s.canonicalID(KindSource, col.CaptureSourceID)
	if err != nil {
		return err
	}
	targetCID, err := s.canonicalID(KindEvent, col.TargetEventID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.backend.LoadObject(ctx, srcCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: capture source %s", ErrNotFound, col.CaptureSourceID)
		}
		return err
	}
	if _, err := s.backend.LoadObject(ctx, targetCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: target event %s", ErrNotFound, col.TargetEventID)
		}
		return err
	}
	if existing, err := s.backend.LoadObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: collision event %s", ErrAlreadyExists, ev.Envelope.ID)
	}

	citeObj, citeEdge, err := s.buildCitation(Citation{
		FromEventID:    ev.Envelope.ID,
		ToEventID:      col.TargetEventID,
		Kind:           CiteCollisionPrefix + string(col.Relation),
		CreatedAt:      ev.Envelope.CreatedAt,
		AuthorEntityID: ev.Envelope.AuthorEntityID,
	})
	if err != nil {
		return err
	}

	return s.commitConditional(ctx, []objectgraph.ObjectCondition{
		{CanonicalID: obj.CanonicalID, Exists: false},
		{CanonicalID: citeObj.CanonicalID, Exists: false},
	}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj, citeObj},
		Edges:   append(edges, citeEdge),
	})
}

// SettleAtHorizon stamps horizon_settlement once strictly after
// now > horizon + grace_buffer (Law L3). If already settled, it returns the
// existing immutable settlement without ever flipping it. Superseded forecasts
// still settle silently with Superseded=true and ShouldWake=false (R92).
// Conditions guard against concurrent supersession across Store handles.
func (s *Store) SettleAtHorizon(ctx context.Context, forecastEventID string, now time.Time) (HorizonSettlement, error) {
	st, _, err := s.settleAtHorizonInternal(ctx, forecastEventID, now, false)
	return st, err
}

// settleAtHorizonMeasured is SettleAtHorizon with witness provenance collected
// during the same prominence matching traversal (no re-observation or rescan).
// Settlement output, persistence and commit order are unchanged.
func (s *Store) settleAtHorizonMeasured(ctx context.Context, forecastEventID string, now time.Time) (HorizonSettlement, prominenceWitnessSummary, error) {
	return s.settleAtHorizonInternal(ctx, forecastEventID, now, true)
}

func (s *Store) settleAtHorizonInternal(ctx context.Context, forecastEventID string, now time.Time, measureProminenceWitness bool) (HorizonSettlement, prominenceWitnessSummary, error) {
	if err := s.checkReady(); err != nil {
		return HorizonSettlement{}, prominenceWitnessSummary{}, err
	}
	forecastEventID = strings.TrimSpace(forecastEventID)
	if forecastEventID == "" || now.IsZero() {
		return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: forecast_event_id and now are required", ErrInvalidInput)
	}
	now = now.UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	supSlotCID, err := s.canonicalID(KindCitation, supersessionSlotKey(forecastEventID))
	if err != nil {
		return HorizonSettlement{}, prominenceWitnessSummary{}, err
	}

	for attempt := 0; attempt < 2; attempt++ {
		snap, release, err := s.AcquireSharedSnapshot(ctx)
		if err != nil {
			return HorizonSettlement{}, prominenceWitnessSummary{}, err
		}
		defer release()
		if existing, ok := snap.Settlements[forecastEventID]; ok {
			return existing, prominenceWitnessSummary{}, nil
		}
		fc, ok := snap.Events[forecastEventID]
		if !ok {
			return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: forecast %s", ErrNotFound, forecastEventID)
		}
		if fc.Envelope.Stroke != StrokeForecast && fc.Envelope.Stroke != StrokeLesson {
			return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: event %s is not a forecast or lesson", ErrInvalidInput, forecastEventID)
		}
		if IsCaptureCompressionEvent(fc) {
			return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: capture compression event %s is scored via %s, not horizon settlement", ErrInvalidInput, forecastEventID, ScoreTextureVsCapture)
		}
		horizon := fc.EffectiveHorizon()
		if horizon.IsZero() {
			return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: forecast %s has no horizon", ErrInvalidInput, forecastEventID)
		}
		grace := fc.EffectiveGrace()
		if !now.After(horizon.Add(grace)) {
			return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: %s <= %s + %s", ErrBeforeGrace, now.Format(time.RFC3339), horizon.Format(time.RFC3339), grace)
		}

		var (
			liveMet         bool
			witnessSourceID string
			witnessEventID  string
			superseded      bool
			witnessSummary  prominenceWitnessSummary
		)
		if IsBeatValueForecastEvent(fc) {
			vchk, err := BeatValueCheck(snap, forecastEventID, now)
			if err != nil {
				return HorizonSettlement{}, prominenceWitnessSummary{}, err
			}
			liveMet = vchk.LiveMet
			witnessSourceID = vchk.WitnessSourceID
			witnessEventID = vchk.WitnessEventID
			superseded = vchk.Superseded
		} else if IsProminenceEvent(fc) {
			var pchk ProminenceCheckResult
			var checkErr error
			if measureProminenceWitness {
				pchk, witnessSummary, checkErr = prominenceCheckWithWitnessSummary(snap, forecastEventID, now)
			} else {
				pchk, checkErr = ProminenceCheck(snap, forecastEventID, now)
			}
			if checkErr != nil {
				return HorizonSettlement{}, prominenceWitnessSummary{}, checkErr
			}
			liveMet = pchk.LiveMet
			witnessSourceID = pchk.WitnessSourceID
			witnessEventID = pchk.WitnessEventID
			superseded = pchk.Superseded
		} else {
			chk, err := CheckForecast(snap, forecastEventID)
			if err != nil {
				return HorizonSettlement{}, prominenceWitnessSummary{}, err
			}
			liveMet = chk.LiveMet
			witnessSourceID = chk.WitnessSourceID
			witnessEventID = chk.WitnessEventID
			superseded = chk.Superseded
		}
		release()
		verdict := VerdictLapsed
		if liveMet {
			verdict = VerdictMet
		}
		settlement := HorizonSettlement{
			ForecastEventID: forecastEventID,
			Horizon:         horizon,
			GraceBuffer:     grace,
			SettledAt:       now,
			Verdict:         verdict,
			WitnessSourceID: witnessSourceID,
			WitnessEventID:  witnessEventID,
			Superseded:      superseded,
			ShouldWake:      !superseded,
		}
		obj, err := s.marshalObject(KindSettlement, forecastEventID, settlement, map[string]any{
			"forecast_event_id": forecastEventID,
			"verdict":           string(verdict),
		}, now)
		if err != nil {
			return HorizonSettlement{}, prominenceWitnessSummary{}, err
		}

		conditions := []objectgraph.ObjectCondition{
			{CanonicalID: obj.CanonicalID, Exists: false},
		}
		if !superseded {
			// Ensure no concurrent Call superseded forecastEventID after Snapshot.
			conditions = append(conditions, objectgraph.ObjectCondition{
				CanonicalID: supSlotCID,
				Exists:      false,
			})
		}

		err = s.commitConditional(ctx, conditions, objectgraph.Batch{
			Objects: []objectgraph.Object{obj},
		})
		if errors.Is(err, ErrConflict) {
			// Either another settler stamped first or a concurrent Call
			// superseded forecastEventID; re-read on next iteration.
			if existingObj, getErr := s.backend.LoadObject(ctx, obj.CanonicalID); getErr == nil && !existingObj.Tombstone {
				var winner HorizonSettlement
				if decErr := json.Unmarshal(existingObj.Body, &winner); decErr != nil {
					return HorizonSettlement{}, prominenceWitnessSummary{}, decErr
				}
				return winner, prominenceWitnessSummary{}, nil
			}
			continue
		}
		if err != nil {
			return HorizonSettlement{}, prominenceWitnessSummary{}, err
		}
		return settlement, witnessSummary, nil
	}
	return HorizonSettlement{}, prominenceWitnessSummary{}, fmt.Errorf("%w: settlement raced with concurrent supersession on %s", ErrConflict, forecastEventID)
}

func newWorldSnapshot() *Snapshot {
	return &Snapshot{
		Entities:      make(map[string]Entity),
		Sources:       make(map[string]Source),
		Events:        make(map[string]Event),
		Backings:      make(map[string]Backing),
		Citations:     make(map[string]Citation),
		Supersessions: make(map[string]string),
		Settlements:   make(map[string]HorizonSettlement),
		backingHashes: make(map[string]string),
	}
}
