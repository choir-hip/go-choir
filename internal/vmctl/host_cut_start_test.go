package vmctl

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// A deploy left a computer on a site down for two and a half hours
// (docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md).
// A start was cut by the restart of the site's own controller; its record said
// `starting` with no VMM address and its process lived, and Reconcile left it
// alone for ever, so the site could neither say the computer runs nor that it is
// down. Failure list for the site's half (A), written before the code:
//
//	A1 a live VM whose record is `starting` with no address is ended at
//	   reconcile (its VM id, through the manager's reap), and the record is
//	   `stopped`
//	A2 that stop leaves NO stop floor: the status says down (not running, not
//	   unknown, no stopped_at), so home's watcher restarts it
//	A3 the restart in place that follows boots it (boot epoch higher, same
//	   placement epoch)
//	A4 left alone, exactly as before: a record WITH an address (re-adopted, never
//	   reaped), a service's VM, a VM with no record, a `stopped` record, a
//	   record that disagrees with itself, a null record
//	A5 a process table that cannot be read ends nothing
//	A6 an end that fails (the process survives) leaves the record `starting`
//	   and the VM unproven, every operation on it still 409
//	A7 a move's start cut the same way (a non-restart start, placement epoch of
//	   the move) is ended too and reads down; the plain start at that epoch is
//	   refused as before (a restart in place, not a repeat, starts it)
//	A8 only the VM named by the record is ended; a second live VM is untouched
//	A9 a reap that answers but leaves the process in the table does NOT mark
//	   the record stopped (the site never says "down" over a live process)
//	A10 a starting record WITH an address is never killed (the intent of
//	   host_start_guard_test.go, whose fixture was narrowed)
//	A11 a VM id that is a prefix of a live neighbour's: only the cut one
//	   (here with the manager's table EMPTY, as after a restart; the real
//	   argv matcher is tested in internal/vmmanager)
//
// Failure list for C's pins (the site's own status path, not the watcher's):
//	C9  before reconcile, and when the end FAILS, the cut start reads UNKNOWN
//	    (cannot say) with a reason, so the alert counts it
//	C10 a computer down by instruction (stop floor) is not counted unsure
//	C11 a computer proven down that the watcher has given up on (the cap of
//	    restarts in the window) is counted, with a reason, at once
//	C12 an unknown status says which case: process table, a process the
//	    controller does not own, a hung guest

func cutStartFixture(t *testing.T) *siteFixture {
	t.Helper()
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.hc.st.Bound["vm1"] = "c1"
	f.ctl.hc.st.Epochs["c1"] = 2
	f.ctl.hc.st.VMs["vm1"] = &siteVMRecord{ComputerID: "c1", VMID: "vm1", Kind: "computer", PlacementEpoch: 2, BootEpoch: 5, Phase: "starting"}
	f.host.orphans["vm1"] = true
	return f
}

func statusOfFixture(t *testing.T, f *siteFixture) EndpointStatus {
	t.Helper()
	code, body := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if code != http.StatusOK {
		t.Fatalf("status = %d %s", code, body)
	}
	var st EndpointStatus
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestReconcileEndsAStartThatAControllerRestartCutAndTheSiteSaysDown(t *testing.T) { // A1 A2
	f := cutStartFixture(t)
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if len(f.host.reaped) != 1 || f.host.reaped[0] != "vm1" || f.host.orphans["vm1"] {
		t.Fatalf("the cut start was not ended: reaped %v\n%s", f.host.reaped, lines)
	}
	if !strings.Contains(lines, "vm1") || !strings.Contains(lines, "ended") {
		t.Fatalf("reconcile did not say it ended the VM:\n%s", lines)
	}
	if rec := f.ctl.hc.st.VMs["vm1"]; rec == nil || rec.Phase != "stopped" {
		t.Fatalf("record = %+v, want stopped", rec)
	}
	if floor := f.ctl.hc.StopFloorOf("c1"); floor != 0 {
		t.Fatalf("stop floor = %d: the stop was not home's instruction", floor)
	}
	st := statusOfFixture(t, f)
	if st.Running || st.Unknown || st.StoppedAt != 0 {
		t.Fatalf("status = %+v, want plainly down with no stop floor", st)
	}
}

func TestACutStartIsRestartedInPlaceAfterReconcile(t *testing.T) { // A3
	f := cutStartFixture(t)
	f.ctl.Reconcile()
	body := strings.Replace(startBody, `"boot_epoch":1`, `"boot_epoch":6,"restart":true`, 1)
	if code, b := f.do("start", "POST", "/internal/site/start", body, 2); code != http.StatusOK {
		t.Fatalf("restart in place after the cut = %d %s", code, b)
	}
	if f.host.bootCount() != 1 {
		t.Fatalf("boots = %d, want 1", f.host.bootCount())
	}
	if st := statusOfFixture(t, f); !st.Running || st.BootEpoch != 6 {
		t.Fatalf("status after the restart = %+v", st)
	}
}

func TestReconcileLeavesAloneWhatIsNotACutStart(t *testing.T) { // A4 A8
	f := newSiteFixture(t)
	st := f.ctl.hc.st
	st.VMs["vm-addr"] = &siteVMRecord{ComputerID: "c-addr", VMID: "vm-addr", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "starting"}
	st.VMs["service-probe"] = &siteVMRecord{ComputerID: "service:probe", Kind: "service", VMID: "service-probe", PlacementEpoch: 2, BootEpoch: 5, Phase: "starting"}
	st.VMs["vm-stopped"] = &siteVMRecord{ComputerID: "c-stopped", VMID: "vm-stopped", PlacementEpoch: 2, BootEpoch: 5, Phase: "stopped"}
	st.VMs["vm-bad"] = &siteVMRecord{ComputerID: "c-bad", VMID: "vm-other", PlacementEpoch: 2, BootEpoch: 5, Phase: "starting"}
	st.VMs["vm-null"] = nil
	for _, id := range []string{"vm-addr", "service-probe", "vm-stopped", "vm-bad", "vm-null", "vm-norecord"} {
		f.host.orphans[id] = true
	}
	f.ctl.Reconcile()
	if len(f.host.reaped) != 0 {
		t.Fatalf("reconcile ended %v, none of which is a cut start", f.host.reaped)
	}
	if len(f.host.reattach) != 1 || f.host.reattach[0] != "vm-addr" {
		t.Fatalf("reattached %v, want only the VM with an address", f.host.reattach)
	}
	for _, id := range []string{"service-probe", "vm-stopped", "vm-bad", "vm-null", "vm-norecord"} {
		if !f.host.orphans[id] {
			t.Errorf("%s was touched", id)
		}
	}
	if st.VMs["service-probe"].Phase != "starting" || st.VMs["vm-bad"].Phase != "starting" {
		t.Error("a record that is not a computer's cut start was rewritten")
	}
}

func TestReconcileEndsOnlyTheCutVM(t *testing.T) { // A8
	f := cutStartFixture(t)
	f.ctl.hc.st.VMs["vm-b"] = &siteVMRecord{ComputerID: "c2", VMID: "vm-b", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"}
	f.host.orphans["vm-b"] = true
	f.ctl.Reconcile()
	if len(f.host.reaped) != 1 || f.host.reaped[0] != "vm1" {
		t.Fatalf("reaped %v, want only vm1", f.host.reaped)
	}
	if f.host.GetVM("vm-b") == nil {
		t.Fatal("the running neighbour was not re-adopted")
	}
}

func TestAnUnreadableProcessTableEndsNothing(t *testing.T) { // A5
	f := cutStartFixture(t)
	f.host.liveErr = errors.New("/proc unreadable")
	f.ctl.Reconcile()
	if len(f.host.reaped) != 0 || f.ctl.hc.st.VMs["vm1"].Phase != "starting" {
		t.Fatalf("reaped %v, record %+v", f.host.reaped, f.ctl.hc.st.VMs["vm1"])
	}
}

func TestACutStartThatCannotBeEndedStaysUnproven(t *testing.T) { // A6
	f := cutStartFixture(t)
	f.host.reapErr = errors.New("pid still running")
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if rec := f.ctl.hc.st.VMs["vm1"]; rec.Phase != "starting" {
		t.Fatalf("record = %+v after a failed end", rec)
	}
	if !strings.Contains(lines, "unproven") {
		t.Fatalf("a failed end was not reported as unproven:\n%s", lines)
	}
	if code, _ := f.do("checksum", "POST", "/internal/site/checksum", `{"vm_id":"vm1"}`, 2); code != http.StatusConflict {
		t.Fatalf("an operation on the unproven VM = %d, want 409", code)
	}
	if st := statusOfFixture(t, f); !st.Running {
		t.Fatalf("status = %+v: a VM that could not be ended must still read running", st)
	}
}

func TestAMovesCutStartIsEndedAndReadsDown(t *testing.T) { // A7
	f := cutStartFixture(t)
	f.ctl.Reconcile()
	if len(f.host.reaped) != 1 {
		t.Fatalf("reaped %v", f.host.reaped)
	}
	// The plain (non-restart) start at the same placement epoch is refused, as it
	// was while the process lived: a repeat is not a restart in place.
	if code, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); code != http.StatusConflict {
		t.Fatalf("a plain repeat of the cut start = %d, want 409", code)
	}
	if f.host.bootCount() != 0 {
		t.Fatal("a plain repeat booted")
	}
}

func TestAReapThatLeavesTheProcessDoesNotMarkTheRecordStopped(t *testing.T) { // A9
	f := cutStartFixture(t)
	f.host.reapKeeps = true
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if rec := f.ctl.hc.st.VMs["vm1"]; rec.Phase != "starting" {
		t.Fatalf("record = %+v: marked over a live process\n%s", rec, lines)
	}
	if st := statusOfFixture(t, f); !st.Running {
		t.Fatalf("status = %+v", st)
	}
}

func TestACutStartReadsCannotSayWithAReasonBeforeAndAfterAFailedEnd(t *testing.T) { // C9
	f := cutStartFixture(t)
	before := statusOfFixture(t, f)
	if !before.Running || !before.Unknown || !strings.Contains(before.UnknownWhy, "does not own") {
		t.Fatalf("before reconcile: %+v", before)
	}
	f.host.reapErr = errors.New("pid still running")
	f.ctl.Reconcile()
	after := statusOfFixture(t, f)
	if !after.Unknown || after.UnknownWhy == "" {
		t.Fatalf("after a failed end: %+v", after)
	}
}

// The guard of host_start_guard_test.go (reconcile never kills what it cannot
// adopt) holds for a `starting` record too, once it has an address: only a
// start with NO address is a cut one.
func TestAStartingRecordWithAnAddressIsNeverKilled(t *testing.T) { // A4 (the original A1 intent)
	f := newSiteFixture(t)
	f.ctl.hc.st.VMs["vm-a"] = &siteVMRecord{ComputerID: "c1", VMID: "vm-a", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "starting"}
	f.host.orphans["vm-a"] = true
	f.host.reattachErr = errors.New("the VMM socket does not answer yet")
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if len(f.host.reaped) != 0 || !f.host.orphans["vm-a"] || !strings.Contains(lines, "unproven") {
		t.Fatalf("a starting record with an address was touched: reaped %v\n%s", f.host.reaped, lines)
	}
}

// A VM id that is a prefix of another's: only the id the record names is ended.
func TestTheEndOfACutVMNeverTouchesALongerIDItIsAPrefixOf(t *testing.T) { // A8
	f := cutStartFixture(t) // vm1 is cut
	f.host.orphans["vm10"] = true
	f.host.orphans["vm1-other"] = true
	f.ctl.Reconcile()
	if len(f.host.reaped) != 1 || f.host.reaped[0] != "vm1" || !f.host.orphans["vm10"] || !f.host.orphans["vm1-other"] {
		t.Fatalf("reaped %v, orphans %v", f.host.reaped, f.host.orphans)
	}
}
