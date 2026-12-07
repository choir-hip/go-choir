//go:build !unix

package handoff

import (
	"errors"
	"time"
)

const DefaultLockPath = "/var/lib/go-choir/ci-gate-floor.lock"

var ErrLockUnknown = errors.New("unknown")

var ErrLockBusy = errors.New("the host's change lock is held")

type Lock struct{}

// Off unix there is no flock and no host: taking the lock is an error, which refuses.
func AcquireLock(path string, wait time.Duration) (*Lock, error) {
	return nil, errors.New("the host lock needs flock(2): unix only")
}
func (l *Lock) Close() error               { return nil }
func (l *Lock) CloseOnExec() (bool, error) { return false, errors.New("unix only") }
func LockHeld(path string) (bool, error)   { return false, errors.New("unix only") }

func (l *Lock) Held() bool { return false }

func (l *Lock) holds(string) error { return errors.New("unix only") }

func LockFromDescriptor(fd int, lockFile string) (*Lock, error) { return nil, errors.New("unix only") }
