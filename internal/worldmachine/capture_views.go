package worldmachine

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"
)

// The capture desk reads two views of the whole scope on every batch: the
// attached sources by entity, and what a neighbourhood query needs of the
// collision targets. Both are kept on snapshotDerived and extended by the
// records a write adds, in layers, so a write neither rebuilds them nor changes
// what a reader of an older snapshot holds. A write that replaces a record
// drops the view and the next read rebuilds it.

// segmented is an immutable string-keyed map held as layers, oldest and largest
// first.
type segmented[V any] struct {
	layers []map[string]V
	sizes  []int
}

// withLayer returns s plus delta, changing neither s nor any map it holds. size
// is delta's weight and combine joins two values of one key, older first. The
// newest layers merge while the newer is at least half the older, so there are
// O(log n) layers and each entry is copied O(log n) times.
func (s segmented[V]) withLayer(delta map[string]V, size int, combine func(older, newer V) V) segmented[V] {
	if len(delta) == 0 {
		return s
	}
	layers := append(slices.Clip(s.layers), delta)
	sizes := append(slices.Clip(s.sizes), size)
	for n := len(layers); n > 1 && 2*sizes[n-1] >= sizes[n-2]; n = len(layers) {
		older, newer := layers[n-2], layers[n-1]
		merged := make(map[string]V, len(older)+len(newer))
		maps.Copy(merged, older)
		for k, v := range newer {
			if o, ok := merged[k]; ok {
				v = combine(o, v)
			}
			merged[k] = v
		}
		size := sizes[n-2] + sizes[n-1]
		layers = append(layers[:n-2:n-2], merged)
		sizes = append(sizes[:n-2:n-2], size)
	}
	return segmented[V]{layers: layers, sizes: sizes}
}

func (s segmented[V]) each(key string, fn func(V)) {
	for _, layer := range s.layers {
		if v, ok := layer[key]; ok {
			fn(v)
		}
	}
}

// newest is the value of key in the newest layer that has it.
func (s segmented[V]) newest(key string) (v V, ok bool) {
	for i := len(s.layers) - 1; i >= 0; i-- {
		if v, ok = s.layers[i][key]; ok {
			return v, true
		}
	}
	return v, false
}

// sourceSegments is a sourceIndex in layers. Every list of every layer is
// ordered when the layer is made, so reading writes nothing.
type sourceSegments struct{ segmented[*entitySources] }

// newSourceSegments indexes every attached source of snap.
func newSourceSegments(snap *Snapshot) sourceSegments {
	idx := computeSourcesByEntityFor(snap, nil)
	return sourceSegments{}.withIndex(idx)
}

// with returns s extended by the sources among ids that snap both holds and
// backs. Each id must be new to s.
func (s sourceSegments) with(snap *Snapshot, ids []string) sourceSegments {
	delta := make(sourceIndex)
	for _, id := range ids {
		b, backed := snap.Backings[id]
		src, ok := snap.Sources[id]
		if !backed || !ok {
			continue
		}
		delta.add(src, b.EventID)
	}
	return s.withIndex(delta)
}

// withIndex orders delta, which s takes over, and layers it onto s.
func (s sourceSegments) withIndex(delta sourceIndex) sourceSegments {
	size := 0
	for _, list := range delta {
		slices.SortFunc(list.items, compareAttachedSources)
		list.ordered = true
		size += len(list.items)
	}
	return sourceSegments{s.withLayer(delta, size, mergeSources)}
}

// mergeSources is the ordered union of two ordered lists.
func mergeSources(a, b *entitySources) *entitySources {
	out := make([]attachedSource, 0, len(a.items)+len(b.items))
	i, j := 0, 0
	for i < len(a.items) && j < len(b.items) {
		if compareAttachedSources(b.items[j], a.items[i]) < 0 {
			out = append(out, b.items[j])
			j++
		} else {
			out = append(out, a.items[i])
			i++
		}
	}
	out = append(append(out, a.items[i:]...), b.items[j:]...)
	return &entitySources{ordered: true, items: out}
}

// each calls fn with each layer's ordered list for ent.
func (s sourceSegments) each(ent string, fn func([]attachedSource)) {
	for _, layer := range s.layers {
		if list := layer[ent]; list != nil {
			fn(list.items)
		}
	}
}

// firstWitness is the earliest of the layers' witnesses. A layer whose first
// candidate is past an upper bound has none in bounds, so this is the witness
// of the one ordered list the layers make.
func (s sourceSegments) firstWitness(fc Event, ent string) (attachedSource, bool) {
	var best attachedSource
	found := false
	for _, layer := range s.layers {
		if w, ok := sourceIndex(layer).firstWitness(fc, ent); ok && (!found || compareAttachedSources(w, best) < 0) {
			best, found = w, true
		}
	}
	return best, found
}

// captureRegion is what a neighbourhood query reads of the stored collision
// targets. It is immutable but for the memo in each slot.
type captureRegion struct {
	// backings is each event's attached source IDs, each layer's lists ordered.
	backings segmented[[]string]
	// byEntity and byTag list the collision-target events that carry the entity
	// (envelope or attached source) or the topic tag. May repeat keys; a stale
	// posting costs one rejected candidate, a missing one would lose a
	// neighbour.
	byEntity, byTag segmented[[]string]
	// slots memoizes each target's comparison values. A write that changes them
	// gives the event a new slot, so an older view keeps reading its own.
	slots segmented[*eventSlot]
}

// eventSlot holds one target's comparison values once a query has read them.
// What it points at is never changed, only replaced by a fuller copy.
type eventSlot struct {
	value atomic.Pointer[indexedEvent]
}

func buildCaptureRegion(snap *Snapshot, backingsByEvent map[string][]string) *captureRegion {
	r := &captureRegion{}
	r.backings = r.backings.withLayer(backingsByEvent, len(snap.Backings), mergeIDs)
	p := newRegionPostings()
	slots := make(map[string]*eventSlot)
	for key, ev := range snap.Events {
		if !isCaptureCollisionTarget(ev) {
			continue
		}
		slots[key] = &eventSlot{}
		var ids []string
		if ev.Envelope.BackingKind == BackingSources {
			ids = backingsByEvent[key]
		}
		entities, _, _ := eventGeometry(snap, ev, ids)
		p.post(key, entities, ev.Envelope.TopicTags)
	}
	r.byEntity = r.byEntity.withLayer(p.byEntity, p.entities, concatIDs)
	r.byTag = r.byTag.withLayer(p.byTag, p.tags, concatIDs)
	r.slots = r.slots.withLayer(slots, len(slots), newerSlot)
	return r
}

// extend returns r with the records delta names, read from snap, which holds
// them. delta replaces nothing r holds.
func (r *captureRegion) extend(snap *Snapshot, delta *writeDelta) *captureRegion {
	out := *r
	backings := make(map[string][]string)
	added := delta.newBackings()
	for _, id := range added {
		if b, ok := snap.Backings[id]; ok {
			backings[b.EventID] = append(backings[b.EventID], id)
		}
	}
	out.backings = r.backings.withLayer(backings, len(added), mergeIDs)

	// touched is each event the write changes, with the entities the sources it
	// newly attaches mention.
	touched := make(map[string][]string)
	for _, id := range delta.newAttachments() {
		if b, ok := snap.Backings[id]; ok {
			touched[b.EventID] = append(touched[b.EventID], snap.Sources[id].Mentions...)
		}
	}
	isNew := make(map[string]bool, len(delta.events))
	for _, id := range delta.events {
		isNew[id] = true
		touched[id] = touched[id]
	}

	p := newRegionPostings()
	slots := make(map[string]*eventSlot)
	for key, mentions := range touched {
		ev, ok := snap.Events[key]
		if !ok || !isCaptureCollisionTarget(ev) {
			continue
		}
		slots[key] = &eventSlot{}
		switch sourceBacked := ev.Envelope.BackingKind == BackingSources; {
		case isNew[key]:
			var ids []string
			if sourceBacked {
				ids = out.backingIDs(key)
			}
			entities, _, _ := eventGeometry(snap, ev, ids)
			p.post(key, entities, ev.Envelope.TopicTags)
		case sourceBacked:
			slices.Sort(mentions)
			p.post(key, slices.Compact(mentions), nil)
		}
	}
	out.byEntity = r.byEntity.withLayer(p.byEntity, p.entities, concatIDs)
	out.byTag = r.byTag.withLayer(p.byTag, p.tags, concatIDs)
	out.slots = r.slots.withLayer(slots, len(slots), newerSlot)
	return &out
}

// backingIDs is eventID's attached sources. The caller must not change them.
func (r *captureRegion) backingIDs(eventID string) []string {
	var one, out []string
	r.backings.each(eventID, func(ids []string) {
		switch {
		case one == nil:
			one = ids
		case out == nil:
			out = mergeIDs(one, ids)
		default:
			out = mergeIDs(out, ids)
		}
	})
	if out != nil {
		return out
	}
	return one
}

type regionPostings struct {
	byEntity, byTag map[string][]string
	entities, tags  int
}

func newRegionPostings() *regionPostings {
	return &regionPostings{byEntity: make(map[string][]string), byTag: make(map[string][]string)}
}

func (p *regionPostings) post(key string, entities, tags []string) {
	for _, ent := range entities {
		p.byEntity[ent] = append(p.byEntity[ent], key)
	}
	for _, tag := range tags {
		p.byTag[tag] = append(p.byTag[tag], key)
	}
	p.entities += len(entities)
	p.tags += len(tags)
}

func concatIDs(a, b []string) []string {
	return append(append(make([]string, 0, len(a)+len(b)), a...), b...)
}

// mergeIDs is concatIDs in ID order.
func mergeIDs(a, b []string) []string {
	out := concatIDs(a, b)
	slices.Sort(out)
	return out
}

func newerSlot(_, newer *eventSlot) *eventSlot { return newer }

// writeDelta is what one write batch adds to, or replaces in, the records the
// capture views are built from.
type writeDelta struct {
	// events, backings and sources are the keys the batch adds, maybe repeated.
	events, backings, sources []string
	// replaced reports a backing or source written over, and replacedTarget a
	// collision-target event written over.
	replaced, replacedTarget bool
}

func (d *writeDelta) newBackings() []string {
	return sortedUnique(slices.Clone(d.backings))
}

// newAttachments is the source IDs whose source or backing the batch adds.
func (d *writeDelta) newAttachments() []string {
	return sortedUnique(concatIDs(d.backings, d.sources))
}

func sortedUnique(ids []string) []string {
	slices.Sort(ids)
	return slices.Compact(ids)
}

type cachedSourcesByEntity struct {
	once  sync.Once
	ready atomic.Bool
	index sourceSegments
}

// extended is the holder for snap, the snapshot after delta: the built index
// plus what delta adds, or an empty holder to rebuild from.
func (c *cachedSourcesByEntity) extended(snap *Snapshot, delta *writeDelta) *cachedSourcesByEntity {
	next := &cachedSourcesByEntity{}
	if delta == nil || delta.replaced || !c.ready.Load() {
		return next
	}
	next.once.Do(func() {
		next.index = c.index.with(snap, delta.newAttachments())
		next.ready.Store(true)
	})
	return next
}

type cachedCaptureRegion struct {
	once  sync.Once
	ready atomic.Bool
	view  *captureRegion
}

// extended is cachedSourcesByEntity.extended for the capture region.
func (c *cachedCaptureRegion) extended(snap *Snapshot, delta *writeDelta) *cachedCaptureRegion {
	next := &cachedCaptureRegion{}
	if delta == nil || delta.replaced || delta.replacedTarget || !c.ready.Load() {
		return next
	}
	next.once.Do(func() {
		next.view = c.view.extend(snap, delta)
		next.ready.Store(true)
	})
	return next
}
