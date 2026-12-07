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
  for v in vm-paper candidate-owner vm-owner vm-test1 vm-test2 service-probe vm-cache; do
    mkdir -p "$r/vm-state/$v"; : > "$r/vm-state/$v/data.img"
  done
  mkdir -p "$r/platform-artifacts" "$r/platform-dolt/.choir-backup/platform" "$r/secrets"
  cat > "$r/vm-state/ownerships.json" <<'EOF'
{"ownerships":[
 {"vm_id":"vm-paper","computer_id":"computer-paper"},
 {"vm_id":"candidate-owner","computer_id":"computer-owner"},
 {"vm_id":"vm-owner","computer_id":"computer-owner"},
 {"vm_id":"vm-test1","computer_id":"computer-test1"},
 {"vm_id":"vm-test2","computer_id":"computer-test2"},
 {"vm_id":"service-probe","computer_id":"computer-svc"},
 {"vm_id":"vm-cache","computer_id":"computer-cache"}
]}
EOF
  # a site's state: vm-cache is a service's disk by its record's kind, whatever its name
  cat > "$r/vm-state/.site-instructions.json" <<'EOF'
{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service","phase":"stopped"},"vm-cache":{"computer_id":"service:cache","vm_id":"vm-cache","kind":"service","phase":"stopped"}}}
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

# 7: a service's disk is never selected, in either branch, by name or by the record's kind
plan svcnamed "computer-paper,computer-svc,computer-cache"
check "named: a computer whose VM is a service's is not backed up and is reported" "$(printf '%s' "$OUT" | grep -q 'computer-svc' && printf '%s' "$OUT" | grep -q 'computer-cache' && [ "$RC" = 3 ]; echo $?)"
check "named: only the real computer's image is selected" "$([ "$(images)" = "vm-state/vm-paper " ]; echo $?)"
plan svcunset -
check "unset: the kind-service disk with an ordinary name is not selected either" "$(images | grep -q 'vm-cache'; [ $? = 1 ]; echo $?)"
plan svcbad "computer-paper"
printf 'not json' > "$ROOT/vm-state/.site-instructions.json"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="computer-paper" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "an unreadable state file selects nothing and says why" "$([ -z "$(images)" ] && printf '%s' "$OUT" | grep -q '.site-instructions.json' && [ "$RC" = 3 ]; echo $?)"

# 8: the decision is the guard's (vmctl.ServiceTraces), not the shell's own.
# A null record under a computer's id is NOT a service: its image stays.
plan nullrec "computer-paper"
printf '{"vms":{"vm-paper":null,"vm-test2":null}}' > "$ROOT/vm-state/host-ops-state.json"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="computer-paper" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "named: a null record under a computer's id does not drop its image" "$([ "$(images)" = "vm-state/vm-paper " ] && [ "$RC" = 0 ]; echo $?)"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "unset: a null record under a computer's id does not drop its image" "$(printf '%s' "$(images)" | grep -q 'vm-state/vm-paper ' && printf '%s' "$(images)" | grep -q 'vm-state/vm-test2 ' && [ "$RC" = 0 ]; echo $?)"
# a null record under a service-like key, and a record keyed by an alias whose vm_id is the service's
printf '{"vms":{"service-gone":null,"alias":{"kind":"service","vm_id":"vm-test1","computer_id":"service:x"}}}' > "$ROOT/vm-state/host-ops-state.json"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "the record's vm_id is skipped as well as its key" "$(! printf '%s' "$(images)" | grep -q 'vm-state/vm-test1 ' && printf '%s' "$(images)" | grep -q 'vm-state/vm-test2 '; echo $?)"
# every unreadable shape fails the run, unnamed too: no images, a non-zero status, the file named
for body in 'null' '' '[]' '"x"' '{"vms":[]}' '{"vms":{"vm-paper":"x"}}' '{"vms":{"vm-paper":' '{} {}'; do
  plan badstate -
  printf '%s' "$body" > "$ROOT/vm-state/host-ops-state.json"
  OUT="$(OFFHOST_DATA_ROOT="$ROOT" bash "$SCRIPT" plan 2>&1)"; RC=$?
  check "unset: a state file of $(printf '%s' "$body" | head -c 20 | tr '\n' ' ')|| is an error (status 3, no image selected)" "$([ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'host-ops-state.json' && [ "$RC" = 3 ]; echo $?)"
done
# no jq: said as such, not as an unreadable file, and nothing is selected
plan nojq -
printf '{}' > "$ROOT/vm-state/host-ops-state.json"
NOJQ="$WORK/nojq-bin"; rm -rf "$NOJQ"; mkdir -p "$NOJQ"
IFS=: read -r -a pdirs <<<"$PATH"
for d in "${pdirs[@]}"; do for f in "$d"/*; do b="$(basename "$f")"; [ "$b" = jq ] || [ -e "$NOJQ/$b" ] || ln -s "$f" "$NOJQ/$b" 2>/dev/null; done; done
OUT="$(PATH="$NOJQ" OFFHOST_DATA_ROOT="$ROOT" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "unset, no jq: reported as missing jq, status 3, nothing selected" "$([ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'jq is not on PATH' && [ "$RC" = 3 ]; echo $?)"

# 5
plan unreadable "computer-paper"
printf 'not json' > "$ROOT/vm-state/ownerships.json"
OUT="$(OFFHOST_DATA_ROOT="$ROOT" OFFHOST_IMAGE_COMPUTERS="computer-paper" bash "$SCRIPT" plan 2>&1)"; RC=$?
check "unreadable ownerships selects nothing and says why" "$([ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'ownerships.json' && [ "$RC" = 3 ]; echo $?)"

[ "$fails" = 0 ] && echo "all image selection checks passed" || { echo "$fails failed"; exit 1; }
