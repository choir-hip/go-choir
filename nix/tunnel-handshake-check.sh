# The seam's handshake check (Station Q1; nix/choir-site-seam.nix runs it from a
# timer on both hosts). It fails loudly when the newest WireGuard handshake with
# the peer is older than SEAM_HANDSHAKE_MAX seconds (180: persistent keepalive is
# 25 s and WireGuard re-handshakes every two minutes), or when there has been
# none. A preshared key that differs between the two hosts gives NO handshake at
# all, so this check is also the proof that both ends hold the same key.
# With no peer configured the tunnel is closed on purpose: it says so and passes.
#   SEAM_WG  the wg program   SEAM_IF  the interface
#   SEAM_HANDSHAKE_MAX  the bound in seconds (default 180)
#   SEAM_NOW  the clock in epoch seconds (tests only; default: now)
set -u
max=${SEAM_HANDSHAKE_MAX:-180}
now=${SEAM_NOW:-$(date +%s)}
peers=$("$SEAM_WG" show "$SEAM_IF" peers 2>/dev/null) || peers=""
if [ -z "$peers" ]; then
  echo "go-choir-tunnel-handshake-check: no peer is configured: the tunnel is closed, nothing to check"
  exit 0
fi
newest=0
while IFS=$'\t' read -r _ ts; do
  ts=${ts//[^0-9]/}
  if [ -n "$ts" ] && [ "$ts" -gt "$newest" ]; then newest=$ts; fi
done < <("$SEAM_WG" show "$SEAM_IF" latest-handshakes 2>/dev/null)
if [ "$newest" -eq 0 ]; then
  echo "go-choir-tunnel-handshake-check: a peer is configured and there has NEVER been a handshake. The other host is down or unreachable, its key or endpoint is wrong, or the two preshared keys differ (a mismatch gives no handshake): compare with scripts/choir-seam-psk status on both ends; fallback: remove the preshared key on both and reload." >&2
  exit 1
fi
age=$(( now - newest ))
if [ "$age" -gt "$max" ]; then
  echo "go-choir-tunnel-handshake-check: the last handshake was ${age} s ago (bound ${max} s). The other host is down, or the two preshared keys differ: compare with scripts/choir-seam-psk status on both ends; fallback: remove the preshared key on both and reload." >&2
  exit 1
fi
echo "go-choir-tunnel-handshake-check: last handshake ${age} s ago (bound ${max} s)"
