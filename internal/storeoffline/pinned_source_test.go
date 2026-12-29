package storeoffline

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// A synthetic, dedicated directory, never the shared host CAS. Pin the
// directory descriptor and the generation of each distinct member. Only
// metadata scales with the manifest. The caller supplies the trusted record
// digest independently, and OpenChunk authenticates every fetched payload.
type pinnedSource struct {
	root    *os.Root
	dir     fs.FileInfo
	members map[string]fs.FileInfo
	read    int64
}

func pinDirectory(path string) (*pinnedSource, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode().Perm()&0222 != 0 {
		return nil, errors.New("expected isolated read-only directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	s := &pinnedSource{root: root, dir: before, members: make(map[string]fs.FileInfo)}
	if err := s.checkDir(); err != nil {
		root.Close()
		return nil, err
	}
	return s, nil
}

func (s *pinnedSource) checkDir() error {
	for _, stat := range []func() (fs.FileInfo, error){
		func() (fs.FileInfo, error) { return os.Lstat(s.root.Name()) },
		func() (fs.FileInfo, error) { return s.root.Stat(".") },
	} {
		current, err := stat()
		if err != nil {
			return err
		}
		if !sameFile(s.dir, current) {
			return errors.New("source directory changed")
		}
	}
	return nil
}

func (s *pinnedSource) pin(name string) error {
	if name != "record" && !validSHA256(name) {
		return errors.New("invalid source member")
	}
	if _, ok := s.members[name]; ok {
		return nil
	}
	st, err := s.root.Lstat(name)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0222 != 0 || st.Size() <= 0 {
		return errors.New("expected nonempty read-only regular member")
	}
	s.members[name] = st
	return nil
}

func (s *pinnedSource) bind(ids []string) error {
	for _, id := range ids {
		if err := s.pin(id); err != nil {
			return err
		}
	}
	return s.check()
}

// Refuse any extra file (including a WAL, journal, workspace or plaintext
// fallback), even when SQLite itself would ignore it in immutable mode.
func (s *pinnedSource) check() error {
	d, err := s.root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	names, err := d.Readdirnames(len(s.members) + 1)
	if err != nil && err != io.EOF {
		return err
	}
	if len(names) != len(s.members) {
		return errors.New("incomplete source or unexpected sidecar")
	}
	for _, name := range names {
		now, err := s.root.Lstat(name)
		if err != nil {
			return err
		}
		if !sameFile(s.members[name], now) {
			return fmt.Errorf("source member changed: %s", name)
		}
	}
	return s.checkDir()
}

func (s *pinnedSource) get(name string, limit int64) ([]byte, error) {
	before := s.members[name]
	if before == nil || before.Size() > limit {
		return nil, errors.New("unbound or oversized member")
	}
	st, err := s.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !sameFile(before, st) {
		return nil, errors.New("source member replaced")
	}
	f, err := s.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	check := func() error {
		now, err := f.Stat()
		if err != nil {
			return err
		}
		if !sameFile(before, now) {
			return errors.New("source member changed during read")
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	b := make([]byte, before.Size())
	n, err := io.ReadFull(f, b)
	s.read += int64(n)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	return b, nil
}
