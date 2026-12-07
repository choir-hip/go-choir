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
	// LockFile is the host's change lock file: a write needs a lock this process holds ON THIS FILE.
	LockFile string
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
	// Split: both roots whole and two or more writes apart: no reading (the owner's repair).
	Split Condition = "split"
	// OwnerRepair: one root missing or unreadable and the other reads moving, unmoving, relaid or carries c3_pending: no
	// reading, every operation refuses (the owner's repair). The copy inside the state is repair material only.
	OwnerRepair Condition = "owner-repair"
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
	// unread: the read failed for a reason other than "does not exist" (its bytes are unknown)
	unread bool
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
	// Note says why a reading was refused (Split, OwnerRepair).
	Note string
}

// BothRoots: both root copies are whole (equal, or one write apart).
func (r *Reading) BothRoots() bool {
	return r.Condition == Readable && r.Copies[0].State == CopyWhole && r.Copies[1].State == CopyWhole
}

// Gate is the predicate the host's gate calls (amendment +w1h, section 6): true only when BOTH root copies are whole
// and neither carries c3_pending (so it stays false through a half-done settle, until its last rename), and the
// reading they give says the subvolume layout is authoritative (relaid or home of layout subvol). Every other
// reading is false, with a one-line reason. The copy inside the state is never read. A lone root in a finished state
// reads for the decision verbs, but not for the gate: one more refusal window, in which rerunning settle (or the
// owner) completes it.
func (r *Reading) Gate() (bool, string) {
	if r.Condition != Readable {
		if r.Note != "" {
			return false, fmt.Sprintf("no decision reading (%s): %s", r.Condition, r.Note)
		}
		return false, fmt.Sprintf("no decision reading (%s)", r.Condition)
	}
	h := r.H
	switch {
	case !r.BothRoots():
		return false, fmt.Sprintf("one root copy is not whole (root 1 %s, root 2 %s): the gate needs both", r.Copies[0].State, r.Copies[1].State)
	case h.C3Pending || r.Copies[0].File.C3Pending || r.Copies[1].File.C3Pending:
		return false, fmt.Sprintf("c3_pending: the third copy has not caught up (%s, sequence %d); m12b runs first", h.State, r.Seq)
	case h.Layout != LayoutSubvol:
		return false, fmt.Sprintf("layout %s: the subvolume layout is not authoritative (%s)", h.Layout, h.State)
	case h.State != StateRelaid && h.State != StateHome:
		return false, fmt.Sprintf("state %s: the subvolume is not yet authoritative", h.State)
	}
	return true, fmt.Sprintf("%s of layout subvol, settled, sequence %d", h.State, r.Seq)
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
	if c.Path != "" && c.State != CopyAbsent {
		if c.State != CopyWhole {
			return false
		}
		// while c3_pending is set the third copy may be behind the roots (or one ahead, after m12b's first write)
		if c.Stale && !(r.H.C3Pending && c.File.Host == r.H.Host) {
			return false
		}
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
		ci.State, ci.Detail, ci.unread = CopyTorn, "unreadable: "+err.Error(), true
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
	if c0.State == CopyWhole && c1.State == CopyWhole {
		if d := absDiff(c0.Seq, c1.Seq); d > 1 {
			r.Condition, r.Note = Split, fmt.Sprintf("the root copies are at sequences %d and %d", c0.Seq, c1.Seq)
			return r
		}
	}
	best := c0
	switch {
	case c0.State != CopyWhole || c1.State != CopyWhole:
		best = c0
		if c0.State != CopyWhole {
			best = c1
		}
		// a lone root: allowed only when it reads a finished state (the amendment's section 4)
		if f := best.File; f.C3Pending || f.State == StateMoving || f.State == StateUnmoving || f.State == StateRelaid {
			other := c0
			if best == c0 {
				other = c1
			}
			r.Condition, r.Note = OwnerRepair, fmt.Sprintf("%s is %s and the lone root %s reads %s(%d) pending=%v: the owner's repair", other.Path, other.State, best.Path, f.State, f.Token, f.C3Pending)
			return r
		}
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
	// DeferState: the root copies now, the state copy deferred (amendment +w1h): usable with no state directory;
	// the copy inside the state is neither read for rewriting nor touched; c3_pending is set in the same bytes.
	DeferState bool
	// Resume: a repair that finishes its own interrupted write may write over an OwnerRepair reading (restore-handoff).
	Resume bool
	// ClearPending: this write may leave a file whose c3_pending is clear while the current one carries it (x5).
	ClearPending bool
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
func (s *Store) Write(lock *Lock, d Derived, opts WriteOpts) (*Reading, error) {
	h := d.File
	if err := lock.holds(s.LockFile); err != nil {
		return nil, err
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
	case Split:
		return nil, refuse(ReasonOwnerRepair, "%s: %s", cur.Condition, cur.Note)
	case OwnerRepair:
		if !opts.Resume {
			return nil, refuse(ReasonOwnerRepair, "%s: %s", cur.Condition, cur.Note)
		}
		seq = 1
	case Conflict:
		return nil, refuse(ReasonConflict, "two whole copies share one sequence number and differ")
	case Unsupported:
		return nil, refuse(ReasonUnsupported, "a copy has a format this build cannot read")
	}
	if cur.Pred() != d.Pred {
		return nil, refuse(ReasonStaleRead, "the file to write was derived from %+v and the current one is %+v: read it again under the lock", d.Pred, cur.Pred())
	}
	if cur.Condition == Readable && cur.Seq >= maxSequence-1 {
		return nil, refuse(ReasonInvalidFile, "the sequence number is exhausted at %d", cur.Seq)
	}
	if cur.Condition == Readable && cur.H.C3Pending && !opts.DeferState && !opts.ClearPending {
		return nil, refuse(ReasonPending, "c3_pending is set: only a deferred write or m12b may follow")
	}
	if opts.DeferState {
		h.C3Pending = true
	} else if h.C3Pending {
		return nil, refuse(ReasonPending, "a write that is not deferred cannot carry c3_pending")
	}
	if s.P.State != "" && !opts.DeferState && cur.Copies[2].State == CopyUnsupported {
		return nil, refuse(ReasonUnsupported, "the copy inside the state has a format this build cannot read: it is never rewritten")
	}
	if seq < opts.MinSeq {
		seq = opts.MinSeq
	}
	if seq >= maxSequence {
		return nil, refuse(ReasonInvalidFile, "the sequence number %d is past the largest a copy may carry", seq)
	}
	data, err := Encode(h, seq)
	if err != nil {
		return nil, err
	}
	durable := false
	// The root with the lower sequence number (a torn or absent one counts as none) is written first, so the two never
	// stand more than one write apart, whatever is cut: the reader takes the higher of two roots one apart.
	order := []int{0, 1}
	if lowerFirst(cur) {
		order = []int{1, 0}
	}
	paths := [2]string{s.P.Root1, s.P.Root2}
	for _, i := range order {
		p := paths[i]
		r, err := s.writeCopy(p, data)
		durable = durable || r
		if err != nil {
			return nil, &WriteError{Step: fmt.Sprintf("root copy %d", i+1), Durable: durable, Err: err}
		}
		if err := s.readBack(p, data); err != nil {
			return nil, &WriteError{Step: fmt.Sprintf("read back of root copy %d", i+1), Durable: durable, Err: err}
		}
	}
	if s.P.State != "" && !opts.DeferState {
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

// lowerFirst: the second root is the one behind (or the only one that is not whole).
func lowerFirst(r *Reading) bool {
	a, b := &r.Copies[0], &r.Copies[1]
	seqOf := func(c *CopyInfo) uint64 {
		if c.State == CopyWhole {
			return c.Seq
		}
		return 0
	}
	return seqOf(b) < seqOf(a)
}

func absDiff(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return b - a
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

// KeepTornAside keeps the bytes of every torn root copy beside it, as <name>.torn-<hash> (A.8 i0: "a torn copy is
// renamed aside first"). It COPIES: the torn originals stay in place until the write that replaces them, so the
// sequence number their first bytes still show survives a cut between the two (a rename would lose it). It
// keeps nothing that is whole, unsupported or absent, never overwrites an aside name that exists (a numbered
// one is used), and makes each aside durable (file and directory synced) before the next. made reports that
// at least one aside file now exists: something on disk changed, so a later failure is exit 4. The hash is of
// the copy's own bytes: no clock is read.
func (s *Store) KeepTornAside(r *Reading) (made bool, err error) {
	// A torn copy whose bytes could not be read (a link, a loose mode, a directory, a foreign owner: every read
	// error but "does not exist") cannot be copied aside, and the write that follows would replace it unseen. It is
	// not replaced: the repair refuses, before anything is made (the owner looks at what is there).
	for i := 0; i < 2; i++ {
		if c := r.Copies[i]; c.State == CopyTorn && c.unread {
			return false, refuse(ReasonUnreadable, "%s is torn and cannot be read (%s): it is not replaced; the owner looks at it", c.Path, c.Detail)
		}
	}
	for i := 0; i < 2; i++ {
		c := r.Copies[i]
		if c.State != CopyTorn {
			continue
		}
		h := hashOf(c.raw)
		aside := c.Path + ".torn-" + h
		skip := false
		for n := 1; ; n++ {
			existing, rerr := s.FS.ReadFile(aside)
			if rerr != nil && errors.Is(rerr, fs.ErrNotExist) {
				break
			}
			if rerr == nil && bytes.Equal(existing, c.raw) {
				skip = true // this evidence is already kept
				break
			}
			if n > 99 {
				return made, &WriteError{Step: "no free aside name for " + c.Path, Durable: made, Err: fmt.Errorf("too many aside copies")}
			}
			aside = fmt.Sprintf("%s.torn-%s.%d", c.Path, h, n)
		}
		if skip {
			continue
		}
		if _, err := s.writeCopy(aside, c.raw); err != nil {
			return made, &WriteError{Step: "keep aside " + aside, Durable: made, Err: err}
		}
		made = true
	}
	return made, nil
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

// the header only: {"format":N,"sequence":M at the very start, never a match inside a record payload
var seqHint = regexp.MustCompile(`^\{"format":[0-9]{1,6},"sequence":([0-9]{1,18})`)

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:tornSuffixBytes])
}

// Predecessor is the file a write was derived from: the sequence, state and token of the readable file the
// caller read under this lock hold. Present is false exactly when the copies were absent or torn.
type Predecessor struct {
	Present bool
	Seq     uint64
	State   State
	Token   int64
}

// Pred is the reading's predecessor.
func (r *Reading) Pred() Predecessor {
	if r.Condition != Readable {
		return Predecessor{}
	}
	return Predecessor{Present: true, Seq: r.Seq, State: r.H.State, Token: r.H.Token}
}

// Derived is a file to write together with the predecessor it was derived from. Write refuses unless that is the
// file Write itself reads: a caller cannot build a write from one read and submit it against another.
type Derived struct {
	File File
	Pred Predecessor
}

// Advance derives the next file from this reading by one durable write of the table (see Advance).
func (r *Reading) Advance(me string, op Op, step string, to State, token int64, mut func(*File)) (Derived, error) {
	f, err := Advance(r.H, me, op, step, to, token, mut)
	if err != nil {
		return Derived{}, err
	}
	return Derived{File: *f, Pred: r.Pred()}, nil
}

// Fresh is a file derived from no file: the two repairs' (and a first file's) write, valid only while the
// copies are absent or torn.
func Fresh(f File) Derived { return Derived{File: f} }
