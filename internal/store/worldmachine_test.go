package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// S1 failure-list tests (written before implementation):
//  1. store.WorldMachine hides ConditionalBatchStore behind a wrapper like
//     store.As(...).Graph(), silently skipping PutBatchConditional and losing
//     atomic conflict detection across separate WorldMachine handles.
//  2. store.WorldMachine bypasses the store's ogStore mutation interceptor
//     (which projects writes onto the computer event tape).
//  3. store.WorldMachine returns a panicking handle on nil Store.
func TestStoreWorldMachineInvokesConditionalBatchAndInterceptor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner, computer := "owner-s1", "computer-s1"

	if s.ogStore == nil {
		t.Fatal("openTestStore returned nil ogStore")
	}

	wm1 := s.WorldMachine(owner, computer)
	wm2 := s.WorldMachine(owner, computer)

	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	horizon := t0.Add(2 * time.Hour)

	// Author a forecast through wm1.
	fc := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "fc-base",
			AuthorEntityID: "desk:management",
			Stroke:         worldmachine.StrokeForecast,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingClaim,
			CreatedAt:      t0,
			Horizon:        horizon,
			JoinedEntities: []string{"ent:ci"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.7,
				Horizon:     horizon,
			},
		},
	}
	if err := wm1.Call(ctx, fc); err != nil {
		t.Fatalf("wm1.Call(fc-base): %v", err)
	}

	// Supersede fc-base via wm1, then prove wm2 hits ErrConflict on second supersession.
	sup1 := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:                "fc-sup-1",
			AuthorEntityID:    "desk:management",
			Stroke:            worldmachine.StrokeForecast,
			Tense:             worldmachine.TenseForecast,
			BackingKind:       worldmachine.BackingClaim,
			CreatedAt:         t0.Add(time.Minute),
			Horizon:           horizon,
			JoinedEntities:    []string{"ent:ci"},
			SupersedesEventID: "fc-base",
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.8,
				Horizon:     horizon,
			},
		},
	}
	if err := wm1.Call(ctx, sup1); err != nil {
		t.Fatalf("wm1.Call(fc-sup-1): %v", err)
	}
	sup2 := sup1
	sup2.Envelope.ID = "fc-sup-2"
	sup2.Envelope.CreatedAt = t0.Add(2 * time.Minute)
	if err := wm2.Call(ctx, sup2); !errors.Is(err, worldmachine.ErrConflict) {
		t.Fatalf("wm2.Call(fc-sup-2) = %v, want worldmachine.ErrConflict", err)
	}

	// Genuine SQLite PutBatchConditional conflict-injection proof:
	// Between PutEntity's LoadObject pre-check and SQLStore.PutBatchConditional's
	// atomic tx checkConditions, inject a racing row for the exact CanonicalID
	// inside SetWriteValidator. Only a genuine PutBatchConditional call evaluates
	// conditions inside the SQLite transaction and returns ErrConflict without
	// overwriting the winner's row.
	var injected atomic.Bool
	s.ogStore.SetWriteValidator(func(wctx context.Context, objs []objectgraph.Object, edges []objectgraph.Edge) error {
		if err := s.vocabWriteGuard(wctx, objs, edges); err != nil {
			return err
		}
		if len(objs) == 1 && objs[0].ObjectKind == worldmachine.KindEntity && injected.CompareAndSwap(false, true) {
			winner := objs[0]
			winner.Body = []byte(`{"id":"desk:conflict-probe","kind":"desk","label":"winner","created_at":"2026-12-16T10:00:00Z"}`)
			winner.ContentHash = objectgraph.ContentHash(winner.ObjectKind, winner.Body, winner.Metadata)
			// Write winner directly via SQLStore.PutObject (validator already sees injected=true).
			if err := s.ogStore.PutObject(objectgraph.WithWriter(context.Background(), objectgraph.WriterKernel), winner); err != nil {
				return err
			}
		}
		return nil
	})
	t.Cleanup(func() { s.ogStore.SetWriteValidator(s.vocabWriteGuard) })

	err := wm2.PutEntity(ctx, worldmachine.Entity{
		ID:        "desk:conflict-probe",
		Kind:      worldmachine.EntityDesk,
		Label:     "loser",
		CreatedAt: t0,
	})
	if !injected.Load() {
		t.Fatal("race injection hook did not fire")
	}
	if !errors.Is(err, worldmachine.ErrConflict) {
		t.Fatalf("racing PutEntity = %v, want worldmachine.ErrConflict from SQLStore.PutBatchConditional", err)
	}
	snap, err := wm1.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after conflict: %v", err)
	}
	if got := snap.Entities["desk:conflict-probe"].Label; got != "winner" {
		t.Fatalf("conflicting write overwrote winner: label = %q, want %q", got, "winner")
	}

	// Prove store.WorldMachine writes also flow through s.ogStore's
	// SetMutationInterceptor (the projection-tape hook) with ConditionalBatch=true.
	var intercepted atomic.Int64
	var interceptedConditional atomic.Int64
	s.ogStore.SetMutationInterceptor(func(ictx context.Context, objs []objectgraph.Object, _ []objectgraph.Edge) error {
		intercepted.Add(int64(len(objs)))
		if objectgraph.ConditionalBatch(ictx) {
			interceptedConditional.Add(1)
		}
		return nil
	})
	t.Cleanup(func() { s.ogStore.SetMutationInterceptor(nil) })

	if err := wm1.PutEntity(ctx, worldmachine.Entity{
		ID:        "desk:tape-probe",
		Kind:      worldmachine.EntityDesk,
		CreatedAt: t0,
	}); err != nil {
		t.Fatalf("intercepted PutEntity: %v", err)
	}
	if intercepted.Load() == 0 || interceptedConditional.Load() == 0 {
		t.Fatalf("ogStore mutation interceptor not invoked via PutBatchConditional (objs=%d cond=%d)", intercepted.Load(), interceptedConditional.Load())
	}

	// Nil *Store must not panic and must return ErrInvalidInput on use.
	var nilStore *Store
	if err := nilStore.WorldMachine(owner, computer).PutEntity(ctx, worldmachine.Entity{ID: "x", CreatedAt: t0}); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("nilStore.WorldMachine().PutEntity = %v, want ErrInvalidInput", err)
	}
}

// Failure list (written before the fix):
//  1. Store.WorldMachine hands s.ogStore (the single write connection) to
//     the world-machine store, so wm.Snapshot blocks behind any writer.
//  2. Concurrent world-machine Snapshot calls reload the scope and ignore a
//     shared cache.
//  3. A projection batch writing choir.wm_* leaves a stale cached snapshot,
//     or drops it and forces a full reload.
//  4. Reopen (restore / base install) keeps a cached snapshot from the old
//     workspace.
func TestStoreWorldMachineSnapshotReadsReadPoolWhileWriteHeld(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
		t.Fatal(err)
	}
	wm := s.WorldMachine("owner-readpool", "computer-readpool")
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := wm.Snapshot(callCtx); err != nil {
		t.Fatalf("WorldMachine Snapshot blocked behind the held write connection: %v", err)
	}
}

func wmBatchObject(t *testing.T, owner, computer, id string, at time.Time) objectgraph.Object {
	t.Helper()
	body, err := json.Marshal(worldmachine.Entity{
		ID: id, Kind: worldmachine.EntityOther, Label: id, CreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	cid, err := objectgraph.BuildCanonicalID(worldmachine.KindEntity, owner, objectgraph.StableSuffixFromKey(computer+"\x00"+id))
	if err != nil {
		t.Fatal(err)
	}
	meta, err := objectgraph.NormalizeMetadata(map[string]any{"wm_id": id})
	if err != nil {
		t.Fatal(err)
	}
	return objectgraph.Object{
		CanonicalID: cid, ObjectKind: worldmachine.KindEntity,
		OwnerID: owner, ComputerID: computer,
		ContentHash: objectgraph.ContentHash(worldmachine.KindEntity, body, meta),
		Body:        body, Metadata: meta, CreatedAt: at, UpdatedAt: at,
	}
}

func TestStoreWorldMachineSnapshotCacheWritesThroughProjectionBatch(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	owner, computer := "owner-wm-batch", "comp-wm-batch"
	now := time.Date(2026, 12, 21, 20, 30, 0, 0, time.UTC)
	wm := h.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Entities["ent-batch"]; ok {
		t.Fatal("fixture: ent-batch already present")
	}
	// A direct graph write the cache never hears of: it stays absent from the
	// snapshot unless the scope is loaded again.
	unseen := wmBatchObject(t, owner, computer, "ent-unseen", now)
	// (h.store.ogStore would route it through the tape, so use a bare handle.)
	if err := objectgraph.NewSQLStore(h.store.db).PutObject(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), unseen); err != nil {
		t.Fatalf("direct PutObject: %v", err)
	}
	obj := wmBatchObject(t, owner, computer, "ent-batch", now)
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body,
	}}); err != nil {
		t.Fatalf("AppendProjectionOps choir.wm_entity: %v", err)
	}
	snapAfter, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapAfter.Entities["ent-batch"]; !ok {
		t.Fatalf("snapshot missed a choir.wm_entity projection batch: %+v", snapAfter.Entities)
	}
	if _, ok := snapAfter.Entities["ent-unseen"]; ok {
		t.Fatal("the projection batch reloaded the scope instead of writing through")
	}
}

func TestStoreWorldMachineSnapshotCacheResetsOnReopen(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	owner, computer := "owner-wm-reopen", "comp-wm-reopen"
	wm := s.WorldMachine(owner, computer)
	if snap, err := wm.Snapshot(ctx); err != nil || len(snap.Entities) != 0 {
		t.Fatalf("initial Snapshot = %+v, %v; want empty", snap, err)
	}
	// Direct object-graph write bypasses the WM commit path and the
	// projection batch hook, so the cache stays populated with the empty
	// snapshot until Reopen.
	now := time.Date(2026, 12, 21, 20, 35, 0, 0, time.UTC)
	obj := wmBatchObject(t, owner, computer, "ent-reopen", now)
	if err := s.ogStore.PutObject(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), obj); err != nil {
		t.Fatalf("direct PutObject: %v", err)
	}
	if snap, err := wm.Snapshot(ctx); err != nil || len(snap.Entities) != 0 {
		t.Fatalf("cache did not serve the pre-write snapshot: %+v, %v", snap, err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Reopen(s.path); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	snap, err := s.WorldMachine(owner, computer).Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after Reopen: %v", err)
	}
	if _, ok := snap.Entities["ent-reopen"]; !ok {
		t.Fatalf("stale snapshot cache survived Reopen: %+v", snap.Entities)
	}
}

func TestWorldMachineSubbeatSharedAcrossHandlesAndProjection(t *testing.T) {
	h := newTapeHarness(t)
	ctx := t.Context()
	owner, computer := "owner-routing", "computer-routing"
	check := func(topic, want string) {
		t.Helper()
		got, err := h.store.WorldMachine(owner, computer).ResolveSubbeat(ctx, []string{topic})
		if err != nil || got != want {
			t.Fatalf("%s routed to %q, %v, want %q", topic, got, err, want)
		}
	}
	desk := func(slug string) objectgraph.Object {
		t.Helper()
		id := worldmachine.NewsroomBeatEntityID(slug)
		o := wmBatchObject(t, owner, computer, id, time.Now().UTC())
		var err error
		o.Body, err = json.Marshal(worldmachine.Entity{ID: id, Kind: worldmachine.EntityDesk, Label: slug, CreatedAt: o.CreatedAt, ParentEntityID: worldmachine.NewsroomFrontEntityID, Metadata: map[string]string{worldmachine.NewsroomTopicsKey: slug}})
		if err != nil {
			t.Fatal(err)
		}
		o.Metadata, err = objectgraph.NormalizeMetadata(map[string]any{"wm_id": id, "entity_kind": "desk"})
		if err != nil {
			t.Fatal(err)
		}
		o.ContentHash = objectgraph.ContentHash(o.ObjectKind, o.Body, o.Metadata)
		return o
	}
	check("space", "")
	// Bypass the observer once. A second handle that reloads would see this desk.
	if err := objectgraph.NewSQLStore(h.store.db).PutObject(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), desk("space")); err != nil {
		t.Fatal(err)
	}
	check("space", "")
	o := desk("science")
	body, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObject, CanonicalID: o.CanonicalID, Body: body}}); err != nil {
		t.Fatal(err)
	}
	check("science", "science")
	check("space", "") // no reload from the bypassed write
	h.store.ResetWorldMachineSnapshotCacheForTests()
	check("space", "space")
}
