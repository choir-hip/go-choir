package objectgraph

import (
	"context"
	"sync"
)

// kindWatchPending bounds the ids a KindWatch holds between two Takes. Past
// it the watch reports "all", which is cheaper for its reader than reading
// that many objects one at a time.
const kindWatchPending = 4096

// KindWatch collects the canonical ids of one kind that may have changed
// since the last Take. It over-approximates: an id is noted once a write of
// it has returned, committed or not, so the reader reads the object again and
// the database, not the note, says what it is now. A cache that reads through
// a KindWatch is coherent with every write made through the SQLStore that
// owns it; a writer that runs its own SQL on og_objects must Note or NoteAll
// after its commit.
type KindWatch struct {
	mu  sync.Mutex
	ids map[string]struct{}
	all bool
}

// Note records that canonical id may have changed.
func (w *KindWatch) Note(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.all {
		return
	}
	if len(w.ids) >= kindWatchPending {
		w.all, w.ids = true, nil
		return
	}
	if w.ids == nil {
		w.ids = map[string]struct{}{}
	}
	w.ids[id] = struct{}{}
}

// NoteAll records that any object of the kind may have changed.
func (w *KindWatch) NoteAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all, w.ids = true, nil
}

// Take returns and forgets what was noted. all means every object of the kind
// may have changed and ids is empty.
func (w *KindWatch) Take() (ids []string, all bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.ids {
		ids = append(ids, id)
	}
	all = w.all
	w.ids, w.all = nil, false
	return ids, all
}

// Watch returns the store's watch of kind, creating it on first use. A write
// that committed before the watch existed is not noted, so a reader creates
// the watch first and loads after.
func (s *SQLStore) Watch(kind ObjectKind) *KindWatch {
	w, _ := s.watches.LoadOrStore(kind, &KindWatch{})
	return w.(*KindWatch)
}

// NoteWritten tells the watch of kind, if any, that id may have changed (for
// writers that bypass PutObject, PutBatch and DeleteObject).
func (s *SQLStore) NoteWritten(kind ObjectKind, id string) {
	if w, ok := s.watches.Load(kind); ok {
		w.(*KindWatch).Note(id)
	}
}

func (s *SQLStore) noteObjects(objs []Object) {
	for i := range objs {
		s.NoteWritten(objs[i].ObjectKind, objs[i].CanonicalID)
	}
}

// noteDeleted notes a delete, whose kind only the id carries: an id that does
// not parse is noted to every watch.
func (s *SQLStore) noteDeleted(id string) {
	kind, _, _, err := ParseCanonicalID(id)
	if err != nil {
		s.watches.Range(func(_, w any) bool {
			w.(*KindWatch).Note(id)
			return true
		})
		return
	}
	s.NoteWritten(kind, id)
}

// CheckReadKind is the read gate of one kind for ctx, for a caller that
// answers a read from what it loaded earlier.
func CheckReadKind(ctx context.Context, kind ObjectKind) error {
	return checkReadKind(ctx, kind)
}
