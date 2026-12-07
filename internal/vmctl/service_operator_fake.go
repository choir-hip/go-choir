package vmctl

import (
	"context"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// BumpServiceEpoch is the fake of placement.Store.BumpServiceEpoch: a placed row
// at observedEpoch goes to observedEpoch+1; anything else is (zero, false, nil).
// service_state is untouched. A fake, for tests only.
func (s *FakeServiceStore) BumpServiceEpoch(_ context.Context, name string, observedEpoch int64) (placement.Placement, bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return placement.Placement{}, false, err
	}
	if observedEpoch <= 0 {
		return placement.Placement{}, false, sc.Refuse(sc.CodeInvalidLaunch, "BumpServiceEpoch needs the epoch the caller observed (at least 1), got %d", observedEpoch)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.rows[name]
	if !ok || cur.State != placement.StatePlaced || cur.Epoch != observedEpoch {
		return placement.Placement{}, false, nil
	}
	cur.Epoch, cur.UpdatedAt = cur.Epoch+1, s.Now()
	s.rows[name] = cur
	return cur, true, nil
}
