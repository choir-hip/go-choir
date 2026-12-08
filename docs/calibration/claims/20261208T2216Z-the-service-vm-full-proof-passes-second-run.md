---
id: 20261208T2216Z-the-service-vm-full-proof-passes-second-run
recorded: 2026-12-08T22:16Z
who: lead
kind: proof
p: 0.55
settle_by: 2026-12-09T22:00Z
evidence_source: scripts/proofs/service-vm.sh --full (steps 0,1,2,6) from lane s6-proof-svcrow (ab9e7a554) against staging at 7bb14086d, its result.jsonl
status: open
---

With the service rows read from home's database, the deployed service
VM proof (steps 0, 1, 2 and 6) passes on its next run: the probe keeps
its Firecracker pid and boot epoch across Node A's vmctl restart, the
supervisor restarts it three times after kills and then holds it, the
hold survives home's vmctl restart, and no computer moves.

False if that run's RESULT is not PASS.
