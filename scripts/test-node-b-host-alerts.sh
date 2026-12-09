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
# Round five (model supply, station N14; failure list written before the code;
# round two after review rewrote the rule and the parse):
#  J1  a SUPPLY-MODEL-DOWN line in the gateway window sends no mail, or the mail
#      lacks the provider, model, pools (information only), since, counts, last
#      success; the same line on later sweeps mails again; a silence ends the incident
#      (a computer holds a refused model and probes it once per hold, up to 6 hours: only
#      the gateway's UP line, or 7 days with no line at all, may end it)
#  J2  a gateway journal of ordinary lines mails
#  J3  the 2026-12-08 shape (the gateway's real line, golden file, written 15
#      minutes in) is not mailed by the next sweep
#  J4  (cut k7) a trip line, a sequence of trips, six trip and recover cycles, or an
#      uncatalogued trip opens an incident or mails; a trip beside an open down incident
#      mails or changes it; the down incident no longer mails once or closes on its UP
#  J5  spend under cap/24 an hour mails; over it sends no mail; the mail lacks the
#      provider or the dollars an hour; the GATEWAY'S REAL spend line (golden
#      file) is not parsed
#  J6  an uncapped provider mails with no spend in the compared time, or does NOT
#      mail at exactly one cent (integer cents, not floats)
#  J7  after midnight UTC a figure at least 45 minutes into the day is not
#      compared with zero at midnight; a figure earlier than that is compared; a
#      line of the day before is compared with today's
#  J8  a spend read that fails closes a spend incident or does not raise the exit
#      status
#  J9  a later pair under the line sends no recovered mail
#  J10 a credential in a gateway line reaches the supply mail
#  J11 the alert changes anything it observes: the sweep calls only journalctl,
#      systemctl and curl
#  J14 a provider absent from the base line is read as spend since midnight, or a
#      provider absent from the newest line is closed as recovered; one line is
#      divided by the time since midnight
#  J15 a failing awk, or a failing grep (exit 2 or more; exit 1 is "no match" and is
#      not a failure), is silent (no exit status, no line saying which parse)
#  J16 a silence closes a down incident (recovered mail with the model still dead), or
#      the reminder says the model has refused every call for N minutes; an UP line
#      closes it more than once, or a forged UP inside quoted text closes it; seven
#      days of nothing is mailed as a recovery
#  J17 a provider missing from a later UTC day's line stays open for ever, or one
#      missing within the same day closes
#  J18 a restart's first success writes no UP, so a model that came back mails "still failing"
#      for 7 days; an UP with no incident mails
#  J19 an UP then a DOWN in one read closes the incident and loses the later line; DOWN
#      then UP does not close; a never-mailed DOWN then UP mails; UP then a TRIP (cut k7) reopens
#  J20 (cut k7) a model with a down incident and trip lines mails more than the down incident,
#      or one UP does not close it with one recovered mail that says after its refusals
#  J21 a later day's line closes a spend incident within the first hour of the day, or while it
#      still lists the provider
#  J22 a probed dead model mails more or less than one reminder a day
#  J23 the gateway window is 15 minutes or more
#  J12 mutations that survived round one: with the 45-minute minimum gap removed,
#      two lines ten minutes apart alert; with the fall (restart) guard removed, a
#      counter that fell is read as no spend or as negative
#  J13 a forged line (the gateway's own text inside a quoted upstream error, a
#      "|" or a shell metacharacter in a name) sends a mail, shifts a field,
#      runs anything or prints garbled text
#  J25 a supply incident's title, detail or day is written after its state, so a failure
#      between the writes leaves a usable state with no text to mail
#  J24 a catalogue id with a tilde, a colon, a capital or a dot in it (the four ids
#      openrouter/~recursive/flint-latest:free, openrouter/meta/muse-ember-1.1:free,
#      synthetic/hf:thinkingmachines/Inkling-2-Mini, opencode-go/subq-savant-1.4-free)
#      is not read from the gateway's DOWN or UP line, or is read with another
#      name, or is redacted or mangled in a mail, or two such models share an incident
#      or a state file, or a DOWN then UP of one does not open and close exactly its own
# Cut k7 (2026-12-09, the owner's inbox flooded by one mail per breaker trip, and model ids
# blanked as "[redacted]"; failure list written before the change):
#  K1  a SUPPLY-BREAKER-TRIP line (a catalogued model, an uncatalogued "*", a sequence of trips,
#      a trip and recover cycle repeated) opens an incident or sends a mail; a trip line beside
#      an open down incident changes it
#  K2  SUPPLY-MODEL-DOWN no longer opens one incident and one mail, or the UP no longer closes it
#  K3  any id of the catalogue (internal/modelcatalog/catalog.go, every provider/model) is replaced
#      by "[redacted]" in the subject, the headline, the detail or the evidence of the alert, the
#      reminder or the recovered mail
#  K4  a credential next to a long id (in a field of the same line) is let through, or the id beside
#      it is mangled
#  K5  a token that EMBEDS an id (a letter or a "/" or "-" or "=" before or after it) is not
#      redacted; an id that is a substring of a keyword ("key", "token") lets a keyword rule be
#      defeated
#  K6  a state file left by the deployed version: a supply:trip:* state mails (recovered, combined
#      or reminder) on the first sweep, or stays on file
#  K7  a supply:down:* state left by the deployed version whose title, detail or evidence carries
#      "[redacted]" mails it again (reminder or recovered); or the first sweep sends any mail for
#      an old state that is not due, or loses the reminder that is due
#  K8  (review 1) the old-state repair substitutes text inside the old title, detail or evidence:
#      the real old form for openrouter/thinkingmachines/inkling-2-small:free ("model [redacted]:free")
#      then shows ":free:free" in a reminder or recovered mail; and a NEW state holding a genuinely
#      redacted credential is rewritten (its evidence falsified) by the same repair. Every state this
#      version writes carries form=2; one without it is old and is regenerated wholly from its name;
#      one with it is never rewritten
#  K9  (review 1) K5's mail-path line did not match DOWN_PATTERN (an "=" in pools), so it opened no
#      incident and passed vacuously; a bare id of 26 to 31 characters is blanked in the evidence
#      line ("model=" plus the id is a 32+ run) though the id alone is not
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
  *"-u go-choir-gateway.service"*-g*)
    echo "journalctl spend $*" >>"$R/calls"
    has --since "$@" && has -150min "$@" && has short-unix "$@" || { echo "fake journalctl: spend needs --since -150min -o short-unix" >&2; exit 64; }
    [ -f "$R/spend-fail" ] && { echo "spend read failed" >&2; exit 1; }
    cat "$R/spend-journal" 2>/dev/null ;;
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
reset() { rm -rf "$root/sent" "$root/state"; mkdir -p "$root/sent" "$root/state"; rm -f "$root/failed" "$root/gateway-journal" "$root/spend-journal" "$root/spend-fail" "$root/curl-code" "$root/curl-exit" "$root"/ts.* "$root"/props.* "$root"/props-fail.* "$root/unit-journal" "$root/curl-kill" "$root/systemctl-fail" "$root/systemctl-warn" "$root/accepted" "$root/journal-fail" "$root/unit-journal-fail" "$root/calls" "$root"/show-fail.*; }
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

# ---- Round five: model supply (J1..J13) ----
GOLD="$HERE/testdata/gateway-supply-lines.golden"
gl() { sed -n "$1p" "$GOLD"; }                     # a line the gateway really writes
gw() { echo "2026-12-08T05:42:45+0000 host gateway[1]: $1"; }
SNOW=1800014400                                    # 12:00:00 UTC of its day
spend_line() { # epoch day providers...
  local e="$1" d="$2"; shift 2
  echo "$e.123456 host gateway[1]: 2026/12/08 22:00:02 gateway: spend today $d $*"
}
ordinary() { for i in 1 2 3; do echo "2026-12-08T05:2$i:00+0000 host gateway[1]: gateway: inference request from autoputer abc (provider=devin model=swe-2-flash messages=3)"; done; }
D1=2026-12-08; D2=2026-12-09

# J2
reset; ordinary >"$root/gateway-journal"
run $NOW; expect "J2 rc" 0 $rc; expect "J2 no mail" 0 "$(sent)"; expect "J2 no state" 0 "$(states)"

# J1 and J3: the gateway's real model-down line
reset; { ordinary; gw "$(gl 2)"; } >"$root/gateway-journal"
run $NOW; expect "J3 mail by the next sweep" 1 "$(sent)"
case "$(subj 1)" in *"model devin/swe-2-flash has had no success since 2026-12-08T05:27:45Z"*) ok ;; *) bad "J1 subject: $(subj 1)" ;; esac
b="$(body 1)"
for w in "devin/swe-2-flash" "since 2026-12-08T05:27:45Z" "last refusal seen at 2026-12-08T05:42:45+0000" "no success seen since 2026-12-08T05:27:45Z" "16 refusals" "last success 2026-12-08T05:26:45Z" "default:lead" "information only" "refuses, slows and reroutes no call"; do
  case "$b" in *"$w"*) ok ;; *) bad "J1 body lacks [$w]: $b" ;; esac
done
run $((NOW + 300)); run $((NOW + 600)); expect "J1 silent while the lines come" 1 "$(sent)"
# J16 recovery is an observed success, never a silence: 20 hours of nothing keep the incident open
rm "$root/gateway-journal"
run $((NOW + 600 + 72000)); expect "J16 twenty hours of silence: no recovery mail" 1 "$(sent)"; expect "J16 still open" 1 "$(states)"
run $((NOW + 90000)); expect "J16 the 24-hour reminder: one" 2 "$(sent)"
case "$(subj 2)" in "still failing: model supply: model devin/swe-2-flash has had no success since"*) ok ;; *) bad "J16 reminder subject: $(subj 2)" ;; esac
case "$(body 2)" in *"last refusal seen at 2026-12-08T05:42:45+0000; no success seen since 2026-12-08T05:27:45Z"*"silence here is not recovery"*) ok ;; *) bad "J16 reminder text: $(body 2)" ;; esac
case "$(body 2)" in *"has refused every call for"*) bad "J16 reminder claims continuous refusal" ;; *) ok ;; esac
# an UP line for that model closes it, once; a forged one inside quoted text closes nothing
gw "gateway: provider call failed for autoputer x: \"devin: $(gl 5)\"" >"$root/gateway-journal"; run $((NOW + 90300))
expect "J16 a forged UP line closes nothing" 2 "$(sent)"; expect "J16 still open after the forgery" 1 "$(states)"
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 90600))
expect "J16 the UP line: one recovery mail" 3 "$(sent)"
case "$(subj 3)" in recovered*"devin/swe-2-flash"*) ok ;; *) bad "J16 recovered subject: $(subj 3)" ;; esac
case "$(body 3)" in *"saw the model succeed"*) ok ;; *) bad "J16 recovered body: $(body 3)" ;; esac
expect "J16 state gone" 0 "$(states)"; run $((NOW + 90900)); expect "J16 the UP line seen again mails nothing" 3 "$(sent)"
# seven days of nothing: closed as no longer observed, not as a recovery
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW; rm "$root/gateway-journal"
run $((NOW + 604800 - 10)); expect "J16 one second short of seven days: still open" 1 "$(states)"
before="$(sent)"; run $((NOW + 604800 + 10)); expect "J16 seven days: closed" 0 "$(states)"
case "$(subj $(sent))" in "no longer observed (not a recovery): "*) ok ;; *) bad "J16 unobserved subject: $(subj $(sent))" ;; esac
case "$(body $(sent))" in *"NOT A RECOVERY"*) ok ;; *) bad "J16 unobserved body: $(body $(sent))" ;; esac
# a model dead for days: one mail, the 24-hour reminder, one recovery
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
for i in 1 2 3 4 5 6; do run $((NOW + i * 14400)); done   # 24 h of five-minute-ish sweeps stands for the lines coming
expect "J1 day 2: one alert and at most one reminder" 2 "$(sent)"

# J4 (cut k7) a breaker trip by itself never mails and opens no incident: a trip line, a sequence of
# trips, a trip and recover cycle, and uncatalogued trips are all silent. A down incident is still mailed.
reset; gw "$(gl 3)" >"$root/gateway-journal"
run $NOW; expect "J4 a trip line alone: no mail" 0 "$(sent)"; expect "J4 a trip line alone: no state" 0 "$(states)"
gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash trip=2" >"$root/gateway-journal"; run $((NOW + 300))
{ gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash trip=4"; gw "gateway: SUPPLY-BREAKER-TRIP provider=opencode-go model=beam-free trip=1"; } >"$root/gateway-journal"; run $((NOW + 7200))
{ gw "$(gl 4)"; gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=* trip=0 uncatalogued=7"; } >"$root/gateway-journal"; run $((NOW + 7300))
expect "J4 many trips, a second model, uncatalogued names: no mail" 0 "$(sent)"; expect "J4 and no state" 0 "$(states)"
# a trip, its recovery and a new trip, many times over (the 2026-12-09 flood): no mail
for k in 1 2 3 4 5 6; do
  gw "$(gl 3)" >"$root/gateway-journal"; run $((NOW + 20000 + k * 600))
  gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 20300 + k * 600))
done
expect "J4 six trip and recover cycles: no mail" 0 "$(sent)"; expect "J4 six cycles: no state" 0 "$(states)"
# a down incident still mails once; trips beside it add nothing; the UP closes it with one recovered mail
reset; { gw "$(gl 2)"; gw "$(gl 3)"; } >"$root/gateway-journal"; run $NOW
expect "J4 a down line with a trip line: one mail, the down one" 1 "$(sent)"; expect "J4 one state" 1 "$(states)"
case "$(subj 1)" in *"has had no success since"*) ok ;; *) bad "J4 down subject: $(subj 1)" ;; esac
gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash trip=2" >"$root/gateway-journal"; run $((NOW + 300))
expect "J4 a later trip beside an open down incident: silent" 1 "$(sent)"
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 600))
expect "J4 the UP closes the down incident with one recovered mail" 2 "$(sent)"; expect "J4 nothing open" 0 "$(states)"

# J5 spend, with the gateway's real line as the newest and a copy with other figures as the oldest
real="$(gl 6)"; real="${real#gateway: spend today 2026-12-08 }"      # the providers' text as the gateway prints it
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.89/40 river $2.91/10'; spend_line $SNOW $D1 'bedrock $21.14/40 river $3.18/10'; } >"$root/spend-journal"
run $NOW; expect "J5 under the line (1.25 an hour on 1.67; 0.27 on 0.42): no mail" 0 "$(sent)"
reset; { spend_line $((SNOW - 3600)) $D1 "$(printf '%s' "$real" | sed 's/bedrock \$21.14/bedrock $19.34/; s/synthetic \$21.35/synthetic $21.35/')"; spend_line $SNOW $D1 "$real"; } >"$root/spend-journal"
run $NOW; expect "J5 the gateway's real line: bedrock over the line mails once (synthetic had no spend)" 1 "$(sent)"
case "$(subj 1)" in *"paid spend on bedrock is \$1.80 an hour"*) ok ;; *) bad "J5 subject: $(subj 1)" ;; esac
for w in '$1.67 an hour' '$40.00 daily cap' '$21.14 of $40.00'; do case "$(body 1)" in *"$w"*) ok ;; *) bad "J5 body lacks [$w]: $(body 1)" ;; esac; done
{ spend_line $SNOW $D1 "$real"; spend_line $((SNOW + 3600)) $D1 'bedrock $21.64/40 river $3.22/10 synthetic $21.35 (est)'; } >"$root/spend-journal"
run $((NOW + 3600)); expect "J9 recovered" 2 "$(sent)"
case "$(subj 2)" in recovered*bedrock*) ok ;; *) bad "J9 subject: $(subj 2)" ;; esac
case "$(body 2)" in *"saw the model succeed"*) bad "J9 a spend recovery says a model succeeded: $(body 2)" ;; *"no longer at or over its line"*) ok ;; *) bad "J9 spend recovered body: $(body 2)" ;; esac

# J6 uncapped, in integer cents
reset; { spend_line $((SNOW - 3600)) $D1 'synthetic $21.35 (est)'; spend_line $SNOW $D1 'synthetic $21.35 (est)'; } >"$root/spend-journal"
run $NOW; expect "J6 no spend: no mail" 0 "$(sent)"
{ spend_line $((SNOW - 3600)) $D1 'synthetic $21.35 (est)'; spend_line $SNOW $D1 'synthetic $21.36 (est)'; } >"$root/spend-journal"
run $((NOW + 300)); expect "J6 exactly one cent mails" 1 "$(sent)"
case "$(subj 1)" in *"spend on synthetic, which has no daily cap"*) ok ;; *) bad "J6 subject: $(subj 1)" ;; esac
case "$(body 1)" in *'spent $0.01'*) ok ;; *) bad "J6 body: $(body 1)" ;; esac
reset; { spend_line $((SNOW - 3600)) $D1 "$real"; spend_line $SNOW $D1 "$real"; } >"$root/spend-journal"
run $NOW; case "$out" in *"<3>"*) bad "J6 real line: $out" ;; *) ok ;; esac; expect "J6 the gateway's real line twice, nothing spent: no mail" 0 "$(sent)"

# J7 the UTC day roll
reset; { spend_line $((SNOW - 3600 * 13)) $D1 'bedrock $39.00/40'; spend_line $((SNOW - 3600 * 12 + 1200)) $D2 'bedrock $3.00/40'; } >"$root/spend-journal"   # 00:20 of D2: not observable
run $NOW; expect "J7 twenty minutes into the day: not compared" 0 "$(sent)"
{ spend_line $((SNOW - 3600 * 13)) $D1 'bedrock $39.00/40'; spend_line $((SNOW - 3600 * 12)) $D2 'bedrock $0.05/40'; spend_line $((SNOW - 3600 * 11)) $D2 'bedrock $3.00/40'; } >"$root/spend-journal"   # 00:00 and 01:00
run $((NOW + 300)); expect "J7 an hour into the day, against the 00:00 line: mail" 1 "$(sent)"
case "$(body 1)" in *'$2.95 in the 3600s'*) ok ;; *) bad "J7 body: $(body 1)" ;; esac
reset; { spend_line $((SNOW - 3600 * 13)) $D1 'bedrock $39.00/40'; spend_line $((SNOW - 3600 * 11)) $D2 'bedrock $0.01/40'; } >"$root/spend-journal"
run $NOW; expect "J7 yesterday's figure is not compared with today's" 0 "$(sent)"
reset; spend_line $SNOW $D1 'bedrock $39.00/40' >"$root/spend-journal"; run $NOW
expect "J7 one line is never divided by the time since midnight (a restart may have left it only part of the day): no mail" 0 "$(sent)"
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40'; spend_line $SNOW $D1 'bedrock $21.14/40'; } >"$root/spend-journal"; run $NOW
spend_line $((SNOW + 3600)) $D1 'bedrock $21.99/40' >"$root/spend-journal"; run $((NOW + 3600))
expect "J7 one line closes nothing" 1 "$(sent)"; expect "J7 incident kept" 1 "$(states)"

# J14 a provider absent from the base line is a baseline, not spend since midnight
reset; { spend_line $((SNOW - 3600)) $D1 'river $2.00/10'; spend_line $SNOW $D1 'river $2.10/10 bedrock $30.00/40'; } >"$root/spend-journal"
run $NOW; expect "J14 bedrock first appears with 30 dollars: a baseline, no mail" 0 "$(sent)"
# a provider absent from the newest line closes nothing
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40 river $2.00/10'; spend_line $SNOW $D1 'bedrock $21.14/40 river $2.10/10'; } >"$root/spend-journal"; run $NOW
expect "J14 opened" 1 "$(sent)"
{ spend_line $SNOW $D1 'bedrock $21.14/40 river $2.10/10'; spend_line $((SNOW + 3600)) $D1 'river $2.15/10'; } >"$root/spend-journal"; run $((NOW + 3600))
expect "J14 bedrock missing from the newest line: not recovered" 1 "$(sent)"; expect "J14 incident kept" 1 "$(states)"

# an uncapped provider is listed only once it has spent: absent from a same-day base means no spend then
reset; { spend_line $((SNOW - 3600)) $D1 'river $2.00/10'; spend_line $SNOW $D1 'river $2.00/10 synthetic $0.30 (est)'; } >"$root/spend-journal"
run $NOW; expect "J14 synthetic first appears with 30 cents: spend in the hour, mail" 1 "$(sent)"
case "$(subj 1)" in *"spend on synthetic, which has no daily cap"*) ok ;; *) bad "J14 uncapped subject: $(subj 1)" ;; esac
# J17 a provider missing from a line of a LATER UTC day has spent nothing that day: a true recovery; the same day closes nothing
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40 river $2.00/10'; spend_line $SNOW $D1 'bedrock $21.14/40 river $2.10/10'; } >"$root/spend-journal"; run $NOW
spend_line $((SNOW + 3600)) $D1 'river $2.15/10' >"$root/spend-journal"; run $((NOW + 3600))
expect "J17 absent within the same day: nothing closed" 1 "$(sent)"
{ spend_line $((SNOW + 86400)) $D2 'river $0.10/10'; } >"$root/spend-journal"; run $((NOW + 86400))
expect "J17 a later day's line without it: recovered" 2 "$(sent)"
case "$(subj 2)" in recovered*bedrock*) ok ;; *) bad "J17 subject: $(subj 2)" ;; esac
expect "J17 state gone" 0 "$(states)"; run $((NOW + 86700)); expect "J17 silent after" 2 "$(sent)"

# J15 a missing or failing awk is not silent
reset; gw "$(gl 2)" >"$root/gateway-journal"; printf '#!/bin/sh\nexit 3\n' >"$root/bin/awk"; chmod +x "$root/bin/awk"
run $NOW; expect "J15 awk failing: exit status" 1 $rc; expect "J15 no mail from unparsed lines" 0 "$(sent)"
case "$out" in *"<3>"*"cannot parse the model lines"*) ok ;; *) bad "J15 model-down parse not named: $out" ;; esac
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40'; spend_line $SNOW $D1 'bedrock $21.14/40'; } >"$root/spend-journal"
run $NOW; expect "J15 spend: exit status" 1 $rc; case "$out" in *"<3>"*"cannot parse the spend lines"*) ok ;; *) bad "J15 spend parse not named: $out" ;; esac
# the payment alert still fires when only the supply parse is broken
reset; { echo "2026-12-01T10:00:00+0000 host gateway[1]: gateway: the Jev judgment provider refused payment (402, insufficient credits)"; gw "$(gl 2)"; } >"$root/gateway-journal"
run $NOW; expect "J15 the payment mail is still sent when awk fails" 1 "$(sent)"
case "$(subj 1)" in *payment*) ok ;; *) bad "J15 payment subject: $(subj 1)" ;; esac
rm -f "$root/bin/awk"

# J15 a failing grep (exit 2) of either supply read is not silent; "no match" (exit 1, every healthy case) is not a failure.
# The shim fails only the two supply greps and runs the real grep for everything else.
realgrep="$(command -v grep)"
printf '#!/bin/sh\ncase "$*" in *SUPPLY-MODEL-DOWN*|*"spend today"*) exit 2 ;; esac\nexec %s "$@"\n' "$realgrep" >"$root/bin/grep"; chmod +x "$root/bin/grep"
reset; gw "$(gl 2)" >"$root/gateway-journal"
run $NOW; expect "J15 grep failing: exit status" 1 $rc; expect "J15 grep failing: no model mail" 0 "$(sent)"
case "$out" in *"<3>"*"cannot parse the model lines"*) ok ;; *) bad "J15 grep failing: model-down parse not named: $out" ;; esac
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40'; spend_line $SNOW $D1 'bedrock $21.14/40'; } >"$root/spend-journal"
run $NOW; expect "J15 grep failing: spend exit status" 1 $rc; expect "J15 grep failing: no spend mail" 0 "$(sent)"
case "$out" in *"<3>"*"cannot parse the spend lines"*) ok ;; *) bad "J15 grep failing: spend parse not named: $out" ;; esac
rm -f "$root/bin/grep"
# J25 a supply incident's title, detail and day are in the SAME write as the rest of its state: a sed that fails
# when a field is replaced (set_field of title, detail or day) changes nothing about the first record.
realsed="$(command -v sed)"
printf '#!/bin/sh\ncase "$*" in *"/^title=/d"*|*"/^detail=/d"*|*"/^day=/d"*) exit 2 ;; esac\nexec %s "$@"\n' "$realsed" >"$root/bin/sed"; chmod +x "$root/bin/sed"
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
expect "J25 first record: rc with a failing field replace" 0 $rc; expect "J25 first record: one state" 1 "$(states)"
st1="$(ls "$root/state"/*.state | head -n 1)"
case "$(grep '^title=' "$st1" | head -n 1)" in title=?*) ok ;; *) bad "J25 the first write of the state has no title: $(cat "$st1")" ;; esac
case "$(grep '^detail=' "$st1" | head -n 1)" in detail=?*) ok ;; *) bad "J25 the first write of the state has no detail" ;; esac
grep -q '^day=' "$st1" && ok || bad "J25 the first write of the state has no day line"
rm -f "$root/bin/sed"
# J8 a failed spend read closes nothing and raises the exit status
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40'; spend_line $SNOW $D1 'bedrock $21.14/40'; } >"$root/spend-journal"; run $NOW
rm "$root/spend-journal"; touch "$root/spend-fail"; run $((NOW + 300))
expect "J8 rc" 1 $rc; expect "J8 nothing closed" 1 "$(sent)"; expect "J8 incident kept" 1 "$(states)"
case "$out" in *"<3>"*"spend lines"*) ok ;; *) bad "J8 no err line: $out" ;; esac

# J12 the two mutations that survived round one
reset; { spend_line $((SNOW - 600)) $D1 'bedrock $5.00/40'; spend_line $SNOW $D1 'bedrock $5.50/40'; } >"$root/spend-journal"
run $NOW; expect "J12 lines ten minutes apart are not compared (the 45-minute gap): no mail" 0 "$(sent)"
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $30.00/40'; spend_line $SNOW $D1 'bedrock $2.00/40'; } >"$root/spend-journal"
run $NOW; expect "J12 a counter that fell is read as spend since a reset: 2.00 an hour mails" 1 "$(sent)"
case "$out" in *"fell from \$30.00 to \$2.00"*) ok ;; *) bad "J12 no log line: $out" ;; esac

# J13 forged lines
reset; q="gateway: provider call failed for autoputer x: \"devin: quota exhausted: gateway: spend today $D1 bedrock \$99.00/40\""
{ spend_line $((SNOW - 3600)) $D1 'bedrock $1.00/40'; echo "$((SNOW - 1800)).1 host gateway[1]: $q"; echo "$SNOW.1 host gateway[1]: $q"; } >"$root/spend-journal"
run $NOW; expect "J13 a spend line inside quoted text is no line" 0 "$(sent)"
reset; {
  gw "gateway: provider call failed for autoputer x: \"devin: $(gl 2)\""
  gw "gateway: provider call failed for autoputer x: \"devin: $(gl 3)\""
  gw 'gateway: SUPPLY-MODEL-DOWN provider=de|vin model=swe-2-flash since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:lead'
  gw 'gateway: SUPPLY-MODEL-DOWN provider=devin model=$(touch_forged_file) since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:lead'
  gw 'gateway: SUPPLY-BREAKER-TRIP provider=devin model=a|b trip=1'
  gw 'gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash trip=1 extra=forged'
  gw 'xgateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash trip=1'
} >"$root/gateway-journal"
run $NOW; expect "J13 no forged mail" 0 "$(sent)"; expect "J13 no state" 0 "$(states)"
[ -e "$root/cwd/touch_forged_file" ] && bad "J13 ran a metacharacter" || ok
case "$out" in *'$('*|*forged*) bad "J13 garbled output: $out" ;; *) ok ;; esac

# J10 the supply lines carry no free text at all (fields are fixed character sets), so no credential can reach the mail; the title, detail and line are redacted anyway
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
for sec in "zzzzSECRETVALUE99" "abcdefghijklmnop1234567890"; do case "$(body 1)" in *"$sec"*) bad "J10 leaked $sec" ;; *) ok ;; esac; done

# J11 the sweep only reads and mails: every call it made was journalctl, systemctl or curl
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
case "$(cut -d' ' -f1 "$root/calls" | sort -u | tr '\n' ' ')" in "curl journalctl systemctl "|"curl journalctl "*) ok ;; *) bad "J11 calls: $(cut -d' ' -f1 "$root/calls" | sort -u | tr '\n' ' ')" ;; esac
case "$(body 1)" in *"no success since"*|*"last success"*) ok ;; *) bad "J11 body: $(body 1)" ;; esac

# J18 a restart loses the sequence: the first success after it writes an UP with down_since=-,
# which closes the incident; with no incident open it is ignored
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW; expect "J18 opened" 1 "$(sent)"
gw "$(gl 1)" >"$root/gateway-journal"; run $((NOW + 300))
expect "J18 the first-success UP closes the incident: one recovery mail" 2 "$(sent)"; expect "J18 state gone" 0 "$(states)"
case "$(subj 2)" in recovered*"devin/swe-2-flash"*) ok ;; *) bad "J18 subject: $(subj 2)" ;; esac
reset; gw "$(gl 1)" >"$root/gateway-journal"; run $NOW
expect "J18 an UP with no open incident mails nothing" 0 "$(sent)"; expect "J18 and writes no state" 0 "$(states)"

# J19 time order inside one read: the last line for a model decides, per kind of incident
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
{ gw "$(gl 5)"; gw "$(gl 2)"; } >"$root/gateway-journal"; run $((NOW + 300))
expect "J19 UP then DOWN: no recovered mail" 1 "$(sent)"; expect "J19 UP then DOWN: still open" 1 "$(states)"
{ gw "$(gl 2)"; gw "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + 600))
expect "J19 DOWN then UP: closed with one recovery" 2 "$(sent)"; expect "J19 DOWN then UP: state gone" 0 "$(states)"
reset; { gw "$(gl 2)"; gw "$(gl 5)"; } >"$root/gateway-journal"; run $NOW
expect "J19 DOWN then UP, never mailed: no mail at all" 0 "$(sent)"; expect "J19 and no state" 0 "$(states)"
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
{ gw "$(gl 5)"; gw "$(gl 3)"; } >"$root/gateway-journal"; run $((NOW + 300))
expect "J19 UP then TRIP: the UP closes the down incident, the trip adds nothing" 2 "$(sent)"; expect "J19 UP then TRIP: nothing open" 0 "$(states)"

# J20 a model with a down incident and trip lines: one mail, and one UP closes it with a recovered mail
reset; { gw "$(gl 2)"; gw "$(gl 3)"; } >"$root/gateway-journal"; run $NOW; expect "J20 only the down incident mails" 1 "$(sent)"
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 300)); expect "J20 one recovery" 2 "$(sent)"
case "$(subj 2)" in "recovered: "*"has had no success since"*) ok ;; *) bad "J20 subject: $(subj 2)" ;; esac
case "$(body 2)" in *"after its refusals"*) ok ;; *) bad "J20 body: $(body 2)" ;; esac

# J21 a spend incident is not closed by a later day's line until it is an hour into that day, and
# not at all while that line still lists the provider
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40 river $2.00/10'; spend_line $SNOW $D1 'bedrock $21.14/40 river $2.10/10'; } >"$root/spend-journal"; run $NOW
MID=1800057600                                       # the next 00:00 UTC
spend_line $((MID + 1200)) $D2 'river $0.10/10' >"$root/spend-journal"; run $((NOW + 100))
expect "J21 twenty minutes into the next day, not listing it: still open" 1 "$(states)"; expect "J21 no mail" 1 "$(sent)"
spend_line $((MID + 5400)) $D2 'bedrock $30.00/40 river $0.20/10' >"$root/spend-journal"; run $((NOW + 200))
expect "J21 a later day's line that lists the provider closes nothing by itself" 1 "$(states)"
spend_line $((MID + 3600)) $D2 'river $0.20/10' >"$root/spend-journal"; run $((NOW + 300))
expect "J21 an hour into the day, not listing it: recovered" 0 "$(states)"; expect "J21 one recovery mail" 2 "$(sent)"

# J22 a dead model probed every six hours for three days: exactly one reminder a day
reset; gw "$(gl 2)" >"$root/gateway-journal"
for k in 0 1 2 3 4 5 6 7 8 9 10 11 12; do run $((NOW + k * 21600)); done
expect "J22 an alert and one reminder a day for 72 hours" 4 "$(sent)"; expect "J22 open" 1 "$(states)"

# J23 the window the sweep reads is under the 15 minutes a sequence needs before its first DOWN line:
# a DOWN and its UP in one read are then a recovery inside one sweep gap
w="$(grep -o 'ALERT_PAYMENT_WINDOW:-[0-9]*min' "$SCRIPT" | head -n 1 | grep -o '[0-9]*')"
[ -n "$w" ] && [ "$w" -lt 15 ] && ok || bad "J23 the gateway window is [$w] minutes, not under 15"

# J24 the four ids of the catalogue that carry a tilde, a colon, a capital or a dot; each opens and
# closes exactly its own down and trip incident, once under the awk on PATH ("system": BSD awk on a
# Mac, mawk or gawk on Linux, whatever PATH gives) and once more under a gawk shim when gawk is
# installed (which is the same binary again where the system awk already is gawk). Each pass PRINTS
# the awk it used, so a CI log shows which implementations ran. J24 only checks the model and
# up name parse; the spend arithmetic runs under the system awk alone (J1 to J23).
IDS="openrouter|~recursive/flint-latest:free openrouter|meta/muse-ember-1.1:free synthetic|hf:thinkingmachines/Inkling-2-Mini opencode-go|subq-savant-1.4-free"
mline() { gl "$1" | sed -e "s#provider=devin model=swe-2-flash#provider=$2 model=$3#"; } # a golden line for another model
shaof() { if command -v sha256sum >/dev/null 2>&1; then printf '%s' "$1" | sha256sum | cut -d' ' -f1; else printf '%s' "$1" | shasum -a 256 | cut -d' ' -f1; fi; }
awks="system"; command -v gawk >/dev/null 2>&1 && awks="system gawk"
for A in $awks; do
  rm -f "$root/bin/awk"; [ "$A" = gawk ] && { printf '#!/bin/sh\nexec gawk "$@"\n' >"$root/bin/awk"; chmod +x "$root/bin/awk"; }
  used="$(PATH="$root/bin:$PATH" awk --version 2>/dev/null | head -n 1)"
  [ -n "$used" ] || used="$(PATH="$root/bin:$PATH" awk -W version 2>/dev/null | head -n 1)"
  [ -n "$used" ] || used="no version flag (BSD awk or mawk)"
  echo "J24 pass [$A] awk: $used"
  reset
  for id in $IDS; do
    p="${id%%|*}"; m="${id#*|}"; k="$p/$m"
    { gw "$(mline 2 "$p" "$m")"; gw "$(mline 3 "$p" "$m")"; } >>"$root/gateway-journal" # the trip line beside it adds nothing
  done
  run $NOW; expect "J24 [$A] rc" 0 $rc
  expect "J24 [$A] four incidents (a down for each of four ids; the trip lines mail nothing), four mails" 4 "$(sent)"; expect "J24 [$A] four states" 4 "$(states)"
  n=0
  for id in $IDS; do
    p="${id%%|*}"; m="${id#*|}"; k="$p/$m"
    for kind in down; do
      [ -f "$root/state/$(shaof "supply:$kind:$k").state" ] && ok || bad "J24 [$A] no state file named for supply:$kind:$k"
    done
    all=""; for i in 1 2 3 4; do case "$(subj $i)" in *"$k "*|*"$k") all="$all$i " ;; esac; done
    cnt=$(printf '%s' "$all" | wc -w | tr -d ' '); expect "J24 [$A] $k: one mail names exactly it in the subject" 1 "$cnt"
    for i in $all; do
      case "$(body $i)" in *"$k"*) ok ;; *) bad "J24 [$A] body $i lacks [$k]: $(body $i)" ;; esac
      case "$(subj $i)$(body $i)" in *"[redacted]"*) bad "J24 [$A] $k mangled by redaction: $(subj $i) $(body $i)" ;; *) ok ;; esac
    done
  done
  # one UP closes only its own incidents
  p="${IDS%% *}"; p="${p%%|*}"; m="${IDS%% *}"; m="${m#*|}"
  gw "$(mline 5 "$p" "$m")" >"$root/gateway-journal"; run $((NOW + 300))
  expect "J24 [$A] one UP: one recovered mail" 5 "$(sent)"; expect "J24 [$A] one UP: three states left" 3 "$(states)"
  case "$(subj 5)" in *"recovered: "*"$p/$m"*) ok ;; *) bad "J24 [$A] recovered subject: $(subj 5)" ;; esac
  for id in ${IDS#* }; do
    p="${id%%|*}"; m="${id#*|}"
    gw "$(mline 5 "$p" "$m")" >"$root/gateway-journal"; run $((NOW + 600))
  done
  expect "J24 [$A] every UP closes its own: all mails" 8 "$(sent)"; expect "J24 [$A] nothing open" 0 "$(states)"
  # two models that differ only in case, or in : against /, are two incidents and two state files
  reset
  { gw "$(mline 2 synthetic hf:thinkingmachines/Inkling-2-Mini)"; gw "$(mline 2 synthetic hf:thinkingmachines/inkling-2-mini)"; gw "$(mline 2 synthetic hf/thinkingmachines/Inkling-2-Mini)"; } >"$root/gateway-journal"
  run $NOW; expect "J24 [$A] case and : / spellings are three incidents" 3 "$(states)"; expect "J24 [$A] three mails" 3 "$(sent)"
done
rm -f "$root/bin/awk"

# ---- Cut k7: model ids are never "[redacted]"; trips never mail (K1..K7) ----
# K3 every id of the catalogue, read from catalog.go, through the mail path: alert, reminder, recovered.
pairs="$(awk '/^\t\t\tID:/ { match($0, /"[^"]+"/); id = substr($0, RSTART + 1, RLENGTH - 2) } /^\t\t\tProvider:/ { match($0, /"[^"]+"/); print substr($0, RSTART + 1, RLENGTH - 2) "|" id }' "$HERE/../internal/modelcatalog/catalog.go")"
npairs="$(printf '%s\n' "$pairs" | grep -c .)"
[ "$npairs" -ge 20 ] && ok || bad "K3 read only $npairs catalogue ids"
dline() { echo "gateway: SUPPLY-MODEL-DOWN provider=$1 model=$2 since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:lead,selfdev:fallback"; }
uline() { echo "gateway: SUPPLY-MODEL-UP provider=$1 model=$2 down_since=2026-12-08T05:27:45Z refusals=16"; }
tline() { echo "gateway: SUPPLY-BREAKER-TRIP provider=$1 model=$2 trip=1"; }
shaof() { if command -v sha256sum >/dev/null 2>&1; then printf '%s' "$1" | sha256sum | cut -d' ' -f1; else printf '%s' "$1" | shasum -a 256 | cut -d' ' -f1; fi; }
RUN_ENV="ALERT_SEND_BUDGET_SECS=100000"; reset; : >"$root/gateway-journal"
for pr in $pairs; do gw "$(dline "${pr%%|*}" "${pr#*|}")" >>"$root/gateway-journal"; gw "$(tline "${pr%%|*}" "${pr#*|}")" >>"$root/gateway-journal"; done
run $NOW; expect "K3 rc" 0 $rc; expect "K3 one alert per catalogue id (trips add none)" "$npairs" "$(sent)"
rm "$root/gateway-journal"; run $((NOW + 86400 + 100)); expect "K3 one reminder per id" "$((npairs * 2))" "$(sent)"
: >"$root/gateway-journal"; for pr in $pairs; do gw "$(uline "${pr%%|*}" "${pr#*|}")" >>"$root/gateway-journal"; done
run $((NOW + 86400 + 400)); expect "K3 one recovered mail per id" "$((npairs * 3))" "$(sent)"; expect "K3 nothing open" 0 "$(states)"
nred=0
for i in $(seq 1 "$((npairs * 3))"); do
  case "$(subj $i)$(body $i)" in *"[redacted]"*) nred=$((nred + 1)); echo "K3 redacted in mail $i: $(subj $i)" ;; esac
done
expect "K3 no mail holds [redacted]" 0 "$nred"
idx=0
for pr in $pairs; do
  idx=$((idx + 1)); k="${pr%%|*}/${pr#*|}"; m="${pr#*|}"
  # the mails go out in the order of the sorted incident lines, so find each id's mails by its subject
  found=0
  for i in $(seq 1 "$npairs"); do case "$(subj $i)" in *"model $k has had no success since"*) found=$i ;; esac; done
  [ "$found" != 0 ] && ok || bad "K3 no alert subject for $k"
  [ "$found" != 0 ] && case "$(body $found)" in *"Model $k: last refusal"*"model=$m since="*) ok ;; *) bad "K3 alert headline or evidence for $k: $(body $found)" ;; esac
  found=0; for i in $(seq $((npairs + 1)) $((npairs * 2))); do case "$(subj $i)" in "still failing: model supply: model $k has"*) found=$i ;; esac; done
  [ "$found" != 0 ] && ok || bad "K3 no reminder subject for $k"
  [ "$found" != 0 ] && case "$(body $found)" in *"Model $k: last refusal"*"model=$m since="*) ok ;; *) bad "K3 reminder body for $k" ;; esac
  found=0; for i in $(seq $((npairs * 2 + 1)) $((npairs * 3))); do case "$(subj $i)" in "recovered: model supply: model $k has"*) found=$i ;; esac; done
  [ "$found" != 0 ] && ok || bad "K3 no recovered subject for $k"
done

# K4 a credential in a field of the same line as a long id is redacted; the id is kept
reset
gw "gateway: SUPPLY-MODEL-DOWN provider=opencode-go model=iceman-contributor-free since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=sk-abcdefghijklmnop1234,default:lead" >"$root/gateway-journal"
run $NOW; expect "K4 one mail" 1 "$(sent)"
case "$(subj 1)$(body 1)" in *"sk-abcdefghijklmnop1234"*) bad "K4 a credential leaked" ;; *) ok ;; esac
case "$(body 1)" in *"opencode-go/iceman-contributor-free"*"model=iceman-contributor-free"*) ok ;; *) bad "K4 the id was mangled: $(body 1)" ;; esac
case "$(body 1)" in *"[redacted]"*) ok ;; *) bad "K4 the credential was not replaced: $(body 1)" ;; esac
# K5 a token that embeds the id is still redacted, in the evidence; the line MATCHES DOWN_PATTERN (no "="),
# so an incident opens and the test is not vacuous; the id the incident is about is kept
reset
gw "gateway: SUPPLY-MODEL-DOWN provider=opencode-go model=iceman-contributor-free since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=Zopencode-go/iceman-contributor-free,iceman-contributor-free-Z,x:opencode-go/iceman-contributor-free" >"$root/gateway-journal"
run $NOW; expect "K5 the line opens one incident and one mail" 1 "$(sent)"
case "$(subj 1)" in *"model opencode-go/iceman-contributor-free has had"*) ok ;; *) bad "K5 subject lost the id: $(subj 1)" ;; esac
case "$(body 1)" in *"pools=Zopencode-go/iceman"*|*"free,iceman-contributor-free-Z"*) bad "K5 an id embedded in a token was kept: $(body 1)" ;; *) ok ;; esac
case "$(body 1)" in *"[redacted],iceman-contributor-free-Z,x:opencode-go/iceman-contributor-free"*) ok ;; *) bad "K5 embedded tokens not redacted, boundary id kept: $(body 1)" ;; esac
# K5 direct: the exemption swaps an id at token boundaries only, and leaves keyword rules whole
eval "$(sed -n '/^ci()/,/^}/p;/^redact_init()/,/^}/p;/^redact()/,/^}/p;/^redact_ids()/,/^}/p' "$SCRIPT")"; redact_init
LONG=opencode-go/iceman-contributor-free
got="$(printf 'a %s, b\n' "$LONG" | redact_ids "$LONG")"; expect "K5 id at boundaries kept" "a $LONG, b" "$got"
got="$(printf 'model=%s since\n' "$LONG" | redact_ids "$LONG")"; expect "K5 model= prefix kept" "model=$LONG since" "$got"
got="$(printf 'x%s %s-y z=%s\n' "$LONG" "$LONG" "$LONG" | redact_ids "$LONG")"; expect "K5 embedded ids redacted" "[redacted] [redacted] [redacted]" "$got"
got="$(printf '%s %s %s\n' "$LONG" "$LONG" "$LONG" | redact_ids "$LONG")"; expect "K5 adjacent ids all kept" "$LONG $LONG $LONG" "$got"
got="$(printf 'token: abc123 key=hunter2\n' | redact_ids token key "x/token")"; case "$got" in *abc123*|*hunter2*) bad "K5 an id that is a keyword defeated the rule: $got" ;; *) ok ;; esac
got="$(printf 'api key: abc123 monkey=hunter2 Authorization: Bearer abcdefghijklmnop12\n' | redact_ids key monkey)"; case "$got" in *abc123*|*hunter2*|*abcdefghijklmnop12*) bad "K5 keyword rule defeated: $got" ;; *) ok ;; esac
got="$(printf '%s sk-abcdefghijklmnopqrst1234\n' "$LONG" | redact_ids "$LONG")"; expect "K5 credential beside a long id" "$LONG [redacted]" "$got"
got="$(printf 'plain text\n' | redact_ids)"; expect "K5 no ids is redact" "plain text" "$got"

# K6 / K7 state files the deployed version left on the host
mkstate() { # key kind name since first last_seen mailed title detail
  local f="$root/state/$(shaof "$1").state"
  printf 'key=%s\nkind=%s\nname=%s\nsince=%s\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=%s\ndetail=%s\nday=\n' "$1" "$2" "$3" "$4" "$5" "$6" "$7" "$8" "$9" >"$f"
  printf '%s\n' "${EVTEXT:-evidence}" >"${f%.state}.evidence"
}
LNAME=opencode-go/iceman-contributor-free
reset
mkstate "supply:trip:$LNAME" supply "trip:$LNAME" 2026-12-09T14:00:00Z $((NOW - 3600)) $((NOW - 60)) $((NOW - 3600)) "model supply: the breaker for [redacted] tripped" "The circuit breaker for model $LNAME tripped"
mkstate "supply:trip:devin/*" supply "trip:devin/*" 2026-12-09T14:00:00Z $((NOW - 90000)) $((NOW - 60)) 0 "model supply: breakers of models not in the catalog tripped on devin" "x"
gw "$(gl 3)" >"$root/gateway-journal"
run $NOW; expect "K6 rc" 0 $rc; expect "K6 old trip states: no mail on the first sweep (even one due for a reminder, or unmailed)" 0 "$(sent)"
expect "K6 old trip states are gone" 0 "$(states_all)"
run $((NOW + 300)); expect "K6 and the next sweep" 0 "$(sent)"
# K7/K8 an old down state (no form=2): its title, detail and evidence are regenerated wholly from its name, never
# patched. The real old form of a name whose blanked run ended before ":free" is "model [redacted]:free".
old_down() { # name mailed
  mkstate "supply:down:$1" supply "down:$1" 2026-12-09T13:58:22Z $((NOW - 3600)) $((NOW - 60)) "$2" "model supply: model [redacted]:free has had no success since 2026-12-09T13:58:22Z" "Model [redacted]:free: last refusal seen at x; no success seen since y (3 refusals since then, none-since-start). The catalogue lists it as: [redacted]"
}
for LNAME in openrouter/thinkingmachines/inkling-2-small:free opencode-go/iceman-contributor-free; do
  reset; EVTEXT="2026-12-09T14:14:11+00:00 host gateway[1]: gateway: SUPPLY-MODEL-DOWN provider=openrouter [redacted]:free since=2026-12-09T13:58:22Z minutes=15 refusals=3 last_success=none-since-start pools=default:lead"
  old_down "$LNAME" $((NOW - 3600)); unset EVTEXT
  rm -f "$root/gateway-journal"
  run $NOW; expect "K7 [$LNAME] first sweep: nothing due, no mail" 0 "$(sent)"; expect "K7 still open" 1 "$(states)"
  run $((NOW - 3600 + 86400 + 10)); expect "K7 [$LNAME] the reminder that is due comes once" 1 "$(sent)"
  case "$(subj 1)$(body 1)" in *"[redacted]"*|*":free:free"*) bad "K7 [$LNAME] the reminder carries [redacted] or a doubled suffix: $(subj 1) $(body 1)" ;; *) ok ;; esac
  case "$(subj 1)" in "still failing: model supply: model $LNAME has had no success since 2026-12-09T13:58:22Z") ok ;; *) bad "K7 [$LNAME] reminder subject: $(subj 1)" ;; esac
  case "$(body 1)" in *"Model $LNAME: "*"previous alert version"*) ok ;; *) bad "K7 [$LNAME] reminder body: $(body 1)" ;; esac
  gw "$(uline "${LNAME%%/*}" "${LNAME#*/}")" >"$root/gateway-journal"; run $((NOW + 86400 + 100))
  expect "K7 [$LNAME] recovered mail" 2 "$(sent)"
  case "$(subj 2)$(body 2)" in *"[redacted]"*|*":free:free"*) bad "K7 [$LNAME] recovered carries [redacted] or a doubled suffix: $(subj 2) $(body 2)" ;; *) ok ;; esac
  case "$(subj 2)" in "recovered: model supply: model $LNAME has had no success since 2026-12-09T13:58:22Z") ok ;; *) bad "K7 [$LNAME] recovered subject: $(subj 2)" ;; esac
  expect "K7 [$LNAME] closed" 0 "$(states)"
  # never mailed (mailed=0): the first sweep sends it once, clean
  reset; old_down "$LNAME" 0
  run $NOW; expect "K7 [$LNAME] unmailed old down state: one mail" 1 "$(sent)"
  case "$(subj 1)$(body 1)" in *"[redacted]"*|*":free:free"*) bad "K7 [$LNAME] unmailed carries [redacted] or a doubled suffix" ;; *) ok ;; esac
  # the repair marks the state: every state of this version carries form=2, and a marked state is not rewritten
  grep -q '^form=2$' "$root/state/$(shaof "supply:down:$LNAME").state" && ok || bad "K8 [$LNAME] a repaired state has no form=2"
done
# K8 a NEW state (form=2) holding a genuinely redacted credential is byte-identical across carried sweeps
reset
gw "gateway: SUPPLY-MODEL-DOWN provider=opencode-go model=iceman-contributor-free since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=sk-abcdefghijklmnop1234,default:lead" >"$root/gateway-journal"
run $NOW; expect "K8 new state: one mail" 1 "$(sent)"
st8="$root/state/$(shaof "supply:down:opencode-go/iceman-contributor-free").state"
grep -q '^form=2$' "$st8" && ok || bad "K8 a new state has no form=2"
h1="$(cat "$st8" "${st8%.state}.evidence" | shasum | cut -d' ' -f1)"
rm "$root/gateway-journal"; run $((NOW + 300)); run $((NOW + 600))
h2="$(cat "$st8" "${st8%.state}.evidence" | shasum | cut -d' ' -f1)"
expect "K8 a new state with a redacted credential is left byte-identical" "$h1" "$h2"
case "$(cat "${st8%.state}.evidence")" in *"pools=[redacted],default:lead"*) ok ;; *) bad "K8 the credential mark was lost: $(cat "${st8%.state}.evidence")" ;; esac
# K9 a bare id of 28 characters (no dot, colon or tilde): kept in the evidence line too
reset; B28=abcdefghijklmnopqrstuvwxyzab
gw "gateway: SUPPLY-MODEL-DOWN provider=px model=$B28 since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:lead" >"$root/gateway-journal"
run $NOW; expect "K9 one mail" 1 "$(sent)"
case "$(subj 1)$(body 1)" in *"[redacted]"*) bad "K9 a 28-character bare id was blanked: $(body 1)" ;; *) ok ;; esac
case "$(body 1)" in *"provider=px model=$B28 since="*) ok ;; *) bad "K9 evidence lacks the id: $(body 1)" ;; esac

echo "host alerts: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
