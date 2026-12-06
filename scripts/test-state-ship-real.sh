#!/usr/bin/env bash
# The real tier of state shipping (internal/stateship/real_tier_test.go).
#
# The unit tests use fakes for btrfs, ssh, PostgreSQL and SQLite; this tier runs
# the real binary against real btrfs and a real PostgreSQL, on a Linux host, as
# root, with no second host and no production data. Everything it makes is in
# one scratch directory you give it:
#
#   sudo scripts/test-state-ship-real.sh /var/tmp/ssreal.XXXXXX      (a new or empty directory)
#
# What it creates, all under that directory: three sparse image files (source and replica 1 GiB, a small replica 256 MiB for the case that fills it), each loop
# mounted as its own btrfs (the "source" and the "replica") with
# noatime,compress=zstd,space_cache=v2; a network namespace named
# stateship-real-<pid>; PostgreSQL clusters inside the source image, on unix
# sockets inside the scratch directory (no TCP, never port 5432; the rehearsed
# server listens only on the loopback of its own namespace). It touches no path
# outside the scratch directory (the Go build cache aside, when it builds: pass
# STATESHIP_BIN and STATESHIP_REALTEST_BIN to avoid the build on a host without
# Go; `scripts/test-state-ship-real.sh --build <outdir>` makes both elsewhere).
# On any exit it kills the processes whose pid files or namespace are its own,
# unmounts, detaches its loop devices and deletes the directory (only if it
# carries this script's marker file).
#
# Without root, btrfs, or Linux it prints "SKIPPED: needs root and btrfs" and
# exits 0, so scripts/gates can list it. `--if-configured` also skips (exit 0)
# when STATESHIP_REAL_SCRATCH is not set; with a runnable host and no scratch
# directory given it refuses (exit 2).
#
# Cases: see the header of internal/stateship/real_tier_test.go; the ssh cases
# (real_ssh_test.go) run the production ssh transport against a throwaway sshd of
# its own on a high loopback port of the scratch directory (it needs sshd, ssh and
# ssh-keygen on PATH: `nix-shell -p openssh`).
set -u

here="$(cd "$(dirname "$0")/.." && pwd)"

if [ "${1:-}" = "--build" ]; then
  out="${2:-}"
  [ -n "$out" ] || { echo "usage: $0 --build <outdir>" >&2; exit 2; }
  mkdir -p "$out" || exit 1
  ( cd "$here" && CGO_ENABLED=0 GOFLAGS="${STATESHIP_GOFLAGS:--mod=mod}" go build -o "$out/stateship" ./cmd/stateship \
    && CGO_ENABLED=0 GOFLAGS="${STATESHIP_GOFLAGS:--mod=mod}" go test -c -tags realtest -o "$out/realtest.bin" ./internal/stateship ) || exit 1
  echo "built $out/stateship and $out/realtest.bin (for a Linux host: set GOOS=linux GOARCH=amd64 when cross-building)"
  exit 0
fi

if [ "${1:-}" = "--if-configured" ]; then
  shift
  if [ -z "${STATESHIP_REAL_SCRATCH:-}" ] && [ -z "${1:-}" ]; then
    echo "SKIPPED: STATESHIP_REAL_SCRATCH is not set (the real tier runs only when asked)"
    exit 0
  fi
fi

# ---- can this host run it at all
skip() { echo "SKIPPED: needs root and btrfs ($1)"; exit 0; }
[ "$(uname -s)" = "Linux" ] || skip "not Linux"
[ "$(id -u)" = "0" ] || skip "not root"
for c in btrfs mkfs.btrfs losetup mount umount ip setpriv truncate; do
  command -v "$c" >/dev/null 2>&1 || skip "no $c"
done
grep -qw btrfs /proc/filesystems 2>/dev/null || skip "the kernel has no btrfs"

# ---- the scratch directory: explicit, new or empty, nothing else
S="${1:-${STATESHIP_REAL_SCRATCH:-}}"
if [ -z "$S" ]; then
  echo "refused: give an explicit scratch directory: $0 /var/tmp/ssreal.XXXXXX" >&2
  exit 2
fi
case "$S" in
  /*) ;;
  *) echo "refused: the scratch directory must be an absolute path" >&2; exit 2 ;;
esac
if printf '%s' "$S" | LC_ALL=C grep -q '[^A-Za-z0-9._/-]'; then
  echo "refused: the scratch path may contain only letters, digits, . _ - and /" >&2; exit 2
fi
depth="$(printf '%s' "$S" | tr -cd '/' | wc -c)"
if [ "$depth" -lt 2 ] || [ "${#S}" -gt 56 ]; then
  echo "refused: the scratch path must be at least two levels deep and at most 56 characters (unix socket paths are short)" >&2; exit 2
fi
if [ -L "$S" ]; then echo "refused: the scratch directory is a symlink" >&2; exit 2; fi
if [ -e "$S" ]; then
  [ -d "$S" ] || { echo "refused: $S exists and is not a directory" >&2; exit 2; }
  if [ -n "$(ls -A "$S" 2>/dev/null)" ]; then echo "refused: $S is not empty" >&2; exit 2; fi
fi
mkdir -p -m 755 "$S" || exit 1
S="$(cd "$S" && pwd -P)"
: > "$S/.stateship-real-scratch"
mkdir -p -m 755 "$S/mnt-src" "$S/mnt-rep" "$S/mnt-full" "$S/tmp" "$S/bin"

NETNS="stateship-real-$$"
LOOPS=""
TEST_PID=""
cleaned=0
cleanup() {
  [ "$cleaned" = 1 ] && return
  cleaned=1
  set +e
  trap - EXIT INT TERM
  echo "cleanup: $S"
  if [ -n "$TEST_PID" ]; then kill "$TEST_PID" 2>/dev/null; wait "$TEST_PID" 2>/dev/null; fi
  # the rehearsal's namespace and what runs in it: only this run's own name
  if ip netns list 2>/dev/null | awk '{print $1}' | grep -qx "$NETNS"; then
    for p in $(ip netns pids "$NETNS" 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
    sleep 1
    ip netns del "$NETNS" 2>/dev/null
  fi
  # PostgreSQL servers of this run: only those whose pid file is inside the scratch directory
  # (found through the mounts while they are still mounted)
  for pf in $(find "$S/mnt-src" "$S/mnt-rep" "$S/mnt-full" -maxdepth 9 -name postmaster.pid 2>/dev/null); do
    pid="$(head -n1 "$pf" 2>/dev/null)"
    case "$pid" in ''|*[!0-9]*) continue ;; esac
    [ -r "/proc/$pid/cmdline" ] || continue
    if { tr '\0' ' ' < "/proc/$pid/cmdline"; } 2>/dev/null | grep -qF -- "$S"; then kill -9 "$pid" 2>/dev/null; fi
  done
  # the throwaway sshd of this run: only a pid file inside the scratch directory, and only
  # when that process's command line names the scratch directory's own config
  for pf in "$S"/sshd/*/sshd.pid; do
    [ -f "$pf" ] || continue
    pid="$(head -n1 "$pf" 2>/dev/null)"
    case "$pid" in ''|*[!0-9]*) continue ;; esac
    [ -r "/proc/$pid/cmdline" ] || continue
    if { tr '\0' ' ' < "/proc/$pid/cmdline"; } 2>/dev/null | grep -qF -- "$S/sshd/"; then kill -9 "$pid" 2>/dev/null; fi
  done
  sleep 1
  sync
  for m in "$S/mnt-full" "$S/mnt-rep" "$S/mnt-src"; do
    if mountpoint -q "$m" 2>/dev/null; then
      umount "$m" 2>/dev/null || { sleep 2; umount "$m" 2>/dev/null; } || umount -l "$m" 2>/dev/null
    fi
  done
  for l in $LOOPS; do losetup -d "$l" 2>/dev/null; done
  # delete only what is ours and only when nothing under it is still mounted
  if [ -f "$S/.stateship-real-scratch" ] && ! grep -qF " $S/" /proc/self/mountinfo 2>/dev/null; then
    rm -rf --one-file-system "$S"
  else
    echo "cleanup: left $S in place (something under it is still mounted)" >&2
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# ---- the two filesystems
mk() { # image mountpoint size
  local img="$1" mnt="$2" size="$3" loop
  truncate -s "$size" "$img" || return 1
  mkfs.btrfs -q -f "$img" >/dev/null || return 1
  loop="$(losetup --find --show "$img")" || return 1
  LOOPS="$LOOPS $loop"
  # the options class of the real one (noatime, zstd, free space tree)
  mount -o noatime,compress=zstd,space_cache=v2 "$loop" "$mnt" || return 1
}
# the source and the replica: 1 GiB each (a scenario needs 200 MiB free and deletes what it made);
# the third is deliberately small, for the case that fills the replica
mk "$S/src.img" "$S/mnt-src" 1G || { echo "could not make the source filesystem" >&2; exit 1; }
mk "$S/rep.img" "$S/mnt-rep" 1G || { echo "could not make the replica filesystem" >&2; exit 1; }
mk "$S/full.img" "$S/mnt-full" 256M || { echo "could not make the small replica filesystem" >&2; exit 1; }

# ---- the programs
BIN="${STATESHIP_BIN:-}"
TESTBIN="${STATESHIP_REALTEST_BIN:-}"
if [ -z "$BIN" ] || [ -z "$TESTBIN" ]; then
  command -v go >/dev/null 2>&1 || { echo "no go toolchain here: build elsewhere with '$0 --build <dir>' and set STATESHIP_BIN and STATESHIP_REALTEST_BIN" >&2; exit 1; }
  ( cd "$here" && GOCACHE="$S/gocache" CGO_ENABLED=0 GOFLAGS="${STATESHIP_GOFLAGS:--mod=mod}" go build -o "$S/bin/stateship" ./cmd/stateship \
    && GOCACHE="$S/gocache" CGO_ENABLED=0 GOFLAGS="${STATESHIP_GOFLAGS:--mod=mod}" go test -c -tags realtest -o "$S/bin/realtest.bin" ./internal/stateship ) \
    || { echo "build failed" >&2; exit 1; }
  BIN="$S/bin/stateship"; TESTBIN="$S/bin/realtest.bin"
fi
[ -x "$BIN" ] && [ -x "$TESTBIN" ] || { echo "STATESHIP_BIN / STATESHIP_REALTEST_BIN are not executable files" >&2; exit 1; }

# ---- PostgreSQL, if there is one
PGBIN="${STATESHIP_PG_BIN:-}"
if [ -z "$PGBIN" ] && command -v initdb >/dev/null 2>&1; then PGBIN="$(dirname "$(command -v initdb)")"; fi
PGUID=""; PGGID=""
if [ -n "$PGBIN" ] && [ -x "$PGBIN/initdb" ]; then
  for u in "${STATESHIP_PG_USER:-}" postgres nobody; do
    [ -n "$u" ] || continue
    if id -u "$u" >/dev/null 2>&1; then PGUID="$(id -u "$u")"; PGGID="$(id -g "$u")"; break; fi
  done
fi
[ -n "$PGUID" ] || { PGBIN=""; echo "note: no PostgreSQL binaries or no unprivileged user: the rehearsal cases will be skipped"; }

for c in sshd ssh ssh-keygen; do
  command -v "$c" >/dev/null 2>&1 || { echo "note: no $c on PATH (nix-shell -p openssh): the ssh cases will be skipped"; break; }
done
export STATESHIP_REAL_SCRATCH="$S" STATESHIP_REAL_SRC="$S/mnt-src" STATESHIP_REAL_REP="$S/mnt-rep" STATESHIP_REAL_FULL="$S/mnt-full"
export STATESHIP_BIN="$BIN" STATESHIP_REAL_NETNS="$NETNS" TMPDIR="$S/tmp"
export STATESHIP_PG_BIN="$PGBIN" STATESHIP_PG_UID="$PGUID" STATESHIP_PG_GID="$PGGID"

echo "== versions: $(uname -sr); $(btrfs --version 2>&1 | head -n1); ${PGBIN:+$("$PGBIN/postgres" --version 2>&1 | head -n1)}; $(ip -V 2>&1 | head -n1)"
echo "== state shipping, real tier: scratch $S, namespace $NETNS, binaries $BIN $TESTBIN"
"$TESTBIN" -test.v -test.timeout 40m -test.run '^TestReal' &
TEST_PID=$!
wait "$TEST_PID"
rc=$?
TEST_PID=""
if [ "$rc" = 0 ]; then echo "real tier: PASS"; else echo "real tier: FAIL (exit $rc)"; fi
exit "$rc"
