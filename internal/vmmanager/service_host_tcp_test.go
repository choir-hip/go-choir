package vmmanager

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func TestServiceTapPolicyHostTCP8082(t *testing.T) {
	tap := tapNameForVMID("service-podcast-worker-b")
	guestIP := "10.200.5.2"
	hostIP := "10.200.5.1"
	reach := sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}, HostTCP: []int{8082}}

	pol := serviceTapPolicy(tap, guestIP, 8085, reach)
	if !pol.hasReach() || !pol.hasHostReach() {
		t.Fatalf("expected both forward reach and host reach: %+v", pol)
	}
	if len(pol.input) < 3 {
		t.Fatalf("unexpected INPUT rules: %+v", pol.input)
	}
	// Position 0 MUST be anti-spoof drop.
	if got := strings.Join(pol.input[0], " "); !strings.Contains(got, "! -s 10.200.5.2/32") || !strings.Contains(got, "-j DROP") {
		t.Fatalf("INPUT[0] is not anti-spoof DROP: %s", got)
	}
	// Position 1 MUST be host_tcp 8082 ACCEPT pinned to guestIP -> 127.0.0.1:8082.
	if got := strings.Join(pol.input[1], " "); !strings.Contains(got, "-s 10.200.5.2/32 -d 127.0.0.1/32 -i "+tap+" -p tcp -m tcp --dport 8082") || !strings.Contains(got, "-j ACCEPT") {
		t.Fatalf("INPUT[1] is not host_tcp 8082 ACCEPT: %s", got)
	}
	// Position 2 MUST drop all other non-ESTABLISHED packets.
	if got := strings.Join(pol.input[2], " "); !strings.Contains(got, "! --ctstate ESTABLISHED") || !strings.Contains(got, "-j DROP") {
		t.Fatalf("INPUT[2] is not non-ESTABLISHED DROP: %s", got)
	}
	// nat PREROUTING must DNAT guestIP -> hostIP:8082 to 127.0.0.1:8082.
	if len(pol.prerouting) != 1 {
		t.Fatalf("expected 1 PREROUTING rule, got %d: %+v", len(pol.prerouting), pol.prerouting)
	}
	pre := strings.Join(pol.prerouting[0], " ")
	for _, want := range []string{"-s " + guestIP + "/32", "-d " + hostIP + "/32", "-i " + tap, "--dport 8082", "-j DNAT --to-destination 127.0.0.1:8082"} {
		if !strings.Contains(pre, want) {
			t.Fatalf("PREROUTING rule %q missing %q", pre, want)
		}
	}

	// Host-only reach (no DNS, no PublicTCP) opens PREROUTING+INPUT 8082 while keeping FORWARD closed.
	hostOnly := serviceTapPolicy(tap, guestIP, 8085, sc.ServiceReach{HostTCP: []int{8082}})
	if hostOnly.hasReach() || !hostOnly.hasHostReach() || len(hostOnly.filterFwd) == 0 {
		t.Fatalf("host-only reach should keep FORWARD closed while installing PREROUTING: %+v", hostOnly)
	}

	// Invalid guestIP (not .2 of a /30) with HostTCP fails closed.
	badIP := serviceTapPolicy(tap, "10.200.5.9", 8085, reach)
	if badIP.hasReach() || badIP.hasHostReach() || len(badIP.input) != 1 {
		t.Fatalf("bad /30 guestIP with HostTCP did not fail closed: %+v", badIP)
	}
}

func TestApplyServiceTapPolicyHostTCPEnablesRouteLocalnetAndFailsClosed(t *testing.T) {
	tap := tapNameForVMID("service-podcast-worker-b")
	guestIP := "10.200.5.2"
	routePath := fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/route_localnet", tap)
	acceptPath := fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/accept_local", tap)

	// 1. Service with HostTCP:[8082] must enable route_localnet=1 and accept_local=1 on the tap.
	ipt := newFakeIPTables(t)
	ip := newFakeIP(nil)
	h, _ := newFakeHostNetWithEgress(t, ipt, ip)
	if err := h.ensureBase(); err != nil {
		t.Fatalf("ensureBase: %v", err)
	}
	writes := map[string]string{}
	h.writeProc = func(path, value string) error {
		writes[path] = value
		return nil
	}
	rec := ServiceLaunchRecord{
		Name:      "podcast-worker-b",
		GuestPort: 8085,
		Reach:     sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}, HostTCP: []int{8082}},
	}
	if err := h.applyServiceTapPolicy(tap, guestIP, rec); err != nil {
		t.Fatalf("applyServiceTapPolicy with HostTCP: %v", err)
	}
	if writes[routePath] != "1" || writes[acceptPath] != "1" {
		t.Fatalf("expected route_localnet=1 and accept_local=1 on %s, got writes=%v", tap, writes)
	}

	// 2. A failed route_localnet sysctl write must fail closed (return error).
	hFail, _ := newFakeHostNetWithEgress(t, newFakeIPTables(t), newFakeIP(nil))
	if err := hFail.ensureBase(); err != nil {
		t.Fatalf("ensureBase: %v", err)
	}
	hFail.writeProc = func(path, value string) error {
		if path == routePath {
			return errors.New("permission denied")
		}
		return nil
	}
	if err := hFail.applyServiceTapPolicy(tap, guestIP, rec); err == nil || !strings.Contains(err.Error(), "route_localnet") {
		t.Fatalf("expected route_localnet failure to fail closed, got err=%v", err)
	}

	// 3. A service WITHOUT HostTCP must NOT write route_localnet or accept_local.
	hNoHost, _ := newFakeHostNetWithEgress(t, newFakeIPTables(t), newFakeIP(nil))
	if err := hNoHost.ensureBase(); err != nil {
		t.Fatalf("ensureBase: %v", err)
	}
	noHostWrites := map[string]string{}
	hNoHost.writeProc = func(path, value string) error {
		noHostWrites[path] = value
		return nil
	}
	recNoHost := ServiceLaunchRecord{
		Name:      "podcast-worker",
		GuestPort: 8085,
		Reach:     sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}},
	}
	if err := hNoHost.applyServiceTapPolicy(tap, guestIP, recNoHost); err != nil {
		t.Fatalf("applyServiceTapPolicy without HostTCP: %v", err)
	}
	if len(noHostWrites) != 0 {
		t.Fatalf("service without HostTCP must not touch proc sysctls, got %v", noHostWrites)
	}
}
