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
# Review round 1 (seat 1 SEND BACK), written before the second change:
#   release_differing_only_in_file_mode_is_installed, ..._in_symlink_target_...
#       a byte-compare called a new release equal and did not install it
#   missing_marker_installs, unreadable_marker_installs   when in doubt, install
#   refusal_is_copied_by_named_fields_only   a token in an unnamed field, or
#       a cookie after a semicolon, reached the record
#   commit_ids_survive_in_a_mismatch_message, ..._in_vmctl_reason   40-character
#       commit ids were blanked out of the text a reader needs
#   no_body_file_still_records_the_computer, an_aborted_subshell_still_records_the_computer
#   exit_trap_removes_the_refresh_temp_files
set -u
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/.." && pwd)"
prog="$repo/.github/scripts/node-b-ci-deploy"
fail=0
pass=0

root="$(cd "$(mktemp -d)" && pwd -P)" # physical path: the store identity is a resolved path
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
awk '/^  release_identity\(\) \{/ {p=1} p {print} p && /^  \}$/ {exit}' "$prog" >"$root/identity-fn.sh"
awk '/^  release_already_installed\(\) \{/ {p=1} p {print} p && /^  \}$/ {exit}' "$prog" >"$root/installed-fn.sh"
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
    [ -n "$out" ] && [ -f "$STUB/body-$user" ] && cp "$STUB/body-$user" "$out"
    [ -n "$fmt" ] && printf '%s' "$code"
    exit 0 ;;
  */internal/vmctl/refresh)
    user=$(printf '%s' "$payload" | jq -r .user_id)
    echo "forced-$user" >>"$STUB/asked"
    [ -n "$out" ] && [ -f "$STUB/forced-body-$user" ] && cp "$STUB/forced-body-$user" "$out"
    [ -n "$fmt" ] && printf '%s' "$(cat "$STUB/forced-code-$user" 2>/dev/null || echo 200)"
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
    echo 'autoputer_runtime_commit=0123456789abcdef0123456789abcdef01234567 choir_internal_auth=() receipt_artifacts={}'
    echo 'deploy_shell_pid=$BASHPID deploy_completed=false'
    echo 'record_receipt_artifact() { :; }'
    echo 'guest_health() { :; }'
    echo 'wait_for_autoputer_commit() { case "$(cat "$STUB/wait-$2" 2>/dev/null || echo ok)" in ok) return 0 ;; fail) return 1 ;; abort) exit 3 ;; esac; }'
    echo 'dump_deploy_service_diagnostics() { echo "diagnostics: $1" >&2; ls "$STUB/tmp" >"$STUB/at-diagnostics"; }'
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
# a long reason (bounded), and credentials planted in fields that are not
# named for display, in headers-shaped text and after a semicolon
long=$(printf 'x%.0s' $(seq 1 1500))
commit40=89abcdef0123456789abcdef0123456789abcdef
d4="$root/record"
new_case "$d4"
add_computer "$d4" ua 200 "$ok_body"
add_computer "$d4" ub 409 "{\"outcome\":\"failed\",\"reason\":\"guest_startup_failed: kind field count mismatch at $commit40 $long\",\"kind\":\"guest_startup_failed\",\"refusal\":{\"authorization\":\"Bearer sekret-token-123\",\"cookie\":\"a=1; session=sekret-cookie-456\"},\"witness\":\"user:sekret-pass-789@host\"}"
add_computer "$d4" uc 200 "$ok_body"
finish_plan "$d4"
run_refresh "$d4"
rec="$d4/failures/7-1.json"
t_record() {
  [ -f "$rec" ] &&
    jq -e '.status == "incomplete" and .refresh.stopped_at == "vm-ub" and (.refresh.refreshed == ["vm-ua"]) and (.refresh.not_asked == ["vm-uc"]) and (.refresh.refusal | contains("kind field count mismatch")) and (.refresh.refusal | length <= 400)' "$rec" >/dev/null &&
    ! grep -q -E 'sekret-(token|cookie|pass)' "$rec"
}
check incomplete_record_names_the_refusal_and_the_two_lists t_record
t_fields() {
  jq -e '.refresh.refusal | contains("outcome=failed") and contains("kind=guest_startup_failed") and (length <= 400)' "$rec" >/dev/null &&
    ! grep -q -E 'sekret-(token|cookie|pass)' "$rec"
}
check refusal_is_copied_by_named_fields_only t_fields
t_vmctl_commit() { jq -e --arg c "$commit40" '.refresh.refusal | contains($c)' "$rec" >/dev/null; }
check commit_ids_survive_in_vmctl_reason t_vmctl_commit

# the script's own mismatch message is written as is, with the commit ids
d5="$root/mismatch"
new_case "$d5"
add_computer "$d5" ua 200 "$ok_body"
add_computer "$d5" ub 200 "$ok_body"
add_computer "$d5" uc 200 "$ok_body"
finish_plan "$d5"
echo fail >"$d5/wait-vm-ub"
run_refresh "$d5"
t_mismatch() {
  [ "$(cat "$d5/status")" != 0 ] &&
    jq -e '.refresh.stopped_at == "vm-ub" and (.refresh.refusal | contains("0123456789abcdef0123456789abcdef01234567")) and (.refresh.not_asked == ["vm-uc"]) and (.refresh.refreshed == ["vm-ua"])' "$d5/failures/7-1.json" >/dev/null
}
check commit_ids_survive_in_a_mismatch_message t_mismatch

# a forced refresh (manual dispatch) that fails with no body at all
d6="$root/nobody"
new_case "$d6"
add_computer "$d6" ua 409 "$deferred_body"
add_computer "$d6" ub 200 "$ok_body"
finish_plan "$d6"
printf 500 >"$d6/forced-code-ua"
run_refresh "$d6" true
t_nobody() {
  [ "$(cat "$d6/status")" != 0 ] && [ "$(tr '\n' ' ' <"$d6/asked")" = "ua forced-ua " ] &&
    jq -e '.refresh.stopped_at == "vm-ua" and (.refresh.refusal | length > 0) and (.refresh.not_asked == ["vm-ub"])' "$d6/failures/7-1.json" >/dev/null
}
check no_body_file_still_records_the_computer t_nobody

# a subshell that dies without going through the refusal note
d7="$root/abort"
new_case "$d7"
add_computer "$d7" ua 200 "$ok_body"
add_computer "$d7" ub 200 "$ok_body"
finish_plan "$d7"
echo abort >"$d7/wait-vm-ua"
run_refresh "$d7"
t_abort() {
  [ "$(cat "$d7/status")" != 0 ] && [ "$(tr '\n' ' ' <"$d7/asked")" = "ua " ] &&
    jq -e '.refresh.stopped_at == "vm-ua" and (.refresh.refusal | contains("no refusal text")) and (.refresh.not_asked == ["vm-ub"])' "$d7/failures/7-1.json" >/dev/null
}
check an_aborted_subshell_still_records_the_computer t_abort

# the EXIT trap, not only the failure block, removes the refresh temp files:
# at the time of the diagnostics they still exist, after the exit none do
t_trap() {
  grep -q 'go-choir-deploy-refresh' "$d4/at-diagnostics" && ! ls "$d4/tmp" | grep -q 'go-choir-deploy-refresh' &&
    grep -q 'go-choir-deploy-refresh' "$d7/at-diagnostics" && ! ls "$d7/tmp" | grep -q 'go-choir-deploy-refresh'
}
check exit_trap_removes_the_refresh_temp_files t_trap

# --- pointer installs ------------------------------------------------------
# Releases live under a fake Nix store inside the test directory, so the
# store-path identity the program compares is the real one in miniature.
pointers() { # pointers <dir> <step>...: run the cut-out installs
  local d="$1"
  shift
  {
    echo 'set -euo pipefail'
    for f in identity-fn installed-fn frontend-fn service-fn; do
      sed -e "s#/var/www/go-choir#$d/www#g" -e "s#/var/lib/go-choir/services#$d/services#g" -e "s#/nix/store#$d/nix/store#g" "$root/$f.sh"
    done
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
  mkdir -p "$d/www/frontend-current" "$d/services/svc/bin" "$d/nix/store"
  printf v0 >"$d/www/frontend-current/index.html"
  printf '#!/bin/sh\n# v0\n' >"$d/services/svc/bin/svc"
  mksrc "$d/nix/store/h1-v1" v1
  mksrc "$d/nix/store/h2-v2" v2
}
both() { # both <src>: the two installs of one release
  echo "install_frontend_pointer $1"
  echo "install_service_pointer_from_src svc $1"
}
fe() { cat "$1/www/$2/index.html"; }
sv() { grep -o 'v[0-9]' "$1/services/$2/bin/svc"; }

p1="$root/ptr-first"
setup_ptr "$p1"
pointers "$p1" "$(both "$p1/nix/store/h1-v1")"
t_first() {
  [ "$(fe "$p1" frontend-current)" = v1 ] && [ "$(fe "$p1" frontend-previous)" = v0 ] &&
    [ "$(sv "$p1" svc)" = v1 ] && [ "$(sv "$p1" svc-previous)" = v0 ]
}
check first_install_still_moves_current_to_previous t_first

p2="$root/ptr-rerun"
setup_ptr "$p2"
pointers "$p2" "$(both "$p2/nix/store/h1-v1")" "$(both "$p2/nix/store/h1-v1")"
t_rerun() {
  [ "$(fe "$p2" frontend-current)" = v1 ] && [ "$(fe "$p2" frontend-previous)" = v0 ] &&
    [ "$(sv "$p2" svc)" = v1 ] && [ "$(sv "$p2" svc-previous)" = v0 ]
}
check rerun_keeps_the_previous_pointers t_rerun

p3="$root/ptr-next"
setup_ptr "$p3"
pointers "$p3" "$(both "$p3/nix/store/h1-v1")" "$(both "$p3/nix/store/h2-v2")"
t_next() { [ "$(fe "$p3" frontend-previous)" = v1 ] && [ "$(sv "$p3" svc-previous)" = v1 ] && [ "$(sv "$p3" svc)" = v2 ]; }
check a_different_release_moves_current_to_previous t_next

# a release that differs from the installed one only in a file mode: installed
p4="$root/ptr-mode"
setup_ptr "$p4"
mksrc "$p4/nix/store/h3-v1-mode" v1
printf same >"$p4/nix/store/h1-v1/conf"
printf same >"$p4/nix/store/h3-v1-mode/conf"
chmod 0644 "$p4/nix/store/h1-v1/conf"
chmod 0600 "$p4/nix/store/h3-v1-mode/conf"
pointers "$p4" "install_service_pointer_from_src svc $p4/nix/store/h1-v1" "install_service_pointer_from_src svc $p4/nix/store/h3-v1-mode"
t_mode() { [ "$(ls -l "$p4/services/svc/conf" | cut -c1-10)" = "-rw-------" ] && [ "$(ls -l "$p4/services/svc-previous/conf" | cut -c1-10)" = "-rw-r--r--" ]; }
check release_differing_only_in_file_mode_is_installed t_mode

# only in a symlink target (same bytes behind both links)
p5="$root/ptr-link"
setup_ptr "$p5"
for r in h1-v1 h4-link; do
  mksrc "$p5/nix/store/$r" v1
done
printf same >"$p5/nix/store/h1-v1/ta"
printf same >"$p5/nix/store/h1-v1/tb"
printf same >"$p5/nix/store/h4-link/ta"
printf same >"$p5/nix/store/h4-link/tb"
ln -s ta "$p5/nix/store/h1-v1/assets/link"
ln -s tb "$p5/nix/store/h4-link/assets/link"
pointers "$p5" "install_frontend_pointer $p5/nix/store/h1-v1" "install_frontend_pointer $p5/nix/store/h4-link"
t_link() { [ "$(readlink "$p5/www/frontend-current/assets/link")" = tb ] && [ "$(readlink "$p5/www/frontend-previous/assets/link")" = ta ]; }
check release_differing_only_in_symlink_target_is_installed t_link

# no marker, an unreadable one, or one naming another release: install
p6="$root/ptr-nomarker"
setup_ptr "$p6"
pointers "$p6" "$(both "$p6/nix/store/h1-v1")" "rm -f $p6/www/frontend-current/.choir-installed-from $p6/services/svc/.choir-installed-from" "echo MARK-GONE" "printf old >$p6/www/frontend-previous/index.html" "$(both "$p6/nix/store/h1-v1")"
t_nomarker() { [ "$(fe "$p6" frontend-previous)" = v1 ] && [ "$(sv "$p6" svc-previous)" = v1 ]; }
check missing_marker_installs t_nomarker

p7="$root/ptr-badmarker"
setup_ptr "$p7"
pointers "$p7" "$(both "$p7/nix/store/h1-v1")" "rm -f $p7/www/frontend-current/.choir-installed-from $p7/services/svc/.choir-installed-from" "mkdir $p7/www/frontend-current/.choir-installed-from $p7/services/svc/.choir-installed-from" "$(both "$p7/nix/store/h1-v1")"
t_badmarker() { [ "$(fe "$p7" frontend-previous)" = v1 ] && [ "$(sv "$p7" svc-previous)" = v1 ]; }
check unreadable_marker_installs t_badmarker

# a source that does not resolve into the store has no identity: install
p8="$root/ptr-nostore"
setup_ptr "$p8"
mksrc "$p8/loose" v1
pointers "$p8" "install_service_pointer_from_src svc $p8/loose" "install_service_pointer_from_src svc $p8/loose"
t_nostore() { [ "$(sv "$p8" svc-previous)" = v1 ]; }
check a_source_outside_the_store_always_installs t_nostore

echo "passed=$pass failed=$fail"
[ "$fail" -eq 0 ]
