# The nix evaluation checks run past the gates' stall limit when the Mac's disk is busy (2026-12-07)

Standing: governing | kind: happened | settled-by: the three evaluation checks sharing one copy and one evaluation per system, each finishing in under five minutes inside a full gates run on a loaded Mac, measured

## Problem

`scripts/gates` gives up when no check finishes for 1,800 seconds. Four
landing attempts of the fourth train were set aside that way, each on a nix
evaluation check: `test-home-role-eval.py`, `test-service-image-eval.py`,
`test-host-module-eval.py` (twice). None of them failed; each was still
working when the runner stopped waiting.

## Evidence

- `test-host-module-eval.py` alone in the same lane, same commit: 187
  seconds, all checks passed.
- The check copies the repository tree several times
  (`shutil.copytree` of base and head) and runs 38 `nix eval` calls, each on
  `path:` of a fresh temporary directory, so nix copies a tree into the
  store for each and nothing is served from the evaluation cache.
- During the stalls the Mac's load average was 20 to 31 on 8 cores; the
  busiest processes were the file-events service (about 100% of a core),
  Spotlight's indexer, a simulator's disk-image service, and, from this
  session, a model checker and a race-detector test loop. A stalled
  attempt's single `nix eval` used about 14% of a core: it was waiting on
  the disk.
- With `GATES_STALL=5400` (the documented setting) and less of this
  session's load, the gates passed in 268 seconds.
- These checks arrived with the second and third trains the same day; the
  third train's landing passed them on a quieter machine.

## Belief

The checks are correct and too expensive in file copies: every evaluation
of a fresh `path:` tree is a store copy that the file-events service and
Spotlight then index. Under disk contention the cost grows tenfold. The
stall limit is right to be suspicious of a 30 minute silence; the checks
should not be capable of one.

## Remaining error

Not fixed. Raising the stall limit for a landing is a workaround that keeps
every check's verdict but hides a real hang for 90 minutes. The repair is
in the checks: one copy of base and head per gates run, shared by the three
scripts, evaluated once per system with the variants expressed as overrides
inside one evaluation where nix allows it; and the temporary trees placed
where Spotlight does not index. Whether the gates should run evaluation
checks one at a time was not measured.

## 2026-12-24: the guard itself was part of it

A landing was ended after 2,152 seconds of gates as stalled on
`test-host-module-eval.py`. A process list a minute later showed that check's
process had started less than three minutes before the end, so other work had
finished meanwhile. The guard compared only the number of running checks,
which stays the same while each finished check is replaced at once. It now
counts finished checks too. The checks' own cost, above, is unchanged.
