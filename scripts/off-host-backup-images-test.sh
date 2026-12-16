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

# 8: dynamic per-host placement discovery (K11 D2a)
# Failure modes:
#   a. A computer moved to another host (0500 placeholder dir on this host,
#      placements says node-a) causes backup/plan to exit 3: never.
#   b. A computer placed on THIS host whose data.img is missing or a 0500 dir
#      silently succeeds: never; fails loudly (exit 3 / partial).
#   c. Dynamically selected regular data.img does not exclude its
#      file-cas-chunks/<computer_id>, or a missing one drops its chunks: never.
#   d. Service VMs (service-* / service:*) or incoherent service records slip
#      through dynamic discovery: never; all S5b1 asymmetric guards hold.
#   e. Unreachable PostgreSQL crashes instead of falling back to regular
#      local -f data.img files, or an empty placements result wrongly falls back:
#      never.
DYN="$WORK/dyn"
dyn_setup() { # name
  local r="$DYN/$1/root" b="$DYN/$1/bin" s="$DYN/$1/sec" l="$DYN/$1/log"
  rm -rf "$DYN/$1"
  mkdir -p "$b" "$l" "$s" "$r/platform-artifacts" "$r/secrets" "$r/vm-state" "$r/auth" "$r/mail"
  for v in vm-paper vm-test1 service-probe; do
    mkdir -p "$r/vm-state/$v"; printf 'img-%s\n' "$v" > "$r/vm-state/$v/data.img"
  done
  # Moved VM: 0500 placeholder dir named data.img (as cold move leaves on source host)
  mkdir -p "$r/vm-state/vm-owner/data.img"
  chmod 0500 "$r/vm-state/vm-owner/data.img"
  cat > "$r/vm-state/ownerships.json" <<'EOF'
{"ownerships":[
 {"vm_id":"vm-paper","computer_id":"computer-paper"},
 {"vm_id":"vm-owner","computer_id":"computer-owner"},
 {"vm_id":"vm-test1","computer_id":"computer-test1"}
]}
EOF
  cat > "$r/vm-state/.site-instructions.json" <<'EOF'
{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service","phase":"stopped"}}}
EOF
  for t in ssh sqlite3 systemctl; do printf '#!/bin/sh\nexit 0\n' > "$b/$t"; done
  printf '#!/bin/sh\ncat >/dev/null\necho "[]"\n' > "$b/curl"
  cat > "$b/cp" <<'EOF'
#!/usr/bin/env bash
args=()
for a in "$@"; do [ "$a" = "--reflink=always" ] || args+=("$a"); done
exec /bin/cp "${args[@]}"
EOF
  cat > "$b/pg_dump" <<EOF
#!/usr/bin/env bash
out=""; while [ "\$#" -gt 0 ]; do case "\$1" in -f) out="\$2"; shift ;; esac; shift; done
printf 'PGDMP\n' > "\$out"
EOF
  printf '#!/bin/sh\necho "; a"\necho "1; 0 0 SCHEMA - public choir"\n' > "$b/pg_restore"
  cat > "$b/restic" <<EOF
#!/usr/bin/env bash
printf 'restic %s\n' "\$*" >> "$l/restic-argv"
case " \$* " in *" backup "*) ;; *) exit 0 ;; esac
ls "$r/offhost-backup/staging/vm-images" > "$l/staged-images" 2>&1 || true
echo '{"message_type":"summary","snapshot_id":"s1","data_added":5}'
EOF
  cat > "$b/psql" <<EOF
#!/usr/bin/env bash
printf 'psql %s\n' "\$*" >> "$l/psql-argv"
[ -n "\${FAKE_PSQL_WARN:-}" ] && printf '%s\n' "\$FAKE_PSQL_WARN" >&2
if [ -n "\${FAKE_PSQL_FAIL:-}" ]; then
  echo "psql: connection failed" >&2
  exit 2
fi
if [ -r "\${PGPASSFILE:-/nonexistent}" ]; then
  printf '%s\n' "\$PGPASSFILE" > "$l/pgpassfile"
  stat -c %a "\$PGPASSFILE" > "$l/pgpass-mode" 2>/dev/null || stat -f %Lp "\$PGPASSFILE" > "$l/pgpass-mode"
fi
[ -n "\${FAKE_PSQL_ROWS:-}" ] && printf '%s\n' "\$FAKE_PSQL_ROWS"
exit 0
EOF
  chmod +x "$b/"*
  printf x > "$s/restic-password"; printf x > "$s/rest-password"; printf 'dyn-pg-secret' > "$s/pg-app-password"
  DYN_R="$r"; DYN_B="$b"; DYN_S="$s"; DYN_L="$l"
  DYN_ST="$r/offhost-backup/status.json"
}
dyn_run() { # subcommand, extra env...
  local sub="$1"; shift
  OUT="$(env PATH="$DYN_B:$PATH" OFFHOST_DATA_ROOT="$DYN_R" OFFHOST_SECRETS_DIR="$DYN_S" \
    OFFHOST_PG_PASSWORD_FILE="$DYN_S/pg-app-password" OFFHOST_NO_TUNNEL=1 OFFHOST_MIN_FREE_GIB=0 \
    OFFHOST_PGBACKREST_CONF="$DYN_R/no-pgbackrest.conf" \
    "$@" bash "$SCRIPT" "$sub" 2>&1)"; RC=$?
}

# 8a: moved VM (0500 dir + placements says node-a), computer-paper placed on node-b
dyn_setup moved_plan
dyn_run plan OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS="computer-paper"
check "dyn(psql): moved VM (0500 dir) does not fail plan (exit 0)" "$([ "$RC" = 0 ]; echo $?)"
check "dyn(psql): selects only placed computer-paper" "$([ "$(images)" = "vm-state/vm-paper " ]; echo $?)"
check "dyn(psql): excludes file-cas-chunks/computer-paper and keeps moved computer-owner chunks" \
  "$([ "$(excl)" = "file-cas-chunks/computer-paper " ]; echo $?)"
check "dyn(psql): query filters site_id, state IN ('placed', 'moving'), computer-% and uses -w" \
  "$(grep -q -- '-w ' "$DYN_L/psql-argv" && grep -q "site_id = 'node-b'" "$DYN_L/psql-argv" && grep -q "state IN ('placed', 'moving')" "$DYN_L/psql-argv" && grep -q "computer_id LIKE 'computer-%'" "$DYN_L/psql-argv"; echo $?)"
check "dyn(psql): password never in argv and pgpass mode 600 cleaned up" \
  "$(! grep -qF 'dyn-pg-secret' "$DYN_L/psql-argv" && [ "$(cat "$DYN_L/pgpass-mode")" = 600 ] && [ ! -e "$(cat "$DYN_L/pgpassfile")" ]; echo $?)"

# 8a2: full backup run with moved VM (0500 dir) exits 0
dyn_setup moved_backup
dyn_run backup OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS="computer-paper"
check "dyn(backup): moved VM (0500 dir) exits 0 (ok)" "$([ "$RC" = 0 ] && [ "$(jq -r .last_attempt_result "$DYN_ST")" = ok ]; echo $?)"
check "dyn(backup): stages vm-paper only and excludes only its chunks" \
  "$([ "$(tr '\n' ' ' < "$DYN_L/staged-images")" = "vm-paper " ] && grep -q -- "--exclude $DYN_R/platform-artifacts/sha256/file-cas-chunks/computer-paper" "$DYN_L/restic-argv" && ! grep -q "file-cas-chunks/computer-owner" "$DYN_L/restic-argv"; echo $?)"

# 8b: psql unreachable -> local regular -f fallback skips 0500 placeholder dir and service VM
dyn_setup fallback_plan
dyn_run plan OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_FAIL=1
check "dyn(fallback): unreachable psql falls back to local regular data.img and exits 0" "$([ "$RC" = 0 ]; echo $?)"
check "dyn(fallback): selects regular computer images only (skips 0500 dir and service-probe)" \
  "$([ "$(images)" = "vm-state/vm-paper vm-state/vm-test1 " ]; echo $?)"
check "dyn(fallback): excludes file-cas-chunks for locally selected computers only" \
  "$([ "$(excl)" = "file-cas-chunks/computer-paper file-cas-chunks/computer-test1 " ]; echo $?)"

# 8c: computer placed on THIS host whose data.img is a 0500 placeholder dir or missing fails loudly (exit 3)
dyn_setup placed_placeholder
dyn_run plan OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS=$'computer-paper\ncomputer-owner'
check "dyn(missing-placeholder): placed computer with 0500 dir fails plan (exit 3) and names it" \
  "$([ "$RC" = 3 ] && printf '%s' "$OUT" | grep -q 'missing images:' && printf '%s' "$OUT" | grep -q 'computer-owner'; echo $?)"
check "dyn(missing-placeholder): other placed computer is still selected and excluded, missing one keeps chunks" \
  "$([ "$(images)" = "vm-state/vm-paper " ] && [ "$(excl)" = "file-cas-chunks/computer-paper " ]; echo $?)"

dyn_setup placed_missing_backup
rm -rf "$DYN_R/vm-state/vm-owner"
dyn_run backup OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS=$'computer-paper\ncomputer-owner'
check "dyn(missing-backup): placed computer with missing data.img exits 3 (partial) and records cause" \
  "$([ "$RC" = 3 ] && [ "$(jq -r .last_attempt_result "$DYN_ST")" = partial ] && jq -r .last_attempt_cause "$DYN_ST" | grep -q 'computer-owner'; echo $?)"

# 8d: psql succeeds with 0 rows -> fails loudly (exit 3) if local regular data.img files exist; exits 0 only if no local regular data.img exists
dyn_setup empty_psql_with_local
dyn_run plan OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS=""
check "dyn(empty-psql-local): 0 placed rows with local regular data.img fails loudly (exit 3)" \
  "$([ "$RC" = 3 ] && [ -z "$(images)" ] && printf '%s' "$OUT" | grep -q '0 computers for site'; echo $?)"

dyn_setup empty_psql_no_local
rm -f "$DYN_R/vm-state/vm-paper/data.img" "$DYN_R/vm-state/vm-test1/data.img"
dyn_run plan OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS=""
check "dyn(empty-psql-clean): 0 placed rows and 0 local regular data.img exits 0" \
  "$([ "$RC" = 0 ] && [ -z "$(images)" ] && [ -z "$(excl)" ]; echo $?)"

# 8d2: a computer in 'moving' state on this site fails loudly (exit 3) instead of being silently dropped
dyn_setup moving_state
dyn_run plan OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS=$'computer-paper\tplaced\ncomputer-owner\tmoving'
check "dyn(moving): moving computer fails loudly (exit 3) while keeping placed computer selected" \
  "$([ "$RC" = 3 ] && [ "$(images)" = "vm-state/vm-paper " ] && printf '%s' "$OUT" | grep -q 'moving state' && printf '%s' "$OUT" | grep -q 'computer-owner'; echo $?)"

# 8e: non-fatal psql stderr warning does not corrupt discovered IDs
dyn_setup warn_psql
dyn_run plan OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS="computer-paper" FAKE_PSQL_WARN="WARNING: collation version mismatch"
check "dyn(warn-psql): psql stderr warning does not corrupt placed computer list" "$([ "$RC" = 0 ] && [ "$(images)" = "vm-state/vm-paper " ]; echo $?)"

# 8f: unset OFFHOST_IMAGE_COMPUTERS WITH OFFHOST_SITE_ID=node-b also uses dynamic discovery
dyn_setup unset_with_site
dyn_run plan OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS="computer-paper"
check "dyn(unset+site): unset OFFHOST_IMAGE_COMPUTERS with OFFHOST_SITE_ID runs dynamic discovery" \
  "$([ "$RC" = 0 ] && [ "$(images)" = "vm-state/vm-paper " ] && [ "$(excl)" = "file-cas-chunks/computer-paper " ]; echo $?)"

# 8g: S5b1 asymmetric service-VM guards still fail loudly under OFFHOST_IMAGE_COMPUTERS=auto (both psql ok and psql fail)
for psql_mode in "" "FAKE_PSQL_FAIL=1"; do
  dyn_setup s5b1_incoh
  printf '{"vms":{"vm-test1":{"kind":"service","vm_id":"vm-test1","computer_id":"service:test1"}}}' > "$DYN_R/vm-state/host-ops-state.json"
  dyn_run plan OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS="computer-paper" $psql_mode
  check "dyn(s5b1 ${psql_mode:-psql-ok}): incoherent service record fails loudly with nothing selected" \
    "$([ "$RC" = 3 ] && [ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'not coherent'; echo $?)"

  dyn_setup s5b1_collide
  cat > "$DYN_R/vm-state/ownerships.json" <<'EOF'
{"ownerships":[{"vm_id":"vm-paper","computer_id":"computer-paper"},{"vm_id":"service-probe","computer_id":"computer-svc"}]}
EOF
  dyn_run plan OFFHOST_IMAGE_COMPUTERS=auto OFFHOST_SITE_ID=node-b FAKE_PSQL_ROWS="computer-paper" $psql_mode
  check "dyn(s5b1 ${psql_mode:-psql-ok}): service disk named as computer in ownerships fails loudly" \
    "$([ "$RC" = 3 ] && [ -z "$(images)" ] && printf '%s' "$OUT" | grep -q 'both a service'; echo $?)"
done

[ "$fails" = 0 ] && echo "all image selection checks passed" || { echo "$fails failed"; exit 1; }
