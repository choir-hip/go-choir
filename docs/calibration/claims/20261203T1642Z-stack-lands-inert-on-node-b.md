---
id: 20261203T1642Z-stack-lands-inert-on-node-b
recorded: 2026-12-03T16:42Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-03T20:00Z
evidence_source: the main CI run and deploy job for the tunnel, relayed identity and mover landing; on Node B afterwards no failed unit, the tunnel and ingress units inert without peer files, every running computer appends, a boot succeeds, and vmctl's health reports cold_move_stuck 0
status: settled
settled: 2026-12-03T17:50Z
outcome: false
evidence: it landed on the second attempt, not the first: the landing queue's local suites step failed once with no failing test named in its log, then passed unchanged. On main as d8370c71f, main run 47163403258 green with the deploy job success. On Node B afterwards: no failed unit, the tunnel interface up with no peer, the ingress running, the stuck-move check exits 0 and its route reports none, two computers booted onto the deploy, three computers append, and corpusd, the gateway, the proxy and maild log no relayed or forged identity. The observable half held; the first-attempt half did not.
brier: 0.36
---

The tunnel, relayed identity and mover land and deploy on the first attempt
and change nothing observable for the computers on Node B: no failed unit,
no refused start, no refused guest call. False if the deploy fails or any
computer cannot boot or append because of it.
