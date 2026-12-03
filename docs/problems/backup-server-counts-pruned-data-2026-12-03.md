# The off-host backup was refused as "out of storage" with the disk two thirds empty

Standing: governing | kind: happened | settled-by: the backup server restarted after each weekly prune, and a backup succeeding more than two weeks after its last restart

## Problem

At 02:51 UTC on 2026-12-03 Node B's daily off-host backup failed: the backup
server on Node A answered 507 Insufficient Storage. The repository held 155
GiB against a limit of 427 GiB and the host had 424 GiB free.

## Evidence

- Node B, `go-choir-offhost-backup.service`: "restic backup failed ...
  unexpected HTTP response (507)". The host alert mail reached the owner.
- Node A: the append-only server runs with a size limit and had been running
  since 2026-10-31. The weekly prune deletes through a second, delete-allowed
  server process that runs for two hours on Sundays.
- Node B's journal: the daily runs of the nine days before added 426 GB in
  total; the prune of 2026-11-29 took the repository from 181 GB to 128 GB.
- After a restart of the append-only server at 02:58 UTC it logged "Quota
  initialized, currently using 154.56 GiB". The backup, started again by
  hand, finished at 03:12 UTC (68 GB added).

## Belief

The server counts what it receives and subtracts only what is deleted through
itself. Deletions made by the prune's own server process are never
subtracted, so the count rises by the size of every upload until it reaches
the limit, about once every week or two at today's volume. The count itself
was not read; the recount at restart is the evidence.

## Remaining error

- Why it did not happen in November is not explained (smaller daily uploads
  then, or a restart nobody recorded).
- Not fixed: the append-only server should be restarted when the prune
  window ends. That is a change to Node A's configuration and goes in with
  its next switch. Until then it recurs.
- The prune window's unit ends "failed (timeout)" every week by design of
  its two-hour limit, which hides a real failure of that unit.
