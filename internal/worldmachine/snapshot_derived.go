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
)

// snapshotDerived holds lazily built, strictly immutable derived views attached
// to a Snapshot owned by SnapshotCache. Every sub-cache computes once via
// sync.Once and is never mutated afterward; ApplyObjects attaches a new
// *snapshotDerived reusing unaffected sub-cache pointers so held snapshots
// stay immutable and unaffected views survive unrelated writes. Binding owner
// ensures any shallow struct copy (`out := *snap`) fails derivedFor() and can
// never read or poison the base cache.
type snapshotDerived struct {
	owner   *Snapshot
	scores  *cachedValidatedScores
	sources *cachedSourcesByEntity
	ground  *cachedGroundForecasts
}

type cachedValidatedScores struct {
	once   sync.Once
	events []Event
}

type cachedSourcesByEntity struct {
	once  sync.Once
	index sourceIndex
}

type groundForecastIndex struct {
	active     map[string]Event
	byEntity   map[string][]string
	collisions []Event
}

type cachedGroundForecasts struct {
	once  sync.Once
	ready atomic.Bool
	index groundForecastIndex
}

func newSnapshotDerived(owner *Snapshot) *snapshotDerived {
	return &snapshotDerived{
		owner:   owner,
		scores:  &cachedValidatedScores{},
		sources: &cachedSourcesByEntity{},
		ground:  &cachedGroundForecasts{},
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
	if d == nil {
		return newSnapshotDerived(owner)
	}
	if inv == 0 && d.owner == owner {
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
	if inv&invGround != 0 {
		next.ground = &cachedGroundForecasts{}
	}
	return &next
}

func (d *snapshotDerived) getScores(snap *Snapshot) []Event {
	c := d.scores
	c.once.Do(func() {
		c.events = computeLatestValidatedScores(snap)
	})
	return c.events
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

// eventDerivedInv returns the derived sub-caches potentially affected by adding,
// replacing, or removing ev.
func eventDerivedInv(ev Event) derivedInv {
	var inv derivedInv
	if ev.Envelope.Stroke == StrokeForecast || ev.Envelope.Stroke == StrokeLesson ||
		(ev.Payload != nil && ev.Payload.Score != nil) {
		inv |= invScores
	}
	if ev.Payload != nil && ev.Payload.Collision != nil {
		inv |= invGround
	}
	if ev.Envelope.Stroke == StrokeForecast &&
		IsNewsroomParentDesk(ev.Envelope.AuthorEntityID) &&
		(isNewsroomGroundForecast(ev) || ev.Envelope.SupersedesEventID != "") {
		inv |= invGround
	}
	return inv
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
		if ev.Payload != nil && ev.Payload.Collision != nil && !IsOwnerPrivateEvent(ev) {
			out.collisions = append(out.collisions, ev)
		}
	}
	return out
}
