# Landing attempts fail because a lane's full gates first run inside the lander (2026-12-08)

Standing: governing | kind: happened | settled-by: five landings in a row whose first attempt passes the gates, each started only after its lane's own CI run was green

## Problem

On 2026-12-08 no first landing attempt in mission K6 passed the local gates
(0 of 6), and each failed attempt cost about 25 minutes of the one lander.
Five of the six failures were in the lane's own change or in a gate. The
lane's own CI run on GitHub runs the same `scripts/gates --ci` and would
have shown them first, but the lead's landing wrapper did not wait for it.

## Evidence

| Attempt | Failed check | Cause |
| --- | --- | --- |
| A1, 1 | `test-home-state-move` T10 | the lane added a unit to a list the gate script also owns |
| A1, 2 | the same | retried on the same commit; the fix came after it began |
| A2, 1 | `test-choir-follow-home` case 10 | flaky under load on the Mac; passed 3 of 3 on main afterwards |
| A3, 1 | `test-state-paths-eval` S5 | gate defect: S5 refused every change to `frontend/` |
| R1, 1 | `selftest-gates-runner` N3, three deleted gate scripts | the lane's count was stale; `scripts/land` stages `scripts/gates` from origin/main, so a lane that deletes a gated script still runs it |
| C1, 1 | `selftest-gates-runner` N3 | the lane adds a nix-tagged check; N3 hard-coded nine (its lane run 48028802425 had already failed on it) |

R1's lane run 48024674608 failed "Landing Gates" on the same N3 at 09:01Z,
22 minutes before the local attempt failed on it.

## Belief

- One mechanism explains five of the six failures: a lane's full gates
  first run inside the lander.
  - Workers run targeted checks.
  - The wrapper skipped the lane run wait, which carries a "hotfix" note.
- The fix is to push `lane/<name>` as soon as a lane passes review.
  - Start the lander only after that run is green on the rebased commit.
    The lander then also narrows its local gates.
  - A red lane run goes back to the worker.
  - The lander does not retry an unchanged commit after a failure that is
    not a flake.
- Separately, a lane that deletes a gated script cannot pass a lander that
  stages its gate list from origin/main. Such a lane is landed from a stage
  of its own reviewed commit, named as an exception in the report.

- A hard-coded count in a gate's self-test (N3: "nine" nix-tagged checks)
  made every lane that adds or removes a nix check edit it, and lanes
  collided. Lane `gates-count` makes it count independently.

## Remaining error

- Flakes under Mac load (A2) are not addressed by this change.
- Main can move between a green lane run and the landing.
- That the lane run catches the same failures is shown for one case (R1)
  only.
