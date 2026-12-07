//go:build unix

package handoff

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// DefaultLockPath is the host's change lock: the lock file of the deploy
// wrapper's gate floor (scripts/node-b-ci-gate: floor_file=/var/lib/go-choir/ci-gate-floor,
// lock_gate opens "${floor_file}.lock" for append and takes an exclusive flock
// on it). An operation of this program takes the SAME file the SAME way, so a
// deploy and an operation never overlap and the kernel frees the lock when its
// holder dies (8.2, F94, measurement line 10).
const DefaultLockPath = "/var/lib/go-choir/ci-gate-floor.lock"

// ErrLockBusy is returned when the lock is held and the wait ran out.
var ErrLockBusy = errors.New("the host's change lock is held")

// Lock is the host's change lock held by this process. The descriptor is
// opened close-on-exec (Go's os.OpenFile always does) so that no child (the
// private PostgreSQL, a private namespace, a shell the operation starts)
// inherits it: a killed operation's children must not keep a deploy waiting.
type Lock struct {
	f *os.File
}

// AcquireLock takes the exclusive lock on path: the file is opened for append
// and created if it is absent, as the wrapper does, and flock'd LOCK_EX. wait
// is the bounded wait: zero tries once and returns ErrLockBusy at once. The
// wait is a poll of the non-blocking call (flock has no timeout), 25 ms apart.
func AcquireLock(path string, wait time.Duration) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the host lock %s: %w", path, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Lock{f: f}, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			f.Close()
			return nil, fmt.Errorf("flock %s: %w", path, err)
		}
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, fmt.Errorf("%w: %s (waited %s)", ErrLockBusy, path, wait)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Close releases the lock. A process that dies without calling it releases it
// anyway: the kernel does.
func (l *Lock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close() // closing the only descriptor of the open file description drops the flock
	l.f = nil
	return err
}

// CloseOnExec reports whether the lock's descriptor has FD_CLOEXEC (a test
// asserts it; m0 asserts the lock is held close-on-exec).
func (l *Lock) CloseOnExec() (bool, error) {
	rc, err := l.f.SyscallConn()
	if err != nil {
		return false, err
	}
	var flags uintptr
	var ferr error
	if err := rc.Control(func(fd uintptr) {
		flags, _, ferr = fcntlGetFD(fd)
	}); err != nil {
		return false, err
	}
	if ferr != nil {
		return false, ferr
	}
	return flags&syscall.FD_CLOEXEC != 0, nil
}

// LockHeld reports whether some other open file description holds the lock on
// path, without taking it (it tries the non-blocking call and lets go). It is
// for `status`, which takes no lock and must not block.
func LockHeld(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return false, nil
	}
	if err == syscall.EWOULDBLOCK {
		return true, nil
	}
	return false, err
}

// Held reports whether l is a lock this process holds (not nil, not closed).
func (l *Lock) Held() bool { return l != nil && l.f != nil }
