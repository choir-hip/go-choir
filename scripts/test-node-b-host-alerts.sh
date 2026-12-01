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
#  B8  the same unit failing again at a new time is not a new incident (and
#      the old incident's mail says "recovered" while it is failing)
#  B9  a payment refusal line sends no mail; the incident ends before 30
#      minutes without a line, or never ends
#  B10 a token, key or bearer value in the journal tail reaches the mail
#  B11 the credential header unreadable: the script calls maild anyway
#  B12 the test subcommand sends no [TEST] mail, or touches state
#  B13 a healthy host mails or writes state
set -u
HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/node-b-host-alerts"
pass=0; fail=0
ok() { pass=$((pass + 1)); }
bad() { fail=$((fail + 1)); echo "FAIL: $1"; }
root="$(mktemp -d)"; trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/state" "$root/sent"
echo 'X-Internal-Token: fake-test-credential' >"$root/header"

cat >"$root/bin/systemctl" <<'EOS'
#!/usr/bin/env bash
R="${FAKE_ROOT:?}"
case "$1" in
  list-units) cat "$R/failed" 2>/dev/null; exit 0 ;;
  show) for a in "$@"; do u="$a"; done; cat "$R/ts.$u" 2>/dev/null; exit 0 ;;
esac
exit 1
EOS
cat >"$root/bin/journalctl" <<'EOS'
#!/usr/bin/env bash
R="${FAKE_ROOT:?}"
case "$*" in
  *go-choir-gateway.service*) cat "$R/gateway-journal" 2>/dev/null ;;
  *) cat "$R/unit-journal" 2>/dev/null ;;
esac
exit 0
EOS
cat >"$root/bin/curl" <<'EOS'
#!/usr/bin/env bash
R="${FAKE_ROOT:?}"
out=""
while [ $# -gt 0 ]; do case "$1" in -o) out="$2"; shift ;; esac; shift; done
n=$(ls "$R/sent" | wc -l | tr -d ' ')
cat >"$R/sent/$((n + 1)).json"
echo '{"status":"sent"}' >"$out"
[ -f "$R/curl-exit" ] && exit "$(cat "$R/curl-exit")"
printf '%s' "$(cat "$R/curl-code" 2>/dev/null || echo 202)"
exit 0
EOS
chmod +x "$root/bin/"*

NOW=1800000000
run() { # ticks at ALERT_NOW=$1, extra args after
  local t="$1"; shift
  out="$(env FAKE_ROOT="$root" PATH="$root/bin:$PATH" ALERT_NOW="$t" ALERT_STATE_DIR="$root/state" \
    ALERT_TOKEN_HEADER_FILE="${HDR:-$root/header}" ALERT_MAILD_URL=http://127.0.0.1:1/x "$SCRIPT" "$@" 2>&1)"
  rc=$?
}
sent() { ls "$root/sent" | wc -l | tr -d ' '; }
reset() { rm -rf "$root/sent" "$root/state"; mkdir -p "$root/sent" "$root/state"; rm -f "$root/failed" "$root/gateway-journal" "$root/curl-code" "$root/curl-exit" "$root"/ts.* "$root/unit-journal"; }
subj() { jq -r .subject "$root/sent/$1.json"; }
body() { jq -r .body "$root/sent/$1.json"; }
expect() { # name want got
  if [ "$2" = "$3" ]; then ok; else bad "$1: want [$2] got [$3]"; fi
}
failed_unit() { printf '%s loaded failed failed desc\n' "$1" >>"$root/failed"; printf '%s' "$2" >"$root/ts.$1"; }

# B13 healthy
reset; run $NOW; expect "B13 healthy rc" 0 $rc; expect "B13 healthy mails" 0 "$(sent)"; expect "B13 state" 0 "$(ls "$root/state" | wc -l | tr -d ' ')"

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
expect "B4 state gone" 0 "$(ls "$root/state" | wc -l | tr -d ' ')"
run $((NOW + 2 * 86400 + 700)); expect "B4 silent after" 4 "$(sent)"

# B5 B6
reset; failed_unit a.service "T1"; echo 500 >"$root/curl-code"
run $NOW; expect "B5 rc nonzero" 1 $rc; expect "B5 no state" 0 "$(ls "$root/state" | wc -l | tr -d ' ')"
case "$out" in *"<3>"*) ok ;; *) bad "B5 not err priority: $out" ;; esac
rm "$root/curl-code"; echo 7 >"$root/curl-exit"
run $((NOW + 300)); expect "B5 curl failure rc" 1 $rc; expect "B5 curl failure no state" 0 "$(ls "$root/state" | wc -l | tr -d ' ')"
rm "$root/curl-exit"
run $((NOW + 600)); expect "B6 retry ok" 0 $rc; expect "B6 state after retry" 1 "$(ls "$root/state" | wc -l | tr -d ' ')"
# a failed reminder keeps retrying and does not reset the clock
echo 500 >"$root/curl-code"; before="$(sent)"
run $((NOW + 600 + 86500)); expect "B6 reminder fail rc" 1 $rc
rm "$root/curl-code"; run $((NOW + 600 + 86800)); expect "B6 reminder retried" $((before + 2)) "$(sent)"
# failed recovery mail leaves the state so it retries
rm "$root/failed"; echo 500 >"$root/curl-code"
run $((NOW + 200000)); expect "B6 recovery fail rc" 1 $rc; expect "B6 state kept" 1 "$(ls "$root/state" | wc -l | tr -d ' ')"

# B7
reset; printf 'run-r123.service loaded failed failed x\ngo-choir-host-alerts.service loaded failed failed x\n' >"$root/failed"
run $NOW; expect "B7 ignored" 0 "$(sent)"; expect "B7 rc" 0 $rc

# B8
reset; failed_unit b.service "T1"; run $NOW; expect "B8 first" 1 "$(sent)"
printf 'T2' >"$root/ts.b.service"; run $((NOW + 300))
expect "B8 new incident mails" 2 "$(sent)"
case "$(subj 2)" in recovered*) bad "B8 said recovered while failing" ;; *) ok ;; esac
expect "B8 one state file" 1 "$(ls "$root/state" | wc -l | tr -d ' ')"
run $((NOW + 600)); expect "B8 then silent" 2 "$(sent)"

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
expect "B9 state gone" 0 "$(ls "$root/state" | wc -l | tr -d ' ')"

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
HDR="$root/nonexistent" run $NOW; expect "B11 rc" 1 $rc; expect "B11 no call" 0 "$(sent)"

# B12
reset; run $NOW test; expect "B12 rc" 0 $rc; expect "B12 one mail" 1 "$(sent)"
case "$(subj 1)" in "[TEST]"*) ok ;; *) bad "B12 subject: $(subj 1)" ;; esac
expect "B12 no state" 0 "$(ls "$root/state" | wc -l | tr -d ' ')"
echo 500 >"$root/curl-code"; run $NOW test; expect "B12 failure rc" 1 $rc

echo "host alerts: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
