package agentcore

import (
	"context"
	"errors"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// RunHistoryReader is the archive-backed run-events reader contract. The
// runtime holds an optional dependency; when one is installed and its guest
// catalog has contiguous verified coverage through the projection head,
// GET /api/runs/{id}/events is served from sealed tape. Incomplete coverage
// falls back to the hot store for reader-first rollout; unavailable or corrupt
// archive data is a visible refusal, never an empty page.
type RunHistoryReader interface {
	ReadRunEvents(ctx context.Context, auth historycatalog.Authz, runID string, after int64, limit int, throughHead uint64, headDigest string) (historyread.RunHistoryPage, error)
}

// SetRunHistoryReader installs (or clears) the archive-backed run-events
// reader. It is a dependency seam, not a feature switch: no production
// process installs one until the guest catalog and host index exist.
// WithRunHistoryReader installs the archive-backed run-events reader during
// runtime construction (the production guest builds it with its guest catalog
// and authorized opaque host transport).
func WithRunHistoryReader(reader RunHistoryReader) RuntimeOption {
	return func(rt *Runtime) {
		if rt == nil {
			return
		}
		rt.SetRunHistoryReader(reader)
	}
}

func (rt *Runtime) SetRunHistoryReader(reader RunHistoryReader) {
	if rt == nil {
		return
	}
	rt.runHistoryMu.Lock()
	rt.runHistory = reader
	rt.runHistoryMu.Unlock()
}

func (rt *Runtime) runHistoryReader() RunHistoryReader {
	if rt == nil {
		return nil
	}
	rt.runHistoryMu.RLock()
	defer rt.runHistoryMu.RUnlock()
	return rt.runHistory
}

type runEventKindHistoryReader interface {
	ReadRunEventsOfKind(ctx context.Context, auth historycatalog.Authz, runID, kind string, throughHead uint64, headDigest string) ([]types.EventRecord, error)
}

type trajectoryHistoryReader interface {
	ReadTrajectoryEvents(ctx context.Context, auth historycatalog.Authz, trajectoryID string, limit int, throughHead uint64, headDigest string) ([]types.EventRecord, error)
}

type ownerHistoryReader interface {
	ReadOwnerEventsAfter(ctx context.Context, auth historycatalog.Authz, ownerID string, after int64, limit int, throughHead uint64, headDigest string) ([]types.EventRecord, error)
	ReadOwnerEventsNewest(ctx context.Context, auth historycatalog.Authz, ownerID string, limit int, throughHead uint64, headDigest string) ([]types.EventRecord, error)
}

// historyReadHead returns the exact projection head (positive sequence and a
// valid canonical event-head digest) that an archive read must match. A
// missing, unreadable or malformed head is not a coverage claim: the caller
// keeps the complete hot store as authority instead of asking the archive for
// an inexact head.
func (rt *Runtime) historyReadHead(ctx context.Context) (uint64, string, bool) {
	if rt == nil || rt.store == nil || strings.TrimSpace(rt.cfg.ComputerID) == "" {
		return 0, "", false
	}
	head, err := rt.store.Head(ctx, rt.cfg.ComputerID)
	if err != nil || head == nil || head.Sequence == 0 || !computerevent.IsSHA256(head.CanonicalEventHead) {
		return 0, "", false
	}
	return head.Sequence, head.CanonicalEventHead, true
}

func (rt *Runtime) historyAuth(ownerID string) historycatalog.Authz {
	return historycatalog.Authz{ComputerID: rt.cfg.ComputerID, OwnerID: strings.TrimSpace(ownerID), Capability: historycatalog.CapabilityRead}
}

// ListRunEventsOfKind reads one run's events of one object-graph kind from
// the verified archive when installed and covered through the projection head,
// falling back to the hot store only on incomplete coverage. Unavailable or
// corrupt archive data is a visible refusal.
func (rt *Runtime) ListRunEventsOfKind(ctx context.Context, ownerID, runID string, kind types.EventKind) ([]types.EventRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	if reader, ok := rt.runHistoryReader().(runEventKindHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadRunEventsOfKind(ctx, rt.historyAuth(ownerID), runID, string(kind), headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !errors.Is(err, historycatalog.ErrIncomplete) {
				return nil, err
			}
		}
	}
	return rt.store.ListRunEventsOfKind(ctx, ownerID, runID, kind)
}

// ListTrajectoryEvents reads a trajectory's events from the verified archive
// when covered, otherwise from the complete hot store.
func (rt *Runtime) ListTrajectoryEvents(ctx context.Context, ownerID, trajectoryID string, limit int) ([]types.EventRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	if reader, ok := rt.runHistoryReader().(trajectoryHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadTrajectoryEvents(ctx, rt.historyAuth(ownerID), trajectoryID, limit, headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !errors.Is(err, historycatalog.ErrIncomplete) {
				return nil, err
			}
		}
	}
	return rt.store.ListEventsByTrajectory(ctx, ownerID, trajectoryID, limit)
}

// ListOwnerEventsAfter reads owner catch-up events with stream_seq > after from
// the verified archive when covered, otherwise from the hot store.
func (rt *Runtime) ListOwnerEventsAfter(ctx context.Context, ownerID string, after int64, limit int) ([]types.EventRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	if reader, ok := rt.runHistoryReader().(ownerHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadOwnerEventsAfter(ctx, rt.historyAuth(ownerID), ownerID, after, limit, headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !errors.Is(err, historycatalog.ErrIncomplete) {
				return nil, err
			}
		}
	}
	return rt.store.ListEventsByOwnerAfter(ctx, ownerID, after, limit)
}

// ListOwnerEventsNewest reads the owner's newest events from the verified
// archive when covered, otherwise from the hot store.
func (rt *Runtime) ListOwnerEventsNewest(ctx context.Context, ownerID string, limit int) ([]types.EventRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	if reader, ok := rt.runHistoryReader().(ownerHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadOwnerEventsNewest(ctx, rt.historyAuth(ownerID), ownerID, limit, headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !errors.Is(err, historycatalog.ErrIncomplete) {
				return nil, err
			}
		}
	}
	return rt.store.ListEventsByOwner(ctx, ownerID, limit)
}
