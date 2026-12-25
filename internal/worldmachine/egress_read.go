package worldmachine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// EgressReadBundle is the four-stroke bundle of one egress read with expect:
// the author and host-rule scorer entities, the forecast Call, the outcome
// OpenOutcomeEvent, the Arriving Source, its Attach to the outcome, and the
// RecordScore. RecordEgressRead commits every new record of the bundle in one
// atomic conditional batch, preserving the individual methods' validation,
// object ids, conditions and Law L1/L4/L8/L9 invariants.
type EgressReadBundle struct {
	Entities []Entity
	Forecast Event
	Outcome  Event
	Source   Source
	// Attach names the source and outcome event backs(source, event) attaches.
	// Empty values default to Source.ID and Outcome.Envelope.ID.
	AttachSourceID string
	AttachEventID  string
	AttachedBy     string
	AttachAt       time.Time
	Score          Event
}

type egressReadBatch struct {
	objects    []objectgraph.Object
	edges      []objectgraph.Edge
	conditions []objectgraph.ObjectCondition
	seen       map[string]bool
}

func newEgressReadBatch() *egressReadBatch {
	return &egressReadBatch{seen: map[string]bool{}}
}

func (b *egressReadBatch) add(obj objectgraph.Object, edges []objectgraph.Edge) {
	if b.seen[obj.CanonicalID] {
		return
	}
	b.seen[obj.CanonicalID] = true
	b.conditions = append(b.conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: false})
	b.objects = append(b.objects, obj)
	if len(edges) > 0 {
		b.edges = append(b.edges, edges...)
	}
}

func (b *egressReadBatch) empty() bool { return len(b.objects) == 0 }

// loadEgressLiveObject reads one object from the store; live is false when it
// is absent or tombstoned.
func (s *Store) loadEgressLiveObject(ctx context.Context, cid string) (objectgraph.Object, bool, error) {
	obj, err := s.backend.LoadObject(ctx, cid)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return objectgraph.Object{}, false, nil
	}
	if err != nil {
		return objectgraph.Object{}, false, err
	}
	if obj.Tombstone {
		return obj, false, nil
	}
	return obj, true, nil
}

func (s *Store) prepareEgressCall(ev Event) (Event, objectgraph.Object, []objectgraph.Edge, error) {
	if ev.Envelope.BackingKind != BackingClaim {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: Call requires backing_kind=%s", ErrInvalidInput, BackingClaim)
	}
	if ev.Envelope.Stroke != StrokeForecast && ev.Envelope.Stroke != StrokeOutcome {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: Call requires stroke=%s or %s", ErrInvalidInput, StrokeForecast, StrokeOutcome)
	}
	if ev.Payload != nil {
		if ev.Payload.Lesson != nil || ev.Payload.Score != nil || ev.Payload.Collision != nil {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: Call payload may only carry claim", ErrInvalidInput)
		}
		if ev.Payload.Claim != nil {
			claimCopy := *ev.Payload.Claim
			ev.Payload = &EventPayload{Claim: &claimCopy}
		}
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: egress read Call does not support supersedes_event_id", ErrInvalidInput)
	}
	if ev.Envelope.Stroke == StrokeForecast {
		if len(normalizeIDs(ev.Envelope.JoinedEntities)) == 0 {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: forecast must join at least one entity", ErrInvalidInput)
		}
		if ev.EffectiveHorizon().IsZero() {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: forecast requires a non-zero horizon", ErrInvalidInput)
		}
		if !ev.Envelope.Sealed {
			if ev.Payload == nil || ev.Payload.Claim == nil {
				return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: unsealed forecast requires payload.claim", ErrInvalidInput)
			}
			if !validProb(ev.Payload.Claim.Probability) {
				return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: forecast probability out of [0,1]", ErrInvalidInput)
			}
		}
	} else if !ev.Envelope.Sealed && ev.Payload != nil && ev.Payload.Claim != nil {
		if !validProb(ev.Payload.Claim.Probability) {
			return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: claim probability out of [0,1]", ErrInvalidInput)
		}
	}
	return s.prepareEvent(ev)
}

func (s *Store) prepareEgressOutcome(ev Event) (Event, objectgraph.Object, []objectgraph.Edge, error) {
	if ev.Envelope.BackingKind != BackingSources {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: outcome event must have backing_kind=%s", ErrInvalidInput, BackingSources)
	}
	if ev.Envelope.Stroke != StrokeOutcome || ev.Envelope.Tense == TenseForecast {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: outcome event requires stroke=%s and tense!=%s", ErrInvalidInput, StrokeOutcome, TenseForecast)
	}
	if !ev.Envelope.Horizon.IsZero() {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: outcome event cannot set horizon", ErrInvalidInput)
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: outcome event cannot set supersedes_event_id", ErrInvalidInput)
	}
	if ev.Payload != nil {
		return Event{}, objectgraph.Object{}, nil, fmt.Errorf("%w: outcome event must not carry claim/lesson/score/collision payload", ErrInvalidInput)
	}
	return s.prepareEvent(ev)
}

func (s *Store) prepareEgressSource(src Source) (Source, objectgraph.Object, []objectgraph.Edge, error) {
	if strings.TrimSpace(src.ID) == "" || strings.TrimSpace(src.BodyRef) == "" || src.ArrivedAt.IsZero() {
		return Source{}, objectgraph.Object{}, nil, fmt.Errorf("%w: source id, body_ref, and arrived_at are required", ErrInvalidInput)
	}
	if !validVector(src.Vector) {
		return Source{}, objectgraph.Object{}, nil, fmt.Errorf("%w: source vector contains NaN or Inf", ErrInvalidInput)
	}
	src.ID = strings.TrimSpace(src.ID)
	src.BodyRef = strings.TrimSpace(src.BodyRef)
	src.ArrivedAt = src.ArrivedAt.UTC()
	src.Mentions = normalizeIDs(src.Mentions)
	obj, err := s.marshalObject(KindSource, src.ID, src, map[string]any{
		"origin_publisher": src.OriginPublisher,
	}, src.ArrivedAt)
	if err != nil {
		return Source{}, objectgraph.Object{}, nil, err
	}
	edges := make([]objectgraph.Edge, 0, len(src.Mentions))
	for _, entID := range src.Mentions {
		entCID, err := s.canonicalID(KindEntity, entID)
		if err != nil {
			return Source{}, objectgraph.Object{}, nil, err
		}
		edge, err := makeEdge(obj.CanonicalID, entCID, EdgeMentions, map[string]any{
			"source_id": src.ID,
			"entity_id": entID,
		}, src.ArrivedAt, false)
		if err != nil {
			return Source{}, objectgraph.Object{}, nil, err
		}
		edges = append(edges, edge)
	}
	return src, obj, edges, nil
}

// egressReadConflictAttempts bounds RecordEgressRead's re-preparation after a
// concurrent first-ever write wins the shared author/scorer entity condition.
const egressReadConflictAttempts = 3

// RecordEgressRead commits all new records of one egress read in a single
// atomic conditional batch. A replay where every record is already committed
// is a no-op. When a concurrent first-ever read races on the shared author or
// host-rule scorer entity and makes the batch condition fail with ErrConflict,
// the bundle is re-read and re-prepared cleanly and retried a bounded number
// of times, so no read's bundle is dropped.
func (s *Store) RecordEgressRead(ctx context.Context, b EgressReadBundle) error {
	if err := s.checkReady(); err != nil {
		return err
	}
	var err error
	for attempt := 0; attempt < egressReadConflictAttempts; attempt++ {
		err = s.recordEgressRead(ctx, b)
		if !errors.Is(err, ErrConflict) {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
	}
	return err
}

func (s *Store) recordEgressRead(ctx context.Context, b EgressReadBundle) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	batch := newEgressReadBatch()

	// 1. Entities (author and host-rule scorer): append-once, existing ignored
	// as wmEnsureEntity ignores ErrAlreadyExists.
	for _, ent := range b.Entities {
		ent.ID = strings.TrimSpace(ent.ID)
		ent.ParentEntityID = strings.TrimSpace(ent.ParentEntityID)
		if ent.ID == "" {
			continue
		}
		if ent.ParentEntityID != "" && ent.ParentEntityID == ent.ID {
			return fmt.Errorf("%w: entity %s cannot be its own parent", ErrInvalidInput, ent.ID)
		}
		if ent.Kind == "" {
			ent.Kind = EntityOther
		}
		if ent.CreatedAt.IsZero() {
			ent.CreatedAt = time.Now().UTC()
		} else {
			ent.CreatedAt = ent.CreatedAt.UTC()
		}
		obj, err := s.marshalObject(KindEntity, ent.ID, ent, map[string]any{"entity_kind": string(ent.Kind)}, ent.CreatedAt)
		if err != nil {
			return err
		}
		if _, live, err := s.loadEgressLiveObject(ctx, obj.CanonicalID); err != nil {
			return err
		} else if live {
			continue
		}
		batch.add(obj, nil)
	}

	// 2. Forecast Call.
	fcEv, fcObj, fcEdges, err := s.prepareEgressCall(b.Forecast)
	if err != nil {
		return err
	}
	fcLive := false
	if existing, live, err := s.loadEgressLiveObject(ctx, fcObj.CanonicalID); err != nil {
		return err
	} else if live {
		if !bytes.Equal(existing.Body, fcObj.Body) {
			return fmt.Errorf("%w: event %s", ErrAlreadyExists, fcEv.Envelope.ID)
		}
		fcLive = true
	} else {
		batch.add(fcObj, fcEdges)
	}

	preparedEvents := map[string]Event{}
	if !fcLive {
		preparedEvents[fcEv.Envelope.ID] = fcEv
	}

	// 3. Outcome event OpenOutcomeEvent.
	outEv, outObj, outEdges, err := s.prepareEgressOutcome(b.Outcome)
	if err != nil {
		return err
	}
	outLive := false
	if _, live, err := s.loadEgressLiveObject(ctx, outObj.CanonicalID); err != nil {
		return err
	} else if live {
		outLive = true
	} else {
		batch.add(outObj, outEdges)
	}
	if !outLive {
		preparedEvents[outEv.Envelope.ID] = outEv
	}

	// 4. Source Arrive.
	src, srcObj, srcEdges, err := s.prepareEgressSource(b.Source)
	if err != nil {
		return err
	}
	srcLive := false
	if _, live, err := s.loadEgressLiveObject(ctx, srcObj.CanonicalID); err != nil {
		return err
	} else if live {
		srcLive = true
	} else {
		batch.add(srcObj, srcEdges)
	}

	// 5. Attach backs(outcome, source), enforcing Law L2.
	attachSourceID := strings.TrimSpace(b.AttachSourceID)
	if attachSourceID == "" {
		attachSourceID = src.ID
	}
	attachEventID := strings.TrimSpace(b.AttachEventID)
	if attachEventID == "" {
		attachEventID = outEv.Envelope.ID
	}
	if attachSourceID != "" && attachEventID != "" {
		at := b.AttachAt
		if at.IsZero() {
			at = time.Now().UTC()
		} else {
			at = at.UTC()
		}
		// Source must exist in the bundle or the store.
		sourcePresent := (src.ID == attachSourceID) || srcLive
		if !sourcePresent {
			srcCID, err := s.canonicalID(KindSource, attachSourceID)
			if err != nil {
				return err
			}
			if _, live, err := s.loadEgressLiveObject(ctx, srcCID); err != nil {
				return err
			} else if live {
				sourcePresent = true
			}
		}
		if !sourcePresent {
			return fmt.Errorf("%w: source %s", ErrNotFound, attachSourceID)
		}
		// Target event must exist and be source-backed.
		var ev Event
		haveEvent := false
		if pe, ok := preparedEvents[attachEventID]; ok {
			ev, haveEvent = pe, true
		} else {
			evCID, err := s.canonicalID(KindEvent, attachEventID)
			if err != nil {
				return err
			}
			evObj, live, err := s.loadEgressLiveObject(ctx, evCID)
			if err != nil {
				return err
			}
			if !live {
				return fmt.Errorf("%w: event %s", ErrNotFound, attachEventID)
			}
			if err := json.Unmarshal(evObj.Body, &ev); err != nil {
				return fmt.Errorf("decode event %s: %w", attachEventID, err)
			}
			haveEvent = true
		}
		if haveEvent && ev.Envelope.BackingKind != BackingSources {
			return fmt.Errorf("%w: cannot attach source to non-source-backed event %s", ErrInvalidInput, attachEventID)
		}
		srcCID, err := s.canonicalID(KindSource, attachSourceID)
		if err != nil {
			return err
		}
		evCID, err := s.canonicalID(KindEvent, attachEventID)
		if err != nil {
			return err
		}
		backing := Backing{
			SourceID:   attachSourceID,
			EventID:    attachEventID,
			AttachedAt: at,
			AttachedBy: strings.TrimSpace(b.AttachedBy),
		}
		backingObj, err := s.marshalObject(KindBacking, attachSourceID, backing, map[string]any{
			"source_id": attachSourceID,
			"event_id":  attachEventID,
		}, at)
		if err != nil {
			return err
		}
		if _, live, err := s.loadEgressLiveObject(ctx, backingObj.CanonicalID); err != nil {
			return err
		} else if !live {
			edge, err := makeEdge(evCID, srcCID, EdgeBacks, map[string]any{
				"event_id":  attachEventID,
				"source_id": attachSourceID,
			}, at, false)
			if err != nil {
				return err
			}
			batch.add(backingObj, []objectgraph.Edge{edge})
		}
	}

	// 6. Mechanical ScoreHostRule score authored by system:host_rule (!= desk
	// author, Law L8).
	scoreEv := b.Score
	if scoreEv.Envelope.BackingKind != BackingEvents || scoreEv.Payload == nil || scoreEv.Payload.Score == nil {
		return fmt.Errorf("%w: RecordScore requires backing_kind=%s and payload.score", ErrInvalidInput, BackingEvents)
	}
	if scoreEv.Envelope.Stroke != StrokeTrust && scoreEv.Envelope.Stroke != StrokeOutcome {
		return fmt.Errorf("%w: score event requires stroke=%s or %s", ErrInvalidInput, StrokeTrust, StrokeOutcome)
	}
	if !scoreEv.Envelope.Horizon.IsZero() {
		return fmt.Errorf("%w: score event cannot set horizon", ErrInvalidInput)
	}
	if strings.TrimSpace(scoreEv.Envelope.SupersedesEventID) != "" {
		return fmt.Errorf("%w: score event cannot set supersedes_event_id", ErrInvalidInput)
	}
	if scoreEv.Payload.Claim != nil || scoreEv.Payload.Lesson != nil || scoreEv.Payload.Collision != nil {
		return fmt.Errorf("%w: RecordScore payload may only carry score", ErrInvalidInput)
	}
	scCopy := *scoreEv.Payload.Score
	sc := &scCopy
	scoreEv.Payload = &EventPayload{Score: sc}
	sc.ForecastEventID = strings.TrimSpace(sc.ForecastEventID)
	sc.ScorerEntityID = strings.TrimSpace(sc.ScorerEntityID)
	sc.SubjectEntityID = strings.TrimSpace(sc.SubjectEntityID)
	if sc.ForecastEventID == "" || sc.ScorerEntityID == "" || !validScoreDirection(sc.Direction) || !validProb(sc.Value) {
		return fmt.Errorf("%w: valid forecast_event_id, scorer_entity_id, direction, and value in [0,1] are required", ErrInvalidInput)
	}
	if sc.ScorerEntityID != strings.TrimSpace(scoreEv.Envelope.AuthorEntityID) {
		return fmt.Errorf("%w: score scorer_entity_id must match event author_entity_id", ErrInvalidInput)
	}
	if !validWeight(sc.Weight) {
		return fmt.Errorf("%w: score weight must be finite and in [0,1000]", ErrInvalidInput)
	}
	getEvent := func(id string) (Event, bool, error) {
		if ev, ok := preparedEvents[id]; ok {
			return ev, true, nil
		}
		cid, err := s.canonicalID(KindEvent, id)
		if err != nil {
			return Event{}, false, err
		}
		obj, live, err := s.loadEgressLiveObject(ctx, cid)
		if err != nil || !live {
			return Event{}, false, err
		}
		var ev Event
		if err := json.Unmarshal(obj.Body, &ev); err != nil {
			return Event{}, false, fmt.Errorf("decode forecast %s: %w", id, err)
		}
		return ev, true, nil
	}
	fc, ok, err := getEvent(sc.ForecastEventID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: forecast %s", ErrNotFound, sc.ForecastEventID)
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
			err = isAllowedFrontTeacher(snap, sc.ScorerEntityID, sc.Direction, sc.Notes, scoreEv.Envelope.TopicTags)
			release()
			if err != nil {
				return err
			}
		}
	}
	scoreEv, scoreObj, scoreEdges, err := s.prepareEvent(scoreEv)
	if err != nil {
		return err
	}
	scoreLive := false
	if existing, live, err := s.loadEgressLiveObject(ctx, scoreObj.CanonicalID); err != nil {
		return err
	} else if live {
		_ = existing
		scoreLive = true
	}
	if !scoreLive {
		batch.add(scoreObj, scoreEdges)
		citeObj, citeEdge, err := s.buildCitation(Citation{
			FromEventID:    scoreEv.Envelope.ID,
			ToEventID:      sc.ForecastEventID,
			Kind:           CiteScoreOf,
			CreatedAt:      scoreEv.Envelope.CreatedAt,
			AuthorEntityID: scoreEv.Envelope.AuthorEntityID,
		})
		if err != nil {
			return err
		}
		if _, live, err := s.loadEgressLiveObject(ctx, citeObj.CanonicalID); err != nil {
			return err
		} else if !live {
			batch.add(citeObj, []objectgraph.Edge{citeEdge})
		}
	}

	if batch.empty() {
		return nil
	}
	return s.commitConditional(ctx, batch.conditions, objectgraph.Batch{
		Objects: batch.objects,
		Edges:   batch.edges,
	})
}
