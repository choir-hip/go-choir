---
id: 20261223T1515Z-paper-wave-p1-corroboration-convoy-doubles-throughput
recorded: 2026-12-23T15:15Z
who: builder
kind: runtime
p: 0.4
settle_by: 2026-12-25T15:00Z
evidence_source: the "paper funnel:" lines in the live Paper VM console log on Node B, first boot that runs the commit adding docs/problems/paper-corroboration-worker-convoy-2026-12-23.md
status: open
---
Wave P1 at least doubles corroboration throughput. Baseline: 27 finished
corroborations in 2.25 h (12 an hour) on `8771f3882`. Test: on the first boot
that runs the commit, take the last funnel line logged between 2 h and 3 h after
boot; `corroboration_completion_queued` divided by the hours since boot is 24.0
or more. Below 24.0 is false. A boot shorter than 2 h lapses the claim.
