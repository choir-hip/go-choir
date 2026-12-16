---
date: 2026-12-16
title: docs archive pruned and superseded top-level and definition docs archived
class: green
---
What: Deleted the 624-file pre-2026-12-16 `docs/archive/` tree (preserved in git history prior to this commit), created a clean `docs/archive/README.md`, and moved 16 current superseded/retired documents into `docs/archive/`: 8 top-level `docs/*.md` (`ACTIVE.md`, `NOW.md`, `roadmap-2026-10-31.md`, `conjecture-assertion-ledger-2026-06.md`, `memo-diagonal-media-strategy-2026-09-17.md`, `platform-os-app-state.md`, `mission-residues.md`, `autopaper-sw-design-2026-10-09.md`, reducing top-level `docs/*.md` from 44 to 36), 1 design doc (`design/paper-structure-owner-words-2026-12-09.md`), and 7 superseded definition files (`choir-consolidate-and-scale-metamission-2026-10-26.md`, `choir-launch-fp1-a1-boot-alter-2026-10-21.md`, `choir-learning-trust-2026-12-08.md`, `choir-multi-host-2026-12-06.md`, `choir-overnight-pd-then-selfdev-metamission-2026-11-03.md`, `choir-selfdev-apps-side-by-side-2026-11-02.md`, `choir-standing-metamission-2026-11-22.md`). Repaired all surviving citations, relative Markdown links, and `replaced-by:` headers across `docs/`, `CLAUDE.md`/`AGENTS.md`, `SECURITY.md`, and `skills/agentic-consensus/`.

Why: K1 (`docs/definitions/choir-docs-transform-2026-11-27.md`) added `Standing:` headers without removing stale files, leaving retired stubs (`ACTIVE.md`, `NOW.md`, `roadmap-2026-10-31.md`) at top-level `docs/` alongside 624 legacy archived files that bloated the tree and obscured current governing documents.

Proof: Verified on branch `t3/prune-docs-archive` against `origin/main` (`e5c142356`) via `.github/scripts/ci-impact-classify` (`docs_only=true`), `scripts/check-entries --base origin/main`, `python3 -I scripts/check-doc-standing --base origin/main`, `GOFLAGS=-mod=mod scripts/check-goal-files`, `go test -count=1 ./skills/throughline/check`, `go test -count=1 ./cmd/doccheck`, and the standing-questions dangling-reference check.

Replaced: The 624-file legacy `docs/archive/` directory and the 16 unarchived superseded/retired files in top-level `docs/`, `docs/design/`, and `docs/definitions/`.

Undo: Single `git revert` of the K10 cleanup commit restores every deleted legacy file and every moved document to its prior path.
