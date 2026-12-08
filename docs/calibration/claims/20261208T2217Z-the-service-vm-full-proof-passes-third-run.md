---
id: 20261208T2217Z-the-service-vm-full-proof-passes-third-run
recorded: 2026-12-08T22:17Z
who: lead
kind: proof
p: 0.5
settle_by: 2026-12-09T22:00Z
evidence_source: scripts/proofs/service-vm.sh --full (steps 0,1,2,6) from ab9e7a554 with the reach targets named (a public IPv4, a public IPv6, the drill account's computer as the peer), its result.jsonl
status: open
---

The deployed service VM proof (steps 0, 1, 2 and 6), run with every
reach target named, passes: the zero-reach probe reaches none of them,
keeps its pid and boot epoch across Node A's vmctl restart, is
restarted three times after kills and then held, the hold survives
home's vmctl restart, and no computer moves.

False if that run's RESULT is not PASS.
