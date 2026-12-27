---
id: 20261227T1319Z-exact3-iphone-engine-verdict
recorded: 2026-12-27T13:19Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Port Live engine delivery trace with matched captures
status: settled
settled: 2026-12-27T13:32Z
outcome: true
evidence: Physical Port Live 15 four joint losses all matched Dropped at revision 1 against scene 2. See docs/evidence/exact3-port-texture.md.
brier: 0.1225
---

At least one simultaneous post-attachment collapse will show the collapsed
node reaching apply_native_size and returning Dropped while its sibling
returns Accepted. Compare against staggered orders. Complete trace with
only accepted pairs or loss before dispatch refutes this. Missing trace
or no reproduced collapse leaves the mechanism open.
