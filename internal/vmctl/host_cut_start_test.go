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
