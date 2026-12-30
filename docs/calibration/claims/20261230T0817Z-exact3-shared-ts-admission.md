---
id: 20261230T0817Z-exact3-shared-ts-admission
recorded: 2026-12-30T08:17Z
who: wave-2b
kind: experiment
p: 0.75
settle_by: 2026-12-31T08:17Z
evidence_source: f8b8fc9bf6 exact check JSON findings on staged iOS, Android and Web
status: settled
settled: 2026-12-30T08:30Z
outcome: true
evidence: f8b8fc9bf6 exact check --json, 0 contract-ts- entries on all three targets, 97 iOS and 94 Android renderer errors, 0 Web errors. EXACT_TS_TOOLS_DIR included the Android driver.
brier: 0.0625
---
After separating the browser hosts and admitting shared lookups, both native
checks with absolute public source URLs will report zero contract-ts- findings
and Web will report zero errors without changing the shared Contract.
