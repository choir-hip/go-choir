//go:build unix

package handoff

// Round 3: seat 2's blocking point (an unreadable torn copy) and seat 1's tightenings. Each seen to fail first.

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A CopyTorn with no bytes is reachable: any read error other than "does not exist" (a link, a loose mode, a
// directory, a foreign owner) leaves the copy torn and its bytes unread. The repairs refuse rather than replace it.
func TestAnUnreadableTornCopyIsNotReplacedByARepair(t *testing.T) {
	for name, plant := range map[string]func(dir string){
		"a symlink": func(dir string) {
			os.WriteFile(filepath.Join(dir, "elsewhere"), []byte("x"), 0o644)
			os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, Copy1Name))
		},
		"a loose mode": func(dir string) {
			os.WriteFile(filepath.Join(dir, Copy1Name), mustEncode(t, homeFile(1), 1), 0o666)
			os.Chmod(filepath.Join(dir, Copy1Name), 0o666)
		},
		"a directory": func(dir string) { os.Mkdir(filepath.Join(dir, Copy1Name), 0o755) },
	} {
		dir := t.TempDir()
		plant(dir)
		s := &Store{FS: OSFS{}, P: RolePaths(dir), Me: me, LockFile: tlPath}
		if r := s.Read(); r.Copies[0].State != CopyTorn || r.Copies[0].raw != nil {
			t.Fatalf("%s: the premise: %s raw=%v", name, r.Copies[0].State, r.Copies[0].raw != nil)
		}
		before := listDir(t, dir)
		_, err := InitHome(s, tl, okFacts(), 3)
		if RefusalReason(err) != ReasonUnreadable {
			t.Errorf("%s: init-home: %v", name, err)
		}
		if listDir(t, dir) != before {
			t.Errorf("%s: a refused init-home changed the directory:\n%s\n%s", name, before, listDir(t, dir))
		}
	}
}

func listDir(t *testing.T, dir string) string {
	ents, _ := os.ReadDir(dir)
	var n []string
	for _, e := range ents {
		fi, _ := os.Lstat(filepath.Join(dir, e.Name()))
		n = append(n, e.Name()+":"+fi.Mode().String())
	}
	return strings.Join(n, ",")
}

func TestFinishNeedsEvidenceThatM15Began(t *testing.T) {
	e := newVerbEnv(t)
	e.relaid()
	if _, err := Finish(e.s, tl, e.f); RefusalReason(err) != ReasonIncomplete {
		t.Fatalf("finish with no snapshot id of m15: %v", err)
	}
}

func TestPendingIsNotOverwrittenBeforeItsAcknowledgement(t *testing.T) {
	e := newVerbEnv(t)
	e.relaid()
	if err := e.set("pending", `"d1"`); err != nil {
		t.Fatal(err)
	}
	if err := e.set("pending", `"d2"`); RefusalReason(err) != ReasonBadValue {
		t.Fatalf("a different pending digest over an unacknowledged one: %v", err)
	}
	if err := e.set("pending", `"d1"`); err != nil {
		t.Fatalf("the same digest again: %v", err)
	}
	e.set("ack", `"d1"`)
	if err := e.set("pending", `"d2"`); err != nil {
		t.Fatalf("a new digest after the acknowledgement: %v", err)
	}
}

func TestRecordedFieldsAreNotChanged(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	for _, c := range []struct{ field, a, b string }{{"S0", `"aaaaaaaa-0000-4000-8000-000000000001"`, `"aaaaaaaa-0000-4000-8000-000000000002"`}, {"B", `"bbbbbbbb-0000-4000-8000-000000000001"`, `"bbbbbbbb-0000-4000-8000-000000000002"`}, {"keys", `{"k":"1"}`, `{"k":"2"}`}, {"W", `"0a0a0a0a-0000-4000-8000-00000000000a"`, `"0a0a0a0a-0000-4000-8000-00000000000c"`}} {
		if err := e.set(c.field, c.a); err != nil {
			t.Fatal(c.field, err)
		}
		if err := e.set(c.field, c.a); err != nil {
			t.Errorf("%s again: %v", c.field, err)
		}
		if err := e.set(c.field, c.b); RefusalReason(err) != ReasonBadValue {
			t.Errorf("%s changed: %v", c.field, err)
		}
	}
}

func TestClaimRefusesAnUnreadableExistingClaim(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`)
	os.WriteFile(filepath.Join(e.state, ClaimFileName), []byte("not json"), 0o644)
	if err := WriteClaim(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonClaim {
		t.Fatalf("an unparsable claim was replaced: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.state, ClaimFileName)); string(b) != "not json" {
		t.Fatal("the claim file was changed")
	}
}

func TestThirdCopyNeedsTheClaim(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	e.set("W", `"0a0a0a0a-0000-4000-8000-00000000000a"`)
	if err := WriteThirdCopy(e.s, tl, e.f, e.state); RefusalReason(err) != ReasonClaim {
		t.Fatalf("a third copy with no claim in W: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.state, StateCopyName)); err == nil {
		t.Fatal("it wrote")
	}
}

func TestPruneBeforeFinishIsRefused(t *testing.T) {
	e := newVerbEnv(t)
	e.relaid()
	if _, err := Prune(e.s, tl, e.f); err == nil {
		t.Fatal("prune in relaid")
	}
	if e.file().State != StateRelaid {
		t.Fatal("the file changed")
	}
}

// the verbs that rewrite the copy inside W refuse without it, rather than skip it silently
func TestWritesAfterM9NeedTheStateDirectory(t *testing.T) {
	e := newVerbEnv(t)
	e.relaid() // the store names the state directory from the settle on
	e.s.P.State = ""
	// the store names no state directory
	if err := e.set("extra_snaps", `["s3"]`); RefusalReason(err) != ReasonNoStateDir {
		t.Fatalf("set extra_snaps with no state directory: %v", err)
	}
	// it names one, but the copy was never made there
	e2 := newVerbEnv(t)
	e2.relaid()
	os.Remove(e2.third())
	if err := e2.set("extra_snaps", `["s3"]`); RefusalReason(err) != ReasonNoStateCopy {
		t.Fatalf("set extra_snaps with no copy in W: %v", err)
	}
	// with both, it is written
	e.s.P.State = filepath.Join(e.state, StateCopyName)
	if err := e.set("extra_snaps", `["s3"]`); err != nil {
		t.Fatal(err)
	}
	// unmove does not need W: after a reboot nothing is mounted
	e3 := newVerbEnv(t)
	e3.moving()
	if _, err := UnmoveBegin(e3.s, tl, e3.f); err != nil {
		t.Fatalf("unmove-begin without a state directory: %v", err)
	}
}

func TestStateMountRefusesAPlainDirectoryWithTheRealReaders(t *testing.T) {
	dir := t.TempDir()
	f := &SystemFacts{WPath: dir, StatePlace: dir, MountInfo: "/nonexistent"}
	if m, err := f.StateMount(); err == nil && m.WUUID != "" {
		t.Fatalf("a plain directory is W: %+v", m)
	}
	if _, err := f.SubvolAt(dir); err == nil {
		t.Fatal("a plain directory is a subvolume root")
	}
}

func TestLockDescriptorIsComparedWithTheProbe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gate.lock")
	l, err := AcquireLock(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	fd, _ := syscall.Dup(int(l.f.Fd())) // the caller's inherited descriptor
	defer syscall.Close(fd)
	if got, err := LockFromDescriptor(fd, path); err != nil {
		t.Fatalf("the held descriptor: %v", err)
	} else {
		_ = got
	}
	// the path is replaced by another file: the descriptor is no longer the lock file
	os.Rename(path, path+".old")
	os.WriteFile(path, nil, 0o600)
	if _, err := LockFromDescriptor(fd, path); RefusalReason(err) != ReasonLockFD {
		t.Fatalf("a replaced lock file: %v", err)
	}
}

// the same refusal in restore-handoff: the copy inside the state is whole and every other fact is good, and an
// unreadable torn root copy is still not replaced
func TestRestoreHandoffDoesNotReplaceAnUnreadableTornCopy(t *testing.T) {
	for name, plant := range map[string]func(dir string){
		"a symlink": func(dir string) {
			os.WriteFile(filepath.Join(dir, "elsewhere"), []byte("x"), 0o644)
			os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, Copy1Name))
		},
		"a loose mode": func(dir string) {
			os.WriteFile(filepath.Join(dir, Copy1Name), mustEncode(t, homeFile(1), 1), 0o666)
			os.Chmod(filepath.Join(dir, Copy1Name), 0o666)
		},
		"a directory": func(dir string) { os.Mkdir(filepath.Join(dir, Copy1Name), 0o755) },
	} {
		role, state := t.TempDir(), t.TempDir()
		plant(role)
		third := filepath.Join(state, StateCopyName)
		os.WriteFile(third, mustEncode(t, relaidCopy(), 9), 0o644)
		s := &Store{FS: OSFS{}, P: Paths{Root1: filepath.Join(role, Copy1Name), Root2: filepath.Join(role, Copy2Name), State: third}, Me: me, LockFile: tlPath}
		ff := okRestoreFacts()
		ff.mount.Place = state
		before := listDir(t, role)
		_, err := RestoreHandoff(s, tl, ff)
		if RefusalReason(err) != ReasonUnreadable {
			t.Errorf("%s: restore-handoff: %v", name, err)
		}
		if listDir(t, role) != before {
			t.Errorf("%s: a refused restore-handoff changed the directory:\n%s\n%s", name, before, listDir(t, role))
		}
	}
}
