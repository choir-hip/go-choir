package handoff

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// MemFS is an in-memory file system with a crash model, for the tests: a
// fault-injecting implementation of FS, no sleeps, no real disk.
//
// Every directory entry and every file's bytes have a volatile state (what a
// running process sees) and a durable one (what a crash is guaranteed to
// keep): entries become durable at SyncDir of their directory, bytes at the
// file's Sync. Crash builds the disk a power cut leaves: the entries as they
// were at the last SyncDir or all of them, and every file with bytes not
// synced torn at a chosen byte (a prefix kept, or the whole length kept with
// the tail zeroed, as a delayed allocation leaves it).
//
// FailAt(n) makes operation number n (counting OpenTemp, Write, Sync, Rename,
// SyncDir and Remove from zero) and every one after it return ErrDied
// without doing anything: the process was killed before it.
type MemFS struct {
	mu      sync.Mutex
	ents    map[string]*memInode // volatile entries, by full path
	dur     map[string]*memInode // durable entries
	ops     int
	failAt  int // -1: never
	dead    bool
	Log     []string
	LieSync bool // a file system that says Sync worked and did not keep the bytes
}

type memInode struct {
	data    []byte
	durable []byte
}

// ErrDied is what every operation returns once the injected failure is reached.
var ErrDied = errors.New("the process died here")

func NewMemFS() *MemFS {
	return &MemFS{ents: map[string]*memInode{}, dur: map[string]*memInode{}, failAt: -1}
}

// FailAt arms the injected death at operation n (-1 disarms).
func (m *MemFS) FailAt(n int) { m.mu.Lock(); m.failAt = n; m.mu.Unlock() }

// Ops is the number of operations counted so far.
func (m *MemFS) Ops() int { m.mu.Lock(); defer m.mu.Unlock(); return m.ops }

func (m *MemFS) step(name string) error {
	if m.dead {
		return ErrDied
	}
	if m.failAt >= 0 && m.ops >= m.failAt {
		m.dead = true
		m.Log = append(m.Log, "DIED before "+name)
		return ErrDied
	}
	m.ops++
	m.Log = append(m.Log, name)
	return nil
}

func (m *MemFS) ReadFile(name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.ents[name]
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	return append([]byte(nil), in.data...), nil
}

type memFile struct {
	m  *MemFS
	in *memInode
}

func (m *MemFS) OpenTemp(name string, perm os.FileMode) (WriteFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.step("create " + filepath.Base(name)); err != nil {
		return nil, err
	}
	in := &memInode{}
	m.ents[name] = in
	return &memFile{m, in}, nil
}

func (f *memFile) Write(p []byte) (int, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.m.step("write"); err != nil {
		return 0, err
	}
	f.in.data = append(f.in.data, p...)
	return len(p), nil
}

func (f *memFile) Sync() error {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.m.step("fsync"); err != nil {
		return err
	}
	if !f.m.LieSync {
		f.in.durable = append([]byte(nil), f.in.data...)
	}
	return nil
}

func (f *memFile) Close() error { return nil }

func (m *MemFS) Rename(oldpath, newpath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.step("rename " + filepath.Base(oldpath) + " " + filepath.Base(newpath)); err != nil {
		return err
	}
	in, ok := m.ents[oldpath]
	if !ok {
		return &fs.PathError{Op: "rename", Path: oldpath, Err: fs.ErrNotExist}
	}
	delete(m.ents, oldpath)
	m.ents[newpath] = in
	return nil
}

func (m *MemFS) SyncDir(dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.step("fsync-dir"); err != nil {
		return err
	}
	for p := range m.dur {
		if filepath.Dir(p) == dir {
			delete(m.dur, p)
		}
	}
	for p, in := range m.ents {
		if filepath.Dir(p) == dir {
			m.dur[p] = in
		}
	}
	return nil
}

func (m *MemFS) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.step("remove " + filepath.Base(name)); err != nil {
		return err
	}
	delete(m.ents, name)
	return nil
}

// Put places a whole, durable file (a test's starting disk, or a planted fault).
func (m *MemFS) Put(name string, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := &memInode{data: append([]byte(nil), data...), durable: append([]byte(nil), data...)}
	m.ents[name] = in
	m.dur[name] = in
}

// Del removes a file durably (a planted fault).
func (m *MemFS) Del(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.ents, name)
	delete(m.dur, name)
}

// Get is a read that never counts and never fails for death.
func (m *MemFS) Get(name string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.ents[name]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), in.data...), true
}

// Names lists the volatile entries, sorted.
func (m *MemFS) Names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for p := range m.ents {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// CrashMode says what a power cut keeps.
type CrashMode struct {
	// EntriesVolatile: every directory entry made survives (else only the entries of the last SyncDir of each directory).
	EntriesVolatile bool
	// Tear: of the bytes of a file not yet synced, how many survive (a prefix).
	Tear int
	// ZeroTail: the file keeps its whole length and the unsynced tail reads as zeros after Tear bytes.
	ZeroTail bool
	// Suffix: only the last Tear bytes of the unsynced part are on the disk, the head is zeros ("body first").
	Suffix bool
}

// Unsynced is the largest number of unsynced bytes any file holds (the range of Tear).
func (m *MemFS) Unsynced() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	max := 0
	for _, in := range m.ents {
		if n := len(in.data) - len(in.durable); n > max {
			max = n
		}
	}
	return max
}

// Crash is the disk after a power cut, as a new, live file system.
func (m *MemFS) Crash(mode CrashMode) *MemFS {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := NewMemFS()
	src := m.dur
	if mode.EntriesVolatile {
		src = m.ents
	}
	for p, in := range src {
		d := append([]byte(nil), in.durable...)
		if len(in.data) > len(in.durable) && strings.HasPrefix(string(in.data), string(in.durable)) {
			un := in.data[len(in.durable):]
			switch {
			case mode.Suffix:
				t := mode.Tear
				if t > len(un) {
					t = len(un)
				}
				tail := make([]byte, len(un))
				copy(tail[len(un)-t:], un[len(un)-t:])
				d = append(d, tail...)
			case mode.ZeroTail:
				t := mode.Tear
				if t > len(un) {
					t = len(un)
				}
				tail := make([]byte, len(un))
				copy(tail, un[:t])
				d = append(d, tail...)
			default:
				t := mode.Tear
				if t > len(un) {
					t = len(un)
				}
				d = append(d, un[:t]...)
			}
		} else if len(in.data) != len(in.durable) {
			d = append([]byte(nil), in.data...) // a rewritten file: keep the volatile bytes
		}
		ni := &memInode{data: d, durable: append([]byte(nil), d...)}
		out.ents[p] = ni
		out.dur[p] = ni
	}
	return out
}
