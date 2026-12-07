#!/usr/bin/env bash
# Tests for scripts/home-state-move (--check, --rehearse, --cleanup, and the move:
# --plan, --move, --verify, --open, --rollback, --status).
#
#   scripts/test-home-state-move.sh
#
# FAILURE LIST (written before the script; every line was a defect to catch):
#   T1  the script has a syntax error, or --move/--rollback do something
#   T2  a mode runs inside the 02:25-03:05 UTC window (rehearse), or an
#       unknown flag is accepted
#   T3  the exclusion of a tree's named children (the file store's key files
#       and its derived index) is wrong: the stats count them, or the copy takes them
#   T4  a symlink out of a tree, an absolute link into a tree the move leaves
#       behind, or a link into the Nix store is not told apart
#   T5  a mount under a tree is not found from mountinfo
#   T6  (btrfs) --check passes on a tree with a nocow file, a nested
#       subvolume or a symlink that leaves the tree
#   T7  (btrfs) --rehearse leaves a snapshot, a subvolume, a namespace or the
#       scratch directory behind after success, after a failure, or after a
#       killed run followed by --cleanup
#   T8  (btrfs) the rehearsal's copy differs from the snapshot (counts, bytes,
#       owners and modes) and it still says it passed; the old paths change
#   T9  (btrfs) a copy that cannot be a reflink falls back to a byte copy
#   T11 the throwaway server is started on a copy that holds a link leaving it (a planted
#       tablespace link under pg_tblspc, a planted pg_wal link): a server run as the live
#       cluster's owner would then write LIVE files. Each must refuse BEFORE any server starts,
#       and the one NixOS link (postgresql.conf into /nix/store) must not
#   T12 the server's mount namespace shows a live path (it must see an empty, inaccessible tmpfs
#       there while the host still sees its files); an unhideable path must refuse
#   T13 two runs, or a cleanup beside a run, collide; a run starts while a deploy holds its lock;
#       the --check --sample directory is inside the live tree and survives a kill
#   T14 a test reaches live state: a seam (HSM_NOW, the mount table, the test hooks) is honored
#       without HSM_TEST=1, or under HSM_TEST=1 a tree path outside $TMPDIR is accepted
#   T10 a RETURN trap in a function (under set -u it fires in the caller's scope:
#       "tmp: unbound variable" on Node B, 2026-12-06); the scratch directory is
#       inside go-choir (0750), where the server's owner cannot traverse it; a
#       unit the host has is in neither the stop list nor the not-stopped list
#
#   M1  --move or --rollback does something on bad arguments, with no journal, or with an unparseable one
#   M2  --move runs, or changes anything, when it must refuse: inside 02:10-03:05 UTC, beside a deploy (the
#       gate's lock) or a snapshot send (a process, a unit, or a pgrep that cannot tell), with an active
#       home unit that neither list names, on a target system that lacks the gate unit or the fstab line or
#       has a unit naming the state root that does not require the gate, on a running system that already has
#       the gate, on a state root that holds files or is mounted, with @state already at the top level, with a
#       required tree or key file missing; a seam works on a host
#   M3  the happy path misses a tree, copies what it must leave (images, the file store's key files and index),
#       does not copy the key files or compare them, writes the marker before the keys or the copy are proved,
#       touches an old directory, leaves its snapshot, or a second --move or --plan runs on a moved host
#   M4  --verify passes before the switch, --open opens before --verify, abort point B needs --lose-writes,
#       --rollback after --open does not, a rollback runs on the wrong system
#   M5  --verify passes with a unit down, PostgreSQL's identifier changed, a tape file gone or shrunk, a door
#       unmasked or running, the claim wrong, a left marker at the epoch, the controller restarted, the gate
#       down, the state unmounted, or the old system running; --open then opens the doors
#   M6  a failed reflink is replaced by a copy, a corrupt or incomplete copy passes verification, a failure
#       starts a unit or writes a marker, a rerun starts on a half copy, a key file is overwritten
#   M7  a kill at any step of --move (both sides of every step) leaves a state a rerun cannot recognise, or a
#       start on a half copy, or a claim before its proof, or an old tree changed; a rollback after it does
#       not restore the old layout whole; a new move after the rollback fails
#   M8  a reboot or a started unit since the snapshot does not refuse a resume; a journal for another system
#       resumes; an unparseable journal is read as no journal
#   M9  a kill at any step of --rollback is not recoverable by running it again; a busy mount is forced; the
#       copy is deleted rather than set aside; the claim is not set aside first; a failed start opens the doors;
#       a rollback runs beside a deploy or another run
#   M10 the gate's own test seams reach a host run
#
# Tiers. A: any host with bash (always). F: the move against a fixture host with stubs for the host's commands
# (GNU stat and realpath, jq, flock, find with -printf, GNU shuf, pgrep; not as root on Linux; any Mac with
# coreutils and findutils). A skipped tier proves nothing: the lead reads the SKIPPED lines. B: GNU find/stat/realpath on PATH
# (Linux, or a Mac with GNU coreutils and findutils): the pure functions.
# C: Linux, root, mkfs.btrfs, losetup: a loop-mounted btrfs image. Skipped
# tiers print one SKIPPED line each; a skipped tier proves nothing. The lead
# runs tier C on Node B:
#   sudo nix-shell -p btrfs-progs e2fsprogs util-linux findutils coreutils gawk iproute2 \
#     --run 'scripts/test-home-state-move.sh'
# (it needs about 2 GiB of free space in $TMPDIR, touches only its own loop image
# and the namespace hsm-rehearse, and cleans up on exit; every path the script under
# test would touch is a fixture inside $TMPDIR, enforced by the script itself under HSM_TEST=1.)
set -u
cd "$(dirname "$0")/.." || exit 1
ROOT_DIR="$PWD"
# a Mac with Homebrew coreutils has the GNU tools the program uses under another path
if ! stat -c %i / >/dev/null 2>&1 && [ -d /opt/homebrew/opt/coreutils/libexec/gnubin ]; then PATH="/opt/homebrew/opt/coreutils/libexec/gnubin:$PATH"; fi
S="$PWD/scripts/home-state-move"
fails=0
# A TEST MUST NEVER BE ABLE TO TOUCH LIVE STATE (on 2026-12-06 one that set only HSM_NOW, run as root
# on the host, ran a real rehearsal against the live home). So every invocation of the script under
# test gets fixture paths from the environment set HERE, once, before anything runs, and HSM_TEST=1,
# under which the script itself refuses any tree path outside $TMPDIR. Tier C replaces the paths with
# its loop-mounted fixture (also under $TMPDIR). The time override HSM_NOW exists only under HSM_TEST=1.
W="$(realpath "$(mktemp -d "${TMPDIR:-/tmp}/hsm-test.XXXXXX")")"
trap 'rm -rf "$W"' EXIT
mkdir -p "$W/fix/gc" "$W/fix/pg/17"
export HSM_TEST=1 HSM_GO_CHOIR="$W/fix/gc" HSM_PGDATA="$W/fix/pg/17" HSM_SCRATCH="$W/fix/.home-state-rehearsal" HSM_STATE_ROOT="$W/fix/choir-state" HSM_MOVE_DIR="$W/fix/.home-state-move" HSM_KEY_DIR="$W/fix/gc/platform-keys"
pass() { printf 'ok   %s\n' "$1"; }
bad() { printf 'FAIL %s: %s\n' "$1" "$2"; fails=$((fails + 1)); }
t() { # name, command that must succeed
  local n="$1"; shift
  if out="$("$@" 2>&1)"; then pass "$n"; else bad "$n" "$(printf '%s' "$out" | tail -3 | tr '\n' ' ')"; fi
}
expect_refuse() { # name, substring, command...
  local n="$1" sub="$2"; shift 2
  local out rc; out="$("$@" 2>&1)"; rc=$?
  if [ "$rc" = 2 ] && printf '%s' "$out" | grep -q -- "$sub"; then pass "$n"; else bad "$n" "rc=$rc out=$(printf '%s' "$out" | tail -2 | tr '\n' ' ')"; fi
}

# ---- tier A -----------------------------------------------------------------
t "T1 syntax" bash -n "$S"
expect_refuse "T1 --move on a host that is not a fixture refuses" "refused" "$S" --move
expect_refuse "T1 --rollback refuses on a host that is not a fixture (no Linux, or no root, or a command outside TMPDIR)" "refused" "$S" --rollback
expect_refuse "T2 unknown mode" "unknown mode" "$S" --frobnicate
expect_refuse "T2 rehearse in the quiet window" "quiet window" env HSM_NOW=0240 "$S" --rehearse
expect_refuse "T2 rehearse at 03:05 edge" "quiet window" env HSM_NOW=0305 "$S" --rehearse
if [ "$(uname -s)" != Linux ]; then
  expect_refuse "T2 rehearse outside the window needs Linux" "needs Linux" env HSM_NOW=1200 "$S" --rehearse
elif [ "$(id -u)" != 0 ]; then
  expect_refuse "T2 rehearse outside the window needs root" "needs root" env HSM_NOW=1200 "$S" --rehearse
else
  # as root on Linux the next step would be a real rehearsal (on the fixture paths, but still real work): not run
  echo "SKIPPED T2 needs-root: this is root on Linux (the refusal cannot be reached; tier C covers the rehearsal on its own image)"
fi
# T14: the seams cannot defeat a refusal, and a test cannot reach outside $TMPDIR
expect_refuse "T14 HSM_NOW without HSM_TEST=1 is refused" "test seam" env -u HSM_TEST HSM_NOW=1200 "$S" --check
expect_refuse "T14 HSM_MOUNTINFO without HSM_TEST=1 is refused" "test seam" env -u HSM_TEST HSM_MOUNTINFO=/dev/null "$S" --check
expect_refuse "T14 HSM_TEST_HOLD_AFTER without HSM_TEST=1 is refused" "test seam" env -u HSM_TEST HSM_TEST_HOLD_AFTER=snapshot "$S" --check
expect_refuse "T14 under HSM_TEST=1 the live go-choir is refused" "outside" env HSM_GO_CHOIR=/var/lib/go-choir "$S" --check
expect_refuse "T14 under HSM_TEST=1 the live PostgreSQL directory is refused" "outside" env HSM_PGDATA=/var/lib/postgresql/17 "$S" --check
expect_refuse "T14 under HSM_TEST=1 a scratch directory outside TMPDIR is refused" "outside" env HSM_SCRATCH=/var/lib/.home-state-rehearsal "$S" --rehearse
expect_refuse "T14 TMPDIR=/var/lib is refused (an ancestor of the live trees)" "ancestor" env TMPDIR=/var/lib "$S" --check
expect_refuse "T14 TMPDIR=/ is refused" "ancestor" env TMPDIR=/ "$S" --check
expect_refuse "T14 TMPDIR=/var is refused" "ancestor" env TMPDIR=/var "$S" --check
expect_refuse "T14 under HSM_TEST=1 the default paths (none given) are refused" "outside" env -u HSM_GO_CHOIR -u HSM_PGDATA -u HSM_SCRATCH "$S" --check
if grep -n "trap .* RETURN" "$S" >/dev/null; then bad "T10 no RETURN trap" "$(grep -n 'trap .* RETURN' "$S" | head -1)"; else pass "T10 no RETURN trap"; fi
if grep -n '^SCRATCH=' "$S" | grep -q 'dirname'; then pass "T10 scratch is beside go-choir, not inside it"; else bad "T10 scratch" "SCRATCH is not derived from the parent of go-choir"; fi
if "$S" --help | grep -q -- '--rehearse'; then pass "T1 help"; else bad "T1 help" "no usage"; fi

# ---- tier B -----------------------------------------------------------------
gnu() { find --version 2>/dev/null | grep -q GNU && stat -c %i / >/dev/null 2>&1 && realpath -m / >/dev/null 2>&1; }
if ! gnu; then
  # a Mac may have the GNU tools in the Nix store
  # (only a binary that runs here: the store also holds other platforms' builds)
  for d in /nix/store/*-findutils-*/bin /nix/store/*-coreutils-9*/bin; do
    [ -x "$d/find" ] && "$d/find" / -maxdepth 0 -printf x >/dev/null 2>&1 && PATH="$d:$PATH"
    [ -x "$d/stat" ] && "$d/stat" -c %i / >/dev/null 2>&1 && PATH="$d:$PATH"
  done
fi
if gnu; then
  # shellcheck disable=SC1090
  . "$S"
  mkdir -p "$W/pa/capture-fts" "$W/pa/sha256/a" "$W/other" "$W/auth"
  : > "$W/pa/signing-key"; : > "$W/pa/key-escrow-key"; : > "$W/pa/key-escrow-key.sealed"
  head -c 1000 /dev/zero > "$W/pa/sha256/a/obj"; head -c 500 /dev/zero > "$W/pa/capture-fts/idx"
  # T3 exclusions
  n="$(items tree platform-artifacts "$W/pa" "capture-fts signing-key key-escrow-key key-escrow-key.sealed" | tr '\0' '\n' | sed "s#$W/##")"
  [ "$n" = "pa/sha256" ] && pass "T3 items skips the named children" || bad "T3 items" "$n"
  st="$(stats tree platform-artifacts "$W/pa" "capture-fts signing-key key-escrow-key key-escrow-key.sealed")"
  [ "$st" = "1 3 0 1000 0" ] && pass "T3 stats counts only what is copied" || bad "T3 stats" "$st (want 1 3 0 1000 0: one file, root+sha256+a, 1000 bytes)"
  # T10 the units the move leaves running are named, and the list is not a prefix trap
  if not_stopped go-choir-disk-forecast.timer && not_stopped go-choir-host-disk-alarm.service && ! not_stopped go-choir-vmctl.service && ! not_stopped postgresql.service; then pass "T10 not_stopped"; else bad "T10 not_stopped" "classification wrong"; fi
  for u in "${HOME_UNITS[@]}"; do not_stopped "$u" && bad "T10 $u is in both lists" "stopped and not stopped"; done
  # T4 links
  ln -s ../../auth "$W/pa/sha256/escape"          # relative, leaves the tree
  ln -s "$W/pa/sha256/a" "$W/pa/sha256/inside"  # absolute, into the tree itself
  ln -s /nix/store/zzz-conf "$W/pa/sha256/store"
  cls="$(analyse_links "$W/pa/sha256" "$W/pa" "$(realpath -m "$W/pa")" | cut -f1,2 | sed "s#$W/##" | sort | tr '\t\n' ' ')"
  # the link into the tree itself is an OLD link too (it names a source root): it must be flagged
  case "$cls" in *"ESCAPE pa/sha256/escape"*"OLD pa/sha256/inside"*"STORE pa/sha256/store"*) pass "T4 links told apart";; *) bad "T4 links" "$cls";; esac
  # T5 mounts
  printf '1 1 0:1 / / rw - ext4 x rw\n2 1 0:2 / %s/pa/sub rw - tmpfs t rw\n3 1 0:3 / %s/other rw - tmpfs t rw\n' "$W" "$W" > "$W/mountinfo"
  m="$(MOUNTINFO="$W/mountinfo" mounts_under "$W/pa")"
  [ "$m" = "$W/pa/sub" ] && pass "T5 mount under a tree" || bad "T5 mounts_under" "$m"
  # T11 the link check on a copy, before any server
  C="$W/copy"; mkdir -p "$C/pg_tblspc" "$C/pg_wal" "$C/base"; ln -s /nix/store/zzz-conf "$C/postgresql.conf"
  if check_copy_links "$C" >/dev/null 2>&1; then pass "T11 the NixOS postgresql.conf link alone passes"; else bad "T11 store link" "refused"; fi
  ln -s /var/lib/live-tablespace "$C/pg_tblspc/16384"
  out="$(check_copy_links "$C" 2>&1)" && bad "T11 planted tablespace link" "passed" || { case "$out" in *"pg_tblspc"*) pass "T11 a planted tablespace link refuses";; *) bad "T11 tablespace message" "$out";; esac; }
  rm -f "$C/pg_tblspc/16384"; : > "$C/pg_tblspc/regular-file"
  check_copy_links "$C" >/dev/null 2>&1 && bad "T11 a non-empty pg_tblspc" "passed" || pass "T11 any pg_tblspc entry refuses"
  rm -f "$C/pg_tblspc/regular-file"
  rmdir "$C/pg_wal"; ln -s /var/lib/live-wal "$C/pg_wal"
  out="$(check_copy_links "$C" 2>&1)" && bad "T11 planted pg_wal link" "passed" || { case "$out" in *"pg_wal"*) pass "T11 a planted pg_wal link refuses";; *) bad "T11 pg_wal message" "$out";; esac; }
  rm -f "$C/pg_wal"; mkdir "$C/pg_wal"; ln -s ../../outside "$C/base/up"
  check_copy_links "$C" >/dev/null 2>&1 && bad "T11 a relative link out" "passed" || pass "T11 a relative link out of the copy refuses"
  rm -f "$C/base/up"
  # a traversal that fails is a refusal, not "no links" (not testable as root: root reads everything)
  if [ "$(id -u)" != 0 ]; then
    mkdir "$C/base/locked"; ln -s /var/lib/live "$C/base/locked/hidden"; chmod 000 "$C/base/locked"
    check_copy_links "$C" >/dev/null 2>&1 && bad "T11 a directory find cannot read" "passed" || pass "T11 a traversal that fails refuses (find error is not 'no links')"
    chmod 700 "$C/base/locked"; rm -rf "$C/base/locked"
  else echo "SKIPPED T11 find-failure case: root reads every directory"; fi
  ln -s /nix/store/other "$C/base/otherstore"
  check_copy_links "$C" >/dev/null 2>&1 && bad "T11 another store link" "passed" || pass "T11 a store link anywhere but postgresql.conf refuses"
  # the order in the script: the check comes before the namespace is made and before any server starts
  l1="$(grep -n 'check_copy_links "\$d" ||' "$S" | head -1 | cut -d: -f1)"; l2="$(grep -n 'ip netns add' "$S" | head -1 | cut -d: -f1)"; l3="$(grep -n 'HSM_HIDE="\$hidden" ip netns exec' "$S" | head -1 | cut -d: -f1)"
  [ -n "$l1" ] && [ -n "$l2" ] && [ -n "$l3" ] && [ "$l1" -lt "$l2" ] && [ "$l2" -lt "$l3" ] && pass "T11 the link check precedes the namespace and the server in the script" || bad "T11 order" "check $l1 netns $l2 server $l3"
else
  echo "SKIPPED tier B: GNU find, stat and realpath are not on PATH (nothing proved for T3 to T5)"
fi

make_common_stubs() {
  cat > "$F/bin/systemctl" <<'STUB'
#!/usr/bin/env bash
F="$FAKE_ROOT"; echo "$*" >> "$F/systemctl.log"
verb=""; prop=""; pats=(); argv=("$@"); i=0
while [ "$i" -lt "${#argv[@]}" ]; do a="${argv[$i]}"
case "$a" in -p) prop="${argv[$((i+1))]}"; i=$((i+2)); continue ;; --*) ;; *) if [ -z "$verb" ]; then verb="$a"; else pats+=("$a"); fi ;; esac
i=$((i+1)); done
st() { cat "$F/units/$1" 2>/dev/null || echo inactive; }
case "$verb" in
list-units) for f in "$F"/units/*; do [ -e "$f" ] || continue; n="${f##*/}"; [ "$(cat "$f")" = active ] || continue
    for p in "${pats[@]}"; do case "$n" in $p) echo "$n loaded active running x"; break ;; esac; done; done ;;
list-timers|list-unit-files) ;;
is-active) s="$(st "${pats[0]}")"; echo "$s"; [ "$s" = active ] ;;
is-enabled) if [ -e "$F/masked/${pats[0]}" ]; then echo masked-runtime; exit 1; else echo enabled; fi ;;
show) case "$prop" in SubState) case "${pats[0]}" in *.timer) echo waiting ;; *) echo running ;; esac ;; NRestarts) cat "$F/nrestarts.${pats[0]}" 2>/dev/null || echo 0 ;; *) ;; esac ;;
mask) for u in "${pats[@]}"; do : > "$F/masked/$u"; done ;;
unmask) for u in "${pats[@]}"; do rm -f "$F/masked/$u"; done ;;
start) for u in "${pats[@]}"; do [ -e "$F/masked/$u" ] && { echo "Failed to start $u: Unit is masked." >&2; exit 1; }
    [ "${FAKE_START_FAIL:-}" = "$u" ] && exit 1; echo active > "$F/units/$u"; done ;;
stop) for u in "${pats[@]}"; do [ "${FAKE_STOP_FAIL:-}" = "$u" ] && exit 1; echo inactive > "$F/units/$u"; done ;;
*) echo "systemctl stub: unsupported $verb" >&2; exit 1 ;;
esac
STUB
  cat > "$F/bin/pgrep" <<'STUB'
#!/usr/bin/env bash
[ -n "${FAKE_PGREP_ERR:-}" ] && exit 2
[ -e "$FAKE_ROOT/ship-running" ] && exit 0
exit 1
STUB
  cat > "$F/pgbin/pg_controldata" <<'STUB'
#!/usr/bin/env bash
F="$FAKE_ROOT"; s="$(cat "$F/units/postgresql.service" 2>/dev/null || echo inactive)"
cs="shut down"; [ "$s" = active ] && cs="in production"; [ -n "${FAKE_PG_STATE:-}" ] && cs="$FAKE_PG_STATE"
echo "Database system identifier:           $(cat "$1/PG_IDENT")"; echo "Database cluster state:               $cs"
STUB
  chmod +x "$F/bin"/* "$F/pgbin"/*
}

# ---- tier F: the move, run for real against a fixture host --------------------------------
# The real program, on scratch directories, with stubs for the host's own commands (systemctl, btrfs,
# mount, umount, pgrep, pg_controldata, cp's reflink) first on PATH. The stubs record what the program
# does to "the host"; the program's own logic (journal, steps, refusals, copy, verify, marker, gate,
# fence, rollback) is not stubbed. Needs GNU stat/realpath (coreutils), jq, flock and a find with -printf.
fakeok() {
  stat -c %i / >/dev/null 2>&1 && realpath -m / >/dev/null 2>&1 && command -v jq >/dev/null && command -v flock >/dev/null \
    && find / -maxdepth 0 -printf x >/dev/null 2>&1 && shuf --help 2>&1 | grep -q random-source && command -v pgrep >/dev/null
}
if fakeok && { [ "$(uname -s)" != Linux ] || [ "$(id -u)" != 0 ]; }; then
  REAL_CP="$(command -v cp)"; export REAL_CP
  F="$W/host"; GCF="$F/var/lib/go-choir"; PGF="$F/var/lib/postgresql/17"; STATE="$F/var/lib/choir-state"; MD="$F/var/lib/.home-state-move"
  UNITS_ACTIVE="postgresql.service go-choir-proxy.service go-choir-auth.service go-choir-maild.service go-choir-corpusd.service go-choir-vmctl.service go-choir-gateway.service go-choir-checkpointd.timer go-choir-offhost-backup.timer go-choir-tunnel-peer.service caddy.service go-choir-home-ingress.service"
  build_host() {
    rm -rf "$F"; mkdir -p "$F/bin" "$F/units" "$F/masked" "$F/pgbin" "$F/role"
    mkdir -p "$GCF/platform-artifacts/capture-fts" "$GCF/platform-artifacts/sha256/aa" "$GCF/platform-artifacts/sha256/bb" "$GCF/platform-artifacts/tape" \
      "$GCF/auth" "$GCF/mail/raw" "$GCF/gateway" "$GCF/front-importance" "$GCF/vm-state/receipts" "$GCF/vm-state/cold-moves" "$GCF/vm-state/vm-1" "$PGF/base" "$F/var/lib/postgresql"
    echo k1 > "$GCF/platform-artifacts/signing-key"; echo k2 > "$GCF/platform-artifacts/key-escrow-key"; echo k3 > "$GCF/platform-artifacts/key-escrow-key.sealed"
    chmod 600 "$GCF/platform-artifacts/signing-key" "$GCF/platform-artifacts/key-escrow-key" "$GCF/platform-artifacts/key-escrow-key.sealed"
    echo idx > "$GCF/platform-artifacts/capture-fts/idx"
    head -c 3000 /dev/zero | tr '\0' a > "$GCF/platform-artifacts/sha256/aa/obj1"; head -c 2000 /dev/zero | tr '\0' b > "$GCF/platform-artifacts/sha256/bb/obj2"
    echo seg1 > "$GCF/platform-artifacts/tape/seg-0001"; sleep 0.01; echo seg2seg > "$GCF/platform-artifacts/tape/seg-0002"
    echo authdb > "$GCF/auth/auth.db"; echo maildb > "$GCF/mail/mail.db"; echo raw > "$GCF/mail/raw/m1"
    echo receipts > "$GCF/gateway/jev-transport-receipts.jsonl"; echo scores > "$GCF/front-importance/scores.json"
    echo ids > "$GCF/gateway-identities.json"; echo s1 > "$GCF/anthropic-relay-spend.json"; echo s2 > "$GCF/paid-spend.json"
    echo own > "$GCF/vm-state/ownerships.json"; echo rc > "$GCF/vm-state/recovery-conditions.json"; echo d > "$GCF/vm-state/receipts/destructive.jsonl"
    echo c > "$GCF/vm-state/cold-moves/m1"; echo img > "$GCF/vm-state/vm-1/data.img"
    echo 17 > "$PGF/PG_VERSION"; echo 7000000000000000001 > "$PGF/PG_IDENT"; echo heap > "$PGF/base/1"; chmod 700 "$PGF"
    : > "$F/.hsm-subvol"; echo boot1 > "$F/bootid"; echo 0 > /dev/null
    printf '1 0 0:1 / %s rw - btrfs /dev/fake rw,subvolid=5,subvol=/@\n' "$F" > "$F/mountinfo"
    local u; for u in $UNITS_ACTIVE; do echo active > "$F/units/$u"; done
    mkdir -p "$F/sys-old/etc/systemd/system" "$F/sys-new/bin" "$F/sys-new/etc/systemd/system"
    for u in $UNITS_ACTIVE; do echo "[Service]" > "$F/sys-old/etc/systemd/system/$u"; printf '[Unit]\nRequires=choir-state-gate.service\n[Service]\nEnvironment=X=%s/x\n' "$STATE" > "$F/sys-new/etc/systemd/system/$u"; done
    printf '[Service]\nExecStart=/bin/true\n' > "$F/sys-new/etc/systemd/system/choir-state-gate.service"
    printf '#!/bin/sh\nexit 0\n' > "$F/sys-new/bin/switch-to-configuration"; chmod +x "$F/sys-new/bin/switch-to-configuration"
    printf '/dev/x %s btrfs subvol=@state,compress=zstd,noatime,nofail 0 0\n' "$STATE" > "$F/sys-new/etc/fstab"
    ln -sfn "$F/sys-old" "$F/current"
    make_stubs
  }
  make_stubs() {
    make_common_stubs
    cat > "$F/bin/btrfs" <<'STUB'
#!/usr/bin/env bash
F="$FAKE_ROOT"; FAKE_MD="$F/var/lib/.home-state-move"; echo "$*" >> "$F/btrfs.log"
[ "${FAKE_BTRFS_FAIL:-}" = "$1 $2" ] && exit 1
case "$1 $2" in
  "subvolume create") mkdir -p "$3" && : > "$3/.hsm-subvol" ;;
  "subvolume snapshot") src="$4"; dst="$5"; mkdir -p "$dst"
     # a btrfs snapshot excludes nested subvolumes (here: the move's own directory)
     ( cd "$src" && tar --exclude="./${FAKE_MD#"$src"/}" -cf - . ) | ( cd "$dst" && tar -xpf - ) || exit 1
     : > "$dst/.hsm-subvol"; : > "$dst/.hsm-ro" ;;
  "subvolume delete") case "$3" in */snap-*|*/@state*) rm -rf "$3" ;; *) echo "btrfs stub: refuses to delete $3" >&2; exit 1 ;; esac ;;
  "property get") if [ -e "$4/.hsm-ro" ]; then echo ro=true; else echo ro=false; fi ;;
  *) echo "btrfs stub: unsupported $*" >&2; exit 1 ;;
esac
STUB
    cat > "$F/bin/mount" <<'STUB'
#!/usr/bin/env bash
F="$FAKE_ROOT"; echo "$*" >> "$F/mount.log"
opts=""; args=()
while [ $# -gt 0 ]; do case "$1" in -o) opts="$2"; shift 2 ;; *) args+=("$1"); shift ;; esac; done
dev="${args[0]}"; dir="${args[1]}"
[ "${FAKE_MOUNT_FAIL:-}" = 1 ] && exit 32
case "$opts" in
  *subvolid=5*) echo "90 1 0:90 / $dir rw - btrfs $dev rw,subvolid=5,subvol=/" >> "$F/mountinfo" ;;
  *subvol=@state*) top="$F/var/lib/.home-state-move/top"; [ -d "$top/@state" ] || { echo "mount stub: no @state at the top" >&2; exit 32; }
     rmdir "$dir" && mv "$top/@state" "$dir" && echo "91 1 0:91 /@state $dir rw,noatime - btrfs $dev rw,subvolid=256,subvol=/@state" >> "$F/mountinfo" ;;
  *) echo "mount stub: unsupported $opts" >&2; exit 1 ;;
esac
STUB
    cat > "$F/bin/umount" <<'STUB'
#!/usr/bin/env bash
F="$FAKE_ROOT"; echo "$*" >> "$F/mount.log"; dir="$1"
[ "${FAKE_UMOUNT_BUSY:-}" = 1 ] && { echo "umount: $dir: target is busy" >&2; exit 32; }
awk -v d="$dir" '$5 == d { found = 1 } END { exit !found }' "$F/mountinfo" || { echo "umount: $dir: not mounted" >&2; exit 32; }
if awk -v d="$dir" '$5 == d && $4 == "/@state" { found = 1 } END { exit !found }' "$F/mountinfo"; then
  top="$F/var/lib/.home-state-move/top"; mv "$dir" "$top/@state" && mkdir "$dir" || exit 32
fi
awk -v d="$dir" '$5 != d' "$F/mountinfo" > "$F/mountinfo.new" && mv "$F/mountinfo.new" "$F/mountinfo"
STUB
    cat > "$F/bin/cp" <<'STUB'
#!/usr/bin/env bash
F="$FAKE_ROOT"; echo "$*" >> "$F/cp.calls"; n="$(wc -l < "$F/cp.calls" | tr -d ' ')"
re=0; args=(); for a in "$@"; do if [ "$a" = --reflink=always ]; then re=1; else args+=("$a"); fi; done
if [ "$re" = 1 ] && [ "${FAKE_CP_FAIL_AT:-}" = "$n" ]; then echo "cp: failed to clone: Operation not supported" >&2; exit 1; fi
"$REAL_CP" "${args[@]}" || exit $?
if [ "$re" = 1 ] && { [ "${FAKE_CP_CORRUPT_AT:-}" = "$n" ] || [ "${FAKE_CP_DROP_AT:-}" = "$n" ]; }; then
  last="${args[$((${#args[@]} - 1))]}"; src="${args[$((${#args[@]} - 2))]}"; tgt="${last%/}/${src##*/}"
  f="$(find "$tgt" -type f | sort | awk 'NR == 1')"
  [ "${FAKE_CP_CORRUPT_AT:-}" = "$n" ] && printf x >> "$f"
  [ "${FAKE_CP_DROP_AT:-}" = "$n" ] && rm -f "$f"
fi
exit 0
STUB
    chmod +x "$F/bin"/* "$F/pgbin"/*
  }
  export FAKE_ROOT="$F"
  mv_env() {
    env PATH="$F/bin:$PATH" FAKE_ROOT="$F" REAL_CP="$REAL_CP" HSM_TEST=1 HSM_FAKE_HOST=1 HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" \
      HSM_SCRATCH="$F/var/lib/.home-state-rehearsal" HSM_MOUNTINFO="$F/mountinfo" HSM_CURRENT_SYSTEM="$F/current" HSM_BOOT_ID_FILE="$F/bootid" \
      HSM_NOW="${HSM_NOW:-1200}" HSM_TEST_SKIP_CHECK=1 HSM_STATE_ROOT="$STATE" HSM_MOVE_DIR="$MD" HSM_KEY_DIR="$GCF/platform-keys" PG_BIN="$F/pgbin" HSG_NO_MOUNT_CHECK=1 HSG_OWNER="$(id -u)" HSG_ROLE_DIR="$F/role" "$@"
  }
  mv_run() { mv_env "$S" "$@"; }
  mv_bg() { exec env PATH="$F/bin:$PATH" FAKE_ROOT="$F" REAL_CP="$REAL_CP" HSM_TEST=1 HSM_FAKE_HOST=1 HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" \
      HSM_SCRATCH="$F/var/lib/.home-state-rehearsal" HSM_MOUNTINFO="$F/mountinfo" HSM_CURRENT_SYSTEM="$F/current" HSM_BOOT_ID_FILE="$F/bootid" \
      HSM_NOW=1200 HSM_TEST_SKIP_CHECK=1 HSM_STATE_ROOT="$STATE" HSM_MOVE_DIR="$MD" HSM_KEY_DIR="$GCF/platform-keys" PG_BIN="$F/pgbin" HSG_NO_MOUNT_CHECK=1 HSG_OWNER="$(id -u)" HSG_ROLE_DIR="$F/role" "$S" "$@"; }
  SYS="$F/sys-new"
  mvm() { mv_run --move --system "$SYS" "$@"; }
  oldhash() { ( cd "$F/var/lib" && { find go-choir postgresql -mindepth 1 -not -path 'go-choir/platform-keys*' -not -name ci-gate-floor.lock -printf '%p %y %s %T@ %U %m %l\n' | sort
      find go-choir postgresql -type f -not -path 'go-choir/platform-keys*' -not -name ci-gate-floor.lock -exec sha256sum {} + | sort; } | sha256sum ); }
  unitsig() { ( cd "$F/units" && for f in *; do printf '%s=%s\n' "$f" "$(cat "$f")"; done ) | sort | tr '\n' ' '; }
  maskedlist() { ls -1 "$F/masked" | tr '\n' ' '; }
  statemounted() { awk -v d="$STATE" '$5 == d { f = 1 } END { exit !f }' "$F/mountinfo"; }
  # the world as the program may have changed it: units, masks, mounts, journal, the state root
  worldsig() { printf '%s|%s|%s|%s|%s|%s' "$(unitsig)" "$(maskedlist)" "$(cat "$F/mountinfo")" "$([ -e "$MD/journal.json" ] && echo journal || echo nojournal)" "$(ls -A "$STATE" 2>/dev/null | tr '\n' ' ')" "$(oldhash)"; }
  fake_switch() { # the lead's step 5: the prebuilt system runs, the gate is up, every unit that was active is active except the doors (masked)
    ln -sfn "$F/sys-new" "$F/current"; echo active > "$F/units/choir-state-gate.service"
    local u; for u in $(jq -r '.stopped[] | select(.state == "active") | .unit' "$MD/journal.json"); do echo active > "$F/units/$u"; done
  }
  fake_switch_back() { # the lead switches to the previous generation: its units run on the old paths, the gate is gone
    ln -sfn "$F/sys-old" "$F/current"; rm -f "$F/units/choir-state-gate.service"
    local u; for u in $(jq -r '.stopped[] | select(.state == "active") | .unit' "$MD/journal.json"); do echo active > "$F/units/$u"; done
  }
  expect_rc() { # name rc substring cmd...
    local n="$1" want="$2" sub="$3"; shift 3
    local out rc; out="$("$@" 2>&1)"; rc=$?
    if [ "$rc" = "$want" ] && printf '%s' "$out" | grep -q -- "$sub"; then pass "$n"; else bad "$n" "rc=$rc want=$want sub='$sub' out=$(printf '%s' "$out" | tail -3 | tr '\n' ' ')"; fi
  }
  # a refusal changes nothing: rc 2, the message, and the world as before
  expect_refused_unchanged() { # name substring cmd...
    local n="$1" sub="$2"; shift 2
    local before after out rc; before="$(worldsig)"; out="$("$@" 2>&1)"; rc=$?; after="$(worldsig)"
    if [ "$rc" = 2 ] && printf '%s' "$out" | grep -q -- "$sub" && [ "$before" = "$after" ]; then pass "$n"
    else bad "$n" "rc=$rc changed=$([ "$before" = "$after" ] && echo no || echo YES) out=$(printf '%s' "$out" | tail -2 | tr '\n' ' ')"; fi
  }
  assert_restored() { # name oldhash: everything as before the move, the copy set aside, the journal archived
    local n="$1" want="$2"
    local why=""
    [ "$(oldhash)" = "$want" ] || why="$why old-trees-changed"
    [ "$(unitsig | tr ' ' '\n' | grep -c '=active')" = "$(printf '%s\n' $UNITS_ACTIVE | wc -l | tr -d ' ')" ] || why="$why units-not-all-active($(unitsig))"
    [ -z "$(maskedlist)" ] || why="$why doors-masked"
    statemounted && why="$why state-still-mounted"
    [ ! -e "$MD/journal.json" ] || why="$why journal-left"
    [ -z "$(ls -d "$MD"/snap-* 2>/dev/null)" ] || why="$why snapshot-left"
    [ ! -e "$STATE/.choir-home.json" ] || why="$why marker-in-state-root"
    [ -z "$(ls "$MD"/top 2>/dev/null | grep -x '@state')" ] || why="$why @state-not-renamed"
    if [ -z "$why" ]; then pass "$n"; else bad "$n" "$why"; fi
  }
  assert_moved() { # name: the happy-path end state
    local n="$1" why="" d
    statemounted || why="$why not-mounted"
    for d in postgresql/17/PG_VERSION postgresql/17/PG_IDENT postgresql/17/base/1 auth/auth.db mail/mail.db mail/raw/m1 gateway/jev-transport-receipts.jsonl gateway/gateway-identities.json gateway/anthropic-relay-spend.json gateway/paid-spend.json \
        front-importance/scores.json platform-artifacts/sha256/aa/obj1 platform-artifacts/sha256/bb/obj2 platform-artifacts/tape/seg-0001 platform-artifacts/tape/seg-0002 vmctl/ownerships.json vmctl/recovery-conditions.json vmctl/receipts/destructive.jsonl vmctl/cold-moves/m1; do
      [ -f "$STATE/$d" ] || why="$why missing:$d"
    done
    [ ! -e "$STATE/platform-artifacts/signing-key" ] && [ ! -e "$STATE/platform-artifacts/capture-fts" ] && [ ! -e "$STATE/platform-artifacts/key-escrow-key" ] || why="$why keys-or-index-in-state"
    [ ! -e "$STATE/vmctl/vm-1" ] && [ ! -e "$GCF/vm-state/vm-1/data.img.copied" ] || why="$why image-in-state"
    local k; for k in signing-key key-escrow-key key-escrow-key.sealed; do cmp -s "$GCF/platform-artifacts/$k" "$GCF/platform-keys/$k" || why="$why key-differs:$k"; done
    [ "$(stat -c %a "$GCF/platform-keys")" = 700 ] || why="$why keydir-mode"
    [ "$(stat -c %a "$STATE/.choir-home.json")" = 644 ] && [ "$(jq -r '.phase, .site_id, (.epoch|tostring)' "$STATE/.choir-home.json" | tr '\n' ' ')" = "home node-b 1 " ] || why="$why marker"
    [ "$(stat -c %a "$STATE")" = 755 ] || why="$why state-root-mode"
    [ -z "$(ls -d "$MD"/snap-* 2>/dev/null)" ] || why="$why snapshot-not-retired"
    [ "$(unitsig | tr ' ' '\n' | grep '=active' | tr '\n' ' ')" = "go-choir-tunnel-peer.service=active " ] || why="$why a-unit-is-active-but-the-tunnel($(unitsig))"
    [ "$(maskedlist)" = "caddy.service go-choir-home-ingress.service " ] || why="$why doors($(maskedlist))"
    if [ -z "$why" ]; then pass "$n"; else bad "$n" "$why"; fi
  }
  # every tree copy is a reflink: no cp call without it, except the key files' own small copy (cp -p into the key directory)
  assert_reflink_only() {
    local n="$1" odd
    odd="$(grep -v -- '--reflink=always' "$F/cp.calls" | grep -v -- 'platform-keys' | wc -l | tr -d ' ')"
    [ "$odd" = 0 ] && pass "$n" || bad "$n" "$odd cp call(s) without --reflink=always"
  }

  mv_extra() { # VAR=val... -- args: mv_run with extra environment for the program and the stubs
    local e=(); while [ "$1" != -- ]; do e+=("$1"); shift; done; shift
    env "${e[@]}" env PATH="$F/bin:$PATH" FAKE_ROOT="$F" REAL_CP="$REAL_CP" HSM_TEST=1 HSM_FAKE_HOST=1 HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" \
      HSM_SCRATCH="$F/var/lib/.home-state-rehearsal" HSM_MOUNTINFO="$F/mountinfo" HSM_CURRENT_SYSTEM="$F/current" HSM_BOOT_ID_FILE="$F/bootid" \
      HSM_NOW=1200 HSM_TEST_SKIP_CHECK=1 HSM_STATE_ROOT="$STATE" HSM_MOVE_DIR="$MD" HSM_KEY_DIR="$GCF/platform-keys" PG_BIN="$F/pgbin" HSG_NO_MOUNT_CHECK=1 HSG_OWNER="$(id -u)" HSG_ROLE_DIR="$F/role" "$S" "$@"
  }
  kill_at() { # hook args... : run in the background with the hold seam, wait for it to hold, kill -9 the program (not a wrapper)
    local hook="$1"; shift
    rm -f "$MD"/held.* 2>/dev/null
    HSM_TEST_HOLD_AFTER="$hook" mv_bg "$@" >"$W/kill.out" 2>&1 &
    local pid=$! f="$MD/held.${hook//:/_}" i kids
    for i in $(seq 1 1500); do [ -e "$f" ] && break; kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
    if [ ! -e "$f" ]; then kill -9 "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; return 1; fi
    kids="$(pgrep -P "$pid" 2>/dev/null)"
    kill -9 "$pid" $kids 2>/dev/null; wait "$pid" 2>/dev/null
    rm -f "$f"; return 0
  }
  sect() { [ -z "${TIERF_ONLY:-}" ] || case " $TIERF_ONLY " in *" $1 "*) return 0 ;; *) return 1 ;; esac; }
  if sect M1; then
  # ---- M1 argument and state refusals ----
  build_host; H0="$(oldhash)"
  expect_rc "M1 --move without --system refuses" 2 "system" mv_run --move
  expect_rc "M1 --move with an unknown argument refuses" 2 "unknown argument" mv_run --move --system "$SYS" --frob
  expect_rc "M1 --epoch must be a number" 2 "epoch" mv_run --move --system "$SYS" --epoch x
  expect_rc "M1 --system that does not exist refuses" 2 "does not exist" mv_run --move --system "$F/nope"
  expect_rc "M1 --rollback with no journal and nothing mounted does nothing and succeeds" 0 "Nothing to do" mv_run --rollback
  expect_rc "M1 --verify with no journal refuses" 2 "no journal" mv_run --verify
  expect_rc "M1 --open with no journal refuses" 2 "no journal" mv_run --open
  expect_rc "M1 --status with no journal says so" 0 "no journal" mv_run --status
  expect_rc "M1 an unknown argument of --rollback refuses" 2 "unknown argument" mv_run --rollback --yes
  [ "$(worldsig)" = "$(worldsig)" ] && [ "$(oldhash)" = "$H0" ] && pass "M1 none of that changed anything" || bad "M1 unchanged" "old trees differ"

  fi
  if sect M2; then
  # ---- M2 refusals before any change ----
  build_host
  for hhmm in 0210 0230 0259 0305; do
    HSM_NOW=$hhmm expect_refused_unchanged "M2 --move at $hhmm refuses (the window is 02:10-03:05)" "quiet window" mvm
  done
  HSM_NOW=0209 expect_rc "M2 --plan at 02:09 does not refuse on the clock" 0 "PLAN" mv_run --plan --system "$SYS"
  HSM_NOW=0306 expect_rc "M2 --plan at 03:06 does not refuse on the clock" 0 "PLAN" mv_run --plan --system "$SYS"
  expect_rc "M2 --plan names the units it would stop and the doors, timers first" 0 "go-choir-checkpointd.timer" mv_run --plan --system "$SYS"
  # a deploy holds the gate's lock
  : > "$GCF/ci-gate-floor.lock"; ( exec 9>>"$GCF/ci-gate-floor.lock"; flock -x 9; sleep 8 ) & dpid=$!; sleep 1
  expect_refused_unchanged "M2 --move while a deploy holds the gate's lock refuses" "a deploy holds" mvm
  expect_refused_unchanged "M2 --plan while a deploy holds the gate's lock refuses" "a deploy holds" mv_run --plan --system "$SYS"
  wait "$dpid" 2>/dev/null
  # a snapshot send runs: a process, a unit, or a pgrep that cannot tell
  : > "$F/ship-running"; expect_refused_unchanged "M2 --move while a stateship process runs refuses" "snapshot send" mvm; rm -f "$F/ship-running"
  echo active > "$F/units/stateship-pull.service"; expect_refused_unchanged "M2 --move while a stateship unit is active refuses" "snapshot send" mvm; rm -f "$F/units/stateship-pull.service"
  FAKE_PGREP_ERR=1 expect_refused_unchanged "M2 --move when pgrep itself fails refuses (an error is not 'none')" "cannot tell" mvm
  # an active unit neither list names
  echo active > "$F/units/go-choir-mystery.service"; expect_refused_unchanged "M2 an active unit neither list names refuses, naming it" "go-choir-mystery.service" mvm
  echo active > "$F/units/postgresql-newthing.service"; rm -f "$F/units/go-choir-mystery.service"
  expect_refused_unchanged "M2 the same for a postgresql unit" "postgresql-newthing.service" mvm
  rm -f "$F/units/postgresql-newthing.service"
  # the target system
  rm -f "$F/sys-new/etc/systemd/system/choir-state-gate.service"
  expect_refused_unchanged "M2 a target system without the gate unit refuses" "choir-state-gate.service" mvm
  printf '[Service]\n' > "$F/sys-new/etc/systemd/system/choir-state-gate.service"
  cp "$F/sys-new/etc/fstab" "$F/fstab.keep"; printf '/dev/x %s btrfs compress=zstd 0 0\n' "$STATE" > "$F/sys-new/etc/fstab"
  expect_refused_unchanged "M2 a target system whose fstab has no subvol=@state at the state root refuses" "fstab" mvm
  printf '/dev/x /elsewhere btrfs subvol=@state 0 0\n' > "$F/sys-new/etc/fstab"
  expect_refused_unchanged "M2 a target system that mounts @state elsewhere refuses" "fstab" mvm
  cp "$F/fstab.keep" "$F/sys-new/etc/fstab"
  printf '[Service]\nEnvironment=X=%s/auth\n' "$STATE" > "$F/sys-new/etc/systemd/system/go-choir-auth.service"
  expect_refused_unchanged "M2 a unit of the target system that names the state root and does not require the gate refuses" "go-choir-auth.service" mvm
  mkdir -p "$F/sys-new/etc/systemd/system/go-choir-auth.service.d"; printf '[Unit]\nRequires=choir-state-gate.service\n' > "$F/sys-new/etc/systemd/system/go-choir-auth.service.d/gate.conf"
  expect_rc "M2 ...and a drop-in that requires it satisfies the check" 0 "PLAN" mv_run --plan --system "$SYS"
  rm -rf "$F/sys-new/etc/systemd/system/go-choir-auth.service.d"; printf '[Unit]\nRequires=choir-state-gate.service\n[Service]\nEnvironment=X=%s/x\n' "$STATE" > "$F/sys-new/etc/systemd/system/go-choir-auth.service"
  rm -f "$F/sys-new/bin/switch-to-configuration"
  expect_refused_unchanged "M2 a target that is not a NixOS system (no switch-to-configuration) refuses" "switch-to-configuration" mvm
  printf '#!/bin/sh\nexit 0\n' > "$F/sys-new/bin/switch-to-configuration"; chmod +x "$F/sys-new/bin/switch-to-configuration"
  # the running system already has the gate
  cp "$F/sys-new/etc/systemd/system/choir-state-gate.service" "$F/sys-old/etc/systemd/system/"
  expect_refused_unchanged "M2 a running system that already has the gate refuses" "already has" mvm
  rm -f "$F/sys-old/etc/systemd/system/choir-state-gate.service"
  expect_refused_unchanged "M2 the target system running already refuses (it has the gate)" "already has" env HSM_CURRENT_SYSTEM="$F/sys-new" PATH="$F/bin:$PATH" FAKE_ROOT="$F" REAL_CP="$REAL_CP" HSM_TEST=1 HSM_FAKE_HOST=1 HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" HSM_SCRATCH="$F/var/lib/.home-state-rehearsal" HSM_MOUNTINFO="$F/mountinfo" HSM_BOOT_ID_FILE="$F/bootid" HSM_NOW=1200 HSM_TEST_SKIP_CHECK=1 HSM_STATE_ROOT="$STATE" HSM_MOVE_DIR="$MD" HSM_KEY_DIR="$GCF/platform-keys" PG_BIN="$F/pgbin" "$S" --move --system "$SYS"
  # the state root
  mkdir -p "$STATE"; echo x > "$STATE/stray"
  expect_refused_unchanged "M2 a state root that holds files and is not a mount refuses" "not empty" mvm
  rm -f "$STATE/stray"; rmdir "$STATE"
  echo "91 1 0:91 /@state $STATE rw - btrfs /dev/fake rw,subvol=/@state" >> "$F/mountinfo"
  expect_refused_unchanged "M2 @state already mounted at the state root with no journal refuses (a moved host)" "already mounted" mvm
  sed -i.bak '$d' "$F/mountinfo"; rm -f "$F/mountinfo.bak"
  echo "91 1 0:91 /@other $STATE rw - btrfs /dev/fake rw,subvol=/@other" >> "$F/mountinfo"
  expect_refused_unchanged "M2 another subvolume mounted at the state root refuses" "other than" mvm
  sed -i.bak '$d' "$F/mountinfo"; rm -f "$F/mountinfo.bak"
  mkdir -p "$MD/top/@state"
  expect_refused_unchanged "M2 an @state already at the filesystem's top level refuses" "top level already holds" mvm
  rm -rf "$MD/top"
  # sources
  mv "$GCF/auth" "$GCF/auth.gone"; expect_refused_unchanged "M2 a missing required tree refuses" "required tree auth" mvm; mv "$GCF/auth.gone" "$GCF/auth"
  mv "$GCF/platform-artifacts/key-escrow-key" "$GCF/platform-artifacts/key-escrow-key.gone"; expect_refused_unchanged "M2 a missing required key file refuses before anything stops" "key-escrow-key" mvm
  mv "$GCF/platform-artifacts/key-escrow-key.gone" "$GCF/platform-artifacts/key-escrow-key"
  rm -f "$MD/journal.json" 2>/dev/null
  # the seams cannot be used on a host
  expect_rc "M2 HSM_FAKE_HOST without HSM_TEST=1 is refused" 2 "test seam" env -u HSM_TEST HSM_FAKE_HOST=1 "$S" --plan --system "$SYS"
  expect_rc "M2 HSM_CURRENT_SYSTEM without HSM_TEST=1 is refused" 2 "test seam" env -u HSM_TEST HSM_CURRENT_SYSTEM=/tmp "$S" --plan --system "$SYS"
  expect_rc "M2 HSM_TEST_SKIP_CHECK without HSM_TEST=1 is refused" 2 "test seam" env -u HSM_TEST HSM_TEST_SKIP_CHECK=1 "$S" --plan --system "$SYS"
  expect_rc "M2 HSM_BOOT_ID_FILE without HSM_TEST=1 is refused" 2 "test seam" env -u HSM_TEST HSM_BOOT_ID_FILE=/tmp/x "$S" --plan --system "$SYS"
  expect_rc "M2 a state root outside TMPDIR under HSM_TEST=1 is refused" 2 "outside" env HSM_STATE_ROOT=/var/lib/choir-state HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" HSM_SCRATCH="$F/s" "$S" --plan --system "$SYS"
  expect_rc "M2 a move directory outside TMPDIR under HSM_TEST=1 is refused" 2 "outside" env HSM_MOVE_DIR=/var/lib/.home-state-move HSM_STATE_ROOT="$STATE" HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" HSM_SCRATCH="$F/s" "$S" --plan --system "$SYS"
  # the test cannot reach the host's units: a systemctl outside TMPDIR is refused under HSM_TEST=1
  mkdir -p "$W/outside-bin"; cp "$F/bin/systemctl" "$W/outside-bin/systemctl"
  expect_rc "M2 a systemctl outside TMPDIR under HSM_TEST=1 is refused" 2 "never reach the host" env TMPDIR="$F" PATH="$W/outside-bin:$F/bin:$PATH" HSM_TEST=1 HSM_FAKE_HOST=1 HSM_GO_CHOIR="$GCF" HSM_PGDATA="$PGF" HSM_SCRATCH="$F/var/lib/.home-state-rehearsal" HSM_STATE_ROOT="$STATE" HSM_MOVE_DIR="$MD" HSM_KEY_DIR="$GCF/platform-keys" "$S" --plan --system "$SYS"

  fi
  if sect M3; then
  # ---- M3 the whole move, once ----
  build_host; H0="$(oldhash)"; : > "$F/cp.calls"
  out="$(mvm 2>&1)"; rc=$?
  [ "$rc" = 0 ] && printf '%s' "$out" | grep -q "ABORT POINT A" && pass "M3 --move completes" || bad "M3 --move" "rc=$rc $(printf '%s' "$out" | tail -4 | tr '\n' ' ')"
  assert_moved "M3 the state is where the layout says, the keys are copied, the doors are shut, every unit is stopped"
  [ "$(oldhash)" = "$H0" ] && pass "M3 the old directories are unchanged (names, sizes, mtimes, owners, modes, contents)" || bad "M3 old trees" "changed"
  assert_reflink_only "M3 every tree copy was cp --reflink=always, and nothing else copied a tree"
  [ "$(jq -r '.steps | keys | length' "$MD/journal.json")" = 9 ] && pass "M3 the journal records every step" || bad "M3 journal" "$(jq -c .steps "$MD/journal.json")"
  # the order of the journal: stop before snapshot before ... marker after keys, check after marker
  [ "$(jq -r '[.steps.stop, .steps.snapshot, .steps.subvol, .steps.copy, .steps.verify, .steps.keys, .steps.marker, .steps.check, .steps.retire] | (. == sort) | tostring' "$MD/journal.json")" = true ] && pass "M3 the steps ran in the designed order (the marker after the keys, the gate check after the marker)" || bad "M3 order" "$(jq -c .steps "$MD/journal.json")"
  expect_rc "M3 a second --move on a moved host refuses" 2 "complete" mvm
  expect_rc "M3 --plan on a moved host refuses" 2 "journal exists" mv_run --plan --system "$SYS"
  expect_rc "M3 --status prints the summary" 0 "steps done" mv_run --status
  # the gate and the fence, run by the test itself against the finished state, and able to fail
  gt() { env HSG_ROOT="$STATE" HSG_SITE_ID=node-b HSG_NO_MOUNT_CHECK=1 HSG_OWNER="$(id -u)" HSG_ROLE_DIR="$F/role" "$ROOT_DIR/scripts/choir-state-gate" "$@" >/dev/null 2>&1; }
  gt check && gt fence postgres && gt fence vmctl && pass "M3 the gate and both fences admit the finished state" || bad "M3 gate" "refused"
  jq '.phase="quiesced"' "$STATE/.choir-home.json" > "$STATE/m.tmp" && chmod 644 "$STATE/m.tmp" && mv "$STATE/m.tmp" "$STATE/.choir-home.json"
  gt check && bad "M3 the gate admits a wrong phase" "rc=0" || pass "M3 ...and refuses the same state with the phase changed"
  # the rollback of a finished move
  expect_rc "M3 --rollback (abort point A) succeeds" 0 "rolled back" mv_run --rollback
  assert_restored "M3 and leaves the old layout whole, the doors open, the copy set aside" "$H0"
  [ -d "$MD/top/@state.set-aside-$(ls "$MD" | sed -n 's/^journal.rolled-back-\(.*\)\.json$/\1/p' | head -1)" ] && pass "M3 the copy was renamed aside, not deleted" || bad "M3 set aside" "$(ls "$MD/top" | tr '\n' ' ')"
  [ ! -e "$MD/top/@state.set-aside-"*"/.choir-home.json" ] 2>/dev/null && pass "M3 the claim inside the set-aside copy was set aside too (no system can start on it)" || bad "M3 claim" "$(ls -A "$MD"/top/@state.set-aside-* | tr '\n' ' ')"
  expect_rc "M3 a second --rollback has nothing to do" 0 "Nothing to do" mv_run --rollback
  # a fresh move works again after a rollback (the set-aside name does not block it)
  : > "$F/cp.calls"; out="$(mvm 2>&1)"; rc=$?
  [ "$rc" = 0 ] && pass "M3 a new --move after a rollback completes" || bad "M3 re-move" "rc=$rc $(printf '%s' "$out" | tail -3 | tr '\n' ' ')"
  mv_run --rollback >/dev/null 2>&1

  fi
  if sect M4; then
  # ---- M4 the switch and the doors: verify, open, abort B, abort after open ----
  build_host; H0="$(oldhash)"; mvm >/dev/null 2>&1
  expect_rc "M4 --verify before the system is switched refuses (the running system is the old one)" 2 "not the prebuilt" mv_run --verify
  step_done_verified() { jq -e '.steps.verified' "$MD/journal.json" >/dev/null 2>&1; }
  step_done_verified && bad "M4 verified is recorded after a failed verify" "yes" || pass "M4 nothing is recorded by a failed verify"
  expect_rc "M4 --open before --verify refuses" 2 "verify" mv_run --open
  fake_switch
  expect_rc "M4 --verify after the switch passes, with the doors still shut" 0 "verified" mv_run --verify
  [ "$(maskedlist)" = "caddy.service go-choir-home-ingress.service " ] && [ "$(cat "$F/units/caddy.service")" = inactive ] && pass "M4 the doors are shut after the switch and after --verify" || bad "M4 doors" "$(maskedlist)"
  # abort point B: switch back, roll back, nothing lost, no --lose-writes needed
  fake_switch_back
  expect_rc "M4 abort point B: --rollback after a verified switch and before --open needs no --lose-writes" 0 "rolled back" mv_run --rollback
  assert_restored "M4 abort B restores the old layout whole" "$H0"
  # forward: move, switch, verify, open
  mvm >/dev/null 2>&1; fake_switch; mv_run --verify >/dev/null 2>&1
  expect_rc "M4 --open opens the doors" 0 "doors are open" mv_run --open
  [ -z "$(maskedlist)" ] && [ "$(cat "$F/units/caddy.service")" = active ] && [ "$(cat "$F/units/go-choir-home-ingress.service")" = active ] && pass "M4 both doors are unmasked and active" || bad "M4 open" "$(maskedlist) $(unitsig)"
  expect_rc "M4 --verify after --open refuses (the doors are open)" 2 "opened" mv_run --verify
  expect_refused_unchanged "M4 --rollback after --open refuses without --lose-writes" "lose-writes" mv_run --rollback
  expect_refused_unchanged "M4 --rollback --lose-writes while the new system still runs refuses (switch back first)" "switch back" mv_run --rollback --lose-writes
  fake_switch_back; echo active > "$F/units/caddy.service"
  expect_rc "M4 --rollback --lose-writes after switching back succeeds" 0 "rolled back" mv_run --rollback --lose-writes
  assert_restored "M4 and restores the old layout" "$H0"

  fi
  if sect M5; then
  # ---- M5 --verify refuses on each way the new layout can be wrong, and --open then refuses ----
  verify_case() { # name substring break-command...
    local n="$1" sub="$2"; shift 2
    build_host; mvm >/dev/null 2>&1; fake_switch
    "$@"
    local out rc; out="$(mv_run --verify 2>&1)"; rc=$?
    if [ "$rc" = 2 ] && printf '%s' "$out" | grep -q -- "$sub"; then pass "M5 $n"; else bad "M5 $n" "rc=$rc out=$(printf '%s' "$out" | tail -3 | tr '\n' ' ')"; fi
    out="$(mv_run --open 2>&1)"; rc=$?
    [ "$rc" = 2 ] && [ "$(maskedlist)" = "${MASKEXP-caddy.service go-choir-home-ingress.service }" ] && pass "M5 $n: --open refuses and the doors stay shut" || bad "M5 $n: --open" "rc=$rc masked=$(maskedlist)"
    jq -e '.open_begun == false' "$MD/journal.json" >/dev/null || bad "M5 $n: intent" "open_begun was set by a refused open"
  }
  verify_case "a unit that was active is not" "go-choir-maild.service" sh -c "echo inactive > '$F/units/go-choir-maild.service'"
  verify_case "PostgreSQL's identifier differs" "identifier" sh -c "echo 9 > '$STATE/postgresql/17/PG_IDENT'"
  verify_case "a tape file is gone" "is gone" rm -f "$STATE/platform-artifacts/tape/seg-0002"
  verify_case "a tape file shrank" "smaller" sh -c ": > '$STATE/platform-artifacts/tape/seg-0002'"
  MASKEXP="go-choir-home-ingress.service " verify_case "a door is unmasked" "must stay shut" rm -f "$F/masked/caddy.service"
  verify_case "a door is running" "is active" sh -c "echo active > '$F/units/go-choir-home-ingress.service'"
  verify_case "the claim's phase is wrong (the gate refuses)" "gate refuses" sh -c "jq '.phase=\"quiesced\"' '$STATE/.choir-home.json' > '$STATE/m.tmp' && chmod 644 '$STATE/m.tmp' && mv '$STATE/m.tmp' '$STATE/.choir-home.json'"
  verify_case "the claim names another site" "gate refuses" sh -c "jq '.site_id=\"node-a\"' '$STATE/.choir-home.json' > '$STATE/m.tmp' && chmod 644 '$STATE/m.tmp' && mv '$STATE/m.tmp' '$STATE/.choir-home.json'"
  verify_case "a left marker at the claim's epoch (the fence refuses)" "fence refuses" sh -c "printf '{\"epoch\":1}' > '$F/role/left.json'"
  verify_case "the controller restarted" "restarted" sh -c "echo 1 > '$F/nrestarts.go-choir-vmctl.service'"
  verify_case "the gate unit is not active" "choir-state-gate" sh -c "echo inactive > '$F/units/choir-state-gate.service'"
  verify_case "the state is not mounted" "not mounted" sh -c "awk -v d='$STATE' '\$5 != d' '$F/mountinfo' > '$F/mi' && mv '$F/mi' '$F/mountinfo'"
  verify_case "the running system is still the old one" "not the prebuilt" ln -sfn "$F/sys-old" "$F/current"

  fi
  if sect M6; then
  # ---- M6 failures inside steps leave the old layout whole and the rollback works ----
  failure_then_rollback() { # name substring VAR=val... : the move fails (rc 2) with the message, never starts a unit, never writes a marker; rollback restores
    local n="$1" sub="$2"; shift 2
    build_host; H0="$(oldhash)"; : > "$F/cp.calls"
    local out rc; out="$(mv_extra "$@" -- --move --system "$SYS" 2>&1)"; rc=$?
    if [ "$rc" = 2 ] && printf '%s' "$out" | grep -q -- "$sub"; then pass "M6 $n: the move stops with its message"; else bad "M6 $n" "rc=$rc out=$(printf '%s' "$out" | tail -3 | tr '\n' ' ')"; fi
    [ ! -e "$STATE/.choir-home.json" ] && pass "M6 $n: no claim was written" || bad "M6 $n: claim" "a marker exists"
    if jq -e '.steps.stop' "$MD/journal.json" >/dev/null 2>&1; then [ "$(unitsig | tr ' ' '\n' | grep '=active' | tr '\n' ' ')" = "go-choir-tunnel-peer.service=active " ] || bad "M6 $n: a unit is active after the stop step" "$(unitsig)"; fi
    [ "$(oldhash)" = "$H0" ] && pass "M6 $n: the old directories are unchanged" || bad "M6 $n: old trees" "changed"
    if [ -e "$MD/journal.json" ]; then
      out="$(mv_run --move --system "$SYS" 2>&1)"; rc=$?
      if [ "$rc" = 2 ]; then pass "M6 $n: a plain rerun refuses or fails again, it never starts on a half copy ($(printf '%s' "$out" | grep -o 'rollback' | head -1))"
      elif [ "$rc" = 0 ]; then pass "M6 $n: a plain rerun resumed and completed (it could prove the copy whole)"; else bad "M6 $n: rerun" "rc=$rc"; fi
      expect_rc "M6 $n: --rollback succeeds" 0 "rolled back" mv_run --rollback
    else pass "M6 $n: no journal: nothing to roll back"; fi
    assert_restored "M6 $n: restored whole" "$H0"
  }
  failure_then_rollback "a reflink that fails stops the copy and is never replaced by a plain copy" "never a byte copy" FAKE_CP_FAIL_AT=3
  assert_reflink_only "M6 ...and no cp call without --reflink=always was made (after the failed reflink and the rerun)"
  failure_then_rollback "a copy that differs in content fails the verification" "verification failed" FAKE_CP_CORRUPT_AT=2
  failure_then_rollback "a copy that lost a file fails the verification" "verification failed" FAKE_CP_DROP_AT=1
  failure_then_rollback "PostgreSQL that is not shut down after its stop refuses" "not 'shut down'" FAKE_PG_STATE="in production"
  failure_then_rollback "a unit that will not stop" "cannot stop go-choir-vmctl" FAKE_STOP_FAIL=go-choir-vmctl.service
  failure_then_rollback "a snapshot that cannot be made" "refused: the snapshot failed" FAKE_BTRFS_FAIL="subvolume snapshot"
  failure_then_rollback "a subvolume that cannot be created" "btrfs subvolume create .* failed" FAKE_BTRFS_FAIL="subvolume create"
  failure_then_rollback "a mount that fails" "refused: cannot mount" FAKE_MOUNT_FAIL=1
  # a key file that exists at the destination with other content is never overwritten
  build_host; H0="$(oldhash)"; mkdir -p "$GCF/platform-keys"; chmod 700 "$GCF/platform-keys"; echo different > "$GCF/platform-keys/signing-key"
  out="$(mvm 2>&1)"; rc=$?
  [ "$rc" = 2 ] && printf '%s' "$out" | grep -q "differs from the source: never overwritten" && [ "$(cat "$GCF/platform-keys/signing-key")" = different ] && pass "M6 a key file that already differs at the destination is never overwritten" || bad "M6 key overwrite" "rc=$rc $(printf '%s' "$out" | tail -2 | tr '\n' ' ')"
  [ ! -e "$STATE/.choir-home.json" ] && pass "M6 ...and no claim was written after it" || bad "M6 claim after key refusal" "marker exists"
  mv_run --rollback >/dev/null 2>&1
  rm -rf "$GCF/platform-keys/signing-key"
  # an identical key file already at the destination is accepted
  build_host; mkdir -p "$GCF/platform-keys"; chmod 700 "$GCF/platform-keys"; cp -p "$GCF/platform-artifacts/signing-key" "$GCF/platform-keys/signing-key"
  mvm >/dev/null 2>&1 && pass "M6 an identical key file at the destination is accepted" || bad "M6 identical key" "refused"
  mv_run --rollback >/dev/null 2>&1

  fi
  if sect M7; then
  # ---- M7 a kill at every step, then a rerun, then a rollback ----
  HOOKS="stop:begin stop:mid snapshot:begin subvol:begin subvol:made copy:begin copy:mid verify:begin keys:begin keys:mid marker:begin check:begin retire:begin retire:end"
  for hook in $HOOKS; do
    # branch 1: kill, then rerun --move, then rollback
    build_host; H0="$(oldhash)"
    if ! kill_at "$hook" --move --system "$SYS"; then bad "M7 kill at $hook" "the program never reached the hook: $(tail -2 "$W/kill.out" | tr '\n' ' ')"; continue; fi
    [ "$(oldhash)" = "$H0" ] || bad "M7 kill at $hook: old trees" "changed by the killed run"
    # never a start on a half copy: no unit is active, and a claim exists only after a verified copy
    if jq -e '.steps.snapshot' "$MD/journal.json" >/dev/null 2>&1; then   # from the snapshot on, no home unit runs
      [ "$(unitsig | tr ' ' '\n' | grep '=active' | tr '\n' ' ')" = "go-choir-tunnel-peer.service=active " ] || bad "M7 kill at $hook: units" "a unit is active after the kill: $(unitsig)"
    fi
    if [ -e "$STATE/.choir-home.json" ]; then jq -e '.steps.verify and .steps.keys' "$MD/journal.json" >/dev/null 2>&1 || bad "M7 kill at $hook: claim before proof" "a claim exists but the journal does not record verify and keys"; fi
    out="$(mv_run --move --system "$SYS" 2>&1)"; rc=$?
    case "$rc" in
      0) assert_moved "M7 kill at $hook, rerun: resumed and completed, state whole"; assert_reflink_only "M7 kill at $hook, rerun: reflink only" ;;
      2) if printf '%s' "$out" | grep -q -- "--rollback"; then pass "M7 kill at $hook, rerun: refused naming --rollback"; else bad "M7 kill at $hook, rerun" "refused without naming the way out: $(printf '%s' "$out" | tail -2 | tr '\n' ' ')"; fi
         [ ! -e "$STATE/.choir-home.json" ] || jq -e '.steps.verify' "$MD/journal.json" >/dev/null 2>&1 || bad "M7 kill at $hook: claim after refusal" "claim on an unverified copy" ;;
      *) bad "M7 kill at $hook, rerun" "rc=$rc $(printf '%s' "$out" | tail -2 | tr '\n' ' ')" ;;
    esac
    mv_run --rollback >/dev/null 2>&1; assert_restored "M7 kill at $hook, rerun, rollback: the old layout is whole" "$H0"
    # branch 2: kill, then rollback straight away, then a whole new move
    build_host; H0="$(oldhash)"
    kill_at "$hook" --move --system "$SYS" || { bad "M7 kill at $hook (2)" "never reached"; continue; }
    expect_rc "M7 kill at $hook, rollback: succeeds" 0 "ROLLED BACK\|rolled back\|Nothing to do" mv_run --rollback
    assert_restored "M7 kill at $hook, rollback: the old layout is whole" "$H0"
    case "$hook" in stop:mid|copy:mid|marker:begin)
      out="$(mvm 2>&1)"; rc=$?
      [ "$rc" = 0 ] && pass "M7 kill at $hook, rollback, move again: completes" || bad "M7 kill at $hook: move after rollback" "rc=$rc $(printf '%s' "$out" | tail -2 | tr '\n' ' ')"
      mv_run --rollback >/dev/null 2>&1 ;;
    esac
  done
  # a kill before the journal exists changes nothing (the clock check and the lock come first)
  # a kill in the middle of the copy (the intent is recorded, nothing is verified)
  build_host; H0="$(oldhash)"
  HSM_TEST_HOLD_AFTER=copy:mid mv_bg --move --system "$SYS" >"$W/kill.out" 2>&1 & kp=$!
  for i in $(seq 1 1500); do [ -e "$MD/held.copy_mid" ] && break; sleep 0.1; done
  kids="$(pgrep -P "$kp" 2>/dev/null)"; kill -9 "$kp" $kids 2>/dev/null; wait "$kp" 2>/dev/null; rm -f "$MD/held.copy_mid"
  jq -e '.begun.copy and (.steps.copy | not)' "$MD/journal.json" >/dev/null 2>&1 && pass "M7 a kill between the copy and its mark leaves the intent and no completion" || bad "M7 copy intent" "$(jq -c '{begun,steps}' "$MD/journal.json" 2>/dev/null)"
  expect_rc "M7 ...and a plain rerun refuses to trust that copy" 2 "rollback" mvm
  mv_run --rollback >/dev/null 2>&1; assert_restored "M7 ...and the rollback restores" "$H0"

  fi
  if sect M8; then
  # ---- M8 a reboot or a started unit between runs makes the copy stale ----
  build_host; H0="$(oldhash)"; kill_at snapshot:end --move --system "$SYS"
  echo boot2 > "$F/bootid"
  expect_rc "M8 a host that rebooted since the snapshot refuses a resume" 2 "rebooted" mvm
  echo boot1 > "$F/bootid"; echo active > "$F/units/go-choir-auth.service"
  expect_rc "M8 a home unit that ran since the snapshot refuses a resume" 2 "has run since\|stale" mvm
  expect_rc "M8 the rollback restores" 0 "rolled back" mv_run --rollback
  assert_restored "M8 restored" "$H0"
  # a journal for another system
  build_host; kill_at stop:end --move --system "$SYS"; mkdir -p "$F/sys-other/bin" "$F/sys-other/etc/systemd/system"; cp "$F/sys-new/bin/switch-to-configuration" "$F/sys-other/bin/"; cp "$F/sys-new/etc/systemd/system/"*.service "$F/sys-other/etc/systemd/system/"; cp "$F/sys-new/etc/fstab" "$F/sys-other/etc/"
  expect_rc "M8 a journal begun for another system refuses a resume" 2 "another\|not $F/sys-other\|begun for" mv_run --move --system "$F/sys-other"
  mv_run --rollback >/dev/null 2>&1
  # a journal that does not parse
  build_host; mkdir -p "$MD"; echo '{"schema":1' > "$MD/journal.json"
  expect_rc "M8 an unparseable journal refuses --move" 2 "does not parse" mvm
  expect_rc "M8 an unparseable journal refuses --rollback and changes nothing" 2 "does not parse" mv_run --rollback
  [ -z "$(maskedlist)" ] && pass "M8 ...nothing was masked" || bad "M8 masks" "$(maskedlist)"

  fi
  if sect M9; then
  # ---- M9 a kill at every step of the rollback, then the rollback again ----
  for hook in rb:begin rb:marker rb:unmount rb:subvol rb:snapshot rb:units rb:doors; do
    build_host; H0="$(oldhash)"; mvm >/dev/null 2>&1
    if ! kill_at "$hook" --rollback; then bad "M9 kill at $hook" "never reached: $(tail -2 "$W/kill.out" | tr '\n' ' ')"; continue; fi
    case "$hook" in
      rb:marker|rb:unmount) [ ! -e "$STATE/.choir-home.json" ] && pass "M9 kill at $hook: the claim is already set aside (nothing can start on the copy)" || bad "M9 kill at $hook: claim" "still there" ;;
      rb:subvol|rb:snapshot|rb:units|rb:doors) ! statemounted && pass "M9 kill at $hook: the state is unmounted" || bad "M9 kill at $hook: mount" "still mounted" ;;
    esac
    [ "$(oldhash)" = "$H0" ] && pass "M9 kill at $hook: the old trees are unchanged" || bad "M9 kill at $hook: old trees" "changed"
    expect_rc "M9 kill at $hook: a second --rollback completes" 0 "rolled back" mv_run --rollback
    assert_restored "M9 kill at $hook, rollback again: the old layout is whole" "$H0"
    [ -n "$(ls -d "$MD"/top/@state.set-aside-* 2>/dev/null)" ] && pass "M9 kill at $hook: the copy is set aside, not deleted" || bad "M9 kill at $hook: set aside" "no set-aside subvolume"
  done
  # a busy mount refuses and forces nothing
  build_host; H0="$(oldhash)"; mvm >/dev/null 2>&1
  out="$(FAKE_UMOUNT_BUSY=1 mv_extra FAKE_UMOUNT_BUSY=1 -- --rollback 2>&1)"; rc=$?
  [ "$rc" = 2 ] && printf '%s' "$out" | grep -q "holds it" && statemounted && [ "$(maskedlist)" = "caddy.service go-choir-home-ingress.service " ] && pass "M9 a mount that is busy refuses the rollback, forces nothing and leaves the doors shut" || bad "M9 busy" "rc=$rc"
  expect_rc "M9 and the rollback succeeds when it is free" 0 "rolled back" mv_run --rollback
  assert_restored "M9 busy case restored" "$H0"
  # a unit that will not start leaves the doors shut, and the rollback can be repeated
  build_host; H0="$(oldhash)"; mvm >/dev/null 2>&1
  out="$(mv_extra FAKE_START_FAIL=go-choir-gateway.service -- --rollback 2>&1)"; rc=$?
  [ "$rc" = 2 ] && [ "$(maskedlist)" = "caddy.service go-choir-home-ingress.service " ] && pass "M9 a unit that will not start leaves the doors shut" || bad "M9 start fail" "rc=$rc masked=$(maskedlist)"
  expect_rc "M9 and the rollback repeated completes" 0 "rolled back" mv_run --rollback
  assert_restored "M9 start-fail case restored" "$H0"
  # a rollback beside a deploy, and two programs at once
  build_host; mvm >/dev/null 2>&1; ( exec 9>>"$GCF/ci-gate-floor.lock"; flock -x 9; sleep 6 ) & dpid=$!; sleep 1
  expect_rc "M9 --rollback beside a deploy refuses" 2 "a deploy holds" mv_run --rollback
  wait "$dpid" 2>/dev/null
  ( exec 8>>"$F/var/lib/.home-state-rehearsal.lock"; flock -x 8; sleep 6 ) & lp=$!; sleep 1
  expect_rc "M9 --rollback beside another run of the program refuses" 2 "is held" mv_run --rollback
  expect_rc "M9 --move beside another run of the program refuses" 2 "is held" mvm
  wait "$lp" 2>/dev/null
  mv_run --rollback >/dev/null 2>&1
  # the rollback is not refused by the clock (home down is worse), the move is
  build_host; mvm >/dev/null 2>&1
  HSM_NOW=0230 expect_rc "M9 --rollback at 02:30 is not refused by the clock" 0 "rolled back" mv_run --rollback
  # static: the gate's own seams are scrubbed from the environment of a host run
  grep -q 'env -u HSG_NO_MOUNT_CHECK -u HSG_OWNER -u HSG_NO_CHOWN -u HSG_ROLE_DIR' "$S" && pass "M10 a host run scrubs the gate's test seams from the environment" || bad "M10 scrub" "not found"
  fi
else
  echo "SKIPPED tier F: needs GNU stat and realpath, jq, flock, a find with -printf, GNU shuf and pgrep, and not root on Linux (nothing proved for the move's journal, steps, refusals and rollback)"
fi

# ---- tier C -----------------------------------------------------------------
if [ "$(uname -s)" = Linux ] && [ "$(id -u)" = 0 ] && command -v mkfs.btrfs >/dev/null && command -v losetup >/dev/null && command -v btrfs >/dev/null; then
  IMG="$(mktemp "${TMPDIR:-/tmp}/hsm-img.XXXXXX")"; MNT="$(mktemp -d "${TMPDIR:-/tmp}/hsm-mnt.XXXXXX")"
  truncate -s 3G "$IMG"; mkfs.btrfs -q "$IMG"
  LOOP="$(losetup --find --show "$IMG")"
  cleanup_c() { umount "$MNT" 2>/dev/null; losetup -d "$LOOP" 2>/dev/null; rm -rf "$IMG" "$MNT"; }
  trap 'cleanup_c; rm -rf "$W"' EXIT
  mount "$LOOP" "$MNT" || { bad "C setup" "mount failed"; exit 1; }
  GCD="$MNT/gc"; PGD="$MNT/pg/17"
  mkdir -p "$GCD/platform-artifacts/sha256" "$GCD/auth" "$GCD/mail" "$PGD"
  head -c 3000000 /dev/urandom > "$GCD/platform-artifacts/sha256/obj"
  echo db > "$GCD/auth/auth.db"; echo m > "$GCD/mail/mail.db"; echo 17 > "$PGD/PG_VERSION"
  : > "$GCD/platform-artifacts/signing-key"
  run() { HSM_TEST=1 HSM_GO_CHOIR="$GCD" HSM_PGDATA="$PGD" HSM_SCRATCH="$MNT/.home-state-rehearsal" HSM_NOW=1200 HSM_FLOOR_GIB=1 "$S" "$@"; }
  # what is left behind: hsm- subvolumes plus the scratch directory (the empty lock file beside it stays, by design)
  leftovers() { echo $(( $(btrfs subvolume list "$MNT" | grep -c hsm-) + $([ -e "$MNT/.home-state-rehearsal" ] && echo 1 || echo 0) )); }
  # the fixture lives on its own mount; the script finds it as the filesystem
  out="$(run --check 2>&1)"; rc=$?
  # the fixture's root is a subvolume root (inode 256), so nested-subvolume detection
  # must not fire on the tree itself
  if [ "$rc" = 0 ] && printf '%s' "$out" | grep -q 'nothing blocks'; then pass "T6 clean fixture passes --check"; else bad "T6 clean --check" "rc=$rc $(printf '%s' "$out" | tail -4 | tr '\n' ' ')"; fi
  touch "$GCD/mail/nocow"; chattr +C "$GCD/mail/nocow"
  out="$(run --check 2>&1)"; rc=$?
  if [ "$rc" = 1 ] && printf '%s' "$out" | grep -q 'copy-on-write is off'; then pass "T6 nocow file refused"; else bad "T6 nocow" "rc=$rc"; fi
  rm -f "$GCD/mail/nocow"
  btrfs subvolume create "$GCD/auth/inner" >/dev/null
  out="$(run --check 2>&1)"; rc=$?
  if [ "$rc" = 1 ] && printf '%s' "$out" | grep -q 'nested subvolume'; then pass "T6 nested subvolume refused"; else bad "T6 nested subvolume" "rc=$rc"; fi
  btrfs subvolume delete "$GCD/auth/inner" >/dev/null
  ln -s /tmp "$GCD/auth/out"
  out="$(run --check 2>&1)"; rc=$?
  if [ "$rc" = 1 ] && printf '%s' "$out" | grep -q 'symlink leaves'; then pass "T6 escaping symlink refused"; else bad "T6 symlink" "rc=$rc"; fi
  rm -f "$GCD/auth/out"
  # rehearse. The live-tree metadata is taken HERE, after this test's own changes to the fixture
  # (the nocow file, the nested subvolume and the link above each changed a directory's mtime)
  before="$(cd "$MNT" && find gc pg -printf '%p %s %T@ %U %m\n' | sort | sha256sum)"
  out="$(run --rehearse --no-pg 2>&1)"; rc=$?
  if [ "$rc" = 0 ] && printf '%s' "$out" | grep -q 'rehearsal passed'; then pass "T8 rehearsal passes on the fixture"; else bad "T8 rehearsal" "rc=$rc $(printf '%s' "$out" | tail -5 | tr '\n' ' ')"; fi
  left="$(leftovers)"
  [ "$left" = 0 ] && pass "T7 nothing left after success" || bad "T7 leftovers after success" "$left: $(btrfs subvolume list "$MNT" | grep hsm- | tr '\n' ' ') $(ls -A "$MNT" | tr '\n' ' ')"
  after="$(cd "$MNT" && find gc pg -printf '%p %s %T@ %U %m\n' | sort | sha256sum)"
  if [ "$before" = "$after" ]; then pass "T8 the old paths are unchanged (names, sizes, mtimes, owners, modes)"; else bad "T8 old paths changed" "metadata differs"; fi
  # failure after the copy: cleanup by the trap
  HSM_TEST_FAIL_AFTER=copy run --rehearse --no-pg >/dev/null 2>&1; rc=$?
  left="$(leftovers)"
  [ "$rc" = 1 ] && [ "$left" = 0 ] && pass "T7 nothing left after a failure" || bad "T7 after failure" "rc=$rc left=$left"
  # a killed run: the SCRIPT is killed (not a wrapper), mid-run, after it made a snapshot
  HSM_TEST=1 HSM_GO_CHOIR="$GCD" HSM_PGDATA="$PGD" HSM_SCRATCH="$MNT/.home-state-rehearsal" HSM_NOW=1200 HSM_FLOOR_GIB=1 HSM_TEST_HOLD_AFTER=snapshot "$S" --rehearse --no-pg >/dev/null 2>&1 &
  kp=$!
  for _ in $(seq 1 60); do [ -n "$(ls "$MNT/.home-state-rehearsal/hsm-snaps" 2>/dev/null)" ] && break; sleep 0.5; done
  kill -9 "$kp" 2>/dev/null; wait "$kp" 2>/dev/null
  made="$(btrfs subvolume list "$MNT" | grep -c hsm-)"
  [ "$made" -gt 0 ] && pass "T7 the kill left a snapshot to clean (the test is real: $made subvolume(s))" || bad "T7 the kill" "nothing was left by the killed run"
  for _ in $(seq 1 60); do flock -n "$MNT/.home-state-rehearsal.lock" true 2>/dev/null && break; sleep 0.5; done
  run --check >/dev/null 2>&1; out="$(run --check 2>&1)"
  printf '%s' "$out" | grep -q "killed run left" && pass "T13 --check says a killed run left something" || bad "T13 --check warning" "no warning in the output"
  run --cleanup >/dev/null 2>&1
  left="$(leftovers)"
  [ "$left" = 0 ] && pass "T7 nothing left after kill and --cleanup" || bad "T7 after kill" "$left"
  # T9: the copy is a reflink or nothing: a cp that refuses --reflink=always stops the run, and no cp without it is made
  mkdir -p "$W/stubbin"; cat > "$W/stubbin/cp" <<STUB
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "$W/cp.calls"
for a in "\$@"; do [ "\$a" = "--reflink=always" ] && exit 1; done
exec $(command -v cp) "\$@"
STUB
  chmod +x "$W/stubbin/cp"; : > "$W/cp.calls"
  out="$(PATH="$W/stubbin:$PATH" run --rehearse --no-pg 2>&1)"; rc=$?
  if [ "$rc" != 0 ] && printf '%s' "$out" | grep -q "never a byte copy" && ! grep -v -- "--reflink=always" "$W/cp.calls" | grep -q .; then pass "T9 a refused reflink stops the run; no byte copy was tried"; else bad "T9 reflink" "rc=$rc calls=$(grep -vc -- --reflink=always "$W/cp.calls")"; fi
  left="$(leftovers)"
  [ "$left" = 0 ] && pass "T9 and it cleaned up" || bad "T9 cleanup" "$left"
  # T11 end to end: a planted tablespace link and a planted pg_wal link in the source refuse before any server starts
  mkdir -p "$W/pgbin"
  for t in postgres pg_controldata; do printf '#!/bin/sh\necho started >> "%s/started"\n' "$W" > "$W/pgbin/$t"; chmod +x "$W/pgbin/$t"; done
  printf '#!/bin/sh\nexit 1\n' > "$W/pgbin/pg_isready"; chmod +x "$W/pgbin/pg_isready"
  chown -R 71:71 "$PGD"; chmod 0700 "$PGD"; mkdir -p "$PGD/pg_tblspc" "$PGD/pg_wal"
  for plant in tblspc wal; do
    rm -f "$W/started"
    if [ "$plant" = tblspc ]; then ln -s "$GCD" "$PGD/pg_tblspc/16384"; else rmdir "$PGD/pg_wal"; ln -s "$GCD" "$PGD/pg_wal"; fi
    out="$(PG_BIN="$W/pgbin" run --rehearse 2>&1)"; rc=$?
    if [ "$rc" != 0 ] && [ ! -e "$W/started" ] && printf '%s' "$out" | grep -q "no server was started"; then pass "T11 planted $plant link: refused, no server started"; else bad "T11 planted $plant" "rc=$rc started=$([ -e "$W/started" ] && echo yes || echo no) $(printf '%s' "$out" | tail -2 | tr '\n' ' ')"; fi
    if [ "$plant" = tblspc ]; then rm -f "$PGD/pg_tblspc/16384"; else rm -f "$PGD/pg_wal"; mkdir "$PGD/pg_wal"; fi
  done
  # T12: a live path is hidden from the server's namespace, and only there
  mkdir -p "$W/live"; echo secret > "$W/live/file"
  seen="$(. "$S"; with_hidden "$W/live" ls -A "$W/live" 2>&1 | tr '\n' ' ')"
  [ -z "$seen" ] && [ -f "$W/live/file" ] && pass "T12 the hidden path is empty inside and untouched outside" || bad "T12 hide" "inside saw: '$seen'"
  out="$(. "$S"; with_hidden "$W/live:/nonexistent-hsm-path/x" true 2>&1)"; rc=$?
  [ "$rc" = 97 ] && pass "T12 a path that cannot be hidden refuses (rc 97)" || bad "T12 refuse" "rc=$rc $out"
  # T13: locks
  ( exec 8>>"$MNT/.home-state-rehearsal.lock"; flock -n 8 && sleep 6 ) &
  lp=$!; sleep 1
  out="$(run --rehearse --no-pg 2>&1)"; rc=$?
  [ "$rc" = 2 ] && printf '%s' "$out" | grep -q "is held" && pass "T13 a second run is refused while one holds the lock" || bad "T13 lock" "rc=$rc $out"
  out="$(run --cleanup 2>&1)"; rc=$?
  [ "$rc" = 2 ] && pass "T13 a cleanup is refused beside a run" || bad "T13 cleanup beside run" "rc=$rc"
  wait "$lp" 2>/dev/null
  # a deploy holding its lock refuses a rehearsal
  : > "$GCD/ci-gate-floor.lock"
  ( exec 9>>"$GCD/ci-gate-floor.lock"; flock -x 9 && sleep 6 ) &
  dp=$!; sleep 1
  out="$(run --rehearse --no-pg 2>&1)"; rc=$?
  [ "$rc" = 2 ] && printf '%s' "$out" | grep -q "a deploy holds" && pass "T13 a rehearsal is refused while a deploy holds its lock" || bad "T13 deploy lock" "rc=$rc $out"
  wait "$dp" 2>/dev/null
  # the sample directory is beside the live tree, not inside it, and a kill leaves nothing in the tree
  run --check --sample 5 >/dev/null 2>&1
  ls -A "$GCD" | grep -q "hsm-sample" && bad "T13 sample inside the live tree" "found" || pass "T13 the sample directory is not in the live tree and is gone after the run"
  # T15: the move on real btrfs: the real snapshot, the real mount of @state made at the top level, the real
  # reflink across subvolumes (cp --reflink=always, never replaced), the real gate check (mount point, btrfs,
  # inode 256) and fence; only systemctl, pgrep and pg_controldata are stubs (the host's init system and the
  # database binaries). The program under test is a copy in a directory the database user can read.
  if command -v jq >/dev/null 2>&1 && command -v setpriv >/dev/null 2>&1; then
    CF="$W/cf"; mkdir -p "$CF/units" "$CF/masked" "$CF/pgbin" "$CF/bin" "$CF/prog" "$CF/sys-old/etc/systemd/system" "$CF/sys-new/bin" "$CF/sys-new/etc/systemd/system"
    chmod 711 "$W"; chmod 755 "$CF" "$CF/prog" "$CF/pgbin" "$CF/bin" "$CF/units"
    cp "$S" "$ROOT_DIR/scripts/choir-state-gate" "$CF/prog/"; chmod 755 "$CF/prog"/*
    F="$CF"; make_common_stubs; chmod 755 "$CF/bin"/* "$CF/pgbin"/*
    CST="$W/cstate"; TG="$MNT/c15"; TGC="$TG/gc"; TPG="$TG/pg/17"
    mkdir -p "$TGC/platform-artifacts/sha256" "$TGC/auth" "$TGC/mail" "$TPG" "$CST"
    head -c 2000000 /dev/urandom > "$TGC/platform-artifacts/sha256/obj"; echo k1 > "$TGC/platform-artifacts/signing-key"; echo k2 > "$TGC/platform-artifacts/key-escrow-key"
    echo db > "$TGC/auth/auth.db"; echo m > "$TGC/mail/mail.db"; echo 17 > "$TPG/PG_VERSION"; echo 7000000000000000009 > "$TPG/PG_IDENT"
    chown -R 65534:65534 "$TPG"; chmod 700 "$TPG"
    for u in postgresql.service go-choir-vmctl.service caddy.service go-choir-home-ingress.service; do
      echo active > "$CF/units/$u"; echo "[Service]" > "$CF/sys-old/etc/systemd/system/$u"
      printf '[Unit]\nRequires=choir-state-gate.service\n[Service]\nEnvironment=X=%s/x\n' "$CST" > "$CF/sys-new/etc/systemd/system/$u"
    done
    printf '[Service]\n' > "$CF/sys-new/etc/systemd/system/choir-state-gate.service"; printf '#!/bin/sh\nexit 0\n' > "$CF/sys-new/bin/switch-to-configuration"; chmod +x "$CF/sys-new/bin/switch-to-configuration"
    printf '/dev/x %s btrfs subvol=@state,compress=zstd,noatime,nofail 0 0\n' "$CST" > "$CF/sys-new/etc/fstab"; ln -sfn "$CF/sys-old" "$CF/current"; echo boot1 > "$CF/bootid"
    runc() { env PATH="$CF/bin:$PATH" FAKE_ROOT="$CF" HSM_TEST=1 HSM_GO_CHOIR="$TGC" HSM_PGDATA="$TPG" HSM_SCRATCH="$TG/.home-state-rehearsal" HSM_STATE_ROOT="$CST" \
        HSM_MOVE_DIR="$TG/.mv" HSM_KEY_DIR="$TGC/platform-keys" HSM_NOW=1200 HSM_FLOOR_GIB=1 HSM_CURRENT_SYSTEM="$CF/current" HSM_BOOT_ID_FILE="$CF/bootid" PG_BIN="$CF/pgbin" "$CF/prog/home-state-move" "$@"; }
    oh() { ( cd "$TG" && find gc pg -not -path 'gc/platform-keys*' -not -name ci-gate-floor.lock -mindepth 1 -printf '%p %y %s %T@ %U %m\n' | sort | sha256sum ); }
    h0="$(oh)"
    out="$(runc --plan --system "$CF/sys-new" 2>&1)"; rc=$?
    [ "$rc" = 0 ] && pass "T15 --plan on real btrfs (the real standing-conditions check included)" || bad "T15 plan" "rc=$rc $(printf '%s' "$out" | tail -4 | tr '\n' ' ')"
    out="$(runc --move --system "$CF/sys-new" 2>&1)"; rc=$?
    [ "$rc" = 0 ] && pass "T15 --move completes on real btrfs" || bad "T15 move" "rc=$rc $(printf '%s' "$out" | tail -5 | tr '\n' ' ')"
    [ "$(findmnt -no FSTYPE,OPTIONS -T "$CST" | cut -d' ' -f1)" = btrfs ] && findmnt -no OPTIONS "$CST" | grep -q 'subvol=/@state' && mountpoint -q "$CST" && pass "T15 @state is a real mount of the subvolume at the state root" || bad "T15 mount" "$(findmnt -no TARGET,OPTIONS -T "$CST")"
    [ "$(stat -c %i "$CST")" = 256 ] && cmp -s "$TGC/platform-artifacts/sha256/obj" "$CST/platform-artifacts/sha256/obj" && [ ! -e "$CST/platform-artifacts/signing-key" ] && cmp -s "$TGC/platform-artifacts/signing-key" "$TGC/platform-keys/signing-key" && pass "T15 the copy is whole, the keys went to the key directory" || bad "T15 copy" "differs"
    [ "$(oh)" = "$h0" ] && pass "T15 the old directories are unchanged" || bad "T15 old trees" "changed"
    ( cd "$MNT" && btrfs subvolume list . | grep -q 'path @state$' ) && pass "T15 @state exists at the top level of the filesystem" || bad "T15 subvolume" "$(btrfs subvolume list "$MNT" | tr '\n' ' ')"
    ls -d "$TG/.mv"/snap-* >/dev/null 2>&1 && bad "T15 snapshot" "left behind" || pass "T15 the move's snapshot is gone"
    out="$(runc --rollback 2>&1)"; rc=$?
    [ "$rc" = 0 ] && ! mountpoint -q "$CST" && pass "T15 --rollback unmounts the state" || bad "T15 rollback" "rc=$rc $(printf '%s' "$out" | tail -3 | tr '\n' ' ')"
    ( cd "$MNT" && btrfs subvolume list . ) | grep -q 'path @state.set-aside-' && ! ( cd "$MNT" && btrfs subvolume list . ) | grep -q 'path @state$' && pass "T15 the copy is renamed aside, not deleted" || bad "T15 set aside" "$(btrfs subvolume list "$MNT" | tr '\n' ' ')"
    [ "$(oh)" = "$h0" ] && pass "T15 and the old directories are still unchanged" || bad "T15 old trees after rollback" "changed"
    runc --move --system "$CF/sys-new" >/dev/null 2>&1 && pass "T15 a second move after the rollback completes" || bad "T15 re-move" "refused"
    runc --rollback >/dev/null 2>&1
  else echo "SKIPPED T15 the move on real btrfs: needs jq and setpriv"; fi
else
  echo "SKIPPED tier C: needs Linux, root, mkfs.btrfs, losetup and btrfs (nothing proved for T6 to T9; the lead runs it on Node B)"
fi

if [ "$fails" = 0 ]; then echo "test-home-state-move: all run checks passed"; exit 0; fi
echo "test-home-state-move: $fails failed"; exit 1
