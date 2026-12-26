package worldmachine

import (
	"slices"
	"sync"
	"sync/atomic"
)

// derivedInv names which lazy derived sub-caches on a cached Snapshot must be
// rebuilt after a write batch applies.
type derivedInv uint8

const (
	invScores derivedInv = 1 << iota
	invSources
	invGround
	invCollisions
	invBeatLifecycle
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

type cachedSourcesByEntity struct {
	once  sync.Once
	index sourceIndex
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
	return d.refreshForCollisions(owner, inv, nil, nil)
}

func (d *snapshotDerived) refreshForCollisions(owner *Snapshot, inv derivedInv, added []groundCollision, removedIDs []string) *snapshotDerived {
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
		next.sources = &cachedSourcesByEntity{}
	}
	if inv&invBeatLifecycle != 0 {
		next.beatLifecycle = &cachedBeatLifecycle{}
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

func (d *snapshotDerived) getSources(snap *Snapshot) sourceIndex {
	c := d.sources
	c.once.Do(func() {
		idx := computeSourcesByEntityFor(snap, nil)
		// Pre-sort every entity slice once so concurrent firstWitness calls
		// perform zero writes and need no synchronization.
		for _, list := range idx {
			if !list.ordered {
				slices.SortFunc(list.items, compareAttachedSources)
				list.ordered = true
			}
		}
		c.index = idx
	})
	return c.index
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
