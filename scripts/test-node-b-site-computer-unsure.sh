#!/usr/bin/env bash
# Behavioural test for scripts/node-b-site-computer-unsure. It drives the real script
# with a fake curl that answers vmctl's /health and its unsure list, so
# it needs no Linux, no root and no vmctl.
#
#   env -u BASH_ENV bash scripts/test-node-b-site-computer-unsure.sh
#
# Failure modes, written before the script:
#   S1  an unsure computer (site_computers_unsure above zero) does not fail the unit, so the
#       host alert sweep never mails it
#   S2  the log lines do not name the computer, its site and why
#   S3  a healthy host (count zero) fails, or logs as if something were wrong
#   S4  the unit does not recover to success when the count returns to zero
#   S5  an unreadable health answer fails the unit (a vmctl restart during a deploy
#       must not mail) or passes silently without saying it could not read
#   S6  the nix unit is not a oneshot on a timer, or carries no credential, no
#       timeout and no idle priority, or its script is not the checked-in one
set -u
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/node-b-site-computer-unsure"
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
    echo "{\"status\":\"${FAKE_STATUS:-ok}\",\"site_computers_unsure\":${FAKE_UNSURE:-0}}" ;;
  */internal/vmctl/site-computers/unsure)
    [ -n "${FAKE_PLACEMENTS_FAIL:-}" ] && exit 7
    cat <<JSON
{"unsure":[
 {"computer_id":"computer-cut","site":"node-a","epoch":4,"looks":6,"why":"the site says it cannot tell whether the computer runs"},
 {"computer_id":"computer-mute","site":"node-a","epoch":2,"looks":5,"why":"the site did not answer"}
]}
JSON
    ;;
  *) exit 22 ;;
esac
FAKECURL
chmod +x "$root/bin/curl"
run() { PATH="$root/bin:$PATH" STATE_DIRECTORY="$root/state" bash "$script" 2>&1; }
mkdir -p "$root/state"

out="$(FAKE_UNSURE=0 run)"; rc=$?
check "S3 healthy host passes" "[ $rc -eq 0 ]"
check "S3 healthy host says nothing wrong" "! printf '%s' \"\$out\" | grep -q 'SITE-COMPUTER-UNSURE'"

out="$(FAKE_UNSURE=3 run)"; rc=$?
check "S1 an unsure computer fails the unit" "[ $rc -ne 0 ]"
check "S2 names the computers, their looks and why" "printf '%s' \"\$out\" | grep -q 'computer=computer-cut' && printf '%s' \"\$out\" | grep -q 'looks=6' && printf '%s' \"\$out\" | grep -q 'computer=computer-mute' && printf '%s' \"\$out\" | grep -q 'why=the site did not answer'"
check "S2 says how many" "printf '%s' \"\$out\" | grep -q '3 computer(s)'"

out="$(FAKE_UNSURE=0 run)"; rc=$?
check "S4 recovers to success when the count returns to zero" "[ $rc -eq 0 ]"

out="$(FAKE_HEALTH_FAIL=1 run)"; rc=$?
check "S5 an unreachable vmctl after a good minute keeps the good result" "[ $rc -eq 0 ]"
check "S5 and says vmctl's own unit is what the sweep reports" "printf '%s' \"\$out\" | grep -qi 'unreachable' && printf '%s' \"\$out\" | grep -qi 'own unit'"
out="$(FAKE_UNSURE=2 run)"; rc=$?
out="$(FAKE_HEALTH_FAIL=1 run)"; rc=$?
check "S5 an unreachable vmctl after a failed minute stays failed (no flapping across a restart)" "[ $rc -ne 0 ]"
out="$(FAKE_UNSURE=2 run)"; rc=$?
out="$(FAKE_STATUS=degraded FAKE_UNSURE=0 run)"; rc=$?
check "S5 a degraded vmctl after a failed minute keeps the failed result" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -q 'degraded'"
out="$(FAKE_UNSURE=0 run)"; rc=$?
out="$(FAKE_STATUS=degraded FAKE_UNSURE=3 run)"; rc=$?
check "S5 a degraded vmctl after a good minute keeps the good result" "[ $rc -eq 0 ]"
out="$(FAKE_HEALTH_GARBAGE=1 run)"; rc=$?
check "S5 a 200 body that cannot be parsed FAILS the unit" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'cannot parse'"
out="$(FAKE_UNSURE=0 run)"; rc=$?
check "S4 and the state returns to success" "[ $rc -eq 0 ]"

out="$(FAKE_UNSURE=2 FAKE_PLACEMENTS_FAIL=1 run)"; rc=$?
check "S2 a count without the names still fails and says the names are unreadable" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'names cannot be read'"

check "S6 a oneshot service exists" "grep -q 'systemd.services.go-choir-site-computer-unsure' '$nixfile'"
check "S6 on a timer" "grep -q 'systemd.timers.go-choir-site-computer-unsure' '$nixfile'"
check "S6 reads the checked-in script" "grep -q 'scripts/node-b-site-computer-unsure' '$nixfile'"
unit="$(sed -n '/systemd.services.go-choir-site-computer-unsure/,/^  };/p' "$nixfile")"
check "S6 oneshot" "printf '%s' \"\$unit\" | grep -q 'Type = \"oneshot\"'"
check "S6 state directory is the one the script defaults to and HOME-STATE-LAYOUT names" "printf '%s' \"\$unit\" | grep -q 'StateDirectory = \"go-choir/site-computer-unsure\"' && grep -q 'var/lib/go-choir/site-computer-unsure' '$script'"
check "S6 credential" "printf '%s' \"\$unit\" | grep -q 'LoadCredential'"
check "S6 timeout and idle priority" "printf '%s' \"\$unit\" | grep -q 'TimeoutStartSec' && printf '%s' \"\$unit\" | grep -q 'Nice = 19'"

echo "passed $pass, failed $fail"
[ "$fail" -eq 0 ]
