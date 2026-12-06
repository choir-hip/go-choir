//go:build linux

package vmmanager

import (
	"os"
	"testing"
)

// TestServiceTapPolicyInNetns applies the service tap policy with the REAL
// iptables, and only inside a throwaway network namespace the proof script
// created (scripts/proofs/service-tap-netns.sh). It is skipped everywhere
// else, and it refuses to run in the host's own network namespace: the
// production rules are never touched.
func TestServiceTapPolicyInNetns(t *testing.T) {
	if os.Getenv("SERVICE_TAP_NETNS") != "1" {
		t.Skip("set by scripts/proofs/service-tap-netns.sh, inside its own namespace")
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
	h := newSystemHostNet()
	// No manual ensureGuestEgress: the service path installs the global
	// egress policy and the IPv6 drop itself, and the script checks for them.
	if err := h.ensureServiceTap(tap, guestIP, 8085); err != nil {
		t.Fatalf("ensureServiceTap: %v", err)
	}
	// Idempotent against the real iptables' own spelling of the rules.
	if err := h.ensureServiceTap(tap, guestIP, 8085); err != nil {
		t.Fatalf("second ensureServiceTap: %v", err)
	}
}

// TestServiceTapReorderInNetns is the reorder the review asked for, with the
// real iptables and inside the same throwaway namespace: a COMPUTER's tap is
// brought up (its broad egress ACCEPT), the base jumps are deleted and
// re-inserted the way ensureBase does (above the service's filter drops), and
// the service policy is NOT re-applied. The script then reruns every probe.
func TestServiceTapReorderInNetns(t *testing.T) {
	if os.Getenv("SERVICE_TAP_NETNS") != "1" || os.Getenv("SERVICE_TAP_REORDER") != "1" {
		t.Skip("set by scripts/proofs/service-tap-netns.sh, inside its own namespace")
	}
	self, err1 := os.Readlink("/proc/self/ns/net")
	init1, err2 := os.Readlink("/proc/1/ns/net")
	if err1 != nil || err2 != nil || self == init1 {
		t.Fatalf("refusing to touch the host's own network namespace (self %q, init %q)", self, init1)
	}
	peer, peerIP := os.Getenv("SERVICE_PEER_TAP"), os.Getenv("SERVICE_PEER_IP")
	h := newSystemHostNet()
	if err := h.ensureTap(peer, peerIP); err != nil { // a computer boots: its broad egress ACCEPT
		t.Fatalf("ensureTap(%s): %v", peer, err)
	}
	h.mu.Lock()
	for _, spec := range [][]string{guestJumpSpec(), guestReplyJumpSpec()} {
		for i := 0; i < 4; i++ {
			if _, err := h.ipt("filter", append([]string{"-D", "FORWARD"}, spec...)...); err != nil {
				break
			}
		}
	}
	err := h.ensureBaseLocked() // re-inserts the jumps at position 1, above the service's drops
	h.mu.Unlock()
	if err != nil {
		t.Fatalf("ensureBase: %v", err)
	}
}
