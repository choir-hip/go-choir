package historyread

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
)

type blockingHostLookup struct {
	mu      sync.Mutex
	inner   HostLookup
	entered chan struct{}
	release chan struct{}
	calls   int
}

func (b *blockingHostLookup) Lookup(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error) {
	b.mu.Lock()
	b.calls++
	first := b.calls == 1
	b.mu.Unlock()
	if first && b.entered != nil {
		close(b.entered)
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return nil, errors.New("timed out waiting for release")
		}
	}
	return b.inner.Lookup(ctx, computerID, token)
}

func (b *blockingHostLookup) callCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func TestRunHistoryReaderCloseQuiescesInFlightAndRejectsSubsequentReads(t *testing.T) {
	ctx := context.Background()
	fx := buildRunFixture(t)

	blocker := &blockingHostLookup{
		inner:   fx.archive,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	reader, err := NewRunHistoryReader(fx.catalog, blocker, fx.cipher, fx.keys)
	if err != nil {
		t.Fatal(err)
	}
	auth := historycatalog.Authz{
		ComputerID: fx.computerID,
		OwnerID:    fx.ownerID,
		Capability: historycatalog.CapabilityRead,
	}

	readErrCh := make(chan error, 1)
	go func() {
		_, err := reader.ReadRunEvents(ctx, auth, fx.runID, 0, 10, fx.headSeq, fx.headDigest)
		readErrCh <- err
	}()

	select {
	case <-blocker.entered:
	case err := <-readErrCh:
		t.Fatalf("read returned before hitting lookup hook: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight read to enter lookup")
	}

	closeReason := errors.New("paused for rematerialize")
	closeDone := make(chan struct{})
	go func() {
		reader.Close(closeReason)
		close(closeDone)
	}()

	select {
	case <-closeDone:
		close(blocker.release)
		t.Fatal("Close returned while an in-flight read still held the reader")
	case <-time.After(60 * time.Millisecond):
	}

	close(blocker.release)
	select {
	case err := <-readErrCh:
		if err != nil {
			t.Fatalf("in-flight read failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight read did not finish")
	}
	select {
	case <-closeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish after in-flight read completed")
	}

	callsBefore := blocker.callCount()
	if _, err := reader.ReadRunEvents(ctx, auth, fx.runID, 0, 10, fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadRunEvents after Close = %v, want %v", err, closeReason)
	}
	if _, err := reader.ReadRunEventsOfKind(ctx, auth, fx.runID, "run.started", fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadRunEventsOfKind after Close = %v, want %v", err, closeReason)
	}
	if _, err := reader.ReadTrajectoryEvents(ctx, auth, "traj-1", 10, fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadTrajectoryEvents after Close = %v, want %v", err, closeReason)
	}
	if _, err := reader.ReadOwnerEventsAfter(ctx, auth, fx.ownerID, 0, 10, fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadOwnerEventsAfter after Close = %v, want %v", err, closeReason)
	}
	if _, err := reader.ReadOwnerEventsNewest(ctx, auth, fx.ownerID, 10, fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadOwnerEventsNewest after Close = %v, want %v", err, closeReason)
	}
	if _, err := reader.ReadRunMemoryEntries(ctx, auth, fx.ownerID, fx.runID, fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadRunMemoryEntries after Close = %v, want %v", err, closeReason)
	}
	if _, err := reader.ReadRunMemoryEntriesForAgent(ctx, auth, fx.ownerID, "agent-1", nil, fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadRunMemoryEntriesForAgent after Close = %v, want %v", err, closeReason)
	}
	if _, _, err := reader.ReadLatestActorRunMemoryEntries(ctx, auth, fx.ownerID, fx.computerID, "agent-1", "", fx.headSeq, fx.headDigest); !errors.Is(err, closeReason) {
		t.Fatalf("ReadLatestActorRunMemoryEntries after Close = %v, want %v", err, closeReason)
	}
	if blocker.callCount() != callsBefore {
		t.Fatalf("closed reader invoked host lookup %d times", blocker.callCount()-callsBefore)
	}
}
