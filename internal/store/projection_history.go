package store

import (
	"context"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

// ProjectionHistoryRecord is the production guest projection apply
// observation handed to a history producer after a canonical event is
// finalized: the canonical event bytes and signed event-head receipt, the
// resolved projection batch (nil for a non-batch event), and its tape
// position. The store never records history itself; the installed producer
// verifies the signed receipts and the host tape before writing the guest
// catalog.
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

// ProjectionHistoryRecorder receives every finalized projection event in
// tape order. It is installed by the guest runtime construction; no host code
// supplies one. A recording error is logged and leaves coverage incomplete
// (the reader refuses or falls back to the hot store); it never unwinds a
// canonical projection that already committed.
type ProjectionHistoryRecorder interface {
	RecordProjectionHistory(ctx context.Context, record ProjectionHistoryRecord) error
}

// SetProjectionHistoryRecorder installs (or clears) the history producer on
// this guest store.
func (s *Store) SetProjectionHistoryRecorder(recorder ProjectionHistoryRecorder) {
	if s == nil {
		return
	}
	s.projectionHistoryMu.Lock()
	s.projectionHistory = recorder
	s.projectionHistoryMu.Unlock()
}

func (s *Store) projectionHistoryRecorder() ProjectionHistoryRecorder {
	if s == nil {
		return nil
	}
	s.projectionHistoryMu.RLock()
	defer s.projectionHistoryMu.RUnlock()
	return s.projectionHistory
}
