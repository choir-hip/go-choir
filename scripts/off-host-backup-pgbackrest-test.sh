#!/usr/bin/env bash
# Skipping redundant nightly pg_dump when pgBackRest S3 continuous archiving
# is active and fresh (Mission K11 Station D2a).
# No network, no secrets, no real PostgreSQL or S3: fake pgbackrest, pg_dump,
# pg_restore, restic, ssh, sqlite3, curl, systemctl.
#
# Failure modes (written before the change; fail-closed rule):
#
#  1. pgBackRest S3 is active (stanza status.code == 0) and has a completed
#     backup within OFFHOST_PGBACKREST_MAX_AGE_HOURS (default 36h), yet
#     pg_dump still runs wastefully: never; pg_dump is skipped, manifest.json
#     records pg_mode="pgbackrest-s3" and pgbackrest_latest_stop, and status.json
#     records ok and last_pg_mode="pgbackrest-s3".
#  2. pgBackRest stanza status.code != 0 (or missing/null), yet pg_dump is
#     skipped: never (fail-closed); pg_dump runs and manifest records pg_dump.
#  3. pgBackRest latest completed backup is stale (>= max age hours), yet
#     pg_dump is skipped: never (fail-closed); pg_dump runs.
#  4. pgBackRest backup list is empty, timestamp.stop is missing/invalid,
#     stanza is missing, output is invalid JSON, or command exits non-zero, yet
#     pg_dump is skipped: never (fail-closed); pg_dump runs.
#  5. Fallback pg_dump fails when pgBackRest is unavailable/stale, and the run
#     still reads as ok: never; run exits 3 (partial) naming the failed DB.
#  6. CHOIR_PGBACKREST_BIN unset: choir-pgbackrest or pgbackrest with readable
#     OFFHOST_PGBACKREST_CONF works when healthy/fresh, and falls back cleanly
#     when the config is missing/unreadable.
#  7. `plan` does not reflect whether pgBackRest S3 is active/fresh or falling
#     back to pg_dump: never.
#  8. `off-host-restore-drill.sh` pg / pgload on a pgbackrest-s3 snapshot
#     emits the misleading "the manifest records no PostgreSQL dump" error or
#     starts initdb: never; it explains pgbackrest-s3 and names
#     choir-pg-restore-drill.
#
# Run: bash scripts/off-host-backup-pgbackrest-test.sh
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/off-host-backup.sh"
DRILL="$HERE/off-host-restore-drill.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
fails=0

setup() { # name
  R="$WORK/$1"; local root="$R/root"
  mkdir -p "$R/bin" "$R/log" "$R/sec" "$root/platform-artifacts" "$root/secrets" "$root/vm-state"
  for t in ssh sqlite3 systemctl; do printf '#!/bin/sh\nexit 0\n' > "$R/bin/$t"; done
  printf '#!/bin/sh\ncat >/dev/null\necho "[]"\n' > "$R/bin/curl"
  cat > "$R/bin/pg_dump" <<EOF
#!/usr/bin/env bash
printf 'pg_dump %s\n' "\$*" >> "$R/log/argv"
db=""; out=""
while [ "\$#" -gt 0 ]; do
  case "\$1" in -d) db="\$2"; shift ;; -f) out="\$2"; shift ;; esac
  shift
done
case " \${FAKE_PG_FAIL:-} " in *" \$db "*) echo "pg_dump: error: failed" >&2; exit 1 ;; esac
printf 'PGDMP-%s\n' "\$db" > "\$out"
EOF
  cat > "$R/bin/pg_restore" <<EOF
#!/usr/bin/env bash
printf 'pg_restore %s\n' "\$*" >> "$R/log/argv"
echo "; Archive created"
echo "1; 0 0 SCHEMA - public choir"
echo "2; 0 0 TABLE public events choir"
EOF
  cat > "$R/bin/restic" <<EOF
#!/usr/bin/env bash
printf 'restic %s\n' "\$*" >> "$R/log/argv"
case " \$* " in *" backup "*) ;; *) exit 0 ;; esac
[ -d "$root/offhost-backup/staging/pg" ] && ls "$root/offhost-backup/staging/pg" > "$R/log/staged-pg" 2>&1 || true
cat "$root/offhost-backup/staging/manifest.json" > "$R/log/manifest-at-backup" 2>&1
echo '{"message_type":"summary","snapshot_id":"s1","data_added":5}'
EOF
  cat > "$R/bin/fake-pgbackrest" <<EOF
#!/usr/bin/env bash
printf 'pgbackrest %s\n' "\$*" >> "$R/log/pgb-argv"
[ -n "\${FAKE_PGB_FAIL:-}" ] && { echo "pgbackrest: s3 error" >&2; exit 1; }
printf '%s\n' "\${FAKE_PGB_JSON:-}"
EOF
  chmod +x "$R/bin/"*
  printf x > "$R/sec/restic-password"; printf x > "$R/sec/rest-password"; printf pw > "$R/sec/pg-app-password"
  ST="$root/offhost-backup/status.json"
  STAGE="$root/offhost-backup/staging"
}
run() { # subcommand; extra env...
  local sub="$1"; shift
  OUT="$(env PATH="$R/bin:$PATH" OFFHOST_DATA_ROOT="$R/root" OFFHOST_SECRETS_DIR="$R/sec" \
    OFFHOST_PG_PASSWORD_FILE="$R/sec/pg-app-password" OFFHOST_NO_TUNNEL=1 OFFHOST_MIN_FREE_GIB=0 \
    "$@" bash "$SCRIPT" "$sub" 2>&1)"; RC=$?
}
check() { if [ "$2" = 0 ]; then echo "ok   $1"; else echo "FAIL $1"; echo "     rc=$RC status=$(cat "$ST" 2>/dev/null) manifest=$(cat "$R/log/manifest-at-backup" 2>/dev/null) out=$(printf '%s' "$OUT" | tail -4)"; fails=$((fails + 1)); fi; }

NOW="$(date -u +%s)"
STOP_FRESH=$((NOW - 3600))
STOP_STALE=$((NOW - 37 * 3600))
STOP_13H=$((NOW - 13 * 3600))

# 1: Active & fresh pgBackRest S3 skips pg_dump
setup fresh
J_FRESH="[{\"name\":\"choir\",\"status\":{\"code\":0,\"message\":\"ok\"},\"backup\":[{\"type\":\"full\",\"timestamp\":{\"stop\":$((STOP_FRESH - 86400))}},{\"type\":\"incr\",\"timestamp\":{\"stop\":$STOP_FRESH}}]}]"
run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="$J_FRESH"
check "fresh pgBackRest S3 backup exits 0" "$([ "$RC" = 0 ]; echo $?)"
check "pg_dump did not run when pgBackRest S3 is fresh" "$([ ! -e "$R/log/argv" ] || ! grep -q '^pg_dump -w ' "$R/log/argv"; echo $?)"
check "staging/pg was not present when restic ran" "$([ ! -e "$R/log/staged-pg" ]; echo $?)"
check "manifest records pg_mode=pgbackrest-s3 and latest stop timestamp" \
  "$([ "$(jq -r .pg_mode "$R/log/manifest-at-backup")" = "pgbackrest-s3" ] && [ "$(jq -r .pgbackrest_latest_stop "$R/log/manifest-at-backup")" = "$STOP_FRESH" ] && [ -z "$(jq -r .pg_entries "$R/log/manifest-at-backup")" ]; echo $?)"
check "status records ok and last_pg_mode=pgbackrest-s3" \
  "$([ "$(jq -r .last_attempt_result "$ST")" = ok ] && [ "$(jq -r .last_pg_mode "$ST")" = "pgbackrest-s3" ]; echo $?)"
check "backup logs clear one-line pgbackrest skip message" \
  "$(printf '%s' "$OUT" | grep -qi 'pgbackrest' && printf '%s' "$OUT" | grep -qi 'skip'; echo $?)"
run freshness
check "freshness exits 0 after pgbackrest-s3 run" "$([ "$RC" = 0 ]; echo $?)"

# 7: plan reflects pgbackrest-s3 when active & fresh
run plan CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="$J_FRESH"
check "plan exits 0 and says pg_dump is skipped for pgbackrest-s3" \
  "$([ "$RC" = 0 ] && printf '%s' "$OUT" | grep -q 'pgbackrest-s3' && ! printf '%s' "$OUT" | grep -q 'staging/pg/control.dump'; echo $?)"

# 2: Unhealthy stanza (status.code != 0 or missing status.code) falls back to pg_dump
for bad_code in '1' '2' 'null'; do
  setup "badcode_$bad_code"
  J_BAD="[{\"name\":\"choir\",\"status\":{\"code\":$bad_code},\"backup\":[{\"type\":\"full\",\"timestamp\":{\"stop\":$STOP_FRESH}}]}]"
  run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="$J_BAD"
  check "status.code=$bad_code falls back to pg_dump and exits 0" \
    "$([ "$RC" = 0 ] && [ "$(grep -c '^pg_dump -w ' "$R/log/argv")" = 2 ] && [ "$(jq -r .pg_mode "$R/log/manifest-at-backup")" = "pg_dump" ] && [ "$(jq -r .last_pg_mode "$ST")" = "pg_dump" ]; echo $?)"
done

# 3: Stale pgBackRest backup (>= 36h default, or custom threshold) falls back to pg_dump
setup stale37
J_STALE="[{\"name\":\"choir\",\"status\":{\"code\":0,\"message\":\"ok\"},\"backup\":[{\"type\":\"full\",\"timestamp\":{\"stop\":$STOP_STALE}}]}]"
run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="$J_STALE"
check "37h old backup falls back to pg_dump" \
  "$([ "$RC" = 0 ] && [ "$(grep -c '^pg_dump -w ' "$R/log/argv")" = 2 ] && [ "$(jq -r .pg_mode "$R/log/manifest-at-backup")" = "pg_dump" ]; echo $?)"
run plan CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="$J_STALE"
check "plan shows pg_dump fallback when pgBackRest is stale" \
  "$([ "$RC" = 0 ] && printf '%s' "$OUT" | grep -q 'control -> .*/staging/pg/control.dump'; echo $?)"

setup stale_custom
J_13H="[{\"name\":\"choir\",\"status\":{\"code\":0,\"message\":\"ok\"},\"backup\":[{\"type\":\"full\",\"timestamp\":{\"stop\":$STOP_13H}}]}]"
run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="$J_13H" OFFHOST_PGBACKREST_MAX_AGE_HOURS=12
check "custom OFFHOST_PGBACKREST_MAX_AGE_HOURS=12 treats 13h old backup as stale and runs pg_dump" \
  "$([ "$RC" = 0 ] && [ "$(grep -c '^pg_dump -w ' "$R/log/argv")" = 2 ] && [ "$(jq -r .pg_mode "$R/log/manifest-at-backup")" = "pg_dump" ]; echo $?)"

# 4: Empty backup list, missing timestamp, wrong stanza, invalid JSON, command error -> fail closed to pg_dump
for case_name in empty_backups bad_stop wrong_stanza bad_json cmd_fail; do
  setup "fc_$case_name"
  case "$case_name" in
    empty_backups) run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON='[{"name":"choir","status":{"code":0},"backup":[]}]' ;;
    bad_stop)      run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON='[{"name":"choir","status":{"code":0},"backup":[{"type":"full","timestamp":{"stop":"nope"}}]}]' ;;
    wrong_stanza)  run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON="[{\"name\":\"other\",\"status\":{\"code\":0},\"backup\":[{\"timestamp\":{\"stop\":$STOP_FRESH}}]}]" ;;
    bad_json)      run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_JSON='not-json{' ;;
    cmd_fail)      run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_FAIL=1 ;;
  esac
  check "fail-closed ($case_name): falls back to pg_dump" \
    "$([ "$RC" = 0 ] && [ "$(grep -c '^pg_dump -w ' "$R/log/argv")" = 2 ] && [ "$(jq -r .pg_mode "$R/log/manifest-at-backup")" = "pg_dump" ]; echo $?)"
  if [ "$case_name" = empty_backups ]; then
    check "fail-closed (empty_backups): logs intended 'has no completed backup' diagnostic" \
      "$(printf '%s' "$OUT" | grep -q 'has no completed backup'; echo $?)"
  fi
done

# 5: Fallback pg_dump failure still exits 3 (partial)
setup fallback_pgfail
run backup CHOIR_PGBACKREST_BIN="$R/bin/fake-pgbackrest" FAKE_PGB_FAIL=1 FAKE_PG_FAIL=graph
check "fallback pg_dump failure exits 3 (partial) and names graph" \
  "$([ "$RC" = 3 ] && [ "$(jq -r .last_attempt_result "$ST")" = partial ] && jq -r .last_attempt_cause "$ST" | grep -q graph; echo $?)"

# 6: Unset CHOIR_PGBACKREST_BIN discovers pgbackrest + readable OFFHOST_PGBACKREST_CONF (and falls back when conf absent)
setup conf_path
cat > "$R/bin/pgbackrest" <<'EOF'
#!/usr/bin/env bash
printf 'pgbackrest %s\n' "$*" >> "$R/log/pgb-argv"
printf '%s\n' "${FAKE_PGB_JSON:-}"
EOF
sed -i.bak "s|\$R/log/pgb-argv|$R/log/pgb-argv|g" "$R/bin/pgbackrest" && rm -f "$R/bin/pgbackrest.bak"
chmod +x "$R/bin/pgbackrest"
printf '[global]\n' > "$R/pgbackrest.conf"
run backup OFFHOST_PGBACKREST_CONF="$R/pgbackrest.conf" FAKE_PGB_JSON="$J_FRESH"
check "pgbackrest with readable OFFHOST_PGBACKREST_CONF passes private --lock-path and skips pg_dump" \
  "$([ "$RC" = 0 ] && grep -q -- "--config=$R/pgbackrest.conf --stanza=choir --lock-path=.* info --output=json" "$R/log/pgb-argv" && { [ ! -e "$R/log/argv" ] || ! grep -q '^pg_dump -w ' "$R/log/argv"; }; echo $?)"

setup conf_missing
cp "$R/bin/fake-pgbackrest" "$R/bin/pgbackrest"
run backup OFFHOST_PGBACKREST_CONF="$R/missing-pgbackrest.conf" FAKE_PGB_JSON="$J_FRESH"
check "missing OFFHOST_PGBACKREST_CONF fails closed to pg_dump" \
  "$([ "$RC" = 0 ] && [ "$(grep -c '^pg_dump -w ' "$R/log/argv")" = 2 ] && [ "$(jq -r .pg_mode "$R/log/manifest-at-backup")" = "pg_dump" ]; echo $?)"

# 8: off-host-restore-drill.sh pg / pgload on a pgbackrest-s3 snapshot
setup drill
cat > "$R/bin/restic" <<'EOF'
#!/usr/bin/env bash
target=""
args=("$@")
for ((i=0;i<${#args[@]};i++)); do
  [ "${args[i]}" = --target ] && target="${args[i+1]}"
done
mkdir -p "$target/var/lib/go-choir/offhost-backup/staging"
cat > "$target/var/lib/go-choir/offhost-backup/staging/manifest.json" <<'JSON'
{"run_id":"20261216T023000Z","pg_mode":"pgbackrest-s3","pgbackrest_latest_stop":1797400000,"pg_entries":""}
JSON
EOF
printf '#!/bin/sh\necho "Filesystem 1K-blocks Used Available Use%% Mounted"\necho "x 1 1 999999999 1%% /var/lib"\n' > "$R/bin/df"
printf '#!/bin/sh\necho "initdb should not run" >&2; exit 99\n' > "$R/bin/initdb"
chmod +x "$R/bin/restic" "$R/bin/df" "$R/bin/initdb"
printf x > "$R/sec/ssh-key"; printf x > "$R/sec/known-hosts"
for piece in pg pgload; do
  OUT="$(env PATH="$R/bin:$PATH" OFFHOST_SECRETS_DIR="$R/sec" OFFHOST_DRILL_DIR="$R/drill" bash "$DRILL" snap1 "$piece" 2>&1)"; RC=$?
  check "restore-drill $piece on pgbackrest-s3 explains pgbackrest-s3 and names choir-pg-restore-drill" \
    "$([ "$RC" != 0 ] && printf '%s' "$OUT" | grep -q 'pgbackrest-s3' && printf '%s' "$OUT" | grep -q 'choir-pg-restore-drill' && ! printf '%s' "$OUT" | grep -q 'initdb should not run'; echo $?)"
done

[ "$fails" = 0 ] && echo "all pgBackRest deduplication checks passed" || { echo "$fails failed"; exit 1; }
