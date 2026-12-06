---
id: 20261206T1239Z-the-state-path-commits-land-and-change-no-unit
recorded: 2026-12-06T12:39Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-06T20:00Z
evidence_source: GitHub Actions and Node B after the deploy - lane/state-paths lands at the first attempt with CI on main green and no re-run (gh run list --commit <sha>), staging serves it, and on Node B after the deploy vmctl, corpusd, gateway and auth are active, no unit is failed, the six computers on Node A keep their processes, and vmctl's environment shows VMCTL_RECORDS_DIR equal to its VM_STATE_DIR (systemctl show)
status: settled
settled: 2026-12-06T13:17Z
outcome: false
evidence: the first attempt did not land - the landing's gates failed at .github/scripts/ci-impact-classify-test (scripts/home-state-move, new in the change and run by a gate, still classified as docs-like); nothing was pushed. The lane's builder had not run that test. Fixed in the lane and the gate-file edit reviewed (seat 2, review 3).
brier: 0.4225
---
The one-setting-per-state-path change (accepted by seat 2, review 2) lands at the first try and changes where nothing reads or writes - every home service comes back, and the new records setting equals the old directory.
