package vmctl

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Review of lane A, part 1: the ordinary start of an UNMOVED computer never
// depends on this lane's state. A state file that cannot be written, an image
// directory that cannot be read, a panic in the admission: none refuses or wedges
// a start that would have succeeded before the lane. Instructed operations
// (Start, Stop, QuiesceAndHold) stay fatal on the same faults.

func plainController(t *testing.T, stateFile string) *HostController {
	t.Helper()
	hc, err := newHostController(HostConfig{
		Label: "node-b", StateDir: t.TempDir(), StateFile: func() string { return stateFile },
		Host: func() SiteHost { return newFakeSiteHost() }, Marker: func() guestPlannedRestartMarker { return fakeMarker{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	return hc
}

func ordinary(hc *HostController, vm string, epoch int64) error {
	end, err := hc.BeginOrdinaryStart(vm, func() (string, int64, error) { return "c1", epoch, nil })
	if err == nil {
		end()
	}
	return err
}

func TestAnOrdinaryStartSurvivesAStateFileThatCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "afile")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	for name, sf := range map[string]string{
		"missing directory": filepath.Join(dir, "no", "such", "state.json"),
		"directory is a file (ENOTDIR, as a full disk fails a create)": filepath.Join(blocker, "state.json"),
		"read-only directory": filepath.Join(ro, "state.json"),
	} {
		t.Run(name, func(t *testing.T) {
			hc := plainController(t, sf)
			if name == "missing directory" {
				// The constructor creates the state directory: the same fault is fixed
				// there, and the start proceeds either way.
				_ = os.RemoveAll(filepath.Dir(sf))
			}
			for epoch := int64(1); epoch <= 3; epoch++ {
				if err := ordinary(hc, "vm1", epoch); err != nil {
					t.Fatalf("an ordinary start at epoch %d was refused by a state file that cannot be written: %v", epoch, err)
				}
			}
			// Instructed operations are not so lenient.
			if err := hc.Stop("vm1", "c1", 9); err == nil {
				t.Fatal("an instructed stop succeeded though its floor cannot be saved")
			}
		})
	}
}

func TestTheConstructorCreatesTheStateDirectory(t *testing.T) {
	sf := filepath.Join(t.TempDir(), "a", "b", "state.json")
	hc := plainController(t, sf)
	if err := hc.Stop("vm1", "c1", 2); err != nil {
		t.Fatalf("a stop on a fresh directory: %v", err)
	}
	if _, err := os.Stat(sf); err != nil {
		t.Fatalf("the state file was not written: %v", err)
	}
}

func TestAnInfoErrorOnAnUnmovedComputerNeverRefusesAnOrdinaryStart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	hc := plainController(t, "")
	vmdir := filepath.Join(hc.images.root, "vm1")
	if err := os.MkdirAll(vmdir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vmdir, "data.img"), []byte("abcd"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(vmdir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(vmdir, 0o750) })
	if err := ordinary(hc, "vm1", 2); err != nil {
		t.Fatalf("an unreadable image directory refused an ordinary start: %v", err)
	}
	// A missing vm directory and an odd entry under the image name are the same.
	if err := ordinary(hc, "vm-never-seen", 2); err != nil {
		t.Fatalf("a missing VM directory refused an ordinary start: %v", err)
	}
	odd := filepath.Join(hc.images.root, "vm3")
	if err := os.MkdirAll(filepath.Join(odd, "data.img", "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := ordinary(hc, "vm3", 2); err != nil {
		t.Fatalf("an odd entry under the image name refused an ordinary start: %v", err)
	}
}

func TestPositiveEvidenceOfAHoldStillRefusesAnOrdinaryStart(t *testing.T) {
	hc := plainController(t, "")
	vmdir := filepath.Join(hc.images.root, "vm1")
	if err := os.MkdirAll(vmdir, 0o750); err != nil {
		t.Fatal(err)
	}
	// An install intent (a crash in the middle of an install).
	if err := os.WriteFile(filepath.Join(vmdir, installMeta), []byte(`{"epoch":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ordinary(hc, "vm1", 2); err == nil {
		t.Fatal("a start was admitted over an install intent")
	}
	// An aside beside a regular file at the image name: a blank image the manager
	// made in the window between the rename aside and the placeholder is not told
	// from a real one by its content, so the structure refuses: an aside and a
	// live regular file together are never an unmoved computer.
	vm2 := filepath.Join(hc.images.root, "vm2")
	if err := os.MkdirAll(vm2, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"data.img", "data.img.moved-3"} {
		if err := os.WriteFile(filepath.Join(vm2, n), []byte("abcd"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := ordinary(hc, "vm2", 2); err == nil {
		t.Fatal("a start was admitted with an aside beside a live image")
	}
}

func TestAPanickingAdmissionNeverWedgesTheGate(t *testing.T) {
	hc := plainController(t, "")
	func() {
		defer func() { _ = recover() }()
		_, _ = hc.BeginOrdinaryStart("vm1", func() (string, int64, error) { panic("admit") })
	}()
	done := make(chan error, 1)
	go func() { done <- hc.Stop("vm1", "c1", 2) }()
	select {
	case err := <-done:
		if err != nil && strings.Contains(err.Error(), "gate") {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a panic in the admission leaked a start: every later stop of the VM waits forever")
	}
}

func TestExistsSeparatesAbsentFromUnreadable(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(f, []byte("x"), 0o600)
	if ok, err := existsChecked(filepath.Join(f, "under")); err == nil || ok {
		t.Fatalf("a path under a regular file is not 'absent': ok=%v err=%v", ok, err)
	}
	if ok, err := existsChecked(filepath.Join(filepath.Dir(f), "nothing")); err != nil || ok {
		t.Fatalf("absent = %v %v", ok, err)
	}
	if ok, err := existsChecked(f); err != nil || !ok {
		t.Fatalf("present = %v %v", ok, err)
	}
}

func TestTheSupersededMarkerOutlivesTheRenameOfTheOldImage(t *testing.T) {
	s := newImageStore(t.TempDir())
	const sum4 = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
	put := func(epoch int64) {
		if err := s.WriteChunk("vm1", epoch, 4, 0, []byte("abcd"), false, 0); err != nil {
			t.Fatal(err)
		}
	}
	put(2)
	if err := s.Finish("vm1", 2, 4, sum4); err != nil {
		t.Fatal(err)
	}
	if err := s.Supersede("vm1", 2); err != nil {
		t.Fatal(err)
	}
	put(4)
	installCrashHook = func(p string) error {
		if p == "before_aside" {
			return errCrashed
		}
		return nil
	}
	defer func() { installCrashHook = nil }()
	if err := s.Finish("vm1", 4, 4, sum4); err == nil {
		t.Fatal("the crash point before the rename aside does not exist")
	}
	installCrashHook = nil
	dir := filepath.Join(s.root, "vm1")
	if !exists(filepath.Join(dir, supersededMeta)) {
		t.Fatal("the old image lost its superseded marker before it was renamed aside: a crash here leaves it startable")
	}
}

func TestReceivedAndWriteChunkFinishAnInterruptedInstallBeforeDiscarding(t *testing.T) {
	s := newImageStore(t.TempDir())
	const sum4 = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
	if err := s.WriteChunk("vm1", 4, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	installCrashHook = func(p string) error {
		if p == "aside" {
			return errCrashed
		}
		return nil
	}
	err := s.Finish("vm1", 4, 4, sum4)
	installCrashHook = nil
	if err == nil {
		t.Fatal("no crash")
	}
	// A question about another epoch arrives before anything recovered the install.
	if _, err := s.Received("vm1", 5, 4); err != nil {
		t.Fatal(err)
	}
	info, _ := s.Info("vm1")
	if !info.Present || info.Epoch != 4 {
		t.Fatalf("the install that was cut short was thrown away by a Received for another epoch: %+v", info)
	}
}

func TestHoldNameIsOnlyEverTheEmptyPlaceholder(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "data.img")
	_ = os.WriteFile(live, []byte("x"), 0o600)
	if err := holdName(dir, live); err == nil {
		t.Fatal("a regular file is not a hold")
	}
	_ = os.Remove(live)
	_ = os.MkdirAll(filepath.Join(live, "junk"), 0o750)
	if err := holdName(dir, live); err == nil {
		t.Fatal("a directory with content is not a hold")
	}
}

func TestAVMIdWithWhitespaceIsRefusedNotTrimmed(t *testing.T) {
	s := newImageStore(t.TempDir())
	if _, err := s.vmDir(" vm1"); err == nil {
		t.Fatal("trimmed")
	}
	if _, err := s.vmDir("vm 1"); err == nil {
		t.Fatal("space inside")
	}
}

func TestRecoverMovedNeverPicksTheHighestOfTwoAsides(t *testing.T) {
	s := newImageStore(t.TempDir())
	dir := filepath.Join(s.root, "vm1")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "data.img.moved-3"), []byte("a"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "data.img.moved-5"), []byte("b"), 0o600)
	err := s.RecoverMoved("vm1", func(int64) string { return "restore" })
	if err == nil {
		t.Fatal("two asides were resolved by guessing the higher")
	}
}

func TestTheSiteAnswersTypedCodesNotSubstrings(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.cfg.Marker = fakeMarker{outcome: guestMarkBusy}
	f.imageFor("vm1", 2)
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	status, body := f.do("quiesce", "POST", "/internal/site/quiesce", `{"vm_id":"vm1","move_epoch":3}`, 2)
	if status != http.StatusConflict || !strings.Contains(body, `"code":"busy"`) {
		t.Fatalf("busy = %d %s: the answer carries a code", status, body)
	}
	// An instruction issued before the site started carries its own code.
	f.ctl.cfg.Verifier.NotBefore = time.Now().Add(time.Hour)
	status, body = f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if status != http.StatusUnauthorized || !strings.Contains(body, `"code":"issued_before_start"`) {
		t.Fatalf("before start = %d %s", status, body)
	}
}

func TestRoleIsExplicitAndNeverReadFromTheDatabase(t *testing.T) {
	if _, _, err := ResolveRoleChecked("", "", true); err == nil {
		t.Fatal("a host with a DSN and no role resolved as home")
	}
	if role, id, err := ResolveRoleChecked("home", "", true); err != nil || role != SiteRoleHome || id != "node-b" {
		t.Fatalf("explicit home = %q %q %v", role, id, err)
	}
	if _, _, err := ResolveRoleChecked("site", "", false); err == nil || !strings.Contains(err.Error(), "VMCTL_SITE_ID") {
		t.Fatalf("role=site with no site id = %v: it names what is missing", err)
	}
	if role, _, err := ResolveRoleChecked("", "node-a", false); err != nil || role != SiteRoleSite {
		t.Fatalf("a named site = %q %v", role, err)
	}
}

var _ = context.Background
var _ = errors.New
