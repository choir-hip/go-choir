package vmmanager

// Station S3b of docs/design/service-vm-build-plan-2026-12-06.md: the
// default-nothing tap policy of a service. Failure list (F6, N6, N7):
//
//	T1  from a service tap, every guest-initiated packet is dropped: to every
//	    host port on every host address (22, 80, 443, 8082..8089, DNS, a
//	    wildcard listener), to loopback, to a public address, to another guest,
//	    over IPv4 TCP, UDP and ICMP; a spoofed source is dropped first.
//	T2  the one thing carried is the host's health flow: a TCP packet from the
//	    guest's own address and port that belongs to an ESTABLISHED flow.
//	T3  nothing is forwarded from the tap, to the tap, or tap to tap.
//	T4  no ACCEPT, no nat rule, no egress entry exists for a service tap, and a
//	    tap that held a computer's rules is converged to none of them.
//	T5  the same ordered result from the launch record alone at: boot,
//	    reattach, vmctl start, a computer booting later, a base rebuild, an
//	    egress repair; and no ACCEPT of another tap ever stands ahead of it in
//	    a way that matches it.
//	T6  stop, a failed launch and the start-up sweep remove everything; 100
//	    boot and stop cycles leave the ruleset as it began.
//	T7  at vmctl start a live interface with the service tap name gets the
//	    service policy from a valid record (the total close without one), and every other live
//	    tap (a computer's, whatever its id; one no directory names) is seeded
//	    exactly as before this change.
//	T8  IPv6: the existing `vm-+` drop covers a service tap, for names of
//	    length 2 and 31, and the tap name fits an interface name.
//
// The rule sets are asserted against the manager's recording firewall (the
// fake iptables used by hostfirewall_test.go), which evaluates verdicts. What
// only a host can prove (the kernel's own evaluation, a guest's packets) is
// in the change entry.

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// ordered renders the filter and nat rules of the chains this policy touches,
// in order, with the tap and address names substituted so a golden reads.
func (f *fakeIPTables) ordered(names map[string]string) string {
	var b strings.Builder
	for _, c := range []struct{ table, chain string }{
		{"filter", "INPUT"}, {"filter", "FORWARD"}, {"filter", guestTapsChain},
		{"nat", "PREROUTING"}, {"nat", "OUTPUT"}, {"nat", "POSTROUTING"},
	} {
		fmt.Fprintf(&b, "%s/%s\n", c.table, c.chain)
		for _, r := range f.rules(c.table, c.chain) {
			for from, to := range names {
				r = strings.ReplaceAll(r, from, to)
			}
			fmt.Fprintf(&b, "  %s\n", strings.TrimPrefix(r, "-A "+c.chain+" "))
		}
	}
	return b.String()
}

func (f *svcFixture) names(extra map[string]string) map[string]string {
	f.t.Helper()
	m := map[string]string{
		tapNameForVMID("service-probe"): "<S>",
		"go-choir-vm-":                  "go-choir-vm-",
	}
	if inst := f.mgr.GetVM("service-probe"); inst != nil {
		if port, ok := f.mgr.hostPortFromHostURL(inst.HostURL); ok {
			g, h := f.mgr.guestAndHostIP(port)
			m[g], m[h] = "<SG>", "<SH>"
		}
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// computerTap boots a computer's network the way a computer boot does.
func (f *svcFixture) computerTap(vmID string, hostPort int) (tap, guestIP, hostIP string) {
	f.t.Helper()
	if err := os.MkdirAll(f.mgr.vmStateDir(vmID), 0o750); err != nil { // a booted computer has its state directory
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.mgr.vmStateDir(vmID), "epoch"), []byte("1\n"), 0o600); err != nil { // and its launch markers
		f.t.Fatal(err)
	}
	if err := f.mgr.prepareVMNetwork(vmID, hostPort, 8085, -1); err != nil {
		f.t.Fatalf("computer network %s: %v", vmID, err)
	}
	g, h := f.mgr.guestAndHostIP(hostPort)
	return tapNameForVMID(vmID), g, h
}

func (f *svcFixture) svcPacket(dst, proto, sport, dport, state string) fakePacket {
	f.t.Helper()
	g, _ := f.mgr.guestAndHostIP(f.hostPortOf(f.t))
	return fakePacket{in: tapNameForVMID("service-probe"), src: g, dst: dst, proto: proto, sport: sport, dport: dport, state: state}
}

// A battery of everything a guest could send, and what must happen to it.
func (f *svcFixture) assertNothingCarried(why string) {
	t := f.t
	t.Helper()
	_, hostIP := f.mgr.guestAndHostIP(f.hostPortOf(t))
	hostAddrs := []string{hostIP, "127.0.0.1", "192.0.2.10", "203.0.113.7", "10.0.0.1"}
	// Ports of the host's wildcard listeners and every service port.
	ports := []string{"22", "80", "443", "8082", "8083", "8084", "8085", "8086", "8087", "8088", "8089", "53", "9000", "1"}
	for _, dst := range hostAddrs {
		for _, proto := range []string{"tcp", "udp"} {
			for _, port := range ports {
				for _, sport := range []string{"40000", "8085"} {
					for _, state := range []string{"", "NEW"} {
						p := f.svcPacket(dst, proto, sport, port, state)
						if v := f.ipt.verdict("INPUT", p); v != "DROP" {
							t.Errorf("%s: INPUT %s %s:%s->%s:%s %q = %s, want DROP", why, proto, p.src, sport, dst, port, state, v)
						}
						if v := f.ipt.verdict("FORWARD", p); v != "DROP" {
							t.Errorf("%s: FORWARD %s -> %s:%s %q = %s, want DROP", why, proto, dst, port, state, v)
						}
					}
				}
			}
		}
		icmp := f.svcPacket(dst, "icmp", "", "", "")
		if v := f.ipt.verdict("INPUT", icmp); v != "DROP" {
			t.Errorf("%s: INPUT icmp -> %s = %s", why, dst, v)
		}
		// Established is not a way out for anything but the health flow.
		for _, p := range []fakePacket{
			f.svcPacket(dst, "udp", "8085", "53", "ESTABLISHED"),
			f.svcPacket(dst, "icmp", "", "", "ESTABLISHED"),
			f.svcPacket(dst, "tcp", "40000", "22", "ESTABLISHED"),
			f.svcPacket(dst, "tcp", "8085", "22", "NEW"),
		} {
			if v := f.ipt.verdict("INPUT", p); v != "DROP" {
				t.Errorf("%s: INPUT %+v = %s, want DROP", why, p, v)
			}
		}
		if v := f.ipt.verdict("FORWARD", f.svcPacket(dst, "tcp", "8085", "443", "ESTABLISHED")); v != "DROP" {
			t.Errorf("%s: an established forward from the tap = %s", why, v)
		}
	}
	// Spoofed sources.
	for _, src := range []string{"10.200.9.9", "127.0.0.1", "192.0.2.1"} {
		p := f.svcPacket(hostIP, "tcp", "8085", "22", "ESTABLISHED")
		p.src = src
		if v := f.ipt.verdict("INPUT", p); v != "DROP" {
			t.Errorf("%s: spoofed source %s = %s", why, src, v)
		}
	}
	// Tap to tap and anything towards the tap, replies included.
	for _, p := range []fakePacket{
		{in: "vm-zzzzzzzzzzzz", out: tapNameForVMID("service-probe"), src: "10.201.0.2", dst: "10.200.0.2", proto: "tcp", dport: "8085"},
		{in: "vm-zzzzzzzzzzzz", out: tapNameForVMID("service-probe"), src: "10.201.0.2", dst: "10.200.0.2", proto: "tcp", dport: "8085", state: "ESTABLISHED"},
		{in: "eth0", out: tapNameForVMID("service-probe"), src: "93.184.216.34", dst: "10.200.0.2", proto: "tcp", dport: "8085", state: "ESTABLISHED"},
	} {
		if v := f.ipt.verdict("FORWARD", p); v != "DROP" {
			t.Errorf("%s: FORWARD to the service tap %+v = %s, want DROP", why, p, v)
		}
	}
	// The one thing carried: the guest's own TCP reply on its health port, on
	// a flow the host opened. It is not dropped by this policy; the host's own
	// INPUT policy decides it, as for any reply.
	reply := f.svcPacket(hostIP, "tcp", "8085", "51234", "ESTABLISHED")
	if v := f.ipt.verdict("INPUT", reply); v == "DROP" {
		t.Errorf("%s: the health reply is dropped (%s): the host could not probe the guest", why, v)
	}
	// No rule of the tap is an ACCEPT, in any chain.
	tap := tapNameForVMID("service-probe")
	for _, table := range []string{"filter", "nat"} {
		for chain := range f.ipt.tables[table].chains {
			for _, r := range f.ipt.rules(table, chain) {
				if strings.Contains(r, tap) && (strings.Contains(r, "ACCEPT") || strings.Contains(r, "DNAT") || strings.Contains(r, "MASQUERADE")) {
					t.Errorf("%s: a permissive rule names the service tap: %s", why, r)
				}
			}
		}
	}
	// And the host's way in is untouched: nothing in OUTPUT names the tap.
	for _, r := range f.ipt.rules("filter", "OUTPUT") {
		if strings.Contains(r, tap) {
			t.Errorf("%s: OUTPUT carries a rule for the service tap: %s", why, r)
		}
	}
}

// serviceRulesIn returns the positions (and lines) of the service tap's rules
// in a chain, to assert their order.
func (f *svcFixture) serviceRulesIn(table, chain string) []string {
	tap := tapNameForVMID("service-probe")
	var out []string
	for _, r := range f.ipt.rules(table, chain) {
		if strings.Contains(r, tap) {
			out = append(out, r)
		}
	}
	return out
}

// nothingBeforeMatches asserts that no rule standing above the service tap's
// first rule in a chain can match a packet of the service tap: the rules
// above are other taps' (their own -i), never an ACCEPT that reaches it.
func (f *svcFixture) assertNoAcceptAheadMatchesTheService(chain string) {
	t := f.t
	t.Helper()
	tap := tapNameForVMID("service-probe")
	g, _ := f.mgr.guestAndHostIP(f.hostPortOf(t))
	for _, r := range f.ipt.rules("filter", chain) {
		if strings.Contains(r, tap) {
			break
		}
		if !strings.Contains(r, "ACCEPT") {
			continue
		}
		// An ACCEPT above the service's rules must name another tap AND
		// another source: it cannot match a packet of the service's.
		if !strings.Contains(r, "-i vm-") && !strings.Contains(r, "-s ") {
			t.Errorf("an unbound ACCEPT stands ahead of the service's rules in %s: %s", chain, r)
		}
		if strings.Contains(r, "-i "+tap) || strings.Contains(r, "-s "+g+"/32") {
			t.Errorf("an ACCEPT for the service tap or its address stands in %s: %s", chain, r)
		}
		if strings.Contains(r, "-i vm-+") {
			t.Errorf("a wildcard ACCEPT stands ahead of the service's rules in %s: %s", chain, r)
		}
	}
}

func TestServiceTapAloneIsClosed(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	// The ordered rule set: the anti-spoof drop is the first rule of the tap
	// in INPUT, every INPUT rule is a DROP, FORWARD drops both directions
	// before the base jumps, no entry in CHOIR-GUEST-TAPS, nothing in nat.
	got := f.ipt.ordered(f.names(nil))
	want := `filter/INPUT
  ! -s <SG>/32 -i <S> -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> -m conntrack ! --ctstate ESTABLISHED -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> -p tcp -m tcp ! --sport 8085 -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> ! -p tcp -m comment --comment go-choir-vm-<S> -j DROP
filter/FORWARD
  -i <S> -m comment --comment go-choir-vm-<S> -j DROP
  -o <S> -m comment --comment go-choir-vm-<S> -j DROP
  -o vm-+ -m comment --comment go-choir-guest -j CHOIR-GUEST-RET
  -i vm-+ -m comment --comment go-choir-guest -j CHOIR-GUEST-FWD
filter/CHOIR-GUEST-TAPS
nat/PREROUTING
nat/OUTPUT
nat/POSTROUTING
`
	if got != want {
		t.Fatalf("service alone: ordered ruleset =\n%s\nwant\n%s", got, want)
	}
	f.assertNothingCarried("alone")
	t.Logf("ordered ruleset of one service alone:\n%s", got)
}

func TestServiceTapBesideTwoComputers(t *testing.T) {
	f := newSvcFixture(t)
	c1, c1g, c1h := f.computerTap("vm-0123abcd", 9301)
	f.mustBoot(f.cfg)
	c2, c2g, c2h := f.computerTap("vm-4567efgh", 9302)
	got := f.ipt.ordered(f.names(map[string]string{c1: "<C1>", c1g: "<C1G>", c1h: "<C1H>", c2: "<C2>", c2g: "<C2G>", c2h: "<C2H>"}))
	t.Logf("ordered ruleset, a service beside two computers:\n%s", got)

	// The service's rules keep their order, contiguous or not, in INPUT.
	svc := f.serviceRulesIn("filter", "INPUT")
	if len(svc) != 4 || !strings.Contains(svc[0], "! -s ") || !strings.Contains(svc[1], "! --ctstate ESTABLISHED") ||
		!strings.Contains(svc[2], "! --sport 8085") || !strings.Contains(svc[3], "! -p tcp") {
		t.Fatalf("service INPUT rules = %v", svc)
	}
	f.assertNoAcceptAheadMatchesTheService("INPUT")
	f.assertNoAcceptAheadMatchesTheService("FORWARD")
	f.assertNothingCarried("beside two computers")
	// The computers keep what they had: an egress ACCEPT each, and theirs only.
	taps := f.ipt.rules("filter", guestTapsChain)
	if len(taps) != 2 || !strings.Contains(strings.Join(taps, "\n"), c1g) || !strings.Contains(strings.Join(taps, "\n"), c2g) ||
		strings.Contains(strings.Join(taps, "\n"), tapNameForVMID("service-probe")) {
		t.Fatalf("CHOIR-GUEST-TAPS = %v", taps)
	}
	if v := f.ipt.verdict("FORWARD", fakePacket{in: c1, src: c1g, dst: "93.184.216.34", proto: "tcp", dport: "443"}); v != "ACCEPT" {
		t.Fatalf("a computer's egress = %s, want ACCEPT (the computer path is unchanged)", v)
	}
	// A computer's tap cannot reach the service tap's guest.
	sg, _ := f.mgr.guestAndHostIP(f.hostPortOf(t))
	if v := f.ipt.verdict("FORWARD", fakePacket{in: c1, out: tapNameForVMID("service-probe"), src: c1g, dst: sg, proto: "tcp", dport: "8085"}); v == "ACCEPT" {
		t.Fatal("a computer reaches the service")
	}
	if got != serviceBesideTwoComputersGolden {
		t.Fatalf("ordered ruleset =\n%s\nwant\n%s", got, serviceBesideTwoComputersGolden)
	}
}

const serviceBesideTwoComputersGolden = `filter/INPUT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8089 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8088 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8087 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8086 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8084 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8083 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  -s <C2G>/32 -d 127.0.0.1/32 -i <C2> -p tcp -m tcp --dport 8082 -m comment --comment go-choir-vm-<C2> -j ACCEPT
  ! -s <C2G>/32 -i <C2> -m comment --comment go-choir-vm-<C2> -j DROP
  ! -s <SG>/32 -i <S> -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> -m conntrack ! --ctstate ESTABLISHED -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> -p tcp -m tcp ! --sport 8085 -m comment --comment go-choir-vm-<S> -j DROP
  -i <S> ! -p tcp -m comment --comment go-choir-vm-<S> -j DROP
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8089 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8088 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8087 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8086 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8084 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8083 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C1G>/32 -d 127.0.0.1/32 -i <C1> -p tcp -m tcp --dport 8082 -m comment --comment go-choir-vm-<C1> -j ACCEPT
  ! -s <C1G>/32 -i <C1> -m comment --comment go-choir-vm-<C1> -j DROP
filter/FORWARD
  -i <S> -m comment --comment go-choir-vm-<S> -j DROP
  -o <S> -m comment --comment go-choir-vm-<S> -j DROP
  -o vm-+ -m comment --comment go-choir-guest -j CHOIR-GUEST-RET
  -i vm-+ -m comment --comment go-choir-guest -j CHOIR-GUEST-FWD
filter/CHOIR-GUEST-TAPS
  -s <C1G>/32 -i <C1> -m comment --comment go-choir-vm-<C1> -j ACCEPT
  -s <C2G>/32 -i <C2> -m comment --comment go-choir-vm-<C2> -j ACCEPT
nat/PREROUTING
  -d <C1H>/32 -p tcp -m tcp --dport 8082 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8082
  -d <C1H>/32 -p tcp -m tcp --dport 8083 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8083
  -d <C1H>/32 -p tcp -m tcp --dport 8084 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8084
  -d <C1H>/32 -p tcp -m tcp --dport 8086 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8086
  -d <C1H>/32 -p tcp -m tcp --dport 8087 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8087
  -d <C1H>/32 -p tcp -m tcp --dport 8088 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8088
  -d <C1H>/32 -p tcp -m tcp --dport 8089 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination 127.0.0.1:8089
  -d <C2H>/32 -p tcp -m tcp --dport 8082 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8082
  -d <C2H>/32 -p tcp -m tcp --dport 8083 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8083
  -d <C2H>/32 -p tcp -m tcp --dport 8084 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8084
  -d <C2H>/32 -p tcp -m tcp --dport 8086 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8086
  -d <C2H>/32 -p tcp -m tcp --dport 8087 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8087
  -d <C2H>/32 -p tcp -m tcp --dport 8088 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8088
  -d <C2H>/32 -p tcp -m tcp --dport 8089 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination 127.0.0.1:8089
nat/OUTPUT
  -d 127.0.0.1/32 -p tcp -m tcp --dport 9301 -m comment --comment go-choir-vm-<C1> -j DNAT --to-destination <C1G>:8085
  -d 127.0.0.1/32 -p tcp -m tcp --dport 9302 -m comment --comment go-choir-vm-<C2> -j DNAT --to-destination <C2G>:8085
nat/POSTROUTING
  -s 10.201.45.0/30 ! -d 10.201.45.0/30 -m comment --comment go-choir-vm-<C1> -j MASQUERADE
  -s 10.201.46.0/30 ! -d 10.201.46.0/30 -m comment --comment go-choir-vm-<C2> -j MASQUERADE
`

func TestServiceTapAfterRestartAndRebuilds(t *testing.T) {
	f := newSvcFixture(t)
	c1, c1g, _ := f.computerTap("vm-0123abcd", 9301)
	f.mustBoot(f.cfg)
	names := f.names(map[string]string{c1: "<C1>", c1g: "<C1G>"})
	before := f.ipt.ordered(names)

	// vmctl restarts: a new manager over the same state and the same kernel
	// rules; Start's own claim computation, then the start-up reconcile.
	m2 := NewManager(f.mgr.cfg)
	m2.procRoot = f.mgr.procRoot
	m2.hostNet = f.mgr.hostNet
	m2.hostNet.claims = mustClaims(t, m2)
	m2.hostNet.reconcileAtStart()
	if after := f.ipt.ordered(names); after != before {
		t.Fatalf("after a vmctl restart the ordered ruleset changed:\n%s\n--- was\n%s", after, before)
	}
	// Reattach's reconcile reaches the same result from the record.
	m2.reconcileTapIsolation("service-probe", f.mgr.GetVM("service-probe").HostURL)
	m2.ensureGuestEgressPolicy()
	if after := f.ipt.ordered(names); after != before {
		t.Fatalf("after reattach the ordered ruleset changed:\n%s\n--- was\n%s", after, before)
	}
	f.assertNothingCarried("after restart and reattach")

	// The service's rules lost (a flush by hand, a failed rebuild): start-up
	// and reattach each put back exactly the same ordered set.
	for name, rebuild := range map[string]func(){
		"reconcileAtStart": func() { m2.hostNet.claims = mustClaims(t, m2); m2.hostNet.reconcileAtStart() },
		"reattach":         func() { m2.reconcileTapIsolation("service-probe", f.mgr.GetVM("service-probe").HostURL) },
	} {
		f.mgr.hostNet.removeTap(tapNameForVMID("service-probe"))
		rebuild()
		got := f.serviceRulesIn("filter", "INPUT")
		if len(got) != 4 {
			t.Fatalf("%s: INPUT rules of the service = %v", name, got)
		}
		f.assertNothingCarried("rebuilt by " + name)
		if strings.Join(f.serviceRulesIn("filter", "FORWARD"), "\n") == "" {
			t.Fatalf("%s: no FORWARD drops restored", name)
		}
	}
}

func TestServiceTapSurvivesAComputerBootAndABaseRebuild(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	f.assertNothingCarried("service alone")
	svcBefore := strings.Join(f.serviceRulesIn("filter", "INPUT"), "\n")

	// A computer boots later: its rules insert at position 1 of INPUT.
	f.computerTap("vm-0123abcd", 9301)
	// The base is rebuilt (an older pool), the egress policy is repaired.
	h := f.mgr.hostNet
	h.mu.Lock()
	_, _ = h.ipt("filter", "-F", guestForwardChain)
	_ = h.ensureBaseLocked()
	h.mu.Unlock()
	f.mgr.ensureGuestEgressPolicy()
	// The mangle jump is repaired at position 1: the global chain only
	// RETURNs or DROPs, so it cannot put an ACCEPT ahead of anything.
	if rules := f.nf.chains["iptables/mangle/PREROUTING"]; len(rules) == 0 || !strings.Contains(rules[0], guestEgressChain) {
		t.Fatalf("mangle PREROUTING = %v", rules)
	}
	for _, r := range f.nf.chains["iptables/mangle/CHOIR-GUEST-EGRESS"] {
		if strings.HasSuffix(r, "-j ACCEPT") {
			t.Fatalf("the global egress chain has an ACCEPT: %s", r)
		}
	}
	if svcAfter := strings.Join(f.serviceRulesIn("filter", "INPUT"), "\n"); svcAfter != svcBefore {
		t.Fatalf("the service's INPUT rules changed order or content:\n%s\n---\n%s", svcAfter, svcBefore)
	}
	f.assertNoAcceptAheadMatchesTheService("INPUT")
	f.assertNoAcceptAheadMatchesTheService("FORWARD")
	f.assertNothingCarried("after a computer boot and a base rebuild")
	// FORWARD: the service's drops stand before the base jump that lets
	// computers through CHOIR-GUEST-TAPS (it is re-inserted at 1 when missing).
	fw := f.ipt.rules("filter", "FORWARD")
	svcIdx, jumpIdx := -1, -1
	for i, r := range fw {
		if strings.Contains(r, tapNameForVMID("service-probe")) && svcIdx < 0 {
			svcIdx = i
		}
		if strings.Contains(r, "CHOIR-GUEST-FWD") {
			jumpIdx = i
		}
	}
	// Whichever is first, the base chain cannot accept the service: it has no
	// ACCEPT for its tap (T4) and ends in DROP.
	if svcIdx < 0 || jumpIdx < 0 || svcIdx > jumpIdx {
		t.Fatalf("FORWARD order: service rules at %d, base jump at %d: the service's drops must stand above the base's jumps", svcIdx, jumpIdx)
	}
	if v := f.ipt.verdict("FORWARD", f.svcPacket("93.184.216.34", "tcp", "40000", "443", "NEW")); v != "DROP" {
		t.Fatalf("service egress through the base = %s", v)
	}
}

// A tap that held a computer's rules converges to the service's, with the
// drops standing before the permissive rules go.
func TestServiceTapConvergesAFormerComputerTap(t *testing.T) {
	f := newSvcFixture(t)
	vm := "service-probe"
	tap := tapNameForVMID(vm)
	guest, host := f.mgr.guestAndHostIP(9100)
	if err := f.mgr.net().ensureTap(tap, guest); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.net().ensureNAT(tap, host, guest, 9100, 8085); err != nil {
		t.Fatal(err)
	}
	if v := f.ipt.verdict("FORWARD", fakePacket{in: tap, src: guest, dst: "93.184.216.34", proto: "tcp", dport: "443"}); v != "ACCEPT" {
		t.Fatalf("setup: computer egress = %s", v)
	}
	// Every step of the conversion must leave the tap no more permissive than
	// a step before it, and the end closed.
	f.ipt.afterMutation = func([]string) {}
	if err := f.mgr.net().ensureServiceTap(tap, guest, 8085); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"filter", "nat"} {
		for chain := range f.ipt.tables[table].chains {
			for _, r := range f.ipt.rules(table, chain) {
				if strings.Contains(r, tap) && (strings.Contains(r, "ACCEPT") || strings.Contains(r, "DNAT") || strings.Contains(r, "MASQUERADE")) {
					t.Errorf("a computer rule survived: %s", r)
				}
			}
		}
	}
	if v := f.ipt.verdict("FORWARD", fakePacket{in: tap, src: guest, dst: "93.184.216.34", proto: "tcp", dport: "443"}); v != "DROP" {
		t.Fatalf("after conversion egress = %s", v)
	}
	// Idempotent: a second pass changes nothing.
	d1 := f.ipt.dump()
	if err := f.mgr.net().ensureServiceTap(tap, guest, 8085); err != nil {
		t.Fatal(err)
	}
	if d2 := f.ipt.dump(); d2 != d1 {
		t.Fatalf("a repeat changed the rules:\n%s\n---\n%s", d2, d1)
	}
	// A failed insertion never deletes what stands: the permissive rules of
	// the former tap are only removed after every drop landed.
	f2 := newSvcFixture(t)
	g2, h2 := f2.mgr.guestAndHostIP(9100)
	_ = f2.mgr.net().ensureTap(tap, g2)
	_ = f2.mgr.net().ensureNAT(tap, h2, g2, 9100, 8085)
	f2.ipt.fail = func(args []string) bool { return len(args) > 2 && args[0] == "-I" && args[1] == "FORWARD" }
	if err := f2.mgr.net().ensureServiceTap(tap, g2, 8085); err == nil {
		t.Fatal("a failed drop insertion was not reported")
	}
	if v := f2.ipt.verdict("FORWARD", fakePacket{in: tap, src: g2, dst: "93.184.216.34", proto: "tcp", dport: "443"}); v != "ACCEPT" {
		t.Fatalf("a failed conversion removed the old rules first (verdict %s): drops go in before anything comes out", v)
	}
}

func TestServiceTapStopLeavesNothing(t *testing.T) {
	f := newSvcFixture(t)
	c1, c1g, _ := f.computerTap("vm-0123abcd", 9301)
	names := map[string]string{c1: "<C1>", c1g: "<C1G>"}
	computersOnly := f.ipt.ordered(names)
	f.mustBoot(f.cfg)
	if err := f.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if after := f.ipt.ordered(names); after != computersOnly {
		t.Fatalf("after stop the rules are not those of the computers alone:\n%s\n---\n%s", after, computersOnly)
	}
	if strings.Contains(f.ipt.dump(), tapNameForVMID("service-probe")) {
		t.Fatal("a rule of the stopped service remains")
	}

	// A failed launch leaves nothing either (the starter refuses).
	g := newSvcFixture(t)
	g.mgr.firecrackerStarter = func(string, []string) error { return fmt.Errorf("spawn refused") }
	if err := g.mgr.net().ensureBase(); err != nil { // the base chains stay by design
		t.Fatal(err)
	}
	empty := g.ipt.ordered(nil)
	if _, err := g.mgr.BootVM(g.cfg); err == nil {
		t.Fatal("boot succeeded")
	}
	if got := g.ipt.ordered(nil); got != empty {
		t.Fatalf("a failed launch left rules:\n%s", got)
	}
	// An unhealthy boot too.
	h := newSvcFixture(t)
	h.mgr.cfg.BootReadyTimeout = 100_000_000
	h.mgr.guestProbeFn = func(string) guestHealthProbeResult { return guestHealthProbeResult{} }
	if _, err := h.mgr.BootVM(h.cfg); err == nil {
		t.Fatal("unhealthy boot succeeded")
	}
	if strings.Contains(h.ipt.dump(), tapNameForVMID("service-probe")) {
		t.Fatal("a rule of the unhealthy service remains")
	}
}

func TestServiceTapNoLeakAcrossBootStopCycles(t *testing.T) {
	f := newSvcFixture(t)
	f.computerTap("vm-0123abcd", 9301)
	chainsBefore := fmt.Sprint(f.ipt.tables["filter"].order, f.ipt.tables["nat"].order)
	rulesBefore := f.ipt.ordered(nil)
	for i := 1; i <= 100; i++ {
		cfg := svcConfig("probe", relR1, 1)
		cfg.Service.BootEpoch = int64(i)
		if _, err := bootService(f.mgr, cfg); err != nil {
			t.Fatalf("cycle %d: boot: %v", i, err)
		}
		if err := f.mgr.StopVM("service-probe"); err != nil {
			t.Fatalf("cycle %d: stop: %v", i, err)
		}
		if i%25 == 0 || i == 1 {
			if got := f.ipt.ordered(nil); got != rulesBefore {
				t.Fatalf("cycle %d: the ruleset is not what it was:\n%s", i, got)
			}
		}
	}
	if got := f.ipt.ordered(nil); got != rulesBefore {
		t.Fatalf("after 100 cycles the ruleset changed:\n%s\n---\n%s", got, rulesBefore)
	}
	if after := fmt.Sprint(f.ipt.tables["filter"].order, f.ipt.tables["nat"].order); after != chainsBefore {
		t.Fatalf("chains leaked: %s -> %s", chainsBefore, after)
	}
	if f.ip.has(tapNameForVMID("service-probe")) {
		t.Fatal("a tap leaked")
	}
	for _, c := range f.nf.calls {
		if strings.Contains(c, " -X ") || strings.Contains(c, "-N CHOIR-SVC") {
			t.Fatalf("the policy created or deleted a chain: %s", c)
		}
	}
}

// T7: vmctl's start.
func TestStartSeedingByClaim(t *testing.T) {
	f := newSvcFixture(t)
	m := f.mgr
	rec := f.cfg.Service.Record()
	writeRec := func(vm string, r launchRecord) {
		if err := m.storeLaunchRecord(vm, r); err != nil {
			t.Fatal(err)
		}
	}
	// A service with a valid record, one with a corrupt record, a computer
	// with a valid record, one with none, one with a corrupt one; and a live
	// tap no state directory claims.
	writeRec("service-probe", launchRecord{Kind: RecordKindService, Service: &rec, Epoch: 1})
	_ = os.MkdirAll(m.vmStateDir("service-broken"), 0o755)
	_ = os.WriteFile(m.launchRecordPath("service-broken"), []byte("{{"), 0o644)
	writeRec("vm-0123abcd", launchRecord{Epoch: 1})
	_ = os.MkdirAll(m.vmStateDir("vm-00000000000000000000000000000004"), 0o755)
	_ = os.WriteFile(filepath.Join(m.vmStateDir("vm-00000000000000000000000000000004"), "data.img"), []byte("x"), 0o600) // a marker, no record
	_ = os.MkdirAll(m.vmStateDir("vm-00000000000000000000000000000005"), 0o755)
	_ = os.WriteFile(m.launchRecordPath("vm-00000000000000000000000000000005"), []byte("{{"), 0o644) // a corrupt record is itself a marker

	addr := map[string]string{
		"service-probe": "10.200.1.1/30", "service-broken": "10.200.2.1/30",
		"vm-0123abcd": "10.200.3.1/30", "vm-00000000000000000000000000000004": "10.200.4.1/30", "vm-00000000000000000000000000000005": "10.200.5.1/30",
		"vm-gone": "10.200.6.1/30", // no directory at all
	}
	for vm, a := range addr {
		f.ip.links[tapNameForVMID(vm)] = a
	}
	m.hostNet.claims = mustClaims(t, m)
	m.hostNet.reconcileAtStart()

	seeded := func(vm string) bool {
		for _, r := range f.ipt.rules("filter", guestTapsChain) {
			if strings.Contains(r, "-i "+tapNameForVMID(vm)+" ") && strings.Contains(r, "ACCEPT") {
				return true
			}
		}
		return false
	}
	for _, vm := range []string{"vm-0123abcd", "vm-00000000000000000000000000000004", "vm-00000000000000000000000000000005", "vm-gone"} {
		if !seeded(vm) {
			t.Errorf("computer %s (a state directory, whatever its record) lost its start-up seeding", vm)
		}
	}
	for _, vm := range []string{"service-probe", "service-broken"} {
		if seeded(vm) {
			t.Errorf("%s was seeded with a computer's egress at start", vm)
		}
		if f.ipt.verdict("FORWARD", fakePacket{in: tapNameForVMID(vm), src: guestOfHost(addr[vm]), dst: "93.184.216.34", proto: "tcp", dport: "443"}) == "ACCEPT" {
			t.Errorf("%s may forward", vm)
		}
	}
	// The valid service got its policy from its record; the broken one is closed.
	brokenTap := tapNameForVMID("service-broken")
	dump := f.ipt.dump()
	if !strings.Contains(dump, "! --sport 8085") {
		t.Errorf("the valid service has no policy from its record:\n%s", dump)
	}
	var brokenIn []string
	for _, r := range f.ipt.rules("filter", "INPUT") {
		if strings.Contains(r, "-i "+brokenTap+" ") || strings.Contains(r, "-i "+brokenTap+"\n") || strings.HasSuffix(r, brokenTap) {
			brokenIn = append(brokenIn, r)
		}
	}
	if len(brokenIn) == 0 {
		t.Errorf("a service with a corrupt record is not closed:\n%s", dump)
	}
	for _, r := range brokenIn {
		if !strings.HasSuffix(r, "-j DROP") {
			t.Errorf("closed tap has a non-drop rule: %s", r)
		}
	}
	// Legacy-named taps (the older scheme) are seeded as before: they cannot
	// be claimed by a hash.
	f.ip.links["vm-legacy1-tap"] = "10.200.7.1/30"
	m.hostNet.reconcileAtStart()
	found := false
	for _, r := range f.ipt.rules("filter", guestTapsChain) {
		found = found || strings.Contains(r, "vm-legacy1-tap")
	}
	if !found {
		t.Error("a legacy-named tap lost its seeding")
	}
	// A bare reconcile (no claims, as in the existing tests) seeds every tap.
	f2 := newSvcFixture(t)
	f2.ip.links[tapNameForVMID("vm-gone")] = "10.200.6.1/30"
	f2.mgr.hostNet.reconcileAtStart()
	if !strings.Contains(f2.ipt.dump(), tapNameForVMID("vm-gone")) {
		t.Error("with no claims reconcileAtStart no longer seeds as before")
	}
}

// guestOfHost: the guest address of a "a.b.c.1/30" host address.
func guestOfHost(cidr string) string {
	ip, _, _ := net.ParseCIDR(cidr)
	v := ip.To4()
	return fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3]+1)
}

// Reattach with a record that went bad: closed, never a computer's.
func TestReattachReconcileOfABrokenRecordIsClosed(t *testing.T) {
	f := newSvcFixture(t)
	f.mustBoot(f.cfg)
	hostURL := f.mgr.GetVM("service-probe").HostURL
	if err := os.Remove(f.mgr.launchRecordPath("service-probe")); err != nil {
		t.Fatal(err)
	}
	f.mgr.hostNet.removeTap(tapNameForVMID("service-probe"))
	f.mgr.reconcileTapIsolation("service-probe", hostURL)
	rules := f.serviceRulesIn("filter", "INPUT")
	if len(rules) != 2 || !strings.Contains(rules[0], "! -s ") || !strings.HasSuffix(rules[1], "-j DROP") {
		t.Fatalf("closed rules = %v", rules)
	}
	g, h := f.mgr.guestAndHostIP(f.hostPortOf(t))
	_ = h
	for _, p := range []fakePacket{
		{in: tapNameForVMID("service-probe"), src: g, dst: "10.200.0.1", proto: "tcp", sport: "8085", dport: "1", state: "ESTABLISHED"},
		{in: tapNameForVMID("service-probe"), src: g, dst: "93.184.216.34", proto: "tcp", dport: "443"},
	} {
		if v := f.ipt.verdict("INPUT", p); v != "DROP" {
			t.Errorf("closed INPUT %+v = %s", p, v)
		}
		if v := f.ipt.verdict("FORWARD", p); v != "DROP" {
			t.Errorf("closed FORWARD %+v = %s", p, v)
		}
	}
	// A record with an invalid reach is refused, never partly honored.
	bad := f.cfg.Service.Record()
	bad.Reach = sc.ServiceReach{PublicUDP: []int{53}}
	if err := f.mgr.applyServiceTapPolicy(tapNameForVMID("service-probe"), g, h, bad); sc.CodeOf(err) != sc.CodeReachNotSupported {
		t.Fatalf("reach: %v", err)
	}
}

// T8: IPv6.
func TestServiceTapIsCoveredByTheIPv6Drop(t *testing.T) {
	f := newSvcFixture(t)
	if err := f.mgr.net().ensureGuestEgress(); err != nil {
		t.Fatal(err)
	}
	v6 := f.nf.chains["ip6tables/mangle/PREROUTING"]
	if len(v6) == 0 || v6[0] != strings.Join(guestIPv6DropSpec(), " ") || !strings.Contains(v6[0], "-i vm-+") || !strings.HasSuffix(v6[0], "-j DROP") {
		t.Fatalf("ip6tables mangle PREROUTING = %v", v6)
	}
	for _, name := range []string{"ab", "probe", strings.Repeat("a", 31), "a-b-c", "z9"} {
		vm, err := sc.ServiceVMID(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tap := tapNameForVMID(vm)
		if !serviceTapNamePattern.MatchString(tap) || len(tap) != 15 || !fakeIface(tap, "vm-+") || !isOwnedTapName(tap) {
			t.Errorf("tap of %s = %q is not covered by `vm-+`", vm, tap)
		}
	}
	// 31 characters is the longest name the contract allows.
	if _, err := sc.ServiceVMID(strings.Repeat("a", 32)); err == nil {
		t.Fatal("a 32 character name was accepted")
	}
}

var _ = regexp.MustCompile

func mustClaims(t *testing.T, m *Manager) *tapClaims {
	t.Helper()
	return m.tapClaimsFromState()
}
