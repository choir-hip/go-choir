---
id: 20261128T1823Z-bg-check-lane-lands-first-run
recorded: 2026-11-28T18:23Z
who: lead
kind: landing
p: 0.85
settle_by: 2026-11-29T02:00Z
evidence_source: scripts/land-queue --wait-staging bg-check: its exit code, the CI run and the staging commit
status: open
---
Lane `bg-check` lands on its first run of the landing queue, with CI green and staging serving it. The whole shared suite was seen at 2,040 pass by the builder; two one-line edits followed and their own files were rerun.
