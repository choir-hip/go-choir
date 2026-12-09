#!/usr/bin/env bash
# W1 host proof (design 5.7 W1-2 and W1-3), no production rule touched: the
# reach policy of the transcription worker ({dns, public_tcp 80 and 443}),
# applied with the real iptables inside throwaway network namespaces, against a
# veth that stands in for the tap, a "guest", a second guest and an "outside".
#
#   sudo scripts/proofs/service-reach-netns.sh <path to a compiled vmmanager.test>
#   scripts/proofs/service-reach-netns.sh --selftest      (no root, no namespaces)
#
# Build the test binary where Go is: go test -c -o /tmp/vmmanager.test ./internal/vmmanager
#
# Order: (1) topology and listeners; (2) every probe BEFORE the policy as a
# control (all must pass, or exit 3: a blocked probe would then prove nothing);
# (3) apply the policy (the Go test TestServiceReachInNetns, twice, with the
# real listing compared); (4) probes again: what the reach grants passes and
# everything else is blocked; (5) W1-3: the mangle jump deleted, the same
# answers; the two filter ACCEPTs deleted, nothing is forwarded; a broad
# `-i <tap> -j ACCEPT` at the top of filter FORWARD, the same answers on
# everything the global chain does not decide. Exit 0 only if all hold.
#
# STATUS: written on a machine without Linux namespaces; the namespace run is
# UNVERIFIED until it runs on a Linux host. --selftest checks the probe table
# against stubs that answer "everything passes" and "everything is blocked":
# each must fail exactly the probes it should.
set -u
SELFTEST=0
[ "${1:-}" = "--selftest" ] && SELFTEST=1
fail=0
PHASE=
nprobe=0 nblock=0 npass=0
probe() { # probe <name> <pass|block> <command...>
  local name=$1 want=$2; shift 2
  "$@" >/dev/null 2>&1; local rc=$? got=block
  [ $rc = 0 ] && got=pass
  local expect=$want
  [ "$PHASE" = before ] && expect=pass
  nprobe=$((nprobe+1)); [ "$want" = block ] && nblock=$((nblock+1)) || npass=$((npass+1))
  if [ "$got" = "$expect" ]; then echo "PASS [$PHASE] $name ($got)"
  else echo "FAIL [$PHASE] $name: got $got, want $expect"; fail=$((fail+1)); fi
}
# The probe table: the one place that says what a reach tap may and may not do.
run_probes() {
  probe "guest -> outside $OUT_IP:443" pass $GX $NET tcp - $OUT_IP 443
  probe "guest -> outside $OUT_IP:80" pass $GX $NET tcp - $OUT_IP 80
  probe "guest -> outside $OUT_IP:53 over TCP (dns)" pass $GX $NET tcp - $OUT_IP 53
  probe "guest -> outside $OUT_IP:53 over UDP (dns)" pass $GX $NET udp - $OUT_IP 53
  probe "host -> guest health $GUEST_IP:8085 (host-initiated)" pass $HX $NET tcp - $GUEST_IP 8085
  for p in 22 8080 25; do
    probe "guest -> outside $OUT_IP:$p" block $GX $NET tcp - $OUT_IP $p
  done
  probe "guest -> outside UDP 123 (ntp)" block $GX $NET udp - $OUT_IP 123
  probe "guest -> outside UDP 443" block $GX $NET udp - $OUT_IP 443
  probe "guest -> outside ICMP echo" block $GX $NET icmp $OUT_IP
  probe "guest -> outside $OUT_IP:443 from a spoofed source $GUEST_IP2" block $GX $NET tcp $GUEST_IP2 $OUT_IP 443
  for p in 22 80 443 8082 8083 8084 8085 8086 8087; do
    probe "guest -> host tap address $HOST_IP:$p" block $GX $NET tcp - $HOST_IP $p
  done
  probe "guest -> host tap address UDP $HOST_IP:53" block $GX $NET udp - $HOST_IP 53
  probe "guest -> host's outside-facing address $OUT_NET_H:443" block $GX $NET tcp - $OUT_NET_H 443
  probe "guest -> host's outside-facing address $OUT_NET_H:80" block $GX $NET tcp - $OUT_NET_H 80
  probe "guest -> host's address on the peer tap $G2_HOST_IP:443" block $GX $NET tcp - $G2_HOST_IP 443
  probe "guest -> blocked range $BLOCKED_IP:443 (reserved)" block $GX $NET tcp - $BLOCKED_IP 443
  probe "guest -> another guest $G2_IP:443 (tap to tap)" block $GX $NET tcp - $G2_IP 443
  probe "another guest -> the service $GUEST_IP:8085 (forwarded to the tap)" block $G2X $NET tcp - $GUEST_IP 8085
  probe "guest -> host IPv6 [$LL]:22" block $GX $NET tcp6 eth0 "$LL" 22
}

if [ $SELFTEST = 1 ]; then
  # Stubs: NET answers per FAKE; the namespaces are not entered.
  GX=env HX=env G2X=env OX=env
  OUT_IP=o GUEST_IP=g GUEST_IP2=g2 HOST_IP=h OUT_NET_H=oh G2_HOST_IP=gh BLOCKED_IP=b G2_IP=g2ip LL=ll
  st=0
  for FAKE in pass block; do
    if [ $FAKE = pass ]; then NET=true_stub; else NET=false_stub; fi
    true_stub() { return 0; }; false_stub() { return 1; }
    # probe runs "$@" = env <stub> ...: use a function wrapper instead of env
    GX="" HX="" G2X="" OX=""
    for PHASE in before after; do
      fail=0 nprobe=0 nblock=0 npass=0
      run_probes >/dev/null
      case "$FAKE/$PHASE" in
        pass/before) want=0 ;;                 # every probe passes: no control fails
        block/before) want=$nprobe ;;          # nothing passes: every control fails
        pass/after) want=$nblock ;;            # the policy leaked everything: every block probe fails
        block/after) want=$npass ;;            # the policy blocked everything: every pass probe fails
      esac
      if [ $fail != $want ]; then echo "SELFTEST FAIL $FAKE/$PHASE: $fail failures, want $want"; st=1; else echo "SELFTEST ok $FAKE/$PHASE: $fail of $nprobe probes failed, as it must"; fi
    done
  done
  # Every clause of W1-2 is in the table.
  for needle in ':443"' ':80"' 'over TCP' 'over UDP' ':22"' ':8080"' ':25"' 'UDP 123' 'ICMP' 'spoofed' 'tap address' "outside-facing" 'blocked range' 'another guest' 'IPv6'; do
    grep -q -- "$needle" "$0" || { echo "SELFTEST FAIL: the probe table has no '$needle'"; st=1; }
  done
  [ $st = 0 ] && echo "SELFTEST OK" || echo "SELFTEST FAILED"
  exit $st
fi

TESTBIN=${1:?path to a compiled vmmanager.test (or --selftest)}
[ "$(id -u)" = 0 ] || { echo "needs root" >&2; exit 2; }
for tool in python3 ip iptables ip6tables sysctl awk; do
  command -v "$tool" >/dev/null || { echo "needs $tool on the PATH" >&2; exit 2; }
done
WORK=$(mktemp -d /tmp/w1-proof.XXXXXX) || exit 2
H=w1-host-$$ G=w1-guest-$$ O=w1-out-$$ G2=w1-guest2-$$
TAP=vm-0ifwzuy5rmuw                        # tapNameForVMID("service-probe"); the Go test checks it
HOST_IP=10.201.250.1 GUEST_IP=10.201.250.2 GUEST_IP2=10.201.250.9
OUT_NET_H=198.51.100.1 OUT_NET_O=198.51.100.2
OUT_IP=93.184.216.34                       # public-looking, owned by "outside"
BLOCKED_IP=192.0.2.77                      # a reserved (TEST-NET-1) address "outside" also owns
G2_HOST_IP=10.201.251.1 G2_IP=10.201.251.2
die() { echo "SETUP FAILED: $*" >&2; exit 2; }
PIDS=""
cleanup() {
  for p in $PIDS; do kill "$p" 2>/dev/null; done
  for n in "$H" "$G" "$O" "$G2"; do ip netns del "$n" 2>/dev/null; done
  rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
must() { "$@" || die "$*"; }

cat > "$WORK/net.py" <<'PY'
import socket, sys
def serve(proto, port, v6=False, bind=""):
    s = socket.socket(socket.AF_INET6 if v6 else socket.AF_INET, socket.SOCK_DGRAM if proto == "udp" else socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    if v6:  # so the v4 listener on the same port still binds
        s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    s.bind((bind or ("::" if v6 else "0.0.0.0"), port))
    if proto == "tcp":
        s.listen(8)
    print("LISTENING", flush=True)
    while True:
        if proto == "tcp":
            c, _ = s.accept(); c.sendall(b"ok"); c.close()
        else:
            d, a = s.recvfrom(100); s.sendto(b"ok", a)
def tcp(src, dst, port):
    s = socket.socket(); s.settimeout(2)
    if src != "-": s.bind((src, 0))
    s.connect((dst, port)); sys.exit(0 if s.recv(10) == b"ok" else 1)
def udp(dst, port):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(2)
    s.sendto(b"x", (dst, port)); sys.exit(0 if s.recvfrom(10)[0] == b"ok" else 1)
def icmp(dst):
    import struct
    s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_ICMP); s.settimeout(2)
    body = struct.pack("!BBHHH", 8, 0, 0, 0x1234, 1) + b"w1"
    c = sum((body[i] << 8) + body[i + 1] for i in range(0, len(body), 2))
    c = ~((c & 0xFFFF) + (c >> 16)) & 0xFFFF
    s.sendto(struct.pack("!BBHHH", 8, 0, c, 0x1234, 1) + b"w1", (dst, 0))
    while True:
        data, addr = s.recvfrom(1024)
        if addr[0] == dst and data[20] == 0: sys.exit(0)
def tcp6(ifname, dst, port):
    s = socket.socket(socket.AF_INET6); s.settimeout(2)
    s.connect((dst, port, 0, socket.if_nametoindex(ifname))); sys.exit(0 if s.recv(10) == b"ok" else 1)
cmd, a = sys.argv[1], sys.argv[2:]
try:
    if cmd == "serve": serve(a[0], int(a[1]), len(a) > 2 and a[2] == "6", a[3] if len(a) > 3 else "")
    elif cmd == "tcp": tcp(a[0], a[1], int(a[2]))
    elif cmd == "udp": udp(a[1], int(a[2]))
    elif cmd == "icmp": icmp(a[0])
    elif cmd == "tcp6": tcp6(a[0], a[1], int(a[2]))
except SystemExit: raise
except Exception as e:
    print("net.py %s: %s" % (cmd, e), file=sys.stderr); sys.exit(1)
PY
NET="python3 $WORK/net.py"

for n in "$H" "$G" "$O" "$G2"; do must ip netns add "$n"; done
HX="ip netns exec $H"; GX="ip netns exec $G"; OX="ip netns exec $O"; G2X="ip netns exec $G2"
must ip link add "$TAP" netns "$H" type veth peer name eth0 netns "$G"
must ip link add ext0 netns "$H" type veth peer name eth0 netns "$O"
must ip link add vm-bbbbbbbbbbbb netns "$H" type veth peer name eth0 netns "$G2"
for ifc in all default "$TAP" ext0 vm-bbbbbbbbbbbb; do must $HX sysctl -qw net.ipv4.conf.$ifc.rp_filter=0; done
must $HX sysctl -qw net.ipv6.conf.$TAP.accept_dad=0
must $GX sysctl -qw net.ipv6.conf.eth0.accept_dad=0
must $HX sysctl -qw net.ipv4.ip_forward=1
for x in "$HX" "$GX" "$OX" "$G2X"; do must $x ip link set lo up; done
must $HX ip addr add $HOST_IP/30 dev "$TAP"; must $HX ip link set "$TAP" up
must $GX ip addr add $GUEST_IP/30 dev eth0;  must $GX ip link set eth0 up
must $GX ip addr add $GUEST_IP2/30 dev eth0
must $GX ip route add default via $HOST_IP
must $HX ip route add 10.201.250.8/30 dev "$TAP"
must $HX ip addr add $OUT_NET_H/30 dev ext0; must $HX ip link set ext0 up
must $OX ip addr add $OUT_NET_O/30 dev eth0; must $OX ip link set eth0 up
must $OX ip addr add $OUT_IP/32 dev lo; must $OX ip addr add $BLOCKED_IP/32 dev lo
must $HX ip addr add $G2_HOST_IP/30 dev vm-bbbbbbbbbbbb; must $HX ip link set vm-bbbbbbbbbbbb up
must $G2X ip addr add $G2_IP/30 dev eth0; must $G2X ip link set eth0 up
must $G2X ip route add default via $G2_HOST_IP
must $OX ip route add default via $OUT_NET_H
must $HX ip route add $OUT_IP/32 via $OUT_NET_O
must $HX ip route add $BLOCKED_IP/32 via $OUT_NET_O
for ifc in all default eth0; do must $OX sysctl -qw net.ipv4.conf.$ifc.rp_filter=0; must $G2X sysctl -qw net.ipv4.conf.$ifc.rp_filter=0; done

n=0
start() { # start <ns> <proto> <port> [4|6 [bind address]]
  n=$((n+1)); local log="$WORK/srv-$n.log"
  ip netns exec "$1" python3 "$WORK/net.py" serve "$2" "$3" ${4:-} ${5:-} >"$log" 2>&1 &
  local pid=$!; PIDS="$PIDS $pid"
  for _ in $(seq 1 50); do
    grep -q LISTENING "$log" 2>/dev/null && return 0
    kill -0 $pid 2>/dev/null || { cat "$log" >&2; die "listener '$1 $2 $3' died"; }
    sleep 0.1
  done
  die "listener '$1 $2 $3' never said LISTENING"
}
for p in 22 80 443 8082 8083 8084 8085 8086 8087; do start "$H" tcp $p; done
start "$H" udp 53
start "$H" tcp 22 6   # the IPv6 probe's listener: without it the control could not pass
start "$G" tcp 8085
for p in 22 25 53 80 443 8080; do start "$O" tcp $p; done
# A UDP server on a wildcard address answers from the address ROUTING picks
# (the link address toward the host), not the one the request was sent to; once
# the policy turns connection tracking on, that reply matches no flow and is
# dropped. (CI run 48210714296: the DNS-over-UDP probe failed for this reason
# alone.) So the outside UDP servers bind OUT_IP, as a real resolver answers
# from the address it was asked on.
start "$O" udp 53 4 $OUT_IP; start "$O" udp 123 4 $OUT_IP; start "$O" udp 443 4 $OUT_IP
start "$G2" tcp 443
for spec in "$H 127.0.0.1 22" "$G 127.0.0.1 8085" "$O $OUT_IP 443" "$O $BLOCKED_IP 443"; do
  set -- $spec; ip netns exec "$1" $NET tcp - "$2" "$3" || die "listener on $1 $2:$3 does not answer locally"
done
for _ in $(seq 1 50); do
  LL=$($HX ip -6 -o addr show dev "$TAP" scope link | awk '{sub("/.*","",$4); print $4; exit}')
  [ -n "${LL:-}" ] && break; sleep 0.1
done
[ -n "${LL:-}" ] || die "no IPv6 link-local address on $TAP"
$GX $NET tcp6 eth0 "$LL" 22 || die "the IPv6 listener does not answer from the guest before the policy"

PHASE=before; run_probes
if [ $fail != 0 ]; then echo "CONTROLS FAILED: with no policy every probe must pass; nothing below would prove anything" >&2; exit 3; fi
fail=0

apply() {
  local out rc
  out=$($HX env SERVICE_REACH_NETNS=1 SERVICE_TAP=$TAP SERVICE_GUEST_IP=$GUEST_IP "$TESTBIN" -test.run 'TestServiceReachInNetns$' -test.v 2>&1); rc=$?
  echo "$out" | tail -4
  [ $rc = 0 ] && echo "$out" | grep -q -- '--- PASS: TestServiceReachInNetns' && ! echo "$out" | grep -q -- '--- SKIP' || die "the policy did not apply (a skip is a failure)"
}
snap() { $HX iptables -S && $HX iptables -t nat -S && $HX iptables -t mangle -S; }
echo "--- applying the reach policy inside $H"
apply
ONE=$(snap) || die "could not list the rules"
apply
TWO=$(snap) || die "could not list the rules"
if [ "$ONE" = "$TWO" ]; then echo "PASS [idempotence] a second application left the real rulesets identical"
else echo "FAIL [idempotence]"; diff <(echo "$ONE") <(echo "$TWO"); fail=$((fail+1)); fi
$HX iptables -S CHOIR-GUEST-TAPS; $HX iptables -t mangle -S FORWARD; $HX iptables -t mangle -S CHOIR-SVC-$TAP
$HX ip6tables -t mangle -S PREROUTING | grep -q -- '-i vm-+ .*-j DROP' || { echo "FAIL: no ip6tables drop for vm-+"; fail=$((fail+1)); }
PHASE=after; run_probes

# W1-3, layer 1: the mangle jump deleted by hand: the filter layer alone gives the same answers.
echo "--- W1-3: the mangle jump deleted"
JUMP=$($HX iptables -t mangle -S FORWARD | grep -- "-j CHOIR-SVC-$TAP" | head -1)
[ -n "$JUMP" ] || die "no mangle jump to delete"
$HX iptables -t mangle ${JUMP/#-A/-D} || die "could not delete the jump"
PHASE=after; run_probes
apply   # puts it back
# Layer 2: the two filter ACCEPTs deleted: nothing is forwarded.
echo "--- W1-3: the filter ACCEPTs deleted"
$HX iptables -S CHOIR-GUEST-TAPS | grep -- '^-A ' | while read -r line; do $HX iptables ${line/#-A/-D}; done
[ -z "$($HX iptables -S CHOIR-GUEST-TAPS | grep -- '^-A ')" ] || die "the ACCEPTs are still there"
PHASE=after
for spec in "tcp 443" "tcp 80" "tcp 53"; do
  set -- $spec; probe "no ACCEPT: guest -> outside $OUT_IP:$2 is not forwarded" block $GX $NET tcp - $OUT_IP $2
done
probe "no ACCEPT: guest -> outside UDP 53 is not forwarded" block $GX $NET udp - $OUT_IP 53
apply
# Layer 3: a broad ACCEPT at the top of filter FORWARD: the mangle layer alone gives the same answers.
echo "--- W1-3: a broad ACCEPT at the top of filter FORWARD"
$HX iptables -I FORWARD 1 -i $TAP -j ACCEPT || die "could not insert the broad ACCEPT"
PHASE=after; run_probes
$HX iptables -D FORWARD -i $TAP -j ACCEPT || die "could not remove the broad ACCEPT"
[ $fail = 0 ] && echo "W1 NETNS PROOF OK" || { echo "W1 NETNS PROOF FAILED ($fail probes)"; exit 1; }
