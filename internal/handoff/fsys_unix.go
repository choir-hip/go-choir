//go:build unix

package handoff

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// OSFS is the real file system. Its reads never follow a symbolic link and trust a file only when it is a
// regular file owned by root (or by the user running, for a scratch run) that neither group nor others can
// write; its temporary file is made new (a stale one, or a link left in its place, is removed first, never
// written through).
type OSFS struct{}

func (OSFS) ReadFile(name string) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s is writable by group or others (mode %o)", name, fi.Mode().Perm())
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 && int(st.Uid) != os.Geteuid() {
		return nil, fmt.Errorf("%s is owned by uid %d", name, st.Uid)
	}
	return io.ReadAll(f)
}

func (OSFS) OpenTemp(name string, perm os.FileMode) (WriteFile, error) {
	if fi, err := os.Lstat(name); err == nil {
		// a crash leftover is a regular file of ours (root's, or the user's for a scratch run): removed. A link, a
		// directory, a device or a file of another owner in its place is not ours to remove or to write through.
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !fi.Mode().IsRegular() || !ok || (st.Uid != 0 && int(st.Uid) != os.Geteuid()) {
			return nil, fmt.Errorf("%s is not a leftover of ours (mode %v)", name, fi.Mode())
		}
		if err := os.Remove(name); err != nil {
			return nil, err
		}
	}
	// the process's umask must not narrow the mode: the fence reads the file as the database's user (4.3)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (OSFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

func (OSFS) SyncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (OSFS) Remove(name string) error { return os.Remove(name) }
