package siterelay

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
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

func TestSeamModuleLeavesTheHostFirewallAlone(t *testing.T) {
	// The tunnel's rules are the rules unit's alone (position 1 of INPUT and
	// FORWARD, in chains it makes). Declaring anything in NixOS's firewall
	// would restart it on a switch and open ports for every interface.
	m := read(t, "nix/choir-site-seam.nix")
	code := stripNixComments(m)
	for _, banned := range []string{"networking.firewall", "allowedUDPPorts", "allowedTCPPorts", "openFirewall", "trustedInterfaces", "allowedTCPPortRanges", "extraCommands"} {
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
	nb := read(t, "nix/node-b.nix")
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
	if !strings.Contains(code, `siterelay}/bin/siterelay ingress -bind ${localAddr}`) {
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
	nb := read(t, "nix/node-b.nix")
	if !strings.Contains(nb, "./choir-site-seam.nix") || !strings.Contains(nb, "go = choirGo;") {
		t.Error("node-b.nix does not import the seam with its Go lane")
	}
	code := stripNixComments(nb)
	i := strings.Index(code, "choirSeam = {")
	if i < 0 {
		t.Fatal("node-b.nix has no choirSeam block")
	}
	block := code[i : i+strings.Index(code[i:], "\n  };")+5]
	for _, banned := range []string{"peer", "endpoint", "publicKey", "homeAddress", "siteAddress", "listenPort"} {
		if strings.Contains(block, banned) {
			t.Errorf("node-b.nix's choirSeam block names %q: the peer is data on the host", banned)
		}
	}
	if !strings.Contains(block, "environment = pgControlEnv;") || !strings.Contains(block, "loadCredential = pgClientCredential;") {
		t.Error("the ingress must read the control database with the host's own client credential")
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

// A stub iptables that keeps a rule table in a file, so the rules script runs
// for real: -N -X -F -A -I -D, in the chains it names.
const stubIptables = `#!/usr/bin/env bash
set -u
db="$STUB_DIR/rules"; touch "$db"
log="$STUB_DIR/calls"; echo "iptables $*" >> "$log"
[ "${1:-}" = "-w" ] && shift 2
op=$1; chain=$2; shift 2
case "$op" in
  -N) grep -q "^chain $chain\$" "$db" && exit 1; echo "chain $chain" >> "$db" ;;
  -X) grep -q "^chain $chain\$" "$db" || exit 1; grep -q "^rule $chain " "$db" && exit 1; grep -v "^chain $chain\$" "$db" > "$db.n"; mv "$db.n" "$db" ;;
  -F) grep -q "^chain $chain\$" "$db" || [ "$chain" = INPUT ] || [ "$chain" = FORWARD ] || exit 1; grep -v "^rule $chain " "$db" > "$db.n"; mv "$db.n" "$db" ;;
  -A) echo "rule $chain $*" >> "$db" ;;
  -I) pos=$1; shift
      { awk -v c="$chain" '$1=="rule"&&$2==c{n++} END{print n+0}' "$db" > /dev/null; }
      # insert at position 1: before the first rule of that chain
      awk -v c="$chain" -v r="rule $chain $*" 'BEGIN{done=0} { if(!done && $1=="rule" && $2==c){print r; done=1} print } END{ if(!done) print r }' "$db" > "$db.n"; mv "$db.n" "$db" ;;
  -D) line="rule $chain $*"
      grep -qxF "$line" "$db" || exit 1
      awk -v l="$line" 'BEGIN{d=0} { if(!d && $0==l){d=1; next} print }' "$db" > "$db.n"; mv "$db.n" "$db" ;;
  *) exit 2 ;;
esac
`

const stubWg = `#!/usr/bin/env bash
echo "wg $*" >> "$STUB_DIR/calls"
`

func runRules(t *testing.T, dir string, env map[string]string, arg string) string {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join("..", "..", "nix", "site-tunnel-rules.sh"), arg)
	cmd.Env = append(os.Environ(), "STUB_DIR="+dir, "SEAM_IPTABLES="+filepath.Join(dir, "iptables"), "SEAM_WG="+filepath.Join(dir, "wg"),
		"SEAM_IF=wg-test", "SEAM_PORT=51871", "SEAM_PEER_ADDR=10.66.0.2",
		"SEAM_PEER_KEY_FILE="+filepath.Join(dir, "peer-public-key"), "SEAM_PEER_ENDPOINT_FILE="+filepath.Join(dir, "peer-endpoint"))
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("site-tunnel-rules %s: %v\n%s", arg, err, out)
	}
	rules, _ := os.ReadFile(filepath.Join(dir, "rules"))
	return string(rules) + "\n--\n" + string(out)
}

func setupStubs(t *testing.T) string {
	dir := t.TempDir()
	for name, body := range map[string]string{"iptables": stubIptables, "wg": stubWg} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTunnelRulesWithNoPeerEnrolledStayClosed(t *testing.T) {
	dir := setupStubs(t)
	out := runRules(t, dir, map[string]string{"SEAM_INGRESS_PORTS": "18082,18083,18084,18086,18087"}, "start")
	if strings.Contains(out, "dport 51871") || strings.Contains(out, "CHOIR-TUNNEL-UDP") {
		t.Errorf("UDP admitted with no peer:\n%s", out)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if strings.Contains(string(calls), "wg set") {
		t.Errorf("a peer was configured with no peer files:\n%s", calls)
	}
	if !strings.Contains(out, "the tunnel stays closed") {
		t.Errorf("no clear message:\n%s", out)
	}
	// The fence is there regardless.
	for _, want := range []string{"rule FORWARD -i wg-test", "rule FORWARD -o wg-test", "rule INPUT -i wg-test", "rule CHOIR-TUNNEL-IN -j DROP"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestTunnelRulesAdmitOnlyThePeerAndOnlyTheFivePortsAtHome(t *testing.T) {
	dir := setupStubs(t)
	os.WriteFile(filepath.Join(dir, "peer-public-key"), []byte("PEERKEY=\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "peer-endpoint"), []byte("192.0.2.9:51871\n"), 0o600)
	out := runRules(t, dir, map[string]string{"SEAM_INGRESS_PORTS": "18082,18083,18084,18086,18087"}, "start")
	for _, want := range []string{
		"rule CHOIR-TUNNEL-IN -s 10.66.0.2/32 -p tcp -m multiport --dports 18082,18083,18084,18086,18087 -j ACCEPT",
		"rule CHOIR-TUNNEL-UDP -s 192.0.2.9/32 -j ACCEPT",
		"rule INPUT -p udp --dport 51871 -m comment --comment go-choir-tunnel -j CHOIR-TUNNEL-UDP",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// Dropping is last in the tunnel chain: after the accepts.
	if i, j := strings.Index(out, "--dports"), strings.Index(out, "rule CHOIR-TUNNEL-IN -j DROP"); i < 0 || j < i {
		t.Errorf("DROP is not after the accepts:\n%s", out)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if !strings.Contains(string(calls), "wg set wg-test peer PEERKEY= allowed-ips 10.66.0.2/32 endpoint 192.0.2.9:51871 persistent-keepalive 25") {
		t.Errorf("the peer is not configured with its one allowed address:\n%s", calls)
	}
	// A second start changes nothing (idempotent), and stop removes everything.
	again := runRules(t, dir, map[string]string{"SEAM_INGRESS_PORTS": "18082,18083,18084,18086,18087"}, "start")
	if strings.Split(again, "\n--\n")[0] != strings.Split(out, "\n--\n")[0] {
		t.Errorf("start twice differs:\n%s\n-- vs --\n%s", again, out)
	}
	left := runRules(t, dir, nil, "stop")
	if strings.TrimSpace(strings.Split(left, "\n--\n")[0]) != "" {
		t.Errorf("stop left rules behind:\n%s", left)
	}
}

func TestTunnelRulesOnASiteOpenNoTCPPortFromTheTunnel(t *testing.T) {
	dir := setupStubs(t)
	os.WriteFile(filepath.Join(dir, "peer-public-key"), []byte("PEERKEY=\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "peer-endpoint"), []byte("192.0.2.1:51871\n"), 0o600)
	out := runRules(t, dir, map[string]string{"SEAM_INGRESS_PORTS": "", "SEAM_PEER_ADDR": "10.66.0.1"}, "start")
	if strings.Contains(out, "-p tcp") {
		t.Errorf("a site accepts TCP from the tunnel:\n%s", out)
	}
	if !strings.Contains(out, "rule CHOIR-TUNNEL-IN -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT") {
		t.Errorf("a site cannot take replies:\n%s", out)
	}
}

func TestTunnelRulesRefuseAnEndpointThatIsNotIPv4Port(t *testing.T) {
	for _, ep := range []string{"example.org:51871", "[2001:db8::1]:51871", "192.0.2.1", "1.2.3:4"} {
		dir := setupStubs(t)
		os.WriteFile(filepath.Join(dir, "peer-public-key"), []byte("PEERKEY=\n"), 0o600)
		os.WriteFile(filepath.Join(dir, "peer-endpoint"), []byte(ep+"\n"), 0o600)
		cmd := exec.Command("bash", filepath.Join("..", "..", "nix", "site-tunnel-rules.sh"), "start")
		cmd.Env = append(os.Environ(), "STUB_DIR="+dir, "SEAM_IPTABLES="+filepath.Join(dir, "iptables"), "SEAM_WG="+filepath.Join(dir, "wg"),
			"SEAM_IF=wg-test", "SEAM_PORT=51871", "SEAM_PEER_ADDR=10.66.0.2",
			"SEAM_PEER_KEY_FILE="+filepath.Join(dir, "peer-public-key"), "SEAM_PEER_ENDPOINT_FILE="+filepath.Join(dir, "peer-endpoint"))
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Errorf("endpoint %q accepted:\n%s", ep, out)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if strings.Contains(string(calls), "wg set") {
			t.Errorf("endpoint %q: a peer was configured", ep)
		}
	}
}
