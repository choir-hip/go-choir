#!/usr/bin/env bash
# Tests for scripts/choir-state-gate (B2-2, docs/reference/HOME-STATE-LAYOUT.md,
# "The gate and the marker").
#
#   scripts/test-choir-state-gate.sh
#
# FAILURE LIST (written before the script; each is a way home would start on a
# wrong or empty state directory, or the fence could not read what it needs):
#   G1 a marker that is missing, empty, not JSON, or not an object passes
#   G2 a marker missing any of schema, site_id, epoch, phase, from_snapshot, at
#      passes; epoch that is not a non-negative integer passes; schema other than 1 passes
#   G3 phase other than "home" passes (the gate is the home's gate; "quiesced" and "site"
#      are the planned switch's later phases and are refused here until that station
#      adds them to this one file)
#   G4 a marker naming another site passes
#   G5 a marker not readable by every user (the PostgreSQL fence reads it as the
#      database's own user), or writable by group or others, passes
#   G6 the state root that is not 0755 root, or a marker not owned by root, passes
#   G7 (Linux, btrfs) a state root that is a plain directory of the root filesystem,
#      or not a mount point, or not a subvolume root, passes
#   G8 the gate creates a directory when it refuses (it must make nothing on a failure)
#   G9 on success the trees are made with their modes and numeric owners (postgres 71)
#   F1 the fence admits a copy it must refuse: a phase the verb does not admit (postgres:
#      home and promoting only; vmctl: home only), another site, a missing or unparseable
#      claim, or a left marker at or above the claim's epoch (equal, above, malformed, a
#      left.json that is a directory or a link, a role directory that cannot be read)
#   F2 the fence refuses a copy it must admit: a left marker below the epoch, no left marker,
#      no role directory (that is the first window: nothing has ever left)
#   F3 the fence writes something, or an unknown verb is accepted
#   F4 (Linux, btrfs) the fence admits a state that is mounted read-only
# Tiers: A (any host with bash and jq: G1 to G6, G8, G9 in a scratch root with the mount
# checks switched off by the seam below), B (Linux, root, mkfs.btrfs, losetup: G7).
# A skipped tier prints one SKIPPED line and proves nothing.
set -u
cd "$(dirname "$0")/.." || exit 1
G="$PWD/scripts/choir-state-gate"
fails=0
pass() { printf 'ok   %s\n' "$1"; }
bad() { printf 'FAIL %s: %s\n' "$1" "$2"; fails=$((fails + 1)); }
command -v jq >/dev/null 2>&1 || { echo "SKIPPED: jq is not on PATH (nothing proved)"; exit 0; }
bash -n "$G" 2>/dev/null && pass "G0 syntax" || bad "G0 syntax" "bash -n failed or the script is missing"

W="$(mktemp -d)"; trap 'rm -rf "$W"' EXIT
R="$W/state"
fresh() { rm -rf "$R"; mkdir -p "$R"; chmod 0755 "$R"; }
marker() { # json
  printf '%s\n' "$1" > "$R/.choir-home.json"; chmod 0644 "$R/.choir-home.json"
}
GOOD='{"schema":1,"site_id":"node-b","epoch":3,"phase":"home","from_snapshot":"","at":"2026-12-07T10:00:00Z"}'
# the seams: no mount check (tier A), the owner check against this user, no chown
run() { HSG_TREES="postgresql:755:71:71 postgresql/17:700:71:71 auth:750:0:0 mail:700:0:0 platform-artifacts:750:0:0 front-importance:755:0:0 gateway:750:0:0 vmctl:750:0:0" HSG_ROOT="$R" HSG_SITE_ID="node-b" HSG_NO_MOUNT_CHECK=1 HSG_OWNER="$(id -u)" HSG_NO_CHOWN=1 "$G" "$@" 2>&1; }
expect() { # name want-rc
  local n="$1" want="$2" out rc
  out="$(run check)"; rc=$?
  [ "$rc" = "$want" ] && pass "$n" || bad "$n" "rc=$rc want=$want: $(printf '%s' "$out" | tail -1)"
}
fresh; marker "$GOOD";                                   expect "G0 a good marker passes" 0
fresh;                                                   expect "G1 a missing marker refuses" 1
fresh; : > "$R/.choir-home.json"; chmod 644 "$R/.choir-home.json"; expect "G1 an empty marker refuses" 1
fresh; marker 'not json';                                expect "G1 a marker that is not JSON refuses" 1
fresh; marker '[1,2]';                                   expect "G1 a marker that is not an object refuses" 1
for k in schema site_id epoch phase from_snapshot at; do
  fresh; marker "$(printf '%s' "$GOOD" | jq -c "del(.$k)")"; expect "G2 a marker without $k refuses" 1
done
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.epoch=-1')";    expect "G2 a negative epoch refuses" 1
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.epoch="3"')";   expect "G2 a string epoch refuses" 1
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.epoch=1.5')";   expect "G2 a fractional epoch refuses" 1
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.schema=2')";    expect "G2 another schema refuses" 1
for ph in site quiesced '' moving; do
  fresh; marker "$(printf '%s' "$GOOD" | jq -c --arg p "$ph" '.phase=$p')"; expect "G3 phase '$ph' refuses" 1
done
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.site_id="node-a"')"; expect "G4 another site refuses" 1
fresh; marker "$GOOD"; chmod 0600 "$R/.choir-home.json";   expect "G5 a marker the database user cannot read refuses" 1
fresh; marker "$GOOD"; chmod 0664 "$R/.choir-home.json";   expect "G5 a group-writable marker refuses" 1
fresh; marker "$GOOD"; chmod 0646 "$R/.choir-home.json";   expect "G5 a world-writable marker refuses" 1
fresh; marker "$GOOD"; chmod 0700 "$R";                    expect "G6 a state root the database user cannot traverse refuses" 1
fresh; marker "$GOOD"; chmod 0775 "$R";                    expect "G6 a group-writable state root refuses" 1
# G8: a refusal makes nothing
fresh; marker 'not json'; before="$(find "$R" | sort | sha256sum)"; run ensure >/dev/null; after="$(find "$R" | sort | sha256sum)"
[ "$before" = "$after" ] && pass "G8 a refusal makes no directory" || bad "G8" "the tree changed on a refusal"
# G8: a tree name that climbs out, is absolute or is empty is refused, and nothing is made
for bad_name in '../x:755:0:0' '/abs:755:0:0' 'a/../b:755:0:0' ':755:0:0' 'a//b:755:0:0'; do
  fresh; marker "$GOOD"; before="$(find "$W" | sort | sha256sum)"
  HSG_TREES="$bad_name" HSG_ROOT="$R" HSG_SITE_ID=node-b HSG_NO_MOUNT_CHECK=1 HSG_OWNER="$(id -u)" HSG_NO_CHOWN=1 "$G" ensure >/dev/null 2>&1; rc=$?
  after="$(find "$W" | sort | sha256sum)"
  [ "$rc" = 1 ] && [ "$before" = "$after" ] && pass "G8 tree name '$bad_name' refused, nothing made" || bad "G8 tree name '$bad_name'" "rc=$rc"
done
# G9: ensure makes the trees with the modes the table names
fresh; marker "$GOOD"; out="$(run ensure)"; rc=$?
if [ "$rc" = 0 ]; then
  m="$(cd "$R" && stat -c '%a' postgresql postgresql/17 auth mail platform-artifacts front-importance gateway vmctl 2>/dev/null | tr '\n' ' ' || stat -f '%Lp' postgresql postgresql/17 auth mail platform-artifacts front-importance gateway vmctl | tr '\n' ' ')"
  [ "$m" = "755 700 750 700 750 755 750 750 " ] && pass "G9 the trees are made with their modes" || bad "G9 modes" "$m"
else bad "G9 ensure" "rc=$rc $(printf '%s' "$out" | tail -1)"; fi
fresh; marker "$GOOD"; run ensure >/dev/null; m1="$(find "$R" | sort | sha256sum)"; run ensure >/dev/null; m2="$(find "$R" | sort | sha256sum)"
[ "$m1" = "$m2" ] && pass "G9 ensure is idempotent" || bad "G9 idempotent" "differs"

# ---- the fence ----
RD="$W/role"
frun() { # verb [env...]
  local v="$1"; shift
  env HSG_ROOT="$R" HSG_SITE_ID=node-b HSG_NO_MOUNT_CHECK=1 HSG_ROLE_DIR="$RD" "$@" "$G" fence "$v" 2>&1
}
fexpect() { # name want-rc verb [env...]
  local n="$1" want="$2" v="$3" out rc; shift 3
  out="$(frun "$v" "$@")"; rc=$?
  [ "$rc" = "$want" ] && pass "$n" || bad "$n" "rc=$rc want=$want: $(printf '%s' "$out" | tail -1)"
}
rm -rf "$RD"
fresh; marker "$GOOD"
fexpect "F2 no role directory: postgres admitted" 0 postgres
fexpect "F2 no role directory: vmctl admitted" 0 vmctl
mkdir -p "$RD"; chmod 0755 "$RD"
fexpect "F2 an empty role directory admits" 0 postgres
printf '{"epoch":2,"snapshot":"x"}\n' > "$RD/left.json"
fexpect "F2 a left marker below the claim's epoch (2 < 3) admits postgres" 0 postgres
fexpect "F2 a left marker below the claim's epoch admits vmctl" 0 vmctl
printf '{"epoch":3}\n' > "$RD/left.json"
fexpect "F1 a left marker at the claim's epoch refuses postgres" 1 postgres
fexpect "F1 a left marker at the claim's epoch refuses vmctl" 1 vmctl
printf '{"epoch":9}\n' > "$RD/left.json"
fexpect "F1 a left marker above the claim's epoch refuses" 1 postgres
printf 'not json' > "$RD/left.json"
fexpect "F1 a malformed left marker refuses (not read as absent)" 1 postgres
printf '{"epoch":-1}\n' > "$RD/left.json"
fexpect "F1 a negative left epoch refuses" 1 postgres
printf '{"epoch":"2"}\n' > "$RD/left.json"
fexpect "F1 a string left epoch refuses" 1 postgres
rm -f "$RD/left.json"; mkdir "$RD/left.json"
fexpect "F1 a left.json that is a directory refuses" 1 postgres
rmdir "$RD/left.json"; printf '{"epoch":1}\n' > "$W/elsewhere.json"; ln -s "$W/elsewhere.json" "$RD/left.json"
fexpect "F1 a left.json that is a link refuses" 1 postgres
rm -f "$RD/left.json"
if [ "$(id -u)" != 0 ]; then
  printf '{"epoch":0}\n' > "$RD/left.json"; chmod 000 "$RD"
  fexpect "F1 a role directory that cannot be read refuses (cannot rule a left marker out)" 1 postgres
  chmod 755 "$RD"; rm -f "$RD/left.json"
else echo "SKIPPED F1 unreadable role directory: root reads every directory"; fi
rm -rf "$RD"; : > "$RD"
fexpect "F1 a role path that is a file refuses" 1 postgres
rm -f "$RD"
# phases
for ph in promoting; do
  fresh; marker "$(printf '%s' "$GOOD" | jq -c --arg p "$ph" '.phase=$p')"
  fexpect "F2 phase $ph admits postgres" 0 postgres
  fexpect "F1 phase $ph does not admit vmctl" 1 vmctl
done
for ph in quiesced site moving '' Home; do
  fresh; marker "$(printf '%s' "$GOOD" | jq -c --arg p "$ph" '.phase=$p')"
  fexpect "F1 phase '$ph' refuses postgres" 1 postgres
  fexpect "F1 phase '$ph' refuses vmctl" 1 vmctl
done
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.site_id="node-a"')"; fexpect "F1 another site refuses" 1 postgres
fresh;                                   fexpect "F1 a missing claim refuses" 1 postgres
fresh; marker 'not json';                fexpect "F1 an unparseable claim refuses" 1 postgres
fresh; marker "$(printf '%s' "$GOOD" | jq -c '.epoch=-1')"; fexpect "F1 a negative claim epoch refuses" 1 postgres
fresh; marker "$(printf '%s' "$GOOD" | jq -c 'del(.phase)')"; fexpect "F1 a claim without a phase refuses" 1 postgres
fresh; marker "$GOOD"; rm -f "$R/.choir-home.json"; ln -s "$W/elsewhere.json" "$R/.choir-home.json"
fexpect "F1 a claim that is a link refuses" 1 postgres
fexpect "F3 an unknown verb is refused with usage" 2 mysql
fexpect "F3 no verb is refused with usage" 2 ""
fresh; marker "$GOOD"; before="$(find "$R" "$W/role" 2>/dev/null | sort | xargs ls -ld 2>/dev/null | sha256sum)"
frun postgres >/dev/null; frun vmctl >/dev/null
after="$(find "$R" "$W/role" 2>/dev/null | sort | xargs ls -ld 2>/dev/null | sha256sum)"
[ "$before" = "$after" ] && pass "F3 the fence changes nothing" || bad "F3" "the tree changed"

# ---- tier B ----
if [ "$(uname -s)" = Linux ] && [ "$(id -u)" = 0 ] && command -v mkfs.btrfs >/dev/null && command -v losetup >/dev/null; then
  IMG="$(mktemp "${TMPDIR:-/tmp}/hsg-img.XXXXXX")"; MNT="$(mktemp -d "${TMPDIR:-/tmp}/hsg-mnt.XXXXXX")"
  truncate -s 512M "$IMG"; mkfs.btrfs -q "$IMG"; LOOP="$(losetup --find --show "$IMG")"
  cleanup_b() { umount "$MNT" 2>/dev/null; losetup -d "$LOOP" 2>/dev/null; rm -rf "$IMG" "$MNT"; }
  trap 'cleanup_b; rm -rf "$W"' EXIT
  mount "$LOOP" "$MNT"
  btrfs subvolume create "$MNT/state" >/dev/null; chmod 0755 "$MNT/state"
  printf '%s\n' "$GOOD" > "$MNT/state/.choir-home.json"; chmod 0644 "$MNT/state/.choir-home.json"
  runb() { HSG_ROOT="$1" HSG_SITE_ID=node-b "$G" check 2>&1; }
  mkdir -p "$W/plain"; chmod 0755 "$W/plain"; printf '%s\n' "$GOOD" > "$W/plain/.choir-home.json"; chmod 0644 "$W/plain/.choir-home.json"
  runb "$W/plain" >/dev/null && bad "G7 a plain directory passes" "rc=0" || pass "G7 a plain directory refuses"
  runb "$MNT/state" >/dev/null && bad "G7 not a mount point passes" "rc=0" || pass "G7 a subvolume that is not mounted at the root refuses"
  mkdir -p "$W/sub"; mount -o subvol=state "$LOOP" "$W/sub"
  runb "$W/sub" >/dev/null && pass "G7 the mounted subvolume passes" || bad "G7 the mounted subvolume" "refused: $(runb "$W/sub" | tail -1)"
  # F4: the fence refuses a state mounted read-only, and admits it read-write
  fb() { HSG_ROOT="$W/sub" HSG_SITE_ID=node-b HSG_ROLE_DIR="$W/role-none" "$G" fence postgres 2>&1; }
  fb >/dev/null && pass "F4 a read-write mounted state admits" || bad "F4 read-write" "$(fb | tail -1)"
  mount -o remount,ro "$W/sub" 2>/dev/null
  fb >/dev/null && bad "F4 a read-only state admits" "rc=0" || pass "F4 a read-only state refuses"
  mount -o remount,rw "$W/sub" 2>/dev/null
  mkdir -p "$W/plain2"; printf '%s\n' "$GOOD" > "$W/plain2/.choir-home.json"
  HSG_ROOT="$W/plain2" HSG_SITE_ID=node-b HSG_ROLE_DIR="$W/role-none" "$G" fence postgres >/dev/null 2>&1 && bad "F4 an unmounted directory admits" "rc=0" || pass "F4 a directory that is not a mount point refuses"
  umount "$W/sub"
else
  echo "SKIPPED tier B: needs Linux, root, mkfs.btrfs and losetup (nothing proved for G7)"
fi
if [ "$fails" = 0 ]; then echo "test-choir-state-gate: all run checks passed"; exit 0; fi
echo "test-choir-state-gate: $fails failed"; exit 1
