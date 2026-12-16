---
id: 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci
recorded: 2026-12-16T07:46Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-23T23:59Z
evidence_source: Brier score of the Phase 1 Choir software beat on first scored CI runs for lane/* pushes over its first 7 live days (minimum n=30 scored runs) compared against the running base rate over the same window, computed by a read-only replay script over the append-once hypergraph event store
status: open
---
Once Phase 1 of the world-machine learning engine (`WM1`–`WM3`) lands on
staging and scores first CI runs of `lane/*` branches over 7 calendar days
(at least 30 scored runs, excluding mechanical pre-review missing-trailer
refusals), the Choir software beat's mean Brier score is strictly lower
(better) than the running chronological base rate over the same scored runs
by at least 0.02, AND its second-half Brier score is lower than or equal to
its first-half Brier score.

False if after 7 live days (with n >= 30) the beat fails to beat the running
base rate by 0.02 or degrades in the second half.
