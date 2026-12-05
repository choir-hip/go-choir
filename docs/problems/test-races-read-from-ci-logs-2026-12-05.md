# Five intermittent test failures read from CI logs (2026-12-05)

Standing: governing | kind: happened | settled-by: the three test fixes landed and a week of CI without these names; the two product-side causes fixed or disproved

## Problem

Landings fail and pass unchanged on a second attempt. Five failures were
named from CI logs of the last ten days. Three are faults of the tests. Two
point at product code and are not fixed.

## Evidence and cause, one by one

1. `scripts/test-node-b-host-disk-alarm.sh`, check A5. The check compares
   `wc -l` output to `1`; BSD `wc` pads with spaces, so it fails on a Mac
   and passes on Linux. Not a regression from the 50 GiB floor. Fixed in
   the lane.
2. `TestVerifierRepinRefusesAnotherComputersAnswerAndExplainsAnOldRelease`
   (`internal/proxy`), DATA RACE in run 47143080575: the test's stub
   handlers read fields the test writes without the lock. Fixed in the
   lane. Not reproduced locally in 50 runs; the fix rests on the trace.
3. "unexpected paper call GET /internal/vmctl/placements" in three
   different proxy tests (runs 47124908357, 47125682484, 47154839582; the
   last is the first, failed, attempt of the landing of 2026-12-03). A test
   helper's placement reader keeps polling after its test ends, and its
   closed server's port can be taken by a later test's server. Fixed in the
   lane for the helper. Inferred, not reproduced.
4. `TestIdStepsWriteOneSummaryLineAndNoLinePerStep` (`internal/platform`),
   DATA RACE in run 47053418815: `vectorStepLogEvery` is a package variable
   a test overwrites while an earlier test's worker goroutine, which nothing
   waits for, still reads it. The fix is in product code (an atomic value,
   or a field set per worker). Not made.
5. `TestAResearchMessageAfterDoneOnALiveTrajectoryWakesTextureAndYieldsARevision`
   (`internal/textureowner`), run 47126783601 on main: "passivate invalid
   active Texture run: lifecycle invalid transition (trajectory live)". The
   log shows a model call just before it, so the runtime may have woken
   Texture itself before the test's explicit wake. A hypothesis only; 30
   local runs passed. If true it is a race in the passivate path, in
   product code.

## Belief

Items 1 to 3 are test defects and their fixes are safe. Items 4 and 5 are
real until shown otherwise.

## Remaining error

- The fixes are on `lane/night-flaky`, not landed.
- Running the alarm test on this Mac also needs `env -u BASH_ENV`: the
  shell's environment file puts the nix tools ahead of the test's fakes.
- CI failures older than 2026-12-03 were not scanned.
