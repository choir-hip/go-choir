---
id: 20261229T2308Z-paper-composite
recorded: 2026-12-29T23:08Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-31T23:08Z
evidence_source: First deployed Exact 3 Chromium theme-check with desktop Paper wash composited as one group
status: settled
settled: 2026-12-29T23:24Z
outcome: false
evidence: First live Chromium theme-check on 85fc493b06 and retry both found zero copies and unequal screenshots at line 326. The shared wash reduced the layer count but did not ensure exact pixel equality.
brier: 0.49
---
On the first post-main preview run the desktop Paper comparison after
Simplex dismissal reaches zero tray copies and identical screenshot bytes.
