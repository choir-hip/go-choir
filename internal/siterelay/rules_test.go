package siterelay

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The rule for nix/site-tunnel-rules.sh: at no instant, including during a
// start, a reload, a restart, a stop and a failed start, is the tunnel
// interface more open than the final ruleset. The stubs below keep a rule
// table and a peer list and write a SNAPSHOT of both after every program call
// the script makes (and iptables-restore applies a whole transaction at
// COMMIT, as the kernel does), so every instant the script can be observed in
// is checked, not just its end.

const stubPrelude = `
snap() {
  { echo "SNAP $1"; cat "$STUB_DIR/rules" 2>/dev/null; sed 's/^/peer /' "$STUB_DIR/peers" 2>/dev/null; echo "ENDSNAP"; } >> "$STUB_DIR/trace"
}
`

const stubIptables = `#!/usr/bin/env bash
set -u
. "$STUB_DIR/prelude.sh"
db="$STUB_DIR/rules"; touch "$db"
echo "iptables $*" >> "$STUB_DIR/calls"
[ "${1:-}" = "-w" ] && shift 2
tbl=""
if [ "${1:-}" = "-t" ]; then tbl="$2/"; shift 2; fi
op=$1; chain=$tbl$2; shift 2
has_chain() { grep -qx "chain $chain" "$db"; }
rc=0
case "$op" in
  -N) if has_chain; then rc=1; else echo "chain $chain" >> "$db"; fi ;;
  -X) if ! has_chain || grep -q "^rule $chain " "$db"; then rc=1; else grep -vx "chain $chain" "$db" > "$db.n"; mv "$db.n" "$db"; fi ;;
  -F) if has_chain || [ "$chain" = INPUT ] || [ "$chain" = FORWARD ]; then grep -v "^rule $chain " "$db" > "$db.n"; mv "$db.n" "$db"; else rc=1; fi ;;
  -A) echo "rule $chain $*" >> "$db" ;;
  -I) pos=$1; shift
      awk -v c="$chain" -v r="rule $chain $*" -v p="$pos" 'BEGIN{n=0;done=0} { if($1=="rule"&&$2==c){n++; if(!done && n==p){print r; done=1}} print } END{ if(!done) print r }' "$db" > "$db.n"; mv "$db.n" "$db" ;;
  -D) line="rule $chain $*"
      if grep -qxF "$line" "$db"; then awk -v l="$line" 'BEGIN{d=0} { if(!d && $0==l){d=1; next} print }' "$db" > "$db.n"; mv "$db.n" "$db"; else rc=1; fi ;;
  -C) grep -qxF "rule $chain $*" "$db" || rc=1 ;;
  *) rc=2 ;;
esac
snap "iptables $op $chain $*"
exit $rc
`

// iptables-restore --noflush: read the whole input, apply at COMMIT in one step.
const stubRestore = `#!/usr/bin/env bash
set -u
. "$STUB_DIR/prelude.sh"
db="$STUB_DIR/rules"; touch "$db"
echo "iptables-restore $*" >> "$STUB_DIR/calls"
cp "$db" "$db.tx"
committed=0
while IFS= read -r line; do
  case "$line" in
    '*filter') ;;
    :*) c=${line%% *}; c=${c#:}
        grep -v "^rule $c " "$db.tx" > "$db.tx2"; mv "$db.tx2" "$db.tx"
        grep -qx "chain $c" "$db.tx" || echo "chain $c" >> "$db.tx" ;;
    -A\ *) set -- $line; c=$2; shift 2; echo "rule $c $*" >> "$db.tx" ;;
    COMMIT) committed=1 ;;
  esac
done
if [ "$committed" = 1 ]; then mv "$db.tx" "$db"; else rm -f "$db.tx"; exit 1; fi
snap "iptables-restore"
`

const stubWg = `#!/usr/bin/env bash
set -u
. "$STUB_DIR/prelude.sh"
echo "wg $*" >> "$STUB_DIR/calls"
peers="$STUB_DIR/peers"; touch "$peers"
case "$1" in
  show) cat "$peers" ;;
  set) key=$4
       if [ "${5:-}" = remove ]; then grep -vxF "$key" "$peers" > "$peers.n"; mv "$peers.n" "$peers"
       else grep -qxF "$key" "$peers" || echo "$key" >> "$peers"; fi ;;
esac
snap "wg $*"
`

type rig2 struct {
	t   *testing.T
	dir string
	env []string
}

func newRulesRig(t *testing.T, ingress string, fwMode string) *rig2 {
	dir := t.TempDir()
	for name, body := range map[string]string{"iptables": stubIptables, "iptables-restore": stubRestore, "wg": stubWg, "prelude.sh": stubPrelude} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	peerAddr, localAddr := "10.66.0.2", "10.66.0.1"
	if ingress == "" {
		peerAddr, localAddr = "10.66.0.1", "10.66.0.2"
	}
	return &rig2{t: t, dir: dir, env: append(os.Environ(), "STUB_DIR="+dir,
		"SEAM_IPTABLES="+filepath.Join(dir, "iptables"), "SEAM_IPTABLES_RESTORE="+filepath.Join(dir, "iptables-restore"), "SEAM_WG="+filepath.Join(dir, "wg"),
		"SEAM_IF=wg-test", "SEAM_PORT=51871", "SEAM_TUNNEL_NET=10.66.0.0/30", "SEAM_PEER_ADDR="+peerAddr, "SEAM_LOCAL_ADDR="+localAddr,
		"SEAM_INGRESS_PORTS="+ingress, "SEAM_FIREWALL="+fwMode,
		"SEAM_PEER_KEY_FILE="+filepath.Join(dir, "peer-public-key"), "SEAM_PEER_ENDPOINT_FILE="+filepath.Join(dir, "peer-endpoint"))}
}

func (r *rig2) peerFiles(key, endpoint string) {
	if key == "" {
		os.Remove(filepath.Join(r.dir, "peer-public-key"))
	} else {
		os.WriteFile(filepath.Join(r.dir, "peer-public-key"), []byte(key+"\n"), 0o600)
	}
	if endpoint == "" {
		os.Remove(filepath.Join(r.dir, "peer-endpoint"))
	} else {
		os.WriteFile(filepath.Join(r.dir, "peer-endpoint"), []byte(endpoint+"\n"), 0o600)
	}
}

// run runs one command and returns its output and error.
func (r *rig2) run(arg string) (string, error) {
	cmd := exec.Command("bash", filepath.Join("..", "..", "nix", "site-tunnel-rules.sh"), arg)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *rig2) must(arg string) string {
	out, err := r.run(arg)
	if err != nil {
		r.t.Fatalf("%s: %v\n%s", arg, err, out)
	}
	return out
}

type snapshot struct {
	label string
	rules map[string][]string // chain -> rules in order
	chain map[string]bool
	peers []string
}

func (r *rig2) snapshots() []snapshot {
	b, _ := os.ReadFile(filepath.Join(r.dir, "trace"))
	var out []snapshot
	var cur *snapshot
	for _, l := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(l, "SNAP "):
			cur = &snapshot{label: strings.TrimPrefix(l, "SNAP "), rules: map[string][]string{}, chain: map[string]bool{}}
		case l == "ENDSNAP":
			out = append(out, *cur)
			cur = nil
		case cur != nil && strings.HasPrefix(l, "chain "):
			cur.chain[strings.TrimPrefix(l, "chain ")] = true
		case cur != nil && strings.HasPrefix(l, "rule "):
			f := strings.SplitN(strings.TrimPrefix(l, "rule "), " ", 2)
			cur.rules[f[0]] = append(cur.rules[f[0]], f[1])
		case cur != nil && strings.HasPrefix(l, "peer "):
			cur.peers = append(cur.peers, strings.TrimPrefix(l, "peer "))
		}
	}
	return out
}

func has(rules []string, sub string) bool {
	for _, x := range rules {
		if strings.Contains(x, sub) {
			return true
		}
	}
	return false
}

// invariants checks one instant. finalTCP is the TCP accept the final ruleset
// has ("" on a site); no instant may carry any other accept in the tunnel chain.
func invariants(t *testing.T, i int, s snapshot, finalTCP string) {
	t.Helper()
	fail := func(f string, a ...any) { t.Errorf("instant %d (%s): "+f, append([]any{i, s.label}, a...)...) }
	const jumpIn = "-i wg-test -m comment --comment go-choir-tunnel -j CHOIR-TUNNEL-IN"
	const jumpUDP = "-p udp --dport 51871 -m comment --comment go-choir-tunnel -j CHOIR-TUNNEL-UDP"
	jin, judp := has(s.rules["INPUT"], jumpIn), has(s.rules["INPUT"], jumpUDP)
	tun := s.rules["CHOIR-TUNNEL-IN"]
	// A jump is never ahead of a chain that is absent or empty (an empty user
	// chain returns to the host firewall: the tunnel would meet only that).
	if jin && (!s.chain["CHOIR-TUNNEL-IN"] || len(tun) == 0 || tun[len(tun)-1] != "-j DROP") {
		fail("INPUT jumps to the tunnel chain but it is %v (exists %v)", tun, s.chain["CHOIR-TUNNEL-IN"])
	}
	if judp && (!s.chain["CHOIR-TUNNEL-UDP"] || len(s.rules["CHOIR-TUNNEL-UDP"]) == 0) {
		fail("INPUT jumps to the UDP chain but it is empty or absent")
	}
	// What the tunnel chain accepts is within the final ruleset.
	for _, r := range tun {
		if strings.HasSuffix(r, "-j ACCEPT") && !strings.Contains(r, "--ctstate ESTABLISHED,RELATED") && (finalTCP == "" || !strings.Contains(r, finalTCP)) {
			fail("the tunnel chain accepts %q, which the final ruleset does not", r)
		}
	}
	// A configured peer means the fence and the UDP admission are final and
	// exact; the interface is never open without them.
	if len(s.peers) > 0 {
		fd := s.rules["FORWARD"]
		if !jin || !has(fd, "-i wg-test") || !has(fd, "-o wg-test") || !judp {
			fail("a peer is configured (%v) without the whole fence: jump=%v forward=%v udp=%v", s.peers, jin, fd, judp)
		}
		if len(s.rules["CHOIR-TUNNEL-UDP"]) != 1 {
			fail("a peer is configured with UDP admission %v", s.rules["CHOIR-TUNNEL-UDP"])
		}
		if len(s.peers) > 1 {
			fail("more than one peer: %v", s.peers)
		}
	}
}

func checkAll(t *testing.T, r *rig2, from int, finalTCP string) []snapshot {
	t.Helper()
	snaps := r.snapshots()
	if len(snaps) <= from {
		t.Fatal("no instants recorded")
	}
	for i := from; i < len(snaps); i++ {
		invariants(t, i, snaps[i], finalTCP)
	}
	return snaps
}

const homeTCP = "--dports 18082,18083,18084,18086,18087"

func TestRulesAtNoInstantAreMoreOpenThanTheFinalRuleset(t *testing.T) {
	r := newRulesRig(t, "18082,18083,18084,18086,18087", "iptables")
	// Boot: fence, then (files present) peer.
	r.peerFiles("OLDKEY=", "192.0.2.9:51871")
	r.must("fence-up")
	r.must("peer-up")
	snaps := checkAll(t, r, 0, homeTCP)
	last := snaps[len(snaps)-1]
	if fmt.Sprint(last.peers) != "[OLDKEY=]" || !has(last.rules["CHOIR-TUNNEL-UDP"], "-s 192.0.2.9/32 -j ACCEPT") {
		t.Fatalf("after boot: peers %v udp %v", last.peers, last.rules["CHOIR-TUNNEL-UDP"])
	}
	if !has(last.rules["CHOIR-TUNNEL-IN"], "-s 10.66.0.2/32 -d 10.66.0.1/32 -p tcp -m multiport "+homeTCP+" -j ACCEPT") {
		t.Fatalf("home chain lacks the five ports: %v", last.rules["CHOIR-TUNNEL-IN"])
	}

	// Reload with a rotated key and a moved address: the operator's files
	// change, the path unit reloads the peer unit.
	n := len(r.snapshots())
	r.peerFiles("NEWKEY=", "192.0.2.77:51871")
	r.must("peer-up")
	snaps = checkAll(t, r, n, homeTCP)
	last = snaps[len(snaps)-1]
	if fmt.Sprint(last.peers) != "[NEWKEY=]" || !has(last.rules["CHOIR-TUNNEL-UDP"], "192.0.2.77/32") || has(last.rules["CHOIR-TUNNEL-UDP"], "192.0.2.9/32") {
		t.Fatalf("after reload: peers %v udp %v", last.peers, last.rules["CHOIR-TUNNEL-UDP"])
	}
	// Between the old and the new address no peer exists (so the admission of
	// either address is inert), and nothing was ever deleted from the fence.
	closed := n
	for closed < len(snaps) && len(snaps[closed].peers) > 0 {
		closed++ // the steady state before the reload, until the old peer is removed
	}
	for i := closed; i < len(snaps); i++ {
		if len(snaps[i].peers) > 0 && has(snaps[i].rules["CHOIR-TUNNEL-UDP"], "192.0.2.9/32") {
			t.Errorf("instant %d: the old address is admitted while a peer exists", i)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(r.dir, "calls"))
	for _, c := range strings.Split(string(calls), "\n") {
		if strings.Contains(c, "-D INPUT -i wg-test") || strings.Contains(c, "CHOIR-TUNNEL-IN -F") || strings.Contains(c, "-F CHOIR-TUNNEL-IN") || strings.Contains(c, "-X CHOIR-TUNNEL-IN") {
			t.Errorf("a fence rule or chain was deleted or flushed: %s", c)
		}
	}

	// A reload of the fence: the chain swaps in one restore, the jumps stay.
	n = len(r.snapshots())
	before, _ := os.ReadFile(filepath.Join(r.dir, "calls"))
	r.must("fence-up")
	checkAll(t, r, n, homeTCP)
	after, _ := os.ReadFile(filepath.Join(r.dir, "calls"))
	delta := strings.TrimPrefix(string(after), string(before))
	if !strings.Contains(delta, "iptables-restore --noflush") || strings.Contains(delta, " -F ") || strings.Contains(delta, " -D ") {
		t.Errorf("a fence reload is not one transaction with the jumps kept:\n%s", delta)
	}

	// Stop: the peer unit stops first (peers and admission gone), then the
	// fence unit closes the fence: DROP alone, every jump kept.
	n = len(r.snapshots())
	r.must("peer-down")
	r.must("fence-closed")
	snaps = checkAll(t, r, n, homeTCP)
	last = snaps[len(snaps)-1]
	if len(last.peers) != 0 || len(last.rules["CHOIR-TUNNEL-UDP"]) != 0 {
		t.Errorf("after stop: peers %v udp %v", last.peers, last.rules["CHOIR-TUNNEL-UDP"])
	}
	if fmt.Sprint(last.rules["CHOIR-TUNNEL-IN"]) != "[-j DROP]" {
		t.Errorf("a stopped fence is not DROP alone: %v", last.rules["CHOIR-TUNNEL-IN"])
	}
	if !has(last.rules["INPUT"], "-i wg-test") || !has(last.rules["FORWARD"], "-o wg-test") {
		t.Errorf("a stopped fence lost its jumps: %v %v", last.rules["INPUT"], last.rules["FORWARD"])
	}

	// A restart: start again from the closed fence.
	n = len(r.snapshots())
	r.must("fence-up")
	r.must("peer-up")
	snaps = checkAll(t, r, n, homeTCP)
	if fmt.Sprint(snaps[len(snaps)-1].peers) != "[NEWKEY=]" {
		t.Errorf("restart: peers %v", snaps[len(snaps)-1].peers)
	}

	// A failed start: the files now name an endpoint that cannot be parsed.
	n = len(r.snapshots())
	r.peerFiles("NEWKEY=", "300.1.1.1:51871")
	if out, err := r.run("peer-up"); err == nil {
		t.Fatalf("a bad endpoint was accepted:\n%s", out)
	}
	snaps = checkAll(t, r, n, homeTCP)
	last = snaps[len(snaps)-1]
	if len(last.peers) != 0 || len(last.rules["CHOIR-TUNNEL-UDP"]) != 0 || !has(last.rules["INPUT"], "-i wg-test") {
		t.Errorf("a failed start left the tunnel open or unfenced: peers %v udp %v", last.peers, last.rules["CHOIR-TUNNEL-UDP"])
	}

	// De-enrolment: the files go.
	n = len(r.snapshots())
	r.peerFiles("", "")
	r.must("peer-up")
	snaps = checkAll(t, r, n, homeTCP)
	last = snaps[len(snaps)-1]
	if len(last.peers) != 0 || has(last.rules["INPUT"], "CHOIR-TUNNEL-UDP") {
		t.Errorf("de-enrolling left a peer or a UDP admission: %v", last)
	}

	// Rollback by hand: jumps go before their chains (instant by instant).
	n = len(r.snapshots())
	r.peerFiles("NEWKEY=", "192.0.2.77:51871")
	r.must("peer-up")
	r.must("teardown")
	snaps = checkAll(t, r, n, homeTCP)
	last = snaps[len(snaps)-1]
	if len(last.peers) != 0 || len(last.rules["INPUT"])+len(last.rules["FORWARD"]) != 0 || last.chain["CHOIR-TUNNEL-IN"] || last.chain["CHOIR-TUNNEL-UDP"] {
		t.Errorf("teardown left something: %v", last)
	}
}

func TestSiteChainAcceptsNoNewTCPFromTheTunnelAndBadEndpointsAreRefused(t *testing.T) {
	r := newRulesRig(t, "", "iptables")
	r.peerFiles("PEERKEY=", "192.0.2.1:51871")
	r.must("fence-up")
	r.must("peer-up")
	snaps := checkAll(t, r, 0, "")
	for _, s := range snaps {
		for _, x := range s.rules["CHOIR-TUNNEL-IN"] {
			if strings.Contains(x, "-p tcp") {
				t.Fatalf("a site accepts TCP from the tunnel: %v", s.rules["CHOIR-TUNNEL-IN"])
			}
		}
	}
	for _, ep := range []string{"example.org:51871", "[2001:db8::1]:51871", "192.0.2.1", "1.2.3:4", "300.1.1.1:51871", "192.0.2.1:0", "192.0.2.1:70000", "192.0.2.1:51871:1", "999.999.999.999:51871"} {
		r2 := newRulesRig(t, "", "iptables")
		r2.must("fence-up")
		r2.peerFiles("PEERKEY=", ep)
		if _, err := r2.run("peer-up"); err == nil {
			t.Errorf("endpoint %q accepted", ep)
		}
		checkAll(t, r2, 0, "")
		if p, _ := os.ReadFile(filepath.Join(r2.dir, "peers")); strings.TrimSpace(string(p)) != "" {
			t.Errorf("endpoint %q: a peer was configured", ep)
		}
	}
}

func TestTheFenceIsAtLeastAsClosedBeforeTheFirstPeer(t *testing.T) {
	// The very first instants after fence-up: chain complete before the jump.
	r := newRulesRig(t, "18082,18083,18084,18086,18087", "iptables")
	r.must("fence-up")
	snaps := checkAll(t, r, 0, homeTCP)
	var firstJump = -1
	for i, s := range snaps {
		if has(s.rules["INPUT"], "-j CHOIR-TUNNEL-IN") {
			firstJump = i
			break
		}
	}
	if firstJump < 1 || len(snaps[firstJump].rules["CHOIR-TUNNEL-IN"]) == 0 {
		t.Fatalf("the first INPUT jump at instant %d is ahead of its chain", firstJump)
	}
	if !strings.Contains(snaps[0].label, "iptables-restore") {
		t.Errorf("the chain was not made in one transaction first: %s", snaps[0].label)
	}
}

func TestRulesOnAnNftablesHostTouchOnlyThePeer(t *testing.T) {
	r := newRulesRig(t, "", "none")
	r.peerFiles("PEERKEY=", "192.0.2.1:51871")
	for _, c := range []string{"fence-up", "peer-up", "peer-down", "fence-closed"} {
		r.must(c)
	}
	calls, _ := os.ReadFile(filepath.Join(r.dir, "calls"))
	if strings.Contains(string(calls), "iptables") {
		t.Errorf("an nftables host's rules called iptables:\n%s", calls)
	}
	if !strings.Contains(string(calls), "wg set wg-test peer PEERKEY= allowed-ips 10.66.0.2/32 endpoint 192.0.2.1:51871") && !strings.Contains(string(calls), "allowed-ips 10.66.0.1/32 endpoint 192.0.2.1:51871") {
		t.Errorf("the peer was not configured:\n%s", calls)
	}
	// The peer is gone at the end, and was gone before the files were read again.
	snaps := r.snapshots()
	if len(snaps[len(snaps)-1].peers) != 0 {
		t.Errorf("a peer is left after peer-down")
	}
}

func TestNoPeerFilesLeavesTheTunnelClosed(t *testing.T) {
	r := newRulesRig(t, "18082,18083,18084,18086,18087", "iptables")
	r.must("fence-up")
	out := r.must("peer-up")
	if !strings.Contains(out, "the tunnel stays closed") {
		t.Errorf("no clear message:\n%s", out)
	}
	for i, s := range checkAll(t, r, 0, homeTCP) {
		if len(s.peers) != 0 || has(s.rules["INPUT"], "CHOIR-TUNNEL-UDP") {
			t.Errorf("instant %d: open with no peer enrolled", i)
		}
	}
	_ = sort.Strings
}
