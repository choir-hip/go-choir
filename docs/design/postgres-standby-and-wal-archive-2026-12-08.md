# PostgreSQL: a streaming standby on Node A and a WAL archive in S3 (2026-12-08)

Standing: undecided | kind: exists | settled-by: built on this branch and not yet proved on the hosts; the deployed proofs named at the end settle it | station P1 of `definitions/choir-durable-hosts-2026-12-08.md` (the mission's own P1 is a later person's-machine station; this one is the Postgres pair of owner decisions D2 and D8)

## What and why

Owner, D2: "we need to accelerate replication of postgres, no? its not that big a disk". D8: start now, in parallel. Facts read on home: control 30 GB, graph 21 GB, `wal_level=replica`, `archive_mode=off`, no standby, `synchronous_commit=on`. After this change home archives WAL to S3 and Node A holds a hot standby over the WireGuard seam. After a failover to the standby nothing waits for the owner; "mail and spending wait" applies only to a restore from S3. Per-transaction synchronous commit for spend, mail sends and owner acts, the outbox and the epoch fence are other stations. Nothing here promotes.

## pgBackRest or WAL-G

| | pgBackRest | WAL-G |
| --- | --- | --- |
| PostgreSQL 17 | its user guide's examples run on PostgreSQL 17; it supports the five current and the last five end-of-life versions (v2.60.1 current) | its page lists no support range; version-specific notes only |
| S3 | `repo1-type=s3` with bucket, endpoint, region, key, `repo1-s3-uri-style` host or path | `WALG_S3_PREFIX`; needs conditional writes |
| archive and restore | `archive-push %p` and `archive-get %f "%p"`; restore writes the `restore_command` itself | `wal-push %f`, `wal-fetch %f %p` (exit 74 for a missing segment, a wrapper script to stop recovery on 126 to 255) |
| encryption | client-side `aes-256-cbc`, fixed when the stanza is made | "encrypted and compressed", method not on the page read |
| retention | `repo1-retention-full` (count or time); WAL is expired with the backups it serves | `delete retain FULL n`, a separate, manual command |
| point in time | `--type=time --target=... --target-action=promote`; it picks the backup that ended before the target | `backup-fetch`, and recovery targets by hand; not on the page read |
| backup from a standby | `backup-standby` | supported, with a caveat on promotion |
| archive on a standby | none by default (PostgreSQL's `archive_mode=on` does not archive in recovery) | not stated |
| nixpkgs | package `pgbackrest` 2.58.0 on unstable (the pin's version is printed by the eval test); no module relied on | package `wal-g` |

Chosen: **pgBackRest.** One tool does the base backup, the archive, the retention that ties WAL to backups, client-side encryption and a time-targeted restore that picks its own base backup, which is the whole of what the restore drill must prove. WAL-G is faster to wire but leaves retention, targets and encryption to us. Where the page read was silent about WAL-G (encryption method, recovery targets, a PG 17 statement) this note does not claim it lacks the feature: the choice rests on what is documented. Unread: pgBackRest's `restore --type=standby` section and its environment-variable form of options (the config file is used instead).

Read: pgbackrest.org user guide, configuration reference and home page; WAL-G `docs/PostgreSQL.md` on GitHub; nixpkgs `pkgs/by-name/pg/pgbackrest/package.nix` (unstable).

## Shape

- One module, `nix/choir-site-pg-replication.nix`, imported by `choir-site.nix`; no option. It defines nothing on a host where `services.postgresql.enable` is false. A home gets `choirSeam.databasePeer.role = "primary"` by mkDefault. A site is a standby only when its own host configuration imports `nix/postgresql.nix` and sets `choirSeam.databasePeer.role = "standby"`; Node A's private configuration does that, as a host act before the seed. Until then Node A runs no PostgreSQL.
- Secrets as in B1, under `/var/lib/go-choir/secrets/s3-backup`: `repository` and `s3-credentials` as they are; one new file, `pgbackrest-cipher-pass` (owner makes it, the same on both servers: the survivor must decrypt). `scripts/choir-pgbackrest-conf` parses them (never sources) and renders a config into `/run/choir-pgbackrest` (tmpfs, group postgres); nothing enters the store. The repository path is `/choir-pgbackrest` in the same bucket, apart from restic's objects. The replication password is generated on home (`go-choir-pg-replication-password`) and copied once by the operator to Node A, where a unit renders a pgpass into `/run`; `primary_conninfo` names the passfile, never a password.
- Home: the stanza is made once; a backup timer (full on Sundays, incremental otherwise). Node A: `primary_conninfo`, `primary_slot_name=choir_standby`, `hot_standby`, `restore_command=archive-get` (what recovery reads when the standby is started and the primary cannot be reached or has recycled the WAL; it is NOT a fallback for a lost slot: with `primary_slot_name` set and the slot gone, the receiver retries and the remedy is to recreate the slot and reseed); `archive_mode=on` and the same `archive_command` as home: PostgreSQL archives only outside recovery, so the standby archives nothing, and a promoted one archives into the same stanza at once. Both servers set `wal_log_hints=on` so `pg_rewind` can bring an old primary back as a standby (hosts-as-peers revision 8). Neither adds a restart beyond the one planned on home (archive mode, `max_wal_senders`, the tunnel listener and `wal_log_hints` all need one restart, together); the site has no running PostgreSQL before the seed.
- Alarm: `go-choir-pg-replication-check`, a failing oneshot every 2 minutes on both hosts. Primary: no streaming standby, byte lag over 256 MiB, replay lag over 300 s, slot missing or not reserved or extended, archiver failing, last archive older than 1 h, newest backup older than 36 h, any query or `pgbackrest info` that fails. Standby: not in recovery, no receiver, not streaming, backlog over 256 MiB. The host alert sweep mails a failed unit where it runs (a home); a site has no sweep yet (named residual, station A2). The bounds are judgements, not measurements.
- Drill: `choir-pg-restore-drill`, by hand, as root, after it has been read. A temporary cluster of its own (own directory, socket, port) on synthetic rows, a scratch stanza under `/choir-pgbackrest-drill/<id>`, a full backup, a recorded time, later rows, a restore to that time from S3, counts of 1000, 100 and 0, and deletion of the scratch stanza. It never connects to control or graph and refuses the production path.

## Seeding, and why it is not automatic

`choir-pg-standby-seed --confirm`, a lead's act on Node A after the deploy. Space needed: 48 GiB of databases (51 GB), 5 GiB of growth, up to 8 GiB of WAL streamed during the copy = 61 GiB; plus 20 GiB of margin: it **refuses below 81 GiB free**. Node A's PostgreSQL does not start at activation (`ConditionPathExists` on the data directory), so no empty cluster is made to be wiped. Not automatic because: it copies 51 GB over the tunnel and reads all of home's disk; its slot holds WAL on home (bounded at 32 GB by the seam, which would be spent for nothing if the standby is not seeded); and it must be run when the lead has checked Node A's disk. The copy is rate-bound (default 50 MB/s, about 17 minutes if the tunnel and disks allow it, UNVERIFIED). Alternative once a full backup is in S3: seed from S3 and take no load from home; not built.

## Failure modes, as chosen (review round 1)

- **A broken archive must not fill home's disk, and must not hide that it was cut.** PostgreSQL keeps every segment that fails to archive, so a config that never rendered (the owner's `pgbackrest-cipher-pass` missing at the first deploy), S3 down or a wrong key fills `pg_wal`. pgBackRest's own queue bound (`archive-push-queue-max`, async only) is not used: it never runs when the config cannot be read, and it reports success for dropped WAL so nothing shows the hole. Chosen: `archive_command` is `scripts/choir-archive-push`. It pushes with pgBackRest; on failure it keeps the segment (PostgreSQL retries) until 1024 segments (16 GiB) wait, then gives the segment up, writes a latch file (`/var/lib/choir-pgbackrest/archive-gap`) and exits 0. The check is red for as long as the latch exists, and the backup unit forces a full backup and removes the latch once that backup has succeeded (point-in-time restore is possible again from that backup on). The check also fails at 64 waiting segments (1 GiB), long before. The first deploy can start with the cipher pass not yet made: PostgreSQL starts, the config unit fails by name, WAL backs up, the check fails.
- **A half-copied seed must not start.** PostgreSQL, its setup and roles units and the check wait for `standby.signal`, which the seed writes last, not for `PG_VERSION`. A promotion removes it, so a promoted site stays down after a reboot until the rebuild that makes it the primary: promotion is the operator's act.
- The stanza unit retries every 60 s, ten times an hour, then stays failed. The deploy gate (`.github/scripts/node-b-ci-deploy`) has no check of `systemctl --failed` or of oneshots (read for `failed`: only its own receipts and service resets), so a failed oneshot does not fail a deploy.
- **Shared bucket.** pgBackRest's path is `/choir-pgbackrest` in the same bucket as the restic repository, whose string may carry any prefix; the renderer refuses when either path lies inside the other. Nothing else is assumed (key permissions on both paths are the owner's).
- Seat 2's `start-fast` objection: the configuration reference lists `start-fast` under backup options (default `n`); kept.

## Cost and risk, stated

The deploy restarts home's PostgreSQL once (`archive_mode`, `wal_log_hints`, `max_wal_senders` and the listen address need one restart, together): the planned refresh. Until the stanza exists archiving fails and WAL piles up in `pg_wal`; the stanza unit makes it within seconds and the check fails if it cannot. A failed S3 reach on home piles WAL on home's disk; the check names it. Every backup is encrypted by a key only the owner holds.

## Only the deployed proof can show

1. The standby streams, with a measured lag at rest and under load (not a guess of the bounds).
2. A point-in-time restore of the scratch database from S3, run by the lead.
3. The seeded copy's time and the disk it used on Node A; that home's PostgreSQL restarts cleanly with archiving on.
4. That the sweep mails the failing check on home.
