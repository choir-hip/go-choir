package stateship

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

const lockName = ".stateship.lock"

// ErrBusy: the lock is held and the caller did not wait.
var ErrBusy = errors.New("stateship: another pass holds the lock")

type fileLock struct{ f *os.File }

func (l *fileLock) Close() error {
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	return l.f.Close()
}

// lockFile takes an exclusive flock on path, waiting up to wait (0: do not
// wait). The lock is released when the returned closer is closed or the
// process exits.
func lockFile(path string, exclusive bool, wait time.Duration) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &fileLock{f}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, ErrBusy
		}
		time.Sleep(20 * time.Millisecond)
	}
}
