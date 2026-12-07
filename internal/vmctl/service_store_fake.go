package vmctl

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// FAKE. FakeServiceStore is an in-memory ServiceStore for the stations that
// code against the contract before S1 lands. It is not a database, is never
// wired into a running program, and keeps nothing across a restart (the real
// store's durability is S1's to prove). It applies the same rules.

type FakeServiceStore struct {
	mu        sync.Mutex
	Now       func() time.Time
	rows      map[string]placement.Placement // service rows by NAME
	computers map[string]placement.Placement // computer rows by id (a test hook: the shared table holds both kinds)
	states    map[string]sc.ServiceState
	stopped   map[string]bool // the operator's stop, by NAME (it is a bit of the row)
}

// AddComputerRowForTest puts a computer row in the shared table beside the
// service rows, as the real `placements` table holds both. No service method
// ever returns or changes it; a test asserts that.
func (s *FakeServiceStore) AddComputerRowForTest(p placement.Placement) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !sc.IsComputerID(p.ComputerID) {
		panic("FakeServiceStore.AddComputerRowForTest: not a computer id")
	}
	p.Kind = sc.KindComputer // the real table's kind of a computer row
	s.computers[p.ComputerID] = p
}

// ComputerRows is what the fake holds of the other kind, unchanged.
func (s *FakeServiceStore) ComputerRows() []placement.Placement {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []placement.Placement
	for _, p := range s.computers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ComputerID < out[j].ComputerID })
	return out
}

var _ ServiceStore = (*FakeServiceStore)(nil)

func NewFakeServiceStore() *FakeServiceStore {
	return &FakeServiceStore{Now: time.Now, rows: map[string]placement.Placement{}, computers: map[string]placement.Placement{}, states: map[string]sc.ServiceState{}, stopped: map[string]bool{}}
}

func (s *FakeServiceStore) ListServices(_ context.Context, includeRemoved bool) ([]placement.Placement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]placement.Placement, 0, len(s.rows))
	for _, p := range s.rows {
		if includeRemoved || p.State == placement.StatePlaced {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ComputerID < out[j].ComputerID })
	return out, nil
}

func (s *FakeServiceStore) EnsureService(_ context.Context, name, siteID string) (placement.Placement, bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return placement.Placement{}, false, err
	}
	id, _ := sc.ServiceID(name)
	if siteID == "" {
		return placement.Placement{}, false, sc.Refuse(sc.CodeInvalidLaunch, "a service is placed on a site")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.rows[name]
	switch {
	case !ok:
		p := placement.Placement{ComputerID: id, SiteID: siteID, Epoch: 1, State: placement.StatePlaced, Kind: sc.KindService, UpdatedAt: s.Now()}
		s.rows[name] = p
		return p, true, nil
	case cur.SiteID != siteID:
		return placement.Placement{}, false, sc.Refuse(sc.CodeSiteChangeRefused, "service %s is at %s; the catalog does not move it", name, cur.SiteID)
	case cur.State == placement.StateRemoved:
		cur.State, cur.Epoch, cur.UpdatedAt = placement.StatePlaced, cur.Epoch+1, s.Now()
		s.rows[name] = cur
		return cur, true, nil
	}
	return cur, false, nil
}

func (s *FakeServiceStore) RemoveService(_ context.Context, name string, observedEpoch int64) (bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return false, err
	}
	if observedEpoch <= 0 {
		return false, sc.Refuse(sc.CodeInvalidLaunch, "RemoveService needs the epoch the caller observed (at least 1), got %d", observedEpoch)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.rows[name]
	if !ok || cur.State != placement.StatePlaced || cur.Epoch != observedEpoch {
		return false, nil
	}
	cur.State, cur.UpdatedAt = placement.StateRemoved, s.Now()
	s.rows[name] = cur
	return true, nil
}

func (s *FakeServiceStore) ServiceState(_ context.Context, name string) (sc.ServiceState, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return sc.ServiceState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[name]
	if !ok {
		return sc.ServiceState{Name: name}, nil
	}
	st.Restarts = append([]time.Time(nil), st.Restarts...)
	return st, nil
}

func (s *FakeServiceStore) RecordServiceRestart(_ context.Context, name string, at time.Time, window time.Duration, max int) (bool, error) {
	if err := sc.CheckStoreName(name); err != nil {
		return false, err
	}
	if window <= 0 || max <= 0 {
		return false, sc.Refuse(sc.CodeInvalidLaunch, "a restart bound needs a positive window and a positive maximum, got %s and %d", window, max)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[name]
	st.Name, st.UpdatedAt = name, s.Now()
	next, held := sc.ApplyRestart(st.Restarts, at.UTC(), window, max)
	st.Restarts = next
	if held {
		t := at.UTC()
		st.HeldAt, st.HeldReason = &t, "restarted too often: the supervisor leaves it down until fewer than the maximum restarts are inside the window"
	} else {
		st.HeldAt, st.HeldReason = nil, ""
	}
	s.states[name] = st
	return held, nil
}

func (s *FakeServiceStore) ClearServiceRestarts(_ context.Context, name string) error {
	if err := sc.CheckStoreName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.states[name]; ok {
		st.Restarts, st.HeldAt, st.HeldReason, st.UpdatedAt = nil, nil, "", s.Now()
		s.states[name] = st
	}
	return nil
}
