---
id: 20261208T2005Z-the-witness-e4-fix-lands-and-s6-passes
recorded: 2026-12-08T20:05Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-09T20:00Z
evidence_source: lane run of lane/witness-e4; land8.sh log; main CI run by head SHA; the next lane run of lane/s6-proof-fit after a rebase onto it
status: settled
settled: 2026-12-08T22:08Z
outcome: true
evidence: witness-e4 lane run 48149743428 green; one lander attempt landed 20bdeb9ea; main run 48152356327 green (deploy skipped by design: developer-side script); S6's next lane run 48165380357 green on 7bb14086d, Nix Evaluation Gates included.
brier: 0.0625
---

The witness eval E4 fix (lane `witness-e4`, 475678b68) lands on one
attempt and deploys green, and S6's next lane run passes the Nix
Evaluation Gates job that failed in run 48144711610.

False if the fix's lane run is not green, the lander sets it aside, or
S6's next lane run fails Nix Evaluation Gates on the witness eval.
