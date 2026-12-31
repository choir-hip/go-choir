---
id: 20261231T0320Z-k23-c3b-cold-pack-retire-live-canary
recorded: 2026-12-31T03:20Z
who: gemini-4-neon
kind: landing
p: 0.7
settle_by: 2027-01-02T03:20Z
evidence_source: GitHub Actions CI and live Node B choir-cold-tier apply-guest-pack-plan for da13e213781068d3f10f0cbd631ef91f665be4d2ed7d2c27807f39db92eced02 with ReclaimedPages > 0 and scripts/check-live-paper-health exit 0
status: settled
settled: 2026-12-31T05:50Z
outcome: true
evidence: "Paper 136b180da864, Staging Deploy 52900431913, Guest Image 52900431878, canary da13e213781068d3f10f0cbd631ef91f665be4d2ed7d2c27807f39db92eced02 (5,000 rows, reclaimed_pages: 11711), Wave 1A packs 1–7 (105,000 more rows), isolated btrfs reflink SQLite count choir.source_ref: 1,622,574 -> 1,512,574 (exact -110,000), persistent disk 90.63 GiB (72.12%) -> 89.72 GiB (71.39%) after WAL truncation to 64 MiB, scripts/check-live-paper-health exit 0 (LIVE PAPER HEALTH: OK)"
brier: 0.09
---
CI passes and the deployed command retires the 5,000-row Paper source
reference canary, reports positive reclaimed pages and leaves the live
Paper health check green. Verify retirement with a before and after row
count because candidate counts alone include stale rows.
