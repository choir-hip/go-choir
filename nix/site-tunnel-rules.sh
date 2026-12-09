# The fence and the peer of the private tunnel (nix/choir-site-seam.nix;
# station N2 of docs/design/multi-host-2026-12-02.md). Run as
#   site-tunnel-rules fence-up | fence-closed | peer-up | peer-down | teardown
# Everything it needs comes from the environment, so internal/siterelay/
# nix_test.go can run it against stub iptables, iptables-restore and wg
# programs and check the rule table after EVERY call:
#
#   SEAM_IPTABLES SEAM_IPTABLES_RESTORE SEAM_WG   the programs
#   SEAM_IF            the tunnel interface
#   SEAM_PORT          the tunnel's UDP port
#   SEAM_PEER_ADDR     the peer's address inside the tunnel
#   SEAM_LOCAL_ADDR    this host's address inside the tunnel
#   SEAM_INGRESS_PORTS home only: the TCP ports a site may reach, comma
#                      separated; empty on a site
#   SEAM_VMCTL_PORT    a site only, when its vmctl is reached over the tunnel: the
#                      one TCP port home's tunnel address may reach on this
#                      host's tunnel address; empty (default) is no TCP at all
#   SEAM_TUNNEL_NET    the tunnel network (CIDR). On an iptables host no guest packet may
#                      enter it: dropped in raw PREROUTING (before routing and before
#                      NAT, whatever order vmctl's own FORWARD jump takes) and in FORWARD
#   SEAM_FIREWALL      iptables, or none on a host whose firewall is native
#                      nftables (the module then declares the fence in nft
#                      and loads it with the host's rules, one transaction;
#                      only peer-up and peer-down act, on the peer alone)
#   SEAM_PEER_KEY_FILE, SEAM_PEER_ENDPOINT_FILE   the peer's public key and
#                      IPv4:port on the internet (files the host holds)
#   SEAM_STAMP_FILE    optional: written with the epoch time each time a peer is
#                      configured; the handshake check allows a short grace after it
#   SEAM_PSK_FILE      optional: the WireGuard preshared key (Station Q1, the
#                      interim post-quantum measure). Absent or unset: the peer is
#                      configured as it always was. Present: it must be valid
#                      (psk_check below) or peer-up refuses, and the tunnel stays closed.
#
# THE RULE: at no instant, in any command or between two, including a start,
# a reload, a restart, a stop and a failed start, is the tunnel interface
# more open than the final ruleset. How each part keeps it:
#
#   - The interface only comes up after fence-up (the module orders the
#     WireGuard unit after, and requires, the fence unit), so it is never up
#     without the fence.
#   - The fence is the chain CHOIR-TUNNEL-IN (replies, then at home the five
#     ingress ports from the peer to this host's tunnel address, then DROP),
#     the INPUT jump to it, and FORWARD drops in and out of the interface.
#     The chain is replaced in ONE iptables-restore --noflush transaction
#     (the kernel swaps the whole table at commit: no instant with the chain
#     empty or half built), and the jumps are added only AFTER the chain is
#     complete (a jump is never ahead of its chain). On a reload the jumps
#     stay and the chain's contents swap atomically.
#   - fence-closed (the fence unit's stop) swaps the chain for DROP alone in
#     one transaction and keeps every jump: a stopped fence is a CLOSED
#     tunnel, not an absent one. The interface is down then anyway (it
#     requires the fence), and nothing at all arrives from the tunnel.
#   - An empty or missing user chain would send tunnel packets on to the
#     host firewall: no command here ever leaves a jump with its chain
#     empty, absent or flushed.
#   - The peer is the other opening. peer-up removes every peer first (the
#     interface is closed: with no peer WireGuard answers nothing), then
#     validates, then replaces the UDP admission chain atomically, and only
#     then configures the one peer. peer-down removes the peers and then the
#     UDP admission. A failed validation closes the UDP admission before it
#     exits. The UDP admission without a peer is inert (WireGuard drops a
#     handshake from an unknown key silently), and a peer is never configured
#     before the admission and fence are final.
#   - teardown (rollback by hand, not run by any unit) removes everything,
#     peers first, then the jumps, then the chains; the interface is down
#     when it is used.
# It never flushes a chain it did not make. NixOS's own firewall appends its
# jump at the end of INPUT, so a firewall reload does not displace ours (the
# rules go in at position 1, as vmctl's do).
set -eu

ipt() { "$SEAM_IPTABLES" -w 5 "$@"; }

# A port that is not a number would put a stranger's text in a rule.
if [ -n "${SEAM_VMCTL_PORT:-}" ] && ! [[ $SEAM_VMCTL_PORT =~ ^[0-9]{1,5}$ ]]; then
  echo "site-tunnel-rules: SEAM_VMCTL_PORT '$SEAM_VMCTL_PORT' is not a port" >&2
  exit 1
fi
comment="go-choir-tunnel"
chain="CHOIR-TUNNEL-IN"
udp_chain="CHOIR-TUNNEL-UDP"
fw=${SEAM_FIREWALL:-iptables}

# restore: one transaction on the filter table, rules read from stdin.
restore() { "$SEAM_IPTABLES_RESTORE" --noflush -w 5; }

# ensure RULE...: add the rule at position 1 unless it is already there.
ensure() { local c=$1; shift; ipt -C "$c" "$@" 2>/dev/null || ipt -I "$c" 1 "$@"; }

remove_peers() {
  local p
  for p in $("$SEAM_WG" show "$SEAM_IF" peers 2>/dev/null); do
    "$SEAM_WG" set "$SEAM_IF" peer "$p" remove
  done
}

# THE PRESHARED KEY, in one place so a later key-exchange unit can replace it.
# psk_check prints nothing and returns 0 when SEAM_PSK_FILE is absent (no key: the
# peer is as before), 0 when it is present and valid (mode 0600, owned by the
# caller, one line, a 32-byte base64 key), and 1 with the reason in $psk_bad
# otherwise. psk_args then names the wg argument. The key is only ever passed as a
# FILE path, never on a command line, and is never printed.
# A LATER KEY-EXCHANGE MECHANISM may own this slot: it owns the file (or calls `wg set IF peer KEY
# preshared-key FILE` on the live peer, which rotates the key with no handshake
# gap). peer-up removing and re-creating the peer on every rotation must then
# change: a rotation every few minutes must not drop the peer.
psk_bad=""
# -L too: a dangling symlink is present and is refused, never read as "no key".
psk_present() { [ -n "${SEAM_PSK_FILE:-}" ] && { [ -e "$SEAM_PSK_FILE" ] || [ -L "$SEAM_PSK_FILE" ]; }; }
psk_check() {
  psk_bad=""
  psk_present || return 0
  local mode owner line
  if [ ! -f "$SEAM_PSK_FILE" ] || [ -L "$SEAM_PSK_FILE" ]; then psk_bad="is not a regular file"; return 1; fi
  mode=$(stat -c %a "$SEAM_PSK_FILE" 2>/dev/null || stat -f %Lp "$SEAM_PSK_FILE")
  owner=$(stat -c %u "$SEAM_PSK_FILE" 2>/dev/null || stat -f %u "$SEAM_PSK_FILE")
  if [ "$mode" != 600 ]; then psk_bad="has mode $mode, not 600"; return 1; fi
  if [ "$owner" != "$(id -u)" ]; then psk_bad="is not owned by the user running this (uid $(id -u))"; return 1; fi
  if [ "$(wc -l < "$SEAM_PSK_FILE" | tr -d ' ')" -gt 1 ]; then psk_bad="has more than one line"; return 1; fi
  # The raw line: whitespace inside (or around) the key is a refusal, not trimmed.
  line=$(cat "$SEAM_PSK_FILE"); line=${line%$'\r'}
  # 44 characters of base64 ending in one '=': 32 bytes. The 43rd character
  # carries 4 bits only, so it is one of the sixteen that end a canonical key.
  if ! [[ $line =~ ^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$ ]]; then psk_bad="is empty or not a 32-byte base64 key"; return 1; fi
  return 0
}
psk_args() { psk_present && printf '%s\n' preshared-key "$SEAM_PSK_FILE"; return 0; }

drop_chain() { ipt -F "$1" 2>/dev/null || true; ipt -X "$1" 2>/dev/null || true; }

# The guests' packets to the tunnel: never forwarded into it and never masqueraded
# into home's tunnel address (a guest must not arrive as the address the services
# trust). The raw drop is the one that does not depend on rule order.
guard_guests() {
  [ -n "${SEAM_TUNNEL_NET:-}" ] || return 0
  ipt -t raw -C PREROUTING -i vm+ -d "$SEAM_TUNNEL_NET" -m comment --comment "$comment" -j DROP 2>/dev/null ||
    ipt -t raw -I PREROUTING 1 -i vm+ -d "$SEAM_TUNNEL_NET" -m comment --comment "$comment" -j DROP
  ensure FORWARD -i vm+ -o "$SEAM_IF" -m comment --comment "$comment" -j DROP
}
unguard_guests() {
  [ -n "${SEAM_TUNNEL_NET:-}" ] || return 0
  while ipt -t raw -D PREROUTING -i vm+ -d "$SEAM_TUNNEL_NET" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
  while ipt -D FORWARD -i vm+ -o "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
}

# A site's vmctl port: only the tunnel interface (and the host's own loopback) may
# reach this host's tunnel address at it. A guest tap's packet, or any other
# interface's, is dropped in INPUT by this chain, not left to the host firewall.
vmctl_guard_chain="CHOIR-TUNNEL-VMCTL"
vmctl_guard_jump() { ensure INPUT -m comment --comment "$comment" -d "$SEAM_LOCAL_ADDR/32" -p tcp -m tcp --dport "$SEAM_VMCTL_PORT" -j "$vmctl_guard_chain"; }
vmctl_guard() {
  [ -n "${SEAM_VMCTL_PORT:-}" ] || return 0
  {
    echo "*filter"
    echo ":$vmctl_guard_chain - [0:0]"
    echo "-A $vmctl_guard_chain -i lo -j RETURN"
    echo "-A $vmctl_guard_chain -i $SEAM_IF -j RETURN"
    echo "-A $vmctl_guard_chain -j DROP"
    echo "COMMIT"
  } | restore
  vmctl_guard_jump                     # the chain is complete before any jump to it
}
vmctl_unguard() {
  [ -n "${SEAM_VMCTL_PORT:-}" ] || return 0
  while ipt -D INPUT -m comment --comment "$comment" -d "$SEAM_LOCAL_ADDR/32" -p tcp -m tcp --dport "$SEAM_VMCTL_PORT" -j "$vmctl_guard_chain" 2>/dev/null; do :; done
  drop_chain "$vmctl_guard_chain"
}

jump_in()  { ensure INPUT -i "$SEAM_IF" -m comment --comment "$comment" -j "$chain"; }
jump_udp() { ensure INPUT -p udp --dport "$SEAM_PORT" -m comment --comment "$comment" -j "$udp_chain"; }

# chain_in OPEN: the whole tunnel chain in one transaction. OPEN=1 adds the
# accepts; OPEN=0 is DROP alone.
chain_in() {
  {
    echo "*filter"
    echo ":$chain - [0:0]"
    if [ "$1" = 1 ]; then
      echo "-A $chain -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT"
      if [ -n "${SEAM_INGRESS_PORTS:-}" ]; then
        echo "-A $chain -s $SEAM_PEER_ADDR/32 -d $SEAM_LOCAL_ADDR/32 -p tcp -m multiport --dports $SEAM_INGRESS_PORTS -j ACCEPT"
      fi
      if [ -n "${SEAM_VMCTL_PORT:-}" ]; then
        echo "-A $chain -s $SEAM_PEER_ADDR/32 -d $SEAM_LOCAL_ADDR/32 -p tcp -m tcp --dport $SEAM_VMCTL_PORT -j ACCEPT"
      fi
    fi
    echo "-A $chain -j DROP"
    echo "COMMIT"
  } | restore
}

# udp_in IP: the UDP admission chain, in one transaction.
udp_in() {
  {
    echo "*filter"
    echo ":$udp_chain - [0:0]"
    echo "-A $udp_chain -s $1/32 -j ACCEPT"
    echo "COMMIT"
  } | restore
}

udp_close() {
  while ipt -D INPUT -p udp --dport "$SEAM_PORT" -m comment --comment "$comment" -j "$udp_chain" 2>/dev/null; do :; done
  drop_chain "$udp_chain"
}

peer_files_present() { [ -s "$SEAM_PEER_KEY_FILE" ] && [ -s "$SEAM_PEER_ENDPOINT_FILE" ]; }

case "${1:-}" in
  fence-up)
    if [ "$fw" = iptables ]; then
      chain_in 1                       # the chain is complete before any jump to it
      jump_in
      ensure FORWARD -i "$SEAM_IF" -m comment --comment "$comment" -j DROP
      ensure FORWARD -o "$SEAM_IF" -m comment --comment "$comment" -j DROP
      guard_guests
      vmctl_guard
    fi
    ;;
  fence-closed)
    if [ "$fw" = iptables ]; then
      chain_in 0                       # DROP alone; every jump stays
      jump_in
      ensure FORWARD -i "$SEAM_IF" -m comment --comment "$comment" -j DROP
      ensure FORWARD -o "$SEAM_IF" -m comment --comment "$comment" -j DROP
      guard_guests
      vmctl_guard
    fi
    ;;
  peer-up)
    remove_peers                       # closed first
    if peer_files_present; then
      key=$(tr -d ' \t\r\n' < "$SEAM_PEER_KEY_FILE")
      endpoint=$(tr -d ' \t\r\n' < "$SEAM_PEER_ENDPOINT_FILE")
      bad=""
      # Before the endpoint match: psk_check's own match would overwrite BASH_REMATCH.
      if ! psk_check; then bad="the preshared key file $SEAM_PSK_FILE $psk_bad"; fi
      if [ -n "$bad" ]; then
        :
      elif ! [[ $endpoint =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3}):([0-9]{1,5})$ ]]; then
        bad="endpoint '$endpoint' is not IPv4:port"
      else
        for octet in 1 2 3 4; do
          if (( 10#${BASH_REMATCH[octet]} > 255 )); then bad="endpoint '$endpoint' has an octet over 255"; fi
        done
        if (( 10#${BASH_REMATCH[5]} < 1 || 10#${BASH_REMATCH[5]} > 65535 )); then bad="endpoint '$endpoint' has a port outside 1..65535"; fi
      fi
      if [ -n "$bad" ]; then
        if [ "$fw" = iptables ]; then udp_close; fi
        echo "site-tunnel-rules: $bad: the tunnel stays closed" >&2
        exit 1
      fi
      peer_ip="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}.${BASH_REMATCH[4]}"
      if [ "$fw" = iptables ]; then
        udp_in "$peer_ip"              # admission final before the peer exists
        jump_udp
        echo "site-tunnel-rules: UDP $SEAM_PORT admitted from $peer_ip only"
      fi
      psk=()
      while IFS= read -r a; do psk+=("$a"); done < <(psk_args)
      "$SEAM_WG" set "$SEAM_IF" peer "$key" allowed-ips "$SEAM_PEER_ADDR/32" endpoint "$endpoint" persistent-keepalive 25 ${psk[@]+"${psk[@]}"}
      # When the peer was configured (the check allows a grace after a reload).
      if [ -n "${SEAM_STAMP_FILE:-}" ]; then date +%s > "$SEAM_STAMP_FILE" 2>/dev/null || true; fi
      if [ "${#psk[@]}" -gt 0 ]; then echo "site-tunnel-rules: peer configured with a preshared key"; else echo "site-tunnel-rules: peer configured"; fi
    else
      if [ "$fw" = iptables ]; then udp_close; fi
      echo "site-tunnel-rules: no peer enrolled (missing $SEAM_PEER_KEY_FILE or $SEAM_PEER_ENDPOINT_FILE): the tunnel stays closed"
    fi
    ;;
  peer-down)
    remove_peers
    if [ "$fw" = iptables ]; then udp_close; fi
    ;;
  teardown)
    remove_peers
    if [ "$fw" = iptables ]; then
      udp_close
      vmctl_unguard
      unguard_guests
      while ipt -D INPUT -i "$SEAM_IF" -m comment --comment "$comment" -j "$chain" 2>/dev/null; do :; done
      while ipt -D FORWARD -i "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
      while ipt -D FORWARD -o "$SEAM_IF" -m comment --comment "$comment" -j DROP 2>/dev/null; do :; done
      drop_chain "$chain"
    fi
    ;;
  *) echo "usage: site-tunnel-rules fence-up|fence-closed|peer-up|peer-down|teardown" >&2; exit 2 ;;
esac
