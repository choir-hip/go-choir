---
id: 20261229T0413Z-simplex-pixels
recorded: 2026-12-29T04:13Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-30T04:13Z
evidence_source: Chromium Paper screenshot comparison before opening and after dismissing Simplex on the published preview
status: settled
settled: 2026-12-29T05:03Z
outcome: false
evidence: Score the first published comparison as failed because its pixels differed. The controlled rerun is diagnostic only and does not change that score. Live 2103f31d1b first Chromium check had zero copies but different pixels. The independent queue inserted 100 actions during capture. A second comparison with the actions present at baseline had zero changed pixels and zero copies.
brier: 0.5625
---

With a single mounted tray owning both motion directions, desktop Paper will
return to identical pixels in the tray region above the persistent bar after
dismissal, with zero remaining launcher copies at five seconds.
