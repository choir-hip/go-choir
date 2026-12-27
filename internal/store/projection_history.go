package store

import (
	"context"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

// ProjectionHistoryRecord is the production guest projection apply
// observation for a canonical event that has already committed: the canonical
// event bytes and signed event-head receipt, the resolved projection batch
// (nil for a non-batch event), and its tape position. The store never records
// history itself; the guest history worker verifies the signed receipts and
// the host tape before writing the guest catalog.
type ProjectionHistoryRecord struct {
	ComputerID           string
	Sequence             uint64
	EventID              string
	EventDigest          string
	EventKind            string
	PreviousHead         string
	PrivacyClass         string
	PayloadCommitment    string
	EventJSON            []byte
	EventHeadReceiptJSON []byte
	Batch                *computerevent.ProjectionBatch
}

// ProjectionHistoryNotifier is the post-commit wake seam. The store calls it
// synchronously after the canonical transaction commits, so an implementation
// must only coalesce a wake signal: never perform network I/O, wait on a
// lookup, or otherwise block the canonical write path.
type ProjectionHistoryNotifier interface {
	NotifyProjectionHistory(record ProjectionHistoryRecord)
}

// ProjectionHistoryRecorder is the explicit verified-history producer
// interface (the guest catch-up worker, replay backfill and direct tests use
// it). Canonical writes never call it synchronously; they only notify a
// ProjectionHistoryNotifier.
type ProjectionHistoryRecorder interface {
	RecordProjectionHistory(ctx context.Context, record ProjectionHistoryRecord) error
}

// SetProjectionHistoryNotifier installs (or clears) the non-blocking
// post-commit history wake. The catch-up worker is its implementation.
func (s *Store) SetProjectionHistoryNotifier(notifier ProjectionHistoryNotifier) {
	if s == nil {
		return
	}
	s.projectionHistoryMu.Lock()
	s.projectionHistory = notifier
	s.projectionHistoryMu.Unlock()
}

// SetProjectionHistoryRecorder installs a verified-history recorder through a
// non-blocking adapter for older callers. Canonical writes coalesce wakes onto
// one goroutine and never wait for network I/O; production uses
// SetProjectionHistoryNotifier with the lifecycle-managed catch-up worker.
func (s *Store) SetProjectionHistoryRecorder(recorder ProjectionHistoryRecorder) {
	if recorder == nil {
		s.SetProjectionHistoryNotifier(nil)
		return
	}
	if notifier, ok := recorder.(ProjectionHistoryNotifier); ok {
		s.SetProjectionHistoryNotifier(notifier)
		return
	}
	s.SetProjectionHistoryNotifier(newAsyncHistoryRecorder(recorder))
}

type asyncHistoryRecorder struct {
	recorder ProjectionHistoryRecorder
	once     sync.Once
	mu       sync.Mutex
	pending  *ProjectionHistoryRecord
	wake     chan struct{}
}

func newAsyncHistoryRecorder(recorder ProjectionHistoryRecorder) *asyncHistoryRecorder {
	return &asyncHistoryRecorder{recorder: recorder, wake: make(chan struct{}, 1)}
}

// NotifyProjectionHistory copies the observation and wakes one coalescing
// goroutine; it never blocks the canonical writer.
func (a *asyncHistoryRecorder) NotifyProjectionHistory(record ProjectionHistoryRecord) {
	if a == nil || a.recorder == nil {
		return
	}
	cp := record
	a.mu.Lock()
	a.pending = &cp
	a.mu.Unlock()
	a.once.Do(func() { go a.run() })
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *asyncHistoryRecorder) run() {
	for range a.wake {
		for {
			a.mu.Lock()
			record := a.pending
			a.pending = nil
			a.mu.Unlock()
			if record == nil {
				break
			}
			_ = a.recorder.RecordProjectionHistory(context.Background(), *record)
		}
	}
}

func (s *Store) projectionHistoryNotifier() ProjectionHistoryNotifier {
	if s == nil {
		return nil
	}
	s.projectionHistoryMu.RLock()
	defer s.projectionHistoryMu.RUnlock()
	return s.projectionHistory
}
