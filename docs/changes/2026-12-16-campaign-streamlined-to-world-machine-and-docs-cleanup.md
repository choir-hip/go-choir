---
date: 2026-12-16
title: campaign streamlined to K9 world-machine learning engine and K10 docs archive cleanup
class: green
---
What: Streamlined `docs/definitions/choir-campaign-2026-11-27.md` down to two active concurrent missions: K9 (`docs/definitions/choir-world-machine-learning-engine-2026-12-16.md`, primary active mission) and K10 (`docs/definitions/choir-docs-archive-cleanup-2026-12-16.md`, concurrent docs cleanup and archive pruning run by a Gemini 4 Hydrogen subagent). Passed the eight older campaign entries (K1, M4, K3, K4, K5, K6, K7, K8) out of the active station list into this changelog bridge so the campaign no longer lists stale missions nobody is working.
Why: The campaign had accumulated nine stations across November and December, several superseded or largely landed (K1 stopped at standing tags without moving superseded files; K5 was superseded by K6; K4/K6 landed durable hosts, Node A parity, service VMs, tstt worker, witness-install, seam PSK, alerts, and self-hosted runner through `6b4f4b2a9`; K7 landed paper write-reduction prerequisites and its redesign moved into K9; K8 was superseded by K9; K3 and M4 phone work is parked until K9 runs autonomously). Keeping them in the active list violated the campaign's own anti-Goodhart rule and added cognitive clutter.
Proof: Verified locally with `scripts/check-goal-files`, `scripts/check-doc-standing --base origin/main`, `scripts/check-entries --base origin/main`, and `.github/scripts/ci-impact-classify` (`docs_only=true`).
Replaced: The nine-station active list in `docs/definitions/choir-campaign-2026-11-27.md` (K1, M4, K3, K4, K5, K6, K7, K8, K9). Remaining parked phone and host items are preserved in the campaign's parked backlog table and in their own goal files until reopened or archived by K10.
Undo: Revert this commit to restore the previous nine-station `metamission.stations` list in `docs/definitions/choir-campaign-2026-11-27.md`.
