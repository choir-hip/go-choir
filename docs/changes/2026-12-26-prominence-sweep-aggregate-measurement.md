---
date: 2026-12-26
title: Paper horizon sweep emits a privacy-safe prominence snapshot aggregate
class: orange
---
What: `SettleDueForecasts` now builds a `ProminenceSweepAggregate` from the snapshot it already holds and `SweepDueWorldMachineForecasts` logs one line per owner scope (`worldmachine: prominence sweep scope=pre_settle_snapshot ...`). The line has explicit `observed_texture_stories` (observed non-private, non-sealed story documents with a Texture revision event in this snapshot, not a host cache or platform publication count), `forecasts` and `settled` denominators, `story_docs_with_forecast` and `covered_stories`, new-story coverage only when a provenance-tagged forecast has been observed (`unknown` before that, not zero), and per-horizon `total`/`pending`/`met`/`lapsed`/`superseded` buckets split by `declared`/`default`/`missing`/`unknown` value provenance. Historical met witness counts stay truthfully `unknown`; the aggregate does not re-observe historical forecasts or build a source index. `transitions_settled_this_call` separates measured prominence settlements (owner-private and sealed events excluded from measurement while private settlements remain unchanged) from the pre-settle buckets, and `met_transitions` gives a separate breakdown for measured met transitions using the existing settlement-time matching traversal (never a second scan): all matched sources search-marked is `own_search_only`, all explicitly non-search is `non_search` (not a claim of independent publisher), and mixed/incomplete/absent provenance is `unknown`. `RecordStoryProminenceForecasts` accepts an emitted `ValueProvenance` (`declared` when a writer supplies horizons, `default` for the automatic 0.5 ladder) and persists `prominence_value:` topic tags; existing untagged events remain `missing`. `runWMCaptureIngestBatch` copies only explicit search provenance (`search_discovered`, `search_provenance_unknown`, with `search_provenance_unknown=true` winning over false/true) onto source metadata; absent metadata or `search_provenance_known` alone invents no mark. The denominator key was renamed exactly from `published_stories` to
`observed_texture_stories`; the original forecast claim
`20261227T0119Z-prominence-sweep-aggregate-sums` is preserved verbatim and is
not edited or retroactively settled because its criterion still names the old
key. A distinct corrected objective claim,
`20261227T0151Z-prominence-sweep-aggregate-corrected`, was precommitted with
`observed_texture_stories` before execution. Current producers emit only an
explicit `search_discovered=true` mark or omit it; none emits explicit false, so
zero `non_search` counts are not evidence that non-search witnesses are absent,
and unmarked/natural sources stay unknown (explicit-false handling is exercised
only by synthetic test inputs). Sealed events cannot persist a cleartext Claim
payload, so a valid persisted sealed event is not `IsProminenceEvent`; the
measurement predicate also excludes a synthetic in-memory sealed prominence
event, and tests assert both the persistence refusal and the exclusion. No schema, model call, scoring, rank, prompt, settlement rule or extra storage query changed; added instrumentation work is bounded by the borrowed event traversal, forecast accounting, and the existing settlement-time matching traversal, with no new source/index pass or production test-only global.
Why: [The front prominence problem](../problems/front-prominence-is-the-default-probability-2026-12-26.md) found that host values cannot be told apart as default or declared, and settlement counts were unobservable from outside the guest. The existing sweep already holds the world-machine snapshot; measuring there shows per-horizon settlements and provenance without new scans, while avoiding the unsupported inference that 0.5 means default. See [the measurement claim](../calibration/claims/20261227T0119Z-prominence-sweep-aggregate-sums.md).
Proof: not proved; tests were written first in `internal/worldmachine/prominence_sweep_measure_test.go`, `internal/worldmachine/prominence_sweep_followup_test.go`, `internal/worldmachine/prominence_sweep_review_test.go` and `internal/agentcore/wm_prominence_sweep_measure_test.go`, with failure-first checkpoints (`520787a268`, `900856fffa`, `29f4d9c11c`, `737635566`, `770e058b34`). The follow-up/review tests compare `SettleDueForecasts` against the pre-instrumentation due-settlement loop for identical outputs, transitions, persisted settlements and commit order (including private/sealed events), check the separate met transition witness breakdown and exclusions, and count work on synthetic 250-story/4,000-source and nil-source snapshots with deterministic operation counters (no flaky timing). No local Go build or test was run in this measurement lane; execution and the deployed two-pass line check belong to lane CI and staging/the Paper after landing.
Replaced: a silent `SettleDueForecasts` return with no aggregate, untagged prominence forecasts, capture ingestion that dropped explicit search provenance, and the first lane draft's source-index/re-observation of historical witnesses.
Undo: revert the commit; the added topic tags and source metadata keys are ignored by older code and no stored schema or data migration is involved. No scoring, ranking, prompt or settlement output changes.

December 28 verification. Lane run 52046683268 passed. Three retained
[Paper sweeps](../evidence/front-sweep-20261228.log) passed four horizon
totals, status provenance sums, settled = met + lapsed and transition
witness sums. The original published_stories claim fails as written.
The corrected observed_texture_stories claim passes. At 13:54 UTC, 8,472
forecasts carried explicit default provenance and none carried declared
provenance. All four newly met transitions had unknown witness provenance.
These measurements do not show that the ranking improved.
