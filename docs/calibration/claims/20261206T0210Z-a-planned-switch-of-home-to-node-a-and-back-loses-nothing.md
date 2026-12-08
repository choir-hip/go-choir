---
id: 20261206T0210Z-a-planned-switch-of-home-to-node-a-and-back-loses-nothing
recorded: 2026-12-06T02:10Z
who: lead
kind: experiment
p: 0.5
settle_by: 2026-12-20T00:00Z
evidence_source: the switchover drill of station H2 of docs/definitions/choir-multi-host-2026-12-06.md on staging - home's services switched by plan from Node B to the standby on Node A and back, with the drill account's tape head after each switch equal to or later than before it, a sign-in made before the first switch still valid after it, a request with the drill key through the public address answering 200 after each, and each switch under ten minutes from the first refused request to the first answered one
status: settled
settled: 2026-12-08T04:50Z
outcome: lapsed
evidence: the drill was never run and will not be. The owner, 2026-12-08 (docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md), stopped the planned switch of home before any standby existed; the mission is settled superseded in docs/definitions/choir-multi-host-2026-12-06.md
---
A standby of home on Node A (the database replicated, the tape and the file store copied, sessions and mail in the database) takes over by plan and gives back, losing no acknowledged write and no session, in under ten minutes each way.
