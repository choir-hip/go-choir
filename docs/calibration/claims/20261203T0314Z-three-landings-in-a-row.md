---
id: 20261203T0314Z-three-landings-in-a-row
recorded: 2026-12-03T03:14Z
who: lead
kind: landing
p: 0.35
settle_by: 2026-12-03T14:00Z
evidence_source: scripts/land-queue --wait-staging for lanes drive-alert-wording, v2-escrow-sealed and mh-p2-epoch-fence in that order (exit codes, attempts); each main CI run and deploy job; on Node B after the escrow deploy the sealed key file and its key exist, corpusd is active, and the 57 wrapped keys still open (escrowkey check); after the fence deploy the six placements are still epoch 1 and every computer's gateway and tape calls are accepted (no stale-epoch refusal in the corpusd or gateway journal)
status: settled
settled: 2026-12-03T06:18Z
outcome: false
evidence: all three are on main (9649fff3e, 14066c053, ff7412d4e) but not as forecast. The mail wording took three attempts and the escrow sealing six, every refusal a false failure of the local gates (fixed in 2c9f858ee, after which each lane passed the gates first time). The escrow deploy was refused once for disk (main run 47042393637) and passed on a rerun; its deployed checks pass except that no computer has cold-booted to open a wrapped key. The epoch fence landed first time but its deploy was refused twice for disk (55 GiB free against the 60 GiB floor), so staging serves 14066c053 and the fence is not deployed.
brier: 0.1225
---

All three lanes land and deploy before 14:00 UTC, none needing more than two
attempts, and the deployed checks pass. Earlier landing forecasts tonight: two
true, three false (a flaky test, a main-only job, the disk floor). Three in a
row with a disk margin of about 3 GiB is less likely than any one.
