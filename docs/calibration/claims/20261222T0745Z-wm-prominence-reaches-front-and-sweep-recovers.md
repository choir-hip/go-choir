---
id: 20261222T0745Z-wm-prominence-reaches-front-and-sweep-recovers
recorded: 2026-12-22T07:45Z
who: lead
kind: runtime
p: 0.80
settle_by: 2026-12-22T12:00Z
evidence_source: live Node B scores.json, public /api/platform/publications/front prominence field, and Paper VM console sweep logs within 2 hours after wm-prominence-front-loop-and-newsroom-sweep deploys
status: settled
settled: 2026-12-22T12:46Z
outcome: true
evidence: live https://choir.news/api/platform/publications/front?limit=30 returned 12 of 30 stories with non-null prominence 0.5 (from 0 of 100) and the Paper VM console showed 0 friedrich-merz emergent-beat sweep backoff errors (lead's readings); a re-read at 14:21Z showed 15 of 30 non-null, and one at 17:10Z showed 22 of 30
brier: 0.0400
---
After deploying `wm-prominence-front-loop-and-newsroom-sweep` (authoritative fail-closed `publishAutoLabels` stripping on prominence forecasts under `publishAutoProvenance`, blanked `Summary` on declassified forecasts, shared `lawL9Index` detector/promoter parity, dedicated `ErrEmergentBeatProposalRejected` sweep skip, and neutral capture-trust snapshot fallback):
1. Newly published Autopaper stories carry non-null `prominence` on `/api/platform/publications/front` (up from `0 / 100` live baseline).
2. The Paper VM emergent-beat sweep no longer enters exponential backoff (`10 -> 20 min`) on `friedrich-merz` or any other unqualified beat proposal.
