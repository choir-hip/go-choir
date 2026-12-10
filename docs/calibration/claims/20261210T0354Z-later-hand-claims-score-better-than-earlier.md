---
id: 20261210T0354Z-later-hand-claims-score-better-than-earlier
recorded: 2026-12-10T03:54Z
who: lead
kind: experiment
p: 0.5
settle_by: 2026-12-10T12:00Z
evidence_source: the output line "B" of scripts/claims_methods_step0.py, run at the commit that enters this claim; a count over the claim files that anyone can rerun
status: settled
settled: 2026-12-10T04:00Z
outcome: false
evidence: scripts/claims_methods_step0.py at 6bb6e36c4 printed line B FALSE: first 53 claims 0.2133, later 54 claims 0.2290, boundary 2026-12-06T05:55Z; the base rate over the same halves was 0.2599 and 0.2494
brier: 0.25
---
Over the same 107 scored claims in recorded order, the later 54 have a lower
mean Brier score of stated probabilities than the first 53 (the boundary is
the claim recorded 2026-12-06T05:55Z).

This tests whether the contract's rule to read the scorecard before stating
confidence has improved the forecasts. True if the script prints TRUE on
line B; false otherwise. Neither half's score has been computed.
