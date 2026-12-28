---
id: 20261228T0848Z-paper-repeat-recall
recorded: 2026-12-28T08:48Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-29T08:48Z
evidence_source: Pair counts on the twelve frozen December 27 front pages using the pinned examples in docs/evidence/paper-repeat-sample-2026-12-27.json
status: settled
settled: 2026-12-28T09:48Z
outcome: true
evidence: 13 of 14 repeat pairs exceeded 60 positions and ranked in the first three. See docs/evidence/paper-repeat-recall-2026-12-28.json.
brier: 0.1225
---
Among pairs within groups marked repeat, at least two pairs more than
60 positions apart by update time will rank in the first ten by BM25
when querying earlier rows with the later headline and dek. Use ASCII
alphanumeric lowercase tokens, distinct query terms, k1 1.2, b 0.75,
positive log-one-plus IDF, publication ID ascending for ties. Report
update, review and distinct groups separately. This measures candidate
retrieval on selected examples, not the live router or merge precision.
