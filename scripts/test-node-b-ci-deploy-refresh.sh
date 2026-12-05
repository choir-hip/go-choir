#!/usr/bin/env bash
# Behavioural test for the refresh loop, the pointer installs and the
# incomplete-deploy record of .github/scripts/node-b-ci-deploy. The deploy
# program cannot be run whole (it is root, on the host, over ssh), so this
# cuts the real text of each piece out of it by its markers, points its paths
# into a temporary directory and runs it with a fake curl, git and timeout.
# It touches no host and no network.
#
#   bash scripts/test-node-b-ci-deploy-refresh.sh
#
# Failure list (docs/problems/a-failed-host-deploy-is-never-rolled-back-2026-12-05.md,
# Design A of docs/design/host-deploy-rollback-proposal-2026-12-05.md),
# written before the change:
#   refresh_stops_after_first_failed_outcome   a refused refresh went on to
#       ask the next computer (the paper's) to restart
#   refresh_continues_after_deferred           a busy computer is not a
#       refusal; the loop must go on past it
#   rerun_keeps_the_previous_pointers          a second attempt of the same
#       commit overwrote frontend-previous and <service>-previous with the
#       release being installed
#   first_install_still_moves_current_to_previous
#   incomplete_record_names_the_refusal_and_the_two_lists
#   all_success_path_is_unchanged
set -u
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/.." && pwd)"
prog="$repo/.github/scripts/node-b-ci-deploy"
fail=0
pass=0

root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin"

check() { # check <name> <command...>
  local name="$1"
  shift
  if "$@"; then
    pass=$((pass + 1))
    echo "PASS $name"
  else
    fail=$((fail + 1))
    echo "FAIL $name" >&2
  fi
}

# --- pieces of the real program, cut by their markers ----------------------
# the refresh stage: from its first echo to the `else` that closes its if
awk '/echo "==> Refreshing active interactive computers/ {p=1} p && /^  else$/ {exit} p' "$prog" >"$root/refresh-region.sh"
# the incomplete-deploy record and its trap handler
awk '/^  record_incomplete_deploy\(\) \{/ {p=1} p {print} p && /^  trap on_deploy_exit EXIT/ {exit}' "$prog" >"$root/record.sh"
# the two pointer installs
awk '/^  install_frontend_pointer\(\) \{/ {p=1} p {print} p && /^  \}$/ {exit}' "$prog" >"$root/frontend-fn.sh"
awk '/^  install_service_pointer_from_src\(\) \{/ {p=1} p {print} p && /^  \}$/ {exit}' "$prog" >"$root/service-fn.sh"
for f in refresh-region record frontend-fn service-fn; do
  if [ ! -s "$root/$f.sh" ]; then
    echo "FAIL could not cut $f out of the deploy program" >&2
    exit 1
  fi
done

# --- fakes -----------------------------------------------------------------
cat >"$root/bin/timeout" <<'FAKE_EOF'
#!/usr/bin/env bash
shift
exec "$@"
FAKE_EOF
cat >"$root/bin/git" <<'FAKE_EOF'
#!/usr/bin/env bash
exit 0
FAKE_EOF
# fake curl: the refresh plan on GET, per-user answers on POST, nothing else
cat >"$root/bin/curl" <<'FAKE_EOF'
#!/usr/bin/env bash
out=""; fmt=""; payload=""; url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -w) fmt="$2"; shift 2 ;;
    -d|--data) payload="$2"; shift 2 ;;
    -H|--max-time|--retry|--retry-delay|-X) shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
case "$url" in
  */internal/vmctl/deploy-refresh)
    if [ -z "$payload" ]; then cat "$STUB/plan.json"; exit 0; fi
    user=$(printf '%s' "$payload" | jq -r .user_id)
    echo "$user" >>"$STUB/asked"
    code=$(cat "$STUB/code-$user" 2>/dev/null || echo 200)
    [ -n "$out" ] && cp "$STUB/body-$user" "$out"
    [ -n "$fmt" ] && printf '%s' "$code"
    exit 0 ;;
  */health) exit 22 ;;
  *) [ -n "$out" ] && : >"$out"; [ -n "$fmt" ] && printf '404'; exit 0 ;;
esac
FAKE_EOF
chmod +x "$root/bin/"*

# new_case <dir>: a fresh stub dir. add_computer <dir> <user> <code> <body-json>
new_case() { rm -rf "$1"; mkdir -p "$1/tmp" "$1/failures"; : >"$1/asked"; : >"$1/rows"; }
add_computer() {
  local d="$1" user="$2" code="$3" body="$4"
  printf '%s' "$code" >"$d/code-$user"
  printf '%s' "$body" >"$d/body-$user"
  printf '{"rescue":false,"user_id":"%s","desktop_id":"d","vm_id":"vm-%s","computer_url":"http://127.0.0.1:1/%s","snapshot_kind":"mutable","warmness_class":"w","ring_commit":""}\n' "$user" "$user" "$user" >>"$d/rows"
}
finish_plan() { jq -sc '{skipped:[],ring_waiting:[],candidates:.}' "$1/rows" >"$1/plan.json"; }

# run_refresh <dir> [REFRESH_ACTIVE_COMPUTERS]: runs the cut-out stage under
# the cut-out EXIT trap; leaves the exit status in <dir>/status
run_refresh() {
  local d="$1" forced="${2:-false}"
  {
    echo 'set -euo pipefail'
    echo "export PATH=\"$root/bin:\$PATH\" STUB=\"$d\""
    echo "DEPLOY_COMMIT=cafe1234 DEPLOY_RUN_ID=7 DEPLOY_RUN_ATTEMPT=1 REFRESH_ACTIVE_COMPUTERS=$forced"
    echo 'autoputer_runtime_commit=cafe1234 choir_internal_auth=() receipt_artifacts={}'
    echo 'deploy_shell_pid=$BASHPID deploy_completed=false'
    echo 'record_receipt_artifact() { :; }'
    echo 'guest_health() { :; }'
    echo 'wait_for_autoputer_commit() { :; }'
    echo 'dump_deploy_service_diagnostics() { echo "diagnostics: $1" >&2; }'
    sed -e "s#/var/lib/go-choir/deploy-failures#$d/failures#g" -e 's#/var/lib/go-choir/deploy-receipt.json#/nonexistent#g' "$root/record.sh"
    sed -e "s#/tmp/#$d/tmp/#g" "$root/refresh-region.sh"
    echo 'deploy_completed=true'
    echo 'echo REGION-COMPLETE'
  } >"$d/harness.sh"
  bash "$d/harness.sh" >"$d/out" 2>"$d/err"
  echo $? >"$d/status"
}

REFUSAL='{"outcome":"failed","reason":"computer recovery blocked (guest_startup_failed): receipt: kind field count mismatch"}'
ok_body='{"outcome":"refreshed"}'
deferred_body='{"outcome":"deferred","reason":"guest busy"}'

# --- refresh loop ----------------------------------------------------------
d="$root/stop"
new_case "$d"
add_computer "$d" ua 200 "$ok_body"
add_computer "$d" ub 409 "$REFUSAL"
add_computer "$d" uc 200 "$ok_body"
finish_plan "$d"
run_refresh "$d"
t_stop() { [ "$(cat "$d/status")" != 0 ] && [ "$(tr '\n' ' ' <"$d/asked")" = "ua ub " ]; }
check refresh_stops_after_first_failed_outcome t_stop

d2="$root/defer"
new_case "$d2"
add_computer "$d2" ua 200 "$deferred_body"
add_computer "$d2" ub 200 "$ok_body"
finish_plan "$d2"
run_refresh "$d2"
t_defer() { [ "$(cat "$d2/status")" = 0 ] && [ "$(tr '\n' ' ' <"$d2/asked")" = "ua ub " ] && grep -q 'deferred=1' "$d2/out"; }
check refresh_continues_after_deferred t_defer

d3="$root/ok"
new_case "$d3"
add_computer "$d3" ua 200 "$ok_body"
add_computer "$d3" ub 200 "$ok_body"
add_computer "$d3" uc 200 "$ok_body"
finish_plan "$d3"
run_refresh "$d3"
t_ok() {
  [ "$(cat "$d3/status")" = 0 ] && [ "$(tr '\n' ' ' <"$d3/asked")" = "ua ub uc " ] &&
    grep -q 'refreshed=3 already_current=0 deferred=0' "$d3/out" && grep -q REGION-COMPLETE "$d3/out" &&
    [ -z "$(ls "$d3/failures")" ]
}
check all_success_path_is_unchanged t_ok

# --- the incomplete record -------------------------------------------------
# a long refusal carrying a credential-shaped string: bounded and redacted
long=$(printf 'x%.0s' $(seq 1 1500))
d4="$root/record"
new_case "$d4"
add_computer "$d4" ua 200 "$ok_body"
add_computer "$d4" ub 409 "{\"outcome\":\"failed\",\"reason\":\"guest_startup_failed: kind field count mismatch Authorization: Bearer sekret-token-123 $long\"}"
add_computer "$d4" uc 200 "$ok_body"
finish_plan "$d4"
run_refresh "$d4"
rec="$d4/failures/7-1.json"
t_record() {
  [ -f "$rec" ] &&
    jq -e '.status == "incomplete" and .refresh.stopped_at == "vm-ub" and (.refresh.refreshed == ["vm-ua"]) and (.refresh.not_asked == ["vm-uc"]) and (.refresh.refusal | contains("kind field count mismatch")) and (.refresh.refusal | length <= 400)' "$rec" >/dev/null &&
    ! grep -q 'sekret-token-123' "$rec"
}
check incomplete_record_names_the_refusal_and_the_two_lists t_record

# --- pointer installs ------------------------------------------------------
pointers() { # pointers <dir> <step>...: run the cut-out installs
  local d="$1"
  shift
  {
    echo 'set -euo pipefail'
    sed "s#/var/www/go-choir#$d/www#g" "$root/frontend-fn.sh"
    sed "s#/var/lib/go-choir/services#$d/services#g" "$root/service-fn.sh"
    printf '%s\n' "$@"
  } >"$d/ptr.sh"
  bash "$d/ptr.sh" >"$d/ptr.out" 2>&1
}
mksrc() { # mksrc <dir> <label>: a frontend and a service package
  mkdir -p "$1/bin" "$1/assets"
  printf '%s' "$2" >"$1/index.html"
  printf '#!/bin/sh\n# %s\n' "$2" >"$1/bin/svc"
  chmod +x "$1/bin/svc"
}
setup_ptr() {
  local d="$1"
  rm -rf "$d"
  mkdir -p "$d/www/frontend-current" "$d/services/svc/bin"
  printf v0 >"$d/www/frontend-current/index.html"
  printf '#!/bin/sh\n# v0\n' >"$d/services/svc/bin/svc"
  mksrc "$d/v1" v1
  mksrc "$d/v2" v2
}
both() { # both <src>: the two installs of one release
  echo "install_frontend_pointer $1"
  echo "install_service_pointer_from_src svc $1"
}
fe() { cat "$1/www/$2/index.html"; }
sv() { grep -o 'v[0-9]' "$1/services/$2/bin/svc"; }

p1="$root/ptr-first"
setup_ptr "$p1"
pointers "$p1" "$(both "$p1/v1")"
t_first() {
  [ "$(fe "$p1" frontend-current)" = v1 ] && [ "$(fe "$p1" frontend-previous)" = v0 ] &&
    [ "$(sv "$p1" svc)" = v1 ] && [ "$(sv "$p1" svc-previous)" = v0 ]
}
check first_install_still_moves_current_to_previous t_first

p2="$root/ptr-rerun"
setup_ptr "$p2"
pointers "$p2" "$(both "$p2/v1")" "$(both "$p2/v1")"
t_rerun() {
  [ "$(fe "$p2" frontend-current)" = v1 ] && [ "$(fe "$p2" frontend-previous)" = v0 ] &&
    [ "$(sv "$p2" svc)" = v1 ] && [ "$(sv "$p2" svc-previous)" = v0 ]
}
check rerun_keeps_the_previous_pointers t_rerun

p3="$root/ptr-next"
setup_ptr "$p3"
pointers "$p3" "$(both "$p3/v1")" "$(both "$p3/v2")"
t_next() { [ "$(fe "$p3" frontend-previous)" = v1 ] && [ "$(sv "$p3" svc-previous)" = v1 ] && [ "$(sv "$p3" svc)" = v2 ]; }
check a_different_release_moves_current_to_previous t_next

echo "passed=$pass failed=$fail"
[ "$fail" -eq 0 ]
