#!/usr/bin/env bash
# Behavioural test for scripts/choir-witness-probe (station C1 of the durable hosts
# mission). It drives the real script with a fake curl on PATH; it needs no Linux, no
# root and no network.
#
#   env -u BASH_ENV bash scripts/test-choir-witness-probe.sh
#
# FAILURE LIST (written before the script; each failed while the script did not exist,
# and the "can fail" column says what change to the script makes it fail again):
#   W1  both servers answer {"status":"ok"}: the unit passes and the record holds a
#       begin line, one observation per target with result "up", and an end line
#       (fails if an up target is recorded as anything else, or the unit fails)
#   W2  one server answers 503: the unit fails (exit 1) and the record says
#       "unhealthy" with the http code for that target and "up" for the other
#   W3  a refused connection (curl exit 7): result "unreachable" with the curl exit
#       code, never "up" and never a word that says the server is down; the unit fails
#   W4  a server that never answers: the look ends within the bound the script sets
#       (WITNESS_TIMEOUT plus a few seconds), is recorded "unreachable" with
#       timeout true, and the other target is still looked at afterwards
#   W5  a 200 whose body is not JSON is "malformed"; a 200 whose status is not "ok"
#       is "unhealthy"; both fail the unit
#   W6  targets file missing, empty, or only comments: the unit fails with exit 2
#       (the prober could not look: not 1, which means a server was seen not well),
#       the record says look-error and holds no observation, and nothing says "up"
#   W7  the record is append-only: a sentinel line already in it stays byte for byte
#       the first line after two runs, and the script has no truncating write to it
#   W8  each look is in the record before the next look starts, and the end line is
#       in the record before the unit exits (the fake reads the record's length at
#       every call; the exit status is read after the file)
#   W9  a record that cannot be written fails the unit with exit 2 and says so on
#       stderr; it is never an "all well"
#   W10 every observation is one line of valid JSON with an ISO time, an epoch, the
#       target and a result from the closed set up, unhealthy, unreachable, malformed
#   W11 a target line that is not an http(s) URL is recorded as look-error, the other
#       targets are still looked at, and the unit exits 2
#   W12 the script passes curl a time bound and a size bound and no -f/-L (the fake
#       logs its argv; this keeps the fake honest about what the real curl is asked)
#   W14 every line carries seq (its line number) and prev (the sha256 of the line before,
#       genesis for the first); two runs and a pre-existing line chain on; the verifier
#       passes an intact record (fails if a line is written without its chain fields)
#   W15 the verifier names a changed line, a removed line and an inserted line, and exits
#       2 on a record it cannot read (fails if it only compares counts)
#   W16 a name that does not resolve (curl 6) is "unresolvable", not "unreachable", and a
#       body over the size bound (curl 63) is "malformed", not "unreachable"
#   W13 the nix unit is a oneshot on a timer, reads this script, names the targets
#       path, has a timeout and the sandbox keys, and the module names no address
set -u
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/choir-witness-probe"
verify="$here/choir-witness-verify"
nixfile="$here/../witness/choir-witness.nix"
fail=0
pass=0
check() {
  if eval "$2"; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1"; echo "  condition: $2"; fi
}
command -v jq >/dev/null 2>&1 || { echo "FAIL: jq is not installed; no check ran"; exit 1; }
[ -f "$verify" ] || { echo "FAIL: $verify does not exist; no check ran"; exit 1; }
[ -f "$script" ] || { echo "FAIL: $script does not exist; no check ran"; exit 1; }

root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/state"
cat >"$root/bin/curl" <<'FAKECURL'
#!/usr/bin/env bash
# Fake curl. Behaviour per URL, chosen by the host part of the URL:
#   ok.example      200 {"status":"ok"}        degraded.example 200 {"status":"degraded"}
#   sick.example    503 {"status":"error"}     html.example     200 <html>
#   refused.example exit 7                     hang.example     never answers
args=("$@")
printf '%s\n' "$*" >>"${FAKE_ARGV_LOG:-/dev/null}"
url="${args[${#args[@]}-1]}"
out=""; wfmt=""
for ((i = 0; i < ${#args[@]}; i++)); do
  [ "${args[i]}" = "-o" ] && out="${args[i+1]}"
  [ "${args[i]}" = "-w" ] && wfmt="${args[i+1]}"
done
[ -n "${FAKE_RECORD_PROBE:-}" ] && [ -f "$FAKE_RECORD_PROBE" ] && wc -l <"$FAKE_RECORD_PROBE" | tr -d ' ' >>"$FAKE_RECORD_LENGTHS"
reply() { [ -n "$out" ] && printf '%s' "$2" >"$out"; [ -n "$wfmt" ] && printf '%s' "$1"; exit 0; }
case "$url" in
  *ok.example*) reply 200 '{"status":"ok","version":"x"}' ;;
  *degraded.example*) reply 200 '{"status":"degraded"}' ;;
  *sick.example*) reply 503 '{"status":"error"}' ;;
  *html.example*) reply 200 '<html>not json' ;;
  *refused.example*) exit 7 ;;
  *oversize.example*) exit 63 ;;
  *unresolv.example*) exit 6 ;;
  *hang.example*) exec sleep 60 ;;
  *) exit 6 ;;
esac
FAKECURL
chmod +x "$root/bin/curl"

targets="$root/targets"
record="$root/state/witness.jsonl"
run() {
  PATH="$root/bin:$PATH" WITNESS_TARGETS="$targets" WITNESS_RECORD="$record" WITNESS_TIMEOUT="${WITNESS_TIMEOUT:-2}" \
    FAKE_ARGV_LOG="$root/argv.log" FAKE_RECORD_PROBE="$record" FAKE_RECORD_LENGTHS="$root/lengths.log" \
    bash "$script" 2>"$root/stderr" >"$root/stdout"
}
reset() { rm -f "$record" "$root/argv.log" "$root/lengths.log"; : >"$root/stderr"; }
obs() { jq -c 'select(.kind=="observation")' "$record" 2>/dev/null; }
result_of() { obs | jq -r "select(.target|test(\"$1\")) | .result"; }

# W1
reset
printf 'https://ok.example/health\nhttps://ok.example:8443/health\n' >"$targets"
run; rc=$?
check "W1 both up: the unit passes" "[ $rc -eq 0 ]"
check "W1 two observations, both up" "[ \"\$(obs | wc -l | tr -d ' ')\" = 2 ] && [ \"\$(obs | jq -r .result | sort -u)\" = up ]"
check "W1 begin first, end last" "[ \"\$(head -1 '$record' | jq -r .kind)\" = look-begin ] && [ \"\$(tail -1 '$record' | jq -r .kind)\" = look-end ] && [ \"\$(tail -1 '$record' | jq -r .not_up)\" = 0 ]"

# W2
reset
printf 'https://ok.example/health\nhttps://sick.example/health\n' >"$targets"
run; rc=$?
check "W2 one unhealthy: the unit fails with 1" "[ $rc -eq 1 ]"
check "W2 the sick target is unhealthy with its http code" "[ \"\$(result_of sick)\" = unhealthy ] && [ \"\$(obs | jq -r 'select(.target|test(\"sick\")) | .http')\" = 503 ]"
check "W2 the other is still up" "[ \"\$(result_of ok)\" = up ]"
check "W2 the end line counts one not up" "[ \"\$(tail -1 '$record' | jq -r .not_up)\" = 1 ]"

# W3
reset
printf 'https://refused.example/health\nhttps://ok.example/health\n' >"$targets"
run; rc=$?
check "W3 a refused connection fails the unit with 1" "[ $rc -eq 1 ]"
check "W3 recorded unreachable with curl's exit code" "[ \"\$(result_of refused)\" = unreachable ] && [ \"\$(obs | jq -r 'select(.target|test(\"refused\")) | .curl_exit')\" = 7 ]"
check "W3 no record line calls anything down" "! grep -qi '\"down\"' '$record'"
check "W3 the record says the witness cannot tell the server from its own network" "obs | jq -r 'select(.result==\"unreachable\") | .note' | grep -qi 'own network'"

# W4
reset
printf 'https://hang.example/health\nhttps://ok.example/health\n' >"$targets"
start=$SECONDS
WITNESS_TIMEOUT=1 run; rc=$?
elapsed=$((SECONDS - start))
check "W4 a hanging server ends within the bound (took ${elapsed}s)" "[ $elapsed -le 10 ]"
check "W4 recorded unreachable with timeout true" "[ \"\$(result_of hang)\" = unreachable ] && [ \"\$(obs | jq -r 'select(.target|test(\"hang\")) | .timeout')\" = true ]"
check "W4 the next target was still looked at" "[ \"\$(result_of ok)\" = up ]"
check "W4 the unit fails" "[ $rc -eq 1 ]"

# W5
reset
printf 'https://html.example/health\nhttps://degraded.example/health\n' >"$targets"
run; rc=$?
check "W5 a 200 that is not JSON is malformed" "[ \"\$(result_of html)\" = malformed ]"
check "W5 a 200 whose status is not ok is unhealthy" "[ \"\$(result_of degraded)\" = unhealthy ]"
check "W5 the unit fails" "[ $rc -eq 1 ]"

# W6
for variant in missing empty comments; do
  reset
  rm -f "$targets"
  case "$variant" in
    empty) : >"$targets" ;;
    comments) printf '# nothing here\n\n   \n' >"$targets" ;;
  esac
  run; rc=$?
  check "W6 targets $variant: exit 2, not 1 and not 0" "[ $rc -eq 2 ]"
  check "W6 targets $variant: a look-error line, no observation" "[ \"\$(jq -r 'select(.kind==\"look-error\") | .kind' '$record' | head -1)\" = look-error ] && [ -z \"\$(obs)\" ]"
  check "W6 targets $variant: says so on stderr and never says up" "grep -qi 'targets' '$root/stderr' && ! grep -qiw 'up' '$root/stdout'"
done

# W7
reset
printf 'https://ok.example/health\n' >"$targets"
sentinel='{"kind":"sentinel","note":"written before the first run"}'
printf '%s\n' "$sentinel" >"$record"
run; run
check "W7 the first line is still the sentinel, byte for byte" "[ \"\$(head -1 '$record')\" = '$sentinel' ]"
check "W7 two runs are two begin lines after it" "[ \"\$(jq -r 'select(.kind==\"look-begin\") | .kind' '$record' | wc -l | tr -d ' ')\" = 2 ]"
check "W7 the script never truncates the record (no single > to it)" "! grep -nE '[^>]>[[:space:]]*\"?\\\$\\{?(record|RECORD|WITNESS_RECORD)' '$script'"

# W8
reset
printf 'https://ok.example/health\nhttps://ok.example:8443/health\nhttps://sick.example/health\n' >"$targets"
run; rc=$?
check "W8 the record held 1, 2 and 3 lines when the 1st, 2nd and 3rd look began (each look recorded before the next)" "[ \"\$(tr '\n' ' ' <'$root/lengths.log')\" = '1 2 3 ' ]"
check "W8 the end line is in the file when the unit has exited" "[ \"\$(tail -1 '$record' | jq -r .kind)\" = look-end ] && [ $rc -eq 1 ]"

# W9
reset
printf 'https://ok.example/health\n' >"$targets"
badrec="$root/no-such-dir/witness.jsonl"
PATH="$root/bin:$PATH" WITNESS_TARGETS="$targets" WITNESS_RECORD="$badrec" WITNESS_TIMEOUT=2 bash "$script" >"$root/stdout" 2>"$root/stderr"; rc=$?
check "W9 an unwritable record fails the unit with 2" "[ $rc -eq 2 ]"
check "W9 and says so on stderr, and says nothing is up" "grep -qi 'record' '$root/stderr' && ! grep -qiw 'up' '$root/stdout'"

# W10
reset
printf 'https://ok.example/health\nhttps://sick.example/health\nhttps://refused.example/health\nhttps://html.example/health\n' >"$targets"
run
check "W10 every line of the record is valid JSON" "jq -e . '$record' >/dev/null"
check "W10 every observation has time, epoch, target and a closed result" "[ \"\$(obs | jq -r 'select((.t|test(\"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z\$\")) and (.epoch|type==\"number\") and (.target|type==\"string\") and ([.result]|inside([\"up\",\"unhealthy\",\"unreachable\",\"unresolvable\",\"malformed\"]))) | .target' | wc -l | tr -d ' ')\" = 4 ]"

# W11
reset
printf 'ftp://ok.example/x\nnot a url\nhttps://ok.example/health\n' >"$targets"
run; rc=$?
check "W11 bad target lines exit 2" "[ $rc -eq 2 ]"
check "W11 each is a look-error and the good target was still looked at" "[ \"\$(jq -r 'select(.kind==\"look-error\") | .kind' '$record' | wc -l | tr -d ' ')\" = 2 ] && [ \"\$(result_of ok)\" = up ]"

# W12
check "W12 curl gets a time bound and a size bound" "grep -q -- '--max-time' '$root/argv.log' && grep -q -- '--max-filesize' '$root/argv.log'"
check "W12 curl is not told to fail on error or to follow redirects" "! grep -qE -- ' -f | -L |--location|--fail' '$root/argv.log'"

# W14
reset
printf 'https://ok.example/health\nhttps://sick.example/health\n' >"$targets"
printf '%s\n' '{"kind":"sentinel"}' >"$record"
run; run
# The expected list is built with awk, not seq: BSD seq (the Mac) ends its output with
# the separator and GNU seq (CI) does not, so "seq -s ' ' ... " plus a space matched only on CI.
check "W14 every line after the sentinel has seq equal to its line number" "[ \"\$(tail -n +2 '$record' | jq -r '.seq' | tr '\\n' ' ')\" = \"\$(awk -v n=\"\$(wc -l <'$record' | tr -d ' ')\" 'BEGIN { for (i = 2; i <= n; i++) printf \"%d \", i }')\" ]"
check "W14 the first prev after the sentinel is that line's hash" "[ \"\$(sed -n 2p '$record' | jq -r .prev)\" = \"\$(sed -n 1p '$record' | tr -d '\n' | shasum -a 256 | cut -d' ' -f1)\" ]"
reset
run; run
check "W14 the first line's prev is genesis" "[ \"\$(head -1 '$record' | jq -r .prev)\" = genesis ]"
check "W14 the verifier passes an intact record of two runs" "bash '$verify' '$record' >/dev/null"
cp "$record" "$root/intact.jsonl"

# W15
n="$(wc -l <"$record" | tr -d ' ')"
python3 - "$root/intact.jsonl" "$root/changed.jsonl" "$root/removed.jsonl" "$root/inserted.jsonl" <<'PY'
import sys
src, a, b, c = sys.argv[1:]
lines = open(src).read().split("\n")[:-1]
ch = list(lines); ch[2] = ch[2].replace("up", "UP", 1) if "up" in ch[2] else ch[2] + " "
open(a, "w").write("\n".join(ch) + "\n")
open(b, "w").write("\n".join(lines[:2] + lines[3:]) + "\n")
open(c, "w").write("\n".join(lines[:2] + [lines[1]] + lines[2:]) + "\n")
PY
out="$(bash "$verify" "$root/changed.jsonl")"; rc=$?
check "W15 a changed line is named" "[ $rc -eq 1 ] && printf '%s' \"\$out\" | grep -q 'BROKEN at line'"
out="$(bash "$verify" "$root/removed.jsonl")"; rc=$?
check "W15 a removed line is named" "[ $rc -eq 1 ] && printf '%s' \"\$out\" | grep -q 'BROKEN at line 3'"
out="$(bash "$verify" "$root/inserted.jsonl")"; rc=$?
check "W15 an inserted line is named" "[ $rc -eq 1 ] && printf '%s' \"\$out\" | grep -q 'BROKEN at line'"
bash "$verify" "$root/no-such-record" >/dev/null 2>&1; rc=$?
check "W15 an unreadable record is exit 2" "[ $rc -eq 2 ]"

# W16
reset
printf 'https://unresolv.example/health\nhttps://oversize.example/health\n' >"$targets"
run; rc=$?
check "W16 a name that does not resolve is unresolvable and says so" "[ \"\$(result_of unresolv)\" = unresolvable ] && obs | jq -r 'select(.result==\"unresolvable\") | .note' | grep -qi 'resolve'"
check "W16 a body over the size bound is malformed" "[ \"\$(result_of oversize)\" = malformed ]"
check "W16 the unit fails" "[ $rc -eq 1 ]"

# W13
check "W13 a oneshot service and a timer" "grep -q 'systemd.services.choir-witness-probe' '$nixfile' && grep -q 'systemd.timers.choir-witness-probe' '$nixfile' && grep -q 'Type = \"oneshot\"' '$nixfile'"
check "W13 reads the checked-in script" "grep -q 'builtins.readFile ../scripts/choir-witness-probe' '$nixfile'"
check "W13 names the targets path and no address" "grep -q '/var/lib/choir-witness/targets' '$nixfile' && ! grep -E '[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+' '$nixfile' | grep -vq '^ *#'"
check "W13 the record directory is root-owned and the file root:prober, not owned by the prober" "grep -q 'recordDir} 0755 root root' '$nixfile' && grep -q 'install -m 0660 -o root -g choir-witness' '$nixfile'"
check "W13 name resolution may use a local socket and netlink" "grep -q 'AF_UNIX' '$nixfile' && grep -q 'AF_NETLINK' '$nixfile'"
check "W13 sshd forwarding is off" "grep -q 'AllowTcpForwarding = false' '$nixfile' && grep -q 'PermitTunnel = false' '$nixfile' && grep -q 'X11Forwarding = false' '$nixfile' && grep -q 'AllowAgentForwarding = false' '$nixfile'"
check "W13 a timeout and the sandbox" "grep -q 'TimeoutStartSec' '$nixfile' && grep -q 'ProtectSystem = \"strict\"' '$nixfile' && grep -q 'NoNewPrivileges' '$nixfile'"

echo "passed: $pass failed: $fail"
[ "$fail" -eq 0 ]
