---
id: 20261208T2217Z-the-service-vm-full-proof-passes-third-run
recorded: 2026-12-08T22:17Z
who: lead
kind: proof
p: 0.5
settle_by: 2026-12-09T22:00Z
evidence_source: scripts/proofs/service-vm.sh --full (steps 0,1,2,6) from ab9e7a554 with the reach targets named (a public IPv4, a public IPv6, the drill account's computer as the peer), its result.jsonl
status: settled
settled: 2026-12-08T22:30Z
outcome: false
evidence: run from ab9e7a554 at about 22:17Z with every reach target named: steps 0, 1, 2 PASS (the zero-reach probe reached none of the five targets; same pid and boot epoch across Node A's vmctl restart; computers unchanged); step 6: three supervisor restarts (boot 2, 3, 4), left stopped after the fourth kill (PASS), then FAIL 'read home's log: no SERVICE-HELD line' about 5 s after the stop. Home logged SERVICE-HELD at 22:22:21Z, about 60 s after the kill (two looks on 30 s ticks): the script's read raced the supervisor. The lead then restarted home's vmctl by hand at 22:22:54Z: the hold persisted (service_state held, SERVICE-HELD lines at 22:23:24Z and 22:23:54Z) and every computer's boot epoch and release were unchanged. The script's wait is being fixed.
brier: 0.25
---

The deployed service VM proof (steps 0, 1, 2 and 6), run with every
reach target named, passes: the zero-reach probe reaches none of them,
keeps its pid and boot epoch across Node A's vmctl restart, is
restarted three times after kills and then held, the hold survives
home's vmctl restart, and no computer moves.

False if that run's RESULT is not PASS.
