package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (written before the fix) for score-batch conflict recovery:
//  1. A failed reload after a conflict is followed by one reload per item, so
//     scores the caller was told failed are persisted.
//  2. The failed reload's error is lost, or the returned events are truncated.
//  3. A successful recovery reloads once per item instead of once.
//  4. Recovery through the overlay persists fewer or other scores than before.

var errInjectedReload = errors.New("injected snapshot reload failure")

// conflictStore conflicts the next conditional write and, when failReload is
// set, fails the one scope read that follows it.
type conflictStore struct {
	*countingSnapshotStore
	armed      atomic.Bool
	failReload bool
	failRead   atomic.Bool
}

func (s *conflictStore) PutBatchConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	if s.armed.Swap(false) {
		s.failRead.Store(s.failReload)
		return objectgraph.ErrConflict
	}
	return s.countingSnapshotStore.PutBatchConditional(ctx, conditions, batch)
}

func (s *conflictStore) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []objectgraph.ObjectKind, keep func(kind objectgraph.ObjectKind, metadata json.RawMessage) bool) ([]objectgraph.Object, error) {
	if s.failRead.Swap(false) {
		s.loads.Add(1)
		return nil, errInjectedReload
	}
	return s.countingSnapshotStore.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, keep)
}

func (s *conflictStore) ReadObjectSnapshotProjected(ctx context.Context, ownerID, computerID string, kinds []objectgraph.ObjectKind) ([]objectgraph.ProjectedScopeObject, error) {
	if s.failRead.Swap(false) {
		s.loads.Add(1)
		return nil, errInjectedReload
	}
	return s.countingSnapshotStore.ReadObjectSnapshotProjected(ctx, ownerID, computerID, kinds)
}

func scoreRecovery(t *testing.T, cached, failReload bool) (events []Event, err error, loads, persisted int) {
	t.Helper()
	ctx := context.Background()
	_, counted, cache := newCacheTestStore(t)
	if !cached {
		cache = nil
	}
	og := &conflictStore{countingSnapshotStore: counted, failReload: failReload}
	scope := Scope{OwnerID: "owner-cache", ComputerID: "comp-cache"}
	wm := NewStoreReadWrite(og, og, scope, cache)
	if _, err := IngestCapturesBatch(ctx, wm, waveP3Inputs(3, 0)); err != nil {
		t.Fatal(err)
	}
	if cached { // warm, so the batch's own read is a cache hit
		if _, err := wm.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
	}
	score := 0.5
	var inputs []TextureCaptureScoreInput
	for i := range 3 {
		inputs = append(inputs, TextureCaptureScoreInput{ScorerDeskID: "desk:texture:a",
			CaptureID: fmt.Sprintf("new%08d", i), RawVerified: true, Score: &score, ScoredAt: waveP3Base})
	}
	before := counted.loads.Load()
	og.armed.Store(true)
	events, err = RecordTextureCaptureScoresBatch(ctx, wm, inputs)
	loads = int(counted.loads.Load() - before)
	if og.armed.Load() {
		t.Fatal("conflict was not injected")
	}
	fresh, ferr := NewStore(counted.SQLStore, scope).Snapshot(ctx)
	if ferr != nil {
		t.Fatal(ferr)
	}
	for i := range 3 {
		if _, ok := fresh.Events[TextureCaptureScoreEventID("desk:texture:a", fmt.Sprintf("new%08d", i), "default")]; ok {
			persisted++
		}
	}
	return events, err, loads, persisted
}

func TestWaveP3ScoreBatchFailedReloadAbortsRecovery(t *testing.T) {
	for name, c := range map[string]struct {
		cached bool
		loads  int
	}{"cached": {true, 1}, "uncached": {false, 2}} {
		t.Run(name, func(t *testing.T) {
			events, err, loads, persisted := scoreRecovery(t, c.cached, true)
			if !errors.Is(err, errInjectedReload) {
				t.Fatalf("err = %v, want the reload error", err)
			}
			if persisted != 0 || loads != c.loads || len(events) != 3 {
				t.Fatalf("persisted=%d loads=%d events=%d, want 0/%d/3", persisted, loads, len(events), c.loads)
			}
		})
	}
}

func TestWaveP3ScoreBatchConflictRecoversWithOneReload(t *testing.T) {
	for name, c := range map[string]struct {
		cached bool
		loads  int
	}{"cached": {true, 1}, "uncached": {false, 2}} {
		t.Run(name, func(t *testing.T) {
			events, err, loads, persisted := scoreRecovery(t, c.cached, false)
			if err != nil {
				t.Fatal(err)
			}
			if persisted != 3 || loads != c.loads || len(events) != 3 {
				t.Fatalf("persisted=%d loads=%d events=%d, want 3/%d/3", persisted, loads, len(events), c.loads)
			}
		})
	}
}
