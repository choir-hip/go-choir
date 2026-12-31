---
id: 20261230T2358Z-p0-frontpin-og-edges-index-scan
recorded: 2026-12-30T23:58Z
who: gemini-4-neon
kind: landing
p: 0.90
settle_by: 2027-01-01T00:00Z
evidence_source: GitHub Actions CI run plus live staging curl timing (<1s) on https://choir.news/api/platform/publications/front?limit=30 and scripts/check-live-paper-health exit 0 after deploy
status: open
---
Binding pubID/versionID parameters directly to og_edges.from_id in frontPin and
switching publicEventStories/publicEventCaptures to explicit IN (?, ...)
parameter binds will pass CI, drop live
https://choir.news/api/platform/publications/front?limit=30 latency below 1.0s
with a committed front_edition active, and restore
scripts/check-live-paper-health to exit 0 (LIVE PAPER HEALTH: OK).
