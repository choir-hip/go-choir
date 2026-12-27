---
id: 20261227T1319Z-exact3-iphone-engine-verdict
recorded: 2026-12-27T13:19Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Port Live engine delivery trace with matched captures
status: open
---

At least one simultaneous post-attachment collapse will show the collapsed
node reaching apply_native_size and returning Dropped while its sibling
returns Accepted. Compare against staggered orders. Complete trace with
only accepted pairs or loss before dispatch refutes this. Missing trace
or no reproduced collapse leaves the mechanism open.
