package worldmachine

import (
	"slices"
	"sort"
	"strings"
)

// regionIndex holds what one capture batch would otherwise recompute for every
// capture from the same working snapshot: each event's geometry and collision
// text, which events an entity or topic tag can reach, and the attached
// sources by entity.
//
// Over a batch that stages onto a cached snapshot it reads the snapshot's
// captureRegion and layers only what the batch staged over it; otherwise it
// builds the same things itself.
//
// It is exact only while every change to the snapshot's Events, Sources and
// Backings goes through putEvent, putSource and putBacking (Entities change
// nothing it holds, and ingest writes no Supersessions or Settlements). A
// write drops the cached values of each event it can change. The postings only
// ever grow: a stale posting costs one rejected candidate, a missing one would
// lose a neighbour.
//
// It belongs to one goroutine, like the snapshot it indexes.
type regionIndex struct {
	snap snapStore
	// region is the cached view of base, the stored snapshot that snap stages
	// onto; nil when there is none. dirty holds the events the staged records
	// change: those are read through snap and never memoized in region.
	region *captureRegion
	base   *Snapshot
	dirty  map[string]bool
	// backingsByEvent is every event's attached sources, or with a region only
	// those of the events staged backings were added to.
	backingsByEvent map[string][]string
	// events caches per-event values region does not serve, keyed by
	// snap.Events key.
	events map[string]*indexedEvent
	// byEntity and byTag list the collision-target events that carry the
	// entity (envelope or attached source) or the topic tag, or with a region
	// only what staged records add. May repeat keys. Without a region they are
	// built on the first neighbourhood query.
	byEntity, byTag map[string][]string
	posted          bool
	seen            map[string]struct{}
	sources         sourceIndex
	baseSources     sourceSegments
	extraSources    sourceIndex
	layered         bool
	sourcesBuilt    bool
	// fullScan offers every event to every query instead of using postings:
	// for a single query it is the cheaper way to the same answer.
	fullScan bool
	// capture is what classify reads of the last capture's own text.
	capture captureText
}

type indexedEvent struct {
	geometryBuilt bool
	entities      []string
	span          TimeSpan
	vec           []float64

	textBuilt bool
	sourceIDs []string // attached sources of a source-backed event, sorted
	text      string
	tokens    []string // the content tokens of text, sorted and distinct
	polarity  int      // targetTextPolarity of the event and text
}

// newRegionIndex indexes snap, taking ownership of backingsByEvent (nil to
// build it, or to read a cached region's).
func newRegionIndex(snap snapStore, backingsByEvent map[string][]string) *regionIndex {
	x := &regionIndex{snap: snap, events: make(map[string]*indexedEvent)}
	if st, ok := snap.(*stagingSnapshot); ok && backingsByEvent == nil && st.unstaged() {
		if d := st.base.derivedFor(); d != nil {
			x.base, x.region = st.base, d.getCaptureRegion(st.base)
			x.dirty = make(map[string]bool)
			x.backingsByEvent = make(map[string][]string)
			x.byEntity, x.byTag = make(map[string][]string), make(map[string][]string)
			x.posted = true
			return x
		}
	}
	if backingsByEvent == nil {
		backingsByEvent = buildBackingsByEvent(snap)
	}
	if backingsByEvent == nil {
		backingsByEvent = make(map[string][]string)
	}
	x.backingsByEvent = backingsByEvent
	return x
}

// backingIDs is eventID's attached sources. The caller must not change them.
func (x *regionIndex) backingIDs(eventID string) []string {
	if ids, ok := x.backingsByEvent[eventID]; ok || x.region == nil {
		return ids
	}
	return x.region.backingIDs(eventID)
}

// shared is the region's memo for the event, when the staged records leave the
// event as it is stored.
func (x *regionIndex) shared(key string) *eventSlot {
	if x.region == nil || x.dirty[key] {
		return nil
	}
	slot, _ := x.region.slots.newest(key)
	return slot
}

func (x *regionIndex) entry(key string) *indexedEvent {
	e := x.events[key]
	if e == nil {
		e = &indexedEvent{}
		x.events[key] = e
	}
	return e
}

// geometry is effectiveEventGeometryIndexed for the snapshot's event key == ev.
// The caller must not change what it returns.
func (x *regionIndex) geometry(key string, ev Event) *indexedEvent {
	if slot := x.shared(key); slot != nil {
		if e := slot.value.Load(); e != nil {
			return e
		}
		e := &indexedEvent{geometryBuilt: true}
		e.entities, e.span, e.vec = eventGeometry(x.base, ev, x.region.backingIDs(key))
		slot.value.CompareAndSwap(nil, e)
		return slot.value.Load()
	}
	e := x.entry(key)
	if !e.geometryBuilt {
		e.entities, e.span, e.vec = eventGeometry(x.snap, ev, x.backingIDs(key))
		e.geometryBuilt = true
	}
	return e
}

// target returns the collision-comparison values of a neighbour event.
func (x *regionIndex) target(ev Event) *indexedEvent {
	key := ev.Envelope.ID
	slot := x.shared(key)
	e := x.geometry(key, ev)
	if e.textBuilt {
		return e
	}
	if slot != nil {
		full := *e
		full.describe(x.base, ev, x.region.backingIDs(key))
		slot.value.Store(&full)
		return &full
	}
	e.describe(x.snap, ev, x.backingIDs(key))
	return e
}

// describe fills the text values of ev, whose attached sources are ids.
func (e *indexedEvent) describe(snap snapReader, ev Event, ids []string) {
	if ev.Envelope.BackingKind == BackingSources {
		e.sourceIDs = slices.Clone(ids)
		sort.Strings(e.sourceIDs)
	}
	e.text = targetSummaryText(snap, e.sourceIDs, ev)
	e.tokens = contentTokenList(e.text)
	e.polarity = targetTextPolarity(ev, e.text)
	e.textBuilt = true
}

func (x *regionIndex) post(key string, ev Event, entities []string) {
	for _, ent := range entities {
		x.byEntity[ent] = append(x.byEntity[ent], key)
	}
	for _, tag := range ev.Envelope.TopicTags {
		x.byTag[tag] = append(x.byTag[tag], key)
	}
}

func (x *regionIndex) buildPostings() {
	if x.posted {
		return
	}
	x.posted = true
	x.byEntity, x.byTag = make(map[string][]string), make(map[string][]string)
	x.snap.eachEvent(func(key string, ev Event) {
		if isCaptureCollisionTarget(ev) {
			x.post(key, ev, x.geometry(key, ev).entities)
		}
	})
}

// candidates calls visit once for every collision-target event that can share
// an entity or a topic tag with the query. A query with a vector can match any
// event, so then it is every event.
func (x *regionIndex) candidates(entities, tags []string, hasVector bool, visit func(string, Event)) {
	if hasVector || x.fullScan {
		x.snap.eachEvent(visit)
		return
	}
	if len(entities) == 0 && len(tags) == 0 {
		return
	}
	x.buildPostings()
	if x.seen == nil {
		x.seen = make(map[string]struct{})
	}
	clear(x.seen)
	each := func(keys []string) {
		for _, key := range keys {
			if _, dup := x.seen[key]; dup {
				continue
			}
			x.seen[key] = struct{}{}
			if ev, ok := x.snap.event(key); ok {
				visit(key, ev)
			}
		}
	}
	for _, ent := range entities {
		if x.region != nil {
			x.region.byEntity.each(ent, each)
		}
		each(x.byEntity[ent])
	}
	for _, tag := range tags {
		if x.region != nil {
			x.region.byTag.each(tag, each)
		}
		each(x.byTag[tag])
	}
}

func (x *regionIndex) sourcesByEntity() witnessLookup {
	if !x.sourcesBuilt {
		x.sourcesBuilt = true
		switch s := x.snap.(type) {
		case *stagingSnapshot:
			if d := s.base.derivedFor(); d != nil && !s.replaces() {
				x.baseSources, x.layered = d.getSources(s.base), true
				add := func(srcID string) {
					b, backed := s.backing(srcID)
					src, ok := s.source(srcID)
					if !backed || !ok {
						return
					}
					if x.extraSources == nil {
						x.extraSources = make(sourceIndex)
					}
					x.extraSources.add(src, b.EventID)
				}
				for srcID := range s.added.Backings {
					add(srcID)
				}
				// A staged source may be the one a stored backing waits for.
				for srcID := range s.added.Sources {
					if _, staged := s.added.Backings[srcID]; !staged {
						add(srcID)
					}
				}
			}
		case *Snapshot:
			if d := s.derivedFor(); d != nil {
				x.baseSources, x.layered = d.getSources(s), true
			}
		}
		if !x.layered {
			x.sources = computeSourcesByEntityFor(x.snap, nil)
		}
	}
	if x.layered {
		return layeredSourceIndex{base: x.baseSources, extra: x.extraSources}
	}
	return x.sources
}

// attach adds one backed source to the built source index.
func (x *regionIndex) attach(src Source, eventID string) {
	if !x.sourcesBuilt {
		return
	}
	target := &x.sources
	if x.layered {
		target = &x.extraSources
	}
	if *target == nil {
		*target = make(sourceIndex)
	}
	target.add(src, eventID)
}

// changed drops what is cached of an event the staged records change.
func (x *regionIndex) changed(key string) {
	delete(x.events, key)
	if x.region != nil {
		x.dirty[key] = true
	}
}

// reindex drops what an event's cached values were and posts its new entities.
func (x *regionIndex) reindex(key string, added []string) {
	x.changed(key)
	if !x.posted {
		return
	}
	if ev, ok := x.snap.event(key); ok && isCaptureCollisionTarget(ev) {
		if added == nil {
			x.post(key, ev, x.geometry(key, ev).entities)
		} else {
			x.post(key, ev, added)
		}
	}
}

func (x *regionIndex) putEvent(key string, ev Event) {
	x.snap.setEvent(key, ev)
	x.reindex(key, nil)
}

func (x *regionIndex) putSource(src Source) {
	_, existed := x.snap.source(src.ID)
	x.snap.setSource(src)
	b, backed := x.snap.backing(src.ID)
	if !backed {
		return
	}
	if existed {
		// A replaced source would leave its old items in the source index.
		x.sources, x.baseSources, x.extraSources, x.layered, x.sourcesBuilt = nil, sourceSegments{}, nil, false, false
	} else {
		x.attach(src, b.EventID)
	}
	x.reindex(b.EventID, nil)
}

// putBacking adds the backing of a source that has none yet.
func (x *regionIndex) putBacking(b Backing) {
	x.snap.setBacking(b)
	ids, own := x.backingsByEvent[b.EventID]
	if !own && x.region != nil {
		ids = slices.Clone(x.region.backingIDs(b.EventID))
	}
	x.backingsByEvent[b.EventID] = append(ids, b.SourceID)
	src, ok := x.snap.source(b.SourceID)
	if !ok {
		// No geometry to change yet, but the event's source IDs did.
		x.changed(b.EventID)
		return
	}
	x.attach(src, b.EventID)
	added := []string{}
	if ev, ok := x.snap.event(b.EventID); ok && ev.Envelope.BackingKind == BackingSources {
		added = src.Mentions
		if added == nil {
			added = []string{}
		}
	}
	x.reindex(b.EventID, added)
}

// countShared counts the distinct members of b that are in set.
func countShared(set map[string]struct{}, b []string) int {
	n := 0
	for i, y := range b {
		if _, ok := set[y]; ok && !slices.Contains(b[:i], y) {
			n++
		}
	}
	return n
}

func targetSummaryText(snap snapReader, sourceIDs []string, target Event) string {
	var parts []string
	if target.Payload != nil && target.Payload.Claim != nil && strings.TrimSpace(target.Payload.Claim.Summary) != "" {
		parts = append(parts, target.Payload.Claim.Summary)
	}
	if target.Envelope.BackingKind == BackingSources && snap != nil {
		for _, sid := range sourceIDs {
			if s, ok := snap.source(sid); ok {
				if t := strings.TrimSpace(s.Metadata["title"]); t != "" {
					parts = append(parts, t)
				}
			}
		}
	}
	return strings.Join(parts, " ")
}
