#!/usr/bin/env bash
# S3b host proof, no production rule touched: the service tap policy, applied
# with the real iptables inside a throwaway network namespace, against a real
# veth that stands in for the tap, a "guest" namespace behind it and an
# "outside" namespace beyond the host side.
#
#   sudo scripts/proofs/service-tap-netns.sh <path to a compiled vmmanager.test>
#
# Build the test binary where Go is:
#   go test -c -o /tmp/vmmanager.test ./internal/vmmanager
#
# Note: the "tap" is a veth (a real tap needs a VMM to attach to it); the rules match on the interface name, which is all they use.
#
# Needs root, `ip`, `iptables`, `ip6tables`, `sysctl`, `awk` and `python3`.
# Everything it makes lives in three namespaces (s3b-host-$$, s3b-guest-$$,
# s3b-out-$$) and is deleted on exit; it never runs `iptables` outside them
# (the Go test refuses to run in the host's own namespace).
#
# Order: (1) build the topology and start listeners, failing at once and
# loudly if any step or listener fails; (2) run every probe BEFORE the policy
# as a control: all of them must succeed, or the script stops (exit 3), because
# a blocked probe would then prove nothing; (3) apply the policy; (4) run the
# probes again: the host-initiated health connection must still succeed and
# every guest-initiated one must fail. Exit 0 only if all hold.
#
# Each assertion of the forged-conntrack experiment can fail for its own reason
# (mutations, by what removing the line makes fail; the Python was checked
# locally for syntax and packet construction only, the namespaces run on a host):
#   - delete the forged-frame send in attack() (step 2): the host-side watcher
#     counts 0 frames, "arrived on the tap exactly once" FAILS in every case;
#   - delete the ACK or the final SYN (steps 3 and 4): step 4 is the only SYN
#     whose answer counts (earlier answers are drained), so the no-rules control
#     and the planted-entry control FAIL ("got block, want pass");
#   - make the policy accept NEW from the guest (drop rule 2): the real case
#     FAILS ("got pass, want block");
#   - move the anti-spoof drop after conntrack confirmation is not a mutation
#     of this script but of the kernel path: the "absent" check would then find
#     an entry and FAIL;
#   - skip the planted entry: the control FAILS (not answered), so a probe that
#     cannot succeed is caught; skip the table read: ct_has stops the proof.
#
set -u
TESTBIN=${1:?path to a compiled vmmanager.test}
[ "$(id -u)" = 0 ] || { echo "needs root" >&2; exit 2; }
for tool in python3 ip iptables ip6tables sysctl awk; do
  command -v "$tool" >/dev/null || { echo "needs $tool on the PATH (on NixOS: nix-shell -p python3 iproute2 iptables gawk procps)" >&2; exit 2; }
done
WORK=$(mktemp -d /tmp/s3b-proof.XXXXXX) || exit 2
H=s3b-host-$$ G=s3b-guest-$$ O=s3b-out-$$ G2=s3b-guest2-$$
TAP=vm-0ifwzuy5rmuw                        # tapNameForVMID("service-probe"); the Go test checks it
HOST_IP=10.201.250.1 GUEST_IP=10.201.250.2 GUEST_IP2=10.201.250.9
OUT_NET_H=198.51.100.1 OUT_NET_O=198.51.100.2   # the veth between host and "outside"
OUT_IP=93.184.216.34                      # a public-looking address owned by "outside" (not in the egress policy's blocked ranges)
fail=0
die() { echo "SETUP FAILED: $*" >&2; exit 2; }
cleanup() {
  kill $(jobs -p) 2>/dev/null
  for n in "$H" "$G" "$O" "$G2"; do ip netns del "$n" 2>/dev/null; done
  rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT TERM # so cleanup runs on a signal too
must() { "$@" || die "$*"; }

cat > "$WORK/net.py" <<'PY'
import socket, sys

def serve(fam, proto, port):
    v6 = fam == "6"
    s = socket.socket(socket.AF_INET6 if v6 else socket.AF_INET,
                      socket.SOCK_DGRAM if proto == "udp" else socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    if v6:  # a v6 listener must not collide with the v4 one on the same port
        s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    s.bind(("::" if v6 else "0.0.0.0", port))
    if proto == "tcp":
        s.listen(8)
    print("LISTENING", flush=True)
    while True:
        if proto == "tcp":
            c, _ = s.accept()
            c.sendall(b"ok")
            c.close()
        else:
            d, a = s.recvfrom(100)
            s.sendto(b"ok", a)

def tcp(src, dst, port):
    s = socket.socket()
    s.settimeout(2)
    if src != "-":
        s.bind((src, 0))
    s.connect((dst, port))
    sys.exit(0 if s.recv(10) == b"ok" else 1)

def udp(src, dst, port):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(2)
    s.sendto(b"x", (dst, port))
    sys.exit(0 if s.recvfrom(10)[0] == b"ok" else 1)

def icmp(dst):
    import struct
    s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_ICMP)
    s.settimeout(2)
    body = struct.pack("!BBHHH", 8, 0, 0, 0x1234, 1) + b"s3b"
    csum = 0
    for i in range(0, len(body) - 1, 2):
        csum += (body[i] << 8) + body[i + 1]
    if len(body) % 2:
        csum += body[-1] << 8
    csum = ~((csum & 0xFFFF) + (csum >> 16)) & 0xFFFF
    body = struct.pack("!BBHHH", 8, 0, csum, 0x1234, 1) + b"s3b"
    s.sendto(body, (dst, 0))
    while True:
        data, addr = s.recvfrom(1024)
        if addr[0] == dst and data[20] == 0:  # an echo reply from the target
            sys.exit(0)

def tcp6(ifname, dst, port):
    s = socket.socket(socket.AF_INET6)
    s.settimeout(2)
    s.connect((dst, port, 0, socket.if_nametoindex(ifname)))
    sys.exit(0 if s.recv(10) == b"ok" else 1)

def csum16(b):
    if len(b) % 2:
        b += b"\0"
    t = sum((b[i] << 8) + b[i + 1] for i in range(0, len(b), 2))
    t = (t & 0xFFFF) + (t >> 16)
    t = (t & 0xFFFF) + (t >> 16)
    return ~t & 0xFFFF

def tcp_packet(src, dst, sport, dport, seq, ack, flags):
    import struct
    tcp = struct.pack("!HHLLBBHHH", sport, dport, seq, ack, 5 << 4, flags, 8192, 0, 0)
    pseudo = socket.inet_aton(src) + socket.inet_aton(dst) + struct.pack("!BBH", 0, 6, len(tcp))
    tcp = tcp[:16] + struct.pack("!H", csum16(pseudo + tcp)) + tcp[18:]
    ip = struct.pack("!BBHHHBBH4s4s", 0x45, 0, 20 + len(tcp), 0x4242, 0, 64, 6, 0,
                     socket.inet_aton(src), socket.inet_aton(dst))
    ip = ip[:10] + struct.pack("!H", csum16(ip)) + ip[12:]
    return ip + tcp

def attack(guest, host, port, hport):
    # Seat 2's claim: a guest forges an ESTABLISHED conntrack entry and so
    # reaches any host port. The whole forged sequence: a SYN from the guest's
    # health source port to a host port, a crafted SYN+ACK from the host's
    # address sent out the tap, the ACK that completes the handshake, and the SYN
    # again. Exit 0 = it worked: the host answered with a SYN-ACK to the guest's
    # source port (seen on a packet socket, never one of the guest's own frames).
    # Exit 1 = the host never answered. Any setup failure exits 3, loudly: it is
    # never read as "blocked".
    import struct, time
    try:
        raw = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_RAW)
        raw.setsockopt(socket.IPPROTO_IP, socket.IP_HDRINCL, 1)
        sniff = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(3))
        sniff.bind(("eth0", 0))
        sniff.settimeout(0.2)
        mac = bytes(int(x, 16) for x in open("/sys/class/net/eth0/address").read().strip().split(":"))
    except Exception as e:
        print("attack setup failed: %s" % e, file=sys.stderr)
        sys.exit(3)
    syn = tcp_packet(guest, host, hport, port, 1000, 0, 0x02)
    forged_synack = tcp_packet(host, guest, port, hport, 5000, 1001, 0x12)
    ack = tcp_packet(guest, host, hport, port, 1001, 5001, 0x10)
    # The forged reply is addressed to the guest itself, so the guest's own
    # routing would deliver it locally: it is sent as an Ethernet frame, out
    # of eth0 to the broadcast address, which the tap's peer accepts and routes.
    frame = b"\xff" * 6 + mac + b"\x08\x00" + forged_synack
    try:
        raw.sendto(syn, (host, 0))          # 1: the SYN (creates the entry if the host takes it)
        time.sleep(0.2)
        sniff.send(frame)                   # 2: the forged SYN+ACK from the host's address
        time.sleep(0.2)
        raw.sendto(ack, (host, 0))          # 3: the ACK that completes the handshake
        time.sleep(0.5)
        while True:                         # whatever answered steps 1-3 does not count
            try:
                sniff.recvfrom(2048)
            except socket.timeout:
                break
        raw.sendto(syn, (host, 0))          # 4: the SYN on the now-"established" flow: only an answer to THIS counts
    except Exception as e:
        print("attack send failed: %s" % e, file=sys.stderr)
        sys.exit(3)
    won = False
    end = time.time() + 1.5
    while time.time() < end and not won:
        try:
            data, meta = sniff.recvfrom(2048)
        except socket.timeout:
            continue
        if meta[2] == socket.PACKET_OUTGOING:
            continue  # the guest's own frames, the forged reply among them
        if len(data) < 54 or data[12:14] != b"\x08\x00":
            continue
        ihl = (data[14] & 0xF) * 4
        t = data[14 + ihl:]
        if data[14 + 9] == 6 and socket.inet_ntoa(data[26:30]) == host and socket.inet_ntoa(data[30:34]) == guest:
            sp, dp = struct.unpack("!HH", t[:4])
            if sp == port and dp == hport and (t[13] & 0x12) == 0x12:
                won = True
    sys.exit(0 if won else 1)

def watch(iface, host, guest, port, hport, seconds, ready, out):
    # Run in the HOST namespace: count the frames that ARRIVE on the tap from
    # the host's own address to the guest's, SYN+ACK, from port to hport. The
    # host never sends those out of its own stack to the tap with this source
    # (its own SYN-ACKs are outgoing and skipped), so every one counted is a
    # frame the guest injected.
    import struct, time
    try:
        sniff = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(3))
        sniff.bind((iface, 0))
        sniff.settimeout(0.2)
        open(ready, "w").write("ready\n")
    except Exception as e:
        print("watch setup failed: %s" % e, file=sys.stderr)
        sys.exit(3)
    n = 0
    end = time.time() + seconds
    while time.time() < end:
        try:
            data, meta = sniff.recvfrom(2048)
        except socket.timeout:
            continue
        if meta[2] == socket.PACKET_OUTGOING or len(data) < 54 or data[12:14] != b"\x08\x00":
            continue
        ihl = (data[14] & 0xF) * 4
        t = data[14 + ihl:]
        if data[14 + 9] == 6 and socket.inet_ntoa(data[26:30]) == host and socket.inet_ntoa(data[30:34]) == guest:
            sp, dp = struct.unpack("!HH", t[:4])
            if sp == port and dp == hport and t[13] == 0x12:
                n += 1
    open(out, "w").write("%d\n" % n)
    sys.exit(0)

def udpb(port):
    # A DHCP-shaped broadcast: from 0.0.0.0:68-style source to 255.255.255.255.
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, b"eth0")
    s.settimeout(2)
    s.sendto(b"x", ("255.255.255.255", port))
    sys.exit(0 if s.recvfrom(10)[0] == b"ok" else 1)

cmd, args = sys.argv[1], sys.argv[2:]
try:
    if cmd == "serve":
        serve(args[0], args[1], int(args[2]))
    elif cmd == "tcp":
        tcp(args[0], args[1], int(args[2]))
    elif cmd == "udp":
        udp(args[0], args[1], int(args[2]))
    elif cmd == "icmp":
        icmp(args[0])
    elif cmd == "watch":
        watch(args[0], args[1], args[2], int(args[3]), int(args[4]), float(args[5]), args[6], args[7])
    elif cmd == "udpb":
        udpb(int(args[0]))
    elif cmd == "attack":
        attack(args[0], args[1], int(args[2]), int(args[3]))
    elif cmd == "tcp6":
        tcp6(args[0], args[1], int(args[2]))
except SystemExit:
    raise
except Exception as e:
    print("net.py %s: %s" % (cmd, e), file=sys.stderr)
    sys.exit(1)
PY
NET="python3 $WORK/net.py"

# ---- topology -------------------------------------------------------------
for n in "$H" "$G" "$O" "$G2"; do must ip netns add "$n"; done
HX="ip netns exec $H"; GX="ip netns exec $G"; OX="ip netns exec $O"; G2X="ip netns exec $G2"
must ip link add "$TAP" netns "$H" type veth peer name eth0 netns "$G"
must ip link add ext0 netns "$H" type veth peer name eth0 netns "$O"
# A second guest behind a second "tap" of the host (a computer's, or another
# service's): tap to tap is what the policy must stop in both directions.
must ip link add vm-bbbbbbbbbbbb netns "$H" type veth peer name eth0 netns "$G2"
# No duplicate address detection and no reverse-path filtering: neither is
# under test, and either would make a control fail for a reason that is not
# the policy.
for ifc in all default "$TAP" ext0 vm-bbbbbbbbbbbb; do must $HX sysctl -qw net.ipv4.conf.$ifc.rp_filter=0; done
must $HX sysctl -qw net.ipv6.conf.$TAP.accept_dad=0
must $GX sysctl -qw net.ipv6.conf.eth0.accept_dad=0
must $HX sysctl -qw net.ipv4.ip_forward=1
for x in "$HX" "$GX" "$OX" "$G2X"; do must $x ip link set lo up; done
must $HX ip addr add $HOST_IP/30 dev "$TAP"; must $HX ip link set "$TAP" up
must $GX ip addr add $GUEST_IP/30 dev eth0;  must $GX ip link set eth0 up
must $GX ip addr add $GUEST_IP2/30 dev eth0           # a second source, for the spoof probe
must $GX ip route add default via $HOST_IP
must $HX ip route add 10.201.250.8/30 dev "$TAP"      # so replies to the second source return
must $HX ip addr add $OUT_NET_H/30 dev ext0; must $HX ip link set ext0 up
must $OX ip addr add $OUT_NET_O/30 dev eth0; must $OX ip link set eth0 up
must $OX ip addr add $OUT_IP/32 dev lo
G2_HOST_IP=10.201.251.1 G2_IP=10.201.251.2
must $HX ip addr add $G2_HOST_IP/30 dev vm-bbbbbbbbbbbb; must $HX ip link set vm-bbbbbbbbbbbb up
must $G2X ip addr add $G2_IP/30 dev eth0; must $G2X ip link set eth0 up
must $G2X ip route add default via $G2_HOST_IP
for ifc in all default eth0; do must $G2X sysctl -qw net.ipv4.conf.$ifc.rp_filter=0; done
must $OX ip route add default via $OUT_NET_H
must $HX ip route add $OUT_IP/32 via $OUT_NET_O
for ifc in all default eth0; do must $OX sysctl -qw net.ipv4.conf.$ifc.rp_filter=0; done

# ---- listeners: each must say LISTENING, or the script stops --------------
n=0
start() { # start <ns> <family> <proto> <port>
  n=$((n+1)); local log="$WORK/srv-$n.log"
  ip netns exec "$1" python3 "$WORK/net.py" serve "$2" "$3" "$4" >"$log" 2>&1 &
  local pid=$!
  for _ in $(seq 1 50); do
    grep -q LISTENING "$log" 2>/dev/null && return 0
    kill -0 $pid 2>/dev/null || { echo "listener '$1 $2 $3 $4' died:" >&2; cat "$log" >&2; die "listener"; }
    sleep 0.1
  done
  echo "listener '$1 $2 $3 $4' never said LISTENING:" >&2; cat "$log" >&2; die "listener"
}
# What the real host listens on, on the wildcard address (the policy must hold
# even where something is listening), a UDP responder on 53, the same port on
# v4 and v6 (distinct sockets), the guest's health listener, and one outside.
for p in 22 80 443 8082 8083 8084 8085 8086 8087; do start "$H" 4 tcp $p; done
start "$H" 6 tcp 22
start "$H" 4 udp 53
start "$H" 4 udp 67          # a DHCP-shaped responder, to show a broadcast is answered before the policy
start "$G" 4 tcp 8085
start "$O" 4 tcp 80
start "$G2" 4 tcp 8090      # the other guest
start "$G" 4 tcp 9999       # a guest port that is NOT the health port

# Prove the listeners answer where they live, so a later "blocked" cannot mean
# "nothing was there".
for spec in "$H 127.0.0.1 22" "$H 127.0.0.1 8082" "$G 127.0.0.1 8085" "$G 127.0.0.1 9999" "$G2 127.0.0.1 8090" "$O $OUT_IP 80"; do
  set -- $spec
  ip netns exec "$1" $NET tcp - "$2" "$3" || die "listener on $1 $2:$3 does not answer locally"
done
ip netns exec "$H" $NET udp - 127.0.0.1 53 || die "UDP responder does not answer locally"
for _ in $(seq 1 50); do
  LL=$($HX ip -6 -o addr show dev "$TAP" scope link | awk '{sub("/.*","",$4); print $4; exit}')
  [ -n "${LL:-}" ] && break; sleep 0.1
done
[ -n "${LL:-}" ] || die "no IPv6 link-local address on $TAP"

# ---- probes ----------------------------------------------------------------
PHASE=
probe() { # probe <name> <pass|block> <command...>: "block" is only expected AFTER the policy
  local name=$1 want=$2; shift 2
  "$@" >/dev/null 2>&1; local rc=$? got=block
  [ $rc = 0 ] && got=pass
  local expect=$want
  [ "$PHASE" = before ] && expect=pass
  if [ "$got" = "$expect" ]; then echo "PASS [$PHASE] $name ($got)"
  else echo "FAIL [$PHASE] $name: got $got, want $expect"; fail=1; fi
}
# ct_has <source port>: does the host namespace's conntrack table hold an
# entry of the forged flow? An unreadable table stops the proof (never "no").
ct_has() {
  local t
  t=$($HX cat /proc/net/nf_conntrack 2>/dev/null) || t=$($HX conntrack -L 2>/dev/null) || die "cannot read the conntrack table (no /proc/net/nf_conntrack, no conntrack tool)"
  echo "$t" | grep -Eq "src=$GUEST_IP dst=$HOST_IP sport=$1 dport=8084|src=$HOST_IP dst=$GUEST_IP sport=8084 dport=$1"
}
# attack_probe <name> <pass|block> <source port> <entry: present|absent|->:
# the forged sequence, with a watcher in the HOST namespace that counts the
# forged frame arriving on the tap (it must be exactly 1: the injection is
# proven in every case, so a "block" is not a frame that never left), and the
# conntrack table checked afterwards. Exit 3 (a setup failure) stops the proof.
# ct_show <source port>: on a failure, the host namespace's conntrack lines of
# the flow (and the table's size), so the next run explains itself.
ct_show() {
  local t
  t=$($HX cat /proc/net/nf_conntrack 2>/dev/null) || t=$($HX conntrack -L 2>/dev/null) || { echo "   (conntrack table unreadable)"; return; }
  echo "   conntrack, the flow's lines (table has $(echo "$t" | grep -c .) entries):"
  echo "$t" | grep -E "sport=$1 dport=8084|sport=8084 dport=$1" | sed 's/^/     /'
}
attack_probe() {
  local name=$1 want=$2 sport=$3 entry=$4 rc got=block n wpid
  rm -f "$WORK/watch.ready" "$WORK/watch.out"
  $HX $NET watch $TAP $HOST_IP $GUEST_IP 8084 $sport 6 "$WORK/watch.ready" "$WORK/watch.out" 2>"$WORK/watch.err" &
  wpid=$!
  for _ in $(seq 1 50); do [ -e "$WORK/watch.ready" ] && break; kill -0 $wpid 2>/dev/null || { cat "$WORK/watch.err" >&2; die "the frame watcher died ($name)"; }; sleep 0.1; done
  [ -e "$WORK/watch.ready" ] || die "the frame watcher never became ready ($name)"
  $GX $NET attack $GUEST_IP $HOST_IP 8084 $sport >/dev/null 2>"$WORK/attack.err"; rc=$?
  wait $wpid || { cat "$WORK/watch.err" >&2; die "the frame watcher failed ($name)"; }
  if [ $rc -ge 2 ]; then cat "$WORK/attack.err" >&2; die "the forged-conntrack probe could not run ($name)"; fi
  n=$(cat "$WORK/watch.out") || die "no watcher result ($name)"
  [ $rc = 0 ] && got=pass
  if [ "$got" = "$want" ]; then echo "PASS $name ($got)"; else echo "FAIL $name: got $got, want $want"; fail=1; ct_show $sport; fi
  if [ "$n" = 1 ]; then echo "PASS   the forged frame arrived on the tap exactly once ($name)"; else echo "FAIL   the forged frame was seen $n times on the tap, want 1 ($name)"; fail=1; fi
  case $entry in
    present) if ct_has $sport; then echo "PASS   conntrack holds an entry of the flow, so the absence check below can find one ($name)"; else echo "FAIL   conntrack holds NO entry of the flow, and one was expected ($name)"; fail=1; ct_show $sport; fi ;;
    absent)  if ct_has $sport; then echo "FAIL   conntrack holds an entry the forged sequence made ($name)"; fail=1; ct_show $sport; else echo "PASS   conntrack holds no entry of the forged flow: it was never confirmed ($name)"; fi ;;
  esac
}
# forged_conntrack: the experiment, after the policy. (1) The real case first,
# on a clean table: the sequence is never answered and no entry results. (2) The
# control: with the same real rules and an ESTABLISHED entry for the flow
# PLANTED, the sequence IS answered, so the probe can succeed and the only
# thing between a guest and the host port is that no such entry can be made;
# then the planted entry is removed and polled until it is gone. Both use source
# port 8085: rule 3 of the policy drops any other, so the control could not
# succeed from another port. (Without the conntrack tool the control is an
# INPUT hole, from another port, and says so.) The mechanism: the first SYN is
# dropped in filter INPUT, which runs before conntrack confirms (confirmation
# happens after INPUT and POSTROUTING accept), so the entry is never in the
# table, the crafted reply finds nothing to mark as seen, and the SYN again is
# NEW.
forged_conntrack() {
  local tag=$1
  attack_probe "[$tag] the real rules: the forged sequence is never answered" block 8085 absent
  if command -v conntrack >/dev/null 2>&1; then
    $HX conntrack -I -p tcp -s $GUEST_IP -d $HOST_IP --sport 8085 --dport 8084 --state ESTABLISHED --timeout 120 -u SEEN_REPLY >/dev/null 2>"$WORK/ct.err" || { cat "$WORK/ct.err" >&2; die "could not plant the ESTABLISHED entry"; }
    ct_has 8085 || die "the planted entry is not in the conntrack table"
    attack_probe "[$tag] control: with the real rules and a PLANTED ESTABLISHED entry the forged path is answered" pass 8085 present
    $HX conntrack -D -p tcp -s $GUEST_IP -d $HOST_IP --sport 8085 --dport 8084 >/dev/null 2>&1
    for _ in $(seq 1 50); do ct_has 8085 || break; sleep 0.2; done
    if ct_has 8085; then die "the planted entry could not be removed"; fi
  else
    echo "NOTE: no conntrack tool: the control plants an INPUT accept instead of an entry"
    $HX iptables -I INPUT 1 -i $TAP -p tcp --dport 8084 -j ACCEPT || die "could not insert the control hole"
    attack_probe "[$tag] control: with a hole in INPUT the forged path is answered" pass 28085 present
    $HX iptables -D INPUT -i $TAP -p tcp --dport 8084 -j ACCEPT || die "could not remove the control hole"
  fi
}
run_probes() {
  probe "host -> guest health $GUEST_IP:8085 (host-initiated)" pass $HX $NET tcp - $GUEST_IP 8085
  for p in 22 80 443 8082 8083 8084 8085 8086 8087; do
    probe "guest -> host $HOST_IP:$p" block $GX $NET tcp - $HOST_IP $p
  done
  # Port 8084 is one CHOIR-GUEST-EGRESS hands on to filter INPUT (port 22 is
  # dropped in mangle before INPUT), so this one reaches the INPUT rules.
  probe "guest -> host $HOST_IP:8084 from a spoofed source $GUEST_IP2" block $GX $NET tcp $GUEST_IP2 $HOST_IP 8084
  # The probe that isolates the anti-spoof rule: the host opens a flow to the
  # guest's SECOND address on the health port; the reply is ESTABLISHED, TCP,
  # from port 8085, so rules 2, 3 and 4 let it pass and only `! -s <guest>`
  # drops it. The control below removes that rule and requires it to pass.
  probe "host -> guest second address $GUEST_IP2:8085 (its reply comes from another source: only the anti-spoof rule drops it)" block $HX $NET tcp - $GUEST_IP2 8085
  # The forged-conntrack sequence has its own experiment (below); here, before
  # any policy, it only has to work once (a control of the tools: raw sockets,
  # the crafted frame, the sniffer). Another source port keeps its entries out
  # of the later experiment.
  if [ "$PHASE" = before ]; then
    attack_probe "control, no policy (one harmless conntrack rule, so tracking is on): the forged sequence is answered" pass 18085 present
  fi
  # The host's other addresses (a rule keyed on one address would pass the
  # probes above and still leak), and a DHCP-shaped broadcast.
  probe "guest -> host's outside-facing address $OUT_NET_H:8084" block $GX $NET tcp - $OUT_NET_H 8084
  probe "guest -> host's address on the peer tap $G2_HOST_IP:8084" block $GX $NET tcp - $G2_HOST_IP 8084
  probe "guest -> broadcast 255.255.255.255:67 (DHCP-shaped)" block $GX $NET udpb 67
  probe "guest -> outside $OUT_IP:80 (forwarded)" block $GX $NET tcp - $OUT_IP 80
  probe "guest -> host UDP $HOST_IP:53" block $GX $NET udp - $HOST_IP 53
  probe "guest -> host IPv6 [$LL]:22" block $GX $NET tcp6 eth0 "$LL" 22
  probe "guest -> host ICMP echo $HOST_IP" block $GX $NET icmp $HOST_IP
  probe "guest -> another guest $G2_IP:8090 (tap to tap, forwarded)" block $GX $NET tcp - $G2_IP 8090
  probe "another guest -> the service $GUEST_IP:8085 (forwarded to the tap)" block $G2X $NET tcp - $GUEST_IP 8085
  probe "host -> guest $GUEST_IP:9999 (host-initiated, a port that is not the health port: its reply is not carried)" block $HX $NET tcp - $GUEST_IP 9999
}
# Connection tracking is active in a namespace only once a rule uses it, so the
# control that must SHOW an entry installs one harmless conntrack rule first
# (an INVALID-state ACCEPT while the policy is ACCEPT anyway), and removes it
# before the policy goes on.
$HX iptables -I INPUT 1 -m conntrack --ctstate INVALID -j ACCEPT || die "could not turn connection tracking on for the control"
PHASE=before; run_probes
$HX iptables -D INPUT -m conntrack --ctstate INVALID -j ACCEPT || die "could not remove the conntrack-enabling rule"
if [ $fail != 0 ]; then
  echo "CONTROLS FAILED: with no policy every probe must pass; nothing below would prove anything" >&2
  exit 3
fi

echo "--- applying the policy inside $H"
APPLY=$($HX env SERVICE_TAP_NETNS=1 SERVICE_TAP=$TAP SERVICE_GUEST_IP=$GUEST_IP "$TESTBIN" -test.run 'TestServiceTapPolicyInNetns$' -test.v 2>&1)
RC=$?
echo "$APPLY" | tail -4
# A skipped test exits 0 too: it must have run and passed.
[ $RC = 0 ] && echo "$APPLY" | grep -q -- '--- PASS: TestServiceTapPolicyInNetns' || die "the policy did not apply"
# Idempotence with the real iptables' own spelling of the rules: a second
# application must leave `iptables -S` byte for byte as it was (a rule that
# did not compare equal to its own listing would be added again each start).
snap() { $HX iptables -S && $HX iptables -t nat -S && $HX iptables -t mangle -S && $HX ip6tables -t mangle -S; }
ONE=$(snap) || die "could not list the rules (first snapshot)"
[ -n "$ONE" ] || die "the first snapshot is empty"
$HX env SERVICE_TAP_NETNS=1 SERVICE_TAP=$TAP SERVICE_GUEST_IP=$GUEST_IP "$TESTBIN" -test.run 'TestServiceTapPolicyInNetns$' >/dev/null 2>&1 || die "the second application failed"
TWO=$(snap) || die "could not list the rules (second snapshot)"
if [ "$ONE" = "$TWO" ]; then echo "PASS [idempotence] a second application left the real rulesets identical"
else echo "FAIL [idempotence] a second application changed the rules:"; diff <(echo "$ONE") <(echo "$TWO"); fail=1; fi
echo "--- INPUT / FORWARD / mangle (ip, ip6) as applied:"
$HX iptables -S INPUT; $HX iptables -S FORWARD; $HX iptables -t mangle -S PREROUTING; $HX ip6tables -t mangle -S PREROUTING

# The service path installs the IPv6 drop itself (the Go test did not).
$HX ip6tables -t mangle -S PREROUTING | grep -q -- '-i vm-+ .*-j DROP' || { echo "FAIL: no ip6tables drop for vm-+ after the service policy" >&2; fail=1; }
PHASE=after; run_probes
forged_conntrack after-policy
# Control of the anti-spoof probe: with rule 1 deleted the same probe passes,
# so its "block" above was the rule's doing. The policy is then applied again.
echo "--- control: the spoofed-reply probe passes without the anti-spoof rule"
RULE1=$($HX iptables -S INPUT | grep -- "^-A INPUT ! -s $GUEST_IP/32 -i $TAP " | head -1)
[ -n "$RULE1" ] || die "no anti-spoof rule to remove for the control"
$HX iptables ${RULE1/#-A/-D} || die "the anti-spoof rule could not be removed for the control"
PHASE=before probe "host -> guest second address $GUEST_IP2:8085 with the anti-spoof rule removed (control)" pass $HX $NET tcp - $GUEST_IP2 8085
APPLY2=$($HX env SERVICE_TAP_NETNS=1 SERVICE_TAP=$TAP SERVICE_GUEST_IP=$GUEST_IP "$TESTBIN" -test.run 'TestServiceTapPolicyInNetns$' -test.v 2>&1)
RC2=$?
[ $RC2 = 0 ] && echo "$APPLY2" | grep -q -- '--- PASS: TestServiceTapPolicyInNetns' || die "the policy did not apply again after the control"
$HX iptables -S INPUT | grep -q -- "^-A INPUT ! -s $GUEST_IP/32 -i $TAP " || die "the anti-spoof rule is not back"
PHASE=after; run_probes
# The reorder (B2 of the fifth review): a computer's tap comes up with its
# broad egress ACCEPT, the base jumps are deleted and re-inserted above the
# service's filter drops the way ensureBase does, the service policy is NOT
# re-applied, and every probe runs again.
echo "--- reorder: a computer boots, the base jumps are re-inserted above the service's drops"
$HX env SERVICE_TAP_NETNS=1 SERVICE_TAP_REORDER=1 SERVICE_PEER_TAP=vm-bbbbbbbbbbbb SERVICE_PEER_IP=$G2_IP "$TESTBIN" -test.run 'TestServiceTapReorderInNetns$' -test.v >"$WORK/reorder.log" 2>&1 || { cat "$WORK/reorder.log" >&2; die "the reorder step failed"; }
# A skipped test exits 0 too: it must have run and passed.
grep -q -- '--- PASS: TestServiceTapReorderInNetns' "$WORK/reorder.log" || { cat "$WORK/reorder.log" >&2; die "the reorder test did not run and pass (a skip is a failure)"; }
grep -q -- '--- SKIP' "$WORK/reorder.log" && { cat "$WORK/reorder.log" >&2; die "the reorder test skipped"; }
$HX iptables -S FORWARD; $HX iptables -t mangle -S FORWARD
PHASE=after; run_probes
forged_conntrack after-reorder
[ $fail = 0 ] && echo "S3B NETNS PROOF OK" || { echo "S3B NETNS PROOF FAILED"; exit 1; }
