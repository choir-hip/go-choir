# The rules and the peer of the private tunnel (nix/choir-site-seam.nix;
# station N2 of docs/design/multi-host-2026-12-02.md). Run as
# `site-tunnel-rules start|stop`. Everything it needs comes from the
# environment, so the test (internal/siterelay/nix_test.go) can run it
# against stub iptables and wg programs:
#
#   SEAM_IPTABLES SEAM_WG         the programs
#   SEAM_IF                       the tunnel interface
#   SEAM_PORT                     the tunnel's UDP port
#   SEAM_PEER_ADDR                the peer's address inside the tunnel
#   SEAM_LOCAL_ADDR               this host's address inside the tunnel
#   SEAM_FIREWALL                 iptables (the host's firewall is iptables: this
#                                 file installs the rules below) or none (the
#                                 host runs nftables: the module declares the
#                                 same rules in nft, statically, and this file
#                                 only manages the peer)
#   SEAM_PEER_KEY_FILE            the peer's public key (a file the host holds)
#   SEAM_PEER_ENDPOINT_FILE       the peer's IPv4:port on the internet (same)
#   SEAM_INGRESS_PORTS            home only: the TCP ports a site may reach,
#                                 comma separated; empty on a site
#
# What start does, and nothing more:
#   - FORWARD drops everything that enters or leaves by the tunnel interface
#     (the host forwards for its guests; the peer is not a router).
#   - INPUT sends the tunnel interface to the chain CHOIR-TUNNEL-IN: replies,
#     then (home only) the five ingress ports from the peer's tunnel address
#     to this host's tunnel address, then DROP. Nothing else on this host is
#     reachable from the tunnel.
#   - Every peer the interface holds is removed. With both peer files present
#     the one peer is then configured (its key, its tunnel address as the only
#     allowed address, its endpoint), and INPUT sends the tunnel's UDP port to
#     the chain CHOIR-TUNNEL-UDP, which accepts the endpoint's address only
#     (anyone else falls through to the host's firewall, which drops it).
#     Without the files the tunnel stays closed: no peer, no accepted UDP.
# Start is safe to run again while traffic flows: the jumps stay in place and
# the tunnel chain is never empty (it is DROP alone while it is rebuilt), so a
# reload never opens a window. The rules go in at position 1 as vmctl's do;
# NixOS's own firewall appends its jump at the end of INPUT, so a firewall
# reload does not displace them. On a host whose firewall is native nftables
# (SEAM_FIREWALL=none) the module declares the same fence in nft instead, and
# this file only manages the peer.
# It never flushes a chain it did not make. Its tests are in
# internal/siterelay/nix_test.go, against a stub that keeps a rule table.
set -eu

ipt() { "$SEAM_IPTABLES" -w 5 "$@"; }
comment="go-choir-tunnel"
chain="CHOIR-TUNNEL-IN"
udp_chain="CHOIR-TUNNEL-UDP"
fw=${SEAM_FIREWALL:-iptables}

# ensure RULE...: add the rule at position 1 unless it is already there.
ensure() { local table_chain=$1; shift; ipt -C "$table_chain" "$@" 2>/dev/null || ipt -I "$table_chain" 1 "$@"; }

remove_peers() {
  local p
  for p in $("$SEAM_WG" show "$SEAM_IF" peers 2>/dev/null); do
    "$SEAM_WG" set "$SEAM_IF" peer "$p" remove
  done
}

drop_chain() { ipt -F "$1" 2>/dev/null || true; ipt -X "$1" 2>/dev/null || true; }

drop_udp_jump() {
  while ipt -D INPUT -p udp --dport "$SEAM_PORT" -m comment --comment "$comment" -j "$udp_chain" 2>/dev/null; do :; done
}

fw_up() {
  # The chain first, DROP alone, then the jumps to it, then its contents.
  ipt -N "$chain" 2>/dev/null || true
  ipt -F "$chain"
  ipt -A "$chain" -j DROP
  ipt -I "$chain" 1 -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  ensure INPUT -i "$SEAM_IF" -m comment --comment "$comment" -j "$chain"
  ensure FORWARD -i "$SEAM_IF" -m comment --comment "$comment" -j DROP
  ensure FORWARD -o "$SEAM_IF" -m comment --comment "$comment" -j DROP
  if [ -n "${SEAM_INGRESS_PORTS:-}" ]; then
    ipt -I "$chain" 2 -s "$SEAM_PEER_ADDR/32" -d "$SEAM_LOCAL_ADDR/32" -p tcp -m multiport --dports "$SEAM_INGRESS_PORTS" -j ACCEPT
  fi
}

fw_udp_allow() { # $1 = the peer's internet address
  ipt -N "$udp_chain" 2>/dev/null || true
  ipt -F "$udp_chain"
  ipt -A "$udp_chain" -s "$1/32" -j ACCEPT
  ensure INPUT -p udp --dport "$SEAM_PORT" -m comment --comment "$comment" -j "$udp_chain"
}

fw_udp_close() { drop_udp_jump; drop_chain "$udp_chain"; }

fw_down() {
  while ipt -D INPUT -i "$SEAM_IF" -m comment --comment "$comment" -j "$chain" 2>/dev/null; do :; done
  drop_udp_jump
  while ipt -D FORWARD -i "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
  while ipt -D FORWARD -o "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
  drop_chain "$chain"
  drop_chain "$udp_chain"
}

peer_files_present() { [ -s "$SEAM_PEER_KEY_FILE" ] && [ -s "$SEAM_PEER_ENDPOINT_FILE" ]; }

case "${1:-}" in
  start)
    if [ "$fw" = iptables ]; then fw_up; fi
    remove_peers
    if peer_files_present; then
      key=$(tr -d ' \t\r\n' < "$SEAM_PEER_KEY_FILE")
      endpoint=$(tr -d ' \t\r\n' < "$SEAM_PEER_ENDPOINT_FILE")
      if ! [[ $endpoint =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3}):([0-9]{1,5})$ ]]; then
        echo "site-tunnel-rules: endpoint '$endpoint' is not IPv4:port" >&2
        exit 1
      fi
      for octet in 1 2 3 4; do
        if (( 10#${BASH_REMATCH[octet]} > 255 )); then
          echo "site-tunnel-rules: endpoint '$endpoint' has an octet over 255" >&2
          exit 1
        fi
      done
      if (( 10#${BASH_REMATCH[5]} < 1 || 10#${BASH_REMATCH[5]} > 65535 )); then
        echo "site-tunnel-rules: endpoint '$endpoint' has a port outside 1..65535" >&2
        exit 1
      fi
      peer_ip="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}.${BASH_REMATCH[4]}"
      "$SEAM_WG" set "$SEAM_IF" peer "$key" allowed-ips "$SEAM_PEER_ADDR/32" endpoint "$endpoint" persistent-keepalive 25
      if [ "$fw" = iptables ]; then
        fw_udp_allow "$peer_ip"
        echo "site-tunnel-rules: peer configured; UDP $SEAM_PORT admitted from $peer_ip only"
      else
        echo "site-tunnel-rules: peer configured; the host's nft rules admit UDP $SEAM_PORT from the declared peer address"
      fi
    else
      if [ "$fw" = iptables ]; then fw_udp_close; fi
      echo "site-tunnel-rules: no peer enrolled (missing $SEAM_PEER_KEY_FILE or $SEAM_PEER_ENDPOINT_FILE): the tunnel stays closed"
    fi
    ;;
  stop)
    remove_peers
    if [ "$fw" = iptables ]; then fw_down; fi
    ;;
  *) echo "usage: site-tunnel-rules start|stop" >&2; exit 2 ;;
esac
