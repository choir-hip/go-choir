---
id: 20261208T2210Z-the-service-vm-full-proof-passes
recorded: 2026-12-08T22:10Z
who: lead
kind: proof
p: 0.6
settle_by: 2026-12-09T22:00Z
evidence_source: scripts/proofs/service-vm.sh --full (default steps 0,1,2,6) against staging at 7bb14086d, its result.jsonl
status: open
---

The deployed service VM proof, steps 0, 1, 2 and 6, passes on staging
at 7bb14086d on its first run: the probe survives a restart of Node
A's vmctl with the same Firecracker pid and boot epoch, the supervisor
restarts it exactly three times after kills and then holds it, the
hold survives a restart of home's vmctl, and no computer's boot epoch
or release moves.

False if the first run's RESULT is not PASS.
