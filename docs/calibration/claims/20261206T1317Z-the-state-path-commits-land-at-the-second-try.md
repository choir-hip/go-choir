---
id: 20261206T1317Z-the-state-path-commits-land-at-the-second-try
recorded: 2026-12-06T13:17Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-06T22:00Z
evidence_source: GitHub Actions and Node B after the deploy - lane/state-paths (ada9735aa, c8749dfae) lands at this attempt with CI on main green and no re-run (gh run list --commit <sha>), staging serves it, and on Node B after the deploy vmctl, corpusd, gateway and auth are active, no unit is failed, and vmctl's environment shows VMCTL_RECORDS_DIR equal to its VM_STATE_DIR (systemctl show)
status: open
---
With the classifier list corrected, the state-path commits land at this try and change where nothing reads or writes.
