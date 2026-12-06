#!/usr/bin/env bash
# Behavioural test for scripts/node-b-cold-move-stuck. It drives the real script
# with a fake curl that answers vmctl's /health and /internal/vmctl/placements, so
# it needs no Linux, no root and no vmctl.
#
#   env -u BASH_ENV bash scripts/test-node-b-cold-move-stuck.sh
#
# Failure modes, written before the script:
#   S1  a stuck move (cold_move_stuck above zero) does not fail the unit, so the
#       host alert sweep never mails it
#   S2  the log lines do not name the computer, its state and its stuck kind
#   S3  a healthy host (count zero) fails, or logs as if something were wrong
#   S4  the unit does not recover to success when the count returns to zero
#   S5  an unreadable health answer fails the unit (a vmctl restart during a deploy
#       must not mail) or passes silently without saying it could not read
#   S6  the nix unit is not a oneshot on a timer, or carries no credential, no
#       timeout and no idle priority, or its script is not the checked-in one
set -u
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/node-b-cold-move-stuck"
nixfile="$here/../nix/choir-home.nix"
fail=0
pass=0
check() {
  if eval "$2"; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1"; echo "  condition: $2"; fi
}

root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin"
cat >"$root/bin/curl" <<'FAKECURL'
#!/usr/bin/env bash
url="${!#}"
case "$url" in
  */health)
    [ -n "${FAKE_HEALTH_FAIL:-}" ] && exit 7
    [ -n "${FAKE_HEALTH_GARBAGE:-}" ] && { echo "<html>not json"; exit 0; }
    echo "{\"status\":\"ok\",\"cold_move_stuck\":${FAKE_STUCK:-0}}" ;;
  */internal/vmctl/cold-moves/stuck)
    [ -n "${FAKE_PLACEMENTS_FAIL:-}" ] && exit 7
    cat <<JSON
{"stuck":[
 {"computer_id":"computer-held","site_id":"node-b","epoch":2,"state":"placed","stuck":"holding@hold"},
 {"computer_id":"computer-rec","site_id":"node-b","epoch":4,"state":"recovering","stuck":"abandoning@restore"},
 {"computer_id":"computer-dead","site_id":"node-b","epoch":3,"state":"moving","target_site_id":"node-a","stuck":""}
]}
JSON
    ;;
  *) exit 22 ;;
esac
FAKECURL
chmod +x "$root/bin/curl"
run() { PATH="$root/bin:$PATH" STATE_DIRECTORY="$root/state" bash "$script" 2>&1; }
mkdir -p "$root/state"

out="$(FAKE_STUCK=0 run)"; rc=$?
check "S3 healthy host passes" "[ $rc -eq 0 ]"
check "S3 healthy host says nothing wrong" "! printf '%s' \"\$out\" | grep -q 'COLD-MOVE-STUCK'"

out="$(FAKE_STUCK=3 run)"; rc=$?
check "S1 a stuck move fails the unit" "[ $rc -ne 0 ]"
check "S2 names the stuck computers and kinds" "printf '%s' \"\$out\" | grep -q 'computer=computer-held' && printf '%s' \"\$out\" | grep -q 'stuck=holding@hold' && printf '%s' \"\$out\" | grep -q 'computer=computer-rec' && printf '%s' \"\$out\" | grep -q 'stuck=abandoning@restore'"
check "S2 names a moving row whose process died" "printf '%s' \"\$out\" | grep -q 'computer=computer-dead'"
check "S2 names only rows that need an operator (not a healthy move in flight)" "! printf '%s' \"\$out\" | grep -q 'computer=computer-mv' && ! printf '%s' \"\$out\" | grep -q 'computer=computer-ok'"
check "S2 says how many" "printf '%s' \"\$out\" | grep -q '3 cold move'"

out="$(FAKE_STUCK=0 run)"; rc=$?
check "S4 recovers to success when the count returns to zero" "[ $rc -eq 0 ]"

out="$(FAKE_HEALTH_FAIL=1 run)"; rc=$?
check "S5 an unreachable vmctl after a good minute keeps the good result" "[ $rc -eq 0 ]"
check "S5 and says vmctl's own unit is what the sweep reports" "printf '%s' \"\$out\" | grep -qi 'unreachable' && printf '%s' \"\$out\" | grep -qi 'own unit'"
out="$(FAKE_STUCK=2 run)"; rc=$?
out="$(FAKE_HEALTH_FAIL=1 run)"; rc=$?
check "S5 an unreachable vmctl after a failed minute stays failed (no flapping across a restart)" "[ $rc -ne 0 ]"
out="$(FAKE_HEALTH_GARBAGE=1 run)"; rc=$?
check "S5 a 200 body that cannot be parsed FAILS the unit" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'cannot parse'"
out="$(FAKE_STUCK=0 run)"; rc=$?
check "S4 and the state returns to success" "[ $rc -eq 0 ]"

out="$(FAKE_STUCK=2 FAKE_PLACEMENTS_FAIL=1 run)"; rc=$?
check "S2 a count without the names still fails and says the names are unreadable" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'names cannot be read'"

check "S6 a oneshot service exists" "grep -q 'systemd.services.go-choir-cold-move-stuck' '$nixfile'"
check "S6 on a timer" "grep -q 'systemd.timers.go-choir-cold-move-stuck' '$nixfile'"
check "S6 reads the checked-in script" "grep -q 'scripts/node-b-cold-move-stuck' '$nixfile'"
unit="$(sed -n '/systemd.services.go-choir-cold-move-stuck/,/^  };/p' "$nixfile")"
check "S6 oneshot" "printf '%s' \"\$unit\" | grep -q 'Type = \"oneshot\"'"
check "S6 state directory" "printf '%s' \"\$unit\" | grep -q 'StateDirectory'"
check "S6 credential" "printf '%s' \"\$unit\" | grep -q 'LoadCredential'"
check "S6 timeout and idle priority" "printf '%s' \"\$unit\" | grep -q 'TimeoutStartSec' && printf '%s' \"\$unit\" | grep -q 'Nice = 19'"

echo "passed $pass, failed $fail"
[ "$fail" -eq 0 ]
