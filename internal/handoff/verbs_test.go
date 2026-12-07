//go:build unix

package handoff

// Tests for seat 1's notes on 66fc8dc75 (each seen to fail before its fix).

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// note 4 and seat 2's blocking: no write of a file derived from a stale read. A holds home(5); B's seal is accepted
// to sealed(6) at sequence 7; A's s0 must be refused by Write, not written at sequence 8.
func TestWriteRefusesAFileDerivedFromAStaleRead(t *testing.T) {
	m := NewMemFS()
	s := newStore(m)
	home5 := File{Host: me, State: StateHome, Token: 5, Layout: LayoutSubvol}
	seedAt(t, m, home5, 4)
	rA := s.Read() // caller A reads home(5) at sequence 4
	// caller B: seal s0 then s8, accepted
	rB := s.Read()
	d1, err := rB.Advance(me, OpSeal, "s0", StateSealing, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rB, err = s.Write(tl, d1, WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	d2, err := rB.Advance(me, OpSeal, "s8", StateSealed, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Write(tl, d2, WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	if r := s.Read(); r.Seq != 6 || r.H.State != StateSealed || r.H.Token != 6 {
		t.Fatalf("B's seal: %+v at %d", r.H, r.Seq)
	}
	// A derives its own s0 from the home(5) it read, and submits it
	dA, err := rA.Advance(me, OpSeal, "s0", StateSealing, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(m)
	ops := m.Ops()
	if _, err := s.Write(tl, dA, WriteOpts{}); RefusalReason(err) != ReasonStaleRead || m.Ops() != ops || snapshot(m) != before {
		t.Fatalf("A's stale write: %v", err)
	}
	if r := s.Read(); r.H.State != StateSealed || r.Seq != 6 {
		t.Fatalf("the file changed: %+v at %d", r.H, r.Seq)
	}
	// a predecessor with the right sequence and another state or token is refused too
	cur := s.Read()
	for name, p := range map[string]Predecessor{
		"another state": {Present: true, Seq: cur.Seq, State: StateHome, Token: cur.H.Token},
		"another token": {Present: true, Seq: cur.Seq, State: cur.H.State, Token: 1},
		"none":          {},
	} {
		d := Derived{File: File{Host: me, State: StateRestoring, Token: 6, Layout: LayoutSubvol}, Pred: p}
		if _, err := s.Write(tl, d, WriteOpts{}); RefusalReason(err) != ReasonStaleRead {
			t.Errorf("%s: %v", name, err)
		}
	}
	// derived from no file, over copies that are absent: accepted; over a readable file: refused
	if _, err := newStore(NewMemFS()).Write(tl, Fresh(homeFile(1)), WriteOpts{}); err != nil {
		t.Errorf("a first file: %v", err)
	}
	if _, err := s.Write(tl, Fresh(homeFile(1)), WriteOpts{}); RefusalReason(err) != ReasonStaleRead {
		t.Errorf("a fresh file over a readable one: %v", err)
	}
}

// seedAt writes both root copies of f at sequence seq.
func seedAt(t *testing.T, m *MemFS, f File, seq uint64) {
	t.Helper()
	seed(m, f, seq)
}

// note 2 and 1: the asides are made before the write and the evidence survives a cut between them.
func TestARestoreCutAfterTheAsidesStillSeesTheTornSequence(t *testing.T) {
	setup := func() *MemFS {
		m := NewMemFS()
		b := mustEncode(t, homeFile(1), 1)
		hint := strings.Replace(string(b), `"sequence":1`, `"sequence":900`, 1)
		m.Put(testPaths().Root1, []byte(hint[:len(hint)/2]))
		m.Put(probeThird, mustEncode(t, relaidCopy(), 9))
		return m
	}
	// uncut: refused as stale
	if _, err := RestoreHandoff(restoreStore(setup()), tl, okRestoreFacts()); RefusalReason(err) != ReasonStaleSeq {
		t.Fatalf("uncut: %v", err)
	}
	// cut anywhere in a restore that is accepted, then a later fault replaces the copy inside the state by an older one
	// (sequence 3, below the torn root's 4): the rerun must still refuse it, whatever the cut left
	setupLow := func() *MemFS {
		m := NewMemFS()
		b := mustEncode(t, homeFile(1), 1)
		hint := strings.Replace(string(b), `"sequence":1`, `"sequence":4`, 1)
		m.Put(testPaths().Root1, []byte(hint[:len(hint)/2]))
		m.Put(testPaths().Root2, []byte("{")) // a torn copy of unknown sequence
		m.Put(probeThird, mustEncode(t, relaidCopy(), 9))
		return m
	}
	op := func(s *Store) error { _, err := RestoreHandoff(s, tl, okRestoreFacts()); return err }
	failureSweep(t, setupLow, op, func(t *testing.T, name string, post *MemFS, finished bool) {
		if r := restoreStore(post).Read(); r.Condition == Readable {
			return // the write landed: a readable file is not repaired over
		}
		post.Put(probeThird, mustEncode(t, relaidCopy(), 3))
		if _, err := RestoreHandoff(restoreStore(post), tl, okRestoreFacts()); RefusalReason(err) != ReasonStaleSeq && RefusalReason(err) != ReasonOwnerRepair {
			t.Fatalf("%s: an older copy was accepted after a cut between the asides and the write: %v", name, err)
		}
	})
}

func TestAFailureAfterAnAsideIsDurable(t *testing.T) {
	m := NewMemFS()
	b := mustEncode(t, homeFile(1), 1)
	m.Put(testPaths().Root1, b[:10])
	// the aside is made (create, write, fsync, rename, dir sync = 5 operations), then the write's first operation dies
	m.FailAt(5)
	_, err := InitHome(newStore(m), tl, okFacts(), 3)
	var we *WriteError
	if !errors.As(err, &we) || !we.Durable {
		t.Fatalf("a failure after an aside was made must say durable: %v", err)
	}
}

// note 3: status never takes the exclusive lock.
func TestLockHeldNeverMakesTheWrappersFlockRefuse(t *testing.T) {
	fl, err := exec.LookPath("flock")
	if err != nil {
		t.Skip("no flock(1) on this host")
	}
	// one lock file per attempt, so that a lag in releasing the previous attempt's lock cannot look like a refusal
	dir := t.TempDir()
	var paths []string
	for i := 0; i < 300; i++ {
		p := filepath.Join(dir, "gate"+strconv.Itoa(i)+".lock")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	path := paths[0]
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				for _, p := range paths {
					LockHeld(p)
				}
			}
		}
	}()
	busy := 0
	for _, p := range paths {
		// -E 77: a refusal for a held lock is exit 77, told apart from any other failure to run (a loaded host)
		if err := exec.Command(fl, "-x", "-n", "-E", "77", p, "true").Run(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 77 {
				busy++
			}
		}
	}
	close(stop)
	<-done
	if busy != 0 {
		t.Fatalf("the wrapper's flock -x -n was refused %d times of 300 while only status was probing", busy)
	}
	// and it still sees a held lock where it can tell
	l, err := AcquireLock(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	held, err := LockHeld(path)
	if held && err != nil || (err != nil && !errors.Is(err, ErrLockUnknown)) {
		t.Fatalf("%v %v", held, err)
	}
}

func TestProcLocksParser(t *testing.T) {
	fix := "1: FLOCK  ADVISORY  WRITE 4242 08:01:131077 0 EOF\n2: POSIX  ADVISORY  READ  17 08:01:99 0 EOF\n3: FLOCK  ADVISORY  READ 18 08:01:555 0 EOF\n"
	if !procLocksHolds(fix, 131077) {
		t.Error("an exclusive flock on the inode was missed")
	}
	if procLocksHolds(fix, 99) || procLocksHolds(fix, 7) {
		t.Error("a POSIX lock or another inode was counted")
	}
	if !procLocksHolds(fix, 555) {
		t.Error("a shared flock holds the lock against an exclusive taker")
	}
}

// note 6: a path that is not a subvolume root is not W.
func TestStateMountNeedsSubvolumeRoots(t *testing.T) {
	mi := "40 36 0:40 /choir-state /var/lib/choir-state rw - btrfs /dev/sda rw\n"
	f := &SystemFacts{WPath: "/top/choir-state", StatePlace: "/var/lib/choir-state", mountInfoText: mi,
		infoFn:   func(string) (SubvolInfo, error) { return SubvolInfo{UUID: "u"}, nil },
		subvolFn: func(p string) (bool, error) { return p != "/var/lib/choir-state", nil }}
	if _, err := f.StateMount(); err == nil {
		t.Fatal("a plain directory at the state's place gave its containing subvolume's identity")
	}
	f.subvolFn = func(p string) (bool, error) { return p != "/top/choir-state", nil }
	if _, err := f.StateMount(); err == nil {
		t.Fatal("a plain directory at w_path gave its containing subvolume's identity")
	}
	f.subvolFn = func(p string) (bool, error) { return true, nil }
	m, err := f.StateMount()
	if err != nil || m.Place != "/var/lib/choir-state" || m.WUUID != "u" || !m.MountRW {
		t.Fatalf("%+v %v", m, err)
	}
}

// seat 2: sequence 0 and the maximum are not whole; the restore's plus one cannot wrap.
func TestDecodeRejectsSequenceZeroAndMax(t *testing.T) {
	f := homeFile(1)
	for _, seq := range []uint64{0, ^uint64(0)} {
		b, err := Encode(f, seq)
		if err == nil {
			if _, _, st, _ := Decode(b); st == CopyWhole {
				t.Errorf("sequence %d decoded as whole", seq)
			}
		}
	}
	if _, _, st, _ := Decode(mustEncode(t, f, 1)); st != CopyWhole {
		t.Error("sequence 1 is not whole")
	}
	if _, _, st, _ := Decode(mustEncode(t, f, ^uint64(0)-1)); st != CopyWhole {
		t.Error("the largest allowed sequence is not whole")
	}
	// a write that would need the maximum is refused
	m := NewMemFS()
	seed(m, f, ^uint64(0)-1)
	if _, err := newStore(m).writeNow(tl, File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}, WriteOpts{}); RefusalReason(err) != ReasonInvalidFile {
		t.Errorf("a write past the largest sequence: %v", err)
	}
}

// seat 2: the lock proof names the lock file, and a closed or copied lock value is not held.
func TestWriteNeedsTheLockFileOfThisHost(t *testing.T) {
	m := NewMemFS()
	seed(m, homeFile(1), 1)
	next := File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}
	s := newStore(m)
	d := Derived{File: next, Pred: s.Read().Pred()}
	other, err := AcquireLock(filepath.Join(t.TempDir(), "other.lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := s.Write(other, d, WriteOpts{}); RefusalReason(err) != ReasonNoLock {
		t.Errorf("a lock on some other file: %v", err)
	}
	copied := *tl
	if _, err := s.Write(&copied, d, WriteOpts{}); RefusalReason(err) != ReasonNoLock {
		t.Errorf("a copied lock value: %v", err)
	}
	if _, err := s.Write(tl, d, WriteOpts{}); err != nil {
		t.Errorf("the lock file of this store: %v", err)
	}
}

// seat 2: the temporary file is created exclusively and without following; a crash leftover that is a regular
// file of ours is removed; a link or a directory in its place is refused.
func TestTempFileIsNotFollowedAndLeftoversAreHandled(t *testing.T) {
	dir := t.TempDir()
	s := &Store{FS: OSFS{}, P: RolePaths(dir), Me: me, LockFile: tlPath}
	tmp := filepath.Join(dir, "."+Copy1Name+".tmp")
	// a crash leftover
	if err := os.WriteFile(tmp, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writeNow(tl, homeFile(1), WriteOpts{}); err != nil {
		t.Fatalf("a regular leftover: %v", err)
	}
	// a planted link
	target := filepath.Join(dir, "victim")
	if err := os.WriteFile(target, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, tmp); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writeNow(tl, File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}, WriteOpts{}); err == nil {
		t.Fatal("a write went on over a symlink at the temporary name")
	}
	if b, _ := os.ReadFile(target); string(b) != "precious" {
		t.Fatalf("the link's target was written: %q", b)
	}
	if r := s.Read(); r.Condition != Readable || r.H.State != StateHome {
		t.Fatalf("the refused write changed the file: %s", r.Condition)
	}
}

// seat 2: the torn-sequence hint is the header's, not a match inside a record payload.
func TestTornHintReadsTheHeaderOnly(t *testing.T) {
	if n := tornSequence([]byte(`{"format":1,"sequence":41,"body":{"host":"x","records":{"a":"\"sequence\":999"`)); n != 41 {
		t.Errorf("hint %d, want 41", n)
	}
	if n := tornSequence([]byte(`{"format":1,"body":{"records":{"a":{"sequence":999}}}`)); n != 0 {
		t.Errorf("hint %d from a payload, want 0", n)
	}
	if n := tornSequence([]byte(`garbage {"format":1,"sequence":7`)); n != 0 {
		t.Errorf("hint %d from a non-header, want 0", n)
	}
}
