package objectgraph

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

var (
	ErrStreamWAL     = errors.New("objectgraph: scope scan WAL pressure")
	ErrStreamStalled = errors.New("objectgraph: scope scan stalled")
)

type streamGuard struct {
	slot        chan struct{}
	newCheck    func() func() error
	poll, stall time.Duration
}

// SetStreamGuard installs the file owner's per-transaction WAL monitor before
// sharing this reader. Only guarded, incrementally decoded scans get their own
// slot. Materializing snapshots remain serialized behind snapshotSem.
func (s *SQLStore) SetStreamGuard(newCheck func() func() error) {
	s.stream = &streamGuard{slot: make(chan struct{}, 1), newCheck: newCheck, poll: time.Second, stall: time.Minute}
}

func (b *ScopedBackend) GuardedStream() bool {
	s, ok := b.readStore.(*SQLStore)
	return ok && s != nil && s.stream != nil
}

// Observe independently of Next, which may itself be stuck. Join before
// releasing the slot so a late poll cannot affect the next transaction.
func (g *streamGuard) watch(ctx context.Context, cancel context.CancelCauseFunc, progress *atomic.Uint64, check func() error) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	last := time.Now()
	go func() {
		defer close(done)
		ticker := time.NewTicker(g.poll)
		defer ticker.Stop()
		var seen uint64
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				if err := check(); err != nil {
					cancel(err)
					return
				}
				if n := progress.Load(); n != seen {
					seen, last = n, time.Now()
				} else if time.Since(last) >= g.stall {
					cancel(ErrStreamStalled)
					return
				}
			}
		}
	}()
	return func() { close(stop); <-done }
}
