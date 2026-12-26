---
id: 20261225T2025Z-podcast-front-pagination-lifts-public-clips-over-100
recorded: 2026-12-25T20:25Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.90
settle_by: 2026-12-26T04:00Z
evidence_source: ./scripts/status-podcast-density --base-url https://choir.news --host node-b run within 30 minutes of deploying this change to corpusd
status: settled
settled: 2026-12-26T03:18Z
outcome: false
evidence: scripts/status-podcast-density --base-url https://choir.news --host node-b after 78e4cb7440e7 deploy reported 291/300 playable (11.2x over 26 baseline, exceeding 100) at 02:45Z (+16m) with 8 dead 404 Bloomberg News Now Omny clips, and 298/300 playable (99.3%, 80 shows, 978.4 min) at 03:18Z (+49m) after liveness pruned all 8 earlier 404s but 2 newer Omny 404s had rolled off between 30m passes; conjunction required 0 dead 404/410 clips
brier: 0.81
---
Within 30 minutes of deploying `podcast-front-window-pagination` to `corpusd` on
Node B, `./scripts/status-podcast-density --base-url https://choir.news --host
node-b` reports at least `100` playable public clips (up from `26` on
2026-12-25T20:18Z, out of `418` live 72-hour clips in Postgres) and `0` dead
(`404`/`410`) clips.
