package objectgraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// StagedStore collects conditional object-graph writes against a base store
// without writing to it until Commit. Reads see the base store overlaid with
// the staged objects, so a caller can compose world-machine, commitment,
// trajectory and learning-inbox writes and flush all of them in ONE existing
// SQLStore.PutBatchConditional transaction.
//
// Conditions are evaluated against the overlay as each staged write arrives.
// For each written or explicitly conditioned object, commit checks the
// first observed base identity. Reads alone add no SQL predicates. This is
// optimistic write protection, not a repeatable snapshot or an edge lock.
type StagedStore struct {
	baseRead  Store
	baseWrite Store

	mu             sync.Mutex
	objects        map[string]Object
	objectOrder    []string
	edges          map[string]Edge
	edgeOrder      []string
	skippedEdges   map[string]bool
	edgeBase       map[string]edgeObservation
	observed       map[string]ObjectCondition
	conditions     map[string]ObjectCondition
	conditionOrder []string
}

// NewStagedStore overlays writes over baseWrite and reads baseRead + staged
// objects. baseRead may be nil (falls back to baseWrite).
func NewStagedStore(baseRead, baseWrite Store) *StagedStore {
	if baseRead == nil {
		baseRead = baseWrite
	}
	return &StagedStore{
		skippedEdges: make(map[string]bool),
		edgeBase:     map[string]edgeObservation{},
		baseRead:     baseRead,
		baseWrite:    baseWrite,
		objects:      map[string]Object{},
		edges:        map[string]Edge{},
		observed:     map[string]ObjectCondition{},
		conditions:   map[string]ObjectCondition{},
	}
}

func (s *StagedStore) baseObject(ctx context.Context, id string) (Object, bool, error) {
	if s.baseRead == nil {
		return Object{}, false, fmt.Errorf("objectgraph staged: nil read store")
	}
	obj, err := s.baseRead.GetObject(ensureReader(ctx), id)
	if errors.Is(err, ErrNotFound) {
		s.observe(id, Object{}, false)
		return Object{}, false, nil
	}
	if err != nil {
		return Object{}, false, err
	}
	s.observe(id, obj, true)
	return obj, true, nil
}

// Called under mu. Save only immutable comparison fields, never bodies.
func (s *StagedStore) observe(id string, obj Object, exists bool) {
	if _, seen := s.observed[id]; seen {
		return
	}
	s.observed[id] = ObjectCondition{CanonicalID: id, Exists: exists, ExpectedVersionID: obj.VersionID, ExpectedContentHash: obj.ContentHash, AllowTombstone: obj.Tombstone}
}

// currentObject resolves id against staged writes first, then the base store.
func (s *StagedStore) currentObject(ctx context.Context, id string) (Object, bool, error) {
	if obj, ok := s.objects[id]; ok {
		return obj, true, nil
	}
	return s.baseObject(ctx, id)
}

func (s *StagedStore) rememberCondition(ctx context.Context, cond ObjectCondition) error {
	id := strings.TrimSpace(cond.CanonicalID)
	if id == "" {
		return fmt.Errorf("objectgraph staged: empty conditional canonical_id")
	}
	if _, ok := s.conditions[id]; ok {
		return nil
	}
	if _, ok := s.objects[id]; ok {
		// The object was created or first touched by an earlier staged write;
		// that write already recorded the base condition.
		return nil
	}
	if _, ok := s.observed[id]; !ok {
		if _, _, err := s.baseObject(ctx, id); err != nil {
			return err
		}
	}
	s.conditions[id] = s.observed[id]
	s.conditionOrder = append(s.conditionOrder, id)
	return nil
}

// checkCondition evaluates cond against the staged overlay + base.
func (s *StagedStore) checkCondition(ctx context.Context, cond ObjectCondition) error {
	id := strings.TrimSpace(cond.CanonicalID)
	if id == "" {
		return fmt.Errorf("objectgraph staged: empty conditional canonical_id")
	}
	obj, found, err := s.currentObject(ctx, id)
	if err != nil {
		return err
	}
	// Only overlay predicates may differ from the first base identity.
	// In particular, empty version/hash fields are SQL wildcards and
	// cannot safely stand in for a later explicit nonempty predicate.
	if _, staged := s.objects[id]; !staged {
		first := s.observed[id]
		if first.Exists != cond.Exists ||
			(cond.ExpectedVersionID != "" && first.ExpectedVersionID != cond.ExpectedVersionID) ||
			(cond.ExpectedContentHash != "" && first.ExpectedContentHash != cond.ExpectedContentHash) ||
			(first.AllowTombstone && !cond.AllowTombstone) {
			return fmt.Errorf("%w: condition incompatible with first read of %s", ErrConflict, id)
		}
	}
	switch {
	case !found && !cond.Exists:
		return nil
	case !found:
		return fmt.Errorf("%w: object %s does not exist", ErrConflict, id)
	case !cond.Exists:
		return fmt.Errorf("%w: object %s already exists", ErrConflict, id)
	case obj.Tombstone && !cond.AllowTombstone:
		return fmt.Errorf("%w: object %s tombstoned", ErrConflict, id)
	case cond.ExpectedVersionID != "" && obj.VersionID != cond.ExpectedVersionID:
		return fmt.Errorf("%w: object %s version is %q, expected %q", ErrConflict, id, obj.VersionID, cond.ExpectedVersionID)
	case cond.ExpectedContentHash != "" && obj.ContentHash != cond.ExpectedContentHash:
		return fmt.Errorf("%w: object %s content is %q, expected %q", ErrConflict, id, obj.ContentHash, cond.ExpectedContentHash)
	}
	return nil
}

func (s *StagedStore) stageObject(id string, obj Object) {
	if _, ok := s.objects[id]; !ok {
		s.objectOrder = append(s.objectOrder, id)
	}
	s.objects[id] = obj
}

// Edge rows have no version column. Preserve a value copy of the row,
// including metadata, so mutations by a reader cannot change the predicate.
type edgeObservation struct {
	id, from, to, metadata string
	kind                   EdgeKind
	created                time.Time
	tombstone              bool
	exists                 bool
}

func observedEdge(e Edge) edgeObservation {
	return edgeObservation{id: e.EdgeID, from: e.FromID, to: e.ToID, metadata: string(e.Metadata), kind: e.Kind, created: e.CreatedAt.UTC(), tombstone: e.Tombstone, exists: true}
}
func (s *StagedStore) rememberEdge(ctx context.Context, id string) error {
	if _, ok := s.edgeBase[id]; ok {
		return nil
	}
	base, ok := s.baseRead.(*SQLStore)
	if !ok || base == nil || base.db == nil {
		return fmt.Errorf("staged edges require a local SQL reader")
	}
	row, err := readEdgeObservation(ctx, base.db, id)
	if err != nil {
		return err
	}
	s.edgeBase[id] = row
	return nil
}

func (s *StagedStore) stageEdge(edge Edge) {
	if _, ok := s.edges[edge.EdgeID]; !ok {
		s.edgeOrder = append(s.edgeOrder, edge.EdgeID)
	}
	s.edges[edge.EdgeID] = edge
}

// GetObject reads a staged object when present, otherwise the base store.
func (s *StagedStore) GetObject(ctx context.Context, id string) (Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, found, err := s.currentObject(ctx, id)
	if err != nil {
		return Object{}, err
	}
	if !found {
		return Object{}, ErrNotFound
	}
	return obj, nil
}

// PutObject stages an unconditional object write.
func (s *StagedStore) PutObject(ctx context.Context, obj Object) error {
	if err := CheckWriteAs(ctx, []Object{obj}, nil); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.conditions[obj.CanonicalID]; !ok {
		if err := s.rememberCondition(ctx, ObjectCondition{CanonicalID: obj.CanonicalID}); err != nil {
			return err
		}
	}
	s.stageObject(obj.CanonicalID, obj)
	return nil
}

// InsertObjectIfAbsent stages object only when canonical id is absent.
func (s *StagedStore) InsertObjectIfAbsent(ctx context.Context, obj Object) (bool, error) {
	if err := CheckWriteAs(ctx, []Object{obj}, nil); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, found, err := s.currentObject(ctx, obj.CanonicalID)
	if err != nil {
		return false, err
	}
	if _, staged := s.objects[obj.CanonicalID]; staged {
		return false, nil
	}
	if s.observed[obj.CanonicalID].Exists != found {
		return false, fmt.Errorf("%w: existence changed for %s", ErrConflict, obj.CanonicalID)
	}
	if err := s.rememberCondition(ctx, ObjectCondition{CanonicalID: obj.CanonicalID, Exists: found}); err != nil {
		return false, err
	}
	if found {
		return false, nil
	}
	s.stageObject(obj.CanonicalID, obj)
	return true, nil
}

// PutEdge stages an edge write.
func (s *StagedStore) PutEdge(ctx context.Context, edge Edge) error {
	if err := CheckWriteAs(ctx, nil, []Edge{edge}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rememberEdge(ctx, edge.EdgeID); err != nil {
		return err
	}
	s.stageEdge(edge)
	return nil
}

// InsertEdgeIfAbsent stages the edge when its id is new.
func (s *StagedStore) InsertEdgeIfAbsent(ctx context.Context, edge Edge) error {
	if err := CheckWriteAs(ctx, nil, []Edge{edge}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rememberEdge(ctx, edge.EdgeID); err != nil {
		return err
	}
	if _, ok := s.edges[edge.EdgeID]; !ok {
		if s.edgeBase[edge.EdgeID].exists {
			s.skippedEdges[edge.EdgeID] = true
		} else {
			s.stageEdge(edge)
		}
	}
	return nil
}

// DeleteObject stages a tombstone over an existing object.
func (s *StagedStore) DeleteObject(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, found, err := s.currentObject(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if !obj.Tombstone {
		if err := s.rememberCondition(ctx, ObjectCondition{CanonicalID: id}); err != nil {
			return err
		}
		obj.Tombstone = true
		obj.UpdatedAt = time.Now().UTC()
		s.stageObject(id, obj)
	}
	return nil
}

// ListObjects merges base rows with the staged overlay.
func (s *StagedStore) ListObjects(ctx context.Context, filter ListFilter) ([]Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base, err := s.baseRead.ListObjects(ensureReader(ctx), filter)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Object, len(base)+len(s.objects))
	for _, obj := range base {
		s.observe(obj.CanonicalID, obj, true)
		byID[obj.CanonicalID] = obj
	}
	for id, obj := range s.objects {
		if objectMatches(obj, filter) {
			byID[id] = obj
		} else if _, existed := byID[id]; existed {
			delete(byID, id)
		}
	}
	out := make([]Object, 0, len(byID))
	for _, obj := range byID {
		out = append(out, obj)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].CanonicalID < out[j].CanonicalID
	})
	limit := NormalizedLimit(filter.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ListEdges merges base edges with staged edges.
func (s *StagedStore) ListEdges(ctx context.Context, filter EdgeFilter) ([]Edge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base, err := s.baseRead.ListEdges(ensureReader(ctx), filter)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Edge, len(base)+len(s.edges))
	for _, edge := range base {
		if _, ok := s.edgeBase[edge.EdgeID]; !ok {
			s.edgeBase[edge.EdgeID] = observedEdge(edge)
		}
		byID[edge.EdgeID] = edge
	}
	for id, edge := range s.edges {
		if edgeMatches(edge, filter) {
			byID[id] = edge
		} else if _, existed := byID[id]; existed {
			delete(byID, id)
		}
	}
	out := make([]Edge, 0, len(byID))
	for _, edge := range byID {
		out = append(out, edge)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].EdgeID < out[j].EdgeID
	})
	limit := NormalizedLimit(filter.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ReadObjectSnapshotFiltered returns base rows of the requested scope/kinds
// overlaid with staged rows, in canonical-id order.
func (s *StagedStore) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) ([]Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	var base []Object
	var err error
	switch src := s.baseRead.(type) {
	case FilteredSnapshotStore:
		base, err = src.ReadObjectSnapshotFiltered(ensureReader(ctx), ownerID, computerID, kinds, keep)
	case SnapshotStore:
		base, err = src.ReadObjectSnapshot(ensureReader(ctx), ownerID, computerID)
		if err == nil {
			base = filterSnapshotObjects(base, kinds, keep)
		}
	default:
		live := false
		for _, kind := range kinds {
			rows, lerr := s.baseRead.ListObjects(ensureReader(ctx), ListFilter{Kind: kind, OwnerID: ownerID, ComputerID: computerID, Limit: 1 << 30, Tombstone: &live})
			if lerr != nil {
				err = lerr
				break
			}
			base = append(base, rows...)
		}
	}
	if err != nil {
		return nil, err
	}
	kindSet := make(map[ObjectKind]bool, len(kinds))
	for _, k := range kinds {
		kindSet[k] = true
	}
	byID := make(map[string]Object, len(base)+len(s.objects))
	for _, obj := range base {
		s.observe(obj.CanonicalID, obj, true)
		byID[obj.CanonicalID] = obj
	}
	for id, obj := range s.objects {
		if obj.OwnerID != ownerID || obj.ComputerID != computerID {
			continue
		}
		if len(kindSet) > 0 && !kindSet[obj.ObjectKind] {
			continue
		}
		if keep != nil && !keep(obj.ObjectKind, obj.Metadata) {
			continue
		}
		if obj.Tombstone {
			delete(byID, id)
			continue
		}
		byID[id] = obj
	}
	out := make([]Object, 0, len(byID))
	for _, obj := range byID {
		if obj.Tombstone {
			continue
		}
		out = append(out, obj)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CanonicalID < out[j].CanonicalID })
	return out, nil
}

func filterSnapshotObjects(in []Object, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) []Object {
	kindSet := make(map[ObjectKind]bool, len(kinds))
	for _, k := range kinds {
		kindSet[k] = true
	}
	out := make([]Object, 0, len(in))
	for _, obj := range in {
		if len(kindSet) > 0 && !kindSet[obj.ObjectKind] {
			continue
		}
		if keep != nil && !keep(obj.ObjectKind, obj.Metadata) {
			continue
		}
		if obj.Tombstone {
			continue
		}
		out = append(out, obj)
	}
	return out
}

// ReadObjectSnapshot implements SnapshotStore.
func (s *StagedStore) ReadObjectSnapshot(ctx context.Context, ownerID, computerID string) ([]Object, error) {
	var kinds []ObjectKind
	return s.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, nil)
}

// PutBatch stages an unconditional batch.
func (s *StagedStore) PutBatch(ctx context.Context, batch Batch) error {
	return s.PutBatchConditional(ctx, nil, batch)
}

// PutBatchConditional checks conditions against the overlay and stages the
// mutations without touching the base store.
func (s *StagedStore) PutBatchConditional(ctx context.Context, conditions []ObjectCondition, batch Batch) error {
	if err := CheckWriteAs(ctx, batch.Objects, batch.Edges); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Validate in a scratch overlay proportional to this batch. Earlier
	// staged objects and first observations remain authoritative. Nothing
	// mutates the caller's stage until every read and condition succeeds.
	pending := NewStagedStore(s.baseRead, s.baseWrite)
	pending.objects = s.objects
	inherit := func(id string) {
		if first, ok := s.observed[id]; ok {
			pending.observed[id] = first
		}
	}
	for _, cond := range conditions {
		inherit(strings.TrimSpace(cond.CanonicalID))
	}
	for _, obj := range batch.Objects {
		inherit(obj.CanonicalID)
	}
	for _, edge := range batch.Edges {
		if first, ok := s.edgeBase[edge.EdgeID]; ok {
			pending.edgeBase[edge.EdgeID] = first
		}
	}
	for _, edge := range batch.Edges {
		if err := pending.rememberEdge(ctx, edge.EdgeID); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, cond := range conditions {
		id := strings.TrimSpace(cond.CanonicalID)
		if id == "" {
			return fmt.Errorf("objectgraph staged: empty conditional canonical_id")
		}
		if seen[id] {
			return fmt.Errorf("objectgraph staged: duplicate condition %s", id)
		}
		seen[id] = true
		if err := pending.checkCondition(ctx, cond); err != nil {
			return err
		}
		if err := pending.rememberCondition(ctx, cond); err != nil {
			return err
		}
	}
	for _, obj := range batch.Objects {
		if _, ok := s.conditions[obj.CanonicalID]; !ok {
			if err := pending.rememberCondition(ctx, ObjectCondition{CanonicalID: obj.CanonicalID}); err != nil {
				return err
			}
		}
	}
	for id, first := range pending.observed {
		s.observed[id] = first
	}
	for id, first := range pending.edgeBase {
		s.edgeBase[id] = first
	}
	for _, id := range pending.conditionOrder {
		if _, ok := s.conditions[id]; !ok {
			s.conditions[id] = pending.conditions[id]
			s.conditionOrder = append(s.conditionOrder, id)
		}
	}
	for _, obj := range batch.Objects {
		s.stageObject(obj.CanonicalID, obj)
	}
	for _, edge := range batch.Edges {
		s.stageEdge(edge)
	}
	return nil
}

// StagedCount reports how many objects/edges are pending.
func (s *StagedStore) StagedCount() (objects, edges int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects), len(s.edges)
}

// Commit flushes every staged object, edge and base condition in one atomic
// PutBatchConditional on target. An empty stage commits nothing.
func (s *StagedStore) Commit(ctx context.Context, target ConditionalBatchStore) error {
	if target == nil {
		return fmt.Errorf("objectgraph staged: nil commit target")
	}
	s.mu.Lock()
	conditions := make([]ObjectCondition, 0, len(s.conditionOrder))
	for _, id := range s.conditionOrder {
		conditions = append(conditions, s.conditions[id])
	}
	objects := make([]Object, 0, len(s.objectOrder))
	for _, id := range s.objectOrder {
		objects = append(objects, s.objects[id])
	}
	edges := make([]Edge, 0, len(s.edgeOrder))
	checks := make([]edgeObservation, 0, len(s.edgeOrder))
	for _, id := range s.edgeOrder {
		checks = append(checks, s.edgeBase[id])
		edges = append(edges, s.edges[id])
	}
	for id := range s.skippedEdges {
		if _, written := s.edges[id]; !written {
			checks = append(checks, s.edgeBase[id])
		}
	}
	s.mu.Unlock()
	if len(objects) == 0 && len(checks) == 0 && len(conditions) == 0 {
		return nil
	}
	sort.Slice(checks, func(i, j int) bool { return checks[i].id < checks[j].id })
	sort.Slice(conditions, func(i, j int) bool { return conditions[i].CanonicalID < conditions[j].CanonicalID })
	batch := Batch{Objects: objects, Edges: edges}
	if len(checks) == 0 {
		return target.PutBatchConditional(ctx, conditions, batch)
	}
	db, ok := target.(*SQLStore)
	if !ok {
		return fmt.Errorf("staged edges require local SQL commit")
	}
	if err := CheckWriteAs(ctx, objects, edges); err != nil {
		return err
	}
	return db.putBatchCheckedEdges(ctx, conditions, batch, checks)
}

// Close is a no-op; the staged store owns no resources.
func (s *StagedStore) Close() error { return nil }

// PendingObjects returns staged writes of one kind without scanning base history.
func (s *StagedStore) PendingObjects(kind ObjectKind) []Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Object
	for _, id := range s.objectOrder {
		if obj := s.objects[id]; obj.ObjectKind == kind {
			out = append(out, obj)
		}
	}
	return out
}
