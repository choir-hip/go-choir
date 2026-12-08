#!/usr/bin/env bash
# Behavioural test for scripts/node-b-host-alerts, with fake systemctl,
# journalctl and curl on PATH. Run: bash scripts/test-node-b-host-alerts.sh
#
# Failure list, written before the script:
#  B1  first sight of a failed unit sends no mail, or more than one
#  B2  the next tick mails again (a mail every five minutes)
#  B3  no reminder after 24 h, or one before it
#  B4  a cleared incident sends no "recovered" mail, or keeps its state file
#  B5  a send that maild did not answer 202 (or curl failed) leaves a state
#      file (the alert would never be retried) or exits 0
#  B6  after a failed send the next tick does not retry
#  B7  a transient run-* unit or the sweeper's own unit mails
#  B8  the same unit still failing at a new time (round four) is a new incident,
#      or its old incident's mail says "recovered" while it is failing
#  B9  a payment refusal line sends no mail; the incident ends before 30
#      minutes without a line, or never ends
#  B10 a token, key or bearer value in the journal tail reaches the mail
#  B11 the credential header unreadable: the script calls maild anyway
#  B12 the test subcommand sends no [TEST] mail, or touches state
#  B13 a healthy host mails or writes state
# Round two (design: the state file IS the incident; mail is driven from it):
#  D1  evidence that scrolls out of the journal window before a send succeeds
#      (maild down longer than the window) is never mailed
#  D2  maild down for several ticks loses the incident, or mails it twice
#  D3  an incident that clears while still unmailed is dropped in silence, or
#      mailed as "recovered" though the owner was never told it began
#  D4  the state file is not written before the first send (a failed send
#      leaves no record)
#  D5  two units that differ only in @ : \ or a very long name share or lose a
#      state file
#  D6  a systemctl warning on stderr becomes a bogus unit and fails the sweep
#  D7  the payment mail prints an empty first-seen time or a date error
#  D8  the credential guard is not pinned: curl is called with no header file
#  D9  a long journal tail cuts away the newest lines and the closing line
# Round three (crash safety; one mechanism for every write and read of state):
#  E1  a state file with a missing or non-numeric field is used (arithmetic
#      aborts the whole sweep) instead of being set aside as .corrupt while the
#      other incidents are still mailed
#  E2  an unreadable state file is replaced or treated as unmailed
#  E3  an unmailed T1 is mailed twice, or lost, when the same unit shows a new time
#  E4  the combined mail is not retried after a failed send
#  E5  a second sweep started while one holds the lock sends or writes
#  E6  a kill after the state write and before the send leaves nothing the next
#      tick mails
#  E7  a kill between the accepted send and the mark gives more than one
#      duplicate (the named at-least-once gap allows one)
#  E8  a TERM during a send leaks the sweep's temp directory
#  E9  stale temp files, or evidence files with no state file, are never swept
#  E10 a tick keeps sending past its budget instead of leaving the rest pending
#  E11 the unit named to journalctl -u is not the incident's unit
# Round four (a timer-driven oneshot that keeps failing: its StateChangeTimestamp
# moves on every run, 2026-12-08; an incident is one unbroken streak):
#  F1  a unit failed over 5 sweeps with a new timestamp each sweep mails more
#      than once, or mails "recovered" while it is failing
#  F2  the reminder does not come at the 24 h cadence on such a streak
#  F3  a recovery (listed no more, inactive) sends not
#      exactly one recovered mail
#  F4  fail, recover, fail is not two incidents (two alerts, one recovered)
#  F5  a sweep that catches the unit activating (not listed failed) closes the
#      streak (a recovered mail, then a new alert); or a unit an operator
#      stopped after it failed (inactive, failure Result kept), or a removed unit
#      (LoadState=not-found), does NOT close it and reminds for ever
#  F6  a unit whose state cannot be read closes its incident, or does not raise
#      the exit status and log at err
set -u
HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/node-b-host-alerts"
pass=0; fail=0
ok() { pass=$((pass + 1)); }
bad() { fail=$((fail + 1)); echo "FAIL: $1"; }
root="$(mktemp -d)"; trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/state" "$root/sent" "$root/cwd"; touch "$root/cwd/aaa.service" "$root/cwd/bbb"
echo 'X-Internal-Token: fake-test-credential' >"$root/header"

cat >"$root/bin/systemctl" <<'EOS'
#!/usr/bin/env bash
# Strict: the flags the sweeper must pass are asserted, not ignored.
R="${FAKE_ROOT:?}"
echo "systemctl $*" >>"$R/calls"
has() { local w; for w in "${@:2}"; do [ "$w" = "$1" ] && return 0; done; return 1; }
case "$1" in
  list-units)
    for f in --failed --plain --no-legend --no-pager; do has "$f" "$@" || { echo "fake systemctl: missing $f" >&2; exit 64; }; done
    [ -f "$R/systemctl-fail" ] && { echo "Failed to connect to bus" >&2; exit 1; }
    [ -f "$R/systemctl-warn" ] && echo "Warning: The unit file changed on disk" >&2
    cat "$R/failed" 2>/dev/null; exit 0 ;;
  show)
    if [ "$2" = "-p" ] && [ "$3" = "ActiveState" ] && [ "$4" = "-p" ] && [ "$5" = "SubState" ] && [ "$6" = "-p" ] && [ "$7" = "Result" ] && [ "$8" = "-p" ] && [ "$9" = "LoadState" ]; then
      for a in "$@"; do u="$a"; done
      [ -f "$R/props-fail.$u" ] && exit 1
      if [ -f "$R/props.$u" ]; then cat "$R/props.$u"; else printf 'ActiveState=inactive\nSubState=dead\nResult=success\nLoadState=loaded\n'; fi
      exit 0
    fi
    [ "$2" = "-p" ] && [ "$3" = "StateChangeTimestamp" ] && has --value "$@" || { echo "fake systemctl: bad show flags: $*" >&2; exit 64; }
    for a in "$@"; do u="$a"; done
    [ -f "$R/show-fail.$u" ] && exit 1
    cat "$R/ts.$u" 2>/dev/null; exit 0 ;;
esac
exit 1
EOS
cat >"$root/bin/journalctl" <<'EOS'
#!/usr/bin/env bash
R="${FAKE_ROOT:?}"
has() { local w; for w in "${@:2}"; do [ "$w" = "$1" ] && return 0; done; return 1; }
has --no-pager "$@" && has -o "$@" || { echo "fake journalctl: missing --no-pager/-o" >&2; exit 64; }
case "$*" in
  *"-u go-choir-gateway.service"*)
    echo "journalctl gateway $*" >>"$R/calls"
    has --since "$@" && has -10min "$@" || { echo "fake journalctl: gateway needs --since -10min" >&2; exit 64; }
    [ -f "$R/journal-fail" ] && { echo "journal read failed" >&2; exit 1; }
    cat "$R/gateway-journal" 2>/dev/null ;;
  *"-u "*)
    prev=""; for a in "$@"; do [ "$prev" = "-u" ] && echo "journalctl unit $a" >>"$R/calls"; prev="$a"; done
    has -n "$@" && has 15 "$@" || { echo "fake journalctl: unit tail needs -n 15" >&2; exit 64; }
    [ -f "$R/unit-journal-fail" ] && exit 1
    cat "$R/unit-journal" 2>/dev/null ;;
  *) exit 64 ;;
esac
exit 0
EOS
cat >"$root/bin/curl" <<'EOS'
#!/usr/bin/env bash
# Strict: method, the internal-caller marker and the credential header file are asserted.
R="${FAKE_ROOT:?}"
echo "curl $*" >>"$R/calls"
out=""; post=0; marker=0; cred=0
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift ;;
    -X) [ "$2" = POST ] && post=1; shift ;;
    -H) [ "$2" = "X-Internal-Caller: true" ] && marker=1; [ "$2" = "@$R/header" ] && cred=1; shift ;;
  esac
  shift
done
kill_script() { # the topmost ancestor whose command line is the sweeper
  local pid=$$ top="" cmd
  while pid="$(ps -o ppid= -p "$pid" | tr -d ' ')" && [ -n "$pid" ] && [ "$pid" != 1 ] && [ "$pid" != 0 ]; do
    cmd="$(ps -o command= -p "$pid")"
    case "$cmd" in *"$FAKE_SCRIPT"*) top="$pid" ;; *) [ -n "$top" ] && break ;; esac
  done
  [ -n "$top" ] && kill "-$1" "$top"
}
mode="$(cat "$R/curl-kill" 2>/dev/null)"
[ "$mode" = before ] && { kill_script KILL; sleep 1; exit 1; }
[ "$mode" = term ] && { kill_script TERM; sleep 1; exit 1; }
if [ $post = 0 ] || [ $marker = 0 ] || [ $cred = 0 ]; then echo "fake curl: post=$post marker=$marker cred=$cred" >&2; exit 64; fi
n=$(ls "$R/sent" | wc -l | tr -d ' ')
cat >"$R/sent/$((n + 1)).json"
echo '{"status":"sent"}' >"$out"
[ -f "$R/curl-exit" ] && exit "$(cat "$R/curl-exit")"
code="$(cat "$R/curl-code" 2>/dev/null || echo 202)"
[ "$code" = 202 ] && echo "$n" >>"$R/accepted"
[ "$mode" = after ] && { kill_script KILL; sleep 1; exit 1; }
printf '%s' "$code"
exit 0
EOS
chmod +x "$root/bin/"*

NOW=1800000000
run() { # ticks at ALERT_NOW=$1, extra args after
  local t="$1"; shift
  out="$(cd "$root/cwd" && env FAKE_SCRIPT="$SCRIPT" FAKE_ROOT="$root" PATH="$root/bin:$PATH" ALERT_NOW="$t" ALERT_STATE_DIR="$root/state" \
    TMPDIR="${RUN_TMPDIR:-${TMPDIR:-/tmp}}" ${RUN_ENV:+$RUN_ENV} ALERT_TOKEN_HEADER_FILE="${HDR:-$root/header}" ALERT_MAILD_URL=http://127.0.0.1:1/x "$SCRIPT" "$@" 2>&1)"
  rc=$?
}
states() { ls "$root/state" | grep -c '\.state$' || true; }
states_all() { ls "$root/state" | wc -l | tr -d ' '; }
acc() { if [ -f "$root/accepted" ]; then wc -l <"$root/accepted" | tr -d ' '; else echo 0; fi; }
sent() { ls "$root/sent" | wc -l | tr -d ' '; }
reset() { rm -rf "$root/sent" "$root/state"; mkdir -p "$root/sent" "$root/state"; rm -f "$root/failed" "$root/gateway-journal" "$root/curl-code" "$root/curl-exit" "$root"/ts.* "$root"/props.* "$root"/props-fail.* "$root/unit-journal" "$root/curl-kill" "$root/systemctl-fail" "$root/systemctl-warn" "$root/accepted" "$root/journal-fail" "$root/unit-journal-fail" "$root/calls" "$root"/show-fail.*; }
subj() { jq -r .subject "$root/sent/$1.json"; }
body() { jq -r .body "$root/sent/$1.json"; }
expect() { # name want got
  if [ "$2" = "$3" ]; then ok; else bad "$1: want [$2] got [$3]"; fi
}
failed_unit() { printf '%s loaded failed failed desc\n' "$1" >>"$root/failed"; printf '%s' "$2" >"$root/ts.$1"; }

# B13 healthy
reset; run $NOW; expect "B13 healthy rc" 0 $rc; expect "B13 healthy mails" 0 "$(sent)"; expect "B13 state" 0 "$(states)"

# B1 B2 B3 B4
reset; failed_unit go-choir-offhost-backup.service "Tue 2026-12-01 10:00:00 UTC"
echo "Dec 01 10:00:00 host restic[1]: backup failed" >"$root/unit-journal"
run $NOW; expect "B1 rc" 0 $rc; expect "B1 one mail" 1 "$(sent)"
case "$(subj 1)" in *go-choir-offhost-backup.service*failed*) ok ;; *) bad "B1 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"10:00:00 UTC"*"restic[1]: backup failed"*) ok ;; *) bad "B1 body: $(body 1)" ;; esac
run $((NOW + 300)); expect "B2 silent" 1 "$(sent)"
run $((NOW + 86400 - 10)); expect "B3 not early" 1 "$(sent)"
run $((NOW + 86400 + 10)); expect "B3 reminder" 2 "$(sent)"
case "$(subj 2)" in "still failing"*) ok ;; *) bad "B3 subject: $(subj 2)" ;; esac
run $((NOW + 86400 + 400)); expect "B3 no repeat" 2 "$(sent)"
run $((NOW + 2 * 86400 + 100)); expect "B3 second reminder" 3 "$(sent)"
rm "$root/failed"
run $((NOW + 2 * 86400 + 400)); expect "B4 recovered mail" 4 "$(sent)"
case "$(subj 4)" in recovered*) ok ;; *) bad "B4 subject: $(subj 4)" ;; esac
expect "B4 state gone" 0 "$(states)"
run $((NOW + 2 * 86400 + 700)); expect "B4 silent after" 4 "$(sent)"

# B5 B6
reset; failed_unit a.service "T1"; echo 500 >"$root/curl-code"
run $NOW; expect "B5 rc nonzero" 1 $rc; expect "B5 state written before the send" 1 "$(states)"; case "$(cat "$root/state"/*.state)" in *"mailed=0"*) ok ;; *) bad "B5 not pending" ;; esac
case "$out" in *"<3>"*) ok ;; *) bad "B5 not err priority: $out" ;; esac
rm "$root/curl-code"; echo 7 >"$root/curl-exit"
run $((NOW + 300)); expect "B5 curl failure rc" 1 $rc; expect "B5 curl failure keeps one pending state" 1 "$(states)"
rm "$root/curl-exit"
run $((NOW + 600)); expect "B6 retry ok" 0 $rc; expect "B6 state after retry" 1 "$(states)"
# a failed reminder keeps retrying and does not reset the clock
echo 500 >"$root/curl-code"; before="$(sent)"
run $((NOW + 600 + 86500)); expect "B6 reminder fail rc" 1 $rc
rm "$root/curl-code"; run $((NOW + 600 + 86800)); expect "B6 reminder retried" $((before + 2)) "$(sent)"
# failed recovery mail leaves the state so it retries
rm "$root/failed"; echo 500 >"$root/curl-code"
run $((NOW + 200000)); expect "B6 recovery fail rc" 1 $rc; expect "B6 state kept" 1 "$(states)"

# B7
reset; printf 'run-r123.service loaded failed failed x\ngo-choir-host-alerts.service loaded failed failed x\n' >"$root/failed"
run $NOW; expect "B7 ignored" 0 "$(sent)"; expect "B7 rc" 0 $rc

# B8 (changed in round four): the same unit failing with a new timestamp at the
# next sweep is the same streak, not a new incident
reset; failed_unit b.service "T1"; run $NOW; expect "B8 first" 1 "$(sent)"
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300))
expect "B8 same streak, silent" 1 "$(sent)"
expect "B8 one state file" 1 "$(states)"
run $((NOW + 600)); expect "B8 then silent" 1 "$(sent)"

# F1 F2 F3: standing failure over 5 sweeps with a moving timestamp
reset; failed_unit t.service "T0"
for i in 0 1 2 3 4; do printf 'T%s' "$i" >"$root/ts.t.service"; run $((NOW + i * 300)); done
expect "F1 one alert over five sweeps" 1 "$(sent)"
case "$(subj 1)" in recovered*|"still failing"*) bad "F1 first mail: $(subj 1)" ;; *) ok ;; esac
expect "F1 one state file" 1 "$(states)"
printf 'T9' >"$root/ts.t.service"; run $((NOW + 86400 - 10)); expect "F2 not early" 1 "$(sent)"
printf 'T10' >"$root/ts.t.service"; run $((NOW + 86400 + 10)); expect "F2 reminder at 24 h" 2 "$(sent)"
case "$(subj 2)" in "still failing"*) ok ;; *) bad "F2 subject: $(subj 2)" ;; esac
printf 'T11' >"$root/ts.t.service"; run $((NOW + 86400 + 310)); expect "F2 no repeat" 2 "$(sent)"
rm "$root/failed"; run $((NOW + 86400 + 610)); expect "F3 one recovered" 3 "$(sent)"
case "$(subj 3)" in recovered*) ok ;; *) bad "F3 subject: $(subj 3)" ;; esac
expect "F3 state gone" 0 "$(states)"
run $((NOW + 86400 + 910)); expect "F3 silent after" 3 "$(sent)"

# F4 fail, recover, fail: two incidents
reset; failed_unit t.service "T0"; run $NOW; rm "$root/failed"; run $((NOW + 300))
failed_unit t.service "T7"; run $((NOW + 600)); printf 'T8' >"$root/ts.t.service"; run $((NOW + 900))
expect "F4 alert, recovered, alert" 3 "$(sent)"
case "$(subj 1)|$(subj 2)|$(subj 3)" in *"|recovered"*"|"*) ok ;; *) bad "F4 order: $(subj 1)|$(subj 2)|$(subj 3)" ;; esac
expect "F4 one state file" 1 "$(states)"

# F5 caught activating mid-streak is the same incident; a unit stopped by an
# operator after failing (inactive, Result still exit-code) or removed closes it
reset; failed_unit t.service "T0"; run $NOW
rm "$root/failed"; printf 'ActiveState=activating\nSubState=start\nResult=success\nLoadState=loaded\n' >"$root/props.t.service"
run $((NOW + 300)); expect "F5 activating is not a recovery" 1 "$(sent)"; expect "F5 state kept" 1 "$(states)"
failed_unit t.service "T5"; rm -f "$root/props.t.service"; run $((NOW + 600)); expect "F5 failed again, same incident" 1 "$(sent)"
rm "$root/failed"; run $((NOW + 900)); expect "F5 inactive success recovers once" 2 "$(sent)"
case "$(subj 2)" in recovered*) ok ;; *) bad "F5 subject: $(subj 2)" ;; esac
reset; failed_unit t.service "T0"; run $NOW; rm "$root/failed"
printf 'ActiveState=inactive\nSubState=dead\nResult=exit-code\nLoadState=loaded\n' >"$root/props.t.service"
run $((NOW + 300)); expect "F5 stopped by an operator after failing: closed, one recovered" 2 "$(sent)"
case "$(subj 2)" in recovered*) ok ;; *) bad "F5 stopped subject: $(subj 2)" ;; esac
expect "F5 stopped: state gone" 0 "$(states)"
run $((NOW + 86400 * 3)); expect "F5 stopped: no reminder for ever" 2 "$(sent)"
reset; failed_unit t.service "T0"; run $NOW; rm "$root/failed"
printf 'ActiveState=inactive\nSubState=dead\nResult=exit-code\nLoadState=not-found\n' >"$root/props.t.service"
run $((NOW + 300)); expect "F5 a removed unit closes its incident" 2 "$(sent)"; expect "F5 removed: state gone" 0 "$(states)"

# F6 an unreadable ActiveState closes nothing
reset; failed_unit t.service "T0"; run $NOW; rm "$root/failed"; touch "$root/props-fail.t.service"
run $((NOW + 300)); expect "F6 nothing mailed" 1 "$(sent)"; expect "F6 state kept" 1 "$(states)"; expect "F6 raises the exit status" 1 $rc
case "$out" in *"<3>"*"cannot read the state of t.service"*) ok ;; *) bad "F6 not logged at err: $out" ;; esac

# B9
reset; echo "2026-12-01T10:00:00+0000 host gateway[1]: gateway: the Jev judgment provider refused payment (402, insufficient credits); held until 2026-12-01T11:00:00Z" >"$root/gateway-journal"
run $NOW; expect "B9 mail" 1 "$(sent)"
case "$(subj 1)" in *payment*) ok ;; *) bad "B9 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"insufficient credits"*) ok ;; *) bad "B9 body" ;; esac
run $((NOW + 300)); expect "B9 silent while seen" 1 "$(sent)"
rm "$root/gateway-journal"
run $((NOW + 600)); expect "B9 within quiet period: no recovery" 1 "$(sent)"
run $((NOW + 300 + 1700)); expect "B9 still within 30 min of last line" 1 "$(sent)"
run $((NOW + 300 + 1810)); expect "B9 recovered after 30 min" 2 "$(sent)"
case "$(subj 2)" in recovered*payment*) ok ;; *) bad "B9 subject: $(subj 2)" ;; esac
expect "B9 state gone" 0 "$(states)"

# B10
reset; failed_unit c.service "T1"
cat >"$root/unit-journal" <<'EOT'
Dec 01 10:00:00 h x[1]: Authorization: Bearer abcdefghijklmnop1234567890
Dec 01 10:00:01 h x[1]: RESEND_API_KEY=re_abcdefghijk123456
Dec 01 10:00:02 h x[1]: token="zzzzTOKENVALUE99"
Dec 01 10:00:03 h x[1]: sk-proj-ABCDEFGHIJKLMNOP
Dec 01 10:00:04 h x[1]: blob 0123456789abcdef0123456789abcdef0123456789abcdef
Dec 01 10:00:05 h x[1]: url https://user:hunter2@example.com/p
Dec 01 10:00:06 h x[1]: plain line stays
EOT
run $NOW; b="$(body 1)"
for s in abcdefghijklmnop1234567890 re_abcdefghijk123456 zzzzTOKENVALUE99 ABCDEFGHIJKLMNOP 0123456789abcdef0123456789abcdef hunter2; do
  case "$b" in *"$s"*) bad "B10 leaked $s" ;; *) ok ;; esac
done
case "$b" in *"plain line stays"*) ok ;; *) bad "B10 over-redacted" ;; esac

# B11
reset; failed_unit d.service "T1"
HDR="$root/nonexistent" run $NOW; expect "B11 rc" 1 $rc; expect "B11 no send" 0 "$(sent)"; expect "B11 curl never called" 0 "$(grep -c "^curl" "$root/calls" 2>/dev/null || true)"

# B12
reset; run $NOW test; expect "B12 rc" 0 $rc; expect "B12 one mail" 1 "$(sent)"
case "$(subj 1)" in "[TEST]"*) ok ;; *) bad "B12 subject: $(subj 1)" ;; esac
expect "B12 no state" 0 "$(states)"
echo 500 >"$root/curl-code"; run $NOW test; expect "B12 failure rc" 1 $rc

# B14 (review 1) a failed systemctl read never closes a unit incident
reset; failed_unit a.service "T1"; run $NOW; expect "B14 first" 1 "$(sent)"
touch "$root/systemctl-fail"; run $((NOW + 300))
expect "B14 rc" 1 $rc; expect "B14 no recovered mail" 1 "$(sent)"; expect "B14 state kept" 1 "$(states)"
case "$out" in *"<3>"*) ok ;; *) bad "B14 no err line: $out" ;; esac
rm "$root/systemctl-fail"; run $((NOW + 600)); expect "B14 no re-alert after read returns" 1 "$(sent)"

# B15 (review 2) globbing: a line starting with * or holding * is not expanded against the cwd
reset; printf '* x.service loaded failed failed Some * description ?\n' >"$root/failed"; printf 'T1' >"$root/ts.x.service"
run $NOW; expect "B15 one mail" 1 "$(sent)"
case "$(subj 1 2>/dev/null)" in *x.service*) ok ;; *) bad "B15 wrong unit: $(subj 1 2>/dev/null)" ;; esac

# B16 (review 4) a journal read that fails never closes the payment incident; one read per tick
reset; echo "2026-12-01T10:00:00+0000 gw: the Jev judgment provider refused payment (402)" >"$root/gateway-journal"
run $NOW; expect "B16 mail" 1 "$(sent)"
expect "B16 one gateway read at first sight" 1 "$(grep -c 'journalctl gateway' "$root/calls")"
rm "$root/gateway-journal"; touch "$root/journal-fail"
run $((NOW + 5000)); expect "B16 rc" 1 $rc; expect "B16 no false recovery" 1 "$(sent)"; expect "B16 state kept" 1 "$(states)"
case "$out" in *"<3>"*) ok ;; *) bad "B16 no err line" ;; esac
rm "$root/journal-fail"; rm -f "$root/calls"; run $((NOW + 6000))
expect "B16 recovers once the read works" 2 "$(sent)"
expect "B16 one gateway read per tick" 1 "$(grep -c 'journalctl gateway' "$root/calls")"
# a failed journal read with no incident is an error line, not a mail
reset; touch "$root/journal-fail"; run $NOW; expect "B16 no incident rc" 1 $rc; expect "B16 no incident mail" 0 "$(sent)"

# B17 (review 5) a unit name with a backslash escape is matched as text
reset; failed_unit 'mnt-my\x2ddir.mount' "T1"; run $NOW; expect "B17 first" 1 "$(sent)"
printf 'T2' >"$root/ts.mnt-my\x2ddir.mount"; run $((NOW + 300))
expect "B17 same streak" 1 "$(sent)"
expect "B17 one state" 1 "$(states)"
reset; failed_unit 'aXb.service' "T1"; run $NOW
rm "$root/failed"; failed_unit 'a.b.service' "T9"; run $((NOW + 300))
case "$(subj 3)" in recovered*aXb*) ok ;; *) bad "B17 dot treated as wildcard: $(subj 3)" ;; esac

# B18 a pending alert survives a moving timestamp: the same streak, one record,
# mailed once when maild answers
reset; failed_unit b.service "T1"; echo 500 >"$root/curl-code"; run $NOW; expect "B18 first pending" 0 "$(acc)"
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300)); expect "B18 rc" 1 $rc
expect "B18 one state, still pending" 1 "$(states)"
case "$(cat "$root/state"/*.state)" in *"mailed=0"*) ok ;; *) bad "B18 not pending" ;; esac
rm "$root/curl-code"; run $((NOW + 600)); expect "B18 mailed once on retry" 1 "$(acc)"
case "$(subj "$(sent)")" in *b.service*failed*) ok ;; *) bad "B18 retry subject: $(subj "$(sent)")" ;; esac

# B19 (review 9) a failed per-unit time read neither invents a key nor touches state
reset; failed_unit c.service "T1"; run $NOW; expect "B19 first" 1 "$(sent)"
touch "$root/show-fail.c.service"; run $((NOW + 300))
expect "B19 a streak needs no time read: rc" 0 $rc; expect "B19 silent" 1 "$(sent)"; expect "B19 state untouched" 1 "$(states)"
reset; failed_unit d.service "T1"; touch "$root/show-fail.d.service"; run $NOW
expect "B19 first sight skipped" 0 "$(sent)"; expect "B19 no state" 0 "$(states)"

# B20 an unreadable unit journal still mails
reset; failed_unit e.service "T1"; touch "$root/unit-journal-fail"; run $NOW; expect "B20 mail" 1 "$(sent)"

# B21 (review 3) more redaction
reset; failed_unit f.service "T1"
cat >"$root/unit-journal" <<'EOT'
Dec 01 h x[1]: Authorization: Basic YWRtaW46c2VjcmV0
Dec 01 h x[1]: Cookie: a=1; session=cookiesecret1
Dec 01 h x[1]: Set-Cookie: sid=setcookiesecret2; Path=/
Dec 01 h x[1]: password="my secret pass" next
Dec 01 h x[1]: {"api_key": "two words here"}
Dec 01 h x[1]: ordinary line
EOT
run $NOW; b="$(body 1)"
for sec in YWRtaW46c2VjcmV0 cookiesecret1 setcookiesecret2 "secret pass" "two words"; do
  case "$b" in *"$sec"*) bad "B21 leaked $sec" ;; *) ok ;; esac
done
case "$b" in *"ordinary line"*) ok ;; *) bad "B21 over-redacted" ;; esac

# D1 evidence scrolls out of the journal window while maild is down
reset; echo "2026-12-01T10:00:00+0000 gw: the Jev judgment provider refused payment (402, insufficient credits)" >"$root/gateway-journal"
echo 500 >"$root/curl-code"; run $NOW; expect "D1 first rc" 1 $rc
rm "$root/gateway-journal"
for k in 1 2 3 4; do run $((NOW + 300 * k)); done
expect "D1 nothing accepted while down" 0 "$(acc)"; expect "D1 still pending" 1 "$(states)"
rm "$root/curl-code"; run $((NOW + 1500)); expect "D1 mailed once maild answers" 1 "$(acc)"
b="$(body "$(sent)")"; case "$b" in *"insufficient credits"*) ok ;; *) bad "D1 evidence lost: $b" ;; esac
# D7 the first-seen line is a real time, and no date error reaches the output
case "$b" in *"First seen"*"2026-12-"*|*"First seen"*"UTC"*) ok ;; *) bad "D7 first seen line: $b" ;; esac
case "$out" in *"date:"*|*"illegal"*|*"invalid date"*) bad "D7 date error: $out" ;; *) ok ;; esac
run $((NOW + 1600)); expect "D1 not mailed again" 1 "$(acc)"
run $((NOW + 1500 + 1900)); expect "D1 recovered after the quiet period" 2 "$(acc)"

# D2 maild down across several ticks, the unit still failed, then back
reset; failed_unit a.service "T1"; echo 7 >"$root/curl-exit"
for k in 0 1 2 3; do run $((NOW + 300 * k)); done
expect "D2 none accepted" 0 "$(acc)"; expect "D2 one state" 1 "$(states)"
rm "$root/curl-exit"; run $((NOW + 1500)); expect "D2 one mail when back" 1 "$(acc)"
run $((NOW + 1800)); expect "D2 not repeated" 1 "$(acc)"

# D3 an incident that clears while unmailed gets one combined mail, not silence and not "recovered"
reset; failed_unit a.service "T1"; echo 7 >"$root/curl-exit"; run $NOW
rm "$root/failed"; run $((NOW + 300)); expect "D3 none accepted yet" 0 "$(acc)"; expect "D3 state kept" 1 "$(states)"
rm "$root/curl-exit"; run $((NOW + 600))
expect "D3 one combined mail" 1 "$(acc)"
case "$(subj "$(sent)")" in recovered*) bad "D3 said recovered: $(subj "$(sent)")" ;; *a.service*) ok ;; *) bad "D3 subject: $(subj "$(sent)")" ;; esac
case "$(body "$(sent)")" in *"already clear"*|*"cleared"*) ok ;; *) bad "D3 body: $(body "$(sent)")" ;; esac
expect "D3 state gone" 0 "$(states_all)"
# the same for payment
reset; echo "2026-12-01T10:00:00+0000 gw: refused payment (402)" >"$root/gateway-journal"; echo 500 >"$root/curl-code"; run $NOW
rm "$root/gateway-journal" "$root/curl-code"; run $((NOW + 2400))
expect "D3 payment combined mail" 1 "$(acc)"; expect "D3 payment state gone" 0 "$(states)"

# D5 file names: no collision for look-alike names, no length limit
reset; failed_unit 'foo@bar.service' "T1"; failed_unit 'foo_bar.service' "T1"
long="$(printf 'x%.0s' $(seq 1 200)).service"; failed_unit "$long" "T1"
run $NOW; expect "D5 three mails" 3 "$(acc)"; expect "D5 three states" 3 "$(states)"
rm "$root/failed"; failed_unit 'foo_bar.service' "T1"; run $((NOW + 300))
expect "D5 two recoveries" 5 "$(acc)"; expect "D5 one state left" 1 "$(states)"

# D6 a warning on systemctl's stderr is not a unit
reset; touch "$root/systemctl-warn"; run $NOW
expect "D6 rc" 0 $rc; expect "D6 no mail" 0 "$(sent)"

# D9 a long tail keeps the newest lines and the closing line
reset; failed_unit g.service "T1"
for k in $(seq 1 400); do printf 'Dec 01 10:00:00 h x[1]: line %04d %0100d\n' "$k" 0; done >"$root/unit-journal"
run $NOW; b="$(body 1)"
expect "D9 under the server cap" 1 "$([ ${#b} -lt 7500 ] && echo 1 || echo 0)"
case "$b" in *"line 0400"*) ok ;; *) bad "D9 newest line cut" ;; esac
case "$b" in *"reset-failed g.service"*) ok ;; *) bad "D9 closing line cut" ;; esac

# E11 the unit named to journalctl -u is the incident's unit
reset; failed_unit alpha.service "T1"; run $NOW
case "$(grep '^journalctl unit' "$root/calls")" in "journalctl unit alpha.service") ok ;; *) bad "E11 journalctl -u: $(grep '^journalctl unit' "$root/calls")" ;; esac

# E1 a corrupt state file is set aside; the others still mail; the sweep does not abort
reset; failed_unit ok.service "T1"
printf 'key=payment\nkind=payment\nname=payment\nfirst=1\nmailed=0\n' >"$root/state/aaaa.state"      # no last_seen
printf 'key=x\nkind=unit\nname=x.service\nfirst=abc\nlast_seen=1\nmailed=0\n' >"$root/state/bbbb.state"  # first not numeric
printf 'key=y\nmailed=0\n' >"$root/state/cccc.state"                                                          # one line
run $NOW; expect "E1 rc" 1 $rc; expect "E1 the good one mailed" 1 "$(acc)"
for c in aaaa bbbb cccc; do [ -f "$root/state/$c.corrupt" ] && [ ! -f "$root/state/$c.state" ] && ok || bad "E1 $c not set aside"; done
case "$out" in *"syntax error"*|*"value too great"*) bad "E1 arithmetic error: $out" ;; *) ok ;; esac
case "$out" in *"<3>"*) ok ;; *) bad "E1 no err line" ;; esac
run $((NOW + 300)); expect "E1 quiet next tick" 1 "$(acc)"; expect "E1 corrupt files kept" 3 "$(ls "$root/state" | grep -c '\.corrupt$')"

# E2 an unreadable state file is left as it is; the others still mail
if [ "$(id -u)" != 0 ]; then
  reset; failed_unit a.service "T1"; run $NOW; expect "E2 first" 1 "$(acc)"
  f="$(ls "$root/state"/*.state)"; before="$(cat "$f")"; chmod 000 "$f"
  failed_unit b.service "T1"; run $((NOW + 300)); chmod 600 "$f"
  expect "E2 other mailed" 2 "$(acc)"; expect "E2 rc" 1 $rc
  expect "E2 file intact" "$before" "$(cat "$f")"
  expect "E2 not set aside" 0 "$(ls "$root/state" | grep -c '\.corrupt$')"
fi

# E3 T1 still unmailed when the unit shows a new time: one streak, one incident, mailed once
reset; failed_unit b.service "T1"; echo 500 >"$root/curl-code"; run $NOW
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300)); expect "E3 one state" 1 "$(states)"
rm "$root/curl-code"; run $((NOW + 600)); expect "E3 mailed once" 1 "$(acc)"
expect "E3 state kept" 1 "$(states)"

# E4 the combined mail is retried after a failed send
reset; failed_unit a.service "T1"; echo 7 >"$root/curl-exit"; run $NOW
rm "$root/failed"; run $((NOW + 300)); run $((NOW + 600)); expect "E4 none yet" 0 "$(acc)"; expect "E4 kept" 1 "$(states)"
rm "$root/curl-exit"; run $((NOW + 900)); expect "E4 one combined mail" 1 "$(acc)"; expect "E4 gone" 0 "$(states_all)"

# E5 a second sweep while the lock is held does nothing
reset; failed_unit a.service "T1"
( flock 9; sleep 4 ) 9>"$root/state/.lock" & lockpid=$!
sleep 1; run $NOW; expect "E5 rc" 0 $rc; expect "E5 no mail" 0 "$(sent)"; expect "E5 no state" 0 "$(states)"
wait $lockpid; run $((NOW + 300)); expect "E5 runs once the lock is free" 1 "$(acc)"

# E6 a kill after the state write and before the send: the next tick mails it
reset; failed_unit a.service "T1"; echo before >"$root/curl-kill"; run $NOW
expect "E6 nothing accepted" 0 "$(acc)"; expect "E6 state on file" 1 "$(states)"
case "$(cat "$root/state"/*.state)" in *mailed=0*) ok ;; *) bad "E6 not pending" ;; esac
rm "$root/curl-kill"; run $((NOW + 300)); expect "E6 mailed next tick" 1 "$(acc)"

# E7 a kill between the accepted send and the mark: one duplicate, no more
reset; failed_unit a.service "T1"; echo after >"$root/curl-kill"; run $NOW
expect "E7 the send was accepted" 1 "$(acc)"
rm "$root/curl-kill"; run $((NOW + 300)); expect "E7 one duplicate" 2 "$(acc)"
run $((NOW + 600)); expect "E7 then quiet" 2 "$(acc)"

# E8 a TERM during a send leaves no temp directory behind
reset; mkdir -p "$root/tmpd"; rm -rf "$root/tmpd"/*; failed_unit a.service "T1"; echo term >"$root/curl-kill"
RUN_TMPDIR="$root/tmpd" run $NOW
expect "E8 temp dir removed" 0 "$(ls "$root/tmpd" | wc -l | tr -d ' ')"

# E9 stale temp files and orphan evidence are swept; a state's evidence is not
reset; failed_unit a.service "T1"; run $NOW
touch "$root/state/.tmp.abc123" "$root/state/deadbeef.evidence"
run $((NOW + 300))
[ ! -e "$root/state/.tmp.abc123" ] && ok || bad "E9 stale temp kept"
[ ! -e "$root/state/deadbeef.evidence" ] && ok || bad "E9 orphan evidence kept"
expect "E9 live evidence kept" 1 "$(ls "$root/state" | grep -c '\.evidence$')"

# E10 a tick stops sending when its budget is used up, leaving the rest pending
reset; failed_unit a.service "T1"; failed_unit b.service "T1"
RUN_ENV="ALERT_SEND_BUDGET_SECS=0" run $NOW
expect "E10 rc" 1 $rc; expect "E10 no curl" 0 "$(grep -c '^curl' "$root/calls" 2>/dev/null || true)"; expect "E10 both pending" 2 "$(states)"
run $((NOW + 300)); expect "E10 next tick sends both" 2 "$(acc)"

# H: the drive copy check (the Mac reports to $ALERT_DRIVE_DIR/status)
#  H1 no report directory (not set up) is silent; H2 a fresh good report is silent
#  H3 a report older than 36 h gives one stale mail, a reminder at 24 h, and a
#     recovery mail when it is fresh again; H4 result=failed mails at once and
#     recovers; H5 result absent or unreachable with a fresh good time is silent;
#  H6 a directory with no report, or a garbled one, is stale; H7 secrets in the
#     report do not reach the mail; H8 stale and failed together are two incidents
drive_status() { # last_good_epoch result cause
  mkdir -p "$root/drive"
  printf 'last_good_epoch=%s\nlast_attempt_epoch=%s\nresult=%s\ncause=%s\nfiles=3\nbytes=9\nrun=r\n' "$1" "$NOW" "$2" "$3" >"$root/drive/status"
}
drun() { RUN_ENV="ALERT_DRIVE_DIR=$root/drive" run "$@"; }
reset; rm -rf "$root/drive"; drun $NOW; expect "H1 rc" 0 $rc; expect "H1 silent" 0 "$(sent)"; expect "H1 no state" 0 "$(states)"
reset; rm -rf "$root/drive"; drive_status $((NOW - 3600)) ok "fine"; drun $NOW; expect "H2 silent" 0 "$(sent)"
drun $((NOW + 100000)); expect "H3 not yet stale at 35 h" 0 "$(sent)"
reset; rm -rf "$root/drive"; drive_status $((NOW - 37 * 3600)) ok "fine"
drun $NOW; expect "H3 one stale mail" 1 "$(sent)"
case "$(subj 1)" in *"drive copy"*stale*) ok ;; *) bad "H3 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"36 hours"*"last_good_epoch"*) ok ;; *) bad "H3 body: $(body 1)" ;; esac
drun $((NOW + 300)); expect "H3 silent after" 1 "$(sent)"
drun $((NOW + 86400 + 10)); expect "H3 reminder" 2 "$(sent)"
case "$(subj 2)" in "still failing"*stale*) ok ;; *) bad "H3 reminder subject: $(subj 2)" ;; esac
drive_status $((NOW + 86500)) ok "fine"; drun $((NOW + 86500)); expect "H3 recovered mail" 3 "$(sent)"
case "$(subj 3)" in recovered*"drive copy"*) ok ;; *) bad "H3 recovered subject: $(subj 3)" ;; esac
expect "H3 state gone" 0 "$(states)"
reset; rm -rf "$root/drive"; drive_status $((NOW - 60)) failed "2 copied file(s) do not match their content hash"
drun $NOW; expect "H4 failed mail" 1 "$(sent)"
case "$(subj 1)" in *"drive copy"*failed*) ok ;; *) bad "H4 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"do not match their content hash"*"Nothing was deleted"*|*"Nothing was deleted"*"do not match their content hash"*) ok ;; *) bad "H4 body: $(body 1)" ;; esac
drun $((NOW + 300)); expect "H4 silent" 1 "$(sent)"
drive_status $((NOW + 600)) ok "fine"; drun $((NOW + 600)); expect "H4 recovered" 2 "$(sent)"
# H9 a failed incident that clears because the next run was absent or unreachable does not say "succeeded"
reset; rm -rf "$root/drive"; drive_status $((NOW - 60)) failed "bad hash"; drun $NOW
drive_status $((NOW - 60)) absent "the drive is not mounted"; drun $((NOW + 300))
expect "H9 recovered mail" 2 "$(sent)"
case "$(body 2)" in *"succeeded"*) bad "H9 said succeeded: $(body 2)" ;; *"did not fail"*absent*) ok ;; *) bad "H9 body: $(body 2)" ;; esac
# H10 the combined stale mail labels the good time
reset; rm -rf "$root/drive"; drive_status $((NOW - 37 * 3600)) ok "fine"; echo 500 >"$root/curl-code"; drun $NOW
rm "$root/curl-code"; drive_status $((NOW + 300)) ok "fine"; drun $((NOW + 300))
case "$(body "$(sent)")" in *"last verified good then at"*"already fresh"*) ok ;; *) bad "H10 body: $(body "$(sent)")" ;; esac
for r in absent unreachable; do
  reset; rm -rf "$root/drive"; drive_status $((NOW - 3600)) $r "the drive is not mounted"; drun $NOW; expect "H5 $r silent" 0 "$(sent)"
done
reset; rm -rf "$root/drive"; mkdir -p "$root/drive"; drun $NOW; expect "H6 no report is stale" 1 "$(sent)"
case "$(body 1)" in *"never"*) ok ;; *) bad "H6 body: $(body 1)" ;; esac
reset; echo 'garbage' >"$root/drive/status"; drun $NOW; expect "H6 garbled is stale" 1 "$(sent)"
reset; rm -rf "$root/drive"; drive_status $((NOW - 37 * 3600)) failed "token=abcdefghijklmnop1234567890 failed"
drun $NOW; expect "H8 two incidents" 2 "$(sent)"; expect "H8 two states" 2 "$(states)"
case "$(body 1)$(body 2)" in *abcdefghijklmnop1234567890*) bad "H7 leaked" ;; *) ok ;; esac
# H11 the first sentence follows the cause (one mail per cause class)
first_line() { body "$1" | head -n 1; }
cause_mail() { # cause
  reset; rm -rf "$root/drive"; drive_status $((NOW - 60)) failed "$1"; drun $NOW; expect "H11 mail for: $1" 1 "$(sent)"
}
cause_mail "the drive copy is not writable"
case "$(first_line 1)" in *"could not write to the external drive"*) ok ;; *) bad "H11 not writable: $(first_line 1)" ;; esac
case "$(first_line 1)" in *"integrity or safety"*) bad "H11 not writable says integrity" ;; *) ok ;; esac
case "$(body 1)" in *"/bin/bash"*"Full Disk Access"*) ok ;; *) bad "H11 not writable lacks the remedy: $(body 1)" ;; esac
cause_mail "the drive has too little free space (100 KiB) for 5000 bytes"
case "$(first_line 1)" in *"could not write to the external drive"*) ok ;; *) bad "H11 space: $(first_line 1)" ;; esac
case "$(body 1)" in *"Full Disk Access"*) bad "H11 space gave the permission remedy" ;; *) ok ;; esac
cause_mail "cannot move aside nodeb/daily/data/ab/x"
case "$(first_line 1)" in *"could not write to the external drive"*) ok ;; *) bad "H11 move aside: $(first_line 1)" ;; esac
cause_mail "cannot list the drive copy"
case "$(first_line 1)" in *"could not read the external drive"*) ok ;; *) bad "H11 list drive: $(first_line 1)" ;; esac
cause_mail "cannot list node-a:/srv/choir-backup (exit 1): find failed; nothing copied or removed"
case "$(first_line 1)" in *"could not read the backup repository on Node A"*) ok ;; *) bad "H11 list source: $(first_line 1)" ;; esac
cause_mail "cannot list the source after the copy: boom"
case "$(first_line 1)" in *"could not read the backup repository on Node A"*) ok ;; *) bad "H11 list source 2: $(first_line 1)" ;; esac
for c in "2 copied file(s) cannot be read or do not match their content hash (e.g. x)" "source looks wrong: nodeb/daily has 3 files, the drive copy has 90; nothing copied or removed" "refused to remove 50 of 100 files, over 40%: nothing was removed"; do
  cause_mail "$c"
  case "$(first_line 1)" in *"failed an integrity or safety check"*) ok ;; *) bad "H11 check: $(first_line 1)" ;; esac
done
cause_mail "something new"
case "$(first_line 1)" in *"integrity or safety"*) bad "H11 unknown cause claims integrity" ;; *"failed"*) ok ;; *) bad "H11 unknown: $(first_line 1)" ;; esac
# H12 the recovery mail shows the first-seen report and the latest one
reset; rm -rf "$root/drive"; drive_status $((NOW - 60)) failed "the drive copy is not writable"; drun $NOW
drive_status $((NOW + 590)) ok "fine now"; drun $((NOW + 600)); expect "H12 recovered" 2 "$(sent)"
case "$(body 2)" in *"Last report from the Mac when first seen"*"result=failed"*"Latest report from the Mac"*"result=ok"*) ok ;; *) bad "H12 body: $(body 2)" ;; esac
rm -rf "$root/drive"

echo "host alerts: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
