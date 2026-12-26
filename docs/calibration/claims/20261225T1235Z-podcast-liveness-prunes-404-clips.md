---
id: 20261225T1235Z-podcast-liveness-prunes-404-clips
recorded: 2026-12-25T12:35Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: deployed-proof
p: 0.85
settle_by: 2026-12-26T13:00Z
evidence_source: scripts/status-podcast-density --base-url https://choir.news --host node-b after this change deploys to staging, showing the dead 404/410 clip count and public clip totals
status: settled
settled: 2026-12-26T03:18Z
outcome: true
evidence: after 3cd58e6ef deployed worker liveness pruned the 2026-12-25T11:13Z expired Bloomberg 404 clips (live choir.news checks showed 26/26 and 44/44 100% playable, 0 dead), and after 78e4cb7440e7 surfaced 8 older expired Bloomberg 404s past story 100 the next 30m pass pruned all 8 lifting public playable clips to 298/300 (80 shows, 978.4 min) with 0 transient prunes
brier: 0.0225
---
After this change deploys, the worker's periodic clip liveness pass prunes the expired Bloomberg News Now clips (the three HTTP 404 enclosures observed on 2026-12-25T11:13Z) so `scripts/status-podcast-density --base-url https://choir.news` reports no public clips whose distinct audio URL is permanently 404/410, while clips with playable 200/206 enclosures remain and the raised cap of 6 and prompt guidance move podcast clip density upward from 36 clips / 21 stories / 146.8 minutes toward roughly half of Autoradio podcast airtime without pruning on transient 403/429/5xx/timeout results.
