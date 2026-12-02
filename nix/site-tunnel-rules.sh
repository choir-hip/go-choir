# The rules and the peer of the private tunnel (nix/choir-site-seam.nix;
# station N2 of docs/design/multi-host-2026-12-02.md). Run as
# `site-tunnel-rules start|stop`. Everything it needs comes from the
# environment, so the test (scripts/test-site-tunnel-rules.sh) can run it
# against stub iptables and wg programs:
#
#   SEAM_IPTABLES SEAM_WG         the programs
#   SEAM_IF                       the tunnel interface
#   SEAM_PORT                     the tunnel's UDP port
#   SEAM_PEER_ADDR                the peer's address inside the tunnel
#   SEAM_PEER_KEY_FILE            the peer's public key (a file the host holds)
#   SEAM_PEER_ENDPOINT_FILE       the peer's IPv4:port on the internet (same)
#   SEAM_INGRESS_PORTS            home only: the TCP ports a site may reach,
#                                 comma separated; empty on a site
#
# What start does, and nothing more:
#   - FORWARD drops everything that enters or leaves by the tunnel interface
#     (the host forwards for its guests; the peer is not a router).
#   - INPUT sends the tunnel interface to the chain CHOIR-TUNNEL-IN: replies,
#     then (home only) the five ingress ports from the peer's tunnel address,
#     then DROP. Nothing else on this host is reachable from the tunnel.
#   - With both peer files present: the peer is configured on the interface
#     (its key, its tunnel address as the only allowed address, its endpoint),
#     and INPUT sends the tunnel's UDP port to the chain CHOIR-TUNNEL-UDP,
#     which accepts the endpoint's address only (anyone else falls through to
#     the host's firewall, which drops it). Without them the tunnel stays closed: no peer, no accepted UDP.
# The rules go in at position 1 as vmctl's do; NixOS's own firewall appends
# its jump at the end of INPUT, so a firewall reload does not displace them.
# Both iptables and wg are only given what this file writes: it never flushes
# a chain it did not make.
set -eu

ipt() { "$SEAM_IPTABLES" -w 5 "$@"; }
comment="go-choir-tunnel"
chain="CHOIR-TUNNEL-IN"
udp_chain="CHOIR-TUNNEL-UDP"

stop_rules() {
  while ipt -D INPUT -i "$SEAM_IF" -m comment --comment "$comment" -j "$chain" 2>/dev/null; do :; done
  while ipt -D INPUT -p udp --dport "$SEAM_PORT" -m comment --comment "$comment" -j "$udp_chain" 2>/dev/null; do :; done
  while ipt -D FORWARD -i "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
  while ipt -D FORWARD -o "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
  ipt -F "$chain" 2>/dev/null || true
  ipt -X "$chain" 2>/dev/null || true
  ipt -F "$udp_chain" 2>/dev/null || true
  ipt -X "$udp_chain" 2>/dev/null || true
}

peer_files_present() { [ -s "$SEAM_PEER_KEY_FILE" ] && [ -s "$SEAM_PEER_ENDPOINT_FILE" ]; }

case "${1:-}" in
  start)
    stop_rules
    ipt -N "$chain"
    ipt -A "$chain" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
    if [ -n "${SEAM_INGRESS_PORTS:-}" ]; then
      ipt -A "$chain" -s "$SEAM_PEER_ADDR/32" -p tcp -m multiport --dports "$SEAM_INGRESS_PORTS" -j ACCEPT
    fi
    ipt -A "$chain" -j DROP
    ipt -I INPUT 1 -i "$SEAM_IF" -m comment --comment "$comment" -j "$chain"
    ipt -I FORWARD 1 -i "$SEAM_IF" -m comment --comment "$comment" -j DROP
    ipt -I FORWARD 1 -o "$SEAM_IF" -m comment --comment "$comment" -j DROP
    if peer_files_present; then
      key=$(tr -d ' \t\r\n' < "$SEAM_PEER_KEY_FILE")
      endpoint=$(tr -d ' \t\r\n' < "$SEAM_PEER_ENDPOINT_FILE")
      if ! [[ $endpoint =~ ^([0-9]{1,3}(\.[0-9]{1,3}){3}):([0-9]{1,5})$ ]]; then
        echo "site-tunnel-rules: endpoint '$endpoint' is not IPv4:port" >&2
        exit 1
      fi
      peer_ip=${BASH_REMATCH[1]}
      "$SEAM_WG" set "$SEAM_IF" peer "$key" allowed-ips "$SEAM_PEER_ADDR/32" endpoint "$endpoint" persistent-keepalive 25
      ipt -N "$udp_chain"
      ipt -A "$udp_chain" -s "$peer_ip/32" -j ACCEPT
      ipt -I INPUT 1 -p udp --dport "$SEAM_PORT" -m comment --comment "$comment" -j "$udp_chain"
      echo "site-tunnel-rules: peer configured; UDP $SEAM_PORT admitted from $peer_ip only"
    else
      echo "site-tunnel-rules: no peer enrolled (missing $SEAM_PEER_KEY_FILE or $SEAM_PEER_ENDPOINT_FILE): the tunnel stays closed"
    fi
    ;;
  stop)
    if [ -s "$SEAM_PEER_KEY_FILE" ]; then
      "$SEAM_WG" set "$SEAM_IF" peer "$(tr -d ' \t\r\n' < "$SEAM_PEER_KEY_FILE")" remove 2>/dev/null || true
    fi
    stop_rules
    ;;
  *) echo "usage: site-tunnel-rules start|stop" >&2; exit 2 ;;
esac
