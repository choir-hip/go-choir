---
id: 20261128T1505Z-budgets-without-yields-drop-no-answer
recorded: 2026-11-28T15:05Z
who: lead
kind: experiment
p: 0.8
settle_by: 2026-11-28T23:30Z
evidence_source: the overrun check and the sign-out drill's marker check in a signed-in run of mobile/scripts/proof-real.sh on lane turn-budgets b402ce677 (the candidate to land)
status: settled
settled: 2026-11-28T15:50Z
outcome: true
evidence: signed-in run 1128i of proof-real.sh on lane turn-budgets b402ce677, 2026-11-28; 29 drives passed, the script printed "ok: no answer over its turn budget" and "ok: drill: the wipe marker and the stamp are gone from the app's files"; the run failed its background check on a 306 s story in a 300 s window
brier: 0.04
---
The candidate to land has the turn budgets (radio hold and write 400 ms, sign-out 1,000 ms) and none of the yields that run 1128h also carried. A signed-in run of the real-data proof on it drops no answer for running over its turn in any drive, and the sign-out drill leaves no marker or stamp. Without yields the largest overrun seen was 261.5 ms, under 400; the doubt is that one unlucky hold exceeds it.
