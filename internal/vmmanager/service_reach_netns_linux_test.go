//go:build linux

package vmmanager

import (
	"os"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// TestServiceReachInNetns applies the worker's reach with the REAL iptables,
// only inside the throwaway namespace scripts/proofs/service-reach-netns.sh
// made (W1-2, W1-3, W1-7). Skipped everywhere else; it refuses the host's own
// namespace.
func TestServiceReachInNetns(t *testing.T) {
	if os.Getenv("SERVICE_REACH_NETNS") != "1" {
		t.Skip("set by scripts/proofs/service-reach-netns.sh, inside its own namespace")
	}
	self, err1 := os.Readlink("/proc/self/ns/net")
	init1, err2 := os.Readlink("/proc/1/ns/net")
	if err1 != nil || err2 != nil || self == init1 {
		t.Fatalf("refusing to touch the host's own network namespace (self %q, init %q)", self, init1)
	}
	tap, guestIP := os.Getenv("SERVICE_TAP"), os.Getenv("SERVICE_GUEST_IP")
	if want := tapNameForVMID("service-probe"); tap != want {
		t.Fatalf("the script's tap %q is not tapNameForVMID(service-probe) = %q", tap, want)
	}
	reach := sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}}
	h := newSystemHostNet()
	for i := 0; i < 2; i++ { // the second is the idempotence the script compares
		if err := h.ensureServiceTapReach(tap, guestIP, 8085, reach); err != nil {
			t.Fatalf("ensureServiceTapReach (%d): %v", i+1, err)
		}
	}
	// W1-7: every rule the policy compiled compares equal to the kernel's own listing of it.
	pol := serviceTapPolicy(tap, guestIP, 8085, reach)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range []struct {
		table, chain string
		specs        [][]string
	}{
		{"filter", "INPUT", pol.input}, {"filter", guestTapsChain, pol.guestTaps},
		{"nat", "POSTROUTING", pol.masq}, {"mangle", "FORWARD", pol.mangleFwd}, {"mangle", pol.chain, pol.chainRules},
	} {
		listed, err := h.listChainLocked(c.table, c.chain)
		if err != nil {
			t.Fatal(err)
		}
		have := map[string]bool{}
		for _, r := range listed {
			if ruleOwnerTap(r.spec) == tap {
				have[ruleKey(r.spec)] = true
			}
		}
		for _, spec := range c.specs {
			if !have[ruleKey(spec)] {
				t.Errorf("%s/%s: %q does not compare equal to any listed rule of the tap (a rule like it would be re-added at every ensure)", c.table, c.chain, strings.Join(spec, " "))
			}
		}
	}
}
