package handoff

// FAILURE LIST of station H1, written first (design sections 5 and 8.2, F5, F6,
// F84, F9x, measurement line 14). Each heading is a test or a family of tests
// in this package; "the model" is lane switch-h0's internal/homeswitch, whose
// rows are in testdata/model-rows.txt (commit e95b65ea1).
//
//  1. CUT WRITES. A write cut after every operation (create, write, fsync file,
//     rename, fsync directory, for each copy), with every crash the disk may
//     leave (entries as of the last directory sync or all of them; unsynced
//     bytes torn at every length): the reader finds the old file or the new,
//     never a third, never a conflict (F6, F84). Temp written not renamed;
//     renamed not fsynced; one copy cut and both. TestCutWrites*.
//  2. TORN BYTES. Every prefix, every suffix ("body first"), and every zero-
//     filled tail ("sequence first") of a whole copy, and every single bit
//     flipped, is not whole. TestTornCopies.
//  3. THE ORDER. File fsync before rename, directory fsync after rename; copy 1
//     whole and read back before copy 2 starts; the copy inside the state last.
//     TestWriteOrder.
//  4. THE READER. One torn copy, the other whole: readable, nothing changes.
//     Both torn, both absent, one absent one torn: not readable, told apart.
//     Disagreeing sequence numbers: the higher. Equal numbers, different bodies:
//     conflict. A whole copy naming another host: foreign. A copy of another
//     format: unsupported. A stale copy inside the state: reported, never taken.
//     TestReader*.
//  5. THE READ-BACK. A write whose bytes do not read back is an error after a
//     durable write (exit 4), never a success. TestReadBack*.
//  6. THE TABLES. Every row of the model's tables is a row of AcceptRows; no
//     other op-state-input is accepted; every in-progress state of the model
//     accepts its rerun and its undo; every durable write is one edge of the
//     write table and every edge is one the A.3 and A.8 text names; Advance
//     refuses every other (state, step, end), a token that falls, a layout the
//     row does not take, and an edit beyond the edge. TestModelRows*,
//     TestAccept*, TestAdvance*.
//  7. THE REPAIRS. init-home: refused with a readable copy, a foreign, a
//     conflicting or an unsupported copy, with the old layout not in place,
//     with a subvolume at the state's name, with anything mounted at the
//     state's place, with a fact that cannot be read, with a bad epoch; accepted
//     after one torn or two torn copies (renamed aside) or none. restore-
//     handoff: refused with a readable copy, no copy inside the state, a torn
//     one, another host's, one in another state, one in moving or unmoving (the
//     owner's), a stale one (claim at another epoch, quiesced), no mount points,
//     no subvolume, a left marker, a fact unreadable; accepted otherwise, and
//     writes the root copies from it. Each refusal has its own reason.
//     TestInitHome*, TestRestoreHandoff*.
//  8. THE HOST LOCK. Same file as the deploy wrapper, taken the same way; the
//     kernel frees it when the holder is killed with SIGKILL; a child of the
//     holder does not keep it (close-on-exec); a second taker waits a bounded
//     time and then fails; status takes none and does not block under a held
//     lock (cmd tests). lock_test.go.
//  9. THE PROPERTY. From any reachable state, a random sequence of allowed
//     operations, crashes, tears and repairs never yields two whole root copies
//     with one sequence number and different layouts (or bodies). property_test.go.
// 10. MODES. The file is written 0644 whatever the umask (the fence reads it as
//     another user). TestFileMode.
//
// Not run on this Mac: SystemFacts' Linux readings (the immutable flag, btrfs
// inode 256, /proc mountinfo) are build-tagged linux; the portable parts
// (mountinfo parsing, the claim and left-marker readers) are tested here.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const me = "node-b"

// tl is a host lock this test process holds, for the writes of every test.
var tl *Lock

// tlPath is the lock file tl holds; every test store names it as the host's lock file.
var tlPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "handoff-test-")
	if err != nil {
		panic(err)
	}
	tlPath = filepath.Join(dir, "gate.lock")
	tl, err = AcquireLock(tlPath, 0)
	if err != nil {
		panic(err)
	}
	code := m.Run()
	tl.Close()
	os.RemoveAll(dir)
	os.Exit(code)
}

func testPaths() Paths {
	return Paths{Root1: "/role/handoff-1.json", Root2: "/role/handoff-2.json"}
}

func newStore(m FS) *Store { return &Store{FS: m, P: testPaths(), Me: me, LockFile: tlPath} }

func homeFile(token int64) File {
	return File{Host: me, State: StateHome, Token: token, Layout: LayoutSubvol}
}

func mustEncode(t testing.TB, f File, seq uint64) []byte {
	t.Helper()
	b, err := Encode(f, seq)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// seed puts both root copies, whole, at the sequence number.
func seed(m *MemFS, f File, seq uint64) {
	b, _ := Encode(f, seq)
	m.Put(testPaths().Root1, b)
	m.Put(testPaths().Root2, b)
}

// encodeFormat is a whole copy of another format version: the checksum is right, the version is not ours.
func encodeFormat(t testing.TB, f File, seq uint64, format int) []byte {
	t.Helper()
	body, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(fmt.Sprintf("{\"format\":%d,\"sequence\":%d,\"body\":%s,\"sha256\":%q}\n", format, seq, body, checksum(format, seq, body)))
}

func TestEncodeDecode(t *testing.T) {
	f := homeFile(7)
	f.Names = []string{"auth", "mail"}
	f.Snapshots = []string{"s0", "s1"}
	f.Keys = map[string]string{"k": "d"}
	f.Records = map[string]json.RawMessage{"sealed": json.RawMessage(`{"t":1}`)}
	b := mustEncode(t, f, 41)
	g, seq, st, err := Decode(b)
	if err != nil || st != CopyWhole || seq != 41 {
		t.Fatalf("decode: %v %v %d", err, st, seq)
	}
	b2 := mustEncode(t, g, 41)
	if !bytes.Equal(b, b2) {
		t.Fatalf("round trip differs:\n%s\n%s", b, b2)
	}
	if !strings.HasPrefix(string(b), `{"format":1,"sequence":41,"body":`) || !strings.HasSuffix(strings.TrimSpace(string(b)), `"}`) {
		t.Fatalf("field order: sequence first, checksum last: %s", b)
	}
	// unknown fields are refused: a copy this build does not understand is not whole
	bad := strings.Replace(string(b), `"host":"node-b"`, `"host":"node-b","bogus":1`, 1)
	if _, _, st, _ := Decode([]byte(bad)); st == CopyWhole {
		t.Fatal("a body with an unknown field decoded as whole (and its checksum is wrong besides)")
	}
}

// TestTornCopies is failure 2: every cut, in every class, is not whole.
func TestTornCopies(t *testing.T) {
	f := homeFile(3)
	f.Names = []string{"a", "b", "c"}
	b := mustEncode(t, f, 12)
	n := len(b)
	whole := func(d []byte) bool { _, _, st, _ := Decode(d); return st == CopyWhole }
	if !whole(b) {
		t.Fatal("the copy itself is not whole")
	}
	for k := 0; k < n-1; k++ { // n-1 only drops the final newline: the same whole copy
		if whole(b[:k]) {
			t.Fatalf("prefix of %d bytes of %d is whole", k, n)
		}
		z := append(append([]byte(nil), b[:k]...), make([]byte, n-k)...) // sequence kept, the rest zero
		if whole(z) {
			t.Fatalf("zero tail from %d is whole", k)
		}
		s := append(make([]byte, k), b[k:]...) // body kept, the head zero ("body first")
		if k > 0 && whole(s) {
			t.Fatalf("zero head of %d bytes is whole", k)
		}
	}
	for i := 0; i < n-1; i++ {
		for bit := 0; bit < 8; bit++ {
			c := append([]byte(nil), b...)
			c[i] ^= 1 << bit
			if g, seq, st, _ := Decode(c); st == CopyWhole {
				// only a flip that changes no value can survive: the case of a key name (Go's JSON reads keys
				// without case), which the checksum does not cover and which means the same
				if seq != 12 || g.Host != f.Host || g.State != f.State || g.Token != f.Token || g.Layout != f.Layout || len(g.Names) != 3 {
					t.Fatalf("a flipped bit at %d.%d decoded as a different whole file", i, bit)
				}
				bs := strings.Index(string(b), `"body":`) + 7
				be := strings.Index(string(b), `,"sha256":`)
				hs := be + len(`,"sha256":"`)
				if (i >= bs && i < be) || i >= hs || (c[i]^b[i]) != 0x20 {
					t.Fatalf("a flipped bit at %d.%d still decodes as whole (not a key's case)", i, bit)
				}
			}
		}
	}
}

// failureSweep runs op against a disk made by setup, once to count its
// operations and then dying before each one in turn, and calls check for every
// crash the disk can leave.
func failureSweep(t *testing.T, setup func() *MemFS, op func(s *Store) error, check func(t *testing.T, name string, post *MemFS, finished bool)) {
	t.Helper()
	probe := setup()
	if err := op(newStoreWith(probe, probeThird)); err != nil {
		t.Fatalf("the uncut run failed: %v", err)
	}
	total := probe.Ops()
	if total < 10 {
		t.Fatalf("only %d operations counted", total)
	}
	for k := 0; k <= total; k++ {
		m := setup()
		m.FailAt(k)
		err := op(newStoreWith(m, probeThird))
		finished := err == nil
		if !finished && !errors.Is(err, ErrDied) {
			t.Fatalf("cut %d: unexpected error %v", k, err)
		}
		un := m.Unsynced()
		for _, vol := range []bool{false, true} {
			tears := []int{0}
			if un > 0 {
				tears = tears[:0]
				for x := 0; x <= un; x++ {
					tears = append(tears, x)
				}
			}
			for _, tr := range tears {
				for _, style := range []string{"prefix", "zero", "suffix"} {
					if style != "prefix" && tr == 0 && un == 0 {
						continue
					}
					mode := CrashMode{EntriesVolatile: vol, Tear: tr, ZeroTail: style == "zero", Suffix: style == "suffix"}
					post := m.Crash(mode)
					check(t, fmt.Sprintf("cut before op %d of %d (%s), entries volatile=%v, tear=%d/%d %s", k, total, strings.Join(lastOps(m, 2), ", "), vol, tr, un, style), post, finished)
					if t.Failed() {
						t.FailNow()
					}
				}
			}
		}
	}
}

const probeThird = "/state/.choir-handoff.json"

func newStoreWith(m FS, third string) *Store {
	p := testPaths()
	p.State = third
	return &Store{FS: m, P: p, Me: me, LockFile: tlPath}
}

func lastOps(m *MemFS, n int) []string {
	if len(m.Log) < n {
		return m.Log
	}
	return m.Log[len(m.Log)-n:]
}

// TestCutWrites is failure 1: a write of the next state, cut anywhere, leaves the old or the new file.
func TestCutWrites(t *testing.T) {
	old, next := homeFile(5), File{Host: me, State: StateSealing, Token: 6, Layout: LayoutSubvol, FinalID: "f1"}
	for _, withThird := range []bool{false, true} {
		for _, setupKind := range []string{"both whole", "copy 2 stale", "copy 1 torn", "first file"} {
			name := fmt.Sprintf("%s third=%v", setupKind, withThird)
			t.Run(name, func(t *testing.T) {
				setup := func() *MemFS {
					m := NewMemFS()
					switch setupKind {
					case "both whole":
						seed(m, old, 4)
					case "copy 2 stale":
						m.Put(testPaths().Root1, mustEncode(t, old, 4))
						m.Put(testPaths().Root2, mustEncode(t, homeFile(4), 3))
					case "copy 1 torn":
						b := mustEncode(t, old, 4)
						m.Put(testPaths().Root1, b[:len(b)/2])
						m.Put(testPaths().Root2, b)
					}
					if withThird {
						m.Put(probeThird, mustEncode(t, old, 4))
					}
					return m
				}
				var oldFile *File
				if setupKind != "first file" {
					o := old
					if setupKind == "copy 2 stale" {
						// the reader takes the higher sequence number: copy 1
					}
					oldFile = &o
				}
				op := func(s *Store) error {
					_, err := s.writeNow(tl, next, WriteOpts{CreateState: withThird})
					return err
				}
				failureSweep(t, setup, op, func(t *testing.T, name string, post *MemFS, finished bool) {
					r := newStoreWith(post, probeThird).Read()
					switch r.Condition {
					case Readable:
						switch {
						case r.H.State == next.State && r.H.Token == next.Token && r.H.FinalID == next.FinalID:
						case oldFile != nil && r.H.State == oldFile.State && r.H.Token == oldFile.Token:
						default:
							t.Fatalf("%s: a third file: %+v", name, *r.H)
						}
						if finished && (r.H.State != next.State) {
							t.Fatalf("%s: the write finished and the reader does not see it", name)
						}
					case Absent:
						if oldFile != nil {
							t.Fatalf("%s: both copies are gone", name)
						}
					default:
						t.Fatalf("%s: reader says %s (copies %s %s %s)", name, r.Condition, r.Copies[0].State, r.Copies[1].State, r.Copies[2].State)
					}
					if r.Condition == Readable {
						for i := 0; i < 2; i++ {
							if r.Copies[i].State == CopyTorn {
								// allowed only for the pre-planted torn copy that this cut left alone
								if setupKind != "copy 1 torn" {
									t.Fatalf("%s: copy %d torn after a cut write", name, i+1)
								}
							}
						}
					}
				})
			})
		}
	}
}

// TestCutThenNextWriteRepairs: whatever a cut left, the next write makes both root copies whole and equal.
func TestCutThenNextWriteRepairs(t *testing.T) {
	old, next := homeFile(5), File{Host: me, State: StateSealing, Token: 6, Layout: LayoutSubvol}
	setup := func() *MemFS { m := NewMemFS(); seed(m, old, 4); return m }
	op := func(s *Store) error { _, err := s.writeNow(tl, next, WriteOpts{}); return err }
	failureSweep(t, setup, op, func(t *testing.T, name string, post *MemFS, finished bool) {
		s := newStoreWith(post, "")
		r := s.Read()
		if r.Condition != Readable {
			t.Fatalf("%s: %s", name, r.Condition)
		}
		after := File{Host: me, State: StateSealed, Token: 6, Layout: LayoutSubvol}
		if r.H.State == StateHome {
			// the cut write did not land: the operation reruns from the old state
			after = File{Host: me, State: StateSealing, Token: 6, Layout: LayoutSubvol}
		}
		rr, err := s.writeNow(tl, after, WriteOpts{})
		if err != nil {
			t.Fatalf("%s: next write: %v", name, err)
		}
		if !rr.Healthy() || rr.Copies[0].Seq != rr.Copies[1].Seq || rr.H.State != after.State {
			t.Fatalf("%s: not healed: %+v", name, rr.Copies)
		}
	})
}

// TestWriteOrder is failure 3, read from the operation log.
func TestWriteOrder(t *testing.T) {
	m := NewMemFS()
	seed(m, homeFile(1), 1)
	m.Put(probeThird, mustEncode(t, homeFile(1), 1))
	m.Log = nil
	s := newStoreWith(m, probeThird)
	if _, err := s.writeNow(tl, File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}, WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"create .handoff-1.json.tmp", "write", "fsync", "rename .handoff-1.json.tmp handoff-1.json", "fsync-dir",
		"create .handoff-2.json.tmp", "write", "fsync", "rename .handoff-2.json.tmp handoff-2.json", "fsync-dir",
		"create ..choir-handoff.json.tmp", "write", "fsync", "rename ..choir-handoff.json.tmp .choir-handoff.json", "fsync-dir",
	}
	if strings.Join(m.Log, "|") != strings.Join(want, "|") {
		t.Fatalf("operation order:\n got %q\nwant %q", m.Log, want)
	}
	// without a copy inside the state and without CreateState, none is made
	m2 := NewMemFS()
	seed(m2, homeFile(1), 1)
	if _, err := newStoreWith(m2, probeThird).writeNow(tl, File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}, WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := m2.Get(probeThird); ok {
		t.Fatal("a copy inside the state was made without CreateState")
	}
	if _, err := newStoreWith(m2, probeThird).writeNow(tl, File{Host: me, State: StateSealed, Token: 2, Layout: LayoutSubvol}, WriteOpts{CreateState: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := m2.Get(probeThird); !ok {
		t.Fatal("CreateState made no copy inside the state")
	}
}

// A mutant writer that skips the file fsync is caught by the sweep: the test is not vacuous.
type noFsyncFS struct{ *MemFS }

func (n noFsyncFS) OpenTemp(name string, perm os.FileMode) (WriteFile, error) {
	f, err := n.MemFS.OpenTemp(name, perm)
	if err != nil {
		return nil, err
	}
	return skipSync{f}, nil
}

type skipSync struct{ WriteFile }

func (skipSync) Sync() error { return nil }

func TestSweepCatchesMissingFsync(t *testing.T) {
	m := NewMemFS()
	seed(m, homeFile(1), 1)
	s := &Store{FS: noFsyncFS{m}, P: testPaths(), Me: me, LockFile: tlPath}
	// directory entries durable, bytes not: the renamed copy can be torn
	torn := false
	for k := 0; k < 20 && !torn; k++ {
		m := NewMemFS()
		seed(m, homeFile(1), 1)
		m.FailAt(k)
		s = &Store{FS: noFsyncFS{m}, P: testPaths(), Me: me, LockFile: tlPath}
		s.writeNow(tl, File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}, WriteOpts{})
		for tear := 0; tear <= m.Unsynced(); tear++ {
			post := m.Crash(CrashMode{EntriesVolatile: true, Tear: tear})
			if r := (&Store{FS: post, P: testPaths(), Me: me, LockFile: tlPath}).Read(); r.Copies[0].State == CopyTorn || r.Copies[1].State == CopyTorn {
				torn = true
			}
		}
	}
	if !torn {
		t.Fatal("the sweep did not catch a writer that never fsyncs its file")
	}
}

// TestReaderRules is failure 4.
func TestReaderRules(t *testing.T) {
	a, b := homeFile(5), File{Host: me, State: StateSealing, Token: 6, Layout: LayoutSubvol}
	ea4, eb5 := mustEncode(t, a, 4), mustEncode(t, b, 5)
	torn := func(d []byte) []byte { return d[:len(d)/2] }
	other := mustEncode(t, File{Host: "node-a", State: StateSite, Token: 0}, 9)
	future := encodeFormat(t, a, 4, 9)
	cases := []struct {
		name   string
		c1, c2 []byte
		want   Condition
		state  State
		seq    uint64
	}{
		{"both whole equal", ea4, ea4, Readable, StateHome, 4},
		{"copy 2 ahead", ea4, eb5, Readable, StateSealing, 5},
		{"copy 1 ahead", eb5, ea4, Readable, StateSealing, 5},
		{"copy 1 torn", torn(eb5), ea4, Readable, StateHome, 4},
		{"copy 2 torn", eb5, torn(ea4), Readable, StateSealing, 5},
		{"copy 1 absent", nil, eb5, Readable, StateSealing, 5},
		{"copy 2 absent", ea4, nil, Readable, StateHome, 4},
		{"both torn", torn(ea4), torn(eb5), Torn, "", 0},
		{"one torn one absent", torn(ea4), nil, Torn, "", 0},
		{"both absent", nil, nil, Absent, "", 0},
		{"one empty file", []byte{}, ea4, Readable, StateHome, 4},
		{"two sequence numbers equal, bodies differ", mustEncode(t, a, 4), mustEncode(t, File{Host: me, State: StateHome, Token: 5, Layout: LayoutDirs}, 4), Conflict, "", 0},
		{"foreign", ea4, other, Foreign, "", 0},
		{"foreign alone", other, nil, Foreign, "", 0},
		{"another format", future, ea4, Unsupported, "", 0},
	}
	for _, c := range cases {
		m := NewMemFS()
		if c.c1 != nil {
			m.Put(testPaths().Root1, c.c1)
		}
		if c.c2 != nil {
			m.Put(testPaths().Root2, c.c2)
		}
		r := newStore(m).Read()
		if r.Condition != c.want {
			t.Errorf("%s: condition %s, want %s", c.name, r.Condition, c.want)
			continue
		}
		if c.want == Readable && (r.H.State != c.state || r.Seq != c.seq) {
			t.Errorf("%s: read %s at %d, want %s at %d", c.name, r.H.State, r.Seq, c.state, c.seq)
		}
		if c.want != Readable && r.H != nil {
			t.Errorf("%s: H is set though the condition is %s", c.name, r.Condition)
		}
	}
	// the copy inside the state is reported and never taken
	m := NewMemFS()
	m.Put(testPaths().Root1, ea4)
	m.Put(testPaths().Root2, ea4)
	m.Put(probeThird, eb5)
	r := newStoreWith(m, probeThird).Read()
	if r.Condition != Readable || r.H.State != StateHome || r.Copies[2].State != CopyWhole || r.Healthy() {
		t.Errorf("a newer copy inside the state was taken or hid: %+v %v", r.Copies[2], r.Healthy())
	}
	m.Put(probeThird, ea4)
	if r := newStoreWith(m, probeThird).Read(); !r.Healthy() {
		t.Errorf("a matching copy inside the state is not healthy")
	}
	m.Put(probeThird, torn(ea4))
	if r := newStoreWith(m, probeThird).Read(); r.Healthy() || r.Condition != Readable {
		t.Errorf("a torn copy inside the state: healthy=%v condition=%s", r.Healthy(), r.Condition)
	}
}

// TestWriteRefusesWhatItCannotRead: the owner's repairs, not ours.
func TestWriteRefusesWhatItCannotRead(t *testing.T) {
	a := homeFile(5)
	next := File{Host: me, State: StateSealing, Token: 6, Layout: LayoutSubvol}
	other := mustEncode(t, File{Host: "node-a", State: StateSite}, 9)
	for name, setup := range map[string]func(*MemFS){
		"foreign": func(m *MemFS) { m.Put(testPaths().Root1, other); m.Put(testPaths().Root2, other) },
		"conflict": func(m *MemFS) {
			m.Put(testPaths().Root1, mustEncode(t, a, 4))
			m.Put(testPaths().Root2, mustEncode(t, File{Host: me, State: StateHome, Token: 5, Layout: LayoutDirs}, 4))
		},
		"future": func(m *MemFS) {
			b := encodeFormat(t, a, 4, 9)
			m.Put(testPaths().Root1, b)
			m.Put(testPaths().Root2, b)
		},
	} {
		m := NewMemFS()
		setup(m)
		before := m.Names()
		_, err := newStore(m).writeNow(tl, next, WriteOpts{})
		if RefusalReason(err) == "" || m.Ops() != 0 || strings.Join(before, ",") != strings.Join(m.Names(), ",") {
			t.Errorf("%s: err=%v ops=%d", name, err, m.Ops())
		}
	}
	if _, err := newStore(NewMemFS()).writeNow(tl, File{Host: "node-a", State: StateSite}, WriteOpts{}); RefusalReason(err) != ReasonForeign {
		t.Errorf("a file for another host was written: %v", err)
	}
}

// liar returns altered bytes for one path: the read-back must notice.
type liarFS struct {
	*MemFS
	path string
	mode string
}

func (l liarFS) ReadFile(name string) ([]byte, error) {
	b, err := l.MemFS.ReadFile(name)
	if err != nil || name != l.path {
		return b, err
	}
	switch l.mode {
	case "short":
		return b[:len(b)-5], nil
	case "flip":
		b[len(b)/2] ^= 1
	}
	return b, nil
}

// shortWriter accepts fewer bytes than it was given without an error.
type shortFS struct{ *MemFS }

func (s shortFS) OpenTemp(name string, perm os.FileMode) (WriteFile, error) {
	f, err := s.MemFS.OpenTemp(name, perm)
	return shortFile{f}, err
}

type shortFile struct{ WriteFile }

func (s shortFile) Write(p []byte) (int, error) { return s.WriteFile.Write(p[:len(p)-1]) }

func TestReadBackCatchesLies(t *testing.T) {
	next := File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}
	for _, path := range []string{testPaths().Root1, testPaths().Root2, probeThird} {
		for _, mode := range []string{"short", "flip"} {
			m := NewMemFS()
			seed(m, homeFile(1), 1)
			m.Put(probeThird, mustEncode(t, homeFile(1), 1))
			s := &Store{FS: liarFS{m, path, mode}, P: Paths{Root1: testPaths().Root1, Root2: testPaths().Root2, State: probeThird}, Me: me, LockFile: tlPath}
			_, err := s.writeNow(tl, next, WriteOpts{})
			var we *WriteError
			if !errors.As(err, &we) || !we.Durable || !strings.Contains(we.Step, "read back") {
				t.Errorf("%s %s: %v", filepath.Base(path), mode, err)
			}
		}
	}
	m := NewMemFS()
	seed(m, homeFile(1), 1)
	_, err := (&Store{FS: shortFS{m}, P: testPaths(), Me: me, LockFile: tlPath}).writeNow(tl, next, WriteOpts{})
	var we *WriteError
	if !errors.As(err, &we) || we.Durable {
		t.Errorf("a short write: %v", err)
	}
}

func TestKeepTornAside(t *testing.T) {
	m := NewMemFS()
	good := mustEncode(t, homeFile(1), 1)
	m.Put(testPaths().Root1, good[:10])
	m.Put(testPaths().Root2, good[:20])
	s := newStore(m)
	r := s.Read()
	if r.Condition != Torn {
		t.Fatal(r.Condition)
	}
	made, err := s.KeepTornAside(r)
	if err != nil || !made {
		t.Fatalf("%v %v", made, err)
	}
	names := strings.Join(m.Names(), " ")
	// the torn originals stay until the write that replaces them (so their first bytes still show their sequence)
	if !strings.Contains(names, "/role/handoff-1.json ") && !strings.HasSuffix(names, "/role/handoff-1.json") && !strings.Contains(names, "/role/handoff-1.json /") {
		t.Fatalf("the torn original is gone: %s", names)
	}
	if !strings.Contains(names, "handoff-1.json.torn-") || !strings.Contains(names, "handoff-2.json.torn-") {
		t.Fatalf("after: %s", names)
	}
	// again: the same evidence is not kept twice
	n0 := len(m.Names())
	if made, err := s.KeepTornAside(s.Read()); err != nil || made || len(m.Names()) != n0 {
		t.Fatalf("kept twice: %v %v", made, err)
	}
	// a whole copy is never kept aside
	m2 := NewMemFS()
	m2.Put(testPaths().Root1, good)
	m2.Put(testPaths().Root2, good[:20])
	s2 := newStore(m2)
	if _, err := s2.KeepTornAside(s2.Read()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(m2.Names(), " "), "handoff-1.json.torn-") {
		t.Fatal("a whole copy was kept aside")
	}
}

func writeFile(t testing.TB, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeNow is a write of a caller that has just read the file under the lock: derived from what it reads.
func (s *Store) writeNow(lock *Lock, h File, opts WriteOpts) (*Reading, error) {
	return s.Write(lock, Derived{File: h, Pred: s.Read().Pred()}, opts)
}
