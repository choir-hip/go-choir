package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The story-index projection (modular architecture plan section 8.4, X8 and
// X9; MA3.7a). Texture is the custodian of stories, and management used to
// read them straight from Texture's documents and revisions to list the
// library and to give the intake labeler its candidates. Now Texture
// publishes a projection of what management uses, one row per story
// (headline, lede, version and ids) and one library row that mirrors the
// story-library head; management reads only those rows.
//
// Texture writes the rows where it writes the story: the opening writes the
// story's row and advances the mirror in the same batch as the head
// (openStories). A revision, an archive or an owner edit changes the
// document through many store paths, so the custodian also reconciles the
// rows against its documents on demand (PublishStoryIndex), which every
// management read of the index runs first. Both writers declare the Texture
// custodian, taken from the registry; nothing here names a desk.

const ogKindStoryIndex = objectgraph.ObjectKind("choir.story_index")

func storyIndexRowKey(docID string) string { return "story:" + docID }

type storyIndexScopeKey struct{ ownerID, computerID string }

// storyIndexEntry is the per-scope story-index cache: whether the published
// index matches the source and index generations observed, whether the listed
// summaries match the index generation, and the in-flight publish flight.
type storyIndexEntry struct {
	publishedSourceGen uint64
	publishedIndexGen  uint64
	publishedValid     bool

	listIndexGen uint64
	listValid    bool
	summaries    []StorySummary

	flight *storyIndexFlight
}

type storyIndexFlight struct {
	done chan struct{}
	err  error
}

// storyIndexCache coalesces concurrent PublishStoryIndex calls and caches the
// story index per (owner, computer) against the SQLStore's monotonic write
// generations. Any committed write to a document, revision, library head or
// index row bumps a generation and invalidates the affected view.
type storyIndexCache struct {
	mu     sync.Mutex
	scopes map[storyIndexScopeKey]*storyIndexEntry
	// reconcileRuns, listLoads and rowScans count singleflight reconciles,
	// cache-miss index reads and full scope row scans; tests use them to prove
	// cache hits and story opens do no full-kind reads.
	reconcileRuns atomic.Uint64
	listLoads     atomic.Uint64
	rowScans      atomic.Uint64
}

func (c *storyIndexCache) entryLocked(key storyIndexScopeKey) *storyIndexEntry {
	if c.scopes == nil {
		c.scopes = map[storyIndexScopeKey]*storyIndexEntry{}
	}
	entry := c.scopes[key]
	if entry == nil {
		entry = &storyIndexEntry{}
		c.scopes[key] = entry
	}
	return entry
}

func (c *storyIndexCache) reset() {
	c.mu.Lock()
	c.scopes = nil
	c.mu.Unlock()
}

// storyIndexReconcileHook, when set by a test, runs in the singleflight leader
// after it takes the flight and before reconciling. It holds one reconcile
// open while concurrent callers arrive.
var storyIndexReconcileHook func()

// textureCustodianCtx declares the custodian of Texture's documents as the
// writer and the reader of ctx: the host-side Texture handler acting as the
// custodian.
func textureCustodianCtx(ctx context.Context) context.Context {
	w, ok := objectgraph.CustodianOf(ogKindTexDoc)
	if !ok {
		objectgraph.FailOnUnknownCustodian(ogKindTexDoc)
		return ctx
	}
	return objectgraph.WithReader(objectgraph.WithWriter(ctx, w), w)
}

func storyIndexObject(ownerID, computerID, key string, entry types.StoryIndexEntry, prior *objectgraph.Object, now time.Time) (objectgraph.Object, objectgraph.ObjectCondition, error) {
	meta := map[string]any{"computer_id": computerID}
	if entry.DocID != "" {
		meta["doc_id"] = entry.DocID
	}
	created := now
	if prior != nil {
		created = prior.CreatedAt
	}
	obj, err := lifecycleObject(ogKindStoryIndex, ownerID, computerID, key, entry, meta, created, now)
	if err != nil {
		return objectgraph.Object{}, objectgraph.ObjectCondition{}, err
	}
	cond := objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID}
	if prior != nil {
		cond.Exists, cond.ExpectedContentHash = true, prior.ContentHash
		cond.AllowTombstone = prior.Tombstone // revives a withdrawn row
	}
	return obj, cond, nil
}

// storyIndexRows reads the scope's index rows by key. It is the full-reconcile
// read: work is bounded by the scope's (kind, owner, computer) index range,
// never the whole kind.
// A withdrawn (tombstoned) row has no body and reads as absent; it is
// returned in tombs by canonical id so a rewrite conditions on it.
func (s *Store) storyIndexRows(ctx context.Context, ownerID, computerID string) (map[string]objectgraph.Object, map[string]objectgraph.Object, error) {
	s.storyIndexCache.rowScans.Add(1)
	store := s.ogReadStore
	if store == nil {
		store = s.ogStore
	}
	if store == nil {
		return nil, nil, fmt.Errorf("store: object graph not initialized")
	}
	rows := map[string]objectgraph.Object{}
	tombs := map[string]objectgraph.Object{}
	afterCanonicalID := ""
	for {
		page, err := store.ListObjectsByKindOwnerComputerPage(ctx, string(ogKindStoryIndex), ownerID, computerID, afterCanonicalID, ogMetadataPageSize)
		if err != nil {
			return nil, nil, err
		}
		if len(page) == 0 {
			return rows, tombs, nil
		}
		for _, obj := range page {
			if obj.Tombstone {
				tombs[obj.CanonicalID] = obj
				continue
			}
			var e types.StoryIndexEntry
			if err := json.Unmarshal(obj.Body, &e); err != nil {
				return nil, nil, err
			}
			key := types.StoryIndexLibraryKey
			if e.Library == nil {
				key = storyIndexRowKey(e.DocID)
			}
			rows[key] = obj
		}
		nextCursor := page[len(page)-1].CanonicalID
		if nextCursor == "" || nextCursor <= afterCanonicalID {
			return nil, nil, fmt.Errorf("store: object page did not advance canonical ID cursor")
		}
		afterCanonicalID = nextCursor
	}
}

// PublishStoryIndex is the Texture custodian publishing its story index for
// one computer: it reconciles the rows against the stories (headline, lede,
// version, ids, archive) and the library row against the story-library head,
// writing only what differs. It is idempotent and safe to run on any read.
func (s *Store) PublishStoryIndex(ctx context.Context, ownerID, computerID string) error {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return fmt.Errorf("story index: owner_id and computer_id are required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = textureCustodianCtx(ctx)
	// No lock: the reads are a snapshot and every write is conditioned on the
	// row (or the head) that was read, so a concurrent open or revision makes
	// the write conflict and the pass reads again. Holding trajectoryMu for
	// the O(stories) pass would stall every inbox writer.
	key := storyIndexScopeKey{ownerID: ownerID, computerID: computerID}
	for {
		s.storyIndexCache.mu.Lock()
		entry := s.storyIndexCache.entryLocked(key)
		sourceGen, indexGen := s.ogStore.StoryIndexGenerations()
		if entry.publishedValid && entry.publishedSourceGen == sourceGen && entry.publishedIndexGen == indexGen {
			s.storyIndexCache.mu.Unlock()
			return nil
		}
		if flight := entry.flight; flight != nil {
			s.storyIndexCache.mu.Unlock()
			select {
			case <-flight.done:
				if flight.err == nil {
					// Re-check generations in case a write landed after the
					// joined flight started.
					continue
				}
				if ctx.Err() == nil && (errors.Is(flight.err, context.Canceled) || errors.Is(flight.err, context.DeadlineExceeded)) {
					// The leader's own context ended; retry under this caller's.
					continue
				}
				return flight.err
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		flight := &storyIndexFlight{done: make(chan struct{})}
		entry.flight = flight
		entry.publishedValid = false
		s.storyIndexCache.reconcileRuns.Add(1)
		hook := storyIndexReconcileHook
		s.storyIndexCache.mu.Unlock()
		return s.runStoryIndexFlight(ctx, ownerID, computerID, entry, flight, sourceGen, hook)
	}
}

// runStoryIndexFlight executes one PublishStoryIndex flight and guarantees
// entry.flight is cleared and flight.done is closed even if reconcile panics.
func (s *Store) runStoryIndexFlight(
	ctx context.Context,
	ownerID, computerID string,
	entry *storyIndexEntry,
	flight *storyIndexFlight,
	sourceGen uint64,
	hook func(),
) error {
	completed := false
	var err error
	var sourceAfter, indexAfter uint64
	defer func() {
		if !completed {
			flight.err = fmt.Errorf("story index reconcile panicked")
		} else {
			flight.err = err
		}
		s.storyIndexCache.mu.Lock()
		if completed && err == nil && sourceAfter == sourceGen {
			entry.publishedValid = true
			entry.publishedSourceGen = sourceAfter
			entry.publishedIndexGen = indexAfter
		} else {
			entry.publishedValid = false
		}
		if entry.flight == flight {
			entry.flight = nil
		}
		close(flight.done)
		s.storyIndexCache.mu.Unlock()
	}()
	if hook != nil {
		hook()
	}
	err = s.reconcileStoryIndexPublished(ctx, ownerID, computerID)
	if err == nil {
		sourceAfter, indexAfter = s.ogStore.StoryIndexGenerations()
	}
	completed = true
	return err
}

// observeStoryBatchAfterCommit bumps objectgraph story generations after a
// projection batch commits (including failed-append recovery projections that
// bypass PutObject/PutBatch).
func (s *Store) observeStoryBatchAfterCommit(batch *computerevent.ProjectionBatch) {
	if s == nil || batch == nil || s.ogStore == nil {
		return
	}
	for _, op := range batch.Ops {
		switch strings.TrimSpace(op.Kind) {
		case computerevent.ProjectionOpObject:
			var head struct {
				ObjectKind string `json:"object_kind"`
			}
			if err := json.Unmarshal(op.Body, &head); err != nil {
				s.ogStore.NoteStoryDelete()
				return
			}
			s.ogStore.NoteStoryKind(objectgraph.ObjectKind(head.ObjectKind))
		case computerevent.ProjectionOpColdEdgeRetire:
			// Neither mode removes a live document/revision pair.
			continue
		case computerevent.ProjectionOpColdPackRetire:
			p, err := computerevent.DecodeColdPackRetire(op.Body)
			if err != nil || p.ObjectKind == string(ogKindTexRev) {
				s.ogStore.NoteStoryDelete()
				return
			}
		case computerevent.ProjectionOpObjectRetire, computerevent.ProjectionOpActorWakeRetire, computerevent.ProjectionOpTextureSourceSetRetire, computerevent.ProjectionOpTextureSourceEntityRetire:
			s.ogStore.NoteStoryDelete()
			return
		}
	}
}

// reconcileStoryIndexPublished runs the full conditional reconcile pass with
// bounded conflict retries.
func (s *Store) reconcileStoryIndexPublished(ctx context.Context, ownerID, computerID string) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		if err = s.reconcileStoryIndex(ctx, ownerID, computerID); !errors.Is(err, objectgraph.ErrConflict) {
			return err
		}
	}
	return err
}

func sameStoryIndexEntry(a, b types.StoryIndexEntry) bool {
	return a.DocID == b.DocID && a.TrajectoryID == b.TrajectoryID && a.RevisionID == b.RevisionID && a.Headline == b.Headline &&
		a.Lede == b.Lede && a.MainPoint == b.MainPoint && a.Succeeds == b.Succeeds && a.Version == b.Version && a.UpdatedAt.Equal(b.UpdatedAt) && a.Archived == b.Archived
}

// reconcileStoryIndexLibrary reconciles only the library row against the
// story-library head, reading the row by primary key. The story open path
// needs this backfill on an old tape (the head exists before the projection),
// and it writes its own story row in the same batch; listing every story row
// to check one mirror row made each open decode the whole library.
func (s *Store) reconcileStoryIndexLibrary(ctx context.Context, ownerID, computerID string) error {
	head, err := loadInboxCached[types.StoryLibraryHead](ctx, s, ogKindStoryLibraryHead, ownerID, computerID, storyLibraryKey)
	if err != nil {
		return err
	}
	var prior *objectgraph.Object
	var libCur types.StoryIndexEntry
	obj, err := s.lifecycleGetObject(ctx, ogKindStoryIndex, ownerID, computerID, types.StoryIndexLibraryKey)
	switch {
	case err == nil:
		p := obj
		prior = &p
		if !obj.Tombstone {
			if err := json.Unmarshal(obj.Body, &libCur); err != nil {
				return err
			}
		}
	case errors.Is(err, ErrNotFound):
	default:
		return err
	}
	if prior != nil && !prior.Tombstone && libCur.Library != nil && libCur.Library.Head == head.value.Head {
		return nil
	}
	value := head.value
	obj, cond, err := storyIndexObject(ownerID, computerID, types.StoryIndexLibraryKey, types.StoryIndexEntry{Library: &value}, prior, time.Now().UTC())
	if err != nil {
		return err
	}
	return s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{cond}, objectgraph.Batch{Objects: []objectgraph.Object{obj}})
}

// reconcileStoryIndex does PublishStoryIndex's full projection work with the
// custodian declared. It takes no trajectoryMu: the reads are a snapshot and
// every write is conditioned on the row (or the head) that was read, so a
// concurrent open or revision makes the write conflict and the pass reads
// again. Only the opening path's library-only backfill
// (reconcileStoryIndexLibrary, called under trajectoryMu by
// commitInboxRecordsLocked) is serialized with inbox writers.
func (s *Store) reconcileStoryIndex(ctx context.Context, ownerID, computerID string) error {
	rows, tombs, err := s.storyIndexRows(ctx, ownerID, computerID)
	if err != nil {
		return err
	}
	// priorOf is the row to condition a write on: the live row, else a
	// withdrawn one.
	priorOf := func(key string) *objectgraph.Object {
		if p, ok := rows[key]; ok {
			return &p
		}
		if id, err := lifecycleCanonicalID(ogKindStoryIndex, ownerID, computerID, key); err == nil {
			if p, ok := tombs[id]; ok {
				return &p
			}
		}
		return nil
	}
	now := time.Now().UTC()
	var objects []objectgraph.Object
	var conditions []objectgraph.ObjectCondition
	docs, err := s.ListStoryDocuments(ctx, ownerID, computerID, time.Time{}, "", 0)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	for _, sum := range s.StorySummariesOf(ctx, docs) {
		key := storyIndexRowKey(sum.DocID)
		live[key] = true
		want := types.StoryIndexEntry{DocID: sum.DocID, TrajectoryID: sum.TrajectoryID, RevisionID: sum.RevisionID,
			Headline: sum.Headline, Lede: sum.Lede, MainPoint: sum.MainPoint, Succeeds: sum.Succeeds, Version: sum.Version, UpdatedAt: sum.UpdatedAt.UTC()}
		if prior, had := rows[key]; had {
			var cur types.StoryIndexEntry
			if json.Unmarshal(prior.Body, &cur) == nil && sameStoryIndexEntry(cur, want) {
				continue
			}
		}
		priorPtr := priorOf(key)
		obj, cond, err := storyIndexObject(ownerID, computerID, key, want, priorPtr, now)
		if err != nil {
			return err
		}
		objects, conditions = append(objects, obj), append(conditions, cond)
	}
	for key, prior := range rows {
		if live[key] || key == types.StoryIndexLibraryKey {
			continue
		}
		var cur types.StoryIndexEntry
		if json.Unmarshal(prior.Body, &cur) != nil || cur.Archived {
			continue
		}
		cur.Archived = true
		obj, cond, err := storyIndexObject(ownerID, computerID, key, cur, &prior, now)
		if err != nil {
			return err
		}
		objects, conditions = append(objects, obj), append(conditions, cond)
	}
	// The library row mirrors the head the custodian keeps.
	head, err := loadInboxCached[types.StoryLibraryHead](ctx, s, ogKindStoryLibraryHead, ownerID, computerID, storyLibraryKey)
	if err != nil {
		return err
	}
	libPrior := priorOf(types.StoryIndexLibraryKey)
	var libCur types.StoryIndexEntry
	if prior, had := rows[types.StoryIndexLibraryKey]; had {
		_ = json.Unmarshal(prior.Body, &libCur)
	}
	if libPrior == nil || libCur.Library == nil || libCur.Library.Head != head.value.Head {
		value := head.value
		obj, cond, err := storyIndexObject(ownerID, computerID, types.StoryIndexLibraryKey, types.StoryIndexEntry{Library: &value}, libPrior, now)
		if err != nil {
			return err
		}
		objects, conditions = append(objects, obj), append(conditions, cond)
	}
	if len(objects) == 0 {
		return nil
	}
	return s.ogStore.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects})
}

// ListStoryIndex reads the story-index projection as the caller (management's
// reader): the computer's stories, newest first (ties by doc id), after the
// cursor (before, beforeDoc), at most limit (0: all). It reads no document.
func (s *Store) ListStoryIndex(ctx context.Context, ownerID, computerID string, before time.Time, beforeDoc string, limit int) ([]StorySummary, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("stories: owner_id and computer_id are required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := objectgraph.CheckReadAs(ctx, ogKindStoryIndex); err != nil {
		return nil, err
	}
	key := storyIndexScopeKey{ownerID: ownerID, computerID: computerID}
	_, indexGen := s.ogStore.StoryIndexGenerations()
	s.storyIndexCache.mu.Lock()
	entry := s.storyIndexCache.entryLocked(key)
	if entry.listValid && entry.listIndexGen == indexGen {
		out := storyIndexPage(entry.summaries, before, beforeDoc, limit)
		s.storyIndexCache.mu.Unlock()
		return out, nil
	}
	s.storyIndexCache.mu.Unlock()

	s.storyIndexCache.listLoads.Add(1)
	rows, _, err := s.storyIndexRows(ctx, ownerID, computerID)
	if err != nil {
		return nil, err
	}
	var all []StorySummary
	for rowKey, obj := range rows {
		if rowKey == types.StoryIndexLibraryKey {
			continue
		}
		var e types.StoryIndexEntry
		if err := json.Unmarshal(obj.Body, &e); err != nil {
			return nil, err
		}
		if e.Archived {
			continue
		}
		all = append(all, StorySummary{DocID: e.DocID, TrajectoryID: e.TrajectoryID, Headline: e.Headline, Lede: e.Lede, MainPoint: e.MainPoint, Succeeds: e.Succeeds,
			UpdatedAt: e.UpdatedAt, Version: e.Version, RevisionID: e.RevisionID})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].UpdatedAt.Equal(all[j].UpdatedAt) {
			return all[i].UpdatedAt.After(all[j].UpdatedAt)
		}
		return all[i].DocID < all[j].DocID
	})
	if _, indexAfter := s.ogStore.StoryIndexGenerations(); indexAfter == indexGen {
		s.storyIndexCache.mu.Lock()
		entry = s.storyIndexCache.entryLocked(key)
		entry.summaries = all
		entry.listIndexGen = indexGen
		entry.listValid = true
		s.storyIndexCache.mu.Unlock()
	}
	return storyIndexPage(all, before, beforeDoc, limit), nil
}

func storyIndexPage(all []StorySummary, before time.Time, beforeDoc string, limit int) []StorySummary {
	out := make([]StorySummary, 0, len(all))
	for _, sum := range all {
		if !before.IsZero() && (sum.UpdatedAt.After(before) || (sum.UpdatedAt.Equal(before) && sum.DocID <= beforeDoc)) {
			continue
		}
		out = append(out, sum)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// storyLibraryMirror reads the library row of the projection (the head and
// its recent opens), the zero value before the Texture custodian published it.
func (s *Store) storyLibraryMirror(ctx context.Context, ownerID, computerID string) (types.StoryLibraryHead, error) {
	cached, err := loadInboxCached[types.StoryIndexEntry](ctx, s, ogKindStoryIndex, ownerID, computerID, types.StoryIndexLibraryKey)
	if err != nil {
		return types.StoryLibraryHead{}, err
	}
	if cached.value.Library == nil {
		return types.StoryLibraryHead{}, nil
	}
	return *cached.value.Library, nil
}
