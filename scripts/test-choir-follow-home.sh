#!/usr/bin/env bash
# Tests for scripts/choir-follow-home and scripts/choir-follow-command (station B3).
# The system's tools are fakes on PATH, so the test proves what the programs do
# with their answers. Each case names the change that makes it fail.
#
# Failure list, written before the programs (review 1 added 13 to 24):
#   1  the freeze file exists and the follow still builds or switches
#   2  a freeze refusal does not name the file; a dangling link is read as absent
#   3  a freeze path whose parent is not a directory, or is missing, is read as
#      "not frozen" (it must refuse, saying it cannot tell)
#   4  02:25 to 03:05 UTC is not status 75 with the window text; 02:24 and 03:06
#      are refused; the text says "not between" while refusing inside
#   5  an argument is accepted
#   6  an unreadable commit (no header, a short sha, no answer) switches anyway
#   7  a failed or timed-out build is not 75, or changes the profile
#   8  "already" is said when the record names the commit but not the running
#      system (a rollback), or when there is no record
#   9  a different system does not set the profile, switch, restart, wait and
#      check, in that order, record last, and print "(switched)"
#  10  a failed switch does not set the profile back to the RUNNING system (not
#      the profile's), switch back, restart and report
#  11  a build output outside the store, with a space, or without
#      bin/switch-to-configuration is accepted
#  12  a missing home address, build program, unit list or record path is not a
#      refusal naming it
#  13  a kill/failure between the switch and the restart reads as "already"
#      forever: the next run, with the running system equal to the build and no
#      record, must restart the controller and check it before it records
#  14  a controller that does not come up in the wait does not send a switched
#      host back; a controller that restarts but the running system is not the
#      build is not sent back
#  15  a failed restart after a switch is not sent back
#  16  the build is not bounded by `timeout`, or its out-link is not made by the
#      build program (no GC root)
#  17  a nix-env --set failure changes anything or exits other than 75
#  18  the forced command accepts any word but `follow`, or passes an argument to
#      systemctl, or returns systemctl's status instead of the unit's
#  19  (review 2) "controller up" is one sample of is-active: the controller must
#      answer its health route, run a binary of the build's closure, and be the
#      same process (MainPID) 10 s later; a crash loop, a health route that does
#      not answer, or the old binary after a restart sends a switched host back
#  20  a failed record write prints "result" or exits 0, or rolls back a good system
#  21  a freeze set during the build does not stop the switch (status 2, nothing
#      changed)
#  23  (review 3) the follow's crash states: ONE verified record and ONE intent; every
#      state of the table in scripts/choir-follow-home (profile, running, verified,
#      intent) goes to the verified system, never forward, with the freeze checked
#      before every activation, back included; no record + an intent refuses;
#      a first run verifies the running system before recording it
#  22  the journal reader takes an argument, or does not read by the unit's
#      InvocationID
#  26  (CI run 51933020984) closure membership under pipefail: a large closure
#      matching early (or late) fails, a near match (prefix, suffix, binary
#      path, spaces, slash, empty) is accepted, or a failed nix-store query
#      that still printed a matching line is accepted
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
journal="$here/choir-follow-journal"
prog="$here/choir-follow-home"
cmd="$here/choir-follow-command"
tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
fail() { echo "test-choir-follow-home: FAIL: $*" >&2; exit 1; }

store="$tmp/store/"
mkdir -p "$tmp/bin" "$store" "$tmp/role" "$tmp/proc" "${store}ctl-old/bin" "${store}ctl-new/bin"
: >"${store}ctl-old/bin/vmctl"; : >"${store}ctl-new/bin/vmctl"
sha=0123456789abcdef0123456789abcdef01234567

mksys() {
  mkdir -p "$store$1/bin"
  printf '#!/usr/bin/env bash\necho "switch %s" >>"%s/log"\nif [ -e "%s/freeze-on-switch-%s" ]; then : >"%s/role/freeze"; fi\nif [ -e "%s/fail-switch-%s" ]; then exit 1; fi\nif [ -e "%s/switch-lands-on-%s" ]; then :; else ln -sfn "%s%s" "%s/current"; fi\n' \
    "$1" "$tmp" "$tmp" "$1" "$tmp" "$tmp" "$1" "$tmp" "$1" "$store" "$1" "$tmp" >"$store$1/bin/switch-to-configuration"
  chmod +x "$store$1/bin/switch-to-configuration"
}
mksys old; mksys new

cat >"$tmp/bin/curl" <<E
#!/usr/bin/env bash
case " \$* " in *" -fsS --max-time 3 "*)   # the controller's health route
  [ ! -e "$tmp/health-down" ] && { [ ! -e "$tmp/health-down-after-new" ] || [ ! "\$(readlink "$tmp/current")" = "${store}new" ]; }; exit \$? ;;
esac
[ -e "$tmp/no-answer" ] && exit 22
[ -e "$tmp/no-header" ] && { printf 'HTTP/2 200\r\n\r\n'; exit 0; }
printf 'HTTP/2 200\r\nX-Choir-Build-Commit: %s\r\n\r\n' "\$(cat "$tmp/home-commit")"
E
cat >"$tmp/bin/nix-env" <<E
#!/usr/bin/env bash
echo "profile \$4" >>"$tmp/log"
[ ! -e "$tmp/profile-fails" ] || exit 1
ln -sfn "\$4" "\$2"
E
cat >"$tmp/bin/systemctl" <<E
#!/usr/bin/env bash
case "\$1" in
  restart)
    echo "restart \$2" >>"$tmp/log"; [ ! -e "$tmp/restart-fails" ] || exit 1
    # the controller comes up running the binary of whatever system is current
    n=\$(( \$(cat "$tmp/mainpid" 2>/dev/null || echo 4000) + 1 )); echo \$n >"$tmp/mainpid"
    mkdir -p "$tmp/proc/\$n"; name=\$(basename "\$(readlink "$tmp/current")")
    ln -sfn "${store}ctl-\$name/bin/vmctl" "$tmp/proc/\$n/exe"
    [ ! -e "$tmp/stale-binary" ] || ln -sfn "${store}ctl-old/bin/vmctl" "$tmp/proc/\$n/exe" ;;
  is-active) { [ ! -e "$tmp/ctl-down-on-back" ] || ! grep -q "switch new" "$tmp/log" || [ ! "\$(readlink "$tmp/current")" = "${store}old" ]; } && [ ! -e "$tmp/ctl-down" ] && { [ ! -e "$tmp/ctl-down-after-new" ] || [ ! "\$(readlink "$tmp/current")" = "${store}new" ]; } ;;
  start) echo "start \$2" >>"$tmp/log"; exit "\$(cat "$tmp/start-rc" 2>/dev/null || echo 0)" ;;
  show) case "\$3" in MainPID) cat "$tmp/mainpid" 2>/dev/null || echo 0 ;; InvocationID) cat "$tmp/invocation" 2>/dev/null || true ;; *) cat "$tmp/unit-status" 2>/dev/null || true ;; esac ;;
esac
E
cat >"$tmp/bin/sleep" <<E
#!/usr/bin/env bash
# a crash loop: the controller of the NEW system dies and systemd restarts it during a wait
if [ -e "$tmp/crash-on-sleep-new" ] && [ "\$(readlink "$tmp/current")" = "${store}new" ]; then echo \$(( \$(cat "$tmp/mainpid") + 1 )) >"$tmp/mainpid"; fi
exit 0
E
cat >"$tmp/bin/nix-store" <<E
#!/usr/bin/env bash
# nix-store --query --requisites SYSTEM
cat "$tmp/closure-\$(basename "\$3")"
[ ! -e "$tmp/nix-store-fails" ] || exit 1
E
cat >"$tmp/bin/timeout" <<E
#!/usr/bin/env bash
echo "timeout \$1" >>"$tmp/log"
[ ! -e "$tmp/timeout-fires" ] || exit 124
shift; exec "\$@"
E
# the build program: <commit> <out-link>; it makes the out-link (the GC root)
cat >"$tmp/build" <<E
#!/usr/bin/env bash
echo "build \$1 \$2" >>"$tmp/log"
[ ! -e "$tmp/build-fails" ] || exit 1
[ ! -e "$tmp/freeze-during-build" ] || : >"$tmp/role/freeze"
ln -sfn "\$(cat "$tmp/build-out")" "\$2"
E
cat >"$tmp/bin/sudo" <<E
#!/usr/bin/env bash
shift; exec "\$@"
E
cat >"$tmp/bin/journalctl" <<E
#!/usr/bin/env bash
echo "journalctl \$*" >>"$tmp/log"
cat "$tmp/journal" 2>/dev/null || true
E
cat >"$tmp/journal-reader" <<E
#!/usr/bin/env bash
cat "$tmp/journal" 2>/dev/null || true
E
chmod +x "$tmp/bin/"* "$tmp/build" "$tmp/journal-reader"

reset() {
  rm -rf "$tmp/log" "$tmp/role/freeze" "$tmp/no-answer" "$tmp/no-header" "$tmp/build-fails" "$tmp/profile-fails" \
    "$tmp/restart-fails" "$tmp/ctl-down" "$tmp/ctl-down-after-new" "$tmp/timeout-fires" "$tmp/state" "$tmp/state.intent" "$tmp/state.intent.next" "$tmp/state.next" "$tmp/ctl-down-on-back" "$tmp/outlink" "$tmp"/fail-switch-* "$tmp"/switch-lands-on-* \
    "$tmp/start-rc" "$tmp/unit-status" "$tmp/journal" "$tmp/health-down" "$tmp/health-down-after-new" "$tmp/stale-binary" "$tmp/crash-on-sleep-new" "$tmp/freeze-during-build" "$tmp/mainpid" "$tmp/invocation" "$tmp/nix-store-fails"
  rm -rf "$tmp/proc" "$tmp"/freeze-on-switch-*; mkdir -p "$tmp/proc"
  printf "%s\n%s\n" "${store}ctl-old" "${store}old" >"$tmp/closure-old"; printf "%s\n%s\n" "${store}ctl-new" "${store}new" >"$tmp/closure-new"
  : >"$tmp/log"
  echo "$sha" >"$tmp/home-commit"
  echo "${store}new" >"$tmp/build-out"
  ln -sfn "${store}old" "$tmp/profile"
  ln -sfn "${store}old" "$tmp/current"
}
# run <hhmm> <args...>: sets out and status
run() {
  local hhmm=$1; shift
  status=0
  out=$(PATH="$tmp/bin:$PATH" CHOIR_FOLLOW_TEST_FREEZE="${FREEZE-$tmp/role/freeze}" \
    CHOIR_FOLLOW_TEST_PROFILE="$tmp/profile" CHOIR_FOLLOW_TEST_CURRENT="$tmp/current" CHOIR_FOLLOW_TEST_STORE="$store" \
    CHOIR_FOLLOW_TEST_OUTLINK="$tmp/outlink" CHOIR_FOLLOW_TEST_UP_WAIT=2 CHOIR_FOLLOW_TEST_STABLE_WAIT=1 CHOIR_FOLLOW_TEST_PROC="$tmp/proc" CHOIR_FOLLOW_HEALTH_URL=http://10.66.0.2:8093/health CHOIR_FOLLOW_TEST_BUILD_TIMEOUT=14m \
    CHOIR_FOLLOW_TEST_HHMM="$hhmm" CHOIR_FOLLOW_HOME_URL="${URL-https://home.example}" CHOIR_FOLLOW_BUILD="${BUILD-$tmp/build}" \
    CHOIR_FOLLOW_RESTART="${UNITS-unit-a.service unit-b.service}" CHOIR_FOLLOW_STATE="${STATE-$tmp/state}" "$prog" --test "$@" 2>&1) || status=$?
}
nolog() { ! grep -q "$1" "$tmp/log" || fail "$2 (log: $(tr '\n' ';' <"$tmp/log"))"; }
inlog() { grep -q "$1" "$tmp/log" || fail "$2 (log: $(tr '\n' ';' <"$tmp/log"))"; }
want() { [ "$status" = "$1" ] || fail "$2: status $status, want $1 ($out)"; }
same() { [ "$(readlink -f "$1")" = "$(readlink -f "$2")" ]; }
# order: line numbers of patterns in the log must increase
order() {
  local prev=0 n p
  for p in "$@"; do
    n=$(grep -n "$p" "$tmp/log" | head -1 | cut -d: -f1 || true)
    [ -n "$n" ] && [ "$n" -gt "$prev" ] || fail "order: '$p' is not after the one before it (log: $(tr '\n' ';' <"$tmp/log"))"
    prev=$n
  done
}

# 9: the happy path, in order, record last
reset; run 1200
want 0 "9 a different system switches"
grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "9 result line: $out"
order "timeout 14m" "build $sha" "profile ${store}new" "switch new"
sed -n '/switch new/,$p' "$tmp/log" | grep -q "restart unit-a.service" || fail "9 no restart after the switch"
grep -q "restart unit-b.service" "$tmp/log" || fail "9 second unit not restarted"
[ "$(cat "$tmp/state")" = "$sha ${store}new" ] || fail "9 record: $(cat "$tmp/state")"
[ ! -e "$tmp/state.intent" ] || fail "9 the intent was not removed with the record"
same "$tmp/outlink" "${store}new" || fail "16 the build program's out-link is not where the follow asked"

# 8: already only for commit AND running system
reset; echo "$sha ${store}old" >"$tmp/state"; run 1200
want 0 "8 already"; grep -qx "follow-home: result on $sha (already)" <<<"$out" || fail "8 result: $out"
nolog "build\|switch\|profile\|restart" "8 an 'already' host changed something"
reset; echo "$sha ${store}new" >"$tmp/state"; "$tmp/bin/systemctl" restart unit-a.service; : >"$tmp/log"; run 1200   # the host runs another system than the record names, profile agreeing: an operator's rollback, never reverted
want 0 "8 an operator's system is adopted, not reverted"; grep -q "an operator's switch" <<<"$out" || fail "8 text: $out"
nolog "switch new.*switch old" "8"; grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "8 the follow did not continue from the operator's system: $out"
reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"; run 1200
grep -q "(switched)" <<<"$out" || fail "8 another commit's record was taken as this one"

# 13: killed between switch and restart: running == build, no record
reset; ln -sfn "${store}new" "$tmp/current"; ln -sfn "${store}new" "$tmp/profile"; run 1200
want 0 "13 running system equals the build, no record"
grep -qx "follow-home: result on $sha (restarted)" <<<"$out" || fail "13 result: $out"
inlog "restart unit-a.service" "13 did not restart the controller"; nolog "switch\|profile" "13 switched when the system was already the build"
[ "$(cat "$tmp/state")" = "$sha ${store}new" ] || fail "13 record not written"
reset; ln -sfn "${store}new" "$tmp/current"; ln -sfn "${store}new" "$tmp/profile"; : >"$tmp/restart-fails"; run 1200
want 1 "13 a failed restart on the same system"; { [ ! -e "$tmp/state" ] || ! grep -q "$sha" "$tmp/state"; } || fail "13 recorded after a failed restart"
nolog "switch" "13 went back (switched) though nothing was switched"
reset; ln -sfn "${store}new" "$tmp/current"; ln -sfn "${store}new" "$tmp/profile"; : >"$tmp/ctl-down"; run 1200
want 1 "13 a controller that does not come up"; { [ ! -e "$tmp/state" ] || ! grep -q "$sha" "$tmp/state"; } || fail "13 recorded with the controller down"

# 1, 2
reset; : >"$tmp/role/freeze"; run 1200
want 2 "1 freeze"; grep -q "$tmp/role/freeze" <<<"$out" || fail "2 refusal does not name the file: $out"
nolog "build\|switch\|profile\|start" "1 the freeze did not stop the follow"
reset; ln -s /nonexistent "$tmp/role/freeze"; run 1200; want 2 "2 a dangling freeze link still refuses"; rm -f "$tmp/role/freeze"
# 3
reset; : >"$tmp/notdir"; FREEZE="$tmp/notdir/freeze" run 1200; want 2 "3 parent is not a directory"
grep -q "cannot tell" <<<"$out" || fail "3 text: $out"
reset; FREEZE="$tmp/nowhere/freeze" run 1200; want 2 "3 parent is missing"
nolog "build" "3 built though the freeze could not be read"

# 5
reset; run 1200 extra; want 2 "5 an argument"; nolog "build" "5 an argument reached the build"

# 4
for t in 0225 0230 0305; do reset; run "$t"; want 75 "4 at $t"; grep -q "inside the nightly window 02:25 to 03:05 UTC" <<<"$out" || fail "4 text at $t: $out"; done
grep -q "not between" <<<"$out" && fail "4 the text says the opposite of the condition"
for t in 0224 0306 0000 2359; do reset; run "$t"; want 0 "4 at $t"; done
reset; run 12x0; want 75 "4 a clock that is not HHMM"

# 6
reset; : >"$tmp/no-header"; run 1200; want 75 "6 no header"
reset; echo 0123abc >"$tmp/home-commit"; run 1200; want 75 "6 short sha"
reset; : >"$tmp/no-answer"; run 1200; want 75 "6 no answer"
nolog "build\|switch" "6 an unreadable commit built or switched"

# 7, 16
reset; : >"$tmp/build-fails"; run 1200; want 75 "7 build fails"; nolog "profile\|switch" "7 a failed build changed the profile"
same "$tmp/profile" "${store}old" || fail "7 profile moved"
reset; : >"$tmp/timeout-fires"; run 1200; want 75 "16 a build over its time"; nolog "build $sha" "16 the build ran past the timeout fake"; nolog "profile\|switch" "16 a timed-out build changed the profile"
grep -q "took over 14m" <<<"$out" || fail "16 text: $out"

# 11
reset; echo "/etc/passwd" >"$tmp/build-out"; run 1200; want 75 "11 outside the store"; nolog "switch\|profile" "11 switched to a path outside the store"
reset; mkdir -p "${store}no switch"; echo "${store}no switch" >"$tmp/build-out"; run 1200; want 75 "11 a path with a space"
reset; mkdir -p "${store}bare"; echo "${store}bare" >"$tmp/build-out"; run 1200; want 75 "11 no switch-to-configuration"; nolog "profile" "11 the profile moved before the check"

# 17
reset; : >"$tmp/profile-fails"; run 1200; want 75 "17 nix-env --set fails"; nolog "switch" "17 switched after the profile failed"

# 10: a failed switch goes back to the RUNNING system, not the profile's
reset; : >"$tmp/fail-switch-new"
run 1200
want 1 "10 failed switch"
same "$tmp/profile" "${store}old" || fail "10 profile not set back to the running system (it is $(readlink "$tmp/profile"))"
inlog "switch old" "10 did not switch back"
inlog "restart unit-a.service" "10 did not restart the controller on the previous system"
grep -q "back on the verified system, controller up" <<<"$out" || fail "10 does not report the controller: $out"
grep -q "(switched)" <<<"$out" && fail "10 printed a result line"; { [ ! -e "$tmp/state" ] || ! grep -q "$sha" "$tmp/state"; } || fail "10 recorded"
reset; : >"$tmp/fail-switch-new"; : >"$tmp/ctl-down-on-back"; run 1200
want 1 "10 back with the controller down"; grep -q "CONTROLLER NOT UP" <<<"$out" || fail "10 does not say the controller is down: $out"
[ -e "$tmp/state.intent" ] || fail "10 the intent was dropped though the verified system's controller is down"
# the freeze appears while the failed switch is going back: refused, intent stays, nothing touched
reset; : >"$tmp/fail-switch-new"; : >"$tmp/freeze-on-switch-new"; run 1200
want 2 "10 a freeze set during the move back"; [ -e "$tmp/state.intent" ] || fail "10 the intent was dropped by a refused move back"
grep -q "before an activation" <<<"$out" || fail "10 text: $out"

# 14, 15: after a successful switch
reset; : >"$tmp/ctl-down-after-new"; run 1200
want 1 "14 the controller does not come up on the new system"
same "$tmp/profile" "${store}old" || fail "14 not sent back"; inlog "switch old" "14 did not switch back"; { [ ! -e "$tmp/state" ] || ! grep -q "$sha" "$tmp/state"; } || fail "14 recorded"
reset; : >"$tmp/switch-lands-on-new"; run 1200   # the switch "succeeds" but the running system is not the build
want 1 "14 the running system is not the build"; inlog "switch old" "14 not sent back when the running system is not the build"
reset; : >"$tmp/restart-fails"; run 1200
want 1 "15 a failed restart after a switch"; same "$tmp/profile" "${store}old" || fail "15 not sent back"

# 19: the controller check is a real one
reset; : >"$tmp/health-down-after-new"; run 1200
want 1 "19 the health route does not answer on the new system"; same "$tmp/profile" "${store}old" || fail "19 not sent back"; inlog "switch old" "19 did not switch back"
reset; : >"$tmp/crash-on-sleep-new"; run 1200
want 1 "19 a crash loop (the process changes during the stable wait)"; same "$tmp/profile" "${store}old" || fail "19 not sent back after a crash loop"; { [ ! -e "$tmp/state" ] || ! grep -q "$sha" "$tmp/state"; } || fail "19 recorded a crash loop"
grep -q "back on the verified system, controller up" <<<"$out" || fail "19 the verified system's controller was not checked up: $out"
reset; : >"$tmp/stale-binary"; run 1200
want 1 "19 the old binary still runs after the restart"; same "$tmp/profile" "${store}old" || fail "19 not sent back for the old binary"
reset; printf '%s\n' "${store}new" >"$tmp/closure-new"; run 1200   # the new closure lacks the controller binary that runs
want 1 "19 a binary outside the build's closure"
reset; run 1200; want 0 "19 control: the good path still passes"

# 20: a failed record write
reset; STATE="$tmp/notdir/state" run 1200   # no record can be made: the first run refuses
want 1 "20 no record can be written (first run)"; grep -q "could not be written" <<<"$out" || fail "20 text: $out"; nolog "switch\|profile" "20 switched with no record"
mkdir -p "$tmp/s20"
reset; rm -rf "$tmp/s20"; mkdir -p "$tmp/s20/state.next"; echo "- ${store}old" >"$tmp/s20/state"; STATE="$tmp/s20/state" run 1200   # state.next is a directory: the write after the switch fails
want 1 "20 a failed record write after a switch"
if grep -q "result on" <<<"$out"; then fail "20 printed a result: $out"; fi
grep -q "could not be written" <<<"$out" || fail "20 text: $out"
same "$tmp/profile" "${store}new" || fail "20 rolled back a good system"; nolog "switch old" "20 switched back a good system"
[ -e "$tmp/s20/state.intent" ] || fail "20 the intent was dropped though no record verifies the system"
# the next run goes to the last verified system (never forward), then does it again
rmdir "$tmp/s20/state.next"; STATE="$tmp/s20/state" run 1200; want 0 "20 the next run"
grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "20 next run: $out"
[ "$(cat "$tmp/s20/state")" = "$sha ${store}new" ] && [ ! -e "$tmp/s20/state.intent" ] || fail "20 next run left the record or the intent wrong"
reset; STATE="$tmp/newdir/deeper/state" run 1200
want 0 "20 a missing record parent is made"; [ -s "$tmp/newdir/deeper/state" ] || fail "20 no record in the made parent"; rm -rf "$tmp/newdir"

# 21: a freeze set during the build
reset; : >"$tmp/freeze-during-build"; run 1200
want 2 "21 freeze set during the build"; grep -q "nothing changed" <<<"$out" || fail "21 text: $out"
nolog "profile\|switch" "21 changed something after the freeze"; same "$tmp/profile" "${store}old" || fail "21 profile moved"

# 22: the journal reader
reset; echo 0123456789abcdef0123456789abcdef >"$tmp/invocation"; printf 'follow-home: a\nnoise\n' >"$tmp/journal"
jenv() { PATH="$tmp/bin:$PATH" CHOIR_FOLLOW_UNIT=choir-follow-home.service CHOIR_FOLLOW_SYSTEMCTL="$tmp/bin/systemctl" CHOIR_FOLLOW_JOURNALCTL="$tmp/bin/journalctl" "$journal" "$@" 2>&1; }
status=0; out=$(jenv x) || status=$?; [ "$status" = 2 ] || fail "22 an argument was accepted"
nolog journalctl "22 an argument reached journalctl"
status=0; out=$(jenv) || status=$?; [ "$status" = 0 ] && [ "$out" = "follow-home: a" ] || fail "22 lines: $status $out"
inlog "journalctl -u choir-follow-home.service _SYSTEMD_INVOCATION_ID=0123456789abcdef0123456789abcdef" "22 not read by the invocation id"
nolog "since" "22 read by a clock"
# sudo's env_reset gives the program an empty environment: the wrapper the host builds
# exports the unit and tool paths itself (nix/choir-host.nix), so it must work from nothing
reset; echo 0123456789abcdef0123456789abcdef >"$tmp/invocation"; printf 'follow-home: a\n' >"$tmp/journal"
{ echo '#!/usr/bin/env bash'; echo "export PATH=$tmp/bin:/usr/bin:/bin"; echo "export CHOIR_FOLLOW_UNIT=choir-follow-home.service CHOIR_FOLLOW_SYSTEMCTL=$tmp/bin/systemctl CHOIR_FOLLOW_JOURNALCTL=$tmp/bin/journalctl"; cat "$journal"; } >"$tmp/journal-wrapper"; chmod +x "$tmp/journal-wrapper"
status=0; out=$(env -i "$tmp/journal-wrapper" 2>&1) || status=$?
[ "$status" = 0 ] && [ "$out" = "follow-home: a" ] || fail "22 the reader gives no lines from an empty environment: $status $out"
reset; status=0; out=$(jenv) || status=$?; [ "$status" = 0 ] || fail "22 no invocation: $status $out"
nolog journalctl "22 read the journal with no invocation"

# 23: the state table of scripts/choir-follow-home: P=profile R=running V=verified I=intent.
# V is always the old system; the home commit is built as new. Every row but the first
# goes to V first (never forward), then does the ordinary flow.
row() {   # name P R intent(0/1)
  reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"
  ln -sfn "${store}$2" "$tmp/profile"; ln -sfn "${store}$3" "$tmp/current"
  [ "$4" = 1 ] && echo "${store}new" >"$tmp/state.intent"
  run 1200
  want 0 "23 row $1"
  grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "23 row $1 result: $out"
  same "$tmp/profile" "${store}new" && same "$tmp/current" "${store}new" || fail "23 row $1 did not end on the new system"
  [ "$(cat "$tmp/state")" = "$sha ${store}new" ] && [ ! -e "$tmp/state.intent" ] || fail "23 row $1: record/intent: $(cat "$tmp/state") $(ls "$tmp"/state.intent 2>&1 | head -1)"
}
row "P=V R=V no I (steady)" old old 0; nolog "switch old" "23 steady: went to V though nothing was wrong"
row "P=V R=V I (kill after the intent)" old old 1; grep -q "interrupted switch" <<<"$out" || fail "23 text: $out"; order "switch old" "build $sha"
row "P!=V R=V I (kill after nix-env --set)" new old 1; order "switch old" "build $sha"
row "P!=V R!=V I (kill after the switch)" new new 1; order "switch old" "build $sha"
row "P=V R!=V I (kill inside a move back)" old new 1; order "switch old" "build $sha"
# no intent, profile != running: refused, nothing changed, and it says which
refuse_row() {   # name P R
  reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"
  ln -sfn "${store}$2" "$tmp/profile"; ln -sfn "${store}$3" "$tmp/current"
  run 1200
  want 1 "23 row $1"; grep -q "the profile is .* but .* runs" <<<"$out" || fail "23 row $1 text: $out"
  nolog "build\|switch\|restart\|profile" "23 row $1 changed something"
  [ "$(cat "$tmp/state")" = "0000000000000000000000000000000000000000 ${store}old" ] || fail "23 row $1 rewrote the record"
}
refuse_row "P=V R!=V no I (a hand switch alone)" old new
refuse_row "P!=V R=V no I (a hand profile alone)" new old
# no intent, profile == running != V: an operator's switch: verified by the same check, adopted, never reverted
reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"; ln -sfn "${store}new" "$tmp/profile"; ln -sfn "${store}new" "$tmp/current"
"$tmp/bin/systemctl" restart unit-a.service; : >"$tmp/log"   # the operator's switch left a controller running the new system's binary
run 1200
want 0 "23 row an operator's switch"; grep -q "an operator's switch" <<<"$out" || fail "23 text: $out"
nolog "switch old" "23 an operator's switch was reverted"; same "$tmp/current" "${store}new" || fail "23 the operator's system was left"
grep -qx "follow-home: result on $sha (restarted)" <<<"$out" || fail "23 the follow did not continue from the operator's system: $out"
[ "$(cat "$tmp/state")" = "$sha ${store}new" ] || fail "23 record: $(cat "$tmp/state")"
# ... and one that fails the check is refused, exit 1, nothing changed
reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"; ln -sfn "${store}new" "$tmp/profile"; ln -sfn "${store}new" "$tmp/current"; : >"$tmp/ctl-down"
run 1200
want 1 "23 an operator's switch that fails the check"; grep -q "does not pass the controller check; nothing changed" <<<"$out" || fail "23 text: $out"
nolog "build\|switch\|restart\|profile" "23 changed something under a failed operator's switch"; same "$tmp/current" "${store}new" || fail "23 reverted the operator"
# never forward: with the build broken, a host left on the new system by a kill ends on V, not on new
reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"; ln -sfn "${store}new" "$tmp/profile"; ln -sfn "${store}new" "$tmp/current"; echo "${store}new" >"$tmp/state.intent"; : >"$tmp/build-fails"
run 1200; want 75 "23 a broken build after an interrupted switch"; same "$tmp/current" "${store}old" && same "$tmp/profile" "${store}old" || fail "23 the host was left on the unverified system"
[ ! -e "$tmp/state.intent" ] || fail "23 the intent outlived the verified system"
# no record and an intent: nothing to go to
reset; echo "${store}new" >"$tmp/state.intent"; run 1200
want 1 "23 an intent and no record"; grep -q "nothing to go back to" <<<"$out" || fail "23 text: $out"; nolog "switch\|profile" "23 acted with no record"
# the first run verifies before it records: a controller that never comes up is refused
reset; : >"$tmp/ctl-down"; run 1200
want 1 "23 first run, controller down"; grep -q "no verified system" <<<"$out" || fail "23 text: $out"; [ ! -e "$tmp/state" ] || fail "23 recorded an unverified system"
# 25: "already" is not trusted over a dead controller
reset; echo "$sha ${store}old" >"$tmp/state"; : >"$tmp/health-down"; run 1200
want 1 "25 a dead controller behind a matching record"; grep -q "converging" <<<"$out" || fail "25 text: $out"; inlog "restart unit-a.service" "25 did not restart the controller"
grep -q "(already)" <<<"$out" && fail "25 said already over a controller that does not answer"

# 26: closure membership under pipefail, exact whole-line only, fail closed
large_closure() {   # file first|last|none root
  local file=$1 where=$2 root=$3 i
  {
    [ "$where" != first ] || printf '%s\n' "$root"
    for i in $(seq 1 20000); do printf '%sclosure-filler-%05d\n' "$store" "$i"; done
    [ "$where" != last ] || printf '%s\n' "$root"
  } >"$file"
}
# the CI run 51933020984 failure: verified recovery with a large closure matching early
reset; echo "0000000000000000000000000000000000000000 ${store}old" >"$tmp/state"
ln -sfn "${store}new" "$tmp/profile"; ln -sfn "${store}new" "$tmp/current"; echo "${store}new" >"$tmp/state.intent"
large_closure "$tmp/closure-old" first "${store}ctl-old"
run 1200
want 0 "26 a large closure matching early on verified recovery"
grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "26 verified recovery result: $out"
# the new system's own check with a large closure matching early and late
reset; large_closure "$tmp/closure-new" first "${store}ctl-new"; run 1200
want 0 "26 a large closure matching early on the new system"
grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "26 early new result: $out"
reset; large_closure "$tmp/closure-new" last "${store}ctl-new"; run 1200
want 0 "26 a large closure matching late on the new system"
grep -qx "follow-home: result on $sha (switched)" <<<"$out" || fail "26 late new result: $out"
reset; large_closure "$tmp/closure-new" first "${store}ctl-new-extra"; run 1200
want 1 "26 a large closure with only a near match"
same "$tmp/profile" "${store}old" || fail "26 large near match did not go back to the verified system"
# near matches are not membership of the store root
for near in "${store}ctl" "${store}ctl-new-extra" "${store}ctl-new/bin/vmctl" "${store}ctl-new " " ${store}ctl-new" "${store}ctl-new/"; do
  reset; printf '%s\n%s\n' "$near" "${store}new" >"$tmp/closure-new"
  run 1200
  want 1 "26 near match in the new closure ($near)"
  same "$tmp/profile" "${store}old" || fail "26 near match did not go back to the verified system ($near)"
  { [ ! -e "$tmp/state" ] || ! grep -q "$sha" "$tmp/state"; } || fail "26 recorded a near match ($near)"
  grep -q "back on the verified system, controller up" <<<"$out" || fail "26 near match text ($near): $out"
done
reset; : >"$tmp/closure-new"; run 1200
want 1 "26 an empty closure"
same "$tmp/profile" "${store}old" || fail "26 an empty closure did not go back to the verified system"
# a failed nix-store query is a refusal even when it printed a matching line
reset; : >"$tmp/nix-store-fails"; run 1200
want 1 "26 a failed nix-store query fails closed"
grep -q "no verified system" <<<"$out" || fail "26 failed query text: $out"
[ ! -e "$tmp/state" ] || fail "26 recorded despite a failed nix-store query"
nolog "build\|switch\|profile" "26 proceeded despite a failed nix-store query"

# 12
reset; URL= run 1200; want 2 "12 no url"; grep -q "choirHost.follow.homeUrl" <<<"$out" || fail "12 text: $out"
reset; BUILD= run 1200; want 2 "12 no build"; grep -q "choirHost.follow.build" <<<"$out" || fail "12 text: $out"
reset; UNITS= run 1200; want 2 "12 no units"; grep -q "restartUnits" <<<"$out" || fail "12 text: $out"
reset; STATE= run 1200; want 2 "12 no record path"

# 18: the forced command
cenv() { SSH_ORIGINAL_COMMAND="$1" PATH="$tmp/bin:$PATH" CHOIR_FOLLOW_UNIT=choir-follow-home.service CHOIR_FOLLOW_SUDO="$tmp/bin/sudo" \
  CHOIR_FOLLOW_SYSTEMCTL="$tmp/bin/systemctl" CHOIR_FOLLOW_JOURNAL="$tmp/journal-reader" "$cmd" 2>&1; }
for w in "" "follow now" "Follow" "follow; id" "follow --help" "-x"; do
  reset; status=0; out=$(cenv "$w") || status=$?
  [ "$status" = 2 ] || fail "18 the word '$w': status $status"; nolog "start" "18 the word '$w' started the unit"
done
reset; printf 'follow-home: result on x (switched)\n' >"$tmp/journal"
status=0; out=$(cenv follow) || status=$?
[ "$status" = 0 ] && grep -qx "follow-home: result on x (switched)" <<<"$out" || fail "18 the journal lines: $status $out"
inlog "start choir-follow-home.service" "18 did not start the unit"
reset; echo 1 >"$tmp/start-rc"; echo 75 >"$tmp/unit-status"; status=0; out=$(cenv follow) || status=$?
[ "$status" = 75 ] || fail "18 the unit's own status (75) was not returned: $status"

echo "test-choir-follow-home: ok"
