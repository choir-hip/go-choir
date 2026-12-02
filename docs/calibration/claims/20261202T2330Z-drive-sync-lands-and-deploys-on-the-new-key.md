---
id: 20261202T2330Z-drive-sync-lands-and-deploys-on-the-new-key
recorded: 2026-12-02T23:30Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-03T12:00Z
evidence_source: scripts/land-queue --wait-staging drive-backup-sync (exit code, attempts); main's CI run (the deploy job's conclusion); Node B sshd's record of the key fingerprint used by that deploy; on Node B the sweeper's journal after the deploy
status: open
---

The drive backup sync lands within two attempts, main's run deploys to
staging using the new deploy key (Node B's sshd shows the new fingerprint
for that deploy and not the old one), staging serves the commit, and the
next sweep of the host alerts unit ends clean with the drive check reading
the status file. False if the deploy job fails, if the old key was used,
or if the sweeper unit fails after the deploy. Two attempts are allowed
because the local gates are known to fail at random while other lanes run
them. Review: both seats accepted (review 1); the four small fixes after
it were not re-reviewed (orange).
