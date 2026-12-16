package store

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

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
