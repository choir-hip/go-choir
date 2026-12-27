---
id: 20261227T2108Z-expanded-paper-disk
recorded: 2026-12-27T21:08Z
who: lead
kind: landing
p: 0.72
settle_by: 2026-12-28T21:00Z
evidence_source: deployed Paper guest health and public telemetry at choir.news
status: settled
settled: 2026-12-27T22:51Z
outcome: true
evidence: 'CI 52181361105, scripts/check-live-paper-health at boot minute 11 on 382dca68378d ready and OK, guest persistent_disk 78.4287% with 29110824960 bytes available, warning and critical false, /api/desk/choir/public-telemetry measuredAt 2026-12-27T22:50:30Z stale false health.status ok.'
brier: 0.0784
---
After the expanded-disk warning change deploys, a ready Paper guest with measured usage under 85 percent and more than 512 MiB available will have warning false and a fresh public reading of ok. Check the deployed SHA and both readings together.
