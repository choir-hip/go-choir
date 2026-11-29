---
id: 20261128T1619Z-the-off-host-backup-restores-today
recorded: 2026-11-28T16:19Z
who: lead
kind: diagnosis
p: 0.45
settle_by: 2026-12-03T18:00Z
evidence_source: station I1 of docs/definitions/choir-infrastructure-after-exact-2026-11-28.md: a restore of the newest off-host snapshot into scratch space, and the result of the two database loads and the drill's checks
status: settled
settled: 2026-11-29T03:32Z
outcome: true
evidence: snapshot 71fafad2 (run 20261129T024435Z): the graph dump loaded in 393 s and the control dump in 396 s, pg_restore exit 0 and no error line for both, 14 and 38 tables as live, no invalid index, row counts equal to live or under by the minutes since the snapshot; the drill pg and tape pieces passed on e5181607 the day before. One caveat against a clean true: the drill deletions piece failed until the backup script was changed to record that no deletion has begun (f112a5388); that was a false alarm of the drill and no data in the backup was repaired, but it was a change to the backup before the last check passed
brier: 0.3025
---
The newest off-host backup of Node B restores as it stands: the control and graph database dumps in it load into a scratch PostgreSQL and pass the checks of the restore drill, with no repair to the backup first. Against it: the only recorded drill is from 2026-10-20, before the move to PostgreSQL; the weekly prune was recorded failing from 2026-11-15 with the repository at 211 GiB of a 450 GiB quota; and no record says either was looked at since. For it: the nightly unit and its six-hourly freshness check are configured, and restic's own check runs weekly.
