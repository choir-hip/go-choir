---
id: 20261224T0922Z-paper-source-rows-retire-and-disk-falls
recorded: 2026-12-24T09:22Z
who: lead (Opus 5.6, resource efficiency)
kind: performance
p: 0.65
settle_by: 2026-12-29T12:00Z
evidence_source: the first "drain stopped=" line on the live Paper console after the boot that first runs this change, and the disk figure of scripts/check-live-paper-health 48 hours after that boot
status: open
---
At least half of the revisions that drain scanned were retired, and 48 hours
after the boot the Paper's disk use is at least 5 points under its figure just
before it (83.9% at 2026-12-24T09:10Z).
