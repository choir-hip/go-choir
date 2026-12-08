---
id: 20261208T2216Z-the-service-vm-full-proof-passes-second-run
recorded: 2026-12-08T22:16Z
who: lead
kind: proof
p: 0.55
settle_by: 2026-12-09T22:00Z
evidence_source: scripts/proofs/service-vm.sh --full (steps 0,1,2,6) from lane s6-proof-svcrow (ab9e7a554) against staging at 7bb14086d, its result.jsonl
status: settled
settled: 2026-12-08T22:25Z
outcome: false
evidence: run at 22:16:45Z from ab9e7a554: step 1 now reads the probe's row and passes (placed, healthy, boot 1, obeyed 1, 6 tap rules), then FAIL at the reach probe: PROOF_REACH_PUBLIC4, PROOF_REACH_PUBLIC6 and PROOF_REACH_PEER not named. The lead's omission; nothing mutated.
brier: 0.3025
---

With the service rows read from home's database, the deployed service
VM proof (steps 0, 1, 2 and 6) passes on its next run: the probe keeps
its Firecracker pid and boot epoch across Node A's vmctl restart, the
supervisor restarts it three times after kills and then holds it, the
hold survives home's vmctl restart, and no computer moves.

False if that run's RESULT is not PASS.
