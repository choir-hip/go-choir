package worldmachine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
// objectgraph.Store (MemoryStore, guest SQLStore, or corpus ObjectGraphStore).
type Store struct {
	mu    sync.Mutex
	og    objectgraph.Store
	scope Scope
}

// NewStore creates a world-machine store backed by og under scope.
func NewStore(og objectgraph.Store, scope Scope) *Store {
	return &Store{
		og:    og,
		scope: Scope{OwnerID: strings.TrimSpace(scope.OwnerID), ComputerID: strings.TrimSpace(scope.ComputerID)},
	}
}

func (s *Store) checkReady() error {
	if s == nil || s.og == nil {
		return fmt.Errorf("%w: nil objectgraph store", ErrInvalidInput)
	}
	if s.scope.OwnerID == "" {
		return fmt.Errorf("%w: scope owner_id is required", ErrInvalidInput)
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

// commitConditional applies conditions + batch atomically. When the underlying
// objectgraph.Store implements ConditionalBatchStore (e.g. SQLStore), every
// condition and write executes in one database transaction. Otherwise it checks
// CheckWriteAs and conditions under s.mu before applying objects and edges.
func (s *Store) commitConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	if len(conditions) > 1 {
		sort.Slice(conditions, func(i, j int) bool {
			return conditions[i].CanonicalID < conditions[j].CanonicalID
		})
	}
	if cbs, ok := s.og.(objectgraph.ConditionalBatchStore); ok {
		err := cbs.PutBatchConditional(ctx, conditions, batch)
		if errors.Is(err, objectgraph.ErrConflict) {
			return fmt.Errorf("%w: %v", ErrConflict, err)
		}
		return err
	}
	if err := objectgraph.CheckWriteAs(ctx, batch.Objects, batch.Edges); err != nil {
		return err
	}
	for _, cond := range conditions {
		existing, err := s.og.GetObject(ctx, cond.CanonicalID)
		if !cond.Exists {
			if err == nil && !existing.Tombstone {
				return fmt.Errorf("%w: object %s already exists", ErrConflict, cond.CanonicalID)
			}
			if err != nil && !errors.Is(err, objectgraph.ErrNotFound) {
				return err
			}
			continue
		}
		if err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				return fmt.Errorf("%w: object %s missing", ErrConflict, cond.CanonicalID)
			}
			return err
		}
		if existing.Tombstone {
			return fmt.Errorf("%w: object %s tombstoned", ErrConflict, cond.CanonicalID)
		}
		if cond.ExpectedContentHash != "" && existing.ContentHash != cond.ExpectedContentHash {
			return fmt.Errorf("%w: object %s content hash mismatch", ErrConflict, cond.CanonicalID)
		}
		if cond.ExpectedVersionID != "" && existing.VersionID != cond.ExpectedVersionID {
			return fmt.Errorf("%w: object %s version mismatch", ErrConflict, cond.CanonicalID)
		}
	}
	for _, obj := range batch.Objects {
		if err := s.og.PutObject(ctx, obj); err != nil {
			return err
		}
	}
	for _, edge := range batch.Edges {
		if err := s.og.PutEdge(ctx, edge); err != nil {
			return err
		}
	}
	return nil
}

// Snapshot reads all stored world-machine relations in this scope. On SQLStore
// this runs inside a single serializable read transaction via ReadObjectSnapshot.
func (s *Store) Snapshot(ctx context.Context) (*Snapshot, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	snap := &Snapshot{
		Entities:    make(map[string]Entity),
		Sources:     make(map[string]Source),
		Events:      make(map[string]Event),
		Backings:    make(map[string]Backing),
		Citations:   make(map[string]Citation),
		Settlements: make(map[string]HorizonSettlement),
	}

	var objs []objectgraph.Object
	if ss, ok := s.og.(objectgraph.SnapshotStore); ok && s.scope.ComputerID != "" {
		all, err := ss.ReadObjectSnapshot(ctx, s.scope.OwnerID, s.scope.ComputerID)
		if err != nil {
			return nil, fmt.Errorf("read objectgraph snapshot: %w", err)
		}
		objs = all
	} else {
		live := false
		for _, kind := range []objectgraph.ObjectKind{KindEntity, KindSource, KindEvent, KindBacking, KindCitation, KindSettlement} {
			rows, err := s.og.ListObjects(ctx, objectgraph.ListFilter{
				Kind:       kind,
				OwnerID:    s.scope.OwnerID,
				ComputerID: s.scope.ComputerID,
				Limit:      1 << 30,
				Tombstone:  &live,
			})
			if err != nil {
				return nil, fmt.Errorf("list %s: %w", kind, err)
			}
			objs = append(objs, rows...)
		}
	}

	for _, obj := range objs {
		if obj.Tombstone {
			continue
		}
		switch obj.ObjectKind {
		case KindEntity:
			var e Entity
			if err := json.Unmarshal(obj.Body, &e); err != nil {
				return nil, fmt.Errorf("decode entity %s: %w", obj.CanonicalID, err)
			}
			snap.Entities[e.ID] = e
		case KindSource:
			var src Source
			if err := json.Unmarshal(obj.Body, &src); err != nil {
				return nil, fmt.Errorf("decode source %s: %w", obj.CanonicalID, err)
			}
			snap.Sources[src.ID] = src
		case KindEvent:
			var ev Event
			if err := json.Unmarshal(obj.Body, &ev); err != nil {
				return nil, fmt.Errorf("decode event %s: %w", obj.CanonicalID, err)
			}
			snap.Events[ev.Envelope.ID] = ev
		case KindBacking:
			var b Backing
			if err := json.Unmarshal(obj.Body, &b); err != nil {
				return nil, fmt.Errorf("decode backing %s: %w", obj.CanonicalID, err)
			}
			snap.Backings[b.SourceID] = b
		case KindCitation:
			var c Citation
			if err := json.Unmarshal(obj.Body, &c); err != nil {
				return nil, fmt.Errorf("decode citation %s: %w", obj.CanonicalID, err)
			}
			snap.Citations[citationKey(c.FromEventID, c.ToEventID)] = c
		case KindSettlement:
			var st HorizonSettlement
			if err := json.Unmarshal(obj.Body, &st); err != nil {
				return nil, fmt.Errorf("decode settlement %s: %w", obj.CanonicalID, err)
			}
			snap.Settlements[st.ForecastEventID] = st
		}
	}
	return snap, nil
}

// PutEntity writes an entity(id) record append-once (idempotent if identical).
func (s *Store) PutEntity(ctx context.Context, e Entity) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	e.ID = strings.TrimSpace(e.ID)
	if e.ID == "" {
		return fmt.Errorf("%w: entity id is required", ErrInvalidInput)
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

	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: entity %s", ErrAlreadyExists, e.ID)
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

	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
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
	ev.Envelope.SupersedesEventID = strings.TrimSpace(ev.Envelope.SupersedesEventID)

	// Normalize Horizon / GraceBuffer onto Envelope so sealed forecasts retain
	// horizon routing without opening Payload.
	if ev.Payload != nil && ev.Payload.Claim != nil {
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
	if ev.Envelope.GraceBuffer < 0 {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: negative grace_buffer", ErrInvalidInput)
	}

	if ev.Envelope.Sealed {
		if strings.TrimSpace(ev.Envelope.PayloadDigest) == "" {
			if ev.Payload == nil {
				return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: sealed event requires payload_digest", ErrInvalidInput)
			}
			d, err := computePayloadDigest(ev.Payload)
			if err != nil {
				return Event{}, objectgraph.Object{}, nil, err
			}
			ev.Envelope.PayloadDigest = d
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
	_, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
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

	if _, err := s.og.GetObject(ctx, srcCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: source %s", ErrNotFound, sourceID)
		}
		return err
	}
	evObj, err := s.og.GetObject(ctx, evCID)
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
	if existing, err := s.og.GetObject(ctx, backingObj.CanonicalID); err == nil && !existing.Tombstone {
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

	snap, err := s.Snapshot(ctx)
	if err != nil {
		return err
	}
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
	for srcID, b := range snap.Backings {
		if b.EventID == fromEventID {
			currentOfFrom[srcID] = b
		}
	}
	if len(moveIDs) >= len(currentOfFrom) {
		return fmt.Errorf("%w: split must move a strict proper subset (%d of %d)", ErrInvalidInput, len(moveIDs), len(currentOfFrom))
	}

	conditions := []objectgraph.ObjectCondition{
		{CanonicalID: newEvObj.CanonicalID, Exists: false},
	}
	batch := objectgraph.Batch{
		Objects: []objectgraph.Object{newEvObj},
		Edges:   newEvEdges,
	}

	for _, srcID := range moveIDs {
		if _, ok := currentOfFrom[srcID]; !ok {
			return fmt.Errorf("%w: source %s does not back event %s", ErrInvalidInput, srcID, fromEventID)
		}
		bCID, err := s.canonicalID(KindBacking, srcID)
		if err != nil {
			return err
		}
		existingObj, err := s.og.GetObject(ctx, bCID)
		if err != nil {
			return err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{
			CanonicalID:         bCID,
			Exists:              true,
			ExpectedContentHash: existingObj.ContentHash,
		})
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

	snap, err := s.Snapshot(ctx)
	if err != nil {
		return err
	}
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
		existingObj, err := s.og.GetObject(ctx, bCID)
		if err != nil {
			return err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{
			CanonicalID:         bCID,
			Exists:              true,
			ExpectedContentHash: existingObj.ContentHash,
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

	return s.commitConditional(ctx, conditions, batch)
}

// Call writes a claim-backed event (past, nowcast, or forecast), validates any
// R92 supersession chain atomically, and writes its wm_joins (and supersedes
// citation) in one batch.
func (s *Store) Call(ctx context.Context, ev Event) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if ev.Envelope.BackingKind != BackingClaim {
		return fmt.Errorf("%w: Call requires backing_kind=%s", ErrInvalidInput, BackingClaim)
	}
	if ev.Envelope.Stroke == StrokeForecast {
		if len(normalizeIDs(ev.Envelope.JoinedEntities)) == 0 {
			return fmt.Errorf("%w: forecast must join at least one entity", ErrInvalidInput)
		}
		if ev.EffectiveHorizon().IsZero() {
			return fmt.Errorf("%w: forecast requires a non-zero horizon", ErrInvalidInput)
		}
		if !ev.Envelope.Sealed {
			if ev.Payload == nil || ev.Payload.Claim == nil {
				return fmt.Errorf("%w: unsealed forecast requires payload.claim", ErrInvalidInput)
			}
			if !validProb(ev.Payload.Claim.Probability) {
				return fmt.Errorf("%w: forecast probability out of [0,1]", ErrInvalidInput)
			}
		}
	} else if !ev.Envelope.Sealed && ev.Payload != nil && ev.Payload.Claim != nil {
		if !validProb(ev.Payload.Claim.Probability) {
			return fmt.Errorf("%w: claim probability out of [0,1]", ErrInvalidInput)
		}
	}

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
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
	// author, not already superseded, and not yet settled.
	if supID := ev.Envelope.SupersedesEventID; supID != "" {
		if supID == ev.Envelope.ID {
			return fmt.Errorf("%w: forecast cannot supersede itself", ErrInvalidInput)
		}
		snap, err := s.Snapshot(ctx)
		if err != nil {
			return err
		}
		target, ok := snap.Events[supID]
		if !ok {
			return fmt.Errorf("%w: superseded forecast %s", ErrNotFound, supID)
		}
		if target.Envelope.Stroke != StrokeForecast {
			return fmt.Errorf("%w: superseded event %s is not a forecast", ErrInvalidInput, supID)
		}
		if target.Envelope.AuthorEntityID != ev.Envelope.AuthorEntityID {
			return fmt.Errorf("%w: supersession requires same author (%s != %s)", ErrInvalidInput, ev.Envelope.AuthorEntityID, target.Envelope.AuthorEntityID)
		}
		if _, settled := snap.Settlements[supID]; settled {
			return fmt.Errorf("%w: cannot supersede settled forecast %s", ErrInvalidInput, supID)
		}
		for _, other := range snap.Events {
			if other.Envelope.SupersedesEventID == supID {
				return fmt.Errorf("%w: forecast %s is already superseded by %s", ErrConflict, supID, other.Envelope.ID)
			}
		}

		cite := Citation{
			FromEventID:    ev.Envelope.ID,
			ToEventID:      supID,
			Kind:           "supersedes",
			CreatedAt:      ev.Envelope.CreatedAt,
			AuthorEntityID: ev.Envelope.AuthorEntityID,
		}
		citeObj, citeEdge, err := s.buildCitation(cite)
		if err != nil {
			return err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: citeObj.CanonicalID, Exists: false})
		batch.Objects = append(batch.Objects, citeObj)
		batch.Edges = append(batch.Edges, citeEdge)
	}

	return s.commitConditional(ctx, conditions, batch)
}

func (s *Store) buildCitation(c Citation) (objectgraph.Object, objectgraph.Edge, error) {
	c.FromEventID = strings.TrimSpace(c.FromEventID)
	c.ToEventID = strings.TrimSpace(c.ToEventID)
	c.Kind = strings.TrimSpace(c.Kind)
	if c.FromEventID == "" || c.ToEventID == "" || c.FromEventID == c.ToEventID {
		return objectgraph.Object{}, objectgraph.Edge{}, fmt.Errorf("%w: distinct from_event_id and to_event_id are required", ErrInvalidInput)
	}
	if c.Kind == "" {
		c.Kind = "cites"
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
	obj, err := s.marshalObject(KindCitation, citationKey(c.FromEventID, c.ToEventID), c, map[string]any{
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
func (s *Store) Cite(ctx context.Context, c Citation) error {
	if err := s.checkReady(); err != nil {
		return err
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

	if _, err := s.og.GetObject(ctx, fromCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: from event %s", ErrNotFound, c.FromEventID)
		}
		return err
	}
	if _, err := s.og.GetObject(ctx, toCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: to event %s", ErrNotFound, c.ToEventID)
		}
		return err
	}
	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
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
	if ev.Payload == nil || ev.Payload.Lesson == nil || strings.TrimSpace(ev.Payload.Lesson.Text) == "" {
		return fmt.Errorf("%w: lesson payload with non-empty text is required", ErrInvalidInput)
	}
	if ev.Payload.Claim == nil || !validProb(ev.Payload.Claim.Probability) || ev.EffectiveHorizon().IsZero() {
		return fmt.Errorf("%w: every lesson must carry its own forecast claim with probability in [0,1] and non-zero horizon (R55)", ErrInvalidInput)
	}
	if strings.TrimSpace(ev.Payload.Lesson.ScopeDeskID) == "" {
		ev.Payload.Lesson.ScopeDeskID = ev.Envelope.AuthorEntityID
	}
	ev.Payload.Lesson.TargetEntities = normalizeIDs(ev.Payload.Lesson.TargetEntities)
	ev.Payload.Lesson.RetractsLessonID = strings.TrimSpace(ev.Payload.Lesson.RetractsLessonID)

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	allCited := append([]string{}, citedEventIDs...)
	if ev.Payload.Lesson.RetractsLessonID != "" {
		allCited = append(allCited, ev.Payload.Lesson.RetractsLessonID)
	}
	allCited = normalizeIDs(allCited)

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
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
		if _, err := s.og.GetObject(ctx, targetCID); err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				return fmt.Errorf("%w: cited event %s", ErrNotFound, cid)
			}
			return err
		}
		kind := "lesson_evidence"
		if cid == ev.Payload.Lesson.RetractsLessonID {
			kind = "retracts_lesson"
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
// R35-R38) citing the target forecast. Enforces self vs. external separation:
// ScoreSelf requires scorer == forecast author; external directions require
// scorer != forecast author.
func (s *Store) RecordScore(ctx context.Context, ev Event) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	if ev.Envelope.BackingKind != BackingEvents || ev.Payload == nil || ev.Payload.Score == nil {
		return fmt.Errorf("%w: RecordScore requires backing_kind=%s and payload.score", ErrInvalidInput, BackingEvents)
	}
	sc := ev.Payload.Score
	sc.ForecastEventID = strings.TrimSpace(sc.ForecastEventID)
	sc.ScorerEntityID = strings.TrimSpace(sc.ScorerEntityID)
	sc.SubjectEntityID = strings.TrimSpace(sc.SubjectEntityID)
	if sc.ForecastEventID == "" || sc.ScorerEntityID == "" || !validScoreDirection(sc.Direction) || !validProb(sc.Value) {
		return fmt.Errorf("%w: valid forecast_event_id, scorer_entity_id, direction, and value in [0,1] are required", ErrInvalidInput)
	}
	if sc.ScorerEntityID != strings.TrimSpace(ev.Envelope.AuthorEntityID) {
		return fmt.Errorf("%w: score scorer_entity_id must match event author_entity_id", ErrInvalidInput)
	}
	if sc.Weight < 0 {
		return fmt.Errorf("%w: score weight must be non-negative", ErrInvalidInput)
	}

	ev, obj, edges, err := s.prepareEvent(ev)
	if err != nil {
		return err
	}

	fcCID, err := s.canonicalID(KindEvent, sc.ForecastEventID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fcObj, err := s.og.GetObject(ctx, fcCID)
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
	if sc.Direction == ScoreSelf && sc.ScorerEntityID != fc.Envelope.AuthorEntityID {
		return fmt.Errorf("%w: ScoreSelf requires scorer == forecast author (%s != %s)", ErrInvalidInput, sc.ScorerEntityID, fc.Envelope.AuthorEntityID)
	}
	if sc.Direction.IsExternal() && sc.ScorerEntityID == fc.Envelope.AuthorEntityID && sc.Direction != ScoreTextureVsCapture {
		return fmt.Errorf("%w: external score %s cannot be written by forecast author %s", ErrInvalidInput, sc.Direction, sc.ScorerEntityID)
	}
	if sc.SubjectEntityID == "" {
		sc.SubjectEntityID = fc.Envelope.AuthorEntityID
		ev, obj, edges, err = s.prepareEvent(ev)
		if err != nil {
			return err
		}
	}

	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: score event %s", ErrAlreadyExists, ev.Envelope.ID)
	}

	citeObj, citeEdge, err := s.buildCitation(Citation{
		FromEventID:    ev.Envelope.ID,
		ToEventID:      sc.ForecastEventID,
		Kind:           "score_of",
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
	col := ev.Payload.Collision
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

	if _, err := s.og.GetObject(ctx, srcCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: capture source %s", ErrNotFound, col.CaptureSourceID)
		}
		return err
	}
	if _, err := s.og.GetObject(ctx, targetCID); err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return fmt.Errorf("%w: target event %s", ErrNotFound, col.TargetEventID)
		}
		return err
	}
	if existing, err := s.og.GetObject(ctx, obj.CanonicalID); err == nil && !existing.Tombstone {
		if bytes.Equal(existing.Body, obj.Body) {
			return nil
		}
		return fmt.Errorf("%w: collision event %s", ErrAlreadyExists, ev.Envelope.ID)
	}

	citeObj, citeEdge, err := s.buildCitation(Citation{
		FromEventID:    ev.Envelope.ID,
		ToEventID:      col.TargetEventID,
		Kind:           "collision_" + string(col.Relation),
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
func (s *Store) SettleAtHorizon(ctx context.Context, forecastEventID string, now time.Time) (HorizonSettlement, error) {
	if err := s.checkReady(); err != nil {
		return HorizonSettlement{}, err
	}
	forecastEventID = strings.TrimSpace(forecastEventID)
	if forecastEventID == "" || now.IsZero() {
		return HorizonSettlement{}, fmt.Errorf("%w: forecast_event_id and now are required", ErrInvalidInput)
	}
	now = now.UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	snap, err := s.Snapshot(ctx)
	if err != nil {
		return HorizonSettlement{}, err
	}
	if existing, ok := snap.Settlements[forecastEventID]; ok {
		return existing, nil
	}
	fc, ok := snap.Events[forecastEventID]
	if !ok {
		return HorizonSettlement{}, fmt.Errorf("%w: forecast %s", ErrNotFound, forecastEventID)
	}
	if fc.Envelope.Stroke != StrokeForecast && fc.Envelope.Stroke != StrokeLesson {
		return HorizonSettlement{}, fmt.Errorf("%w: event %s is not a forecast or lesson", ErrInvalidInput, forecastEventID)
	}
	horizon := fc.EffectiveHorizon()
	if horizon.IsZero() {
		return HorizonSettlement{}, fmt.Errorf("%w: forecast %s has no horizon", ErrInvalidInput, forecastEventID)
	}
	grace := fc.EffectiveGrace()
	if !now.After(horizon.Add(grace)) {
		return HorizonSettlement{}, fmt.Errorf("%w: %s <= %s + %s", ErrBeforeGrace, now.Format(time.RFC3339), horizon.Format(time.RFC3339), grace)
	}

	chk, err := CheckForecast(snap, forecastEventID)
	if err != nil {
		return HorizonSettlement{}, err
	}
	verdict := VerdictLapsed
	if chk.LiveMet {
		verdict = VerdictMet
	}
	settlement := HorizonSettlement{
		ForecastEventID: forecastEventID,
		Horizon:         horizon,
		GraceBuffer:     grace,
		SettledAt:       now,
		Verdict:         verdict,
		WitnessSourceID: chk.WitnessSourceID,
		WitnessEventID:  chk.WitnessEventID,
		Superseded:      chk.Superseded,
		ShouldWake:      !chk.Superseded,
	}
	obj, err := s.marshalObject(KindSettlement, forecastEventID, settlement, map[string]any{
		"forecast_event_id": forecastEventID,
		"verdict":           string(verdict),
	}, now)
	if err != nil {
		return HorizonSettlement{}, err
	}

	err = s.commitConditional(ctx, []objectgraph.ObjectCondition{
		{CanonicalID: obj.CanonicalID, Exists: false},
	}, objectgraph.Batch{
		Objects: []objectgraph.Object{obj},
	})
	if errors.Is(err, ErrConflict) {
		// Another concurrent writer stamped first; read back the winner.
		existingObj, getErr := s.og.GetObject(ctx, obj.CanonicalID)
		if getErr != nil {
			return HorizonSettlement{}, err
		}
		var winner HorizonSettlement
		if decErr := json.Unmarshal(existingObj.Body, &winner); decErr != nil {
			return HorizonSettlement{}, decErr
		}
		return winner, nil
	}
	if err != nil {
		return HorizonSettlement{}, err
	}
	return settlement, nil
}
