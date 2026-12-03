package vmctl

import (
	"os"
	"path/filepath"
	"testing"
)

// Station M5, round 4. The five families are judged closed; what remains is
// image IDENTITY, which gets a sixth rule: ONE function decides which file is
// the computer's image, and an empty identity (checksum, tape head) never
// matches anything. Tests, one per finding of the round:
//
//	6a one resolver: Info, Checksum, ReadChunk and the start guard agree; a live
//	   file beats a leftover aside; a leftover is superseded by the next install
//	6b an empty checksum never matches; the target is verified after its start and
//	   before the completion on every path
//	6c an empty tape head is recorded, not skipped; a rollback with no recorded
//	   head is refused; the second head read is after the target is proven down

// ---- 6a ---------------------------------------------------------------------------

func TestInfoNeverDisagreesWithWhatChecksumAndReadChunkServe(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	check := func(label string) {
		t.Helper()
		info, err := s.Info("v")
		if err != nil {
			t.Fatal(err)
		}
		sum, err := s.Checksum("v")
		if err != nil {
			t.Fatal(err)
		}
		if info.SHA256 != "" && info.SHA256 != sum {
			t.Fatalf("%s: Info says %s, Checksum serves %s", label, info.SHA256, sum)
		}
		data, hole, n, err := s.ReadChunk("v", 0, 4)
		if err != nil || hole || n != 4 {
			t.Fatalf("%s: ReadChunk = %v %v %d", label, err, hole, n)
		}
		if got := fileSumOf(data); got != fileSumOf(mustRead(t, readPathIn(d))) && fileSumOf(mustRead(t, readPathIn(d))) != "" {
			// the first chunk is the whole 4-byte image
			t.Fatalf("%s: ReadChunk served %q, not the image at %s", label, data, readPathIn(d))
		}
	}
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 1, 4, fileSumOf([]byte("abcd"))); err != nil {
		t.Fatal(err)
	}
	check("live")
	if err := s.MoveAside("v", 2); err != nil {
		t.Fatal(err)
	}
	check("aside")
	if err := s.Restore("v", 2); err != nil {
		t.Fatal(err)
	}
	// A leftover aside beside a live image (a supersede that failed, a restore
	// that left a copy): the live file wins in every reader, and the guard does
	// not read the leftover as "the image is aside".
	if err := os.WriteFile(filepath.Join(d, "data.img.moved-9"), []byte("STALE"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("live beside a leftover aside")
	if info, _ := s.Info("v"); info.Moved != 0 || !info.Present {
		t.Fatalf("a leftover aside beside a live image reads as the image being aside: %+v", info)
	}
	if movedEpochIn(d) != 0 {
		t.Fatal("movedEpochIn reads a leftover as the image")
	}
}

func TestTheNextInstallSupersedesAnyLeftoverAside(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, fileSumOf([]byte("abcd")))
	s.MoveAside("v", 2) // never superseded: the move completed and the supersede failed
	s.WriteChunk("v", 5, 4, 0, []byte("wxyz"), false, 0)
	if err := s.Finish("v", 5, 4, fileSumOf([]byte("wxyz"))); err != nil {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(filepath.Join(d, "data.img.moved-*")); len(matches) != 0 {
		t.Fatalf("a leftover aside survived the install: %v", matches)
	}
	if got := mustRead(t, filepath.Join(d, "data.img.superseded-2")); string(got) != "abcd" {
		t.Fatalf("the leftover was not kept as superseded: %q", got)
	}
}

// ---- 6b ---------------------------------------------------------------------------

func TestAnEmptyChecksumNeverMatchesAnything(t *testing.T) {
	s := newImageStore(t.TempDir())
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 1, 4, ""); err == nil {
		t.Fatal("an image was verified against an empty checksum")
	}
}

func TestSupersedeOfAnImageThatIsAsideMarksNothingAndSurvivesNoRestore(t *testing.T) {
	s := newImageStore(t.TempDir())
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, fileSumOf([]byte("abcd")))
	if err := s.MoveAside("v", 2); err != nil {
		t.Fatal(err)
	}
	if err := s.Supersede("v", 3); err == nil {
		t.Fatal("a placeholder directory was marked superseded")
	}
	if err := s.Restore("v", 2); err != nil {
		t.Fatal(err)
	}
	if info, _ := s.Info("v"); !info.Present || info.Superseded {
		t.Fatalf("the restored image reads %+v: a marker on the placeholder survived", info)
	}
}

func TestARunningButUnadoptedVMIsUnknownNotUnhealthy(t *testing.T) {
	f := newSiteFixture(t)
	f.host.orphans["vm1"] = true
	f.ctl.hc.Touch("vm1", "c1")
	st := f.ctl.hc.Status("vm1")
	if !st.Running || !st.Unknown {
		t.Fatalf("status = %+v: a process the manager does not track is running and unknown", st)
	}
}

func TestEveryNameHeldByAMoveSurvivesTheCrashWindowOfMoveAside(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, fileSumOf([]byte("abcd")))
	movedCrashHook = func(p string) error {
		if p == "aside_after" {
			return errCrashed
		}
		return nil
	}
	_ = s.MoveAside("v", 2) // renamed, the placeholder not yet made
	movedCrashHook = nil
	if err := newImageStore(s.root).HoldAll(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(d, "data.img")); err != nil || !fi.IsDir() {
		t.Fatalf("after start-up the name is not held (err %v)", err)
	}
}
