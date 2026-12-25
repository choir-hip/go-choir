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
// It is exact only while every change to the snapshot's Events, Sources and
// Backings goes through putEvent, putSource and putBacking (Entities change
// nothing it holds, and ingest writes no Supersessions or Settlements). A
// write drops the cached values of each event it can change. The postings only
// ever grow: a stale posting costs one rejected candidate, a missing one would
// lose a neighbour.
//
// It belongs to one goroutine, like the snapshot it indexes.
type regionIndex struct {
	snap            *Snapshot
	backingsByEvent map[string][]string
	// events caches per-event values, keyed by snap.Events key.
	events map[string]*indexedEvent
	// byEntity and byTag list the collision-target events that carry the
	// entity (envelope or attached source) or the topic tag. May repeat keys.
	// Built on the first neighbourhood query.
	byEntity, byTag map[string][]string
	posted          bool
	sources         sourceIndex
	sourcesBuilt    bool
	// fullScan offers every event to every query instead of using postings:
	// for a single query it is the cheaper way to the same answer.
	fullScan bool
}

type indexedEvent struct {
	geometryBuilt bool
	entities      []string
	span          TimeSpan
	vec           []float64

	textBuilt bool
	sourceIDs []string // attached sources of a source-backed event, sorted
	text      string
	tokens    map[string]bool
}

// newRegionIndex indexes snap, taking ownership of backingsByEvent (nil to
// build it).
func newRegionIndex(snap *Snapshot, backingsByEvent map[string][]string) *regionIndex {
	if backingsByEvent == nil {
		backingsByEvent = buildBackingsByEvent(snap)
	}
	if backingsByEvent == nil {
		backingsByEvent = make(map[string][]string)
	}
	return &regionIndex{snap: snap, backingsByEvent: backingsByEvent, events: make(map[string]*indexedEvent)}
}

func (x *regionIndex) entry(key string) *indexedEvent {
	e := x.events[key]
	if e == nil {
		e = &indexedEvent{}
		x.events[key] = e
	}
	return e
}

// geometry is effectiveEventGeometryIndexed for snap.Events[key] == ev.
func (x *regionIndex) geometry(key string, ev Event) *indexedEvent {
	e := x.entry(key)
	if !e.geometryBuilt {
		e.entities, e.span, e.vec = effectiveEventGeometryIndexed(x.snap, ev, x.backingsByEvent)
		e.geometryBuilt = true
	}
	return e
}

// target returns the collision-comparison values of a neighbour event.
func (x *regionIndex) target(ev Event) *indexedEvent {
	key := ev.Envelope.ID
	e := x.geometry(key, ev)
	if !e.textBuilt {
		if ev.Envelope.BackingKind == BackingSources {
			e.sourceIDs = slices.Clone(x.backingsByEvent[key])
			sort.Strings(e.sourceIDs)
		}
		e.text = targetSummaryText(x.snap, e.sourceIDs, ev)
		e.tokens = captureContentTokens(e.text)
		e.textBuilt = true
	}
	return e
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
	for key, ev := range x.snap.Events {
		if isCaptureCollisionTarget(ev) {
			x.post(key, ev, x.geometry(key, ev).entities)
		}
	}
}

// candidates calls visit once for every collision-target event that can share
// an entity or a topic tag with the query. A query with a vector can match any
// event, so then it is every event.
func (x *regionIndex) candidates(entities, tags []string, hasVector bool, visit func(string, Event)) {
	if hasVector || x.fullScan {
		for key, ev := range x.snap.Events {
			visit(key, ev)
		}
		return
	}
	if len(entities) == 0 && len(tags) == 0 {
		return
	}
	x.buildPostings()
	seen := make(map[string]struct{})
	each := func(keys []string) {
		for _, key := range keys {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			if ev, ok := x.snap.Events[key]; ok {
				visit(key, ev)
			}
		}
	}
	for _, ent := range entities {
		each(x.byEntity[ent])
	}
	for _, tag := range tags {
		each(x.byTag[tag])
	}
}

func (x *regionIndex) sourcesByEntity() sourceIndex {
	if !x.sourcesBuilt {
		x.sources = buildSourcesByEntity(x.snap)
		x.sourcesBuilt = true
	}
	return x.sources
}

// attach adds one backed source to the built source index.
func (x *regionIndex) attach(src Source, eventID string) {
	if !x.sourcesBuilt {
		return
	}
	if x.sources == nil {
		x.sources = make(sourceIndex)
	}
	item := attachedSource{arrivedAt: src.ArrivedAt, id: src.ID, eventID: eventID}
	for _, ent := range src.Mentions {
		list := x.sources[ent]
		if list == nil {
			list = &entitySources{}
			x.sources[ent] = list
		}
		list.items = append(list.items, item)
		list.ordered = false
	}
}

// reindex drops what an event's cached values were and posts its new entities.
func (x *regionIndex) reindex(key string, added []string) {
	delete(x.events, key)
	if !x.posted {
		return
	}
	if ev, ok := x.snap.Events[key]; ok && isCaptureCollisionTarget(ev) {
		if added == nil {
			x.post(key, ev, x.geometry(key, ev).entities)
		} else {
			x.post(key, ev, added)
		}
	}
}

func (x *regionIndex) putEvent(key string, ev Event) {
	x.snap.Events[key] = ev
	x.reindex(key, nil)
}

func (x *regionIndex) putSource(src Source) {
	_, existed := x.snap.Sources[src.ID]
	x.snap.Sources[src.ID] = src
	b, backed := x.snap.Backings[src.ID]
	if !backed {
		return
	}
	if existed {
		// A replaced source would leave its old items in the source index.
		x.sources, x.sourcesBuilt = nil, false
	} else {
		x.attach(src, b.EventID)
	}
	x.reindex(b.EventID, nil)
}

// putBacking adds the backing of a source that has none yet.
func (x *regionIndex) putBacking(b Backing) {
	x.snap.Backings[b.SourceID] = b
	x.backingsByEvent[b.EventID] = append(x.backingsByEvent[b.EventID], b.SourceID)
	src, ok := x.snap.Sources[b.SourceID]
	if !ok {
		// No geometry to change yet, but the event's source IDs did.
		delete(x.events, b.EventID)
		return
	}
	x.attach(src, b.EventID)
	added := []string{}
	if ev, ok := x.snap.Events[b.EventID]; ok && ev.Envelope.BackingKind == BackingSources {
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

func targetSummaryText(snap *Snapshot, sourceIDs []string, target Event) string {
	var parts []string
	if target.Payload != nil && target.Payload.Claim != nil && strings.TrimSpace(target.Payload.Claim.Summary) != "" {
		parts = append(parts, target.Payload.Claim.Summary)
	}
	if target.Envelope.BackingKind == BackingSources && snap != nil {
		for _, sid := range sourceIDs {
			if s, ok := snap.Sources[sid]; ok {
				if t := strings.TrimSpace(s.Metadata["title"]); t != "" {
					parts = append(parts, t)
				}
			}
		}
	}
	return strings.Join(parts, " ")
}
