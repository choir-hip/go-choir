---
id: 20261222T1832Z-paper-flush-completes-after-flush-stall-fix
recorded: 2026-12-22T18:32Z
who: builder
kind: runtime
p: 0.7
settle_by: 2026-12-23T12:00Z
evidence_source: the live Paper VM console log on Node B and scripts/check-live-paper-health on the first boot that runs the commit adding docs/problems/paper-capture-router-flush-stall-and-unbounded-load-2026-12-22.md
status: open
---
On the first Paper VM boot that runs the flush-stall fix, the console log shows
an `op=event_flush` line within 10 minutes of the boot's first
`intake labels: flush` line, and no `index_load end error=` line follows the
first successful index load.
