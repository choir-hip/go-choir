---
date: 2026-12-09
title: claim reads leave out forecast precommits, and ledger inboxes are no outstanding dispatch
class: orange
---
What: both claim reads (the indexed `commitmentClaimSQL` and the unindexed body predicate behind `ListCommitmentClaimRecords`) now exclude a precommit whose `$.precommit.forecast_kind` is read, collision, prominence, child, lesson_effect, retire or delegation_forecast. The test is a `COALESCE(json_extract(body, path), '') NOT IN (...)` in the query's WHERE, before the limit, so a row with no kind (every precommit today) stays a claim and interleaved forecasts cannot shorten a window. No over-fetch loop; the stored `og_rec_claim` expression is untouched. `OutstandingDispatches` skips precommits sent to a `ledger:` inbox. `CommitmentPrecommit` gains an optional `forecast_kind` field (omitted when empty). The body-page read refuses the new missing-or-not-in match, as it already refused missing-matches-empty, and the addressee side-table read does not take it. The desk protocol surface moves by a minor step: version 20.1.0, with a new lock, for the optional field. Read behaviour today is unchanged: no producer writes forecast precommits or `ledger:` inboxes yet.
Why: this is a guard, not a defect fix. It lands first and alone so that forecast precommits stay out of claim views, and a later revert of the paper redesign stays view-clean (SPINE.v3 K17, D3, P7).
Proof: not proved. Local: new store and objectgraph tests (each kind excluded on both paths, old rows kept, limit window intact, ledger inbox skipped, unchanged for a store with no forecasts) failed before the change and pass after. Deployed proof not run.
Replaced: nothing; the claim reads had no forecast test.
Undo: revert the commit (the 20.1.0 lock goes with it). No data is written, so nothing needs repair.
