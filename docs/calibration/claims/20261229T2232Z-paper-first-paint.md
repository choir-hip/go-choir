---
id: 20261229T2232Z-paper-first-paint
recorded: 2026-12-29T22:32Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-31T22:32Z
evidence_source: First post-main frontCheck on the deployed Exact 3 preview in Chromium and WebKit
status: settled
settled: 2026-12-29T23:02Z
outcome: true
evidence: Both deployed theme-check runs on b4c83129f4 passed frontCheck before the Chromium pixel comparison. The first four painted rows retained their positions with clip discovery delayed.
brier: 0.09
---
Both engines show all four painted story fields on the first visible frame
and keep their top coordinates unchanged when the delayed clips resolve.
