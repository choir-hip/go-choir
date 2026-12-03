package vmctl

// Stubs for the round-3 tests, so they compile and fail first. Replaced by the
// restructuring in the next commit.

func (r *OwnershipRegistry) SetHostGuard(f func(vmID string, admit func() (computerID string, epoch int64, err error)) (end func(), err error)) {
}

var movedCrashHook func(point string) error

func (s *imageStore) MoveAside(vmID string, epoch int64) error { return nil }
func (s *imageStore) Restore(vmID string, epoch int64) error   { return nil }
func (s *imageStore) SupersedeMoved(vmID string, epoch int64) error {
	return nil
}
func (s *imageStore) RecoverMoved(vmID string, fate func(movedEpoch int64) string) error { return nil }
