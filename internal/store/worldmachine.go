package store

import (
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// WorldMachine returns a worldmachine.Store scoped to (ownerID, computerID)
// backed directly by this Store's underlying SQL object graph. Exposing it
// from internal/store (an exempt graph-owner package for check-store-handles)
// preserves ConditionalBatchStore (PutBatchConditional), FilteredSnapshotStore
// (ReadObjectSnapshotFiltered), and the event-tape mutation interceptor that
// store.As(...).Graph() hides.
func (s *Store) WorldMachine(ownerID, computerID string) *worldmachine.Store {
	var og objectgraph.Store
	if s != nil && s.ogStore != nil {
		og = s.ogStore
	}
	return worldmachine.NewStore(og, worldmachine.Scope{
		OwnerID:    ownerID,
		ComputerID: computerID,
	})
}
