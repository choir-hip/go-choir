package store

import (
	"encoding/json"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// WorldMachine returns a worldmachine.Store scoped to (ownerID, computerID)
// backed by this Store's underlying SQL object graph. Reads route through the
// SQLite read pool (s.ogReadStore) and conditional commits through the single
// write store (s.ogStore), so a world-machine snapshot never holds the one
// writer connection. All handles share this Store's per-scope snapshot cache.
// Exposing it from internal/store (an exempt graph-owner package for
// check-store-handles) preserves ConditionalBatchStore (PutBatchConditional),
// FilteredSnapshotStore (ReadObjectSnapshotFiltered), and the event-tape
// mutation interceptor that store.As(...).Graph() hides.
func (s *Store) WorldMachine(ownerID, computerID string) *worldmachine.Store {
	scope := worldmachine.Scope{
		OwnerID:    ownerID,
		ComputerID: computerID,
	}
	if s == nil {
		return worldmachine.NewStore(nil, scope)
	}
	var read, write objectgraph.Store
	if s.ogStore != nil {
		write = s.ogStore
	}
	if s.ogReadStore != nil {
		read = s.ogReadStore
	} else {
		read = write
	}
	return worldmachine.NewStoreReadWrite(read, write, scope, s.worldMachineSnapshotCache())
}

// worldMachineSnapshotCache returns the shared cache, creating it on first
// use so test stores built as struct literals behave the same as Open stores.
func (s *Store) worldMachineSnapshotCache() *worldmachine.SnapshotCache {
	if s == nil {
		return nil
	}
	s.wmCacheMu.Lock()
	defer s.wmCacheMu.Unlock()
	if s.wmSnapCache == nil {
		s.wmSnapCache = worldmachine.NewSnapshotCache()
	}
	return s.wmSnapCache
}

// resetWorldMachineSnapshotCache clears the cache on Reopen: the adopted
// workspace is a different database (a restore, base install, compact copy).
func (s *Store) resetWorldMachineSnapshotCache() {
	if s == nil {
		return
	}
	s.wmCacheMu.Lock()
	defer s.wmCacheMu.Unlock()
	if s.wmSnapCache != nil {
		s.wmSnapCache.Reset()
	}
}

// ResetWorldMachineSnapshotCacheForTests puts the store back in its just-booted
// state, with no world-machine snapshot loaded. It is a test seam only.
func (s *Store) ResetWorldMachineSnapshotCacheForTests() {
	s.resetWorldMachineSnapshotCache()
}

// observeWorldMachineBatchAfterCommit writes the choir.wm_* objects of a
// committed projection batch through to the world-machine snapshot cache, in
// op order. An op it cannot decode or scope drops the cache instead. Called
// after tx.Commit succeeds, like observeRunMemoryBatchAfterCommit.
func (s *Store) observeWorldMachineBatchAfterCommit(batch *computerevent.ProjectionBatch) {
	if s == nil || batch == nil {
		return
	}
	s.wmCacheMu.Lock()
	cache := s.wmSnapCache
	s.wmCacheMu.Unlock()
	if cache == nil {
		return
	}
	byScope := map[worldmachine.Scope][]objectgraph.Object{}
	for _, op := range batch.Ops {
		switch strings.TrimSpace(op.Kind) {
		case computerevent.ProjectionOpColdEdgeRetire:
			// Snapshots derive relations from objects.
			continue
		case computerevent.ProjectionOpColdPackRetire:
			p, err := computerevent.DecodeColdPackRetire(op.Body)
			if err != nil {
				cache.Reset()
				return
			}
			if strings.HasPrefix(p.ObjectKind, "choir.wm_") {
				// Only the committed graph knows which candidates matched the CAS.
				// Discard earlier writes so they cannot repopulate a reloaded scope.
				scope := worldmachine.Scope{OwnerID: p.OwnerID, ComputerID: p.ComputerID}
				delete(byScope, scope)
				cache.Invalidate(scope)
			}
			continue
		case computerevent.ProjectionOpObject:
		default:
			continue
		}
		// Most ops are not world-machine objects; read the header alone first.
		var head struct {
			ObjectKind string `json:"object_kind"`
		}
		if err := json.Unmarshal(op.Body, &head); err != nil {
			cache.Reset()
			return
		}
		if !strings.HasPrefix(head.ObjectKind, "choir.wm_") {
			continue
		}
		var obj objectgraph.Object
		if err := json.Unmarshal(op.Body, &obj); err != nil ||
			strings.TrimSpace(obj.OwnerID) == "" || strings.TrimSpace(obj.ComputerID) == "" {
			cache.Reset()
			return
		}
		scope := worldmachine.Scope{OwnerID: obj.OwnerID, ComputerID: obj.ComputerID}
		byScope[scope] = append(byScope[scope], obj)
	}
	for scope, objs := range byScope {
		cache.ApplyObjects(scope, objs)
	}
}
