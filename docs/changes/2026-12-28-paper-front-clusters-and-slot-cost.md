---
date: 2026-12-28
title: Measure visible front clusters and rank-slot cost
class: yellow
---
What: Add an offline public-front diagnostic and tests that measure lexical
cluster sensitivity, manually reviewed editorial groups and ranked slot cost
from local page responses, with explicit related-story and false-merge
controls.
Why: K27 front ranking and clustering need to distinguish repeated
publications, genuine updates and related but separate stories before changing
ranking or merge behavior.
Proof: `python3 -I scripts/test_paper_front_clusters.py` passed 5 tests; offline
replay on local `paper2333` matched
`docs/evidence/paper-front-clusters-2026-12-28.json` byte for byte. Reviewed
381 rows in 144 editorial groups: 119 repeat/update groups with 196 avoidable
slots overall (2 inside top 100), 14 related groups and 11 lexical false-merge
controls with zero avoidable slots. Only `paper2333` exists locally; this is a
non-independent selected sample, not a prevalence estimate, with no live
request, production change or provider call.
Replaced: A manual top-pair comparison without reviewed cluster classes,
ranked slot accounting or false-merge controls. No production behavior changed.
Undo: Revert the diagnostic script, test, labels and evidence; no runtime state
or behavior is affected.

### Read current router decisions separately (yellow)

status-story-choice now reports capture router actions alongside the older
management series. Previously the reader could show zero decisions during
active intake. C8 failed first. All 230 status checks then passed. A
read-only 07:00–13:00 UTC query on December 28 found 240 open, 41 feed,
68 attach_quiet, 1,076 search_1source and 181 park lines in the retained
logs. These counts include replays and omit rotated evidence. No inferred
unique incidents, completed effects or publication rates. Revert the
report and fixture to undo. No runtime change.

### Previous captures after a page is fetched again (yellow)

A disposable PostgreSQL overlay compared the existing newest-only and
batched sibling lookups. Only the latter found the prior capture while
excluding all three controls. See the Linux triplicate problem record for
the replay. This replaces an assumption about retrieval with a measured
case. No live ranking, provider request, grant or publication changed.
Revert the evidence to undo.

### One-page blind spots (yellow)

Added an offline comparison of five retained samples with resolved citation
checks. Fifteen newly observed publications had lexical candidates only
outside the latest front. The replay and counterexamples are linked in
front-new-pairs-20261228.md. This extends page-only review without changing
live ranking or joining publications. Revert the evidence to undo.
