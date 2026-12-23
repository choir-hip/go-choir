---
id: 20261223T0945Z-paper-disk-below-85-after-k23-a-and-b2
recorded: 2026-12-23T09:45Z
who: lead
kind: runtime
p: 0.80
settle_by: 2026-12-24T10:00Z
evidence_source: the persistent_disk percentage of the live Paper VM as read by scripts/check-live-paper-health
status: open
---
Within 24 hours of K23-A (`1eca905b4`) and K23-B2 (`14d829f50`) running on the live Paper VM, `scripts/check-live-paper-health` reports `persistent_disk` strictly below 85.0%, down from the 86.2% baseline at 2026-12-23T09:42Z. Test: the reading by the settle-by time; below 85.0% is true, 85.0% or above is false.
