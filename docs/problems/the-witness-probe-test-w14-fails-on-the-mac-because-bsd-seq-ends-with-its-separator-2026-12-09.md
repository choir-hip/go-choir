# The witness probe test's W14 fails on the Mac because BSD seq ends with its separator (2026-12-09)

Standing: governing | kind: happened | settled-by: scripts/test-choir-witness-probe.sh passing on the Mac and in CI with the awk-built list

## Problem

`scripts/test-choir-witness-probe.sh` fails W14 ("every line after the sentinel has seq equal to its line number") on every run on the Mac. It came in with f7c88b97d. Any `scripts/land` run that takes the local gates stops there; on 2026-12-09 the graph track's two-lane train failed on it and pushed nothing. CI passes it.

## Evidence

- The check compares the record's `seq` values, joined with spaces plus a trailing space, against `"$(seq -s ' ' 2 N) "`.
- On the Mac, `/usr/bin/seq -s ' ' 2 5` prints `2 3 4 5 `, ending with the separator and with no newline (`od -c`). GNU seq prints `2 3 4 5` and a newline, which the command substitution strips.
- So the expected string ends with two spaces on the Mac and one on CI. The record itself is correct: with the list built by awk, all 58 checks pass on the Mac.

## Belief

It is the Mac's tools, not a fault in the probe's output. Confidence high: the two seq outputs differ byte for byte exactly as the check needs, and the probe's record passes the same assertion once the expected list is built portably.

## Fix

The expected list is built with awk, which prints the same on both: `awk -v n=N 'BEGIN { for (i = 2; i <= n; i++) printf "%d ", i }'`. Yellow; test only.

## Remaining error

The other tests run by `scripts/gates` may hold more BSD and GNU differences. This one was found because it failed every time.
