---
id: 20261128T1632Z-turn-laps-lane-lands-first-run
recorded: 2026-11-28T16:32Z
who: lead
kind: landing
p: 0.85
settle_by: 2026-11-28T21:00Z
evidence_source: scripts/land-queue --wait-staging turn-laps: its exit code, the CI run and the staging commit
status: open
---
Lane `turn-laps` (the listening path ends its turn after each placement; lap marks around a sheet op, a save, a hold's phases and sign-out's wipes; the options for a cheaper save) lands on its first run of the landing queue, with CI green and staging serving it. The builder saw 2,024 shared-code tests pass; I renamed two labels after that and ran only the two test files that name them.
