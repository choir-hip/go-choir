#!/usr/bin/env bash
# Behavioural tests for station P1 (docs/design/postgres-standby-and-wal-archive-2026-12-08.md): the
# pgBackRest config renderer, the replication/archive lag check, the standby seed script and the
# point-in-time restore drill. Everything runs against fakes on PATH; nothing touches S3 or a database.
#
#   env -u BASH_ENV bash scripts/test-choir-pg-replication.sh
#
# FAILURE LIST (written before the scripts; each fails on a tree without them):
#  C1 the renderer writes the repository (bucket, endpoint, region, path), the keys and the cipher into
#     a file no other user can read, and never prints a value
#  C2 it refuses, naming the file and never a value: a missing or malformed repository, a repository that
#     is not s3, a region it cannot find, a missing or short cipher pass, an unknown credential name; and a
#     refusal leaves no output file behind (a half-written config is a silent archive failure)
#  C3 a bucket with a dot gets path-style URIs; a session token gets key-type=temp
#  L1 a healthy primary passes
#  L2 no streaming standby fails; byte lag or replay lag over the bound fails; a lost or missing slot fails
#  L3 an archiver that is failing, stale or has never archived fails; a backup that is old or absent fails;
#     a pgbackrest or psql that itself fails fails (an error is never read as healthy)
#  L4 a healthy standby passes; a standby whose receiver is not streaming, that is not in recovery, or whose
#     replay backlog is over the bound fails
#  S1 the seed refuses without --confirm, with postgres running, with a non-empty data directory, without
#     the password file, and when free disk is below need plus margin; on success it creates the slot,
#     never writes a password to the command line or -R, writes standby.signal and starts postgres last
#  D1 the drill refuses without credentials, with a repository path that is the production one, and with
#     too little free disk; it never talks to the production socket or the production stanza
#  D2 the drill passes when the restore at the target time has the rows before and in the window and none
#     after, and FAILS when a row after the target is present or a row before it is missing
#  D3 the drill's own scratch stanza is deleted and its work directory removed on success and on failure
set -u
here="$(cd "$(dirname "$0")" && pwd)"
fail=0; pass=0
check() { if eval "$2"; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1"; echo "  condition: $2"; fi; }
root="$(mktemp -d)"; trap 'rm -rf "$root"' EXIT

# ---------- secrets fixture ----------
mksecrets() { # dir
  d="$1"; mkdir -p "$d"
  printf 'RESTIC_REPOSITORY=s3:https://s3.eu-west-1.amazonaws.com/example-bucket/restic\n' >"$d/repository"
  printf 'AWS_ACCESS_KEY_ID=AKIAFAKEFAKEFAKE\nAWS_SECRET_ACCESS_KEY=fakesecretfakesecret\n' >"$d/s3-credentials"
  printf 'cipherpasscipherpasscipherpass0123456789\n' >"$d/pgbackrest-cipher-pass"
  printf 'resticpw\n' >"$d/restic-password"
}
conf="$here/choir-pgbackrest-conf"
sec="$root/sec"; mksecrets "$sec"
out="$root/out.conf"
msg="$(CHOIR_S3_SECRETS_DIR="$sec" bash "$conf" "$out" /choir-pgbackrest choir /var/lib/postgresql/17 /run/postgresql 2>&1)"; rc=$?
check "C1 renders with exit 0" "[ $rc -eq 0 ]"
check "C1 repo type, bucket, endpoint, region, path" "grep -q '^repo1-type=s3' '$out' && grep -q '^repo1-s3-bucket=example-bucket' '$out' && grep -q '^repo1-s3-endpoint=s3.eu-west-1.amazonaws.com' '$out' && grep -q '^repo1-s3-region=eu-west-1' '$out' && grep -q '^repo1-path=/choir-pgbackrest' '$out'"
check "C1 keys and cipher" "grep -q '^repo1-s3-key=AKIAFAKEFAKEFAKE' '$out' && grep -q '^repo1-s3-key-secret=fakesecretfakesecret' '$out' && grep -q '^repo1-cipher-type=aes-256-cbc' '$out' && grep -q '^repo1-cipher-pass=cipherpass' '$out'"
check "C1 stanza section names the data directory and socket" "grep -q '^\[choir\]' '$out' && grep -q '^pg1-path=/var/lib/postgresql/17' '$out' && grep -q '^pg1-socket-path=/run/postgresql' '$out'"
check "C1 retention is written, and no file log is (a read-only unit cannot write /var/log)" "grep -q '^repo1-retention-full=2' '$out' && grep -q '^log-level-file=off' '$out'"
check "C1 file is not readable by others" "[ \"\$(stat -c %a '$out' 2>/dev/null || stat -f %Lp '$out')\" = 640 ] || [ \"\$(stat -c %a '$out' 2>/dev/null || stat -f %Lp '$out')\" = 600 ] || [ \"\$(stat -c %a '$out' 2>/dev/null || stat -f %Lp '$out')\" = 440 ]"
check "C1 prints no secret value" "! printf '%s' \"\$msg\" | grep -q -e AKIAFAKE -e fakesecret -e cipherpass"
refuse() { # name mutate-cmd
  rm -rf "$root/s2"; mksecrets "$root/s2"; rm -f "$out"; eval "$2"
  m="$(CHOIR_S3_SECRETS_DIR="$root/s2" bash "$conf" "$out" /choir-pgbackrest choir /pgdata /sock 2>&1)"; r=$?
  check "C2 refuses: $1" "[ $r -ne 0 ]"
  check "C2 ($1) leaves no output file" "[ ! -e '$out' ]"
  check "C2 ($1) prints no secret value" "! printf '%s' \"\$m\" | grep -q -e AKIAFAKE -e fakesecret -e cipherpass"
}
refuse "missing repository" "rm $root/s2/repository"
refuse "two-line repository" "printf 'RESTIC_REPOSITORY=s3:https://h.example/b/p\nX=1\n' >$root/s2/repository"
refuse "repository that is not s3" "printf 'RESTIC_REPOSITORY=rest:https://h.example/b/p\n' >$root/s2/repository"
refuse "region not derivable" "printf 'RESTIC_REPOSITORY=s3:https://s3.amazonaws.com/b/p\n' >$root/s2/repository"
refuse "missing cipher pass" "rm $root/s2/pgbackrest-cipher-pass"
refuse "short cipher pass" "printf 'short\n' >$root/s2/pgbackrest-cipher-pass"
refuse "unknown credential name" "printf 'AWS_ACCESS_KEY_ID=a\nAWS_SECRET_ACCESS_KEY=b\nOTHER=c\n' >$root/s2/s3-credentials"
refuse "missing secret key" "printf 'AWS_ACCESS_KEY_ID=a\n' >$root/s2/s3-credentials"
refuse "pgBackRest path inside the restic prefix" "printf 'RESTIC_REPOSITORY=s3:https://s3.eu-west-1.amazonaws.com/b/choir-pgbackrest/restic\n' >$root/s2/repository"
refuse "restic prefix inside the pgBackRest path" "printf 'RESTIC_REPOSITORY=s3:https://s3.eu-west-1.amazonaws.com/b/choir-pgbackrest\n' >$root/s2/repository"
# C3
rm -rf "$root/s3"; mksecrets "$root/s3"
printf 'RESTIC_REPOSITORY=s3:https://objects.example.org:9000/my.bucket/pre/fix\n' >"$root/s3/repository"
printf 'AWS_ACCESS_KEY_ID=a1\nAWS_SECRET_ACCESS_KEY=b1\nAWS_SESSION_TOKEN=tok1\nAWS_REGION=us-east-2\n' >"$root/s3/s3-credentials"
CHOIR_S3_SECRETS_DIR="$root/s3" bash "$conf" "$root/o3" /p st /d /s >/dev/null 2>&1
check "C3 dotted bucket gets path style, a port stays in the endpoint, region from the file" "grep -q '^repo1-s3-uri-style=path' '$root/o3' && grep -q '^repo1-s3-endpoint=objects.example.org:9000' '$root/o3' && grep -q '^repo1-s3-bucket=my.bucket' '$root/o3' && grep -q '^repo1-s3-region=us-east-2' '$root/o3'"
check "C3 a session token is written as repo1-s3-token, and key-type temp (not a valid value) never is" "grep -q '^repo1-s3-token=tok1' '$root/o3' && ! grep -q 'key-type' '$root/o3'"

CHOIR_PGB_LOCK_PATH=/lock CHOIR_S3_SECRETS_DIR="$sec" bash "$conf" "$root/o4" /choir-pgbackrest choir /d /s >/dev/null 2>&1
check "C3 a lock path is written, and no asynchronous archiving is" "grep -q '^lock-path=/lock' '$root/o4' && ! grep -q -e archive-async -e spool-path '$root/o4'"
check "C3 without them none of it is written" "! grep -q -e archive-async -e lock-path '$out'"
# ---------- the lag check ----------
chk="$here/choir-pg-replication-check"
cat >"$root/fakepsql" <<'FAKE'
#!/usr/bin/env bash
# Answers the check's queries by a marker word in the SQL; every answer is an env variable.
sql="$*"
[ -n "${F_PSQL_FAIL:-}" ] && { echo "psql: error" >&2; exit 2; }
[ -n "${F_PSQL_FAIL_ON:-}" ] && case "$sql" in *"$F_PSQL_FAIL_ON"*) echo "psql: boom" >&2; exit 2 ;; esac
[ -n "${F_PSQL_WARN:-}" ] && printf '%s\n' "$F_PSQL_WARN" >&2
case "$sql" in
  *pg_ls_archive_statusdir*) echo "${F_READY-0}" ;;
  *pg_is_in_recovery*) echo "${F_RECOVERY:-f}" ;;
  *pg_stat_replication*)
    # F_ONLY_BB: the only walsender is a pg_basebackup one (application_name pg_basebackup, a streaming WAL child on the
    # slot). A query that does not ask for the standby by application name AND by an active slot of that name sees it.
    if [ -n "${F_ONLY_BB:-}" ]; then
      case "$sql" in *"application_name = 'choir_standby'"*"slot_name = 'choir_standby'"*"active"*) echo "" ;; *) echo "streaming|1000|2" ;; esac
    else echo "${F_REPL-streaming|1000|2}"; fi ;;
  *pg_replication_slots*) echo "${F_SLOT-choir_standby|reserved|t}" ;;
  *pg_walfile_name_offset*) echo "${F_WALOFF-5000000}" ;;
  *pg_stat_archiver*) echo "${F_ARCH-0|60|"${F_NOFAIL:-}"}" ;;
  *pg_stat_wal_receiver*) echo "${F_RECV-streaming}" ;;
  *replay_backlog*) echo "${F_BACKLOG-1000}" ;;
  *) echo "unexpected query: $sql" >&2; exit 9 ;;
esac
FAKE
cat >"$root/fakepgb" <<'FAKE'
#!/usr/bin/env bash
[ -n "${F_PGB_FAIL:-}" ] && { echo "pgbackrest: error" >&2; exit 1; }
if [ -n "${F_PGB_EMPTY:-}" ]; then echo '[]'; exit 0; fi
echo "[{\"backup\":[{\"timestamp\":{\"stop\":$(( $(date +%s) - ${F_BACKUP_AGE:-3600} ))}}],\"name\":\"choir\"}]"
FAKE
chmod +x "$root/fakepsql" "$root/fakepgb"
runchk() { env -i PATH="$PATH" CHOIR_PG_CHECK_ROLE="$ROLE" CHOIR_PG_PSQL="$root/fakepsql" CHOIR_PGB="$root/fakepgb" \
  LAG_MAX_BYTES=268435456 LAG_MAX_SECONDS=300 ARCHIVE_MAX_AGE=3600 BACKUP_MAX_AGE=129600 SLOT=choir_standby "$@" bash "$chk" 2>&1; }
ROLE=primary
o="$(runchk)"; r=$?; check "L1 healthy primary passes" "[ $r -eq 0 ]"
o="$(runchk F_REPL=)"; r=$?; check "L2 no streaming standby fails and says so" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'no streaming standby'"
o="$(runchk F_REPL='streaming|999999999999|2')"; r=$?; check "L2 byte lag over the bound fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'behind'"
o="$(runchk F_REPL='streaming|1000|900')"; r=$?; check "L2 replay lag over the bound fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'replay lag'"
o="$(runchk F_REPL='streaming|1000|')"; r=$?; check "L2 an idle standby with no replay lag figure passes" "[ $r -eq 0 ]"
o="$(runchk F_SLOT='choir_standby|lost')"; r=$?; check "L2 a lost slot fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'slot'"
o="$(runchk F_SLOT='choir_standby|reserved|f')"; r=$?; check "L2 (B5) a slot that is not active fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'not active'"
o="$(runchk F_ONLY_BB=1)"; r=$?; check "L2 (B5) a pg_basebackup walsender alone does not make the check green (the standby is asked for by name and an active slot)" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'no streaming standby'"
o="$(runchk F_SLOT=)"; r=$?; check "L2 a missing slot fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'slot'"
o="$(runchk F_ARCH='5|60|120')"; r=$?; check "L3 an archiver whose last failure is newer than its last success fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'archiv'"
o="$(runchk F_ARCH='0|7200|')"; r=$?; check "L3 a stale archive fails when WAL has been written since the last switch" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'archiv'"
o="$(runchk F_ARCH='0|7200|' F_WALOFF=100)"; r=$?; check "L3 (non-blocking 2) a stale archive on an IDLE primary (no WAL since the last switch) passes" "[ $r -eq 0 ]"
o="$(runchk F_ARCH='0|7200|' F_WALOFF=100 F_READY=3)"; r=$?; check "L3 (non-blocking 2) a stale archive with a segment waiting still fails even when the current segment is idle" "[ $r -ne 0 ]"
o="$(runchk F_ARCH='0||' F_WALOFF=100)"; r=$?; check "L3 (non-blocking 2) never-archived still fails on an idle primary" "[ $r -ne 0 ]"
o="$(runchk F_ARCH='0||')"; r=$?; check "L3 a never-archived server fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'archiv'"
o="$(runchk F_BACKUP_AGE=999999)"; r=$?; check "L3 an old backup fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'backup'"
o="$(runchk F_PGB_EMPTY=1)"; r=$?; check "L3 no backup at all fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'backup'"
o="$(runchk F_PGB_FAIL=1)"; r=$?; check "L3 pgbackrest failing fails, it is not read as no backup needed" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'pgbackrest'"
o="$(runchk F_PSQL_FAIL=1)"; r=$?; check "L3 psql failing fails" "[ $r -ne 0 ]"
o="$(runchk F_READY=500)"; r=$?; check "L3 a backlog of segments waiting to be archived fails (pg_wal is growing)" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'waiting to be archived'"
o="$(runchk F_PSQL_FAIL_ON=pg_stat_archiver)"; r=$?; check "L3 a query that fails late is reported as a failed query, not skipped (exit inside \$(...) is not an exit)" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'the query failed'"
echo "2026-12-08T00:00:00Z" >"$root/gap"
o="$(runchk GAP_FILE="$root/gap")"; r=$?; check "L3 an archive gap latch keeps the check red and names the gap" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -q 'GAP'"
o="$(runchk GAP_FILE="$root/nogap")"; r=$?; check "L3 no latch, no gap alarm" "[ $r -eq 0 ]"
ROLE=standby
o="$(runchk F_RECOVERY=t F_PGB_FAIL=1)"; r=$?; check "L4 a standby that cannot read the archive fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'archive'"
o="$(runchk F_RECOVERY=t)"; r=$?; check "L4 healthy standby passes" "[ $r -eq 0 ]"
o="$(runchk F_RECOVERY=t F_RECV=)"; r=$?; check "L4 a standby with no receiver fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'receiver'"
o="$(runchk F_RECOVERY=t F_RECV=stopping)"; r=$?; check "L4 a receiver that is not streaming fails" "[ $r -ne 0 ]"
o="$(runchk F_RECOVERY=f)"; r=$?; check "L4 a server not in recovery fails (promoted or mis-seeded)" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'recovery'"
o="$(runchk F_RECOVERY=t F_BACKLOG=999999999999)"; r=$?; check "L4 a replay backlog over the bound fails" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'backlog'"
o="$(runchk F_RECOVERY=garbage)"; r=$?; check "L4 an unreadable recovery answer fails" "[ $r -ne 0 ]"
o="$(runchk F_RECOVERY=t F_PSQL_WARN='WARNING:  database "postgres" has a collation version mismatch')"; r=$?; check "L4 non-fatal psql stderr warning (e.g. glibc collation mismatch) does not corrupt stdout answer" "[ $r -eq 0 ]"
o="$(runchk F_RECOVERY=t F_PSQL_FAIL=1)"; r=$?; check "L4 failed psql still fails and reports stderr diagnostic" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -q 'psql: error'"

# ---------- the archive command ----------
ap="$here/choir-archive-push"
apd="$root/ap"; mkdir -p "$apd/pg_wal/archive_status"
cat >"$apd/pgb" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$APLOG"
exit "${F_PGB_RC:-0}"
FAKE
chmod +x "$apd/pgb"; : >"$apd/conf"
mkready() { rm -f "$apd"/pg_wal/archive_status/*; i=0; while [ "$i" -lt "$1" ]; do : >"$apd/pg_wal/archive_status/0000000100000000000000$(printf %02d $i).ready"; i=$((i+1)); done; }
runap() { ( cd "$apd" && env -i PATH="$PATH" APLOG="$apd/log" CHOIR_PGB_BIN="$apd/pgb" CHOIR_PGB_CONF="${AP_CONF:-$apd/conf}" CHOIR_ARCHIVE_GAP_FILE="$apd/gap" CHOIR_ARCHIVE_LIMIT=10 "$@" bash "$ap" pg_wal/000000010000000000000001 2>&1 ); }
rm -f "$apd/gap" "$apd/log"; mkready 3
o="$(runap)"; r=$?; check "A1 a push that works exits 0, runs the stanza's archive-push with the config, and leaves no latch" "[ $r -eq 0 ] && grep -q -e '--stanza=choir archive-push pg_wal/' '$apd/log' && grep -q -e \"--config=$apd/conf\" '$apd/log' && [ ! -e '$apd/gap' ]"
o="$(runap F_PGB_RC=1)"; r=$?; check "A2 a failed push below the limit exits non-zero (PostgreSQL keeps the segment) and makes no latch" "[ $r -ne 0 ] && [ ! -e '$apd/gap' ]"
mkready 10; o="$(runap F_PGB_RC=1)"; r=$?; check "A3 a failed push at the limit gives the segment up, exits 0, writes the latch naming the segment, says GAP" "[ $r -eq 0 ] && grep -q '000000010000000000000001' '$apd/gap' && printf '%s' \"\$o\" | grep -q 'GAP'"
rm -f "$apd/gap"; mkready 10; o="$(AP_CONF=$apd/missing runap)"; r=$?; check "A4 a missing config at the limit gives up the same way (the secrets were never rendered)" "[ $r -eq 0 ] && [ -e '$apd/gap' ]"
rm -f "$apd/gap"; mkready 3; o="$(AP_CONF=$apd/missing runap)"; r=$?; check "A5 a missing config below the limit keeps the segment" "[ $r -ne 0 ] && [ ! -e '$apd/gap' ]"
echo old >"$apd/gap"; mkready 3; o="$(runap)"; r=$?; check "A6 a push that works never removes an existing latch" "[ $r -eq 0 ] && [ -e '$apd/gap' ]"
rm -f "$apd/gap"; rm -rf "$apd/pg_wal/archive_status"; o="$(runap F_PGB_RC=1)"; r=$?; check "A7 an archive_status directory that is missing is not read as an empty backlog: the segment is kept, said so, and no latch is made" "[ $r -ne 0 ] && [ ! -e '$apd/gap' ]"

mkdir -p "$apd/bin" "$apd/pg_wal/archive_status"
cat >"$apd/bin/sync" <<'FAKE'
#!/usr/bin/env bash
echo "sync $*" >>"$APLOG.sync"
exit "${F_SYNC_RC:-0}"
FAKE
chmod +x "$apd/bin/sync"
rm -f "$apd/gap" "$apd/log.sync"; mkready 10; o="$(runap F_PGB_RC=1 PATH="$apd/bin:$PATH")"; r=$?; check "A9 (non-blocking 4) the gap latch is fsynced (the file and its directory) before the segment is given up" "[ $r -eq 0 ] && grep -q \"sync .*gap\" '$apd/log.sync' && grep -q \"sync $apd\\$\" '$apd/log.sync'"
rm -f "$apd/gap" "$apd/log.sync"; mkready 10; o="$(runap F_PGB_RC=1 F_SYNC_RC=1 PATH="$apd/bin:$PATH")"; r=$?; check "A9 a latch that cannot be made durable keeps the segment (exit 1), it is not given up unrecorded" "[ $r -ne 0 ]"
rm -f "$apd/gap"

# ---------- the seed ----------
seed="$here/choir-pg-standby-seed"
fakebin="$root/fb"; mkdir -p "$fakebin"; calls="$root/calls"
for t in runuser pg_basebackup systemctl touch chown; do :; done
cat >"$fakebin/systemctl" <<FAKE
#!/usr/bin/env bash
echo "systemctl \$*" >>"$calls"
case "\$1" in is-active) [ -n "\${F_PG_ACTIVE:-}" ] && { echo active; exit 0; }; echo inactive; exit 3 ;;
  restart) [ -n "\${F_PGPASS_UNIT_FAIL:-}" ] && exit 1; [ -n "\${F_PGPASS_MAKE:-}" ] && echo x >"$root/pgpass" ;; esac
exit 0
FAKE
cat >"$fakebin/runuser" <<FAKE
#!/usr/bin/env bash
echo "runuser \$*" >>"$calls"
shift; shift; shift   # -u postgres --
exec "\$@"
FAKE
cat >"$fakebin/pg_basebackup" <<FAKE
#!/usr/bin/env bash
echo "pg_basebackup \$*" >>"$calls"
echo "PGPASSFILE=\$PGPASSFILE" >>"$calls"
for a in "\$@"; do case "\$a" in -D) :;; esac; done
exit \${F_BB_RC:-0}
FAKE
cat >"$fakebin/psql" <<FAKE
#!/usr/bin/env bash
echo "psql \$*" >>"$calls"
# libpq looks the password up by database name; the pgpass line says "replication", and psql (unlike pg_basebackup) does not
# set it: a conninfo without dbname=replication would not match the passfile (it asks for a password instead).
case "\$*" in *dbname=replication*) ;; *) echo "psql: fe_sendauth: no password supplied (the passfile does not match: no dbname=replication)" >&2; exit 2 ;; esac
case "\$*" in
  *"SHOW in_hot_standby"*) echo "\${F_HOT_STANDBY:-off}" ;;
  *"SHOW max_slot_wal_keep_size"*) echo "\${F_SLOTBOUND:-32GB}" ;;
  *READ_REPLICATION_SLOT*) echo "\${F_SLOTROW:-||}" ;;
  *DROP_REPLICATION_SLOT*) exit 0 ;;
esac
[ -n "\${F_PSQL_RC:-}" ] && exit \$F_PSQL_RC
exit 0
FAKE
cat >"$fakebin/df" <<FAKE
#!/usr/bin/env bash
echo "Filesystem 1024-blocks Used Available Capacity Mounted"
echo "x \$((\${F_FREE_GIB:-500} * 1048576 * 2)) 0 \$((\${F_FREE_GIB:-500} * 1048576)) 1% /"
FAKE
cat >"$fakebin/chown" <<FAKE
#!/usr/bin/env bash
exit 0
FAKE
chmod +x "$fakebin"/*
runseed() { rm -f "$calls"; env -i PATH="$fakebin:$PATH" CHOIR_PG_SEED_DATADIR="$root/data" CHOIR_PG_SEED_HOST=10.0.0.1 CHOIR_PG_SEED_PGPASS="$root/pgpass" \
  CHOIR_PG_SEED_SLOT=choir_standby CHOIR_PG_SEED_NEED_GIB=61 CHOIR_PG_SEED_MARGIN_GIB=20 CHOIR_PG_SEED_RUNAS="runuser -u postgres --" "$@" bash "$seed" $ARGS 2>&1; }
rm -rf "$root/data"; echo 'x' >"$root/pgpass"
ARGS=""; o="$(runseed)"; r=$?; check "S1 refuses without --confirm" "[ $r -ne 0 ] && [ ! -e '$calls' ]"
ARGS="--confirm --home-free-gib 200"; o="$(runseed F_PG_ACTIVE=1)"; r=$?; check "S1 refuses with postgres running" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"
mkdir -p "$root/data"; echo junk >"$root/data/PG_VERSION"
o="$(runseed)"; r=$?; check "S1 refuses a non-empty data directory" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"
rm -rf "$root/data"
mv "$root/pgpass" "$root/pgpass.x"; o="$(runseed)"; r=$?; check "S1 refuses without the password file" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"; mv "$root/pgpass.x" "$root/pgpass"
o="$(runseed F_FREE_GIB=80)"; r=$?; check "S1 refuses at 80 GiB free (need 61 plus margin 20)" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls' && printf '%s' \"\$o\" | grep -qi 'free'"
o="$(runseed F_FREE_GIB=81)"; r=$?; check "S1 seeds at exactly need plus margin" "[ $r -eq 0 ]"
check "S1 creates the slot, streams WAL, bounds the rate, uses the password file" "grep -q -e '-C' '$calls' && grep -q 'choir_standby' '$calls' && grep -q -e '-X stream' '$calls' && grep -q -e '--max-rate' '$calls' && grep -q \"PGPASSFILE=$root/pgpass\" '$calls'"
check "B3 the seed starts (restarts) the pgpass unit itself, before it needs the file" "grep -q 'systemctl restart go-choir-pg-replication-pgpass.service' '$calls' && [ \"\$(grep -n 'restart go-choir-pg-replication-pgpass' '$calls' | head -1 | cut -d: -f1)\" -lt \"\$(grep -n pg_basebackup '$calls' | head -1 | cut -d: -f1)\" ]"
check "S1 never passes -R, --write-recovery-conf or a password" "! grep -q -e ' -R' -e 'write-recovery-conf' -e 'PGPASSWORD' '$calls'"
check "S1 writes standby.signal" "[ -e '$root/data/standby.signal' ]"
check "S1 starts postgres only after the copy" "[ \"\$(grep -n pg_basebackup '$calls' | head -1 | cut -d: -f1)\" -lt \"\$(grep -n 'systemctl start' '$calls' | head -1 | cut -d: -f1)\" ]"
rm -rf "$root/data"; o="$(runseed F_BB_RC=1)"; r=$?
check "S1 a failed copy fails, writes no standby.signal and starts nothing" "[ $r -ne 0 ] && [ ! -e '$root/data/standby.signal' ] && ! grep -q 'systemctl start' '$calls'"
check "B2 a failed copy drops the slot it was creating, on home, by the replication connection" "[ $r -ne 0 ] && grep -q 'DROP_REPLICATION_SLOT choir_standby' '$calls'"
rm -rf "$root/data"; o="$(runseed)"; r=$?; check "B2 a good copy does not drop the slot (the standby uses it)" "[ $r -eq 0 ] && ! grep -q DROP_REPLICATION_SLOT '$calls'"
rm -rf "$root/data"; o="$(runseed F_SLOTROW='physical|0/3000000|1')"; r=$?; check "B2 an existing slot of that name is refused, never dropped (it may be a live standby's), and nothing is copied" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls' && ! grep -q DROP_REPLICATION_SLOT '$calls'"
ARGS="--confirm"; rm -rf "$root/data"; o="$(runseed)"; r=$?; check "B2 refuses without --home-free-gib (home's free space is not readable over the replication connection)" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls' && printf '%s' \"\$o\" | grep -q 'home-free-gib'"
ARGS="--confirm --home-free-gib 41"; rm -rf "$root/data"; o="$(runseed)"; r=$?; check "B2 refuses when home has less free than the slot's bound (read from home: 32GB) plus the margin (10 GiB): 41 GiB" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls' && printf '%s' \"\$o\" | grep -q '32 GiB'"
ARGS="--confirm --home-free-gib 42"; rm -rf "$root/data"; o="$(runseed)"; r=$?; check "B2 seeds at exactly the bound plus the margin: 42 GiB" "[ $r -eq 0 ]"
ARGS="--confirm --home-free-gib 69"; rm -rf "$root/data"; o="$(runseed F_SLOTBOUND=64GB)"; r=$?; check "B2 the bound is read from home, not hard-coded: 64GB needs 74 GiB, 69 refuses" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"
ARGS="--confirm --home-free-gib 1000"; rm -rf "$root/data"; o="$(runseed F_SLOTBOUND=-1)"; r=$?; check "B2 an unbounded slot (max_slot_wal_keep_size -1) is refused" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"
rm -rf "$root/data"; o="$(runseed F_SLOTBOUND=banana)"; r=$?; check "B2 an unreadable bound is refused" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"
rm -rf "$root/data"; o="$(runseed F_PSQL_RC=2)"; r=$?; check "B2 a replication connection that fails refuses (nothing is read as fine)" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls'"
rm -rf "$root/data"; o="$(runseed F_HOT_STANDBY=on)"; r=$?; check "B8 refuses when the remote is in recovery (not a primary): non-blocking 8" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls' && printf '%s' \"\$o\" | grep -qi 'recovery'"
mv "$root/pgpass" "$root/pgpass.x"; rm -rf "$root/data"; o="$(runseed F_PGPASS_MAKE=1)"; r=$?; check "B3 the pgpass the unit renders is used: absent before, made by the unit, seed goes on" "[ $r -eq 0 ] && grep -q pg_basebackup '$calls'"; rm -f "$root/pgpass"; mv "$root/pgpass.x" "$root/pgpass"
mv "$root/pgpass" "$root/pgpass.x"; rm -rf "$root/data"; o="$(runseed F_PGPASS_UNIT_FAIL=1)"; r=$?; check "B3 a pgpass unit that fails refuses, and the message names the password file to copy" "[ $r -ne 0 ] && ! grep -q pg_basebackup '$calls' && printf '%s' \"\$o\" | grep -q 'pg-replication-password'"; mv "$root/pgpass.x" "$root/pgpass"

# ---------- the drill ----------
drill="$here/choir-pg-restore-drill"
db="$root/db"; mkdir -p "$db"; dcalls="$root/dcalls"
cat >"$db/runuser" <<FAKE
#!/usr/bin/env bash
shift; shift; shift
exec "\$@"
FAKE
cat >"$db/initdb" <<FAKE
#!/usr/bin/env bash
echo "initdb \$*" >>"$dcalls"
d=""; while [ \$# -gt 0 ]; do [ "\$1" = -D ] && d="\$2"; shift; done
mkdir -p "\$d"; echo 17 >"\$d/PG_VERSION"; : >"\$d/postgresql.conf"
FAKE
cat >"$db/pg_ctl" <<FAKE
#!/usr/bin/env bash
echo "pg_ctl \$* PGBACKREST_CONFIG=\${PGBACKREST_CONFIG:-}" >>"$dcalls"
exit 0
FAKE
cat >"$db/psql" <<FAKE
#!/usr/bin/env bash
echo "psql \$*" >>"$dcalls"
sql="\$*"
case "\$sql" in
  *"count(*)"*"phase = 'before'"*) echo "\${F_BEFORE:-1000}" ;;
  *"count(*)"*"phase = 'window'"*) echo "\${F_WINDOW:-100}" ;;
  *"count(*)"*"phase = 'after'"*) echo "\${F_AFTER:-0}" ;;
  *clock_timestamp*) echo "2026-12-08 12:00:00.123456+00" ;;
  *pg_is_in_recovery*) echo f ;;
  *) : ;;
esac
FAKE
cat >"$db/pgbackrest" <<FAKE
#!/usr/bin/env bash
echo "pgbackrest \$*" >>"$dcalls"
exit \${F_PGB_RC:-0}
FAKE
cat >"$db/df" <<FAKE
#!/usr/bin/env bash
echo "Filesystem 1024-blocks Used Available Capacity Mounted"
echo "x \$((\${F_FREE_GIB:-50} * 1048576 * 2)) 0 \$((\${F_FREE_GIB:-50} * 1048576)) 1% /"
FAKE
cat >"$db/sleep" <<FAKE
#!/usr/bin/env bash
exit 0
FAKE
chmod +x "$db"/*
rundrill() { rm -f "$dcalls"; rm -rf "$root/work"; mkdir -p "$root/work"; env -i PATH="$db:$PATH" CHOIR_S3_SECRETS_DIR="$sec" CHOIR_PG_DRILL_WORKROOT="$root/work" \
  CHOIR_PG_DRILL_GROUP="$(id -gn)" CHOIR_PG_DRILL_RUNAS="runuser -u postgres --" CHOIR_PGB_CONF_SCRIPT="$conf" CHOIR_PG_DRILL_PRODUCTION_PATH=/choir-pgbackrest CHOIR_PG_DRILL_REPO_BASE="${REPO_BASE:-/choir-pgbackrest-drill}" "$@" bash "$drill" 2>&1; }
o="$(rundrill)"; r=$?
check "D2 passes when before and window rows are present and after rows are absent" "[ $r -eq 0 ] && printf '%s' \"\$o\" | grep -qi 'drill passed'"
check "D2 restores by time with promote, into a directory of its own" "grep -q -e '--type=time' '$dcalls' && grep -q -e '--target=2026-12-08 12:00:00.123456+00' '$dcalls' && grep -q -e '--target-action=promote' '$dcalls'"
check "D1 never names the production stanza, the production path or the production socket" "! grep -q -e '--stanza=choir ' '$dcalls' && ! grep -q -e '/run/postgresql' '$dcalls' && ! grep -q -e 'repo1-path=/choir-pgbackrest\$' '$dcalls'"
check "D3 the scratch stanza is stopped and deleted, once, and the work directory is gone" "grep -q 'stanza-delete' '$dcalls' && [ -z \"\$(ls -A '$root/work')\" ]"
check "D2 the restored server's archiving is off (it must not write into the repository)" "grep -q 'archive_mode=off' '$dcalls'"
check "D2 the restored server finds its WAL through the scratch config" "grep -q 'PGBACKREST_CONFIG=.*pgbackrest.conf' '$dcalls'"
o="$(rundrill F_AFTER=3)"; r=$?; check "D2 fails when a row after the target time is present" "[ $r -ne 0 ] && printf '%s' \"\$o\" | grep -qi 'after'"
check "D3 cleanup still runs after a failure" "grep -q 'stanza-delete' '$dcalls' && [ -z \"\$(ls -A '$root/work')\" ]"
o="$(rundrill F_BEFORE=999)"; r=$?; check "D2 fails when a row before the backup is missing" "[ $r -ne 0 ]"
o="$(rundrill F_WINDOW=0)"; r=$?; check "D2 fails when the rows between backup and target are missing (WAL replay not proved)" "[ $r -ne 0 ]"
o="$(rundrill CHOIR_S3_SECRETS_DIR="$root/nonesuch")"; r=$?; check "D1 refuses without credentials, before any command runs" "[ $r -ne 0 ] && [ ! -s '$dcalls' ]"
REPO_BASE=/choir-pgbackrest o="$(REPO_BASE=/choir-pgbackrest rundrill CHOIR_PG_DRILL_REPO_BASE=/choir-pgbackrest)"; r=$?; check "D1 refuses a repository path equal to the production one" "[ $r -ne 0 ] && [ ! -s '$dcalls' ]"
for evil in /choir-pgbackrest-x/../choir-pgbackrest /choir-pgbackrest//sub /tmp/./x /choir/../choir-pgbackrest/deep; do
  o="$(rundrill CHOIR_PG_DRILL_REPO_BASE=$evil)"; r=$?; check "D1 (non-blocking 1) refuses the dotted or doubled path $evil, which resolves into the production path or hides it" "[ $r -ne 0 ] && [ ! -s '$dcalls' ]"
done
o="$(rundrill F_FREE_GIB=1)"; r=$?; check "D1 refuses with too little free disk" "[ $r -ne 0 ] && ! grep -q initdb '$dcalls'"
o="$(rundrill F_PGB_RC=1)"; r=$?; check "D2 a failing pgbackrest fails the drill" "[ $r -ne 0 ]"

# ---------- the latency probe ----------
lp="$here/choir-pg-latency-probe"; pb="$root/pb"; mkdir -p "$pb"; plog="$root/plog"
for t in runuser ping pgbench; do :; done
cat >"$pb/runuser" <<FAKE
#!/usr/bin/env bash
shift; shift; shift
exec "\$@"
FAKE
cat >"$pb/psql" <<FAKE
#!/usr/bin/env bash
echo "psql \$*" >>"$plog"
case "\$*" in *pg_is_in_recovery*) echo "\${F_REC:-f}" ;; *"count(*) FROM pg_database"*) echo "\${F_EXISTS:-0}" ;; *pg_stat_replication*) echo "0.004|2048" ;; esac
FAKE
cat >"$pb/ping" <<FAKE
#!/usr/bin/env bash
echo "ping \$*" >>"$plog"; echo "20 packets transmitted"; echo "rtt min/avg/max = 1/2/3 ms"
FAKE
cat >"$pb/pgbench" <<FAKE
#!/usr/bin/env bash
echo "pgbench \$* PGOPTIONS=\${PGOPTIONS:-}" >>"$plog"; echo "tps = 123.4"; echo "latency average = 5.1 ms"
FAKE
printf '#!/usr/bin/env bash\nexec /bin/sleep 0\n' >"$pb/sleep"
chmod +x "$pb"/*
runlp() { rm -f "$plog"; env -i PATH="$pb:$PATH" CHOIR_PROBE_PEER=10.0.0.2 CHOIR_PROBE_RUNAS="runuser -u postgres --" "$@" bash "$lp" $LARGS 2>&1; }
LARGS=""; o="$(runlp)"; r=$?; check "P1 the probe refuses without --run, touching nothing" "[ $r -ne 0 ] && [ ! -e '$plog' ]"
LARGS="--run 5 8"; o="$(runlp F_REC=t)"; r=$?; check "P1 the probe refuses on a server in recovery" "[ $r -ne 0 ] && ! grep -q pgbench '$plog'"
o="$(runlp F_EXISTS=1)"; r=$?; check "P1 the probe refuses when the scratch database exists, and does not drop it" "[ $r -ne 0 ] && ! grep -q 'DROP DATABASE' '$plog'"
LARGS="--run 999 8"; o="$(runlp)"; r=$?; check "P1 the probe refuses a duration over 300 s" "[ $r -ne 0 ]"
LARGS="--run 5 8"; o="$(runlp)"; r=$?
check "P1 the probe pings the peer, loads only its scratch database with synchronous_commit=on, reports, and drops the scratch database" "[ $r -eq 0 ] && grep -q 'ping .*10.0.0.2' '$plog' && grep -q 'PGOPTIONS=-c synchronous_commit=on' '$plog' && grep -q 'choir_latency_probe_scratch' '$plog' && grep -q 'DROP DATABASE IF EXISTS choir_latency_probe_scratch' '$plog' && printf '%s' \"\$o\" | grep -q 'tps = 123.4'"
check "P1 the probe never names control or graph" "! grep -q -e control -e graph '$plog'"

mkdir -p "$apd/pg_wal/archive_status"; rm -f "$apd/gap"; mkready 3; o="$(runap F_PGB_RC=200)"; r=$?; check "A8 a pgBackRest exit above 125 below the limit is reported to PostgreSQL as 1 (a real backlog, so the mapping line is reached) and makes no latch" "[ $r -eq 1 ] && [ ! -e '$apd/gap' ]"
rm -f "$apd/gap"; mkready 10; o="$(runap F_PGB_RC=200)"; r=$?; check "A8 a pgBackRest exit above 125 at the limit gives the segment up: exit 0 and the latch" "[ $r -eq 0 ] && [ -e '$apd/gap' ] && printf '%s' \"\$o\" | grep -q 'GAP'"
printf '#!/usr/bin/env bash\necho "ping: unreachable" >&2; exit 1\n' >"$pb/ping"; chmod +x "$pb/ping"
LARGS="--run 5 8"; o="$(runlp)"; r=$?; check "P1 a failing ping fails the probe before any load (the exit status of ping, not of tail)" "[ $r -ne 0 ] && ! grep -q pgbench '$plog' && ! grep -q 'CREATE DATABASE' '$plog'"

# ---------- the backup unit's script (B4: the first backup is a full) ----------
bk="$here/choir-pgbackrest-backup"; bkd="$root/bk"; mkdir -p "$bkd"
cat >"$bkd/pgb" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$BKLOG"
case "$*" in
  *info*) [ -n "${F_INFO_FAIL:-}" ] && { echo "pgbackrest: info error" >&2; exit 1; }
          if [ -n "${F_HAS_FULL:-}" ]; then echo '[{"name":"choir","backup":[{"type":"full","timestamp":{"stop":1}},{"type":"incr","timestamp":{"stop":2}}]}]'
          elif [ -n "${F_ONLY_INCR:-}" ]; then echo '[{"name":"choir","backup":[{"type":"incr","timestamp":{"stop":2}}]}]'
          else echo '[{"name":"choir","backup":[]}]'; fi ;;
  *backup*) exit "${F_BACKUP_RC:-0}" ;;
esac
FAKE
chmod +x "$bkd/pgb"
runbk() { rm -f "$bkd/log"; env -i PATH="$PATH" BKLOG="$bkd/log" CHOIR_PGB="$bkd/pgb" CHOIR_GAP_FILE="$bkd/gap" "$@" bash "$bk" 2>&1; }
rm -f "$bkd/gap"
o="$(runbk CHOIR_BACKUP_DOW=3)"; r=$?; check "B4 a stanza with no backup gets a full on a Wednesday, never an incremental" "[ $r -eq 0 ] && grep -q -e '--type=full backup' '$bkd/log' && ! grep -q -e '--type=incr' '$bkd/log'"
o="$(runbk CHOIR_BACKUP_DOW=3 F_ONLY_INCR=1)"; r=$?; check "B4 a stanza with only an incremental (no full) gets a full" "[ $r -eq 0 ] && grep -q -e '--type=full backup' '$bkd/log'"
o="$(runbk CHOIR_BACKUP_DOW=3 F_HAS_FULL=1)"; r=$?; check "B4 a stanza with a full gets an incremental on a weekday" "[ $r -eq 0 ] && grep -q -e '--type=incr backup' '$bkd/log'"
o="$(runbk CHOIR_BACKUP_DOW=7 F_HAS_FULL=1)"; r=$?; check "B4 a Sunday gets a full" "[ $r -eq 0 ] && grep -q -e '--type=full backup' '$bkd/log'"
o="$(runbk CHOIR_BACKUP_DOW=3 F_INFO_FAIL=1)"; r=$?; check "B4 an info that fails fails the unit and takes no backup (never a guessed type)" "[ $r -ne 0 ] && ! grep -q 'backup' <(grep -v info '$bkd/log')"
echo "gap" >"$bkd/gap"; sleep 1
o="$(runbk CHOIR_BACKUP_DOW=3 F_HAS_FULL=1)"; r=$?; check "B4 a gap latch forces a full, and a successful full removes the latch" "[ $r -eq 0 ] && grep -q -e '--type=full backup' '$bkd/log' && [ ! -e '$bkd/gap' ]"
echo "gap" >"$bkd/gap"
o="$(runbk CHOIR_BACKUP_DOW=3 F_HAS_FULL=1 F_BACKUP_RC=1)"; r=$?; check "B4 a failed full leaves the latch" "[ $r -ne 0 ] && [ -e '$bkd/gap' ]"
rm -f "$bkd/gap"

echo "pass=$pass fail=$fail"
[ "$fail" -eq 0 ]
