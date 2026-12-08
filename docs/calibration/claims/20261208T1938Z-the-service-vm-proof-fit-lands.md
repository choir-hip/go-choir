---
id: 20261208T1938Z-the-service-vm-proof-fit-lands
recorded: 2026-12-08T19:38Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-09T20:00Z
evidence_source: the lane CI run of lane/s6-proof-fit on its rebased HEAD; the lander's log (land8.sh, one attempt); main's CI run matched by head SHA in the unfiltered list; the staging deploy; Node A's service status after the deploy
status: open
---

The service VM proof fit (lane `s6-proof-fit`, six commits, with the
probe service declared in choir-site.nix) has a green lane run on its
rebased HEAD. It lands on one lander attempt, deploys green, and the
probe service is running on Node A after the deploy.

False if the lane run is not green after one rerun, the lander sets the
lane aside, the deploy is not green, or no probe service runs on Node A
within 30 minutes of the deploy.
