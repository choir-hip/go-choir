---
id: 20261203T1642Z-stack-lands-inert-on-node-b
recorded: 2026-12-03T16:42Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-03T20:00Z
evidence_source: the main CI run and deploy job for the tunnel, relayed identity and mover landing; on Node B afterwards no failed unit, the tunnel and ingress units inert without peer files, every running computer appends, a boot succeeds, and vmctl's health reports cold_move_stuck 0
status: open
---

The tunnel, relayed identity and mover land and deploy on the first attempt
and change nothing observable for the computers on Node B: no failed unit,
no refused start, no refused guest call. False if the deploy fails or any
computer cannot boot or append because of it.
