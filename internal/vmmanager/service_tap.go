package vmmanager

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The default-nothing tap policy of a service (build plan S3b, section (d)).
//
// What a service's tap may carry, and nothing else: the HOST reaches the
// guest's health port over the tap (host to guest: it leaves through OUTPUT,
// which these rules do not touch), and the guest's TCP replies on that port
// come back on flows the host opened (ESTABLISHED, source port = the guest
// port, source address = the guest's). Nothing the guest starts is carried:
//
//	INPUT   (the host's own addresses, every port, the wildcard listeners)
//	  1  ! -s <guest>      -i <tap>                       DROP  anti-spoof, first
//	  2  -i <tap>  ! ESTABLISHED                          DROP  nothing guest-initiated
//	  3  -i <tap>  tcp ! --sport <guest port>             DROP  only the health flow (or multiport ! --sports <p1>,<p2> when http_ingress is declared)
//	  4  -i <tap>  ! tcp                                  DROP  no UDP, no ICMP
//	  (what survives is an established reply, and goes on to the host's own
//	   INPUT rules, which accept established replies as they do for any peer)
//	FORWARD
//	  1  -i <tap>                                         DROP  nowhere, tap to tap included
//	  2  -o <tap>                                         DROP  nothing is forwarded to it
//
// For a ZERO reach there is no ACCEPT in this policy, no nat rule, no DNS, no egress entry in
// CHOIR-GUEST-TAPS, and route_localnet stays 0. When reach.HostTCP declares an allowed host
// loopback port (currently only 8082 for home-hosted services that cannot hairpin to home's
// public IP), INPUT inserts a narrow `-s <guest> -d 127.0.0.1 -i <tap> -p tcp --dport <p> ACCEPT`
// immediately after the anti-spoof DROP and before the non-ESTABLISHED DROP, nat PREROUTING
// DNATs `<tap host IP>:<p>` to `127.0.0.1:<p>`, and route_localnet/accept_local are enabled
// on that tap only (failing closed on sysctl error). A tap whose launch record is missing or
// invalid gets the closed variant: rule 1, every INPUT packet dropped, and the FORWARD drops.
//
// Why flat rules and not a per-tap chain: a RETURN inside a builtin chain
// ends it at the policy and would skip the host's own INPUT rules, so a chain
// would need the same negated matches inside it; every rule carries the tap's
// ownership comment (go-choir-vm-<tap>), so stop, a failed launch and the
// start-up orphan sweep remove it with the machinery that already removes a
// computer's, and no chain exists to leak.
//
// IPv6: the global ip6tables rule `-i vm-+ -j DROP` in mangle PREROUTING
// (guest_egress.go guestIPv6DropSpec) matches every tap tapNameForVMID makes,
// "vm-" plus twelve characters, for any VM id, service ids included; a test
// pins that for names of length 2 and 31.

func serviceTapInputSpecs(tap, guestIP string, guestPort int) [][]string {
	return serviceTapInputSpecsWithIngress(tap, guestIP, guestPort, 0)
}

func serviceTapInputSpecsWithIngress(tap, guestIP string, guestPort, httpIngressGuestPort int) [][]string {
	c := tapComment(tap)
	if guestPort <= 0 { // the closed variant
		return [][]string{
			tapInputDropSpec(tap, guestIP),
			{"-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
		}
	}
	var sportDrop []string
	if httpIngressGuestPort > 0 && httpIngressGuestPort != guestPort {
		lo, hi := guestPort, httpIngressGuestPort
		if lo > hi {
			lo, hi = hi, lo
		}
		sportDrop = []string{"-i", tap, "-p", "tcp", "-m", "multiport", "!", "--sports", fmt.Sprintf("%d,%d", lo, hi), "-m", "comment", "--comment", c, "-j", "DROP"}
	} else {
		sportDrop = []string{"-i", tap, "-p", "tcp", "-m", "tcp", "!", "--sport", fmt.Sprintf("%d", guestPort), "-m", "comment", "--comment", c, "-j", "DROP"}
	}
	return [][]string{
		tapInputDropSpec(tap, guestIP),
		{"-i", tap, "-m", "conntrack", "!", "--ctstate", "ESTABLISHED", "-m", "comment", "--comment", c, "-j", "DROP"},
		sportDrop,
		{"!", "-p", "tcp", "-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
	}
}

func serviceTapForwardSpecs(tap string) [][]string {
	c := tapComment(tap)
	return [][]string{
		{"-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
		{"-o", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
	}
}

// --- reach (station W1) -------------------------------------------------------
//
// A service whose launch record names a reach (ServiceReach: dns, public_tcp
// 80 and 443; docs/design/service-vm-worker-slice-2026-12-07.md section 5)
// gets the S3b rules plus a narrowing, in two independent layers, so no order
// of the filter rules can widen it:
//
//	filter INPUT            unchanged: the guest reaches no host socket
//	mangle CHOIR-SVC-<tap>  ! -s <guest> DROP; tcp --dports <P> RETURN;
//	                        [dns] udp --dport 53 RETURN; DROP
//	mangle FORWARD          -i <tap> -> CHOIR-SVC-<tap>;
//	                        -o <tap> ! RELATED,ESTABLISHED DROP
//	filter CHOIR-GUEST-TAPS -s <guest> -i <tap> tcp --dports <P> ACCEPT;
//	                        [dns] udp --dport 53 ACCEPT
//	nat POSTROUTING         -s <subnet> ! -d <subnet> MASQUERADE
//
// <P> is public_tcp plus 53 when dns, sorted. S3b's two filter FORWARD drops
// and its two unconditional mangle drops are absent for a reach tap (they would
// forward nothing). Every rule carries the tap's ownership comment, so stop, a
// failed launch and the orphan sweep remove it with what removes a computer's;
// the chain is found by its name (serviceChainName) and removed with its jump.
// A zero reach compiles to exactly S3b's set.

// serviceChainPrefix names the mangle chain of a reach tap: prefix + tap, 25
// characters (iptables allows 28).
const serviceChainPrefix = "CHOIR-SVC-"

func serviceChainName(tap string) string { return serviceChainPrefix + tap }

// serviceChainTap is the tap a chain name says it belongs to: only a chain of
// the exact form CHOIR-SVC-<service tap name> is a service's.
func serviceChainTap(chain string) (string, bool) {
	tap := strings.TrimPrefix(chain, serviceChainPrefix)
	if tap == chain || !serviceTapNamePattern.MatchString(tap) {
		return "", false
	}
	return tap, true
}

// tapRuleSet is everything a service tap owns, by table and chain, in order.
type tapRuleSet struct {
	input      [][]string // filter INPUT; the first is the anti-spoof drop (or the only drop of the total close)
	filterFwd  [][]string // filter FORWARD drops (no reach)
	guestTaps  [][]string // filter CHOIR-GUEST-TAPS accepts (reach)
	masq       [][]string // nat POSTROUTING (reach)
	prerouting [][]string // nat PREROUTING DNATs (host_tcp reach)
	mangleFwd  [][]string // mangle FORWARD, in order
	chain      string     // the mangle chain ("" when the tap has none)
	chainRules [][]string // its rules, in order
}

func (r tapRuleSet) hasReach() bool     { return r.chain != "" }
func (r tapRuleSet) hasHostReach() bool { return len(r.prerouting) > 0 }

// tapHostIPForGuest derives the host end (.1) of a Firecracker /30 tap subnet
// from the guest address (.2), matching Manager.guestAndHostIP.
func tapHostIPForGuest(guestIP string) (string, bool) {
	ip := net.ParseIP(guestIP).To4()
	if ip == nil || ip[3]%4 != 2 {
		return "", false
	}
	host := make(net.IP, 4)
	copy(host, ip)
	host[3]--
	return host.String(), true
}

// serviceTapPolicy compiles a launch record's port and reach to the rules of
// one tap (pure). guestIP "" is the total close; guestPort <= 0 the closed
// variant; a zero or invalid reach is S3b's set, byte for byte. An invalid
// reach is never honored in part (callers refuse it before: applyServiceTapPolicy).
func serviceTapPolicy(tap, guestIP string, guestPort int, reach sc.ServiceReach) tapRuleSet {
	return serviceTapPolicyWithIngress(tap, guestIP, guestPort, reach, nil)
}

// serviceTapPolicyWithIngress is serviceTapPolicy with an optional S7 inbound
// HTTP serving port. When httpIngress is nil, the result is byte-for-byte
// identical to serviceTapPolicy. When non-nil and valid, INPUT admits
// ESTABLISHED replies from both guestPort and httpIngress.GuestPort (all other
// ports and guest-initiated flows remain dropped). An invalid httpIngress fails
// closed with the total close.
func serviceTapPolicyWithIngress(tap, guestIP string, guestPort int, reach sc.ServiceReach, httpIngress *sc.ServiceHTTPIngress) tapRuleSet {
	c := tapComment(tap)
	var rs tapRuleSet
	httpPort := 0
	if httpIngress != nil {
		httpPort = httpIngress.GuestPort
	}
	hostIP := ""
	if len(reach.HostTCP) > 0 && guestIP != "" {
		var ok bool
		hostIP, ok = tapHostIPForGuest(guestIP)
		if !ok {
			// Cannot derive the tap's /30 host address for host_tcp DNAT: fail closed.
			rs.input = [][]string{{"-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"}}
			rs.filterFwd = serviceTapForwardSpecs(tap)
			rs.mangleFwd = serviceForwardSpecs(tap)
			return rs
		}
	}
	switch {
	case guestIP == "" || reach.Validate() != nil || (httpIngress != nil && httpIngress.Validate(guestPort) != nil):
		// The total close: no address, so every packet in from the tap is
		// dropped (an invalid reach or http_ingress gets it too: the health
		// flow is not kept for a record that cannot be honored).
		rs.input = [][]string{{"-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"}}
	default:
		rs.input = serviceTapInputSpecsWithIngress(tap, guestIP, guestPort, httpPort)
		if guestPort > 0 && len(reach.HostTCP) > 0 {
			// Insert host_tcp INPUT accepts immediately after the anti-spoof
			// drop (index 0) and before the non-ESTABLISHED DROP. Each rule
			// pins source to guestIP/32 and destination to 127.0.0.1/32, which
			// only this tap's PREROUTING DNAT reaches.
			withHost := make([][]string, 0, len(rs.input)+len(reach.HostTCP))
			withHost = append(withHost, rs.input[0])
			for _, p := range reach.HostTCP {
				portStr := strconv.Itoa(p)
				withHost = append(withHost, tapHostServiceInputRuleSpec(tap, guestIP, "tcp", portStr, c))
				rs.prerouting = append(rs.prerouting, []string{
					"-s", guestIP + "/32", "-d", hostIP + "/32", "-i", tap,
					"-p", "tcp", "-m", "tcp", "--dport", portStr,
					"-m", "comment", "--comment", c,
					"-j", "DNAT", "--to-destination", "127.0.0.1:" + portStr,
				})
			}
			withHost = append(withHost, rs.input[1:]...)
			rs.input = withHost
		}
	}
	hasForwardReach := reach.DNS || len(reach.PublicTCP) > 0
	if len(rs.input) == 1 || guestPort <= 0 || !hasForwardReach {
		rs.filterFwd = serviceTapForwardSpecs(tap)
		rs.mangleFwd = serviceForwardSpecs(tap)
		return rs
	}
	ports := make([]int, 0, len(reach.PublicTCP)+1)
	ports = append(ports, reach.PublicTCP...)
	if reach.DNS {
		ports = append(ports, 53)
	}
	sort.Ints(ports)
	list := make([]string, len(ports))
	for i, p := range ports {
		list[i] = strconv.Itoa(p)
	}
	dports := strings.Join(list, ",")
	comment := []string{"-m", "comment", "--comment", c}
	with := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	rs.chain = serviceChainName(tap)
	rs.chainRules = [][]string{
		with([]string{"!", "-s", guestIP + "/32"}, comment, []string{"-j", "DROP"}),
		with([]string{"-p", "tcp", "-m", "multiport", "--dports", dports}, comment, []string{"-j", "RETURN"}),
	}
	rs.guestTaps = [][]string{
		with([]string{"-s", guestIP + "/32", "-i", tap, "-p", "tcp", "-m", "multiport", "--dports", dports}, comment, []string{"-j", "ACCEPT"}),
	}
	if reach.DNS {
		rs.chainRules = append(rs.chainRules, with([]string{"-p", "udp", "-m", "udp", "--dport", "53"}, comment, []string{"-j", "RETURN"}))
		rs.guestTaps = append(rs.guestTaps, with([]string{"-s", guestIP + "/32", "-i", tap, "-p", "udp", "-m", "udp", "--dport", "53"}, comment, []string{"-j", "ACCEPT"}))
	}
	rs.chainRules = append(rs.chainRules, with(comment, []string{"-j", "DROP"}))
	rs.masq = [][]string{tapMasqueradeSpec(tap, guestIP)}
	rs.mangleFwd = [][]string{
		with([]string{"-i", tap}, comment, []string{"-j", rs.chain}),
		with([]string{"-o", tap, "-m", "conntrack", "!", "--ctstate", "RELATED,ESTABLISHED"}, comment, []string{"-j", "DROP"}),
	}
	return rs
}

// ensureServiceTap installs a service tap's policy from its record's guest
// port (0: closed) and no reach: the S3b rules. Idempotent; it converges a tap
// that held anything else (a computer's egress ACCEPT, a DNAT, a reach) to
// exactly this.
func (h *hostNet) ensureServiceTap(tap, guestIP string, guestPort int) error {
	return h.ensureServiceTapReach(tap, guestIP, guestPort, sc.ServiceReach{})
}

// ensureServiceTapReach is ensureServiceTap with the record's reach. Any
// failure is an error, and a reach tap whose rules did not all install (or
// verify) is closed totally before it returns: no reach rule or chain of the
// tap stands.
func (h *hostNet) ensureServiceTapReach(tap, guestIP string, guestPort int, reach sc.ServiceReach) error {
	return h.ensureServiceTapPolicy(tap, guestIP, guestPort, reach, nil)
}

// ensureServiceTapPolicy installs a service tap's policy from its health port,
// optional egress reach, and optional S7 inbound HTTP ingress port.
func (h *hostNet) ensureServiceTapPolicy(tap, guestIP string, guestPort int, reach sc.ServiceReach, httpIngress *sc.ServiceHTTPIngress) error {
	if !isOwnedTapName(tap) {
		return fmt.Errorf("refuse firewall rules for %q: not a guest tap name", tap)
	}
	// IPv6 is part of the policy: the global `-i vm-+` drop is installed by
	// this path itself, so no caller (launch, a refused reattach, a rebuild)
	// can leave a service tap with IPv6 unfiltered.
	//
	// FAIL CLOSED: the floor and the base are what a policy normally stands on,
	// but the tap's own drops need neither. When either fails the tap gets the
	// total close (INPUT and both FORWARD drops, no address needed) before the
	// error is returned, so a failing gate never leaves the tap with no drops.
	floorErr := h.ensureGuestEgress()
	h.mu.Lock()
	defer h.mu.Unlock()
	var baseErr error
	if floorErr == nil {
		baseErr = h.ensureBaseLocked()
	}
	if floorErr != nil || baseErr != nil {
		gate := baseErr
		if floorErr != nil {
			gate = fmt.Errorf("guest egress policy: %w", floorErr)
		}
		if err := h.ensureServiceTapLocked(tap, "", 0, sc.ServiceReach{}, nil); err != nil {
			return errors.Join(gate, fmt.Errorf("and the total close of %s failed: %w", tap, err))
		}
		return gate
	}
	return h.ensureServiceTapLocked(tap, guestIP, guestPort, reach, httpIngress)
}

// totalCloseServiceTap drops everything in from the tap and forwarded either
// way, with no gate in front of it and no address needed: the last resort of
// every path that cannot install a policy.
func (h *hostNet) totalCloseServiceTap(tap string) error {
	if !isOwnedTapName(tap) {
		return fmt.Errorf("refuse firewall rules for %q: not a guest tap name", tap)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ensureServiceTapLocked(tap, "", 0, sc.ServiceReach{}, nil)
}

func (h *hostNet) ensureServiceTapLocked(tap, guestIP string, guestPort int, reach sc.ServiceReach, httpIngress *sc.ServiceHTTPIngress) error {
	// guestIP "" is the total close: no address to bind to, so every packet
	// in from the tap and every one forwarded either way is dropped.
	if guestIP != "" {
		if ip := net.ParseIP(guestIP); ip == nil || ip.To4() == nil {
			return fmt.Errorf("refuse firewall rules for %s: bad guest IP %q", tap, guestIP)
		}
	}
	if verr := reach.Validate(); verr != nil {
		// Never partly honored: the total close, and the refusal.
		if cerr := h.installServiceTapLocked(tap, serviceTapPolicy(tap, "", 0, sc.ServiceReach{})); cerr != nil {
			return errors.Join(verr, fmt.Errorf("and the total close of %s failed: %w", tap, cerr))
		}
		return verr
	}
	if httpIngress != nil {
		if verr := httpIngress.Validate(guestPort); verr != nil {
			if cerr := h.installServiceTapLocked(tap, serviceTapPolicy(tap, "", 0, sc.ServiceReach{})); cerr != nil {
				return errors.Join(verr, fmt.Errorf("and the total close of %s failed: %w", tap, cerr))
			}
			return verr
		}
	}
	pol := serviceTapPolicyWithIngress(tap, guestIP, guestPort, reach, httpIngress)
	err := h.installServiceTapLocked(tap, pol)
	if err == nil || (!pol.hasReach() && !pol.hasHostReach()) {
		return err
	}
	// The reach did not install or verify: nothing of it may stand.
	if cerr := h.installServiceTapLocked(tap, serviceTapPolicy(tap, "", 0, sc.ServiceReach{})); cerr != nil {
		return errors.Join(err, fmt.Errorf("and the total close of %s failed: %w", tap, cerr))
	}
	return err
}

// installServiceTapLocked converges the tap to the rule set. The order is the
// design's (5.3), fixed: what only narrows goes first, what lets a packet
// through last.
func (h *hostNet) installServiceTapLocked(tap string, pol tapRuleSet) error {
	if h.egress == nil {
		return fmt.Errorf("guest egress installer missing: the forward drops of %s cannot be installed", tap)
	}
	// Drops first, each set inserted so the first spec ends at position 1
	// (the anti-spoof rule is the first rule of INPUT for this tap).
	reversed := func(specs [][]string) []desiredRule {
		out := make([]desiredRule, 0, len(specs))
		for i := len(specs) - 1; i >= 0; i-- {
			out = append(out, desiredRule{spec: specs[i], insertAt: 1})
		}
		return out
	}
	appended := func(specs [][]string) []desiredRule {
		out := make([]desiredRule, 0, len(specs))
		for _, s := range specs {
			out = append(out, desiredRule{spec: s})
		}
		return out
	}
	if pol.hasReach() {
		// The mangle chain is built complete, then its jump and the reply drop.
		if err := h.egress.ensureServiceReachMangle(tap, pol.mangleFwd, pol.chain, pol.chainRules); err != nil {
			return err
		}
	}
	if err := h.reconcileTapChainLocked("filter", "INPUT", tap, reversed(pol.input)); err != nil {
		return err
	}
	if err := h.antiSpoofFirstLocked(tap, pol.input[0]); err != nil {
		return err
	}
	if !pol.hasReach() {
		if err := h.reconcileTapChainLocked("filter", "FORWARD", tap, reversed(pol.filterFwd)); err != nil {
			return err
		}
		// Forwarding to and from the tap is also dropped in the MANGLE table's
		// FORWARD chain, which runs before the filter table: no order of the
		// filter FORWARD rules (the base jumps re-inserted above the drops, a
		// flush, a computer's broad ACCEPT) can let a packet through. By
		// construction, not by position.
		if err := h.egress.ensureServiceForward(tap); err != nil {
			return err
		}
		// A reach the tap held before is taken out only after the drops stand.
		if err := h.egress.removeServiceReachMangle(tap); err != nil {
			return err
		}
	}
	// Only after the narrowing stands: the ACCEPTs of a reach (none otherwise:
	// nothing of a computer's remains for this tap) and the nat rule.
	if err := h.reconcileTapChainLocked("filter", guestTapsChain, tap, appended(pol.guestTaps)); err != nil {
		return err
	}
	if err := h.reconcileTapChainLocked("nat", "POSTROUTING", tap, appended(pol.masq)); err != nil {
		return err
	}
	if err := h.reconcileTapChainLocked("nat", "PREROUTING", tap, appended(pol.prerouting)); err != nil {
		return err
	}
	if err := h.reconcileTapChainLocked("nat", "OUTPUT", tap, nil); err != nil {
		return err
	}
	if pol.hasHostReach() {
		// Linux silently drops DNAT to 127.0.0.1 arriving on a non-loopback
		// tap unless route_localnet=1 is enabled on that tap (matching
		// setupHostNetworking). Filter INPUT is already locked down above
		// (anti-spoof first, pinned guestIP->127.0.0.1:<port> ACCEPT, then
		// non-ESTABLISHED DROP for every other port), so enabling it here
		// exposes only the declared host_tcp port(s). Fail closed on error.
		if h.writeProc == nil {
			return fmt.Errorf("enable route_localnet on %s: writeProc unavailable", tap)
		}
		if err := h.writeProc(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/route_localnet", tap), "1"); err != nil {
			return fmt.Errorf("enable route_localnet on %s: %w", tap, err)
		}
		if err := h.writeProc(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/accept_local", tap), "1"); err != nil {
			return fmt.Errorf("enable accept_local on %s: %w", tap, err)
		}
	}
	if pol.hasReach() {
		// Last: S3b's filter FORWARD drops go, and the reach is open.
		if err := h.reconcileTapChainLocked("filter", "FORWARD", tap, nil); err != nil {
			return err
		}
		return h.verifyServiceTapLocked(tap, pol)
	}
	if pol.hasHostReach() {
		return h.verifyServiceTapLocked(tap, pol)
	}
	return nil
}

// verifyServiceTapLocked checks every rule of a reach tap present (-C), in all
// four tables: a rule the kernel does not hold is a Start error.
func (h *hostNet) verifyServiceTapLocked(tap string, pol tapRuleSet) error {
	for _, c := range []struct {
		table, chain string
		specs        [][]string
	}{
		{"filter", "INPUT", pol.input},
		{"filter", guestTapsChain, pol.guestTaps},
		{"nat", "POSTROUTING", pol.masq},
		{"nat", "PREROUTING", pol.prerouting},
	} {
		for _, spec := range c.specs {
			if _, err := h.ipt(c.table, append([]string{"-C", c.chain}, spec...)...); err != nil {
				return fmt.Errorf("verify %s/%s rule of %s %v: %w", c.table, c.chain, tap, spec, err)
			}
		}
	}
	if !pol.hasReach() {
		return nil
	}
	return h.egress.verifyServiceReachMangle(tap, pol.mangleFwd, pol.chain, pol.chainRules)
}

// antiSpoofFirstLocked makes the tap's first INPUT rule the first spec of
// input (the anti-spoof drop, or the only rule of the total close). The
// reconcile inserts what is missing above what is present, so a tap that
// already held the anti-spoof rule (a closed variant being opened) has it
// below the new ones. Every rule is a DROP, so nothing leaks meanwhile, but the
// order is the policy's and is made so: a copy goes in at position 1, then the
// later copy is deleted BY NUMBER (a delete by specification would take the
// first copy, the one just inserted). The listing is taken again after each
// step; an anti-spoof rule that is still not first is an error.
func (h *hostNet) antiSpoofFirstLocked(tap string, first []string) error {
	want := ruleKey(first)
	owned := func() (keys []string, numbers []int, err error) {
		rules, err := h.listChainLocked("filter", "INPUT")
		if err != nil {
			return nil, nil, err
		}
		for i, r := range rules {
			if ruleOwnerTap(r.spec) == tap {
				keys, numbers = append(keys, ruleKey(r.spec)), append(numbers, i+1)
			}
		}
		return keys, numbers, nil
	}
	keys, _, err := owned()
	if err != nil {
		return err
	}
	if len(keys) > 0 && keys[0] == want {
		return nil
	}
	if _, err := h.ipt("filter", append([]string{"-I", "INPUT", "1"}, first...)...); err != nil {
		return fmt.Errorf("put the anti-spoof drop of %s first: %w", tap, err)
	}
	keys, numbers, err := owned()
	if err != nil {
		return err
	}
	for i := len(keys) - 1; i >= 1; i-- { // highest number first: the others do not shift
		if keys[i] == want {
			if _, err := h.ipt("filter", "-D", "INPUT", fmt.Sprintf("%d", numbers[i])); err != nil {
				return fmt.Errorf("remove a later anti-spoof copy of %s: %w", tap, err)
			}
		}
	}
	if keys, _, err = owned(); err != nil {
		return err
	}
	if len(keys) == 0 || keys[0] != want {
		return fmt.Errorf("the anti-spoof drop of %s is not the first of its INPUT rules", tap)
	}
	return nil
}

// THE RULE for deciding what a tap is: THE INTERFACE'S NAME. A service's tap
// is "vm-0" + 11 base32 characters (tapNameForVMID); a computer's is "vm-" + 12
// characters of the base32 alphabet, which has no 0, so the two sets are
// disjoint by construction. At vmctl's start a live interface with the service
// prefix is a service tap, always, with no directory, record or process
// needed: it gets the total close unless a readable valid launch record of a
// service gives its health port (the address is the tap's own). Every other
// interface is treated exactly as it was before services existed. An earlier
// form of this change decided from state directories, then launch records,
// then the process table, and each missed or broke a real case; the decision
// moved to the one fact that is on the kernel object itself.

// serviceClaim is what a service's launch record says of its tap.
type serviceClaim struct {
	name string
	rec  *ServiceLaunchRecord // the VALID launch record; nil: none, the total close
}

// applyServiceTapPolicy installs a service tap's rules from its launch record:
// the one refusal and the one installation that launch, reattach and vmctl's
// start all reach. The record's reach is compiled by serviceTapPolicy; one that
// does not validate (a stored record cannot carry one, but a claim is built by
// hand) is refused, never partly honored, and the tap is closed.
func (h *hostNet) applyServiceTapPolicy(tap, guestIP string, rec ServiceLaunchRecord) error {
	return h.ensureServiceTapPolicy(tap, guestIP, rec.GuestPort, rec.Reach, rec.HTTPIngress)
}

// tapClaimsFromState reads the launch records of the services, by tap name
// (a service's tap name is the hash of its state directory's name): the
// service- directories, valid record or not. It decides nothing about which
// interface is a service's; an unreadable state directory only means no
// record, so every service tap is closed totally.
func (m *Manager) tapClaimsFromState() *tapClaims {
	c := &tapClaims{stateDir: m.cfg.StateDir, service: map[string]serviceClaim{}}
	entries, err := os.ReadDir(m.cfg.StateDir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("vmmanager: warning: cannot read the state directory %s: no service gets a policy from a record; every service tap is closed totally: %v", m.cfg.StateDir, err)
			c.unreadable = true // not "no service": a failed link listing then fails Start
		}
		return c
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || !strings.HasPrefix(name, sc.ServiceVMPrefix) {
			continue
		}
		cl := serviceClaim{name: name}
		if rec, ok := m.serviceRecordFor(name); ok {
			cl.rec = &rec
		}
		c.service[tapNameForVMID(name)] = cl
	}
	return c
}

// --- the mangle FORWARD drops of a service tap --------------------------------

func serviceForwardSpecs(tap string) [][]string {
	c := tapComment(tap)
	return [][]string{
		{"-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
		{"-o", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
	}
}

// ensureServiceForward installs `-i <tap> -j DROP` and `-o <tap> -j DROP` at
// the top of the mangle FORWARD chain. Idempotent.
func (g *guestEgressInstaller) ensureServiceForward(tap string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	// Idempotent: each rule is checked, only an absent one is inserted, and a
	// failure removes only what THIS call inserted. A re-apply over an intact
	// pair inserts nothing and so has nothing to roll back; a rule an earlier
	// install owns is never removed by a later failed one.
	specs := serviceForwardSpecs(tap)
	var inserted [][]string
	for i := len(specs) - 1; i >= 0; i-- { // the first spec ends at position 1
		if _, err := g.run(g.ipt, append([]string{"-t", "mangle", "-C", "FORWARD"}, specs[i]...)...); err == nil {
			continue
		}
		if out, err := g.run(g.ipt, append([]string{"-t", "mangle", "-I", "FORWARD", "1"}, specs[i]...)...); err != nil {
			for _, spec := range inserted {
				_, _ = g.run(g.ipt, append([]string{"-t", "mangle", "-D", "FORWARD"}, spec...)...)
			}
			return fmt.Errorf("mangle forward drop for %s: %v (%s)", tap, err, strings.TrimSpace(string(out)))
		}
		inserted = append(inserted, specs[i])
	}
	return nil
}

// removeServiceForward deletes every mangle FORWARD rule the tap owns, then its
// reach chain (the jump is gone by then), decided from the kernel's listing (a
// service started before a vmctl restart is taken out as well as one this
// process installed). A listing or deletion failure is returned, never read as
// "nothing there".
func (g *guestEgressInstaller) removeServiceForward(tap string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	err := g.deleteMangleForwardLocked(func(owner string) bool { return owner == tap })
	return errors.Join(err, g.deleteServiceChainsLocked(func(owner string) bool { return owner == tap }))
}

func (g *guestEgressInstaller) deleteMangleForwardLocked(match func(owner string) bool) error {
	return g.deleteMangleForwardWhereLocked(func(owner string, _ []string) bool { return match(owner) })
}

func (g *guestEgressInstaller) deleteMangleForwardWhereLocked(match func(owner string, spec []string) bool) error {
	// SERVICE-ONLY: only a service tap's name is ever matched, so a computer's
	// mangle rule survives its own teardown and every sweep.
	out, err := g.run(g.ipt, "-t", "mangle", "-S", "FORWARD")
	if err != nil {
		return fmt.Errorf("list the mangle forward chain: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	var firstErr error
	for _, r := range parseListedRules(out) {
		if owner := ruleOwnerTap(r.spec); owner != "" && serviceTapNamePattern.MatchString(owner) && match(owner, r.spec) {
			if dout, err := g.run(g.ipt, append([]string{"-t", "mangle", "-D", "FORWARD"}, r.spec...)...); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("delete a mangle forward rule of %s: %v (%s)", owner, err, strings.TrimSpace(string(dout)))
			}
		}
	}
	return firstErr
}

// listMangleLocked reads the whole mangle table: the chains that exist and the
// rules of each. A failure is an error, never "no chains".
func (g *guestEgressInstaller) listMangleLocked() (chains map[string]bool, rules map[string][]listedRule, err error) {
	out, err := g.run(g.ipt, "-t", "mangle", "-S")
	if err != nil {
		return nil, nil, fmt.Errorf("list the mangle table: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	chains, rules = map[string]bool{}, map[string][]listedRule{}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && (f[0] == "-N" || f[0] == "-P") {
			chains[f[1]] = true
		}
	}
	for _, r := range parseListedRules(out) {
		rules[r.chain] = append(rules[r.chain], r)
	}
	return chains, rules, nil
}

// deleteServiceChainsLocked flushes and deletes the reach chains whose tap
// matches. ONLY a chain named CHOIR-SVC-<service tap name> is ever touched.
// The jumps must be gone first (the kernel refuses a referenced chain: an error).
func (g *guestEgressInstaller) deleteServiceChainsLocked(match func(tap string) bool) error {
	chains, _, err := g.listMangleLocked()
	if err != nil {
		return err
	}
	var names []string
	for name := range chains {
		if tap, ok := serviceChainTap(name); ok && match(tap) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var firstErr error
	for _, name := range names {
		for _, op := range []string{"-F", "-X"} {
			if out, err := g.run(g.ipt, "-t", "mangle", op, name); err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("mangle %s %s: %v (%s)", op, name, err, strings.TrimSpace(string(out)))
				}
				break
			}
		}
	}
	return firstErr
}

// sweepServiceForward removes the mangle FORWARD drops, jumps and reach chains
// of taps that no longer exist (a crash left them), as sweepOrphans does for
// the filter and nat rules. A listing or deletion failure is returned.
func (h *hostNet) sweepServiceForward(live map[string]bool) error {
	if h.egress == nil || len(live) == 0 {
		return nil
	}
	g := h.egress
	g.mu.Lock()
	defer g.mu.Unlock()
	err := g.deleteMangleForwardLocked(func(owner string) bool { return !live[owner] })
	return errors.Join(err, g.deleteServiceChainsLocked(func(tap string) bool { return !live[tap] }))
}

// ensureServiceReachMangle installs the mangle half of a reach tap: its chain,
// built complete BEFORE anything jumps to it (a chain that exists but differs
// is rebuilt behind a DROP guard, so it is never open while it changes), then
// the tap's mangle FORWARD rules (the jump, the reply drop) on top, and then
// every other FORWARD rule the tap owns (S3b's unconditional drops, which would
// drop what the chain returns) is removed. Idempotent: an intact install runs
// no mutation.
func (g *guestEgressInstaller) ensureServiceReachMangle(tap string, forward [][]string, chain string, chainRules [][]string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	chains, rules, err := g.listMangleLocked()
	if err != nil {
		return err
	}
	mangle := func(args ...string) error {
		if out, err := g.run(g.ipt, append([]string{"-t", "mangle"}, args...)...); err != nil {
			return fmt.Errorf("mangle %s: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if !chains[chain] {
		if err := mangle("-N", chain); err != nil {
			return err
		}
	}
	current := rules[chain]
	if !sameRules(current, chainRules) {
		guard := chainRules[len(chainRules)-1] // the chain's own last rule: a DROP
		guarded := len(current) > 0
		if guarded {
			if err := mangle(append([]string{"-I", chain, "1"}, guard...)...); err != nil {
				return err
			}
			for range current {
				if err := mangle("-D", chain, "2"); err != nil {
					return fmt.Errorf("clear %s (the guard stays, the chain drops): %w", chain, err)
				}
			}
		}
		for _, spec := range chainRules {
			if err := mangle(append([]string{"-A", chain}, spec...)...); err != nil {
				return fmt.Errorf("fill %s (a partial chain is not jumped to): %w", chain, err)
			}
		}
		if guarded {
			if err := mangle(append([]string{"-D", chain}, guard...)...); err != nil {
				return fmt.Errorf("remove the rebuild guard of %s: %w", chain, err)
			}
		}
	}
	// The tap's mangle FORWARD rules are exactly forward, in order.
	owned := func(list []listedRule) (keys []string, numbers []int) {
		for i, r := range list {
			if ruleOwnerTap(r.spec) == tap {
				keys, numbers = append(keys, ruleKey(r.spec)), append(numbers, i+1)
			}
		}
		return keys, numbers
	}
	want := make([]string, len(forward))
	for i, spec := range forward {
		want[i] = ruleKey(spec)
	}
	keys, _ := owned(rules["FORWARD"])
	if strings.Join(keys, "\n") == strings.Join(want, "\n") {
		return nil
	}
	for i := len(forward) - 1; i >= 0; i-- { // the new set stands on top before any old rule goes
		if err := mangle(append([]string{"-I", "FORWARD", "1"}, forward[i]...)...); err != nil {
			return err
		}
	}
	out, err := g.run(g.ipt, "-t", "mangle", "-S", "FORWARD")
	if err != nil {
		return fmt.Errorf("list the mangle forward chain: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	keys, numbers := owned(parseListedRules(out))
	for i := len(keys) - 1; i >= len(forward); i-- { // highest number first: the others do not shift
		if err := mangle("-D", "FORWARD", strconv.Itoa(numbers[i])); err != nil {
			return fmt.Errorf("remove an older mangle forward rule of %s: %w", tap, err)
		}
	}
	return nil
}

// removeServiceReachMangle takes out what a reach tap held in mangle when it
// becomes a zero-reach or closed one: the jump and the reply drop (every
// mangle FORWARD rule of the tap but S3b's two drops) and then its chain. The
// drops stand first (the caller installed them), so nothing opens meanwhile.
func (g *guestEgressInstaller) removeServiceReachMangle(tap string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	keep := map[string]bool{}
	for _, spec := range serviceForwardSpecs(tap) {
		keep[ruleKey(spec)] = true
	}
	err := g.deleteMangleForwardWhereLocked(func(owner string, spec []string) bool { return owner == tap && !keep[ruleKey(spec)] })
	if err != nil {
		return err
	}
	return g.deleteServiceChainsLocked(func(owner string) bool { return owner == tap })
}

// verifyServiceReachMangle checks (-C) the chain's rules and the tap's mangle
// FORWARD rules present.
func (g *guestEgressInstaller) verifyServiceReachMangle(tap string, forward [][]string, chain string, chainRules [][]string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range []struct {
		chain string
		specs [][]string
	}{{"FORWARD", forward}, {chain, chainRules}} {
		for _, spec := range c.specs {
			if out, err := g.run(g.ipt, append([]string{"-t", "mangle", "-C", c.chain}, spec...)...); err != nil {
				return fmt.Errorf("verify mangle/%s rule of %s %v: %v (%s)", c.chain, tap, spec, err, strings.TrimSpace(string(out)))
			}
		}
	}
	return nil
}

// removeLegacyTapIfPresent deletes an interface of the pre-name-rule form of a
// service's tap (computerFormTapName of a service id), with its rules. Such a
// tap exists only if a service was launched by code that predates the name
// rule; it is never seeded or left as a computer's. Absent ("does not exist")
// is nil; present and not deletable, or an unknown answer, is an error.
func (h *hostNet) removeLegacyTapIfPresent(old string) error {
	if !isOwnedTapName(old) {
		return fmt.Errorf("refuse to remove %q: not a guest tap name", old)
	}
	if _, err := h.ip("link", "show", old); err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return nil
		}
		return fmt.Errorf("cannot tell whether the old-form tap %s exists: %w", old, err)
	}
	var errs []error
	if err := h.removeTap(old); err != nil {
		errs = append(errs, err)
	}
	if _, err := h.ip("link", "del", old); err != nil {
		errs = append(errs, fmt.Errorf("delete the old-form tap %s: %w", old, err))
	}
	if _, err := h.ip("link", "show", old); err == nil || !strings.Contains(err.Error(), "does not exist") {
		errs = append(errs, fmt.Errorf("the old-form tap %s of a service is still there", old))
	}
	return errors.Join(errs...)
}
