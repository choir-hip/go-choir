#!/usr/bin/env bash
# The host proof of the podcast worker's boundaries, run as root on the host that
# will run it (Node B), BEFORE the units are enabled and again after.
#
#   scripts/proofs/podcast-worker-host.sh --selftest        (no root, no host: the harness against fakes)
#   scripts/proofs/podcast-worker-host.sh \
#     --feeds-bin P --decode-bin P --spoolcheck-bin P --parakeet P --ffmpeg P \
#     --model P --vad-model P --fence-rules FILE \
#     --feeds-props FILE --decode-props FILE \
#     [--feeds-uid 61997] [--decode-uid 61998] [--other-uid 61999] [--spool-gid 61996] \
#     [--outside-host example.com] [--key-path PATH] [--audio FILE]
#
# The props files are the evaluated serviceConfig of the real units, so the
# transient units carry the real properties, not a copy of them:
#   nix eval --json .#nixosConfigurations.go-choir-b.config.systemd.services.go-choir-podcast-worker.serviceConfig  > feeds.json
#   nix eval --json .#nixosConfigurations.go-choir-b.config.systemd.services.go-choir-podcast-decode.serviceConfig  > decode.json
#   nix eval --raw  .#nixosConfigurations.go-choir-b.config.choirPodcastWorker.fenceRules                          > fence.nft
# It needs: systemd-run, jq, nft, curl, fallocate, mkfs.ext4, mount, ip, getent,
# timeout, GNU date and stat.
#
# WHAT IT DOES TO THE HOST, all of it undone on exit (EXIT, INT, TERM and HUP run the
# same idempotent cleanup):
#   creates   /var/lib/podcast-proof.XXXXXX (a 64 MiB preallocated image, fixtures, a
#             copy of the audio), mounts the image there (loop, noexec nosuid nodev);
#             loads an nft table `choir-podcast-worker-proof` (a copy of the fence for a
#             stand-in uid, port 18443 in place of 443); adds two addresses to lo
#             (10.255.255.1 and 169.254.169.254, /32) as connection targets
#   starts    transient units `proof-<pid>-<n>` (systemd-run), as the stand-in uids
#             (default 61997 feeds, 61998 decode, 61999 other), with the REAL units'
#             properties; one `proof-<pid>-listen` (listeners on 18443-18447 of the
#             host's own address, loopback and the two lo addresses) and one
#             `proof-<pid>-decode` (the real podcast-decode on the temp spool)
#   calls     the outside host (80, 443, DNS) from the feeds uid; the host's own address
#             and loopback; nothing else. It talks to no platform, reads no operator key
#             (root only tests whether the key file exists and is readable, as a control),
#             prints no key and no address.
#   never     touches a real unit, the real spool, the real fence table, a real model
#             directory, or any file of the caller's (the audio is COPIED)
# Every refusal has a control: the same act, by the same uid at the same target, that
# SUCCEEDS with the boundary off (the property dropped, the table not loaded, the fixture
# not masked); a refusal with no control FAILS the proof ("no control"), and a refusal
# must be sub-second where it is a reject (a drop or a timeout is not the fence).
# `--selftest` runs the harness's own logic against fakes and must show a vacuous check
# failing; run it after any edit.
#
# What it cannot prove: the real feeds unit with the real key, and a deploy switch
# (those are run by hand; see the change entry). The feeds side of the hand-off is
# cmd/podcast-spoolcheck (the same SpoolEngine the feeds binary uses, on a plain client,
# against a local test server), because the guarded client refuses loopback by design;
# the redirect-to-local case is covered by internal/podcastworker netguard_test.go and
# the private/metadata/loopback cases here by IPAddressDeny, both refused at connect.
set -u

pass=0 failn=0 cleaned=0
ok() { printf 'ok   %s\n' "$1"; pass=$((pass + 1)); }
bad() { printf 'FAIL %s\n' "$1"; failn=$((failn + 1)); }
skip() { printf 'skip %s\n' "$1"; }
cleaned=0 units=() addrs=() RUN=proof-$$ TABLE=choir-podcast-worker-proof tmp= SP=
cleanup() { # idempotent: safe to run twice, from any signal
  [ "$cleaned" = 1 ] && return; cleaned=1
  local u a i
  for u in "${units[@]:-}"; do [ -n "$u" ] && systemctl stop "$u.service" >/dev/null 2>&1; done
  nft delete table inet $TABLE >/dev/null 2>&1
  for a in "${addrs[@]:-}"; do [ -n "$a" ] && ip addr del "$a/32" dev lo >/dev/null 2>&1; done
  if mountpoint -q "$SP" 2>/dev/null; then
    for i in 1 2 3; do umount "$SP" >/dev/null 2>&1 && break; sleep 1; done
    mountpoint -q "$SP" 2>/dev/null && umount -l "$SP" >/dev/null 2>&1
  fi
  # never remove the tree while the spool is still a mount point (rm would delete the spool's files); plain rm: portable
  if mountpoint -q "$SP" 2>/dev/null; then echo "cleanup: $SP is still a mount point; $tmp left in place" >&2; else rm -rf "$tmp"; fi
  rm -f "/dev/shm/$RUN-"* "/tmp/$RUN-"* 2>/dev/null
}
now_ms() { local t; t=$(date +%s%N); echo $((t / 1000000)); }

# --- the harness: every refusal is a pair, a control that must succeed and a refusal that must fail
pair() { # name "control" "refused": strings run with eval, by the same uid at the same target
  local n=$1 ctl=$2 ref=$3
  if ! eval "$ctl" >/dev/null 2>&1; then bad "$n: NO CONTROL (the act fails even with the boundary off, so a refusal would prove nothing)"; return; fi
  if eval "$ref" >/dev/null 2>&1; then bad "$n: not refused"; else ok "$n (control succeeded, refusal held)"; fi
}
pair_fast() { # as pair, and the refusal must come in under a second (a reject, not a drop or a timeout)
  local n=$1 ctl=$2 ref=$3 t0 t1
  if ! eval "$ctl" >/dev/null 2>&1; then bad "$n: NO CONTROL (the act fails even with the boundary off, so a refusal would prove nothing)"; return; fi
  t0=$(now_ms)
  if eval "$ref" >/dev/null 2>&1; then bad "$n: not refused"; return; fi
  t1=$(now_ms)
  if [ $((t1 - t0)) -lt 1000 ]; then ok "$n (control succeeded, refused in $((t1 - t0)) ms)"; else bad "$n: refused after $((t1 - t0)) ms (a drop or a timeout, not a reject)"; fi
}
allowed() { local n=$1; shift; if eval "$*" >/dev/null 2>&1; then ok "$n"; else bad "$n"; fi; }

# --- the properties of a real unit, from its evaluated serviceConfig, as systemd-run -p lines
props() { # file [keys to drop...]
  local f=$1; shift
  local drop='["Type","ExecStart","ExecStop","User","Group","SupplementaryGroups","StateDirectory","StateDirectoryMode","WorkingDirectory","LoadCredential","ReadWritePaths","Restart","RestartSec","RestartPreventExitStatus","TimeoutStopSec"'
  local k; for k in "$@"; do drop="$drop,\"$k\""; done
  jq -r --argjson drop "$drop]" 'to_entries[] | select(.key as $k | ($drop | index($k)) | not) | select(.value != []) | "\(.key)=\(if (.value|type)=="array" then (.value|join(" ")) elif .value==true then "yes" elif .value==false then "no" else (.value|tostring) end)"' "$f"
}

if [ "${1:-}" = "--selftest" ]; then
  echo "== selftest: the harness against fakes (a vacuous check must fail here)"
  pair "t1 control ok, refusal holds" "true" "false" | grep -q '^ok' && ok "selftest: a real pair passes" || bad "selftest: a real pair passes"
  out=$(pair "t2" "false" "false"); case "$out" in *"NO CONTROL"*) ok "selftest: a refusal with no control fails" ;; *) bad "selftest: a refusal with no control fails" ;; esac
  out=$(pair "t3" "true" "true"); case "$out" in *"not refused"*) ok "selftest: an act that is not refused fails" ;; *) bad "selftest: an act that is not refused fails" ;; esac
  out=$(pair_fast "t4" "true" "sleep 1.3; false"); case "$out" in *"not a reject"*) ok "selftest: a slow refusal fails the timing" ;; *) bad "selftest: a slow refusal fails the timing" ;; esac
  out=$(pair_fast "t5" "true" "false"); case "$out" in ok*) ok "selftest: a fast refusal passes the timing" ;; *) bad "selftest: a fast refusal passes the timing" ;; esac
  tmpj=$(mktemp); printf '%s' '{"Type":"simple","PrivateNetwork":true,"IPAddressDeny":["localhost","10.0.0.0/8"],"IPAddressAllow":[],"RestrictAddressFamilies":"~AF_UNIX AF_INET","MemoryMax":"2G","User":"x"}' > "$tmpj"
  got=$(props "$tmpj" IPAddressDeny | sort | tr '\n' ';')
  [ "$got" = "MemoryMax=2G;PrivateNetwork=yes;RestrictAddressFamilies=~AF_UNIX AF_INET;" ] && ok "selftest: properties convert, drops apply, empty lists vanish" || bad "selftest: properties convert (got: $got)"
  rm -f "$tmpj"
  a=$(now_ms); sleep 0.2; b=$(now_ms); [ $((b - a)) -ge 150 ] && [ $((b - a)) -lt 600 ] && ok "selftest: the millisecond clock" || bad "selftest: the millisecond clock ($((b - a)) ms)"
  st=$(mktemp -d); mkdir "$st/bin"
  for t in systemctl nft ip sleep; do printf '#!/bin/sh\nexit 0\n' > "$st/bin/$t"; done
  printf '#!/bin/sh\n[ "$(cat "%s/mounted")" = yes ]\n' "$st" > "$st/bin/mountpoint"
  printf '#!/bin/sh\n[ -e "%s/stubborn" ] && exit 1\necho no > "%s/mounted"\n' "$st" "$st" > "$st/bin/umount"
  chmod +x "$st"/bin/*
  for mode in free stubborn; do
    t="$st/t-$mode"; mkdir -p "$t/spool"; echo x > "$t/spool/f"; echo yes > "$st/mounted"; rm -f "$st/stubborn"; [ "$mode" = stubborn ] && : > "$st/stubborn"
    ( PATH="$st/bin:$PATH"; tmp=$t; SP=$t/spool; cleaned=0; units=(u); addrs=(1.2.3.4); cleanup ) >/dev/null 2>&1
    if [ "$mode" = free ]; then [ ! -e "$t" ] && ok "selftest: cleanup removes the tree once the spool is unmounted" || bad "selftest: cleanup removes the tree once the spool is unmounted"
    else [ -e "$t/spool/f" ] && ok "selftest: cleanup leaves the tree alone while the spool is still a mount point" || bad "selftest: cleanup leaves the tree alone while the spool is still a mount point"; fi
  done
  rm -rf "$st"
  printf '\n%s ok, %s failed (a selftest passes when every line above is ok)\n' "$pass" "$failn"
  [ "$failn" = 0 ]; exit $?
fi

feeds_bin= decode_bin= check_bin= parakeet= ffmpeg= model= vad= fence= fprops= dprops=
fuid=61997 duid=61998 ouid=61999 sgid=61996 outside=example.com keypath=/var/lib/go-choir/secrets/podcast-worker-api-key audio_in=
while [ $# -gt 0 ]; do
  case "$1" in
    --feeds-bin) feeds_bin=$2; shift 2 ;;
    --decode-bin) decode_bin=$2; shift 2 ;;
    --spoolcheck-bin) check_bin=$2; shift 2 ;;
    --parakeet) parakeet=$2; shift 2 ;;
    --ffmpeg) ffmpeg=$2; shift 2 ;;
    --model) model=$2; shift 2 ;;
    --vad-model) vad=$2; shift 2 ;;
    --fence-rules) fence=$2; shift 2 ;;
    --feeds-props) fprops=$2; shift 2 ;;
    --decode-props) dprops=$2; shift 2 ;;
    --feeds-uid) fuid=$2; shift 2 ;;
    --decode-uid) duid=$2; shift 2 ;;
    --other-uid) ouid=$2; shift 2 ;;
    --spool-gid) sgid=$2; shift 2 ;;
    --outside-host) outside=$2; shift 2 ;;
    --key-path) keypath=$2; shift 2 ;;
    --audio) audio_in=$2; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
for v in feeds_bin decode_bin check_bin parakeet ffmpeg model vad fence fprops dprops; do
  [ -n "${!v}" ] || { echo "missing --${v//_/-}" >&2; exit 2; }
done
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 2; }
for t in systemd-run systemctl jq nft curl fallocate mkfs.ext4 mount umount ip getent timeout stat date; do
  command -v "$t" >/dev/null || { echo "needs $t" >&2; exit 2; }
done
TRUE=$(command -v /bin/true || command -v /usr/bin/true || true)
[ -n "$TRUE" ] && [ -x "$TRUE" ] || { echo "needs a true binary (/bin/true)" >&2; exit 2; }

RUN=proof-$$
TABLE=choir-podcast-worker-proof
tmp=$(mktemp -d /var/lib/podcast-proof.XXXXXX) || exit 2
chmod 755 "$tmp"
SP="$tmp/spool"
units=() addrs=() unitn=0

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# systemd-run as a stand-in uid with the real unit's properties, one unique unit per run, every run bounded
# usage: runas PROPSFILE UID "drop,keys" [extra -p lines as arguments via EXTRA] -- cmd...
runas() {
  local f=$1 uid=$2 drop=$3; shift 4
  local args=() line name
  while IFS= read -r line; do args+=(-p "$line"); done < <(props "$f" ${drop//,/ })
  unitn=$((unitn + 1)); name="$RUN-$unitn"; units+=("$name")
  timeout "${RUNTO:-120}" systemd-run --quiet --wait --pipe --collect --unit="$name" -p "User=$uid" -p "Group=$uid" -p "SupplementaryGroups=$sgid" -p DynamicUser=no \
    -p "ReadWritePaths=$tmp /dev/shm /tmp" "${EXTRA[@]}" "${args[@]}" -- "$@"
}
EXTRA=()
feeds()   { runas "$fprops" "$fuid" "${DROP:-}" -- "$@"; }       # the real feeds properties
decode()  { runas "$dprops" "$duid" "${DROP:-}" -- "$@"; }       # the real decode properties
# the same uid with a property off: the controls
feeds_off()  { DROP="$1" feeds "${@:2}"; }
decode_off() { DROP="$1" decode "${@:2}"; }
decode_mask() { EXTRA=(-p "InaccessiblePaths=$1"); decode "${@:2}"; local rc=$?; EXTRA=(); return $rc; }
tcpc() { timeout 5 bash -c "exec 3<>/dev/tcp/$1/$2"; }          # connect only
FEEDS_NET="IPAddressDeny,IPAddressAllow"
DEC_NET="PrivateNetwork,RestrictAddressFamilies,IPAddressDeny,IPAddressAllow"

echo "== fixtures: listeners on the host's own address, loopback and two lo addresses"
OWN=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src") print $(i+1)}')
[ -n "$OWN" ] || { echo "cannot find this host's own address" >&2; exit 2; }
PRIV=10.255.255.1; META=169.254.169.254
for a in $PRIV $META; do
  if ip addr add "$a/32" dev lo >/dev/null 2>&1; then addrs+=("$a"); else echo "cannot add $a to lo (is it already there?)" >&2; exit 2; fi
done
unitn=$((unitn + 1)); L="$RUN-listen"; units+=("$L")
systemd-run --quiet --collect --unit="$L" -- "$check_bin" --listen "$OWN:18443,$OWN:18444,127.0.0.1:18445,$PRIV:18446,$META:18447" --for 900s
sleep 1
allowed "listeners are up (root connects to all five)" "tcpc $OWN 18443 && tcpc $OWN 18444 && tcpc 127.0.0.1 18445 && tcpc $PRIV 18446 && tcpc $META 18447"

echo "== the feeds user's fence (a stand-in uid; the proof table allows 18443 where the real one allows 443)"
sed -e "s/\"go-choir-podcast-worker\"/$fuid/g" -e "s/choir-podcast-worker/$TABLE/g" -e '/oifname "lo" tcp dport/s/{ 443 }/{ 18443 }/' "$fence" > "$tmp/fence.nft"
nft -c -f "$tmp/fence.nft" && ok "the ruleset is accepted by nft -c" || bad "the ruleset is accepted by nft -c"
# phase A: no table. Every target connects for the feeds uid: these are the controls, taken
# before the table exists and kept for the refusals below.
declare -A CTLA
real_ports=()
for port in 22 80 8082 8084 8086 8087; do tcpc "$OWN" "$port" 2>/dev/null && real_ports+=("$port"); done
ctl_a() { feeds_off "$FEEDS_NET" bash -c "exec 3<>/dev/tcp/$1/$2"; }
for t in "$OWN:18443" "$OWN:18444" "127.0.0.1:18445" "$PRIV:18446" "$META:18447" $(for p in "${real_ports[@]:-}"; do [ -n "$p" ] && echo "$OWN:$p"; done); do
  if ctl_a "${t%:*}" "${t#*:}" >/dev/null 2>&1; then CTLA[$t]=ok; ok "control (no fence): the feeds uid connects to ${t/$OWN/own-address}"; else CTLA[$t]=no; bad "control (no fence): the feeds uid cannot connect to ${t/$OWN/own-address}"; fi
done
OUTIP=$(getent ahostsv4 "$outside" | awk '{print $1; exit}')
t0=$(now_ms); feeds_off "$FEEDS_NET" bash -c "exec 3<>/dev/tcp/$OUTIP/8080" 2>/dev/null; rc8=$?; t1=$(now_ms)
if [ $rc8 = 0 ] || [ $((t1 - t0)) -ge 1500 ]; then slow_ctl=ok; else slow_ctl=no; fi
nft -f "$tmp/fence.nft" && ok "the proof table loads" || bad "the proof table loads"
# phase B: the table is loaded and the real IPAddress properties are off, so a refusal here is the FENCE's
fence_ref() { feeds_off "$FEEDS_NET" bash -c "exec 3<>/dev/tcp/$1/$2" 2>/dev/null; }
allowed "own address, the allowed port (18443; 443 on the host): allowed under the fence" "fence_ref $OWN 18443"
pair_fast "own address, another port (18444): rejected by the fence" '[ "${CTLA[$OWN:18444]}" = ok ]' "fence_ref $OWN 18444"
pair_fast "loopback (18445): rejected by the fence" '[ "${CTLA[127.0.0.1:18445]}" = ok ]' "fence_ref 127.0.0.1 18445"
for port in "${real_ports[@]:-}"; do [ -n "$port" ] && pair_fast "own address :$port (a real listener): rejected by the fence" "[ \"\${CTLA[$OWN:$port]}\" = ok ]" "fence_ref $OWN $port"; done
allowed "outside :443 allowed for the feeds uid (a name resolved by the uid)" "feeds curl -sS -m 10 -o /dev/null https://$outside/"
allowed "outside :80 allowed" "feeds curl -sS -m 10 -o /dev/null http://$outside/"
allowed "DNS allowed" "feeds getent hosts $outside"
pair_fast "another outside port (8080): rejected by the fence at once (control: unfenced it connects or hangs)" "[ $slow_ctl = ok ]" "fence_ref $OUTIP 8080"
# phase C: no table, the real IPAddress properties on: refusals here are IPAddressDeny's, at connect
nft delete table inet $TABLE >/dev/null 2>&1
ip_ref() { feeds bash -c "exec 3<>/dev/tcp/$1/$2" 2>/dev/null; }
pair_fast "loopback: refused by IPAddressDeny (localhost)" '[ "${CTLA[127.0.0.1:18445]}" = ok ]' "ip_ref 127.0.0.1 18445"
pair_fast "a private range (10/8): refused by IPAddressDeny" "[ \"\${CTLA[$PRIV:18446]}\" = ok ]" "ip_ref $PRIV 18446"
pair_fast "the metadata address (link-local): refused by IPAddressDeny" "[ \"\${CTLA[$META:18447]}\" = ok ]" "ip_ref $META 18447"
echo "   (a redirect to a local address is the guarded client's: internal/podcastworker netguard_test.go; here it would be refused at connect by the cases above)"

echo "== the spool image"
mkdir -p "$SP"
mb=64
fallocate -l ${mb}M "$tmp/spool.img" && ok "preallocated with fallocate" || bad "preallocated with fallocate"
blocks=$(stat -c %b "$tmp/spool.img"); bsz=$(stat -c %B "$tmp/spool.img")
[ $((blocks * bsz)) -ge $((mb * 1024 * 1024)) ] && ok "the image is allocated, not sparse ($((blocks * bsz / 1048576)) MiB on disk)" || bad "the image is sparse"
before=$(df --output=avail -B1M "$tmp" | tail -n 1 | tr -d ' ')
mkfs.ext4 -q -F -m 0 "$tmp/spool.img"
mount -o loop,nodev,nosuid,noexec "$tmp/spool.img" "$SP" && ok "mounted noexec nosuid nodev" || bad "mounted"
chown root:$sgid "$SP"; chmod 2750 "$SP"
mkdir -p "$SP/in" "$SP/out" "$SP/work"
chown $fuid:$sgid "$SP/in"; chmod 2750 "$SP/in"
chown $duid:$sgid "$SP/out"; chmod 2750 "$SP/out"
chown $duid:$sgid "$SP/work"; chmod 2700 "$SP/work"
cp "$TRUE" "$tmp/t"; chmod 755 "$tmp/t"; cp "$TRUE" "$SP/work/t"; chown $duid "$SP/work/t"; chmod 755 "$SP/work/t"
pair "nothing in the spool can be executed (noexec): the same binary, the same uid" "decode $tmp/t" "decode $SP/work/t"
pair "feeds cannot write out/ (control: feeds writes in/)" "feeds sh -c 'echo x > $SP/in/f'" "feeds sh -c 'echo x > $SP/out/f'"
pair "decode cannot create in in/ (control: decode creates in out/)" "decode sh -c 'echo r > $SP/out/r'" "decode sh -c 'echo x > $SP/in/g'"
pair "decode cannot rewrite feeds' file (control: decode appends to its own)" "decode sh -c 'echo y >> $SP/out/r'" "decode sh -c 'echo y >> $SP/in/f'"
pair "decode cannot delete in in/ (control: decode deletes its own)" "decode sh -c 'echo z > $SP/out/z; rm $SP/out/z'" "decode rm $SP/in/f"
allowed "decode reads feeds' file (the hand-off direction)" "decode cat $SP/in/f"
allowed "feeds reads decode's result" "feeds cat $SP/out/r"
pair "feeds cannot delete decode's result (control: feeds deletes its own file)" "feeds sh -c 'echo q > $SP/in/q; rm $SP/in/q'" "feeds rm $SP/out/r"
pair "feeds cannot list work/ (control: feeds lists out/)" "feeds ls $SP/out" "feeds ls $SP/work"
if decode sh -c "dd if=/dev/zero of=$SP/work/fill bs=1M 2>/dev/null"; then bad "filling the spool fails at its bound (it did not)"; else ok "filling the spool fails at its bound (control: small writes above succeeded)"; fi
after=$(df --output=avail -B1M "$tmp" | tail -n 1 | tr -d ' ')
[ $((before - after)) -le 8 ] && [ $((after - before)) -le 8 ] && ok "the host's free space is unchanged by a full spool (beyond the preallocation)" || bad "the host's free space moved by $((before - after)) MiB"
rm -f "$SP/in/f" "$SP/out/r" "$SP/work/fill" "$SP/work/t"

echo "== decode's isolation (the real properties, and the same uid with each one off)"
pair_fast "decode cannot reach the network (control: the same uid with the network properties off reaches loopback :18445)" "decode_off $DEC_NET bash -c 'exec 3<>/dev/tcp/127.0.0.1/18445'" "decode bash -c 'exec 3<>/dev/tcp/127.0.0.1/18445'"
mkdir -p "$tmp/fx/secret"; echo fixture > "$tmp/fx/secret/key"; chmod 755 "$tmp/fx" "$tmp/fx/secret"; chmod 644 "$tmp/fx/secret/key"
pair "InaccessiblePaths hides a path (a readable fixture: the same uid reads it without the property)" "decode_off InaccessiblePaths cat $tmp/fx/secret/key" "decode_mask $tmp/fx/secret cat $tmp/fx/secret/key"
if [ -e "$keypath" ]; then skip "the real key file: a root-only file has no control for a uid; the fixture above proves the mechanism"; fi
n_vis=$(decode_off ProtectProc sh -c 'ls /proc | grep -c "^[0-9]"' 2>/dev/null || echo 0); n_inv=$(decode sh -c 'ls /proc | grep -c "^[0-9]"' 2>/dev/null || echo 999)
[ "${n_vis:-0}" -gt "${n_inv:-999}" ] && [ "${n_inv:-999}" -le 10 ] && ok "ProtectProc=invisible: decode sees $n_inv processes (control, the same uid without it: $n_vis)" || bad "ProtectProc: $n_inv vs $n_vis"
decode_off PrivateIPC sh -c "echo x > /dev/shm/$RUN-a" >/dev/null 2>&1; decode sh -c "echo x > /dev/shm/$RUN-b" >/dev/null 2>&1
[ -e "/dev/shm/$RUN-a" ] && [ ! -e "/dev/shm/$RUN-b" ] && ok "PrivateIPC: a write to /dev/shm by decode is invisible to the host (control: without it the host sees it)" || bad "PrivateIPC: /dev/shm"
pair "/tmp is a capped tmpfs (control: the same uid fills 80 MiB of the host's /tmp without the cap)" "decode_off TemporaryFileSystem sh -c 'dd if=/dev/zero of=/tmp/$RUN-c bs=1M count=80 2>/dev/null; rc=\$?; rm -f /tmp/$RUN-c; exit \$rc'" "decode sh -c 'dd if=/dev/zero of=/tmp/$RUN-d bs=1M count=80 2>/dev/null'"

echo "== one transcription through the real hand-off"
audio="$tmp/audio.mp3"
if [ -n "$audio_in" ]; then cp "$audio_in" "$audio"; else "$ffmpeg" -loglevel error -y -f lavfi -i "sine=frequency=440:duration=3" "$audio"; fi
chmod 644 "$audio"
dargs=()
while IFS= read -r line; do dargs+=(-p "$line"); done < <(props "$dprops")
unitn=$((unitn + 1)); D="$RUN-decode"; units+=("$D")
systemd-run --quiet --collect --unit="$D" -p "User=$duid" -p "Group=$duid" -p "SupplementaryGroups=$sgid" -p DynamicUser=no \
  -p "ReadWritePaths=$SP" "${dargs[@]}" -- "$decode_bin" --spool-dir "$SP" --ffmpeg "$ffmpeg" --parakeet "$parakeet" \
  --model "$model" --vad-model "$vad" --poll 1s
for i in 1 2 3 4 5 6 7 8 9 10; do [ -e "$SP/out/alive" ] && break; sleep 1; done
[ -e "$SP/out/alive" ] && ok "the decode side's heartbeat appears" || bad "the decode side's heartbeat appears"
out=$(RUNTO=330 DROP="IPAddressDeny,IPAddressAllow,RestrictAddressFamilies" feeds "$check_bin" --spool-dir "$SP" --audio "$audio" --timeout 300s 2>"$tmp/check.err")
rc=$?
if [ $rc -eq 0 ] && printf '%s' "$out" | jq -e '.track_bytes > 0 and .file_seconds > 0 and (.engine | length) > 0' >/dev/null 2>&1; then
  ok "a job went feeds-side -> spool -> decode -> spool -> feeds-side (result: $out)"
else
  bad "the transcription through the spool (rc=$rc; $(head -c 300 "$tmp/check.err"))"
fi
for i in 1 2 3 4 5 6 7 8 9 10; do
  left=$(find "$SP/in" "$SP/out" "$SP/work" -mindepth 1 ! -name alive | wc -l)
  [ "$left" = 0 ] && break; sleep 1
done
[ "$left" = 0 ] && ok "the spool is empty afterwards (but for the heartbeat)" || bad "the spool holds $left entries afterwards"
systemctl stop "$D.service" >/dev/null 2>&1

echo "== the spool is unmounted and removed"
umount "$SP" && ok "unmounted" || bad "unmounted"
rm -f "$tmp/spool.img"
[ ! -e "$tmp/spool.img" ] && ok "the image is removed" || bad "the image is removed"

echo
echo "podcast-worker-host: $pass ok, $failn failed"
[ "$failn" = 0 ]
