package vmmanager

// Review of S3b by two seats (2026-12-06); each test failed on the commit it
// reviewed (see service_review_test.go for the S3a half and the argv facts).
//
//	R4  the IPv6 drop is part of the service path; a refused reattach closes
//	    the tap; a state directory that cannot be read changes no computer's
//	    seeding; start-up installs a service's rules above the base jumps and
//	    closes a tap no directory claims.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R4 (S3b): the IPv6 drop is installed by the service path itself.
func TestServiceTapPathInstallsTheIPv6Drop(t *testing.T) {
	f := newSvcFixture(t)
	tap := tapNameForVMID("service-probe")
	guest, _ := f.mgr.guestAndHostIP(9100)
	want := strings.Join(guestIPv6DropSpec(), " ")
	has := func() bool {
		for _, r := range f.nf.chains["ip6tables/mangle/PREROUTING"] {
			if r == want {
				return true
			}
		}
		return false
	}
	if has() {
		t.Fatal("setup: the drop is already there")
	}
	if err := f.mgr.net().ensureServiceTap(tap, guest, 8085); err != nil {
		t.Fatal(err)
	}
	if !has() {
		t.Fatal("ensureServiceTap left IPv6 unfiltered on the service tap")
	}
	// And at vmctl's start, with only a service tap live.
	g := newSvcFixture(t)
	rec := g.cfg.Service.Record()
	if err := g.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	g.ip.links[tap] = "10.200.7.1/30"
	g.mgr.hostNet.claims = mustClaims(t, g.mgr)
	if err := g.mgr.hostNet.reconcileAtStart(); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range g.nf.chains["ip6tables/mangle/PREROUTING"] {
		found = found || r == want
	}
	if !found {
		t.Fatal("reconcileAtStart left IPv6 unfiltered")
	}
}

// A refused reattach closes the tap: no record, or any other refusal.
func TestRefusedReattachClosesTheServiceTap(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	if err := os.MkdirAll(f.mgr.vmStateDir(vm), 0o750); err != nil {
		t.Fatal(err)
	}
	guest, _ := f.mgr.guestAndHostIP(9100)
	hostURL := "http://" + guest + ":8085"
	tap := tapNameForVMID(vm)
	if _, err := f.mgr.ReattachVM(vm, hostURL, 0); err == nil {
		t.Fatal("a service with no record was adopted")
	}
	var in []string
	for _, r := range f.ipt.rules("filter", "INPUT") {
		if strings.Contains(r, tap) {
			in = append(in, r)
		}
	}
	if len(in) != 2 || !strings.Contains(in[0], "! -s ") || !strings.HasSuffix(in[1], "-j DROP") {
		t.Fatalf("the refused service's INPUT rules = %v, want the closed pair", in)
	}
	if len(f.serviceRulesIn("filter", "FORWARD")) != 2 {
		t.Fatal("no FORWARD drops")
	}
}

// A refused reattach whose host URL cannot be parsed still closes the tap:
// the total close needs no guest address.
func TestRefusedReattachWithAnUnparseableURLClosesTheTapTotally(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	if err := os.MkdirAll(f.mgr.vmStateDir(vm), 0o750); err != nil {
		t.Fatal(err)
	}
	tap := tapNameForVMID(vm)
	if _, err := f.mgr.ReattachVM(vm, "not-a-url", 0); err == nil {
		t.Fatal("adopted")
	}
	in := f.serviceRulesIn("filter", "INPUT")
	fw := f.serviceRulesIn("filter", "FORWARD")
	if len(in) != 1 || !strings.Contains(in[0], "-i "+tap) || !strings.HasSuffix(in[0], "-j DROP") {
		t.Fatalf("INPUT = %v, want the one total drop", in)
	}
	if len(fw) != 2 || !strings.Contains(strings.Join(fw, "\n"), "-i "+tap) || !strings.Contains(strings.Join(fw, "\n"), "-o "+tap) {
		t.Fatalf("FORWARD = %v, want both directions dropped", fw)
	}
	for _, r := range append(in, fw...) {
		if strings.Contains(r, "ACCEPT") {
			t.Fatalf("permissive rule: %s", r)
		}
	}
}

// At start a service's rules land above the base jumps; a tap no directory
// names is seeded as before.
func TestStartInstallsServiceRulesAboveTheBaseAndSeedsTheUnnamed(t *testing.T) {
	f := newSvcFixture(t)
	m := f.mgr
	rec := f.cfg.Service.Record()
	if err := m.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	svcTap, goneTap := tapNameForVMID("service-probe"), tapNameForVMID("vm-gone")
	f.ip.links[svcTap], f.ip.links[goneTap] = "10.200.7.1/30", "10.200.6.1/30"
	m.hostNet.claims = mustClaims(t, m)
	m.hostNet.reconcileAtStart()
	fw := f.ipt.rules("filter", "FORWARD")
	svcIdx, jumpIdx := -1, -1
	for i, r := range fw {
		if strings.Contains(r, svcTap) && svcIdx < 0 {
			svcIdx = i
		}
		if strings.Contains(r, "CHOIR-GUEST-") && jumpIdx < 0 {
			jumpIdx = i
		}
	}
	if svcIdx < 0 || jumpIdx < 0 || svcIdx > jumpIdx {
		t.Fatalf("FORWARD = %v: the service's drops (%d) must stand above the base jumps (%d)", fw, svcIdx, jumpIdx)
	}
	// A tap no directory names is seeded as it always was (a service's
	// directory is the only record a service leaves; see the change entry).
	seededGone := false
	for _, r := range f.ipt.rules("filter", guestTapsChain) {
		seededGone = seededGone || strings.Contains(r, goneTap)
	}
	if !seededGone {
		t.Fatal("a live tap no directory names lost its seeding")
	}
	// A service's claim is never overridden by a seed.
	h := m.hostNet
	h.claims = &tapClaims{service: map[string]serviceClaim{svcTap: {name: "service-probe", rec: &rec}}}
	h.reconcileAtStart()
	for _, r := range f.ipt.rules("filter", guestTapsChain) {
		if strings.Contains(r, svcTap) {
			t.Fatalf("a colliding computer claim seeded a service tap: %s", r)
		}
	}
}

// With the base jumps removed and re-inserted above the service's drops (a
// manual repair), nothing the guest sends is accepted.
func TestServiceTapStillClosedWhenTheBaseJumpsLandAboveIt(t *testing.T) {
	f := newSvcFixture(t)
	comp, compG, _ := f.computerTap(vmC1, 9301)
	f.mustBoot(f.cfg)
	f.removeBaseJumps()
	h := f.mgr.hostNet
	h.mu.Lock()
	_ = h.ensureBaseLocked()
	h.mu.Unlock()
	fw := f.ipt.rules("filter", "FORWARD")
	if !strings.Contains(fw[0], "CHOIR-GUEST-") {
		t.Fatalf("setup: the base jumps did not land above the service's drops: %v", fw)
	}
	// From the service, to the service, and from a COMPUTER's tap to the
	// service (new and established): the computer's broad ACCEPT must not
	// carry a packet to it.
	f.assertNothingForwardsToOrFromTheService("base jumps above the drops", comp, compG)
	if v := f.ipt.verdict("FORWARD", fakePacket{in: comp, out: tapNameForVMID("service-probe"), src: compG, dst: "10.200.0.2", proto: "tcp", dport: "8085"}); v != "ACCEPT" {
		t.Logf("filter FORWARD alone says %s for computer->service (the mangle drops make it moot)", v)
	}
}

// Every refused service reattach leaves through one exit that reconciles the
// tap from what is known: its record's policy, the closed rules without one,
// the total close without an address.
func TestEveryRefusedServiceReattachReconcilesItsTap(t *testing.T) {
	cases := map[string]struct {
		hostURL func(f *svcFixture) string
		setup   func(f *svcFixture)
		total   bool // the total close (no guest address); otherwise the record's policy
	}{
		"empty host url":   {hostURL: func(*svcFixture) string { return "" }, total: true},
		"no pid file":      {hostURL: func(f *svcFixture) string { return f.mgr.GetVM("service-probe").HostURL }},
		"pid gone":         {hostURL: func(f *svcFixture) string { return f.mgr.GetVM("service-probe").HostURL }, setup: func(f *svcFixture) { _ = f.mgr.savePID("service-probe", 2147483000) }},
		"witness mismatch": {hostURL: func(f *svcFixture) string { return f.mgr.GetVM("service-probe").HostURL }, setup: func(f *svcFixture) { f.mu.Lock(); f.tokens[f.pid]++; f.mu.Unlock() }},
	}
	for name, c := range cases {
		f := newSvcFixture(t)
		f.mustBoot(f.cfg)
		url := c.hostURL(f)
		if c.setup != nil {
			c.setup(f)
		}
		if name == "no pid file" {
			_ = os.Remove(filepath.Join(f.mgr.vmStateDir("service-probe"), "firecracker.pid"))
		}
		tap := tapNameForVMID("service-probe")
		f.mgr.hostNet.removeTap(tap) // what the refusal must put back
		m2 := f.restart()
		vm := "service-probe"
		if _, err := m2.ReattachVM(vm, url, 0); err == nil {
			t.Fatalf("%s: adopted", name)
		}
		in := f.serviceRulesIn("filter", "INPUT")
		if c.total {
			if len(in) != 1 {
				t.Errorf("%s: INPUT = %v, want the one total drop", name, in)
			}
		} else if len(in) != 4 {
			t.Errorf("%s: INPUT = %v, want the record's policy", name, in)
		}
		if len(f.serviceRulesIn("filter", "FORWARD")) != 2 {
			t.Errorf("%s: FORWARD drops missing", name)
		}
	}
}

// --- fifth review (seat 2) ---

// forwardVerdict is what a forwarded packet meets: the mangle FORWARD chain
// (which runs before the filter table), then filter FORWARD.
func (f *svcFixture) forwardVerdict(p fakePacket) string {
	for _, r := range f.nf.chains["iptables/mangle/FORWARD"] {
		fields := strings.Fields(r)
		match, drop := true, false
		for i := 0; i+1 < len(fields); i++ {
			switch fields[i] {
			case "-i":
				match = match && p.in == fields[i+1]
			case "-o":
				match = match && p.out == fields[i+1]
			case "-j":
				drop = fields[i+1] == "DROP"
			}
		}
		if match && drop {
			return "DROP"
		}
	}
	return f.ipt.verdict("FORWARD", p)
}

// assertNothingForwardsToOrFromTheService: from the tap, to it, and from a
// computer's tap to it (new and established), whatever order the rules went in.
func (f *svcFixture) assertNothingForwardsToOrFromTheService(why, compTap, compGuest string) {
	t := f.t
	t.Helper()
	svc := tapNameForVMID("service-probe")
	sg, _ := f.mgr.guestAndHostIP(f.hostPortOf(t))
	for _, p := range []fakePacket{
		{in: svc, src: sg, dst: "93.184.216.34", proto: "tcp", dport: "443"},
		{in: svc, src: sg, dst: "93.184.216.34", proto: "tcp", sport: "8085", dport: "443", state: "ESTABLISHED"},
		{in: "eth0", out: svc, src: "93.184.216.34", dst: sg, proto: "tcp", dport: "8085"},
		{in: "eth0", out: svc, src: "93.184.216.34", dst: sg, proto: "tcp", dport: "8085", state: "ESTABLISHED"},
		{in: compTap, out: svc, src: compGuest, dst: sg, proto: "tcp", dport: "8085"},
		{in: compTap, out: svc, src: compGuest, dst: sg, proto: "tcp", dport: "8085", state: "ESTABLISHED"},
		{in: compTap, out: svc, src: compGuest, dst: sg, proto: "icmp"},
	} {
		if v := f.forwardVerdict(p); v != "DROP" {
			t.Errorf("%s: forwarding %+v = %s, want DROP", why, p, v)
		}
	}
	// And a computer's own egress is not touched by any of it.
	if v := f.forwardVerdict(fakePacket{in: compTap, src: compGuest, dst: "93.184.216.34", proto: "tcp", dport: "443"}); v != "ACCEPT" {
		t.Errorf("%s: the computer's own egress = %s, want ACCEPT", why, v)
	}
}

func (f *svcFixture) removeBaseJumps() {
	for _, r := range f.ipt.rules("filter", "FORWARD") {
		if strings.Contains(r, "CHOIR-GUEST-") {
			if _, err := f.ipt.run(append([]string{"-D", "FORWARD"}, strings.Fields(strings.TrimPrefix(r, "-A FORWARD "))...)...); err != nil {
				f.t.Fatal(err)
			}
		}
	}
}

// B2: "nothing forwards to or from a service tap" is true by construction, in
// any order of computer boots, base rebuilds and flushes of FORWARD.
func TestNothingForwardsToOrFromAServiceTapInAnyOrder(t *testing.T) {
	for name, order := range map[string]func(f *svcFixture) (tap, guest string){
		"computer boots after the service": func(f *svcFixture) (string, string) {
			f.mustBoot(f.cfg)
			tap, g, _ := f.computerTap(vmC1, 9301)
			return tap, g
		},
		"base jumps removed, then the base re-ensured above the drops": func(f *svcFixture) (string, string) {
			tap, g, _ := f.computerTap(vmC1, 9301)
			f.mustBoot(f.cfg)
			f.removeBaseJumps()
			h := f.mgr.hostNet
			h.mu.Lock()
			_ = h.ensureBaseLocked()
			h.mu.Unlock()
			if fw := f.ipt.rules("filter", "FORWARD"); !strings.Contains(fw[0], "CHOIR-GUEST-") {
				f.t.Fatalf("setup: the jumps did not land first: %v", fw)
			}
			return tap, g
		},
		"FORWARD flushed, then a computer boots, then the service is re-ensured": func(f *svcFixture) (string, string) {
			f.mustBoot(f.cfg)
			if _, err := f.ipt.run("-F", "FORWARD"); err != nil {
				f.t.Fatal(err)
			}
			tap, g, _ := f.computerTap(vmC1, 9301) // ensureBase puts the jumps first
			return tap, g
		},
		"FORWARD flushed, base then computer then service": func(f *svcFixture) (string, string) {
			tap, g, _ := f.computerTap(vmC1, 9301)
			f.mustBoot(f.cfg)
			if _, err := f.ipt.run("-F", "FORWARD"); err != nil {
				f.t.Fatal(err)
			}
			_ = f.mgr.net().ensureBase()
			if err := f.mgr.net().ensureTap(tap, g); err != nil {
				f.t.Fatal(err)
			}
			sg, _ := f.mgr.guestAndHostIP(f.hostPortOf(f.t))
			if err := f.mgr.net().ensureServiceTap(tapNameForVMID("service-probe"), sg, 8085); err != nil {
				f.t.Fatal(err)
			}
			return tap, g
		},
		"the filter FORWARD drops are gone altogether": func(f *svcFixture) (string, string) {
			f.mustBoot(f.cfg)
			tap, g, _ := f.computerTap(vmC1, 9301)
			for _, r := range f.serviceRulesIn("filter", "FORWARD") {
				if _, err := f.ipt.run(append([]string{"-D", "FORWARD"}, strings.Fields(strings.TrimPrefix(r, "-A FORWARD "))...)...); err != nil {
					f.t.Fatal(err)
				}
			}
			return tap, g
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSvcFixture(t)
			tap, g := order(f)
			f.assertNothingForwardsToOrFromTheService(name, tap, g)
		})
	}
}

// B1: a positively claimed service whose policy cannot be installed is a Start
// error; a computer's seeding failure stays a warning, as it was.
func TestStartFailsWhenAClaimedServiceCannotBeFiltered(t *testing.T) {
	setup := func(t *testing.T) *svcFixture {
		f := newSvcFixture(t)
		rec := f.cfg.Service.Record()
		if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
			t.Fatal(err)
		}
		f.ip.links[tapNameForVMID("service-probe")] = "10.200.7.1/30"
		return f
	}
	t.Run("the egress and IPv6 installer fails", func(t *testing.T) {
		f := setup(t)
		f.nf.fail = func(call string) bool { return strings.Contains(call, "ip6tables") }
		if err := f.mgr.Start(); err == nil {
			f.mgr.StopHealthChecks()
			t.Fatal("Start succeeded with a claimed service tap and no IPv6 drop")
		}
	})
	t.Run("the service's policy cannot be installed", func(t *testing.T) {
		f := setup(t)
		f.ipt.fail = func(args []string) bool { return len(args) > 1 && args[0] == "-I" && args[1] == "INPUT" }
		if err := f.mgr.Start(); err == nil {
			f.mgr.StopHealthChecks()
			t.Fatal("Start succeeded with a claimed service tap unfiltered")
		}
	})
	t.Run("the mangle forward drops cannot be installed", func(t *testing.T) {
		f := setup(t)
		f.nf.fail = func(call string) bool { return strings.Contains(call, "mangle -I FORWARD") }
		if err := f.mgr.Start(); err == nil {
			f.mgr.StopHealthChecks()
			t.Fatal("Start succeeded without the forward drops")
		}
	})
	t.Run("a computer's seeding failure is a warning, as today", func(t *testing.T) {
		f := newSvcFixture(t)
		root := filepath.Join(f.state, "computers-only")
		f.mgr.cfg.StateDir = root
		mkVMDir(t, root, vmC1, "epoch")
		f.ip.links[tapNameForVMID(vmC1)] = "10.200.8.1/30"
		f.ipt.fail = func(args []string) bool { return len(args) > 1 && args[0] == "-A" && args[1] == guestTapsChain }
		if err := f.mgr.Start(); err != nil {
			t.Fatalf("a computer's seed failure stopped Start: %v", err)
		}
		f.mgr.StopHealthChecks()
	})
}

// --- sixth review (seat 2), non-blocking ---

func (f *svcFixture) mangleForward() []string { return f.nf.chains["iptables/mangle/FORWARD"] }

// nb1: a service reattach whose policy cannot be installed is an error and the
// instance is not tracked; a refused one whose close fails returns that too.
func TestServiceReattachWithAFailingPolicyIsAnError(t *testing.T) {
	f := newSvcFixture(t)
	inst := f.mustBoot(f.cfg)
	m2 := f.restart()
	f.mgr.hostNet.removeTap(tapNameForVMID("service-probe"))
	f.ipt.fail = func(args []string) bool { return len(args) > 1 && args[0] == "-I" && args[1] == "INPUT" }
	if _, err := m2.ReattachVM("service-probe", inst.HostURL, 0); err == nil {
		t.Fatal("a service whose policy could not be installed was adopted")
	}
	if m2.GetVM("service-probe") != nil || !processExists(inst.PID) {
		t.Fatal("the failed reattach tracked or killed the process")
	}
	f.ipt.fail = nil
	if _, err := f.restart().ReattachVM("service-probe", inst.HostURL, 0); err != nil {
		t.Fatalf("the control: %v", err)
	}
	if len(f.serviceRulesIn("filter", "INPUT")) != 4 {
		t.Fatal("a successful reattach did not install the record's policy")
	}

	// A refused reattach whose close also fails says so.
	g := newSvcFixture(t)
	_ = os.MkdirAll(g.mgr.vmStateDir("service-probe"), 0o750)
	closeAttempts := 0
	svcTap := tapNameForVMID("service-probe")
	g.ipt.fail = func(args []string) bool {
		if len(args) > 3 && args[0] == "-I" && args[1] == "INPUT" && strings.Contains(strings.Join(args, " "), "-i "+svcTap) {
			closeAttempts++ // the closed rules of this tap: the close branch itself
			return true
		}
		return false
	}
	guest, _ := g.mgr.guestAndHostIP(9100)
	_, err := g.mgr.ReattachVM("service-probe", "http://"+guest+":8085", 0)
	if closeAttempts == 0 {
		t.Fatal("the refused reattach never reached the close branch")
	}
	if err == nil || !strings.Contains(err.Error(), "close") {
		t.Fatalf("a refused reattach whose close failed: %v, want both errors", err)
	}
}

// nb3: a partly installed mangle drop does not survive a failed launch.
func TestFailedLaunchRemovesAPartlyInstalledMangleDrop(t *testing.T) {
	f := newSvcFixture(t)
	n := 0
	f.nf.fail = func(call string) bool {
		if strings.Contains(call, "mangle -I FORWARD") {
			n++
			return n == 2 // the first drop lands, the second does not
		}
		return false
	}
	if _, err := bootService(f.mgr, f.cfg); err == nil {
		t.Fatal("boot succeeded")
	}
	if got := f.mangleForward(); len(got) != 0 {
		t.Fatalf("mangle FORWARD after a failed launch = %v", got)
	}
	// And the direct call rolls itself back.
	g := newSvcFixture(t)
	m := 0
	g.nf.fail = func(call string) bool {
		if strings.Contains(call, "mangle -I FORWARD") {
			m++
			return m == 2
		}
		return false
	}
	guest, _ := g.mgr.guestAndHostIP(9100)
	if err := g.mgr.net().ensureServiceTap(tapNameForVMID("service-probe"), guest, 8085); err == nil {
		t.Fatal("a failed insertion was not reported")
	}
	if got := g.mangleForward(); len(got) != 0 {
		t.Fatalf("a partial mangle install stayed: %v", got)
	}
}

// nb3: "leaves nothing" includes mangle FORWARD, after stop and after failures.
func TestStopAndFailuresLeaveNothingInMangleForward(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	if len(f.mangleForward()) != 2 {
		t.Fatalf("mangle FORWARD while running = %v", f.mangleForward())
	}
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if len(f.mangleForward()) != 0 {
		t.Fatalf("mangle FORWARD after stop = %v", f.mangleForward())
	}
	g := newSvcFixture(t)
	g.mgr.firecrackerStarter = func(string, []string) error { return os.ErrPermission }
	_, _ = bootService(g.mgr, g.cfg)
	if len(g.mangleForward()) != 0 {
		t.Fatalf("mangle FORWARD after a failed launch = %v", g.mangleForward())
	}
}

// nb4: a claimed, live service tap whose address the pool parser does not
// return is a Start error, never a silent skip.
func TestStartFailsForAClaimedServiceTapWithNoPoolAddress(t *testing.T) {
	f := newSvcFixture(t)
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	f.ip.links[tapNameForVMID("service-probe")] = "192.168.77.1/30" // not in the guest pool
	if err := f.mgr.Start(); err == nil {
		f.mgr.StopHealthChecks()
		t.Fatal("Start skipped a claimed, live service tap it could not address")
	}
	// The same tap with no address at all.
	g := newSvcFixture(t)
	if err := g.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	g.ip.links[tapNameForVMID("service-probe")] = ""
	if err := g.mgr.Start(); err == nil {
		g.mgr.StopHealthChecks()
		t.Fatal("Start skipped a claimed, live service tap with no address")
	}
}

// --- seventh review (seat 2) ---

// ensureServiceForward is idempotent and rolls back only what it inserted: a
// failed re-apply never strips an intact pair an earlier install owns.
func TestMangleForwardEnsureRollsBackOnlyWhatItInserted(t *testing.T) {
	f := newSvcFixture(t)
	tap := tapNameForVMID("service-probe")
	g := f.mgr.net().egress
	if err := g.ensureServiceForward(tap); err != nil {
		t.Fatal(err)
	}
	pair := append([]string(nil), f.mangleForward()...)
	if len(pair) != 2 {
		t.Fatalf("pair = %v", pair)
	}
	// A re-apply over an intact pair inserts nothing, so even an insert that
	// would fail changes nothing.
	f.nf.fail = func(call string) bool { return strings.Contains(call, "mangle -I FORWARD") }
	if err := g.ensureServiceForward(tap); err != nil {
		t.Fatalf("a re-apply over an intact pair: %v", err)
	}
	if got := f.mangleForward(); strings.Join(got, "|") != strings.Join(pair, "|") {
		t.Fatalf("a re-apply changed the pair: %v -> %v", pair, got)
	}
	// One of the two present, the missing insert fails: the present one stays.
	f.nf.fail = nil
	f.nf.chains["iptables/mangle/FORWARD"] = []string{pair[0]}
	f.nf.fail = func(call string) bool { return strings.Contains(call, "mangle -I FORWARD") }
	if err := g.ensureServiceForward(tap); err == nil {
		t.Fatal("a failed insertion was not reported")
	}
	if got := f.mangleForward(); len(got) != 1 || got[0] != pair[0] {
		t.Fatalf("the pre-existing rule was removed by a failed re-apply: %v", got)
	}
	// And the other one.
	f.nf.fail = nil
	f.nf.chains["iptables/mangle/FORWARD"] = []string{pair[1]}
	f.nf.fail = func(call string) bool { return strings.Contains(call, "mangle -I FORWARD") }
	if err := g.ensureServiceForward(tap); err == nil {
		t.Fatal("a failed insertion was not reported")
	}
	if got := f.mangleForward(); len(got) != 1 || got[0] != pair[1] {
		t.Fatalf("the pre-existing rule was removed: %v", got)
	}
	// What THIS call inserted is rolled back when a later insert fails.
	f.nf.fail = nil
	f.nf.chains["iptables/mangle/FORWARD"] = nil
	n := 0
	f.nf.fail = func(call string) bool {
		if strings.Contains(call, "mangle -I FORWARD") {
			n++
			return n == 2
		}
		return false
	}
	if err := g.ensureServiceForward(tap); err == nil {
		t.Fatal("not reported")
	}
	if got := f.mangleForward(); len(got) != 0 {
		t.Fatalf("a rule this call inserted was left behind: %v", got)
	}
}

// A mis-addressed claimed service tap: the total close is applied before the
// Start error, so the packet path is closed too.
func TestMisaddressedClaimedServiceTapIsClosedBeforeTheError(t *testing.T) {
	f := newSvcFixture(t)
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	tap := tapNameForVMID("service-probe")
	f.ip.links[tap] = "192.168.77.1/30"
	if err := f.mgr.Start(); err == nil {
		f.mgr.StopHealthChecks()
		t.Fatal("Start succeeded")
	}
	in := f.serviceRulesIn("filter", "INPUT")
	if len(in) != 1 || !strings.Contains(in[0], "-i "+tap) || !strings.HasSuffix(in[0], "-j DROP") {
		t.Fatalf("INPUT = %v, want the one total drop", in)
	}
	if len(f.mangleForward()) != 2 {
		t.Fatalf("mangle FORWARD = %v", f.mangleForward())
	}
}

// A link listing that fails while services are claimed is a Start error.
func TestStartFailsWhenLinksCannotBeListedWhileServicesAreClaimed(t *testing.T) {
	f := newSvcFixture(t)
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	f.ip.links[tapNameForVMID("service-probe")] = "10.200.7.1/30"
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
		t.Fatal("Start skipped the address check although the links could not be listed")
	}
	if !strings.Contains(err.Error(), "list the host's links") {
		t.Fatalf("the error does not name the link listing: %v", err)
	}
}

// reconcileTapIsolation has one caller (the non-service path of reattach); its
// service branch returns the error rather than logging it.
func TestReconcileTapIsolationReturnsAServiceBranchError(t *testing.T) {
	f := newSvcFixture(t)
	f.ipt.fail = func(args []string) bool { return len(args) > 1 && args[0] == "-I" && args[1] == "INPUT" }
	guest, _ := f.mgr.guestAndHostIP(9100)
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.reconcileTapIsolation("service-probe", "http://"+guest+":8085"); err == nil {
		t.Fatal("a failure to install a service's policy was only logged")
	}
}

// The question "are services claimed?" is answered from the claims BEFORE any
// fallible firewall call: a failure of the chain call, whatever order it comes
// in, is a Start error with a claimed service and a warning without one.
func TestStartChainFailureIsFatalOnlyWithAClaimedService(t *testing.T) {
	failChain := func(f *svcFixture) {
		if _, err := f.ipt.runWithNew("-N", guestTapsChain); err != nil { // present, so -N says "exists" ...
			t.Fatal(err)
		}
		f.ipt.fail = func(args []string) bool { // ... and listing it fails: the chain cannot be ensured
			return len(args) > 1 && args[0] == "-S" && args[1] == guestTapsChain
		}
	}
	// A claimed service, live and addressed: the seven-step sequence.
	f := newSvcFixture(t)
	rec := f.cfg.Service.Record()
	if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	f.ip.links[tapNameForVMID("service-probe")] = "10.200.7.1/30"
	failChain(f)
	err := f.mgr.Start()
	if err == nil {
		f.mgr.StopHealthChecks()
		t.Fatal("Start succeeded with a claimed service tap and a failing chain call")
	}
	if !strings.Contains(err.Error(), "1 service tap(s) known") {
		t.Fatalf("the error does not say what made it fatal: %v", err)
	}
	// The same failure with no claimed service is a warning, as on main.
	g := newSvcFixture(t)
	root := filepath.Join(g.state, "computers-only")
	g.mgr.cfg.StateDir = root
	mkVMDir(t, root, vmC1, "epoch")
	g.ip.links[tapNameForVMID(vmC1)] = "10.200.8.1/30"
	failChain(g)
	if err := g.mgr.Start(); err != nil {
		t.Fatalf("a chain failure with no claimed service stopped Start: %v", err)
	}
	g.mgr.StopHealthChecks()
	// A service that is stopped (a directory, no live tap) filters nothing: the
	// failure is a warning, as on main.
	h := newSvcFixture(t)
	if err := h.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	failChain(h)
	if err := h.mgr.Start(); err != nil {
		t.Fatalf("a stopped service made a chain failure fatal: %v", err)
	}
	h.mgr.StopHealthChecks()
}
