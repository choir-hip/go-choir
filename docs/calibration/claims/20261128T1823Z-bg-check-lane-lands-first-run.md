---
id: 20261128T1823Z-bg-check-lane-lands-first-run
recorded: 2026-11-28T18:23Z
who: lead
kind: landing
p: 0.85
settle_by: 2026-11-29T02:00Z
evidence_source: scripts/land-queue --wait-staging bg-check: its exit code, the CI run and the staging commit
status: settled
settled: 2026-11-28T18:39Z
outcome: true
evidence: scripts/land-queue --wait-staging bg-check exited 0 on its first attempt; it pushed 7dd0bfde3, CI for that commit passed and staging served it
brier: 0.0225
---
Lane `bg-check` lands on its first run of the landing queue, with CI green and staging serving it. The whole shared suite was seen at 2,040 pass by the builder; two one-line edits followed and their own files were rerun.
