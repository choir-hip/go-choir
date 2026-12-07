package vmmanager

// The final reviews' findings (S3b): what stop and the start-up sweep remove
// is decided from the kernel's rules, a listing failure is never read as
// absence, the anti-spoof rule is first however the tap was converged, and the
// reattach address is cross-checked against the tap's own.

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// removeTap takes out the mangle FORWARD drops a PREVIOUS process installed:
// nothing in this process remembers them.
func TestRemoveTapTakesOutMangleDropsOfAFormerProcess(t *testing.T) {
	f := newSvcFixture(t)
	tap := tapNameForVMID("service-probe")
	other := tapNameForVMID("service-other")
	if err := f.mgr.net().egress.ensureServiceForward(tap); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.net().egress.ensureServiceForward(other); err != nil {
		t.Fatal(err)
	}
	f.mgr.net().removeTap(tap)
	got := f.mangleForward()
	if len(got) != 2 {
		t.Fatalf("mangle FORWARD = %v, want only the other tap's two drops", got)
	}
	for _, r := range got {
		if strings.Contains(r, tap+" ") || strings.HasSuffix(r, tap) {
			t.Fatalf("a drop of the removed tap stayed: %s", r)
		}
	}
}

// A listing failure is returned by the sweep and by removal, and is fatal at
// Start when a service is claimed (it is never read as "nothing to remove").
func TestMangleForwardListingFailureIsNotAbsence(t *testing.T) {
	f := newSvcFixture(t)
	tap := tapNameForVMID("service-probe")
	if err := f.mgr.net().egress.ensureServiceForward(tap); err != nil {
		t.Fatal(err)
	}
	f.nf.fail = func(call string) bool { return strings.Contains(call, "-t mangle -S FORWARD") }
	if err := f.mgr.net().egress.removeServiceForward(tap); err == nil {
		t.Fatal("removal read a listing failure as nothing to remove")
	}
	if err := f.mgr.net().sweepServiceForward(map[string]bool{"lo": true}); err == nil {
		t.Fatal("the sweep read a listing failure as nothing to remove")
	}
	if len(f.mangleForward()) != 2 {
		t.Fatalf("a failed listing changed the rules: %v", f.mangleForward())
	}
	// At Start, with a claimed service.
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	f.ip.links[tap] = "10.200.7.1/30"
	if err := f.mgr.Start(); err == nil {
		f.mgr.StopHealthChecks()
		t.Fatal("Start went on with a mangle listing that failed while a service is claimed")
	}
}

// A sweep with a vanished tap's drops removes exactly them.
func TestSweepServiceForwardRemovesOnlyVanishedTaps(t *testing.T) {
	f := newSvcFixture(t)
	gone, live := tapNameForVMID("service-gone"), tapNameForVMID("service-live")
	for _, tap := range []string{gone, live} {
		if err := f.mgr.net().egress.ensureServiceForward(tap); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.mgr.net().sweepServiceForward(map[string]bool{live: true}); err != nil {
		t.Fatal(err)
	}
	got := f.mangleForward()
	if len(got) != 2 || strings.Contains(strings.Join(got, "\n"), gone) {
		t.Fatalf("mangle FORWARD after the sweep = %v", got)
	}
}

// Converging a tap that already holds the anti-spoof rule (closed to open, and
// computer-to-service share the same address) leaves the anti-spoof rule FIRST
// among the tap's INPUT rules.
func TestAntiSpoofIsFirstWhenAClosedTapIsOpened(t *testing.T) {
	f := newSvcFixture(t)
	guest, _ := f.mgr.guestAndHostIP(9100)
	tap := tapNameForVMID("service-probe")
	h := f.mgr.net()
	if err := h.ensureServiceTap(tap, guest, 0); err != nil { // closed
		t.Fatal(err)
	}
	if err := h.ensureServiceTap(tap, guest, 8085); err != nil { // opened
		t.Fatal(err)
	}
	in := f.serviceRulesIn("filter", "INPUT")
	if len(in) != 4 || !strings.Contains(in[0], "! -s "+guest+"/32") {
		t.Fatalf("INPUT of the tap = %v, want four rules, anti-spoof first", in)
	}
	// And back to closed, and a second identical call: stable.
	for _, port := range []int{0, 0, 8085, 8085} {
		if err := h.ensureServiceTap(tap, guest, port); err != nil {
			t.Fatal(err)
		}
		if in := f.serviceRulesIn("filter", "INPUT"); !strings.Contains(in[0], "! -s "+guest+"/32") {
			t.Fatalf("port %d: INPUT of the tap = %v, anti-spoof not first", port, in)
		}
	}
}

// A reattach installs the anti-spoof source derived from the host URL; it is
// the guest address the tap itself was given at launch.
func TestReattachAntiSpoofSourceIsTheTapsOwnGuestAddress(t *testing.T) {
	f := newSvcFixture(t)
	inst := f.mustBoot(f.cfg)
	tap := tapNameForVMID("service-probe")
	host := f.ip.links[tap]
	if host == "" {
		t.Fatal("the launch gave the tap no address in the fake")
	}
	guest := guestOfHost(host)
	// Wipe the rules, then reconcile as a reattach does.
	f.mgr.net().removeTap(tap)
	if err := f.mgr.reconcileServiceTapIsolation("service-probe", inst.HostURL); err != nil {
		t.Fatal(err)
	}
	in := f.serviceRulesIn("filter", "INPUT")
	if len(in) == 0 || !strings.Contains(in[0], "! -s "+guest+"/32") {
		t.Fatalf("reattach INPUT = %v, want the anti-spoof source %s (the tap's own guest address)", in, guest)
	}
}

// --- the third review ---------------------------------------------------------

// The total close in the fake: INPUT has the one drop, FORWARD both, mangle both.
func (f *svcFixture) assertTotallyClosed(tap string) {
	f.t.Helper()
	var in, fw []string
	for _, r := range f.ipt.rules("filter", "INPUT") {
		if strings.Contains(r, tap) {
			in = append(in, r)
		}
	}
	for _, r := range f.ipt.rules("filter", "FORWARD") {
		if strings.Contains(r, tap) {
			fw = append(fw, r)
		}
	}
	if len(in) != 1 || !strings.HasSuffix(in[0], "-j DROP") || len(fw) != 2 || len(f.mangleForward()) != 2 {
		f.t.Fatalf("not totally closed: INPUT %v FORWARD %v mangle %v", in, fw, f.mangleForward())
	}
	for _, r := range f.ipt.rules("filter", guestTapsChain) {
		if strings.Contains(r, tap) {
			f.t.Fatalf("a computer's egress rule stands for the closed tap: %s", r)
		}
	}
}

// B1: a failing gate (the egress floor, the base) never leaves the tap with no
// drops: every path closes totally, reports the error, and Start still fails.
func TestAFailingGateStillLeavesTheServiceTapClosed(t *testing.T) {
	gates := map[string]func(f *svcFixture){
		"the egress floor": func(f *svcFixture) {
			f.nf.fail = func(call string) bool { return strings.Contains(call, "ip6tables") }
		},
		"the base": func(f *svcFixture) {
			f.ipt.fail = func(args []string) bool {
				for _, a := range args {
					if a == guestForwardChain {
						return len(args) > 0 && (args[0] == "-N" || args[0] == "-A" || args[0] == "-F" || args[0] == "-S")
					}
				}
				return false
			}
		},
	}
	for name, fail := range gates {
		t.Run(name+" / ensureServiceTap", func(t *testing.T) {
			f := newSvcFixture(t)
			fail(f)
			guest, _ := f.mgr.guestAndHostIP(9100)
			if err := f.mgr.net().ensureServiceTap(tapNameForVMID("service-probe"), guest, 8085); err == nil {
				t.Fatal("no error")
			}
			f.assertTotallyClosed(tapNameForVMID("service-probe"))
		})
		t.Run(name+" / reattach reconcile", func(t *testing.T) {
			f := newSvcFixture(t)
			rec := f.cfg.Service.Record()
			if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
				t.Fatal(err)
			}
			fail(f)
			guest, _ := f.mgr.guestAndHostIP(9100)
			if err := f.mgr.reconcileServiceTapIsolation("service-probe", "http://"+guest+":8085"); err == nil {
				t.Fatal("no error")
			}
			f.assertTotallyClosed(tapNameForVMID("service-probe"))
		})
		t.Run(name+" / Start", func(t *testing.T) {
			f := newSvcFixture(t)
			rec := f.cfg.Service.Record()
			if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
				t.Fatal(err)
			}
			tap := tapNameForVMID("service-probe")
			f.ip.links[tap] = "10.200." + strconv.Itoa(7) + ".1/30"
			fail(f)
			if err := f.mgr.Start(); err == nil {
				f.mgr.StopHealthChecks()
				t.Fatal("Start went on")
			}
			f.assertTotallyClosed(tap)
		})
	}
}

// When start cannot list the addresses, the live service tap is closed totally
// AND the IPv6 floor is still installed (the early return must not skip it).
func TestEarlyFailureStillInstallsTheIPv6FloorAndTheTotalClose(t *testing.T) {
	f := newSvcFixture(t)
	tap := tapNameForVMID("service-probe")
	f.ip.links[tap] = "10.200.7.1/30"
	orig := f.mgr.hostNet.ip
	f.mgr.hostNet.ip = func(args ...string) ([]byte, error) {
		if len(args) >= 3 && args[0] == "-o" && args[1] == "-4" {
			return nil, os.ErrPermission
		}
		return orig(args...)
	}
	if err := f.mgr.Start(); err == nil {
		f.mgr.StopHealthChecks()
		t.Fatal("Start went on")
	}
	f.assertTotallyClosed(tap)
	v6 := f.nf.chains["ip6tables/mangle/PREROUTING"]
	if len(v6) == 0 || !strings.Contains(v6[0], "-i vm-+") {
		t.Fatalf("no IPv6 floor: %v", v6)
	}
}

// A failed link listing fails Start only when a service tap may exist and
// cannot be proven closed (a service state directory, or a service-named tap
// in the address listing); otherwise it is main's warning and computers start.
func TestFailedLinkListingFailsStartOnlyWhereAServiceMayExist(t *testing.T) {
	failLinks := func(f *svcFixture) {
		orig := f.mgr.hostNet.ip
		f.mgr.hostNet.ip = func(args ...string) ([]byte, error) {
			if len(args) >= 3 && args[0] == "-o" && args[1] == "link" {
				return nil, os.ErrPermission
			}
			return orig(args...)
		}
	}
	addService := func(f *svcFixture) {
		rec := f.cfg.Service.Record()
		if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
			t.Fatal(err)
		}
	}
	cells := []struct {
		name    string
		setup   func(f *svcFixture)
		wantErr bool
	}{
		{"computers only, no service directory", func(f *svcFixture) { f.ip.links[tapNameForVMID(vmC1)] = "10.200.8.1/30" }, false},
		{"a service directory, its tap not live", func(f *svcFixture) { addService(f) }, true},
		{"no directory, the address listing shows a service tap", func(f *svcFixture) { f.ip.links[tapNameForVMID("service-ghost")] = "10.200.7.1/30" }, true},
		{"both listings fail and a service directory exists", func(f *svcFixture) {
			addService(f)
			orig := f.mgr.hostNet.ip
			f.mgr.hostNet.ip = func(args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "-o" && (args[1] == "link" || args[1] == "-4") {
					return nil, os.ErrPermission
				}
				return orig(args...)
			}
		}, true},
	}
	for _, c := range cells {
		t.Run(c.name, func(t *testing.T) {
			f := newSvcFixture(t)
			c.setup(f)
			failLinks(f)
			err := f.mgr.Start()
			if err == nil {
				f.mgr.StopHealthChecks()
			}
			if (err != nil) != c.wantErr {
				t.Fatalf("Start = %v, want error %v", err, c.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "(0 service") {
				t.Fatalf("the message claims zero service taps: %v", err)
			}
		})
	}
}

// A service tap under the OLD (computer-form) name, left by service-launch code
// that predates the name rule, is deleted at Start and at reattach, never seeded
// with a computer's egress; if it cannot be deleted Start fails and it is closed.
func TestOldFormServiceTapIsDeletedNeverSeeded(t *testing.T) {
	setup := func() (*svcFixture, string) {
		f := newSvcFixture(t)
		rec := f.cfg.Service.Record()
		if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
			t.Fatal(err)
		}
		old := computerFormTapName("service-probe")
		if serviceTapNamePattern.MatchString(old) || old == tapNameForVMID("service-probe") {
			t.Fatalf("old name %s is not distinct", old)
		}
		f.ip.links[old] = "10.200.9.1/30"
		return f, old
	}
	f, old := setup()
	if err := f.mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer f.mgr.StopHealthChecks()
	if f.ip.has(old) {
		t.Fatal("the old-form tap is still there")
	}
	if tapLines(f.ipt.dump(), old) != "" {
		t.Fatalf("rules of the old-form tap remain:\n%s", tapLines(f.ipt.dump(), old))
	}
	// Not deletable: Start fails, nothing seeded, closed totally.
	g, gold := setup()
	orig := g.mgr.hostNet.ip
	g.mgr.hostNet.ip = func(args ...string) ([]byte, error) {
		if len(args) >= 3 && args[0] == "link" && args[1] == "del" && args[2] == gold {
			return nil, os.ErrPermission
		}
		return orig(args...)
	}
	if err := g.mgr.Start(); err == nil {
		g.mgr.StopHealthChecks()
		t.Fatal("Start went on with an old-form service tap it could not delete")
	}
	g.assertTotallyClosed(gold)
	// Reattach: the same deletion, before the policy.
	h, hold := setup()
	guest, _ := h.mgr.guestAndHostIP(9100)
	if err := h.mgr.reconcileServiceTapIsolation("service-probe", "http://"+guest+":8085"); err != nil {
		t.Fatal(err)
	}
	if h.ip.has(hold) {
		t.Fatal("reattach left the old-form tap")
	}
}

// removeTap and the sweep touch only SERVICE taps in the mangle FORWARD chain:
// a computer's rule there survives its own teardown and the start-up sweep.
func TestMangleForwardMatcherIsServiceOnly(t *testing.T) {
	f := newSvcFixture(t)
	comp := tapNameForVMID(vmC1)
	f.nf.chains["iptables/mangle/FORWARD"] = []string{"-i " + comp + " -m comment --comment " + tapComment(comp) + " -j DROP"}
	if err := f.mgr.net().egress.ensureServiceForward(tapNameForVMID("service-probe")); err != nil {
		t.Fatal(err)
	}
	f.mgr.net().removeTap(comp)
	if err := f.mgr.net().sweepServiceForward(map[string]bool{"lo": true}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.mangleForward(), "\n")
	if !strings.Contains(got, comp) {
		t.Fatalf("a computer's mangle rule was removed:\n%s", got)
	}
	if strings.Contains(got, tapNameForVMID("service-probe")) {
		t.Fatalf("the vanished service's drops stayed:\n%s", got)
	}
}

// An unreadable state directory is "a service may exist", never "none": with a
// failed link listing Start fails; with both listings fine and no service tap
// seen it starts (with the warning).
func TestUnreadableStateDirectoryIsServiceEvidenceOnlyWithAFailedLinkListing(t *testing.T) {
	setup := func() *svcFixture {
		f := newSvcFixture(t)
		f.mgr.cfg.StateDir = f.state + "/a-file"
		if err := os.WriteFile(f.mgr.cfg.StateDir, []byte("x"), 0o600); err != nil { // ReadDir: ENOTDIR
			t.Fatal(err)
		}
		f.ip.links[tapNameForVMID(vmC1)] = "10.200.8.1/30"
		return f
	}
	f := setup()
	orig := f.mgr.hostNet.ip
	f.mgr.hostNet.ip = func(args ...string) ([]byte, error) {
		if len(args) >= 3 && args[0] == "-o" && args[1] == "link" {
			return nil, os.ErrPermission
		}
		return orig(args...)
	}
	err := f.mgr.Start()
	if err == nil {
		f.mgr.StopHealthChecks()
		t.Fatal("an unreadable state directory with a failed link listing was read as no service")
	}
	if strings.Contains(err.Error(), "(0 service") {
		t.Fatalf("the message claims zero taps: %v", err)
	}
	g := setup()
	if err := g.mgr.Start(); err != nil {
		t.Fatalf("an unreadable state directory with working listings and no service tap stopped Start: %v", err)
	}
	g.mgr.StopHealthChecks()
}
