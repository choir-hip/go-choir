---
id: 20261208T1806Z-the-witness-definition-lands-second-try
recorded: 2026-12-08T18:06Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-09T18:00Z
evidence_source: the lane CI run of lane/c1-witness on its rebased HEAD; the lander's log (land8.sh, one attempt); main's CI run matched by head SHA in the unfiltered list; the staging deploy and its refresh plan
status: open
---

The witness definition (lane `c1-witness`, second try, after the gate
count fix) has a green lane run, lands on one lander attempt, deploys
green, and refreshes no computer.

False if the lane run is not green, the lander sets the lane aside, the
deploy is not green, or the deploy refreshes a computer.
