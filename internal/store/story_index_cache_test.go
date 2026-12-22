package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func storyIndexMgmtCtx() context.Context {
	return objectgraph.WithReader(context.Background(), objectgraph.WriterManagement)
}

func requireStoryIndexCache(t *testing.T, s *Store, ctx context.Context, want ...StorySummary) {
	t.Helper()
	if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
		t.Fatalf("publish story index: %v", err)
	}
	got, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
	if err != nil {
		t.Fatalf("list story index: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("story index = %+v; want %d rows", got, len(want))
	}
	for i := range want {
		if got[i].DocID != want[i].DocID {
			t.Fatalf("story index[%d] = %+v; want doc %s", i, got[i], want[i].DocID)
		}
	}
}

// F1: repeated PublishStoryIndex and ListStoryIndex with no mutations execute
// no additional SQLite reads once the cache is warm.
func TestStoryIndexCacheRepeatedReadsDoNoSQLiteWork(t *testing.T) {
	s := openTestStore(t)
	ctx := storyIndexMgmtCtx()
	docID, _ := storyResearchFixture(t, s, "cache-f1")
	if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
		t.Fatalf("first publish: %v", err)
	}
	first, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
	if err != nil || len(first) != 1 || first[0].DocID != docID {
		t.Fatalf("first list = %+v, %v; want doc %s", first, err, docID)
	}
	runsBefore := s.storyIndexCache.reconcileRuns.Load()
	loadsBefore := s.storyIndexCache.listLoads.Load()
	kindsBefore := s.storyKinds.reads.Load()
	headsBefore := s.searchIdx.headReads.Load()
	for i := 0; i < 5; i++ {
		if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
			t.Fatalf("repeat publish %d: %v", i, err)
		}
		again, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || !reflect.DeepEqual(again, first) {
			t.Fatalf("repeat list %d = %+v, %v; want %+v", i, again, err, first)
		}
	}
	if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 0 {
		t.Fatalf("repeated publish ran %d reconciles; want 0", delta)
	}
	if delta := s.storyIndexCache.listLoads.Load() - loadsBefore; delta != 0 {
		t.Fatalf("repeated list read the index %d times; want 0", delta)
	}
	if delta := s.storyKinds.reads.Load() - kindsBefore; delta != 0 {
		t.Fatalf("repeated list read %d story trajectories; want 0", delta)
	}
	if delta := s.searchIdx.headReads.Load() - headsBefore; delta != 0 {
		t.Fatalf("repeated list read %d story heads; want 0", delta)
	}

	// The cached summaries filter by cursor and limit without another read.
	page, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 1)
	if err != nil || len(page) != 1 || page[0].DocID != docID {
		t.Fatalf("cached limited page = %+v, %v", page, err)
	}
	if delta := s.storyIndexCache.listLoads.Load() - loadsBefore; delta != 0 {
		t.Fatalf("cached limited page read the index %d times; want 0", delta)
	}
}

// F2: concurrent PublishStoryIndex callers coalesce into one reconcile, and a
// cancelled waiter returns context.Canceled promptly while the leader runs.
func TestPublishStoryIndexCoalescesConcurrentCallers(t *testing.T) {
	s := openTestStore(t)
	storyResearchFixture(t, s, "cache-f2")
	ctx := context.Background()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	storyIndexReconcileHook = func() {
		once.Do(func() { close(entered) })
		<-release
	}
	t.Cleanup(func() { storyIndexReconcileHook = nil })

	runsBefore := s.storyIndexCache.reconcileRuns.Load()
	leader := make(chan error, 1)
	go func() { leader <- s.PublishStoryIndex(ctx, storyOwner, storyComputer) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("publish leader never entered reconcile")
	}

	const waiters = 4
	waiterErrs := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		go func() { waiterErrs <- s.PublishStoryIndex(ctx, storyOwner, storyComputer) }()
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancelled := make(chan error, 1)
	go func() { cancelled <- s.PublishStoryIndex(cancelCtx, storyOwner, storyComputer) }()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled waiter err = %v; want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("cancelled waiter returned after %s; want promptly", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled waiter did not return while reconcile was held")
	}

	releaseAll()
	select {
	case err := <-leader:
		if err != nil {
			t.Fatalf("publish leader: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish leader did not finish")
	}
	for i := 0; i < waiters; i++ {
		select {
		case err := <-waiterErrs:
			if err != nil {
				t.Fatalf("publish waiter: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("publish waiter %d did not finish", i)
		}
	}
	if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
		t.Fatalf("concurrent publishes ran %d reconciles; want 1", delta)
	}
}

// F3: an expired context still fails both calls immediately, even when the
// cache is warm.
func TestStoryIndexCacheStillFailsExpiredContext(t *testing.T) {
	s := openTestStore(t)
	ctx := storyIndexMgmtCtx()
	storyResearchFixture(t, s, "cache-f3")
	if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
		t.Fatalf("warm publish: %v", err)
	}
	if _, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0); err != nil {
		t.Fatalf("warm list: %v", err)
	}
	runsBefore := s.storyIndexCache.reconcileRuns.Load()
	loadsBefore := s.storyIndexCache.listLoads.Load()

	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	if err := s.PublishStoryIndex(expired, storyOwner, storyComputer); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired publish = %v; want context.DeadlineExceeded", err)
	}
	if _, err := s.ListStoryIndex(expired, storyOwner, storyComputer, time.Time{}, "", 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired list = %v; want context.DeadlineExceeded", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.PublishStoryIndex(cancelled, storyOwner, storyComputer); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled publish = %v; want context.Canceled", err)
	}
	if _, err := s.ListStoryIndex(cancelled, storyOwner, storyComputer, time.Time{}, "", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled list = %v; want context.Canceled", err)
	}
	if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 0 {
		t.Fatalf("expired publishes ran %d reconciles; want 0", delta)
	}
	if delta := s.storyIndexCache.listLoads.Load() - loadsBefore; delta != 0 {
		t.Fatalf("expired lists loaded the index %d times; want 0", delta)
	}
}

// F4: every committed write that changes a story source or index row
// invalidates the cache immediately.
func TestStoryIndexCacheInvalidatesOnWrites(t *testing.T) {
	t.Run("story open", func(t *testing.T) {
		s := openTestStore(t)
		ctx := storyIndexMgmtCtx()
		firstDoc, _ := storyResearchFixture(t, s, "cache-open-1")
		requireStoryIndexCache(t, s, ctx, StorySummary{DocID: firstDoc})
		runsBefore := s.storyIndexCache.reconcileRuns.Load()
		loadsBefore := s.storyIndexCache.listLoads.Load()
		sourceBefore, indexBefore := s.ogStore.StoryIndexGenerations()

		secondDoc, _ := storyResearchFixture(t, s, "cache-open-2")
		sourceAfter, indexAfter := s.ogStore.StoryIndexGenerations()
		if sourceAfter <= sourceBefore || indexAfter <= indexBefore {
			t.Fatalf("story open generations source %d->%d index %d->%d; want both to advance", sourceBefore, sourceAfter, indexBefore, indexAfter)
		}
		// The list cache was keyed to the old index generation and reloads.
		rows, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || len(rows) != 2 {
			t.Fatalf("list after open = %+v, %v; want 2 stories", rows, err)
		}
		if delta := s.storyIndexCache.listLoads.Load() - loadsBefore; delta != 1 {
			t.Fatalf("list after open loaded %d times; want 1", delta)
		}
		// The published cache was keyed to the old source generation and reconciles.
		if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
			t.Fatalf("publish after open: %v", err)
		}
		if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
			t.Fatalf("publish after open reconciled %d times; want 1", delta)
		}
		requireStoryIndexCache(t, s, ctx, StorySummary{DocID: secondDoc}, StorySummary{DocID: firstDoc})
	})

	t.Run("revision write", func(t *testing.T) {
		s := openTestStore(t)
		ctx := storyIndexMgmtCtx()
		_, start, caller, _ := setupLifecycleTextureTargetFixtureWithStore(t, s)
		if err := s.PublishStoryIndex(ctx, start.OwnerID, start.ComputerID); err != nil {
			t.Fatalf("warm publish: %v", err)
		}
		if _, err := s.ListStoryIndex(ctx, start.OwnerID, start.ComputerID, time.Time{}, "", 0); err != nil {
			t.Fatalf("warm list: %v", err)
		}
		if err := s.PublishStoryIndex(ctx, start.OwnerID, start.ComputerID); err != nil {
			t.Fatalf("cached publish: %v", err)
		}
		runsBefore := s.storyIndexCache.reconcileRuns.Load()
		sourceBefore, _ := s.ogStore.StoryIndexGenerations()

		req := textureTurnBaseRequest(t, s, start, caller, types.TextureTurnRevision)
		rev := start.InitialRevision
		rev.RevisionID = "cache-revision-1"
		rev.AuthorKind = types.AuthorAppAgent
		rev.AuthorLabel = "appagent"
		rev.ParentRevisionID = start.InitialRevision.RevisionID
		rev.CreatedAt = time.Time{}
		structured := userAuthoredTextStructuredTextureDoc(rev.DocID, rev.RevisionID, "semantic change: cache invalidation")
		bodyDocJSON, _ := json.Marshal(structured)
		rev.BodyDoc = bodyDocJSON
		rev.Content = "semantic change: cache invalidation"
		req.Revision = rev
		setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
		if _, err := s.ApplyTextureTurn(ctx, req); err != nil {
			t.Fatalf("apply revision turn: %v", err)
		}
		if sourceAfter, _ := s.ogStore.StoryIndexGenerations(); sourceAfter <= sourceBefore {
			t.Fatalf("revision write source generation %d -> %d; want advance", sourceBefore, sourceAfter)
		}
		if err := s.PublishStoryIndex(ctx, start.OwnerID, start.ComputerID); err != nil {
			t.Fatalf("publish after revision: %v", err)
		}
		if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
			t.Fatalf("publish after revision reconciled %d times; want 1", delta)
		}
		if err := s.PublishStoryIndex(ctx, start.OwnerID, start.ComputerID); err != nil {
			t.Fatalf("publish after reconcile: %v", err)
		}
		if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
			t.Fatalf("publish after revision cached again ran %d reconciles total; want 1", delta)
		}
	})

	t.Run("archive", func(t *testing.T) {
		s := openTestStore(t)
		ctx := storyIndexMgmtCtx()
		docID, _ := storyResearchFixture(t, s, "cache-archive")
		requireStoryIndexCache(t, s, ctx, StorySummary{DocID: docID})
		doc, err := s.GetLifecycleDocument(ctx, storyOwner, storyComputer, docID)
		if err != nil {
			t.Fatalf("story document: %v", err)
		}
		snap, err := s.GetLifecycleSnapshot(ctx, storyOwner, storyComputer, doc.TrajectoryID)
		if err != nil {
			t.Fatalf("story snapshot: %v", err)
		}
		cancel := types.CancelLifecycleRequest{
			OwnerID: storyOwner, ComputerID: storyComputer, CommandID: "cancel-cache-archive",
			TrajectoryID: doc.TrajectoryID, ExpectedLifecycleVersion: snap.Trajectory.LifecycleVersion,
			ExpectedHeadRevisionID: doc.CurrentRevisionID, Reason: "cancel for archive cache test",
		}
		cancel.CommandDigest, _ = ComputeCancelLifecycleDigest(cancel)
		if _, err := s.CancelLifecycleTrajectory(ctx, cancel); err != nil {
			t.Fatalf("cancel story trajectory: %v", err)
		}
		runsBefore := s.storyIndexCache.reconcileRuns.Load()
		sourceBefore, _ := s.ogStore.StoryIndexGenerations()
		archived, err := s.ArchiveTextureDocumentAuthority(ctx, docID, storyOwner, storyComputer)
		if err != nil {
			t.Fatalf("archive story document: %v", err)
		}
		if archived.ArchivedAt == nil {
			t.Fatal("archived story has no ArchivedAt")
		}
		if sourceAfter, _ := s.ogStore.StoryIndexGenerations(); sourceAfter <= sourceBefore {
			t.Fatalf("archive source generation %d -> %d; want advance", sourceBefore, sourceAfter)
		}
		if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
			t.Fatalf("publish after archive: %v", err)
		}
		if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
			t.Fatalf("publish after archive reconciled %d times; want 1", delta)
		}
		rows, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || len(rows) != 0 {
			t.Fatalf("list after archive = %+v, %v; want no stories", rows, err)
		}
	})

	t.Run("direct document insert", func(t *testing.T) {
		s := openTestStore(t)
		ctx := storyIndexMgmtCtx()
		docID, _ := storyResearchFixture(t, s, "cache-direct-doc")
		requireStoryIndexCache(t, s, ctx, StorySummary{DocID: docID})
		runsBefore := s.storyIndexCache.reconcileRuns.Load()
		sourceBefore, indexBefore := s.ogStore.StoryIndexGenerations()
		now := time.Now().UTC()
		body := []byte(`{"doc_id":"doc-cache-direct","owner_id":"` + storyOwner + `","computer_id":"` + storyComputer + `"}`)
		meta := []byte(`{"doc_id":"doc-cache-direct"}`)
		obj := objectgraph.Object{
			CanonicalID: "cache-direct-doc-object", ObjectKind: objectgraph.ObjectKind("choir.texture_document"),
			OwnerID: storyOwner, ComputerID: storyComputer, VersionID: "v1",
			ContentHash: objectgraph.ContentHash("choir.texture_document", body, meta),
			Body:        body, Metadata: meta, CreatedAt: now, UpdatedAt: now,
		}
		if err := s.ogStore.PutBatch(textureCustodianCtx(ctx), objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
			t.Fatalf("direct document insert: %v", err)
		}
		sourceAfter, indexAfter := s.ogStore.StoryIndexGenerations()
		if sourceAfter <= sourceBefore {
			t.Fatalf("direct document insert source generation %d -> %d; want advance", sourceBefore, sourceAfter)
		}
		if indexAfter != indexBefore {
			t.Fatalf("direct document insert changed index generation %d -> %d; want unchanged", indexBefore, indexAfter)
		}
		if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
			t.Fatalf("publish after direct document insert: %v", err)
		}
		if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
			t.Fatalf("publish after direct document insert reconciled %d times; want 1", delta)
		}
	})

	t.Run("direct story_index tombstone", func(t *testing.T) {
		s := openTestStore(t)
		ctx := storyIndexMgmtCtx()
		docID, _ := storyResearchFixture(t, s, "cache-tombstone")
		requireStoryIndexCache(t, s, ctx, StorySummary{DocID: docID})
		runsBefore := s.storyIndexCache.reconcileRuns.Load()
		loadsBefore := s.storyIndexCache.listLoads.Load()
		sourceBefore, indexBefore := s.ogStore.StoryIndexGenerations()
		objs, err := s.ogListAllObjectsByKind(textureCustodianCtx(ctx), ogKindStoryIndex)
		if err != nil {
			t.Fatalf("list story index objects: %v", err)
		}
		var target *objectgraph.Object
		for i := range objs {
			if objs[i].Tombstone {
				continue
			}
			var entry types.StoryIndexEntry
			if json.Unmarshal(objs[i].Body, &entry) == nil && entry.DocID == docID && entry.Library == nil {
				obj := objs[i]
				target = &obj
				break
			}
		}
		if target == nil {
			t.Fatalf("no story index row for %s among %d rows", docID, len(objs))
		}
		target.Tombstone = true
		if err := s.ogStore.PutBatch(textureCustodianCtx(ctx), objectgraph.Batch{Objects: []objectgraph.Object{*target}}); err != nil {
			t.Fatalf("tombstone story index row: %v", err)
		}
		sourceAfter, indexAfter := s.ogStore.StoryIndexGenerations()
		if indexAfter <= indexBefore {
			t.Fatalf("story_index tombstone index generation %d -> %d; want advance", indexBefore, indexAfter)
		}
		if sourceAfter != sourceBefore {
			t.Fatalf("story_index tombstone source generation %d -> %d; want unchanged", sourceBefore, sourceAfter)
		}
		rows, err := s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || len(rows) != 0 {
			t.Fatalf("list after tombstone = %+v, %v; want 0 stories", rows, err)
		}
		if delta := s.storyIndexCache.listLoads.Load() - loadsBefore; delta != 1 {
			t.Fatalf("list after tombstone loaded %d times; want 1", delta)
		}
		if err := s.PublishStoryIndex(ctx, storyOwner, storyComputer); err != nil {
			t.Fatalf("publish after tombstone: %v", err)
		}
		if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 1 {
			t.Fatalf("publish after tombstone reconciled %d times; want 1", delta)
		}
		rows, err = s.ListStoryIndex(ctx, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || len(rows) != 1 || rows[0].DocID != docID {
			t.Fatalf("list after rewrite = %+v, %v; want the story back", rows, err)
		}
	})
}

// F5: the reader gate is enforced on a ListStoryIndex cache hit, so an
// unauthorized reader cannot read cached rows.
func TestListStoryIndexCacheHitEnforcesReaderGate(t *testing.T) {
	s := openTestStore(t)
	mgmt := storyIndexMgmtCtx()
	docID, _ := storyResearchFixture(t, s, "cache-gate")
	if err := s.PublishStoryIndex(mgmt, storyOwner, storyComputer); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if rows, err := s.ListStoryIndex(mgmt, storyOwner, storyComputer, time.Time{}, "", 0); err != nil || len(rows) != 1 || rows[0].DocID != docID {
		t.Fatalf("warm list = %+v, %v", rows, err)
	}
	loadsBefore := s.storyIndexCache.listLoads.Load()
	restore := objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)
	defer restore()

	wrong := objectgraph.WithReader(context.Background(), objectgraph.WriterResearch)
	if _, err := s.ListStoryIndex(wrong, storyOwner, storyComputer, time.Time{}, "", 0); !errors.Is(err, objectgraph.ErrWrongReader) {
		t.Fatalf("research list of cached story index = %v; want ErrWrongReader", err)
	}
	if _, err := s.ListStoryIndex(context.Background(), storyOwner, storyComputer, time.Time{}, "", 0); !errors.Is(err, objectgraph.ErrUndeclaredReader) {
		t.Fatalf("undeclared list of cached story index = %v; want ErrUndeclaredReader", err)
	}
	if delta := s.storyIndexCache.listLoads.Load() - loadsBefore; delta != 0 {
		t.Fatalf("refused readers loaded the index %d times; want 0", delta)
	}
	if rows, err := s.ListStoryIndex(mgmt, storyOwner, storyComputer, time.Time{}, "", 0); err != nil || len(rows) != 1 || rows[0].DocID != docID {
		t.Fatalf("management list after refusals = %+v, %v", rows, err)
	}
}

// doneSignalCtx reports when a caller starts waiting on it, so a test knows a
// second caller has joined an in-flight publish.
type doneSignalCtx struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *doneSignalCtx) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

// holdFirstReconcile holds the first reconcile open and then runs then; later
// reconciles pass straight through. The returned channels report the leader's
// entry and release it.
func holdFirstReconcile(t *testing.T, then func()) (entered chan struct{}, release func()) {
	t.Helper()
	entered = make(chan struct{})
	held := make(chan struct{})
	var first atomic.Bool
	var releaseOnce sync.Once
	release = func() { releaseOnce.Do(func() { close(held) }) }
	storyIndexReconcileHook = func() {
		if !first.CompareAndSwap(false, true) {
			return
		}
		close(entered)
		<-held
		then()
	}
	t.Cleanup(func() {
		release()
		storyIndexReconcileHook = nil
	})
	return entered, release
}

// joinPublish starts a PublishStoryIndex caller and returns once it waits on
// the flight already held open.
func joinPublish(s *Store) chan error {
	ctx := &doneSignalCtx{Context: context.Background(), waiting: make(chan struct{})}
	out := make(chan error, 1)
	go func() { out <- s.PublishStoryIndex(ctx, storyOwner, storyComputer) }()
	<-ctx.waiting
	return out
}

func receivePublish(t *testing.T, who string, ch chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s never returned", who)
		return nil
	}
}

// F6: a panicking reconcile releases its flight; waiters do not wedge and the
// next publish runs.
func TestPublishStoryIndexPanicReleasesFlight(t *testing.T) {
	s := openTestStore(t)
	storyResearchFixture(t, s, "cache-panic")
	entered, release := holdFirstReconcile(t, func() { panic("boom") })
	leader := make(chan any, 1)
	go func() {
		defer func() { leader <- recover() }()
		_ = s.PublishStoryIndex(context.Background(), storyOwner, storyComputer)
	}()
	<-entered
	waiter := joinPublish(s)
	release()
	if r := <-leader; r == nil {
		t.Fatal("leader did not panic")
	}
	if err := receivePublish(t, "waiter", waiter); err == nil {
		t.Fatal("waiter on a panicked reconcile reported success")
	}
	after := make(chan error, 1)
	go func() { after <- s.PublishStoryIndex(context.Background(), storyOwner, storyComputer) }()
	if err := receivePublish(t, "publish after panic", after); err != nil {
		t.Fatalf("publish after panic: %v", err)
	}
}

// F7: a write landing during a flight makes a joined waiter reconcile again
// instead of taking the flight's result.
func TestPublishStoryIndexWaiterRechecksGenerations(t *testing.T) {
	s := openTestStore(t)
	storyResearchFixture(t, s, "cache-recheck")
	entered, release := holdFirstReconcile(t, func() { s.ogStore.NoteStoryKind("choir.texture_revision") })
	runsBefore := s.storyIndexCache.reconcileRuns.Load()
	leader := make(chan error, 1)
	go func() { leader <- s.PublishStoryIndex(context.Background(), storyOwner, storyComputer) }()
	<-entered
	waiter := joinPublish(s)
	release()
	if err := receivePublish(t, "leader", leader); err != nil {
		t.Fatalf("leader: %v", err)
	}
	if err := receivePublish(t, "waiter", waiter); err != nil {
		t.Fatalf("waiter: %v", err)
	}
	if delta := s.storyIndexCache.reconcileRuns.Load() - runsBefore; delta != 2 {
		t.Fatalf("reconciles = %d, want 2: the waiter must re-check after the write", delta)
	}
}

// F8: a committed projection batch, which bypasses PutObject and PutBatch,
// advances the story generations.
func TestStoryIndexProjectionBatchBumpsGenerations(t *testing.T) {
	s := openTestStore(t)
	object := func(kind string) computerevent.ProjectionOp {
		return computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, Body: json.RawMessage(`{"object_kind":"` + kind + `"}`)}
	}
	for _, tc := range []struct {
		name          string
		op            computerevent.ProjectionOp
		source, index uint64
	}{
		{"texture revision", object("choir.texture_revision"), 1, 0},
		{"story index row", object("choir.story_index"), 0, 1},
		{"unrelated object", object("choir.event"), 0, 0},
		{"retire", computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObjectRetire}, 1, 1},
	} {
		sourceBefore, indexBefore := s.ogStore.StoryIndexGenerations()
		s.observeStoryBatchAfterCommit(&computerevent.ProjectionBatch{Ops: []computerevent.ProjectionOp{tc.op}})
		sourceAfter, indexAfter := s.ogStore.StoryIndexGenerations()
		if sourceAfter-sourceBefore != tc.source || indexAfter-indexBefore != tc.index {
			t.Errorf("%s: generations moved by (%d,%d), want (%d,%d)", tc.name, sourceAfter-sourceBefore, indexAfter-indexBefore, tc.source, tc.index)
		}
	}
}
