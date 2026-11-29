---
id: 20261129T0005Z-the-drills-deletions-piece-passes-on-the-next-nightly-snapshot
recorded: 2026-11-29T00:05Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-11-30T12:00Z
evidence_source: scripts/land-queue --wait-staging drill-none (exit code, CI, deployed commit); then Node B's journal for the next nightly off-host backup (the line "recorded for the restore drill") and the exit status of scripts/off-host-restore-drill.sh <that snapshot> deletions
status: open
---
Lane `drill-none` lands on its first run, the next nightly backup on Node B logs that it recorded no deletion has begun, and the restore drill's deletions piece then exits 0 on that snapshot and prints the marker's line. It fails if the deployed unit does not carry the new script by the next run, if the unit's sqlite3 refuses the immutable address, or if restic's restore of the marker differs from the test's fake.
