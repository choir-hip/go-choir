---
id: 20261216T0817Z-k10-docs-cleanup-clears-old-archive-zero-dangling-refs
recorded: 2026-12-16T08:17Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-18T23:59Z
evidence_source: Local gate suite (scripts/check-doc-standing, scripts/check-entries, scripts/check-goal-files, standing-questions dangling-ref check) plus git file counts on origin/main after K10 lands
status: settled
settled: 2026-12-16T08:45Z
outcome: true
brier: 0.0225
evidence: Landed 623/624 legacy archive deletions + 16 archived superseded docs in origin/main 5e8e68439 (check-doc-standing 339 ok, check-entries ok, check-goal-files 81 ok, go test ./skills/throughline/check ./cmd/doccheck pass), and removed the 624th non-ASCII em-dash legacy file alongside K9 WM1.
---
When K10 (`docs/definitions/choir-docs-archive-cleanup-2026-12-16.md`) lands on
`origin/main`, all 624 legacy files from the pre-2026-12-16 `docs/archive/` are
deleted, every superseded or retired top-level `docs/*.md` file (including
`docs/roadmap-2026-10-31.md`, `docs/ACTIVE.md`, and `docs/NOW.md`) is moved out
of top-level `docs/` into a clean `docs/archive/`, all three docs gates pass
(`check-doc-standing`, `check-entries`, `check-goal-files`), and the
standing-questions dangling-reference check reports zero dangling links.
