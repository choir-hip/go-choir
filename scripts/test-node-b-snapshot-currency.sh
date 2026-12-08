#!/usr/bin/env bash
# Behavioural test for scripts/node-b-snapshot-currency. It drives the real script
# with a fake curl that answers corpusd's /health and its snapshot currency list.
#
#   env -u BASH_ENV bash scripts/test-node-b-snapshot-currency.sh
#
# Failure modes, written before the script:
#   N1  a computer past the rebuild's refusal bound (unrecoverable above zero) does
#       not fail the unit, so the host alert sweep never mails it
#   N2  a computer overdue but inside the bound (overdue above zero) does not fail
#   N3  the log lines do not name the computer, its head, its snapshot head, its
#       tail and the snapshot's age (or "none")
#   N4  a healthy host (both zero) fails or logs as if something were wrong
#   N5  the unit does not recover when the counts return to zero
#   N6  an unreachable corpusd fails the unit (a deploy restart would mail) or
#       clears one that was failing; the line must say corpusd's own unit is what
#       the sweep reports
#   N7  a 200 answer without the counts (corpusd leaves them out when its query
#       fails) or one that cannot be parsed passes quietly
#   N8  a count whose list cannot be read passes, or the line does not say the
#       names cannot be read
#   N9  the nix unit is not a oneshot on a timer, or carries no credential, no
#       timeout and no idle priority, or its script is not the checked-in one
set -u
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/node-b-snapshot-currency"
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
    [ -n "${FAKE_HEALTH_HTTP:-}" ] && exit 22
    [ -n "${FAKE_HEALTH_GARBAGE:-}" ] && { echo "<html>not json"; exit 0; }
    [ -n "${FAKE_NO_COUNTS:-}" ] && { echo '{"status":"degraded","service":"corpusd"}'; exit 0; }
    [ -n "${FAKE_ONE_MISSING:-}" ] && { echo '{"status":"ok","snapshots_overdue":0,"snapshots_ahead":0}'; exit 0; }
    echo "{\"status\":\"ok\",\"snapshots_overdue\":${FAKE_OVERDUE:-0},\"snapshots_unrecoverable\":${FAKE_UNRECOVERABLE:-0},\"snapshots_ahead\":${FAKE_AHEAD:-0}}" ;;
  */internal/platform/snapshots/currency)
    [ -n "${FAKE_LIST_FAIL:-}" ] && exit 7
    [ -n "${FAKE_LIST_SHORT:-}" ] && { echo '{"computers":[{"computer_id":"computer-big","head_sequence":1,"snapshot_head_sequence":0,"tail_events":1,"snapshot_age_seconds":null,"unrecoverable":true}]}'; exit 0; }
    cat <<JSON
{"overdue":2,"unrecoverable":1,"computers":[
 {"computer_id":"computer-big","head_sequence":16590893,"snapshot_head_sequence":14492539,"tail_events":2098354,"snapshot_age_seconds":950400,"unrecoverable":true},
 {"computer_id":"computer-late","head_sequence":2000000,"snapshot_head_sequence":1300000,"tail_events":700000,"snapshot_age_seconds":3600,"unrecoverable":false},
 {"computer_id":"computer-none","head_sequence":800000,"snapshot_head_sequence":0,"tail_events":800000,"snapshot_age_seconds":null,"unrecoverable":true},
 {"computer_id":"computer-ahead","head_sequence":1000000,"snapshot_head_sequence":900000,"tail_events":100000,"snapshot_age_seconds":86400,"unrecoverable":false,"ahead":true}
]}
JSON
    ;;
  *) exit 22 ;;
esac
FAKECURL
chmod +x "$root/bin/curl"
run() { PATH="$root/bin:$PATH" STATE_DIRECTORY="$root/state" bash "$script" 2>&1; }
mkdir -p "$root/state"

out="$(FAKE_OVERDUE=0 FAKE_UNRECOVERABLE=0 run)"; rc=$?
check "N4 healthy host passes" "[ $rc -eq 0 ]"
check "N4 healthy host says nothing wrong" "! printf '%s' \"\$out\" | grep -q 'SNAPSHOT-CURRENCY'"

out="$(FAKE_OVERDUE=2 FAKE_UNRECOVERABLE=0 run)"; rc=$?
check "N2 an overdue snapshot fails the unit" "[ $rc -ne 0 ]"
rm -f "$root/state/names"
out="$(FAKE_OVERDUE=3 FAKE_UNRECOVERABLE=1 run)"; rc=$?
check "N1 an unrecoverable computer fails the unit" "[ $rc -ne 0 ]"
check "N1 and says a lost disk would be refused" "printf '%s' \"\$out\" | grep -qi 'refused'"
check "N3 names the computer with head, snapshot head, tail and age" "printf '%s' \"\$out\" | grep -q 'computer=computer-big head=16590893 snapshot_head=14492539 tail=2098354 snapshot_age_days=11 state=unrecoverable'"
check "N3 names an overdue one that is still inside the bound" "printf '%s' \"\$out\" | grep -q 'computer=computer-late .* state=overdue'"
check "N3 says none for a computer with no snapshot" "printf '%s' \"\$out\" | grep -q 'computer=computer-none .* snapshot_age_days=none state=unrecoverable'"
check "N3 says how many" "printf '%s' \"\$out\" | grep -q '3 computer(s) overdue (of which 1 past'"
check "N3 names a root above the head as ahead" "printf '%s' \"\$out\" | grep -q 'computer=computer-ahead .* state=ahead'"

out="$(FAKE_OVERDUE=3 FAKE_UNRECOVERABLE=1 run)"; rc=$?
check "N10 the same set the next minute fails again" "[ $rc -ne 0 ]"
check "N10 and does not name the computers again" "! printf '%s' \"\$out\" | grep -q 'computer=computer-big' && printf '%s' \"\$out\" | grep -q 'same computers'"
out="$(FAKE_AHEAD=1 run)"; rc=$?
check "N11 only a root above the head fails the unit" "[ $rc -ne 0 ]"
out="$(FAKE_OVERDUE=1 FAKE_UNRECOVERABLE=1 FAKE_LIST_SHORT=1 run)"
check "N10 a shorter set is named" "printf '%s' \"\$out\" | grep -q 'computer=computer-big'"
out="$(FAKE_OVERDUE=3 FAKE_UNRECOVERABLE=1 run)"
check "N10 a changed set names them again" "printf '%s' \"\$out\" | grep -q 'computer=computer-big'"
out="$(FAKE_OVERDUE=0 run)"; rc=$?
check "N5 recovers to success when the counts return to zero" "[ $rc -eq 0 ]"

out="$(FAKE_HEALTH_FAIL=1 run)"; rc=$?
check "N6 an unreachable corpusd after a good minute keeps the good result" "[ $rc -eq 0 ]"
check "N6 and says corpusd's own unit is what the sweep reports" "printf '%s' \"\$out\" | grep -qi 'unreachable' && printf '%s' \"\$out\" | grep -qi 'own unit'"
out="$(FAKE_OVERDUE=2 run)"; rc=$?
out="$(FAKE_HEALTH_FAIL=1 run)"; rc=$?
check "N6 an unreachable corpusd after a failed minute stays failed" "[ $rc -ne 0 ]"
out="$(FAKE_HEALTH_HTTP=1 run)"; rc=$?
check "N12 an HTTP error from corpusd FAILS the unit at once (a good last result is not kept)" "[ $rc -ne 0 ]"
out="$(FAKE_OVERDUE=0 run)"
out="$(FAKE_HEALTH_HTTP=1 run)"; rc=$?
check "N12 even after a good minute" "[ $rc -ne 0 ]"
out="$(FAKE_ONE_MISSING=1 run)"; rc=$?
check "N13 one count missing fails and names which" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -q 'snapshots_unrecoverable'"
out="$(FAKE_HEALTH_GARBAGE=1 run)"; rc=$?
check "N7 a 200 body that cannot be parsed FAILS the unit" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'cannot parse'"
out="$(FAKE_NO_COUNTS=1 run)"; rc=$?
check "N7 a 200 body without the counts FAILS the unit" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'cannot parse'"
out="$(FAKE_OVERDUE=0 run)"; rc=$?
check "N5 and the state returns to success" "[ $rc -eq 0 ]"

out="$(FAKE_OVERDUE=2 FAKE_UNRECOVERABLE=1 FAKE_LIST_FAIL=1 run)"; rc=$?
check "N8 a count without the names still fails and says the names are unreadable" "[ $rc -ne 0 ] && printf '%s' \"\$out\" | grep -qi 'names cannot be read'"

check "N9 a oneshot service exists" "grep -q 'systemd.services.go-choir-snapshot-currency' '$nixfile'"
check "N9 on a timer" "grep -q 'systemd.timers.go-choir-snapshot-currency' '$nixfile'"
check "N9 reads the checked-in script" "grep -q 'scripts/node-b-snapshot-currency' '$nixfile'"
unit="$(sed -n '/systemd.services.go-choir-snapshot-currency/,/^  };/p' "$nixfile")"
check "N9 oneshot" "printf '%s' \"\$unit\" | grep -q 'Type = \"oneshot\"'"
check "N9 state directory" "printf '%s' \"\$unit\" | grep -q 'StateDirectory'"
check "N9 credential" "printf '%s' \"\$unit\" | grep -q 'LoadCredential'"
check "N9 timeout and idle priority" "printf '%s' \"\$unit\" | grep -q 'TimeoutStartSec' && printf '%s' \"\$unit\" | grep -q 'Nice = 19'"

echo "passed $pass, failed $fail"
[ "$fail" -eq 0 ]
