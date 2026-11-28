---
id: 20261128T1619Z-the-off-host-backup-restores-today
recorded: 2026-11-28T16:19Z
who: lead
kind: diagnosis
p: 0.45
settle_by: 2026-12-03T18:00Z
evidence_source: station I1 of docs/definitions/choir-infrastructure-after-exact-2026-11-28.md: a restore of the newest off-host snapshot into scratch space, and the result of the two database loads and the drill's checks
status: open
---
The newest off-host backup of Node B restores as it stands: the control and graph database dumps in it load into a scratch PostgreSQL and pass the checks of the restore drill, with no repair to the backup first. Against it: the only recorded drill is from 2026-10-20, before the move to PostgreSQL; the weekly prune was recorded failing from 2026-11-15 with the repository at 211 GiB of a 450 GiB quota; and no record says either was looked at since. For it: the nightly unit and its six-hourly freshness check are configured, and restic's own check runs weekly.
