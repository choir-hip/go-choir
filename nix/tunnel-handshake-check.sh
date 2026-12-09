# The seam's check (Station Q1; nix/choir-site-seam.nix runs it from a timer on
# both hosts). It fails loudly when
#   - a peer is enrolled (the peer-key file exists) and no peer is configured:
#     peer-up refused something (a malformed preshared key among the causes);
#   - a preshared-key file is present and the live peer does not hold exactly
#     that key (never shown: only "matches" or "MISSING" is printed);
#   - the newest WireGuard handshake is older than SEAM_HANDSHAKE_MAX seconds
#     (300: persistent keepalive is 25 s, WireGuard re-handshakes every two
#     minutes), or there has been none. A preshared key that differs between
#     the hosts gives NO handshake at all.
# A handshake alone does not show the key is in use (a peer without the key
# handshakes too): the second test is what shows it, on this end.
# With nothing enrolled the tunnel is closed on purpose: it says so and passes.
#   SEAM_WG  SEAM_IF  the wg program and interface
#   SEAM_HANDSHAKE_MAX  the bound in seconds (default 300)
#   SEAM_PEER_KEY_FILE SEAM_PEER_ENDPOINT_FILE  the enrollment files
#   SEAM_PSK_FILE  the preshared key file (optional)
#   SEAM_STAMP_FILE  written by peer-up: a peer set less than 30 s ago is given
#                    that long for its first handshake (a reload is not a failure)
#   SEAM_NOW  the clock in epoch seconds (tests only; default: now)
set -u
max=${SEAM_HANDSHAKE_MAX:-300}
now=${SEAM_NOW:-$(date +%s)}
me=go-choir-tunnel-handshake-check
fix="compare with scripts/choir-seam-psk status on both ends; fallback: remove the preshared key on both and reload"
peers=$("$SEAM_WG" show "$SEAM_IF" peers 2>/dev/null) || peers=""
if [ -z "$peers" ]; then
  if [ -n "${SEAM_PEER_KEY_FILE:-}" ] && { [ -e "$SEAM_PEER_KEY_FILE" ] || [ -e "${SEAM_PEER_ENDPOINT_FILE:-/nonexistent}" ]; }; then
    echo "$me: a peer is enrolled but none is configured: peer-up refused it (see journalctl -u go-choir-tunnel-peer; a malformed or wrongly-moded preshared key is a cause) or the interface is down; $fix" >&2
    exit 1
  fi
  echo "$me: no peer is enrolled: the tunnel is closed, nothing to check"
  exit 0
fi
grace=0
if [ -n "${SEAM_STAMP_FILE:-}" ] && [ -r "$SEAM_STAMP_FILE" ]; then
  st=$(tr -dc '0-9' < "$SEAM_STAMP_FILE")
  if [ -n "$st" ] && [ $(( now - st )) -ge 0 ] && [ $(( now - st )) -lt 30 ]; then grace=1; fi
fi
if [ -n "${SEAM_PSK_FILE:-}" ] && { [ -e "$SEAM_PSK_FILE" ] || [ -L "$SEAM_PSK_FILE" ]; }; then
  want=$(cat "$SEAM_PSK_FILE" 2>/dev/null) || want=""
  held=0
  while IFS=$'\t' read -r _ k; do
    if [ -n "$want" ] && [ "$k" = "$want" ]; then held=1; fi
  done < <("$SEAM_WG" show "$SEAM_IF" preshared-keys 2>/dev/null)
  if [ "$held" -ne 1 ]; then
    if [ "$grace" -eq 1 ]; then echo "$me: the peer was just set; its preshared key is not confirmed yet"; exit 0; fi
    echo "$me: a preshared key file is present but the live peer does NOT hold it (MISSING): the peer was set before the file, or the file is unusable; reload the peer ($fix)" >&2
    exit 1
  fi
  echo "$me: the live peer holds the preshared key (matches the file)"
fi
newest=0
while IFS=$'\t' read -r _ ts; do
  ts=${ts//[^0-9]/}
  if [ -n "$ts" ] && [ "$ts" -gt "$newest" ]; then newest=$ts; fi
done < <("$SEAM_WG" show "$SEAM_IF" latest-handshakes 2>/dev/null)
if [ "$newest" -eq 0 ]; then
  if [ "$grace" -eq 1 ]; then echo "$me: the peer was just set; no handshake yet"; exit 0; fi
  echo "$me: a peer is configured and there has NEVER been a handshake. The other host is down or unreachable, its key or endpoint is wrong, or the two preshared keys differ (a mismatch gives no handshake): $fix." >&2
  exit 1
fi
age=$(( now - newest ))
if [ "$age" -lt 0 ]; then
  echo "$me: the last handshake is ${age#-} s in the future: the clock stepped back; check time sync" >&2
  exit 1
fi
if [ "$age" -gt "$max" ] && [ "$grace" -eq 0 ]; then
  echo "$me: the last handshake was ${age} s ago (bound ${max} s). The other host is down, or the two preshared keys differ: $fix." >&2
  exit 1
fi
echo "$me: last handshake ${age} s ago (bound ${max} s)"
