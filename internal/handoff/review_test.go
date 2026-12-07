package handoff

// Tests written for the second seat's review of 25f903e4a (each seen to fail before its fix):
// B2 restore-handoff binds the state it reads to W; non-blocking 1 to 5.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreHandoffBindsTheStateToW(t *testing.T) {
	type tc struct {
		name  string
		facts func(*fakeFacts)
		setup func(*MemFS)
		store func(*Store)
		want  string
	}
	tornRootHint := func(seq string) func(*MemFS) {
		return func(m *MemFS) {
			b := mustEncode(t, homeFile(1), 1)
			hint := strings.Replace(string(b), `"sequence":1`, `"sequence":`+seq, 1)
			m.Put(testPaths().Root1, []byte(hint[:len(hint)/2]))
		}
	}
	cases := []tc{
		{"W is mounted nowhere", func(f *fakeFacts) { f.mount.Place = "" }, nil, nil, ReasonNotMounted},
		{"an older snapshot of W is mounted at the place", func(f *fakeFacts) { f.mount.MountedUUID = "old-snapshot"; f.mount.SubvolReadOnly = true }, nil, nil, ReasonNotW},
		{"a writable copy of W is mounted at the place", func(f *fakeFacts) { f.mount.MountedUUID = "writable-copy" }, nil, nil, ReasonNotW},
		{"the mount is read-only", func(f *fakeFacts) { f.mount.MountRW = false }, nil, nil, ReasonStateRO},
		{"the subvolume's read-only flag is set though the mount says rw", func(f *fakeFacts) { f.mount.SubvolReadOnly = true }, nil, nil, ReasonStateRO},
		{"the subvolume was received", func(f *fakeFacts) { f.mount.Received = true }, nil, nil, ReasonStateRO},
		{"the copy records another subvolume (a stale copy in a different W)", func(f *fakeFacts) { f.mount.MountedUUID, f.mount.WUUID = "other", "other" }, nil, nil, ReasonIdentity},
		{"the copy is read from a place that is not where W is mounted", nil, nil, func(s *Store) { s.P.State = "/elsewhere/" + StateCopyName }, ReasonNotW},
		{"a root copy proves a higher sequence", nil, tornRootHint("900"), nil, ReasonStaleSeq},
		{"the mount cannot be read", func(f *fakeFacts) { f.mountErr = errors.New("eio") }, nil, nil, ReasonFactUnknown},
	}
	for _, c := range cases {
		m := NewMemFS()
		m.Put(probeThird, mustEncode(t, relaidCopy(), 9))
		if c.setup != nil {
			c.setup(m)
		}
		ff := okRestoreFacts()
		if c.facts != nil {
			c.facts(ff)
		}
		s := restoreStore(m)
		if c.store != nil {
			c.store(s)
		}
		before := snapshot(m)
		_, err := RestoreHandoff(s, tl, ff)
		if RefusalReason(err) != c.want {
			t.Errorf("%s: %v, want reason %s", c.name, err, c.want)
		}
		if snapshot(m) != before || m.Ops() != 0 {
			t.Errorf("%s: the refused repair changed the disk", c.name)
		}
	}
	// the home copy records S, which is W's uuid after m17
	m := NewMemFS()
	m.Put(probeThird, mustEncode(t, File{Host: me, State: StateHome, Token: 4, Layout: LayoutSubvol, S: "w-uuid"}, 9))
	if _, err := RestoreHandoff(restoreStore(m), tl, okRestoreFacts()); err != nil {
		t.Errorf("a home copy that records S = W: %v", err)
	}
	// the sequence continues from the copy it restores from
	m = NewMemFS()
	m.Put(probeThird, mustEncode(t, relaidCopy(), 9))
	r, err := RestoreHandoff(restoreStore(m), tl, okRestoreFacts())
	if err != nil || r.Seq != 10 {
		t.Errorf("restored at sequence %v (%v), want 10", r.Seq, err)
	}
}

func TestOSFSDoesNotFollowSymlinksOrTrustLooseModes(t *testing.T) {
	dir := t.TempDir()
	s := &Store{FS: OSFS{}, P: RolePaths(dir), Me: me}
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, mustEncode(t, homeFile(9), 9), 0o644); err != nil {
		t.Fatal(err)
	}
	// a symlink at a copy's name is not read
	if err := os.Symlink(target, s.P.Root1); err != nil {
		t.Fatal(err)
	}
	if r := s.Read(); r.Copies[0].State == CopyWhole {
		t.Fatalf("a symlink at a copy path was followed")
	}
	// a symlink at the temporary name is not written through
	os.Remove(s.P.Root1)
	tmp := filepath.Join(dir, "."+Copy1Name+".tmp")
	if err := os.Symlink(target, tmp); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(target)
	if _, err := s.Write(tl, homeFile(1), WriteOpts{}); err != nil {
		t.Fatalf("write over a symlink at the temporary name: %v", err)
	}
	after, _ := os.ReadFile(target)
	if string(before) != string(after) {
		t.Fatal("a write went through a symlink at the temporary name")
	}
	if fi, err := os.Lstat(s.P.Root1); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("the copy is a symlink: %v", err)
	}
	// a copy writable by group or others is not trusted
	if err := os.Chmod(s.P.Root2, 0o666); err != nil {
		t.Fatal(err)
	}
	if r := s.Read(); r.Copies[1].State == CopyWhole || r.Condition != Readable {
		t.Fatalf("a world-writable copy was trusted: %s %s", r.Copies[1].State, r.Condition)
	}
}

func TestHealthyComparesTheCopyInsideTheStateByContentAndHost(t *testing.T) {
	m := NewMemFS()
	seed(m, homeFile(5), 4)
	same := mustEncode(t, homeFile(5), 4)
	m.Put(probeThird, same)
	if !newStoreWith(m, probeThird).Read().Healthy() {
		t.Fatal("an equal copy is not healthy")
	}
	for name, f := range map[string]File{
		"another token at the same sequence": homeFile(6),
		"another layout":                     {Host: me, State: StateHome, Token: 5, Layout: LayoutDirs},
		"another host":                       {Host: "node-a", State: StateHome, Token: 5, Layout: LayoutSubvol},
	} {
		m.Put(probeThird, mustEncode(t, f, 4))
		if r := newStoreWith(m, probeThird).Read(); r.Healthy() {
			t.Errorf("%s: healthy", name)
		}
	}
}

func TestRenameTornAsideIsDurableAndNeverOverwrites(t *testing.T) {
	m := NewMemFS()
	good := mustEncode(t, homeFile(1), 1)
	m.Put(testPaths().Root1, good[:10])
	m.Put(testPaths().Root2, good[:20])
	s := newStore(m)
	r := s.Read()
	// an aside name already taken is not overwritten
	var taken string
	for _, c := range r.Copies[:1] {
		taken = c.Path + ".torn-" + hashOf(c.raw)
	}
	m.Put(taken, []byte("evidence"))
	if err := s.RenameTornAside(r); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.Get(taken); string(b) != "evidence" {
		t.Fatalf("an existing aside file was overwritten: %q", b)
	}
	if n := strings.Count(snapshot(m), "handoff-1.json.torn-"); n != 2 {
		t.Fatalf("the torn copy was not kept beside the existing aside file: %s", snapshot(m))
	}
	// a cut after the first rename reports that something durable happened
	m2 := NewMemFS()
	m2.Put(testPaths().Root1, good[:10])
	m2.Put(testPaths().Root2, good[:20])
	m2.FailAt(2) // rename 1 done and its directory sync not
	s2 := newStore(m2)
	err := s2.RenameTornAside(s2.Read())
	var we *WriteError
	if !errors.As(err, &we) || !we.Durable {
		t.Fatalf("after a rename a failure must say durable: %v", err)
	}
}

func TestAnUnsupportedCopyInsideTheStateIsNeverRewritten(t *testing.T) {
	m := NewMemFS()
	seed(m, homeFile(1), 1)
	future := encodeFormat(t, homeFile(1), 1, 9)
	m.Put(probeThird, future)
	_, err := newStoreWith(m, probeThird).Write(tl, File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}, WriteOpts{})
	if RefusalReason(err) != ReasonUnsupported {
		t.Fatalf("%v", err)
	}
	if b, _ := m.Get(probeThird); string(b) != string(future) {
		t.Fatal("the newer-format copy was rewritten")
	}
}

func TestWriteNeedsTheHostLock(t *testing.T) {
	m := NewMemFS()
	seed(m, homeFile(1), 1)
	next := File{Host: me, State: StateSealing, Token: 2, Layout: LayoutSubvol}
	for name, l := range map[string]*Lock{"nil": nil, "released": closedLock(t)} {
		_, err := newStore(m).Write(l, next, WriteOpts{})
		if RefusalReason(err) != ReasonNoLock || m.Ops() != 0 {
			t.Errorf("%s lock: %v (ops %d)", name, err, m.Ops())
		}
	}
	if _, err := InitHome(newStore(NewMemFS()), nil, okFacts(), 1); RefusalReason(err) != ReasonNoLock {
		t.Errorf("init-home without the lock: %v", err)
	}
	if _, err := RestoreHandoff(restoreStore(NewMemFS()), nil, okRestoreFacts()); RefusalReason(err) != ReasonNoLock {
		t.Errorf("restore-handoff without the lock: %v", err)
	}
}

func closedLock(t *testing.T) *Lock {
	l, err := AcquireLock(filepath.Join(t.TempDir(), "x.lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	return l
}
