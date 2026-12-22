#!/usr/bin/env bash
# Fuzz the broker protocol (MA6.3) for a fixed time per target. The checked-in
# seeds in internal/yaegikernel/testdata/fuzz and internal/agentcore/testdata/fuzz
# also run as ordinary tests under `go test`. A crasher lands in
# testdata/fuzz/<Target>/ and fails the run; keep it there as a regression
# seed once fixed.
#   scripts/fuzz-broker-protocol.sh [fuzztime]   (default 20s per target)
#   scripts/fuzz-broker-protocol.sh --self-test
#
# Go before 1.27 can fail a run that used its whole -fuzztime and found nothing
# (go.dev/issue/75804): the deadline closes the coordinator's context before it
# has cancelled the workers' child context, and in that window the coordinator
# reports its own deadline as the result. deadline_race_only accepts exactly
# that report, which Go 1.27 drops, and nothing else. Remove it when go.mod's
# toolchain is 1.27 or newer.
set -euo pipefail

# deadline_race_only TARGET < go-test-output: true when the whole failure is the
# coordinator's bare deadline. Failures this must not accept, each a case in
# --self-test: a crasher (it names its file, or only says it was minimizing,
# since 1.26's cleanup can save one and keep the deadline error), a test's own
# failure (file:line), a hung or killed worker, a second failed test, a panic,
# another target, anything after the FAIL line's duration.
deadline_race_only() {
  awk -v target="$1" '
    /Failing input written to|fuzz: minimizing|fuzz: elapsed:.*minimizing|^panic:|^fatal error:/ { bad = 1 }
    after == 1 { if ($0 != "    context deadline exceeded") bad = 1; after = 2; next }
    after == 2 { if ($0 != "FAIL") bad = 1; after = 3; next }
    /^ *--- FAIL:/ {
      fails++
      head = "--- FAIL: " target " ("
      if (index($0, head) != 1 || substr($0, length(head) + 1) !~ /^[0-9]+\.[0-9]+s\)$/) bad = 1
      after = 1
    }
    END { exit !(fails == 1 && after == 3 && !bad) }
  '
}

self_test() {
  local head=$'fuzz: elapsed: 15s, execs: 1 (0/sec)\n--- FAIL: FuzzX (15.07s)\n'
  local race="${head}"$'    context deadline exceeded\nFAIL\nexit status 1\nFAIL\tpkg\t15.1s'
  deadline_race_only FuzzX <<<"$race" || { echo "self-test: the deadline race was refused" >&2; return 1; }
  local name body
  for name in crasher own-failure hung second-failure panic other-target trailing \
              minimizing elapsed-minimizing header-trailing; do
    case $name in
      crasher) body="${head}"$'    context deadline exceeded\n    Failing input written to testdata/fuzz/FuzzX/a\nFAIL' ;;
      own-failure) body="${head}"$'    x_test.go:9: context deadline exceeded\nFAIL' ;;
      hung) body="${head}"$'    fuzzing process hung or terminated unexpectedly: exit status 2\nFAIL' ;;
      second-failure) body="${race}"$'\n--- FAIL: TestY (0.00s)' ;;
      panic) body=$'panic: boom\n'"$race" ;;
      other-target) body="${race//FuzzX/FuzzXY}" ;;
      trailing) body="${head}"$'    context deadline exceeded\n    more\nFAIL' ;;
      # A crasher saved during the coordinator's cleanup keeps the deadline
      # error and never prints "Failing input written to".
      minimizing) body=$'fuzz: minimizing 64-byte failing input file\n--- FAIL: FuzzX (15.07s)\n    context deadline exceeded\nFAIL\nexit status 1' ;;
      elapsed-minimizing) body=$'fuzz: elapsed: 15s, minimizing\n'"$race" ;;
      header-trailing) body="${race/(15.07s)/(15.07s) more}" ;;
    esac
    if deadline_race_only FuzzX <<<"$body"; then echo "self-test: $name was accepted" >&2; return 1; fi
  done
}

self_test
if [[ ${1:-} == --self-test ]]; then echo "self-test ok"; exit 0; fi

cd "$(dirname "$0")/.."
time_per=${1:-20s}
log=$(mktemp)
trap 'rm -f "$log"' EXIT

fuzz() { # package-dir target
  echo "== $(basename "$1") $2 ($time_per)"
  if go test "$1" -run '^$' -fuzz "^$2\$" -fuzztime="$time_per" 2>&1 | tee "$log"; then return; fi
  deadline_race_only "$2" <"$log" || return 1
  echo "$2: passed; the failure above is Go's end-of-fuzztime race (go.dev/issue/75804)"
}
# The wire: decode, frame reader, the worker's multiplexer, each verb's
# payload bounds and its handler validator, and the daemon's admission check.
for target in FuzzBrokerRequestDecode FuzzValidatePayload FuzzReadFrame FuzzWorkerMuxReadLoop \
              FuzzSearchFrame FuzzSessionFrameDecode FuzzAdmitFrame FuzzHandlerPayloads; do
  fuzz ./internal/yaegikernel "$target"
done
# The host handlers themselves, with their confused-deputy properties.
for target in FuzzDeskEgressHandlers; do
  fuzz ./internal/agentcore "$target"
done
