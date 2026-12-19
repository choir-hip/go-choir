---
id: 20261219T1200Z-k15-beat-split-thresholds-value-forecasts-meet
recorded: 2026-12-19T12:00Z
who: K15 Track 3b implementer
kind: experiment
p: 0.45
settle_by: 2027-01-31T00:00Z
evidence_source: the deployed d@e computer's world-machine tape read through GET /api/worldmachine/replay after the lane-CI and staging deploy of this change: count of settled beat value forecasts (target_kind newsroom_beat_value) with verdict met versus lapsed, for children promoted by DetectBeatSplits with the initial parameters
status: open
---
Initial split parameters, fixed before any replay and cited from internal/worldmachine/beatgraph.go: K=5 events and N=4 distinct sources inside a window W=7 days, at least 2 distinct sanitized external outlets (the Law L9 floor, not tunable below 2), coherence theta=0.50 (top-1 unowned topic entity share of the arrivals at the terminal beat) or theta_v=0.55 (mean pairwise cosine over Source.Vector, used only when at least 3 arrivals carry a vector), depth at most 4. Each split child commits a value forecast at promotion with probability 0.60: it will receive at least m=3 distinct external arrivals matching its topic entities and have a story with WM6 prominence at least p=0.25 inside a horizon H=14 days. Seeded beats commit the same forecast with probability 0.50.

Claim: after the change is deployed and for children promoted by these parameters until the settle-by date, at least 2 value forecasts have settled and at least 50% of the settled ones have verdict met. Test: count settled newsroom_beat_value forecasts and their verdicts on the d@e tape. False if fewer than 50% are met with n >= 2; lapsed with no outcome if fewer than 2 settle (no split promotes, or the 14-day horizons have not elapsed). The p=0.45 reflects that WM6 currently has 0 prominence events (K9 ledger defect 5), so the prominence leg of the forecast may lapse every child no matter how well the density threshold selects.
