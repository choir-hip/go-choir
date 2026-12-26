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
#  J4  a trip line sends no mail; later trips of one sequence mail again; a
#      second catalogued model does not mail; uncatalogued names are not one
#      incident per provider (no name in the mail, the count in it); a silence ends
#      a trip incident (only the UP line or 7 days with no line at all may)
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
#  J19 an UP then a DOWN or TRIP in one read closes the incident and loses the later line; DOWN
#      then UP does not close; a never-mailed DOWN then UP mails
#  J20 one UP for a model with a down and a trip incident closes one of them, or the mails do
#      not say which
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
#  J24 a catalogue id with a colon, a capital, a dot or a slash in it (the four ids
#      synthetic/hf:thinkingmachines/Inkling-2-Mini, synthetic/hf:deepseek-ai/DeepSeek-V4.1-Flash-1017,
#      opencode-go/deepseek-v4.1-flash, bedrock/us.anthropic.claude-haiku-5-5)
#      is not read from the gateway's DOWN, TRIP or UP line, or is read with another
#      name, or is redacted or mangled in a mail, or two such models share an incident
#      or a state file, or a DOWN then UP of one does not open and close exactly its own
set -u
HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/node-b-host-alerts"
# catalog_keys: every "provider/model" of the catalogue source (the ID and Provider lines of SupportedModels), one a line.
# A Go test (TestSweepCatalogueReaderEqualsTheCatalogue) holds this reader to the catalogue itself.
catalog_keys() {
  awk '/^[ \t]+ID:[ \t]+"/ { match($0, /"[^"]*"/); id = substr($0, RSTART + 1, RLENGTH - 2); next }
       /^[ \t]+Provider:[ \t]+"/ { if (id != "") { match($0, /"[^"]*"/); print substr($0, RSTART + 1, RLENGTH - 2) "/" id; id = "" } }' "$HERE/../internal/modelcatalog/catalog.go" | sort -u
}
if [ -n "${CATALOG_KEYS_ONLY:-}" ]; then catalog_keys; exit 0; fi

# The suite is a list of independent sections (each starts from a reset host), and it runs them in parallel: the
# outer run starts ALERT_TEST_SHARDS copies of this file (default: the CPU count, at most 8), each with its own
# temporary host, and each copy takes the next section no other copy has taken (Bash set -C / O_CREAT|O_EXCL is the claim; avoid mkdir because Ubuntu 26.04 uutils coreutils 0.8.0 exits 0 on EEXIST under contention, uutils/coreutils#13970). The run
# fails unless every copy reported, every copy saw the same number of sections and every section ran exactly once.
# A new section is wrapped in "if section; then ... fi"; anything two sections share goes above the first one.
if [ -z "${ALERT_TEST_CLAIMS:-}" ]; then
  shards="${ALERT_TEST_SHARDS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)}"
  case "$shards" in ""|0*|*[!0-9]*) echo "host alerts: ALERT_TEST_SHARDS must be a positive number, got [$shards]" >&2; exit 2 ;; esac
  [ "$shards" -le 8 ] || [ -n "${ALERT_TEST_SHARDS:-}" ] || shards=8
  work="$(mktemp -d)" || exit 1; mkdir "$work/claims" || exit 1
  pids=()
  trap '[ "${#pids[@]}" -eq 0 ] || kill "${pids[@]}" 2>/dev/null; rm -rf "$work"' EXIT
  trap 'exit 130' INT; trap 'exit 143' TERM
  for ((i = 0; i < shards; i++)); do
    ALERT_TEST_CLAIMS="$work/claims" "$BASH" "$HERE/$(basename "$0")" >"$work/$i.out" 2>&1 &
    pids+=("$!")
  done
  passed=0; failed=0; total=""; ran_total=0; broken=0
  for ((i = 0; i < shards; i++)); do
    wait "${pids[$i]}"; status=$?
    grep -v '^@shard ' "$work/$i.out"
    read -r mark p f s r <<<"$(grep '^@shard ' "$work/$i.out" | tail -n 1)"
    if [ "${mark:-}" != "@shard" ]; then echo "FAIL: shard $i ended (status $status) without its report"; broken=1; continue; fi
    for v in "$p" "$f" "$s" "$r"; do
      case "$v" in ""|0?*|*[!0-9]*) echo "FAIL: shard $i reported [$p $f $s $r], not four counts"; broken=1; continue 2 ;; esac
    done
    [ "$status" = 0 ] || [ "$f" != 0 ] || { echo "FAIL: shard $i exited $status with no failed check"; broken=1; }
    [ -z "$total" ] && total="$s"
    [ "$s" = "$total" ] || { echo "FAIL: shard $i saw $s sections, another saw $total"; broken=1; }
    passed=$((passed + p)); failed=$((failed + f)); ran_total=$((ran_total + r))
  done
  pids=()
  [ -n "$total" ] && [ "$total" -gt 0 ] && [ "$ran_total" = "$total" ] || { echo "FAIL: $ran_total of ${total:-no} sections ran"; broken=1; }
  echo "host alerts: $passed passed, $failed failed"
  [ "$failed" -eq 0 ] && [ "$broken" -eq 0 ]
  exit
fi
[ -d "$ALERT_TEST_CLAIMS" ] || { echo "host alerts: ALERT_TEST_CLAIMS is not an existing directory: [$ALERT_TEST_CLAIMS] (unset it to run the suite)" >&2; exit 2; }
sections=0; ran=0
section() {
  local claimed=1
  sections=$((sections + 1))
  set -C
  { : >"$ALERT_TEST_CLAIMS/$sections"; } 2>/dev/null && claimed=0
  set +C
  [ "$claimed" -eq 0 ] && ran=$((ran + 1))
}
pass=0; fail=0
ok() { pass=$((pass + 1)); }
bad() { fail=$((fail + 1)); echo "FAIL: $1"; }
root="$(mktemp -d)"; trap 'rm -rf "$root"' EXIT
trap 'exit 130' INT; trap 'exit 143' TERM
mkdir -p "$root/bin" "$root/state" "$root/sent" "$root/cwd"; touch "$root/cwd/aaa.service" "$root/cwd/bbb"
echo 'X-Internal-Token: fake-test-credential' >"$root/header"

{ echo "#!$BASH"; cat <<'EOS'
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
} >"$root/bin/systemctl"
{ echo "#!$BASH"; cat <<'EOS'
R="${FAKE_ROOT:?}"
has() { local w; for w in "${@:2}"; do [ "$w" = "$1" ] && return 0; done; return 1; }
has --no-pager "$@" && has -o "$@" || { echo "fake journalctl: missing --no-pager/-o" >&2; exit 64; }
case "$*" in
  *"-u go-choir-gateway.service"*"-g gateway: SUPPLY-"*)
    # The bounded supply read: --since @epoch (or -10min) with a grep, as journalctl --grep does. Lines older than the
    # journal's retention ($R/retention-start, an epoch) are gone. With nothing to show journalctl says so and exits 1.
    echo "journalctl supply $*" >>"$R/calls"
    [ -f "$R/no-grep" ] && { echo "journalctl: invalid option -- 'g'" >&2; exit 1; }
    [ -f "$R/journal-fail" ] && { echo "journal read failed" >&2; exit 1; }
    since=""; prev=""; for a in "$@"; do [ "$prev" = --since ] && since="$a"; prev="$a"; done
    case "$since" in -10min) lo=$((ALERT_NOW - 600)) ;; @[0-9]*) lo="${since#@}" ;; *) echo "fake journalctl: supply needs --since -10min or @epoch" >&2; exit 64 ;; esac
    ret="$(cat "$R/retention-start" 2>/dev/null || echo 0)"; [ "$lo" -ge "$ret" ] || lo="$ret"
    : >"$R/supply-out"
    [ -f "$R/gateway-journal" ] && while IFS= read -r l; do
      case "$l" in
        "@@NOW@@ "*) e="$ALERT_NOW"; l="${l#@@NOW@@ }" ;;
        "@@AT"*) e="${l#@@AT}"; e="${e%%@@*}"; l="${l#*@@ }" ;;
        *) e="$ALERT_NOW" ;;
      esac
      case "$l" in *SUPPLY-*) ;; *) continue ;; esac
      [ "$e" -ge "$lo" ] && [ "$e" -le "$ALERT_NOW" ] || continue
      printf '%s %s\n' "$(date -u -d "@$e" +%Y-%m-%dT%H:%M:%S+0000 2>/dev/null || date -u -r "$e" +%Y-%m-%dT%H:%M:%S+0000)" "$l"
    done <"$R/gateway-journal" >"$R/supply-out"
    if [ -s "$R/supply-out" ]; then cat "$R/supply-out"; exit 0; fi
    echo "-- No entries --"; exit 1 ;;
  *"-u go-choir-gateway.service"*-g*)
    echo "journalctl spend $*" >>"$R/calls"
    has --since "$@" && has -150min "$@" && has short-unix "$@" || { echo "fake journalctl: spend needs --since -150min -o short-unix" >&2; exit 64; }
    [ -f "$R/spend-fail" ] && { echo "spend read failed" >&2; exit 1; }
    cat "$R/spend-journal" 2>/dev/null ;;
  *"-u go-choir-gateway.service"*)
    echo "journalctl gateway $*" >>"$R/calls"
    has --since "$@" || { # the head read: the oldest entry the journal holds for the unit (a cheap read, closed by head)
      [ -f "$R/journal-fail" ] && exit 1
      echo "$(cat "$R/retention-start" 2>/dev/null || echo 0).000000 host gateway[1]: first entry"; exit 0; }
    since=""; prev=""; for a in "$@"; do [ "$prev" = --since ] && since="$a"; prev="$a"; done
    case "$since" in -10min) lo=$((ALERT_NOW - 600)) ;; *) echo "fake journalctl: an unfiltered read of a long span is refused (only the 10-minute payment read has no grep)" >&2; exit 64 ;; esac
    [ -f "$R/journal-fail" ] && { echo "journal read failed" >&2; exit 1; }
    # A line that starts "@@NOW@@" is stamped with the sweep's own time, "@@AT<epoch>@@" with that time; both are kept only
    # inside --since .. now, as journalctl does. Any other line (payment lines, ordinary traffic) passes as written.
    [ -f "$R/gateway-journal" ] && while IFS= read -r l; do
      case "$l" in
        "@@NOW@@ "*) e="$ALERT_NOW"; l="${l#@@NOW@@ }" ;;
        "@@AT"*) e="${l#@@AT}"; e="${e%%@@*}"; l="${l#*@@ }" ;;
        *) printf '%s\n' "$l"; continue ;;
      esac
      [ "$e" -ge "$lo" ] && [ "$e" -le "$ALERT_NOW" ] || continue
      printf '%s %s\n' "$(date -u -d "@$e" +%Y-%m-%dT%H:%M:%S+0000 2>/dev/null || date -u -r "$e" +%Y-%m-%dT%H:%M:%S+0000)" "$l"
    done <"$R/gateway-journal"
    true ;;
  *"-u go-choir-paper-liveness-probe"*)
    echo "journalctl paper $*" >>"$R/calls"
    [ -f "$R/paper-journal-fail" ] && { echo "paper journal read failed" >&2; exit 1; }
    if [ -s "$R/paper-journal" ]; then cat "$R/paper-journal"; exit 0; fi
    echo "-- No entries --"; exit 1 ;;
  *"-u "*)
    prev=""; for a in "$@"; do [ "$prev" = "-u" ] && echo "journalctl unit $a" >>"$R/calls"; prev="$a"; done
    has -n "$@" && has 15 "$@" || { echo "fake journalctl: unit tail needs -n 15" >&2; exit 64; }
    [ -f "$R/unit-journal-fail" ] && exit 1
    cat "$R/unit-journal" 2>/dev/null ;;
  *) exit 64 ;;
esac
exit 0
EOS
} >"$root/bin/journalctl"
{ echo "#!$BASH"; cat <<'EOS'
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
} >"$root/bin/curl"
chmod +x "$root/bin/"*

# flock: the sweep serialises on it. A stock macOS has none (the Homebrew one was on PATH where this suite last ran there);
# the fake locks the open file description of the given fd with perl's flock, which serialises as the real one does.
FLOCKBIN=flock
if ! command -v flock >/dev/null 2>&1 || [ -n "${FORCE_FAKE_FLOCK:-}" ]; then
  cat >"$root/bin/flock" <<'EOS'
#!/usr/bin/env perl
use Fcntl qw(:flock);
my ($nb, $fd) = (0, undef);
for (@ARGV) { if ($_ eq '-n') { $nb = 1 } elsif (/^\d+$/) { $fd = $_ } }
open(my $f, ">&=", $fd) or exit 1;
flock($f, LOCK_EX | ($nb ? LOCK_NB : 0)) or exit 1;
exit 0;
EOS
  chmod +x "$root/bin/flock"; FLOCKBIN="$root/bin/flock"
fi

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
reset() { rm -rf "$root/sent" "$root/state"; mkdir -p "$root/sent" "$root/state"; rm -f "$root/failed" "$root/gateway-journal" "$root/spend-journal" "$root/spend-fail" "$root/curl-code" "$root/curl-exit" "$root"/ts.* "$root"/props.* "$root"/props-fail.* "$root/unit-journal" "$root/curl-kill" "$root/systemctl-fail" "$root/systemctl-warn" "$root/accepted" "$root/no-grep" "$root/retention-start" "$root/supply-out" "$root/journal-fail" "$root/unit-journal-fail" "$root/calls" "$root"/show-fail.* "$root/paper-journal" "$root/paper-journal-fail"; }
subj() { jq -r .subject "$root/sent/$1.json"; }
body() { jq -r .body "$root/sent/$1.json"; }
expect() { # name want got
  if [ "$2" = "$3" ]; then ok; else bad "$1: want [$2] got [$3]"; fi
}
failed_unit() { printf '%s loaded failed failed desc\n' "$1" >>"$root/failed"; printf '%s' "$2" >"$root/ts.$1"; }

# B13 healthy
# Helpers and fixtures used by more than one section (each section is otherwise independent).
GOLD="$HERE/testdata/gateway-supply-lines.golden"
GL_POOL_DOWN="$(grep '^gateway: SUPPLY-POOL-DOWN ' "$GOLD" | head -n 1)"
GL_POOL_UP="$(grep '^gateway: SUPPLY-POOL-UP ' "$GOLD" | head -n 1)"
GL_CREDIT_LOW="$(grep '^gateway: SUPPLY-CREDIT-LOW ' "$GOLD" | head -n 1)"
GL_CREDIT_OK="$(grep '^gateway: SUPPLY-CREDIT-OK ' "$GOLD" | head -n 1)"
GL_CREDIT_UNKNOWN="$(grep '^gateway: SUPPLY-CREDIT-UNKNOWN ' "$GOLD" | head -n 1)"
# gl N: the six logical supply lines of the golden file by content (the file
# also holds the pool and credit format lines below).
gl() {
  case "$1" in
    1) grep '^gateway: SUPPLY-MODEL-UP .*down_since=-' "$GOLD" | head -n 1 ;;
    2) grep '^gateway: SUPPLY-MODEL-DOWN ' "$GOLD" | head -n 1 ;;
    3) grep '^gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash ' "$GOLD" | head -n 1 ;;
    4) grep '^gateway: SUPPLY-BREAKER-TRIP provider=devin model=\* ' "$GOLD" | head -n 1 ;;
    5) grep '^gateway: SUPPLY-MODEL-UP .*down_since=2026' "$GOLD" | head -n 1 ;;
    6) grep '^gateway: spend today ' "$GOLD" | head -n 1 ;;
    *) sed -n "$1p" "$GOLD" ;;
  esac
}
gw() { echo "@@NOW@@ host gateway[1]: $1"; }                       # a journal line stamped with the sweep's own time
gwat() { echo "@@AT$1@@ host gateway[1]: $2"; }                 # a journal line at a chosen epoch (a trip line seen in two windows is counted once)
isoz() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%S+0000 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%S+0000; }
shaof() { if command -v sha256sum >/dev/null 2>&1; then printf '%s' "$1" | sha256sum | cut -d' ' -f1; else printf '%s' "$1" | shasum -a 256 | cut -d' ' -f1; fi; }
# the hold the script keeps an incident open after an UP line, read from the script itself
HOLD="$(sed -n 's/^SUPPLY_UP_HOLD_SECS=\([0-9]*\).*/\1/p' "$SCRIPT" | head -n 1)"
SNOW=1800014400                                    # 12:00:00 UTC of its day
spend_line() { # epoch day providers...
  local e="$1" d="$2"; shift 2
  echo "$e.123456 host gateway[1]: 2026/12/08 22:00:02 gateway: spend today $d $*"
}
ordinary() { for i in 1 2 3; do echo "2026-12-08T05:2$i:00+0000 host gateway[1]: gateway: inference request from autoputer abc (provider=devin model=swe-2-flash messages=3)"; done; }
D1=2026-12-08; D2=2026-12-09
ICE=opencode-go/iceman-contributor-free
mkold() { # name since mailed first
  local key="supply:$1"
  printf 'key=%s\nkind=supply\nname=%s\nsince=%s\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: old %s\ndetail=old detail\nday=\n' "$key" "$1" "$2" "$4" "$4" "$3" "$1" >"$root/state/$(shaof "$key").state"
  echo "old evidence" >"$root/state/$(shaof "$key").evidence"
}
mkhold() { # name since mailed first up_at [trips]: a state of this version, with a hold, and the mail text of the title it would have
  local key="supply:$1" k="${1#*:}"
  printf 'key=%s\nkind=supply\nname=%s\nsince=%s\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: model %s has had no success since %s\ndetail=Model %s: stored detail\nday=\ntrips=%s\ntrip_mark=2026-12-09T14:00:00+0000\ntrip_markn=1\nup_at=%s\n' \
    "$key" "$1" "$2" "$4" "$4" "$3" "$k" "$2" "$k" "${6:-0}" "$5" >"$root/state/$(shaof "$key").state"
  echo "old evidence" >"$root/state/$(shaof "$key").evidence"
}
SQ="synthetic/hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"
ICEB=iceman-contributor-free
PVM="vm-1669020adcece51c2f5ff9b6df399ef5"
pw() { printf '2026-12-21T01:00:00+0000 host python3[1]: %s\n' "$1"; }
pw_alert() { pw "paper-liveness-probe: PAPER-HEALTH-ALERT kind=$1 vm=$2 detail=$3"; }
pw_ok() { pw "paper-liveness-probe: PAPER-HEALTH-OK kind=$1 vm=$2"; }

if section; then
reset; run $NOW; expect "B13 healthy rc" 0 $rc; expect "B13 healthy mails" 0 "$(sent)"; expect "B13 state" 0 "$(states)"

fi
if section; then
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

fi
if section; then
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

fi
if section; then
# B7
reset; printf 'run-r123.service loaded failed failed x\ngo-choir-host-alerts.service loaded failed failed x\n' >"$root/failed"
run $NOW; expect "B7 ignored" 0 "$(sent)"; expect "B7 rc" 0 $rc

fi
if section; then
# B8 (changed in round four): the same unit failing with a new timestamp at the
# next sweep is the same streak, not a new incident
reset; failed_unit b.service "T1"; run $NOW; expect "B8 first" 1 "$(sent)"
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300))
expect "B8 same streak, silent" 1 "$(sent)"
expect "B8 one state file" 1 "$(states)"
run $((NOW + 600)); expect "B8 then silent" 1 "$(sent)"

fi
if section; then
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

fi
if section; then
# F4 fail, recover, fail: two incidents
reset; failed_unit t.service "T0"; run $NOW; rm "$root/failed"; run $((NOW + 300))
failed_unit t.service "T7"; run $((NOW + 600)); printf 'T8' >"$root/ts.t.service"; run $((NOW + 900))
expect "F4 alert, recovered, alert" 3 "$(sent)"
case "$(subj 1)|$(subj 2)|$(subj 3)" in *"|recovered"*"|"*) ok ;; *) bad "F4 order: $(subj 1)|$(subj 2)|$(subj 3)" ;; esac
expect "F4 one state file" 1 "$(states)"

fi
if section; then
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

fi
if section; then
# F6 an unreadable ActiveState closes nothing
reset; failed_unit t.service "T0"; run $NOW; rm "$root/failed"; touch "$root/props-fail.t.service"
run $((NOW + 300)); expect "F6 nothing mailed" 1 "$(sent)"; expect "F6 state kept" 1 "$(states)"; expect "F6 raises the exit status" 1 $rc
case "$out" in *"<3>"*"cannot read the state of t.service"*) ok ;; *) bad "F6 not logged at err: $out" ;; esac

fi
if section; then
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

fi
if section; then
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

fi
if section; then
# B11
reset; failed_unit d.service "T1"
HDR="$root/nonexistent" run $NOW; expect "B11 rc" 1 $rc; expect "B11 no send" 0 "$(sent)"; expect "B11 curl never called" 0 "$(grep -c "^curl" "$root/calls" 2>/dev/null || true)"

fi
if section; then
# B12
reset; run $NOW test; expect "B12 rc" 0 $rc; expect "B12 one mail" 1 "$(sent)"
case "$(subj 1)" in "[TEST]"*) ok ;; *) bad "B12 subject: $(subj 1)" ;; esac
expect "B12 no state" 0 "$(states)"
echo 500 >"$root/curl-code"; run $NOW test; expect "B12 failure rc" 1 $rc

fi
if section; then
# B14 (review 1) a failed systemctl read never closes a unit incident
reset; failed_unit a.service "T1"; run $NOW; expect "B14 first" 1 "$(sent)"
touch "$root/systemctl-fail"; run $((NOW + 300))
expect "B14 rc" 1 $rc; expect "B14 no recovered mail" 1 "$(sent)"; expect "B14 state kept" 1 "$(states)"
case "$out" in *"<3>"*) ok ;; *) bad "B14 no err line: $out" ;; esac
rm "$root/systemctl-fail"; run $((NOW + 600)); expect "B14 no re-alert after read returns" 1 "$(sent)"

fi
if section; then
# B15 (review 2) globbing: a line starting with * or holding * is not expanded against the cwd
reset; printf '* x.service loaded failed failed Some * description ?\n' >"$root/failed"; printf 'T1' >"$root/ts.x.service"
run $NOW; expect "B15 one mail" 1 "$(sent)"
case "$(subj 1 2>/dev/null)" in *x.service*) ok ;; *) bad "B15 wrong unit: $(subj 1 2>/dev/null)" ;; esac

fi
if section; then
# B16 (review 4) a journal read that fails never closes the payment incident; one read per tick
reset; echo "2026-12-01T10:00:00+0000 gw: the Jev judgment provider refused payment (402)" >"$root/gateway-journal"
run $NOW; expect "B16 mail" 1 "$(sent)"
expect "B16 one gateway read at first sight" 1 "$(grep -c 'journalctl gateway.*-10min' "$root/calls")"
rm "$root/gateway-journal"; touch "$root/journal-fail"
run $((NOW + 5000)); expect "B16 rc" 1 $rc; expect "B16 no false recovery" 1 "$(sent)"; expect "B16 state kept" 1 "$(states)"
case "$out" in *"<3>"*) ok ;; *) bad "B16 no err line" ;; esac
rm "$root/journal-fail"; rm -f "$root/calls"; run $((NOW + 6000))
expect "B16 recovers once the read works" 2 "$(sent)"
expect "B16 one gateway read per tick" 1 "$(grep -c 'journalctl gateway.*-10min' "$root/calls")"
# a failed journal read with no incident is an error line, not a mail
reset; touch "$root/journal-fail"; run $NOW; expect "B16 no incident rc" 1 $rc; expect "B16 no incident mail" 0 "$(sent)"

fi
if section; then
# B17 (review 5) a unit name with a backslash escape is matched as text
reset; failed_unit 'mnt-my\x2ddir.mount' "T1"; run $NOW; expect "B17 first" 1 "$(sent)"
printf 'T2' >"$root/ts.mnt-my\x2ddir.mount"; run $((NOW + 300))
expect "B17 same streak" 1 "$(sent)"
expect "B17 one state" 1 "$(states)"
reset; failed_unit 'aXb.service' "T1"; run $NOW
rm "$root/failed"; failed_unit 'a.b.service' "T9"; run $((NOW + 300))
case "$(subj 3)" in recovered*aXb*) ok ;; *) bad "B17 dot treated as wildcard: $(subj 3)" ;; esac

fi
if section; then
# B18 a pending alert survives a moving timestamp: the same streak, one record,
# mailed once when maild answers
reset; failed_unit b.service "T1"; echo 500 >"$root/curl-code"; run $NOW; expect "B18 first pending" 0 "$(acc)"
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300)); expect "B18 rc" 1 $rc
expect "B18 one state, still pending" 1 "$(states)"
case "$(cat "$root/state"/*.state)" in *"mailed=0"*) ok ;; *) bad "B18 not pending" ;; esac
rm "$root/curl-code"; run $((NOW + 600)); expect "B18 mailed once on retry" 1 "$(acc)"
case "$(subj "$(sent)")" in *b.service*failed*) ok ;; *) bad "B18 retry subject: $(subj "$(sent)")" ;; esac

fi
if section; then
# B19 (review 9) a failed per-unit time read neither invents a key nor touches state
reset; failed_unit c.service "T1"; run $NOW; expect "B19 first" 1 "$(sent)"
touch "$root/show-fail.c.service"; run $((NOW + 300))
expect "B19 a streak needs no time read: rc" 0 $rc; expect "B19 silent" 1 "$(sent)"; expect "B19 state untouched" 1 "$(states)"
reset; failed_unit d.service "T1"; touch "$root/show-fail.d.service"; run $NOW
expect "B19 first sight skipped" 0 "$(sent)"; expect "B19 no state" 0 "$(states)"

fi
if section; then
# B20 an unreadable unit journal still mails
reset; failed_unit e.service "T1"; touch "$root/unit-journal-fail"; run $NOW; expect "B20 mail" 1 "$(sent)"

fi
if section; then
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

fi
if section; then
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

fi
if section; then
# D2 maild down across several ticks, the unit still failed, then back
reset; failed_unit a.service "T1"; echo 7 >"$root/curl-exit"
for k in 0 1 2 3; do run $((NOW + 300 * k)); done
expect "D2 none accepted" 0 "$(acc)"; expect "D2 one state" 1 "$(states)"
rm "$root/curl-exit"; run $((NOW + 1500)); expect "D2 one mail when back" 1 "$(acc)"
run $((NOW + 1800)); expect "D2 not repeated" 1 "$(acc)"

fi
if section; then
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

fi
if section; then
# D5 file names: no collision for look-alike names, no length limit
reset; failed_unit 'foo@bar.service' "T1"; failed_unit 'foo_bar.service' "T1"
long="$(printf 'x%.0s' $(seq 1 200)).service"; failed_unit "$long" "T1"
run $NOW; expect "D5 three mails" 3 "$(acc)"; expect "D5 three states" 3 "$(states)"
rm "$root/failed"; failed_unit 'foo_bar.service' "T1"; run $((NOW + 300))
expect "D5 two recoveries" 5 "$(acc)"; expect "D5 one state left" 1 "$(states)"

fi
if section; then
# D6 a warning on systemctl's stderr is not a unit
reset; touch "$root/systemctl-warn"; run $NOW
expect "D6 rc" 0 $rc; expect "D6 no mail" 0 "$(sent)"

fi
if section; then
# D9 a long tail keeps the newest lines and the closing line
reset; failed_unit g.service "T1"
for k in $(seq 1 400); do printf 'Dec 01 10:00:00 h x[1]: line %04d %0100d\n' "$k" 0; done >"$root/unit-journal"
run $NOW; b="$(body 1)"
expect "D9 under the server cap" 1 "$([ ${#b} -lt 7500 ] && echo 1 || echo 0)"
case "$b" in *"line 0400"*) ok ;; *) bad "D9 newest line cut" ;; esac
case "$b" in *"reset-failed g.service"*) ok ;; *) bad "D9 closing line cut" ;; esac

fi
if section; then
# E11 the unit named to journalctl -u is the incident's unit
reset; failed_unit alpha.service "T1"; run $NOW
case "$(grep '^journalctl unit' "$root/calls")" in "journalctl unit alpha.service") ok ;; *) bad "E11 journalctl -u: $(grep '^journalctl unit' "$root/calls")" ;; esac

fi
if section; then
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

fi
if section; then
# E2 an unreadable state file is left as it is; the others still mail
if [ "$(id -u)" != 0 ]; then
  reset; failed_unit a.service "T1"; run $NOW; expect "E2 first" 1 "$(acc)"
  f="$(ls "$root/state"/*.state)"; before="$(cat "$f")"; chmod 000 "$f"
  failed_unit b.service "T1"; run $((NOW + 300)); chmod 600 "$f"
  expect "E2 other mailed" 2 "$(acc)"; expect "E2 rc" 1 $rc
  expect "E2 file intact" "$before" "$(cat "$f")"
  expect "E2 not set aside" 0 "$(ls "$root/state" | grep -c '\.corrupt$')"
fi

fi
if section; then
# E3 T1 still unmailed when the unit shows a new time: one streak, one incident, mailed once
reset; failed_unit b.service "T1"; echo 500 >"$root/curl-code"; run $NOW
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300)); expect "E3 one state" 1 "$(states)"
rm "$root/curl-code"; run $((NOW + 600)); expect "E3 mailed once" 1 "$(acc)"
expect "E3 state kept" 1 "$(states)"

fi
if section; then
# E4 the combined mail is retried after a failed send
reset; failed_unit a.service "T1"; echo 7 >"$root/curl-exit"; run $NOW
rm "$root/failed"; run $((NOW + 300)); run $((NOW + 600)); expect "E4 none yet" 0 "$(acc)"; expect "E4 kept" 1 "$(states)"
rm "$root/curl-exit"; run $((NOW + 900)); expect "E4 one combined mail" 1 "$(acc)"; expect "E4 gone" 0 "$(states_all)"

fi
if section; then
# E5 a second sweep while the lock is held does nothing
reset; failed_unit a.service "T1"
( "$FLOCKBIN" 9; sleep 4 ) 9>"$root/state/.lock" & lockpid=$!
sleep 1; run $NOW; expect "E5 rc" 0 $rc; expect "E5 no mail" 0 "$(sent)"; expect "E5 no state" 0 "$(states)"
wait $lockpid; run $((NOW + 300)); expect "E5 runs once the lock is free" 1 "$(acc)"

fi
if section; then
# E6 a kill after the state write and before the send: the next tick mails it
reset; failed_unit a.service "T1"; echo before >"$root/curl-kill"; run $NOW
expect "E6 nothing accepted" 0 "$(acc)"; expect "E6 state on file" 1 "$(states)"
case "$(cat "$root/state"/*.state)" in *mailed=0*) ok ;; *) bad "E6 not pending" ;; esac
rm "$root/curl-kill"; run $((NOW + 300)); expect "E6 mailed next tick" 1 "$(acc)"

fi
if section; then
# E7 a kill between the accepted send and the mark: one duplicate, no more
reset; failed_unit a.service "T1"; echo after >"$root/curl-kill"; run $NOW
expect "E7 the send was accepted" 1 "$(acc)"
rm "$root/curl-kill"; run $((NOW + 300)); expect "E7 one duplicate" 2 "$(acc)"
run $((NOW + 600)); expect "E7 then quiet" 2 "$(acc)"

fi
if section; then
# E8 a TERM during a send leaves no temp directory behind
reset; mkdir -p "$root/tmpd"; rm -rf "$root/tmpd"/*; failed_unit a.service "T1"; echo term >"$root/curl-kill"
RUN_TMPDIR="$root/tmpd" run $NOW
expect "E8 temp dir removed" 0 "$(ls "$root/tmpd" | wc -l | tr -d ' ')"

fi
if section; then
# E9 stale temp files and orphan evidence are swept; a state's evidence is not
reset; failed_unit a.service "T1"; run $NOW
touch "$root/state/.tmp.abc123" "$root/state/deadbeef.evidence"
run $((NOW + 300))
[ ! -e "$root/state/.tmp.abc123" ] && ok || bad "E9 stale temp kept"
[ ! -e "$root/state/deadbeef.evidence" ] && ok || bad "E9 orphan evidence kept"
expect "E9 live evidence kept" 1 "$(ls "$root/state" | grep -c '\.evidence$')"

fi
if section; then
# E10 a tick stops sending when its budget is used up, leaving the rest pending
reset; failed_unit a.service "T1"; failed_unit b.service "T1"
RUN_ENV="ALERT_SEND_BUDGET_SECS=0" run $NOW
expect "E10 rc" 1 $rc; expect "E10 no curl" 0 "$(grep -c '^curl' "$root/calls" 2>/dev/null || true)"; expect "E10 both pending" 2 "$(states)"
run $((NOW + 300)); expect "E10 next tick sends both" 2 "$(acc)"

# ---- Round five: model supply (J1..J13) ----

fi
if section; then
# J2
reset; ordinary >"$root/gateway-journal"
run $NOW; expect "J2 rc" 0 $rc; expect "J2 no mail" 0 "$(sent)"; expect "J2 no state" 0 "$(states)"

fi
if section; then
# J1 and J3: the gateway's real model-down line
reset; { ordinary; gw "$(gl 2)"; } >"$root/gateway-journal"
run $NOW; expect "J3 mail by the next sweep" 1 "$(sent)"
case "$(subj 1)" in *"model devin/swe-2-flash has had no success since 2026-12-08T05:27:45Z"*) ok ;; *) bad "J1 subject: $(subj 1)" ;; esac
b="$(body 1)"
for w in "devin/swe-2-flash" "since 2026-12-08T05:27:45Z" "last refusal seen at $(isoz $NOW)" "no success seen since 2026-12-08T05:27:45Z" "16 refusals" "last success 2026-12-08T05:26:45Z" "default:lead" "information only" "refuses, slows and reroutes no call"; do
  case "$b" in *"$w"*) ok ;; *) bad "J1 body lacks [$w]: $b" ;; esac
done
run $((NOW + 300)); run $((NOW + 600)); expect "J1 silent while the lines come" 1 "$(sent)"
# J16 recovery is an observed success, never a silence: 20 hours of nothing keep the incident open
rm "$root/gateway-journal"
run $((NOW + 600 + 72000)); expect "J16 twenty hours of silence: no recovery mail" 1 "$(sent)"; expect "J16 still open" 1 "$(states)"
run $((NOW + 90000)); expect "J16 the 24-hour reminder: one" 2 "$(sent)"
case "$(subj 2)" in "still failing: model supply: model devin/swe-2-flash has had no success since"*) ok ;; *) bad "J16 reminder subject: $(subj 2)" ;; esac
case "$(body 2)" in *"last refusal seen at $(isoz $((NOW + 600))); no success seen since 2026-12-08T05:27:45Z"*"silence here is not recovery"*) ok ;; *) bad "J16 reminder text: $(body 2)" ;; esac
case "$(body 2)" in *"has refused every call for"*) bad "J16 reminder claims continuous refusal" ;; *) ok ;; esac
# an UP line for that model starts the hold; a forged one inside quoted text starts nothing
gw "gateway: provider call failed for autoputer x: \"devin: $(gl 5)\"" >"$root/gateway-journal"; run $((NOW + 90300))
expect "J16 a forged UP line closes nothing" 2 "$(sent)"; expect "J16 still open after the forgery" 1 "$(states)"
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 90600))
expect "J16 the UP line starts the hold: no recovery mail yet" 2 "$(sent)"; expect "J16 still open during the hold" 1 "$(states)"
rm "$root/gateway-journal"; run $((NOW + 90600 + HOLD - 10))
expect "J16 a few seconds short of the hold: still open, no mail" 2 "$(sent)"; expect "J16 still open short of the hold" 1 "$(states)"
run $((NOW + 90600 + HOLD))
expect "J16 the success held: one recovery mail" 3 "$(sent)"
case "$(subj 3)" in recovered*"devin/swe-2-flash"*) ok ;; *) bad "J16 recovered subject: $(subj 3)" ;; esac
case "$(body 3)" in *"saw the model succeed"*) ok ;; *) bad "J16 recovered body: $(body 3)" ;; esac
expect "J16 state gone" 0 "$(states)"; gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 90600 + HOLD + 300)); expect "J16 the UP line seen again mails nothing" 3 "$(sent)"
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

fi
if section; then
# J4 a breaker trip never mails on its own (the 2026-12-09 flood: a trip opened its own incident, the next UP closed
# it with a mail, the next trip was a new incident: 8 mails in 35 minutes for a healthy model that rate-limits and recovers)
reset; gw "$(gl 3)" >"$root/gateway-journal"
run $NOW; expect "J4 a trip alone: no mail" 0 "$(sent)"; expect "J4 a trip alone: no state" 0 "$(states)"
gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash trip=2" >"$root/gateway-journal"; run $((NOW + 300))
{ gw "$(gl 5)"; gw "gateway: SUPPLY-BREAKER-TRIP provider=opencode-go model=beam-free trip=1"; } >"$root/gateway-journal"; run $((NOW + 3600))
expect "J4 trips, an UP, a trip of another model: no mail" 0 "$(sent)"; expect "J4 and no state" 0 "$(states)"
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 7200)); rm "$root/gateway-journal"
run $((NOW + 7200 + 604800 + 10)); run $((NOW + 7200 + 604800 + 90000))
expect "J4 no combined, recovered or no-longer-observed mail for a trip, ever" 0 "$(sent)"
# a trip inside an OPEN down incident is counted in it, not mailed
fi
if section; then
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW; expect "J4 the down incident mails once" 1 "$(sent)"
TR='gateway: SUPPLY-BREAKER-TRIP provider=devin model=swe-2-flash'
{ gwat $((NOW + 240)) "$TR trip=1"; gwat $((NOW + 270)) "$TR trip=2"; } >"$root/gateway-journal"; run $((NOW + 300))
{ gwat $((NOW + 270)) "$TR trip=2"; gwat $((NOW + 570)) "$TR trip=3"; } >"$root/gateway-journal"; run $((NOW + 600))
{ gwat $((NOW + 570)) "$TR trip=3"; gwat $((NOW + 870)) "gateway: SUPPLY-BREAKER-TRIP provider=opencode-go model=beam-free trip=1"; } >"$root/gateway-journal"; run $((NOW + 900))
expect "J4 trips inside an open incident send nothing" 1 "$(sent)"; expect "J4 and open no second incident" 1 "$(states)"
grep -q '^trips=3$' "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state" && ok || bad "J4 the trip lines (3 distinct, two seen in two windows) are not counted once each: $(cat "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state")"
rm "$root/gateway-journal"; run $((NOW + 90000))
expect "J4 the 24 hour reminder: one mail, and it says how many trips" 2 "$(sent)"
case "$(body 2)" in *"3 breaker trip"*) ok ;; *) bad "J4 the reminder does not count the trips: $(body 2)" ;; esac

fi
if section; then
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

fi
if section; then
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

fi
if section; then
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
fi
if section; then
# J17 a provider missing from a line of a LATER UTC day has spent nothing that day: a true recovery; the same day closes nothing
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40 river $2.00/10'; spend_line $SNOW $D1 'bedrock $21.14/40 river $2.10/10'; } >"$root/spend-journal"; run $NOW
spend_line $((SNOW + 3600)) $D1 'river $2.15/10' >"$root/spend-journal"; run $((NOW + 3600))
expect "J17 absent within the same day: nothing closed" 1 "$(sent)"
{ spend_line $((SNOW + 86400)) $D2 'river $0.10/10'; } >"$root/spend-journal"; run $((NOW + 86400))
expect "J17 a later day's line without it: recovered" 2 "$(sent)"
case "$(subj 2)" in recovered*bedrock*) ok ;; *) bad "J17 subject: $(subj 2)" ;; esac
expect "J17 state gone" 0 "$(states)"; run $((NOW + 86700)); expect "J17 silent after" 2 "$(sent)"

fi
if section; then
# J15 a missing or failing awk is not silent
reset; gw "$(gl 2)" >"$root/gateway-journal"; printf '#!/bin/sh\nexit 3\n' >"$root/bin/awk"; chmod +x "$root/bin/awk"
run $NOW; expect "J15 awk failing: exit status" 1 $rc; expect "J15 no mail from unparsed lines" 0 "$(sent)"
case "$out" in *"<3>"*"cannot parse the model and breaker lines"*) ok ;; *) bad "J15 model-down parse not named: $out" ;; esac
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40'; spend_line $SNOW $D1 'bedrock $21.14/40'; } >"$root/spend-journal"
run $NOW; expect "J15 spend: exit status" 1 $rc; case "$out" in *"<3>"*"cannot parse the spend lines"*) ok ;; *) bad "J15 spend parse not named: $out" ;; esac
# the payment alert still fires when only the supply parse is broken
reset; { echo "2026-12-01T10:00:00+0000 host gateway[1]: gateway: the Jev judgment provider refused payment (402, insufficient credits)"; gw "$(gl 2)"; } >"$root/gateway-journal"
run $NOW; expect "J15 the payment mail is still sent when awk fails" 1 "$(sent)"
case "$(subj 1)" in *payment*) ok ;; *) bad "J15 payment subject: $(subj 1)" ;; esac
rm -f "$root/bin/awk"

fi
if section; then
# J15 a failing grep (exit 2) of either supply read is not silent; "no match" (exit 1, every healthy case) is not a failure.
# The shim fails only the two supply greps and runs the real grep for everything else.
realgrep="$(command -v grep)"
printf '#!/bin/sh\ncase "$*" in *SUPPLY-MODEL-DOWN*|*"spend today"*) exit 2 ;; esac\nexec %s "$@"\n' "$realgrep" >"$root/bin/grep"; chmod +x "$root/bin/grep"
reset; gw "$(gl 2)" >"$root/gateway-journal"
run $NOW; expect "J15 grep failing: exit status" 1 $rc; expect "J15 grep failing: no model mail" 0 "$(sent)"
case "$out" in *"<3>"*"cannot parse the model and breaker lines"*) ok ;; *) bad "J15 grep failing: model-down parse not named: $out" ;; esac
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
fi
if section; then
# J8 a failed spend read closes nothing and raises the exit status
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $19.34/40'; spend_line $SNOW $D1 'bedrock $21.14/40'; } >"$root/spend-journal"; run $NOW
rm "$root/spend-journal"; touch "$root/spend-fail"; run $((NOW + 300))
expect "J8 rc" 1 $rc; expect "J8 nothing closed" 1 "$(sent)"; expect "J8 incident kept" 1 "$(states)"
case "$out" in *"<3>"*"spend lines"*) ok ;; *) bad "J8 no err line: $out" ;; esac

fi
if section; then
# J12 the two mutations that survived round one
reset; { spend_line $((SNOW - 600)) $D1 'bedrock $5.00/40'; spend_line $SNOW $D1 'bedrock $5.50/40'; } >"$root/spend-journal"
run $NOW; expect "J12 lines ten minutes apart are not compared (the 45-minute gap): no mail" 0 "$(sent)"
reset; { spend_line $((SNOW - 3600)) $D1 'bedrock $30.00/40'; spend_line $SNOW $D1 'bedrock $2.00/40'; } >"$root/spend-journal"
run $NOW; expect "J12 a counter that fell is read as spend since a reset: 2.00 an hour mails" 1 "$(sent)"
case "$out" in *"fell from \$30.00 to \$2.00"*) ok ;; *) bad "J12 no log line: $out" ;; esac

fi
if section; then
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

fi
if section; then
# J10 the supply lines carry no free text at all (fields are fixed character sets), so no credential can reach the mail; the title, detail and line are redacted anyway
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
for sec in "zzzzSECRETVALUE99" "abcdefghijklmnop1234567890"; do case "$(body 1)" in *"$sec"*) bad "J10 leaked $sec" ;; *) ok ;; esac; done

fi
if section; then
# J11 the sweep only reads and mails: every call it made was journalctl, systemctl or curl
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
case "$(cut -d' ' -f1 "$root/calls" | sort -u | tr '\n' ' ')" in "curl journalctl systemctl "|"curl journalctl "*) ok ;; *) bad "J11 calls: $(cut -d' ' -f1 "$root/calls" | sort -u | tr '\n' ' ')" ;; esac
case "$(body 1)" in *"no success since"*|*"last success"*) ok ;; *) bad "J11 body: $(body 1)" ;; esac

fi
if section; then
# J18 a restart loses the sequence: the first success after it writes an UP with down_since=-, which
# starts the hold of the incident; with no incident open it is ignored
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW; expect "J18 opened" 1 "$(sent)"
gw "$(gl 1)" >"$root/gateway-journal"; run $((NOW + 300))
expect "J18 the first-success UP starts the hold: no mail yet" 1 "$(sent)"; expect "J18 still open" 1 "$(states)"
rm "$root/gateway-journal"; run $((NOW + 300 + HOLD))
expect "J18 held: one recovery mail" 2 "$(sent)"; expect "J18 state gone" 0 "$(states)"
case "$(subj 2)" in recovered*"devin/swe-2-flash"*) ok ;; *) bad "J18 subject: $(subj 2)" ;; esac
reset; gw "$(gl 1)" >"$root/gateway-journal"; run $NOW
expect "J18 an UP with no open incident mails nothing" 0 "$(sent)"; expect "J18 and writes no state" 0 "$(states)"

fi
if section; then
# J19 time order inside one read: the last line for a model decides
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
{ gw "$(gl 5)"; gw "$(gl 2)"; } >"$root/gateway-journal"; run $((NOW + 300))
expect "J19 UP then DOWN: no recovered mail" 1 "$(sent)"; expect "J19 UP then DOWN: still open" 1 "$(states)"
rm "$root/gateway-journal"; run $((NOW + 300 + HOLD + 600))
expect "J19 UP then DOWN: the DOWN cleared the hold, so silence does not close it" 1 "$(sent)"; expect "J19 still open after the hold would have run" 1 "$(states)"
{ gw "$(gl 2)"; gw "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + 7200))
expect "J19 DOWN then UP: the hold starts, no mail" 1 "$(sent)"; expect "J19 DOWN then UP: still open" 1 "$(states)"
rm "$root/gateway-journal"; run $((NOW + 7200 + HOLD))
expect "J19 DOWN then UP, held: one recovery" 2 "$(sent)"; expect "J19 DOWN then UP: state gone" 0 "$(states)"
reset; { gw "$(gl 2)"; gw "$(gl 5)"; } >"$root/gateway-journal"; run $NOW
expect "J19 DOWN then UP, never mailed: no mail at all" 0 "$(sent)"; expect "J19 and no state" 0 "$(states)"
# an UP, then a trip inside the hold: the incident stays open, nothing is mailed, the hold starts over
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
{ gwat $((NOW + 250)) "$(gl 5)"; gwat $((NOW + 280)) "$(gl 3)"; } >"$root/gateway-journal"; run $((NOW + 300))
expect "J19 UP then TRIP: no recovered mail" 1 "$(sent)"; expect "J19 UP then TRIP: still open" 1 "$(states)"
rm "$root/gateway-journal"; run $((NOW + 300 + HOLD + 300))
expect "J19 the trip cleared the hold: silence does not close it" 1 "$(sent)"
{ gwat $((NOW + 7100)) "$(gl 3)"; gwat $((NOW + 7150)) "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + 7200))
expect "J19 TRIP then UP: the hold starts, no mail" 1 "$(sent)"
rm "$root/gateway-journal"; run $((NOW + 7150 + HOLD - 10)); expect "J19 TRIP then UP: not closed short of the hold (counted from the UP line's own time)" 1 "$(sent)"
run $((NOW + 7150 + HOLD)); expect "J19 TRIP then UP: closed once held" 2 "$(sent)"

fi
if section; then
# J20 the flood of 2026-12-09 in one model: DOWN, then a trip, an UP, a trip, an UP within the hold each time:
# one incident, one mail while it flaps, one recovery when a success holds
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW; expect "J20 opens: one mail" 1 "$(sent)"
for i in 1 2 3 4 5 6; do
  { gwat $((NOW + i * 600 - 100)) "$(gl 3)"; gwat $((NOW + i * 600 - 70)) "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + i * 600))
done
expect "J20 six trips and six UPs, each trip within the hold of the UP before: still one mail" 1 "$(sent)"; expect "J20 still one incident" 1 "$(states)"
rm "$root/gateway-journal"; run $((NOW + 3600 + HOLD))
expect "J20 the last UP held: one recovery" 2 "$(sent)"; expect "J20 closed" 0 "$(states)"
case "$(body 2)" in *"after its refusals"*"6 breaker trip"*|*"6 breaker trip"*"after its refusals"*) ok ;; *) bad "J20 the recovery mail does not say it recovered and how many trips: $(body 2)" ;; esac
run $((NOW + 3600 + HOLD + 300)); gw "$(gl 3)" >"$root/gateway-journal"; run $((NOW + 3600 + HOLD + 600))
expect "J20 a trip after the close opens nothing" 2 "$(sent)"; expect "J20 and no state" 0 "$(states)"

fi
if section; then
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

fi
if section; then
# J22 a dead model probed every six hours for three days: exactly one reminder a day
reset; gw "$(gl 2)" >"$root/gateway-journal"
for k in 0 1 2 3 4 5 6 7 8 9 10 11 12; do run $((NOW + k * 21600)); done
expect "J22 an alert and one reminder a day for 72 hours" 4 "$(sent)"; expect "J22 open" 1 "$(states)"

fi
if section; then
# J23 the window the sweep reads is under the 15 minutes a sequence needs before its first DOWN line:
# a DOWN and its UP in one read are then a recovery inside one sweep gap
w="$(grep -o 'ALERT_PAYMENT_WINDOW:-[0-9]*min' "$SCRIPT" | head -n 1 | grep -o '[0-9]*')"
[ -n "$w" ] && [ "$w" -lt 15 ] && ok || bad "J23 the gateway window is [$w] minutes, not under 15"

fi
if section; then
# J24 four non-free catalogue ids that carry a colon, a capital, a dot and a slash; each opens and
# closes exactly its own down incident (its trip line opens nothing), once under the awk on PATH ("system": BSD awk on a
# Mac, mawk or gawk on Linux, whatever PATH gives) and once more under a gawk shim when gawk is
# installed (which is the same binary again where the system awk already is gawk). Each pass PRINTS
# the awk it used, so a CI log shows which implementations ran. J24 only checks the model, trip and
# up name parse; the spend arithmetic runs under the system awk alone (J1 to J23). Free models
# (e.g. openrouter/~recursive/flint-latest:free) are silenced and covered separately by P1.
IDS="synthetic|hf:thinkingmachines/Inkling-2-Mini synthetic|hf:deepseek-ai/DeepSeek-V4.1-Flash-1017 opencode-go|deepseek-v4.1-flash bedrock|us.anthropic.claude-haiku-5-5"
mline() { gl "$1" | sed -e "s#provider=devin model=swe-2-flash#provider=$2 model=$3#"; } # a golden line for another model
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
    { gw "$(mline 2 "$p" "$m")"; gw "$(mline 3 "$p" "$m")"; } >>"$root/gateway-journal"
  done
  run $NOW; expect "J24 [$A] rc" 0 $rc
  expect "J24 [$A] four incidents (a down for each of four ids; a trip opens none), four mails" 4 "$(sent)"; expect "J24 [$A] four states" 4 "$(states)"
  for id in $IDS; do
    p="${id%%|*}"; m="${id#*|}"; k="$p/$m"
    [ -f "$root/state/$(shaof "supply:down:$k").state" ] && ok || bad "J24 [$A] no state file named for supply:down:$k"
    [ -f "$root/state/$(shaof "supply:trip:$k").state" ] && bad "J24 [$A] a trip incident for $k" || ok
    all=""; for i in 1 2 3 4; do case "$(subj $i)" in *"$k "*|*"$k") all="$all$i " ;; esac; done
    cnt=$(printf '%s' "$all" | wc -w | tr -d ' '); expect "J24 [$A] $k: one mail names exactly it in the subject" 1 "$cnt"
    for i in $all; do
      case "$(body $i)" in *"$k"*) ok ;; *) bad "J24 [$A] body $i lacks [$k]: $(body $i)" ;; esac
      case "$(subj $i)$(body $i)" in *"[redacted]"*) bad "J24 [$A] $k mangled by redaction: $(subj $i) $(body $i)" ;; *) ok ;; esac
    done
  done
  # one UP starts only its own hold, and after it only its own incident closes
  p="${IDS%% *}"; p="${p%%|*}"; m="${IDS%% *}"; m="${m#*|}"
  gw "$(mline 5 "$p" "$m")" >"$root/gateway-journal"; run $((NOW + 300)); rm "$root/gateway-journal"
  expect "J24 [$A] one UP: no mail yet" 4 "$(sent)"; run $((NOW + 300 + HOLD))
  expect "J24 [$A] one UP, held: one recovered mail" 5 "$(sent)"; expect "J24 [$A] one UP: three states left" 3 "$(states)"
  case "$(subj 5)" in *"recovered: "*"$p/$m"*) ok ;; *) bad "J24 [$A] recovered subject: $(subj 5)" ;; esac
  for id in ${IDS#* }; do
    p="${id%%|*}"; m="${id#*|}"
    gw "$(mline 5 "$p" "$m")" >"$root/gateway-journal"; run $((NOW + 4800))
  done
  rm "$root/gateway-journal"; run $((NOW + 4800 + HOLD))
  expect "J24 [$A] every UP closes its own: all mails" 8 "$(sent)"; expect "J24 [$A] nothing open" 0 "$(states)"
  # two models that differ only in case, or in : against /, are two incidents and two state files
  reset
  { gw "$(mline 2 synthetic hf:thinkingmachines/Inkling-2-Mini)"; gw "$(mline 2 synthetic hf:thinkingmachines/inkling-2-mini)"; gw "$(mline 2 synthetic hf/thinkingmachines/Inkling-2-Mini)"; } >"$root/gateway-journal"
  run $NOW; expect "J24 [$A] case and : / spellings are three incidents" 3 "$(states)"; expect "J24 [$A] three mails" 3 "$(sent)"
done
rm -f "$root/bin/awk"

fi
if section; then
# ---- Round six: the flood and the redaction of 2026-12-09 (K1..K12). Failure list, written before the fix
# (docs/problems/the-paper-changed-models-silently-for-21-hours-2026-12-08.md, "deployed proof failed 2026-12-09"):
#  K1  a breaker trip, an UP, or both, with no down incident open, writes a state file or sends a mail (J4, J19, J20)
#  K2  an UP closes a down incident at once, so the next flap is a new incident and a new mail
#  K3  an UP then a DOWN or trip inside the hold closes it, or mails
#  K4  the trips of an open incident are not counted in its reminder and its recovery
#  K5  a model id of 32 or more characters is redacted in a subject or a body (opencode-go/iceman-contributor-free)
#  K6  a credential in the evidence of a supply mail is not redacted
#  K7  an uncatalogued trip is not one "retired model still being called" mail, once, with no reminder or recovery
#  K8  a trip incident left on disk by the version that flooded mails, or an open down incident is mailed again
#  K9  the replay of 2026-12-09's real SUPPLY lines at five-minute steps mails other than iceman and nemotron down
#  K10 the hold is not a whole number of sweeps over the longest flap seen
echo "K10 hold [$HOLD] seconds"
{ [ -n "$HOLD" ] && [ $((HOLD % 300)) -eq 0 ] && [ "$HOLD" -ge 3030 ]; } && ok || bad "K10 the hold [$HOLD] is not a whole number of 5-minute sweeps over 50.5 minutes (3030 s), the longest flap of 2026-12-09"

# K5 every non-free catalogue model, with its provider, through every kind of supply mail the script builds from a
# down line: the alert, the reminder, the recovery, the combined mail and the "no longer observed" mail. Free models
# (:free / -free) are silent individually and are checked separately below.
CKEYS="$(catalog_keys)"
AKEYS="$(printf '%s\n' "$CKEYS" | grep -Ev '(:free|-free)$')"
SKEYS="$(printf '%s\n' "$CKEYS" | grep -E '(:free|-free)$')"
NCAT="$(printf '%s\n' "$AKEYS" | wc -l | tr -d ' ')"; NSCAT="$(printf '%s\n' "$SKEYS" | wc -l | tr -d ' ')"
[ "$NCAT" -ge 10 ] && [ "$NSCAT" -ge 5 ] && ok || bad "K5 the catalogue source gave $NCAT alerting and $NSCAT free models"
downline() { echo "gateway: SUPPLY-MODEL-DOWN provider=${1%%/*} model=${1#*/} since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:lead"; }
upline() { echo "gateway: SUPPLY-MODEL-UP provider=${1%%/*} model=${1#*/} down_since=2026-12-08T05:27:45Z refusals=16"; }
alldown() { local k n=0; for k in $AKEYS; do n=$((n + 1)); gw "$(downline "$k")"; done; }
allup() { local k n=0; for k in $AKEYS; do n=$((n + 1)); gw "$(upline "$k")"; done; }
check_mails() { # label from to: every alerting catalogue id named whole in exactly one subject and in that body, no redaction mark
  local label="$1" from="$2" to="$3" i k s b hit=0 all=""
  for ((i = from; i <= to; i++)); do
    s="$(subj $i)"; b="$(body $i)"
    case "$s" in *"[redacted]"*) bad "K5 $label: redacted subject: $s" ;; *) ok ;; esac
    for k in $AKEYS; do
      case "$s" in *" $k "*|*" $k") hit=$((hit + 1)); all="$all $k"
        case "$b" in *"$k"*) ok ;; *) bad "K5 $label: body $i lacks [$k]" ;; esac
        case "$b" in *"[redacted]"*) bad "K5 $label: body $i is redacted: $b" ;; *) ok ;; esac ;;
      esac
    done
  done
  expect "K5 $label: one mail for each of the $NCAT alerting catalogue models" "$NCAT" "$hit"
  for k in $AKEYS; do case "$all " in *" $k "*) ok ;; *) bad "K5 $label: no subject names [$k]" ;; esac; done
}
reset; alldown >"$root/gateway-journal"; run $NOW; expect "K5 alert rc" 0 $rc; expect "K5 one incident per alerting model" "$NCAT" "$(states)"
expect "K5 one alert per alerting model" "$NCAT" "$(sent)"; check_mails "alert" 1 "$NCAT"
rm "$root/gateway-journal"; run $((NOW + 86400 + 10)); expect "K5 one reminder per alerting model" $((2 * NCAT)) "$(sent)"; check_mails "reminder" $((NCAT + 1)) $((2 * NCAT))
allup >"$root/gateway-journal"; run $((NOW + 90000)); expect "K5 the UPs start the holds, no mail" $((2 * NCAT)) "$(sent)"
rm "$root/gateway-journal"; run $((NOW + 90000 + HOLD)); expect "K5 one recovery per alerting model" $((3 * NCAT)) "$(sent)"; expect "K5 all closed" 0 "$(states)"
check_mails "recovered" $((2 * NCAT + 1)) $((3 * NCAT))
reset; echo 500 >"$root/curl-code"; alldown >"$root/gateway-journal"; run $NOW; rm -f "$root/gateway-journal"
allup >"$root/gateway-journal"; run $((NOW + 300)); rm "$root/gateway-journal"
rm -f "$root/curl-code"; before="$(sent)"; run $((NOW + 300 + HOLD))
expect "K5 combined: one mail per alerting model" $((before + NCAT)) "$(sent)"; expect "K5 combined: all closed" 0 "$(states)"; check_mails "combined" $((before + 1)) $((before + NCAT))
reset; alldown >"$root/gateway-journal"; run $NOW; rm "$root/gateway-journal"; run $((NOW + 604800 - 300)); before="$(sent)"; run $((NOW + 604800 + 10))
expect "K5 unobserved: one mail per alerting model" $((before + NCAT)) "$(sent)"; expect "K5 unobserved: all closed" 0 "$(states)"; check_mails "unobserved" $((before + 1)) $((before + NCAT))
case "$(subj $(sent))" in "no longer observed (not a recovery): "*) ok ;; *) bad "K5 unobserved subject: $(subj $(sent))" ;; esac
# Every free model's individual down line is silent: no mail, no state.
reset; for k in $SKEYS; do gw "$(downline "$k")"; done >"$root/gateway-journal"; run $NOW
expect "K5 free models' down lines: no mail" 0 "$(sent)"; expect "K5 free models' down lines: no state" 0 "$(states)"
# A fallback-only paid model's individual down line (pools all :fallback) is silent too.
reset; gw "gateway: SUPPLY-MODEL-DOWN provider=bedrock model=us.anthropic.claude-haiku-5-5 since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:fallback,autoradio:fallback" >"$root/gateway-journal"; run $NOW
expect "K5 fallback-only model: no mail" 0 "$(sent)"; expect "K5 fallback-only model: no state" 0 "$(states)"

fi
if section; then
# K6 a credential-looking string in the evidence is still redacted, and the model id beside it is not
K6MOD="synthetic/hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"; K6M="${K6MOD#*/}"
reset; gw "gateway: SUPPLY-MODEL-DOWN provider=synthetic model=$K6M since=2026-12-08T05:27:45Z minutes=15 refusals=16 last_success=none-since-start pools=default:lead,sk-aaaaaaaaaaaaaaaaaaaaaaaa,0123456789abcdef0123456789abcdef0123456789" >"$root/gateway-journal"
run $NOW; expect "K6 one mail" 1 "$(sent)"
case "$(subj 1)" in *" $K6MOD "*) ok ;; *) bad "K6 subject lacks the model id: $(subj 1)" ;; esac
case "$(subj 1)" in *"[redacted]"*) bad "K6 redacted subject: $(subj 1)" ;; *) ok ;; esac
for sec in sk-aaaaaaaaaaaaaaaaaaaaaaaa 0123456789abcdef0123456789abcdef0123456789; do case "$(body 1)" in *"$sec"*) bad "K6 the body leaks $sec" ;; *) ok ;; esac; done
case "$(body 1)" in *"[redacted]"*"model=$K6M"*|*"model=$K6M"*"[redacted]"*) ok ;; *) bad "K6 the evidence is not redacted beside an intact model id: $(body 1)" ;; esac
case "$(body 1)" in *"$K6MOD"*) ok ;; *) bad "K6 body lacks the model id" ;; esac

fi
if section; then
# K7 a model the catalogue does not hold ("model=*"): one mail, once, "retired model still being called ... by an old run"
reset; gw "$(gl 4)" >"$root/gateway-journal"; run $NOW
expect "K7 one mail" 1 "$(sent)"
case "$(subj 1)" in *"retired model still being called"*"devin"*) ok ;; *) bad "K7 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"by an old run"*) ok ;; *) bad "K7 body does not say by an old run: $(body 1)" ;; esac
case "$(body 1)" in *"not a model down"*|*"not down"*) ok ;; *) bad "K7 body does not say it is not a model down: $(body 1)" ;; esac
gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=* trip=0 uncatalogued=900" >"$root/gateway-journal"; run $((NOW + 300))
rm "$root/gateway-journal"; run $((NOW + 90000)); run $((NOW + 200000))
expect "K7 no repeat, no reminder" 1 "$(sent)"
run $((NOW + 300 + 604800 + 10)); expect "K7 seven days without a line: closed in silence (no recovery, no no-longer-observed mail)" 1 "$(sent)"; expect "K7 closed" 0 "$(states)"
reset; { gw "$(gl 4)"; gw "gateway: SUPPLY-BREAKER-TRIP provider=opencode-go model=* trip=0 uncatalogued=2"; } >"$root/gateway-journal"; run $NOW
expect "K7 one mail for each provider" 2 "$(sent)"

fi
if section; then
# K8 the state files the deployed version left (2026-12-09): trip incidents are dropped in silence, open down incidents go on
reset
mkold trip:devin/swe-2-flash "2026-12-09T14:00:00Z" $((NOW - 900)) $((NOW - 1000))
mkold trip:openrouter/~recursive/flint-latest:free "2026-12-09T14:00:00Z" 0 $((NOW - 1000))
mkold 'trip:devin/*' "2026-12-09T14:00:00Z" $((NOW - 800)) $((NOW - 1000))
mkold down:opencode-go/iceman-contributor-free "2026-12-09T13:58:22Z" $((NOW - 600)) $((NOW - 1200))
mkold down:devin/swe-2-flash "2026-12-09T13:58:22Z" $((NOW - 600)) $((NOW - 1200))
sed 's/^title=.*/title=model supply: model [redacted] has had no success since 2026-12-09T13:58:22Z/' "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state" >"$root/x" && mv "$root/x" "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state"
gw "$(gl 2)" >"$root/gateway-journal"
run $NOW; expect "K8 rc" 0 $rc; expect "K8 the first sweep of the new version sends no mail" 0 "$(sent)"
expect "K8 the old trip incidents are gone (the mailed one for uncatalogued names carried as the retired incident), the free down incident is dropped, the paid down incident stays" 2 "$(states)"; expect "K8 and their evidence: dropped states lose evidence; carried retired + paid down keep theirs" 4 "$(states_all)"
[ -f "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state" ] && ok || bad "K8 the open down incident was dropped"
[ -f "$root/state/$(shaof 'supply:down:opencode-go/iceman-contributor-free').state" ] && bad "K8 the free-model down incident was not dropped" || ok
case "$(cat "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state")" in *"[redacted]"*) bad "K8 the old redacted title is not refreshed" ;; *"mailed=$((NOW - 600))"*) ok ;; *) bad "K8 the down incident was mailed again or lost its mark" ;; esac
run $((NOW + 300)); expect "K8 the next sweep is silent too" 0 "$(sent)"
rm "$root/gateway-journal"; run $((NOW + 300 + 86400)); expect "K8 the old down incident's own reminder is still one mail" 1 "$(sent)"
case "$(subj 1)" in "still failing: model supply: model devin/swe-2-flash has"*) ok ;; *) bad "K8 reminder subject: $(subj 1)" ;; esac

fi
if section; then
# K9 the replay: the real SUPPLY lines of 2026-12-09 13:53 to 14:30 (scripts/testdata/supply-lines-2026-12-09.txt,
# host and unit prefix removed), the sweep run every 5 minutes against a journal that holds them all at their own times
# (the fake journalctl keeps what --since asks for, as journalctl does). The deployed version mailed 8 times in 35
# minutes; since 2026-12-17 every individual down line in that file is a free model (iceman, nemotron, subq, flint,
# devin is not catalogued) so the replay is silent: no incident, no mail.
REPLAY="$HERE/testdata/supply-lines-2026-12-09.txt"
epoch_of() { date -u -d "$1" +%s 2>/dev/null || date -u -j -f '%Y-%m-%dT%H:%M:%S' "$1" +%s; }
T0="$(epoch_of 2026-12-09T13:54:04)"
replay_journal() { while IFS= read -r l; do printf '@@AT%s@@ host gateway[1]: %s\n' "$(epoch_of "${l%%+*}")" "${l#* }"; done <"$REPLAY" >"$root/gateway-journal"; }
replay_sweeps() { local k; for ((k = 0; k < $1; k++)); do run $((T0 + k * 300)); [ "$rc" = 0 ] || bad "K9 sweep $k rc $rc"; done; }
reset; replay_journal; replay_sweeps 9
expect "K9 the replay of the real free-model lines: no mail" 0 "$(sent)"; expect "K9 and no incident" 0 "$(states)"
# K9b an old free down incident (subq-savant-1.4-free) is dropped in silence; its replay trips/UP never open or close anything.
reset; replay_journal
mkold down:opencode-go/subq-savant-1.4-free "2026-12-09T13:50:00Z" $((T0 - 600)) $((T0 - 1200))
replay_sweeps 18   # the sweeps of 13:54:04 to 15:19:04
expect "K9b the old free down state is gone and nothing was mailed" 0 "$(sent)"; expect "K9b no incident open" 0 "$(states)"
run $((T0 + 18 * 300)); expect "K9b still silent after the hold would have run" 0 "$(sent)"

# ---- Round seven (review af-r1 of the commit above; failure list, written before the fix) ----
#  M1  a trip then an UP in one read does not clear and restart the hold (the hold keeps the older UP's time)
#  M2  a gap between sweeps longer than the 10-minute window loses a trip and a DOWN, and the hold closes the incident
#  M3  an old state's stored "[redacted]" title and detail are mailed on a reminder or a recovery no down line refreshed
#  M4  a trip seen in an open incident does not refresh last_seen, so the 7-day close can fire minutes after a trip
#  M5  the recovered mail does not count the trips of its own closing sweep
#  M6  a corrupt trips, up_at, trip_markn, trip_mark is used instead of the state being set aside
#  M7  the first sweep after the deploy mails "retired" for the uncatalogued trip line whose old trip state it just dropped
#  M8  a retired mail maild never accepted is dropped at 7 days
#  M9  the stamp of the last complete sweep is not kept, or is advanced by a sweep whose journal read failed
#  M10 a hold carried across an unknown gap (no stamp, or a stamp over 7 days old) closes the incident
fi
if section; then
# M1
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 300))                                   # the hold runs from NOW+300
{ gwat $((NOW + 1100)) "$(gl 3)"; gwat $((NOW + 1130)) "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + 1200))   # a trip, then an UP, in one read
rm "$root/gateway-journal"; run $((NOW + 300 + HOLD + 60))
expect "M1 past the first UP's hold, inside the second's: still open, no mail" 1 "$(sent)"; expect "M1 still open" 1 "$(states)"
run $((NOW + 1130 + HOLD - 10)); expect "M1 ten seconds short of the second UP's hold: open" 1 "$(sent)"
run $((NOW + 1130 + HOLD + 10)); expect "M1 the second UP has held: one recovery" 2 "$(sent)"; expect "M1 closed" 0 "$(states)"
fi
if section; then
# M2 a 65-minute gap with a trip and a DOWN in it
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
gw "$(gl 5)" >"$root/gateway-journal"; run $((NOW + 300))
{ gwat $((NOW + 1800)) "$(gl 3)"; gwat $((NOW + 2700)) "$(gl 2)"; } >"$root/gateway-journal"
run $((NOW + 300 + 3900))
expect "M2 a 65-minute gap holding a trip and a DOWN: no recovered mail" 1 "$(sent)"; expect "M2 the incident is open" 1 "$(states)"
grep -q '^trips=1$' "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state" && ok || bad "M2 the trip of the gap is not counted: $(cat "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state")"
fi
if section; then
# M3 the host's real old long-id state (a paid primary model), no gateway line at all
reset; M3MOD="synthetic/hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"; key="supply:down:$M3MOD"
printf 'key=%s\nkind=supply\nname=down:%s\nsince=2026-12-09T13:58:22Z\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: model [redacted] has had no success since 2026-12-09T13:58:22Z\ndetail=Model [redacted]: last refusal seen at 2026-12-09T14:29:54+0000; no success seen since 2026-12-09T13:58:22Z (6 refusals since then, no success since the gateway started). Stored text.\nday=\n' \
  "$key" "$M3MOD" $((NOW - 1500)) $((NOW - 300)) $((NOW - 600)) >"$root/state/$(shaof "$key").state"
echo "gateway: SUPPLY-MODEL-DOWN provider=synthetic model=hf:deepseek-ai/DeepSeek-V4.1-Flash-1017 since=2026-12-09T13:58:22Z minutes=31 refusals=6" >"$root/state/$(shaof "$key").evidence"
run $((NOW + 86400)); expect "M3 the 24-hour reminder of an old state, no down line: one mail" 1 "$(sent)"
case "$(subj 1)" in *"[redacted]"*) bad "M3 redacted reminder subject: $(subj 1)" ;; "still failing: model supply: model $M3MOD has had no success since 2026-12-09T13:58:22Z") ok ;; *) bad "M3 reminder subject: $(subj 1)" ;; esac
case "$(body 1)" in *"[redacted]"*) bad "M3 redacted reminder body: $(body 1)" ;; *"$M3MOD"*) ok ;; *) bad "M3 reminder body lacks the id: $(body 1)" ;; esac
gw "gateway: SUPPLY-MODEL-UP provider=synthetic model=hf:deepseek-ai/DeepSeek-V4.1-Flash-1017 down_since=2026-12-09T13:58:22Z refusals=6" >"$root/gateway-journal"; run $((NOW + 86700)); rm "$root/gateway-journal"
run $((NOW + 86700 + HOLD)); expect "M3 held: one recovery" 2 "$(sent)"
case "$(subj 2)" in *"[redacted]"*) bad "M3 redacted recovery subject: $(subj 2)" ;; "recovered: model supply: model $M3MOD has"*) ok ;; *) bad "M3 recovery subject: $(subj 2)" ;; esac
case "$(body 2)" in *"[redacted]"*) bad "M3 redacted recovery body: $(body 2)" ;; *"$M3MOD"*) ok ;; *) bad "M3 recovery body lacks the id: $(body 2)" ;; esac
fi
if section; then
# M4 a trip seen near day 7 keeps the incident open past day 7
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
gw "$(gl 3)" >"$root/gateway-journal"; run $((NOW + 604800 - 300)); rm "$root/gateway-journal"
before="$(sent)"; run $((NOW + 604800 + 300))
expect "M4 a trip 10 minutes before the seventh day: not closed as no longer observed (no mail)" "$before" "$(sent)"; expect "M4 still open" 1 "$(states)"
fi
if section; then
# M5 the trip of the closing sweep is in the recovered mail
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
{ gwat $((NOW + 100)) "$(gl 3)"; gwat $((NOW + 200)) "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + 4000))
expect "M5 a trip and an UP inside a long gap, the hold already past at the sweep: one recovery" 2 "$(sent)"; expect "M5 closed" 0 "$(states)"
case "$(body 2)" in *"1 breaker trip"*) ok ;; *) bad "M5 the recovery does not count the trip of its closing sweep: $(body 2)" ;; esac
fi
if section; then
# M6 corrupt new fields set the state aside
for f in 'trips=abc' 'up_at=12x' 'trip_markn=-1' 'trip_mark=a b|c'; do
  reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) ""
  stf="$root/state/$(shaof "supply:down:$SQ").state"; { grep -v "^${f%%=*}=" "$stf"; echo "$f"; } >"$root/x"; mv "$root/x" "$stf"
  run $NOW; expect "M6 [$f] rc" 1 $rc; expect "M6 [$f] no mail" 0 "$(sent)"; expect "M6 [$f] set aside" 1 "$(ls "$root/state" | grep -c '\.corrupt$')"
done
fi
if section; then
# M7 the first sweep after the deploy, with the old trip incident of an uncatalogued name on file and its trip line in the window
reset; mkold 'trip:devin/*' "2026-12-09T14:00:00Z" $((NOW - 900)) $((NOW - 1000))
gw "$(gl 4)" >"$root/gateway-journal"; run $NOW
expect "M7 no retired mail for what the owner was already told" 0 "$(sent)"
[ -f "$root/state/$(shaof 'supply:retired:devin').state" ] && ok || bad "M7 the old mailed trip incident was not carried into the retired incident"
[ -f "$root/state/$(shaof 'supply:trip:devin/*').state" ] && bad "M7 the old trip state is still there" || ok
gw "gateway: SUPPLY-BREAKER-TRIP provider=devin model=* trip=0 uncatalogued=30" >"$root/gateway-journal"; run $((NOW + 300)); expect "M7 and later lines of it mail nothing" 0 "$(sent)"
fi
if section; then
# M8 a retired mail that maild did not accept is not dropped at 7 days
reset; echo 500 >"$root/curl-code"; gw "$(gl 4)" >"$root/gateway-journal"; run $NOW; rm "$root/gateway-journal"
run $((NOW + 604800 + 1000)); expect "M8 seven days with maild down: the incident is kept" 1 "$(states)"
rm "$root/curl-code"; run $((NOW + 604800 + 1300))
expect "M8 maild back: the one mail is accepted" 1 "$(acc)"; expect "M8 and then it ends in silence at the next 7 days" 1 "$(states)"
fi
if section; then
# M9 the stamp of the last complete sweep
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
expect "M9 a complete sweep writes its time" "$NOW" "$(cat "$root/state/.supply-through" 2>/dev/null)"
touch "$root/journal-fail"; run $((NOW + 300)); rm "$root/journal-fail"
expect "M9 a sweep whose journal read failed does not advance it" "$NOW" "$(cat "$root/state/.supply-through" 2>/dev/null)"
run $((NOW + 600)); expect "M9 the next complete sweep does" $((NOW + 600)) "$(cat "$root/state/.supply-through" 2>/dev/null)"
fi
if section; then
# M10 a hold carried over an unknown gap closes nothing
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW - HOLD - 100))
run $NOW; expect "M10 no stamp (unknown gap): a hold from before it is not believed, no recovery" 0 "$(sent)"; expect "M10 open" 1 "$(states)"
run $((NOW + 300)); expect "M10 the next sweep does not revive it" 0 "$(sent)"
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW - HOLD - 100)); echo $((NOW - 300)) >"$root/state/.supply-through"
run $NOW; expect "M10 with a stamp five minutes old the same hold closes: one recovery" 1 "$(sent)"
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW - HOLD - 100)); echo $((NOW - 8 * 86400)) >"$root/state/.supply-through"
run $NOW; expect "M10 a stamp 8 days old is an unknown gap: no recovery" 0 "$(sent)"


# ---- Round eight (review af-r2; the principle: an incident closes only on PROVEN coverage, and the stamp moves only when every write succeeded) ----
#  N1  the evidence the deployed version stored (model=[redacted]) is mailed on a reminder, recovery, combined or unobserved mail
#  N2  the supply read after a gap is not bounded at the source (no grep), or falls back to an unfiltered read when -g fails
#  N3  the journal's oldest entry is not read: a journal that starts after the stamp is believed to cover it
#  N4  a write into the sweep's temp directory fails and the stamp still advances
#  N5  an old trip incident for uncatalogued names that was never mailed is dropped, so its one mail is never sent
#  N6  the recovered mail prints a stale newest-trip time; the combined and unobserved mails omit the trips
#  N7  redact_keeping swaps an id inside a keyword or inside a longer token
#  N9  an old line read twice is counted twice
#  N10 an up_at in the future (a clock step) is believed
#  N11 the read is hand-padded by 60 seconds
#  N12 a stamp with a leading zero aborts the sweep
fi
if section; then
N1MOD="synthetic/hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"; N1B="${N1MOD#*/}"
mkoldice() { # mailed last_seen [evidence line]: an old long-id paid-primary down state with a [redacted] title/detail
  local key="supply:down:$N1MOD"
  printf 'key=%s\nkind=supply\nname=down:%s\nsince=2026-12-09T13:58:22Z\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: model [redacted] has had no success since 2026-12-09T13:58:22Z\ndetail=Model [redacted]: last refusal seen at 2026-12-09T14:29:54+0000; no success seen since 2026-12-09T13:58:22Z (6 refusals since then). Stored text.\nday=\n' \
    "$key" "$N1MOD" "$2" "$2" "$1" >"$root/state/$(shaof "$key").state"
  printf '2026-12-09T14:29:54+0000 host gateway[1]: gateway: SUPPLY-MODEL-DOWN provider=synthetic model=[redacted] since=2026-12-09T13:58:22Z minutes=31 refusals=6 last_success=none-since-start pools=default:lead\n' >"$root/state/$(shaof "$key").evidence"
}
nored() { case "$(body "$1")$(subj "$1")" in *"[redacted]"*) bad "N1 $2: [redacted] in mail $1: $(body "$1")" ;; *) ok ;; esac
  case "$(body "$1")" in *"model=$N1B"*) ok ;; *) bad "N1 $2: the evidence does not name the model: $(body "$1")" ;; esac; }
# N1 reminder
reset; mkoldice $((NOW - 600)) $((NOW - 300)); echo $((NOW - 300)) >"$root/state/.supply-through"
run $((NOW + 86400)); expect "N1 reminder: one mail" 1 "$(sent)"; nored 1 reminder
# N1 recovered
gw "gateway: SUPPLY-MODEL-UP provider=synthetic model=$N1B down_since=2026-12-09T13:58:22Z refusals=6" >"$root/gateway-journal"; run $((NOW + 86700)); rm "$root/gateway-journal"
run $((NOW + 86700 + HOLD)); expect "N1 recovered: one mail" 2 "$(sent)"; nored 2 recovered
# N1 combined (the old state was never mailed)
reset; mkoldice 0 $((NOW - 300)); echo 500 >"$root/curl-code"; echo $((NOW - 300)) >"$root/state/.supply-through"
gw "gateway: SUPPLY-MODEL-UP provider=synthetic model=$N1B down_since=2026-12-09T13:58:22Z refusals=6" >"$root/gateway-journal"; run $NOW; rm "$root/gateway-journal"
rm "$root/curl-code"; before="$(sent)"; run $((NOW + HOLD)); expect "N1 combined: one accepted mail" 1 "$(acc)"; nored $(sent) combined
case "$(subj $(sent))" in *"already cleared") ok ;; *) bad "N1 combined subject: $(subj $(sent))" ;; esac
# N1 unobserved
reset; mkoldice $((NOW - 604800 - 200)) $((NOW - 604800 - 100)); echo $((NOW - 300)) >"$root/state/.supply-through"
run $NOW; expect "N1 unobserved: one mail" 1 "$(sent)"; nored 1 unobserved
case "$(subj 1)" in "no longer observed"*) ok ;; *) bad "N1 unobserved subject: $(subj 1)" ;; esac
fi
if section; then
# N2 the post-gap read is bounded at the source and has no unfiltered fallback
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW; rm -f "$root/calls"; run $((NOW + 300))
grep -q "journalctl supply .*--since @$NOW .*-g gateway: SUPPLY-" "$root/calls" && ok || bad "N2 no filtered read from the stamp: $(cat "$root/calls" 2>/dev/null | grep journalctl | head -3)"
grep 'journalctl gateway' "$root/calls" | grep -q -- '--since @' && bad "N2 an unfiltered read from the stamp" || ok
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW - HOLD - 100)); echo $((NOW - 300)) >"$root/state/.supply-through"; touch "$root/no-grep"
run $NOW; expect "N2 grep unsupported: the read failed, no recovery over an unread gap" 0 "$(sent)"; expect "N2 open" 1 "$(states)"
grep 'journalctl gateway' "$root/calls" | grep -q -- '--since @' && bad "N2 fell back to an unfiltered long read" || ok
expect "N2 the failed read is an error line" 1 $rc
grep -q '^up_at=$' "$root/state/$(shaof "supply:down:$SQ").state" && ok || bad "N2 the hold was kept over an unknown gap: $(grep up_at "$root/state/$(shaof "supply:down:$SQ").state")"
fi
if section; then
# N3 retention must cover the stamp
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW - HOLD - 100)); echo $((NOW - 300)) >"$root/state/.supply-through"; echo $((NOW - 200)) >"$root/retention-start"
run $NOW; expect "N3 the journal starts after the stamp: unknown gap, no recovery" 0 "$(sent)"; expect "N3 open" 1 "$(states)"
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW - HOLD - 100)); echo $((NOW - 300)) >"$root/state/.supply-through"; echo $((NOW - 400)) >"$root/retention-start"
run $NOW; expect "N3 the journal covers the stamp: the same hold closes" 1 "$(sent)"
fi
if section; then
# N4 a failed write into the temp directory: the stamp does not advance
printf '#!/bin/sh\nd="$(/usr/bin/mktemp "$@")" || exit 1\ncase " $* " in *" -d "*) ln -s /dev/full "$d/trips" ;; esac\necho "$d"\n' >"$root/bin/mktemp"; chmod +x "$root/bin/mktemp"
reset; echo $((NOW - 300)) >"$root/state/.supply-through"; gw "$(gl 3)" >"$root/gateway-journal"; run $NOW
expect "N4 a trip line that could not be written: rc" 1 $rc; expect "N4 the stamp stays" "$((NOW - 300))" "$(cat "$root/state/.supply-through")"
rm -f "$root/bin/mktemp"
fi
if section; then
# N5 an old trip incident for uncatalogued names that maild never took still sends its one mail
reset; mkold 'trip:devin/*' "2026-12-09T14:00:00Z" 0 $((NOW - 1000)); echo $((NOW - 300)) >"$root/state/.supply-through"
run $NOW; expect "N5 the pending old mail is sent once, as the retired mail" 1 "$(acc)"
case "$(subj 1)" in *"retired model still being called"*) ok ;; *) bad "N5 subject: $(subj 1)" ;; esac
run $((NOW + 300)); expect "N5 and not again" 1 "$(acc)"
fi
if section; then
# N6 the closing sweep's newest trip, and the trips in the combined and unobserved mails
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
{ gwat $((NOW + 100)) "$(gl 3)"; gwat $((NOW + 200)) "$(gl 5)"; } >"$root/gateway-journal"; run $((NOW + 4000))
case "$(body 2)" in *"the newest at $(isoz $((NOW + 100)))"*) ok ;; *) bad "N6 recovered mail names a stale newest trip: $(body 2)" ;; esac
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" 0 $((NOW - 1200)) $((NOW - HOLD - 100)) 2; echo $((NOW - 300)) >"$root/state/.supply-through"
run $NOW; case "$(subj 1)" in *"already cleared") ok ;; *) bad "N6 combined subject: $(subj 1)" ;; esac
case "$(body 1)" in *"2 breaker trip"*) ok ;; *) bad "N6 combined mail omits the trips: $(body 1)" ;; esac
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 604800 - 200)) $((NOW - 604800 - 300)) "" 2; echo $((NOW - 300)) >"$root/state/.supply-through"
run $NOW; case "$(subj 1)" in "no longer observed"*) ok ;; *) bad "N6 unobserved subject: $(subj 1)" ;; esac
case "$(body 1)" in *"2 breaker trip"*) ok ;; *) bad "N6 unobserved mail omits the trips: $(body 1)" ;; esac
fi
if section; then
# N7 redact_keeping swaps an id only as a whole token
{ sed -n '/^ci() {/,/^build_redact_args$/p' "$SCRIPT"; sed -n '/^redact_keeping() {/,/^}/p' "$SCRIPT"; } >"$root/rk.sh"
rk() { bash -c 'source "$1"; shift; redact_keeping "$@"' _ "$root/rk.sh" "$@"; }
case "$(printf 'x apikey=supersecretvalue1234 y' | rk key)" in *supersecretvalue1234*) bad "N7 an id inside a keyword hid a credential" ;; *) ok ;; esac
case "$(printf 'pools=a,xK9fQ2mZ7Liceman-contributor-freeP4rT8wY1,b' | rk "$ICE" "$ICEB")" in *P4rT8wY1*) bad "N7 a token that embeds the id was kept whole" ;; *) ok ;; esac
case "$(printf 'provider=opencode-go model=iceman-contributor-free since' | rk "$ICE" "$ICEB")" in *"model=iceman-contributor-free since"*) ok ;; *) bad "N7 the bare model after = was not kept" ;; esac
case "$(printf 'a %s %s b' "$ICE" "$ICE" | rk "$ICE" "$ICEB")" in "a $ICE $ICE b") ok ;; *) bad "N7 two neighbouring ids: $(printf 'a %s %s b' "$ICE" "$ICE" | rk "$ICE" "$ICEB")" ;; esac
fi
if section; then
# N9 a line the next read sees again (the read starts AT the stamp, not after it) is counted once
reset; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
gwat $((NOW + 300)) "$(gl 3)" >"$root/gateway-journal"; run $((NOW + 300)); run $((NOW + 600)); run $((NOW + 900))
grep -q '^trips=1$' "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state" && ok || bad "N9 the trip line read twice is not counted once: $(cat "$root/state/$(shaof 'supply:down:devin/swe-2-flash').state")"
fi
if section; then
# N10 an up_at in the future
reset; mkhold "down:$SQ" "2026-12-09T13:50:00Z" $((NOW - 600)) $((NOW - 1200)) $((NOW + 5000)); echo $((NOW - 300)) >"$root/state/.supply-through"
run $NOW; grep -q '^up_at=$' "$root/state/$(shaof "supply:down:$SQ").state" && ok || bad "N10 a hold from the future is believed: $(grep up_at "$root/state/$(shaof "supply:down:$SQ").state")"
fi
if section; then
# N11 no hand-picked padding
grep -q 'SUPPLY_READ_SLACK' "$SCRIPT" && bad "N11 the 60 s slack is back" || ok
fi
if section; then
# N12 a stamp with a leading zero
reset; echo 08 >"$root/state/.supply-through"; gw "$(gl 2)" >"$root/gateway-journal"; run $NOW
expect "N12 rc" 0 $rc; expect "N12 the DOWN is mailed" 1 "$(sent)"; expect "N12 the stamp is rewritten" "$NOW" "$(cat "$root/state/.supply-through")"

# ---- Round nine (2026-12-17 alert hygiene: free-model silence, pool/credit/payment-429, subscription spend, S3 freshness) ----
#  P1 free/fallback-only down lines and pre-existing free down:* state files are dropped in silence (no mail, no state)
#  P2 SUPPLY-POOL-DOWN opens one pool:<pool> incident (alert, 24h reminder, recovered on POOL-UP); a healthy member or
#     DOWN+UP in one read opens nothing; a forged pool line does nothing
#  P3 SUPPLY-CREDIT-LOW opens one credit:openrouter incident (alert, 24h reminder, recovered on SUPPLY-CREDIT-OK);
#     first healthy OK alone opens nothing; a forged credit line does nothing
#  P4 HTTP 402 credits and OpenRouter HTTP 429 free-models-per-day-high-balance are distinct incidents and mail texts
#  P5 chatgpt subscription spend ("(sub)" or old "(est)") never opens uncapped:chatgpt; an old uncapped:chatgpt state is dropped silently
#  P6 obsolete kind=drive state files are dropped silently; a failed go-choir-s3-backup-freshness unit mails as a failed unit
fi
if section; then
P1KEY='supply:down:opencode-go/iceman-contributor-free'
reset
printf 'key=%s\nkind=supply\nname=down:opencode-go/iceman-contributor-free\nsince=2026-12-09T13:58:22Z\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: model opencode-go/iceman-contributor-free has had no success since 2026-12-09T13:58:22Z\ndetail=old\nday=\n' \
  "$P1KEY" $((NOW - 1000)) $((NOW - 300)) $((NOW - 900)) >"$root/state/$(shaof "$P1KEY").state"
echo "old evidence" >"$root/state/$(shaof "$P1KEY").evidence"
gw "gateway: SUPPLY-MODEL-DOWN provider=openrouter model=~recursive/flint-latest:free since=2026-12-09T13:58:22Z minutes=15 refusals=16 last_success=none-since-start pools=-" >"$root/gateway-journal"
run $NOW
expect "P1 no mail for a free down line or dropped free state" 0 "$(sent)"
expect "P1 free state and evidence dropped" 0 "$(states_all)"
expect "P1 rc" 0 $rc

fi
if section; then
reset; gw "$GL_POOL_DOWN" >"$root/gateway-journal"; run $NOW
expect "P2 pool down: one mail" 1 "$(sent)"; expect "P2 pool state open" 1 "$(states)"
case "$(subj 1)" in *"model supply: model pool default has no healthy model since 2026-12-08T05:42:45Z"*) ok ;; *) bad "P2 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"devin/swe-2-flash"*"SUPPLY-POOL-DOWN"*) ok ;; *) bad "P2 body lacks down model or evidence: $(body 1)" ;; esac
run $((NOW + 300)); expect "P2 silent while still down" 1 "$(sent)"
run $((NOW + 86400 + 10)); expect "P2 24h reminder" 2 "$(sent)"
case "$(subj 2)" in "still failing: model supply: model pool default has no healthy model since"*) ok ;; *) bad "P2 reminder subject: $(subj 2)" ;; esac
gw "$GL_POOL_UP" >"$root/gateway-journal"; run $((NOW + 90000))
expect "P2 pool up: one recovery mail" 3 "$(sent)"; expect "P2 pool incident closed" 0 "$(states)"
case "$(subj 3)" in "recovered: model supply: model pool default has no healthy model since"*) ok ;; *) bad "P2 recovered subject: $(subj 3)" ;; esac
case "$(body 3)" in *"healthy model again"*) ok ;; *) bad "P2 recovered body: $(body 3)" ;; esac
fi
if section; then
reset; { gw "$GL_POOL_DOWN"; gw "$GL_POOL_UP"; } >"$root/gateway-journal"; run $NOW
expect "P2 pool down then up in one read: no mail" 0 "$(sent)"; expect "P2 and no state" 0 "$(states)"
fi
if section; then
reset; gw "gateway: provider call failed for autoputer x: \"devin: $GL_POOL_DOWN\"" >"$root/gateway-journal"; run $NOW
expect "P2 forged pool line: no mail" 0 "$(sent)"; expect "P2 forged pool line: no state" 0 "$(states)"
fi
if section; then
reset; gw "$GL_POOL_DOWN" >"$root/gateway-journal"; run $NOW; rm "$root/gateway-journal"
run $((NOW + 604800 - 10)); expect "P2 one second short of 7 days: open" 1 "$(states)"
run $((NOW + 604800 + 10)); expect "P2 7 days no line: closed as no longer observed" 0 "$(states)"
case "$(subj $(sent))" in "no longer observed (not a recovery): "*) ok ;; *) bad "P2 unobserved subject: $(subj $(sent))" ;; esac

fi
if section; then
reset; gw "$GL_CREDIT_LOW" >"$root/gateway-journal"; run $NOW
expect "P3 credit low: one mail" 1 "$(sent)"; expect "P3 credit state open" 1 "$(states)"
case "$(subj 1)" in *"OpenRouter balance is low ("*"4.99 remaining, threshold"*"5.00)"*) ok ;; *) bad "P3 credit subject: $(subj 1)" ;; esac
case "$(body 1)" in *"account remaining from /api/v1/credits: \$4.99"*"key limit remaining from /api/v1/key is \$364.61"*"SUPPLY-CREDIT-LOW"*"remaining_usd=4.99"*"key_remaining_usd=364.61"*) ok ;; *) bad "P3 credit body: $(body 1)" ;; esac
run $((NOW + 300)); gw "$GL_CREDIT_LOW" >"$root/gateway-journal"; run $((NOW + 600))
expect "P3 repeated low line: still one mail" 1 "$(sent)"
run $((NOW + 86400 + 10)); expect "P3 24h reminder while low" 2 "$(sent)"
gw "$GL_CREDIT_OK" >"$root/gateway-journal"; run $((NOW + 90000))
expect "P3 credit ok: one recovery mail" 3 "$(sent)"; expect "P3 credit incident closed" 0 "$(states)"
case "$(subj 3)" in "recovered: model supply: OpenRouter balance is low"*) ok ;; *) bad "P3 credit recovered subject: $(subj 3)" ;; esac
case "$(body 3)" in *"at or above the low-balance threshold again"*) ok ;; *) bad "P3 credit recovered body: $(body 3)" ;; esac
reset; gw "$GL_CREDIT_OK" >"$root/gateway-journal"; run $NOW
expect "P3 first healthy OK alone: no mail" 0 "$(sent)"; expect "P3 first healthy OK alone: no state" 0 "$(states)"
reset; gw "gateway: provider call failed for autoputer x: \"openrouter: $GL_CREDIT_LOW\"" >"$root/gateway-journal"; run $NOW
expect "P3 forged credit line: no mail" 0 "$(sent)"; expect "P3 forged credit line: no state" 0 "$(states)"

fi
if section; then
# P4: 402 and OpenRouter 429 free-model daily quota are separate incidents.
L402="2026-12-17T10:00:00+0000 host gateway[1]: gateway: the openrouter inference provider refused payment (402, insufficient credits)"
L429="2026-12-17T10:00:01+0000 host gateway[1]: gateway: the openrouter inference provider refused payment (429, free-models-per-day-high-balance)"
reset; echo "$L429" >"$root/gateway-journal"; run $NOW
expect "P4 429: one mail" 1 "$(sent)"; expect "P4 429: one state" 1 "$(states)"
case "$(subj 1)" in *"HTTP 429"*"free-models-per-day-high-balance"*) ok ;; *) bad "P4 429 subject: $(subj 1)" ;; esac
case "$(subj 1)" in *"HTTP 402"*) bad "P4 429 subject claims 402: $(subj 1)" ;; *) ok ;; esac
case "$(body 1)" in *"HTTP 429"*"free-models-per-day-high-balance"*"not HTTP 402 insufficient account credits"*) ok ;; *) bad "P4 429 body: $(body 1)" ;; esac
rm "$root/gateway-journal"; run $((NOW + 1850)); expect "P4 429 recovered after quiet period" 2 "$(sent)"
case "$(subj 2)" in recovered*"HTTP 429"*) ok ;; *) bad "P4 429 recovered subject: $(subj 2)" ;; esac
reset; { echo "$L402"; echo "$L429"; } >"$root/gateway-journal"; run $NOW
expect "P4 both refusal kinds: two mails" 2 "$(sent)"; expect "P4 both refusal kinds: two states" 2 "$(states)"
case "$(subj 1)|$(subj 2)" in *"a model provider refused payment (credits)"*"HTTP 429, free-models-per-day-high-balance"*|*"HTTP 429, free-models-per-day-high-balance"*"a model provider refused payment (credits)"*) ok ;; *) bad "P4 subjects: $(subj 1) | $(subj 2)" ;; esac

fi
if section; then
# P5: subscription-backed chatgpt never alerts as uncapped spend, and old uncapped:chatgpt state is dropped silently.
reset; { spend_line $((SNOW - 3600)) $D1 'chatgpt $0.50 (sub)'; spend_line $SNOW $D1 'chatgpt $0.60 (sub)'; } >"$root/spend-journal"; run $NOW
expect "P5 chatgpt (sub) spend: no mail" 0 "$(sent)"; expect "P5 chatgpt (sub) spend: no state" 0 "$(states)"
reset; { spend_line $((SNOW - 3600)) $D1 'chatgpt $0.50 (est)'; spend_line $SNOW $D1 'chatgpt $0.60 (est)'; } >"$root/spend-journal"; run $NOW
expect "P5 old chatgpt (est) line: no mail" 0 "$(sent)"; expect "P5 old chatgpt (est) line: no state" 0 "$(states)"
reset; key='supply:uncapped:chatgpt'
printf 'key=%s\nkind=supply\nname=uncapped:chatgpt\nsince=%s\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: spend on chatgpt, which has no daily cap\ndetail=old\nday=\n' \
  "$key" $((NOW - 1000)) $((NOW - 1000)) $((NOW - 300)) $((NOW - 600)) >"$root/state/$(shaof "$key").state"
echo "old evidence" >"$root/state/$(shaof "$key").evidence"
run $NOW; expect "P5 old uncapped:chatgpt state dropped in silence" 0 "$(sent)"; expect "P5 and no state left" 0 "$(states_all)"

fi
if section; then
# P6: obsolete drive state files are dropped silently; a failed S3 freshness unit mails like any failed unit.
reset; key='drive:stale'
printf 'key=%s\nkind=drive\nname=drive-stale\nsince=2026-12-01 00:00:00 UTC\nfirst=%s\nlast_seen=%s\nmailed=%s\n' \
  "$key" $((NOW - 1000)) $((NOW - 300)) $((NOW - 600)) >"$root/state/$(shaof "$key").state"
echo "old report" >"$root/state/$(shaof "$key").evidence"
run $NOW; expect "P6 obsolete drive state dropped in silence" 0 "$(sent)"; expect "P6 and no state left" 0 "$(states_all)"
reset; failed_unit go-choir-s3-backup-freshness.service "T1"; run $NOW
expect "P6 failed go-choir-s3-backup-freshness mails" 1 "$(sent)"
case "$(subj 1)" in *go-choir-s3-backup-freshness.service*failed*) ok ;; *) bad "P6 freshness unit subject: $(subj 1)" ;; esac

fi
if section; then
# P7: SUPPLY-CREDIT-UNKNOWN opens one credit-unknown:openrouter incident (alert, 24h reminder, recovered on SUPPLY-CREDIT-OK);
#     forged line does nothing; legacy paid fallback-only down:* state is dropped silently.
reset; gw "$GL_CREDIT_UNKNOWN" >"$root/gateway-journal"; run $NOW
expect "P7 credit unknown: one mail" 1 "$(sent)"; expect "P7 credit unknown state open" 1 "$(states)"
case "$(subj 1)" in *"OpenRouter balance check is failing (endpoint: credits)"*) ok ;; *) bad "P7 subject: $(subj 1)" ;; esac
case "$(body 1)" in *"failed 2 consecutive time(s) on endpoint credits"*"SUPPLY-CREDIT-UNKNOWN"*) ok ;; *) bad "P7 body: $(body 1)" ;; esac
run $((NOW + 300)); expect "P7 silent while still failing" 1 "$(sent)"
run $((NOW + 86400 + 10)); expect "P7 24h reminder" 2 "$(sent)"
gw "$GL_CREDIT_OK" >"$root/gateway-journal"; run $((NOW + 90000))
expect "P7 recovered on SUPPLY-CREDIT-OK" 3 "$(sent)"; expect "P7 closed" 0 "$(states)"
case "$(body 3)" in *"Both OpenRouter balance endpoints (/api/v1/credits and /api/v1/key) are readable again"*) ok ;; *) bad "P7 recovery body: $(body 3)" ;; esac
reset; gw "gateway: provider call failed for autoputer x: \"openrouter: $GL_CREDIT_UNKNOWN\"" >"$root/gateway-journal"; run $NOW
expect "P7 forged credit unknown: no mail" 0 "$(sent)"; expect "P7 forged credit unknown: no state" 0 "$(states)"
# Legacy paid fallback-only down state dropped silently
reset; key='supply:down:bedrock/us.anthropic.claude-haiku-5-5'
printf 'key=%s\nkind=supply\nname=down:bedrock/us.anthropic.claude-haiku-5-5\nsince=2026-12-09T13:58:22Z\nfirst=%s\nlast_seen=%s\nmailed=%s\ntitle=model supply: model bedrock/us.anthropic.claude-haiku-5-5 has had no success since 2026-12-09T13:58:22Z\ndetail=Model bedrock/us.anthropic.claude-haiku-5-5: old. The catalogue lists it as: default:fallback (information only).\nday=\n' \
  "$key" $((NOW - 1000)) $((NOW - 300)) $((NOW - 600)) >"$root/state/$(shaof "$key").state"
echo "old evidence" >"$root/state/$(shaof "$key").evidence"
run $NOW; expect "P7 legacy paid fallback-only down state dropped silently" 0 "$(sent)"; expect "P7 no state left" 0 "$(states_all)"

# ---- Round ten: paper health alerts (owner, 2026-12-21: paper OOM/publish outages went unnoticed) ----
#  Q1  a PAPER-HEALTH-ALERT kind=oom_kill line mails once and records the paper:<kind>:<vm> state file
#  Q2  repeated alerts do not flood
#  Q3  PAPER-HEALTH-OK closes the incident and mails recovery once; a later OK mails nothing
#  Q4  publish_stale and health_unhealthy (and disk_critical/inference_quiet) work identically
#  Q5  a failed probe journal read closes nothing and raises the exit status
#  Q6  forged, mid-line, unanchored or malformed lines never open an incident or mail

fi
if section; then
reset; pw_alert oom_kill "$PVM" count=2 >"$root/paper-journal"
run $NOW; expect "Q1 alert rc" 0 $rc; expect "Q1 one mail" 1 "$(sent)"; expect "Q1 one state" 1 "$(states)"
f="$root/state/$(shaof "paper:oom_kill:$PVM").state"
[ -f "$f" ] && ok || bad "Q1 state file for paper:oom_kill:$PVM not written"
grep -q "^key=paper:oom_kill:$PVM$" "$f" && ok || bad "Q1 state key: $(cat "$f" 2>/dev/null)"
case "$(subj 1)" in *oom*|*OOM*) ok ;; *) bad "Q1 subject: $(subj 1)" ;; esac
case "$(subj 1)" in *"$PVM"*) ok ;; *) bad "Q1 subject lacks vm: $(subj 1)" ;; esac
# Q2 repeated alert on the next sweeps: no flood, one state
run $((NOW + 300)); run $((NOW + 600))
expect "Q2 repeated alert silent" 1 "$(sent)"; expect "Q2 still one state" 1 "$(states)"
# Q3 OK closes and mails recovery once
pw_ok oom_kill "$PVM" >"$root/paper-journal"
run $((NOW + 900)); expect "Q3 recovered mail" 2 "$(sent)"
case "$(subj 2)" in recovered*"$PVM"*|recovered*oom*|recovered*OOM*) ok ;; *) bad "Q3 recovered subject: $(subj 2)" ;; esac
expect "Q3 state gone" 0 "$(states)"
run $((NOW + 1200)); pw_ok oom_kill "$PVM" >"$root/paper-journal"; run $((NOW + 1500))
expect "Q3 OK with no open incident mails nothing" 2 "$(sent)"; expect "Q3 no state after lone OK" 0 "$(states)"
# 24h reminder while still open
fi
if section; then
reset; pw_alert oom_kill "$PVM" count=1 >"$root/paper-journal"; run $NOW
run $((NOW + 86400 + 10)); expect "Q2 24h reminder" 2 "$(sent)"
case "$(subj 2)" in "still failing"*) ok ;; *) bad "Q2 reminder subject: $(subj 2)" ;; esac

fi
if section; then
# Q4 publish_stale (uses the <3> priority prefix form), health_unhealthy, disk_critical, inference_quiet
for spec in "publish_stale|<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=publish_stale vm=$PVM detail=age_min=120|paper-liveness-probe: PAPER-HEALTH-OK kind=publish_stale vm=$PVM" \
            "health_unhealthy|paper-liveness-probe: PAPER-HEALTH-ALERT kind=health_unhealthy vm=$PVM detail=503_store_stalled|paper-liveness-probe: PAPER-HEALTH-OK kind=health_unhealthy vm=$PVM" \
            "disk_critical|paper-liveness-probe: PAPER-HEALTH-ALERT kind=disk_critical vm=$PVM detail=used_pct=94.5|paper-liveness-probe: PAPER-HEALTH-OK kind=disk_critical vm=$PVM" \
            "inference_quiet|paper-liveness-probe: PAPER-HEALTH-ALERT kind=inference_quiet vm=$PVM detail=minutes=30|paper-liveness-probe: PAPER-HEALTH-OK kind=inference_quiet vm=$PVM"; do
  kind="${spec%%|*}"; rest="${spec#*|}"; alert="${rest%%|*}"; okline="${rest#*|}"
  reset; pw "$alert" >"$root/paper-journal"; run $NOW
  expect "Q4 $kind alert mails once" 1 "$(sent)"
  [ -f "$root/state/$(shaof "paper:$kind:$PVM").state" ] && ok || bad "Q4 $kind state file missing"
  pw "$alert" >"$root/paper-journal"; run $((NOW + 300)); expect "Q4 $kind repeated alert silent" 1 "$(sent)"
  pw "$okline" >"$root/paper-journal"; run $((NOW + 600)); expect "Q4 $kind OK mails recovery once" 2 "$(sent)"
  case "$(subj 2)" in recovered*) ok ;; *) bad "Q4 $kind recovery subject: $(subj 2)" ;; esac
  expect "Q4 $kind state gone" 0 "$(states)"
  run $((NOW + 900)); expect "Q4 $kind stays silent" 2 "$(sent)"
done
fi
if section; then
# An alert and an OK in one read: the latest line decides (OK closes; never mailed alert opens nothing).
reset; { pw_alert oom_kill "$PVM" count=1; pw_ok oom_kill "$PVM"; } >"$root/paper-journal"; run $NOW
expect "Q4 alert then OK in one read: no mail" 0 "$(sent)"; expect "Q4 alert then OK in one read: no state" 0 "$(states)"
reset; pw_alert oom_kill "$PVM" count=1 >"$root/paper-journal"; run $NOW
{ pw_ok oom_kill "$PVM"; pw_alert oom_kill "$PVM" count=3; } >"$root/paper-journal"; run $((NOW + 300))
expect "Q4 OK then newer alert: still open, no recovery" 1 "$(sent)"; expect "Q4 OK then newer alert: state kept" 1 "$(states)"

fi
if section; then
# Q5 failed probe journal read: closes nothing, raises rc
reset; pw_alert oom_kill "$PVM" count=2 >"$root/paper-journal"; run $NOW
touch "$root/paper-journal-fail"; run $((NOW + 300))
expect "Q5 failed read rc" 1 $rc; expect "Q5 failed read closes nothing" 1 "$(sent)"; expect "Q5 state kept" 1 "$(states)"
pw_ok oom_kill "$PVM" >"$root/paper-journal"; run $((NOW + 600)); expect "Q5 failed read did not lose the OK" 1 "$(sent)"
rm "$root/paper-journal-fail"; run $((NOW + 900)); expect "Q5 recovery once read returns" 2 "$(sent)"; expect "Q5 closed" 0 "$(states)"

fi
if section; then
# Q6 forged lines never open an incident or mail
reset; {
  pw "guest says paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm=$PVM detail=count=1"
  pw "paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm=$PVM detail=count=1 extra"
  pw "paper-liveness-probe: PAPER-HEALTH-ALERT kind=not_a_kind vm=$PVM detail=count=1"
  pw "paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm=bad/vm detail=count=1"
  pw "paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm=$PVM detail=count=1;touch"
  pw "xpaper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm=$PVM detail=count=1"
  echo "paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm=$PVM detail=count=1"
} >"$root/paper-journal"
run $NOW; expect "Q6 forged lines: no mail" 0 "$(sent)"; expect "Q6 forged lines: no state" 0 "$(states)"; expect "Q6 forged lines rc" 0 $rc

fi
echo "@shard $pass $fail $sections $ran"
[ "$fail" -eq 0 ]
