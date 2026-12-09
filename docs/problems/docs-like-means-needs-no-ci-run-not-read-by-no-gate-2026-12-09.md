# "Docs-like" means "needs no CI run", not "no gate reads it" (2026-12-09)

Standing: governing | kind: happened | settled-by: a landing rule or gate change that lets a lane land over a gap of main commits is shown sound against every input the gates read, or none is attempted

## Problem

Lanes queued for landing were each paying a second 40-minute lane run whenever anything reached main, docs included, because `scripts/gates` refuses a HEAD that does not contain origin/main. Lane `gates-docs-gap` tried to let the gate accept a gap of commits whose every path is docs-like by `.github/scripts/ci-docs-like-paths`. After three review rounds it was stopped and not landed (head f296f6a2b on `lane/gates-docs-gap`, kept).

## Evidence

- Round 1 (seat 2, diff only) accepted.
- Round 2 (seat 2 reading the tree) rejected:
  - the overlap check failed open under `pipefail`;
  - a classifier that exits 0 while being sourced skipped the check;
  - files the gate sources were classified docs-like.
- Round 3 (seat 2 reading the tree) rejected after those fixes:
  - the classifier was read from origin/main, which is the gap's own tip, so a gap commit could rewrite the classifier and pass itself;
  - gate inputs were still docs-like: `scripts/land-timings` (run by a gate selftest), `scripts/entrieslib.py` (imported by `check-entries`), `docs/heresy-detectors.md` (parsed by `check-heresies`), and every document that the docs checks (standing, entries, goal files, switch registry) parse.

## Belief

The classifier answers "does a change to this path need a CI run of its own?" It does not answer "can this path change what a gate concludes about another tree?" Almost every docs path is read by some gate, so a gap of docs-like commits can change what the lane's gates would have judged. The landing answer is procedural instead: main is closed to every push but the lander's whose turn it is while a code lane is queued, and docs go in one batch right after a landing (the operator's landing rules, item 15).

## Remaining error

- A sound relaxation would need an explicit list of paths no gate reads, with the classifier read from the merge base. That list was not derived and may be empty.
- The landing script's own FAST-DOCS-REBASE carries the same assumption. It now reads the classifier from the merge base and is a fallback only; main's CI run on the landed commit is the gate before a deploy.
