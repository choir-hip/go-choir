---
id: 20261231T0320Z-k23-c3b-cold-pack-retire-live-canary
recorded: 2026-12-31T03:20Z
who: gemini-4-neon
kind: landing
p: 0.7
settle_by: 2027-01-02T03:20Z
evidence_source: GitHub Actions CI and live Node B choir-cold-tier apply-guest-pack-plan for da13e213781068d3f10f0cbd631ef91f665be4d2ed7d2c27807f39db92eced02 with ReclaimedPages > 0 and scripts/check-live-paper-health exit 0
status: open
---
CI passes and the deployed command retires the 5,000-row Paper source
reference canary, reports positive reclaimed pages and leaves the live
Paper health check green. Verify retirement with a before and after row
count because candidate counts alone include stale rows.
