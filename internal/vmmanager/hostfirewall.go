package vmmanager

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"math/bits"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Host firewall for guest taps (S1a boundary).
//
// Guest-originated forwarding is default-deny, and so is forwarding towards
// a guest except replies. FORWARD gets two jumps, for every guest interface
// (vm-+), into chains this code owns:
//
//	FORWARD           -i vm-+ -j CHOIR-GUEST-FWD                  (position 1)
//	                  -o vm-+ -j CHOIR-GUEST-RET                  (position 1)
//	CHOIR-GUEST-FWD   -d <each guest pool CIDR> -j DROP           (no guest->guest)
//	                  -j CHOIR-GUEST-TAPS
//	                  -j DROP                                     (fail closed)
//	CHOIR-GUEST-TAPS  -s <guest>/32 -i <tap> -j ACCEPT            (one per live tap)
//	CHOIR-GUEST-RET   --ctstate RELATED,ESTABLISHED -j ACCEPT     (replies only, SEC-03)
//	                  -j DROP
//
// Host services: INPUT holds, per tap, an anti-spoof DROP and one ACCEPT per
// service port bound to the guest's source and to the loopback destination
// its own tap DNATs to. What a guest may send at all is narrowed first, in
// mangle PREROUTING (guest_egress.go). Every install step reports its
// failure and a VM whose rules did not all install does not start
// (setupHostNetworking; docs/problems/host-egress-floor-fails-open-2026-10-21.md).
//
// The pool CIDRs come from the allocator's range (vmSubnetSecondOctetBase,
// vmSubnetSecondOctetCount), so the deny always covers every address
// guestAndHostIP can hand out. A guest interface without its per-tap ACCEPT,
// or a packet with a forged source, reaches the tail DROP. The host's FORWARD
// policy is left alone: other services on the host may depend on it, and
// non-guest forwarding is not this code's to decide. The trade-off is that
// any interface whose name starts with "vm-" is treated as a guest; that
// prefix is this package's tap namespace (tapNameForVMID).
//
// Every rule this code writes for a tap carries the comment
// go-choir-vm-<tap>. Ownership for teardown and the start-up orphan sweep is
// decided by that comment or, for older untagged rules, by an interface name
// matching one of the two tap naming schemes this package has used. Nothing
// else on the host is touched.
//
// IPv6: guests get no routable IPv6 (only kernel link-local, never forwarded,
// and Node B runs with net.ipv6.conf.all.forwarding=0), so there is no
// ip6tables counterpart. If guests ever get v6, mirror this in ip6tables.

const (
	guestForwardChain = "CHOIR-GUEST-FWD"
	// guestConnLimit is the open flows one guest may hold: about 3% of the
	// host's nf_conntrack_max (262144) each, ample for research fetches.
	guestConnLimit      = 8192
	guestTapsChain      = "CHOIR-GUEST-TAPS"
	guestReplyChain     = "CHOIR-GUEST-RET"
	guestBaseComment    = "go-choir-guest"
	guestRebuildComment = "go-choir-guest-rebuild"
	tapCommentPrefix    = "go-choir-vm-"
	guestIfaceWildcard  = "vm-+"
)

var (
	// tapNameForVMID: "vm-" + 12 lowercase base32 characters.
	currentTapNamePattern = regexp.MustCompile(`^vm-[a-z2-7]{12}$`)
	// The scheme before 1c9ba54b1: "vm-" + up to 8 bytes of the VM ID + "-tap".
	legacyTapNamePattern = regexp.MustCompile(`^vm-[A-Za-z0-9_.-]{1,8}-tap$`)
	// A service's tap (tapNameForVMID): "vm-0" + 11 base32 characters. The
	// computer pattern's twelve characters never include 0, so the two
	// patterns are disjoint: an interface's NAME says whether it is a service's.
	serviceTapNamePattern = regexp.MustCompile(`^vm-0[a-z2-7]{11}$`)
)

// serviceTapNamePrefix: the interface-name prefix only a service's tap has.
const serviceTapNamePrefix = "vm-0"

func isOwnedTapName(name string) bool {
	return currentTapNamePattern.MatchString(name) || legacyTapNamePattern.MatchString(name) || serviceTapNamePattern.MatchString(name)
}

func tapComment(tap string) string { return tapCommentPrefix + tap }

// guestPoolCIDRs is the allocator's whole guest address range as the fewest
// aligned CIDR blocks.
func guestPoolCIDRs() []string {
	return cidrsForSecondOctetRange(vmSubnetSecondOctetBase, vmSubnetSecondOctetCount)
}

// cidrsForSecondOctetRange covers 10.base.0.0 through 10.(base+count-1).255.255
// exactly with aligned power-of-two blocks.
func cidrsForSecondOctetRange(base, count int) []string {
	var out []string
	start, end := base, base+count
	for start < end && start <= 255 {
		size := 1
		for size < 256 && start%(size*2) == 0 && start+size*2 <= end {
			size *= 2
		}
		prefix := 16 - (bits.Len(uint(size)) - 1)
		out = append(out, fmt.Sprintf("10.%d.0.0/%d", start, prefix))
		start += size
	}
	return out
}

func guestJumpSpec() []string {
	return []string{"-i", guestIfaceWildcard, "-m", "comment", "--comment", guestBaseComment, "-j", guestForwardChain}
}

func guestReplyJumpSpec() []string {
	return []string{"-o", guestIfaceWildcard, "-m", "comment", "--comment", guestBaseComment, "-j", guestReplyChain}
}

// guestReplyChainSpecs: towards a guest, only replies to its own flows (and
// their ICMP errors) are forwarded. Host processes reach a guest through
// the OUTPUT DNAT, which never crosses FORWARD.
func guestReplyChainSpecs() [][]string {
	return [][]string{
		{"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-m", "comment", "--comment", guestBaseComment, "-j", "ACCEPT"},
		{"-m", "comment", "--comment", guestBaseComment, "-j", "DROP"},
	}
}

func guestForwardChainSpecs(pool []string) [][]string {
	specs := make([][]string, 0, len(pool)+2)
	for _, cidr := range pool {
		specs = append(specs, []string{"-d", cidr, "-m", "comment", "--comment", guestBaseComment, "-j", "DROP"})
	}
	specs = append(specs,
		// At most guestConnLimit new flows open per guest source address
		// (guest isolation I5): one guest cannot fill the host's conntrack
		// table, which NAT for every guest and the host shares. Written as
		// iptables -S lists it (with --connlimit-saddr), so ensureBase sees
		// it unchanged.
		[]string{"-m", "conntrack", "--ctstate", "NEW", "-m", "connlimit", "--connlimit-above", strconv.Itoa(guestConnLimit), "--connlimit-mask", "32", "--connlimit-saddr", "-m", "comment", "--comment", guestBaseComment, "-j", "DROP"},
		[]string{"-m", "comment", "--comment", guestBaseComment, "-j", guestTapsChain},
		[]string{"-m", "comment", "--comment", guestBaseComment, "-j", "DROP"},
	)
	return specs
}

func guestRebuildGuardSpec() []string {
	return []string{"-m", "comment", "--comment", guestRebuildComment, "-j", "DROP"}
}

// tapInputDropSpec: only the guest's own address may enter its tap (INPUT).
func tapInputDropSpec(tap, guestIP string) []string {
	return []string{"!", "-s", guestIP + "/32", "-i", tap, "-m", "comment", "--comment", tapComment(tap), "-j", "DROP"}
}

// tapHostServiceInputRuleSpec admits the guest, by its own source address,
// to one host service port on loopback, which only its own tap's DNAT
// reaches (another tap's host address is not loopback). The source match
// makes the ACCEPT safe whatever its position relative to the anti-spoof
// DROP.
func tapHostServiceInputRuleSpec(tap, guestIP, proto, port, comment string) []string {
	return []string{
		"-s", guestIP + "/32",
		"-d", "127.0.0.1/32",
		"-i", tap,
		"-p", proto, "-m", proto, "--dport", port,
		"-m", "comment", "--comment", comment,
		"-j", "ACCEPT",
	}
}

// tapForwardAcceptSpec is the guest's egress ACCEPT inside CHOIR-GUEST-TAPS.
func tapForwardAcceptSpec(tap, guestIP string) []string {
	return []string{"-s", guestIP + "/32", "-i", tap, "-m", "comment", "--comment", tapComment(tap), "-j", "ACCEPT"}
}

// tapMasqueradeSpec is the first rule of tapNATSpecs: guest traffic leaving
// its /30 is masqueraded so replies route back. A reach service has it too
// (W1, service_tap.go); a zero-reach one has no nat rule at all.
func tapMasqueradeSpec(tap, guestIP string) []string {
	subnet := guestIP + "/30"
	if _, n, err := net.ParseCIDR(subnet); err == nil {
		subnet = n.String()
	}
	return []string{"-s", subnet, "!", "-d", subnet, "-m", "comment", "--comment", tapComment(tap), "-j", "MASQUERADE"}
}

type natRuleSpec struct {
	chain string
	spec  []string
}

// tapNATSpecs: dnsPort > 0 also sends the guest's DNS, to its tap host
// address port 53, to the host resolver on 127.0.0.1:dnsPort (SEC-10).
func tapNATSpecs(tap, hostIP, guestIP string, hostPort, guestPort, dnsPort int) []natRuleSpec {
	comment := tapComment(tap)
	specs := []natRuleSpec{
		// Masquerade guest traffic leaving its /30 so replies route back.
		{"POSTROUTING", tapMasqueradeSpec(tap, guestIP)},
		// 127.0.0.1:hostPort -> guest:guestPort, so host processes reach the guest.
		{"OUTPUT", []string{"-d", "127.0.0.1/32", "-p", "tcp", "-m", "tcp", "--dport", fmt.Sprintf("%d", hostPort),
			"-m", "comment", "--comment", comment, "-j", "DNAT", "--to-destination", fmt.Sprintf("%s:%d", guestIP, guestPort)}},
	}
	// hostIP:<port> -> 127.0.0.1:<port>: only the intended host services.
	for _, port := range tapReachableHostServicePorts() {
		specs = append(specs, natRuleSpec{"PREROUTING", []string{"-d", hostIP + "/32", "-p", "tcp", "-m", "tcp", "--dport", port,
			"-m", "comment", "--comment", comment, "-j", "DNAT", "--to-destination", "127.0.0.1:" + port}})
	}
	if dnsPort > 0 {
		for _, proto := range []string{"udp", "tcp"} {
			specs = append(specs, natRuleSpec{"PREROUTING", []string{"-d", hostIP + "/32", "-p", proto, "-m", proto, "--dport", "53",
				"-m", "comment", "--comment", comment, "-j", "DNAT", "--to-destination", fmt.Sprintf("127.0.0.1:%d", dnsPort)}})
		}
	}
	return specs
}

// managedChains are the only chains the teardown and the sweep read or edit.
var managedChains = []struct{ table, chain string }{
	{"filter", "INPUT"},
	{"filter", "FORWARD"},
	{"filter", guestTapsChain},
	{"nat", "PREROUTING"},
	{"nat", "OUTPUT"},
	{"nat", "POSTROUTING"},
}

// listedRule is one "-A chain ..." line of `iptables -S`.
type listedRule struct {
	chain string
	spec  []string
	line  string
}

func parseListedRules(out []byte) []listedRule {
	var rules []listedRule
	for _, line := range strings.Split(string(out), "\n") {
		fields := iptablesRuleFields(line)
		if len(fields) < 2 || fields[0] != "-A" {
			continue
		}
		rules = append(rules, listedRule{chain: fields[1], spec: fields[2:], line: strings.TrimSpace(line)})
	}
	return rules
}

// ruleOptions reads the options this package writes. -m <module> tokens are
// skipped; any other token is kept so unknown rules never compare equal to
// ours.
func ruleOptions(spec []string) (opts map[string]string, extra []string) {
	opts = map[string]string{}
	neg := false
	for i := 0; i < len(spec); i++ {
		tok := spec[i]
		if tok == "!" {
			neg = true
			continue
		}
		switch tok {
		case "-s", "-d", "-i", "-o", "-p", "--dport", "--dports", "--sport", "--sports", "--comment", "-j", "--to-destination", "--ctstate":
			if i+1 >= len(spec) {
				extra = append(extra, tok)
				continue
			}
			val := spec[i+1]
			if tok == "-s" || tok == "-d" {
				val = canonicalCIDR(val)
			}
			if tok == "--ctstate" {
				states := strings.Split(val, ",")
				sort.Strings(states)
				val = strings.Join(states, ",")
			}
			key := tok
			if neg {
				key = "!" + tok
			}
			opts[key] = val
			i++
		case "-m":
			i++
		default:
			if neg {
				tok = "!" + tok
			}
			extra = append(extra, tok)
		}
		neg = false
	}
	return opts, extra
}

func canonicalCIDR(v string) string {
	if !strings.Contains(v, "/") {
		v += "/32"
	}
	if _, n, err := net.ParseCIDR(v); err == nil {
		return n.String()
	}
	return v
}

// ruleKey compares rules by meaning, not by token order: `iptables -S`
// reorders options, adds /32 and the implicit -m tcp.
func ruleKey(spec []string) string {
	opts, extra := ruleOptions(spec)
	parts := make([]string, 0, len(opts)+len(extra))
	for k, v := range opts {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, " ") + " | " + strings.Join(extra, " ")
}

// ruleOwnerTap names the tap a rule belongs to, or "" when the rule is not
// this package's. A comment decides when present (go-choir-vm-<tap> only); an
// untagged rule is ours when its -i or -o is an owned tap name.
func ruleOwnerTap(spec []string) string {
	opts, _ := ruleOptions(spec)
	if comment, ok := opts["--comment"]; ok {
		if tap := strings.TrimPrefix(comment, tapCommentPrefix); tap != comment && isOwnedTapName(tap) {
			return tap
		}
		return ""
	}
	for _, flag := range []string{"-i", "-o"} {
		if name := opts[flag]; isOwnedTapName(name) {
			return name
		}
	}
	return ""
}

// hostNet runs the host networking commands for guest taps. Tests replace
// the command runners.
type hostNet struct {
	mu        sync.Mutex
	iptables  func(args ...string) ([]byte, error)
	ip        func(args ...string) ([]byte, error)
	writeProc func(path, value string) error
	pool      []string
	// guestDNSPort is the host resolver's loopback port guests reach at
	// their tap host address port 53 (SEC-10); 0 means none.
	guestDNSPort int
	// egress is the guest egress policy (guest_egress.go). Nil in tests that
	// fake the command runners, so they never touch the host's netfilter.
	egress *guestEgressInstaller
	// claims says, at vmctl start, which state directory claims each live tap
	// (Manager.Start sets it; nil in tests that call reconcileAtStart bare,
	// which then seeds every tap as before). See reconcileAtStart.
	claims *tapClaims
}

// tapClaims: the services the manager's state directories prove, by tap name.
// There is no claim for a computer: a live tap that is not a service's keeps
// the start-up seeding it always had (service_tap.go, the rule).
type tapClaims struct {
	stateDir   string                  // the state directory the claims were read from (for error text)
	unreadable bool                    // the state directory exists and could not be read: a service may exist
	service    map[string]serviceClaim // a service's tap: its record's port (0: closed) and reach
}

func newSystemHostNet() *hostNet {
	return &hostNet{
		iptables: func(args ...string) ([]byte, error) {
			return runHostCommand(findBinary("iptables", "/run/current-system/sw/bin/iptables"), args...)
		},
		ip: func(args ...string) ([]byte, error) {
			return runHostCommand(findBinary("ip", "/run/current-system/sw/bin/ip"), args...)
		},
		writeProc: func(path, value string) error { return os.WriteFile(path, []byte(value), 0o644) },
		pool:      guestPoolCIDRs(),
		egress: &guestEgressInstaller{
			run:  runCombinedOutput,
			ipt:  findBinary("iptables", "/run/current-system/sw/bin/iptables"),
			ip6t: findBinary("ip6tables", "/run/current-system/sw/bin/ip6tables"),
		},
	}
}

func runHostCommand(bin string, args ...string) ([]byte, error) {
	cmd := exec.Command(bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w (%s)", filepath.Base(bin), strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (m *Manager) net() *hostNet {
	m.hostNetOnce.Do(func() {
		if m.hostNet == nil {
			m.hostNet = newSystemHostNet()
			m.hostNet.guestDNSPort = m.cfg.GuestDNSPort
		}
	})
	return m.hostNet
}

func tableArgs(table string, args ...string) []string {
	if table == "" || table == "filter" {
		return args
	}
	return append([]string{"-t", table}, args...)
}

func (h *hostNet) ipt(table string, args ...string) ([]byte, error) {
	return h.iptables(tableArgs(table, args...)...)
}

func (h *hostNet) listChainLocked(table, chain string) ([]listedRule, error) {
	out, err := h.ipt(table, "-S", chain)
	if err != nil {
		return nil, err
	}
	return parseListedRules(out), nil
}

func (h *hostNet) ensureChainLocked(chain string) error {
	if _, err := h.ipt("filter", "-S", chain); err == nil {
		return nil
	}
	if _, err := h.ipt("filter", "-N", chain); err != nil {
		// Lost a race or the listing failed for another reason; trust -S.
		if _, listErr := h.ipt("filter", "-S", chain); listErr != nil {
			return fmt.Errorf("create chain %s: %w", chain, err)
		}
	}
	return nil
}

func (h *hostNet) deleteListedLocked(table string, r listedRule) error {
	args := append([]string{"-D", r.chain}, r.spec...)
	_, err := h.ipt(table, args...)
	return err
}

// ensureBase installs CHOIR-GUEST-FWD with the pool deny and tail DROP, and
// the FORWARD jump into it. A chain whose content differs (an older pool, a
// partial rebuild) is rebuilt behind a DROP guard, so guest forwarding is
// never open while it changes.
func (h *hostNet) ensureBase() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ensureBaseLocked()
}

func (h *hostNet) ensureBaseLocked() error {
	if err := h.ensureChainLocked(guestTapsChain); err != nil {
		return err
	}
	for _, base := range []struct {
		chain string
		want  [][]string
		jump  []string
	}{
		{guestForwardChain, guestForwardChainSpecs(h.pool), guestJumpSpec()},
		{guestReplyChain, guestReplyChainSpecs(), guestReplyJumpSpec()},
	} {
		if err := h.ensureChainLocked(base.chain); err != nil {
			return err
		}
		current, err := h.listChainLocked("filter", base.chain)
		if err != nil {
			return err
		}
		if !sameRules(current, base.want) {
			if err := h.rebuildBaseChainLocked(base.chain, current, base.want); err != nil {
				return err
			}
		}
		if _, err := h.ipt("filter", append([]string{"-C", "FORWARD"}, base.jump...)...); err != nil {
			if _, err := h.ipt("filter", append([]string{"-I", "FORWARD", "1"}, base.jump...)...); err != nil {
				return fmt.Errorf("install FORWARD jump to %s: %w", base.chain, err)
			}
		}
	}
	return nil
}

func sameRules(current []listedRule, want [][]string) bool {
	if len(current) != len(want) {
		return false
	}
	for i := range want {
		if ruleKey(current[i].spec) != ruleKey(want[i]) {
			return false
		}
	}
	return true
}

func (h *hostNet) rebuildBaseChainLocked(chain string, current []listedRule, want [][]string) error {
	guard := guestRebuildGuardSpec()
	guarded := len(current) > 0
	if guarded {
		if _, err := h.ipt("filter", append([]string{"-I", chain, "1"}, guard...)...); err != nil {
			return fmt.Errorf("guard %s rebuild: %w", chain, err)
		}
		// Only this code writes the chain, under h.mu: rule 2 onward is the
		// old content.
		for range current {
			if _, err := h.ipt("filter", "-D", chain, "2"); err != nil {
				return fmt.Errorf("clear %s (guard stays, forwarding fails closed): %w", chain, err)
			}
		}
	}
	for _, spec := range want {
		if _, err := h.ipt("filter", append([]string{"-A", chain}, spec...)...); err != nil {
			return fmt.Errorf("fill %s (guard stays, forwarding fails closed): %w", chain, err)
		}
	}
	if guarded {
		if _, err := h.ipt("filter", append([]string{"-D", chain}, guard...)...); err != nil {
			return fmt.Errorf("remove %s rebuild guard: %w", chain, err)
		}
	}
	log.Printf("vmmanager: installed guest chain %s (pool %s)", chain, strings.Join(h.pool, ","))
	return nil
}

// desiredRule is a rule a tap must have in a chain; insertAt 0 appends.
type desiredRule struct {
	spec     []string
	insertAt int
}

// reconcileTapChainLocked makes the tap's rules in one chain exactly the
// desired set: missing rules are added first, then the tap's other rules
// (legacy shapes, duplicates, a stale guest address) are deleted.
func (h *hostNet) reconcileTapChainLocked(table, chain, tap string, desired []desiredRule) error {
	rules, err := h.listChainLocked(table, chain)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, r := range rules {
		if ruleOwnerTap(r.spec) == tap {
			present[ruleKey(r.spec)] = true
		}
	}
	wanted := map[string]bool{}
	var firstErr error
	for _, d := range desired {
		key := ruleKey(d.spec)
		wanted[key] = true
		if present[key] {
			continue
		}
		args := append([]string{"-A", chain}, d.spec...)
		if d.insertAt > 0 {
			args = append([]string{"-I", chain, fmt.Sprintf("%d", d.insertAt)}, d.spec...)
		}
		if _, err := h.ipt(table, args...); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("add %s/%s rule for %s: %w", table, chain, tap, err)
		}
	}
	if firstErr != nil {
		// Never delete the old rules when the new ones did not all land.
		return firstErr
	}
	kept := map[string]bool{}
	for _, r := range rules {
		if ruleOwnerTap(r.spec) != tap {
			continue
		}
		key := ruleKey(r.spec)
		if wanted[key] && !kept[key] {
			kept[key] = true
			continue
		}
		if err := h.deleteListedLocked(table, r); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("remove stale %s/%s rule %q: %w", table, chain, r.line, err)
		}
	}
	return firstErr
}

// ensureTap installs a live tap's filter rules: its CHOIR-GUEST-TAPS egress
// ACCEPT (before the base, so egress never drops), the base (whose reply
// chain carries every guest's return traffic), and its INPUT anti-spoof
// DROP and source- and loopback-bound service ACCEPTs. Older rule shapes
// for the tap (its per-tap FORWARD return ACCEPT) are removed only after
// the new ones are in. Idempotent.
func (h *hostNet) ensureTap(tap, guestIP string) error {
	if !isOwnedTapName(tap) {
		return fmt.Errorf("refuse firewall rules for %q: not a guest tap name", tap)
	}
	if ip := net.ParseIP(guestIP); ip == nil || ip.To4() == nil {
		return fmt.Errorf("refuse firewall rules for %s: bad guest IP %q", tap, guestIP)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.ensureChainLocked(guestTapsChain); err != nil {
		return err
	}
	if err := h.reconcileTapChainLocked("filter", guestTapsChain, tap, []desiredRule{{spec: tapForwardAcceptSpec(tap, guestIP)}}); err != nil {
		return err
	}
	if err := h.ensureBaseLocked(); err != nil {
		return err
	}
	input := []desiredRule{{spec: tapInputDropSpec(tap, guestIP), insertAt: 1}}
	for _, port := range tapReachableHostServicePorts() {
		input = append(input, desiredRule{spec: tapHostServiceInputRuleSpec(tap, guestIP, "tcp", port, tapComment(tap)), insertAt: 1})
	}
	if h.guestDNSPort > 0 {
		for _, proto := range []string{"udp", "tcp"} {
			input = append(input, desiredRule{spec: tapHostServiceInputRuleSpec(tap, guestIP, proto, fmt.Sprintf("%d", h.guestDNSPort), tapComment(tap)), insertAt: 1})
		}
	}
	if err := h.reconcileTapChainLocked("filter", "INPUT", tap, input); err != nil {
		return err
	}
	// No per-tap FORWARD rule any more: CHOIR-GUEST-RET admits replies for
	// every tap. This removes the older `-o <tap> -j ACCEPT`.
	return h.reconcileTapChainLocked("filter", "FORWARD", tap, nil)
}

// ensureNAT installs a tap's nat rules, each only if missing.
func (h *hostNet) ensureNAT(tap, hostIP, guestIP string, hostPort, guestPort int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var firstErr error
	for _, r := range tapNATSpecs(tap, hostIP, guestIP, hostPort, guestPort, h.guestDNSPort) {
		if _, err := h.ipt("nat", append([]string{"-C", r.chain}, r.spec...)...); err == nil {
			continue
		}
		if _, err := h.ipt("nat", append([]string{"-A", r.chain}, r.spec...)...); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("add nat/%s rule for %s: %w", r.chain, tap, err)
		}
	}
	return firstErr
}

// removeTap deletes every rule owned by the tap in the managed chains. The
// mangle FORWARD drops of a service are removed from the kernel's listing; a
// failure there is retried once and then RETURNED (the drops stay, fail
// closed, and a VM that later hashes to the same tap would inherit them).
func (h *hostNet) removeTap(tap string) error {
	if !isOwnedTapName(tap) {
		log.Printf("vmmanager: not removing firewall rules for %q: not a guest tap name", tap)
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.deleteOwnedLocked(func(owner string) bool { return owner == tap })
	if h.egress == nil {
		return nil
	}
	err := h.egress.removeServiceForward(tap)
	if err != nil {
		err = h.egress.removeServiceForward(tap)
	}
	if err != nil {
		return fmt.Errorf("remove the mangle forward drops of %s: %w", tap, err)
	}
	return nil
}

func (h *hostNet) deleteOwnedLocked(match func(owner string) bool) int {
	deleted := 0
	for _, mc := range managedChains {
		rules, err := h.listChainLocked(mc.table, mc.chain)
		if err != nil {
			if mc.chain != guestTapsChain {
				log.Printf("vmmanager: warning: could not list %s/%s: %v", mc.table, mc.chain, err)
			}
			continue
		}
		for _, r := range rules {
			owner := ruleOwnerTap(r.spec)
			if owner == "" || !match(owner) {
				continue
			}
			if err := h.deleteListedLocked(mc.table, r); err != nil {
				log.Printf("vmmanager: warning: could not delete %s rule %q: %v", mc.table, r.line, err)
				continue
			}
			deleted++
		}
	}
	return deleted
}

// sweepOrphans deletes rules owned by taps that no longer exist. An empty
// link set is refused: it means the listing failed, not that no tap exists.
func (h *hostNet) sweepOrphans(live map[string]bool) int {
	if len(live) == 0 {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.deleteOwnedLocked(func(owner string) bool { return !live[owner] })
}

// reconcileAtStart runs once when vmctl starts, before any VM is reattached:
// sweep rules of vanished taps, seed the egress ACCEPT of every live tap from
// its address, then install the base. Seeding first keeps guests that
// outlived the previous vmctl online across the switch to default-deny.
func (h *hostNet) reconcileAtStart() error {
	// The services are the live interfaces whose NAME says so (vm-0...): no
	// directory, record or process is needed or consulted to know that. Every
	// other interface is treated exactly as before services existed.
	var liveLinks map[string]bool // nil: the links could not be listed (or none exist)
	var linksErr, sweepErr error
	if links, err := h.ip("-o", "link", "show"); err != nil {
		log.Printf("vmmanager: firewall sweep skipped: cannot list links: %v", err)
		linksErr = err
	} else if live := parseLinkNames(links); len(live) > 0 {
		liveLinks = live
		if n := h.sweepOrphans(live); n > 0 {
			log.Printf("vmmanager: removed %d firewall rule(s) of vanished guest taps", n)
		}
		sweepErr = h.sweepServiceForward(live)
	}
	serviceTaps := map[string]bool{}
	for name := range liveLinks {
		if serviceTapNamePattern.MatchString(name) {
			serviceTaps[name] = true
		}
	}
	if linksErr != nil && h.claims != nil {
		// The links cannot be listed: the services the launch records name are
		// the ones that can still be closed.
		for tap := range h.claims.service {
			serviceTaps[tap] = true
		}
	}
	// A service launched by code that predates the name rule has a tap named
	// like a computer's, which start would seed with a computer's egress. For
	// every service record, an interface of that old name is deleted; if it
	// cannot be, it is closed totally, left unseeded, and Start fails.
	stuckLegacy := map[string]bool{}
	var legacyErrs []error
	if h.claims != nil {
		for _, cl := range h.claims.service {
			old := computerFormTapName(cl.name)
			if err := h.removeLegacyTapIfPresent(old); err != nil {
				stuckLegacy[old] = true
				legacyErrs = append(legacyErrs, err)
			}
		}
	}
	// serviceTaps also gains the service taps the address listing shows: a
	// service tap seen by EITHER listing is a service tap.
	service, errs := h.reconcileComputersAtStart(serviceTaps, stuckLegacy)
	errs = append(errs, legacyErrs...)
	for old := range stuckLegacy {
		if err := h.totalCloseServiceTap(old); err != nil {
			errs = append(errs, fmt.Errorf("total close of the old-form service tap %s: %w", old, err))
		}
	}
	if sweepErr != nil {
		log.Printf("vmmanager: warning: %v", sweepErr)
		if len(serviceTaps) > 0 {
			errs = append(errs, h.claimedErr(len(serviceTaps), "mangle forward sweep", sweepErr))
		}
	}
	if linksErr != nil && (len(serviceTaps) > 0 || (h.claims != nil && h.claims.unreadable)) {
		// Start fails only when a service tap may exist and cannot be proven
		// closed: a service state directory exists (its tap is assumed), the
		// state directory could not be read (so none can be ruled out), or the
		// address listing shows a service-named tap. With neither, a failed link
		// listing is main's warning (logged above) and computers start as on main.
		errs = append(errs, h.claimedErr(len(serviceTaps), "cannot list the host's links", linksErr))
	}
	// A service tap whose policy cannot be installed is an error, never a
	// warning, and is closed totally before the error returns: the close goes
	// through no gate that may have failed. (A computer's failures stay
	// warnings as they always were: a computer that is on stays on.)
	for _, p := range service {
		var err error
		if p.rec == nil {
			// No readable valid record says what it may carry: nothing.
			log.Printf("vmmanager: live service tap %s has no valid launch record: closed totally", p.tap)
			err = h.totalCloseServiceTap(p.tap)
		} else {
			// The same function, so the same refusals, as launch and reattach.
			err = h.applyServiceTapPolicy(p.tap, p.guestIP, *p.rec)
		}
		if err != nil {
			errs = append(errs, h.claimedErr(len(serviceTaps), "service tap "+p.tap, err))
			if cerr := h.totalCloseServiceTap(p.tap); cerr != nil {
				errs = append(errs, h.claimedErr(len(serviceTaps), "close of service tap "+p.tap, cerr))
			}
		}
	}
	return errors.Join(errs...)
}

// reconcileComputersAtStart is the locked part of the start-up reconcile:
// seeding of every live tap that is not a service's, the base and the egress
// policy. Every failure on the path that would have filtered a service tap is
// returned when one is live; only a computer's own seeding failure, and a
// floor failure with no service live, stay warnings.
func (h *hostNet) reconcileComputersAtStart(serviceTaps, stuckLegacy map[string]bool) ([]pendingServiceTap, []error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var service []pendingServiceTap
	var errs []error
	addrs, err := h.ip("-o", "-4", "addr", "show")
	if err != nil {
		log.Printf("vmmanager: warning: cannot list tap addresses to seed guest egress: %v", err)
		if len(serviceTaps) > 0 {
			errs = append(errs, h.claimedErr(len(serviceTaps), "cannot list tap addresses", err))
			return nil, append(errs, h.closeServiceTapsLocked(serviceTaps)...)
		}
	} else if err := h.ensureChainLocked(guestTapsChain); err != nil {
		log.Printf("vmmanager: warning: %v", err)
		if len(serviceTaps) > 0 {
			errs = append(errs, h.claimedErr(len(serviceTaps), "guest taps chain", err))
			return nil, append(errs, h.closeServiceTapsLocked(serviceTaps)...)
		}
	} else {
		addressed := parseTapGuestIPs(addrs, h.pool)
		for tap := range addressed {
			if serviceTapNamePattern.MatchString(tap) {
				serviceTaps[tap] = true // seen by the address listing
			}
		}
		// A live service tap that has no address in the guest pool cannot be
		// given a policy: an error, never a silent skip, and closed totally.
		for tap := range serviceTaps {
			if addressed[tap] == "" {
				errs = append(errs, h.claimedErr(len(serviceTaps), "service tap "+tap+" is live but has no address in the guest pool: it cannot be filtered", nil))
				if err := h.ensureServiceTapLocked(tap, "", 0, sc.ServiceReach{}, nil); err != nil {
					errs = append(errs, fmt.Errorf("total close of %s: %w", tap, err))
				}
			}
		}
		for tap, guestIP := range addressed {
			if serviceTapNamePattern.MatchString(tap) {
				// Its policy comes from its launch record, after the base
				// below, so its drops stand above the base's jumps. A service
				// tap is never seeded with a computer's egress.
				var rec *ServiceLaunchRecord
				if h.claims != nil {
					if cl, ok := h.claims.service[tap]; ok {
						rec = cl.rec
					}
				}
				service = append(service, pendingServiceTap{tap, guestIP, rec})
				continue
			}
			if stuckLegacy[tap] {
				continue // a service's old-form tap that could not be deleted: never a computer's seed
			}
			if err := h.reconcileTapChainLocked("filter", guestTapsChain, tap, []desiredRule{{spec: tapForwardAcceptSpec(tap, guestIP)}}); err != nil {
				log.Printf("vmmanager: warning: seed egress for live tap %s: %v", tap, err)
			}
		}
	}
	if err := h.ensureBaseLocked(); err != nil {
		log.Printf("vmmanager: WARNING: guest forward default-deny not installed (no VM starts until it is): %v", err)
		if len(serviceTaps) > 0 {
			errs = append(errs, h.claimedErr(len(serviceTaps), "guest forward default-deny", err))
		}
	}
	if err := h.ensureGuestEgress(); err != nil {
		log.Printf("vmmanager: WARNING: guest egress policy not installed (no VM starts until it is): %v", err)
		if len(serviceTaps) > 0 {
			errs = append(errs, h.claimedErr(len(serviceTaps), "guest egress policy", err))
		}
	}
	return service, errs
}

// closeServiceTapsLocked totally closes every given service tap, and still
// tries the IPv6 floor (the total close is IPv4 only; the floor is one rule
// for every tap): the path that would have given them their policy failed, and
// a total close needs no address and no gate. Called with h.mu held.
func (h *hostNet) closeServiceTapsLocked(serviceTaps map[string]bool) []error {
	var errs []error
	for tap := range serviceTaps {
		if err := h.ensureServiceTapLocked(tap, "", 0, sc.ServiceReach{}, nil); err != nil {
			errs = append(errs, fmt.Errorf("total close of service tap %s: %w", tap, err))
		}
	}
	if err := h.ensureGuestEgress(); err != nil {
		errs = append(errs, fmt.Errorf("guest egress policy (IPv6 floor): %w", err))
	}
	return errs
}

// claimedErr is an error raised because service taps are known (a service
// state directory, or seen by a listing): it says how many.
func (h *hostNet) claimedErr(n int, what string, err error) error {
	if n == 0 {
		// Only the unreadable state directory gets here: no count is known.
		what += " (the state directory could not be read: a service tap may exist)"
		if err == nil {
			return errors.New(what)
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	if err == nil {
		return fmt.Errorf("%s (%d service tap(s) known)", what, n)
	}
	return fmt.Errorf("%s (%d service tap(s) known): %w", what, n, err)
}

// pendingServiceTap is a live service tap start-up gives its policy once the
// base is in place: from its valid launch record, or, with none, the total
// close.
type pendingServiceTap struct {
	tap, guestIP string
	rec          *ServiceLaunchRecord
}

// deleteMatching deletes rules of one chain whose listed text contains match.
func (h *hostNet) deleteMatching(table, chain, match string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if strings.TrimSpace(match) == "" {
		return
	}
	out, err := h.ipt(table, "-S", chain)
	if err != nil {
		log.Printf("vmmanager: warning: could not list iptables rules for %s/%s: %v", table, chain, err)
		return
	}
	for _, line := range strings.Split(string(out), "\n") {
		deleteArgs, ok := iptablesDeleteArgsForListedRule(table, chain, line, match)
		if !ok {
			continue
		}
		if _, err := h.iptables(deleteArgs...); err != nil {
			log.Printf("vmmanager: warning: could not delete iptables rule %q: %v", line, err)
		}
	}
}

// parseLinkNames reads `ip -o link show`.
func parseLinkNames(out []byte) map[string]bool {
	names := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimSuffix(fields[1], ":")
		if i := strings.Index(name, "@"); i >= 0 {
			name = name[:i]
		}
		if name != "" {
			names[name] = true
		}
	}
	return names
}

// parseTapGuestIPs reads `ip -o -4 addr show` and returns the guest address
// of every owned tap laid out as guestAndHostIP does: host .1 and guest .2 of
// a /30 inside the guest pool.
func parseTapGuestIPs(out []byte, pool []string) map[string]string {
	var nets []*net.IPNet
	for _, c := range pool {
		if _, n, err := net.ParseCIDR(c); err == nil {
			nets = append(nets, n)
		}
	}
	guests := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[2] != "inet" || !isOwnedTapName(fields[1]) {
			continue
		}
		ip, subnet, err := net.ParseCIDR(fields[3])
		if err != nil {
			continue
		}
		ones, _ := subnet.Mask.Size()
		host, network := ip.To4(), subnet.IP.To4()
		if ones != 30 || host == nil || network == nil || host[3] != network[3]+1 {
			continue
		}
		inPool := false
		for _, n := range nets {
			inPool = inPool || n.Contains(host)
		}
		if !inPool {
			continue
		}
		guest := net.IPv4(network[0], network[1], network[2], network[3]+2)
		guests[fields[1]] = guest.String()
	}
	return guests
}
