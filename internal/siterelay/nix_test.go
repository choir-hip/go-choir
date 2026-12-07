package siterelay

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// Each fact below is asserted in the file that owns it (nix/choir-site-seam.nix,
// nix/site-tunnel-rules.sh, nix/node-b.nix), as text, so removing the line
// that makes it true fails here. Facts about the evaluated systems are in
// the seam eval script (scripts/, by hand) (run by hand: it evaluates both hosts).

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func intsIn(t *testing.T, s string) []int {
	t.Helper()
	var out []int
	for _, f := range strings.Fields(s) {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("not a number: %q", f)
		}
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

func TestSeamModulePortsAndOffsetMatchTheGoConstants(t *testing.T) {
	m := read(t, "nix/choir-site-seam.nix")
	pm := regexp.MustCompile(`ports = \[ ([0-9 ]+) \];`).FindStringSubmatch(m)
	om := regexp.MustCompile(`ingressOffset = (\d+);`).FindStringSubmatch(m)
	if pm == nil || om == nil {
		t.Fatal("the module does not name ports and ingressOffset")
	}
	want := append([]int(nil), Ports...)
	sort.Ints(want)
	if fmt.Sprint(intsIn(t, pm[1])) != fmt.Sprint(want) {
		t.Errorf("module ports %v, Go Ports %v", pm[1], want)
	}
	if n, _ := strconv.Atoi(om[1]); n != IngressPortOffset {
		t.Errorf("module offset %d, Go %d", n, IngressPortOffset)
	}
}

// The services believe the relayed pair only from home's tunnel address
// (internal/guestident); the module sets the ingress's source address from
// homeAddress. They must be one value, or no relayed call is believed (fail
// closed, but a move to a site could never boot).
func TestSeamModuleHomeAddressIsTheAddressTheServicesTrustTheIngressFrom(t *testing.T) {
	m := read(t, "nix/choir-site-seam.nix")
	hm := regexp.MustCompile(`homeAddress = lib\.mkOption \{\s+type = lib\.types\.str;\s+default = "([0-9.]+)";`).FindStringSubmatch(m)
	if hm == nil {
		t.Fatal("the module does not name a default homeAddress")
	}
	if hm[1] != guestident.ExampleIngressIP {
		t.Errorf("module homeAddress %s, guestident.ExampleIngressIP %s", hm[1], guestident.ExampleIngressIP)
	}
	if ip := net.ParseIP(hm[1]); ip == nil || ip.IsLoopback() {
		t.Errorf("the ingress's address %s must not be loopback", hm[1])
	}
}

// The services' environment names the ingress's address from the same option
// (homeAddress) the ingress binds to, on home only: one value, no copy to drift.
func TestSeamModuleGivesTheServicesTheIngressAddressFromHomeAddress(t *testing.T) {
	m := read(t, "nix/choir-site-seam.nix")
	if !strings.Contains(m, "CHOIR_RELAY_INGRESS_IP") {
		t.Fatal("the seam module does not set CHOIR_RELAY_INGRESS_IP")
	}
	for _, svc := range []string{"go-choir-corpusd", "go-choir-gateway", "go-choir-proxy", "go-choir-maild", "go-choir-vmctl"} {
		if !strings.Contains(m, svc) {
			t.Errorf("the seam module does not name %s", svc)
		}
	}
	if !regexp.MustCompile(`CHOIR_RELAY_INGRESS_IP\s*=\s*cfg\.homeAddress`).MatchString(m) {
		t.Error("CHOIR_RELAY_INGRESS_IP is not set from cfg.homeAddress")
	}
	if strings.Contains(read(t, "nix/node-b.nix")+read(t, "nix/choir-home.nix"), "CHOIR_RELAY_INGRESS_IP") {
		t.Error("the home names the ingress address itself: one option is the source")
	}
}

// The tunnel addresses are outside every guest pool and bare IPs: an assertion
// in the module fails the evaluation otherwise (a pool address is a guest's).
func TestSeamModuleAssertsTheTunnelAddressesAreBareAndOutsideTheGuestPools(t *testing.T) {
	m := read(t, "nix/choir-site-seam.nix")
	for _, want := range []string{"assertions", "homeAddress", "guestPools", "bare"} {
		if !strings.Contains(m, want) {
			t.Fatalf("the module does not mention %q", want)
		}
	}
	if !regexp.MustCompile(`(?s)assertions\s*=.*guestPools`).MatchString(m) {
		t.Error("no assertion mentions guestPools")
	}
	// Go's pools are the module's.
	for _, pool := range guestident.GuestPools[:2] {
		if !strings.Contains(m, pool) {
			t.Errorf("the module's guestPools lack %s", pool)
		}
	}
}

func TestSeamModuleLeavesTheHostFirewallAlone(t *testing.T) {
	// The tunnel's rules are the rules unit's alone (position 1 of INPUT and
	// FORWARD, in chains it makes). Declaring anything in NixOS's firewall
	// would restart it on a switch and open ports for every interface.
	m := read(t, "nix/choir-site-seam.nix")
	code := stripNixComments(m)
	// The one declaration it makes is for a host whose firewall is native
	// nftables, where an accept in another table cannot open a port: the
	// peer's UDP and the guests' relay ports, as extra input rules.
	if n := strings.Count(code, "networking.firewall.extraInputRules"); n != 1 {
		t.Errorf("networking.firewall.extraInputRules appears %d times, want the one nftables block", n)
	}
	for _, banned := range []string{"networking.firewall.interfaces", "networking.firewall.allowed", "networking.firewall.trusted", "networking.firewall.extraCommands", "networking.firewall.enable", "allowedUDPPorts", "allowedTCPPorts", "openFirewall", "trustedInterfaces", "allowedTCPPortRanges", "extraCommands"} {
		if strings.Contains(code, banned) {
			t.Errorf("choir-site-seam.nix sets %q: the host firewall is not this module's", banned)
		}
	}
	// No wildcard or public address anywhere in the module.
	for _, a := range regexp.MustCompile(`\b\d+\.\d+\.\d+\.\d+(?:/\d+)?\b`).FindAllString(code, -1) {
		switch a {
		case "10.66.0.1", "10.66.0.2", "10.66.0.1/30", "10.66.0.1/32", "127.0.0.0/8", "127.0.0.1", "10.200.0.0/13", "10.208.0.0/13":
		default:
			t.Errorf("the module names address %s", a)
		}
	}
	if strings.Contains(code, "0.0.0.0") {
		t.Error("the module names a wildcard address")
	}
}

// The relay's address filter must admit the guests it serves: the pools are
// the two blocks node-b.nix's resolver already names for the same allocator.
func TestRelayAddressFilterAdmitsTheGuestPools(t *testing.T) {
	m := regexp.MustCompile(`guestPools = \[ ([^\]]+) \];`).FindStringSubmatch(read(t, "nix/choir-site-seam.nix"))
	if m == nil {
		t.Fatal("the module names no guestPools")
	}
	got := regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(m[1], -1)
	var pools []string
	for _, g := range got {
		pools = append(pools, g[1])
	}
	// The resolver is the machine's (node-b.nix), in both forms of the host.
	nb := read(t, "nix/node-b.nix")
	// Covers: node-b.nix's resolver lists each pool as an access-control allow
	// entry. It does not cover any other host's resolver.
	ac := strings.Index(nb, "access-control = [")
	if ac < 0 {
		t.Fatal("node-b.nix has no resolver access-control list")
	}
	nb = nb[ac : ac+strings.Index(nb[ac:], "];")]
	for _, p := range pools {
		if !strings.Contains(nb, `"`+p+` allow"`) {
			t.Errorf("pool %s is not one node-b.nix's resolver admits for guests", p)
		}
	}
	if len(pools) != 2 {
		t.Errorf("pools = %v", pools)
	}
}

func TestSeamUnitsListenAndDialOnlyWhereTheyShould(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	if !strings.Contains(code, `siterelay}/bin/siterelay ingress -bind ${localAddr} -subnet ${cfg.homeAddress}/30`) {
		t.Error("the ingress must bind the home's tunnel address and nothing else")
	}
	if !strings.Contains(code, `-home-ip ${cfg.homeAddress} -listen 127.0.0.1`) {
		t.Error("the relay must listen on 127.0.0.1 and dial home's tunnel address")
	}
	if strings.Count(code, `IPAddressDeny = "any"`) < 2 {
		t.Error("the relay and the ingress must both deny every address but their own")
	}
	if !strings.Contains(code, `IPAddressAllow = [ "127.0.0.0/8" "${cfg.homeAddress}/30" ]`) ||
		!strings.Contains(code, `IPAddressAllow = [ "127.0.0.0/8" "${cfg.homeAddress}/32" ] ++ guestPools`) {
		t.Error("the units' allowed addresses are not the loopback and the tunnel")
	}
	if !strings.Contains(code, "DynamicUser = true") || !strings.Contains(code, `LoadCredential = [ "site-signing-key:/var/lib/go-choir/site/site-signing-key" ]`) {
		t.Error("the relay must run as a dynamic user and read the site key only as a credential")
	}
	// The relay exists only on a site, the ingress only at home.
	if !regexp.MustCompile(`(?s)lib\.mkIf isHome \{\s*systemd\.services\.go-choir-home-ingress`).MatchString(code) ||
		!regexp.MustCompile(`(?s)lib\.mkIf \(!isHome\) \{.*systemd\.services\.go-choir-home-relay`).MatchString(code) {
		t.Error("the ingress must be home's and the relay a site's")
	}
	// The tunnel key never enters the store and is hidden from vmctl's view
	// by living under the secrets directory both hosts hide from it.
	if !strings.Contains(code, `keyDir = "/var/lib/go-choir/secrets/tunnel"`) || !strings.Contains(code, `privateKeyFile = "${keyDir}/private-key"`) {
		t.Error("the tunnel's private key must be a file under the hidden secrets directory")
	}
	if strings.Contains(code, "generatePrivateKeyFile") || strings.Contains(code, "privateKey =") {
		t.Error("the private key must come from the generator unit only")
	}
	if !strings.Contains(code, "peers = [ ]") {
		t.Error("the peer is data on the host, not in the configuration")
	}
}

func TestSiteMustMoveItsOwnVmctlOffThePortTheRelayTakes(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	if !strings.Contains(code, `p != "8083"`) || !strings.Contains(code, "VMCTL_PORT") {
		t.Error("a site whose vmctl keeps 8083 must fail to evaluate")
	}
}

func TestNodeBImportsTheSeamAndNamesNoPeer(t *testing.T) {
	nb := read(t, "nix/choir-home.nix")
	code := stripNixComments(nb)
	if !strings.Contains(code, "./choir-site-seam.nix") || !strings.Contains(code, "go = choirGo;") {
		t.Error("choir-home.nix does not import the seam with its Go lane")
	}
	// Node B gets home, and with it the seam, only by importing the home module:
	// without the import the host still evaluates and deploys, with no services.
	if !strings.Contains(stripNixComments(read(t, "nix/node-b.nix")), "./choir-home.nix") {
		t.Error("node-b.nix does not import ./choir-home.nix: the host would deploy without home's services")
	}
	// The seam values the home module sets: the Go lane (always) and the ingress
	// (a home's alone). Each block is read by matching braces, not by indentation.
	if !strings.Contains(code, "choirSeam.go = choirGo;") {
		t.Fatal("choir-home.nix does not give the seam its Go lane")
	}
	i := strings.Index(code, "choirSeam.ingress = {")
	if i < 0 {
		t.Fatal("choir-home.nix has no choirSeam.ingress block")
	}
	open := strings.Index(code[i:], "{") + i
	depth, end := 0, -1
	for j := open; j < len(code); j++ {
		if code[j] == '{' {
			depth++
		} else if code[j] == '}' {
			depth--
			if depth == 0 {
				end = j + 1
				break
			}
		}
	}
	if end < 0 {
		t.Fatal("the choirSeam.ingress block is not closed")
	}
	block := code[i:end]
	for _, banned := range []string{"peer", "endpoint", "publicKey", "homeAddress", "siteAddress", "listenPort"} {
		if strings.Contains(block, banned) || strings.Contains(code[:i][strings.LastIndex(code[:i], "choirSeam.go"):], banned) {
			t.Errorf("choir-home.nix's choirSeam values name %q: the peer is data on the host", banned)
		}
	}
	// The ingress is a home's: it sits under the isHome condition.
	if !strings.Contains(code[:i][strings.LastIndex(code[:i], "mkIf"):], "isHome") {
		t.Error("choirSeam.ingress is not under the isHome condition")
	}
	// The machine's own file sets no seam value either. It may read one: since
	// the host module a site's units ask the controller on the tunnel address
	// (config.choirSeam.siteAddress), and reading is not setting.
	if host := stripNixComments(read(t, "nix/node-b.nix")); regexp.MustCompile(`choirSeam[\w.]*\s+or\s`).MatchString(host) {
		t.Error("node-b.nix reads a seam value with an `or` fallback: a fallback literal would commit the peer in the machine's file")
	}
	if host := stripNixComments(read(t, "nix/node-b.nix")); seamAssignment.MatchString(host) {
		t.Error("node-b.nix sets choirSeam: the seam's settings belong to choir-home.nix, and the peer is data on the host")
	}
	if !strings.Contains(block, "environment = pgControlEnv;") || !strings.Contains(block, "loadCredential = pgClientCredential;") {
		t.Error("the ingress must read the control database with the host's own client credential")
	}
}

// seamAssignment matches `choirSeam = ...`, `choirSeam.x.y = ...` and
// `choirSeam.x = { ...`, with or without a leading `config.` or `options.`,
// and not a read such as `config.choirSeam.x` or a comparison of one. A read
// with a literal fallback (`config.choirSeam.x or "..."`) is caught below.
var seamAssignment = regexp.MustCompile(`(^|[^.\w])((config|options)\.)?choirSeam[\w.]*\s*=([^=]|$)`)

func TestTheSeamAssignmentPatternTellsASetFromARead(t *testing.T) {
	for text, want := range map[string]bool{
		`x = "http://${config.choirSeam.siteAddress}:${toString config.choirSeam.vmctlPort}";`: false,
		`if config.choirSeam.role == "site" then 1 else 2`:                                     false,
		`choirSeam.siteAddress = "10.0.0.2";`:                                                  true,
		`  choirSeam = { peer = 1; };`:                                                         true,
		`{ choirSeam.ingress = { enable = true; }; }`:                                          true,
		`config.choirSeam.siteAddress = "10.0.0.2";`:                                           true,
		`  options.choirSeam.peer = lib.mkOption { };`:                                         true,
		`if config.choirSeam.vmctlPort == 8083 then a else b`:                                  false,
		`assert config.choirSeam.vmctlPort >= 1;`:                                              false,
	} {
		if got := seamAssignment.MatchString(text); got != want {
			t.Errorf("%q: matched %v, want %v", text, got, want)
		}
	}
}

func TestSitesQueryReadsTheColumnsPlacementCreates(t *testing.T) {
	src := read(t, "internal/placement/store.go")
	for _, col := range []string{"host_key_id VARCHAR", "state VARCHAR", "site_id VARCHAR(64) NOT NULL PRIMARY KEY"} {
		if !strings.Contains(src, col) {
			t.Errorf("placement's sites table has no %q: SitesQuery is stale", col)
		}
	}
	if !strings.Contains(SitesQuery, "host_key_id, state FROM sites WHERE site_id") {
		t.Error("SitesQuery changed shape")
	}
}

func stripNixComments(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if i := strings.Index(l, "#"); i >= 0 && !strings.Contains(l[:i], `"`) {
			l = l[:i]
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func TestSeamUnitsStateTheirUserFamiliesAndOrdering(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	for _, want := range []string{
		`User = "root";`,
		`RestrictAddressFamilies = [ "AF_UNIX" "AF_INET" "AF_INET6" "AF_NETLINK" ];`,
		`if [ "$(id -u)" != 0 ]`,
		`requires = [ "wireguard-${ifName}.service" "go-choir-tunnel-peer.service" ] ++ cfg.ingress.requires;`,
		`wants = [ "go-choir-tunnel-peer.service" ];`,
		`startLimitIntervalSec = 0;`,
		`export SEAM_LOCAL_ADDR=${localAddr}`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("choir-site-seam.nix lacks %q", want)
		}
	}
	if strings.Count(code, `User = "root";`) < 2 {
		t.Error("both the key unit and the rules unit must say root outright")
	}
}

func TestTunnelBlockIsOutsideTheGuestPools(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	for _, pool := range []string{"10.200.", "10.201.", "10.207.", "10.208.", "10.215."} {
		for _, a := range []string{`default = "10.66.0.1"`, `default = "10.66.0.2"`} {
			if !strings.Contains(code, a) || strings.Contains(a, pool) {
				t.Errorf("tunnel default %s is not outside the guest pool %s", a, pool)
			}
		}
	}
}

func TestNftablesBlockDeclaresTheFenceAndTheGuestPorts(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	for _, want := range []string{
		`ip saddr ${cfg.peerPublicAddress} udp dport ${toString cfg.listenPort} accept`,
		`udp dport ${toString cfg.listenPort} drop`,
		`peerOk = cfg.peerPublicAddress != null`,
		`warnings = lib.optional (nft && !peerOk)`,
		`iifname "vm-*" ip daddr 127.0.0.1 tcp dport { ${csv ports} } accept`,
		`iifname "${ifName}" ct state established,related accept`,
		`iifname "${ifName}" drop`,
		`oifname "${ifName}" drop`,
		`SEAM_FIREWALL=${if nft then "none" else "iptables"}`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("the nftables block lacks %q", want)
		}
	}
}

// Home may run on either firewall (the owner's ruling of 2026-12-06 that Node A
// becomes home and Node B a site): the module no longer refuses it, and writes
// home's ingress opening, the fence that keeps every other interface away from
// it and the guest drop for the nftables form too.
func TestHomeOnNftablesIsNotRefusedAndHasItsRules(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	if strings.Contains(code, "!(nft && isHome)") {
		t.Error("the module still refuses a home on nftables")
	}
	for _, want := range []string{
		`peerTcpPorts = (lib.optionals isHome ingressPorts) ++ dbPorts ++ cfg.extraPeerTcpPorts;`,
		`iifname != { "${ifName}", "lo" } ip daddr ${localAddr} tcp dport ${peerTcpSet} drop`,
		`iifname "${ifName}" ip saddr ${peerAddr} ip daddr ${localAddr} tcp dport ${peerTcpSet} accept`,
		`type filter hook prerouting priority raw; policy accept;`,
		`iifname "vm-*" ip daddr { ${cfg.homeAddress}, ${cfg.siteAddress} } drop`,
		`export SEAM_INGRESS_PORTS=${csv peerTcpPorts}`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("the module lacks %q", want)
		}
	}
}

func TestInterfaceIsNeverUpWithoutItsFence(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	for _, want := range []string{
		// The interface requires and follows the fence (iptables) or the
		// host's nft ruleset (nftables), and restarts with the latter.
		`after = [ "go-choir-tunnel-key.service" ] ++ (if nft then [ "nftables.service" ] else [ "go-choir-tunnel-fence.service" ]);`,
		`requires = [ "go-choir-tunnel-key.service" ] ++ (if nft then [ "nftables.service" ] else [ "go-choir-tunnel-fence.service" ]);`,
		`partOf = lib.optional nft "nftables.service";`,
		// The fence starts before the interface, and its stop CLOSES it.
		`before = [ "wireguard-${ifName}.service" ];`,
		`ExecStop = "${rules} fence-closed";`,
		// The peer follows the interface, is removed with it, and a change of
		// the peer files reloads it (no restart of the interface).
		`partOf = [ "wireguard-${ifName}.service" ];`,
		`ExecStop = "${rules} peer-down";`,
		`systemctl reload go-choir-tunnel-peer.service`,
		`(lib.mkIf (!nft) {`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("choir-site-seam.nix lacks %q", want)
		}
	}
	if strings.Contains(code, "systemctl restart") {
		t.Error("a change of the peer files must reload the peer unit, not restart a unit")
	}
}

func TestPeerPublicAddressIsValidatedAndABadOneLeavesTheTunnelClosed(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	m := regexp.MustCompile(`octet = "([^"]+)";`).FindStringSubmatch(code)
	if m == nil {
		t.Fatal("the module names no octet pattern")
	}
	// The module's own pattern, as the module applies it (builtins.match is
	// anchored: so is this).
	re := regexp.MustCompile("^" + strings.Join([]string{m[1], m[1], m[1], m[1]}, `\.`) + "$")
	for _, ok := range []string{"192.0.2.1", "0.0.0.0", "255.255.255.255", "10.200.7.99"} {
		if !re.MatchString(ok) {
			t.Errorf("%s refused", ok)
		}
	}
	for _, bad := range []string{"999.999.999.999", "256.1.1.1", "1.2.3", "1.2.3.4.5", "01.2.3.4x", "a.b.c.d", "", "1.2.3.300", "-1.2.3.4"} {
		if re.MatchString(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	// Neither a missing nor a bad address is an assertion (the host's switch
	// must succeed); it is a warning, and the admission rules are omitted.
	if strings.Contains(code, "peerPublicAddress != null && builtins.match") && strings.Contains(code, "assertion = !nft ||") {
		t.Error("a bad peer address must not refuse the host's switch")
	}
	if !strings.Contains(code, `lib.optionalString peerOk`) {
		t.Error("the admission rules must be written only for a valid address")
	}
}
