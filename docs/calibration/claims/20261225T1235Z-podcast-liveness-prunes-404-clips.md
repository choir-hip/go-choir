---
id: 20261225T1235Z-podcast-liveness-prunes-404-clips
recorded: 2026-12-25T12:35Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: deployed-proof
p: 0.85
settle_by: 2026-12-26T13:00Z
evidence_source: scripts/status-podcast-density --base-url https://choir.news --host node-b after this change deploys to staging, showing the dead 404/410 clip count and public clip totals
status: open
---
After this change deploys, the worker's periodic clip liveness pass prunes the expired Bloomberg News Now clips (the three HTTP 404 enclosures observed on 2026-12-25T11:13Z) so `scripts/status-podcast-density --base-url https://choir.news` reports no public clips whose distinct audio URL is permanently 404/410, while clips with playable 200/206 enclosures remain and the raised cap of 6 and prompt guidance move podcast clip density upward from 36 clips / 21 stories / 146.8 minutes toward roughly half of Autoradio podcast airtime without pruning on transient 403/429/5xx/timeout results.
