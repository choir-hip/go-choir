#!/usr/bin/env bash
# Behavioural test for scripts/choir-s3-backup and scripts/choir-s3-restore-drill
# (stations B2/B3 of docs/definitions/choir-durable-hosts-2026-12-08.md and K11 D2b).
# Drives the real scripts against a fake choir-s3-restic wrapper and fixture
# state trees (no nix, no network, no root).
#
#   bash scripts/test-choir-s3-backup.sh
#
# FAILURE LIST (written before the scripts; each names a failure mode it guards):
#   B1 plan: service VMs (service-* and coherent kind==service) or 0500 moved-VM
#      placeholder dirs are included as guest images; or excluded secrets/KEKs/
#      provider keys/live sqlite/scratch/projection-base/file-cas-chunks travel
#   B2 S5b1 guards: incoherent service records, unreadable state JSON, or a
#      service/ownerships.json collision fail silently instead of selecting nothing
#   B3 backup: fails to use choir-s3-restic, leaks staged reflink vm-images after
#      EXIT, excludes file-cas-chunks/<cid> after a reflink failure, omits SQLite
#      .backup or deletion-ledger guards, breaks on a site host (no auth/mail/
#      artifacts), skips disk guard (exit 4), or misses required status.json fields
#   B4 verify: fails to call `choir-s3-restic check --read-data-subset=1%` or fails
#      to record last_verify_epoch / last_verify_result in status.json
#   B5 freshness: exits 0 when status.json is missing, stale (> MAX_AGE_HOURS),
#      last_result != ok (partial/failed/dead-running), or last_verify_result == failed
#   B6 choir-s3-restore-drill: fails to resolve --computer-id via ownerships.json,
#      fails to time/checksum/e2fsck-check/restic-check, succeeds when e2fsck or
#      restic check fails, leaks work-dir without --keep, or prints secrets
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
BACKUP_SCRIPT="$HERE/choir-s3-backup"
DRILL_SCRIPT="$HERE/choir-s3-restore-drill"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

pass=0; fail=0
check() {
  if eval "$2"; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $1"
    echo "  condition: $2"
  fi
}

setup_case() { # $1 name
  R="$WORK/$1"
  rm -rf "$R"
  mkdir -p "$R/bin" "$R/log" "$R/root/platform-artifacts/sha256/file-cas-chunks/computer-paper" \
    "$R/root/platform-artifacts/sha256/file-cas-chunks/computer-moved" \
    "$R/root/platform-artifacts/sha256/projection-base" \
    "$R/root/platform-artifacts/checkpoint-scratch" \
    "$R/root/platform-artifacts/capture-fts" \
    "$R/root/secrets/s3-backup" "$R/root/secrets/offhost-backup" \
    "$R/root/auth" "$R/root/auth-signing" "$R/root/mail" "$R/root/unit-env" "$R/root/files" \
    "$R/root/vm-state/vm-paper" "$R/root/vm-state/vm-moved/data.img" \
    "$R/root/vm-state/service-probe" "$R/creds"

  # Regular readable data.img for vm-paper, service disk for service-probe, 0500 dir for moved VM.
  printf 'PAPER-EXT4-DISK-BYTES' > "$R/root/vm-state/vm-paper/data.img"
  printf 'SERVICE-DISK-BYTES' > "$R/root/vm-state/service-probe/data.img"
  chmod 0500 "$R/root/vm-state/vm-moved/data.img"

  printf 'SECRET-KEY' > "$R/root/secrets/s3-backup/s3-credentials"
  printf 'SECRET-KEY' > "$R/root/secrets/offhost-backup/rest-password"
  printf 'KEK-BYTES' > "$R/root/secrets/key-escrow-kek"
  printf 'SEALED-BYTES' > "$R/root/platform-artifacts/key-escrow-key.sealed"
  printf 'API-KEY' > "$R/root/gateway-provider.env"
  printf 'OAUTH' > "$R/root/codex-auth.json"
  printf 'MAIL-ENV' > "$R/root/maild.env"
  printf 'SEARX-ENV' > "$R/root/searxng.env"
  printf '{}' > "$R/root/gateway-identities.json"
  printf 'SQLITE-LIVE' > "$R/root/auth/auth.db"
  printf 'SQLITE-LIVE' > "$R/root/mail/mail.db"

  cat > "$R/root/vm-state/ownerships.json" <<'EOF'
{"ownerships":[
  {"vm_id":"vm-paper","computer_id":"computer-paper"},
  {"vm_id":"vm-moved","computer_id":"computer-moved"}
]}
EOF
  cat > "$R/root/vm-state/.site-instructions.json" <<'EOF'
{"vms":{"service-probe":{"computer_id":"service:probe","vm_id":"service-probe","kind":"service","phase":"stopped"}}}
EOF

  # Stub cp supporting --reflink=always (and optional simulated failure for one VM).
  cat > "$R/bin/cp" <<EOF
#!/usr/bin/env bash
for a in "\$@"; do
  if [ "\$a" = "--reflink=always" ]; then
    printf 'reflink:%s\n' "\$*" >> "$R/log/cp-calls"
    if [ -n "\${FAIL_REFLINK_VM:-}" ] && printf '%s' "\$*" | grep -q "/\$FAIL_REFLINK_VM/data.img"; then
      exit 1
    fi
    args=()
    for x in "\$@"; do [ "\$x" = "--reflink=always" ] || args+=("\$x"); done
    exec /bin/cp "\${args[@]}"
  fi
done
exec /bin/cp "\$@"
EOF

  # Stub sqlite3 for .backup and immutable account_deletions query.
  cat > "$R/bin/sqlite3" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "$R/log/sqlite-argv"
case "\$*" in
  *account_deletions*)
    [ -f "$R/deletions-count" ] || exit 1
    cat "$R/deletions-count"
    exit 0
    ;;
esac
dest="\${2#.backup \'}"
dest="\${dest%\'}"
[ -f "$R/sqlite-fail" ] && exit 1
printf 'sqlite3 %s\n' "\$(basename "\$dest")" >> "$R/log/order"
printf 'SQLITE-BACKUP\n' > "\$dest"
EOF

  # Stub systemctl for KEK discovery.
  cat > "$R/bin/systemctl" <<'EOF'
#!/usr/bin/env bash
[ "$1" = show ] || exit 1
case "$*" in
  *go-choir-corpusd*)
    echo "LoadCredential=key-escrow-kek:/var/lib/go-choir/secrets/custom-kek"
    echo "LoadCredential=other-cred:/var/lib/go-choir/secrets/keep-me"
    echo "Environment=CHOIR_KEY_ESCROW_KEK_PATH=%d/key-escrow-kek"
    ;;
  *go-choir-checkpointd*)
    echo "LoadCredential="
    echo "Environment=FOO=1 CHOIR_KEY_ESCROW_KEK_PATH=/srv/keys/checkpoint-kek"
    ;;
esac
EOF

  # Stub e2fsck (succeeds unless FAIL_E2FSCK=1).
  cat > "$R/bin/e2fsck" <<EOF
#!/usr/bin/env bash
printf 'e2fsck:%s\n' "\$*" >> "$R/log/e2fsck-calls"
[ "\${FAIL_E2FSCK:-0}" = 1 ] && { echo "corrupt fs" >&2; exit 4; }
exit 0
EOF

  # Fake choir-s3-restic recording arguments/env and simulating S3 repo actions.
  cat > "$R/bin/choir-s3-restic" <<EOF
#!/usr/bin/env bash
printf 'call:%s|sec:%s|cache:%s\n' "\$*" "\${CHOIR_S3_SECRETS_DIR:-}" "\${CHOIR_S3_CACHE_DIR:-}" >> "$R/log/restic-calls"
case "\${1:-}" in
  unlock) exit 0 ;;
  --probe|cat) exit 0 ;;
  backup)
    ls -R "$R/root/s3-backup/staging" > "$R/log/staged-at-backup" 2>&1 || true
    if [ "\${FAIL_BACKUP_RC:-0}" != 0 ]; then
      echo "simulated backup failure" >&2
      exit "\${FAIL_BACKUP_RC}"
    fi
    echo '{"message_type":"summary","snapshot_id":"snap12345678","data_added":4096}'
    exit 0
    ;;
  check)
    [ "\${FAIL_CHECK:-0}" = 1 ] && { echo "check failed" >&2; exit 1; }
    exit 0
    ;;
  snapshots)
    cat <<JSON
[{"id":"snap12345678abcdef","short_id":"snap1234","time":"2026-12-16T10:00:00Z","hostname":"node-b"}]
JSON
    exit 0
    ;;
  ls)
    cat <<JSON
{"struct_type":"node","path":"$R/root/vm-state/ownerships.json"}
{"struct_type":"node","path":"$R/root/s3-backup/staging/vm-images/vm-paper/data.img"}
JSON
    exit 0
    ;;
  restore)
    shift
    snap="\$1"; shift
    target=""
    includes=()
    while [ \$# -gt 0 ]; do
      case "\$1" in
        --target) target="\$2"; shift 2 ;;
        --include) includes+=("\$2"); shift 2 ;;
        *) shift ;;
      esac
    done
    for inc in "\${includes[@]}"; do
      case "\$inc" in
        *ownerships.json*)
          mkdir -p "\$target/var/lib/go-choir/vm-state"
          /bin/cp "$R/root/vm-state/ownerships.json" "\$target/var/lib/go-choir/vm-state/ownerships.json"
          ;;
        *vm-paper/data.img*)
          mkdir -p "\$target/var/lib/go-choir/s3-backup/staging/vm-images/vm-paper"
          if [ "\${RESTORE_EMPTY:-0}" = 1 ]; then
            : > "\$target/var/lib/go-choir/s3-backup/staging/vm-images/vm-paper/data.img"
          else
            /bin/cp "$R/root/vm-state/vm-paper/data.img" "\$target/var/lib/go-choir/s3-backup/staging/vm-images/vm-paper/data.img"
          fi
          ;;
      esac
    done
    exit 0
    ;;
esac
exit 1
EOF
  chmod +x "$R/bin/"*
}

run_backup() { # subcommand
  env PATH="$R/bin:$PATH" \
    CHOIR_S3_DATA_ROOT="$R/root" \
    CHOIR_S3_STATE_DIR="$R/root/s3-backup" \
    CHOIR_S3_HOST_TAG="${TEST_HOST:-node-b}" \
    CHOIR_S3_MIN_FREE_GIB="${TEST_MIN_FREE:-0}" \
    CHOIR_S3_MAX_AGE_HOURS="${TEST_MAX_AGE:-36}" \
    CREDENTIALS_DIRECTORY="$R/creds" \
    bash "$BACKUP_SCRIPT" "$@"
}

# ---- B1: plan exclusions & service/0500 VM filtering ------------------
setup_case plan
OUT="$(run_backup plan 2>&1)"; RC=$?
check "B1 plan exits 0 on valid fixture" '[ $RC = 0 ]'
check "B1 plan selects vm-paper only (skips service-probe and 0500 vm-moved)" 'printf "%s\n" "$OUT" | grep -q "vm-paper/data.img" && ! printf "%s\n" "$OUT" | grep -qE "service-probe|vm-moved"'
check "B1 plan excludes file-cas-chunks/computer-paper and keeps computer-moved" 'printf "%s\n" "$OUT" | grep -q "file-cas-chunks/computer-paper" && ! printf "%s\n" "$OUT" | grep -q "file-cas-chunks/computer-moved"'
check "B1 plan excludes secrets/s3-backup, offhost-backup, KEKs, provider keys, raw sqlite, scratch, fts, projection-base" \
  '( for p in "secrets/s3-backup" "secrets/offhost-backup" "key-escrow-kek*" "/var/lib/go-choir/secrets/custom-kek" "/srv/keys/checkpoint-kek" "gateway-provider.env" "codex-auth.json" "mail.db*" "auth.db*" "checkpoint-scratch" "capture-fts" "projection-base"; do printf "%s\n" "$OUT" | grep -qF "$p" || exit 1; done )'
check "B1 plan keeps sealed escrow key and maild/searxng envs" '! printf "%s\n" "$OUT" | awk "/^excluded:/,/^absent:/" | grep -qE "key-escrow-key|maild.env|searxng.env"'

# ---- B2: S5b1 incoherent service records & ownership collision --------
setup_case incoherent
printf '{"vms":{"vm-paper":{"kind":"service","vm_id":"vm-paper","computer_id":"service:paper"}}}' > "$R/root/vm-state/host-ops-state.json"
OUT="$(run_backup plan 2>&1)"; RC=$?
check "B2 incoherent service record fails plan (exit 3) and selects nothing" '[ $RC = 3 ] && printf "%s\n" "$OUT" | grep -q "not coherent" && ! printf "%s\n" "$OUT" | grep -q "vm-paper/data.img"'

setup_case collide
printf '{"ownerships":[{"vm_id":"vm-paper","computer_id":"c1"},{"vm_id":"service-probe","computer_id":"c2"}]}' > "$R/root/vm-state/ownerships.json"
OUT="$(run_backup plan 2>&1)"; RC=$?
check "B2 service/ownerships collision fails plan (exit 3)" '[ $RC = 3 ] && printf "%s\n" "$OUT" | grep -q "both a service"'

# ---- B3: backup happy path, sqlite + ledger, reflink cleanup, status --
setup_case backup
printf '0\n' > "$R/deletions-count"
OUT="$(run_backup backup 2>&1)"; RC=$?
ST="$R/root/s3-backup/status.json"
check "B3 backup exits 0" '[ $RC = 0 ]'
check "B3 backup routes through choir-s3-restic with CREDENTIALS_DIRECTORY and CHOIR_S3_CACHE_DIR" \
  'grep -q "call:backup --host node-b" "$R/log/restic-calls" && grep -q "sec:$R/creds" "$R/log/restic-calls" && grep -q "cache:$R/root/s3-backup/restic-cache" "$R/log/restic-calls"'
check "B3 backup uses cp --reflink=always and cleans staged vm-images on EXIT" \
  'grep -q "reflink:.*vm-paper/data.img" "$R/log/cp-calls" && [ ! -d "$R/root/s3-backup/staging/vm-images" ]'
check "B3 backup staged auth.db, mail.db, manifest.json, and account-deletion-ledger.none before restic ran" \
  'grep -q "auth.db" "$R/log/staged-at-backup" && grep -q "mail.db" "$R/log/staged-at-backup" && grep -q "manifest.json" "$R/log/staged-at-backup" && grep -q "account-deletion-ledger.none" "$R/log/staged-at-backup"'
check "B3 backup excluded file-cas-chunks/computer-paper in restic args" \
  'grep -q -- "--exclude $R/root/platform-artifacts/sha256/file-cas-chunks/computer-paper" "$R/log/restic-calls"'
check "B3 status.json records required fields" \
  '[ "$(jq -r ".last_result" "$ST")" = "ok" ] && [ "$(jq -r ".last_snapshot_id" "$ST")" = "snap12345678" ] && [ "$(jq -r ".host" "$ST")" = "node-b" ] && [ "$(jq -r ".data_added" "$ST")" = "4096" ] && [ "$(jq -c ".imaged_vms" "$ST")" = "[\"vm-paper\"]" ] && [ "$(jq -r ".last_ok_epoch > 0" "$ST")" = "true" ] && [ "$(jq -r ".last_attempt_epoch > 0" "$ST")" = "true" ]'

# Ledger missing while deletions > 0 -> partial (exit 3) and last_ok_epoch preserved, not bumped.
prev_ok="$(jq -r '.last_ok_epoch' "$ST")"
printf '2\n' > "$R/deletions-count"
OUT="$(run_backup backup 2>&1)"; RC=$?
check "B3 missing deletion ledger with deletions>0 returns partial (exit 3)" '[ $RC = 3 ] && [ "$(jq -r ".last_result" "$ST")" = "partial" ] && [ "$(jq -r ".last_ok_epoch" "$ST")" = "$prev_ok" ]'

# Reflink failure -> partial (exit 3), staging cleaned, file-cas-chunks NOT excluded.
setup_case reflink_fail
printf '0\n' > "$R/deletions-count"
OUT="$(FAIL_REFLINK_VM=vm-paper run_backup backup 2>&1)"; RC=$?
check "B3 reflink failure returns partial (exit 3), cleans vm-images, and keeps file-cas-chunks" \
  '[ $RC = 3 ] && [ ! -d "$R/root/s3-backup/staging/vm-images" ] && ! grep -q "file-cas-chunks/computer-paper" "$R/log/restic-calls" && [ "$(jq -r ".last_result" "$R/root/s3-backup/status.json")" = "partial" ] && [ "$(jq -r ".last_ok_epoch // empty" "$R/root/s3-backup/status.json")" = "" ]'

# Site host (Node A): no auth.db, no mail.db, no platform-artifacts, no ownerships.json.
setup_case site_host
rm -rf "$R/root/platform-artifacts" "$R/root/auth" "$R/root/mail" "$R/root/vm-state/ownerships.json"
OUT="$(TEST_HOST=node-a run_backup backup 2>&1)"; RC=$?
check "B3 site host (Node A layout without auth/mail/artifacts) backs up cleanly (exit 0)" \
  '[ $RC = 0 ] && [ "$(jq -r ".host" "$R/root/s3-backup/status.json")" = "node-a" ] && [ "$(jq -r ".last_result" "$R/root/s3-backup/status.json")" = "ok" ]'

# Disk guard (exit 4)
setup_case diskguard
cat > "$R/bin/df" <<'EOF'
#!/usr/bin/env bash
echo "Filesystem 1024-blocks Used Available Capacity Mounted on"
echo "/dev/nvme 100000000 95000000 5242880 95% /var/lib"
EOF
chmod +x "$R/bin/df"
OUT="$(TEST_MIN_FREE=20 run_backup backup 2>&1)"; RC=$?
check "B3 disk guard triggers exit 4 and writes last_result=disk-guard" \
  '[ $RC = 4 ] && [ "$(jq -r ".last_result" "$R/root/s3-backup/status.json")" = "disk-guard" ]'

# ---- B4: verify -------------------------------------------------------
setup_case verify
OUT="$(run_backup verify 2>&1)"; RC=$?
ST="$R/root/s3-backup/status.json"
check "B4 verify runs check --read-data-subset=1% and updates status.json" \
  '[ $RC = 0 ] && grep -q "call:check --read-data-subset=1%" "$R/log/restic-calls" && [ "$(jq -r ".last_verify_result" "$ST")" = "ok" ] && [ "$(jq -r ".last_verify_epoch > 0" "$ST")" = "true" ]'

OUT="$(FAIL_CHECK=1 run_backup verify 2>&1)"; RC=$?
check "B4 verify failure exits 1 and marks last_verify_result=failed" \
  '[ $RC = 1 ] && [ "$(jq -r ".last_verify_result" "$ST")" = "failed" ]'

# ---- B5: freshness ----------------------------------------------------
setup_case fresh
OUT="$(run_backup freshness 2>&1)"; RC=$?
check "B5 freshness fails when status.json is missing" '[ $RC = 1 ]'

mkdir -p "$R/root/s3-backup"
now_ep="$(date -u +%s)"
printf '{"last_ok_epoch":%s,"last_result":"ok","last_verify_result":"ok"}\n' "$now_ep" > "$R/root/s3-backup/status.json"
OUT="$(run_backup freshness 2>&1)"; RC=$?
check "B5 freshness passes when recent and ok" '[ $RC = 0 ]'

stale_ep=$(( now_ep - 37 * 3600 ))
printf '{"last_ok_epoch":%s,"last_result":"ok"}\n' "$stale_ep" > "$R/root/s3-backup/status.json"
OUT="$(run_backup freshness 2>&1)"; RC=$?
check "B5 freshness fails when older than 36h" '[ $RC = 1 ]'

printf '{"last_ok_epoch":%s,"last_result":"partial"}\n' "$now_ep" > "$R/root/s3-backup/status.json"
OUT="$(run_backup freshness 2>&1)"; RC=$?
check "B5 freshness fails when last_result is not ok" '[ $RC = 1 ]'

printf '{"last_ok_epoch":%s,"last_result":"ok","last_verify_result":"failed"}\n' "$now_ep" > "$R/root/s3-backup/status.json"
OUT="$(run_backup freshness 2>&1)"; RC=$?
check "B5 freshness fails when last_verify_result is failed" '[ $RC = 1 ]'

# ---- B6: choir-s3-restore-drill --------------------------------------
setup_case drill
want_sha="$(shasum -a 256 "$R/root/vm-state/vm-paper/data.img" 2>/dev/null | awk '{print $1}' || sha256sum "$R/root/vm-state/vm-paper/data.img" | awk '{print $1}')"
DRILL_WORK="$R/drill-work"
OUT="$(env PATH="$R/bin:$PATH" CHOIR_S3_DRILL_WORKROOT="$R" bash "$DRILL_SCRIPT" --host node-b --computer-id computer-paper --work-dir "$DRILL_WORK" 2>&1)"; RC=$?
check "B6 restore drill resolves --computer-id, passes e2fsck & restic check, emits JSON receipt" \
  '[ $RC = 0 ] && [ "$(printf "%s" "$OUT" | jq -r ".status")" = "ok" ] && [ "$(printf "%s" "$OUT" | jq -r ".vm_id")" = "vm-paper" ] && [ "$(printf "%s" "$OUT" | jq -r ".sha256")" = "$want_sha" ] && [ "$(printf "%s" "$OUT" | jq -r ".repo_check")" = "ok" ] && [ "$(printf "%s" "$OUT" | jq -r ".fs_check")" = "e2fsck journal_only + -fn ok" ]'

OUT="$(env PATH="$R/bin:$PATH" CHOIR_S3_DRILL_WORKROOT="$R" bash "$DRILL_SCRIPT" --vm-id 'vm-*' 2>&1)"; RC=$?
check "B6 restore drill rejects glob metacharacters in --vm-id" '[ $RC = 2 ] && printf "%s" "$OUT" | grep -q "invalid --vm-id"'
check "B6 restore drill cleans up work-dir when --keep is not set" '[ ! -d "$DRILL_WORK" ]'

OUT="$(env PATH="$R/bin:$PATH" CHOIR_S3_DRILL_WORKROOT="$R" bash "$DRILL_SCRIPT" --vm-id vm-paper --snapshot snap1234 --keep 2>&1)"; RC=$?
kept_path="$(printf '%s' "$OUT" | jq -r '.restored_path')"
check "B6 restore drill keeps work-dir when --keep is set" '[ $RC = 0 ] && [ -f "$kept_path" ]'

OUT="$(env PATH="$R/bin:$PATH" FAIL_E2FSCK=1 CHOIR_S3_DRILL_WORKROOT="$R" bash "$DRILL_SCRIPT" --vm-id vm-paper 2>&1)"; RC=$?
check "B6 restore drill fails loudly when e2fsck fails" '[ $RC != 0 ]'

OUT="$(env PATH="$R/bin:$PATH" FAIL_CHECK=1 CHOIR_S3_DRILL_WORKROOT="$R" bash "$DRILL_SCRIPT" --vm-id vm-paper 2>&1)"; RC=$?
check "B6 restore drill fails loudly when choir-s3-restic check fails" '[ $RC != 0 ]'

OUT="$(env PATH="$R/bin:$PATH" RESTORE_EMPTY=1 CHOIR_S3_DRILL_WORKROOT="$R" bash "$DRILL_SCRIPT" --vm-id vm-paper 2>&1)"; RC=$?
check "B6 restore drill fails loudly when restored data.img is empty" '[ $RC != 0 ]'

echo "choir-s3-backup test: $pass passed, $fail failed"
[ "$fail" = 0 ]
