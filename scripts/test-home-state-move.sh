#!/usr/bin/env bash
# Tests for scripts/home-state-move (--check, --rehearse, --cleanup; the move
# itself is not built, and the test says so).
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
# Tiers. A: any host with bash (always). B: GNU find/stat/realpath on PATH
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
export HSM_TEST=1 HSM_GO_CHOIR="$W/fix/gc" HSM_PGDATA="$W/fix/pg/17" HSM_SCRATCH="$W/fix/.home-state-rehearsal"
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
expect_refuse "T1 --move refuses" "not built" "$S" --move
expect_refuse "T1 --rollback refuses" "not built" "$S" --rollback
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
  for d in /nix/store/*-findutils-*/bin /nix/store/*-coreutils-9*/bin; do [ -x "$d/find" ] && PATH="$d:$PATH"; [ -x "$d/stat" ] && PATH="$d:$PATH"; done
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
else
  echo "SKIPPED tier C: needs Linux, root, mkfs.btrfs, losetup and btrfs (nothing proved for T6 to T9; the lead runs it on Node B)"
fi

if [ "$fails" = 0 ]; then echo "test-home-state-move: all run checks passed"; exit 0; fi
echo "test-home-state-move: $fails failed"; exit 1
