---
id: 20261128T1649Z-sheet-rule-lane-lands-first-run
recorded: 2026-11-28T16:49Z
who: lead
kind: landing
p: 0.8
settle_by: 2026-11-28T23:00Z
evidence_source: scripts/land-queue --wait-staging sheet-rule: its exit code, the CI run and the staging commit
status: settled
settled: 2026-11-28T17:08Z
outcome: true
evidence: scripts/land-queue --wait-staging sheet-rule exited 0 on its first attempt; it pushed 989af51d5, CI for that commit passed and staging served it
brier: 0.04
---
Lane `sheet-rule` (the sign-in sheet is offered only when signed out; a key that could not be read gets a try-again line) lands on its first run of the landing queue, with CI green and staging serving it. The builder saw the whole shared suite at 2,026 pass; three test edits followed and only their file was rerun, and main has moved by the turn-laps landing, which touched other files.
