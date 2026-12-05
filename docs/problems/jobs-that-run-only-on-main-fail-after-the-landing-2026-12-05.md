# Jobs that run only on main fail after the landing they should have stopped (2026-12-05)

Standing: governing | kind: happened | settled-by: the change in `lane/ci-closes-gaps` landed, and a lane run failing on a deploy script test before its landing

## Problem

Some CI jobs run only on `main`. A lane's run is green without them, the
lander pushes, and the job then fails on main, after the commit is already
there. On 2026-12-03 this stopped a landing's deploy; the fix had to land
forward.

## Evidence

- 2026-12-03 about 00:45 UTC: a landing's main run failed in a job the
  lane's run never executed (the deploy script tests). The lead's report of
  that hour: "seven script tests need no secret, so they should also run on
  lanes and be required by the lander for changes that touch the host
  configuration or the scripts".
- The same night two other landings were blocked by the checking machinery
  and not by the change: a test that left a setting behind, and local gates
  interfering with each other (cause not known).
- A builder wrote the repair on 2026-12-03: one commit on
  `lane/ci-closes-gaps` ("run the lander's tests, the entry check and the
  deploy script tests on every run; end the queue's no-deploy wait; require
  deploy-impact success"), 19 files. It changes `.github/workflows/ci.yml`,
  a gate file. The lead never read the builder's report and the lane was
  not reviewed or landed.

## Belief

Anything that can refuse a commit on main must run before the push. The
lane's commit claims to do that for the deploy script tests, the lander's
own tests and the entry check. Not verified by the lead.

## Remaining error

- The lane is two days behind main and unreviewed. A change to `ci.yml`
  needs the gate-change trailer and two seats.
- Landing it starts a deploy, which Node B's disk refuses today.
- The local gates interfering with each other has no record of its own and
  no known cause.
