package worldmachine

// snapReader is what the neighbourhood, geometry and staging helpers read of a
// scope: a *Snapshot, or a stagingSnapshot over one. The methods of a nil
// *Snapshot find nothing.
type snapReader interface {
	entity(id string) (Entity, bool)
	source(id string) (Source, bool)
	event(id string) (Event, bool)
	backing(sourceID string) (Backing, bool)
	settlement(forecastID string) (HorizonSettlement, bool)
	supersession(forecastID string) (string, bool)
	eachEvent(func(key string, ev Event))
	eachBacking(func(sourceID string, b Backing))
	backingCount() int
}

// snapStore is a snapReader a writer can stage records into.
type snapStore interface {
	snapReader
	setEntity(Entity)
	setSource(Source)
	setEvent(key string, ev Event)
	setBacking(Backing)
}

func (s *Snapshot) entity(id string) (v Entity, ok bool) {
	if s != nil {
		v, ok = s.Entities[id]
	}
	return v, ok
}

func (s *Snapshot) source(id string) (v Source, ok bool) {
	if s != nil {
		v, ok = s.Sources[id]
	}
	return v, ok
}

func (s *Snapshot) event(id string) (v Event, ok bool) {
	if s != nil {
		v, ok = s.Events[id]
	}
	return v, ok
}

func (s *Snapshot) backing(sourceID string) (v Backing, ok bool) {
	if s != nil {
		v, ok = s.Backings[sourceID]
	}
	return v, ok
}

func (s *Snapshot) settlement(forecastID string) (v HorizonSettlement, ok bool) {
	if s != nil {
		v, ok = s.Settlements[forecastID]
	}
	return v, ok
}

func (s *Snapshot) supersession(forecastID string) (v string, ok bool) {
	if s != nil {
		v, ok = s.Supersessions[forecastID]
	}
	return v, ok
}

func (s *Snapshot) eachEvent(fn func(string, Event)) {
	if s == nil {
		return
	}
	for k, v := range s.Events {
		fn(k, v)
	}
}

func (s *Snapshot) eachBacking(fn func(string, Backing)) {
	if s == nil {
		return
	}
	for k, v := range s.Backings {
		fn(k, v)
	}
}

func (s *Snapshot) backingCount() int {
	if s == nil {
		return 0
	}
	return len(s.Backings)
}

func (s *Snapshot) setEntity(e Entity)            { s.Entities[e.ID] = e }
func (s *Snapshot) setSource(src Source)          { s.Sources[src.ID] = src }
func (s *Snapshot) setEvent(key string, ev Event) { s.Events[key] = ev }
func (s *Snapshot) setBacking(b Backing)          { s.Backings[b.SourceID] = b }

// stagingSnapshot is a read-only base snapshot plus the records one writer has
// staged over it. A batch writer reads its own staged records without copying
// the scope's maps and without changing what other readers hold.
type stagingSnapshot struct {
	base  *Snapshot
	added Snapshot // the staged records; maps are made on first write
}

func newStagingSnapshot(base *Snapshot) *stagingSnapshot {
	return &stagingSnapshot{base: base}
}

// unstaged reports that no source, event or backing is staged.
func (s *stagingSnapshot) unstaged() bool {
	return len(s.added.Sources) == 0 && len(s.added.Events) == 0 && len(s.added.Backings) == 0
}

// replaces reports that a staged source or backing writes over a stored one.
func (s *stagingSnapshot) replaces() bool {
	for id := range s.added.Sources {
		if _, ok := s.base.source(id); ok {
			return true
		}
	}
	for id := range s.added.Backings {
		if _, ok := s.base.backing(id); ok {
			return true
		}
	}
	return false
}

func (s *stagingSnapshot) entity(id string) (Entity, bool) {
	if v, ok := s.added.Entities[id]; ok {
		return v, true
	}
	return s.base.entity(id)
}

func (s *stagingSnapshot) source(id string) (Source, bool) {
	if v, ok := s.added.Sources[id]; ok {
		return v, true
	}
	return s.base.source(id)
}

func (s *stagingSnapshot) event(id string) (Event, bool) {
	if v, ok := s.added.Events[id]; ok {
		return v, true
	}
	return s.base.event(id)
}

func (s *stagingSnapshot) backing(sourceID string) (Backing, bool) {
	if v, ok := s.added.Backings[sourceID]; ok {
		return v, true
	}
	return s.base.backing(sourceID)
}

// Writers stage no settlements or supersessions.
func (s *stagingSnapshot) settlement(id string) (HorizonSettlement, bool) {
	return s.base.settlement(id)
}

func (s *stagingSnapshot) supersession(id string) (string, bool) {
	return s.base.supersession(id)
}

func (s *stagingSnapshot) eachEvent(fn func(string, Event)) {
	for k, v := range s.added.Events {
		fn(k, v)
	}
	s.base.eachEvent(func(k string, v Event) {
		if _, staged := s.added.Events[k]; !staged {
			fn(k, v)
		}
	})
}

func (s *stagingSnapshot) eachBacking(fn func(string, Backing)) {
	for k, v := range s.added.Backings {
		fn(k, v)
	}
	s.base.eachBacking(func(k string, v Backing) {
		if _, staged := s.added.Backings[k]; !staged {
			fn(k, v)
		}
	})
}

func (s *stagingSnapshot) backingCount() int {
	n := s.base.backingCount()
	for k := range s.added.Backings {
		if _, ok := s.base.backing(k); !ok {
			n++
		}
	}
	return n
}

func (s *stagingSnapshot) setEntity(e Entity) {
	if s.added.Entities == nil {
		s.added.Entities = make(map[string]Entity)
	}
	s.added.Entities[e.ID] = e
}

func (s *stagingSnapshot) setSource(src Source) {
	if s.added.Sources == nil {
		s.added.Sources = make(map[string]Source)
	}
	s.added.Sources[src.ID] = src
}

func (s *stagingSnapshot) setEvent(key string, ev Event) {
	if s.added.Events == nil {
		s.added.Events = make(map[string]Event)
	}
	s.added.Events[key] = ev
}

func (s *stagingSnapshot) setBacking(b Backing) {
	if s.added.Backings == nil {
		s.added.Backings = make(map[string]Backing)
	}
	s.added.Backings[b.SourceID] = b
}
