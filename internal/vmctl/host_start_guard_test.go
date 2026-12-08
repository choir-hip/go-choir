package vmctl

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Station M5, review round 2 (both seats sent it back, narrower). Two classes,
// grepped for across the whole change, each site named in the change entry:
//
//	A  "unknown / unprovable is treated as stopped, or as licence to act"
//	   A1 Reconcile never kills what it cannot adopt
//	   A2 no start anywhere in the mover unless the endpoint proves !Running && !Unknown
//	   A3 home proves a VM down with the same manager + process-table helper as a site
//	   A4 a failed completion never rolls back a target that runs at the epoch
//	B  "a failed or half-done persistence is ignored"
//	   B1 start / quiesce / local start fail (or say so) when their record is not saved
//	   B2 the image install is crash safe at every step, not only one
//	   B3 a refused raise leaves no record
//	C  C1 stuck is loud and retried, C2 the move start is bound to its image,
//	   C3 role and replay, C4 an unmoved computer boots on home as before, C5 temp names

// ---- A1 ---------------------------------------------------------------------

// Narrowed 2026-12-08: a record `starting` with NO address and a live process is
// a start the last controller did not finish, and reconcile ends it
// (host_cut_start_test.go). Everything else it cannot adopt it still never kills:
// a record with an address (this test, and TestAStartingRecordWithAnAddressIsNeverKilled
// for the `starting` phase), a service, an unrecorded or stopped VM.
func TestReconcileNeverKillsWhatItCannotAdoptAndRefusesOperationsOnIt(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm-a", 2)
	f.ctl.hc.st.Bound["vm-a"] = "c1"
	f.ctl.hc.st.VMs["vm-a"] = &siteVMRecord{ComputerID: "c1", VMID: "vm-a", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"}
	f.ctl.hc.st.VMs["vm-b"] = &siteVMRecord{ComputerID: "c2", VMID: "vm-b", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://y", Phase: "running"}
	f.host.orphans["vm-a"], f.host.orphans["vm-b"] = true, true
	f.host.reattachErr = errors.New("the VMM socket does not answer yet")
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if len(f.host.reaped) != 0 {
		t.Fatalf("reconcile killed %v: it may be the rightful current copy\n%s", f.host.reaped, lines)
	}
	if !f.host.orphans["vm-a"] || !f.host.orphans["vm-b"] {
		t.Fatal("a survivor was removed")
	}
	for _, id := range []string{"vm-a", "vm-b"} {
		if !strings.Contains(lines, id) || !strings.Contains(lines, "unproven") {
			t.Errorf("reconcile did not say %s is unproven:\n%s", id, lines)
		}
	}
	if status, _ := f.do("checksum", "POST", "/internal/site/checksum", `{"vm_id":"vm-a"}`, 2); status != http.StatusConflict {
		t.Fatalf("an operation on an unadopted survivor = %d, want 409", status)
	}
	// Only a signed stop instruction kills it.
	if status, _ := f.do("stop", "POST", "/internal/site/stop", `{"vm_id":"vm-a"}`, 2); status != http.StatusOK || len(f.host.reaped) != 1 {
		t.Fatalf("a stop instruction = %d, reaped %v", status, f.host.reaped)
	}
}

// ---- A2 ---------------------------------------------------------------------

type unreadableTable struct{ *processControlVMManager }

func TestAStartWhoseRecordCannotBeSavedAfterTheBootDoesNotLeaveARunningVMBehind(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	f.host.afterBoot = func() { f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "gone", "state.json") }
	status, _ := f.do("start", "POST", "/internal/site/start", startBody, 2)
	if status == http.StatusOK {
		t.Fatal("a start answered 200 although its record was not saved")
	}
	if vm := f.host.GetVM("vm1"); vm != nil && vm.State != "stopped" {
		t.Fatal("the VM it booted still runs although the start failed")
	}
}

func TestAQuiesceThatCannotRecordItsStopFails(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	f.ctl.cfg.Marker = fakeMarker{}
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "gone", "state.json")
	if status, _ := f.do("quiesce", "POST", "/internal/site/quiesce", `{"vm_id":"vm1","move_epoch":3}`, 2); status == http.StatusOK {
		t.Fatal("a quiesce answered 200 although it could not record that it stopped the VM")
	}
}

func TestTheInstallSurvivesACrashAfterEveryOneOfItsSteps(t *testing.T) {
	for _, point := range []string{"intent", "aside", "installed", "verified"} {
		t.Run(point, func(t *testing.T) {
			s := newImageStore(t.TempDir())
			const sumOld = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
			s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
			if err := s.Finish("v", 1, 4, sumOld); err != nil {
				t.Fatal(err)
			}
			nw := []byte("wxyz")
			s.WriteChunk("v", 2, 4, 0, nw, false, 0)
			installCrashHook = func(p string) error {
				if p == point {
					return errCrashed
				}
				return nil
			}
			err := s.Finish("v", 2, 4, fileSumOf(nw))
			installCrashHook = nil
			if !errors.Is(err, errCrashed) {
				t.Fatalf("Finish with a crash at %s = %v (the step has no crash point)", point, err)
			}
			s2 := newImageStore(s.root) // a new process
			info, err := s2.Info("v")
			dir, _ := s2.vmDir("v")
			if point == "intent" {
				// nothing moved yet: the old image is live; a repeated Finish completes
				if err != nil || string(mustRead(t, filepath.Join(dir, "data.img"))) != "abcd" {
					t.Fatalf("after a crash at intent: %+v %v", info, err)
				}
				if err := s2.Finish("v", 2, 4, fileSumOf(nw)); err != nil {
					t.Fatalf("repeated Finish: %v", err)
				}
				info, _ = s2.Info("v")
			}
			if !info.Present || info.Epoch != 2 || info.SHA256 != fileSumOf(nw) {
				t.Fatalf("after a crash at %s: %+v", point, info)
			}
			if got := mustRead(t, filepath.Join(dir, "data.img")); string(got) != "wxyz" {
				t.Fatalf("live image after a crash at %s = %q (the new image must be live, never clobbered)", point, got)
			}
			if old := mustRead(t, filepath.Join(dir, "data.img.superseded-2")); string(old) != "abcd" {
				t.Fatalf("the preserved previous image after a crash at %s = %q", point, old)
			}
			if _, err := os.Stat(filepath.Join(dir, installMeta)); err == nil {
				t.Fatal("the install intent was left behind")
			}
			// And a Finish again is a success that changes nothing.
			if err := s2.Finish("v", 2, 4, fileSumOf(nw)); err != nil {
				t.Fatalf("Finish after recovery: %v", err)
			}
			if got := mustRead(t, filepath.Join(dir, "data.img")); string(got) != "wxyz" {
				t.Fatalf("a repeated Finish changed the live image to %q", got)
			}
		})
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- B3 ---------------------------------------------------------------------

func TestARefusedRaiseLeavesNoRecordBehind(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	// A higher instruction for the computer landed first.
	f.ctl.hc.mu.Lock()
	f.ctl.hc.st.Epochs["c1"] = 10
	f.ctl.hc.mu.Unlock()
	var spec StartSpec
	if err := json.Unmarshal([]byte(startBody), &spec); err != nil {
		t.Fatal(err)
	}
	if err := f.ctl.hc.Start(spec, func() (*VMInstanceInfo, error) { t.Fatal("booted"); return nil, nil }); err == nil {
		t.Fatal("a start whose raise was refused went ahead")
	}
	f.ctl.hc.mu.Lock()
	rec := f.ctl.hc.st.VMs["vm1"]
	f.ctl.hc.mu.Unlock()
	if rec != nil {
		t.Fatalf("a refused start left a phantom record: %+v", rec)
	}
}

// ---- C1 ---------------------------------------------------------------------

func TestExplicitHomeWithNoControlDatabaseDoesNotStart(t *testing.T) {
	if err := RoleStartable(SiteRoleHome, false); err == nil {
		t.Fatal("a home with no control database was allowed to start")
	}
	if err := RoleStartable(SiteRoleHome, true); err != nil {
		t.Fatal(err)
	}
	if err := RoleStartable(SiteRoleSite, false); err != nil {
		t.Fatalf("a site needs no control database: %v", err)
	}
}

func TestTheInstructionWindowAfterARestartAllowsForClockSkew(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.cfg.Verifier.NotBefore = time.Now().Add(-60 * time.Second)
	for _, tc := range []struct {
		issuedAgo time.Duration
		want      int
	}{{50 * time.Second, http.StatusUnauthorized}, {20 * time.Second, http.StatusOK}} {
		sg := NewInstructionSigner(f.signer.key)
		ago := tc.issuedAgo
		sg.now = func() time.Time { return time.Now().Add(-ago) }
		if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", func(r *http.Request) {
			_ = sg.Sign(r, "status", "c1", 2, "node-a", nil)
		}); status != tc.want {
			t.Errorf("issued %s before now, site started 60s ago = %d, want %d", ago, status, tc.want)
		}
	}
}

// ---- C4 ---------------------------------------------------------------------

func TestAnUnmovedComputerWithAnUnverifiedImageStillBootsOnHome(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-unmoved"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-unmoved")
	before := len(f.mgr.boots) + len(f.mgr.resumes)
	if _, err := f.reg.ResumeVM("user-unmoved"); err != nil {
		t.Fatalf("an unmoved computer did not boot on home: %v", err)
	}
	if len(f.mgr.boots)+len(f.mgr.resumes) != before+1 {
		t.Fatal("the manager was not asked to start it")
	}
}

func TestConcurrentAtomicWritesToOnePathDoNotCollide(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				if err := writeJSONAtomic(path, map[string]int{"i": i, "k": k}); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("a concurrent write failed: %v", err)
	}
	var v map[string]int
	if err := readJSON(path, &v); err != nil {
		t.Fatalf("the file is not whole after concurrent writes: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}
