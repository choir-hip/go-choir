package handoff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

// Default places (design ambiguity, see docs/reference/HANDOFF-FILE.md: the
// design names "the role directory" and "the state" and fixes no file name).
const (
	DefaultRoleDir  = "/var/lib/choir-role" // the fence's left-marker directory (scripts/choir-state-gate: HSG_ROLE_DIR)
	Copy1Name       = "handoff-1.json"
	Copy2Name       = "handoff-2.json"
	StateCopyName   = ".choir-handoff.json" // inside the state subvolume
	FilePerm        = os.FileMode(0o644)    // 4.3: the fence runs as the database's user
	tornSuffixBytes = 4
)

// Paths are the three copies' places. State is "" when no copy inside the
// state is in play (the subvolume is not mounted where the caller looks).
type Paths struct {
	Root1, Root2 string
	State        string
}

// RolePaths returns the two root copies' paths in roleDir.
func RolePaths(roleDir string) Paths {
	return Paths{Root1: filepath.Join(roleDir, Copy1Name), Root2: filepath.Join(roleDir, Copy2Name)}
}

// Store reads and writes one host's handoff file. Every method that writes
// must be called with the host lock held (lock.go); Read takes none.
type Store struct {
	FS FS
	P  Paths
	Me string // this host's name: baked into the command, never read from the file
}

// Condition is the reader's verdict on the two root copies.
type Condition string

const (
	Readable    Condition = "readable"
	Absent      Condition = "absent"      // neither copy exists
	Torn        Condition = "torn"        // at least one exists and none is whole
	Conflict    Condition = "conflict"    // two whole copies, one sequence number, two bodies
	Foreign     Condition = "foreign"     // a whole copy names another host
	Unsupported Condition = "unsupported" // a copy of a format this build cannot read
)

// CopyInfo is one copy's health.
type CopyInfo struct {
	Name   string
	Path   string
	State  CopyState
	Seq    uint64
	File   *File
	Detail string
	// Stale: whole, and its sequence differs from the file the reader took.
	Stale bool
	raw   []byte
}

// Reading is what Read found.
type Reading struct {
	// Copies[0], Copies[1] are the two on the root file system; Copies[2] is the one inside the state
	// (State = CopyAbsent with an empty Path when none is in play).
	Copies    [3]CopyInfo
	Condition Condition
	// H and Seq are the file the reader took: the whole root copy with the higher sequence number. Nil
	// unless Condition is Readable. The copy inside the state is never taken here.
	H   *File
	Seq uint64
}

// Healthy: readable, both root copies whole and equal, and any copy inside the state not stale.
func (r *Reading) Healthy() bool {
	if r.Condition != Readable {
		return false
	}
	for i := 0; i < 2; i++ {
		if r.Copies[i].State != CopyWhole || r.Copies[i].Stale {
			return false
		}
	}
	c := r.Copies[2]
	if c.Path != "" && c.State != CopyAbsent && (c.State != CopyWhole || c.Stale) {
		return false
	}
	return true
}

// sameContent: two whole copies hold the same file. Bytes may differ only where Go's JSON reader ignores
// the case of a key name, which the checksum does not cover and which means the same; the canonical
// encoding of what was read is compared.
func sameContent(a, b *CopyInfo) bool {
	if bytes.Equal(a.raw, b.raw) {
		return true
	}
	x, err1 := Encode(*a.File, a.Seq)
	y, err2 := Encode(*b.File, b.Seq)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func (s *Store) readCopy(name, path string) CopyInfo {
	ci := CopyInfo{Name: name, Path: path, State: CopyAbsent}
	if path == "" {
		return ci
	}
	data, err := s.FS.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ci
		}
		ci.State, ci.Detail = CopyTorn, "unreadable: "+err.Error()
		return ci
	}
	f, seq, st, derr := Decode(data)
	ci.State, ci.Seq, ci.raw = st, seq, data
	if derr != nil {
		ci.Detail = derr.Error()
	}
	if st == CopyWhole {
		ff := f
		ci.File = &ff
	}
	return ci
}

// Read is the reader's rule (8.2, A.8 "H is readable"). Of the two copies on
// the root file system, the whole ones are candidates; the higher sequence
// number is H. One torn or absent copy changes nothing. Both torn or absent
// is not readable. Two whole copies with the same sequence number and
// different bodies are not readable (Conflict): no writer of this package
// makes them. A whole copy naming another host is not readable (Foreign). A
// copy of another format version is not readable (Unsupported): it might be
// the newer one. The third copy is reported and never taken.
func (s *Store) Read() *Reading {
	r := &Reading{}
	r.Copies[0] = s.readCopy("root-1", s.P.Root1)
	r.Copies[1] = s.readCopy("root-2", s.P.Root2)
	r.Copies[2] = s.readCopy("state", s.P.State)
	c0, c1 := &r.Copies[0], &r.Copies[1]
	switch {
	case c0.State == CopyUnsupported || c1.State == CopyUnsupported:
		r.Condition = Unsupported
		return r
	case c0.State == CopyAbsent && c1.State == CopyAbsent:
		r.Condition = Absent
		return r
	case c0.State != CopyWhole && c1.State != CopyWhole:
		r.Condition = Torn
		return r
	}
	for i := 0; i < 2; i++ {
		if r.Copies[i].State == CopyWhole && r.Copies[i].File.Host != s.Me {
			r.Condition = Foreign
			return r
		}
	}
	best := c0
	switch {
	case c0.State != CopyWhole:
		best = c1
	case c1.State == CopyWhole:
		if c0.Seq == c1.Seq && !sameContent(c0, c1) {
			r.Condition = Conflict
			return r
		}
		if c1.Seq > c0.Seq {
			best = c1
		}
	}
	r.Condition, r.H, r.Seq = Readable, best.File, best.Seq
	for i := 0; i < 3; i++ {
		// a whole copy that is not the file the reader took (another sequence, other content, another host) is stale
		if c := &r.Copies[i]; c.State == CopyWhole && (c.Seq != r.Seq || c.File.Host != s.Me || !sameContent(best, c)) {
			c.Stale = true
		}
	}
	return r
}

// WriteOpts are the options of one write of H.
type WriteOpts struct {
	// CreateState makes the copy inside the state if it does not exist (m9). A copy inside the state that
	// exists is rewritten on every write whether or not this is set ("from here every write of H also
	// rewrites that copy while W is mounted").
	CreateState bool
	// MinSeq: the sequence number is at least this (a repair continues the sequence of what it replaces).
	MinSeq uint64
}

// WriteError is a failure inside a write. Durable says whether a copy had
// already been renamed into place: exit 4 after the first durable write of an
// operation, exit 3 before.
type WriteError struct {
	Step    string
	Durable bool
	Err     error
}

func (e *WriteError) Error() string {
	return fmt.Sprintf("handoff write failed at %s (durable=%v): %v", e.Step, e.Durable, e.Err)
}
func (e *WriteError) Unwrap() error { return e.Err }

// writeCopy is the atomic write of one copy: a temporary file, fsync of the
// file, rename, fsync of the directory.
func (s *Store) writeCopy(path string, data []byte) (renamed bool, err error) {
	dir, base := filepath.Split(path)
	tmp := filepath.Join(dir, "."+base+".tmp")
	f, err := s.FS.OpenTemp(tmp, FilePerm)
	if err != nil {
		return false, fmt.Errorf("create %s: %w", tmp, err)
	}
	if n, err := f.Write(data); err != nil {
		f.Close()
		return false, fmt.Errorf("write %s: %w", tmp, err)
	} else if n != len(data) {
		f.Close()
		return false, fmt.Errorf("write %s: wrote %d of %d bytes", tmp, n, len(data))
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return false, fmt.Errorf("fsync %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return false, fmt.Errorf("close %s: %w", tmp, err)
	}
	if err := s.FS.Rename(tmp, path); err != nil {
		return false, fmt.Errorf("rename %s: %w", tmp, err)
	}
	if err := s.FS.SyncDir(filepath.Clean(dir)); err != nil {
		return true, fmt.Errorf("fsync directory %s: %w", dir, err)
	}
	return true, nil
}

// Write writes h as the next sequence number: root copy 1, root copy 2, then
// the copy inside the state if it exists or opts.CreateState says so, each
// atomically and each read back. The root copies are the authority, so the
// copy inside the state is last: it is never ahead of them. It returns the
// reading after the write. The caller holds the host lock and has made h with
// Advance.
//
// It refuses to write over a file it cannot read as this host's: Foreign,
// Conflict and Unsupported copies are the owner's to repair. A torn or absent
// pair is written over (the repairs' own preconditions are theirs).
func (s *Store) Write(lock *Lock, h File, opts WriteOpts) (*Reading, error) {
	if !lock.Held() {
		return nil, refuse(ReasonNoLock, "the handoff file is written only with the host's change lock held by this process")
	}
	if h.Host != s.Me {
		return nil, refuse(ReasonForeign, "this host is %q, the file to write names %q", s.Me, h.Host)
	}
	cur := s.Read()
	var seq uint64
	switch cur.Condition {
	case Readable:
		seq = cur.Seq + 1
	case Absent, Torn:
		seq = 1
	case Foreign:
		return nil, refuse(ReasonForeign, "a copy names another host")
	case Conflict:
		return nil, refuse(ReasonConflict, "two whole copies share one sequence number and differ")
	case Unsupported:
		return nil, refuse(ReasonUnsupported, "a copy has a format this build cannot read")
	}
	if s.P.State != "" && cur.Copies[2].State == CopyUnsupported {
		return nil, refuse(ReasonUnsupported, "the copy inside the state has a format this build cannot read: it is never rewritten")
	}
	if seq < opts.MinSeq {
		seq = opts.MinSeq
	}
	data, err := Encode(h, seq)
	if err != nil {
		return nil, err
	}
	durable := false
	for i, p := range []string{s.P.Root1, s.P.Root2} {
		r, err := s.writeCopy(p, data)
		durable = durable || r
		if err != nil {
			return nil, &WriteError{Step: fmt.Sprintf("root copy %d", i+1), Durable: durable, Err: err}
		}
		if err := s.readBack(p, data); err != nil {
			return nil, &WriteError{Step: fmt.Sprintf("read back of root copy %d", i+1), Durable: durable, Err: err}
		}
	}
	if s.P.State != "" {
		if cur.Copies[2].State != CopyAbsent || opts.CreateState {
			r, err := s.writeCopy(s.P.State, data)
			durable = durable || r
			if err != nil {
				return nil, &WriteError{Step: "copy inside the state", Durable: durable, Err: err}
			}
			if err := s.readBack(s.P.State, data); err != nil {
				return nil, &WriteError{Step: "read back of the copy inside the state", Durable: durable, Err: err}
			}
		}
	}
	after := s.Read()
	if after.Condition != Readable || after.Seq != seq || after.H == nil {
		return after, &WriteError{Step: "final read", Durable: true, Err: fmt.Errorf("condition %s after the write", after.Condition)}
	}
	return after, nil
}

func (s *Store) readBack(path string, want []byte) error {
	got, err := s.FS.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read back %s: %w", path, err)
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("read back %s: bytes differ from what was written", path)
	}
	return nil
}

// RenameTornAside moves every torn root copy to <name>.torn-<hash>, so the
// evidence stays and the name is free (A.8 i0: "a torn copy is renamed aside
// first"). It renames nothing that is whole, unsupported or absent, never
// overwrites an aside name that exists (a numbered one is used), makes each
// rename durable before the next, and reports Durable once the first has
// happened. The hash is of the copy's own bytes: no clock is read.
func (s *Store) RenameTornAside(r *Reading) error {
	durable := false
	for i := 0; i < 2; i++ {
		c := r.Copies[i]
		if c.State != CopyTorn {
			continue
		}
		h := hashOf(c.raw)
		if c.raw == nil { // unreadable: name it by its path
			h = hashOf([]byte(c.Path))
		}
		aside := c.Path + ".torn-" + h
		for n := 1; ; n++ {
			if _, err := s.FS.ReadFile(aside); err != nil && errors.Is(err, fs.ErrNotExist) {
				break
			}
			if n > 99 {
				return &WriteError{Step: "no free aside name for " + c.Path, Durable: durable, Err: fmt.Errorf("too many aside copies")}
			}
			aside = fmt.Sprintf("%s.torn-%s.%d", c.Path, h, n)
		}
		if err := s.FS.Rename(c.Path, aside); err != nil {
			return &WriteError{Step: "rename aside " + c.Path, Durable: durable, Err: err}
		}
		durable = true
		if err := s.FS.SyncDir(filepath.Dir(c.Path)); err != nil {
			return &WriteError{Step: "fsync directory " + filepath.Dir(c.Path), Durable: true, Err: err}
		}
	}
	return nil
}

// tornSequence is the sequence number a torn copy still shows in its first bytes, or 0.
func tornSequence(raw []byte) uint64 {
	m := seqHint.FindSubmatch(raw)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseUint(string(m[1]), 10, 64)
	return n
}

var seqHint = regexp.MustCompile(`"sequence":([0-9]{1,18})`)

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:tornSuffixBytes])
}
