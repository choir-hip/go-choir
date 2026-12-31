---
title: Check newest timestamp across ranked front page in Paper liveness probe and health gate
date: 2026-12-30
class: orange
rollback: revert
---

What: Updated `scripts/check-live-paper-health`, `scripts/paper-liveness-probe.py`, and `nix/choir-home.nix` (`PAPER_FRONT_URL`) to fetch `front?limit=100` and compute the newest story age as `max(updated_at/published_at)` across all returned front stories rather than inspecting only `stories[0]`. Added ranked-front regression tests to `--selftest` and `scripts/test_paper_liveness_probe.py`.

Why: With committed K23/K27 front editions (`choir.front_edition`), `stories[0]` is the editorially ranked lead story rather than the chronologically newest story, while newly published stories appear in subsequent slots (e.g. `stories[2]` at 6 min old while `stories[0]` was 109 min old). Reading only `stories[0]` with `limit=1` / `limit=5` caused false `publish_stale` alerts and blocked `scripts/check-live-paper-health` and `scripts/publish-exact3-web`.

Proof: `python3 scripts/check-live-paper-health --selftest`, `python3 -m unittest scripts/test_paper_liveness_probe.py`, and live read-only check against `https://choir.news/api/platform/publications/front?limit=100`; post-deploy proof pending staging rollout of `go-choir-paper-liveness-probe`.

Replaced: `stories[0]`-only timestamp check and `limit=1`/`limit=5` front queries in the Paper health probe and gate.

Undo: `git revert` the commit.
