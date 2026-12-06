//go:build windows

package podcastworker

import "os"

// openRegular on Windows (the worker is a Mac and Linux service; this only
// keeps the package building): a plain open with the descriptor checked.
func openRegular(path string, max int64) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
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
