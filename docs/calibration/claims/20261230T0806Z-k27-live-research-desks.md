---
id: 20261230T0806Z-k27-live-research-desks
recorded: 2026-12-30T08:06Z
who: lead
kind: landing
p: 0.78
settle_by: 2026-12-31T18:00Z
evidence_source: scripts/check-live-paper-health and Paper runtime logs showing subbeat research assignments and researched story opens/updates post-deploy
status: open
---
Deploying the K27 live Research-first subbeat desk network (`lane/k27-live-research-desks`) onto staging and live Paper passes `scripts/check-live-paper-health` with 0 OOM kills, routes corroborated captures to `research:subbeat:*` desks (`action=research`), and produces at least one live researched story open or update via `HandleSubbeatResearchHostInbox` within 2 hours of deploy without stalling front freshness (`newest story <= 90 min`).
