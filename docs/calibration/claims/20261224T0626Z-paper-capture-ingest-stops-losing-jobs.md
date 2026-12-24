---
id: 20261224T0626Z-paper-capture-ingest-stops-losing-jobs
recorded: 2026-12-24T06:26Z
who: lead (Opus 5.6, resource efficiency)
kind: performance
p: 0.65
settle_by: 2026-12-25T12:00Z
evidence_source: the Paper console log, over the first two hours that start 20 minutes after the boot that first runs this change
status: settled
settled: 2026-12-24T15:50Z
outcome: true
evidence: the Paper's console on Node B, one boot (13:11:11Z, build 14985165c), 13:31:11Z to 15:31:11Z on 2026-12-24, all rotated files read: 0 lines capture ingest queue full and 0 capture ingest job failed
brier: 0.1225
---
Over those two hours the count of "capture ingest queue full" plus "capture
ingest job failed" lines is 14 or fewer. From 03:00Z to 06:00Z on 2026-12-24
the Paper logged 74 of the first and 32 of the second, about 35 an hour, so
this is a fall of at least 80%. Another restart inside the window moves the
window to the next boot.
