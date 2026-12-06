---
id: 20261206T1130Z-the-switch-model-lands-and-the-lane-shortcut-covers-it
recorded: 2026-12-06T11:30Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-06T16:00Z
evidence_source: the landing's own log and GitHub Actions - lane/switch-next lands at the first attempt with CI on main green and no re-run (gh run list --commit <sha>), and the landing's gates output says the portable checks were covered by the lane's green Landing Gates run (the first landing after d49c50d9b to use that shortcut) and ran only the local-only checks
status: settled
settled: 2026-12-06T11:34Z
outcome: partial
evidence: landed as 44978fa06 at the first attempt - CI run 47643713576 on main, attempt 1, success, deploy success. The second half is not shown either way - the lead's landing wrapper kept only the queue's summary lines, so the gates output that would say whether the lane's green run covered the portable checks was not kept. The wrapper now keeps the whole output.
---
The home-switch decision function and its model check (yellow) land at the first try, and this is the first landing in which the lane's green GitHub run stands for the portable landing gates.
