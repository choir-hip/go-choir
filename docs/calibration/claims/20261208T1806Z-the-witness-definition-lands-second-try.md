---
id: 20261208T1806Z-the-witness-definition-lands-second-try
recorded: 2026-12-08T18:06Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-09T18:00Z
evidence_source: the lane CI run of lane/c1-witness on its rebased HEAD; the lander's log (land8.sh, one attempt); main's CI run matched by head SHA in the unfiltered list; the staging deploy and its refresh plan
status: settled
settled: 2026-12-08T19:45Z
outcome: false
evidence: lane run 48126388900 green; one lander attempt, landed f7c88b97d; main run 48140419648 green; Deploy to Staging (Node B) success; staging serves f7c88b97da. But home's vmctl log shows five 'refresh in place of' lines at 19:36:55Z-19:37:44Z (release gaaxahjg to 39r2by2i), with the guest content digest unchanged (d313231c at 1ed24bc5e and f7c88b97d). The 'refreshes no computer' part fails; see docs/problems/a-deploy-with-no-guest-change-refreshed-every-node-a-computer-2026-12-08.md.
brier: 0.36
---

The witness definition (lane `c1-witness`, second try, after the gate
count fix) has a green lane run, lands on one lander attempt, deploys
green, and refreshes no computer.

False if the lane run is not green, the lander sets the lane aside, the
deploy is not green, or the deploy refreshes a computer.
