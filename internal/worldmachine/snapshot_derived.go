package worldmachine

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// derivedInv names which lazy derived sub-caches on a cached Snapshot must be
// rebuilt after a write batch applies.
type derivedInv uint16

const (
	invScores derivedInv = 1 << iota
	invSources
	invGround
	invCollisions
	invBeatLifecycle
	invLessons
	invSuperseded
	invCaptureTrust
	invBackings
	invFrame
	invCapture
)

const maxCollisionLayerDepth = 64

// snapshotDerived holds lazily built, strictly immutable derived views attached
// to a Snapshot owned by SnapshotCache. Every sub-cache computes once via
// sync.Once and is never mutated afterward; ApplyObjects attaches a new
// *snapshotDerived reusing unaffected sub-cache pointers so held snapshots
// stay immutable and unaffected views survive unrelated writes. Binding owner
// ensures any shallow struct copy (`out := *snap`) fails derivedFor() and can
// never read or poison the base cache.
type snapshotDerived struct {
	owner      *Snapshot
	scores     *cachedValidatedScores
	sources    *cachedSourcesByEntity
	ground     *cachedGroundForecasts
	collisions *collisionLayer

	beatLifecycle *cachedBeatLifecycle
	backings      *cachedBackingsByEvent
	superseded    *cachedSupersededMap
	lessons       *cachedLessonEvents
	captureTrust  *cachedCaptureTrust
	frame         *cachedStoryFrameIndex
	region        *cachedCaptureRegion
}

type cachedBackingsByEvent struct {
	once    sync.Once
	byEvent map[string][]string
}

type cachedSupersededMap struct {
	once sync.Once
	set  map[string]bool
}

type cachedLessonEvents struct {
	once   sync.Once
	events []Event
}

type cachedCaptureTrust struct {
	once    sync.Once
	summary CaptureCompressionTrustSummary
}

type storyFrameIndex struct {
	byStoryDoc      map[string][]string
	byTopicalEntity map[string][]string
	lateCitedBy     map[string][]Citation
	lateFromIDs     map[string]struct{}
}

type cachedStoryFrameIndex struct {
	once  sync.Once
	ready atomic.Bool
	index *storyFrameIndex
}

type cachedValidatedScores struct {
	once   sync.Once
	ready  atomic.Bool
	events []Event
	// orphanTargets are the event ids some score points at that the snapshot
	// did not hold: a new forecast or lesson under one changes events.
	orphanTargets map[string]struct{}
}

type cachedBeatLifecycle struct {
	once  sync.Once
	index *beatLifecycleIndex
}

type groundForecastIndex struct {
	active   map[string]Event
	byEntity map[string][]string
}

type cachedGroundForecasts struct {
	once  sync.Once
	ready atomic.Bool
	index groundForecastIndex
}

type groundCollision struct {
	collisionID     string
	targetEventID   string
	captureSourceID string
	relation        CollisionRelation
	uncertainty     float64
}

type activeCollisionIndex struct {
	bySource map[string][]groundCollision
}

type cachedActiveCollisions struct {
	once  sync.Once
	ready atomic.Bool
	index activeCollisionIndex
}

// collisionLayer holds an immutable base active-collision index plus bounded
// copy-on-write deltas applied since base was built.
type collisionLayer struct {
	base    *cachedActiveCollisions
	added   []groundCollision
	removed map[string]struct{}
	depth   int
}

func newCollisionLayer() *collisionLayer {
	return &collisionLayer{base: &cachedActiveCollisions{}}
}

func newSnapshotDerived(owner *Snapshot) *snapshotDerived {
	return &snapshotDerived{
		owner:      owner,
		scores:     &cachedValidatedScores{},
		sources:    &cachedSourcesByEntity{},
		ground:     &cachedGroundForecasts{},
		collisions: newCollisionLayer(),

		beatLifecycle: &cachedBeatLifecycle{},
		backings:      &cachedBackingsByEvent{},
		superseded:    &cachedSupersededMap{},
		lessons:       &cachedLessonEvents{},
		captureTrust:  &cachedCaptureTrust{},
		frame:         &cachedStoryFrameIndex{},
		region:        &cachedCaptureRegion{},
	}
}

// derivedFor returns s's derived cache only when it belongs to this exact
// *Snapshot address, so shallow struct copies never read or poison it.
func (s *Snapshot) derivedFor() *snapshotDerived {
	if s == nil || s.derived == nil || s.derived.owner != s {
		return nil
	}
	return s.derived
}

// refreshFor returns a *snapshotDerived bound to owner, reusing every
// sub-cache pointer whose invalidation bit is unset and replacing invalidated
// ones with fresh empty holders. It never mutates d.
func (d *snapshotDerived) refreshFor(owner *Snapshot, inv derivedInv) *snapshotDerived {
	return d.refreshForWrite(owner, inv, nil, nil, nil)
}

// refreshForWrite is refreshFor after one write batch: added and removedIDs
// are its collisions, and delta, when not nil, what it adds, so the source
// index and capture region are extended instead of rebuilt.
func (d *snapshotDerived) refreshForWrite(owner *Snapshot, inv derivedInv, added []groundCollision, removedIDs []string, delta *writeDelta) *snapshotDerived {
	if d == nil {
		return newSnapshotDerived(owner)
	}
	if inv == 0 && len(added) == 0 && len(removedIDs) == 0 && d.owner == owner {
		return d
	}
	// If ground itself is unaffected and ground is already warm, filter added
	// collisions to active ground targets only so dead historical collisions
	// allocate zero layer bytes.
	if inv&invGround == 0 && (len(added) > 0 || len(removedIDs) > 0) {
		if g, ok := d.tryGround(); ok {
			var liveAdded []groundCollision
			for _, gc := range added {
				if _, active := g.active[gc.targetEventID]; active {
					liveAdded = append(liveAdded, gc)
				}
			}
			added = liveAdded
			if len(added) == 0 && len(removedIDs) == 0 {
				inv &^= invCollisions
			}
		}
	}
	if inv == 0 && len(added) == 0 && len(removedIDs) == 0 && d.owner == owner {
		return d
	}
	next := *d
	next.owner = owner
	if inv&invScores != 0 {
		next.scores = &cachedValidatedScores{}
	}
	if inv&invSources != 0 {
		next.sources = d.sources.extended(owner, delta)
	}
	if inv&invCapture != 0 {
		next.region = d.region.extended(owner, delta)
	}
	if inv&invBeatLifecycle != 0 {
		next.beatLifecycle = &cachedBeatLifecycle{}
	}
	if inv&invBackings != 0 {
		next.backings = &cachedBackingsByEvent{}
	}
	if inv&invSuperseded != 0 {
		next.superseded = &cachedSupersededMap{}
	}
	if inv&invLessons != 0 {
		next.lessons = &cachedLessonEvents{}
	}
	if inv&(invScores|invCaptureTrust|invSuperseded) != 0 {
		next.captureTrust = &cachedCaptureTrust{}
	}
	if inv&invFrame != 0 {
		next.frame = &cachedStoryFrameIndex{}
	}
	if inv&invGround != 0 {
		next.ground = &cachedGroundForecasts{}
		next.collisions = newCollisionLayer()
		return &next
	}
	if inv&invCollisions != 0 || len(added) > 0 || len(removedIDs) > 0 {
		prev := d.collisions
		if prev == nil || !prev.base.ready.Load() || prev.depth >= maxCollisionLayerDepth {
			next.collisions = newCollisionLayer()
		} else {
			var drop map[string]struct{}
			if len(added) > 0 || len(removedIDs) > 0 {
				drop = make(map[string]struct{}, len(added)+len(removedIDs))
				for _, id := range removedIDs {
					drop[id] = struct{}{}
				}
				for _, gc := range added {
					drop[gc.collisionID] = struct{}{}
				}
			}
			// Keep removed strictly immutable across held snapshots.
			var newRemoved map[string]struct{}
			if len(prev.removed) > 0 || len(removedIDs) > 0 {
				newRemoved = make(map[string]struct{}, len(prev.removed)+len(removedIDs))
				for id := range prev.removed {
					newRemoved[id] = struct{}{}
				}
				for _, id := range removedIDs {
					newRemoved[id] = struct{}{}
				}
			}
			newAdded := make([]groundCollision, 0, len(prev.added)+len(added))
			for _, gc := range prev.added {
				if _, replaced := drop[gc.collisionID]; replaced {
					continue
				}
				newAdded = append(newAdded, gc)
			}
			newAdded = append(newAdded, added...)
			next.collisions = &collisionLayer{
				base:    prev.base,
				added:   newAdded,
				removed: newRemoved,
				depth:   prev.depth + 1,
			}
		}
	}
	return &next
}

func (d *snapshotDerived) getScores(snap *Snapshot) []Event {
	c := d.scores
	c.once.Do(func() {
		c.events, c.orphanTargets = computeLatestValidatedScoresWithOrphans(snap)
		c.ready.Store(true)
	})
	return c.events
}

// scoresUnaffectedBy reports whether adding a new scoreless forecast or lesson
// under eventID leaves the built score view right. A view not yet built could
// still be filled from an older snapshot, so it never counts as unaffected.
func (d *snapshotDerived) scoresUnaffectedBy(eventID string) bool {
	if d == nil || !d.scores.ready.Load() {
		return false
	}
	_, orphan := d.scores.orphanTargets[eventID]
	return !orphan
}

func (d *snapshotDerived) getBeatLifecycle(snap *Snapshot) *beatLifecycleIndex {
	c := d.beatLifecycle
	c.once.Do(func() {
		c.index = computeBeatLifecycleIndex(snap)
	})
	return c.index
}

func (d *snapshotDerived) getBackingsByEvent(snap *Snapshot) map[string][]string {
	c := d.backings
	c.once.Do(func() {
		c.byEvent = computeSortedBackingsByEvent(snap)
	})
	return c.byEvent
}

func (d *snapshotDerived) getSuperseded(snap *Snapshot) map[string]bool {
	c := d.superseded
	c.once.Do(func() {
		c.set = buildSupersededMap(snap)
	})
	return c.set
}

func (d *snapshotDerived) getLessons(snap *Snapshot) []Event {
	c := d.lessons
	c.once.Do(func() {
		c.events = computeLessonEvents(snap)
	})
	return c.events
}

func (d *snapshotDerived) getCaptureTrust(snap *Snapshot) CaptureCompressionTrustSummary {
	c := d.captureTrust
	c.once.Do(func() {
		c.summary = computeCaptureCompressionTrust(snap, CorpusEntityID)
	})
	out := c.summary
	out.CollisionCounts = copyMap(c.summary.CollisionCounts)
	return out
}

func (d *snapshotDerived) getStoryFrame(snap *Snapshot) *storyFrameIndex {
	c := d.frame
	c.once.Do(func() {
		c.index = computeStoryFrameIndex(snap, d.getBackingsByEvent(snap))
		c.ready.Store(true)
	})
	return c.index
}

func (d *snapshotDerived) tryFrame() (*storyFrameIndex, bool) {
	if d == nil || !d.frame.ready.Load() {
		return nil, false
	}
	return d.frame.index, true
}

func isLateCitationKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case CiteTranscludes, CiteDefault, CitePrediction:
		return true
	default:
		return false
	}
}

func eventAffectsStoryFrame(ev Event) bool {
	if IsOwnerPrivateEvent(ev) {
		return false
	}
	if strings.HasPrefix(ev.Envelope.AuthorEntityID, NewsroomStoryPrefix) {
		return true
	}
	for _, t := range ev.Envelope.TopicTags {
		if strings.HasPrefix(strings.TrimSpace(t), prominenceDocTagPrefix) {
			return true
		}
	}
	for _, je := range ev.Envelope.JoinedEntities {
		if strings.HasPrefix(je, prominenceDocTagPrefix) || strings.HasPrefix(je, NewsroomStoryPrefix) {
			return true
		}
	}
	if !ev.Envelope.Sealed && !IsCaptureCompressionEvent(ev) && !IsBeatStructuralEvent(ev) {
		if ev.Envelope.BackingKind == BackingSources {
			return true
		}
		for _, je := range ev.Envelope.JoinedEntities {
			if isTopicalEntity(je) {
				return true
			}
		}
	}
	return false
}

func computeStoryFrameIndex(snap *Snapshot, backingsByEvent map[string][]string) *storyFrameIndex {
	idx := &storyFrameIndex{
		byStoryDoc:      make(map[string][]string),
		byTopicalEntity: make(map[string][]string),
		lateCitedBy:     make(map[string][]Citation),
		lateFromIDs:     make(map[string]struct{}),
	}
	if snap == nil {
		return idx
	}
	for key, ev := range snap.Events {
		if IsOwnerPrivateEvent(ev) {
			continue
		}
		var docKeys map[string]struct{}
		addDocKey := func(k string) {
			if docKeys == nil {
				docKeys = make(map[string]struct{}, 2)
			}
			if _, dup := docKeys[k]; dup {
				return
			}
			docKeys[k] = struct{}{}
			idx.byStoryDoc[k] = append(idx.byStoryDoc[k], key)
		}
		if strings.HasPrefix(ev.Envelope.AuthorEntityID, NewsroomStoryPrefix) {
			addDocKey(ev.Envelope.AuthorEntityID)
		}
		for _, t := range ev.Envelope.TopicTags {
			if tt := strings.TrimSpace(t); strings.HasPrefix(tt, prominenceDocTagPrefix) {
				addDocKey(tt)
			}
		}
		for _, je := range ev.Envelope.JoinedEntities {
			if strings.HasPrefix(je, prominenceDocTagPrefix) || strings.HasPrefix(je, NewsroomStoryPrefix) {
				addDocKey(je)
			}
		}
		if !ev.Envelope.Sealed && !IsCaptureCompressionEvent(ev) && !IsBeatStructuralEvent(ev) {
			ents, _, _ := effectiveEventGeometryIndexed(snap, ev, backingsByEvent)
			for _, e := range ents {
				if isTopicalEntity(e) {
					idx.byTopicalEntity[e] = append(idx.byTopicalEntity[e], key)
				}
			}
		}
	}
	for _, c := range snap.Citations {
		if !isLateCitationKind(c.Kind) {
			continue
		}
		idx.lateFromIDs[c.FromEventID] = struct{}{}
		fromEv, ok := snap.Events[c.FromEventID]
		if !ok || IsOwnerPrivateEvent(fromEv) {
			continue
		}
		idx.lateCitedBy[c.ToEventID] = append(idx.lateCitedBy[c.ToEventID], c)
	}
	for _, list := range idx.lateCitedBy {
		if len(list) > 1 {
			sort.Slice(list, func(i, j int) bool {
				if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
					return list[i].CreatedAt.After(list[j].CreatedAt)
				}
				if list[i].FromEventID != list[j].FromEventID {
					return list[i].FromEventID < list[j].FromEventID
				}
				return list[i].Kind < list[j].Kind
			})
		}
	}
	return idx
}

func (d *snapshotDerived) getSources(snap *Snapshot) sourceSegments {
	c := d.sources
	c.once.Do(func() {
		c.index = newSourceSegments(snap)
		c.ready.Store(true)
	})
	return c.index
}

func (d *snapshotDerived) getCaptureRegion(snap *Snapshot) *captureRegion {
	c := d.region
	c.once.Do(func() {
		c.view = buildCaptureRegion(snap, d.getBackingsByEvent(snap))
		c.ready.Store(true)
	})
	return c.view
}

func (d *snapshotDerived) getGround(snap *Snapshot) groundForecastIndex {
	c := d.ground
	c.once.Do(func() {
		c.index = computeGroundForecasts(snap)
		c.ready.Store(true)
	})
	return c.index
}

func (d *snapshotDerived) tryGround() (groundForecastIndex, bool) {
	if d == nil || !d.ground.ready.Load() {
		return groundForecastIndex{}, false
	}
	return d.ground.index, true
}

func isParentGroundForecastEvent(ev Event) bool {
	return ev.Envelope.Stroke == StrokeForecast &&
		!IsOwnerPrivateEvent(ev) && !IsCaptureCompressionEvent(ev) &&
		IsNewsroomParentDesk(ev.Envelope.AuthorEntityID) &&
		isNewsroomGroundForecast(ev)
}

func toGroundCollision(ev Event) (groundCollision, bool) {
	if ev.Payload == nil || ev.Payload.Collision == nil || IsOwnerPrivateEvent(ev) {
		return groundCollision{}, false
	}
	c := ev.Payload.Collision
	return groundCollision{
		collisionID:     ev.Envelope.ID,
		targetEventID:   c.TargetEventID,
		captureSourceID: c.CaptureSourceID,
		relation:        c.Relation,
		uncertainty:     c.Uncertainty,
	}, true
}

// eventDerivedInv returns the derived sub-caches potentially affected by adding,
// replacing, or removing ev.
func eventDerivedInv(ev Event) derivedInv {
	var inv derivedInv
	if ev.Envelope.Stroke == StrokeForecast || ev.Envelope.Stroke == StrokeLesson ||
		(ev.Payload != nil && ev.Payload.Score != nil) {
		inv |= invScores
	}
	if ev.Envelope.Stroke == StrokeLesson {
		inv |= invLessons
	}
	if ev.Envelope.AuthorEntityID == CaptureDeskEntityID {
		inv |= invCaptureTrust
	}
	if strings.TrimSpace(ev.Envelope.SupersedesEventID) != "" {
		inv |= invSuperseded | invCaptureTrust
	}
	if beatLifecycleEvent(ev) {
		inv |= invBeatLifecycle
	}
	if _, ok := toGroundCollision(ev); ok {
		inv |= invCollisions
	}
	if ev.Envelope.Stroke == StrokeForecast &&
		IsNewsroomParentDesk(ev.Envelope.AuthorEntityID) &&
		(isNewsroomGroundForecast(ev) || ev.Envelope.SupersedesEventID != "") {
		inv |= invGround
	}
	return inv
}

// isScorelessClaimEvent reports whether ev can matter to the score view only
// as the target of another event's score.
func isScorelessClaimEvent(ev Event) bool {
	return (ev.Envelope.Stroke == StrokeForecast || ev.Envelope.Stroke == StrokeLesson) &&
		(ev.Payload == nil || ev.Payload.Score == nil)
}

func computeGroundForecasts(snap *Snapshot) groundForecastIndex {
	out := groundForecastIndex{
		active:   make(map[string]Event),
		byEntity: make(map[string][]string),
	}
	if snap == nil {
		return out
	}
	for id, ev := range snap.Events {
		if isActiveParentGroundForecast(snap, id, ev) {
			out.active[id] = ev
			for _, ent := range ev.Envelope.JoinedEntities {
				out.byEntity[ent] = append(out.byEntity[ent], id)
			}
		}
	}
	return out
}

func (l *collisionLayer) getBase(snap *Snapshot, ground groundForecastIndex) activeCollisionIndex {
	c := l.base
	c.once.Do(func() {
		bySource := make(map[string][]groundCollision)
		if snap != nil && len(ground.active) > 0 {
			for _, ev := range snap.Events {
				gc, ok := toGroundCollision(ev)
				if !ok {
					continue
				}
				if _, active := ground.active[gc.targetEventID]; !active {
					continue
				}
				bySource[gc.captureSourceID] = append(bySource[gc.captureSourceID], gc)
			}
		}
		c.index = activeCollisionIndex{bySource: bySource}
		c.ready.Store(true)
	})
	return c.index
}

func (l *collisionLayer) forEach(snap *Snapshot, ground groundForecastIndex, filterSources map[string]bool, fn func(groundCollision)) {
	if l == nil || len(ground.active) == 0 {
		return
	}
	base := l.getBase(snap, ground)
	skip := l.removed
	if filterSources != nil {
		for srcID := range filterSources {
			for _, gc := range base.bySource[srcID] {
				if _, dropped := skip[gc.collisionID]; dropped {
					continue
				}
				if _, active := ground.active[gc.targetEventID]; !active {
					continue
				}
				fn(gc)
			}
		}
		for _, gc := range l.added {
			if !filterSources[gc.captureSourceID] {
				continue
			}
			if _, active := ground.active[gc.targetEventID]; !active {
				continue
			}
			fn(gc)
		}
		return
	}
	for _, list := range base.bySource {
		for _, gc := range list {
			if _, dropped := skip[gc.collisionID]; dropped {
				continue
			}
			if _, active := ground.active[gc.targetEventID]; !active {
				continue
			}
			fn(gc)
		}
	}
	for _, gc := range l.added {
		if _, active := ground.active[gc.targetEventID]; !active {
			continue
		}
		fn(gc)
	}
}
