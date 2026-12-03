package siterelay

import (
	"strings"
	"testing"
)

// What lets home move a computer to a site (docs/reference/COLD-MOVE.md,
// "Enrolling a site"): home holds an instruction key and reads a site's
// endpoint from its `sites` row, and a site's vmctl is reachable from home's
// tunnel address, at its one port, and from nowhere else.

const siteVMCTLTCP = "--dport 8093"

func TestASiteFenceAdmitsHomeToTheSitesVmctlPortAtNoOtherInstantAndNoOtherPort(t *testing.T) {
	r := newRulesRig(t, "", "iptables")
	r.env = append(r.env, "SEAM_VMCTL_PORT=8093")
	r.peerFiles("HOMEKEY=", "192.0.2.9:51871")
	r.must("fence-up")
	r.must("peer-up")
	snaps := checkAll(t, r, 0, siteVMCTLTCP)
	last := snaps[len(snaps)-1]
	want := "-s 10.66.0.1/32 -d 10.66.0.2/32 -p tcp -m tcp --dport 8093 -j ACCEPT"
	if !has(last.rules["CHOIR-TUNNEL-IN"], want) {
		t.Fatalf("the site's chain lacks %q: %v", want, last.rules["CHOIR-TUNNEL-IN"])
	}
	accepts := 0
	for _, x := range last.rules["CHOIR-TUNNEL-IN"] {
		if strings.HasSuffix(x, "-j ACCEPT") {
			accepts++
		}
	}
	if accepts != 2 { // replies, and the one port
		t.Fatalf("the site's chain accepts %d rules: %v", accepts, last.rules["CHOIR-TUNNEL-IN"])
	}
	r.must("fence-closed")
	snaps = checkAll(t, r, len(snaps), siteVMCTLTCP)
	if got := snaps[len(snaps)-1].rules["CHOIR-TUNNEL-IN"]; len(got) != 1 || got[0] != "-j DROP" {
		t.Fatalf("a stopped fence is not DROP alone: %v", got)
	}
}

func TestASiteWithoutTheOptionAcceptsNoTCPFromTheTunnel(t *testing.T) {
	r := newRulesRig(t, "", "iptables")
	r.peerFiles("HOMEKEY=", "192.0.2.9:51871")
	r.must("fence-up")
	r.must("peer-up")
	snaps := checkAll(t, r, 0, "")
	for _, x := range snaps[len(snaps)-1].rules["CHOIR-TUNNEL-IN"] {
		if strings.Contains(x, "-p tcp") {
			t.Fatalf("a site that did not ask for it accepts %q", x)
		}
	}
}

func TestSeamModuleCanBindASitesVmctlToTheTunnelAndFenceItToHome(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	for _, want := range []string{
		`vmctlOverTunnel = lib.mkOption`,
		`default = false;`,
		// Home cannot ask for it: its vmctl is on loopback and stays there.
		`assertion = !(isHome && cfg.vmctlOverTunnel);`,
		// The bind, and the order: the address exists only once the interface is up.
		`SERVER_HOST = siteAddress`,
		`"wireguard-${ifName}.service"`,
		// The iptables fence names the one port; the nft fence and the host's own
		// firewall name home's address, the site's address and the one port.
		`export SEAM_VMCTL_PORT=`,
		`ip saddr ${cfg.homeAddress} ip daddr ${cfg.siteAddress} tcp dport ${vmctlPort} accept`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("choir-site-seam.nix lacks %q", want)
		}
	}
	if n := strings.Count(code, `ip saddr ${cfg.homeAddress} ip daddr ${cfg.siteAddress} tcp dport ${vmctlPort} accept`); n < 2 {
		t.Errorf("the vmctl port is admitted in %d nft place(s); it needs the host firewall's input rules and the module's own table", n)
	}
	rules := read(t, "nix/site-tunnel-rules.sh")
	if !strings.Contains(rules, "SEAM_VMCTL_PORT") {
		t.Error("site-tunnel-rules.sh does not know SEAM_VMCTL_PORT")
	}
}

func TestHomeGeneratesItsInstructionKeyAndGivesVmctlOnlyTheCredential(t *testing.T) {
	nb := stripNixComments(read(t, "nix/node-b.nix"))
	for _, want := range []string{
		`instructionKeyFile = "/var/lib/go-choir/secrets/home-instruction-key";`,
		`instructionPublicKeyFile = "${instructionKeyFile}.pub";`,
		`system.activationScripts.go-choir-instruction-key`,
		`"choir-instruction-key:${instructionKeyFile}"`,
	} {
		if !strings.Contains(nb, want) {
			t.Errorf("node-b.nix lacks %q", want)
		}
	}
	if strings.Contains(nb, "VMCTL_SITE_ENDPOINTS") || strings.Contains(nb, "VMCTL_INSTRUCTION_KEY_FILE") {
		t.Error("home's vmctl environment names a site endpoint or a key path: endpoints are in the sites table, the key is a credential")
	}
	// vmctl keeps the secrets directory hidden; the key reaches it as a credential.
	if !strings.Contains(nb, `secretsDir = "-/var/lib/go-choir/secrets";`) {
		t.Error("the secrets directory is no longer a hidden path")
	}
	if !strings.Contains(nb, `loadCredential = internalTokenCredential ++ issuerTokenCredential ++ pgClientCredential ++ instructionKeyCredential;`) {
		t.Error("vmctl's credentials do not include the instruction key")
	}
}

func TestHomeIsAHomeAndItsSeamUnitsAreInertUntilTheTunnelIsEnrolled(t *testing.T) {
	site := stripNixComments(read(t, "nix/choir-site.nix"))
	if !strings.Contains(site, `"VMCTL_ROLE=${if cfg.isHome then "home" else "site"}"`) {
		t.Error("vmctl's role is not set from isHome")
	}
	rules := read(t, "nix/site-tunnel-rules.sh")
	if !strings.Contains(rules, "no peer enrolled") || !strings.Contains(rules, "the tunnel stays closed") {
		t.Error("peer-up with no peer files must say so and succeed")
	}
	seam := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	// Nothing that can fail is wanted by multi-user.target on a host with no peer
	// files except units whose own script succeeds with none.
	if strings.Contains(seam, "ConditionPathExists") {
		t.Log("the seam now gates on a condition: recheck that a skipped unit does not fail its dependents")
	}
}
