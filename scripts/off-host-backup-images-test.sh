#!/usr/bin/env bash
# Which guest images the off-host backup clones. No network, no secrets:
# a fixture vm-state directory and `off-host-backup.sh plan`.
#
# Failure modes (written before the selection; problem record
# docs/problems/no-off-host-backup-2026-10-20.md section 13 item 10):
#
#  1. With OFFHOST_IMAGE_COMPUTERS set, an image of a computer not named
#     is cloned (a test computer's disk in the nightly run): never.
#  2. A named computer's image is silently missing (no ownership, no
#     data.img): never; plan and backup name it, and backup ends partial.
#  3. A named computer with several VM directories (a fleet candidate and
#     a vm) loses one: never; every image of that computer is selected.
#  4. Unset, the selection changes: never; every image, as before.
#  5. ownerships.json is unreadable while the list is set: never silent;
#     no image is selected and the run names the cause.
#  7. A service VM's disk (a service-* directory, or a record whose kind is
#     service) is selected, named or not (a cache is never backed up): never;
#     the same computers as before. A state file that cannot be read selects
#     nothing and says so.
#  6. A computer's snapshot chunks leave the run while its image is not in
#     it (its snapshots were the only copy off host): never; only a
#     computer whose image was selected has file-cas-chunks/<c> excluded.
#
# Run: bash scripts/off-host-backup-images-test.sh
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/off-host-backup.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
fails=0

fixture() { # root
  local r="$1" v
  for v in vm-paper candidate-owner vm-owner vm-test1 vm-test2 service-probe; do
    mkdir -p "$r/vm-state/$v"; : > "$r/vm-state/$v/data.img"
  done
  mkdir -p "$r/platform-artifacts" "$r/platform-dolt/.choir-backup/platform" "$r/secrets"
  cat > "$r/vm-state/ownerships.json" <<'EOF'
{"ownerships":[
 {"vm_id":"vm-paper","computer_id":"computer-paper"},
 {"vm_id":"candidate-owner","computer_id":"computer-owner"},
 {"vm_id":"vm-owner","computer_id":"computer-owner"},
 {"vm_id":"vm-test1","computer_id":"computer-test1"},
 {"vm_id":"vm-test2","computer_id":"computer-test2"}
]}
EOF
  # a site's state: a coherent service record for the service's disk
  cat > "$r/vm-state/.site-instructions.json" <<'EOF'
{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service","phase":"stopped"}}}
EOF
}
plan() { # name, computers ("-" = unset); sets OUT RC
  local root="$WORK/$1"; fixture "$root"
  if [ "$2" = - ]; then
    OUT="$(OFFHOST_DATA_ROOT="$root" bash "$SCRIPT" plan 2>&1)"; RC=$?
  else
    OUT="$(OFFHOST_DATA_ROOT="$root" OFFHOST_IMAGE_COMPUTERS="$2" bash "$SCRIPT" plan 2>&1)"; RC=$?
  fi
  ROOT="$root"
}
images() { printf '%s\n' "$OUT" | sed -n '/^guest images:/,/^[a-z]/p' | grep -o 'vm-state/[^/]*' | sort | tr '\n' ' '; }
check() { if [ "$2" = 0 ]; then echo "ok   $1"; else echo "FAIL $1"; echo "     rc=$RC images=$(images) out=$OUT"; fails=$((fails + 1)); fi; }

# 1, 3
plan named "computer-paper,computer-owner"
check "only the named computers' images" "$([ "$(images)" = "vm-state/candidate-owner vm-state/vm-owner vm-state/vm-paper " ]; echo $?)"

# 6
excl() { printf '%s\n' "$OUT" | sed -n '/^excluded:/,/^absent:/p' | grep -o 'file-cas-chunks/[^ ]*' | sort | tr '\n' ' '; }
check "imaged computers' snapshot chunks are excluded" "$([ "$(excl)" = "file-cas-chunks/computer-owner file-cas-chunks/computer-paper " ]; echo $?)"

# 4
plan unset -
check "unset excludes no snapshot chunks" "$([ -z "$(excl)" ]; echo $?)"
check "unset selects every computer image and no service image (S5b1)" "$([ "$(images)" = "vm-state/candidate-owner vm-state/vm-owner vm-state/vm-paper vm-state/vm-test1 vm-state/vm-test2 " ]; echo $?)"

# 2: a named computer with no ownership
plan missing "computer-paper computer-gone"
check "a named computer with no image is reported" "$(printf '%s' "$OUT" | grep -q 'computer-gone'; echo $?)"
check "a named computer with no image fails the plan" "$([ "$RC" = 3 ]; echo $?)"
check "a named computer with no image keeps its snapshot chunks" "$([ "$(excl)" = "file-cas-chunks/computer-paper " ]; echo $?)"

# 2: an ownership whose image file is absent
plan noimg "computer-paper"
rm -f "$ROOT/vm-state/vm-paper/data.img"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="computer-paper" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "a named computer whose data.img is absent is reported" "$(printf '%s' "$OUT" | grep -q 'computer-paper' && [ "$RC" = 3 ]; echo $?)"

# 7: a service's disk is never selected, and a computer's never is. The rule is
# asymmetric (a cache wasted is space, a computer skipped is data lost), and
# EVERY check asserts the exit status.
run() { # name, computers ("-" = unset); sets OUT RC (the fixture's state files as they are now)
  if [ "$2" = - ]; then
    OUT="$(OFFHOST_DATA_ROOT="$ROOT" bash "$SCRIPT" plan 2>&1)"; RC=$?
  else
    OUT="$(OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="$2" bash "$SCRIPT" plan 2>&1)"; RC=$?
  fi
}
has() { printf '%s' "$(images)" | grep -q "vm-state/$1 "; }
failed_run() { # sets nothing: the run failed loudly, selected nothing, and named $1
  [ "$RC" = 3 ] && [ -z "$(images)" ] && printf '%s' "$OUT" | grep -q -- "$1"
}
plan coherent -
check "unset: a coherent service record skips its disk and the run succeeds" "$(! has service-probe && has vm-paper && has vm-test2 && [ "$RC" = 0 ]; echo $?)"
run coherent "computer-paper,computer-owner"
check "named: the run succeeds with the named computers only" "$([ "$(images)" = "vm-state/candidate-owner vm-state/vm-owner vm-state/vm-paper " ] && [ "$RC" = 0 ]; echo $?)"

# a null record under a computer's id is NOT a service: its image stays
printf '{"vms":{"vm-paper":null,"vm-test2":null,"service-gone":null}}' > "$ROOT/vm-state/host-ops-state.json"
run nullrec -
check "unset: a null record under a computer's id does not drop its image" "$(has vm-paper && has vm-test2 && ! has service-probe && [ "$RC" = 0 ]; echo $?)"
run nullrec "computer-paper"
check "named: a null record under a computer's id does not drop its image" "$([ "$(images)" = "vm-state/vm-paper " ] && [ "$RC" = 0 ]; echo $?)"

# every incoherent service-looking record is an error in BOTH branches, naming it
for body in \
  '{"vms":{"alias":{"kind":"service","vm_id":"vm-test1","computer_id":"service:x"}}}' \
  '{"vms":{"vm-test1":{"kind":"service","vm_id":"vm-test1","computer_id":"service:test1"}}}' \
  '{"vms":{"service-probe":{"kind":"service","vm_id":"service-other","computer_id":"service:probe"}}}' \
  '{"vms":{"service-probe":{"kind":"service","vm_id":"service-probe","computer_id":"service:other"}}}' \
  '{"vms":{"service-probe":{"kind":"computer","vm_id":"service-probe","computer_id":"c1"}}}' \
  '{"vms":{"vm-test2":{"kind":"computer","vm_id":"service-x","computer_id":"c1"}}}' \
  '{"vms":{"vm-test2":{"kind":"computer","vm_id":"vm-test2","computer_id":"service:y"}}}' \
  '{"vms":{"vm-test2":{"kind":"Service","vm_id":"vm-test2"}}}' ; do
  for who in - "computer-paper"; do
    plan incoherent "$who"; printf '%s' "$body" > "$ROOT/vm-state/host-ops-state.json"; run incoherent "$who"
    check "[$who] an incoherent service record fails the run, selects nothing and names its key: $(printf '%s' "$body" | cut -c1-70)" "$(failed_run 'not coherent'; echo $?)"
  done
done

# a vm id that ownerships names as a computer is never skipped: a collision is an error, both branches
for who in - "computer-paper,computer-svc"; do
  plan collide "$who"
  cat > "$ROOT/vm-state/ownerships.json" <<'EOF'
{"ownerships":[{"vm_id":"vm-paper","computer_id":"computer-paper"},{"vm_id":"service-probe","computer_id":"computer-svc"}]}
EOF
  run collide "$who"
  check "[$who] a service disk that ownerships names as a computer fails the run and says so" "$(failed_run 'both a service'; echo $?)"
done

# every unreadable state shape fails the run, in both branches
for body in 'null' '' '[]' '"x"' '{"vms":[]}' '{"vms":{"vm-paper":"x"}}' '{"vms":{"vm-paper":' '{} {}'; do
  for who in - "computer-paper"; do
    plan badstate "$who"; printf '%s' "$body" > "$ROOT/vm-state/host-ops-state.json"; run badstate "$who"
    check "[$who] a state file of '$(printf '%s' "$body" | head -c 20)' fails the run (status 3, nothing selected)" "$(failed_run 'host-ops-state.json'; echo $?)"
  done
done
plan badown -
printf 'not json' > "$ROOT/vm-state/ownerships.json"; run badown -
check "unset: an unreadable ownerships.json fails the run" "$(failed_run 'ownerships.json'; echo $?)"

# no jq: said as such, status 3, nothing selected (both branches)
NOJQ="$WORK/nojq-bin"; rm -rf "$NOJQ"; mkdir -p "$NOJQ"
IFS=: read -r -a pdirs <<<"$PATH"
for d in "${pdirs[@]}"; do for f in "$d"/*; do b="$(basename "$f")"; [ "$b" = jq ] || [ -e "$NOJQ/$b" ] || ln -s "$f" "$NOJQ/$b" 2>/dev/null; done; done
for who in - "computer-paper"; do
  plan nojq "$who"; printf '{}' > "$ROOT/vm-state/host-ops-state.json"
  if [ "$who" = - ]; then OUT="$(PATH="$NOJQ" OFFHOST_DATA_ROOT="$ROOT" bash "$SCRIPT" plan 2>&1)"; RC=$?
  else OUT="$(PATH="$NOJQ" OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="$who" bash "$SCRIPT" plan 2>&1)"; RC=$?; fi
  check "[$who] no jq: reported as missing jq (the named run refuses at once with status 5), nothing selected" "$({ [ "$RC" = 3 ] || [ "$RC" = 5 ]; } && [ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'jq'; echo $?)"
done

# 5
plan unreadable "computer-paper"
printf 'not json' > "$ROOT/vm-state/ownerships.json"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="computer-paper" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "unreadable ownerships selects nothing and says why" "$([ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'ownerships.json' && [ "$RC" = 3 ]; echo $?)"

[ "$fails" = 0 ] && echo "all image selection checks passed" || { echo "$fails failed"; exit 1; }
