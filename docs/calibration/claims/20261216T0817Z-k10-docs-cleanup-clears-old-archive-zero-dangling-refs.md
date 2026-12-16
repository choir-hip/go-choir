---
id: 20261216T0817Z-k10-docs-cleanup-clears-old-archive-zero-dangling-refs
recorded: 2026-12-16T08:17Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-18T23:59Z
evidence_source: Local gate suite (scripts/check-doc-standing, scripts/check-entries, scripts/check-goal-files, standing-questions dangling-ref check) plus git file counts on origin/main after K10 lands
status: settled
settled: 2026-12-16T09:31Z
outcome: true
brier: 0.0225
evidence: All 624 legacy docs/archive/ files pruned (623 in origin/main 5e8e68439 + final non-ASCII em-dash file in origin/main 123227c4c), 34 superseded/historical docs archived (16 Pass 1 + 18 Pass 2 distilled into docs/changes/), docs/inbox.md retired, and all doc/entry/goal/doccheck/dangling-ref gates passed.
---
When K10 (`docs/definitions/choir-docs-archive-cleanup-2026-12-16.md`) lands on
`origin/main`, all 624 legacy files from the pre-2026-12-16 `docs/archive/` are
deleted, every superseded or retired top-level `docs/*.md` file (including
`docs/roadmap-2026-10-31.md`, `docs/ACTIVE.md`, and `docs/NOW.md`) is moved out
of top-level `docs/` into a clean `docs/archive/`, all three docs gates pass
(`check-doc-standing`, `check-entries`, `check-goal-files`), and the
standing-questions dangling-reference check reports zero dangling links.
