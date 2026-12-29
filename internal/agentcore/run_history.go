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

// A known startup failure takes precedence over head and scope checks.
// Ordinary readers still require an exact head before they can be queried.
func (rt *Runtime) historyReaderForRead() (RunHistoryReader, error) {
	reader := rt.runHistoryReader()
	if refused, ok := reader.(*historyread.RefusingHistoryReader); ok {
		return nil, refused.Error()
	}
	return reader, nil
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

// historyIncompleteOnly reports whether an archive read error is ordinary
// incomplete coverage that may fall back to the complete hot store. A refusal
// that also names corruption/conflict/forbidden/unavailable must stay visible
// even if it wraps ErrIncomplete.
func historyIncompleteOnly(err error) bool {
	return errors.Is(err, historycatalog.ErrIncomplete) &&
		!errors.Is(err, historycatalog.ErrCorrupt) &&
		!errors.Is(err, historycatalog.ErrConflict) &&
		!errors.Is(err, historycatalog.ErrForbidden) &&
		!errors.Is(err, historycatalog.ErrUnavailable)
}

// ListRunEventsOfKind reads one run's events of one object-graph kind from
// the verified archive when installed and covered through the projection head,
// falling back to the hot store only on incomplete coverage. Unavailable or
// corrupt archive data is a visible refusal.
func (rt *Runtime) ListRunEventsOfKind(ctx context.Context, ownerID, runID string, kind types.EventKind) ([]types.EventRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	if reader, ok := history.(runEventKindHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadRunEventsOfKind(ctx, rt.historyAuth(ownerID), runID, string(kind), headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !historyIncompleteOnly(err) {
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
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	if reader, ok := history.(trajectoryHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadTrajectoryEvents(ctx, rt.historyAuth(ownerID), trajectoryID, limit, headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !historyIncompleteOnly(err) {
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
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	if reader, ok := history.(ownerHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadOwnerEventsAfter(ctx, rt.historyAuth(ownerID), ownerID, after, limit, headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !historyIncompleteOnly(err) {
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
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	if reader, ok := history.(ownerHistoryReader); ok {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			events, err := reader.ReadOwnerEventsNewest(ctx, rt.historyAuth(ownerID), ownerID, limit, headSeq, headDigest)
			if err == nil {
				return events, nil
			}
			if !historyIncompleteOnly(err) {
				return nil, err
			}
		}
	}
	return rt.store.ListEventsByOwner(ctx, ownerID, limit)
}

type runMemoryHistoryReader interface {
	ReadRunMemoryEntries(ctx context.Context, auth historycatalog.Authz, ownerID, runID string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error)
	ReadRunMemoryEntriesForAgent(ctx context.Context, auth historycatalog.Authz, ownerID, agentID string, kinds []string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error)
}

type runMemoryCarryHistoryReader interface {
	ReadLatestActorRunMemoryEntries(ctx context.Context, auth historycatalog.Authz, ownerID, computerID, agentID, excludeRunID string, throughHead uint64, headDigest string) (string, []types.RunMemoryEntry, error)
}

// ListRunMemoryEntries reads one run's durable run memory from the verified
// archive when a reader is installed and coverage is complete through the
// exact projection head, falling back to the complete hot store only on
// incomplete coverage. Unavailable/corrupt archive data is a visible refusal.
func (rt *Runtime) ListRunMemoryEntries(ctx context.Context, ownerID, runID string) ([]types.RunMemoryEntry, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	ownerID, runID = strings.TrimSpace(ownerID), strings.TrimSpace(runID)
	if reader, ok := history.(runMemoryHistoryReader); ok && ownerID != "" && runID != "" {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			entries, err := reader.ReadRunMemoryEntries(ctx, rt.historyAuth(ownerID), ownerID, runID, headSeq, headDigest)
			if err == nil {
				return entries, nil
			}
			if !historyIncompleteOnly(err) {
				return nil, err
			}
		}
	}
	return rt.store.ListRunMemoryEntries(ctx, ownerID, runID)
}

// ListRunMemoryEntriesForAgent reads one agent's durable run memory across
// runs from the verified archive when covered, falling back to the hot store
// only on incomplete coverage.
func (rt *Runtime) ListRunMemoryEntriesForAgent(ctx context.Context, ownerID, agentID string, kinds []string) ([]types.RunMemoryEntry, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	ownerID, agentID = strings.TrimSpace(ownerID), strings.TrimSpace(agentID)
	if reader, ok := history.(runMemoryHistoryReader); ok && ownerID != "" && agentID != "" {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			entries, err := reader.ReadRunMemoryEntriesForAgent(ctx, rt.historyAuth(ownerID), ownerID, agentID, kinds, headSeq, headDigest)
			if err == nil {
				return entries, nil
			}
			if !historyIncompleteOnly(err) {
				return nil, err
			}
		}
	}
	return rt.store.ListRunMemoryEntriesForAgent(ctx, ownerID, agentID, kinds)
}

// LatestActorRunMemoryEntries selects a prior inactive activation's durable
// memory log from the verified run-record and run-memory archive when a
// reader is installed and coverage is complete through the exact projection
// head, falling back to the complete hot store only on incomplete coverage.
// Unavailable or corrupt archive data is a visible refusal.
func (rt *Runtime) LatestActorRunMemoryEntries(ctx context.Context, ownerID, computerID, agentID, excludeRunID string) (string, []types.RunMemoryEntry, error) {
	if rt == nil || rt.store == nil {
		return "", nil, errors.New("runtime: store unavailable")
	}
	history, err := rt.historyReaderForRead()
	if err != nil {
		return "", nil, err
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	agentID, excludeRunID = strings.TrimSpace(agentID), strings.TrimSpace(excludeRunID)
	if ownerID != "" && computerID != "" && agentID != "" {
		if reader, ok := history.(runMemoryCarryHistoryReader); ok {
			if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
				sourceRunID, entries, err := reader.ReadLatestActorRunMemoryEntries(ctx, rt.historyAuth(ownerID), ownerID, computerID, agentID, excludeRunID, headSeq, headDigest)
				if err == nil {
					return sourceRunID, entries, nil
				}
				if !historyIncompleteOnly(err) {
					return "", nil, err
				}
			}
		}
	}
	return rt.store.LatestActorRunMemoryEntries(ctx, ownerID, computerID, agentID, excludeRunID)
}

// MaxInboxCursorForAgent reads the desk agent's greatest durable cursor for a
// channel from the verified run-memory archive when covered through the exact
// head, falling back to the complete hot store/cursor cache only on
// incomplete coverage. Unavailable or corrupt archive data is a visible refusal.
func (rt *Runtime) MaxInboxCursorForAgent(ctx context.Context, ownerID, agentID, channelID string) (uint64, error) {
	if rt == nil || rt.store == nil {
		return 0, errors.New("runtime: store unavailable")
	}
	history, err := rt.historyReaderForRead()
	if err != nil {
		return 0, err
	}
	ownerID, agentID = strings.TrimSpace(ownerID), strings.TrimSpace(agentID)
	if strings.TrimSpace(agentID) == "" {
		return 0, nil
	}
	if reader, ok := history.(runMemoryHistoryReader); ok && ownerID != "" {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			entries, err := reader.ReadRunMemoryEntriesForAgent(ctx, rt.historyAuth(ownerID), ownerID, agentID, []string{"rlm_inbox_cursor"}, headSeq, headDigest)
			if err == nil {
				var cursor uint64
				for _, entry := range entries {
					if v, ok := inboxCursorValue(entry, channelID); ok && v > cursor {
						cursor = v
					}
				}
				return cursor, nil
			}
			if !historyIncompleteOnly(err) {
				return 0, err
			}
		}
	}
	return rt.store.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID)
}

// ListRunEvents reads a run's events (the compaction-summary event-ledger
// read among others) from the verified archive when covered, falling back to
// the hot store only on incomplete coverage.
func (rt *Runtime) ListRunEvents(ctx context.Context, ownerID, runID string, after int64, limit int) ([]types.EventRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, errors.New("runtime: store unavailable")
	}
	history, err := rt.historyReaderForRead()
	if err != nil {
		return nil, err
	}
	ownerID, runID = strings.TrimSpace(ownerID), strings.TrimSpace(runID)
	if reader := history; reader != nil && ownerID != "" && runID != "" {
		if headSeq, headDigest, okHead := rt.historyReadHead(ctx); okHead {
			page, err := reader.ReadRunEvents(ctx, rt.historyAuth(ownerID), runID, after, limit, headSeq, headDigest)
			if err == nil {
				return page.Events, nil
			}
			if !historyIncompleteOnly(err) {
				return nil, err
			}
		}
	}
	return rt.store.ListEventsAfter(ctx, runID, after, limit)
}

// runtimeCursorStore is the runtime's archive-aware view of the narrow
// run-memory store used by reductions, cursors and cell fates. Writes go to
// the store; reads use the verified archive when covered.
type runtimeCursorStore struct{ rt *Runtime }

func (s runtimeCursorStore) AppendRunMemoryEntry(ctx context.Context, entry types.RunMemoryEntry) (types.RunMemoryEntry, error) {
	return s.rt.store.AppendRunMemoryEntry(ctx, entry)
}

func (s runtimeCursorStore) ListRunMemoryEntries(ctx context.Context, ownerID, runID string) ([]types.RunMemoryEntry, error) {
	return s.rt.ListRunMemoryEntries(ctx, ownerID, runID)
}

func (s runtimeCursorStore) ListRunMemoryEntriesForAgent(ctx context.Context, ownerID, agentID string, kinds []string) ([]types.RunMemoryEntry, error) {
	return s.rt.ListRunMemoryEntriesForAgent(ctx, ownerID, agentID, kinds)
}

func (s runtimeCursorStore) MaxInboxCursorForAgent(ctx context.Context, ownerID, agentID, channelID string) (uint64, error) {
	return s.rt.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID)
}

func (rt *Runtime) cursorStore() rlmCursorStore {
	if rt == nil || rt.store == nil {
		return nil
	}
	if rt.runHistoryReader() == nil {
		return rt.store
	}
	return runtimeCursorStore{rt: rt}
}
