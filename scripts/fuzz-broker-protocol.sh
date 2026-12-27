#!/usr/bin/env bash
# Fuzz the broker protocol (MA6.3) for a fixed time per target. The checked-in
# seeds in internal/yaegikernel/testdata/fuzz and internal/agentcore/testdata/fuzz
# also run as ordinary tests under `go test`. A crasher lands in
# testdata/fuzz/<Target>/ and fails the run; keep it there as a regression
# seed once fixed.
#   scripts/fuzz-broker-protocol.sh [fuzztime]   (default 20s per target)
#
# go.mod's toolchain is Go 1.27.5, so the pre-1.27 end-of-fuzztime deadline
# race (go.dev/issue/75804) and its workaround are gone: any failing exit
# status fails the run.
set -euo pipefail

cd "$(dirname "$0")/.."
time_per=${1:-20s}

fuzz() { # package-dir target
  echo "== $(basename "$1") $2 ($time_per)"
  go test "$1" -run '^$' -fuzz "^$2\$" -fuzztime="$time_per"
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
