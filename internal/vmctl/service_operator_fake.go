package vmctl

import (
	"context"
	"sort"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The fakes of placement.Store.ListServiceRows, SetOperatorStop and
// LiftOperatorStop: the same statements on the same row, atomic under the
// store's mutex. A fake, for tests only.

func (s *FakeServiceStore) ListServiceRows(_ context.Context, includeRemoved bool) ([]placement.ServiceRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]placement.ServiceRow, 0, len(s.rows))
	for name, p := range s.rows {
		if includeRemoved || p.State == placement.StatePlaced {
			out = append(out, placement.ServiceRow{Placement: p, OperatorStopped: s.stopped[name]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ComputerID < out[j].ComputerID })
	return out, nil
}

func (s *FakeServiceStore) SetOperatorStop(_ context.Context, name string) (placement.ServiceRow, bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return placement.ServiceRow{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.rows[name]
	if !ok {
		return placement.ServiceRow{}, false, nil
	}
	s.stopped[name] = true
	cur.Reason, cur.UpdatedAt = "operator_stop", s.Now()
	s.rows[name] = cur
	return placement.ServiceRow{Placement: cur, OperatorStopped: true}, true, nil
}

func (s *FakeServiceStore) LiftOperatorStop(_ context.Context, name string, observedEpoch int64) (placement.ServiceRow, bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return placement.ServiceRow{}, false, err
	}
	if observedEpoch <= 0 {
		return placement.ServiceRow{}, false, sc.Refuse(sc.CodeInvalidLaunch, "LiftOperatorStop needs the epoch the caller observed (at least 1), got %d", observedEpoch)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.rows[name]
	if !ok || cur.State != placement.StatePlaced || cur.Epoch != observedEpoch || !s.stopped[name] {
		return placement.ServiceRow{}, false, nil
	}
	s.stopped[name] = false
	cur.Epoch, cur.Reason, cur.UpdatedAt = cur.Epoch+1, "operator_start", s.Now()
	s.rows[name] = cur
	return placement.ServiceRow{Placement: cur}, true, nil
}

func (s *FakeServiceStore) GetServiceRow(_ context.Context, name string) (placement.ServiceRow, bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return placement.ServiceRow{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.rows[name]
	if !ok {
		return placement.ServiceRow{}, false, nil
	}
	return placement.ServiceRow{Placement: p, OperatorStopped: s.stopped[name]}, true, nil
}
