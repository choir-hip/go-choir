---
id: 20261210T0354Z-hand-claims-beat-running-base-rate
recorded: 2026-12-10T03:54Z
who: lead
kind: experiment
p: 0.8
settle_by: 2026-12-10T12:00Z
evidence_source: the output line "A" of scripts/claims_methods_step0.py, run at the commit that enters this claim; a count over the claim files that anyone can rerun
status: settled
settled: 2026-12-10T04:00Z
outcome: true
evidence: scripts/claims_methods_step0.py at 6bb6e36c4 printed line A TRUE: 107 scored claims (60 true, 47 false), stated 0.2212 against running base rate 0.2546, difference 0.0334, paired bootstrap 95% interval 0.0093 to 0.0574
brier: 0.04
---
Over the claims in this folder that are settled true or false at the commit
that enters this claim (107 by the script's --counts), the mean Brier score
of the stated probabilities is lower than the mean Brier score of a running
base rate. The base rate for a claim is (1 + true) / (2 + n) over claims of
the same kind settled strictly before the claim was recorded.

True if the script prints TRUE on line A; false otherwise. The script is
committed with this claim and was run only with --counts before it.

Known before recording: an in-sample count on an older checkout (100 scored
claims) gave a mean stated Brier of 0.219 against 0.246 for one constant
rate. The running base rate has not been computed.
