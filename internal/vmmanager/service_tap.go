package vmmanager

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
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
//	  3  -i <tap>  tcp ! --sport <guest port>             DROP  only the health flow
//	  4  -i <tap>  ! tcp                                  DROP  no UDP, no ICMP
//	  (what survives is an established reply, and goes on to the host's own
//	   INPUT rules, which accept established replies as they do for any peer)
//	FORWARD
//	  1  -i <tap>                                         DROP  nowhere, tap to tap included
//	  2  -o <tap>                                         DROP  nothing is forwarded to it
//
// There is no ACCEPT in this policy, no nat rule, no DNS, no egress entry in
// CHOIR-GUEST-TAPS. A tap whose launch record is missing or invalid gets the
// closed variant: rule 1, every INPUT packet dropped, and the FORWARD drops.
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
	c := tapComment(tap)
	if guestPort <= 0 { // the closed variant
		return [][]string{
			tapInputDropSpec(tap, guestIP),
			{"-i", tap, "-m", "comment", "--comment", c, "-j", "DROP"},
		}
	}
	return [][]string{
		tapInputDropSpec(tap, guestIP),
		{"-i", tap, "-m", "conntrack", "!", "--ctstate", "ESTABLISHED", "-m", "comment", "--comment", c, "-j", "DROP"},
		{"-i", tap, "-p", "tcp", "-m", "tcp", "!", "--sport", fmt.Sprintf("%d", guestPort), "-m", "comment", "--comment", c, "-j", "DROP"},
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

// ensureServiceTap installs a service tap's policy from its record's guest
// port (0: closed). Idempotent; it converges a tap that held anything else
// (a computer's egress ACCEPT, a DNAT) to exactly this.
func (h *hostNet) ensureServiceTap(tap, guestIP string, guestPort int) error {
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
		if err := h.ensureServiceTapLocked(tap, "", 0); err != nil {
			return errors.Join(gate, fmt.Errorf("and the total close of %s failed: %w", tap, err))
		}
		return gate
	}
	return h.ensureServiceTapLocked(tap, guestIP, guestPort)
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
	return h.ensureServiceTapLocked(tap, "", 0)
}

func (h *hostNet) ensureServiceTapLocked(tap, guestIP string, guestPort int) error {
	// guestIP "" is the total close: no address to bind to, so every packet
	// in from the tap and every one forwarded either way is dropped.
	total := guestIP == ""
	if !total {
		if ip := net.ParseIP(guestIP); ip == nil || ip.To4() == nil {
			return fmt.Errorf("refuse firewall rules for %s: bad guest IP %q", tap, guestIP)
		}
	}
	var input [][]string
	if total {
		input = [][]string{{"-i", tap, "-m", "comment", "--comment", tapComment(tap), "-j", "DROP"}}
	} else {
		input = serviceTapInputSpecs(tap, guestIP, guestPort)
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
	if err := h.reconcileTapChainLocked("filter", "INPUT", tap, reversed(input)); err != nil {
		return err
	}
	if err := h.antiSpoofFirstLocked(tap, input[0]); err != nil {
		return err
	}
	if err := h.reconcileTapChainLocked("filter", "FORWARD", tap, reversed(serviceTapForwardSpecs(tap))); err != nil {
		return err
	}
	// Forwarding to and from the tap is also dropped in the MANGLE table's
	// FORWARD chain, which runs before the filter table: no order of the filter
	// FORWARD rules (the base jumps re-inserted above the drops, a flush, a
	// computer's broad ACCEPT) can let a packet through. By construction, not by
	// position.
	if h.egress == nil {
		return fmt.Errorf("guest egress installer missing: the forward drops of %s cannot be installed", tap)
	}
	if err := h.egress.ensureServiceForward(tap); err != nil {
		return err
	}
	// Only after the drops stand: nothing of a computer's remains for this tap.
	if err := h.reconcileTapChainLocked("filter", guestTapsChain, tap, nil); err != nil {
		return err
	}
	for _, chain := range []string{"PREROUTING", "OUTPUT", "POSTROUTING"} {
		if err := h.reconcileTapChainLocked("nat", chain, tap, nil); err != nil {
			return err
		}
	}
	return nil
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
// start all reach. Reach is zero in slice 1; a record carrying any is refused,
// never partly honored.
func (h *hostNet) applyServiceTapPolicy(tap, guestIP string, rec ServiceLaunchRecord) error {
	if !rec.Reach.IsZero() {
		return sc.Refuse(sc.CodeReachNotSupported, "service %s records a reach: not supported in slice 1", rec.Name)
	}
	return h.ensureServiceTap(tap, guestIP, rec.GuestPort)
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

// removeServiceForward deletes every mangle FORWARD rule the tap owns, decided
// from the kernel's listing (a service started before a vmctl restart is taken
// out as well as one this process installed). A listing or deletion failure is
// returned, never read as "nothing there".
func (g *guestEgressInstaller) removeServiceForward(tap string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.deleteMangleForwardLocked(func(owner string) bool { return owner == tap })
}

func (g *guestEgressInstaller) deleteMangleForwardLocked(match func(owner string) bool) error {
	// SERVICE-ONLY: only a service tap's name is ever matched, so a computer's
	// mangle rule survives its own teardown and every sweep.
	out, err := g.run(g.ipt, "-t", "mangle", "-S", "FORWARD")
	if err != nil {
		return fmt.Errorf("list the mangle forward chain: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	var firstErr error
	for _, r := range parseListedRules(out) {
		if owner := ruleOwnerTap(r.spec); owner != "" && serviceTapNamePattern.MatchString(owner) && match(owner) {
			if dout, err := g.run(g.ipt, append([]string{"-t", "mangle", "-D", "FORWARD"}, r.spec...)...); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("delete a mangle forward rule of %s: %v (%s)", owner, err, strings.TrimSpace(string(dout)))
			}
		}
	}
	return firstErr
}

// sweepServiceForward removes the mangle FORWARD drops of taps that no longer
// exist (a crash left them), as sweepOrphans does for the filter and nat rules.
// A listing or deletion failure is returned.
func (h *hostNet) sweepServiceForward(live map[string]bool) error {
	if h.egress == nil || len(live) == 0 {
		return nil
	}
	g := h.egress
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.deleteMangleForwardLocked(func(owner string) bool { return !live[owner] })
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
