---
id: 20261208T2210Z-the-service-vm-full-proof-passes
recorded: 2026-12-08T22:10Z
who: lead
kind: proof
p: 0.6
settle_by: 2026-12-09T22:00Z
evidence_source: scripts/proofs/service-vm.sh --full (default steps 0,1,2,6) against staging at 7bb14086d, its result.jsonl
status: settled
settled: 2026-12-08T22:20Z
outcome: false
evidence: service-vm.sh --full at 22:10:58Z on 7bb14086d: RESULT FAIL (exit 1) at step 1, 'read the probe's placement through home: none', before any mutating act. Home's database holds service:probe placed at node-a; the script reads GET /internal/vmctl/placements, which lists only kind = 'computer' rows (internal/placement/store.go List). The same answer made the observe.stale check hollow. A script fix is in lane s6-proof-svcrow.
brier: 0.36
---

The deployed service VM proof, steps 0, 1, 2 and 6, passes on staging
at 7bb14086d on its first run: the probe survives a restart of Node
A's vmctl with the same Firecracker pid and boot epoch, the supervisor
restarts it exactly three times after kills and then holds it, the
hold survives a restart of home's vmctl, and no computer's boot epoch
or release moves.

False if the first run's RESULT is not PASS.
