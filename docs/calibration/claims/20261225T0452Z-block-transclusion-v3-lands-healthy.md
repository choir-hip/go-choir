---
id: 20261225T0452Z-block-transclusion-v3-lands-healthy
recorded: 2026-12-25T04:52Z
who: antigravity
kind: runtime
p: 0.85
settle_by: 2026-12-25T16:00Z
evidence_source: "Attempt-1 lane CI run on lane/block-transclusion-v3 green across all required Go/web/mobile jobs, staging deploy + Paper VM refresh to the landed SHA, and scripts/check-live-paper-health exiting 0 both immediately post-deploy and after the minute-7 sweep with 0 OOM kills and 0 paper alerts"
status: open
---
Stage 2 `BlockTransclusion` (`lane/block-transclusion-v3`, `choir.texture_doc.v2`
lock `3.0.0`, Go + web reader + Exact reader) passes attempt-1 CI, deploys to
staging and refreshes the Paper VM cleanly, and passes `check-live-paper-health`
immediately and after the minute-7 sweep with zero regression to live story
publishing.
