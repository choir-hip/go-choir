//go:build !windows

package podcastworker

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// openRegular opens a file another process can write to, for reading, without
// being tricked: the open itself refuses a symlink (O_NOFOLLOW) and never
// blocks on a FIFO or a device (O_NONBLOCK), and everything after it is read
// from the descriptor, whose kind and size are checked with fstat. A path
// checked first and opened second leaves a gap a hostile writer can use; this
// has none. The error for a file that is not there satisfies os.ErrNotExist.
func openRegular(path string, max int64) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK) {
			return nil, fmt.Errorf("%w: a symlink", ErrResultNotRegular)
		}
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, ErrResultNotRegular
	}
	if fi.Size() > max {
		f.Close()
		return nil, ErrResultTooBig
	}
	return f, nil
}
