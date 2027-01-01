package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

var errSnapshotLoadPanicked = errors.New("worldmachine: snapshot load panicked")

const (
	// On Paper (2026-12-30), 1,352,540 headers took 53.366 s and only
	// 368,890 bodies had arrived at the old 90 s cutoff. Give the shared
	// load time to warm the cache. Each waiter still owns its deadline.
	snapshotLoadTimeout = 5 * time.Minute
	// maxPendingWrites bounds distinct destinations held for replay onto an in-flight
	// load; past it the load is dropped from the cache.
	maxPendingWrites = 4096
)

// SnapshotCache is a per-scope cache of decoded world-machine snapshots with
// singleflight loading. Concurrent Snapshot calls for the same scope share
// one load, which runs detached from any caller's cancellation, and a
// completed snapshot is served from memory with committed writes applied to
// it (ApplyObjects). GetOrLoad returns a clone with fresh top-level maps,
// taken under mu, for callers that mutate what they hold. AcquireShared and
// GetShared hand read-only callers the cached snapshot itself. Each map of it
// counts who holds it: ApplyObjects mutates a map nobody holds in place, and
// copies a held one onto a new snapshot first, so a held snapshot never
// changes. AcquireShared holders count down when they call release; GetShared
// holders cannot, so what they hold is held for good.
type SnapshotCache struct {
	mu              sync.Mutex
	entries         map[Scope]*snapshotCacheEntry
	gens            map[Scope]uint64
	writers         map[Scope]*sync.Mutex
	beatRouting     map[Scope]*beatRoutingEntry
	beatRoutingGens map[Scope]uint64
}

type snapshotCacheEntry struct {
	gen    uint64
	done   chan struct{}
	cancel context.CancelFunc
	snap   *Snapshot
	err    error
	// pending holds writes committed while the load was in flight.
	pending *Snapshot
	// structRef and mapRefs count the holders of snap and of each of its
	// maps. A map carried over to a newer snapshot keeps its ref, so a
	// release of an older version only ever lowers what that version held.
	structRef *snapshotRef
	mapRefs   [numSnapshotMaps]*snapshotRef
	// reset marks an entry dropped by Reset or an invalidation: nothing it
	// loaded may be served, and its waiters load again.
	reset bool
}

// snapshotRef counts the holders of one snapshot struct or map instance.
// It is read and written under SnapshotCache.mu.
type snapshotRef struct {
	holders int
	// unscoped marks a GetShared holder, which never releases.
	unscoped bool
}

func (r *snapshotRef) held() bool { return r != nil && (r.unscoped || r.holders > 0) }

// NewSnapshotCache returns an empty snapshot cache.
func NewSnapshotCache() *SnapshotCache {
	return &SnapshotCache{entries: map[Scope]*snapshotCacheEntry{}, gens: map[Scope]uint64{}}
}

// Reset drops every cached snapshot and cancels in-flight loads; their
// waiters load again. It is called when a store is reopened onto a different
// database.
func (c *SnapshotCache) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for scope := range c.beatRouting {
		c.invalidateBeatRoutingLocked(scope)
	}
	for scope, e := range c.entries {
		c.gens[scope]++
		e.reset = true
		if e.cancel != nil {
			e.cancel()
		}
	}
	c.entries = map[Scope]*snapshotCacheEntry{}
}

// Invalidate drops the scope's cached snapshot and cancels any in-flight load
// for the scope; its waiters load again.
func (c *SnapshotCache) Invalidate(scope Scope) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateBeatRoutingLocked(scope)
	c.invalidateLocked(scope)
}

func (c *SnapshotCache) invalidateLocked(scope Scope) {
	if c.gens == nil {
		c.gens = map[Scope]uint64{}
	}
	c.gens[scope]++
	e, ok := c.entries[scope]
	if !ok {
		return
	}
	e.reset = true
	if e.cancel != nil {
		e.cancel()
	}
	delete(c.entries, scope)
}

// ApplyObjects writes committed objects through to the scope's snapshot: a
// completed one is updated in place, an in-flight load replays them before it
// publishes. Pass them in commit order. A tombstoned or undecodable object
// invalidates the scope instead; kinds a snapshot does not hold are ignored.
func (c *SnapshotCache) ApplyObjects(scope Scope, objs []objectgraph.Object) {
	if c == nil {
		return
	}
	c.mu.Lock()
	_, cached := c.entries[scope]
	routing := c.beatRouting[scope]
	gen := c.gens[scope]
	c.mu.Unlock()
	// An entry created after this check loads after the commit, so it already
	// holds these objects.
	if !cached && routing == nil {
		return
	}
	// Decode everything first: a snapshot is never left half applied.
	var ops []snapshotOp
	if cached {
		ops = make([]snapshotOp, 0, len(objs))
	}
	var changes beatRoutingRows
	var dropSnapshot, dropRouting bool
	var touched snapshotMaps
	var inv derivedInv
	hasGroundTarget := false
	for _, obj := range objs {
		if obj.OwnerID != scope.OwnerID || obj.ComputerID != scope.ComputerID || !isSnapshotKind(obj.ObjectKind) {
			continue
		}
		routingKind := obj.ObjectKind == KindEntity || obj.ObjectKind == KindEvent
		if (!cached || dropSnapshot) && (routing == nil || dropRouting || !routingKind) {
			continue
		}
		op, err := decodeSnapshotOp(obj)
		if routing != nil && !dropRouting && routingKind {
			keep, valid := op.routingMembership(obj.Metadata)
			if obj.Tombstone {
				// A tombstone need not carry a decodable body.
				keep, valid = false, obj.CanonicalID != ""
			} else if err != nil {
				valid = false
			}
			if !valid || (keep && obj.CanonicalID == "") {
				dropRouting = true
			} else if obj.CanonicalID != "" {
				if changes == nil {
					changes = make(beatRoutingRows)
				}
				// A nonmember can replace a desk or event that used to match.
				changes[obj.CanonicalID] = nil
				if keep {
					changes[obj.CanonicalID] = op.apply
				}
			}
		}
		if obj.Tombstone || err != nil {
			dropSnapshot = true
			continue
		}
		if !cached || dropSnapshot {
			continue
		}
		ops = append(ops, op)
		touched |= op.maps
		if op.newEvent != nil {
			evInv := eventDerivedInv(*op.newEvent)
			if isScorelessClaimEvent(*op.newEvent) {
				// Decided under mu, against what the snapshot holds.
				evInv &^= invScores
			}
			inv |= evInv
		}
		if op.beatEntity {
			inv |= invBeatLifecycle
		}
		if op.groundTargetID != "" {
			hasGroundTarget = true
		}
	}
	if len(ops) == 0 && len(changes) == 0 && !dropSnapshot && !dropRouting {
		return
	}
	if touched&(mapSources|mapBackings) != 0 {
		inv |= invSources
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// The narrow index can be warm even when the full snapshot is cold.
	if routing != nil && c.beatRouting[scope] == routing {
		if dropRouting || !routing.apply(changes) {
			c.invalidateBeatRoutingLocked(scope)
		}
	}
	if !cached {
		return
	}
	// A Reset or invalidation while decoding means these objects may belong
	// to a replaced database; any entry created since loads for itself.
	e, ok := c.entries[scope]
	if !ok || c.gens[scope] != gen {
		return
	}
	if dropSnapshot {
		c.invalidateLocked(scope)
		return
	}
	select {
	case <-e.done:
		if e.snap == nil {
			c.invalidateLocked(scope)
			return
		}
		var addedCols []groundCollision
		var addedDropped []bool
		var batchColIdx map[string]int
		var removedColIDs []string
		var batchEvents map[string]Event
		var seenPrevEvent map[string]struct{}
		for _, op := range ops {
			if op.newEvent != nil && isScorelessClaimEvent(*op.newEvent) {
				// e.snap still holds the state before this batch.
				if _, existed := e.snap.Events[op.eventID]; existed || !e.snap.derived.scoresUnaffectedBy(op.eventID) {
					inv |= invScores
				}
			}
			if op.newEvent != nil {
				checkPrev := true
				if len(ops) > 1 {
					if seenPrevEvent == nil {
						seenPrevEvent = make(map[string]struct{}, len(ops))
					}
					if _, dup := seenPrevEvent[op.eventID]; dup {
						checkPrev = false
					} else {
						seenPrevEvent[op.eventID] = struct{}{}
					}
				}
				if checkPrev {
					if prev, existed := e.snap.Events[op.eventID]; existed {
						inv |= eventDerivedInv(prev)
						if _, wasCol := toGroundCollision(prev); wasCol {
							removedColIDs = append(removedColIDs, op.eventID)
						}
					}
				}
				if gc, isCol := toGroundCollision(*op.newEvent); isCol {
					if batchColIdx == nil {
						batchColIdx = make(map[string]int, 4)
					}
					if idx, seen := batchColIdx[op.eventID]; seen {
						addedCols[idx] = gc
						addedDropped[idx] = false
					} else {
						batchColIdx[op.eventID] = len(addedCols)
						addedCols = append(addedCols, gc)
						addedDropped = append(addedDropped, false)
					}
				} else if idx, seen := batchColIdx[op.eventID]; seen {
					// Later non-collision or owner-private write in the same
					// batch suppresses the earlier collision entry.
					addedDropped[idx] = true
				}
				if hasGroundTarget {
					if batchEvents == nil {
						batchEvents = make(map[string]Event, 4)
					}
					batchEvents[op.eventID] = *op.newEvent
				}
			}
			if op.groundTargetID != "" {
				target, existed := e.snap.Events[op.groundTargetID]
				if !existed && batchEvents != nil {
					target, existed = batchEvents[op.groundTargetID]
				}
				if !existed || isParentGroundForecastEvent(target) {
					inv |= invGround
				}
			}
		}
		if len(addedCols) > 0 {
			w := 0
			for i, gc := range addedCols {
				if !addedDropped[i] {
					addedCols[w] = gc
					w++
				}
			}
			addedCols = addedCols[:w]
		}
		e.copyHeld(touched)
		for _, op := range ops {
			op.apply(e.snap)
		}
		e.snap.derived = e.snap.derived.refreshForCollisions(e.snap, inv, addedCols, removedColIDs)
	default:
		// Each op assigns one map key (including its paired backing hash).
		// Apply in commit order to a private overlay so hot keys cost one
		// entry even across a long cold scan.
		if e.pending == nil {
			e.pending = newWorldSnapshot()
		}
		p := e.pending
		for _, op := range ops {
			op.apply(p)
			if len(p.Entities)+len(p.Sources)+len(p.Events)+len(p.Backings)+len(p.Citations)+len(p.Supersessions)+len(p.Settlements) > maxPendingWrites {
				c.invalidateLocked(scope)
				return
			}
		}
	}
}

// copyHeld readies e.snap for a write to the maps in touched: a held map is
// copied, onto a new snapshot when this one is itself held, so no holder sees
// the write.
func (e *snapshotCacheEntry) copyHeld(touched snapshotMaps) {
	var need snapshotMaps
	for i, r := range e.mapRefs {
		if m := snapshotMaps(1) << i; touched&m != 0 && r.held() {
			need |= m
		}
	}
	if need == 0 {
		return
	}
	if e.structRef.held() {
		next := *e.snap
		e.snap, e.structRef = &next, nil
	}
	e.snap.copyMaps(need)
	for i := range e.mapRefs {
		if need&(1<<i) != 0 {
			e.mapRefs[i] = nil
		}
	}
}

// hold adds one holder to the current snapshot and its maps, returning the
// refs held. An unscoped hold is permanent. Called under SnapshotCache.mu.
func (e *snapshotCacheEntry) hold(unscoped bool) (refs [numSnapshotMaps + 1]*snapshotRef) {
	if e.structRef == nil {
		e.structRef = &snapshotRef{}
	}
	refs[numSnapshotMaps] = e.structRef
	for i := range e.mapRefs {
		if e.mapRefs[i] == nil {
			e.mapRefs[i] = &snapshotRef{}
		}
		refs[i] = e.mapRefs[i]
	}
	for _, r := range refs {
		if unscoped {
			r.unscoped = true
		} else {
			r.holders++
		}
	}
	return refs
}

// writeLock returns the lock that keeps commits of one scope and their
// ApplyObjects in the same order, across Store handles.
func (c *SnapshotCache) writeLock(scope Scope) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.writers == nil {
		c.writers = map[Scope]*sync.Mutex{}
	}
	m, ok := c.writers[scope]
	if !ok {
		m = &sync.Mutex{}
		c.writers[scope] = m
	}
	return m
}

// TryAcquireSharedSnapshot returns a scoped read hold only on an immediately
// available snapshot. A busy cache, including a pending load, is a miss.
func (c *SnapshotCache) TryAcquireSharedSnapshot(scope Scope) (*Snapshot, func(), bool) {
	if c == nil || !c.mu.TryLock() {
		return nil, nil, false
	}
	defer c.mu.Unlock()
	e := c.entries[scope]
	if e == nil || e.reset || e.gen != c.gens[scope] {
		return nil, nil, false
	}
	select {
	case <-e.done:
		if e.err == nil && e.snap != nil {
			return e.snap, c.releaser(e.hold(false)), true
		}
	default:
	}
	return nil, nil, false
}

// view runs fn on the completed cached snapshot without cloning it, reporting
// false when there is none. fn must not retain or mutate the snapshot.
func (c *SnapshotCache) view(scope Scope, fn func(*Snapshot)) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[scope]
	if !ok {
		return false
	}
	select {
	case <-e.done:
		if e.snap == nil {
			return false
		}
		fn(e.snap)
		return true
	default:
		return false
	}
}

// GetOrLoad returns the cached snapshot for scope or runs load once for all
// concurrent callers of the same scope. load keeps ctx's values but not its
// cancellation; each caller, the first included, stops waiting when its own
// ctx ends. The returned snapshot is a clone safe for the caller to mutate.
func (c *SnapshotCache) GetOrLoad(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error)) (*Snapshot, error) {
	snap, _, err := c.get(ctx, scope, load, getClone, snapshotLoadTimeout)
	return snap, err
}

// GetShared is GetOrLoad without the copy: every caller between two writes
// gets the same snapshot, which it must not mutate. It is held for good, so
// the next write copies the maps it touches; prefer AcquireShared.
func (c *SnapshotCache) GetShared(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error)) (*Snapshot, error) {
	snap, _, err := c.get(ctx, scope, load, getPinned, snapshotLoadTimeout)
	return snap, err
}

// AcquireShared is GetShared for a caller that says when it has finished: the
// snapshot is unchanged until release, and writes made with no holder left
// change it in place. The caller must not mutate it, and must not keep it, or
// any of its maps, past release. release is never nil and only its first call
// counts.
func (c *SnapshotCache) AcquireShared(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error)) (*Snapshot, func(), error) {
	return c.get(ctx, scope, load, getAcquire, snapshotLoadTimeout)
}

type getMode int

const (
	getClone getMode = iota
	getPinned
	getAcquire
)

func noRelease() {}

func (c *SnapshotCache) get(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error), mode getMode, budget time.Duration) (*Snapshot, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, noRelease, err
	}
	if c == nil {
		if load == nil {
			return nil, noRelease, nil
		}
		snap, err := load(ctx)
		if err != nil {
			return nil, noRelease, err
		}
		if mode == getClone {
			return snap.clone(), noRelease, nil
		}
		return snap, noRelease, nil
	}
	for {
		c.mu.Lock()
		if c.entries == nil {
			c.entries = map[Scope]*snapshotCacheEntry{}
		}
		if c.gens == nil {
			c.gens = map[Scope]uint64{}
		}
		e, ok := c.entries[scope]
		if !ok {
			loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
			e = &snapshotCacheEntry{gen: c.gens[scope], done: make(chan struct{}), cancel: cancel}
			c.entries[scope] = e
			go c.runLoad(loadCtx, scope, e, load)
		}
		c.mu.Unlock()

		select {
		case <-e.done:
		case <-ctx.Done():
			return nil, noRelease, ctx.Err()
		}

		c.mu.Lock()
		if e.reset {
			c.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return nil, noRelease, err
			}
			continue
		}
		if e.err != nil {
			c.mu.Unlock()
			return nil, noRelease, e.err
		}
		out, release := e.snap, noRelease
		switch {
		case out == nil:
		case mode == getClone:
			out = out.clone()
		case mode == getPinned:
			e.hold(true)
		default:
			release = c.releaser(e.hold(false))
		}
		c.mu.Unlock()
		return out, release, nil
	}
}

func (c *SnapshotCache) releaser(refs [numSnapshotMaps + 1]*snapshotRef) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			for _, r := range refs {
				r.holders--
			}
		})
	}
}

func (c *SnapshotCache) runLoad(ctx context.Context, scope Scope, e *snapshotCacheEntry, load func(context.Context) (*Snapshot, error)) {
	var (
		snap *Snapshot
		err  error
	)
	defer func() {
		// The load has its own goroutine: an unrecovered panic here would
		// take the process down.
		if r := recover(); r != nil {
			snap, err = nil, fmt.Errorf("%w: %v", errSnapshotLoadPanicked, r)
		}
		e.cancel()
		c.mu.Lock()
		defer c.mu.Unlock()
		current := c.entries[scope] == e && c.gens[scope] == e.gen
		if err == nil && current && snap != nil {
			if p := e.pending; p != nil {
				maps.Copy(snap.Entities, p.Entities)
				maps.Copy(snap.Sources, p.Sources)
				maps.Copy(snap.Events, p.Events)
				maps.Copy(snap.Backings, p.Backings)
				maps.Copy(snap.backingHashes, p.backingHashes)
				maps.Copy(snap.Citations, p.Citations)
				maps.Copy(snap.Supersessions, p.Supersessions)
				maps.Copy(snap.Settlements, p.Settlements)
			}
			snap.derived = newSnapshotDerived(snap)
		}
		e.pending = nil
		if !current {
			// The load missed writes or read a replaced database.
			e.reset = true
		}
		e.snap, e.err = snap, err
		if (err != nil || !current) && c.entries[scope] == e {
			delete(c.entries, scope)
		}
		close(e.done)
	}()
	snap, err = load(ctx)
}

// snapshotMaps is a set of a Snapshot's top-level maps.
type snapshotMaps uint8

const (
	mapEntities snapshotMaps = 1 << iota
	mapSources
	mapEvents
	mapBackings // Backings and backingHashes
	mapCitations
	mapSupersessions
	mapSettlements

	allSnapshotMaps = mapSettlements<<1 - 1

	numSnapshotMaps = 7
)

// clone returns a snapshot with fresh top-level maps. Struct values are
// copied by value; callers only replace whole map entries (never mutate maps
// or slices nested inside a snapshot value), so the top-level copies keep
// the cached snapshot immutable.
func (s *Snapshot) clone() *Snapshot {
	if s == nil {
		return nil
	}
	out := *s
	out.derived = nil
	out.copyMaps(allSnapshotMaps)
	return &out
}

// copyMaps replaces each map of s named in maps with a copy of it.
func (s *Snapshot) copyMaps(maps snapshotMaps) {
	if maps&mapEntities != 0 {
		s.Entities = copyMap(s.Entities)
	}
	if maps&mapSources != 0 {
		s.Sources = copyMap(s.Sources)
	}
	if maps&mapEvents != 0 {
		s.Events = copyMap(s.Events)
	}
	if maps&mapBackings != 0 {
		s.Backings = copyMap(s.Backings)
		s.backingHashes = copyMap(s.backingHashes)
	}
	if maps&mapCitations != 0 {
		s.Citations = copyMap(s.Citations)
	}
	if maps&mapSupersessions != 0 {
		s.Supersessions = copyMap(s.Supersessions)
	}
	if maps&mapSettlements != 0 {
		s.Settlements = copyMap(s.Settlements)
	}
}

// copyMap copies m, returning an empty map (never nil) for a nil one.
func copyMap[K comparable, V any](m map[K]V) map[K]V {
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// SQLite can select the first occurrence of a key while encoding/json
// keeps the last. Treat ambiguous routing fields as a reason to reload.
type routingField struct {
	value string
	seen  bool
}

func (f *routingField) UnmarshalJSON(raw []byte) error {
	if f.seen {
		return errors.New("duplicate beat routing field")
	}
	f.seen = true
	return json.Unmarshal(raw, &f.value)
}

// A cold read selects on metadata. When the header and body disagree
// about membership, leave the decision to SQLite (including duplicate keys).
func (op snapshotOp) routingMembership(metadata json.RawMessage) (keep, valid bool) {
	var m struct {
		Entity routingField `json:"entity_kind"`
		Stroke routingField `json:"stroke"`
		Author routingField `json:"author_entity_id"`
	}
	if json.Unmarshal(metadata, &m) != nil {
		return false, false
	}
	bodyMatches := op.deskEntity
	if op.newEvent == nil {
		keep = EntityKind(m.Entity.value) == EntityDesk
	} else {
		e := op.newEvent.Envelope
		bodyMatches = isBeatRoutingEvent(e.Stroke, e.AuthorEntityID)
		keep = isBeatRoutingEvent(Stroke(m.Stroke.value), m.Author.value)
	}
	if !keep || !bodyMatches {
		return false, keep == bodyMatches
	}
	// Struct decoding folds field names. Verify exact SQLite paths on
	// candidates only, after ruling out duplicate fields above.
	var fields map[string]json.RawMessage
	if json.Unmarshal(metadata, &fields) != nil {
		return false, false
	}
	if op.newEvent == nil {
		return true, fields["entity_kind"] != nil
	}
	return true, fields["author_entity_id"] != nil && fields["stroke"] != nil
}

func isBeatRoutingEvent(stroke Stroke, author string) bool {
	return stroke == StrokeOutcome && author == NewsroomFrontEntityID ||
		(stroke == StrokeOutcome || stroke == StrokeForecast) && strings.HasPrefix(author, NewsroomBeatPrefix)
}

// Each canonical row owns one decoded assignment. Keeping canonical IDs
// lets bodyless tombstones and updates remove the previous assignment even
// when the replacement has a different logical ID. Nil means deletion.
type beatRoutingRows map[string]func(*Snapshot)

func (rows beatRoutingRows) build() *newsroomIndex {
	snap := &Snapshot{Entities: map[string]Entity{}, Events: map[string]Event{}}
	for _, apply := range rows {
		apply(snap)
	}
	return buildRoutingIndex(snap)
}

type beatRoutingEntry struct {
	gen     uint64
	done    chan struct{}
	cancel  context.CancelFunc
	reset   bool
	rows    beatRoutingRows
	pending beatRoutingRows
	index   func() *newsroomIndex
	err     error
}

// Under cache.mu. Changes coalesce by canonical ID during a scan.
// Published readers build once per changed batch outside the cache lock.
func (e *beatRoutingEntry) apply(changes beatRoutingRows) bool {
	if e.rows == nil {
		if e.pending == nil {
			e.pending = make(beatRoutingRows)
		}
		maps.Copy(e.pending, changes)
		return len(e.pending) <= maxPendingWrites
	}
	for id, apply := range changes {
		if apply == nil {
			if _, ok := e.rows[id]; !ok {
				continue
			}
			delete(e.rows, id)
		} else {
			e.rows[id] = apply
		}
		e.index = nil
	}
	return true
}

func (c *SnapshotCache) invalidateBeatRoutingLocked(scope Scope) {
	if e := c.beatRouting[scope]; e != nil {
		c.beatRoutingGens[scope]++
		e.reset = true
		e.cancel()
		delete(c.beatRouting, scope)
	}
}

func (c *SnapshotCache) startBeatRouting(ctx context.Context, scope Scope, load func(context.Context) (beatRoutingRows, error)) *beatRoutingEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.beatRouting == nil {
		c.beatRouting = make(map[Scope]*beatRoutingEntry)
		c.beatRoutingGens = make(map[Scope]uint64)
	}
	e := c.beatRouting[scope]
	if e == nil {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), snapshotLoadTimeout)
		e = &beatRoutingEntry{gen: c.beatRoutingGens[scope], done: make(chan struct{}), cancel: cancel}
		c.beatRouting[scope] = e
		go c.runBeatRoutingLoad(loadCtx, scope, e, load)
	}
	return e
}

// getBeatRoutingIndex shares an immutable index independently of the full
// snapshot. Each caller owns its wait, including the caller starting the scan.
func (c *SnapshotCache) getBeatRoutingIndex(ctx context.Context, scope Scope, load func(context.Context) (beatRoutingRows, error)) (*newsroomIndex, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := c.startBeatRouting(ctx, scope, load)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-e.done:
		}
		c.mu.Lock()
		if e.reset {
			c.mu.Unlock()
			continue
		}
		if e.err != nil {
			c.mu.Unlock()
			return nil, e.err
		}
		if e.index == nil {
			e.index = sync.OnceValue(maps.Clone(e.rows).build)
		}
		index := e.index
		c.mu.Unlock()
		idx := index()
		// Reset may have replaced the database while the index was built.
		c.mu.Lock()
		reset := e.reset
		c.mu.Unlock()
		if !reset {
			return idx, nil
		}
	}
}

func (c *SnapshotCache) runBeatRoutingLoad(ctx context.Context, scope Scope, e *beatRoutingEntry, load func(context.Context) (beatRoutingRows, error)) {
	var rows beatRoutingRows
	var err error
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", errSnapshotLoadPanicked, r)
		}
		e.cancel()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.beatRouting[scope] != e || c.beatRoutingGens[scope] != e.gen {
			e.reset = true
		} else if err != nil {
			e.err = err
			delete(c.beatRouting, scope)
		} else {
			e.rows = rows
			e.apply(e.pending)
			e.pending = nil
		}
		close(e.done)
	}()
	rows, err = load(ctx)
}
