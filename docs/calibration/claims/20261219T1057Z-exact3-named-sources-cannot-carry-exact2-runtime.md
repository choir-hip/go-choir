---
id: 20261219T1057Z-exact3-named-sources-cannot-carry-exact2-runtime
recorded: 2026-12-19T10:57Z
who: implementation
kind: diagnosis
p: 0.90
settle_by: 2026-12-19T13:00Z
evidence_source: Exact 956bacbae hostless named-source probe for store arguments, cross-call state, fetch and SQLite grant admission
status: settled
settled: 2026-12-19T10:58Z
outcome: true
evidence: exact test 1 passed 0 failed and exact check ios app.contract refused contract-ts-grants at app.ts in the Exact 3 problem record
brier: 0.01
---
An Exact 3 named-source port cannot preserve the Exact 2 dispatcher by forwarding
its arguments. The hostless probe will show missing injected state and fetch,
fresh module state on the second call, and refusal of the SQLite grant.
