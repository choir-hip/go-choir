package vmmanager

// Station W1 of docs/design/service-vm-worker-slice-2026-12-07.md section 5:
// the reach compiler. Failure list (5.7), written before the code:
//
//	F6r  after boot, reattach, reconcileAtStart, a firewall rebuild, a computer
//	     booting on the same host and a rebuilt global chain, the rules of a reach
//	     tap equal the compiled set exactly (TestReachRuleSetIsStableOnEveryPath).
//	W1-1 a zero reach compiles to S3b's set byte for byte (TestReachW1ZeroIsS3b,
//	     and TestServiceTapAloneIsClosed for the live ruleset); the computer
//	     constructor's output is unchanged (TestReachW1ComputerRulesUnchanged).
//	W1-2 what a guest may send and what it may not (TestReachW1Packets: Go, over
//	     the recording firewall's verdicts; the kernel's own evaluation is
//	     scripts/proofs/service-reach-netns.sh, run on Linux only).
//	W1-3 each layer alone gives the same answers (TestReachW1EachLayerAlone).
//	W1-4 a failure at each install step is a Start error that leaves no rule
//	     or chain of the reach and boots nothing (TestReachW1FailureAtEveryStep,
//	     TestReachW1FailedLaunchBootsNothing).
//	W1-5 stop and a failed start remove the chain and jump; the sweep removes
//	     the chain of a vanished tap and no other chain (TestReachW1StopAndSweep).
//	W1-6 an invalid reach or no record is the closed variant; a changed reach is
//	     a digest change (refused invalid_launch by the manager) (TestReachW1InvalidAndMissingRecordsAreClosed).
//	W1-7 the parser compares a multiport rule equal to its own listing
//	     (TestReachW1RuleKeyOfAListedMultiport; real binary: service_reach_netns_linux_test.go).
//	W1-8 Within: refused before any effect by internal/vmctl
//	     TestR7SiteRefusesReachBeyondTheCeilingBeforeAnyEffect (R7), run with that package.

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

var workerReach = sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}}

const reachPublic = "93.184.216.34"

func newReachFixture(t *testing.T, reach sc.ServiceReach) *svcFixture {
	t.Helper()
	f := newSvcFixture(t)
	f.cfg.Service.Reach = reach
	f.cfg.Service.LaunchDigest = f.cfg.Service.launch().Digest()
	return f
}

func (f *svcFixture) mangleChainRules(chain string) []string {
	return f.nf.chains["iptables/mangle/"+chain]
}

// mangleWalk runs a packet through a mangle chain the way the kernel does:
// DROP ends it, RETURN leaves the chain, a jump enters another.
func (f *svcFixture) mangleWalk(chain string, p fakePacket, depth int) (string, bool) {
	if depth > 8 {
		return "loop", true
	}
	for _, r := range f.mangleChainRules(chain) {
		rule := makeFakeRule(strings.Fields(r))
		if rule.opaque {
			f.t.Fatalf("the test cannot model the mangle rule %q", r)
		}
		if !fakeMatches(rule.fields, p) {
			continue
		}
		switch tgt := fakeTarget(rule.fields); tgt {
		case "DROP", "ACCEPT":
			return tgt, true
		case "RETURN":
			return "", false
		default:
			if _, ok := f.nf.chains["iptables/mangle/"+tgt]; ok {
				if v, done := f.mangleWalk(tgt, p, depth+1); done {
					return v, true
				}
			}
		}
	}
	return "", false
}

// reachVerdict: what a forwarded packet meets, mangle FORWARD first.
func (f *svcFixture) reachVerdict(p fakePacket) string {
	if v, done := f.mangleWalk("FORWARD", p, 0); done {
		return v
	}
	return f.ipt.verdict("FORWARD", p)
}

func (f *svcFixture) reachSnapshot() string {
	tap := tapNameForVMID("service-probe")
	var b strings.Builder
	b.WriteString(f.ipt.ordered(f.names(nil)))
	for _, c := range []string{"FORWARD", serviceChainName(tap)} {
		fmt.Fprintf(&b, "mangle/%s\n", strings.ReplaceAll(c, tap, "<S>"))
		for _, r := range f.mangleChainRules(c) {
			r = strings.ReplaceAll(r, tap, "<S>")
			for from, to := range f.names(nil) {
				r = strings.ReplaceAll(r, from, to)
			}
			fmt.Fprintf(&b, "  %s\n", r)
		}
	}
	return b.String()
}

// forwardBattery is every forwarded packet the tests ask about, and what each
// must meet: ACCEPT for what the reach grants, DROP for the rest.
func (f *svcFixture) forwardBattery() (packets []fakePacket, want []string, notGlobal []bool) {
	g, _ := f.mgr.guestAndHostIP(f.hostPortOf(f.t))
	tap := tapNameForVMID("service-probe")
	add := func(w string, global bool, p fakePacket) {
		p.in, p.src = tap, g
		if p.src == "" {
			p.src = g
		}
		packets, want, notGlobal = append(packets, p), append(want, w), append(notGlobal, global)
	}
	for _, port := range []string{"443", "80", "53"} {
		add("ACCEPT", false, fakePacket{dst: reachPublic, proto: "tcp", sport: "40000", dport: port})
	}
	add("ACCEPT", false, fakePacket{dst: reachPublic, proto: "udp", sport: "40000", dport: "53"})
	for _, port := range []string{"22", "8080", "25", "8085", "8089", "1", "65535"} {
		add("DROP", false, fakePacket{dst: reachPublic, proto: "tcp", sport: "40000", dport: port})
	}
	for _, port := range []string{"123", "443", "80", "5353"} {
		add("DROP", false, fakePacket{dst: reachPublic, proto: "udp", sport: "40000", dport: port})
	}
	add("DROP", false, fakePacket{dst: reachPublic, proto: "icmp"})
	for _, src := range []string{"10.200.9.9", "127.0.0.1", "192.0.2.1"} {
		p := fakePacket{src: src, dst: reachPublic, proto: "tcp", sport: "40000", dport: "443"}
		packets = append(packets, p)
		want, notGlobal = append(want, "DROP"), append(notGlobal, false)
		packets[len(packets)-1].in = tap
	}
	// Another guest's address: the pool is dropped by the base chain (filter);
	// in production the global chain drops it before routing as well.
	add("DROP", true, fakePacket{dst: "10.201.0.2", proto: "tcp", sport: "40000", dport: "443"})
	// Towards the tap: new flows dropped, replies carried.
	packets = append(packets,
		fakePacket{in: "eth0", out: tap, src: reachPublic, dst: g, proto: "tcp", dport: "40000"},
		fakePacket{in: "vm-zzzzzzzzzzzz", out: tap, src: "10.201.0.2", dst: g, proto: "tcp", dport: "8085"},
		fakePacket{in: "eth0", out: tap, src: reachPublic, dst: g, proto: "tcp", sport: "443", dport: "40000", state: "ESTABLISHED"},
	)
	want = append(want, "DROP", "DROP", "ACCEPT")
	notGlobal = append(notGlobal, false, false, false)
	return
}

func (f *svcFixture) answers() []string {
	pk, _, _ := f.forwardBattery()
	out := make([]string, len(pk))
	for i, p := range pk {
		out[i] = f.reachVerdict(p)
	}
	return out
}

// --- W1-1 -----------------------------------------------------------------------

func TestReachW1ZeroIsS3b(t *testing.T) {
	tap, g := "vm-0abcdefghijk", "10.200.0.2"
	tap = "vm-0abcdefg2345"
	c := "go-choir-vm-" + tap
	got := serviceTapPolicy(tap, g, 8085, sc.ServiceReach{})
	join := func(specs [][]string) string {
		var l []string
		for _, s := range specs {
			l = append(l, strings.Join(s, " "))
		}
		return strings.Join(l, "\n")
	}
	if want := strings.Join([]string{
		"! -s 10.200.0.2/32 -i " + tap + " -m comment --comment " + c + " -j DROP",
		"-i " + tap + " -m conntrack ! --ctstate ESTABLISHED -m comment --comment " + c + " -j DROP",
		"-i " + tap + " -p tcp -m tcp ! --sport 8085 -m comment --comment " + c + " -j DROP",
		"! -p tcp -i " + tap + " -m comment --comment " + c + " -j DROP"}, "\n"); join(got.input) != want {
		t.Fatalf("input:\n%s\nwant\n%s", join(got.input), want)
	}
	drops := "-i " + tap + " -m comment --comment " + c + " -j DROP\n-o " + tap + " -m comment --comment " + c + " -j DROP"
	if join(got.filterFwd) != drops || join(got.mangleFwd) != drops {
		t.Fatalf("forward drops: %q / %q", join(got.filterFwd), join(got.mangleFwd))
	}
	if got.hasReach() || len(got.guestTaps) != 0 || len(got.masq) != 0 || got.chain != "" {
		t.Fatalf("a zero reach compiled something more: %+v", got)
	}
	// An invalid reach, the closed variant and the total close are never a reach.
	for name, rs := range map[string]tapRuleSet{
		"invalid": serviceTapPolicy(tap, g, 8085, sc.ServiceReach{PublicUDP: []int{53}}),
		"closed":  serviceTapPolicy(tap, g, 0, workerReach),
		"total":   serviceTapPolicy(tap, "", 8085, workerReach),
	} {
		if rs.hasReach() || len(rs.guestTaps) != 0 || len(rs.masq) != 0 {
			t.Errorf("%s compiled a reach: %+v", name, rs)
		}
	}
}

func TestReachW1ComputerRulesUnchanged(t *testing.T) {
	got := tapNATSpecs("vm-abcdefgh2345", "10.200.0.1", "10.200.0.2", 9301, 8085, 5353)
	var lines []string
	for _, s := range got {
		lines = append(lines, s.chain+" "+strings.Join(s.spec, " "))
	}
	if len(lines) == 0 || lines[0] != "POSTROUTING -s 10.200.0.0/30 ! -d 10.200.0.0/30 -m comment --comment go-choir-vm-vm-abcdefgh2345 -j MASQUERADE" {
		t.Fatalf("the computer's masquerade changed: %q", lines)
	}
	if lines[1] != "OUTPUT -d 127.0.0.1/32 -p tcp -m tcp --dport 9301 -m comment --comment go-choir-vm-vm-abcdefgh2345 -j DNAT --to-destination 10.200.0.2:8085" {
		t.Fatalf("the computer's OUTPUT DNAT changed: %q", lines[1])
	}
}

// --- the compiled set, golden -----------------------------------------------------

func TestReachCompiledSetIsTheDesigns(t *testing.T) {
	f := newReachFixture(t, workerReach)
	f.mustBoot(f.cfg)
	want := `filter/INPUT
  ! -s <SG>/32 -i <S> -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> -m conntrack ! --ctstate ESTABLISHED -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> -p tcp -m tcp ! --sport 8085 -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> ! -p tcp -m comment --comment go-choir-vm-<S> -j DROP
filter/FORWARD
  -o vm-+ -m comment --comment go-choir-guest -j CHOIR-GUEST-RET
  -i vm-+ -m comment --comment go-choir-guest -j CHOIR-GUEST-FWD
filter/CHOIR-GUEST-TAPS
  -s <SG>/32 -i <S> -p tcp -m multiport --dports 53,80,443 -m comment --comment go-choir-vm-<S> -j ACCEPT
  -s <SG>/32 -i <S> -p udp -m udp --dport 53 -m comment --comment go-choir-vm-<S> -j ACCEPT
nat/PREROUTING
nat/OUTPUT
nat/POSTROUTING
  -s <SG>/30 ! -d <SG>/30 -m comment --comment go-choir-vm-<S> -j MASQUERADE
mangle/FORWARD
  -i <S> -m comment --comment go-choir-vm-<S> -j CHOIR-SVC-<S>
  -o <S> -m conntrack ! --ctstate RELATED,ESTABLISHED -m comment --comment go-choir-vm-<S> -j DROP
mangle/CHOIR-SVC-<S>
  ! -s <SG>/32 -m comment --comment go-choir-vm-<S> -j DROP
  -p tcp -m multiport --dports 53,80,443 -m comment --comment go-choir-vm-<S> -j RETURN
  -p udp -m udp --dport 53 -m comment --comment go-choir-vm-<S> -j RETURN
  -m comment --comment go-choir-vm-<S> -j DROP
`
	got := f.reachSnapshot()
	// The masquerade names the guest's /30 by its network address: pin it, for this tap only.
	sg, _ := f.mgr.guestAndHostIP(f.hostPortOf(t))
	_, subnet, err := net.ParseCIDR(sg + "/30")
	if err != nil {
		t.Fatal(err)
	}
	want = strings.ReplaceAll(want, "-s <SG>/30 ! -d <SG>/30", "-s "+subnet.String()+" ! -d "+subnet.String())
	if got != want {
		t.Fatalf("compiled set:\n%s\nwant\n%s", got, want)
	}
	// Names with no dns: only the tcp ports, no udp rule anywhere.
	g := newReachFixture(t, sc.ServiceReach{PublicTCP: []int{443}})
	g.mustBoot(g.cfg)
	if s := g.reachSnapshot(); strings.Contains(s, "udp") || !strings.Contains(s, "--dports 443") {
		t.Fatalf("a reach without dns:\n%s", s)
	}
}

// --- W1-2 -------------------------------------------------------------------------

func TestReachW1Packets(t *testing.T) {
	f := newReachFixture(t, workerReach)
	f.mustBoot(f.cfg)
	pk, want, _ := f.forwardBattery()
	for i, p := range pk {
		got := f.reachVerdict(p)
		if want[i] == "ACCEPT" && got != "ACCEPT" || want[i] == "DROP" && got != "DROP" {
			t.Errorf("FORWARD %+v = %s, want %s", p, got, want[i])
		}
	}
	// INPUT: nothing the guest starts reaches a host socket, on any address or port.
	_, hostIP := f.mgr.guestAndHostIP(f.hostPortOf(t))
	for _, dst := range []string{hostIP, "127.0.0.1", "192.0.2.10", "203.0.113.7", "10.0.0.1"} {
		for _, proto := range []string{"tcp", "udp"} {
			for _, port := range []string{"22", "53", "80", "443", "8082", "8085", "8089", "9000"} {
				p := f.svcPacket(dst, proto, "40000", port, "")
				if v := f.ipt.verdict("INPUT", p); v != "DROP" {
					t.Errorf("INPUT %s %s:%s = %s, want DROP", proto, dst, port, v)
				}
			}
		}
		if v := f.ipt.verdict("INPUT", f.svcPacket(dst, "icmp", "", "", "")); v != "DROP" {
			t.Errorf("INPUT icmp %s = %s", dst, v)
		}
	}
	// The health reply still comes back.
	if v := f.ipt.verdict("INPUT", f.svcPacket(hostIP, "tcp", "8085", "51234", "ESTABLISHED")); v == "DROP" {
		t.Error("the health reply is dropped")
	}
}

// --- W1-3 -------------------------------------------------------------------------

func TestReachW1EachLayerAlone(t *testing.T) {
	base := func() (*svcFixture, []string) {
		f := newReachFixture(t, workerReach)
		f.mustBoot(f.cfg)
		return f, f.answers()
	}
	tap := tapNameForVMID("service-probe")
	t.Run("filter layer alone: the whole mangle layer deleted", func(t *testing.T) {
		f, before := base()
		// The whole mangle layer goes: the jump and the reply drop.
		for _, r := range f.mangleChainRules("FORWARD") {
			if strings.Contains(r, tap) {
				if _, err := f.nf.run("iptables", append([]string{"-t", "mangle", "-D", "FORWARD"}, strings.Fields(r)...)...); err != nil {
					t.Fatal(err)
				}
			}
		}
		if len(f.mangleChainRules("FORWARD")) != 0 {
			t.Fatalf("mangle FORWARD = %v", f.mangleChainRules("FORWARD"))
		}
		for i, a := range f.answers() {
			// Only the filter layer decides now: the answers must equal the full policy's.
			if a != before[i] {
				pk, _, _ := f.forwardBattery()
				t.Errorf("without the mangle layer %+v = %s, with it %s", pk[i], a, before[i])
			}
		}
	})
	t.Run("both filter ACCEPTs deleted: nothing from the tap is forwarded", func(t *testing.T) {
		f, _ := base()
		for _, r := range f.ipt.rules("filter", guestTapsChain) {
			if _, err := f.ipt.run(append([]string{"-D", guestTapsChain}, strings.Fields(strings.TrimPrefix(r, "-A "+guestTapsChain+" "))...)...); err != nil {
				t.Fatal(err)
			}
		}
		pk, _, _ := f.forwardBattery()
		for _, p := range pk {
			if p.in == tap && f.reachVerdict(p) != "DROP" {
				t.Errorf("forwarded with no ACCEPT: %+v", p)
			}
		}
	})
	t.Run("mangle layer alone: a broad ACCEPT at the top of filter FORWARD", func(t *testing.T) {
		f, before := base()
		if _, err := f.ipt.run("-I", "FORWARD", "1", "-i", tap, "-j", "ACCEPT"); err != nil {
			t.Fatal(err)
		}
		pk, _, global := f.forwardBattery()
		for i, a := range f.answers() {
			if global[i] {
				continue // another guest's address: dropped before routing by the global chain (not modeled here)
			}
			if pk[i].out == tap {
				continue // towards the tap: the broad rule is for -i only
			}
			if a != before[i] {
				t.Errorf("with a broad ACCEPT %+v = %s, before %s", pk[i], a, before[i])
			}
		}
	})
}

// --- F6r --------------------------------------------------------------------------

func TestReachRuleSetIsStableOnEveryPath(t *testing.T) {
	f := newReachFixture(t, workerReach)
	f.mustBoot(f.cfg)
	tap := tapNameForVMID("service-probe")
	golden := f.reachSnapshot()
	same := func(why string) {
		t.Helper()
		if got := f.reachSnapshot(); got != golden {
			t.Fatalf("%s: the rule set changed:\n%s\n--- was\n%s", why, got, golden)
		}
	}
	m2 := f.restart()
	m2.hostNet.claims = mustClaims(t, m2)
	if err := m2.hostNet.reconcileAtStart(); err != nil {
		t.Fatal(err)
	}
	same("reconcileAtStart")
	if err := m2.reconcileServiceTapIsolation("service-probe", f.mgr.GetVM("service-probe").HostURL); err != nil {
		t.Fatal(err)
	}
	same("reattach")
	f.computerTap("vm-0123abcd", 9301)
	golden = f.reachSnapshot() // the computer's own rules join the snapshot; the service's must not move
	f.removeBaseJumps()
	h := f.mgr.hostNet
	h.mu.Lock()
	err := h.ensureBaseLocked()
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	same("a firewall rebuild beside a computer")
	f.mgr.hostNet.egress.remove() // the global chain is rebuilt from nothing
	f.mgr.ensureGuestEgressPolicy()
	same("the global chain rebuilt")
	// Lost rules come back exactly: the chain flushed by hand, the ACCEPTs deleted.
	if _, err := f.nf.run("iptables", "-t", "mangle", "-F", serviceChainName(tap)); err != nil {
		t.Fatal(err)
	}
	if err := m2.reconcileServiceTapIsolation("service-probe", f.mgr.GetVM("service-probe").HostURL); err != nil {
		t.Fatal(err)
	}
	same("a flushed chain, repaired at reattach")
	// A second ensure runs no mutation.
	n := len(f.ipt.mutations()) + f.nf.mutations()
	if err := m2.reconcileServiceTapIsolation("service-probe", f.mgr.GetVM("service-probe").HostURL); err != nil {
		t.Fatal(err)
	}
	if after := len(f.ipt.mutations()) + f.nf.mutations(); after != n {
		t.Fatalf("an ensure over an intact reach tap made %d mutations", after-n)
	}
}

// --- W1-4 -------------------------------------------------------------------------

// reachCall: a call that names the tap or its chain and changes or checks a rule.
func reachCall(call, tap string) bool {
	if !strings.Contains(call, tap) && !strings.Contains(call, serviceChainName(tap)) {
		return false
	}
	for _, op := range []string{" -A ", " -I ", " -N ", " -C ", " -D ", " -X ", " -F "} {
		if strings.Contains(" "+call, op) {
			return true
		}
	}
	return false
}

// countReachCalls installs the reach once and returns how many of its calls the
// injection can hit.
func countReachCalls(t *testing.T) int {
	f := newReachFixture(t, workerReach)
	tap := tapNameForVMID("service-probe")
	n := 0
	f.ipt.fail = func(a []string) bool {
		if reachCall(strings.Join(a, " "), tap) {
			n++
		}
		return false
	}
	f.nf.fail = func(c string) bool {
		if reachCall(c, tap) {
			n++
		}
		return false
	}
	f.mustBoot(f.cfg)
	return n
}

func injectAt(f *svcFixture, k int) {
	tap := tapNameForVMID("service-probe")
	n := 0
	hit := func(call string) bool {
		if !reachCall(call, tap) {
			return false
		}
		n++
		return n == k
	}
	f.ipt.fail = func(a []string) bool { return hit(strings.Join(a, " ")) }
	f.nf.fail = hit
}

func (f *svcFixture) assertNoReachStands(why string) {
	f.t.Helper()
	tap := tapNameForVMID("service-probe")
	for _, table := range []string{"filter", "nat"} {
		for chain := range f.ipt.tables[table].chains {
			for _, r := range f.ipt.rules(table, chain) {
				if strings.Contains(r, tap) && (strings.Contains(r, "ACCEPT") || strings.Contains(r, "MASQUERADE")) {
					f.t.Errorf("%s: a permissive rule stands: %s", why, r)
				}
			}
		}
	}
	for key, rules := range f.nf.chains {
		if strings.Contains(key, serviceChainName(tap)) {
			f.t.Errorf("%s: the reach chain stands: %s %v", why, key, rules)
		}
	}
	for _, r := range f.mangleChainRules("FORWARD") {
		if strings.Contains(r, serviceChainName(tap)) || strings.Contains(r, "RELATED,ESTABLISHED") {
			f.t.Errorf("%s: a reach rule stands in mangle FORWARD: %s", why, r)
		}
	}
}

func TestReachW1FailureAtEveryStep(t *testing.T) {
	total := func() int {
		f := newReachFixture(t, workerReach)
		tap := tapNameForVMID("service-probe")
		n := 0
		count := func(c string) bool {
			if reachCall(c, tap) {
				n++
			}
			return false
		}
		f.ipt.fail = func(a []string) bool { return count(strings.Join(a, " ")) }
		f.nf.fail = count
		g, _ := f.mgr.guestAndHostIP(9301)
		if err := f.mgr.net().ensureServiceTapReach(tap, g, 8085, workerReach); err != nil {
			t.Fatal(err)
		}
		return n
	}()
	if total < 20 {
		t.Fatalf("only %d injectable calls: the steps are not being counted", total)
	}
	tap := tapNameForVMID("service-probe")
	for k := 1; k <= total; k++ {
		f := newReachFixture(t, workerReach)
		rec := f.cfg.Service.Record()
		if err := f.mgr.storeLaunchRecord("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1}); err != nil {
			t.Fatal(err)
		}
		g, _ := f.mgr.guestAndHostIP(9301)
		injectAt(f, k)
		err := f.mgr.net().ensureServiceTapReach(tap, g, 8085, workerReach)
		if err == nil {
			t.Errorf("failure at call %d was not an error", k)
			continue
		}
		f.assertNoReachStands(fmt.Sprintf("failure at call %d", k))
		f.ipt.fail, f.nf.fail = nil, nil
		for _, p := range []fakePacket{
			{in: tap, src: g, dst: reachPublic, proto: "tcp", dport: "443"},
			{in: tap, src: g, dst: reachPublic, proto: "udp", dport: "53"},
		} {
			if v := f.reachVerdict(p); v != "DROP" {
				t.Errorf("failure at call %d left %+v = %s", k, p, v)
			}
		}
	}
}

// The close that follows a failed install can fail too: that is said, not hidden.
func TestReachW1ACloseThatAlsoFailsIsReported(t *testing.T) {
	f := newReachFixture(t, workerReach)
	tap := tapNameForVMID("service-probe")
	g, _ := f.mgr.guestAndHostIP(9301)
	n := 0
	from := func(call string) bool {
		if !reachCall(call, tap) {
			return false
		}
		n++
		return n >= 6 // the install fails at its sixth call and every call after fails too
	}
	f.ipt.fail = func(a []string) bool { return from(strings.Join(a, " ")) }
	f.nf.fail = from
	err := f.mgr.net().ensureServiceTapReach(tap, g, 8085, workerReach)
	if err == nil || !strings.Contains(err.Error(), "total close") {
		t.Fatalf("err = %v, want the failed total close named", err)
	}
}

func TestReachW1FailedLaunchBootsNothing(t *testing.T) {
	total := countReachCalls(t)
	for k := 1; k <= total; k++ {
		f := newReachFixture(t, workerReach)
		injectAt(f, k)
		if _, err := bootService(f.mgr, f.cfg); err == nil {
			t.Errorf("failure at call %d: the service booted", k)
			continue
		}
		f.ipt.fail, f.nf.fail = nil, nil
		if n := f.launches(); n != 0 {
			t.Errorf("failure at call %d: %d process(es) started", k, n)
		}
		f.assertNoReachStands(fmt.Sprintf("failed launch at call %d", k))
		if strings.Contains(f.ipt.dump(), tapNameForVMID("service-probe")) {
			t.Errorf("failure at call %d: rules of the tap remain:\n%s", k, f.ipt.dump())
		}
	}
}

// --- W1-5 -------------------------------------------------------------------------

func TestReachW1StopAndSweep(t *testing.T) {
	f := newReachFixture(t, workerReach)
	f.mustBoot(f.cfg)
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	f.assertNoReachStands("after stop")
	if strings.Contains(f.ipt.dump(), tapNameForVMID("service-probe")) {
		t.Fatal("a rule of the stopped service remains")
	}

	// The sweep: one live reach tap, one vanished, and chains that are not ours.
	g := newSvcFixture(t)
	h := g.mgr.net()
	live, dead := tapNameForVMID("service-live"), tapNameForVMID("service-dead")
	for tap, ip := range map[string]string{live: "10.200.1.2", dead: "10.200.2.2"} {
		if err := h.ensureServiceTapReach(tap, ip, 8085, workerReach); err != nil {
			t.Fatal(err)
		}
	}
	g.nf.chains["iptables/mangle/CHOIR-SVC-notatap"] = []string{"-j RETURN"}
	g.nf.chains["iptables/mangle/CHOIR-OTHER"] = []string{"-j RETURN"}
	g.nf.chains["iptables/mangle/FORWARD"] = append(g.nf.chains["iptables/mangle/FORWARD"], "-i vm-bbbbbbbbbbbb -j ACCEPT")
	if err := h.sweepServiceForward(map[string]bool{live: true, "lo": true}); err != nil {
		t.Fatal(err)
	}
	var chains []string
	for k := range g.nf.chains {
		if strings.HasPrefix(k, "iptables/mangle/") {
			chains = append(chains, strings.TrimPrefix(k, "iptables/mangle/"))
		}
	}
	sort.Strings(chains)
	want := []string{"CHOIR-GUEST-EGRESS", "CHOIR-OTHER", "CHOIR-SVC-notatap", serviceChainName(live), "FORWARD", "PREROUTING"}
	sort.Strings(want)
	if strings.Join(chains, " ") != strings.Join(want, " ") {
		t.Fatalf("mangle chains after the sweep = %v, want %v", chains, want)
	}
	for _, r := range g.nf.chains["iptables/mangle/FORWARD"] {
		if strings.Contains(r, dead) {
			t.Errorf("a rule of the vanished tap remains: %s", r)
		}
	}
	if len(g.nf.chains["iptables/mangle/FORWARD"]) != 3 || g.nf.chains["iptables/mangle/FORWARD"][2] != "-i vm-bbbbbbbbbbbb -j ACCEPT" {
		t.Errorf("the sweep touched more than the vanished tap: %v", g.nf.chains["iptables/mangle/FORWARD"])
	}
	// A deletion that fails is an error, not absence.
	g.nf.fail = func(c string) bool { return strings.Contains(c, "-X "+serviceChainName(live)) }
	if err := h.removeTap(live); err == nil {
		t.Fatal("a chain that could not be deleted was read as gone")
	}
}

// --- W1-6 -------------------------------------------------------------------------

func TestReachW1InvalidAndMissingRecordsAreClosed(t *testing.T) {
	f := newReachFixture(t, workerReach)
	f.mustBoot(f.cfg)
	tap := tapNameForVMID("service-probe")
	g, hostIP := f.mgr.guestAndHostIP(f.hostPortOf(t))
	_ = hostIP
	for name, bad := range map[string]sc.ServiceReach{
		"udp":      {PublicUDP: []int{53}},
		"port":     {PublicTCP: []int{8080}},
		"unsorted": {PublicTCP: []int{443, 80}},
	} {
		rec := f.cfg.Service.Record()
		rec.Reach = bad
		if err := f.mgr.net().applyServiceTapPolicy(tap, g, rec); sc.CodeOf(err) != sc.CodeReachNotSupported {
			t.Fatalf("%s: %v", name, err)
		}
		f.assertNoReachStands(name)
		if in := f.serviceRulesIn("filter", "INPUT"); len(in) != 1 || !strings.HasSuffix(in[0], "-j DROP") {
			t.Fatalf("%s: INPUT = %v, want the one total drop", name, in)
		}
		if v := f.reachVerdict(fakePacket{in: tap, src: g, dst: reachPublic, proto: "tcp", dport: "443"}); v != "DROP" {
			t.Fatalf("%s: forwarded (%s)", name, v)
		}
		if err := f.mgr.net().applyServiceTapPolicy(tap, g, f.cfg.Service.Record()); err != nil { // reopen
			t.Fatal(err)
		}
	}
	// No valid record at start: the total close, whatever the tap held.
	h := f.mgr.hostNet
	h.claims = &tapClaims{stateDir: "x", service: map[string]serviceClaim{tap: {name: "service-probe"}}}
	if err := h.reconcileAtStart(); err != nil {
		t.Fatal(err)
	}
	f.assertNoReachStands("no record")
	if in := f.serviceRulesIn("filter", "INPUT"); len(in) != 1 || !strings.HasSuffix(in[0], "-j DROP") {
		t.Fatalf("INPUT = %v, want the one total drop", in)
	}
	// A valid claim carrying a reach installs it.
	rec := f.cfg.Service.Record()
	h.claims = &tapClaims{stateDir: "x", service: map[string]serviceClaim{tap: {name: "service-probe", rec: &rec}}}
	if err := h.reconcileAtStart(); err != nil {
		t.Fatal(err)
	}
	if v := f.reachVerdict(fakePacket{in: tap, src: g, dst: reachPublic, proto: "tcp", dport: "443"}); v != "ACCEPT" {
		t.Fatalf("a valid claim's reach = %s", v)
	}
}

func TestReachW1AChangedReachIsADigestMismatch(t *testing.T) {
	f := newSvcFixture(t)
	cfg := f.cfg
	svc := *cfg.Service
	svc.Reach = workerReach // the digest is still that of the zero reach
	cfg.Service = &svc
	// The manager refuses the fields that do not describe the digest
	// (invalid_launch); the site's start answers launch_digest_mismatch for a
	// start whose epochs match but whose launch differs (internal/vmctl).
	if _, err := bootService(f.mgr, cfg); sc.CodeOf(err) != sc.CodeInvalidLaunch {
		t.Fatalf("err = %v, want %s", err, sc.CodeInvalidLaunch)
	}
	f.nothingWritten("service-probe")
}

// --- W1-7 -------------------------------------------------------------------------

func TestReachW1RuleKeyOfAListedMultiport(t *testing.T) {
	tap, c := "vm-0abcdefg2345", "go-choir-vm-vm-0abcdefg2345"
	ours := serviceTapPolicy(tap, "10.200.0.2", 8085, workerReach)
	listed := strings.Fields("-s 10.200.0.2/32 -i " + tap + " -p tcp -m multiport --dports 53,80,443 -m comment --comment " + c + " -j ACCEPT")
	if ruleKey(ours.guestTaps[0]) != ruleKey(listed) {
		t.Fatalf("%q != %q", ruleKey(ours.guestTaps[0]), ruleKey(listed))
	}
	other := strings.Fields("-s 10.200.0.2/32 -i " + tap + " -p tcp -m multiport --dports 53,80,443,22 -m comment --comment " + c + " -j ACCEPT")
	if ruleKey(ours.guestTaps[0]) == ruleKey(other) {
		t.Fatal("a rule with another port list compares equal")
	}
	listedUDP := strings.Fields("-s 10.200.0.2/32 -i " + tap + " -p udp -m udp --dport 53 -m comment --comment " + c + " -j ACCEPT")
	if ruleKey(ours.guestTaps[1]) != ruleKey(listedUDP) {
		t.Fatal("the udp rule does not compare equal to its listing")
	}
}
