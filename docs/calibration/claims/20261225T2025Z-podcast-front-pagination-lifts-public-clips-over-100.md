---
id: 20261225T2025Z-podcast-front-pagination-lifts-public-clips-over-100
recorded: 2026-12-25T20:25Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.90
settle_by: 2026-12-26T04:00Z
evidence_source: ./scripts/status-podcast-density --base-url https://choir.news --host node-b run within 30 minutes of deploying this change to corpusd
status: open
---
Within 30 minutes of deploying `podcast-front-window-pagination` to `corpusd` on
Node B, `./scripts/status-podcast-density --base-url https://choir.news --host
node-b` reports at least `100` playable public clips (up from `26` on
2026-12-25T20:18Z, out of `418` live 72-hour clips in Postgres) and `0` dead
(`404`/`410`) clips.
